package main

import (
	"context"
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
	reloaded.recordWatchProgress(hash, "", 420, 1440, false)
	snap, err := kernel.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	if len(snap.Watch) != 1 || snap.Watch[0].PositionSec != 420 {
		t.Fatalf("persisted watch = %+v, want pos=420", snap.Watch)
	}
}
