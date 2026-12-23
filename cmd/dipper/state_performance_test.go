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
