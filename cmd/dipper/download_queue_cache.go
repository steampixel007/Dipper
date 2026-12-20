package main

import (
	"cmp"
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"strings"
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
	summary      string
	folder       string
	sharedFolder string
	bytes        int64
	done         int64
	unknown      int
	overflow     bool
}

type downloadQueueCache struct {
	signature      uint64
	revision       uint64
	query          string
	filter         DownloadFilter
	visible        []int
	ids            []string
	stateCounts    map[DownloadFilter]int
	pausableGroups map[string]bool
	groups         []downloadQueueGroup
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
			return cache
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
		pausableGroups: make(map[string]bool),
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
		state := downloadState(d)
		cache.stateCounts[state]++
		if downloadCanPause(state) {
			cache.active++
			cache.pausableGroups[d.AnimeID] = true
		}
		if !d.Failed && (d.Paused || d.Stopped && d.Progress < 1) {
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

	byAnime := map[string]int{}
	for _, index := range cache.visible {
		d := s.Downloads[index]
		groupIndex, ok := byAnime[d.AnimeID]
		if !ok {
			groupIndex = len(cache.groups)
			byAnime[d.AnimeID] = groupIndex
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
		group.bytes, group.done, group.unknown, group.overflow = s.downloadGroupSizes(group.indices)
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
		if eta := s.downloadGroupETA(group.indices); eta != "" {
			parts = append(parts, eta)
		}
		group.summary = strings.Join(parts, "，")
	}
	s.downloadQueueCache = cache
	return cache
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
	s.downloadQueueRevision++
	s.downloadQueueCache = downloadQueueCache{}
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
