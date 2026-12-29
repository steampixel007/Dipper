package main

import (
	"time"

	"github.com/egoist/mygo/ui"
)

const (
	toastNoticeID       = "dipper-notice"
	toastUndoID         = "dipper-undo"
	toastNoticeDuration = 6 * time.Second
)

type toastPayload struct {
	isUndo  bool
	hasUndo bool
}

// syncToasts mirrors State.Notice and State.undoNotice into MyGo's native
// toast layer so feedback stays visible across every page without shifting
// page layout.
func (s *State) syncToasts(c *ui.Context) {
	noticeHasUndo := s.UndoSaved != nil
	if s.Notice == "" {
		if s.toastNoticeText != "" || s.toastNoticeUndo {
			s.toastNoticeText, s.toastNoticeUndo = "", false
			c.CloseToast(toastNoticeID)
		}
	} else if s.Notice != s.toastNoticeText || noticeHasUndo != s.toastNoticeUndo {
		text := s.Notice
		s.toastNoticeText, s.toastNoticeUndo = text, noticeHasUndo
		timeout := toastNoticeDuration
		if s.exclusiveBusy() || noticeHasUndo {
			timeout = -1
		}
		actionLabel := ""
		var onAction func()
		if noticeHasUndo {
			actionLabel = "撤销保存"
			onAction = func() { s.undoSave() }
		}
		c.AddToast(ui.Toast{
			ID:       toastNoticeID,
			Title:    text,
			Type:     "notice",
			Timeout:  timeout,
			Action:   actionLabel,
			OnAction: onAction,
			Data:     toastPayload{hasUndo: noticeHasUndo},
			OnClose: func() {
				if s.Notice == text {
					s.Notice = ""
				}
				if s.toastNoticeText == text {
					s.toastNoticeText, s.toastNoticeUndo = "", false
				}
			},
		})
	}

	undoHasAction := s.undoAction != nil
	if s.undoNotice == "" {
		if s.toastUndoText != "" || s.toastUndoHasAction {
			s.toastUndoText, s.toastUndoHasAction = "", false
			c.CloseToast(toastUndoID)
		}
	} else if s.undoNotice != s.toastUndoText || undoHasAction != s.toastUndoHasAction {
		text := s.undoNotice
		s.toastUndoText, s.toastUndoHasAction = text, undoHasAction
		actionLabel := ""
		var onAction func()
		if undoHasAction {
			actionLabel = "撤销"
			onAction = func() {
				if s.undoAction != nil {
					s.undoAction()
				}
			}
		}
		c.AddToast(ui.Toast{
			ID:       toastUndoID,
			Title:    text,
			Type:     "undo",
			Timeout:  -1,
			Action:   actionLabel,
			OnAction: onAction,
			Data:     toastPayload{isUndo: true, hasUndo: undoHasAction},
			OnClose: func() {
				if s.undoNotice == text {
					s.undoAction, s.undoNotice = nil, ""
					s.undoDismissFocus = true
				}
				if s.toastUndoText == text {
					s.toastUndoText, s.toastUndoHasAction = "", false
				}
			},
		})
	}
}

func (s *State) toastRightPadding(c *ui.Context) float32 {
	if s.CustomWindowControls {
		return 152
	}
	return pageInsetX(c)
}

func (s *State) toastViewport(c *ui.Context) {
	s.syncToasts(c)
	pal := colors(c)
	winW, _ := c.Size()
	rightPad := s.toastRightPadding(c)
	maxToastW := max(float32(300), min(winW-sidebarWidth-rightPad-24, 540*max(1, min(textScale(c), 1.4))))
	ui.ToastViewportBase(c, func(viewport ui.Element, toasts []ui.Toast) {
		// Anchor toasts inside the clear topbar band at top-right so they never
		// shift page layout or cover bottom submission bars and form controls.
		viewport.Justify(ui.Start).Padding(12, rightPad, 20, sidebarWidth+16).AlignItems(ui.End).Gap(8).ZIndex(70)
		for _, t := range toasts {
			if (t.ID == toastNoticeID && s.Notice == "") || (t.ID == toastUndoID && s.undoNotice == "") {
				c.CloseToast(t.ID)
				continue
			}
			toast := ui.ToastBase(c, t)
			payload, _ := t.Data.(toastPayload)
			root := toast.Root.Row().AlignItems(ui.Center).Gap(12).
				MaxWidth(maxToastW).
				Padding(12, 16).
				Radius(radiusControl).
				Background(pal.dialogSurface).
				Border(1, pal.controlBorder).
				Shadow(0, 12, 32, -4, pal.popoverShadow)
			if textScale(c) > 1.25 {
				root.Wrap()
			}
			applyDarkTopHighlight(c, root)
			if !s.windowResized && !s.reducedMotion(c) {
				root.Transition(ui.ElementTransition{
					Animation:    &panelMotion,
					ExitDuration: 140 * time.Millisecond,
					ExitEase:     ui.EaseIn,
					Enter:        &ui.Motion{Y: -8, Scale: 0.98},
					Exit:         &ui.Motion{Y: -6, Scale: 0.98},
				})
			}
			root.Children(func() {
				ui.Text(c, t.Title).
					FontSize(textSize(c, textControl)).
					FontWeight(500).
					LineHeight(1.5).
					TextColor(pal.ink).
					Grow(1).MinWidth(0)
				ui.Row(c).AlignItems(ui.Center).Gap(8).Shrink(0).Children(func() {
					if t.Action != "" {
						act := toast.ActionButton().
							Padding(4, 12).
							Radius(radiusSmall).
							FontSize(textSize(c, textControl)).
							FontWeight(600).
							TextColor(pal.accentInk).
							Background(pal.accentWash).
							Cursor(ui.CursorPointer).
							Disabled(s.Busy)
						if act.Hovered() {
							act.Background(pal.surfaceHover)
						}
						tactile(act).Children(func() {
							ui.Text(c, t.Action).SingleLine()
						})
						if payload.isUndo && s.undoFocusPending {
							s.undoFocusPending = false
							act.Focus(ui.FocusOptions{PreventScroll: true})
						}
					}
					closeLabel := "关闭"
					closeBtn := toast.CloseButton().
						Label(closeLabel).
						Padding(4, 12).
						Radius(radiusSmall).
						FontSize(textSize(c, textControl)).
						FontWeight(500).
						TextColor(pal.muted).
						Cursor(ui.CursorPointer).
						Disabled(s.Busy)
					if closeBtn.Hovered() {
						closeBtn.Background(pal.chrome).TextColor(pal.ink)
					}
					tactile(closeBtn).Children(func() {
						ui.Text(c, closeLabel).SingleLine()
					})
					if payload.isUndo && s.undoFocusPending {
						s.undoFocusPending = false
						closeBtn.Focus(ui.FocusOptions{PreventScroll: true})
					}
				})
			})
		}
	})
}
