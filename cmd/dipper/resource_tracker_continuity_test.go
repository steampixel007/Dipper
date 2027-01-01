package main

import (
	"fmt"
	"image"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestUIResourceAndTrackerContinuity(t *testing.T) {
	const width, height = 1240, 860
	click := func(t *testing.T, tt *ui.Tester, label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatalf("click %q: %v", label, err)
		}
		tt.Frame()
	}
	t.Run("resource_filter", func(t *testing.T) {
		s := resourceTitleScrollFixture(t, "星海旅记剧集资料")
		tt := ui.NewTester(s.view, width, height)
		tt.UseScreenReader()
		tt.Advance(350 * time.Millisecond)
		label := "按此资源筛选 scroll-title-10"
		uiScrollTo(t, tt, label)
		click(t, tt, label)
		if !s.Suggestions || s.SuggestedResource.ID != "scroll-title-10" || s.ResourceScroll.Y != 0 {
			t.Fatalf("filter did not open at the top for the selected resource: %q, y=%v", s.SuggestedResource.ID, s.ResourceScroll.Y)
		}
		if tt.Focused(label) {
			t.Fatal("filter did not transfer focus from the resource button into the panel")
		}
		titleBox := requireLayoutBound(t, tt, "按此资源筛选", width, height)
		start := cloneImage(tt.Image())
		tt.Advance(180 * time.Millisecond)
		if diff := countDiffPixels(start, tt.Image(), titleBox, 12); diff < 10 {
			t.Fatalf("filter label did not travel into its panel heading: %d pixels changed", diff)
		}
		tt.Key(0, ui.KeyEscape)
		tt.Frame()
		if s.Suggestions || !tt.Focused("▸ 临时筛选条件") {
			t.Fatal("closing the filter did not return focus to the visible filter toggle")
		}
		tt.Advance(300 * time.Millisecond)
		if tt.HasText("完成筛选") {
			t.Fatal("filter panel remained after closing")
		}
	})
	t.Run("reselect_group", func(t *testing.T) {
		s := resourceTitleScrollFixture(t, "星海旅记剧集资料")
		tt := newTestUI(t, s.view, width, height)
		tt.Advance(350 * time.Millisecond)
		click(t, tt, "重新选字幕组")
		if !s.ChoosingGroup || s.ViewResources || !tt.Focused("搜索字幕组") {
			t.Fatal("reselecting did not enter the version setup and focus group search")
		}
		search := requireLayoutBound(t, tt, "搜索字幕组", width, height)
		start := cloneImage(tt.Image())
		tt.Advance(175 * time.Millisecond)
		if diff := countDiffPixels(start, tt.Image(), search, 10); diff < 15 {
			t.Fatalf("group search did not reveal after the shared header started traveling: %d pixels changed", diff)
		}
		if err := tt.Click("返回我的追番"); err != nil {
			t.Fatalf("click back during reselect motion: %v", err)
		}
		tt.Advance(350 * time.Millisecond)
		if s.Page == "detail" {
			t.Fatal("back input was not handled during reselect motion")
		}
	})
	t.Run("version_heading", func(t *testing.T) {
		s := resourceTitleScrollFixture(t, "星海旅记很长很长的剧集资料和番剧续作的原文标题")
		s.ViewResources, s.Backfill, s.VersionSetup, s.ChoosingGroup = false, false, true, true
		s.Groups, s.GroupIDs = nil, nil
		for i := range 18 {
			s.Groups = append(s.Groups, fmt.Sprintf("字幕组 %d", i))
			s.GroupIDs = append(s.GroupIDs, fmt.Sprint(i))
		}
		var sharedTitle bool
		tt := ui.NewTesterWith(func(c *ui.Context) {
			s.view(c)
			sharedTitle = s.resourceTitle.body.Valid() && s.resourceTitle.bar.Valid()
		}, 1040, 720, ui.TesterOptions{Dark: true, Preferences: ui.Preferences{TextScale: 1.5}})
		tt.Advance(350 * time.Millisecond)
		s.ResourceScroll.Y = 64
		tt.Frame()
		if !sharedTitle || s.resourceTitle.progress <= 0 || s.resourceTitle.progress >= 1 {
			t.Fatalf("version setup title did not enter shared travel before the topbar handoff threshold: shared=%v progress=%v", sharedTitle, s.resourceTitle.progress)
		}
		tt.SetSize(1120, 760)
		if s.resourceTitle.progress > 0 && s.resourceTitle.progress < 1 {
			t.Fatal("resizing left the version title between its resting positions")
		}
		tt.SetPreferences(ui.Preferences{ReduceMotion: true, TextScale: 1.5})
		s.ResourceScroll.Y = 120
		tt.Frame()
		tt.Advance(110 * time.Millisecond)
		if s.resourceTitle.progress != 0 || s.resourceTitle.barOpacity <= 0 || s.resourceTitle.barOpacity >= 1 {
			t.Fatalf("reduced motion did not fade the version title in place: progress=%v opacity=%v scroll=%v", s.resourceTitle.progress, s.resourceTitle.barOpacity, s.ResourceScroll.Y)
		}
		tt.Advance(55 * time.Millisecond)
		tt.Frame()
		if s.resourceTitle.progress != 0 || s.resourceTitle.barOpacity != 1 {
			t.Fatalf("reduced motion did not settle the version title in the topbar: progress=%v opacity=%v scroll=%v", s.resourceTitle.progress, s.resourceTitle.barOpacity, s.ResourceScroll.Y)
		}
	})
	t.Run("tracker_search_across_pages", func(t *testing.T) {
		s := uiFixture(t, "settings")
		s.ReduceEffects = false
		for i := range 12 {
			s.trackerAutomatic.URLs = append(s.trackerAutomatic.URLs, fmt.Sprintf("https://address-%02d.example/announce", i))
		}
		s.openTrackerManager()
		s.trackerManager.selectList(automaticTrackerList)
		tt := newTestUI(t, s.view, width, height)
		tt.Advance(350 * time.Millisecond)
		uiScrollTo(t, tt, "地址下一页")
		click(t, tt, "地址下一页")
		tt.Advance(350 * time.Millisecond)
		uiScrollTo(t, tt, "搜索地址")
		click(t, tt, "搜索地址")
		retained := s.trackerAutomatic.URLs[11]
		beforeBox := requireLayoutBound(t, tt, retained, width, height)
		before := cloneImage(tt.Image())
		tt.Type("address-11")
		tt.Frame()
		afterBox := requireLayoutBound(t, tt, retained, width, height)
		if s.trackerManager.addressBrowser.page != 0 || beforeBox.Y <= afterBox.Y+10 {
			t.Fatalf("search did not return to page one with a shared address in a new position: %+v -> %+v", beforeBox, afterBox)
		}
		source := image.Rect(int(beforeBox.X), int(beforeBox.Y), int(beforeBox.X)+250, int(beforeBox.Y+beforeBox.H))
		inkMatch := func(frame *image.RGBA, shiftY int) float64 {
			total, matched := 0, 0
			for y := source.Min.Y; y < source.Max.Y; y++ {
				for x := source.Min.X; x < source.Max.X; x++ {
					if before.RGBAAt(x, y).R < 120 {
						total++
						if frame.RGBAAt(x, y+shiftY).R < 140 {
							matched++
						}
					}
				}
			}
			return float64(matched) / float64(max(1, total))
		}
		if score := inkMatch(tt.Image(), 0); score < .8 {
			t.Fatalf("shared address did not start at its source position: ink overlap %.2f", score)
		}
		if diff := countDiffPixels(before, tt.Image(), beforeBox, 12); diff > 15 {
			t.Fatalf("the source address changed its pixels at the beginning of the transition: %d pixels", diff)
		}
		tt.Advance(110 * time.Millisecond)
		mid := cloneImage(tt.Image())
		afterBox = requireLayoutBound(t, tt, retained, width, height)
		best := 0.0
		for shift := int(afterBox.Y-beforeBox.Y) + 12; shift <= -12; shift++ {
			best = max(best, inkMatch(mid, shift))
		}
		if best < .75 {
			t.Fatalf("shared address did not pass between the two page positions: ink overlap %.2f, line=%v -> %v", best, beforeBox, afterBox)
		}
		tt.Type("-no-match")
		tt.Frame()
		area := ui.Rect{X: afterBox.X, Y: afterBox.Y, W: beforeBox.W, H: beforeBox.Y + beforeBox.H - afterBox.Y}
		if diff := countDiffPixels(mid, tt.Image(), area, 24); diff > 100 {
			t.Fatalf("a second query snapped the address list: %d pixels changed", diff)
		}
		tt.Advance(245 * time.Millisecond)
		uiRequireText(t, tt, "没有找到匹配的地址。")
		if !tt.Focused("搜索地址") {
			t.Fatal("address search lost focus during the row transition")
		}
	})
}

func TestUIFullReducedTransitionOnClose(t *testing.T) {
	const width, height = 1240, 860
	assertFade := func(t *testing.T, tt *ui.Tester, label, trigger string) {
		t.Helper()
		tt.Advance(200 * time.Millisecond)
		box := requireLayoutBound(t, tt, label, width, height)
		settled := cloneImage(tt.Image())
		tt.Key(0, ui.KeyEscape)
		tt.Frame()
		if !tt.Focused(trigger) || tt.Focused(label) {
			t.Fatalf("closing %q did not return focus to %q", label, trigger)
		}
		first := cloneImage(tt.Image())
		tt.Advance(75 * time.Millisecond)
		mid := cloneImage(tt.Image())
		tt.Advance(100 * time.Millisecond)
		closed := cloneImage(tt.Image())
		for _, pair := range [][2]*image.RGBA{{first, mid}, {mid, closed}} {
			if diff := countDiffPixels(pair[0], pair[1], box, 12); diff < 10 {
				t.Fatalf("%q disappeared before the full panel could fade: %d pixels changed", label, diff)
			}
		}
		if diff := countDiffPixels(settled, first, box, 12); diff > 10 {
			t.Fatalf("%q changed at the start of its exit: %d pixels", label, diff)
		}
		if err := tt.Click(trigger); err != nil {
			t.Fatal(err)
		}
		tt.Advance(200 * time.Millisecond)
		tt.Key(0, ui.KeyEscape)
		tt.Advance(55 * time.Millisecond)
		beforeReopen := cloneImage(tt.Image())
		if err := tt.Click(trigger); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if diff := countDiffPixels(beforeReopen, tt.Image(), box, 12); diff > 12 {
			t.Fatalf("%q snapped during a rapid reopening: %d pixels", label, diff)
		}
	}
	t.Run("word_popover", func(t *testing.T) {
		s := uiFixture(t, "detail")
		s.VersionSetup, s.ViewResources, s.Backfill, s.ChoosingGroup = false, false, false, false
		tt := newTestUIWith(t, s.view, width, height, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
		uiClick(t, tt, "筛选 1080p")
		assertFade(t, tt, "只要包含", "筛选 1080p")
	})
	t.Run("software_update", func(t *testing.T) {
		s := uiFixture(t, "settings")
		s.SoftwareUpdate.Release = softwareTestRelease()
		tt := newTestUIWith(t, s.view, width, height, ui.TesterOptions{Dark: true, Preferences: ui.Preferences{ReduceMotion: true, TextScale: 1.25}})
		uiScrollTo(t, tt, softwareText.notes)
		uiClick(t, tt, softwareText.notes)
		assertFade(t, tt, softwareText.installLater, softwareText.notes)
	})
}
