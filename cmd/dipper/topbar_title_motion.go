package main

import (
	"time"

	"github.com/egoist/mygo/ui"
)

const settingsTitle = "设置"

type settingsTitleMotion struct {
	progress    float32
	pageOpacity float32
	barOpacity  float32
	fadePage    bool
	fadeScroll  float32
	scroll      float32
	resizeStart float32
	resizeEnd   float32
	reduced     bool
	fadeTime    time.Time
	fade        float32
	fadeGoal    float32

	pageViewport ui.Rect
	pageOrigin   ui.Point
	barColumn    ui.Rect
	barTitle     ui.Rect

	pageFont, barFont          ui.Font
	pageBaseline, barBaseline  float32
	pageInk, mediumInk, barInk []ui.Glyph
}

func (s *State) prepareSettingsTitle(c *ui.Context) {
	m := &s.settingsTitle
	if s.Page != "settings" {
		*m = settingsTitleMotion{}
		return
	}
	y := s.SettingsScroll.Y
	progress := scrollCollapseProgress(y, topbarPageCollapseStart, topbarPageCollapseEnd)
	if progress == 0 || progress == 1 {
		m.resizeStart, m.resizeEnd = 0, 0
	} else if s.windowResized {
		// The resize frame lands on a static title. The next scroll starts
		// there and uses the remaining scroll distance to reach the other end.
		if progress < topbarTitleHandoff {
			m.resizeStart, m.resizeEnd = y, topbarPageCollapseEnd
		} else {
			m.resizeStart, m.resizeEnd = topbarPageCollapseStart, y
		}
	}
	m.progress, m.pageOpacity, m.barOpacity, m.fadePage = 0, 0, 0, false
	reduced := s.reducedMotion(c)
	if !reduced {
		if m.resizeEnd != 0 {
			progress = scrollCollapseProgress(y, m.resizeStart, m.resizeEnd)
		}
		m.progress = progress
		if progress == 0 {
			m.pageOpacity = 1
		} else if progress == 1 {
			m.barOpacity = 1
		}
	} else {
		goal := float32(-1)
		if progress >= topbarTitleHandoff {
			goal = 1
		}
		m.updateFade(c, goal, s.windowResized)
		if m.fade > 0 {
			m.barOpacity = m.fade
		} else if m.fade < 0 && goal > 0 {
			m.fadePage = true
		} else {
			m.pageOpacity = -m.fade
		}
	}
	m.scroll, m.reduced = y, reduced
}

func (m *settingsTitleMotion) updateFade(c *ui.Context, goal float32, resized bool) {
	now := c.Now()
	if resized || !m.reduced {
		m.fade = goal
	} else {
		// A signed opacity lets a reversal retrace the current fade without
		// flashing both titles. Crossing zero changes which position is drawn.
		if goal == m.fadeGoal {
			step := float32(now.Sub(m.fadeTime)) / float32(75*time.Millisecond)
			if m.fade < goal {
				m.fade = min(m.fade+step, goal)
			} else {
				m.fade = max(m.fade-step, goal)
			}
		}
		if goal > 0 && m.fadeGoal < 0 {
			m.fadeScroll = m.scroll
		}
		if m.fade != goal {
			c.AnimationFrame()
		}
	}
	m.fadeTime, m.fadeGoal = now, goal
}

func (m *settingsTitleMotion) measureTopbar(column ui.Element) {
	if m.progress > 0 && m.progress < 1 {
		column.Draw(func(_ *ui.Painter, bounds ui.Rect) { m.barColumn = bounds })
	}
}

func (m *settingsTitleMotion) measurePage(scroller ui.Element, insetX, topPad float32) {
	if m.fadePage || (m.progress > 0 && m.progress < 1) {
		scroller.Draw(func(_ *ui.Painter, bounds ui.Rect) {
			// The title is the first child. Its scrolled bounds can be fully
			// clipped, so measure its unscrolled origin from the viewport.
			m.pageViewport = bounds
			m.pageOrigin = ui.Point{X: bounds.X + insetX, Y: bounds.Y + topPad}
		})
	}
}

func (s *State) settingsPageTitle(c *ui.Context) {
	m := &s.settingsTitle
	title := pageTitle(c, settingsTitle).Opacity(m.pageOpacity)
	title.AccessHidden(m.barOpacity > 0)
}

func (s *State) settingsTopbarTitle(c *ui.Context, color ui.Color) {
	m := &s.settingsTitle
	moving := m.progress > 0 && m.progress < 1
	if m.barOpacity == 0 && !moving {
		return
	}
	title := ui.Text(c.Key("topbar-title-settings"), settingsTitle).SingleLine().
		FontSize(textSize(c, textControl)).FontWeight(500).TextColor(color)
	if moving {
		title.TextColor(ui.Transparent).AccessHidden(true).Draw(func(_ *ui.Painter, bounds ui.Rect) {
			m.barTitle = bounds
		})
	} else {
		title.Opacity(m.barOpacity)
	}
}

func (s *State) paintSettingsTitle(c *ui.Context) {
	m := &s.settingsTitle
	if !m.fadePage && (m.progress <= 0 || m.progress >= 1) {
		return
	}
	pageFont := pageTitleFont(c)
	barFont := ui.Font{Family: c.Theme().Font, Size: textSize(c, textControl), Weight: 500}
	m.shape(pageFont, barFont)
	pal := colors(c)
	ui.Overlay(c, func() {
		ui.Box(c.Key("settings-title-motion")).Absolute().Left(0).Right(0).Top(0).Bottom(0).
			IgnoreInput(true).AccessHidden(true).Draw(func(p *ui.Painter, viewport ui.Rect) {
			if m.fadePage {
				p.Clip(m.pageViewport, 0, func() {
					p.Glyphs(m.pageInk, m.pageOrigin.X, m.pageOrigin.Y-m.fadeScroll+m.pageBaseline, pal.ink.Alpha(-m.fade))
				})
				return
			}
			if m.barColumn.W <= 0 || m.pageViewport.H <= 0 {
				return
			}
			t := m.progress
			x := mixBrowseValue(m.pageOrigin.X, m.barTitle.X, t)
			y := mixBrowseValue(m.pageOrigin.Y-m.scroll+m.pageBaseline, m.barTitle.Y+m.barBaseline, t)
			scale := mixBrowseValue(1, m.barFont.Size/m.pageFont.Size, t)
			glyphs := m.pageInk
			switch {
			case t >= 0.75:
				glyphs = m.barInk
				scale *= m.pageFont.Size / m.barFont.Size
			case t >= 0.25:
				glyphs = m.mediumInk
			}
			clip := ui.Rect{X: m.barColumn.X, W: m.barColumn.W, H: min(viewport.H, m.pageViewport.Y+m.pageViewport.H)}
			p.Clip(clip, 0, func() {
				p.Transform(ui.Scaling(scale, scale), x, y, func() {
					p.Glyphs(glyphs, x, y, pal.ink.MixOklab(pal.muted, t))
				})
			})
		})
	})
}

func (m *settingsTitleMotion) shape(page, bar ui.Font) {
	if m.pageFont == page && m.barFont == bar {
		return
	}
	m.pageFont, m.barFont = page, bar
	m.pageBaseline = ui.ShapeText(settingsTitle, page, 0).Lines()[0].Baseline
	m.barBaseline = ui.ShapeText(settingsTitle, bar, 0).Lines()[0].Baseline
	m.pageInk = ui.Shape(settingsTitle, page)
	m.barInk = ui.Shape(settingsTitle, bar)
	page.Weight = 600
	m.mediumInk = ui.Shape(settingsTitle, page)
}
