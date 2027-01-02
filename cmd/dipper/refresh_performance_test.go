package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/steampixel007/Dipper/internal/core"
	"github.com/steampixel007/Dipper/internal/downloader"
	"github.com/steampixel007/Dipper/internal/source"
)

func largeGroupDetail(count int) source.Detail {
	rows := make([]source.Resource, count)
	for i := range rows {
		id := fmt.Sprintf("%040x", i+1)
		rows[i] = source.Resource{ID: id, Title: fmt.Sprintf("[字幕组] 星海旅记 - %03d [1080p][简日内嵌][HEVC][MKV]", i+1), Size: 480000000, Magnet: "magnet:?xt=urn:btih:" + id}
	}
	return source.Detail{Anime: source.Anime{ID: "anime", Title: "星海旅记"}, Groups: []source.Group{{ID: "group", Name: "字幕组", Count: count, Preview: rows}}}
}

func groupPickerFixture(count int) *State {
	s := uiRenderFixture()
	s.Page = "detail"
	s.Group = -1
	s.Subscriptions = nil
	s.setResourceList(nil)
	s.Checked = nil
	s.Groups = []string{"字幕组"}
	s.GroupIDs = []string{"group"}
	s.GroupCounts = []int{count}
	s.GroupPreviews = [][]source.Resource{largeGroupDetail(count).Groups[0].Preview}
	s.precomputeGroupPreviews()
	return s
}

func BenchmarkGroupPickerFrame(b *testing.B) {
	uiTestImages.Do(loadTestImages)
	s := groupPickerFixture(720)
	tt := ui.NewTester(s.view, 1320, 860)
	tt.Advance(500 * time.Millisecond)
	if !tt.HasText("720 条资源") {
		b.Fatal("missing group preview summary")
	}
	b.ReportAllocs()
	for b.Loop() {
		tt.Frame()
	}
}

func TestGroupPickerFrameWorkStaysBounded(t *testing.T) {
	uiTestImages.Do(loadTestImages)
	allocations := func(count int) float64 {
		s := groupPickerFixture(count)
		tt := newTestUI(t, s.view, 1320, 860)
		tt.Advance(500 * time.Millisecond)
		uiRequireText(t, tt, "选择字幕组", fmt.Sprintf("%d 条资源", count))
		return testing.AllocsPerRun(3, tt.Frame)
	}
	small, large := allocations(12), allocations(240)
	if large > 2*small {
		t.Fatalf("group picker allocations grew from %.0f to %.0f", small, large)
	}
}

func BenchmarkGroupHistory(b *testing.B) {
	for _, count := range []int{120, 720} {
		detail := largeGroupDetail(count)
		b.Run(fmt.Sprintf("Open%d", count), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				s := newState("")
				s.applyDetail("anime", detail, "", "group")
				if len(s.ResourceList) != count {
					b.Fatal("missing releases")
				}
			}
		})
		b.Run(fmt.Sprintf("Revisit%d", count), func(b *testing.B) {
			s := newState("")
			s.applyDetail("anime", detail, "", "group")
			b.ReportAllocs()
			for b.Loop() {
				s.loadGroupHistory(0)
			}
		})
	}
}

func BenchmarkHistoryPlan(b *testing.B) {
	s := newState("")
	s.applyDetail("anime", largeGroupDetail(720), "", "group")
	if len(s.planSubmission().Selected) != 720 {
		b.Fatal("missing selection")
	}
	b.ReportAllocs()
	for b.Loop() {
		s.planSubmission()
	}
}

func TestRevisitGroupReusesParsedReleases(t *testing.T) {
	detail := largeGroupDetail(131)
	s := newState("")
	s.applyDetail("anime", detail, "", "group")
	for i, r := range s.ResourceList {
		if r.ID != detail.Groups[0].Preview[i].ID || r.Episode != fmt.Sprint(i+1) {
			t.Fatalf("out of order at %d: %+v", i, r)
		}
	}
	first := s.ResourceList[0]
	s.loadGroupHistory(0)
	if s.ResourceList[0].Version != first.Version {
		t.Fatal("reopening a group parsed the same release version again")
	}
	next := largeGroupDetail(12)
	next.Groups[0].Preview[0].Title = "[字幕组] 星海旅记 - 01 [720p]"
	s.applyDetail("anime", next, "", "group")
	if s.ResourceList[0].Version.Height != 720 || s.ResourceList[0].Episode != "1" {
		t.Fatalf("stale release after detail refresh: %+v", s.ResourceList[0])
	}
}

func TestRevisitGroupSelectionWork(t *testing.T) {
	s := newState("")
	s.applyDetail("anime", largeGroupDetail(240), "", "group")
	first := s.resourceListSnapshot()
	allocs := testing.AllocsPerRun(5, func() { s.loadGroupHistory(0) })
	if allocs > 180 {
		t.Errorf("reopening 240 releases allocated %.0f times", allocs)
	}
	if got := s.planSubmission(); len(got.Selected) != 240 || len(got.New) != 240 {
		t.Fatalf("reopened selection: %d selected, %d new", len(got.Selected), len(got.New))
	}
	if &first.sorted[0] != &s.resourceListSnapshot().sorted[0] {
		t.Error("reopening an unchanged group sorted its releases again")
	}
	s.GroupPreviews[0][1].Magnet = s.GroupPreviews[0][0].Magnet
	s.loadGroupHistory(0)
	if got := s.planSubmission(); len(got.Selected) != 240 || len(got.New) != 239 {
		t.Fatalf("changed magnet: %d selected, %d new", len(got.Selected), len(got.New))
	}
}

func TestTransferRefreshUpdatesSubmissionPlan(t *testing.T) {
	s, initial := transferProjectionFixture(1, 1)
	detail := largeGroupDetail(120)
	detail.Groups[0].Preview[0].Magnet = "magnet:?xt=urn:btih:" + initial[0].ID
	s.applyDetail("anime", detail, "", "group")
	first := s.planSubmission()
	if first.Incomplete != 1 || len(first.New) != 119 {
		t.Fatalf("initial selection: %d incomplete, %d new", first.Incomplete, len(first.New))
	}
	next := initial[0]
	next.DownloadSpeed, next.Progress = 250000, .5
	s.projectTransfers([]downloader.Snapshot{next})
	if plan := s.planSubmission(); &plan.Selected[0] != &first.Selected[0] {
		t.Error("speed and progress rebuilt the selection before completion")
	}
	next.Progress = 1
	s.projectTransfers([]downloader.Snapshot{next})
	if plan := s.planSubmission(); plan.Completed != 1 || plan.Incomplete != 0 {
		t.Fatalf("completion: %d complete, %d incomplete", plan.Completed, plan.Incomplete)
	}
	next.Error = "disk error"
	s.projectTransfers([]downloader.Snapshot{next})
	if plan := s.planSubmission(); plan.Failed != 1 || plan.Completed != 0 {
		t.Fatalf("failure: %d failed, %d complete", plan.Failed, plan.Completed)
	}
}

func progressRefreshFixture(t testing.TB, count int) *State {
	t.Helper()
	dir := t.TempDir()
	engine := &resumeTestEngine{}
	kernel, err := core.Open(filepath.Join(dir, "state.db"), core.Options{DownloadRoot: dir, DisableScheduler: true, Downloader: engine})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = kernel.Close() })
	for i := range count {
		if err := kernel.RecordWatchProgress(context.Background(), fmt.Sprintf("%040x", i), "episode.mkv", 100, 1440, false); err != nil {
			t.Fatal(err)
		}
	}
	s := newState(dir)
	s.Core, s.Engine = kernel, engine
	s.Update = func(fn func()) { fn() }
	s.refreshState()
	return s
}

func BenchmarkPlaybackRefresh(b *testing.B) {
	s := progressRefreshFixture(b, 1000)
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		if err := s.Core.RecordWatchProgress(context.Background(), "playing", "episode.mkv", float64(i), 1440, false); err != nil {
			b.Fatal(err)
		}
		s.refreshState()
	}
}

func TestCompletionRefreshReordersUnwatchedFollows(t *testing.T) {
	s, _ := transferProjectionFixture(2, 2)
	first, second := s.Downloads[1], s.Downloads[2]
	old := time.Unix(1000, 0)
	recent := old.Add(time.Minute)
	s.projectProgress([]core.WatchUpdate{{WatchRecord: core.WatchRecord{TaskHash: first.ID, CompletedAt: old}}})
	if s.followingListSnapshot(s.watchSummaries()).ids[0] != first.AnimeID {
		t.Fatal("first completion did not lead the list")
	}
	s.projectProgress([]core.WatchUpdate{{WatchRecord: core.WatchRecord{TaskHash: second.ID, CompletedAt: recent}}})
	if !s.Subscriptions[1].LastCompletedAt.Equal(recent) || s.followingListSnapshot(s.watchSummaries()).ids[0] != second.AnimeID ||
		!s.WatchByFile[watchFileLookupKey(second.ID, "")].CompletedAt.Equal(recent) || s.watchSummaryTotalUnwatched != 3 {
		t.Fatal("completion timestamp left stale follow order or watch counts")
	}
}

func TestWatchUpdatesRefreshFollowCounts(t *testing.T) {
	s, _ := transferProjectionFixture(3, 4)
	first := s.Downloads[1]
	second := s.Downloads[4]
	s.libraryProjectionFor(first.AnimeID)
	updates := []core.WatchUpdate{
		{WatchRecord: core.WatchRecord{TaskHash: first.ID, Watched: true}},
		{WatchRecord: core.WatchRecord{TaskHash: second.ID, Watched: true}},
	}
	s.projectProgress(updates)
	if s.Subscriptions[0].Unwatched != 2 || s.Subscriptions[1].Unwatched != 3 ||
		s.watchSummaryTotalUnwatched != 9 || s.unwatchedDownloads(first.AnimeID) != 2 {
		t.Fatal("batch marks left stale follow or library counts")
	}
	s.projectProgress([]core.WatchUpdate{{WatchRecord: core.WatchRecord{TaskHash: first.ID}, Deleted: true}})
	if s.watchSummaryTotalUnwatched != 10 || s.Downloads[1].Watched || !s.Downloads[4].Watched ||
		s.unwatchedDownloads(first.AnimeID) != 3 {
		t.Fatal("undo failed to restore just the first follow")
	}
}

func TestWatchBatchRefreshKeepsUnrelatedHistory(t *testing.T) {
	s := progressRefreshFixture(t, 120)
	ctx := t.Context()
	targets := []core.WatchTarget{{TaskHash: "playing"}, {TaskHash: "playing", FileKey: "episode.mkv"}}
	allocs := testing.AllocsPerRun(3, func() {
		changes, err := s.Core.SetWatchedTargetsWithUndo(ctx, targets, true)
		if err != nil {
			t.Fatal(err)
		}
		s.refreshState()
		if len(s.WatchByFile) != 122 || !s.WatchByFile[watchFileLookupKey("playing", "")].Watched {
			t.Fatal("missing watch updates")
		}
		if _, err := s.Core.RestoreWatchedTargets(ctx, changes); err != nil {
			t.Fatal(err)
		}
		s.refreshState()
		if len(s.WatchByFile) != 120 {
			t.Fatal("undo retained newly created records")
		}
	})
	if allocs > 800 {
		t.Fatalf("watch and undo with 120 unrelated files allocated %.0f times", allocs)
	}
}

func TestProgressRefreshSkipsUnrelatedWatchHistory(t *testing.T) {
	s := progressRefreshFixture(t, 120)
	allocs := testing.AllocsPerRun(3, func() {
		if err := s.Core.RecordWatchProgress(context.Background(), "playing", "episode.mkv", 123, 1440, false); err != nil {
			t.Fatal(err)
		}
		s.refreshState()
	})
	if len(s.WatchByFile) != 121 || s.WatchByFile[watchFileLookupKey("playing", "episode.mkv")].PositionSec != 123 {
		t.Fatal("lost file progress")
	}
	if allocs > 400 {
		t.Fatalf("one progress update with 120 unrelated files allocated %.0f times", allocs)
	}
}

func TestFeedCheckRefreshKeepsLibraryAndUpdatesFailureCounts(t *testing.T) {
	dir := t.TempDir()
	hash := fmt.Sprintf("%040x", 1)
	engine := &resumeTestEngine{snapshot: downloader.Snapshot{ID: hash}}
	episode := core.Resource{ID: "one", Title: "Example - 01", Magnet: "magnet:?xt=urn:btih:" + hash}
	var feedErr error
	kernel, err := core.Open(filepath.Join(dir, "core.db"), core.Options{
		DownloadRoot: dir, DisableScheduler: true, Downloader: engine,
		Feed: func(context.Context, string, string) ([]core.Resource, error) {
			return []core.Resource{episode}, feedErr
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = kernel.Close() })
	ctx := t.Context()
	for _, id := range []string{"b", "a"} {
		if _, err := kernel.CreateSubscription(ctx, core.Anime{ID: id, Title: id}, core.Group{ID: "g"}, core.Rule{}, []core.Resource{episode}, []string{episode.ID}); err != nil {
			t.Fatal(err)
		}
	}
	s := newState(dir)
	s.Core, s.Engine, s.Update = kernel, engine, func(fn func()) { fn() }
	s.refreshState()
	task := &s.Downloads[0]
	if s.subscriptionStatsSnapshot().failedChecks != 0 {
		t.Fatal("unexpected failure before first check")
	}
	id := s.Subscriptions[1].ID
	feedErr = errors.New("offline")
	if err := kernel.Check(ctx, id); !errors.Is(err, feedErr) {
		t.Fatal(err)
	}
	if err := kernel.RecordWatchProgress(ctx, task.ID, "", 60, 1440, false); err != nil {
		t.Fatal(err)
	}
	s.refreshState()
	if &s.Downloads[0] != task || task.WatchPosSec != 60 {
		t.Fatal("checking a feed replaced the download list or dropped playback progress")
	}
	if s.subscriptionStatsSnapshot().failedChecks != 1 || s.Subscriptions[0].CheckFailed ||
		s.Subscriptions[1].LastError != feedErr.Error() || s.followingListSnapshot(nil).ids[0] != id {
		t.Fatal("failed check did not reach the correct follow, count and sort order")
	}
	feedErr = nil
	if err := kernel.Check(ctx, id); err != nil {
		t.Fatal(err)
	}
	s.refreshState()
	if &s.Downloads[0] != task || s.subscriptionStatsSnapshot().failedChecks != 0 ||
		s.Subscriptions[1].LastError != "" || s.Subscriptions[1].LastCheck == "尚未检查" ||
		s.followingListSnapshot(nil).ids[0] == id {
		t.Fatal("successful recheck left a stale failure, timestamp or order")
	}
}

func activeLibraryFixture() (*State, [2][]downloader.Snapshot) {
	s, first := transferProjectionFixture(1, 96)
	for i := range s.Downloads {
		s.Downloads[i].Episode = fmt.Sprint(i/2 + 1)
		s.downloadBases[i].Episode = s.Downloads[i].Episode
	}
	second := append([]downloader.Snapshot(nil), first...)
	second[0].DownloadSpeed = 250000
	return s, [2][]downloader.Snapshot{first, second}
}

func BenchmarkActiveLibrary(b *testing.B) {
	s, polls := activeLibraryFixture()
	s.libraryProjectionFor("0")
	b.ReportAllocs()
	for i := 0; b.Loop(); i++ {
		s.projectTransfers(polls[i%2])
		s.libraryProjectionFor("0")
	}
}

func TestLibraryReusesRowsUntilCompletion(t *testing.T) {
	s, polls := activeLibraryFixture()
	initial := s.libraryProjectionFor("0")
	s.projectTransfers(polls[1])
	current := s.libraryProjectionFor("0")
	if &initial.rowDetails[0] != &current.rowDetails[0] {
		t.Fatal("speed change rebuilt duplicate episode labels")
	}
	polls[0][0].Progress = 1
	s.projectTransfers(polls[0])
	if got := s.libraryProjectionFor("0"); got.completedCount != len(s.Downloads) || got.nextIndex != 0 {
		t.Fatalf("missing completed episode: count=%d next=%d", got.completedCount, got.nextIndex)
	}
}
