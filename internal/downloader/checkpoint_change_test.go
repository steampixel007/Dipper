package downloader

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestPeriodicCheckpointOnlyWritesChanges(t *testing.T) {
	folder := t.TempDir()
	first := &entry{queueOrder: 1, savedTask: savedTask{Task: Task{ID: "first"}, AppliedExtra: []string{"old"}}}
	second := &entry{queueOrder: 2, savedTask: savedTask{Task: Task{ID: "second"}}}
	e := &Engine{dir: folder, tasks: map[string]*entry{"first": first, "second": second}}
	path := filepath.Join(folder, "tasks.json")
	if err := e.saveChangedLocked(); err != nil {
		t.Fatal(err)
	}
	stamp := time.Unix(1000000000, 0)
	if err := os.Chtimes(path, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	if err := e.saveChangedLocked(); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil || !info.ModTime().Equal(stamp) {
		t.Fatalf("idle tick rewrote checkpoint: %v, %v", info, err)
	}
	first.AppliedExtra[0] = "new"
	first.queueOrder = 3
	first.CompletedBytes = 42
	if err := e.saveChangedLocked(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var state checkpoint
	if err := json.Unmarshal(data, &state); err != nil {
		t.Fatal(err)
	}
	if len(state.Tasks) != 2 || state.Tasks[1].ID != "first" || state.Tasks[1].CompletedBytes != 42 || state.Tasks[1].AppliedExtra[0] != "new" {
		t.Fatalf("changed checkpoint: %+v", state)
	}
	e.dir = filepath.Join(folder, "missing")
	first.Complete = true
	e.checkpointErr = e.saveChangedLocked()
	if e.checkpointErr == nil {
		t.Fatal("expected checkpoint write error")
	}
	e.dir = folder
	if err := e.saveChangedLocked(); err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &state); err != nil || !state.Tasks[1].Complete {
		t.Fatalf("failed checkpoint was not retried: %+v, %v", state, err)
	}
}
