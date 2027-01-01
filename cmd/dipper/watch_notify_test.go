package main

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/steampixel007/Dipper/internal/core"
	"github.com/steampixel007/Dipper/internal/downloader"
	"github.com/steampixel007/Dipper/internal/player"
	"github.com/steampixel007/Dipper/internal/source"
)

func TestUIEpisodeLibraryWatchProgressAndContinuePlay(t *testing.T) {
	s := uiFixture(t, "episodes")
	s.LibraryID = s.Subscriptions[0].ID
	folder := s.Subscriptions[0].Folder
	videoPath := filepath.Join(folder, "ep02.mkv")
	s.Engine = &playTestEngine{files: []string{videoPath}}
	s.DetectPlayer = func(string, string) player.Detected {
		return player.Detected{Kind: player.KindMPV, Path: "/usr/bin/mpv", Auto: true}
	}

	var launchedOpts []player.LaunchOptions
	s.LaunchPlayer = func(target player.Detected, opts player.LaunchOptions) (*player.Session, error) {
		launchedOpts = append(launchedOpts, opts)
		return nil, nil
	}
	updates := make(chan func(), 8)
	s.Update = func(fn func()) { updates <- fn }

	s.Downloads = []Download{
		{ID: "ep-1", AnimeID: s.AnimeID, Episode: "01", Title: "星海旅记 - 01.mkv", Folder: folder, Progress: 1, Watched: true},
		{ID: "ep-2", AnimeID: s.AnimeID, Episode: "02", Title: "星海旅记 - 02.mkv", Folder: folder, Progress: 1, WatchPosSec: 754, WatchDurSec: 1440, LastPlayedAt: time.Now()},
		{ID: "ep-3", AnimeID: s.AnimeID, Episode: "03", Title: "星海旅记 - 03.mkv", Folder: folder, Progress: 1},
	}

	tt := newTestUIWith(t, s.view, 1320, 860, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	uiRequireText(t, tt, "未看 2 集", "继续观看 第 2 集 · 12:34", "看到 12:34 / 24:00", "已看", "重播", "继续播放")

	// Clicking the hero primary CTA resumes episode 2 at 754 seconds via mpv.
	uiClick(t, tt, "继续观看 第 2 集 · 12:34")
	uiRequireText(t, tt, "打开中")
	drainUpdates := func() {
		deadline := time.NewTimer(3 * time.Second)
		defer deadline.Stop()
		for {
			select {
			case fn := <-updates:
				fn()
				if !s.Busy {
					return
				}
			case <-deadline.C:
				t.Fatal("timed out waiting for playback action")
			}
		}
	}
	drainUpdates()
	if len(launchedOpts) != 1 || launchedOpts[0].FilePath != videoPath || launchedOpts[0].ResumeSec != 754 {
		t.Fatalf("launch opts = %+v, want file=%q resume=754", launchedOpts, videoPath)
	}

	// Simulate mpv reporting that episode 2 finished (>=90%): UI advances to episode 3.
	launchedOpts[0].OnProgress(player.Progress{PositionSec: 0, DurationSec: 1440, Watched: true, Final: true})
	select {
	case fn := <-updates:
		fn()
	case <-time.After(3 * time.Second):
		t.Fatal("missing UI update after mpv watched callback")
	}
	tt.Frame()
	uiRequireText(t, tt, "未看 1 集", "观看 第 3 集")

	// Clicking 全部标为已看 marks episode 3 watched and displays 已追平.
	uiClick(t, tt, "更多操作")
	uiClick(t, tt, "全部标为已看")
	tt.Frame()
	uiRequireText(t, tt, "已追平")
	if s.unwatchedDownloads(s.AnimeID) != 0 {
		t.Fatalf("unwatched count = %d, want 0 after 全部标为已看", s.unwatchedDownloads(s.AnimeID))
	}
}

func TestUIEpisodeLibraryMarkWatchedUpToAndDefaultFallback(t *testing.T) {
	s := uiFixture(t, "episodes")
	s.LibraryID = s.Subscriptions[0].ID
	folder := s.Subscriptions[0].Folder
	s.Engine = &playTestEngine{files: []string{filepath.Join(folder, "ep03.mkv")}}
	var playedPath string
	s.PlayFile = func(path string) error { playedPath = path; return nil }
	updates := make(chan func(), 8)
	s.Update = func(fn func()) { updates <- fn }
	s.Downloads = []Download{
		{ID: "ep-1", AnimeID: s.AnimeID, Episode: "01", Title: "星海旅记 - 01.mkv", Folder: folder, Progress: 1},
		{ID: "ep-2", AnimeID: s.AnimeID, Episode: "02", Title: "星海旅记 - 02.mkv", Folder: folder, Progress: 1},
		{ID: "ep-3", AnimeID: s.AnimeID, Episode: "03", Title: "星海旅记 - 03.mkv", Folder: folder, Progress: 1},
	}

	tt := newTestUIWith(t, s.view, 1320, 860, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})

	// Mark up to episode 2 watched via 管理 menu: ep-1 and ep-2 become watched, ep-3 stays unwatched.
	uiClick(t, tt, "剧集操作 ep-2")
	uiClick(t, tt, "标记至此已看")
	if !s.Downloads[0].Watched || !s.Downloads[1].Watched || s.Downloads[2].Watched {
		t.Fatalf("watched states after 标记至此已看 = [%v %v %v], want [true true false]", s.Downloads[0].Watched, s.Downloads[1].Watched, s.Downloads[2].Watched)
	}
	uiClick(t, tt, "撤销")
	if s.Downloads[0].Watched || s.Downloads[1].Watched || s.Downloads[2].Watched {
		t.Fatal("undo failed to restore the unwatched episodes")
	}

	// Without mpv detected, clicking play uses PlayFile fallback and marks ep-3 watched automatically.
	uiClick(t, tt, "播放 ep-3")
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	for s.Busy || !s.Downloads[2].Watched {
		select {
		case fn := <-updates:
			fn()
		case <-deadline.C:
			t.Fatalf("fallback playback did not complete and mark watched: busy=%v watched=%v played=%q", s.Busy, s.Downloads[2].Watched, playedPath)
		}
	}
	if playedPath == "" {
		t.Fatal("PlayFile was not called in default player fallback")
	}
}

func TestUIBatchWatchUndoRestoresResumePosition(t *testing.T) {
	s := uiFixture(t, "episodes")
	s.LibraryID = s.Subscriptions[0].ID
	s.Downloads = []Download{{ID: "resume", AnimeID: s.AnimeID, Episode: "01", Progress: 1, WatchPosSec: 420, WatchDurSec: 1440}}
	tt := newTestUI(t, s.view, 1320, 860)
	uiClick(t, tt, "更多操作")
	uiClick(t, tt, watchText.markAllWatched)
	uiClick(t, tt, "撤销")
	if d := s.Downloads[0]; d.Watched || d.WatchPosSec != 420 || d.WatchDurSec != 1440 {
		t.Fatalf("undo did not restore playback: %+v", d)
	}
	uiRequireText(t, tt, "看到 7:00 / 24:00")
}

func TestUIFollowingUnwatchedSortingFilterAndMarkAllWatched(t *testing.T) {
	s := uiFixture(t, "following")
	now := time.Date(2026, 12, 2, 22, 0, 0, 0, time.UTC)
	s.Subscriptions = []Subscription{
		{ID: "sub-caughtup", AnimeID: "render-1", GroupName: "追平组", Completed: 1},
		{ID: "sub-old", AnimeID: "render-2", GroupName: "旧更新组", Completed: 2, LastCompletedAt: now.Add(-2 * time.Hour)},
		{ID: "sub-new", AnimeID: "render-3", GroupName: "新更新组", Completed: 1, LastCompletedAt: now},
	}
	s.Downloads = []Download{
		{ID: "d1", AnimeID: "render-1", Episode: "01", Progress: 1, Watched: true},
		{ID: "d2", AnimeID: "render-2", Episode: "01", Progress: 1, CompletedAt: now.Add(-3 * time.Hour)},
		{ID: "d3", AnimeID: "render-2", Episode: "02", Progress: 1, CompletedAt: now.Add(-2 * time.Hour)},
		{ID: "d4", AnimeID: "render-3", Episode: "05", Progress: 1, CompletedAt: now},
	}
	s.recomputeWatchSummaries()

	tt := newTestUIWith(t, s.view, 1320, 860, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	uiRequireText(t, tt, "3 未看", "待看 3", "未看 2 集", "未看 1 集", "已追平")

	// Newest unwatched (render-3) floats before older unwatched (render-2), which floats before caught-up (render-1).
	posNew, okNew := tt.Find("打开追番 新更新组")
	posOld, okOld := tt.Find("打开追番 旧更新组")
	posCaught, okCaught := tt.Find("打开追番 追平组")
	if !okNew || !okOld || !okCaught {
		t.Fatalf("missing follow tiles: new=%v old=%v caught=%v", okNew, okOld, okCaught)
	}
	if posNew.X > posOld.X || posOld.X > posCaught.X {
		t.Fatalf("follow tile order wrong: new.X=%.0f old.X=%.0f caught.X=%.0f", posNew.X, posOld.X, posCaught.X)
	}

	// Clicking 待看 filter hides caught-up anime.
	uiClick(t, tt, "待看 3")
	tt.Frame()
	if tt.HasText("打开追番 追平组") {
		t.Fatal("待看 filter still renders caught-up anime")
	}
	uiRequireText(t, tt, "2 部追番")
	if tt.HasText(watchText.markAllWatched) {
		t.Fatal("My Follows toolbar should not expose global 全部标为已看")
	}

	// Marking all remaining followed episodes watched shows the caught-up empty state for 待看.
	s.markAllWatched("")
	tt.Frame()
	uiRequireText(t, tt, "所有已下载剧集都已追平", "查看全部追番")

	uiClick(t, tt, "查看全部追番")
	tt.Frame()
	uiRequireText(t, tt, "3 部追番")
}

func TestDownloadCompletionNotificationTransitionBatchingAndClick(t *testing.T) {
	dir := t.TempDir()
	s := newState(dir)
	s.notifyDebounce = 0
	s.KnownAnime["a1"] = Anime{ID: "a1", Title: "星海旅记"}
	sub := core.Subscription{
		ID:    "sub-1",
		Anime: core.Anime{ID: "a1", Title: "星海旅记"},
		Group: core.Group{ID: "g1", Name: "字幕组"},
	}

	var sent []downloadNotice
	s.SendNotification = func(n downloadNotice) { sent = append(sent, n) }

	h1 := "1111111111111111111111111111111111111111"
	h2 := "2222222222222222222222222222222222222222"
	h3 := "3333333333333333333333333333333333333333"
	baseState := core.State{
		Subscriptions: []core.Subscription{sub},
		Tasks: []core.TaskRecord{
			{Task: core.DownloadTask{Hash: h1, AnimeID: "a1", Resource: core.Resource{Title: "星海旅记 - 01.mkv"}}},
			{Task: core.DownloadTask{Hash: h2, AnimeID: "a1", Resource: core.Resource{Title: "星海旅记 - 02.mkv"}}},
			{Task: core.DownloadTask{Hash: h3, AnimeID: "a1", Resource: core.Resource{Title: "星海旅记 - 03.mkv"}}},
		},
	}

	// Startup snapshot: h1 is already complete -> must NOT fire a desktop notification.
	s.project(baseState, []downloader.Snapshot{
		{ID: h1, Progress: 1, Complete: true},
		{ID: h2, Progress: 0.5},
		{ID: h3, Progress: 0.2},
	})
	if len(sent) != 0 {
		t.Fatalf("startup baseline fired notifications: %+v", sent)
	}

	// Live transition: h2 completes -> single episode notification fires.
	s.project(baseState, []downloader.Snapshot{
		{ID: h1, Progress: 1, Complete: true},
		{ID: h2, Progress: 1, Complete: true},
		{ID: h3, Progress: 0.4},
	})
	if len(sent) != 1 || sent[0].Title != "《星海旅记》已下载完成" || sent[0].SubscriptionID != "sub-1" {
		t.Fatalf("single completion notice = %+v", sent)
	}

	// Clicking notification restores window and opens that anime's episode library.
	windowShown := false
	s.ShowWindow = func() { windowShown = true }
	s.handleNotificationClick(sent[0].AnimeID, sent[0].SubscriptionID)
	if !windowShown || s.Page != "episodes" || s.LibraryID != "sub-1" {
		t.Fatalf("after notification click: shown=%v page=%q library=%q", windowShown, s.Page, s.LibraryID)
	}

	// Batching: two completions buffered before flush collapse into one notice.
	sent = nil
	s.notifyDebounce = time.Hour
	s.enqueueDownloadNotification(Download{ID: h2, AnimeID: "a1", Episode: "02"})
	s.enqueueDownloadNotification(Download{ID: h3, AnimeID: "a1", Episode: "03"})
	s.flushNotifyBatch("a1")
	if len(sent) != 1 || sent[0].Title != "《星海旅记》已下载完成 2 集" {
		t.Fatalf("batched notice = %+v, want 2-episode summary", sent)
	}
	s.cancelNotifyTimers()

	// Disabling notifications suppresses future completion alerts.
	sent = nil
	s.notifyDebounce = 0
	s.NotifyDownloadComplete = false
	s.project(baseState, []downloader.Snapshot{
		{ID: h1, Progress: 1, Complete: true},
		{ID: h2, Progress: 1, Complete: true},
		{ID: h3, Progress: 1, Complete: true},
	})
	if len(sent) != 0 {
		t.Fatalf("disabled notification still fired: %+v", sent)
	}
}

func TestPlayerAndNotificationPreferencesPersist(t *testing.T) {
	dir := t.TempDir()
	s := newState(dir)
	s.Source = source.New("http://127.0.0.1")
	s.DetectPlayer = func(_ string, custom string) player.Detected {
		if custom == "/opt/mpv" {
			return player.Detected{Kind: player.KindMPV, Path: custom}
		}
		return player.Detected{}
	}

	s.setPlayerMode(player.ModeMPV)
	s.playerPathDraft = "/opt/mpv"
	s.savePlayerPath()
	s.setNotifyDownloadComplete(false)
	s.setNotifySilent(true)

	reloaded := newState(dir)
	reloaded.Source = source.New("http://127.0.0.1")
	if err := reloaded.loadPreferences(); err != nil {
		t.Fatalf("loadPreferences: %v", err)
	}
	if reloaded.PlayerMode != player.ModeMPV || reloaded.PlayerPath != "/opt/mpv" {
		t.Fatalf("reloaded player prefs = (%q, %q), want (mpv, /opt/mpv)", reloaded.PlayerMode, reloaded.PlayerPath)
	}
	if reloaded.NotifyDownloadComplete || !reloaded.NotifySilent {
		t.Fatalf("reloaded notify prefs = (enabled=%v, silent=%v), want (false, true)", reloaded.NotifyDownloadComplete, reloaded.NotifySilent)
	}

	// Verify core.WatchRecord persists through State.recordWatchProgress end-to-end.
	kernel, err := core.Open(filepath.Join(dir, "core.db"), core.Options{
		DownloadRoot:     filepath.Join(dir, "dl"),
		DisableScheduler: true,
	})
	if err != nil {
		t.Fatalf("core.Open: %v", err)
	}
	defer kernel.Close()

	reloaded.Core = kernel
	reloaded.Ctx = context.Background()
	reloaded.Engine = &playTestEngine{}
	const hash = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	reloaded.recordWatchProgress(hash, "", "", 420, 1440, false)
	snap, err := kernel.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(snap.Watch) != 1 || snap.Watch[0].PositionSec != 420 {
		t.Fatalf("persisted watch = %+v, want pos=420", snap.Watch)
	}
}

func TestShutdownFlushesActivePlayerBeforeCancellingCore(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "core.db")
	kernel, err := core.Open(dbPath, core.Options{
		DownloadRoot:     filepath.Join(dir, "dl"),
		DisableScheduler: true,
	})
	if err != nil {
		t.Fatalf("core.Open: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	s := newState(dir)
	s.Ctx = ctx
	s.Core = kernel
	s.Engine = &playTestEngine{}
	s.PlayerManager = player.NewManager()

	const hash = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	client, server := net.Pipe()
	defer server.Close()

	firstWritten := make(chan struct{}, 1)
	sess := s.PlayerManager.TrackConn(ctx, client, func(p player.Progress) {
		s.recordWatchProgress(hash, "", "", p.PositionSec, p.DurationSec, p.Watched)
		if p.PositionSec == 100 {
			select {
			case firstWritten <- struct{}{}:
			default:
			}
		}
	})

	reader := bufio.NewReader(server)
	for i := 0; i < 6; i++ {
		if _, err := reader.ReadString('\n'); err != nil {
			t.Fatalf("read observe cmd %d: %v", i, err)
		}
	}
	_, _ = io.WriteString(server, `{"event":"property-change","name":"duration","data":1440}`+"\n")
	_, _ = io.WriteString(server, `{"event":"property-change","name":"time-pos","data":100}`+"\n")
	select {
	case <-firstWritten:
	case <-time.After(3 * time.Second):
		t.Fatal("initial throttled write did not occur")
	}

	// Send an updated position inside the 5-second throttle window (unflushed in memory).
	_, _ = io.WriteString(server, `{"event":"property-change","name":"time-pos","data":625}`+"\n")
	// Send a benign dummy property so the previous line has been fully processed by trackIPC.
	_, _ = io.WriteString(server, `{"event":"property-change","name":"pause","data":false}`+"\n")

	// Shutdown must flush 625s BEFORE cancelling ctx and closing core.
	shutdownApp(s, cancel, kernel, nil)
	select {
	case <-sess.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("session did not exit after shutdown")
	}

	reopened, err := core.Open(dbPath, core.Options{
		DownloadRoot:     filepath.Join(dir, "dl"),
		DisableScheduler: true,
	})
	if err != nil {
		t.Fatalf("reopen core: %v", err)
	}
	defer reopened.Close()

	snap, err := reopened.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(snap.Watch) != 1 || snap.Watch[0].PositionSec != 625 {
		t.Fatalf("persisted watch after shutdown = %+v, want final flushed pos=625", snap.Watch)
	}
}

func TestSingleFileResumeSharedBetweenEpisodeRowAndFilesDialog(t *testing.T) {
	s := uiFixture(t, "episodes")
	s.LibraryID = s.Subscriptions[0].ID
	folder := s.Subscriptions[0].Folder
	videoPath := filepath.Join(folder, "ep01.mkv")
	subPath := filepath.Join(folder, "ep01.ass")
	s.Engine = &playTestEngine{files: []string{videoPath}}
	s.DetectPlayer = func(string, string) player.Detected {
		return player.Detected{Kind: player.KindMPV, Path: "/usr/bin/mpv", Auto: true}
	}
	var launched []player.LaunchOptions
	s.LaunchPlayer = func(_ player.Detected, opts player.LaunchOptions) (*player.Session, error) {
		launched = append(launched, opts)
		return nil, nil
	}
	updates := make(chan func(), 8)
	s.Update = func(fn func()) { updates <- fn }
	drain := func() {
		deadline := time.NewTimer(3 * time.Second)
		defer deadline.Stop()
		for s.Busy {
			select {
			case fn := <-updates:
				fn()
			case <-deadline.C:
				t.Fatal("timed out waiting for playback action")
			}
		}
	}

	const hash = "cccccccccccccccccccccccccccccccccccccccc"
	s.Downloads = []Download{
		{ID: hash, AnimeID: s.AnimeID, Episode: "01", Title: "星海旅记 - 01.mkv", Folder: folder, Progress: 1, WatchPosSec: 512, WatchDurSec: 1440},
	}
	s.WatchByFile = map[string]core.WatchRecord{
		watchFileLookupKey(hash, ""):         {TaskHash: hash, PositionSec: 512, DurationSec: 1440},
		watchFileLookupKey(hash, "ep01.mkv"): {TaskHash: hash, FileKey: "ep01.mkv", PositionSec: 90, DurationSec: 1440},
	}
	s.FilesOpen = true
	s.FilesID = hash
	s.Files = []downloader.DownloadedFile{
		{Path: videoPath, Size: 500_000_000},
		{Path: subPath, Size: 50_000},
	}

	tt := newTestUIWith(t, s.view, 1320, 860, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	uiRequireText(t, tt, "看到 8:32")

	// Playing via "播放此文件" must resume at the task-level 512s position, not 0 or stale 90s.
	uiClick(t, tt, "播放此文件 "+videoPath)
	drain()
	tt.Frame()
	if len(launched) != 1 || launched[0].ResumeSec != 512 {
		t.Fatalf("launched from files dialog = %+v, want ResumeSec=512", launched)
	}

	// Marking the episode watched from the episode row supersedes any older file-level record.
	s.setEpisodeWatched(0, true)
	tt.Frame()
	uiRequireText(t, tt, "已看")
	uiClick(t, tt, "播放此文件 "+videoPath)
	drain()
	if len(launched) != 2 || launched[1].ResumeSec != 0 {
		t.Fatalf("launched after marking watched = %+v, want ResumeSec=0", launched)
	}
}

func TestTransientDownloadErrorDoesNotReannounceCompletedEpisodes(t *testing.T) {
	s := newState(t.TempDir())
	s.notifyDebounce = 0
	s.KnownAnime["a1"] = Anime{ID: "a1", Title: "星海旅记"}
	sub := core.Subscription{
		ID:    "sub-1",
		Anime: core.Anime{ID: "a1", Title: "星海旅记"},
		Group: core.Group{ID: "g1", Name: "字幕组"},
	}
	const h1 = "4444444444444444444444444444444444444444"
	baseState := core.State{
		Subscriptions: []core.Subscription{sub},
		Tasks: []core.TaskRecord{
			{Task: core.DownloadTask{Hash: h1, AnimeID: "a1", Resource: core.Resource{Title: "星海旅记 - 01.mkv"}}},
		},
	}

	var sent []downloadNotice
	s.SendNotification = func(n downloadNotice) { sent = append(sent, n) }

	// Baseline: already complete at startup.
	s.project(baseState, []downloader.Snapshot{{ID: h1, Progress: 1, Complete: true}})
	if len(sent) != 0 {
		t.Fatalf("startup fired notifications: %+v", sent)
	}

	// Transient checkpoint error attaches Error to completed snapshot.
	s.project(baseState, []downloader.Snapshot{{ID: h1, Progress: 1, Complete: true, Error: "checkpoint write failed"}})
	// Transient error clears on the next sample: must NOT re-announce h1.
	s.project(baseState, []downloader.Snapshot{{ID: h1, Progress: 1, Complete: true}})
	if len(sent) != 0 {
		t.Fatalf("transient error recovery re-announced existing completed episode: %+v", sent)
	}

	// Genuine redownload drops progress below 1 and then finishes: MUST announce.
	s.project(baseState, []downloader.Snapshot{{ID: h1, Progress: 0.25}})
	s.project(baseState, []downloader.Snapshot{{ID: h1, Progress: 1, Complete: true}})
	if len(sent) != 1 {
		t.Fatalf("genuine redownload completion notices = %d, want 1", len(sent))
	}
}

func TestFollowsMarkAllWatchedSkipsUnsubscribedDownloads(t *testing.T) {
	s := uiFixture(t, "following")
	s.Subscriptions = []Subscription{
		{ID: "sub-1", AnimeID: "render-1", GroupName: "追番组", Completed: 1},
	}
	s.Downloads = []Download{
		{ID: "followed-ep", AnimeID: "render-1", Episode: "01", Progress: 1},
		{ID: "unfollowed-ep", AnimeID: "render-2", Episode: "01", Progress: 1},
	}
	s.recomputeWatchSummaries()

	tt := newTestUIWith(t, s.view, 1320, 860, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	if tt.HasText(watchText.markAllWatched) {
		t.Fatal("My Follows toolbar should not expose global 全部标为已看")
	}
	s.markAllWatched("")
	tt.Frame()

	if !s.Downloads[0].Watched {
		t.Fatal("followed anime episode was not marked watched")
	}
	if s.Downloads[1].Watched {
		t.Fatal("unsubscribed anime download was unexpectedly marked watched by My Follows batch action")
	}
}

func TestMultiVideoPrimaryFileResumeSharedBetweenRowAndFilesDialog(t *testing.T) {
	s := uiFixture(t, "episodes")
	s.LibraryID = s.Subscriptions[0].ID
	folder := s.Subscriptions[0].Folder
	ep1 := filepath.Join(folder, "ep01.mkv")
	ep2 := filepath.Join(folder, "ep02.mkv")
	s.Engine = &playTestEngine{files: []string{ep1, ep2}}
	s.DetectPlayer = func(string, string) player.Detected {
		return player.Detected{Kind: player.KindMPV, Path: "/usr/bin/mpv", Auto: true}
	}
	var launched []player.LaunchOptions
	s.LaunchPlayer = func(_ player.Detected, opts player.LaunchOptions) (*player.Session, error) {
		launched = append(launched, opts)
		return nil, nil
	}
	updates := make(chan func(), 8)
	s.Update = func(fn func()) { updates <- fn }

	const hash = "dddddddddddddddddddddddddddddddddddddddd"
	s.Downloads = []Download{
		{ID: hash, AnimeID: s.AnimeID, Episode: "01", Title: "星海旅记 合集", Folder: folder, Progress: 1},
	}

	// 1. Play from episode row -> saves progress at 320s for ep01.mkv AND mirrors to task summary.
	s.playDownload(0)
	drain := func() {
		deadline := time.NewTimer(3 * time.Second)
		defer deadline.Stop()
		for {
			select {
			case fn := <-updates:
				fn()
				if !s.Busy {
					return
				}
			case <-deadline.C:
				t.Fatal("timed out waiting for playback action")
			}
		}
	}
	drain()
	if len(launched) != 1 || launched[0].FilePath != ep1 {
		t.Fatalf("row launch = %+v, want ep1", launched)
	}
	launched[0].OnProgress(player.Progress{PositionSec: 320, DurationSec: 1440})
	select {
	case fn := <-updates:
		fn()
	case <-time.After(3 * time.Second):
		t.Fatal("missing UI update after row progress")
	}

	// 2. Open files dialog: ep01.mkv must show 5:20 and resume at 320s, while ep02.mkv starts at 0.
	s.FilesOpen = true
	s.FilesID = hash
	s.Files = []downloader.DownloadedFile{
		{Path: ep1, Size: 500_000_000},
		{Path: ep2, Size: 500_000_000},
	}
	tt := newTestUIWith(t, s.view, 1320, 860, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	uiRequireText(t, tt, "看到 5:20")

	uiClick(t, tt, "播放此文件 "+ep1)
	drain()
	tt.Frame()
	if len(launched) != 2 || launched[1].ResumeSec != 320 {
		t.Fatalf("files dialog ep1 launch = %+v, want ResumeSec=320", launched)
	}

	// 3. Advance ep01.mkv to 640s from files dialog -> episode row must resume at 640s next time.
	launched[1].OnProgress(player.Progress{PositionSec: 640, DurationSec: 1440})
	select {
	case fn := <-updates:
		fn()
	case <-time.After(3 * time.Second):
		t.Fatal("missing UI update after files dialog ep1 progress")
	}

	// Playing ep02.mkv at 150s must stay isolated and NOT overwrite ep01.mkv or the episode row.
	uiClick(t, tt, "播放此文件 "+ep2)
	drain()
	tt.Frame()
	if len(launched) != 3 || launched[2].ResumeSec != 0 {
		t.Fatalf("files dialog ep2 launch = %+v, want ResumeSec=0", launched)
	}
	launched[2].OnProgress(player.Progress{PositionSec: 150, DurationSec: 1440})
	select {
	case fn := <-updates:
		fn()
	case <-time.After(3 * time.Second):
		t.Fatal("missing UI update after files dialog ep2 progress")
	}

	s.playDownload(0)
	drain()
	if len(launched) != 4 || launched[3].ResumeSec != 640 {
		t.Fatalf("row resume after files dialog updates = %+v, want ResumeSec=640", launched)
	}

	// 4. Marking the task watched clears primary file resume while keeping ep02.mkv untouched.
	s.setEpisodeWatched(0, true)
	s.playDownload(0)
	drain()
	if len(launched) != 5 || launched[4].ResumeSec != 0 {
		t.Fatalf("row replay after mark watched = %+v, want ResumeSec=0", launched)
	}
	tt.Frame()
	uiClick(t, tt, "播放此文件 "+ep1)
	drain()
	tt.Frame()
	if len(launched) != 6 || launched[5].ResumeSec != 0 {
		t.Fatalf("files dialog ep1 after mark watched = %+v, want ResumeSec=0", launched)
	}
	uiClick(t, tt, "播放此文件 "+ep2)
	drain()
	if len(launched) != 7 || launched[6].ResumeSec != 150 {
		t.Fatalf("files dialog ep2 after mark watched = %+v, want isolated ResumeSec=150", launched)
	}

	// 5. Marking the task unwatched also unwatches ep01.mkv so new progress is saved again.
	s.setEpisodeWatched(0, false)
	s.playDownload(0)
	drain()
	launched[7].OnProgress(player.Progress{PositionSec: 222, DurationSec: 1440})
	select {
	case fn := <-updates:
		fn()
	case <-time.After(3 * time.Second):
		t.Fatal("missing UI update after unwatched replay progress")
	}
	if rec := s.WatchByFile[watchFileLookupKey(hash, "ep01.mkv")]; rec.Watched || rec.PositionSec != 222 {
		t.Fatalf("ep01.mkv after unwatch+progress = %+v, want watched=false pos=222", rec)
	}

	// 6. Batch markAllWatched also clears primary file resume.
	s.markAllWatched(s.AnimeID)
	if rec := s.WatchByFile[watchFileLookupKey(hash, "ep01.mkv")]; !rec.Watched || rec.PositionSec != 0 {
		t.Fatalf("ep01.mkv after batch markAllWatched = %+v, want watched=true pos=0", rec)
	}
}

type perTaskPlayEngine struct {
	playTestEngine
	byID map[string][]string
}

func (e *perTaskPlayEngine) PlayableFiles(id string) ([]string, error) {
	if files, ok := e.byID[id]; ok {
		return files, nil
	}
	return nil, io.EOF
}

func collectTestIPCCommands(r io.Reader) (<-chan []any, <-chan struct{}) {
	ch := make(chan []any, 64)
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer close(ch)
		scanner := bufio.NewScanner(r)
		for scanner.Scan() {
			var payload struct {
				Command []any `json:"command"`
			}
			if err := json.Unmarshal(scanner.Bytes(), &payload); err == nil && len(payload.Command) > 0 {
				ch <- payload.Command
			}
		}
	}()
	return ch, done
}

func TestUIPlayBuildsFullAnimePlaylistTracksInPlayerSwitchesAndAutoResumes(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "core.db")
	dlRoot := filepath.Join(dir, "dl")
	animeDir := filepath.Join(dlRoot, "anime-a")
	otherDir := filepath.Join(dlRoot, "anime-b")

	ep1Path := filepath.Join(animeDir, "ep01.mkv")
	ep2Path := filepath.Join(animeDir, "ep02.mkv")
	ep3Path := filepath.Join(animeDir, "ep03.mkv")
	ep4Path := filepath.Join(animeDir, "ep04.mkv")
	otherPath := filepath.Join(otherDir, "other01.mkv")

	const (
		h1    = "1111111111111111111111111111111111111111"
		h2    = "2222222222222222222222222222222222222222"
		h3    = "3333333333333333333333333333333333333333"
		h4    = "4444444444444444444444444444444444444444"
		hOth  = "5555555555555555555555555555555555555555"
		anime = "anime-a"
	)

	kernel, err := core.Open(dbPath, core.Options{
		DownloadRoot:     dlRoot,
		DisableScheduler: true,
	})
	if err != nil {
		t.Fatalf("core.Open: %v", err)
	}
	defer kernel.Close()

	// Seed SQLite watch records: ep1 watched, ep2 at 100s, ep3 at 420s.
	ctx := context.Background()
	if err := kernel.SetWatched(ctx, h1, "", true); err != nil {
		t.Fatalf("SetWatched h1: %v", err)
	}
	if err := kernel.RecordWatchProgress(ctx, h2, "", 100, 1440, false); err != nil {
		t.Fatalf("RecordWatchProgress h2: %v", err)
	}
	if err := kernel.RecordWatchProgress(ctx, h3, "", 420, 1440, false); err != nil {
		t.Fatalf("RecordWatchProgress h3: %v", err)
	}

	s := newState(dir)
	s.Ctx = ctx
	s.Core = kernel
	s.PlayerManager = player.NewManager()
	s.Engine = &perTaskPlayEngine{
		byID: map[string][]string{
			h1:   {ep1Path},
			h2:   {ep2Path},
			h3:   {ep3Path},
			h4:   {ep4Path},
			hOth: {otherPath},
		},
	}
	s.DetectPlayer = func(string, string) player.Detected {
		return player.Detected{Kind: player.KindMPV, Path: "/usr/bin/mpv", Auto: true}
	}
	updates := make(chan func(), 32)
	s.Update = func(fn func()) { updates <- fn }

	// Out-of-order slice to prove libraryEpisodes sorting puts ep01, ep02, ep03 in episode order,
	// excluding incomplete ep04 and other-anime.
	s.Downloads = []Download{
		{ID: h3, AnimeID: anime, Episode: "03", Folder: animeDir, Progress: 1, WatchPosSec: 420, WatchDurSec: 1440},
		{ID: h2, AnimeID: anime, Episode: "02", Folder: animeDir, Progress: 1, WatchPosSec: 100, WatchDurSec: 1440},
		{ID: h1, AnimeID: anime, Episode: "01", Folder: animeDir, Progress: 1, Watched: true},
		{ID: h4, AnimeID: anime, Episode: "04", Folder: animeDir, Progress: 0.4},
		{ID: hOth, AnimeID: "anime-b", Episode: "01", Folder: otherDir, Progress: 1},
	}

	client, server := net.Pipe()
	var launched player.LaunchOptions
	var sess *player.Session
	s.LaunchPlayer = func(_ player.Detected, opts player.LaunchOptions) (*player.Session, error) {
		launched = opts
		sess = s.PlayerManager.TrackConnWithOptions(ctx, client, opts)
		return sess, nil
	}

	// Launch episode 2 (index 1 in s.Downloads).
	s.playDownload(1)
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	for {
		select {
		case fn := <-updates:
			fn()
			if !s.Busy {
				goto launchedReady
			}
		case <-deadline.C:
			t.Fatal("timed out waiting for playDownload")
		}
	}

launchedReady:
	wantPlaylist := []string{ep1Path, ep2Path, ep3Path}
	if !reflect.DeepEqual(launched.Playlist, wantPlaylist) {
		t.Fatalf("Playlist = %v, want %v (ordered completed episodes of same anime)", launched.Playlist, wantPlaylist)
	}
	if launched.FilePath != ep2Path || launched.ResumeSec != 100 {
		t.Fatalf("launched FilePath=%q ResumeSec=%v, want %q / 100", launched.FilePath, launched.ResumeSec, ep2Path)
	}

	cmdsCh, cmdsDone := collectTestIPCCommands(server)

	sendJSON := func(v any) {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		if _, err := io.WriteString(server, string(b)+"\n"); err != nil {
			t.Fatalf("write: %v", err)
		}
	}

	// 1. ep2 finishes loading -> clears global start and arranges playlist [ep1, ep2, ep3].
	sendJSON(map[string]any{"event": "property-change", "name": "path", "data": ep2Path})
	sendJSON(map[string]any{"event": "file-loaded"})

	// Watch ep2 to 800s, then manually switch to ep3 in mpv.
	sendJSON(map[string]any{"event": "property-change", "name": "duration", "data": 1440})
	sendJSON(map[string]any{"event": "property-change", "name": "time-pos", "data": 800})
	sendJSON(map[string]any{"event": "end-file", "reason": "stop"})

	// 2. mpv opens ep3 -> must auto-seek to 420 - 3 = 417s.
	sendJSON(map[string]any{"event": "start-file"})
	sendJSON(map[string]any{"event": "property-change", "name": "path", "data": ep3Path})
	sendJSON(map[string]any{"event": "file-loaded"})

	// Finish ep3 naturally (eof) -> ep3 must be marked watched in SQLite.
	sendJSON(map[string]any{"event": "property-change", "name": "duration", "data": 1440})
	sendJSON(map[string]any{"event": "property-change", "name": "time-pos", "data": 1438})
	sendJSON(map[string]any{"event": "end-file", "reason": "eof"})

	// 3. Switch BACK (<) to ep2 in the same mpv session -> must auto-seek to live 800 - 3 = 797s, not stale 100s!
	sendJSON(map[string]any{"event": "start-file"})
	sendJSON(map[string]any{"event": "property-change", "name": "path", "data": ep2Path})
	sendJSON(map[string]any{"event": "file-loaded"})

	// 4. Drag an unrelated external video into mpv and play to EOF -> must be ignored without marking ep2 watched!
	sendJSON(map[string]any{"event": "end-file", "reason": "stop"})
	sendJSON(map[string]any{"event": "start-file"})
	sendJSON(map[string]any{"event": "property-change", "name": "path", "data": filepath.Join(dir, "external-movie.mkv")})
	sendJSON(map[string]any{"event": "file-loaded"})
	sendJSON(map[string]any{"event": "property-change", "name": "duration", "data": 600})
	sendJSON(map[string]any{"event": "property-change", "name": "time-pos", "data": 599})
	sendJSON(map[string]any{"event": "end-file", "reason": "eof"})

	// Wait briefly until both auto-resume seeks have been delivered before closing pipe.
	var cmds [][]any
	var seeks [][]any
	waitDeadline := time.After(500 * time.Millisecond)
	for len(seeks) < 2 {
		select {
		case cmd, ok := <-cmdsCh:
			if !ok {
				goto doneReading
			}
			cmds = append(cmds, cmd)
			if cmd[0] == "seek" {
				seeks = append(seeks, cmd)
			}
		case <-waitDeadline:
			goto doneReading
		}
	}
doneReading:
	_ = server.Close()
	select {
	case <-sess.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("player session did not finish")
	}
	<-cmdsDone
	for cmd := range cmdsCh {
		cmds = append(cmds, cmd)
		if cmd[0] == "seek" {
			seeks = append(seeks, cmd)
		}
	}
	if len(seeks) != 2 {
		t.Fatalf("auto-resume seek commands = %#v, want 2 seeks (417 for ep3, 797 for ep2)", seeks)
	}
	if seeks[0][1].(float64) != 417 || seeks[0][2] != "absolute" {
		t.Fatalf("ep3 auto-resume seek = %#v, want [seek 417 absolute]", seeks[0])
	}
	if seeks[1][1].(float64) != 797 || seeks[1][2] != "absolute" {
		t.Fatalf("ep2 live auto-resume seek = %#v, want [seek 797 absolute]", seeks[1])
	}

	// Verify durable watch records in SQLite.
	snap, err := kernel.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	byHash := map[string]core.WatchRecord{}
	for _, w := range snap.Watch {
		if w.FileKey == "" {
			byHash[w.TaskHash] = w
		}
	}
	if rec := byHash[h2]; rec.Watched || rec.PositionSec != 800 {
		t.Fatalf("h2 watch record = %+v, want watched=false pos=800 (external EOF must not pollute h2)", rec)
	}
	if rec := byHash[h3]; !rec.Watched || rec.PositionSec != 0 {
		t.Fatalf("h3 watch record = %+v, want watched=true pos=0", rec)
	}
	if rec := byHash[h1]; !rec.Watched {
		t.Fatalf("h1 watch record = %+v, want watched=true preserved", rec)
	}
}

func TestPlayFileFromDialogBuildsPlaylistAndRoutesSwitch(t *testing.T) {
	s := uiFixture(t, "episodes")
	s.LibraryID = s.Subscriptions[0].ID
	folder := s.Subscriptions[0].Folder
	ep1 := filepath.Join(folder, "ep01.mkv")
	ep2 := filepath.Join(folder, "ep02.mkv")
	s.Engine = &playTestEngine{files: []string{ep1, ep2}}
	s.DetectPlayer = func(string, string) player.Detected {
		return player.Detected{Kind: player.KindMPV, Path: "/usr/bin/mpv", Auto: true}
	}
	updates := make(chan func(), 8)
	s.Update = func(fn func()) { updates <- fn }

	const hash = "eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"
	s.Downloads = []Download{
		{ID: hash, AnimeID: s.AnimeID, Episode: "01", Title: "星海旅记 合集", Folder: folder, Progress: 1},
	}
	s.WatchByFile = map[string]core.WatchRecord{
		watchFileLookupKey(hash, "ep02.mkv"): {TaskHash: hash, FileKey: "ep02.mkv", PositionSec: 510, DurationSec: 1440},
	}

	var launched player.LaunchOptions
	s.LaunchPlayer = func(_ player.Detected, opts player.LaunchOptions) (*player.Session, error) {
		launched = opts
		return nil, nil
	}

	s.playFileFromDialog(hash, folder, ep1, false)
	deadline := time.NewTimer(3 * time.Second)
	defer deadline.Stop()
	for s.Busy {
		select {
		case fn := <-updates:
			fn()
		case <-deadline.C:
			t.Fatal("timed out waiting for playFileFromDialog")
		}
	}
	if !reflect.DeepEqual(launched.Playlist, []string{ep1, ep2}) {
		t.Fatalf("dialog Playlist = %v, want [%q %q]", launched.Playlist, ep1, ep2)
	}
	if got := launched.ResumeForFile(ep2); got != 510 {
		t.Fatalf("ResumeForFile(ep2) = %v, want 510", got)
	}

	// Progress reported for ep2 after switching inside mpv must write to ep02.mkv, not ep01.mkv.
	launched.OnProgress(player.Progress{FilePath: ep2, PositionSec: 700, DurationSec: 1440})
	select {
	case fn := <-updates:
		fn()
	case <-time.After(3 * time.Second):
		t.Fatal("missing UI update for switched ep2 progress")
	}
	if rec := s.WatchByFile[watchFileLookupKey(hash, "ep02.mkv")]; rec.PositionSec != 700 {
		t.Fatalf("ep02.mkv record = %+v, want pos=700", rec)
	}
	if rec := s.WatchByFile[watchFileLookupKey(hash, "ep01.mkv")]; rec.PositionSec != 0 || rec.Watched {
		t.Fatalf("ep01.mkv record was polluted: %+v", rec)
	}
}
