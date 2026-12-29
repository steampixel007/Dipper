package main

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

const (
	cascadingOpenDelay  = 120 * time.Millisecond
	cascadingCloseDelay = 300 * time.Millisecond
	safeTrianglePadding = float32(8)
)

type cascadingMenuItem struct {
	Key         string
	Label       string
	AccessLabel string
	Disabled    bool
	Danger      bool
	Separator   bool
	Action      func()
	ActionFrom  func(ui.Element)
	Submenu     []cascadingMenuItem
}

type cascadingMenuKey struct {
	name string
}

type cascadingMenuState struct {
	keyboard       bool
	subKeyboard    bool
	keyNavigation  bool
	focusPending   bool
	activeIdx      int
	activeKey      string
	openSubIdx     int
	drawnSubIdx    int
	drawnSubActive int
	subActiveIdx   int
	focusLevel     int
	pendingOpenIdx int
	pendingOpenAt  time.Time
	pendingCloseAt time.Time
	lastPtr        ui.Point
	hasLastPtr     bool
	ptrMovedAt     time.Time
	triAnchor      ui.Point
	hasTriAnchor   bool
	parentRect     ui.Rect
	subRect        ui.Rect
	itemRects      []ui.Rect
	mainMotion     cascadingPanelMotion
	subMotion      cascadingPanelMotion
}

func (st *cascadingMenuState) reset() {
	st.keyboard = false
	st.subKeyboard = false
	st.keyNavigation = false
	st.focusPending = false
	st.activeIdx = -1
	st.activeKey = ""
	st.openSubIdx = -1
	st.drawnSubIdx = -1
	st.drawnSubActive = -1
	st.subActiveIdx = -1
	st.focusLevel = 0
	st.pendingOpenIdx = -1
	st.pendingOpenAt = time.Time{}
	st.pendingCloseAt = time.Time{}
	st.hasLastPtr = false
	st.ptrMovedAt = time.Time{}
	st.hasTriAnchor = false
	st.parentRect = ui.Rect{}
	st.subRect = ui.Rect{}
	st.itemRects = st.itemRects[:0]
}

type cascadingPanelFrame struct {
	progress float32
	reveal   time.Duration
}

type cascadingPanelMotion struct {
	open, reduced  bool
	revealKeyboard bool
	from           cascadingPanelFrame
	started        time.Time
	duration       time.Duration
	spring         ui.SpringOptions
}

const cascadingRevealEnd = 355 * time.Millisecond

func (m *cascadingPanelMotion) frame(now time.Time) cascadingPanelFrame {
	if m.started.IsZero() {
		return m.from
	}
	elapsed := now.Sub(m.started)
	t := min(1, float32(elapsed)/float32(m.duration))
	if m.open {
		progress := ui.EaseOut(t)
		if !m.reduced && t < 1 {
			progress = min(1, float32(m.spring.Progress(elapsed)))
		}
		return cascadingPanelFrame{
			progress: m.from.progress + (1-m.from.progress)*progress,
			reveal:   min(cascadingRevealEnd, m.from.reveal+elapsed),
		}
	}
	exit := elasticCapsuleCurve(t)
	if m.reduced {
		exit = ui.EaseIn(t)
	}
	return cascadingPanelFrame{
		progress: m.from.progress * (1 - exit),
		reveal:   time.Duration(float32(m.from.reveal) * max(0, 1-t/0.3)),
	}
}

func (m *cascadingPanelMotion) update(c *ui.Context, open, keyboard, reduced, resized bool, spring ui.SpringOptions) cascadingPanelFrame {
	now := c.Now()
	current := m.frame(now)
	if resized || (m.reduced != reduced && current.progress > 0) {
		*m = cascadingPanelMotion{open: open, reduced: reduced}
		if open {
			m.from = cascadingPanelFrame{progress: 1, reveal: cascadingRevealEnd}
		}
		return m.from
	}
	if open != m.open {
		duration := spring.Duration
		revealKeyboard := m.revealKeyboard
		if open && current.progress == 0 {
			revealKeyboard = keyboard
		}
		switch {
		case reduced:
			duration = 150 * time.Millisecond
		case !open && keyboard:
			duration = 120 * time.Millisecond
		case !open:
			duration = 160 * time.Millisecond
		}
		*m = cascadingPanelMotion{
			open: open, reduced: reduced, revealKeyboard: revealKeyboard,
			from: current, started: now, duration: duration, spring: spring,
		}
	}
	if now.Before(m.started.Add(m.duration)) {
		c.AnimationFrame()
	}
	return m.frame(now)
}

func cascadingCorner(bounds ui.Rect, anchor ui.Anchor) ui.Point {
	corner := ui.Point{X: bounds.X, Y: bounds.Y}
	switch anchor {
	case ui.AnchorTopRight, ui.AnchorBottomRight, ui.AnchorTopEnd, ui.AnchorBottomEnd:
		corner.X += bounds.W
	}
	switch anchor {
	case ui.AnchorBottomLeft, ui.AnchorBottomRight, ui.AnchorBottomStart, ui.AnchorBottomEnd:
		corner.Y += bounds.H
	}
	return corner
}

func (f cascadingPanelFrame) apply(panel ui.Element, live, reduced bool, offset func(ui.Anchor) ui.Point) {
	panel.Transition(ui.ElementTransition{Duration: -1}).IgnoreInput(!live).AccessHidden(!live)
	if reduced {
		panel.Opacity(f.progress)
		return
	}
	if f.progress == 1 && offset == nil {
		return
	}
	panel.Cache().Effect(browseCaptureEffect{paint: func(p *ui.Painter, bounds ui.Rect, part browseImagePart) {
		if !panel.Valid() {
			part.draw(p, part.box, 1)
			return
		}
		at, self := panel.AttachedAnchors()
		pivot := cascadingCorner(bounds, self)
		target := f.scaledBox(part.box, pivot)
		if offset != nil {
			delta := offset(at)
			target.X += delta.X
			target.Y += delta.Y
		}
		part.draw(p, target, 1)
	}})
}

func (f cascadingPanelFrame) scaledBox(box ui.Rect, pivot ui.Point) ui.Rect {
	return ui.Rect{
		X: pivot.X + (box.X-pivot.X)*f.progress,
		Y: pivot.Y + (box.Y-pivot.Y)*f.progress,
		W: box.W * f.progress,
		H: box.H * f.progress,
	}
}

// pointInSafeTriangle reports whether pointer p lies within the triangle formed
// by anchor and the top/bottom edges of subRect nearest anchor (extended by
// pad DIPs) while on the approaching side of subRect.
func pointInSafeTriangle(p, anchor ui.Point, subRect ui.Rect, pad float32) bool {
	if subRect.W <= 0 || subRect.H <= 0 {
		return false
	}
	var edgeX float32
	switch {
	case anchor.X <= subRect.X:
		edgeX = subRect.X
	case anchor.X >= subRect.X+subRect.W:
		edgeX = subRect.X + subRect.W
	default:
		return false
	}
	// Reject movement away from the submenu's nearest edge.
	if (edgeX-anchor.X)*(p.X-anchor.X) < 0 {
		return false
	}
	v0 := anchor
	v1 := ui.Point{X: edgeX, Y: subRect.Y - pad}
	v2 := ui.Point{X: edgeX, Y: subRect.Y + subRect.H + pad}
	cross := func(u, v, w ui.Point) float32 {
		return (u.X-w.X)*(v.Y-w.Y) - (v.X-w.X)*(u.Y-w.Y)
	}
	d1 := cross(p, v0, v1)
	d2 := cross(p, v1, v2)
	d3 := cross(p, v2, v0)
	hasNeg := d1 < 0 || d2 < 0 || d3 < 0
	hasPos := d1 > 0 || d2 > 0 || d3 > 0
	return !(hasNeg && hasPos)
}

func towardSubmenuEdge(prev, cur ui.Point, subRect ui.Rect) bool {
	if subRect.W <= 0 || subRect.H <= 0 {
		return false
	}
	edgeX := subRect.X
	if prev.X >= subRect.X+subRect.W {
		edgeX = subRect.X + subRect.W
	}
	prevDist := math.Abs(float64(edgeX - prev.X))
	curDist := math.Abs(float64(edgeX - cur.X))
	return curDist < prevDist-0.25
}

func rectContainsPoint(r ui.Rect, p ui.Point) bool {
	return r.W > 0 && r.H > 0 && p.X >= r.X && p.X <= r.X+r.W && p.Y >= r.Y && p.Y <= r.Y+r.H
}

func firstEnabledMenuItem(items []cascadingMenuItem) int {
	for i, it := range items {
		if !it.Separator && !it.Disabled {
			return i
		}
	}
	return -1
}

func stepMenuItem(items []cascadingMenuItem, cur, delta int) int {
	n := len(items)
	if n == 0 {
		return -1
	}
	start := cur
	if start < 0 || start >= n {
		if delta >= 0 {
			return firstEnabledMenuItem(items)
		}
		for i := n - 1; i >= 0; i-- {
			if !items[i].Separator && !items[i].Disabled {
				return i
			}
		}
		return -1
	}
	for step := 1; step <= n; step++ {
		idx := ((start+delta*step)%n + n) % n
		if !items[idx].Separator && !items[idx].Disabled {
			return idx
		}
	}
	return cur
}

func (st *cascadingMenuState) selectItem(items []cascadingMenuItem, index int) {
	if index < 0 || index >= len(items) {
		st.activeIdx, st.activeKey = -1, ""
		return
	}
	st.activeIdx, st.activeKey = index, items[index].Key
}

func (st *cascadingMenuState) trackPointer(c *ui.Context, items []cascadingMenuItem, ptr ui.Point, overWin bool) {
	now := c.Now()
	prevPtr := st.lastPtr
	hadPrev := st.hasLastPtr
	moved := false
	if overWin {
		moved = !st.hasLastPtr || math.Abs(float64(ptr.X-st.lastPtr.X)) > 0.5 || math.Abs(float64(ptr.Y-st.lastPtr.Y)) > 0.5
		if moved {
			st.lastPtr = ptr
			st.hasLastPtr = true
			st.ptrMovedAt = now
		}
	}

	if st.keyNavigation {
		if !moved || !hadPrev {
			return
		}
		st.keyNavigation = false
	}

	// Determine which parent item currently holds the pointer using previous frame bounds.
	hoveredIdx := -1
	if overWin && len(st.itemRects) == len(items) {
		for i, r := range st.itemRects {
			if rectContainsPoint(r, ptr) {
				hoveredIdx = i
				break
			}
		}
	}

	// Update open/close timers and safe-triangle logic.
	if st.openSubIdx >= 0 && st.openSubIdx < len(items) {
		var openItemRect ui.Rect
		if st.openSubIdx < len(st.itemRects) {
			openItemRect = st.itemRects[st.openSubIdx]
		}
		overOpenItem := overWin && rectContainsPoint(openItemRect, ptr)
		overSub := overWin && rectContainsPoint(st.subRect, ptr)
		overParent := overWin && rectContainsPoint(st.parentRect, ptr)

		switch {
		case overOpenItem:
			st.triAnchor = ptr
			st.hasTriAnchor = true
			st.selectItem(items, st.openSubIdx)
			st.pendingCloseAt = time.Time{}
			st.pendingOpenIdx = -1
			st.pendingOpenAt = time.Time{}
		case overSub:
			st.pendingCloseAt = time.Time{}
			st.pendingOpenIdx = -1
			st.pendingOpenAt = time.Time{}
		case overParent && hoveredIdx >= 0 && hoveredIdx != st.openSubIdx && !items[hoveredIdx].Disabled && !items[hoveredIdx].Separator:
			inTri := st.hasTriAnchor && pointInSafeTriangle(ptr, st.triAnchor, st.subRect, safeTrianglePadding)
			movingToward := !moved || !hadPrev || towardSubmenuEdge(prevPtr, ptr, st.subRect)
			dwell := now.Sub(st.ptrMovedAt)
			stoppedTooLong := !st.ptrMovedAt.IsZero() && dwell >= cascadingOpenDelay
			if inTri && movingToward && !stoppedTooLong {
				st.pendingCloseAt = time.Time{}
				remaining := cascadingOpenDelay - dwell
				if remaining > 0 {
					c.After(remaining)
				}
			} else {
				st.selectItem(items, hoveredIdx)
				st.openSubIdx = -1
				st.subActiveIdx = -1
				st.focusLevel = 0
				st.pendingCloseAt = time.Time{}
				st.hasTriAnchor = false
				if len(items[hoveredIdx].Submenu) > 0 {
					st.pendingOpenIdx = hoveredIdx
					st.pendingOpenAt = now.Add(cascadingOpenDelay)
					c.After(cascadingOpenDelay)
				} else {
					st.pendingOpenIdx = -1
					st.pendingOpenAt = time.Time{}
				}
			}
		default:
			inGapTri := overWin && st.hasTriAnchor && pointInSafeTriangle(ptr, st.triAnchor, st.subRect, safeTrianglePadding) && (!moved || !hadPrev || towardSubmenuEdge(prevPtr, ptr, st.subRect))
			if inGapTri && (st.ptrMovedAt.IsZero() || now.Sub(st.ptrMovedAt) < cascadingCloseDelay) {
				st.pendingCloseAt = time.Time{}
				c.After(cascadingCloseDelay)
			} else {
				if st.pendingCloseAt.IsZero() {
					st.pendingCloseAt = now.Add(cascadingCloseDelay)
				}
				if !now.Before(st.pendingCloseAt) {
					st.openSubIdx = -1
					st.subActiveIdx = -1
					st.focusLevel = 0
					st.pendingCloseAt = time.Time{}
					st.hasTriAnchor = false
				} else {
					c.After(st.pendingCloseAt.Sub(now))
				}
			}
		}
	} else if overWin && hoveredIdx >= 0 && !items[hoveredIdx].Disabled && !items[hoveredIdx].Separator {
		st.selectItem(items, hoveredIdx)
		if len(items[hoveredIdx].Submenu) > 0 {
			if st.pendingOpenIdx != hoveredIdx {
				st.pendingOpenIdx = hoveredIdx
				st.pendingOpenAt = now.Add(cascadingOpenDelay)
				c.After(cascadingOpenDelay)
			} else if !now.Before(st.pendingOpenAt) {
				st.openSubIdx = hoveredIdx
				st.subKeyboard = false
				st.pendingOpenIdx = -1
				st.pendingOpenAt = time.Time{}
				st.pendingCloseAt = time.Time{}
				st.triAnchor = ptr
				st.hasTriAnchor = true
			} else {
				c.After(st.pendingOpenAt.Sub(now))
			}
		} else {
			st.pendingOpenIdx = -1
			st.pendingOpenAt = time.Time{}
		}
	} else {
		st.pendingOpenIdx = -1
		st.pendingOpenAt = time.Time{}
	}
}

func cascadingMenuRow(c *ui.Context, key string, item cascadingMenuItem) ui.Element {
	label := item.AccessLabel
	if label == "" {
		label = item.Label
	}
	row := ui.ButtonBase(c.Key(key)).Label(label).FillWidth().AlignItems(ui.Center).
		Cursor(ui.CursorPointer).Disabled(item.Disabled)
	libraryMenuRowStyle(row)
	return row
}

func cascadingMenu(c *ui.Context, key string, anchor ui.Element, open *bool, reduced, resized bool, items []cascadingMenuItem) {
	st := ui.Local(anchor, cascadingMenuKey{name: key}, func() cascadingMenuState {
		var init cascadingMenuState
		init.reset()
		return init
	})
	if *open && !st.mainMotion.open {
		if st.mainMotion.frame(c.Now()).progress == 0 {
			st.reset()
		}
		st.keyboard = anchor.FocusVisible()
		st.keyNavigation = st.keyboard
		st.focusPending = true
		if st.keyboard {
			st.selectItem(items, firstEnabledMenuItem(items))
		}
	} else if !*open && anchor.Clicked() {
		st.keyboard = anchor.FocusVisible()
	}
	mainSpring := popupTransition.Animation.Spring
	if st.keyboard {
		mainSpring = libraryKeyboardMotion.Spring
	}
	main := st.mainMotion.update(c, *open, st.keyboard, reduced, resized, mainSpring)
	if !*open && main.progress == 0 {
		st.reset()
		st.subMotion = cascadingPanelMotion{}
		return
	}

	focus := func(target ui.Element) {
		if target.Valid() && !target.IsDisabled() {
			target.Focus(ui.FocusOptions{PreventScroll: true})
		}
	}
	closeSub := func() {
		st.openSubIdx, st.subActiveIdx, st.focusLevel = -1, -1, 0
		st.pendingOpenIdx = -1
		st.pendingOpenAt, st.pendingCloseAt = time.Time{}, time.Time{}
		st.hasTriAnchor = false
	}
	dismiss := func(keyboard bool, action func()) {
		st.keyboard = keyboard
		st.subKeyboard = keyboard
		*open = false
		focus(anchor)
		if action != nil {
			action()
		}
	}
	openSub := func(idx int, keyboard bool) {
		st.selectItem(items, idx)
		st.openSubIdx = idx
		st.pendingOpenIdx = -1
		st.pendingOpenAt, st.pendingCloseAt = time.Time{}, time.Time{}
		st.subKeyboard = keyboard
		if keyboard {
			st.keyNavigation, st.focusPending = true, true
			st.focusLevel = 1
			st.subActiveIdx = firstEnabledMenuItem(items[idx].Submenu)
		}
	}
	leaveSub := func() {
		if st.openSubIdx >= 0 {
			st.selectItem(items, st.openSubIdx)
			st.subKeyboard = true
			st.keyNavigation, st.focusPending = true, true
			closeSub()
		}
	}
	if *open {
		if i := st.activeIdx; i >= 0 && (i >= len(items) || items[i].Key != st.activeKey || items[i].Disabled) {
			index := slices.IndexFunc(items, func(item cascadingMenuItem) bool {
				return item.Key == st.activeKey && !item.Disabled && !item.Separator
			})
			if index < 0 && st.keyNavigation {
				index = firstEnabledMenuItem(items)
			}
			closeSub()
			st.drawnSubIdx = -1
			st.selectItem(items, index)
			st.focusPending = st.keyNavigation
		}
		move := func(dir int) {
			st.keyNavigation, st.focusPending = true, true
			st.pendingOpenIdx = -1
			st.pendingOpenAt, st.pendingCloseAt = time.Time{}, time.Time{}
			if st.focusLevel == 1 && st.openSubIdx >= 0 && st.openSubIdx < len(items) {
				st.subActiveIdx = stepMenuItem(items[st.openSubIdx].Submenu, st.subActiveIdx, dir)
				return
			}
			st.selectItem(items, stepMenuItem(items, st.activeIdx, dir))
			if st.openSubIdx >= 0 && st.activeIdx != st.openSubIdx {
				closeSub()
			}
		}
		c.OnWindowShortcut(0, ui.KeyDown, func() { move(1) })
		c.OnWindowShortcut(0, ui.KeyUp, func() { move(-1) })
		c.OnWindowShortcut(0, ui.KeyRight, func() {
			if st.focusLevel == 0 && st.activeIdx >= 0 && st.activeIdx < len(items) {
				it := items[st.activeIdx]
				if !it.Disabled && len(it.Submenu) > 0 {
					openSub(st.activeIdx, true)
				}
			}
		})
		c.OnWindowShortcut(0, ui.KeyLeft, leaveSub)
		c.OnWindowShortcut(0, ui.KeyEscape, func() {
			if st.openSubIdx >= 0 {
				leaveSub()
				return
			}
			dismiss(true, nil)
		})
	} else {
		closeSub()
	}

	pal := colors(c)
	stylePanel := libraryMenuPanelStyle(c)
	winW, winH := c.Size()
	ui.Overlay(c, func() {
		var ptr ui.Point
		var overWin bool
		if *open {
			tracker := ui.Box(c.Key(key+"-tracker")).Absolute().Top(0).Left(0).Size(winW, winH)
			x, y, inside := tracker.PointerPosition()
			ptr, overWin = ui.Point{X: x, Y: y}, inside
			st.trackPointer(c, items, ptr, overWin)
		}
		ui.Box(c.Key(key+"-layer")).Absolute().Top(0).Left(0).Size(winW, winH).
			IgnoreInput(!*open).AccessHidden(!*open).Children(func() {
			panelA := ui.Column(c.Key(key+"-panel")).
				AttachTo(anchor, ui.AnchorBottomEnd, ui.AnchorTopEnd).Margin(4, 0, 0, 0)
			stylePanel(panelA)
			main.apply(panelA, *open, reduced, nil)

			if len(st.itemRects) != len(items) {
				st.itemRects = make([]ui.Rect, len(items))
			}
			var openSubTrigger, drawnSubTrigger, mainFocus ui.Element
			mainFocusIdx := st.activeIdx
			if mainFocusIdx < 0 {
				mainFocusIdx = firstEnabledMenuItem(items)
			}
			panelA.Children(func() {
				order := 0
				for idx, item := range items {
					if item.Separator {
						ui.Divider(c.Key(key+"-sep-"+item.Key)).Background(pal.line).Margin(4, 8)
						st.itemRects[idx] = ui.Rect{}
						continue
					}
					row := cascadingMenuRow(c, key+"-item-"+item.Key, item)
					if *open {
						if row.Hovered() && !st.keyNavigation && !item.Disabled && st.openSubIdx < 0 {
							st.selectItem(items, idx)
						}
						if row.Clicked() {
							if len(item.Submenu) == 0 {
								dismiss(row.FocusVisible(), item.Action)
							} else {
								openSub(idx, row.FocusVisible())
								if overWin && !st.subKeyboard {
									st.triAnchor, st.hasTriAnchor = ptr, true
								}
							}
						}
					}
					highlightIdx := st.activeIdx
					if st.openSubIdx >= 0 {
						highlightIdx = st.openSubIdx
					}
					opacity := menuStaggerOpacityWithSpeed(c, c.Now().Add(-main.reveal), order, st.mainMotion.revealKeyboard, reduced || resized)
					libraryMenuItemContent(c, row, item, key+"-parent", highlightIdx == idx, opacity, !resized && !reduced)
					order++
					st.itemRects[idx] = row.Bounds()
					if st.openSubIdx == idx {
						openSubTrigger = row
					}
					if st.drawnSubIdx == idx {
						drawnSubTrigger = row
					}
					if mainFocusIdx == idx {
						mainFocus = row
					}
				}
			})
			st.parentRect = panelA.Bounds()
			if *open && st.focusPending && st.focusLevel == 0 {
				focus(mainFocus)
				st.focusPending = false
			}

			subOpen := *open && openSubTrigger.Valid()
			if subOpen {
				if st.drawnSubIdx != st.openSubIdx {
					st.subMotion = cascadingPanelMotion{}
				}
				st.drawnSubIdx, drawnSubTrigger = st.openSubIdx, openSubTrigger
				st.drawnSubActive = -1
				if st.focusLevel == 1 {
					st.drawnSubActive = st.subActiveIdx
				}
			}
			subSpring := submenuPopupTransition.Animation.Spring
			if st.subKeyboard {
				subSpring = libraryKeyboardMotion.Spring
			}
			sub := st.subMotion.update(c, subOpen, st.subKeyboard, reduced, resized, subSpring)
			st.subRect = ui.Rect{}
			var panelB ui.Element
			if drawnSubTrigger.Valid() && (subOpen || sub.progress > 0) {
				group := items[st.drawnSubIdx]
				panelB = ui.Column(c.Key(key+"-submenu-"+group.Key)).
					AttachTo(drawnSubTrigger, ui.AnchorTopEnd, ui.AnchorTopStart).Margin(0, 0, 0, 4)
				stylePanel(panelB)
				var parentOffset func(ui.Anchor) ui.Point
				if !reduced && main.progress < 1 {
					parentOffset = func(at ui.Anchor) ui.Point {
						if !panelA.Valid() || !drawnSubTrigger.Valid() {
							return ui.Point{}
						}
						_, self := panelA.AttachedAnchors()
						pivot := cascadingCorner(panelA.LayoutBounds(), self)
						contact := cascadingCorner(drawnSubTrigger.LayoutBounds(), at)
						distance := main.progress - 1
						return ui.Point{X: (contact.X - pivot.X) * distance, Y: (contact.Y - pivot.Y) * distance}
					}
				}
				sub.apply(panelB, subOpen, reduced, parentOffset)
				panelB.Children(func() {
					order := 0
					for idx, item := range group.Submenu {
						if item.Separator {
							ui.Divider(c.Key(key+"-subsep-"+item.Key)).Background(pal.line).Margin(4, 8)
							continue
						}
						row := cascadingMenuRow(c, key+"-subitem-"+item.Key, item)
						if subOpen && *open {
							if row.Hovered() && !st.keyNavigation && !item.Disabled {
								st.focusLevel, st.subActiveIdx, st.drawnSubActive = 1, idx, idx
							}
							if st.focusPending && st.focusLevel == 1 && st.subActiveIdx == idx {
								focus(row)
								st.focusPending = false
							}
							if row.Clicked() {
								dismiss(row.FocusVisible(), item.Action)
							}
						}
						opacity := menuStaggerOpacityWithSpeed(c, c.Now().Add(-sub.reveal), order, st.subMotion.revealKeyboard, reduced || resized)
						libraryMenuItemContent(c, row, item, key+"-sub", st.drawnSubActive == idx, opacity, !resized && !reduced)
						order++
					}
				})
				if subOpen {
					st.subRect = panelB.Bounds()
				}
			} else {
				st.drawnSubIdx = -1
			}

			if *open && panelA.PressedOutside() && (!subOpen || panelB.PressedOutside()) {
				dismiss(false, nil)
			}
		})
	})
}

type rowMenuOpenKey struct{}
type rowMenuOpenedAtKey struct{}

type rowMenuMotionState struct {
	openedAt time.Time
	keyboard bool
	motion   cascadingPanelMotion
	shown    cascadingPanelFrame
	snapshot browseImagePart
	pivot    ui.Point
	reopen   bool
}

func (st *rowMenuMotionState) update(c *ui.Context, open, reduced, resized bool) cascadingPanelFrame {
	reversing := st.motion.open != open && st.motion.reduced == reduced
	if reversing {
		st.motion.from, st.motion.started = st.shown, time.Time{}
		st.reopen = open && !resized && st.shown.progress > 0 && st.snapshot.bitmap != nil
	}
	spring := panelMotion.Spring
	if st.keyboard {
		spring = libraryKeyboardMotion.Spring
	}
	frame := st.motion.update(c, open, st.keyboard, reduced, resized, spring)
	if reversing && !open && !reduced && !resized {
		st.motion.duration = spring.Duration
	}
	return frame
}

func (st *rowMenuMotionState) capture(panel ui.Element, frame cascadingPanelFrame, reduced bool) {
	panel.Cache().Effect(browseCaptureEffect{paint: func(p *ui.Painter, bounds ui.Rect, part browseImagePart) {
		if !panel.Valid() {
			part.draw(p, part.box, 1)
			return
		}
		_, self := panel.AttachedAnchors()
		global := panel.Bounds()
		if st.reopen && p.Now().Equal(st.motion.started) && panel.Valid() {
			image := st.snapshot
			delta := ui.Point{X: bounds.X - global.X, Y: bounds.Y - global.Y}
			image.box.X += delta.X
			image.box.Y += delta.Y
			if reduced {
				image.draw(p, image.box, frame.progress)
			} else {
				pivot := ui.Point{X: st.pivot.X + delta.X, Y: st.pivot.Y + delta.Y}
				image.draw(p, frame.scaledBox(image.box, pivot), 1)
			}
			return
		}
		if reduced {
			part.draw(p, part.box, frame.progress)
		} else {
			part.draw(p, frame.scaledBox(part.box, cascadingCorner(bounds, self)), 1)
		}
		if !panel.Valid() {
			return
		}
		st.shown = frame
		st.snapshot = part.retain(p, st.snapshot)
		st.snapshot.box.X += global.X - bounds.X
		st.snapshot.box.Y += global.Y - bounds.Y
		st.pivot = cascadingCorner(global, self)
	}})
}

func (st *rowMenuMotionState) captureFade(c *ui.Context, panel ui.Element, keyboard, resized bool) {
	st.keyboard = keyboard
	st.capture(panel, st.update(c, true, true, resized), true)
}

func (st *rowMenuMotionState) fadeOut(c *ui.Context, key string, resized bool) {
	st.close(c, key, true, resized)
}

func (st *rowMenuMotionState) close(c *ui.Context, key string, reduced, resized bool) {
	frame := st.update(c, false, reduced, resized)
	if frame.progress <= 0 || st.snapshot.bitmap == nil {
		st.shown = cascadingPanelFrame{}
		st.snapshot = browseImagePart{}
		return
	}
	ui.Overlay(c, func() {
		ui.Box(c.Key(key + "-closing")).Absolute().Left(0).Right(0).Top(0).Bottom(0).
			IgnoreInput(true).AccessHidden(true).Draw(func(p *ui.Painter, _ ui.Rect) {
			st.shown.progress = frame.progress
			if reduced {
				st.snapshot.draw(p, st.snapshot.box, frame.progress)
			} else {
				st.snapshot.draw(p, frame.scaledBox(st.snapshot.box, st.pivot), 1)
			}
		})
	})
}

// rowActionMenuPopup renders a single-level row action menu popup using the
// shared panel styling, 25 ms staggered item reveal, sliding highlight pill,
// reduced-motion 150 ms fade, and window-resize motion exemption.
func (s *State) rowActionMenuPopup(c *ui.Context, menu ui.MenuParts, trigger ui.Element, key string, at, self ui.Anchor, open *bool, items []cascadingMenuItem, fadeOnClose, anchorMotion bool) {
	st := ui.Local(trigger, rowMenuOpenedAtKey{}, func() rowMenuMotionState { return rowMenuMotionState{} })
	reduced := s.reducedMotion(c)
	resized := s.windowResized
	if resized {
		st.openedAt = time.Time{}
	}
	managed := anchorMotion || (fadeOnClose && reduced)
	if !managed {
		st.motion, st.shown, st.snapshot = cascadingPanelMotion{}, cascadingPanelFrame{}, browseImagePart{}
	}
	if !*open {
		if managed {
			st.close(c, key, reduced, resized)
			st.openedAt = time.Time{}
		} else {
			*st = rowMenuMotionState{}
		}
		return
	}
	if st.openedAt.IsZero() {
		st.openedAt = c.Now()
		st.keyboard = trigger.FocusVisible()
	}
	revealAt, revealKeyboard := st.openedAt, st.keyboard
	pal := colors(c)
	itemActed := false
	pressedOutside := false
	panel := menu.Popup(func(panel ui.Element) {
		pressedOutside = panel.PressedOutside()
		panel.AttachTo(trigger, at, self).Margin(4, 0, 0, 0)
		libraryMenuPanelStyle(c)(panel)
		if managed {
			panel.Transition(ui.ElementTransition{Duration: -1})
			frame := st.update(c, true, reduced, resized)
			st.capture(panel, frame, reduced)
			revealAt, revealKeyboard = c.Now().Add(-frame.reveal), st.motion.revealKeyboard
		} else if resized || reduced {
			panel.Transition(ui.ElementTransition{Duration: -1})
			if !resized && reduced {
				const reducedFade = 150 * time.Millisecond
				elapsed := c.Now().Sub(st.openedAt)
				if elapsed < reducedFade {
					t := float32(elapsed) / float32(reducedFade)
					if t < 0 {
						t = 0
					}
					panel.Opacity(1 - (1-t)*(1-t))
					c.AnimationFrame()
				}
			}
		} else if st.keyboard {
			tr := popupTransition
			tr.Animation = &libraryKeyboardMotion
			panel.Transition(tr)
		}
		order := 0
		for _, item := range items {
			it := item
			if it.Separator {
				ui.Divider(c.Key(it.Key)).Background(pal.line).Margin(4, 8)
				continue
			}
			c.Key(it.Key)
			label := it.AccessLabel
			if label == "" {
				label = it.Label
			}
			row := menu.Item().Label(label).FillWidth().AlignItems(ui.Center).
				Cursor(ui.CursorPointer).Disabled(it.Disabled)
			libraryMenuRowStyle(row)
			libraryMenuItemContent(c, row, it, key, row.Highlighted() && !it.Disabled, menuStaggerOpacityWithSpeed(c, revealAt, order, revealKeyboard, reduced || resized), !resized && !reduced)
			order++
			if row.Clicked() && !it.Disabled {
				if it.ActionFrom != nil {
					itemActed = true
					it.ActionFrom(row)
				} else if it.Action != nil {
					itemActed = true
					it.Action()
				}
			}
		}
	})
	if !*open {
		removeHandoff := itemActed && s.RemovePrompt && s.removeDialogNav.triggerKey == key &&
			(strings.HasPrefix(key, downloadHistoryMenuPrefix) || strings.HasPrefix(key, episodeMenuPrefix) || strings.HasPrefix(key, "remove-group-menu-"))
		filesHandoff := itemActed && s.FilesOpen && s.filesDialogNav.triggerKey == key &&
			(strings.HasPrefix(key, downloadHistoryMenuPrefix) || strings.HasPrefix(key, episodeMenuPrefix))
		if removeHandoff || filesHandoff {
			panel.Transition(ui.ElementTransition{Duration: -1}).Opacity(0).IgnoreInput(true).AccessHidden(true)
			*st = rowMenuMotionState{}
		} else if managed {
			panel.Opacity(0).IgnoreInput(true).AccessHidden(true)
			st.close(c, key, reduced, resized)
			st.openedAt = time.Time{}
		} else {
			*st = rowMenuMotionState{}
		}
		if !itemActed && !pressedOutside && !trigger.IsDisabled() {
			// Restore focus to the menu trigger right away while the exiting
			// panel plays its transition so a surrounding modal dialog does not
			// snap focus back to its first control.
			trigger.Focus(ui.FocusOptions{PreventScroll: true})
		}
	}
}

// compactRowActionMenu draws a compact bordered menu trigger with a chevron
// indicator paired with rowActionMenuPopup so row-level menus share uniform
// continuity motion while preserving compact button geometry.
func (s *State) compactRowActionMenu(c *ui.Context, key, label, accessLabel string, open *bool, disabled bool, at, self ui.Anchor, items []cascadingMenuItem, fadeOnClose bool) ui.Element {
	if disabled {
		*open = false
	}
	pal := colors(c)
	menu := ui.MenuBase(c.Key(key), open)
	trigger := menu.Trigger.Label(accessLabel).
		Padding(compactPaddingY, compactPaddingX).
		Radius(radiusSmall).
		Gap(8).
		AlignItems(ui.Center).Justify(ui.Center).
		FontSize(textSize(c, textControl)).FontWeight(500).
		Background(pal.surface).Border(1, pal.outline).TextColor(pal.ink).
		Cursor(ui.CursorPointer).Disabled(disabled)
	if !disabled && (*open || trigger.Hovered()) {
		trigger.Background(pal.surfaceHover).BorderColor(pal.hoverLine)
	}
	tactile(trigger).Children(func() {
		ui.Text(c, label).SingleLine()
		chev := ui.Box(c.Key("chevron")).Size(chevronBoxSize, chevronBoxSize).Shrink(0).AccessHidden(true).Draw(func(p *ui.Painter, r ui.Rect) {
			var path ui.Path
			path.MoveTo(r.X+r.W*0.1, r.Y+r.H*0.3).LineTo(r.X+r.W*0.5, r.Y+r.H*0.7).LineTo(r.X+r.W*0.9, r.Y+r.H*0.3)
			p.StrokePath(&path, 1.5, pal.muted)
		})
		if !s.windowResized && !s.reducedMotion(c) {
			pose := ui.Pose{}
			if *open {
				pose.Rotate = 180
			}
			chev.AnimatePose(pose, tactileMotion)
		} else if *open {
			chev.Rotate(180)
		}
	})
	s.rowActionMenuPopup(c, menu, trigger, key, at, self, open, items, fadeOnClose, true)
	return trigger
}

type selectMotionKey struct{}

type selectMotionState struct {
	wasOpen  bool
	openedAt time.Time
	keyboard bool
	popup    rowMenuMotionState
}

// glidingSelect draws a bordered dropdown selector whose popup unfolds from
// the trigger corner with staggered 25 ms item reveals, a sliding highlight
// pill, a rotating chevron, 150 ms reduced-motion fades, and resize exemption.
func (s *State) glidingSelect(c *ui.Context, key, label string, selected *string, options []string, width float32, disabled bool, onChange func()) ui.Element {
	pal := colors(c)
	sel := ui.SelectBase(c.Key(key), selected)
	if disabled {
		sel.SetOpen(false)
	}
	trigger := sel.Trigger
	st := ui.Local(trigger, selectMotionKey{}, func() selectMotionState { return selectMotionState{} })
	open := sel.Open()
	if open && !st.wasOpen {
		st.wasOpen = true
		st.openedAt = c.Now()
		st.keyboard = trigger.FocusVisible()
	} else if !open && st.wasOpen {
		st.wasOpen = false
		st.openedAt = time.Time{}
	}
	reduced := s.reducedMotion(c)
	resized := s.windowResized
	if resized {
		st.openedAt = time.Time{}
	}
	if !reduced {
		st.popup = rowMenuMotionState{}
	} else if !open {
		st.popup.fadeOut(c, key, resized)
	}
	trigger.Label(label).
		Width(width).
		MinHeight(inputHeight(c)).
		Padding(compactPaddingY, 12).
		Radius(radiusSmall).
		Gap(8).
		AlignItems(ui.Center).Justify(ui.SpaceBetween).
		FontSize(textSize(c, textControl)).FontWeight(500).
		Background(pal.surface).Border(1, pal.controlBorder).TextColor(pal.ink).
		Cursor(ui.CursorPointer).Disabled(disabled)
	if !disabled {
		applyControlShadow(c, trigger)
		if open || trigger.Hovered() {
			trigger.Background(pal.surfaceHover).BorderColor(pal.controlBorderHover)
		}
	} else {
		trigger.BorderColor(pal.line)
	}
	tactile(trigger).Children(func() {
		ui.Text(c, *selected).SingleLine().Grow(1).MinWidth(0)
		chev := ui.Box(c.Key("chevron")).Size(chevronBoxSize, chevronBoxSize).Shrink(0).AccessHidden(true).Draw(func(p *ui.Painter, r ui.Rect) {
			var path ui.Path
			path.MoveTo(r.X+r.W*0.1, r.Y+r.H*0.3).LineTo(r.X+r.W*0.5, r.Y+r.H*0.7).LineTo(r.X+r.W*0.9, r.Y+r.H*0.3)
			p.StrokePath(&path, 1.5, pal.muted)
		})
		if !resized && !reduced {
			pose := ui.Pose{}
			if open {
				pose.Rotate = 180
			}
			chev.AnimatePose(pose, tactileMotion)
		} else if open {
			chev.Rotate(180)
		}
	})
	if onChange != nil {
		trigger.OnChange(onChange)
	}
	_, winH := c.Size()
	maxPopupH := max(float32(160), winH-96)
	panel := sel.Popup(func(panel ui.Element) {
		panel.AttachedOrigin().
			Margin(4, 0, 0, 0).
			Padding(8).
			Radius(radiusPanel).
			Background(pal.surface).
			Border(1, pal.outline).
			Shadow(0, 12, 32, -4, pal.popoverShadow).
			Clip().
			Transition(s.selectPopupTransition(c, st.keyboard))
		if c.Theme().Dark {
			panel.InsetShadow(0, 1, 0, 0, pal.topHighlight)
		}
		if reduced {
			st.popup.captureFade(c, panel, st.keyboard, resized)
		}
		ui.Scroll(c.Key(key + "-scroll")).FillWidth().MaxHeight(maxPopupH).Children(func() {
			ui.Column(c).FillWidth().Gap(4).Children(func() {
				for i, opt := range options {
					option := opt
					chosen := option == *selected
					row := sel.Item(option).
						FillWidth().
						Padding(8, 12).
						Radius(radiusSmall).
						AlignItems(ui.Center).
						Gap(8).
						Cursor(ui.CursorPointer)
					highlighted := row.Highlighted()
					textColor := pal.ink
					weight := 500
					if chosen {
						textColor = pal.accentInk
						weight = 600
					}
					tactile(row).Children(func() {
						if highlighted {
							hl := ui.Box(c.Key(fmt.Sprintf("%s-hl-%d", key, i))).Absolute().Top(0).Bottom(0).Left(0).Right(0).
								ZIndex(-1).Radius(radiusSmall).Background(pal.chrome).
								IgnoreInput(true).AccessHidden(true)
							if !resized && !reduced {
								hl.Transition(ui.ElementTransition{
									Colors:    true,
									Animation: &menuHighlightMotion,
									Match:     menuHighlightMatch{scope: "select-" + key},
								})
							}
						}
						ui.Row(c.Key(fmt.Sprintf("%s-opt-%d", key, i))).FillWidth().AlignItems(ui.Center).Gap(8).
							Opacity(menuStaggerOpacityWithSpeed(c, st.openedAt, i, st.keyboard, reduced || resized)).Children(func() {
							ui.Text(c, option).SingleLine().FontSize(textSize(c, textControl)).FontWeight(weight).TextColor(textColor).Grow(1).MinWidth(0)
							if chosen {
								ui.Box(c).TextColor(pal.accentInk).Shrink(0).AccessHidden(true).Children(func() { icon(c, "check") })
							}
						})
					})
				}
			})
		})
	})
	if reduced && open && !sel.Open() {
		panel.Opacity(0).IgnoreInput(true).AccessHidden(true)
		st.popup.fadeOut(c, key, resized)
	}
	return trigger
}

func libraryMenuItemContent(c *ui.Context, row ui.Element, item cascadingMenuItem, scope string, highlighted bool, opacity float32, animateHighlight bool) {
	pal := colors(c)
	textColor := pal.ink
	if item.Danger {
		textColor = pal.errorInk
	}
	if item.Disabled {
		textColor = pal.muted
	}
	tactile(row).Children(func() {
		if highlighted {
			hl := ui.Box(c.Key("highlight")).Absolute().Top(0).Bottom(0).Left(0).Right(0).
				ZIndex(-1).Radius(radiusSmall).Background(pal.chrome).
				IgnoreInput(true).AccessHidden(true)
			if animateHighlight {
				hl.Transition(ui.ElementTransition{
					Colors:    true,
					Animation: &menuHighlightMotion,
					Match:     menuHighlightMatch{scope: scope},
				})
			}
		}
		ui.Row(c.Key("content")).FillWidth().AlignItems(ui.Center).Gap(8).Opacity(opacity).Children(func() {
			ui.Text(c, item.Label).TextColor(textColor).Grow(1).MinWidth(0)
			if len(item.Submenu) > 0 {
				ui.Box(c).TextColor(pal.muted).Children(func() { icon(c, "next") })
			}
		})
	})
}
