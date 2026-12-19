package main

import (
	"image"
	"image/color"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestUIEpisodeLibraryMenusShareStyle(t *testing.T) {
	for _, appearance := range []string{appearanceLight, appearanceDark} {
		for _, size := range []struct {
			name          string
			width, height int
			scale         float32
		}{
			{"default", 1320, 860, 1},
			{"narrow", 1040, 720, 1},
			{"large_text", 1040, 720, 2},
		} {
			t.Run(appearance+"/"+size.name, func(t *testing.T) {
				state := uiFixture(t, "episodes")
				state.LibraryID = state.Subscriptions[0].ID
				state.Appearance = appearance
				tester := newTestUIWith(t, state.view, size.width, size.height, ui.TesterOptions{
					Dark:        appearance == appearanceDark,
					Preferences: ui.Preferences{TextScale: size.scale, ReduceMotion: true},
				})
				palette := lightPalette
				if appearance == appearanceDark {
					palette = darkPalette
				}
				var libraryRow ui.Rect
				for _, menu := range []struct {
					name, trigger, first, danger string
				}{
					{"library", "更多操作", "查看资源", "取消追番"},
					{"episode", "剧集操作 " + state.Downloads[2].ID, watchText.markWatched, "删除或重新下载"},
				} {
					uiScrollTo(t, tester, menu.trigger)
					uiClick(t, tester, menu.trigger)
					width, height := float32(size.width), float32(size.height)
					row := requireLayoutBound(t, tester, menu.first, width, height)
					danger := requireLayoutBound(t, tester, menu.danger, width, height)
					if libraryRow.W == 0 {
						libraryRow = row
					} else if row.W != libraryRow.W || row.H != libraryRow.H {
						t.Errorf("episode menu item is %.0f×%.0f, library menu item is %.0f×%.0f", row.W, row.H, libraryRow.W, libraryRow.H)
					}
					tester.Key(0, ui.KeyDown)
					tester.Advance(300 * time.Millisecond)
					fill := ui.Rect{X: row.X + row.W - 20, Y: row.Y + row.H/2 - 4, W: 8, H: 8}
					if count := countColorNearPixels(tester.Image(), fill, palette.chrome, 4); count < 50 {
						t.Errorf("%s menu item lacks the shared keyboard highlight: %d matching pixels", menu.name, count)
					}
					if count := countColorNearPixels(tester.Image(), row, palette.ink, 32); count < 12 {
						t.Errorf("%s menu highlight lacks readable text: %d matching pixels", menu.name, count)
					}
					if output := os.Getenv("DIPPER_VISUAL_EVIDENCE"); output != "" {
						if err := os.MkdirAll(output, 0755); err != nil {
							t.Fatal(err)
						}
						if err := writeUIScreen(filepath.Join(output, menu.name+"-menu-"+appearance+"-"+size.name+".png"), tester); err != nil {
							t.Fatal(err)
						}
					}
					tester.Move(danger.X+danger.W/2, danger.Y+danger.H/2)
					tester.Advance(300 * time.Millisecond)
					if count := countColorNearPixels(tester.Image(), danger, palette.errorInk, 32); count < 12 {
						t.Errorf("%s menu loses its danger text color on hover: %d matching pixels", menu.name, count)
					}
					tester.Key(0, ui.KeyEscape)
				}
			})
		}
	}
}

func TestUISidebarUsesSharedSelectionWash(t *testing.T) {
	for _, appearance := range []string{appearanceLight, appearanceDark} {
		t.Run(appearance, func(t *testing.T) {
			state := uiFixture(t, "browse")
			state.Appearance = appearance
			tester := newTestUIWith(t, state.view, 1040, 720, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
			tester.Move(500, 80)
			palette := lightPalette
			if appearance == appearanceDark {
				palette = darkPalette
			}
			frame := tester.Image()
			for _, sample := range []struct {
				label string
				fill  ui.Color
			}{
				{"浏览番剧", palette.accentWash},
				{"我的追番", palette.chrome},
			} {
				item, ok := tester.AccessByRole(ui.RoleTreeItem, sample.label)
				if !ok {
					t.Fatalf("missing sidebar item %q", sample.label)
				}
				pixel := color.NRGBAModel.Convert(frame.At(int(item.Bounds.X+item.Bounds.W*.8), int(item.Bounds.Y+item.Bounds.H/2))).(color.NRGBA)
				want := color.NRGBA{R: sample.fill.R, G: sample.fill.G, B: sample.fill.B, A: 255}
				if pixel != want {
					t.Errorf("%s fill=%v, want %v", sample.label, pixel, want)
				}
			}
		})
	}
}

func TestUISidebarArrowNavigation(t *testing.T) {
	state := uiFixture(t, "detail")
	tester := newTestUI(t, state.view, 1040, 720)
	browse, ok := tester.Access("浏览番剧")
	if !ok || !browse.Selected {
		t.Fatalf("detail page does not select browse in the sidebar: %+v", browse)
	}
	tester.Key(0, ui.KeyTab)
	tester.Key(0, ui.KeyDown)
	following, ok := tester.AccessByRole(ui.RoleTreeItem, "我的追番")
	if !ok || !following.Selected || !following.Focused || state.Page != "following" {
		t.Fatalf("Down did not select and open following: page=%q, item=%+v", state.Page, following)
	}
	tester.Key(0, ui.KeyEnd)
	if state.Page != "settings" {
		t.Fatalf("End opened %q, want settings", state.Page)
	}
	tester.Key(0, ui.KeyHome)
	if state.Page != "browse" {
		t.Fatalf("Home opened %q, want browse", state.Page)
	}
}

func TestUISidebarUsesAppBadge(t *testing.T) {
	for _, appearance := range []string{appearanceLight, appearanceDark} {
		t.Run(appearance, func(t *testing.T) {
			state := uiFixture(t, "browse")
			state.Appearance = appearance
			tester := newTestUIWith(t, state.view, 1040, 720, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
			pixel := color.NRGBAModel.Convert(tester.Image().At(30, 30)).(color.NRGBA)
			want := color.NRGBA{R: lightPalette.sunken.R, G: lightPalette.sunken.G, B: lightPalette.sunken.B, A: 255}
			if pixel != want {
				t.Errorf("sidebar badge fill=%v, want %v from the app icon", pixel, want)
			}
		})
	}
}

func TestUIChromeStaysNeutralAcrossThemes(t *testing.T) {
	for _, appearance := range []string{appearanceLight, appearanceDark} {
		t.Run(appearance, func(t *testing.T) {
			state := uiFixture(t, "browse")
			state.Appearance = appearance
			tester := newTestUIWith(t, state.view, 1040, 720, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
			frame := tester.Image()
			for _, point := range []image.Point{
				image.Pt(8, 80), image.Pt(8, 400), image.Pt(8, 680),
				image.Pt(1032, 8), image.Pt(int(sidebarWidth)+16, 680),
			} {
				red, green, blue, _ := frame.At(point.X, point.Y).RGBA()
				if spread := max(red, green, blue) - min(red, green, blue); spread > 14*257 {
					t.Errorf("chrome at %v carries a color cast: rgb=(%d,%d,%d), want neutral surroundings for artwork", point, red/257, green/257, blue/257)
				}
				if red < green || green < blue {
					t.Errorf("chrome at %v has a cold tint: rgb=(%d,%d,%d), want warm neutrals", point, red/257, green/257, blue/257)
				}
			}
		})
	}
}

func TestUISidebarCountSharesRowAndLargeTextRemainsReachable(t *testing.T) {
	for _, scale := range []float32{1, 2} {
		state := uiFixture(t, "browse")
		state.Subscriptions[1].CheckFailed = false
		state.Downloads[1].Failed = true
		state.Downloads[1].Error = "连接超时，请重试"
		tester := newTestUIWith(t, func(c *ui.Context) {
			installTheme(c, false)
			state.sidebar(c, state.watchSummaries().totalUnwatchedEpisodes(state.Subscriptions))
		}, 1040, 720, ui.TesterOptions{Preferences: ui.Preferences{TextScale: scale, ReduceMotion: true}})
		download := requireLayoutBound(t, tester, "下载", sidebarWidth, 720)
		failure := requireLayoutBound(t, tester, "1 失败", sidebarWidth, 720)
		if scale == 1 {
			if delta := (download.Y + download.H/2) - (failure.Y + failure.H/2); delta < -2 || delta > 2 {
				t.Errorf("navigation count consumes a second row at normal text size: download=%+v failure=%+v", download, failure)
			}
		}
		tester.ClickAt(download.X+download.W/2, download.Y+download.H/2)
		if state.Page != "downloads" {
			t.Errorf("navigation at text scale %v did not open downloads: page=%s", scale, state.Page)
		}
	}
}

func TestUIDarkPrimaryButtonUsesWarmIvoryMonochromeAccent(t *testing.T) {
	state := uiFixture(t, "episodes")
	state.LibraryID = state.Subscriptions[0].ID
	state.Appearance = appearanceDark
	tester := newTestUIWith(t, state.view, 1320, 860, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})

	playBounds := requireLayoutBound(t, tester, "播放 "+state.Downloads[2].ID, 1320, 860)
	tester.Move(playBounds.X+playBounds.W/2, playBounds.Y+playBounds.H/2)
	tester.Frame()

	frame := tester.Image()
	sample := color.NRGBAModel.Convert(frame.At(int(playBounds.X+6), int(playBounds.Y+6))).(color.NRGBA)
	want := color.NRGBA{R: darkPalette.accent.R, G: darkPalette.accent.G, B: darkPalette.accent.B, A: 255}
	if sample != want {
		t.Fatalf("dark primary play button fill=%v, want warm ivory accent %v", sample, want)
	}
	if spread := max(int(want.R), max(int(want.G), int(want.B))) - min(int(want.R), min(int(want.G), int(want.B))); spread > 14 {
		t.Fatalf("dark primary button fill %v carries a colored cast, want warm monochrome ivory", want)
	}
	if want.R < want.G || want.G < want.B {
		t.Fatalf("dark primary button fill %v has a cold tint, want warm ivory", want)
	}
	if darkPalette.accentText.R > 40 || darkPalette.accentText.G > 40 || darkPalette.accentText.B > 40 {
		t.Fatalf("dark primary button label color=%v, want dark ink on ivory", darkPalette.accentText)
	}
}

func TestUISidebarUtilitiesLeftAlignWithPrimaryNav(t *testing.T) {
	state := uiFixture(t, "browse")
	tester := newTestUIWith(t, state.view, 1040, 720, ui.TesterOptions{Preferences: ui.Preferences{TextScale: 1, ReduceMotion: true}})

	frame := tester.Image()
	following := requireLayoutBound(t, tester, "我的追番", 1040, 720)
	settings := requireLayoutBound(t, tester, "设置", 1040, 720)
	help := requireLayoutBound(t, tester, "追番小指南", 1040, 720)
	bg := color.NRGBAModel.Convert(color.NRGBA{R: lightPalette.chrome.R, G: lightPalette.chrome.G, B: lightPalette.chrome.B, A: 255}).(color.NRGBA)
	firstInkX := func(bounds ui.Rect) int {
		for x := int(bounds.X) + 4; x < int(bounds.X+bounds.W)-4; x++ {
			for y := int(bounds.Y) + 4; y < int(bounds.Y+bounds.H)-4; y++ {
				px := color.NRGBAModel.Convert(frame.At(x, y)).(color.NRGBA)
				if px != bg {
					return x
				}
			}
		}
		return -1
	}
	navX := firstInkX(following)
	for _, item := range []struct {
		name   string
		bounds ui.Rect
	}{{"设置", settings}, {"追番小指南", help}} {
		gotX := firstInkX(item.bounds)
		if gotX < 0 || gotX-navX < -4 || gotX-navX > 4 {
			t.Errorf("sidebar utility %q content starts at x=%d, want left-aligned with primary nav x=%d", item.name, gotX, navX)
		}
	}
}

func TestUISettingsAppearanceUsesVisualPreviewCards(t *testing.T) {
	state := uiFixture(t, "settings")
	tester := newTestUIWith(t, state.view, 1320, 860, ui.TesterOptions{Preferences: ui.Preferences{TextScale: 1, ReduceMotion: true}})

	for _, label := range []string{appearanceText.light, appearanceText.dark, appearanceText.system} {
		bounds := requireLayoutBound(t, tester, label, 1320, 860)
		if bounds.H < 60 {
			t.Errorf("appearance choice %q height=%.1f, want preview card at least 60 DIP tall", label, bounds.H)
		}
	}
}

func TestUICoverFallbackRendersTransparentlyOnSunken(t *testing.T) {
	for _, tc := range []struct {
		name string
		dark bool
		bg   ui.Color
	}{
		{"light", false, lightPalette.sunken},
		{"dark", true, darkPalette.sunken},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tester := ui.NewTester(func(c *ui.Context) {
				installTheme(c, tc.dark)
				drawCover(c, nil, false, false, 160, 220, coverRadius)
			}, 160, 220)
			tester.SetPreferences(ui.Preferences{ReduceMotion: true})
			frame := tester.Image()
			got := color.NRGBAModel.Convert(frame.At(42, 72)).(color.NRGBA)
			want := color.NRGBA{R: tc.bg.R, G: tc.bg.G, B: tc.bg.B, A: 255}
			if got != want {
				t.Errorf("cover fallback corner inside logo box = %v, want sunken %v", got, want)
			}
		})
	}
}
