package main

import (
	"math"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"
)

const (
	gridCardCaptureMargin = float32(32)
	gridTabSlideDistance  = float32(16)
)

type gridContextKey struct {
	major     string
	split     bool
	cols      int
	cardWidth int
}

type gridCardCapture struct {
	box      ui.Rect
	ownerBox ui.Rect
	image    browseImagePart
	opacity  float32
}

type gridTransition struct {
	started   time.Time
	duration  time.Duration
	dir       int
	disjoint  bool
	reduced   bool
	fromOrder []string
	from      map[string]gridCardCapture
	fromEmpty browseImagePart
}

type gridContinuity struct {
	hasLast    bool
	lastCtx    gridContextKey
	lastIDs    []string
	viewport   ui.Rect
	previous   map[string]gridCardCapture
	current    map[string]gridCardCapture
	shown      map[string]gridCardCapture
	emptyImage browseImagePart
	active     *gridTransition
}

func (m *gridContinuity) reset() {
	m.hasLast = false
	m.lastCtx = gridContextKey{}
	m.lastIDs = nil
	m.viewport = ui.Rect{}
	m.previous = nil
	m.current = nil
	m.shown = nil
	m.emptyImage = browseImagePart{}
	m.active = nil
}

func (m *gridContinuity) cancelActive() {
	m.active = nil
	m.shown = nil
}

func (s *State) prepareGridMotions(c *ui.Context) {
	reduced := s.reducedMotion(c)
	s.browseGridMotion.prepare(c, s.Page == "browse", reduced, s.windowResized)
	s.followGridMotion.prepare(c, s.Page == "following", reduced, s.windowResized)
}

func (s *State) paintGridMotions(c *ui.Context) {
	if s.Page == "browse" {
		excludeID := ""
		if s.browseMotion.flight != nil {
			excludeID = s.browseMotion.flight.id
		}
		s.browseGridMotion.paintOverlay(c, "browse-grid-motion", excludeID)
	}
	if s.Page == "following" {
		s.followGridMotion.paintOverlay(c, "follow-grid-motion", "")
	}
}

func (m *gridContinuity) prepare(c *ui.Context, keep, reduced, resized bool) {
	if !keep || resized {
		m.reset()
		return
	}
	if active := m.active; active != nil {
		elapsed := c.Now().Sub(active.started)
		if elapsed >= active.duration || (reduced && !active.reduced) {
			m.active = nil
			m.shown = nil
		} else {
			c.After(active.duration - elapsed)
		}
	}
	if len(m.current) > 0 {
		m.previous = m.current
		m.current = nil
	}
}

func (m *gridContinuity) animatingAt(now time.Time) bool {
	return m.active != nil && now.Sub(m.active.started) < m.active.duration
}

func (m *gridContinuity) sync(c *ui.Context, ctx gridContextKey, ids []string, dir int, search, keyboard, reduced bool) {
	splitChanged := m.hasLast && m.lastCtx.major == ctx.major && m.lastCtx.split != ctx.split
	if !m.hasLast || (m.lastCtx != ctx && !splitChanged) {
		m.hasLast = true
		m.lastCtx = ctx
		m.lastIDs = slices.Clone(ids)
		m.active = nil
		m.shown = nil
		return
	}
	m.lastCtx = ctx
	if !splitChanged && slices.Equal(m.lastIDs, ids) {
		return
	}
	prevIDs := m.lastIDs
	var from map[string]gridCardCapture
	if len(prevIDs) > 0 {
		from = m.snapshotFrom(c.Now())
	}
	m.lastIDs = slices.Clone(ids)
	if len(from) == 0 && len(ids) == 0 {
		m.active = nil
		m.shown = nil
		return
	}

	nextSet := make(map[string]bool, len(ids))
	for _, id := range ids {
		nextSet[id] = true
	}
	shared := false
	for _, id := range prevIDs {
		if nextSet[id] {
			shared = true
			break
		}
	}
	disjoint := !shared && len(prevIDs) > 0 && len(ids) > 0 && dir != 0

	dur := gridReflowDuration
	switch {
	case reduced:
		dur = gridReducedDuration
	case keyboard:
		dur = gridKeyboardReflowDuration
	case search:
		dur = gridSearchDuration
	}
	fromOrder := make([]string, 0, len(from))
	seenFrom := make(map[string]bool, len(from))
	for _, id := range prevIDs {
		if _, ok := from[id]; ok {
			fromOrder = append(fromOrder, id)
			seenFrom[id] = true
		}
	}
	var extraFrom []string
	for id := range from {
		if !seenFrom[id] {
			extraFrom = append(extraFrom, id)
		}
	}
	slices.Sort(extraFrom)
	fromOrder = append(fromOrder, extraFrom...)

	var fromEmpty browseImagePart
	if len(from) == 0 && len(ids) > 0 && m.emptyImage.bitmap != nil {
		fromEmpty = m.emptyImage
	}
	if len(ids) > 0 {
		m.emptyImage = browseImagePart{}
	}
	m.active = &gridTransition{
		started:   c.Now(),
		duration:  dur,
		dir:       dir,
		disjoint:  disjoint,
		reduced:   reduced,
		fromOrder: fromOrder,
		from:      from,
		fromEmpty: fromEmpty,
	}
	m.shown = from
	c.After(dur)
}

func (m *gridContinuity) snapshotFrom(now time.Time) map[string]gridCardCapture {
	source := m.previous
	if len(m.current) > 0 {
		source = m.current
	}
	if m.animatingAt(now) && len(m.shown) > 0 {
		out := make(map[string]gridCardCapture, len(m.shown))
		for id, card := range m.shown {
			if card.opacity > 0.02 && card.image.bitmap != nil && browseRectVisible(card.box) {
				out[id] = card
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	if len(source) == 0 {
		return nil
	}
	out := make(map[string]gridCardCapture, len(source))
	for id, card := range source {
		if card.image.bitmap == nil || !browseRectVisible(card.box) {
			continue
		}
		if browseRectVisible(m.viewport) && !browseRectVisible(intersectBrowseRects(card.box, m.viewport)) {
			continue
		}
		card.opacity = 1
		out[id] = card
	}
	return out
}

func (m *gridContinuity) captureCard(element ui.Element, id string) {
	element.Effect(browseCaptureEffect{
		margin: gridCardCaptureMargin,
		paint: func(p *ui.Painter, box ui.Rect, part browseImagePart) {
			if m.current == nil {
				m.current = make(map[string]gridCardCapture)
			}
			var prevImage browseImagePart
			if existing, ok := m.current[id]; ok {
				prevImage = existing.image
			} else if prev, ok := m.previous[id]; ok {
				prevImage = prev.image
			}
			retained := part.retain(p, prevImage)
			m.current[id] = gridCardCapture{
				box:      box,
				ownerBox: box,
				image:    retained,
				opacity:  1,
			}
			if !m.animatingAt(p.Now()) {
				part.draw(p, part.box, 1)
			}
		},
	})
}

func (m *gridContinuity) emptyFade(element ui.Element) {
	element.Effect(browseCaptureEffect{
		paint: func(p *ui.Painter, _ ui.Rect, part browseImagePart) {
			m.emptyImage = part.retain(p, m.emptyImage)
			opacity := m.emptyOpacity(p.Now())
			if opacity > 0 {
				part.draw(p, part.box, opacity)
			}
			if m.animatingAt(p.Now()) {
				p.AnimationFrame()
			}
		},
	})
}

func (m *gridContinuity) emptyOpacity(now time.Time) float32 {
	active := m.active
	if active == nil {
		return 1
	}
	elapsed := now.Sub(active.started)
	if elapsed >= active.duration {
		return 1
	}
	progress := browseUnit(float32(elapsed) / float32(active.duration))
	if active.reduced {
		return progress
	}
	return gridEaseOut(browseUnit((progress - 0.45) / 0.55))
}

func (m *gridContinuity) paintOverlay(c *ui.Context, key, excludeID string) {
	active := m.active
	if active == nil {
		return
	}
	ui.Overlay(c, func() {
		ui.Box(c.Key(key)).Absolute().Left(0).Right(0).Top(0).Bottom(0).
			IgnoreInput(true).AccessHidden(true).Draw(func(p *ui.Painter, viewport ui.Rect) {
			if m.active != active {
				return
			}
			now := p.Now()
			elapsed := now.Sub(active.started)
			if elapsed >= active.duration {
				m.shown = nil
				return
			}
			progress := browseUnit(float32(elapsed) / float32(active.duration))
			clip := m.viewport
			if !browseRectVisible(clip) {
				clip = viewport
			}
			shown := make(map[string]gridCardCapture, len(active.from)+len(m.current))

			p.Clip(clip, 0, func() {
				// 0. If transitioning from empty state back to matching cards, fade the
				// captured empty message out within the first 30% (or full 150ms under reduced motion).
				if active.fromEmpty.bitmap != nil {
					if active.reduced {
						if op := 1 - progress; op > 0.001 {
							active.fromEmpty.draw(p, active.fromEmpty.box, op)
						}
					} else if progress < 0.30 {
						op := 1 - gridEaseIn(browseUnit(progress/0.30))
						if op > 0.001 {
							active.fromEmpty.draw(p, active.fromEmpty.box, op)
						}
					}
				}
				// 1. Exiting cards sit beneath moving cards and fade out within the first 30%
				// (or 35% with opposite horizontal drift on a disjoint weekday switch).
				for _, id := range active.fromOrder {
					if id == excludeID {
						continue
					}
					from, ok := active.from[id]
					if !ok {
						continue
					}
					if _, stays := m.current[id]; stays {
						continue
					}
					if vis, ok := gridExitingCard(from, progress, active); ok {
						vis.draw(p)
						shown[id] = vis
					}
				}
				// 2. Newly entering cards fade in after 45% progress.
				for i := len(m.lastIDs) - 1; i >= 0; i-- {
					id := m.lastIDs[i]
					if id == excludeID {
						continue
					}
					to, ok := m.current[id]
					if !ok {
						continue
					}
					if _, had := active.from[id]; had {
						continue
					}
					if vis, ok := gridEnteringCard(to, progress, active); ok {
						vis.draw(p)
						shown[id] = vis
					}
				}
				// 3. Moving cards paint above stationary/exiting neighbors in deterministic
				// reverse target order so promoted items glide cleanly in front of demoted ones.
				for i := len(m.lastIDs) - 1; i >= 0; i-- {
					id := m.lastIDs[i]
					if id == excludeID {
						continue
					}
					to, ok := m.current[id]
					if !ok {
						continue
					}
					from, had := active.from[id]
					if !had {
						continue
					}
					if vis, ok := gridMovingCard(from, to, progress, active); ok {
						vis.draw(p)
						shown[id] = vis
					}
				}
			})

			m.shown = shown
			p.AnimationFrame()
		})
	})
}

func (card gridCardCapture) draw(p *ui.Painter) {
	if card.image.bitmap == nil || card.opacity <= 0.001 || !browseRectVisible(card.box) {
		return
	}
	dx := card.box.X - card.ownerBox.X
	dy := card.box.Y - card.ownerBox.Y
	dst := ui.Rect{
		X: card.image.box.X + dx,
		Y: card.image.box.Y + dy,
		W: card.image.box.W,
		H: card.image.box.H,
	}
	if card.ownerBox.W > 0 && card.ownerBox.H > 0 && (card.box.W != card.ownerBox.W || card.box.H != card.ownerBox.H) {
		sx := card.box.W / card.ownerBox.W
		sy := card.box.H / card.ownerBox.H
		dst = ui.Rect{
			X: card.box.X + (card.image.box.X-card.ownerBox.X)*sx,
			Y: card.box.Y + (card.image.box.Y-card.ownerBox.Y)*sy,
			W: card.image.box.W * sx,
			H: card.image.box.H * sy,
		}
	}
	card.image.draw(p, dst, card.opacity)
}

func gridExitingCard(from gridCardCapture, progress float32, active *gridTransition) (gridCardCapture, bool) {
	if active.reduced {
		op := from.opacity * (1 - progress)
		if op <= 0.001 {
			return gridCardCapture{}, false
		}
		from.opacity = op
		return from, true
	}
	exitWindow := float32(0.30)
	if active.disjoint {
		exitWindow = 0.35
	}
	if progress >= exitWindow {
		return gridCardCapture{}, false
	}
	p := browseUnit(progress / exitWindow)
	vis := from
	vis.opacity = from.opacity * (1 - gridEaseIn(p))
	if active.disjoint {
		vis.box.X -= gridTabSlideDistance * float32(active.dir) * gridEaseIn(p)
	}
	return vis, vis.opacity > 0.001
}

func gridEnteringCard(to gridCardCapture, progress float32, active *gridTransition) (gridCardCapture, bool) {
	if active.reduced {
		if progress <= 0.001 {
			return gridCardCapture{}, false
		}
		to.opacity = progress
		return to, true
	}
	enterStart := float32(0.45)
	if len(active.from) == 0 && active.fromEmpty.bitmap == nil {
		enterStart = 0
	}
	if progress <= enterStart {
		return gridCardCapture{}, false
	}
	p := gridEaseOut(browseUnit((progress - enterStart) / (1 - enterStart)))
	vis := to
	vis.opacity = p
	if active.disjoint {
		vis.box.X += gridTabSlideDistance * float32(active.dir) * (1 - p)
	}
	return vis, vis.opacity > 0.001
}

func gridMovingCard(from, to gridCardCapture, progress float32, active *gridTransition) (gridCardCapture, bool) {
	if active.reduced {
		to.opacity = 1
		return to, true
	}
	dx := float32(math.Abs(float64(to.box.X - from.box.X)))
	dy := float32(math.Abs(float64(to.box.Y - from.box.Y)))
	rowThreshold := max(float32(48), min(from.box.H, to.box.H)*0.4)
	colThreshold := float32(24)

	// Cross-row travel exits along the old row edge and enters along the new row
	// edge rather than crossing diagonally through the grid.
	if dy >= rowThreshold && dx >= colThreshold {
		step := min(max(from.box.W, to.box.W)*0.55, 110)
		forward := to.box.Y > from.box.Y
		const split = float32(0.45)
		if progress < split {
			p := gridEaseIn(browseUnit(progress / split))
			vis := from
			if forward {
				vis.box.X += step * p
			} else {
				vis.box.X -= step * p
			}
			vis.opacity = from.opacity * (1 - p)
			return vis, vis.opacity > 0.001
		}
		p := gridEaseOut(browseUnit((progress - split) / (1 - split)))
		vis := to
		if forward {
			vis.box.X -= step * (1 - p)
		} else {
			vis.box.X += step * (1 - p)
		}
		vis.opacity = p
		return vis, vis.opacity > 0.001
	}

	u := gridEaseInOut(progress)
	vis := to
	if vis.image.bitmap == nil {
		vis = from
	}
	vis.box.X = mixBrowseValue(from.box.X, to.box.X, u)
	vis.box.Y = mixBrowseValue(from.box.Y, to.box.Y, u)
	vis.box.W = mixBrowseValue(from.box.W, to.box.W, u)
	vis.box.H = mixBrowseValue(from.box.H, to.box.H, u)
	vis.opacity = mixBrowseValue(from.opacity, 1, browseUnit(progress/0.25))
	return vis, true
}

func gridEaseIn(t float32) float32 {
	t = browseUnit(t)
	return t * t
}

func gridEaseOut(t float32) float32 {
	t = browseUnit(t)
	u := 1 - t
	return 1 - u*u
}

func gridEaseInOut(t float32) float32 {
	t = browseUnit(t)
	if t < 0.5 {
		return 2 * t * t
	}
	u := -2*t + 2
	return 1 - u*u/2
}
