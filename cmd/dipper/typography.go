package main

import (
	"fmt"
	"math"
	"sync"
	"time"

	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
)

type textRole float32

const (
	textMeta    textRole = 14
	textControl textRole = 14
	textBody    textRole = 16
	textSection textRole = 18
	textTitle   textRole = 24
)

const (
	radiusSmall      float32 = 8
	radiusControl    float32 = 12
	radiusPanel      float32 = 16
	radiusSheet      float32 = 24
	radiusDialog     float32 = 24
	radiusLargeSheet float32 = 24

	controlGap      float32 = 8
	controlPaddingY float32 = 12
	controlPaddingX float32 = 20
	compactPaddingY float32 = 8
	compactPaddingX float32 = 16
	iconButtonSize  float32 = 44
	chevronBoxSize  float32 = 12

	progressBarHeight float32 = 4
	progressBarRadius float32 = 2
	statusDotSize     float32 = 4
	statusDotRadius   float32 = 2

	sidebarWidth        float32 = 224
	topbarHeight        float32 = 64
	coverRadius         float32 = radiusControl
	posterOverlayInset  float32 = 8
	posterOverlayRadius float32 = coverRadius - posterOverlayInset
	posterGapX          float32 = 24
	posterGapY          float32 = 36
	settingsMaxWidth    float32 = 720
)

func textScale(c *ui.Context) float32 {
	scale := c.Preferences().TextScale
	if scale <= 0 || math.IsNaN(float64(scale)) || math.IsInf(float64(scale), 0) {
		return 1
	}
	return scale
}

func textSize(c *ui.Context, role textRole) float32 {
	return float32(role) * textScale(c)
}

func tabular(el ui.Element) ui.Element {
	return el.FontFeatures("tnum")
}

func mono(el ui.Element) ui.Element {
	return el.Font(uiMonoFontFamily).FontFeatures("tnum")
}

func applyControlShadow(c *ui.Context, el ui.Element) ui.Element {
	if !c.Theme().Dark {
		el.Shadow(0, 1, 2, 0, colors(c).controlShadow)
	}
	return el
}

func applyDarkTopHighlight(c *ui.Context, el ui.Element) ui.Element {
	if c.Theme().Dark {
		el.InsetShadow(0, 1, 0, 0, colors(c).topHighlight)
	}
	return el
}

func pageInsetX(c *ui.Context) float32 {
	width, _ := c.Size()
	if width <= 1080 {
		return 32
	}
	return 40
}

type themeCacheKey struct {
	dark         bool
	fontSize     float32
	highContrast bool
}

var (
	themeCacheMu sync.RWMutex
	themeCache   = make(map[themeCacheKey]*ui.Theme, 8)
)

func installTheme(c *ui.Context, dark bool) {
	key := themeCacheKey{
		dark:         dark,
		fontSize:     textSize(c, textControl),
		highContrast: c.Preferences().HighContrast,
	}
	themeCacheMu.RLock()
	cached := themeCache[key]
	themeCacheMu.RUnlock()
	if cached != nil {
		c.SetTheme(cached)
		return
	}
	theme := spectrumTheme(dark)
	theme.FontSize = key.fontSize
	if key.highContrast {
		theme.Border = theme.Border.Mix(theme.Text, .45)
		theme.TextMuted = theme.TextMuted.Mix(theme.Text, .4)
		theme.Focus.A = 255
		theme.Scrollbar = theme.Scrollbar.Alpha(1.6)
	}
	themeCacheMu.Lock()
	if len(themeCache) >= 16 {
		clear(themeCache)
	}
	themeCache[key] = theme
	themeCacheMu.Unlock()
	c.SetTheme(theme)
}

func inputHeight(c *ui.Context) float32 {
	return max(float32(44), textSize(c, textControl)*1.5+20)
}

func buttonHeight(c *ui.Context) float32 {
	return max(float32(44), textSize(c, textControl)*1.5+20)
}

func rowActionHeight(c *ui.Context) float32 {
	return max(float32(44), textSize(c, textControl)*1.5+20)
}

type modalDialogNavigation struct {
	origin        ui.Rect
	triggerKey    string
	keyboard      bool
	wasOpen       bool
	focusInitial  bool
	restoreFocus  bool
	lastPanelRect ui.Rect
	fade          cascadingPanelMotion
	fadeShown     float32
	fadeImage     browseImagePart
	openGen       int
}

type measuredModalPanel struct {
	motion                            *attachedPanelMotion
	pointerDuration, keyboardDuration time.Duration
	sourceColor                       ui.Color
	sourceRadius                      float32
}

func (s *State) beginModalDialog(nav *modalDialogNavigation, triggerKey string, origin ui.Rect, keyboard bool) {
	nav.origin, nav.triggerKey, nav.keyboard = origin, triggerKey, keyboard
	nav.focusInitial, nav.restoreFocus = true, false
}

func (s *State) closeModalDialog(nav *modalDialogNavigation) {
	nav.focusInitial = false
	if nav.triggerKey != "" {
		nav.restoreFocus = true
	}
}

func (s *State) focusModalInitial(nav *modalDialogNavigation, target ui.Element) {
	if nav.focusInitial && target.Valid() && !target.IsDisabled() {
		nav.focusInitial = false
		target.Focus(ui.FocusOptions{PreventScroll: true})
	}
}

func (s *State) restoreModalDialogFocus(nav *modalDialogNavigation, open bool, triggerKey string, target ui.Element) {
	if open || !nav.restoreFocus || nav.triggerKey != triggerKey || !target.Valid() {
		return
	}
	nav.restoreFocus = false
	if target.IsDisabled() {
		return
	}
	if target.InView() {
		target.Focus(ui.FocusOptions{PreventScroll: true})
		return
	}
	target.Focus()
}

// modalDialogHost keeps a persistent overlay container across open/close states
// so backdrop and dialog panel exit transitions play back toward their trigger
// origin instead of being dropped when the dialog closes, while coordinating
// Escape dismissal, resize exemption, and focus restoration.
func (s *State) modalDialogHost(c *ui.Context, dialogKey string, nav *modalDialogNavigation, open bool, onClose func(), build func(backdrop, panel ui.Element, panelTransition ui.ElementTransition), measured ...measuredModalPanel) {
	var motion *attachedPanelMotion
	sourceColor, sourceRadius := colors(c).chrome, float32(radiusSmall)
	if len(measured) > 0 && measured[0].motion != nil {
		panel := measured[0]
		if panel.motion.prepare(c, open, nav.origin, panel.motion.returnTo, nav.keyboard, s.reducedMotion(c), s.windowResized, panel.pointerDuration, panel.keyboardDuration) {
			motion = panel.motion
			if panel.sourceColor.A != 0 {
				sourceColor, sourceRadius = panel.sourceColor, panel.sourceRadius
			}
		}
	}
	if s.windowResized {
		nav.origin = ui.Rect{}
	}
	wasOpen := nav.wasOpen
	if open && !wasOpen {
		nav.wasOpen = true
		nav.openGen++
		nav.focusInitial = true
		nav.restoreFocus = false
	} else if !open && nav.wasOpen {
		nav.wasOpen = false
		nav.focusInitial = false
		if nav.triggerKey != "" {
			nav.restoreFocus = true
			c.Invalidate()
		}
	}
	fade := float32(1)
	reduced := motion == nil && s.reducedMotion(c)
	var reopening browseImagePart
	if reduced {
		if open != nav.fade.open {
			nav.fade.from.progress, nav.fade.started = nav.fadeShown, time.Time{}
			if open && nav.fadeShown > 0 {
				reopening = nav.fadeImage
			}
		}
		settle := s.windowResized || s.viewFrame <= 1 || (!nav.fade.reduced && wasOpen && open)
		fade = nav.fade.update(c, open, nav.keyboard, true, settle, ui.SpringOptions{}).progress
		if !open && fade <= 0 {
			nav.fadeShown = 0
			nav.fadeImage = browseImagePart{}
		}
	} else {
		nav.fade, nav.fadeShown, nav.fadeImage = cascadingPanelMotion{}, 0, browseImagePart{}
	}
	paintFade := func() {
		ui.Box(c.Key(dialogKey + "-reduced-fade")).Absolute().Left(0).Right(0).Top(0).Bottom(0).ZIndex(2).
			IgnoreInput(true).AccessHidden(true).Draw(func(p *ui.Painter, viewport ui.Rect) {
			nav.fadeShown = fade
			p.Fill(viewport, colors(c).scrim.Alpha(fade), 0)
			image := nav.fadeImage
			if reopening.bitmap != nil {
				image = reopening
			}
			image.draw(p, image.box, fade)
		})
	}
	ui.Overlay(c, func() {
		host := ui.Box(c.Key(dialogKey + "-modal-host")).Absolute().Left(0).Top(0).Right(0).Bottom(0).Center()
		if !open {
			host.IgnoreInput(true).AccessHidden(true)
			if motion != nil {
				host.Children(func() { motion.paint(c, dialogKey, sourceColor, sourceRadius) })
			} else if reduced && fade > 0 && nav.fadeImage.bitmap != nil {
				host.Children(paintFade)
			}
			return
		}
		host.Modal()
		if host.OverlayShortcut(0, ui.KeyEscape) {
			onClose()
		}
		panelTransition := s.modalPanelTransition(c, nav.origin, nav.keyboard)
		if motion != nil {
			panelTransition = ui.ElementTransition{Duration: -1}
		}
		host.Children(func() {
			backdrop := ui.Box(c.Key(dialogKey + "-backdrop")).Absolute().Left(0).Top(0).Right(0).Bottom(0).
				ZIndex(0).OnClick(onClose)
			panel := ui.Box(c.Key(fmt.Sprintf("%s-panel-%d", dialogKey, nav.openGen))).Role(ui.RoleDialog).ZIndex(1).
				Draw(func(_ *ui.Painter, bounds ui.Rect) { nav.lastPanelRect = bounds }).
				OnClick(func() {})
			panel.Children(func() {
				build(backdrop, panel, panelTransition)
			})
			if motion != nil {
				motion.mount(c, dialogKey, backdrop, panel, sourceColor, sourceRadius)
			} else if reduced {
				backdrop.Opacity(0)
				panel.Cache().Effect(browseCaptureEffect{margin: 56, paint: func(p *ui.Painter, _ ui.Rect, part browseImagePart) {
					nav.fadeImage = part
				}})
				paintFade()
			}
		})
	})
}

func (s *State) dialogFrameWithFooter(c *ui.Context, backdrop, panel ui.Element, dialogKey string, width, radius float32, body func(pad float32), footer func()) {
	s.dialogFrameWithFooterTransition(c, backdrop, panel, dialogKey, width, radius, s.dialogPanelTransition(c), body, footer)
}

func compactDialog(c *ui.Context) bool {
	_, height := c.Size()
	return textScale(c) > 1.5 || height <= 720
}

func dialogFooterTopPadding(c *ui.Context) float32 {
	if compactDialog(c) {
		return 16
	}
	return 20
}

func (s *State) dialogFrameWithFooterTransition(c *ui.Context, backdrop, panel ui.Element, dialogKey string, width, radius float32, panelTransition ui.ElementTransition, body func(pad float32), footer func(), measured ...bool) {
	pal := colors(c)
	windowWidth, windowHeight := c.Size()
	pad := float32(40)
	footerPadBottom := float32(32)
	if compactDialog(c) {
		pad = 32
		footerPadBottom = 24
	}
	backdrop.Background(pal.scrim).Transition(s.dialogBackdropTransition(c))
	panel.Width(min(windowWidth-48, width*max(1, min(textScale(c), 1.5)))).
		MaxHeight(windowHeight-32).
		Radius(radius).
		Background(pal.dialogSurface).
		Border(1, pal.outline).
		Shadow(0, 16, 40, 0, pal.popoverShadow).
		Transition(panelTransition).
		Clip()
	if c.Theme().Dark {
		panel.InsetShadow(0, 1, 0, 0, pal.topHighlight)
	}
	bodyOpacity := float32(1)
	if len(measured) == 0 || !measured[0] {
		bodyOpacity = s.dialogBodyOpacity(c, dialogKey, panelTransition.Animation == &libraryKeyboardMotion)
	}
	ui.Column(c).Grow(1).MinHeight(0).Opacity(bodyOpacity).Children(func() {
		ui.Box(c).Grow(1).MinHeight(0).Children(func() {
			body(pad)
		})
		ui.Divider(c).Background(pal.line)
		ui.Row(c).Padding(dialogFooterTopPadding(c), pad, footerPadBottom).Wrap().Justify(ui.End).Gap(12).Children(footer)
	})
}

func (s *State) dialogContentWithFooter(c *ui.Context, backdrop, panel ui.Element, dialogKey, scrollKey string, width, radius float32, content, footer func()) {
	s.dialogContentWithFooterTransition(c, backdrop, panel, dialogKey, scrollKey, width, radius, s.dialogPanelTransition(c), content, footer)
}

func (s *State) dialogContentWithFooterTransition(c *ui.Context, backdrop, panel ui.Element, dialogKey, scrollKey string, width, radius float32, panelTransition ui.ElementTransition, content, footer func(), measured ...bool) {
	s.dialogFrameWithFooterTransition(c, backdrop, panel, dialogKey, width, radius, panelTransition, func(pad float32) {
		ui.Scroll(c.Key(scrollKey)).Fill().Children(func() {
			ui.Column(c).Padding(pad, pad, 28).Gap(24).Children(content)
		})
		bottomScrollEdge(c, colors(c).dialogSurface)
	}, footer, measured...)
}

func bottomScrollEdge(c *ui.Context, bg ui.Color) {
	ui.Box(c).Absolute().Bottom(0).Left(0).Right(0).Height(16).
		IgnoreInput(true).AccessHidden(true).
		Material(glass.ScrollEdge{Bottom: true, Background: bg})
}

func menuPanelStyle(c *ui.Context) func(ui.Element) {
	pal := colors(c)
	return func(panel ui.Element) {
		panel.AttachedOrigin().
			Background(pal.surface).
			Border(1, pal.outline).
			Radius(radiusPanel).
			Padding(12).
			NoShadow().
			Transition(popupTransition)
		applyDarkTopHighlight(c, panel)
	}
}

func libraryMenuPanelStyle(c *ui.Context) func(ui.Element) {
	style := menuPanelStyle(c)
	width := max(float32(224), textSize(c, textControl)*13)
	return func(panel ui.Element) {
		style(panel)
		panel.Width(width).Gap(4)
	}
}

func libraryMenuRowStyle(row ui.Element) {
	row.Padding(8, 12).Gap(8).Radius(radiusSmall).FontWeight(500).LineHeight(1.5)
}
