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

type resumeTestEngine struct {
	mu       sync.Mutex
	snapshot downloader.Snapshot
	commands []string
}

type groupPauseTestEngine struct {
	*removalTestEngine
	transfers map[string]downloader.Snapshot
	paused    []string
	failID    string
}

func (e *groupPauseTestEngine) Snapshot() []downloader.Snapshot {
	snapshots := e.removalTestEngine.Snapshot()
	for i, snapshot := range snapshots {
		if state, ok := e.transfers[snapshot.ID]; ok {
			state.ID, state.Folder = snapshot.ID, snapshot.Folder
			snapshots[i] = state
		}
	}
	return snapshots
}

func (e *groupPauseTestEngine) Pause(id string) error {
	e.paused = append(e.paused, id)
	if id == e.failID {
		return errors.New("fixture pause error")
	}
	state := e.transfers[id]
	state.Status, state.Paused = downloader.StatusPaused, true
	e.transfers[id] = state
	return nil
}

func TestBatchButtonReservesWidthAtLargeText(t *testing.T) {
	for _, pause := range []bool{true, false} {
		t.Run(fmt.Sprint(pause), func(t *testing.T) {
			s := uiFixture(t, "downloads")
			s.Downloads = s.Downloads[:1]
			s.Downloads[0].Paused = !pause
			for i := 1; i < 120; i++ {
				d := s.Downloads[0]
				d.ID = fmt.Sprint(i)
				s.Downloads = append(s.Downloads, d)
			}
			s.Engine = &batchResumeTestEngine{}
			updates := make(chan func(), 4)
			s.Update = func(fn func()) { updates <- fn }
			tt := newTestUIWith(t, s.view, 1040, 720, ui.TesterOptions{Preferences: ui.Preferences{TextScale: 2, ReduceMotion: true}})
			label, pending := "暂停全部下载（120）", "暂停中"
			if !pause {
				label, pending = "继续全部下载（120）", "恢复中"
			}
			before := requireLayoutBound(t, tt, "已停止", 1040, 720)
			uiClick(t, tt, label)
			uiRequireText(t, tt, pending)
			during := requireLayoutBound(t, tt, "已停止", 1040, 720)
			finishSubmission(t, s, updates)
			tt.Frame()
			after := requireLayoutBound(t, tt, "已停止", 1040, 720)
			if before.Y != during.Y || before.Y != after.Y {
				t.Fatalf("batch feedback moved filters: %.1f -> %.1f -> %.1f", before.Y, during.Y, after.Y)
			}
		})
	}
}

func TestFilteredDownloadsShowBatchScope(t *testing.T) {
	s := uiFixture(t, "downloads")
	s.DownloadSearch = s.Downloads[0].Title
	tt := newTestUI(t, s.view, 1320, 860)
	uiRequireText(t, tt, "1 个下载任务", "暂停全部下载（2）", "暂停本番剧（2）")
	uiClick(t, tt, "下载分组操作 "+s.anime(s.AnimeID).Title)
	uiRequireText(t, tt, "批量删除（3）")
}

func TestUIBatchPauseDownloadGroup(t *testing.T) {
	for _, name := range []string{"keyboard", "failure"} {
		t.Run(name, func(t *testing.T) {
			base := &removalTestEngine{}
			s, tt, sub, running, updates := removalFixture(t, base)
			const label = "暂停本番剧（2） 删除任务"
			queued := removalResource("搜索隐藏的排队任务", strings.Repeat("01", 20))
			paused := removalResource("选择这个番剧", strings.Repeat("02", 20))
			sharing := removalResource("已完成并分享", strings.Repeat("03", 20))
			stopped := removalResource("已停止的下载", strings.Repeat("04", 20))
			history := removalResource("历史任务", strings.Repeat("05", 20))
			failed := removalResource("失败的下载", strings.Repeat("06", 20))
			other := removalResource("另一部番剧的下载", strings.Repeat("07", 20))
			addRemovalTasks(t, s, sub.ID, queued, paused, sharing, stopped, history, failed)
			if _, err := s.Core.CreateSubscription(t.Context(), core.Anime{ID: "other", Title: "另一部番剧"},
				core.Group{ID: "other-group"}, core.Rule{}, []core.Resource{other}, []string{other.ID}); err != nil {
				t.Fatal(err)
			}
			engine := &groupPauseTestEngine{removalTestEngine: base, transfers: map[string]downloader.Snapshot{
				running:    {Progress: .43},
				queued.ID:  {Progress: .2, Status: downloader.StatusQueued},
				paused.ID:  {Progress: .4, Paused: true},
				sharing.ID: {Progress: 1},
				stopped.ID: {Progress: .5, ManuallyStopped: true},
				history.ID: {Progress: 1, AutoStopped: true},
				failed.ID:  {Error: "连接失败"},
				other.ID:   {Progress: .6},
			}}
			if name == "failure" {
				engine.failID = queued.ID
			}
			s.Engine = engine
			snapshot, err := s.Core.Snapshot()
			if err != nil {
				t.Fatal(err)
			}
			s.project(snapshot, engine.Snapshot())
			s.DownloadFilter, s.DownloadSearch = downloadsPaused, paused.Title
			s.CollapsedDownloads = map[string]bool{sub.Anime.ID: true}
			tt.Frame()
			uiRequireText(t, tt, "1 个下载任务，已暂停 1")
			if name == "keyboard" {
				for range 30 {
					if tt.Focused(label) {
						break
					}
					tt.Key(0, ui.KeyTab)
				}
				if !tt.Focused(label) {
					t.Fatalf("collapsed group does not offer %q by keyboard", label)
				}
				tt.Key(0, ui.KeyEnter)
			} else {
				uiClick(t, tt, label)
			}
			awaitRemovalAction(t, s, updates)
			if want := []string{queued.ID, running}; !slices.Equal(engine.paused, want) {
				t.Fatalf("paused %v, want the group's queued then running task %v", engine.paused, want)
			}
			if !engine.transfers[running].Paused || engine.transfers[running].Progress != .43 {
				t.Fatalf("running task did not pause with its progress: %+v", engine.transfers[running])
			}
			tt.Frame()
			if name == "failure" {
				if !strings.Contains(s.SaveError, "已暂停 1 个下载任务，另有 1 个暂停未完全成功") || !strings.Contains(s.SaveError, "fixture pause error") || s.Notice != "" {
					t.Fatalf("partial failure result: notice=%q error=%q", s.Notice, s.SaveError)
				}
				if _, ok := tt.Find("暂停本番剧（1） 删除任务"); !ok {
					t.Fatal("remaining queued task cannot be paused")
				}
				return
			}
			if !tt.Focused("搜索下载") {
				t.Fatal("keyboard focus was lost after the batch action disappeared")
			}
			if s.SaveError != "" || s.Notice != "已暂停 2 个下载任务" || !engine.transfers[queued.ID].Paused {
				t.Fatalf("batch pause result: notice=%q error=%q", s.Notice, s.SaveError)
			}
			if tt.HasText("暂停本番剧") {
				t.Fatal("fully paused group still offers batch pause")
			}
		})
	}
}

func (e *resumeTestEngine) Ensure(task core.DownloadTask) error {
	if task.Hash != e.snapshot.ID {
		return fmt.Errorf("unexpected task %q", task.Hash)
	}
	return nil
}

func (e *resumeTestEngine) Snapshot() []downloader.Snapshot {
	e.mu.Lock()
	defer e.mu.Unlock()
	return []downloader.Snapshot{e.snapshot}
}

func (e *resumeTestEngine) Pause(id string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if id != e.snapshot.ID {
		return fmt.Errorf("pause of unexpected task %q", id)
	}
	e.commands = append(e.commands, "pause")
	e.snapshot.Paused = true
	return nil
}

func (e *resumeTestEngine) Resume(id string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if id != e.snapshot.ID {
		return fmt.Errorf("resume of unexpected task %q", id)
	}
	e.commands = append(e.commands, "resume")
	e.snapshot.Paused, e.snapshot.ManuallyStopped = false, false
	return nil
}

func (*resumeTestEngine) DownloadFiles(string) ([]downloader.DownloadedFile, error) {
	return nil, fmt.Errorf("unexpected files")
}
func (*resumeTestEngine) PlayableFiles(string) ([]string, error) {
	return nil, fmt.Errorf("unexpected play")
}
func (*resumeTestEngine) Stop(string) error                     { return fmt.Errorf("unexpected stop") }
func (*resumeTestEngine) Remove(string) error                   { return fmt.Errorf("unexpected removal") }
func (*resumeTestEngine) SetUploadLimit(int64) error            { return fmt.Errorf("unexpected upload limit") }
func (*resumeTestEngine) SetDownloadLimit(int)                  {}
func (*resumeTestEngine) SetSeedTarget(time.Duration)           {}
func (*resumeTestEngine) SetRatioTarget(float64)                {}
func (*resumeTestEngine) SetTrackerSettings([]string, []string) {}
func (*resumeTestEngine) SetRemoteTrackers([]string)            {}

func TestUIDownloadTransferActionChangesIntentOnce(t *testing.T) {
	for _, tc := range []struct {
		name       string
		paused     bool
		stopped    bool
		button     string
		command    string
		wantPaused bool
	}{
		{name: "stopped", stopped: true, button: "继续", command: "resume"},
		{name: "paused", paused: true, button: "继续", command: "resume"},
		{name: "paused-and-stopped", paused: true, stopped: true, button: "继续", command: "resume"},
		{name: "downloading", button: "暂停", command: "pause", wantPaused: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hash := strings.Repeat("ab", 20)
			engine := &resumeTestEngine{snapshot: downloader.Snapshot{
				ID: hash, Progress: .43, Paused: tc.paused, ManuallyStopped: tc.stopped,
			}}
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
			resource := core.Resource{ID: "episode-1", Title: "[Resume] 01 [1080p]", Magnet: "magnet:?xt=urn:btih:" + hash}
			if _, err := kernel.CreateSubscription(context.Background(), core.Anime{ID: "resume-anime", Title: "继续下载"}, core.Group{ID: "resume-group"}, core.Rule{}, []core.Resource{resource}, []string{resource.ID}); err != nil {
				t.Fatal(err)
			}
			state, err := kernel.Snapshot()
			if err != nil {
				t.Fatal(err)
			}
			s := uiFixture(t, "downloads")
			s.Core, s.Engine, s.Ctx = kernel, engine, context.Background()
			updates := make(chan func(), 2)
			s.Update = func(fn func()) { updates <- fn }
			s.project(state, engine.Snapshot())
			tt := newTestUI(t, s.view, 1320, 860)
			uiClick(t, tt, tc.button)
			progress := "恢复中"
			if tc.wantPaused {
				progress = "暂停中"
			}
			uiRequireText(t, tt, progress)
			deadline := time.NewTimer(5 * time.Second)
			defer deadline.Stop()
			for s.Busy {
				select {
				case update := <-updates:
					update()
				case <-deadline.C:
					t.Fatalf("download action did not finish: error=%q", s.SaveError)
				}
			}
			notice := "已恢复下载"
			if tc.wantPaused {
				notice = "已暂停下载"
			}
			if s.SaveError != "" || s.Notice != notice {
				t.Fatalf("download action: notice=%q error=%q", s.Notice, s.SaveError)
			}
			engine.mu.Lock()
			commands := append([]string(nil), engine.commands...)
			engine.mu.Unlock()
			if len(commands) != 1 || commands[0] != tc.command {
				t.Errorf("one %q click sent %v; want one %s command", tc.button, commands, tc.command)
			}
			if len(s.Downloads) != 1 {
				t.Fatalf("projected downloads = %+v", s.Downloads)
			}
			download := s.Downloads[0]
			if download.Paused != tc.wantPaused || download.Stopped || download.Progress != .43 {
				t.Errorf("one %q click left paused=%v stopped=%v progress=%v; want paused=%v stopped=false progress=0.43", tc.button, download.Paused, download.Stopped, download.Progress, tc.wantPaused)
			}
			tt.Frame()
			next := "暂停"
			if tc.wantPaused {
				next = "继续"
			}
			if _, ok := tt.Find(next); !ok {
				t.Errorf("updated download card lacks %q action", next)
			}
		})
	}
}
