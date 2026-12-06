package main

import (
	"time"

	"github.com/egoist/mygo/ui"
)

type browseContinuity struct {
	flight          *browseFlight
	panel           browsePanelImage
	shown           browseFrame
	posters         map[string]browsePosterCapture
	previousPosters map[string]browsePosterCapture
	catalogViewport ui.Rect
	panelViewport   ui.Rect
	panelCover      ui.Rect
	panelTitle      ui.Rect
	focusClose      bool
	focusCard       string
	focusSearch     bool
}

type browseFlight struct {
	id       string
	anime    Anime
	started  time.Time
	duration time.Duration
	closing  bool
	keyboard bool
	reduced  bool
	restore  bool
	swapping bool
	from     browseFrame
}

type browseFrame struct {
	box, cover, title   ui.Rect
	coverImage          browseImagePart
	titleImage          browseImagePart
	titleOutImage       browseImagePart
	titleOutBox         ui.Rect
	titleOutOpacity     float32
	titleInOpacity      float32
	panel               browsePanelImage
	radius, body, scrim float32
	opacity             float32
	titleScale          float32
	outgoingBody        bool
}

type browsePosterCapture struct {
	cover, title ui.Rect
	coverImage   browseImagePart
	titleImage   browseImagePart
}

type browsePanelImage struct {
	whole, cover, title browseImagePart
	box                 ui.Rect
	modal               bool
}

type browseImagePart struct {
	bitmap *ui.Bitmap
	canvas *ui.Canvas
	pixels ui.Rect
	box    ui.Rect
}

type browseCaptureEffect struct {
	margin float32
	paint  func(*ui.Painter, ui.Rect, browseImagePart)
}

func (fx browseCaptureEffect) EffectMargin() ui.Point {
	return ui.Point{X: fx.margin, Y: fx.margin}
}

func (fx browseCaptureEffect) PaintEffect(p *ui.Painter, box ui.Rect, content *ui.Bitmap, inset ui.Point) {
	width, height := content.Size()
	pixels := ui.Rect{W: float32(width), H: float32(height)}
	scale := p.Scale()
	part := browseImagePart{bitmap: content, pixels: pixels, box: ui.Rect{
		X: box.X - inset.X/scale, Y: box.Y - inset.Y/scale,
		W: pixels.W / scale, H: pixels.H / scale,
	}}
	fx.paint(p, box, part)
}

func (part browseImagePart) draw(p *ui.Painter, box ui.Rect, opacity float32) {
	if part.bitmap == nil || opacity <= 0 {
		return
	}
	options := ui.ImageOptions{}
	if opacity < 1 {
		options.Tint = ui.RGBA(255, 255, 255, opacity)
	}
	p.ImageRegion(part.bitmap, part.pixels, box, options)
}

func (part browseImagePart) retain(p *ui.Painter, previous browseImagePart) browseImagePart {
	width, height := int(part.pixels.W), int(part.pixels.H)
	canvas := previous.canvas
	if canvas != nil {
		oldWidth, oldHeight := canvas.Size()
		if width != oldWidth || height != oldHeight {
			canvas = nil
		}
	}
	if canvas == nil {
		canvas = ui.NewCanvas(width, height)
	}
	canvas.Draw(p, func(layer *ui.Painter) {
		part.draw(layer, ui.Rect{W: part.pixels.W, H: part.pixels.H}, 1)
	})
	part.bitmap, part.canvas = canvas.Bitmap(), canvas
	return part
}

func (part browseImagePart) crop(local ui.Rect, panel ui.Rect, scale float32) browseImagePart {
	part.box = local
	part.box.X += panel.X
	part.box.Y += panel.Y
	part.pixels = ui.Rect{X: local.X * scale, Y: local.Y * scale, W: local.W * scale, H: local.H * scale}
	return part
}

func (s *State) prepareBrowseMotion(c *ui.Context) {
	motion := &s.browseMotion
	presentationChanged := s.browseDetail != nil && browseRectVisible(motion.panel.box) &&
		motion.panel.modal != (browseDetailWidth(c) == 0)
	resized := s.windowResized || presentationChanged
	if s.Page == "browse" && resized && (s.browseDetail != nil || motion.flight != nil) {
		c.DisableAnimations()
	}
	if s.Page != "browse" || resized {
		motion.flight, motion.shown = nil, browseFrame{}
		motion.panel = browsePanelImage{}
	}
	if s.Page != "browse" {
		return
	}
	if flight := motion.flight; flight != nil {
		elapsed := c.Now().Sub(flight.started)
		if elapsed >= flight.duration || (s.reducedMotion(c) && !flight.reduced) {
			motion.flight, motion.shown = nil, browseFrame{}
		} else {
			c.After(flight.duration - elapsed)
		}
	}
	motion.previousPosters, motion.posters = motion.posters, nil
	motion.catalogViewport = ui.Rect{}
}

func (s *State) activateBrowsePoster(c *ui.Context, anime Anime, card browsePosterCapture, keyboard bool) {
	if s.browseDetail != nil && s.browseDetail.anime.ID == anime.ID {
		return
	}
	motion := &s.browseMotion
	captured, ok := motion.previousPosters[anime.ID]
	if !ok {
		captured = motion.posters[anime.ID]
	}
	from := browseFrame{
		box: card.cover, cover: card.cover, title: card.title,
		coverImage: captured.coverImage, titleImage: captured.titleImage,
		radius: coverRadius, opacity: 1, titleScale: 1,
	}
	swapping := s.browseDetail != nil
	if motion.flight != nil && browseRectVisible(motion.shown.box) {
		current := motion.shown
		from.box, from.radius, from.body, from.scrim = current.box, current.radius, current.body, current.scrim
		from.panel = current.panel
		if motion.flight.id == anime.ID {
			from = current
		} else {
			swapping = true
		}
	} else if s.browseDetail != nil {
		current := motion.panel.frame()
		from.panel = current.panel
		from.box, from.radius, from.body, from.scrim = current.box, current.radius, current.body, current.scrim
	}
	motion.flight = newBrowseFlight(c, anime, from, false, keyboard, s.reducedMotion(c))
	motion.flight.swapping = swapping
	motion.panel = browsePanelImage{}
	motion.focusClose, motion.focusCard, motion.focusSearch = true, "", false
	s.openBrowseDetail(anime)
}

func (s *State) dismissBrowseDetail(c *ui.Context, keyboard bool) {
	if s.browseDetail == nil {
		return
	}
	motion := &s.browseMotion
	from := motion.panel.frame()
	if motion.flight != nil && browseRectVisible(motion.shown.box) {
		from = motion.shown
	}
	flight := newBrowseFlight(c, s.browseDetail.anime, from, true, keyboard, s.reducedMotion(c))
	motion.focusClose = false
	s.closeBrowseDetail()
	motion.flight = flight
	c.Invalidate()
}

func newBrowseFlight(c *ui.Context, anime Anime, from browseFrame, closing, keyboard, reduced bool) *browseFlight {
	duration := panelMotion.Spring.Duration
	switch {
	case reduced || !browseRectVisible(from.box):
		duration = 150 * time.Millisecond
	case keyboard:
		duration = 220 * time.Millisecond
	}
	return &browseFlight{
		id: anime.ID, anime: anime, started: c.Now(), duration: duration,
		from: from, closing: closing, keyboard: keyboard, reduced: reduced, restore: closing,
	}
}

func (motion *browseContinuity) capturePosterPart(element ui.Element, id string, title bool) {
	element.Effect(browseCaptureEffect{paint: func(p *ui.Painter, box ui.Rect, part browseImagePart) {
		if motion.posters == nil {
			motion.posters = make(map[string]browsePosterCapture)
		}
		card := motion.posters[id]
		flight := motion.flight
		if title {
			card.title, card.titleImage = box, part.retain(p, card.titleImage)
		} else {
			card.cover, card.coverImage = box, part.retain(p, card.coverImage)
		}
		motion.posters[id] = card
		if flight == nil || flight.id != id || flight.reduced || !browseRectVisible(flight.from.cover) ||
			!browseRectVisible(intersectBrowseRects(box, motion.catalogViewport)) {
			part.draw(p, part.box, 1)
		} else if !flight.closing {
			part.draw(p, part.box, browseUnit((flight.progress(p.Now())-.75)/.25))
		}
	}})
}

func (s *State) browsePanelCapture(element ui.Element, modal bool) ui.Element {
	motion := &s.browseMotion
	margin := float32(0)
	if modal {
		margin = 48
	}
	return element.Effect(browseCaptureEffect{margin: margin, paint: func(p *ui.Painter, box ui.Rect, part browseImagePart) {
		if s.browseDetail == nil {
			return
		}
		whole := part.retain(p, motion.panel.whole)
		scale := p.Scale()
		cover := intersectBrowseRects(motion.panelCover, motion.panelViewport)
		title := intersectBrowseRects(motion.panelTitle, motion.panelViewport)
		motion.panel = browsePanelImage{
			box: box, modal: modal, whole: whole,
			cover: whole.crop(cover, part.box, scale),
			title: whole.crop(title, part.box, scale),
		}
		if motion.flight == nil {
			part.draw(p, part.box, 1)
		}
	}})
}

func (panel browsePanelImage) radius() float32 {
	if panel.modal {
		return radiusSheet
	}
	return 0
}

func (panel browsePanelImage) frame() browseFrame {
	frame := browseFrame{
		panel: panel, box: panel.box, cover: panel.cover.box, title: panel.title.box,
		coverImage: panel.cover, titleImage: panel.title, titleInOpacity: 1,
		radius: panel.radius(), body: 1, opacity: 1, titleScale: float32(textTitle / textBody),
	}
	if panel.modal {
		frame.scrim = 1
	}
	return frame
}

func (s *State) paintBrowseMotion(c *ui.Context) {
	motion := &s.browseMotion
	flight := motion.flight
	if flight == nil {
		return
	}
	pal := colors(c)
	services := c.Services()
	ui.Overlay(c, func() {
		ui.Box(c.Key("browse-detail-flight")).Absolute().Left(0).Right(0).Top(0).Bottom(0).
			IgnoreInput(true).AccessHidden(true).Draw(func(p *ui.Painter, viewport ui.Rect) {
			if motion.flight != flight {
				return
			}
			target := motion.panel.frame()
			if flight.closing {
				card := motion.posters[flight.id]
				visible := browseRectVisible(intersectBrowseRects(card.cover, motion.catalogViewport))
				if flight.restore {
					flight.restore = false
					if visible || browseRectVisible(intersectBrowseRects(card.title, motion.catalogViewport)) {
						motion.focusCard = flight.id
					} else {
						motion.focusSearch = true
					}
					services.Invalidate()
				}
				target = browseFrame{box: card.cover, cover: card.cover, title: card.title,
					coverImage: card.coverImage, titleImage: card.titleImage, opacity: 1, radius: coverRadius, titleScale: 1}
				if !visible {
					target = browseFrame{}
				}
			}
			motion.shown = flight.frame(p.Now(), target)
			p.Fill(viewport, pal.scrim.Alpha(motion.shown.scrim), 0)
			motion.shown.draw(p, pal, flight.anime)
			if p.Now().Sub(flight.started) < flight.duration {
				p.AnimationFrame()
			}
		})
	})
}

func (flight *browseFlight) progress(now time.Time) float32 {
	elapsed := now.Sub(flight.started)
	if flight.reduced {
		return browseUnit(float32(elapsed) / float32(flight.duration))
	}
	spring := panelMotion.Spring
	spring.Duration = flight.duration
	return browseUnit(float32(spring.Progress(elapsed) / spring.Progress(flight.duration)))
}

func (flight *browseFlight) frame(now time.Time, to browseFrame) browseFrame {
	from := flight.from
	progress := flight.progress(now)
	if flight.reduced || !browseRectVisible(from.cover) || !browseRectVisible(to.cover) {
		progress = browseUnit(float32(now.Sub(flight.started)) / float32(flight.duration))
		if flight.closing {
			from.opacity *= 1 - progress
			from.scrim *= 1 - progress
			return from
		}
		start := float32(0)
		if !flight.swapping && from.panel.whole.bitmap != nil && from.box == to.box {
			start = from.opacity
		}
		to.opacity = mixBrowseValue(start, 1, progress)
		to.scrim *= to.opacity
		return to
	}
	frame := browseFrame{
		box: mixBrowseRect(from.box, to.box, progress), cover: mixBrowseRect(from.cover, to.cover, progress),
		title: mixBrowseRect(from.title, to.title, progress), radius: mixBrowseValue(from.radius, to.radius, progress),
		opacity: 1, titleInOpacity: 1, scrim: mixBrowseValue(from.scrim, to.scrim, progress),
		titleScale: mixBrowseValue(from.titleScale, to.titleScale, progress),
	}
	if flight.closing {
		frame.panel, frame.body = from.panel, from.body*(1-browseUnit(progress/.3))
		frame.outgoingBody = from.outgoingBody
	} else if flight.swapping && progress < .3 {
		frame.panel, frame.body = from.panel, from.body*(1-progress/.3)
		frame.outgoingBody = true
	} else {
		start := from.body
		if flight.swapping {
			start = 0
		}
		frame.panel, frame.body = to.panel, mixBrowseValue(start, to.body, browseUnit((progress-.5)/.5))
	}
	// Prefer a single high-resolution title bitmap scaled directly by font ratio
	// when both endpoints wrap to the same line count. When a long title wraps
	// differently between the narrow poster column and detail header, keep
	// endpoints pixel-exact by fading out the source wrap within 0-30% and
	// revealing the target wrap after 45%.
	wrapMismatch := false
	if from.titleImage.bitmap != nil && to.titleImage.bitmap != nil &&
		from.titleScale > 0 && to.titleScale > 0 && from.title.H > 0 && to.title.H > 0 {
		normFromH := from.title.H / from.titleScale
		normToH := to.title.H / to.titleScale
		ratio := normFromH / normToH
		wrapMismatch = ratio > 1.25 || ratio < 0.80
	}
	if wrapMismatch {
		frame.titleOutImage = from.titleImage
		fromScale := frame.titleScale / from.titleScale
		frame.titleOutBox = ui.Rect{
			X: frame.title.X, Y: frame.title.Y,
			W: from.title.W * fromScale, H: from.title.H * fromScale,
		}
		frame.titleOutOpacity = 1 - browseUnit(progress/.30)

		frame.titleImage = to.titleImage
		toScale := frame.titleScale / to.titleScale
		frame.title.W, frame.title.H = to.title.W*toScale, to.title.H*toScale
		frame.titleInOpacity = browseUnit((progress - .45) / .55)
	} else {
		titleEndpoint := to
		if flight.closing && from.titleImage.bitmap != nil {
			titleEndpoint = from
		} else if titleEndpoint.titleImage.bitmap == nil {
			titleEndpoint = from
		}
		frame.titleImage = titleEndpoint.titleImage
		if titleEndpoint.titleScale > 0 {
			scale := frame.titleScale / titleEndpoint.titleScale
			frame.title.W, frame.title.H = titleEndpoint.title.W*scale, titleEndpoint.title.H*scale
		}
	}
	// Keep one consistent cover bitmap across the flight without a midpoint swap.
	coverEndpoint := from
	if coverEndpoint.coverImage.bitmap == nil {
		coverEndpoint = to
	}
	frame.coverImage = coverEndpoint.coverImage
	return frame
}

func (frame browseFrame) draw(p *ui.Painter, pal *colorPalette, anime Anime) {
	if frame.opacity <= 0 || !browseRectVisible(frame.box) {
		return
	}
	panel := frame.panel
	if frame.box == panel.box && frame.cover == panel.cover.box && frame.title == panel.title.box && frame.body == 1 {
		panel.whole.draw(p, panel.whole.box, frame.opacity)
		return
	}
	if frame.body > 0 && browseRectVisible(panel.box) {
		p.Fill(frame.box, pal.dialogSurface.Alpha(frame.opacity), frame.radius)
		p.Clip(frame.box, frame.radius, func() {
			p.Transform(ui.Translation(-panel.box.X, -panel.box.Y).
				Then(ui.Scaling(frame.box.W/panel.box.W, frame.box.H/panel.box.H)).
				Then(ui.Translation(frame.box.X, frame.box.Y)), 0, 0, func() {
				if frame.outgoingBody {
					panel.whole.draw(p, panel.whole.box, frame.body*frame.opacity)
				} else {
					drawBrowseBody(p, panel, frame.body*frame.opacity)
				}
			})
		})
	} else {
		p.Fill(frame.box, pal.dialogSurface.Alpha(frame.opacity), frame.radius)
	}
	if bitmap := cachedCover(coverURL(anime.Cover)); bitmap != nil && browseRectVisible(frame.cover) && frame.opacity == 1 {
		p.Clip(frame.cover, coverRadius, func() {
			p.Fill(frame.cover, pal.sunken.Alpha(frame.opacity), coverRadius)
			p.Image(bitmap, frame.cover, ui.Contain)
		})
	} else if anime.Cover == "" && browseRectVisible(frame.cover) {
		p.Fill(frame.cover, pal.sunken.Alpha(frame.opacity), coverRadius)
		size := min(frame.cover.W, frame.cover.H) * .54
		p.Image(brandLogo, ui.Rect{X: frame.cover.X + (frame.cover.W-size)/2, Y: frame.cover.Y + (frame.cover.H-size)/2, W: size, H: size}, ui.Contain)
	} else if frame.coverImage.bitmap != nil {
		frame.coverImage.draw(p, frame.cover, frame.opacity)
	} else if browseRectVisible(frame.cover) {
		p.Fill(frame.cover, pal.sunken.Alpha(frame.opacity), coverRadius)
	}
	if frame.titleOutImage.bitmap != nil && frame.titleOutOpacity > 0 && browseRectVisible(frame.titleOutBox) {
		frame.titleOutImage.draw(p, frame.titleOutBox, frame.opacity*frame.titleOutOpacity)
	}
	if frame.titleImage.bitmap != nil && frame.titleInOpacity > 0 && browseRectVisible(frame.titleImage.box) {
		frame.titleImage.draw(p, frame.title, frame.opacity*frame.titleInOpacity)
	}
}

func drawBrowseBody(p *ui.Painter, panel browsePanelImage, opacity float32) {
	regions := []ui.Rect{panel.box}
	for _, hole := range []ui.Rect{panel.cover.box, panel.title.box} {
		var outside []ui.Rect
		for _, region := range regions {
			cut := intersectBrowseRects(region, hole)
			if !browseRectVisible(cut) {
				outside = append(outside, region)
				continue
			}
			outside = append(outside,
				ui.Rect{X: region.X, Y: region.Y, W: region.W, H: cut.Y - region.Y},
				ui.Rect{X: region.X, Y: cut.Y + cut.H, W: region.W, H: region.Y + region.H - cut.Y - cut.H},
				ui.Rect{X: region.X, Y: cut.Y, W: cut.X - region.X, H: cut.H},
				ui.Rect{X: cut.X + cut.W, Y: cut.Y, W: region.X + region.W - cut.X - cut.W, H: cut.H},
			)
		}
		regions = outside
	}
	for _, region := range regions {
		if browseRectVisible(region) {
			p.Clip(region, 0, func() { panel.whole.draw(p, panel.whole.box, opacity) })
		}
	}
}

func mixBrowseRect(from, to ui.Rect, progress float32) ui.Rect {
	return ui.Rect{
		X: mixBrowseValue(from.X, to.X, progress), Y: mixBrowseValue(from.Y, to.Y, progress),
		W: mixBrowseValue(from.W, to.W, progress), H: mixBrowseValue(from.H, to.H, progress),
	}
}

func mixBrowseValue(from, to, progress float32) float32 {
	return from + (to-from)*progress
}

func intersectBrowseRects(first, second ui.Rect) ui.Rect {
	left, top := max(first.X, second.X), max(first.Y, second.Y)
	return ui.Rect{X: left, Y: top, W: min(first.X+first.W, second.X+second.W) - left, H: min(first.Y+first.H, second.Y+second.H) - top}
}

func browseRectVisible(rect ui.Rect) bool {
	return rect.W > 0 && rect.H > 0
}

func browseUnit(value float32) float32 {
	return min(1, max(0, value))
}
