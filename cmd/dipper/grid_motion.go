package main

import (
	"slices"
	"time"

	"github.com/egoist/mygo/ui"
)

const (
	gridCardCaptureMargin = float32(32)
	gridTabSlideDistance  = float32(16)
	gridSeasonHoldLimit   = 350 * time.Millisecond
)

type gridContextKey struct {
	major     string
	origin    string
	split     bool
	cols      int
	cardWidth int
}

type gridCardCapture struct {
	box      ui.Rect
	ownerBox ui.Rect
	action   ui.Rect
	image    browseImagePart
	opacity  float32
	row      int
	grid     ui.Rect
	wrap     gridRowWrap
}

type gridRowEdge struct {
	row  int
	grid ui.Rect
	y    float32
	x    float32
}

type gridRowWrap struct {
	out, in gridRowEdge
	dir     float32
	passed  float32
}

type gridCardHit struct {
	card, action ui.Rect
}

type gridTransition struct {
	started   time.Time
	duration  time.Duration
	dir       int
	disjoint  bool
	reduced   bool
	fromOrder []string
	from      map[string]gridCardCapture
	hits      map[string]gridCardHit
	fromEmpty browseImagePart
	splitClip ui.Rect
}

type gridContinuity struct {
	hasLast    bool
	lastCtx    gridContextKey
	lastIDs    []string
	rows       map[string]int
	viewport   ui.Rect
	grid       ui.Rect
	previous   map[string]gridCardCapture
	current    map[string]gridCardCapture
	shown      map[string]gridCardCapture
	shownOrder []string
	held       map[string]gridCardCapture
	heldOrder  []string
	heldUntil  time.Time
	cards      map[string]ui.Element
	actions    map[string]ui.Element
	clicks     map[string]gridClick
	emptyImage browseImagePart
	active     *gridTransition
}

type gridClick struct {
	card, action func()
}

func (m *gridContinuity) reset() {
	m.hasLast = false
	m.lastCtx = gridContextKey{}
	m.lastIDs = nil
	m.rows = nil
	m.viewport = ui.Rect{}
	m.grid = ui.Rect{}
	m.previous = nil
	m.current = nil
	m.cancelActive()
	m.held, m.heldOrder = nil, nil
	m.cards = nil
	m.actions = nil
	m.clicks = nil
	m.emptyImage = browseImagePart{}
}

func (m *gridContinuity) cancelActive() {
	m.active = nil
	m.shown, m.shownOrder = nil, nil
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
	clear(m.clicks)
	clear(m.cards)
	clear(m.actions)
	if !keep || resized {
		m.reset()
		return
	}
	if active := m.active; active != nil {
		elapsed := c.Now().Sub(active.started)
		if elapsed >= active.duration || (reduced && !active.reduced) {
			m.cancelActive()
		} else {
			c.After(active.duration - elapsed)
		}
	}
	if len(m.current) > 0 {
		oldPrev := m.previous
		m.previous = m.current
		if m.active == nil && m.held == nil && oldPrev != nil {
			clear(oldPrev)
			m.current = oldPrev
		} else {
			m.current = nil
		}
	}
}

func (m *gridContinuity) animatingAt(now time.Time) bool {
	return m.active != nil && now.Sub(m.active.started) < m.active.duration
}

func (m *gridContinuity) holdSeason(c *ui.Context, origin string) bool {
	if !m.hasLast || m.lastCtx.origin != origin {
		m.reset()
		return false
	}
	if m.held == nil {
		if len(m.lastIDs) == 0 {
			return false
		}
		m.held = m.snapshotFrom(c.Now())
		m.heldOrder = m.lastIDs
		m.heldUntil = c.Now().Add(gridSeasonHoldLimit)
		if m.active != nil && m.shownOrder != nil {
			m.heldOrder = m.shownOrder
		}
		m.cancelActive()
	}
	if remaining := m.heldUntil.Sub(c.Now()); len(m.held) > 0 && remaining > 0 {
		c.After(remaining)
		return true
	}
	return false
}

func (m *gridContinuity) paintHeldSeason(element ui.Element) {
	element.Draw(func(p *ui.Painter, box ui.Rect) {
		p.Clip(intersectBrowseRects(box, m.viewport), 0, func() {
			for _, id := range m.heldOrder {
				if card, ok := m.held[id]; ok {
					card.draw(p)
				}
			}
		})
	})
}

func (m *gridContinuity) sync(c *ui.Context, ctx gridContextKey, ids []string, dir int, search, keyboard, reduced bool) {
	splitChanged := m.hasLast && m.lastCtx.major == ctx.major && m.lastCtx.split != ctx.split
	seasonChanged := m.hasLast && (m.lastCtx.major != ctx.major || m.held != nil)
	if !m.hasLast || m.lastCtx.origin != ctx.origin || (m.lastCtx != ctx && !splitChanged && !seasonChanged) {
		m.hasLast = true
		m.lastCtx = ctx
		m.setRows(ids, ctx.cols)
		m.cancelActive()
		m.held, m.heldOrder = nil, nil
		return
	}
	m.lastCtx = ctx
	if !splitChanged && !seasonChanged && slices.Equal(m.lastIDs, ids) {
		return
	}
	prevIDs := m.lastIDs
	from := m.snapshotFrom(c.Now())
	if m.held != nil {
		from = m.held
		m.held, m.heldOrder = nil, nil
	}
	m.setRows(ids, ctx.cols)
	if len(from) == 0 && len(ids) == 0 {
		m.cancelActive()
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
	var splitClip ui.Rect
	if splitChanged && !reduced {
		splitClip = m.viewport
	}
	if m.active != nil && !reduced {
		splitClip = gridViewportUnion(splitClip, m.active.splitClip)
	}
	hits := make(map[string]gridCardHit)
	for _, id := range prevIDs {
		if !nextSet[id] {
			continue
		}
		if m.active != nil {
			if hit, ok := m.active.hits[id]; ok {
				hits[id] = hit
				continue
			}
		}
		if card, ok := m.previous[id]; ok {
			if hit := intersectBrowseRects(card.ownerBox, m.viewport); browseRectVisible(hit) {
				hits[id] = gridCardHit{card: hit, action: card.action}
			}
		}
	}
	m.active = &gridTransition{
		started:   c.Now(),
		duration:  dur,
		dir:       dir,
		disjoint:  disjoint,
		reduced:   reduced,
		fromOrder: fromOrder,
		from:      from,
		hits:      hits,
		fromEmpty: fromEmpty,
		splitClip: splitClip,
	}
	m.shown, m.shownOrder = from, fromOrder
	c.After(dur)
}

func (m *gridContinuity) setRows(ids []string, cols int) {
	m.lastIDs = slices.Clone(ids)
	m.rows = make(map[string]int, len(ids))
	for i, id := range ids {
		m.rows[id] = i / cols
	}
}

func (m *gridContinuity) snapshotFrom(now time.Time) map[string]gridCardCapture {
	source := m.previous
	if len(m.current) > 0 {
		source = m.current
	}
	if m.animatingAt(now) && m.shown != nil {
		out := make(map[string]gridCardCapture, len(m.shown))
		for id, card := range m.shown {
			if card.opacity > 0.001 && card.image.bitmap != nil && browseRectVisible(card.box) {
				out[id] = card
			}
		}
		return out
	}
	if len(source) == 0 || len(m.lastIDs) == 0 {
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

func (m *gridContinuity) captureCard(element ui.Element, id string, cacheable, freezeRetain bool) {
	row := m.rows[id]
	if m.active != nil {
		if m.cards == nil {
			m.cards = make(map[string]ui.Element)
		}
		m.cards[id] = element
	}
	if cacheable {
		element.Cache()
	}
	element.Effect(browseCaptureEffect{
		margin: gridCardCaptureMargin,
		paint: func(p *ui.Painter, box ui.Rect, part browseImagePart) {
			if !element.Valid() {
				part.draw(p, part.box, 1)
				return
			}
			if m.current == nil {
				m.current = make(map[string]gridCardCapture)
			}
			var prevImage browseImagePart
			var prevBox ui.Rect
			if existing, ok := m.current[id]; ok {
				prevImage, prevBox = existing.image, existing.box
			} else if prev, ok := m.previous[id]; ok {
				prevImage, prevBox = prev.image, prev.box
			}
			if active := m.active; active != nil && active.from[id].image.canvas == prevImage.canvas {
				prevImage = browseImagePart{}
			}
			var retained browseImagePart
			if cacheable {
				retained = part
			} else if freezeRetain && m.active == nil && prevImage.bitmap != nil && prevImage.pixels == part.pixels && prevBox == box {
				retained = prevImage
				retained.box = part.box
			} else {
				retained = part.retain(p, prevImage)
			}
			var actionBox ui.Rect
			if act := m.actions[id]; act.Valid() {
				actionBox = act.LayoutBounds()
			}
			m.current[id] = gridCardCapture{
				box:      box,
				ownerBox: box,
				action:   actionBox,
				image:    retained,
				opacity:  1,
				row:      row,
				grid:     m.grid,
			}
			if !m.animatingAt(p.Now()) {
				part.draw(p, part.box, 1)
			}
		},
	})
}

func (m *gridContinuity) measureGrid(element ui.Element) {
	element.Draw(func(_ *ui.Painter, box ui.Rect) { m.grid = box })
}

func (m *gridContinuity) measureAction(element ui.Element, id string) {
	if m.actions == nil {
		m.actions = make(map[string]ui.Element)
	}
	m.actions[id] = element
}

func (m *gridContinuity) bindCardHit(id string, click, action func()) {
	if m.active == nil || m.active.reduced {
		return
	}
	if _, ok := m.active.hits[id]; !ok {
		return
	}
	if m.clicks == nil {
		m.clicks = make(map[string]gridClick)
	}
	m.clicks[id] = gridClick{card: click, action: action}
}

func (m *gridContinuity) keepCardHits(c *ui.Context) {
	active := m.active
	if len(m.clicks) == 0 {
		return
	}
	for _, id := range m.lastIDs {
		click, ok := m.clicks[id]
		if !ok {
			continue
		}
		hit := active.hits[id]
		alias := func(key string, box ui.Rect, run func(), nested bool) {
			ui.Box(c.Key(key + id)).Absolute().Top(0).Bottom(0).Left(0).Right(0).
				AccessHidden(true).Cursor(ui.CursorPointer).HitTest(func(x, y float32, _ ui.Rect) bool {
				if m.active != active || !box.Contains(x, y) {
					return false
				}
				if !nested && click.action != nil && hit.action.Contains(x, y) {
					return false
				}
				current := m.current[id]
				// Let an overlapping live control receive the click if it leads to the same action.
				inAction := click.action != nil && current.action.Contains(x, y)
				return !current.ownerBox.Contains(x, y) || inAction != nested
			}).OnClick(run)
		}
		alias("grid-card-hit-", hit.card, click.card, false)
		if actionHit := intersectBrowseRects(hit.card, hit.action); click.action != nil && browseRectVisible(actionHit) {
			alias("grid-action-hit-", actionHit, click.action, true)
		}
	}
}

func (m *gridContinuity) emptyFade(element ui.Element) {
	element.Cache().Effect(browseCaptureEffect{
		paint: func(p *ui.Painter, _ ui.Rect, part browseImagePart) {
			m.emptyImage = part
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
				m.shown, m.shownOrder = nil, nil
				return
			}
			progress := browseUnit(float32(elapsed) / float32(active.duration))
			clip := gridViewportUnion(m.viewport, active.splitClip)
			if !browseRectVisible(clip) {
				clip = viewport
			}
			shown := make(map[string]gridCardCapture, len(active.from)+len(m.current))
			shownOrder := make([]string, 0, len(active.from)+len(m.current))
			var moving []string
			draw := func(id string, card gridCardCapture) {
				card.draw(p)
				shown[id] = card
				shownOrder = append(shownOrder, id)
			}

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
					if _, stays := m.cards[id]; stays {
						continue
					}
					if vis, ok := gridExitingCard(from, progress, active); ok {
						draw(id, vis)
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
						draw(id, vis)
					}
				}
				// 3. Shared cards move in reverse target order above cards that did not move.
				for i := len(m.lastIDs) - 1; i >= 0; i-- {
					id := m.lastIDs[i]
					if id == excludeID {
						continue
					}
					from, had := active.from[id]
					if !had {
						continue
					}
					to, ok := m.current[id]
					if !ok {
						card, mounted := m.cards[id]
						if !mounted || !card.Valid() {
							continue
						}
						// Culled cards still have layout bounds even when their effect did not paint.
						to = from
						to.box, to.row, to.grid = card.LayoutBounds(), m.rows[id], m.grid
						to.wrap = gridRowWrap{}
						if !browseRectVisible(to.box) {
							continue
						}
					}
					if vis, ok := gridMovingCard(from, to, progress, active); ok {
						if !active.reduced && (from.wrap.dir != 0 || from.box.X != to.box.X ||
							from.box.Y != to.box.Y || from.box.W != to.box.W || from.row != to.row) {
							shown[id] = vis
							moving = append(moving, id)
						} else {
							draw(id, vis)
						}
					}
				}
				for _, id := range moving {
					draw(id, shown[id])
				}
			})

			m.shown, m.shownOrder = shown, shownOrder
			p.AnimationFrame()
		})
	})
}

func gridViewportUnion(a, b ui.Rect) ui.Rect {
	if !browseRectVisible(a) {
		return b
	}
	if !browseRectVisible(b) {
		return a
	}
	x, y := min(a.X, b.X), min(a.Y, b.Y)
	return ui.Rect{X: x, Y: y, W: max(a.X+a.W, b.X+b.W) - x, H: max(a.Y+a.H, b.Y+b.H) - y}
}

func (card gridCardCapture) draw(p *ui.Painter) {
	if wrap := card.wrap; wrap.dir != 0 {
		card.box.X = wrap.out.x - card.box.W*(1-wrap.passed)
		if wrap.dir < 0 {
			card.box.X = wrap.out.x - card.box.W*wrap.passed
		}
		card.box.Y = wrap.out.y
		card.drawAtEdge(p, wrap.out.x, wrap.dir)
		card.box.X += wrap.in.x - wrap.out.x
		card.box.Y = wrap.in.y
		card.drawAtEdge(p, wrap.in.x, -wrap.dir)
		return
	}
	card.drawImage(p)
}

func (card gridCardCapture) drawAtEdge(p *ui.Painter, edge, dir float32) {
	clip := card.imageBounds()
	if dir > 0 {
		clip.W = edge - clip.X
	} else {
		clip.W -= edge - clip.X
		clip.X = edge
	}
	p.Clip(clip, 0, func() { card.drawImage(p) })
}

func (card gridCardCapture) drawImage(p *ui.Painter) {
	if card.image.bitmap == nil || card.opacity <= 0.001 || !browseRectVisible(card.box) {
		return
	}
	card.image.draw(p, card.imageBounds(), card.opacity)
}

func (card gridCardCapture) imageBounds() ui.Rect {
	// Grid rows can stretch to fill the viewport without changing the cover's aspect ratio.
	scale := card.box.W / card.ownerBox.W
	return ui.Rect{
		X: card.box.X + (card.image.box.X-card.ownerBox.X)*scale,
		Y: card.box.Y + (card.image.box.Y-card.ownerBox.Y)*scale,
		W: card.image.box.W * scale,
		H: card.image.box.H * scale,
	}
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
	if progress == 0 {
		if from.image.canvas == nil {
			vis := from
			vis.image = to.image
			vis.ownerBox = to.ownerBox
			return vis, true
		}
		return from, true
	}

	u := gridEaseInOut(progress)
	if from.wrap.dir != 0 {
		var frame gridCardCapture
		frame, u = finishGridWrap(from, to, u)
		if u == 0 {
			return frame, true
		}
		from = frame
	}
	vis := to
	vis.box.W = mixBrowseValue(from.box.W, to.box.W, u)
	vis.box.H = mixBrowseValue(from.box.H, to.box.H, u)
	vis.opacity = mixBrowseValue(from.opacity, 1, browseUnit(progress/0.25))
	if from.row != to.row && browseRectVisible(from.grid) && browseRectVisible(to.grid) {
		return wrapGridCard(vis, from, to, u), true
	}
	vis.box.X = mixBrowseValue(from.box.X, to.box.X, u)
	vis.box.Y = mixBrowseValue(from.box.Y, to.box.Y, u)
	return vis, true
}

func wrapGridCard(vis, from, to gridCardCapture, t float32) gridCardCapture {
	dir := float32(1)
	outX, inX := from.grid.X+from.grid.W, to.grid.X
	outGap, inGap := outX-from.box.X-from.box.W, to.box.X-inX
	if to.row < from.row {
		dir = -1
		outX, inX = from.grid.X, to.grid.X+to.grid.W
		outGap, inGap = from.box.X-outX, inX-to.box.X-to.box.W
	}
	// The distance along the rows includes one whole card width shared across both edges.
	outGap, inGap = max(0, outGap), max(0, inGap)
	cardWidth := (from.box.W + to.box.W) / 2
	travel := t * (outGap + cardWidth + inGap)
	vis.box.Y = from.box.Y
	switch {
	case travel < outGap:
		vis.box.X = mixBrowseValue(from.box.X, gridEdgeX(outX, vis.box.W, dir), travel/outGap)
		vis.row, vis.grid = from.row, from.grid
	case travel < outGap+cardWidth:
		vis.wrap = gridRowWrap{
			out:    gridRowEdge{row: from.row, grid: from.grid, y: from.box.Y, x: outX},
			in:     gridRowEdge{row: to.row, grid: to.grid, y: to.box.Y, x: inX},
			dir:    dir,
			passed: (travel - outGap) / cardWidth,
		}
	default:
		vis.box.X = to.box.X
		if inGap > 0 {
			vis.box.X = mixBrowseValue(gridEdgeX(inX, vis.box.W, -dir), to.box.X, (travel-outGap-cardWidth)/inGap)
		}
		vis.box.Y = to.box.Y
	}
	return vis
}

// An interrupted split already has pixels on both rows. Gather them onto one
// row along the same edges before taking a new route.
func finishGridWrap(from, to gridCardCapture, t float32) (gridCardCapture, float32) {
	wrap := from.wrap
	edge, dir, end := wrap.in, -wrap.dir, float32(1)
	if to.row == wrap.out.row || (to.row != wrap.in.row && wrap.passed < 0.5) {
		edge, dir, end = wrap.out, wrap.dir, 0
	}
	remaining := wrap.passed
	if end == 1 {
		remaining = 1 - remaining
	}
	lead := remaining / 2
	if t < lead {
		from.wrap.passed = mixBrowseValue(wrap.passed, end, t/lead)
		return from, 0
	}
	from.box.X = gridEdgeX(edge.x, from.box.W, dir)
	from.box.Y = edge.y
	from.row, from.grid = edge.row, edge.grid
	from.wrap = gridRowWrap{}
	return from, (t - lead) / (1 - lead)
}

func gridEdgeX(edge, width, dir float32) float32 {
	if dir > 0 {
		return edge - width
	}
	return edge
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
