package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/steampixel007/Dipper/internal/core"
	"github.com/steampixel007/Dipper/internal/downloader"
	"github.com/steampixel007/Dipper/internal/source"
)

func TestProductionPackageExcludesFixtureCoverEmbeds(t *testing.T) {
	out, err := exec.Command("go", "list", "-json", ".").Output()
	if err != nil {
		t.Fatalf("go list -json .: %v", err)
	}
	var pkg struct {
		EmbedFiles []string `json:"EmbedFiles"`
	}
	if err := json.Unmarshal(out, &pkg); err != nil {
		t.Fatalf("parse go list output: %v", err)
	}
	for _, f := range pkg.EmbedFiles {
		if strings.HasSuffix(strings.ToLower(f), ".jpg") {
			t.Fatalf("production package still embeds fixture cover %q", f)
		}
	}
}

func TestLoadFixtureCoversTracksCoverOrderForEviction(t *testing.T) {
	resetCoverCache(t)
	if err := loadFixtureCovers(); err != nil {
		t.Fatalf("loadFixtureCovers: %v", err)
	}
	if cachedCover("3887.jpg") == nil {
		t.Fatal("fixture cover 3887.jpg was not loaded")
	}
	coversMu.Lock()
	tracked := slices.Contains(coverOrder, "3887.jpg")
	coversMu.Unlock()
	if !tracked {
		t.Fatal("fixture cover 3887.jpg was written to covers without entering coverOrder")
	}
	evictCoversReserve(nil, coverMemoryCap)
	if cachedCover("3887.jpg") != nil {
		t.Fatal("fixture cover 3887.jpg was never evicted under memory pressure")
	}
}

func TestSecondaryInstanceSkipsImageLoad(t *testing.T) {
	dir := t.TempDir()
	firstLoaded := false
	first, err := prepareOwnedInstance(t.Context(), dir, func() { firstLoaded = true })
	if err != nil || first == nil {
		t.Fatalf("first acquire = %v, %v", first, err)
	}
	defer first.Close()
	if !firstLoaded {
		t.Fatal("owning instance did not run startup image loader")
	}

	secondLoaded := false
	second, err := prepareOwnedInstance(t.Context(), dir, func() { secondLoaded = true })
	if err != nil || second != nil {
		t.Fatalf("second acquire = %v, %v; want nil, nil", second, err)
	}
	if secondLoaded {
		t.Fatal("secondary activation launch unexpectedly decoded UI assets")
	}
	select {
	case <-first.Activations():
	case <-time.After(2 * time.Second):
		t.Fatal("first instance did not receive activation from secondary launch")
	}
}

func TestSourceRouteSwitchReusesProbedCatalog(t *testing.T) {
	s, mu := routeFixture(t, "settings")
	initial := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(routeCatalogMarkup))
	}))
	defer initial.Close()

	const routeTwoMarkup = `<div class="sk-bangumi" data-dayofweek="2"><ul class="an-ul"><li><span data-bangumiid="42" data-src="/cover-b.png"></span><a class="an-text" href="/Home/Bangumi/42">线路二新番</a></li></ul></div>`
	var requests atomic.Int32
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		_, _ = w.Write([]byte(routeTwoMarkup))
	}))
	defer good.Close()

	s.Source = source.New(initial.URL)
	s.SourceRoutes[0].Origin = initial.URL
	s.SourceRoutes[1].Origin = good.URL
	s.Ctx = t.Context()

	s.switchSourceRoute(s.SourceRoutes[1].Label)
	waitRouteSwitch(t, mu, func() bool { return s.SourceTesting })

	mu.Lock()
	defer mu.Unlock()
	if s.SourceLoading {
		t.Fatal("switchSourceRoute started a redundant background catalog refresh")
	}
	if got := requests.Load(); got != 1 {
		t.Fatalf("target origin received %d catalog requests, want 1", got)
	}
	if len(s.Catalog) != 1 || s.Catalog[0].ID != "42" || s.Catalog[0].Title != "线路二新番" {
		t.Fatalf("catalog was not populated from probed response: %+v", s.Catalog)
	}
}

func TestDetailCacheBoundedLRU(t *testing.T) {
	s := newState("")
	origin := s.sourceOriginKey()
	for i := range detailCacheLimit {
		id := fmt.Sprintf("anime-%d", i)
		s.cacheDetail(id, origin, source.Detail{Anime: source.Anime{ID: id, Title: id}})
	}
	// Touch anime-0 so anime-1 becomes the least recently used entry.
	if _, ok := s.cachedDetail("anime-0"); !ok {
		t.Fatal("anime-0 missing before overflow")
	}
	for i := detailCacheLimit; i < detailCacheLimit+8; i++ {
		id := fmt.Sprintf("anime-%d", i)
		s.cacheDetail(id, origin, source.Detail{Anime: source.Anime{ID: id, Title: id}})
	}
	if len(s.detailCache) != detailCacheLimit {
		t.Fatalf("detailCache size = %d, want capped at %d", len(s.detailCache), detailCacheLimit)
	}
	if _, ok := s.cachedDetail("anime-0"); !ok {
		t.Fatal("recently read anime-0 was evicted instead of older untouched entries")
	}
	if _, ok := s.cachedDetail("anime-1"); ok {
		t.Fatal("oldest untouched entry anime-1 was not evicted")
	}
}

func TestProjectPrunesRemovedTasksFromKnownCompletion(t *testing.T) {
	s := newState(t.TempDir())
	h1 := "1111111111111111111111111111111111111111"
	h2 := "2222222222222222222222222222222222222222"
	stateTwo := core.State{
		Tasks: []core.TaskRecord{
			{Task: core.DownloadTask{Hash: h1, AnimeID: "a1", Resource: core.Resource{Title: "ep1.mkv"}}},
			{Task: core.DownloadTask{Hash: h2, AnimeID: "a1", Resource: core.Resource{Title: "ep2.mkv"}}},
		},
	}
	s.project(stateTwo, []downloader.Snapshot{
		{ID: h1, Progress: 1, Complete: true},
		{ID: h2, Progress: 1, Complete: true},
	})
	if len(s.knownCompletion) != 2 {
		t.Fatalf("initial knownCompletion = %v, want 2 entries", s.knownCompletion)
	}

	stateOne := core.State{
		Tasks: []core.TaskRecord{stateTwo.Tasks[0]},
	}
	s.project(stateOne, []downloader.Snapshot{
		{ID: h1, Progress: 1, Complete: true},
	})
	if _, exists := s.knownCompletion[h2]; exists {
		t.Fatalf("removed task %s still lingers in knownCompletion: %v", h2, s.knownCompletion)
	}
	if !s.knownCompletion[h1] {
		t.Fatalf("live task %s lost completion state: %v", h1, s.knownCompletion)
	}
}

func TestPreloadSearchCacheAvoidsUIThreadDiskRead(t *testing.T) {
	dir := t.TempDir()
	origin := "https://mikanani.me"
	var cache searchCacheFile
	cache.put(origin, "芙莉莲", []source.Anime{{ID: "3141", Title: "葬送的芙莉莲"}}, time.Now())
	var disk searchCacheDisk
	disk.write(t.Context(), dir, cache)

	s := uiFixture(t, "browse")
	s.Dir = dir
	s.Source = source.New(origin)
	updates := coverUpdates(t, s)

	s.preloadSearchCache()
	awaitCoverUpdate(t, updates, func() bool { return s.searchCacheLoadedDir == dir })

	// Remove the file from disk before opening global search so a synchronous
	// re-read would lose the preloaded data.
	if err := os.Remove(filepath.Join(dir, searchCacheFilename)); err != nil {
		t.Fatal(err)
	}
	s.ensureSearchCachesLoaded()
	matches := s.localSearchMatches("芙莉莲")
	if len(matches) != 1 || matches[0].anime.ID != "3141" {
		t.Fatalf("preloaded search cache lost on open: %+v", matches)
	}

	// Verify an in-flight preload defers partial writes and persists the complete
	// merged cache to disk once loading finishes so prior entries survive restart.
	dir2 := t.TempDir()
	disk.write(t.Context(), dir2, cache)

	s2 := uiFixture(t, "browse")
	s2.Ctx = t.Context()
	s2.Dir = dir2
	s2.Source = source.New(origin)
	s2.searchCacheLoadingDir = dir2
	s2.ensureSearchCachesLoaded()
	if s2.searchCacheLoadedDir == dir2 {
		t.Fatal("ensureSearchCachesLoaded synchronously read disk while preload was already in flight")
	}
	s2.searchCache.put(origin, "新查询", []source.Anime{{ID: "9001", Title: "新番剧"}}, time.Now())
	s2.persistSearchCache()
	if !s2.searchCacheDirty {
		t.Fatal("persistSearchCache did not defer write while preload was in flight")
	}
	// Disk file must still contain the previous entry until preload finishes.
	onDiskBefore, ok := readSearchCache(dir2)
	if !ok {
		t.Fatal("search-cache.json unreadable while preload in flight")
	}
	if _, ok := onDiskBefore.lookup(origin, "芙莉莲", time.Now()); !ok {
		t.Fatal("in-flight search clobbered existing disk cache before preload merged it")
	}

	s2.searchCacheLoadingDir = ""
	s2.applyLoadedSearchCache(dir2, cache, true)
	if len(s2.searchCache.Recent) != 2 || s2.searchCache.Recent[0] != "新查询" || s2.searchCache.Recent[1] != "芙莉莲" {
		t.Fatalf("merged recent queries = %v, want [新查询 芙莉莲]", s2.searchCache.Recent)
	}
	if _, ok := s2.searchCache.lookup(origin, "芙莉莲", time.Now()); !ok {
		t.Fatal("disk search cache entry lost after merge")
	}
	if _, ok := s2.searchCache.lookup(origin, "新查询", time.Now()); !ok {
		t.Fatal("in-memory search cache entry lost after merge")
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		reloaded, ok := readSearchCache(dir2)
		if ok && len(reloaded.Recent) == 2 && reloaded.Recent[0] == "新查询" && reloaded.Recent[1] == "芙莉莲" {
			if _, hitOld := reloaded.lookup(origin, "芙莉莲", time.Now()); hitOld {
				if _, hitNew := reloaded.lookup(origin, "新查询", time.Now()); hitNew {
					break
				}
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("merged search cache was not persisted to disk: %+v", reloaded)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestNotificationCoverReadRunsOffUIThread(t *testing.T) {
	dir := t.TempDir()
	s := newState(dir)
	s.Ctx = t.Context()
	s.notifyDebounce = 0
	cover := "https://mikanani.me/images/Bangumi/cover.png"
	s.KnownAnime["a1"] = Anime{ID: "a1", Title: "星海旅记", Cover: cover}

	posterBytes := []byte("\x89PNG\r\n\x1a\nfake-cover-payload")
	s.coverLoader.disk.write(s.CoverDir, coverCacheKey(coverURL(cover)), posterBytes)

	var sent downloadNotice
	s.SendNotification = func(n downloadNotice) {
		sent = n
	}
	s.enqueueDownloadNotification(Download{ID: "h1", AnimeID: "a1", Episode: "01"})

	if len(sent.CoverBytes) != 0 {
		t.Fatalf("flushNotifyBatch synchronously read %d cover bytes on the UI thread", len(sent.CoverBytes))
	}
	if sent.CoverURL != coverURL(cover) {
		t.Fatalf("notice CoverURL = %q, want %q", sent.CoverURL, coverURL(cover))
	}

	delivered := make(chan downloadNotice, 1)
	s.deliverNotificationAsync(sent, func(n downloadNotice) {
		delivered <- n
	})
	select {
	case got := <-delivered:
		if !bytes.Equal(got.CoverBytes, posterBytes) {
			t.Fatalf("async notification cover bytes = %q, want %q", got.CoverBytes, posterBytes)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("async notification delivery did not complete")
	}
}

func TestSafeNameSanitizesAndReusesReplacer(t *testing.T) {
	got := safeName(`a/b\c:d*e?f"g<h>i|j. `)
	want := `a／b＼c：d＊e？f＂g＜h＞i｜j`
	if got != want {
		t.Fatalf("safeName = %q, want %q", got, want)
	}
	allocs := testing.AllocsPerRun(50, func() {
		_ = safeName("普通番剧名称")
	})
	if allocs > 1 {
		t.Fatalf("safeName allocated %.1f times for clean input, want <= 1", allocs)
	}
}
