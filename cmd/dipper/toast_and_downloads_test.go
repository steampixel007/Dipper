package main

import (
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestUIGlobalToastVisibleAcrossPagesWithoutShiftingLayout(t *testing.T) {
	t.Run("notice_renders_on_every_page_and_survives_navigation", func(t *testing.T) {
		s := uiFixture(t, "settings")
		s.Notice = "已切换线路，现有追番不受影响。"
		tt := newTestUIWith(t, s.view, 1320, 860, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})

		for _, page := range []string{"settings", "downloads", "episodes", "browse"} {
			s.Page = page
			if page == "episodes" {
				s.LibraryID = s.Subscriptions[0].ID
			}
			tt.Frame()
			rect := requireLayoutBound(t, tt, s.Notice, 1320, 860)
			if rect.W <= 0 || rect.H <= 0 {
				t.Fatalf("page %s: notice toast has empty bounds %+v", page, rect)
			}
		}

		// Navigating through the sidebar preserves active notice feedback.
		s.Page = "settings"
		tt.Frame()
		if output := os.Getenv("DIPPER_VISUAL_EVIDENCE"); output != "" {
			for _, appearance := range []string{appearanceLight, appearanceDark} {
				es := uiFixture(t, "settings")
				es.Appearance = appearance
				es.PickFolder = func() {}
				es.Notice = s.Notice
				et := newTestUIWith(t, es.view, 1320, 860, ui.TesterOptions{
					Dark:        appearance == appearanceDark,
					Preferences: ui.Preferences{ReduceMotion: true},
				})
				et.Advance(300 * time.Millisecond)
				if err := os.MkdirAll(output, 0755); err != nil {
					t.Fatal(err)
				}
				if err := writeUIScreen(filepath.Join(output, "settings-toast-"+appearance+".png"), et); err != nil {
					t.Fatal(err)
				}
			}
		}
		uiClick(t, tt, "下载")
		if s.Page != "downloads" {
			t.Fatalf("sidebar click opened %q, want downloads", s.Page)
		}
		uiRequireText(t, tt, s.Notice)
	})

	t.Run("notice_clears_detail_submission_footer", func(t *testing.T) {
		s := uiFixture(t, "detail")
		s.Subscriptions, s.Downloads = nil, nil
		s.setupVersions()
		s.Notice = "已加载 3 条历史资源"
		tt := newTestUIWith(t, s.view, 1320, 860, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})

		toastRect := requireLayoutBound(t, tt, s.Notice, 1320, 860)
		ctaRect := requireLayoutBound(t, tt, "下载并追番", 1320, 860)
		if rectsOverlap(toastRect, ctaRect) {
			t.Fatalf("notice toast %+v overlaps detail primary CTA %+v", toastRect, ctaRect)
		}
	})

	t.Run("undo_toast_does_not_shift_episode_list_and_reverts_watch_state", func(t *testing.T) {
		s := uiFixture(t, "episodes")
		s.LibraryID = s.Subscriptions[0].ID
		s.Downloads[0].Progress = 1
		tt := newTestUIWith(t, s.view, 1320, 860, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})

		playBefore := requireLayoutBound(t, tt, "播放 "+s.Downloads[0].ID, 1320, 860)
		s.undoNotice = "已标记第 1 集为已看"
		undone := false
		s.undoAction = func() {
			undone = true
			s.undoAction, s.undoNotice = nil, ""
		}
		tt.Frame()
		requireLayoutBound(t, tt, s.undoNotice, 1320, 860)
		playAfter := requireLayoutBound(t, tt, "播放 "+s.Downloads[0].ID, 1320, 860)
		if math.Abs(float64(playAfter.Y-playBefore.Y)) > 1 {
			t.Fatalf("floating undo toast shifted episode list Y: before=%.1f after=%.1f", playBefore.Y, playAfter.Y)
		}
		uiClick(t, tt, "撤销")
		if !undone || s.undoNotice != "" {
			t.Fatalf("undo toast action did not run cleanly: undone=%v notice=%q", undone, s.undoNotice)
		}
	})
}

func TestTransferTargetsMatchLibraryHeight(t *testing.T) {
	for _, tc := range []struct {
		label    string
		progress float64
		paused   bool
		failed   bool
	}{
		{label: "继续", progress: .43, paused: true},
		{label: "暂停", progress: .43},
		{label: "停止分享", progress: 1},
		{label: "重试", failed: true},
	} {
		// Keep the target fully visible regardless of platform font metrics.
		s := uiFixture(t, "downloads")
		s.Downloads = s.Downloads[:1]
		d := &s.Downloads[0]
		d.Progress, d.Paused, d.Failed = tc.progress, tc.paused, tc.failed
		tt := newTestUI(t, s.view, 1040, 720)
		button, ok := tt.AccessByRole(ui.RoleButton, tc.label)
		if !ok {
			t.Fatalf("missing transfer button %q", tc.label)
		}
		// MyGo subtracts float32 screen coordinates to get the visual height.
		const tolerance = 0.001
		if button.Bounds.H < 44-tolerance {
			t.Errorf("%s has a %.6f DIP target, want at least 44", tc.label, button.Bounds.H)
		}
	}
}

func TestUIDownloadsHierarchyAndAlwaysVisibleTransferActions(t *testing.T) {
	t.Run("episode_and_version_lead_above_single_line_raw_title", func(t *testing.T) {
		for _, appearance := range []string{appearanceLight, appearanceDark} {
			t.Run(appearance, func(t *testing.T) {
				s := uiFixture(t, "downloads")
				s.Appearance = appearance
				s.ReduceEffects = false
				tt := newTestUIWith(t, s.view, 1320, 860, ui.TesterOptions{Dark: appearance == appearanceDark})
				tt.Advance(220 * time.Millisecond)

				epRect := requireLayoutBound(t, tt, "第 1 集", 1320, 860)
				verRect := requireLayoutBound(t, tt, "1080p · 简体中文、日文 · 内嵌 · HEVC · MKV", 1320, 860)
				rawRect := requireLayoutBound(t, tt, s.Downloads[0].Title, 1320, 860)
				if !(epRect.Y < rawRect.Y && verRect.Y < rawRect.Y) {
					t.Fatalf("expected episode/version headline above raw title: ep=%+v ver=%+v raw=%+v", epRect, verRect, rawRect)
				}
				if rawRect.H > float32(textMeta)*2 {
					t.Fatalf("expected raw filename subline to stay single-line, got height=%.1f (%+v)", rawRect.H, rawRect)
				}

				bg := lightPalette.canvas
				if appearance == appearanceDark {
					bg = darkPalette.canvas
				}
				// High-frequency transfer actions must be visibly painted at rest without hovering.
				pauseRect := requireLayoutBound(t, tt, "暂停", 1320, 860)
				stopSeedRect := requireLayoutBound(t, tt, "停止分享", 1320, 860)
				if px := countNonBackgroundPixels(tt.Image(), pauseRect, bg); px < 20 {
					t.Fatalf("%s downloading row pause button hidden at rest: %d non-bg pixels", appearance, px)
				}
				if px := countNonBackgroundPixels(tt.Image(), stopSeedRect, bg); px < 20 {
					t.Fatalf("%s sharing row stop-seed button hidden at rest: %d non-bg pixels", appearance, px)
				}

				// Secondary actions stay hidden at rest until hover/focus/scroll.
				delRect := requireLayoutBound(t, tt, "删除", 1320, 860)
				if px := countNonBackgroundPixels(tt.Image(), delRect, bg); px != 0 {
					t.Fatalf("%s secondary delete button unexpectedly visible at rest: %d non-bg pixels", appearance, px)
				}
			})
		}
	})

	t.Run("paused_task_resume_visible_at_rest_and_large_text_stays_within_bounds", func(t *testing.T) {
		s := uiFixture(t, "downloads")
		s.Downloads[0].Paused = true
		s.Downloads[0].DownSpeed = 0
		s.ReduceEffects = false
		tt := newTestUIWith(t, s.view, 1040, 720, ui.TesterOptions{Preferences: ui.Preferences{TextScale: 2, ReduceMotion: true}})
		tt.Advance(220 * time.Millisecond)

		tt.Scroll(700, 540, 0, 360)
		tt.Advance(220 * time.Millisecond)
		resumeRect := requireLayoutBound(t, tt, "继续", 1040, 720)
		if px := countNonBackgroundPixels(tt.Image(), resumeRect, lightPalette.canvas); px < 20 {
			t.Fatalf("paused row resume button hidden at rest under 200%% text: %d non-bg pixels", px)
		}
		if epRect, ok := tt.Find("第 1 集"); ok && epRect.W > 0 && epRect.H > 0 && rectsOverlap(epRect, resumeRect) {
			t.Fatalf("episode title %+v overlaps resume action %+v at 200%% text", epRect, resumeRect)
		}
		if output := os.Getenv("DIPPER_VISUAL_EVIDENCE"); output != "" {
			if err := os.MkdirAll(output, 0755); err != nil {
				t.Fatal(err)
			}
			if err := writeUIScreen(filepath.Join(output, "downloads-large-text.png"), tt); err != nil {
				t.Fatal(err)
			}
		}
	})
}

func rectsOverlap(a, b ui.Rect) bool {
	return a.X < b.X+b.W && a.X+a.W > b.X && a.Y < b.Y+b.H && a.Y+a.H > b.Y
}
