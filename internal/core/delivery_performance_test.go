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
			if err := saveTask(ctx, tx, TaskRecord{Task: task, Accepted: true}); err != nil {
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
	replayCore := cores[1]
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
