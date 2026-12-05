//go:build windows

package player

import (
	"bufio"
	"context"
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
