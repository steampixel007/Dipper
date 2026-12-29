package main

import (
	"cmp"
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/steampixel007/Dipper/internal/core"
)

const downloadFilterCount = int(downloadsQueued) + 1

type downloadQueueRowKind uint8

const (
	downloadQueueRowHeader downloadQueueRowKind = iota
	downloadQueueRowMeta
	downloadQueueRowTask
)

type downloadQueueRow struct {
	kind       downloadQueueRowKind
	groupIndex int
	taskPos    int
}

type downloadQueueGroup struct {
	animeID      string
	indices      []int
	status       string
	summary      string
	dirty        bool
	folder       string
	sharedFolder string
	bytes        int64
	done         int64
	unknown      int
	overflow     bool
}

type downloadBatchCounts struct {
	pausable int
	total    int
}

type downloadQueueCache struct {
	signature      uint64
	revision       uint64
	query          string
	filter         DownloadFilter
	visible        []int
	ids            []string
	stateCounts    map[DownloadFilter]int
	batchByAnimeID map[string]downloadBatchCounts
	groups         []downloadQueueGroup
	byAnime        map[string]int
	dirtyGroups    []int
	rowsSignature  uint64
	rowsReady      bool
	rows           []downloadQueueRow
	active         int
	resumable      int
	queued         int
	finished       int
}

func (s *State) downloadQueueSnapshot(query string) downloadQueueCache {
	cache := s.downloadQueueCache
	if s.downloadQueueRevision != 0 {
		if cache.revision == s.downloadQueueRevision && cache.query == query && cache.filter == s.DownloadFilter {
			for _, index := range cache.dirtyGroups {
				s.refreshQueueGroup(&cache.groups[index])
			}
			s.downloadQueueCache.dirtyGroups = cache.dirtyGroups[:0]
			return s.downloadQueueCache
		}
	} else {
		signature := downloadQueueSignature(s)
		if cache.signature == signature && cache.query == query && cache.filter == s.DownloadFilter {
			return cache
		}
	}

	cache = downloadQueueCache{
		query:          query,
		filter:         s.DownloadFilter,
		stateCounts:    make(map[DownloadFilter]int),
		batchByAnimeID: make(map[string]downloadBatchCounts),
	}
	if s.downloadQueueRevision != 0 {
		cache.revision = s.downloadQueueRevision
	} else {
		cache.signature = downloadQueueSignature(s)
	}
	groupFolders := make(map[string]string)
	for index, d := range s.Downloads {
		if d.Folder != "" {
			if _, exists := groupFolders[d.AnimeID]; !exists {
				groupFolders[d.AnimeID] = filepath.Dir(d.Folder)
			}
		}
		if !downloadInQueue(d) {
			cache.finished++
			continue
		}
		cache.queued++
		counts := cache.batchByAnimeID[d.AnimeID]
		counts.total++
		state := downloadState(d)
		cache.stateCounts[state]++
		if downloadCanPause(state) {
			cache.active++
			counts.pausable++
		}
		cache.batchByAnimeID[d.AnimeID] = counts
		if downloadCanResume(d) {
			cache.resumable++
		}
		if s.downloadMatches(d) && s.downloadSearchesQuery(d, query) {
			cache.visible = append(cache.visible, index)
		}
	}

	cache.ids = make([]string, 0, len(cache.visible))
	for _, index := range cache.visible {
		cache.ids = append(cache.ids, s.Downloads[index].ID)
	}

	cache.byAnime = make(map[string]int)
	for _, index := range cache.visible {
		d := s.Downloads[index]
		groupIndex, ok := cache.byAnime[d.AnimeID]
		if !ok {
			groupIndex = len(cache.groups)
			cache.byAnime[d.AnimeID] = groupIndex
			cache.groups = append(cache.groups, downloadQueueGroup{animeID: d.AnimeID, folder: groupFolders[d.AnimeID]})
		}
		cache.groups[groupIndex].indices = append(cache.groups[groupIndex].indices, index)
	}
	for index := range cache.groups {
		group := &cache.groups[index]
		slices.SortStableFunc(group.indices, func(a, b int) int {
			ea, oka := episodeNumber(s.Downloads[a].Episode)
			eb, okb := episodeNumber(s.Downloads[b].Episode)
			switch {
			case oka && okb:
				return cmp.Compare(ea, eb)
			case oka:
				return -1
			case okb:
				return 1
			default:
				return 0
			}
		})
		counts := map[DownloadFilter]int{}
		commonFolder := ""
		folderShared := len(group.indices) > 0
		for i, downloadIndex := range group.indices {
			d := s.Downloads[downloadIndex]
			counts[downloadState(d)]++
			if i == 0 {
				commonFolder = d.Folder
			} else if d.Folder != commonFolder {
				folderShared = false
			}
		}
		if folderShared {
			group.sharedFolder = commonFolder
		}
		parts := []string{fmt.Sprintf("%d 个下载任务", len(group.indices))}
		for _, segment := range []struct {
			filter DownloadFilter
			label  string
		}{
			{downloadsDownloading, "下载中"},
			{downloadsQueued, "排队中"},
			{downloadsSeeding, "分享中"},
			{downloadsPaused, "已暂停"},
			{downloadsStopped, "已停止"},
			{downloadsFailed, "失败"},
		} {
			if counts[segment.filter] > 0 {
				parts = append(parts, fmt.Sprintf("%s %d", segment.label, counts[segment.filter]))
			}
		}
		group.status = strings.Join(parts, "，")
		s.refreshQueueGroup(group)
	}
	s.downloadQueueCache = cache
	return cache
}

func (s *State) refreshQueueGroup(group *downloadQueueGroup) {
	group.bytes, group.done, group.unknown, group.overflow = s.downloadGroupSizes(group.indices)
	group.summary = group.status
	if eta := s.downloadGroupETA(group.indices); eta != "" {
		group.summary += "，" + eta
	}
	group.dirty = false
}

func (cache *downloadQueueCache) markGroupDirty(animeID string) {
	if index, ok := cache.byAnime[animeID]; ok && !cache.groups[index].dirty {
		cache.groups[index].dirty = true
		cache.dirtyGroups = append(cache.dirtyGroups, index)
	}
}

func (s *State) downloadQueueRows(queue downloadQueueCache) []downloadQueueRow {
	hash := resourceHashOffset
	hash = hashUint64(hash, uint64(len(queue.groups)))
	for _, group := range queue.groups {
		if s.CollapsedDownloads[group.animeID] {
			hash = hashUint64(hash, 1)
		} else {
			hash = hashUint64(hash, 0)
		}
	}
	if s.downloadQueueCache.rowsReady && s.downloadQueueCache.rowsSignature == hash {
		return s.downloadQueueCache.rows
	}
	rows := make([]downloadQueueRow, 0, len(queue.groups)*2+len(queue.visible))
	for groupIndex, group := range queue.groups {
		rows = append(rows, downloadQueueRow{
			kind:       downloadQueueRowHeader,
			groupIndex: groupIndex,
		})
		if s.CollapsedDownloads[group.animeID] {
			continue
		}
		rows = append(rows, downloadQueueRow{
			kind:       downloadQueueRowMeta,
			groupIndex: groupIndex,
		})
		for pos := range group.indices {
			rows = append(rows, downloadQueueRow{
				kind:       downloadQueueRowTask,
				groupIndex: groupIndex,
				taskPos:    pos,
			})
		}
	}
	s.downloadQueueCache.rowsSignature = hash
	s.downloadQueueCache.rowsReady = true
	s.downloadQueueCache.rows = rows
	return rows
}

func (s *State) invalidateDownloadQueueCache() {
	s.invalidateDownloadQueueRows()
	s.downloadStatsCache = downloadStatsCache{}
}

func (s *State) invalidateDownloadQueueRows() {
	s.downloadQueueRevision++
	s.downloadQueueCache = downloadQueueCache{}
}

type downloadStatsCache struct {
	ready          bool
	signature      uint64
	queuedCount    int
	failedCount    int
	totalDownSpeed float64
	totalUpSpeed   float64
	historyIndices []int
}

func (cache *downloadStatsCache) updateSpeeds(old, current Download) {
	if !cache.ready {
		return
	}
	// Engine rates are whole bytes per second. Round away residuals from MB conversion.
	cache.totalDownSpeed = math.Round((cache.totalDownSpeed+current.DownSpeed-old.DownSpeed)*1e6) / 1e6
	cache.totalUpSpeed = math.Round((cache.totalUpSpeed+current.UpSpeed-old.UpSpeed)*1e6) / 1e6
}

func (s *State) downloadStatsSnapshot() downloadStatsCache {
	cache := s.downloadStatsCache
	if s.downloadQueueRevision != 0 && cache.ready {
		return cache
	}
	if s.downloadQueueRevision == 0 {
		sig := downloadStatsSignature(s)
		if cache.ready && cache.signature == sig {
			return cache
		}
		cache.signature = sig
	}
	cache = downloadStatsCache{
		ready:     true,
		signature: cache.signature,
	}
	for i, d := range s.Downloads {
		cache.totalDownSpeed += d.DownSpeed
		cache.totalUpSpeed += d.UpSpeed
		if downloadInQueue(d) {
			cache.queuedCount++
			if d.Failed {
				cache.failedCount++
			}
		} else {
			cache.historyIndices = append(cache.historyIndices, i)
		}
	}
	s.downloadStatsCache = cache
	return cache
}

func downloadStatsSignature(s *State) uint64 {
	hash := resourceHashOffset
	hash = hashUint64(hash, uint64(len(s.Downloads)))
	for _, d := range s.Downloads {
		hash = hashUint64(hash, math.Float64bits(d.Progress))
		hash = hashUint64(hash, math.Float64bits(d.DownSpeed))
		hash = hashUint64(hash, math.Float64bits(d.UpSpeed))
		var flags uint64
		if d.Failed {
			flags |= 1
		}
		if d.Stopped {
			flags |= 2
		}
		hash = hashUint64(hash, flags)
	}
	return hash
}

type libraryProjection struct {
	ready          bool
	animeID        string
	watchRevision  uint64
	signature      uint64
	indices        []int
	rowDetails     []string
	completedCount int
	unwatchedCount int
	nextIndex      int
	hasNext        bool
}

func (s *State) libraryProjectionFor(animeID string) libraryProjection {
	cache := s.libraryCache
	if s.downloadQueueRevision != 0 {
		// Full projections and transfer completions also refresh watch summaries.
		if cache.ready && cache.animeID == animeID && cache.watchRevision == s.watchSummaryRevision {
			return cache
		}
	} else {
		sig := libraryDownloadsSignature(s, animeID)
		if cache.ready && cache.animeID == animeID && cache.signature == sig {
			return cache
		}
		cache.signature = sig
	}

	var indices []int
	if s.downloadBases != nil {
		indices = slices.Clone(s.downloadLookup.byAnime[animeID])
	} else {
		for i := range s.Downloads {
			if s.Downloads[i].AnimeID == animeID {
				indices = append(indices, i)
			}
		}
	}
	slices.SortStableFunc(indices, func(a, b int) int {
		ea, oka := episodeNumber(s.Downloads[a].Episode)
		eb, okb := episodeNumber(s.Downloads[b].Episode)
		switch {
		case oka && okb:
			return cmp.Compare(ea, eb)
		case oka:
			return -1
		case okb:
			return 1
		default:
			return 0
		}
	})

	episodeCounts := make(map[string]int, len(indices))
	completedCount, unwatchedCount := 0, 0
	bestResumeIdx := -1
	var bestResumeTime time.Time
	firstUnwatchedIdx := -1
	for _, index := range indices {
		d := s.Downloads[index]
		episodeCounts[episodeLabel(d.Episode)]++
		if d.isCompleted() {
			completedCount++
			if !d.Watched {
				unwatchedCount++
				if firstUnwatchedIdx < 0 {
					firstUnwatchedIdx = index
				}
			}
		}
		if d.hasResumePoint() {
			if bestResumeIdx < 0 || d.LastPlayedAt.After(bestResumeTime) {
				bestResumeIdx = index
				bestResumeTime = d.LastPlayedAt
			}
		}
	}

	versionCounts := make(map[string]int)
	versionLabels := make([]string, len(indices))
	for pos, index := range indices {
		d := s.Downloads[index]
		ep := episodeLabel(d.Episode)
		if d.Episode != "" && episodeCounts[ep] > 1 {
			label := versionLabel(core.ParseReleaseVersion(d.Title))
			versionLabels[pos] = label
			versionCounts[ep+"\x00"+label]++
		}
	}
	rowDetails := make([]string, len(indices))
	for pos, index := range indices {
		d := s.Downloads[index]
		detail := versionLabels[pos]
		if d.Episode == "" || !d.isCompleted() || versionCounts[episodeLabel(d.Episode)+"\x00"+detail] > 1 {
			detail = d.Title
		}
		rowDetails[pos] = detail
	}

	nextIndex, hasNext := -1, false
	if bestResumeIdx >= 0 {
		nextIndex, hasNext = bestResumeIdx, true
	} else if firstUnwatchedIdx >= 0 {
		nextIndex, hasNext = firstUnwatchedIdx, true
	}

	proj := libraryProjection{
		ready:          true,
		animeID:        animeID,
		watchRevision:  s.watchSummaryRevision,
		signature:      cache.signature,
		indices:        indices,
		rowDetails:     rowDetails,
		completedCount: completedCount,
		unwatchedCount: unwatchedCount,
		nextIndex:      nextIndex,
		hasNext:        hasNext,
	}
	s.libraryCache = proj
	return proj
}

func libraryDownloadsSignature(s *State, animeID string) uint64 {
	hash := hashString(resourceHashOffset, animeID)
	hash = hashUint64(hash, uint64(len(s.Downloads)))
	for i, d := range s.Downloads {
		if d.AnimeID != animeID {
			continue
		}
		hash = hashUint64(hash, uint64(i))
		hash = hashString(hash, d.ID)
		hash = hashString(hash, d.Title)
		hash = hashString(hash, d.Episode)
		hash = hashUint64(hash, math.Float64bits(d.Progress))
		hash = hashUint64(hash, math.Float64bits(d.WatchPosSec))
		hash = hashUint64(hash, uint64(d.LastPlayedAt.UnixNano()))
		var flags uint64
		if d.Failed {
			flags |= 1
		}
		if d.Watched {
			flags |= 2
		}
		hash = hashUint64(hash, flags)
	}
	return hash
}

type subscriptionStatsCache struct {
	ready         bool
	revision      uint64
	frame         uint64
	signature     uint64
	failedChecks  int
	followedAnime map[string]struct{}
}

func (s *State) invalidateSubscriptionStatsCache() {
	s.subscriptionRevision++
	s.subscriptionStatsCache = subscriptionStatsCache{}
}

func (s *State) subscriptionStatsSnapshot() subscriptionStatsCache {
	cache := s.subscriptionStatsCache
	if s.subscriptionRevision != 0 {
		if cache.ready && cache.revision == s.subscriptionRevision {
			return cache
		}
	} else {
		if s.viewFrame != 0 && cache.ready && cache.frame == s.viewFrame {
			return cache
		}
		sig := subscriptionStatsSignature(s)
		if cache.ready && cache.signature == sig {
			s.subscriptionStatsCache.frame = s.viewFrame
			return s.subscriptionStatsCache
		}
		cache.signature = sig
	}

	followed := make(map[string]struct{}, len(s.Subscriptions))
	failedChecks := 0
	for _, sub := range s.Subscriptions {
		followed[sub.AnimeID] = struct{}{}
		if sub.CheckFailed {
			failedChecks++
		}
	}
	cache = subscriptionStatsCache{
		ready:         true,
		revision:      s.subscriptionRevision,
		frame:         s.viewFrame,
		signature:     cache.signature,
		failedChecks:  failedChecks,
		followedAnime: followed,
	}
	s.subscriptionStatsCache = cache
	return cache
}

func subscriptionStatsSignature(s *State) uint64 {
	hash := resourceHashOffset
	hash = hashUint64(hash, uint64(len(s.Subscriptions)))
	for _, sub := range s.Subscriptions {
		hash = hashString(hash, sub.ID)
		hash = hashString(hash, sub.AnimeID)
		if sub.CheckFailed {
			hash = hashUint64(hash, 1)
		} else {
			hash = hashUint64(hash, 0)
		}
	}
	return hash
}

type browseCatalogCache struct {
	ready         bool
	revision      uint64
	signature     uint64
	normSignature uint64
	day           int
	search        string
	filtered      []Anime
	filteredIDs   []string
}

func (s *State) filteredCatalogSnapshot() ([]Anime, []string) {
	trimmed := strings.TrimSpace(s.Search)
	cache := s.browseCatalogCache
	var sig uint64
	useRevision := s.catalogContentRevision != 0 && len(s.catalogNormalizedTitles) == len(s.Catalog)
	if useRevision {
		if cache.ready && cache.revision == s.catalogContentRevision && cache.day == s.Day && cache.search == trimmed {
			return cache.filtered, cache.filteredIDs
		}
	} else {
		sig = browseCatalogSignature(s.Catalog)
		if cache.ready && cache.signature == sig && cache.day == s.Day && cache.search == trimmed {
			return cache.filtered, cache.filteredIDs
		}
		if len(s.catalogNormalizedTitles) != len(s.Catalog) || cache.normSignature != sig {
			norms := make([]string, len(s.Catalog))
			for i, a := range s.Catalog {
				norms[i] = normalize(a.Title)
			}
			s.catalogNormalizedTitles = norms
		}
	}

	query := normalize(trimmed)
	var filtered []Anime
	if s.Day < 0 && query == "" {
		filtered = s.Catalog
	} else {
		filtered = make([]Anime, 0, len(s.Catalog))
		for i, a := range s.Catalog {
			if s.Day >= 0 && a.Day != s.Day {
				continue
			}
			if query != "" && !strings.Contains(s.catalogNormalizedTitles[i], query) {
				continue
			}
			filtered = append(filtered, a)
		}
	}
	filteredIDs := make([]string, len(filtered))
	for i, a := range filtered {
		filteredIDs[i] = a.ID
	}
	next := browseCatalogCache{
		ready:         true,
		day:           s.Day,
		search:        trimmed,
		filtered:      filtered,
		filteredIDs:   filteredIDs,
		normSignature: sig,
	}
	if useRevision {
		next.revision = s.catalogContentRevision
	} else {
		next.signature = sig
	}
	s.browseCatalogCache = next
	return filtered, filteredIDs
}

func browseCatalogSignature(catalog []Anime) uint64 {
	hash := resourceHashOffset
	hash = hashUint64(hash, uint64(len(catalog)))
	for _, a := range catalog {
		hash = hashString(hash, a.ID)
		hash = hashString(hash, a.Title)
		hash = hashUint64(hash, uint64(a.Day))
	}
	return hash
}

func downloadQueueSignature(s *State) uint64 {
	const offset = uint64(14695981039346656037)
	const prime = uint64(1099511628211)
	hash := offset
	for _, d := range s.Downloads {
		hash = mixDownloadString(hash, d.ID, prime)
		hash = mixDownloadString(hash, d.AnimeID, prime)
		hash = mixDownloadString(hash, d.Title, prime)
		hash = mixDownloadString(hash, d.Episode, prime)
		hash = mixDownloadString(hash, d.Folder, prime)
		hash = mixDownloadString(hash, s.anime(d.AnimeID).Title, prime)
		for _, value := range []uint64{
			uint64(d.Bytes),
			uint64(d.CompletedBytes),
			uint64(d.MB),
			math.Float64bits(d.Progress),
			math.Float64bits(d.DownSpeed),
		} {
			hash ^= value
			hash *= prime
		}
		for _, value := range []bool{d.Paused, d.Failed, d.Stopped, d.Queued} {
			if value {
				hash ^= 1
			}
			hash *= prime
		}
	}
	return hash
}

func mixDownloadString(hash uint64, value string, prime uint64) uint64 {
	for i := 0; i < len(value); i++ {
		hash ^= uint64(value[i])
		hash *= prime
	}
	hash ^= uint64(len(value))
	return hash * prime
}
