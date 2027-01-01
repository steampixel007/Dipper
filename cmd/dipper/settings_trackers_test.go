package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/steampixel007/Dipper/internal/core"
	"github.com/steampixel007/Dipper/internal/source"
	"github.com/steampixel007/Dipper/internal/trackers"
)

type trackerTestEngine struct {
	downloadLimitTestEngine
	applied, disabled, remote []string
}

func (engine *trackerTestEngine) SetTrackerSettings(urls, disabled []string) {
	engine.applied = slices.Clone(urls)
	engine.disabled = slices.Clone(disabled)
}

func (engine *trackerTestEngine) SetRemoteTrackers(urls []string) {
	engine.remote = slices.Clone(urls)
}

func TestUISettingsShowsSingleLayerTrackerManager(t *testing.T) {
	const address = "udp://recommended.example:1337/announce"
	s := uiFixture(t, "settings")
	s.trackerAutomatic = trackers.List{URLs: []string{address}}
	tt := newTestUI(t, s.view, 1040, 720)
	uiScrollTo(t, tt, "管理地址")
	uiRequireText(t, tt, "查找下载来源", "管理地址")
	uiClick(t, tt, "管理地址")
	uiRequireText(t, tt, "查找下载来源", "使用 Dipper 推荐清单", "1 个地址 · 自动更新 · 来自 XIU2", "在线清单", "手动添加的地址")
	for _, legacy := range []string{"默认地址", "查看 Dipper 推荐清单", "预览地址", "订阅清单", "已删除的地址"} {
		if tt.HasText(legacy) {
			t.Fatalf("single-layer tracker manager should not render legacy UI %q", legacy)
		}
	}
	uiClick(t, tt, "取消")
	if s.trackerManagerOpen {
		t.Fatal("cancel left the manager open")
	}
}

func TestTrackerManagerAddsListsSavesAndKeepsLastGoodList(t *testing.T) {
	const manual = "udp://manual.example:1337/announce"
	const subscribed = "https://tracker.example/announce"
	fail := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		select {
		case <-fail:
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			_, _ = w.Write([]byte(manual + "\n" + subscribed + "\n" + manual))
		}
	}))
	defer server.Close()

	s := uiFixture(t, "settings")
	database := filepath.Join(s.Dir, "dipper.db")
	kernel, err := core.Open(database, core.Options{DisableScheduler: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { kernel.Close() })
	s.Core, s.Ctx = kernel, t.Context()
	engine := &trackerTestEngine{}
	s.Engine = engine
	updates := make(chan func(), 1)
	s.Update = func(update func()) { updates <- update }
	waitForRefresh := func() {
		t.Helper()
		select {
		case update := <-updates:
			update()
		case <-time.After(3 * time.Second):
			t.Fatal("tracker list read never finished")
		}
	}

	tt := newTestUI(t, s.view, 1040, 720)
	uiScrollTo(t, tt, "管理地址")
	uiClick(t, tt, "管理地址")
	draft := s.trackerManager
	draft.manualText = manual + "\n" + manual
	draft.listInput = server.URL
	tt.Frame()
	uiClick(t, tt, "添加")
	waitForRefresh()
	tt.Frame()
	uiRequireText(t, tt, server.URL)
	if len(engine.applied) != 0 || len(s.TrackerLists) != 0 {
		t.Fatal("adding a list applied unsaved settings before Save")
	}
	uiClick(t, tt, "保存修改")
	settings, err := kernel.GetSettings()
	want := []string{manual, subscribed}
	if err != nil || settings.ExtraTrackers != manual || len(settings.TrackerLists) != 1 ||
		settings.TrackerLists[0].URL != server.URL || settings.TrackerLists[0].FetchedAt.IsZero() ||
		!slices.Equal(settings.ActiveExtraTrackers(), want) || !slices.Equal(engine.applied, want) {
		t.Fatalf("tracker save did not persist and apply: %+v, applied=%v, error=%v", settings, engine.applied, err)
	}

	// Failed refresh preserves the last good list, and Cancel discards removals.
	close(fail)
	s.openTrackerManager()
	tt.Frame()
	uiClick(t, tt, "更新 "+server.URL)
	waitForRefresh()
	tt.Frame()
	if !s.trackerManager.failed || !slices.Equal(s.trackerManager.lists[0].Trackers, want) {
		t.Fatalf("failed refresh replaced cached list: %+v", s.trackerManager)
	}
	uiClick(t, tt, "删除 "+server.URL)
	uiClick(t, tt, "取消")
	if len(s.TrackerLists) != 1 || !slices.Equal(engine.applied, want) {
		t.Fatal("cancel applied edits")
	}

	// Deleting and saving removes the subscription.
	s.openTrackerManager()
	tt.Frame()
	uiClick(t, tt, "删除 "+server.URL)
	uiClick(t, tt, "保存修改")
	settings, err = kernel.GetSettings()
	if err != nil || len(settings.TrackerLists) != 0 || !slices.Equal(engine.applied, []string{manual}) {
		t.Fatalf("deleted subscription was not removed: %+v, applied=%v, error=%v", settings, engine.applied, err)
	}
}

func TestTrackerManagerDisablesAndRestoresRecommendedListDuringRefresh(t *testing.T) {
	const cached = "udp://cached.example:1337/announce"
	const fetched = "https://updated.example/announce"
	s := uiFixture(t, "settings")
	database := filepath.Join(s.Dir, "dipper.db")
	kernel, err := core.Open(database, core.Options{DisableScheduler: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { kernel.Close() })
	engine := &trackerTestEngine{}
	s.Core, s.Engine, s.Source, s.Ctx = kernel, engine, source.New(""), t.Context()
	s.trackerAutomatic = trackers.List{URLs: []string{cached}}
	s.applyAutomaticTrackerList()
	if !slices.Equal(engine.remote, []string{cached}) {
		t.Fatalf("cached recommendation should be used by default: %v", engine.remote)
	}
	release := make(chan struct{})
	updates := make(chan func(), 1)
	s.Update = func(update func()) { updates <- update }
	s.trackerFetcher = func(ctx context.Context, _ string) ([]byte, error) {
		select {
		case <-release:
			return []byte(fetched + "\n"), nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	s.refreshAutomaticTrackerList()

	s.openTrackerManager()
	tt := newTestUI(t, s.view, 1040, 720)
	tt.Advance(300 * time.Millisecond)
	uiClick(t, tt, "使用 Dipper 推荐清单")
	if !slices.Equal(engine.remote, []string{cached}) {
		t.Fatal("toggling the recommended list applied unsaved settings")
	}
	uiClick(t, tt, "保存修改")
	close(release)
	select {
	case update := <-updates:
		update()
	case <-time.After(3 * time.Second):
		t.Fatal("automatic list refresh did not finish")
	}
	if len(engine.remote) != 0 {
		t.Fatalf("the disabled recommendation still supplies addresses: %v", engine.remote)
	}

	reopened, err := core.Open(database, core.Options{DisableScheduler: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { reopened.Close() })
	s.Core = reopened
	settings, err := reopened.GetSettings()
	if err != nil {
		t.Fatal(err)
	}
	cache := trackers.Load(filepath.Join(s.Dir, "trackers.json"))
	if !slices.Equal(cache.URLs, []string{fetched}) || len(activeAutomaticTrackers(cache, settings.AutomaticTrackersDisabled)) != 0 {
		t.Fatalf("startup would apply the disabled list: %+v, disabled=%v", cache, settings.AutomaticTrackersDisabled)
	}
	s.trackerAutomatic = cache
	if err := s.loadSaved(); err != nil {
		t.Fatal(err)
	}
	s.openTrackerManager()
	tt.Frame()
	uiClick(t, tt, "使用 Dipper 推荐清单")
	uiClick(t, tt, "保存修改")
	settings, err = reopened.GetSettings()
	if err != nil || settings.AutomaticTrackersDisabled || !slices.Equal(engine.remote, []string{fetched}) {
		t.Fatalf("restored recommendation did not reach the settings and engine: %+v, %v, %v", settings, engine.remote, err)
	}
}

func TestTrackerManagerRejectsInvalidManualBatchOnSave(t *testing.T) {
	s := uiFixture(t, "settings")
	database := filepath.Join(s.Dir, "dipper.db")
	kernel, err := core.Open(database, core.Options{DisableScheduler: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { kernel.Close() })
	s.Core = kernel
	s.ExtraTrackers = "udp://first.example:1337/announce"
	s.openTrackerManager()
	draft := s.trackerManager
	draft.manualText = "udp://second.example:1337/announce\nftp://invalid.example/announce"
	s.saveTrackerManager(draft)
	if !draft.failed || !s.trackerManagerOpen || s.ExtraTrackers != "udp://first.example:1337/announce" {
		t.Fatalf("invalid batch should fail and preserve existing trackers: open=%v extra=%q draft=%+v", s.trackerManagerOpen, s.ExtraTrackers, draft)
	}
}

func TestTrackerManagerPreservesLegacyDisabledExceptNewlyAddedManual(t *testing.T) {
	const unchangedDisabled = "udp://unchanged-blocked.example:1337/announce"
	const keptDisabled = "udp://blocked.example:1337/announce"
	const readdedManual = "udp://manual.example:1337/announce"
	s := uiFixture(t, "settings")
	database := filepath.Join(s.Dir, "dipper.db")
	kernel, err := core.Open(database, core.Options{DisableScheduler: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { kernel.Close() })
	engine := &trackerTestEngine{}
	s.Core, s.Engine = kernel, engine
	s.ExtraTrackers = unchangedDisabled
	s.DisabledTrackers = []string{unchangedDisabled, keptDisabled, readdedManual}

	// Saving without changing manualText preserves existing exclusions even when
	// the address was already present in ExtraTrackers.
	s.openTrackerManager()
	s.saveTrackerManager(s.trackerManager)
	settings, err := kernel.GetSettings()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(settings.DisabledTrackers, []string{unchangedDisabled, keptDisabled, readdedManual}) {
		t.Fatalf("unchanged save altered DisabledTrackers = %v", settings.DisabledTrackers)
	}

	// Newly adding an address in manualText removes only that address's exclusion.
	s.openTrackerManager()
	s.trackerManager.manualText = unchangedDisabled + "\n" + readdedManual
	s.saveTrackerManager(s.trackerManager)

	settings, err = kernel.GetSettings()
	if err != nil {
		t.Fatal(err)
	}
	wantDisabled := []string{unchangedDisabled, keptDisabled}
	if !slices.Equal(settings.DisabledTrackers, wantDisabled) {
		t.Fatalf("DisabledTrackers = %v, want %v", settings.DisabledTrackers, wantDisabled)
	}
	if !slices.Equal(engine.applied, []string{unchangedDisabled, readdedManual}) || !slices.Equal(engine.disabled, wantDisabled) {
		t.Fatalf("engine trackers = (applied=%v, disabled=%v)", engine.applied, engine.disabled)
	}
}

func TestTrackerManagerRefreshPreservesDisabledSubscriptionFlag(t *testing.T) {
	const updatedTracker = "https://refreshed.example/announce"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(updatedTracker + "\n"))
	}))
	defer server.Close()

	s := uiFixture(t, "settings")
	s.Ctx = t.Context()
	updates := make(chan func(), 1)
	s.Update = func(update func()) { updates <- update }
	s.TrackerLists = []core.TrackerList{{
		URL:       server.URL,
		Trackers:  []string{"https://old.example/announce"},
		FetchedAt: time.Now().Add(-time.Hour),
		Disabled:  true,
	}}
	s.openTrackerManager()
	s.readTrackerList(s.trackerManager, 0)
	select {
	case update := <-updates:
		update()
	case <-time.After(3 * time.Second):
		t.Fatal("tracker list refresh never finished")
	}
	if len(s.trackerManager.lists) != 1 || !s.trackerManager.lists[0].Disabled {
		t.Fatalf("refresh cleared Disabled flag on legacy disabled subscription: %+v", s.trackerManager.lists)
	}
	if !slices.Equal(s.trackerManager.lists[0].Trackers, []string{updatedTracker}) {
		t.Fatalf("refresh did not update trackers: %+v", s.trackerManager.lists[0].Trackers)
	}
}
