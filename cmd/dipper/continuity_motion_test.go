package main

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/steampixel007/Dipper/internal/core"
	"github.com/steampixel007/Dipper/internal/downloader"
	"github.com/steampixel007/Dipper/internal/source"
	"github.com/steampixel007/Dipper/internal/trackers"
)

func countColorNearPixels(img *image.RGBA, rect ui.Rect, target ui.Color, maxDelta int) int {
	bounds := image.Rect(int(rect.X), int(rect.Y), int(rect.X+rect.W), int(rect.Y+rect.H)).Intersect(img.Bounds())
	want := color.NRGBA{R: target.R, G: target.G, B: target.B, A: 255}
	matches := 0
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			got := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
			dr := int(got.R) - int(want.R)
			dg := int(got.G) - int(want.G)
			db := int(got.B) - int(want.B)
			if dr < 0 {
				dr = -dr
			}
			if dg < 0 {
				dg = -dg
			}
			if db < 0 {
				db = -db
			}
			if dr+dg+db <= maxDelta {
				matches++
			}
		}
	}
	return matches
}

func horizontalGapBetween(left, right ui.Rect) ui.Rect {
	x0 := float32(math.Ceil(float64(left.X + left.W)))
	x1 := float32(math.Floor(float64(right.X)))
	if x1 <= x0 {
		return ui.Rect{}
	}
	y0 := max(left.Y, right.Y) + 4
	y1 := min(left.Y+left.H, right.Y+right.H) - 4
	if y1 <= y0 {
		y0 = max(left.Y, right.Y)
		y1 = min(left.Y+left.H, right.Y+right.H)
	}
	return ui.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
}

func TestUIFollowingFilterGlidingCapsuleAndEdges(t *testing.T) {
	newFollowingState := func() *State {
		s := uiFixture(t, "following")
		s.ReduceEffects = false
		s.Subscriptions = []Subscription{
			{ID: "sub-unwatched", AnimeID: s.Catalog[0].ID, GroupID: "g1", GroupName: "测试组甲", Completed: 2, Unwatched: 1},
			{ID: "sub-caughtup", AnimeID: s.Catalog[1].ID, GroupID: "g2", GroupName: "测试组乙", Completed: 1, Unwatched: 0},
		}
		s.Downloads = []Download{
			{ID: "dl-1", AnimeID: s.Catalog[0].ID, Title: "ep1", Episode: "01", Progress: 1, Watched: false},
			{ID: "dl-2", AnimeID: s.Catalog[1].ID, Title: "ep1", Episode: "01", Progress: 1, Watched: true},
		}
		return s
	}

	t.Run("glides_across_gap_and_interrupts_cleanly", func(t *testing.T) {
		s := newFollowingState()
		tt := newTestUI(t, s.view, 1320, 860)
		tt.Advance(350 * time.Millisecond)

		allRect := requireLayoutBound(t, tt, watchText.filterAll, 1320, 860)
		unwatchedLabel := watchText.filterUnwatched + " 1"
		unwatchedRect := requireLayoutBound(t, tt, unwatchedLabel, 1320, 860)
		gap := horizontalGapBetween(allRect, unwatchedRect)
		if gap.W < 2 || gap.H < 4 {
			t.Fatalf("unexpected segment gap between %+v and %+v: %+v", allRect, unwatchedRect, gap)
		}

		// At rest, the gap between segments shows only the sunken track, not the gliding thumb.
		if restThumb := countColorNearPixels(tt.Image(), gap, lightPalette.segThumb, 24); restThumb != 0 {
			t.Fatalf("expected clean sunken gap at rest, got %d segThumb pixels in %+v", restThumb, gap)
		}

		// Click the second segment and sample mid-flight: the shared Match capsule crosses the gap.
		if err := tt.Click(unwatchedLabel); err != nil {
			t.Fatalf("click %q: %v", unwatchedLabel, err)
		}
		if !s.FollowOnlyUnwatched {
			t.Fatal("clicking 待看 did not activate unwatched filter")
		}
		tt.Advance(50 * time.Millisecond)
		if midThumb := countColorNearPixels(tt.Image(), gap, lightPalette.segThumb, 30); midThumb < 4 {
			t.Fatalf("expected gliding capsule to cross segment gap mid-flight, got only %d thumb pixels in %+v", midThumb, gap)
		}

		// Rapid interrupt mid-flight: clicking 全部 immediately retargets without locking input.
		if err := tt.Click(watchText.filterAll); err != nil {
			t.Fatalf("click %q: %v", watchText.filterAll, err)
		}
		if s.FollowOnlyUnwatched {
			t.Fatal("rapid click mid-flight was blocked or ignored")
		}
		tt.Advance(400 * time.Millisecond)
		if settledThumb := countColorNearPixels(tt.Image(), gap, lightPalette.segThumb, 24); settledThumb != 0 {
			t.Fatalf("gliding capsule left residual pixels in gap after settle: %d", settledThumb)
		}
		if !tt.HasText(s.Catalog[1].Title) {
			t.Fatal("caught-up anime missing after returning to 全部")
		}
	})

	t.Run("keyboard_arrow_navigation_and_screen_reader", func(t *testing.T) {
		s := newFollowingState()
		tt := ui.NewTester(s.view, 1320, 860)
		tt.UseScreenReader()
		tt.Advance(350 * time.Millisecond)

		focused := false
		for step := 0; step < 40; step++ {
			tt.Key(0, ui.KeyTab)
			if tt.Focused(watchText.filterAll) {
				focused = true
				break
			}
		}
		if !focused {
			t.Fatal("could not focus 全部 filter via Tab")
		}
		tt.Key(0, ui.KeyRight)
		if !s.FollowOnlyUnwatched {
			t.Fatal("Right Arrow did not switch follow filter to 待看")
		}
		tt.Advance(300 * time.Millisecond)
		if tt.HasText(s.Catalog[1].Title) {
			t.Fatal("caught-up anime still shown under keyboard-selected 待看 filter")
		}
		tt.Key(0, ui.KeyLeft)
		if s.FollowOnlyUnwatched {
			t.Fatal("Left Arrow did not switch follow filter back to 全部")
		}
	})

	t.Run("reduced_motion_dark_text200_and_empty_state", func(t *testing.T) {
		s := newFollowingState()
		s.Downloads[0].Watched = true
		s.Subscriptions[0].Unwatched = 0
		s.FollowScroll.Y = 120
		tt := newTestUIWith(t, s.view, 1320, 860, ui.TesterOptions{Dark: true, Preferences: ui.Preferences{TextScale: 2, ReduceMotion: true}})

		allRect := requireLayoutBound(t, tt, watchText.filterAll, 1320, 860)
		unwatchedRect := requireLayoutBound(t, tt, watchText.filterUnwatched, 1320, 860)
		gap := horizontalGapBetween(allRect, unwatchedRect)

		uiClick(t, tt, watchText.filterUnwatched)
		if !s.FollowOnlyUnwatched || s.FollowScroll.Y != 0 {
			t.Fatalf("expected empty unwatched filter with reset scroll, got only=%v scroll=%.1f", s.FollowOnlyUnwatched, s.FollowScroll.Y)
		}
		if !tt.HasText(watchText.unwatchedEmpty) {
			t.Fatalf("expected empty unwatched copy, texts=%q", tt.Texts())
		}
		if gap.W >= 2 {
			if midThumb := countColorNearPixels(tt.Image(), gap, darkPalette.segThumb, 24); midThumb != 0 {
				t.Fatalf("reduced motion should not glide capsule across gap, got %d pixels", midThumb)
			}
		}
		uiClick(t, tt, watchText.unwatchedEmptyClear)
		if s.FollowOnlyUnwatched {
			t.Fatal("empty-state clear action did not restore 全部")
		}
	})
}

func TestUIVersionEditSegmentsGlide(t *testing.T) {
	s := uiFixture(t, "detail")
	s.ReduceEffects = false
	s.Editing = true
	s.VersionSetup = true
	s.TitleSetup = false
	s.Backfill = false
	s.ViewResources = false
	s.setupVersions()

	tt := newTestUI(t, s.view, 1320, 860)
	tt.Advance(350 * time.Millisecond)

	anyRect := requireLayoutBound(t, tt, "不限", 1320, 860)
	simpRect := requireLayoutBound(t, tt, "简体", 1320, 860)
	gap := horizontalGapBetween(anyRect, simpRect)
	if gap.W < 2 || gap.H < 4 {
		t.Fatalf("unexpected gap between version language segments: any=%+v simp=%+v", anyRect, simpRect)
	}
	if restThumb := countColorNearPixels(tt.Image(), gap, lightPalette.segThumb, 24); restThumb != 0 {
		t.Fatalf("expected clean gap at rest, got %d thumb pixels", restThumb)
	}

	if err := tt.Click("简体"); err != nil {
		t.Fatalf("click 简体: %v", err)
	}
	tt.Advance(50 * time.Millisecond)
	if midThumb := countColorNearPixels(tt.Image(), gap, lightPalette.segThumb, 30); midThumb < 4 {
		t.Fatalf("expected edit-mode version language thumb to glide across gap, got %d pixels in %+v", midThumb, gap)
	}
	tt.Advance(350 * time.Millisecond)
	if settledThumb := countColorNearPixels(tt.Image(), gap, lightPalette.segThumb, 24); settledThumb != 0 {
		t.Fatalf("residual thumb pixels in gap after settle: %d", settledThumb)
	}
}

func TestUISuggestedWordSegmentsGlide(t *testing.T) {
	s := uiFixture(t, "detail")
	s.ReduceEffects = false
	s.VersionSetup = false
	s.Backfill = false
	s.ViewResources = false
	s.Suggestions = true
	s.SuggestedResource = s.ResourceList[0]

	tt := newTestUI(t, s.view, 1320, 860)
	tt.Advance(350 * time.Millisecond)

	word := s.SuggestedResource.Tokens[0]
	unrestrictedRect := requireLayoutBound(t, tt, "不限 "+word, 1320, 860)
	wantRect := requireLayoutBound(t, tt, "＋ 只要 "+word, 1320, 860)
	gap := horizontalGapBetween(unrestrictedRect, wantRect)
	if gap.W < 2 || gap.H < 4 {
		t.Fatalf("unexpected gap between suggested word segments: left=%+v right=%+v", unrestrictedRect, wantRect)
	}
	if restThumb := countColorNearPixels(tt.Image(), gap, lightPalette.segThumb, 24); restThumb != 0 {
		t.Fatalf("expected clean gap at rest, got %d segThumb pixels", restThumb)
	}

	if err := tt.Click("＋ 只要 " + word); err != nil {
		t.Fatalf("click want segment: %v", err)
	}
	tt.Advance(50 * time.Millisecond)
	if midThumb := countColorNearPixels(tt.Image(), gap, lightPalette.segThumb, 30); midThumb < 4 {
		t.Fatalf("expected suggested-word capsule to cross gap mid-flight, got only %d thumb pixels in %+v", midThumb, gap)
	}
	tt.Advance(350 * time.Millisecond)
	if settledThumb := countColorNearPixels(tt.Image(), gap, lightPalette.segThumb, 24); settledThumb != 0 {
		t.Fatalf("residual thumb pixels in gap after settle: %d", settledThumb)
	}
	if s.wordChoice(word) != wordWant {
		t.Fatalf("expected word %q to be wordWant after clicking segment", word)
	}
}

func TestUIBrowseDetailDrawerExitAndSwap(t *testing.T) {
	t.Run("drawer_returns_to_the_poster_and_can_reverse_in_flight", func(t *testing.T) {
		s := uiFixture(t, "browse")
		s.ReduceEffects = false
		s.Catalog = s.Catalog[:1]
		tt := newTestUI(t, s.view, 1320, 900)
		tt.Advance(350 * time.Millisecond)

		drawerArea := ui.Rect{X: 950, Y: 280, W: 350, H: 360}
		if rest := countNonBackgroundPixels(tt.Image(), drawerArea, lightPalette.canvas); rest != 0 {
			t.Fatalf("expected empty right side before opening drawer, got %d pixels", rest)
		}

		if err := tt.Click("查看 " + s.Catalog[0].Title); err != nil {
			t.Fatal(err)
		}
		tt.Advance(100 * time.Millisecond)
		if openPixels := countNonBackgroundPixels(tt.Image(), drawerArea, lightPalette.canvas); openPixels < 500 {
			t.Fatalf("expected visible drawer content when open, got %d pixels", openPixels)
		}

		if err := tt.Click("关闭番剧详情"); err != nil {
			t.Fatalf("click close drawer: %v", err)
		}
		if s.browseDetail != nil {
			t.Fatal("closing drawer did not clear browseDetail")
		}
		tt.Advance(40 * time.Millisecond)
		returnArea := ui.Rect{X: 535, Y: 210, W: 340, H: 400}
		if midExit := countNonBackgroundPixels(tt.Image(), returnArea, lightPalette.canvas); midExit < 200 {
			t.Fatalf("expected wide browse detail drawer to animate exit mid-flight, got only %d pixels", midExit)
		}

		// Reopen immediately mid-exit: must never lock input.
		if err := tt.Click("查看 " + s.Catalog[0].Title); err != nil {
			t.Fatalf("reopen drawer mid-exit: %v", err)
		}
		if s.browseDetail == nil || s.browseDetail.anime.ID != s.Catalog[0].ID {
			t.Fatal("reopening drawer mid-exit failed")
		}
		tt.Advance(350 * time.Millisecond)

		// Close again and verify clean settle back to pure canvas.
		if err := tt.Click("关闭番剧详情"); err != nil {
			t.Fatalf("close drawer second time: %v", err)
		}
		tt.Advance(250 * time.Millisecond)
		if settled := countNonBackgroundPixels(tt.Image(), drawerArea, lightPalette.canvas); settled != 0 {
			t.Fatalf("drawer left %d residual pixels after exit settled", settled)
		}
	})

	t.Run("drawer_swap_missing_cover_long_title_and_reduced_motion", func(t *testing.T) {
		s := uiFixture(t, "browse")
		s.ReduceEffects = false
		s.Catalog = []Anime{
			s.Catalog[0],
			{ID: "long-nocover", Title: "这是一个非常非常长的测试番剧标题用于验证换行与无封面占位过渡", Day: 2, Cover: "", Summary: "无封面长标题测试简介。"},
		}
		s.KnownAnime[s.Catalog[1].ID] = s.Catalog[1]
		tt := ui.NewTester(s.view, 1320, 900)
		tt.Advance(350 * time.Millisecond)

		if err := tt.Click("查看 " + s.Catalog[0].Title); err != nil {
			t.Fatal(err)
		}
		if err := tt.Click("查看 " + s.Catalog[1].Title); err != nil {
			t.Fatalf("switch anime in open drawer: %v", err)
		}
		tt.Advance(40 * time.Millisecond)
		if !tt.FramePending() {
			t.Fatal("switching anime inside open drawer did not animate body transition")
		}
		tt.Advance(250 * time.Millisecond)
		uiRequireText(t, tt, s.Catalog[1].Title, "无封面长标题测试简介。")

		s.Appearance = appearanceDark
		tt.SetDark(true)
		tt.SetPreferences(ui.Preferences{ReduceMotion: true})
		drawerArea := ui.Rect{X: 950, Y: 280, W: 350, H: 360}
		if err := tt.Click("关闭番剧详情"); err != nil {
			t.Fatalf("close drawer under reduced motion: %v", err)
		}
		tt.Advance(70 * time.Millisecond)
		if remaining := countNonBackgroundPixels(tt.Image(), drawerArea, darkPalette.canvas); remaining == 0 {
			t.Fatal("reduced motion removed the drawer without fading it")
		}
		tt.Advance(100 * time.Millisecond)
		if remaining := countNonBackgroundPixels(tt.Image(), drawerArea, darkPalette.canvas); remaining != 0 {
			t.Fatalf("reduced motion left %d drawer pixels after the fade", remaining)
		}
	})
}

func registerSolidTestCover(t *testing.T, name string, col color.NRGBA) {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 80, 112))
	for y := 0; y < 112; y++ {
		for x := 0; x < 80; x++ {
			img.SetNRGBA(x, y, col)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode test cover: %v", err)
	}
	bm, err := ui.DecodeBitmap(buf.Bytes())
	if err != nil {
		t.Fatalf("decode test cover: %v", err)
	}
	coversMu.Lock()
	prev, hadPrev := covers[name]
	covers[name] = bm
	coversMu.Unlock()
	t.Cleanup(func() {
		coversMu.Lock()
		if hadPrev {
			covers[name] = prev
		} else {
			delete(covers, name)
		}
		coversMu.Unlock()
	})
}

func countSolidGreenPixels(img *image.RGBA, rect ui.Rect) int {
	bounds := image.Rect(int(rect.X), int(rect.Y), int(rect.X+rect.W), int(rect.Y+rect.H)).Intersect(img.Bounds())
	matches := 0
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			got := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
			if got.G >= 160 && int(got.G)-int(max(got.R, got.B)) >= 80 {
				matches++
			}
		}
	}
	return matches
}

func TestUIBrowsePosterContinuity(t *testing.T) {
	const coverName = "browse-poster-flight-test.jpg"
	const closeLabel = "关闭番剧详情"
	registerSolidTestCover(t, coverName, color.NRGBA{R: 24, G: 220, B: 48, A: 255})
	fixture := func(t *testing.T) (*State, string) {
		t.Helper()
		state := uiFixture(t, "browse")
		state.ReduceEffects = false
		state.Catalog = state.Catalog[:1]
		state.Catalog[0].Cover = coverName
		state.KnownAnime[state.Catalog[0].ID] = state.Catalog[0]
		return state, "查看 " + state.Catalog[0].Title
	}

	t.Run("cover_crosses_the_gap_and_returns_to_its_first_position", func(t *testing.T) {
		state, label := fixture(t)
		tester := newTestUI(t, state.view, 1320, 900)
		tester.Advance(350 * time.Millisecond)
		poster := requireLayoutBound(t, tester, label, 1320, 900)
		gap := ui.Rect{X: poster.X + poster.W + 36, Y: 150, W: 300, H: 460}
		if pixels := countSolidGreenPixels(tester.Image(), gap); pixels != 0 {
			t.Fatalf("cover started inside the flight path: %d pixels", pixels)
		}
		if err := tester.Click(label); err != nil {
			t.Fatal(err)
		}
		tester.Advance(70 * time.Millisecond)
		if pixels := countSolidGreenPixels(tester.Image(), gap); pixels < 500 {
			t.Fatalf("cover did not fly from the poster to the drawer: %d pixels in %+v", pixels, gap)
		}
		tester.Advance(250 * time.Millisecond)
		if !tester.Focused(closeLabel) {
			t.Fatal("opening the drawer did not focus its close button")
		}
		tester.Key(0, ui.KeyEscape)
		tester.Advance(70 * time.Millisecond)
		if pixels := countSolidGreenPixels(tester.Image(), gap); pixels < 500 {
			t.Fatalf("cover did not fly back to the poster: %d pixels in the gap", pixels)
		}
		tester.Advance(250 * time.Millisecond)
		if landed := requireLayoutBound(t, tester, label, 1320, 900); !tester.Focused(label) ||
			landed.X != poster.X || landed.Y != poster.Y || landed.W != poster.W {
			t.Fatalf("closing did not restore the poster: focused=%v searchFocused=%v original=%+v landed=%+v",
				tester.Focused(label), tester.Focused("搜索番剧"), poster, landed)
		}
		if pixels := countSolidGreenPixels(tester.Image(), gap); pixels != 0 {
			t.Fatalf("return left %d pixels of the cover in the flight path", pixels)
		}
	})

	t.Run("modal_accepts_keyboard_and_resize_lands_immediately", func(t *testing.T) {
		state, label := fixture(t)
		tester := ui.NewTester(state.view, 1040, 720)
		tester.UseScreenReader()
		tester.Advance(350 * time.Millisecond)
		if err := tester.Click(label); err != nil {
			t.Fatal(err)
		}
		if !tester.Focused(closeLabel) {
			t.Fatal("modal did not focus its close button")
		}
		tester.Key(0, ui.KeyEscape)
		if state.browseDetail != nil || !tester.Focused(label) {
			t.Fatal("Escape during modal opening did not return focus to the poster")
		}
		tester.Key(0, ui.KeyEnter)
		if state.browseDetail == nil || !tester.Focused(closeLabel) {
			t.Fatal("Enter during the return did not reopen the modal")
		}
		tester.SetSize(1320, 900)
		drawerCover := ui.Rect{X: 936, Y: 110, W: 384, H: 200}
		if pixels := countSolidGreenPixels(tester.Image(), drawerCover); pixels < 500 {
			t.Fatalf("resizing across the breakpoint did not land the cover in the drawer: %d pixels", pixels)
		}
		tester.Key(0, ui.KeyEscape)
		if state.browseDetail != nil {
			t.Fatal("Escape did not dismiss the drawer after the breakpoint changed")
		}
	})

	t.Run("filtered_out_poster_restores_search_focus", func(t *testing.T) {
		state, label := fixture(t)
		tester := newTestUI(t, state.view, 1320, 900)
		tester.Advance(350 * time.Millisecond)
		uiClick(t, tester, label)
		tester.Advance(350 * time.Millisecond)
		state.Search = "no anime matches this title"
		tester.Frame()
		tester.Key(0, ui.KeyEscape)
		if state.browseDetail != nil || !tester.Focused("搜索番剧") {
			t.Fatal("closing without a visible poster did not return focus to search")
		}
	})

	t.Run("reduced_motion_fades_in_place", func(t *testing.T) {
		state, label := fixture(t)
		tester := newTestUIWith(t, state.view, 1320, 900, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
		if err := tester.Click(label); err != nil {
			t.Fatal(err)
		}
		tester.Advance(70 * time.Millisecond)
		gap := ui.Rect{X: 536, Y: 150, W: 300, H: 460}
		if pixels := countSolidGreenPixels(tester.Image(), gap); pixels != 0 {
			t.Fatalf("reduced motion moved the cover through the gap: %d pixels", pixels)
		}
		if !tester.Focused(closeLabel) {
			t.Fatal("reduced motion did not move focus to the detail")
		}
		tester.Key(0, ui.KeyEscape)
		if !tester.Focused(label) {
			t.Fatal("interrupting the fade did not return focus to the poster")
		}
		tester.Advance(170 * time.Millisecond)
		if pixels := countNonBackgroundPixels(tester.Image(), ui.Rect{X: 950, Y: 280, W: 350, H: 360}, lightPalette.canvas); pixels != 0 {
			t.Fatalf("interrupted fade left %d pixels of the drawer", pixels)
		}
	})

	t.Run("last_poster_restores_scroll_and_focus", func(t *testing.T) {
		state, _ := fixture(t)
		for index := 1; index < 18; index++ {
			anime := state.Catalog[0]
			anime.ID, anime.Title = fmt.Sprintf("motion-%d", index), fmt.Sprintf("番剧 %02d", index)
			state.Catalog = append(state.Catalog, anime)
		}
		tester := newTestUI(t, state.view, 1320, 900)
		tester.Advance(350 * time.Millisecond)
		tester.Scroll(430, 510, 0, 4000)
		offset := state.CatalogScroll.Y
		if offset <= 0 {
			t.Fatal("catalog did not scroll to the last row")
		}
		label := "查看 " + state.Catalog[len(state.Catalog)-1].Title
		uiClick(t, tester, label)
		tester.Key(0, ui.KeyEscape)
		tester.Advance(250 * time.Millisecond)
		if !tester.Focused(label) || state.CatalogScroll.Y != offset {
			t.Fatalf("closing did not restore focus and scroll: focused=%v offset=%v want=%v",
				tester.Focused(label), state.CatalogScroll.Y, offset)
		}
	})
}

func TestUIBrowseDetailToDetailAndLibraryHeroFlight(t *testing.T) {
	const testCoverName = "hero-flight-test.jpg"
	registerSolidTestCover(t, testCoverName, color.NRGBA{R: 24, G: 220, B: 48, A: 255})

	t.Run("browse_detail_to_episodes_and_back_flies_cover_and_title", func(t *testing.T) {
		s := uiFixture(t, "browse")
		s.ReduceEffects = false
		s.Catalog = s.Catalog[:1]
		s.Catalog[0].Cover = testCoverName
		s.KnownAnime[s.Catalog[0].ID] = s.Catalog[0]
		s.Downloads = nil
		tt := newTestUI(t, s.view, 1320, 900)
		tt.Advance(350 * time.Millisecond)

		uiClick(t, tt, "查看 "+s.Catalog[0].Title)
		tt.Advance(350 * time.Millisecond)

		// Corridor sits strictly between column-1 poster (~480) and right drawer cover (~960).
		flightBand := ui.Rect{X: 520, Y: 100, W: 400, H: 180}
		if before := countSolidGreenPixels(tt.Image(), flightBand); before != 0 {
			t.Fatalf("expected zero cover pixels in corridor before flight, got %d", before)
		}

		if err := tt.Click("进入剧集库"); err != nil {
			t.Fatalf("click 进入剧集库: %v", err)
		}
		if s.Page != "episodes" {
			t.Fatalf("expected episodes page, got %q", s.Page)
		}
		tt.Advance(70 * time.Millisecond)
		if midFlight := countSolidGreenPixels(tt.Image(), flightBand); midFlight < 500 {
			t.Fatalf("expected hero cover artwork to fly across corridor from browse detail to library, got only %d pixels", midFlight)
		}

		tt.Advance(400 * time.Millisecond)
		if settled := countSolidGreenPixels(tt.Image(), flightBand); settled != 0 {
			t.Fatalf("expected corridor clear after library settle, got %d pixels", settled)
		}

		// Returning to browse detail flies the cover back across the same corridor.
		if err := tt.Click("返回番剧详情"); err != nil {
			t.Fatalf("click 返回番剧详情: %v", err)
		}
		tt.Advance(70 * time.Millisecond)
		if returnMid := countSolidGreenPixels(tt.Image(), flightBand); returnMid < 500 {
			t.Fatalf("expected hero cover artwork to fly back to browse detail, got only %d pixels", returnMid)
		}
		tt.Advance(400 * time.Millisecond)
		if s.Page != "browse" || s.browseDetail == nil {
			t.Fatal("returning from episodes did not restore browse detail")
		}
	})

	t.Run("browse_detail_to_version_setup_flies_cover_and_title", func(t *testing.T) {
		s := uiFixture(t, "browse")
		s.ReduceEffects = false
		s.Catalog = s.Catalog[:1]
		s.Catalog[0].Cover = testCoverName
		s.KnownAnime[s.Catalog[0].ID] = s.Catalog[0]
		s.Subscriptions = nil
		tt := newTestUI(t, s.view, 1320, 900)
		tt.Advance(350 * time.Millisecond)

		uiClick(t, tt, "查看 "+s.Catalog[0].Title)
		tt.Advance(350 * time.Millisecond)

		// Corridor between centered version-setup cover (~400) and right drawer cover (~960).
		flightBand := ui.Rect{X: 520, Y: 100, W: 400, H: 180}
		if before := countSolidGreenPixels(tt.Image(), flightBand); before != 0 {
			t.Fatalf("expected zero cover pixels in corridor before flight, got %d", before)
		}

		if err := tt.Click("选择观看版本"); err != nil {
			t.Fatalf("click 选择观看版本: %v", err)
		}
		if s.Page != "detail" {
			t.Fatalf("expected detail page, got %q", s.Page)
		}
		tt.Advance(70 * time.Millisecond)
		if midFlight := countSolidGreenPixels(tt.Image(), flightBand); midFlight < 500 {
			t.Fatalf("expected hero cover artwork to fly from browse detail to version setup, got only %d pixels", midFlight)
		}
		tt.Advance(400 * time.Millisecond)
		if settled := countSolidGreenPixels(tt.Image(), flightBand); settled != 0 {
			t.Fatalf("expected corridor clear after version setup settle, got %d pixels", settled)
		}
	})

	t.Run("browse_detail_title_flies_without_cover", func(t *testing.T) {
		s := uiFixture(t, "browse")
		s.ReduceEffects = false
		noCover := Anime{ID: "no-cover-hero", Title: "无图标题飞越测试", Day: 1, Cover: "", Summary: "测试"}
		s.Catalog = []Anime{noCover}
		s.KnownAnime[noCover.ID] = noCover
		s.Subscriptions = []Subscription{
			{ID: "sub-nocover", AnimeID: noCover.ID, GroupID: "g1", GroupName: "测试组"},
		}
		s.Downloads = nil
		tt := newTestUI(t, s.view, 1320, 900)
		tt.Advance(350 * time.Millisecond)

		uiClick(t, tt, "查看 "+noCover.Title)
		tt.Advance(100 * time.Millisecond)

		if err := tt.Click("进入剧集库"); err != nil {
			t.Fatalf("click 进入剧集库: %v", err)
		}
		// Advance past pageTransition.ExitDuration (130ms) while panelMotion (280ms) is still mid-flight.
		tt.Advance(145 * time.Millisecond)
		titleBand := ui.Rect{X: 540, Y: 100, W: 280, H: 110}
		midInk := countColorNearPixels(tt.Image(), titleBand, lightPalette.ink, 140)
		tt.Advance(400 * time.Millisecond)
		settledInk := countColorNearPixels(tt.Image(), titleBand, lightPalette.ink, 140)
		if midInk <= settledInk+8 {
			t.Fatalf("expected title text to still be flying into library hero at 145ms: midInk=%d settledInk=%d", midInk, settledInk)
		}
	})

	t.Run("narrow_dialog_and_text200_reduced_motion", func(t *testing.T) {
		s := uiFixture(t, "browse")
		tt := ui.NewTester(s.view, 1040, 720)
		s.Appearance = appearanceDark
		tt.SetDark(true)
		tt.SetPreferences(ui.Preferences{TextScale: 2, ReduceMotion: true})
		uiClick(t, tt, "查看 "+s.Catalog[0].Title)
		uiClick(t, tt, "进入剧集库")
		if s.Page != "episodes" {
			t.Fatalf("expected episodes from narrow dialog, got %q", s.Page)
		}
		uiClick(t, tt, "返回番剧详情")
		if s.Page != "browse" || s.browseDetail == nil {
			t.Fatal("failed to return to narrow browse detail dialog")
		}
	})
}

func verticalGapBetween(top, bottom ui.Rect) ui.Rect {
	y0 := float32(math.Ceil(float64(top.Y + top.H)))
	y1 := float32(math.Floor(float64(bottom.Y)))
	if y1 <= y0 {
		return ui.Rect{}
	}
	x0 := max(top.X, bottom.X) + 8
	x1 := min(top.X+top.W, bottom.X+bottom.W) - 8
	if x1 <= x0 {
		x0 = max(top.X, bottom.X)
		x1 = min(top.X+top.W, bottom.X+bottom.W)
	}
	return ui.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
}

func cloneImage(src *image.RGBA) *image.RGBA {
	dst := image.NewRGBA(src.Bounds())
	copy(dst.Pix, src.Pix)
	return dst
}

func countDiffPixels(a, b *image.RGBA, rect ui.Rect, minDelta int) int {
	bounds := image.Rect(int(rect.X), int(rect.Y), int(rect.X+rect.W), int(rect.Y+rect.H)).Intersect(a.Bounds()).Intersect(b.Bounds())
	diff := 0
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			ca := color.NRGBAModel.Convert(a.At(x, y)).(color.NRGBA)
			cb := color.NRGBAModel.Convert(b.At(x, y)).(color.NRGBA)
			dr := int(ca.R) - int(cb.R)
			dg := int(ca.G) - int(cb.G)
			db := int(ca.B) - int(cb.B)
			if dr < 0 {
				dr = -dr
			}
			if dg < 0 {
				dg = -dg
			}
			if db < 0 {
				db = -db
			}
			if dr+dg+db > minDelta {
				diff++
			}
		}
	}
	return diff
}

func TestUICascadingMenuExitStaggerAndSlidingHighlight(t *testing.T) {
	newLibraryState := func() *State {
		s := uiFixture(t, "episodes")
		s.LibraryID = s.Subscriptions[0].ID
		s.ReduceEffects = false
		s.Downloads = nil
		return s
	}

	t.Run("stagger_fade_sliding_highlight_and_nonblocking_exit", func(t *testing.T) {
		s := newLibraryState()
		tt := newTestUI(t, s.view, 1320, 860)
		tt.Advance(350 * time.Millisecond)
		beforeOpen := cloneImage(tt.Image())

		// Open cascading menu without waiting for full settle to inspect staggered reveal.
		if err := tt.Click("更多操作"); err != nil {
			t.Fatalf("click 更多操作: %v", err)
		}
		if !s.LibraryMenuOpen {
			t.Fatal("menu did not open")
		}
		item1 := requireLayoutBound(t, tt, "修改条件", 1320, 860)
		item2 := requireLayoutBound(t, tt, "暂停追番", 1320, 860)
		lastItem := requireLayoutBound(t, tt, "取消追番", 1320, 860)
		menuArea := ui.Rect{X: item1.X, Y: item1.Y, W: item1.W, H: (lastItem.Y + lastItem.H) - item1.Y}

		// At 120ms, item 1 (delay 75ms) is visibly fading in while item 5 (delay 175ms) has not appeared yet.
		tt.Advance(120 * time.Millisecond)
		earlyItem1 := countNonBackgroundPixels(tt.Image(), item1, lightPalette.surface)
		earlyLast := countNonBackgroundPixels(tt.Image(), lastItem, lightPalette.surface)
		if earlyItem1 < 20 {
			t.Fatalf("expected early menu item to be visible at 120ms, got %d non-surface pixels", earlyItem1)
		}
		if earlyLast != 0 {
			t.Fatalf("expected staggered last menu item to still be delayed at 120ms, got %d non-surface pixels", earlyLast)
		}

		// After stagger completes, last item is fully visible.
		tt.Advance(280 * time.Millisecond)
		settledLast := countNonBackgroundPixels(tt.Image(), lastItem, lightPalette.surface)
		if settledLast < 40 {
			t.Fatalf("expected last menu item fully visible after stagger, got %d non-surface pixels", settledLast)
		}

		// Highlight item 1 via keyboard (2x KeyDown), verify clean gap, then step down to item 2:
		// the shared highlight pill glides across the 4 DIP vertical gap.
		tt.Key(0, ui.KeyDown)
		tt.Key(0, ui.KeyDown)
		tt.Advance(250 * time.Millisecond)
		gap := verticalGapBetween(item1, item2)
		if gap.H < 2 || gap.W < 20 {
			t.Fatalf("unexpected vertical gap between menu items: item1=%+v item2=%+v gap=%+v", item1, item2, gap)
		}
		if restHl := countColorNearPixels(tt.Image(), gap, lightPalette.chrome, 12); restHl != 0 {
			t.Fatalf("expected pure surface in menu item gap at rest, got %d chrome pixels", restHl)
		}

		tt.Key(0, ui.KeyDown)
		tt.Advance(40 * time.Millisecond)
		if midHl := countColorNearPixels(tt.Image(), gap, lightPalette.chrome, 14); midHl < 20 {
			t.Fatalf("expected sliding menu highlight pill to cross vertical gap mid-flight, got %d chrome pixels in %+v", midHl, gap)
		}
		tt.Advance(250 * time.Millisecond)
		if settledHl := countColorNearPixels(tt.Image(), gap, lightPalette.chrome, 12); settledHl != 0 {
			t.Fatalf("residual highlight pixels in menu item gap after settle: %d", settledHl)
		}

		// Closing via Escape plays smooth panel exit without blocking outside clicks.
		tt.Key(0, ui.KeyEscape)
		if s.LibraryMenuOpen {
			t.Fatal("Escape did not close cascading menu")
		}
		if err := tt.Click("修改条件"); err == nil {
			t.Fatal("closed menu items should immediately stop taking input")
		}
		tt.Advance(16 * time.Millisecond)
		if midExit := countDiffPixels(tt.Image(), beforeOpen, menuArea, 18); midExit < 200 {
			t.Fatalf("expected cascading menu to play smooth exit transition mid-close, got only %d diff pixels", midExit)
		}
		tt.Advance(200 * time.Millisecond)
		if afterExit := countDiffPixels(tt.Image(), beforeOpen, menuArea, 18); afterExit != 0 {
			t.Fatalf("cascading menu left %d residual pixels after exit settled", afterExit)
		}

		uiClick(t, tt, "更多操作")
		tt.Key(0, ui.KeyEscape)
		tt.Advance(16 * time.Millisecond)
		if err := tt.Click("返回我的追番"); err != nil {
			t.Fatalf("outside click during menu exit failed: %v", err)
		}
		if s.Page != "following" {
			t.Fatalf("outside click during menu exit left page at %q, want following", s.Page)
		}
	})

	t.Run("dark_mode_text200_and_reduced_motion", func(t *testing.T) {
		s := newLibraryState()
		s.Appearance = appearanceDark
		tt := newTestUIWith(t, s.view, 1040, 720, ui.TesterOptions{Dark: true, Preferences: ui.Preferences{TextScale: 2, ReduceMotion: true}})
		beforeOpen := cloneImage(tt.Image())

		uiClick(t, tt, "更多操作")
		item0 := requireLayoutBound(t, tt, "查看资源", 1040, 720)
		lastItem := requireLayoutBound(t, tt, "取消追番", 1040, 720)
		menuArea := ui.Rect{X: item0.X, Y: item0.Y, W: item0.W, H: (lastItem.Y + lastItem.H) - item0.Y}
		openFrame := cloneImage(tt.Image())
		tt.Key(0, ui.KeyEscape)
		tt.Advance(75 * time.Millisecond)
		midExit := tt.Image()
		if countDiffPixels(midExit, beforeOpen, menuArea, 10) == 0 ||
			countDiffPixels(midExit, openFrame, menuArea, 10) == 0 {
			t.Fatal("expected an intermediate reduced-motion fade on close")
		}
		tt.Advance(75 * time.Millisecond)
		if rem := countDiffPixels(tt.Image(), beforeOpen, menuArea, 18); rem != 0 {
			t.Fatalf("reduced motion menu did not restore pre-open frame at 150ms: %d diff pixels", rem)
		}
	})
}

func TestUIEpisodeManageMenuContinuity(t *testing.T) {
	for _, reduced := range []bool{false, true} {
		t.Run(fmt.Sprintf("reduce_motion_%t", reduced), func(t *testing.T) {
			state := uiFixture(t, "episodes")
			state.LibraryID = state.Subscriptions[0].ID
			state.Downloads = state.Downloads[2:3]
			state.ReduceEffects = false
			tester := newTestUIWith(t, state.view, 1320, 860, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: reduced}})
			trigger := "剧集操作 " + state.Downloads[0].ID
			tester.Advance(350 * time.Millisecond)
			beforeOpen := cloneImage(tester.Image())
			if err := tester.Click(trigger); err != nil {
				t.Fatal(err)
			}
			tester.Move(480, 650)
			first := requireLayoutBound(t, tester, watchText.markWatched, 1320, 860)
			second := requireLayoutBound(t, tester, watchText.markWatchedUpTo, 1320, 860)
			last := requireLayoutBound(t, tester, "删除或重新下载", 1320, 860)
			menuArea := ui.Rect{X: second.X, Y: second.Y, W: second.W, H: last.Y + last.H - second.Y}

			tester.Advance(120 * time.Millisecond)
			frame := tester.Image()
			if early := countColorNearPixels(frame, second, lightPalette.ink, 460); early < 20 {
				t.Errorf("second item should already be fading in, got %d visible pixels", early)
			}
			late := countColorNearPixels(frame, last, lightPalette.errorInk, 300)
			if reduced && late < 12 || !reduced && late != 0 {
				t.Errorf("last item has %d visible pixels at 120 ms with reduced motion %t", late, reduced)
			}

			tester.Advance(280 * time.Millisecond)
			if settled := countColorNearPixels(tester.Image(), last, lightPalette.errorInk, 100); settled < 12 {
				t.Errorf("last item should be fully visible after the stagger, got %d visible pixels", settled)
			}
			tester.Key(0, ui.KeyDown)
			tester.Advance(250 * time.Millisecond)
			tester.Key(0, ui.KeyDown)
			tester.Advance(40 * time.Millisecond)
			gap := verticalGapBetween(first, second)
			gliding := countColorNearPixels(tester.Image(), gap, lightPalette.chrome, 14)
			if reduced && gliding != 0 || !reduced && gliding < 20 {
				t.Errorf("highlight has %d pixels between rows mid-transition with reduced motion %t", gliding, reduced)
			}
			tester.Advance(250 * time.Millisecond)

			settledMenu := cloneImage(tester.Image())
			tester.Key(0, ui.KeyEscape)
			if state.Page != "episodes" {
				t.Error("Escape must close the menu before leaving the episode library")
			}
			if _, found := tester.Find(watchText.markWatched); found {
				t.Error("dismissed menu items must immediately leave the interactive tree")
			}
			if reduced && !tester.Focused(trigger) {
				t.Fatal("the exiting menu did not return keyboard focus immediately")
			}
			if reduced {
				if diff := countDiffPixels(tester.Image(), settledMenu, menuArea, 3); diff != 0 {
					t.Fatalf("the first closing frame changed %d pixels inside the menu", diff)
				}
			}
			tester.Advance(40 * time.Millisecond)
			closing := countDiffPixels(tester.Image(), beforeOpen, menuArea, 18)
			if closing < 200 {
				t.Errorf("menu exit has %d changed pixels at 40 ms with reduced motion %t", closing, reduced)
			}
			if reduced {
				tester.Advance(50 * time.Millisecond)
				fading := cloneImage(tester.Image())
				if diff := countDiffPixels(fading, settledMenu, menuArea, 18); diff < 80 {
					t.Fatalf("the closing menu did not fade: %d changed pixels", diff)
				}
				tester.Key(0, ui.KeyEnter)
				if _, found := tester.Find(watchText.markWatched); !found {
					t.Fatal("the menu did not reopen before its exit finished")
				}
				if ink := countDiffPixels(tester.Image(), beforeOpen, menuArea, 18); ink < 200 {
					t.Fatalf("reopening restarted from zero opacity: %d changed pixels", ink)
				}
				if reopened := requireLayoutBound(t, tester, watchText.markWatched, 1320, 860); reopened != first {
					t.Fatalf("reopening moved the first item: was %+v, now %+v", first, reopened)
				}
				tester.Advance(180 * time.Millisecond)
				tester.Key(0, ui.KeyEscape)
			}
			tester.Advance(200 * time.Millisecond)
			if remaining := countDiffPixels(tester.Image(), beforeOpen, menuArea, 18); remaining != 0 {
				t.Errorf("menu left %d changed pixels after dismissal", remaining)
			}
		})
	}
}

func TestUIWordPopoverContinuity(t *testing.T) {
	s := uiFixture(t, "detail")
	s.ReduceEffects = false
	s.VersionSetup = false
	s.Backfill = false
	s.ViewResources = false
	tt := newTestUI(t, s.view, 1320, 860)
	tt.Advance(350 * time.Millisecond)

	word := s.quickWords()[0]
	if err := tt.Click("筛选 " + word); err != nil {
		t.Fatalf("open word popover: %v", err)
	}
	if !s.WordOpen {
		t.Fatal("clicking word chip did not open word popover")
	}
	optWant := requireLayoutBound(t, tt, "只要含「"+word+"」的", 1320, 860)
	optAvoid := requireLayoutBound(t, tt, "不要含「"+word+"」的", 1320, 860)
	tt.Advance(350 * time.Millisecond)
	if optAvoid.Y <= optWant.Y {
		t.Fatalf("unexpected word popover option layout: want=%+v avoid=%+v", optWant, optAvoid)
	}

	uiClick(t, tt, "只要含「"+word+"」的")
	if s.WordOpen || s.wordChoice(word) != wordWant {
		t.Fatalf("selecting word popover option failed: open=%v choice=%v", s.WordOpen, s.wordChoice(word))
	}
}

func TestUIFollowingFilterStaysSingleRowAcrossCountsAndScales(t *testing.T) {
	for _, vp := range []struct {
		width, height int
		textScale     float32
	}{
		{1320, 900, 1},
		{1040, 720, 1},
		{1040, 720, 2},
	} {
		for _, scale := range []float32{1, 1.25, 1.5} {
			for _, unwatched := range []int{0, 1, 11, 99} {
				s := uiFixture(t, "following")
				s.ReduceEffects = false
				s.Subscriptions = []Subscription{
					{ID: "sub-1", AnimeID: s.Catalog[0].ID, GroupID: "g1", GroupName: "测试组", Completed: unwatched, Unwatched: unwatched},
				}
				s.Downloads = nil
				for i := 0; i < unwatched; i++ {
					s.Downloads = append(s.Downloads, Download{
						ID: fmt.Sprintf("dl-%d", i), AnimeID: s.Catalog[0].ID, Progress: 1, Watched: false,
					})
				}
				tt := ui.NewTester(s.view, vp.width, vp.height)
				tt.SetScale(scale)
				tt.SetPreferences(ui.Preferences{TextScale: vp.textScale, ReduceMotion: true})
				label2 := watchText.filterUnwatched
				if unwatched > 0 {
					label2 = fmt.Sprintf("%s %d", watchText.filterUnwatched, unwatched)
				}
				r1 := requireLayoutBound(t, tt, watchText.filterAll, float32(vp.width), float32(vp.height))
				r2 := requireLayoutBound(t, tt, label2, float32(vp.width), float32(vp.height))
				if math.Abs(float64(r1.Y-r2.Y)) > 2 || r2.X <= r1.X+r1.W {
					t.Errorf("%dx%d text=%.0f scale=%.2f unwatched=%d: segments wrapped onto two rows: all=%+v unwatched=%+v",
						vp.width, vp.height, vp.textScale, scale, unwatched, r1, r2)
				}
			}
		}
	}
}

func TestUIDownloadGroupCollapseSmoothAndNeighborGlides(t *testing.T) {
	newTwoGroupDownloads := func() *State {
		s := uiFixture(t, "downloads")
		s.ReduceEffects = false
		first := s.Downloads[0]
		second := s.Downloads[2]
		second.ID = "render-download-second"
		second.AnimeID = s.Catalog[1].ID
		second.Title = "[测试组乙] " + s.Catalog[1].Title + " - 01 [1080p].mkv"
		second.Episode = "01"
		s.Downloads = []Download{first, second}
		return s
	}

	t.Run("collapse_animates_exit_interrupts_cleanly_and_settles", func(t *testing.T) {
		s := newTwoGroupDownloads()
		tt := newTestUI(t, s.view, 1320, 860)
		tt.Advance(400 * time.Millisecond)

		group1Header := requireLayoutBound(t, tt, "收起 "+s.Catalog[0].Title, 1320, 860)
		group2Open := requireLayoutBound(t, tt, "收起 "+s.Catalog[1].Title, 1320, 860)
		if group2Open.Y <= group1Header.Y+100 {
			t.Fatalf("expected group 2 well below expanded group 1: g1=%+v g2=%+v", group1Header, group2Open)
		}

		// Collapse group 1 and capture the mid-collapse frame at 45ms.
		if err := tt.Click("收起 " + s.Catalog[0].Title); err != nil {
			t.Fatalf("collapse group 1: %v", err)
		}
		if !s.CollapsedDownloads[s.Catalog[0].ID] {
			t.Fatal("group 1 was not marked collapsed")
		}
		if tt.HasText(s.Downloads[0].Title) {
			t.Fatal("collapsed group rows must leave logical/accessibility tree immediately")
		}
		committedY := requireLayoutBound(t, tt, "收起 "+s.Catalog[1].Title, 1320, 860).Y
		tt.Advance(45 * time.Millisecond)
		midCollapseImg := cloneImage(tt.Image())

		// Wait for full collapse settle and compare against the mid-collapse frame.
		tt.Advance(350 * time.Millisecond)
		settledCollapsedImg := cloneImage(tt.Image())
		group2Collapsed := requireLayoutBound(t, tt, "收起 "+s.Catalog[1].Title, 1320, 860)
		if settledY := group2Collapsed.Y; committedY != settledY {
			t.Fatalf("collapse animated layout: next header started at %.1f and settled at %.1f", committedY, settledY)
		}
		if group2Collapsed.Y >= group2Open.Y-60 {
			t.Fatalf("group 2 did not move up after group 1 collapsed: open=%.1f collapsed=%.1f", group2Open.Y, group2Collapsed.Y)
		}

		sweepBand := ui.Rect{X: group1Header.X, Y: group1Header.Y + group1Header.H, W: 760, H: group2Open.Y + group2Open.H - (group1Header.Y + group1Header.H)}
		if midDiff := countDiffPixels(midCollapseImg, settledCollapsedImg, sweepBand, 18); midDiff < 300 {
			t.Fatalf("expected smooth collapse transition mid-flight, got only %d diff pixels vs settled collapsed state", midDiff)
		}

		// Re-expand and interrupt mid-expand: input must remain responsive.
		if err := tt.Click("展开 " + s.Catalog[0].Title); err != nil {
			t.Fatalf("re-expand group 1: %v", err)
		}
		if s.CollapsedDownloads[s.Catalog[0].ID] {
			t.Fatal("re-expanding group 1 did not clear collapsed flag")
		}
		tt.Advance(45 * time.Millisecond)
		midExpandImg := cloneImage(tt.Image())
		tt.Advance(350 * time.Millisecond)
		settledExpandedImg := cloneImage(tt.Image())
		if expandDiff := countDiffPixels(midExpandImg, settledExpandedImg, sweepBand, 18); expandDiff < 300 {
			t.Fatalf("expected smooth expand transition mid-flight, got only %d diff pixels vs settled expanded state", expandDiff)
		}
		if err := tt.Click("收起 " + s.Catalog[0].Title); err != nil {
			t.Fatal(err)
		}
		tt.Advance(60 * time.Millisecond)
		tt.Frame()
		shown := s.downloadListMotion.shown.bodies[s.Catalog[0].ID]
		if err := tt.Click("展开 " + s.Catalog[0].Title); err != nil {
			t.Fatal(err)
		}
		if s.CollapsedDownloads[s.Catalog[0].ID] || s.downloadListMotion.from.bodies[s.Catalog[0].ID] != shown {
			t.Fatalf("reopening did not take over the partially clipped task panel: got=%+v want=%+v", s.downloadListMotion.from.bodies[s.Catalog[0].ID], shown)
		}
	})

	t.Run("following_group_crosses_the_scroll_edge_in_both_directions", func(t *testing.T) {
		s := newTwoGroupDownloads()
		s.Appearance = appearanceLight
		first := s.Downloads[0]
		second := s.Downloads[1]
		for i := 0; i < 7; i++ {
			first.ID = fmt.Sprintf("edge-task-%d", i)
			first.Episode = fmt.Sprint(i + 2)
			s.Downloads = append(s.Downloads, first)
		}
		firstID := s.Catalog[0].ID
		s.CollapsedDownloads = map[string]bool{firstID: true}
		tt := newTestUI(t, s.view, 1160, 680)
		tt.Advance(400 * time.Millisecond)

		nextHeader := "header-" + second.AnimeID
		collapsedY := s.downloadListMotion.current.pieces[nextHeader].box.Y
		if err := tt.Click("展开 " + s.Catalog[0].Title); err != nil {
			t.Fatal(err)
		}
		tt.Advance(40 * time.Millisecond)
		tt.Frame()
		motion := &s.downloadListMotion
		if motion.duration != 300*time.Millisecond {
			t.Fatalf("eight-task pointer expansion took %s, want 300ms", motion.duration)
		}
		if _, visible := motion.current.pieces[nextHeader]; visible {
			t.Fatal("fixture needs the next title's expanded position below the viewport")
		}
		exiting, ok := motion.shown.pieces[nextHeader]
		if !ok || exiting.opacity != 1 || exiting.box.Y <= collapsedY || exiting.box.Y >= motion.viewport.Y+motion.viewport.H {
			t.Fatalf("next title disappeared before sliding below the viewport: drawn=%+v start=%.1f origin=%+v target=%+v viewport=%+v opacity=%.2f", exiting.box, collapsedY, motion.from.boxes[nextHeader], motion.current.boxes[nextHeader], motion.viewport, exiting.opacity)
		}
		if ink := countColorNearPixels(tt.Image(), exiting.box, lightPalette.ink, 70); ink < 40 {
			t.Fatalf("next title had only %d visible text pixels while sliding out", ink)
		}

		tt.Advance(300 * time.Millisecond)
		tt.Scroll(760, 440, 0, 8)
		tt.Advance(300 * time.Millisecond)
		if s.DownloadScroll.Y == 0 {
			t.Fatal("fixture needs a scroll offset before collapsing")
		}
		if err := tt.Click("收起 " + s.Catalog[0].Title); err != nil {
			t.Fatal(err)
		}
		tt.Advance(217 * time.Millisecond)
		tt.Frame()
		entering, ok := motion.shown.pieces[nextHeader]
		target := motion.current.pieces[nextHeader].box
		if !ok || entering.opacity != 1 || entering.box.Y <= target.Y || entering.box.Y >= motion.viewport.Y+motion.viewport.H {
			t.Fatalf("next title did not slide into view from below: drawn=%+v final=%+v opacity=%v", entering.box, target, entering.opacity)
		}
		if ink := countColorNearPixels(tt.Image(), entering.box, lightPalette.ink, 70); ink < 40 {
			t.Fatalf("next title had only %d visible text pixels while sliding in", ink)
		}
		if err := tt.Click("展开 " + s.Catalog[0].Title); err != nil {
			t.Fatal(err)
		}
		if resumed := motion.from.pieces[nextHeader]; resumed.box != entering.box || resumed.opacity != 1 {
			t.Fatalf("reversal lost the next title's painted position: got=%+v want=%+v", resumed.box, entering.box)
		}
		tt.Advance(350 * time.Millisecond)
		if s.CollapsedDownloads[firstID] || motion.duration != 0 {
			t.Fatal("interrupted group animation did not settle expanded")
		}
	})

	t.Run("chevron_reveal_and_following_group_share_progress", func(t *testing.T) {
		s := newTwoGroupDownloads()
		firstID := s.Catalog[0].ID
		firstHeader := "header-" + firstID
		nextHeader := "header-" + s.Catalog[1].ID
		s.CollapsedDownloads = map[string]bool{firstID: true}
		tt := newTestUI(t, s.view, 1320, 860)
		tt.Advance(400 * time.Millisecond)

		assertProgress := func() {
			t.Helper()
			m := &s.downloadListMotion
			angleFrom, angleTo := m.from.pieces[firstHeader].angle, float32(90)
			if s.CollapsedDownloads[firstID] {
				angleTo = 0
			}
			angle := m.shown.pieces[firstHeader].angle
			angleProgress := (angle - angleFrom) / (angleTo - angleFrom)
			heightFrom, heightTo := m.from.bodies[firstID].H, m.current.bodies[firstID].H
			bodyProgress := (m.shown.bodies[firstID].H - heightFrom) / (heightTo - heightFrom)
			yFrom, yTo := m.from.boxes[nextHeader].Y, m.current.boxes[nextHeader].Y
			neighborProgress := (m.shown.pieces[nextHeader].box.Y - yFrom) / (yTo - yFrom)
			if !(angleProgress > 0 && angleProgress < 1) ||
				math.Abs(float64(bodyProgress-angleProgress)) > .001 ||
				math.Abs(float64(neighborProgress-angleProgress)) > .001 {
				t.Fatalf("chevron %.3f, task reveal %.3f and next group %.3f did not move together", angleProgress, bodyProgress, neighborProgress)
			}
		}

		if err := tt.Click("展开 " + s.Catalog[0].Title); err != nil {
			t.Fatal(err)
		}
		m := &s.downloadListMotion
		if m.duration != 240*time.Millisecond {
			t.Fatalf("short pointer expansion took %s, want 240ms", m.duration)
		}
		tt.Advance(70 * time.Millisecond)
		tt.Frame()
		assertProgress()
		angle := m.shown.pieces[firstHeader].angle
		if err := tt.Click("收起 " + s.Catalog[0].Title); err != nil {
			t.Fatal(err)
		}
		if from := m.from.pieces[firstHeader].angle; from != angle {
			t.Fatalf("reversing the chevron started at %.2f degrees, last painted at %.2f", from, angle)
		}
		tt.Advance(55 * time.Millisecond)
		tt.Frame()
		assertProgress()
		tt.Advance(350 * time.Millisecond)

		title := "展开 " + s.Catalog[0].Title
		for range 40 {
			tt.Key(0, ui.KeyTab)
			if tt.Focused(title) {
				break
			}
		}
		if !tt.Focused(title) {
			t.Fatal("could not tab to the group title")
		}
		tt.Key(0, ui.KeyEnter)
		if m.duration != 180*time.Millisecond {
			t.Fatalf("keyboard expansion took %s, want 180ms", m.duration)
		}
		tt.Advance(60 * time.Millisecond)
		tt.Frame()
		assertProgress()
	})

	t.Run("visible_rows_refresh_during_the_reveal", func(t *testing.T) {
		s := newTwoGroupDownloads()
		s.Appearance = appearanceLight
		group := s.Catalog[0].ID
		task := "task-" + s.Downloads[0].ID
		s.CollapsedDownloads = map[string]bool{group: true}
		tt := newTestUI(t, s.view, 1320, 860)
		tt.Advance(400 * time.Millisecond)
		if err := tt.Click("展开 " + s.Catalog[0].Title); err != nil {
			t.Fatal(err)
		}
		tt.Advance(195 * time.Millisecond)
		tt.Frame()

		m := &s.downloadListMotion
		box := m.shown.pieces[task].box
		band := ui.Rect{X: box.X + 12, Y: box.Y + 14, W: 550, H: 34}
		before := cloneImage(tt.Image())
		s.Downloads[0].Title = "[字幕组] 下载任务已更新 - 01"
		tt.Key(0, ui.KeyTab)
		if m.duration == 0 || m.shown.pieces[task].box != box {
			t.Fatal("fixture must compare the same visible row bounds during motion")
		}
		if !tt.HasText(s.Downloads[0].Title) || countDiffPixels(before, tt.Image(), band, 30) < 100 {
			t.Fatal("the row did not paint the updated task title during the reveal")
		}

		// A pointer move can update the row while its destination stays put.
		tt.Move(box.X+box.W-24, box.Y+18)
		corner := tt.Image().RGBAAt(int(box.X)+10, int(box.Y)+10)
		if corner.R != lightPalette.chrome.R || corner.G != lightPalette.chrome.G || corner.B != lightPalette.chrome.B {
			t.Fatalf("hover did not repaint the cached row background: got %v", corner)
		}
	})

	t.Run("reduced_motion_dark_and_text200_fades_in_place", func(t *testing.T) {
		s := newTwoGroupDownloads()
		s.Appearance = appearanceDark
		tt := newTestUIWith(t, s.view, 1040, 720, ui.TesterOptions{Dark: true, Preferences: ui.Preferences{TextScale: 2, ReduceMotion: true}})

		if err := tt.Click("收起 " + s.Catalog[0].Title); err != nil {
			t.Fatalf("collapse under reduced motion: %v", err)
		}
		followingTitle := "收起 " + s.Catalog[1].Title
		frame0 := cloneImage(tt.Image())
		initial, found := tt.Find(followingTitle)
		if !found {
			t.Fatal("following group disappeared at 200% text size")
		}
		tt.Advance(160 * time.Millisecond)
		settled := cloneImage(tt.Image())
		if final, ok := tt.Find(followingTitle); !ok || final.Y != initial.Y {
			t.Fatalf("reduced motion moved the next group from %.1f to %.1f", initial.Y, final.Y)
		}
		region := ui.Rect{X: 224, Y: 64, W: 816, H: 656}
		if diff := countDiffPixels(frame0, settled, region, 18); diff == 0 {
			t.Fatal("reduced motion dropped the task content without a fade")
		}
		tt.Advance(160 * time.Millisecond)
		if diff := countDiffPixels(settled, tt.Image(), region, 18); diff != 0 {
			t.Fatalf("reduced motion did not settle within 160 ms: %d diff pixels", diff)
		}
	})
}

func TestUICollapsibleDetailsAndSettingsFormsAnimate(t *testing.T) {
	t.Run("episode_details_panel_expands_and_collapses_smoothly", func(t *testing.T) {
		s := uiFixture(t, "detail")
		s.ReduceEffects = false
		s.Editing = false
		s.Backfill = false
		s.ViewResources = false
		s.VersionSetup = true
		s.TitleSetup = false
		s.setupVersions()

		tt := newTestUI(t, s.view, 1320, 1100)
		tt.Advance(350 * time.Millisecond)
		beforeOpen := cloneImage(tt.Image())
		toggleRect := requireLayoutBound(t, tt, "自选集数 / 查看明细 (2) ▾", 1320, 1100)
		if err := tt.Click("自选集数 / 查看明细 (2) ▾"); err != nil {
			t.Fatalf("open episode details: %v", err)
		}
		if !s.ShowEpisodeDetails {
			t.Fatal("clicking episode details toggle did not expand details")
		}
		tt.Advance(40 * time.Millisecond)
		midExpand := cloneImage(tt.Image())
		tt.Advance(350 * time.Millisecond)
		settledOpen := cloneImage(tt.Image())

		panelBand := ui.Rect{X: 260, Y: toggleRect.Y + toggleRect.H + 14, W: 760, H: 180}
		if diff := countDiffPixels(midExpand, settledOpen, panelBand, 18); diff < 100 {
			t.Fatalf("expected episode details panel to unroll smoothly, got only %d diff pixels between 40ms and settled", diff)
		}

		// Collapse smoothly back to pre-open state.
		if err := tt.Click("收起明细 ▴"); err != nil {
			t.Fatalf("collapse episode details: %v", err)
		}
		tt.Advance(40 * time.Millisecond)
		midClose := cloneImage(tt.Image())
		if closeDiff := countDiffPixels(midClose, beforeOpen, panelBand, 18); closeDiff < 100 {
			t.Fatalf("expected episode details panel to animate collapse exit at 40ms, got only %d diff pixels", closeDiff)
		}
		tt.Advance(300 * time.Millisecond)
		if settledDiff := countDiffPixels(tt.Image(), beforeOpen, panelBand, 18); settledDiff != 0 {
			t.Fatalf("episode details panel left %d residual pixels after collapse (scrollY=%.1f toggle=%+v)", settledDiff, s.ResourceScroll.Y, toggleRect)
		}
	})

	t.Run("settings_custom_proxy_panel_collapses_smoothly", func(t *testing.T) {
		s := uiFixture(t, "settings")
		s.ReduceEffects = false
		tt := newTestUI(t, s.view, 1320, 900)
		tt.Advance(350 * time.Millisecond)

		uiScrollTo(t, tt, "自定义")
		tt.Advance(350 * time.Millisecond)
		customBtn := requireLayoutBound(t, tt, "自定义", 1320, 900)
		beforeOpen := cloneImage(tt.Image())
		if err := tt.Click("自定义"); err != nil {
			t.Fatalf("select custom proxy: %v", err)
		}
		tt.Advance(40 * time.Millisecond)
		midOpen := cloneImage(tt.Image())
		tt.Advance(350 * time.Millisecond)
		settledOpen := cloneImage(tt.Image())

		formBand := ui.Rect{X: 250, Y: customBtn.Y + customBtn.H + 16, W: 760, H: 130}
		if diff := countDiffPixels(midOpen, settledOpen, formBand, 18); diff < 200 {
			t.Fatalf("expected custom proxy form to expand smoothly, got only %d diff pixels between 40ms and settled", diff)
		}

		// Switch back to 自动 and verify smooth collapse exit.
		if err := tt.Click("自动"); err != nil {
			t.Fatalf("switch back to auto proxy: %v", err)
		}
		tt.Advance(40 * time.Millisecond)
		if closeDiff := countDiffPixels(tt.Image(), beforeOpen, formBand, 18); closeDiff < 200 {
			t.Fatalf("expected custom proxy form to animate collapse exit at 40ms, got only %d diff pixels", closeDiff)
		}
	})
}

func browseRowWrapFixture(t *testing.T) (*State, *ui.Tester) {
	t.Helper()
	targetCover := "cross-row-visible-" + t.Name() + ".jpg"
	registerSolidTestCover(t, targetCover, color.NRGBA{R: 24, G: 220, B: 48, A: 255})
	s := uiFixture(t, "browse")
	s.ReduceEffects = false
	s.Appearance = appearanceLight
	s.Day = -1
	s.Subscriptions = nil
	s.Catalog = []Anime{
		{ID: "a", Title: "番剧 A", Day: 2},
		{ID: "b", Title: "番剧 B", Day: 1},
		{ID: "c", Title: "番剧 C", Day: 1},
		{ID: "d", Title: "番剧 D", Day: 2},
		{ID: "e", Title: "番剧 E", Day: 1, Cover: targetCover},
	}
	tt := newTestUI(t, s.view, 1320, 1120)
	tt.Advance(350 * time.Millisecond)
	return s, tt
}

func TestUIBrowseCrossRowPosterStaysVisible(t *testing.T) {
	_, tt := browseRowWrapFixture(t)
	frame := ui.Rect{W: 1320, H: 1120}
	rest := countSolidGreenPixels(tt.Image(), frame)
	if rest < 10000 {
		t.Fatalf("expected a fully visible green cover before reflow, got %d pixels", rest)
	}
	source := requireLayoutBound(t, tt, "查看 番剧 E", 1320, 1120)
	topRight := requireLayoutBound(t, tt, "查看 番剧 D", 1320, 1120)
	leftEdge := ui.Rect{X: source.X, Y: source.Y + 48, W: 65, H: 100}
	rightEdge := ui.Rect{X: topRight.X + topRight.W - 65, Y: topRight.Y + 48, W: 65, H: 100}
	if err := tt.Click("周一"); err != nil {
		t.Fatal(err)
	}
	if first := countSolidGreenPixels(tt.Image(), frame); first != rest {
		t.Errorf("first frame has %d poster pixels, want %d", first, rest)
	}
	tt.Advance(108 * time.Millisecond)
	tt.Frame()
	mid := tt.Image()
	if got := countSolidGreenPixels(mid, frame); got < rest*9/10 {
		t.Errorf("cross-row poster lost its image during the handoff: %d of %d green pixels", got, rest)
	}
	left, right := countSolidGreenPixels(mid, leftEdge), countSolidGreenPixels(mid, rightEdge)
	if left < 1000 || right < 1000 {
		t.Errorf("expected one split poster at both row edges, got %d left and %d right pixels", left, right)
	}
	if err := tt.Click("全部"); err != nil {
		t.Fatal(err)
	}
	interrupted := tt.Image()
	if l, r := countSolidGreenPixels(interrupted, leftEdge), countSolidGreenPixels(interrupted, rightEdge); l != left || r != right {
		t.Errorf("interruption changed the painted handoff: got (%d, %d), want (%d, %d)", l, r, left, right)
	}
	tt.Advance(300 * time.Millisecond)
	if got := countSolidGreenPixels(tt.Image(), frame); got != rest {
		t.Errorf("return settled with %d poster pixels, want %d", got, rest)
	}

	if err := tt.Click("周一"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(300 * time.Millisecond)
	if err := tt.Click("全部"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(152 * time.Millisecond)
	mid = tt.Image()
	if l, r := countSolidGreenPixels(mid, leftEdge), countSolidGreenPixels(mid, rightEdge); l < 1000 || r < 1000 {
		t.Errorf("downward reflow should use both row edges in reverse, got %d left and %d right pixels", l, r)
	}
}

func TestUIFollowingReflowKeepsOriginalNewResourcesTarget(t *testing.T) {
	s := uiFixture(t, "following")
	s.ReduceEffects = false
	s.Appearance = appearanceDark
	s.Subscriptions = []Subscription{
		{ID: "sub-a", AnimeID: s.Catalog[0].ID, GroupID: "g1", GroupName: "组甲"},
		{ID: "sub-b", AnimeID: s.Catalog[1].ID, GroupID: "g2", GroupName: "组乙", NewCount: 2},
	}
	tt := newTestUI(t, s.view, 1320, 940)
	tt.Advance(350 * time.Millisecond)
	source := requireLayoutBound(t, tt, "新资源 2 条 组乙", 1320, 940)
	s.FollowSearch = s.Catalog[1].Title
	s.followSearchChanged = true
	tt.Frame()
	tt.Advance(100 * time.Millisecond)
	tt.ClickAt(source.X+source.W/2, source.Y+source.H/2)
	if !s.ViewResources || !s.OnlyNew || s.EditID != "sub-b" {
		t.Errorf("original nested hit target should open only the retained subscription's new resources: page=%s, edit=%s, resources=%v, new=%v", s.Page, s.EditID, s.ViewResources, s.OnlyNew)
	}
}

func TestUIBrowseReflowKeepsOriginalPointerTarget(t *testing.T) {
	s, tt := browseRowWrapFixture(t)
	tt.UseScreenReader()
	source := requireLayoutBound(t, tt, "查看 番剧 E", 1320, 1120)
	if err := tt.Click("周一"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(108 * time.Millisecond)
	tt.ClickAt(source.X+source.W/2, source.Y+100)
	if s.browseDetail == nil || s.browseDetail.anime.ID != "e" {
		t.Fatal("original pointer target no longer opens the retained poster during reflow")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(450 * time.Millisecond)
	if s.browseDetail != nil || !tt.Focused("查看 番剧 E") {
		t.Error("Escape during drawer entry should close it and return focus to the real poster")
	}
}

func TestUIPosterGridContinuityReflow(t *testing.T) {
	const greenCover = "grid-reflow-green.jpg"
	const blueCover = "grid-reflow-blue.jpg"
	registerSolidTestCover(t, greenCover, color.NRGBA{R: 24, G: 220, B: 48, A: 255})
	registerSolidTestCover(t, blueCover, color.NRGBA{R: 36, G: 112, B: 235, A: 255})

	makeBrowseCatalog := func(t *testing.T) *State {
		t.Helper()
		s := uiFixture(t, "browse")
		s.ReduceEffects = false
		s.Subscriptions = nil
		s.Downloads = nil
		s.Day = -1
		s.Search = ""
		s.Catalog = []Anime{
			{ID: "g0", Title: "短名甲", Day: 2, Cover: blueCover},
			{ID: "g1", Title: "周一番一", Day: 1, Cover: blueCover},
			{ID: "g2", Title: "这是一个非常长的测试番剧标题用于验证换行与连续重排对齐", Day: 1, Cover: greenCover},
			{ID: "g3", Title: "无图番四", Day: 2, Cover: ""},
			{ID: "g4", Title: "周一番五", Day: 1, Cover: greenCover},
			{ID: "g5", Title: "周三番六", Day: 3, Cover: greenCover},
		}
		s.KnownAnime = map[string]Anime{}
		for _, a := range s.Catalog {
			s.KnownAnime[a.ID] = a
		}
		return s
	}

	t.Run("browse_same_row_reflow_interrupt_and_live_hit_target", func(t *testing.T) {
		s := makeBrowseCatalog(t)
		// Keep only 4 items on row 0 so g2 (col 2) shifts left to col 0 on 周一.
		s.Catalog = []Anime{
			{ID: "g0", Title: "周二番零", Day: 2, Cover: blueCover},
			{ID: "g1", Title: "周二番一", Day: 2, Cover: blueCover},
			{ID: "g2", Title: "周一番二", Day: 1, Cover: greenCover},
			{ID: "g3", Title: "周二番三", Day: 2, Cover: blueCover},
		}
		tt := newTestUI(t, s.view, 1320, 900)
		tt.Advance(350 * time.Millisecond)

		col0 := requireLayoutBound(t, tt, "查看 周二番零", 1320, 900)
		col2 := requireLayoutBound(t, tt, "查看 周一番二", 1320, 900)
		gap := horizontalGapBetween(col0, col2)
		if gap.W < 40 || gap.H < 40 {
			t.Fatalf("unexpected horizontal flight corridor between col0=%+v and col2=%+v: %+v", col0, col2, gap)
		}
		if before := countSolidGreenPixels(tt.Image(), gap); before != 0 {
			t.Fatalf("expected zero green pixels in corridor before filter, got %d", before)
		}

		if err := tt.Click("周一"); err != nil {
			t.Fatalf("click 周一: %v", err)
		}
		tt.Advance(110 * time.Millisecond)
		if mid := countSolidGreenPixels(tt.Image(), gap); mid < 400 {
			t.Fatalf("expected matching poster to slide across horizontal gap mid-flight, got only %d green pixels in %+v", mid, gap)
		}

		// Mid-flight hit target must stay clickable at its committed final position.
		if err := tt.Click("查看 周一番二"); err != nil {
			t.Fatalf("click moving card at committed bounds mid-flight: %v", err)
		}
		if s.browseDetail == nil || s.browseDetail.anime.ID != "g2" {
			t.Fatal("clicking poster mid-reflow did not open its detail panel")
		}
		tt.Key(0, ui.KeyEscape)
		tt.Advance(350 * time.Millisecond)

		// Rapid interrupt mid-flight: switch back to 全部 then immediately 周二.
		if err := tt.Click("全部"); err != nil {
			t.Fatalf("click 全部: %v", err)
		}
		tt.Advance(40 * time.Millisecond)
		if err := tt.Click("周二"); err != nil {
			t.Fatalf("interrupt with 周二: %v", err)
		}
		if s.Day != 2 {
			t.Fatalf("expected rapid weekday switch to set Day=2, got %d", s.Day)
		}
		tt.Advance(350 * time.Millisecond)
		if settled := countSolidGreenPixels(tt.Image(), gap); settled != 0 {
			t.Fatalf("residual green pixels left in gap after settle: %d", settled)
		}
	})

	t.Run("browse_cross_row_wraps_row_edges_without_diagonal_crossing", func(t *testing.T) {
		s := makeBrowseCatalog(t)
		// 4 columns at 1320x900:
		// Row 0: [g0(day2), g1(day1), g2(day1, blue), g3(day2)]
		// Row 1: [g4(day1, green)] -> on 周一, [g1, g2, g4], so g4 moves (row1,col0) -> (row0,col2).
		s.Catalog = []Anime{
			{ID: "g0", Title: "周二甲", Day: 2, Cover: blueCover},
			{ID: "g1", Title: "周一乙", Day: 1, Cover: blueCover},
			{ID: "g2", Title: "周一丙", Day: 1, Cover: blueCover},
			{ID: "g3", Title: "周二丁", Day: 2, Cover: blueCover},
			{ID: "g4", Title: "跨行测试番", Day: 1, Cover: greenCover},
		}
		tt := newTestUI(t, s.view, 1320, 900)
		tt.Advance(350 * time.Millisecond)

		row0Col1 := requireLayoutBound(t, tt, "查看 周一乙", 1320, 900)
		row0Col2 := requireLayoutBound(t, tt, "查看 周一丙", 1320, 900)
		row1Col0 := requireLayoutBound(t, tt, "查看 跨行测试番", 1320, 900)
		// Inter-row diagonal corridor sits strictly between the bottom of row 0 and top of row 1
		// horizontally spanning column 1 where a diagonal path from (row1,col0) to (row0,col2) would cross.
		interRowGap := ui.Rect{
			X: row0Col1.X,
			Y: row0Col1.Y + row0Col1.H + 2,
			W: row0Col1.W,
			H: row1Col0.Y - (row0Col1.Y + row0Col1.H) - 4,
		}
		if interRowGap.H < 16 {
			t.Fatalf("expected clean vertical gap between rows, row0=%+v row1=%+v gap=%+v", row0Col1, row1Col0, interRowGap)
		}
		// Exit strip just left of old row 1 col 0 and enter strip just right of target row 0 col 2.
		targetRightStrip := ui.Rect{
			X: row0Col2.X + row0Col2.W + 4,
			Y: row0Col2.Y,
			W: 60,
			H: row0Col2.H,
		}

		if err := tt.Click("周一"); err != nil {
			t.Fatalf("click 周一: %v", err)
		}
		sawRowEntry := false
		for _, dt := range []time.Duration{40 * time.Millisecond, 40 * time.Millisecond, 40 * time.Millisecond, 40 * time.Millisecond, 40 * time.Millisecond} {
			tt.Advance(dt)
			if diag := countSolidGreenPixels(tt.Image(), interRowGap); diag != 0 {
				t.Fatalf("cross-row poster crossed diagonally through inter-row gap: %d green pixels in %+v", diag, interRowGap)
			}
			if rightPixels := countSolidGreenPixels(tt.Image(), targetRightStrip); rightPixels > 200 {
				sawRowEntry = true
			}
		}
		if !sawRowEntry {
			t.Fatalf("expected cross-row poster to enter horizontally along the new row edge through %+v", targetRightStrip)
		}
		tt.Advance(200 * time.Millisecond)
		if settled := countSolidGreenPixels(tt.Image(), targetRightStrip); settled != 0 {
			t.Fatalf("residual pixels left in row entry strip after settle: %d", settled)
		}
	})

	t.Run("browse_disjoint_weekday_keyboard_is_faster_and_directional", func(t *testing.T) {
		s := makeBrowseCatalog(t)
		s.Day = 1
		tt := ui.NewTester(s.view, 1320, 900)
		tt.UseScreenReader()
		tt.Advance(350 * time.Millisecond)

		// Focus weekday segmented control via Tab and step right to 周二 (disjoint).
		focused := false
		for step := 0; step < 50; step++ {
			tt.Key(0, ui.KeyTab)
			if tt.Focused("周一") {
				focused = true
				break
			}
		}
		if !focused {
			t.Fatal("could not focus 周一 tab via keyboard")
		}
		tt.Key(0, ui.KeyRight)
		if s.Day != 2 || s.DayDirection != 1 {
			t.Fatalf("expected keyboard Right Arrow to move to Day=2 dir=1, got Day=%d dir=%d", s.Day, s.DayDirection)
		}
		if s.browseGridMotion.active == nil || s.browseGridMotion.active.duration != gridKeyboardReflowDuration {
			t.Fatalf("expected keyboard weekday switch to use %v duration, got %+v", gridKeyboardReflowDuration, s.browseGridMotion.active)
		}
		tt.Advance(220 * time.Millisecond)
		if s.browseGridMotion.active != nil {
			t.Fatal("keyboard weekday transition did not settle within 220ms")
		}
	})

	t.Run("browse_search_scrolled_empty_and_clear", func(t *testing.T) {
		s := makeBrowseCatalog(t)
		for i := 0; i < 16; i++ {
			a := Anime{ID: fmt.Sprintf("extra-%d", i), Title: fmt.Sprintf("填充番剧 %02d", i), Day: 4, Cover: blueCover}
			if i == 15 {
				a.Title = "末项独有番剧"
				a.Cover = greenCover
			}
			s.Catalog = append(s.Catalog, a)
			s.KnownAnime[a.ID] = a
		}
		tt := newTestUI(t, s.view, 1320, 900)
		tt.Advance(350 * time.Millisecond)

		// Scroll down to bottom row, then search for nonexistent title -> empty state.
		tt.Scroll(430, 510, 0, 4000)
		if s.CatalogScroll.Y <= 0 {
			t.Fatal("catalog did not scroll before search")
		}
		s.Search = "肯定不存在的标题"
		s.browseSearchChanged = true
		s.resetBrowseScroll()
		tt.Frame()
		tt.Advance(30 * time.Millisecond)
		if s.browseGridMotion.active == nil {
			t.Fatal("expected transition when narrowing scrolled catalog to empty state")
		}
		tt.Advance(250 * time.Millisecond)
		uiRequireText(t, tt, "没有找到这部番剧")

		// Clear filter restores full catalog smoothly.
		if err := tt.Click("清除筛选"); err != nil {
			t.Fatalf("click 清除筛选: %v", err)
		}
		tt.Advance(300 * time.Millisecond)
		uiRequireText(t, tt, "短名甲")
	})

	t.Run("following_search_and_watched_reorder_reflow", func(t *testing.T) {
		s := uiFixture(t, "following")
		s.ReduceEffects = false
		s.Catalog = []Anime{
			{ID: "f0", Title: "追番甲", Day: 1, Cover: blueCover},
			{ID: "f1", Title: "追番乙", Day: 2, Cover: greenCover},
			{ID: "f2", Title: "追番丙", Day: 3, Cover: blueCover},
		}
		s.KnownAnime = map[string]Anime{}
		for _, a := range s.Catalog {
			s.KnownAnime[a.ID] = a
		}
		now := time.Now()
		s.Subscriptions = []Subscription{
			{ID: "sub-0", AnimeID: "f0", GroupID: "g0", GroupName: "组甲", Completed: 1, Unwatched: 1, LastCompletedAt: now},
			{ID: "sub-1", AnimeID: "f1", GroupID: "g1", GroupName: "组乙", Completed: 1, Unwatched: 1, LastCompletedAt: now.Add(-time.Hour)},
			{ID: "sub-2", AnimeID: "f2", GroupID: "g2", GroupName: "组丙", Completed: 1, Unwatched: 0, LastCompletedAt: now.Add(-2 * time.Hour)},
		}
		s.Downloads = []Download{
			{ID: "d0", AnimeID: "f0", Title: "ep1", Episode: "01", Progress: 1, Watched: false},
			{ID: "d1", AnimeID: "f1", Title: "ep1", Episode: "01", Progress: 1, Watched: false},
			{ID: "d2", AnimeID: "f2", Title: "ep1", Episode: "01", Progress: 1, Watched: true},
		}
		tt := newTestUI(t, s.view, 1320, 900)
		tt.Advance(350 * time.Millisecond)

		col0 := requireLayoutBound(t, tt, "打开追番 组甲", 1320, 900)
		col1 := requireLayoutBound(t, tt, "打开追番 组乙", 1320, 900)
		gap := horizontalGapBetween(col0, col1)
		if gap.W < 12 {
			t.Fatalf("unexpected follow grid gap between col0=%+v and col1=%+v", col0, col1)
		}

		// Mark sub-0 watched so sub-1 (green) slides left from col 1 into col 0.
		s.Downloads[0].Watched = true
		s.Subscriptions[0].Unwatched = 0
		s.recomputeWatchSummaries()
		tt.Frame()
		tt.Advance(110 * time.Millisecond)
		if mid := countSolidGreenPixels(tt.Image(), gap); mid < 200 {
			t.Fatalf("expected follow poster to slide smoothly across gap after watched reorder, got %d green pixels in %+v", mid, gap)
		}
		tt.Advance(250 * time.Millisecond)
		if settled := countSolidGreenPixels(tt.Image(), gap); settled != 0 {
			t.Fatalf("residual green pixels in follow gap after reorder settle: %d", settled)
		}

		// Search narrows to sub-0 (now in col 1 or col 2) and triggers reflow smoothly.
		s.FollowSearch = "追番甲"
		s.followSearchChanged = true
		tt.Frame()
		if s.followGridMotion.active == nil || s.followGridMotion.active.duration != gridSearchDuration {
			t.Fatalf("expected follow search to animate with %v, got %+v", gridSearchDuration, s.followGridMotion.active)
		}
		tt.Advance(300 * time.Millisecond)
		uiRequireText(t, tt, "追番甲")
	})

	t.Run("reduced_motion_fades_in_place_dark_text200_and_resize_exempt", func(t *testing.T) {
		s := makeBrowseCatalog(t)
		s.Catalog = []Anime{
			{ID: "g0", Title: "周二甲", Day: 2, Cover: blueCover},
			{ID: "g1", Title: "周二乙", Day: 2, Cover: blueCover},
			{ID: "g2", Title: "周一丙", Day: 1, Cover: greenCover},
		}
		s.Appearance = appearanceDark
		tt := ui.NewTesterWith(s.view, 1320, 900, ui.TesterOptions{Dark: true, Preferences: ui.Preferences{ReduceMotion: true, TextScale: 2}})

		col0 := requireLayoutBound(t, tt, "查看 周二甲", 1320, 900)
		col2 := requireLayoutBound(t, tt, "查看 周一丙", 1320, 900)
		gap := horizontalGapBetween(col0, col2)

		if err := tt.Click("周一"); err != nil {
			t.Fatalf("click 周一 under reduced motion: %v", err)
		}
		tt.Advance(70 * time.Millisecond)
		if moved := countSolidGreenPixels(tt.Image(), gap); moved != 0 {
			t.Fatalf("reduced motion should not translate poster through gap, got %d green pixels", moved)
		}
		// Outgoing col0 card fades in place over 150ms rather than snapping at 0ms.
		if s.browseGridMotion.active == nil || s.browseGridMotion.active.duration != gridReducedDuration {
			t.Fatalf("expected reduced motion 150ms fade, got %+v", s.browseGridMotion.active)
		}
		// Check outgoing col1 card (blue) is still fading in place at 70ms and gone at 180ms.
		col1 := ui.Rect{X: col0.X + col0.W + posterGapX, Y: col0.Y, W: col0.W, H: col0.H}
		if fading := countNonBackgroundPixels(tt.Image(), col1, darkPalette.canvas); fading < 200 {
			t.Fatalf("reduced motion snapped outgoing poster away instead of fading over 150ms: %d pixels", fading)
		}
		tt.Advance(110 * time.Millisecond)
		if s.browseGridMotion.active != nil {
			t.Fatal("reduced motion 150ms fade did not settle")
		}
		if settled := countNonBackgroundPixels(tt.Image(), col1, darkPalette.canvas); settled != 0 {
			t.Fatalf("reduced motion left %d residual pixels after 150ms fade settled", settled)
		}

		// Window resize settles immediately with no reflow transition.
		tt.SetPreferences(ui.Preferences{ReduceMotion: false, TextScale: 1})
		tt.SetSize(1040, 720)
		if s.browseGridMotion.active != nil {
			t.Fatal("window resize triggered a grid reflow animation instead of settling immediately")
		}
	})
}

func TestUIDownloadHistoryTitlePaintsOneCopy(t *testing.T) {
	s := uiFixture(t, "downloads")
	s.ReduceEffects = false
	s.Appearance = appearanceLight
	for i := range 9 {
		d := s.Downloads[2]
		d.ID = fmt.Sprintf("history-flight-%d", i)
		d.Stopped, d.Progress = true, 1
		s.Downloads = append(s.Downloads, d)
	}
	tt := newTestUI(t, s.view, 1200, 820)
	tt.Advance(350 * time.Millisecond)
	source := requireLayoutBound(t, tt, "下载记录", 1200, 820)
	count := requireLayoutBound(t, tt, "9", 1200, 820)
	queue := cloneRGBA(tt.Image())
	s.openDownloadHistory(false, true)
	tt.Frame()
	first := cloneRGBA(tt.Image())
	tt.Advance(80 * time.Millisecond)
	tt.Frame()
	mid := cloneRGBA(tt.Image())
	tt.Advance(159 * time.Millisecond)
	tt.Frame()
	nearEnd := cloneRGBA(tt.Image())
	tt.Advance(time.Millisecond)
	tt.Frame()
	settled := cloneRGBA(tt.Image())
	tt.Advance(160 * time.Millisecond)
	target := requireLayoutBound(t, tt, "下载记录", 1200, 820)
	left := ui.Rect{X: target.X, Y: target.Y, W: source.X - target.X - 1, H: target.H}
	canvas := lightPalette.canvas
	wantBackground := (int(left.X+left.W) - int(left.X)) * (int(left.Y+left.H) - int(left.Y))
	if pixels := countColorNearPixels(first, left, canvas, 0); pixels != wantBackground {
		t.Fatalf("first flight frame already paints at the history heading position: %d background pixels in %+v", pixels, left)
	}
	if diffs := countDiffPixels(queue, first, source, 0) + countDiffPixels(queue, first, count, 0); diffs != 0 {
		t.Fatalf("first flight frame changed %d pixels in the original title and count", diffs)
	}
	if diffs := countDiffPixels(first, mid, count, 5); diffs < 8 {
		t.Fatalf("the entry count did not fade in the first 30%%, %d pixels changed", diffs)
	}
	if ink := countNonBackgroundPixels(mid, count, canvas); ink != 0 {
		t.Fatalf("the count region still has %d visible ink pixels after the fade-out", ink)
	}
	tail := ui.Rect{X: source.X + source.W*.75, Y: source.Y, W: source.W * .25, H: source.H}
	if ink := countNonBackgroundPixels(mid, tail, canvas); ink != 0 {
		t.Fatalf("a second copy of the button title still paints %d pixels at the origin", ink)
	}
	if diffs := countDiffPixels(nearEnd, settled, target, 12); diffs > 8 {
		t.Fatalf("title jumps at the handoff to the real heading: %d pixels changed", diffs)
	}

	s.closeDownloadHistory(false)
	tt.Frame()
	tt.Advance(40 * time.Millisecond)
	tt.Frame()
	beforeReverse := cloneRGBA(tt.Image())
	if err := tt.Click("下载记录 9"); err != nil {
		t.Fatalf("click the queue button at its destination during the flight: %v", err)
	}
	afterReverse := cloneRGBA(tt.Image())
	if diffs := countDiffPixels(beforeReverse, afterReverse, left, 12); diffs > 8 {
		t.Fatalf("rapid re-entry moved the title away from its last painted position: %d pixels changed", diffs)
	}

	latest := s.Downloads[len(s.Downloads)-1]
	latest.ID = "history-flight-10"
	s.Downloads = append(s.Downloads, latest)
	tt.Frame()
	tt.Move(800, 100)
	tt.Advance(250 * time.Millisecond)
	s.closeDownloadHistory(false)
	tt.Frame()
	updatedCount := requireLayoutBound(t, tt, "10", 1200, 820)
	returnFirst := cloneRGBA(tt.Image())
	tt.Advance(119 * time.Millisecond)
	returnEarly := cloneRGBA(tt.Image())
	if diffs := countDiffPixels(returnFirst, returnEarly, updatedCount, 5); diffs != 0 {
		t.Fatalf("the new two-digit count appeared before half the return flight: %d pixels changed", diffs)
	}
	tt.Advance(75 * time.Millisecond)
	if diffs := countDiffPixels(returnEarly, tt.Image(), updatedCount, 5); diffs < 8 {
		t.Fatalf("the new two-digit count did not fade in at its layout position: %d pixels changed", diffs)
	}
	tt.Advance(46 * time.Millisecond)
	if !tt.Focused("下载记录 10") {
		t.Fatal("return did not restore focus to the entry with the updated count")
	}

	s.openDownloadHistory(false, true)
	tt.Frame()
	tt.Advance(45 * time.Millisecond)
	tt.SetSize(1040, 720)
	resized := cloneRGBA(tt.Image())
	resizedTitle := requireLayoutBound(t, tt, "下载记录", 1040, 720)
	tt.Advance(260 * time.Millisecond)
	if diffs := countDiffPixels(resized, tt.Image(), resizedTitle, 0); diffs != 0 {
		t.Fatalf("resize left a moving title at the history heading: %d pixels changed", diffs)
	}
}

func TestUIDownloadHistoryContinuityNavigation(t *testing.T) {
	newHistoryState := func(t *testing.T) *State {
		t.Helper()
		s := uiFixture(t, "downloads")
		s.ReduceEffects = false
		s.Downloads[2].Stopped = true
		s.Downloads[2].Progress = 1
		s.Downloads[2].Title = "[测试字幕组] 一部标题非常长用于检查下载记录换行和过渡对齐的动画第 01 集 [1080p][简繁内封]"
		return s
	}

	diffPixelCount := func(a, b *image.RGBA, rect ui.Rect) int {
		bounds := image.Rect(int(rect.X), int(rect.Y), int(rect.X+rect.W), int(rect.Y+rect.H)).Intersect(a.Bounds()).Intersect(b.Bounds())
		diffs := 0
		for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
			for x := bounds.Min.X; x < bounds.Max.X; x++ {
				ca := a.RGBAAt(x, y)
				cb := b.RGBAAt(x, y)
				dr := int(ca.R) - int(cb.R)
				dg := int(ca.G) - int(cb.G)
				db := int(ca.B) - int(cb.B)
				if dr < 0 {
					dr = -dr
				}
				if dg < 0 {
					dg = -dg
				}
				if db < 0 {
					db = -db
				}
				if dr+dg+db > 12 {
					diffs++
				}
			}
		}
		return diffs
	}

	t.Run("pointer_navigation_title_continuity_topbar_and_midflight_interrupt", func(t *testing.T) {
		s := newHistoryState(t)
		for i := range 12 {
			d := s.Downloads[0]
			d.ID = fmt.Sprintf("queue-scroll-%d", i)
			d.AnimeID = d.ID
			s.Downloads = append(s.Downloads, d)
		}
		tt := newTestUI(t, s.view, 1200, 820)
		tt.Advance(350 * time.Millisecond)
		tt.Scroll(760, 440, 0, 280)
		tt.Advance(350 * time.Millisecond)
		queueScroll := s.DownloadScroll.Y
		if queueScroll <= 0 {
			t.Fatal("queue fixture must scroll before opening history")
		}

		if tt.HasText("下载 / 下载记录") {
			t.Fatal("active downloads queue should not show history breadcrumb in topbar")
		}
		srcRect := requireLayoutBound(t, tt, "下载记录 1", 1200, 820)

		// Click "下载记录 1" to enter download history.
		if err := tt.Click("下载记录 1"); err != nil {
			t.Fatalf("click 下载记录 1: %v", err)
		}
		if !s.DownloadHistory {
			t.Fatal("clicking 下载记录 1 did not enter download history")
		}
		if s.downloadHistoryNav.dir != 1 || s.downloadHistoryNav.keyboard {
			t.Fatalf("expected pointer forward navigation dir=1 keyboard=false, got %+v", s.downloadHistoryNav)
		}
		if !tt.HasText("下载 / 下载记录") {
			t.Fatalf("expected topbar breadcrumb 下载 / 下载记录, texts=%q", tt.Texts())
		}
		if !tt.Focused("返回当前下载") {
			t.Fatal("expected focus to move to 返回当前下载 upon entering history")
		}

		// Sample the moving title before it hands off to the settled heading.
		tt.Advance(50 * time.Millisecond)
		midImg := cloneRGBA(tt.Image())
		tt.Advance(400 * time.Millisecond)
		settledImg := cloneRGBA(tt.Image())

		headerBand := ui.Rect{X: sidebarWidth, Y: topbarHeight, W: 1200 - sidebarWidth, H: 140}
		if diffs := diffPixelCount(midImg, settledImg, headerBand); diffs < 60 {
			t.Fatalf("expected visible mid-flight continuity motion in header band %+v, got only %d differing pixels (source button=%+v)", headerBand, diffs, srcRect)
		}

		// Rapid interrupt mid-return: click 返回当前下载, then immediately re-enter 下载记录 1 at 40ms.
		if err := tt.Click("返回当前下载"); err != nil {
			t.Fatalf("click 返回当前下载: %v", err)
		}
		if s.DownloadHistory {
			t.Fatal("clicking 返回当前下载 did not leave download history")
		}
		if !tt.Focused("下载记录 1") {
			t.Fatal("expected focus to return to 下载记录 1 after leaving history")
		}
		tt.Advance(40 * time.Millisecond)
		if err := tt.Click("下载记录 1"); err != nil {
			t.Fatalf("re-enter history mid-exit: %v", err)
		}
		if !s.DownloadHistory {
			t.Fatal("mid-flight re-entry into download history was blocked")
		}

		// Return again and settle cleanly.
		if err := tt.Click("返回当前下载"); err != nil {
			t.Fatalf("click 返回当前下载 after interrupt: %v", err)
		}
		tt.Advance(400 * time.Millisecond)
		if tt.HasText("下载 / 下载记录") {
			t.Fatal("topbar still showed history breadcrumb after returning to active downloads")
		}
		if !tt.Focused("下载记录 1") {
			t.Fatal("focus was not restored to 下载记录 1 after settling")
		}
		if s.DownloadScroll.Y != queueScroll {
			t.Fatalf("history navigation changed the queue scroll from %v to %v", queueScroll, s.DownloadScroll.Y)
		}
	})

	t.Run("keyboard_shortcuts_focus_handoff_and_empty_history_fallback", func(t *testing.T) {
		s := newHistoryState(t)
		tt := ui.NewTester(s.view, 1200, 820)
		tt.UseScreenReader()
		tt.Advance(350 * time.Millisecond)

		focused := false
		for step := 0; step < 40; step++ {
			tt.Key(0, ui.KeyTab)
			if tt.Focused("下载记录 1") {
				focused = true
				break
			}
		}
		if !focused {
			t.Fatal("could not focus 下载记录 1 via Tab")
		}
		tt.Key(0, ui.KeyEnter)
		if !s.DownloadHistory || !s.downloadHistoryNav.keyboard {
			t.Fatalf("expected keyboard Enter to open history with keyboard=true, got history=%v nav=%+v", s.DownloadHistory, s.downloadHistoryNav)
		}
		if !tt.Focused("返回当前下载") {
			t.Fatal("keyboard entry did not move focus to 返回当前下载")
		}

		// Escape leaves history with keyboard timing and returns focus to trigger button.
		tt.Key(0, ui.KeyEscape)
		if s.DownloadHistory || !s.downloadHistoryNav.keyboard || s.downloadHistoryNav.dir != -1 {
			t.Fatalf("Escape did not trigger keyboard reverse navigation: history=%v nav=%+v", s.DownloadHistory, s.downloadHistoryNav)
		}
		if !tt.Focused("下载记录 1") {
			t.Fatal("Escape did not return focus to 下载记录 1")
		}

		// Alt+Left also leaves history cleanly.
		tt.Key(0, ui.KeyEnter)
		if !s.DownloadHistory {
			t.Fatal("could not re-enter history via Enter")
		}
		tt.Key(s.backShortcut())
		if s.DownloadHistory {
			t.Fatal("返回快捷键未退出下载记录")
		}
		if !tt.Focused("下载记录 1") {
			t.Fatal("返回快捷键未将焦点恢复到下载记录 1")
		}

		// Delete the last finished item while in history -> empty state -> return falls back to sidebar focus.
		tt.Key(0, ui.KeyEnter)
		s.Downloads = s.Downloads[:2]
		tt.Frame()
		uiRequireText(t, tt, "还没有下载记录")
		tt.Key(0, ui.KeyEscape)
		if s.DownloadHistory {
			t.Fatal("Escape from empty history did not return to active downloads")
		}
		if _, exists := tt.Find("下载记录 1"); exists {
			t.Fatal("expected history button to disappear when no finished tasks remain")
		}
		if !tt.Focused("下载") {
			t.Fatal("expected focus to fall back to selected 下载 sidebar item when trigger button is gone")
		}
	})

	t.Run("reduced_motion_150ms_fade_dark_text200_and_resize_exempt", func(t *testing.T) {
		s := newHistoryState(t)
		s.Appearance = appearanceDark
		tt := newTestUIWith(t, s.view, 1200, 820, ui.TesterOptions{Dark: true, Preferences: ui.Preferences{ReduceMotion: true, TextScale: 2}})

		if err := tt.Click("下载记录 1"); err != nil {
			t.Fatalf("click 下载记录 1 under reduced motion: %v", err)
		}
		if !s.DownloadHistory {
			t.Fatal("reduced motion click did not open history")
		}
		if s.downloadHistoryNav.fadeStarted.IsZero() {
			t.Fatal("expected reduced motion to start 150ms in-place fade")
		}

		tt.Advance(50 * time.Millisecond)
		midFade := cloneRGBA(tt.Image())
		tt.Advance(140 * time.Millisecond)
		settledFade := cloneRGBA(tt.Image())
		if !s.downloadHistoryNav.fadeStarted.IsZero() {
			t.Fatal("reduced motion 150ms fade did not settle after 190ms")
		}

		contentArea := ui.Rect{X: sidebarWidth, Y: topbarHeight, W: 1200 - sidebarWidth, H: 820 - topbarHeight}
		if diffs := diffPixelCount(midFade, settledFade, contentArea); diffs < 100 {
			t.Fatalf("expected reduced motion to fade in place over 150ms instead of 0ms snap, got %d differing pixels", diffs)
		}
		uiRequireText(t, tt, "下载 / 下载记录", "返回当前下载")

		// Window resize settles immediately without residual subview transition.
		if err := tt.Click("返回当前下载"); err != nil {
			t.Fatalf("click 返回当前下载: %v", err)
		}
		tt.SetSize(1040, 720)
		if s.downloadHistoryNav.dir != 0 || !s.downloadHistoryNav.fadeStarted.IsZero() {
			t.Fatalf("window resize did not cancel subview transition immediately: %+v", s.downloadHistoryNav)
		}
	})

	t.Run("cross_page_entry_from_library_avoids_subview_slide_and_focuses_back", func(t *testing.T) {
		s := newHistoryState(t)
		s.Page = "episodes"
		s.LibraryID = s.Subscriptions[0].ID
		tt := newTestUI(t, s.view, 1200, 820)
		tt.Advance(350 * time.Millisecond)

		s.enterPage("downloads")
		s.openDownloadHistory(false, false)
		tt.Frame()
		if !s.DownloadHistory || s.downloadHistoryNav.dir != 0 {
			t.Fatalf("cross-page entry should open history with dir=0, got history=%v nav=%+v", s.DownloadHistory, s.downloadHistoryNav)
		}
		if !tt.HasText("下载 / 下载记录") {
			t.Fatal("cross-page entry into history did not show topbar breadcrumb")
		}
		if !tt.Focused("返回当前下载") {
			t.Fatal("cross-page entry into history did not focus 返回当前下载")
		}
		// Clicking sidebar "下载" while on history smoothly navigates back to queue.
		s.enterPage("downloads")
		tt.Frame()
		if s.DownloadHistory || s.downloadHistoryNav.dir != -1 {
			t.Fatalf("sidebar 下载 click while in history should reverse-transition to queue, got history=%v nav=%+v", s.DownloadHistory, s.downloadHistoryNav)
		}
	})
}

func cloneRGBA(src *image.RGBA) *image.RGBA {
	if src == nil {
		return nil
	}
	dst := image.NewRGBA(src.Bounds())
	copy(dst.Pix, src.Pix)
	return dst
}

func TestUIDownloadFilterAndIndicatorContinuity(t *testing.T) {
	newFilterState := func(t *testing.T) *State {
		t.Helper()
		s := uiFixture(t, "downloads")
		s.ReduceEffects = false
		s.Downloads = []Download{
			{ID: "dl-active", AnimeID: s.Catalog[0].ID, Title: "下载中的剧集", Episode: "01", Progress: 0.45, DownSpeed: 2 * 1024 * 1024},
			{ID: "dl-paused", AnimeID: s.Catalog[0].ID, Title: "暂停中的剧集", Episode: "02", Progress: 0.30, Paused: true},
			{ID: "dl-stopped", AnimeID: s.Catalog[1].ID, Title: "已停止的剧集", Episode: "01", Progress: 0.15, Stopped: true},
		}
		return s
	}

	t.Run("download_filter_glides_slides_directionally_and_interrupts", func(t *testing.T) {
		s := newFilterState(t)
		s.DownloadScroll.Y = 140
		tt := newTestUI(t, s.view, 1280, 820)
		tt.Advance(350 * time.Millisecond)

		allRect := requireLayoutBound(t, tt, "全部", 1280, 820)
		dlRect := requireLayoutBound(t, tt, "下载中", 1280, 820)
		gap := horizontalGapBetween(allRect, dlRect)
		if gap.W < 2 || gap.H < 4 {
			t.Fatalf("unexpected download filter gap between %+v and %+v: %+v", allRect, dlRect, gap)
		}
		if rest := countColorNearPixels(tt.Image(), gap, lightPalette.segThumb, 24); rest != 0 {
			t.Fatalf("expected clean filter track gap at rest, got %d thumb pixels", rest)
		}

		listTop := dlRect.Y + dlRect.H + 8
		listArea := ui.Rect{X: sidebarWidth, Y: listTop, W: 1280 - sidebarWidth, H: 820 - listTop}

		// Click 下载中: capsule glides across gap and list slides from the right.
		if err := tt.Click("下载中"); err != nil {
			t.Fatalf("click 下载中: %v", err)
		}
		if s.DownloadFilter != downloadsDownloading || s.downloadFilterNav.dir != 1 || s.downloadFilterNav.keyboard {
			t.Fatalf("unexpected pointer filter nav: filter=%d nav=%+v", s.DownloadFilter, s.downloadFilterNav)
		}
		if s.DownloadScroll.Y != 0 {
			t.Fatalf("expected filter switch to reset scroll, got %v", s.DownloadScroll.Y)
		}
		tt.Advance(50 * time.Millisecond)
		midImg := cloneRGBA(tt.Image())
		if midThumb := countColorNearPixels(midImg, gap, lightPalette.segThumb, 30); midThumb < 4 {
			t.Fatalf("expected download filter capsule to cross gap mid-flight, got %d pixels", midThumb)
		}
		tt.Advance(320 * time.Millisecond)
		settledImg := cloneRGBA(tt.Image())
		if diffs := countDiffPixels(midImg, settledImg, listArea, 18); diffs < 150 {
			t.Fatalf("expected directional list transition between 50ms and settled frame, got only %d differing pixels", diffs)
		}
		uiRequireText(t, tt, "下载中的剧集")
		if tt.HasText("暂停中的剧集") {
			t.Fatal("paused task still shown under 下载中 filter")
		}

		// Mid-flight rapid interrupt: start forward to empty 失败, then reverse to 已暂停 before completion.
		if err := tt.Click("失败"); err != nil {
			t.Fatalf("click 失败: %v", err)
		}
		if s.DownloadFilter != downloadsFailed || s.downloadFilterNav.dir != 1 {
			t.Fatalf("expected forward switch to 失败, got filter=%d nav=%+v", s.DownloadFilter, s.downloadFilterNav)
		}
		tt.Advance(40 * time.Millisecond)
		if err := tt.Click("已暂停"); err != nil {
			t.Fatalf("interrupt with 已暂停: %v", err)
		}
		if s.DownloadFilter != downloadsPaused || s.downloadFilterNav.dir != -1 {
			t.Fatalf("expected mid-flight reverse switch to 已暂停, got filter=%d nav=%+v", s.DownloadFilter, s.downloadFilterNav)
		}
		tt.Advance(340 * time.Millisecond)
		uiRequireText(t, tt, "暂停中的剧集")
		if tt.HasText("下载中的剧集") || tt.HasText("这个筛选下没有下载") {
			t.Fatal("interrupted filter switch left stale content")
		}

		// Empty filter -> 查看全部下载 smoothly returns leftward to 全部.
		if err := tt.Click("失败"); err != nil {
			t.Fatalf("click 失败: %v", err)
		}
		tt.Advance(340 * time.Millisecond)
		uiRequireText(t, tt, "这个筛选下没有下载", "查看全部下载")
		if err := tt.Click("查看全部下载"); err != nil {
			t.Fatalf("click 查看全部下载: %v", err)
		}
		if s.DownloadFilter != downloadsAll || s.downloadFilterNav.dir != -1 {
			t.Fatalf("expected empty action to return leftward to 全部, got filter=%d nav=%+v", s.DownloadFilter, s.downloadFilterNav)
		}
		tt.Advance(340 * time.Millisecond)
		uiRequireText(t, tt, "下载中的剧集", "暂停中的剧集", "已停止的剧集")
	})

	t.Run("keyboard_speedups_for_download_filter_sidebar_and_season", func(t *testing.T) {
		// 1. Download filter keyboard navigation + screen reader.
		s := newFilterState(t)
		tt := ui.NewTester(s.view, 1280, 820)
		tt.UseScreenReader()
		tt.Advance(350 * time.Millisecond)

		allRect := requireLayoutBound(t, tt, "全部", 1280, 820)
		dlRect := requireLayoutBound(t, tt, "下载中", 1280, 820)
		gap := horizontalGapBetween(allRect, dlRect)

		focused := false
		for step := 0; step < 50; step++ {
			tt.Key(0, ui.KeyTab)
			if tt.Focused("全部") {
				focused = true
				break
			}
		}
		if !focused {
			t.Fatal("could not focus 全部 download filter via Tab")
		}
		tt.Key(0, ui.KeyRight)
		if s.DownloadFilter != downloadsDownloading || s.downloadFilterNav.dir != 1 || !s.downloadFilterNav.keyboard {
			t.Fatalf("expected keyboard Right Arrow to switch to 下载中 with keyboard=true, got filter=%d nav=%+v", s.DownloadFilter, s.downloadFilterNav)
		}
		tt.Advance(40 * time.Millisecond)
		if midThumb := countColorNearPixels(tt.Image(), gap, lightPalette.segThumb, 30); midThumb < 4 {
			t.Fatalf("expected keyboard download filter pill to glide across gap, got %d pixels", midThumb)
		}
		tt.Advance(220 * time.Millisecond)
		uiRequireText(t, tt, "下载中的剧集")
		if tt.HasText("暂停中的剧集") {
			t.Fatal("paused task still shown under keyboard-selected 下载中 filter")
		}
		tt.Key(0, ui.KeyLeft)
		if s.DownloadFilter != downloadsAll || s.downloadFilterNav.dir != -1 || !s.downloadFilterNav.keyboard {
			t.Fatalf("expected keyboard Left Arrow to return to 全部 with keyboard=true, got filter=%d nav=%+v", s.DownloadFilter, s.downloadFilterNav)
		}
		tt.Advance(220 * time.Millisecond)
		if err := tt.Click("已暂停"); err != nil {
			t.Fatalf("pointer click 已暂停 after keyboard nav: %v", err)
		}
		if s.DownloadFilter != downloadsPaused || s.downloadFilterNav.keyboard {
			t.Fatalf("expected pointer click on download filter to clear keyboard flag, got filter=%d nav=%+v", s.DownloadFilter, s.downloadFilterNav)
		}

		// 2. Sidebar keyboard navigation sets sidebarKeyboard=true, pointer click clears it.
		s2 := uiFixture(t, "browse")
		s2.ReduceEffects = false
		tt2 := ui.NewTester(s2.view, 1280, 820)
		tt2.Advance(350 * time.Millisecond)

		sidebarFocused := false
		for step := 0; step < 20; step++ {
			tt2.Key(0, ui.KeyTab)
			if tt2.Focused("浏览番剧") {
				sidebarFocused = true
				break
			}
		}
		if !sidebarFocused {
			t.Fatal("could not focus sidebar via Tab")
		}
		tt2.Key(0, ui.KeyDown)
		if s2.Page != "following" || !s2.sidebarKeyboard {
			t.Fatalf("expected sidebar KeyDown to navigate to following with sidebarKeyboard=true, got page=%q keyboard=%v", s2.Page, s2.sidebarKeyboard)
		}
		tt2.Advance(240 * time.Millisecond)
		if err := tt2.Click("下载"); err != nil {
			t.Fatalf("pointer click sidebar 下载: %v", err)
		}
		if s2.Page != "downloads" || s2.sidebarKeyboard {
			t.Fatalf("expected pointer click on sidebar to clear sidebarKeyboard, got page=%q keyboard=%v", s2.Page, s2.sidebarKeyboard)
		}

		// 3. Season segmented control & prev/next buttons track SeasonKeyboard.
		s3 := uiFixture(t, "browse")
		s3.ReduceEffects = false
		s3.Year, s3.Season = "2026", "春"
		tt3 := ui.NewTester(s3.view, 1280, 820)
		tt3.Advance(350 * time.Millisecond)

		springRect := requireLayoutBound(t, tt3, "春季", 1280, 820)
		summerRect := requireLayoutBound(t, tt3, "夏季", 1280, 820)
		seasonGap := horizontalGapBetween(springRect, summerRect)
		if seasonGap.W < 2 || seasonGap.H < 4 {
			t.Fatalf("unexpected season segment gap: %+v", seasonGap)
		}

		seasonFocused := false
		for step := 0; step < 40; step++ {
			tt3.Key(0, ui.KeyTab)
			if tt3.Focused("春季") {
				seasonFocused = true
				break
			}
		}
		if !seasonFocused {
			t.Fatal("could not focus 春季 segment via Tab")
		}
		tt3.Key(0, ui.KeyRight)
		if s3.Season != "夏" || s3.SeasonDirection != 1 || !s3.SeasonKeyboard {
			t.Fatalf("expected keyboard Right Arrow to switch to 夏 with SeasonKeyboard=true, got season=%q dir=%d keyboard=%v", s3.Season, s3.SeasonDirection, s3.SeasonKeyboard)
		}
		tt3.Advance(40 * time.Millisecond)
		if midThumb := countColorNearPixels(tt3.Image(), seasonGap, lightPalette.segThumb, 30); midThumb < 4 {
			t.Fatalf("expected keyboard season thumb to glide across gap, got %d pixels", midThumb)
		}
		tt3.Advance(220 * time.Millisecond)
		if err := tt3.Click("秋季"); err != nil {
			t.Fatalf("pointer click 秋季: %v", err)
		}
		if s3.Season != "秋" || s3.SeasonDirection != 1 || s3.SeasonKeyboard {
			t.Fatalf("expected pointer click on 秋季 to clear SeasonKeyboard, got season=%q dir=%d keyboard=%v", s3.Season, s3.SeasonDirection, s3.SeasonKeyboard)
		}
	})

	t.Run("reduced_motion_150ms_fade_dark_text200_and_resize_exempt", func(t *testing.T) {
		s := newFilterState(t)
		s.Appearance = appearanceDark
		tt := newTestUIWith(t, s.view, 920, 800, ui.TesterOptions{Dark: true, Preferences: ui.Preferences{ReduceMotion: true, TextScale: 2}})

		allRect := requireLayoutBound(t, tt, "全部", 920, 800)
		dlRect := requireLayoutBound(t, tt, "下载中", 920, 800)
		stoppedRect := requireLayoutBound(t, tt, "已停止", 920, 800)
		if stoppedRect.Y <= allRect.Y {
			t.Fatalf("expected wrapped download filters at 200%% text scale, got all=%+v stopped=%+v", allRect, stoppedRect)
		}
		gap := horizontalGapBetween(allRect, dlRect)
		listTop := stoppedRect.Y + stoppedRect.H + 8
		listArea := ui.Rect{X: sidebarWidth, Y: listTop, W: 920 - sidebarWidth, H: 800 - listTop}

		if err := tt.Click("已暂停"); err != nil {
			t.Fatalf("click 已暂停 under reduced motion: %v", err)
		}
		if s.DownloadFilter != downloadsPaused {
			t.Fatalf("reduced motion filter click left %d", s.DownloadFilter)
		}
		if s.downloadFilterNav.fadeStarted.IsZero() {
			t.Fatal("expected reduced motion filter switch to start 150ms in-place fade")
		}
		tt.Advance(50 * time.Millisecond)
		midFade := cloneRGBA(tt.Image())
		if gap.W >= 2 && gap.H >= 4 {
			if thumb := countColorNearPixels(midFade, gap, darkPalette.segThumb, 24); thumb != 0 {
				t.Fatalf("expected no horizontal pill glide under reduced motion, got %d thumb pixels", thumb)
			}
		}
		tt.Advance(140 * time.Millisecond)
		settledFade := cloneRGBA(tt.Image())
		if !s.downloadFilterNav.fadeStarted.IsZero() {
			t.Fatal("reduced motion 150ms filter fade did not settle after 190ms")
		}
		if diffs := countDiffPixels(midFade, settledFade, listArea, 18); diffs < 100 {
			t.Fatalf("expected reduced motion filter switch to fade over 150ms, got only %d differing pixels", diffs)
		}
		uiRequireText(t, tt, "暂停中的剧集")

		// Window resize cancels active filter transition cleanly without stale motion.
		if err := tt.Click("下载中"); err != nil {
			t.Fatalf("click 下载中: %v", err)
		}
		tt.SetSize(1120, 820)
		if s.downloadFilterNav.dir != 0 || !s.downloadFilterNav.fadeStarted.IsZero() {
			t.Fatalf("window resize did not cancel filter transition immediately: %+v", s.downloadFilterNav)
		}
	})
}

func TestUIRowActionMenuContinuity(t *testing.T) {
	newHistoryState := func(t *testing.T) (*State, string) {
		t.Helper()
		s := uiFixture(t, "downloads")
		s.ReduceEffects = false
		s.Downloads = s.Downloads[2:3]
		s.Downloads[0].Stopped = true
		s.Downloads[0].Progress = 1
		s.Downloads[0].Folder = filepath.Join(s.Dir, "Anime")
		return s, s.Downloads[0].ID
	}

	t.Run("download_history_stagger_sliding_highlight_danger_and_focus", func(t *testing.T) {
		s, id := newHistoryState(t)
		openedFolder := ""
		s.OpenFolder = func(folder string) { openedFolder = folder }
		tt := newTestUI(t, s.view, 1280, 820)
		tt.Advance(350 * time.Millisecond)

		uiClick(t, tt, "下载记录 1")
		triggerLabel := "下载记录操作 " + id
		if err := tt.Click(triggerLabel); err != nil {
			t.Fatalf("open history menu: %v", err)
		}

		item0 := requireLayoutBound(t, tt, "查看文件", 1280, 820)
		item1 := requireLayoutBound(t, tt, "播放", 1280, 820)
		lastItem := requireLayoutBound(t, tt, "删除或重新下载", 1280, 820)

		// At 40ms (before 50ms baseDelay) item 0 has not started revealing yet;
		// at 115ms item 0 is visibly fading in while item 3 (delay 125ms, danger errorInk) is still hidden.
		tt.Advance(40 * time.Millisecond)
		beforeStagger := cloneImage(tt.Image())
		tt.Advance(75 * time.Millisecond)
		midStagger := cloneImage(tt.Image())
		if item0Diff := countDiffPixels(beforeStagger, midStagger, item0, 20); item0Diff < 15 {
			t.Fatalf("expected first history menu item to fade in between 40ms and 115ms, got %d differing pixels", item0Diff)
		}
		if earlyLastDanger := countErrorTintPixels(midStagger, lastItem); earlyLastDanger != 0 {
			t.Fatalf("expected staggered danger item hidden at 115ms, got %d error-tinted pixels", earlyLastDanger)
		}

		// After stagger and popup enter settle, danger item renders clearly in errorInk.
		tt.Advance(280 * time.Millisecond)
		item0 = requireLayoutBound(t, tt, "查看文件", 1280, 820)
		item1 = requireLayoutBound(t, tt, "播放", 1280, 820)
		lastItem = requireLayoutBound(t, tt, "删除或重新下载", 1280, 820)
		if dangerPixels := countColorNearPixels(tt.Image(), lastItem, lightPalette.errorInk, 65); dangerPixels < 15 {
			t.Fatalf("expected danger menu item to use errorInk after stagger, got only %d matching pixels", dangerPixels)
		}

		// Keyboard stepping glides the shared highlight pill across the vertical gap between item 0 and item 1.
		tt.Key(0, ui.KeyDown)
		tt.Advance(240 * time.Millisecond)
		gap := verticalGapBetween(item0, item1)
		if gap.H < 2 || gap.W < 20 {
			t.Fatalf("unexpected vertical gap between history menu items: item0=%+v item1=%+v gap=%+v", item0, item1, gap)
		}
		if restHl := countColorNearPixels(tt.Image(), gap, lightPalette.chrome, 12); restHl != 0 {
			t.Fatalf("expected clean gap between menu items at rest, got %d chrome pixels", restHl)
		}
		tt.Key(0, ui.KeyDown)
		tt.Advance(40 * time.Millisecond)
		if midHl := countColorNearPixels(tt.Image(), gap, lightPalette.chrome, 14); midHl < 20 {
			t.Fatalf("expected sliding highlight pill to cross gap mid-flight, got %d chrome pixels in %+v", midHl, gap)
		}
		tt.Advance(240 * time.Millisecond)
		if settledHl := countColorNearPixels(tt.Image(), gap, lightPalette.chrome, 12); settledHl != 0 {
			t.Fatalf("residual highlight pixels in gap after settle: %d", settledHl)
		}

		// Escape closes the menu and hands focus back to the trigger button.
		tt.Key(0, ui.KeyEscape)
		tt.Advance(220 * time.Millisecond)
		if _, ok := tt.Find("删除或重新下载"); ok {
			t.Fatal("Escape did not close download history row menu")
		}
		if !tt.Focused(triggerLabel) {
			t.Fatalf("Escape did not restore focus to %q", triggerLabel)
		}

		// Keyboard open + mid-stagger Escape interrupt + reopen and invoke action.
		tt.Key(0, ui.KeyEnter)
		tt.Advance(60 * time.Millisecond)
		tt.Key(0, ui.KeyEscape)
		tt.Advance(180 * time.Millisecond)
		if _, ok := tt.Find("查看文件"); ok {
			t.Fatal("mid-stagger Escape did not close history menu")
		}
		uiClick(t, tt, triggerLabel)
		uiClick(t, tt, "打开文件夹")
		if openedFolder != s.Downloads[0].Folder {
			t.Fatalf("打开文件夹 opened %q, want %q", openedFolder, s.Downloads[0].Folder)
		}
	})

	t.Run("manual_tracker_menu_stagger_sliding_highlight_actions_and_lock", func(t *testing.T) {
		const (
			addr1 = "udp://manual-1.example:1337/announce"
			addr2 = "udp://manual-2.example:1337/announce"
		)
		s := uiFixture(t, "settings")
		s.ReduceEffects = false
		s.ExtraTrackers = addr1 + "\n" + addr2
		copied := ""
		s.CopyText = func(text string) { copied = text }
		s.openTrackerManager()
		tt := newTestUI(t, s.view, 1280, 820)
		tt.Advance(350 * time.Millisecond)

		trigger1 := "管理 " + addr1
		uiScrollTo(t, tt, trigger1)
		beforeOpen := cloneImage(tt.Image())
		if err := tt.Click(trigger1); err != nil {
			t.Fatalf("open manual tracker menu: %v", err)
		}
		editItem := requireLayoutBound(t, tt, "编辑", 1280, 820)
		copyItem := requireLayoutBound(t, tt, "复制地址", 1280, 820)
		delItem := requireLayoutBound(t, tt, "删除", 1280, 820)

		// At 40ms item 0 has not started revealing; at 95ms item 0 is fading in while item 2 (delay 100ms, danger errorInk) is still hidden.
		tt.Advance(40 * time.Millisecond)
		beforeStagger := cloneImage(tt.Image())
		tt.Advance(55 * time.Millisecond)
		midStagger := cloneImage(tt.Image())
		if editDiff := countDiffPixels(beforeStagger, midStagger, editItem, 20); editDiff < 10 {
			t.Fatalf("expected first manual tracker menu item to fade in between 40ms and 95ms, got %d differing pixels", editDiff)
		}
		if earlyDelDanger := countErrorTintPixels(midStagger, delItem); earlyDelDanger > countErrorTintPixels(beforeOpen, delItem) {
			t.Fatalf("expected staggered danger delete item hidden at 95ms, got %d error-tinted pixels (beforeOpen=%d)", earlyDelDanger, countErrorTintPixels(beforeOpen, delItem))
		}

		tt.Advance(260 * time.Millisecond)
		editItem = requireLayoutBound(t, tt, "编辑", 1280, 820)
		copyItem = requireLayoutBound(t, tt, "复制地址", 1280, 820)
		delItem = requireLayoutBound(t, tt, "删除", 1280, 820)
		if dangerPixels := countColorNearPixels(tt.Image(), delItem, lightPalette.errorInk, 65); dangerPixels < 10 {
			t.Fatalf("expected manual tracker delete item to use errorInk, got only %d pixels", dangerPixels)
		}

		// Sliding highlight pill glides across gap between 编辑 and 复制地址.
		tt.Key(0, ui.KeyDown)
		tt.Advance(240 * time.Millisecond)
		gap := verticalGapBetween(editItem, copyItem)
		if gap.H < 2 || gap.W < 20 {
			t.Fatalf("unexpected manual tracker menu gap: edit=%+v copy=%+v gap=%+v", editItem, copyItem, gap)
		}
		if restHl := countColorNearPixels(tt.Image(), gap, lightPalette.chrome, 12); restHl != 0 {
			t.Fatalf("expected clean gap at rest, got %d chrome pixels", restHl)
		}
		tt.Key(0, ui.KeyDown)
		tt.Advance(40 * time.Millisecond)
		if midHl := countColorNearPixels(tt.Image(), gap, lightPalette.chrome, 14); midHl < 20 {
			t.Fatalf("expected sliding highlight pill in manual tracker menu, got %d chrome pixels", midHl)
		}
		tt.Advance(240 * time.Millisecond)

		// Escape closes menu and restores focus to trigger inside the modal dialog.
		tt.Key(0, ui.KeyEscape)
		tt.Advance(220 * time.Millisecond)
		if _, ok := tt.Find("复制地址"); ok {
			t.Fatal("Escape did not close manual tracker menu")
		}
		if !tt.Focused(trigger1) {
			t.Fatalf("Escape did not restore focus to %q", trigger1)
		}

		// Outside click on non-focusable dialog chrome closes the menu cleanly.
		uiClick(t, tt, trigger1)
		headingRect := requireLayoutBound(t, tt, "手动添加的地址", 1280, 820)
		tt.ClickAt(headingRect.X+10, headingRect.Y+10)
		tt.Advance(200 * time.Millisecond)
		if _, ok := tt.Find("复制地址"); ok {
			t.Fatal("outside click did not close manual tracker menu")
		}

		// Outside click on another focusable control closes the menu without stealing focus back to its trigger.
		trigger2 := "管理 " + addr2
		uiClick(t, tt, trigger2)
		uiClick(t, tt, trigger1)
		tt.Advance(200 * time.Millisecond)
		if tt.Focused(trigger2) {
			t.Fatal("outside click on another control should not snap focus back to dismissed trigger")
		}
		tt.Key(0, ui.KeyEscape)
		tt.Advance(220 * time.Millisecond)

		// Copy address action works.
		uiClick(t, tt, trigger1)
		uiClick(t, tt, "复制地址")
		if copied != addr1 || s.trackerManager.message != "已复制地址。" {
			t.Fatalf("copy action failed: copied=%q msg=%q", copied, s.trackerManager.message)
		}

		// Edit action enters inline editor and locks other menus; cancel restores rows.
		uiClick(t, tt, trigger1)
		uiClick(t, tt, "编辑")
		uiRequireText(t, tt, "确认编辑")
		uiClick(t, tt, "取消编辑")
		uiRequireText(t, tt, addr1, addr2)

		// Delete action removes addr1 cleanly without leaving addr2's menu open.
		uiClick(t, tt, trigger1)
		uiClick(t, tt, "删除")
		if len(s.trackerManager.manual) != 1 || s.trackerManager.manual[0] != addr2 {
			t.Fatalf("delete did not remove addr1 cleanly: %v", s.trackerManager.manual)
		}
		if _, ok := tt.Find("复制地址"); ok {
			t.Fatal("deleting first row left a menu open on the next row")
		}
	})

	t.Run("dark_text200_reduced_motion_fade_and_resize_exempt", func(t *testing.T) {
		s, id := newHistoryState(t)
		s.Appearance = appearanceDark
		tt := newTestUIWith(t, s.view, 1080, 840, ui.TesterOptions{Dark: true, Preferences: ui.Preferences{ReduceMotion: true, TextScale: 2}})

		uiClick(t, tt, "下载记录 1")
		triggerLabel := "下载记录操作 " + id
		if err := tt.Click(triggerLabel); err != nil {
			t.Fatalf("open history menu under reduced motion: %v", err)
		}
		item0 := requireLayoutBound(t, tt, "查看文件", 1080, 840)
		item1 := requireLayoutBound(t, tt, "播放", 1080, 840)
		lastItem := requireLayoutBound(t, tt, "删除或重新下载", 1080, 840)
		menuArea := ui.Rect{X: item0.X, Y: item0.Y, W: item0.W, H: (lastItem.Y + lastItem.H) - item0.Y}

		// Under reduced motion, panel fades in smoothly over 150ms without stagger delay or highlight glide.
		tt.Advance(45 * time.Millisecond)
		tt.Frame()
		midFade := cloneImage(tt.Image())
		tt.Advance(150 * time.Millisecond)
		settledFade := cloneImage(tt.Image())
		if diffs := countDiffPixels(midFade, settledFade, menuArea, 16); diffs < 80 {
			t.Fatalf("expected reduced-motion 150ms menu fade, got only %d differing pixels", diffs)
		}

		// Highlight jumps cleanly without gliding across the vertical gap under reduced motion.
		tt.Key(0, ui.KeyDown)
		gap := verticalGapBetween(item0, item1)
		tt.Key(0, ui.KeyDown)
		tt.Advance(40 * time.Millisecond)
		if gap.H >= 2 && gap.W >= 10 {
			if midHl := countColorNearPixels(tt.Image(), gap, darkPalette.chrome, 12); midHl != 0 {
				t.Fatalf("expected no highlight glide under reduced motion, got %d chrome pixels", midHl)
			}
		}

		// Window resize while open settles cleanly without errors and Escape still restores focus.
		tt.SetSize(1240, 860)
		tt.Key(0, ui.KeyEscape)
		if _, ok := tt.Find("删除或重新下载"); ok {
			t.Fatal("Escape did not close reduced-motion menu after resize")
		}
		if !tt.Focused(triggerLabel) {
			t.Fatalf("Escape did not restore focus to %q under reduced motion", triggerLabel)
		}
	})
}

func countErrorTintPixels(img *image.RGBA, rect ui.Rect) int {
	bounds := image.Rect(int(rect.X), int(rect.Y), int(rect.X+rect.W), int(rect.Y+rect.H)).Intersect(img.Bounds())
	matches := 0
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			got := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
			if int(got.R)-int(got.G) >= 18 && int(got.R)-int(got.B) >= 12 && int(got.G)-int(got.B) <= 10 {
				matches++
			}
		}
	}
	return matches
}

func TestUIDetailStepReorderAndWordPanelContinuity(t *testing.T) {
	newFocusedDetailState := func(t *testing.T) *State {
		t.Helper()
		s := uiFixture(t, "detail")
		s.ReduceEffects = false
		s.VersionSetup = true
		s.Editing = false
		s.Backfill = false
		s.ViewResources = false
		s.ChoosingGroup = false
		s.TitleSetup = false
		s.TitleManualInput = false
		s.TitleTemplateID = ""
		s.Groups = []string{"北宇治字幕组", "喵萌奶茶屋", "幻樱字幕组"}
		s.GroupIDs = []string{"g-kitauji", "g-nekomoe", "g-huanying"}
		s.GroupCounts = []int{6, 6, 6}
		s.Group = 0
		s.VersionLanguage = core.SubtitleUnknown
		s.VersionPriority = preferQuality
		s.ResourceList = []Resource{
			{
				ID:        "res-2160-01",
				Title:     "[北宇治字幕组] 星海旅记 - 01 [2160p][HEVC][MKV][简日内嵌]",
				Episode:   "01",
				Published: "2026-04-08 22:00",
				Bytes:     950 * 1000 * 1000,
			},
			{
				ID:        "res-2160-02",
				Title:     "[北宇治字幕组] 星海旅记 - 02 [2160p][HEVC][MKV][简日内嵌]",
				Episode:   "02",
				Published: "2026-04-15 22:00",
				Bytes:     960 * 1000 * 1000,
			},
			{
				ID:        "res-1080-01",
				Title:     "[北宇治字幕组] 星海旅记 - 01 [1080p][AVC][MP4][简日内嵌]",
				Episode:   "01",
				Published: "2026-04-08 22:05",
				Bytes:     450 * 1000 * 1000,
			},
			{
				ID:        "res-1080-02",
				Title:     "[北宇治字幕组] 星海旅记 - 02 [1080p][AVC][MP4][简日内嵌]",
				Episode:   "02",
				Published: "2026-04-15 22:05",
				Bytes:     440 * 1000 * 1000,
			},
			{
				ID:        "res-720-01",
				Title:     "[北宇治字幕组] 星海旅记 - 01 [720p][HEVC][MKV][简日内嵌]",
				Episode:   "01",
				Published: "2026-04-08 22:10",
				Bytes:     180 * 1000 * 1000,
			},
			{
				ID:        "res-720-02",
				Title:     "[北宇治字幕组] 星海旅记 - 02 [720p][HEVC][MKV][简日内嵌]",
				Episode:   "02",
				Published: "2026-04-15 22:10",
				Bytes:     175 * 1000 * 1000,
			},
		}
		s.setupVersions()
		return s
	}

	clickNow := func(t *testing.T, tt *ui.Tester, label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatalf("click %q: %v; texts=%q", label, err, tt.Texts())
		}
	}

	t.Run("step_navigation_directional_interrupt_and_focus_handoff", func(t *testing.T) {
		s := newFocusedDetailState(t)
		s.versionOptionsOpen = true
		tt := newTestUI(t, s.view, 1280, 900)

		if s.detailStepNav.lastStep != detailStepVersionCard || s.detailStepNav.dir != 0 {
			t.Fatalf("initial detail step nav = %+v, want version-card with dir 0", s.detailStepNav)
		}

		// Forward to group picker: dir +1, smooth directional transition, focus on group search.
		clickNow(t, tt, "更换")
		if s.detailStepNav.lastStep != detailStepGroupPicker || s.detailStepNav.dir != 1 {
			t.Fatalf("after clicking 更换: nav = %+v, want group-picker dir=+1", s.detailStepNav)
		}
		if !tt.Focused("搜索字幕组") {
			t.Fatalf("entering group picker did not move focus to 搜索字幕组")
		}
		tt.Advance(45 * time.Millisecond)
		midOpen := cloneImage(tt.Image())
		tt.Advance(320 * time.Millisecond)
		settledOpen := cloneImage(tt.Image())
		searchRect := requireLayoutBound(t, tt, "搜索字幕组", 1280, 900)
		stepArea := ui.Rect{X: searchRect.X - 24, Y: searchRect.Y - 40, W: searchRect.W + 48, H: 360}
		if diffs := countDiffPixels(midOpen, settledOpen, stepArea, 18); diffs < 120 {
			t.Fatalf("expected directional enter transition into group picker, got only %d diff pixels", diffs)
		}

		// Group picker search smoothly reorders matching row into the first slot.
		kitaujiBefore := requireLayoutBound(t, tt, "选择字幕组 北宇治字幕组", 1280, 900)
		huanyingBefore := requireLayoutBound(t, tt, "选择字幕组 幻樱字幕组", 1280, 900)
		if huanyingBefore.Y <= kitaujiBefore.Y+20 {
			t.Fatalf("expected 幻樱字幕组 below 北宇治字幕组 before search: %v vs %v", huanyingBefore, kitaujiBefore)
		}
		tt.Type("幻樱")
		tt.Frame()
		tt.Advance(55 * time.Millisecond)
		midSearch := cloneImage(tt.Image())
		tt.Advance(320 * time.Millisecond)
		settledSearch := cloneImage(tt.Image())
		searchSlideArea := ui.Rect{
			X: kitaujiBefore.X,
			Y: kitaujiBefore.Y,
			W: kitaujiBefore.W,
			H: (huanyingBefore.Y + huanyingBefore.H) - kitaujiBefore.Y,
		}
		if diffs := countDiffPixels(midSearch, settledSearch, searchSlideArea, 18); diffs < 100 {
			hyMid, _ := tt.Find("选择字幕组 幻樱字幕组")
			t.Fatalf("expected smooth row reorder in group picker search, got only %d diff pixels (search=%q hyBefore=%+v hyNow=%+v)", diffs, s.GroupSearch, huanyingBefore, hyMid)
		}
		uiClick(t, tt, "清空搜索")
		tt.Advance(320 * time.Millisecond)

		// Return from group picker: dir -1, focus restores to 更换, then interrupt mid-flight to title setup.
		clickNow(t, tt, "返回")
		if s.detailStepNav.lastStep != detailStepVersionCard || s.detailStepNav.dir != -1 {
			t.Fatalf("after clicking 返回: nav = %+v, want version-card dir=-1", s.detailStepNav)
		}
		if !tt.Focused("更换") {
			t.Fatalf("returning from group picker did not restore focus to 更换")
		}
		tt.Advance(60 * time.Millisecond)

		// Mid-flight interrupt into original-title sample picker.
		clickNow(t, tt, "都不是想要的？按原标题自选")
		if s.detailStepNav.lastStep != detailStepTitleSample || s.detailStepNav.dir != 1 {
			t.Fatalf("interrupting into title sample picker: nav = %+v, want title-sample dir=+1", s.detailStepNav)
		}
		firstSample := "选择模板 " + s.titleSamples()[0].Title
		if !tt.Focused(firstSample) {
			t.Fatalf("entering title sample picker did not focus first sample %q", firstSample)
		}
		tt.Advance(320 * time.Millisecond)

		// Pick a sample -> step 2 rule card (dir +1, focus on 重选一条).
		clickNow(t, tt, firstSample)
		if s.detailStepNav.lastStep != detailStepTitleRule || s.detailStepNav.dir != 1 {
			t.Fatalf("picking sample: nav = %+v, want title-rule dir=+1", s.detailStepNav)
		}
		if !tt.Focused("重选一条") {
			t.Fatalf("entering title rule card from sample did not focus 重选一条")
		}
		tt.Advance(45 * time.Millisecond)
		midRule := cloneImage(tt.Image())
		tt.Advance(320 * time.Millisecond)
		settledRule := cloneImage(tt.Image())
		repickRect := requireLayoutBound(t, tt, "重选一条", 1280, 900)
		ruleArea := ui.Rect{X: repickRect.X - 420, Y: repickRect.Y - 12, W: 520, H: 240}
		if diffs := countDiffPixels(midRule, settledRule, ruleArea, 18); diffs < 80 {
			t.Fatalf("expected directional transition into title rule card, got only %d diff pixels", diffs)
		}

		// Repick sample -> back to step 1 (dir -1, focus on first sample).
		clickNow(t, tt, "重选一条")
		if s.detailStepNav.lastStep != detailStepTitleSample || s.detailStepNav.dir != -1 {
			t.Fatalf("repicking sample: nav = %+v, want title-sample dir=-1", s.detailStepNav)
		}
		if !tt.Focused(firstSample) {
			t.Fatalf("returning to sample picker did not focus first sample %q", firstSample)
		}
		tt.Advance(320 * time.Millisecond)

		// Manual keyword entry -> step 2 rule card (dir +1, focus on 标题关键词).
		clickNow(t, tt, "没有想要的？手动输入关键词 ›")
		if s.detailStepNav.lastStep != detailStepTitleRule || s.detailStepNav.dir != 1 {
			t.Fatalf("manual keyword entry: nav = %+v, want title-rule dir=+1", s.detailStepNav)
		}
		if !tt.Focused("标题关键词") {
			t.Fatalf("entering manual title setup did not focus 标题关键词")
		}
		tt.Advance(320 * time.Millisecond)

		// Back to version recommendation (dir -1, focus restored to 都不是想要的？按原标题自选).
		clickNow(t, tt, "← 返回版本推荐")
		if s.detailStepNav.lastStep != detailStepVersionCard || s.detailStepNav.dir != -1 {
			t.Fatalf("returning to version card: nav = %+v, want version-card dir=-1", s.detailStepNav)
		}
		if !tt.Focused("都不是想要的？按原标题自选") {
			t.Fatalf("returning to version card did not restore focus to 都不是想要的？按原标题自选")
		}
		tt.Advance(320 * time.Millisecond)

		// Keyboard activation sets keyboard=true for faster 200ms motion.
		for steps := 0; steps < 25 && !tt.Focused("更换"); steps++ {
			tt.Key(0, ui.KeyTab)
		}
		if !tt.Focused("更换") {
			t.Fatalf("could not Tab to 更换 button")
		}
		tt.Key(0, ui.KeyEnter)
		if !s.detailStepNav.keyboard || s.detailStepNav.lastStep != detailStepGroupPicker || !tt.Focused("搜索字幕组") {
			t.Fatalf("keyboard group-picker activation = %+v, focused=%v", s.detailStepNav, tt.Focused("搜索字幕组"))
		}
	})

	t.Run("version_reorder_and_rule_chips_position_continuity", func(t *testing.T) {
		s := newFocusedDetailState(t)
		s.versionOptionsOpen = true
		tt := newTestUI(t, s.view, 1280, 900)

		labelFor := func(opt versionOption, rec bool) string {
			lbl := versionLabel(opt.ReleaseVersion) + " · " + versionMetricsLabel(opt, false)
			if rec {
				lbl = "推荐 · " + lbl
			}
			return lbl
		}
		label2160 := labelFor(s.Versions[0], true)
		label1080 := labelFor(s.Versions[1], false)
		row0Before := requireLayoutBound(t, tt, label2160, 1280, 900)
		row1Before := requireLayoutBound(t, tt, label1080, 1280, 900)
		if row1Before.Y <= row0Before.Y+row0Before.H {
			t.Fatalf("expected 2160p row above 1080p row: %v vs %v", row0Before, row1Before)
		}
		gap := verticalGapBetween(row0Before, row1Before)
		if gap.H < 4 || gap.W < 80 {
			t.Fatalf("unexpected gap between version rows: %+v", gap)
		}

		// Switch priority from 画质 to 兼容性 so 1080p MP4 and 2160p MKV swap positions.
		clickNow(t, tt, "兼容性")
		tt.Advance(60 * time.Millisecond)
		midSwap := cloneImage(tt.Image())
		tt.Advance(320 * time.Millisecond)
		settledSwap := cloneImage(tt.Image())

		// At rest the gap between row 0 and row 1 is empty canvas; mid-flight the gliding rows cross it.
		if gapDiffs := countDiffPixels(midSwap, settledSwap, gap, 10); gapDiffs < 80 {
			r0After, _ := tt.Find(labelFor(s.Versions[0], true))
			r1After, _ := tt.Find(labelFor(s.Versions[1], false))
			t.Fatalf("expected version rows to glide physically across the row gap on reorder, got only %d diff pixels in gap %+v (priority=%v v0=%dp v1=%dp r0=%+v r1=%+v wholeDiffs=%d)", gapDiffs, gap, s.VersionPriority, s.Versions[0].Height, s.Versions[1].Height, r0After, r1After, countDiffPixels(midSwap, settledSwap, ui.Rect{X: 0, Y: 0, W: 1280, H: 900}, 10))
		}

		// Rule chips in focusedTitleRuleCard smoothly glide left when an earlier chip is removed.
		s.switchVersionMode(true)
		s.TitleManualInput = true
		s.Rule = Rule{All: []string{"1080p", "简日内嵌", "MP4"}}
		tt.Frame()
		tt.Advance(320 * time.Millisecond)

		chip0 := requireLayoutBound(t, tt, "只要 1080p ×", 1280, 900)
		chip1 := requireLayoutBound(t, tt, "只要 简日内嵌 ×", 1280, 900)
		chip2 := requireLayoutBound(t, tt, "只要 MP4 ×", 1280, 900)
		chipStrip := ui.Rect{
			X: chip0.X,
			Y: chip0.Y,
			W: (chip2.X + chip2.W) - chip0.X,
			H: max(chip0.H, chip1.H),
		}
		clickNow(t, tt, "只要 1080p ×")
		tt.Advance(60 * time.Millisecond)
		midChip := cloneImage(tt.Image())
		tt.Advance(320 * time.Millisecond)
		settledChip := cloneImage(tt.Image())
		if chipDiffs := countDiffPixels(midChip, settledChip, chipStrip, 16); chipDiffs < 80 {
			t.Fatalf("expected remaining rule chips to glide into place on removal, got only %d diff pixels", chipDiffs)
		}
	})

	t.Run("original_title_word_panel_collapse_continuity", func(t *testing.T) {
		s := newFocusedDetailState(t)
		s.switchVersionMode(true)
		s.pickTitleSample(s.ResourceList[2]) // 1080p AVC MP4
		s.TitleManualInput = true
		tt := newTestUI(t, s.view, 1280, 900)
		tt.Advance(320 * time.Millisecond)

		wordBtn := requireLayoutBound(t, tt, "查看标题词「1080p」", 1280, 900)
		clickNow(t, tt, "查看标题词「1080p」")
		tt.Advance(45 * time.Millisecond)
		midExpand := cloneImage(tt.Image())
		tt.Advance(320 * time.Millisecond)
		settledExpand := cloneImage(tt.Image())
		panelBound := requireLayoutBound(t, tt, "包含「1080p」 · 剩 2 条", 1280, 900)
		panelArea := ui.Rect{
			X: wordBtn.X - 40,
			Y: wordBtn.Y + wordBtn.H,
			W: 520,
			H: (panelBound.Y + panelBound.H + 36) - (wordBtn.Y + wordBtn.H),
		}
		if expandDiffs := countDiffPixels(midExpand, settledExpand, panelArea, 16); expandDiffs < 100 {
			t.Fatalf("expected smooth collapse expand for originalTitle word panel, got only %d diff pixels", expandDiffs)
		}

		// Closing the word panel plays a smooth collapse exit.
		clickNow(t, tt, "查看标题词「1080p」")
		tt.Advance(50 * time.Millisecond)
		midCollapse := cloneImage(tt.Image())
		tt.Advance(250 * time.Millisecond)
		settledCollapse := cloneImage(tt.Image())
		if collapseDiffs := countDiffPixels(midCollapse, settledCollapse, panelArea, 16); collapseDiffs < 80 {
			t.Fatalf("expected smooth collapse exit for originalTitle word panel, got only %d diff pixels (activeWord=%q activeRow=%q wholeDiffs=%d)", collapseDiffs, s.ActiveTitleWord, s.ActiveTitleRow, countDiffPixels(midCollapse, settledCollapse, ui.Rect{X: 0, Y: 0, W: 1280, H: 900}, 16))
		}
	})

	t.Run("dark_text200_reduced_motion_fade_and_resize_exempt", func(t *testing.T) {
		s := newFocusedDetailState(t)
		s.Appearance = appearanceDark
		tt := newTestUIWith(t, s.view, 1120, 860, ui.TesterOptions{Dark: true, Preferences: ui.Preferences{ReduceMotion: true, TextScale: 2}})

		// Step switch under reduced motion: 150ms fade in place, zero horizontal displacement, focus handoff preserved.
		clickNow(t, tt, "更换")
		if !tt.Focused("搜索字幕组") {
			t.Fatalf("reduced-motion group picker did not focus 搜索字幕组")
		}
		tt.Advance(45 * time.Millisecond)
		midRect := requireLayoutBound(t, tt, "搜索字幕组", 1120, 860)
		midFade := cloneImage(tt.Image())
		tt.Advance(160 * time.Millisecond)
		settledRect := requireLayoutBound(t, tt, "搜索字幕组", 1120, 860)
		settledFade := cloneImage(tt.Image())
		if midRect != settledRect {
			t.Fatalf("reduced-motion step transition shifted bounds: mid=%+v settled=%+v", midRect, settledRect)
		}
		if diffs := countDiffPixels(midFade, settledFade, settledRect, 14); diffs < 60 {
			t.Fatalf("expected 150ms reduced-motion fade on detail step switch, got only %d diff pixels", diffs)
		}

		// Reduced-motion originalTitle word panel fades in over 150ms without displacement.
		s.ChoosingGroup = false
		s.switchVersionMode(true)
		s.pickTitleSample(s.ResourceList[2])
		s.TitleManualInput = true
		tt.Frame()
		tt.Advance(200 * time.Millisecond)

		clickNow(t, tt, "查看标题词「1080p」")
		tt.Advance(45 * time.Millisecond)
		wordMidRect := requireLayoutBound(t, tt, "包含「1080p」 · 剩 2 条", 1120, 860)
		wordMid := cloneImage(tt.Image())
		tt.Advance(160 * time.Millisecond)
		wordSettledRect := requireLayoutBound(t, tt, "包含「1080p」 · 剩 2 条", 1120, 860)
		wordSettled := cloneImage(tt.Image())
		if wordMidRect != wordSettledRect {
			t.Fatalf("reduced-motion word panel shifted bounds: mid=%+v settled=%+v", wordMidRect, wordSettledRect)
		}
		if diffs := countDiffPixels(wordMid, wordSettled, wordSettledRect, 12); diffs < 40 {
			t.Fatalf("expected 150ms reduced-motion fade on word panel, got only %d diff pixels", diffs)
		}

		// Window resize settles active step transition immediately.
		clickNow(t, tt, "更换")
		tt.SetSize(1280, 900)
		if s.detailStepNav.dir != 0 || !s.detailStepNav.fadeStarted.IsZero() {
			t.Fatalf("window resize did not clear active detail step motion: %+v", s.detailStepNav)
		}
	})
}

func nonBackgroundCenterY(img image.Image, rect ui.Rect, bg ui.Color) (float64, int) {
	b := img.Bounds()
	minX := max(b.Min.X, int(math.Floor(float64(rect.X))))
	maxX := min(b.Max.X, int(math.Ceil(float64(rect.X+rect.W))))
	minY := max(b.Min.Y, int(math.Floor(float64(rect.Y))))
	maxY := min(b.Max.Y, int(math.Ceil(float64(rect.Y+rect.H))))
	var sumY float64
	var count int
	for y := minY; y < maxY; y++ {
		for x := minX; x < maxX; x++ {
			c := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
			dr := math.Abs(float64(c.R) - float64(bg.R))
			dg := math.Abs(float64(c.G) - float64(bg.G))
			db := math.Abs(float64(c.B) - float64(bg.B))
			if dr+dg+db > 14 {
				sumY += float64(y)
				count++
			}
		}
	}
	if count == 0 {
		return 0, 0
	}
	return sumY / float64(count), count
}

func TestUITopbarScrollTitleCollapseContinuity(t *testing.T) {
	t.Run("settings_scroll_tracking_and_continuous_title_collapse", func(t *testing.T) {
		s := uiFixture(t, "settings")
		s.ReduceEffects = false
		tt := newTestUI(t, s.view, 1200, 760)

		topbarBand := ui.Rect{X: sidebarWidth, Y: 0, W: 320, H: topbarHeight}
		restImg := cloneImage(tt.Image())
		if ink := countNonBackgroundPixels(restImg, topbarBand, lightPalette.canvas); ink != 0 {
			t.Fatalf("settings topbar should be empty at scroll top, got %d ink pixels", ink)
		}

		// Real mouse wheel scroll must update SettingsScroll via TrackScroll.
		tt.Wheel(600, 400, 0, 120)
		tt.Advance(250 * time.Millisecond)
		if s.SettingsScroll.Y <= 0 {
			t.Fatalf("settings scroll did not track wheel input: SettingsScroll=%+v", s.SettingsScroll)
		}
		if s.topbarScrollY() != s.SettingsScroll.Y {
			t.Fatalf("topbarScrollY() = %v, want SettingsScroll.Y %v", s.topbarScrollY(), s.SettingsScroll.Y)
		}

		// Sample after the title has crossed the seam and before it settles.
		s.SettingsScroll.Y = 52
		tt.Frame()
		midImg := cloneImage(tt.Image())
		midCenterY, midInk := nonBackgroundCenterY(midImg, topbarBand, lightPalette.canvas)
		if midInk < 20 {
			t.Fatalf("expected visible mid-collapse topbar title on settings, got only %d ink pixels", midInk)
		}

		// A larger scroll offset reaches the original compact title position.
		s.SettingsScroll.Y = 100
		tt.Frame()
		settledImg := cloneImage(tt.Image())
		settledCenterY, settledInk := nonBackgroundCenterY(settledImg, topbarBand, lightPalette.canvas)
		if settledInk < 30 {
			t.Fatalf("expected settled topbar title on settings, got only %d ink pixels", settledInk)
		}
		if diffs := countDiffPixels(midImg, settledImg, topbarBand, 12); diffs < 25 {
			t.Fatalf("expected continuous topbar title transition between mid and settled scroll, got only %d diff pixels", diffs)
		}
		if midCenterY <= settledCenterY+1.0 {
			t.Fatalf("expected normal-motion topbar title to rise from lower Y into place: midCenterY=%.2f settledCenterY=%.2f", midCenterY, settledCenterY)
		}

		// Returning to top clears the collapsed topbar title again.
		s.SettingsScroll.Y = 0
		tt.Frame()
		backImg := cloneImage(tt.Image())
		if ink := countNonBackgroundPixels(backImg, topbarBand, lightPalette.canvas); ink != 0 {
			t.Fatalf("settings topbar still showed %d ink pixels after returning to top", ink)
		}
	})

	t.Run("detail_and_episodes_scroll_tracking_breadcrumb_suffix_and_reset", func(t *testing.T) {
		s := uiFixture(t, "detail")
		s.ReduceEffects = false
		s.VersionSetup = true
		s.ChoosingGroup = false
		s.versionOptionsOpen = true
		s.ShowAllVersions = true
		s.ShowEpisodeDetails = true
		for i := 1; i <= 12; i++ {
			s.ResourceList = append(s.ResourceList, Resource{
				ID:        fmt.Sprintf("res-scroll-%02d", i),
				Title:     fmt.Sprintf("[北宇治字幕组] 滚动测试 - %02d [1080p][AVC][MP4][简日内嵌]", i),
				Episode:   fmt.Sprintf("%02d", i),
				Published: "2026-04-01",
				Bytes:     420 * 1000 * 1000,
			})
		}
		s.setupVersions()
		tt := newTestUI(t, s.view, 1200, 560)

		crumbRect := requireLayoutBound(t, tt, "浏览番剧 / 开始追番", 1200, 560)
		suffixBand := ui.Rect{
			X: crumbRect.X + crumbRect.W + 2,
			Y: 0,
			W: 420,
			H: topbarHeight,
		}
		topImg := cloneImage(tt.Image())
		if ink := countNonBackgroundPixels(topImg, suffixBand, lightPalette.canvas); ink != 0 {
			t.Fatalf("detail topbar should not show anime suffix at scroll top, got %d ink pixels", ink)
		}

		// Real wheel scroll in focusedDetail updates ResourceScroll and topbarScrollY.
		tt.Wheel(600, 320, 0, 140)
		tt.Advance(250 * time.Millisecond)
		if s.ResourceScroll.Y <= 0 || s.topbarScrollY() != s.ResourceScroll.Y {
			t.Fatalf("detail scroll not tracked: ResourceScroll=%+v topbarScrollY=%v", s.ResourceScroll, s.topbarScrollY())
		}

		s.ResourceScroll.Y = 78 // mid-collapse (progress = 0.5)
		tt.Frame()
		midImg := cloneImage(tt.Image())
		midCenterY, midInk := nonBackgroundCenterY(midImg, suffixBand, lightPalette.canvas)
		if midInk < 20 {
			t.Fatalf("expected mid-collapse anime title suffix in detail topbar, got %d ink pixels", midInk)
		}

		s.ResourceScroll.Y = 140 // settled (progress = 1.0)
		tt.Frame()
		uiRequireText(t, tt, "浏览番剧 / 开始追番")
		settledImg := cloneImage(tt.Image())
		settledCenterY, settledInk := nonBackgroundCenterY(settledImg, suffixBand, lightPalette.canvas)
		if settledInk < 40 {
			t.Fatalf("expected settled anime title suffix in detail topbar, got %d ink pixels", settledInk)
		}
		if diffs := countDiffPixels(midImg, settledImg, suffixBand, 12); diffs < 25 {
			t.Fatalf("expected continuous detail topbar suffix reveal, got only %d diff pixels", diffs)
		}
		if midCenterY <= settledCenterY+1.0 {
			t.Fatalf("expected normal-motion detail suffix to rise into topbar: midCenterY=%.2f settledCenterY=%.2f", midCenterY, settledCenterY)
		}

		// Episodes page tracks EpisodesScroll and reveals anime suffix at enlarged text scale.
		es := uiFixture(t, "episodes")
		es.ReduceEffects = false
		sub := es.Subscriptions[0]
		es.LibraryID = sub.ID
		es.Downloads = nil
		for i := 1; i <= 10; i++ {
			es.Downloads = append(es.Downloads, Download{
				ID:       fmt.Sprintf("ep-%02d", i),
				AnimeID:  sub.AnimeID,
				Title:    fmt.Sprintf("剧集测试 %02d", i),
				Episode:  fmt.Sprintf("第 %d 集", i),
				Folder:   es.Root,
				Progress: 1,
				Stopped:  true,
			})
		}
		ett := newTestUIWith(t, es.view, 1120, 680, ui.TesterOptions{Preferences: ui.Preferences{TextScale: 2}})

		epCrumb := requireLayoutBound(t, ett, "我的追番 / 剧集库", 1120, 680)
		epSuffix := ui.Rect{
			X: epCrumb.X + epCrumb.W + 2,
			Y: 0,
			W: 420,
			H: topbarHeight,
		}
		if ink := countNonBackgroundPixels(ett.Image(), epSuffix, lightPalette.canvas); ink != 0 {
			t.Fatalf("episodes topbar should not show anime suffix at scroll top, got %d ink pixels", ink)
		}
		ett.Wheel(600, 420, 0, 140)
		ett.Advance(250 * time.Millisecond)
		if es.EpisodesScroll.Y <= 0 || es.topbarScrollY() != es.EpisodesScroll.Y {
			t.Fatalf("episodes scroll not tracked: EpisodesScroll=%+v topbarScrollY=%v", es.EpisodesScroll, es.topbarScrollY())
		}
		es.EpisodesScroll.Y = 140
		ett.Frame()
		uiRequireText(t, ett, "我的追番 / 剧集库")
		if ink := countNonBackgroundPixels(ett.Image(), epSuffix, lightPalette.canvas); ink < 40 {
			t.Fatalf("expected episodes topbar anime suffix after scrolling hero off at 200%% text scale, got %d ink pixels", ink)
		}
		es.openLibraryFrom(sub.ID, "following")
		if es.EpisodesScroll.Y != 0 {
			t.Fatalf("openLibraryFrom did not reset EpisodesScroll: %+v", es.EpisodesScroll)
		}
	})

	t.Run("pinned_headers_omit_duplicate_title_while_enlarged_following_collapses", func(t *testing.T) {
		topbarBand := ui.Rect{X: sidebarWidth, Y: 0, W: 320, H: topbarHeight}

		// Browse has a pinned pageTitle outside scroll: no duplicate topbar title.
		bs := uiFixture(t, "browse")
		bs.ReduceEffects = false
		bs.CatalogScroll.Y = 120
		btt := ui.NewTester(bs.view, 1200, 760)
		if ink := countNonBackgroundPixels(btt.Image(), topbarBand, lightPalette.canvas); ink != 0 {
			t.Fatalf("browse topbar should omit duplicate title when pageTitle is pinned, got %d ink pixels", ink)
		}

		// Active downloads queue has a pinned pageTitle: no duplicate topbar title.
		ds := uiFixture(t, "downloads")
		ds.ReduceEffects = false
		ds.DownloadScroll.Y = 120
		dtt := ui.NewTester(ds.view, 1200, 760)
		if ink := countNonBackgroundPixels(dtt.Image(), topbarBand, lightPalette.canvas); ink != 0 {
			t.Fatalf("downloads topbar should omit duplicate title when pageTitle is pinned, got %d ink pixels", ink)
		}

		// Following at 100% text scale pins pageTitle outside scroll: no duplicate topbar title.
		fs := uiFixture(t, "following")
		fs.ReduceEffects = false
		fs.FollowScroll.Y = 120
		ftt := ui.NewTester(fs.view, 1200, 760)
		if ink := countNonBackgroundPixels(ftt.Image(), topbarBand, lightPalette.canvas); ink != 0 {
			t.Fatalf("following topbar at 100%% should omit duplicate title when pageTitle is pinned, got %d ink pixels", ink)
		}

		// Following at 200% text scale scrolls pageTitle inside following-list: topbar collapses 我的追番 cleanly.
		ftt.SetPreferences(ui.Preferences{TextScale: 2})
		fs.FollowScroll.Y = 120
		ftt.Frame()
		if ink := countNonBackgroundPixels(ftt.Image(), topbarBand, lightPalette.canvas); ink < 40 {
			t.Fatalf("following topbar at 200%% text scale should show collapsed 我的追番, got %d ink pixels (scroll=%v, progress=%v, opacity=%v)", ink, fs.FollowScroll.Y, fs.followingTitle.progress, fs.followingTitle.barOpacity)
		}
	})

	t.Run("dark_text200_reduced_motion_and_resize_exempt", func(t *testing.T) {
		s := uiFixture(t, "settings")
		s.Appearance = appearanceDark
		s.ReduceEffects = false
		tt := ui.NewTesterWith(s.view, 1120, 760, ui.TesterOptions{Dark: true, Preferences: ui.Preferences{ReduceMotion: true, TextScale: 2}})

		topbarBand := ui.Rect{X: sidebarWidth, Y: 0, W: 360, H: topbarHeight}

		pageBand := ui.Rect{X: sidebarWidth + 24, Y: topbarHeight, W: 102, H: 83}
		pageY, pageInk := nonBackgroundCenterY(tt.Image(), pageBand, darkPalette.canvas)
		if pageInk < 40 {
			t.Fatalf("expected large page title in dark 200%% mode, got %d ink pixels", pageInk)
		}
		s.SettingsScroll.Y = 40
		tt.Frame()
		tt.Advance(37 * time.Millisecond)
		fadingPageY, fadingPageInk := nonBackgroundCenterY(tt.Image(), pageBand, darkPalette.canvas)
		if fadingPageInk < 20 || math.Abs(pageY-fadingPageY) > 1 {
			t.Fatalf("page title did not fade in place: Y %.1f -> %.1f, ink %d", pageY, fadingPageY, fadingPageInk)
		}
		if ink := countNonBackgroundPixels(tt.Image(), topbarBand, darkPalette.canvas); ink != 0 {
			t.Fatalf("compact title overlapped the outgoing page title: %d ink pixels", ink)
		}
		tt.Advance(76 * time.Millisecond)
		midImg := cloneImage(tt.Image())
		midCenterY, midInk := nonBackgroundCenterY(midImg, topbarBand, darkPalette.canvas)
		if midInk < 25 {
			t.Fatalf("expected reduced-motion compact title to fade in, got %d ink pixels", midInk)
		}

		tt.Advance(38 * time.Millisecond)
		tt.Frame()
		settledImg := cloneImage(tt.Image())
		settledCenterY, settledInk := nonBackgroundCenterY(settledImg, topbarBand, darkPalette.canvas)
		if settledInk < 40 {
			t.Fatalf("expected reduced-motion settled topbar title in dark 200%% mode, got %d ink pixels", settledInk)
		}
		if diffs := countDiffPixels(midImg, settledImg, topbarBand, 10); diffs < 25 {
			t.Fatalf("expected reduced-motion opacity fade in dark 200%% mode, got only %d diff pixels", diffs)
		}
		if math.Abs(midCenterY-settledCenterY) > 0.6 {
			t.Fatalf("reduced-motion topbar title shifted vertically: midCenterY=%.2f settledCenterY=%.2f", midCenterY, settledCenterY)
		}
		if tt.FramePending() {
			t.Fatal("reduced-motion title still animates after 150 ms")
		}

		s.SettingsScroll.Y = 0
		tt.Frame()
		tt.Advance(32 * time.Millisecond)
		reversing := cloneImage(tt.Image())
		s.SettingsScroll.Y = 40
		tt.Frame()
		if diff := countDiffPixels(reversing, tt.Image(), topbarBand, 2); diff != 0 {
			t.Fatalf("reversing the fade changed %d compact title pixels", diff)
		}
		tt.Advance(40 * time.Millisecond)
		if diff := countDiffPixels(settledImg, tt.Image(), topbarBand, 2); diff != 0 {
			t.Fatalf("reversed fade did not recover the compact title: %d pixels differ", diff)
		}

		// Window resize exempts spatial translate/scale even under normal motion.
		tt.SetPreferences(ui.Preferences{ReduceMotion: false, TextScale: 1})
		s.SettingsScroll.Y = 100
		tt.Frame()
		tt.Advance(400 * time.Millisecond)
		normalSettledCenterY, _ := nonBackgroundCenterY(tt.Image(), topbarBand, darkPalette.canvas)

		s.SettingsScroll.Y = 40
		tt.Frame()
		tt.Advance(400 * time.Millisecond)
		tt.SetSize(1200, 760)
		if tt.FramePending() {
			t.Fatal("window resize unexpectedly left a pending animation frame")
		}
		if !s.windowResized {
			t.Fatal("expected settled SetSize to complete on the resize frame")
		}
		resizeCenterY, resizeInk := nonBackgroundCenterY(tt.Image(), topbarBand, darkPalette.canvas)
		if resizeInk < 20 {
			t.Fatalf("expected visible topbar title on resize frame, got %d ink pixels", resizeInk)
		}
		if math.Abs(resizeCenterY-normalSettledCenterY) > 0.6 {
			t.Fatalf("window resize did not exempt topbar translate/scale: resizeCenterY=%.2f settledCenterY=%.2f", resizeCenterY, normalSettledCenterY)
		}
		resized := cloneImage(tt.Image())
		tt.Frame()
		if diff := countDiffPixels(resized, tt.Image(), topbarBand, 2); diff != 0 {
			t.Fatalf("an unrelated frame after resize changed %d title pixels", diff)
		}
		s.SettingsScroll.Y = 39
		tt.Frame()
		resumedCenterY, resumedInk := nonBackgroundCenterY(tt.Image(), topbarBand, darkPalette.canvas)
		if resumedInk < 20 || math.Abs(resumedCenterY-resizeCenterY) > 2 {
			t.Fatalf("scroll after resize did not start at the settled title: Y %.2f -> %.2f, ink %d", resizeCenterY, resumedCenterY, resumedInk)
		}
	})
}

func clearCatalogCovers(s *State) {
	for i := range s.Catalog {
		s.Catalog[i].Cover = ""
	}
	for id, a := range s.KnownAnime {
		a.Cover = ""
		s.KnownAnime[id] = a
	}
}

func TestUIBannersAndConditionalSettingsCollapseContinuity(t *testing.T) {
	renderedCenterY := func(t *testing.T, tt *ui.Tester, label string, bg ui.Color, minInk int) float64 {
		t.Helper()
		box, ok := tt.Find(label)
		if !ok {
			t.Fatalf("element %q not found; texts=%q", label, tt.Texts())
		}
		pad := ui.Rect{X: box.X - 2, Y: box.Y - 2, W: box.W + 4, H: box.H + 4}
		cy, ink := nonBackgroundCenterY(tt.Image(), pad, bg)
		if ink < minInk {
			t.Fatalf("element %q at %+v had only %d ink pixels (want >= %d)", label, box, ink, minInk)
		}
		return cy
	}

	t.Run("global_save_error_and_software_notice_push_page_host_smoothly", func(t *testing.T) {
		s := uiFixture(t, "browse")
		clearCatalogCovers(s)
		s.ReduceEffects = false
		tt := newTestUI(t, s.view, 1200, 760)
		tt.Advance(750 * time.Millisecond)

		beforeY := renderedCenterY(t, tt, "全部", lightPalette.canvas, 20)

		// Show SaveError: banner collapses open while page-host glides smoothly downward.
		s.SaveError = "设置保存失败：磁盘空间不足"
		tt.Frame()
		tt.Advance(80 * time.Millisecond)
		if !tt.FramePending() {
			t.Fatal("expected SaveError banner and page-host to animate mid-flight at 80ms")
		}
		midY := renderedCenterY(t, tt, "全部", lightPalette.canvas, 20)

		tt.Advance(750 * time.Millisecond)
		if tt.FramePending() {
			t.Fatal("expected SaveError banner transition to settle within 830ms")
		}
		settledY := renderedCenterY(t, tt, "全部", lightPalette.canvas, 20)
		if settledY <= beforeY+25 {
			t.Fatalf("expected SaveError banner to push page-host down by >25 DIP: beforeY=%.2f settledY=%.2f", beforeY, settledY)
		}
		if !(midY > beforeY+3 && midY < settledY-3) {
			t.Fatalf("expected page-host to glide smoothly mid-flight rather than jump: beforeY=%.2f midY=%.2f settledY=%.2f", beforeY, midY, settledY)
		}

		// Show softwareNotice below SaveError, then clear SaveError so softwareNotice and page-host glide upward smoothly.
		s.SoftwareUpdate.Available = true
		s.SoftwareUpdate.Release.Version = "9.0.0"
		tt.Frame()
		tt.Advance(750 * time.Millisecond)
		twoBannerY := renderedCenterY(t, tt, "全部", lightPalette.canvas, 20)
		if twoBannerY <= settledY+25 {
			t.Fatalf("expected softwareNotice below SaveError to push page-host further down: settledY=%.2f twoBannerY=%.2f", settledY, twoBannerY)
		}

		s.SaveError = ""
		tt.Frame()
		tt.Advance(80 * time.Millisecond)
		if !tt.FramePending() {
			t.Fatal("expected dismissing SaveError while softwareNotice remains to animate mid-flight")
		}
		dismissMidY := renderedCenterY(t, tt, "全部", lightPalette.canvas, 20)
		tt.Advance(750 * time.Millisecond)
		oneBannerY := renderedCenterY(t, tt, "全部", lightPalette.canvas, 20)
		if !(dismissMidY > oneBannerY+3 && dismissMidY < twoBannerY-3) {
			t.Fatalf("expected page-host to glide upward mid-flight after SaveError dismiss: twoBannerY=%.2f midY=%.2f oneBannerY=%.2f", twoBannerY, dismissMidY, oneBannerY)
		}

		// Dismiss softwareNotice too: page-host glides back to baseline beforeY.
		s.SoftwareUpdate.Available = false
		tt.Frame()
		tt.Advance(80 * time.Millisecond)
		if !tt.FramePending() {
			t.Fatal("expected dismissing softwareNotice to animate mid-flight")
		}
		finalMidY := renderedCenterY(t, tt, "全部", lightPalette.canvas, 20)
		tt.Advance(750 * time.Millisecond)
		if tt.FramePending() {
			t.Fatal("expected softwareNotice dismissal to settle within 830ms")
		}
		finalY := renderedCenterY(t, tt, "全部", lightPalette.canvas, 20)
		if math.Abs(finalY-beforeY) > 1.0 {
			t.Fatalf("expected browse title to return to baseline Y after both banners dismiss: beforeY=%.2f finalY=%.2f", beforeY, finalY)
		}
		if !(finalMidY > beforeY+3 && finalMidY < oneBannerY-3) {
			t.Fatalf("expected page-host to glide smoothly back up on softwareNotice dismiss: beforeY=%.2f midY=%.2f oneBannerY=%.2f", beforeY, finalMidY, oneBannerY)
		}
	})

	t.Run("following_notice_overlays_without_shifting_following_body", func(t *testing.T) {
		s := uiFixture(t, "following")
		clearCatalogCovers(s)
		s.ReduceEffects = false
		tt := newTestUI(t, s.view, 1200, 760)
		tt.Advance(750 * time.Millisecond)

		countLabel := fmt.Sprintf("%d 部追番", len(s.Subscriptions))
		beforeY := renderedCenterY(t, tt, countLabel, lightPalette.canvas, 20)

		s.Notice = "已保存追番，之后会自动检查更新。"
		tt.Frame()
		tt.Advance(350 * time.Millisecond)
		uiRequireText(t, tt, s.Notice)
		settledY := renderedCenterY(t, tt, countLabel, lightPalette.canvas, 20)
		if math.Abs(settledY-beforeY) > 1.0 {
			t.Fatalf("expected floating notice toast not to shift following-body: beforeY=%.2f settledY=%.2f", beforeY, settledY)
		}

		// Dismiss notice: following-body stays at baseline Y and toast clears.
		s.Notice = ""
		tt.Frame()
		tt.Advance(350 * time.Millisecond)
		if tt.HasText("已保存追番，之后会自动检查更新。") {
			t.Fatal("expected dismissed notice toast to disappear")
		}
		finalY := renderedCenterY(t, tt, countLabel, lightPalette.canvas, 20)
		if math.Abs(finalY-beforeY) > 1.0 {
			t.Fatalf("expected following-body to stay at baseline Y: beforeY=%.2f finalY=%.2f", beforeY, finalY)
		}
	})

	t.Run("settings_notify_silent_and_software_progress_glide_sections", func(t *testing.T) {
		s := uiFixture(t, "settings")
		s.ReduceEffects = false
		s.NotifyDownloadComplete = false
		tt := newTestUI(t, s.view, 1200, 900)
		tt.Advance(750 * time.Millisecond)

		// Scroll settings so 更新提醒, 关闭与退出, and 软件更新 are comfortably in view.
		notifyHeading, ok := tt.Find(notifyText.sectionTitle)
		if !ok {
			t.Fatal("notification settings section heading not found")
		}
		s.SettingsScroll.Y = max(0, notifyHeading.Y-140)
		tt.Frame()
		tt.Advance(750 * time.Millisecond)

		beforeWinY := renderedCenterY(t, tt, windowText.title, lightPalette.canvas, 25)

		// Enable download notifications -> notify-silent-panel collapses open and settings-section-window glides smoothly down.
		s.NotifyDownloadComplete = true
		tt.Frame()
		tt.Advance(80 * time.Millisecond)
		if !tt.FramePending() {
			t.Fatal("expected notify-silent reveal and lower settings sections to animate mid-flight")
		}
		midWinY := renderedCenterY(t, tt, windowText.title, lightPalette.canvas, 25)
		tt.Advance(750 * time.Millisecond)
		if tt.FramePending() {
			t.Fatal("expected notify-silent expand transition to settle within 830ms")
		}
		settledWinY := renderedCenterY(t, tt, windowText.title, lightPalette.canvas, 25)
		if settledWinY <= beforeWinY+20 {
			t.Fatalf("expected notify-silent to push window section down >20 DIP: beforeY=%.2f settledY=%.2f", beforeWinY, settledWinY)
		}
		if !(midWinY > beforeWinY+2.5 && midWinY < settledWinY-2.5) {
			t.Fatalf("expected window section below notify-silent to glide smoothly mid-flight: beforeY=%.2f midY=%.2f settledY=%.2f", beforeWinY, midWinY, settledWinY)
		}

		// Scroll further down so 软件更新 and its action buttons sit comfortably inside the viewport.
		uiScrollTo(t, tt, softwareText.title)
		if softwareHeading, ok := tt.Find(softwareText.title); ok {
			s.SettingsScroll.Y = min(s.SettingsScroll.MaxY, max(0, s.SettingsScroll.Y+softwareHeading.Y-180))
		}
		tt.Frame()
		tt.Advance(750 * time.Millisecond)

		// Show softwareUpdateProgress + Status: software-update-actions glides smoothly down.
		beforeCheckY := renderedCenterY(t, tt, softwareText.check, lightPalette.canvas, 40)

		s.SoftwareUpdate.Busy = true
		s.SoftwareUpdate.Status = softwareText.downloading
		s.SoftwareUpdate.Progress = 45
		s.SoftwareUpdate.Total = 100
		tt.Frame()
		tt.Advance(80 * time.Millisecond)
		if !tt.FramePending() {
			t.Fatal("expected softwareUpdateProgress expand to animate mid-flight")
		}
		midCheckY := renderedCenterY(t, tt, softwareText.check, lightPalette.canvas, 40)
		tt.Advance(750 * time.Millisecond)
		if tt.FramePending() {
			t.Fatal("expected softwareUpdateProgress expand to settle within 830ms")
		}
		settledCheckY := renderedCenterY(t, tt, softwareText.check, lightPalette.canvas, 40)
		if settledCheckY <= beforeCheckY+25 {
			t.Fatalf("expected softwareUpdateProgress to push actions row down >25 DIP: beforeY=%.2f settledY=%.2f", beforeCheckY, settledCheckY)
		}
		if !(midCheckY > beforeCheckY+3 && midCheckY < settledCheckY-3) {
			t.Fatalf("expected software-update-actions to glide smoothly mid-flight: beforeY=%.2f midY=%.2f settledY=%.2f", beforeCheckY, midCheckY, settledCheckY)
		}
	})

	t.Run("dark_text200_reduced_motion_150ms_fade_and_resize_exempt", func(t *testing.T) {
		s := uiFixture(t, "browse")
		clearCatalogCovers(s)
		s.Appearance = appearanceDark
		s.ReduceEffects = false
		tt := newTestUIWith(t, s.view, 1200, 760, ui.TesterOptions{Dark: true, Preferences: ui.Preferences{ReduceMotion: true, TextScale: 2}})

		// Trigger SaveError under reduced motion in dark 200% mode:
		// page-host lands immediately at resting Y (zero spatial shift) while banner fades in over 150ms.
		s.SaveError = "设置保存失败：权限不足"
		tt.Frame()
		if !tt.FramePending() {
			t.Fatal("expected 150ms reduced-motion opacity fade to schedule animation frames when SaveError appears")
		}
		bannerBox, ok := tt.Find(s.SaveError)
		if !ok {
			t.Fatal("SaveError text not found under reduced motion")
		}
		bannerBand := ui.Rect{X: sidebarWidth, Y: topbarHeight, W: 600, H: bannerBox.H + 24}
		startImg := cloneImage(tt.Image())

		tt.Advance(75 * time.Millisecond)
		if !tt.FramePending() {
			t.Fatal("expected reduced-motion SaveError fade to still be in progress at 75ms")
		}
		midImg := cloneImage(tt.Image())

		tt.Advance(100 * time.Millisecond)
		if tt.FramePending() {
			t.Fatal("expected reduced-motion SaveError fade to complete within 175ms")
		}
		settledImg := cloneImage(tt.Image())

		if d1 := countDiffPixels(startImg, midImg, bannerBand, 6); d1 < 200 {
			t.Fatalf("expected visible opacity fade from 0ms to 75ms in dark 200%% mode, got %d diff pixels", d1)
		}
		if d2 := countDiffPixels(midImg, settledImg, bannerBand, 6); d2 < 200 {
			t.Fatalf("expected visible opacity fade from 75ms to settled in dark 200%% mode, got %d diff pixels", d2)
		}

		// Zero spatial shift of page-host under reduced motion: browse tab Y is identical at 0ms, 75ms, and settled.
		tabBox, ok := tt.Find("全部")
		if !ok {
			t.Fatal("browse tab not found under reduced motion")
		}
		tabBand := ui.Rect{X: tabBox.X - 4, Y: tabBox.Y - 4, W: tabBox.W + 8, H: tabBox.H + 8}
		startTabY, _ := nonBackgroundCenterY(startImg, tabBand, darkPalette.canvas)
		midTabY, _ := nonBackgroundCenterY(midImg, tabBand, darkPalette.canvas)
		settledTabY, _ := nonBackgroundCenterY(settledImg, tabBand, darkPalette.canvas)
		if math.Abs(startTabY-settledTabY) > 0.6 || math.Abs(midTabY-settledTabY) > 0.6 {
			t.Fatalf("reduced-motion banner caused spatial shift of page-host: startY=%.2f midY=%.2f settledY=%.2f", startTabY, midTabY, settledTabY)
		}

		// Window resize exemption under normal motion: banner appearing during resize
		// lands immediately at full height and resting page-host Y without pending animation.
		rs := uiFixture(t, "settings")
		rs.Appearance = appearanceDark
		rs.ReduceEffects = false
		rtt := newTestUIWith(t, rs.view, 1120, 760, ui.TesterOptions{Dark: true})
		rtt.Advance(750 * time.Millisecond)

		rs.SaveError = "设置保存失败：重试"
		rtt.SetSize(1200, 760)
		resizeBannerBox, ok := rtt.Find(rs.SaveError)
		if !ok {
			t.Fatal("SaveError text not found on resize frame")
		}
		resizeHeadingY := renderedCenterY(t, rtt, "外观与动效", darkPalette.canvas, 25)
		pendingOnResize := rtt.FramePending()
		rtt.Advance(750 * time.Millisecond)
		afterResizeBannerBox, ok := rtt.Find(rs.SaveError)
		if !ok {
			t.Fatal("SaveError text not found after resize settle")
		}
		afterResizeHeadingY := renderedCenterY(t, rtt, "外观与动效", darkPalette.canvas, 25)
		if math.Abs(float64(resizeBannerBox.H-afterResizeBannerBox.H)) > 1.0 {
			t.Fatalf("window resize did not exempt banner collapse: resizeH=%.2f afterH=%.2f", resizeBannerBox.H, afterResizeBannerBox.H)
		}
		if math.Abs(resizeHeadingY-afterResizeHeadingY) > 0.6 {
			t.Fatalf("expected page-host to land at resting Y on resize frame: resizeY=%.2f afterY=%.2f", resizeHeadingY, afterResizeHeadingY)
		}
		if pendingOnResize {
			t.Fatalf("expected window resize to exempt banner and page-host animations (resizeY=%.2f afterY=%.2f)", resizeHeadingY, afterResizeHeadingY)
		}
	})
}

func TestUIBrowseDetailHeroFocusAndGlobalReducedFade(t *testing.T) {
	const coverName = "browse-detail-hero-continuity.png"
	registerSolidTestCover(t, coverName, color.NRGBA{R: 24, G: 220, B: 48, A: 255})

	t.Run("browse_detail_to_detail_hero_no_page_y_shift_keyboard_speed_and_focus", func(t *testing.T) {
		setup := func(t *testing.T) (*State, *ui.Tester, Anime) {
			t.Helper()
			s := uiFixture(t, "browse")
			clearCatalogCovers(s)
			s.ReduceEffects = false
			anime := s.Catalog[1]
			anime.Cover = coverName
			s.Catalog[1] = anime
			s.KnownAnime[anime.ID] = anime
			s.cacheDetail(anime.ID, "", source.Detail{
				Anime: source.Anime{ID: anime.ID, Title: anime.Title, Cover: coverName, Summary: anime.Summary},
				Groups: []source.Group{
					{
						ID: "g-alpha", Name: "星辰字幕组", Count: 2,
						Preview: []source.Resource{
							{ID: "r1", Title: "[星辰字幕组] " + anime.Title + " - 01 [1080p][CHS][HEVC].mkv", Size: 420_000_000},
							{ID: "r2", Title: "[星辰字幕组] " + anime.Title + " - 02 [1080p][CHS][HEVC].mkv", Size: 430_000_000},
						},
					},
				},
			})
			s.openBrowseDetail(anime)
			tt := newTestUI(t, s.view, 1320, 860)
			tt.Advance(750 * time.Millisecond)
			return s, tt, anime
		}

		// 1. Mouse entry from browseDetail -> detail: no page Y-shift, Hero cover flies across corridor, focus handoff & restore.
		s, tt, anime := setup(t)
		startCover := ui.Rect{X: 930, Y: 70, W: 110, H: 140}
		if px := countSolidGreenPixels(tt.Image(), startCover); px < 500 {
			t.Fatalf("precondition: browseDetail cover missing green pixels: %d", px)
		}
		if err := tt.Click("选择观看版本"); err != nil {
			t.Fatalf("click 选择观看版本: %v", err)
		}
		if s.Page != "detail" || s.AnimeID != anime.ID {
			t.Fatalf("expected detail page for %s, got page=%q anime=%q", anime.ID, s.Page, s.AnimeID)
		}
		if !tt.Focused("返回番剧详情") {
			t.Fatal("entering detail from browseDetail did not hand focus to 返回番剧详情")
		}
		backStart, ok := tt.Find("返回番剧详情")
		if !ok {
			t.Fatal("返回番剧详情 missing on frame 0")
		}
		tt.Advance(90 * time.Millisecond)
		backMid, ok := tt.Find("返回番剧详情")
		if !ok {
			t.Fatal("返回番剧详情 missing at 90ms")
		}
		corridor := ui.Rect{X: 520, Y: 70, W: 390, H: 190}
		mouseCorridorMid := countSolidGreenPixels(tt.Image(), corridor)
		tt.Advance(60 * time.Millisecond) // t = 150ms
		mouseTrailing := countSolidGreenPixels(tt.Image(), ui.Rect{X: 480, Y: 70, W: 440, H: 190})
		tt.Advance(600 * time.Millisecond)
		backSettled, ok := tt.Find("返回番剧详情")
		if !ok {
			t.Fatal("返回番剧详情 missing after settle")
		}
		if math.Abs(float64(backStart.Y-backSettled.Y)) > 0.6 || math.Abs(float64(backMid.Y-backSettled.Y)) > 0.6 {
			t.Fatalf("pageTransition Y-shift conflicted with Hero flight: startY=%.2f midY=%.2f settledY=%.2f", backStart.Y, backMid.Y, backSettled.Y)
		}
		if mouseCorridorMid < 500 {
			t.Fatalf("expected browseDetail -> detail Hero cover to fly through corridor at 90ms, got %d green pixels", mouseCorridorMid)
		}
		if settledCorridor := countSolidGreenPixels(tt.Image(), corridor); settledCorridor != 0 {
			t.Fatalf("expected corridor cleared after Hero settle, got %d green pixels", settledCorridor)
		}
		settledHero := ui.Rect{X: 370, Y: 90, W: 140, H: 180}
		if heroPx := countSolidGreenPixels(tt.Image(), settledHero); heroPx < 500 {
			t.Fatalf("expected Hero cover settled in detail header, got %d green pixels", heroPx)
		}

		// Return via click restores focus to 选择观看版本 without disturbing browseDetail.
		if err := tt.Click("返回番剧详情"); err != nil {
			t.Fatalf("click 返回番剧详情: %v", err)
		}
		tt.Advance(32 * time.Millisecond)
		if s.Page != "browse" || s.browseDetail == nil || !tt.Focused("选择观看版本") {
			t.Fatalf("returning to browseDetail did not restore focus to 选择观看版本 (page=%q)", s.Page)
		}
		tt.Advance(750 * time.Millisecond)

		// 2. Keyboard entry via Tab -> Enter uses 200ms libraryKeyboardMotion (faster than 280ms mouse panelMotion)
		// and Alt+Left restores focus to the original trigger.
		ks, ktt, _ := setup(t)
		ktt.UseScreenReader()
		for step := 0; step < 30 && !ktt.Focused("选择观看版本"); step++ {
			ktt.Key(0, ui.KeyTab)
		}
		if !ktt.Focused("选择观看版本") {
			t.Fatal("Tab did not reach 选择观看版本")
		}
		ktt.Key(0, ui.KeyEnter)
		if ks.Page != "detail" || !ktt.Focused("返回番剧详情") {
			t.Fatalf("keyboard Enter did not open detail with focus on 返回番剧详情 (page=%q)", ks.Page)
		}
		ktt.Advance(150 * time.Millisecond)
		keyboardTrailing := countSolidGreenPixels(ktt.Image(), ui.Rect{X: 480, Y: 70, W: 440, H: 190})
		if mouseTrailing < 500 || keyboardTrailing >= mouseTrailing/2 {
			t.Fatalf("expected keyboard Hero (200ms) to finish faster than mouse Hero (280ms) at 150ms: mouseTrailing=%d keyboardTrailing=%d", mouseTrailing, keyboardTrailing)
		}
		ktt.Key(ks.backShortcut())
		ktt.Advance(32 * time.Millisecond)
		if ks.Page != "browse" || !ktt.Focused("选择观看版本") {
			t.Fatalf("返回快捷键未回到番剧详情并聚焦选择观看版本（页面=%q）", ks.Page)
		}
		ktt.Advance(750 * time.Millisecond)

		// 3. Direct subtitle group chip entry hands focus to 返回番剧详情 and restores focus to the group chip on return.
		const groupLabel = "选择字幕组 星辰字幕组"
		if err := ktt.Click(groupLabel); err != nil {
			t.Fatalf("click group chip: %v", err)
		}
		if ks.Page != "detail" || !ktt.Focused("返回番剧详情") {
			t.Fatalf("group chip did not open detail with focus on 返回番剧详情 (page=%q)", ks.Page)
		}
		ktt.Key(ks.backShortcut())
		ktt.Advance(32 * time.Millisecond)
		if ks.Page != "browse" || !ktt.Focused(groupLabel) {
			t.Fatalf("returning from group detail did not restore focus to %q (page=%q)", groupLabel, ks.Page)
		}
		ktt.Advance(750 * time.Millisecond)

		// 4. Fallback focus restoration: when the triggering group chip is gone on return, focus lands on 关闭番剧详情.
		if err := ktt.Click(groupLabel); err != nil {
			t.Fatalf("re-click group chip: %v", err)
		}
		ks.browseDetail.groups = nil
		ktt.Key(ks.backShortcut())
		ktt.Advance(32 * time.Millisecond)
		if ks.Page != "browse" || !ktt.Focused("关闭番剧详情") {
			t.Fatalf("returning without original trigger did not fall back focus to 关闭番剧详情 (page=%q)", ks.Page)
		}
	})

	t.Run("browse_detail_to_episodes_and_resources_hero_and_focus", func(t *testing.T) {
		s := uiFixture(t, "browse")
		clearCatalogCovers(s)
		s.ReduceEffects = false
		anime := s.Catalog[0]
		anime.Cover = coverName
		s.Catalog[0] = anime
		s.KnownAnime[anime.ID] = anime
		s.cacheDetail(anime.ID, "", source.Detail{
			Anime: source.Anime{ID: anime.ID, Title: anime.Title, Cover: coverName, Summary: anime.Summary},
			Groups: []source.Group{
				{
					ID: s.GroupIDs[0], Name: s.Groups[0], Count: 1,
					Preview: []source.Resource{{ID: "r1", Title: "[回归测试组甲] " + anime.Title + " - 01 [1080p][HEVC].mkv", Size: 486_000_000}},
				},
			},
		})
		s.openBrowseDetail(anime)
		tt := newTestUI(t, s.view, 1320, 860)
		tt.Advance(750 * time.Millisecond)

		// Enter episodes library from browseDetail.
		if err := tt.Click("进入剧集库"); err != nil {
			t.Fatalf("click 进入剧集库: %v", err)
		}
		if s.Page != "episodes" || s.LibraryReturn != browseDetailReturn {
			t.Fatalf("expected episodes from browseDetail, got page=%q return=%q", s.Page, s.LibraryReturn)
		}
		if !tt.Focused("返回番剧详情") {
			t.Fatal("entering episodes from browseDetail did not hand focus to 返回番剧详情")
		}
		backStart, _ := tt.Find("返回番剧详情")
		tt.Advance(48 * time.Millisecond)
		backMid, _ := tt.Find("返回番剧详情")
		corridor := ui.Rect{X: 520, Y: 70, W: 340, H: 220}
		midPixels := countSolidGreenPixels(tt.Image(), corridor)
		tt.Advance(700 * time.Millisecond)
		backSettled, _ := tt.Find("返回番剧详情")
		if math.Abs(float64(backStart.Y-backSettled.Y)) > 0.6 || math.Abs(float64(backMid.Y-backSettled.Y)) > 0.6 {
			t.Fatalf("episodes page Y-shift conflicted with Hero from browseDetail: startY=%.2f midY=%.2f settledY=%.2f", backStart.Y, backMid.Y, backSettled.Y)
		}
		if midPixels < 500 {
			t.Fatalf("expected browseDetail -> episodes Hero cover mid-flight pixels >= 500, got %d", midPixels)
		}
		if settledCorridor := countSolidGreenPixels(tt.Image(), corridor); settledCorridor != 0 {
			t.Fatalf("expected episodes Hero corridor cleared after settle, got %d", settledCorridor)
		}

		// Escape returns to browseDetail and restores focus to 进入剧集库.
		tt.Key(0, ui.KeyEscape)
		tt.Advance(32 * time.Millisecond)
		if s.Page != "browse" || !tt.Focused("进入剧集库") {
			t.Fatalf("Escape from episodes did not restore focus to 进入剧集库 (page=%q)", s.Page)
		}
		tt.Advance(750 * time.Millisecond)

		// Enter followed resources view from browseDetail and return.
		if err := tt.Click("查看资源"); err != nil {
			t.Fatalf("click 查看资源: %v", err)
		}
		if s.Page != "detail" || !s.ViewResources || !tt.Focused("返回番剧详情") {
			t.Fatalf("查看资源 did not open resources view with focus on 返回番剧详情 (page=%q viewRes=%t)", s.Page, s.ViewResources)
		}
		tt.Key(s.backShortcut())
		tt.Advance(32 * time.Millisecond)
		if s.Page != "browse" || !tt.Focused("查看资源") {
			t.Fatalf("从资源页返回后未聚焦查看资源（页面=%q）", s.Page)
		}
	})

	t.Run("global_reduced_motion_150ms_page_and_dialog_fades_dark_text200_and_resize_exempt", func(t *testing.T) {
		s := uiFixture(t, "browse")
		clearCatalogCovers(s)
		s.Appearance = appearanceDark
		s.ReduceEffects = false
		tt := newTestUIWith(t, s.view, 1200, 760, ui.TesterOptions{Dark: true, Preferences: ui.Preferences{ReduceMotion: true, TextScale: 2}})

		// 1. Regular sidebar page switch (browse -> settings) fades purely in 150ms with zero Y shift.
		if err := tt.Click("设置"); err != nil {
			t.Fatalf("click 设置: %v", err)
		}
		if s.Page != "settings" {
			t.Fatalf("expected settings page, got %q", s.Page)
		}
		if !tt.FramePending() {
			t.Fatal("expected global reduced-motion 150ms page fade to schedule frames on browse -> settings")
		}
		headingStart, ok := tt.Find("外观与动效")
		if !ok {
			t.Fatal("外观与动效 missing on settings frame 0")
		}
		pageBand := ui.Rect{X: sidebarWidth + 8, Y: topbarHeight + 8, W: 700, H: 400}
		startImg := cloneImage(tt.Image())

		tt.Advance(75 * time.Millisecond)
		if !tt.FramePending() {
			t.Fatal("expected global reduced-motion page fade still active at 75ms")
		}
		headingMid, _ := tt.Find("外观与动效")
		midImg := cloneImage(tt.Image())

		tt.Advance(100 * time.Millisecond)
		if tt.FramePending() {
			t.Fatal("expected global reduced-motion page fade to complete within 175ms")
		}
		headingSettled, _ := tt.Find("外观与动效")
		settledImg := cloneImage(tt.Image())

		if d1 := countDiffPixels(startImg, midImg, pageBand, 6); d1 < 200 {
			t.Fatalf("expected visible opacity progression 0ms -> 75ms on page switch, got %d diff pixels", d1)
		}
		if d2 := countDiffPixels(midImg, settledImg, pageBand, 6); d2 < 200 {
			t.Fatalf("expected visible opacity progression 75ms -> settled on page switch, got %d diff pixels", d2)
		}
		if math.Abs(float64(headingStart.Y-headingSettled.Y)) > 0.6 || math.Abs(float64(headingMid.Y-headingSettled.Y)) > 0.6 {
			t.Fatalf("reduced-motion page fade had spatial shift: startY=%.2f midY=%.2f settledY=%.2f", headingStart.Y, headingMid.Y, headingSettled.Y)
		}

		// 2. Modal dialog (global search) fades purely in 150ms with zero spatial/scale shift under reduced motion.
		if err := tt.Click("全站搜索"); err != nil {
			t.Fatalf("click 全站搜索: %v", err)
		}
		if !s.GlobalSearchOpen {
			t.Fatal("expected global search dialog open")
		}
		if !tt.FramePending() {
			t.Fatal("expected reduced-motion 150ms dialog fade to schedule frames on global search dialog open")
		}
		titleStart, ok := tt.Find("全站搜索输入框")
		if !ok {
			t.Fatal("全站搜索输入框 missing on dialog frame 0")
		}
		dialogBand := ui.Rect{X: titleStart.X - 40, Y: titleStart.Y - 24, W: 520, H: 240}
		dlgStartImg := cloneImage(tt.Image())

		tt.Advance(75 * time.Millisecond)
		if !tt.FramePending() {
			t.Fatal("expected reduced-motion dialog fade still active at 75ms")
		}
		titleMid, _ := tt.Find("全站搜索输入框")
		dlgMidImg := cloneImage(tt.Image())

		tt.Advance(100 * time.Millisecond)
		if tt.FramePending() {
			t.Fatal("expected reduced-motion dialog fade to complete within 175ms")
		}
		titleSettled, _ := tt.Find("全站搜索输入框")
		dlgSettledImg := cloneImage(tt.Image())

		if d1 := countDiffPixels(dlgStartImg, dlgMidImg, dialogBand, 6); d1 < 200 {
			t.Fatalf("expected visible dialog opacity fade 0ms -> 75ms, got %d diff pixels", d1)
		}
		if d2 := countDiffPixels(dlgMidImg, dlgSettledImg, dialogBand, 6); d2 < 200 {
			t.Fatalf("expected visible dialog opacity fade 75ms -> settled, got %d diff pixels", d2)
		}
		if math.Abs(float64(titleStart.X-titleSettled.X)) > 0.6 || math.Abs(float64(titleStart.Y-titleSettled.Y)) > 0.6 ||
			math.Abs(float64(titleMid.X-titleSettled.X)) > 0.6 || math.Abs(float64(titleMid.Y-titleSettled.Y)) > 0.6 {
			t.Fatalf("reduced-motion dialog fade had spatial shift: start=%+v mid=%+v settled=%+v", titleStart, titleMid, titleSettled)
		}

		// 3. Window resize exemption under normal motion: page switch and dialog open on resize frame do not animate.
		rs := uiFixture(t, "browse")
		clearCatalogCovers(rs)
		rs.Appearance = appearanceDark
		rs.ReduceEffects = false
		rtt := newTestUIWith(t, rs.view, 1120, 760, ui.TesterOptions{Dark: true})
		rtt.Advance(750 * time.Millisecond)

		rs.Page = "settings"
		rs.Platform, rs.TrayAvailable, rs.ClosePrompt = "windows", true, true
		rtt.SetSize(1200, 760)
		resizeTitle, ok := rtt.Find(windowText.question)
		if !ok {
			t.Fatal("close dialog missing on resize frame")
		}
		pendingOnResize := rtt.FramePending()
		rtt.Advance(750 * time.Millisecond)
		afterResizeTitle, _ := rtt.Find(windowText.question)
		if math.Abs(float64(resizeTitle.Y-afterResizeTitle.Y)) > 0.6 {
			t.Fatalf("window resize did not exempt dialog/page transition: resizeY=%.2f afterY=%.2f", resizeTitle.Y, afterResizeTitle.Y)
		}
		if pendingOnResize {
			t.Fatal("expected window resize to exempt page and dialog transitions without pending frames")
		}
	})
}

func TestUIDownloadAndEpisodeListGroupDividerAndEmptyContinuity(t *testing.T) {
	t.Run("download_group_exit_and_enter_fade_during_search", func(t *testing.T) {
		s := uiFixture(t, "downloads")
		clearCatalogCovers(s)
		s.ReduceEffects = false
		s.Downloads = []Download{
			{ID: "grp-a-1", AnimeID: s.Catalog[0].ID, Title: "[甲组] 星海旅记 - 01 [1080p].mkv", Episode: "01", Folder: s.Root, MB: 400, Progress: 1},
			{ID: "grp-b-1", AnimeID: s.Catalog[1].ID, Title: "[乙组] 晴空手札 - 01 [1080p].mkv", Episode: "01", Folder: s.Root, MB: 420, Progress: 1},
		}
		tt := newTestUI(t, s.view, 1320, 860)
		tt.Advance(450 * time.Millisecond)

		g1Header := requireLayoutBound(t, tt, "收起 "+s.Catalog[1].Title, 1320, 860)
		g1Row := requireLayoutBound(t, tt, s.Downloads[1].Title, 1320, 860)
		g1Band := intersectBrowseRects(ui.Rect{
			X: g1Header.X - 8,
			Y: g1Header.Y - 4,
			W: 760,
			H: (g1Row.Y + g1Row.H) - g1Header.Y + 48,
		}, s.downloadListMotion.viewport)
		if rest := countNonBackgroundPixels(tt.Image(), g1Band, lightPalette.canvas); rest < 400 {
			t.Fatalf("expected group 1 content in %+v at rest, got %d pixels", g1Band, rest)
		}

		// Filter to Anime 0: group 1 leaves with a smooth fade-out rather than snapping away.
		s.DownloadSearch = s.Catalog[0].Title
		tt.Frame()
		if tt.HasText(s.Downloads[1].Title) {
			t.Fatal("filtered-out group 1 should leave the logical tree immediately")
		}
		tt.Advance(40 * time.Millisecond)
		exitMidPixels := countNonBackgroundPixels(tt.Image(), g1Band, lightPalette.canvas)
		tt.Advance(220 * time.Millisecond)
		exitSettledPixels := countNonBackgroundPixels(tt.Image(), g1Band, lightPalette.canvas)
		if exitMidPixels < 200 {
			t.Fatalf("expected group 1 to fade out smoothly at 40ms, got only %d pixels in %+v", exitMidPixels, g1Band)
		}
		if exitSettledPixels != 0 {
			t.Fatalf("expected group 1 exit ghost to clear after settle, got %d residual pixels", exitSettledPixels)
		}

		// Clear search: group 1 fades and glides back in instead of popping at full opacity.
		s.DownloadSearch = ""
		tt.Frame()
		enterStartImg := cloneImage(tt.Image())
		tt.Advance(360 * time.Millisecond)
		enterSettledImg := cloneImage(tt.Image())
		if enterDiff := countDiffPixels(enterStartImg, enterSettledImg, g1Band, 12); enterDiff < 200 {
			t.Fatalf("expected group 1 to animate on re-entry, got only %d differing pixels between frame 0 and settled", enterDiff)
		}
	})

	t.Run("keyed_dividers_glide_with_rows_in_downloads_history_and_episodes", func(t *testing.T) {
		assertDividerGlidesOnMiddleRowDelete := func(
			t *testing.T,
			tt *ui.Tester,
			row0Label, row1Label, row2Label string,
			leftInset float32,
			deleteMiddle func(),
		) {
			t.Helper()
			r0 := requireLayoutBound(t, tt, row0Label, 1320, 860)
			r1 := requireLayoutBound(t, tt, row1Label, 1320, 860)
			r2 := requireLayoutBound(t, tt, row2Label, 1320, 860)
			if r1.Y <= r0.Y+30 || r2.Y <= r1.Y+30 {
				t.Fatalf("unexpected vertical row layout: r0=%+v r1=%+v r2=%+v", r0, r1, r2)
			}

			// Locate the exact resting Y of sep-1 (between r0 and r1) and sep-2 (between r1 and r2)
			// inside the 10px left padding strip where only full-width ui.Divider paints pixels.
			stripX := r0.X - leftInset
			findDividerY := func(img *image.RGBA, yMin, yMax float32) (float32, bool) {
				for y := int(yMin); y < int(yMax); y++ {
					if countNonBackgroundPixels(img, ui.Rect{X: stripX, Y: float32(y), W: 10, H: 1}, lightPalette.canvas) >= 8 {
						return float32(y), true
					}
				}
				return 0, false
			}
			restImg := tt.Image()
			sep1Y, ok1 := findDividerY(restImg, r0.Y, r1.Y)
			sep2Y, ok2 := findDividerY(restImg, r1.Y, r2.Y)
			if !ok1 || !ok2 || sep2Y <= sep1Y+30 {
				t.Fatalf("failed to locate resting dividers between rows: sep1=(%.1f,%v) sep2=(%.1f,%v)", sep1Y, ok1, sep2Y, ok2)
			}
			corridor := ui.Rect{
				X: stripX,
				Y: sep1Y + 8,
				W: 10,
				H: (sep2Y - 8) - (sep1Y + 8),
			}
			if rest := countNonBackgroundPixels(restImg, corridor, lightPalette.canvas); rest != 0 {
				t.Fatalf("expected clean divider corridor %+v at rest, got %d pixels", corridor, rest)
			}

			deleteMiddle()
			tt.Frame()
			tt.Advance(55 * time.Millisecond)
			midDividerPixels := countNonBackgroundPixels(tt.Image(), corridor, lightPalette.canvas)
			tt.Advance(360 * time.Millisecond)
			settledDividerPixels := countNonBackgroundPixels(tt.Image(), corridor, lightPalette.canvas)

			if midDividerPixels < 8 {
				t.Fatalf("expected keyed divider to glide through corridor %+v alongside row 2 at 55ms, got only %d divider pixels", corridor, midDividerPixels)
			}
			if settledDividerPixels != 0 {
				t.Fatalf("expected divider corridor %+v to clear after settle, got %d pixels", corridor, settledDividerPixels)
			}
		}

		t.Run("active_downloads", func(t *testing.T) {
			s := uiFixture(t, "downloads")
			clearCatalogCovers(s)
			s.ReduceEffects = false
			s.Downloads = []Download{
				{ID: "dl-1", AnimeID: s.Catalog[0].ID, Title: "[甲组] 星海旅记 - 01 [1080p].mkv", Episode: "01", Folder: s.Root, MB: 400, Progress: 1},
				{ID: "dl-2", AnimeID: s.Catalog[0].ID, Title: "[甲组] 星海旅记 - 02 [1080p].mkv", Episode: "02", Folder: s.Root, MB: 400, Progress: 1},
				{ID: "dl-3", AnimeID: s.Catalog[0].ID, Title: "[甲组] 星海旅记 - 03 [1080p].mkv", Episode: "03", Folder: s.Root, MB: 400, Progress: 1},
			}
			tt := newTestUI(t, s.view, 1320, 860)
			tt.Advance(450 * time.Millisecond)
			assertDividerGlidesOnMiddleRowDelete(t, tt, s.Downloads[0].Title, s.Downloads[1].Title, s.Downloads[2].Title, 11, func() {
				s.Downloads = []Download{s.Downloads[0], s.Downloads[2]}
			})
		})

		t.Run("download_history", func(t *testing.T) {
			s := uiFixture(t, "downloads")
			clearCatalogCovers(s)
			s.ReduceEffects = false
			s.DownloadHistory = true
			s.Downloads = []Download{
				{ID: "hist-1", AnimeID: s.Catalog[0].ID, Title: "[甲组] 星海旅记 - 01 [1080p].mkv", Episode: "01", Folder: s.Root, MB: 400, Progress: 1, Stopped: true},
				{ID: "hist-2", AnimeID: s.Catalog[0].ID, Title: "[甲组] 星海旅记 - 02 [1080p].mkv", Episode: "02", Folder: s.Root, MB: 400, Progress: 1, Stopped: true},
				{ID: "hist-3", AnimeID: s.Catalog[0].ID, Title: "[甲组] 星海旅记 - 03 [1080p].mkv", Episode: "03", Folder: s.Root, MB: 400, Progress: 1, Stopped: true},
			}
			tt := newTestUI(t, s.view, 1320, 860)
			tt.Advance(450 * time.Millisecond)
			assertDividerGlidesOnMiddleRowDelete(t, tt, s.Downloads[0].Title, s.Downloads[1].Title, s.Downloads[2].Title, 11, func() {
				s.Downloads = []Download{s.Downloads[0], s.Downloads[2]}
			})
		})

		t.Run("episode_library", func(t *testing.T) {
			s := uiFixture(t, "episodes")
			clearCatalogCovers(s)
			s.ReduceEffects = false
			s.LibraryID = s.Subscriptions[0].ID
			s.Downloads = []Download{
				{ID: "ep-1", AnimeID: s.Catalog[0].ID, Title: "[甲组] 星海旅记 - 01 [1080p].mkv", Episode: "01", Folder: s.Root, MB: 400, Progress: 1},
				{ID: "ep-2", AnimeID: s.Catalog[0].ID, Title: "[甲组] 星海旅记 - 02 [1080p].mkv", Episode: "02", Folder: s.Root, MB: 400, Progress: 1},
				{ID: "ep-3", AnimeID: s.Catalog[0].ID, Title: "[甲组] 星海旅记 - 03 [1080p].mkv", Episode: "03", Folder: s.Root, MB: 400, Progress: 1},
			}
			tt := newTestUI(t, s.view, 1320, 860)
			tt.Advance(450 * time.Millisecond)
			assertDividerGlidesOnMiddleRowDelete(t, tt, "第 1 集", "第 2 集", "第 3 集", 25, func() {
				s.Downloads = []Download{s.Downloads[0], s.Downloads[2]}
			})
		})
	})

	t.Run("empty_state_stagger_in_downloads_and_episodes", func(t *testing.T) {
		// 1. Downloads search empty: list exits immediately while empty state waits ~80ms then enters.
		s := uiFixture(t, "downloads")
		clearCatalogCovers(s)
		s.ReduceEffects = false
		s.Downloads = []Download{
			{ID: "stagger-1", AnimeID: s.Catalog[0].ID, Title: "[甲组] 星海旅记 - 01 [1080p].mkv", Episode: "01", Folder: s.Root, MB: 400, Progress: 1},
		}
		tt := newTestUI(t, s.view, 1320, 860)
		tt.Advance(450 * time.Millisecond)

		rowRect := requireLayoutBound(t, tt, s.Downloads[0].Title, 1320, 860)
		listBand := ui.Rect{X: rowRect.X - 8, Y: rowRect.Y - 8, W: 700, H: rowRect.H + 36}

		s.DownloadSearch = "完全找不到这个任务"
		tt.Frame()
		emptyHeading := requireLayoutBound(t, tt, "没有匹配的下载", 1320, 860)
		emptyBand := ui.Rect{X: emptyHeading.X - 24, Y: emptyHeading.Y - 12, W: emptyHeading.W + 48, H: emptyHeading.H + 24}

		tt.Advance(40 * time.Millisecond)
		exit40 := countNonBackgroundPixels(tt.Image(), listBand, lightPalette.canvas)
		empty40 := countNonBackgroundPixels(tt.Image(), emptyBand, lightPalette.canvas)

		tt.Advance(110 * time.Millisecond) // 150ms total: 70ms into empty state's 180ms enter fade.
		midImg := cloneImage(tt.Image())

		tt.Advance(250 * time.Millisecond) // 400ms total: settled.
		settledImg := cloneImage(tt.Image())
		exitSettled := countNonBackgroundPixels(settledImg, listBand, lightPalette.canvas)
		emptySettled := countNonBackgroundPixels(settledImg, emptyBand, lightPalette.canvas)

		if exit40 < 150 {
			t.Fatalf("expected outgoing download list to fade out at 40ms, got %d pixels in %+v", exit40, listBand)
		}
		if empty40 != 0 {
			t.Fatalf("expected download empty state to wait behind 80ms stagger delay at 40ms, got %d pixels in %+v", empty40, emptyBand)
		}
		if exitSettled != 0 {
			t.Fatalf("expected outgoing download list ghost to clear after settle, got %d pixels", exitSettled)
		}
		if emptySettled < 150 {
			t.Fatalf("expected settled download empty heading pixels in %+v, got %d", emptyBand, emptySettled)
		}
		if midDiff := countDiffPixels(midImg, settledImg, emptyBand, 10); midDiff < 40 {
			t.Fatalf("expected download empty state still fading/entering at 150ms, got only %d diff pixels vs settled", midDiff)
		}

		// Clearing search exits empty state immediately (ExitDelay: -1) and brings back the list.
		if err := tt.Click("清除搜索"); err != nil {
			t.Fatalf("click 清除搜索: %v", err)
		}
		tt.Advance(35 * time.Millisecond)
		emptyExit35 := countNonBackgroundPixels(tt.Image(), emptyBand, lightPalette.canvas)
		emptyExitDiff := countDiffPixels(settledImg, tt.Image(), emptyBand, 10)
		tt.Advance(250 * time.Millisecond)
		emptyExitSettled := countNonBackgroundPixels(tt.Image(), emptyBand, lightPalette.canvas)
		if emptyExit35 < 20 || emptyExitDiff < 40 {
			t.Fatalf("expected empty state to exit immediately without delay at 35ms: pixels=%d diff=%d", emptyExit35, emptyExitDiff)
		}
		if emptyExitSettled != 0 {
			t.Fatalf("expected cleared empty state to leave 0 pixels, got %d", emptyExitSettled)
		}

		// 2. Episode library removing last episode triggers staggered empty state.
		es := uiFixture(t, "episodes")
		clearCatalogCovers(es)
		es.ReduceEffects = false
		es.LibraryID = es.Subscriptions[0].ID
		es.Downloads = []Download{
			{ID: "ep-only", AnimeID: es.Catalog[0].ID, Title: "[甲组] 星海旅记 - 01 [1080p].mkv", Episode: "01", Folder: es.Root, MB: 400, Progress: 1},
		}
		ett := newTestUI(t, es.view, 1320, 860)
		ett.Advance(450 * time.Millisecond)

		epRow := requireLayoutBound(t, ett, "第 1 集", 1320, 860)
		epBand := ui.Rect{X: epRow.X - 8, Y: epRow.Y - 8, W: 700, H: epRow.H + 16}

		es.Downloads = nil
		ett.Frame()
		epEmptyHeading := requireLayoutBound(t, ett, "还没有下载完成的剧集", 1320, 860)
		epEmptyBand := ui.Rect{X: epEmptyHeading.X - 24, Y: epEmptyHeading.Y - 12, W: epEmptyHeading.W + 48, H: epEmptyHeading.H + 24}

		ett.Advance(40 * time.Millisecond)
		epExit40 := countNonBackgroundPixels(ett.Image(), epBand, lightPalette.canvas)
		epEmpty40 := countNonBackgroundPixels(ett.Image(), epEmptyBand, lightPalette.canvas)
		ett.Advance(360 * time.Millisecond)
		epEmptySettled := countNonBackgroundPixels(ett.Image(), epEmptyBand, lightPalette.canvas)

		if epExit40 < 150 {
			t.Fatalf("expected outgoing episode list to fade out at 40ms, got %d pixels", epExit40)
		}
		if epEmpty40 != 0 {
			t.Fatalf("expected episode empty state to wait behind 80ms stagger delay at 40ms, got %d pixels", epEmpty40)
		}
		if epEmptySettled < 150 {
			t.Fatalf("expected settled episode empty state pixels, got %d", epEmptySettled)
		}
	})

	t.Run("reduced_motion_150ms_fade_dark_text200_and_resize_exempt", func(t *testing.T) {
		s := uiFixture(t, "downloads")
		clearCatalogCovers(s)
		s.Appearance = appearanceDark
		s.ReduceEffects = false
		s.Downloads = []Download{
			{ID: "rm-1", AnimeID: s.Catalog[0].ID, Title: "[甲组] 星海旅记 - 01 [1080p].mkv", Episode: "01", Folder: s.Root, MB: 400, Progress: 1},
		}
		tt := newTestUIWith(t, s.view, 1280, 860, ui.TesterOptions{Dark: true, Preferences: ui.Preferences{ReduceMotion: true, TextScale: 2}})
		tt.Advance(250 * time.Millisecond)

		// 1. Search empty under reduced motion: 150ms pure opacity fade, zero Y shift.
		s.DownloadSearch = "完全找不到"
		tt.Frame()
		if !tt.FramePending() {
			t.Fatal("expected reduced-motion 150ms fade to schedule frames for download search empty state")
		}
		emptyStart := requireLayoutBound(t, tt, "没有匹配的下载", 1280, 860)
		emptyBand := ui.Rect{X: emptyStart.X - 24, Y: emptyStart.Y - 12, W: emptyStart.W + 48, H: emptyStart.H + 24}
		img0 := cloneImage(tt.Image())

		tt.Advance(75 * time.Millisecond)
		if !tt.FramePending() {
			t.Fatal("expected reduced-motion download empty fade still active at 75ms")
		}
		emptyMid := requireLayoutBound(t, tt, "没有匹配的下载", 1280, 860)
		imgMid := cloneImage(tt.Image())

		tt.Advance(100 * time.Millisecond)
		if tt.FramePending() {
			t.Fatal("expected reduced-motion download empty fade to finish within 175ms")
		}
		emptySettled := requireLayoutBound(t, tt, "没有匹配的下载", 1280, 860)
		imgSettled := cloneImage(tt.Image())

		if d1 := countDiffPixels(img0, imgMid, emptyBand, 6); d1 < 80 {
			t.Fatalf("expected reduced-motion empty opacity progression 0ms -> 75ms, got %d diff pixels", d1)
		}
		if d2 := countDiffPixels(imgMid, imgSettled, emptyBand, 6); d2 < 80 {
			t.Fatalf("expected reduced-motion empty opacity progression 75ms -> settled, got %d diff pixels", d2)
		}
		if math.Abs(float64(emptyStart.Y-emptySettled.Y)) > 0.6 || math.Abs(float64(emptyMid.Y-emptySettled.Y)) > 0.6 {
			t.Fatalf("reduced-motion empty fade had spatial Y shift: start=%.2f mid=%.2f settled=%.2f", emptyStart.Y, emptyMid.Y, emptySettled.Y)
		}

		// Clear search -> restore list, then collapse and expand group under reduced motion (150ms pure fade on expand).
		s.DownloadSearch = ""
		tt.Frame()
		tt.Advance(200 * time.Millisecond)
		if err := tt.Click("收起 " + s.Catalog[0].Title); err != nil {
			t.Fatalf("collapse group under reduced motion: %v", err)
		}
		tt.Advance(200 * time.Millisecond)
		if err := tt.Click("展开 " + s.Catalog[0].Title); err != nil {
			t.Fatalf("expand group under reduced motion: %v", err)
		}
		if !tt.FramePending() {
			t.Fatal("expected reduced-motion 150ms pure opacity fade when expanding collapsed download group")
		}
		rowStart := requireLayoutBound(t, tt, s.Downloads[0].Title, 1280, 860)
		rowBand := ui.Rect{X: rowStart.X - 8, Y: rowStart.Y - 8, W: rowStart.W + 16, H: rowStart.H + 16}
		exp0 := cloneImage(tt.Image())
		tt.Advance(75 * time.Millisecond)
		rowMid := requireLayoutBound(t, tt, s.Downloads[0].Title, 1280, 860)
		expMid := cloneImage(tt.Image())
		tt.Advance(100 * time.Millisecond)
		if tt.FramePending() {
			t.Fatal("expected reduced-motion group expand fade to finish within 175ms")
		}
		rowSettled := requireLayoutBound(t, tt, s.Downloads[0].Title, 1280, 860)
		expSettled := cloneImage(tt.Image())
		if d1 := countDiffPixels(exp0, expMid, rowBand, 6); d1 < 80 {
			t.Fatalf("expected reduced-motion group expand fade 0ms -> 75ms, got %d diff pixels", d1)
		}
		if d2 := countDiffPixels(expMid, expSettled, rowBand, 6); d2 < 80 {
			t.Fatalf("expected reduced-motion group expand fade 75ms -> settled, got %d diff pixels", d2)
		}
		if math.Abs(float64(rowStart.Y-rowSettled.Y)) > 0.6 || math.Abs(float64(rowMid.Y-rowSettled.Y)) > 0.6 {
			t.Fatalf("reduced-motion group expand had spatial Y shift: start=%.2f mid=%.2f settled=%.2f", rowStart.Y, rowMid.Y, rowSettled.Y)
		}

		// 2. Window resize exemption under normal motion: simultaneous search-empty settles immediately with no pending frames.
		rs := uiFixture(t, "downloads")
		clearCatalogCovers(rs)
		rs.Appearance = appearanceDark
		rs.ReduceEffects = false
		rs.Downloads = []Download{
			{ID: "rs-1", AnimeID: rs.Catalog[0].ID, Title: "[甲组] 星海旅记 - 01 [1080p].mkv", Episode: "01", Folder: rs.Root, MB: 400, Progress: 1},
		}
		rtt := newTestUIWith(t, rs.view, 1120, 760, ui.TesterOptions{Dark: true})
		rtt.Advance(450 * time.Millisecond)

		rs.DownloadSearch = "完全找不到"
		rtt.SetSize(1240, 760)
		resizeHeading := requireLayoutBound(t, rtt, "没有匹配的下载", 1240, 760)
		pendingOnResize := rtt.FramePending()
		rtt.Advance(450 * time.Millisecond)
		afterHeading := requireLayoutBound(t, rtt, "没有匹配的下载", 1240, 760)
		if math.Abs(float64(resizeHeading.Y-afterHeading.Y)) > 0.6 {
			t.Fatalf("window resize did not exempt empty-state transition: resizeY=%.2f afterY=%.2f", resizeHeading.Y, afterHeading.Y)
		}
		if pendingOnResize {
			t.Fatal("expected window resize to exempt download list/empty transition without pending frames")
		}
	})
}

func nonBackgroundCenterX(img image.Image, rect ui.Rect, bg ui.Color) (float64, int) {
	b := image.Rect(int(rect.X), int(rect.Y), int(rect.X+rect.W), int(rect.Y+rect.H)).Intersect(img.Bounds())
	var sumX float64
	var count int
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
			dr := int(c.R) - int(bg.R)
			dg := int(c.G) - int(bg.G)
			db := int(c.B) - int(bg.B)
			if dr < 0 {
				dr = -dr
			}
			if dg < 0 {
				dg = -dg
			}
			if db < 0 {
				db = -db
			}
			if dr > 12 || dg > 12 || db > 12 {
				sumX += float64(x)
				count++
			}
		}
	}
	if count == 0 {
		return 0, 0
	}
	return sumX / float64(count), count
}

func TestUITrackerDialogContinuityNavigationEditorsAndPagination(t *testing.T) {
	renderedCenterX := func(t *testing.T, tt *ui.Tester, label string, bg ui.Color, padX float32, minInk int) float64 {
		t.Helper()
		box, ok := tt.Find(label)
		if !ok {
			t.Fatalf("element %q not found; texts=%q", label, tt.Texts())
		}
		probe := ui.Rect{X: box.X - padX, Y: box.Y - 2, W: box.W + padX*2, H: box.H + 4}
		cx, ink := nonBackgroundCenterX(tt.Image(), probe, bg)
		if ink < minInk {
			t.Fatalf("element %q at %+v had only %d ink pixels (want >= %d)", label, box, ink, minInk)
		}
		return cx
	}
	renderedCenterY := func(t *testing.T, tt *ui.Tester, label string, bg ui.Color, minInk int) float64 {
		t.Helper()
		box, ok := tt.Find(label)
		if !ok {
			t.Fatalf("element %q not found; texts=%q", label, tt.Texts())
		}
		probe := ui.Rect{X: box.X - 2, Y: box.Y - 2, W: box.W + 4, H: box.H + 4}
		cy, ink := nonBackgroundCenterY(tt.Image(), probe, bg)
		if ink < minInk {
			t.Fatalf("element %q at %+v had only %d ink pixels (want >= %d)", label, box, ink, minInk)
		}
		return cy
	}

	t.Run("overview_to_detail_directional_slide_focus_handoff_and_keyboard_speed", func(t *testing.T) {
		s := uiFixture(t, "settings")
		s.showAdvancedSettings = false
		s.ReduceEffects = false
		s.trackerAutomatic = trackers.List{URLs: []string{"udp://auto.example:1337/announce"}}
		s.TrackerLists = []core.TrackerList{
			{URL: "https://lists.example/list-01.txt", Trackers: []string{"https://t1.example/announce"}, FetchedAt: time.Now()},
			{URL: "https://lists.example/list-02.txt", Trackers: []string{"https://t2.example/announce"}, FetchedAt: time.Now()},
		}
		s.openTrackerManager()
		tt := newTestUI(t, s.view, 1120, 780)
		tt.Advance(400 * time.Millisecond)

		// Pointer forward navigation: overview -> list-01 detail.
		if err := tt.Click("查看 https://lists.example/list-01.txt"); err != nil {
			t.Fatalf("click list-01 details: %v", err)
		}
		draft := s.trackerManager
		if draft.selectedList != "https://lists.example/list-01.txt" || draft.nav.dir != 1 || draft.nav.keyboard {
			t.Fatalf("expected pointer forward nav dir=1 keyboard=false, got selected=%q nav=%+v", draft.selectedList, draft.nav)
		}
		if !tt.Focused("返回下载来源") {
			t.Fatal("expected focus to hand off to 返回下载来源")
		}
		tt.Advance(60 * time.Millisecond)
		if !tt.FramePending() {
			t.Fatal("expected pointer overview -> detail transition to animate mid-flight at 60ms")
		}
		fwdMidX := renderedCenterX(t, tt, "返回下载来源", lightPalette.dialogSurface, 20, 20)
		tt.Advance(140 * time.Millisecond)
		if !tt.FramePending() {
			t.Fatal("expected pointer 280ms spring navigation to remain active at 200ms")
		}
		tt.Advance(600 * time.Millisecond)
		if tt.FramePending() {
			t.Fatal("expected pointer overview -> detail transition to settle within 800ms")
		}
		fwdSettledX := renderedCenterX(t, tt, "返回下载来源", lightPalette.dialogSurface, 20, 20)
		if fwdMidX <= fwdSettledX+2.0 {
			t.Fatalf("expected forward detail view to enter from the right (+X): midX=%.2f settledX=%.2f", fwdMidX, fwdSettledX)
		}
		ptrDelta60 := fwdMidX - fwdSettledX

		// Pointer backward navigation: list-01 detail -> overview.
		if err := tt.Click("返回下载来源"); err != nil {
			t.Fatalf("click back-to-lists: %v", err)
		}
		if draft.selectedList != "" || draft.nav.dir != -1 || draft.nav.keyboard {
			t.Fatalf("expected pointer reverse nav dir=-1 keyboard=false, got selected=%q nav=%+v", draft.selectedList, draft.nav)
		}
		if !tt.Focused("查看 https://lists.example/list-01.txt") {
			t.Fatal("expected focus to restore to triggering list button")
		}
		tt.Advance(60 * time.Millisecond)
		if !tt.FramePending() {
			t.Fatal("expected pointer detail -> overview transition to animate mid-flight at 60ms")
		}
		backMidX := renderedCenterX(t, tt, "查找下载来源", lightPalette.dialogSurface, 20, 30)
		tt.Advance(740 * time.Millisecond)
		if tt.FramePending() {
			t.Fatal("expected pointer detail -> overview transition to settle within 800ms")
		}
		backSettledX := renderedCenterX(t, tt, "查找下载来源", lightPalette.dialogSurface, 20, 30)
		if backMidX >= backSettledX-2.0 {
			t.Fatalf("expected reverse overview title to enter from the left (-X): midX=%.2f settledX=%.2f", backMidX, backSettledX)
		}

		// Keyboard navigation (Tab/Shift+Tab to establish FocusVisible on list-01 button, then Enter): faster 200ms keyboard spring.
		tt.Key(0, ui.KeyTab)
		tt.Key(ui.Shift, ui.KeyTab)
		if !tt.Focused("查看 https://lists.example/list-01.txt") {
			t.Fatal("expected keyboard focus on list-01 button")
		}
		tt.Key(0, ui.KeyEnter)
		if draft.selectedList != "https://lists.example/list-01.txt" || !draft.nav.keyboard || draft.nav.dir != 1 {
			t.Fatalf("expected keyboard forward nav dir=1 keyboard=true, got selected=%q nav=%+v", draft.selectedList, draft.nav)
		}
		if !tt.Focused("返回下载来源") {
			t.Fatal("expected keyboard open to focus 返回下载来源")
		}
		tt.Advance(60 * time.Millisecond)
		kbdMidX := renderedCenterX(t, tt, "返回下载来源", lightPalette.dialogSurface, 20, 20)
		tt.Advance(600 * time.Millisecond)
		if tt.FramePending() {
			t.Fatal("expected keyboard view transition to settle within 660ms")
		}
		kbdDelta60 := kbdMidX - fwdSettledX
		if kbdDelta60 >= ptrDelta60-0.5 {
			t.Fatalf("expected faster keyboard spring (200ms) to be closer to settled at 60ms than pointer spring (280ms): kbdDelta=%.2f ptrDelta=%.2f", kbdDelta60, ptrDelta60)
		}

		// Deleting the opened subscription returns to overview and safely falls back focus to Dipper 推荐清单.
		if err := tt.Click("删除订阅"); err != nil {
			t.Fatalf("click remove-list: %v", err)
		}
		if draft.selectedList != "" || len(draft.lists) != 1 {
			t.Fatalf("expected remove-list to return to overview with 1 list left, got selected=%q len=%d", draft.selectedList, len(draft.lists))
		}
		if !tt.Focused("查看 Dipper 推荐清单") {
			t.Fatal("expected focus fallback to Dipper 推荐清单 after deleting subscription")
		}
		tt.Advance(400 * time.Millisecond)
	})

	t.Run("inline_editors_and_preview_collapse_smoothly_with_focus_handoff", func(t *testing.T) {
		s := uiFixture(t, "settings")
		s.ReduceEffects = false
		s.ExtraTrackers = "udp://manual-1.example:1337/announce"
		s.trackerAutomatic = trackers.List{URLs: []string{"udp://auto.example:1337/announce"}}
		s.openTrackerManager()
		tt := newTestUI(t, s.view, 1120, 820)
		tt.Advance(400 * time.Millisecond)

		beforeManualY := renderedCenterY(t, tt, "手动添加的地址", lightPalette.dialogSurface, 25)

		// Open subscription editor: focuses input and smoothly glides manual section downward.
		if err := tt.Click("订阅清单"); err != nil {
			t.Fatalf("click add-tracker-list: %v", err)
		}
		if !tt.Focused("在线清单链接") {
			t.Fatal("expected focus to move to 在线清单链接 input")
		}
		tt.Advance(70 * time.Millisecond)
		if !tt.FramePending() {
			t.Fatal("expected subscription editor collapse expand to animate mid-flight at 70ms")
		}
		midManualY := renderedCenterY(t, tt, "手动添加的地址", lightPalette.dialogSurface, 25)
		// Focused text inputs keep a blinking caret timer, so settle the spring by advancing 750ms.
		tt.Advance(750 * time.Millisecond)
		settledManualY := renderedCenterY(t, tt, "手动添加的地址", lightPalette.dialogSurface, 25)
		if settledManualY <= beforeManualY+50 {
			t.Fatalf("expected subscription editor to push manual section down >50 DIP: before=%.2f settled=%.2f", beforeManualY, settledManualY)
		}
		if !(midManualY > beforeManualY+4 && midManualY < settledManualY-4) {
			t.Fatalf("expected manual section to glide smoothly mid-flight: before=%.2f mid=%.2f settled=%.2f", beforeManualY, midManualY, settledManualY)
		}

		// Preview result expands smoothly and pushes manual section further down.
		s.trackerManager.preview = core.TrackerList{
			URL:      "https://lists.example/preview.txt",
			Trackers: []string{"https://p1.example/announce", "https://p2.example/announce", "https://p3.example/announce"},
		}
		tt.Frame()
		tt.Advance(70 * time.Millisecond)
		if !tt.FramePending() {
			t.Fatal("expected subscription preview collapse expand to animate mid-flight at 70ms")
		}
		midPreviewY := renderedCenterY(t, tt, "手动添加的地址", lightPalette.dialogSurface, 25)
		tt.Advance(750 * time.Millisecond)
		settledPreviewY := renderedCenterY(t, tt, "手动添加的地址", lightPalette.dialogSurface, 25)
		if settledPreviewY <= settledManualY+40 {
			t.Fatalf("expected preview block to push manual section further down: before=%.2f settled=%.2f", settledManualY, settledPreviewY)
		}
		if !(midPreviewY > settledManualY+4 && midPreviewY < settledPreviewY-4) {
			t.Fatalf("expected preview block to glide smoothly mid-flight: before=%.2f mid=%.2f settled=%.2f", settledManualY, midPreviewY, settledPreviewY)
		}

		// Cancel subscription editor: restores focus to 订阅清单 and glides manual section back up.
		if err := tt.Click("取消编辑"); err != nil {
			t.Fatalf("click cancel-tracker-list: %v", err)
		}
		if !tt.Focused("订阅清单") {
			t.Fatal("expected cancel subscription editor to restore focus to 订阅清单")
		}
		tt.Advance(750 * time.Millisecond)
		restoredManualY := renderedCenterY(t, tt, "手动添加的地址", lightPalette.dialogSurface, 25)
		if math.Abs(restoredManualY-beforeManualY) > 1.5 {
			t.Fatalf("expected manual section to return to baseline Y: before=%.2f restored=%.2f", beforeManualY, restoredManualY)
		}

		// Open manual tracker editor: focuses 下载来源地址 textarea and animates collapse open.
		if err := tt.Click("添加地址"); err != nil {
			t.Fatalf("click add-tracker-server: %v", err)
		}
		if !tt.Focused("下载来源地址") {
			t.Fatal("expected opening manual editor to focus 下载来源地址")
		}
		tt.Advance(50 * time.Millisecond)
		if !tt.FramePending() {
			t.Fatal("expected manual editor expand to animate mid-flight at 50ms")
		}
		earlyImg := cloneImage(tt.Image())
		tt.Advance(750 * time.Millisecond)
		confirmRect, ok := tt.Find("添加到列表")
		if !ok || confirmRect.W <= 0 || confirmRect.H <= 0 {
			t.Fatalf("expected settled 添加到列表 button with non-zero bounds, got ok=%v rect=%+v", ok, confirmRect)
		}
		confirmBand := ui.Rect{X: confirmRect.X - 4, Y: confirmRect.Y - 4, W: confirmRect.W + 8, H: confirmRect.H + 8}
		earlyInk := countNonBackgroundPixels(earlyImg, confirmBand, lightPalette.dialogSurface)
		settledInk := countNonBackgroundPixels(tt.Image(), confirmBand, lightPalette.dialogSurface)
		if settledInk < 150 || earlyInk >= settledInk/2 {
			t.Fatalf("expected manual editor bottom button to reveal via smooth height collapse: earlyInk=%d settledInk=%d", earlyInk, settledInk)
		}
		if err := tt.Click("取消编辑"); err != nil {
			t.Fatalf("click cancel-tracker-server: %v", err)
		}
		if !tt.Focused("添加地址") {
			t.Fatal("expected canceling manual editor to restore focus to 添加地址")
		}
	})

	t.Run("removed_toggle_row_delete_and_pagination_continuity", func(t *testing.T) {
		s := uiFixture(t, "settings")
		s.ReduceEffects = false
		addresses := make([]string, 12)
		for i := range addresses {
			addresses[i] = fmt.Sprintf("https://addr-%02d.example/announce", i+1)
		}
		for i := 1; i <= 6; i++ {
			s.TrackerLists = append(s.TrackerLists, core.TrackerList{
				URL:       fmt.Sprintf("https://lists.example/list-%02d.txt", i),
				Trackers:  addresses,
				FetchedAt: time.Now(),
			})
		}
		s.openTrackerManager()
		tt := newTestUI(t, s.view, 1120, 860)
		tt.Advance(400 * time.Millisecond)

		searchBefore, ok := tt.Find("搜索清单")
		if !ok {
			t.Fatal("list search field not found")
		}
		uiScrollTo(t, tt, "清单下一页")

		// Overview list pagination forward: page 2 enters from right while search stays stationary.
		// Probe the row's action button with padX=0 so full-width title columns do not bleed across
		// the row gap into neighboring controls or overlap exiting captions from the previous page.
		if err := tt.Click("清单下一页"); err != nil {
			t.Fatalf("click next list page: %v", err)
		}
		tt.Advance(60 * time.Millisecond)
		if !tt.FramePending() {
			t.Fatal("expected list pagination forward to animate mid-flight at 60ms")
		}
		listNextMidBox, ok := tt.Find("list-05.txt")
		if !ok {
			t.Fatal("list-05.txt not found mid-transition")
		}
		listNextMidX := renderedCenterX(t, tt, "查看 https://lists.example/list-05.txt", lightPalette.dialogSurface, 0, 20)
		searchMid, _ := tt.Find("搜索清单")
		if math.Abs(float64(searchMid.X-searchBefore.X)) > 0.6 {
			t.Fatalf("expected search field outside page-host to stay stationary: beforeX=%.2f midX=%.2f", searchBefore.X, searchMid.X)
		}
		tt.Advance(360 * time.Millisecond)
		listNextSettledBox, ok := tt.Find("list-05.txt")
		if !ok {
			t.Fatal("list-05.txt not found after settle")
		}
		listNextSettledX := renderedCenterX(t, tt, "查看 https://lists.example/list-05.txt", lightPalette.dialogSurface, 0, 20)
		if listNextMidBox.X <= listNextSettledBox.X+4.0 || listNextMidX <= listNextSettledX+2.0 {
			t.Fatalf("expected next list page to enter from the right (+X): boxX=%.2f->%.2f midX=%.2f settledX=%.2f", listNextMidBox.X, listNextSettledBox.X, listNextMidX, listNextSettledX)
		}

		// Overview list pagination backward: page 1 enters from left.
		if err := tt.Click("清单上一页"); err != nil {
			t.Fatalf("click previous list page: %v", err)
		}
		tt.Advance(60 * time.Millisecond)
		if !tt.FramePending() {
			t.Fatal("expected list pagination backward to animate mid-flight at 60ms")
		}
		listPrevMidBox, ok := tt.Find("list-01.txt")
		if !ok {
			t.Fatal("list-01.txt not found mid-transition")
		}
		listPrevMidX := renderedCenterX(t, tt, "查看 https://lists.example/list-01.txt", lightPalette.dialogSurface, 0, 20)
		tt.Advance(360 * time.Millisecond)
		listPrevSettledBox, ok := tt.Find("list-01.txt")
		if !ok {
			t.Fatal("list-01.txt not found after settle")
		}
		listPrevSettledX := renderedCenterX(t, tt, "查看 https://lists.example/list-01.txt", lightPalette.dialogSurface, 0, 20)
		if listPrevMidBox.X >= listPrevSettledBox.X-4.0 || listPrevMidX >= listPrevSettledX-2.0 {
			t.Fatalf("expected previous list page to enter from the left (-X): boxX=%.2f->%.2f midX=%.2f settledX=%.2f", listPrevMidBox.X, listPrevSettledBox.X, listPrevMidX, listPrevSettledX)
		}

		// Open list-01 detail and verify address pagination, row delete glide, and removed toggle transition.
		uiClick(t, tt, "查看 https://lists.example/list-01.txt")
		tt.Advance(150 * time.Millisecond)
		uiScrollTo(t, tt, "地址下一页")

		if err := tt.Click("地址下一页"); err != nil {
			t.Fatalf("click next address page: %v", err)
		}
		tt.Advance(60 * time.Millisecond)
		if !tt.FramePending() {
			t.Fatal("expected address pagination forward to animate mid-flight at 60ms")
		}
		addrNextMidX := renderedCenterX(t, tt, addresses[8], lightPalette.dialogSurface, 20, 25)
		tt.Advance(360 * time.Millisecond)
		addrNextSettledX := renderedCenterX(t, tt, addresses[8], lightPalette.dialogSurface, 20, 25)
		if addrNextMidX <= addrNextSettledX+2.0 {
			t.Fatalf("expected next address page to enter from the right (+X): midX=%.2f settledX=%.2f", addrNextMidX, addrNextSettledX)
		}

		uiClick(t, tt, "地址上一页")
		tt.Advance(150 * time.Millisecond)
		uiScrollTo(t, tt, "删除 "+addresses[0])

		// Delete first address: removed-toggle appears while second row glides smoothly rather than jumping.
		beforeRow1Y := renderedCenterY(t, tt, addresses[1], lightPalette.dialogSurface, 25)
		if err := tt.Click("删除 " + addresses[0]); err != nil {
			t.Fatalf("delete first address: %v", err)
		}
		tt.Advance(60 * time.Millisecond)
		if !tt.FramePending() {
			t.Fatal("expected address deletion and neighbor reflow to animate mid-flight at 60ms")
		}
		midRow1Y := renderedCenterY(t, tt, addresses[1], lightPalette.dialogSurface, 25)
		tt.Advance(380 * time.Millisecond)
		settledRow1Y := renderedCenterY(t, tt, addresses[1], lightPalette.dialogSurface, 25)
		// Deleting addresses[0] removes a row while adding the removed-toggle bar above, so capture net movement smoothly.
		if math.Abs(settledRow1Y-beforeRow1Y) > 6 {
			low, high := min(beforeRow1Y, settledRow1Y), max(beforeRow1Y, settledRow1Y)
			if !(midRow1Y > low+1.5 && midRow1Y < high-1.5) {
				t.Fatalf("expected remaining address row to glide smoothly mid-flight: before=%.2f mid=%.2f settled=%.2f", beforeRow1Y, midRow1Y, settledRow1Y)
			}
		}

		// Delete second address (now removed-toggle is already visible): addresses[2] strictly glides upward!
		beforeRow2Y := renderedCenterY(t, tt, addresses[2], lightPalette.dialogSurface, 25)
		if err := tt.Click("删除 " + addresses[1]); err != nil {
			t.Fatalf("delete second address: %v", err)
		}
		tt.Advance(60 * time.Millisecond)
		if !tt.FramePending() {
			t.Fatal("expected second address deletion to animate row reflow mid-flight at 60ms")
		}
		midRow2Y := renderedCenterY(t, tt, addresses[2], lightPalette.dialogSurface, 25)
		tt.Advance(380 * time.Millisecond)
		settledRow2Y := renderedCenterY(t, tt, addresses[2], lightPalette.dialogSurface, 25)
		if settledRow2Y >= beforeRow2Y-20 {
			t.Fatalf("expected deleting second address to shift third address up >20 DIP: before=%.2f settled=%.2f", beforeRow2Y, settledRow2Y)
		}
		if !(midRow2Y > settledRow2Y+2.0 && midRow2Y < beforeRow2Y-2.0) {
			t.Fatalf("expected third address row to glide smoothly upward: before=%.2f mid=%.2f settled=%.2f", beforeRow2Y, midRow2Y, settledRow2Y)
		}

		// Toggle to removed addresses: directional forward slide (+X -> 0).
		// Sample at 140ms (just after the 130ms exit of the search bar above finishes) so only the entering view is measured.
		uiScrollTo(t, tt, "已删除的地址（2）")
		if err := tt.Click("已删除的地址（2）"); err != nil {
			t.Fatalf("click show-removed: %v", err)
		}
		tt.Advance(140 * time.Millisecond)
		if !tt.FramePending() {
			t.Fatal("expected removed-addresses view switch to animate mid-flight at 140ms")
		}
		remMidX := renderedCenterX(t, tt, addresses[0], lightPalette.dialogSurface, 0, 25)
		tt.Advance(650 * time.Millisecond)
		remSettledX := renderedCenterX(t, tt, addresses[0], lightPalette.dialogSurface, 0, 25)
		if remMidX <= remSettledX+1.0 {
			t.Fatalf("expected removed addresses view to enter from the right (+X): midX=%.2f settledX=%.2f", remMidX, remSettledX)
		}

		// Toggle back to active addresses: directional reverse slide (-X -> 0).
		// Measure addresses[4], which lies below the 2 exiting removed rows so there is zero overlap at 60ms.
		if err := tt.Click("查看现有地址"); err != nil {
			t.Fatalf("click back to active addresses: %v", err)
		}
		tt.Advance(60 * time.Millisecond)
		if !tt.FramePending() {
			t.Fatal("expected return to active addresses to animate mid-flight at 60ms")
		}
		actMidX := renderedCenterX(t, tt, addresses[4], lightPalette.dialogSurface, 0, 25)
		tt.Advance(650 * time.Millisecond)
		actSettledX := renderedCenterX(t, tt, addresses[4], lightPalette.dialogSurface, 0, 25)
		if actMidX >= actSettledX-2.0 {
			t.Fatalf("expected active addresses view to enter from the left (-X): midX=%.2f settledX=%.2f", actMidX, actSettledX)
		}
	})

	t.Run("dark_text200_reduced_motion_150ms_fade_and_resize_exempt", func(t *testing.T) {
		s := uiFixture(t, "settings")
		s.Appearance = appearanceDark
		s.ReduceEffects = false
		addresses := make([]string, 10)
		for i := range addresses {
			addresses[i] = fmt.Sprintf("https://rm-%02d.example/announce", i+1)
		}
		s.trackerAutomatic = trackers.List{URLs: addresses}
		s.openTrackerManager()
		tt := newTestUIWith(t, s.view, 1240, 860, ui.TesterOptions{Dark: true, Preferences: ui.Preferences{ReduceMotion: true, TextScale: 2}})
		tt.Advance(250 * time.Millisecond)

		// 1. Overview -> detail under reduced motion: 150ms pure opacity fade, zero horizontal shift, focus handed off.
		if err := tt.Click("查看 Dipper 推荐清单"); err != nil {
			t.Fatalf("click automatic list under reduced motion: %v", err)
		}
		if !tt.Focused("返回下载来源") {
			t.Fatal("expected focus handoff under reduced motion")
		}
		if !tt.FramePending() {
			t.Fatal("expected reduced-motion 150ms fade to schedule frames on overview -> detail")
		}
		backStart, ok := tt.Find("返回下载来源")
		if !ok {
			t.Fatal("返回下载来源 not found on transition start")
		}
		backBand := ui.Rect{X: backStart.X - 8, Y: backStart.Y - 8, W: backStart.W + 16, H: backStart.H + 16}
		img0 := cloneImage(tt.Image())

		tt.Advance(75 * time.Millisecond)
		if !tt.FramePending() {
			t.Fatal("expected reduced-motion detail fade still active at 75ms")
		}
		backMid, _ := tt.Find("返回下载来源")
		imgMid := cloneImage(tt.Image())

		tt.Advance(100 * time.Millisecond)
		if tt.FramePending() {
			t.Fatal("expected reduced-motion detail fade to settle within 175ms")
		}
		backSettled, _ := tt.Find("返回下载来源")
		imgSettled := cloneImage(tt.Image())

		if d1 := countDiffPixels(img0, imgMid, backBand, 6); d1 < 40 {
			t.Fatalf("expected reduced-motion opacity progression 0ms -> 75ms, got %d diff pixels", d1)
		}
		if d2 := countDiffPixels(imgMid, imgSettled, backBand, 6); d2 < 25 {
			t.Fatalf("expected reduced-motion opacity progression 75ms -> settled, got %d diff pixels", d2)
		}
		if math.Abs(float64(backStart.X-backSettled.X)) > 0.6 || math.Abs(float64(backMid.X-backSettled.X)) > 0.6 {
			t.Fatalf("reduced-motion detail transition shifted horizontally: start=%.2f mid=%.2f settled=%.2f", backStart.X, backMid.X, backSettled.X)
		}

		// 2. Pagination under reduced motion: 150ms pure opacity fade, zero horizontal shift.
		uiScrollTo(t, tt, "地址下一页")
		if err := tt.Click("地址下一页"); err != nil {
			t.Fatalf("click next address page under reduced motion: %v", err)
		}
		if !tt.FramePending() {
			t.Fatal("expected reduced-motion 150ms fade on address pagination")
		}
		addrStart, ok := tt.Find(addresses[8])
		if !ok {
			t.Fatalf("page 2 address %q not found", addresses[8])
		}
		addrBand := ui.Rect{X: addrStart.X - 6, Y: addrStart.Y - 6, W: addrStart.W + 12, H: addrStart.H + 12}
		pImg0 := cloneImage(tt.Image())
		tt.Advance(75 * time.Millisecond)
		addrMid, _ := tt.Find(addresses[8])
		pImgMid := cloneImage(tt.Image())
		tt.Advance(100 * time.Millisecond)
		if tt.FramePending() {
			t.Fatal("expected reduced-motion pagination fade to finish within 175ms")
		}
		addrSettled, _ := tt.Find(addresses[8])
		pImgSettled := cloneImage(tt.Image())
		if d1 := countDiffPixels(pImg0, pImgMid, addrBand, 6); d1 < 40 {
			t.Fatalf("expected reduced-motion pagination opacity progression 0ms -> 75ms, got %d diff pixels", d1)
		}
		if d2 := countDiffPixels(pImgMid, pImgSettled, addrBand, 6); d2 < 20 {
			t.Fatalf("expected reduced-motion pagination opacity progression 75ms -> settled, got %d diff pixels", d2)
		}
		if math.Abs(float64(addrStart.X-addrSettled.X)) > 0.6 || math.Abs(float64(addrMid.X-addrSettled.X)) > 0.6 {
			t.Fatalf("reduced-motion pagination shifted horizontally: start=%.2f mid=%.2f settled=%.2f", addrStart.X, addrMid.X, addrSettled.X)
		}

		// 3. Window resize exemption under normal motion: cancels navigation immediately with zero horizontal drift.
		rs := uiFixture(t, "settings")
		rs.Appearance = appearanceDark
		rs.ReduceEffects = false
		rs.trackerAutomatic = trackers.List{URLs: addresses}
		rs.openTrackerManager()
		rtt := newTestUIWith(t, rs.view, 1120, 760, ui.TesterOptions{Dark: true})
		rtt.Advance(750 * time.Millisecond)

		rs.trackerManager.selectList(automaticTrackerList)
		rtt.SetSize(1240, 780)
		if rs.trackerManager.nav.dir != 0 || !rs.trackerManager.nav.fadeStarted.IsZero() {
			t.Fatalf("expected window resize to cancel tracker view navigation, got nav=%+v", rs.trackerManager.nav)
		}
		resizeX := renderedCenterX(t, rtt, "返回下载来源", darkPalette.dialogSurface, 12, 20)
		pendingOnResize := rtt.FramePending()
		rtt.Advance(750 * time.Millisecond)
		afterX := renderedCenterX(t, rtt, "返回下载来源", darkPalette.dialogSurface, 12, 20)
		if math.Abs(resizeX-afterX) > 0.6 {
			t.Fatalf("window resize did not exempt tracker view slide: resizeX=%.2f afterX=%.2f", resizeX, afterX)
		}
		if pendingOnResize {
			t.Fatal("expected window resize to leave no pending animation frame")
		}
	})
}

func dialogPanelSurfaceCenterY(img, base *image.RGBA, probe, scrimSample ui.Rect) (float64, int) {
	sampleBounds := image.Rect(int(scrimSample.X), int(scrimSample.Y), int(scrimSample.X+scrimSample.W), int(scrimSample.Y+scrimSample.H)).Intersect(img.Bounds())
	const scrimLuma = 22.0
	var baseSum, curSum float64
	sampleN := 0
	for y := sampleBounds.Min.Y; y < sampleBounds.Max.Y; y++ {
		for x := sampleBounds.Min.X; x < sampleBounds.Max.X; x++ {
			b := color.NRGBAModel.Convert(base.At(x, y)).(color.NRGBA)
			c := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
			baseSum += float64(int(b.R)+int(b.G)+int(b.B)) / 3.0
			curSum += float64(int(c.R)+int(c.G)+int(c.B)) / 3.0
			sampleN++
		}
	}
	scrimAlpha := 0.0
	if sampleN > 0 {
		avgBase := baseSum / float64(sampleN)
		avgCur := curSum / float64(sampleN)
		if denom := avgBase - scrimLuma; denom > 1 {
			scrimAlpha = max(0, min(1, (avgBase-avgCur)/denom))
		}
	}
	bounds := image.Rect(int(probe.X), int(probe.Y), int(probe.X+probe.W), int(probe.Y+probe.H)).Intersect(img.Bounds())
	firstRow, lastRow := -1, -1
	totalCount := 0
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		rowHits := 0
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			b := color.NRGBAModel.Convert(base.At(x, y)).(color.NRGBA)
			c := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
			baseLuma := float64(int(b.R)+int(b.G)+int(b.B)) / 3.0
			curLuma := float64(int(c.R)+int(c.G)+int(c.B)) / 3.0
			expected := baseLuma*(1-scrimAlpha) + scrimLuma*scrimAlpha
			if math.Abs(curLuma-expected) >= 6 {
				rowHits++
			}
		}
		if rowHits >= 80 {
			if firstRow < 0 {
				firstRow = y
			}
			lastRow = y
			totalCount += rowHits
		}
	}
	if firstRow < 0 {
		return 0, 0
	}
	return float64(firstRow+lastRow) / 2.0, totalCount
}

func TestUIFilesDialogExpandsFromMeasuredTrigger(t *testing.T) {
	s := uiFixture(t, "downloads")
	s.ReduceEffects = false
	s.Downloads = s.Downloads[2:3]
	s.Engine = &filesTestEngine{}
	updates := make(chan func(), 2)
	s.Update = func(fn func()) { updates <- fn }
	s.Appearance = appearanceLight
	tt := newTestUI(t, s.view, 1320, 860)
	tt.Advance(500 * time.Millisecond)
	closed := cloneImage(tt.Image())
	trigger := requireLayoutBound(t, tt, "查看文件", 1320, 860)
	if err := tt.Click("查看文件"); err != nil {
		t.Fatal(err)
	}
	if !s.FilesOpen || !tt.Focused("关闭文件列表") {
		t.Fatal("file dialog did not open and move focus to its close button")
	}
	first := cloneImage(tt.Image())
	tt.Advance(350 * time.Millisecond)
	panel := s.filesDialogNav.lastPanelRect
	probe := ui.Rect{X: 430, Y: 388, W: 80, H: 48}
	if count := countColorNearPixels(tt.Image(), probe, lightPalette.dialogSurface, 8); count < 2200 {
		t.Fatalf("test probe missed the settled dialog: %d pixels (panel %+v), center %v", count, panel, tt.Image().At(470, 412))
	}
	if count := countDiffPixels(first, closed, probe, 18); count > 100 {
		t.Fatalf("opening changed the final interior on the first frame: %d pixels (trigger %+v)", count, trigger)
	}
	tt.Key(0, ui.KeyEscape)
	if s.FilesOpen || !tt.Focused("查看文件") {
		t.Fatal("Escape did not close the file list and return focus to its trigger")
	}
	tt.Advance(75 * time.Millisecond)
	closing := s.filesPanelMotion.shown.box
	if closing.W <= trigger.W || closing.W >= panel.W {
		t.Fatalf("closing dialog did not travel between the panel and trigger: frame %+v, panel %+v, trigger %+v", closing, panel, trigger)
	}
	tt.Key(0, ui.KeyEnter)
	if !s.FilesOpen || s.filesPanelMotion.shown.box != closing || !tt.Focused("关闭文件列表") {
		t.Fatalf("reopening did not use the visible closing frame at %+v", closing)
	}
}

func TestUIFilesDialogKeepsItsPositionWhenResultsArriveDuringOpening(t *testing.T) {
	tt, s, deliver := openFilesDialogWithPendingResults(t, false)
	tt.Advance(200 * time.Millisecond)
	before := visibleFilesPanelBox(s)
	deliver()
	tt.Frame()
	if after := visibleFilesPanelBox(s); after != before {
		t.Fatalf("file results moved the opening dialog on arrival: before %+v, after %+v", before, after)
	}
	tt.Advance(17 * time.Millisecond)
	if after := visibleFilesPanelBox(s); after.H < before.H || after.H-before.H > 55 {
		t.Fatalf("the next frame jumped toward the loaded height: before %+v, after %+v", before, after)
	}
	checkSettledFilesPanel(t, tt, s, before)
}

func TestUIFilesDialogKeepsItsPositionWhenResultsArriveAfterOpening(t *testing.T) {
	tt, s, deliver := openFilesDialogWithPendingResults(t, false)
	tt.Advance(420 * time.Millisecond)
	before := visibleFilesPanelBox(s)
	loading := cloneImage(tt.Image())
	deliver()
	tt.Frame()
	if after := visibleFilesPanelBox(s); after != before {
		t.Fatalf("file results resized the settled loading dialog on arrival: before %+v, after %+v", before, after)
	}
	interior := ui.Rect{X: before.X + 30, Y: before.Y + 30, W: before.W - 60, H: before.H - 60}
	if changed := countDiffPixels(loading, tt.Image(), interior, 16); changed > 30 {
		t.Fatalf("file results replaced the loading panel pixels on arrival: %d changed inside the panel", changed)
	}
	tt.Advance(80 * time.Millisecond)
	after := visibleFilesPanelBox(s)
	if after.H <= before.H || after.H >= s.filesPanelMotion.panel.box.H {
		t.Fatalf("file dialog did not grow between the loading and loaded heights: before %+v, during %+v", before, after)
	}
	footer := ui.Rect{X: after.X + after.W - 100, Y: after.Y + after.H - 70, W: 40, H: 27}
	if pixels := countColorNearPixels(tt.Image(), footer, lightPalette.ink, 75); pixels < 18 {
		t.Fatalf("the persistent Close button disappeared during result reflow: %d text pixels", pixels)
	}
	checkSettledFilesPanel(t, tt, s, before)
}

func TestUIFilesDialogClosesFromTheVisibleResultFrame(t *testing.T) {
	tt, s, deliver := openFilesDialogWithPendingResults(t, false)
	tt.Advance(420 * time.Millisecond)
	deliver()
	tt.Frame()
	tt.Advance(160 * time.Millisecond)
	before := visibleFilesPanelBox(s)
	tt.Key(0, ui.KeyEscape)
	if s.FilesOpen || !tt.Focused("查看文件") || visibleFilesPanelBox(s) != before {
		t.Fatalf("closing did not continue from the visible file dialog at %+v with focus restored", before)
	}
	tt.Advance(65 * time.Millisecond)
	closing := visibleFilesPanelBox(s)
	tt.Key(0, ui.KeyEnter)
	if !s.FilesOpen || !tt.Focused("关闭文件列表") || visibleFilesPanelBox(s) != closing {
		t.Fatalf("reopening did not continue from the visible file dialog at %+v", closing)
	}
}

func TestUIFilesDialogReducedMotionRevealsResultsInPlace(t *testing.T) {
	tt, s, deliver := openFilesDialogWithPendingResults(t, true)
	tt.Advance(200 * time.Millisecond)
	deliver()
	tt.Frame()
	first := cloneImage(tt.Image())
	finalBox := s.filesPanelMotion.panel.box
	if visibleFilesPanelBox(s) != finalBox {
		t.Fatal("reduced motion file results did not adopt the final dialog position immediately")
	}
	task := ui.Rect{X: finalBox.X + 45, Y: finalBox.Y + 132, W: 130, H: 29}
	tt.Advance(75 * time.Millisecond)
	middle := cloneImage(tt.Image())
	if visibleFilesPanelBox(s) != finalBox {
		t.Fatal("reduced motion moved the dialog after the result arrived")
	}
	tt.Advance(100 * time.Millisecond)
	if firstToMiddle := countDiffPixels(first, middle, task, 15); firstToMiddle < 30 {
		t.Fatalf("reduced motion did not begin fading in the filename: %d pixels changed", firstToMiddle)
	}
	if middleToEnd := countDiffPixels(middle, tt.Image(), task, 15); middleToEnd < 30 {
		t.Fatalf("reduced motion did not finish fading in the filename: %d pixels changed", middleToEnd)
	}
}

func openFilesDialogWithPendingResults(t *testing.T, reduced bool) (*ui.Tester, *State, func()) {
	t.Helper()
	s := uiFixture(t, "downloads")
	s.ReduceEffects = reduced
	s.Appearance = appearanceLight
	s.Downloads = s.Downloads[2:3]
	files := make([]downloader.DownloadedFile, 8)
	for i := range files {
		files[i] = downloader.DownloadedFile{
			Path: filepath.Join(s.Downloads[0].Folder, fmt.Sprintf("Episode %02d.mkv", i+1)),
		}
	}
	s.Engine = &filesTestEngine{files: files}
	updates := make(chan func(), 2)
	s.Update = func(fn func()) { updates <- fn }
	tt := newTestUI(t, s.view, 1320, 860)
	tt.Advance(500 * time.Millisecond)
	if err := tt.Click("查看文件"); err != nil {
		t.Fatal(err)
	}
	select {
	case deliver := <-updates:
		return tt, s, deliver
	case <-time.After(5 * time.Second):
		t.Fatal("file lookup did not return")
		return nil, nil, nil
	}
}

func visibleFilesPanelBox(s *State) ui.Rect {
	if box := s.filesPanelMotion.shown.box; browseRectVisible(box) {
		return box
	}
	return s.filesPanelMotion.panel.box
}

func checkSettledFilesPanel(t *testing.T, tt *ui.Tester, s *State, before ui.Rect) {
	t.Helper()
	tt.Advance(400 * time.Millisecond)
	after := visibleFilesPanelBox(s)
	if after.H <= before.H || !tt.Focused("关闭文件列表") {
		t.Fatalf("loaded dialog did not settle with focus in place: box %+v, initially %+v", after, before)
	}
	uiRequireText(t, tt, "Episode 01.mkv")
}

func TestUISoftwareUpdateNoticeToDialogContinuity(t *testing.T) {
	t.Run("notice_bar_expands_down_and_collapses_back_preserving_page_focus_and_keyboard_speed", func(t *testing.T) {
		s := uiFixture(t, "browse")
		clearCatalogCovers(s)
		s.Platform = "windows"
		s.ReduceEffects = false
		s.SoftwareUpdate = softwareUpdate{
			Available: true,
			Release:   softwareTestRelease(),
		}
		s.Appearance = appearanceLight
		tt := newTestUI(t, s.view, 1320, 860)
		tt.Advance(750 * time.Millisecond)
		closedBaseImg := cloneImage(tt.Image())
		tag := displayVersionTag(s.SoftwareUpdate.Release.Version)
		messageBox := requireLayoutBound(t, tt, softwareText.available+tag, 1320, 860)
		font := ui.Font{Family: uiFontFamily, Size: float32(textControl), Weight: 500, LineHeight: 1.5}
		prefixWidth, _ := ui.ShapeText(softwareText.available, font, 0).Size()
		tagWidth, _ := ui.ShapeText(tag, font, 0).Size()
		tagProbe := ui.Rect{X: messageBox.X + prefixWidth + 2, Y: messageBox.Y, W: tagWidth - 2, H: messageBox.H}
		if count := countColorNearPixels(closedBaseImg, tagProbe, lightPalette.ink, 40); count < 12 {
			t.Fatalf("notice tag probe found only %d text pixels", count)
		}

		panelProbe := ui.Rect{X: 460, Y: 64, W: 400, H: 760}
		scrimProbe := ui.Rect{X: 1280, Y: 200, W: 30, H: 400}

		// 1. Pointer click on top notice bar "更新说明": keeps current page, expands down from top notice bar, hands focus to "稍后".
		if err := tt.Click(softwareText.notes); err != nil {
			t.Fatalf("click notice %q: %v", softwareText.notes, err)
		}
		if s.Page != "browse" {
			t.Fatalf("clicking top notice %q hijacked page to %q, want browse", softwareText.notes, s.Page)
		}
		if !s.SoftwareUpdate.Dialog {
			t.Fatal("clicking top notice did not open software update dialog")
		}
		if !tt.Focused(softwareText.installLater) {
			t.Fatalf("expected focus on %q after opening update dialog", softwareText.installLater)
		}
		if s.softwareDialogNav.origin.W <= 0 || s.softwareDialogNav.origin.H <= 0 {
			t.Fatalf("expected top notice click to record non-empty origin rect, got %+v", s.softwareDialogNav.origin)
		}
		if changes := countDiffPixels(closedBaseImg, tt.Image(), ui.Rect{X: 430, Y: 290, W: 380, H: 260}, 18); changes > 100 {
			t.Fatalf("the dialog painted away from the notice on its first frame: %d changed pixels", changes)
		}

		tt.Advance(60 * time.Millisecond)
		if count := countColorNearPixels(tt.Image(), tagProbe, lightPalette.ink, 40); count > 8 {
			t.Fatalf("version tag stayed behind in the notice during expansion: %d ink pixels", count)
		}
		motion := &s.softwareNoticeMotion
		if label := motion.shown.label; !browseRectVisible(label) || label.Y <= tagProbe.Y || label.Y >= motion.panel.title.box.Y {
			t.Fatalf("the tag did not move between the two headings: source=%+v moving=%+v target=%+v", tagProbe, label, motion.panel.title.box)
		}
		if !tt.FramePending() {
			t.Fatal("expected software update dialog expansion to animate mid-flight at 60ms")
		}
		openMidY, openMidCount := dialogPanelSurfaceCenterY(tt.Image(), closedBaseImg, panelProbe, scrimProbe)
		if openMidCount < 400 {
			t.Fatalf("expected visible expanding dialog panel at 60ms, got %d surface pixels", openMidCount)
		}

		tt.Advance(750 * time.Millisecond)
		if tt.FramePending() {
			t.Fatal("expected software update dialog expansion to settle within 810ms")
		}
		settledY, settledCount := dialogPanelSurfaceCenterY(tt.Image(), closedBaseImg, panelProbe, scrimProbe)
		if settledCount < 1000 {
			t.Fatalf("expected settled dialog panel pixels, got %d", settledCount)
		}
		if openMidY >= settledY-20 {
			t.Fatalf("expected dialog opened from top notice bar to travel downward from above center: openMidY=%.2f settledY=%.2f", openMidY, settledY)
		}

		// 2. Close via "稍后": panel ghost contracts upward back toward the top notice bar, then restores focus to "更新说明".
		if err := tt.Click(softwareText.installLater); err != nil {
			t.Fatalf("click %q: %v", softwareText.installLater, err)
		}
		if s.SoftwareUpdate.Dialog {
			t.Fatal("clicking close button did not close software update dialog")
		}
		if s.Page != "browse" {
			t.Fatalf("closing dialog changed page to %q, want browse", s.Page)
		}
		tt.Advance(90 * time.Millisecond)
		if !tt.FramePending() {
			t.Fatal("expected software update dialog close to animate exit back toward notice bar at 90ms")
		}
		closeMidImg := cloneImage(tt.Image())
		tt.Advance(190 * time.Millisecond)
		closeAfterExitImg := cloneImage(tt.Image())
		if !tt.Focused(softwareText.notes) {
			t.Fatalf("expected focus to return to top notice %q after closing dialog", softwareText.notes)
		}
		tt.Advance(500 * time.Millisecond)
		if tt.FramePending() {
			t.Fatal("expected software update dialog exit and background hover springs to settle")
		}
		if diff := countDiffPixels(closeAfterExitImg, tt.Image(), panelProbe, 12); diff > 60 {
			t.Fatalf("expected dialog exit ghost to finish within 280ms, got %d changed pixels afterwards", diff)
		}
		closeMidY, closeMidCount := dialogPanelSurfaceCenterY(closeMidImg, closedBaseImg, panelProbe, scrimProbe)
		if closeMidCount < 200 {
			t.Fatalf("expected leaving dialog ghost to remain visible at 90ms, got %d surface pixels", closeMidCount)
		}
		if closeMidY >= settledY-12 {
			t.Fatalf("expected closing dialog ghost to travel upward back toward top notice bar: closeMidY=%.2f settledY=%.2f", closeMidY, settledY)
		}

		// 3. Re-open via keyboard Enter on focused "更新说明": uses faster 200ms keyboard spring than 280ms pointer spring.
		tt.Key(0, ui.KeyEnter)
		if !s.SoftwareUpdate.Dialog {
			t.Fatal("keyboard Enter on focused notice button did not reopen dialog")
		}
		if !s.softwareDialogNav.keyboard {
			t.Fatal("expected keyboard activation to mark softwareDialogNav.keyboard=true")
		}
		if !tt.Focused(softwareText.installLater) {
			t.Fatalf("expected focus handoff to %q on keyboard open", softwareText.installLater)
		}
		tt.Advance(60 * time.Millisecond)
		kbMidY, kbMidCount := dialogPanelSurfaceCenterY(tt.Image(), closedBaseImg, panelProbe, scrimProbe)
		if kbMidCount < 400 {
			t.Fatalf("expected visible keyboard-opened dialog at 60ms, got %d surface pixels", kbMidCount)
		}
		if math.Abs(kbMidY-settledY) >= math.Abs(openMidY-settledY)-4 {
			t.Fatalf("expected keyboard open (200ms spring) to progress closer to settledY than pointer open (280ms spring): kbMidY=%.2f openMidY=%.2f settledY=%.2f", kbMidY, openMidY, settledY)
		}
		tt.Advance(750 * time.Millisecond)

		// 4. Close via Escape: restores focus back to "更新说明".
		tt.Key(0, ui.KeyEscape)
		if s.SoftwareUpdate.Dialog {
			t.Fatal("Escape did not close software update dialog")
		}
		tt.Advance(240 * time.Millisecond)
		if !tt.Focused(softwareText.notes) {
			t.Fatalf("expected Escape dismissal to restore focus to %q", softwareText.notes)
		}
	})

	t.Run("settings_trigger_origin_and_async_release_notes_collapse", func(t *testing.T) {
		s := uiFixture(t, "settings")
		s.Platform = "windows"
		s.ReduceEffects = false
		ctx, cancel := context.WithCancel(context.Background())
		s.Ctx = ctx
		t.Cleanup(func() {
			s.abortSoftwareUpdate()
			cancel()
		})
		queue := make(chan func(), 8)
		s.Update = func(fn func()) { queue <- fn }
		s.SoftwareUpdater = softwareUpdaterFixture{
			enabled: true,
			check: func(context.Context) (*softwareRelease, error) {
				rel := softwareTestRelease()
				rel.Notes = "## 更新亮点\n\n- 通知条与更新面板连续展开\n- 焦点接力与回返"
				return &rel, nil
			},
		}
		tt := newTestUI(t, s.view, 1320, 860)
		uiScrollTo(t, tt, softwareText.check)
		checkPosition, _ := tt.Find(softwareText.check)
		s.SettingsScroll.Y = max(0, s.SettingsScroll.Y+checkPosition.Y-600)
		tt.Frame()
		tt.Advance(750 * time.Millisecond)
		closedBaseImg := cloneImage(tt.Image())

		checkRect, ok := tt.Find(softwareText.check)
		if !ok {
			t.Fatalf("%q button not found on settings page", softwareText.check)
		}
		if checkRect.Y+checkRect.H/2 <= 430 {
			t.Fatalf("expected %q button below vertical center for lower-origin test, got rect=%+v", softwareText.check, checkRect)
		}

		// Clicking lower-page "立即检查" expands upward from the button's position rather than downward from the top.
		if err := tt.Click(softwareText.check); err != nil {
			t.Fatalf("click %q: %v", softwareText.check, err)
		}
		if !s.SoftwareUpdate.Dialog || !s.SoftwareUpdate.Busy {
			t.Fatal("clicking check did not open pending software update dialog")
		}
		panelProbe := ui.Rect{X: 460, Y: 64, W: 400, H: 760}
		scrimProbe := ui.Rect{X: 1280, Y: 200, W: 30, H: 400}
		tt.Advance(50 * time.Millisecond)
		midY, midCount := dialogPanelSurfaceCenterY(tt.Image(), closedBaseImg, panelProbe, scrimProbe)
		if midCount < 300 {
			t.Fatalf("expected visible dialog panel at 50ms from settings button, got %d pixels", midCount)
		}
		tt.Advance(750 * time.Millisecond)
		settledY, _ := dialogPanelSurfaceCenterY(tt.Image(), closedBaseImg, panelProbe, scrimProbe)
		if midY <= settledY+8 {
			t.Fatalf("expected dialog opened from lower settings button to rise from below center: midY=%.2f settledY=%.2f", midY, settledY)
		}

		// Deliver async check result: release notes block expands smoothly via collapse transition.
		softwareApply(t, tt, queue)
		if !tt.HasText("更新亮点") {
			t.Fatal("async release notes did not render in software update dialog")
		}
		tt.Advance(40 * time.Millisecond)
		if !tt.FramePending() {
			t.Fatal("expected async release notes arrival to animate smooth expansion at 40ms")
		}
		midTagRect, ok := tt.Find("更新亮点")
		if !ok {
			t.Fatal("release heading 更新亮点 not found at 40ms")
		}
		midCloseRect, ok := tt.Find(softwareText.installLater)
		if !ok {
			t.Fatalf("%q not found at 40ms", softwareText.installLater)
		}
		midSpan := midCloseRect.Y - midTagRect.Y
		tt.Advance(750 * time.Millisecond)
		settledTagRect, ok := tt.Find("更新亮点")
		if !ok {
			t.Fatal("settled release heading 更新亮点 not found")
		}
		settledCloseRect, _ := tt.Find(softwareText.installLater)
		settledSpan := settledCloseRect.Y - settledTagRect.Y
		if midSpan >= settledSpan-12 {
			t.Fatalf("expected release notes collapse to expand smoothly at 40ms rather than snapping: midSpan=%.2f settledSpan=%.2f", midSpan, settledSpan)
		}

		// Closing restores focus back to "立即检查".
		if err := tt.Click(softwareText.installLater); err != nil {
			t.Fatalf("click %q: %v", softwareText.installLater, err)
		}
		tt.Advance(240 * time.Millisecond)
		if !tt.Focused(softwareText.check) {
			t.Fatalf("expected focus to return to %q after closing settings-triggered dialog", softwareText.check)
		}
	})

	t.Run("dark_text200_reduced_motion_150ms_fade_and_resize_exempt", func(t *testing.T) {
		s := uiFixture(t, "browse")
		s.Platform = "windows"
		s.Appearance = appearanceDark
		s.ReduceEffects = false
		s.SoftwareUpdate = softwareUpdate{
			Available: true,
			Release:   softwareTestRelease(),
		}
		tt := newTestUIWith(t, s.view, 1240, 860, ui.TesterOptions{Dark: true, Preferences: ui.Preferences{ReduceMotion: true, TextScale: 2}})
		tt.Advance(250 * time.Millisecond)

		if err := tt.Click(softwareText.notes); err != nil {
			t.Fatalf("click %q under reduced motion: %v", softwareText.notes, err)
		}
		if s.Page != "browse" || !s.SoftwareUpdate.Dialog {
			t.Fatalf("expected reduced-motion notice open on browse, got page=%q dialog=%v", s.Page, s.SoftwareUpdate.Dialog)
		}
		if !tt.Focused(softwareText.installLater) {
			t.Fatalf("expected focus handoff to %q under reduced motion", softwareText.installLater)
		}
		if !tt.FramePending() {
			t.Fatal("expected 150ms reduced-motion opacity fade on dialog open")
		}
		titleStart, ok := tt.Find(softwareText.title)
		if !ok {
			t.Fatalf("dialog title %q not found on open", softwareText.title)
		}
		titleBand := ui.Rect{X: titleStart.X - 8, Y: titleStart.Y - 8, W: titleStart.W + 16, H: titleStart.H + 16}
		img0 := cloneImage(tt.Image())

		tt.Advance(75 * time.Millisecond)
		if !tt.FramePending() {
			t.Fatal("expected reduced-motion dialog fade still active at 75ms")
		}
		titleMid, _ := tt.Find(softwareText.title)
		imgMid := cloneImage(tt.Image())

		tt.Advance(100 * time.Millisecond)
		if tt.FramePending() {
			t.Fatal("expected reduced-motion dialog fade to settle within 175ms")
		}
		titleSettled, _ := tt.Find(softwareText.title)
		imgSettled := cloneImage(tt.Image())

		if d1 := countDiffPixels(img0, imgMid, titleBand, 6); d1 < 40 {
			t.Fatalf("expected reduced-motion opacity progression 0ms -> 75ms, got %d diff pixels", d1)
		}
		if d2 := countDiffPixels(imgMid, imgSettled, titleBand, 6); d2 < 20 {
			t.Fatalf("expected reduced-motion opacity progression 75ms -> settled, got %d diff pixels", d2)
		}
		if math.Abs(float64(titleStart.X-titleSettled.X)) > 0.6 || math.Abs(float64(titleStart.Y-titleSettled.Y)) > 0.6 ||
			math.Abs(float64(titleMid.X-titleSettled.X)) > 0.6 || math.Abs(float64(titleMid.Y-titleSettled.Y)) > 0.6 {
			t.Fatalf("reduced-motion dialog shifted spatially: start=(%.2f,%.2f) mid=(%.2f,%.2f) settled=(%.2f,%.2f)",
				titleStart.X, titleStart.Y, titleMid.X, titleMid.Y, titleSettled.X, titleSettled.Y)
		}

		// Close via Escape under reduced motion: restores focus without lingering spatial exit.
		tt.Key(0, ui.KeyEscape)
		tt.Advance(20 * time.Millisecond)
		if !tt.Focused(softwareText.notes) {
			t.Fatalf("expected Escape under reduced motion to restore focus to %q", softwareText.notes)
		}

		// Window resize exemption under normal motion: cancels origin flight and settles immediately.
		rs := uiFixture(t, "browse")
		rs.Platform = "windows"
		rs.Appearance = appearanceDark
		rs.ReduceEffects = false
		rs.SoftwareUpdate = softwareUpdate{
			Available: true,
			Release:   softwareTestRelease(),
		}
		rtt := newTestUIWith(t, rs.view, 1320, 860, ui.TesterOptions{Dark: true})
		rtt.Advance(750 * time.Millisecond)

		rs.openSoftwareUpdateDialog("open-software-update", ui.Rect{X: 224, Y: 64, W: 1096, H: 48}, false)
		rtt.SetSize(1180, 760)
		if rs.softwareDialogNav.origin.W != 0 || rs.softwareDialogNav.origin.H != 0 {
			t.Fatalf("expected window resize to clear stale dialog origin, got %+v", rs.softwareDialogNav.origin)
		}
		if rtt.FramePending() {
			t.Fatal("expected window resize to exempt dialog transition with no pending frame")
		}
		beforeResizeTitle, ok := rtt.Find(softwareText.title)
		if !ok {
			t.Fatalf("dialog title %q missing after resize", softwareText.title)
		}
		rtt.Advance(750 * time.Millisecond)
		afterResizeTitle, _ := rtt.Find(softwareText.title)
		if math.Abs(float64(beforeResizeTitle.X-afterResizeTitle.X)) > 0.6 || math.Abs(float64(beforeResizeTitle.Y-afterResizeTitle.Y)) > 0.6 {
			t.Fatalf("window resize did not settle dialog immediately: before=(%.2f,%.2f) after=(%.2f,%.2f)",
				beforeResizeTitle.X, beforeResizeTitle.Y, afterResizeTitle.X, afterResizeTitle.Y)
		}
	})
}

func TestUIGlidingSelectContinuity(t *testing.T) {
	t.Run("year_select_unfolds_staggers_items_glides_highlight_and_rotates_chevron", func(t *testing.T) {
		s := uiFixture(t, "browse")
		s.ReduceEffects = false
		years := catalogYears()
		s.Year, s.Season = years[1], "春"
		tt := ui.NewTester(s.view, 1320, 860)
		tt.UseScreenReader()
		tt.Advance(350 * time.Millisecond)

		closedImg := cloneImage(tt.Image())
		yearRect := requireLayoutBound(t, tt, "年份", 1320, 860)
		chevronBox := ui.Rect{X: yearRect.X + yearRect.W - 26, Y: yearRect.Y + 6, W: 22, H: yearRect.H - 12}

		if err := tt.Click("年份"); err != nil {
			t.Fatalf("click 年份: %v", err)
		}
		if !tt.FramePending() {
			t.Fatal("expected gliding select open to schedule animation frames")
		}
		// The last year moves down over different artwork each January. Sample
		// text ink at the current bounds of two visible, unselected rows.
		optionInk := func(year string) int {
			t.Helper()
			rect := requireLayoutBound(t, tt, year, 1320, 860)
			return countColorNearPixels(tt.Image(), rect, lightPalette.ink, 480)
		}
		tt.Advance(90 * time.Millisecond)
		if first, fourth := optionInk(years[0]), optionInk(years[3]); first < 12 || fourth != 0 {
			t.Fatalf("expected only the first of the sampled years to be visible at 90ms: first=%d fourth=%d", first, fourth)
		}

		// Settle open state and verify chevron rotated visually relative to closed state.
		tt.Advance(360 * time.Millisecond)
		if fourth := optionInk(years[3]); fourth < 12 {
			t.Fatalf("fourth year did not appear after the stagger: ink=%d", fourth)
		}
		openImg := cloneImage(tt.Image())
		if chevDiff := countDiffPixels(openImg, closedImg, chevronBox, 12); chevDiff < 4 {
			t.Fatalf("expected select chevron to rotate on open, got %d diff pixels in %+v", chevDiff, chevronBox)
		}

		// Keyboard navigation moves highlight smoothly across items and Escape closes back to trigger.
		tt.Key(0, ui.KeyDown)
		if !tt.FramePending() {
			t.Fatal("expected keyboard highlight movement inside gliding select to animate")
		}
		tt.Advance(240 * time.Millisecond)
		tt.Key(0, ui.KeyEscape)
		if !tt.FramePending() {
			t.Fatal("expected gliding select close to animate exit")
		}
		tt.Advance(220 * time.Millisecond)
		if !tt.Focused("年份") {
			t.Fatal("expected focus to remain on 年份 trigger after Escape")
		}
	})

	t.Run("settings_route_select_reduced_motion_dark_text200_and_resize_exempt", func(t *testing.T) {
		s, _ := routeFixture(t, "settings")
		s.Appearance = appearanceDark
		s.ReduceEffects = false
		tt := newTestUIWith(t, s.view, 1240, 860, ui.TesterOptions{Dark: true, Preferences: ui.Preferences{ReduceMotion: true, TextScale: 2}})

		uiScrollTo(t, tt, s.SourceRoutes[0].Label)
		if err := tt.Click(s.SourceRoutes[0].Label); err != nil {
			t.Fatalf("open route select under reduced motion: %v", err)
		}
		if !tt.FramePending() {
			t.Fatal("expected 150ms reduced-motion fade on select open")
		}
		optRect, ok := tt.Find(s.SourceRoutes[1].Label)
		if !ok {
			t.Fatalf("route option %q not found", s.SourceRoutes[1].Label)
		}
		img0 := cloneImage(tt.Image())
		tt.Advance(75 * time.Millisecond)
		imgMid := cloneImage(tt.Image())
		tt.Advance(100 * time.Millisecond)
		imgSettled := cloneImage(tt.Image())
		if tt.FramePending() {
			t.Fatal("expected reduced-motion select fade to settle within 175ms")
		}
		if d := countDiffPixels(img0, imgMid, optRect, 6); d < 10 {
			t.Fatalf("expected reduced-motion fade progression 0->75ms, got %d diff pixels", d)
		}
		if d := countDiffPixels(imgMid, imgSettled, optRect, 6); d < 5 {
			t.Fatalf("expected reduced-motion fade progression 75ms->settled, got %d diff pixels", d)
		}

		tt.Key(0, ui.KeyEscape)
		if _, found := tt.Find(s.SourceRoutes[1].Label); found {
			t.Fatal("closed route popup is still accessible")
		}
		if d := countDiffPixels(imgSettled, tt.Image(), optRect, 6); d > 8 {
			t.Fatalf("closing changed %d pixels before the fade started", d)
		}
		tt.Advance(65 * time.Millisecond)
		tt.Frame()
		duringExit := cloneImage(tt.Image())
		if d := countDiffPixels(imgSettled, duringExit, optRect, 6); d < 10 {
			t.Fatalf("close did not fade the option: %d changed pixels", d)
		}
		tt.Key(0, ui.KeyDown)
		if _, found := tt.Find(s.SourceRoutes[1].Label); !found {
			t.Fatal("could not reopen the route popup during exit")
		}
		tt.Advance(175 * time.Millisecond)

		// Resize while open clears motion cleanly.
		tt.SetSize(1120, 760)
		if tt.FramePending() {
			t.Fatal("expected window resize to exempt select motion")
		}
	})
}

func TestUIModalDialogsContinuityOriginExitAndFocus(t *testing.T) {
	t.Run("global_search_dialog_grows_from_sidebar_exits_smoothly_and_restores_focus", func(t *testing.T) {
		s := uiFixture(t, "browse")
		s.ReduceEffects = false
		tt := newTestUI(t, s.view, 1320, 860)
		tt.Advance(350 * time.Millisecond)
		closedBase := cloneImage(tt.Image())

		searchBtnRect := requireLayoutBound(t, tt, "全站搜索", 1320, 860)
		if searchBtnRect.Y+searchBtnRect.H/2 >= 430 {
			t.Fatalf("expected sidebar global search button in upper half, got %+v", searchBtnRect)
		}

		if err := tt.Click("全站搜索"); err != nil {
			t.Fatalf("click 全站搜索: %v", err)
		}
		if !s.GlobalSearchOpen {
			t.Fatal("clicking 全站搜索 did not open global search dialog")
		}
		if !tt.Focused("全站搜索输入框") {
			t.Fatal("opening global search dialog did not move focus to 全站搜索输入框")
		}

		panelProbe := ui.Rect{X: 300, Y: 64, W: 720, H: 760}
		scrimProbe := ui.Rect{X: 1270, Y: 200, W: 30, H: 400}
		tt.Advance(45 * time.Millisecond)
		midY, midCount := dialogPanelSurfaceCenterY(tt.Image(), closedBase, panelProbe, scrimProbe)
		if midCount < 300 {
			t.Fatalf("expected visible global search dialog panel at 45ms, got %d pixels", midCount)
		}
		tt.Advance(400 * time.Millisecond)
		settledY, _ := dialogPanelSurfaceCenterY(tt.Image(), closedBase, panelProbe, scrimProbe)
		if midY >= settledY-4 {
			t.Fatalf("expected global search dialog opened from top sidebar to travel down toward center: midY=%.2f settledY=%.2f", midY, settledY)
		}

		// Close via Escape: exit animation stays alive mid-flight and focus returns to 全站搜索.
		tt.Key(0, ui.KeyEscape)
		if s.GlobalSearchOpen {
			t.Fatal("Escape did not close global search dialog")
		}
		tt.Advance(50 * time.Millisecond)
		exitDiff := countDiffPixels(tt.Image(), closedBase, panelProbe, 8)
		if exitDiff < 300 {
			t.Fatalf("expected persistent modal host to keep global search dialog exit animation visible at 50ms, got %d diff pixels", exitDiff)
		}
		tt.Advance(220 * time.Millisecond)
		if !tt.Focused("全站搜索") {
			t.Fatal("closing global search dialog via Escape did not restore focus to 全站搜索")
		}
		if residual := countDiffPixels(tt.Image(), closedBase, panelProbe, 10); residual != 0 {
			t.Fatalf("expected clean canvas after global search dialog exit settled, got %d residual pixels", residual)
		}
	})

	t.Run("tracker_and_remove_dialogs_focus_safe_action_exit_smoothly_and_restore_focus", func(t *testing.T) {
		s := uiFixture(t, "settings")
		s.ReduceEffects = false
		tt := newTestUI(t, s.view, 1320, 860)
		tt.Advance(350 * time.Millisecond)

		uiScrollTo(t, tt, "管理地址")
		tt.Advance(200 * time.Millisecond)
		closedBase := cloneImage(tt.Image())

		if err := tt.Click("管理地址"); err != nil {
			t.Fatalf("click 管理地址: %v", err)
		}
		if !s.trackerManagerOpen || !tt.Focused("取消") {
			t.Fatalf("expected tracker dialog open with focus on 取消, open=%v focused=%v", s.trackerManagerOpen, tt.Focused("取消"))
		}
		tt.Advance(350 * time.Millisecond)
		tt.Key(0, ui.KeyEscape)
		tt.Advance(50 * time.Millisecond)
		panelProbe := ui.Rect{X: 300, Y: 80, W: 720, H: 700}
		if exitDiff := countDiffPixels(tt.Image(), closedBase, panelProbe, 8); exitDiff < 300 {
			t.Fatalf("expected tracker dialog exit animation visible at 50ms, got %d diff pixels", exitDiff)
		}
		tt.Advance(220 * time.Millisecond)
		if !tt.Focused("管理地址") {
			t.Fatal("closing tracker dialog did not restore focus to 管理地址")
		}

		// Close dialog focuses safe 取消 and clears stale origin on window resize.
		s2 := uiFixture(t, "browse")
		s2.Platform = "windows"
		s2.TrayAvailable = true
		s2.CustomWindowControls = true
		s2.WindowClose = func() { s2.requestClose() }
		s2.ReduceEffects = false
		tt2 := newTestUI(t, s2.view, 1320, 860)
		tt2.Advance(350 * time.Millisecond)
		if err := tt2.Click("关闭窗口"); err != nil {
			t.Fatalf("click 关闭窗口: %v", err)
		}
		if !s2.ClosePrompt || !tt2.Focused(windowText.cancel) {
			t.Fatalf("expected close dialog open with focus on %q, open=%v focused=%v", windowText.cancel, s2.ClosePrompt, tt2.Focused(windowText.cancel))
		}
		tt2.SetSize(1180, 760)
		if s2.closeDialogNav.origin.W != 0 || s2.closeDialogNav.origin.H != 0 {
			t.Fatalf("expected window resize to clear close dialog origin, got %+v", s2.closeDialogNav.origin)
		}
		if err := tt2.Click(windowText.cancel); err != nil {
			t.Fatalf("click cancel close: %v", err)
		}
		tt2.Advance(220 * time.Millisecond)
		if !tt2.Focused("关闭窗口") {
			t.Fatal("closing window dialog did not restore focus to 关闭窗口")
		}
	})

	t.Run("reduced_motion_150ms_fade_without_spatial_shift", func(t *testing.T) {
		s := uiFixture(t, "browse")
		s.Appearance = appearanceDark
		s.Platform = "windows"
		s.TrayAvailable = true
		s.CustomWindowControls = true
		s.WindowClose = func() { s.requestClose() }
		tt := newTestUIWith(t, s.view, 1200, 820, ui.TesterOptions{Dark: true, Preferences: ui.Preferences{ReduceMotion: true, TextScale: 2}})

		if err := tt.Click("关闭窗口"); err != nil {
			t.Fatalf("click 关闭窗口 under reduced motion: %v", err)
		}
		if !tt.Focused(windowText.cancel) {
			t.Fatal("reduced motion close dialog did not focus cancel")
		}
		titleStart, ok := tt.Find(windowText.question)
		if !ok {
			t.Fatal("close dialog title missing")
		}
		band := ui.Rect{X: titleStart.X - 6, Y: titleStart.Y - 6, W: titleStart.W + 12, H: titleStart.H + 12}
		img0 := cloneImage(tt.Image())
		tt.Advance(75 * time.Millisecond)
		titleMid, _ := tt.Find(windowText.question)
		imgMid := cloneImage(tt.Image())
		tt.Advance(100 * time.Millisecond)
		titleSettled, _ := tt.Find(windowText.question)
		imgSettled := cloneImage(tt.Image())
		if d := countDiffPixels(img0, imgMid, band, 6); d < 20 {
			t.Fatalf("expected reduced-motion close dialog fade progression 0->75ms, got %d diff pixels", d)
		}
		if d := countDiffPixels(imgMid, imgSettled, band, 6); d < 10 {
			t.Fatalf("expected reduced-motion close dialog fade progression 75ms->settled, got %d diff pixels", d)
		}
		if math.Abs(float64(titleStart.Y-titleSettled.Y)) > 0.6 || math.Abs(float64(titleMid.Y-titleSettled.Y)) > 0.6 {
			t.Fatalf("reduced-motion close dialog shifted vertically: start=%.2f mid=%.2f settled=%.2f", titleStart.Y, titleMid.Y, titleSettled.Y)
		}
	})
}

func TestUIElasticCapsuleIndicatorStretchAndCompression(t *testing.T) {
	t.Run("elastic_geometry_leads_stretches_and_compresses_15_percent_mid_flight", func(t *testing.T) {
		from := ui.Rect{X: 10, Y: 20, W: 80, H: 40}
		to := ui.Rect{X: 110, Y: 20, W: 80, H: 40}

		if start := elasticCapsuleRect(from, to, 0, false); start != from {
			t.Fatalf("t=0 did not match from: got %+v want %+v", start, from)
		}
		if end := elasticCapsuleRect(from, to, 1, false); end != to {
			t.Fatalf("t=1 did not match to: got %+v want %+v", end, to)
		}

		// Peak stretch around t=0.25: width strictly exceeds 80, height compresses ~15% (to ~34).
		mid := elasticCapsuleRect(from, to, 0.25, false)
		if mid.W <= from.W+20 {
			t.Fatalf("expected leading-edge stretch mid-flight (W > %.1f), got %+v", from.W+20, mid)
		}
		minH := from.H * (1 - elasticCapsuleMaxCompression - 0.02)
		maxH := from.H * (1 - 0.10)
		if mid.H < minH || mid.H > maxH {
			t.Fatalf("expected ~15%% height compression mid-flight (H in [%.2f, %.2f]), got %+v", minH, maxH, mid)
		}
		// Vertical center stays anchored.
		if math.Abs(float64((mid.Y+mid.H/2)-(from.Y+from.H/2))) > 0.2 {
			t.Fatalf("expected vertically centered compression, got mid=%+v from=%+v", mid, from)
		}

		// Vertical rail (sidebar) stretches along Y and compresses width along X.
		vFrom := ui.Rect{X: 16, Y: 80, W: 192, H: 44}
		vTo := ui.Rect{X: 16, Y: 180, W: 192, H: 44}
		vMid := elasticCapsuleRect(vFrom, vTo, 0.25, true)
		if vMid.H <= vFrom.H+20 {
			t.Fatalf("expected vertical sidebar capsule stretch along Y, got %+v", vMid)
		}
		if vMid.W >= vFrom.W*0.92 {
			t.Fatalf("expected vertical sidebar capsule horizontal compression, got %+v", vMid)
		}
	})

	t.Run("rendered_segmented_capsule_compresses_vertically_in_gap_mid_flight", func(t *testing.T) {
		s := uiFixture(t, "browse")
		s.ReduceEffects = false
		s.Year, s.Season = "2026", "冬"
		tt := newTestUI(t, s.view, 1320, 860)
		tt.Advance(350 * time.Millisecond)

		winterRect := requireLayoutBound(t, tt, "冬季", 1320, 860)
		autumnRect := requireLayoutBound(t, tt, "秋季", 1320, 860)
		midX := int((winterRect.X + winterRect.W + autumnRect.X) / 2)
		topStrip := ui.Rect{X: float32(midX - 4), Y: winterRect.Y, W: 8, H: 3}
		centerStrip := ui.Rect{X: float32(midX - 4), Y: winterRect.Y + winterRect.H/2 - 4, W: 8, H: 8}

		if err := tt.Click("秋季"); err != nil {
			t.Fatalf("click 秋季: %v", err)
		}
		tt.Advance(70 * time.Millisecond)
		centerPixels := countColorNearPixels(tt.Image(), centerStrip, lightPalette.segThumb, 28)
		topEdgePixels := countColorNearPixels(tt.Image(), topStrip, lightPalette.segThumb, 28)
		if centerPixels < 20 {
			t.Fatalf("expected elastic capsule body across center strip at 70ms, got %d pixels", centerPixels)
		}
		if topEdgePixels > 4 {
			t.Fatalf("expected mid-flight vertical compression to clear top 3px edge strip, got %d segThumb pixels", topEdgePixels)
		}
		tt.Advance(300 * time.Millisecond)
		if settledCenter := countColorNearPixels(tt.Image(), centerStrip, lightPalette.segThumb, 24); settledCenter != 0 {
			t.Fatalf("expected gap clear after settle, got %d pixels", settledCenter)
		}
	})
}

func TestUIBrowseSplitDrawerReflowsSiblingGridAndKeepsSingleTitle(t *testing.T) {
	const greenCover = "split-reflow-green.jpg"
	const blueCover = "split-reflow-blue.jpg"
	registerSolidTestCover(t, greenCover, color.NRGBA{R: 24, G: 220, B: 48, A: 255})
	registerSolidTestCover(t, blueCover, color.NRGBA{R: 36, G: 112, B: 235, A: 255})

	makeSplitCatalog := func(t *testing.T) *State {
		t.Helper()
		s := uiFixture(t, "browse")
		s.ReduceEffects = false
		s.Subscriptions = nil
		s.Downloads = nil
		s.Day = -1
		s.Search = ""
		s.Catalog = []Anime{
			{ID: "sp0", Title: "主选番剧", Day: 1, Cover: blueCover, Summary: "简介内容。"},
			{ID: "sp1", Title: "相邻番一", Day: 1, Cover: blueCover},
			{ID: "sp2", Title: "相邻番二", Day: 2, Cover: blueCover},
			{ID: "sp3", Title: "跨行协同番", Day: 3, Cover: greenCover},
			{ID: "sp4", Title: "末行番四", Day: 4, Cover: blueCover},
		}
		s.KnownAnime = map[string]Anime{}
		for _, a := range s.Catalog {
			s.KnownAnime[a.ID] = a
		}
		return s
	}

	t.Run("opening_and_closing_wide_drawer_reflows_siblings_simultaneously_without_diagonal_crossing", func(t *testing.T) {
		s := makeSplitCatalog(t)
		tt := newTestUI(t, s.view, 1320, 900)
		tt.Advance(350 * time.Millisecond)

		// At 1320px full width there are 4 columns so sp3 sits at row 0 col 3;
		// opening the 384px drawer narrows catalog to 3 columns so sp3 wraps to row 1 col 0.
		card0 := requireLayoutBound(t, tt, "查看 主选番剧", 1320, 900)
		card3Before := requireLayoutBound(t, tt, "查看 跨行协同番", 1320, 900)
		if math.Abs(float64(card3Before.Y-card0.Y)) > 4 {
			t.Fatalf("expected sp3 on row 0 before opening drawer, got card0=%+v card3=%+v", card0, card3Before)
		}

		if err := tt.Click("查看 主选番剧"); err != nil {
			t.Fatalf("click 主选番剧: %v", err)
		}
		if s.browseMotion.flight == nil {
			t.Fatal("expected poster-to-drawer flight to start")
		}
		if s.browseGridMotion.active == nil {
			t.Fatal("expected sibling poster grid reflow to run concurrently with wide drawer open")
		}
		if s.browseGridMotion.active.duration != gridReflowDuration {
			t.Fatalf("expected pointer drawer split reflow duration %v, got %v", gridReflowDuration, s.browseGridMotion.active.duration)
		}

		card3After := requireLayoutBound(t, tt, "查看 跨行协同番", 1320, 900)
		if card3After.Y <= card0.Y+40 {
			t.Fatalf("expected sp3 to wrap onto row 1 in split mode, got card0=%+v card3=%+v", card0, card3After)
		}
		card1After := requireLayoutBound(t, tt, "查看 相邻番一", 1320, 900)
		interRowGap := ui.Rect{
			X: card1After.X,
			Y: card1After.Y + card1After.H + 2,
			W: card1After.W,
			H: card3After.Y - (card1After.Y + card1After.H) - 4,
		}

		for range 5 {
			tt.Advance(40 * time.Millisecond)
			if interRowGap.H >= 12 {
				if diag := countSolidGreenPixels(tt.Image(), interRowGap); diag != 0 {
					t.Fatalf("split-drawer cross-row poster crossed diagonally through inter-row gap: %d green pixels", diag)
				}
			}
		}
		tt.Advance(200 * time.Millisecond)
		if s.browseGridMotion.active != nil || s.browseMotion.flight != nil {
			t.Fatal("expected both drawer flight and split grid reflow to settle cleanly")
		}

		// Closing via Escape triggers faster keyboard reflow (180ms) alongside reverse drawer flight.
		tt.Key(0, ui.KeyEscape)
		if s.browseMotion.flight == nil || s.browseGridMotion.active == nil {
			t.Fatalf("expected closing drawer via Escape to animate both flight (%v) and sibling grid reflow (%v)",
				s.browseMotion.flight != nil, s.browseGridMotion.active != nil)
		}
		if s.browseGridMotion.active.duration != gridKeyboardReflowDuration {
			t.Fatalf("expected keyboard drawer close grid reflow duration %v, got %v", gridKeyboardReflowDuration, s.browseGridMotion.active.duration)
		}
		tt.Advance(260 * time.Millisecond)
		if s.browseGridMotion.active != nil || s.browseMotion.flight != nil {
			t.Fatal("expected reverse drawer flight and grid reflow to settle cleanly")
		}
	})

	t.Run("title_flight_keeps_single_high_res_bitmap_without_midpoint_swap", func(t *testing.T) {
		bmFrom := &ui.Bitmap{}
		bmTo := &ui.Bitmap{}
		from := browseFrame{
			box:        ui.Rect{X: 20, Y: 20, W: 180, H: 240},
			cover:      ui.Rect{X: 20, Y: 20, W: 180, H: 240},
			title:      ui.Rect{X: 20, Y: 270, W: 160, H: 24},
			coverImage: browseImagePart{bitmap: bmFrom, box: ui.Rect{X: 20, Y: 20, W: 180, H: 240}},
			titleImage: browseImagePart{bitmap: bmFrom, box: ui.Rect{X: 20, Y: 270, W: 160, H: 24}},
			titleScale: 1,
			opacity:    1,
		}
		to := browseFrame{
			box:        ui.Rect{X: 900, Y: 64, W: 384, H: 700},
			cover:      ui.Rect{X: 924, Y: 110, W: 72, H: 100},
			title:      ui.Rect{X: 1012, Y: 110, W: 240, H: 33},
			coverImage: browseImagePart{bitmap: bmTo, box: ui.Rect{X: 924, Y: 110, W: 72, H: 100}},
			titleImage: browseImagePart{bitmap: bmTo, box: ui.Rect{X: 1012, Y: 110, W: 240, H: 33}},
			titleScale: float32(textTitle / textBody),
			body:       1,
			opacity:    1,
		}
		start := time.Unix(100, 0)
		openFlight := &browseFlight{
			started:  start,
			duration: 280 * time.Millisecond,
			from:     from,
		}
		fEarly := openFlight.frame(start.Add(70*time.Millisecond), to)
		fLate := openFlight.frame(start.Add(210*time.Millisecond), to)
		if fEarly.titleImage.bitmap != bmTo || fLate.titleImage.bitmap != bmTo {
			t.Fatal("opening flight swapped title bitmap mid-flight instead of scaling the single high-res detail title")
		}
		if fEarly.title.W >= fLate.title.W || fEarly.title.H >= fLate.title.H {
			t.Fatalf("expected monotonic title scale growth on open, early=%+v late=%+v", fEarly.title, fLate.title)
		}

		closeFlight := &browseFlight{
			started:  start,
			duration: 280 * time.Millisecond,
			closing:  true,
			from:     to,
		}
		cEarly := closeFlight.frame(start.Add(70*time.Millisecond), from)
		cLate := closeFlight.frame(start.Add(210*time.Millisecond), from)
		if cEarly.titleImage.bitmap != bmTo || cLate.titleImage.bitmap != bmTo {
			t.Fatal("closing flight swapped title bitmap mid-flight instead of shrinking the single high-res detail title")
		}
		if cEarly.title.W <= cLate.title.W || cEarly.title.H <= cLate.title.H {
			t.Fatalf("expected monotonic title scale shrink on close, early=%+v late=%+v", cEarly.title, cLate.title)
		}
	})
}

func TestUICascadingMenuAndWordPopoverReducedMotionAndFocus(t *testing.T) {
	t.Run("library_cascading_menu_reduced_motion_150ms_fade_and_escape_focus_return", func(t *testing.T) {
		s := uiFixture(t, "episodes")
		s.LibraryID = s.Subscriptions[0].ID
		s.ReduceEffects = false
		tt := newTestUIWith(t, s.view, 1320, 860, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})

		if err := tt.Click("更多操作"); err != nil {
			t.Fatalf("click 更多操作: %v", err)
		}
		if !s.LibraryMenuOpen {
			t.Fatal("library menu did not open")
		}
		if !tt.FramePending() {
			t.Fatal("expected 150ms reduced-motion fade on cascading menu open")
		}
		itemRect := requireLayoutBound(t, tt, "查看资源", 1320, 860)
		img0 := cloneImage(tt.Image())
		tt.Advance(75 * time.Millisecond)
		imgMid := cloneImage(tt.Image())
		tt.Advance(100 * time.Millisecond)
		imgSettled := cloneImage(tt.Image())
		if d := countDiffPixels(img0, imgMid, itemRect, 6); d < 10 {
			t.Fatalf("expected reduced-motion cascading menu fade progression 0->75ms, got %d diff pixels", d)
		}
		if d := countDiffPixels(imgMid, imgSettled, itemRect, 6); d < 5 {
			t.Fatalf("expected reduced-motion cascading menu fade progression 75ms->settled, got %d diff pixels", d)
		}

		// Pressing Escape closes the menu and restores focus back to 更多操作.
		tt.Key(0, ui.KeyEscape)
		if s.LibraryMenuOpen {
			t.Fatal("Escape did not close cascading menu")
		}
		if !tt.Focused("更多操作") {
			t.Fatal("Escape closing cascading menu did not restore focus to 更多操作")
		}
	})

	t.Run("word_popover_reduced_motion_150ms_fade_and_escape_focus_return", func(t *testing.T) {
		s := uiFixture(t, "detail")
		s.VersionSetup = false
		s.ViewResources = false
		s.Backfill = false
		s.ChoosingGroup = false
		s.ReduceEffects = false
		s.ResourceList = []Resource{
			{ID: "r1", Title: "[组] 番剧 - 01 [1080p][CHS]", Episode: "01", Tokens: []string{"1080p", "CHS"}},
			{ID: "r2", Title: "[组] 番剧 - 02 [720p][CHT]", Episode: "02", Tokens: []string{"720p", "CHT"}},
		}
		tt := newTestUIWith(t, s.view, 1320, 860, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})

		if err := tt.Click("筛选 1080p"); err != nil {
			t.Fatalf("open word popover: %v", err)
		}
		if !s.WordOpen {
			t.Fatal("word popover did not open")
		}
		if !tt.FramePending() {
			t.Fatal("expected 150ms reduced-motion fade on word popover open")
		}
		popRect := requireLayoutBound(t, tt, "只要包含", 1320, 860)
		img0 := cloneImage(tt.Image())
		tt.Advance(75 * time.Millisecond)
		imgMid := cloneImage(tt.Image())
		tt.Advance(100 * time.Millisecond)
		imgSettled := cloneImage(tt.Image())
		if d := countDiffPixels(img0, imgMid, popRect, 6); d < 10 {
			t.Fatalf("expected reduced-motion word popover fade progression 0->75ms, got %d diff pixels", d)
		}
		if d := countDiffPixels(imgMid, imgSettled, popRect, 6); d < 5 {
			t.Fatalf("expected reduced-motion word popover fade progression 75ms->settled, got %d diff pixels", d)
		}

		tt.Key(0, ui.KeyEscape)
		if s.WordOpen {
			t.Fatal("Escape did not close word popover")
		}
		if !tt.Focused("筛选 1080p") {
			t.Fatal("Escape closing word popover did not restore focus to 筛选 1080p")
		}
	})
}

func TestUIResourceFilesAndGroupFilterContinuity(t *testing.T) {
	t.Run("files_dialog_loading_to_list_and_empty_reduced_motion_fade", func(t *testing.T) {
		s := uiFixture(t, "downloads")
		s.ReduceEffects = false
		d := s.Downloads[0]
		s.FilesOpen = true
		s.FilesID = d.ID
		s.FilesLoading = true
		s.Files = nil
		tt := newTestUIWith(t, s.view, 1200, 820, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
		tt.Advance(200 * time.Millisecond)

		s.FilesLoading = false
		s.Files = []downloader.DownloadedFile{{Path: filepath.Join(d.Folder, "ep01.mkv"), Size: 420 * 1000 * 1000}}
		tt.Frame()
		if !tt.FramePending() {
			t.Fatal("expected reduced-motion 150ms reveal when files dialog transitions from loading to loaded list")
		}
		rowRect := requireLayoutBound(t, tt, "ep01.mkv", 1200, 820)
		img0 := cloneImage(tt.Image())
		tt.Advance(75 * time.Millisecond)
		imgMid := cloneImage(tt.Image())
		tt.Advance(100 * time.Millisecond)
		imgSettled := cloneImage(tt.Image())
		if d := countDiffPixels(img0, imgMid, rowRect, 6); d < 10 {
			t.Fatalf("expected files list reduced-motion fade 0->75ms, got %d diff pixels", d)
		}
		if d := countDiffPixels(imgMid, imgSettled, rowRect, 6); d < 5 {
			t.Fatalf("expected files list reduced-motion fade 75ms->settled, got %d diff pixels", d)
		}
	})

	t.Run("group_picker_and_resource_preview_empty_states_use_reduced_reveal", func(t *testing.T) {
		s := uiFixture(t, "detail")
		s.VersionSetup = true
		s.ChoosingGroup = true
		s.ReduceEffects = false
		s.Groups = []string{"北宇治字幕组", "喵萌奶茶屋"}
		s.GroupIDs = []string{"g1", "g2"}
		tt := newTestUIWith(t, s.view, 1200, 820, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
		tt.Advance(200 * time.Millisecond)

		s.GroupSearch = "不存在的字幕组"
		tt.Frame()
		if !tt.FramePending() {
			t.Fatal("expected reduced-motion 150ms reveal for empty group search state")
		}
		tt.Advance(180 * time.Millisecond)
		uiRequireText(t, tt, "没有找到这个字幕组。")
	})
}

func TestUISettingsTitleFollowsScrollBetweenAnchors(t *testing.T) {
	for _, tc := range []struct {
		name       string
		width      int
		inset      float32
		dark       bool
		textScale  float32
		background ui.Color
	}{
		{"light", 1200, 40, false, 1, lightPalette.canvas},
		{"narrow_dark_text200", 1040, 32, true, 2, darkPalette.canvas},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testSettingsTitleScroll(t, tc.width, tc.inset, tc.dark, tc.textScale, tc.background)
		})
	}
}

func TestUIFollowingTitleMovesBetweenScrollAnchors(t *testing.T) {
	s := uiFixture(t, "following")
	s.ReduceEffects = false
	tt := newTestUIWith(t, s.view, 1040, 520, ui.TesterOptions{Preferences: ui.Preferences{TextScale: 2}})
	tt.Advance(350 * time.Millisecond)
	band := ui.Rect{X: sidebarWidth + 32, Y: 64, W: 170, H: 18}
	rest := cloneImage(tt.Image())
	s.FollowScroll.Y = 29
	tt.Frame()
	middle := cloneImage(tt.Image())
	if ink := countNonBackgroundPixels(middle, band, lightPalette.canvas); ink < 20 {
		t.Fatalf("following title did not pass through the space between its anchors: %d ink pixels", ink)
	}
	s.FollowScroll.Y = 68
	tt.Frame()
	if ink := countNonBackgroundPixels(tt.Image(), ui.Rect{X: band.X, W: band.W, H: 42}, lightPalette.canvas); ink < 20 {
		t.Fatalf("following title did not settle into the topbar: %d ink pixels", ink)
	}
	s.FollowScroll.Y = 29
	tt.Frame()
	if diff := countDiffPixels(middle, tt.Image(), band, 2); diff != 0 {
		t.Fatalf("reversing the scroll changed %d pixels at the same title position", diff)
	}
	s.FollowScroll.Y = 0
	tt.Frame()
	if diff := countDiffPixels(rest, tt.Image(), band, 2); diff != 0 {
		t.Fatalf("returning to the page title left %d changed pixels", diff)
	}
}

func TestUIGroupSearchRetargetsFromThePaintedList(t *testing.T) {
	s := uiFixture(t, "detail")
	s.VersionSetup, s.ChoosingGroup, s.ReduceEffects = true, true, false
	s.Groups = []string{"北宇治字幕组", "幻樱字幕组", "幻樱字幕组"}
	s.GroupIDs = []string{"first", "second", "third"}
	tt := newTestUI(t, s.view, 1200, 820)
	tt.Advance(350 * time.Millisecond)
	first := requireLayoutBound(t, tt, "选择字幕组 北宇治字幕组", 1200, 820)
	atRest := cloneImage(tt.Image())
	s.GroupSearch = "幻樱"
	tt.Frame()
	if tt.HasText("北宇治字幕组") {
		t.Fatal("filtered group still appears in the accessibility tree")
	}
	if diff := countDiffPixels(atRest, tt.Image(), first, 2); diff != 0 {
		t.Fatalf("filtering changed %d pixels in the old first row before it could fade", diff)
	}
	tt.Advance(75 * time.Millisecond)
	tt.Frame()
	mid := cloneImage(tt.Image())
	area := ui.Rect{X: first.X, Y: first.Y, W: first.W, H: 130}
	s.GroupSearch = "不存在"
	tt.Frame()
	if diff := countDiffPixels(mid, tt.Image(), area, 2); diff != 0 {
		t.Fatalf("changing the search mid-flight snapped %d list pixels", diff)
	}
	tt.Advance(240 * time.Millisecond)
	uiRequireText(t, tt, "没有找到这个字幕组。")
	s.GroupSearch = ""
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	uiRequireText(t, tt, "选择字幕组 北宇治字幕组", "选择字幕组 幻樱字幕组")
}

func resourceTitleScrollFixture(t *testing.T, title string) *State {
	t.Helper()
	s := uiFixture(t, "detail")
	s.ReduceEffects = false
	s.ViewResources = true
	s.DetailReturn = "following"
	anime := s.Catalog[0]
	anime.Title = title
	anime.Cover = ""
	s.KnownAnime[anime.ID] = anime
	for i := range 14 {
		resource := s.ResourceList[0]
		resource.ID = fmt.Sprintf("scroll-title-%d", i)
		s.ResourceList = append(s.ResourceList, resource)
	}
	return s
}

func TestUIResourceTitleMovesIntoTopbarWithScroll(t *testing.T) {
	s := resourceTitleScrollFixture(t, "星海旅记剧集资料")
	hideMovingTitle := false
	tt := ui.NewTester(func(c *ui.Context) {
		s.view(c)
		if hideMovingTitle {
			s.resourceTitle.viewport = ui.Element{}
		}
	}, 1200, 680)
	tt.Advance(350 * time.Millisecond)
	m := &s.resourceTitle
	var previousY float64
	var middle *image.RGBA
	corridor := ui.Rect{X: sidebarWidth, W: 600, H: 150}
	for _, scroll := range []float32{49, 56, 64, 72, 80, 88, 96, 104, 107} {
		s.ResourceScroll.Y = scroll
		hideMovingTitle = false
		tt.Frame()
		visible := cloneImage(tt.Image())
		hideMovingTitle = true
		tt.Frame()
		without := tt.Image()
		var ink, sumY int
		for y := int(corridor.Y); y < int(corridor.Y+corridor.H); y++ {
			for x := int(corridor.X); x < int(corridor.X+corridor.W); x++ {
				painted, background := visible.RGBAAt(x, y), without.RGBAAt(x, y)
				if int(background.R)-int(painted.R) > 14 {
					ink++
					sumY += y
				}
			}
		}
		y := float64(sumY) / float64(max(1, ink))
		if ink < 20 || (previousY != 0 && y > previousY+2) {
			t.Fatalf("resource title vanished or moved downward at scroll %.0f: %d pixels at %.1f after %.1f", scroll, ink, y, previousY)
		}
		if scroll == 80 {
			middle = visible
		}
		previousY = y
	}
	hideMovingTitle = false
	s.ResourceScroll.Y = 80
	tt.Frame()
	if diff := countDiffPixels(middle, tt.Image(), corridor, 2); diff > 0 {
		t.Fatalf("scrolling back to the same position changed %d title pixels", diff)
	}
	tt.SetSize(1100, 680)
	if m.progress > 0 && m.progress < 1 {
		t.Fatal("resizing left the title between its two resting positions")
	}
	s.ResourceScroll.Y = 0
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	s.ResourceScroll.Y = 100
	tt.Frame()
	tt.Advance(110 * time.Millisecond)
	if m.progress != 0 || m.barOpacity <= 0 || m.barOpacity >= 1 {
		t.Fatalf("reduced motion did not fade the title at its resting bounds: progress=%v opacity=%v", m.progress, m.barOpacity)
	}
	tt.Advance(55 * time.Millisecond)
	tt.Frame()
	if m.barOpacity != 1 {
		t.Fatalf("the reduced-motion title did not settle: opacity=%v, goal=%v, scroll=%v", m.barOpacity, m.fade.fadeGoal, s.ResourceScroll.Y)
	}
}

func TestUIResourceTitleTopbarHandoffMatchesRest(t *testing.T) {
	for _, tc := range []struct {
		name, title string
		w, h        int
		scale       float32
		dark        bool
	}{
		{"short_light", "星海旅记", 1320, 860, 1, false},
		{"wrapped_dark_200", strings.Repeat("星海旅记连续动画与长标题", 5), 1040, 720, 2, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := resourceTitleScrollFixture(t, tc.title)
			if tc.dark {
				s.Appearance = appearanceDark
			}
			tt := ui.NewTesterWith(s.view, tc.w, tc.h, ui.TesterOptions{Dark: tc.dark, Preferences: ui.Preferences{TextScale: tc.scale}})
			tt.UseScreenReader()
			tt.Advance(350 * time.Millisecond)
			s.ResourceScroll.Y = 107.99
			tt.Frame()
			lastMoving := cloneImage(tt.Image())
			s.ResourceScroll.Y = 108
			tt.Frame()
			title, found := tt.Find(tc.title)
			if !found || title.Y >= topbarHeight {
				t.Fatalf("compact title missing from the topbar: %+v", title)
			}
			band := ui.Rect{X: title.X, W: title.W, H: topbarHeight}
			if diff := countDiffPixels(lastMoving, tt.Image(), band, 0); diff != 0 {
				t.Fatalf("handing off the title to the topbar changed %d pixels", diff)
			}
		})
	}
}

func testSettingsTitleScroll(t *testing.T, width int, inset float32, dark bool, scale float32, background ui.Color) {
	t.Helper()
	s := uiFixture(t, "settings")
	s.ReduceEffects = false
	s.CustomWindowControls = true
	if dark {
		s.Appearance = appearanceDark
	}
	minimized := false
	s.WindowMinimize = func() { minimized = true }
	tt := ui.NewTesterWith(s.view, width, 760, ui.TesterOptions{Dark: dark, Preferences: ui.Preferences{TextScale: scale}})
	tt.UseScreenReader()
	tt.Advance(350 * time.Millisecond)
	firstSection := requireLayoutBound(t, tt, "外观与动效", float32(width), 760)
	band := ui.Rect{X: sidebarWidth + inset - 2, W: 100, H: topbarHeight + 50}
	var previousY float64
	var atSeam *image.RGBA
	for scroll := float32(12); scroll <= 69; scroll++ {
		s.SettingsScroll.Y = scroll
		tt.Frame()
		sample := band
		sample.H = firstSection.Y - scroll - 2
		y, ink := nonBackgroundCenterY(tt.Image(), sample, background)
		if ink < 20 {
			t.Errorf("title disappeared at scroll %.0f: %d ink pixels", scroll, ink)
		}
		if scroll > 12 && math.Abs(y-previousY) > 6 {
			t.Errorf("title jumped %.1f DIP over one DIP of scroll at %.0f", y-previousY, scroll)
		}
		previousY = y
		if scroll == 28 {
			atSeam = cloneImage(tt.Image())
		}
	}
	s.SettingsScroll.Y = 28
	tt.Frame()
	if diff := countDiffPixels(atSeam, tt.Image(), band, 2); diff != 0 {
		minX, minY, maxX, maxY := int(band.X+band.W), int(band.Y+band.H), -1, -1
		cur := tt.Image()
		for y := int(band.Y); y < int(band.Y+band.H); y++ {
			for x := int(band.X); x < int(band.X+band.W); x++ {
				a, b := atSeam.RGBAAt(x, y), cur.RGBAAt(x, y)
				dr := int(a.R) - int(b.R)
				dg := int(a.G) - int(b.G)
				db := int(a.B) - int(b.B)
				if dr < -2 || dr > 2 || dg < -2 || dg > 2 || db < -2 || db > 2 {
					if x < minX {
						minX = x
					}
					if y < minY {
						minY = y
					}
					if x > maxX {
						maxX = x
					}
					if y > maxY {
						maxY = y
					}
				}
			}
		}
		t.Errorf("reversed scroll changed %d pixels at the same offset (diffBox=%d,%d..%d,%d firstSection=%+v pageOrigin=%+v barTitle=%+v)",
			diff, minX, minY, maxX, maxY, firstSection, s.settingsTitle.pageOrigin, s.settingsTitle.barTitle)
	}
	tt.Advance(100 * time.Millisecond)
	if diff := countDiffPixels(atSeam, tt.Image(), band, 2); diff != 0 {
		t.Errorf("title kept moving after scrolling paused: %d pixels", diff)
	}
	button := requireLayoutBound(t, tt, "最小化窗口", float32(width), 760)
	tt.ClickAt(button.X+button.W/2, button.Y+button.H/2)
	if !minimized {
		t.Error("moving title blocked the window minimize button")
	}
	for range 48 {
		tt.Key(0, ui.KeyTab)
		if tt.Focused("浏览番剧") {
			tt.Key(0, ui.KeyHome)
			if s.Page != "browse" {
				t.Error("keyboard navigation did not leave settings during the title transition")
			}
			return
		}
	}
	t.Error("could not tab to the browse navigation button during the title transition")
}

func TestUIDirectionalSidebarAndDownloadGroupDetailNav(t *testing.T) {
	t.Run("sidebar_tracks_vertical_page_direction", func(t *testing.T) {
		s := uiFixture(t, "browse")
		s.ReduceEffects = false
		tt := newTestUI(t, s.view, 1200, 820)
		tt.Advance(350 * time.Millisecond)

		if err := tt.Click("下载"); err != nil {
			t.Fatalf("click 下载: %v", err)
		}
		if s.Page != "downloads" || s.pageNavDir != 1 {
			t.Fatalf("expected downward sidebar navigation pageNavDir=+1, got page=%q dir=%d", s.Page, s.pageNavDir)
		}
		tt.Advance(320 * time.Millisecond)

		if err := tt.Click("浏览番剧"); err != nil {
			t.Fatalf("click 浏览番剧: %v", err)
		}
		if s.Page != "browse" || s.pageNavDir != -1 {
			t.Fatalf("expected upward sidebar navigation pageNavDir=-1, got page=%q dir=%d", s.Page, s.pageNavDir)
		}
	})

	t.Run("download_group_detail_hands_off_and_restores_focus", func(t *testing.T) {
		s := uiFixture(t, "downloads")
		s.ReduceEffects = false
		tt := newTestUI(t, s.view, 1280, 820)
		tt.Advance(350 * time.Millisecond)

		menuLabel := "下载分组操作 " + s.Catalog[0].Title
		uiClick(t, tt, menuLabel)
		detailRect := requireLayoutBound(t, tt, "查看详情", 1280, 820)
		tt.Move(detailRect.X+detailRect.W/2, detailRect.Y+detailRect.H/2)
		tt.Advance(160 * time.Millisecond)

		if err := tt.Click("查看详情"); err != nil {
			t.Fatalf("click 查看详情: %v", err)
		}
		if s.Page != "detail" || s.DetailReturn != "downloads" {
			t.Fatalf("expected detail page returning to downloads, got page=%q return=%q", s.Page, s.DetailReturn)
		}
		if !tt.Focused("返回下载") {
			t.Fatal("entering detail from downloads did not focus 返回下载")
		}
		tt.Advance(50 * time.Millisecond)
		tt.Frame()
		title := s.downloadDetailTitle.shown.title
		if !browseRectVisible(title) || title == s.downloadDetailTitle.titles[s.AnimeID].title {
			t.Fatalf("download group title is not moving to detail: %+v (id=%q track=%q target=%+v path=%t viewport=%v)", title, s.AnimeID, s.downloadDetailTitle.id, s.downloadDetailTitle.titles[s.AnimeID].title, s.downloadDetailTitle.path != nil, s.ResourceScroll)
		}

		tt.Key(s.backShortcut())
		if s.Page != "downloads" {
			t.Fatalf("返回快捷键未回到下载页，当前页面为 %q", s.Page)
		}
		if from := s.downloadDetailTitle.path; from == nil || from.from.title != title {
			t.Fatalf("return did not start from the last painted title at %+v", title)
		}
		tt.Advance(40 * time.Millisecond)
		if !tt.Focused(menuLabel) {
			t.Fatal("returning from detail to downloads did not restore focus to the group menu")
		}
	})
}

func TestUILiveProgressBarsSmoothInterpolation(t *testing.T) {
	s := uiFixture(t, "following")
	s.ReduceEffects = false
	s.Subscriptions = []Subscription{
		{ID: "sub-prog", AnimeID: s.Catalog[0].ID, GroupID: "g1", GroupName: "测试组", Active: true, Progress: 0.15},
	}
	s.Downloads = []Download{
		{ID: "dl-prog", AnimeID: s.Catalog[0].ID, Title: "ep01", Episode: "01", Progress: 1, WatchPosSec: 120, WatchDurSec: 1440},
	}
	tt := newTestUI(t, s.view, 1280, 820)
	tt.Advance(400 * time.Millisecond)

	// Update follow tile progress from 15% to 85%: must animate smoothly across frames rather than snapping.
	s.Subscriptions[0].Progress = 0.85
	tt.Frame()
	if !tt.FramePending() {
		t.Fatal("expected follow tile progress bar to interpolate smoothly")
	}
	tt.Advance(400 * time.Millisecond)

	// Switch to episode library and update watch resume position: watch progress bar animates smoothly.
	s.LibraryID = "sub-prog"
	s.Page = "episodes"
	tt.Frame()
	tt.Advance(400 * time.Millisecond)
	s.Downloads[0].WatchPosSec = 1080
	tt.Frame()
	if !tt.FramePending() {
		t.Fatal("expected episode watch resume bar to interpolate smoothly")
	}
	tt.Advance(400 * time.Millisecond)

	// Software update progress bar interpolates smoothly.
	s.Page = "settings"
	s.SoftwareUpdate = softwareUpdate{Busy: true, Progress: 20, Total: 100}
	tt.Frame()
	tt.Advance(400 * time.Millisecond)
	s.SoftwareUpdate.Progress = 80
	tt.Frame()
	if !tt.FramePending() {
		t.Fatal("expected software update progress bar to interpolate smoothly")
	}
}

func TestUISettingsProxyButtonMatchAndInlineFeedbackCollapse(t *testing.T) {
	s := uiFixture(t, "settings")
	s.ReduceEffects = false
	tt := newTestUI(t, s.view, 1280, 860)
	tt.Advance(350 * time.Millisecond)

	// 1. Appearance preview cards glide shared elastic selection frame across the gap between 浅色 and 夜间.
	lightCard := requireLayoutBound(t, tt, appearanceText.light, 1280, 860)
	darkCard := requireLayoutBound(t, tt, appearanceText.dark, 1280, 860)
	gap := horizontalGapBetween(lightCard, darkCard)
	if err := tt.Click(appearanceText.dark); err != nil {
		t.Fatalf("click dark appearance card: %v", err)
	}
	if !tt.FramePending() {
		t.Fatal("expected switching appearance card to animate elastic selection frame")
	}
	tt.Advance(60 * time.Millisecond)
	if mid := countColorNearPixels(tt.Image(), gap, darkPalette.accentWash, 32); mid < 4 {
		t.Fatalf("expected elastic appearance selection frame to cross card gap at 60ms, got %d pixels", mid)
	}
	tt.Advance(320 * time.Millisecond)

	// 2. Proxy mode toggle to 自定义 flies the shared 测试 button smoothly.
	uiScrollTo(t, tt, "自定义")
	tt.Advance(200 * time.Millisecond)
	if err := tt.Click("自定义"); err != nil {
		t.Fatalf("click 自定义 proxy mode: %v", err)
	}
	if !tt.FramePending() {
		t.Fatal("expected switching to custom proxy to animate panel and shared 测试 button")
	}
	tt.Advance(360 * time.Millisecond)

	// 3. Transfer limits inline message uses 150ms reduced-motion reveal without jumping.
	s2 := uiFixture(t, "settings")
	s2.ReduceEffects = false
	tt2 := newTestUIWith(t, s2.view, 1280, 860, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt2.Advance(200 * time.Millisecond)
	s2.TransferLimits.message = "上传与分享设置已保存。"
	tt2.Frame()
	if !tt2.FramePending() {
		t.Fatal("expected reduced-motion 150ms reveal for transfer limits feedback message")
	}
}

func TestUIFollowingFilterContinuousGridReflow(t *testing.T) {
	newState := func() *State {
		s := uiFixture(t, "following")
		s.ReduceEffects = false
		s.Subscriptions = []Subscription{
			{ID: "sub-fail-watched", AnimeID: s.Catalog[0].ID, GroupID: "g1", GroupName: "测试组甲", CheckFailed: true, Completed: 1, Unwatched: 0},
			{ID: "sub-unwatched-1", AnimeID: s.Catalog[1].ID, GroupID: "g2", GroupName: "测试组乙", Completed: 2, Unwatched: 1},
			{ID: "sub-watched-1", AnimeID: s.Catalog[2].ID, GroupID: "g3", GroupName: "测试组丙", Completed: 1, Unwatched: 0},
		}
		s.Downloads = []Download{
			{ID: "dl-0", AnimeID: s.Catalog[0].ID, Title: "ep1", Episode: "01", Progress: 1, Watched: true},
			{ID: "dl-1", AnimeID: s.Catalog[1].ID, Title: "ep1", Episode: "01", Progress: 1, Watched: false},
			{ID: "dl-2", AnimeID: s.Catalog[2].ID, Title: "ep1", Episode: "01", Progress: 1, Watched: true},
		}
		return s
	}

	t.Run("pointer_reflows_surviving_cards_and_interrupts_midflight", func(t *testing.T) {
		s := newState()
		tt := newTestUI(t, s.view, 1320, 860)
		tt.Advance(350 * time.Millisecond)

		unwatchedBefore := requireLayoutBound(t, tt, "打开追番 测试组乙", 1320, 860)
		unwatchedLabel := watchText.filterUnwatched + " 1"
		if err := tt.Click(unwatchedLabel); err != nil {
			t.Fatalf("click %q: %v", unwatchedLabel, err)
		}
		if s.followGridMotion.active == nil {
			t.Fatal("expected switching 全部 -> 待看 to drive followGridMotion reflow instead of resetting grid")
		}
		if s.followGridMotion.active.duration != gridReflowDuration {
			t.Fatalf("expected pointer filter reflow duration %v, got %v", gridReflowDuration, s.followGridMotion.active.duration)
		}
		if _, hasSurviving := s.followGridMotion.active.from["sub-unwatched-1"]; !hasSurviving {
			t.Fatal("expected surviving unwatched card to be captured in followGridMotion.active.from")
		}
		tt.Advance(100 * time.Millisecond)
		shown, ok := s.followGridMotion.shown["sub-unwatched-1"]
		if !ok {
			t.Fatal("expected surviving card in followGridMotion.shown mid-flight")
		}
		unwatchedAfter := requireLayoutBound(t, tt, "打开追番 测试组乙", 1320, 860)
		if !(shown.box.X < unwatchedBefore.X && shown.box.X > unwatchedAfter.X) {
			t.Fatalf("expected surviving card to glide horizontally from %.1f to %.1f, mid-flight x=%.1f", unwatchedBefore.X, unwatchedAfter.X, shown.box.X)
		}
		// Mid-flight rapid click retargets from current frame without locking input.
		if err := tt.Click(watchText.filterAll); err != nil {
			t.Fatalf("rapid click 全部 mid-flight: %v", err)
		}
		if s.FollowOnlyUnwatched {
			t.Fatal("rapid click mid-flight was blocked")
		}
		if s.followGridMotion.active == nil {
			t.Fatal("expected mid-flight interrupt back to 全部 to start retargeted reflow")
		}
		tt.Advance(350 * time.Millisecond)
		if s.followGridMotion.active != nil {
			t.Fatal("expected followGridMotion to settle after duration")
		}
	})

	t.Run("keyboard_uses_faster_180ms_duration", func(t *testing.T) {
		s := newState()
		tt := newTestUI(t, s.view, 1320, 860)
		tt.Advance(350 * time.Millisecond)
		focused := false
		for i := 0; i < 40; i++ {
			tt.Key(0, ui.KeyTab)
			if tt.Focused(watchText.filterAll) {
				focused = true
				break
			}
		}
		if !focused {
			t.Fatal("could not focus 全部 via Tab")
		}
		tt.Key(0, ui.KeyRight)
		if !s.FollowOnlyUnwatched {
			t.Fatal("Right Arrow did not switch to 待看")
		}
		if s.followGridMotion.active == nil || s.followGridMotion.active.duration != gridKeyboardReflowDuration {
			t.Fatalf("expected keyboard filter switch to use %v, got %+v", gridKeyboardReflowDuration, s.followGridMotion.active)
		}
	})

	t.Run("reduced_motion_fades_150ms_and_resize_exempts", func(t *testing.T) {
		s := newState()
		tt := newTestUIWith(t, s.view, 1320, 860, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
		tt.Advance(200 * time.Millisecond)

		if err := tt.Click(watchText.filterUnwatched + " 1"); err != nil {
			t.Fatalf("click 待看 under reduced motion: %v", err)
		}
		if s.followGridMotion.active == nil || !s.followGridMotion.active.reduced || s.followGridMotion.active.duration != gridReducedDuration {
			t.Fatalf("expected reduced-motion 150ms fade transition, got %+v", s.followGridMotion.active)
		}
		// Resize settles immediately without motion.
		tt.SetSize(1120, 800)
		if s.followGridMotion.active != nil {
			t.Fatal("expected window resize to cancel active followGridMotion immediately")
		}
	})
}

func TestUIDownloadFilterPreservesSharedGroupsContinuously(t *testing.T) {
	s := uiFixture(t, "downloads")
	s.ReduceEffects = false
	s.Downloads = []Download{
		{ID: "dl-p", AnimeID: s.Catalog[0].ID, Title: "暂停任务甲", Episode: "01", Progress: 0.4, Paused: true, Bytes: 200 << 20},
		{ID: "dl-a", AnimeID: s.Catalog[1].ID, Title: "下载任务乙", Episode: "01", Progress: 0.5, DownSpeed: 2.0, Bytes: 200 << 20},
	}
	tt := newTestUI(t, s.view, 1280, 820)
	tt.Advance(350 * time.Millisecond)

	beforeGen := s.downloadFilterNav.disjointGen
	if err := tt.Click("下载中"); err != nil {
		t.Fatalf("click 下载中: %v", err)
	}
	if s.downloadFilterNav.disjoint {
		t.Fatal("expected 全部 -> 下载中 with shared group to stay in-place instead of disjoint swap")
	}
	if s.downloadFilterNav.disjointGen != beforeGen {
		t.Fatalf("expected shared filter switch to keep view generation %d, got %d", beforeGen, s.downloadFilterNav.disjointGen)
	}
	tt.Advance(40 * time.Millisecond)
	midImg := cloneRGBA(tt.Image())
	tt.Advance(300 * time.Millisecond)
	settledImg := cloneRGBA(tt.Image())
	if diffs := countDiffPixels(midImg, settledImg, ui.Rect{X: sidebarWidth, Y: 180, W: 1000, H: 600}, 18); diffs < 80 {
		t.Fatalf("expected surviving group to glide vertically during shared filter switch, got %d diff pixels", diffs)
	}
	uiRequireText(t, tt, "下载任务乙")

	// Disjoint switch (下载中 -> 已暂停) advances disjointGen so directional slide runs.
	if err := tt.Click("已暂停"); err != nil {
		t.Fatalf("click 已暂停: %v", err)
	}
	if !s.downloadFilterNav.disjoint || s.downloadFilterNav.disjointGen != beforeGen+1 {
		t.Fatalf("expected disjoint filter switch to increment view generation, got %+v", s.downloadFilterNav)
	}
	tt.Advance(320 * time.Millisecond)
	uiRequireText(t, tt, "暂停任务甲")
}

func TestUIMenuStaggerHalfwayAndKeyboardInitialFocus(t *testing.T) {
	t.Run("stagger_waits_for_panel_unfold_and_accelerates_on_keyboard", func(t *testing.T) {
		s := uiFixture(t, "episodes")
		s.LibraryID = s.Subscriptions[0].ID
		s.ReduceEffects = false
		tt := newTestUI(t, s.view, 1320, 860)
		tt.Advance(350 * time.Millisecond)

		if err := tt.Click("更多操作"); err != nil {
			t.Fatalf("click 更多操作: %v", err)
		}
		item0 := requireLayoutBound(t, tt, "查看资源", 1320, 860)
		// At 60ms (before the 80ms halfway unfold delay), item 0 stays hidden.
		tt.Advance(60 * time.Millisecond)
		if early := countNonBackgroundPixels(tt.Image(), item0, lightPalette.surface); early != 0 {
			t.Fatalf("expected menu item 0 to stay hidden at 60ms before panel unfolds halfway, got %d pixels", early)
		}
		// After baseDelay + fade, item 0 is visible.
		tt.Advance(140 * time.Millisecond)
		if visible := countNonBackgroundPixels(tt.Image(), item0, lightPalette.surface); visible < 20 {
			t.Fatalf("expected menu item 0 visible after halfway stagger, got %d pixels", visible)
		}
	})

	t.Run("keyboard_open_cascading_menu_highlights_first_item_immediately", func(t *testing.T) {
		s := uiFixture(t, "episodes")
		s.LibraryID = s.Subscriptions[0].ID
		s.ReduceEffects = false
		tt := newTestUI(t, s.view, 1320, 860)
		tt.Advance(350 * time.Millisecond)

		focused := false
		for i := 0; i < 40; i++ {
			tt.Key(0, ui.KeyTab)
			if tt.Focused("更多操作") {
				focused = true
				break
			}
		}
		if !focused {
			t.Fatal("could not focus 更多操作 via Tab")
		}
		tt.Key(0, ui.KeyEnter)
		if !s.LibraryMenuOpen {
			t.Fatal("Enter on focused 更多操作 did not open cascading menu")
		}
		tt.Advance(240 * time.Millisecond)
		// Pressing Enter immediately activates the first item (查看资源) without needing KeyDown first.
		tt.Key(0, ui.KeyEnter)
		if s.Page != "detail" || !s.ViewResources {
			t.Fatalf("expected immediate Enter after keyboard open to activate first menu item (查看资源), got page=%q viewResources=%v", s.Page, s.ViewResources)
		}
	})
}

func TestUIFollowAndLibraryToDetailHeroAndFocus(t *testing.T) {
	t.Run("follow_new_resources_carries_poster_and_restores_trigger", func(t *testing.T) {
		s := uiFixture(t, "following")
		s.ReduceEffects = false
		s.Subscriptions[0].NewCount = 2
		tt := newTestUI(t, s.view, 1320, 860)
		tt.Advance(350 * time.Millisecond)

		newBtnLabel := fmt.Sprintf("新资源 2 条 %s", s.Subscriptions[0].GroupName)
		if err := tt.Click(newBtnLabel); err != nil {
			t.Fatalf("click %q: %v", newBtnLabel, err)
		}
		if s.Page != "detail" || !s.ViewResources || s.followDetailNav.subID != s.Subscriptions[0].ID {
			t.Fatalf("expected followDetailNav on detail entry, got page=%q nav=%+v", s.Page, s.followDetailNav)
		}
		if !tt.Focused("返回我的追番") {
			t.Fatal("expected entering detail from following to focus 返回我的追番")
		}
		tt.Advance(40 * time.Millisecond)
		tt.Frame()
		flight, cover := s.libraryCover.flight, s.libraryCover.shown
		if flight == nil || !browseRectVisible(cover.box) || !browseRectVisible(s.libraryCover.titleShown.title) {
			t.Fatal("the poster and title did not travel into the resource page")
		}
		if cover.box == flight.from.box || cover.box == s.libraryCover.painted[s.Subscriptions[0].ID].box {
			t.Fatalf("the poster is not between its endpoints: %+v", cover.box)
		}

		tt.Key(s.backShortcut())
		if s.Page != "following" {
			t.Fatalf("返回快捷键未回到追番页，当前页面为 %q", s.Page)
		}
		if !s.followDetailNav.keyboard {
			t.Fatal("expected keyboard return to mark followDetailNav.keyboard=true")
		}
		if reversed := s.libraryCover.flight; reversed == nil || reversed.from.box != cover.box {
			t.Fatalf("the poster did not reverse from its last frame: %+v", cover.box)
		}
		tt.Advance(20 * time.Millisecond)
		if !tt.Focused(newBtnLabel) {
			t.Fatalf("expected returning from detail to restore focus to %q", newBtnLabel)
		}
	})

	t.Run("browse_opened_library_to_resources_matches_hero_then_returns_to_following", func(t *testing.T) {
		s := uiFixture(t, "browse")
		s.ReduceEffects = false
		sub := s.Subscriptions[0]
		s.openLibraryFrom(sub.ID, browseDetailReturn)
		tt := newTestUI(t, s.view, 1320, 860)
		tt.Advance(350 * time.Millisecond)

		if err := tt.Click("更多操作"); err != nil {
			t.Fatalf("click 更多操作: %v", err)
		}
		tt.Advance(250 * time.Millisecond)
		if err := tt.Click("查看资源"); err != nil {
			t.Fatalf("click 查看资源: %v", err)
		}
		if !s.followDetailNav.fromBrowseHero {
			t.Fatal("expected entering detail from browse-opened library to arm fromBrowseHero match bridge")
		}
		if !tt.Focused("返回我的追番") {
			t.Fatal("expected focus on 返回我的追番 after entering detail from library")
		}
		// After the entry hero window completes, fromBrowseHero clears so returning to following matches followCoverMatch.
		tt.Advance(360 * time.Millisecond)
		if s.followDetailNav.fromBrowseHero {
			t.Fatal("expected fromBrowseHero bridge to hand over to followCoverMatch after entry flight")
		}
	})
}

func TestUIScrollTopbarTitleHandoffContinuousWithoutPop(t *testing.T) {
	// Normal motion: page title and topbar title meet continuously in both opacity
	// and effective rendered font size at topbarTitleHandoff (no fade-to-0 / 0.45 pop).
	pageOp, pageScale, _ := topbarHandoffTransform(topbarTitleHandoff-0.0001, false, false)
	topOp, topScale, _ := topbarHandoffTransform(topbarTitleHandoff, true, false)
	if math.Abs(float64(pageOp-topOp)) > 0.02 {
		t.Fatalf("opacity discontinuity at topbar handoff: page=%.3f topbar=%.3f", pageOp, topOp)
	}
	if pageOp < 0.85 {
		t.Fatalf("expected page title to stay solid before handoff instead of disappearing first, got opacity=%.3f", pageOp)
	}
	pageEffective := float32(textTitle) * pageScale
	topEffective := float32(textControl) * topScale
	if math.Abs(float64(pageEffective-topEffective)) > 0.25 {
		t.Fatalf("effective font-size jump at topbar handoff: page=%.2f DIP topbar=%.2f DIP", pageEffective, topEffective)
	}

	// Reduced motion: both meet smoothly at 0 opacity with identity scale and zero Y offset.
	rPageOp, rPageScale, rPageY := topbarHandoffTransform(topbarTitleHandoff-0.0001, false, true)
	rTopOp, rTopScale, rTopY := topbarHandoffTransform(topbarTitleHandoff, true, true)
	if rPageOp > 0.02 || rTopOp > 0.02 {
		t.Fatalf("reduced-motion handoff should meet at 0 opacity without pop, got page=%.3f topbar=%.3f", rPageOp, rTopOp)
	}
	if rPageScale != 1 || rTopScale != 1 || rPageY != 0 || rTopY != 0 {
		t.Fatalf("reduced-motion handoff must omit scale/translate: page=(%.2f,%.2f) top=(%.2f,%.2f)", rPageScale, rPageY, rTopScale, rTopY)
	}
}

func TestUIDetailDisclosuresRotateChevronShiftSiblingsAndReducedFade(t *testing.T) {
	s := uiFixture(t, "detail")
	s.ReduceEffects = false
	s.Editing = false
	s.Backfill = false
	s.ViewResources = false
	s.VersionSetup = true
	s.TitleSetup = false
	s.setupVersions()

	tt := newTestUIWith(t, s.view, 1280, 960, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt.Advance(200 * time.Millisecond)

	// Under reduced motion, expanding 自选集数 / 查看明细 starts a 150ms pure opacity fade.
	if err := tt.Click("自选集数 / 查看明细 (2) ▾"); err != nil {
		t.Fatalf("click episode details toggle: %v", err)
	}
	if !s.ShowEpisodeDetails {
		t.Fatal("clicking episode details toggle did not expand panel")
	}
	if !tt.FramePending() {
		t.Fatal("expected reduced-motion 150ms reveal frame pending for episode-details-panel")
	}
	if st, ok := s.revealFades["episode-details-panel"]; !ok || st.started.IsZero() {
		t.Fatalf("expected episode-details-panel reduced reveal timer active, got %+v", st)
	}
	tt.Advance(200 * time.Millisecond)
	if err := tt.Click("收起明细 ▴"); err != nil {
		t.Fatalf("click collapse details: %v", err)
	}
	if s.ShowEpisodeDetails {
		t.Fatal("clicking 收起明细 did not collapse panel")
	}
}

func TestUIModalFastStartSlowSettleExitAndReducedCloseFade(t *testing.T) {
	t.Run("reduced_motion_dialog_close_fades_out_150ms_without_blocking_accessibility", func(t *testing.T) {
		s := uiFixture(t, "browse")
		s.ReduceEffects = false
		s.Platform = "windows"
		s.TrayAvailable = true
		s.CustomWindowControls = true
		s.WindowClose = func() { s.requestClose() }
		tt := ui.NewTesterWith(s.view, 1280, 820, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
		tt.Advance(200 * time.Millisecond)
		closedBase := cloneImage(tt.Image())

		if err := tt.Click("关闭窗口"); err != nil {
			t.Fatalf("click 关闭窗口: %v", err)
		}
		tt.Advance(200 * time.Millisecond)
		if !tt.HasText(windowText.question) {
			t.Fatal("close dialog content missing")
		}
		title := requireLayoutBound(t, tt, windowText.question, 1280, 820)
		openFrame := cloneImage(tt.Image())

		tt.Key(0, ui.KeyEscape)
		if s.ClosePrompt {
			t.Fatal("Escape did not close close dialog")
		}
		if tt.HasText(windowText.question) {
			t.Fatal("closed dialog should leave accessibility tree immediately under reduced motion")
		}
		if diff := countDiffPixels(openFrame, tt.Image(), title, 2); diff > 0 {
			t.Fatalf("dialog title changed %d pixels on the first closing frame", diff)
		}
		tt.Advance(60 * time.Millisecond)
		if !tt.FramePending() {
			t.Fatal("expected reduced-motion dialog close to fade out over 150ms")
		}
		panelProbe := ui.Rect{X: 380, Y: 100, W: 520, H: 600}
		if midDiff := countDiffPixels(tt.Image(), closedBase, panelProbe, 4); midDiff < 200 {
			t.Fatalf("expected visible reduced-motion dialog fade-out at 60ms, got %d diff pixels", midDiff)
		}
		trigger := requireLayoutBound(t, tt, "关闭窗口", 1280, 820)
		x, y := trigger.X+trigger.W/2, trigger.Y+trigger.H/2
		tt.Press(x, y)
		midFade := cloneImage(tt.Image())
		midAlpha := s.closeDialogNav.fadeShown
		tt.Release(x, y)
		if !s.ClosePrompt {
			t.Fatal("the close trigger could not reopen the dialog while it faded")
		}
		if diff := countDiffPixels(midFade, tt.Image(), title, 24); diff > 0 || s.closeDialogNav.fadeShown != midAlpha {
			t.Fatalf("reopening snapped the dialog: %d changed pixels, opacity %.3f to %.3f", diff, midAlpha, s.closeDialogNav.fadeShown)
		}
		tt.Advance(200 * time.Millisecond)
		tt.Key(0, ui.KeyEscape)
		tt.Advance(140 * time.Millisecond)
		tt.Advance(60 * time.Millisecond)
		if residual := countDiffPixels(tt.Image(), closedBase, panelProbe, 8); residual != 0 {
			t.Fatalf("expected clean canvas after 150ms reduced-motion dialog fade-out, got %d residual pixels", residual)
		}
	})

	t.Run("top_notice_banner_expands_with_fast_start_slow_settle_exit", func(t *testing.T) {
		s := uiFixture(t, "browse")
		s.ReduceEffects = false
		s.SoftwareUpdate = softwareUpdate{Available: true, Release: softwareTestRelease()}
		tt := newTestUI(t, s.view, 1320, 860)
		tt.Advance(350 * time.Millisecond)
		if err := tt.Click(softwareText.notes); err != nil {
			t.Fatalf("click notice: %v", err)
		}
		tr := s.modalPanelTransition(&ui.Context{}, s.softwareDialogNav.origin, false)
		// Verify ExitEase is fast-start-slow-settle (at t=0.25, progress > 0.45, unlike EaseIn where 0.25^2 = 0.0625).
		if tr.ExitEase == nil || tr.ExitEase(0.25) < 0.45 {
			t.Fatalf("expected modal ExitEase to be fast-start-slow-settle cubic-bezier(.32,.72,0,1), got f(0.25)=%v", tr.ExitEase(0.25))
		}
	})
}

func TestUIBrowseWrappedTitleStaysVisible(t *testing.T) {
	s := uiFixture(t, "browse")
	s.ReduceEffects = false
	s.Appearance = appearanceLight
	s.Catalog = s.Catalog[:1]
	s.Catalog[0].Title = "Dipper 银河铁道：第七观测站旅人"
	s.Catalog[0].Cover = ""
	s.Subscriptions = nil
	s.KnownAnime[s.Catalog[0].ID] = s.Catalog[0]
	label := "查看 " + s.Catalog[0].Title
	tt := ui.NewTester(s.view, 1040, 900)
	tt.UseScreenReader()
	tt.Advance(350 * time.Millisecond)
	if err := tt.Click(label); err != nil {
		t.Fatal(err)
	}
	flight := s.browseMotion.flight
	if flight == nil {
		t.Fatal("the poster did not start a detail flight")
	}
	from, to := flight.from.title, s.browseMotion.panel.title.box
	if from.H < 40 || to.H > 35 || to.H < 20 {
		t.Fatalf("fixture must change from a wrapped poster title to one detail line: from=%+v to=%+v", from, to)
	}
	first := flight.frame(flight.started, s.browseMotion.panel.frame())
	if first.titleImage.bitmap == nil || first.title != from || first.titleImage.bitmap != flight.from.titleImage.bitmap {
		t.Error("the first frame should paint the original poster title")
	}
	for elapsed := time.Millisecond; elapsed < flight.duration; elapsed += time.Millisecond {
		if flight.progress(flight.started.Add(elapsed)) >= .38 {
			tt.Advance(elapsed)
			tt.Frame()
			break
		}
	}
	moving := s.browseMotion.shown.title
	band := ui.Rect{X: moving.X, Y: moving.Y + 5, W: 90, H: 25}
	before := tt.Image()
	if ink := countColorNearPixels(before, band, lightPalette.ink, 40); ink < 30 {
		t.Errorf("wrapped title disappeared in flight: %d ink pixels in %+v", ink, band)
	}
	tt.Key(0, ui.KeyEscape)
	if diff := countDiffPixels(before, tt.Image(), band, 0); diff != 0 {
		t.Errorf("Escape changed %d pixels in the moving title's first line", diff)
	}
	if s.browseDetail != nil || !tt.Focused(label) {
		t.Error("Escape during entry should close the detail and restore poster focus")
	}
	tt.Advance(350 * time.Millisecond)
	if s.browseMotion.flight != nil {
		t.Fatal("the title did not finish its return to the poster")
	}
}

func TestUIBrowseWrappedTitleReflowsAtLargeTextScale(t *testing.T) {
	s := uiFixture(t, "browse")
	s.ReduceEffects = false
	s.Appearance = appearanceDark
	s.Catalog = s.Catalog[:1]
	s.Catalog[0].Title = "星海 Dipper 银河铁道观测站与旅人"
	s.KnownAnime[s.Catalog[0].ID] = s.Catalog[0]
	label := "查看 " + s.Catalog[0].Title
	tt := ui.NewTester(s.view, 1440, 1120)
	tt.UseScreenReader()
	tt.SetPreferences(ui.Preferences{TextScale: 2})
	tt.Advance(350 * time.Millisecond)
	if err := tt.Click(label); err != nil {
		t.Fatal(err)
	}
	opening := s.browseMotion.flight
	panel := s.browseMotion.panel.frame()
	if opening == nil || panel.panel.modal {
		t.Fatal("expected a poster flight into the wide drawer")
	}
	if opening.from.titleLayout.font.Size != float32(textBody)*2 || panel.titleLayout.font.Size != float32(textTitle)*2 {
		t.Fatalf("title measurements missed doubled text: poster=%v detail=%v", opening.from.titleLayout.font.Size, panel.titleLayout.font.Size)
	}
	tt.Advance(85 * time.Millisecond)
	tt.Frame()
	moving := s.browseMotion.shown
	if len(moving.titleGlyphs) == 0 || moving.titleImage.bitmap != nil {
		t.Fatal("different break positions should use one moving set of glyphs")
	}
	changesLine := false
	runes := []rune(s.Catalog[0].Title)
	_, fromBreaks := opening.from.titleLayout.glyphs(runes)
	_, toBreaks := panel.titleLayout.glyphs(runes)
	for i, step := range opening.titlePath {
		fromLine, _ := slices.BinarySearch(fromBreaks, step.from.start+1)
		toLine, _ := slices.BinarySearch(toBreaks, step.to.start+1)
		if fromLine != toLine {
			fromY := step.from.origin.Y - opening.titlePath[0].from.origin.Y
			toY := step.to.origin.Y - opening.titlePath[0].to.origin.Y
			at := moving.titleGlyphs[i].origin.Y - moving.titleGlyphs[0].origin.Y
			changesLine = at > min(fromY, toY) && at < max(fromY, toY)
			break
		}
	}
	if !changesLine {
		t.Error("a group should be drawn between its original and destination lines")
	}
	end := opening.frame(opening.started.Add(opening.duration), panel)
	if end.title != panel.title || end.titleImage.bitmap != panel.titleImage.bitmap || len(end.titleGlyphs) != 0 {
		t.Error("the last frame should align with the real detail title")
	}
	tt.Advance(350 * time.Millisecond)
	tt.Key(0, ui.KeyEscape)
	closing := s.browseMotion.flight
	if closing == nil || closing.duration != 220*time.Millisecond || !tt.Focused(label) {
		t.Fatal("keyboard close should start a shorter return and restore focus")
	}
	tt.Advance(65 * time.Millisecond)
	tt.Frame()
	if len(s.browseMotion.shown.titleGlyphs) == 0 {
		t.Error("closing should return the same title through the line change")
	}
	tt.Key(0, ui.KeyEnter)
	tt.Advance(350 * time.Millisecond)
	if !tt.Focused("关闭番剧详情") || s.browseDetail == nil || s.browseMotion.flight != nil {
		t.Fatal("Enter during the return should reopen and settle the detail")
	}
}

func TestUIBrowseFlightWithMissingCover(t *testing.T) {
	s := uiFixture(t, "browse")
	s.ReduceEffects = false
	s.Catalog[0].Cover = ""
	tt := newTestUI(t, s.view, 1320, 860)
	tt.Advance(350 * time.Millisecond)
	if err := tt.Click("查看 " + s.Catalog[0].Title); err != nil {
		t.Fatalf("click missing-cover card: %v", err)
	}
	tt.Advance(140 * time.Millisecond)
	tt.Advance(320 * time.Millisecond)
	if s.browseDetail == nil || s.browseDetail.anime.ID != s.Catalog[0].ID {
		t.Fatal("missing-cover browse detail did not settle cleanly")
	}
}

func TestUITrackerListToDetailSharedTitleFlight(t *testing.T) {
	s := uiFixture(t, "settings")
	s.ReduceEffects = false
	tt := newTestUI(t, s.view, 1280, 860)
	tt.Advance(350 * time.Millisecond)

	uiScrollTo(t, tt, "管理地址")
	tt.Advance(200 * time.Millisecond)
	if err := tt.Click("管理地址"); err != nil {
		t.Fatalf("click 管理地址: %v", err)
	}
	tt.Advance(350 * time.Millisecond)

	srcTitle := requireLayoutBound(t, tt, "Dipper 推荐清单", 1280, 860)
	if err := tt.Click("查看 Dipper 推荐清单"); err != nil {
		t.Fatalf("click 查看 Dipper 推荐清单: %v", err)
	}
	if !tt.Focused("返回下载来源") {
		t.Fatal("entering tracker list detail did not focus 返回下载来源")
	}
	tt.Advance(60 * time.Millisecond)
	if !tt.FramePending() {
		t.Fatal("expected tracker list-to-detail shared title flight to animate at 60ms")
	}
	tt.Advance(320 * time.Millisecond)
	dstTitle := requireLayoutBound(t, tt, "Dipper 推荐清单", 1280, 860)
	if math.Abs(float64(srcTitle.Y-dstTitle.Y)) < 8 {
		t.Fatalf("expected detail page title to occupy different header position from list row: src=%+v dst=%+v", srcTitle, dstTitle)
	}

	// Return and verify focus restores to the source row action.
	if err := tt.Click("返回下载来源"); err != nil {
		t.Fatalf("click 返回下载来源: %v", err)
	}
	tt.Advance(320 * time.Millisecond)
	if !tt.Focused("查看 Dipper 推荐清单") {
		t.Fatal("returning from tracker list detail did not restore focus to 查看 Dipper 推荐清单")
	}
}

func TestUIListEaseInOutAndEmptyStateToGridExitFade(t *testing.T) {
	// 1. Same-screen list row reorder uses ease-in-out (non-spring) with 30% exit fade.
	tr := reorderRowTransition(false)
	if tr.Animation == nil || tr.Animation.Spring.Duration != 0 || tr.Animation.Duration != 200*time.Millisecond {
		t.Fatalf("expected same-screen row reorder to use 200ms ease-in-out instead of spring, got %+v", tr.Animation)
	}
	if tr.ExitDuration != 60*time.Millisecond {
		t.Fatalf("expected exiting list rows to fade out in first 30%% (60ms), got %v", tr.ExitDuration)
	}

	// 2. Clearing browse search from empty state back to matching posters captures the empty
	// state for 0-30% fade-out and delays entering cards until 45% progress.
	s := uiFixture(t, "browse")
	s.ReduceEffects = false
	tt := newTestUI(t, s.view, 1320, 860)
	tt.Advance(350 * time.Millisecond)

	s.Search = "不存在的番剧名XYZ"
	s.browseSearchChanged = true
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	if !tt.HasText("没有找到这部番剧") {
		t.Fatal("expected empty search state")
	}
	if s.browseGridMotion.emptyImage.bitmap == nil {
		t.Fatal("expected empty search state bitmap to be captured for exit fade")
	}

	if err := tt.Click("清除筛选"); err != nil {
		t.Fatalf("click 清除筛选: %v", err)
	}
	if s.browseGridMotion.active == nil || s.browseGridMotion.active.fromEmpty.bitmap == nil {
		t.Fatal("expected clearing empty search to capture fromEmpty for 0-30% fade-out")
	}
	// At 30% progress (66ms of 220ms), entering cards should still wait until 45%.
	if _, visibleAt30 := gridEnteringCard(gridCardCapture{box: ui.Rect{W: 100, H: 100}}, 0.30, s.browseGridMotion.active); visibleAt30 {
		t.Fatal("expected entering cards after empty-state exit to wait until 45% progress")
	}
	if _, visibleAt60 := gridEnteringCard(gridCardCapture{box: ui.Rect{W: 100, H: 100}}, 0.60, s.browseGridMotion.active); !visibleAt60 {
		t.Fatal("expected entering cards after empty-state exit to fade in past 45% progress")
	}
	tt.Advance(320 * time.Millisecond)
	if !tt.HasText(s.Catalog[0].Title) {
		t.Fatal("expected catalog cards visible after clearing empty search")
	}
}

func TestUIElasticIndicatorAlignmentDuringGroupLayerFade(t *testing.T) {
	countDarkPixels := func(img *image.RGBA, area ui.Rect, scale float32) int {
		b := img.Bounds()
		x0 := max(b.Min.X, int(area.X*scale))
		y0 := max(b.Min.Y, int(area.Y*scale))
		x1 := min(b.Max.X, int((area.X+area.W)*scale))
		y1 := min(b.Max.Y, int((area.Y+area.H)*scale))
		n := 0
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				px := img.RGBAAt(x, y)
				if px.R < 170 && px.G < 170 && px.B < 170 {
					n++
				}
			}
		}
		return n
	}

	assertLightCardAligned := func(t *testing.T, tt *ui.Tester, scale float32, stage string) {
		t.Helper()
		lightCard, ok := tt.Find(appearanceText.light)
		if !ok {
			t.Fatalf("%s: missing light card", stage)
		}
		darkCard, ok := tt.Find(appearanceText.dark)
		if !ok {
			t.Fatalf("%s: missing dark card", stage)
		}
		img := tt.Image()
		// The 2px accent border must sit on the selected light card's top edge,
		// not shifted down-right below the dark/system cards.
		topEdge := ui.Rect{X: lightCard.X + 16, Y: lightCard.Y - 1, W: lightCard.W - 32, H: 4}
		if onCard := countDarkPixels(img, topEdge, scale); onCard < int(40*scale) {
			t.Fatalf("%s: expected selected light card top border on lightCard=%+v, got only %d dark pixels", stage, lightCard, onCard)
		}
		belowCards := ui.Rect{X: darkCard.X, Y: darkCard.Y + darkCard.H + 8, W: darkCard.W * 2, H: 72}
		if stray := countDarkPixels(img, belowCards, scale); stray > 0 {
			t.Fatalf("%s: appearance elastic indicator shifted below dark/system cards (%d stray dark pixels in %+v)", stage, stray, belowCards)
		}
	}

	for _, tc := range []struct {
		name    string
		scale   float32
		reduced bool
	}{
		{name: "page_enter_scale1", scale: 1},
		{name: "page_enter_scale125", scale: 1.25},
		{name: "page_enter_scale150", scale: 1.5},
		{name: "reduced_motion_fade", scale: 1, reduced: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := uiFixture(t, "browse")
			s.ReduceEffects = tc.reduced
			s.Appearance = appearanceLight
			tt := ui.NewTester(s.view, 1320, 860)
			if tc.scale != 1 {
				tt.SetScale(tc.scale)
			}
			tt.Advance(350 * time.Millisecond)

			if err := tt.Click("设置"); err != nil {
				t.Fatalf("click 设置: %v", err)
			}
			if tc.reduced {
				// Mid-fade during the 150ms reduced-motion page opacity transition (groupLayer active).
				tt.Advance(80 * time.Millisecond)
				assertLightCardAligned(t, tt, tc.scale, "reduced_mid_fade")
				tt.Advance(140 * time.Millisecond)
				assertLightCardAligned(t, tt, tc.scale, "reduced_settled")
				return
			}
			// Advance past the 130ms exiting browse ghost while page-settings is still
			// fading in via groupLayer (160ms..336ms), then settle.
			for _, step := range []struct {
				label string
				dt    time.Duration
			}{
				{"enter_176ms", 176 * time.Millisecond},
				{"enter_256ms", 80 * time.Millisecond},
				{"enter_320ms", 64 * time.Millisecond},
				{"settled", 400 * time.Millisecond},
			} {
				tt.Advance(step.dt)
				assertLightCardAligned(t, tt, tc.scale, step.label)
			}

			// Verify scrolling and switching active theme cards keep the indicator aligned.
			s.SettingsScroll.Y = 80
			tt.Frame()
			tt.Advance(60 * time.Millisecond)
			assertLightCardAligned(t, tt, tc.scale, "scrolled")

			if err := tt.Click(appearanceText.dark); err != nil {
				t.Fatalf("click 夜间: %v", err)
			}
			tt.Advance(340 * time.Millisecond)
			darkCard, ok := tt.Find(appearanceText.dark)
			if !ok {
				t.Fatal("missing dark card after switch")
			}
			// Dark appearance uses light accent (#efece6); check border sits on darkCard, not below it.
			img := tt.Image()
			px := img.RGBAAt(int((darkCard.X+darkCard.W/2)*tc.scale), int((darkCard.Y+1)*tc.scale))
			if px.R < 180 || px.G < 180 || px.B < 180 {
				t.Fatalf("expected light accent border on selected dark card at %+v, got pixel %v", darkCard, px)
			}
		})
	}

	t.Run("sibling_segmented_indicator_during_page_enter", func(t *testing.T) {
		s := uiFixture(t, "browse")
		s.ReduceEffects = false
		s.Appearance = appearanceLight
		tt := newTestUI(t, s.view, 1320, 860)
		tt.Advance(350 * time.Millisecond)

		if err := tt.Click("下载"); err != nil {
			t.Fatalf("click 下载: %v", err)
		}
		// Mid-enter while page-downloads fades inside groupLayer.
		tt.Advance(192 * time.Millisecond)
		midImg := cloneImage(tt.Image())
		tt.Advance(450 * time.Millisecond)
		settledImg := cloneImage(tt.Image())

		allSeg, ok := tt.Find("全部")
		if !ok {
			t.Fatal("missing download filter 全部 segment")
		}
		// At rest the canvas below/right of the segmented track where the (+220, +56)
		// layer-offset bug would drop the thumb is plain background (or list area).
		// Check the exact thumb brightness on the active 全部 segment at 192ms vs settled:
		// without the fix, the thumb is missing from 全部 during the entire groupLayer fade.
		sampleBg := func(img *image.RGBA, r ui.Rect) color.RGBA {
			return img.RGBAAt(int(r.X+4), int(r.Y+4))
		}
		midPx := sampleBg(midImg, allSeg)
		settledPx := sampleBg(settledImg, allSeg)
		// segThumb is bright (#fcfbf8 ~ 252), sunken track is darker (#e7e3da ~ 231).
		if int(settledPx.R)-int(midPx.R) > 10 {
			t.Fatalf("download-filter elastic thumb shifted off active segment during page enter: mid=%v settled=%v seg=%+v", midPx, settledPx, allSeg)
		}
	})
}

func TestUIDownloadOverlappingFilterContinuity(t *testing.T) {
	newState := func(t *testing.T) *State {
		t.Helper()
		s := uiFixture(t, "downloads")
		s.ReduceEffects = false
		s.Downloads = []Download{
			{ID: "dl-first-paused", AnimeID: s.Catalog[0].ID, Title: "极长标题测试——暂停中的第一集（含多段字幕与版本信息）", Episode: "01", Progress: 0.4, Paused: true, Bytes: 240 << 20},
			{ID: "dl-mid-active", AnimeID: s.Catalog[1].ID, Title: "短名", Episode: "01", Progress: 0.55, DownSpeed: 2 * 1024 * 1024, Bytes: 320 << 20},
			{ID: "dl-last-paused", AnimeID: s.Catalog[2].ID, Title: "末项暂停任务", Episode: "02", Progress: 0.2, Paused: true, Bytes: 180 << 20},
		}
		return s
	}

	t.Run("fades_exits_early_moves_retained_items_fades_entries_late_and_interrupts", func(t *testing.T) {
		s := newState(t)
		tt := newTestUI(t, s.view, 1320, 900)
		tt.Advance(350 * time.Millisecond)
		tt.Frame()

		m := &s.downloadListMotion
		departKey := "task-dl-first-paused"
		surviveKey := "task-dl-mid-active"
		startSurvive := m.current.pieces[surviveKey].box
		if !browseRectVisible(startSurvive) || !browseRectVisible(m.current.pieces[departKey].box) {
			t.Fatalf("expected resting download rows to be captured: survive=%+v depart=%+v", startSurvive, m.current.pieces[departKey].box)
		}

		// Switch 全部 -> 下载中 (overlapping: dl-mid-active stays, paused tasks depart).
		if err := tt.Click("下载中"); err != nil {
			t.Fatalf("click 下载中: %v", err)
		}
		if m.duration != gridSearchDuration {
			t.Fatalf("expected pointer overlapping filter duration %v, got %v", gridSearchDuration, m.duration)
		}
		// At 35ms (~16% of 220ms), departing row is fading out (0-30% window) and surviving row is mid-travel.
		tt.Advance(35 * time.Millisecond)
		tt.Frame()
		departMid := m.shown.pieces[departKey]
		if departMid.opacity <= 0 || departMid.opacity >= 1 {
			t.Fatalf("expected departing row to fade out in 0-30%% window, got opacity=%.2f", departMid.opacity)
		}
		surviveMid := m.shown.pieces[surviveKey]
		surviveEnd := m.current.pieces[surviveKey].box
		if surviveMid.opacity != 1 || surviveMid.box.Y >= startSurvive.Y || surviveMid.box.Y <= surviveEnd.Y {
			t.Fatalf("expected surviving row to travel smoothly from %.1f to %.1f, got %.1f (opacity=%.2f)", startSurvive.Y, surviveEnd.Y, surviveMid.box.Y, surviveMid.opacity)
		}

		// Mid-flight rapid reversal back to 全部 retargets directly from the painted frame.
		if err := tt.Click("全部"); err != nil {
			t.Fatalf("reverse click 全部: %v", err)
		}
		tt.Frame()
		if from := m.from.pieces[surviveKey].box; from.Y != surviveMid.box.Y {
			t.Fatalf("expected mid-flight reversal to start from painted Y=%.1f, got %.1f", surviveMid.box.Y, from.Y)
		}
		tt.Advance(260 * time.Millisecond)
		tt.Frame()
		if m.duration != 0 {
			t.Fatalf("expected reversed filter switch to settle, remaining duration=%v", m.duration)
		}
		if got := m.current.pieces[surviveKey].box; got != startSurvive {
			t.Fatalf("resting box after round-trip drifted: got=%+v want=%+v", got, startSurvive)
		}

		// Settled switch to 下载中, then return to 全部 to verify late entry fade (50-100%).
		if err := tt.Click("下载中"); err != nil {
			t.Fatalf("click 下载中: %v", err)
		}
		tt.Advance(260 * time.Millisecond)
		tt.Frame()
		if err := tt.Click("全部"); err != nil {
			t.Fatalf("click 全部: %v", err)
		}
		tt.Advance(60 * time.Millisecond) // ~27% < 50%: entering row still hidden
		tt.Frame()
		if early := m.shown.pieces[departKey]; early.opacity != 0 {
			t.Fatalf("expected entering row to wait until halfway before fading in, got opacity=%.2f", early.opacity)
		}
		tt.Advance(95 * time.Millisecond) // 155ms (~70%): entering row fading in
		tt.Frame()
		if late := m.shown.pieces[departKey]; late.opacity <= 0 || late.opacity >= 1 {
			t.Fatalf("expected entering row to fade in after halfway, got opacity=%.2f", late.opacity)
		}
		tt.Advance(100 * time.Millisecond)
		tt.Frame()
		if m.duration != 0 {
			t.Fatalf("expected entry filter switch to settle, duration=%v", m.duration)
		}
	})

	t.Run("keyboard_accelerates_and_preserves_focus", func(t *testing.T) {
		s := newState(t)
		tt := ui.NewTester(s.view, 1320, 900)
		tt.UseScreenReader()
		tt.Advance(350 * time.Millisecond)
		tt.Frame()

		focused := false
		for step := 0; step < 50; step++ {
			tt.Key(0, ui.KeyTab)
			if tt.Focused("全部") {
				focused = true
				break
			}
		}
		if !focused {
			t.Fatal("could not focus 全部 download filter via Tab")
		}
		tt.Key(0, ui.KeyRight)
		m := &s.downloadListMotion
		if s.DownloadFilter != downloadsDownloading || m.duration != gridKeyboardReflowDuration {
			t.Fatalf("expected keyboard overlapping filter duration %v, got filter=%d duration=%v", gridKeyboardReflowDuration, s.DownloadFilter, m.duration)
		}
		if !tt.Focused("下载中") {
			t.Fatal("expected focus to move to active 下载中 filter on keyboard switch")
		}
		tt.Advance(220 * time.Millisecond)
		tt.Frame()
		if m.duration != 0 {
			t.Fatalf("expected keyboard filter switch to settle, duration=%v", m.duration)
		}
	})

	t.Run("reduced_motion_dark_scrolled_and_resize_exempt", func(t *testing.T) {
		s := newState(t)
		s.Appearance = appearanceDark
		s.DownloadScroll.Y = 120
		tt := ui.NewTesterWith(s.view, 1120, 760, ui.TesterOptions{Dark: true, Preferences: ui.Preferences{ReduceMotion: true}})

		m := &s.downloadListMotion
		surviveKey := "task-dl-mid-active"
		if err := tt.Click("下载中"); err != nil {
			t.Fatalf("click 下载中 under reduced motion: %v", err)
		}
		if m.duration != gridReducedDuration {
			t.Fatalf("expected reduced motion overlapping filter duration %v, got %v", gridReducedDuration, m.duration)
		}
		tt.Advance(50 * time.Millisecond)
		tt.Frame()
		// Reduced motion must not translate surviving rows spatially.
		if shown, rest := m.shown.pieces[surviveKey].box, m.current.pieces[surviveKey].box; shown.Y != rest.Y {
			t.Fatalf("expected no spatial Y translation under reduced motion: shown=%.1f rest=%.1f", shown.Y, rest.Y)
		}
		tt.Advance(130 * time.Millisecond)
		tt.Frame()
		if m.duration != 0 {
			t.Fatalf("expected reduced motion filter switch to settle, duration=%v", m.duration)
		}

		// Resize mid-flight settles immediately without animation.
		tt.SetPreferences(ui.Preferences{ReduceMotion: false})
		if err := tt.Click("全部"); err != nil {
			t.Fatalf("click 全部: %v", err)
		}
		if m.duration == 0 {
			t.Fatal("expected overlapping switch back to 全部 to animate")
		}
		tt.SetSize(1240, 820)
		if m.duration != 0 {
			t.Fatalf("expected window resize to settle filter transition immediately, duration=%v", m.duration)
		}
	})
}

func TestUIViewResourcesFilterCheckboxesAndUndoContinuity(t *testing.T) {
	newState := func(t *testing.T) *State {
		t.Helper()
		s := uiFixture(t, "detail")
		s.ViewResources = true
		s.ReduceEffects = false
		s.EditID = s.Subscriptions[0].ID
		s.OnlyMatches = false
		s.OnlyDownloaded = false
		s.OnlyNew = false
		s.Rule = Rule{}
		s.ResourceList = []Resource{
			{ID: "res-1", Title: "[极长字幕组] 动画名称 - 01 [1080P][简日内嵌][MP4]", Episode: "01", MB: 420},
			{ID: "res-2", Title: "[短] 02 [720P][繁日]", Episode: "02", MB: 280},
			{ID: "res-3", Title: "[极长字幕组] 动画名称 - 03 [1080P][简日内嵌][MKV]", Episode: "03", MB: 510},
		}
		s.Downloads = []Download{
			{ID: "dl-res-3", AnimeID: s.AnimeID, ResourceID: "res-3", Title: s.ResourceList[2].Title, Episode: "03", Progress: 1, Bytes: 510 << 20},
		}
		return s
	}

	t.Run("checkboxes_empty_bridge_undo_retarget_and_pick_noop", func(t *testing.T) {
		s := newState(t)
		tt := newTestUI(t, s.view, 1320, 1060)
		tt.Advance(350 * time.Millisecond)
		tt.Frame()

		m := &s.resourceListMotion
		startThird := m.current.pieces["res-3"].box
		if !browseRectVisible(startThird) || !browseRectVisible(m.current.pieces["res-1"].box) {
			t.Fatalf("expected initial resource rows to be captured: res-1=%+v res-3=%+v", m.current.pieces["res-1"].box, startThird)
		}

		// Checking a resource selection box must not trigger a spurious list reflow.
		if err := tt.Click("选择 res-1"); err != nil {
			t.Fatalf("click 选择 res-1: %v", err)
		}
		if m.duration != 0 {
			t.Fatalf("picking a resource checkbox should not start list filter motion, got duration=%v", m.duration)
		}

		// Toggling 只看已有任务 animates departing rows out and slides res-3 upward continuously.
		if err := tt.Click("只看已有任务"); err != nil {
			t.Fatalf("click 只看已有任务: %v", err)
		}
		if m.duration != gridSearchDuration {
			t.Fatalf("expected pointer checkbox filter duration %v, got %v", gridSearchDuration, m.duration)
		}
		tt.Advance(35 * time.Millisecond)
		tt.Frame()
		if exit := m.shown.pieces["res-1"]; exit.opacity <= 0 || exit.opacity >= 1 {
			t.Fatalf("expected departing resource row to fade out in 0-30%% window, got opacity=%.2f", exit.opacity)
		}
		midThird := m.shown.pieces["res-3"]
		endThird := m.current.pieces["res-3"].box
		if midThird.opacity != 1 || midThird.box.Y >= startThird.Y || midThird.box.Y <= endThird.Y {
			t.Fatalf("expected downloaded resource row to glide from %.1f to %.1f, got %.1f (opacity=%.2f)", startThird.Y, endThird.Y, midThird.box.Y, midThird.opacity)
		}
		if _, hasPickHit := m.from.hits["pick-res-3"]; !hasPickHit {
			t.Fatalf("expected pick-res-3 hit area to be retained during flight; hits=%+v viewport=%+v startThird=%+v", m.from.hits, m.viewport, startThird)
		}

		// Mid-flight rapid untoggle retargets from the last painted frame.
		if err := tt.Click("只看已有任务"); err != nil {
			t.Fatalf("untoggle 只看已有任务: %v", err)
		}
		tt.Frame()
		if from := m.from.pieces["res-3"].box; from.Y != midThird.box.Y {
			t.Fatalf("expected mid-flight reversal to start from painted Y=%.1f, got %.1f", midThird.box.Y, from.Y)
		}
		tt.Advance(260 * time.Millisecond)
		tt.Frame()
		if m.duration != 0 || m.current.pieces["res-3"].box != startThird {
			t.Fatalf("expected settled round-trip to match start=%+v, got=%+v duration=%v", startThird, m.current.pieces["res-3"].box, m.duration)
		}

		// Rule edit + 只看匹配 -> empty bridges smoothly instead of flashing blank, and Ctrl+Z accelerates.
		s.OnlyMatches = true
		tt.Frame()
		tt.Advance(260 * time.Millisecond)
		tt.Frame()
		s.applyRule(Rule{All: []string{"不存在的关键词"}}, "仅看不存在词")
		tt.Frame()
		if m.duration != gridSearchDuration {
			t.Fatalf("expected rule edit filter duration %v, got %v", gridSearchDuration, m.duration)
		}
		// At 90ms (~41% > 30%): bridgeEmpty keeps departing rows partially visible until empty state enters.
		tt.Advance(90 * time.Millisecond)
		tt.Frame()
		if bridged := m.shown.pieces["res-1"]; bridged.opacity <= 0 {
			t.Fatalf("expected bridgeEmpty to keep departing row visible across 30-50%% gap, got opacity=%.2f", bridged.opacity)
		}
		tt.Advance(180 * time.Millisecond)
		tt.Frame()
		uiRequireText(t, tt, "没有符合筛选的资源")

		// 撤销快捷键应按键盘操作的 180 毫秒时长恢复列表。
		tt.Key(s.primaryShortcutMod(), ui.KeyZ)
		if m.duration != gridKeyboardReflowDuration {
			t.Fatalf("撤销筛选的动画时长应为 %v，实际为 %v", gridKeyboardReflowDuration, m.duration)
		}
		tt.Advance(220 * time.Millisecond)
		tt.Frame()
		if m.duration != 0 {
			t.Fatalf("撤销筛选的动画仍未结束，时长为 %v", m.duration)
		}
		uiRequireText(t, tt, "第 1 集", "第 3 集")
	})

	t.Run("keyboard_checkbox_clear_focus_reduced_dark_and_resize", func(t *testing.T) {
		s := newState(t)
		s.Appearance = appearanceDark
		tt := ui.NewTesterWith(s.view, 1200, 820, ui.TesterOptions{Dark: true})
		tt.UseScreenReader()
		tt.Advance(350 * time.Millisecond)
		tt.Frame()

		// Tab to 只看已有任务 and toggle with Space -> 180ms keyboard duration.
		focused := false
		for step := 0; step < 60; step++ {
			tt.Key(0, ui.KeyTab)
			if tt.Focused("只看已有任务") {
				focused = true
				break
			}
		}
		if !focused {
			t.Fatal("could not focus 只看已有任务 via Tab")
		}
		tt.Key(0, ui.KeySpace)
		m := &s.resourceListMotion
		if !s.OnlyDownloaded || m.duration != gridKeyboardReflowDuration {
			t.Fatalf("expected keyboard Space toggle duration %v, got onlyDownloaded=%v duration=%v", gridKeyboardReflowDuration, s.OnlyDownloaded, m.duration)
		}
		tt.Advance(220 * time.Millisecond)
		tt.Frame()

		// Filter to empty, then activate 清除筛选 via keyboard -> focus returns to 只看匹配.
		s.OnlyMatches = true
		s.Rule = Rule{All: []string{"不匹配任何项"}}
		tt.Frame()
		tt.Advance(260 * time.Millisecond)
		tt.Frame()
		clearFocused := false
		for step := 0; step < 60; step++ {
			tt.Key(0, ui.KeyTab)
			if tt.Focused("清除筛选") {
				clearFocused = true
				break
			}
		}
		if !clearFocused {
			t.Fatal("could not focus 清除筛选 via Tab")
		}
		tt.Key(0, ui.KeyEnter)
		if m.duration != gridKeyboardReflowDuration {
			t.Fatalf("expected keyboard 清除筛选 duration %v, got %v", gridKeyboardReflowDuration, m.duration)
		}
		if !tt.Focused("只看匹配") {
			t.Fatal("expected focus to return safely to 只看匹配 after clearing empty filter via keyboard")
		}
		tt.Advance(220 * time.Millisecond)
		tt.Frame()

		// Reduced motion fades in place over 150ms without spatial Y translation.
		tt.SetPreferences(ui.Preferences{ReduceMotion: true})
		if err := tt.Click("只看已有任务"); err != nil {
			t.Fatalf("click 只看已有任务 under reduced motion: %v", err)
		}
		if m.duration != gridReducedDuration {
			t.Fatalf("expected reduced motion resource filter duration %v, got %v", gridReducedDuration, m.duration)
		}
		tt.Advance(50 * time.Millisecond)
		tt.Frame()
		if shown, rest := m.shown.pieces["res-3"].box, m.current.pieces["res-3"].box; shown.Y != rest.Y {
			t.Fatalf("expected no spatial Y translation under reduced motion: shown=%.1f rest=%.1f", shown.Y, rest.Y)
		}
		tt.Advance(140 * time.Millisecond)
		tt.Frame()

		// Window resize mid-flight settles immediately.
		tt.SetPreferences(ui.Preferences{ReduceMotion: false})
		if err := tt.Click("只看已有任务"); err != nil {
			t.Fatalf("untoggle 只看已有任务: %v", err)
		}
		if m.duration == 0 {
			t.Fatal("expected checkbox toggle to animate")
		}
		tt.SetSize(1080, 760)
		if m.duration != 0 {
			t.Fatalf("expected window resize to settle resource filter motion immediately, duration=%v", m.duration)
		}
	})
}

func TestUIEpisodeRemoveDialogHandoffAndCompactMenus(t *testing.T) {
	t.Run("episode_remove_grows_from_menu_item_returns_to_trigger_and_falls_back_on_delete", func(t *testing.T) {
		s := uiFixture(t, "episodes")
		s.ReduceEffects = false
		s.LibraryID = s.Subscriptions[0].ID
		sub := s.Subscriptions[0]
		epID := ""
		for _, d := range s.Downloads {
			if d.AnimeID == sub.AnimeID && d.Progress >= 1 && !d.Failed {
				epID = d.ID
				break
			}
		}
		if epID == "" {
			t.Fatal("fixture has no episode download")
		}
		tt := ui.NewTester(s.view, 1320, 860)
		tt.UseScreenReader()
		tt.Advance(350 * time.Millisecond)

		triggerLabel := "剧集操作 " + epID
		triggerRect := requireLayoutBound(t, tt, triggerLabel, 1320, 860)
		if err := tt.Click(triggerLabel); err != nil {
			t.Fatalf("open episode manage menu: %v", err)
		}
		tt.Advance(320 * time.Millisecond)
		removeItemRect := requireLayoutBound(t, tt, "删除或重新下载", 1320, 860)
		if err := tt.Click("删除或重新下载"); err != nil {
			t.Fatalf("click 删除或重新下载: %v", err)
		}
		if !s.RemovePrompt || s.removeDialogNav.triggerKey != episodeMenuPrefix+epID {
			t.Fatalf("expected remove dialog opened from %q, got open=%v key=%q", episodeMenuPrefix+epID, s.RemovePrompt, s.removeDialogNav.triggerKey)
		}
		if s.removeDialogNav.origin != removeItemRect {
			t.Fatalf("expected remove dialog origin to match clicked menu item %+v, got %+v", removeItemRect, s.removeDialogNav.origin)
		}
		m := &s.removePanelMotion
		if !m.managed || m.duration == 0 {
			t.Fatalf("expected episode remove dialog to use attachedPanelMotion: managed=%v duration=%v", m.managed, m.duration)
		}
		if !tt.Focused("取消") {
			t.Fatal("expected focus to move to safe initial action 取消")
		}
		// Advance mid-flight: dialog grows from menu item without a competing menu closing overlay.
		tt.Advance(60 * time.Millisecond)
		tt.Frame()
		if !browseRectVisible(m.shown.box) || m.shown.box.W <= removeItemRect.W || m.shown.box.W >= s.removeDialogNav.lastPanelRect.W {
			t.Fatalf("expected remove dialog to interpolate between menu item %+v and final panel %+v, got %+v", removeItemRect, s.removeDialogNav.lastPanelRect, m.shown.box)
		}
		tt.Advance(300 * time.Millisecond)

		// Escape dismisses back toward the surviving 管理 trigger and restores focus to it.
		tt.Key(0, ui.KeyEscape)
		if s.RemovePrompt {
			t.Fatal("Escape did not dismiss episode remove dialog")
		}
		if m.returnTo != triggerRect {
			t.Fatalf("expected remove dialog to return to trigger %+v, got %+v", triggerRect, m.returnTo)
		}
		if !tt.Focused(triggerLabel) {
			t.Fatalf("expected Escape to restore focus to %q", triggerLabel)
		}
		tt.Advance(60 * time.Millisecond)
		tt.Frame()
		if m.duration == 0 || m.shown.box.W >= s.removeDialogNav.lastPanelRect.W {
			t.Fatalf("expected dismiss to shrink back toward trigger: duration=%v shown=%+v final=%+v", m.duration, m.shown.box, s.removeDialogNav.lastPanelRect)
		}
		tt.Advance(300 * time.Millisecond)

		// Confirming deletion removes the episode row and restores focus safely to the back button.
		if err := tt.Click(triggerLabel); err != nil {
			t.Fatalf("reopen episode menu: %v", err)
		}
		tt.Advance(320 * time.Millisecond)
		if err := tt.Click("删除或重新下载"); err != nil {
			t.Fatalf("reopen remove dialog: %v", err)
		}
		tt.Advance(320 * time.Millisecond)
		// Simulate the episode disappearing as removal completes.
		var remaining []Download
		for _, d := range s.Downloads {
			if d.ID != epID {
				remaining = append(remaining, d)
			}
		}
		s.Downloads = remaining
		s.RemovePrompt, s.RemoveID = false, ""
		s.closeModalDialog(&s.removeDialogNav)
		tt.Frame()
		if !tt.Focused("返回我的追番") {
			t.Fatal("expected focus to fall back to 返回我的追番 after removing the episode row")
		}
		tt.Advance(300 * time.Millisecond)
	})

	t.Run("tracker_compact_menu_uses_reduced_motion_close_fade_and_resize_exempt", func(t *testing.T) {
		addr := "udp://manual-fade.example:1337/announce"
		s := uiFixture(t, "settings")
		s.Appearance = appearanceDark
		s.ReduceEffects = false
		s.ExtraTrackers = addr
		s.openTrackerManager()
		tt := newTestUIWith(t, s.view, 1280, 820, ui.TesterOptions{Dark: true, Preferences: ui.Preferences{ReduceMotion: true}})

		trigger := "管理 " + addr
		uiScrollTo(t, tt, trigger)
		if err := tt.Click(trigger); err != nil {
			t.Fatalf("open manual tracker menu under reduced motion: %v", err)
		}
		tt.Advance(200 * time.Millisecond)
		menuItem := requireLayoutBound(t, tt, "复制地址", 1280, 820)
		tt.Key(0, ui.KeyEscape)
		if !tt.Focused(trigger) {
			t.Fatalf("Escape did not restore focus to %q immediately", trigger)
		}
		// Under reduced motion, closing must play a 150ms in-place fade-out rather than snapping.
		tt.Advance(50 * time.Millisecond)
		midClose := cloneImage(tt.Image())
		tt.Advance(140 * time.Millisecond)
		settledClose := cloneImage(tt.Image())
		if diffs := countDiffPixels(midClose, settledClose, menuItem, 16); diffs < 20 {
			t.Fatalf("expected manual tracker compact menu to fade out over 150ms under reduced motion, got only %d differing pixels", diffs)
		}

		// Resize while closing settles immediately without stale fade.
		if err := tt.Click(trigger); err != nil {
			t.Fatalf("reopen manual tracker menu: %v", err)
		}
		tt.Advance(200 * time.Millisecond)
		tt.Key(0, ui.KeyEscape)
		tt.SetSize(1160, 780)
		afterResize := cloneImage(tt.Image())
		tt.Advance(180 * time.Millisecond)
		settledResize := cloneImage(tt.Image())
		if diffs := countDiffPixels(afterResize, settledResize, ui.Rect{X: 200, Y: 100, W: 880, H: 600}, 16); diffs != 0 {
			t.Fatalf("expected window resize to settle compact menu close immediately, got %d diff pixels", diffs)
		}
	})
}

func TestUIDownloadHistoryBodyContinuity(t *testing.T) {
	newState := func(t *testing.T) *State {
		t.Helper()
		s := uiFixture(t, "downloads")
		s.ReduceEffects = false
		s.Downloads[2].Stopped = true
		s.Downloads[2].Progress = 1
		s.Downloads[2].Title = "[超长字幕组] 下载记录连续性测试番剧 第 01 集 [1080p][简繁内封]"
		return s
	}

	t.Run("queue_and_history_bodies_fade_and_retarget_in_sync_with_title", func(t *testing.T) {
		s := newState(t)
		tt := newTestUI(t, s.view, 1280, 820)
		tt.Advance(350 * time.Millisecond)
		tt.Frame()

		queueRest := cloneRGBA(tt.Image())
		bodyArea := ui.Rect{X: sidebarWidth, Y: 200, W: 1280 - sidebarWidth, H: 580}

		if err := tt.Click("下载记录 1"); err != nil {
			t.Fatalf("click 下载记录 1: %v", err)
		}
		// Early exit (30ms < 72ms exit window): outgoing queue body is visibly fading out rather than gone on frame 0.
		tt.Advance(30 * time.Millisecond)
		earlyExit := cloneRGBA(tt.Image())
		if diffs := countDiffPixels(queueRest, earlyExit, bodyArea, 12); diffs < 80 {
			t.Fatalf("expected outgoing queue body to fade/drift at 30ms, got only %d diff pixels", diffs)
		}
		// Between 30ms and 80ms the outgoing queue body finishes fading out while history body waits until 108ms (45%).
		tt.Advance(50 * time.Millisecond)
		midGap := cloneRGBA(tt.Image())
		if diffs := countDiffPixels(earlyExit, midGap, bodyArea, 12); diffs < 80 {
			t.Fatalf("expected outgoing queue body to finish fading out between 30ms and 80ms, got only %d diff pixels", diffs)
		}
		// Late enter (160ms = 67%): incoming history body is partially faded in and progresses smoothly to rest.
		tt.Advance(80 * time.Millisecond)
		lateEnter := cloneRGBA(tt.Image())
		tt.Advance(140 * time.Millisecond)
		histRest := cloneRGBA(tt.Image())
		if diffs := countDiffPixels(midGap, lateEnter, bodyArea, 12); diffs < 80 {
			t.Fatalf("expected history body to start revealing after 45%%, got only %d diff pixels", diffs)
		}
		if diffs := countDiffPixels(lateEnter, histRest, bodyArea, 12); diffs < 80 {
			t.Fatalf("expected history body to finish fading into rest between 160ms and 300ms, got only %d diff pixels", diffs)
		}

		// Mid-flight return and rapid re-entry stay responsive and settle cleanly.
		if err := tt.Click("返回当前下载"); err != nil {
			t.Fatalf("click 返回当前下载: %v", err)
		}
		tt.Advance(30 * time.Millisecond)
		returnEarly := cloneRGBA(tt.Image())
		if diffs := countDiffPixels(histRest, returnEarly, bodyArea, 12); diffs < 80 {
			t.Fatalf("expected outgoing history body to fade on return at 30ms, got only %d diff pixels", diffs)
		}
		if err := tt.Click("下载记录 1"); err != nil {
			t.Fatalf("re-enter 下载记录 1 mid-return: %v", err)
		}
		tt.Advance(280 * time.Millisecond)
		if !s.DownloadHistory || s.downloadHistoryNav.title.duration != 0 {
			t.Fatalf("expected interrupted reversal to settle in history: history=%v duration=%v", s.DownloadHistory, s.downloadHistoryNav.title.duration)
		}
		if diffs := countDiffPixels(histRest, tt.Image(), bodyArea, 12); diffs != 0 {
			t.Fatalf("expected settled history body after reversal to match resting layout, got %d diff pixels", diffs)
		}
	})

	t.Run("keyboard_speed_reduced_motion_and_resize_exempt", func(t *testing.T) {
		s := newState(t)
		s.Appearance = appearanceDark
		tt := ui.NewTesterWith(s.view, 1200, 820, ui.TesterOptions{Dark: true})
		tt.Advance(350 * time.Millisecond)
		tt.Frame()

		// Keyboard navigation finishes within 180ms (faster than pointer 240ms).
		s.openDownloadHistory(true, true)
		tt.Frame()
		bodyArea := ui.Rect{X: sidebarWidth, Y: 200, W: 1200 - sidebarWidth, H: 580}
		tt.Advance(130 * time.Millisecond) // 72% of 180ms: history body fading in
		kbMid := cloneRGBA(tt.Image())
		tt.Advance(70 * time.Millisecond) // 200ms > 180ms: settled
		kbSettled := cloneRGBA(tt.Image())
		if diffs := countDiffPixels(kbMid, kbSettled, bodyArea, 12); diffs < 60 {
			t.Fatalf("expected keyboard body transition to progress into rest around 130-180ms, got only %d diff pixels", diffs)
		}
		if s.downloadHistoryNav.title.duration != 0 {
			t.Fatalf("expected keyboard history navigation to settle by 200ms, duration=%v", s.downloadHistoryNav.title.duration)
		}

		// Resize mid-flight settles immediately without stale transition.
		s.closeDownloadHistory(false)
		tt.Advance(260 * time.Millisecond)
		s.openDownloadHistory(false, true)
		tt.Frame()
		tt.Advance(40 * time.Millisecond)
		tt.SetSize(1080, 760)
		afterResize := cloneRGBA(tt.Image())
		tt.Advance(260 * time.Millisecond)
		if diffs := countDiffPixels(afterResize, tt.Image(), ui.Rect{X: sidebarWidth, Y: 200, W: 1080 - sidebarWidth, H: 520}, 12); diffs != 0 {
			t.Fatalf("expected window resize to settle body transition immediately, got %d diff pixels", diffs)
		}

		// Reduced motion skips directional body slide and keeps 150ms in-place fade.
		tt.SetPreferences(ui.Preferences{ReduceMotion: true})
		s.closeDownloadHistory(true)
		tt.Frame()
		if s.downloadHistoryNav.title.duration != 0 {
			t.Fatalf("expected reduced motion to skip spatial title/body flight, duration=%v", s.downloadHistoryNav.title.duration)
		}
		if s.downloadHistoryNav.fadeStarted.IsZero() {
			t.Fatal("expected reduced motion navigation to run 150ms in-place fade")
		}
		tt.Advance(180 * time.Millisecond)
	})
}

func TestUIBrowseDetailToResourcesAndGroupChipVersionHero(t *testing.T) {
	const testCoverName = "browse-resources-hero-test.jpg"
	registerSolidTestCover(t, testCoverName, color.NRGBA{R: 24, G: 220, B: 48, A: 255})

	newFollowedBrowseState := func(t *testing.T) (*State, string, string) {
		t.Helper()
		s := uiFixture(t, "browse")
		s.ReduceEffects = false
		s.Catalog = s.Catalog[:1]
		s.Catalog[0].Cover = testCoverName
		s.Catalog[0].Summary = "用于测试浏览详情到查看资源与字幕组标签的共享封面和标题连续飞行。"
		s.KnownAnime[s.Catalog[0].ID] = s.Catalog[0]
		followedGroupID := s.Subscriptions[0].GroupID
		followedGroupName := s.Subscriptions[0].GroupName
		if followedGroupID == "" {
			followedGroupID = "g-followed"
			s.Subscriptions[0].GroupID = followedGroupID
		}
		if followedGroupName == "" {
			followedGroupName = "已追字幕组"
			s.Subscriptions[0].GroupName = followedGroupName
		}
		otherGroupName := "候选字幕组"
		s.cacheDetail(s.Catalog[0].ID, "", source.Detail{
			Anime: source.Anime{ID: s.Catalog[0].ID, Title: s.Catalog[0].Title, Cover: testCoverName, Summary: s.Catalog[0].Summary},
			Groups: []source.Group{
				{ID: followedGroupID, Name: followedGroupName, Count: 1, Preview: []source.Resource{{ID: "r-f1", Title: "[" + followedGroupName + "] 番剧 - 01 [1080p].mkv"}}},
				{ID: "g-other", Name: otherGroupName, Count: 1, Preview: []source.Resource{{ID: "r-o1", Title: "[" + otherGroupName + "] 番剧 - 01 [1080p].mkv"}}},
			},
		})
		return s, followedGroupName, otherGroupName
	}

	t.Run("view_resources_and_group_chips_use_version_hero_with_midflight_and_scrolled_return", func(t *testing.T) {
		s, followedGroup, otherGroup := newFollowedBrowseState(t)
		tt := newTestUI(t, s.view, 1320, 900)
		tt.Advance(350 * time.Millisecond)

		uiClick(t, tt, "查看 "+s.Catalog[0].Title)
		tt.Advance(350 * time.Millisecond)

		flightBand := ui.Rect{X: 520, Y: 100, W: 400, H: 180}
		if before := countSolidGreenPixels(tt.Image(), flightBand); before != 0 {
			t.Fatalf("expected clean corridor before flight, got %d pixels", before)
		}

		// 1. Clicking 查看资源 on followed anime runs versionHeroMotion into ViewResources.
		if err := tt.Click("查看资源"); err != nil {
			t.Fatalf("click 查看资源: %v", err)
		}
		if s.Page != "detail" || !s.ViewResources {
			t.Fatalf("expected ViewResources detail page, got page=%q viewResources=%v", s.Page, s.ViewResources)
		}
		if s.versionHero.flight == nil || s.versionHero.page != "resources" {
			t.Fatalf("expected versionHeroMotion flight into resources, got page=%q flight=%v", s.versionHero.page, s.versionHero.flight != nil)
		}
		tt.Advance(70 * time.Millisecond)
		if mid := countSolidGreenPixels(tt.Image(), flightBand); mid < 500 {
			t.Fatalf("expected cover artwork to fly across corridor into ViewResources, got only %d pixels", mid)
		}
		// Mid-flight return reverses from the painted mid-corridor cover (strictly between 56 and 72 wide).
		if err := tt.Click("返回番剧详情"); err != nil {
			t.Fatalf("mid-flight return to browse detail: %v", err)
		}
		if s.versionHero.flight == nil || s.versionHero.page != "browse" {
			t.Fatalf("expected reverse versionHeroMotion flight to browse, got page=%q flight=%v", s.versionHero.page, s.versionHero.flight != nil)
		}
		if cf := s.versionHero.coverFrom.box; cf.X <= 520 || cf.X >= 920 || cf.W <= 56 || cf.W >= 72 {
			t.Fatalf("expected mid-flight return to launch from corridor cover, got %+v", cf)
		}
		tt.Advance(340 * time.Millisecond)
		if !tt.Focused("查看资源") {
			t.Fatal("expected returning from ViewResources to restore focus to 查看资源")
		}

		// 2. Clicking a followed subtitle group chip uses versionHeroMotion and returns from scrolled topbar title.
		if err := tt.Click("选择字幕组 " + followedGroup); err != nil {
			t.Fatalf("click followed group chip: %v", err)
		}
		if s.versionHero.flight == nil || s.versionHero.page != "resources" {
			t.Fatalf("expected followed group chip to launch versionHeroMotion into resources, got page=%q flight=%v", s.versionHero.page, s.versionHero.flight != nil)
		}
		tt.Advance(340 * time.Millisecond)
		// Populate enough resources to scroll the title into the topbar.
		var rows []Resource
		for i := 1; i <= 16; i++ {
			rows = append(rows, Resource{ID: fmt.Sprintf("scroll-res-%d", i), Title: fmt.Sprintf("[%s] 番剧 - %02d [1080p]", followedGroup, i), Episode: fmt.Sprintf("%02d", i), MB: 400})
		}
		s.ResourceList = rows
		tt.Frame()
		s.ResourceScroll.Y = 260
		tt.Frame()
		topbarTitle := s.resourceTitle.shown.title
		if !browseRectVisible(topbarTitle) {
			t.Fatal("expected scrolled resources title to collapse into topbar before return")
		}
		s.leaveDetail(true) // keyboard return -> 200ms
		tt.Frame()
		if s.versionHero.flight == nil || s.versionHero.flight.duration != libraryKeyboardMotion.Spring.Duration {
			t.Fatalf("expected keyboard return flight duration %v, got flight=%+v", libraryKeyboardMotion.Spring.Duration, s.versionHero.flight)
		}
		if s.versionHero.flight.from.title != topbarTitle {
			t.Fatalf("expected scrolled return to launch title from visible topbar %+v, got %+v", topbarTitle, s.versionHero.flight.from.title)
		}
		tt.Advance(260 * time.Millisecond)
		if !tt.Focused("选择字幕组 " + followedGroup) {
			t.Fatalf("expected return from group chip to restore focus to %q", "选择字幕组 "+followedGroup)
		}

		// 3. Clicking an unfollowed subtitle group chip uses versionHeroMotion into focused version setup.
		if err := tt.Click("选择字幕组 " + otherGroup); err != nil {
			t.Fatalf("click unfollowed group chip: %v", err)
		}
		if s.versionHero.flight == nil || s.versionHero.page != "detail" {
			t.Fatalf("expected unfollowed group chip to launch versionHeroMotion into detail, got page=%q flight=%v", s.versionHero.page, s.versionHero.flight != nil)
		}
		tt.Advance(70 * time.Millisecond)
		if mid := countSolidGreenPixels(tt.Image(), flightBand); mid < 500 {
			t.Fatalf("expected cover artwork to fly across corridor from unfollowed group chip, got %d pixels", mid)
		}
		tt.Advance(300 * time.Millisecond)
	})

	t.Run("reduced_motion_dark_and_resize_exempt", func(t *testing.T) {
		s, _, _ := newFollowedBrowseState(t)
		s.Appearance = appearanceDark
		tt := ui.NewTesterWith(s.view, 1280, 820, ui.TesterOptions{Dark: true})
		tt.Advance(350 * time.Millisecond)

		uiClick(t, tt, "查看 "+s.Catalog[0].Title)
		tt.Advance(350 * time.Millisecond)

		// Resize mid-flight settles immediately.
		if err := tt.Click("查看资源"); err != nil {
			t.Fatalf("click 查看资源: %v", err)
		}
		if s.versionHero.flight == nil {
			t.Fatal("expected flight before resize")
		}
		tt.SetSize(1120, 760)
		if s.versionHero.flight != nil {
			t.Fatal("expected window resize to settle versionHeroMotion flight immediately")
		}

		// Reduced motion disables spatial flight and keeps 150ms page fade.
		tt.SetPreferences(ui.Preferences{ReduceMotion: true})
		s.leaveDetail(true)
		tt.Frame()
		if s.versionHero.flight != nil {
			t.Fatal("expected reduced motion to skip spatial versionHeroMotion flight")
		}
	})
}

func TestUILibraryWatchedAndCheckErrorContinuity(t *testing.T) {
	newLibraryState := func(t *testing.T) (*State, string) {
		t.Helper()
		s := uiFixture(t, "episodes")
		s.ReduceEffects = false
		s.LibraryID = s.Subscriptions[0].ID
		sub := s.Subscriptions[0]
		s.Downloads = []Download{
			{ID: "ep-1", AnimeID: sub.AnimeID, Title: "[测试字幕组] 剧集一 [1080p]", Episode: "01", Progress: 1, Bytes: 400 << 20, WatchPosSec: 420, WatchDurSec: 1440},
			{ID: "ep-2", AnimeID: sub.AnimeID, Title: "[测试字幕组] 剧集二 [1080p]", Episode: "02", Progress: 1, Bytes: 420 << 20},
		}
		return s, sub.ID
	}

	t.Run("mark_all_watched_collapses_cta_shifts_episodes_and_restores_keyboard_focus", func(t *testing.T) {
		s, _ := newLibraryState(t)
		tt := ui.NewTester(s.view, 1280, 860)
		tt.UseScreenReader()
		tt.Advance(350 * time.Millisecond)

		ctaBtnRect := requireLayoutBound(t, tt, "继续观看 第 1 集 · 7:00", 1280, 860)
		ep1Before := requireLayoutBound(t, tt, "播放 ep-1", 1280, 860)

		for step := 0; step < 40 && !tt.Focused("更多操作"); step++ {
			tt.Key(0, ui.KeyTab)
		}
		tt.Key(0, ui.KeyEnter)
		tt.Advance(300 * time.Millisecond)
		for step := 0; step < 8 && !menuItemFocused(tt, watchText.markAllWatched); step++ {
			tt.Key(0, ui.KeyDown)
		}
		if !menuItemFocused(tt, watchText.markAllWatched) {
			t.Fatal("could not focus 全部标为已看 in the library menu")
		}
		tt.Key(0, ui.KeyEnter)
		if !tt.Focused("撤销") && !tt.Focused("更多操作") {
			t.Fatal("expected keyboard 全部标为已看 to hand focus to a surviving control")
		}

		// Mid-collapse (55ms): CTA and shifting episode list are still visibly transitioning to settled layout.
		tt.Advance(55 * time.Millisecond)
		midCollapse := cloneRGBA(tt.Image())
		tt.Advance(280 * time.Millisecond)
		settledCollapse := cloneRGBA(tt.Image())
		ep1After := requireLayoutBound(t, tt, "播放 ep-1", 1280, 860)
		if ep1After.Y >= ep1Before.Y {
			t.Fatalf("expected episode list to shift up after CTA collapses: before=%.1f after=%.1f", ep1Before.Y, ep1After.Y)
		}
		transitionBand := ui.Rect{X: sidebarWidth, Y: ctaBtnRect.Y - 8, W: 1280 - sidebarWidth, H: ep1Before.Y + ep1Before.H - ctaBtnRect.Y + 24}
		if diffs := countDiffPixels(midCollapse, settledCollapse, transitionBand, 14); diffs < 120 {
			t.Fatalf("expected smooth hero CTA collapse and episode list shift between 55ms and settled, got only %d diff pixels", diffs)
		}
		uiRequireText(t, tt, watchText.caughtUp)

		// Marking an episode unwatched smoothly expands CTA and glides episode list back down.
		s.Downloads[0].Watched = false
		s.Downloads[0].WatchPosSec = 420
		tt.Frame()
		tt.Advance(55 * time.Millisecond)
		midExpand := cloneRGBA(tt.Image())
		tt.Advance(300 * time.Millisecond)
		settledExpand := cloneRGBA(tt.Image())
		if diffs := countDiffPixels(midExpand, settledExpand, transitionBand, 14); diffs < 120 {
			t.Fatalf("expected smooth hero CTA expand and episode list shift down, got only %d diff pixels", diffs)
		}
	})

	t.Run("check_failed_banner_and_reduced_motion_dark_text200_resize", func(t *testing.T) {
		s, subID := newLibraryState(t)
		s.Appearance = appearanceDark
		tt := ui.NewTesterWith(s.view, 1280, 860, ui.TesterOptions{Dark: true})
		tt.Advance(350 * time.Millisecond)

		// Trigger check-failed banner -> smooth collapse-in expand.
		s.Subscriptions[0].CheckFailed = true
		s.Subscriptions[0].LastError = "connection timed out"
		tt.Frame()
		tt.Advance(50 * time.Millisecond)
		midErrIn := cloneRGBA(tt.Image())
		tt.Advance(300 * time.Millisecond)
		settledErrIn := cloneRGBA(tt.Image())
		errBanner := requireLayoutBound(t, tt, "重试检查 "+s.Subscriptions[0].GroupName, 1280, 860)
		band := ui.Rect{X: sidebarWidth, Y: errBanner.Y - 12, W: 1280 - sidebarWidth, H: 180}
		if diffs := countDiffPixels(midErrIn, settledErrIn, band, 14); diffs < 80 {
			t.Fatalf("expected check-failed banner to expand smoothly, got only %d diff pixels", diffs)
		}

		// Clear check-failed banner -> smooth collapse-out.
		s.Subscriptions[0].CheckFailed = false
		s.Subscriptions[0].LastError = ""
		tt.Frame()
		tt.Advance(45 * time.Millisecond)
		midErrOut := cloneRGBA(tt.Image())
		tt.Advance(240 * time.Millisecond)
		settledErrOut := cloneRGBA(tt.Image())
		if diffs := countDiffPixels(midErrOut, settledErrOut, band, 14); diffs < 80 {
			t.Fatalf("expected check-failed banner to collapse smoothly, got only %d diff pixels", diffs)
		}

		// Reduced motion + 200% text scale: reveal uses 150ms in-place fade and clears cleanly.
		tt.SetPreferences(ui.Preferences{ReduceMotion: true, TextScale: 2})
		s.Subscriptions[0].CheckFailed = true
		s.Subscriptions[0].LastError = "EOF"
		tt.Frame()
		if st := s.revealFades["library-check-error-"+subID]; st.started.IsZero() {
			t.Fatal("expected reduced motion check-failed banner reveal to start 150ms fade")
		}
		tt.Advance(180 * time.Millisecond)

		// Window resize settles state changes immediately without starting collapse/shift motion.
		tt.SetPreferences(ui.Preferences{ReduceMotion: false, TextScale: 1})
		tt.Advance(350 * time.Millisecond)
		s.Subscriptions[0].CheckFailed = false
		tt.SetSize(1120, 760)
		afterResize := cloneRGBA(tt.Image())
		tt.Advance(280 * time.Millisecond)
		if diffs := countDiffPixels(afterResize, tt.Image(), ui.Rect{X: sidebarWidth, Y: 120, W: 1120 - sidebarWidth, H: 500}, 14); diffs != 0 {
			t.Fatalf("expected window resize to settle library hero/list transitions immediately, got %d diff pixels", diffs)
		}
	})
}

func TestUIClassicDetailScrollTitleContinuousTopbarHandoff(t *testing.T) {
	newEditDetailState := func(t *testing.T, title string) *State {
		t.Helper()
		s := uiFixture(t, "detail")
		s.ReduceEffects = false
		s.Editing = true
		s.VersionSetup = false
		s.ViewResources = false
		s.Backfill = false
		a := s.anime(s.AnimeID)
		a.Title = title
		s.KnownAnime[a.ID] = a
		for i := range s.Catalog {
			if s.Catalog[i].ID == a.ID {
				s.Catalog[i].Title = title
			}
		}
		var rows []Resource
		for i := 1; i <= 14; i++ {
			rows = append(rows, Resource{ID: fmt.Sprintf("edit-res-%d", i), Title: fmt.Sprintf("[测试组] %s - %02d [1080p]", title, i), Episode: fmt.Sprintf("%02d", i), MB: 400})
		}
		s.ResourceList = rows
		return s
	}

	t.Run("long_wrapped_title_flies_between_page_heading_and_topbar_both_directions", func(t *testing.T) {
		longTitle := "经典编辑订阅详情页超长折行番剧标题测试用于验证单一标题连续吸顶与回滚"
		s := newEditDetailState(t, longTitle)
		tt := newTestUI(t, s.view, 1280, 820)
		tt.Advance(350 * time.Millisecond)
		tt.Frame()

		m := &s.resourceTitle
		if !m.active || m.page != "detail-edit" {
			t.Fatalf("expected resourceTitleMotion active for classic detail-edit, got active=%v page=%q", m.active, m.page)
		}
		if m.progress != 0 || m.pageOpacity != 1 || m.barOpacity != 0 {
			t.Fatalf("expected resting scroll state progress=0 pageOpacity=1 barOpacity=0, got progress=%.2f page=%.2f bar=%.2f", m.progress, m.pageOpacity, m.barOpacity)
		}
		restTitleRect := requireLayoutBound(t, tt, longTitle, 1280, 820)

		// Mid-scroll (78 DIP is midpoint of 48..108): single moving title sits between page heading and topbar.
		s.ResourceScroll.Y = 78
		tt.Frame()
		if m.progress <= 0 || m.progress >= 1 || m.pageOpacity != 0 || m.barOpacity != 0 {
			t.Fatalf("expected mid-scroll single-element flight, got progress=%.2f page=%.2f bar=%.2f", m.progress, m.pageOpacity, m.barOpacity)
		}
		midY := m.shown.title.Y
		if !browseRectVisible(m.shown.title) || midY >= restTitleRect.Y || midY <= 0 {
			t.Fatalf("expected moving title Y between topbar and rest %.1f, got %+v", restTitleRect.Y, m.shown.title)
		}

		// Fully scrolled into topbar: hands off cleanly to static topbar title.
		s.ResourceScroll.Y = 160
		tt.Frame()
		if m.progress != 1 || m.barOpacity != 1 || m.pageOpacity != 0 {
			t.Fatalf("expected settled topbar handoff, got progress=%.2f page=%.2f bar=%.2f", m.progress, m.pageOpacity, m.barOpacity)
		}

		// Scrolling back to top returns along the same path to rest.
		s.ResourceScroll.Y = 78
		tt.Frame()
		if !browseRectVisible(m.shown.title) || m.shown.title.Y <= 0 || m.shown.title.Y >= restTitleRect.Y {
			t.Fatalf("expected return scroll title between topbar and rest %.1f, got %+v", restTitleRect.Y, m.shown.title)
		}
		s.ResourceScroll.Y = 0
		tt.Frame()
		if m.progress != 0 || m.pageOpacity != 1 || m.barOpacity != 0 {
			t.Fatalf("expected return to top to restore page heading, got progress=%.2f page=%.2f bar=%.2f", m.progress, m.pageOpacity, m.barOpacity)
		}
	})

	t.Run("backfill_dark_text200_reduced_motion_and_resize_exempt", func(t *testing.T) {
		s := newEditDetailState(t, "短标题补下测试")
		s.Editing = false
		s.Backfill = true
		s.Appearance = appearanceDark
		tt := ui.NewTesterWith(s.view, 1180, 780, ui.TesterOptions{Dark: true, Preferences: ui.Preferences{ReduceMotion: true, TextScale: 2}})

		m := &s.resourceTitle
		if !m.active || m.page != "detail-edit" {
			t.Fatalf("expected active detail-edit title motion at 200%% text scale, got active=%v page=%q", m.active, m.page)
		}
		s.ResourceScroll.Y = 140
		tt.Frame()
		tt.Advance(50 * time.Millisecond)
		tt.Frame()
		if !m.fade.reduced || m.barOpacity >= 1 {
			t.Fatalf("expected reduced motion 150ms fade in progress at 50ms, got reduced=%v barOpacity=%.2f", m.fade.reduced, m.barOpacity)
		}
		tt.Advance(140 * time.Millisecond)
		tt.Frame()
		if m.barOpacity != 1 || m.pageOpacity != 0 {
			t.Fatalf("expected reduced motion topbar fade to settle, got page=%.2f bar=%.2f", m.pageOpacity, m.barOpacity)
		}

		// Resize mid-scroll settles directly without stale flight.
		tt.SetPreferences(ui.Preferences{ReduceMotion: false, TextScale: 2})
		s.ResourceScroll.Y = 78
		tt.Frame()
		tt.SetSize(1080, 740)
		if m.progress != 0 && m.progress != 1 {
			t.Fatalf("expected resize mid-scroll to settle title directly, got progress=%.2f", m.progress)
		}
	})
}

func TestUIVersionAndTitleSetupInlineDisclosuresAndChipFlight(t *testing.T) {
	newSetupState := func(t *testing.T) *State {
		t.Helper()
		s := uiFixture(t, "detail")
		s.ReduceEffects = false
		s.VersionSetup = true
		s.Editing = false
		s.Backfill = false
		s.ViewResources = false
		s.ChoosingGroup = false
		s.TitleSetup = false
		s.TitleManualInput = false
		s.TitleTemplateID = ""
		s.versionOptionsOpen = true
		s.ShowAllVersions = false
		s.ShowEpisodeDetails = false
		s.ShowOriginalTitles = false
		s.OnlyMatches = true
		s.OnlyDownloaded = false
		s.Groups = []string{"北宇治字幕组", "喵萌奶茶屋"}
		s.GroupIDs = []string{"g-kitauji", "g-nekomoe"}
		s.GroupCounts = []int{6, 6}
		s.Group = 0
		s.VersionLanguage = core.SubtitleUnknown
		s.VersionPriority = preferQuality
		s.ResourceList = []Resource{
			{
				ID:        "res-2160-01",
				Title:     "[北宇治字幕组] 星海旅记 - 01 [2160p][HEVC][MKV][简日内嵌]",
				Episode:   "01",
				Published: "2026-04-08 22:00",
				Bytes:     950 * 1000 * 1000,
			},
			{
				ID:        "res-2160-02",
				Title:     "[北宇治字幕组] 星海旅记 - 02 [2160p][HEVC][MKV][简日内嵌]",
				Episode:   "02",
				Published: "2026-04-15 22:00",
				Bytes:     960 * 1000 * 1000,
			},
			{
				ID:        "res-1080-01",
				Title:     "[北宇治字幕组] 星海旅记 - 01 [1080p][AVC][MP4][简日内嵌]",
				Episode:   "01",
				Published: "2026-04-08 22:05",
				Bytes:     450 * 1000 * 1000,
			},
			{
				ID:        "res-1080-02",
				Title:     "[北宇治字幕组] 星海旅记 - 02 [1080p][AVC][MP4][简日内嵌]",
				Episode:   "02",
				Published: "2026-04-15 22:05",
				Bytes:     440 * 1000 * 1000,
			},
			{
				ID:        "res-720-01",
				Title:     "[北宇治字幕组] 星海旅记 - 01 [720p][HEVC][MKV][简日内嵌]",
				Episode:   "01",
				Published: "2026-04-08 22:10",
				Bytes:     180 * 1000 * 1000,
			},
			{
				ID:        "res-720-03",
				Title:     "[北宇治字幕组] 星海旅记 - 03 [720p][HEVC][MKV][简日内嵌]",
				Episode:   "03",
				Published: "2026-04-22 22:10",
				Bytes:     185 * 1000 * 1000,
			},
			{
				ID:        "res-540-01",
				Title:     "[北宇治字幕组] 星海旅记 - 01 [540p][AVC][MP4][简日内嵌]",
				Episode:   "01",
				Published: "2026-04-08 22:15",
				Bytes:     120 * 1000 * 1000,
			},
			{
				ID:        "res-480-01",
				Title:     "[北宇治字幕组] 星海旅记 - 01 [480p][AVC][MP4][简日内嵌]",
				Episode:   "01",
				Published: "2026-04-08 22:20",
				Bytes:     90 * 1000 * 1000,
			},
		}
		s.setupVersions()
		return s
	}

	clickNow := func(t *testing.T, tt *ui.Tester, label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatalf("click %q: %v; texts=%q", label, err, tt.Texts())
		}
	}

	t.Run("toggle_more_versions_original_titles_and_keyboard_filter_timing", func(t *testing.T) {
		s := newSetupState(t)
		tt := newTestUI(t, s.view, 1280, 1560)
		tt.Advance(320 * time.Millisecond)

		toggleBefore := requireLayoutBound(t, tt, "展开更多版本（另有 1 个）", 1280, 1560)
		// At 30ms mid-flight, the toggle button is still well above toggleAfter; its text has not
		// arrived in the bottom strip of toggleAfter yet (unlike snapping directly to toggleAfter).
		clickNow(t, tt, "展开更多版本（另有 1 个）")
		tt.Advance(30 * time.Millisecond)
		midToggle := cloneImage(tt.Image())
		tt.Advance(320 * time.Millisecond)
		settledToggle := cloneImage(tt.Image())
		toggleAfter := requireLayoutBound(t, tt, "收起更多版本", 1280, 1560)
		if toggleAfter.Y <= toggleBefore.Y+20 {
			t.Fatalf("expected toggle-all-versions to move down after expanding: before=%+v after=%+v", toggleBefore, toggleAfter)
		}
		// Inspect the text band of toggleAfter (excluding the rotating chevron at the right edge).
		toggleTextBand := ui.Rect{
			X: toggleAfter.X + 4,
			Y: toggleAfter.Y + 4,
			W: max(float32(40), toggleAfter.W-28),
			H: max(float32(12), toggleAfter.H-8),
		}
		if diffs := countDiffPixels(midToggle, settledToggle, toggleTextBand, 14); diffs < 80 {
			t.Fatalf("expected toggle-all-versions text to still be gliding toward %+v at 30ms, got only %d diff pixels", toggleTextBand, diffs)
		}

		// Collapse extra versions, then open episode details and verify 显示原标题 unfolds row titles smoothly.
		clickNow(t, tt, "收起更多版本")
		tt.Advance(320 * time.Millisecond)
		s.ShowEpisodeDetails = true
		tt.Frame()
		tt.Advance(350 * time.Millisecond)

		row1Before := requireLayoutBound(t, tt, "选择 res-2160-02", 1280, 1560)
		clickNow(t, tt, "显示原标题")
		tt.Advance(55 * time.Millisecond)
		midTitles := cloneImage(tt.Image())
		tt.Advance(350 * time.Millisecond)
		settledTitles := cloneImage(tt.Image())
		row1After := requireLayoutBound(t, tt, "选择 res-2160-02", 1280, 1560)
		if row1After.Y <= row1Before.Y+10 {
			t.Fatalf("expected second episode row to move down when original titles expand: before=%+v after=%+v", row1Before, row1After)
		}
		origArea := ui.Rect{
			X: row1Before.X,
			Y: row1Before.Y - 4,
			W: 720,
			H: (row1After.Y + row1After.H + 24) - (row1Before.Y - 4),
		}
		if diffs := countDiffPixels(midTitles, settledTitles, origArea, 14); diffs < 80 {
			t.Fatalf("expected inline original title rows to unfold smoothly, got only %d diff pixels in %+v", diffs, origArea)
		}

		// Pointer click on 只看匹配 uses gridSearchDuration (220ms).
		clickNow(t, tt, "只看匹配")
		if s.setupEpisodeMotion.duration != gridSearchDuration {
			t.Fatalf("pointer 只看匹配 duration = %v, want %v", s.setupEpisodeMotion.duration, gridSearchDuration)
		}
		tt.Advance(320 * time.Millisecond)

		// Keyboard toggle on 只看匹配 uses faster gridKeyboardReflowDuration (180ms).
		for steps := 0; steps < 35 && !tt.Focused("只看匹配"); steps++ {
			tt.Key(0, ui.KeyTab)
		}
		if !tt.Focused("只看匹配") {
			t.Fatalf("could not Tab to 只看匹配 checkbox")
		}
		tt.Key(0, ui.KeySpace)
		if s.setupEpisodeMotion.duration != gridKeyboardReflowDuration {
			t.Fatalf("keyboard 只看匹配 duration = %v, want %v", s.setupEpisodeMotion.duration, gridKeyboardReflowDuration)
		}
	})

	t.Run("same_row_word_switch_clear_reveal_and_want_to_avoid_chip_flight", func(t *testing.T) {
		s := newSetupState(t)
		s.switchVersionMode(true)
		s.pickTitleSample(s.ResourceList[2]) // 1080p AVC MP4
		s.Rule = Rule{All: []string{"1080p", "简日内嵌", "MP4"}}
		s.TitleManualInput = false
		tt := newTestUI(t, s.view, 1280, 1080)
		tt.Advance(350 * time.Millisecond)

		// Expand fine-tuning: keyword tune panel reveals smoothly.
		clickNow(t, tt, "▸ 微调条件 / 排除词 / 手动输入")
		tt.Advance(55 * time.Millisecond)
		midGuide := cloneImage(tt.Image())
		tt.Advance(350 * time.Millisecond)
		settledGuide := cloneImage(tt.Image())
		tuneBtn := requireLayoutBound(t, tt, "只要这个词", 1280, 1080)
		tuneRect := ui.Rect{X: tuneBtn.X - 220, Y: tuneBtn.Y - 12, W: 560, H: 60}
		if diffs := countDiffPixels(midGuide, settledGuide, tuneRect, 14); diffs < 40 {
			t.Fatalf("expected tune panel to unfold smoothly, got only %d diff pixels in %+v", diffs, tuneRect)
		}

		// Open word panel for 1080p, then switch to AVC on the same row: caption & radio text crossfade smoothly.
		clickNow(t, tt, "查看标题词「1080p」")
		tt.Advance(350 * time.Millisecond)
		wantBtn := requireLayoutBound(t, tt, "包含「1080p」 · 剩 2 条", 1280, 1080)
		beforeSwitch := cloneImage(tt.Image())

		clickNow(t, tt, "查看标题词「AVC」")
		tt.Advance(55 * time.Millisecond)
		midWordSwitch := cloneImage(tt.Image())
		tt.Advance(260 * time.Millisecond)
		settledWordSwitch := cloneImage(tt.Image())
		switchRect := ui.Rect{X: wantBtn.X - 24, Y: wantBtn.Y - 40, W: 440, H: wantBtn.H + 56}
		if dMid := countDiffPixels(midWordSwitch, settledWordSwitch, switchRect, 12); dMid < 30 {
			t.Fatalf("expected same-row word switch to crossfade caption and radios, got only %d diff pixels between mid and settled", dMid)
		}
		if dPrev := countDiffPixels(beforeSwitch, midWordSwitch, switchRect, 12); dPrev < 30 {
			t.Fatalf("expected same-row word switch mid frame to diverge from previous word, got only %d diff pixels", dPrev)
		}

		// Setting AVC to 包含 reveals 不再限制 smoothly.
		clickNow(t, tt, "包含「AVC」 · 剩 2 条")
		tt.Advance(55 * time.Millisecond)
		midClear := cloneImage(tt.Image())
		tt.Advance(350 * time.Millisecond)
		settledClear := cloneImage(tt.Image())
		clearRect := requireLayoutBound(t, tt, "不再限制", 1280, 1080)
		if diffs := countDiffPixels(midClear, settledClear, clearRect, 12); diffs < 25 {
			t.Fatalf("expected 不再限制 button to unfold smoothly, got only %d diff pixels in %+v", diffs, clearRect)
		}

		// Moving 1080p from 只要 to 不要 reuses the same word-chip element so it glides
		// purely horizontally across the chip strip instead of unmounting and fading in from Y+4 below.
		wantChipBefore := requireLayoutBound(t, tt, "只要 1080p ×", 1280, 1080)
		s.setWord("1080p", wordAvoid)
		tt.Frame()
		tt.Advance(25 * time.Millisecond)
		earlyFlight := cloneImage(tt.Image())
		tt.Advance(320 * time.Millisecond)
		settledFlight := cloneImage(tt.Image())
		avoidChipAfter := requireLayoutBound(t, tt, "不要 1080p ×", 1280, 1080)
		if avoidChipAfter.X <= wantChipBefore.X+120 {
			t.Fatalf("expected 不要 1080p × to move well right of old 只要 1080p ×: before=%+v after=%+v", wantChipBefore, avoidChipAfter)
		}
		// Pure horizontal glide of the reused chip leaves the strip directly below avoidChipAfter
		// untouched (no Y+4 remount slide-in), while the destination rect still differs mid-flight.
		belowDest := ui.Rect{
			X: avoidChipAfter.X + 4,
			Y: avoidChipAfter.Y + avoidChipAfter.H + 1,
			W: avoidChipAfter.W - 8,
			H: 4,
		}
		if belowDiffs := countDiffPixels(earlyFlight, settledFlight, belowDest, 6); belowDiffs > 0 {
			t.Fatalf("expected 只要->不要 to glide the reused chip horizontally without Y+4 remount below %+v (got %d diff pixels)", belowDest, belowDiffs)
		}
		if midDiffs := countDiffPixels(earlyFlight, settledFlight, avoidChipAfter, 14); midDiffs < 80 {
			t.Fatalf("expected reused chip to still be gliding into %+v at 25ms, got only %d diff pixels", avoidChipAfter, midDiffs)
		}
	})

	t.Run("reduced_motion_dark_text200_and_resize_exempt", func(t *testing.T) {
		s := newSetupState(t)
		s.Appearance = appearanceDark
		s.ResourceList = s.ResourceList[:2]
		s.setupVersions()
		s.switchVersionMode(true)
		s.TitleManualInput = true
		s.Rule = Rule{}
		tt := ui.NewTesterWith(s.view, 1180, 1400, ui.TesterOptions{Dark: true, Preferences: ui.Preferences{ReduceMotion: true, TextScale: 2}})
		tt.Advance(200 * time.Millisecond)

		// Adding the first title rule under reduced motion reveals focused-title-episodes-section via 150ms pure opacity fade without spatial shift.
		s.setWord("2160p", wordWant)
		tt.Frame()
		tt.Advance(45 * time.Millisecond)
		epMidRect := requireLayoutBound(t, tt, "已播出的 2 集", 1180, 1400)
		epMid := cloneImage(tt.Image())
		tt.Advance(160 * time.Millisecond)
		epSettledRect := requireLayoutBound(t, tt, "已播出的 2 集", 1180, 1400)
		epSettled := cloneImage(tt.Image())
		if epMidRect != epSettledRect {
			t.Fatalf("reduced-motion episodes section shifted bounds: mid=%+v settled=%+v", epMidRect, epSettledRect)
		}
		if diffs := countDiffPixels(epMid, epSettled, epSettledRect, 10); diffs < 25 {
			t.Fatalf("expected 150ms reduced-motion opacity fade on focused-title-episodes-section, got only %d diff pixels", diffs)
		}

		// Moving a word between 只要 and 不要 under reduced motion fades in place without flight.
		s.setWord("2160p", wordAvoid)
		tt.Frame()
		tt.Advance(45 * time.Millisecond)
		avoidMidRect := requireLayoutBound(t, tt, "不要 2160p ×", 1180, 1400)
		avoidMid := cloneImage(tt.Image())
		tt.Advance(160 * time.Millisecond)
		avoidSettledRect := requireLayoutBound(t, tt, "不要 2160p ×", 1180, 1400)
		avoidSettled := cloneImage(tt.Image())
		if avoidMidRect != avoidSettledRect {
			t.Fatalf("reduced-motion chip switch shifted bounds: mid=%+v settled=%+v", avoidMidRect, avoidSettledRect)
		}
		if diffs := countDiffPixels(avoidMid, avoidSettled, avoidSettledRect, 10); diffs < 25 {
			t.Fatalf("expected 150ms reduced-motion fade on chip switch, got only %d diff pixels", diffs)
		}

		// Window resize settles immediately without extra motion.
		tt.SetPreferences(ui.Preferences{ReduceMotion: false, TextScale: 1})
		s.setWord("2160p", wordWant)
		tt.SetSize(1280, 900)
		afterResize := cloneImage(tt.Image())
		tt.Advance(300 * time.Millisecond)
		settledResize := cloneImage(tt.Image())
		chipRect := requireLayoutBound(t, tt, "只要 2160p ×", 1280, 900)
		if diffs := countDiffPixels(afterResize, settledResize, chipRect, 16); diffs > 5 {
			t.Fatalf("expected window resize to settle chip immediately, got %d diff pixels", diffs)
		}
	})
}

func TestUIClassicSplitDetailPaneAndResourceFilterContinuity(t *testing.T) {
	newClassicDetailState := func(t *testing.T) *State {
		t.Helper()
		s := uiFixture(t, "detail")
		s.ReduceEffects = false
		s.VersionSetup = false
		s.ViewResources = false
		s.Editing = true
		s.Backfill = false
		s.ChoosingGroup = false
		s.Suggestions = false
		s.OnlyMatches = true
		s.OnlyDownloaded = false
		s.EpisodeFilter = ""
		s.KnownAnime[s.AnimeID] = Anime{ID: s.AnimeID, Title: "星海旅记", Day: 3}
		s.Groups = []string{"北宇治字幕组", "喵萌奶茶屋", "幻樱字幕组"}
		s.GroupIDs = []string{"g-kitauji", "g-nekomoe", "g-huanying"}
		s.GroupCounts = []int{4, 4, 4}
		s.Group = 0
		s.Rule = Rule{All: []string{"1080p"}}
		s.ResourceList = []Resource{
			{
				ID:        "res-ep1-a",
				Title:     "[北宇治字幕组] 星海旅记 - 01 [1080p][AVC][简日]",
				Episode:   "01",
				Published: "2026-04-08 22:00",
				Bytes:     420 * 1000 * 1000,
				Tokens:    []string{"1080p", "AVC", "简日"},
			},
			{
				ID:        "res-ep1-b",
				Title:     "[北宇治字幕组] 星海旅记 - 01 [1080p][HEVC][简日]",
				Episode:   "01",
				Published: "2026-04-08 22:10",
				Bytes:     310 * 1000 * 1000,
				Tokens:    []string{"1080p", "HEVC", "简日"},
			},
			{
				ID:        "res-ep2-1080",
				Title:     "[北宇治字幕组] 星海旅记 - 02 [1080p][AVC][简日]",
				Episode:   "02",
				Published: "2026-04-15 22:00",
				Bytes:     430 * 1000 * 1000,
				Tokens:    []string{"1080p", "AVC", "简日"},
			},
			{
				ID:        "res-ep3-720",
				Title:     "[北宇治字幕组] 星海旅记 - 03 [720p][AVC][简日]",
				Episode:   "03",
				Published: "2026-04-22 22:00",
				Bytes:     210 * 1000 * 1000,
				Tokens:    []string{"720p", "AVC", "简日"},
			},
		}
		return s
	}

	clickNow := func(t *testing.T, tt *ui.Tester, label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatalf("click %q: %v; texts=%q", label, err, tt.Texts())
		}
	}

	t.Run("split_pane_group_picker_suggestions_version_mode_and_resource_flip", func(t *testing.T) {
		s := newClassicDetailState(t)
		tt := newTestUI(t, s.view, 1280, 960)
		tt.Advance(350 * time.Millisecond)

		// 1. Opening inline group picker collapses smoothly inside the left pane and moves focus to 搜索字幕组.
		clickNow(t, tt, "更换")
		if !tt.Focused("搜索字幕组") {
			t.Fatalf("opening classic detail groupPicker did not focus 搜索字幕组")
		}
		tt.Advance(50 * time.Millisecond)
		midPicker := cloneImage(tt.Image())
		tt.Advance(320 * time.Millisecond)
		settledPicker := cloneImage(tt.Image())
		pickerBox := requireLayoutBound(t, tt, "搜索字幕组", 1280, 960)
		leftPane := ui.Rect{X: 0, Y: pickerBox.Y - 12, W: 304, H: 240}
		if diffs := countDiffPixels(midPicker, settledPicker, leftPane, 14); diffs < 60 {
			t.Fatalf("expected classic detail groupPicker to unfold smoothly inside left pane, got only %d diff pixels", diffs)
		}
		// Selecting the group closes picker and restores focus back to 更换.
		clickNow(t, tt, "北宇治字幕组")
		tt.Advance(320 * time.Millisecond)
		if s.ChoosingGroup || !tt.Focused("更换") {
			t.Fatalf("selecting group did not close picker and restore focus to 更换: choosing=%v focused=%v", s.ChoosingGroup, tt.Focused("更换"))
		}

		// 2. Classic split-pane resource list runs resourceListMotion clipped to the right pane.
		m := &s.resourceListMotion
		clickNow(t, tt, "只看匹配")
		if m.duration != gridSearchDuration {
			t.Fatalf("classic split pointer 只看匹配 duration = %v, want %v", m.duration, gridSearchDuration)
		}
		if m.viewport.X < 280 || m.viewport.W <= 0 {
			t.Fatalf("expected split resourceListMotion viewport strictly in right pane (X>=280), got %+v", m.viewport)
		}
		tt.Advance(80 * time.Millisecond)
		tt.Frame()
		midShown := m.shown.pieces["res-ep1-a"]
		if !browseRectVisible(midShown.box) {
			t.Fatalf("expected retained resource row res-ep1-a painted during split filter transition, got %+v", midShown.box)
		}
		// Mid-flight reverse retargets from current frame.
		clickNow(t, tt, "只看匹配")
		if m.duration != gridSearchDuration {
			t.Fatalf("mid-flight reverse 只看匹配 did not restart motion: duration=%v", m.duration)
		}
		tt.Advance(320 * time.Millisecond)

		// Keyboard toggle on 只看匹配 uses 180ms.
		for steps := 0; steps < 35 && !tt.Focused("只看匹配"); steps++ {
			tt.Key(0, ui.KeyTab)
		}
		if !tt.Focused("只看匹配") {
			t.Fatalf("could not Tab to 只看匹配 in classic split detail")
		}
		tt.Key(0, ui.KeySpace)
		if m.duration != gridKeyboardReflowDuration {
			t.Fatalf("classic split keyboard 只看匹配 duration = %v, want %v", m.duration, gridKeyboardReflowDuration)
		}
		tt.Advance(320 * time.Millisecond)
		// Restore OnlyMatches = true and test EpisodeFilter motion.
		s.OnlyMatches = true
		tt.Frame()
		tt.Advance(320 * time.Millisecond)
		clickNow(t, tt, "本集匹配 2 条")
		if s.EpisodeFilter != "01" || m.duration != gridSearchDuration {
			t.Fatalf("classic split EpisodeFilter did not activate resourceListMotion: filter=%q duration=%v", s.EpisodeFilter, m.duration)
		}
		tt.Advance(320 * time.Millisecond)
		clickNow(t, tt, "清除")
		tt.Advance(320 * time.Millisecond)

		// 3. Opening 按此资源筛选 transitions the left options pane smoothly to detail-suggestions.
		clickNow(t, tt, resourceSuggestionLabel+" res-ep1-a")
		tt.Advance(50 * time.Millisecond)
		midSug := cloneImage(tt.Image())
		tt.Advance(320 * time.Millisecond)
		settledSug := cloneImage(tt.Image())
		sugClose := requireLayoutBound(t, tt, "完成筛选", 1280, 960)
		sugArea := ui.Rect{X: 0, Y: max(float32(0), sugClose.Y-260), W: 304, H: 320}
		if diffs := countDiffPixels(midSug, settledSug, sugArea, 14); diffs < 60 {
			t.Fatalf("expected classic detail suggestions panel to unfold smoothly inside left pane, got only %d diff pixels", diffs)
		}
		clickNow(t, tt, "完成筛选")
		tt.Advance(320 * time.Millisecond)

		// 4. Classic versionOptions mode switch (版本推荐 <-> 按原标题追番) collapses smoothly and hands focus.
		s.VersionSetup = true
		s.TitleSetup = false
		s.Editing = true // keeps focusedVersionSetup()==false so classic versionOptions renders
		s.setupVersions()
		tt.Frame()
		tt.Advance(350 * time.Millisecond)

		clickNow(t, tt, "按原标题追番")
		if !s.TitleSetup || !tt.Focused("返回版本推荐") {
			t.Fatalf("classic versionOptions switch to TitleSetup did not focus 返回版本推荐: titleSetup=%v focused=%v", s.TitleSetup, tt.Focused("返回版本推荐"))
		}
		tt.Advance(50 * time.Millisecond)
		midTitleOpt := cloneImage(tt.Image())
		tt.Advance(320 * time.Millisecond)
		settledTitleOpt := cloneImage(tt.Image())
		backRec := requireLayoutBound(t, tt, "返回版本推荐", 1280, 960)
		optArea := ui.Rect{X: 0, Y: backRec.Y, W: 304, H: 240}
		if diffs := countDiffPixels(midTitleOpt, settledTitleOpt, optArea, 14); diffs < 60 {
			t.Fatalf("expected classic versionOptions title-mode panel to unfold smoothly, got only %d diff pixels", diffs)
		}
		clickNow(t, tt, "返回版本推荐")
		tt.Advance(320 * time.Millisecond)
		if s.TitleSetup || !tt.Focused("按原标题追番") {
			t.Fatalf("classic versionOptions return did not focus 按原标题追番: titleSetup=%v focused=%v", s.TitleSetup, tt.Focused("按原标题追番"))
		}
	})

	t.Run("page_scroll_dark_text200_reduced_motion_and_resize_exempt", func(t *testing.T) {
		s := newClassicDetailState(t)
		s.Appearance = appearanceDark
		s.Backfill = true
		s.Editing = false
		tt := newTestUIWith(t, s.view, 1180, 1100, ui.TesterOptions{Dark: true, Preferences: ui.Preferences{ReduceMotion: true, TextScale: 2}})
		tt.Advance(200 * time.Millisecond)

		// Reduced-motion groupPicker fades in place over 150ms without displacement.
		clickNow(t, tt, "更换")
		if !tt.Focused("搜索字幕组") {
			t.Fatalf("reduced-motion classic groupPicker did not focus 搜索字幕组")
		}
		tt.Advance(45 * time.Millisecond)
		midRect := requireLayoutBound(t, tt, "搜索字幕组", 1180, 1100)
		midImg := cloneImage(tt.Image())
		tt.Advance(160 * time.Millisecond)
		settledRect := requireLayoutBound(t, tt, "搜索字幕组", 1180, 1100)
		settledImg := cloneImage(tt.Image())
		if midRect != settledRect {
			t.Fatalf("reduced-motion classic groupPicker shifted bounds: mid=%+v settled=%+v", midRect, settledRect)
		}
		if diffs := countDiffPixels(midImg, settledImg, settledRect, 10); diffs < 25 {
			t.Fatalf("expected 150ms reduced-motion opacity fade on classic groupPicker, got only %d diff pixels", diffs)
		}
		clickNow(t, tt, "北宇治字幕组")
		tt.Advance(200 * time.Millisecond)

		// Reduced-motion page-scroll resource filter runs 150ms reduced fade, and window resize settles immediately.
		m := &s.resourceListMotion
		s.OnlyMatches = false
		tt.Frame()
		if m.duration != gridReducedDuration {
			t.Fatalf("reduced-motion page-scroll resource filter duration = %v, want %v", m.duration, gridReducedDuration)
		}
		tt.SetSize(1280, 960)
		if m.duration != 0 {
			t.Fatalf("expected window resize to settle classic resourceListMotion immediately, got duration=%v", m.duration)
		}
	})
}

func TestUISettingsDialogsTrackerAndPopoverEdgePolish(t *testing.T) {
	clickNow := func(t *testing.T, tt *ui.Tester, label string) {
		t.Helper()
		if err := tt.Click(label); err != nil {
			t.Fatalf("click %q: %v; texts=%q", label, err, tt.Texts())
		}
	}

	t.Run("os_request_close_clears_stale_origin_while_preserving_fresh_button_origin", func(t *testing.T) {
		s := uiFixture(t, "following")
		s.Platform = "windows"
		s.CustomWindowControls = true
		s.CloseBehavior = closeAsk
		s.ReduceEffects = false
		s.WindowClose = func() { s.requestClose() }
		tt := newTestUI(t, s.view, 1280, 860)
		tt.Advance(350 * time.Millisecond)

		// Opening via titlebar close button keeps its trigger origin and key.
		clickNow(t, tt, "关闭窗口")
		if !s.ClosePrompt || s.closeDialogNav.origin.W <= 0 || s.closeDialogNav.triggerKey != "window-close" {
			t.Fatalf("expected fresh titlebar close origin, got prompt=%v nav=%+v", s.ClosePrompt, s.closeDialogNav)
		}
		tt.Advance(320 * time.Millisecond)
		// Dismissing leaves stale origin until next open.
		clickNow(t, tt, windowText.cancel)
		tt.Advance(320 * time.Millisecond)
		if s.ClosePrompt {
			t.Fatalf("expected close dialog dismissed")
		}

		// Direct OS close (Alt+F4 / taskbar) must clear stale origin and focus cancel button.
		s.requestClose()
		tt.Frame()
		if !s.ClosePrompt {
			t.Fatalf("expected OS requestClose to open ClosePrompt")
		}
		if s.closeDialogNav.origin != (ui.Rect{}) || s.closeDialogNav.triggerKey != "" {
			t.Fatalf("expected OS requestClose to clear stale closeDialogNav origin/triggerKey, got %+v", s.closeDialogNav)
		}
		if !tt.Focused(windowText.cancel) {
			t.Fatalf("expected OS requestClose to focus %q", windowText.cancel)
		}
	})

	t.Run("word_popover_unrestrict_staggers_and_resizes_immediately", func(t *testing.T) {
		s := uiFixture(t, "detail")
		s.ReduceEffects = false
		s.VersionSetup = false
		s.ViewResources = false
		s.Editing = true
		s.Backfill = false
		s.Rule = Rule{All: []string{"1080p"}}
		s.ResourceList = []Resource{
			{
				ID:        "res-1",
				Title:     "[北宇治字幕组] 星海旅记 - 01 [1080p][AVC][简日]",
				Episode:   "01",
				Published: "2026-04-08 22:00",
				Bytes:     420 * 1000 * 1000,
				Tokens:    []string{"1080p", "AVC", "简日"},
			},
		}
		tt := newTestUI(t, s.view, 1280, 900)
		tt.Advance(350 * time.Millisecond)

		clickNow(t, tt, "筛选 1080p")
		tt.Advance(95 * time.Millisecond)
		earlyImg := cloneImage(tt.Image())
		tt.Advance(260 * time.Millisecond)
		settledImg := cloneImage(tt.Image())
		unrestrictRect := requireLayoutBound(t, tt, "不再限制「1080p」", 1280, 900)
		// Inspect the inner text band of 不再限制这个词 (excluding the panel's outer border).
		// At 95ms (before 65ms + 2*25ms = 115ms stagger), the 3rd item's text is still hidden
		// while settledImg draws its full text.
		textBand := ui.Rect{
			X: unrestrictRect.X + 16,
			Y: unrestrictRect.Y + 6,
			W: max(float32(40), unrestrictRect.W-32),
			H: max(float32(12), unrestrictRect.H-12),
		}
		_, earlyInk := nonBackgroundCenterY(earlyImg, textBand, lightPalette.surface)
		_, settledInk := nonBackgroundCenterY(settledImg, textBand, lightPalette.surface)
		if earlyInk*2 >= settledInk || settledInk < 100 {
			t.Fatalf("expected wordPopover 3rd item 不再限制这个词 staggered hidden at 95ms (earlyInk=%d, settledInk=%d)", earlyInk, settledInk)
		}

		// Closing, reopening, and resizing mid-stagger settles the 3rd item immediately.
		tt.Key(0, ui.KeyEscape)
		tt.Advance(250 * time.Millisecond)
		clickNow(t, tt, "筛选 1080p")
		tt.Advance(30 * time.Millisecond)
		tt.SetSize(1180, 860)
		afterResize := cloneImage(tt.Image())
		tt.Advance(260 * time.Millisecond)
		settledResize := cloneImage(tt.Image())
		resizedRect := requireLayoutBound(t, tt, "不再限制「1080p」", 1180, 860)
		if diffs := countDiffPixels(afterResize, settledResize, resizedRect, 16); diffs > 5 {
			t.Fatalf("expected resize mid-stagger to reveal wordPopover item immediately, got %d diff pixels", diffs)
		}
	})

	t.Run("tracker_subscribed_lists_software_update_detail_and_player_path_reduced_fade", func(t *testing.T) {
		s := uiFixture(t, "settings")
		s.Appearance = appearanceDark
		s.ReduceEffects = false
		s.Platform = "windows"
		s.PlayerMode = "system"
		s.TrackerLists = []core.TrackerList{
			{
				URL:      "https://lists.example.net/anime.txt",
				Trackers: []string{"udp://tracker.example.net:6969/announce"},
			},
		}
		tt := newTestUIWith(t, s.view, 1280, 960, ui.TesterOptions{Dark: true, Preferences: ui.Preferences{ReduceMotion: true, TextScale: 1}})
		uiScrollTo(t, tt, watchText.modeLabel)
		tt.Advance(200 * time.Millisecond)

		// 1. Player path panel reveals with 150ms fade in place under reduced motion (zero shift).
		s.PlayerMode = "mpv"
		tt.Frame()
		tt.Advance(45 * time.Millisecond)
		pathMidRect := requireLayoutBound(t, tt, watchText.pathLabel, 1280, 960)
		pathMid := cloneImage(tt.Image())
		tt.Advance(160 * time.Millisecond)
		pathSettledRect := requireLayoutBound(t, tt, watchText.pathLabel, 1280, 960)
		pathSettled := cloneImage(tt.Image())
		if pathMidRect != pathSettledRect {
			t.Fatalf("reduced-motion player-path-panel shifted bounds: mid=%+v settled=%+v", pathMidRect, pathSettledRect)
		}
		if diffs := countDiffPixels(pathMid, pathSettled, pathSettledRect, 10); diffs < 20 {
			t.Fatalf("expected 150ms reduced-motion fade on player-path-panel, got only %d diff pixels", diffs)
		}

		// 2. Software update dialog detail notice fades in over 150ms under reduced motion without shifting bounds.
		s.SoftwareUpdate = softwareUpdate{
			Available: false,
			Status:    "正在检查更新…",
		}
		s.openSoftwareUpdateDialog("open-software-update", ui.Rect{}, false)
		tt.Frame()
		tt.Advance(200 * time.Millisecond)
		s.SoftwareUpdate.Available = true
		s.SoftwareUpdate.Release = softwareRelease{Version: "9.9.9"}
		tt.Frame()
		tt.Advance(45 * time.Millisecond)
		detailMidRect := requireLayoutBound(t, tt, softwareText.installDetail, 1280, 960)
		detailMid := cloneImage(tt.Image())
		tt.Advance(160 * time.Millisecond)
		detailSettledRect := requireLayoutBound(t, tt, softwareText.installDetail, 1280, 960)
		detailSettled := cloneImage(tt.Image())
		if detailMidRect != detailSettledRect {
			t.Fatalf("reduced-motion software-update-detail-dialog shifted bounds: mid=%+v settled=%+v", detailMidRect, detailSettledRect)
		}
		if diffs := countDiffPixels(detailMid, detailSettled, detailSettledRect, 10); diffs < 25 {
			t.Fatalf("expected 150ms reduced-motion fade on software-update-detail-dialog, got only %d diff pixels", diffs)
		}
		s.closeSoftwareUpdateDialog()
		tt.Frame()

		// 3. Tracker subscribed lists fade back in smoothly over 150ms when leaving list editor under reduced motion.
		s.openTrackerManager()
		tt.Frame()
		tt.Advance(200 * time.Millisecond)
		clickNow(t, tt, "订阅清单")
		tt.Advance(200 * time.Millisecond)
		clickNow(t, tt, "取消编辑")
		tt.Advance(45 * time.Millisecond)
		listMidRect := requireLayoutBound(t, tt, "anime.txt", 1280, 960)
		listMid := cloneImage(tt.Image())
		tt.Advance(160 * time.Millisecond)
		listSettledRect := requireLayoutBound(t, tt, "anime.txt", 1280, 960)
		listSettled := cloneImage(tt.Image())
		if listMidRect != listSettledRect {
			t.Fatalf("reduced-motion tracker-subscribed-lists shifted bounds: mid=%+v settled=%+v", listMidRect, listSettledRect)
		}
		if diffs := countDiffPixels(listMid, listSettled, listSettledRect, 10); diffs < 20 {
			t.Fatalf("expected 150ms reduced-motion fade on tracker-subscribed-lists, got only %d diff pixels", diffs)
		}
	})
}

func TestUIDownloadsToFollowingExitDoesNotPanic(t *testing.T) {
	s := uiFixture(t, "browse")
	s.ReduceEffects = false
	// Include both an active download and a finished history download so
	// downloadListMotion.measureViewport and downloadHistoryNav.title.measureTitle
	// are both active when leaving Downloads for Following via ChildExit.
	s.Downloads = append(s.Downloads, Download{
		ID:       "finished-history-1",
		AnimeID:  s.Catalog[0].ID,
		Title:    "[回归测试组甲] 星海旅记 - 01 [1080p]",
		Episode:  "01",
		Progress: 1,
		Stopped:  true,
	})
	tt := newTestUI(t, s.view, 1280, 860)

	if err := tt.Click("下载"); err != nil {
		t.Fatalf("click 下载: %v", err)
	}
	tt.Advance(50 * time.Millisecond)

	if err := tt.Click("我的追番"); err != nil {
		t.Fatalf("click 我的追番: %v", err)
	}
	// Repaint across top-level pageHost ChildExit while Downloads exits.
	tt.Advance(50 * time.Millisecond)
	if s.Page != "following" {
		t.Fatalf("expected page=following, got %q", s.Page)
	}

	// Also test leaving Downloads from the 下载记录 subview and rapid mid-exit bounce back.
	if err := tt.Click("下载"); err != nil {
		t.Fatalf("click 下载 again: %v", err)
	}
	tt.Advance(50 * time.Millisecond)
	if err := tt.Click("下载记录 1"); err != nil {
		t.Fatalf("click 下载记录 1: %v", err)
	}
	tt.Advance(40 * time.Millisecond)
	if err := tt.Click("我的追番"); err != nil {
		t.Fatalf("click 我的追番 from history: %v", err)
	}
	tt.Advance(50 * time.Millisecond)
	if s.Page != "following" {
		t.Fatalf("expected page=following after leaving history, got %q", s.Page)
	}

	// Empty queue (only finished history downloads) leaving Downloads to Following.
	s.Downloads = s.Downloads[len(s.Downloads)-1:]
	if err := tt.Click("下载"); err != nil {
		t.Fatalf("click 下载 with empty queue: %v", err)
	}
	tt.Advance(50 * time.Millisecond)
	if err := tt.Click("我的追番"); err != nil {
		t.Fatalf("click 我的追番 from empty queue: %v", err)
	}
	tt.Advance(50 * time.Millisecond)
	if s.Page != "following" {
		t.Fatalf("expected page=following after leaving empty queue, got %q", s.Page)
	}

	// Rapid mid-exit sidebar tour across every top-level page.
	for _, target := range []string{"浏览番剧", "下载", "我的追番", "设置"} {
		if err := tt.Click(target); err != nil {
			t.Fatalf("rapid click %q: %v", target, err)
		}
		tt.Advance(35 * time.Millisecond)
	}
}

func TestUIViewResourcesOverlayAlignmentAndClassicSegmentedWidth(t *testing.T) {
	t.Run("view_resources_list_motion_stays_in_window_coords_below_select_all", func(t *testing.T) {
		s := uiFixture(t, "detail")
		s.ReduceEffects = false
		s.ViewResources = true
		s.Backfill = true
		s.VersionSetup = false
		s.Editing = false
		s.OnlyMatches = true
		s.Rule = Rule{All: []string{"1080p"}}
		s.ResourceList = []Resource{
			{
				ID:        "res-lh-1",
				Title:     "[LoliHouse] 用【循环利息】强制收回借出的魔力 - 01 [WebRip 1080p][简繁内封字幕]",
				Episode:   "01",
				Published: "2026-10-05 02:45",
				Bytes:     588 * 1000 * 1000,
				Tokens:    []string{"1080p", "简繁内封"},
			},
			{
				ID:        "res-lh-2",
				Title:     "[LoliHouse] 用【循环利息】强制收回借出的魔力 - 02 [WebRip 1080p][简繁内封字幕]",
				Episode:   "02",
				Published: "2026-10-12 02:45",
				Bytes:     541 * 1000 * 1000,
				Tokens:    []string{"1080p", "简繁内封"},
			},
		}
		tt := newTestUI(t, s.view, 1320, 900)
		tt.Advance(350 * time.Millisecond)

		m := &s.resourceListMotion
		if m.viewport.X < sidebarWidth-1 {
			t.Fatalf("expected resourceListMotion viewport in window coords (X>=%.0f), got %+v", sidebarWidth, m.viewport)
		}
		piece, ok := m.current.pieces["res-lh-1"]
		if !ok {
			t.Fatalf("expected res-lh-1 captured in resourceListMotion")
		}
		if piece.box.X < sidebarWidth+40 || piece.image.box.X < sidebarWidth+40 {
			t.Fatalf("expected captured row in window coords clear of sidebar (X>=%.0f), got box=%+v image=%+v", sidebarWidth+40, piece.box, piece.image.box)
		}
		beforeImg := cloneImage(tt.Image())

		// Exclude 简繁内封 so matching count drops to 0 and warning banner pushes 全选匹配资源 down.
		s.setWord("简繁内封", wordAvoid)
		tt.Frame()
		tt.Advance(60 * time.Millisecond)
		midImg := cloneImage(tt.Image())

		// Sidebar must never be painted over by the exiting resource row overlay.
		sidebarStrip := ui.Rect{X: 0, Y: 400, W: sidebarWidth - 2, H: 360}
		if diffs := countDiffPixels(beforeImg, midImg, sidebarStrip, 8); diffs > 0 {
			t.Fatalf("exiting resource row bled into sidebar (%d diff pixels in %+v)", diffs, sidebarStrip)
		}
		// Exiting resource rows must be clipped below the 全选匹配资源 row.
		selectAll := requireLayoutBound(t, tt, "全选匹配资源", 1320, 900)
		if m.clipTop < selectAll.Y+selectAll.H {
			t.Fatalf("expected resourceListMotion clipTop (%.1f) below 全选匹配资源 bottom (%.1f)", m.clipTop, selectAll.Y+selectAll.H)
		}
	})

	t.Run("classic_version_options_segmented_tracks_hug_content", func(t *testing.T) {
		s := uiFixture(t, "detail")
		s.ReduceEffects = false
		s.VersionSetup = true
		s.Editing = true
		s.Backfill = false
		s.ViewResources = false
		s.TitleSetup = false
		s.KnownAnime[s.AnimeID] = Anime{ID: s.AnimeID, Title: "星海旅记", Day: 3}
		s.ResourceList = []Resource{
			{
				ID:        "res-1",
				Title:     "[LoliHouse] 星海旅记 - 01 [1080p][HEVC][简日内嵌]",
				Episode:   "01",
				Published: "2026-10-05 02:45",
				Bytes:     588 * 1000 * 1000,
			},
		}
		s.setupVersions()
		tt := newTestUI(t, s.view, 1280, 900)
		tt.Advance(350 * time.Millisecond)

		for _, pair := range [][2]string{
			{"选字幕语言", "繁体"},
			{"优先考虑", "省空间"},
		} {
			track := requireLayoutBound(t, tt, pair[0], 1280, 900)
			lastSeg := requireLayoutBound(t, tt, pair[1], 1280, 900)
			trailing := (track.X + track.W) - (lastSeg.X + lastSeg.W)
			if trailing > 12 {
				t.Fatalf("segmented track %q stretched with %.1fpx empty trailing space after %q (track=%+v last=%+v)", pair[0], trailing, pair[1], track, lastSeg)
			}
		}
	})

	t.Run("detail_footer_lines_align_left_and_land_on_integer_pixels", func(t *testing.T) {
		s := uiFixture(t, "detail")
		s.ReduceEffects = false
		s.VersionSetup = true
		s.Editing = false
		s.Backfill = false
		s.ViewResources = false
		s.TitleSetup = false
		s.KnownAnime[s.AnimeID] = Anime{ID: s.AnimeID, Title: "死神 千年血战篇-祸进谭-", Day: 6}
		s.ResourceList = []Resource{
			{
				ID:        "res-1",
				Title:     "[组] 死神 千年血战篇-祸进谭- - 01 [2160p][HEVC][简繁]",
				Episode:   "01",
				Published: "2026-10-05 02:45",
				Bytes:     1830 * 1000 * 1000,
			},
		}
		s.setupVersions()
		tt := newTestUI(t, s.view, 1304, 891)
		tt.Advance(350 * time.Millisecond)

		pillRect := requireLayoutBound(t, tt, "1 集 · 1.83 GB", 1304, 891)
		noteRect := requireLayoutBound(t, tt, "并自动追后续更新", 1304, 891)
		pathRect := requireLayoutBound(t, tt, "保存到："+s.targetFolder(), 1304, 891)
		t.Logf("pillRect=%+v noteRect=%+v pathRect=%+v", pillRect, noteRect, pathRect)
		for name, r := range map[string]ui.Rect{"pill": pillRect, "note": noteRect, "path": pathRect} {
			if math.Abs(float64(r.X)-math.Round(float64(r.X))) > 0.01 {
				t.Fatalf("footer %s landed on subpixel X=%.3f (rect=%+v)", name, r.X, r)
			}
			if math.Abs(float64(r.Y)-math.Round(float64(r.Y))) > 0.01 {
				t.Fatalf("footer %s landed on subpixel Y=%.3f (rect=%+v)", name, r.Y, r)
			}
		}
	})
}
