package main

import (
	"fmt"
	"image/color"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/steampixel007/Dipper/internal/source"
)

func TestUIVersionSetupAndViewResourcesFooterNeverOccludesLastItem(t *testing.T) {
	t.Run("focused_version_setup", func(t *testing.T) {
		for _, tc := range []struct {
			name          string
			appearance    string
			width, height int
		}{
			{"light_default", appearanceLight, 1320, 860},
			{"dark_default", appearanceDark, 1320, 860},
			{"light_narrow", appearanceLight, 1040, 720},
		} {
			t.Run(tc.name, func(t *testing.T) {
				s := uiFixture(t, "detail")
				s.Appearance = tc.appearance
				s.Subscriptions, s.Downloads = nil, nil
				s.ResourceList = append(s.ResourceList, Resource{
					ID: "render-resource-1v2", Title: "[回归测试组甲] 星海旅记 - 01v2 [1080p][简日内嵌][HEVC].mkv",
					Episode: "01", Published: "2025-04-08 12:00", MB: 492, Tokens: []string{"1080p", "简日内嵌", "HEVC"},
				})
				s.setupVersions()

				tt := newTestUIWith(t, s.view, tc.width, tc.height, ui.TesterOptions{
					Dark:        tc.appearance == appearanceDark,
					Preferences: ui.Preferences{ReduceMotion: true},
				})
				uiRequireText(t, tt, "观看版本", "已播出的 2 集")
				for _, banned := range []string{"1. 观看版本", "2. 已播出的 2 集"} {
					if tt.HasText(banned) {
						t.Fatalf("version setup still renders numbered heading %q", banned)
					}
				}

				// At 1320x860 resting view, the bottom toggle fits cleanly above the footer without clipping.
				if tc.width >= 1320 && tc.height >= 860 {
					restingToggle := requireLayoutBound(t, tt, "自选集数 / 查看明细 (2) ▾", float32(tc.width), float32(tc.height))
					restingCTA := requireLayoutBound(t, tt, "下载并追番", float32(tc.width), float32(tc.height))
					if restingToggle.Y+restingToggle.H > restingCTA.Y-16 {
						t.Fatalf("resting 1320x860 toggle occluded by footer: toggle=%+v footerTop=%.1f", restingToggle, restingCTA.Y-16)
					}
				}

				// Scroll to bottom and verify the last toggle sits completely above the footer bar.
				tt.Scroll(float32(tc.width)*0.6, float32(tc.height)*0.5, 0, 2000)
				tt.Advance(200 * time.Millisecond)

				toggle := requireLayoutBound(t, tt, "自选集数 / 查看明细 (2) ▾", float32(tc.width), float32(tc.height))
				cta := requireLayoutBound(t, tt, "下载并追番", float32(tc.width), float32(tc.height))
				footerTop := cta.Y - 16
				if toggle.Y+toggle.H > footerTop {
					t.Fatalf("bottom disclosure toggle occluded by footer: toggle=%+v footerTop=%.1f (cta=%+v)", toggle, footerTop, cta)
				}

				// Verify the footer sits flat on canvas rather than a floating white card.
				pal := lightPalette
				if tc.appearance == appearanceDark {
					pal = darkPalette
				}
				frame := tt.Image()
				sample := color.NRGBAModel.Convert(frame.At(int(cta.X-24), int(cta.Y+cta.H/2))).(color.NRGBA)
				wantCanvas := color.NRGBA{R: pal.canvas.R, G: pal.canvas.G, B: pal.canvas.B, A: 255}
				if sample != wantCanvas {
					t.Errorf("detail footer background=%v, want flat canvas %v", sample, wantCanvas)
				}

				// Expand episode details, scroll all the way down, and verify last episode row clears footer.
				uiClick(t, tt, "自选集数 / 查看明细 (2) ▾")
				tt.Scroll(float32(tc.width)*0.6, float32(tc.height)*0.5, 0, 4000)
				tt.Advance(200 * time.Millisecond)
				lastRow := requireLayoutBound(t, tt, "第 2 集", float32(tc.width), float32(tc.height))
				cta = requireLayoutBound(t, tt, "下载并追番", float32(tc.width), float32(tc.height))
				if lastRow.Y+lastRow.H > cta.Y-16 {
					t.Fatalf("last expanded episode row occluded by footer: lastRow=%+v footerTop=%.1f", lastRow, cta.Y-16)
				}
			})
		}
	})

	t.Run("view_resources", func(t *testing.T) {
		for _, appearance := range []string{appearanceLight, appearanceDark} {
			t.Run(appearance, func(t *testing.T) {
				s := uiFixture(t, "detail")
				s.Appearance = appearance
				s.EditID = s.Subscriptions[0].ID
				s.Backfill = true
				s.ViewResources = true
				s.DetailReturn = "following"
				s.Rule = cloneRule(s.Subscriptions[0].Rule)
				s.Checked = map[string]bool{}

				tt := newTestUIWith(t, s.view, 1320, 860, ui.TesterOptions{
					Dark:        appearance == appearanceDark,
					Preferences: ui.Preferences{ReduceMotion: true},
				})
				tt.Scroll(780, 430, 0, 4000)
				tt.Advance(200 * time.Millisecond)

				lastTime := requireLayoutBound(t, tt, "2025-04-14 21:30", 1320, 860)
				cta := requireLayoutBound(t, tt, "下载选中资源", 1320, 860)
				footerTop := cta.Y - 16
				if lastTime.Y+lastTime.H > footerTop {
					t.Fatalf("last resource timestamp occluded by footer: lastTime=%+v footerTop=%.1f (cta=%+v)", lastTime, footerTop, cta)
				}
			})
		}
	})
}

func TestUISettingsRowGridWidthAndLargeTextReflow(t *testing.T) {
	for _, appearance := range []string{appearanceLight, appearanceDark} {
		t.Run("default/"+appearance, func(t *testing.T) {
			s := uiFixture(t, "settings")
			s.Appearance = appearance
			s.showAdvancedSettings = true
			tt := newTestUIWith(t, s.view, 1320, 860, ui.TesterOptions{
				Dark:        appearance == appearanceDark,
				Preferences: ui.Preferences{ReduceMotion: true},
			})

			label := requireLayoutBound(t, tt, "下载位置", 1320, 860)
			path := requireLayoutBound(t, tt, s.Root, 1320, 860)
			choose := requireLayoutBound(t, tt, "选择文件夹", 1320, 860)

			// Download path and action button align within the constrained settings column width (<=720 DIP).
			span := (choose.X + choose.W) - label.X
			if span > settingsMaxWidth+2 {
				t.Fatalf("settings download location row span=%.1f exceeds max width %.0f (label=%+v choose=%+v)", span, settingsMaxWidth, label, choose)
			}
			// Label and path stack vertically on the left while the button shares their row vertically.
			if choose.Y+choose.H < label.Y || choose.Y > path.Y+path.H {
				t.Fatalf("choose-folder button not vertically aligned with download location row: label=%+v path=%+v choose=%+v", label, path, choose)
			}
		})
	}

	t.Run("large_text_200_narrow", func(t *testing.T) {
		s := uiFixture(t, "settings")
		s.showAdvancedSettings = true
		tt := newTestUIWith(t, s.view, 1040, 720, ui.TesterOptions{
			Preferences: ui.Preferences{TextScale: 2, ReduceMotion: true},
		})
		for _, target := range []string{"下载位置", "选择文件夹", "播放方式", "保存限额"} {
			uiScrollTo(t, tt, target)
			b := requireLayoutBound(t, tt, target, 1040, 720)
			if b.X < sidebarWidth || b.X+b.W > 1040 {
				t.Fatalf("settings control %q clipped horizontally at 200%% text: %+v", target, b)
			}
		}
	})
}

func TestUIGroupPickerDefaultsToRecommendedPreviewWithoutBlankPlaceholder(t *testing.T) {
	for _, appearance := range []string{appearanceLight, appearanceDark} {
		t.Run(appearance, func(t *testing.T) {
			s := uiFixture(t, "detail")
			s.Appearance = appearance
			s.Subscriptions = nil
			s.Group = -1
			s.ResourceList = nil
			s.Checked = nil
			s.GroupPreviews = [][]source.Resource{
				{
					{ID: "gp-1", Title: "[回归测试组甲] 星海旅记 - 01 [1080p][简日内嵌][HEVC].mkv", Published: "2025-04-07 21:30", Size: 486_000_000},
				},
				nil,
				nil,
				{
					{ID: "gp-d1", Title: "[回归测试组丁] 星海旅记 - 01 [1080p][简繁内封][HEVC].mkv", Published: "2025-04-07 22:00", Size: 512_000_000},
					{ID: "gp-d2", Title: "[回归测试组丁] 星海旅记 - 02 [1080p][简繁内封][HEVC].mkv", Published: "2025-04-14 22:00", Size: 518_000_000},
					{ID: "gp-d3", Title: "[回归测试组丁] 星海旅记 - 03 [1080p][简繁内封][HEVC].mkv", Published: "2025-04-21 22:00", Size: 504_000_000},
				},
			}
			s.precomputeGroupPreviews()

			tt := newTestUIWith(t, s.view, 1320, 860, ui.TesterOptions{
				Dark:        appearance == appearanceDark,
				Preferences: ui.Preferences{ReduceMotion: true},
			})

			if tt.HasText("先选择一个字幕组。") {
				t.Fatal("group picker still renders blank placeholder instead of default group preview")
			}
			if tt.HasText("请先加载字幕组和资源") {
				t.Fatal("group picker footer still claims groups/resources are unloaded when candidates are ready")
			}
			uiRequireText(t, tt, "版本预览", "近期发布", "选择此字幕组", "1080p · 简繁中文")
			if tt.HasText("开启自动追番") {
				t.Fatal("the group picker offered a second primary action")
			}

			// Preview must not mutate active selection state before user confirmation.
			if s.Group != -1 {
				t.Fatalf("default group preview mutated s.Group = %d, want -1", s.Group)
			}

			// Clicking the preview CTA selects the recommended group.
			uiClick(t, tt, "选择此字幕组")
			if s.Group != 3 {
				t.Fatalf("clicking preview CTA selected group %d, want recommended group 3", s.Group)
			}
		})
	}
}

func TestUIFollowingPosterBadgesSplitCornersAndConcentricRadius(t *testing.T) {
	if posterOverlayRadius != coverRadius-posterOverlayInset || int(posterOverlayRadius)%4 != 0 {
		t.Fatalf("posterOverlayRadius=%g is not concentric on 4 DIP grid (coverRadius=%g inset=%g)", posterOverlayRadius, coverRadius, posterOverlayInset)
	}
	for _, tc := range []struct {
		name          string
		appearance    string
		width, height int
		scale         float32
	}{
		{"light_default", appearanceLight, 1320, 860, 1},
		{"dark_default", appearanceDark, 1320, 860, 1},
		{"narrow", appearanceLight, 1040, 720, 1},
		{"large_text_200", appearanceLight, 1040, 720, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := uiFixture(t, "following")
			s.Appearance = tc.appearance
			s.Subscriptions[1].CheckFailed = true
			s.Subscriptions[1].LastError = "RSS 请求超时"
			// Give the failing follow an unwatched completed download too so both badges render on the same poster.
			s.Downloads[2].Watched = false

			tt := newTestUIWith(t, s.view, tc.width, tc.height, ui.TesterOptions{
				Dark:        tc.appearance == appearanceDark,
				Preferences: ui.Preferences{TextScale: tc.scale, ReduceMotion: true},
			})
			if tc.scale > 1 {
				uiScrollTo(t, tt, "检查失败")
			}
			failed := requireLayoutBound(t, tt, "检查失败", float32(tc.width), float32(tc.height))
			unwatched := requireLayoutBound(t, tt, "未看 1 集", float32(tc.width), float32(tc.height))
			if rectsOverlap(failed, unwatched) {
				t.Fatalf("poster status badges overlap: failed=%+v unwatched=%+v", failed, unwatched)
			}
			if tc.scale == 1 {
				// At normal scale, CheckFailed stays top-left while Unwatched moves to top-right (never vertically stacked).
				if unwatched.X <= failed.X+failed.W {
					t.Fatalf("badges stacked vertically instead of splitting corners: failed=%+v unwatched=%+v", failed, unwatched)
				}
				if dy := failed.Y - unwatched.Y; dy < -4 || dy > 4 {
					t.Fatalf("split top-corner badges are not vertically aligned: failed=%+v unwatched=%+v", failed, unwatched)
				}
			}
		})
	}

	pillBounds := func(textRect ui.Rect) ui.Rect {
		// posterGlassPill adds 1px border + 8px horizontal padding + 4px dot + 4px gap on the left,
		// 8px padding + 1px border on the right, and 4px padding + 1px border top and bottom.
		return ui.Rect{
			X: textRect.X - 17,
			Y: textRect.Y - 5,
			W: textRect.W + 26,
			H: textRect.H + 10,
		}
	}

	t.Run("intermediate_scale_125_active_and_unwatched_never_overlap", func(t *testing.T) {
		s := uiFixture(t, "following")
		s.Subscriptions = s.Subscriptions[:1]
		s.Subscriptions[0].Active = true
		s.Subscriptions[0].Progress = 0.99
		base := s.Downloads[2]
		base.Watched = false
		s.Downloads[2] = base
		for ep := 2; ep <= 12; ep++ {
			d := base
			d.ID = fmt.Sprintf("unwatched-ep-%d", ep)
			d.Title = fmt.Sprintf("[回归测试组甲] 星海旅记 - %02d [1080p][简繁内封][HEVC].mkv", ep)
			d.Episode = fmt.Sprintf("%02d", ep)
			d.Watched = false
			s.Downloads = append(s.Downloads, d)
		}

		tt := newTestUIWith(t, s.view, 1200, 860, ui.TesterOptions{
			Preferences: ui.Preferences{TextScale: 1.25, ReduceMotion: true},
		})
		uiScrollTo(t, tt, "下载中 99%")
		active := pillBounds(requireLayoutBound(t, tt, "下载中 99%", 1200, 860))
		unwatched := pillBounds(requireLayoutBound(t, tt, "未看 12 集", 1200, 860))
		if rectsOverlap(active, unwatched) {
			t.Fatalf("active download and unwatched badges overlap at 125%% scale: active=%+v unwatched=%+v", active, unwatched)
		}
	})

	t.Run("intermediate_scale_125_triple_badges_never_overlap", func(t *testing.T) {
		s := uiFixture(t, "following")
		s.Subscriptions = s.Subscriptions[:1]
		s.Subscriptions[0].CheckFailed = true
		s.Subscriptions[0].LastError = "RSS 请求超时"
		s.Subscriptions[0].Active = true
		s.Subscriptions[0].Progress = 0.99
		base := s.Downloads[2]
		base.Watched = false
		s.Downloads[2] = base
		for ep := 2; ep <= 12; ep++ {
			d := base
			d.ID = fmt.Sprintf("triple-unwatched-ep-%d", ep)
			d.Title = fmt.Sprintf("[回归测试组甲] 星海旅记 - %02d [1080p][简繁内封][HEVC].mkv", ep)
			d.Episode = fmt.Sprintf("%02d", ep)
			d.Watched = false
			s.Downloads = append(s.Downloads, d)
		}

		tt := newTestUIWith(t, s.view, 1200, 860, ui.TesterOptions{
			Preferences: ui.Preferences{TextScale: 1.25, ReduceMotion: true},
		})
		uiScrollTo(t, tt, "检查失败")
		failed := pillBounds(requireLayoutBound(t, tt, "检查失败", 1200, 860))
		active := pillBounds(requireLayoutBound(t, tt, "下载中 99%", 1200, 860))
		unwatched := pillBounds(requireLayoutBound(t, tt, "未看 12 集", 1200, 860))
		if rectsOverlap(failed, unwatched) || rectsOverlap(active, unwatched) || rectsOverlap(failed, active) {
			t.Fatalf("triple poster badges overlap at 125%% scale: failed=%+v active=%+v unwatched=%+v", failed, active, unwatched)
		}
	})
}

func TestUITypeScaleRaisesPageTitleAboveSectionHeading(t *testing.T) {
	if textTitle < 24 || textTitle > 26 {
		t.Fatalf("textTitle=%v, want within 24–26 DIP", textTitle)
	}
	if textTitle-textSection < 6 {
		t.Fatalf("textTitle (%v) and textSection (%v) lack clear typographic separation (want >= 6 DIP)", textTitle, textSection)
	}
	if textMeta < 14 || textControl < 14 || textBody < 14 {
		t.Fatalf("body/control floor violated: meta=%v control=%v body=%v", textMeta, textControl, textBody)
	}
	s := uiFixture(t, "settings")
	tt := newTestUIWith(t, s.view, 1320, 860, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	title := requireLayoutBound(t, tt, "设置", 1320, 860)
	sec := requireLayoutBound(t, tt, "外观与动效", 1320, 860)
	if title.H <= sec.H+4 {
		t.Fatalf("rendered page title height %.1f did not separate clearly above section heading %.1f", title.H, sec.H)
	}
}
