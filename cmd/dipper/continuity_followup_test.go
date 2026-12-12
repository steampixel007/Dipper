package main

import (
	"image/color"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestUIQueueMembershipReflowsThroughTheLastTask(t *testing.T) {
	s := uiFixture(t, "downloads")
	s.ReduceEffects = false
	first, last := s.Downloads[0], s.Downloads[2]
	first.Progress = 1
	s.Downloads = []Download{first, last}
	tt := ui.NewTester(s.view, 1320, 950)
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
	tt := ui.NewTester(s.view, 1320, 940)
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
	tt := ui.NewTester(s.view, width, 920)
	tt.Advance(350 * time.Millisecond)
	uiClick(t, tt, "查看 "+s.Catalog[0].Title)
	tt.Frame()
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
	tt.Key(ui.Alt, ui.KeyLeft)
	tt.Frame()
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
	tt := ui.NewTester(s.view, 1320, 840)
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
	tt.Frame()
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
	tt := ui.NewTester(func(c *ui.Context) {
		s.view(c)
		if hide {
			s.resourceTitle.viewport = ui.Element{}
		}
	}, 1040, 540)
	tt.SetPreferences(ui.Preferences{TextScale: 2})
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
	tt := ui.NewTester(s.view, 1320, 860)
	tt.Advance(350 * time.Millisecond)
	button := requireLayoutBound(t, tt, "删除", 1320, 860)
	tt.Move(button.X+button.W/2, button.Y+button.H/2)
	if err := tt.Click("删除"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(62 * time.Millisecond)
	tt.Frame()
	panel := s.removeDialogNav.lastPanelRect
	m := &s.removePanelMotion
	shown := m.shown.box
	source := ui.Rect{
		X: button.X - compactPaddingX, Y: button.Y - compactPaddingY,
		W: button.W + 2*compactPaddingX, H: button.H + 2*compactPaddingY,
	}
	if m.from.box != source || shown.W <= source.W || shown.W >= panel.W || !tt.Focused("保留任务") {
		t.Fatalf("remove dialog did not grow from the task's own button: button=%+v start=%+v shown=%+v panel=%+v", button, m.from.box, shown, panel)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if m.from.box != shown || !tt.Focused("删除") {
		t.Fatalf("dismissing did not start at the painted frame or restore focus to the button: %+v", m.from.box)
	}
	tt.Advance(45 * time.Millisecond)
	tt.Frame()
	closing := m.shown.box
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if m.from.box != closing || !tt.Focused("保留任务") {
		t.Fatalf("reopening did not start at the closing frame: %+v want %+v", m.from.box, closing)
	}
}
