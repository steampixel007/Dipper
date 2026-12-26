//go:build windows

package player

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sync"

	"golang.org/x/sys/windows"
)

func platformCandidates() []string {
	var out []string
	if local := os.Getenv("LOCALAPPDATA"); local != "" {
		out = append(out,
			filepath.Join(local, "Programs", "mpv", "mpv.exe"),
			filepath.Join(local, "mpv", "mpv.exe"),
		)
	}
	if pf := os.Getenv("ProgramFiles"); pf != "" {
		out = append(out, filepath.Join(pf, "mpv", "mpv.exe"))
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		out = append(out,
			filepath.Join(home, "scoop", "shims", "mpv.exe"),
			filepath.Join(home, "scoop", "apps", "mpv", "current", "mpv.exe"),
		)
	}
	if choco := os.Getenv("ChocolateyInstall"); choco != "" {
		out = append(out, filepath.Join(choco, "bin", "mpv.exe"))
	}
	return out
}

func newIPCPath(sessionID string) string {
	return `\\.\pipe\dipper-mpv-` + sessionID
}

// windowsPipeConn wraps a FILE_FLAG_OVERLAPPED named-pipe handle with
// independent overlapped Read and Write paths. Go's os.File tracks a shared
// file offset across Read and Write on Windows, which races under full-duplex
// IPC; separate overlapped I/O matches Unix-socket concurrency in ipc_other.go.
type windowsPipeConn struct {
	handle       windows.Handle
	readEv       windows.Handle
	writeEv      windows.Handle
	mu           sync.Mutex
	cond         *sync.Cond
	closed       bool
	inflight     int
	rmu          sync.Mutex
	wmu          sync.Mutex
	beforeSubmit func() // test hook to pause between acquire and ReadFile/WriteFile
}

func newWindowsPipeConn(handle windows.Handle) *windowsPipeConn {
	c := &windowsPipeConn{handle: handle}
	c.cond = sync.NewCond(&c.mu)
	if ev, err := windows.CreateEvent(nil, 1, 0, nil); err == nil {
		c.readEv = ev
	}
	if ev, err := windows.CreateEvent(nil, 1, 0, nil); err == nil {
		c.writeEv = ev
	}
	return c
}

func (c *windowsPipeConn) acquire() (windows.Handle, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return windows.InvalidHandle, os.ErrClosed
	}
	c.inflight++
	return c.handle, nil
}

func (c *windowsPipeConn) release() {
	c.mu.Lock()
	c.inflight--
	if c.inflight == 0 {
		c.cond.Broadcast()
	}
	c.mu.Unlock()
}

func (c *windowsPipeConn) isClosed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.closed
}

func (c *windowsPipeConn) Read(p []byte) (int, error) {
	c.rmu.Lock()
	defer c.rmu.Unlock()

	h, err := c.acquire()
	if err != nil {
		return 0, err
	}
	defer c.release()

	ev := c.readEv
	var tempEv bool
	if ev != 0 {
		if err := windows.ResetEvent(ev); err != nil {
			return 0, err
		}
	} else {
		ev, err = windows.CreateEvent(nil, 1, 0, nil)
		if err != nil {
			return 0, err
		}
		tempEv = true
		defer windows.CloseHandle(ev)
	}
	_ = tempEv

	if c.beforeSubmit != nil {
		c.beforeSubmit()
	}

	var ov windows.Overlapped
	ov.HEvent = ev
	var n uint32
	err = windows.ReadFile(h, p, &n, &ov)
	if errors.Is(err, windows.ERROR_IO_PENDING) {
		if c.isClosed() {
			_ = windows.CancelIoEx(h, &ov)
		}
		err = windows.GetOverlappedResult(h, &ov, &n, true)
	}
	if err != nil {
		if errors.Is(err, windows.ERROR_BROKEN_PIPE) || errors.Is(err, windows.ERROR_PIPE_NOT_CONNECTED) || errors.Is(err, windows.ERROR_HANDLE_EOF) {
			if n > 0 {
				return int(n), nil
			}
			return 0, io.EOF
		}
		if errors.Is(err, windows.ERROR_OPERATION_ABORTED) && c.isClosed() {
			return int(n), os.ErrClosed
		}
		return int(n), err
	}
	return int(n), nil
}

func (c *windowsPipeConn) Write(p []byte) (int, error) {
	c.wmu.Lock()
	defer c.wmu.Unlock()

	h, err := c.acquire()
	if err != nil {
		return 0, err
	}
	defer c.release()

	ev := c.writeEv
	if ev != 0 {
		if err := windows.ResetEvent(ev); err != nil {
			return 0, err
		}
	} else {
		ev, err = windows.CreateEvent(nil, 1, 0, nil)
		if err != nil {
			return 0, err
		}
		defer windows.CloseHandle(ev)
	}

	if c.beforeSubmit != nil {
		c.beforeSubmit()
	}

	var ov windows.Overlapped
	ov.HEvent = ev
	var n uint32
	err = windows.WriteFile(h, p, &n, &ov)
	if errors.Is(err, windows.ERROR_IO_PENDING) {
		if c.isClosed() {
			_ = windows.CancelIoEx(h, &ov)
		}
		err = windows.GetOverlappedResult(h, &ov, &n, true)
	}
	if err != nil {
		if errors.Is(err, windows.ERROR_OPERATION_ABORTED) && c.isClosed() {
			return int(n), os.ErrClosed
		}
		return int(n), err
	}
	return int(n), nil
}

func (c *windowsPipeConn) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	h := c.handle
	_ = windows.CancelIoEx(h, nil)
	for c.inflight > 0 {
		c.cond.Wait()
	}
	c.handle = windows.InvalidHandle
	readEv, writeEv := c.readEv, c.writeEv
	c.readEv, c.writeEv = 0, 0
	c.mu.Unlock()
	if readEv != 0 {
		_ = windows.CloseHandle(readEv)
	}
	if writeEv != 0 {
		_ = windows.CloseHandle(writeEv)
	}
	return windows.CloseHandle(h)
}

func dialIPC(ctx context.Context, path string) (io.ReadWriteCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	handle, err := windows.CreateFile(
		name,
		windows.GENERIC_READ|windows.GENERIC_WRITE,
		0,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_FLAG_OVERLAPPED,
		0,
	)
	if err != nil {
		return nil, err
	}
	return newWindowsPipeConn(handle), nil
}

func cleanupIPC(string) {}
