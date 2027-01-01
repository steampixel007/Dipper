package main

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/steampixel007/Dipper/internal/source"
)

const browseDetailReturn = "browse-detail"

type browseDetailNavigation struct {
	animeID      string
	returnTarget string
	keyboard     bool
	focusBack    bool
	restoreFocus bool
	checkFocusAt time.Time
}

func (s *State) browseDetailHeroActive() bool {
	if s.browseDetailNav.animeID != "" {
		return true
	}
	if s.Page == "detail" && s.DetailReturn == browseDetailReturn {
		return true
	}
	if s.Page == "episodes" && s.LibraryReturn == browseDetailReturn {
		return true
	}
	return false
}

func (s *State) beginBrowseDetailNav(animeID, target string, keyboard bool) {
	s.browseDetailNav = browseDetailNavigation{
		animeID:      animeID,
		returnTarget: target,
		keyboard:     keyboard,
		focusBack:    true,
	}
}

func (s *State) leaveDetail(keyboard bool) {
	if s.DetailReturn == browseDetailReturn {
		s.browseDetailNav.keyboard = keyboard
	} else if s.DetailReturn == "downloads" {
		s.downloadDetailNav.keyboard = keyboard
	} else if s.DetailReturn == "following" {
		s.followDetailNav.keyboard = keyboard
		s.followDetailNav.fromBrowseHero = false
	}
	s.enterPage(s.detailBackPage())
}

func (s *State) focusDetailBack(back ui.Element) {
	if !back.Valid() {
		return
	}
	if s.DetailReturn == browseDetailReturn && s.browseDetailNav.focusBack {
		s.browseDetailNav.focusBack = false
		back.Focus(ui.FocusOptions{PreventScroll: true})
		return
	}
	if s.DetailReturn == "downloads" && s.downloadDetailNav.focusBack {
		s.downloadDetailNav.focusBack = false
		back.Focus(ui.FocusOptions{PreventScroll: true})
		return
	}
	if s.DetailReturn == "following" && s.followDetailNav.focusBack {
		s.followDetailNav.focusBack = false
		back.Focus(ui.FocusOptions{PreventScroll: true})
	}
}

func (s *State) restoreBrowseDetailFocus(c *ui.Context, target, closeButton ui.Element) {
	nav := &s.browseDetailNav
	if !nav.restoreFocus {
		return
	}
	if target.Valid() || closeButton.Valid() {
		if nav.checkFocusAt.IsZero() {
			// A build pass can repeat before MyGo lays out the returning detail panel.
			nav.checkFocusAt = c.Now().Add(time.Millisecond)
			c.After(time.Millisecond)
		}
		if c.Now().Before(nav.checkFocusAt) {
			return
		}
	}
	nav.restoreFocus = false
	focusEl := closeButton
	if target.Valid() && !target.IsDisabled() && target.InView() {
		focusEl = target
	}
	if focusEl.Valid() {
		focusEl.Focus(ui.FocusOptions{PreventScroll: true})
	}
}

type cachedDetail struct {
	origin string
	detail source.Detail
}

type cachedMetadata struct {
	origin string
	at     time.Time
	detail source.Detail
}

type animeDetailState struct {
	anime   Anime
	groups  []source.Group
	loaded  bool
	loading bool
	failed  bool
	cancel  context.CancelFunc
}

type browseDetail struct {
	animeDetailState
	anchorID      string
	catalogScroll ui.ScrollState
	summaryScroll ui.ScrollState
}

func (s *State) sourceOriginKey() string {
	if s.Source == nil {
		return ""
	}
	return s.Source.Origin()
}

const detailCacheLimit = 64

func (s *State) clearDetailCache() {
	s.detailCache = nil
	s.detailCacheOrder = nil
	s.metadataCache = nil
	s.metadataCacheOrder = nil
	s.historyCache = nil
	s.historyCacheOrder = nil
}

func (s *State) invalidateAnimeCaches(id string) {
	delete(s.detailCache, id)
	if i := slices.Index(s.detailCacheOrder, id); i >= 0 {
		s.detailCacheOrder = append(s.detailCacheOrder[:i], s.detailCacheOrder[i+1:]...)
	}
	s.forgetMetadata(id)
	origin := s.sourceOriginKey()
	for i := len(s.historyCacheOrder) - 1; i >= 0; i-- {
		key := s.historyCacheOrder[i]
		if key.origin == origin && key.animeID == id {
			delete(s.historyCache, key)
			s.historyCacheOrder = append(s.historyCacheOrder[:i], s.historyCacheOrder[i+1:]...)
			s.resetGroupHistoryPreview(key)
		}
	}
}

func (s *State) forgetMetadata(id string) {
	delete(s.metadataCache, id)
	if i := slices.Index(s.metadataCacheOrder, id); i >= 0 {
		s.metadataCacheOrder = append(s.metadataCacheOrder[:i], s.metadataCacheOrder[i+1:]...)
	}
}

func (s *State) cacheMetadata(id, origin string, detail source.Detail) {
	if id == "" || origin != s.sourceOriginKey() {
		return
	}
	if s.metadataCache == nil {
		s.metadataCache = make(map[string]cachedMetadata)
	}
	detail.Groups = slices.Clone(detail.Groups)
	s.metadataCache[id] = cachedMetadata{origin: origin, at: time.Now(), detail: detail}
	if i := slices.Index(s.metadataCacheOrder, id); i >= 0 {
		s.metadataCacheOrder = append(s.metadataCacheOrder[:i], s.metadataCacheOrder[i+1:]...)
	}
	s.metadataCacheOrder = append(s.metadataCacheOrder, id)
	if len(s.metadataCacheOrder) > detailCacheLimit {
		delete(s.metadataCache, s.metadataCacheOrder[0])
		s.metadataCacheOrder = s.metadataCacheOrder[1:]
	}
}

func (s *State) cachedMetadata(id string) (source.Detail, bool) {
	entry, ok := s.metadataCache[id]
	if !ok || entry.origin != s.sourceOriginKey() {
		return source.Detail{}, false
	}
	if time.Since(entry.at) > 30*time.Minute {
		s.forgetMetadata(id)
		return source.Detail{}, false
	}
	if i := slices.Index(s.metadataCacheOrder, id); i >= 0 {
		s.metadataCacheOrder = append(s.metadataCacheOrder[:i], s.metadataCacheOrder[i+1:]...)
		s.metadataCacheOrder = append(s.metadataCacheOrder, id)
	}
	entry.detail.Groups = slices.Clone(entry.detail.Groups)
	return entry.detail, true
}

func fetchDetail(ctx context.Context, client *source.Client, id string, metadata source.Detail, hasMetadata bool) (source.Detail, error) {
	if hasMetadata {
		detail, err := client.DetailWithMetadata(ctx, metadata)
		if err == nil || !errors.Is(err, source.ErrStructure) || ctx.Err() != nil {
			return detail, err
		}
	}
	return client.Detail(ctx, id)
}

func (s *State) touchDetailCache(id string) {
	if idx := slices.Index(s.detailCacheOrder, id); idx >= 0 {
		s.detailCacheOrder = append(s.detailCacheOrder[:idx], s.detailCacheOrder[idx+1:]...)
	}
	s.detailCacheOrder = append(s.detailCacheOrder, id)
}

func (s *State) cacheDetail(id, origin string, detail source.Detail) {
	if id == "" {
		return
	}
	if s.detailCache == nil {
		s.detailCache = map[string]cachedDetail{}
		s.detailCacheOrder = nil
	}
	detail.Groups = slices.Clone(detail.Groups)
	s.detailCache[id] = cachedDetail{origin: origin, detail: detail}
	s.touchDetailCache(id)
	for len(s.detailCache) > detailCacheLimit && len(s.detailCacheOrder) > 0 {
		evict := s.detailCacheOrder[0]
		s.detailCacheOrder = s.detailCacheOrder[1:]
		if evict == id {
			continue
		}
		delete(s.detailCache, evict)
	}
}

func (s *State) cachedDetail(id string) (source.Detail, bool) {
	entry, ok := s.detailCache[id]
	if !ok || entry.origin != s.sourceOriginKey() {
		return source.Detail{}, false
	}
	s.touchDetailCache(id)
	entry.detail.Groups = slices.Clone(entry.detail.Groups)
	return entry.detail, true
}

func (s *State) openBrowseDetail(anime Anime) {
	detail := s.browseDetail
	if detail == nil {
		detail = &browseDetail{anchorID: anime.ID}
		s.browseDetail = detail
	}
	if detail.anime.ID == anime.ID {
		return
	}
	s.browseDetailNav = browseDetailNavigation{}
	if detail.cancel != nil {
		detail.cancel()
		detail.cancel = nil
	}
	if known, ok := s.KnownAnime[anime.ID]; ok {
		anime = mergeAnimeDetails(anime, known)
	}
	detail.anime = anime
	detail.groups = nil
	detail.loaded = false
	detail.loading, detail.failed = false, false
	detail.summaryScroll = ui.ScrollState{}
	if cached, ok := s.cachedDetail(anime.ID); ok {
		detail.anime = mergeAnimeDetails(detail.anime, fromAnime(cached.Anime))
		detail.groups = slices.Clone(cached.Groups)
		detail.loaded = true
		return
	}
	s.loadBrowseSummary(detail)
}

func (s *State) closeBrowseDetail() {
	if s.browseDetail != nil && s.browseDetail.cancel != nil {
		s.browseDetail.cancel()
	}
	s.browseDetail = nil
	s.browseDetailNav = browseDetailNavigation{}
	s.browseMotion.flight = nil
	s.browseMotion.panel = browsePanelImage{}
	s.browseMotion.shown = browseFrame{}
}

func (s *State) resetBrowseScroll() {
	s.CatalogScroll = ui.ScrollState{}
	if s.browseDetail != nil {
		s.browseDetail.catalogScroll = ui.ScrollState{}
		s.browseDetail.anchorID = ""
	}
}

func (s *State) loadBrowseSummary(detail *browseDetail) {
	if detail == nil {
		return
	}
	s.loadAnimeDetail(&detail.animeDetailState, func() bool { return s.browseDetail == detail }, false)
}

func (s *State) loadAnimeDetail(target *animeDetailState, isCurrent func() bool, applyHeader bool) {
	if s.Source == nil || target == nil {
		return
	}
	if target.cancel != nil {
		target.cancel()
		target.cancel = nil
	}
	client, id := s.Source, target.anime.ID
	if target.failed {
		s.forgetMetadata(id)
	}
	origin := client.Origin()
	ctx, cancel := context.WithCancel(s.Ctx)
	metadata, hasMetadata := s.cachedMetadata(id)
	target.cancel = cancel
	target.loading, target.failed = true, false
	go func() {
		result, err := fetchDetail(ctx, client, id, metadata, hasMetadata)
		s.Update(func() {
			if ctx.Err() != nil || !isCurrent() || origin != s.sourceOriginKey() {
				return
			}
			cancel()
			target.cancel = nil
			target.loading = false
			target.failed = err != nil
			if err != nil {
				s.forgetMetadata(id)
				return
			}
			s.applyAnimeDetailResult(target, origin, result, applyHeader)
		})
	}()
}

func (s *State) applyAnimeDetailResult(target *animeDetailState, origin string, result source.Detail, applyHeader bool) {
	id := target.anime.ID
	fetched := fromAnime(result.Anime)
	if applyHeader {
		if fetched.Day < 0 {
			fetched.Day = target.anime.Day
		}
		target.anime = mergeAnimeDetails(fetched, target.anime)
	} else {
		target.anime.Summary = fetched.Summary
		target.anime.BroadcastStart = fetched.BroadcastStart
		target.anime.OfficialURL = fetched.OfficialURL
		target.anime.BangumiURL = fetched.BangumiURL
	}
	target.groups = slices.Clone(result.Groups)
	target.loaded = true
	s.cacheDetail(id, origin, result)
	known, ok := s.KnownAnime[id]
	if !ok {
		known = target.anime
	} else {
		if applyHeader {
			known.Cover = fetched.Cover
			if fetched.Day >= 0 {
				known.Day = fetched.Day
			}
		}
		known.Summary = fetched.Summary
		known.BroadcastStart = fetched.BroadcastStart
		known.OfficialURL = fetched.OfficialURL
		known.BangumiURL = fetched.BangumiURL
	}
	s.setKnownAnime(id, known)
}

func (s *State) animeSubscriptions(id string) []Subscription {
	var subs []Subscription
	for _, sub := range s.Subscriptions {
		if sub.AnimeID == id {
			subs = append(subs, sub)
		}
	}
	return subs
}

func (s *State) isFollowingAnime(id string) bool {
	_, ok := s.subscriptionStatsSnapshot().followedAnime[id]
	return ok
}

func followedGroupsText(subs []Subscription) string {
	names := make([]string, 0, len(subs))
	for _, sub := range subs {
		name := strings.TrimSpace(sub.GroupName)
		if name == "" {
			continue
		}
		if sub.Paused {
			name += "（已暂停）"
		}
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return strings.Join(names, "、")
}

func formatBroadcastStart(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if parsed, err := time.Parse("1/2/2006", raw); err == nil {
		return fmt.Sprintf("%d 年 %d 月 %d 日开播", parsed.Year(), parsed.Month(), parsed.Day())
	}
	return raw + " 开播"
}

func validExternalURL(raw string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u == nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
		return "", false
	}
	return u.String(), true
}

func (s *State) openExternalURL(raw string) {
	if s.OpenURL == nil {
		return
	}
	target, ok := validExternalURL(raw)
	if !ok {
		return
	}
	s.OpenURL(target)
}

func browseDetailWidth(c *ui.Context) float32 {
	width, _ := c.Size()
	panelWidth := 384 + 80*(min(textScale(c), 2)-1)
	if width < sidebarWidth+panelWidth+600 {
		return 0
	}
	return panelWidth
}

func (s *State) browseDetailDialog(c *ui.Context) {
	open, backdropClicked := true, false
	pal := colors(c)
	ui.DialogBase(c.Key("browse-detail-dialog-"+s.browseDetail.anime.ID), &open, func(backdrop, panel ui.Element) {
		width, height := c.Size()
		if s.browseMotion.flight == nil {
			backdrop.Background(pal.scrim)
		}
		panel.Width(min(width-48, 520*max(1, min(textScale(c), 1.5)))).
			Height(min(height-48, 640)).
			Radius(radiusSheet).
			Background(pal.dialogSurface).
			Border(1, pal.outline).
			Shadow(0, 16, 40, 0, pal.popoverShadow).
			Clip()
		s.browsePanelCapture(panel, true)
		if c.Theme().Dark {
			panel.InsetShadow(0, 1, 0, 0, pal.topHighlight)
		}
		s.browseDetailContent(c, s.browseDetail)
		backdropClicked = backdrop.Clicked()
	})
	if !open {
		s.dismissBrowseDetail(c, !backdropClicked)
	}
}

type animeDetailSectionOptions struct {
	keyPrefix               string
	groupStatusNeedsSummary bool
	focusHoverChip          bool
	onRetry                 func()
	onSelectGroup           func(group source.Group, btn ui.Element)
	onGroupButton           func(groupKey string, btn ui.Element)
}

func animeDetailMeta(c *ui.Context, anime Anime, subs []Subscription, showUnknownDay, showFollowedDot bool) {
	pal := colors(c)
	var metaParts []string
	if showUnknownDay || anime.Day >= 0 {
		metaParts = append(metaParts, dayName(anime.Day))
	}
	if start := formatBroadcastStart(anime.BroadcastStart); start != "" {
		metaParts = append(metaParts, start)
	}
	if len(metaParts) > 0 {
		caption(c, strings.Join(metaParts, " · "))
	}
	if len(subs) == 0 {
		return
	}
	if showFollowedDot {
		ui.Row(c).Wrap().AlignItems(ui.Center).Gap(4).Children(func() {
			ui.Box(c).Size(statusDotSize, statusDotSize).Radius(statusDotRadius).Background(pal.accent).Shrink(0)
			ui.Text(c, "已追番").FontSize(textSize(c, textControl)).FontWeight(500).TextColor(pal.accentInk)
		})
	} else {
		ui.Text(c, "已追番").FontSize(textSize(c, textControl)).FontWeight(500).TextColor(pal.accentInk)
	}
	if groupsText := followedGroupsText(subs); groupsText != "" {
		caption(c, "正在追："+groupsText)
	}
}

func (s *State) animeDetailSections(c *ui.Context, detail *animeDetailState, subs []Subscription, opts animeDetailSectionOptions) {
	pal := colors(c)
	anime := detail.anime
	ui.Column(c).Gap(12).Children(func() {
		heading(c, "简介")
		switch {
		case anime.Summary != "":
			ui.Text(c, anime.Summary).FontSize(textSize(c, textBody)).FontWeight(400).LineHeight(1.5).TextColor(pal.ink)
		case detail.loading:
			caption(c, "正在加载简介…")
		case detail.failed:
			caption(c, "简介加载失败")
			compactQuiet(c, "retry-"+opts.keyPrefix+"-summary", "重试", opts.onRetry).AlignSelf(ui.Start)
		default:
			caption(c, "暂无简介")
		}
	})
	showGroupStatus := !opts.groupStatusNeedsSummary || anime.Summary != ""
	switch {
	case detail.loaded:
		ui.Column(c).Gap(12).Children(func() {
			if len(detail.groups) > 0 {
				heading(c, fmt.Sprintf("字幕组（%d）", len(detail.groups)))
				ui.Row(c).Wrap().Gap(8).Children(func() {
					for _, group := range detail.groups {
						g := group
						groupKey := opts.keyPrefix + "-group-" + g.ID
						followedGroup := slices.ContainsFunc(subs, func(sub Subscription) bool { return sub.GroupID == g.ID })
						btn := ui.ButtonBase(c.Key(groupKey)).
							Label("选择字幕组 "+g.Name).
							Tooltip("查看「"+g.Name+"」的资源").
							Padding(4, 12).Radius(radiusSmall).Cursor(ui.CursorPointer).
							FontSize(textSize(c, textMeta)).FontWeight(500).
							Disabled(s.exclusiveBusy())
						if followedGroup {
							btn.Background(pal.accentWash).Border(1, pal.outline).TextColor(pal.accentInk)
						} else {
							btn.Background(pal.surface).Border(1, pal.line).TextColor(pal.ink)
						}
						if btn.Hovered() || (opts.focusHoverChip && btn.FocusVisible()) {
							btn.Background(pal.surfaceHover).BorderColor(pal.hoverLine)
						}
						tactile(btn).Children(func() {
							ui.Text(c, g.Name)
						}).OnClick(func() {
							opts.onSelectGroup(g, btn)
						})
						if opts.onGroupButton != nil {
							opts.onGroupButton(groupKey, btn)
						}
					}
				})
			} else {
				heading(c, "字幕组")
				caption(c, "暂无字幕组发布资源")
			}
		})
	case detail.loading && showGroupStatus:
		ui.Column(c).Gap(12).Children(func() {
			heading(c, "字幕组")
			caption(c, "正在加载字幕组…")
		})
	case detail.failed && showGroupStatus:
		ui.Column(c).Gap(12).Children(func() {
			heading(c, "字幕组")
			caption(c, "字幕组加载失败")
			compactQuiet(c, "retry-"+opts.keyPrefix+"-groups", "重新加载字幕组", opts.onRetry).AlignSelf(ui.Start)
		})
	}
	if anime.BangumiURL != "" || anime.OfficialURL != "" {
		ui.Column(c).Gap(12).Children(func() {
			heading(c, "相关链接")
			ui.Row(c).Wrap().Gap(8).Children(func() {
				if anime.BangumiURL != "" {
					compactSecondary(c, opts.keyPrefix+"-bangumi-link", "Bangumi 番组计划", func() {
						s.openExternalURL(anime.BangumiURL)
					}).Disabled(s.OpenURL == nil)
				}
				if anime.OfficialURL != "" {
					compactSecondary(c, opts.keyPrefix+"-official-link", "官方网站", func() {
						s.openExternalURL(anime.OfficialURL)
					}).Disabled(s.OpenURL == nil)
				}
			})
		})
	}
}

func (s *State) browseDetailContent(c *ui.Context, detail *browseDetail) {
	pal := colors(c)
	anime := detail.anime
	subs := s.animeSubscriptions(anime.ID)
	following := len(subs) > 0
	titleFont := pageTitleFont(c)
	coverTransition, titleTransition := s.browseDetailHeroTransitions(c, anime.ID)
	if s.versionHero.flight != nil {
		coverTransition, titleTransition = ui.ElementTransition{Duration: -1}, ui.ElementTransition{Duration: -1}
	}
	var closeButton, returnTarget ui.Element
	defer func() { s.restoreBrowseDetailFocus(c, returnTarget, closeButton) }()
	ui.Box(c).Fill().MinHeight(0).Clip().Children(func() {
		ui.Column(c).Fill().MinHeight(0).Children(func() {
			ui.Row(c).Padding(16, 16, 0).Justify(ui.End).Children(func() {
				closeButton = iconButton(c, "close-browse-detail", "关闭番剧详情", "close", nil)
				closeButton.OnClick(func() { s.dismissBrowseDetail(c, closeButton.FocusVisible()) })
				if s.browseMotion.focusClose {
					closeButton.Focus(ui.FocusOptions{PreventScroll: true})
					s.browseMotion.focusClose = false
				}
			})
			ui.Box(c).Grow(1).MinHeight(0).Children(func() {
				scroll := ui.Scroll(c.Key("browse-summary-scroll")).TrackScroll(&detail.summaryScroll).Fill().
					Draw(func(_ *ui.Painter, bounds ui.Rect) { s.browseMotion.panelViewport = bounds })
				s.versionHero.viewport = scroll
				scroll.Children(func() {
					ui.Column(c.Key("browse-detail-body-"+anime.ID)).Padding(8, 24, 32).Gap(24).Children(func() {
						ui.Row(c).Gap(16).AlignItems(ui.Start).Children(func() {
							cover := ui.Box(c.Key("browse-detail-cover-"+anime.ID)).Radius(coverRadius).
								Shadow(0, 8, 20, -4, pal.cardShadowHover).
								Draw(func(_ *ui.Painter, bounds ui.Rect) { s.browseMotion.panelCover = bounds }).
								Transition(coverTransition).Children(func() {
								s.featuredCover(c, anime, 72, 100)
							})
							s.trackVersionHero(cover, ui.Element{})
							ui.Column(c).Grow(1).MinWidth(0).Gap(8).Children(func() {
								title := pageTitle(c.Key("browse-detail-title-"+anime.ID), anime.Title).Transition(titleTransition).
									Draw(func(_ *ui.Painter, bounds ui.Rect) {
										s.browseMotion.panelTitle = bounds
										s.browseMotion.panelTitleFont = titleFont
									})
								if s.browseDetailNav.animeID == anime.ID {
									title.ContentTransition(ui.ContentTransition{Morph: true})
								}
								s.trackVersionHero(ui.Element{}, title)
								animeDetailMeta(c, anime, subs, true, false)
							})
						})
						s.animeDetailSections(c, &detail.animeDetailState, subs, animeDetailSectionOptions{
							keyPrefix:               "browse",
							groupStatusNeedsSummary: true,
							onRetry:                 func() { s.loadBrowseSummary(detail) },
							onSelectGroup: func(group source.Group, btn ui.Element) {
								keyboard := btn.FocusVisible()
								s.openAnimeGroup(anime.ID, group.ID, browseDetailReturn)
								s.beginBrowseDetailNav(anime.ID, "browse-group-"+group.ID, keyboard)
							},
							onGroupButton: func(groupKey string, btn ui.Element) {
								if s.browseDetailNav.animeID == anime.ID && s.browseDetailNav.returnTarget == groupKey {
									returnTarget = btn
								}
							},
						})
					})
				})
				bottomScrollEdge(c, pal.dialogSurface)
			})
			ui.Divider(c).Background(pal.line)
			renderFooterActions := func(grow bool) {
				sizeBtn := func(btn ui.Element) ui.Element {
					if grow {
						return btn.Grow(1)
					}
					return btn.FillWidth()
				}
				if following {
					var libBtn, actionBtn ui.Element
					libBtn = sizeBtn(primary(c, "browse-detail-library", "进入剧集库", func() {
						keyboard := libBtn.FocusVisible()
						s.openLibraryFrom(subs[0].ID, browseDetailReturn)
						if s.Page == "episodes" {
							s.beginBrowseDetailNav(anime.ID, "browse-detail-library", keyboard)
						}
					}))
					actionBtn = sizeBtn(secondary(c, "browse-detail-action", "查看资源", func() {
						keyboard := actionBtn.FocusVisible()
						s.openFollowedResources(anime.ID, browseDetailReturn)
						s.beginBrowseDetailNav(anime.ID, "browse-detail-action", keyboard)
					}))
					if s.browseDetailNav.animeID == anime.ID {
						switch s.browseDetailNav.returnTarget {
						case "browse-detail-library":
							returnTarget = libBtn
						case "browse-detail-action":
							returnTarget = actionBtn
						}
					}
					return
				}
				var actionBtn ui.Element
				actionBtn = sizeBtn(primary(c, "browse-detail-action", "选择观看版本", func() {
					keyboard := actionBtn.FocusVisible()
					s.openFollowedResources(anime.ID, browseDetailReturn)
					s.beginBrowseDetailNav(anime.ID, "browse-detail-action", keyboard)
				}))
				if s.browseDetailNav.animeID == anime.ID && s.browseDetailNav.returnTarget == "browse-detail-action" {
					returnTarget = actionBtn
				}
			}
			if following && textScale(c) > 1.5 {
				ui.Row(c).Padding(12, 24, 16).Wrap().Gap(8).Background(pal.dialogSurface).Children(func() {
					renderFooterActions(true)
				})
			} else {
				ui.Column(c).Padding(20, 24, 24).Gap(12).Background(pal.dialogSurface).Children(func() {
					renderFooterActions(false)
				})
			}
		})
	})
}
