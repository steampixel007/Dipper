package main

import (
	"fmt"
	"image/color"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/steampixel007/Dipper/internal/core"
)

func TestUIQueueMembershipReflowsThroughTheLastTask(t *testing.T) {
	s := uiFixture(t, "downloads")
	s.ReduceEffects = false
	first, last := s.Downloads[0], s.Downloads[2]
	first.Progress = 1
	s.Downloads = []Download{first, last}
	tt := newTestUI(t, s.view, 1320, 950)
	tt.Advance(350 * time.Millisecond)
	tt.Frame()
	m := &s.downloadListMotion
	firstKey, lastKey := "task-"+first.ID, "task-"+last.ID
	start := m.current.pieces[lastKey].box
	s.Downloads[0].Stopped = true
	tt.Frame()
	tt.Advance(45 * time.Millisecond)
	tt.Frame()
	middle, destination := m.shown.pieces[lastKey], m.current.pieces[lastKey]
	if middle.box.Y >= start.Y || middle.box.Y <= destination.box.Y || middle.opacity != 1 {
		t.Fatalf("surviving task did not move continuously between rows: start=%+v painted=%+v end=%+v", start, middle.box, destination.box)
	}
	if exiting := m.shown.pieces[firstKey]; exiting.opacity <= 0 || exiting.opacity >= 1 {
		t.Fatalf("departing task did not fade from its original row: opacity %.2f", exiting.opacity)
	}
	s.Downloads[1].Stopped = true
	tt.Frame()
	if from := m.from.pieces[lastKey]; from.box != middle.box {
		t.Fatalf("second task exit started at %+v instead of visibly interrupted %+v", from.box, middle.box)
	}
	tt.Advance(160 * time.Millisecond)
	tt.Frame()
	if empty := m.shown.pieces["downloads-idle-empty"]; empty.opacity <= 0 || empty.opacity >= 1 {
		t.Fatalf("idle view did not fade in after the last exit: opacity %.2f", empty.opacity)
	}
	tt.Advance(120 * time.Millisecond)
	uiRequireText(t, tt, "当前没有进行中的任务")
}

func TestUIResourceEpisodeFilterKeepsTheSelectedRowInMotion(t *testing.T) {
	s := uiFixture(t, "detail")
	s.ViewResources = true
	s.ReduceEffects = false
	tt := newTestUI(t, s.view, 1320, 940)
	tt.Advance(350 * time.Millisecond)
	tt.Frame()
	m := &s.resourceListMotion
	id := s.ResourceList[1].ID
	start := m.current.pieces[id].box
	hit := m.current.hits["filter-episode-"+id]
	if !browseRectVisible(hit) {
		t.Fatal("the original episode badge has no visible hit area")
	}
	if err := tt.Click("本集匹配 2 条"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(48 * time.Millisecond)
	tt.Frame()
	frame, resting := m.shown.pieces[id], m.current.pieces[id]
	if frame.box.Y <= resting.box.Y || frame.box.Y >= start.Y || frame.opacity != 1 {
		t.Fatalf("selected episode did not keep its row between anchors: start=%+v painted=%+v end=%+v", start, frame.box, resting.box)
	}
	tt.ClickAt(hit.X+hit.W/2, hit.Y+hit.H/2)
	if s.EpisodeFilter != "" {
		t.Fatal("a rapid second click at the original badge did not clear the episode filter")
	}
	tt.Frame()
	if from := m.from.pieces[id]; from.box != frame.box || !tt.Focused("本集匹配 2 条") {
		t.Fatalf("unfiltering failed to keep episode and focus: start=%+v want=%+v", from.box, frame.box)
	}
	tt.Advance(300 * time.Millisecond)
	uiRequireText(t, tt, "星海旅记 - 01")
}

func TestUIVersionSetupCarriesOnePosterAndReversesInFlight(t *testing.T) {
	for _, layout := range []struct {
		name  string
		width int
	}{{"drawer", 1320}, {"dialog", 960}} {
		t.Run(layout.name, func(t *testing.T) {
			checkVersionSetupHero(t, layout.width)
		})
	}
}

func checkVersionSetupHero(t *testing.T, width int) {
	t.Helper()
	const coverName = "version-setup-hero.jpg"
	registerSolidTestCover(t, coverName, color.NRGBA{R: 24, G: 220, B: 48, A: 255})
	s := uiFixture(t, "browse")
	s.ReduceEffects = false
	s.Catalog = s.Catalog[:1]
	s.Subscriptions = nil
	s.Catalog[0].Cover = coverName
	s.Catalog[0].Title = strings.Repeat("星海旅记在远方相遇", 6)
	s.KnownAnime[s.Catalog[0].ID] = s.Catalog[0]
	tt := newTestUI(t, s.view, width, 920)
	tt.Advance(350 * time.Millisecond)
	uiClick(t, tt, "查看 "+s.Catalog[0].Title)
	m := &s.versionHero
	before := m.painted
	if err := tt.Click("选择观看版本"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(64 * time.Millisecond)
	tt.Frame()
	shown := m.shown
	if shown.cover.bitmap == nil || shown.cover.bitmap != before.cover.bitmap ||
		shown.cover.box.W >= before.cover.box.W || shown.cover.box.W <= m.painted.cover.box.W || len(shown.title.titleGlyphs) == 0 {
		t.Fatalf("version setup did not carry one poster and title across the window: source=%+v painted=%+v destination=%+v", before.cover.box, shown.cover.box, m.painted.cover.box)
	}
	if pixels := countSolidGreenPixels(tt.Image(), shown.cover.box); pixels < 300 {
		t.Fatalf("flight rectangle did not contain the moving poster: %d pixels", pixels)
	}
	tt.Key(s.backShortcut())
	if m.flight == nil || m.coverFrom.box != shown.cover.box || m.flight.from.title != shown.title.title {
		t.Fatalf("back navigation did not reverse the painted cover and title at %+v / %+v", shown.cover.box, shown.title.title)
	}
	tt.Advance(350 * time.Millisecond)
	if s.Page != "browse" || !tt.Focused("选择观看版本") {
		t.Fatal("returning to the drawer did not restore the version button")
	}
}

func TestUIHistoryMenuFadesOutAndReopensWithReducedMotion(t *testing.T) {
	s := uiFixture(t, "downloads")
	s.Downloads = s.Downloads[2:3]
	s.Downloads[0].Stopped = true
	tt := newTestUI(t, s.view, 1320, 840)
	uiClick(t, tt, "下载记录 1")
	label := "下载记录操作 " + s.Downloads[0].ID
	closed := cloneImage(tt.Image())
	uiClick(t, tt, label)
	region := requireLayoutBound(t, tt, "删除或重新下载", 1320, 840)
	open := cloneImage(tt.Image())
	tt.Key(0, ui.KeyEscape)
	tt.Advance(64 * time.Millisecond)
	tt.Frame()
	middle := cloneImage(tt.Image())
	if diff := countDiffPixels(closed, middle, region, 12); diff < 35 ||
		countDiffPixels(open, middle, region, 12) < 35 || !tt.Focused(label) {
		t.Fatalf("closed history menu did not keep a fading image and return focus: %d differing pixels", diff)
	}
	tt.Key(0, ui.KeyEnter)
	if diff := countDiffPixels(middle, tt.Image(), region, 15); diff > 20 {
		t.Fatalf("reopening the history menu changed %d pixels of its last visible frame", diff)
	}
	uiRequireText(t, tt, "删除或重新下载")
}

func TestUILibraryHeadingMovesThroughTheTopbarGap(t *testing.T) {
	s := uiFixture(t, "episodes")
	s.LibraryID = s.Subscriptions[0].ID
	s.ReduceEffects = false
	hide := false
	tt := newTestUIWith(t, func(c *ui.Context) {
		s.view(c)
		if hide {
			s.resourceTitle.viewport = ui.Element{}
		}
	}, 1040, 540, ui.TesterOptions{Preferences: ui.Preferences{TextScale: 2}})
	tt.Advance(350 * time.Millisecond)
	s.EpisodesScroll.Y = 78
	tt.Frame()
	mid := cloneImage(tt.Image())
	hide = true
	tt.Frame()
	band := ui.Rect{X: sidebarWidth, Y: 24, W: 600, H: 146}
	if diff := countDiffPixels(mid, tt.Image(), band, 18); diff < 40 {
		t.Fatalf("the enlarged library heading did not paint between its scroll anchors: %d pixels", diff)
	}
	hide = false
	s.EpisodesScroll.Y = 108
	tt.Frame()
	s.EpisodesScroll.Y = 78
	tt.Frame()
	if diff := countDiffPixels(mid, tt.Image(), band, 2); diff != 0 {
		t.Fatalf("reverse scrolling changed %d pixels at the same title position", diff)
	}
}

func TestUIRemoveDialogGrowsFromTheTaskButtonAndReopens(t *testing.T) {
	s := uiFixture(t, "downloads")
	s.ReduceEffects = false
	s.Downloads = s.Downloads[2:3]
	tt := newTestUI(t, s.view, 1320, 860)
	tt.Advance(350 * time.Millisecond)
	remove, ok := tt.AccessByRole(ui.RoleButton, "删除")
	if !ok || !browseRectVisible(remove.Bounds) {
		t.Fatal("未找到可见的删除按钮")
	}
	button := remove.Bounds
	tt.Move(button.X+button.W/2, button.Y+button.H/2)
	if err := tt.Click("删除"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(62 * time.Millisecond)
	tt.Frame()
	panel := s.removeDialogNav.lastPanelRect
	m := &s.removePanelMotion
	shown := m.shown.box
	start := m.from.box
	if start.X != button.X || start.Y != button.Y || start.X+start.W != button.X+button.W || start.Y+start.H != button.Y+button.H {
		t.Fatalf("删除弹窗起点与按钮边界不一致，按钮为 %+v，起点为 %+v", button, start)
	}
	if shown.W <= button.W || shown.W >= panel.W || !tt.Focused("取消") {
		t.Fatalf("remove dialog did not grow from the task's own button: button=%+v start=%+v shown=%+v panel=%+v", button, m.from.box, shown, panel)
	}
	tt.Key(0, ui.KeyEscape)
	if m.from.box != shown || !tt.Focused("删除") {
		t.Fatalf("dismissing did not start at the painted frame or restore focus to the button: %+v", m.from.box)
	}
	tt.Advance(45 * time.Millisecond)
	tt.Frame()
	closing := m.shown.box
	tt.Key(0, ui.KeyEnter)
	if m.from.box != closing || !tt.Focused("取消") {
		t.Fatalf("reopening did not start at the closing frame: %+v want %+v", m.from.box, closing)
	}
}

func TestUISetupEpisodeComparisonReversesFromTheVisibleRow(t *testing.T) {
	s := uiFixture(t, "detail")
	s.ReduceEffects = false
	s.ResourceList[2].Title = s.ResourceList[1].Title
	s.ResourceList[2].Tokens = s.ResourceList[1].Tokens
	s.setupVersions()
	s.ShowEpisodeDetails = true
	tt := newTestUI(t, s.view, 1320, 1080)
	const action = "同集 2 条 · 更换"
	uiScrollTo(t, tt, action)
	tt.Advance(350 * time.Millisecond)
	_, byEpisode := s.episodeChoices(s.matchingResources())
	id := byEpisode[s.ResourceList[1].Episode].ID
	m := &s.setupEpisodeMotion
	start := m.current.pieces[id].box
	originalHit := requireLayoutBound(t, tt, action, 1320, 1080)
	if err := tt.Click(action); err != nil {
		t.Fatal(err)
	}
	tt.Advance(75 * time.Millisecond)
	tt.Frame()
	shown := m.shown.pieces[id]
	if !browseRectVisible(start) || shown.opacity != 1 || shown.box.Y == start.Y || shown.box.Y == m.current.pieces[id].box.Y {
		t.Fatalf("comparison did not carry the selected release %q from its original row: start=%+v shown=%+v filter=%q ids=%v viewport=%+v",
			id, start, shown.box, s.EpisodeFilter, m.ids, m.viewport)
	}
	tt.ClickAt(originalHit.X+originalHit.W/2, originalHit.Y+originalHit.H/2)
	if s.EpisodeFilter != "" || m.from.pieces[id].box != shown.box || !tt.Focused(action) {
		t.Fatalf("return did not reuse the painted row and restore the original action: filter=%q row=%+v", s.EpisodeFilter, m.from.pieces[id].box)
	}
}

func TestUISetupVersionChoicesMoveOutOfTheExpandedSection(t *testing.T) {
	s := uiFixture(t, "detail")
	s.ReduceEffects = false
	s.VersionSetup = true
	s.Downloads = nil
	for _, height := range []int{2160, 1440, 1080, 900, 720} {
		lang := core.SubtitleSimplified
		if height == 720 {
			lang = core.SubtitleTraditional
		}
		version := core.ReleaseVersion{Height: height, Language: lang, Video: "AVC", Container: "MP4"}
		s.Versions = append(s.Versions, versionOption{ReleaseVersion: version, count: 1, episodes: 1, typicalBytes: int64(height) * 1024 * 1024})
	}
	s.applyRecommendedVersion()
	s.versionOptionsOpen = true
	s.ShowAllVersions = true
	tt := ui.NewTesterWith(s.view, 1320, 1080, ui.TesterOptions{Dark: true})
	tt.Advance(350 * time.Millisecond)
	m := &s.setupVersionMotion
	key := versionChoiceKey(s.Versions[4].ReleaseVersion)
	start := m.current.pieces[key].box
	if err := tt.Click("省空间"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(64 * time.Millisecond)
	tt.Frame()
	shown, end := m.shown.pieces[key], m.current.pieces[key]
	if !browseRectVisible(end.box) || shown.opacity != 1 || shown.box.Y >= start.Y || shown.box.Y <= end.box.Y {
		t.Fatalf("version did not travel from expanded choices to the first four: start=%+v painted=%+v end=%+v", start, shown.box, end.box)
	}
	if err := tt.Click("繁体"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if m.from.pieces[key].box != shown.box {
		t.Fatalf("subtitle filter did not start on the last painted version: %+v", m.from.pieces[key].box)
	}
	tt.Advance(300 * time.Millisecond)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	beforeFade := m.current.pieces[key].box
	if !browseRectVisible(beforeFade) {
		t.Fatal("切换至简体前未显示繁体版本")
	}
	if err := tt.Click("简体"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(64 * time.Millisecond)
	tt.Frame()
	fading := m.shown.pieces[key]
	if m.duration != gridReducedDuration || fading.box != beforeFade || fading.opacity <= 0 || fading.opacity >= 1 {
		t.Fatalf("减少动态效果时，繁体版本应原地淡出，时长为 %v，当前边界为 %+v，原边界为 %+v，不透明度为 %v", m.duration, fading.box, beforeFade, fading.opacity)
	}
}

func TestUIBrowseLibraryHeroReturnsBeforeSettling(t *testing.T) {
	for _, width := range []int{960, 1320} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			s := uiFixture(t, "browse")
			s.ReduceEffects = false
			s.Catalog[0].Cover = ""
			s.Catalog[0].Title = strings.Repeat("星海旅记在远方相遇", 5)
			s.KnownAnime[s.Catalog[0].ID] = s.Catalog[0]
			tt := ui.NewTester(s.view, width, 900)
			tt.UseScreenReader()
			uiClick(t, tt, "查看 "+s.Catalog[0].Title)
			if err := tt.Click("进入剧集库"); err != nil {
				t.Fatal(err)
			}
			tt.Advance(64 * time.Millisecond)
			tt.Frame()
			m := &s.versionHero
			shown := m.shown
			if !shown.cover.missing || shown.cover.box == m.painted.cover.box || len(shown.title.titleGlyphs) == 0 {
				t.Fatalf("library did not carry its missing-cover mark and wrapped title: shown=%+v", shown.cover.box)
			}
			tt.Key(s.backShortcut())
			if m.flight == nil || m.coverFrom.box != shown.cover.box || m.flight.from.title != shown.title.title {
				t.Fatal("returning early did not use the cover and title from the most recent frame")
			}
			tt.Advance(350 * time.Millisecond)
			if !tt.Focused("进入剧集库") {
				t.Fatal("returning did not restore focus to the library button")
			}
		})
	}
}

func TestUIEpisodeMenuReopensFromItsClosingFrame(t *testing.T) {
	s := uiFixture(t, "episodes")
	s.LibraryID = s.Subscriptions[0].ID
	s.Downloads = s.Downloads[2:3]
	s.ReduceEffects = false
	tt := newTestUI(t, s.view, 1320, 860)
	trigger := "剧集操作 " + s.Downloads[0].ID
	tt.Advance(350 * time.Millisecond)
	closed := cloneImage(tt.Image())
	uiClick(t, tt, trigger)
	item := requireLayoutBound(t, tt, watchText.markWatched, 1320, 860)
	tt.Move(480, 650)
	tt.Key(0, ui.KeyEscape)
	tt.Advance(35 * time.Millisecond)
	first := cloneImage(tt.Image())
	// Stay inside the menu panel (12px top padding + 1px border above item) so the
	// trigger button's focus ring above the panel is not counted as menu motion.
	band := ui.Rect{X: item.X - 20, Y: item.Y - 14, W: item.W + 40, H: 150}
	if diff := countDiffPixels(closed, first, band, 15); diff < 200 {
		t.Fatalf("closing menu lost its panel after 35 ms: %d pixels", diff)
	}
	tt.Key(0, ui.KeyEnter)
	if diff := countDiffPixels(first, tt.Image(), band, 15); diff > 100 {
		t.Fatalf("the first reopened frame jumped by %d pixels", diff)
	}
	if got := requireLayoutBound(t, tt, watchText.markWatched, 1320, 860); got != item {
		t.Fatalf("menu item hit area moved during the reversal: was %+v, now %+v", item, got)
	}
}

func TestUISeasonLoadCarriesSharedPostersWithoutKeepingTheirActions(t *testing.T) {
	s := uiFixture(t, "browse")
	s.ReduceEffects = false
	shared, other := s.Catalog[0], s.Catalog[1]
	tt := newTestUI(t, s.view, 1320, 860)
	tt.Advance(350 * time.Millisecond)
	m := &s.browseGridMotion
	from := m.current[shared.ID]
	s.changeSeason(1)
	s.Catalog, s.SourceLoading = nil, true
	tt.Frame()
	status := requireLayoutBound(t, tt, "正在加载番剧目录…", 1320, 860)
	if status.Y+status.H > m.viewport.Y {
		t.Fatalf("loading status overlaps the retained catalog viewport: status=%+v viewport=%+v", status, m.viewport)
	}
	if m.held[shared.ID].box != from.box || !browseRectVisible(from.box) {
		t.Fatal("the shared poster disappeared when the next quarter began loading")
	}
	tt.ClickAt(from.box.X+from.box.W/2, from.box.Y+from.box.H/2)
	if s.browseDetail != nil {
		t.Fatal("the previous quarter's painted poster accepted a click while loading")
	}
	s.Catalog, s.SourceLoading = []Anime{other, shared}, false
	tt.Frame()
	tt.Advance(68 * time.Millisecond)
	tt.Frame()
	shown, end := m.shown[shared.ID], m.current[shared.ID]
	if shown.opacity != 1 || shown.box.X <= from.box.X || shown.box.X >= end.box.X {
		t.Fatalf("shared poster did not travel as an opaque element: start=%+v shown=%+v end=%+v", from.box, shown.box, end.box)
	}
	s.changeSeason(-1)
	s.Catalog, s.SourceLoading = nil, true
	tt.Frame()
	if got := m.held[shared.ID].box; got != shown.box {
		t.Fatalf("switching seasons again held %+v instead of %+v", got, shown.box)
	}
	tt.SetSize(1200, 860)
	if len(m.held) != 0 || m.active != nil {
		t.Fatal("window resize retained the old poster coordinates")
	}
}

func TestUISlowSeasonLoadReleasesOutgoingGrid(t *testing.T) {
	s := uiFixture(t, "browse")
	s.ReduceEffects = false
	tt := newTestUI(t, s.view, 1320, 860)
	tt.Advance(350 * time.Millisecond)
	tt.Frame()
	m := &s.browseGridMotion
	outgoing := s.Catalog[0]
	s.changeSeason(-1)
	s.Catalog, s.SourceLoading = nil, true
	tt.Frame()
	if _, ok := m.held[outgoing.ID]; !ok {
		t.Fatal("the outgoing poster was not held during the initial transition")
	}

	// Delay the response beyond both the snapshot hold and grid exit animation.
	tt.Advance(2 * time.Second)
	tt.Frame()
	tt.Advance(500 * time.Millisecond)
	tt.Frame()
	if len(m.held) != 0 || m.active != nil || len(m.shown) != 0 {
		t.Fatal("the old grid is still painted during a slow catalog request")
	}
	status := requireLayoutBound(t, tt, "正在加载番剧目录…", 1320, 860)
	if status.Y < 300 {
		t.Fatalf("the waiting catalog did not reveal its loading view: %+v", status)
	}
	uiClick(t, tt, "周三")
	if s.Day != 3 {
		t.Fatal("weekday selection did not respond during loading")
	}
	before := s.Year + s.Season
	uiClick(t, tt, "上一季")
	if s.Year+s.Season == before {
		t.Fatal("season navigation did not respond during loading")
	}
	uiClick(t, tt, "设置")
	if s.Page != "settings" {
		t.Fatal("sidebar navigation did not respond during loading")
	}
}

func TestUISlowSeasonLoadDoesNotHoldExitingGridAgain(t *testing.T) {
	s := uiFixture(t, "browse")
	s.ReduceEffects = false
	tt := newTestUI(t, s.view, 1320, 860)
	tt.Advance(350 * time.Millisecond)
	tt.Frame()
	s.changeSeason(-1)
	s.Catalog, s.SourceLoading = nil, true
	tt.Frame()
	tt.Advance(gridSeasonHoldLimit + time.Millisecond)
	tt.Frame()
	m := &s.browseGridMotion
	if m.active == nil || len(m.held) != 0 {
		t.Fatal("the outgoing grid did not begin exiting")
	}
	s.changeSeason(-1)
	tt.Frame()
	if len(m.held) != 0 {
		t.Fatal("another season change brought the outgoing grid back")
	}
}

func TestUIHistoryRemovalPanelUsesTheMenuItemAndReturnsFocus(t *testing.T) {
	s := uiFixture(t, "downloads")
	s.ReduceEffects = false
	s.Downloads = s.Downloads[2:3]
	s.Downloads[0].Stopped = true
	tt := newTestUI(t, s.view, 1320, 860)
	uiClick(t, tt, "下载记录 1")
	trigger := "下载记录操作 " + s.Downloads[0].ID
	openPanel := func() {
		t.Helper()
		uiClick(t, tt, trigger)
		item := requireLayoutBound(t, tt, "删除或重新下载", 1320, 860)
		if err := tt.Click("删除或重新下载"); err != nil {
			t.Fatal(err)
		}
		tt.Advance(64 * time.Millisecond)
		tt.Frame()
		m := &s.removePanelMotion
		source := m.from.box
		if !source.Contains(item.X+item.W/2, item.Y+item.H/2) ||
			m.shown.box.W <= source.W || !tt.Focused("取消") {
			t.Fatalf("confirmation did not grow from the menu item or focus the safe action: item=%+v source=%+v shown=%+v", item, source, m.shown.box)
		}
	}
	openPanel()
	tt.Key(0, ui.KeyEscape)
	if !tt.Focused(trigger) {
		t.Fatal("confirmation did not return focus to its surviving management trigger")
	}
	tt.Advance(350 * time.Millisecond)
	openPanel()
	m := &s.removePanelMotion
	opening := m.shown.box
	s.Downloads = nil
	tt.Frame()
	tt.Advance(64 * time.Millisecond)
	tt.Frame()
	if m.duration != gridReducedDuration || m.shown.box != opening || !tt.Focused("返回当前下载") {
		t.Fatalf("when the row vanished, the panel did not fade from its visible bounds and focus history back: duration=%v want=%+v shown=%+v",
			m.duration, opening, m.shown.box)
	}
}
