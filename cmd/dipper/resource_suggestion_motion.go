package main

import (
	"time"

	"github.com/egoist/mygo/ui"
)

const resourceSuggestionLabel = "按此资源筛选"

type resourceSuggestionTitle struct {
	box     ui.Rect
	font    ui.Font
	ink     ui.Color
	opacity float32
}

type resourceSuggestionMotion struct {
	id                         string
	open, pending, keyboard    bool
	focusInitial, restoreFocus bool
	start                      time.Time
	duration                   time.Duration
	from, shown, heading       resourceSuggestionTitle
	trigger, triggerText       ui.Element
	toggle, viewport           ui.Element
	panel                      browsePanelImage
	fade                       rowMenuMotionState
}

func (m *resourceSuggestionMotion) begin(id string, button, label ui.Element, font ui.Font, ink ui.Color) {
	m.id, m.pending, m.keyboard = id, true, button.FocusVisible()
	m.from = resourceSuggestionTitle{box: label.Bounds(), font: font, ink: ink, opacity: 1}
	if m.shown.opacity > 0 && !m.start.IsZero() {
		m.from = m.shown
	}
}

func (m *resourceSuggestionMotion) prepare(c *ui.Context, viewport ui.Element, open, reduced, resized bool) {
	m.viewport, m.trigger, m.triggerText, m.toggle = viewport, ui.Element{}, ui.Element{}, ui.Element{}
	if resized {
		m.start, m.panel, m.fade = time.Time{}, browsePanelImage{}, rowMenuMotionState{}
	}
	if m.pending || m.open != open {
		if !open {
			m.from = m.heading
			if !m.start.IsZero() && browseRectVisible(m.shown.box) {
				m.from = m.shown
			}
		}
		m.focusInitial, m.restoreFocus = open, !open
		m.start = time.Time{}
		if !resized && !reduced && browseRectVisible(m.from.box) {
			m.duration = 260 * time.Millisecond
			if m.keyboard {
				m.duration = 190 * time.Millisecond
			}
			m.start = c.Now()
			m.shown = m.from
		}
	}
	m.open, m.pending = open, false
	if reduced {
		m.start, m.panel = time.Time{}, browsePanelImage{}
	} else {
		m.fade = rowMenuMotionState{}
	}
	if !m.start.IsZero() {
		if remaining := m.duration - c.Now().Sub(m.start); remaining > 0 {
			c.After(remaining)
		} else {
			m.start, m.shown = time.Time{}, resourceSuggestionTitle{}
		}
	}
}

func (m *resourceSuggestionMotion) capture(c *ui.Context, panel ui.Element, reduced, resized bool) {
	if reduced {
		m.fade.keyboard = m.keyboard
		m.fade.captureFade(c, panel, m.keyboard, resized)
		return
	}
	panel.Effect(browseCaptureEffect{paint: func(p *ui.Painter, box ui.Rect, part browseImagePart) {
		part.draw(p, part.box, 1)
		if !panel.Valid() {
			return
		}
		image := part.retain(p, m.panel.whole)
		global := panel.Bounds()
		image.box.X += global.X - box.X
		image.box.Y += global.Y - box.Y
		m.panel = browsePanelImage{box: global, whole: image}
	}})
}

func (m *resourceSuggestionMotion) trackHeading(c *ui.Context, title ui.Element) {
	font := ui.Font{Family: c.Theme().Font, Size: textSize(c, textBody), Weight: 500}
	ink := colors(c).ink
	title.Draw(func(_ *ui.Painter, _ ui.Rect) {
		if title.Valid() {
			m.heading = resourceSuggestionTitle{box: title.Bounds(), font: font, ink: ink, opacity: 1}
		}
	})
	if !m.start.IsZero() {
		title.TextColor(ui.Transparent)
	}
}

func (m *resourceSuggestionMotion) reveal(c *ui.Context, body ui.Element) {
	if !m.start.IsZero() {
		progress := float32(c.Now().Sub(m.start)) / float32(m.duration)
		body.Opacity(browseUnit((progress - .5) / .5))
		c.AnimationFrame()
	}
}

func (m *resourceSuggestionMotion) focusFirst(element ui.Element) {
	if m.focusInitial && element.Valid() && !element.IsDisabled() {
		m.focusInitial = false
		element.Focus(ui.FocusOptions{PreventScroll: true})
	}
}

func (m *resourceSuggestionMotion) paint(c *ui.Context, reduced, resized bool) {
	if m.restoreFocus {
		target := m.toggle
		if m.trigger.Valid() && m.trigger.InView() && !m.trigger.IsDisabled() {
			target = m.trigger
		}
		if target.Valid() {
			target.Focus(ui.FocusOptions{PreventScroll: true})
		}
		m.restoreFocus = false
	}
	if reduced && !m.open {
		m.fade.fadeOut(c, "resource-suggestions", resized)
	}
	if m.start.IsZero() {
		return
	}
	pal := colors(c)
	ui.Overlay(c, func() {
		ui.Box(c.Key("resource-suggestion-motion")).Absolute().Left(0).Right(0).Top(0).Bottom(0).
			IgnoreInput(true).AccessHidden(true).Draw(func(p *ui.Painter, window ui.Rect) {
			if !m.viewport.Valid() || m.start.IsZero() {
				return
			}
			linear := browseUnit(float32(p.Now().Sub(m.start)) / float32(m.duration))
			progress := downloadHistoryTitleEase(linear)
			from, to := m.from, m.heading
			if !m.open {
				fade := 1 - browseUnit(linear/.30)
				viewport := m.viewport.Bounds()
				p.Clip(viewport, 0, func() {
					oldPanel := m.panel
					oldPanel.title.box = m.heading.box
					drawBrowseBody(p, oldPanel, fade)
					p.Fill(intersectBrowseRects(oldPanel.box, m.heading.box), pal.surface.Alpha(fade), 0)
				})
				to = from
				var bounds ui.Rect
				if m.triggerText.Valid() {
					bounds = m.triggerText.Bounds()
				}
				if browseRectVisible(intersectBrowseRects(bounds, viewport)) {
					to = resourceSuggestionTitle{box: bounds, ink: pal.accentInk,
						font: ui.Font{Family: c.Theme().Font, Size: textSize(c, textControl), Weight: 500}, opacity: 1}
				} else {
					to.opacity = 0
				}
			}
			shown := resourceSuggestionTitle{box: mixBrowseRect(from.box, to.box, progress),
				ink: from.ink.Mix(to.ink, progress), font: to.font,
				opacity: mixBrowseValue(from.opacity, to.opacity, progress)}
			shown.font.Size = mixBrowseValue(from.font.Size, to.font.Size, progress)
			if shown.font.Size > 0 && browseRectVisible(shown.box) {
				p.Clip(window, 0, func() {
					layout := ui.ShapeText(resourceSuggestionLabel, shown.font, 0)
					p.TextLayout(layout, shown.box.X, shown.box.Y, shown.ink.Alpha(shown.opacity))
				})
			}
			m.shown = shown
			if linear < 1 {
				p.AnimationFrame()
			}
		})
	})
}
