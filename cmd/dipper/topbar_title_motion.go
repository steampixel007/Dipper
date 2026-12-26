package main

import (
	"strings"
	"time"
	"unicode"
	"unicode/utf16"

	"github.com/egoist/mygo/ui"
)

const (
	settingsTitle  = "设置"
	followingTitle = "我的追番"
)

type scrollTitleMotion struct {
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
	if s.Page != "settings" {
		s.settingsTitle = scrollTitleMotion{}
		return
	}
	s.settingsTitle.prepare(c, s.SettingsScroll.Y, topbarPageCollapseEnd, s.reducedMotion(c), s.windowResized)
}

func (m *scrollTitleMotion) prepare(c *ui.Context, y, end float32, reduced, resized bool) {
	progress := scrollCollapseProgress(y, topbarPageCollapseStart, end)
	if progress == 0 || progress == 1 {
		m.resizeStart, m.resizeEnd = 0, 0
	} else if resized {
		// The resize frame lands on a static title. The next scroll starts
		// there and uses the remaining scroll distance to reach the other end.
		if progress < topbarTitleHandoff {
			m.resizeStart, m.resizeEnd = y, end
		} else {
			m.resizeStart, m.resizeEnd = topbarPageCollapseStart, y
		}
	}
	m.progress, m.pageOpacity, m.barOpacity, m.fadePage = 0, 0, 0, false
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
		m.updateFade(c, goal, resized)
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

func (m *scrollTitleMotion) updateFade(c *ui.Context, goal float32, resized bool) {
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

func (m *scrollTitleMotion) measureTopbar(column ui.Element) {
	if m.progress > 0 && m.progress < 1 {
		column.Draw(func(_ *ui.Painter, bounds ui.Rect) { m.barColumn = bounds })
	}
}

func (m *scrollTitleMotion) measurePage(scroller ui.Element, insetX, topPad float32) {
	if m.fadePage || (m.progress > 0 && m.progress < 1) {
		scroller.Draw(func(_ *ui.Painter, bounds ui.Rect) {
			m.measurePageBounds(bounds, insetX, topPad)
		})
	}
}

func (m *scrollTitleMotion) measurePageBounds(bounds ui.Rect, insetX, topPad float32) {
	// The first child can be clipped by scrolling. Measure its unscrolled
	// origin from the viewport.
	m.pageViewport = bounds
	m.pageOrigin = ui.Point{X: bounds.X + insetX, Y: bounds.Y + topPad}
}

func (m *scrollTitleMotion) pageTitle(title ui.Element) {
	title.Opacity(m.pageOpacity).AccessHidden(m.barOpacity > 0)
}

func (m *scrollTitleMotion) topbarTitle(c *ui.Context, key, text string, color ui.Color) {
	moving := m.progress > 0 && m.progress < 1
	if m.barOpacity == 0 && !moving {
		return
	}
	title := ui.Text(c.Key(key), text).SingleLine().
		FontSize(textSize(c, textControl)).FontWeight(500).TextColor(color)
	if moving {
		title.TextColor(ui.Transparent).AccessHidden(true).Draw(func(_ *ui.Painter, bounds ui.Rect) {
			m.barTitle = bounds
		})
	} else {
		title.Opacity(m.barOpacity)
	}
}

func (m *scrollTitleMotion) paint(c *ui.Context, key, title string) {
	if !m.fadePage && (m.progress <= 0 || m.progress >= 1) {
		if m.pageFont.Size > 0 {
			// Keep the motion overlay host mounted while staying on the page so
			// reversing back from either anchor preserves MyGo's scaleWatch state
			// instead of remounting fresh with a different glyph raster bucket.
			ui.Overlay(c, func() {
				ui.Box(c.Key(key)).Absolute().Left(0).Top(0).Size(0, 0).IgnoreInput(true).AccessHidden(true)
			})
		}
		return
	}
	pageFont := pageTitleFont(c)
	barFont := ui.Font{Family: c.Theme().Font, Size: textSize(c, textControl), Weight: 500}
	m.shape(title, pageFont, barFont)
	pal := colors(c)
	ui.Overlay(c, func() {
		ui.Box(c.Key(key)).Absolute().Left(0).Right(0).Top(0).Bottom(0).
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

func (m *scrollTitleMotion) shape(title string, page, bar ui.Font) {
	if m.pageFont == page && m.barFont == bar {
		return
	}
	m.pageFont, m.barFont = page, bar
	m.pageBaseline = ui.ShapeText(title, page, 0).Lines()[0].Baseline
	m.barBaseline = ui.ShapeText(title, bar, 0).Lines()[0].Baseline
	m.pageInk = ui.Shape(title, page)
	m.barInk = ui.Shape(title, bar)
	page.Weight = 600
	m.mediumInk = ui.Shape(title, page)
}

type resourceTitleShapeCache struct {
	title    string
	pageFont ui.Font
	barFont  ui.Font
	bodyW    float32
	barW     float32
	compact  string
}

type resourceTitleMotion struct {
	active                  bool
	page, animeID           string
	progress                float32
	pageOpacity, barOpacity float32
	fade                    scrollTitleMotion
	resizeStart, resizeEnd  float32
	body, bar, barHost      ui.Element
	viewport                ui.Element
	shown                   browseFrame
	compactCache            resourceTitleShapeCache
}

func (s *State) prepareResourceTitle(c *ui.Context) {
	m := &s.resourceTitle
	var id string
	var y float32
	page := s.Page
	switch {
	case s.Page == "detail" && s.ViewResources && !s.focusedVersionSetup():
		id, y = s.AnimeID, s.ResourceScroll.Y
	case s.Page == "detail" && s.focusedVersionSetup():
		id, y = s.AnimeID, s.ResourceScroll.Y
		page = "version"
	case s.Page == "detail" && !s.ViewResources && !s.focusedVersionSetup() && detailUsesPageScroll(c, s.anime(s.AnimeID)):
		id, y = s.AnimeID, s.ResourceScroll.Y
		page = "detail-edit"
	case s.Page == "episodes" && textScale(c) > 1:
		if sub, ok := s.subscription(s.LibraryID); ok {
			id, y = sub.AnimeID, s.EpisodesScroll.Y
		}
	}
	if id == "" || s.anime(id).Title == "" {
		*m = resourceTitleMotion{}
		return
	}
	if m.animeID != id || m.page != page {
		*m = resourceTitleMotion{page: page, animeID: id}
	}
	m.active = true
	m.shown = browseFrame{}
	m.body, m.bar, m.barHost, m.viewport = ui.Element{}, ui.Element{}, ui.Element{}, ui.Element{}
	m.progress, m.pageOpacity, m.barOpacity = 0, 0, 0
	progress := scrollCollapseProgress(y, topbarSubpageCollapseStart, topbarSubpageCollapseEnd)
	showTopbar := progress >= topbarTitleHandoff
	reduced := s.reducedMotion(c)
	if reduced {
		goal := float32(-1)
		if showTopbar {
			goal = 1
		}
		m.fade.updateFade(c, goal, s.windowResized)
		m.fade.fadePage = m.fade.fade < 0 && goal > 0
		m.fade.reduced, m.fade.scroll = true, y
		m.pageOpacity, m.barOpacity = max(0, -m.fade.fade), max(0, m.fade.fade)
		if m.fade.fadePage {
			m.pageOpacity = 0
		}
		return
	}
	m.fade.reduced = false
	m.fade.fadePage = false
	if progress == 0 || progress == 1 {
		m.resizeStart, m.resizeEnd = 0, 0
	} else if s.windowResized {
		if showTopbar {
			m.resizeStart, m.resizeEnd = topbarSubpageCollapseStart, y
		} else {
			m.resizeStart, m.resizeEnd = y, topbarSubpageCollapseEnd
		}
	}
	if m.resizeEnd != 0 {
		progress = scrollCollapseProgress(y, m.resizeStart, m.resizeEnd)
	}
	// Use native text rasterization once the remaining movement is subpixel.
	const rasterHandoff = 0.0005
	if progress < rasterHandoff {
		progress = 0
	} else if progress > 1-rasterHandoff {
		progress = 1
	}
	m.progress = progress
	if progress == 0 {
		m.pageOpacity = 1
	} else if progress == 1 {
		m.barOpacity = 1
	}
}

func (s *State) resourcePageTitle(title ui.Element) {
	m := &s.resourceTitle
	if !m.active {
		return
	}
	m.body = title
	if m.progress > 0 && m.progress < 1 {
		title.TextColor(ui.Transparent).AccessHidden(m.progress >= .5)
	} else {
		title.Opacity(m.pageOpacity).AccessHidden(m.barOpacity > 0)
	}
}

func (s *State) resourceTopbarTitle(c *ui.Context, host ui.Element, spec topbarTitleSpec) {
	m := &s.resourceTitle
	if m.progress == 0 && m.barOpacity == 0 {
		return
	}
	m.barHost = host
	pal := colors(c)
	ui.Row(c.Key(spec.secondaryKey)).MinWidth(0).Grow(1).AlignItems(ui.Center).Gap(8).Children(func() {
		dotOpacity := m.barOpacity
		if m.progress > 0 && m.progress < 1 {
			dotOpacity = browseUnit((m.progress - .5) * 2)
		}
		ui.Text(c, "·").SingleLine().Shrink(0).FontSize(textSize(c, textControl)).FontWeight(500).
			TextColor(pal.subtle).Opacity(dotOpacity)
		m.bar = ui.Text(c, spec.secondary).SingleLine().MinWidth(0).Grow(1).
			FontSize(textSize(c, textControl)).FontWeight(500).TextColor(pal.ink)
		if m.progress > 0 && m.progress < 1 {
			m.bar.TextColor(ui.Transparent).AccessHidden(m.progress < .5)
		} else {
			m.bar.Opacity(m.barOpacity)
		}
		if (m.page == "detail" || m.page == "version") && m.progress == 1 {
			if s.versionHero.ownsReselectedTitle() {
				m.bar.TextColor(ui.Transparent)
			}
			bar := m.bar
			bar.Draw(func(_ *ui.Painter, _ ui.Rect) {
				if !bar.Valid() {
					return
				}
				box := bar.Bounds()
				font := ui.Font{Family: c.Theme().Font, Size: textSize(c, textControl), Weight: 500}
				m.shown = browseFrame{title: box, titleClip: box,
					titleLayout: browseTitleLayout{box: box, font: font, width: box.W, singleLine: true},
					opacity:     1}
			})
		}
	})
}

func (s *State) paintResourceTitle(c *ui.Context) {
	m := &s.resourceTitle
	moving := m.progress > 0 && m.progress < 1
	if (!moving && !m.fade.fadePage) || !m.body.Valid() {
		return
	}
	title := s.anime(m.animeID).Title
	key := "resource-title-motion"
	switch m.page {
	case "episodes":
		key = "library-heading-motion"
	case "version":
		key = "version-title-motion"
	}
	pageFont := pageTitleFont(c)
	barFont := ui.Font{Family: c.Theme().Font, Size: textSize(c, textControl), Weight: 500}
	ink := colors(c).ink
	heroOwnsTitle := s.versionHero.ownsReselectedTitle()
	ui.Overlay(c, func() {
		ui.Box(c.Key(key)).Absolute().Left(0).Top(0).Right(0).Bottom(0).
			IgnoreInput(true).AccessHidden(true).Draw(func(p *ui.Painter, _ ui.Rect) {
			if !m.body.Valid() || !m.viewport.Valid() {
				return
			}
			body, viewport := m.body.Bounds(), m.viewport.Bounds()
			if m.fade.fadePage {
				layout := ui.ShapeText(title, pageFont, body.W)
				p.Clip(viewport, 0, func() {
					p.TextLayout(layout, body.X, body.Y+m.fade.scroll-m.fade.fadeScroll, ink.Alpha(-m.fade.fade))
				})
				return
			}
			if !m.bar.Valid() || !m.barHost.Valid() {
				return
			}
			bar, host := m.bar.Bounds(), m.barHost.Bounds()
			if !browseRectVisible(body) || !browseRectVisible(bar) || !browseRectVisible(viewport) {
				return
			}
			from := browseTitleLayout{box: body, font: pageFont, width: body.W}
			to := browseTitleLayout{box: bar, font: barFont, width: bar.W, singleLine: true}
			runes := []rune(title)
			fromInk, _ := from.glyphs(runes)
			// Enter the topbar above its title slot, clear of the breadcrumb.
			horizontal := browseTitleEase(m.progress / .72)
			dx := (bar.X - body.X) * (horizontal - m.progress)
			compact := m.compactCache.compact
			if m.compactCache.title != title || m.compactCache.barFont != barFont || m.compactCache.barW != bar.W {
				compact = resourceCompactTitle(title, barFont, bar.W)
				m.compactCache = resourceTitleShapeCache{title: title, barFont: barFont, barW: bar.W, compact: compact}
			}
			if compact != title {
				draw := func() {
					color := ink
					if heroOwnsTitle {
						color = ui.Transparent
					}
					m.shown = paintTruncatedResourceTitle(p, fromInk, to, compact, m.progress, dx, color)
					m.shown.title = mixBrowseRect(body, bar, m.progress)
					m.shown.title.X += dx
					m.shown.titleClip = mixBrowseRect(viewport, host, m.progress)
				}
				clipResourceTitle(p, viewport, host, bar, m.progress, draw)
				return
			}
			flight := browseFlight{anime: Anime{Title: title}, from: browseFrame{title: body, titleGlyphs: fromInk}}
			frame := browseFrame{opacity: 1}
			flight.moveTitle(&frame, browseFrame{title: bar, titleLayout: to}, m.progress)
			for i := range frame.titleGlyphs {
				frame.titleGlyphs[i].origin.X += dx
			}
			frame.title = mixBrowseRect(body, bar, m.progress)
			frame.title.X += dx
			frame.titleClip = mixBrowseRect(viewport, host, m.progress)
			m.shown = frame
			if heroOwnsTitle {
				return
			}
			draw := func() { frame.drawTitle(p, ink) }
			if len(frame.titleGlyphs) == 0 {
				x := mixBrowseValue(body.X, bar.X, horizontal)
				y := mixBrowseValue(body.Y, bar.Y, m.progress)
				scale := mixBrowseValue(1, barFont.Size/pageFont.Size, m.progress)
				layout := ui.ShapeText(title, pageFont, body.W)
				draw = func() {
					p.Transform(ui.Scaling(scale, scale), x, y, func() { p.TextLayout(layout, x, y, ink) })
				}
			}
			clipResourceTitle(p, viewport, host, bar, m.progress, draw)
		})
	})
}

func clipResourceTitle(p *ui.Painter, viewport, host, bar ui.Rect, progress float32, draw func()) {
	left := mixBrowseValue(viewport.X, bar.X, progress)
	p.Clip(viewport, 0, draw)
	p.Clip(ui.Rect{X: left, W: host.X + host.W - left, H: viewport.Y}, 0, draw)
}

func resourceCompactTitle(title string, font ui.Font, width float32) string {
	line, _, more := strings.Cut(title, "\n")
	layout := ui.ShapeText(line, font, 0)
	w, _ := layout.Size()
	if !more && w <= width {
		return title
	}
	runes := []rune(line)
	boundaries := make([]int, 0, len(runes))
	units := 0
	for i, r := range runes {
		units += utf16.RuneLen(r)
		if layout.NextBoundary(units-1) == units {
			boundaries = append(boundaries, i+1)
		}
	}
	lo, hi, cut := 0, len(boundaries)-1, 0
	for lo <= hi {
		mid := lo + (hi-lo)/2
		candidate := string(runes[:boundaries[mid]]) + "…"
		cw, _ := ui.ShapeText(candidate, font, 0).Size()
		if cw <= width {
			cut = boundaries[mid]
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}
	return strings.TrimRightFunc(string(runes[:cut]), unicode.IsSpace) + "…"
}

func paintTruncatedResourceTitle(p *ui.Painter, from []browseTitleGlyph, to browseTitleLayout, compact string, progress, dx float32, ink ui.Color) browseFrame {
	target, _ := to.glyphs([]rune(compact))
	cut := len([]rune(compact)) - 1
	initial := browseFrame{opacity: 1 - browseUnit(progress/.3)}
	moving := browseFrame{opacity: 1}
	final := browseFrame{opacity: browseUnit((progress - .5) * 2)}
	if len(from) > 0 && len(target) > 0 {
		anchor := browseTitleStep{from: from[0], to: target[0]}
		origin := ui.Point{X: mixBrowseValue(anchor.from.origin.X, anchor.to.origin.X, progress) + dx,
			Y: mixBrowseValue(anchor.from.origin.Y, anchor.to.origin.Y, progress)}
		j := 0
		for _, glyph := range from {
			if j < len(target) && glyph.end <= cut && glyph.start == target[j].start && glyph.end == target[j].end {
				step := browseTitleStep{from: glyph, to: target[j]}
				moving.titleGlyphs = append(moving.titleGlyphs, step.at(anchor, origin, progress))
				j++
			} else {
				initial.titleGlyphs = append(initial.titleGlyphs, glyph)
			}
		}
		final.titleGlyphs = target[j:]
	}
	initial.drawTitle(p, ink)
	moving.drawTitle(p, ink)
	final.drawTitle(p, ink)
	return moving
}
