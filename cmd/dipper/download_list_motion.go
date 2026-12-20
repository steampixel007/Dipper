package main

import (
	"slices"
	"time"

	"github.com/egoist/mygo/ui"
)

type downloadListPiece struct {
	image   browseImagePart
	box     ui.Rect
	opacity float32
	group   string
	angle   float32
}

type downloadListFrame struct {
	gen    uint64
	pieces map[string]downloadListPiece
	order  []string
	boxes  map[string]ui.Rect
	bodies map[string]ui.Rect
	hits   map[string]ui.Rect
}

type downloadListAction struct {
	element ui.Element
	run     func()
}

type downloadListMotion struct {
	frame           uint64
	ready           bool
	query           string
	resetGen        int
	ids             []string
	reduced         bool
	search          bool
	viewport        ui.Rect
	clipTop         float32
	start           time.Time
	duration        time.Duration
	from            downloadListFrame
	shown           downloadListFrame
	spare           downloadListFrame
	current         downloadListFrame
	lastRest        downloadListFrame
	frameGen        uint64
	elements        map[string]ui.Element
	bodyElements    map[string]ui.Element
	actions         map[string]downloadListAction
	pending         string
	taskCount       int
	keyboard        bool
	clipped         map[string]bool
	ownsSearchExits bool
}

func (m *downloadListMotion) sync(c *ui.Context, frame uint64, query string, resetGen int, ids []string, searchDuration, reflowDuration time.Duration, reduced, resized bool) {
	if resized || !m.ready || resetGen != m.resetGen || reduced != m.reduced {
		*m = downloadListMotion{ready: true, query: query, resetGen: resetGen, ids: slices.Clone(ids), reduced: reduced}
	}
	m.frame = frame
	now := c.Now()
	membershipChanged := !slices.Equal(ids, m.ids)
	searchChanged := query != m.query && membershipChanged
	if searchChanged || (membershipChanged && reflowDuration > 0) || m.pending != "" {
		from := m.current
		// An input event can rebuild the view without painting its list.
		if len(from.pieces) == 0 {
			from = m.lastRest
		}
		if m.duration > 0 && m.shown.pieces != nil {
			from = m.shown
		}
		m.start, m.duration, m.from, m.shown = now, reflowDuration, from, from
		m.search = searchChanged && m.pending == ""
		if m.search {
			m.duration = searchDuration
		}
		if m.pending != "" {
			m.duration = 240 * time.Millisecond
			if m.keyboard {
				m.duration = 180 * time.Millisecond
			} else if m.taskCount >= 6 {
				m.duration = 300 * time.Millisecond
			}
			if m.clipped == nil {
				m.clipped = make(map[string]bool)
			}
			m.clipped[m.pending] = true
		}
		if reduced {
			m.duration = gridReducedDuration
		}
		m.pending = ""
	} else if m.duration > 0 && now.Sub(m.start) >= m.duration {
		m.stop()
	}
	m.query = query
	if membershipChanged {
		m.ids = slices.Clone(ids)
	}
	oldCurrent := m.current
	if m.spare.pieces != nil &&
		m.spare.gen != m.from.gen &&
		m.spare.gen != m.shown.gen &&
		m.spare.gen != m.lastRest.gen &&
		m.spare.gen != oldCurrent.gen {
		next := m.spare
		clear(next.pieces)
		clear(next.boxes)
		clear(next.bodies)
		clear(next.hits)
		next.order = next.order[:0]
		m.frameGen++
		next.gen = m.frameGen
		m.current = next
		m.spare = oldCurrent
	} else {
		m.frameGen++
		m.current = downloadListFrame{
			gen:    m.frameGen,
			pieces: make(map[string]downloadListPiece),
			boxes:  make(map[string]ui.Rect),
			bodies: make(map[string]ui.Rect),
		}
		if m.spare.pieces == nil {
			m.spare = oldCurrent
		}
	}
	if m.elements == nil {
		m.elements = make(map[string]ui.Element)
	} else {
		clear(m.elements)
	}
	if m.bodyElements == nil {
		m.bodyElements = make(map[string]ui.Element)
	} else {
		clear(m.bodyElements)
	}
	clear(m.actions)
	m.clipTop = 0
	if m.duration > 0 {
		c.After(m.duration - now.Sub(m.start))
	}
}

func (m *downloadListMotion) stop() {
	m.duration = 0
	m.from, m.shown = downloadListFrame{}, downloadListFrame{}
	m.clipped = nil
}

func (m *downloadListMotion) measureViewport(element ui.Element) {
	frame := m.frame
	element.Draw(func(_ *ui.Painter, box ui.Rect) {
		if m.frame == frame && element.Valid() {
			if b := element.Bounds(); b.W > 0 && b.H > 0 {
				box = b
			}
			m.viewport = box
			// Offscreen rows still have layout bounds, but their effects do not paint.
			for key, item := range m.elements {
				if item.Valid() {
					m.current.boxes[key] = item.LayoutBounds()
				}
			}
			for group, body := range m.bodyElements {
				if body.Valid() {
					m.current.bodies[group] = body.LayoutBounds()
				}
			}
			if len(m.actions) > 0 {
				if m.current.hits == nil {
					m.current.hits = make(map[string]ui.Rect, len(m.actions))
				} else {
					clear(m.current.hits)
				}
				for key, action := range m.actions {
					if !action.element.Valid() {
						continue
					}
					hit := intersectBrowseRects(action.element.Bounds(), box)
					if browseRectVisible(hit) && action.element.InView() && !action.element.IsDisabled() {
						m.current.hits[key] = hit
					}
				}
			}
		}
	})
}

func (m *downloadListMotion) measureClipTop(element ui.Element) {
	frame := m.frame
	element.Draw(func(_ *ui.Painter, box ui.Rect) {
		if m.frame == frame && element.Valid() {
			if b := element.Bounds(); b.W > 0 && b.H > 0 {
				box = b
			}
			m.clipTop = box.Y
		}
	})
}

func (m *downloadListMotion) bindAction(key string, element ui.Element, run func()) {
	if m.reduced {
		return
	}
	if m.actions == nil {
		m.actions = make(map[string]downloadListAction)
	}
	m.actions[key] = downloadListAction{element, run}
}

func (m *downloadListMotion) keepActionHits(c *ui.Context) {
	for key, hit := range m.from.hits {
		action, exists := m.actions[key]
		if !exists {
			continue
		}
		ui.Box(c.Key("list-action-hit-" + key)).Absolute().Left(0).Right(0).Top(0).Bottom(0).
			AccessHidden(true).Cursor(ui.CursorPointer).HitTest(func(x, y float32, _ ui.Rect) bool {
			current, enabled := m.current.hits[key]
			return m.duration > 0 && enabled && hit.Contains(x, y) && !current.Contains(x, y)
		}).OnClick(action.run)
	}
}

func (m *downloadListMotion) measureBody(group string, element ui.Element) {
	m.bodyElements[group] = element
}

func (m *downloadListMotion) progress(now time.Time) float32 {
	if m.duration == 0 {
		return 1
	}
	return browseUnit(float32(now.Sub(m.start)) / float32(m.duration))
}

func (m *downloadListMotion) chevron(c *ui.Context, group string, open bool, color ui.Color, paintedAngle *float32) {
	target := float32(0)
	if open {
		target = 90
	}
	ui.Box(c).Size(iconBoxSize, iconBoxSize).Shrink(0).Draw(func(p *ui.Painter, box ui.Rect) {
		angle := target
		if m.clipped[group] && !m.reduced {
			if from, ok := m.from.pieces["header-"+group]; ok {
				progress := m.progress(p.Now())
				angle = from.angle + (target-from.angle)*gridEaseInOut(progress)
				if progress < 1 && angle != target {
					p.AnimationFrame()
				}
			}
		}
		*paintedAngle = angle
		padding := (iconBoxSize - iconGlyphSize) / 2
		glyph := ui.Rect{X: box.X + padding, Y: box.Y + padding, W: iconGlyphSize, H: iconGlyphSize}
		p.Transform(ui.Rotation(angle), box.X+box.W/2, box.Y+box.H/2, func() {
			p.Icon(icons["next"], glyph, color)
		})
	})
}

func (m *downloadListMotion) capture(key, group string, element ui.Element, angle *float32) {
	m.elements[key] = element
	frame := m.frame
	element.Cache().Effect(browseCaptureEffect{margin: 4, paint: func(p *ui.Painter, box ui.Rect, part browseImagePart) {
		if m.frame != frame {
			if !m.ownsSearchExits || !m.search || m.duration == 0 {
				part.draw(p, part.box, 1)
			}
			return
		}
		atRest := m.duration == 0
		global := box
		if element.Valid() {
			if b := element.Bounds(); b.W > 0 && b.H > 0 {
				global = b
			}
		}
		windowPart := part
		windowPart.box.X += global.X - box.X
		windowPart.box.Y += global.Y - box.Y
		if browseRectVisible(intersectBrowseRects(windowPart.box, m.viewport)) {
			if _, ok := m.current.pieces[key]; !ok {
				m.current.order = append(m.current.order, key)
			}
			item := downloadListPiece{image: windowPart, box: global, opacity: 1, group: group}
			if angle != nil {
				item.angle = *angle
			}
			m.current.pieces[key] = item
			if atRest {
				m.lastRest = m.current
			}
		}
		if atRest {
			part.draw(p, part.box, 1)
		}
	}})
}

func (m *downloadListMotion) paint(c *ui.Context, key string, bridgeEmpty bool) {
	m.paintLayer(c, key, bridgeEmpty, true)
}

func (m *downloadListMotion) paintLayer(c *ui.Context, key string, bridgeEmpty, overlay bool) {
	if m.duration == 0 {
		return
	}
	frame := m.frame
	services := c.Services()
	layer := func() {
		if !m.reduced {
			m.keepActionHits(c)
		}
		var layerEl ui.Element
		layerEl = ui.Box(c.Key(key)).Absolute().Left(0).Top(0).Right(0).Bottom(0).
			IgnoreInput(true).AccessHidden(true).Draw(func(p *ui.Painter, layerBox ui.Rect) {
			if m.frame != frame || m.duration == 0 {
				return
			}
			if !browseRectVisible(m.viewport) {
				return
			}
			progress := m.progress(p.Now())
			travel := gridEaseInOut(progress)
			shown := downloadListFrame{gen: m.from.gen, pieces: make(map[string]downloadListPiece), bodies: make(map[string]ui.Rect), hits: m.from.hits}
			if !m.search {
				shown.boxes = make(map[string]ui.Rect, len(m.current.boxes))
				for key, to := range m.current.boxes {
					if from, ok := m.from.boxes[key]; ok && !m.reduced {
						to = downloadListTravel(from, to, travel)
					}
					shown.boxes[key] = to
				}
			}
			for group := range m.clipped {
				from, to := m.from.bodies[group], m.current.bodies[group]
				if from.W == 0 {
					from = to
					from.H = 0
				}
				if to.W == 0 {
					to = from
					to.H = 0
				}
				shown.bodies[group] = ui.Rect{
					X: to.X, Y: from.Y + (to.Y-from.Y)*travel, W: to.W,
					H: from.H + (to.H-from.H)*travel,
				}
			}
			for group, box := range m.current.bodies {
				if !m.clipped[group] {
					if from, ok := m.from.bodies[group]; ok && !m.search && !m.reduced {
						box = downloadListTravel(from, box, travel)
					}
					shown.bodies[group] = box
				}
			}
			enter := browseUnit((progress - .50) / .50)
			exit := browseUnit(progress / .30)
			if m.reduced {
				enter, exit = progress, progress
			} else if m.search && bridgeEmpty {
				hasOpaqueMatch := false
				for key, from := range m.from.pieces {
					if _, visible := m.current.pieces[key]; visible && from.opacity == 1 {
						hasOpaqueMatch = true
						break
					}
				}
				if !hasOpaqueMatch {
					// Keep enough of the old list visible until the new content takes over.
					exit = .4*exit + .6*enter
				}
			}
			var offset ui.Point
			if !overlay && layerEl.Valid() {
				if global := layerEl.Bounds(); global.W > 0 && global.H > 0 {
					// Ancestor transitions can carry a subpixel pin transform on p;
					// convert window-space snapshots back into p's local coordinates
					// without cancelling p's transform (which would re-enable pixel snapping).
					offset = ui.Point{X: layerBox.X - global.X, Y: layerBox.Y - global.Y}
				}
			}
			shift := func(r ui.Rect) ui.Rect {
				r.X += offset.X
				r.Y += offset.Y
				return r
			}
			draw := func(key string, item downloadListPiece) {
				if item.opacity <= 0 || item.image.bitmap == nil {
					return
				}
				paintItem := func() { item.image.draw(p, shift(item.image.box), item.opacity) }
				if m.clipped[item.group] && !m.reduced {
					if clip := shown.bodies[item.group]; clip.H > 0 {
						// Keep the paint margin of the first and last task at the full extent.
						clip.X, clip.W = m.viewport.X, m.viewport.W
						clip.Y -= 4
						clip.H += 8
						p.Clip(shift(clip), 0, paintItem)
					}
				} else {
					paintItem()
				}
				shown.pieces[key] = item
				shown.order = append(shown.order, key)
				if _, exists := shown.boxes[key]; exists {
					shown.boxes[key] = item.box
				}
			}
			paintPrevious := func(key string) {
				from := m.from.pieces[key]
				to, retained := m.current.pieces[key]
				if !retained {
					if box, stillLaidOut := m.current.boxes[key]; !m.search && stillLaidOut {
						if !m.reduced {
							draw(key, from.at(downloadListTravel(from.box, box, travel)))
						}
						return
					}
					if m.reduced || !m.clipped[from.group] {
						from.opacity *= 1 - exit
					}
					draw(key, from)
					return
				}
				if progress == 0 && (m.search || !m.reduced) {
					if from.image.bitmap != to.image.bitmap || from.image.pixels == to.image.pixels {
						draw(key, from)
						return
					}
					vis := to.at(from.box)
					vis.opacity = from.opacity
					draw(key, vis)
					return
				}
				if m.reduced {
					if from.box == to.box {
						to.opacity = from.opacity + (1-from.opacity)*progress
						draw(key, to)
						if m.search && progress < 1 && from.image.bitmap != nil && (from.image.bitmap != to.image.bitmap || from.image.pixels == to.image.pixels) {
							from.image.draw(p, shift(from.image.box), from.opacity*(1-progress))
						}
						return
					}
					if m.search && progress < 1 && from.image.bitmap != nil && (from.image.bitmap != to.image.bitmap || from.image.pixels == to.image.pixels) {
						from.image.draw(p, shift(from.image.box), from.opacity*(1-progress))
					}
					to.opacity = progress
					draw(key, to)
					return
				}
				to = to.at(downloadListTravel(from.box, to.box, travel))
				to.opacity = from.opacity + (1-from.opacity)*progress
				draw(key, to)
			}
			clipRect := m.viewport
			if m.clipTop > clipRect.Y {
				delta := m.clipTop - clipRect.Y
				clipRect.Y = m.clipTop
				clipRect.H = max(0, clipRect.H-delta)
			}
			p.Clip(shift(clipRect), 0, func() {
				for _, key := range m.from.order {
					// Preserve the layering of a partially blended search frame when interrupted.
					if _, exists := m.elements[key]; m.search || !exists {
						paintPrevious(key)
					}
				}
				for _, key := range m.current.order {
					if _, shared := m.from.pieces[key]; shared {
						continue
					}
					item := m.current.pieces[key]
					item.opacity = enter
					if !m.search {
						if from, existed := m.from.boxes[key]; existed {
							item.opacity = 1
							if !m.reduced {
								item = item.at(downloadListTravel(from, item.box, travel))
							}
						} else if !m.reduced && m.clipped[item.group] {
							item.opacity = 1
						}
					}
					draw(key, item)
				}
				if !m.search {
					for _, key := range m.from.order {
						if _, exists := m.elements[key]; exists {
							paintPrevious(key)
						}
					}
				}
			})
			m.shown = shown
			if progress < 1 {
				p.AnimationFrame()
			} else {
				services.Invalidate()
			}
		})
	}
	if overlay {
		ui.Overlay(c, layer)
	} else {
		layer()
	}
}

func downloadListTravel(from, to ui.Rect, progress float32) ui.Rect {
	to.Y = from.Y + (to.Y-from.Y)*progress
	return to
}

func (item downloadListPiece) at(box ui.Rect) downloadListPiece {
	item.image.box.X += box.X - item.box.X
	item.image.box.Y += box.Y - item.box.Y
	item.box = box
	return item
}
