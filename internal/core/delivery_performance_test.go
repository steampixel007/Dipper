package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

func deliveryFixture(t testing.TB, count int) *Core {
	t.Helper()
	dir := t.TempDir()
	c, err := Open(filepath.Join(dir, "core.db"), Options{DownloadRoot: dir, DisableScheduler: true, Downloader: &fakeDownloader{}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := c.Close(); err != nil {
			t.Error(err)
		}
	})
	ctx := context.Background()
	err = c.transaction(ctx, func(tx *sql.Tx, state *diskState) error {
		sub := Subscription{ID: SubscriptionID(anime.ID, group.ID), Anime: anime, Group: group, Revision: 1, Items: make(map[string]Item, count)}
		for i := range count {
			r := resource(fmt.Sprint(i), i+1, fmt.Sprintf("[Test] Example - %02d [1080p].mkv", i+1))
			hash, err := ResourceHash(r)
			if err != nil {
				return err
			}
			sub.Items[r.ID] = Item{Hash: hash, Resource: r, Status: ItemDownloaded, Read: true}
			task := DownloadTask{Hash: hash, SubscriptionID: sub.ID, AnimeID: anime.ID, Resource: r, Directory: dir}
			if err := c.saveTask(ctx, tx, TaskRecord{Task: task, Accepted: true}); err != nil {
				return err
			}
		}
		state.Subscriptions[sub.ID] = sub
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func BenchmarkIdleDelivery(b *testing.B) {
	for _, size := range []int{120, 1200} {
		b.Run(fmt.Sprint(size), func(b *testing.B) {
			c := deliveryFixture(b, size)
			b.ReportAllocs()
			for b.Loop() {
				if err := c.flush(context.Background(), "", false, false); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkTaskLibrary(b *testing.B) {
	for _, size := range []int{120, 1200, 5760} {
		b.Run(fmt.Sprint(size), func(b *testing.B) {
			for _, action := range []string{"Snapshot", "WithWatch", "ProgressAndSnapshot", "DeleteAndRefresh"} {
				b.Run(action, func(b *testing.B) {
					benchmarkTaskLibrary(b, size, action)
				})
			}
		})
	}
}

func benchmarkTaskLibrary(b *testing.B, size int, action string) {
	ctx := b.Context()
	var c *Core
	withWatch := action == "WithWatch" || action == "ProgressAndSnapshot"
	hash := fmt.Sprintf("%040x", 17)
	for i := 0; b.Loop(); i++ {
		if i == 0 || (action == "DeleteAndRefresh" && i%size == 0) {
			b.StopTimer()
			if c != nil {
				if err := c.Close(); err != nil {
					b.Fatal(err)
				}
			}
			c = deliveryFixture(b, size)
			if withWatch {
				addWatchHistory(b, c, size)
			}
			if _, err := c.Snapshot(); err != nil {
				b.Fatal(err)
			}
			b.StartTimer()
		}
		want := size
		if action == "DeleteAndRefresh" {
			want -= i%size + 1
			if err := c.DeleteTask(ctx, fmt.Sprintf("%040x", i%size+1)); err != nil {
				b.Fatal(err)
			}
		}
		if action == "ProgressAndSnapshot" {
			if err := c.RecordWatchProgress(ctx, hash, "", float64(i), 1200, false); err != nil {
				b.Fatal(err)
			}
		}
		state, err := c.Snapshot()
		if err != nil || len(state.Tasks) != want || (withWatch && len(state.Watch) != size) {
			b.Fatalf("snapshot: %d tasks, %d watch records, %v", len(state.Tasks), len(state.Watch), err)
		}
	}
}

func addWatchHistory(t testing.TB, c *Core, size int) {
	t.Helper()
	hashes := make([]string, size)
	for i := range hashes {
		hashes[i] = fmt.Sprintf("%040x", i+1)
	}
	if err := c.RecordTaskCompleted(t.Context(), hashes); err != nil {
		t.Fatal(err)
	}
}

func TestWatchSnapshotReusesUnchangedHistory(t *testing.T) {
	c := deliveryFixture(t, 0)
	addWatchHistory(t, c, 240)
	hash := fmt.Sprintf("%040x", 1)
	allocs := testing.AllocsPerRun(3, func() {
		state, err := c.Snapshot()
		if err != nil || len(state.Watch) != 240 || state.Watch[0].TaskHash != hash || state.Watch[0].CompletedAt.IsZero() {
			t.Fatalf("incorrect watch history: %d entries, %v", len(state.Watch), err)
		}
		state.Watch[0] = WatchRecord{}
	})
	if allocs > 100 {
		t.Fatalf("reading 240 unchanged watch records allocated %.0f times", allocs)
	}
	position := 0.0
	allocs = testing.AllocsPerRun(3, func() {
		position++
		if err := c.RecordWatchProgress(t.Context(), hash, "", position, 1200, false); err != nil {
			t.Fatal(err)
		}
		state, err := c.Snapshot()
		if err != nil || len(state.Watch) != 240 || state.Watch[0].PositionSec != position {
			t.Fatalf("lost progress at %.0f seconds: %v", position, err)
		}
	})
	if allocs > 300 {
		t.Fatalf("updating one of 240 watch records allocated %.0f times", allocs)
	}
	if err := c.SetWatched(t.Context(), hash, "", true); err != nil {
		t.Fatal(err)
	}
	if state, err := c.Snapshot(); err != nil || len(state.Watch) != 240 || !state.Watch[0].Watched || state.Watch[0].CompletedAt.IsZero() {
		t.Fatalf("missing watched mark or original completion: %v", err)
	}
	targets := []WatchTarget{{TaskHash: hash, FileKey: "b.mkv"}, {TaskHash: hash, FileKey: "a.mkv"}}
	changes, err := c.SetWatchedTargetsWithUndo(t.Context(), targets, true)
	if err != nil {
		t.Fatal(err)
	}
	marked, err := c.Snapshot()
	if err != nil || len(marked.Watch) != 242 || marked.Watch[1].FileKey != "a.mkv" || marked.Watch[2].FileKey != "b.mkv" {
		t.Fatalf("incorrect file order after marking: %d records, %v", len(marked.Watch), err)
	}
	if skipped, err := c.RestoreWatchedTargets(t.Context(), changes); err != nil || skipped != 0 {
		t.Fatalf("undo skipped %d tasks: %v", skipped, err)
	}
	restored, err := c.Snapshot()
	if err != nil || len(restored.Watch) != 240 || restored.Watch[1].TaskHash == hash || marked.Watch[1].FileKey != "a.mkv" {
		t.Fatalf("incorrect file history after undo: %d records, %v", len(restored.Watch), err)
	}
}

func TestTaskListReusesUnchangedRecords(t *testing.T) {
	c := deliveryFixture(t, 240)
	ctx := t.Context()
	before, err := c.ListTasks()
	if err != nil {
		t.Fatal(err)
	}
	if len(before) != 240 {
		t.Fatalf("initial list: %d tasks", len(before))
	}
	first := before[0]
	before[0].Task.Directory = "changed by reader"
	err = c.RemoveTask(ctx, before[1].Task.Hash, false, func() (bool, error) {
		during, err := c.ListTasks()
		if err != nil || len(during) != 240 || !during[1].Removing {
			t.Fatalf("missing removal intent: %d tasks, %v", len(during), err)
		}
		return true, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	allocs := testing.AllocsPerRun(3, func() {
		got, err := c.ListTasks()
		if err != nil || len(got) != 239 || got[0].Task.Directory != first.Task.Directory ||
			got[1].Task.Hash != before[2].Task.Hash || got[238].Task.Hash != before[239].Task.Hash {
			t.Fatalf("incorrect ordered list after delete: %d tasks, %v", len(got), err)
		}
	})
	if allocs > 100 {
		t.Fatalf("listing 239 unchanged tasks allocated %.0f times", allocs)
	}
}

func TestTaskListTracksCommittedChanges(t *testing.T) {
	c := deliveryFixture(t, 120)
	ctx := t.Context()
	initial, err := c.Snapshot()
	if err != nil || len(initial.Tasks) != 120 {
		t.Fatalf("initial snapshot: %d tasks, %v", len(initial.Tasks), err)
	}
	task := initial.Tasks[10]
	hash := task.Task.Hash
	cancel := errors.New("rollback")
	err = c.writeTx(ctx, func(tx *sql.Tx) error {
		task.LastError = "not committed"
		if err := c.saveTask(ctx, tx, task); err != nil {
			return err
		}
		return cancel
	})
	if !errors.Is(err, cancel) {
		t.Fatal(err)
	}
	check := func(want int) {
		t.Helper()
		got, err := c.ListTasks()
		if err != nil || len(got) != want {
			t.Fatalf("list: %d tasks, want %d, %v", len(got), want, err)
		}
		for i, record := range got {
			if record.Task.Hash != fmt.Sprintf("%040x", i+1) || !record.Accepted || record.Removing || record.LastError != "" {
				t.Fatalf("unexpected task at %d: %+v", i, record)
			}
		}
	}
	check(120)
	if err := c.ResetTask(ctx, hash); err != nil {
		t.Fatal(err)
	}
	if list, err := c.ListTasks(); err != nil || len(list) != 119 || list[10].Task.Hash != initial.Tasks[11].Task.Hash {
		t.Fatalf("after reset: %d tasks, %v", len(list), err)
	}
	if err := c.RetryPending(ctx); err != nil {
		t.Fatal(err)
	}
	check(120)
	if initial.Tasks[10].Task.Hash != hash || initial.Tasks[10].Attempts != 0 {
		t.Fatal("reset changed the previous snapshot")
	}
	var rows []Resource
	var ids []string
	for i := 121; i <= 200; i++ {
		id := fmt.Sprint(i)
		rows = append(rows, resource(id, i, "Example - "+id))
		ids = append(ids, id)
	}
	if _, err := c.DownloadExisting(ctx, SubscriptionID(anime.ID, group.ID), rows, ids); err != nil {
		t.Fatal(err)
	}
	check(200)
}

func BenchmarkLibraryChanges(b *testing.B) {
	const size = 1200
	for _, action := range []string{"CompleteAndRefresh", "DeleteTask"} {
		b.Run(action, func(b *testing.B) {
			ctx := b.Context()
			b.ReportAllocs()
			var c *Core
			var revision uint64
			for i := 0; b.Loop(); i++ {
				if i%size == 0 {
					b.StopTimer()
					if c != nil {
						if err := c.Close(); err != nil {
							b.Fatal(err)
						}
					}
					c = deliveryFixture(b, size)
					initial, err := c.RefreshSince(0)
					if err != nil {
						b.Fatal(err)
					}
					revision = initial.Revision
					b.StartTimer()
				}
				hash := fmt.Sprintf("%040x", i%size+1)
				if action == "DeleteTask" {
					if err := c.DeleteTask(ctx, hash); err != nil {
						b.Fatal(err)
					}
					continue
				}
				if err := c.RecordTaskCompleted(ctx, []string{hash}); err != nil {
					b.Fatal(err)
				}
				update, err := c.RefreshSince(revision)
				if err != nil || update.Revision == revision {
					b.Fatalf("completion refresh: revision %d, %v", update.Revision, err)
				}
				revision = update.Revision
			}
		})
	}
}

func TestKnownFeedOnlyCommitsCheckResult(t *testing.T) {
	c := deliveryFixture(t, 120)
	ctx := t.Context()
	id := SubscriptionID(anime.ID, group.ID)
	c.opts.Feed = func(context.Context, string, string) ([]Resource, error) {
		return []Resource{resource("0", 1, "[Test] Example - 01 [1080p].mkv")}, nil
	}
	var before deliverySnapshot
	if err := before.refresh(c, false); err != nil {
		t.Fatal(err)
	}
	counts := installWriteAuditTriggers(t, c)
	if err := c.Check(ctx, id); err != nil {
		t.Fatal(err)
	}
	if state, tasks := counts(); state != 0 || tasks != 0 {
		t.Errorf("known feed wrote state %d times and tasks %d times", state, tasks)
	}
	var after deliverySnapshot
	if c.deliveryCache == nil {
		t.Error("known feed discarded the delivery cache")
	}
	if err := after.refresh(c, false); err != nil {
		t.Fatal(err)
	}
	if after.revision != before.revision+1 {
		t.Fatalf("known feed committed %d changes, want one check", after.revision-before.revision)
	}
	sub := current(t, c, id)
	if len(sub.Items) != 120 || sub.LastSuccess.IsZero() ||
		!after.Subscriptions[0].NextCheck.Equal(sub.LastSuccess.Add(c.opts.Interval)) ||
		!before.Subscriptions[0].NextCheck.IsZero() {
		t.Fatalf("incorrect check deadlines: before %v after %v", before.Subscriptions[0].NextCheck, after.Subscriptions[0].NextCheck)
	}
	settings, err := c.GetSettings()
	if err != nil {
		t.Fatal(err)
	}
	settings.UploadLimitBytes++
	c.opts.Feed = func(context.Context, string, string) ([]Resource, error) {
		return nil, c.SetSettings(settings)
	}
	if err := c.Check(ctx, id); err != nil {
		t.Fatal(err)
	}
	if got, err := c.GetSettings(); err != nil || got.UploadLimitBytes != settings.UploadLimitBytes {
		t.Fatalf("check overwrote concurrent upload limit: %d, %v", got.UploadLimitBytes, err)
	}
}

func TestIdleDeliverySkipsCompletedHistory(t *testing.T) {
	c := deliveryFixture(t, 120)
	ctx := t.Context()
	flush := func() {
		if err := c.flush(ctx, "", false, false); err != nil {
			t.Fatal(err)
		}
	}
	flush()
	if err := c.RecordWatchProgress(ctx, "playing", "", 12, 100, false); err != nil {
		t.Fatal(err)
	}
	if allocs := testing.AllocsPerRun(5, flush); allocs > 12 {
		t.Errorf("idle delivery with 120 accepted tasks allocated %.0f times", allocs)
	}
	dl := c.opts.Downloader.(*fakeDownloader)
	if err := c.flush(ctx, "", true, true); err != nil || dl.count() != 120 {
		t.Fatalf("startup replay submitted %d of 120 tasks: %v", dl.count(), err)
	}
	id := SubscriptionID(anime.ID, group.ID)
	next := resource("new", 121, "Example - 121")
	if _, err := c.DownloadExisting(ctx, id, []Resource{next}, []string{next.ID}); err != nil || dl.count() != 121 {
		t.Fatalf("new intent after idle pass: %d submissions, %v", dl.count(), err)
	}
}

func TestStartupReadsAcceptedTasksOnce(t *testing.T) {
	const count = 120
	// AllocsPerRun starts one fresh core for warmup and one for measurement.
	cores := []*Core{deliveryFixture(t, count), deliveryFixture(t, count)}
	replays := []*Core{deliveryFixture(t, count), deliveryFixture(t, count), deliveryFixture(t, count)}
	startup := testing.AllocsPerRun(1, func() {
		c := cores[0]
		cores = cores[1:]
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		c.wg.Wait()
		if got := c.opts.Downloader.(*fakeDownloader).count(); got != count {
			t.Fatalf("startup replay submitted %d of %d tasks", got, count)
		}
	})
	replay := testing.AllocsPerRun(2, func() {
		// Compare cold reads on both paths, including the warmup run.
		replayCore := replays[0]
		replays = replays[1:]
		if err := replayCore.flush(t.Context(), "", true, true); err != nil {
			t.Fatal(err)
		}
	})
	if startup > replay*1.25 {
		t.Fatalf("startup allocated %.0f times for %d accepted tasks, a single replay allocated %.0f", startup, count, replay)
	}
}

func BenchmarkCreateSeason(b *testing.B) {
	for _, size := range []int{48, 240} {
		b.Run(fmt.Sprint(size), func(b *testing.B) {
			benchmarkCreateSeason(b, size, 0, "")
		})
	}
	b.Run("TorrentOnly", func(b *testing.B) {
		benchmarkCreateSeason(b, 24, 1200, torrentTestServer(b))
	})
}

func torrentTestServer(t testing.TB) string {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/offline" {
			http.Error(w, "offline", http.StatusServiceUnavailable)
			return
		}
		name := r.URL.Path[1:] + ".mkv"
		fmt.Fprintf(w, "d4:infod6:lengthi1e4:name%d:%see", len(name), name)
	}))
	t.Cleanup(server.Close)
	return server.URL
}

func benchmarkCreateSeason(b *testing.B, size, history int, origin string) {
	var rows []Resource
	var ids []string
	for i := range size {
		r := resource(fmt.Sprint(i), i+1, fmt.Sprintf("[Group] Example - %02d [1080p].mkv", i+1))
		if origin != "" {
			r.Magnet, r.TorrentURL = "", origin+"/"+r.ID
		}
		rows = append(rows, r)
		ids = append(ids, r.ID)
	}
	b.ReportAllocs()
	for b.Loop() {
		b.StopTimer()
		c := deliveryFixture(b, history)
		b.StartTimer()
		_, err := c.CreateSubscription(context.Background(), Anime{ID: "new", Title: "Example"}, group, Rule{}, rows, ids)
		if err != nil {
			b.Fatal(err)
		}
		b.StopTimer()
		if err := c.Close(); err != nil {
			b.Fatal(err)
		}
		b.StartTimer()
	}
}

func TestSeasonOnlyCommitsIntentAndAcceptances(t *testing.T) {
	c := deliveryFixture(t, 0)
	rows := []Resource{resource("a", 1, "Example - 01"), resource("b", 2, "Example - 02")}
	_, before, err := c.SnapshotSince(0)
	if err != nil {
		t.Fatal(err)
	}
	sub, err := c.CreateSubscription(context.Background(), Anime{ID: "new", Title: "Example"}, group, Rule{}, rows, []string{"a", "b"})
	if err != nil {
		t.Fatal(err)
	}
	state, after, err := c.SnapshotSince(before)
	if err != nil || state == nil || len(state.Tasks) != 2 || !state.Tasks[0].Accepted || !state.Tasks[1].Accepted || !sub.Items["a"].Read || !sub.Items["b"].Read {
		t.Fatalf("missing accepted releases: %+v, %v", sub, err)
	}
	if after-before != 3 {
		t.Fatalf("two new releases committed %d transactions, want one intent and two acceptances", after-before)
	}
}

func TestDeliveryPreservesInterveningEdits(t *testing.T) {
	c := deliveryFixture(t, 0)
	ctx := t.Context()
	id := SubscriptionID(anime.ID, group.ID)
	c.opts.Downloader.(*fakeDownloader).setHook(func(task DownloadTask) error {
		return c.UpdateRule(ctx, id, Rule{All: []string{"keep"}})
	})
	rows := []Resource{resource("a", 1, "Example - 01"), resource("b", 2, "Example - 02")}
	if _, err := c.CreateSubscription(ctx, Anime{ID: "new", Title: "Example"}, group, Rule{}, rows, []string{"a", "b"}); err != nil {
		t.Fatal(err)
	}
	state, err := c.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	for _, sub := range state.Subscriptions {
		if sub.ID == id && sub.Revision == 3 && len(sub.Rule.All) == 1 && sub.Rule.All[0] == "keep" {
			return
		}
	}
	t.Fatal("a delivery overwrote an edit committed during Ensure")
}

func TestWatchChangesRefreshOnlyAffectedRecords(t *testing.T) {
	c := deliveryFixture(t, 120)
	ctx := t.Context()
	start, err := c.RefreshSince(0)
	if err != nil {
		t.Fatal(err)
	}
	hash := fmt.Sprintf("%040x", 1)
	targets := []WatchTarget{{TaskHash: hash}, {TaskHash: hash, FileKey: "episode.mkv"}}
	changes, err := c.SetWatchedTargetsWithUndo(ctx, targets, true)
	if err != nil {
		t.Fatal(err)
	}
	marked, err := c.RefreshSince(start.Revision)
	if err != nil || marked.State != nil || len(marked.Progress) != 2 ||
		!marked.Progress[0].Watched || marked.Progress[1].FileKey != "episode.mkv" {
		t.Fatalf("expected two watch updates, got %d and full state %v: %v", len(marked.Progress), marked.State != nil, err)
	}
	if skipped, err := c.RestoreWatchedTargets(ctx, changes); err != nil || skipped != 0 {
		t.Fatalf("undo skipped %d: %v", skipped, err)
	}
	if err := c.SetWatched(ctx, hash, "", true); err != nil {
		t.Fatal(err)
	}
	updates, err := c.RefreshSince(marked.Revision)
	if err != nil || updates.State != nil || len(updates.Progress) != 3 ||
		!updates.Progress[0].Deleted || !updates.Progress[1].Deleted || updates.Progress[2].Deleted || !updates.Progress[2].Watched {
		t.Fatalf("expected ordered undo and rewatch, got %+v: %v", updates.Progress, err)
	}
}

func TestProgressRefreshRequiresContiguousCommits(t *testing.T) {
	c := deliveryFixture(t, 0)
	ctx := t.Context()
	initial, err := c.RefreshSince(0)
	if err != nil || initial.State == nil {
		t.Fatalf("initial snapshot: %+v, %v", initial, err)
	}
	record := func(position float64) {
		t.Helper()
		if err := c.RecordWatchProgress(ctx, "ABC", "file", position, 100, false); err != nil {
			t.Fatal(err)
		}
	}
	record(1)
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := c.RecordWatchProgress(canceled, "abc", "file", 99, 100, false); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled update: %v", err)
	}
	record(2)
	for range 2 {
		got, err := c.RefreshSince(initial.Revision)
		if err != nil || got.State != nil || len(got.Progress) != 2 || got.Progress[0].PositionSec != 1 || got.Progress[1].PositionSec != 2 || got.Progress[0].TaskHash != "abc" {
			t.Fatalf("ordered progress: %+v, %v", got, err)
		}
		got.Progress[0].PositionSec = 42
	}
	record(3)
	full, err := c.RefreshSince(initial.Revision)
	if err != nil || full.State == nil || len(full.State.Watch) != 1 || full.State.Watch[0].PositionSec != 3 {
		t.Fatalf("missed updates: %+v, %v", full, err)
	}
	if err := c.RecordTaskCompleted(ctx, []string{"other"}); err != nil {
		t.Fatal(err)
	}
	if err := c.SetPaused(ctx, SubscriptionID(anime.ID, group.ID), true); err != nil {
		t.Fatal(err)
	}
	record(4)
	mixed, err := c.RefreshSince(full.Revision)
	if err != nil || mixed.State == nil || len(mixed.State.Watch) != 2 || !mixed.State.Subscriptions[0].Paused {
		t.Fatalf("missed intervening change: %+v, %v", mixed, err)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := c.RefreshSince(mixed.Revision - 1); !errors.Is(err, ErrClosed) {
		t.Fatalf("refresh after close: %v", err)
	}
}
