package main

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/steampixel007/Dipper/internal/source"
)

const (
	searchCacheLimit      = 4 << 20
	searchCacheMaxEntries = 64
	searchCacheMaxRecent  = 8
	searchCacheTTL        = 24 * time.Hour
	searchCacheFilename   = "search-cache.json"
	searchCacheTempPrefix = ".search-cache-"
)

type searchCacheEntry struct {
	Origin    string         `json:"origin"`
	Query     string         `json:"query"`
	NormQuery string         `json:"normQuery"`
	UpdatedAt time.Time      `json:"updatedAt"`
	Rows      []source.Anime `json:"rows"`
}

type searchCacheFile struct {
	Recent  []string           `json:"recent,omitempty"`
	Entries []searchCacheEntry `json:"entries,omitempty"`
}

type searchCacheDisk struct {
	mu         sync.Mutex
	next       uint64
	writtenSeq uint64
}

func (disk *searchCacheDisk) nextSeq() uint64 {
	disk.mu.Lock()
	defer disk.mu.Unlock()
	disk.next++
	return disk.next
}

func readSearchCache(dir string) (searchCacheFile, bool) {
	var cache searchCacheFile
	if dir == "" {
		return cache, false
	}
	file, err := os.Open(filepath.Join(dir, searchCacheFilename))
	if err != nil {
		return cache, false
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, searchCacheLimit+1))
	if err != nil || len(data) > searchCacheLimit || json.Unmarshal(data, &cache) != nil {
		return searchCacheFile{}, false
	}
	return cache, true
}

func (c *searchCacheFile) lookup(origin, query string, now time.Time) (searchCacheEntry, bool) {
	norm := normalize(strings.TrimSpace(query))
	if norm == "" {
		return searchCacheEntry{}, false
	}
	for _, entry := range c.Entries {
		if entry.Origin != origin || entry.NormQuery != norm {
			continue
		}
		if !entry.UpdatedAt.IsZero() && now.Sub(entry.UpdatedAt) <= searchCacheTTL {
			return entry, true
		}
		return searchCacheEntry{}, false
	}
	return searchCacheEntry{}, false
}

func (c *searchCacheFile) recordQuery(query string) {
	trimmed := strings.TrimSpace(query)
	norm := normalize(trimmed)
	if norm == "" {
		return
	}
	next := make([]string, 0, min(len(c.Recent)+1, searchCacheMaxRecent))
	next = append(next, trimmed)
	for _, item := range c.Recent {
		if normalize(strings.TrimSpace(item)) == norm || strings.TrimSpace(item) == "" {
			continue
		}
		next = append(next, item)
		if len(next) >= searchCacheMaxRecent {
			break
		}
	}
	c.Recent = next
}

func (c *searchCacheFile) put(origin, query string, rows []source.Anime, now time.Time) {
	trimmed := strings.TrimSpace(query)
	norm := normalize(trimmed)
	if norm == "" {
		return
	}
	c.recordQuery(trimmed)
	copied := make([]source.Anime, len(rows))
	copy(copied, rows)
	entry := searchCacheEntry{
		Origin:    origin,
		Query:     trimmed,
		NormQuery: norm,
		UpdatedAt: now,
		Rows:      copied,
	}
	next := make([]searchCacheEntry, 0, min(len(c.Entries)+1, searchCacheMaxEntries))
	next = append(next, entry)
	for _, existing := range c.Entries {
		if existing.Origin == origin && existing.NormQuery == norm {
			continue
		}
		next = append(next, existing)
		if len(next) >= searchCacheMaxEntries {
			break
		}
	}
	c.Entries = next
}

func (c *searchCacheFile) clearRecent() {
	c.Recent = nil
}

func (c *searchCacheFile) clone() searchCacheFile {
	out := searchCacheFile{
		Recent:  append([]string(nil), c.Recent...),
		Entries: make([]searchCacheEntry, len(c.Entries)),
	}
	for i, entry := range c.Entries {
		entry.Rows = append([]source.Anime(nil), entry.Rows...)
		out.Entries[i] = entry
	}
	return out
}

func (disk *searchCacheDisk) write(ctx context.Context, dir string, cache searchCacheFile) {
	disk.writeSeq(ctx, dir, disk.nextSeq(), cache.clone())
}

func (disk *searchCacheDisk) writeSeq(ctx context.Context, dir string, seq uint64, payload searchCacheFile) {
	if dir == "" || ctx.Err() != nil {
		return
	}
	disk.mu.Lock()
	defer disk.mu.Unlock()
	if seq < disk.writtenSeq {
		return
	}
	removeStaleTemps(dir, searchCacheTempPrefix, time.Hour)
	data, err := json.Marshal(payload)
	if err != nil {
		return
	}
	for len(data) > searchCacheLimit && len(payload.Entries) > 1 {
		nextLen := len(payload.Entries) * searchCacheLimit / len(data)
		if nextLen >= len(payload.Entries) {
			nextLen = len(payload.Entries) - 1
		}
		if nextLen < 1 {
			nextLen = 1
		}
		payload.Entries = payload.Entries[:nextLen]
		data, err = json.Marshal(payload)
		if err != nil {
			return
		}
	}
	if len(data) > searchCacheLimit {
		return
	}
	file, err := os.CreateTemp(dir, searchCacheTempPrefix+"*")
	if err != nil {
		return
	}
	defer os.Remove(file.Name())
	_, err = file.Write(data)
	closeErr := file.Close()
	if err != nil || closeErr != nil {
		return
	}
	if ctx.Err() == nil {
		if os.Rename(file.Name(), filepath.Join(dir, searchCacheFilename)) == nil {
			disk.writtenSeq = seq
		}
	}
}
