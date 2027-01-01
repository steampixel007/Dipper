package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/steampixel007/Dipper/internal/core"
	"github.com/steampixel007/Dipper/internal/downloader"
)

type uxRecoveryEngine struct {
	resumeTestEngine
	admissionError error
	resumeError    error
	deleteError    error
	legacyConflict bool
	admitted       bool
	admissions     int
	started        chan struct{}
	release        chan struct{}
	startOnce      sync.Once
}

func (e *uxRecoveryEngine) Ensure(task core.DownloadTask) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.admissions++
	if e.admissionError != nil {
		var conflict *downloader.FileConflictError
		if errors.As(e.admissionError, &conflict) && conflict.Unowned() && !e.legacyConflict {
			conflict.Folder = task.Directory
		}
		return e.admissionError
	}
	e.admitted = true
	e.snapshot.Folder = task.Directory
	return nil
}

func (e *uxRecoveryEngine) Snapshot() []downloader.Snapshot {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.admitted {
		return nil
	}
	return []downloader.Snapshot{e.snapshot}
}

func (e *uxRecoveryEngine) Resume(id string) error {
	e.mu.Lock()
	if id != e.snapshot.ID {
		e.mu.Unlock()
		return errors.New("unexpected recovery task")
	}
	e.commands = append(e.commands, "resume")
	err, admitted := e.resumeError, e.admitted
	e.mu.Unlock()
	if e.started != nil {
		e.startOnce.Do(func() { close(e.started) })
		<-e.release
	}
	if err != nil {
		return err
	}
	if !admitted {
		return downloader.ErrNotFound
	}
	e.mu.Lock()
	e.snapshot.Paused, e.snapshot.ManuallyStopped, e.snapshot.AutoStopped = false, false, false
	e.snapshot.Error = ""
	e.mu.Unlock()
	return nil
}

func (e *uxRecoveryEngine) Remove(string) error {
	return downloader.ErrNotFound
}

func (e *uxRecoveryEngine) DeleteUnownedConflict(id, folder, confirmedFolder, path string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if id != e.snapshot.ID || path != "episode.mkv" || folder != confirmedFolder {
		return errors.New("unexpected file deletion")
	}
	if e.deleteError != nil {
		return e.deleteError
	}
	if err := os.Remove(filepath.Join(folder, path)); err != nil {
		return err
	}
	e.admissionError = nil
	return nil
}

func (e *uxRecoveryEngine) DeleteUnownedConflictAndResume(id, folder, path string) error {
	if err := e.DeleteUnownedConflict(id, folder, folder, path); err != nil {
		return err
	}
	return e.Resume(id)
}

func uxRecoveryFixture(t *testing.T, engine *uxRecoveryEngine) (*State, *ui.Tester, chan func()) {
	t.Helper()
	root := t.TempDir()
	kernel, err := core.Open(filepath.Join(root, "dipper.db"), core.Options{
		DownloadRoot: filepath.Join(root, "downloads"), Downloader: engine, DisableScheduler: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := kernel.Close(); err != nil {
			t.Error(err)
		}
	})
	engine.snapshot.ID = strings.Repeat("ab", 20)
	resource := core.Resource{ID: "recovery-1", Title: "[Recovery] 01 [1080p]", Magnet: "magnet:?xt=urn:btih:" + engine.snapshot.ID}
	sub, err := kernel.CreateSubscription(t.Context(), core.Anime{ID: "recovery-anime", Title: "恢复下载"}, core.Group{ID: "recovery-group"}, core.Rule{}, []core.Resource{resource}, []string{resource.ID})
	if err != nil && sub.ID == "" {
		t.Fatal(err)
	}
	state, err := kernel.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	s := uiFixture(t, "episodes")
	s.Core, s.Engine, s.Ctx, s.LibraryID = kernel, engine, t.Context(), sub.ID
	updates := make(chan func(), 4)
	s.Update = func(fn func()) { updates <- fn }
	s.project(state, engine.Snapshot())
	return s, newTestUI(t, s.view, 1320, 860), updates
}

func uxAwaitRecovery(t *testing.T, s *State, updates <-chan func()) {
	t.Helper()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for s.Busy || s.Notice == "" && s.SaveError == "" {
		select {
		case update := <-updates:
			update()
		case <-deadline.C:
			t.Fatalf("recovery did not finish: busy=%v downloads=%+v", s.Busy, s.Downloads)
		}
	}
	if s.Busy {
		t.Fatal("recovery left the interface busy after completion")
	}
}

func TestUIEpisodeLibraryRecoveryResumesOnce(t *testing.T) {
	for _, tc := range []struct {
		name    string
		paused  bool
		stopped bool
		failed  bool
	}{
		{name: "paused", paused: true},
		{name: "stopped", stopped: true},
		{name: "paused-and-stopped", paused: true, stopped: true},
		{name: "failed", failed: true},
		{name: "failed-and-paused", failed: true, paused: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			engine := &uxRecoveryEngine{resumeTestEngine: resumeTestEngine{snapshot: downloader.Snapshot{
				Progress: .43, Paused: tc.paused, ManuallyStopped: tc.stopped,
			}}}
			if tc.failed {
				engine.snapshot.Error = "transfer interrupted"
			}
			s, tt, updates := uxRecoveryFixture(t, engine)
			button, notice := "继续", "已恢复下载"
			if tc.failed {
				button, notice = "重试", "已重试下载"
			}
			libraryID := s.LibraryID
			uiClick(t, tt, button+" "+engine.snapshot.ID)
			uxAwaitRecovery(t, s, updates)
			engine.mu.Lock()
			commands := append([]string(nil), engine.commands...)
			engine.mu.Unlock()
			if len(commands) != 1 || commands[0] != "resume" {
				t.Fatalf("one recovery click sent %v; want exactly one resume", commands)
			}
			if len(s.Downloads) != 1 {
				t.Fatalf("downloads after recovery: %+v", s.Downloads)
			}
			download := s.Downloads[0]
			if download.Paused || download.Stopped || download.Failed || download.Progress != .43 {
				t.Fatalf("recovery did not preserve progress and clear failure/stop state: %+v", download)
			}
			if s.Notice != notice || s.SaveError != "" || s.Page != "episodes" || s.LibraryID != libraryID {
				t.Fatalf("recovery result: notice=%q error=%q page=%q library=%q", s.Notice, s.SaveError, s.Page, s.LibraryID)
			}
			tt.Frame()
			if tt.HasText("重试 "+download.ID) || tt.HasText("继续 "+download.ID) {
				t.Fatal("recovered row still offers a stale recovery action")
			}
		})
	}
}

func TestUIEpisodeLibraryRetryAdmitsPendingTask(t *testing.T) {
	engine := &uxRecoveryEngine{admissionError: errors.New("disk is full")}
	s, tt, updates := uxRecoveryFixture(t, engine)
	if len(s.Downloads) != 1 || !s.Downloads[0].Failed {
		t.Fatalf("expected a durable failed task: %+v", s.Downloads)
	}
	engine.admissionError = nil
	uiClick(t, tt, "重试 "+engine.snapshot.ID)
	uxAwaitRecovery(t, s, updates)
	engine.mu.Lock()
	admissions, admitted, commands := engine.admissions, engine.admitted, append([]string(nil), engine.commands...)
	engine.mu.Unlock()
	if admissions != 2 || !admitted || len(commands) != 1 || commands[0] != "resume" {
		t.Fatalf("retry did not use Resume then core admission: admissions=%d admitted=%v commands=%v", admissions, admitted, commands)
	}
	tasks, err := s.Core.ListTasks()
	if err != nil || len(tasks) != 1 || tasks[0].LastError != "" || s.Downloads[0].Failed || s.SaveError != "" {
		t.Fatalf("pending retry left failed core/UI state: tasks=%+v downloads=%+v error=%v/%q", tasks, s.Downloads, err, s.SaveError)
	}
}

func TestUIEpisodeLibraryFileConflictOffersRecoveryActions(t *testing.T) {
	engine := &uxRecoveryEngine{
		admissionError: &downloader.FileConflictError{
			Path: "episode.mkv",
			Err:  errors.New("unowned file already exists"),
		},
	}
	s, tt, updates := uxRecoveryFixture(t, engine)
	if len(s.Downloads) != 1 || !s.Downloads[0].Failed || !s.Downloads[0].NeedsManualRetry || !s.Downloads[0].UnownedFile {
		t.Fatalf("expected a manual file-conflict task: %+v", s.Downloads)
	}
	folder := s.Downloads[0].Folder
	if err := os.MkdirAll(folder, 0755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(folder, "episode.mkv")
	if err := os.WriteFile(file, []byte("old file"), 0644); err != nil {
		t.Fatal(err)
	}
	opened := ""
	s.OpenFolder = func(path string) { opened = path }
	tt.Frame()
	uiClick(t, tt, "处理文件冲突 "+engine.snapshot.ID)
	uiClick(t, tt, "打开保存文件夹")
	if opened != folder {
		t.Fatalf("open-folder action opened %q, want %q", opened, folder)
	}
	uiRequireText(t, tt, "处理文件冲突", "删除冲突文件后无法恢复。")
	uiClick(t, tt, "取消")
	if body, err := os.ReadFile(file); err != nil || string(body) != "old file" {
		t.Fatalf("opening or cancelling confirmation deleted the file: %q, %v", body, err)
	}
	engine.mu.Lock()
	engine.deleteError = errors.New("file in use")
	engine.mu.Unlock()
	uiClick(t, tt, "处理文件冲突 "+engine.snapshot.ID)
	uiClick(t, tt, "确认删除冲突文件并重新下载")
	uxAwaitRecovery(t, s, updates)
	tasks, err := s.Core.ListTasks()
	if err != nil || len(tasks) != 1 || !tasks[0].UnownedFile || !s.Downloads[0].Failed ||
		!strings.Contains(s.SaveError, "file in use") {
		t.Fatalf("retry with file still present lost conflict: tasks=%+v downloads=%+v error=%v/%q", tasks, s.Downloads, err, s.SaveError)
	}
	engine.mu.Lock()
	engine.deleteError = nil
	engine.mu.Unlock()
	tt.Frame()
	uiClick(t, tt, "处理文件冲突 "+engine.snapshot.ID)
	uiClick(t, tt, "确认删除冲突文件并重新下载")
	uxAwaitRecovery(t, s, updates)
	if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("confirmed recovery did not delete the file: %v", err)
	}
	tasks, err = s.Core.ListTasks()
	if err != nil || len(tasks) != 1 || !tasks[0].Accepted || tasks[0].Independent ||
		tasks[0].LastError != "" || s.Downloads[0].Failed || s.SaveError != "" {
		t.Fatalf("file-conflict retry did not admit the original task: tasks=%+v downloads=%+v error=%v/%q", tasks, s.Downloads, err, s.SaveError)
	}
}

func TestConflictRetryIsSeparateFromDeletion(t *testing.T) {
	s := uiFixture(t, "episodes")
	fileConflictRenderFixture(s)
	tt := newTestUI(t, s.view, 1040, 720)
	uiClick(t, tt, "处理文件冲突 "+s.Downloads[0].ID)
	remove := requireLayoutBound(t, tt, "确认删除冲突文件并重新下载", 1040, 720)
	retry := requireLayoutBound(t, tt, "重试", 1040, 720)
	if remove.Y+remove.H >= retry.Y {
		t.Fatal("permanent file deletion shares the retry row")
	}
	uiClick(t, tt, "取消")
	if s.RemovePrompt || !s.Downloads[0].Failed {
		t.Fatal("cancelling changed the conflicting task")
	}
}

func TestUIFileConflictActionsAtLargeText(t *testing.T) {
	for _, page := range []string{"episodes", "downloads"} {
		t.Run(page, func(t *testing.T) {
			engine := &uxRecoveryEngine{admissionError: &downloader.FileConflictError{
				Path: "episode.mkv", Err: errors.New("unowned file already exists"),
			}}
			s, tt, updates := uxRecoveryFixture(t, engine)
			s.Page = page
			opened := ""
			s.OpenFolder = func(path string) { opened = path }
			tt.SetSize(1040, 720)
			tt.SetPreferences(ui.Preferences{TextScale: 2, ReduceMotion: true})
			t.Cleanup(func() { tt.SetPreferences(ui.Preferences{}) })
			tt.Frame()
			entryLabel := "处理文件冲突 " + engine.snapshot.ID
			if page == "downloads" {
				tt.Scroll(600, 550, 0, 1200)
			}
			uiScrollTo(t, tt, entryLabel)
			uiClick(t, tt, entryLabel)
			uiScrollTo(t, tt, "打开保存文件夹")
			uiClick(t, tt, "打开保存文件夹")
			if opened != s.Downloads[0].Folder {
				t.Fatalf("open-folder action selected %q", opened)
			}
			uiScrollTo(t, tt, "确认删除冲突文件并重新下载")
			uiClick(t, tt, "取消")
			uiScrollTo(t, tt, entryLabel)
			uiClick(t, tt, entryLabel)
			if !s.RemovePrompt || s.RemoveID != engine.snapshot.ID {
				t.Fatal("remove action did not open the selected task's confirmation")
			}
			uiRequireText(t, tt, "处理文件冲突", "保留文件，移除任务")
			uiClick(t, tt, "保留文件，移除任务")
			uxAwaitRecovery(t, s, updates)
			tasks, err := s.Core.ListTasks()
			if err != nil || len(tasks) != 0 || len(s.Downloads) != 0 {
				t.Fatalf("remove conflict left a visible task: %+v, %v", tasks, err)
			}
		})
	}
}

func TestUIDownloadsLateConflictDeletesFileAndResumes(t *testing.T) {
	engine := &uxRecoveryEngine{}
	s, tt, updates := uxRecoveryFixture(t, engine)
	s.Page = "downloads"
	folder := s.Downloads[0].Folder
	if err := os.MkdirAll(folder, 0755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(folder, "episode.mkv")
	if err := os.WriteFile(file, []byte("old file"), 0644); err != nil {
		t.Fatal(err)
	}
	engine.mu.Lock()
	engine.snapshot.Error = "unowned file already exists"
	engine.snapshot.ConflictPath = "episode.mkv"
	engine.snapshot.ConflictFolder = folder
	engine.snapshot.UnownedFile = true
	engine.mu.Unlock()
	s.projectTransfers(engine.Snapshot())
	tt.Frame()
	uiClick(t, tt, "处理文件冲突 "+engine.snapshot.ID)
	uiClick(t, tt, "确认删除冲突文件并重新下载")
	uxAwaitRecovery(t, s, updates)
	if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("late conflict file survived confirmed recovery: %v", err)
	}
	engine.mu.Lock()
	admissions, commands := engine.admissions, append([]string(nil), engine.commands...)
	engine.mu.Unlock()
	if admissions != 1 || len(commands) != 1 || commands[0] != "resume" || s.Downloads[0].Failed || s.SaveError != "" {
		t.Fatalf("late conflict did not resume original transfer: admissions=%d commands=%v downloads=%+v error=%q", admissions, commands, s.Downloads, s.SaveError)
	}
}

func TestUIClaimedFileConflictDoesNotSuggestMovingFile(t *testing.T) {
	engine := &uxRecoveryEngine{admissionError: &downloader.FileConflictError{
		Owner: "another-task", Path: "episode.mkv", Err: errors.New("colliding file path"),
	}}
	s, tt, updates := uxRecoveryFixture(t, engine)
	if s.Downloads[0].UnownedFile || tt.HasText("删除并重新下载") || tt.HasText("打开保存文件夹") {
		t.Fatalf("claimed file was treated as an unowned file: %+v", s.Downloads[0])
	}
	uiClick(t, tt, "处理文件冲突 "+engine.snapshot.ID)
	uiRequireText(t, tt, "处理文件冲突", "保留文件，移除任务")
	if tt.HasText("删除并重新下载") {
		t.Fatal("claimed-file confirmation asks the user to move the owner's file")
	}
	uiClick(t, tt, "保留文件，移除任务")
	uxAwaitRecovery(t, s, updates)
	if len(s.Downloads) != 0 {
		t.Fatalf("removed claimed-file conflict remains visible: %+v", s.Downloads)
	}
}

func TestUILegacyConflictRechecksBeforeDeletion(t *testing.T) {
	engine := &uxRecoveryEngine{
		legacyConflict: true,
		admissionError: &downloader.FileConflictError{Path: "episode.mkv", Err: errors.New("unowned file already exists")},
	}
	s, tt, updates := uxRecoveryFixture(t, engine)
	if s.Downloads[0].ConflictPath != "" || tt.HasText("删除并重新下载") {
		t.Fatal("legacy conflict offered deletion without a confirmed physical folder")
	}
	engine.mu.Lock()
	engine.legacyConflict = false
	engine.mu.Unlock()
	uiClick(t, tt, "处理文件冲突 "+engine.snapshot.ID)
	uiClick(t, tt, "重试")
	uxAwaitRecovery(t, s, updates)
	tt.Frame()
	uiClick(t, tt, "处理文件冲突 "+engine.snapshot.ID)
	if s.Downloads[0].ConflictPath != "episode.mkv" || !tt.HasText("删除并重新下载") {
		t.Fatalf("recheck did not offer confirmed deletion: %+v", s.Downloads)
	}
}

func TestUIEpisodeLibraryRecoveryBusyAndError(t *testing.T) {
	for _, failed := range []bool{false, true} {
		name := "continue"
		if failed {
			name = "retry"
		}
		t.Run(name, func(t *testing.T) {
			engine := &uxRecoveryEngine{
				resumeTestEngine: resumeTestEngine{snapshot: downloader.Snapshot{Progress: .43, Paused: !failed}},
				resumeError:      errors.New("recovery disk unavailable"),
				started:          make(chan struct{}),
				release:          make(chan struct{}),
			}
			if failed {
				engine.snapshot.Error = "transfer interrupted"
			}
			var releaseOnce sync.Once
			s, tt, updates := uxRecoveryFixture(t, engine)
			t.Cleanup(func() { releaseOnce.Do(func() { close(engine.release) }) })
			button := "继续 "
			if failed {
				button = "重试 "
			}
			button += engine.snapshot.ID
			s.Busy = true
			tt.Frame()
			uiClick(t, tt, button)
			engine.mu.Lock()
			calls := len(engine.commands)
			engine.mu.Unlock()
			if calls != 0 {
				t.Fatal("busy recovery dispatched an engine command")
			}
			s.Busy = false
			tt.Frame()
			uiClick(t, tt, button)
			select {
			case <-engine.started:
			case <-time.After(5 * time.Second):
				t.Fatal("recovery did not reach the engine")
			}
			if !s.Busy {
				t.Fatal("in-flight recovery did not guard the interface")
			}
			progress := "恢复中"
			if failed {
				progress = "重试中"
			}
			uiRequireText(t, tt, progress)
			uiClick(t, tt, button)
			engine.mu.Lock()
			calls = len(engine.commands)
			engine.mu.Unlock()
			if calls != 1 {
				t.Fatalf("duplicate in-flight recovery: %d resume commands", calls)
			}
			releaseOnce.Do(func() { close(engine.release) })
			uxAwaitRecovery(t, s, updates)
			if s.SaveError != "recovery disk unavailable" || s.Page != "episodes" {
				t.Fatalf("recovery error lost: error=%q page=%q", s.SaveError, s.Page)
			}
			tt.Frame()
			uiRequireText(t, tt, "recovery disk unavailable")
			if _, ok := tt.Find(button); !ok {
				t.Fatal("failed recovery cannot be tried again from the episode row")
			}
			engine.mu.Lock()
			engine.resumeError = nil
			engine.mu.Unlock()
			uiClick(t, tt, button)
			uxAwaitRecovery(t, s, updates)
			engine.mu.Lock()
			calls = len(engine.commands)
			engine.mu.Unlock()
			if calls != 2 || s.SaveError != "" || s.Downloads[0].Failed || s.Downloads[0].Paused || s.Downloads[0].Stopped {
				t.Fatalf("recovery after an error failed: commands=%d error=%q downloads=%+v", calls, s.SaveError, s.Downloads)
			}
		})
	}
}

func TestUIEpisodeLibraryCompletedKeepsPlayAndFolder(t *testing.T) {
	s := uiFixture(t, "episodes")
	s.LibraryID = s.Subscriptions[0].ID
	download := s.Downloads[2]
	download.Progress, download.Paused, download.Stopped, download.Failed = 1, true, true, false
	download.Folder = t.TempDir()
	s.Downloads = []Download{download}
	path := filepath.Join(download.Folder, "episode.mkv")
	s.Engine = &playTestEngine{files: []string{path}}
	played := make(chan string, 1)
	s.PlayFile = func(path string) error { played <- path; return nil }
	opened := ""
	s.OpenFolder = func(folder string) { opened = folder }
	revealed := ""
	s.RevealFile = func(file string) { revealed = file }
	updates := make(chan func(), 4)
	s.Update = func(fn func()) { updates <- fn }
	tt := newTestUI(t, s.view, 1320, 860)
	uiClick(t, tt, "播放 "+download.ID)
	uxAwaitRecovery(t, s, updates)
	select {
	case actual := <-played:
		if actual != path {
			t.Fatalf("completed row opened %q, want %q", actual, path)
		}
	default:
		t.Fatal("completed row did not invoke playback")
	}
	tt.Frame()
	uiClick(t, tt, "更多操作")
	uiClick(t, tt, "文件与记录")
	uiClick(t, tt, "打开番剧文件夹")
	if opened != s.Subscriptions[0].Folder {
		t.Fatalf("folder menu action opened %q, want %q", opened, s.Subscriptions[0].Folder)
	}
	uiClick(t, tt, "剧集操作 "+download.ID)
	uiClick(t, tt, "在文件夹中显示")
	uxAwaitRecovery(t, s, updates)
	if revealed != path {
		t.Fatalf("completed row revealed %q, want %q", revealed, path)
	}
	if tt.HasText("继续 "+download.ID) || tt.HasText("重试 "+download.ID) {
		t.Fatal("completed episode offers recovery instead of playback")
	}
}

type uxRecoveryRemovalEngine struct {
	*removalTestEngine
	removed []string
}

func (e *uxRecoveryRemovalEngine) Remove(id string) error {
	e.mu.Lock()
	task := e.tasks[id]
	e.removed = append(e.removed, id)
	e.mu.Unlock()
	if err := e.removalTestEngine.Remove(id); err != nil {
		return err
	}
	return os.RemoveAll(task.Directory)
}

func TestUIRemoveExplicitFilesConfirmationAndSafeCancel(t *testing.T) {
	engine := &removalTestEngine{}
	s, tt, _, hash, updates := removalFixture(t, engine)
	fileEngine := &uxRecoveryRemovalEngine{removalTestEngine: engine}
	s.Engine = fileEngine
	engine.mu.Lock()
	task := engine.tasks[hash]
	engine.mu.Unlock()
	if err := os.MkdirAll(task.Directory, 0o755); err != nil {
		t.Fatal(err)
	}
	selectedFile := filepath.Join(task.Directory, "episode.mkv")
	if err := os.WriteFile(selectedFile, []byte("selected episode"), 0o600); err != nil {
		t.Fatal(err)
	}
	retainedFile := filepath.Join(t.TempDir(), "other-episode.mkv")
	if err := os.WriteFile(retainedFile, []byte("other episode"), 0o600); err != nil {
		t.Fatal(err)
	}
	tt.SetPreferences(ui.Preferences{TextScale: 2, ReduceMotion: true})
	viewport := tt.Image().Bounds()
	tt.Scroll(float32(viewport.Dx())*.6, float32(viewport.Dy())/2, 0, 400)
	tt.Frame()
	uiClick(t, tt, "删除")
	action, ok := tt.Find("确认删除任务和文件")
	text, textOK := tt.Find("删除任务和文件")
	if !ok || !textOK || text.X < action.X || text.X+text.W > action.X+action.W+1 {
		t.Fatalf("explicit files action truncates at 200%% text: action=%+v text=%+v", action, text)
	}
	uiClick(t, tt, "取消")
	if s.RemovePrompt || len(fileEngine.removed) != 0 {
		t.Fatal("cancel dispatched deletion or retained the dialog")
	}
	tasks, err := s.Core.ListTasks()
	if err != nil || len(tasks) != 1 {
		t.Fatalf("cancel removed the core task: %+v %v", tasks, err)
	}
	if _, err := os.Stat(selectedFile); err != nil {
		t.Fatalf("cancel removed episode files: %v", err)
	}
	uiClick(t, tt, "删除")
	uiRequireText(t, tt, "删除任务和文件")
	uiClick(t, tt, "确认删除任务和文件")
	if s.RemovePrompt {
		t.Fatal("one confirmation did not dismiss the deletion dialog")
	}
	awaitRemovalAction(t, s, updates)
	tasks, err = s.Core.ListTasks()
	if err != nil || len(tasks) != 0 || len(fileEngine.removed) != 1 || fileEngine.removed[0] != hash {
		t.Fatalf("confirmation did not delete exactly the selected task: tasks=%+v removed=%v error=%v", tasks, fileEngine.removed, err)
	}
	if _, err := os.Stat(selectedFile); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("selected files remain after confirmed deletion: %v", err)
	}
	if _, err := os.Stat(retainedFile); err != nil {
		t.Fatalf("deletion affected unrelated files: %v", err)
	}
}
