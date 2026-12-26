package main

import (
	"strings"
	"time"
	"unicode/utf16"

	"github.com/egoist/mygo/ui"
)

type attachedPanelFrame struct {
	box, label                   ui.Rect
	radius, scrim, body, opacity float32
	surface                      ui.Color
}

type attachedPanelLabel struct {
	box      ui.Rect
	baseline float32
	glyphs   []ui.Glyph
}

type attachedPanelContent struct {
	panel               browsePanelImage
	top, bottom, height float32
	opacity, progress   float32
	continued           bool
}

type attachedSourceLabelCache struct {
	message, tag string
	font         ui.Font
	textBox      ui.Rect
	label        attachedPanelLabel
}

type attachedPanelMotion struct {
	open, managed, reduced bool
	start                  time.Time
	duration               time.Duration
	source, returnTo       ui.Rect
	from, shown            attachedPanelFrame
	panel                  browsePanelImage
	target                 ui.Rect
	travelStart            time.Time
	travelFrom             ui.Rect
	sourceLabel            attachedPanelLabel
	sourceLabelCache       attachedSourceLabelCache
	labelBox               ui.Rect
	labelText              string
	loading                bool
	contentTop             float32
	contentBottom          float32
	content                *attachedPanelContent
}

// prepare coordinates the painted panel with the live modal, which is always laid out at rest.
func (m *attachedPanelMotion) prepare(c *ui.Context, open bool, origin, returnTo ui.Rect, keyboard, reduced, resized bool, pointerDuration, keyboardDuration time.Duration) bool {
	now := c.Now()
	if resized || (m.managed && reduced != m.reduced) || (m.duration > 0 && now.Sub(m.start) >= m.duration) {
		m.duration = 0
		m.shown = attachedPanelFrame{}
		m.content = nil
		if !m.open {
			m.panel = browsePanelImage{}
		}
	}
	m.reduced = reduced
	if open == m.open {
		return m.managed && (open || m.duration > 0)
	}
	m.open = open
	if open {
		m.managed = browseRectVisible(origin)
		m.source = origin
		if m.content != nil {
			m.retainFileContent()
		}
	} else {
		m.source = returnTo
	}
	if !m.managed || resized {
		return m.managed && open
	}
	pal := colors(c)
	m.from = m.shown
	if !browseRectVisible(m.from.box) {
		if open {
			m.from = attachedPanelFrame{box: origin, label: m.sourceLabel.box, opacity: 1}
			if reduced {
				m.from.opacity = 0
			}
		} else {
			m.from = m.panelFrame(pal)
		}
	}
	m.start, m.travelStart, m.travelFrom = now, now, m.from.box
	m.target = ui.Rect{}
	m.duration = pointerDuration
	if keyboard {
		m.duration = keyboardDuration
	}
	if reduced || (!open && !browseRectVisible(m.source)) {
		m.duration = 150 * time.Millisecond
	}
	c.After(m.duration)
	return true
}

func (m *attachedPanelMotion) fileResult(c *ui.Context, open, loading, keyboard, reduced, resized bool) {
	arrived := m.loading && !loading
	m.loading = open && loading
	if !arrived || !open || !m.open || !m.managed || resized || reduced != m.reduced ||
		!browseRectVisible(m.panel.box) || m.contentBottom <= m.contentTop {
		return
	}
	m.from = m.shown
	if !browseRectVisible(m.from.box) || c.Now().Sub(m.start) >= m.duration {
		m.from = m.panelFrame(colors(c))
	}
	m.retainFileContent()
	m.start = c.Now()
	m.duration = 240 * time.Millisecond
	if keyboard {
		m.duration = 180 * time.Millisecond
	}
	if reduced {
		m.duration = 150 * time.Millisecond
	}
	c.After(m.duration)
}

func (m *attachedPanelMotion) retainFileContent() {
	previous := m.content
	content := &attachedPanelContent{
		panel: m.panel, top: m.contentTop, bottom: m.contentBottom,
		height: m.panel.box.H, opacity: 1,
	}
	if previous != nil {
		// Only one set of rows is visible at a time. Carry its last opacity and the
		// interpolated layout height into a reversal or another result handoff.
		content.continued = true
		content.height = mixBrowseValue(previous.height, m.panel.box.H, gridEaseInOut(previous.progress))
		content.opacity = browseUnit((previous.progress - .5) / .5)
		if previous.progress <= .5 {
			content.panel, content.top, content.bottom = previous.panel, previous.top, previous.bottom
			content.opacity = previous.opacity * (1 - browseUnit(previous.progress/.30))
		}
		if m.reduced {
			content.height = m.panel.box.H
			content.opacity = max(previous.progress, previous.opacity*(1-previous.progress))
		}
	}
	m.content = content
	m.panel = browsePanelImage{}
}

func (m *attachedPanelMotion) measureContentTop(element ui.Element) {
	element.Draw(func(_ *ui.Painter, box ui.Rect) { m.contentTop = box.Y })
}

func (m *attachedPanelMotion) measureContentBottom(element ui.Element, padding float32) {
	element.Draw(func(_ *ui.Painter, box ui.Rect) { m.contentBottom = box.Y - padding })
}

func (m *attachedPanelMotion) capture(panel ui.Element) {
	panel.Cache().Effect(browseCaptureEffect{margin: 56, paint: func(p *ui.Painter, box ui.Rect, part browseImagePart) {
		m.panel.box = box
		if m.loading {
			m.panel.whole = part.retain(p, m.panel.whole)
		} else {
			m.panel.whole = part
		}
		m.panel.title = m.panel.whole.crop(m.labelBox, part.box, p.Scale())
		if m.duration == 0 {
			part.draw(p, part.box, 1)
		}
	}})
}

func (m *attachedPanelMotion) panelFrame(pal *colorPalette) attachedPanelFrame {
	return attachedPanelFrame{
		box: m.panel.box, label: m.panel.title.box, radius: radiusDialog,
		surface: pal.dialogSurface, scrim: 1, body: 1, opacity: 1,
	}
}

func (m *attachedPanelMotion) mount(c *ui.Context, key string, backdrop, panel ui.Element, sourceColor ui.Color, sourceRadius float32) {
	m.capture(panel)
	backdrop.Transition(ui.ElementTransition{Duration: -1})
	if m.duration > 0 {
		backdrop.Opacity(0)
	}
	m.paint(c, key, sourceColor, sourceRadius)
}

func (m *attachedPanelMotion) captureSourceLabel(element ui.Element, message, tag string, font ui.Font, paddingX, paddingY float32) {
	element.Cache().Effect(browseCaptureEffect{margin: 4, paint: func(p *ui.Painter, box ui.Rect, part browseImagePart) {
		textBox := ui.Rect{X: box.X + paddingX, Y: box.Y + paddingY, W: box.W - 2*paddingX, H: box.H - 2*paddingY}
		if m.sourceLabelCache.message != message || m.sourceLabelCache.tag != tag ||
			m.sourceLabelCache.font != font || m.sourceLabelCache.textBox != textBox {
			label, baseline := attachedLabelBounds(message, tag, font, textBox)
			var computed attachedPanelLabel
			if browseRectVisible(label) {
				computed = attachedPanelLabel{box: label, baseline: baseline, glyphs: ui.Shape(tag, font)}
			}
			m.sourceLabelCache = attachedSourceLabelCache{
				message: message, tag: tag, font: font, textBox: textBox, label: computed,
			}
		}
		m.sourceLabel = m.sourceLabelCache.label
		if !browseRectVisible(m.sourceLabel.box) {
			part.draw(p, part.box, 1)
			return
		}
		elapsed := p.Now().Sub(m.start)
		if m.duration > 0 && !m.reduced && elapsed < m.duration && (elapsed > 0 || !m.open || m.from.scrim > 0) {
			drawBrowseBody(p, browsePanelImage{box: part.box, whole: part, title: browseImagePart{box: m.sourceLabel.box}}, 1)
		} else {
			part.draw(p, part.box, 1)
		}
	}})
}

func (m *attachedPanelMotion) measurePanelLabel(element ui.Element, tag string, font ui.Font) {
	element.Draw(func(_ *ui.Painter, box ui.Rect) {
		m.labelBox, _ = attachedLabelBounds(tag, tag, font, box)
	})
}

func attachedLabelBounds(text, tag string, font ui.Font, box ui.Rect) (ui.Rect, float32) {
	at := strings.LastIndex(text, tag)
	if at < 0 || tag == "" || !browseRectVisible(box) {
		return ui.Rect{}, 0
	}
	start := len(utf16.Encode([]rune(text[:at])))
	finish := start + len(utf16.Encode([]rune(tag)))
	layout := ui.ShapeText(text, font, box.W)
	ranges := layout.SelectionRects(ui.TextInputRange{Start: start, End: finish})
	if len(ranges) != 1 {
		return ui.Rect{}, 0
	}
	bounds := ranges[0]
	for _, line := range layout.Lines() {
		if start >= line.Start && finish <= line.End {
			bounds.X += box.X
			bounds.Y += box.Y
			return intersectBrowseRects(bounds, box), box.Y + line.Baseline
		}
	}
	return ui.Rect{}, 0
}

func (m *attachedPanelMotion) paint(c *ui.Context, key string, sourceColor ui.Color, sourceRadius float32) {
	if m.duration == 0 {
		return
	}
	pal := colors(c)
	services := c.Services()
	ui.Box(c.Key(key + "-panel-motion")).Absolute().Left(0).Right(0).Top(0).Bottom(0).
		ZIndex(2).IgnoreInput(true).AccessHidden(true).Draw(func(p *ui.Painter, viewport ui.Rect) {
		now := p.Now()
		progress := browseUnit(float32(now.Sub(m.start)) / float32(m.duration))
		if progress >= 1 {
			services.Invalidate()
			if !m.open {
				return
			}
			// A paint-only frame can reach the end before the live backdrop is restored.
			p.Fill(viewport, pal.scrim, 0)
			m.panel.whole.draw(p, m.panel.whole.box, 1)
			return
		}
		to := m.panelFrame(pal)
		if !m.open {
			to = attachedPanelFrame{box: m.source, label: m.sourceLabel.box, surface: sourceColor, radius: sourceRadius, opacity: 1}
		}
		from := m.from
		if from.surface.A == 0 {
			from.surface, from.radius = sourceColor, sourceRadius
		}
		if progress == 0 && m.open && !m.reduced && from.scrim == 0 && browseRectVisible(from.box) {
			m.shown = from
			p.AnimationFrame()
			return
		}
		if m.content != nil {
			m.paintFileResult(p, viewport, pal, from, to, progress)
			p.AnimationFrame()
			return
		}
		fadeInPlace := !m.open && !m.reduced && !browseRectVisible(to.box) &&
			browseRectVisible(from.box) && from.box != m.panel.box
		if fadeInPlace {
			to = from
			to.scrim, to.opacity = 0, 0
		}
		if m.reduced || !browseRectVisible(to.box) || !browseRectVisible(from.box) {
			frame := m.panelFrame(pal)
			frame.opacity = mixBrowseValue(from.opacity, 1, progress)
			if !m.open {
				frame.opacity = from.opacity * (1 - progress)
			}
			frame.scrim = mixBrowseValue(from.scrim, to.scrim, progress)
			p.Fill(viewport, pal.scrim.Alpha(frame.scrim), 0)
			m.panel.whole.draw(p, m.panel.whole.box, frame.opacity)
			m.shown = frame
			p.AnimationFrame()
			return
		}
		if browseRectVisible(m.target) && to.box != m.target && browseRectVisible(m.shown.box) {
			// An asynchronous file result can change the measured dialog height mid-flight.
			m.travelStart, m.travelFrom = now, m.shown.box
		}
		m.target = to.box
		travelSpan := m.start.Add(m.duration).Sub(m.travelStart)
		travel := elasticCapsuleCurve(browseUnit(float32(now.Sub(m.travelStart)) / float32(travelSpan)))
		eased := elasticCapsuleCurve(progress)
		if fadeInPlace {
			eased = progress
		}
		frame := attachedPanelFrame{
			box:     mixBrowseRect(m.travelFrom, to.box, travel),
			radius:  mixBrowseValue(from.radius, to.radius, eased),
			surface: from.surface.Mix(to.surface, eased),
			scrim:   mixBrowseValue(from.scrim, to.scrim, eased),
			body:    mixBrowseValue(from.body, to.body, browseUnit((progress-.5)/.5)),
			opacity: mixBrowseValue(from.opacity, to.opacity, eased),
		}
		if fadeInPlace {
			frame.body = from.body
		} else if !m.open {
			frame.body = from.body * (1 - browseUnit(progress/.30))
		}
		p.Fill(viewport, pal.scrim.Alpha(frame.scrim), 0)
		p.Shadow(frame.box, frame.radius, 0, 16, 40, 0, pal.popoverShadow.Alpha(frame.scrim))
		p.Fill(frame.box, frame.surface.Alpha(frame.opacity), frame.radius)
		p.Stroke(frame.box, pal.outline.Alpha(frame.scrim), frame.radius, 1)
		keepLabel := len(m.sourceLabel.glyphs) > 0 && browseRectVisible(from.label) && browseRectVisible(to.label)
		if keepLabel {
			frame.label = mixBrowseRect(from.label, to.label, eased)
		}
		if frame.body > 0 && browseRectVisible(m.panel.box) {
			box := m.panel.box
			p.Clip(frame.box, frame.radius, func() {
				p.Transform(ui.Translation(-box.X, -box.Y).
					Then(ui.Scaling(frame.box.W/box.W, frame.box.H/box.H)).
					Then(ui.Translation(frame.box.X, frame.box.Y)), 0, 0, func() {
					if keepLabel {
						drawBrowseBody(p, m.panel, frame.body*frame.opacity)
					} else {
						m.panel.whole.draw(p, m.panel.whole.box, frame.body*frame.opacity)
					}
				})
			})
		}
		if keepLabel {
			label := m.sourceLabel
			p.Transform(ui.Translation(-label.box.X, -label.box.Y).
				Then(ui.Scaling(frame.label.W/label.box.W, frame.label.H/label.box.H)).
				Then(ui.Translation(frame.label.X, frame.label.Y)), 0, 0, func() {
				p.Glyphs(label.glyphs, label.box.X, label.baseline, pal.ink.Alpha(frame.opacity))
			})
		}
		m.shown = frame
		p.AnimationFrame()
	})
}

func (m *attachedPanelMotion) paintFileResult(p *ui.Painter, viewport ui.Rect, pal *colorPalette, from, to attachedPanelFrame, progress float32) {
	content := m.content
	shown := from
	travel := gridEaseInOut(progress)
	if m.open {
		content.progress = progress
	} else {
		travel = elasticCapsuleCurve(progress)
	}
	shown.box = mixBrowseRect(from.box, to.box, travel)
	shown.radius = mixBrowseValue(from.radius, to.radius, travel)
	shown.surface = from.surface.Mix(to.surface, travel)
	shown.scrim = mixBrowseValue(from.scrim, to.scrim, travel)
	shown.body = mixBrowseValue(from.body, to.body, travel)
	if !m.open {
		shown.body = from.body * (1 - browseUnit(progress/.30))
	}
	previous, current := content.panel, m.panel
	layoutProgress := gridEaseInOut(content.progress)
	canvasHeight := mixBrowseValue(content.height, current.box.H, layoutProgress)
	exit := content.opacity * (1 - browseUnit(content.progress/.30))
	enter := browseUnit((content.progress - .5) / .5)
	if m.reduced {
		shown.box, canvasHeight = current.box, current.box.H
		exit, enter = content.opacity*(1-content.progress), content.progress
	}
	p.Fill(viewport, pal.scrim.Alpha(shown.scrim), 0)
	if !m.open && (m.reduced || !browseRectVisible(to.box)) {
		shown.box = from.box
		current.whole.draw(p, current.whole.box, 1-progress)
		m.shown = shown
		return
	}
	if !browseRectVisible(shown.box) || !browseRectVisible(current.box) || canvasHeight <= 0 {
		return
	}
	p.Shadow(shown.box, shown.radius, 0, 16, 40, 0, pal.popoverShadow.Alpha(shown.scrim))
	p.Fill(shown.box, shown.surface, shown.radius)
	p.Stroke(shown.box, pal.outline.Alpha(shown.scrim), shown.radius, 1)
	if progress == 0 && m.open && !m.reduced && !content.continued {
		p.Clip(shown.box, shown.radius, func() {
			p.Transform(ui.Translation(-previous.box.X, -previous.box.Y).
				Then(ui.Scaling(shown.box.W/previous.box.W, shown.box.H/previous.box.H)).
				Then(ui.Translation(shown.box.X, shown.box.Y)), 0, 0, func() {
				previous.whole.draw(p, previous.whole.box, shown.body)
			})
		})
	} else {
		// Keep the header at the top and the footer at the bottom as the list gains space.
		p.Clip(shown.box, shown.radius, func() {
			inset := current.box.Y - current.whole.box.Y
			top, bottom := m.contentTop-inset, m.contentBottom-inset
			footerTop := canvasHeight - (current.box.H - bottom)
			previousInset := previous.box.Y - previous.whole.box.Y
			previousTop := content.top - previousInset
			scaleY := shown.box.H / canvasHeight
			paintBand := func(image browsePanelImage, start, end, y, opacity float32) {
				if end <= start || opacity <= 0 {
					return
				}
				part := image.whole
				part.pixels = ui.Rect{
					X: (image.box.X - part.box.X) * p.Scale(),
					Y: (image.box.Y - part.box.Y + start) * p.Scale(),
					W: image.box.W * p.Scale(), H: (end - start) * p.Scale(),
				}
				part.draw(p, ui.Rect{
					X: shown.box.X, Y: shown.box.Y + y*scaleY,
					W: shown.box.W, H: (end - start) * scaleY,
				}, shown.body*opacity)
			}
			paintBand(current, 0, top, 0, 1)
			paintBand(previous, previousTop, min(previousTop+footerTop-top, content.bottom-previousInset), top, exit)
			paintBand(current, top, min(footerTop, bottom), top, enter)
			paintBand(current, bottom, current.box.H, footerTop, 1)
		})
	}
	m.shown = shown
}
