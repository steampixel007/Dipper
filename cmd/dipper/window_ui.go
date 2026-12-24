package main

import "github.com/egoist/mygo/ui"

const (
	closeAsk        = "ask"
	closeBackground = "background"
	closeQuit       = "quit"
)

var windowText = struct {
	title, question, ask, background, quit, exitChoice, cancel, remember string
	backgroundDetail, quitDetail, unavailable, overflow, busy            string
	macDetail, closeLabel, preferenceError                               string
}{
	title: "窗口与后台运行", question: "关闭 Dipper？", ask: "每次询问",
	background: "收起到托盘", quit: "退出 Dipper", exitChoice: "退出应用", cancel: "取消", remember: "记住我的选择",
	backgroundDetail: "收起到托盘后，继续追番和下载。",
	quitDetail:       "退出后停止追番和下载，下次打开时继续。",
	unavailable:      "系统托盘不可用，窗口将保持打开。你仍可选择退出 Dipper。",
	overflow:         "托盘图标可能位于任务栏右下角的“隐藏的图标”中，单击可重新打开窗口。",
	busy:             "操作正在进行，请稍后再关闭。",
	macDetail:        "关闭窗口后继续追番和下载，点击 Dock 图标可重新打开。退出 Dipper 或按 ⌘Q 才会停止后台活动。",
	closeLabel:       "关闭窗口时", preferenceError: "关闭方式保存失败：",
}

func normalizeCloseBehavior(value string) string {
	switch value {
	case closeBackground, closeQuit:
		return value
	default:
		return closeAsk
	}
}

func (s *State) backgroundAvailable() bool {
	if s.Platform == "darwin" {
		return true // The Dock can reopen the window without a menu bar extra.
	}
	if s.CheckTray != nil {
		s.TrayAvailable = s.CheckTray()
	}
	return s.TrayAvailable
}

func (s *State) requestClose() {
	if s.Busy {
		s.Notice = windowText.busy
		return
	}
	if s.ClosePrompt {
		return
	}
	if s.Platform == "darwin" {
		s.finishClose(closeBackground, false)
		return
	}
	openPrompt := func() {
		if !s.closeDialogNav.focusInitial {
			s.beginModalDialog(&s.closeDialogNav, "", ui.Rect{}, false)
		}
		s.RememberClose = false
		s.ClosePrompt = true
	}
	switch normalizeCloseBehavior(s.CloseBehavior) {
	case closeQuit:
		s.exitApp()
	case closeBackground:
		if !s.finishClose(closeBackground, false) {
			openPrompt()
		}
	default:
		s.backgroundAvailable()
		openPrompt()
	}
}

func (s *State) saveBeforeClose() bool {
	if s.Busy {
		s.Notice = windowText.busy
		return false
	}
	if s.Core != nil {
		s.save()
	} else if err := s.savePreferences(); err != nil {
		s.SaveError = windowText.preferenceError + err.Error()
		return false
	} else {
		s.SaveError = ""
	}
	return s.SaveError == ""
}

func (s *State) exitApp() {
	if !s.saveBeforeClose() {
		s.restoreAfterQuitVeto()
		return
	}
	if s.Quit != nil {
		s.ClosePrompt = false
		s.Quit()
	}
}

func (s *State) restoreAfterQuitVeto() {
	s.abortSoftwareUpdate()
	s.Update(func() {
		if s.ShowWindow != nil {
			s.ShowWindow()
		}
	})
}

func (s *State) prepareAppQuit() bool {
	if !s.saveBeforeClose() || !s.commitSoftwareUpdate() {
		s.restoreAfterQuitVeto()
		return false
	}
	return true
}

func (s *State) finishClose(behavior string, remember bool) bool {
	if s.Busy || (behavior != closeBackground && behavior != closeQuit) {
		return false
	}
	if behavior == closeBackground && !s.backgroundAvailable() {
		return false
	}
	previous := s.CloseBehavior
	if remember {
		s.CloseBehavior = behavior
	}
	if !s.saveBeforeClose() {
		s.CloseBehavior = previous
		return false
	}
	s.ClosePrompt = false
	if behavior == closeQuit {
		if s.Quit != nil {
			s.Quit()
		}
	} else if s.HideWindow != nil {
		s.HideWindow()
	}
	return true
}

func (s *State) setCloseBehavior(value string) {
	if s.Busy {
		return
	}
	previous := s.CloseBehavior
	s.CloseBehavior = normalizeCloseBehavior(value)
	if err := s.savePreferences(); err != nil {
		s.CloseBehavior = previous
		s.SaveError = windowText.preferenceError + err.Error()
	} else {
		s.SaveError = ""
	}
}

func (s *State) windowSettings(c *ui.Context) {
	pal := colors(c)
	ui.Column(c).FillWidth().Gap(16).Children(func() {
		heading(c, windowText.title)
		ui.Column(c).FillWidth().Gap(0).Children(func() {
			ui.Column(c).FillWidth().Gap(12).Padding(0, 0, 16, 0).Children(func() {
				if s.Platform == "darwin" {
					caption(c, windowText.macDetail)
				} else {
					ui.Text(c, windowText.closeLabel).FontSize(textSize(c, textBody)).FontWeight(500).TextColor(pal.ink).LineHeight(1.5)
					selected := normalizeCloseBehavior(s.CloseBehavior)
					ui.RadioGroup(c, func() {
						ui.Row(c).Wrap().Gap(20).Children(func() {
							for _, choice := range []struct{ value, label string }{{closeAsk, windowText.ask}, {closeBackground, windowText.background}, {closeQuit, windowText.exitChoice}} {
								ui.Radio(c.Key("close-"+choice.value), &selected, choice.value, choice.label).OnChange(func() { s.setCloseBehavior(selected) }).Disabled(s.Busy)
							}
						})
					})
					if !s.TrayAvailable {
						warn := ui.Box(c.Key("window-tray-unavailable")).FillWidth().
							Transition(s.collapseShiftTransition(c)).Children(func() {
							ui.Text(c, windowText.unavailable).FontSize(textSize(c, textMeta)).TextColor(pal.warningInk).LineHeight(1.5)
						})
						s.applyReducedReveal(c, "window-tray-unavailable", warn)
					} else {
						s.clearReducedReveal("window-tray-unavailable")
					}
				}
			})
			ui.Divider(c).Background(pal.line)
			ui.Box(c.Key("window-quit-row")).FillWidth().Padding(16, 0, 0, 0).Transition(s.panelPositionTransition(c)).Children(func() {
				secondary(c, "quit", windowText.quit, s.exitApp).AlignSelf(ui.Start).Disabled(s.Busy)
			})
		})
	})
}

func (s *State) closeDialog(c *ui.Context) {
	pal := colors(c)
	dismiss := func() {
		s.ClosePrompt = false
		s.closeModalDialog(&s.closeDialogNav)
	}
	s.modalDialogHost(c, "close", &s.closeDialogNav, s.ClosePrompt, dismiss, func(backdrop, panel ui.Element, panelTransition ui.ElementTransition) {
		s.dialogContentWithFooterTransition(c, backdrop, panel, "close", "close-content", 520, radiusSheet, panelTransition, func() {
			pageTitle(c, windowText.question)
			ui.Column(c).Gap(8).Children(func() {
				caption(c, windowText.backgroundDetail)
				caption(c, windowText.quitDetail)
				if !s.TrayAvailable {
					ui.Text(c, windowText.unavailable).FontSize(textSize(c, textMeta)).TextColor(pal.warningInk).LineHeight(1.5)
				} else if s.Platform == "windows" {
					caption(c, windowText.overflow)
				}
				if s.SaveError != "" {
					ui.Text(c, s.SaveError).FontSize(textSize(c, textMeta)).TextColor(pal.errorInk).LineHeight(1.5)
				}
			})
			ui.Checkbox(c.Key("remember-close"), &s.RememberClose, windowText.remember).Disabled(s.Busy)
		}, func() {
			cancelBtn := quiet(c, "cancel-close", windowText.cancel, dismiss)
			s.focusModalInitial(&s.closeDialogNav, cancelBtn)
			secondary(c, "close-quit", windowText.quit, func() { s.finishClose(closeQuit, s.RememberClose) }).Disabled(s.Busy)
			primary(c, "close-background", windowText.background, func() { s.finishClose(closeBackground, s.RememberClose) }).Disabled(s.Busy || !s.TrayAvailable)
		})
	})
}
