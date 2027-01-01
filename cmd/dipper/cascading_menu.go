package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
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

func (f cascadingPanelFrame) scaledBox(box ui.Rect, pivot ui.Point) ui.Rect {
	return ui.Rect{
		X: pivot.X + (box.X-pivot.X)*f.progress,
		Y: pivot.Y + (box.Y-pivot.Y)*f.progress,
		W: box.W * f.progress,
		H: box.H * f.progress,
	}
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
		removeHandoff := itemActed && s.RemovePrompt &&
			((s.removeDialogNav.triggerKey == key &&
				(strings.HasPrefix(key, downloadHistoryMenuPrefix) || strings.HasPrefix(key, episodeMenuPrefix) || strings.HasPrefix(key, "remove-group-menu-"))) ||
				(strings.HasPrefix(key, "library-menu-popup-") && s.removeDialogNav.triggerKey == "remove-follow-"+strings.TrimPrefix(key, "library-menu-popup-")))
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
		if (!itemActed || (!removeHandoff && !filesHandoff && strings.HasPrefix(key, "library-menu-popup-"))) && !pressedOutside && !trigger.IsDisabled() {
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
		})
	})
}
