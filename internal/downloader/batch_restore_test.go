package downloader

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
)

func savedHTTPTask(t *testing.T, url, folder string) (savedTask, []byte) {
	t.Helper()
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	canonical, err := canonicalPath(folder)
	if err != nil {
		t.Fatal(err)
	}
	info := metainfo.Info{Name: "video.mkv", PieceLength: 16 << 10, Length: 1, Pieces: make([]byte, 20)}
	infoBytes, err := bencode.Marshal(info)
	if err != nil {
		t.Fatal(err)
	}
	mi := metainfo.MetaInfo{InfoBytes: infoBytes}
	var raw bytes.Buffer
	if err := mi.Write(&raw); err != nil {
		t.Fatal(err)
	}
	return savedTask{Task: Task{ID: mi.HashInfoBytes().HexString(), TorrentURL: url, Folder: canonical}}, raw.Bytes()
}

func TestBatchIntentOneCheckpointAndRollback(t *testing.T) {
	root := t.TempDir()
	e := testEngine(t, Config{DataDir: filepath.Join(root, "state")})
	ids := []string{"a", "b", "c"}
	e.mu.Lock()
	for _, id := range ids {
		j := &entry{savedTask: savedTask{Task: Task{ID: id, Folder: filepath.Join(root, id)}}}
		e.enqueueLocked(j)
		e.tasks[id] = j
	}
	if err := e.saveLocked(); err != nil {
		e.mu.Unlock()
		t.Fatal(err)
	}
	before := e.writtenSeq
	e.mu.Unlock()
	if failures := e.BatchPause(ids); len(failures) != 0 {
		t.Fatalf("batch pause failed: %v", failures)
	}
	e.mu.Lock()
	if e.writtenSeq != before+1 {
		t.Errorf("batch pause wrote %d checkpoints, want one", e.writtenSeq-before)
	}
	originalDir := e.dir
	e.dir = filepath.Join(root, "missing", "state")
	e.mu.Unlock()
	failures := e.BatchResume(ids)
	e.mu.Lock()
	e.dir = originalDir
	for _, id := range ids {
		if failures[id] == nil || !e.tasks[id].Policy.Paused {
			t.Errorf("failed save changed %s intent: error=%v paused=%v", id, failures[id], e.tasks[id].Policy.Paused)
		}
	}
	e.mu.Unlock()
	b, err := os.ReadFile(filepath.Join(originalDir, "tasks.json"))
	if err != nil {
		t.Fatal(err)
	}
	var saved checkpoint
	if err := json.Unmarshal(b, &saved); err != nil {
		t.Fatal(err)
	}
	for _, task := range saved.Tasks {
		if !task.Policy.Paused {
			t.Fatalf("durable batch intent lost for %s", task.ID)
		}
	}
	e.mu.Lock()
	before = e.checkpointSeq
	e.mu.Unlock()
	failures = e.BatchResume(ids)
	e.mu.Lock()
	if e.checkpointSeq != before+1 {
		t.Errorf("batch resume requested %d checkpoints, want one", e.checkpointSeq-before)
	}
	for i, id := range ids {
		if failures[id] == nil || e.tasks[id].Policy.Paused {
			t.Errorf("task %s lost its individual source error or durable resume", id)
		}
		if i > 0 && e.tasks[ids[i-1]].queueOrder >= e.tasks[id].queueOrder {
			t.Errorf("batch resume did not preserve request order: %v", ids)
		}
	}
	e.mu.Unlock()
}

func TestDeferredRestoreAndResumeDoNotHoldEngineLockOverHTTP(t *testing.T) {
	started := make(chan struct{}, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started <- struct{}{}
		<-r.Context().Done()
	}))
	defer server.Close()
	root := t.TempDir()
	config := Config{DataDir: filepath.Join(root, "state"), DeferRestore: true}
	task, _ := savedHTTPTask(t, server.URL, filepath.Join(root, "files"))
	if err := os.MkdirAll(task.Folder, 0o755); err != nil {
		t.Fatal(err)
	}
	e, err := newEngine(config, localConfig)
	if err != nil {
		t.Fatal(err)
	}
	e.mu.Lock()
	j := &entry{savedTask: task}
	j.Policy.Paused = true
	e.enqueueLocked(j)
	e.tasks[j.ID] = j
	if err := e.saveLocked(); err != nil {
		e.mu.Unlock()
		t.Fatal(err)
	}
	e.mu.Unlock()
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	e, err = newEngine(config, localConfig)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	if time.Since(start) > 2*time.Second {
		t.Fatal("deferred New blocked on torrent HTTP")
	}
	result := make(chan error, 1)
	go func() { result <- e.Resume(task.ID) }()
	select {
	case <-started:
	case err := <-result:
		t.Fatalf("resume ended before HTTP fetch: %v", err)
	case <-time.After(2 * time.Second):
		t.Fatal("resume did not start HTTP fetch")
	}
	paused := make(chan error, 1)
	go func() { paused <- e.Pause(task.ID) }()
	select {
	case err := <-paused:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("pause waited for HTTP fetch under engine lock")
	}
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled resume = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("pause did not cancel resume fetch")
	}
	if snap := e.Snapshot(); len(snap) != 1 || !snap[0].Paused || snap[0].Status != StatusPaused {
		t.Fatalf("canceled resume attached task: %+v", snap)
	}

	e.mu.Lock()
	e.tasks[task.ID].Policy.Paused = false
	if err := e.saveLocked(); err != nil {
		e.mu.Unlock()
		t.Fatal(err)
	}
	e.mu.Unlock()
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	start = time.Now()
	e, err = newEngine(config, localConfig)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	if time.Since(start) > 2*time.Second {
		t.Fatal("deferred New blocked on unpaused saved task HTTP")
	}
	e.StartRestore()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("deferred startup restore did not start")
	}
	closed := make(chan error, 1)
	go func() { closed <- e.Close() }()
	select {
	case err := <-closed:
		if err != nil && !strings.Contains(err.Error(), "context canceled") {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Close did not cancel deferred HTTP restore")
	}
}

func TestFailedPauseOrStopSaveKeepsInFlightStartRunning(t *testing.T) {
	for _, action := range []string{"pause", "stop"} {
		t.Run(action, func(t *testing.T) {
			started := make(chan struct{}, 1)
			release := make(chan struct{})
			var payload []byte
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				select {
				case started <- struct{}{}:
				default:
				}
				select {
				case <-release:
					_, _ = w.Write(payload)
				case <-r.Context().Done():
				}
			}))
			defer server.Close()

			root := t.TempDir()
			stateDir := filepath.Join(root, "state")
			task, raw := savedHTTPTask(t, server.URL, filepath.Join(root, "files"))
			payload = raw
			if err := os.MkdirAll(task.Folder, 0o755); err != nil {
				t.Fatal(err)
			}
			e, err := newEngine(Config{DataDir: stateDir, DeferRestore: true}, localConfig)
			if err != nil {
				t.Fatal(err)
			}
			defer e.Close()

			e.mu.Lock()
			j := &entry{savedTask: task}
			j.Policy.Paused = true
			e.enqueueLocked(j)
			e.tasks[j.ID] = j
			if err := e.saveLocked(); err != nil {
				e.mu.Unlock()
				t.Fatal(err)
			}
			e.mu.Unlock()

			resumed := make(chan error, 1)
			go func() { resumed <- e.Resume(task.ID) }()
			select {
			case <-started:
			case err := <-resumed:
				close(release)
				t.Fatalf("resume returned before HTTP fetch started: %v", err)
			case <-time.After(2 * time.Second):
				close(release)
				t.Fatal("resume did not reach HTTP fetch")
			}

			// Make the checkpoint save fail during Pause/Stop.
			e.mu.Lock()
			e.dir = filepath.Join(root, "missing", "state")
			e.mu.Unlock()
			var intentErr error
			if action == "pause" {
				intentErr = e.Pause(task.ID)
			} else {
				intentErr = e.Stop(task.ID)
			}
			e.mu.Lock()
			e.dir = stateDir
			e.mu.Unlock()
			if intentErr == nil {
				close(release)
				t.Fatalf("%s unexpectedly succeeded with broken checkpoint directory", action)
			}

			close(release)
			select {
			case err := <-resumed:
				if err != nil {
					t.Fatalf("in-flight resume failed after rolled-back %s: %v", action, err)
				}
			case <-time.After(2 * time.Second):
				t.Fatalf("in-flight resume did not finish after rolled-back %s", action)
			}

			e.mu.Lock()
			attached := e.tasks[task.ID] != nil && e.tasks[task.ID].torrent != nil
			e.mu.Unlock()
			snap := one(t, e)
			if !attached || snap.Paused || snap.ManuallyStopped || snap.TotalBytes != 1 {
				t.Fatalf("task stalled unattached after failed %s save: attached=%v snap=%+v", action, attached, snap)
			}
		})
	}
}
