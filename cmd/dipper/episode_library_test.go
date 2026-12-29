package main

import (
	"fmt"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestUIEpisodeLibraryPosterFocusRoundTrip(t *testing.T) {
	const back = "返回我的追番"
	for _, test := range []struct {
		name          string
		keyboard      bool
		reducedMotion bool
		dark          bool
		textScale     float32
		title         string
		noCover       bool
		returnWith    func(*ui.Tester, *State) error
	}{
		{name: "mouse", returnWith: func(tt *ui.Tester, _ *State) error { return tt.Click(back) }},
		{name: "keyboard_midflight", keyboard: true, returnWith: func(tt *ui.Tester, _ *State) error {
			tt.Key(0, ui.KeyEscape)
			return nil
		}},
		{name: "system_reduced_motion", keyboard: true, reducedMotion: true, returnWith: func(tt *ui.Tester, s *State) error {
			tt.Key(s.backShortcut())
			return nil
		}},
		{name: "dark_large_text_long_title_without_cover", keyboard: true, dark: true, textScale: 2, noCover: true,
			title: "这是一部片名很长的番剧，用来覆盖海报标题换行以及剧集库大标题区域的布局",
			returnWith: func(tt *ui.Tester, _ *State) error {
				tt.Key(0, ui.KeyEscape)
				return nil
			}},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := uiFixture(t, "following")
			s.ReduceEffects = false
			anime := s.Catalog[0]
			if test.noCover {
				anime.Cover = ""
			}
			if test.title != "" {
				anime.Title = test.title
			}
			s.KnownAnime[anime.ID] = anime
			poster := "打开追番 " + s.Subscriptions[0].GroupName
			width, height := 1320, 860
			if test.textScale > 1 {
				width, height = 1040, 720
			}
			tt := ui.NewTesterWith(s.view, width, height, ui.TesterOptions{
				Dark:        test.dark,
				Preferences: ui.Preferences{ReduceMotion: test.reducedMotion, TextScale: test.textScale},
			})
			if test.keyboard {
				tt.UseScreenReader()
				for step := 0; step < 30 && !tt.Focused(poster); step++ {
					tt.Key(0, ui.KeyTab)
				}
				if !tt.Focused(poster) {
					t.Fatal("Tab did not reach the poster")
				}
				tt.Key(0, ui.KeyEnter)
			} else if err := tt.Click(poster); err != nil {
				t.Fatal(err)
			}
			if s.Page != "episodes" || !tt.Focused(back) {
				t.Fatal("opening the poster did not focus the first control in the library")
			}
			tt.Advance(50 * time.Millisecond)
			if err := test.returnWith(tt, s); err != nil {
				t.Fatal(err)
			}
			tt.Advance(32 * time.Millisecond)
			if s.Page != "following" || !tt.Focused(poster) {
				t.Fatal("returning from the library did not focus the original poster")
			}
			tt.Key(0, ui.KeyEnter)
			if s.Page != "episodes" || !tt.Focused(back) {
				t.Fatal("Enter did not immediately reopen the focused poster")
			}
		})
	}
}

func TestUIEpisodeLibraryFlightUsesActivatedPoster(t *testing.T) {
	const coverName = "follow-library-flight.png"
	registerSolidTestCover(t, coverName, color.NRGBA{R: 24, G: 220, B: 48, A: 255})

	for _, mode := range []string{"mouse", "keyboard", "reduced"} {
		t.Run(mode, func(t *testing.T) {
			s := uiFixture(t, "following")
			s.ReduceEffects = false
			anime := s.Catalog[0]
			anime.Cover = coverName
			s.KnownAnime[anime.ID] = anime
			s.Subscriptions = []Subscription{
				{ID: "first", AnimeID: anime.ID, GroupName: "首项"},
				{ID: "middle", AnimeID: s.Catalog[1].ID, GroupName: "中间项"},
				{ID: "last", AnimeID: anime.ID, GroupName: "末项"},
			}
			tt := newTestUIWith(t, s.view, 1320, 860, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: mode == "reduced"}})
			const poster = "打开追番 末项"
			start, ok := tt.Find(poster)
			if !ok {
				t.Fatal("last poster missing")
			}
			origin := ui.Rect{X: start.X, Y: start.Y, W: start.W, H: 100}
			corridor := ui.Rect{X: start.X - 220, Y: 90, W: 190, H: 440}
			if mode == "keyboard" {
				for step := 0; step < 30 && !tt.Focused(poster); step++ {
					tt.Key(0, ui.KeyTab)
				}
				if !tt.Focused(poster) {
					t.Fatal("Tab did not reach the last poster")
				}
				tt.Key(0, ui.KeyEnter)
			} else if err := tt.Click(poster); err != nil {
				t.Fatal(err)
			}
			firstFrame := countSolidGreenPixels(tt.Image(), origin)
			tt.Advance(16 * time.Millisecond)
			earlyFrame := countSolidGreenPixels(tt.Image(), origin)
			tt.Advance(39 * time.Millisecond)
			moving := countSolidGreenPixels(tt.Image(), corridor)
			tt.Advance(95 * time.Millisecond)
			remaining := countSolidGreenPixels(tt.Image(), ui.Rect{X: 377, Y: 120, W: 90, H: 190})
			if mode == "reduced" {
				if firstFrame != 0 || moving != 0 {
					t.Fatal("cover moved with system reduced motion enabled")
				}
			} else if firstFrame < 500 || earlyFrame < 3000 || moving < 500 {
				t.Fatalf("cover did not fly from the activated subscription's poster: origin=%d, early=%d, corridor=%d", firstFrame, earlyFrame, moving)
			}
			if (mode == "mouse" && remaining < 500) || (mode == "keyboard" && remaining > 100) {
				t.Fatalf("%s flight had %d cover pixels outside the hero at 150ms", mode, remaining)
			}
			tt.Advance(400 * time.Millisecond)
			hero := ui.Rect{X: 260, Y: 110, W: 120, H: 180}
			if countSolidGreenPixels(tt.Image(), origin) != 0 || countSolidGreenPixels(tt.Image(), hero) < 500 {
				t.Fatal("the cover did not settle into the library hero")
			}
			tt.Key(0, ui.KeyEscape)
			tt.Advance(55 * time.Millisecond)
			returning := countSolidGreenPixels(tt.Image(), ui.Rect{X: start.X - 200, Y: start.Y, W: 170, H: 120})
			if mode == "mouse" {
				tt.ClickAt(start.X+start.W/2, start.Y+50)
				if s.Page != "episodes" || s.LibraryID != "last" {
					t.Fatal("a click in the original poster hit area did not interrupt the return flight")
				}
				tt.Key(0, ui.KeyEscape)
			}
			tt.Advance(400 * time.Millisecond)
			if countSolidGreenPixels(tt.Image(), origin) < 500 || !tt.Focused(poster) {
				t.Fatal("the original subscription poster did not settle with focus")
			}
			if mode != "reduced" && returning < 500 {
				t.Fatal("the cover did not fly back toward the activated poster")
			}
		})
	}
}

func TestUIEpisodeLibraryFlightKeepsOneCoverWhenArtworkRefreshes(t *testing.T) {
	const name = "library-refresh-flight.png"
	pattern := image.NewNRGBA(image.Rect(0, 0, 160, 120))
	for y := 0; y < 120; y++ {
		for x := 0; x < 160; x++ {
			green := uint8(218)
			if (x/10+y/10)%2 == 0 {
				green = 176
			}
			pattern.SetNRGBA(x, y, color.NRGBA{R: 18, G: green, B: 36, A: 255})
		}
	}
	const updated = "library-refresh-updated.png"
	registerSolidTestCover(t, updated, color.NRGBA{R: 224, G: 19, B: 156, A: 255})
	updatedColor := ui.RGB(224, 19, 156)
	setCover := func(bitmap *ui.Bitmap) {
		coversMu.Lock()
		defer coversMu.Unlock()
		covers[name] = bitmap
	}
	setCover(ui.NewBitmap(pattern))
	t.Cleanup(func() {
		coversMu.Lock()
		defer coversMu.Unlock()
		delete(covers, name)
	})

	s := uiFixture(t, "following")
	s.ReduceEffects = false
	anime := s.Catalog[0]
	anime.Cover = name
	s.KnownAnime[anime.ID] = anime
	s.Subscriptions = []Subscription{
		{ID: "other", AnimeID: s.Catalog[1].ID, GroupName: "第一组"},
		{ID: "selected", AnimeID: anime.ID, GroupName: "第二组"},
	}
	refreshed := false
	tt := newTestUI(t, func(c *ui.Context) {
		if s.Page == "episodes" && !refreshed {
			setCover(cachedCover(updated))
			refreshed = true
		}
		s.view(c)
	}, 1320, 860)
	const poster = "打开追番 第二组"
	origin := requireLayoutBound(t, tt, poster, 1320, 860)
	for i := 0; i < 30 && !tt.Focused(poster); i++ {
		tt.Key(0, ui.KeyTab)
	}
	if !tt.Focused(poster) {
		t.Fatal("Tab did not reach the poster")
	}
	tt.Key(0, ui.KeyEnter)
	if s.Page != "episodes" || s.LibraryID != "selected" {
		t.Fatal("the selected poster did not open its own episode library")
	}
	tt.Advance(55 * time.Millisecond)
	coverArea := ui.Rect{X: 250, Y: 105, W: origin.X + origin.W - 250, H: 350}
	first := countSolidGreenPixels(tt.Image(), coverArea)
	if first < 2000 || countColorNearPixels(tt.Image(), coverArea, updatedColor, 12) > 60 {
		t.Fatalf("the moving cover did not keep the source artwork at 55 ms (green pixels: %d)", first)
	}
	tt.Key(0, ui.KeyEscape)
	second := countSolidGreenPixels(tt.Image(), coverArea)
	if second < first*9/10 || second > first*11/10 {
		t.Fatalf("a mid-flight return changed the number of painted cover pixels from %d to %d", first, second)
	}
	tt.Advance(420 * time.Millisecond)
	if s.Page != "following" || !tt.Focused(poster) ||
		countColorNearPixels(tt.Image(), origin, updatedColor, 12) < 500 {
		t.Fatal("the updated artwork did not settle into the original focused poster")
	}
}

func TestUIEpisodeLibraryTitleFollowsCoverAndReverses(t *testing.T) {
	s := uiFixture(t, "following")
	s.ReduceEffects = false
	anime := s.Catalog[0]
	anime.Title = "一部很长的番剧标题用来检查剧集库打开和返回时文字怎样移动"
	anime.Cover = ""
	s.KnownAnime[anime.ID] = anime
	s.Subscriptions = []Subscription{
		{ID: "first", AnimeID: anime.ID, GroupName: "首项"},
		{ID: "second", AnimeID: anime.ID, GroupName: "末项"},
	}
	tt := newTestUI(t, s.view, 1320, 860)
	const poster = "打开追番 末项"
	posterBounds := requireLayoutBound(t, tt, poster, 1320, 860)
	tt.Image()
	before := s.libraryCover.titles["second"].title
	if err := tt.Click(poster); err != nil {
		t.Fatal(err)
	}
	tt.Image()
	motion := &s.libraryCover
	if motion.flight == nil || !browseRectVisible(motion.titleShown.title) {
		t.Fatalf("the activated poster's title is absent from the cover flight: before=%+v target=%+v flight=%t page=%s",
			before, motion.titles["second"].title, motion.flight != nil, s.Page)
	}
	start := motion.titleShown.title
	if start.X < posterBounds.X-4 || start.X >= posterBounds.X+posterBounds.W || start.Y <= posterBounds.Y+100 {
		t.Fatalf("the title started at %+v instead of under the selected poster %+v", start, posterBounds)
	}
	tt.Advance(45 * time.Millisecond)
	tt.Image()
	moving := motion.titleShown
	if moving.title.Y >= start.Y || moving.title.Y <= motion.titles["second"].title.Y || len(moving.titleGlyphs) == 0 {
		t.Fatalf("the wrapped title missed the in-flight position: start=%+v moving=%+v destination=%+v, moving glyphs=%d",
			start, moving.title, motion.titles["second"].title, len(moving.titleGlyphs))
	}
	tt.Key(0, ui.KeyEscape)
	tt.Image()
	if s.Page != "following" || motion.titleShown.title != moving.title ||
		len(motion.titleShown.titleGlyphs) != len(moving.titleGlyphs) ||
		motion.titleShown.titleGlyphs[0].origin != moving.titleGlyphs[0].origin {
		t.Fatalf("return did not start at the painted title: before=%+v after=%+v", moving.title, motion.titleShown.title)
	}
	tt.Advance(350 * time.Millisecond)
	if motion.flight != nil || !tt.Focused(poster) {
		t.Fatal("return left the title in flight or lost focus on the selected poster")
	}
}

func TestUIEpisodeLibraryFlightSettlesImmediatelyOnResize(t *testing.T) {
	const name = "library-resize-flight.png"
	registerSolidTestCover(t, name, color.NRGBA{R: 24, G: 220, B: 48, A: 255})
	s := uiFixture(t, "following")
	s.ReduceEffects = false
	anime := s.Catalog[0]
	anime.Cover = name
	s.KnownAnime[anime.ID] = anime
	s.Subscriptions = []Subscription{
		{ID: "first", AnimeID: s.Catalog[1].ID, GroupName: "第一组"},
		{ID: "second", AnimeID: anime.ID, GroupName: "第二组", Paused: true},
	}
	tt := newTestUI(t, s.view, 1320, 860)
	const poster = "打开追番 第二组"
	posterBounds := requireLayoutBound(t, tt, poster, 1320, 860)
	if err := tt.Click(poster); err != nil {
		t.Fatal(err)
	}
	tt.Advance(32 * time.Millisecond)
	corridor := ui.Rect{X: 396, Y: 110, W: posterBounds.X + posterBounds.W - 396, H: 320}
	if countSolidGreenPixels(tt.Image(), corridor) < 500 {
		t.Fatal("the cover was not in flight before resize")
	}
	tt.SetSize(1020, 740)
	hero := ui.Rect{X: 230, Y: 90, W: 200, H: 212}
	widePage := ui.Rect{X: 430, Y: 90, W: 580, H: 360}
	onResize := cloneImage(tt.Image())
	atHero := countSolidGreenPixels(onResize, hero)
	awayFromHero := countSolidGreenPixels(onResize, widePage)
	if atHero < 5000 || awayFromHero > 60 {
		t.Fatalf("resize did not put the cover directly into the header: hero=%d elsewhere=%d", atHero, awayFromHero)
	}
	tt.Advance(400 * time.Millisecond)
	if diff := countDiffPixels(onResize, tt.Image(), ui.Rect{X: 275, Y: 138, W: 75, H: 90}, 2); diff > 0 {
		t.Fatalf("the settled cover changed %d pixels after resize", diff)
	}
}

func TestUIEpisodeLibraryRestoresFocusWithoutScrolling(t *testing.T) {
	for _, target := range []string{"visible", "offscreen", "filtered", "removed", "empty"} {
		t.Run(target, func(t *testing.T) {
			s := uiFixture(t, "following")
			s.Subscriptions = nil
			for index := range 20 {
				s.Subscriptions = append(s.Subscriptions, Subscription{
					ID: fmt.Sprintf("follow-%d", index), AnimeID: s.Catalog[0].ID,
					GroupName: fmt.Sprintf("字幕组 %d", index),
				})
			}
			tt := newTestUI(t, s.view, 1320, 860)
			poster := "打开追番 字幕组 19"
			tt.Scroll(430, 510, 0, 10000)
			offset := s.FollowScroll.Y
			if offset <= 0 {
				t.Fatal("the poster grid did not scroll")
			}
			uiClick(t, tt, poster)
			if s.Page != "episodes" || s.LibraryID != "follow-19" {
				t.Fatal("the poster did not open its own subscription")
			}
			switch target {
			case "offscreen":
				s.FollowScroll.Y = 0
			case "filtered":
				s.FollowSearch = "其他番剧"
			case "removed":
				s.Subscriptions = s.Subscriptions[:19]
			case "empty":
				s.Subscriptions = nil
			}
			offset = s.FollowScroll.Y
			tt.Key(0, ui.KeyEscape)
			tt.Advance(32 * time.Millisecond)
			wantFocus := poster
			if target != "visible" {
				wantFocus = "我的追番"
			}
			if s.Page != "following" || !tt.Focused(wantFocus) {
				t.Fatalf("return from the library did not focus %q for %s poster", wantFocus, target)
			}
			if s.FollowScroll.Y != offset {
				t.Fatalf("focus moved the grid scroll position from %.1f to %.1f", offset, s.FollowScroll.Y)
			}
		})
	}
}

func TestLibraryRowPlaysOnlyCompletedEpisodes(t *testing.T) {
	s := uiFixture(t, "episodes")
	s.LibraryID = s.Subscriptions[0].ID
	s.Downloads[2].Episode = "03"
	s.Engine = &playTestEngine{files: []string{filepath.Join(s.Root, "03.mkv")}}
	updates := make(chan func(), 8)
	s.Update = func(fn func()) { updates <- fn }
	played := 0
	s.PlayFile = func(string) error { played++; return nil }
	tt := newTestUI(t, s.view, 1320, 860)
	clickRow := func(label string) {
		b := requireLayoutBound(t, tt, label, 1320, 860)
		tt.ClickAt(b.X+b.W/2, b.Y+b.H/2)
		finishSubmission(t, s, updates)
		tt.Frame()
	}
	clickRow("第 1 集")
	uiClick(t, tt, "剧集操作 "+s.Downloads[2].ID)
	finishSubmission(t, s, updates)
	if played != 0 || !tt.HasText("查看文件") {
		t.Fatal("an incomplete row or the management button started playback")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Advance(300 * time.Millisecond)
	clickRow("第 3 集")
	if played != 1 {
		t.Fatalf("clicking a completed episode title launched %d players", played)
	}
}

func TestLibraryBatchActionLivesInMenu(t *testing.T) {
	s := uiFixture(t, "episodes")
	s.LibraryID = s.Subscriptions[0].ID
	tt := newTestUI(t, s.view, 1320, 860)
	if tt.HasText(watchText.markAllWatched) {
		t.Fatal("batch mark still sits next to playback")
	}
	uiClick(t, tt, "更多操作")
	uiClick(t, tt, watchText.markAllWatched)
	uiRequireText(t, tt, watchText.caughtUp, "撤销")
}

func TestUIEpisodeLibraryListsAndPlaysEpisodes(t *testing.T) {
	s := uiFixture(t, "episodes")
	s.LibraryID = s.Subscriptions[0].ID
	s.Downloads[0].Episode = "02"
	s.Downloads[2].Episode = "05"
	s.Downloads[1].Failed = true
	s.Downloads[1].Error = "连接超时，请重试"
	played := make(chan string, 1)
	engine := &playTestEngine{files: []string{filepath.Join(s.Root, "星海旅记", "episode.mkv")}}
	s.Engine = engine
	s.PlayFile = func(path string) error { played <- path; return nil }
	updates := make(chan func(), 4)
	s.Update = func(fn func()) { updates <- fn }
	tt := newTestUI(t, s.view, 1320, 860)
	uiRequireText(t, tt, "第 2 集", "第 5 集", "已完成", "失败")
	if tt.HasText(s.Downloads[2].Title) {
		t.Fatal("a uniquely identified completed episode repeats its original title")
	}
	if tt.HasText("播放 " + s.Downloads[1].ID) {
		t.Fatal("a failed download offers play")
	}
	episode02, ok := tt.Find("第 2 集")
	if !ok {
		t.Fatal("missing the 第 2 集 row")
	}
	episode05, ok := tt.Find("第 5 集")
	if !ok {
		t.Fatal("missing the 第 5 集 row")
	}
	if episode05.Y < episode02.Y {
		t.Fatalf("episodes are not ordered by number: 02 at %.0f, 05 at %.0f", episode02.Y, episode05.Y)
	}

	uiClick(t, tt, "播放 "+s.Downloads[2].ID)
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	var path string
	opened := false
	for !opened {
		select {
		case path = <-played:
			opened = true
		case fn := <-updates:
			fn()
		case <-deadline.C:
			t.Fatal("the episode library play button did not open a file")
		}
	}
	if path != filepath.Join(s.Root, "星海旅记", "episode.mkv") {
		t.Fatalf("played %q, want the downloaded episode", path)
	}
}

func TestUIEpisodeLibraryEmptyOffersTheResourceView(t *testing.T) {
	s := uiFixture(t, "episodes")
	s.LibraryID = s.Subscriptions[0].ID
	s.Downloads = nil
	tt := newTestUI(t, s.view, 1320, 860)
	uiRequireText(t, tt, "还没有下载完成的剧集")
	uiClick(t, tt, "查看资源")
	if s.Page != "detail" || !s.ViewResources || !s.Backfill {
		t.Fatalf("empty library state: page=%q view=%v backfill=%v", s.Page, s.ViewResources, s.Backfill)
	}
}

func TestUIEpisodeLibraryKeepsPlaybackBesideEpisodeDetails(t *testing.T) {
	for _, viewport := range []struct {
		name          string
		width, height int
	}{
		{"normal", 1320, 860},
		{"minimum-width", 1040, 860},
		{"minimum-height", 1320, 720},
		{"minimum-window", 1040, 720},
	} {
		for _, appearance := range []string{appearanceLight, appearanceDark} {
			t.Run(viewport.name+"/"+appearance, func(t *testing.T) {
				s := uiFixture(t, "episodes")
				s.LibraryID = s.Subscriptions[0].ID
				s.Appearance = appearance
				episode := s.Downloads[2]
				episode.Episode = "05"
				s.Downloads = []Download{episode}
				tester := ui.NewTester(s.view, viewport.width, viewport.height)
				for _, scale := range []float32{1, 2} {
					tester.SetPreferences(ui.Preferences{TextScale: scale, ReduceMotion: true})
					label, labelFound := tester.Find("第 5 集")
					status, statusFound := tester.Find(watchText.unwatchedTag)
					play, playFound := tester.Find("播放 " + episode.ID)
					if !labelFound || !statusFound || !playFound || tester.HasText(episode.Title) {
						t.Fatalf("text scale %.1f: missing episode details or playback", scale)
					}
					if play.X <= label.X || play.Y >= status.Y+status.H || play.Y+play.H <= label.Y {
						t.Errorf("text scale %.1f: playback is detached from the episode details: episode=%+v status=%+v play=%+v", scale, label, status, play)
					}
					if play.H < 40 || play.X+play.W > float32(viewport.width) || play.Y+play.H > float32(viewport.height) {
						t.Errorf("text scale %.1f: playback target is too small or outside the window: %+v", scale, play)
					}
				}
			})
		}
	}
}

func TestUIEpisodeLibraryPlayButtonsStayConsistentAtRestAndElevateOnHover(t *testing.T) {
	for _, appearance := range []string{appearanceLight, appearanceDark} {
		t.Run(appearance, func(t *testing.T) {
			s := uiFixture(t, "episodes")
			s.LibraryID = s.Subscriptions[0].ID
			s.Appearance = appearance
			s.ReduceEffects = true
			folder := s.Downloads[0].Folder
			ep2File := filepath.Join(folder, "ep02.mkv")
			s.Engine = &playTestEngine{files: []string{ep2File}}
			openedFolder := ""
			s.OpenFolder = func(path string) { openedFolder = path }
			revealedFile := ""
			s.RevealFile = func(path string) { revealedFile = path }
			updates := make(chan func(), 4)
			s.Update = func(fn func()) { updates <- fn }
			s.Downloads = []Download{
				{ID: "ep-01", AnimeID: s.AnimeID, Episode: "01", Title: "[回归测试组甲] 星海旅记 - 01 [1080p][简日内嵌].mkv", Folder: folder, MB: 420, Progress: 1},
				{ID: "ep-02", AnimeID: s.AnimeID, Episode: "02", Title: "[回归测试组甲] 星海旅记 - 02 [1080p][简日内嵌].mkv", Folder: folder, MB: 428, Progress: 1},
				{ID: "ep-03", AnimeID: s.AnimeID, Episode: "03", Title: "[回归测试组甲] 星海旅记 - 03 [1080p][简日内嵌].mkv", Folder: folder, MB: 415, Progress: 1},
				{ID: "ep-04", AnimeID: s.AnimeID, Episode: "04", Title: "[回归测试组甲] 星海旅记 - 04 [1080p][简日内嵌].mkv", Folder: folder, MB: 432, Progress: 1},
			}
			pal := lightPalette
			if appearance == appearanceDark {
				pal = darkPalette
			}
			tt := newTestUIWith(t, s.view, 1320, 860, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
			tt.Advance(200 * time.Millisecond)

			// Hero offers a single direct 打开文件夹 action, while episode rows keep only 管理 + 播放.
			heroFolder := requireLayoutBound(t, tt, "打开文件夹", 1320, 860)
			if heroFolder.W <= 70 {
				t.Fatalf("hero folder action looks icon-only (width=%.1f), want labeled button", heroFolder.W)
			}
			if _, ok := tt.Find("打开文件夹 ep-02"); ok {
				t.Fatal("episode row must not repeat per-row 打开文件夹 button; folder access belongs in hero and 管理 menu")
			}

			play1 := requireLayoutBound(t, tt, "播放 ep-01", 1320, 860)
			play2 := requireLayoutBound(t, tt, "播放 ep-02", 1320, 860)
			if play1.W != play2.W || play1.H != play2.H {
				t.Fatalf("resting play buttons have mismatched sizes: ep1=%+v ep2=%+v", play1, play2)
			}
			if play1.X != play2.X {
				t.Fatalf("resting play buttons are not aligned: ep1.X=%.1f ep2.X=%.1f", play1.X, play2.X)
			}

			sampleFill := func(frame *ui.Tester, rect ui.Rect) color.NRGBA {
				img := frame.Image()
				return color.NRGBAModel.Convert(img.At(int(rect.X+6), int(rect.Y+6))).(color.NRGBA)
			}
			wantWash := color.NRGBA{R: pal.accentWash.R, G: pal.accentWash.G, B: pal.accentWash.B, A: 255}
			wantAccent := color.NRGBA{R: pal.accent.R, G: pal.accent.G, B: pal.accent.B, A: 255}
			fill1Rest := sampleFill(tt, play1)
			fill2Rest := sampleFill(tt, play2)
			if fill1Rest != fill2Rest || fill1Rest != wantWash {
				t.Fatalf("resting play button fills differ or do not use unified accentWash: ep1=%v ep2=%v want=%v", fill1Rest, fill2Rest, wantWash)
			}

			// Hover row 2's title: 管理 reveals cleanly with matching height,
			// while the play button stays consistent instead of flashing black on row pass.
			title2 := requireLayoutBound(t, tt, "第 2 集", 1320, 860)
			tt.Move(title2.X+24, title2.Y+title2.H/2)
			tt.Advance(250 * time.Millisecond)

			if got := sampleFill(tt, play2); got != wantWash {
				t.Fatalf("row-title hover unexpectedly changed play button fill=%v, want unified %v", got, wantWash)
			}
			if got := sampleFill(tt, play1); got != wantWash {
				t.Fatalf("unhovered row play button changed to %v, want %v", got, wantWash)
			}

			manage2 := requireLayoutBound(t, tt, "剧集操作 ep-02", 1320, 860)
			if !slices.Contains(tt.Texts(), "管理") {
				t.Fatalf("hovered row must display clear 管理 label; texts=%q", tt.Texts())
			}
			if slices.Contains(tt.Texts(), "更多") {
				t.Fatalf("episode row still renders vague 更多 label; texts=%q", tt.Texts())
			}
			if manage2.H != play2.H {
				t.Fatalf("row action heights do not match: manage=%.1f play=%.1f", manage2.H, play2.H)
			}
			centerY := func(r ui.Rect) float32 { return r.Y + r.H/2 }
			if dy := centerY(manage2) - centerY(play2); dy < -1 || dy > 1 {
				t.Fatalf("manage button not vertically centered with play: manage=%+v play=%+v", manage2, play2)
			}

			// Hovering the play button directly elevates it to primary accent.
			tt.Move(play2.X+play2.W/2, play2.Y+play2.H/2)
			tt.Advance(250 * time.Millisecond)
			if got := sampleFill(tt, play2); got != wantAccent {
				t.Fatalf("hovered play button fill=%v, want primary accent %v", got, wantAccent)
			}

			if output := os.Getenv("DIPPER_VISUAL_EVIDENCE"); output != "" {
				if err := os.MkdirAll(output, 0755); err != nil {
					t.Fatal(err)
				}
				if err := writeUIScreen(filepath.Join(output, fmt.Sprintf("episode-hover-%s.png", appearance)), tt); err != nil {
					t.Fatal(err)
				}
			}

			// Clicking hero 打开文件夹 opens the series folder.
			uiClick(t, tt, "打开文件夹")
			if openedFolder != s.Subscriptions[0].Folder {
				t.Fatalf("hero folder button opened %q, want %q", openedFolder, s.Subscriptions[0].Folder)
			}

			// Opening 管理 menu shows 在文件夹中显示 and reveals that exact episode file,
			// and moving the pointer away never leaves play stuck accented.
			uiClick(t, tt, "剧集操作 ep-02")
			tt.Advance(250 * time.Millisecond)
			if output := os.Getenv("DIPPER_VISUAL_EVIDENCE"); output != "" {
				if err := writeUIScreen(filepath.Join(output, fmt.Sprintf("episode-menu-%s.png", appearance)), tt); err != nil {
					t.Fatal(err)
				}
			}
			uiClick(t, tt, "在文件夹中显示")
			select {
			case fn := <-updates:
				fn()
			case <-time.After(5 * time.Second):
				t.Fatal("reveal episode file did not finish")
			}
			if revealedFile != ep2File {
				t.Fatalf("在文件夹中显示 revealed %q, want %q", revealedFile, ep2File)
			}
			tt.Move(80, 400)
			tt.Advance(300 * time.Millisecond)
			if got := sampleFill(tt, play2); got != wantWash {
				t.Fatalf("play button stayed stuck after using 管理 menu and leaving: fill=%v, want %v", got, wantWash)
			}
		})
	}
}

func TestUIEpisodeLibraryRevealFallsBackToFolder(t *testing.T) {
	s := uiFixture(t, "episodes")
	s.LibraryID = s.Subscriptions[0].ID
	s.Engine = &playTestEngine{files: nil}
	openedFolder := ""
	s.OpenFolder = func(path string) { openedFolder = path }
	revealed := ""
	s.RevealFile = func(path string) { revealed = path }
	updates := make(chan func(), 4)
	s.Update = func(fn func()) { updates <- fn }
	tt := newTestUI(t, s.view, 1320, 860)
	download := s.Downloads[2]

	uiClick(t, tt, "剧集操作 "+download.ID)
	uiClick(t, tt, "在文件夹中显示")
	select {
	case fn := <-updates:
		fn()
	case <-time.After(5 * time.Second):
		t.Fatal("reveal fallback did not finish")
	}
	if revealed != "" {
		t.Fatalf("unexpected RevealFile(%q) when engine returned no files", revealed)
	}
	if openedFolder != download.Folder {
		t.Fatalf("reveal fallback opened %q, want %q", openedFolder, download.Folder)
	}
}

func TestUILibraryCoverFlightPreservesLoadingPlaceholder(t *testing.T) {
	s := uiFixture(t, "following")
	s.ReduceEffects = false
	anime := s.Catalog[0]
	anime.Cover = "pending-loading-cover.jpg"
	s.KnownAnime[anime.ID] = anime
	s.Subscriptions = []Subscription{{ID: "pending-sub", AnimeID: anime.ID, GroupName: "加载中字幕组"}}

	tt := newTestUI(t, s.view, 1320, 860)
	saved := s.libraryCover.painted["pending-sub"].placeholder
	if saved.bitmap == nil {
		t.Fatal("loading cover did not retain its departure placeholder")
	}
	if px := saved.pixels; px.X != 0 || px.Y != 0 {
		t.Fatalf("retained placeholder kept non-zero source origin: %+v", px)
	}
	if err := tt.Click("打开追番 加载中字幕组"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(60 * time.Millisecond)
	flight := s.libraryCover.flight
	if flight == nil || flight.from.placeholder.bitmap == nil {
		t.Fatal("loading cover flight did not retain its departure placeholder")
	}
	box := s.libraryCover.shown.box
	if box.W <= 0 || box.H <= 0 {
		t.Fatalf("flying cover frame was not painted: %+v", box)
	}
	center := ui.Rect{X: box.X + (box.W-28)/2, Y: box.Y + (box.H-28)/2, W: 28, H: 28}
	img := tt.Image()
	bg := img.RGBAAt(int(box.X+6), int(box.Y+6))
	abs := func(v int) int {
		if v < 0 {
			return -v
		}
		return v
	}
	glyphPixels := 0
	for y := int(center.Y); y < int(center.Y+center.H); y++ {
		for x := int(center.X); x < int(center.X+center.W); x++ {
			c := img.RGBAAt(x, y)
			if abs(int(c.R)-int(bg.R))+abs(int(c.G)-int(bg.G))+abs(int(c.B)-int(bg.B)) > 20 {
				glyphPixels++
			}
		}
	}
	if glyphPixels < 15 {
		t.Fatalf("loading placeholder glyph disappeared during cover flight: only %d ink pixels in %+v (bg=%v)", glyphPixels, center, bg)
	}
}
