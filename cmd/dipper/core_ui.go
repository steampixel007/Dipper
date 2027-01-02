package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/steampixel007/Dipper/internal/core"
	"github.com/steampixel007/Dipper/internal/downloader"
	"github.com/steampixel007/Dipper/internal/player"
	"github.com/steampixel007/Dipper/internal/proxy"
	"github.com/steampixel007/Dipper/internal/source"
)

type engineAdapter struct{ engine *downloader.Engine }

func (a engineAdapter) Ensure(t core.DownloadTask) error {
	var prefetched *downloader.PrefetchedTorrent
	if len(t.Torrent) > 0 || t.TorrentErr != nil {
		prefetched = &downloader.PrefetchedTorrent{Data: t.Torrent, Err: t.TorrentErr}
	}
	return a.engine.Ensure(downloader.Task{
		ID: t.Hash, Magnet: t.Resource.Magnet, TorrentURL: t.Resource.TorrentURL,
		Folder: t.Directory, Shared: t.SharedDirectory,
		Prefetched: prefetched, Context: t.Context,
	})
}

func (a engineAdapter) PrefetchTorrent(ctx context.Context, t core.DownloadTask) ([]byte, error) {
	return a.engine.PrefetchTorrent(ctx, downloader.Task{
		ID: t.Hash, Magnet: t.Resource.Magnet, TorrentURL: t.Resource.TorrentURL,
		Folder: t.Directory, Shared: t.SharedDirectory,
	})
}

// Remove reports a task the engine no longer holds as removed, so recovery of
// an interrupted removal finalizes instead of retrying forever.
func (a engineAdapter) Remove(hash string) error {
	err := a.engine.Remove(hash)
	if err == nil || errors.Is(err, downloader.ErrNotFound) || errors.Is(err, downloader.ErrRemoveCleanup) {
		return nil
	}
	return err
}

func coreResources(rows []source.Resource) []core.Resource {
	out := make([]core.Resource, 0, len(rows))
	for _, r := range rows {
		out = append(out, core.Resource{ID: r.ID, Title: r.Title, Published: r.Published, Magnet: r.Magnet, TorrentURL: r.TorrentURL, Size: r.Size})
	}
	return out
}

func coreRule(r Rule) core.Rule {
	return core.Rule{All: slices.Clone(r.All), None: slices.Clone(r.None), Any: r.Any, Version: r.Version, VersionFormat: r.VersionFormat}
}
func uiRule(r core.Rule) Rule {
	return cloneRule(Rule{All: r.All, None: r.None, Any: r.Any, Version: r.Version, VersionFormat: r.VersionFormat})
}

type preferences struct {
	IntroHidden   bool
	ReduceEffects bool
	Appearance    string
	CloseBehavior string
	// SourceOrigin persists the ASCII origin, not the Chinese label, so
	// rewording the route label does not reset the user's choice.
	SourceOrigin           string
	SoftwareAuto           *bool
	SoftwareAutoDownload   bool
	SoftwareCheckedAt      time.Time
	VersionLanguage        string
	SubtitleLanguages      []string `json:",omitempty"`
	VersionPriority        string
	PlayerMode             string
	PlayerPath             string
	NotifyDownloadComplete *bool
	NotifySilent           bool
}

func versionLanguagePref(language core.SubtitleLanguage) string {
	switch language {
	case core.SubtitleSimplified:
		return "simplified"
	case core.SubtitleTraditional:
		return "traditional"
	default:
		return "any"
	}
}

func parseVersionLanguagePref(value string) core.SubtitleLanguage {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "simplified":
		return core.SubtitleSimplified
	case "traditional":
		return core.SubtitleTraditional
	default:
		return core.SubtitleUnknown
	}
}

func versionPriorityPref(priority versionPriority) string {
	switch priority {
	case preferCompatibility:
		return "compatibility"
	case preferSize:
		return "size"
	default:
		return "quality"
	}
}

func parseVersionPriorityPref(value string) versionPriority {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "compatibility":
		return preferCompatibility
	case "size":
		return preferSize
	default:
		return preferQuality
	}
}

var proxyModes = []string{proxy.ModeAuto, proxy.ModeDirect, proxy.ModeCustom}

func proxyModeIndex(mode string) int {
	if mode == proxy.ModeDirect || mode == proxy.ModeCustom {
		return slices.Index(proxyModes, mode)
	}
	return 0
}

func uploadLimit(label string) int64 {
	switch label {
	case "不限":
		return -1
	case "256 KiB/s", "256 KB/s":
		return 256 * 1024
	case "512 KiB/s", "512 KB/s":
		return 512 * 1024
	case "1 MiB/s", "1 MB/s":
		return 1024 * 1024
	case "2 MiB/s", "2 MB/s":
		return 2 * 1024 * 1024
	}
	if rate, ok := parseByteRate(label); ok {
		return rate
	}
	return 1024 * 1024
}

func parseByteRate(label string) (int64, bool) {
	var value float64
	var unit string
	if _, err := fmt.Sscanf(strings.TrimSpace(label), "%f %s", &value, &unit); err != nil || value <= 0 || math.IsNaN(value) || math.IsInf(value, 0) {
		return 0, false
	}
	multiplier := int64(0)
	switch unit {
	case "B/s":
		multiplier = 1
	case "KiB/s", "KB/s":
		multiplier = 1024
	case "MiB/s", "MB/s":
		multiplier = 1024 * 1024
	case "GiB/s", "GB/s":
		multiplier = 1024 * 1024 * 1024
	}
	if multiplier == 0 || value > float64(math.MaxInt64)/float64(multiplier) {
		return 0, false
	}
	rate := math.Round(value * float64(multiplier))
	if rate <= 0 || rate >= float64(math.MaxInt64) {
		return 0, false
	}
	return int64(rate), true
}

func uploadLabel(limit int64) string {
	if limit < 0 {
		return "不限"
	}
	if limit%(1024*1024) == 0 {
		return fmt.Sprintf("%d MiB/s", limit/(1024*1024))
	}
	if limit%1024 == 0 {
		return fmt.Sprintf("%d KiB/s", limit/1024)
	}
	return fmt.Sprintf("%d B/s", limit)
}

func seedLabel(minutes int64) string {
	switch minutes {
	case -1:
		return "不限时长"
	case 0:
		return "1 小时"
	}
	return fmt.Sprintf("%d 分钟", minutes)
}

func downloadLimitText(limit int) string {
	if limit == 0 {
		limit = downloader.DefaultDownloadLimit
	}
	return strconv.Itoa(limit)
}

func (s *State) saveDownloadLimit() {
	if s.Busy {
		return
	}
	limit, err := strconv.Atoi(strings.TrimSpace(s.downloadLimitDraft))
	if err != nil || limit < 1 || limit > core.MaxDownloadLimit {
		s.downloadLimitNotice = fmt.Sprintf("请输入 1–%d 之间的整数。", core.MaxDownloadLimit)
		s.downloadLimitError = true
		return
	}
	if s.Core != nil {
		settings, err := s.Core.GetSettings()
		if err == nil {
			settings.DownloadLimit = limit
			err = s.Core.SetSettings(settings)
		}
		if err != nil {
			s.downloadLimitNotice = "无法保存同时下载任务数，请重试。"
			s.downloadLimitError = true
			return
		}
	}
	s.DownloadLimit = limit
	s.downloadLimitDraft = downloadLimitText(limit)
	s.downloadLimitNotice = "同时下载任务数已保存。"
	s.downloadLimitError = false
	if s.Engine != nil {
		s.Engine.SetDownloadLimit(limit)
	}
}

func (s *State) loadSaved() error {
	state, revision, err := s.Core.SnapshotSince(0)
	if err != nil {
		return err
	}
	s.Root = state.Settings.DownloadRoot
	s.DownloadLimit = state.Settings.DownloadLimit
	s.downloadLimitDraft = downloadLimitText(s.DownloadLimit)
	s.loadTransferLimits(state.Settings)
	s.ExtraTrackers = state.Settings.ExtraTrackers
	s.DisabledTrackers = state.Settings.DisabledTrackers
	s.AutomaticTrackersDisabled = state.Settings.AutomaticTrackersDisabled
	s.TrackerLists = state.Settings.TrackerLists
	s.ProxyMode = proxyModeIndex(state.Settings.ProxyMode)
	s.proxyActiveMode = s.ProxyMode
	s.ProxyURL, s.proxyUsername, s.proxyPassword = proxy.SplitAddress(state.Settings.ProxyURL)
	s.proxyActiveAddress = s.ProxyURL
	proxy.Configure(state.Settings.ProxyMode, state.Settings.ProxyURL)
	s.ProxyAuto = s.describeAutoProxy()
	if err = s.Engine.SetUploadLimit(state.Settings.EffectiveUploadLimit()); err != nil {
		return err
	}
	s.Engine.SetDownloadLimit(state.Settings.DownloadLimit)
	if err := s.loadPreferences(); err != nil {
		return err
	}
	snapshots := s.Engine.Snapshot()
	s.project(*state, snapshots)
	s.refreshRevision, s.refreshSnapshots = revision, snapshots
	return nil
}

func (s *State) loadPreferences() error {
	pref, err := readPreferences(s.ConfigDir)
	if err != nil {
		return err
	}
	s.IntroHidden = pref.IntroHidden
	s.ReduceEffects = pref.ReduceEffects
	s.Appearance = normalizeAppearance(pref.Appearance)
	s.CloseBehavior = normalizeCloseBehavior(pref.CloseBehavior)
	s.SoftwareAuto = true
	if pref.SoftwareAuto != nil {
		s.SoftwareAuto = *pref.SoftwareAuto
	}
	s.SoftwareAutoDownload = pref.SoftwareAutoDownload
	s.SoftwareCheckedAt = pref.SoftwareCheckedAt
	origin := pref.SourceOrigin
	if origin == "" {
		origin = source.DefaultOrigin
	}
	if err := s.Source.Retarget(origin); err != nil {
		return fmt.Errorf("应用线路设置：%w", err)
	}
	s.SourceRoute = s.sourceLabel(origin)
	s.SavedVersionLanguage = parseVersionLanguagePref(pref.VersionLanguage)
	s.SubtitleLanguages = parseSubtitleLanguageOrder(pref.SubtitleLanguages)
	s.SavedVersionPriority = parseVersionPriorityPref(pref.VersionPriority)
	s.VersionLanguage = s.defaultVersionLanguage()
	s.VersionPriority = s.SavedVersionPriority
	s.PlayerMode = player.NormalizeMode(pref.PlayerMode)
	s.PlayerPath = strings.TrimSpace(pref.PlayerPath)
	s.playerPathDraft = s.PlayerPath
	s.NotifyDownloadComplete = true
	if pref.NotifyDownloadComplete != nil {
		s.NotifyDownloadComplete = *pref.NotifyDownloadComplete
	}
	s.NotifySilent = pref.NotifySilent
	return nil
}

func (s *State) save() {
	if s.Core == nil {
		return
	}
	settings, err := s.Core.GetSettings()
	if err != nil {
		s.SaveError = "无法读取设置：" + err.Error()
		return
	}
	settings.DownloadRoot = s.Root
	if err := s.Core.SetSettings(settings); err != nil {
		s.SaveError = "设置保存失败：" + err.Error()
		return
	}
	if err := s.savePreferences(); err != nil {
		s.SaveError = "界面设置保存失败：" + err.Error()
	} else {
		s.SaveError = ""
	}
}

func (s *State) savePreferences() error {
	automatic := s.SoftwareAuto
	notifyComplete := s.NotifyDownloadComplete
	b, _ := json.Marshal(preferences{
		IntroHidden:            s.IntroHidden,
		ReduceEffects:          s.ReduceEffects,
		Appearance:             normalizeAppearance(s.Appearance),
		CloseBehavior:          s.CloseBehavior,
		SourceOrigin:           s.sourceOrigin(s.SourceRoute),
		SoftwareAuto:           &automatic,
		SoftwareAutoDownload:   s.SoftwareAutoDownload,
		SoftwareCheckedAt:      s.SoftwareCheckedAt,
		VersionLanguage:        versionLanguagePref(s.SavedVersionLanguage),
		SubtitleLanguages:      s.SubtitleLanguages.names(false),
		VersionPriority:        versionPriorityPref(s.SavedVersionPriority),
		PlayerMode:             player.NormalizeMode(s.PlayerMode),
		PlayerPath:             strings.TrimSpace(s.PlayerPath),
		NotifyDownloadComplete: &notifyComplete,
		NotifySilent:           s.NotifySilent,
	})
	path := filepath.Join(s.ConfigDir, "preferences.json")
	err := os.WriteFile(path+".tmp", b, 0644)
	if err == nil {
		err = os.Rename(path+".tmp", path)
	}
	return err
}

func (s *State) saveVersionPreferences() {
	if s.SubtitleLanguages[0] == core.SubtitleUnknown {
		s.SavedVersionLanguage = s.VersionLanguage
	}
	s.SavedVersionPriority = s.VersionPriority
	if s.ConfigDir == "" {
		return
	}
	_ = s.savePreferences()
}

func (s *State) defaultVersionLanguage() core.SubtitleLanguage {
	if s.SubtitleLanguages[0] != core.SubtitleUnknown {
		return core.SubtitleUnknown
	}
	return s.SavedVersionLanguage
}

func readPreferences(dir string) (preferences, error) {
	var pref preferences
	b, err := os.ReadFile(filepath.Join(dir, "preferences.json"))
	if os.IsNotExist(err) {
		return pref, nil
	}
	if err != nil {
		return pref, fmt.Errorf("读取界面设置：%w", err)
	}
	if err := json.Unmarshal(b, &pref); err != nil {
		return pref, fmt.Errorf("读取界面设置：%w", err)
	}
	return pref, nil
}

func (s *State) project(state core.State, snapshots []downloader.Snapshot) {
	s.resourceHashes = make(map[string]string)
	for _, sub := range state.Subscriptions {
		for id, item := range sub.Items {
			if item.Hash != "" {
				s.resourceHashes[id] = item.Hash
			}
		}
	}
	for _, record := range state.Anime {
		a := record.Anime
		day := -1
		if n, err := strconv.Atoi(a.Day); err == nil {
			day = n
		}
		s.setKnownAnime(a.ID, mergeAnimeDetails(Anime{ID: a.ID, Title: a.Title, Cover: coverURL(a.Cover), Day: day, Source: "蜜柑计划"}, s.KnownAnime[a.ID]))
	}
	previousSubscriptions := s.Subscriptions
	s.Subscriptions = make([]Subscription, 0, len(state.Subscriptions))
	for _, sub := range state.Subscriptions {
		v := Subscription{ID: sub.ID, AnimeID: sub.Anime.ID, GroupID: sub.Group.ID, GroupName: sub.Group.Name, Group: -1, Rule: uiRule(sub.Rule), Folder: sub.Directory, Paused: sub.Paused}
		v.applyCheck(sub.LastCheck, sub.LastError)
		for key, item := range sub.Items {
			if item.Status == core.ItemSkipped {
				v.Skipped = append(v.Skipped, key)
			}
			if item.Read {
				v.Read = append(v.Read, key)
			}
			if item.Status == core.ItemPending {
				v.NewCount++
				if v.NewTitles == nil {
					v.NewTitles = make(map[string]bool)
				}
				v.NewTitles[normalize(item.Resource.Title)] = true
				if len(v.Recent) < 3 {
					v.Recent = append(v.Recent, item.Resource.Title)
				}
			}
		}
		s.Subscriptions = append(s.Subscriptions, v)
	}
	s.invalidateSubscriptionStatsCache()
	if !slices.EqualFunc(previousSubscriptions, s.Subscriptions, func(a, b Subscription) bool {
		return a.AnimeID == b.AnimeID
	}) {
		s.searchMatches = searchMatchesCache{}
		s.localSearchIndexDirty = true
	}
	s.WatchByFile = make(map[string]core.WatchRecord, len(state.Watch))
	watchByTask := make(map[string]core.WatchRecord, len(state.Watch))
	for _, w := range state.Watch {
		s.WatchByFile[watchFileLookupKey(w.TaskHash, w.FileKey)] = w
		if w.FileKey == "" {
			watchByTask[strings.ToLower(w.TaskHash)] = w
		}
	}
	episodes := make(map[string]string, len(state.Tasks))
	var versionSummaries map[string]string
	if len(s.parsedVersionSummaries) > 0 {
		versionSummaries = make(map[string]string, len(state.Tasks))
	}
	owners := core.ExclusiveTaskOwners(state.Tasks, slices.Values(state.Subscriptions))
	s.downloadBases = make([]Download, 0, len(state.Tasks))
	for _, record := range state.Tasks {
		task := record.Task
		r := task.Resource
		episode, ok := s.parsedEpisodes[r.Title]
		if !ok {
			episode = core.ParseReleaseContent(r.Title).Episode
		}
		episodes[r.Title] = episode
		if versionSummaries != nil {
			if summary, ok := s.parsedVersionSummaries[r.Title]; ok {
				versionSummaries[r.Title] = summary
			}
		}
		d := Download{
			ID:               task.Hash,
			AnimeID:          task.AnimeID,
			ResourceID:       r.ID,
			Title:            r.Title,
			Episode:          episode,
			Folder:           task.Directory,
			Bytes:            r.Size,
			MB:               legacySizeMB(r.Size),
			Error:            record.LastError,
			Failed:           record.LastError != "",
			NeedsManualRetry: record.NeedsManualRetry(),
			UnownedFile: record.UnownedFile ||
				strings.HasPrefix(record.LastError, "目标文件已存在且未被 Dipper 认领"),
		}
		if record.Accepted {
			d.removalOwner = owners[task.Hash]
		}
		if path := record.UnownedConflictPath(); path != "" && record.ConflictFolder != "" {
			d.ConflictPath = path
			d.Folder = record.ConflictFolder
		}
		if w, ok := watchByTask[strings.ToLower(task.Hash)]; ok {
			d.applyProgress(w)
		}
		s.downloadBases = append(s.downloadBases, d)
	}
	s.parsedEpisodes = episodes
	s.parsedVersionSummaries = versionSummaries
	s.Downloads = slices.Clone(s.downloadBases)
	s.downloadLookup = indexDownloads(s.Downloads)
	for id := range s.knownCompletion {
		if _, live := s.downloadLookup.byHash[id]; !live {
			delete(s.knownCompletion, id)
		}
	}
	s.projectedSnapshots = nil
	s.projectTransfers(snapshots)
}

func sameTransferOrder(previous, current []downloader.Snapshot) bool {
	if previous == nil || len(previous) != len(current) {
		return false
	}
	for i := range previous {
		if previous[i].ID != current[i].ID {
			return false
		}
	}
	return true
}

func (s *State) projectTransfers(snapshots []downloader.Snapshot) {
	previous := s.projectedSnapshots
	sameOrder := sameTransferOrder(previous, snapshots)
	watchChanged, completionChanged, queueStatsChanged := !sameOrder, !sameOrder, !sameOrder
	queueChanged := false
	var changedAnime map[string]bool
	if sameOrder {
		changedAnime = make(map[string]bool)
		for i := range snapshots {
			if snapshots[i] == previous[i] {
				continue
			}
			snap := snapshots[i]
			index, found := s.downloadLookup.byHash[snap.ID]
			if !found {
				continue
			}
			old := s.Downloads[index]
			current := s.projectTransfer(index, snap, true)
			statusChanged := downloadState(old) != downloadState(current)
			progressChanged := old.Progress != current.Progress ||
				old.CompletedBytes != current.CompletedBytes || old.Bytes != current.Bytes
			completedChanged := old.isCompleted() != current.isCompleted()
			if progressChanged || statusChanged || completedChanged {
				changedAnime[current.AnimeID] = true
			}
			queueChanged = queueChanged || statusChanged || old.Folder != current.Folder
			if !queueChanged && (progressChanged || old.DownSpeed != current.DownSpeed) {
				s.downloadQueueCache.markGroupDirty(current.AnimeID)
			}
			if old.DownSpeed != current.DownSpeed || old.UpSpeed != current.UpSpeed {
				s.downloadStatsCache.updateSpeeds(old, current)
			}
			queueStatsChanged = queueStatsChanged || old.Failed != current.Failed || downloadInQueue(old) != downloadInQueue(current)
			watchChanged = watchChanged || completedChanged
			completionChanged = completionChanged || watchChanged || old.Failed != current.Failed
		}
		if len(changedAnime) > 0 {
			s.recomputeFollowProgress(changedAnime)
		}
	} else {
		byID := make(map[string]int, len(snapshots))
		for i := range snapshots {
			byID[snapshots[i].ID] = i
		}
		for i := range s.downloadBases {
			if j, ok := byID[s.downloadBases[i].ID]; ok {
				s.projectTransfer(i, snapshots[j], true)
			} else {
				s.projectTransfer(i, downloader.Snapshot{}, false)
			}
		}
		s.recomputeFollowProgress(nil)
	}
	s.projectedSnapshots = snapshots
	if watchChanged {
		s.recomputeWatchSummariesFor(changedAnime)
	}
	if completionChanged {
		s.resourceListCache.planReady = false
		s.observeDownloadCompletions(s.Downloads)
	}
	if queueStatsChanged {
		s.invalidateDownloadQueueCache()
	} else if queueChanged {
		s.invalidateDownloadQueueRows()
	}
}

func (s *State) projectTransfer(index int, snap downloader.Snapshot, exists bool) Download {
	d := s.downloadBases[index]
	old := s.Downloads[index]
	d.Watched, d.WatchPosSec, d.WatchDurSec = old.Watched, old.WatchPosSec, old.WatchDurSec
	d.LastPlayedAt, d.CompletedAt = old.LastPlayedAt, old.CompletedAt
	if exists {
		d.Progress = snap.Progress
		d.Queued = snap.Status == downloader.StatusQueued
		if d.Queued && d.Progress >= 1 {
			d.Progress = math.Nextafter(1, 0)
		}
		d.Paused = snap.Paused
		d.Stopped = snap.ManuallyStopped || snap.AutoStopped
		d.SeedSeconds = int(snap.SeedingSeconds)
		d.UploadedBytes = snap.UploadedBytes
		d.DownloadedBytes = snap.DownloadedBytes
		d.UploadedMB = float64(snap.UploadedBytes) / 1e6
		d.DownSpeed = float64(snap.DownloadSpeed) / 1e6
		d.UpSpeed = float64(snap.UploadSpeed) / 1e6
		if snap.TotalBytes > 0 {
			d.Bytes = snap.TotalBytes
			d.MB = legacySizeMB(snap.TotalBytes)
			d.CompletedBytes = snap.CompletedBytes
		} else if snap.TotalBytes < 0 {
			d.Bytes, d.MB = -1, 0
		}
		if snap.Error != "" {
			d.Error = snap.Error
			d.Failed = true
			if snap.ConflictPath != "" {
				d.TransferConflict = true
				d.UnownedFile = snap.UnownedFile
				d.ConflictPath = ""
				if snap.UnownedFile && snap.ConflictFolder != "" {
					d.ConflictPath = snap.ConflictPath
					d.Folder = snap.ConflictFolder
				}
				d.Error = core.FileConflictMessage(snap.ConflictPath, snap.UnownedFile)
			}
		}
	}
	s.Downloads[index] = d
	return d
}

func (s *State) recomputeFollowProgress(changedAnime map[string]bool) {
	type followProgress struct {
		known, done, count, sum float64
		completed               int
		active, queued          bool
	}
	for i := range s.Subscriptions {
		v := &s.Subscriptions[i]
		if changedAnime != nil && !changedAnime[v.AnimeID] {
			continue
		}
		var w followProgress
		for _, index := range s.downloadLookup.byAnime[v.AnimeID] {
			d := s.Downloads[index]
			w.count++
			w.sum += d.Progress
			if bytes := sizeBytes(d.Bytes, d.MB); bytes > 0 {
				w.known += float64(bytes)
				w.done += float64(downloadDoneBytes(d))
			}
			if d.Progress >= 1 && !d.Failed {
				w.completed++
			}
			switch downloadState(d) {
			case downloadsDownloading:
				w.active = true
			case downloadsQueued:
				w.queued = true
			}
		}
		v.Active, v.Queued = !v.Paused && w.active, !v.Paused && w.queued
		v.Completed = w.completed
		v.Progress = 0
		if w.known > 0 {
			v.Progress = w.done / w.known
		} else if w.count > 0 {
			v.Progress = w.sum / w.count
		}
	}
}

func (s *State) refreshState() {
	if s.Core == nil {
		return
	}
	// Collect and enqueue in order so a poll cannot overwrite a later action.
	s.refreshMu.Lock()
	defer s.refreshMu.Unlock()
	refresh, err := s.Core.RefreshSince(s.refreshRevision)
	if err != nil {
		s.Update(func() { s.SaveError = err.Error() })
		return
	}
	var snaps []downloader.Snapshot
	var changed bool
	if engine, ok := s.Engine.(interface {
		SnapshotIfChanged([]downloader.Snapshot) ([]downloader.Snapshot, bool)
	}); ok {
		snaps, changed = engine.SnapshotIfChanged(s.refreshSnapshots)
	} else {
		snaps = s.Engine.Snapshot()
		changed = !slices.Equal(s.refreshSnapshots, snaps)
	}
	if refresh.Revision == s.refreshRevision && !changed {
		return
	}
	s.refreshRevision, s.refreshSnapshots = refresh.Revision, snaps
	s.Update(func() {
		if refresh.State != nil {
			s.project(*refresh.State, snaps)
			return
		}
		if changed {
			s.projectTransfers(snaps)
		}
		s.projectChecks(refresh.Checks)
		s.projectProgress(refresh.Progress)
	})
}

func (sub *Subscription) applyCheck(checked time.Time, lastError string) {
	sub.LastCheck = "尚未检查"
	if !checked.IsZero() {
		sub.LastCheck = checked.Local().Format("01-02 15:04:05")
	}
	sub.LastError, sub.CheckFailed = lastError, lastError != ""
}

func (s *State) projectChecks(updates []core.CheckUpdate) {
	for _, update := range updates {
		// Core snapshots and their UI projection are ordered by subscription ID.
		i, found := slices.BinarySearchFunc(s.Subscriptions, update.ID, func(sub Subscription, id string) int {
			return strings.Compare(sub.ID, id)
		})
		if !found {
			continue
		}
		sub := &s.Subscriptions[i]
		failed := sub.CheckFailed
		sub.applyCheck(update.LastCheck, update.LastError)
		if sub.CheckFailed != failed {
			s.invalidateSubscriptionStatsCache()
		}
	}
}

func (d *Download) applyProgress(rec core.WatchRecord) {
	d.Watched, d.WatchPosSec, d.WatchDurSec = rec.Watched, rec.PositionSec, rec.DurationSec
	d.LastPlayedAt, d.CompletedAt = rec.LastPlayedAt, rec.CompletedAt
}

func (s *State) projectProgress(updates []core.WatchUpdate) {
	changed := make(map[string]bool)
	for _, update := range updates {
		rec := update.WatchRecord
		key := watchFileLookupKey(rec.TaskHash, rec.FileKey)
		if update.Deleted {
			delete(s.WatchByFile, key)
		} else {
			s.WatchByFile[key] = rec
		}
		if rec.FileKey != "" {
			continue
		}
		index, ok := s.downloadLookup.byHash[rec.TaskHash]
		if !ok {
			index = slices.IndexFunc(s.Downloads, func(d Download) bool { return strings.EqualFold(d.ID, rec.TaskHash) })
			if index < 0 {
				continue
			}
		}
		d := &s.Downloads[index]
		if d.Watched != rec.Watched || !d.CompletedAt.Equal(rec.CompletedAt) {
			changed[d.AnimeID] = true
		}
		d.applyProgress(rec)
		if s.libraryCache.animeID == d.AnimeID {
			s.libraryCache = libraryProjection{}
		}
	}
	if len(changed) > 0 {
		s.recomputeWatchSummariesFor(changed)
	}
}

func (s *State) targetFolder() string {
	if s.ProposedFolder != "" {
		return s.ProposedFolder
	}
	for _, sub := range s.Subscriptions {
		if sub.AnimeID == s.AnimeID {
			return sub.Folder
		}
	}
	return filepath.Join(s.Root, safeName(s.anime(s.AnimeID).Title))
}

func (s *State) commit() {
	if s.Core == nil || s.Busy || !s.canSaveDetailRule() {
		return
	}
	plan := s.planSubmission()
	if s.Backfill && len(plan.IDs) == 0 {
		return
	}
	s.Busy = true
	s.pendingActionKey, s.pendingActionText = followButtonKey, "正在提交…"
	s.WordOpen, s.Suggestions = false, false
	s.SaveError = ""
	s.Notice = "正在提交，请稍候。"
	s.UndoSaved = nil
	editID := s.EditID
	backfill := s.Backfill
	rule := coreRule(s.Rule)
	a := s.anime(s.AnimeID)
	anime := core.Anime{ID: a.ID, Title: a.Title, Cover: a.Cover, Day: strconv.Itoa(a.Day)}
	group := core.Group{ID: s.GroupIDs[s.Group], Name: s.Groups[s.Group]}
	history := coreResources(s.History)
	ids := plan.IDs
	var previous *Subscription
	backfillPaused := false
	for _, sub := range s.Subscriptions {
		if sub.ID == editID {
			v := sub
			v.Rule = cloneRule(sub.Rule)
			previous = &v
			backfillPaused = sub.Paused
		}
	}
	go func() {
		var err error
		var deliveryErr error
		saved := false
		if backfill {
			saved, err = s.Core.DownloadExisting(s.Ctx, editID, history, ids)
			deliveryErr = err
		} else if editID != "" {
			err = s.Core.UpdateRule(s.Ctx, editID, rule)
			saved = err == nil
		} else {
			var sub core.Subscription
			sub, err = s.Core.CreateSubscription(s.Ctx, anime, group, rule, history, ids)
			saved = sub.ID != ""
		}
		s.refreshState()
		s.Update(func() {
			s.Busy = false
			s.pendingActionKey, s.pendingActionText = "", ""
			if err != nil && !saved {
				s.SaveError = "追番保存失败：" + err.Error()
				if backfill {
					s.SaveError = "下载提交失败：" + err.Error()
				}
				s.Notice = ""
				return
			}
			s.enterPage("following")
			if !backfill {
				s.UndoSaved = previous
			}
			s.Notice = "已保存追番，之后会自动检查更新。"
			if editID != "" {
				s.Notice = "已保存，只自动下载以后发布的资源。"
			}
			if backfill {
				if backfillPaused {
					s.Notice = fmt.Sprintf("已排队 %d 个下载任务，恢复追番后自动开始。", len(ids))
				} else {
					s.Notice = fmt.Sprintf("已开始下载 %d 个资源，追番条件没有改变。", len(ids))
					if deliveryErr != nil {
						s.Notice = fmt.Sprintf("已记录 %d 个下载任务，追番条件没有改变。", len(ids))
					}
				}
				s.enterPage("downloads")
				s.Backfill = false
			}
			if backfill && deliveryErr != nil {
				if backfillPaused {
					s.SaveError = fmt.Sprintf("下载已排队，恢复追番后开始：%v", deliveryErr)
				} else {
					s.SaveError = fmt.Sprintf("已记录 %d 个下载任务，部分还没开始，将自动重试：%v", len(ids), deliveryErr)
				}
			} else if err != nil {
				s.SaveError = "追番已保存，部分下载没有开始，将自动重试：" + err.Error()
			} else {
				s.SaveError = ""
			}
		})
	}()
}

func (s *State) beginBackfill() {
	if s.EditID == "" {
		return
	}
	s.Backfill = true
	s.Editing = false
	s.VersionSetup = false
	s.TitleSetup = false
	s.Rule.Version = nil
	s.OnlyMatches = false
	s.Checked = map[string]bool{}
	for _, r := range s.resources() {
		s.Checked[r.ID] = false
	}
}

func (s *State) undoSave() {
	if s.Core == nil || s.UndoSaved == nil {
		return
	}
	sub := *s.UndoSaved
	go func() {
		err := s.Core.UpdateRule(s.Ctx, sub.ID, coreRule(sub.Rule))
		s.refreshState()
		s.Update(func() {
			if err != nil {
				s.SaveError = err.Error()
				return
			}
			s.UndoSaved = nil
			s.Notice = "已恢复上次保存的追番条件。"
		})
	}()
}

func (s *State) pauseSubscription(id string) {
	if s.Core == nil {
		return
	}
	sub, ok := s.subscription(id)
	if !ok {
		return
	}
	s.runAction(func() error { return s.Core.SetPaused(s.Ctx, sub.ID, !sub.Paused) }, "追番状态已更新")
}

func (s *State) removeSubscription(id string) {
	if s.Busy {
		return
	}
	sub, ok := s.subscription(id)
	if !ok {
		return
	}
	title := s.anime(sub.AnimeID).Title
	message := "已取消追番《" + title + "》。已下载文件保留，停止检查更新。"
	if s.Core == nil {
		s.Subscriptions = slices.DeleteFunc(s.Subscriptions, func(candidate Subscription) bool { return candidate.ID == id })
		s.invalidateSubscriptionStatsCache()
		s.recomputeWatchSummaries()
		s.undoNotice = message
		s.undoFocusPending = true
		s.undoAction = func() {
			if _, exists := s.subscription(id); !exists {
				s.Subscriptions = append(s.Subscriptions, sub)
				s.invalidateSubscriptionStatsCache()
				s.recomputeWatchSummaries()
			}
			s.undoAction, s.undoNotice = nil, "已恢复追番"
			s.undoFocusPending = true
		}
		if s.Page == "episodes" && s.LibraryID == id {
			s.enterPage("following")
		}
		return
	}
	s.runUndoableAction(func() (func() (string, error), error) {
		removed, err := s.Core.RemoveSubscriptionWithUndo(s.Ctx, id)
		return func() (string, error) {
			err := s.Core.RestoreSubscription(s.Ctx, removed)
			if errors.Is(err, core.ErrExists) {
				err = errors.New("该番剧已重新追番，无法恢复之前的追番设置。")
			} else if errors.Is(err, core.ErrStale) {
				err = errors.New("原下载任务已发生变化，无法恢复之前的追番记录。")
			}
			return "已恢复追番", err
		}, err
	}, message, func() {
		if s.Page == "episodes" && s.LibraryID == id {
			s.enterPage("following")
		}
	})
}

func (s *State) removeFollowAndFiles(prompt *followRemoval) {
	if s.Busy || s.Core == nil || s.Engine == nil {
		return
	}
	s.Busy = true
	s.SaveError, s.Notice = "", ""
	go func() {
		removed, err := s.Core.RemoveSubscriptionAndTasks(s.Ctx, prompt.id, prompt.hashes, s.removeTransfer)
		s.refreshState()
		s.Update(func() {
			s.Busy = false
			if !removed {
				if errors.Is(err, core.ErrStale) {
					s.SaveError = "下载任务已变化，请重新确认取消追番。"
				} else {
					s.SaveError = err.Error()
				}
				return
			}
			s.undoAction, s.undoNotice, s.undoFocusPending = nil, "", false
			if s.Page == "episodes" && s.LibraryID == prompt.id {
				s.enterPage("following")
			}
			if err != nil {
				s.SaveError = "已取消追番，" + err.Error()
				return
			}
			s.Notice = fmt.Sprintf("已取消追番《%s》，已删除 %d 个任务和本地文件。", prompt.title, len(prompt.hashes))
		})
	}()
}

func (s *State) runUndoableAction(action func() (func() (string, error), error), message string, after func()) {
	if s.Busy {
		return
	}
	s.Busy = true
	go func() {
		undo, err := action()
		s.refreshState()
		s.Update(func() {
			s.Busy = false
			if err != nil {
				s.SaveError = err.Error()
				return
			}
			s.SaveError, s.Notice = "", ""
			s.undoNotice = message
			s.undoFocusPending = true
			s.undoAction = func() { s.runUndo(undo) }
			if after != nil {
				after()
			}
		})
	}()
}

func (s *State) runUndo(undo func() (string, error)) {
	if s.Busy {
		return
	}
	s.Busy = true
	go func() {
		message, err := undo()
		s.refreshState()
		s.Update(func() {
			s.Busy = false
			if err != nil {
				s.SaveError = err.Error()
				return
			}
			s.SaveError = ""
			s.undoAction, s.undoNotice = nil, message
			s.undoFocusPending = true
		})
	}()
}
func (s *State) check(id string) {
	if s.Core == nil || s.Busy {
		return
	}
	if sub, ok := s.subscription(id); !ok || sub.Paused {
		return
	}
	s.Busy = true
	s.SaveError = ""
	s.Notice = "正在检查更新…"
	go func() {
		err := s.Core.Check(s.Ctx, id)
		s.refreshState()
		s.Update(func() {
			s.Busy = false
			s.Notice = ""
			if err != nil {
				s.SaveError = sourceLastErrorMessage(err.Error())
			} else {
				s.SaveError = ""
				s.Notice = "检查更新完成"
			}
		})
	}()
}

func (s *State) retryFailedChecks() {
	if s.Core == nil || s.Busy {
		return
	}
	pending := s.retryableChecks()
	if len(pending) == 0 {
		return
	}
	s.Busy = true
	s.SaveError = ""
	s.Notice = fmt.Sprintf("正在检查 %d 个追番的更新…", len(pending))
	go func() {
		failures := 0
		succeeded := 0
		unsavedError := ""
		for _, id := range pending {
			if err := s.Core.Check(s.Ctx, id); err != nil {
				failures++
				if unsavedError == "" {
					check, readErr := s.Core.CheckStatus(id)
					if readErr != nil || check.LastError != err.Error() {
						unsavedError = sourceLastErrorMessage(err.Error())
					}
				}
			} else {
				succeeded++
			}
		}
		s.refreshState()
		s.Update(func() {
			s.Busy = false
			switch {
			case failures == 0:
				s.SaveError = ""
				s.Notice = fmt.Sprintf("已检查 %d 个追番的更新。", len(pending))
			case succeeded == 0:
				s.Notice = ""
				s.SaveError = fmt.Sprintf("%d 个追番检查失败，请打开对应剧集库查看原因并重试。", failures)
			default:
				s.Notice = fmt.Sprintf("已检查 %d 个追番，%d 个仍需重试。", len(pending), failures)
				s.SaveError = fmt.Sprintf("%d 个追番检查失败，请打开对应剧集库查看原因并重试。", failures)
			}
			if unsavedError != "" {
				s.SaveError += "首次错误：" + unsavedError
			}
		})
	}()
}

const (
	followButtonKey = "start-follow"
	allDownloadsKey = "pause-all"
)

func batchButtonKey(group *downloadQueueGroup) string {
	if group == nil {
		return allDownloadsKey
	}
	return "pause-group-" + group.animeID
}

type taskAction string

const (
	transferAction    taskAction = "pause"
	retryAction       taskAction = "retry"
	stopSharingAction taskAction = "stop-seed"
	playAction        taskAction = "play"
)

func (a taskAction) key(id string) string {
	return string(a) + "-" + id
}

type pendingTaskAction struct {
	kind taskAction
	text string
}

// Busy also protects window shutdown and operations that replace the task list.
// Independent task controls only need to exclude work on the same transfer.
func (s *State) exclusiveBusy() bool {
	return s.Busy && len(s.pendingTasks) == 0
}

func (s *State) taskBusy(id string) bool {
	_, pending := s.pendingTasks[id]
	return pending || s.exclusiveBusy()
}

func (s *State) taskLabel(id string, kind taskAction, label string) string {
	if pending := s.pendingTasks[id]; pending.kind == kind {
		return pending.text
	}
	return label
}

func (s *State) runTaskAction(id string, kind taskAction, pending string, action func() error, message string) {
	if s.taskBusy(id) {
		return
	}
	if s.pendingTasks == nil {
		s.pendingTasks = make(map[string]pendingTaskAction)
	}
	s.pendingTasks[id] = pendingTaskAction{kind: kind, text: pending}
	s.dispatchAction(id, action, message)
}

func (s *State) runAction(action func() error, message string) {
	s.runButtonAction("", "", action, message)
}

func (s *State) actionLabel(key, label string) string {
	if key == s.pendingActionKey {
		return s.pendingActionText
	}
	return label
}

func (s *State) runButtonAction(key, pending string, action func() error, message string) {
	if s.Busy {
		return
	}
	s.pendingActionKey, s.pendingActionText = key, pending
	s.dispatchAction("", action, message)
}

func (s *State) dispatchAction(taskID string, action func() error, message string) {
	if !s.Busy {
		s.SaveError = ""
	}
	s.Busy = true
	go func() {
		err := action()
		s.refreshState()
		s.Update(func() {
			delete(s.pendingTasks, taskID)
			s.Busy = len(s.pendingTasks) > 0
			s.pendingActionKey, s.pendingActionText = "", ""
			if err != nil {
				if s.SaveError != "" {
					s.SaveError += "\n"
				}
				s.SaveError += err.Error()
			} else {
				s.Notice = message
			}
		})
	}()
}

func (s *State) revealDownload(index int) {
	if s.Busy || index < 0 || index >= len(s.Downloads) {
		return
	}
	d := s.Downloads[index]
	if s.Engine == nil || s.RevealFile == nil {
		if s.OpenFolder != nil && d.Folder != "" {
			s.OpenFolder(d.Folder)
		}
		return
	}
	s.Busy, s.SaveError = true, ""
	go func() {
		target := ""
		if files, err := s.Engine.PlayableFiles(d.ID); err == nil {
			for _, path := range files {
				if isPlayableMedia(path) {
					target = path
					break
				}
			}
		}
		if target == "" {
			if files, err := s.Engine.DownloadFiles(d.ID); err == nil {
				for _, f := range files {
					if f.Path != "" {
						target = f.Path
						break
					}
				}
			}
		}
		s.Update(func() {
			s.Busy = false
			switch {
			case target != "" && s.RevealFile != nil:
				s.RevealFile(target)
			case d.Folder != "" && s.OpenFolder != nil:
				s.OpenFolder(d.Folder)
			default:
				s.SaveError = "未找到可定位的文件或文件夹"
			}
		})
	}()
}
func (s *State) openFiles(index int) {
	if s.Engine == nil || index < 0 || index >= len(s.Downloads) {
		return
	}
	d := s.Downloads[index]
	s.FilesOpen, s.FilesID, s.FilesError = true, d.ID, ""
	s.Files, s.FilesLoading = nil, true
	s.filesRevision++
	revision := s.filesRevision
	go func() {
		files, err := s.Engine.DownloadFiles(d.ID)
		s.Update(func() {
			if revision != s.filesRevision {
				return
			}
			if err != nil {
				s.FilesError = err.Error()
			} else {
				s.Files = files
			}
			s.FilesLoading = false
		})
	}()
}
func (s *State) pauseDownload(index int) {
	if s.Engine == nil || index < 0 || index >= len(s.Downloads) {
		return
	}
	d := s.Downloads[index]
	if d.Paused || d.Stopped {
		s.runTaskAction(d.ID, transferAction, "恢复中", func() error { return s.Engine.Resume(d.ID) }, "已恢复下载")
		return
	}
	s.runTaskAction(d.ID, transferAction, "暂停中", func() error { return s.Engine.Pause(d.ID) }, "已暂停下载")
}

func (s *State) retryDownload(index int) {
	if s.Engine == nil || index < 0 || index >= len(s.Downloads) {
		return
	}
	download := s.Downloads[index]
	id := download.ID
	s.runTaskAction(id, retryAction, "重试中", func() error {
		if download.NeedsManualRetry {
			return s.Core.RetryTask(s.Ctx, id)
		}
		err := s.Engine.Resume(id)
		if err == downloader.ErrNotFound {
			return s.Core.RetryPending(s.Ctx)
		}
		var conflict *downloader.FileConflictError
		if errors.As(err, &conflict) {
			return errors.New(core.FileConflictMessage(conflict.Path, conflict.Unowned()))
		}
		return err
	}, "已重试下载")
}

func (s *State) deleteConflictAndRetry(download Download) {
	engine, ok := s.Engine.(conflictRecoveryEngine)
	if !ok || !download.UnownedFile || download.ConflictPath == "" {
		return
	}
	s.runTaskAction(download.ID, retryAction, "处理中", func() error {
		var err error
		if download.NeedsManualRetry {
			err = s.Core.RetryTaskAfterDeletingConflict(s.Ctx, download.ID, download.Folder, download.ConflictPath, func(task core.DownloadTask, path string) error {
				return engine.DeleteUnownedConflict(task.Hash, task.Directory, download.Folder, path)
			})
		} else {
			err = engine.DeleteUnownedConflictAndResume(download.ID, download.Folder, download.ConflictPath)
		}
		var conflict *downloader.FileConflictError
		if errors.As(err, &conflict) {
			return errors.New(core.FileConflictMessage(conflict.Path, conflict.Unowned()))
		}
		if err != nil {
			return fmt.Errorf("处理文件冲突失败：%w", err)
		}
		return nil
	}, "已处理冲突文件，重新下载")
}
func (s *State) stopDownload(index int) {
	if s.Engine == nil || index < 0 || index >= len(s.Downloads) {
		return
	}
	id := s.Downloads[index].ID
	s.runTaskAction(id, stopSharingAction, "停止中", func() error { return s.Engine.Stop(id) }, "已停止分享")
}

// removeDownload drops a task for good: the engine deletes the transfer and
// its files, and core forgets the delivery so neither the scheduler nor a
// restart brings it back. A task the engine never admitted (a submission that
// kept failing) has nothing on disk to remove, so its ErrNotFound is fine.
func (s *State) removeDownload(id string, redownload bool) {
	if s.Core == nil || s.Engine == nil {
		return
	}
	index := slices.IndexFunc(s.Downloads, func(d Download) bool { return d.ID == id })
	if index < 0 {
		return
	}
	message := "已删除任务"
	if redownload {
		message = "已删除任务，将重新下载"
	}
	s.runAction(func() error {
		return s.removeDownloadTask(id, redownload)
	}, message)
}

func (s *State) removeDownloadGroup(batch *downloadGroupRemoval) {
	if s.Core == nil || s.Engine == nil {
		return
	}
	s.Notice = ""
	s.runAction(func() error {
		var firstErr error
		failed := 0
		for _, id := range batch.ids {
			if err := s.removeDownloadTask(id, false); err != nil {
				failed++
				if firstErr == nil {
					firstErr = err
				}
			}
		}
		if firstErr != nil {
			return fmt.Errorf("已删除 %d 个下载任务和文件，另有 %d 个删除未完全成功：%w",
				len(batch.ids)-failed, failed, firstErr)
		}
		return nil
	}, fmt.Sprintf("已删除 %d 个下载任务", len(batch.ids)))
}

func (s *State) removeDownloadTask(id string, redownload bool) error {
	return s.Core.RemoveTask(s.Ctx, id, redownload, func() (bool, error) {
		return s.removeTransfer(id)
	})
}

func (s *State) removeTransfer(id string) (bool, error) {
	err := s.Engine.Remove(id)
	if errors.Is(err, downloader.ErrNotFound) {
		return true, nil
	}
	return err == nil || errors.Is(err, downloader.ErrRemoveCleanup), err
}

func (s *State) changeDownloadBatch(group *downloadQueueGroup, pause bool) {
	if s.Engine == nil || s.Busy {
		return
	}
	var queued, ids []string
	for _, d := range s.Downloads {
		if group != nil && d.AnimeID != group.animeID {
			continue
		}
		if !pause {
			if downloadCanResume(d) {
				ids = append(ids, d.ID)
			}
			continue
		}
		state := downloadState(d)
		if !downloadCanPause(state) {
			continue
		}
		if state == downloadsQueued {
			queued = append(queued, d.ID)
		} else {
			ids = append(ids, d.ID)
		}
	}
	// Pause waiting tasks before a freed slot lets them start transferring.
	ids = append(queued, ids...)
	if len(ids) == 0 {
		return
	}
	verb := "暂停"
	if !pause {
		verb = "恢复"
	}
	s.Notice = ""
	s.runButtonAction(batchButtonKey(group), verb+"中", func() error {
		failed, err := s.batchDownloadIntent(ids, pause)
		if err != nil {
			return fmt.Errorf("已%s %d 个下载任务，另有 %d 个%s未完全成功：%w", verb, len(ids)-failed, failed, verb, err)
		}
		return nil
	}, fmt.Sprintf("已%s %d 个下载任务", verb, len(ids)))
}

func (s *State) batchDownloadIntent(ids []string, paused bool) (int, error) {
	if batch, ok := s.Engine.(interface {
		BatchPause([]string) map[string]error
		BatchResume([]string) map[string]error
	}); ok {
		var failures map[string]error
		if paused {
			failures = batch.BatchPause(ids)
		} else {
			failures = batch.BatchResume(ids)
		}
		var first error
		for _, id := range ids {
			if err := failures[id]; err != nil && first == nil {
				first = err
			}
		}
		return len(failures), first
	}
	var first error
	failed := 0
	for _, id := range ids {
		var err error
		if paused {
			err = s.Engine.Pause(id)
		} else {
			err = s.Engine.Resume(id)
		}
		if err != nil {
			failed++
			if first == nil {
				first = err
			}
		}
	}
	return failed, first
}
func (s *State) downloadSpeed() float64 {
	return s.downloadStatsSnapshot().totalDownSpeed
}
func (s *State) uploadSpeed() float64 {
	return s.downloadStatsSnapshot().totalUpSpeed
}
