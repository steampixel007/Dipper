package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/steampixel007/Dipper/internal/core"
	"github.com/steampixel007/Dipper/internal/source"
)

func versionComparisonFixture(episodes int) *State {
	s := uiRenderFixture()
	s.Page = "detail"
	s.Subscriptions, s.Downloads = nil, nil
	s.ResourceList = nil
	for episode := 1; episode <= episodes; episode++ {
		for _, variant := range []string{"[1080p][简日内嵌][HEVC]", "[1080p][简日内嵌][HEVC][v2]", "[720p][CHS][AVC]"} {
			title := fmt.Sprintf("[回归测试组甲] 星海旅记 - %02d %s.mkv", episode, variant)
			version := core.ParseReleaseVersion(title)
			s.ResourceList = append(s.ResourceList, Resource{
				ID: fmt.Sprintf("resource-%d", len(s.ResourceList)), Title: title,
				Episode: fmt.Sprint(episode), MB: 486, Version: &version,
			})
		}
	}
	s.setupVersions()
	s.ShowEpisodeDetails = true
	return s
}

func BenchmarkUIVersionComparisonRebuild(b *testing.B) {
	uiTestImages.Do(loadTestImages)
	for _, episodes := range []int{24, 120, 240} {
		b.Run(fmt.Sprintf("%dEpisodes", episodes), func(b *testing.B) {
			s := versionComparisonFixture(episodes)
			s.setResourceList(s.ResourceList)
			tt := ui.NewTester(s.view, 1320, 860)
			tt.Advance(500 * time.Millisecond)
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				tt.Frame()
			}
		})
	}
}

func TestUIResourceComparisonReusesRowLabels(t *testing.T) {
	uiTestImages.Do(loadTestImages)
	s := versionComparisonFixture(240)
	tt := newTestUI(t, s.view, 1320, 860)
	tt.Advance(500 * time.Millisecond)
	uiRequireText(t, tt, "同集 2 条 · 更换", "486 MB")
	if allocs := testing.AllocsPerRun(3, tt.Frame); allocs > 5500 {
		t.Fatalf("240-episode comparison allocated %.0f times per frame, want at most 5500", allocs)
	}
}

func TestUIVersionComparisonRebuildAllocationsScaleWithList(t *testing.T) {
	uiTestImages.Do(loadTestImages)
	allocations := func(episodes int) float64 {
		s := versionComparisonFixture(episodes)
		tt := newTestUI(t, s.view, 1320, 860)
		tt.Advance(500 * time.Millisecond)
		if !tt.HasText("同集 2 条 · 更换") {
			t.Fatal("episode comparison does not show matching alternatives")
		}
		return testing.AllocsPerRun(3, tt.Frame)
	}
	small, large := allocations(120), allocations(240)
	t.Logf("frame allocations for 120 and 240 episodes: %.0f and %.0f", small, large)
	if large > small+150 {
		t.Fatalf("doubling offscreen episodes added more than 150 frame allocations: %.0f -> %.0f", small, large)
	}
}

func TestUIVersionComparisonVirtualRowsPreserveScrollAndKeyboard(t *testing.T) {
	for _, scale := range []float32{1, 2} {
		t.Run(fmt.Sprint(scale), func(t *testing.T) {
			s := versionComparisonFixture(120)
			s.ReduceEffects = false
			s.ShowOriginalTitles = true
			for i := range s.ResourceList {
				s.ResourceList[i].Title += strings.Repeat(" 加长的发布标题用于验证换行", 8+i%3)
			}
			tt := newTestUIWith(t, s.view, 1040, 780, ui.TesterOptions{
				Preferences: ui.Preferences{TextScale: scale},
			})
			tt.Advance(500 * time.Millisecond)
			m := &s.setupEpisodeMotion
			last := m.ids[len(m.ids)-1]
			if _, built := m.elements[last]; built {
				t.Fatal("last row was built while offscreen")
			}
			tt.Scroll(675, 540, 0, 100000)
			tt.Advance(500 * time.Millisecond)
			label := "选择 " + last
			if err := tt.Click(label); err != nil {
				t.Fatalf("last row was unreachable: %v", err)
			}
			tt.Key(0, ui.KeyTab)
			compare := "同集 2 条 · 更换"
			if !tt.Focused(compare) || m.current.hits["filter-episode-"+last].W == 0 {
				t.Fatalf("Tab from the last checkbox did not reach its compare button, scroll=%+v", s.ResourceScroll)
			}
			before := s.ResourceScroll.Y
			source := m.current.pieces[last].box
			tt.Key(0, ui.KeyEnter)
			tt.Advance(60 * time.Millisecond)
			if s.EpisodeFilter != "120" || !tt.Focused("返回全部集数") {
				t.Fatalf("keyboard comparison lost the episode or its focus: filter=%q, focused=%t", s.EpisodeFilter, tt.Focused("返回全部集数"))
			}
			if m.from.pieces[last].box != source || m.shown.pieces[last].opacity != 1 {
				t.Fatalf("filtered row lost its animation origin or opacity: source=%+v, from=%+v, shown=%+v", source, m.from.pieces[last].box, m.shown.pieces[last])
			}
			tt.Key(0, ui.KeyEnter)
			tt.Advance(500 * time.Millisecond)
			if s.EpisodeFilter != "" || !tt.Focused(compare) || m.current.hits["filter-episode-"+last].W == 0 {
				t.Fatal("leaving comparison did not restore the final episode and its focus")
			}
			if restored := s.ResourceScroll.Y; restored < before-2 || restored > before+2 {
				t.Fatalf("leaving comparison shifted the scroll position from %.1f to %.1f", before, restored)
			}
			tt.SetSize(1120, 820)
			tt.Advance(500 * time.Millisecond)
			if !tt.Focused(compare) || m.current.hits["filter-episode-"+last].W == 0 {
				t.Fatal("resize lost the focused compare button")
			}
		})
	}
}

func TestUIResourcePreviewVirtualRowsTabAndReachTheEnd(t *testing.T) {
	s := versionComparisonFixture(80)
	s.VersionSetup, s.ViewResources = false, true
	s.ReduceEffects = true
	tt := newTestUI(t, s.view, 1320, 900)
	tt.Advance(400 * time.Millisecond)
	m := &s.resourceListMotion
	last := m.ids[len(m.ids)-1]
	if _, built := m.elements[last]; built {
		t.Fatal("resource preview built an offscreen row")
	}

	tt.Scroll(800, 580, 0, 700)
	tt.Advance(240 * time.Millisecond)
	var first string
	for _, id := range m.ids {
		box := m.current.boxes[id]
		if box.H > 0 && box.Y >= m.viewport.Y && box.Y+box.H <= m.viewport.Y+m.viewport.H {
			first = id
			break
		}
	}
	if first == "" {
		t.Fatal("scrolling did not reveal a resource")
	}
	uiClick(t, tt, "选择 "+first)
	start := s.ResourceScroll.Y
	for range 48 {
		tt.Key(0, ui.KeyTab)
	}
	if s.ResourceScroll.Y <= start+500 {
		t.Fatalf("Tab stopped advancing through virtual rows: %.1f to %.1f", start, s.ResourceScroll.Y)
	}
	tt.Scroll(800, 580, 0, 100000)
	tt.Advance(400 * time.Millisecond)
	wasChecked := s.Checked[last]
	uiClick(t, tt, "选择 "+last)
	if s.Checked[last] == wasChecked {
		t.Fatal("the last virtual row could not be selected")
	}
}

func TestUIVersionComparisonCachesCollisionScan(t *testing.T) {
	uiTestImages.Do(loadTestImages)
	s := versionComparisonFixture(120)
	tt := newTestUI(t, s.view, 1320, 860)
	tt.Advance(500 * time.Millisecond)
	if !s.resourceListCache.collisionReady {
		t.Fatal("initial collision scan was not cached")
	}
	initial := s.resourceListCache.collisions
	for range 3 {
		tt.Frame()
	}
	if !s.resourceListCache.collisionReady || s.resourceListCache.collisions != initial {
		t.Fatalf("unchanged frames changed the cached collision result: got %d, want %d", s.resourceListCache.collisions, initial)
	}

	s.ResourceList[0].Title = s.ResourceList[1].Title
	s.ResourceList[2].Title = s.ResourceList[1].Title
	tt.Frame()
	if !s.resourceListCache.collisionReady || s.resourceListCache.collisions != initial-1 {
		t.Fatalf("resource change did not refresh the collision result: got %d, want %d", s.resourceListCache.collisions, initial-1)
	}
}

func followingHistoryFixture(animeCount, episodes int) *State {
	s := uiRenderFixture()
	s.Page = "following"
	s.Subscriptions, s.Downloads = nil, nil
	for i := 0; i < animeCount; i++ {
		id := fmt.Sprintf("anime-%d", i)
		s.KnownAnime[id] = Anime{ID: id, Title: fmt.Sprintf("星海旅记 %d", i), Cover: s.Catalog[i%len(s.Catalog)].Cover}
		s.Subscriptions = append(s.Subscriptions, Subscription{
			ID: "sub-" + id, AnimeID: id, GroupName: "回归测试组甲",
			LastCompletedAt: time.Unix(int64((i*37)%animeCount), 0),
		})
		for episode := 1; episode <= episodes; episode++ {
			s.Downloads = append(s.Downloads, Download{
				ID: fmt.Sprintf("%s-%d", id, episode), AnimeID: id, Episode: fmt.Sprint(episode),
				Progress: 1, Watched: i%3 == 0 || episode <= episodes/2,
			})
		}
	}
	return s
}

func BenchmarkUIFollowingHistoryRebuild(b *testing.B) {
	uiTestImages.Do(loadTestImages)
	for _, count := range []int{24, 120} {
		b.Run(fmt.Sprintf("%dAnime", count), func(b *testing.B) {
			s := followingHistoryFixture(count, 48)
			tt := ui.NewTester(s.view, 1320, 860)
			tt.Advance(500 * time.Millisecond)
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				tt.Frame()
			}
		})
	}
}

func TestUIFollowingLargeGridScrollAndFocus(t *testing.T) {
	s := followingHistoryFixture(119, 2)
	for i := range s.Subscriptions {
		s.Subscriptions[i].GroupName = s.Subscriptions[i].ID
	}
	tt := newTestUI(t, s.view, 1320, 860)
	tt.UseScreenReader()
	tt.Advance(400 * time.Millisecond)
	last := "打开追番 " + s.followingListCache.ids[len(s.followingListCache.ids)-1]
	if tt.HasText(last) {
		t.Fatal("offscreen poster was built before scrolling")
	}
	tt.Scroll(800, 500, 0, 40000)
	tt.Advance(400 * time.Millisecond)
	if !tt.HasText(last) || s.FollowScroll.Y <= 0 {
		t.Fatal("scrolling did not bring the last poster into the grid")
	}
	uiClick(t, tt, last)
	if s.Page != "episodes" {
		t.Fatal("the last poster did not open its episode library")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(400 * time.Millisecond)
	if s.Page != "following" || !tt.Focused(last) || s.FollowScroll.Y <= 0 {
		t.Fatal("returning did not restore the scroll position and poster focus")
	}
	uiClick(t, tt, "搜索追番")
	tt.Type("0")
	if s.FollowScroll.Y != 0 {
		t.Fatal("search did not reset the virtual grid scroll position")
	}
}

func TestUIFollowingLargeGridReflowKeepsOriginalNewResourcesTarget(t *testing.T) {
	s := followingHistoryFixture(120, 2)
	s.Downloads = nil
	s.Subscriptions[1].NewCount = 2
	s.Subscriptions[1].GroupName = "测试字幕组"
	tt := newTestUI(t, s.view, 1320, 940)
	tt.Advance(350 * time.Millisecond)
	source := requireLayoutBound(t, tt, "新资源 2 条 测试字幕组", 1320, 940)
	s.FollowSearch = s.KnownAnime[s.Subscriptions[1].AnimeID].Title
	s.followSearchChanged = true
	tt.Frame()
	tt.Advance(100 * time.Millisecond)
	tt.ClickAt(source.X+source.W/2, source.Y+source.H/2)
	if !s.ViewResources || !s.OnlyNew || s.EditID != s.Subscriptions[1].ID {
		t.Fatal("the previous hit target did not open the retained poster's new resources")
	}
}

func BenchmarkUIFollowingFilterTransition(b *testing.B) {
	uiTestImages.Do(loadTestImages)
	s := followingHistoryFixture(120, 48)
	tt := ui.NewTester(s.view, 1320, 860)
	tt.Advance(500 * time.Millisecond)
	b.ReportAllocs()
	for b.Loop() {
		for _, label := range []string{"待看 1920", "全部"} {
			if err := tt.Click(label); err != nil {
				b.Fatal(err)
			}
			tt.Advance(350 * time.Millisecond)
		}
	}
}

func downloadQueueFixture(animeCount, episodes int) *State {
	s := uiRenderFixture()
	s.Page = "downloads"
	s.Subscriptions, s.Downloads = nil, nil
	for i := 0; i < animeCount; i++ {
		id := fmt.Sprintf("download-anime-%d", i)
		s.KnownAnime[id] = Anime{ID: id, Title: fmt.Sprintf("下载性能测试番剧 %d", i), Cover: s.Catalog[i%len(s.Catalog)].Cover}
		for episode := 1; episode <= episodes; episode++ {
			d := Download{
				ID:        fmt.Sprintf("%s-%d", id, episode),
				AnimeID:   id,
				Title:     fmt.Sprintf("[测试字幕组] 下载性能测试番剧 - %02d [1080p].mkv", episode),
				Episode:   fmt.Sprintf("%02d", episode),
				Folder:    fmt.Sprintf(`C:\Downloads\Dipper\%s`, id),
				MB:        480,
				Progress:  float64((episode+i)%10) / 10,
				DownSpeed: 2.4,
				UpSpeed:   .08,
			}
			switch episode % 12 {
			case 0:
				d.Progress, d.Paused = .4, true
			case 1:
				d.Progress, d.Queued = .2, true
			case 2:
				d.Progress, d.Stopped = .7, true
			case 3:
				d.Progress, d.Failed, d.Error = .6, true, "连接超时"
			case 4:
				d.Progress = 1
			}
			s.Downloads = append(s.Downloads, d)
		}
	}
	s.downloadQueueRevision = 1
	return s
}

func BenchmarkUIDownloadQueueRebuild(b *testing.B) {
	uiTestImages.Do(loadTestImages)
	s := downloadQueueFixture(120, 48)
	tt := ui.NewTester(s.view, 1320, 860)
	tt.Advance(500 * time.Millisecond)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		tt.Frame()
	}
}

func TestWatchSummariesReuseCache(t *testing.T) {
	s := followingHistoryFixture(120, 48)
	s.recomputeWatchSummaries()
	if got := s.watchSummaryCache["anime-0"].lastWatched; got != "48" {
		t.Fatalf("recomputeWatchSummaries cached lastWatched = %q, want %q", got, "48")
	}
	_, total := s.watchSummariesWithTotal()
	if total != 1920 {
		t.Fatalf("watchSummariesWithTotal = %d, want 1920", total)
	}
	allocations := testing.AllocsPerRun(5, func() {
		_, got := s.watchSummariesWithTotal()
		if got != total {
			t.Fatalf("cached total = %d, want %d", got, total)
		}
	})
	if allocations != 0 {
		t.Fatalf("unchanged watch summaries allocated %.0f times per call", allocations)
	}

	saved := s.Subscriptions
	s.Subscriptions = nil
	if _, emptyTotal := s.watchSummariesWithTotal(); emptyTotal != 0 {
		t.Fatalf("empty subscriptions total = %d, want 0", emptyTotal)
	}
	s.Subscriptions = saved
	if _, restoredTotal := s.watchSummariesWithTotal(); restoredTotal != total {
		t.Fatalf("restored subscriptions total = %d, want %d", restoredTotal, total)
	}
}

func TestSubmissionPlanAndEpisodeChoicesReuseCache(t *testing.T) {
	s := versionComparisonFixture(40)
	matches := s.matchingResources()
	choicesFirst, byEpFirst := s.episodeChoices(matches)
	choicesSecond, byEpSecond := s.episodeChoices(matches)
	if len(choicesFirst) == 0 || &choicesFirst[0] != &choicesSecond[0] {
		t.Fatal("unchanged episode choices rebuilt choice slice")
	}
	if len(byEpFirst) != len(byEpSecond) {
		t.Fatalf("unchanged episode choices changed map size: %d vs %d", len(byEpFirst), len(byEpSecond))
	}

	planFirst := s.planSubmission()
	planSecond := s.planSubmission()
	if len(planFirst.Selected) == 0 || &planFirst.Selected[0] != &planSecond.Selected[0] {
		t.Fatal("unchanged submission plan rebuilt Selected slice")
	}
	if len(planFirst.IDs) == 0 || &planFirst.IDs[0] != &planSecond.IDs[0] {
		t.Fatal("unchanged submission plan rebuilt IDs slice")
	}

	firstID := choicesFirst[0].ID
	s.Checked[firstID] = false
	planUnchecked := s.planSubmission()
	if len(planUnchecked.Selected) != len(planFirst.Selected)-1 {
		t.Fatalf("unchecking a resource did not refresh submission plan: got %d, want %d", len(planUnchecked.Selected), len(planFirst.Selected)-1)
	}
	choicesAfterUncheck, _ := s.episodeChoices(matches)
	if &choicesAfterUncheck[0] == &choicesFirst[0] {
		t.Fatal("unchecking a resource reused the previous episode choices")
	}

	s.Checked[firstID] = true
	s.Downloads = append(s.Downloads, Download{ID: "dl-1", ResourceID: firstID, Progress: 1})
	planWithDownload := s.planSubmission()
	if planWithDownload.Completed != 1 || len(planWithDownload.New) != len(planFirst.New)-1 {
		t.Fatalf("adding a completed download did not refresh submission plan: %+v", planWithDownload)
	}
}

func TestFollowingListSnapshotReusesCacheAndInvalidates(t *testing.T) {
	s := followingHistoryFixture(60, 12)
	s.recomputeWatchSummaries()
	watch, _ := s.watchSummariesWithTotal()
	first := s.followingListSnapshot(watch)
	second := s.followingListSnapshot(watch)
	if len(first.indices) != 60 || &first.indices[0] != &second.indices[0] || &first.ids[0] != &second.ids[0] {
		t.Fatal("unchanged following list rebuilt indices or ids")
	}
	allocations := testing.AllocsPerRun(5, func() {
		_ = s.followingListSnapshot(watch)
	})
	if allocations != 0 {
		t.Fatalf("unchanged following list allocated %.0f times per call", allocations)
	}

	s.FollowOnlyUnwatched = true
	filtered := s.followingListSnapshot(watch)
	if len(filtered.indices) >= len(first.indices) {
		t.Fatalf("unwatched filter did not narrow following list: %d vs %d", len(filtered.indices), len(first.indices))
	}

	s.FollowOnlyUnwatched = false
	s.FollowSearch = "星海旅记 5"
	searched := s.followingListSnapshot(watch)
	if len(searched.indices) == 0 || len(searched.indices) >= len(first.indices) {
		t.Fatalf("search filter did not narrow following list: %d vs %d", len(searched.indices), len(first.indices))
	}
}

func TestRuleChangesReuseEpisodeOrder(t *testing.T) {
	for _, managed := range []bool{false, true} {
		s := versionComparisonFixture(240)
		if managed {
			s.setResourceList(s.ResourceList)
		}
		s.OnlyMatches = true
		s.Rule = Rule{All: []string{"1080p"}}
		first := s.resourceListSnapshot()
		visible, duplicates, _ := s.previewResourceRows(false, nil)
		if len(first.matching) != 480 || len(visible) != 480 || duplicates["1"] != 2 {
			t.Fatal("expected two 1080p releases per episode")
		}
		s.Rule = Rule{All: []string{"720p"}}
		second := s.resourceListSnapshot()
		visible, duplicates, _ = s.previewResourceRows(false, nil)
		if len(second.matching) != 240 || len(visible) != 240 || duplicates["1"] != 1 ||
			visible[0].ID != "resource-2" || second.matches["resource-0"].ok {
			t.Fatal("rule change retained stale matches or duplicate counts")
		}
		if &first.sorted[0] != &second.sorted[0] {
			t.Fatalf("rule change sorted unchanged episodes again (managed=%t)", managed)
		}
		replacement := append([]Resource(nil), s.ResourceList...)
		replacement[0].Episode = "241"
		if managed {
			s.setResourceList(replacement)
		} else {
			s.ResourceList[0] = replacement[0]
		}
		sorted := s.resourceListSnapshot().sorted
		if sorted[0].ID != "resource-1" || sorted[len(sorted)-1].ID != "resource-0" {
			t.Fatalf("changed episodes retained stale order (managed=%t)", managed)
		}
	}
}

func TestResourceListAndFilterReuseCache(t *testing.T) {
	s := versionComparisonFixture(40)
	first := s.resourceListSnapshot()
	second := s.resourceListSnapshot()
	if len(first.sorted) == 0 || len(first.matching) == 0 {
		t.Fatal("resource fixture did not produce sorted matches")
	}
	if &first.sorted[0] != &second.sorted[0] {
		t.Fatal("unchanged resource list rebuilt sorted resources")
	}
	if &first.matching[0] != &second.matching[0] {
		t.Fatal("unchanged resource list rebuilt matching resources")
	}

	matches := s.matchingResources()
	_, byEpisode := s.episodeChoices(matches)
	visible, _, _ := s.previewResourceRows(false, byEpisode)
	reused, _, _ := s.previewResourceRows(false, byEpisode)
	if len(visible) == 0 || &visible[0] != &reused[0] {
		t.Fatal("unchanged resource filters rebuilt visible rows")
	}

	s.EpisodeFilter = visible[0].Episode
	changed, _, _ := s.previewResourceRows(false, byEpisode)
	if len(changed) == 0 || &visible[0] == &changed[0] {
		t.Fatal("resource filter change reused the previous visible rows")
	}

	s.EpisodeFilter = ""
	s.OnlyDownloaded = true
	s.Downloads = []Download{{ID: "hash-resolved", ResourceID: "other-id", Progress: 1}}
	s.downloadLookup = indexDownloads(s.Downloads)
	s.resourceHashes = map[string]string{}
	beforeHash, _, _ := s.previewResourceRows(false, byEpisode)
	if len(beforeHash) != 0 {
		t.Fatalf("expected 0 downloaded rows before hash resolution, got %d", len(beforeHash))
	}
	s.resourceHashes[visible[0].ID] = "hash-resolved"
	afterHash, _, _ := s.previewResourceRows(false, byEpisode)
	if len(afterHash) != 1 || afterHash[0].ID != visible[0].ID {
		t.Fatalf("resourceHashes update did not refresh OnlyDownloaded rows: %+v", afterHash)
	}
}

func TestSetHistoryInvalidatesResourceListCacheBeforeSelection(t *testing.T) {
	s := versionComparisonFixture(2)
	s.viewFrame = 1
	_ = s.resourceListSnapshot()

	s.setHistory([]source.Resource{{
		ID:     "replacement",
		Title:  "[测试组] 星海日记 - 01 [1080p].mkv",
		Magnet: "magnet:?xt=urn:btih:replacement",
	}})

	cache := s.resourceListSnapshot()
	if len(cache.sorted) != 1 || cache.sorted[0].ID != "replacement" {
		t.Fatalf("resource cache retained the previous history after setHistory: %+v", cache.sorted)
	}
}

func TestDownloadQueueSnapshotReusesCache(t *testing.T) {
	s := downloadQueueFixture(4, 8)
	first := s.downloadQueueSnapshot("")
	second := s.downloadQueueSnapshot("")
	if len(first.visible) == 0 || len(first.groups) == 0 || len(first.groups[0].indices) == 0 {
		t.Fatal("download queue fixture did not produce a visible group")
	}
	if &first.visible[0] != &second.visible[0] {
		t.Fatal("unchanged download queue rebuilt visible indexes")
	}
	if &first.groups[0].indices[0] != &second.groups[0].indices[0] {
		t.Fatal("unchanged download queue rebuilt group indexes")
	}
	if first.active != second.active || first.queued != second.queued || first.finished != second.finished {
		t.Fatalf("unchanged download queue changed its cached counts: first=%+v second=%+v", first, second)
	}

	s.Downloads[0].Progress = 1
	s.invalidateDownloadQueueCache()
	changed := s.downloadQueueSnapshot("")
	if &first.visible[0] == &changed.visible[0] {
		t.Fatal("invalidated download queue reused visible indexes")
	}

	targetID := s.Downloads[0].AnimeID
	beforeRename := s.downloadQueueSnapshot("重命名后的番剧")
	if len(beforeRename.visible) != 0 {
		t.Fatalf("unexpected match before title update: %d", len(beforeRename.visible))
	}
	s.setKnownAnime(targetID, Anime{ID: targetID, Title: "重命名后的番剧"})
	afterRename := s.downloadQueueSnapshot("重命名后的番剧")
	if len(afterRename.visible) == 0 {
		t.Fatal("setKnownAnime title update did not invalidate downloadQueueSnapshot")
	}
}

func TestUIFollowingSummariesTrackLiveDownloadsAndFallbacks(t *testing.T) {
	s := uiFixture(t, "following")
	s.Subscriptions = []Subscription{
		{ID: "first", AnimeID: "render-1", GroupName: "第一组"},
		{ID: "second", AnimeID: "render-1", GroupName: "第二组"},
		{ID: "fallback", AnimeID: "render-2", GroupName: "缓存组", Completed: 4, Unwatched: 2, LastWatchedEpisode: "02"},
	}
	s.Downloads = []Download{
		{AnimeID: "render-1", Episode: "01", Progress: 1, Watched: true},
		{AnimeID: "render-1", Episode: "03", Progress: 1},
		{AnimeID: "render-1", Episode: "04", Progress: 1, Failed: true},
		{AnimeID: "render-1", Episode: "05", Progress: .5},
		{AnimeID: "unfollowed", Episode: "01", Progress: 1},
	}
	tt := newTestUI(t, s.view, 1320, 860)
	uiRequireText(t, tt, "3 未看", "待看 3", "未看 1 集", "未看 2 集", "已完成 2 个下载", "已完成 4 个下载", "看到第 1 集", "看到第 2 集")

	s.Downloads[1].Watched = true
	s.Downloads[3].Progress = 1
	s.Downloads = append(s.Downloads, Download{AnimeID: "render-2", Episode: "06", Progress: 1})
	s.recomputeWatchSummaries()
	tt.Frame()
	uiRequireText(t, tt, "2 未看", "待看 2", "已完成 3 个下载", "已完成 1 个下载", "看到第 3 集")
	if tt.HasText("未看 2 集") || tt.HasText("已完成 4 个下载") {
		t.Fatal("following cards retained the old download summary after live downloads changed")
	}
}
