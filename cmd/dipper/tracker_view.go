package main

import (
	"fmt"
	"net/url"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/steampixel007/Dipper/internal/core"
	"github.com/steampixel007/Dipper/internal/trackers"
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
	if open && (!draft.mounted || s.windowResized) {
		draft.resetMotion()
	}
	pal := colors(c)
	cancel := func() {
		s.trackerManagerOpen, s.trackerManager = false, nil
		s.closeModalDialog(&s.trackerDialogNav)
	}
	s.modalDialogHost(c, "tracker", &s.trackerDialogNav, open, cancel, func(backdrop, panel ui.Element, panelTransition ui.ElementTransition) {
		s.dialogFrameWithFooterTransition(c, backdrop, panel, "tracker", 720, radiusLargeSheet, panelTransition, func(pad float32) {
			dir := float32(draft.nav.dir)
			host := ui.Box(c.Key("tracker-view-host")).Fill()
			if !s.windowResized && dir != 0 {
				host.ChildExit(ui.Motion{X: -16 * dir})
			}
			s.fadeTrackerMotion(c, host, &draft.nav.fadePending, &draft.nav.fadeStarted)
			host.Children(func() {
				scroll := ui.Scroll(c.Key("tracker-content-" + draft.selectedList)).Fill().
					Transition(s.trackerViewTransition(c, dir, draft.nav.keyboard))
				scroll.Children(func() {
					ui.Column(c).Padding(pad, pad, 28).Gap(24).Children(func() {
						if draft.selectedList != "" {
							s.trackerListDetails(c, draft)
							return
						}
						pageTitle(c, "查找下载来源")
						s.trackerSubscriptionSection(c, draft)
						s.manualTrackerSection(c, draft)
					})
				})
				motion := &draft.addressBrowser.searchMotion
				if draft.selectedList == "" {
					motion = &draft.previewBrowser.searchMotion
				}
				if motion.frame == s.viewFrame {
					motion.measureViewport(scroll)
					motion.paintLayer(c, "tracker-address-search-motion", false, false)
				}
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
				Disabled(s.Core == nil || s.Busy || draft.reading || draft.editing != "")
		})
	})
	if open {
		draft.mounted = true
	}
}

func (s *State) fadeTrackerMotion(c *ui.Context, host ui.Element, pending *bool, started *time.Time) {
	if !s.reducedMotion(c) || s.windowResized {
		*pending = false
		*started = time.Time{}
		return
	}
	if *pending {
		*pending = false
		*started = c.Now()
	}
	if started.IsZero() {
		return
	}
	const duration = 150 * time.Millisecond
	elapsed := c.Now().Sub(*started)
	if elapsed >= duration {
		*started = time.Time{}
		return
	}
	t := float32(elapsed) / float32(duration)
	if t < 0 {
		t = 0
	}
	// Quadratic ease-out keeps reduced-motion transitions gentle without spatial shift.
	host.Opacity(1 - (1-t)*(1-t))
	c.AnimationFrame()
}

func (draft *trackerManagerDraft) consumeEditFocus(target string, el ui.Element) bool {
	if draft.editFocusTarget == "" || draft.editFocusTarget != target || !el.Valid() || el.IsDisabled() {
		return false
	}
	draft.editFocusTarget = ""
	el.Focus(ui.FocusOptions{PreventScroll: true})
	return true
}

func (s *State) trackerEmptyCaption(c *ui.Context, key, revealKey string, stagger bool, text string) {
	box := ui.Box(c.Key(key)).FillWidth().Transition(s.listEmptyTransition(c, stagger)).Children(func() {
		caption(c, text)
	})
	s.applyReducedReveal(c, revealKey, box)
}

func trackerAddress(c *ui.Context, address string) {
	mono(ui.Text(c, address)).FontSize(textSize(c, textMeta)).TextColor(colors(c).ink).LineHeight(1.5).Selectable().Grow(1).MinWidth(0)
}

func (s *State) manualTrackerSection(c *ui.Context, draft *trackerManagerDraft) {
	locked := draft.reading || draft.editing != ""
	ui.Column(c.Key("tracker-manual-section")).FillWidth().Gap(16).
		Transition(s.panelPositionTransition(c)).Children(func() {
		var addBtn ui.Element
		ui.Row(c).Wrap().AlignItems(ui.Center).Gap(12).Children(func() {
			heading(c, "手动添加的地址")
			ui.Spacer(c)
			addBtn = compactSecondary(c, "add-tracker-server", "添加地址", func() { draft.edit("manual", -1, "") }).Disabled(locked)
		})
		if draft.editing == "" {
			draft.consumeEditFocus("add-tracker-server", addBtn)
		}
		if len(draft.manual) == 0 && draft.editing != "manual" {
			s.trackerEmptyCaption(c, "tracker-manual-empty", "tracker-manual-empty", true, "还没有手动添加的地址。")
		} else {
			s.clearReducedReveal("tracker-manual-empty")
		}
		disabledSet := trackerDisabledSet(draft.disabled)
		for index, address := range draft.manual {
			if draft.editing == "manual" && index == draft.editIndex {
				s.manualTrackerEditor(c, draft)
				continue
			}
			idx, addr := index, address
			key := "tracker-server-" + addr
			row := ui.Row(c.Key(key)).Wrap().AlignItems(ui.Center).Gap(12).Padding(8, 0).
				Transition(reorderRowTransition(s.windowResized))
			menuOpen := ui.Local(row, rowMenuOpenKey{}, func() bool { return false })
			row.Children(func() {
				trackerAddress(c, addr)
				menuBtn := s.compactRowActionMenu(
					c,
					key+"-menu",
					"管理",
					"管理 "+addr,
					menuOpen,
					locked,
					ui.AnchorBottomEnd,
					ui.AnchorTopEnd,
					[]cascadingMenuItem{
						{Key: "edit", Label: "编辑", Disabled: locked, Action: func() { draft.edit("manual", idx, addr) }},
						{Key: "copy", Label: "复制地址", Disabled: locked || s.CopyText == nil, Action: func() {
							s.CopyText(addr)
							draft.message, draft.failed = "已复制地址。", false
						}},
						{Key: "delete-divider", Separator: true},
						{Key: "delete", Label: "删除", Disabled: locked, Danger: true, Action: func() {
							draft.manual = slices.Delete(draft.manual, idx, idx+1)
						}},
					},
					true,
				)
				if draft.editing == "" {
					draft.consumeEditFocus(key+"-menu", menuBtn)
				}
				if _, disabled := disabledSet[addr]; disabled {
					compactSecondary(c, "restore", "添加回来", func() { draft.setAddressRemoved(addr, false) }).Label("添加回来 " + addr).Disabled(locked)
				}
			})
		}
		if draft.editing == "manual" && draft.editIndex < 0 {
			s.manualTrackerEditor(c, draft)
		}
		if draft.editing != "manual" {
			s.clearReducedReveal("manual-tracker-editor")
			if strings.HasPrefix(draft.editFocusTarget, "tracker-server-") && addBtn.Valid() && !addBtn.IsDisabled() {
				draft.editFocusTarget = ""
				addBtn.Focus(ui.FocusOptions{PreventScroll: true})
			}
		}
	})
}

func (s *State) manualTrackerEditor(c *ui.Context, draft *trackerManagerDraft) {
	editorKey := "manual-tracker-editor-new"
	if draft.editIndex >= 0 {
		editorKey = fmt.Sprintf("manual-tracker-editor-%d", draft.editIndex)
	}
	panel := ui.Column(c.Key(editorKey)).FillWidth().Gap(16).
		Transition(s.collapseShiftTransition(c)).Children(func() {
		input := ui.TextArea(c.Key("tracker-server-input"), &draft.input).Label("下载来源地址").
			Placeholder("udp://tracker.example.net:1337/announce").FillWidth().Height(80).Radius(radiusSmall).Background(colors(c).surface)
		draft.consumeEditFocus("tracker-server-input", input)
		label := "添加到列表"
		if draft.editIndex >= 0 {
			label = "确认编辑"
		}
		ui.Row(c).Wrap().Gap(12).Children(func() {
			primary(c, "confirm-tracker-server", label, draft.addManual)
			secondary(c, "cancel-tracker-server", "取消编辑", func() { draft.edit("", -1, "") })
		})
	})
	s.applyReducedReveal(c, "manual-tracker-editor", panel)
}

func (s *State) trackerSubscriptionSection(c *ui.Context, draft *trackerManagerDraft) {
	locked := draft.reading || draft.editing != ""
	ui.Column(c.Key("tracker-subscriptions-section")).FillWidth().Gap(16).
		Transition(s.panelPositionTransition(c)).Children(func() {
		var addListBtn ui.Element
		ui.Row(c).Wrap().AlignItems(ui.Center).Gap(12).Children(func() {
			heading(c, "在线清单")
			ui.Spacer(c)
			addListBtn = compactSecondary(c, "add-tracker-list", "订阅清单", func() { draft.edit("list", -1, "") }).Disabled(locked)
		})
		if draft.editing == "" {
			draft.consumeEditFocus("add-tracker-list", addListBtn)
		}
		autoBtn := s.trackerListRow(c.Key(automaticTrackerList), draft, automaticTrackerList, "Dipper 推荐清单", "自动更新 · 来自 XIU2", s.trackerAutomatic.URLs, draft.automaticOff, false)
		if len(draft.lists) == 0 && draft.editing != "list" {
			s.trackerEmptyCaption(c, "tracker-lists-empty", "tracker-lists-empty", false, "还没有自己订阅的清单。")
		} else {
			s.clearReducedReveal("tracker-lists-empty")
		}
		if len(draft.lists) > 0 && draft.editing != "list" {
			listsBox := ui.Column(c.Key("tracker-subscribed-lists")).FillWidth().Gap(16).Transition(s.collapseShiftTransition(c)).Children(func() {
				browser := &draft.listBrowser
				if len(draft.lists) > 4 || browser.query != "" {
					trackerSearch(c.Key("search-lists"), browser, "搜索清单", "按名称或链接搜索")
				}
				var matching []core.TrackerList
				for _, list := range draft.lists {
					if browser.matches(list.URL) {
						matching = append(matching, list)
					}
				}
				start, end, pages := browser.bounds(len(matching), 4)
				pageDir := float32(browser.pageDir)
				pageHost := ui.Box(c.Key("tracker-lists-page-host")).FillWidth()
				if !s.windowResized && pageDir != 0 {
					pageHost.ChildExit(ui.Motion{X: -16 * pageDir})
				}
				s.fadeTrackerMotion(c, pageHost, &browser.fadePending, &browser.fadeStarted)
				pageHost.Children(func() {
					ui.Column(c.Key(fmt.Sprintf("tracker-lists-page-%d", browser.page))).FillWidth().Gap(16).
						Transition(s.trackerPageTransition(c, pageDir, browser.keyboard)).Children(func() {
						for _, list := range matching[start:end] {
							name, host := trackerListName(list.URL)
							s.trackerListRow(c.Key(list.URL), draft, list.URL, name, host, list.Trackers, list.Disabled, true)
						}
						if len(matching) == 0 {
							s.trackerEmptyCaption(c, "tracker-lists-search-empty", "tracker-lists-search-empty", true, "没有找到匹配的清单。")
						} else {
							s.clearReducedReveal("tracker-lists-search-empty")
						}
					})
				})
				trackerPagination(c.Key("list-pages"), browser, pages, fmt.Sprintf("%d 份清单", len(matching)), "清单")
			})
			s.applyReducedReveal(c, "tracker-subscribed-lists", listsBox)
		} else {
			s.clearReducedReveal("tracker-subscribed-lists")
			s.clearReducedReveal("tracker-lists-search-empty")
		}
		if draft.nav.restoreFocus && autoBtn.Valid() && !autoBtn.IsDisabled() {
			draft.nav.restoreFocus = false
			autoBtn.Focus(ui.FocusOptions{PreventScroll: true})
		}
		if draft.editing == "list" {
			s.trackerSubscriptionEditor(c, draft)
		} else {
			s.clearReducedReveal("tracker-list-editor")
			s.clearReducedReveal("tracker-list-preview-summary")
			s.clearReducedReveal("tracker-list-preview")
		}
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

func (s *State) trackerListRow(c *ui.Context, draft *trackerManagerDraft, key, title, source string, addresses []string, removed, animateRow bool) ui.Element {
	pal := colors(c)
	var detailsBtn ui.Element
	row := ui.Row(c).AlignItems(ui.Center).Gap(16).Padding(8, 0)
	if animateRow {
		row.Transition(reorderRowTransition(s.windowResized))
	}
	row.Children(func() {
		ui.Column(c).MinWidth(0).Grow(1).Gap(4).Children(func() {
			titleEl := ui.Text(c.Key("tracker-list-title-"+key), title).FontSize(textSize(c, textBody)).FontWeight(500).TextColor(pal.ink).LineHeight(1.5).IgnoreInput(true)
			if !s.windowResized && !s.reducedMotion(c) {
				titleEl.Transition(trackerListTitleTransition(key, draft.nav.keyboard))
			}
			count := fmt.Sprintf("%d 个地址", trackerAddressCount(draft, addresses))
			if removed {
				count = "已删除"
			}
			if source != "" {
				count += " · " + source
			}
			tabular(caption(c, count))
		})
		label := "查看地址"
		if removed {
			label = "查看清单"
		}
		accessible := key
		if key == automaticTrackerList {
			accessible = title
		}
		detailsBtn = compactSecondary(c, "details", label, func() {
			draft.selectListWithMotion(key, detailsBtn.FocusVisible())
		}).Label("查看 " + accessible).Disabled(draft.reading || draft.editing != "")
		if draft.nav.restoreFocus && draft.nav.returnListKey == key && detailsBtn.Valid() && !detailsBtn.IsDisabled() {
			draft.nav.restoreFocus = false
			detailsBtn.Focus(ui.FocusOptions{PreventScroll: true})
		}
	})
	return detailsBtn
}

func trackerDisabledSet(disabled []string) map[string]struct{} {
	if len(disabled) == 0 {
		return nil
	}
	set := make(map[string]struct{}, len(disabled))
	for _, address := range disabled {
		set[address] = struct{}{}
	}
	return set
}

func trackerAddressCount(draft *trackerManagerDraft, addresses []string) int {
	if len(draft.disabled) == 0 {
		return len(addresses)
	}
	disabledSet := trackerDisabledSet(draft.disabled)
	count := 0
	for _, address := range addresses {
		if _, disabled := disabledSet[address]; !disabled {
			count++
		}
	}
	return count
}

func trackerSearch(c *ui.Context, browser *trackerBrowser, label, placeholder string) {
	ui.SearchField(c, &browser.query).Label(label).Placeholder(placeholder).MinHeight(inputHeight(c)).FillWidth().
		Radius(radiusSmall).Background(colors(c).surface).
		OnChange(browser.resetSearchPage)
}

func trackerPagination(c *ui.Context, browser *trackerBrowser, pages int, count, label string) {
	if pages <= 1 {
		return
	}
	ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
		tabular(ui.Text(c, fmt.Sprintf("第 %d / %d 页 · %s", browser.page+1, pages, count))).
			FontSize(textSize(c, textMeta)).TextColor(colors(c).muted).Grow(1)
		var prevBtn, nextBtn ui.Element
		prevBtn = compactSecondary(c, "previous", "上一页", func() {
			browser.setPage(browser.page-1, -1, prevBtn.FocusVisible())
		}).Label(label + "上一页").Disabled(browser.page == 0)
		nextBtn = compactSecondary(c, "next", "下一页", func() {
			browser.setPage(browser.page+1, 1, nextBtn.FocusVisible())
		}).Label(label + "下一页").Disabled(browser.page+1 == pages)
	})
}

func (s *State) trackerListDetails(c *ui.Context, draft *trackerManagerDraft) {
	key := draft.selectedList
	index := slices.IndexFunc(draft.lists, func(list core.TrackerList) bool { return list.URL == key })
	var title string
	var list core.TrackerList
	switch {
	case key == automaticTrackerList:
		title = "Dipper 推荐清单"
		list = core.TrackerList{URL: trackers.FallbackURL, Trackers: s.trackerAutomatic.URLs, FetchedAt: s.trackerAutomatic.FetchedAt, Disabled: draft.automaticOff}
	case index >= 0:
		list = draft.lists[index]
		title, _ = trackerListName(list.URL)
	default:
		return
	}
	ui.Column(c).Gap(12).Children(func() {
		ui.Row(c).Wrap().Gap(12).Children(func() {
			var backBtn ui.Element
			backBtn = compactSecondary(c, "back-to-lists", "返回下载来源", func() {
				draft.selectListWithMotion("", backBtn.FocusVisible())
			}).Disabled(draft.reading)
			if draft.nav.focusBack && backBtn.Valid() && !backBtn.IsDisabled() {
				draft.nav.focusBack = false
				backBtn.Focus(ui.FocusOptions{PreventScroll: true})
			}
		})
		titleEl := pageTitle(c.Key("tracker-detail-title-"+key), title).IgnoreInput(true)
		if !s.windowResized && !s.reducedMotion(c) {
			titleEl.Transition(trackerListTitleTransition(key, draft.nav.keyboard))
		}
		if list.URL != "" {
			ui.Row(c).AlignItems(ui.Center).Gap(12).Children(func() {
				trackerAddress(c, list.URL)
				compactSecondary(c, "copy-list-url", "复制链接", func() { s.CopyText(list.URL) }).Disabled(s.CopyText == nil)
			})
			caption(c, trackerListUpdated(list.FetchedAt))
			ui.Row(c).Wrap().Gap(8).Children(func() {
				if index >= 0 {
					compactSecondary(c, "refresh-list", "立即更新", func() { s.readTrackerList(draft, index) }).Disabled(draft.reading)
					if list.Disabled {
						compactSecondary(c, "add-back-list", "添加清单", func() { draft.lists[index].Disabled = false })
					}
					var removeBtn ui.Element
					removeBtn = compactSecondary(c, "remove-list", "删除订阅", func() {
						draft.lists = slices.Delete(draft.lists, index, index+1)
						draft.selectListWithMotion("", removeBtn.FocusVisible())
					}).Disabled(draft.reading)
				}
				if key == automaticTrackerList {
					label := "删除推荐清单"
					if list.Disabled {
						label = "添加回来"
					}
					compactSecondary(c, "change-automatic-list", label, func() { draft.automaticOff = !draft.automaticOff })
				}
			})
		}
		if list.Disabled {
			notice := ui.Box(c.Key("tracker-list-disabled-notice")).FillWidth().
				Transition(s.collapseShiftTransition(c)).Children(func() {
				caption(c, "这份清单已删除。")
			})
			s.applyReducedReveal(c, "tracker-list-disabled-notice", notice)
		} else {
			s.clearReducedReveal("tracker-list-disabled-notice")
		}
		if len(list.Trackers) == 0 {
			s.clearReducedReveal("tracker-removed-toggle")
			s.trackerEmptyCaption(c, "tracker-list-no-addresses", "tracker-list-no-addresses", false, "还没有获取到地址。")
			return
		}
		s.clearReducedReveal("tracker-list-no-addresses")
		disabledSet := trackerDisabledSet(draft.disabled)
		activeCount := len(list.Trackers)
		if len(disabledSet) > 0 {
			activeCount = 0
			for _, address := range list.Trackers {
				if _, disabled := disabledSet[address]; !disabled {
					activeCount++
				}
			}
		}
		removedCount := len(list.Trackers) - activeCount
		if removedCount > 0 || draft.showRemoved {
			pal := colors(c)
			toggleRow := ui.Row(c.Key("tracker-removed-toggle")).FillWidth().
				Transition(s.collapseShiftTransition(c)).Children(func() {
				label := fmt.Sprintf("已删除的地址（%d）", removedCount)
				if draft.showRemoved {
					label = "查看现有地址"
				}
				var toggleBtn ui.Element
				toggleBtn = ui.ButtonBase(c.Key("show-removed")).
					Label(label).
					Radius(radiusSmall).
					Padding(compactPaddingY, compactPaddingX).
					Gap(controlGap).
					FontSize(textSize(c, textControl)).
					FontWeight(500).
					Background(pal.surface).
					Border(1, pal.outline).
					TextColor(pal.ink).
					Cursor(ui.CursorPointer)
				if toggleBtn.Hovered() {
					toggleBtn.Background(pal.surfaceHover)
				}
				tactile(toggleBtn).Children(func() {
					ui.Text(c, label).SingleLine().ContentTransition(s.contentTextTransition(c))
				}).OnClick(func() {
					draft.toggleShowRemoved(toggleBtn.FocusVisible())
				})
			})
			s.applyReducedReveal(c, "tracker-removed-toggle", toggleRow)
		} else {
			s.clearReducedReveal("tracker-removed-toggle")
		}
		var addresses []string
		for _, address := range list.Trackers {
			_, disabled := disabledSet[address]
			if disabled == draft.showRemoved {
				addresses = append(addresses, address)
			}
		}
		removedDir := float32(draft.removedNav.dir)
		modeHost := ui.Box(c.Key("tracker-addresses-mode-host")).FillWidth().
			Transition(s.panelPositionTransition(c))
		if !s.windowResized && removedDir != 0 {
			modeHost.ChildExit(ui.Motion{X: -16 * removedDir})
		}
		s.fadeTrackerMotion(c, modeHost, &draft.removedNav.fadePending, &draft.removedNav.fadeStarted)
		modeHost.Children(func() {
			modeKey := fmt.Sprintf("tracker-addresses-mode-%t", draft.showRemoved)
			ui.Column(c.Key(modeKey)).FillWidth().Gap(12).
				Transition(s.trackerViewTransition(c, removedDir, draft.removedNav.keyboard)).Children(func() {
				label := "删除"
				if draft.showRemoved {
					label = "添加回来"
				}
				s.trackerAddressPage(c.Key("list-addresses"), "list-addresses-"+modeKey, &draft.addressBrowser, addresses, label, func(address string) {
					draft.setAddressRemoved(address, !draft.showRemoved)
				})
			})
		})
	})
}

func trackerListUpdated(fetchedAt time.Time) string {
	if fetchedAt.IsZero() {
		return "尚未更新"
	}
	return "上次更新 " + fetchedAt.Local().Format("2006-01-02 15:04")
}

func (s *State) trackerSubscriptionEditor(c *ui.Context, draft *trackerManagerDraft) {
	panel := ui.Column(c.Key("tracker-list-editor")).FillWidth().Gap(16).
		Transition(s.collapseShiftTransition(c)).Children(func() {
		ui.Field(c.Key("tracker-list-field"), "在线清单链接", func() {
			input := ui.TextInput(c.Key("tracker-list-input"), &draft.input).
				Placeholder("https://lists.example.net/trackers.txt").FillWidth().MinHeight(inputHeight(c)).
				Radius(radiusSmall).Background(colors(c).surface).
				Disabled(draft.reading).OnChange(func() {
				draft.preview = core.TrackerList{}
				draft.report("", false)
			}).OnSubmit(func() { s.readTrackerList(draft, -1) })
			draft.consumeEditFocus("tracker-list-input", input)
		})
		if draft.preview.URL != "" {
			current := core.Settings{ExtraTrackers: strings.Join(draft.manual, "\n"), TrackerLists: draft.lists}
			existing := append(current.ActiveExtraTrackers(), activeAutomaticTrackers(s.trackerAutomatic, draft.automaticOff)...)
			known := make(map[string]bool, len(existing))
			for _, address := range existing {
				known[address] = true
			}
			disabledSet := trackerDisabledSet(draft.disabled)
			duplicates := 0
			for _, address := range draft.preview.Trackers {
				if _, disabled := disabledSet[address]; known[address] && !disabled {
					duplicates++
				}
			}
			summary := ui.Box(c.Key("tracker-list-preview-summary")).FillWidth().
				Transition(s.collapseShiftTransition(c)).Children(func() {
				caption(c, fmt.Sprintf("读到 %d 个有效地址，其中 %d 个已配置。", len(draft.preview.Trackers), duplicates))
			})
			s.applyReducedReveal(c, "tracker-list-preview-summary", summary)
		} else {
			s.clearReducedReveal("tracker-list-preview-summary")
		}
		ui.Row(c).Wrap().Gap(12).Children(func() {
			secondary(c, "preview-tracker-list", "预览地址", func() { s.readTrackerList(draft, -1) }).Disabled(draft.reading)
			if draft.preview.URL != "" {
				primary(c, "confirm-tracker-list", "添加订阅", func() {
					draft.lists = append(draft.lists, draft.preview)
					draft.edit("", -1, "")
				})
			}
			secondary(c, "cancel-tracker-list", "取消编辑", func() { draft.edit("", -1, "") }).Disabled(draft.reading)
		})
		if draft.preview.URL != "" {
			preview := ui.Column(c.Key("tracker-list-preview")).FillWidth().Gap(12).
				Transition(s.collapseShiftTransition(c)).Children(func() {
				s.trackerAddressPage(c.Key("preview-addresses"), "preview-addresses", &draft.previewBrowser, draft.preview.Trackers, "", nil)
			})
			s.applyReducedReveal(c, "tracker-list-preview", preview)
		} else {
			s.clearReducedReveal("tracker-list-preview")
		}
	})
	s.applyReducedReveal(c, "tracker-list-editor", panel)
}

func (s *State) trackerAddressPage(c *ui.Context, revealScope string, browser *trackerBrowser, addresses []string, actionLabel string, action func(string)) {
	const pageSize = 8
	if len(addresses) > pageSize || browser.query != "" {
		trackerSearch(c.Key("search"), browser, "搜索地址", "按域名或地址搜索")
	}
	var matching []string
	for _, address := range addresses {
		if browser.matches(address) {
			matching = append(matching, address)
		}
	}
	start, end, pages := browser.bounds(len(matching), pageSize)
	motion := &browser.searchMotion
	if motion.frame+1 != s.viewFrame {
		*motion = downloadListMotion{}
	}
	duration := 220 * time.Millisecond
	if browser.query == "" {
		duration = 180 * time.Millisecond
	}
	motion.sync(c, s.viewFrame, browser.query, 0, matching[start:end], duration, 0, s.reducedMotion(c), s.windowResized)
	motion.ownsSearchExits = true
	pageDir := float32(browser.pageDir)
	pageHost := ui.Box(c.Key("page-host")).FillWidth()
	if !s.windowResized && pageDir != 0 {
		pageHost.ChildExit(ui.Motion{X: -16 * pageDir})
	}
	s.fadeTrackerMotion(c, pageHost, &browser.fadePending, &browser.fadeStarted)
	emptyReveal := revealScope + "-empty"
	rowScopeReady := s.markReducedScope("tracker-rows:" + revealScope)
	pageHost.Children(func() {
		ui.Column(c.Key(fmt.Sprintf("page-%d", browser.pageRevision))).FillWidth().Gap(12).
			Transition(s.trackerPageTransition(c, pageDir, browser.keyboard)).Children(func() {
			for _, address := range matching[start:end] {
				row := c.Key(fmt.Sprintf("%s-p%d-q%t", address, browser.page, browser.query != ""))
				item := ui.Row(row).AlignItems(ui.Center).Gap(12).Padding(4, 0)
				if motion.duration == 0 {
					item.Transition(s.titleWordChipTransition(c))
				}
				motion.capture(address, "", item, nil)
				s.applyReducedAppear(c, "tracker-row:"+revealScope+":"+address, rowScopeReady, item)
				item.Children(func() {
					trackerAddress(row, address)
					if action != nil {
						run := func() { action(address) }
						button := compactSecondary(row, "change-address", actionLabel, run).Label(actionLabel + " " + address)
						motion.bindAction(address, button, run)
					}
				})
			}
			if len(matching) == 0 {
				label := "这里还没有地址。"
				if browser.query != "" {
					label = "没有找到匹配的地址。"
				}
				if motion.duration > 0 {
					empty := ui.Box(c.Key("empty")).FillWidth()
					motion.capture("empty", "", empty, nil)
					empty.Children(func() { caption(c, label) })
				} else {
					s.trackerEmptyCaption(c, "empty", emptyReveal, true, label)
				}
			} else {
				s.clearReducedReveal(emptyReveal)
			}
		})
	})
	trackerPagination(c.Key("pages"), browser, pages, fmt.Sprintf("%d 个地址", len(matching)), "地址")
}
