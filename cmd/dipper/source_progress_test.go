package main

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/steampixel007/Dipper/internal/core"
	"github.com/steampixel007/Dipper/internal/source"
)

func nextSourceUpdate(t *testing.T, updates <-chan func()) {
	t.Helper()
	select {
	case apply := <-updates:
		apply()
	case <-time.After(8 * time.Second):
		t.Fatal("source update did not arrive")
	}
}

func TestGlobalSearchShowsFirstPageWithoutCachingFailedContinuation(t *testing.T) {
	first := sourceFixture(t, "search-1.json")
	second := sourceFixture(t, "search-2.json")
	release := make(chan struct{})
	started := make(chan struct{}, 1)
	var metadataCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/search" {
			metadataCalls.Add(1)
			http.NotFound(w, r)
			return
		}
		switch r.URL.Query().Get("page") {
		case "1":
			_, _ = w.Write(first)
		case "2":
			select {
			case started <- struct{}{}:
			default:
			}
			select {
			case <-release:
				_, _ = w.Write(second[:len(second)/2])
			case <-r.Context().Done():
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer func() {
		select {
		case <-release:
		default:
			close(release)
		}
		server.Close()
	}()

	state := uiFixture(t, "browse")
	state.Dir = t.TempDir()
	state.Source = source.New(server.URL)
	state.GlobalSearchOpen = true
	state.GlobalSearchQuery = "齐木楠雄"
	updates := make(chan func(), 8)
	state.Update = func(apply func()) { updates <- apply }
	tt := newTestUIWith(t, state.view, 1320, 860, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})

	state.runGlobalSearch(true)
	nextSourceUpdate(t, updates)
	tt.Frame()
	if !state.GlobalSearchLoading || len(state.GlobalSearchResults) == 0 {
		t.Fatalf("first valid page not visible while later page loads: loading=%v rows=%d", state.GlobalSearchLoading, len(state.GlobalSearchResults))
	}
	uiRequireText(t, tt, "正在继续搜索…", state.GlobalSearchResults[0].Title)
	if metadataCalls.Load() != 0 {
		t.Fatalf("background poster metadata lookup stole document queue while search pagination remained in flight: calls=%d", metadataCalls.Load())
	}
	firstPageID := state.GlobalSearchResults[0].ID
	if _, polluted := state.KnownAnime[firstPageID]; polluted {
		t.Fatalf("provisional search page mutated KnownAnime[%q] before completion", firstPageID)
	}

	<-started
	close(release)
	nextSourceUpdate(t, updates)
	tt.Frame()
	if state.GlobalSearchLoading || len(state.GlobalSearchResults) != 0 || state.GlobalSearchError == "" {
		t.Fatalf("failed continuation left provisional search active: loading=%v rows=%d error=%q", state.GlobalSearchLoading, len(state.GlobalSearchResults), state.GlobalSearchError)
	}
	if _, ok := state.searchCache.lookup(server.URL, "齐木楠雄", time.Now()); ok {
		t.Fatal("partial search entered complete-result cache")
	}
	if matches := state.localSearchMatches("齐木楠雄"); len(matches) != 0 {
		t.Fatalf("failed multi-page search polluted local search index: %+v", matches)
	}
}

func TestGlobalSearchDropsQueuedPageAfterNewQuery(t *testing.T) {
	first := sourceFixture(t, "search-1.json")
	empty := sourceFixture(t, "search-empty.json")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("q") == "new" {
			_, _ = w.Write(empty)
			return
		}
		if r.URL.Query().Get("q") != "old" {
			http.NotFound(w, r)
			return
		}
		if r.URL.Query().Get("page") == "1" {
			_, _ = w.Write(first)
			return
		}
		<-r.Context().Done()
	}))
	defer server.Close()
	state := uiFixture(t, "browse")
	state.Dir = ""
	state.Source = source.New(server.URL)
	state.GlobalSearchOpen = true
	updates := make(chan func(), 8)
	state.Update = func(apply func()) { updates <- apply }
	state.GlobalSearchQuery = "old"
	state.runGlobalSearch(true)
	var stale func()
	select {
	case stale = <-updates:
	case <-time.After(8 * time.Second):
		t.Fatal("old first page did not arrive")
	}
	state.GlobalSearchQuery = "new"
	state.runGlobalSearch(true)
	stale()
	if len(state.GlobalSearchResults) != 0 {
		t.Fatal("queued old page overwrote new query")
	}
	deadline := time.After(8 * time.Second)
	for state.GlobalSearchLoading {
		select {
		case apply := <-updates:
			apply()
		case <-deadline:
			t.Fatal("new search did not complete")
		}
	}
	if len(state.GlobalSearchResults) != 0 || state.GlobalSearchError != "" {
		t.Fatalf("old page polluted completed new query: rows=%d error=%q", len(state.GlobalSearchResults), state.GlobalSearchError)
	}
	if matches := state.localSearchMatches("齐木楠雄"); len(matches) != 0 {
		t.Fatalf("canceled old search polluted local search index: %+v", matches)
	}
}

func TestSearchPosterMetadataFeedsPreviewAndRecoversFromStaleGroups(t *testing.T) {
	metadata := sourceFixture(t, "bangumi-764.json")
	episodes := sourceFixture(t, "episodes-764.json")
	var metadataCalls, episodeCalls atomic.Int32
	var omitFirstGroup atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/bangumi/764":
			metadataCalls.Add(1)
			if omitFirstGroup.Load() {
				// Simulate an older Metadata snapshot missing a group that appears in episodes-764.json.
				stale := bytes.Replace(metadata, []byte(`"id":1254,`), []byte(`"id":999534,`), 1)
				_, _ = w.Write(stale)
				return
			}
			_, _ = w.Write(metadata)
		case "/api/v1/bangumi/764/episodes":
			episodeCalls.Add(1)
			_, _ = w.Write(episodes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	state := uiFixture(t, "browse")
	state.Source = source.New(server.URL)
	state.GlobalSearchOpen = true
	state.KnownAnime["764"] = Anime{ID: "764", Title: "齐木楠雄的灾难"}
	updates := make(chan func(), 8)
	state.Update = func(apply func()) { updates <- apply }

	// 1. Poster lookup fetches /api/v1/bangumi/764 once; opening preview fetches only /episodes.
	state.searchPosters.next = "764"
	state.syncSearchPoster()
	nextSourceUpdate(t, updates)
	if _, ok := state.cachedMetadata("764"); !ok {
		t.Fatal("validated poster metadata was not retained")
	}
	state.previewGlobalSearchAnime(state.KnownAnime["764"])
	nextSourceUpdate(t, updates)
	if metadataCalls.Load() != 1 || episodeCalls.Load() != 1 || state.globalSearchPreview == nil || !state.globalSearchPreview.loaded {
		t.Fatalf("preview fetched metadata again or missed episode preview: metadata=%d episodes=%d loaded=%v",
			metadataCalls.Load(), episodeCalls.Load(), state.globalSearchPreview != nil && state.globalSearchPreview.loaded)
	}

	// 2. If cached metadata predates a newly added group in /episodes, fetchDetail self-heals via full Detail.
	state.clearDetailCache()
	state.clearGlobalSearchPreview()
	state.KnownAnime["764"] = Anime{ID: "764", Title: "齐木楠雄的灾难"}
	omitFirstGroup.Store(true)
	state.searchPosters.failed = nil
	state.searchPosters.next = "764"
	state.syncSearchPoster()
	nextSourceUpdate(t, updates)
	omitFirstGroup.Store(false)
	state.previewGlobalSearchAnime(state.KnownAnime["764"])
	nextSourceUpdate(t, updates)
	if !state.globalSearchPreview.loaded || state.globalSearchPreview.failed || metadataCalls.Load() != 3 || episodeCalls.Load() != 3 {
		t.Fatalf("stale metadata did not self-heal through full Detail: loaded=%v failed=%v metadata=%d episodes=%d",
			state.globalSearchPreview.loaded, state.globalSearchPreview.failed, metadataCalls.Load(), episodeCalls.Load())
	}

	// 3. Switching origin invalidates old-origin cached metadata.
	if err := state.Source.Retarget("https://mikanime.tv"); err != nil {
		t.Fatal(err)
	}
	if _, ok := state.cachedMetadata("764"); ok {
		t.Fatal("metadata from old origin was reused after switch")
	}
}

func TestValidatedGroupHistoryReusedAcrossReentryGroupsBoundsAndInvalidation(t *testing.T) {
	detailBody := sourceFixture(t, "bangumi-4063.json")
	pages := [][]byte{
		sourceFixture(t, "history-page1.json"),
		sourceFixture(t, "history-page2.json"),
		sourceFixture(t, "history-page3.json"),
	}
	var detailCalls, previewCalls, historyCalls atomic.Int32
	var failHistoryPage2 atomic.Bool
	holdHistoryPage2 := make(chan struct{})
	close(holdHistoryPage2)

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/bangumi/4063":
			detailCalls.Add(1)
			_, _ = w.Write(detailBody)
		case "/api/v1/bangumi/4063/episodes":
			groupID := r.URL.Query().Get("subtitleGroupId")
			if groupID == "" {
				previewCalls.Add(1)
				_, _ = w.Write(pages[0])
				return
			}
			page, _ := strconv.Atoi(r.URL.Query().Get("page"))
			if groupID != "370" || page < 1 || page > len(pages) {
				http.NotFound(w, r)
				return
			}
			historyCalls.Add(1)
			if page == 2 {
				select {
				case <-holdHistoryPage2:
				case <-r.Context().Done():
					return
				}
				if failHistoryPage2.Load() {
					_, _ = w.Write(pages[1][:len(pages[1])/2])
					return
				}
			}
			_, _ = w.Write(pages[page-1])
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	state := uiFixture(t, "browse")
	state.Subscriptions = nil
	state.Source = source.New(server.URL)
	updates := make(chan func(), 16)
	state.Update = func(apply func()) { updates <- apply }

	// 1. Failed multi-page history does not enter cache and keeps submission gated.
	failHistoryPage2.Store(true)
	state.openAnimeGroup("4063", "370", "browse")
	nextSourceUpdate(t, updates) // Detail completes, kicks off truncated group 370 history.
	if !state.HistoryLoading || !state.HistoryPreviewOnly || state.canSaveDetailRule() {
		t.Fatalf("submission must stay gated while truncated history loads: loading=%v previewOnly=%v canSave=%v",
			state.HistoryLoading, state.HistoryPreviewOnly, state.canSaveDetailRule())
	}
	nextSourceUpdate(t, updates) // History fails on page 2.
	if state.HistoryError == "" || state.canSaveDetailRule() {
		t.Fatalf("failed history unlocked submission or omitted error: err=%q canSave=%v", state.HistoryError, state.canSaveDetailRule())
	}
	if _, ok := state.cachedHistory("4063", "370"); ok {
		t.Fatal("partial failed history entered historyCache")
	}

	// 2. Retry loads full 3-page history, caches it, and unlocks submission.
	failHistoryPage2.Store(false)
	beforeRetry := historyCalls.Load()
	state.refreshHistory()
	nextSourceUpdate(t, updates)
	if len(state.History) != 7 || historyCalls.Load()-beforeRetry != 3 || !state.canSaveDetailRule() {
		t.Fatalf("complete history after retry: len=%d deltaCalls=%d canSave=%v",
			len(state.History), historyCalls.Load()-beforeRetry, state.canSaveDetailRule())
	}
	callsAfterLoad := historyCalls.Load()

	// 3. Switching to another group (583, 0 preview rows -> empty or loading) and back to 370 cancels in-flight work and reuses cached history with 0 HTTP calls.
	idx583, idx370 := -1, -1
	for i, gid := range state.GroupIDs {
		if gid == "583" {
			idx583 = i
		}
		if gid == "370" {
			idx370 = i
		}
	}
	if idx583 < 0 || idx370 < 0 {
		t.Fatalf("missing expected groups in 4063: %v", state.GroupIDs)
	}
	state.chooseGroup(idx583)
	state.chooseGroup(idx370)
	if state.HistoryLoading || state.HistoryPreviewOnly || len(state.History) != 7 || !state.canSaveDetailRule() {
		t.Fatalf("switching back to cached group did not restore complete history: loading=%v previewOnly=%v rows=%d canSave=%v",
			state.HistoryLoading, state.HistoryPreviewOnly, len(state.History), state.canSaveDetailRule())
	}

	// Drain any canceled callback from group 583 and confirm 370 had 0 extra requests.
	select {
	case fn := <-updates:
		fn()
	default:
	}
	callsBeforeReentry := historyCalls.Load()

	// 4. Leaving to browse and re-opening anime 4063 group 370 reuses both detailCache and historyCache with 0 HTTP calls and hydrated GroupCounts.
	state.enterPage("browse")
	detailBeforeReentry := detailCalls.Load()
	previewBeforeReentry := previewCalls.Load()
	state.openAnimeGroup("4063", "370", "browse")
	if state.DetailLoading || state.HistoryLoading || len(state.History) != 7 || state.GroupCounts[idx370] != 7 || !state.canSaveDetailRule() {
		t.Fatalf("re-entering anime did not hydrate complete history from cache: detailLoading=%v historyLoading=%v rows=%d count=%d canSave=%v",
			state.DetailLoading, state.HistoryLoading, len(state.History), state.GroupCounts[idx370], state.canSaveDetailRule())
	}
	if detailCalls.Load() != detailBeforeReentry || previewCalls.Load() != previewBeforeReentry || historyCalls.Load() != callsBeforeReentry || callsBeforeReentry > callsAfterLoad+1 {
		t.Fatalf("re-entering anime issued redundant HTTP calls: detail=%d->%d preview=%d->%d history=%d->%d",
			detailBeforeReentry, detailCalls.Load(), previewBeforeReentry, previewCalls.Load(), callsBeforeReentry, historyCalls.Load())
	}

	// 5. Explicit refreshHistory invalidates and refetches all 3 pages.
	beforeExplicit := historyCalls.Load()
	state.refreshHistory()
	nextSourceUpdate(t, updates)
	if historyCalls.Load()-beforeExplicit != 3 || len(state.History) != 7 {
		t.Fatalf("explicit refreshHistory reused stale cache: deltaCalls=%d rows=%d", historyCalls.Load()-beforeExplicit, len(state.History))
	}

	// 6. Pending RSS release absent from cached history invalidates cache when opening followed resources.
	state.Subscriptions = []Subscription{{
		ID:        "sub-4063",
		AnimeID:   "4063",
		GroupID:   "370",
		GroupName: "LoliHouse",
		Rule:      Rule{Version: &core.ReleaseVersion{Height: 1080}},
		NewTitles: map[string]bool{normalize("[LoliHouse] 魔法少女育成计划 restart - 08 [WebRip 1080p]"): true},
	}}
	beforePendingOpen := historyCalls.Load()
	state.openPosterResources("sub-4063", false)
	for !state.detailReady() {
		nextSourceUpdate(t, updates)
	}
	if historyCalls.Load()-beforePendingOpen != 3 {
		t.Fatalf("opening pending RSS resources served stale cached history without refetching: deltaCalls=%d", historyCalls.Load()-beforePendingOpen)
	}
	state.Subscriptions = nil

	// 7. TTL expiration invalidates cached history and refetches.
	key := historyCacheKey(server.URL, "4063", "370")
	expired := state.historyCache[key]
	expired.at = time.Now().Add(-historyCacheTTL - time.Minute)
	state.historyCache[key] = expired
	beforeExpired := historyCalls.Load()
	state.Group = idx370
	state.loadGroupHistory(idx370)
	if !state.HistoryLoading {
		t.Fatal("expired history was reused as complete")
	}
	nextSourceUpdate(t, updates)
	if historyCalls.Load()-beforeExpired != 3 {
		t.Fatalf("expired history was not refetched: deltaCalls=%d", historyCalls.Load()-beforeExpired)
	}

	// 8. Bounded LRU capacity (12 groups) and row cap (4096 rows).
	oversized := make([]source.Resource, historyCacheMaxRows+1)
	for i := range oversized {
		oversized[i] = source.Resource{ID: fmt.Sprintf("%040x", i+1), Title: fmt.Sprintf("Ep %d", i+1)}
	}
	if state.cacheHistory(server.URL, "4063", "oversized", oversized, groupPreviewEntry{}) {
		t.Fatal("oversized group history (>4096 rows) entered historyCache")
	}
	// Touch 370 after inserting 1, then insert 11 more -> group "g-0" (LRU) is evicted while touched "370" survives.
	state.cacheHistory(server.URL, "4063", "g-0", state.History, groupPreviewEntry{})
	if _, ok := state.cachedHistory("4063", "370"); !ok {
		t.Fatal("expected 370 to be in historyCache before LRU fill")
	}
	for i := 1; i < historyCacheLimit; i++ {
		state.cacheHistory(server.URL, "4063", fmt.Sprintf("g-%d", i), state.History, groupPreviewEntry{})
	}
	if len(state.historyCache) != historyCacheLimit {
		t.Fatalf("historyCache size = %d, want capped at %d", len(state.historyCache), historyCacheLimit)
	}
	if _, ok := state.cachedHistory("4063", "g-0"); ok {
		t.Fatal("LRU group g-0 survived past historyCacheLimit")
	}
	if _, ok := state.cachedHistory("4063", "370"); !ok {
		t.Fatal("recently touched group 370 was evicted instead of LRU entry")
	}

	// 9. Origin switch isolates old-origin history.
	if err := state.Source.Retarget("https://mikanime.tv"); err != nil {
		t.Fatal(err)
	}
	if _, ok := state.cachedHistory("4063", "370"); ok {
		t.Fatal("old origin history visible under new origin")
	}
}
