package main

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/loading"
	"github.com/egoist/mygo/ui"
	"github.com/steampixel007/Dipper/internal/source"
)

type localSearchItem struct {
	anime    Anime
	season   string
	followed bool
	source   int // 0=followed, 1=current catalog, 2=cached season, 3=cached search, 4=known
	rank     int // 0=exact, 1=prefix, 2=substring
}

type localSearchIndexEntry struct {
	anime         Anime
	normTitle     string
	altNormTitles []string
	season        string
	followed      bool
	source        int
}

type localSearchIndexMeta struct {
	origin     string
	year       string
	season     string
	subRev     uint64
	subLen     int
	catalogRev uint64
	catalogLen int
	cachedLen  int
	searchLen  int
	knownLen   int
	ready      bool
}

type searchMatchesCache struct {
	query, origin, year, season string
	remote                      bool
	items                       []localSearchItem
}

func (s *State) invalidateGlobalSearch() {
	s.searchMatches = searchMatchesCache{}
	s.localSearchIndexDirty = true
}

func (s *State) setKnownAnime(id string, anime Anime) {
	previous, exists := s.KnownAnime[id]
	if exists && previous == anime {
		return
	}
	s.KnownAnime[id] = anime
	s.invalidateGlobalSearch()
	if !exists || previous.Title != anime.Title {
		s.invalidateDownloadQueueCache()
	}
}

type globalSearchPreview struct {
	anime   Anime
	groups  []source.Group
	loaded  bool
	loading bool
	failed  bool
	cancel  context.CancelFunc
	scroll  ui.ScrollState
}

// Resolve one visible result at a time so scrolling and explicit previews
// can withdraw background work from the shared document queue.
type searchPosterLookup struct {
	revision     uint64
	next, active string
	cancel       context.CancelFunc
	failed       map[string]bool
}

func (s *State) syncSearchPoster() {
	lookup := &s.searchPosters
	id := lookup.next
	if !s.GlobalSearchOpen || s.GlobalSearchLoading || s.Source == nil || s.Ctx == nil || s.Ctx.Err() != nil ||
		s.globalSearchPreview != nil && s.globalSearchPreview.loading {
		id = ""
	}
	if id == lookup.active {
		return
	}
	if lookup.cancel != nil {
		lookup.cancel()
		lookup.cancel = nil
	}
	lookup.active = id
	if id == "" {
		return
	}
	ctx, cancel := context.WithCancel(s.Ctx)
	lookup.cancel = cancel
	client, origin, rev, update := s.Source, s.sourceOriginKey(), s.globalSearchRevision, s.Update
	go func() {
		metadata, err := client.Metadata(ctx, id)
		update(func() {
			if ctx.Err() != nil {
				return
			}
			cancel()
			lookup.active, lookup.cancel = "", nil
			if rev != s.globalSearchRevision || origin != s.sourceOriginKey() || !s.GlobalSearchOpen {
				return
			}
			if err != nil {
				if lookup.failed == nil {
					lookup.failed = make(map[string]bool)
				}
				lookup.failed[id] = true
				return
			}
			s.cacheMetadata(id, origin, metadata)
			anime, ok := s.KnownAnime[id]
			if !ok || anime.Cover != "" {
				return
			}
			anime.Cover = coverURL(metadata.Anime.Cover)
			s.setKnownAnime(id, anime)
			if entry, ok := s.searchCache.lookup(origin, s.GlobalSearchQuery, time.Now()); ok {
				for i := range entry.Rows {
					if entry.Rows[i].ID == id {
						entry.Rows[i].Cover = anime.Cover
						s.persistSearchCache()
						break
					}
				}
			}
		})
	}()
}

func (s *State) preloadSearchCache() {
	dir := s.Dir
	if dir == "" || s.searchCacheLoadedDir == dir || s.searchCacheLoadingDir == dir {
		return
	}
	if s.searchCacheLoadedDir != "" && s.searchCacheLoadedDir != dir {
		s.searchCache = searchCacheFile{}
		s.searchCacheDirty = false
		s.searchCacheRecentCleared = false
		s.invalidateGlobalSearch()
	}
	s.searchCacheLoadingDir = dir
	ctx, update := s.Ctx, s.Update
	go func() {
		cache, ok := readSearchCache(dir)
		if ctx != nil && ctx.Err() != nil {
			return
		}
		update(func() {
			if s.searchCacheLoadingDir == dir {
				s.searchCacheLoadingDir = ""
			}
			if s.Dir != dir || s.searchCacheLoadedDir == dir {
				return
			}
			s.applyLoadedSearchCache(dir, cache, ok)
		})
	}()
}

func (s *State) applyLoadedSearchCache(dir string, disk searchCacheFile, ok bool) {
	s.searchCacheLoadedDir = dir
	recentCleared := s.searchCacheRecentCleared
	s.searchCacheRecentCleared = false
	if ok {
		if len(s.searchCache.Recent) == 0 && len(s.searchCache.Entries) == 0 && !recentCleared {
			s.searchCache = disk
			s.invalidateGlobalSearch()
		} else {
			merged := disk
			if recentCleared {
				merged.Recent = nil
			}
			// Preserve any in-memory recent queries and search results captured before
			// the background preload landed.
			for i := len(s.searchCache.Entries) - 1; i >= 0; i-- {
				e := s.searchCache.Entries[i]
				copied := make([]source.Anime, len(e.Rows))
				copy(copied, e.Rows)
				e.Rows = copied
				next := make([]searchCacheEntry, 0, min(len(merged.Entries)+1, searchCacheMaxEntries))
				next = append(next, e)
				for _, existing := range merged.Entries {
					if existing.Origin == e.Origin && existing.NormQuery == e.NormQuery {
						continue
					}
					next = append(next, existing)
					if len(next) >= searchCacheMaxEntries {
						break
					}
				}
				merged.Entries = next
			}
			for i := len(s.searchCache.Recent) - 1; i >= 0; i-- {
				merged.recordQuery(s.searchCache.Recent[i])
			}
			s.searchCache = merged
			s.invalidateGlobalSearch()
		}
	}
	if s.searchCacheDirty {
		s.persistSearchCache()
	}
}

func (s *State) ensureSearchCachesLoaded() {
	origin := s.sourceOriginKey()
	if s.searchCacheLoadedDir != s.Dir && s.searchCacheLoadingDir != s.Dir {
		s.invalidateGlobalSearch()
		s.searchCacheLoadedDir = s.Dir
		if cache, ok := readSearchCache(s.Dir); ok {
			s.searchCache = cache
		} else {
			s.searchCache = searchCacheFile{}
		}
	}
	if s.needsCatalogCache(origin) {
		s.restoreCatalogCache(origin, readCachedCatalogSeasons(s.Dir, origin))
	}
}

func (s *State) needsCatalogCache(origin string) bool {
	return s.Dir != "" && (!s.cachedSeasonsLoaded || s.cachedSeasonsLoadedDir != s.Dir || s.cachedSeasonsLoadedOrigin != origin)
}

func (s *State) restoreCatalogCache(origin string, merged []catalogSnapshot) {
	s.cachedSeasonsLoaded = true
	s.cachedSeasonsLoadedDir = s.Dir
	s.cachedSeasonsLoadedOrigin = origin
	if merged == nil {
		return
	}
	for i := len(s.cachedSeasons) - 1; i >= 0; i-- {
		season := s.cachedSeasons[i]
		if origin == "" || season.Key.Origin == origin {
			merged = mergeCatalogSnapshots(merged, season)
		}
	}
	s.cachedSeasons = merged
	s.invalidateGlobalSearch()
}

func (s *State) rememberCatalogSeason(key catalogKey, rows []source.Anime) {
	if key.Origin == "" || rows == nil {
		return
	}
	copied := make([]source.Anime, len(rows))
	copy(copied, rows)
	s.cachedSeasons = mergeCatalogSnapshots(s.cachedSeasons, catalogSnapshot{Key: key, Rows: copied})
	s.invalidateGlobalSearch()
}

func (s *State) openGlobalSearch(query string, trigger ui.Rect, triggerKey string, keyboard, autoRun bool) {
	s.ensureSearchCachesLoaded()
	s.clearGlobalSearchPreview()
	s.beginModalDialog(&s.globalSearchDialogNav, triggerKey, trigger, keyboard)
	s.GlobalSearchOpen = true
	s.GlobalSearchScroll = ui.ScrollState{}
	s.globalSearchList = ui.ListState{}
	s.globalSearchSelected = -1
	s.globalSearchScrollSelected = false
	s.globalSearchFocusInput = true
	if query != "" {
		s.GlobalSearchQuery = strings.TrimSpace(query)
		if autoRun {
			s.runGlobalSearch(false)
		} else {
			s.syncGlobalSearchQueryState()
		}
	}
}

func (s *State) closeGlobalSearch(restoreFocus bool) {
	canceledInFlight := s.GlobalSearchLoading || s.globalSearchCancel != nil
	if s.globalSearchCancel != nil {
		s.globalSearchCancel()
		s.globalSearchCancel = nil
	}
	s.globalSearchRevision++
	s.GlobalSearchLoading = false
	if canceledInFlight {
		s.globalSearchActiveQuery = ""
		s.GlobalSearchError = ""
		s.GlobalSearchResults = nil
		s.GlobalSearchFromCache = false
	}
	s.GlobalSearchOpen = false
	s.searchMatches = searchMatchesCache{}
	s.globalSearchSelected = -1
	s.globalSearchScrollSelected = false
	s.globalSearchFocusInput = false
	s.clearGlobalSearchPreview()
	if !restoreFocus {
		s.globalSearchDialogNav.triggerKey = ""
		s.globalSearchDialogNav.restoreFocus = false
	}
}

func (s *State) clearGlobalSearchPreview() {
	if s.globalSearchPreview != nil && s.globalSearchPreview.cancel != nil {
		s.globalSearchPreview.cancel()
		s.globalSearchPreview.cancel = nil
	}
	s.globalSearchPreview = nil
}

func (s *State) syncGlobalSearchQueryState() {
	s.searchMatches = searchMatchesCache{}
	norm := normalize(strings.TrimSpace(s.GlobalSearchQuery))
	if norm == "" || norm != s.globalSearchActiveQuery {
		if s.globalSearchCancel != nil {
			s.globalSearchCancel()
			s.globalSearchCancel = nil
		}
		s.globalSearchRevision++
		s.GlobalSearchLoading = false
		s.GlobalSearchError = ""
		s.GlobalSearchResults = nil
		s.GlobalSearchFromCache = false
		s.globalSearchActiveQuery = ""
	}
	s.clearGlobalSearchPreview()
	s.globalSearchSelected = -1
	s.globalSearchScrollSelected = false
	s.GlobalSearchScroll = ui.ScrollState{}
	s.globalSearchList = ui.ListState{}
}

func (s *State) runGlobalSearch(forceRefresh bool) {
	s.ensureSearchCachesLoaded()
	s.searchMatches = searchMatchesCache{}
	trimmed := strings.TrimSpace(s.GlobalSearchQuery)
	norm := normalize(trimmed)
	if norm == "" {
		s.syncGlobalSearchQueryState()
		return
	}
	if s.globalSearchCancel != nil {
		s.globalSearchCancel()
		s.globalSearchCancel = nil
	}
	s.clearGlobalSearchPreview()
	s.globalSearchRevision++
	rev := s.globalSearchRevision
	s.globalSearchActiveQuery = norm
	s.GlobalSearchError = ""
	s.GlobalSearchScroll = ui.ScrollState{}
	s.globalSearchList = ui.ListState{}
	s.globalSearchSelected = -1
	s.globalSearchScrollSelected = false

	origin := s.sourceOriginKey()
	if !forceRefresh {
		if entry, ok := s.searchCache.lookup(origin, trimmed, time.Now()); ok {
			s.GlobalSearchLoading = false
			s.GlobalSearchFromCache = true
			s.GlobalSearchResults = s.materializeSearchAnime(entry.Rows)
			s.searchCache.recordQuery(trimmed)
			s.persistSearchCache()
			return
		}
	}
	if s.Source == nil {
		s.GlobalSearchLoading = false
		s.GlobalSearchFromCache = false
		s.GlobalSearchResults = nil
		s.GlobalSearchError = "当前未连接番剧来源。"
		return
	}

	s.GlobalSearchLoading = true
	s.GlobalSearchFromCache = false
	s.GlobalSearchResults = nil
	ctx, cancel := context.WithCancel(s.Ctx)
	s.globalSearchCancel = cancel
	client, dir, update := s.Source, s.Dir, s.Update
	go func() {
		rows, err := client.SearchProgress(ctx, trimmed, func(partial []source.Anime) {
			update(func() {
				if ctx.Err() != nil || rev != s.globalSearchRevision || !s.GlobalSearchLoading ||
					origin != s.sourceOriginKey() || dir != s.Dir {
					return
				}
				s.GlobalSearchResults = s.projectSearchAnime(partial)
				s.searchMatches = searchMatchesCache{}
			})
		})
		update(func() {
			if ctx.Err() != nil || rev != s.globalSearchRevision || origin != s.sourceOriginKey() || dir != s.Dir {
				return
			}
			s.globalSearchCancel = nil
			s.GlobalSearchLoading = false
			if err != nil {
				s.GlobalSearchResults = nil
				s.searchMatches = searchMatchesCache{}
				s.clearGlobalSearchPreview()
				s.globalSearchSelected = -1
				s.GlobalSearchError = sourceErrorMessage(err)
				return
			}
			s.GlobalSearchError = ""
			s.GlobalSearchFromCache = false
			s.GlobalSearchResults = s.materializeSearchAnime(rows)
			if client.Origin() == origin && s.Dir == dir {
				s.searchCache.put(origin, trimmed, rows, time.Now())
				s.invalidateGlobalSearch()
				s.persistSearchCache()
			}
		})
	}()
}

func (s *State) persistSearchCache() {
	if s.Dir == "" {
		return
	}
	if s.searchCacheLoadingDir == s.Dir {
		s.searchCacheDirty = true
		return
	}
	s.searchCacheDirty = false
	seq := s.searchCacheDisk.nextSeq()
	snapshot := s.searchCache.clone()
	dir := s.Dir
	go s.searchCacheDisk.writeSeq(s.Ctx, dir, seq, snapshot)
}

func mergeKnownAnime(target, existing Anime, hasExisting bool) Anime {
	target = mergeAnimeDetails(target, existing)
	if target.Cover == "" {
		target.Cover = existing.Cover
	}
	if hasExisting && target.Day < 0 && existing.Day >= 0 {
		target.Day = existing.Day
	}
	return target
}

func (s *State) projectSearchAnime(rows []source.Anime) []Anime {
	out := make([]Anime, 0, len(rows))
	for _, row := range rows {
		existing, ok := s.KnownAnime[row.ID]
		out = append(out, mergeKnownAnime(fromAnime(row), existing, ok))
	}
	return out
}

func (s *State) materializeSearchAnime(rows []source.Anime) []Anime {
	out := make([]Anime, 0, len(rows))
	for _, row := range rows {
		existing, ok := s.KnownAnime[row.ID]
		anime := mergeKnownAnime(fromAnime(row), existing, ok)
		s.setKnownAnime(row.ID, anime)
		out = append(out, anime)
	}
	return out
}

func (s *State) previewGlobalSearchAnime(anime Anime) {
	if anime.ID == "" {
		return
	}
	if s.globalSearchPreview != nil && s.globalSearchPreview.anime.ID == anime.ID {
		return
	}
	s.clearGlobalSearchPreview()
	known, hasKnown := s.KnownAnime[anime.ID]
	anime = mergeKnownAnime(anime, known, hasKnown)
	if !s.GlobalSearchLoading {
		s.setKnownAnime(anime.ID, anime)
	}
	preview := &globalSearchPreview{anime: anime}
	s.globalSearchPreview = preview
	if cached, ok := s.cachedDetail(anime.ID); ok {
		cachedAnime := fromAnime(cached.Anime)
		preview.anime = mergeKnownAnime(preview.anime, cachedAnime, true)
		preview.groups = slices.Clone(cached.Groups)
		preview.loaded = true
		s.setKnownAnime(anime.ID, preview.anime)
		return
	}
	s.loadGlobalSearchPreview(preview)
}

func (s *State) loadGlobalSearchPreview(preview *globalSearchPreview) {
	if s.Source == nil || preview == nil {
		return
	}
	if preview.cancel != nil {
		preview.cancel()
		preview.cancel = nil
	}
	client, id := s.Source, preview.anime.ID
	if preview.failed {
		s.forgetMetadata(id)
	}
	origin := client.Origin()
	ctx, cancel := context.WithCancel(s.Ctx)
	metadata, hasMetadata := s.cachedMetadata(id)
	preview.cancel = cancel
	preview.loading, preview.failed = true, false
	go func() {
		result, err := fetchDetail(ctx, client, id, metadata, hasMetadata)
		s.Update(func() {
			if ctx.Err() != nil || s.globalSearchPreview != preview || origin != s.sourceOriginKey() {
				return
			}
			cancel()
			preview.cancel = nil
			preview.loading = false
			preview.failed = err != nil
			if err != nil {
				s.forgetMetadata(id)
				return
			}
			fetched := fromAnime(result.Anime)
			if fetched.Day < 0 {
				fetched.Day = preview.anime.Day
			}
			preview.anime = mergeAnimeDetails(fetched, preview.anime)
			preview.groups = slices.Clone(result.Groups)
			preview.loaded = true
			s.cacheDetail(id, origin, result)
			known, ok := s.KnownAnime[id]
			if !ok {
				known = preview.anime
			} else {
				known.Cover = fetched.Cover
				known.Summary = fetched.Summary
				known.BroadcastStart = fetched.BroadcastStart
				known.OfficialURL = fetched.OfficialURL
				known.BangumiURL = fetched.BangumiURL
				if fetched.Day >= 0 {
					known.Day = fetched.Day
				}
			}
			s.setKnownAnime(id, known)
		})
	}()
}

func (s *State) globalSearchReturnPage() string {
	switch s.Page {
	case "browse", "following", "downloads", "settings":
		return s.Page
	default:
		return "browse"
	}
}

func (s *State) jumpGlobalSearchPrimary(anime Anime) {
	if anime.ID == "" {
		return
	}
	subs := s.animeSubscriptions(anime.ID)
	if len(subs) > 0 {
		s.jumpGlobalSearchLibrary(anime, subs[0].ID)
		return
	}
	s.jumpGlobalSearchVersionSetup(anime)
}

func (s *State) jumpGlobalSearchVersionSetup(anime Anime) {
	if anime.ID == "" {
		return
	}
	known, hasKnown := s.KnownAnime[anime.ID]
	s.setKnownAnime(anime.ID, mergeKnownAnime(anime, known, hasKnown))
	from := s.globalSearchReturnPage()
	s.closeGlobalSearch(false)
	s.openAnime(anime.ID, from)
}

func (s *State) jumpGlobalSearchFollowedResources(anime Anime) {
	if anime.ID == "" {
		return
	}
	known, hasKnown := s.KnownAnime[anime.ID]
	s.setKnownAnime(anime.ID, mergeKnownAnime(anime, known, hasKnown))
	from := s.globalSearchReturnPage()
	s.closeGlobalSearch(false)
	s.openFollowedResources(anime.ID, from)
}

func (s *State) jumpGlobalSearchGroup(anime Anime, groupID string) {
	if anime.ID == "" {
		return
	}
	known, hasKnown := s.KnownAnime[anime.ID]
	s.setKnownAnime(anime.ID, mergeKnownAnime(anime, known, hasKnown))
	from := s.globalSearchReturnPage()
	s.closeGlobalSearch(false)
	s.openAnimeGroup(anime.ID, groupID, from)
}

func (s *State) jumpGlobalSearchLibrary(anime Anime, subID string) {
	if anime.ID == "" || subID == "" {
		return
	}
	known, hasKnown := s.KnownAnime[anime.ID]
	s.setKnownAnime(anime.ID, mergeKnownAnime(anime, known, hasKnown))
	from := s.globalSearchReturnPage()
	s.closeGlobalSearch(false)
	s.openLibraryFrom(subID, from)
}

func matchTitleRank(normTitle, normQuery string) (int, bool) {
	if normTitle == "" || normQuery == "" {
		return 0, false
	}
	if normTitle == normQuery {
		return 0, true
	}
	if strings.HasPrefix(normTitle, normQuery) {
		return 1, true
	}
	if strings.Contains(normTitle, normQuery) {
		return 2, true
	}
	return 0, false
}

func formatCatalogSeasonTag(year int, season string) string {
	if year <= 0 || season == "" {
		return ""
	}
	return fmt.Sprintf("%d %s季", year, season)
}

func (s *State) normalizedSearchTitle(title string) string {
	if s.searchNormalizedTitles == nil {
		s.searchNormalizedTitles = make(map[string]string, 256)
	}
	if norm, exists := s.searchNormalizedTitles[title]; exists {
		return norm
	}
	if len(s.searchNormalizedTitles) >= 16384 {
		clear(s.searchNormalizedTitles)
	}
	norm := normalize(title)
	s.searchNormalizedTitles[title] = norm
	return norm
}

func (s *State) ensureLocalSearchIndex(origin string) []localSearchIndexEntry {
	meta := localSearchIndexMeta{
		origin:     origin,
		year:       s.Year,
		season:     s.Season,
		subRev:     s.subscriptionRevision,
		subLen:     len(s.Subscriptions),
		catalogRev: s.catalogContentRevision,
		catalogLen: len(s.Catalog),
		cachedLen:  len(s.cachedSeasons),
		searchLen:  len(s.searchCache.Entries),
		knownLen:   len(s.KnownAnime),
		ready:      true,
	}
	if !s.localSearchIndexDirty && s.localSearchIndexMeta == meta {
		return s.localSearchIndex
	}
	followedIDs := make(map[string]bool, len(s.Subscriptions))
	for _, sub := range s.Subscriptions {
		followedIDs[sub.AnimeID] = true
	}
	indexByID := make(map[string]int, len(s.KnownAnime)+len(s.Catalog))
	entries := make([]localSearchIndexEntry, 0, len(s.KnownAnime)+len(s.Catalog))

	add := func(a Anime, season string, sourceRank int) {
		if a.ID == "" || strings.TrimSpace(a.Title) == "" {
			return
		}
		normTitle := s.normalizedSearchTitle(a.Title)
		if idx, exists := indexByID[a.ID]; exists {
			existing := &entries[idx]
			if normTitle != "" && normTitle != existing.normTitle && !slices.Contains(existing.altNormTitles, normTitle) {
				existing.altNormTitles = append(existing.altNormTitles, normTitle)
			}
			if existing.season == "" && season != "" {
				existing.season = season
			}
			existing.anime = mergeKnownAnime(existing.anime, a, true)
			if sourceRank < existing.source {
				existing.source = sourceRank
			}
			return
		}
		known, hasKnown := s.KnownAnime[a.ID]
		a = mergeKnownAnime(a, known, hasKnown)
		mergedNorm := s.normalizedSearchTitle(a.Title)
		var altTitles []string
		if normTitle != "" && normTitle != mergedNorm {
			altTitles = []string{normTitle}
		}
		indexByID[a.ID] = len(entries)
		entries = append(entries, localSearchIndexEntry{
			anime:         a,
			normTitle:     mergedNorm,
			altNormTitles: altTitles,
			season:        season,
			followed:      followedIDs[a.ID],
			source:        sourceRank,
		})
	}

	// 1. Followed anime first.
	for _, sub := range s.Subscriptions {
		if a, ok := s.KnownAnime[sub.AnimeID]; ok {
			add(a, "", 0)
		}
	}

	// 2. Current season catalog.
	currentYear := 0
	_, _ = fmt.Sscanf(s.Year, "%d", &currentYear)
	currentTag := formatCatalogSeasonTag(currentYear, s.Season)
	for _, a := range s.Catalog {
		add(a, currentTag, 1)
	}

	// 3. Cached multi-season catalogs for the active origin.
	for _, season := range s.cachedSeasons {
		if origin != "" && season.Key.Origin != "" && season.Key.Origin != origin {
			continue
		}
		tag := formatCatalogSeasonTag(season.Key.Year, season.Key.Season)
		for _, row := range season.Rows {
			add(fromAnime(row), tag, 2)
		}
	}

	// 4. Previously searched anime stored in search cache for the active origin.
	for _, entry := range s.searchCache.Entries {
		if entry.Origin != origin {
			continue
		}
		for _, row := range entry.Rows {
			add(fromAnime(row), "往次搜索", 3)
		}
	}

	// 5. Remaining KnownAnime (e.g., seeded in-memory or from prior detail opens).
	for _, a := range s.KnownAnime {
		add(a, "", 4)
	}

	s.localSearchIndex = entries
	s.localSearchIndexMeta = meta
	s.localSearchIndexDirty = false
	return entries
}

func (s *State) localSearchMatches(query string) []localSearchItem {
	norm := normalize(strings.TrimSpace(query))
	if norm == "" {
		return nil
	}
	s.ensureSearchCachesLoaded()
	origin := s.sourceOriginKey()
	entries := s.ensureLocalSearchIndex(origin)
	var out []localSearchItem
	for _, entry := range entries {
		rank, ok := matchTitleRank(entry.normTitle, norm)
		for _, alt := range entry.altNormTitles {
			if altRank, altOK := matchTitleRank(alt, norm); altOK && (!ok || altRank < rank) {
				rank, ok = altRank, true
			}
		}
		if !ok {
			continue
		}
		out = append(out, localSearchItem{
			anime:    entry.anime,
			season:   entry.season,
			followed: entry.followed,
			source:   entry.source,
			rank:     rank,
		})
	}
	slices.SortFunc(out, func(a, b localSearchItem) int {
		if a.followed != b.followed {
			if a.followed {
				return -1
			}
			return 1
		}
		if c := cmp.Compare(a.rank, b.rank); c != 0 {
			return c
		}
		if c := cmp.Compare(a.source, b.source); c != 0 {
			return c
		}
		return cmp.Compare(a.anime.Title, b.anime.Title)
	})
	return out
}

func (s *State) globalSearchVisibleItems() (items []localSearchItem, remoteActive bool) {
	trimmed := strings.TrimSpace(s.GlobalSearchQuery)
	norm := normalize(trimmed)
	if norm == "" {
		return nil, false
	}
	s.ensureSearchCachesLoaded()
	origin := s.sourceOriginKey()
	remoteActive = s.globalSearchActiveQuery == norm
	cached := s.searchMatches
	if cached.query == norm && cached.origin == origin && cached.year == s.Year &&
		cached.season == s.Season && cached.remote == remoteActive {
		return cached.items, remoteActive
	}
	if s.globalSearchActiveQuery == norm {
		remoteActive = true
		if len(s.GlobalSearchResults) == 0 {
			return nil, true
		}
		seasonByID := s.cachedSeasonTagsByAnimeID()
		out := make([]localSearchItem, 0, len(s.GlobalSearchResults))
		for _, a := range s.GlobalSearchResults {
			known, ok := s.KnownAnime[a.ID]
			a = mergeKnownAnime(a, known, ok)
			out = append(out, localSearchItem{
				anime:    a,
				season:   seasonByID[a.ID],
				followed: s.isFollowingAnime(a.ID),
			})
		}
		items = out
	} else {
		items = s.localSearchMatches(trimmed)
	}
	s.searchMatches = searchMatchesCache{query: norm, origin: origin, year: s.Year, season: s.Season, remote: remoteActive, items: items}
	return items, remoteActive
}

func (s *State) cachedSeasonTagsByAnimeID() map[string]string {
	tags := map[string]string{}
	origin := s.sourceOriginKey()
	currentYear := 0
	_, _ = fmt.Sscanf(s.Year, "%d", &currentYear)
	currentTag := formatCatalogSeasonTag(currentYear, s.Season)
	for _, a := range s.Catalog {
		if currentTag != "" {
			tags[a.ID] = currentTag
		}
	}
	for _, season := range s.cachedSeasons {
		if origin != "" && season.Key.Origin != "" && season.Key.Origin != origin {
			continue
		}
		tag := formatCatalogSeasonTag(season.Key.Year, season.Key.Season)
		if tag == "" {
			continue
		}
		for _, row := range season.Rows {
			if _, exists := tags[row.ID]; !exists {
				tags[row.ID] = tag
			}
		}
	}
	return tags
}

func globalSearchSplitPreview(c *ui.Context) bool {
	width, _ := c.Size()
	return width >= 920 && textScale(c) <= 1.5
}

func (s *State) globalSearchDialog(c *ui.Context) {
	if s.searchPosters.revision != s.globalSearchRevision {
		if s.searchPosters.cancel != nil {
			s.searchPosters.cancel()
		}
		s.searchPosters = searchPosterLookup{revision: s.globalSearchRevision}
	}
	s.searchPosters.next = ""
	defer s.syncSearchPoster()
	dismiss := func() { s.closeGlobalSearch(true) }
	onEscape := func() {
		if s.globalSearchPreview != nil && !globalSearchSplitPreview(c) {
			s.clearGlobalSearchPreview()
			s.globalSearchFocusInput = true
			return
		}
		dismiss()
	}
	s.modalDialogHost(c, "global-search", &s.globalSearchDialogNav, s.GlobalSearchOpen, onEscape, func(backdrop, panel ui.Element, panelTransition ui.ElementTransition) {
		pal := colors(c)
		windowWidth, windowHeight := c.Size()
		hasPreview := s.globalSearchPreview != nil
		splitPreview := hasPreview && globalSearchSplitPreview(c)

		backdrop.Background(pal.scrim).Transition(s.dialogBackdropTransition(c)).OnClick(dismiss)
		panelWidth := min(windowWidth-48, 660*max(1, min(textScale(c), 1.35)))
		if splitPreview {
			panelWidth = min(windowWidth-48, 940)
			panel.Width(panelWidth).Height(min(windowHeight-64, 620))
		} else if hasPreview {
			panel.Width(panelWidth).Height(min(windowHeight-48, 620))
		} else {
			panel.Width(panelWidth).MaxHeight(min(windowHeight-64, 580))
		}
		panel.Radius(radiusSheet).
			Background(pal.dialogSurface).
			Border(1, pal.outline).
			Shadow(0, 20, 48, 0, pal.popoverShadow).
			Transition(panelTransition).
			Clip()
		if c.Theme().Dark {
			panel.InsetShadow(0, 1, 0, 0, pal.topHighlight)
		}

		items, remoteActive := s.globalSearchVisibleItems()
		if s.globalSearchSelected >= len(items) {
			s.globalSearchSelected = -1
		}
		trimmed := strings.TrimSpace(s.GlobalSearchQuery)

		moveSelection := func(delta int) {
			if len(items) == 0 {
				s.globalSearchSelected = -1
				s.globalSearchScrollSelected = false
				return
			}
			if s.globalSearchSelected < 0 {
				if delta > 0 {
					s.globalSearchSelected = 0
				} else {
					s.globalSearchSelected = len(items) - 1
				}
				s.globalSearchScrollSelected = true
				return
			}
			s.globalSearchSelected = (s.globalSearchSelected + delta + len(items)) % len(items)
			s.globalSearchScrollSelected = true
		}
		c.OnWindowShortcut(0, ui.KeyDown, func() {
			if !hasPreview || splitPreview {
				moveSelection(1)
			}
		})
		c.OnWindowShortcut(0, ui.KeyUp, func() {
			if !hasPreview || splitPreview {
				moveSelection(-1)
			}
		})
		c.OnWindowShortcut(s.primaryShortcutMod(), ui.KeyK, dismiss)

		submit := func() {
			if s.globalSearchSelected >= 0 && s.globalSearchSelected < len(items) {
				chosen := items[s.globalSearchSelected].anime
				if s.globalSearchPreview != nil && s.globalSearchPreview.anime.ID == chosen.ID {
					s.jumpGlobalSearchPrimary(chosen)
					return
				}
				s.previewGlobalSearchAnime(chosen)
				return
			}
			if trimmed == "" {
				return
			}
			if remoteActive && !s.GlobalSearchLoading && s.GlobalSearchError == "" && len(items) == 1 {
				s.previewGlobalSearchAnime(items[0].anime)
				return
			}
			s.runGlobalSearch(false)
		}

		bodyOpacity := s.dialogBodyOpacity(c, "global-search", panelTransition.Animation == &libraryKeyboardMotion)
		ui.Column(c).Grow(1).MinHeight(0).Opacity(bodyOpacity).Children(func() {
			// Seamless borderless Spotlight search header.
			ui.Row(c).Padding(16, 20, 16, 28).Gap(12).AlignItems(ui.Center).Children(func() {
				ui.Box(c).TextColor(pal.muted).Shrink(0).Children(func() { icon(c, "search") })
				sf := ui.TextInput(c.Key("global-search-input"), &s.GlobalSearchQuery).
					Label("全站搜索输入框").
					Placeholder("搜索全部番剧，按回车查蜜柑全站").
					Grow(1).MinWidth(0).MinHeight(36).Padding(4, 0).
					FontSize(textSize(c, textSection)).FontWeight(400).
					Background(ui.Transparent).Border(0, ui.Transparent).
					OnChange(s.syncGlobalSearchQueryState).
					OnSubmit(submit)
				if s.globalSearchFocusInput || s.globalSearchDialogNav.focusInitial {
					sf.Focus(ui.FocusOptions{PreventScroll: true})
					s.globalSearchFocusInput = false
					s.globalSearchDialogNav.focusInitial = false
				}
				if s.GlobalSearchQuery != "" {
					compactQuiet(c, "global-search-clear", "清空", func() {
						s.GlobalSearchQuery = ""
						s.syncGlobalSearchQueryState()
						s.globalSearchFocusInput = true
					}).Label("清空搜索").TextColor(pal.muted)
				}
				iconButton(c, "close-global-search", "关闭全站搜索", "close", dismiss)
			})
			ui.Divider(c).Background(pal.line)

			renderList := func() {
				if len(items) >= virtualListThreshold && trimmed != "" && (!remoteActive || !s.GlobalSearchLoading && s.GlobalSearchError == "") {
					s.globalSearchVirtualResults(c, trimmed, items, remoteActive)
				} else {
					ui.Scroll(c.Key("global-search-scroll")).TrackScroll(&s.GlobalSearchScroll).Fill().Children(func() {
						ui.Column(c).Padding(12, 16, 20).Gap(12).Children(func() {
							if trimmed == "" {
								s.globalSearchIdleContent(c)
								return
							}
							if remoteActive {
								s.globalSearchRemoteContent(c, trimmed, items)
								return
							}
							s.globalSearchLocalContent(c, trimmed, items)
						})
					})
				}
				bottomScrollEdge(c, pal.dialogSurface)
			}

			switch {
			case splitPreview:
				ui.Row(c).Grow(1).MinHeight(0).FillWidth().Gap(0).Children(func() {
					ui.Box(c).Width(360).Shrink(0).FillHeight().MinHeight(0).Children(renderList)
					ui.Box(c).Width(1).FillHeight().Shrink(0).Background(pal.line)
					ui.Column(c).Grow(1).MinWidth(0).FillHeight().MinHeight(0).Children(func() {
						s.globalSearchPreviewPane(c, s.globalSearchPreview, false)
					})
				})
			case hasPreview:
				ui.Column(c).Grow(1).MinHeight(0).FillWidth().Children(func() {
					s.globalSearchPreviewPane(c, s.globalSearchPreview, true)
				})
			default:
				ui.Box(c).Grow(1).MinHeight(0).Children(renderList)
			}
		})
	})
}

func (s *State) globalSearchPreviewPane(c *ui.Context, preview *globalSearchPreview, showBack bool) {
	if preview == nil {
		return
	}
	pal := colors(c)
	anime := preview.anime
	subs := s.animeSubscriptions(anime.ID)
	following := len(subs) > 0

	if showBack {
		ui.Row(c).Padding(12, 20, 0).AlignItems(ui.Center).Children(func() {
			back := ui.ButtonBase(c.Key("global-preview-back")).
				Label("返回搜索结果").
				MinHeight(44).Padding(8, 12, 8, 4).Gap(8).AlignItems(ui.Center).Radius(radiusSmall).
				FontSize(textSize(c, textControl)).FontWeight(500).TextColor(pal.muted).Cursor(ui.CursorPointer)
			if back.Hovered() || back.FocusVisible() {
				back.Background(pal.chrome).TextColor(pal.ink)
			}
			tactile(back).Children(func() {
				icon(c, "back")
				ui.Text(c, "返回搜索结果")
			}).OnClick(func() {
				s.clearGlobalSearchPreview()
				s.globalSearchFocusInput = true
			})
		})
	}

	ui.Box(c).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Scroll(c.Key("global-preview-scroll-" + anime.ID)).TrackScroll(&preview.scroll).Fill().Children(func() {
			ui.Column(c.Key("global-preview-body-"+anime.ID)).Padding(20, 24, 28).Gap(24).Children(func() {
				ui.Row(c).Gap(16).AlignItems(ui.Start).Children(func() {
					ui.Box(c).Radius(coverRadius).Clip().Shrink(0).
						Shadow(0, 8, 20, -4, pal.cardShadowHover).Children(func() {
						s.featuredCover(c, anime, 76, 104)
					})
					ui.Column(c).Grow(1).MinWidth(0).Gap(8).Children(func() {
						ui.Text(c, anime.Title).
							FontSize(textSize(c, textSection)).FontWeight(700).LineHeight(1.35).TextColor(pal.ink)
						var metaParts []string
						if anime.Day >= 0 {
							metaParts = append(metaParts, dayName(anime.Day))
						}
						if start := formatBroadcastStart(anime.BroadcastStart); start != "" {
							metaParts = append(metaParts, start)
						}
						if len(metaParts) > 0 {
							caption(c, strings.Join(metaParts, " · "))
						}
						if following {
							ui.Row(c).Wrap().AlignItems(ui.Center).Gap(4).Children(func() {
								ui.Box(c).Size(statusDotSize, statusDotSize).Radius(statusDotRadius).Background(pal.accent).Shrink(0)
								ui.Text(c, "已追番").FontSize(textSize(c, textControl)).FontWeight(500).TextColor(pal.accentInk)
							})
							if groupsText := followedGroupsText(subs); groupsText != "" {
								caption(c, "正在追："+groupsText)
							}
						}
					})
				})

				ui.Column(c).Gap(12).Children(func() {
					heading(c, "简介")
					switch {
					case anime.Summary != "":
						ui.Text(c, anime.Summary).FontSize(textSize(c, textBody)).FontWeight(400).LineHeight(1.5).TextColor(pal.ink)
					case preview.loading:
						caption(c, "正在加载简介…")
					case preview.failed:
						caption(c, "简介加载失败")
						compactQuiet(c, "retry-global-preview-summary", "重试", func() {
							s.loadGlobalSearchPreview(preview)
						}).AlignSelf(ui.Start)
					default:
						caption(c, "暂无简介")
					}
				})

				switch {
				case preview.loaded:
					ui.Column(c).Gap(12).Children(func() {
						if len(preview.groups) > 0 {
							heading(c, fmt.Sprintf("字幕组（%d）", len(preview.groups)))
							ui.Row(c).Wrap().Gap(8).Children(func() {
								for _, group := range preview.groups {
									g := group
									followedGroup := slices.ContainsFunc(subs, func(sub Subscription) bool { return sub.GroupID == g.ID })
									btn := ui.ButtonBase(c.Key("global-preview-group-"+g.ID)).
										Label("选择字幕组 "+g.Name).
										Tooltip("查看「"+g.Name+"」的资源").
										Padding(4, 12).Radius(radiusSmall).Cursor(ui.CursorPointer).
										FontSize(textSize(c, textMeta)).FontWeight(500).
										Disabled(s.exclusiveBusy())
									if followedGroup {
										btn.Background(pal.accentWash).Border(1, pal.outline).TextColor(pal.accentInk)
									} else {
										btn.Background(pal.surface).Border(1, pal.line).TextColor(pal.ink)
									}
									if btn.Hovered() || btn.FocusVisible() {
										btn.Background(pal.surfaceHover).BorderColor(pal.hoverLine)
									}
									tactile(btn).Children(func() {
										ui.Text(c, g.Name)
									}).OnClick(func() {
										s.jumpGlobalSearchGroup(anime, g.ID)
									})
								}
							})
						} else {
							heading(c, "字幕组")
							caption(c, "暂无字幕组发布资源")
						}
					})
				case preview.loading:
					ui.Column(c).Gap(12).Children(func() {
						heading(c, "字幕组")
						caption(c, "正在加载字幕组…")
					})
				case preview.failed:
					ui.Column(c).Gap(12).Children(func() {
						heading(c, "字幕组")
						caption(c, "字幕组加载失败")
						compactQuiet(c, "retry-global-preview-groups", "重新加载字幕组", func() {
							s.loadGlobalSearchPreview(preview)
						}).AlignSelf(ui.Start)
					})
				}

				if anime.BangumiURL != "" || anime.OfficialURL != "" {
					ui.Column(c).Gap(12).Children(func() {
						heading(c, "相关链接")
						ui.Row(c).Wrap().Gap(8).Children(func() {
							if anime.BangumiURL != "" {
								compactSecondary(c, "global-preview-bangumi-link", "Bangumi 番组计划", func() {
									s.openExternalURL(anime.BangumiURL)
								}).Disabled(s.OpenURL == nil)
							}
							if anime.OfficialURL != "" {
								compactSecondary(c, "global-preview-official-link", "官方网站", func() {
									s.openExternalURL(anime.OfficialURL)
								}).Disabled(s.OpenURL == nil)
							}
						})
					})
				}
			})
		})
		bottomScrollEdge(c, pal.dialogSurface)
	})

	ui.Divider(c).Background(pal.line)
	ui.Row(c).Padding(16, 24, 20).Wrap().Justify(ui.End).Gap(12).Background(pal.dialogSurface).Children(func() {
		if following {
			secondary(c, "global-preview-resources", "查看资源", func() {
				s.jumpGlobalSearchFollowedResources(anime)
			})
			primary(c, "global-preview-library", "进入剧集库", func() {
				s.jumpGlobalSearchLibrary(anime, subs[0].ID)
			})
		} else {
			primary(c, "global-preview-subscribe", "选择观看版本", func() {
				s.jumpGlobalSearchVersionSetup(anime)
			})
		}
	})
}

func (s *State) globalSearchIdleContent(c *ui.Context) {
	pal := colors(c)
	if len(s.searchCache.Recent) == 0 {
		ui.Column(c).Padding(28, 12).Center().Gap(8).Children(func() {
			caption(c, "输入番剧名称搜索本地缓存，或按回车搜蜜柑全站")
		})
		return
	}
	ui.Row(c).Padding(4, 12, 0).AlignItems(ui.Center).Gap(8).Children(func() {
		ui.Text(c, "最近搜索").FontSize(textSize(c, textMeta)).FontWeight(500).TextColor(pal.muted)
		ui.Spacer(c)
		compactQuiet(c, "global-search-clear-recent", "清空", func() {
			s.searchCache.clearRecent()
			if s.searchCacheLoadingDir == s.Dir {
				s.searchCacheRecentCleared = true
			}
			s.persistSearchCache()
		}).TextColor(pal.muted)
	})
	ui.Row(c).Padding(0, 12).Wrap().Gap(8).Children(func() {
		for i, q := range s.searchCache.Recent {
			query := q
			btn := ui.ButtonBase(c.Key(fmt.Sprintf("global-recent-%d", i))).
				Label("搜索 "+query).
				Padding(8, 12).Radius(radiusSmall).Cursor(ui.CursorPointer).
				Background(pal.chrome).
				FontSize(textSize(c, textControl)).FontWeight(500).TextColor(pal.ink)
			if btn.Hovered() || btn.FocusVisible() {
				btn.Background(pal.accentWash)
			}
			tactile(btn).Children(func() {
				ui.Text(c, query)
			}).OnClick(func() {
				s.GlobalSearchQuery = query
				s.runGlobalSearch(false)
			})
		}
	})
}

func (s *State) globalSearchLocalContent(c *ui.Context, trimmed string, items []localSearchItem) {
	pal := colors(c)
	if len(items) > 0 {
		s.globalSearchLocalHeader(c, len(items))
		ui.Column(c).Gap(4).Children(func() {
			for i, item := range items {
				s.globalSearchResultRow(c, "local", i, item, i == s.globalSearchSelected)
			}
		})
		ui.Box(c).Padding(4, 12).Children(func() {
			ui.Divider(c).Background(pal.line)
		})
	} else {
		ui.Column(c).Padding(12, 12, 4).Gap(4).Children(func() {
			caption(c, "本地缓存中没有匹配番剧")
		})
	}
	s.globalSearchRemoteTrigger(c, trimmed)
}

func (s *State) globalSearchLocalHeader(c *ui.Context, count int) {
	pal := colors(c)
	ui.Row(c).Padding(4, 12, 0).AlignItems(ui.Center).Gap(8).Children(func() {
		ui.Text(c, fmt.Sprintf("本地缓存 · %d", count)).FontSize(textSize(c, textMeta)).FontWeight(500).TextColor(pal.muted)
	})
}

func (s *State) globalSearchRemoteTrigger(c *ui.Context, trimmed string) {
	pal := colors(c)
	origin := s.sourceOriginKey()
	_, hasFreshCache := s.searchCache.lookup(origin, trimmed, time.Now())
	actionLabel := fmt.Sprintf("在蜜柑全站搜索「%s」", trimmed)
	actionHint := "Enter"
	if hasFreshCache {
		actionHint = "已缓存 · Enter"
	}
	row := ui.ButtonBase(c.Key("global-search-remote-trigger")).
		Label(actionLabel).
		FillWidth().Padding(12, 12).Radius(radiusControl).
		Gap(12).AlignItems(ui.Center).Cursor(ui.CursorPointer).
		Background(pal.chrome)
	if row.Hovered() || row.FocusVisible() {
		row.Background(pal.accentWash)
	}
	tactile(row).Children(func() {
		ui.Box(c).TextColor(pal.ink).Shrink(0).Children(func() { icon(c, "search") })
		ui.Text(c, actionLabel).FontSize(textSize(c, textBody)).FontWeight(500).TextColor(pal.ink).Grow(1).MinWidth(0)
		if textScale(c) <= 1.25 {
			ui.Text(c, actionHint).SingleLine().FontSize(textSize(c, textMeta)).FontWeight(400).TextColor(pal.muted).Shrink(0)
		}
	}).OnClick(func() {
		s.runGlobalSearch(false)
	})
}

func (s *State) globalSearchRemoteContent(c *ui.Context, trimmed string, items []localSearchItem) {
	pal := colors(c)
	if s.GlobalSearchLoading && len(items) == 0 {
		ui.Row(c.Key("global-search-loading")).Padding(32, 12).Center().Gap(12).Children(func() {
			loading.Blocks(c, loading.Options{Size: 20, Color: pal.muted}).Label("正在蜜柑全站搜索")
			caption(c, fmt.Sprintf("正在蜜柑全站搜索「%s」…", trimmed))
		})
		return
	}
	if s.GlobalSearchError != "" {
		ui.Column(c).Padding(20, 12).Gap(12).Children(func() {
			ui.Text(c, "全站搜索失败").FontSize(textSize(c, textBody)).FontWeight(600).TextColor(pal.ink)
			ui.Text(c, s.GlobalSearchError).FontSize(textSize(c, textMeta)).TextColor(pal.warningInk).LineHeight(1.5)
			compactSecondary(c, "global-search-retry", "重试搜索", func() {
				s.runGlobalSearch(true)
			}).AlignSelf(ui.Start)
		})
		return
	}
	s.globalSearchRemoteHeader(c, len(items))
	if s.GlobalSearchLoading {
		ui.Row(c.Key("global-search-loading-more")).Padding(8, 12).Gap(8).AlignItems(ui.Center).Children(func() {
			loading.Blocks(c, loading.Options{Size: 16, Color: pal.muted})
			caption(c, "正在继续搜索…")
		})
	}
	if len(items) == 0 {
		ui.Column(c).Padding(28, 12).Center().Gap(8).Children(func() {
			ui.Text(c, "没有找到相关番剧").FontSize(textSize(c, textBody)).FontWeight(500).TextColor(pal.ink)
			caption(c, "试试更短的番剧关键词。")
		})
		return
	}
	ui.Column(c).Gap(4).Children(func() {
		for i, item := range items {
			s.globalSearchResultRow(c, "remote", i, item, i == s.globalSearchSelected)
		}
	})
}

func (s *State) globalSearchRemoteHeader(c *ui.Context, count int) {
	pal := colors(c)
	ui.Row(c).Padding(4, 12, 0).AlignItems(ui.Center).Gap(8).Children(func() {
		header := fmt.Sprintf("蜜柑全站 · %d 部番剧", count)
		if s.GlobalSearchFromCache {
			header += " · 已缓存"
		}
		ui.Text(c, header).FontSize(textSize(c, textMeta)).FontWeight(500).TextColor(pal.muted)
		ui.Spacer(c)
		compactQuiet(c, "global-search-refresh", "刷新", func() {
			s.runGlobalSearch(true)
		}).TextColor(pal.muted).Disabled(s.Source == nil || s.GlobalSearchLoading)
	})
}

func (s *State) globalSearchVirtualResults(c *ui.Context, trimmed string, items []localSearchItem, remote bool) {
	scope := "local"
	count := len(items) + 2
	if remote {
		scope = "remote"
		count--
	}
	if s.globalSearchScrollSelected && s.globalSearchSelected >= 0 {
		s.globalSearchList.ScrollIntoView(s.globalSearchSelected + 1)
		s.globalSearchScrollSelected = false
	}
	ui.List(c.Key("global-search-scroll"), &s.globalSearchList, count).
		TrackScroll(&s.GlobalSearchScroll).Fill().
		ItemKey(func(pos int) any {
			if pos == 0 {
				return 0
			}
			if pos > len(items) {
				return 1
			}
			return items[pos-1].anime.ID
		}).Rows(func(row ui.ListRow) {
		c := row.Context
		switch {
		case row.Index == 0:
			ui.Column(c).FillWidth().Padding(12, 16, 12).Children(func() {
				if remote {
					s.globalSearchRemoteHeader(c, len(items))
				} else {
					s.globalSearchLocalHeader(c, len(items))
				}
			})
		case row.Index > len(items):
			ui.Column(c).FillWidth().Padding(12, 16, 20).Gap(12).Children(func() {
				ui.Box(c).Padding(4, 12).Children(func() { ui.Divider(c).Background(colors(c).line) })
				s.globalSearchRemoteTrigger(c, trimmed)
			})
		default:
			index := row.Index - 1
			bottom := float32(2)
			if index == len(items)-1 {
				bottom = 0
				if remote {
					bottom = 20
				}
			}
			ui.Column(c).FillWidth().Padding(0, 16, bottom).Children(func() {
				s.globalSearchResultRow(c, scope, index, items[index], index == s.globalSearchSelected)
			})
		}
	})
}

func (s *State) globalSearchResultRow(c *ui.Context, scope string, index int, item localSearchItem, selected bool) {
	pal := colors(c)
	anime := item.anime
	following := item.followed
	previewed := s.globalSearchPreview != nil && s.globalSearchPreview.anime.ID == anime.ID
	row := ui.ButtonBase(c.Key(fmt.Sprintf("global-result-%s-%s", scope, anime.ID))).
		Label("预览 "+anime.Title).
		FillWidth().Padding(8, 12).Radius(radiusControl).
		Gap(16).AlignItems(ui.Center).Cursor(ui.CursorPointer)
	if scope == "remote" && anime.Cover == "" && !previewed && s.searchPosters.next == "" &&
		!s.searchPosters.failed[anime.ID] && row.InView() {
		s.searchPosters.next = anime.ID
	}
	active := previewed || selected || row.Hovered() || row.FocusVisible()
	if previewed || selected {
		row.Background(pal.accentWash)
	} else if row.Hovered() || row.FocusVisible() {
		row.Background(pal.chrome)
	}
	tactile(row).Children(func() {
		ui.Box(c).Radius(radiusSmall).Clip().Shrink(0).
			Shadow(0, 2, 8, -2, pal.cardShadow).Children(func() {
			s.listCover(c, row, anime, 48, 68, radiusSmall)
		})
		ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
			ui.Text(c, anime.Title).FontSize(textSize(c, textBody)).FontWeight(500).LineHeight(1.4).TextColor(pal.ink)
			if following || item.season != "" {
				ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
					if following {
						ui.Box(c).Size(statusDotSize, statusDotSize).Radius(statusDotRadius).Background(pal.accent).Shrink(0)
						ui.Text(c, "已追番").SingleLine().FontSize(textSize(c, textMeta)).FontWeight(500).TextColor(pal.accentInk).Shrink(0)
					}
					if item.season != "" {
						if following {
							caption(c, "· "+item.season).SingleLine()
						} else {
							caption(c, item.season).SingleLine()
						}
					}
				})
			}
		})
		chevron := ui.Box(c).TextColor(pal.muted).Shrink(0).AccessHidden(true)
		if !active {
			chevron.Opacity(0)
		}
		chevron.Children(func() { icon(c, "next") })
	}).OnClick(func() {
		s.globalSearchSelected = index
		s.globalSearchScrollSelected = false
		s.previewGlobalSearchAnime(anime)
	})
	if selected && s.globalSearchScrollSelected {
		row.ScrollIntoView()
		s.globalSearchScrollSelected = false
	}
}
