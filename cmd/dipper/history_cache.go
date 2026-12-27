package main

import (
	"slices"
	"strings"
	"time"

	"github.com/steampixel007/Dipper/internal/source"
)

const (
	historyCacheLimit   = 12
	historyCacheMaxRows = 4096
	historyCacheTTL     = 30 * time.Minute
)

type historyKey struct {
	origin, animeID, groupID string
}

type cachedHistory struct {
	at      time.Time
	rows    []source.Resource
	preview groupPreviewEntry
}

func historyCacheKey(origin, animeID, groupID string) historyKey {
	return historyKey{origin: origin, animeID: animeID, groupID: groupID}
}

func (s *State) touchHistoryKey(key historyKey) {
	if i := slices.Index(s.historyCacheOrder, key); i >= 0 {
		s.historyCacheOrder = append(s.historyCacheOrder[:i], s.historyCacheOrder[i+1:]...)
	}
	s.historyCacheOrder = append(s.historyCacheOrder, key)
}

func (s *State) resetGroupHistoryPreview(key historyKey) {
	if key.origin != s.sourceOriginKey() || key.animeID != s.AnimeID {
		return
	}
	index := slices.Index(s.GroupIDs, key.groupID)
	if index < 0 {
		return
	}
	if cached, ok := s.detailCache[key.animeID]; ok && cached.origin == key.origin {
		for _, g := range cached.detail.Groups {
			if g.ID != key.groupID {
				continue
			}
			if g.Count >= 0 && len(g.Preview) == g.Count {
				return
			}
			if index < len(s.GroupCounts) {
				s.GroupCounts[index] = g.Count
			}
			if index < len(s.GroupPreviews) {
				s.GroupPreviews[index] = g.Preview
				s.invalidateGroupPreview(index)
			}
			return
		}
	}
	if index < len(s.GroupCounts) {
		s.GroupCounts[index] = -1
	}
	if index < len(s.GroupPreviews) {
		s.GroupPreviews[index] = nil
		s.invalidateGroupPreview(index)
	}
}

func (s *State) forgetHistory(origin, animeID, groupID string) {
	key := historyCacheKey(origin, animeID, groupID)
	_, existed := s.historyCache[key]
	delete(s.historyCache, key)
	if i := slices.Index(s.historyCacheOrder, key); i >= 0 {
		s.historyCacheOrder = append(s.historyCacheOrder[:i], s.historyCacheOrder[i+1:]...)
	}
	if existed {
		s.resetGroupHistoryPreview(key)
	}
}

func (s *State) cacheHistory(origin, animeID, groupID string, rows []source.Resource, preview groupPreviewEntry) bool {
	if origin == "" || animeID == "" || groupID == "" || origin != s.sourceOriginKey() || len(rows) > historyCacheMaxRows {
		return false
	}
	key := historyCacheKey(origin, animeID, groupID)
	if s.historyCache == nil {
		s.historyCache = make(map[historyKey]cachedHistory)
	}
	cloned := slices.Clone(rows)
	preview.historyHashes(cloned)
	if i := slices.Index(s.historyCacheOrder, key); i >= 0 {
		s.historyCacheOrder = append(s.historyCacheOrder[:i], s.historyCacheOrder[i+1:]...)
	}
	s.historyCache[key] = cachedHistory{at: time.Now(), rows: cloned, preview: preview}
	s.historyCacheOrder = append(s.historyCacheOrder, key)
	for len(s.historyCacheOrder) > historyCacheLimit {
		evicted := s.historyCacheOrder[0]
		s.historyCacheOrder = s.historyCacheOrder[1:]
		delete(s.historyCache, evicted)
		s.resetGroupHistoryPreview(evicted)
	}
	return true
}

func (s *State) peekCachedHistory(animeID, groupID string) (cachedHistory, bool) {
	if len(s.historyCache) == 0 {
		return cachedHistory{}, false
	}
	key := historyCacheKey(s.sourceOriginKey(), animeID, groupID)
	entry, ok := s.historyCache[key]
	if !ok {
		return cachedHistory{}, false
	}
	if time.Since(entry.at) > historyCacheTTL {
		s.forgetHistory(key.origin, key.animeID, key.groupID)
		return cachedHistory{}, false
	}
	return entry, true
}

func (s *State) cachedHistory(animeID, groupID string) (cachedHistory, bool) {
	entry, ok := s.peekCachedHistory(animeID, groupID)
	if !ok {
		return cachedHistory{}, false
	}
	s.touchHistoryKey(historyCacheKey(s.sourceOriginKey(), animeID, groupID))
	return entry, true
}

func rowsContainNewTitles(rows []source.Resource, newTitles map[string]bool) bool {
	if len(newTitles) == 0 {
		return true
	}
	present := make(map[string]bool, len(rows))
	for _, r := range rows {
		if norm := normalize(strings.TrimSpace(r.Title)); norm != "" {
			present[norm] = true
		}
	}
	for title := range newTitles {
		if title != "" && !present[title] {
			return false
		}
	}
	return true
}

func (s *State) cachedGroupMissingNewTitles(sub Subscription) bool {
	if len(sub.NewTitles) == 0 || sub.AnimeID == "" || sub.GroupID == "" {
		return false
	}
	if entry, ok := s.peekCachedHistory(sub.AnimeID, sub.GroupID); ok {
		return !rowsContainNewTitles(entry.rows, sub.NewTitles)
	}
	if cached, ok := s.detailCache[sub.AnimeID]; ok && cached.origin == s.sourceOriginKey() {
		for _, g := range cached.detail.Groups {
			if g.ID == sub.GroupID && g.Count >= 0 && len(g.Preview) == g.Count {
				return !rowsContainNewTitles(g.Preview, sub.NewTitles)
			}
		}
	}
	return false
}
