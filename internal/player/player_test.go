package player

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestBuildArgsAndResumeBacktrack(t *testing.T) {
	// Below MinResumeSec starts from the beginning (no --start flag).
	args := BuildArgs(KindMPV, `\\.\pipe\test`, LaunchOptions{FilePath: `C:\anime\-ep01.mkv`, ResumeSec: 3.5})
	for _, a := range args {
		if strings.HasPrefix(a, "--start=") {
			t.Fatalf("unexpected --start for sub-threshold resume: %v", args)
		}
	}
	if len(args) < 2 || args[len(args)-2] != "--" || args[len(args)-1] != `C:\anime\-ep01.mkv` {
		t.Fatalf("missing -- path guard: %v", args)
	}

	// Mid-episode rewinds 3 seconds for context.
	args = BuildArgs(KindMPV, `\\.\pipe\test`, LaunchOptions{FilePath: "ep02.mkv", ResumeSec: 754.0})
	if !slices.Contains(args, "--start=751.0") {
		t.Fatalf("args = %v, want --start=751.0", args)
	}
	if !slices.Contains(args, "--save-position-on-quit=no") {
		t.Fatalf("args = %v, want --save-position-on-quit=no", args)
	}

	// IINA translates flags to --mpv-* equivalents.
	iinaArgs := BuildArgs(KindIINA, "/tmp/test.sock", LaunchOptions{FilePath: "/anime/ep03.mkv", ResumeSec: 120.0})
	if !slices.Contains(iinaArgs, "--mpv-input-ipc-server=/tmp/test.sock") || !slices.Contains(iinaArgs, "--mpv-start=117.0") {
		t.Fatalf("iina args = %v", iinaArgs)
	}
}

func TestBuildMPVArgsSuppressesAutoloadForManagedPlaylist(t *testing.T) {
	const episode = "ep02.mkv"
	const autoloadOverride = "--script-opt=autoload-disabled=yes"
	for _, tc := range []struct {
		name     string
		kind     Kind
		playlist []string
		want     bool
	}{
		{name: "mpv playlist", kind: KindMPV, playlist: []string{"ep01.mkv", episode, "ep03.mkv"}, want: true},
		{name: "mpv single entry", kind: KindMPV, playlist: []string{episode}},
		{name: "mpv no playlist", kind: KindMPV},
		{name: "IINA playlist", kind: KindIINA, playlist: []string{"ep01.mkv", episode}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := BuildArgs(tc.kind, "ipc", LaunchOptions{FilePath: episode, Playlist: tc.playlist})
			// Only flags before the path separator are interpreted by the player.
			flags := args[:slices.Index(args, "--")]
			if got := slices.Contains(flags, autoloadOverride); got != tc.want {
				t.Fatalf("mpv autoload suppressed = %t, want %t for playlist %v", got, tc.want, tc.playlist)
			}
		})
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
	for i := 0; i < len(observeProperties); i++ {
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatalf("read observe cmd %d: %v", i, err)
		}
		observed = append(observed, strings.TrimSpace(line))
	}
	joined := strings.Join(observed, "\n")
	for _, prop := range observeProperties {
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
	for i := 0; i < len(observeProperties); i++ {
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
	for i := 0; i < len(observeProperties); i++ {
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

func collectIPCCommands(r io.Reader) (<-chan []any, <-chan struct{}) {
	ch := make(chan []any, 64)
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer close(ch)
		scanner := bufio.NewScanner(r)
		for scanner.Scan() {
			var payload struct {
				Command []any `json:"command"`
			}
			if err := json.Unmarshal(scanner.Bytes(), &payload); err == nil && len(payload.Command) > 0 {
				ch <- payload.Command
			}
		}
	}()
	return ch, done
}

func drainCommands(ch <-chan []any, done <-chan struct{}) [][]any {
	<-done
	var cmds [][]any
	for cmd := range ch {
		cmds = append(cmds, cmd)
	}
	return cmds
}

func TestTrackIPCPopulatesOrderedPlaylistAndClearsStartOption(t *testing.T) {
	dir := t.TempDir()
	ep1 := filepath.Join(dir, "ep01.mkv")
	ep2 := filepath.Join(dir, "ep02.mkv")
	ep3 := filepath.Join(dir, "ep03.mkv")
	ep4 := filepath.Join(dir, "ep04.mkv")

	client, server := net.Pipe()
	sess := newSessionForFile(ep3, nil)
	cmdsCh, cmdsDone := collectIPCCommands(server)

	done := make(chan error, 1)
	go func() {
		done <- trackIPC(context.Background(), client, sess, trackConfig{
			FlushInterval:    5 * time.Second,
			InitialPath:      ep3,
			ClearStartOnLoad: true,
			Playlist:         []string{ep1, ep2, ep3, ep4},
		})
	}()

	// Simulate mpv finishing initial file load -> Dipper clears global start
	// and arranges the full anime playlist around ep3: [ep1, ep2, ep3, ep4].
	_, _ = io.WriteString(server, `{"event":"file-loaded"}`+"\n")
	// Send a benign property so trackIPC has processed file-loaded and queued commands
	// before we close the server pipe.
	_, _ = io.WriteString(server, `{"event":"property-change","name":"pause","data":false}`+"\n")
	// Wait briefly for queued commands to be drained across net.Pipe.
	deadline := time.After(2 * time.Second)
	var cmds [][]any
	wantCount := len(observeProperties) + 6
	for len(cmds) < wantCount {
		select {
		case cmd, ok := <-cmdsCh:
			if !ok {
				goto finished
			}
			cmds = append(cmds, cmd)
		case <-deadline:
			goto finished
		}
	}
finished:
	_ = server.Close()
	if err := <-done; err != nil {
		t.Fatalf("trackIPC: %v", err)
	}
	cmds = append(cmds, drainCommands(cmdsCh, cmdsDone)...)

	simPlaylist := []string{ep3}
	var sawClearStart bool
	for _, cmd := range cmds {
		switch cmd[0] {
		case "observe_property":
		case "set_property":
			if len(cmd) == 3 && cmd[1] == "start" && cmd[2] == "none" {
				sawClearStart = true
			}
		case "loadfile":
			if len(cmd) != 3 || cmd[2] != "append" {
				t.Fatalf("unexpected loadfile cmd: %#v", cmd)
			}
			simPlaylist = append(simPlaylist, cmd[1].(string))
		case "playlist-move":
			from := int(cmd[1].(float64))
			to := int(cmd[2].(float64))
			if from <= to || from < 0 || from >= len(simPlaylist) || to < 0 || to >= len(simPlaylist) {
				t.Fatalf("invalid playlist-move %v on len %d", cmd, len(simPlaylist))
			}
			item := simPlaylist[from]
			simPlaylist = append(simPlaylist[:from], simPlaylist[from+1:]...)
			simPlaylist = append(simPlaylist[:to], append([]string{item}, simPlaylist[to:]...)...)
		default:
			t.Fatalf("unexpected IPC command: %#v", cmd)
		}
	}
	if !sawClearStart {
		t.Fatal("expected set_property start none after initial file load")
	}
	want := []string{ep1, ep2, ep3, ep4}
	if !reflect.DeepEqual(simPlaylist, want) {
		t.Fatalf("resulting mpv playlist = %v, want %v", simPlaylist, want)
	}
}

func TestTrackIPCEpisodeSwitchFlushesAutoResumesAndIsolatesEOF(t *testing.T) {
	dir := t.TempDir()
	ep1 := filepath.Join(dir, "ep01.mkv")
	ep2 := filepath.Join(dir, "ep02.mkv")
	ep3 := filepath.Join(dir, "ep03.mkv")

	client, server := net.Pipe()
	cmdsCh, cmdsDone := collectIPCCommands(server)

	var mu sync.Mutex
	var events []Progress
	sess := newSessionForFile(ep2, func(p Progress) {
		mu.Lock()
		events = append(events, p)
		mu.Unlock()
	})

	resumes := map[string]float64{
		CanonicalPathKey(ep2): 300.0, // must NOT auto-seek initial file (e.g. play-from-start)
		CanonicalPathKey(ep3): 420.0,
		CanonicalPathKey(ep1): 0,
	}

	done := make(chan error, 1)
	go func() {
		done <- trackIPC(context.Background(), client, sess, trackConfig{
			FlushInterval: 5 * time.Second,
			InitialPath:   ep2,
			ResumeForFile: func(p string) float64 { return resumes[CanonicalPathKey(p)] },
			OnProgress:    sess.onProgress,
		})
	}()

	sendJSON := func(v any) {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatalf("marshal %v: %v", v, err)
		}
		if _, err := io.WriteString(server, string(b)+"\n"); err != nil {
			t.Fatalf("write %s: %v", b, err)
		}
	}

	// Initial ep2 loads and plays to 610s, then user skips to ep3 (reason=stop).
	sendJSON(map[string]any{"event": "property-change", "name": "working-directory", "data": dir})
	sendJSON(map[string]any{"event": "property-change", "name": "path", "data": ep2})
	sendJSON(map[string]any{"event": "file-loaded"})
	sendJSON(map[string]any{"event": "property-change", "name": "duration", "data": 1440})
	sendJSON(map[string]any{"event": "property-change", "name": "time-pos", "data": 610})
	sendJSON(map[string]any{"event": "property-change", "name": "time-pos", "data": nil})
	sendJSON(map[string]any{"event": "end-file", "reason": "stop"})

	// mpv switches to ep3 -> Dipper must seek to 420 - 3 = 417s.
	sendJSON(map[string]any{"event": "start-file"})
	sendJSON(map[string]any{"event": "property-change", "name": "path", "data": ep3})
	sendJSON(map[string]any{"event": "file-loaded"})

	// ep3 finishes naturally (reason=eof) -> must mark ep3 watched.
	sendJSON(map[string]any{"event": "property-change", "name": "duration", "data": 1440})
	sendJSON(map[string]any{"event": "property-change", "name": "time-pos", "data": 1435})
	sendJSON(map[string]any{"event": "end-file", "reason": "eof"})

	// mpv switches to ep1 via relative path (resolved using working-directory) and plays to 250s.
	// ep3's EOF must NOT leak onto ep1.
	sendJSON(map[string]any{"event": "start-file"})
	sendJSON(map[string]any{"event": "property-change", "name": "path", "data": "ep01.mkv"})
	sendJSON(map[string]any{"event": "file-loaded"})
	sendJSON(map[string]any{"event": "property-change", "name": "duration", "data": 1440})
	sendJSON(map[string]any{"event": "property-change", "name": "time-pos", "data": 250})

	// Wait briefly for the seek command to arrive before closing pipe.
	var cmds [][]any
	deadline := time.After(500 * time.Millisecond)
	for {
		select {
		case cmd, ok := <-cmdsCh:
			if !ok {
				goto closed
			}
			cmds = append(cmds, cmd)
			if cmd[0] == "seek" {
				goto closed
			}
		case <-deadline:
			goto closed
		}
	}
closed:
	_ = server.Close()
	if err := <-done; err != nil {
		t.Fatalf("trackIPC: %v", err)
	}
	cmds = append(cmds, drainCommands(cmdsCh, cmdsDone)...)

	var seeks [][]any
	for _, cmd := range cmds {
		if cmd[0] == "seek" {
			seeks = append(seeks, cmd)
		}
	}
	if len(seeks) != 1 || len(seeks[0]) != 3 || seeks[0][1].(float64) != 417 || seeks[0][2] != "absolute" {
		t.Fatalf("auto-resume seek commands = %#v, want single [seek 417 absolute] for ep3 only", seeks)
	}

	mu.Lock()
	defer mu.Unlock()
	lastByFile := map[string]Progress{}
	for _, ev := range events {
		lastByFile[CanonicalPathKey(ev.FilePath)] = ev
	}
	gotEp2, ok2 := lastByFile[CanonicalPathKey(ep2)]
	if !ok2 || gotEp2.Watched || gotEp2.PositionSec != 610 {
		t.Fatalf("ep2 final = %+v (ok=%v), want watched=false pos=610", gotEp2, ok2)
	}
	gotEp3, ok3 := lastByFile[CanonicalPathKey(ep3)]
	if !ok3 || !gotEp3.Watched || gotEp3.PositionSec != 0 {
		t.Fatalf("ep3 final = %+v (ok=%v), want watched=true pos=0", gotEp3, ok3)
	}
	gotEp1, ok1 := lastByFile[CanonicalPathKey(ep1)]
	if !ok1 || gotEp1.Watched || gotEp1.PositionSec != 250 {
		t.Fatalf("ep1 final = %+v (ok=%v), want watched=false pos=250 (must not inherit ep3 EOF)", gotEp1, ok1)
	}
}

func TestTrackIPCPathSwitchWithoutEndFileFlushesPreviousFile(t *testing.T) {
	dir := t.TempDir()
	ep1 := filepath.Join(dir, "ep01.mkv")
	ep2 := filepath.Join(dir, "ep02.mkv")

	client, server := net.Pipe()
	cmdsCh, cmdsDone := collectIPCCommands(server)
	var got []Progress
	sess := newSessionForFile(ep1, func(p Progress) { got = append(got, p) })

	done := make(chan error, 1)
	go func() {
		done <- trackIPC(context.Background(), client, sess, trackConfig{
			FlushInterval: 5 * time.Second,
			InitialPath:   ep1,
			OnProgress:    sess.onProgress,
		})
	}()

	sendJSON := func(v any) {
		b, _ := json.Marshal(v)
		_, _ = io.WriteString(server, string(b)+"\n")
	}

	sendJSON(map[string]any{"event": "property-change", "name": "duration", "data": 1440})
	sendJSON(map[string]any{"event": "property-change", "name": "time-pos", "data": 333})
	// Switch path directly without an end-file event.
	sendJSON(map[string]any{"event": "property-change", "name": "path", "data": ep2})
	sendJSON(map[string]any{"event": "property-change", "name": "duration", "data": 1440})
	sendJSON(map[string]any{"event": "property-change", "name": "time-pos", "data": 444})
	_ = server.Close()

	if err := <-done; err != nil {
		t.Fatalf("trackIPC: %v", err)
	}
	_ = drainCommands(cmdsCh, cmdsDone)
	lastByFile := map[string]Progress{}
	for _, ev := range got {
		lastByFile[CanonicalPathKey(ev.FilePath)] = ev
	}
	if p := lastByFile[CanonicalPathKey(ep1)]; p.PositionSec != 333 || p.Watched {
		t.Fatalf("ep1 = %+v, want pos=333 watched=false", p)
	}
	if p := lastByFile[CanonicalPathKey(ep2)]; p.PositionSec != 444 || p.Watched {
		t.Fatalf("ep2 = %+v, want pos=444 watched=false", p)
	}
}
