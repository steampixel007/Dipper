package player

import (
	"bufio"
	"context"
	"io"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestBuildArgsAndResumeBacktrack(t *testing.T) {
	// Below MinResumeSec starts from the beginning (no --start flag).
	args := BuildArgs(KindMPV, `\\.\pipe\test`, `C:\anime\-ep01.mkv`, 3.5)
	for _, a := range args {
		if strings.HasPrefix(a, "--start=") {
			t.Fatalf("unexpected --start for sub-threshold resume: %v", args)
		}
	}
	if len(args) < 2 || args[len(args)-2] != "--" || args[len(args)-1] != `C:\anime\-ep01.mkv` {
		t.Fatalf("missing -- path guard: %v", args)
	}

	// Mid-episode rewinds 3 seconds for context.
	args = BuildArgs(KindMPV, `\\.\pipe\test`, `ep02.mkv`, 754.0)
	if !slices.Contains(args, "--start=751.0") {
		t.Fatalf("args = %v, want --start=751.0", args)
	}
	if !slices.Contains(args, "--save-position-on-quit=no") {
		t.Fatalf("args = %v, want --save-position-on-quit=no", args)
	}

	// IINA translates flags to --mpv-* equivalents.
	iinaArgs := BuildArgs(KindIINA, "/tmp/test.sock", "/anime/ep03.mkv", 120.0)
	if !slices.Contains(iinaArgs, "--mpv-input-ipc-server=/tmp/test.sock") || !slices.Contains(iinaArgs, "--mpv-start=117.0") {
		t.Fatalf("iina args = %v", iinaArgs)
	}
}

func TestDetectRespectsModeAndUserPath(t *testing.T) {
	noLook := func(string) (string, error) { return "", io.EOF }
	files := map[string]bool{
		"/custom/mpv":  true,
		"/default/mpv": true,
	}
	exists := func(p string) bool { return files[p] }

	if got := detectWith(ModeSystem, "/custom/mpv", noLook, exists, []string{"/default/mpv"}); got.Kind != KindNone {
		t.Fatalf("ModeSystem returned %+v, want none", got)
	}
	if got := detectWith(ModeMPV, "/missing/mpv", noLook, exists, []string{"/default/mpv"}); got.Kind != KindNone {
		t.Fatalf("ModeMPV with missing explicit path returned %+v, want none", got)
	}
	if got := detectWith(ModeAuto, "/custom/mpv", noLook, exists, []string{"/default/mpv"}); got.Path != "/custom/mpv" || got.Auto {
		t.Fatalf("ModeAuto custom path returned %+v, want /custom/mpv non-auto", got)
	}
	if got := detectWith(ModeAuto, "", noLook, exists, []string{"/default/mpv"}); got.Path != "/default/mpv" || !got.Auto {
		t.Fatalf("ModeAuto candidate returned %+v, want /default/mpv auto", got)
	}
}

func TestTrackIPCIgnoresNullOnQuitThrottlesAndMarksWatched(t *testing.T) {
	client, server := net.Pipe()

	var mu sync.Mutex
	var events []Progress
	now := time.Date(2026, 12, 2, 22, 0, 0, 0, time.UTC)
	getNow := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		mu.Lock()
		now = now.Add(d)
		mu.Unlock()
	}

	sess := newSession(func(p Progress) {
		mu.Lock()
		events = append(events, p)
		mu.Unlock()
	})

	done := make(chan error, 1)
	go func() {
		done <- trackIPC(context.Background(), client, sess, trackConfig{
			FlushInterval: 5 * time.Second,
			Now:           getNow,
			OnProgress:    sess.onProgress,
		})
	}()

	// Verify observe_property handshake commands are sent by Dipper.
	reader := bufio.NewReader(server)
	var observed []string
	for i := 0; i < 4; i++ {
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatalf("read observe cmd %d: %v", i, err)
		}
		observed = append(observed, strings.TrimSpace(line))
	}
	joined := strings.Join(observed, "\n")
	for _, prop := range []string{"time-pos", "duration", "pause", "eof-reached"} {
		if !strings.Contains(joined, prop) {
			t.Fatalf("missing observe_property for %s in %s", prop, joined)
		}
	}

	send := func(line string) {
		if _, err := io.WriteString(server, line+"\n"); err != nil {
			t.Fatalf("write %s: %v", line, err)
		}
	}

	// Set duration and emit sub-5s position (must not persist yet).
	send(`{"event":"property-change","name":"duration","data":1440}`)
	send(`{"event":"property-change","name":"time-pos","data":2.5}`)

	// Reach valid position: first valid flush occurs.
	advance(2 * time.Second)
	send(`{"event":"property-change","name":"time-pos","data":120.0}`)

	// Within 5s throttle window: should NOT flush yet.
	advance(2 * time.Second)
	send(`{"event":"property-change","name":"time-pos","data":125.0}`)

	// Past throttle window: should flush.
	advance(4 * time.Second)
	send(`{"event":"property-change","name":"time-pos","data":450.0}`)

	// Simulate mpv unloading file on close: time-pos becomes null before pipe closes.
	send(`{"event":"property-change","name":"time-pos","data":null}`)
	_ = server.Close()

	if err := <-done; err != nil {
		t.Fatalf("trackIPC: %v", err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(events) < 2 {
		t.Fatalf("events = %+v, want throttled + final updates", events)
	}
	last := events[len(events)-1]
	if last.PositionSec != 450.0 || last.DurationSec != 1440 || last.Watched || !last.Final {
		t.Fatalf("final event = %+v, want pos=450 dur=1440 watched=false final=true (null must not overwrite position)", last)
	}
}

func TestTrackIPCMarksWatchedNearEnding(t *testing.T) {
	client, server := net.Pipe()
	var got []Progress
	sess := newSession(func(p Progress) { got = append(got, p) })

	done := make(chan error, 1)
	go func() {
		done <- trackIPC(context.Background(), client, sess, trackConfig{
			FlushInterval: 5 * time.Second,
			OnProgress:    sess.onProgress,
		})
	}()

	reader := bufio.NewReader(server)
	for i := 0; i < 4; i++ {
		if _, err := reader.ReadString('\n'); err != nil {
			t.Fatalf("read cmd %d: %v", i, err)
		}
	}

	// 24-minute anime at 22:40 (80 seconds left, inside 90s ED window).
	_, _ = io.WriteString(server, `{"event":"property-change","name":"duration","data":1440}`+"\n")
	_, _ = io.WriteString(server, `{"event":"property-change","name":"time-pos","data":1360}`+"\n")
	_, _ = io.WriteString(server, `{"event":"property-change","name":"time-pos","data":null}`+"\n")
	_ = server.Close()

	if err := <-done; err != nil {
		t.Fatalf("trackIPC: %v", err)
	}
	if len(got) == 0 {
		t.Fatal("expected watched progress event")
	}
	last := got[len(got)-1]
	if !last.Watched || last.PositionSec != 0 {
		t.Fatalf("final event = %+v, want watched=true pos=0", last)
	}
}

func TestTrackIPCSubFiveSecondQuitDoesNotEmit(t *testing.T) {
	client, server := net.Pipe()
	var got []Progress
	sess := newSession(func(p Progress) { got = append(got, p) })

	done := make(chan error, 1)
	go func() {
		done <- trackIPC(context.Background(), client, sess, trackConfig{
			FlushInterval: 5 * time.Second,
			OnProgress:    sess.onProgress,
		})
	}()

	reader := bufio.NewReader(server)
	for i := 0; i < 4; i++ {
		_, _ = reader.ReadString('\n')
	}
	_, _ = io.WriteString(server, `{"event":"property-change","name":"duration","data":1440}`+"\n")
	_, _ = io.WriteString(server, `{"event":"property-change","name":"time-pos","data":3.2}`+"\n")
	_ = server.Close()

	if err := <-done; err != nil {
		t.Fatalf("trackIPC: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("sub-5s playback emitted %+v, want none", got)
	}
}
