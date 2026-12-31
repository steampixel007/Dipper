package main

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"
)

type libraryPosterNavigation struct {
	id           string
	keyboard     bool
	focusBack    bool
	restoreFocus bool
	checkFocusAt time.Time
}

type followDetailNavigation struct {
	subID            string
	animeID          string
	fromBrowseHero   bool
	fromNewResources bool
	newResources     ui.Element
	entryHeroStarted time.Time
	keyboard         bool
	focusBack        bool
	restoreFocus     bool
	checkFocusAt     time.Time
}

func (s *State) restoreFollowDetailFocus(c *ui.Context, poster, sidebar ui.Element) {
	navigation := &s.followDetailNav
	if !navigation.restoreFocus {
		return
	}
	if poster.Valid() {
		if navigation.checkFocusAt.IsZero() {
			// A build pass can repeat before MyGo lays out the returning grid.
			navigation.checkFocusAt = c.Now().Add(time.Millisecond)
			c.After(time.Millisecond)
		}
		if c.Now().Before(navigation.checkFocusAt) {
			return
		}
	}
	navigation.restoreFocus = false
	target := sidebar
	if poster.Valid() && !poster.IsDisabled() && poster.InView() {
		target = poster
	}
	if entry := navigation.newResources; entry.Valid() && !entry.IsDisabled() && entry.InView() {
		target = entry
	}
	if target.Valid() {
		target.Focus(ui.FocusOptions{PreventScroll: true})
	}
}

func (s *State) openLibraryPoster(id string, keyboard bool) {
	if _, ok := s.subscription(id); !ok {
		return
	}
	s.openLibrary(id)
	s.libraryPoster = libraryPosterNavigation{id: id, keyboard: keyboard, focusBack: true}
}

func (s *State) leaveLibrary(keyboard bool) {
	s.libraryPoster.keyboard = keyboard
	if s.LibraryReturn == browseDetailReturn {
		s.browseDetailNav.keyboard = keyboard
	}
	s.enterPage(s.libraryBackPage())
}

func (s *State) focusLibraryBack(back ui.Element) {
	if s.libraryPoster.focusBack {
		s.libraryPoster.focusBack = false
		back.Focus(ui.FocusOptions{PreventScroll: true})
		return
	}
	if s.LibraryReturn == browseDetailReturn && s.browseDetailNav.focusBack && back.Valid() {
		s.browseDetailNav.focusBack = false
		back.Focus(ui.FocusOptions{PreventScroll: true})
	}
}

func (s *State) restoreLibraryPosterFocus(c *ui.Context, poster, sidebar ui.Element) {
	navigation := &s.libraryPoster
	if !navigation.restoreFocus {
		return
	}
	if poster.Valid() {
		if navigation.checkFocusAt.IsZero() {
			// A build pass can repeat before MyGo lays out the returning grid.
			navigation.checkFocusAt = c.Now().Add(time.Millisecond)
			c.After(time.Millisecond)
		}
		if c.Now().Before(navigation.checkFocusAt) {
			return
		}
	}
	navigation.restoreFocus = false
	target := sidebar
	if poster.InView() {
		target = poster
	}
	target.Focus(ui.FocusOptions{PreventScroll: true})
}

func (s *State) libraryHero(c *ui.Context, sub Subscription, embedded bool) {
	anime := s.anime(sub.AnimeID)
	pal := colors(c)
	_, height := c.Size()
	var coverTransition, titleTransition ui.ElementTransition
	if s.LibraryReturn == browseDetailReturn {
		coverTransition, titleTransition = s.browseDetailHeroTransitions(c, sub.AnimeID)
	} else if s.windowResized || s.reducedMotion(c) {
		coverTransition, titleTransition = ui.ElementTransition{Duration: -1}, ui.ElementTransition{Duration: -1}
	} else {
		coverTransition, titleTransition = followHeroTransitions(sub, s.libraryPoster.keyboard)
	}
	if s.libraryCover.navigation == sub.ID {
		coverTransition = ui.ElementTransition{Duration: -1}
		titleTransition = ui.ElementTransition{Duration: -1}
	}
	browseFlight := s.versionHero.page == "library" && s.versionHero.flight != nil
	if browseFlight {
		coverTransition, titleTransition = ui.ElementTransition{Duration: -1}, ui.ElementTransition{Duration: -1}
	}
	titleScroll := s.libraryCover.heroScroll
	heroContent := func() {
		ui.Column(c).Gap(12).Children(func() {
			title := pageTitle(c.Key("library-hero-title-"+sub.AnimeID), anime.Title).Transition(titleTransition)
			if s.versionHero.page == "library" {
				s.trackVersionHero(ui.Element{}, title)
			}
			if s.libraryPoster.id == sub.ID {
				title.IgnoreInput(true).ContentTransition(ui.ContentTransition{Morph: true})
			} else if s.LibraryReturn == browseDetailReturn && s.browseDetailNav.animeID == sub.AnimeID {
				title.ContentTransition(ui.ContentTransition{Morph: true})
			}
			if s.LibraryReturn == "following" {
				s.trackLibraryTitle(c, title, sub.ID, pageTitleFont(c), true, titleScroll)
			}
			if embedded {
				s.resourcePageTitle(title)
			}
			if sub.GroupName != "" {
				caption(c, sub.GroupName)
			}
			ui.Row(c).Wrap().AlignItems(ui.Center).Gap(12).Children(func() {
				switch {
				case sub.Paused:
					caption(c, "已暂停")
				case sub.Active:
					label := "下载中"
					if sub.Progress > 0 {
						label = fmt.Sprintf("下载中 %d%%", int(sub.Progress*100))
					}
					tabular(statusPill(c, label, pal.accentInk, pal.accentWash))
				default:
					caption(c, "自动追番中")
				}
				if sub.NewCount > 0 {
					var newBtn ui.Element
					newBtn = compactQuiet(c, "library-new-"+sub.ID, fmt.Sprintf("新资源 %d 条", sub.NewCount), func() {
						s.viewSubscriptionResourcesWithMotion(sub.ID, newBtn.FocusVisible())
						s.OnlyNew = true
					}).Label(fmt.Sprintf("新资源 %d 条 %s", sub.NewCount, sub.GroupName)).TextColor(pal.warningInk).Background(pal.warningWash).Disabled(s.exclusiveBusy())
				}
				proj := s.libraryProjectionFor(sub.AnimeID)
				completedCount := proj.completedCount
				unwatchedCount := proj.unwatchedCount
				tabular(caption(c, fmt.Sprintf("已完成 %d 个下载", completedCount))).
					ContentTransition(ui.ContentTransition{Numeric: true, Animation: &contentMotion})
				unwatchedKey := "library-unwatched-" + sub.ID
				caughtUpKey := "library-caught-up-" + sub.ID
				if completedCount > 0 {
					if unwatchedCount > 0 {
						s.clearReducedReveal(caughtUpKey)
						pill := tabular(statusPill(c.Key(unwatchedKey), fmt.Sprintf("未看 %d 集", unwatchedCount), pal.accentInk, pal.accentWash)).
							ContentTransition(ui.ContentTransition{Numeric: true, Animation: &contentMotion})
						if !s.windowResized && !s.reducedMotion(c) {
							pill.Transition(fadeTransition)
						}
						s.applyReducedReveal(c, unwatchedKey, pill)
					} else {
						s.clearReducedReveal(unwatchedKey)
						caught := caption(c.Key(caughtUpKey), watchText.caughtUp)
						if !s.windowResized && !s.reducedMotion(c) {
							caught.Transition(fadeTransition)
						}
						s.applyReducedReveal(c, caughtUpKey, caught)
					}
				} else {
					s.clearReducedReveal(unwatchedKey)
					s.clearReducedReveal(caughtUpKey)
				}
			})
			ctaKey := "library-hero-cta-" + sub.ID
			if nextIdx, nextEp, ok := s.nextEpisodeToWatch(sub.AnimeID); ok {
				epTitle := releaseLabelOrUnknown(nextEp.Episode, nextEp.Title)
				btnLabel := fmt.Sprintf(watchText.watchEpisode, epTitle)
				if nextEp.hasResumePoint() {
					btnLabel = fmt.Sprintf(watchText.continueEpisodeAt, epTitle, formatPlaybackClock(nextEp.WatchPosSec))
				}
				ctaRow := ui.Row(c.Key(ctaKey)).Wrap().AlignItems(ui.Center).Gap(12).Transition(s.collapseShiftTransition(c))
				s.applyReducedReveal(c, ctaKey, ctaRow)
				ctaRow.Children(func() {
					primaryControl(c, "library-continue-"+sub.ID).Label(btnLabel).Disabled(s.taskBusy(nextEp.ID)).Children(func() {
						ui.Text(c, s.taskLabel(nextEp.ID, playAction, btnLabel)).SingleLine().ContentTransition(ui.ContentTransition{Animation: &contentMotion})
					}).OnClick(func() { s.playDownload(nextIdx) })
				})
			} else {
				s.clearReducedReveal(ctaKey)
			}
			errKey := "library-check-error-" + sub.ID
			if sub.CheckFailed {
				errRow := ui.Row(c.Key(errKey)).Wrap().AlignItems(ui.Center).Gap(12).Padding(12, 16).Radius(radiusControl).Background(pal.warningWash).
					Transition(s.collapseShiftTransition(c))
				s.applyReducedReveal(c, errKey, errRow)
				errRow.Children(func() {
					ui.Text(c, "检查更新失败："+sourceLastErrorMessage(sub.LastError)).FontSize(textSize(c, textMeta)).TextColor(pal.warningInk).LineHeight(1.5).Grow(1).MinWidth(0)
					compactQuiet(c, "retry-check-"+sub.ID, "重试检查", func() { s.check(sub.ID) }).Label("重试检查 " + sub.GroupName).TextColor(pal.warningInk).Disabled(sub.Paused || s.Busy)
				})
			} else {
				s.clearReducedReveal(errKey)
			}
		})
	}
	ui.Row(c).Padding(16, pageInsetX(c), 24).Gap(24).AlignItems(ui.Start).Children(func() {
		cover := ui.Box(c.Key("library-hero-cover-" + sub.AnimeID)).Radius(coverRadius).
			Transition(coverTransition)
		if s.versionHero.page == "library" {
			s.trackVersionHero(cover, ui.Element{})
		}
		if s.libraryPoster.id == sub.ID {
			cover.IgnoreInput(true).Draw(func(p *ui.Painter, box ui.Rect) {
				if !s.hideLibraryCover(sub.ID, true, p.Now()) {
					p.Shadow(box, coverRadius, 0, 10, 24, -4, pal.cardShadowHover)
				}
			})
		} else {
			cover.Shadow(0, 10, 24, -4, pal.cardShadowHover)
		}
		cover.Children(func() {
			art := s.featuredCover(c, anime, 96, 132)
			if s.libraryPoster.id == sub.ID {
				s.trackLibraryCover(c, cover, art, sub.ID, sub.AnimeID, true, false, false)
			}
		})
		if embedded {
			ui.Column(c).Grow(1).MinWidth(0).Children(heroContent)
		} else {
			titleScroll = ui.Scroll(c.Key("library-hero")).Grow(1).MinWidth(0).MaxHeight(height * .4)
			if s.versionHero.page == "library" {
				s.versionHero.titleViewport = titleScroll
			}
			titleScroll.Children(heroContent)
		}
		folder := sub.Folder
		var more ui.Element
		ui.Row(c).AlignItems(ui.Center).Gap(4).Shrink(0).Children(func() {
			folderDisabled := s.exclusiveBusy() || folder == "" || s.OpenFolder == nil
			folderBtn := ui.ButtonBase(c.Key("library-open-folder-"+sub.ID)).
				Label("打开文件夹").Tooltip("打开番剧文件夹").
				MinHeight(rowActionHeight(c)).Padding(8, 12, 8, 8).Gap(4).
				AlignItems(ui.Center).Justify(ui.Center).Radius(radiusControl).
				TextColor(pal.muted).Cursor(ui.CursorPointer).Disabled(folderDisabled)
			if !folderDisabled && folderBtn.Hovered() {
				folderBtn.Background(pal.chrome).TextColor(pal.ink)
			}
			tactile(folderBtn).Children(func() {
				icon(c, "folder")
				ui.Text(c, "打开文件夹").FontSize(textSize(c, textControl)).FontWeight(500).SingleLine()
			}).OnClick(func() {
				if s.OpenFolder != nil {
					s.OpenFolder(folder)
				}
			})
			more = iconButton(c, "library-menu", "更多操作", "more", nil)
		})
		removeKey := "remove-follow-" + sub.ID
		if s.removeDialogNav.triggerKey == removeKey {
			s.removePanelMotion.returnTo = more.Bounds()
			s.restoreModalDialogFocus(&s.removeDialogNav, s.RemovePrompt, removeKey, more)
		}
		canMarkAll := s.unwatchedDownloads(sub.AnimeID) > 0
		if more.Clicked() {
			s.LibraryMenuOpen = !s.LibraryMenuOpen
			if s.LibraryMenuOpen {
				// A progress callback must never move 取消追番 under the pointer.
				s.libraryMenuShowsMarkAll = canMarkAll
			}
		}
		pauseLabel := "暂停追番"
		if sub.Paused {
			pauseLabel = "恢复追番"
		}
		fileItems := []cascadingMenuItem{
			{
				Key:      "folder",
				Label:    "打开番剧文件夹",
				Disabled: s.exclusiveBusy() || folder == "" || s.OpenFolder == nil,
				Action: func() {
					if s.OpenFolder != nil {
						s.OpenFolder(folder)
					}
				},
			},
			{
				Key:      "downloads",
				Label:    "查看下载任务",
				Disabled: s.exclusiveBusy(),
				Action: func() {
					s.DownloadFilter = downloadsAll
					s.DownloadSearch = anime.Title
					s.DownloadScroll = ui.ScrollState{}
					s.downloadQueueList = ui.ListState{}
					s.enterPage("downloads")
				},
			},
			{
				Key:      "history",
				Label:    "查看下载记录",
				Disabled: s.exclusiveBusy(),
				Action: func() {
					s.enterPage("downloads")
					s.openDownloadHistory(false, false)
				},
			},
		}
		menuItems := []cascadingMenuItem{
			{
				Key:      "view-resources",
				Label:    "查看资源",
				Disabled: s.exclusiveBusy(),
				Action:   func() { s.viewSubscriptionResourcesWithMotion(sub.ID, more.FocusVisible()) },
			},
			{
				Key:      "edit",
				Label:    "修改条件",
				Disabled: s.exclusiveBusy(),
				Action:   func() { s.editSubscriptionWithMotion(sub.ID, more.FocusVisible()) },
			},
			{
				Key:      "pause",
				Label:    pauseLabel,
				Disabled: s.Busy,
				Action:   func() { s.pauseSubscription(sub.ID) },
			},
			{
				Key:      "check",
				Label:    "检查更新",
				Disabled: sub.Paused || s.Busy,
				Action:   func() { s.check(sub.ID) },
			},
			{
				Key:      "files-group",
				Label:    "文件与记录",
				Disabled: s.exclusiveBusy(),
				Submenu:  fileItems,
			},
		}
		if s.libraryMenuShowsMarkAll {
			menuItems = append(menuItems, cascadingMenuItem{
				Key:      "mark-all-watched",
				Label:    watchText.markAllWatched,
				Disabled: s.Busy || !canMarkAll,
				Action:   func() { s.markAllWatched(sub.AnimeID) },
			})
		}
		menuItems = append(menuItems,
			cascadingMenuItem{Key: "sep-cancel", Separator: true},
			cascadingMenuItem{
				Key:      "cancel",
				Label:    "取消追番",
				Disabled: s.Busy,
				Danger:   true,
				Action:   func() { s.openFollowRemoval(sub, removeKey, more.Bounds(), more.FocusVisible()) },
			},
		)
		cascadingMenu(c, "library-menu-popup-"+sub.ID, more, &s.LibraryMenuOpen, s.reducedMotion(c), s.windowResized, menuItems)
	})
}
