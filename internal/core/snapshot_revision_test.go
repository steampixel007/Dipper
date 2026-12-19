package core

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
)

func TestSnapshotSinceCommittedChanges(t *testing.T) {
	dir := t.TempDir()
	c, err := Open(filepath.Join(dir, "state.db"), Options{DownloadRoot: dir, DisableScheduler: true})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	initial, revision, err := c.SnapshotSince(0)
	if err != nil || initial == nil || revision == 0 {
		t.Fatalf("initial snapshot: %v, %d, %v", initial, revision, err)
	}
	unchanged := func() {
		t.Helper()
		state, got, err := c.SnapshotSince(revision)
		if err != nil || state != nil || got != revision {
			t.Fatalf("unchanged snapshot: %v, %d, %v", state, got, err)
		}
	}
	unchanged()
	rollback := errors.New("rollback")
	if err := c.transaction(context.Background(), func(_ *sql.Tx, _ *diskState) error { return rollback }); !errors.Is(err, rollback) {
		t.Fatal(err)
	}
	unchanged()
	if err := c.RecordWatchProgress(context.Background(), "task", "episode.mkv", 30, 100, false); err != nil {
		t.Fatal(err)
	}
	state, next, err := c.SnapshotSince(revision)
	if err != nil || state == nil || next == revision || len(state.Watch) != 1 || state.Watch[0].PositionSec != 30 {
		t.Fatalf("watch change missing from snapshot: %v, %d, %v", state, next, err)
	}
	revision = next
	unchanged()
}
