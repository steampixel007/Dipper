package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/steampixel007/Dipper/internal/core"
	"github.com/steampixel007/Dipper/internal/downloader"
)

type removalTestEngine struct {
	mu          sync.Mutex
	tasks       map[string]core.DownloadTask
	calls       int
	fail        bool
	cleanupErr  error
	commitErr   error
	started     chan struct{}
	allow       chan struct{}
	finished    chan struct{}
	releaseOnce sync.Once
}

func (e *removalTestEngine) Ensure(task core.DownloadTask) error {
	e.mu.Lock()
	e.calls++
	fail, started, allow, finished := e.fail, e.started, e.allow, e.finished
	e.mu.Unlock()
	if fail {
		return errors.New("disk is full")
	}
	if started != nil {
		close(started)
		defer close(finished)
		select {
		case <-task.Context.Done():
			return task.Context.Err()
		case <-allow:
		}
	}
	if err := task.Context.Err(); err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.tasks == nil {
		e.tasks = make(map[string]core.DownloadTask)
	}
	e.tasks[task.Hash] = task
	return nil
}

func (e *removalTestEngine) Snapshot() []downloader.Snapshot {
	e.mu.Lock()
	defer e.mu.Unlock()
	var snapshots []downloader.Snapshot
	for id, task := range e.tasks {
		snapshots = append(snapshots, downloader.Snapshot{ID: id, Folder: task.Directory, Progress: .43})
	}
	return snapshots
}

func (e *removalTestEngine) Remove(id string) error {
	e.mu.Lock()
	_, exists := e.tasks[id]
	allow, finished, commitErr, cleanupErr := e.allow, e.finished, e.commitErr, e.cleanupErr
	e.mu.Unlock()
	if !exists {
		if allow != nil {
			// Model admission completing after Remove observed no registered task.
			e.releaseOnce.Do(func() { close(allow) })
			<-finished
		}
		return downloader.ErrNotFound
	}
	if commitErr != nil {
		return commitErr
	}
	e.mu.Lock()
	delete(e.tasks, id)
	e.mu.Unlock()
	return cleanupErr
}

func (*removalTestEngine) DownloadFiles(string) ([]downloader.DownloadedFile, error) {
	return nil, fmt.Errorf("unexpected files")
}
func (*removalTestEngine) PlayableFiles(string) ([]string, error) {
	return nil, fmt.Errorf("unexpected play")
}
func (*removalTestEngine) Pause(string) error                    { return fmt.Errorf("unexpected pause") }
func (*removalTestEngine) Resume(string) error                   { return fmt.Errorf("unexpected resume") }
func (*removalTestEngine) Stop(string) error                     { return fmt.Errorf("unexpected stop") }
func (*removalTestEngine) SetUploadLimit(int64) error            { return fmt.Errorf("unexpected upload limit") }
func (*removalTestEngine) SetDownloadLimit(int)                  {}
func (*removalTestEngine) SetSeedTarget(time.Duration)           {}
func (*removalTestEngine) SetRatioTarget(float64)                {}
func (*removalTestEngine) SetTrackerSettings([]string, []string) {}
func (*removalTestEngine) SetRemoteTrackers([]string)            {}

func removalFixture(t *testing.T, engine *removalTestEngine) (*State, *ui.Tester, core.Subscription, string, chan func()) {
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
	hash := strings.Repeat("ef", 20)
	resource := core.Resource{ID: "remove-1", Title: "[Remove] 01 [1080p]", Magnet: "magnet:?xt=urn:btih:" + hash}
	sub, err := kernel.CreateSubscription(t.Context(), core.Anime{ID: "remove-anime", Title: "删除任务"}, core.Group{ID: "remove-group"}, core.Rule{}, []core.Resource{resource}, []string{resource.ID})
	if err != nil && sub.ID == "" {
		t.Fatal(err)
	}
	state, err := kernel.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	s := uiFixture(t, "downloads")
	s.Core, s.Engine, s.Ctx = kernel, engine, t.Context()
	s.notifyDebounce = time.Hour
	t.Cleanup(s.cancelNotifyTimers)
	updates := make(chan func(), 2)
	s.Update = func(fn func()) { updates <- fn }
	s.project(state, engine.Snapshot())
	return s, ui.NewTester(s.view, 1320, 860), sub, hash, updates
}

func awaitRemovalAction(t *testing.T, s *State, updates <-chan func()) {
	t.Helper()
	if !s.Busy {
		t.Fatal("removal action did not start")
	}
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for s.Busy {
		select {
		case fn := <-updates:
			fn()
		case <-deadline.C:
			t.Fatalf("removal did not finish: notice=%q error=%q", s.Notice, s.SaveError)
		}
	}
}

func TestUIDeleteDrainsAdmissionBeforeRemovingTransfer(t *testing.T) {
	engine := &removalTestEngine{fail: true}
	s, tt, _, hash, updates := removalFixture(t, engine)
	engine.mu.Lock()
	engine.fail = false
	engine.started, engine.allow, engine.finished = make(chan struct{}), make(chan struct{}), make(chan struct{})
	started, finished := engine.started, engine.finished
	engine.mu.Unlock()
	retry := make(chan error, 1)
	go func() { retry <- s.Core.RetryPending(t.Context()) }()
	t.Cleanup(func() {
		engine.releaseOnce.Do(func() { close(engine.allow) })
		<-finished
	})
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("retry did not reach admission")
	}
	uiClick(t, tt, "删除")
	uiClick(t, tt, "确认删除任务和文件")
	awaitRemovalAction(t, s, updates)
	<-retry
	if s.SaveError != "" || s.Notice != "已删除任务" {
		t.Fatalf("delete result: notice=%q error=%q", s.Notice, s.SaveError)
	}
	if snapshots := engine.Snapshot(); len(snapshots) != 0 {
		t.Fatalf("confirmed deletion left a transfer admitted after Remove: %+v", snapshots)
	}
	if tasks, err := s.Core.ListTasks(); err != nil || len(tasks) != 0 {
		t.Fatalf("confirmed deletion kept delivery %s: %+v %v", hash, tasks, err)
	}
}

func TestUIRemovalCommitBoundaryUpdatesCoreAndReportsErrors(t *testing.T) {
	for _, tc := range []struct {
		name       string
		redownload bool
		committed  bool
	}{
		{name: "delete-cleanup", committed: true},
		{name: "redownload-cleanup", redownload: true, committed: true},
		{name: "delete-checkpoint"},
		{name: "redownload-checkpoint", redownload: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			engine := &removalTestEngine{}
			s, tt, _, _, updates := removalFixture(t, engine)
			if tc.committed {
				engine.cleanupErr = errors.Join(downloader.ErrRemoveCleanup, errors.New("held metadata file"))
			} else {
				engine.commitErr = errors.New("cannot save task checkpoint")
			}
			uiClick(t, tt, "删除")
			button := "确认删除任务和文件"
			if tc.redownload {
				button = "确认删除并重新下载"
			}
			uiClick(t, tt, button)
			awaitRemovalAction(t, s, updates)
			if s.SaveError == "" {
				t.Fatal("removal failure was not shown")
			}
			tasks, err := s.Core.ListTasks()
			if err != nil {
				t.Fatal(err)
			}
			if !tc.committed {
				if len(tasks) != 1 || !tasks[0].Accepted || len(engine.Snapshot()) != 1 {
					t.Fatalf("uncommitted removal changed intent: tasks=%+v transfers=%+v", tasks, engine.Snapshot())
				}
				return
			}
			if len(engine.Snapshot()) != 0 {
				t.Fatal("committed cleanup failure kept engine task")
			}
			engine.cleanupErr = nil
			if err := s.Core.RetryPending(t.Context()); err != nil {
				t.Fatal(err)
			}
			tasks, err = s.Core.ListTasks()
			if err != nil {
				t.Fatal(err)
			}
			if tc.redownload {
				if len(tasks) != 1 || !tasks[0].Accepted || len(engine.Snapshot()) != 1 {
					t.Fatalf("cleanup error lost redownload: tasks=%+v transfers=%+v", tasks, engine.Snapshot())
				}
			} else if len(tasks) != 0 || len(engine.Snapshot()) != 0 {
				t.Fatalf("cleanup error resurrected deleted task: tasks=%+v transfers=%+v", tasks, engine.Snapshot())
			}
		})
	}
}

func TestUIRedownloadAfterUnsubscribeKeepsOriginalDestination(t *testing.T) {
	engine := &removalTestEngine{}
	s, tt, sub, hash, updates := removalFixture(t, engine)
	tasks, err := s.Core.ListTasks()
	if err != nil || len(tasks) != 1 {
		t.Fatalf("original task: %+v, %v", tasks, err)
	}
	original := tasks[0].Task
	if err := s.Core.RemoveSubscription(context.Background(), sub.ID); err != nil {
		t.Fatal(err)
	}
	uiClick(t, tt, "删除")
	uiClick(t, tt, "确认删除并重新下载")
	awaitRemovalAction(t, s, updates)
	if s.SaveError != "" || s.Notice != "已删除任务，将重新下载" {
		t.Fatalf("redownload result: notice=%q error=%q", s.Notice, s.SaveError)
	}
	if err := s.Core.RetryPending(t.Context()); err != nil {
		t.Fatal(err)
	}
	engine.mu.Lock()
	task, exists := engine.tasks[hash]
	calls := engine.calls
	engine.mu.Unlock()
	if !exists || calls != 2 || task.Directory != original.Directory || task.SharedDirectory != original.SharedDirectory {
		t.Fatalf("redownload after unsubscribe: exists=%v calls=%d task=%+v", exists, calls, task)
	}
}

func addRemovalTasks(t *testing.T, s *State, subID string, resources ...core.Resource) {
	t.Helper()
	var ids []string
	for _, resource := range resources {
		ids = append(ids, resource.ID)
	}
	if saved, err := s.Core.DownloadExisting(t.Context(), subID, resources, ids); err != nil || !saved {
		t.Fatalf("add downloads: saved=%v err=%v", saved, err)
	}
}

func removalResource(name, hash string) core.Resource {
	return core.Resource{ID: hash, Title: name, Magnet: "magnet:?xt=urn:btih:" + hash}
}

func TestUIUnfollowKeepFilesAndUndo(t *testing.T) {
	engine := &removalTestEngine{}
	s, tt, sub, _, updates := removalFixture(t, engine)
	s.Page, s.LibraryID = "episodes", sub.ID
	tt.Frame()
	uiClick(t, tt, "更多操作")
	uiClick(t, tt, "取消追番")
	if s.Busy || !tt.HasText("取消追番？") || !tt.Focused("返回") {
		t.Fatal("unfollow with local downloads must first offer a safe choice")
	}
	uiClick(t, tt, "同时删除本地文件")
	uiRequireText(t, tt, "本地文件将永久删除，无法恢复。", "取消追番并删除")
	tt.Key(0, ui.KeyEscape)
	tt.Advance(300 * time.Millisecond)
	if !tt.Focused("更多操作") || s.Busy || len(s.Subscriptions) != 1 {
		t.Fatal("dismissal did not return safely to the library menu")
	}
	uiClick(t, tt, "更多操作")
	uiClick(t, tt, "取消追番")
	if tt.HasText("取消追番并删除") {
		t.Fatal("permanent deletion was remembered on reopen")
	}
	uiClick(t, tt, "确认取消追番")
	awaitRemovalAction(t, s, updates)
	if s.Page != "following" || len(s.Subscriptions) != 0 || len(engine.Snapshot()) != 1 {
		t.Fatal("unchecking file deletion must retain the active transfer")
	}
	tt.Frame()
	uiClick(t, tt, "撤销")
	awaitRemovalAction(t, s, updates)
	if _, ok := s.subscription(sub.ID); !ok || len(engine.Snapshot()) != 1 {
		t.Fatal("undo did not restore the retained follow")
	}
}

func TestUIUnfollowDeleteExclusiveFiles(t *testing.T) {
	engine := &removalTestEngine{}
	s, tt, sub, partial, updates := removalFixture(t, engine)
	shared := removalResource("共用资源", strings.Repeat("11", 20))
	other := removalResource("另一字幕组", strings.Repeat("22", 20))
	done := removalResource("已下载", strings.Repeat("33", 20))
	addRemovalTasks(t, s, sub.ID, shared, done)
	if _, err := s.Core.CreateSubscription(t.Context(), sub.Anime, core.Group{ID: "other", Name: "另一组"},
		core.Rule{}, []core.Resource{shared, other}, []string{shared.ID, other.ID}); err != nil {
		t.Fatal(err)
	}
	state, err := s.Core.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	snaps := engine.Snapshot()
	for i, snap := range snaps {
		snaps[i].TotalBytes, snaps[i].CompletedBytes, snaps[i].Progress = 500_000_000, 500_000_000, 1
		if snap.ID == partial {
			snaps[i].CompletedBytes, snaps[i].Progress = 100_000_000, .2
		}
	}
	s.project(state, snaps)
	s.Page, s.LibraryID = "episodes", sub.ID
	tt.Frame()
	uiClick(t, tt, "更多操作")
	uiClick(t, tt, "取消追番")
	if s.Busy || !tt.HasText("2 个任务 · 约 600 MB") {
		t.Fatalf("missing exclusive download count and partial byte total: %q", tt.Texts())
	}
	uiClick(t, tt, "同时删除本地文件")
	uiClick(t, tt, "取消追番并删除")
	awaitRemovalAction(t, s, updates)
	if s.Page != "following" || s.undoAction != nil || len(s.Subscriptions) != 1 || s.SaveError != "" {
		t.Fatalf("destructive unfollow result: page=%s error=%q", s.Page, s.SaveError)
	}
	if err := s.Core.RetryPending(t.Context()); err != nil {
		t.Fatal(err)
	}
	tasks, err := s.Core.ListTasks()
	if err != nil || len(tasks) != 2 || tasks[0].Task.Hash != shared.ID || tasks[1].Task.Hash != other.ID {
		t.Fatalf("wrong retained tasks: %+v, %v", tasks, err)
	}
	if transfers := engine.Snapshot(); len(transfers) != 2 || engine.tasks[shared.ID].Hash == "" || engine.tasks[other.ID].Hash == "" {
		t.Fatalf("wrong transfers after unfollow: %+v", transfers)
	}
}

func TestUIUnfollowRechecksOwnership(t *testing.T) {
	engine := &removalTestEngine{}
	s, tt, sub, hash, updates := removalFixture(t, engine)
	s.Page, s.LibraryID = "episodes", sub.ID
	tt.Frame()
	uiClick(t, tt, "更多操作")
	uiClick(t, tt, "取消追番")
	uiClick(t, tt, "同时删除本地文件")
	alias := removalResource("同一资源", hash)
	if _, err := s.Core.CreateSubscription(t.Context(), sub.Anime, core.Group{ID: "other"},
		core.Rule{}, []core.Resource{alias}, []string{alias.ID}); err != nil {
		t.Fatal(err)
	}
	uiClick(t, tt, "取消追番并删除")
	awaitRemovalAction(t, s, updates)
	if len(s.Subscriptions) != 2 || len(engine.Snapshot()) != 1 || s.SaveError == "" {
		t.Fatalf("stale deletion was not rejected: follows=%d transfers=%d error=%q", len(s.Subscriptions), len(engine.Snapshot()), s.SaveError)
	}
	tt.Frame()
	uiClick(t, tt, "更多操作")
	uiClick(t, tt, "取消追番")
	awaitRemovalAction(t, s, updates)
	if len(s.Subscriptions) != 1 || len(engine.Snapshot()) != 1 || s.undoAction == nil {
		t.Fatal("a follow with only shared files should cancel immediately and allow undo")
	}
}

func TestUIUnfollowPartialCleanup(t *testing.T) {
	engine := &removalTestEngine{}
	s, tt, sub, hash, updates := removalFixture(t, engine)
	addRemovalTasks(t, s, sub.ID, removalResource("下一集", strings.Repeat("ff", 20)))
	state, err := s.Core.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	s.Engine = batchRemovalErrorEngine{removalTestEngine: engine, id: hash, err: downloader.ErrRemoveCleanup}
	s.project(state, engine.Snapshot())
	s.Page, s.LibraryID = "episodes", sub.ID
	tt.Frame()
	uiClick(t, tt, "更多操作")
	uiClick(t, tt, "取消追番")
	uiClick(t, tt, "同时删除本地文件")
	uiClick(t, tt, "取消追番并删除")
	awaitRemovalAction(t, s, updates)
	if !strings.Contains(s.SaveError, "已取消追番，有 1 个任务未完全清理") || s.undoAction != nil {
		t.Fatalf("incomplete file cleanup must be visible after cancellation: %q", s.SaveError)
	}
	if len(s.Subscriptions) != 0 || len(s.Downloads) != 0 || len(engine.Snapshot()) != 0 || s.Page != "following" {
		t.Fatal("cleanup error prevented the second deletion or left a replayable task")
	}
}

func TestUIBatchRemoveDownloadGroup(t *testing.T) {
	engine := &removalTestEngine{}
	s, tt, sub, _, updates := removalFixture(t, engine)
	notified := false
	s.SendNotification = func(downloadNotice) { notified = true }
	hiddenHash, historyHash, otherHash, lateHash := strings.Repeat("01", 20), strings.Repeat("02", 20), strings.Repeat("03", 20), strings.Repeat("04", 20)
	addRemovalTasks(t, s, sub.ID, removalResource("被筛选隐藏的任务", hiddenHash), removalResource("以前下载的任务", historyHash))
	other := removalResource("另一部番剧的任务", otherHash)
	if _, err := s.Core.CreateSubscription(t.Context(), core.Anime{ID: "other-anime", Title: "删除任务"}, core.Group{ID: "other-group"}, core.Rule{}, []core.Resource{other}, []string{other.ID}); err != nil {
		t.Fatal(err)
	}
	project := func() {
		t.Helper()
		state, err := s.Core.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		snapshots := engine.Snapshot()
		for i, snap := range snapshots {
			switch snap.ID {
			case hiddenHash:
				snapshots[i].Paused = true
			case historyHash:
				snapshots[i].Progress, snapshots[i].AutoStopped = 1, true
			}
		}
		s.project(state, snapshots)
	}
	project()
	s.DownloadFilter = downloadsDownloading
	s.DownloadSearch = "Remove"
	s.CollapsedDownloads = map[string]bool{sub.Anime.ID: true}
	tt.Frame()
	uiClick(t, tt, "下载分组操作 删除任务")
	uiClick(t, tt, "批量删除 删除任务")
	uiRequireText(t, tt, "批量删除任务和文件？",
		"将删除此番剧在当前下载中的 2 个任务，包括筛选或搜索隐藏的任务。", "已下载文件会一并删除，无法恢复。")
	tt.Key(0, ui.KeyEscape)
	tt.Advance(300 * time.Millisecond)
	if s.Busy || len(engine.Snapshot()) != 4 || !tt.Focused("下载分组操作 删除任务") {
		t.Fatalf("cancel should preserve tasks and return focus to the group, busy=%v tasks=%d", s.Busy, len(engine.Snapshot()))
	}
	uiClick(t, tt, "下载分组操作 删除任务")
	uiClick(t, tt, "批量删除 删除任务")
	addRemovalTasks(t, s, sub.ID, removalResource("确认过程中新增的任务", lateHash))
	project()
	tt.Frame()
	// Simulate the completion notification timer firing before deletion settles.
	s.Update(func() { s.flushNotifyBatch(sub.Anime.ID) })
	uiClick(t, tt, "确认删除 2 个任务和文件")
	awaitRemovalAction(t, s, updates)
	if !notified {
		t.Fatal("the queued completion notification was not delivered")
	}
	if s.SaveError != "" || s.Notice != "已删除 2 个下载任务" {
		t.Fatalf("batch removal result: notice=%q error=%q", s.Notice, s.SaveError)
	}
	if err := s.Core.RetryPending(t.Context()); err != nil {
		t.Fatal(err)
	}
	tasks, err := s.Core.ListTasks()
	if err != nil {
		t.Fatal(err)
	}
	want := []string{historyHash, otherHash, lateHash}
	var saved, running []string
	for _, task := range tasks {
		saved = append(saved, task.Task.Hash)
	}
	for _, snap := range engine.Snapshot() {
		running = append(running, snap.ID)
	}
	slices.Sort(saved)
	slices.Sort(running)
	if !slices.Equal(saved, want) || !slices.Equal(running, want) {
		t.Fatalf("batch removed the wrong tasks: stored=%v engine=%v want=%v", saved, running, want)
	}
}

type batchRemovalErrorEngine struct {
	*removalTestEngine
	id  string
	err error
}

func (e batchRemovalErrorEngine) Remove(id string) error {
	if id != e.id {
		return e.removalTestEngine.Remove(id)
	}
	if errors.Is(e.err, downloader.ErrRemoveCleanup) {
		return errors.Join(e.removalTestEngine.Remove(id), e.err)
	}
	return e.err
}

func TestUIBatchRemoveDownloadGroupContinuesAfterError(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{
		{"checkpoint", errors.New("cannot save task checkpoint")},
		{"cleanup", errors.Join(downloader.ErrRemoveCleanup, errors.New("file in use"))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			engine := &removalTestEngine{}
			s, tt, sub, hash, updates := removalFixture(t, engine)
			secondHash := strings.Repeat("ff", 20)
			addRemovalTasks(t, s, sub.ID, removalResource("下一集", secondHash))
			state, err := s.Core.Snapshot()
			if err != nil {
				t.Fatal(err)
			}
			s.Engine = batchRemovalErrorEngine{removalTestEngine: engine, id: hash, err: tc.err}
			s.project(state, engine.Snapshot())
			tt.Frame()
			uiClick(t, tt, "下载分组操作 删除任务")
			uiClick(t, tt, "批量删除 删除任务")
			uiClick(t, tt, "确认删除 2 个任务和文件")
			awaitRemovalAction(t, s, updates)
			if !strings.Contains(s.SaveError, "另有 1 个删除未完全成功") || !strings.Contains(s.SaveError, tc.err.Error()) {
				t.Fatalf("partial removal did not report the error: %q", s.SaveError)
			}
			tasks, err := s.Core.ListTasks()
			if err != nil {
				t.Fatal(err)
			}
			transfers := engine.Snapshot()
			if errors.Is(tc.err, downloader.ErrRemoveCleanup) {
				if len(tasks) != 0 || len(transfers) != 0 {
					t.Fatalf("cleanup failure kept transfers or prevented the next deletion: %+v %+v", tasks, transfers)
				}
			} else if len(tasks) != 1 || tasks[0].Task.Hash != hash || len(transfers) != 1 || transfers[0].ID != hash {
				t.Fatalf("checkpoint failure removed the failed task or prevented the next deletion: %+v %+v", tasks, transfers)
			}
		})
	}
}
