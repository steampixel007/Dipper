package main

import (
	"cmp"
	_ "embed"
	"fmt"
	"math"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/plugins/loading"
	"github.com/egoist/mygo/ui"
	"github.com/steampixel007/Dipper/internal/core"
)

// The cover fallback mark is a copy of build/icon/dipper.svg; regenerate the
// PNG copies with build/icon/gen.go (see docs/development.md) and keep them in step.
//
//go:embed assets/dipper.svg
var brandSVG []byte

//go:embed assets/dipper-icon.png
var brandIconPNG []byte

//go:embed assets/dipper-tray.png
var brandTrayPNG []byte

//go:embed assets/dipper-tray-dark.png
var brandTrayDarkPNG []byte

var (
	coversMu sync.Mutex
	covers   = map[string]*ui.Bitmap{}
)

var (
	loadImagesOnce sync.Once
	brandLogo      *ui.SVG
	brandApp       *ui.Bitmap
)

func loadImages() {
	loadImagesOnce.Do(func() {
		loadFonts()
		loadIcons()
		brandLogo = ui.MustParseSVG(brandSVG)
		var err error
		if brandApp, err = ui.DecodeBitmap(brandIconPNG); err != nil {
			panic("decode app icon: " + err.Error())
		}
	})
}

func quiet(c *ui.Context, key, label string, action func()) ui.Element {
	pal := colors(c)
	b := ui.ButtonBase(c.Key(key)).
		MinHeight(buttonHeight(c)).
		Padding(controlPaddingY, controlPaddingX).
		Radius(radiusControl).
		Gap(controlGap).
		AlignItems(ui.Center).
		FontSize(textSize(c, textControl)).
		FontWeight(500).
		TextColor(pal.ink).
		Cursor(ui.CursorPointer)
	if b.Hovered() {
		b.Background(pal.chrome)
	}
	return tactile(b).Children(func() { ui.Text(c, label) }).OnClick(action)
}

func compactQuiet(c *ui.Context, key, label string, action func()) ui.Element {
	button, _ := compactQuietLabel(c, key, label, action)
	return button
}

func compactQuietLabel(c *ui.Context, key, label string, action func()) (ui.Element, ui.Element) {
	pal := colors(c)
	b := ui.ButtonBase(c.Key(key)).
		Padding(compactPaddingY, compactPaddingX).
		Radius(radiusSmall).
		Gap(controlGap).
		AlignItems(ui.Center).
		FontSize(textSize(c, textControl)).
		FontWeight(500).
		TextColor(pal.ink).
		Cursor(ui.CursorPointer)
	if b.Hovered() {
		b.Background(pal.chrome)
	}
	var text ui.Element
	return tactile(b).Children(func() { text = ui.Text(c, label) }).OnClick(action), text
}

func (s *State) disclosureToggle(c *ui.Context, key, text, accessLabel string, open, leadingRightArrow bool, textColor ui.Color, action func()) ui.Element {
	pal := colors(c)
	b := ui.ButtonBase(c.Key(key)).
		Label(accessLabel).
		Expanded(open).
		Padding(compactPaddingY, compactPaddingX).
		Radius(radiusSmall).
		Gap(8).
		AlignItems(ui.Center).
		FontSize(textSize(c, textControl)).
		FontWeight(500).
		TextColor(textColor).
		Cursor(ui.CursorPointer)
	if b.Hovered() {
		b.Background(pal.chrome)
	}
	drawChevron := func() {
		chev := ui.Box(c.Key("chevron")).Size(chevronBoxSize, chevronBoxSize).Shrink(0).AccessHidden(true).Draw(func(p *ui.Painter, r ui.Rect) {
			var path ui.Path
			if leadingRightArrow {
				path.MoveTo(r.X+r.W*0.3, r.Y+r.H*0.1).LineTo(r.X+r.W*0.7, r.Y+r.H*0.5).LineTo(r.X+r.W*0.3, r.Y+r.H*0.9)
			} else {
				path.MoveTo(r.X+r.W*0.1, r.Y+r.H*0.3).LineTo(r.X+r.W*0.5, r.Y+r.H*0.7).LineTo(r.X+r.W*0.9, r.Y+r.H*0.3)
			}
			p.StrokePath(&path, 1.5, textColor)
		})
		targetAngle := float32(180)
		if leadingRightArrow {
			targetAngle = 90
		}
		if !s.windowResized && !s.reducedMotion(c) {
			pose := ui.Pose{}
			if open {
				pose.Rotate = targetAngle
			}
			chev.AnimatePose(pose, tactileMotion)
		} else if open {
			chev.Rotate(targetAngle)
		}
	}
	return tactile(b).Children(func() {
		if leadingRightArrow {
			drawChevron()
			ui.Text(c, text).SingleLine()
		} else {
			ui.Text(c, text).SingleLine()
			drawChevron()
		}
	}).OnClick(action)
}

func secondary(c *ui.Context, key, label string, action func()) ui.Element {
	return compactSecondary(c, key, label, action).
		MinHeight(buttonHeight(c)).Radius(radiusControl).Padding(controlPaddingY, controlPaddingX)
}

func rowAction(c *ui.Context, key, label string, action func()) ui.Element {
	return compactSecondary(c, key, label, action).
		MinHeight(rowActionHeight(c)).MinWidth(88).Radius(radiusControl).Shrink(0)
}

func destructive(c *ui.Context, key, label string, action func()) ui.Element {
	return secondary(c, key, label, action).TextColor(colors(c).errorInk)
}

func compactSecondary(c *ui.Context, key, label string, action func()) ui.Element {
	pal := colors(c)
	b := tactile(ui.Button(c.Key(key), label)).
		Radius(radiusSmall).
		Padding(compactPaddingY, compactPaddingX).
		Gap(controlGap).
		FontSize(textSize(c, textControl)).
		FontWeight(500).
		Background(pal.surface).
		Border(1, pal.controlBorder).
		TextColor(pal.ink).
		OnClick(action)
	applyControlShadow(c, b)
	if b.Hovered() {
		b.Background(pal.surfaceHover).BorderColor(pal.controlBorderHover)
	}
	return b
}

func primaryControl(c *ui.Context, key string) ui.Element {
	return tactile(ui.PrimaryButton(c.Key(key), "")).
		MinHeight(buttonHeight(c)).
		Radius(radiusControl).
		Padding(controlPaddingY, controlPaddingX).
		Gap(controlGap).
		Center().
		FontSize(textSize(c, textControl)).
		FontWeight(500)
}

func primary(c *ui.Context, key, label string, action func()) ui.Element {
	return primaryControl(c, key).Children(func() {
		ui.Text(c, label).SingleLine()
	}).OnClick(action)
}

func (s *State) backButton(c *ui.Context, key, label string, escape bool, leave func(bool)) ui.Element {
	pal := colors(c)
	back := ui.ButtonBase(c.Key(key)).Label(label).
		MinHeight(buttonHeight(c)).Padding(8, 12, 8, 4).Gap(controlGap).AlignItems(ui.Center).Radius(radiusSmall).
		FontSize(textSize(c, textControl)).FontWeight(500).TextColor(pal.muted).Cursor(ui.CursorPointer)
	s.applyBackKeyShortcuts(back, escape)
	if back.Hovered() || back.FocusVisible() {
		back.Background(pal.chrome).TextColor(pal.ink)
	}
	return tactile(back).Children(func() {
		icon(c, "back")
		ui.Text(c, label)
	}).OnClick(func() { leave(back.FocusVisible()) })
}

func (s *State) detailBackButton(c *ui.Context) ui.Element {
	label := "返回番剧列表"
	switch s.DetailReturn {
	case "following":
		label = "返回我的追番"
	case "downloads":
		label = "返回下载"
	case "settings":
		label = "返回设置"
	case browseDetailReturn:
		label = "返回番剧详情"
	}
	back := s.backButton(c, "back-browse", label, false, s.leaveDetail)
	s.focusDetailBack(back)
	return back
}

func iconButton(c *ui.Context, key, label, name string, action func()) ui.Element {
	pal := colors(c)
	b := ui.ButtonBase(c.Key(key)).
		Label(label).Tooltip(label).
		Size(iconButtonSize, iconButtonSize).Shrink(0).Center().
		Radius(radiusControl).
		TextColor(pal.ink).
		Cursor(ui.CursorPointer)
	if b.Hovered() {
		b.Background(pal.chrome)
	}
	return tactile(b).Children(func() { icon(c, name) }).OnClick(action)
}

func windowControl(c *ui.Context, key, label, name string, danger bool, action func()) ui.Element {
	pal := colors(c)
	b := ui.ButtonBase(c.Key(key)).Label(label).Tooltip(label).Size(48, 36).Shrink(0).Center().Cursor(ui.CursorPointer).TextColor(pal.ink).Transition(hoverTransition)
	if b.Hovered() {
		b.Background(pal.chrome)
		if danger {
			b.Background(pal.windowCloseHoverBg).TextColor(pal.windowCloseHoverInk)
		}
	}
	return b.Children(func() { icon(c, name) }).OnClick(action)
}
func posterGlassPill(c *ui.Context, text string, dotColor ui.Color, showDot bool) ui.Element {
	pal := colors(c)
	return ui.Row(c).Gap(4).AlignItems(ui.Center).Padding(4, 8).Radius(posterOverlayRadius).
		Material(glass.Glass{Style: glass.Clear, Tint: pal.glassBg}).
		Border(1, pal.glassBorder).Children(func() {
		if showDot {
			ui.Box(c).Size(statusDotSize, statusDotSize).Radius(statusDotRadius).Background(dotColor).Shrink(0)
		}
		tabular(ui.Text(c, text)).FontSize(textSize(c, textMeta)).FontWeight(500).TextColor(pal.glassInk)
	})
}

type pillSizeKey struct {
	text       string
	fontFamily string
	fontSize   float32
	showDot    bool
}

type pillSizeValue struct {
	w, h float32
}

var (
	pillSizeCacheMu sync.RWMutex
	pillSizeCache   = make(map[pillSizeKey]pillSizeValue, 64)
)

func posterGlassPillSize(c *ui.Context, text string, showDot bool) (float32, float32) {
	key := pillSizeKey{
		text:       text,
		fontFamily: c.Theme().Font,
		fontSize:   textSize(c, textMeta),
		showDot:    showDot,
	}
	pillSizeCacheMu.RLock()
	cached, ok := pillSizeCache[key]
	pillSizeCacheMu.RUnlock()
	if ok {
		return cached.w, cached.h
	}
	font := ui.Font{Family: key.fontFamily, Size: key.fontSize, Weight: 500, Features: "tnum"}
	w, h := ui.ShapeText(text, font, 0).Size()
	width := float32(math.Ceil(float64(w))) + 18 // 8*2 horizontal padding + 1*2 border
	if showDot {
		width += 8 // 4 DIP dot + 4 DIP gap
	}
	height := float32(math.Ceil(float64(h))) + 10 // 4*2 vertical padding + 1*2 border
	pillSizeCacheMu.Lock()
	if len(pillSizeCache) >= 512 {
		clear(pillSizeCache)
	}
	pillSizeCache[key] = pillSizeValue{w: width, h: height}
	pillSizeCacheMu.Unlock()
	return width, height
}

func posterPillsFitRow(posterWidth, leftW, rightW float32) bool {
	return posterWidth > 0 && leftW+rightW+posterOverlayInset*3 <= posterWidth
}

func (s *State) hasMoreBelow(scroll ui.ScrollState) bool {
	return scroll.MaxY > 1 && scroll.Y < scroll.MaxY-1
}

func ambientCoverBackdrop(c *ui.Context, a Anime, height float32) {
	if !c.Theme().Dark {
		return
	}
	bitmap := cachedCover(coverURL(a.Cover))
	if bitmap == nil {
		return
	}
	const opacity float32 = 0.12
	black := ui.RGB(0, 0, 0)
	ui.Box(c.Key("ambient-" + a.ID)).Absolute().Top(0).Left(0).Right(0).Height(height).
		ZIndex(-1).IgnoreInput(true).AccessHidden(true).Clip().Cache().
		MaskLinearGradient(ui.LinearGradient{
			Angle: 180,
			Stops: []ui.GradientStop{
				{Color: black, At: 0},
				{Color: black.Alpha(0.55), At: 0.45},
				{Color: ui.Transparent, At: 1},
			},
		}).Children(func() {
		ui.Image(c.Key("ambient-img-"+a.ID), bitmap).Fill().Fit(ui.Cover).Blur(32).Cache().Opacity(opacity).IgnoreInput(true).AccessHidden(true)
	})
}

func pageTitleFont(c *ui.Context) ui.Font {
	return ui.Font{Family: c.Theme().Font, Size: textSize(c, textTitle), Weight: 700, LineHeight: 1.3}
}

func pageTitle(c *ui.Context, text string) ui.Element {
	font := pageTitleFont(c)
	return ui.Text(c, text).FontSize(font.Size).FontWeight(font.Weight).LineHeight(font.LineHeight).TextColor(colors(c).ink)
}

func heading(c *ui.Context, text string) ui.Element {
	return ui.Text(c, text).FontSize(textSize(c, textSection)).FontWeight(600).LineHeight(1.35).TextColor(colors(c).ink)
}

func caption(c *ui.Context, text string) ui.Element {
	return ui.Text(c, text).FontSize(textSize(c, textMeta)).FontWeight(400).LineHeight(1.5).TextColor(colors(c).muted)
}

func statusPill(c *ui.Context, text string, col, bg ui.Color) ui.Element {
	return ui.Text(c, text).FontSize(textSize(c, textControl)).FontWeight(500).TextColor(col).Background(bg).Radius(radiusSmall).Padding(4, 8)
}

func (s *State) featuredCover(c *ui.Context, a Anime, w, h float32) ui.Element {
	key := coverURL(a.Cover)
	if key != "" {
		s.coverLoader.featured = append(s.coverLoader.featured, key)
	}
	return drawCover(c, cachedCover(key), key != "", coverCanLoad(s.coverLoader.stages[key]), w, h, coverRadius)
}

func (s *State) listCover(c *ui.Context, row ui.Element, a Anime, w, h, radius float32) ui.Element {
	key := coverURL(a.Cover)
	visible := row.InView()
	if key != "" && visible {
		s.coverLoader.visible = append(s.coverLoader.visible, key)
	} else if key != "" && row.InViewMargin(coverLookbehind, 0, coverLookahead, 0) {
		s.coverLoader.nearby = append(s.coverLoader.nearby, key)
	}
	showLoading := (visible || s.Source == nil) && coverCanLoad(s.coverLoader.stages[key])
	return drawCover(c, cachedCover(key), key != "", showLoading, w, h, radius)
}

func (s *State) posterCover(c *ui.Context, tile ui.Element, a Anime, width float32) ui.Element {
	key := coverURL(a.Cover)
	visible := tile.InView()
	if key != "" && visible {
		s.coverLoader.visible = append(s.coverLoader.visible, key)
	} else if key != "" && tile.InViewMargin(coverLookbehind, 0, coverLookahead, 0) {
		s.coverLoader.nearby = append(s.coverLoader.nearby, key)
	}
	height := width * 1.36
	bitmap := cachedCover(key)
	if ratio := s.coverLoader.ratios[key]; ratio > 0 {
		height = width * ratio
	} else if bitmap != nil {
		imageWidth, imageHeight := bitmap.Size()
		if imageWidth > 0 && imageHeight > 0 {
			height = width * float32(imageHeight) / float32(imageWidth)
		}
	}
	showLoading := (visible || s.Source == nil) && coverCanLoad(s.coverLoader.stages[key])
	return drawCover(c, bitmap, key != "", showLoading, width, height, coverRadius)
}

func coverCanLoad(stage coverStage) bool {
	return stage != coverMiss && stage != coverFailed
}

func drawCover(c *ui.Context, b *ui.Bitmap, hasURL, showLoading bool, w, h, radius float32) ui.Element {
	pal := colors(c)
	if b != nil {
		return ui.Image(c, b).Size(w, h).Fit(ui.Contain).Background(pal.sunken).Radius(radius)
	} else if hasURL {
		return ui.Box(c).Size(w, h).Radius(radius).Clip().Background(pal.sunken).Center().Children(func() {
			if showLoading {
				loading.Blocks(c, loading.Options{Size: 24, Color: pal.muted}).Label("正在加载封面")
			}
		})
	} else {
		size := min(w, h) * 0.54
		return ui.Box(c).Size(w, h).Radius(radius).Clip().Background(pal.sunken).Center().Children(func() {
			ui.Image(c, brandLogo).Size(size, size)
		})
	}
}

func (s *State) view(c *ui.Context) {
	if s.Page == "detail" && s.downloadLookup.byHash == nil {
		s.downloadLookup = indexDownloads(s.Downloads)
		defer func() { s.downloadLookup = downloadLookup{} }()
	}
	s.viewFrame++
	s.lastReducedMotion = s.reducedMotion(c)
	s.filesPanelMotion.returnTo = ui.Rect{}
	s.removePanelMotion.returnTo = ui.Rect{}
	loader := &s.coverLoader
	loader.featured, loader.visible, loader.nearby = loader.featured[:0], loader.visible[:0], loader.nearby[:0]
	defer s.syncCovers()
	winW, winH := c.Size()
	s.windowResized = s.lastWindowW > 0 && (winW != s.lastWindowW || winH != s.lastWindowH)
	if s.Page != "downloads" || s.DownloadHistory {
		s.downloadListMotion = downloadListMotion{}
	}
	s.lastWindowW, s.lastWindowH = winW, winH
	installTheme(c, s.darkAppearance(c.Theme().Dark))
	if s.reducedMotion(c) || s.windowResized {
		c.DisableAnimations()
	}
	s.prepareVersionHero(c)
	s.prepareBrowseMotion(c)
	s.prepareLibraryCoverMotion(c)
	s.prepareGridMotions(c)
	s.prepareResourceTitle(c)
	if s.Page != "detail" || !s.ViewResources {
		s.resourceSuggestionMotion = resourceSuggestionMotion{}
	}
	s.prepareDownloadDetailTitle(c)
	pal := colors(c)
	watch, unwatchedTotal := s.watchSummariesWithTotal()
	ui.Overlay(c, func() {})
	ui.Row(c).Fill().Gap(0).Background(pal.canvas).Children(func() {
		sidebar := s.sidebar(c, unwatchedTotal)
		s.prepareSettingsTitle(c)
		if s.Page == "following" && textScale(c) > 1 {
			end := topbarPageCollapseEnd
			if s.FollowScroll.MaxY > topbarPageCollapseStart {
				end = min(end, s.FollowScroll.MaxY)
			}
			s.followingTitle.prepare(c, s.FollowScroll.Y, end, s.reducedMotion(c), s.windowResized)
		} else {
			s.followingTitle = scrollTitleMotion{}
		}
		ui.Column(c).Grow(1).FillHeight().MinWidth(0).Children(func() {
			s.topbar(c)
			if s.SaveError != "" {
				banner := ui.Box(c.Key("save-error-banner")).FillWidth().
					Background(pal.errorWash).Padding(12, pageInsetX(c)).
					Transition(s.collapseShiftTransition(c)).
					Children(func() {
						ui.Text(c, s.SaveError).FontSize(textSize(c, textMeta)).TextColor(pal.errorInk).LineHeight(1.5)
					})
				s.applyReducedReveal(c, "save-error-banner", banner)
			} else {
				s.clearReducedReveal("save-error-banner")
			}
			s.softwareNotice(c)
			pageHost := ui.Box(c.Key("page-host")).Grow(1).MinHeight(0).FillWidth().Transition(s.panelPositionTransition(c))
			if !s.windowResized && !s.reducedMotion(c) && s.pageNavDir != 0 {
				pageHost.ChildExit(ui.Motion{Y: -12 * float32(s.pageNavDir)})
			}
			pageHost.Children(func() {
				transition := pageTransition
				if s.windowResized || s.reducedMotion(c) {
					transition = ui.ElementTransition{Duration: -1}
				} else if s.libraryPoster.id != "" || s.browseDetailHeroActive() || s.downloadDetailNav.animeID != "" || s.followDetailNav.subID != "" || (s.Page == "detail" && s.DetailReturn == "downloads") {
					transition.Enter = &ui.Motion{}
				} else if s.pageNavDir != 0 {
					transition = directionalPageTransition(float32(s.pageNavDir), s.sidebarKeyboard)
				}
				page := ui.Column(c.Key("page-" + s.Page)).Fill().Transition(transition)
				s.applyReducedPageFade(c, page)
				page.Children(func() {
					switch s.Page {
					case "detail":
						s.detail(c)
					case "following":
						s.following(c, sidebar, watch, unwatchedTotal)
					case "episodes":
						s.library(c)
					case "downloads":
						s.downloads(c, sidebar)
					case "settings":
						s.settings(c)
					default:
						s.browse(c)
					}
				})
				ui.Box(c).Absolute().Top(0).Left(0).Right(0).Height(16).IgnoreInput(true).AccessHidden(true).Material(glass.ScrollEdge{Background: pal.canvas})
			})
		})
	})
	if s.Page == "browse" && s.browseDetail != nil {
		if browseDetailWidth(c) == 0 {
			s.browseDetailDialog(c)
		} else if !s.GlobalSearchOpen {
			c.OnShortcut(0, ui.KeyEscape, func() { s.dismissBrowseDetail(c, true) })
		}
	}
	s.paintGridMotions(c)
	s.paintBrowseMotion(c)
	s.paintLibraryCoverMotion(c, watch)
	s.settingsTitle.paint(c, "settings-title-motion", settingsTitle)
	s.followingTitle.paint(c, "following-title-motion", followingTitle)
	if s.groupListMotion.frame != s.viewFrame {
		s.groupListMotion = downloadListMotion{}
	}
	if s.resourceListMotion.frame != s.viewFrame {
		s.resourceListMotion = downloadListMotion{}
	}
	if s.setupEpisodeMotion.frame != s.viewFrame {
		s.setupEpisodeMotion = downloadListMotion{}
	}
	if s.setupVersionMotion.frame != s.viewFrame {
		s.setupVersionMotion = downloadListMotion{}
	}
	if s.resourceListMotion.frame != s.viewFrame && s.setupEpisodeMotion.frame != s.viewFrame {
		s.resourceListAnimeID, s.resourceEpisodeAnchor, s.resourceFilterFocus = "", "", ""
		s.resourceRows = resourceRowWindow{}
	}
	s.paintResourceTitle(c)
	s.paintVersionHero(c)
	s.paintDownloadHistoryTitle(c)
	s.paintDownloadDetailTitle(c)
	if !s.reducedMotion(c) {
		s.wordMenu, s.wordMenuAnchor = rowMenuMotionState{}, ""
	} else if s.wordMenuAnchor != "" && (!s.WordOpen || s.wordMenuFrame != s.viewFrame) {
		s.wordMenu.fadeOut(c, "word-popup-"+s.wordMenuAnchor, s.windowResized)
		if s.wordMenu.snapshot.bitmap == nil {
			s.wordMenuAnchor = ""
		}
	}
	s.removeDialog(c)
	s.helpDialog(c)
	s.closeDialog(c)
	s.filesDialog(c)
	s.trackerDialog(c)
	s.softwareUpdateDialog(c)
	s.globalSearchDialog(c)
	s.toastViewport(c)
	primaryMod := s.primaryShortcutMod()
	if s.Page == "detail" && !s.Help && !s.ClosePrompt && !s.GlobalSearchOpen {
		c.OnShortcut(primaryMod, ui.KeyZ, func() {
			s.resourceFilterKeyboard = true
			s.undoFilter()
		})
		if !s.isDarwin() {
			c.OnShortcut(ui.Ctrl, ui.KeyY, func() {
				s.resourceFilterKeyboard = true
				s.redoFilter()
			})
		}
		c.OnShortcut(primaryMod|ui.Shift, ui.KeyZ, func() {
			s.resourceFilterKeyboard = true
			s.redoFilter()
		})
		if s.Suggestions && !s.WordOpen {
			c.OnShortcut(0, ui.KeyEscape, func() { s.Suggestions = false })
		}
	}
	noModal := !s.Help && !s.ClosePrompt && !s.RemovePrompt && !s.FilesOpen && !s.trackerManagerOpen && !s.SoftwareUpdate.Dialog && !s.GlobalSearchOpen
	if noModal {
		c.OnShortcut(primaryMod, ui.KeyK, func() {
			s.openGlobalSearch("", ui.Rect{}, "sidebar-global-search", true, false)
		})
		if s.Page == "browse" || s.Page == "following" || (s.Page == "downloads" && !s.DownloadHistory) {
			c.OnShortcut(primaryMod, ui.KeyF, func() { s.focusSearch = true })
			if !c.FocusTakesText() {
				c.OnShortcut(0, ui.KeySlash, func() { s.focusSearch = true })
			}
		}
		if s.Page == "detail" || s.Page == "episodes" || (s.Page == "downloads" && s.DownloadHistory) {
			changingGroup := s.Page == "detail" && s.ChoosingGroup && s.hasGroup()
			goBack := func() {
				if changingGroup {
					s.closeDetailGroupPicker(true)
					return
				}
				switch s.Page {
				case "detail":
					s.leaveDetail(true)
				case "episodes":
					s.leaveLibrary(true)
				case "downloads":
					if s.DownloadHistory {
						s.closeDownloadHistory(true)
					}
				}
			}
			backMod, backKey := s.backShortcut()
			c.OnShortcut(backMod, backKey, goBack)
			if changingGroup || (s.Page == "episodes" && !s.LibraryMenuOpen) || (s.Page == "downloads" && s.DownloadHistory) {
				c.OnShortcut(0, ui.KeyEscape, goBack)
			}
		}
	}
}

func (s *State) isDarwin() bool {
	if s != nil && s.Platform != "" {
		return s.Platform == "darwin"
	}
	return runtime.GOOS == "darwin"
}

func (s *State) primaryShortcutMod() ui.Modifiers {
	if s.isDarwin() {
		return ui.Super
	}
	return ui.Ctrl
}

func (s *State) backShortcut() (ui.Modifiers, ui.Key) {
	if s.isDarwin() {
		return ui.Super, ui.KeyBracketLeft
	}
	return ui.Alt, ui.KeyLeft
}

func (s *State) globalSearchShortcutLabel() string {
	if s.isDarwin() {
		return "⌘K"
	}
	return "Ctrl+K"
}

func (s *State) undoShortcutLabel() string {
	if s.isDarwin() {
		return "⌘Z"
	}
	return "Ctrl+Z"
}

func (s *State) redoShortcutLabel() string {
	if s.isDarwin() {
		return "⇧⌘Z"
	}
	return "Ctrl+Y"
}

func (s *State) applyBackKeyShortcuts(el ui.Element, allowEscape bool) {
	mod, key := s.backShortcut()
	el.KeyShortcuts(mod, key)
	if allowEscape {
		el.KeyShortcuts(0, ui.KeyEscape)
	}
}

func (s *State) detailBackPage() string {
	switch s.DetailReturn {
	case "following", "downloads", "settings", "browse":
		return s.DetailReturn
	default:
		return "browse"
	}
}

func (s *State) libraryBackPage() string {
	switch s.LibraryReturn {
	case "browse", "downloads", "settings":
		return s.LibraryReturn
	case browseDetailReturn:
		return "browse"
	default:
		return "following"
	}
}

func (s *State) sidebar(c *ui.Context, unwatchedTotal int) ui.Element {
	_, height := c.Size()
	pal := colors(c)
	selected := s.Page
	switch selected {
	case "detail":
		switch {
		case s.DetailReturn == "following":
			selected = "following"
		case s.DetailReturn == "downloads":
			selected = "downloads"
		case s.DetailReturn == "settings":
			selected = "settings"
		case s.ViewResources && s.DetailReturn != browseDetailReturn:
			selected = "following"
		default:
			selected = "browse"
		}
	case "episodes":
		selected = s.libraryBackPage()
	}
	active := selected
	navigate := func(page string, keyboard bool) {
		s.enterPage(page)
		s.sidebarKeyboard = keyboard
	}
	var navItems []ui.Element
	var activeNav ui.Element
	navItem := func(id, label string) ui.Element {
		item := ui.SidebarItem(c, id, icons[id], label).Label(label).MinHeight(44).Radius(radiusControl).FontSize(textSize(c, textControl)).FontWeight(500)
		navItems = append(navItems, item)
		if id == active {
			activeNav = item
			item.Background(ui.Transparent).TextColor(pal.accentInk).OnClick(func() { navigate(id, false) })
			if s.undoDismissFocus {
				s.undoDismissFocus = false
				item.Focus(ui.FocusOptions{PreventScroll: true})
			}
		} else {
			item.TextColor(pal.ink)
		}
		return item
	}
	theme := *c.Theme()
	theme.SurfacePressed = pal.accentWash
	theme.Accent = pal.accent
	theme.AccentText = pal.accentInk
	sidebar := ui.Themed(c, &theme).Width(sidebarWidth).FillHeight().Shrink(0)
	var tree ui.Element
	sidebar.Children(func() {
		tree = ui.Sidebar(c.Key("sidebar-scroll"), &selected, func() {
			rail := ui.Column(c.Key("sidebar-rail")).MinHeight(height).Padding(24, 16).Gap(4)
			rail.Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(12).Padding(0, 4, 20).Children(func() {
					ui.Image(c, brandApp).Size(40, 40)
					ui.Text(c, "Dipper").FontSize(textSize(c, textSection)).FontWeight(600).TextColor(pal.ink).LineHeight(1.35).Grow(1).MinWidth(0)
				})
				searchShortcut := s.globalSearchShortcutLabel()
				var searchBtn ui.Element
				searchBtn = ui.ButtonBase(c.Key("sidebar-global-search")).
					Label("全站搜索").Tooltip("全站搜索番剧 ("+searchShortcut+")").
					KeyShortcuts(s.primaryShortcutMod(), ui.KeyK).
					FillWidth().MinHeight(buttonHeight(c)).Padding(8, 12).Margin(0, 0, 12, 0).Gap(8).
					AlignItems(ui.Center).Radius(radiusControl).Cursor(ui.CursorPointer).
					Background(pal.surface).Border(1, pal.controlBorder).TextColor(pal.muted)
				applyControlShadow(c, searchBtn)
				if searchBtn.Hovered() || searchBtn.FocusVisible() {
					searchBtn.Background(pal.surfaceHover).BorderColor(pal.controlBorderHover).TextColor(pal.ink)
				}
				tactile(searchBtn).Children(func() {
					icon(c, "search")
					ui.Text(c, "全站搜索").FontSize(textSize(c, textControl)).FontWeight(500).Grow(1).MinWidth(0)
					if textScale(c) <= 1.1 {
						mono(ui.Text(c, searchShortcut)).SingleLine().FontSize(textSize(c, textMeta)).FontWeight(500).TextColor(pal.subtle).Shrink(0)
					}
				}).OnClick(func() {
					s.openGlobalSearch("", searchBtn.Bounds(), "sidebar-global-search", searchBtn.FocusVisible(), false)
				})
				s.restoreModalDialogFocus(&s.globalSearchDialogNav, s.GlobalSearchOpen, "sidebar-global-search", searchBtn)
				navItem("browse", "浏览番剧")
				following := navItem("following", "我的追番")
				subStats := s.subscriptionStatsSnapshot()
				sidebarFollowingCount(c, following, len(s.Subscriptions), subStats.failedChecks, unwatchedTotal)
				downloads := navItem("downloads", "下载")
				dlStats := s.downloadStatsSnapshot()
				sidebarCount(c, downloads, dlStats.queuedCount, dlStats.failedCount)
				ui.Spacer(c)
				navItem("settings", "设置")
				var helpBtn ui.Element
				helpBtn = ui.ButtonBase(c.Key("help")).Label("追番小指南").FillWidth().MinHeight(44).Padding(8, 12, 8, 4).Gap(8).AlignItems(ui.Center).Radius(radiusControl).Cursor(ui.CursorPointer).TextColor(pal.muted).Children(func() {
					icon(c, "help")
					ui.Text(c, "追番小指南").FontSize(textSize(c, textControl)).FontWeight(500).Grow(1).MinWidth(0)
				}).OnClick(func() {
					s.beginModalDialog(&s.helpDialogNav, "help", helpBtn.Bounds(), helpBtn.FocusVisible())
					s.Help = true
				})
				if helpBtn.Hovered() {
					helpBtn.Background(pal.line).TextColor(pal.ink)
				}
				tactile(helpBtn)
				s.restoreModalDialogFocus(&s.helpDialogNav, s.Help, "help", helpBtn)
				s.paintElasticIndicator(c, "sidebar-nav", rail, active, activeNav, elasticIndicatorStyle{
					fill:     pal.accentWash,
					radius:   radiusControl,
					vertical: true,
				}, s.sidebarKeyboard)
			})
		}).Fill().Padding(0).Background(pal.chrome).OnChange(func() {
			clicked := slices.ContainsFunc(navItems, func(el ui.Element) bool { return el.Clicked() })
			navigate(selected, tree.FocusVisible() && !clicked)
		})
	})
	return tree
}

func sidebarFollowingCount(c *ui.Context, item ui.Element, count, failed, unwatched int) {
	if failed > 0 || unwatched == 0 {
		sidebarCount(c, item, count, failed)
		return
	}
	pal := colors(c)
	label := fmt.Sprintf("%d 未看", unwatched)
	item.Children(func() {
		render := func() {
			ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
				ui.Box(c).Size(statusDotSize, statusDotSize).Radius(statusDotRadius).Background(pal.accent).AccessHidden(true)
				tabular(ui.Badge(c, label)).FontSize(textSize(c, textMeta)).FontWeight(600).TextColor(pal.accentInk).Background(ui.Transparent).ContentTransition(ui.ContentTransition{Numeric: true, Animation: &contentMotion})
			})
		}
		if textScale(c) > 1 {
			item.Wrap()
			ui.Row(c).FillWidth().PaddingStart(24).Children(render)
			return
		}
		render()
	})
}

func sidebarCount(c *ui.Context, item ui.Element, count, failed int) {
	if count == 0 {
		return
	}
	pal := colors(c)
	label := strconv.Itoa(count)
	if failed > 0 {
		label = fmt.Sprintf("%d 失败", failed)
	}
	item.Children(func() {
		render := func() {
			b := tabular(ui.Badge(c, label)).FontSize(textSize(c, textMeta)).ContentTransition(ui.ContentTransition{Numeric: true, Animation: &contentMotion})
			if failed > 0 {
				b.FontWeight(500).TextColor(pal.warningInk).Background(pal.warningWash)
			} else {
				b.TextColor(pal.muted).Background(ui.Transparent)
			}
		}
		if textScale(c) > 1 {
			item.Wrap()
			ui.Row(c).FillWidth().PaddingStart(24).Children(render)
			return
		}
		render()
	})
}

const (
	topbarPageCollapseStart    float32 = 12
	topbarPageCollapseEnd      float32 = 68
	topbarSubpageCollapseStart float32 = 48
	topbarSubpageCollapseEnd   float32 = 108
	topbarTitleHandoff         float32 = 0.20
	topbarHandoffOpacity       float32 = 0.92
)

type topbarTitleSpec struct {
	primary          string
	primaryKey       string
	primaryAlways    bool
	secondary        string
	secondaryKey     string
	collapseProgress float32
}

func scrollCollapseProgress(scrollY, start, end float32) float32 {
	if end <= start || scrollY <= start {
		return 0
	}
	if scrollY >= end {
		return 1
	}
	t := (scrollY - start) / (end - start)
	return t * t * (3 - 2*t)
}

// topbarHandoffTransform computes matched opacity, font-ratio scale, and
// vertical offset for the page title (topbar=false) and compact topbar title
// (topbar=true) across scroll progress [0..1]. Under normal motion both sides
// meet at the same effective visual size (textSection) and opacity at
// topbarTitleHandoff with zero dual-node overlap; under reduced motion both
// meet smoothly at 0 opacity without spatial scaling or translation.
func topbarHandoffTransform(progress float32, topbar, reduced bool) (opacity, scale, translateY float32) {
	handoffSize := float32(textSection)
	if !topbar {
		if progress <= 0.001 {
			return 1, 1, 0
		}
		if progress >= topbarTitleHandoff {
			return 0, 1, 0
		}
		u := browseUnit(progress / topbarTitleHandoff)
		if reduced {
			return 1 - u, 1, 0
		}
		endScale := handoffSize / float32(textTitle)
		return 1 - (1-topbarHandoffOpacity)*u, 1 - (1-endScale)*u, -10 * u
	}
	if progress < topbarTitleHandoff {
		return 0, 1, 0
	}
	u := browseUnit((progress - topbarTitleHandoff) / (1 - topbarTitleHandoff))
	if reduced {
		return u, 1, 0
	}
	startScale := handoffSize / float32(textControl)
	return topbarHandoffOpacity + (1-topbarHandoffOpacity)*u, 1 + (startScale-1)*(1-u), 10 * (1 - u)
}

func (s *State) applyTopbarRevealMotion(c *ui.Context, el ui.Element, progress float32) {
	reduced := s.reducedMotion(c) || s.windowResized
	opacity, scale, ty := topbarHandoffTransform(progress, true, reduced)
	if opacity < 1 {
		el.Opacity(opacity)
	}
	if !reduced && (scale != 1 || ty != 0) {
		el.TransformOrigin(0, 0.5).Translate(0, ty).Scale(scale, scale)
	}
}

func (s *State) applyScrollCollapsingTitle(c *ui.Context, el ui.Element, progress float32) {
	if progress <= 0.001 {
		return
	}
	reduced := s.reducedMotion(c) || s.windowResized
	opacity, scale, ty := topbarHandoffTransform(progress, false, reduced)
	if opacity < 1 {
		el.Opacity(opacity)
	}
	if !reduced && opacity > 0 && (scale != 1 || ty != 0) {
		el.TransformOrigin(0, 0.5).Translate(0, ty).Scale(scale, scale)
	}
}

func (s *State) topbarScrollY() float32 {
	switch s.Page {
	case "browse":
		if s.browseDetail != nil {
			return s.browseDetail.catalogScroll.Y
		}
		return s.CatalogScroll.Y
	case "following":
		return s.FollowScroll.Y
	case "downloads":
		if s.DownloadHistory {
			return s.DownloadHistoryScroll.Y
		}
		return s.DownloadScroll.Y
	case "detail":
		return s.ResourceScroll.Y
	case "episodes":
		return s.EpisodesScroll.Y
	case "settings":
		return s.SettingsScroll.Y
	default:
		return 0
	}
}

func (s *State) topbarSpec(c *ui.Context) topbarTitleSpec {
	switch s.Page {
	case "detail":
		label := "浏览番剧 / 开始追番"
		if s.Backfill {
			if s.ViewResources {
				switch s.DetailReturn {
				case browseDetailReturn, "browse":
					label = "浏览番剧 / 查看资源"
				case "downloads":
					label = "下载 / 查看资源"
				default:
					label = "我的追番 / 查看资源"
				}
			} else {
				label = "浏览番剧 / 下载已有资源"
			}
		}
		spec := topbarTitleSpec{
			primary:       label,
			primaryKey:    "topbar-title-detail",
			primaryAlways: true,
		}
		a := s.anime(s.AnimeID)
		if a.Title != "" && (s.focusedVersionSetup() || s.ViewResources || detailUsesPageScroll(c, a)) {
			spec.secondary = a.Title
			spec.secondaryKey = "topbar-detail-anime-" + a.ID
			spec.collapseProgress = scrollCollapseProgress(s.ResourceScroll.Y, topbarSubpageCollapseStart, topbarSubpageCollapseEnd)
		}
		return spec
	case "episodes":
		label := "我的追番 / 剧集库"
		if s.LibraryReturn == browseDetailReturn {
			label = "浏览番剧 / 剧集库"
		}
		spec := topbarTitleSpec{
			primary:       label,
			primaryKey:    "topbar-title-episodes",
			primaryAlways: true,
		}
		if textScale(c) > 1 {
			if sub, ok := s.subscription(s.LibraryID); ok {
				if title := s.anime(sub.AnimeID).Title; title != "" {
					spec.secondary = title
					spec.secondaryKey = "topbar-episodes-anime-" + sub.AnimeID
					spec.collapseProgress = scrollCollapseProgress(s.EpisodesScroll.Y, topbarSubpageCollapseStart, topbarSubpageCollapseEnd)
				}
			}
		}
		return spec
	case "downloads":
		if s.DownloadHistory {
			return topbarTitleSpec{
				primary:       "下载 / 下载记录",
				primaryKey:    "topbar-title-downloads-history",
				primaryAlways: true,
			}
		}
		return topbarTitleSpec{}
	default:
		return topbarTitleSpec{}
	}
}

func (s *State) topbar(c *ui.Context) {
	pal := colors(c)
	spec := s.topbarSpec(c)
	bar := c.TitleBar()
	rightPadding := bar.Right + 24
	if s.CustomWindowControls {
		rightPadding = 0
	}
	ui.Row(c).MinHeight(topbarHeight).Shrink(0).AlignItems(ui.Center).Padding(0, rightPadding, 0, pageInsetX(c)).Gap(12).
		Background(pal.canvas).
		DragWindow().Children(func() {
		titles := ui.Row(c).MinWidth(0).Grow(1).MinHeight(topbarHeight).AlignItems(ui.Center).Gap(8).Clip()
		if s.Page == "settings" {
			s.settingsTitle.measureTopbar(titles)
		} else if s.Page == "following" && textScale(c) > 1 {
			s.followingTitle.measureTopbar(titles)
		}
		titles.Children(func() {
			if s.Page == "settings" {
				s.settingsTitle.topbarTitle(c, "topbar-title-settings", settingsTitle, pal.muted)
				return
			}
			if s.Page == "following" && textScale(c) > 1 {
				s.followingTitle.topbarTitle(c, "topbar-title-following", followingTitle, pal.muted)
				return
			}
			if spec.primaryAlways {
				ui.Text(c.Key(spec.primaryKey), spec.primary).SingleLine().Shrink(0).
					FontSize(textSize(c, textControl)).FontWeight(500).TextColor(pal.muted).Transition(fadeTransition)
				if spec.secondary != "" && s.resourceTitle.active {
					s.resourceTopbarTitle(c, titles, spec)
				} else if spec.secondary != "" && spec.collapseProgress >= topbarTitleHandoff {
					suffix := ui.Row(c.Key(spec.secondaryKey)).MinWidth(0).Grow(1).AlignItems(ui.Center).Gap(8).Children(func() {
						ui.Text(c, "·").SingleLine().Shrink(0).FontSize(textSize(c, textControl)).FontWeight(500).TextColor(pal.subtle)
						ui.Text(c, spec.secondary).SingleLine().MinWidth(0).Grow(1).FontSize(textSize(c, textControl)).FontWeight(500).TextColor(pal.ink)
					})
					s.applyTopbarRevealMotion(c, suffix, spec.collapseProgress)
				}
			}
		})
		if s.CustomWindowControls {
			maximized := s.WindowIsMaximized != nil && s.WindowIsMaximized()
			ui.Row(c).Shrink(0).Gap(0).AlignSelf(ui.Start).Children(func() {
				windowControl(c, "window-minimize", "最小化窗口", "minimize", false, func() {
					if s.WindowMinimize != nil {
						s.WindowMinimize()
					}
				})
				maximizeLabel, maximizeIcon := "最大化窗口", "maximize"
				if maximized {
					maximizeLabel, maximizeIcon = "还原窗口", "restore"
				}
				maximize := windowControl(c, "window-maximize", maximizeLabel, maximizeIcon, false, func() {
					if s.WindowMaximize != nil {
						s.WindowMaximize()
					}
				})
				if !maximized {
					maximize.MaximizeButton()
				}
				var closeBtn ui.Element
				closeBtn = windowControl(c, "window-close", "关闭窗口", "window-close", true, func() {
					s.beginModalDialog(&s.closeDialogNav, "window-close", closeBtn.Bounds(), closeBtn.FocusVisible())
					if s.WindowClose != nil {
						s.WindowClose()
					}
				})
				s.restoreModalDialogFocus(&s.closeDialogNav, s.ClosePrompt, "window-close", closeBtn)
			})
		}
	})
}

func (s *State) browse(c *ui.Context) {
	windowWidth, _ := c.Size()
	detailWidth := float32(0)
	if s.browseDetail != nil {
		detailWidth = browseDetailWidth(c)
	}
	pal := colors(c)
	ui.Row(c).FillWidth().Grow(1).MinHeight(0).Children(func() {
		s.browseCatalog(c, windowWidth-sidebarWidth-detailWidth, detailWidth > 0)
		if detailWidth > 0 {
			drawer := ui.Column(c.Key("browse-detail-drawer-"+s.browseDetail.anime.ID)).Width(detailWidth).Shrink(0).FillHeight().MinHeight(0).
				Background(pal.dialogSurface).BorderWidth(0, 0, 0, 1).BorderColor(pal.outline)
			applyDarkTopHighlight(c, drawer)
			s.browsePanelCapture(drawer, false).
				Children(func() { s.browseDetailContent(c, s.browseDetail) })
		}
	})
}

func (s *State) browseCatalog(c *ui.Context, width float32, split bool) {
	pal := colors(c)
	major := s.Year + "|" + s.Season
	origin := s.sourceOriginKey()
	motion := &s.browseGridMotion
	const loadingText = "正在加载番剧目录…"
	noCatalog := !s.catalogFromCache && len(s.Catalog) == 0
	loading := s.SourceLoading && noCatalog
	held := loading && s.SourceError == "" && (motion.lastCtx.major != major || motion.held != nil) && motion.holdSeason(c, origin)
	insetX := pageInsetX(c)
	topPad := float32(36)
	if textScale(c) > 1.5 {
		topPad = 24
	}
	cols, cardWidth := gridColumnsForInner(width - insetX*2)
	gridCtx := gridContextKey{
		major:     major,
		origin:    origin,
		split:     split,
		cols:      cols,
		cardWidth: int(cardWidth + 0.5),
	}
	if loading && !held && motion.held != nil {
		motion.sync(c, gridCtx, nil, s.SeasonDirection, false, s.SeasonKeyboard, s.reducedMotion(c))
	}
	ui.Column(c).Width(width).Shrink(0).FillHeight().MinHeight(0).Padding(topPad, insetX, 0).Children(func() {
		ui.Row(c).Wrap().AlignItems(ui.Center).Gap(12).Margin(0, 0, 16, 0).Children(func() {
			tabular(pageTitle(c, s.Year+" 年"+s.Season+"季番剧")).ContentTransition(ui.ContentTransition{Morph: true, Animation: &contentMotion})
			if held {
				ui.Row(c.Key("catalog-loading-status")).AlignItems(ui.Center).Gap(8).Children(func() {
					pageLoadingContent(c, loadingText)
				})
			}
		})
		if s.SourceError != "" && noCatalog {
			motion.reset()
			ui.Row(c).Wrap().Gap(controlGap).Margin(0, 0, 16, 0).Children(func() {
				var prevErr, nextErr, curErr ui.Element
				prevErr = compactQuiet(c, "catalog-error-previous", "上一季", func() {
					s.SeasonKeyboard = prevErr.FocusVisible()
					s.changeSeason(-1)
				}).Disabled(!s.canChangeSeason(-1))
				nextErr = compactQuiet(c, "catalog-error-next", "下一季", func() {
					s.SeasonKeyboard = nextErr.FocusVisible()
					s.changeSeason(1)
				}).Disabled(!s.canChangeSeason(1))
				curErr = compactQuiet(c, "catalog-error-current", "回到当季", func() {
					s.SeasonKeyboard = curErr.FocusVisible()
					s.currentSeason()
				})
			})
			s.empty(c, "来源暂时无法连接", s.SourceError, "重试加载", s.refreshCatalog)
			return
		}
		s.browseToolbar(c, split)
		s.browseDays(c)
		if s.SourceError != "" && len(s.Catalog) > 0 {
			ui.Row(c).Wrap().AlignItems(ui.Center).Gap(12).Margin(0, 0, 16, 0).Children(func() {
				ui.Text(c, "正在显示上次加载的番剧").FontSize(textSize(c, textMeta)).TextColor(pal.warningInk)
				compactQuiet(c, "catalog-cache-retry", "重试加载", s.refreshCatalog).TextColor(pal.accentInk)
			})
		}
		if held {
			motion.paintHeldSeason(ui.Column(c).Grow(1).MinHeight(0))
		} else if loading {
			pageLoading(c, loadingText)
		} else {
			filtered, filteredIDs := s.filteredCatalogSnapshot()
			gridKeyboard := s.DayKeyboard || (s.browseMotion.flight != nil && s.browseMotion.flight.keyboard)
			direction := s.DayDirection
			if motion.hasLast && (motion.lastCtx.major != major || motion.held != nil) {
				year, season, _ := strings.Cut(motion.lastCtx.major, "|")
				direction = strings.Compare(s.Year, year)
				if direction == 0 {
					direction = cmp.Compare(slices.Index(seasons, s.Season), slices.Index(seasons, season))
				}
				gridKeyboard = s.SeasonKeyboard
			}
			motion.sync(c, gridCtx, filteredIDs, direction, s.browseSearchChanged, gridKeyboard, s.reducedMotion(c))
			s.browseSearchChanged = false
			s.DayKeyboard = false
			if len(filtered) == 0 {
				trimmedSearch := strings.TrimSpace(s.Search)
				title, body := "本季没有找到这部番剧", "可以直接在蜜柑全站搜索，或清除筛选。"
				if trimmedSearch == "" {
					title = "暂无番剧"
					body = "当前季度或星期暂无番剧。"
				}
				emptyHost := ui.Column(c.Key("catalog-empty-host")).Grow(1).FillWidth().
					Draw(func(_ *ui.Painter, bounds ui.Rect) { s.browseGridMotion.viewport = bounds })
				s.browseGridMotion.emptyFade(emptyHost)
				emptyHost.Children(func() {
					clearAction := func() {
						if s.Day != -1 {
							s.DayDirection = -1
						} else {
							s.DayDirection = 0
						}
						s.DayKeyboard = false
						s.browseSearchChanged = strings.TrimSpace(s.Search) != ""
						s.Search = ""
						s.Day = -1
						s.resetBrowseScroll()
					}
					if trimmedSearch == "" {
						s.empty(c, title, body, "清除筛选", clearAction)
						return
					}
					ui.Column(c).Grow(1).Center().Gap(16).Children(func() {
						ui.Box(c).TextColor(pal.muted).Children(func() { icon(c, "browse") })
						heading(c, title)
						caption(c, body)
						ui.Row(c).Wrap().Center().Gap(12).Children(func() {
							var globalBtn ui.Element
							globalBtn = primary(c, "browse-empty-global-search", "去蜜柑全站搜索", func() {
								s.openGlobalSearch(trimmedSearch, globalBtn.Bounds(), "browse-empty-global-search", globalBtn.FocusVisible(), true)
							})
							secondary(c, "empty-action", "清除筛选", clearAction)
						})
					})
				})
			} else {
				key, scroll := "catalog", &s.CatalogScroll
				if split {
					key, scroll = "catalog-split", &s.browseDetail.catalogScroll
				}
				scroller := ui.Scroll(c.Key(key)).TrackScroll(scroll).Grow(1).MinHeight(0).Padding(0, 0, 32).
					Draw(func(_ *ui.Painter, bounds ui.Rect) {
						s.browseGridMotion.viewport = bounds
						if s.browseMotion.flight != nil {
							s.browseMotion.catalogViewport = bounds
						}
					})
				scroller.Children(func() {
					grid := ui.Grid(c.Key(fmt.Sprintf("catalog-grid-%s-%s", s.Year, s.Season))).Columns(cols).GapX(posterGapX).GapY(posterGapY)
					s.browseGridMotion.measureGrid(grid)
					grid.Children(func() {
						for _, a := range filtered {
							card := s.animeCard(c, a, cardWidth)
							if split && s.browseDetail.anchorID == a.ID {
								card.ScrollIntoView()
								s.browseDetail.anchorID = ""
							}
						}
					})
					s.browseGridMotion.keepCardHits(c)
				})
			}
		}
	})
}

func (s *State) isCurrentSeason() bool {
	now := time.Now()
	return s.Year == strconv.Itoa(now.Year()) && s.Season == seasons[(int(now.Month())-1)/3]
}

func (s *State) browseToolbar(c *ui.Context, split bool) {
	pal := colors(c)
	windowWidth, _ := c.Size()
	year, _ := strconv.Atoi(s.Year)
	firstSeason := firstCatalogSeasonIndex(year)
	currentIndex := slices.Index(seasons, s.Season)
	searchWidth := max(float32(224), textSize(c, textControl)*16)
	yearWidth := max(float32(88), textSize(c, textControl)*6)
	segPadX := float32(12)
	rowGap := float32(8)
	if split {
		segPadX = 8
		rowGap = 4
	} else if windowWidth <= 1080 {
		searchWidth = max(180, textSize(c, textControl)*13)
	}
	ui.Box(c).FillWidth().Margin(0, 0, 16, 0).Children(func() {
		ui.Row(c).Wrap().AlignItems(ui.Center).Gap(rowGap).Children(func() {
			var prevBtn ui.Element
			prevBtn = iconButton(c, "prev-season", "上一季", "back", func() {
				s.SeasonKeyboard = prevBtn.FocusVisible()
				s.changeSeason(-1)
			}).Disabled(!s.canChangeSeason(-1))
			var yearSelect ui.Element
			yearSelect = s.glidingSelect(c, "year", "年份", &s.Year, catalogYears(), yearWidth, false, func() {
				s.SeasonKeyboard = yearSelect.FocusVisible()
				s.changeCatalogYear()
			})
			selected := currentIndex
			quarters := ui.SegmentedBase(c.Key("season"), &selected, len(seasons))
			seasonKeyboard := quarters.Track.FocusVisible()
			quarters.Track.Label("季度").Gap(4).Padding(4).Radius(radiusControl).Background(pal.sunken).Border(1, pal.line).Children(func() {
				var activeSeason ui.Element
				activeSeasonKey := ""
				for index, season := range seasons {
					active := selected == index
					b := quarters.Segment(index).Label(season+"季").Padding(8, segPadX).Radius(radiusSmall).Center().FontSize(textSize(c, textControl)).FontWeight(500).Cursor(ui.CursorPointer).TextColor(pal.muted)
					if b.FocusVisible() {
						seasonKeyboard = true
					}
					if active {
						b.TextColor(pal.ink).FontWeight(600)
						activeSeason = b
						activeSeasonKey = season
					} else if b.Hovered() {
						b.TextColor(pal.ink)
					}
					tactile(b).Children(func() {
						ui.Text(c, season+"季").SingleLine()
					}).Disabled(index < firstSeason)
				}
				s.paintElasticIndicator(c, "season", quarters.Track, activeSeasonKey, activeSeason, elasticIndicatorStyle{
					fill:         pal.segThumb,
					radius:       radiusSmall,
					shadow:       true,
					shadowColor:  pal.cardShadow,
					topHighlight: pal.topHighlight,
				}, seasonKeyboard || s.SeasonKeyboard)
			}).OnChange(func() {
				if selected > currentIndex {
					s.SeasonDirection = 1
				} else if selected < currentIndex {
					s.SeasonDirection = -1
				}
				s.SeasonKeyboard = seasonKeyboard
				s.Season = seasons[selected]
				s.refreshCatalog()
			})
			var nextBtn ui.Element
			nextBtn = iconButton(c, "next-season", "下一季", "next", func() {
				s.SeasonKeyboard = nextBtn.FocusVisible()
				s.changeSeason(1)
			}).Disabled(!s.canChangeSeason(1))
			if !split {
				ui.Spacer(c)
			}
			sf := applyControlShadow(c, ui.SearchField(c.Key("search"), &s.Search)).Label("搜索番剧").Placeholder("筛选本季番剧").MinHeight(inputHeight(c)).Radius(radiusSmall).Background(pal.surface).OnChange(func() {
				s.DayDirection = 0
				s.DayKeyboard = false
				s.browseSearchChanged = true
				s.resetBrowseScroll()
			})
			if split {
				sf.Grow(1).MinWidth(128).MaxWidth(searchWidth)
			} else {
				sf.Width(searchWidth)
			}
			if s.focusSearch {
				sf.Focus()
				s.focusSearch = false
			}
			if s.browseMotion.focusSearch {
				sf.Focus(ui.FocusOptions{PreventScroll: true})
				s.browseMotion.focusSearch = false
			}
		})
	})
}

func (s *State) browseDays(c *ui.Context) {
	pal := colors(c)
	bottomMargin := float32(24)
	if textScale(c) > 1.5 {
		bottomMargin = 16
	}
	ui.Row(c).Wrap().AlignItems(ui.Center).Gap(4).Margin(0, 0, bottomMargin, 0).Children(func() {
		days := []int{-1, 1, 2, 3, 4, 5, 6, 0}
		selected := slices.Index(days, s.Day)
		weekdays := ui.SegmentedBase(c.Key("weekday"), &selected, len(days))
		weekdayKeyboard := weekdays.Track.FocusVisible()
		weekdays.Track.Label("星期").Wrap().Shrink(1).MinWidth(0).Gap(4).Children(func() {
			var activeDay ui.Element
			activeDayKey := ""
			for index, label := range []string{"全部", "周一", "周二", "周三", "周四", "周五", "周六", "周日"} {
				active := selected == index
				b := weekdays.Segment(index).Label(label).Padding(8, 12).Radius(radiusSmall).Shrink(0).FontSize(textSize(c, textControl)).FontWeight(500).Cursor(ui.CursorPointer).TextColor(pal.muted)
				if b.FocusVisible() {
					weekdayKeyboard = true
				}
				if active {
					b.TextColor(pal.ink).FontWeight(600)
					activeDay = b
					activeDayKey = fmt.Sprintf("%d", index)
				} else if b.Hovered() {
					b.TextColor(pal.ink)
				}
				tactile(b).Children(func() {
					ui.Text(c, label).SingleLine()
				})
			}
			s.paintElasticIndicator(c, "weekday", weekdays.Track, activeDayKey, activeDay, elasticIndicatorStyle{
				fill:       pal.accent,
				radius:     1,
				insetX:     12,
				underlineH: 2,
			}, weekdayKeyboard || s.DayKeyboard)
		}).OnChange(func() {
			oldIndex := slices.Index(days, s.Day)
			if selected > oldIndex {
				s.DayDirection = 1
			} else if selected < oldIndex {
				s.DayDirection = -1
			} else {
				s.DayDirection = 0
			}
			s.DayKeyboard = weekdayKeyboard
			s.browseSearchChanged = false
			s.Day = days[selected]
			s.resetBrowseScroll()
		})
		ui.Spacer(c)
		if !s.isCurrentSeason() || s.Day != -1 || strings.TrimSpace(s.Search) != "" {
			var curBtn ui.Element
			curBtn = compactQuiet(c, "current-season", "回到当季", func() {
				s.SeasonKeyboard = curBtn.FocusVisible()
				s.currentSeason()
			}).TextColor(pal.muted)
			if !s.windowResized && !s.reducedMotion(c) {
				curBtn.Transition(fadeTransition)
			}
			s.applyReducedReveal(c, "current-season-reset", curBtn)
		} else {
			s.clearReducedReveal("current-season-reset")
		}
	})
}

func (s *State) modalOverlayActive() bool {
	return s.Help || s.ClosePrompt || s.RemovePrompt ||
		s.FilesOpen || s.trackerManagerOpen || s.SoftwareUpdate.Dialog || s.GlobalSearchOpen ||
		s.helpDialogNav.fadeShown > 0 || s.closeDialogNav.fadeShown > 0 ||
		s.removeDialogNav.fadeShown > 0 ||
		s.filesDialogNav.fadeShown > 0 || s.trackerDialogNav.fadeShown > 0 ||
		s.softwareDialogNav.fadeShown > 0 || s.globalSearchDialogNav.fadeShown > 0 ||
		s.filesPanelMotion.duration > 0 || s.removePanelMotion.duration > 0
}

func (s *State) animeCard(c *ui.Context, a Anime, width float32) ui.Element {
	pal := colors(c)
	b := ui.ButtonBase(c.Key("anime-" + a.ID)).Label("查看 " + a.Title).Width(width).Column().Justify(ui.Start).Gap(12).Padding(0).AlignItems(ui.Stretch).Radius(coverRadius).Cursor(ui.CursorPointer)
	selected := s.browseDetail != nil && s.browseDetail.anime.ID == a.ID
	b.Expanded(selected)
	pose := ui.Pose{}
	if b.Hovered() {
		pose.Y = -4
	}
	if b.Pressed() {
		pose.Y = -1
		pose.Scale = .985
	}
	b.AnimatePose(pose, tactileMotion)
	motion := &s.browseMotion
	if motion.focusCard == a.ID {
		b.Focus(ui.FocusOptions{PreventScroll: true})
		motion.focusCard = ""
	}
	inFlight := motion.flight != nil && motion.flight.id == a.ID
	if !inFlight {
		cacheable := s.reducedMotion(c) || !b.Pressed()
		freeze := s.modalOverlayActive() || (s.browseDetail != nil && browseDetailWidth(c) == 0) || motion.flight != nil
		s.browseGridMotion.captureCard(b, a.ID, cacheable, freeze)
	}
	captureTitle := inFlight || b.Pressed() || b.Focused()
	titleFont := ui.Font{Family: c.Theme().Font, Size: textSize(c, textBody), Weight: 500, LineHeight: 1.5}
	var cover, title ui.Element
	b.Children(func() {
		frame := ui.Box(c).Radius(coverRadius).
			Shadow(0, 4, 12, -3, pal.cardShadow).
			Transition(ui.ElementTransition{Shadows: true, Animation: &tactileMotion})
		if b.Hovered() || selected {
			frame.NoShadow().Shadow(0, 14, 28, -6, pal.cardShadowHover)
		}
		frame.Children(func() {
			cover = s.posterCover(c, b, a, width)
			if inFlight {
				motion.capturePosterPart(cover, a.ID, ui.Font{})
			}
			if s.isFollowingAnime(a.ID) {
				posterGlassPill(c, "已追番", pal.glassInk, true).Absolute().Top(posterOverlayInset).Left(posterOverlayInset)
			}
			if selected {
				ui.Box(c).Absolute().Top(0).Bottom(0).Left(0).Right(0).Radius(coverRadius).Border(2, pal.accent)
			}
			if b.Hovered() || b.FocusVisible() {
				ui.Row(c.Key("hover-cta-"+a.ID)).Absolute().Bottom(posterOverlayInset).Left(posterOverlayInset).Right(posterOverlayInset).Center().Gap(4).
					Padding(8, 12).Radius(posterOverlayRadius).
					Material(glass.Glass{Style: glass.Clear, Tint: pal.glassBg}).
					Border(1, pal.glassBorder).TextColor(pal.glassInk).
					Transition(posterOverlayTransition).Children(func() {
					ui.Text(c, "查看详情").FontSize(textSize(c, textControl)).FontWeight(500).TextColor(pal.glassInk)
					icon(c, "next")
				})
			}
		})
		ui.Column(c).Gap(4).Children(func() {
			title = ui.Text(c, a.Title).FontSize(titleFont.Size).FontWeight(titleFont.Weight).LineHeight(titleFont.LineHeight).TextColor(pal.ink)
			if captureTitle {
				motion.capturePosterPart(title, a.ID, titleFont)
			}
			if s.Day == -1 {
				caption(c, dayName(a.Day))
			}
		})
	})
	open := func(keyboard bool) {
		card := browsePosterCapture{cover: cover.Bounds(), title: title.Bounds(), titleFont: titleFont, titleWidth: title.LayoutBounds().W}
		s.activateBrowsePoster(c, a, card, keyboard)
	}
	if !inFlight {
		s.browseGridMotion.bindCardHit(a.ID, func() { open(false) }, nil)
	}
	return b.OnClick(func() { open(b.FocusVisible()) })
}

var weekdayLabels = [7]string{"周日", "周一", "周二", "周三", "周四", "周五", "周六"}

func dayName(d int) string {
	if d < 0 || d > 6 {
		return "更新时间未知"
	}
	return weekdayLabels[d]
}

var (
	catalogYearsMu    sync.RWMutex
	catalogYearsYear  int
	catalogYearsCache []string
)

func catalogYears() []string {
	nowYear := time.Now().Year()
	catalogYearsMu.RLock()
	if catalogYearsYear == nowYear && len(catalogYearsCache) > 0 {
		out := catalogYearsCache
		catalogYearsMu.RUnlock()
		return out
	}
	catalogYearsMu.RUnlock()

	years := make([]string, 0, max(0, nowYear-earliestCatalogYear+1))
	for year := nowYear; year >= earliestCatalogYear; year-- {
		years = append(years, strconv.Itoa(year))
	}
	catalogYearsMu.Lock()
	catalogYearsYear = nowYear
	catalogYearsCache = years
	catalogYearsMu.Unlock()
	return years
}

func pageLoading(c *ui.Context, text string) {
	ui.Column(c).Grow(1).Center().Gap(16).Children(func() { pageLoadingContent(c, text) })
}

func pageLoadingContent(c *ui.Context, text string) {
	ui.Spinner(c).TextColor(colors(c).muted)
	caption(c, text)
}

func sidebarPageOrder(page string) int {
	switch page {
	case "browse":
		return 0
	case "following":
		return 1
	case "downloads":
		return 2
	case "settings":
		return 3
	default:
		return -1
	}
}

func (s *State) enterPage(page string) {
	s.sidebarKeyboard = false
	if page == "downloads" {
		if s.Page == "downloads" && s.DownloadHistory {
			s.closeDownloadHistory(false)
			return
		}
		s.DownloadHistory = false
		s.downloadHistoryNav = downloadHistoryNavigation{}
		s.downloadFilterNav = downloadFilterNavigation{}
	}
	if page == "settings" {
		s.invalidatePlayerDetectCache()
	}
	if s.Page == page {
		return
	}
	fromOrder, toOrder := sidebarPageOrder(s.Page), sidebarPageOrder(page)
	if fromOrder >= 0 && toOrder >= 0 && fromOrder != toOrder {
		if toOrder > fromOrder {
			s.pageNavDir = 1
		} else {
			s.pageNavDir = -1
		}
	} else {
		s.pageNavDir = 0
	}
	s.downloadHistoryNav = downloadHistoryNavigation{}
	s.downloadFilterNav = downloadFilterNavigation{}
	s.detailStepNav = detailStepNavigation{}
	s.wordPanel = wordPanelMotion{}
	if s.Page == "episodes" && page == "following" && s.libraryPoster.id != "" {
		s.libraryPoster.focusBack = false
		s.libraryPoster.restoreFocus = true
		s.libraryPoster.checkFocusAt = time.Time{}
	} else {
		s.libraryPoster = libraryPosterNavigation{}
	}
	if s.Page == "detail" && page == "downloads" && s.DetailReturn == "downloads" && s.downloadDetailNav.animeID != "" {
		s.downloadDetailNav.focusBack = false
		s.downloadDetailNav.restoreFocus = true
		s.downloadDetailNav.checkFocusAt = time.Time{}
	} else {
		s.downloadDetailNav = downloadDetailNavigation{}
	}
	if s.Page == "detail" && page == "following" && s.DetailReturn == "following" && s.followDetailNav.subID != "" {
		s.followDetailNav.focusBack = false
		s.followDetailNav.restoreFocus = true
		s.followDetailNav.checkFocusAt = time.Time{}
	} else {
		s.followDetailNav = followDetailNavigation{}
	}
	s.browseMotion = browseContinuity{}
	returningToBrowseDetail := page == "browse" && ((s.Page == "detail" && s.DetailReturn == browseDetailReturn) || (s.Page == "episodes" && s.LibraryReturn == browseDetailReturn))
	if returningToBrowseDetail {
		if s.browseDetail != nil && s.browseDetailNav.animeID == "" {
			s.browseDetailNav.animeID = s.browseDetail.anime.ID
		}
		s.browseDetailNav.focusBack = false
		s.browseDetailNav.restoreFocus = true
		s.browseDetailNav.checkFocusAt = time.Time{}
	} else {
		s.closeBrowseDetail()
	}
	s.Page = page
	s.LibraryMenuOpen = false
}

func (s *State) empty(c *ui.Context, title, body, button string, action func()) ui.Element {
	var control ui.Element
	ui.Column(c).Grow(1).Center().Gap(16).Children(func() {
		ui.Box(c).TextColor(colors(c).muted).Children(func() { icon(c, "browse") })
		heading(c, title)
		if body != "" {
			caption(c, body)
		}
		control = secondary(c, "empty-action", button, action)
	})
	return control
}

func (s *State) listEmptyHost(c *ui.Context, key, revealKey string, stagger bool, body func()) {
	host := ui.Column(c.Key(key)).Grow(1).FillWidth().Transition(s.listEmptyTransition(c, stagger))
	s.applyReducedReveal(c, revealKey, host)
	host.Children(body)
}

func (s *State) detail(c *ui.Context) {
	a := s.anime(s.AnimeID)
	if s.focusedVersionSetup() {
		s.focusedDetail(c, a)
		return
	}
	if s.ViewResources {
		s.viewResourcesDetail(c, a)
		return
	}
	pal := colors(c)
	insetX := pageInsetX(c)
	_, height := c.Size()
	ui.Column(c).Grow(1).MinHeight(0).Children(func() {
		if detailUsesPageScroll(c, a) {
			scroll := ui.Scroll(c.Key("detail-content")).TrackScroll(&s.ResourceScroll).Grow(1).MinHeight(0)
			s.resourceTitle.viewport = scroll
			if s.versionHero.page == "detail-edit" {
				s.versionHero.viewport = scroll
			}
			scroll.Children(func() {
				ui.Column(c).Padding(16, insetX, 32).Gap(24).Children(func() {
					s.detailHeader(c, a)
					s.detailOptions(c)
					s.detailPreview(c, true)
					s.detailFooter(c, true)
				})
			})
			s.measureResourceRows(c, scroll)
			s.mountGroupSearchMotion(c, scroll)
			if s.resourceListMotion.frame == s.viewFrame {
				s.resourceListMotion.measureViewport(scroll)
				s.resourceListMotion.paint(c, "resource-list-motion", true)
			}
		} else {
			headerScroll := ui.Scroll(c.Key("detail-header")).MaxHeight(height * .25).MinHeight(0)
			if s.versionHero.page == "detail-edit" {
				s.versionHero.viewport = headerScroll
			}
			headerScroll.Children(func() {
				s.detailHeader(c, a)
			})
			ui.Box(c).Grow(1).MinHeight(0).Children(func() {
				ui.Row(c).Fill().MinHeight(0).Gap(0).Children(func() {
					scroll := ui.Scroll(c.Key("detail-options")).Width(336).FillHeight().Padding(24, 24, 48, insetX).BorderWidth(0, 1, 0, 0).BorderColor(pal.line).Children(func() {
						s.detailOptions(c)
					})
					s.mountGroupSearchMotion(c, scroll)
					s.detailPreview(c, false)
				})
				if s.hasMoreBelow(s.ResourceScroll) {
					bottomScrollEdge(c, pal.canvas)
				}
			})
			s.detailFooter(c, false)
		}
	})
}

func detailUsesPageScroll(c *ui.Context, a Anime) bool {
	return textScale(c) > 1 || len([]rune(a.Title)) > 24
}

func (s *State) viewResourcesDetail(c *ui.Context, a Anime) {
	pal := colors(c)
	embeddedFooter := textScale(c) > 1
	ui.Column(c).Grow(1).MinHeight(0).Children(func() {
		ui.Box(c).Grow(1).MinHeight(0).Children(func() {
			sc := ui.Scroll(c.Key("resources")).TrackScroll(&s.ResourceScroll).Fill()
			s.resourceTitle.viewport = sc
			s.captureReselectSource(sc)
			s.resourceSuggestionMotion.prepare(c, sc, s.Suggestions, s.reducedMotion(c), s.windowResized)
			if s.followDetailNav.fromNewResources {
				s.libraryCover.heroScroll = sc
			}
			sc.Children(func() {
				bottomPad := float32(56)
				if embeddedFooter {
					bottomPad = 40
				}
				ui.Column(c).FillWidth().AlignItems(ui.Center).Padding(16, pageInsetX(c), bottomPad).Children(func() {
					ui.Column(c).FillWidth().MaxWidth(840).Gap(24).Children(func() {
						s.viewResourcesHeader(c, a)
						s.detailPreview(c, true)
						if embeddedFooter {
							s.detailFooter(c, true)
						}
					})
				})
			})
			s.measureResourceRows(c, sc)
			if s.resourceListMotion.frame == s.viewFrame {
				s.resourceListMotion.measureViewport(sc)
				s.resourceListMotion.paint(c, "resource-list-motion", true)
			}
			s.resourceSuggestionMotion.paint(c, s.reducedMotion(c), s.windowResized)
			if !embeddedFooter && s.hasMoreBelow(s.ResourceScroll) {
				bottomScrollEdge(c, pal.canvas)
			}
		})
		if !embeddedFooter {
			s.detailFooter(c, false)
		}
	})
}

func (s *State) viewResourcesHeader(c *ui.Context, a Anime) {
	pal := colors(c)
	coverTransition, titleTransition := s.detailHeroTransitions(c, a.ID)
	nav := &s.followDetailNav
	sub, fromPoster := s.subscription(nav.subID)
	fromPoster = fromPoster && nav.fromNewResources && nav.animeID == a.ID
	ui.Column(c).FillWidth().Gap(16).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Children(func() {
			s.detailBackButton(c)
		})
		ui.Row(c).Wrap().Gap(16).AlignItems(ui.Start).Children(func() {
			coverBox := ui.Box(c.Key("resources-cover-" + a.ID)).Radius(coverRadius).
				Transition(coverTransition).Children(func() {
				cover := s.featuredCover(c, a, 56, 76)
				if fromPoster {
					s.trackLibraryCover(c, cover, cover, sub.ID, sub.AnimeID, true, false, false)
				}
			})
			s.trackVersionHero(coverBox, ui.Element{})
			ui.Column(c).Grow(1).MinWidth(0).Gap(8).Children(func() {
				title := pageTitle(c.Key("resources-title-"+a.ID), a.Title).Transition(titleTransition)
				if s.browseDetailNav.animeID == a.ID || s.followDetailNav.animeID == a.ID {
					title.ContentTransition(ui.ContentTransition{Morph: true})
				}
				s.resourcePageTitle(title)
				s.trackVersionHero(ui.Element{}, title)
				if fromPoster && s.resourceTitle.progress == 0 {
					s.trackLibraryTitle(c, title, sub.ID, pageTitleFont(c), true, s.resourceTitle.viewport)
				}
				if s.DetailReturn == "downloads" && s.downloadDetailNav.animeID == a.ID && s.resourceTitle.progress == 0 {
					s.trackDownloadDetailTitle(c, title, s.resourceTitle.viewport, a.ID, pageTitleFont(c))
				}
				meta := dayName(a.Day)
				if s.hasGroup() {
					meta += " · 字幕组：" + s.Groups[s.Group]
				}
				caption(c, meta)
				ui.Row(c).Wrap().AlignItems(ui.Center).Gap(12).Children(func() {
					statusPill(c, "已追番资源", pal.accentInk, pal.accentWash)
					var reselect ui.Element
					reselect = compactQuiet(c, "fresh-selection", "重新选字幕组", func() {
						s.versionHero.reselect, s.versionHero.keyboard = true, reselect.FocusVisible()
						s.EditID = ""
						s.Backfill = false
						s.ViewResources = false
						s.VersionSetup = true
						s.ChoosingGroup = true
						s.Group = -1
						s.Checked = map[string]bool{}
						s.Keyword = ""
						s.WordOpen = false
						s.ShowViewRuleEditor = false
						s.Rule = Rule{}
						s.OnlyNew = false
						s.detailStepNav = detailStepNavigation{animeID: a.ID}
						s.requestDetailStepFocus("group-picker", reselect.FocusVisible())
					}).TextColor(pal.accentInk).Disabled(s.exclusiveBusy())
				})
			})
		})
	})
}

func (s *State) detailHeader(c *ui.Context, a Anime) {
	pal := colors(c)
	coverTransition, titleTransition := s.detailHeroTransitions(c, a.ID)
	ui.Column(c).Padding(20, pageInsetX(c), 16).Gap(16).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Children(func() {
			s.detailBackButton(c)
		})
		ui.Row(c).Wrap().Gap(16).AlignItems(ui.Start).Children(func() {
			coverBox := ui.Box(c.Key("detail-cover-" + a.ID)).Radius(coverRadius).
				Transition(coverTransition).Children(func() {
				s.featuredCover(c, a, 56, 76)
			})
			s.trackVersionHero(coverBox, ui.Element{})
			ui.Column(c).Grow(1).MinWidth(0).Gap(8).Children(func() {
				title := pageTitle(c.Key("detail-title-"+a.ID), a.Title).Transition(titleTransition)
				if s.browseDetailNav.animeID == a.ID || s.followDetailNav.animeID == a.ID {
					title.ContentTransition(ui.ContentTransition{Morph: true})
				}
				s.trackVersionHero(ui.Element{}, title)
				if detailUsesPageScroll(c, a) {
					s.resourcePageTitle(title)
				}
				if s.DetailReturn == "downloads" && s.downloadDetailNav.animeID == a.ID && s.ResourceScroll.Y <= topbarSubpageCollapseStart {
					s.trackDownloadDetailTitle(c, title, ui.Element{}, a.ID, pageTitleFont(c))
				}
				caption(c, dayName(a.Day))
				switch {
				case s.ViewResources:
					ui.Row(c).Wrap().AlignItems(ui.Center).Gap(12).Children(func() {
						statusPill(c, "已追番资源", pal.accentInk, pal.accentWash)
						compactQuiet(c, "fresh-selection", "重新选字幕组", func() {
							s.EditID = ""
							s.Backfill = false
							s.ViewResources = false
							s.VersionSetup = true
							s.ChoosingGroup = true
							s.Group = -1
							s.Checked = map[string]bool{}
							s.Keyword = ""
							s.WordOpen = false
							s.Rule = Rule{}
							s.OnlyNew = false
						}).TextColor(pal.accentInk).Disabled(s.exclusiveBusy())
					})
				case s.Backfill:
					statusPill(c, "下载已有资源", pal.accentInk, pal.accentWash).AlignSelf(ui.Start)
				}
			})
		})
	})
}

func (s *State) detailGroups(c *ui.Context) {
	pal := colors(c)
	heading(c, "字幕组")
	if s.DetailLoading {
		s.clearReducedReveal("detail-group-picker")
		s.clearReducedReveal("detail-group-selected")
		caption(c, "正在加载字幕组…")
	} else if s.DetailError != "" {
		s.clearReducedReveal("detail-group-picker")
		s.clearReducedReveal("detail-group-selected")
		ui.Text(c, s.DetailError).FontSize(textSize(c, textMeta)).TextColor(pal.warningInk).LineHeight(1.5)
		compactSecondary(c, "retry-detail", "重试加载字幕组", s.refreshDetail).Disabled(s.exclusiveBusy())
	} else if !s.hasGroup() || s.ChoosingGroup {
		s.clearReducedReveal("detail-group-selected")
		picker := ui.Column(c.Key("detail-group-picker")).FillWidth().Gap(12).Transition(s.collapseShiftTransition(c)).Children(func() {
			s.groupPicker(c)
		})
		s.applyReducedReveal(c, "detail-group-picker", picker)
	} else {
		s.clearReducedReveal("detail-group-picker")
		card := ui.Row(c.Key("detail-group-selected")).AlignItems(ui.Center).Padding(12, 16).Radius(radiusControl).Background(pal.accentWash).Gap(8).
			Transition(s.collapseShiftTransition(c)).Children(func() {
			ui.Text(c, s.Groups[s.Group]).FontSize(textSize(c, textBody)).FontWeight(500).TextColor(pal.accentInk).LineHeight(1.5).Grow(1).MinWidth(0)
			if !s.ViewResources {
				var changeBtn ui.Element
				changeBtn = compactQuiet(c, "change-group", "更换", func() {
					s.openDetailGroupPicker(changeBtn.FocusVisible())
				}).TextColor(pal.accentInk).Disabled(s.exclusiveBusy())
				s.consumeDetailStepFocus("group-return", changeBtn)
			}
		})
		s.applyReducedReveal(c, "detail-group-selected", card)
	}
}

func (s *State) detailOptions(c *ui.Context) {
	ui.Column(c).Gap(20).Children(func() {
		s.detailGroups(c)
		if s.detailReady() {
			if s.VersionSetup && !s.Backfill && !s.ViewResources {
				s.clearReducedReveal("detail-suggestions")
				s.clearReducedReveal("detail-rule-editor")
				s.versionOptions(c)
			} else if s.Suggestions {
				s.clearReducedReveal("detail-version-recommend")
				s.clearReducedReveal("detail-version-title")
				s.clearReducedReveal("detail-rule-editor")
				panel := ui.Column(c.Key("detail-suggestions")).FillWidth().Gap(16).Transition(s.collapseShiftTransition(c)).Children(func() {
					heading(c, "你想要什么版本")
					s.titlePreferences(c)
				})
				s.applyReducedReveal(c, "detail-suggestions", panel)
			} else {
				s.clearReducedReveal("detail-version-recommend")
				s.clearReducedReveal("detail-version-title")
				s.clearReducedReveal("detail-suggestions")
				panel := ui.Column(c.Key("detail-rule-editor")).FillWidth().Gap(16).Transition(s.collapseShiftTransition(c)).Children(func() {
					heading(c, "你想要什么版本")
					s.ruleEditor(c)
				})
				s.applyReducedReveal(c, "detail-rule-editor", panel)
			}
		} else {
			s.clearReducedReveal("detail-version-recommend")
			s.clearReducedReveal("detail-version-title")
			s.clearReducedReveal("detail-suggestions")
			s.clearReducedReveal("detail-rule-editor")
		}
	})
}

func (s *State) detailPreview(c *ui.Context, embedded bool) {
	pal := colors(c)
	column := ui.Column(c).MinWidth(0).Gap(16)
	if embedded {
		column.Padding(0)
	} else {
		column.Grow(1).FillHeight().Padding(24, 0, 0, 0)
	}
	insetX := pageInsetX(c)
	headerRow := func() {
		row := ui.Row(c).Wrap().AlignItems(ui.Center).Gap(12)
		if !embedded {
			row.Padding(0, insetX, 0, 24)
		}
		row.Children(func() {
			heading(c, "可下载资源")
			ui.Spacer(c)
			if s.EpisodeFilter != "" {
				epBadge := ui.Row(c.Key("episode-filter-bar")).AlignItems(ui.Center).Gap(8).Children(func() {
					statusPill(c, "只看"+episodeLabel(s.EpisodeFilter), pal.accentInk, pal.accentWash)
					var clear ui.Element
					clear = compactQuiet(c, "clear-episode-filter", "清除", func() {
						s.resourceFilterKeyboard = clear.FocusVisible()
						s.resourceFilterFocus = s.resourceEpisodeAnchor
						s.toggleEpisodeFilter(s.EpisodeFilter)
					}).TextColor(pal.accentInk)
				})
				if !s.windowResized && !s.reducedMotion(c) {
					epBadge.Transition(fadeTransition)
				}
				s.applyReducedReveal(c, "episode-filter-bar", epBadge)
			} else {
				s.clearReducedReveal("episode-filter-bar")
			}
			if s.detailReady() && (!s.VersionSetup || !s.TitleSetup) {
				onlyMatches := ui.Checkbox(c.Key("only-matches"), &s.OnlyMatches, "只看匹配")
				if onlyMatches.Changed() && onlyMatches.FocusVisible() {
					s.resourceFilterKeyboard = true
				}
				onlyMatches.OnChange(func() {
					s.resourceFilterKeyboard = onlyMatches.FocusVisible()
				})
				if s.resourceFilterFocus == "only-matches" && onlyMatches.Valid() {
					onlyMatches.Focus(ui.FocusOptions{PreventScroll: true})
					s.resourceFilterFocus = ""
				}
				onlyDownloaded := ui.Checkbox(c.Key("only-downloaded"), &s.OnlyDownloaded, "只看已有任务")
				if onlyDownloaded.Changed() && onlyDownloaded.FocusVisible() {
					s.resourceFilterKeyboard = true
				}
				onlyDownloaded.OnChange(func() {
					s.resourceFilterKeyboard = onlyDownloaded.FocusVisible()
				})
				if s.ViewResources && s.EditID != "" && (s.OnlyNew || s.hasNewRelease()) {
					onlyNew := ui.Checkbox(c.Key("only-new"), &s.OnlyNew, "只看新资源")
					if onlyNew.Changed() && onlyNew.FocusVisible() {
						s.resourceFilterKeyboard = true
					}
					onlyNew.OnChange(func() {
						s.resourceFilterKeyboard = onlyNew.FocusVisible()
					})
				}
			}
		})
	}
	column.Children(func() {
		headerRow()
		if s.DetailLoading {
			pageLoading(c, "正在加载字幕组…")
		} else if s.DetailError != "" {
			s.empty(c, "字幕组加载失败", s.DetailError, "重试加载", s.refreshDetail)
		} else if len(s.Groups) == 0 {
			s.empty(c, "暂无字幕组", "来源尚未提供这部番剧的字幕组信息。", "重新加载", s.refreshDetail)
		} else if !s.hasGroup() && s.GroupCountLoading {
			pageLoading(c, "正在加载各字幕组资源数量…")
		} else if !s.hasGroup() {
			s.groupPreviewPane(c, embedded)
		} else if s.HistoryLoading {
			pageLoading(c, "正在加载发布记录…")
		} else if s.HistoryError != "" {
			s.empty(c, "发布记录加载失败", s.HistoryError, "重试加载资源", s.refreshHistory)
		} else {
			s.preview(c, embedded)
		}
	})
}

func (s *State) hasGroup() bool {
	return s.Group >= 0 && s.Group < len(s.Groups) && s.Group < len(s.GroupIDs) && s.GroupIDs[s.Group] != ""
}

func (s *State) hasSelectableGroup() bool {
	for i := range s.Groups {
		if i < len(s.GroupIDs) && s.GroupIDs[i] != "" {
			return true
		}
	}
	return false
}

func (s *State) detailReady() bool {
	return s.hasGroup() && !s.DetailLoading && !s.HistoryLoading && !s.HistoryPreviewOnly && s.DetailError == "" && s.HistoryError == ""
}

func (s *State) ruleEditor(c *ui.Context) {
	pal := colors(c)
	chipScopeReady := s.markReducedScope("rule-editor-chips")
	ui.Column(c).Gap(16).Children(func() {
		for _, kind := range []struct {
			title string
			words []string
			color ui.Color
		}{{"只要这些词", s.Rule.All, pal.accentInk}, {"不要这些词", s.Rule.None, pal.muted}} {
			k := kind
			ui.Column(c).Gap(8).Children(func() {
				ui.Text(c, k.title).FontSize(textSize(c, textControl)).FontWeight(500).TextColor(k.color)
				if len(k.words) == 0 {
					caption(c, "暂不限制")
				}
				seenWords := map[string]int{}
				ui.Row(c).Wrap().Gap(8).Children(func() {
					for _, word := range k.words {
						w := word
						key := ruleChipKey("rule-"+k.title, w, seenWords)
						chip := ui.Row(c.Key(key)).AlignItems(ui.Center).Gap(4).Transition(s.titleWordChipTransition(c)).Children(func() {
							s.wordChip(c, key, w)
							iconButton(c, key+"-remove", "移除条件「"+w+"」", "close", func() { s.setWord(w, wordUnrestricted) }).Size(28, 28).Radius(radiusSmall)
						})
						s.applyReducedAppear(c, key, chipScopeReady, chip)
					}
				})
			})
		}
		seenAliases := map[string]int{}
		for idx, g := range s.Rule.Any {
			aliasIdx := idx
			aliasKey := ruleAliasKey("rule-alias", g, seenAliases)
			aliasBox := ui.Column(c.Key(aliasKey)).Padding(12, 16).Radius(radiusControl).Background(pal.accentWash).Gap(4).Transition(s.titleWordChipTransition(c)).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
					ui.Text(c, "任意一个写法都可以").FontSize(textSize(c, textControl)).FontWeight(500).TextColor(pal.accentInk).Grow(1)
					iconButton(c, aliasKey+"-remove", fmt.Sprintf("移除第%d组写法", aliasIdx+1), "close", func() {
						rule := cloneRule(s.Rule)
						rule.Any = slices.Delete(rule.Any, aliasIdx, aliasIdx+1)
						s.applyRule(rule, "移除任意词组")
					}).Size(28, 28).Radius(radiusSmall)
				})
				ui.Text(c, strings.Join(g, " / ")).FontSize(textSize(c, textMeta)).TextColor(pal.ink)
			})
			s.applyReducedAppear(c, aliasKey, chipScopeReady, aliasBox)
		}
		ui.Field(c.Key("keyword-field"), "标题关键词", func() {
			ui.TextInput(c.Key("keyword"), &s.Keyword).Placeholder("输入标题中的词").FillWidth().MinHeight(inputHeight(c)).Radius(radiusSmall).Background(pal.surface)
		})
		ui.Row(c).Wrap().Gap(8).Children(func() {
			compactSecondary(c, "want-custom", "只要这个词", func() { s.setWord(s.Keyword, wordWant); s.Keyword = "" }).TextColor(pal.accentInk).Disabled(strings.TrimSpace(s.Keyword) == "")
			compactSecondary(c, "avoid-custom", "不要这个词", func() { s.setWord(s.Keyword, wordAvoid); s.Keyword = "" }).TextColor(pal.muted).Disabled(strings.TrimSpace(s.Keyword) == "")
		})
		aliases := ui.CollapsibleBase(c.Key("toggle-aliases"), &s.ShowAliases)
		trigger := aliases.Trigger.Label("添加同义写法").FontSize(textSize(c, textControl)).FontWeight(500).
			TextColor(pal.accentInk).Padding(compactPaddingY, compactPaddingX).Radius(radiusSmall).AlignSelf(ui.Start).Cursor(ui.CursorPointer)
		if trigger.Hovered() {
			trigger.Background(pal.chrome)
		}
		tactile(trigger).Children(func() { ui.Text(c, "添加同义写法") })
		if s.ShowAliases {
			panel := aliases.Panel(func() {
				ui.Field(c.Key("alias-field"), "同义写法", func() {
					ui.TextInput(c.Key("aliases"), &s.AnyDraft).Placeholder("简日内嵌 / CHS").FillWidth().MinHeight(inputHeight(c)).Radius(radiusSmall).Background(pal.surface)
				})
				compactSecondary(c, "add-alias-group", "添加这组写法", s.addAliases).Disabled(strings.TrimSpace(s.AnyDraft) == "")
			}).Gap(8).Transition(s.collapseShiftTransition(c))
			s.applyReducedReveal(c, "rule-aliases-panel", panel)
		} else {
			s.clearReducedReveal("rule-aliases-panel")
		}
		compactQuiet(c, "clear-rules", "重置全部条件", func() { s.applyRule(Rule{}, "重置全部条件"); s.WordOpen = false }).TextColor(pal.muted).AlignSelf(ui.Start)
	})
}

func (s *State) tagChip(c *ui.Context, key, word string) {
	pal := colors(c)
	choice := s.wordChoice(word)
	col, bg := pal.muted, ui.Transparent
	if choice == wordWant {
		col, bg = pal.accentInk, pal.accentWash
	} else if choice == wordAvoid {
		col, bg = pal.muted, pal.sunken
	}
	b := compactQuiet(c, key, word, func() { s.WordAnchor = key; s.WordOpen = true }).
		Label("筛选 "+word).Padding(4, 8).Radius(radiusSmall).Background(bg).TextColor(col).Tooltip("选择只要、不要，或移除条件")
	if choice != wordUnrestricted {
		b.Border(1, pal.line)
	} else if b.Hovered() {
		b.Background(pal.chrome).TextColor(pal.ink)
	}
	if s.WordAnchor == key {
		s.wordPopover(c, b, key, word)
	}
}

func (s *State) wordChip(c *ui.Context, key, word string) {
	pal := colors(c)
	choice := s.wordChoice(word)
	label := word
	col, bg := pal.ink, pal.surface
	if choice == wordWant {
		label = "＋ " + word
		col, bg = pal.accentInk, pal.accentWash
	}
	if choice == wordAvoid {
		label = "− " + word
		col, bg = pal.muted, pal.sunken
	}
	b := compactQuiet(c, key, label, func() { s.WordAnchor = key; s.WordOpen = true }).
		Label("筛选 "+word).Padding(4, 12).Radius(radiusSmall).Border(1, pal.line).Background(bg).TextColor(col).Tooltip("选择只要、不要，或移除条件")
	if s.WordAnchor == key {
		s.wordPopover(c, b, key, word)
	}
}

type wordPopoverOpenKey struct{ key string }

type wordPopoverState struct {
	wasOpen  bool
	openedAt time.Time
	keyboard bool
}

func (s *State) wordPopover(c *ui.Context, anchor ui.Element, key, word string) {
	st := ui.Local(anchor, wordPopoverOpenKey{key: key}, func() wordPopoverState { return wordPopoverState{} })
	if !s.WordOpen {
		st.wasOpen = false
		st.openedAt = time.Time{}
		return
	}
	if !st.wasOpen {
		st.wasOpen = true
		st.openedAt = c.Now()
		st.keyboard = anchor.FocusVisible()
	}
	pal := colors(c)
	choice := s.wordChoice(word)
	selected := choice
	reduced := s.reducedMotion(c)
	resized := s.windowResized
	if resized {
		st.openedAt = time.Time{}
	}
	if s.wordMenuAnchor != key || !reduced {
		s.wordMenu = rowMenuMotionState{}
	}
	s.wordMenuAnchor, s.wordMenuFrame = key, s.viewFrame
	pressedOutside := false
	var popup ui.Element
	ui.PopoverBase(c.Key("word-popup-"+key), anchor, &s.WordOpen, func(panel ui.Element) {
		popup = panel
		pressedOutside = panel.PressedOutside()
		panel.AttachedOrigin().Width(320).Margin(4, 0, 0).Padding(12).Gap(8).Radius(radiusPanel).Background(pal.surface).Border(1, pal.outline).
			Transition(s.selectPopupTransition(c, st.keyboard))
		if reduced {
			s.wordMenu.keyboard = st.keyboard
			s.wordMenu.captureFade(c, panel, st.keyboard, resized)
		}
		ui.Text(c, "筛选「"+word+"」").FontSize(textSize(c, textControl)).FontWeight(500).TextColor(pal.ink).Padding(8, 12)
		ui.RadioGroup(c, func() {
			for idx, option := range []struct {
				label, action string
				choice        wordChoice
				color, bg     ui.Color
			}{
				{"只要包含", "只要含", wordWant, pal.accentInk, pal.accentWash},
				{"不要包含", "不要含", wordAvoid, pal.muted, pal.sunken},
			} {
				o := option
				order := idx
				count := s.countRuleMatchesWithWord(word, o.choice)
				radio := ui.RadioBase(c.Key(fmt.Sprintf("word-choice-%d", o.choice)), &selected, o.choice).
					Label(o.action+"「"+word+"」的").Row().FillWidth().AlignItems(ui.Center).Gap(8).Padding(8, 12).Radius(radiusSmall).Cursor(ui.CursorPointer)
				highlighted := choice == o.choice || radio.Hovered()
				bg := pal.chrome
				if choice == o.choice {
					bg = o.bg
				}
				tactile(radio).Children(func() {
					if highlighted {
						hl := ui.Box(c.Key(fmt.Sprintf("word-hl-%s-%d", key, o.choice))).Absolute().Top(0).Bottom(0).Left(0).Right(0).
							ZIndex(-1).Radius(radiusSmall).Background(bg).
							IgnoreInput(true).AccessHidden(true)
						if !resized && !reduced {
							hl.Transition(ui.ElementTransition{
								Colors:    true,
								Animation: &menuHighlightMotion,
								Match:     menuHighlightMatch{scope: "word-" + key},
							})
						}
					}
					ui.Row(c.Key(fmt.Sprintf("word-body-%s-%d", key, o.choice))).FillWidth().AlignItems(ui.Center).Gap(8).
						Opacity(menuStaggerOpacityWithSpeed(c, st.openedAt, order, st.keyboard, reduced || resized)).Children(func() {
						ui.Text(c, o.label).FontSize(textSize(c, textControl)).FontWeight(500).TextColor(o.color)
						ui.Spacer(c)
						ui.Textf(c, "剩 %d 条", count).FontSize(textSize(c, textMeta)).TextColor(o.color)
					})
				})
				bindRadio(radio, choice == o.choice, func() { s.setWord(word, o.choice) })
			}
		}).Label("标题词条件").Gap(4)
		if choice != wordUnrestricted {
			compactQuiet(c, "unrestrict-word", "不再限制这个词", func() { s.setWord(word, wordUnrestricted) }).
				Label("不再限制「" + word + "」").FillWidth().
				Opacity(menuStaggerOpacityWithSpeed(c, st.openedAt, 2, st.keyboard, reduced || resized))
		}
	})
	if !s.WordOpen {
		if reduced && popup.Valid() {
			popup.Opacity(0).IgnoreInput(true).AccessHidden(true)
		}
		st.wasOpen = false
		st.openedAt = time.Time{}
		if !pressedOutside && anchor.Valid() && !anchor.IsDisabled() {
			anchor.Focus(ui.FocusOptions{PreventScroll: true})
		}
	}
}

func (s *State) quickFilter(c *ui.Context) {
	ui.Column(c).Gap(12).Children(func() {
		ui.Text(c, "点词筛选版本").FontSize(textSize(c, textControl)).FontWeight(500).TextColor(colors(c).ink)
		ui.Row(c).Wrap().Gap(8).Children(func() {
			for i, word := range s.quickWords() {
				s.wordChip(c, fmt.Sprintf("quick-word-%d", i), word)
			}
		})
	})
}

func (s *State) preview(c *ui.Context, embedded bool) {
	pal := colors(c)
	versionMode := s.VersionSetup && !s.Backfill && !s.ViewResources
	manual := versionMode && s.TitleSetup
	insetX := pageInsetX(c)
	previewBlock := func(fn func()) {
		if embedded {
			fn()
			return
		}
		ui.Column(c).Padding(0, insetX, 0, 24).Gap(12).Children(fn)
	}
	previewBlock(func() {
		if versionMode {
			if !manual {
				s.versionSummary(c)
				if s.Rule.Version == nil {
					return
				}
			}
		} else {
			s.quickFilter(c)
			if s.ViewResources {
				expanded := s.ShowViewRuleEditor || s.Suggestions
				textLabel, accessLabel := "临时筛选条件", "▸ 临时筛选条件"
				if expanded {
					textLabel, accessLabel = "收起临时筛选", "▾ 收起临时筛选"
				}
				suggestion := &s.resourceSuggestionMotion
				suggestion.toggle = s.disclosureToggle(c, "toggle-view-rule-editor", textLabel, accessLabel, expanded, true, pal.muted, func() {
					if s.Suggestions {
						s.Suggestions = false
						s.ShowViewRuleEditor = false
						return
					}
					s.ShowViewRuleEditor = !s.ShowViewRuleEditor
				}).AlignSelf(ui.Start)
				if s.Suggestions {
					s.clearReducedReveal("view-rule-editor-panel")
					panel := ui.Column(c.Key("view-suggestions-panel")).FillWidth().Padding(16, 20).Radius(radiusControl).Background(pal.surface).Border(1, pal.line).
						Children(func() {
							s.titlePreferences(c)
						})
					suggestion.capture(c, panel, s.reducedMotion(c), s.windowResized)
				} else if s.ShowViewRuleEditor {
					s.clearReducedReveal("view-suggestions-panel")
					panel := ui.Column(c.Key("view-rule-editor-panel")).FillWidth().Padding(16, 20).Radius(radiusControl).Background(pal.surface).Border(1, pal.line).
						Transition(s.collapseShiftTransition(c)).Children(func() {
						s.ruleEditor(c)
					})
					s.applyReducedReveal(c, "view-rule-editor-panel", panel)
				} else {
					s.clearReducedReveal("view-suggestions-panel")
					s.clearReducedReveal("view-rule-editor-panel")
				}
			}
		}
	})
	if versionMode && !manual && s.Rule.Version == nil {
		return
	}
	n, eps, _ := s.matchSummary()
	matches := s.matchingResources()
	choices, byEpisode := s.episodeChoices(matches)
	resourceList := s.resourceListSnapshot()
	previewBlock(func() {
		ui.Row(c).Wrap().AlignItems(ui.Center).Gap(12).Children(func() {
			ui.Textf(c, "匹配 %d 条", n).FontSize(textSize(c, textBody)).FontWeight(500).TextColor(pal.accentInk).ContentTransition(ui.ContentTransition{Numeric: true, Animation: &contentMotion})
			caption(c, fmt.Sprintf("覆盖 %d 集，%s", eps, resourceSizes(matches)))
			if len(s.UndoFilters) > 0 {
				var undoBtn ui.Element
				undoBtn = compactQuiet(c, "undo-filter", "撤销上一步", func() {
					s.resourceFilterKeyboard = undoBtn.FocusVisible()
					s.undoFilter()
				}).Tooltip("撤销"+s.UndoFilters[len(s.UndoFilters)-1].Action+" ("+s.undoShortcutLabel()+")").
					KeyShortcuts(s.primaryShortcutMod(), ui.KeyZ).TextColor(pal.accentInk)
			}
			if len(s.RedoFilters) > 0 {
				var redoBtn ui.Element
				redoBtn = compactQuiet(c, "redo-filter", "重做筛选", func() {
					s.resourceFilterKeyboard = redoBtn.FocusVisible()
					s.redoFilter()
				}).Tooltip("重做" + s.RedoFilters[len(s.RedoFilters)-1].Action + " (" + s.redoShortcutLabel() + ")").TextColor(pal.accentInk)
				if !s.isDarwin() {
					redoBtn.KeyShortcuts(ui.Ctrl, ui.KeyY)
				}
				redoBtn.KeyShortcuts(s.primaryShortcutMod()|ui.Shift, ui.KeyZ)
			}
		})
		if s.FilterFeedback != "" {
			fb := ui.Box(c.Key("preview-filter-feedback")).FillWidth().Transition(s.collapseShiftTransition(c)).Children(func() {
				ui.Text(c, s.FilterFeedback).FontSize(textSize(c, textMeta)).TextColor(pal.ink).ContentTransition(s.contentTextTransition(c))
			})
			s.applyReducedReveal(c, "preview-filter-feedback", fb)
		} else {
			s.clearReducedReveal("preview-filter-feedback")
		}
		if n == 0 {
			message := "没有资源符合这些条件。"
			if len(s.resources()) == 0 {
				message = "这组暂无已发布资源，开启追番后将按条件检查后续更新。"
			}
			warn := ui.Box(c.Key("preview-zero-matches")).FillWidth().Transition(s.collapseShiftTransition(c)).Children(func() {
				ui.Text(c, message).FontSize(textSize(c, textMeta)).TextColor(pal.warningInk).Padding(12, 16).Background(pal.warningWash).Radius(radiusControl).LineHeight(1.5)
			})
			s.applyReducedReveal(c, "preview-zero-matches", warn)
		} else {
			s.clearReducedReveal("preview-zero-matches")
		}
		if !s.Editing && !manual {
			selected, _ := s.selected()
			all := ui.CheckOff
			switch {
			case len(selected) > 0 && len(selected) == len(choices):
				all = ui.CheckOn
			case len(selected) > 0:
				all = ui.CheckMixed
			}
			label := "全选匹配资源"
			if s.selectsOnePerEpisode() {
				label = "全选符合条件的集数"
			}
			ui.Row(c).AlignItems(ui.Center).Children(func() {
				ui.CheckboxState(c.Key("select-all"), &all, label).FontSize(textSize(c, textControl)).Disabled(n == 0).OnChange(func() {
					for _, resource := range choices {
						s.setResourceChecked(resource, all == ui.CheckOn)
					}
				})
				ui.Spacer(c)
				compactQuiet(c, "select-none", "清空选择", func() {
					for _, r := range s.resources() {
						s.Checked[r.ID] = false
					}
				}).TextColor(pal.muted)
			})
		}
	})
	var resourceViewport ui.Rect
	renderRows := func() {
		visible, dupCounts, ids := s.previewResourceRows(manual, byEpisode)
		labels := s.resourceListCache.rowLabels
		motion := &s.resourceListMotion
		if (motion.frame != s.viewFrame && motion.frame+1 != s.viewFrame) || s.resourceListAnimeID != s.AnimeID {
			*motion = downloadListMotion{}
			s.resourceListAnimeID, s.resourceEpisodeAnchor, s.resourceFilterFocus = s.AnimeID, "", ""
		}
		duration := gridSearchDuration
		if s.resourceFilterKeyboard {
			duration = gridKeyboardReflowDuration
		}
		motion.sync(c, s.viewFrame, s.resourceFilterKey(), s.Group, ids, duration, 0, s.reducedMotion(c), s.windowResized)
		motion.ownsSearchExits = true
		s.resourceFilterKeyboard = false
		rowsHost := ui.Column(c.Key("resource-rows-host")).FillWidth().Gap(0)
		motion.measureClipTop(rowsHost)
		rowsHost.Children(func() {
			s.mountResourceRows(c, rowsHost, ids, false, func(i int) ui.Element {
				res := visible[i]
				ok, reason := resourceList.match(res, s.Rule)
				return s.resourceRow(c, res, labels[i], ok, reason, byEpisode[res.Episode].ID == res.ID, dupCounts[res.Episode], resourceViewport, motion)
			})
			if motion != nil {
				s.resourceFilterFocus = ""
			}
			if len(visible) == 0 && len(resourceList.sorted) > 0 {
				empty := func() {
					var clearBtn ui.Element
					clearBtn = s.empty(c, "没有符合筛选的资源", "清除筛选查看全部资源。", "清除筛选", func() {
						if clearBtn.FocusVisible() {
							s.resourceFilterKeyboard = true
							s.resourceFilterFocus = "only-matches"
						}
						s.clearPreviewFilters()
					})
				}
				if motion != nil {
					host := ui.Column(c.Key("detail-preview-empty")).Grow(1).FillWidth().Background(pal.canvas)
					motion.capture("empty", "", host, nil)
					host.Children(empty)
				} else {
					s.listEmptyHost(c, "detail-preview-empty", "detail-preview-empty", true, empty)
				}
			} else {
				s.clearReducedReveal("detail-preview-empty")
			}
		})
	}
	if embedded {
		ui.Column(c).Padding(0, 0, 24).Children(renderRows)
	} else {
		sc := ui.Scroll(c.Key("resources")).TrackScroll(&s.ResourceScroll).Grow(1).MinHeight(0).Padding(0, insetX, 48, 24)
		resourceViewport = sc.Bounds()
		sc.Children(renderRows)
		s.measureResourceRows(c, sc)
		if s.resourceListMotion.frame == s.viewFrame {
			s.resourceListMotion.measureViewport(sc)
			s.resourceListMotion.paint(c, "resource-list-motion", true)
		}
	}
}

func (s *State) previewResources() []Resource {
	return s.resourceListSnapshot().sorted
}

func episodeNumber(episode string) (float64, bool) {
	if episode == "" {
		return 0, false
	}
	value, err := strconv.ParseFloat(episode, 64)
	return value, err == nil
}

const unknownEpisodeLabel = "未识别集数"

func releaseLabel(episode, title string) string {
	if strings.TrimSpace(episode) != "" {
		return episodeLabel(episode)
	}
	return core.ParseReleaseContent(title).Label
}

func releaseLabelOrUnknown(episode, title string) string {
	return cmp.Or(releaseLabel(episode, title), unknownEpisodeLabel)
}

func episodeLabel(episode string) string {
	episode = strings.TrimSpace(episode)
	if episode == "" {
		return unknownEpisodeLabel
	}
	if number, err := strconv.ParseInt(episode, 10, 64); err == nil && number >= 0 {
		return fmt.Sprintf("第 %d 集", number)
	}
	return "第 " + episode + " 集"
}

type downloadLookup struct {
	byHash, byResource map[string]int
	byAnime            map[string][]int
}

func indexDownloads(downloads []Download) downloadLookup {
	lookup := downloadLookup{
		byHash:     make(map[string]int, len(downloads)),
		byResource: make(map[string]int, len(downloads)),
		byAnime:    make(map[string][]int),
	}
	for i, d := range downloads {
		lookup.byAnime[d.AnimeID] = append(lookup.byAnime[d.AnimeID], i)
		if _, exists := lookup.byHash[d.ID]; !exists {
			lookup.byHash[d.ID] = i
		}
		if _, exists := lookup.byResource[d.ResourceID]; !exists {
			lookup.byResource[d.ResourceID] = i
		}
	}
	return lookup
}

func (s *State) downloadForResource(r Resource) (Download, int, bool) {
	if s.downloadLookup.byHash != nil {
		if hash := s.resourceHashes[r.ID]; hash != "" {
			if i, ok := s.downloadLookup.byHash[hash]; ok {
				return s.Downloads[i], i, true
			}
		}
		if i, ok := s.downloadLookup.byResource[r.ID]; ok {
			return s.Downloads[i], i, true
		}
		return Download{}, 0, false
	}
	if hash := s.resourceHashes[r.ID]; hash != "" {
		for i, d := range s.Downloads {
			if d.ID == hash {
				return d, i, true
			}
		}
	}
	for i, d := range s.Downloads {
		if d.ResourceID == r.ID {
			return d, i, true
		}
	}
	return Download{}, 0, false
}

func (s *State) resourceRow(c *ui.Context, r Resource, labels resourceRowLabels, ok bool, reason string, episodeChoice bool, dupCount int, viewport ui.Rect, motion *downloadListMotion) ui.Element {
	pal := colors(c)
	on := s.Checked[r.ID] && ok
	working := on || s.ActiveTitleRow == r.ID || (s.WordOpen && strings.HasPrefix(s.WordAnchor, "tag-"+r.ID+"-"))
	transition := s.resourceRowTransition()
	if motion != nil && motion.duration > 0 {
		transition = ui.ElementTransition{Duration: -1}
	}
	row := ui.Column(c.Key("resource-"+r.ID)).Padding(16, 12).Gap(8).Radius(radiusControl).BorderWidth(0, 0, 1, 0).BorderColor(pal.line).Transition(transition)
	if motion != nil {
		row.Background(pal.canvas)
		motion.capture(r.ID, "", row, nil)
	}
	if row.Hovered() {
		row.Background(pal.chrome)
	}
	row.Children(func() {
		ui.Row(c).Wrap().AlignItems(ui.Center).Gap(controlGap).Children(func() {
			if !s.Editing && !(s.VersionSetup && s.TitleSetup) {
				pickKey := labels.pickKey
				pick := ui.Checkbox(c.Key(pickKey), &on, "").Label(labels.pickLabel).Disabled(!ok).OnChange(func() { s.setResourceChecked(r, on) })
				if motion != nil {
					motion.bindAction(pickKey, pick, func() { s.setResourceChecked(r, !on) })
				}
			}
			ui.Text(c, labels.episode).FontSize(textSize(c, textBody)).FontWeight(500).TextColor(pal.ink)
			if s.isNewRelease(r.Title) {
				statusPill(c, "新", pal.accentInk, pal.accentWash)
			}
			if s.Suggestions && s.SuggestedResource.ID == r.ID {
				statusPill(c, "正在参考", pal.accentInk, pal.accentWash)
			}
			if dupCount > 1 && ok {
				count := dupCount
				ep := r.Episode
				fg, bg := pal.warningInk, pal.warningWash
				label := fmt.Sprintf("本集匹配 %d 条", count)
				if s.EpisodeFilter == r.Episode {
					fg, bg = pal.accentInk, pal.accentWash
				}
				if s.selectsOnePerEpisode() {
					label = fmt.Sprintf("本集匹配 %d 个版本 · 换一个", count)
					if s.EpisodeFilter == ep {
						label = "返回全部集数"
					}
				}
				if !s.selectsOnePerEpisode() || episodeChoice {
					var filter ui.Element
					key := labels.filterKey
					toggle := func() {
						if motion != nil {
							s.resourceEpisodeAnchor = r.ID
							s.resourceFilterKeyboard = filter.FocusVisible()
							s.resourceFilterFocus = r.ID
						}
						s.toggleEpisodeFilter(ep)
					}
					filter = compactQuiet(c, key, label, toggle).TextColor(fg).Background(bg).Padding(4, 8)
					if motion != nil {
						motion.bindAction(key, filter, toggle)
						s.bindResourceFilterFocus(r.ID, filter)
					}
				}
			}
			if d, idx, found := s.downloadForResource(r); found {
				switch {
				case d.Failed:
					statusPill(c, "失败", pal.warningInk, pal.warningWash)
				case d.Progress < 1 && d.Stopped:
					caption(c, "已停止")
				case d.Progress < 1 && d.Paused:
					caption(c, "已暂停")
				case d.Queued:
					caption(c, "排队中")
				case d.Progress < 1:
					statusPill(c, fmt.Sprintf("下载中 %d%%", int(d.Progress*100)), pal.accentInk, pal.accentWash)
				default:
					caption(c, "已有任务")
				}
				if d.Progress >= 1 && !d.Failed {
					intentGroupIn(c, row, viewport, working, func() {
						compactQuiet(c, "play-resource-"+r.ID, s.taskLabel(d.ID, playAction, "播放"), func() { s.playDownload(idx) }).Label("播放 " + r.ID).TextColor(pal.accentInk).Disabled(s.taskBusy(d.ID))
						compactQuiet(c, "open-resource-folder-"+r.ID, "打开文件夹", func() {
							if s.OpenFolder != nil {
								s.OpenFolder(d.Folder)
							}
						}).Label("打开文件夹 " + r.ID).TextColor(pal.accentInk).Disabled(s.exclusiveBusy() || s.OpenFolder == nil)
					})
				}
			}
			ui.Spacer(c)
			caption(c, labels.size)
		})
		if s.VersionSetup && s.TitleSetup {
			s.originalTitle(c, r)
		} else {
			ui.Text(c, r.Title).FontSize(textSize(c, textBody)).FontWeight(400).LineHeight(1.5).Selectable().TextColor(pal.ink)
		}
		published := r.Published
		if published == "" {
			published = "发布时间未知"
		}
		caption(c, published)
		if !s.VersionSetup {
			ui.Row(c).Wrap().AlignItems(ui.Center).Gap(8).Children(func() {
				if !s.ViewResources {
					for i, word := range r.Tokens {
						s.tagChip(c, fmt.Sprintf("tag-%s-%d", r.ID, i), word)
					}
				} else {
					caption(c, reason)
				}
				ui.Spacer(c)
				intentGroupIn(c, row, viewport, working, func() {
					var button, label ui.Element
					button, label = compactQuietLabel(c, "suggest-"+r.ID, resourceSuggestionLabel, func() {
						if s.ViewResources {
							font := ui.Font{Family: c.Theme().Font, Size: textSize(c, textControl), Weight: 500}
							s.resourceSuggestionMotion.begin(r.ID, button, label, font, pal.accentInk)
						}
						s.WordOpen = false
						s.SuggestedResource = r
						s.Suggestions = true
						s.ResourceScroll = ui.ScrollState{}
					})
					button.Label(resourceSuggestionLabel + " " + r.ID).TextColor(pal.accentInk)
					if s.ViewResources && s.resourceSuggestionMotion.id == r.ID {
						motion := &s.resourceSuggestionMotion
						motion.trigger, motion.triggerText = button, label
						if !motion.start.IsZero() {
							label.TextColor(ui.Transparent)
						}
					}
				})
			})
		}
		if !s.ViewResources {
			caption(c, reason)
		}
	})
	return row
}

func (s *State) resourceDownloadBadges(c *ui.Context, r Resource, d Download, idx int) {
	pal := colors(c)
	switch {
	case d.Failed:
		statusPill(c, "失败", pal.warningInk, pal.warningWash)
	case d.Progress < 1 && d.Stopped:
		caption(c, "已停止")
	case d.Progress < 1 && d.Paused:
		caption(c, "已暂停")
	case d.Queued:
		caption(c, "排队中")
	case d.Progress < 1:
		statusPill(c, fmt.Sprintf("下载中 %d%%", int(d.Progress*100)), pal.accentInk, pal.accentWash)
	default:
		caption(c, "已有任务")
	}
	if d.Progress >= 1 && !d.Failed {
		compactQuiet(c, "play-resource-"+r.ID, s.taskLabel(d.ID, playAction, "播放"), func() { s.playDownload(idx) }).Label("播放 " + r.ID).TextColor(pal.accentInk).Disabled(s.taskBusy(d.ID))
		compactQuiet(c, "open-resource-folder-"+r.ID, "打开文件夹", func() {
			if s.OpenFolder != nil {
				s.OpenFolder(d.Folder)
			}
		}).Label("打开文件夹 " + r.ID).TextColor(pal.accentInk).Disabled(s.exclusiveBusy() || s.OpenFolder == nil)
	}
}

func (s *State) detailFooter(c *ui.Context, embedded bool) {
	focused := s.focusedVersionSetup()
	pickingFirstGroup := s.Group < 0 && !s.DetailLoading && s.DetailError == "" && s.hasSelectableGroup()
	if pickingFirstGroup || (s.ChoosingGroup && focused) {
		return
	}
	changingGroup := s.ChoosingGroup && s.hasGroup()
	pal := colors(c)
	var plan submissionPlan
	if s.detailPreviewReady() {
		plan = s.planSubmission()
	}
	resources := plan.New
	_, height := c.Size()
	centeredWidth := float32(0)
	if focused {
		centeredWidth = 760
	} else if s.ViewResources {
		centeredWidth = 840
	}
	allRecognizedEpisodes := len(resources) > 0
	for _, r := range resources {
		if r.Episode == "" {
			allRecognizedEpisodes = false
			break
		}
	}
	render := func() {
		outer := ui.Column(c).FillWidth().Background(pal.canvas).BorderWidth(1, 0, 0, 0).BorderColor(pal.line)
		if embedded {
			outer.Padding(16, 0, 8)
		} else {
			outer.Padding(16, pageInsetX(c), 16)
		}
		if centeredWidth > 0 && !embedded {
			outer.AlignItems(ui.Center)
		}
		outer.Children(func() {
			content := ui.Column(c).FillWidth().Gap(8)
			if centeredWidth > 0 && !embedded {
				content.MaxWidth(centeredWidth)
			}
			content.Children(func() {
				ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(16).Children(func() {
					ui.Column(c).Grow(1).MinWidth(0).Gap(8).Children(func() {
						showFocusedSummary := focused && s.detailReady() && s.canSaveDetailRule() && allRecognizedEpisodes
						if showFocusedSummary {
							pillText := fmt.Sprintf("%d 集 · %s", len(resources), resourceSizes(resources))
							pillFont := ui.Font{Family: c.Theme().Font, Size: textSize(c, textControl), Weight: 600, Features: "tnum"}
							textW, _ := ui.ShapeText(pillText, pillFont, 0).Size()
							pillW := float32(int(textW)) + 16
							if textW > float32(int(textW)) {
								pillW++
							}
							ui.Row(c).Wrap().AlignItems(ui.Center).Gap(8).Children(func() {
								// Weight 600 (YaHei Bold + Geist SemiBold) with whole-pixel pill width and
								// integer line height (14*1.5=21px) keeps strokes solid on 1x DPI Windows ClearType.
								ui.Row(c).Width(pillW).AlignItems(ui.Center).
									Background(pal.sunken).Radius(radiusSmall).Padding(4, 8).Children(func() {
									tabular(ui.Text(c, pillText)).
										FontSize(textSize(c, textControl)).FontWeight(600).LineHeight(1.5).
										TextColor(pal.ink).ContentTransition(s.contentTextTransition(c))
								})
								ui.Text(c, "并自动追后续更新").
									FontSize(textSize(c, textControl)).FontWeight(600).LineHeight(1.5).
									TextColor(pal.ink)
							})
						} else {
							title := fmt.Sprintf("本次下载 %d 个资源，%s", len(resources), resourceSizes(resources))
							if len(resources) == 0 {
								title = "本次不下载，只追后续更新"
							}
							if s.Editing {
								title = "保存后，只下载以后发布的资源"
							}
							if s.Backfill {
								title = fmt.Sprintf("本次下载 %d 个资源，%s", len(resources), resourceSizes(resources))
								if len(resources) == 0 {
									title = "请选择要下载的已有资源"
									if plan.Incomplete+plan.Completed+plan.Failed > 0 {
										title = "所选资源已有下载任务"
									}
								}
							}
							if changingGroup {
								title = "当前字幕组：" + s.Groups[s.Group]
							} else if !s.detailReady() {
								title = "请先加载字幕组和资源"
								if s.HistoryLoading && s.HistoryPreviewOnly {
									title = "正在加载完整剧集…"
								}
							} else if !s.canSaveDetailRule() {
								title = "选好版本后即可追番"
								if s.TitleSetup {
									title = "选择参考资源或添加标题条件后即可追番"
								}
							}
							ui.Text(c, title).FontSize(textSize(c, textControl)).FontWeight(600).TextColor(pal.ink).LineHeight(1.5).
								ContentTransition(s.contentTextTransition(c))
						}
						if plan.Incomplete+plan.Completed+plan.Failed > 0 {
							existing := ui.Box(c.Key("detail-footer-existing")).FillWidth().Transition(s.collapseShiftTransition(c)).Children(func() {
								caption(c, fmt.Sprintf("已有任务：未完成 %d 个，已完成 %d 个，失败 %d 个", plan.Incomplete, plan.Completed, plan.Failed)).
									ContentTransition(s.contentTextTransition(c))
							})
							s.applyReducedReveal(c, "detail-footer-existing", existing)
						} else {
							s.clearReducedReveal("detail-footer-existing")
						}
						mono(caption(c, "保存到："+s.targetFolder()))
					})
					if changingGroup {
						var cancel ui.Element
						cancel = secondary(c, "cancel-choose-group", "取消更换", func() {
							s.closeDetailGroupPicker(cancel.FocusVisible())
						})
						return
					}
					label := "下载并追番"
					if len(resources) == 0 {
						label = "开启自动追番"
					}
					if s.Editing {
						label = "保存追番条件"
					}
					if s.Backfill {
						label = "下载选中资源"
					}
					label = s.actionLabel(followButtonKey, label)
					if plan.Failed > 0 {
						quiet(c, "submission-recovery", "查看失败任务", func() {
							s.WordOpen, s.Suggestions = false, false
							s.DownloadFilter = downloadsFailed
							s.DownloadSearch = ""
							s.DownloadScroll = ui.ScrollState{}
							s.downloadQueueList = ui.ListState{}
							s.enterPage("downloads")
						}).Disabled(s.exclusiveBusy())
					}
					if s.Editing {
						compactQuiet(c, "begin-backfill", "下载已有资源", s.beginBackfill).TextColor(pal.accentInk).Disabled(!s.detailReady() || s.Busy)
					}
					disabled := !s.canSaveDetailRule() || s.Busy || (s.Backfill && len(resources) == 0)
					cta := primaryControl(c, followButtonKey).Label(label).MinWidth(136).
						Padding(8, controlPaddingX).Disabled(disabled)
					if disabled {
						cta.Opacity(0.45)
					}
					cta.Children(func() {
						ui.Text(c, label).
							FontSize(textSize(c, textControl)).FontWeight(600).LineHeight(1.5).
							ContentTransition(s.contentTextTransition(c))
					}).OnClick(s.commit)
				})
				if s.Backfill {
					if sub, ok := s.subscription(s.EditID); ok && sub.Paused {
						caption(c, "追番已暂停；现在只会排队，恢复追番后开始下载。")
					}
				}
			})
		})
	}
	if embedded {
		ui.Column(c).Children(render)
		return
	}
	ui.Scroll(c.Key("detail-footer")).MaxHeight(height * .32).MinHeight(0).Children(render)
}

func (s *State) openFollowRemoval(sub Subscription, key string, origin ui.Rect, keyboard bool) {
	prompt := &followRemoval{id: sub.ID, title: s.anime(sub.AnimeID).Title, group: sub.GroupName}
	var indices []int
	episodes := make(map[string]bool)
	for i, d := range s.Downloads {
		if d.removalOwner == sub.ID {
			prompt.hashes = append(prompt.hashes, d.ID)
			indices = append(indices, i)
			if d.Episode != "" {
				episodes[d.Episode] = true
			}
		}
	}
	if len(indices) == 0 {
		s.removeSubscription(sub.ID)
		return
	}
	prompt.summary = fmt.Sprintf("%d 个任务", len(indices))
	if len(episodes) == len(indices) {
		prompt.summary = fmt.Sprintf("%d 集", len(indices))
	}
	if _, done, unknown, overflow := s.downloadGroupSizes(indices); !overflow && unknown == 0 && done > 0 {
		prompt.summary += " · 约 " + byteSizeText(done)
	}
	s.beginModalDialog(&s.removeDialogNav, key, origin, keyboard)
	s.RemovePrompt, s.removeFollow = true, prompt
}

func (s *State) openDownloadGroupRemoval(animeID, key string, button ui.Element) {
	batch := &downloadGroupRemoval{animeID: animeID}
	for _, d := range s.Downloads {
		if d.AnimeID == animeID && downloadInQueue(d) {
			batch.ids = append(batch.ids, d.ID)
		}
	}
	if len(batch.ids) == 0 {
		return
	}
	s.beginModalDialog(&s.removeDialogNav, key, button.Bounds(), button.FocusVisible())
	s.RemovePrompt, s.RemoveID, s.removeGroup = true, "", batch
}

func (s *State) fileConflictAction(c *ui.Context, download Download, key string) ui.Element {
	var button ui.Element
	button = rowAction(c, key, s.taskLabel(download.ID, retryAction, "处理文件冲突"), func() {
		s.beginModalDialog(&s.removeDialogNav, key, button.Bounds(), button.FocusVisible())
		s.RemovePrompt, s.RemoveID = true, download.ID
	}).Label("处理文件冲突 " + download.ID).Disabled(s.taskBusy(download.ID))
	if s.removeDialogNav.triggerKey == key && button.InView() && !button.IsDisabled() {
		s.removePanelMotion.returnTo = button.Bounds()
		s.restoreModalDialogFocus(&s.removeDialogNav, s.RemovePrompt, key, button)
	}
	return button
}

func (s *State) removeDialog(c *ui.Context) {
	batch := s.removeGroup
	follow := s.removeFollow
	var d Download
	index := -1
	if s.RemovePrompt && batch == nil && follow == nil {
		index = slices.IndexFunc(s.Downloads, func(d Download) bool { return d.ID == s.RemoveID })
		if index >= 0 {
			d = s.Downloads[index]
		} else {
			s.RemovePrompt = false
		}
	}
	open := s.RemovePrompt
	var measured measuredModalPanel
	if strings.HasPrefix(s.removeDialogNav.triggerKey, "remove-") ||
		strings.HasPrefix(s.removeDialogNav.triggerKey, downloadHistoryMenuPrefix) ||
		strings.HasPrefix(s.removeDialogNav.triggerKey, episodeMenuPrefix) {
		measured = measuredModalPanel{motion: &s.removePanelMotion, pointerDuration: panelMotion.Spring.Duration, keyboardDuration: libraryKeyboardMotion.Spring.Duration}
	}
	manualRetry := batch == nil && (d.NeedsManualRetry || d.TransferConflict)
	canDeleteConflict := manualRetry && d.UnownedFile && d.ConflictPath != ""
	pal := colors(c)
	dismiss := func() {
		s.RemovePrompt, s.RemoveID, s.removeGroup, s.removeFollow = false, "", nil, nil
		s.closeModalDialog(&s.removeDialogNav)
	}
	s.modalDialogHost(c, "remove", &s.removeDialogNav, open, dismiss, func(backdrop, panel ui.Element, panelTransition ui.ElementTransition) {
		s.dialogContentWithFooterTransition(c, backdrop, panel, "remove", "remove-content", 480, radiusSheet, panelTransition, func() {
			if follow != nil {
				pageTitle(c, "取消追番？")
				ui.Column(c).Gap(4).Children(func() {
					heading(c, follow.title)
					if follow.group != "" {
						caption(c, follow.group)
					}
				})
				ui.Column(c).Gap(8).Children(func() {
					ui.Row(c).Wrap().AlignItems(ui.Center).Gap(8).Children(func() {
						ui.Checkbox(c.Key("delete-follow-files"), &follow.deleteFiles, "同时删除本地文件").Disabled(s.Busy)
						caption(c, follow.summary)
					})
					if follow.deleteFiles {
						ui.Text(c, "本地文件将永久删除，无法恢复。").FontSize(textSize(c, textMeta)).TextColor(pal.errorInk).LineHeight(1.5)
					}
				})
				return
			}
			title, animeID, detail := "删除任务和文件？", d.AnimeID, d.Title
			if manualRetry {
				title = "处理文件冲突"
				detail = "目标文件已被其他下载任务占用。"
				if d.UnownedFile {
					detail = "保存位置已有同名文件。"
					if d.ConflictPath == "" {
						detail = "保存位置已有同名文件。重试可重新检查冲突。"
					}
				}
			}
			if batch != nil {
				title, animeID = "批量删除任务和文件？", batch.animeID
				detail = fmt.Sprintf("将删除此番剧在当前下载中的 %d 个任务，包括筛选或搜索隐藏的任务。", len(batch.ids))
			}
			pageTitle(c, title)
			heading(c, s.anime(animeID).Title)
			ui.Column(c).Gap(8).Children(func() {
				ui.Text(c, detail).FontSize(textSize(c, textBody)).TextColor(pal.ink).LineHeight(1.5)
				if !manualRetry {
					ui.Text(c, "已下载文件会一并删除，无法恢复。").FontSize(textSize(c, textMeta)).TextColor(pal.errorInk).LineHeight(1.5)
					return
				}
				if d.Error != "" && d.ConflictPath == "" {
					caption(c, d.Error)
				}
				if d.Folder != "" {
					caption(c, "保存位置："+d.Folder)
					secondary(c, "open-conflict-folder", "打开保存文件夹", func() {
						s.OpenFolder(d.Folder)
					}).AlignSelf(ui.Start).Disabled(s.exclusiveBusy() || s.OpenFolder == nil)
				}
				if canDeleteConflict {
					ui.Text(c, "冲突文件："+d.ConflictPath).FontSize(textSize(c, textMeta)).TextColor(pal.ink).LineHeight(1.5)
				}
			})
			if canDeleteConflict {
				ui.Column(c).FillWidth().Gap(8).Children(func() {
					ui.Text(c, "删除冲突文件后无法恢复。").FontSize(textSize(c, textMeta)).TextColor(pal.errorInk).LineHeight(1.5)
					destructive(c, "redownload-after-conflict", "删除并重新下载", func() {
						dismiss()
						s.deleteConflictAndRetry(d)
					}).Label("确认删除冲突文件并重新下载").AlignSelf(ui.Start).Disabled(s.Busy)
				})
			}
		}, func() {
			if follow != nil {
				back := quiet(c, "keep-follow", "返回", dismiss).Label("返回")
				s.focusModalInitial(&s.removeDialogNav, back)
				if follow.deleteFiles {
					destructive(c, "confirm-unfollow-delete", "取消追番并删除", func() {
						dismiss()
						s.removeFollowAndFiles(follow)
					}).Disabled(s.Busy)
				} else {
					primary(c, "confirm-unfollow", "取消追番", func() {
						dismiss()
						s.removeSubscription(follow.id)
					}).Label("确认取消追番").Disabled(s.Busy)
				}
				return
			}
			if manualRetry {
				secondary(c, "keep-existing-file", "保留文件，移除任务", func() {
					dismiss()
					s.removeDownload(d.ID, false)
				}).Disabled(s.Busy)
				ui.Spacer(c)
			}
			keepBtn := quiet(c, "keep-download", "取消", dismiss).Label("取消")
			s.focusModalInitial(&s.removeDialogNav, keepBtn)
			if batch != nil {
				label := fmt.Sprintf("删除 %d 个任务和文件", len(batch.ids))
				destructive(c, "confirm-remove-download-group", label, func() {
					s.downloadReflowKeyboard = s.removeDialogNav.keyboard
					dismiss()
					s.removeDownloadGroup(batch)
				}).Label("确认" + label).Disabled(s.Busy)
				return
			}
			if manualRetry {
				primary(c, "retry-file-conflict", "重试", func() {
					dismiss()
					s.retryDownload(index)
				}).Label("重试").Disabled(s.taskBusy(d.ID))
				return
			}
			destructive(c, "confirm-redownload", "删除并重新下载", func() {
				dismiss()
				s.removeDownload(d.ID, true)
			}).Label("确认删除并重新下载").Disabled(s.Busy)
			destructive(c, "confirm-remove-download", "删除任务和文件", func() {
				dismiss()
				s.removeDownload(d.ID, false)
			}).Label("确认删除任务和文件").Disabled(s.Busy)
		}, measured.motion != nil && measured.motion.managed)
	}, measured)
}

func resourceSizes(resources []Resource) string {
	known, unknown := int64(0), 0
	for _, r := range resources {
		if bytes := sizeBytes(r.Bytes, r.MB); bytes > 0 {
			if known > int64(^uint64(0)>>1)-bytes {
				return "总大小超出可显示范围"
			}
			known += bytes
		} else {
			unknown++
		}
	}
	if unknown == 0 {
		return byteSizeText(known)
	}
	if known == 0 {
		return fmt.Sprintf("%d 条大小未知", unknown)
	}
	return fmt.Sprintf("已知大小 %s，另有 %d 条大小未知", byteSizeText(known), unknown)
}

func joinWords(words []string) string {
	if len(words) == 0 {
		return "不限制"
	}
	return strings.Join(words, "、")
}

func (s *State) hasRetryableChecks() bool {
	for _, sub := range s.Subscriptions {
		if sub.CheckFailed && !sub.Paused {
			return true
		}
	}
	return false
}

func (s *State) retryableChecks() []string {
	var pending []string
	for _, sub := range s.Subscriptions {
		if sub.CheckFailed && !sub.Paused {
			pending = append(pending, sub.ID)
		}
	}
	return pending
}

func (s *State) following(c *ui.Context, sidebar ui.Element, watch watchSummaries, unwatchedTotal int) {
	s.followDetailNav.newResources = ui.Element{}
	var returnPoster ui.Element
	defer func() {
		s.restoreLibraryPosterFocus(c, returnPoster, sidebar)
		s.restoreFollowDetailFocus(c, returnPoster, sidebar)
	}()
	pal := colors(c)
	insetX := pageInsetX(c)
	topPad := float32(36)
	if textScale(c) > 1.5 {
		topPad = 24
	}
	renderToolbar := func() {
		title := pageTitle(c, followingTitle)
		if textScale(c) > 1 {
			s.followingTitle.pageTitle(title)
		}
		ui.Row(c).Wrap().AlignItems(ui.Center).Gap(12).Children(func() {
			sf := applyControlShadow(c, ui.SearchField(c.Key("follow-search"), &s.FollowSearch)).Label("搜索追番").Placeholder("搜索已追番剧").Width(240).MinHeight(inputHeight(c)).Radius(radiusSmall).Background(pal.surface).OnChange(func() {
				s.followSearchChanged = true
				s.resetFollowScroll()
			})
			if s.focusSearch {
				sf.Focus()
				s.focusSearch = false
			}
			filterLabels := []string{watchText.filterAll, watchText.filterUnwatched}
			if unwatchedTotal > 0 {
				filterLabels[1] = fmt.Sprintf("%s %d", watchText.filterUnwatched, unwatchedTotal)
			}
			filterIdx := 0
			if s.FollowOnlyUnwatched {
				filterIdx = 1
			}
			s.glidingSegmentedWithInput(c, "follow-filter", "追番筛选", filterIdx, filterLabels, followFilterMatch{}, false, func(idx int, keyboard bool) {
				target := idx == 1
				if s.FollowOnlyUnwatched != target {
					if target {
						s.FollowFilterDirection = 1
					} else {
						s.FollowFilterDirection = -1
					}
					s.followFilterKeyboard = keyboard
					s.FollowOnlyUnwatched = target
					s.resetFollowScroll()
				}
			})
			ui.Spacer(c)
			if s.hasRetryableChecks() {
				quiet(c, "retry-failed-checks", "重试检查", s.retryFailedChecks).TextColor(pal.warningInk).Background(pal.warningWash).Disabled(s.Busy)
			}
			if unwatchedTotal > 0 {
				quiet(c, "mark-all-follows-watched", watchText.markAllWatched, func() { s.markAllWatched("") }).Disabled(s.Busy)
			}
			secondary(c, "find-more", "添加追番", func() { s.enterPage("browse") })
		})
	}
	list := s.followingListSnapshot(watch)
	subIndices := list.indices
	width, _ := c.Size()
	cols, cardWidth := gridColumnsForInner(width - sidebarWidth - insetX*2)
	if len(s.Subscriptions) == 0 {
		s.followGridMotion.reset()
	} else {
		s.followGridMotion.sync(c, gridContextKey{
			major:     "following",
			cols:      cols,
			cardWidth: int(cardWidth + 0.5),
		}, list.ids, s.FollowFilterDirection, s.followSearchChanged, s.followFilterKeyboard, s.reducedMotion(c))
		s.followSearchChanged = false
		s.followFilterKeyboard = false
	}
	renderEmptyFiltered := func() {
		wrap := ui.Column(c.Key("following-empty")).Grow(1).FillWidth()
		s.followGridMotion.emptyFade(wrap)
		wrap.Children(func() {
			if s.FollowOnlyUnwatched && strings.TrimSpace(s.FollowSearch) == "" {
				var clearBtn ui.Element
				clearBtn = s.empty(c, watchText.unwatchedEmpty, "", watchText.unwatchedEmptyClear, func() {
					s.FollowFilterDirection = -1
					s.followFilterKeyboard = clearBtn.FocusVisible()
					s.FollowOnlyUnwatched = false
					s.resetFollowScroll()
				})
				return
			}
			var clearBtn ui.Element
			clearBtn = s.empty(c, "没有找到这部追番", "", "清除搜索", func() {
				if s.FollowOnlyUnwatched {
					s.FollowFilterDirection = -1
				}
				s.followFilterKeyboard = clearBtn.FocusVisible()
				s.followSearchChanged = strings.TrimSpace(s.FollowSearch) != ""
				s.FollowSearch = ""
				s.FollowOnlyUnwatched = false
				s.resetFollowScroll()
			})
		})
	}
	renderPosters := func(ctx *ui.Context, indices []int) {
		for _, idx := range indices {
			sub := &s.Subscriptions[idx]
			tile := s.followTileRef(ctx, sub, cardWidth, watch.forSubscription(*sub))
			if sub.ID == s.libraryPoster.id || sub.ID == s.followDetailNav.subID {
				returnPoster = tile
			}
		}
	}
	renderPosterGrid := func() {
		grid := ui.Grid(c.Key("following-grid")).Columns(cols).GapX(posterGapX).GapY(posterGapY)
		s.followGridMotion.measureGrid(grid)
		grid.Children(func() { renderPosters(c, subIndices) })
	}
	var enlargedScrollBounds ui.Rect
	renderGrid := func() {
		if len(s.Subscriptions) == 0 {
			s.empty(c, "还没有追番", "", "浏览番剧", func() { s.enterPage("browse") })
			return
		}
		caption(c, fmt.Sprintf("%d 部追番", len(subIndices)))
		ui.Column(c.Key("following-content-host")).FillWidth().
			Draw(func(_ *ui.Painter, bounds ui.Rect) {
				if browseRectVisible(enlargedScrollBounds) {
					s.followGridMotion.viewport = intersectBrowseRects(bounds, enlargedScrollBounds)
				} else {
					s.followGridMotion.viewport = bounds
				}
			}).Children(func() {
			if len(subIndices) == 0 {
				renderEmptyFiltered()
				return
			}
			renderPosterGrid()
		})
	}
	if textScale(c) > 1 {
		scroll := ui.Scroll(c.Key("following-list")).TrackScroll(&s.FollowScroll).Grow(1).MinHeight(0).Padding(topPad, insetX, 32)
		scroll.Draw(func(_ *ui.Painter, bounds ui.Rect) {
			enlargedScrollBounds = bounds
			s.followingTitle.measurePageBounds(bounds, insetX, topPad)
		}).Children(func() {
			ui.Column(c).Gap(20).Children(func() {
				renderToolbar()
				ui.Column(c.Key("following-body")).FillWidth().Gap(20).Transition(s.panelPositionTransition(c)).Children(func() {
					renderGrid()
				})
			})
			s.followGridMotion.keepCardHits(c)
		})
		return
	}
	ui.Column(c).Grow(1).MinHeight(0).Padding(topPad, insetX, 0).Gap(20).Children(func() {
		renderToolbar()
		ui.Column(c.Key("following-body")).Grow(1).MinHeight(0).FillWidth().Gap(20).Transition(s.panelPositionTransition(c)).Children(func() {
			if len(s.Subscriptions) == 0 {
				s.empty(c, "还没有追番", "", "浏览番剧", func() { s.enterPage("browse") })
				return
			}
			caption(c, fmt.Sprintf("%d 部追番", len(subIndices)))
			if len(subIndices) == 0 {
				ui.Column(c.Key("following-empty-host")).Grow(1).FillWidth().
					Draw(func(_ *ui.Painter, bounds ui.Rect) { s.followGridMotion.viewport = bounds }).Children(renderEmptyFiltered)
				return
			}
			if len(s.Subscriptions) >= virtualListThreshold {
				rowCount := (len(subIndices) + cols - 1) / cols
				s.followPosterList.KeepOffset = true
				scroll := ui.List(c.Key("following-list"), &s.followPosterList, rowCount).TrackScroll(&s.FollowScroll).Grow(1).MinHeight(0).
					ItemKey(func(row int) any { return list.ids[row*cols] }).
					Draw(func(_ *ui.Painter, bounds ui.Rect) {
						s.followGridMotion.viewport = bounds
						s.followGridMotion.grid = bounds
					})
				scroll.Rows(func(row ui.ListRow) {
					start := row.Index * cols
					bottom := posterGapY
					if row.Index == rowCount-1 {
						bottom = 32
					}
					ui.Grid(row.Context).FillWidth().Columns(cols).GapX(posterGapX).Padding(0, 0, bottom, 0).
						Children(func() { renderPosters(row.Context, subIndices[start:min(start+cols, len(subIndices))]) })
				})
				if len(s.followGridMotion.clicks) > 0 {
					ui.Overlay(c, func() { s.followGridMotion.keepCardHits(c) })
				}
				return
			}
			ui.Scroll(c.Key("following-list")).TrackScroll(&s.FollowScroll).Grow(1).MinHeight(0).Padding(0, 0, 32).
				Draw(func(_ *ui.Painter, bounds ui.Rect) { s.followGridMotion.viewport = bounds }).Children(func() {
				renderPosterGrid()
				s.followGridMotion.keepCardHits(c)
			})
		})
	})
}

func (s *State) resetFollowScroll() {
	s.FollowScroll = ui.ScrollState{}
	s.followPosterList = ui.ListState{}
}

func gridColumns(windowWidth float32) (int, float32) {
	inset := float32(40)
	if windowWidth <= 1080 {
		inset = 32
	}
	return gridColumnsForInner(windowWidth - sidebarWidth - inset*2)
}

func gridColumnsForInner(innerWidth float32) (int, float32) {
	cols := int((innerWidth + posterGapX) / 212)
	if cols < 3 {
		cols = 3
	}
	if cols > 6 {
		cols = 6
	}
	return cols, (innerWidth - float32(cols-1)*posterGapX) / float32(cols)
}

func (s *State) followTile(c *ui.Context, sub Subscription, width float32, watch animeWatchSummary) ui.Element {
	return s.followTileRef(c, &sub, width, watch)
}

func (s *State) followTileRef(c *ui.Context, sub *Subscription, width float32, watch animeWatchSummary) ui.Element {
	subID := sub.ID
	animeID := sub.AnimeID
	a := s.anime(animeID)
	pal := colors(c)
	var coverTransition, titleTransition ui.ElementTransition
	if s.windowResized || s.reducedMotion(c) {
		coverTransition, titleTransition = ui.ElementTransition{Duration: -1}, ui.ElementTransition{Duration: -1}
	} else {
		heroKeyboard := (s.libraryPoster.id == subID && s.libraryPoster.keyboard) || (s.followDetailNav.subID == subID && s.followDetailNav.keyboard)
		coverTransition, titleTransition = followHeroTransitions(*sub, heroKeyboard)
	}
	if s.libraryCover.navigation == subID || (s.followDetailNav.fromNewResources && s.followDetailNav.subID == subID) {
		coverTransition = ui.ElementTransition{Duration: -1}
		titleTransition = ui.ElementTransition{Duration: -1}
	}
	tile := ui.ButtonBase(c.Key("subscription-" + subID)).Label("打开追番 " + sub.GroupName).Width(width).Column().Justify(ui.Start).Gap(12).Padding(0).AlignItems(ui.Stretch).Radius(coverRadius).Cursor(ui.CursorPointer)
	pose := ui.Pose{}
	if tile.Hovered() {
		pose.Y = -4
	}
	if tile.Pressed() {
		pose.Y = -1
		pose.Scale = .985
	}
	tile.AnimatePose(pose, tactileMotion)
	cacheable := s.reducedMotion(c) || !tile.Pressed()
	s.followGridMotion.captureCard(tile, subID, cacheable, s.modalOverlayActive() || s.libraryCover.flight != nil)
	captureTitle := tile.Hovered() || tile.Pressed() || tile.Focused() ||
		(s.libraryCover.flight != nil && s.libraryCover.flight.id == subID) ||
		s.departedLibraryCover(subID, false) ||
		s.libraryPoster.id == subID ||
		(s.followDetailNav.fromNewResources && s.followDetailNav.subID == subID)
	var openNew func()
	tile.Children(func() {
		frame := ui.Box(c.Key("follow-cover-"+subID)).Radius(coverRadius).
			Shadow(0, 4, 12, -3, pal.cardShadow).
			IgnoreInput(true).Transition(coverTransition)
		if tile.Hovered() {
			frame.NoShadow().Shadow(0, 14, 28, -6, pal.cardShadowHover)
		}
		s.trackLibraryCover(c, frame, frame, subID, animeID, false, tile.Hovered(), tile.Hovered() || tile.FocusVisible())
		frame.Children(func() {
			s.posterCover(c, tile, a, width)
			s.followCoverDetails(c, *sub, width, watch.unwatched, tile.Hovered() || tile.FocusVisible(), true)
		})
		ui.Column(c).Gap(4).Children(func() {
			titleFont := ui.Font{Family: c.Theme().Font, Size: textSize(c, textBody), Weight: 500, LineHeight: 1.5}
			title := ui.Text(c.Key("follow-title-"+subID), a.Title).FontSize(titleFont.Size).FontWeight(titleFont.Weight).LineHeight(titleFont.LineHeight).TextColor(pal.ink).
				IgnoreInput(true).Transition(titleTransition).ContentTransition(ui.ContentTransition{Morph: true})
			if captureTitle {
				s.trackLibraryTitle(c, title, subID, titleFont, false, ui.Element{})
			}
			group := sub.GroupName
			if group == "" {
				group = "字幕组名称未知"
			}
			caption(c, group)
		})
		completed, unwatched, lastWatched := watch.completed, watch.unwatched, watch.lastWatched
		if sub.NewCount > 0 || completed > 0 {
			ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
				if sub.NewCount > 0 {
					openResources := func(keyboard bool) {
						s.openPosterResources(subID, keyboard)
					}
					var newBtn ui.Element
					newBtn = compactQuiet(c, "open-new-"+subID, fmt.Sprintf("新资源 %d 条", sub.NewCount), func() {
						openResources(newBtn.FocusVisible())
					}).Label(fmt.Sprintf("新资源 %d 条 %s", sub.NewCount, sub.GroupName)).TextColor(pal.warningInk).Background(pal.warningWash).Padding(4, 8).Disabled(s.exclusiveBusy())
					s.followGridMotion.measureAction(newBtn, subID)
					if s.followDetailNav.subID == subID && s.followDetailNav.fromNewResources {
						s.followDetailNav.newResources = newBtn
					}
					if !s.exclusiveBusy() {
						openNew = func() { openResources(false) }
					}
				}
				if completed > 0 {
					tabular(caption(c, fmt.Sprintf("已完成 %d 个下载", completed)))
					if unwatched == 0 {
						caption(c, watchText.caughtUp)
					} else if lastWatched != "" {
						caption(c, "看到"+episodeLabel(lastWatched))
					}
				}
			})
		}
	})
	if s.followGridMotion.active != nil && !s.followGridMotion.active.reduced {
		s.followGridMotion.bindCardHit(subID, func() { s.openLibraryPoster(subID, false) }, openNew)
	}
	return tile.OnClick(func() { s.openLibraryPoster(subID, tile.FocusVisible()) })
}

func (s *State) followCoverDetails(c *ui.Context, sub Subscription, posterWidth float32, unwatched int, showCTA, animate bool) {
	pal := colors(c)
	var statusText string
	var statusDot ui.Color
	var secondaryStatus string
	var secondaryDot ui.Color
	switch {
	case sub.CheckFailed:
		statusText, statusDot = "检查失败", darkPalette.warningInk
		switch {
		case sub.Paused:
			secondaryStatus, secondaryDot = "已暂停", pal.muted
		case sub.Active:
			secondaryStatus, secondaryDot = "下载中", pal.glassInk
			if sub.Progress > 0 {
				secondaryStatus = fmt.Sprintf("下载中 %d%%", int(sub.Progress*100))
			}
		case sub.Queued:
			secondaryStatus, secondaryDot = "排队中", pal.muted
		}
	case sub.Paused:
		statusText, statusDot = "已暂停", pal.muted
	case sub.Active:
		statusText, statusDot = "下载中", pal.glassInk
		if sub.Progress > 0 {
			statusText = fmt.Sprintf("下载中 %d%%", int(sub.Progress*100))
		}
	case sub.Queued:
		statusText, statusDot = "排队中", pal.muted
	}
	bottomOffset := posterOverlayInset
	if sub.Active && sub.Progress > 0 {
		bottomOffset = 12
	}
	if statusText != "" {
		posterGlassPill(c, statusText, statusDot, true).Absolute().Top(posterOverlayInset).Left(posterOverlayInset)
	}
	if unwatched > 0 {
		unwatchedText := fmt.Sprintf("未看 %d 集", unwatched)
		unwatchedPill := posterGlassPill(c, unwatchedText, pal.glassInk, true).Absolute()
		fitsTopRow := true
		var unwatchedW float32
		if statusText != "" {
			statusW, _ := posterGlassPillSize(c, statusText, true)
			unwatchedW, _ = posterGlassPillSize(c, unwatchedText, true)
			fitsTopRow = posterPillsFitRow(posterWidth, statusW, unwatchedW)
		}
		if statusText != "" && !fitsTopRow {
			offset := bottomOffset
			if showCTA {
				_, ctaTextH := ui.ShapeText("进入剧集库", ui.Font{Family: c.Theme().Font, Size: textSize(c, textControl), Weight: 500}, 0).Size()
				ctaH := float32(math.Ceil(float64(ctaTextH))) + 18 // 8*2 padding + 1*2 border
				if ctaH < 40 {
					ctaH = 40
				}
				offset += ctaH + posterOverlayInset
			} else if secondaryStatus != "" {
				secondaryW, secondaryH := posterGlassPillSize(c, secondaryStatus, true)
				if !posterPillsFitRow(posterWidth, secondaryW, unwatchedW) {
					offset += secondaryH + posterOverlayInset
				}
			}
			unwatchedPill.Bottom(offset).Right(posterOverlayInset)
		} else {
			unwatchedPill.Top(posterOverlayInset).Right(posterOverlayInset)
		}
	}
	if secondaryStatus != "" && !showCTA {
		posterGlassPill(c, secondaryStatus, secondaryDot, true).Absolute().Bottom(bottomOffset).Left(posterOverlayInset)
	}
	if sub.Active && sub.Progress > 0 {
		bar := ui.Box(c.Key("follow-progress-" + sub.ID)).Absolute().Bottom(0).Left(0).Right(0).Height(4).Background(pal.mediaBarTrack).Clip()
		val := float32(sub.Progress)
		if animate {
			val = bar.Animate("value", val, 320*time.Millisecond)
		}
		bar.Children(func() {
			ui.Progress(c, float64(val)).Height(progressBarHeight).Radius(0).TextColor(pal.glassInk).Background(ui.Transparent)
		})
	}
	if showCTA {
		cta := ui.Row(c.Key("follow-hover-cta-"+sub.ID)).Absolute().Bottom(bottomOffset).Left(posterOverlayInset).Right(posterOverlayInset).Center().Gap(4).
			Padding(8, 12).Radius(posterOverlayRadius).
			Material(glass.Glass{Style: glass.Clear, Tint: pal.glassBg}).
			Border(1, pal.glassBorder).TextColor(pal.glassInk)
		if animate {
			cta.Transition(posterOverlayTransition)
		}
		cta.Children(func() {
			ui.Text(c, "进入剧集库").FontSize(textSize(c, textControl)).FontWeight(500).TextColor(pal.glassInk)
			icon(c, "next")
		})
	}
}

func (s *State) libraryEpisodes(animeID string) []int {
	return s.libraryProjectionFor(animeID).indices
}

func (s *State) library(c *ui.Context) {
	sub, ok := s.subscription(s.LibraryID)
	if !ok {
		back := s.empty(c, "找不到这条追番", "它可能已被取消追番。", "回到我的追番", func() { s.enterPage("following") })
		s.focusLibraryBack(back)
		return
	}
	pal := colors(c)
	insetX := pageInsetX(c)
	proj := s.libraryProjectionFor(sub.AnimeID)
	indices := proj.indices
	rowDetails := proj.rowDetails
	var backBtn ui.Element
	defer func() {
		nav := &s.removeDialogNav
		if strings.HasPrefix(nav.triggerKey, episodeMenuPrefix) || strings.HasPrefix(nav.triggerKey, "remove-conflict-episode-") {
			s.restoreModalDialogFocus(nav, s.RemovePrompt, nav.triggerKey, backBtn)
		}
	}()
	renderBack := func() {
		ui.Row(c).Padding(16, insetX, 0).Children(func() {
			backLabel := "返回我的追番"
			switch s.LibraryReturn {
			case browseDetailReturn:
				backLabel = "返回番剧详情"
			case "browse":
				backLabel = "返回番剧列表"
			case "downloads":
				backLabel = "返回下载"
			case "settings":
				backLabel = "返回设置"
			}
			backBtn = s.backButton(c, "back-following", backLabel, !s.LibraryMenuOpen, s.leaveLibrary)
			s.focusLibraryBack(backBtn)
		})
	}
	renderHeader := func(embedded bool) {
		host := ui.Box(c).FillWidth().Clip()
		if s.versionHero.page == "library" && !embedded {
			s.versionHero.viewport = host
		}
		host.Children(func() {
			ambientCoverBackdrop(c, s.anime(sub.AnimeID), 220)
			ui.Column(c).FillWidth().Children(func() {
				renderBack()
				s.libraryHero(c, sub, embedded)
			})
		})
	}
	emptyRevealKey := "episode-list-empty-" + sub.ID
	bodyRevealKey := "episode-list-body-" + sub.ID
	renderEpisodeRows := func(epViewport ui.Rect) {
		for position, index := range indices {
			download := s.Downloads[index]
			if position > 0 {
				ui.Divider(c.Key("episode-sep-" + download.ID)).Background(pal.line).Transition(reorderRowTransition(s.windowResized))
			}
			s.libraryEpisodeRow(c, index, epViewport, rowDetails[position])
		}
	}
	if textScale(c) > 1 {
		epScroll := ui.Scroll(c.Key("episode-list")).TrackScroll(&s.EpisodesScroll).Grow(1).MinHeight(0)
		s.libraryCover.heroScroll = epScroll
		if s.versionHero.page == "library" {
			s.versionHero.viewport = epScroll
		}
		s.resourceTitle.viewport = epScroll
		epViewport := epScroll.Bounds()
		epScroll.Children(func() {
			renderHeader(true)
			ui.Column(c.Key("episode-list-host")).Padding(0, insetX, 32).Transition(s.panelPositionTransition(c)).Children(func() {
				if len(indices) == 0 {
					s.clearReducedReveal(bodyRevealKey)
					s.listEmptyHost(c, "episode-list-empty", emptyRevealKey, true, func() {
						var resBtn ui.Element
						resBtn = s.empty(c, "还没有下载完成的剧集", "", "查看资源", func() { s.viewSubscriptionResourcesWithMotion(sub.ID, resBtn.FocusVisible()) })
					})
					return
				}
				s.clearReducedReveal(emptyRevealKey)
				body := ui.Column(c.Key("episode-list-body")).FillWidth().Transition(s.listBodyTransition(c, true))
				s.applyReducedReveal(c, bodyRevealKey, body)
				body.Children(func() {
					renderEpisodeRows(epViewport)
				})
			})
		})
		return
	}
	ui.Column(c).Grow(1).MinHeight(0).Children(func() {
		renderHeader(false)
		ui.Column(c.Key("episode-list-host")).Grow(1).MinHeight(0).Transition(s.panelPositionTransition(c)).Children(func() {
			if len(indices) == 0 {
				s.clearReducedReveal(bodyRevealKey)
				s.listEmptyHost(c, "episode-list-empty", emptyRevealKey, true, func() {
					var resBtn ui.Element
					resBtn = s.empty(c, "还没有下载完成的剧集", "", "查看资源", func() { s.viewSubscriptionResourcesWithMotion(sub.ID, resBtn.FocusVisible()) })
				})
				return
			}
			s.clearReducedReveal(emptyRevealKey)
			epScroll := ui.Scroll(c.Key("episode-list")).TrackScroll(&s.EpisodesScroll).Grow(1).MinHeight(0).Padding(0, insetX, 32).
				Transition(s.listBodyTransition(c, true))
			s.applyReducedReveal(c, bodyRevealKey, epScroll)
			epViewport := epScroll.Bounds()
			epScroll.Children(func() {
				renderEpisodeRows(epViewport)
			})
		})
	})
}

const episodeMenuPrefix = "episode-menu-"

func (s *State) episodeManagementMenu(c *ui.Context, index int, actionHeight float32, open *bool) {
	download := s.Downloads[index]
	pal := colors(c)
	busy := s.taskBusy(download.ID)
	key := episodeMenuPrefix + download.ID
	if busy {
		*open = false
	}
	menu := ui.MenuBase(c.Key(key), open)
	trigger := menu.Trigger.Label("剧集操作 "+download.ID).Tooltip("查看文件、在文件夹中显示、删除或重新下载").
		MinHeight(actionHeight).Padding(8, 12, 8, 8).Gap(4).
		AlignItems(ui.Center).Justify(ui.Center).Radius(radiusControl).
		TextColor(pal.muted).Cursor(ui.CursorPointer).Disabled(busy)
	if !busy && (*open || trigger.Hovered()) {
		trigger.Background(pal.accentWash).TextColor(pal.ink)
	}
	tactile(trigger).Children(func() {
		icon(c, "more")
		ui.Text(c, "管理").FontSize(textSize(c, textControl)).FontWeight(500).SingleLine()
	})
	watchedLabel := watchText.markWatched
	if download.Watched {
		watchedLabel = watchText.markUnwatched
	}
	revealDisabled := s.Busy || (s.RevealFile == nil && s.OpenFolder == nil) || (s.Engine == nil && download.Folder == "")
	items := make([]cascadingMenuItem, 0, 8)
	if download.hasResumePoint() {
		items = append(items, cascadingMenuItem{Key: "play-from-start", Label: watchText.playFromStart, Disabled: busy, Action: func() { s.playDownloadFromStart(index) }})
	}
	items = append(items,
		cascadingMenuItem{Key: "watched", Label: watchedLabel, Disabled: s.Busy, Action: func() { s.setEpisodeWatched(index, !download.Watched) }},
		cascadingMenuItem{Key: "watched-up-to", Label: watchText.markWatchedUpTo, Disabled: s.Busy, Action: func() { s.markWatchedUpTo(download.AnimeID, download.ID) }},
		cascadingMenuItem{Key: "files-divider", Separator: true},
		cascadingMenuItem{Key: "files", Label: "查看文件", Disabled: busy, ActionFrom: func(item ui.Element) {
			s.beginModalDialog(&s.filesDialogNav, key, item.Bounds(), item.FocusVisible() || trigger.FocusVisible())
			s.openFiles(index)
		}},
		cascadingMenuItem{Key: "reveal", Label: "在文件夹中显示", Disabled: revealDisabled, Action: func() { s.revealDownload(index) }},
		cascadingMenuItem{Key: "remove-divider", Separator: true},
		cascadingMenuItem{Key: "remove", Label: "删除或重新下载", Disabled: s.Busy, Danger: true, ActionFrom: func(item ui.Element) {
			s.beginModalDialog(&s.removeDialogNav, key, item.Bounds(), item.FocusVisible() || trigger.FocusVisible())
			s.RemovePrompt, s.RemoveID = true, download.ID
		}},
	)
	s.rowActionMenuPopup(c, menu, trigger, key, ui.AnchorBottomEnd, ui.AnchorTopEnd, open, items, true, true)
	s.trackFilesPanelTrigger(key, trigger)
	s.restoreModalDialogFocus(&s.filesDialogNav, s.FilesOpen, key, trigger)
	if s.removeDialogNav.triggerKey == key && trigger.InView() && !trigger.IsDisabled() {
		s.removePanelMotion.returnTo = trigger.Bounds()
		s.restoreModalDialogFocus(&s.removeDialogNav, s.RemovePrompt, key, trigger)
	}
}

func (s *State) libraryEpisodeRow(c *ui.Context, index int, viewport ui.Rect, detail string) {
	download := s.Downloads[index]
	busy := s.taskBusy(download.ID)
	pal := colors(c)
	row := ui.Row(c.Key("episode-"+download.ID)).AlignItems(ui.Center).Gap(12).Padding(16, 12).Radius(radiusControl).Transition(reorderRowTransition(s.windowResized))
	menuOpen := ui.Local(row, rowMenuOpenKey{}, func() bool { return false })
	if row.Hovered() || *menuOpen {
		row.Background(pal.chrome)
	}
	if download.isCompleted() && !busy && !*menuOpen {
		row.Cursor(ui.CursorPointer).OnClick(func() { s.playDownload(index) })
	}
	row.Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
			ui.Row(c).Wrap().AlignItems(ui.Center).Gap(8).Children(func() {
				dotKey := "ep-unread-dot-" + download.ID
				if download.isCompleted() && !download.Watched {
					dot := ui.Box(c.Key(dotKey)).Size(statusDotSize, statusDotSize).Radius(statusDotRadius).Background(pal.accent).AccessHidden(true)
					if !s.windowResized && !s.reducedMotion(c) {
						dot.Transition(fadeTransition)
					}
					s.applyReducedReveal(c, dotKey, dot)
				} else {
					s.clearReducedReveal(dotKey)
				}
				epColor := pal.ink
				if download.isCompleted() && download.Watched {
					epColor = pal.muted
				}
				epTitle := tabular(ui.Text(c.Key("ep-label-"+download.ID), releaseLabelOrUnknown(download.Episode, download.Title))).FontSize(textSize(c, textBody)).FontWeight(500).TextColor(epColor)
				if !s.windowResized && !s.reducedMotion(c) {
					epTitle.Transition(ui.ElementTransition{Colors: true, Position: true, Animation: &tactileMotion})
				}
				switch {
				case download.Failed:
					statusPill(c, "失败", pal.warningInk, pal.warningWash)
				case download.Progress >= 1:
					watchStatus := watchText.unwatchedTag
					switch {
					case download.Watched:
						watchStatus = watchText.watchedTag
					case download.hasResumePoint():
						watchStatus = "看到 " + formatPlaybackClock(download.WatchPosSec)
						if download.WatchDurSec > 0 {
							watchStatus += " / " + formatPlaybackClock(download.WatchDurSec)
						}
					}
					tabular(ui.Text(c.Key("ep-watch-status-"+download.ID), watchStatus)).FontSize(textSize(c, textMeta)).TextColor(pal.muted).LineHeight(1.5).
						ContentTransition(ui.ContentTransition{Animation: &contentMotion})
				case download.Stopped:
					caption(c, "已停止")
				case download.Paused:
					caption(c, "已暂停")
				case download.Queued:
					caption(c, "排队中")
				default:
					tabular(statusPill(c, fmt.Sprintf("下载中 %d%%", int(download.Progress*100)), pal.accentInk, pal.accentWash)).
						ContentTransition(ui.ContentTransition{Numeric: true, Animation: &contentMotion})
					if download.DownSpeed > 0 {
						speedInfo := speedText(download.DownSpeed, false)
						if eta := downloadETA(download); eta != "" {
							speedInfo += " · " + eta
						}
						tabular(caption(c, speedInfo))
					}
				}
			})
			if detail != "" {
				caption(c, detail)
			}
			resumeKey := "ep-watch-progress-" + download.ID
			if download.hasResumePoint() && download.watchFraction() > 0 {
				bar := ui.Box(c.Key(resumeKey)).MaxWidth(480).Height(progressBarHeight).Transition(s.collapseShiftTransition(c))
				s.applyReducedReveal(c, resumeKey, bar)
				val := bar.Animate("value", float32(download.watchFraction()), 320*time.Millisecond)
				bar.Children(func() {
					ui.Progress(c, float64(val)).Height(progressBarHeight).Radius(progressBarRadius).TextColor(pal.accent).Background(pal.sunken)
				})
			} else {
				s.clearReducedReveal(resumeKey)
			}
			if download.Progress < 1 && !download.Failed && !download.Stopped && !download.Paused && !download.Queued {
				bar := ui.Box(c.Key("ep-progress-" + download.ID)).MaxWidth(480).Height(progressBarHeight)
				val := bar.Animate("value", float32(download.Progress), 320*time.Millisecond)
				bar.Children(func() {
					ui.Progress(c, float64(val)).Height(progressBarHeight).Radius(progressBarRadius).TextColor(pal.accent).Background(pal.sunken)
				})
			}
			if download.Error != "" && !download.NeedsManualRetry && !download.TransferConflict {
				ui.Text(c, download.Error).FontSize(textSize(c, textMeta)).TextColor(pal.warningInk).LineHeight(1.5)
			}
		})
		actionHeight := rowActionHeight(c)
		switch {
		case download.Failed:
			if download.NeedsManualRetry || download.TransferConflict {
				s.fileConflictAction(c, download, "remove-conflict-episode-"+download.ID)
			} else {
				rowAction(c, "retry-episode-"+download.ID, s.taskLabel(download.ID, retryAction, "重试"), func() { s.retryDownload(index) }).
					Label("重试 " + download.ID).Disabled(busy)
			}
		case download.Progress < 1 && (download.Paused || download.Stopped):
			rowAction(c, "resume-episode-"+download.ID, s.taskLabel(download.ID, transferAction, "继续"), func() { s.pauseDownload(index) }).
				Label("继续 " + download.ID).Disabled(busy)
		case download.Progress >= 1:
			ui.Row(c).AlignItems(ui.Center).Gap(8).Shrink(0).Children(func() {
				intentGroupIn(c, row, viewport, *menuOpen, func() {
					s.episodeManagementMenu(c, index, actionHeight, menuOpen)
				})

				playText := watchText.play
				if download.hasResumePoint() {
					playText = watchText.continuePlay
				} else if download.Watched {
					playText = watchText.replay
				}
				playBtn := ui.ButtonBase(c.Key("play-episode-"+download.ID)).
					Label("播放 "+download.ID).
					MinHeight(actionHeight).MinWidth(88).Padding(8, 16, 8, 12).Gap(4).
					AlignItems(ui.Center).Justify(ui.Center).Radius(radiusControl).
					Background(pal.accentWash).TextColor(pal.ink).
					Cursor(ui.CursorPointer).Disabled(busy)
				if download.Watched {
					playBtn.TextColor(pal.muted)
				}
				if !busy {
					switch {
					case playBtn.Pressed():
						playBtn.Background(pal.accentPressed).TextColor(pal.accentText)
					case playBtn.Hovered():
						playBtn.Background(pal.accent).TextColor(pal.accentText)
					case playBtn.FocusVisible():
						playBtn.Background(pal.accent).TextColor(pal.accentText)
					}
				}
				tactile(playBtn).Children(func() {
					icon(c, "play")
					ui.Text(c, s.taskLabel(download.ID, playAction, playText)).FontSize(textSize(c, textControl)).FontWeight(500).SingleLine().
						ContentTransition(ui.ContentTransition{Animation: &contentMotion})
				}).OnClick(func() { s.playDownload(index) })
			})
		}
	})
}

// seedStopRule describes both seeding stop conditions in one clause.
func (s *State) seedStopRule() string {
	timeCopy := ""
	switch s.Seed {
	case "不限时长":
	default:
		timeCopy = "分享满 " + s.Seed
	}
	ratioCopy := ""
	switch s.SeedRatio {
	case "不限":
	case "":
		ratioCopy = "分享率达到 1:1"
	default:
		ratioCopy = "分享率达到 " + s.SeedRatio
	}
	switch {
	case timeCopy == "" && ratioCopy == "":
		return "不会自动停止分享"
	case timeCopy == "":
		return ratioCopy + " 后停止分享"
	case ratioCopy == "":
		return timeCopy + "后停止分享"
	}
	return ratioCopy + " 或" + timeCopy + "后停止分享"
}

func downloadState(d Download) DownloadFilter {
	switch {
	case d.Failed:
		return downloadsFailed
	case d.Stopped:
		return downloadsStopped
	case d.Paused:
		return downloadsPaused
	case d.Progress >= 1:
		return downloadsSeeding
	case d.Queued:
		return downloadsQueued
	default:
		return downloadsDownloading
	}
}

func downloadInQueue(d Download) bool {
	return d.Failed || !(d.Progress >= 1 && d.Stopped)
}

func downloadCanResume(d Download) bool {
	return downloadInQueue(d) && !d.Failed && (d.Paused || d.Stopped && d.Progress < 1)
}

func downloadCanPause(state DownloadFilter) bool {
	return state == downloadsDownloading || state == downloadsQueued
}

// hasNewRelease reports whether the followed resource view has any release
// still waiting in the subscription's pending set, so 只看新资源 only shows
// when it can hide something.
func (s *State) hasNewRelease() bool {
	if s.EditID == "" {
		return false
	}
	sub, ok := s.subscription(s.EditID)
	if !ok || len(sub.NewTitles) == 0 {
		return false
	}
	for _, res := range s.resources() {
		if sub.NewTitles[normalize(res.Title)] {
			return true
		}
	}
	return false
}

func (s *State) completedDownloads(animeID string) int {
	return s.libraryProjectionFor(animeID).completedCount
}

func (s *State) clearPreviewFilters() {
	s.OnlyMatches, s.OnlyDownloaded, s.OnlyNew = false, false, false
	s.EpisodeFilter = ""
	s.ResourceScroll = ui.ScrollState{}
}

func (s *State) downloadSearches(d Download) bool {
	return s.downloadSearchesQuery(d, normalize(strings.TrimSpace(s.DownloadSearch)))
}

func (s *State) downloadSearchesQuery(d Download, query string) bool {
	if query == "" {
		return true
	}
	if strings.Contains(normalize(d.Title), query) {
		return true
	}
	return strings.Contains(normalize(s.anime(d.AnimeID).Title), query)
}

func (s *State) clearDownloadSearch() {
	s.DownloadSearch = ""
	s.DownloadScroll = ui.ScrollState{}
	s.downloadQueueList = ui.ListState{}
	s.focusSearch = true
}

func (s *State) downloadMatches(d Download) bool {
	return downloadInQueue(d) && (s.DownloadFilter == downloadsAll || downloadState(d) == s.DownloadFilter)
}

type downloadDetailNavigation struct {
	animeID      string
	keyboard     bool
	focusBack    bool
	restoreFocus bool
	checkFocusAt time.Time
}

func (s *State) restoreDownloadDetailFocus(c *ui.Context, target, sidebar ui.Element) {
	nav := &s.downloadDetailNav
	if !nav.restoreFocus {
		return
	}
	if target.Valid() {
		if nav.checkFocusAt.IsZero() {
			nav.checkFocusAt = c.Now().Add(time.Millisecond)
			c.After(time.Millisecond)
		}
		if c.Now().Before(nav.checkFocusAt) {
			return
		}
	}
	nav.restoreFocus = false
	focusEl := sidebar
	if target.Valid() && !target.IsDisabled() && target.InView() {
		focusEl = target
	}
	if focusEl.Valid() {
		focusEl.Focus(ui.FocusOptions{PreventScroll: true})
	}
}

type downloadHistoryNavigation struct {
	dir          int
	keyboard     bool
	focusBack    bool
	restoreFocus bool
	fadeStarted  time.Time
	title        downloadHistoryTitleMotion
}

type downloadFilterNavigation struct {
	dir         int
	keyboard    bool
	disjoint    bool
	disjointGen int
	fadePending bool
	fadeStarted time.Time
}

type downloadFilterOption struct {
	filter DownloadFilter
	label  string
}

var downloadFilterOptions = []downloadFilterOption{
	{downloadsAll, "全部"},
	{downloadsDownloading, "下载中"},
	{downloadsQueued, "排队中"},
	{downloadsSeeding, "分享中"},
	{downloadsPaused, "已暂停"},
	{downloadsFailed, "失败"},
	{downloadsStopped, "已停止"},
}

func downloadFilterIndex(filter DownloadFilter) int {
	return slices.IndexFunc(downloadFilterOptions, func(option downloadFilterOption) bool {
		return option.filter == filter
	})
}

func downloadFilterNeedsWrap(availW, fontSize float32, stateCounts map[DownloadFilter]int, queued int) bool {
	if availW <= 0 {
		return false
	}
	var width float32 = 10 + 4*float32(len(downloadFilterOptions)-1)
	for _, option := range downloadFilterOptions {
		count := stateCounts[option.filter]
		if option.filter == downloadsAll {
			count = queued
		}
		width += compactPaddingX*2 + fontSize*float32(utf8.RuneCountInString(option.label)) + fontSize*0.7*float32(1+len(strconv.Itoa(count)))
	}
	return availW < width
}

func (s *State) selectDownloadFilter(filter DownloadFilter, keyboard bool) {
	if s.DownloadFilter == filter {
		return
	}
	oldIdx := downloadFilterIndex(s.DownloadFilter)
	newIdx := downloadFilterIndex(filter)
	dir := 0
	if newIdx > oldIdx {
		dir = 1
	} else if newIdx < oldIdx {
		dir = -1
	}
	shared := false
	for _, d := range s.Downloads {
		if !downloadInQueue(d) || !s.downloadSearches(d) {
			continue
		}
		inOld := s.DownloadFilter == downloadsAll || downloadState(d) == s.DownloadFilter
		inNew := filter == downloadsAll || downloadState(d) == filter
		if inOld && inNew {
			shared = true
			break
		}
	}
	gen := s.downloadFilterNav.disjointGen
	if !shared {
		gen++
	}
	s.DownloadFilter = filter
	s.DownloadFilterLast = filter
	s.DownloadScroll = ui.ScrollState{}
	s.downloadQueueList = ui.ListState{}
	s.downloadFilterNav = downloadFilterNavigation{
		dir:         dir,
		keyboard:    keyboard,
		disjoint:    !shared,
		disjointGen: gen,
		fadePending: true,
	}
}

func (s *State) fadeDownloadFilterSwitch(c *ui.Context, host ui.Element) {
	nav := &s.downloadFilterNav
	if s.Page != "downloads" || s.DownloadHistory {
		return
	}
	if !s.reducedMotion(c) || s.windowResized {
		nav.fadePending = false
		nav.fadeStarted = time.Time{}
		return
	}
	if nav.fadePending {
		nav.fadePending = false
		nav.fadeStarted = c.Now()
	}
	if nav.fadeStarted.IsZero() {
		return
	}
	const duration = 150 * time.Millisecond
	elapsed := c.Now().Sub(nav.fadeStarted)
	if elapsed >= duration {
		nav.fadeStarted = time.Time{}
		return
	}
	if nav.disjoint || s.downloadListMotion.duration == 0 {
		host.Opacity(float32(elapsed) / float32(duration))
	}
	c.AnimationFrame()
}

func (s *State) openDownloadHistory(keyboard, slide bool) {
	dir := 0
	if slide {
		dir = 1
	}
	s.DownloadHistory = true
	s.DownloadHistoryScroll = ui.ScrollState{}
	s.downloadHistoryList = ui.ListState{}
	s.downloadFilterNav = downloadFilterNavigation{}
	title := s.downloadHistoryNav.title
	title.begin(keyboard, slide)
	s.downloadHistoryNav = downloadHistoryNavigation{
		dir:       dir,
		keyboard:  keyboard,
		focusBack: true,
		title:     title,
	}
}

func (s *State) closeDownloadHistory(keyboard bool) {
	if !s.DownloadHistory {
		return
	}
	s.DownloadHistory = false
	s.downloadFilterNav = downloadFilterNavigation{}
	title := s.downloadHistoryNav.title
	title.begin(keyboard, true)
	s.downloadHistoryNav = downloadHistoryNavigation{
		dir:          -1,
		keyboard:     keyboard,
		restoreFocus: true,
		title:        title,
	}
}

func (s *State) focusDownloadHistoryBack(back ui.Element) {
	if s.downloadHistoryNav.focusBack && back.Valid() {
		s.downloadHistoryNav.focusBack = false
		back.Focus(ui.FocusOptions{PreventScroll: true})
	}
}

func (s *State) restoreDownloadHistoryFocus(historyBtn, sidebar ui.Element) {
	if !s.downloadHistoryNav.restoreFocus {
		return
	}
	s.downloadHistoryNav.restoreFocus = false
	target := sidebar
	if historyBtn.Valid() {
		target = historyBtn
	}
	if target.Valid() {
		target.Focus(ui.FocusOptions{PreventScroll: true})
	}
}

func (s *State) fadeDownloadHistoryNavigation(c *ui.Context, host ui.Element) {
	nav := &s.downloadHistoryNav
	if s.Page != "downloads" {
		return
	}
	if !s.reducedMotion(c) || s.windowResized {
		nav.fadeStarted = time.Time{}
		return
	}
	if nav.fadeStarted.IsZero() {
		if nav.dir == 0 || (!nav.focusBack && !nav.restoreFocus) {
			return
		}
		nav.fadeStarted = c.Now()
	}
	const duration = 150 * time.Millisecond
	elapsed := c.Now().Sub(nav.fadeStarted)
	if elapsed >= duration {
		nav.fadeStarted = time.Time{}
		return
	}
	host.Opacity(float32(elapsed) / float32(duration))
	c.AnimationFrame()
}

func (s *State) cachedDownloadRowVersionSummary(d Download) string {
	if s.parsedVersionSummaries == nil {
		s.parsedVersionSummaries = make(map[string]string, len(s.Downloads))
	}
	if summary, ok := s.parsedVersionSummaries[d.Title]; ok {
		return summary
	}
	summary := downloadRowVersionSummary(d)
	if len(s.parsedVersionSummaries) >= 4096 {
		clear(s.parsedVersionSummaries)
	}
	s.parsedVersionSummaries[d.Title] = summary
	return summary
}

func downloadRowVersionSummary(d Download) string {
	v := core.ParseReleaseVersion(d.Title)
	if v == (core.ReleaseVersion{}) || v.Ambiguous {
		return ""
	}
	var parts []string
	if resolution := v.Resolution(); resolution != "" {
		parts = append(parts, resolution)
	}
	if v.Language != core.SubtitleUnknown || v.NoSubtitles || v.NoChineseSubtitles {
		parts = append(parts, versionLanguageLabel(v))
	}
	for _, label := range []string{v.Subtitles, v.Video, v.Container, v.Source, v.Edition} {
		if label != "" {
			parts = append(parts, label)
		}
	}
	if v.BitDepth > 0 {
		parts = append(parts, fmt.Sprintf("%d-bit", v.BitDepth))
	}
	if v.HDR {
		parts = append(parts, "HDR")
	}
	return strings.Join(parts, " · ")
}

func (s *State) downloads(c *ui.Context, sidebar ui.Element) {
	nav := &s.downloadHistoryNav
	if s.windowResized {
		nav.dir = 0
	}
	nav.title.prepare(c, s.windowResized || s.reducedMotion(c))
	pal := colors(c)
	insetX := pageInsetX(c)
	topPad, outerGap, groupGap := float32(36), float32(20), float32(40)
	if textScale(c) > 1.5 {
		if s.DownloadHistory {
			topPad = 24
		} else {
			topPad, outerGap, groupGap = 16, 12, 24
		}
	}
	bodyDir := float32(nav.dir)
	bodyTransition := downloadHistoryBodyTransition(bodyDir, nav.keyboard, s.reducedMotion(c), s.windowResized)
	host := ui.Column(c.Key("downloads-view-host")).Grow(1).MinHeight(0).FillWidth().Padding(topPad, 0, 0).Gap(outerGap)
	s.fadeDownloadHistoryNavigation(c, host)
	host.Children(func() {
		if s.DownloadHistory {
			hidden := s.downloadStatsSnapshot().historyIndices
			var backBtn ui.Element
			defer func() {
				rnav := &s.removeDialogNav
				if strings.HasPrefix(rnav.triggerKey, downloadHistoryMenuPrefix) {
					s.restoreModalDialogFocus(rnav, s.RemovePrompt, rnav.triggerKey, backBtn)
				}
			}()
			motion := &s.downloadHistoryNav.title
			ui.Row(c).Wrap().AlignItems(ui.Center).Gap(16).Padding(0, insetX, 0).Children(func() {
				title := pageTitle(c.Key("download-history-title"), downloadHistoryHeading).IgnoreInput(true)
				motion.measureTitle(c, title, true, pal.ink)
				ui.Spacer(c)
				backBtn = compactQuiet(c, "download-history-back", "返回当前下载", func() {
					s.closeDownloadHistory(backBtn.FocusVisible())
				}).TextColor(pal.accentInk).Opacity(motion.bodyEnterOpacity())
				s.applyBackKeyShortcuts(backBtn, true)
				s.focusDownloadHistoryBack(backBtn)
			})
			bodyHost := ui.Box(c.Key("downloads-body-host")).Grow(1).MinHeight(0).FillWidth().Clip()
			if !s.windowResized && !s.reducedMotion(c) && bodyDir != 0 {
				bodyHost.ChildExit(ui.Motion{X: -12 * bodyDir})
			}
			bodyHost.Children(func() {
				s.downloadHistoryBody(c, hidden, insetX, bodyTransition)
			})
			return
		}
		var historyBtn, returnDetailBtn, search ui.Element
		defer func() {
			s.restoreDownloadHistoryFocus(historyBtn, sidebar)
			s.restoreDownloadDetailFocus(c, returnDetailBtn, sidebar)
			rnav := &s.removeDialogNav
			if !s.RemovePrompt && rnav.restoreFocus && strings.HasPrefix(rnav.triggerKey, "remove-") && search.Valid() {
				rnav.restoreFocus = false
				search.Focus(ui.FocusOptions{PreventScroll: true})
			}
		}()
		queue := s.downloadQueueSnapshot(normalize(strings.TrimSpace(s.DownloadSearch)))
		queued, finished := queue.queued, queue.finished
		if s.DownloadFilterLast != s.DownloadFilter {
			s.DownloadFilterLast = s.DownloadFilter
			s.DownloadScroll = ui.ScrollState{}
			s.downloadQueueList = ui.ListState{}
		}
		motion := &s.downloadHistoryNav.title
		if finished == 0 {
			motion.stop()
		}
		ui.Row(c).Wrap().AlignItems(ui.Center).Gap(24).Padding(0, insetX, 0).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(12).Grow(1).Children(func() {
				heading := pageTitle(c, "下载")
				if motion.duration != 0 {
					heading.Opacity(browseUnit((motion.progress - .5) / .5))
				}
				if finished > 0 {
					btn := ui.ButtonBase(c.Key("download-history")).
						Label(fmt.Sprintf("下载记录 %d", finished)).
						Padding(compactPaddingY, compactPaddingX).
						Radius(radiusSmall).
						Gap(4).
						AlignItems(ui.Center).
						FontSize(textSize(c, textControl)).
						FontWeight(500).
						TextColor(pal.accentInk).
						Cursor(ui.CursorPointer)
					if btn.Hovered() {
						btn.Background(pal.chrome)
					}
					if motion.duration == 0 {
						tactile(btn)
					} else {
						btn.Transition(hoverTransition)
					}
					btn.Children(func() {
						title := ui.Text(c.Key("download-history-title-src"), downloadHistoryHeading).SingleLine().IgnoreInput(true)
						motion.measureTitle(c, title, false, pal.accentInk)
						value := strconv.Itoa(finished)
						count := tabular(ui.Text(c.Key("download-history-count"), value)).SingleLine()
						motion.measureCount(c, count, value, pal.accentInk)
					}).OnClick(func() {
						s.openDownloadHistory(btn.FocusVisible(), true)
					})
					historyBtn = btn
				}
			})
			speedOpacity := motion.bodyEnterOpacity()
			ui.Column(c).Gap(4).Opacity(speedOpacity).Children(func() {
				caption(c, "总下载速度")
				tabular(ui.Text(c, speedText(s.downloadSpeed(), false))).FontSize(textSize(c, textSection)).FontWeight(600).TextColor(pal.accentInk).ContentTransition(ui.ContentTransition{Numeric: true, Animation: &contentMotion})
			})
			ui.Column(c).Gap(4).Opacity(speedOpacity).Children(func() {
				caption(c, "总上传速度")
				tabular(ui.Text(c, speedText(s.uploadSpeed(), true))).FontSize(textSize(c, textSection)).FontWeight(600).TextColor(pal.ink).ContentTransition(ui.ContentTransition{Numeric: true, Animation: &contentMotion})
			})
		})
		bodyHost := ui.Box(c.Key("downloads-body-host")).Grow(1).MinHeight(0).FillWidth().Clip()
		if !s.windowResized && !s.reducedMotion(c) && bodyDir != 0 {
			bodyHost.ChildExit(ui.Motion{X: -12 * bodyDir})
		}
		bodyHost.Children(func() {
			s.downloadQueueBody(c, insetX, outerGap, groupGap, queue, bodyTransition, &returnDetailBtn, &search)
		})
		s.downloadListMotion.paint(c, "download-list-motion", queued > 0)
	})
}

func (s *State) batchButton(c *ui.Context, key, label string, action func()) ui.Element {
	text := s.actionLabel(key, label)
	var button ui.Element
	if key == allDownloadsKey {
		button = compactSecondary(c, key, text, action).MinHeight(buttonHeight(c)).Radius(radiusControl)
	} else {
		button = compactQuiet(c, key, text, action)
	}
	if text != label {
		font := ui.Font{Family: c.Theme().Font, Size: textSize(c, textControl), Weight: 500}
		width, _ := ui.ShapeText(label, font, 0).Size()
		if key == allDownloadsKey {
			width += 2
		}
		button.MinWidth(width + 2*compactPaddingX).Center()
	}
	return button.Disabled(s.Busy)
}

func (s *State) downloadQueueBody(c *ui.Context, insetX, outerGap, groupGap float32, queue downloadQueueCache, bodyTransition ui.ElementTransition, returnDetailBtn, search *ui.Element) {
	pal := colors(c)
	listMotion := &s.downloadListMotion
	active, resumable, queued := queue.active, queue.resumable, queue.queued
	winW, _ := c.Size()
	availW := winW - sidebarWidth - insetX*2
	summaryBesideTitle := availW >= 840
	queueBody := ui.Column(c.Key("downloads-queue-body")).Fill().MinHeight(0).Padding(0, insetX, 20).Gap(outerGap).Transition(bodyTransition)
	queueBody.Children(func() {
		query := queue.query
		visible := queue.visible
		stateCounts := queue.stateCounts
		ui.Row(c).Wrap().AlignItems(ui.Center).Gap(12).Children(func() {
			sf := applyControlShadow(c, ui.SearchField(c.Key("download-search"), &s.DownloadSearch)).Label("搜索下载").Placeholder("搜索番剧或任务").Width(240).MinHeight(inputHeight(c)).Radius(radiusSmall).Background(pal.surface).OnChange(func() {
				s.DownloadScroll = ui.ScrollState{}
				s.downloadQueueList = ui.ListState{}
			})
			*search = sf
			if s.focusSearch {
				sf.Focus()
				s.focusSearch = false
			}
			if queued > 0 {
				tabular(caption(c, fmt.Sprintf("%d 个下载任务", len(visible)))).ContentTransition(ui.ContentTransition{Numeric: true, Animation: &contentMotion})
			}
			ui.Spacer(c)
			if queued > 0 && (active > 0 || resumable > 0) {
				pauseLabel := fmt.Sprintf("暂停全部下载（%d）", active)
				if active == 0 {
					pauseLabel = fmt.Sprintf("继续全部下载（%d）", resumable)
				}
				s.batchButton(c, allDownloadsKey, pauseLabel, func() {
					s.changeDownloadBatch(nil, active > 0)
				})
			}
		})
		if queued > 0 {
			options := downloadFilterOptions
			selected := downloadFilterIndex(s.DownloadFilter)
			filters := ui.SegmentedBase(c.Key("download-filter"), &selected, len(options))
			filterKeyboard := filters.Track.FocusVisible()
			track := filters.Track.Label("下载状态").Gap(4).Padding(4).Radius(radiusControl).Background(pal.sunken).Border(1, pal.line)
			if downloadFilterNeedsWrap(availW, textSize(c, textControl), stateCounts, queued) {
				track.Wrap().FillWidth()
			} else {
				track.AlignSelf(ui.Start)
			}
			track.Children(func() {
				var activeFilter ui.Element
				activeFilterKey := ""
				for index, option := range options {
					filter, label := option.filter, option.label
					count := stateCounts[filter]
					if filter == downloadsAll {
						count = queued
					}
					active := selected == index
					idleColor := pal.muted
					if count == 0 {
						idleColor = pal.subtle
					} else if filter == downloadsFailed {
						idleColor = pal.warningInk
					}
					seg := filters.Segment(index).Label(label).Padding(compactPaddingY, compactPaddingX).Radius(radiusSmall).Shrink(0).FontSize(textSize(c, textControl)).FontWeight(500).Cursor(ui.CursorPointer).TextColor(idleColor)
					if seg.FocusVisible() {
						filterKeyboard = true
					}
					if active {
						seg.TextColor(pal.ink).FontWeight(600)
						if filter == downloadsFailed && count > 0 {
							seg.TextColor(pal.warningInk)
						}
						activeFilter = seg
						activeFilterKey = fmt.Sprintf("%d", filter)
					} else if seg.Hovered() {
						seg.TextColor(pal.ink)
					}
					tactile(seg).Children(func() {
						tabular(ui.Textf(c, "%s %d", label, count)).SingleLine().ContentTransition(ui.ContentTransition{Numeric: true, Animation: &contentMotion})
					})
				}
				s.paintElasticIndicator(c, "download-filter", track, activeFilterKey, activeFilter, elasticIndicatorStyle{
					fill:         pal.segThumb,
					radius:       radiusSmall,
					shadow:       true,
					shadowColor:  pal.cardShadow,
					topHighlight: pal.topHighlight,
				}, filterKeyboard || s.downloadFilterNav.keyboard)
			}).OnChange(func() {
				s.selectDownloadFilter(options[selected].filter, filterKeyboard)
			})
		}
		ids := queue.ids
		reflowDuration := gridReflowDuration
		if s.downloadReflowKeyboard {
			reflowDuration = gridKeyboardReflowDuration
		}
		if !s.Busy {
			s.downloadReflowKeyboard = false
		}
		filterPrefix := fmt.Sprintf("%d\x00", s.DownloadFilter)
		filterQuery := filterPrefix + query
		searchDuration := gridSearchDuration
		if s.downloadFilterNav.keyboard && listMotion.ready && !strings.HasPrefix(listMotion.query, filterPrefix) {
			searchDuration = gridKeyboardReflowDuration
		}
		listMotion.sync(c, s.viewFrame, filterQuery, s.downloadFilterNav.disjointGen, ids, searchDuration, reflowDuration, s.reducedMotion(c), s.windowResized)
		if queued == 0 {
			key, title, message, action := "downloads-idle-empty", "当前没有进行中的任务", "已结束的任务可在上方「下载记录」中查看。", "我的追番"
			page := "following"
			if len(s.Downloads) == 0 {
				key, title, message, action = "downloads-empty", "还没有下载任务", "", "浏览番剧"
				page = "browse"
			}
			otherKey := "downloads-empty"
			if key == otherKey {
				otherKey = "downloads-idle-empty"
			}
			s.clearReducedReveal(otherKey)
			s.clearReducedReveal("downloads-filter-host")
			host := ui.Column(c.Key(key)).Grow(1).FillWidth()
			if listMotion.duration == 0 {
				host.Transition(s.listEmptyTransition(c, true))
				s.applyReducedReveal(c, key, host)
			} else {
				delete(s.revealFades, key)
			}
			listMotion.measureViewport(host)
			listMotion.capture(key, "", host, nil)
			host.Children(func() {
				s.empty(c, title, message, action, func() { s.enterPage(page) })
			})
			return
		}
		s.clearReducedReveal("downloads-empty")
		s.clearReducedReveal("downloads-idle-empty")
		filterNav := &s.downloadFilterNav
		if s.windowResized {
			filterNav.dir = 0
		}
		filterDir := float32(filterNav.dir)
		slideDir := float32(0)
		if filterNav.disjoint {
			slideDir = filterDir
		}
		filterHost := ui.Box(c.Key("downloads-filter-host")).Grow(1).MinHeight(0).FillWidth().Transition(s.listBodyTransition(c, true))
		listMotion.measureViewport(filterHost)
		if !s.windowResized && slideDir != 0 {
			filterHost.ChildExit(ui.Motion{X: -16 * slideDir})
		}
		s.applyReducedReveal(c, "downloads-filter-host", filterHost)
		s.fadeDownloadFilterSwitch(c, filterHost)
		filterHost.Children(func() {
			filterView := ui.Column(c.Key(fmt.Sprintf("downloads-filter-view-%d", filterNav.disjointGen))).Fill().MinHeight(0).Gap(outerGap)
			if !s.windowResized {
				filterView.Transition(downloadFilterViewTransition(slideDir, filterNav.keyboard))
			}
			filterView.Children(func() {
				filterKeyPrefix := fmt.Sprintf("downloads-g%d-", filterNav.disjointGen)
				searchEmptyReveal := filterKeyPrefix + "search-empty"
				filterEmptyReveal := filterKeyPrefix + "filter-empty"
				if len(visible) == 0 {
					if strings.TrimSpace(s.DownloadSearch) != "" {
						empty := ui.Column(c.Key("downloads-search-empty")).Grow(1).FillWidth().Background(pal.canvas)
						listMotion.capture(searchEmptyReveal, "", empty, nil)
						empty.Children(func() {
							s.empty(c, "没有匹配的下载", "", "清除搜索", func() { s.clearDownloadSearch() })
						})
						return
					}
					empty := ui.Column(c.Key("downloads-filter-empty")).Grow(1).FillWidth().Background(pal.canvas)
					listMotion.capture(filterEmptyReveal, "", empty, nil)
					empty.Children(func() {
						var clearBtn ui.Element
						clearBtn = s.empty(c, "这个筛选下没有下载", "", "查看全部下载", func() {
							s.selectDownloadFilter(downloadsAll, clearBtn.FocusVisible())
						})
					})
					return
				}
				listBody := ui.Column(c.Key("downloads-list-body")).Grow(1).MinHeight(0).FillWidth().Gap(outerGap)
				listBody.Children(func() {
					var dlScroll ui.Element
					renderGroupHeader := func(c *ui.Context, group downloadQueueGroup, open, animateCollapse bool, dlScroll ui.Element, dlViewport ui.Rect) {
						setCollapsed := func(collapsed, keyboard bool) {
							if s.CollapsedDownloads == nil {
								s.CollapsedDownloads = make(map[string]bool)
							}
							s.CollapsedDownloads[group.animeID] = collapsed
							if animateCollapse {
								listMotion.pending, listMotion.keyboard = group.animeID, keyboard
								listMotion.taskCount = len(group.indices)
							}
						}
						toggle := "收起"
						if !open {
							toggle = "展开"
						}
						header := ui.Column(c.Key(fmt.Sprintf("download-group-header-%s-f%d", group.animeID, s.DownloadFilter))).Gap(4).Background(pal.canvas)
						menuOpen := ui.Local(header, rowMenuOpenKey{}, func() bool { return false })
						if s.exclusiveBusy() {
							*menuOpen = false
						}
						var chevronAngle float32
						listMotion.capture("header-"+group.animeID, "", header, &chevronAngle)
						chevron := func() {
							listMotion.chevron(c, group.animeID, open, pal.muted, &chevronAngle)
						}
						header.Children(func() {
							actions := func() {
								counts := queue.batchByAnimeID[group.animeID]
								if counts.pausable > 0 {
									label := fmt.Sprintf("暂停本番剧（%d）", counts.pausable)
									var pauseBtn ui.Element
									key := batchButtonKey(&group)
									pauseBtn = s.batchButton(c, key, label, func() {
										if pauseBtn.FocusVisible() && search.Valid() {
											search.Focus(ui.FocusOptions{PreventScroll: true})
										}
										s.changeDownloadBatch(&group, true)
									}).Label(label + " " + s.anime(group.animeID).Title).Tooltip("包含筛选和搜索隐藏的任务")
								}
								menuKey := "remove-group-menu-" + group.animeID
								menu := ui.MenuBase(c.Key(menuKey), menuOpen)
								trigger := menu.Trigger.Label("下载分组操作 "+s.anime(group.animeID).Title).Tooltip("更多操作").
									Size(iconButtonSize, iconButtonSize).Center().Radius(radiusControl).TextColor(pal.muted).Cursor(ui.CursorPointer).Disabled(s.exclusiveBusy())
								if trigger.Hovered() || *menuOpen {
									trigger.Background(pal.chrome).TextColor(pal.ink)
								}
								tactile(trigger).Children(func() { icon(c, "more") })
								items := []cascadingMenuItem{
									{Key: "folder", Label: "打开番剧文件夹", Disabled: s.OpenFolder == nil || group.folder == "", Action: func() {
										s.OpenFolder(group.folder)
									}},
									{Key: "detail", Label: "查看详情", ActionFrom: func(item ui.Element) {
										s.downloadDetailNav = downloadDetailNavigation{
											animeID:   group.animeID,
											keyboard:  item.FocusVisible() || trigger.FocusVisible(),
											focusBack: true,
										}
										s.openFollowedResources(group.animeID, "downloads")
									}},
									{Key: "remove", Label: fmt.Sprintf("批量删除（%d）", counts.total), AccessLabel: "批量删除 " + s.anime(group.animeID).Title, Disabled: s.Busy, Danger: true, ActionFrom: func(item ui.Element) {
										s.openDownloadGroupRemoval(group.animeID, menuKey, item)
									}},
								}
								s.rowActionMenuPopup(c, menu, trigger, menuKey, ui.AnchorBottomEnd, ui.AnchorTopEnd, menuOpen, items, true, true)
								if s.downloadDetailNav.animeID == group.animeID {
									*returnDetailBtn = trigger
								}
								if menuKey == s.removeDialogNav.triggerKey && trigger.InView() && !trigger.IsDisabled() {
									s.removePanelMotion.returnTo = trigger.Bounds()
									s.restoreModalDialogFocus(&s.removeDialogNav, s.RemovePrompt, menuKey, trigger)
								}
							}
							renderTitle := func() ui.Element {
								title := heading(c.Key("download-group-title-"+group.animeID), s.anime(group.animeID).Title).Transition(ui.ElementTransition{Duration: -1})
								font := ui.Font{Family: c.Theme().Font, Size: textSize(c, textSection), Weight: 600, LineHeight: 1.35}
								s.trackDownloadDetailTitle(c, title, dlScroll, group.animeID, font)
								return title
							}
							if textScale(c) > 1 {
								titleBtn := ui.ButtonBase(c.Key("toggle-group-title-" + group.animeID)).
									Label(toggle + " " + s.anime(group.animeID).Title).
									FillWidth().Row().AlignItems(ui.Center).Gap(8).Radius(radiusSmall).Cursor(ui.CursorPointer)
								titleBtn.Children(func() {
									chevron()
									renderTitle().Grow(1).MinWidth(0)
								}).OnClick(func() { setCollapsed(open, titleBtn.FocusVisible()) })
								caption(c, group.summary)
								ui.Row(c).AlignItems(ui.Center).Gap(controlGap).Wrap().Children(actions)
							} else {
								ui.Row(c).AlignItems(ui.Center).Gap(12).Children(func() {
									titleBtn := ui.ButtonBase(c.Key("toggle-group-title-"+group.animeID)).
										Label(toggle+" "+s.anime(group.animeID).Title).
										Row().AlignItems(ui.Center).Gap(12).Padding(4, 8, 4, 0).MinWidth(0).Shrink(1).Radius(radiusSmall).Cursor(ui.CursorPointer)
									if titleBtn.Hovered() {
										titleBtn.Background(pal.chrome)
									}
									tactile(titleBtn).Children(func() {
										chevron()
										renderTitle().MinWidth(0).Shrink(1)
										if summaryBesideTitle {
											tabular(caption(c, group.summary)).MinWidth(0).Shrink(1)
										}
									}).OnClick(func() { setCollapsed(open, titleBtn.FocusVisible()) })
									ui.Spacer(c)
									ui.Row(c).AlignItems(ui.Center).Gap(controlGap).Shrink(0).Children(actions)
								})
								if !summaryBesideTitle {
									tabular(caption(c, group.summary))
								}
							}
						})
					}
					renderGroupMeta := func(c *ui.Context, group downloadQueueGroup) {
						totals := ""
						if group.overflow {
							totals = "总大小超出可显示范围"
						} else if group.bytes > 0 {
							share := float64(group.done) / float64(group.bytes)
							box := ui.Box(c.Key("download-group-progress-" + group.animeID)).Height(progressBarHeight)
							listMotion.capture("progress-"+group.animeID, group.animeID, box, nil)
							value := box.Animate("value", float32(share), 360*time.Millisecond)
							box.Children(func() {
								ui.Progress(c, float64(value)).Height(progressBarHeight).Radius(progressBarRadius).TextColor(pal.accent).Background(pal.sunken)
							})
							totals = "已下载 " + byteSizeText(group.done) + " / " + byteSizeText(group.bytes)
							if group.done == 0 {
								totals = "已下载 0 B / " + byteSizeText(group.bytes)
							}
							if group.unknown > 0 {
								totals = fmt.Sprintf("%s（另有 %d 条大小未知）", totals, group.unknown)
							}
						} else {
							totals = fmt.Sprintf("%d 条大小未知", group.unknown)
						}
						summary := ui.Row(c).Wrap().AlignItems(ui.Center).Gap(16).Background(pal.canvas)
						listMotion.capture("summary-"+group.animeID, group.animeID, summary, nil)
						summary.Children(func() {
							tabular(caption(c, totals))
							if group.sharedFolder != "" {
								mono(caption(c, "保存位置："+group.sharedFolder))
							}
						})
					}
					rowMotion := reorderRowTransition(s.windowResized)
					rowMotion.Enter, rowMotion.Exit = nil, nil
					if listMotion.duration > 0 {
						rowMotion = ui.ElementTransition{Duration: -1}
					}
					renderTaskRow := func(c *ui.Context, group downloadQueueGroup, pos int, dlViewport ui.Rect) {
						idx := group.indices[pos]
						d := s.Downloads[idx]
						if pos > 0 {
							line := ui.Divider(c.Key("download-sep-" + d.ID)).Background(pal.line).Transition(rowMotion)
							listMotion.capture("separator-"+d.ID, group.animeID, line, nil)
						}
						row := ui.Column(c.Key("download-"+d.ID)).Padding(12, 12, 4).Gap(8).Radius(radiusControl).Background(pal.canvas).Transition(rowMotion)
						listMotion.capture("task-"+d.ID, group.animeID, row, nil)
						if row.Hovered() {
							row.Background(pal.chrome)
						}
						row.Children(func() {
							label := releaseLabel(d.Episode, d.Title)
							versionSummary := s.cachedDownloadRowVersionSummary(d)
							ui.Column(c).FillWidth().Gap(4).Children(func() {
								ui.Row(c).Wrap().AlignItems(ui.Center).Gap(8).Children(func() {
									ui.Row(c).Wrap().AlignItems(ui.Center).Gap(8).Grow(1).MinWidth(0).Children(func() {
										if label != "" {
											tabular(ui.Text(c, label)).FontSize(textSize(c, textBody)).FontWeight(600).LineHeight(1.35).TextColor(pal.ink)
											if versionSummary != "" {
												tabular(ui.Text(c, versionSummary)).FontSize(textSize(c, textControl)).FontWeight(500).LineHeight(1.35).TextColor(pal.muted)
											}
										} else {
											primaryTitle := ui.Text(c, d.Title).FontSize(textSize(c, textBody)).FontWeight(500).LineHeight(1.35).TextColor(pal.ink).Tooltip(d.Title).MinWidth(0)
											if textScale(c) <= 1 {
												primaryTitle.SingleLine()
											}
										}
									})
									switch {
									case d.Failed:
										statusPill(c, "失败", pal.warningInk, pal.warningWash)
									case d.Stopped && d.Progress < 1:
										caption(c, "已停止")
									case d.Paused:
										caption(c, "已暂停")
									case d.Queued:
										caption(c, "排队中")
									case d.Progress >= 1:
										ui.Text(c, "已完成，分享中").FontSize(textSize(c, textMeta)).FontWeight(500).TextColor(pal.ink)
									default:
										statusPill(c, "下载中", pal.accentInk, pal.accentWash)
									}
								})
								if label != "" {
									mono(ui.Text(c, d.Title)).SingleLine().Tooltip(d.Title).FontSize(textSize(c, textMeta)).FontWeight(400).LineHeight(1.35).TextColor(pal.muted).FillWidth().MinWidth(0)
								} else if versionSummary != "" {
									tabular(caption(c, versionSummary))
								}
							})
							barCol := pal.accent
							switch {
							case d.Failed:
								barCol = pal.warningInk
							case d.Stopped && d.Progress < 1, d.Paused, d.Queued:
								barCol = pal.subtle
							case d.Progress >= 1:
								barCol = pal.muted
							}
							progress := ui.Box(c.Key("transfer-progress")).Height(progressBarHeight)
							value := progress.Animate("value", float32(d.Progress), 360*time.Millisecond)
							progress.Children(func() {
								ui.Progress(c, float64(value)).Height(progressBarHeight).Radius(progressBarRadius).TextColor(barCol).Background(pal.sunken)
							})
							metrics := func() {
								tabular(ui.Textf(c, "%.0f%%", d.Progress*100)).FontSize(textSize(c, textControl)).FontWeight(600).TextColor(pal.ink).ContentTransition(ui.ContentTransition{Numeric: true, Animation: &contentMotion})
								if bytes := sizeBytes(d.Bytes, d.MB); bytes > 0 {
									done := byteSizeText(downloadDoneBytes(d))
									if downloadDoneBytes(d) == 0 {
										done = "0 B"
									}
									tabular(caption(c, done+" / "+byteSizeText(bytes)))
								} else {
									caption(c, "大小未知")
								}
								speeds := speedText(d.DownSpeed, false) + "   " + speedText(d.UpSpeed, true)
								if eta := downloadETA(d); eta != "" {
									speeds += "   " + eta
								}
								tabular(caption(c, speeds))
							}
							busy := s.taskBusy(d.ID)
							button := func(key, label string, run func()) ui.Element {
								control := compactQuiet(c, key, label, run)
								listMotion.bindAction(key, control, run)
								return control
							}
							primaryButton := func(kind taskAction, label string, run func()) ui.Element {
								key := kind.key(d.ID)
								control := rowAction(c, key, s.taskLabel(d.ID, kind, label), run)
								listMotion.bindAction(key, control, run)
								return control
							}
							secondaryActions := func() {
								if d.Progress >= 1 && !d.Failed {
									button(playAction.key(d.ID), s.taskLabel(d.ID, playAction, "播放"), func() { s.playDownload(idx) }).TextColor(pal.accentInk).Disabled(busy)
									var filesBtn ui.Element
									filesKey := "files-" + d.ID
									filesBtn = button(filesKey, "查看文件", func() {
										s.beginModalDialog(&s.filesDialogNav, filesKey, filesBtn.Bounds(), filesBtn.FocusVisible())
										s.openFiles(idx)
									}).Disabled(busy)
									s.trackFilesPanelTrigger(filesKey, filesBtn)
									s.restoreModalDialogFocus(&s.filesDialogNav, s.FilesOpen, filesKey, filesBtn)
								}
								button("open-folder-"+d.ID, "打开文件夹", func() {
									if s.OpenFolder != nil {
										s.OpenFolder(d.Folder)
									}
								}).Disabled(s.OpenFolder == nil || d.Folder == "")
								var rm ui.Element
								rmKey := "remove-" + d.ID
								rm = button(rmKey, "删除", func() {
									s.beginModalDialog(&s.removeDialogNav, rmKey, rm.Bounds(), rm.FocusVisible())
									s.RemovePrompt, s.RemoveID = true, d.ID
								}).Disabled(s.Busy)
								if rm.Hovered() {
									rm.TextColor(pal.errorInk)
								}
								if rmKey == s.removeDialogNav.triggerKey && rm.InView() && !rm.IsDisabled() {
									s.removePanelMotion.returnTo = rm.Bounds()
									s.restoreModalDialogFocus(&s.removeDialogNav, s.RemovePrompt, rmKey, rm)
								}
							}
							primaryTransferAction := func() {
								if d.Failed {
									if d.NeedsManualRetry || d.TransferConflict {
										s.fileConflictAction(c, d, "remove-conflict-"+d.ID)
										return
									}
									primaryButton(retryAction, "重试", func() { s.retryDownload(idx) }).TextColor(pal.warningInk).Disabled(busy)
									return
								}
								if d.Paused || (d.Stopped && d.Progress < 1) {
									primaryButton(transferAction, "继续", func() { s.pauseDownload(idx) }).Disabled(busy)
								} else if d.Progress < 1 {
									primaryButton(transferAction, "暂停", func() { s.pauseDownload(idx) }).Disabled(busy)
								} else if !d.Stopped {
									var stop ui.Element
									stop = primaryButton(stopSharingAction, "停止分享", func() {
										s.downloadReflowKeyboard = stop.FocusVisible()
										s.stopDownload(idx)
									}).Disabled(busy)
								}
							}
							actionRow := func() {
								if textScale(c) > 1 {
									primaryTransferAction()
									if !(d.Failed && (d.NeedsManualRetry || d.TransferConflict)) {
										intentGroupIn(c, row, dlViewport, false, secondaryActions).Wrap()
									}
									return
								}
								if !(d.Failed && (d.NeedsManualRetry || d.TransferConflict)) {
									intentGroupIn(c, row, dlViewport, false, secondaryActions).Wrap()
								}
								primaryTransferAction()
							}
							if textScale(c) > 1 {
								ui.Row(c).Wrap().AlignItems(ui.Center).Gap(8).Children(metrics)
								ui.Row(c).Wrap().AlignItems(ui.Center).Gap(8).Children(actionRow)
							} else {
								ui.Row(c).AlignItems(ui.Center).Gap(16).Children(func() {
									metrics()
									ui.Spacer(c)
									actionRow()
								})
							}
							if d.Folder != "" && d.Folder != group.sharedFolder {
								mono(caption(c, "保存位置："+d.Folder))
							}
							if d.Progress >= 1 && !d.Stopped {
								uploaded := d.UploadedMB * 1e6
								if d.UploadedBytes != 0 {
									uploaded = float64(d.UploadedBytes)
								}
								bytes := d.DownloadedBytes
								if bytes == 0 {
									bytes = sizeBytes(d.Bytes, d.MB)
								}
								if bytes > 0 && uploaded >= 0 {
									tabular(caption(c, fmt.Sprintf("分享率 %.2f，%s", uploaded/float64(bytes), seedTimeText(d.SeedSeconds))))
								} else {
									tabular(caption(c, "大小未知，分享率未知，"+seedTimeText(d.SeedSeconds)))
								}
							}
							if d.NeedsManualRetry || d.TransferConflict {
								return
							}
							if d.Error != "" {
								ui.Text(c, d.Error).FontSize(textSize(c, textMeta)).TextColor(pal.warningInk).LineHeight(1.5)
							} else if d.Failed {
								ui.Text(c, "下载失败，请检查网络后重试。").FontSize(textSize(c, textMeta)).TextColor(pal.warningInk).LineHeight(1.5)
							}
						})
					}
					renderGroup := func(c *ui.Context, group downloadQueueGroup, dlScroll ui.Element, dlViewport ui.Rect) {
						open := !s.CollapsedDownloads[group.animeID]
						groupCol := ui.Column(c.Key("download-group-" + group.animeID)).Gap(12)
						if listMotion.duration == 0 {
							transition := s.downloadGroupTransition(c)
							transition.Enter, transition.Exit = nil, nil
							groupCol.Transition(transition)
						} else {
							groupCol.Transition(ui.ElementTransition{Duration: -1})
						}
						groupCol.Children(func() {
							renderGroupHeader(c, group, open, true, dlScroll, dlViewport)
							if !open {
								return
							}
							panel := ui.Column(c.Key("download-group-tasks-" + group.animeID)).Shrink(0).Gap(12)
							listMotion.measureBody(group.animeID, panel)
							panel.Children(func() {
								renderGroupMeta(c, group)
								ui.Column(c).Gap(0).Children(func() {
									for pos := range group.indices {
										renderTaskRow(c, group, pos, dlViewport)
									}
								})
							})
						})
					}
					if len(visible) >= virtualListThreshold {
						rows := s.downloadQueueRows(queue)
						dlScroll = ui.List(c.Key("download-list"), &s.downloadQueueList, len(rows)).TrackScroll(&s.DownloadScroll).Grow(1).MinHeight(0).
							ItemKey(func(pos int) any {
								item := rows[pos]
								group := queue.groups[item.groupIndex]
								switch item.kind {
								case downloadQueueRowHeader:
									return "header-" + group.animeID
								case downloadQueueRowMeta:
									return "meta-" + group.animeID
								default:
									return "task-" + s.Downloads[group.indices[item.taskPos]].ID
								}
							})
						listMotion.measureViewport(dlScroll)
						dlScroll.Rows(func(row ui.ListRow) {
							item := rows[row.Index]
							group := queue.groups[item.groupIndex]
							dlViewport := dlScroll.Bounds()
							switch item.kind {
							case downloadQueueRowHeader:
								open := !s.CollapsedDownloads[group.animeID]
								topPad := float32(0)
								if item.groupIndex > 0 {
									topPad = groupGap
								}
								bottomPad := float32(0)
								if open {
									bottomPad = 12
								}
								ui.Column(row.Context).FillWidth().Padding(topPad, 0, bottomPad, 0).Children(func() {
									renderGroupHeader(row.Context, group, open, false, dlScroll, dlViewport)
								})
							case downloadQueueRowMeta:
								ui.Column(row.Context).FillWidth().Gap(12).Padding(0, 0, 12, 0).Children(func() {
									renderGroupMeta(row.Context, group)
								})
							case downloadQueueRowTask:
								ui.Column(row.Context).FillWidth().Gap(0).Children(func() {
									renderTaskRow(row.Context, group, item.taskPos, dlViewport)
								})
							}
						})
					} else {
						dlScroll = ui.Scroll(c.Key("download-list")).TrackScroll(&s.DownloadScroll).Grow(1).MinHeight(0)
						listMotion.measureViewport(dlScroll)
						dlViewport := dlScroll.Bounds()
						dlScroll.Children(func() {
							ui.Column(c).Gap(groupGap).Children(func() {
								for _, group := range queue.groups {
									renderGroup(c, group, dlScroll, dlViewport)
								}
							})
						})
					}
					listMotion.measureViewport(dlScroll)
					policyText := "全局上传上限 " + s.Upload + "；完成后" + s.seedStopRule() + "。"
					policyBtn := ui.ButtonBase(c.Key("download-policy-link")).
						Label(policyText).Tooltip("前往设置修改上传与分享限额").
						Padding(4, 8, 4, 0).Radius(radiusSmall).AlignSelf(ui.Start).Cursor(ui.CursorPointer)
					if policyBtn.Hovered() {
						policyBtn.Background(pal.chrome)
					}
					tactile(policyBtn).Children(func() {
						ui.Text(c, policyText).FontSize(textSize(c, textMeta)).FontWeight(400).LineHeight(1.5).TextColor(pal.muted)
					}).OnClick(func() {
						s.showAdvancedSettings, s.focusTransferSettings = true, true
						s.enterPage("settings")
					})
				})
			})
		})
	})
}

const downloadHistoryMenuPrefix = "download-history-menu-"

const virtualListThreshold = 48

func (s *State) downloadHistoryBody(c *ui.Context, hidden []int, insetX float32, bodyTransition ui.ElementTransition) {
	pal := colors(c)
	motion := &s.downloadHistoryNav.title
	histBody := ui.Box(c.Key("downloads-history-body")).Fill().MinHeight(0).Padding(0, insetX, 24).Transition(bodyTransition)
	histBody.Children(func() {
		if len(hidden) == 0 {
			s.clearReducedReveal("download-history-list")
			empty := func() {
				var emptyBack ui.Element
				emptyBack = s.empty(c, "还没有下载记录", "", "返回当前下载", func() {
					s.closeDownloadHistory(emptyBack.FocusVisible())
				})
			}
			if motion.duration != 0 {
				ui.Column(c.Key("downloads-history-empty")).Grow(1).FillWidth().Children(empty)
			} else {
				s.listEmptyHost(c, "downloads-history-empty", "downloads-history-empty", true, empty)
			}
			return
		}
		s.clearReducedReveal("downloads-history-empty")
		buildRow := func(c *ui.Context, pos int) {
			idx := hidden[pos]
			d := s.Downloads[idx]
			if pos > 0 {
				ui.Divider(c.Key("download-history-sep-" + d.ID)).Background(pal.line).Transition(reorderRowTransition(s.windowResized))
			}
			title := s.anime(d.AnimeID).Title
			if title == "" {
				title = d.Title
			}
			row := ui.Column(c.Key("download-history-"+d.ID)).Padding(16, 12).Gap(8).Radius(radiusControl).Transition(reorderRowTransition(s.windowResized))
			menuOpen := ui.Local(row, rowMenuOpenKey{}, func() bool { return false })
			if row.Hovered() || *menuOpen {
				row.Background(pal.chrome)
			}
			row.Children(func() {
				ui.Row(c).Wrap().AlignItems(ui.Center).Gap(12).Children(func() {
					heading(c, title)
					if label := releaseLabel(d.Episode, d.Title); label != "" {
						caption(c, label)
					}
					ui.Spacer(c)
					busy := s.taskBusy(d.ID)
					menuKey := downloadHistoryMenuPrefix + d.ID
					var menuTrigger ui.Element
					menuTrigger = s.compactRowActionMenu(
						c,
						menuKey,
						"管理",
						"下载记录操作 "+d.ID,
						menuOpen,
						busy,
						ui.AnchorBottomEnd,
						ui.AnchorTopEnd,
						[]cascadingMenuItem{
							{Key: "files", Label: "查看文件", Disabled: busy, ActionFrom: func(item ui.Element) {
								s.beginModalDialog(&s.filesDialogNav, menuKey, item.Bounds(), item.FocusVisible() || menuTrigger.FocusVisible())
								s.openFiles(idx)
							}},
							{Key: "play", Label: "播放", Disabled: busy, Action: func() { s.playDownload(idx) }},
							{Key: "open-folder", Label: "打开文件夹", Disabled: busy || s.OpenFolder == nil || d.Folder == "", Action: func() { s.OpenFolder(d.Folder) }},
							{Key: "remove-divider", Separator: true},
							{Key: "remove", Label: "删除或重新下载", Disabled: s.Busy, Danger: true, ActionFrom: func(item ui.Element) {
								s.beginModalDialog(&s.removeDialogNav, menuKey, item.Bounds(), item.FocusVisible() || menuTrigger.FocusVisible())
								s.RemovePrompt, s.RemoveID = true, d.ID
							}},
						},
						true,
					)
					s.trackFilesPanelTrigger(menuKey, menuTrigger)
					s.restoreModalDialogFocus(&s.filesDialogNav, s.FilesOpen, menuKey, menuTrigger)
					if s.removeDialogNav.triggerKey == menuKey && menuTrigger.InView() && !menuTrigger.IsDisabled() {
						s.removePanelMotion.returnTo = menuTrigger.Bounds()
						s.restoreModalDialogFocus(&s.removeDialogNav, s.RemovePrompt, menuKey, menuTrigger)
					}
				})
				mono(ui.Text(c, d.Title)).SingleLine().Tooltip(d.Title).FontSize(textSize(c, textMeta)).TextColor(pal.muted).LineHeight(1.5).FillWidth().MinWidth(0)
				tabular(caption(c, fmt.Sprintf("已完成 %s，分享已结束", byteSizeText(sizeBytes(d.Bytes, d.MB)))))
				mono(caption(c, "保存位置："+d.Folder))
			})
		}
		var histScroll ui.Element
		if len(hidden) >= virtualListThreshold {
			histScroll = ui.List(c.Key("download-history-list"), &s.downloadHistoryList, len(hidden)).
				TrackScroll(&s.DownloadHistoryScroll).Grow(1).MinHeight(0).
				ItemKey(func(pos int) any { return s.Downloads[hidden[pos]].ID })
			histScroll.Rows(func(row ui.ListRow) {
				ui.Column(row.Context).Gap(0).FillWidth().Children(func() { buildRow(row.Context, row.Index) })
			})
		} else {
			histScroll = ui.Scroll(c.Key("download-history-list")).TrackScroll(&s.DownloadHistoryScroll).Grow(1).MinHeight(0)
			histScroll.Children(func() {
				ui.Column(c).Gap(0).Children(func() {
					for pos := range hidden {
						buildRow(c, pos)
					}
				})
			})
		}
		if motion.duration == 0 {
			histScroll.Transition(s.listBodyTransition(c, true))
			s.applyReducedReveal(c, "download-history-list", histScroll)
		}
	})
}

func (s *State) settings(c *ui.Context) {
	pal := colors(c)
	insetX := pageInsetX(c)
	topPad := float32(36)
	if textScale(c) > 1.5 {
		topPad = 24
	}
	scroller := ui.Scroll(c.Key("settings-scroll")).TrackScroll(&s.SettingsScroll).Grow(1).MinHeight(0).Padding(topPad, insetX, 48)
	s.settingsTitle.measurePage(scroller, insetX, topPad)
	scroller.Children(func() {
		ui.Column(c).MaxWidth(settingsMaxWidth).Gap(40).Children(func() {
			s.settingsTitle.pageTitle(pageTitle(c, settingsTitle))
			ui.Column(c.Key("settings-section-appearance")).FillWidth().Gap(16).Transition(s.panelPositionTransition(c)).Children(func() {
				heading(c, "外观与动效")
				ui.Column(c).FillWidth().Gap(0).Children(func() {
					ui.Column(c).FillWidth().Gap(12).Padding(0, 0, 16, 0).Children(func() {
						s.appearanceSettings(c)
					})
					ui.Divider(c).Background(pal.line)
					ui.Box(c).FillWidth().Padding(16, 0, 0, 0).Children(func() {
						ui.Checkbox(c.Key("reduce-effects"), &s.ReduceEffects, "减少动态效果").OnChange(s.save).Disabled(s.Busy)
					})
				})
			})
			ui.Column(c.Key("settings-section-download")).FillWidth().Gap(16).Transition(s.panelPositionTransition(c)).Children(func() {
				heading(c, "下载")
				ui.Row(c.Key("settings-download-location")).FillWidth().Wrap().AlignItems(ui.Center).Gap(16).Transition(s.panelPositionTransition(c)).Children(func() {
					ui.Column(c).Grow(1).MinWidth(min(float32(220), textSize(c, textBody)*10)).Gap(4).Children(func() {
						ui.Text(c, "下载位置").FontSize(textSize(c, textBody)).FontWeight(500).TextColor(pal.ink).LineHeight(1.5)
						mono(ui.Text(c, s.Root)).FontSize(textSize(c, textMeta)).TextColor(pal.muted).LineHeight(1.5).Selectable()
					})
					secondary(c, "choose-folder", "选择文件夹", func() {
						if s.PickFolder != nil {
							s.PickFolder()
						}
					}).Disabled(s.Busy || s.PickFolder == nil)
				})
			})
			ui.Column(c.Key("settings-section-player")).FillWidth().Transition(s.panelPositionTransition(c)).Children(func() {
				s.playerSettings(c)
			})
			ui.Column(c.Key("settings-section-notify")).FillWidth().Transition(s.panelPositionTransition(c)).Children(func() {
				s.notificationSettings(c)
			})
			ui.Column(c.Key("settings-section-window")).FillWidth().Transition(s.panelPositionTransition(c)).Children(func() {
				s.windowSettings(c)
			})
			ui.Column(c.Key("settings-section-update")).FillWidth().Transition(s.panelPositionTransition(c)).Children(func() {
				s.softwareUpdateSettings(c)
			})
			ui.Column(c.Key("settings-advanced")).FillWidth().Gap(16).Transition(s.panelPositionTransition(c)).Children(func() {
				label := "高级设置"
				if s.showAdvancedSettings {
					label = "收起高级设置"
				}
				s.disclosureToggle(c, "settings-advanced-toggle", label, label, s.showAdvancedSettings, false, pal.accentInk, func() {
					s.showAdvancedSettings = !s.showAdvancedSettings
				}).AlignSelf(ui.Start)
				if s.showAdvancedSettings {
					ui.Column(c.Key("settings-section-download-advanced")).FillWidth().Gap(16).Transition(s.panelPositionTransition(c)).Children(func() {
						heading(c, "下载参数")
						ui.Column(c).FillWidth().Gap(0).Children(func() {
							ui.Column(c).FillWidth().Gap(8).Padding(0, 0, 12, 0).Children(func() {
								ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(16).Children(func() {
									ui.Text(c, "同时下载任务数").FontSize(textSize(c, textBody)).FontWeight(500).TextColor(pal.ink).LineHeight(1.5).Grow(1).MinWidth(min(float32(200), textSize(c, textBody)*10))
									ui.Row(c).AlignItems(ui.Center).Gap(12).Children(func() {
										applyControlShadow(c, tabular(ui.TextInput(c.Key("download-limit"), &s.downloadLimitDraft))).Label("填写同时下载任务数").
											Width(textSize(c, textControl) * 5).MinHeight(inputHeight(c)).Radius(radiusSmall).Background(pal.surface).
											OnChange(func() { s.downloadLimitNotice = "" }).OnSubmit(s.saveDownloadLimit).Disabled(s.Busy)
										caption(c, "个")
										secondary(c, "save-download-limit", "保存", s.saveDownloadLimit).Label("保存同时下载任务数").
											Disabled(s.Busy || s.downloadLimitDraft == downloadLimitText(s.DownloadLimit))
									})
								})
								if s.downloadLimitNotice != "" {
									notice := ui.Box(c.Key("download-limit-notice")).FillWidth().
										Transition(s.collapseShiftTransition(c)).
										Children(func() {
											if s.downloadLimitError {
												ui.Text(c, s.downloadLimitNotice).FontSize(textSize(c, textMeta)).TextColor(pal.errorInk).LineHeight(1.5)
											} else {
												caption(c, s.downloadLimitNotice)
											}
										})
									s.applyReducedReveal(c, "download-limit-notice", notice)
								} else {
									s.clearReducedReveal("download-limit-notice")
								}
							})
							ui.Divider(c).Background(pal.line)
							ui.Column(c.Key("settings-download-trackers")).FillWidth().Padding(12, 0, 0, 0).Transition(s.panelPositionTransition(c)).Children(func() {
								s.trackerSettings(c)
							})
						})
					})
					ui.Column(c.Key("settings-section-source")).FillWidth().Gap(16).Transition(s.panelPositionTransition(c)).Children(func() {
						heading(c, "番剧来源")
						ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(16).Children(func() {
							ui.Text(c, "蜜柑计划线路").FontSize(textSize(c, textBody)).FontWeight(500).TextColor(pal.ink).LineHeight(1.5).Grow(1).MinWidth(min(float32(180), textSize(c, textBody)*8))
							s.glidingSelect(c, "source-route", "蜜柑计划线路", &s.SourceRoute, s.routeLabels(), 260, s.Busy || s.SourceTesting, func() { s.switchSourceRoute(s.SourceRoute) })
						})
						if s.SourceTesting || s.SourceRouteError != "" {
							feedback := ui.Box(c.Key("source-route-feedback")).FillWidth().
								Transition(s.collapseShiftTransition(c)).
								Children(func() {
									if s.SourceTesting {
										caption(c, "正在测试新线路…")
									} else {
										ui.Text(c, s.SourceRouteError).FontSize(textSize(c, textMeta)).TextColor(pal.errorInk).LineHeight(1.5)
									}
								})
							s.applyReducedReveal(c, "source-route-feedback", feedback)
						} else {
							s.clearReducedReveal("source-route-feedback")
						}
					})
					ui.Column(c.Key("settings-section-transfer")).FillWidth().Gap(16).Transition(s.panelPositionTransition(c)).Children(func() {
						title := heading(c, "上传与分享")
						if s.focusTransferSettings {
							title.ScrollIntoView(ui.ScrollIntoViewOptions{Block: ui.ScrollStart})
							s.focusTransferSettings = false
						}
						s.transferSettings(c)
					})
					ui.Column(c.Key("settings-section-proxy")).FillWidth().Gap(16).Transition(s.panelPositionTransition(c)).Children(func() {
						heading(c, "网络与代理")
						s.proxySettings(c)
					})
				}
			})
		})
	})
}

func (s *State) trackFilesPanelTrigger(key string, trigger ui.Element) {
	if key == s.filesDialogNav.triggerKey && trigger.InView() {
		s.filesPanelMotion.returnTo = trigger.Bounds()
	}
}

func (s *State) filesDialog(c *ui.Context) {
	pal := colors(c)
	motion := &s.filesPanelMotion
	motion.fileResult(c, s.FilesOpen, s.FilesLoading, s.filesDialogNav.keyboard, s.reducedMotion(c), s.windowResized)
	dismiss := func() {
		s.FilesOpen = false
		s.closeModalDialog(&s.filesDialogNav)
	}
	if !s.FilesOpen {
		s.clearReducedReveal("files-list-error")
		s.clearReducedReveal("files-list-loading")
		s.clearReducedReveal("files-list-empty")
		s.clearReducedReveal("files-list-body")
	}
	s.modalDialogHost(c, "files", &s.filesDialogNav, s.FilesOpen, dismiss, func(backdrop, panel ui.Element, panelTransition ui.ElementTransition) {
		styleFilesState := func(key string, box ui.Element, transition ui.ElementTransition) {
			motion.measureContentTop(box)
			if motion.content == nil {
				if motion.managed {
					transition.Exit = nil
				}
				s.applyReducedReveal(c, key, box.Transition(transition))
			} else {
				box.Transition(ui.ElementTransition{Duration: -1})
			}
		}
		s.dialogContentWithFooterTransition(c, backdrop, panel, "files", "files-content", 580, radiusDialog, panelTransition, func() {
			var d Download
			if idx, ok := s.downloadByHashIndex(s.FilesID); ok {
				d = s.Downloads[idx]
			}
			ui.Row(c).AlignItems(ui.Center).Gap(12).Children(func() {
				pageTitle(c, d.Title).Grow(1).MinWidth(0)
				closeBtn := iconButton(c, "close-files", "关闭文件列表", "close", dismiss)
				s.focusModalInitial(&s.filesDialogNav, closeBtn)
			})
			switch {
			case s.FilesError != "":
				s.clearReducedReveal("files-list-loading")
				s.clearReducedReveal("files-list-empty")
				s.clearReducedReveal("files-list-body")
				box := ui.Box(c.Key("files-list-error")).FillWidth().Children(func() {
					ui.Text(c, s.FilesError).FontSize(textSize(c, textMeta)).TextColor(pal.errorInk).LineHeight(1.5)
				})
				styleFilesState("files-list-error", box, s.listEmptyTransition(c, false))
			case s.FilesLoading:
				s.clearReducedReveal("files-list-error")
				s.clearReducedReveal("files-list-empty")
				s.clearReducedReveal("files-list-body")
				box := ui.Box(c.Key("files-list-loading")).FillWidth().Children(func() {
					caption(c, "正在读取文件…")
				})
				styleFilesState("files-list-loading", box, s.listEmptyTransition(c, false))
			case len(s.Files) == 0:
				s.clearReducedReveal("files-list-error")
				s.clearReducedReveal("files-list-loading")
				s.clearReducedReveal("files-list-body")
				box := ui.Box(c.Key("files-list-empty")).FillWidth().Children(func() {
					caption(c, "没有找到文件，可能已被移动或删除。")
				})
				styleFilesState("files-list-empty", box, s.listEmptyTransition(c, true))
			default:
				s.clearReducedReveal("files-list-error")
				s.clearReducedReveal("files-list-loading")
				s.clearReducedReveal("files-list-empty")
				playableCount := 0
				for _, f := range s.Files {
					if isPlayableMedia(f.Path) {
						playableCount++
					}
				}
				singlePlayable := playableCount <= 1
				body := ui.Column(c.Key("files-list-body")).FillWidth().Gap(0)
				styleFilesState("files-list-body", body, s.listBodyTransition(c, true))
				body.Children(func() {
					for pos, f := range s.Files {
						name := filepath.Base(f.Path)
						dir := filepath.Dir(f.Path)
						if pos > 0 {
							ui.Divider(c.Key("file-sep-" + name)).Background(pal.line).Transition(reorderRowTransition(s.windowResized))
						}
						row := ui.Row(c.Key("file-"+name)).Wrap().AlignItems(ui.Center).Gap(12).Padding(12, 8).Radius(radiusSmall).Transition(reorderRowTransition(s.windowResized))
						if row.Hovered() {
							row.Background(pal.chrome)
						}
						row.Children(func() {
							ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
								ui.Text(c, name).FontSize(textSize(c, textBody)).FontWeight(500).TextColor(pal.ink).LineHeight(1.5)
								mono(caption(c, dir))
								meta := exactByteText(f.Size)
								if isPlayableMedia(f.Path) {
									if rec, ok := s.watchRecordForFile(d.ID, d.Folder, f.Path, singlePlayable); ok {
										if rec.Watched {
											meta += " · " + watchText.watchedTag
										} else if rec.PositionSec >= 5 {
											meta += " · 看到 " + formatPlaybackClock(rec.PositionSec)
										}
									}
								}
								tabular(caption(c, meta))
							})
							copied := s.copiedTarget == f.Path && !s.copiedUntil.IsZero() && c.Now().Before(s.copiedUntil)
							if copied {
								c.After(s.copiedUntil.Sub(c.Now()))
							}
							copyLabel := "复制路径"
							if copied {
								copyLabel = "已复制"
							}
							copyBtn := compactQuiet(c, "copy-path-"+name, copyLabel, func() { s.copyPath(c, f.Path) }).Label("复制路径 " + f.Path)
							if copied {
								copyBtn.TextColor(pal.accentInk)
							}
							if isPlayableMedia(f.Path) {
								compactQuiet(c, "play-file-"+name, "播放此文件", func() { s.playFileFromDialog(d.ID, d.Folder, f.Path, false) }).Label("播放此文件 " + f.Path).TextColor(pal.accentInk).Disabled(s.taskBusy(d.ID))
							}
						})
					}
				})
			}
			mono(caption(c, "已保存位置："+d.Folder))
		}, func() {
			button := secondary(c, "close-files-footer", "关闭", dismiss)
			motion.measureContentBottom(button, dialogFooterTopPadding(c)+1)
		}, motion.managed)
	}, measuredModalPanel{motion: motion, pointerDuration: 320 * time.Millisecond, keyboardDuration: 225 * time.Millisecond})
}

func (s *State) playFile(path string) {
	if s.PlayFile == nil {
		return
	}
	if err := s.PlayFile(path); err != nil && s.FilesError == "" {
		s.FilesError = err.Error()
	}
}

func (s *State) copyPath(c *ui.Context, path string) {
	s.FilesError = ""
	if s.CopyText != nil {
		s.CopyText(path)
		s.copiedTarget = path
		s.copiedUntil = c.Now().Add(1500 * time.Millisecond)
		c.After(1500 * time.Millisecond)
	}
}

func (s *State) helpDialog(c *ui.Context) {
	pal := colors(c)
	dismiss := func() {
		s.Help = false
		s.closeModalDialog(&s.helpDialogNav)
	}
	s.modalDialogHost(c, "help", &s.helpDialogNav, s.Help, dismiss, func(backdrop, panel ui.Element, panelTransition ui.ElementTransition) {
		s.dialogContentWithFooterTransition(c, backdrop, panel, "help", "help-content", 520, radiusDialog, panelTransition, func() {
			ui.Row(c).AlignItems(ui.Center).Children(func() {
				pageTitle(c, "怎么追番").Grow(1).MinWidth(0)
				closeBtn := iconButton(c, "close-help", "关闭指南", "close", dismiss)
				s.focusModalInitial(&s.helpDialogNav, closeBtn)
			})
			for i, step := range []struct{ title, body string }{
				{"找到想看的番剧", "按季度和星期浏览，点海报打开番剧。"},
				{"选择观看版本", "按画质、字幕和文件大小挑选，也可以按原标题追番。"},
				{"开启追番", "以后发布的资源会自动下载。在「我的追番」点海报，从剧集库播放下载完成的剧集。"},
			} {
				ui.Row(c).Gap(16).AlignItems(ui.Start).Children(func() {
					ui.Textf(c, "%d", i+1).FontSize(textSize(c, textControl)).FontWeight(600).TextColor(pal.accentInk).Background(pal.accentWash).Padding(4, 12).Radius(radiusControl)
					ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
						ui.Text(c, step.title).FontSize(textSize(c, textBody)).FontWeight(500).TextColor(pal.ink).LineHeight(1.5)
						caption(c, step.body)
					})
				})
			}
		}, func() {
			primary(c, "got-it", "关闭指南", dismiss)
		})
	})
}

func (s *State) titlePreferences(c *ui.Context) {
	pal := colors(c)
	motion := &s.resourceSuggestionMotion
	ui.Column(c.Key("title-preferences")).FillWidth().Gap(16).Transition(s.titleWordChipTransition(c)).Children(func() {
		title := ui.Text(c, resourceSuggestionLabel).FontSize(textSize(c, textBody)).FontWeight(500).TextColor(pal.ink)
		motion.trackHeading(c, title)
		body := ui.Column(c).Gap(16).Children(func() {
			for i, word := range s.SuggestedResource.Tokens {
				w := word
				ui.Column(c).Gap(8).Children(func() {
					ui.Text(c, w).FontSize(textSize(c, textControl)).FontWeight(500).TextColor(pal.ink)
					options := []struct {
						label string
						color ui.Color
					}{
						wordUnrestricted: {"不限", pal.ink},
						wordWant:         {"＋ 只要", pal.accentInk},
						wordAvoid:        {"− 不要", pal.muted},
					}
					selected := int(s.wordChoice(w))
					control := ui.SegmentedBase(c.Key(fmt.Sprintf("suggested-%d", i)), &selected, len(options))
					control.Track.Label(w).FillWidth().Gap(4).Padding(4).Radius(radiusControl).Background(pal.sunken).Border(1, pal.line).Children(func() {
						var activeSeg ui.Element
						activeSegKey := ""
						var activeColor ui.Color
						segKeyboard := control.Track.FocusVisible()
						for index, option := range options {
							active := index == selected
							segment := control.Segment(index).Grow(1).Justify(ui.Center).
								Label(option.label+" "+w).Padding(compactPaddingY, compactPaddingX).Radius(radiusSmall).Shrink(0).
								FontSize(textSize(c, textControl)).FontWeight(500).Cursor(ui.CursorPointer).TextColor(pal.muted)
							if segment.FocusVisible() {
								segKeyboard = true
							}
							if active {
								segment.TextColor(option.color).FontWeight(600)
								activeSeg = segment
								activeSegKey = fmt.Sprintf("%d", index)
								activeColor = option.color
							} else if segment.Hovered() {
								segment.TextColor(pal.ink)
							}
							tactile(segment).Children(func() {
								ui.Text(c, option.label).SingleLine()
							})
						}
						s.paintElasticIndicator(c, fmt.Sprintf("suggested-%d", i), control.Track, activeSegKey, activeSeg, elasticIndicatorStyle{
							fill:         pal.segThumb,
							borderColor:  activeColor,
							borderWidth:  1,
							radius:       radiusSmall,
							shadow:       true,
							shadowColor:  pal.cardShadow,
							topHighlight: pal.topHighlight,
						}, segKeyboard)
						motion.focusFirst(activeSeg)
					}).OnChange(func() { s.setWord(w, wordChoice(selected)) })
				})
			}
		})
		motion.reveal(c, body)
		close := secondary(c, "close-suggestions", "完成筛选", func() { s.Suggestions = false }).FillWidth()
		motion.reveal(c, close)
		motion.focusFirst(close)
	})
}

func (s *State) follows(sub Subscription) bool {
	query := normalize(strings.TrimSpace(s.FollowSearch))
	if query == "" {
		return true
	}
	return s.followsQuery(sub, query)
}

func (s *State) followsQuery(sub Subscription, query string) bool {
	a := s.anime(sub.AnimeID)
	if strings.Contains(normalize(a.Title), query) {
		return true
	}
	if strings.Contains(normalize(sub.GroupName), query) {
		return true
	}
	for _, w := range sub.Rule.All {
		if strings.Contains(normalize(w), query) {
			return true
		}
	}
	return false
}
