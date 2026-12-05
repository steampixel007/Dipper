//go:build windows

package player

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestWindowsNamedPipeIPCRoundTrip(t *testing.T) {
	pipePath := newIPCPath("test-" + randomSessionID())
	name, err := windows.UTF16PtrFromString(pipePath)
	if err != nil {
		t.Fatalf("UTF16PtrFromString: %v", err)
	}
	h, err := windows.CreateNamedPipe(
		name,
		windows.PIPE_ACCESS_DUPLEX,
		windows.PIPE_TYPE_BYTE|windows.PIPE_READMODE_BYTE|windows.PIPE_WAIT,
		1,
		4096,
		4096,
		0,
		nil,
	)
	if err != nil {
		t.Fatalf("CreateNamedPipe: %v", err)
	}
	serverDone := make(chan error, 1)
	go func() {
		if err := windows.ConnectNamedPipe(h, nil); err != nil && err != windows.ERROR_PIPE_CONNECTED {
			_ = windows.CloseHandle(h)
			serverDone <- err
			return
		}
		serverFile := os.NewFile(uintptr(h), pipePath)
		defer serverFile.Close()
		r := bufio.NewReader(serverFile)
		for i := 0; i < len(observeProperties); i++ {
			if _, err := r.ReadString('\n'); err != nil {
				serverDone <- err
				return
			}
		}
		_, _ = io.WriteString(serverFile, `{"event":"property-change","name":"duration","data":1440}`+"\n")
		_, _ = io.WriteString(serverFile, `{"event":"property-change","name":"time-pos","data":612.5}`+"\n")
		serverDone <- nil
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := dialIPC(ctx, pipePath)
	if err != nil {
		t.Fatalf("dialIPC: %v", err)
	}

	var got []Progress
	sess := newSession(func(p Progress) { got = append(got, p) })
	if err := trackIPC(ctx, conn, sess, trackConfig{FlushInterval: 5 * time.Second, OnProgress: sess.onProgress}); err != nil {
		t.Fatalf("trackIPC: %v", err)
	}
	if err := <-serverDone; err != nil {
		t.Fatalf("pipe server: %v", err)
	}
	if len(got) == 0 || got[len(got)-1].PositionSec != 612.5 {
		t.Fatalf("got = %+v, want final position 612.5", got)
	}
}

func TestWindowsNamedPipeCloseBeforeReadSubmissionCancelsPromptly(t *testing.T) {
	pipePath := newIPCPath("close-race-" + randomSessionID())
	name, err := windows.UTF16PtrFromString(pipePath)
	if err != nil {
		t.Fatalf("UTF16PtrFromString: %v", err)
	}
	h, err := windows.CreateNamedPipe(
		name,
		windows.PIPE_ACCESS_DUPLEX,
		windows.PIPE_TYPE_BYTE|windows.PIPE_READMODE_BYTE|windows.PIPE_WAIT,
		1,
		4096,
		4096,
		0,
		nil,
	)
	if err != nil {
		t.Fatalf("CreateNamedPipe: %v", err)
	}

	releaseServer := make(chan struct{})
	serverDone := make(chan struct{})
	go func() {
		defer close(serverDone)
		if err := windows.ConnectNamedPipe(h, nil); err != nil && err != windows.ERROR_PIPE_CONNECTED {
			_ = windows.CloseHandle(h)
			return
		}
		serverFile := os.NewFile(uintptr(h), pipePath)
		defer serverFile.Close()
		// Keep the server side silent to simulate an idle player while Close races Read.
		<-releaseServer
	}()

	rawConn, err := dialIPC(context.Background(), pipePath)
	if err != nil {
		close(releaseServer)
		<-serverDone
		t.Fatalf("dialIPC: %v", err)
	}
	conn := rawConn.(*windowsPipeConn)

	// Pause Read between acquire() and ReadFile() until Close() has set closed=true,
	// called CancelIoEx(h, nil), and released c.mu into cond.Wait().
	inGap := make(chan struct{})
	conn.beforeSubmit = func() {
		close(inGap)
		for !conn.isClosed() {
			time.Sleep(time.Millisecond)
		}
	}

	readErr := make(chan error, 1)
	go func() {
		var buf [16]byte
		_, err := conn.Read(buf[:])
		readErr <- err
	}()

	<-inGap
	closeErr := make(chan error, 1)
	go func() {
		closeErr <- conn.Close()
	}()

	// Both Close and Read must return promptly even though the server never writes.
	var rErr, cErr error
	gotRead, gotClose := false, false
	deadline := time.NewTimer(2 * time.Second)
	defer deadline.Stop()
	for !gotRead || !gotClose {
		select {
		case rErr = <-readErr:
			gotRead = true
		case cErr = <-closeErr:
			gotClose = true
		case <-deadline.C:
			// Unblock the server side so goroutines exit cleanly before failing the test.
			close(releaseServer)
			<-serverDone
			if !gotRead {
				<-readErr
			}
			if !gotClose {
				<-closeErr
			}
			t.Fatalf("Close/Read hung when Close raced ahead of ReadFile submission (gotRead=%v gotClose=%v)", gotRead, gotClose)
		}
	}

	close(releaseServer)
	<-serverDone

	if cErr != nil {
		t.Fatalf("Close() = %v, want nil", cErr)
	}
	if !errors.Is(rErr, os.ErrClosed) {
		t.Fatalf("Read() = %v, want os.ErrClosed", rErr)
	}
}
