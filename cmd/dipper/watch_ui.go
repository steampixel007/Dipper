package main

import (
	"context"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/steampixel007/Dipper/internal/core"
	"github.com/steampixel007/Dipper/internal/player"
)

var watchText = struct {
	sectionTitle        string
	modeLabel           string
	modeAuto            string
	modeMPV             string
	modeSystem          string
	pathLabel           string
	pathPlaceholder     string
	choosePlayer        string
	savePath            string
	clearPath           string
	pathSaved           string
	pathInvalid         string
	detectedAuto        string
	detectedCustom      string
	detectedNone        string
	systemActive        string
	unwatchedTag        string
	watchedTag          string
	caughtUp            string
	watchEpisode        string
	continueEpisode     string
	continueEpisodeAt   string
	play                string
	continuePlay        string
	replay              string
	playFromStart       string
	markWatched         string
	markUnwatched       string
	markWatchedUpTo     string
	markAllWatched      string
	filterAll           string
	filterUnwatched     string
	unwatchedEmpty      string
	unwatchedEmptyClear string
	openedMPV           string
	resumedMPV          string
	openedDefault       string
	markedWatched       string
	markedUnwatched     string
	markedAllWatched    string
}{
	sectionTitle:        "播放与续播",
	modeLabel:           "播放方式",
	modeAuto:            "自动（优先 mpv）",
	modeMPV:             "指定 mpv / IINA",
	modeSystem:          "系统默认播放器",
	pathLabel:           "播放器路径（可选）",
	pathPlaceholder:     "留空则自动查找本机 mpv / IINA",
	choosePlayer:        "选择程序",
	savePath:            "保存路径",
	clearPath:           "清除",
	pathSaved:           "播放器设置已保存。",
	pathInvalid:         "未在该路径找到可用的播放器程序，请重新选择或切回系统默认播放器。",
	detectedAuto:        "已自动检测到 %s（%s），支持秒级续播与看完自动标已看。",
	detectedCustom:      "将使用 %s（%s），支持秒级续播与看完自动标已看。",
	detectedNone:        "未检测到本机 mpv / IINA，将使用系统默认播放器（按集记录已看进度）。",
	systemActive:        "当前使用系统默认播放器，点击播放将自动按集记录已看状态。",
	unwatchedTag:        "未看",
	watchedTag:          "已看",
	caughtUp:            "已追平",
	watchEpisode:        "观看 %s",
	continueEpisode:     "继续观看 %s",
	continueEpisodeAt:   "继续观看 %s · %s",
	play:                "播放",
	continuePlay:        "继续播放",
	replay:              "重播",
	playFromStart:       "从头播放",
	markWatched:         "标为已看",
	markUnwatched:       "标为未看",
	markWatchedUpTo:     "标记至此已看",
	markAllWatched:      "全部标为已看",
	filterAll:           "全部",
	filterUnwatched:     "待看",
	unwatchedEmpty:      "所有已下载剧集都已追平",
	unwatchedEmptyClear: "查看全部追番",
	openedMPV:           "已用播放器打开（支持自动记录播放位置）",
	resumedMPV:          "已从 %s 继续播放",
	openedDefault:       "已打开播放器",
	markedWatched:       "已标为已看",
	markedUnwatched:     "已标为未看",
	markedAllWatched:    "已全部标为已看",
}

func watchFileLookupKey(taskHash, fileKey string) string {
	return strings.ToLower(strings.TrimSpace(taskHash)) + "|" + strings.TrimSpace(filepath.ToSlash(fileKey))
}

func watchRelativeFileKey(folder, fullPath string) string {
	if folder != "" && fullPath != "" {
		if rel, err := filepath.Rel(folder, fullPath); err == nil && rel != "." && !strings.HasPrefix(rel, "..") {
			return filepath.ToSlash(rel)
		}
	}
	return filepath.Base(fullPath)
}

func formatPlaybackClock(seconds float64) string {
	if math.IsNaN(seconds) || math.IsInf(seconds, 0) || seconds <= 0 {
		return "0:00"
	}
	total := int(math.Round(seconds))
	hours := total / 3600
	minutes := (total % 3600) / 60
	secs := total % 60
	if hours > 0 {
		return fmt.Sprintf("%d:%02d:%02d", hours, minutes, secs)
	}
	return fmt.Sprintf("%d:%02d", minutes, secs)
}

func (d Download) isCompleted() bool {
	return d.Progress >= 1 && !d.Failed
}

func (d Download) hasResumePoint() bool {
	return d.isCompleted() && !d.Watched && d.WatchPosSec >= player.MinResumeSec
}

func (d Download) watchFraction() float64 {
	if d.WatchDurSec <= 0 || d.WatchPosSec <= 0 {
		return 0
	}
	f := d.WatchPosSec / d.WatchDurSec
	if f < 0 {
		return 0
	}
	if f > 1 {
		return 1
	}
	return f
}

type playerDetectCache struct {
	ready    bool
	mode     string
	path     string
	fnPtr    uintptr
	detected player.Detected
}

func (s *State) invalidatePlayerDetectCache() {
	s.playerDetectCache = playerDetectCache{}
}

func (s *State) detectPlayer() player.Detected {
	if s.DetectPlayer == nil {
		return player.Detected{}
	}
	mode := player.NormalizeMode(s.PlayerMode)
	path := strings.TrimSpace(s.PlayerPath)
	fnPtr := reflect.ValueOf(s.DetectPlayer).Pointer()
	if s.playerDetectCache.ready &&
		s.playerDetectCache.mode == mode &&
		s.playerDetectCache.path == path &&
		s.playerDetectCache.fnPtr == fnPtr {
		return s.playerDetectCache.detected
	}
	detected := s.DetectPlayer(s.PlayerMode, s.PlayerPath)
	s.playerDetectCache = playerDetectCache{
		ready:    true,
		mode:     mode,
		path:     path,
		fnPtr:    fnPtr,
		detected: detected,
	}
	return detected
}

func (s *State) playerLauncher() func(player.Detected, player.LaunchOptions) (*player.Session, error) {
	if s.LaunchPlayer != nil {
		return s.LaunchPlayer
	}
	if s.PlayerManager == nil {
		s.PlayerManager = player.NewManager()
	}
	manager, ctx := s.PlayerManager, s.Ctx
	return func(target player.Detected, opts player.LaunchOptions) (*player.Session, error) {
		return manager.Launch(ctx, target, opts)
	}
}

func (s *State) flushActivePlayers() {
	if s.PlayerManager != nil {
		s.PlayerManager.FlushAll()
	}
}

func (s *State) recordWatchProgress(taskHash, folder, fileKey string, pos, dur float64, watched bool) {
	hash := strings.ToLower(strings.TrimSpace(taskHash))
	key := strings.TrimSpace(filepath.ToSlash(fileKey))
	mirrorTask := key != "" && s.shouldMirrorToTask(hash, folder, key)
	if s.Core != nil {
		ctx := s.Ctx
		if ctx == nil {
			ctx = context.Background()
		}
		_ = s.Core.RecordWatchProgress(ctx, hash, key, pos, dur, watched)
		if mirrorTask {
			_ = s.Core.RecordWatchProgress(ctx, hash, "", pos, dur, watched)
		}
		s.refreshState()
		return
	}
	s.Update(func() {
		now := time.Now()
		s.applyInMemoryWatch(hash, key, pos, dur, watched, now)
		if mirrorTask {
			s.applyInMemoryWatch(hash, "", pos, dur, watched, now)
		}
		s.recomputeWatchSummaries()
	})
}

func (s *State) primaryFileKey(hash, folder string) string {
	if s.Engine == nil {
		return ""
	}
	files, err := s.Engine.PlayableFiles(hash)
	if err != nil {
		return ""
	}
	return primaryVideoKey(folder, files)
}

func primaryVideoKey(folder string, files []string) string {
	var first string
	for _, f := range files {
		if !isPlayableMedia(f) {
			continue
		}
		if first != "" {
			return watchRelativeFileKey(folder, first)
		}
		first = f
	}
	return ""
}

func (s *State) shouldMirrorToTask(hash, folder, fileKey string) bool {
	if s.Engine == nil {
		return false
	}
	files, err := s.Engine.PlayableFiles(hash)
	if err != nil {
		return false
	}
	var playable []string
	for _, f := range files {
		if isPlayableMedia(f) {
			playable = append(playable, f)
		}
	}
	if len(playable) <= 1 {
		return true
	}
	return watchRelativeFileKey(folder, playable[0]) == fileKey
}

func (s *State) watchSnapshotForTask(taskHash string) map[string]core.WatchRecord {
	prefix := strings.ToLower(strings.TrimSpace(taskHash)) + "|"
	snap := make(map[string]core.WatchRecord)
	for k, rec := range s.WatchByFile {
		if strings.HasPrefix(k, prefix) {
			snap[strings.TrimPrefix(k, prefix)] = rec
		}
	}
	return snap
}

func (s *State) singlePlayableForTask(taskHash string) bool {
	if s.FilesOpen && strings.EqualFold(s.FilesID, taskHash) && len(s.Files) > 0 {
		count := 0
		for _, f := range s.Files {
			if isPlayableMedia(f.Path) {
				count++
			}
		}
		return count <= 1
	}
	if s.Engine != nil {
		return s.isSinglePlayableTask(taskHash)
	}
	return true
}

func (s *State) watchRecordForFile(taskHash, folder, path string, singlePlayable bool) (core.WatchRecord, bool) {
	relKey := watchRelativeFileKey(folder, path)
	if singlePlayable {
		if rec, ok := s.WatchByFile[watchFileLookupKey(taskHash, "")]; ok {
			return rec, true
		}
		if idx, ok := s.downloadByHashIndex(taskHash); ok {
			d := s.Downloads[idx]
			if d.Watched || d.WatchPosSec > 0 || d.WatchDurSec > 0 {
				return core.WatchRecord{
					TaskHash:     strings.ToLower(strings.TrimSpace(taskHash)),
					PositionSec:  d.WatchPosSec,
					DurationSec:  d.WatchDurSec,
					Watched:      d.Watched,
					LastPlayedAt: d.LastPlayedAt,
					CompletedAt:  d.CompletedAt,
				}, true
			}
		}
		if rec, ok := s.WatchByFile[watchFileLookupKey(taskHash, relKey)]; ok {
			return rec, true
		}
		return core.WatchRecord{}, false
	}
	rec, ok := s.WatchByFile[watchFileLookupKey(taskHash, relKey)]
	return rec, ok
}

func (s *State) downloadByHashIndex(taskHash string) (int, bool) {
	if s.downloadLookup.byHash != nil {
		if idx, ok := s.downloadLookup.byHash[taskHash]; ok && idx >= 0 && idx < len(s.Downloads) {
			return idx, true
		}
		lower := strings.ToLower(taskHash)
		if lower != taskHash {
			if idx, ok := s.downloadLookup.byHash[lower]; ok && idx >= 0 && idx < len(s.Downloads) {
				return idx, true
			}
		}
		return -1, false
	}
	for i, d := range s.Downloads {
		if strings.EqualFold(d.ID, taskHash) {
			return i, true
		}
	}
	return -1, false
}

func (s *State) isSinglePlayableTask(hash string) bool {
	if s.Engine == nil {
		return false
	}
	files, err := s.Engine.PlayableFiles(hash)
	if err != nil {
		return false
	}
	count := 0
	for _, f := range files {
		if isPlayableMedia(f) {
			count++
		}
	}
	return count <= 1
}

func (s *State) applyInMemoryWatch(hash, fileKey string, pos, dur float64, watched bool, now time.Time) {
	if s.WatchByFile == nil {
		s.WatchByFile = map[string]core.WatchRecord{}
	}
	lookup := watchFileLookupKey(hash, fileKey)
	rec := s.WatchByFile[lookup]
	rec.TaskHash = hash
	rec.FileKey = fileKey
	rec.LastPlayedAt = now
	if dur > 0 {
		rec.DurationSec = dur
	}
	if watched {
		rec.Watched = true
		rec.WatchedAt = now
		rec.PositionSec = 0
	} else if !rec.Watched {
		rec.PositionSec = pos
	}
	s.WatchByFile[lookup] = rec
	if fileKey == "" {
		for i := range s.Downloads {
			if strings.EqualFold(s.Downloads[i].ID, hash) {
				s.Downloads[i].Watched = rec.Watched
				s.Downloads[i].WatchPosSec = rec.PositionSec
				s.Downloads[i].WatchDurSec = rec.DurationSec
				s.Downloads[i].LastPlayedAt = rec.LastPlayedAt
			}
		}
	}
}

func (s *State) recomputeWatchSummaries() {
	s.recomputeWatchSummariesFor(nil)
}

func (s *State) recomputeWatchSummariesFor(changed map[string]bool) {
	summaries := s.watchSummaryCache
	if changed == nil || !s.watchSummaryCacheReady || s.watchSummaryCacheRevision != s.watchSummaryRevision || s.downloadLookup.byAnime == nil {
		changed = nil
		summaries = s.collectWatchSummaries()
	} else {
		for id := range changed {
			if _, followed := summaries[id]; !followed {
				continue
			}
			summary := animeWatchSummary{lastWatchedNum: -1}
			for _, index := range s.downloadLookup.byAnime[id] {
				summary.add(s.Downloads[index])
			}
			summaries[id] = summary
		}
	}
	for i := range s.Subscriptions {
		sub := &s.Subscriptions[i]
		if changed != nil && !changed[sub.AnimeID] {
			continue
		}
		summary := summaries[sub.AnimeID]
		sub.Unwatched = summary.unwatched
		sub.LastCompletedAt = summary.lastCompletedAt
		sub.LastWatchedEpisode = summary.lastWatched
	}
	s.watchSummaryRevision++
	s.watchSummaryCache = summaries
	s.watchSummaryTotalUnwatched = 0
	for _, summary := range summaries {
		s.watchSummaryTotalUnwatched += summary.unwatched
	}
	s.watchSummaryCacheRevision = s.watchSummaryRevision
	s.watchSummaryCacheReady = true
}

func (s *State) collectWatchSummaries() watchSummaries {
	summaries := make(watchSummaries, len(s.Subscriptions))
	for _, sub := range s.Subscriptions {
		summaries[sub.AnimeID] = animeWatchSummary{lastWatchedNum: -1}
	}
	for _, d := range s.Downloads {
		if summary, followed := summaries[d.AnimeID]; followed {
			summary.add(d)
			summaries[d.AnimeID] = summary
		}
	}
	return summaries
}

func (summary *animeWatchSummary) add(d Download) {
	if !d.isCompleted() {
		return
	}
	summary.completed++
	if d.Watched {
		if d.Episode != "" {
			if num, ok := episodeNumber(d.Episode); ok {
				if summary.lastWatched == "" || num > summary.lastWatchedNum {
					summary.lastWatchedNum = num
					summary.lastWatched = d.Episode
				}
			} else if summary.lastWatched == "" {
				summary.lastWatched = d.Episode
			}
		}
	} else {
		summary.unwatched++
		if d.CompletedAt.After(summary.lastCompletedAt) {
			summary.lastCompletedAt = d.CompletedAt
		}
	}
}

type playbackTarget struct {
	taskHash       string
	folder         string
	fileKey        string
	relKey         string
	singlePlayable bool
	isPrimary      bool
}

type playbackSnapshotItem struct {
	id          string
	folder      string
	watched     bool
	watchPosSec float64
	watchDurSec float64
}

type playbackSnapshot struct {
	items       []playbackSnapshotItem
	watchByFile map[string]core.WatchRecord
	dialogFiles []string
}

func (s *State) snapshotPlaybackGroup(animeID, currentID, currentFolder string) playbackSnapshot {
	snap := playbackSnapshot{}
	added := make(map[string]bool)
	addDownload := func(d Download) {
		norm := strings.ToLower(strings.TrimSpace(d.ID))
		if norm == "" || added[norm] {
			return
		}
		added[norm] = true
		snap.items = append(snap.items, playbackSnapshotItem{
			id:          d.ID,
			folder:      d.Folder,
			watched:     d.Watched,
			watchPosSec: d.WatchPosSec,
			watchDurSec: d.WatchDurSec,
		})
	}
	if animeID != "" {
		for _, idx := range s.libraryEpisodes(animeID) {
			d := s.Downloads[idx]
			if d.isCompleted() || strings.EqualFold(d.ID, currentID) {
				addDownload(d)
			}
		}
	}
	if currentID != "" && !added[strings.ToLower(strings.TrimSpace(currentID))] {
		if idx, ok := s.downloadByHashIndex(currentID); ok {
			addDownload(s.Downloads[idx])
		} else {
			addDownload(Download{ID: currentID, Folder: currentFolder})
		}
	}
	snap.watchByFile = make(map[string]core.WatchRecord, len(snap.items)*2)
	if len(added) > 0 && len(s.WatchByFile) > 0 {
		for k, rec := range s.WatchByFile {
			hashKey := k
			if sep := strings.IndexByte(k, '|'); sep >= 0 {
				hashKey = k[:sep]
			}
			if added[hashKey] {
				snap.watchByFile[k] = rec
			}
		}
	}
	for _, item := range snap.items {
		if item.watched || item.watchPosSec > 0 || item.watchDurSec > 0 {
			k := watchFileLookupKey(item.id, "")
			if _, ok := snap.watchByFile[k]; !ok {
				norm := strings.ToLower(strings.TrimSpace(item.id))
				var lastPlayed, completedAt time.Time
				if idx, ok := s.downloadByHashIndex(item.id); ok {
					lastPlayed = s.Downloads[idx].LastPlayedAt
					completedAt = s.Downloads[idx].CompletedAt
				}
				snap.watchByFile[k] = core.WatchRecord{
					TaskHash:     norm,
					PositionSec:  item.watchPosSec,
					DurationSec:  item.watchDurSec,
					Watched:      item.watched,
					LastPlayedAt: lastPlayed,
					CompletedAt:  completedAt,
				}
			}
		}
	}
	if s.FilesOpen && strings.EqualFold(s.FilesID, currentID) && len(s.Files) > 0 {
		for _, f := range s.Files {
			if isPlayableMedia(f.Path) {
				snap.dialogFiles = append(snap.dialogFiles, f.Path)
			}
		}
	}
	return snap
}

type playbackRouter struct {
	state      *State
	primary    playbackTarget
	mu         sync.Mutex
	targets    map[string]playbackTarget
	watchCache map[string]core.WatchRecord
}

func canonicalDirContains(dir, file string) bool {
	dirKey := player.CanonicalPathKey(dir)
	fileKey := player.CanonicalPathKey(file)
	if dirKey == "" || fileKey == "" {
		return false
	}
	dirKey = strings.TrimRight(dirKey, "/")
	return fileKey == dirKey || strings.HasPrefix(fileKey, dirKey+"/")
}

type playableBatchEngine interface {
	PlayableFilesBatch([]string) ([][]string, []error)
}

func (s *State) buildPlaybackRouter(snap playbackSnapshot, primaryPath string, primary playbackTarget, primaryPlayable []string) (*playbackRouter, []string) {
	router := &playbackRouter{
		state:      s,
		primary:    primary,
		targets:    make(map[string]playbackTarget),
		watchCache: snap.watchByFile,
	}
	primaryKey := player.CanonicalPathKey(primaryPath)
	if primaryKey != "" {
		router.targets[primaryKey] = primary
	}

	var playlist []string
	seenPlaylist := make(map[string]bool)
	addPlaylistPath := func(path string) {
		key := player.CanonicalPathKey(path)
		if key == "" || seenPlaylist[key] {
			return
		}
		seenPlaylist[key] = true
		playlist = append(playlist, path)
	}
	var batchPaths [][]string
	var batchErrs []error
	batchIndices := make(map[string]int)
	if batch, ok := s.Engine.(playableBatchEngine); ok {
		var ids []string
		for _, item := range snap.items {
			if strings.EqualFold(item.id, primary.taskHash) && len(primaryPlayable) > 0 {
				continue
			}
			batchIndices[item.id] = len(ids)
			ids = append(ids, item.id)
		}
		if len(ids) > 0 {
			batchPaths, batchErrs = batch.PlayableFilesBatch(ids)
		}
	}

	for _, item := range snap.items {
		var files []string
		if strings.EqualFold(item.id, primary.taskHash) && len(primaryPlayable) > 0 {
			files = primaryPlayable
		} else if index, ok := batchIndices[item.id]; ok {
			if index >= len(batchPaths) || index >= len(batchErrs) || batchErrs[index] != nil {
				continue
			}
			for _, f := range batchPaths[index] {
				if isPlayableMedia(f) {
					files = append(files, f)
				}
			}
		} else if s.Engine != nil {
			raw, err := s.Engine.PlayableFiles(item.id)
			if err != nil {
				continue
			}
			for _, f := range raw {
				if isPlayableMedia(f) {
					files = append(files, f)
				}
			}
		} else if strings.EqualFold(item.id, primary.taskHash) && len(snap.dialogFiles) > 0 {
			files = snap.dialogFiles
		}
		if len(files) == 0 {
			continue
		}
		single := len(files) <= 1
		for i, f := range files {
			key := player.CanonicalPathKey(f)
			if key == "" {
				continue
			}
			relKey := watchRelativeFileKey(item.folder, f)
			fileKey := relKey
			if single {
				fileKey = ""
			}
			if _, exists := router.targets[key]; !exists {
				router.targets[key] = playbackTarget{
					taskHash:       item.id,
					folder:         item.folder,
					fileKey:        fileKey,
					relKey:         relKey,
					singlePlayable: single,
					isPrimary:      i == 0,
				}
			}
			addPlaylistPath(f)
		}
	}
	if primaryPath != "" {
		addPlaylistPath(primaryPath)
	}
	return router, playlist
}

func (r *playbackRouter) resolveTarget(filePath string) (playbackTarget, bool) {
	if strings.TrimSpace(filePath) == "" {
		if r.primary.taskHash == "" {
			return playbackTarget{}, false
		}
		return r.primary, true
	}
	key := player.CanonicalPathKey(filePath)
	if key == "" {
		return playbackTarget{}, false
	}
	r.mu.Lock()
	t, ok := r.targets[key]
	r.mu.Unlock()
	if ok {
		return t, true
	}
	if r.state.Core == nil || r.state.Engine == nil {
		return playbackTarget{}, false
	}
	tasks, err := r.state.Core.ListTasks()
	if err != nil {
		return playbackTarget{}, false
	}
	for _, rec := range tasks {
		if rec.Task.Directory == "" || !canonicalDirContains(rec.Task.Directory, filePath) {
			continue
		}
		files, err := r.state.Engine.PlayableFiles(rec.Task.Hash)
		if err != nil {
			continue
		}
		var playable []string
		for _, f := range files {
			if isPlayableMedia(f) {
				playable = append(playable, f)
			}
		}
		single := len(playable) <= 1
		for i, f := range playable {
			if player.CanonicalPathKey(f) != key {
				continue
			}
			relKey := watchRelativeFileKey(rec.Task.Directory, f)
			fileKey := relKey
			if single {
				fileKey = ""
			}
			found := playbackTarget{
				taskHash:       rec.Task.Hash,
				folder:         rec.Task.Directory,
				fileKey:        fileKey,
				relKey:         relKey,
				singlePlayable: single,
				isPrimary:      i == 0,
			}
			r.mu.Lock()
			r.targets[key] = found
			r.mu.Unlock()
			return found, true
		}
	}
	return playbackTarget{}, false
}

func lookupWatchResume(records map[string]core.WatchRecord, t playbackTarget) float64 {
	var rec core.WatchRecord
	var ok bool
	if t.singlePlayable {
		rec, ok = records[watchFileLookupKey(t.taskHash, "")]
		if !ok && t.relKey != "" {
			rec, ok = records[watchFileLookupKey(t.taskHash, t.relKey)]
		}
	} else {
		rec, ok = records[watchFileLookupKey(t.taskHash, t.fileKey)]
		if !ok && t.isPrimary {
			rec, ok = records[watchFileLookupKey(t.taskHash, "")]
		}
	}
	if !ok || rec.Watched || rec.PositionSec < player.MinResumeSec {
		return 0
	}
	return rec.PositionSec
}

func (r *playbackRouter) resumeForFile(filePath string) float64 {
	t, ok := r.resolveTarget(filePath)
	if !ok {
		return 0
	}
	if r.state.Core != nil {
		watch, err := r.state.Core.WatchRecordsForTask(context.Background(), t.taskHash)
		if err == nil {
			records := make(map[string]core.WatchRecord, len(watch))
			for _, w := range watch {
				records[watchFileLookupKey(w.TaskHash, w.FileKey)] = w
			}
			return lookupWatchResume(records, t)
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return lookupWatchResume(r.watchCache, t)
}

func (r *playbackRouter) updateCache(t playbackTarget, p player.Progress) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.watchCache == nil {
		r.watchCache = make(map[string]core.WatchRecord)
	}
	apply := func(fileKey string) {
		k := watchFileLookupKey(t.taskHash, fileKey)
		rec := r.watchCache[k]
		rec.TaskHash = strings.ToLower(strings.TrimSpace(t.taskHash))
		rec.FileKey = strings.TrimSpace(filepath.ToSlash(fileKey))
		if p.DurationSec > 0 {
			rec.DurationSec = p.DurationSec
		}
		if p.Watched {
			rec.Watched = true
			rec.PositionSec = 0
		} else if !rec.Watched {
			rec.PositionSec = p.PositionSec
		}
		r.watchCache[k] = rec
	}
	apply(t.fileKey)
	if t.fileKey != "" && t.isPrimary {
		apply("")
	}
}

func (r *playbackRouter) onProgress(p player.Progress) {
	t, ok := r.resolveTarget(p.FilePath)
	if !ok {
		return
	}
	r.updateCache(t, p)
	r.state.recordWatchProgress(t.taskHash, t.folder, t.fileKey, p.PositionSec, p.DurationSec, p.Watched)
}

func (s *State) playDownload(index int) {
	s.playDownloadWithOptions(index, false)
}

func (s *State) playDownloadFromStart(index int) {
	s.playDownloadWithOptions(index, true)
}

func (s *State) playDownloadWithOptions(index int, fromStart bool) {
	if s.Engine == nil || index < 0 || index >= len(s.Downloads) {
		return
	}
	d := s.Downloads[index]
	if s.taskBusy(d.ID) {
		return
	}
	playFile := s.PlayFile
	watchSnap := s.watchSnapshotForTask(d.ID)
	groupSnap := s.snapshotPlaybackGroup(d.AnimeID, d.ID, d.Folder)
	target := s.detectPlayer()
	launch := s.playerLauncher()
	notice := watchText.openedDefault
	if target.Kind != player.KindNone {
		notice = watchText.openedMPV
	}
	s.runTaskAction(d.ID, playAction, "打开中", func() error {
		files, err := s.Engine.PlayableFiles(d.ID)
		if err != nil {
			return err
		}
		var playable []string
		for _, path := range files {
			if isPlayableMedia(path) {
				playable = append(playable, path)
			}
		}
		if len(playable) == 0 {
			return errors.New("未找到可播放的文件")
		}
		videoPath := playable[0]
		single := len(playable) <= 1
		relKey := watchRelativeFileKey(d.Folder, videoPath)
		writeKey := ""
		if !single {
			writeKey = relKey
		}
		resumeSec := 0.0
		if !fromStart && !d.Watched {
			if writeKey != "" {
				if rec, ok := watchSnap[writeKey]; ok {
					if !rec.Watched && rec.PositionSec >= player.MinResumeSec {
						resumeSec = rec.PositionSec
					}
				} else if d.hasResumePoint() {
					resumeSec = d.WatchPosSec
				}
			} else if d.hasResumePoint() {
				resumeSec = d.WatchPosSec
			}
		}
		if target.Kind != player.KindNone {
			primary := playbackTarget{
				taskHash:       d.ID,
				folder:         d.Folder,
				fileKey:        writeKey,
				relKey:         relKey,
				singlePlayable: single,
				isPrimary:      true,
			}
			router, playlist := s.buildPlaybackRouter(groupSnap, videoPath, primary, playable)
			_, err := launch(target, player.LaunchOptions{
				FilePath:      videoPath,
				ResumeSec:     resumeSec,
				Playlist:      playlist,
				ResumeForFile: router.resumeForFile,
				OnProgress:    router.onProgress,
			})
			return err
		}
		if playFile == nil {
			return errors.New("未配置播放器")
		}
		if err := playFile(videoPath); err != nil {
			return err
		}
		s.recordWatchProgress(d.ID, d.Folder, writeKey, 0, d.WatchDurSec, true)
		return nil
	}, notice)
}

func watchRecordFromSnapshot(watchByFile map[string]core.WatchRecord, taskHash, relKey string, singlePlayable bool) (core.WatchRecord, bool) {
	if singlePlayable {
		if rec, ok := watchByFile[watchFileLookupKey(taskHash, "")]; ok {
			return rec, true
		}
		if rec, ok := watchByFile[watchFileLookupKey(taskHash, relKey)]; ok {
			return rec, true
		}
		return core.WatchRecord{}, false
	}
	rec, ok := watchByFile[watchFileLookupKey(taskHash, relKey)]
	return rec, ok
}

func (s *State) playFileFromDialog(taskHash, folder, path string, fromStart bool) {
	if s.taskBusy(taskHash) {
		return
	}
	target := s.detectPlayer()
	launch := s.playerLauncher()
	if target.Kind == player.KindNone && s.PlayFile == nil {
		return
	}
	animeID := ""
	if idx, ok := s.downloadByHashIndex(taskHash); ok {
		animeID = s.Downloads[idx].AnimeID
	}
	groupSnap := s.snapshotPlaybackGroup(animeID, taskHash, folder)
	relKey := watchRelativeFileKey(folder, path)
	revision := s.filesRevision
	playFile := s.PlayFile
	notice := watchText.openedDefault
	if target.Kind != player.KindNone {
		notice = watchText.openedMPV
	}
	s.runTaskAction(taskHash, playAction, "打开中", func() error {
		var playable []string
		if len(groupSnap.dialogFiles) > 0 {
			playable = groupSnap.dialogFiles
		} else if s.Engine != nil && taskHash != "" {
			if files, err := s.Engine.PlayableFiles(taskHash); err == nil {
				for _, f := range files {
					if isPlayableMedia(f) {
						playable = append(playable, f)
					}
				}
			}
		}
		single := len(playable) <= 1
		writeKey := relKey
		if single {
			writeKey = ""
		}
		isPrimary := single || (len(playable) > 1 && watchRelativeFileKey(folder, playable[0]) == writeKey)
		if target.Kind != player.KindNone {
			resumeSec := 0.0
			if !fromStart {
				if rec, ok := watchRecordFromSnapshot(groupSnap.watchByFile, taskHash, relKey, single); ok && !rec.Watched && rec.PositionSec >= player.MinResumeSec {
					resumeSec = rec.PositionSec
				}
			}
			primary := playbackTarget{
				taskHash:       taskHash,
				folder:         folder,
				fileKey:        writeKey,
				relKey:         relKey,
				singlePlayable: single,
				isPrimary:      isPrimary,
			}
			router, playlist := s.buildPlaybackRouter(groupSnap, path, primary, playable)
			if _, err := launch(target, player.LaunchOptions{
				FilePath:      path,
				ResumeSec:     resumeSec,
				Playlist:      playlist,
				ResumeForFile: router.resumeForFile,
				OnProgress:    router.onProgress,
			}); err != nil {
				s.Update(func() {
					if s.FilesOpen && s.filesRevision == revision && s.FilesID == taskHash && s.FilesError == "" {
						s.FilesError = err.Error()
					}
				})
				return err
			}
			return nil
		}
		if err := playFile(path); err != nil {
			s.Update(func() {
				if s.FilesOpen && s.filesRevision == revision && s.FilesID == taskHash && s.FilesError == "" {
					s.FilesError = err.Error()
				}
			})
			return err
		}
		if taskHash != "" {
			s.recordWatchProgress(taskHash, folder, writeKey, 0, 0, true)
		}
		return nil
	}, notice)
}

func (s *State) setEpisodeWatched(index int, watched bool) {
	if s.Busy || index < 0 || index >= len(s.Downloads) {
		return
	}
	d := s.Downloads[index]
	notice := watchText.markedWatched
	if !watched {
		notice = watchText.markedUnwatched
	}
	if s.Core == nil {
		primaryKey := s.primaryFileKey(d.ID, d.Folder)
		s.applyInMemoryWatchedTarget(index, d.ID, "", watched)
		if primaryKey != "" {
			s.applyInMemoryWatchedTarget(index, d.ID, primaryKey, watched)
		}
		s.recomputeWatchSummaries()
		s.Notice = notice
		return
	}
	s.runAction(func() error {
		targets := []core.WatchTarget{{TaskHash: d.ID}}
		if primaryKey := s.primaryFileKey(d.ID, d.Folder); primaryKey != "" {
			targets = append(targets, core.WatchTarget{TaskHash: d.ID, FileKey: primaryKey})
		}
		return s.Core.SetWatchedTargets(s.Ctx, targets, watched)
	}, notice)
}

func (s *State) applyInMemoryWatchedTarget(index int, hash, fileKey string, watched bool) {
	if s.WatchByFile == nil {
		s.WatchByFile = map[string]core.WatchRecord{}
	}
	lookup := watchFileLookupKey(hash, fileKey)
	rec := s.WatchByFile[lookup]
	rec.TaskHash = strings.ToLower(strings.TrimSpace(hash))
	rec.FileKey = strings.TrimSpace(filepath.ToSlash(fileKey))
	rec.Watched = watched
	rec.PositionSec = 0
	if watched {
		now := time.Now()
		rec.WatchedAt = now
		rec.LastPlayedAt = now
	} else {
		rec.WatchedAt = time.Time{}
	}
	s.WatchByFile[lookup] = rec
	if fileKey == "" && index >= 0 && index < len(s.Downloads) {
		s.Downloads[index].Watched = watched
		s.Downloads[index].WatchPosSec = 0
		if watched {
			s.Downloads[index].LastPlayedAt = rec.LastPlayedAt
		}
	}
}

func (s *State) markWatchedUpTo(animeID, targetID string) {
	if s.Busy {
		return
	}
	indices := s.libraryEpisodes(animeID)
	var items []watchBatchItem
	for _, idx := range indices {
		d := s.Downloads[idx]
		if d.isCompleted() && !d.Watched {
			items = append(items, watchBatchItem{index: idx, hash: d.ID, folder: d.Folder})
		}
		if d.ID == targetID {
			break
		}
	}
	s.applyWatchedBatch(items, watchText.markedWatched)
}

func (s *State) markAllWatched(animeID string) {
	if s.Busy {
		return
	}
	var followed map[string]bool
	if animeID == "" {
		followed = make(map[string]bool, len(s.Subscriptions))
		for _, sub := range s.Subscriptions {
			followed[sub.AnimeID] = true
		}
	}
	var items []watchBatchItem
	for idx, d := range s.Downloads {
		if animeID != "" {
			if d.AnimeID != animeID {
				continue
			}
		} else if !followed[d.AnimeID] {
			continue
		}
		if d.isCompleted() && !d.Watched {
			items = append(items, watchBatchItem{index: idx, hash: d.ID, folder: d.Folder})
		}
	}
	s.applyWatchedBatch(items, watchText.markedAllWatched)
}

type watchBatchItem struct {
	index                    int
	hash, folder, primaryKey string
}

func (s *State) resolveWatchBatch(items []watchBatchItem) {
	batch, ok := s.Engine.(playableBatchEngine)
	if !ok {
		for i, item := range items {
			items[i].primaryKey = s.primaryFileKey(item.hash, item.folder)
		}
		return
	}
	ids := make([]string, len(items))
	for i, item := range items {
		ids[i] = item.hash
	}
	paths, errs := batch.PlayableFilesBatch(ids)
	for i, item := range items {
		if i < len(paths) && i < len(errs) && errs[i] == nil {
			items[i].primaryKey = primaryVideoKey(item.folder, paths[i])
		}
	}
}

func (s *State) applyWatchedBatch(items []watchBatchItem, notice string) {
	if len(items) == 0 {
		return
	}
	if s.Core == nil {
		s.resolveWatchBatch(items)
		var changes []core.WatchChange
		for _, item := range items {
			keys := []string{""}
			if item.primaryKey != "" {
				keys = append(keys, item.primaryKey)
			}
			for _, key := range keys {
				lookup := watchFileLookupKey(item.hash, key)
				before, existed := s.WatchByFile[lookup]
				if !existed && key == "" {
					d := s.Downloads[item.index]
					before = core.WatchRecord{Watched: d.Watched, PositionSec: d.WatchPosSec, DurationSec: d.WatchDurSec, LastPlayedAt: d.LastPlayedAt, CompletedAt: d.CompletedAt}
				}
				s.applyInMemoryWatchedTarget(item.index, item.hash, key, true)
				after := s.WatchByFile[lookup]
				before.TaskHash, before.FileKey = after.TaskHash, after.FileKey
				changes = append(changes, core.WatchChange{Before: before, After: after, Existed: existed})
			}
		}
		s.recomputeWatchSummaries()
		s.Notice, s.undoNotice = "", notice
		s.undoFocusPending = true
		s.undoAction = func() { s.restoreInMemoryWatch(changes) }
		return
	}
	s.runUndoableAction(func() (func() (string, error), error) {
		s.resolveWatchBatch(items)
		targets := make([]core.WatchTarget, 0, len(items)*2)
		for _, item := range items {
			targets = append(targets, core.WatchTarget{TaskHash: item.hash})
			if item.primaryKey != "" {
				targets = append(targets, core.WatchTarget{TaskHash: item.hash, FileKey: item.primaryKey})
			}
		}
		changes, err := s.Core.SetWatchedTargetsWithUndo(s.Ctx, targets, true)
		return func() (string, error) {
			skipped, err := s.Core.RestoreWatchedTargets(s.Ctx, changes)
			return watchUndoNotice(skipped), err
		}, err
	}, notice, nil)
}

func watchUndoNotice(skipped int) string {
	if skipped > 0 {
		return fmt.Sprintf("已撤销标记，保留 %d 个后来更新的观看记录", skipped)
	}
	return "已恢复观看记录"
}

func (s *State) restoreInMemoryWatch(changes []core.WatchChange) {
	skipped := map[string]bool{}
	for _, change := range changes {
		rec, ok := s.WatchByFile[watchFileLookupKey(change.After.TaskHash, change.After.FileKey)]
		if !ok || !change.Matches(rec) {
			skipped[change.After.TaskHash] = true
		}
	}
	for _, change := range changes {
		before := change.Before
		if skipped[before.TaskHash] {
			continue
		}
		lookup := watchFileLookupKey(before.TaskHash, before.FileKey)
		if change.Existed {
			s.WatchByFile[lookup] = before
		} else {
			delete(s.WatchByFile, lookup)
		}
		if before.FileKey == "" {
			for i := range s.Downloads {
				d := &s.Downloads[i]
				if strings.EqualFold(d.ID, before.TaskHash) {
					d.Watched, d.WatchPosSec, d.WatchDurSec, d.LastPlayedAt = before.Watched, before.PositionSec, before.DurationSec, before.LastPlayedAt
				}
			}
		}
	}
	s.recomputeWatchSummaries()
	s.undoAction, s.undoNotice = nil, watchUndoNotice(len(skipped))
	s.undoFocusPending = true
}

func (s *State) nextEpisodeToWatch(animeID string) (int, Download, bool) {
	proj := s.libraryProjectionFor(animeID)
	if !proj.hasNext || proj.nextIndex < 0 || proj.nextIndex >= len(s.Downloads) {
		return -1, Download{}, false
	}
	return proj.nextIndex, s.Downloads[proj.nextIndex], true
}

func (s *State) unwatchedDownloads(animeID string) int {
	return s.libraryProjectionFor(animeID).unwatchedCount
}

type animeWatchSummary struct {
	completed, unwatched int
	lastWatched          string
	lastWatchedNum       float64
	lastCompletedAt      time.Time
}

type watchSummaries map[string]animeWatchSummary

func (s *State) watchSummaries() watchSummaries {
	if len(s.Subscriptions) == 0 {
		s.watchSummaryCache = nil
		s.watchSummaryTotalUnwatched = 0
		s.watchSummaryCacheReady = false
		return nil
	}
	if !s.watchSummaryCacheReady || s.watchSummaryCacheRevision != s.watchSummaryRevision {
		summaries := s.collectWatchSummaries()
		s.watchSummaryCache = summaries
		s.watchSummaryTotalUnwatched = summaries.totalUnwatchedEpisodes(s.Subscriptions)
		s.watchSummaryCacheRevision = s.watchSummaryRevision
		s.watchSummaryCacheReady = true
	}
	return s.watchSummaryCache
}

func (s *State) watchSummariesWithTotal() (watchSummaries, int) {
	return s.watchSummaries(), s.watchSummaryTotalUnwatched
}

type followingListCache struct {
	signature uint64
	ready     bool
	indices   []int
	ids       []string
}

func (s *State) followingListSnapshot(watch watchSummaries) followingListCache {
	query := ""
	if s.FollowSearch != "" {
		query = normalize(strings.TrimSpace(s.FollowSearch))
	}
	signature := followingListSignature(s, watch, query)
	if s.followingListCache.ready && s.followingListCache.signature == signature {
		return s.followingListCache
	}
	indices := make([]int, 0, len(s.Subscriptions))
	for i := range s.Subscriptions {
		sub := &s.Subscriptions[i]
		if query != "" && !s.followsQuery(*sub, query) {
			continue
		}
		if s.FollowOnlyUnwatched && watch.forSubscription(*sub).unwatched == 0 {
			continue
		}
		indices = append(indices, i)
	}
	slices.SortStableFunc(indices, func(i, j int) int {
		a, b := &s.Subscriptions[i], &s.Subscriptions[j]
		switch {
		case a.CheckFailed && !b.CheckFailed:
			return -1
		case !a.CheckFailed && b.CheckFailed:
			return 1
		}
		ua, ub := watch.forSubscription(*a).unwatched, watch.forSubscription(*b).unwatched
		switch {
		case ua > 0 && ub == 0:
			return -1
		case ua == 0 && ub > 0:
			return 1
		case ua > 0 && ub > 0:
			if !a.LastCompletedAt.Equal(b.LastCompletedAt) {
				if a.LastCompletedAt.After(b.LastCompletedAt) {
					return -1
				}
				return 1
			}
		}
		return 0
	})
	ids := make([]string, len(indices))
	for i, idx := range indices {
		ids[i] = s.Subscriptions[idx].ID
	}
	cache := followingListCache{
		signature: signature,
		ready:     true,
		indices:   indices,
		ids:       ids,
	}
	s.followingListCache = cache
	return cache
}

func followingListSignature(s *State, watch watchSummaries, query string) uint64 {
	hash := resourceHashOffset
	hash = hashString(hash, query)
	if s.FollowOnlyUnwatched {
		hash = hashUint64(hash, 1)
	} else {
		hash = hashUint64(hash, 0)
	}
	hash = hashUint64(hash, uint64(len(s.Subscriptions)))
	for i := range s.Subscriptions {
		sub := &s.Subscriptions[i]
		hash = hashString(hash, sub.ID)
		hash = hashString(hash, sub.AnimeID)
		if sub.CheckFailed {
			hash = hashUint64(hash, 1)
		} else {
			hash = hashUint64(hash, 0)
		}
		hash = hashUint64(hash, uint64(sub.LastCompletedAt.UnixNano()))
		hash = hashUint64(hash, uint64(watch.forSubscription(*sub).unwatched))
		if query != "" {
			hash = hashString(hash, s.anime(sub.AnimeID).Title)
			hash = hashString(hash, sub.GroupName)
			hash = hashUint64(hash, uint64(len(sub.Rule.All)))
			for _, w := range sub.Rule.All {
				hash = hashString(hash, w)
			}
		}
	}
	return hash
}

func (summaries watchSummaries) totalUnwatchedEpisodes(subscriptions []Subscription) int {
	seen := map[string]bool{}
	total := 0
	for _, sub := range subscriptions {
		if seen[sub.AnimeID] {
			continue
		}
		seen[sub.AnimeID] = true
		n := summaries[sub.AnimeID].unwatched
		if n == 0 && sub.Unwatched > 0 {
			n = sub.Unwatched
		}
		total += n
	}
	return total
}

func (summaries watchSummaries) forSubscription(sub Subscription) animeWatchSummary {
	summary := summaries[sub.AnimeID]
	if summary.completed == 0 {
		summary.completed = sub.Completed
		summary.unwatched = sub.Unwatched
	}
	if summary.lastWatched == "" {
		summary.lastWatched = sub.LastWatchedEpisode
	}
	return summary
}

func (s *State) setPlayerMode(mode string) {
	if s.Busy {
		return
	}
	previous := s.PlayerMode
	s.PlayerMode = player.NormalizeMode(mode)
	s.playerNotice = ""
	s.playerError = false
	if err := s.savePreferences(); err != nil {
		s.PlayerMode = previous
		s.SaveError = "播放设置保存失败：" + err.Error()
		return
	}
	s.SaveError = ""
	s.invalidatePlayerDetectCache()
}

func (s *State) savePlayerPath() {
	if s.Busy {
		return
	}
	draft := strings.TrimSpace(s.playerPathDraft)
	var validated player.Detected
	hasValidated := false
	if draft != "" && s.DetectPlayer != nil {
		detected := s.DetectPlayer(player.ModeMPV, draft)
		if detected.Kind == player.KindNone {
			s.playerNotice = watchText.pathInvalid
			s.playerError = true
			return
		}
		validated = detected
		hasValidated = true
	}
	previousPath := s.PlayerPath
	previousMode := s.PlayerMode
	s.PlayerPath = draft
	if draft != "" && player.NormalizeMode(s.PlayerMode) == player.ModeSystem {
		s.PlayerMode = player.ModeMPV
	}
	if err := s.savePreferences(); err != nil {
		s.PlayerPath = previousPath
		s.PlayerMode = previousMode
		s.SaveError = "播放设置保存失败：" + err.Error()
		return
	}
	s.SaveError = ""
	s.playerNotice = watchText.pathSaved
	s.playerError = false
	if hasValidated && s.DetectPlayer != nil && player.NormalizeMode(s.PlayerMode) == player.ModeMPV {
		s.playerDetectCache = playerDetectCache{
			ready:    true,
			mode:     player.ModeMPV,
			path:     draft,
			fnPtr:    reflect.ValueOf(s.DetectPlayer).Pointer(),
			detected: validated,
		}
	} else {
		s.invalidatePlayerDetectCache()
	}
}

func (s *State) clearPlayerPath() {
	s.playerPathDraft = ""
	s.savePlayerPath()
}

func (s *State) playerStatusText() (string, bool) {
	mode := player.NormalizeMode(s.PlayerMode)
	if mode == player.ModeSystem {
		return watchText.systemActive, false
	}
	detected := s.detectPlayer()
	if detected.Kind == player.KindNone {
		if mode == player.ModeMPV && strings.TrimSpace(s.PlayerPath) != "" {
			return watchText.pathInvalid, true
		}
		return watchText.detectedNone, false
	}
	name := "mpv"
	if detected.Kind == player.KindIINA {
		name = "IINA"
	}
	if detected.Auto {
		return fmt.Sprintf(watchText.detectedAuto, name, detected.Path), false
	}
	return fmt.Sprintf(watchText.detectedCustom, name, detected.Path), false
}

func (s *State) playerSettings(c *ui.Context) {
	pal := colors(c)
	mode := player.NormalizeMode(s.PlayerMode)
	ui.Column(c).FillWidth().Gap(16).Children(func() {
		heading(c, watchText.sectionTitle)
		ui.Column(c).FillWidth().Gap(0).Children(func() {
			ui.Column(c).FillWidth().Gap(12).Children(func() {
				ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(12).Children(func() {
					ui.Text(c, watchText.modeLabel).FontSize(textSize(c, textBody)).FontWeight(500).TextColor(pal.ink).LineHeight(1.5).Grow(1).MinWidth(min(float32(160), textSize(c, textBody)*8))
					if mode == player.ModeAuto {
						label := "自定义播放器路径"
						if s.showPlayerPath {
							label = "收起播放器路径"
						}
						s.disclosureToggle(c, "toggle-player-path", label, label, s.showPlayerPath, false, pal.accentInk, func() {
							s.showPlayerPath = !s.showPlayerPath
						})
					}
				})
				ui.RadioGroup(c, func() {
					ui.Row(c).Wrap().Gap(20).Children(func() {
						for _, choice := range []struct{ value, label string }{
							{player.ModeAuto, watchText.modeAuto},
							{player.ModeMPV, watchText.modeMPV},
							{player.ModeSystem, watchText.modeSystem},
						} {
							ui.Radio(c.Key("player-mode-"+choice.value), &mode, choice.value, choice.label).
								OnChange(func() { s.setPlayerMode(mode) }).Disabled(s.Busy)
						}
					})
				})
				ui.Box(c.Key("player-status-row")).FillWidth().Transition(s.panelPositionTransition(c)).Children(func() {
					if s.playerNotice != "" {
						if s.playerError {
							ui.Text(c, s.playerNotice).FontSize(textSize(c, textMeta)).TextColor(pal.errorInk).LineHeight(1.5)
						} else {
							caption(c, s.playerNotice)
						}
					} else {
						statusText, isErr := s.playerStatusText()
						if isErr {
							ui.Text(c, statusText).FontSize(textSize(c, textMeta)).TextColor(pal.warningInk).LineHeight(1.5)
						} else {
							caption(c, statusText)
						}
					}
				})
			})
			if mode == player.ModeMPV || (mode == player.ModeAuto && s.showPlayerPath) {
				panel := ui.Column(c.Key("player-path-panel")).FillWidth().Gap(12).Padding(16, 0, 0, 0).Transition(s.collapseShiftTransition(c)).Children(func() {
					ui.Divider(c).Background(pal.line)
					ui.Column(c).FillWidth().Gap(8).Padding(4, 0, 0, 0).Children(func() {
						ui.Text(c, watchText.pathLabel).FontSize(textSize(c, textBody)).FontWeight(500).TextColor(pal.ink).LineHeight(1.5)
						ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(12).Children(func() {
							applyControlShadow(c, mono(ui.TextInput(c.Key("player-path"), &s.playerPathDraft))).
								Label(watchText.pathLabel).Placeholder(watchText.pathPlaceholder).
								Grow(1).MinWidth(220).MinHeight(inputHeight(c)).Radius(radiusSmall).Background(pal.surface).
								OnChange(func() { s.playerNotice = ""; s.playerError = false }).
								OnSubmit(s.savePlayerPath).Disabled(s.Busy)
							if s.PickPlayerPath != nil {
								secondary(c, "choose-player-path", watchText.choosePlayer, s.PickPlayerPath).Disabled(s.Busy)
							}
							secondary(c, "save-player-path", watchText.savePath, s.savePlayerPath).
								Disabled(s.Busy || strings.TrimSpace(s.playerPathDraft) == strings.TrimSpace(s.PlayerPath))
							if strings.TrimSpace(s.PlayerPath) != "" || strings.TrimSpace(s.playerPathDraft) != "" {
								quiet(c, "clear-player-path", watchText.clearPath, s.clearPlayerPath).Disabled(s.Busy)
							}
						})
					})
				})
				s.applyReducedReveal(c, "player-path-panel", panel)
			} else {
				s.clearReducedReveal("player-path-panel")
			}
		})
	})
}
