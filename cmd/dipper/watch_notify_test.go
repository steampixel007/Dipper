package main

import (
	"bufio"
	"context"
	"io"
	"net"
	"path/filepath"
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

	tt := ui.NewTester(s.view, 1320, 860)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	uiRequireText(t, tt, "未看 2 集", "继续观看 第 2 集 · 12:34", "看到 12:34 / 24:00", "已看", "重播", "继续播放")

	// Clicking the hero primary CTA resumes episode 2 at 754 seconds via mpv.
	uiClick(t, tt, "继续观看 第 2 集 · 12:34")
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

	tt := ui.NewTester(s.view, 1320, 860)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})

	// Mark up to episode 2 watched via 管理 menu: ep-1 and ep-2 become watched, ep-3 stays unwatched.
	uiClick(t, tt, "剧集操作 ep-2")
	tt.Advance(200 * time.Millisecond)
	if err := tt.ChooseMenuItem("标记至此已看"); err != nil {
		t.Fatal(err)
	}
	if !s.Downloads[0].Watched || !s.Downloads[1].Watched || s.Downloads[2].Watched {
		t.Fatalf("watched states after 标记至此已看 = [%v %v %v], want [true true false]", s.Downloads[0].Watched, s.Downloads[1].Watched, s.Downloads[2].Watched)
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

	tt := ui.NewTester(s.view, 1320, 860)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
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

	// Clicking 全部标为已看 clears all unwatched items and shows the caught-up empty state for 待看.
	uiClick(t, tt, "全部标为已看")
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
	for i := 0; i < 4; i++ {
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

	tt := ui.NewTester(s.view, 1320, 860)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	uiRequireText(t, tt, "看到 8:32")

	// Playing via "播放此文件" must resume at the task-level 512s position, not 0 or stale 90s.
	uiClick(t, tt, "播放此文件 "+videoPath)
	if len(launched) != 1 || launched[0].ResumeSec != 512 {
		t.Fatalf("launched from files dialog = %+v, want ResumeSec=512", launched)
	}

	// Marking the episode watched from the episode row supersedes any older file-level record.
	s.setEpisodeWatched(0, true)
	tt.Frame()
	uiRequireText(t, tt, "已看")
	uiClick(t, tt, "播放此文件 "+videoPath)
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

	tt := ui.NewTester(s.view, 1320, 860)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	uiClick(t, tt, "全部标为已看")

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
	tt := ui.NewTester(s.view, 1320, 860)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	uiRequireText(t, tt, "看到 5:20")

	uiClick(t, tt, "播放此文件 "+ep1)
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
	if len(launched) != 6 || launched[5].ResumeSec != 0 {
		t.Fatalf("files dialog ep1 after mark watched = %+v, want ResumeSec=0", launched)
	}
	uiClick(t, tt, "播放此文件 "+ep2)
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
