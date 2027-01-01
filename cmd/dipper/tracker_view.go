package main

import (
	"fmt"
	"net/url"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

func (s *State) trackerSettings(c *ui.Context) {
	ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(16).Children(func() {
		ui.Text(c, "查找下载来源").FontSize(textSize(c, textBody)).FontWeight(500).TextColor(colors(c).ink).LineHeight(1.5).Grow(1).MinWidth(min(float32(180), textSize(c, textBody)*10))
		var manageBtn ui.Element
		manageBtn = secondary(c, "manage-trackers", "管理地址", func() {
			s.beginModalDialog(&s.trackerDialogNav, "manage-trackers", manageBtn.Bounds(), manageBtn.FocusVisible())
			s.openTrackerManager()
		}).Disabled(s.Busy)
		s.restoreModalDialogFocus(&s.trackerDialogNav, s.trackerManagerOpen, "manage-trackers", manageBtn)
	})
}

func (s *State) trackerDialog(c *ui.Context) {
	draft := s.trackerManager
	open := s.trackerManagerOpen && draft != nil
	pal := colors(c)
	cancel := func() {
		s.trackerManagerOpen, s.trackerManager = false, nil
		s.closeModalDialog(&s.trackerDialogNav)
	}
	s.modalDialogHost(c, "tracker", &s.trackerDialogNav, open, cancel, func(backdrop, panel ui.Element, panelTransition ui.ElementTransition) {
		s.dialogFrameWithFooterTransition(c, backdrop, panel, "tracker", 680, radiusLargeSheet, panelTransition, func(pad float32) {
			ui.Scroll(c.Key("tracker-content")).Fill().Children(func() {
				ui.Column(c).Padding(pad, pad, 28).Gap(24).Children(func() {
					pageTitle(c, "查找下载来源")
					s.trackerRecommendedSection(c, draft)
					s.trackerListsSection(c, draft)
					s.trackerManualSection(c, draft)
				})
			})
			bottomScrollEdge(c, pal.dialogSurface)
		}, func() {
			message, ink := draft.message, pal.muted
			if draft.failed {
				ink = pal.errorInk
			}
			if message != "" {
				msgBox := ui.Box(c.Key("tracker-footer-message")).Grow(1).MinWidth(0).
					Transition(s.listEmptyTransition(c, false)).Children(func() {
					ui.Text(c, message).FontSize(textSize(c, textMeta)).TextColor(ink).LineHeight(1.5)
				})
				s.applyReducedReveal(c, "tracker-footer-message", msgBox)
			} else {
				s.clearReducedReveal("tracker-footer-message")
			}
			cancelBtn := secondary(c, "cancel-trackers", "取消", cancel)
			s.focusModalInitial(&s.trackerDialogNav, cancelBtn)
			primary(c, "save-trackers", "保存修改", func() { s.saveTrackerManager(draft) }).
				Disabled(s.Core == nil || s.Busy || draft.reading)
		})
	})
}

func (s *State) trackerRecommendedSection(c *ui.Context, draft *trackerManagerDraft) {
	ui.Column(c.Key("tracker-recommended-section")).FillWidth().Gap(8).Children(func() {
		ui.Checkbox(c.Key("tracker-automatic"), &draft.automaticOn, "使用 Dipper 推荐清单").Disabled(draft.reading)
		summary := "已关闭 · 来自 XIU2"
		if draft.automaticOn {
			summary = fmt.Sprintf("%d 个地址 · 自动更新 · 来自 XIU2", len(s.trackerAutomatic.URLs))
			if !s.trackerAutomatic.FetchedAt.IsZero() {
				summary += " · " + trackerListUpdated(s.trackerAutomatic.FetchedAt)
			}
		}
		tabular(caption(c, summary))
	})
}

func (s *State) trackerListsSection(c *ui.Context, draft *trackerManagerDraft) {
	pal := colors(c)
	ui.Column(c.Key("tracker-lists-section")).FillWidth().Gap(12).Children(func() {
		heading(c, "在线清单")
		ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(12).Children(func() {
			applyControlShadow(c, ui.TextInput(c.Key("tracker-list-input"), &draft.listInput)).
				Label("在线清单链接").Placeholder("https://lists.example.net/trackers.txt").
				Grow(1).MinWidth(220).MinHeight(inputHeight(c)).Radius(radiusSmall).Background(pal.surface).
				Disabled(draft.reading).OnChange(func() {
				if draft.failed {
					draft.report("", false)
				}
			}).OnSubmit(func() { s.readTrackerList(draft, -1) })
			secondary(c, "add-tracker-list", "添加", func() { s.readTrackerList(draft, -1) }).
				Disabled(draft.reading || strings.TrimSpace(draft.listInput) == "")
		})
		if len(draft.lists) == 0 {
			caption(c, "还没有自定义在线清单。")
			return
		}
		ui.Column(c.Key("tracker-subscribed-lists")).FillWidth().Gap(0).Children(func() {
			for index, list := range draft.lists {
				idx, item := index, list
				if idx > 0 {
					ui.Divider(c.Key("tracker-list-sep-" + item.URL)).Background(pal.line)
				}
				name, _ := trackerListName(item.URL)
				meta := fmt.Sprintf("%d 个地址 · %s", len(item.Trackers), trackerListUpdated(item.FetchedAt))
				if item.Disabled {
					meta = "已停用 · " + meta
				}
				ui.Row(c.Key("tracker-list-row-"+item.URL)).Wrap().AlignItems(ui.Center).Gap(12).Padding(12, 0).
					Transition(reorderRowTransition(s.windowResized)).Children(func() {
					ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
						ui.Text(c, name).FontSize(textSize(c, textBody)).FontWeight(500).TextColor(pal.ink).LineHeight(1.5)
						mono(caption(c, item.URL))
						tabular(caption(c, meta))
					})
					ui.Row(c).AlignItems(ui.Center).Gap(8).Shrink(0).Children(func() {
						compactSecondary(c, "refresh-list-"+item.URL, "更新", func() {
							s.readTrackerList(draft, idx)
						}).Label("更新 " + item.URL).Disabled(draft.reading)
						compactQuiet(c, "remove-list-"+item.URL, "删除", func() {
							draft.lists = slices.Delete(draft.lists, idx, idx+1)
							draft.report("", false)
						}).Label("删除 " + item.URL).TextColor(pal.errorInk).Disabled(draft.reading)
					})
				})
			}
		})
	})
}

func (s *State) trackerManualSection(c *ui.Context, draft *trackerManagerDraft) {
	pal := colors(c)
	ui.Column(c.Key("tracker-manual-section")).FillWidth().Gap(12).Children(func() {
		heading(c, "手动添加的地址")
		applyControlShadow(c, mono(ui.TextArea(c.Key("tracker-manual-input"), &draft.manualText))).
			Label("手动添加的地址").
			Placeholder("每行一个地址，例如 udp://tracker.example.net:1337/announce").
			FillWidth().Height(120).Radius(radiusSmall).Background(pal.surface).
			Disabled(draft.reading)
	})
}

func trackerListName(address string) (name, source string) {
	parsed, err := url.Parse(address)
	if err != nil || parsed.Host == "" {
		return address, ""
	}
	name = path.Base(strings.TrimSuffix(parsed.Path, "/"))
	if name == "." || name == "/" {
		return parsed.Host, ""
	}
	return name, parsed.Host + strings.TrimSuffix(parsed.EscapedPath(), "/")
}

func trackerListUpdated(fetchedAt time.Time) string {
	if fetchedAt.IsZero() {
		return "尚未更新"
	}
	return "上次更新 " + fetchedAt.Local().Format("2006-01-02 15:04")
}
