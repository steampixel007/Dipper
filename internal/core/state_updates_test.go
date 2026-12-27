package core

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func TestCompletionRefreshKeepsProgressAndFirstTimestamp(t *testing.T) {
	c := deliveryFixture(t, 120)
	ctx := t.Context()
	first, second := fmt.Sprintf("%040x", 1), fmt.Sprintf("%040x", 2)
	if err := c.RecordWatchProgress(ctx, first, "", 72, 1440, false); err != nil {
		t.Fatal(err)
	}
	initial, err := c.RefreshSince(0)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.RecordTaskCompleted(ctx, []string{first}); err != nil {
		t.Fatal(err)
	}
	if err := c.RecordTaskCompleted(ctx, []string{first, " ", second, second}); err != nil {
		t.Fatal(err)
	}
	update, err := c.RefreshSince(initial.Revision)
	if err != nil || update.State != nil || len(update.Progress) != 2 {
		t.Fatalf("two completions reloaded the library or lost updates: full=%v updates=%d err=%v", update.State != nil, len(update.Progress), err)
	}
	a, b := update.Progress[0], update.Progress[1]
	if a.TaskHash != first || a.PositionSec != 72 || a.DurationSec != 1440 || a.CompletedAt.IsZero() ||
		b.TaskHash != second || b.CompletedAt.IsZero() {
		t.Fatalf("incorrect completion records: %+v", update.Progress)
	}
	if err := c.RecordTaskCompleted(ctx, []string{first, second}); err != nil {
		t.Fatal(err)
	}
	snap, rev, err := c.SnapshotSince(0)
	if err != nil || rev != update.Revision || len(snap.Watch) != 2 || !snap.Watch[0].CompletedAt.Equal(a.CompletedAt) {
		t.Fatalf("duplicate completion changed the saved state: revision=%d err=%v", rev, err)
	}
}

func TestTaskChangesOnlyWriteAffectedItems(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "state.db")
	d := &fakeDownloader{}
	opts := Options{Downloader: d}
	c := openTest(t, path, opts)
	first, second := resource("1", 1, "Example - 01"), resource("2", 2, "Example - 02")
	sub := create(t, c, anime, group, Rule{}, []Resource{first, second}, []string{"1", "2"})
	hash := sub.Items["1"].Hash
	counts := installWriteAuditTriggers(t, c)
	if err := c.ResetTask(ctx, hash); err != nil {
		t.Fatal(err)
	}
	if state, _ := counts(); state != 0 {
		t.Errorf("reset rewrote the whole library %d times", state)
	}
	d.setHook(func(DownloadTask) error { return fakeFileConflict{path: "episode.mkv"} })
	if err := c.RetryPending(ctx); err == nil || current(t, c, sub.ID).Items["1"].Status != ItemSkipped {
		t.Fatal("reset did not expose the file conflict")
	}
	d.setHook(nil)
	if _, err := c.db.Exec(`CREATE TRIGGER block_retry BEFORE UPDATE ON core_tasks
		BEGIN SELECT RAISE(ABORT, 'reject task write'); END;`); err != nil {
		t.Fatal(err)
	}
	if err := c.RetryTask(ctx, hash); err == nil || current(t, c, sub.ID).Items["1"].Status != ItemSkipped {
		t.Fatal("failed retry published an uncommitted item")
	}
	if _, err := c.db.Exec(`DROP TRIGGER block_retry`); err != nil {
		t.Fatal(err)
	}
	counts = installWriteAuditTriggers(t, c)
	if err := c.RetryTask(ctx, hash); err != nil {
		t.Fatal(err)
	}
	if state, _ := counts(); state != 0 {
		t.Errorf("retry rewrote the whole library %d times", state)
	}
	removed, err := c.RemoveSubscriptionWithUndo(ctx, sub.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.RestoreSubscription(ctx, removed); err != nil {
		t.Fatal(err)
	}
	counts = installWriteAuditTriggers(t, c)
	if err := c.DeleteTask(ctx, sub.Items["2"].Hash); err != nil {
		t.Fatal(err)
	}
	if state, _ := counts(); state != 0 {
		t.Errorf("deletion rewrote the whole library %d times", state)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	got := current(t, openTest(t, path, opts), sub.ID)
	if got.Items["1"].Status != ItemDownloaded || got.Items["2"].Status != ItemSkipped ||
		sub.Items["2"].Status != ItemDownloaded || removed.Subscription.Items["2"].Status != ItemDownloaded {
		t.Fatal("retry or deletion changed a previous result or failed to survive restart")
	}
}

func TestResolutionOnlyCheckpointsNewResourcesAndDirectory(t *testing.T) {
	origin := torrentTestServer(t)
	rows := []Resource{
		{ID: "1", Title: "Example - 01", TorrentURL: origin + "/1"},
		{ID: "2", Title: "Example - 02", TorrentURL: origin + "/2"},
		{ID: "3", Title: "Example - 03", TorrentURL: origin + "/offline"},
	}
	path := filepath.Join(t.TempDir(), "state.db")
	opts := Options{
		Downloader: &fakeDownloader{},
		Feed:       func(context.Context, string, string) ([]Resource, error) { return rows, nil },
	}
	c := openTest(t, path, opts)
	sub := create(t, c, anime, group, Rule{}, nil, nil)
	counts := installWriteAuditTriggers(t, c)
	if err := c.Check(t.Context(), sub.ID); err == nil {
		t.Fatal("missing torrent error")
	}
	if state, _ := counts(); state != 2 {
		t.Errorf("new resources and first group directory required two checkpoints, got %d", state)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := openTest(t, path, opts)
	got := current(t, reopened, sub.ID)
	if got.Items["1"].Status != ItemDownloaded || got.Items["2"].Status != ItemDownloaded ||
		got.Items["1"].Hash == got.Items["2"].Hash || got.Items["3"].Attempts != 1 || got.Items["3"].NextRetry.IsZero() {
		t.Fatal("lost accepted tasks or retry state after restart")
	}
	state, err := reopened.Snapshot()
	if err != nil || len(state.Tasks) != 2 || len(state.Anime) != 1 || state.Tasks[0].Task.Directory == "" ||
		state.Tasks[0].Task.Directory != state.Anime[0].GroupDirectories[group.ID] ||
		state.Tasks[0].Task.Directory != state.Tasks[1].Task.Directory {
		t.Fatalf("resolved tasks lost the shared directory: %v", err)
	}
}

func TestDeliveryWritesOnlyOneLibraryCheckpoint(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	opts := Options{Downloader: &fakeDownloader{}}
	c := openTest(t, path, opts)
	rows := make([]Resource, 24)
	ids := make([]string, len(rows))
	for i := range rows {
		ids[i] = fmt.Sprint(i)
		rows[i] = resource(ids[i], i+1, fmt.Sprintf("[Test] Example - %02d", i+1))
	}
	counts := installWriteAuditTriggers(t, c)
	sub := create(t, c, anime, group, Rule{}, rows, ids)
	if state, tasks := counts(); state != 1 || tasks != len(rows)*2 {
		t.Fatalf("delivering %d releases rewrote the library %d times and wrote %d task records", len(rows), state, tasks)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := openTest(t, path, opts)
	got := current(t, reopened, sub.ID)
	for _, id := range ids {
		if item := got.Items[id]; !item.Read || item.Status != ItemDownloaded || item.Hash != sub.Items[id].Hash {
			t.Fatalf("lost acceptance for %s after restart: %+v", id, item)
		}
	}
	if err := reopened.DeleteTask(t.Context(), sub.Items[ids[0]].Hash); err != nil {
		t.Fatal(err)
	}
	if err := reopened.Close(); err != nil {
		t.Fatal(err)
	}
	got = current(t, openTest(t, path, opts), sub.ID)
	if got.Items[ids[0]].Status != ItemSkipped || got.Items[ids[1]].Status != ItemDownloaded {
		t.Fatal("a stale acceptance overwrote a later deletion")
	}
}

func TestCheckAndProgressRefreshSkipUnrelatedHistory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	now := time.Date(2026, 12, 27, 8, 0, 0, 0, time.UTC)
	episode := resource("1", 1, "Example - 01")
	var feedErr error
	opts := Options{
		Downloader: &fakeDownloader{},
		Now:        func() time.Time { return now },
		Feed:       func(context.Context, string, string) ([]Resource, error) { return []Resource{episode}, feedErr },
	}
	c := openTest(t, path, opts)
	sub := create(t, c, anime, group, Rule{}, []Resource{episode}, []string{episode.ID})
	ctx := t.Context()
	initial, err := c.RefreshSince(0)
	if err != nil {
		t.Fatal(err)
	}
	counts := installWriteAuditTriggers(t, c)
	hash := sub.Items[episode.ID].Hash
	for i := 1; i <= 2; i++ {
		if err := c.RecordWatchProgress(ctx, hash, "", float64(i*60), 1440, false); err != nil {
			t.Fatal(err)
		}
		if err := c.Check(ctx, sub.ID); err != nil {
			t.Fatal(err)
		}
	}
	now = now.Add(time.Minute)
	feedErr = errors.New("offline")
	if err := c.Check(ctx, sub.ID); !errors.Is(err, feedErr) {
		t.Fatalf("check returned %v", err)
	}
	update, err := c.RefreshSince(initial.Revision)
	if err != nil || update.State != nil || len(update.Progress) != 2 || update.Progress[0].PositionSec != 60 || update.Progress[1].PositionSec != 120 {
		t.Fatalf("check forced a library reload or lost playback: full=%v progress=%+v err=%v", update.State != nil, update.Progress, err)
	}
	if state, tasks := counts(); state != 0 || tasks != 0 {
		t.Fatalf("checks rewrote unrelated data: library=%d tasks=%d", state, tasks)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := openTest(t, path, opts)
	got := current(t, reopened, sub.ID)
	if !got.LastCheck.Equal(now) || !got.LastSuccess.Equal(now.Add(-time.Minute)) || got.Failures != 1 ||
		got.LastError != feedErr.Error() || !got.NextCheck.Equal(now.Add(time.Minute)) || !got.Items[episode.ID].Read {
		t.Fatalf("lost check status or accepted item on restart: %+v", got)
	}
	if err := reopened.RemoveSubscription(ctx, sub.ID); err != nil {
		t.Fatal(err)
	}
	create(t, reopened, anime, group, Rule{}, nil, nil)
	if err := reopened.Close(); err != nil {
		t.Fatal(err)
	}
	got = current(t, openTest(t, path, opts), sub.ID)
	if !got.LastCheck.IsZero() || got.LastError != "" || len(got.Items) != 0 {
		t.Fatal("an earlier follow leaked checks or items into its replacement")
	}
}
