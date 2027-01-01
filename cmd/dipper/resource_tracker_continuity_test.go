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
