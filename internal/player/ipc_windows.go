//go:build windows

package player

import (
	"context"
	"io"
	"os"
	"path/filepath"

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
	return os.NewFile(uintptr(handle), path), nil
}

func cleanupIPC(string) {}
