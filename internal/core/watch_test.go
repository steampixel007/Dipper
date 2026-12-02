package core

import (
	"context"
	"math"
	"path/filepath"
	"testing"
	"time"
)

func TestWatchProgressPersistsAcrossReopenAndClearsOnComplete(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "core.db")
	now := time.Date(2026, 12, 2, 20, 0, 0, 0, time.UTC)

	c, err := Open(dbPath, Options{
		DownloadRoot:     filepath.Join(dir, "downloads"),
		DisableScheduler: true,
		Now:              func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	ctx := context.Background()
	const hash = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	if err := c.RecordTaskCompleted(ctx, []string{hash}); err != nil {
		t.Fatalf("RecordTaskCompleted: %v", err)
	}
	now = now.Add(5 * time.Minute)
	if err := c.RecordWatchProgress(ctx, hash, "", 754.5, 1440, false); err != nil {
		t.Fatalf("RecordWatchProgress mid: %v", err)
	}
	if err := c.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	c2, err := Open(dbPath, Options{
		DownloadRoot:     filepath.Join(dir, "downloads"),
		DisableScheduler: true,
		Now:              func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("Reopen: %v", err)
	}
	defer c2.Close()

	snap, err := c2.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(snap.Watch) != 1 {
		t.Fatalf("watch count = %d, want 1", len(snap.Watch))
	}
	got := snap.Watch[0]
	if got.TaskHash != hash || got.FileKey != "" {
		t.Fatalf("watch key = (%q, %q), want (%q, \"\")", got.TaskHash, got.FileKey, hash)
	}
	if got.PositionSec != 754.5 || got.DurationSec != 1440 || got.Watched {
		t.Fatalf("mid watch = %+v, want pos=754.5 dur=1440 watched=false", got)
	}
	if got.CompletedAt.IsZero() {
		t.Fatal("CompletedAt was not preserved across RecordWatchProgress")
	}

	// Completing playback sets Watched=true and clears stale resume position.
	now = now.Add(15 * time.Minute)
	if err := c2.RecordWatchProgress(ctx, hash, "", 1400, 1440, true); err != nil {
		t.Fatalf("RecordWatchProgress complete: %v", err)
	}
	// Replaying an already-watched episode mid-way keeps it watched.
	now = now.Add(time.Hour)
	if err := c2.RecordWatchProgress(ctx, hash, "", 300, 1440, false); err != nil {
		t.Fatalf("RecordWatchProgress replay: %v", err)
	}
	snap, err = c2.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot after complete: %v", err)
	}
	got = snap.Watch[0]
	if !got.Watched || got.PositionSec != 0 {
		t.Fatalf("watched record = %+v, want watched=true pos=0", got)
	}
	if got.CompletedAt.IsZero() || got.WatchedAt.IsZero() {
		t.Fatalf("timestamps missing: %+v", got)
	}
}

func TestWatchBatchAndPerFileIsolation(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 2, 21, 0, 0, 0, time.UTC)
	c, err := Open(filepath.Join(dir, "core.db"), Options{
		DownloadRoot:     filepath.Join(dir, "downloads"),
		DisableScheduler: true,
		Now:              func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer c.Close()

	ctx := context.Background()
	h1 := "1111111111111111111111111111111111111111"
	h2 := "2222222222222222222222222222222222222222"

	if err := c.RecordWatchProgress(ctx, h1, "ep01.mkv", 120, 1400, false); err != nil {
		t.Fatalf("RecordWatchProgress file: %v", err)
	}
	if err := c.RecordWatchProgress(ctx, h1, "", math.NaN(), -10, false); err != nil {
		t.Fatalf("RecordWatchProgress sanitize: %v", err)
	}
	if err := c.SetWatchedBatch(ctx, []string{h1, h2}, true); err != nil {
		t.Fatalf("SetWatchedBatch: %v", err)
	}
	if err := c.SetWatched(ctx, h2, "", false); err != nil {
		t.Fatalf("SetWatched false: %v", err)
	}

	snap, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	byKey := map[string]WatchRecord{}
	for _, w := range snap.Watch {
		byKey[w.TaskHash+"|"+w.FileKey] = w
	}
	if !byKey[h1+"|"].Watched {
		t.Fatalf("h1 task-level watched = false, want true")
	}
	if byKey[h1+"|ep01.mkv"].Watched || byKey[h1+"|ep01.mkv"].PositionSec != 120 {
		t.Fatalf("h1 file-level record = %+v, want isolated unwatched pos=120", byKey[h1+"|ep01.mkv"])
	}
	if byKey[h2+"|"].Watched || !byKey[h2+"|"].WatchedAt.IsZero() {
		t.Fatalf("h2 after unwatch = %+v, want watched=false zero WatchedAt", byKey[h2+"|"])
	}
	if err := c.RecordWatchProgress(ctx, "", "", 10, 100, false); err == nil {
		t.Fatal("expected error for empty task hash")
	}
}
