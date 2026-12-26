package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func installWriteAuditTriggers(t *testing.T, c *Core) func() (stateUpdates, taskWrites int) {
	t.Helper()
	_, err := c.db.Exec(`
		CREATE TABLE IF NOT EXISTS _audit_writes (table_name TEXT NOT NULL);
		CREATE TRIGGER IF NOT EXISTS _audit_core_state_update AFTER UPDATE ON core_state BEGIN
			INSERT INTO _audit_writes(table_name) VALUES ('core_state');
		END;
		CREATE TRIGGER IF NOT EXISTS _audit_core_tasks_insert AFTER INSERT ON core_tasks BEGIN
			INSERT INTO _audit_writes(table_name) VALUES ('core_tasks');
		END;
		CREATE TRIGGER IF NOT EXISTS _audit_core_tasks_update AFTER UPDATE ON core_tasks BEGIN
			INSERT INTO _audit_writes(table_name) VALUES ('core_tasks');
		END;
		DELETE FROM _audit_writes;
	`)
	if err != nil {
		t.Fatalf("install write audit triggers: %v", err)
	}
	return func() (stateUpdates, taskWrites int) {
		t.Helper()
		c.mu.Lock()
		defer c.mu.Unlock()
		if err := c.db.QueryRow(`SELECT COUNT(*) FROM _audit_writes WHERE table_name='core_state'`).Scan(&stateUpdates); err != nil {
			t.Fatalf("count core_state updates: %v", err)
		}
		if err := c.db.QueryRow(`SELECT COUNT(*) FROM _audit_writes WHERE table_name='core_tasks'`).Scan(&taskWrites); err != nil {
			t.Fatalf("count core_tasks writes: %v", err)
		}
		return stateUpdates, taskWrites
	}
}

func TestReadOnlyPathsAndWatchWritesDoNotRewriteCoreState(t *testing.T) {
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	dl := &fakeDownloader{}
	c := openTest(t, filepath.Join(t.TempDir(), "state.db"), Options{
		Downloader: dl,
		Now:        func() time.Time { return now },
	})
	ctx := context.Background()
	hash := fmt.Sprintf("%040x", 1)
	res := Resource{ID: "ep-1", Title: "[Sub] Show - 01 [1080P]", Magnet: "magnet:?xt=urn:btih:" + hash}
	sub, err := c.CreateSubscription(ctx, Anime{ID: "a1", Title: "Show"}, Group{ID: "g1", Name: "Sub"}, Rule{}, []Resource{res}, []string{"ep-1"})
	if err != nil {
		t.Fatalf("CreateSubscription: %v", err)
	}

	counts := installWriteAuditTriggers(t, c)
	_, rev, err := c.SnapshotSince(0)
	if err != nil {
		t.Fatalf("SnapshotSince(0): %v", err)
	}

	check, _, stop, err := c.beginCheck(ctx, sub.ID)
	if err != nil || check.sub.ID != sub.ID {
		t.Fatalf("beginCheck: %+v, %v", check.sub, err)
	}
	stop()
	watchCtx, cleanup, err := c.watchSubscription(ctx, sub.ID, sub.Revision)
	if err != nil || watchCtx == nil {
		t.Fatalf("watchSubscription: %v", err)
	}
	cleanup()
	if _, err := c.GetSettings(); err != nil {
		t.Fatalf("GetSettings: %v", err)
	}
	if _, err := c.Subscriptions(); err != nil {
		t.Fatalf("Subscriptions: %v", err)
	}
	if _, err := c.ListTasks(); err != nil {
		t.Fatalf("ListTasks: %v", err)
	}
	if _, err := c.Anime(); err != nil {
		t.Fatalf("Anime: %v", err)
	}
	if _, err := c.PreviewDirectory(Anime{ID: "a2", Title: "Other"}); err != nil {
		t.Fatalf("PreviewDirectory: %v", err)
	}
	c.recoverRemoval(ctx, hash, true)

	stateUpdates, taskWrites := counts()
	if stateUpdates != 0 || taskWrites != 0 {
		t.Fatalf("read-only operations wrote database: core_state=%d core_tasks=%d", stateUpdates, taskWrites)
	}
	if snap, nextRev, err := c.SnapshotSince(rev); err != nil || snap != nil || nextRev != rev {
		t.Fatalf("read-only operations bumped revision: snap=%v rev=%d->%d err=%v", snap, rev, nextRev, err)
	}

	// Watch table mutations must advance revision without rewriting core_state.
	if err := c.RecordTaskCompleted(ctx, []string{hash}); err != nil {
		t.Fatalf("RecordTaskCompleted: %v", err)
	}
	snap, nextRev, err := c.SnapshotSince(rev)
	if err != nil || snap == nil || nextRev <= rev || len(snap.Watch) != 1 || snap.Watch[0].CompletedAt.IsZero() {
		t.Fatalf("RecordTaskCompleted snapshot: snap=%+v rev=%d->%d err=%v", snap, rev, nextRev, err)
	}
	rev = nextRev

	// Repeating RecordTaskCompleted for an already-completed hash is a no-op.
	if err := c.RecordTaskCompleted(ctx, []string{hash}); err != nil {
		t.Fatalf("repeat RecordTaskCompleted: %v", err)
	}
	if snap, nextRev, err := c.SnapshotSince(rev); err != nil || snap != nil || nextRev != rev {
		t.Fatalf("no-op RecordTaskCompleted bumped revision: snap=%v rev=%d->%d err=%v", snap, rev, nextRev, err)
	}

	now = now.Add(5 * time.Second)
	if err := c.RecordWatchProgress(ctx, hash, "", 120, 1440, false); err != nil {
		t.Fatalf("RecordWatchProgress: %v", err)
	}
	snap, nextRev, err = c.SnapshotSince(rev)
	if err != nil || snap == nil || nextRev <= rev || snap.Watch[0].PositionSec != 120 {
		t.Fatalf("RecordWatchProgress snapshot: snap=%+v rev=%d->%d err=%v", snap, rev, nextRev, err)
	}
	rev = nextRev

	changes, err := c.SetWatchedTargetsWithUndo(ctx, []WatchTarget{{TaskHash: hash}}, true)
	if err != nil || len(changes) != 1 {
		t.Fatalf("SetWatchedTargetsWithUndo: %+v, %v", changes, err)
	}
	if skipped, err := c.RestoreWatchedTargets(ctx, changes); err != nil || skipped != 0 {
		t.Fatalf("RestoreWatchedTargets: skipped=%d err=%v", skipped, err)
	}
	if err := c.SetWatched(ctx, hash, "", true); err != nil {
		t.Fatalf("SetWatched: %v", err)
	}

	stateUpdates, taskWrites = counts()
	if stateUpdates != 0 || taskWrites != 0 {
		t.Fatalf("watch mutations rewrote unrelated tables: core_state=%d core_tasks=%d", stateUpdates, taskWrites)
	}
}

func TestStartupReplaySkipsRedundantWritesForAcceptedTasks(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "state.db")
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)

	const taskCount = 12
	resources := make([]Resource, 0, taskCount)
	selected := make([]string, 0, taskCount)
	for i := range taskCount {
		hash := fmt.Sprintf("%040x", i+1)
		id := fmt.Sprintf("ep-%02d", i+1)
		resources = append(resources, Resource{
			ID:     id,
			Title:  fmt.Sprintf("[Sub] Show - %02d [1080P]", i+1),
			Magnet: "magnet:?xt=urn:btih:" + hash,
		})
		selected = append(selected, id)
	}

	initialDL := &fakeDownloader{}
	c1, err := Open(dbPath, Options{
		DownloadRoot:     filepath.Join(dir, "downloads"),
		Downloader:       initialDL,
		DisableScheduler: true,
		Now:              func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("Open initial: %v", err)
	}
	ctx := context.Background()
	sub, err := c1.CreateSubscription(ctx, Anime{ID: "a1", Title: "Show"}, Group{ID: "g1", Name: "Sub"}, Rule{}, resources, selected)
	if err != nil {
		t.Fatalf("CreateSubscription: %v", err)
	}
	if err := c1.Close(); err != nil {
		t.Fatalf("Close initial: %v", err)
	}

	// Reopen and run Start() replay: every accepted task must reach Ensure,
	// with zero core_state updates, zero core_tasks rewrites, and unchanged revision.
	replayDL := &fakeDownloader{}
	c2, err := Open(dbPath, Options{
		DownloadRoot:     filepath.Join(dir, "downloads"),
		Downloader:       replayDL,
		DisableScheduler: true,
		Now:              func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("Open replay: %v", err)
	}
	defer c2.Close()

	counts := installWriteAuditTriggers(t, c2)
	_, revBefore, err := c2.SnapshotSince(0)
	if err != nil {
		t.Fatalf("SnapshotSince before Start: %v", err)
	}
	if err := c2.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	c2.wg.Wait()

	if got := replayDL.count(); got != taskCount {
		t.Fatalf("replay Ensure calls = %d, want %d", got, taskCount)
	}
	stateUpdates, taskWrites := counts()
	if stateUpdates != 0 || taskWrites != 0 {
		t.Fatalf("startup replay wrote database for already-accepted tasks: core_state=%d core_tasks=%d", stateUpdates, taskWrites)
	}
	if snap, revAfter, err := c2.SnapshotSince(revBefore); err != nil || snap != nil || revAfter != revBefore {
		t.Fatalf("startup replay bumped revision: snap=%v rev=%d->%d err=%v", snap, revBefore, revAfter, err)
	}

	// If a replay fails on one task, core_tasks must still record the error
	// without rewriting core_state when no subscription item is pending.
	failHash := fmt.Sprintf("%040x", 1)
	replayDL.setHook(func(task DownloadTask) error {
		if task.Hash == failHash {
			return errors.New("temporary replay failure")
		}
		return nil
	})
	if err := c2.flush(ctx, "", true, true); err == nil {
		t.Fatal("expected replay error for failed task")
	}
	stateUpdates, taskWrites = counts()
	if stateUpdates != 0 {
		t.Fatalf("failed replay with no pending items rewrote core_state %d times", stateUpdates)
	}
	if taskWrites != 1 {
		t.Fatalf("failed replay task writes = %d, want 1", taskWrites)
	}
	tasks, err := c2.ListTasks()
	if err != nil {
		t.Fatalf("ListTasks: %v", err)
	}
	if tasks[0].LastError != "temporary replay failure" || tasks[0].NextRetry.IsZero() {
		t.Fatalf("failed replay error not persisted: %+v", tasks[0])
	}

	// Clearing the failure and also having a pending item must update both task and item.
	replayDL.setHook(nil)
	if err := c2.transaction(ctx, func(_ *sql.Tx, s *diskState) error {
		current := s.Subscriptions[sub.ID]
		item := current.Items["ep-02"]
		item.Status = ItemPending
		item.Read = false
		current.Items["ep-02"] = item
		s.Subscriptions[sub.ID] = current
		return nil
	}); err != nil {
		t.Fatalf("inject pending item: %v", err)
	}
	if err := c2.flush(ctx, "", true, true); err != nil {
		t.Fatalf("recovery replay flush: %v", err)
	}
	snap, err := c2.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot after recovery: %v", err)
	}
	if snap.Tasks[0].LastError != "" || !snap.Tasks[0].NextRetry.IsZero() {
		t.Fatalf("recovered task kept stale error: %+v", snap.Tasks[0])
	}
	if snap.Subscriptions[0].Items["ep-02"].Status != ItemDownloaded {
		t.Fatalf("pending item for accepted task was not advanced: %+v", snap.Subscriptions[0].Items["ep-02"])
	}
}
