package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/steampixel007/Dipper/internal/core"
	"github.com/steampixel007/Dipper/internal/downloader"
	"github.com/steampixel007/Dipper/internal/player"
	"github.com/steampixel007/Dipper/internal/source"
)

func TestPlayerDetectCacheReusesAcrossFramesAndInvalidates(t *testing.T) {
	s := uiFixture(t, "settings")
	s.ConfigDir = t.TempDir()
	calls := 0
	s.DetectPlayer = func(mode, custom string) player.Detected {
		calls++
		if custom != "" {
			return player.Detected{Kind: player.KindMPV, Path: custom}
		}
		return player.Detected{Kind: player.KindMPV, Path: "/usr/bin/mpv", Auto: true}
	}

	tt := newTestUIWith(t, s.view, 1280, 820, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	for range 10 {
		tt.Frame()
	}
	if calls != 1 {
		t.Fatalf("DetectPlayer called %d times across 10 Settings frames, want 1", calls)
	}

	// Changing player mode invalidates the cache.
	s.setPlayerMode(player.ModeMPV)
	tt.Frame()
	tt.Frame()
	if calls != 2 {
		t.Fatalf("DetectPlayer called %d times after setPlayerMode, want 2", calls)
	}

	// Saving a valid custom path validates once and seeds the cache without probing twice on render.
	s.playerPathDraft = "/opt/mpv"
	s.savePlayerPath()
	s.playerNotice = ""
	tt.Frame()
	tt.Frame()
	if calls != 3 {
		t.Fatalf("DetectPlayer called %d times after savePlayerPath + frames, want 3", calls)
	}

	// Clearing path invalidates and re-probes once when status text renders.
	s.clearPlayerPath()
	s.playerNotice = ""
	tt.Frame()
	tt.Frame()
	if calls != 4 {
		t.Fatalf("DetectPlayer called %d times after clearPlayerPath + frames, want 4", calls)
	}

	// Leaving and re-entering Settings invalidates so newly installed players are picked up once.
	s.enterPage("browse")
	s.enterPage("settings")
	tt.Frame()
	tt.Frame()
	if calls != 5 {
		t.Fatalf("DetectPlayer called %d times after re-entering Settings, want 5", calls)
	}
}

type blockingPlayEngine struct {
	playTestEngine
	started chan struct{}
	release chan struct{}
}

func (e *blockingPlayEngine) PlayableFiles(id string) ([]string, error) {
	select {
	case e.started <- struct{}{}:
	default:
	}
	<-e.release
	return e.playTestEngine.PlayableFiles(id)
}

func TestPlayFileFromDialogRunsOffUIThread(t *testing.T) {
	s := uiFixture(t, "episodes")
	folder := s.Subscriptions[0].Folder
	ep1 := filepath.Join(folder, "ep01.mkv")
	ep2 := filepath.Join(folder, "ep02.mkv")
	eng := &blockingPlayEngine{
		playTestEngine: playTestEngine{files: []string{ep1, ep2}},
		started:        make(chan struct{}, 1),
		release:        make(chan struct{}),
	}
	s.Engine = eng
	s.DetectPlayer = func(string, string) player.Detected {
		return player.Detected{Kind: player.KindMPV, Path: "/usr/bin/mpv", Auto: true}
	}
	updates := make(chan func(), 8)
	s.Update = func(fn func()) { updates <- fn }
	const hash = "ffffffffffffffffffffffffffffffffffffffff"
	s.Downloads = []Download{{ID: hash, AnimeID: s.AnimeID, Episode: "01", Folder: folder, Progress: 1}}

	launchErr := errors.New("mpv exited")
	launched := false
	s.LaunchPlayer = func(player.Detected, player.LaunchOptions) (*player.Session, error) {
		launched = true
		return nil, launchErr
	}
	s.FilesOpen = true
	s.FilesID = hash

	// Must return immediately on the UI thread without waiting on PlayableFiles.
	doneCall := make(chan struct{})
	go func() {
		s.playFileFromDialog(hash, folder, ep1, false)
		close(doneCall)
	}()
	select {
	case <-doneCall:
	case <-time.After(2 * time.Second):
		close(eng.release)
		t.Fatal("playFileFromDialog blocked the UI thread on Engine.PlayableFiles")
	}
	if !s.Busy {
		close(eng.release)
		t.Fatal("playFileFromDialog did not mark state Busy while running asynchronously")
	}
	select {
	case <-eng.started:
	case <-time.After(2 * time.Second):
		close(eng.release)
		t.Fatal("PlayableFiles was not invoked in background goroutine")
	}
	close(eng.release)

	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	for s.Busy {
		select {
		case fn := <-updates:
			fn()
		case <-deadline.C:
			t.Fatal("timed out waiting for async playFileFromDialog completion")
		}
	}
	if !launched {
		t.Fatal("LaunchPlayer was not called")
	}
	if s.FilesError != launchErr.Error() || s.SaveError != launchErr.Error() {
		t.Fatalf("error propagation mismatch: FilesError=%q SaveError=%q want=%q", s.FilesError, s.SaveError, launchErr.Error())
	}
}

func TestCloneRuleDeepCopiesWithoutSharingSlicesOrVersion(t *testing.T) {
	v := core.ReleaseVersion{Height: 1080, Language: core.SubtitleSimplified, Video: "HEVC", Container: "MKV"}
	orig := Rule{
		All:     []string{"1080p", "简日"},
		None:    []string{"720p"},
		Any:     [][]string{{"CHS", "简体"}, {}},
		Version: &v,
	}
	cloned := cloneRule(orig)
	if !reflect.DeepEqual(cloned.All, orig.All) || !reflect.DeepEqual(cloned.None, orig.None) ||
		len(cloned.Any) != 2 || !reflect.DeepEqual(cloned.Any[0], orig.Any[0]) || cloned.Any[1] != nil ||
		cloned.Version == nil || *cloned.Version != v {
		t.Fatalf("cloned rule mismatch: %+v", cloned)
	}
	cloned.All[0] = "MUTATED"
	cloned.None[0] = "MUTATED"
	cloned.Any[0][0] = "MUTATED"
	cloned.Version.Height = 720
	if orig.All[0] != "1080p" || orig.None[0] != "720p" || orig.Any[0][0] != "CHS" || orig.Version.Height != 1080 {
		t.Fatalf("mutating cloned rule leaked into original: %+v (version=%+v)", orig, *orig.Version)
	}
	empty := cloneRule(Rule{All: []string{}, None: []string{}, Any: [][]string{}})
	if empty.All != nil || empty.None != nil || empty.Any != nil || empty.Version != nil {
		t.Fatalf("empty slices were not normalized to nil: %+v", empty)
	}
}

func TestGroupPreviewAndAlternativeLanguageCacheReusesAndInvalidates(t *testing.T) {
	s := newState(t.TempDir())
	detail := source.Detail{
		Anime: source.Anime{ID: "a1", Title: "星海旅记"},
		Groups: []source.Group{
			{
				ID: "g1", Name: "组A", Count: 2,
				Preview: []source.Resource{
					{ID: "r1", Title: "[组A] 星海旅记 - 01 [1080p][繁日内嵌][MP4]", Size: 300_000_000},
					{ID: "r2", Title: "[组A] 星海旅记 - 02 [1080p][繁日内嵌][MP4]", Size: 300_000_000},
				},
			},
			{
				ID: "g2", Name: "组B", Count: 2,
				Preview: []source.Resource{
					{ID: "r3", Title: "[组B] 星海旅记 - 01 [1080p][简日内嵌][MKV]", Size: 400_000_000},
					{ID: "r4", Title: "[组B] 星海旅记 - 02 [1080p][简日内嵌][MKV]", Size: 400_000_000},
				},
			},
		},
	}
	s.applyDetail("a1", detail, "", "")
	if len(s.groupPreviewCache) != 2 || !s.groupPreviewCache[0].ready || !s.groupPreviewCache[1].ready {
		t.Fatalf("applyDetail did not precompute group preview cache: %+v", s.groupPreviewCache)
	}
	firstSummary := s.groupPreviewSummary(0)
	if firstSummary == "" || s.groupPreviewSummary(0) != firstSummary {
		t.Fatalf("unexpected group preview summary: %q", firstSummary)
	}

	s.Group = 0
	s.VersionLanguage = core.SubtitleSimplified
	if alt := s.alternativeGroupWithLanguage(core.SubtitleSimplified); alt != 1 {
		t.Fatalf("alternativeGroupWithLanguage = %d, want 1", alt)
	}
	if !s.altGroupCache.ready || s.altGroupCache.result != 1 {
		t.Fatalf("alternativeGroupWithLanguage was not cached: %+v", s.altGroupCache)
	}

	// Updating group 1's preview to traditional Chinese invalidates both summary and alternative cache.
	s.GroupPreviews[1] = []source.Resource{
		{ID: "r5", Title: "[组B] 星海旅记 - 01 [720p][繁日内嵌][MP4]", Size: 200_000_000},
	}
	s.invalidateGroupPreview(1)
	if alt := s.alternativeGroupWithLanguage(core.SubtitleSimplified); alt != -1 {
		t.Fatalf("stale alternativeGroupWithLanguage = %d after preview change, want -1", alt)
	}
	if got := s.groupPreviewSummary(1); got == "" || got == firstSummary {
		t.Fatalf("updated group 1 summary = %q, expected 720p summary", got)
	}
}

func TestLibraryProjectionCacheReusesAndInvalidates(t *testing.T) {
	s := newState(t.TempDir())
	s.project(core.State{
		Anime: []core.AnimeRecord{{Anime: core.Anime{ID: "a1", Title: "星海旅记"}}},
		Subscriptions: []core.Subscription{{
			ID: "sub-1", Anime: core.Anime{ID: "a1", Title: "星海旅记"}, Group: core.Group{ID: "g1", Name: "组A"},
		}},
		Tasks: []core.TaskRecord{
			{Task: core.DownloadTask{Hash: "h2", AnimeID: "a1", Resource: core.Resource{ID: "r2", Title: "[组A] 星海旅记 - 02 [1080p][简日][MKV]"}}},
			{Task: core.DownloadTask{Hash: "h1a", AnimeID: "a1", Resource: core.Resource{ID: "r1a", Title: "[组A] 星海旅记 - 01 [1080p][简日][MKV]"}}},
			{Task: core.DownloadTask{Hash: "h1b", AnimeID: "a1", Resource: core.Resource{ID: "r1b", Title: "[组A] 星海旅记 - 01 [720p][简日][MP4]"}}},
		},
	}, []downloader.Snapshot{
		{ID: "h2", Progress: 1, Complete: true},
		{ID: "h1a", Progress: 1, Complete: true},
		{ID: "h1b", Progress: 1, Complete: true},
	})

	p1 := s.libraryProjectionFor("a1")
	p2 := s.libraryProjectionFor("a1")
	if len(p1.indices) != 3 || &p1.indices[0] != &p2.indices[0] || &p1.rowDetails[0] != &p2.rowDetails[0] {
		t.Fatal("libraryProjectionFor did not reuse cached slices across calls")
	}
	if p1.completedCount != 3 || p1.unwatchedCount != 3 || !p1.hasNext || s.Downloads[p1.nextIndex].ID != "h1a" {
		t.Fatalf("unexpected initial library projection: %+v", p1)
	}
	if p1.rowDetails[0] == p1.rowDetails[1] {
		t.Fatalf("duplicate episodes should have distinct version labels: %+v", p1.rowDetails)
	}

	// Watch status change via recomputeWatchSummaries must invalidate the projection.
	s.applyInMemoryWatchedTarget(p1.nextIndex, "h1a", "", true)
	s.recomputeWatchSummaries()
	p3 := s.libraryProjectionFor("a1")
	if p3.unwatchedCount != 2 || s.Downloads[p3.nextIndex].ID != "h1b" {
		t.Fatalf("library projection did not invalidate after watch update: %+v", p3)
	}

	// Direct mutation in fixture mode (downloadQueueRevision == 0) must also invalidate.
	fixture := uiFixture(t, "episodes")
	f1 := fixture.libraryProjectionFor(fixture.AnimeID)
	if !f1.hasNext {
		t.Fatal("fixture has no unwatched completed episode")
	}
	fixture.Downloads[f1.nextIndex].Watched = true
	f2 := fixture.libraryProjectionFor(fixture.AnimeID)
	if f2.unwatchedCount != f1.unwatchedCount-1 {
		t.Fatalf("fixture mode library projection missed direct Watched mutation: before=%d after=%d", f1.unwatchedCount, f2.unwatchedCount)
	}
}

func TestTitleSamplesQuickWordsAndWordMatchCountCaches(t *testing.T) {
	s := newState(t.TempDir())
	s.viewFrame = 1
	s.ResourceList = buildResources([]source.Resource{
		{ID: "1", Title: "[组A] 星海旅记 - 01 [1080p][简日][MKV]", Published: "2026-10-01"},
		{ID: "2", Title: "[组A] 星海旅记 - 02 [1080p][简日][MKV]", Published: "2026-10-08"},
		{ID: "3", Title: "[组A] 星海旅记 - 01 [720p][繁日][MP4]", Published: "2026-10-02"},
	})

	samples1 := s.titleSamples()
	samples2 := s.titleSamples()
	if len(samples1) != 2 || &samples1[0] != &samples2[0] {
		t.Fatal("titleSamples did not reuse cached slice")
	}
	words1 := s.quickWords()
	words2 := s.quickWords()
	if len(words1) == 0 || &words1[0] != &words2[0] {
		t.Fatal("quickWords did not reuse cached slice")
	}

	// Word match counts cache per (resources, rule) and invalidate when Rule changes.
	want1080 := s.countRuleMatchesWithWord("1080p", wordWant)
	avoid1080 := s.countRuleMatchesWithWord("1080p", wordAvoid)
	if want1080 != 2 || avoid1080 != 1 {
		t.Fatalf("word counts = (%d, %d), want (2, 1)", want1080, avoid1080)
	}
	if len(s.resourceListCache.wordMatchCounts) != 2 {
		t.Fatalf("wordMatchCounts not populated: %+v", s.resourceListCache.wordMatchCounts)
	}

	// Changing s.Rule invalidates wordMatchCounts while keeping titleSamples & quickWords cached.
	s.Rule = Rule{All: []string{"MP4"}}
	if got := s.countRuleMatchesWithWord("1080p", wordWant); got != 0 {
		t.Fatalf("word count after rule change = %d, want 0", got)
	}
	samplesAfterRule := s.titleSamples()
	if &samplesAfterRule[0] != &samples1[0] {
		t.Fatal("rule-only change unnecessarily invalidated titleSamples cache")
	}

	// Changing ResourceList invalidates both content caches and wordMatchCounts.
	s.viewFrame = 2
	s.ResourceList = append(s.ResourceList, buildResources([]source.Resource{
		{ID: "4", Title: "[组A] 星海旅记 - 03 [1080p][简日][MP4]", Published: "2026-10-15"},
	})...)
	if got := s.countRuleMatchesWithWord("1080p", wordWant); got != 1 {
		t.Fatalf("word count after adding resource = %d, want 1", got)
	}
	samples3 := s.titleSamples()
	if &samples3[0] == &samples1[0] {
		t.Fatal("titleSamples cache did not invalidate after ResourceList changed")
	}
}

func TestSidebarDownloadStatsFollowedSetAndBrowseCatalogCaches(t *testing.T) {
	s := newState(t.TempDir())
	s.setCatalog(catalogKey{Year: 2026, Season: "秋"}, []source.Anime{
		{ID: "a1", Title: "Ｆｒｉｅｒｅｎ 葬送的芙莉莲", Day: "5"},
		{ID: "a2", Title: "星海旅记", Day: "1"},
		{ID: "a3", Title: "星海番外", Day: "5"},
	})
	s.Day = -1
	s.Search = "frieren"
	f1, ids1 := s.filteredCatalogSnapshot()
	f2, ids2 := s.filteredCatalogSnapshot()
	if len(f1) != 1 || f1[0].ID != "a1" || &f1[0] != &f2[0] || &ids1[0] != &ids2[0] {
		t.Fatalf("filteredCatalogSnapshot did not reuse cached result: %+v", f1)
	}
	s.Search = ""
	s.Day = 5
	fDay, _ := s.filteredCatalogSnapshot()
	if len(fDay) != 2 || fDay[0].ID != "a1" || fDay[1].ID != "a3" {
		t.Fatalf("filteredCatalogSnapshot day=5 = %+v, want [a1 a3]", fDay)
	}

	s.project(core.State{
		Subscriptions: []core.Subscription{
			{ID: "s1", Anime: core.Anime{ID: "a1", Title: "芙莉莲"}, Group: core.Group{ID: "g1"}, LastError: "timeout"},
			{ID: "s2", Anime: core.Anime{ID: "a2", Title: "星海旅记"}, Group: core.Group{ID: "g1"}},
		},
		Tasks: []core.TaskRecord{
			{Task: core.DownloadTask{Hash: "d1", AnimeID: "a1"}},
			{Task: core.DownloadTask{Hash: "d2", AnimeID: "a2"}},
			{Task: core.DownloadTask{Hash: "d3", AnimeID: "a2"}},
		},
	}, []downloader.Snapshot{
		{ID: "d1", Progress: 0.5, DownloadSpeed: 2_000_000, UploadSpeed: 500_000},
		{ID: "d2", Progress: 0.2, Error: "disk full"},
		{ID: "d3", Progress: 1, Complete: true, AutoStopped: true},
	})

	subStats := s.subscriptionStatsSnapshot()
	if subStats.failedChecks != 1 || !s.isFollowingAnime("a1") || !s.isFollowingAnime("a2") || s.isFollowingAnime("a3") {
		t.Fatalf("subscription stats mismatch: %+v", subStats)
	}
	dlStats1 := s.downloadStatsSnapshot()
	dlStats2 := s.downloadStatsSnapshot()
	if dlStats1.queuedCount != 2 || dlStats1.failedCount != 1 || len(dlStats1.historyIndices) != 1 ||
		s.downloadSpeed() != 2 || s.uploadSpeed() != 0.5 ||
		&dlStats1.historyIndices[0] != &dlStats2.historyIndices[0] {
		t.Fatalf("download stats mismatch: %+v", dlStats1)
	}

	// In-memory unfollow must invalidate followedAnime cache.
	s.removeSubscription("s1")
	if s.isFollowingAnime("a1") || s.subscriptionStatsSnapshot().failedChecks != 0 {
		t.Fatalf("subscription stats cache stale after in-memory removeSubscription: %+v", s.subscriptionStatsSnapshot())
	}
}

func BenchmarkCloneRule(b *testing.B) {
	v := core.ReleaseVersion{Height: 1080, Language: core.SubtitleSimplified, Video: "HEVC", Container: "MKV", Subtitles: "简日内嵌"}
	rule := Rule{
		All:     []string{"1080p", "简日", "HEVC"},
		None:    []string{"720p", "合集"},
		Any:     [][]string{{"CHS", "简体"}, {"MKV", "MP4"}},
		Version: &v,
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		_ = cloneRule(rule)
	}
}

func BenchmarkHotpathBrowseAndFollowLookup(b *testing.B) {
	s := newState(b.TempDir())
	rows := make([]source.Anime, 0, 200)
	for i := range 200 {
		rows = append(rows, source.Anime{
			ID:    fmt.Sprintf("anime-%03d", i),
			Title: fmt.Sprintf("测试番剧标题 第 %03d 部 Show-%03d", i, i),
			Day:   fmt.Sprintf("%d", i%7),
		})
	}
	s.setCatalog(catalogKey{Year: 2026, Season: "秋"}, rows)
	subs := make([]core.Subscription, 0, 40)
	for i := range 40 {
		subs = append(subs, core.Subscription{
			ID:    fmt.Sprintf("sub-%02d", i),
			Anime: core.Anime{ID: fmt.Sprintf("anime-%03d", i*5), Title: fmt.Sprintf("Show-%03d", i*5)},
			Group: core.Group{ID: "g1"},
		})
	}
	s.project(core.State{Subscriptions: subs}, nil)
	s.Day = -1
	s.Search = "show"

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		filtered, _ := s.filteredCatalogSnapshot()
		followed := 0
		for _, a := range filtered {
			if s.isFollowingAnime(a.ID) {
				followed++
			}
		}
		if followed == 0 {
			b.Fatal("expected followed items")
		}
	}
}

func BenchmarkHotpathLibraryProjection(b *testing.B) {
	s := newState(b.TempDir())
	tasks := make([]core.TaskRecord, 0, 200)
	snaps := make([]downloader.Snapshot, 0, 200)
	for i := range 200 {
		ep := (i / 2) + 1
		res := "1080p"
		if i%2 == 1 {
			res = "720p"
		}
		hash := fmt.Sprintf("%040x", i+1)
		tasks = append(tasks, core.TaskRecord{
			Task: core.DownloadTask{
				Hash:    hash,
				AnimeID: "a1",
				Resource: core.Resource{
					ID:    fmt.Sprintf("r-%d", i),
					Title: fmt.Sprintf("[字幕组] 长期番剧 - %02d [%s][简日内嵌][MKV]", ep, res),
				},
			},
		})
		snaps = append(snaps, downloader.Snapshot{ID: hash, Progress: 1, Complete: true})
	}
	s.project(core.State{
		Subscriptions: []core.Subscription{{ID: "sub-1", Anime: core.Anime{ID: "a1", Title: "长期番剧"}, Group: core.Group{ID: "g1"}}},
		Tasks:         tasks,
	}, snaps)

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		proj := s.libraryProjectionFor("a1")
		if len(proj.indices) != 200 {
			b.Fatalf("len=%d", len(proj.indices))
		}
	}
}

func BenchmarkHotpathGroupPreviewAndWordCount(b *testing.B) {
	s := newState(b.TempDir())
	groups := make([]source.Group, 0, 12)
	for g := range 12 {
		preview := make([]source.Resource, 0, 16)
		for i := range 16 {
			lang := "简日内嵌"
			if g%2 == 0 {
				lang = "繁日内嵌"
			}
			preview = append(preview, source.Resource{
				ID:    fmt.Sprintf("g%d-r%d", g, i),
				Title: fmt.Sprintf("[组%d] 番剧名 - %02d [1080p][%s][MKV]", g, i+1, lang),
				Size:  400_000_000,
			})
		}
		groups = append(groups, source.Group{ID: fmt.Sprintf("g%d", g), Name: fmt.Sprintf("组%d", g), Count: 16, Preview: preview})
	}
	s.applyDetail("a1", source.Detail{Anime: source.Anime{ID: "a1", Title: "番剧名"}, Groups: groups}, "", "")
	s.Group = 0
	s.VersionLanguage = core.SubtitleSimplified
	s.ResourceList = buildResources(groups[0].Preview)
	s.viewFrame = 1

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		for i := range s.Groups {
			_ = s.groupPreviewSummary(i)
		}
		_ = s.alternativeGroupWithLanguage(core.SubtitleSimplified)
		_ = s.titleSamples()
		_ = s.quickWords()
		_ = s.countRuleMatchesWithWord("1080p", wordWant)
		_ = s.countRuleMatchesWithWord("1080p", wordAvoid)
	}
}
