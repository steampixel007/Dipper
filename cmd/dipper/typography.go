package main

import (
	"math"

	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/ui"
)

type textRole float32

const (
	textMeta    textRole = 14
	textControl textRole = 14
	textBody    textRole = 16
	textSection textRole = 18
	textTitle   textRole = 22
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

	sidebarWidth float32 = 224
	topbarHeight float32 = 64
	coverRadius  float32 = radiusControl
	posterGapX   float32 = 24
	posterGapY   float32 = 36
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

func pageInsetX(c *ui.Context) float32 {
	width, _ := c.Size()
	if width <= 1080 {
		return 32
	}
	return 40
}

func installTheme(c *ui.Context, dark bool) {
	theme := spectrumTheme(dark)
	theme.FontSize = textSize(c, textControl)
	if c.Preferences().HighContrast {
		theme.Border = theme.Border.Mix(theme.Text, .45)
		theme.TextMuted = theme.TextMuted.Mix(theme.Text, .4)
		theme.Focus.A = 255
		theme.Scrollbar = theme.Scrollbar.Alpha(1.6)
	}
	c.SetTheme(theme)
}

func inputHeight(c *ui.Context) float32 {
	return max(float32(44), textSize(c, textControl)*1.5+20)
}

func buttonHeight(c *ui.Context) float32 {
	return max(float32(44), textSize(c, textControl)*1.5+20)
}

func rowActionHeight(c *ui.Context) float32 {
	return max(float32(40), textSize(c, textControl)*1.5+16)
}

func (s *State) dialogFrameWithFooter(c *ui.Context, backdrop, panel ui.Element, dialogKey string, width, radius float32, body func(pad float32), footer func()) {
	s.dialogFrameWithFooterTransition(c, backdrop, panel, dialogKey, width, radius, s.dialogPanelTransition(c), body, footer)
}

func (s *State) dialogFrameWithFooterTransition(c *ui.Context, backdrop, panel ui.Element, dialogKey string, width, radius float32, panelTransition ui.ElementTransition, body func(pad float32), footer func()) {
	pal := colors(c)
	windowWidth, windowHeight := c.Size()
	pad := float32(40)
	footerPadTop, footerPadBottom := float32(20), float32(32)
	if textScale(c) > 1.5 || windowHeight <= 720 {
		pad = 32
		footerPadTop, footerPadBottom = 16, 24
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
	s.applyReducedDialogFade(c, dialogKey, backdrop, panel)
	ui.Column(c).Grow(1).MinHeight(0).Children(func() {
		ui.Box(c).Grow(1).MinHeight(0).Children(func() {
			body(pad)
		})
		ui.Divider(c).Background(pal.line)
		ui.Row(c).Padding(footerPadTop, pad, footerPadBottom).Wrap().Justify(ui.End).Gap(12).Children(footer)
	})
}

func (s *State) dialogContentWithFooter(c *ui.Context, backdrop, panel ui.Element, dialogKey, scrollKey string, width, radius float32, content, footer func()) {
	s.dialogContentWithFooterTransition(c, backdrop, panel, dialogKey, scrollKey, width, radius, s.dialogPanelTransition(c), content, footer)
}

func (s *State) dialogContentWithFooterTransition(c *ui.Context, backdrop, panel ui.Element, dialogKey, scrollKey string, width, radius float32, panelTransition ui.ElementTransition, content, footer func()) {
	s.dialogFrameWithFooterTransition(c, backdrop, panel, dialogKey, width, radius, panelTransition, func(pad float32) {
		ui.Scroll(c.Key(scrollKey)).Fill().Children(func() {
			ui.Column(c).Padding(pad, pad, 28).Gap(24).Children(content)
		})
		bottomScrollEdge(c, colors(c).dialogSurface)
	}, footer)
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
