package main

import (
	"math"
	"time"

	"github.com/egoist/mygo/ui"
)

const (
	elasticCapsuleDuration         = 280 * time.Millisecond
	elasticCapsuleKeyboardDuration = 190 * time.Millisecond
	elasticCapsuleMaxCompression   = float32(0.15)
	elasticCapsuleLeadFinish       = float32(0.72)
	elasticCapsuleTrailStart       = float32(0.14)
	elasticCapsulePeakStretch      = float32(0.40)
)

var elasticCapsuleCurve = ui.CubicBezier(0.32, 0.72, 0, 1)

type elasticIndicatorKey struct {
	name string
}

type elasticIndicatorStyle struct {
	fill         ui.Color
	borderColor  ui.Color
	borderWidth  float32
	radius       float32
	shadow       bool
	shadowColor  ui.Color
	topHighlight ui.Color
	insetX       float32
	underlineH   float32
	vertical     bool
}

type elasticIndicatorState struct {
	hasTarget  bool
	activeKey  string
	fromRect   ui.Rect
	targetRect ui.Rect
	shownRect  ui.Rect
	started    time.Time
	duration   time.Duration
	animating  bool
}

// elasticCapsuleRect interpolates a shared indicator capsule from from to to
// with a leading-edge-first / trailing-edge-follow stretch along the primary
// travel axis and up to 15% perpendicular compression at maximum stretch.
func elasticCapsuleRect(from, to ui.Rect, progress float32, vertical bool) ui.Rect {
	t := browseUnit(progress)
	if t <= 0 {
		return from
	}
	if t >= 1 {
		return to
	}
	pBase := elasticCapsuleCurve(t)
	pLead := elasticCapsuleCurve(browseUnit(t / elasticCapsuleLeadFinish))
	pTrail := elasticCapsuleCurve(browseUnit((t - elasticCapsuleTrailStart) / (1 - elasticCapsuleTrailStart)))
	stretch := max(float32(0), pLead-pTrail)
	stretchNorm := browseUnit(stretch / elasticCapsulePeakStretch)

	fromCX, fromCY := from.X+from.W/2, from.Y+from.H/2
	toCX, toCY := to.X+to.W/2, to.Y+to.H/2
	dx := toCX - fromCX
	dy := toCY - fromCY
	absDX := float32(math.Abs(float64(dx)))
	absDY := float32(math.Abs(float64(dy)))

	if vertical || (absDY > absDX && absDY > max(from.H, to.H)*0.5) {
		var top, bottom float32
		if dy >= 0 {
			bottom = mixBrowseValue(from.Y+from.H, to.Y+to.H, pLead)
			top = mixBrowseValue(from.Y, to.Y, pTrail)
		} else {
			top = mixBrowseValue(from.Y, to.Y, pLead)
			bottom = mixBrowseValue(from.Y+from.H, to.Y+to.H, pTrail)
		}
		baseX := mixBrowseValue(from.X, to.X, pBase)
		baseW := mixBrowseValue(from.W, to.W, pBase)
		h := max(float32(0), bottom-top)
		travelScale := browseUnit(absDY / max(float32(12), min(from.H, to.H)))
		compress := elasticCapsuleMaxCompression * stretchNorm * travelScale
		if vertical {
			w := baseW * (1 - compress)
			x := baseX + (baseW-w)/2
			return ui.Rect{X: x, Y: top, W: w, H: h}
		}
		// Wrapped horizontal track jumping rows: compress vertical thickness gently.
		ch := h * (1 - compress)
		cy := top + (h-ch)/2
		return ui.Rect{X: baseX, Y: cy, W: baseW, H: ch}
	}

	var left, right float32
	if dx >= 0 {
		right = mixBrowseValue(from.X+from.W, to.X+to.W, pLead)
		left = mixBrowseValue(from.X, to.X, pTrail)
	} else {
		left = mixBrowseValue(from.X, to.X, pLead)
		right = mixBrowseValue(from.X+from.W, to.X+to.W, pTrail)
	}
	baseY := mixBrowseValue(from.Y, to.Y, pBase)
	baseH := mixBrowseValue(from.H, to.H, pBase)
	travelScale := browseUnit(absDX / max(float32(12), min(from.W, to.W)))
	compress := elasticCapsuleMaxCompression * stretchNorm * travelScale
	h := baseH * (1 - compress)
	y := baseY + (baseH-h)/2
	return ui.Rect{X: left, Y: y, W: max(float32(0), right-left), H: h}
}

func elasticIndicatorTarget(hostBounds, itemBounds ui.Rect, style elasticIndicatorStyle) ui.Rect {
	r := ui.Rect{
		X: itemBounds.X - hostBounds.X + style.insetX,
		Y: itemBounds.Y - hostBounds.Y,
		W: max(float32(0), itemBounds.W-style.insetX*2),
		H: itemBounds.H,
	}
	if style.underlineH > 0 {
		r.Y = r.Y + r.H - style.underlineH
		r.H = style.underlineH
	}
	return r
}

func (s *State) paintElasticIndicator(c *ui.Context, key string, host ui.Element, activeKey string, activeEl ui.Element, style elasticIndicatorStyle, keyboard bool) {
	st := ui.Local(host, elasticIndicatorKey{name: key}, func() elasticIndicatorState { return elasticIndicatorState{} })
	reduced := s.reducedMotion(c)
	resized := s.windowResized
	dark := c.Theme().Dark

	var indicator ui.Element
	indicator = ui.Box(c.Key(key + "-elastic-indicator")).
		Absolute().Top(0).Bottom(0).Left(0).Right(0).
		ZIndex(-1).IgnoreInput(true).AccessHidden(true).
		Draw(func(p *ui.Painter, hostBounds ui.Rect) {
			if activeKey == "" || !activeEl.Valid() || !indicator.Valid() {
				st.hasTarget = false
				st.activeKey = ""
				st.animating = false
				return
			}
			itemBounds := activeEl.LayoutBounds()
			if itemBounds.W <= 0 || itemBounds.H <= 0 {
				return
			}
			// Compute target in indicator-local coordinates using both elements'
			// unshifted LayoutBounds(). When an ancestor paints into an offscreen
			// group/effect layer, hostBounds is shifted into layer space while
			// LayoutBounds() stays in layout window coordinates; subtracting them
			// directly would offset the indicator by the ancestor's window origin.
			indicatorBounds := indicator.LayoutBounds()
			if indicatorBounds.W <= 0 || indicatorBounds.H <= 0 {
				indicatorBounds = hostBounds
			}
			now := p.Now()
			target := elasticIndicatorTarget(indicatorBounds, itemBounds, style)

			switch {
			case !st.hasTarget:
				st.hasTarget = true
				st.activeKey = activeKey
				st.fromRect = target
				st.targetRect = target
				st.shownRect = target
				st.animating = false
			case resized || reduced:
				st.activeKey = activeKey
				st.fromRect = target
				st.targetRect = target
				st.shownRect = target
				st.animating = false
			case st.activeKey != activeKey:
				current := st.shownRect
				if st.animating && st.duration > 0 {
					elapsed := now.Sub(st.started)
					if elapsed >= st.duration {
						current = st.targetRect
					} else if elapsed > 0 {
						current = elasticCapsuleRect(st.fromRect, st.targetRect, float32(elapsed)/float32(st.duration), style.vertical)
					}
				}
				dur := elasticCapsuleDuration
				if keyboard {
					dur = elasticCapsuleKeyboardDuration
				}
				st.activeKey = activeKey
				st.fromRect = current
				st.targetRect = target
				st.shownRect = current
				st.started = now
				st.duration = dur
				st.animating = true
			default:
				st.targetRect = target
			}

			drawn := st.targetRect
			if st.animating {
				elapsed := now.Sub(st.started)
				if elapsed >= st.duration || st.duration <= 0 {
					st.animating = false
					st.shownRect = st.targetRect
					drawn = st.targetRect
				} else {
					drawn = elasticCapsuleRect(st.fromRect, st.targetRect, float32(elapsed)/float32(st.duration), style.vertical)
					st.shownRect = drawn
					p.AnimationFrame()
				}
			} else {
				st.shownRect = drawn
			}

			absRect := ui.Rect{
				X: hostBounds.X + drawn.X,
				Y: hostBounds.Y + drawn.Y,
				W: drawn.W,
				H: drawn.H,
			}
			if absRect.W <= 0 || absRect.H <= 0 {
				return
			}
			radius := min(style.radius, min(absRect.W, absRect.H)/2)
			if style.shadow {
				p.Shadow(absRect, radius, 0, 1, 4, 0, style.shadowColor)
			}
			p.Fill(absRect, style.fill, radius)
			if style.borderWidth > 0 {
				p.Stroke(absRect, style.borderColor, radius, style.borderWidth)
			}
			if dark && style.topHighlight.A > 0 {
				p.Clip(absRect, radius, func() {
					p.Fill(ui.Rect{X: absRect.X, Y: absRect.Y, W: absRect.W, H: 1}, style.topHighlight, 0)
				})
			}
		})
}
