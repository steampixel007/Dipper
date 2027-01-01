package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/steampixel007/Dipper/internal/source"
)

func TestMultiSeasonCatalogCachePersistsAndFeedsLocalSearch(t *testing.T) {
	dir := t.TempDir()
	originA := "https://mikanani.me"
	originB := "https://mikanime.tv"

	// Legacy single-season catalog.json remains readable.
	legacy := catalogSnapshot{
		Key:  catalogKey{Origin: originA, Year: 2024, Season: "秋"},
		Rows: []source.Anime{{ID: "1001", Title: "旧季番剧", Cover: originA + "/images/old.jpg"}},
	}
	legacyBytes, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "catalog.json"), legacyBytes, 0644); err != nil {
		t.Fatal(err)
	}
	if got, ok := readCatalogSnapshot(dir, legacy.Key); !ok || len(got.Rows) != 1 || got.Rows[0].ID != "1001" {
		t.Fatalf("legacy catalog snapshot unreadable: ok=%v got=%+v", ok, got)
	}

	// Writing a new season preserves previous seasons instead of overwriting them.
	var disk catalogDisk
	autumn2025 := catalogSnapshot{
		Key:  catalogKey{Origin: originA, Year: 2025, Season: "秋"},
		Rows: []source.Anime{{ID: "2001", Title: "强风吹拂 往季缓存", Cover: originA + "/images/run.jpg"}},
	}
	spring2026 := catalogSnapshot{
		Key:  catalogKey{Origin: originA, Year: 2026, Season: "春"},
		Rows: []source.Anime{{ID: "2002", Title: "本季新番", Cover: originA + "/images/new.jpg"}},
	}
	otherOrigin := catalogSnapshot{
		Key:  catalogKey{Origin: originB, Year: 2025, Season: "秋"},
		Rows: []source.Anime{{ID: "3001", Title: "强风吹拂 另一线路", Cover: originB + "/images/other.jpg"}},
	}
	disk.write(t.Context(), dir, autumn2025)
	disk.write(t.Context(), dir, spring2026)
	disk.write(t.Context(), dir, otherOrigin)

	for _, want := range []catalogSnapshot{legacy, autumn2025, spring2026, otherOrigin} {
		got, ok := readCatalogSnapshot(dir, want.Key)
		if !ok || len(got.Rows) != 1 || got.Rows[0].ID != want.Rows[0].ID {
			t.Fatalf("season %+v lost from multi-season cache: ok=%v got=%+v", want.Key, ok, got)
		}
	}

	// Global search on 2026 Spring immediately matches 2025 Autumn from local cache without network.
	state := uiFixture(t, "browse")
	state.Dir = dir
	state.Year, state.Season = "2026", "春"
	state.Source = source.New(originA)
	matches := state.localSearchMatches("强风吹拂")
	if len(matches) != 1 || matches[0].anime.ID != "2001" || matches[0].season != "2025 秋季" {
		t.Fatalf("local search matches = %+v, want only originA 2025 Autumn anime 2001", matches)
	}
}

func TestStartupSetCatalogPreservesHistoricalSeasonsInLocalSearch(t *testing.T) {
	dir := t.TempDir()
	origin := "https://mikanani.me"

	var disk catalogDisk
	disk.write(t.Context(), dir, catalogSnapshot{
		Key:  catalogKey{Origin: origin, Year: 2025, Season: "秋"},
		Rows: []source.Anime{{ID: "2001", Title: "强风吹拂 往季缓存", Cover: origin + "/images/run.jpg"}},
	})

	// Simulate app restart: startup refreshCatalog calls setCatalog for the current
	// season before global search is ever opened.
	restarted := uiFixture(t, "browse")
	restarted.Dir = dir
	restarted.Year, restarted.Season = "2026", "春"
	restarted.Source = source.New(origin)
	restarted.setCatalog(catalogKey{Origin: origin, Year: 2026, Season: "春"}, []source.Anime{
		{ID: "2002", Title: "本季新番", Cover: origin + "/images/new.jpg"},
	})

	matches := restarted.localSearchMatches("强风吹拂")
	if len(matches) != 1 || matches[0].anime.ID != "2001" || matches[0].season != "2025 秋季" {
		t.Fatalf("historical season lost after startup setCatalog: got %+v, want anime 2001 (2025 秋季)", matches)
	}
	currentMatches := restarted.localSearchMatches("本季新番")
	if len(currentMatches) != 1 || currentMatches[0].anime.ID != "2002" {
		t.Fatalf("current season missing after merging historical seasons: got %+v", currentMatches)
	}
}

func TestSearchCachePersistsTTLAndIgnoresCorruptFile(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	origin := "https://mikanani.me"

	// Corrupt file fails cleanly as unknown/empty rather than panicking.
	if err := os.WriteFile(filepath.Join(dir, searchCacheFilename), []byte("{corrupt"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, ok := readSearchCache(dir); ok {
		t.Fatal("corrupt search cache should not report ok")
	}

	var cache searchCacheFile
	cache.put(origin, "齐木楠雄", []source.Anime{{ID: "764", Title: "齐木楠雄的灾难"}}, now)
	cache.put(origin, "过期查询", []source.Anime{{ID: "999", Title: "过期条目"}}, now.Add(-searchCacheTTL-time.Minute))
	cache.put("https://mikanime.tv", "齐木楠雄", []source.Anime{{ID: "888", Title: "其他线路条目"}}, now)

	var disk searchCacheDisk
	disk.write(t.Context(), dir, cache)

	reloaded, ok := readSearchCache(dir)
	if !ok {
		t.Fatal("failed to reload written search cache")
	}
	entry, hit := reloaded.lookup(origin, "  齐木楠雄 ", now)
	if !hit || len(entry.Rows) != 1 || entry.Rows[0].ID != "764" {
		t.Fatalf("fresh lookup = (%+v, %v), want id 764", entry, hit)
	}
	if _, expiredHit := reloaded.lookup(origin, "过期查询", now); expiredHit {
		t.Fatal("expired search cache entry should not hit")
	}
	if len(reloaded.Recent) != 2 || reloaded.Recent[0] != "齐木楠雄" {
		t.Fatalf("recent queries deduplication failed: %v", reloaded.Recent)
	}
}

func TestUIGlobalSearchModalEndToEndAndCaching(t *testing.T) {
	searchBody := sourceFixture(t, "search-shows.json")
	episodes := sourceFixture(t, "episodes-764.json")
	detailBody, err := os.ReadFile("../../internal/source/testdata/bangumi-764.json")
	if err != nil {
		t.Fatal(err)
	}

	var searchCalls atomic.Int32
	var detailCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/search":
			searchCalls.Add(1)
			if r.URL.Query().Get("q") != "齐木楠雄" {
				http.NotFound(w, r)
				return
			}
			_, _ = w.Write(searchBody)
		case "/api/v1/bangumi/764":
			detailCalls.Add(1)
			w.Write(detailBody)
		case "/api/v1/bangumi/764/episodes":
			w.Write(episodes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	state := uiFixture(t, "following")
	state.Dir = t.TempDir()
	state.Source = source.New(server.URL)
	updates := coverUpdates(t, state)
	tt := newTestUIWith(t, state.view, 1320, 860, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})

	tt.Key(state.primaryShortcutMod(), ui.KeyK)
	if !state.GlobalSearchOpen || state.Page != "following" {
		t.Fatalf("按下全站搜索快捷键后，搜索弹窗应打开并留在追番页（打开=%v，页面=%q）", state.GlobalSearchOpen, state.Page)
	}

	// Typing and pressing Enter fetches Mikan /api/v1/search once.
	tt.Type("齐木楠雄")
	uiRequireText(t, tt, "搜索全站「齐木楠雄」")
	if tt.HasText("本地缓存") || tt.HasText("已缓存") {
		t.Fatal("global search should omit cache jargon from user-facing copy")
	}
	tt.Key(0, ui.KeyEnter)
	awaitCoverUpdate(t, updates, func() bool { return !state.GlobalSearchLoading && len(state.GlobalSearchResults) == 4 })
	tt.Frame()
	if got := searchCalls.Load(); got != 1 {
		t.Fatalf("searchCalls = %d, want 1", got)
	}
	uiRequireText(t, tt, "全站结果 · 4 部番剧", "齐木楠雄的灾难", "齐木楠雄的灾难 第二季", "齐木楠雄的灾难 再始动篇", "齐木楠雄的灾难 完结篇")

	// Closing with Escape and reopening shows recent searches; clicking recent query hits cache with 0 new requests.
	tt.Key(0, ui.KeyEscape)
	if state.GlobalSearchOpen {
		t.Fatal("Escape did not close global search modal")
	}
	uiClick(t, tt, "全站搜索")
	if !state.GlobalSearchOpen {
		t.Fatal("sidebar trigger did not reopen global search modal")
	}
	// Clear input to reveal recent searches.
	uiClick(t, tt, "清空搜索")
	tt.Frame()
	uiRequireText(t, tt, "最近搜索", "齐木楠雄")
	uiClick(t, tt, "搜索 齐木楠雄")
	tt.Frame()
	if got := searchCalls.Load(); got != 1 {
		t.Fatalf("cached repeat search sent extra HTTP request: calls=%d", got)
	}
	if !state.GlobalSearchFromCache {
		t.Fatal("repeat search did not report cache hit")
	}
	uiRequireText(t, tt, "全站结果 · 4 部番剧", "齐木楠雄的灾难")
	if tt.HasText("已缓存") {
		t.Fatal("cached global search header should not expose 已缓存")
	}

	// Explicit refresh bypasses cache and requests Mikan again.
	uiClick(t, tt, "刷新")
	awaitCoverUpdate(t, updates, func() bool { return !state.GlobalSearchLoading && searchCalls.Load() == 2 })
	tt.Frame()

	// Clicking a search result shows its full detail in the right pane while keeping the search list open.
	uiClick(t, tt, "预览 齐木楠雄的灾难")
	awaitCoverUpdate(t, updates, func() bool { return state.globalSearchPreview != nil && state.globalSearchPreview.loaded })
	tt.Frame()
	if !state.GlobalSearchOpen {
		t.Fatal("previewing a result closed global search prematurely")
	}
	if state.browseDetail != nil {
		t.Fatal("previewing a global search result unexpectedly opened browseDetail")
	}
	if state.Page != "following" {
		t.Fatalf("previewing a result from Following switched page to %q", state.Page)
	}
	if detailCalls.Load() != 1 || state.globalSearchPreview == nil || state.globalSearchPreview.anime.ID != "764" {
		t.Fatalf("right-pane preview did not load selected anime: calls=%d preview=%+v", detailCalls.Load(), state.globalSearchPreview)
	}
	// Both left list items and right-pane detail info stay visible together.
	uiRequireText(t, tt, "齐木楠雄的灾难 第二季", "选择观看版本", "HKACG字幕组")

	// Deciding and clicking 选择观看版本 closes search, reuses cached Detail (0 extra Detail fetches),
	// jumps to version setup, and Back returns to Following.
	uiClick(t, tt, "选择观看版本")
	tt.Frame()
	if state.GlobalSearchOpen {
		t.Fatal("confirming version setup left global search open")
	}
	if state.Page != "detail" || state.AnimeID != "764" || state.DetailReturn != "following" {
		t.Fatalf("unexpected navigation after choosing version setup: page=%q anime=%q return=%q", state.Page, state.AnimeID, state.DetailReturn)
	}
	if detailCalls.Load() != 1 {
		t.Fatalf("entering version setup re-fetched cached detail: calls=%d, want 1", detailCalls.Load())
	}
	uiClick(t, tt, "返回我的追番")
	tt.Frame()
	if state.Page != "following" {
		t.Fatalf("Back from version setup landed on %q, want following", state.Page)
	}
}

func TestUIGlobalSearchEmptyErrorAndStaleCancellation(t *testing.T) {
	emptyBody, err := os.ReadFile("../../internal/source/testdata/search-empty.json")
	if err != nil {
		t.Fatal(err)
	}
	searchBody := sourceFixture(t, "search-shows.json")

	var failOnce atomic.Bool
	failOnce.Store(true)
	slowStarted := make(chan struct{}, 1)
	releaseSlow := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("q")
		switch q {
		case "无结果词":
			_, _ = w.Write(emptyBody)
		case "重试测试":
			if failOnce.Swap(false) {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			_, _ = w.Write(searchBody)
		case "慢请求":
			select {
			case slowStarted <- struct{}{}:
			default:
			}
			select {
			case <-releaseSlow:
				_, _ = w.Write(searchBody)
			case <-r.Context().Done():
			}
		case "快请求":
			_, _ = w.Write(emptyBody)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	defer close(releaseSlow)

	state := uiFixture(t, "browse")
	state.Dir = t.TempDir()
	state.Source = source.New(server.URL)
	updates := coverUpdates(t, state)
	tt := newTestUIWith(t, state.view, 1320, 860, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})

	// 1. Real empty search response shows clean empty state.
	state.openGlobalSearch("无结果词", ui.Rect{}, "", false, true)
	awaitCoverUpdate(t, updates, func() bool { return !state.GlobalSearchLoading })
	tt.Frame()
	uiRequireText(t, tt, "没有找到相关番剧")

	// 2. HTTP 503 shows error + retry, and retrying recovers.
	state.GlobalSearchQuery = "重试测试"
	state.runGlobalSearch(false)
	awaitCoverUpdate(t, updates, func() bool { return !state.GlobalSearchLoading })
	tt.Frame()
	uiRequireText(t, tt, "全站搜索失败", "重试搜索")
	uiClick(t, tt, "重试搜索")
	awaitCoverUpdate(t, updates, func() bool { return !state.GlobalSearchLoading && len(state.GlobalSearchResults) == 4 })
	tt.Frame()
	uiRequireText(t, tt, "齐木楠雄的灾难")

	// 3. Starting a newer search cancels/drops a slower stale response.
	state.GlobalSearchQuery = "慢请求"
	state.runGlobalSearch(false)
	<-slowStarted
	state.GlobalSearchQuery = "快请求"
	state.runGlobalSearch(false)
	awaitCoverUpdate(t, updates, func() bool {
		return !state.GlobalSearchLoading && state.globalSearchActiveQuery == normalize("快请求")
	})
	tt.Frame()
	if len(state.GlobalSearchResults) != 0 {
		t.Fatalf("stale slow response overwrote newer empty search: %+v", state.GlobalSearchResults)
	}
}

func TestUIBrowseEmptyStateBridgesToGlobalSearch(t *testing.T) {
	searchBody := sourceFixture(t, "search-shows.json")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/search" && r.URL.Query().Get("q") == "齐木楠雄" {
			_, _ = w.Write(searchBody)
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()

	state := uiFixture(t, "browse")
	state.Dir = t.TempDir()
	state.Source = source.New(server.URL)
	updates := coverUpdates(t, state)
	tt := newTestUIWith(t, state.view, 1320, 860, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})

	uiClick(t, tt, "搜索番剧")
	tt.Type("齐木楠雄")
	tt.Frame()
	uiRequireText(t, tt, "本季没有找到这部番剧", "去蜜柑全站搜索", "清除筛选")

	uiClick(t, tt, "去蜜柑全站搜索")
	awaitCoverUpdate(t, updates, func() bool { return !state.GlobalSearchLoading && len(state.GlobalSearchResults) == 4 })
	tt.Frame()
	if !state.GlobalSearchOpen || state.GlobalSearchQuery != "齐木楠雄" {
		t.Fatalf("browse bridge did not launch global search: open=%v query=%q", state.GlobalSearchOpen, state.GlobalSearchQuery)
	}
	uiRequireText(t, tt, "齐木楠雄的灾难")
}

func TestUIGlobalSearchKeyboardAndResponsiveLayout(t *testing.T) {
	for _, appearance := range []string{appearanceLight, appearanceDark} {
		for _, scale := range []float32{1, 2} {
			state := uiFixture(t, "browse")
			state.Appearance = appearance
			state.Dir = t.TempDir()
			tt := newTestUIWith(t, state.view, 1040, 720, ui.TesterOptions{
				Dark:        appearance == appearanceDark,
				Preferences: ui.Preferences{TextScale: scale, ReduceMotion: true},
			})

			requireLayoutBound(t, tt, "全站搜索", sidebarWidth, 720)
			tt.Key(state.primaryShortcutMod(), ui.KeyK)
			tt.Advance(200 * time.Millisecond)
			tt.Type("星海")
			tt.Frame()

			requireLayoutBound(t, tt, "全站搜索输入框", 1040, 720)
			requireLayoutBound(t, tt, "关闭全站搜索", 1040, 720)
			requireLayoutBound(t, tt, "预览 星海旅记", 1040, 720)
			requireLayoutBound(t, tt, "搜索全站「星海」", 1040, 720)
			if output := os.Getenv("DIPPER_VISUAL_EVIDENCE"); output != "" {
				if err := os.MkdirAll(output, 0755); err != nil {
					t.Fatal(err)
				}
				name := "global-search-" + appearance + "-1x.png"
				if scale > 1 {
					name = "global-search-" + appearance + "-2x.png"
				}
				if err := writeUIScreen(filepath.Join(output, name), tt); err != nil {
					t.Fatal(err)
				}
			}

			// First Down + Enter previews the selected local result inside the modal.
			tt.Key(0, ui.KeyDown)
			tt.Key(0, ui.KeyEnter)
			tt.Frame()
			if !state.GlobalSearchOpen || state.globalSearchPreview == nil || state.globalSearchPreview.anime.ID != state.Catalog[0].ID {
				t.Fatalf("%s scale=%g: first Enter did not preview local result inside modal: open=%v preview=%+v", appearance, scale, state.GlobalSearchOpen, state.globalSearchPreview)
			}
			if scale > 1 {
				// At 200% text scale, preview drills in single-pane with back-to-results and Escape steps back first.
				requireLayoutBound(t, tt, "返回搜索结果", 1040, 720)
				tt.Key(0, ui.KeyEscape)
				tt.Frame()
				if !state.GlobalSearchOpen || state.globalSearchPreview != nil {
					t.Fatalf("%s scale=%g: Escape in narrow drill-in did not step back to search list", appearance, scale)
				}
			} else {
				// At 1x scale (1040x720 >= 920), preview shows split right pane; second Enter jumps to primary action.
				requireLayoutBound(t, tt, "进入剧集库", 1040, 720)
				tt.Key(0, ui.KeyEnter)
				tt.Frame()
				if state.GlobalSearchOpen || state.Page != "episodes" {
					t.Fatalf("%s scale=%g: second Enter did not jump to episode library: open=%v page=%q", appearance, scale, state.GlobalSearchOpen, state.Page)
				}
			}
		}
	}
}

func TestUIGlobalSearchResultCoversUseViewportDemand(t *testing.T) {
	state := uiFixture(t, "browse")
	state.Dir = t.TempDir()
	state.Catalog = nil
	state.Subscriptions = nil
	state.KnownAnime = map[string]Anime{}
	for i := 1; i <= 30; i++ {
		id := "cov-" + string(rune('a'+(i-1)/26)) + string(rune('a'+(i-1)%26))
		a := Anime{
			ID:    id,
			Title: "封面测试番剧 " + id,
			Cover: "https://example.invalid/images/" + id + ".jpg",
		}
		state.Catalog = append(state.Catalog, a)
		state.KnownAnime[a.ID] = a
	}

	tt := newTestUIWith(t, state.view, 1320, 860, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt.Key(state.primaryShortcutMod(), ui.KeyK)
	tt.Advance(200 * time.Millisecond)
	tt.Type("封面测试番剧")
	tt.Frame()
	tt.Frame()

	if len(state.coverLoader.featured) != 0 {
		t.Fatalf("search result rows queued %d featured covers, want 0 (viewport demand only)", len(state.coverLoader.featured))
	}
	if len(state.coverLoader.visible) == 0 || len(state.coverLoader.visible) >= 30 {
		t.Fatalf("visible cover count = %d, want subset of 30 rows in viewport", len(state.coverLoader.visible))
	}

	// Opening a preview promotes only the previewed artwork to featured priority.
	uiClick(t, tt, "预览 "+state.Catalog[0].Title)
	tt.Frame()
	wantFeatured := coverURL(state.Catalog[0].Cover)
	found := false
	for _, u := range state.coverLoader.featured {
		if u == wantFeatured {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("preview cover %q was not promoted to featured: %v", wantFeatured, state.coverLoader.featured)
	}
}

func TestUIGlobalSearchKeyboardNavigationScrollsSelectedRowIntoView(t *testing.T) {
	state := uiFixture(t, "browse")
	state.Dir = t.TempDir()
	state.Catalog = nil
	state.Subscriptions = nil
	state.KnownAnime = map[string]Anime{}
	for i := 1; i <= 30; i++ {
		id := "nav-" + string(rune('a'+(i-1)/26)) + string(rune('a'+(i-1)%26))
		a := Anime{
			ID:    id,
			Title: "滚动测试番剧 " + id,
		}
		state.Catalog = append(state.Catalog, a)
		state.KnownAnime[a.ID] = a
	}

	tt := newTestUIWith(t, state.view, 1320, 860, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt.Key(state.primaryShortcutMod(), ui.KeyK)
	tt.Advance(200 * time.Millisecond)
	tt.Type("滚动测试番剧")
	tt.Frame()

	// Up from initial state wraps selection to the last row far below the scroll viewport.
	tt.Key(0, ui.KeyUp)
	tt.Frame()
	tt.Frame()

	if state.GlobalSearchScroll.Y <= 0 {
		t.Fatalf("keyboard Up to last result did not scroll list: scroll.Y=%v", state.GlobalSearchScroll.Y)
	}
	lastTitle := state.Catalog[len(state.Catalog)-1].Title
	bounds, ok := tt.Find("预览 " + lastTitle)
	if !ok || bounds.Y < 0 || bounds.Y+bounds.H > 860 {
		t.Fatalf("selected last row %q not scrolled into visible dialog area: ok=%v bounds=%+v", lastTitle, ok, bounds)
	}
}

func TestUIVirtualGlobalSearchKeyboardNavigationScrollsSelectedRowIntoView(t *testing.T) {
	state := uiFixture(t, "browse")
	state.Dir = t.TempDir()
	state.Catalog = nil
	state.Subscriptions = nil
	state.KnownAnime = map[string]Anime{}
	for i := 1; i <= 240; i++ {
		id := "nav-" + string(rune('a'+(i-1)/26)) + string(rune('a'+(i-1)%26))
		a := Anime{
			ID:    id,
			Title: "滚动测试番剧 " + id,
		}
		state.Catalog = append(state.Catalog, a)
		state.KnownAnime[a.ID] = a
	}

	tt := newTestUIWith(t, state.view, 1320, 860, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt.Key(state.primaryShortcutMod(), ui.KeyK)
	tt.Advance(200 * time.Millisecond)
	tt.Type("滚动测试番剧")
	tt.Advance(500 * time.Millisecond)

	lastTitle := state.Catalog[len(state.Catalog)-1].Title
	if _, found := tt.Find("预览 " + lastTitle); found {
		t.Fatal("offscreen search result was built")
	}

	// Up from initial state wraps selection to the last row far below the scroll viewport.
	tt.Key(0, ui.KeyUp)
	tt.Frame()
	tt.Frame()

	if state.GlobalSearchScroll.Y <= 0 {
		t.Fatalf("keyboard Up to last result did not scroll list: scroll.Y=%v", state.GlobalSearchScroll.Y)
	}
	bounds, ok := tt.Find("预览 " + lastTitle)
	if !ok || bounds.Y < 0 || bounds.Y+bounds.H > 860 {
		t.Fatalf("selected last row %q not scrolled into visible dialog area: ok=%v bounds=%+v", lastTitle, ok, bounds)
	}
}

func TestUIGlobalSearchCancelWhileLoadingDoesNotShowFakeEmptyOnReopen(t *testing.T) {
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case started <- struct{}{}:
		default:
		}
		select {
		case <-release:
			w.WriteHeader(http.StatusOK)
		case <-r.Context().Done():
		}
	}))
	defer server.Close()
	defer close(release)

	state := uiFixture(t, "browse")
	state.Dir = t.TempDir()
	state.Source = source.New(server.URL)
	updates := coverUpdates(t, state)
	tt := newTestUIWith(t, state.view, 1320, 860, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})

	state.openGlobalSearch("未完成搜索", ui.Rect{}, "", false, true)
	<-started
	if !state.GlobalSearchLoading {
		t.Fatal("precondition: global search should be loading")
	}

	// Dismiss while still loading, drain the canceled callback on the UI thread,
	// then reopen with Ctrl+K (empty query arg).
	state.closeGlobalSearch(true)
	select {
	case fn := <-updates:
		fn()
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for canceled search callback")
	}
	tt.Frame()
	tt.Key(state.primaryShortcutMod(), ui.KeyK)
	tt.Advance(200 * time.Millisecond)
	tt.Frame()

	if tt.HasText("没有找到相关番剧") {
		t.Fatal("reopening after canceling an in-flight search falsely reported zero results")
	}
	uiRequireText(t, tt, "搜索全站「未完成搜索」")
}

func TestGlobalSearchMaterializePreservesKnownWeekday(t *testing.T) {
	state := uiFixture(t, "browse")
	state.KnownAnime["764"] = Anime{ID: "764", Title: "齐木楠雄的灾难", Day: 2, Cover: "https://example.invalid/old.jpg", Summary: "已知简介"}
	delete(state.KnownAnime, "999")

	results := state.materializeSearchAnime([]source.Anime{
		{ID: "764", Title: "齐木楠雄的灾难", Day: ""},
		{ID: "999", Title: "未知星期番剧", Cover: "https://example.invalid/999.jpg", Day: ""},
	})
	if len(results) != 2 {
		t.Fatalf("results len = %d, want 2", len(results))
	}
	if results[0].Cover != "https://example.invalid/old.jpg" || state.KnownAnime["764"].Cover != results[0].Cover {
		t.Fatal("search erased the known cover")
	}
	if state.KnownAnime["764"].Day != 2 || results[0].Day != 2 {
		t.Fatalf("known weekday was overwritten: known=%d result=%d, want 2", state.KnownAnime["764"].Day, results[0].Day)
	}
	if state.KnownAnime["999"].Day != -1 || results[1].Day != -1 {
		t.Fatalf("unknown weekday became %d / %d, want -1", state.KnownAnime["999"].Day, results[1].Day)
	}
}

func TestUIGlobalSearchLoadsMissingPosterBeforePreview(t *testing.T) {
	const query = "齐木楠雄"
	const path = "/images/Bangumi/201607/d8bd9ed3.jpg"
	detail := sourceFixture(t, "bangumi-764.json")
	poster := sourceFixture(t, "poster-original.webp")
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/bangumi/764":
			calls.Add(1)
			w.Write(detail)
		case path:
			w.Write(poster)
		default:
			t.Errorf("unexpected request %s", r.URL)
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	state := uiFixture(t, "following")
	state.Source = source.New(server.URL)
	updates := coverUpdates(t, state)
	state.searchCacheLoadedDir = state.Dir
	state.searchCache.put(server.URL, query, []source.Anime{{ID: "764", Title: "齐木楠雄的灾难"}}, time.Now())
	tt := newTestUIWith(t, state.view, 1320, 860, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	state.openGlobalSearch(query, ui.Rect{}, "", false, true)
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	key := server.URL + path
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for cachedCover(key) == nil {
		select {
		case update := <-updates:
			update()
			tt.Frame()
		case <-deadline.C:
			t.Fatalf("visible search poster missing before preview, metadata requests=%d", calls.Load())
		}
	}
	items, _ := state.globalSearchVisibleItems()
	entry, ok := state.searchCache.lookup(server.URL, query, time.Now())
	if state.globalSearchPreview != nil || len(items) != 1 || items[0].anime.Cover != key || !ok || entry.Rows[0].Cover != key || calls.Load() != 1 {
		t.Fatalf("poster missing or fetched repeatedly: items=%+v cache=%+v requests=%d", items, entry, calls.Load())
	}
}
