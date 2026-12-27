package main

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/steampixel007/Dipper/internal/core"
	"github.com/steampixel007/Dipper/internal/downloader"
	"github.com/steampixel007/Dipper/internal/source"
)

func playbackResumeFixture(t testing.TB, history int) *playbackRouter {
	t.Helper()
	kernel, err := core.Open(filepath.Join(t.TempDir(), "state.db"), core.Options{DisableScheduler: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = kernel.Close() })
	for i := range history {
		if err := kernel.RecordWatchProgress(context.Background(), fmt.Sprintf("%040x", i), "episode.mkv", 130, 1440, false); err != nil {
			t.Fatal(err)
		}
	}
	return &playbackRouter{state: &State{Core: kernel}, primary: playbackTarget{taskHash: fmt.Sprintf("%040x", history-1), fileKey: "episode.mkv"}}
}

func BenchmarkResumeWithWatchHistory(b *testing.B) {
	router := playbackResumeFixture(b, 1000)
	b.ReportAllocs()
	for b.Loop() {
		if got := router.resumeForFile(""); got != 130 {
			b.Fatalf("playback resume = %g, want 130", got)
		}
	}
}

func TestPlaybackResumeOnlyReadsActiveTask(t *testing.T) {
	router := playbackResumeFixture(t, 160)
	allocs := testing.AllocsPerRun(3, func() {
		if got := router.resumeForFile(""); got != 130 {
			t.Fatalf("playback resume = %g, want 130", got)
		}
	})
	if allocs > 120 {
		t.Fatalf("querying one file's playback position allocated %g times", allocs)
	}
}

func TestRefreshStateSkipsIdleAndProjectsChangedTransfer(t *testing.T) {
	hash := strings.Repeat("ab", 20)
	engine := &resumeTestEngine{snapshot: downloader.Snapshot{ID: hash, Progress: .25}}
	dir := t.TempDir()
	kernel, err := core.Open(filepath.Join(dir, "db.sqlite"), core.Options{DownloadRoot: dir, Downloader: engine, DisableScheduler: true})
	if err != nil {
		t.Fatal(err)
	}
	defer kernel.Close()
	resource := core.Resource{ID: "episode", Title: "[Test] Example - 01.mkv", Magnet: "magnet:?xt=urn:btih:" + hash}
	_, err = kernel.CreateSubscription(context.Background(), core.Anime{ID: "anime", Title: "Example"}, core.Group{ID: "group"}, core.Rule{}, []core.Resource{resource}, []string{resource.ID})
	if err != nil {
		t.Fatal(err)
	}
	s := newState(dir)
	s.Core, s.Engine = kernel, engine
	updates := 0
	s.Update = func(fn func()) { updates++; fn() }
	s.refreshState()
	if updates != 1 || len(s.Downloads) != 1 || s.Downloads[0].Progress != .25 {
		t.Fatalf("initial updates=%d downloads=%+v", updates, s.Downloads)
	}
	s.refreshState()
	if updates != 1 {
		t.Fatalf("unchanged poll published %d updates", updates)
	}
	engine.mu.Lock()
	engine.snapshot.Progress = 1
	engine.snapshot.AutoStopped = true
	engine.mu.Unlock()
	s.refreshState()
	d, i, ok := s.downloadForResource(Resource{ID: resource.ID})
	if updates != 2 || !ok || i != 0 || d.Progress != 1 || s.Subscriptions[0].Completed != 1 {
		t.Fatalf("changed transfer: %d, %+v, %+v", updates, d, s.Subscriptions)
	}
	if err := kernel.RecordWatchProgress(context.Background(), hash, "", 0, 100, true); err != nil {
		t.Fatal(err)
	}
	s.refreshState()
	if updates != 3 || !s.Downloads[0].Watched {
		t.Fatalf("watch change: %d, %+v", updates, s.Downloads)
	}
}

func transferProjectionFixture(animeCount, episodes int) (*State, []downloader.Snapshot) {
	s := newState("")
	state := core.State{}
	var snaps []downloader.Snapshot
	for anime := range animeCount {
		animeID := fmt.Sprint(anime)
		state.Subscriptions = append(state.Subscriptions, core.Subscription{ID: animeID, Anime: core.Anime{ID: animeID}})
		for episode := range episodes {
			hash := fmt.Sprintf("%040x", len(snaps))
			state.Tasks = append(state.Tasks, core.TaskRecord{Task: core.DownloadTask{
				Hash: hash, AnimeID: animeID, Resource: core.Resource{Title: fmt.Sprintf("[Test] Example - %02d.mkv", episode+1)},
			}})
			snaps = append(snaps, downloader.Snapshot{ID: hash, Progress: 1, TotalBytes: 100, CompletedBytes: 100})
		}
	}
	snaps[0].Progress, snaps[0].CompletedBytes = .25, 25
	s.project(state, snaps)
	return s, snaps
}

func BenchmarkProjectActiveTransfer(b *testing.B) {
	for _, name := range []string{"Speed", "Progress", "Completion"} {
		b.Run(name, func(b *testing.B) {
			s, first := transferProjectionFixture(120, 48)
			s.NotifyDownloadComplete = false
			second := append([]downloader.Snapshot(nil), first...)
			second[0].DownloadSpeed = 250000
			switch name {
			case "Progress":
				second[0].Progress, second[0].CompletedBytes = .5, 50
			case "Completion":
				second[0].Progress, second[0].CompletedBytes = 1, 100
			}
			b.ReportAllocs()
			polls := [2][]downloader.Snapshot{first, second}
			for i := 0; b.Loop(); i++ {
				s.projectTransfers(polls[i%2])
			}
		})
	}
}

func TestCompletionOnlyRebuildsAffectedWatchSummaries(t *testing.T) {
	s, first := transferProjectionFixture(120, 48)
	s.NotifyDownloadComplete = false
	second := append([]downloader.Snapshot(nil), first...)
	second[0].Progress, second[0].CompletedBytes = 1, 100
	second[48].Error = "unavailable"
	allocs := testing.AllocsPerRun(5, func() {
		s.projectTransfers(second)
		s.projectTransfers(first)
	})
	if allocs > 8 {
		t.Errorf("completion and restart rebuilt watch summaries across the library: %g allocations", allocs)
	}
	s.projectTransfers(second)
	if s.Subscriptions[0].Unwatched != 48 || s.Subscriptions[1].Unwatched != 47 ||
		s.watchSummaryTotalUnwatched != len(first)-1 || !s.knownCompletion[first[0].ID] {
		t.Fatal("simultaneous completion and failure left stale counts or completion history")
	}
	s.projectTransfers(first)
	if s.Subscriptions[0].Unwatched != 47 || s.Subscriptions[1].Unwatched != 48 ||
		s.watchSummaryTotalUnwatched != len(first)-1 || s.knownCompletion[first[0].ID] {
		t.Fatal("restart and recovery left stale counts or completion history")
	}
}

func TestProjectActiveTransferReusesUnchangedSummaries(t *testing.T) {
	s, first := transferProjectionFixture(3, 4)
	second := append([]downloader.Snapshot(nil), first...)
	second[0].DownloadSpeed = 250000
	revision := s.watchSummaryRevision
	allocs := testing.AllocsPerRun(3, func() {
		s.projectTransfers(second)
		s.projectTransfers(first)
	})
	if allocs != 0 {
		t.Fatalf("speed-only refresh allocated %g times", allocs)
	}
	s.projectTransfers(second)
	if s.Downloads[0].DownSpeed != .25 || s.watchSummaryRevision != revision {
		t.Fatal("a speed-only refresh failed to update speed or rebuilt the watch summary")
	}
	completed := append([]downloader.Snapshot(nil), second...)
	completed[0].Progress, completed[0].CompletedBytes = 1, 100
	s.projectTransfers(completed)
	if sub := s.Subscriptions[0]; sub.Completed != 4 || sub.Unwatched != 4 || sub.Progress != 1 || !s.knownCompletion[first[0].ID] {
		t.Fatalf("completion was not projected: %+v", sub)
	}
	s.projectTransfers(completed[1:])
	if sub := s.Subscriptions[0]; sub.Completed != 3 || sub.Unwatched != 3 || s.Downloads[0].DownSpeed != 0 {
		t.Fatalf("removed transfer was not cleared: %+v", sub)
	}
}

func TestQueueTicksKeepRowsAndRefreshGroupTotals(t *testing.T) {
	s, initial := transferProjectionFixture(3, 4)
	first := append([]downloader.Snapshot(nil), initial...)
	first[0].TotalBytes, first[0].CompletedBytes = 100_000_000, 25_000_000
	first[1].Progress, first[1].CompletedBytes = .25, 25
	first[4].Progress, first[4].CompletedBytes = .5, 50
	first[4].DownloadSpeed = 100_000
	first[5].AutoStopped = true
	s.projectTransfers(first)
	s.DownloadFilter = downloadsDownloading
	before := s.downloadQueueSnapshot("")
	rows := s.downloadQueueRows(before)
	stats := s.downloadStatsSnapshot()
	summary := before.groups[0].summary
	next := append([]downloader.Snapshot(nil), first...)
	next[0].DownloadSpeed, next[0].UploadSpeed = 200_000, 500_000
	next[0].Progress, next[0].CompletedBytes = .5, 50_000_000
	next[1].CompletedBytes, next[1].Progress = 40, .4
	s.projectTransfers(next)
	after := s.downloadQueueSnapshot("")
	updated := s.downloadStatsSnapshot()
	if len(after.visible) != 3 || &after.visible[0] != &before.visible[0] ||
		&s.downloadQueueRows(after)[0] != &rows[0] || &stats.historyIndices[0] != &updated.historyIndices[0] {
		t.Fatal("speed and progress rebuilt queue rows or history")
	}
	group := after.groups[0]
	if group.done != 50_000_040 || group.bytes != 100_000_100 || group.summary == summary ||
		updated.totalDownSpeed != .3 || updated.totalUpSpeed != .5 {
		t.Fatalf("stale group or speeds: %+v, %g down, %g up", group, updated.totalDownSpeed, updated.totalUpSpeed)
	}
	paused := append([]downloader.Snapshot(nil), next...)
	paused[0].Paused, paused[0].DownloadSpeed = true, 0
	s.projectTransfers(paused)
	filtered := s.downloadQueueSnapshot("")
	if len(filtered.visible) != 2 || filtered.visible[0] != 1 || filtered.resumable != 1 ||
		filtered.stateCounts[downloadsPaused] != 1 || s.downloadStatsSnapshot().totalDownSpeed != .1 {
		t.Fatal("paused task left stale queue membership, controls or speed")
	}
}

func TestProgressRefreshKeepsDownloadHistory(t *testing.T) {
	s, initial := transferProjectionFixture(12, 48)
	first := append([]downloader.Snapshot(nil), initial...)
	for i := 1; i < len(first); i++ {
		first[i].AutoStopped = true
	}
	second := append([]downloader.Snapshot(nil), first...)
	second[0].DownloadSpeed = 250000
	second[0].Progress, second[0].CompletedBytes = .5, 50
	s.projectTransfers(second)
	s.downloadStatsSnapshot()
	allocs := testing.AllocsPerRun(5, func() {
		s.projectTransfers(first)
		s.downloadStatsSnapshot()
		s.projectTransfers(second)
		s.downloadStatsSnapshot()
	})
	if allocs != 0 {
		t.Errorf("two progress ticks with unchanged history allocated %.0f times", allocs)
	}
	stats := s.downloadStatsSnapshot()
	if stats.totalDownSpeed != .25 || len(stats.historyIndices) != len(first)-1 || s.Subscriptions[0].Progress != 47.5/48 || s.Subscriptions[1].Progress != 1 {
		t.Fatalf("speed=%g history=%d progress=%g,%g", stats.totalDownSpeed, len(stats.historyIndices), s.Subscriptions[0].Progress, s.Subscriptions[1].Progress)
	}
	first[48].Error = "disk error"
	s.projectTransfers(first)
	stats = s.downloadStatsSnapshot()
	if stats.failedCount != 1 || stats.queuedCount != 2 || len(stats.historyIndices) != len(first)-2 || s.Subscriptions[1].Completed != 47 {
		t.Fatalf("failed=%d queue=%d history=%d completed=%d", stats.failedCount, stats.queuedCount, len(stats.historyIndices), s.Subscriptions[1].Completed)
	}
}

func TestUIVirtualDownloadQueueReachesLastGroup(t *testing.T) {
	s := downloadQueueFixture(60, 2)
	tt := newTestUIWith(t, s.view, 1320, 860, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt.Advance(500 * time.Millisecond)
	queue := s.downloadQueueSnapshot("")
	rows := s.downloadQueueRows(queue)
	last := queue.groups[len(queue.groups)-1]
	lastTitle := s.anime(last.animeID).Title
	if tt.HasText(lastTitle) {
		t.Fatal("offscreen download group was built")
	}
	s.downloadQueueList.ScrollTo(len(rows)-1, ui.End)
	tt.Frame()
	tt.Frame()
	if s.DownloadScroll.Y <= 0 {
		t.Fatal("download queue did not scroll")
	}
	uiRequireText(t, tt, lastTitle)
}

func TestUIVirtualDownloadQueueVirtualizesLargeSingleGroup(t *testing.T) {
	s := downloadQueueFixture(1, 120)
	tt := newTestUIWith(t, s.view, 1320, 860, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt.Advance(500 * time.Millisecond)
	queue := s.downloadQueueSnapshot("")
	rows := s.downloadQueueRows(queue)
	lastTask := s.Downloads[queue.groups[0].indices[len(queue.groups[0].indices)-1]]
	if tt.HasText(lastTask.Title) {
		t.Fatal("offscreen task in large single download group was built")
	}
	s.downloadQueueList.ScrollTo(len(rows)-1, ui.End)
	tt.Frame()
	tt.Frame()
	if s.DownloadScroll.Y <= 0 {
		t.Fatal("large single download group did not scroll")
	}
	uiRequireText(t, tt, lastTask.Title)

	s.downloadQueueList.ScrollTo(0, ui.Start)
	tt.Frame()
	tt.Frame()
	uiClick(t, tt, "收起 "+s.anime(queue.groups[0].animeID).Title)
	tt.Frame()
	if !s.CollapsedDownloads[queue.groups[0].animeID] {
		t.Fatal("clicking collapse did not collapse the virtualized download group")
	}
	if tt.HasText(s.Downloads[queue.groups[0].indices[0]].Title) {
		t.Fatal("collapsed virtualized download group still rendered task rows")
	}
	uiClick(t, tt, "展开 "+s.anime(queue.groups[0].animeID).Title)
	tt.Frame()
	s.downloadQueueList.ScrollTo(len(rows)-1, ui.End)
	tt.Frame()
	tt.Frame()
	if s.DownloadScroll.Y <= 0 {
		t.Fatal("expanded virtualized download group did not scroll")
	}
	s.DownloadFilter = downloadsDownloading
	tt.Frame()
	tt.Frame()
	if s.DownloadScroll.Y != 0 {
		t.Fatalf("filter change left stale virtualized scroll offset: %.1f", s.DownloadScroll.Y)
	}
}

func TestGlobalSearchCacheTracksKnownAnimeAndCatalog(t *testing.T) {
	s := newState(t.TempDir())
	s.GlobalSearchQuery = "星海"
	s.setKnownAnime("one", Anime{ID: "one", Title: "星海一"})
	first, _ := s.globalSearchVisibleItems()
	second, _ := s.globalSearchVisibleItems()
	if len(first) != 1 || len(second) != 1 || &first[0] != &second[0] {
		t.Fatal("unchanged query recalculated matches")
	}
	s.setKnownAnime("two", Anime{ID: "two", Title: "星海二"})
	changed, _ := s.globalSearchVisibleItems()
	if len(changed) != 2 {
		t.Fatalf("cached query omitted new anime: %+v", changed)
	}
	if s.needsCatalogCache(s.sourceOriginKey()) {
		t.Fatal("missing catalog cache would be read again every frame")
	}
	s.setCatalog(catalogKey{Year: 2025, Season: "winter"}, []source.Anime{{ID: "three", Title: "星海三"}})
	changed, _ = s.globalSearchVisibleItems()
	if len(changed) != 3 {
		t.Fatalf("cached query omitted catalog: %+v", changed)
	}
}

func TestResourceIndexUsesResolvedHashAndTracksProjection(t *testing.T) {
	s := newState(t.TempDir())
	state := core.State{Tasks: []core.TaskRecord{
		{Task: core.DownloadTask{Hash: "legacy", Resource: core.Resource{ID: "release"}}},
		{Task: core.DownloadTask{Hash: "resolved", Resource: core.Resource{ID: "other"}}},
	}, Subscriptions: []core.Subscription{{Items: map[string]core.Item{"release": {Hash: "resolved"}}}}}
	s.project(state, nil)
	if i, ok := s.downloadLookup.byHash["resolved"]; !ok || i != 1 {
		t.Fatal("core projection did not index the resolved download")
	}
	d, i, ok := s.downloadForResource(Resource{ID: "release"})
	if !ok || i != 1 || d.ID != "resolved" {
		t.Fatalf("resolved hash lookup: %+v, %d, %v", d, i, ok)
	}
	state.Tasks = state.Tasks[:1]
	s.project(state, nil)
	d, i, ok = s.downloadForResource(Resource{ID: "release"})
	if !ok || i != 0 || d.ID != "legacy" {
		t.Fatalf("resource fallback after deletion: %+v, %d, %v", d, i, ok)
	}
	if _, found := s.downloadLookup.byHash["resolved"]; found {
		t.Fatal("removed download remains indexed")
	}
}

func TestUIVirtualDownloadHistoryReachesLastRecord(t *testing.T) {
	s := followingHistoryFixture(12, 48)
	s.Page, s.DownloadHistory = "downloads", true
	folder := t.TempDir()
	for i := range s.Downloads {
		s.Downloads[i].Stopped = true
		s.Downloads[i].Title = fmt.Sprintf("History record %04d", i)
		s.Downloads[i].Folder = folder
	}
	tt := newTestUIWith(t, s.view, 1320, 860, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt.Advance(500 * time.Millisecond)
	if tt.HasText(s.Downloads[len(s.Downloads)-1].Title) {
		t.Fatal("offscreen history was built")
	}
	s.downloadHistoryList.ScrollTo(len(s.Downloads)-1, ui.End)
	tt.Frame()
	tt.Frame()
	if s.DownloadHistoryScroll.Y <= 0 {
		t.Fatal("history did not scroll")
	}
	last := s.Downloads[len(s.Downloads)-1]
	uiRequireText(t, tt, last.Title)
	uiClick(t, tt, "下载记录操作 "+last.ID)
	uiRequireText(t, tt, "查看文件", "删除或重新下载")
}
