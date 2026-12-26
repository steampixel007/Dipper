package main

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/steampixel007/Dipper/internal/source"
)

const (
	catalogSnapshotLimit = 8 << 20
	maxCachedSeasons     = 64
)

type catalogKey struct {
	Origin string
	Year   int
	Season string
}

type catalogSnapshot struct {
	Key  catalogKey
	Rows []source.Anime
}

type catalogCacheFile struct {
	Key     catalogKey        `json:"Key"`
	Rows    []source.Anime    `json:"Rows,omitempty"`
	Seasons []catalogSnapshot `json:"Seasons,omitempty"`
}

type catalogDisk struct {
	mu      sync.Mutex
	lastDir string
	seasons []catalogSnapshot
}

func readCatalogCache(dir string) (catalogCacheFile, bool) {
	var cache catalogCacheFile
	if dir == "" {
		return cache, false
	}
	file, err := os.Open(filepath.Join(dir, "catalog.json"))
	if err != nil {
		return cache, false
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, catalogSnapshotLimit+1))
	if err != nil || len(data) > catalogSnapshotLimit || json.Unmarshal(data, &cache) != nil {
		return catalogCacheFile{}, false
	}
	if len(cache.Seasons) == 0 && cache.Key.Origin != "" && cache.Rows != nil {
		cache.Seasons = []catalogSnapshot{{Key: cache.Key, Rows: cache.Rows}}
	}
	return cache, len(cache.Seasons) > 0
}

func readCatalogSnapshot(dir string, key catalogKey) (catalogSnapshot, bool) {
	if dir == "" || key.Origin == "" {
		return catalogSnapshot{}, false
	}
	cache, ok := readCatalogCache(dir)
	if !ok {
		return catalogSnapshot{}, false
	}
	for _, season := range cache.Seasons {
		if season.Key == key && season.Rows != nil {
			return season, true
		}
	}
	return catalogSnapshot{}, false
}

func readCachedCatalogSeasons(dir, origin string) []catalogSnapshot {
	cache, ok := readCatalogCache(dir)
	if !ok {
		return nil
	}
	out := make([]catalogSnapshot, 0, len(cache.Seasons))
	for _, season := range cache.Seasons {
		if season.Rows == nil {
			continue
		}
		if origin != "" && season.Key.Origin != origin {
			continue
		}
		out = append(out, season)
	}
	return out
}

func mergeCatalogSnapshots(existing []catalogSnapshot, snapshot catalogSnapshot) []catalogSnapshot {
	merged := make([]catalogSnapshot, 0, min(len(existing)+1, maxCachedSeasons))
	merged = append(merged, snapshot)
	for _, item := range existing {
		if item.Key == snapshot.Key || item.Key.Origin == "" || item.Rows == nil {
			continue
		}
		merged = append(merged, item)
		if len(merged) >= maxCachedSeasons {
			break
		}
	}
	return merged
}

func (disk *catalogDisk) write(ctx context.Context, dir string, snapshot catalogSnapshot) {
	if dir == "" || snapshot.Key.Origin == "" || ctx.Err() != nil {
		return
	}
	disk.mu.Lock()
	defer disk.mu.Unlock()
	var existing []catalogSnapshot
	if disk.lastDir == dir && disk.seasons != nil {
		existing = disk.seasons
	} else {
		removeStaleTemps(dir, ".catalog-", time.Hour)
		if cache, ok := readCatalogCache(dir); ok {
			existing = cache.Seasons
		}
	}
	merged := mergeCatalogSnapshots(existing, snapshot)
	payload := catalogCacheFile{
		Key:     snapshot.Key,
		Rows:    snapshot.Rows,
		Seasons: merged,
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return
	}
	for len(data) > catalogSnapshotLimit && len(payload.Seasons) > 1 {
		nextLen := len(payload.Seasons) * catalogSnapshotLimit / len(data)
		if nextLen >= len(payload.Seasons) {
			nextLen = len(payload.Seasons) - 1
		}
		if nextLen < 1 {
			nextLen = 1
		}
		payload.Seasons = payload.Seasons[:nextLen]
		data, err = json.Marshal(payload)
		if err != nil {
			return
		}
	}
	if len(data) > catalogSnapshotLimit {
		return
	}
	file, err := os.CreateTemp(dir, ".catalog-*")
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
		if os.Rename(file.Name(), filepath.Join(dir, "catalog.json")) == nil {
			disk.lastDir = dir
			disk.seasons = payload.Seasons
		}
	}
}
