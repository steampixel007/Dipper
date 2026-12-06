package main

import (
	"fmt"
	"math"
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
	Submenu     []cascadingMenuItem
}

type cascadingMenuKey struct {
	name string
}

type cascadingMenuState struct {
	wasOpen        bool
	keyboard       bool
	openedAt       time.Time
	subOpenedAt    time.Time
	lastOpenSubIdx int
	activeIdx      int
	openSubIdx     int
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
	closingUntil   time.Time
}

func (st *cascadingMenuState) reset() {
	st.wasOpen = false
	st.keyboard = false
	st.openedAt = time.Time{}
	st.subOpenedAt = time.Time{}
	st.lastOpenSubIdx = -1
	st.activeIdx = -1
	st.openSubIdx = -1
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

// cascadingMenu draws a desktop menu with 120 ms submenu open delay, 300 ms
// submenu close delay, safe-triangle pointer protection, and keyboard arrows.
func cascadingMenu(c *ui.Context, key string, anchor ui.Element, open *bool, reduced, resized bool, items []cascadingMenuItem) {
	st := ui.Local(anchor, cascadingMenuKey{name: key}, func() cascadingMenuState {
		var init cascadingMenuState
		init.reset()
		return init
	})
	now := c.Now()
	winW, winH := c.Size()
	if !*open {
		if st.wasOpen {
			st.reset()
			if !reduced && !resized {
				st.closingUntil = now.Add(160 * time.Millisecond)
			}
		}
		if !resized && !st.closingUntil.IsZero() && now.Before(st.closingUntil) {
			c.After(st.closingUntil.Sub(now))
			ui.Overlay(c, func() {
				ui.Box(c.Key(key+"-layer")).Absolute().Top(0).Left(0).Size(winW, winH).IgnoreInput(true).AccessHidden(true)
			})
		} else {
			st.closingUntil = time.Time{}
		}
		return
	}
	st.closingUntil = time.Time{}
	if !st.wasOpen {
		st.reset()
		st.wasOpen = true
		st.openedAt = now
		st.keyboard = anchor.FocusVisible()
		if st.keyboard {
			st.activeIdx = firstEnabledMenuItem(items)
		}
	}
	pal := colors(c)
	stylePanel := libraryMenuPanelStyle(c)

	// Keyboard navigation (works across parent menu A and submenu B).
	c.OnShortcut(0, ui.KeyDown, func() {
		if st.focusLevel == 1 && st.openSubIdx >= 0 && st.openSubIdx < len(items) {
			st.subActiveIdx = stepMenuItem(items[st.openSubIdx].Submenu, st.subActiveIdx, 1)
			return
		}
		st.activeIdx = stepMenuItem(items, st.activeIdx, 1)
		if st.openSubIdx >= 0 && st.activeIdx != st.openSubIdx {
			st.openSubIdx = -1
			st.subActiveIdx = -1
			st.pendingCloseAt = time.Time{}
		}
	})
	c.OnShortcut(0, ui.KeyUp, func() {
		if st.focusLevel == 1 && st.openSubIdx >= 0 && st.openSubIdx < len(items) {
			st.subActiveIdx = stepMenuItem(items[st.openSubIdx].Submenu, st.subActiveIdx, -1)
			return
		}
		st.activeIdx = stepMenuItem(items, st.activeIdx, -1)
		if st.openSubIdx >= 0 && st.activeIdx != st.openSubIdx {
			st.openSubIdx = -1
			st.subActiveIdx = -1
			st.pendingCloseAt = time.Time{}
		}
	})
	c.OnShortcut(0, ui.KeyRight, func() {
		if st.focusLevel == 0 && st.activeIdx >= 0 && st.activeIdx < len(items) {
			it := items[st.activeIdx]
			if !it.Disabled && len(it.Submenu) > 0 {
				st.openSubIdx = st.activeIdx
				st.focusLevel = 1
				st.subActiveIdx = firstEnabledMenuItem(it.Submenu)
				st.pendingOpenIdx = -1
				st.pendingOpenAt = time.Time{}
				st.pendingCloseAt = time.Time{}
			}
		}
	})
	c.OnShortcut(0, ui.KeyLeft, func() {
		if st.openSubIdx >= 0 {
			st.openSubIdx = -1
			st.subActiveIdx = -1
			st.focusLevel = 0
			st.pendingCloseAt = time.Time{}
			st.hasTriAnchor = false
		}
	})
	c.OnShortcut(0, ui.KeyEscape, func() {
		if st.openSubIdx >= 0 {
			st.openSubIdx = -1
			st.subActiveIdx = -1
			st.focusLevel = 0
			st.pendingCloseAt = time.Time{}
			st.hasTriAnchor = false
			return
		}
		*open = false
		if anchor.Valid() && !anchor.IsDisabled() {
			anchor.Focus(ui.FocusOptions{PreventScroll: true})
		}
	})
	activateCurrent := func() {
		if st.focusLevel == 1 && st.openSubIdx >= 0 && st.openSubIdx < len(items) {
			sub := items[st.openSubIdx].Submenu
			if st.subActiveIdx >= 0 && st.subActiveIdx < len(sub) && !sub[st.subActiveIdx].Disabled {
				action := sub[st.subActiveIdx].Action
				*open = false
				if action != nil {
					action()
				}
			}
			return
		}
		if st.activeIdx >= 0 && st.activeIdx < len(items) {
			it := items[st.activeIdx]
			if it.Disabled || it.Separator {
				return
			}
			if len(it.Submenu) > 0 {
				st.openSubIdx = st.activeIdx
				st.focusLevel = 1
				st.subActiveIdx = firstEnabledMenuItem(it.Submenu)
				st.pendingOpenIdx = -1
				st.pendingOpenAt = time.Time{}
				st.pendingCloseAt = time.Time{}
				return
			}
			action := it.Action
			*open = false
			if action != nil {
				action()
			}
		}
	}
	c.OnShortcut(0, ui.KeyEnter, activateCurrent)
	c.OnShortcut(0, ui.KeySpace, activateCurrent)

	ui.Overlay(c, func() {
		tracker := ui.Box(c.Key(key+"-tracker")).Absolute().Top(0).Left(0).Size(winW, winH)
		px, py, overWin := tracker.PointerPosition()
		ptr := ui.Point{X: px, Y: py}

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
				st.activeIdx = st.openSubIdx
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
					st.activeIdx = hoveredIdx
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
			st.activeIdx = hoveredIdx
			if len(items[hoveredIdx].Submenu) > 0 {
				if st.pendingOpenIdx != hoveredIdx {
					st.pendingOpenIdx = hoveredIdx
					st.pendingOpenAt = now.Add(cascadingOpenDelay)
					c.After(cascadingOpenDelay)
				} else if !now.Before(st.pendingOpenAt) {
					st.openSubIdx = hoveredIdx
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

		// Build parent menu panel A and submenu panel B inside a stable keyed layer
		// so closing the menu preserves panel exit transitions without intercepting input.
		var panelA, panelB ui.Element
		applyReducedPopupFade := func(panel ui.Element, started time.Time) {
			if resized || !reduced || started.IsZero() {
				return
			}
			const reducedFade = 150 * time.Millisecond
			elapsed := now.Sub(started)
			if elapsed < reducedFade {
				t := float32(elapsed) / float32(reducedFade)
				if t < 0 {
					t = 0
				}
				panel.Opacity(1 - (1-t)*(1-t))
				c.AnimationFrame()
			}
		}
		ui.Box(c.Key(key+"-layer")).Absolute().Top(0).Left(0).Size(winW, winH).Children(func() {
			panelA = ui.Column(c.Key(key+"-panel")).
				AttachTo(anchor, ui.AnchorBottomEnd, ui.AnchorTopEnd).
				Margin(4, 0, 0, 0)
			stylePanel(panelA)
			if resized || reduced {
				panelA.Transition(ui.ElementTransition{Duration: -1})
				applyReducedPopupFade(panelA, st.openedAt)
			} else if st.keyboard {
				tr := popupTransition
				tr.Animation = &libraryKeyboardMotion
				panelA.Transition(tr)
			}

			if len(st.itemRects) != len(items) {
				st.itemRects = make([]ui.Rect, len(items))
			}
			var openSubItemEl ui.Element
			panelA.Children(func() {
				itemOrder := 0
				for i := range items {
					idx := i
					it := items[idx]
					if it.Separator {
						ui.Divider(c.Key(key+"-sep-"+it.Key)).Background(pal.line).Margin(4, 8)
						st.itemRects[idx] = ui.Rect{}
						continue
					}
					order := itemOrder
					itemOrder++
					label := it.AccessLabel
					if label == "" {
						label = it.Label
					}
					row := ui.ButtonBase(c.Key(key + "-item-" + it.Key)).
						Label(label).
						FillWidth().
						AlignItems(ui.Center).
						Cursor(ui.CursorPointer).
						Disabled(it.Disabled)
					libraryMenuRowStyle(row)
					if row.Hovered() && !it.Disabled && st.openSubIdx < 0 {
						st.activeIdx = idx
					}
					highlighted := (st.openSubIdx >= 0 && st.openSubIdx == idx) || (st.openSubIdx < 0 && st.activeIdx == idx)
					libraryMenuItemContent(c, row, it, key+"-parent", highlighted, menuStaggerOpacityWithSpeed(c, st.openedAt, order, st.keyboard, reduced), !resized && !reduced)
					if row.Clicked() {
						if len(it.Submenu) > 0 {
							st.activeIdx = idx
							st.openSubIdx = idx
							st.pendingOpenIdx = -1
							st.pendingOpenAt = time.Time{}
							st.pendingCloseAt = time.Time{}
							if overWin {
								st.triAnchor = ptr
								st.hasTriAnchor = true
							}
						} else {
							action := it.Action
							*open = false
							if action != nil {
								action()
							}
						}
					}
					st.itemRects[idx] = row.Bounds()
					if st.openSubIdx == idx {
						openSubItemEl = row
					}
				}
			})
			st.parentRect = panelA.Bounds()

			// Build submenu panel B when open.
			if st.openSubIdx != st.lastOpenSubIdx {
				st.lastOpenSubIdx = st.openSubIdx
				if st.openSubIdx >= 0 {
					st.subOpenedAt = now
				} else {
					st.subOpenedAt = time.Time{}
				}
			}
			if st.openSubIdx >= 0 && st.openSubIdx < len(items) && openSubItemEl.Valid() {
				subItems := items[st.openSubIdx].Submenu
				panelB = ui.Column(c.Key(key+"-submenu-"+items[st.openSubIdx].Key)).
					AttachTo(openSubItemEl, ui.AnchorTopEnd, ui.AnchorTopStart).
					Margin(0, 0, 0, 4)
				stylePanel(panelB)
				if resized || reduced {
					panelB.Transition(ui.ElementTransition{Duration: -1})
					applyReducedPopupFade(panelB, st.subOpenedAt)
				} else {
					subTr := submenuPopupTransition
					if st.keyboard {
						subTr.Animation = &libraryKeyboardMotion
					}
					panelB.Transition(subTr)
				}
				panelB.Children(func() {
					subOrder := 0
					for j := range subItems {
						subIdx := j
						sub := subItems[subIdx]
						if sub.Separator {
							ui.Divider(c.Key(key+"-subsep-"+sub.Key)).Background(pal.line).Margin(4, 8)
							continue
						}
						order := subOrder
						subOrder++
						label := sub.AccessLabel
						if label == "" {
							label = sub.Label
						}
						subRow := ui.ButtonBase(c.Key(key + "-subitem-" + sub.Key)).
							Label(label).
							FillWidth().
							AlignItems(ui.Center).
							Cursor(ui.CursorPointer).
							Disabled(sub.Disabled)
						libraryMenuRowStyle(subRow)
						if subRow.Hovered() && !sub.Disabled {
							st.subActiveIdx = subIdx
							st.focusLevel = 1
						}
						subHighlighted := st.focusLevel == 1 && st.subActiveIdx == subIdx
						libraryMenuItemContent(c, subRow, sub, key+"-sub", subHighlighted, menuStaggerOpacityWithSpeed(c, st.subOpenedAt, order, st.keyboard, reduced), !resized && !reduced)
						if subRow.Clicked() {
							action := sub.Action
							*open = false
							if action != nil {
								action()
							}
						}
					}
				})
				st.subRect = panelB.Bounds()
			} else {
				st.subRect = ui.Rect{}
			}
		})

		// Close immediately on a press outside both parent menu A and submenu B.
		if panelA.PressedOutside() && (!panelB.Valid() || panelB.PressedOutside()) {
			*open = false
		}
	})
}

type rowMenuOpenKey struct{}
type rowMenuOpenedAtKey struct{}

type rowMenuMotionState struct {
	openedAt time.Time
	keyboard bool
}

// rowActionMenuPopup renders a single-level row action menu popup using the
// shared panel styling, 25 ms staggered item reveal, sliding highlight pill,
// reduced-motion 150 ms fade, and window-resize motion exemption.
func (s *State) rowActionMenuPopup(c *ui.Context, menu ui.MenuParts, trigger ui.Element, key string, at, self ui.Anchor, open *bool, items []cascadingMenuItem) {
	st := ui.Local(trigger, rowMenuOpenedAtKey{}, func() rowMenuMotionState { return rowMenuMotionState{} })
	if !*open {
		*st = rowMenuMotionState{}
		return
	}
	if st.openedAt.IsZero() {
		st.openedAt = c.Now()
		st.keyboard = trigger.FocusVisible()
	}
	pal := colors(c)
	reduced := s.reducedMotion(c)
	resized := s.windowResized
	itemActed := false
	pressedOutside := false
	menu.Popup(func(panel ui.Element) {
		pressedOutside = panel.PressedOutside()
		panel.AttachTo(trigger, at, self).Margin(4, 0, 0, 0)
		libraryMenuPanelStyle(c)(panel)
		if resized || reduced {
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
			libraryMenuItemContent(c, row, it, key, row.Highlighted() && !it.Disabled, menuStaggerOpacityWithSpeed(c, st.openedAt, order, st.keyboard, reduced), !resized && !reduced)
			order++
			if row.Clicked() && !it.Disabled && it.Action != nil {
				itemActed = true
				it.Action()
			}
		}
	})
	if !*open {
		*st = rowMenuMotionState{}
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
func (s *State) compactRowActionMenu(c *ui.Context, key, label, accessLabel string, open *bool, disabled bool, at, self ui.Anchor, items []cascadingMenuItem) ui.Element {
	if disabled {
		*open = false
	}
	pal := colors(c)
	menu := ui.MenuBase(c.Key(key), open)
	trigger := menu.Trigger.Label(accessLabel).
		Padding(compactPaddingY, compactPaddingX).
		Radius(radiusSmall).
		Gap(6).
		AlignItems(ui.Center).Justify(ui.Center).
		FontSize(textSize(c, textControl)).FontWeight(500).
		Background(pal.surface).Border(1, pal.outline).TextColor(pal.ink).
		Cursor(ui.CursorPointer).Disabled(disabled)
	if !disabled && (*open || trigger.Hovered()) {
		trigger.Background(pal.surfaceHover).BorderColor(pal.hoverLine)
	}
	tactile(trigger).Children(func() {
		ui.Text(c, label).SingleLine()
		chev := ui.Box(c.Key("chevron")).Size(10, 10).Shrink(0).AccessHidden(true).Draw(func(p *ui.Painter, r ui.Rect) {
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
	s.rowActionMenuPopup(c, menu, trigger, key, at, self, open, items)
	return trigger
}

type selectMotionKey struct{}

type selectMotionState struct {
	wasOpen  bool
	openedAt time.Time
	keyboard bool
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
	trigger.Label(label).
		Width(width).
		MinHeight(inputHeight(c)).
		Padding(compactPaddingY, 12).
		Radius(radiusSmall).
		Gap(8).
		AlignItems(ui.Center).Justify(ui.SpaceBetween).
		FontSize(textSize(c, textControl)).FontWeight(500).
		Background(pal.surface).Border(1, pal.outline).TextColor(pal.ink).
		Cursor(ui.CursorPointer).Disabled(disabled)
	if !disabled && (open || trigger.Hovered()) {
		trigger.Background(pal.surfaceHover).BorderColor(pal.hoverLine)
	}
	tactile(trigger).Children(func() {
		ui.Text(c, *selected).SingleLine().Grow(1).MinWidth(0)
		chev := ui.Box(c.Key("chevron")).Size(10, 10).Shrink(0).AccessHidden(true).Draw(func(p *ui.Painter, r ui.Rect) {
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
	sel.Popup(func(panel ui.Element) {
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
		if !resized && reduced && !st.openedAt.IsZero() {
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
		ui.Scroll(c.Key(key + "-scroll")).FillWidth().MaxHeight(maxPopupH).Children(func() {
			ui.Column(c).FillWidth().Gap(2).Children(func() {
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
							Opacity(menuStaggerOpacityWithSpeed(c, st.openedAt, i, st.keyboard, reduced)).Children(func() {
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
