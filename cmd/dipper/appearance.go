package main

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"
)

const (
	appearanceLight  = "light"
	appearanceDark   = "dark"
	appearanceSystem = "system"
)

var appearanceText = struct {
	title, light, dark, system, saveError string
}{
	title: "界面主题", light: "浅色", dark: "夜间", system: "跟随系统",
	saveError: "外观设置保存失败：",
}

type colorPalette struct {
	canvas, chrome, dialogSurface, surface, surfaceHover, sunken ui.Color
	ink, muted, subtle                                           ui.Color
	accent, accentHover                                          ui.Color
	accentPressed, accentWash                                    ui.Color
	accentInk, accentText                                        ui.Color
	warningInk, warningWash                                      ui.Color
	errorInk, errorWash                                          ui.Color
	line, outline, hoverLine                                     ui.Color
	controlBorder, controlBorderHover, controlShadow             ui.Color
	segThumb, topHighlight                                       ui.Color
	glassBg, glassBorder, glassInk, mediaBarTrack                ui.Color
	windowCloseHoverBg, windowCloseHoverInk                      ui.Color
	scrim                                                        ui.Color
	popoverShadow, surfaceShadow                                 ui.Color
	cardShadow, cardShadowHover                                  ui.Color
}

var lightPalette = colorPalette{
	// Monochrome Chinese ink palette: warm Xuan paper neutrals with Wu-Mo (ink black) accent.
	canvas:              ui.Hex("#f7f5f0"),
	chrome:              ui.Hex("#efece5"),
	dialogSurface:       ui.Hex("#f7f5f0"),
	surface:             ui.Hex("#faf8f4"),
	surfaceHover:        ui.Hex("#f3f0e9"),
	sunken:              ui.Hex("#e7e3da"),
	ink:                 ui.Hex("#23201c"),
	muted:               ui.Hex("#615b52"),
	subtle:              ui.Hex("#7a7368"),
	accent:              ui.Hex("#23201c"),
	accentHover:         ui.Hex("#38332d"),
	accentPressed:       ui.Hex("#141210"),
	accentWash:          ui.Hex("#e5e1d8"),
	accentInk:           ui.Hex("#23201c"),
	accentText:          ui.Hex("#fcfbf8"),
	warningInk:          ui.Hex("#6e5a20"),
	warningWash:         ui.Hex("#f4efe0"),
	errorInk:            ui.Hex("#8e2936"),
	errorWash:           ui.Hex("#f5e8ea"),
	line:                ui.RGBA(35, 32, 28, .08),
	outline:             ui.RGBA(35, 32, 28, .16),
	hoverLine:           ui.RGBA(35, 32, 28, .28),
	controlBorder:       ui.Hex("#89837b"),
	controlBorderHover:  ui.Hex("#6a645d"),
	controlShadow:       ui.RGBA(35, 32, 28, .08),
	segThumb:            ui.Hex("#fcfbf8"),
	topHighlight:        ui.RGBA(255, 252, 245, .85),
	glassBg:             ui.RGBA(24, 22, 19, .64),
	glassBorder:         ui.RGBA(255, 250, 240, .24),
	glassInk:            ui.Hex("#fcfbf8"),
	mediaBarTrack:       ui.RGBA(24, 22, 19, .42),
	windowCloseHoverBg:  ui.Hex("#c42b1c"),
	windowCloseHoverInk: ui.Hex("#ffffff"),
	scrim:               ui.RGBA(24, 22, 19, .34),
	popoverShadow:       ui.RGBA(35, 32, 28, .14),
	surfaceShadow:       ui.RGBA(35, 32, 28, .05),
	cardShadow:          ui.RGBA(35, 32, 28, .10),
	cardShadowHover:     ui.RGBA(35, 32, 28, .20),
}

var darkPalette = colorPalette{
	// Monochrome Chinese ink palette: warm pine-soot neutrals with Ya-Bai (warm ivory) accent.
	canvas:              ui.Hex("#141311"),
	chrome:              ui.Hex("#1a1816"),
	dialogSurface:       ui.Hex("#1c1a17"),
	surface:             ui.Hex("#22201d"),
	surfaceHover:        ui.Hex("#2b2824"),
	sunken:              ui.Hex("#0f0e0c"),
	ink:                 ui.Hex("#f2efe9"),
	muted:               ui.Hex("#beb7ac"),
	subtle:              ui.Hex("#8d867b"),
	accent:              ui.Hex("#efece6"),
	accentHover:         ui.Hex("#faf8f4"),
	accentPressed:       ui.Hex("#dcd6cc"),
	accentWash:          ui.Hex("#2c2925"),
	accentInk:           ui.Hex("#f2efe9"),
	accentText:          ui.Hex("#161513"),
	warningInk:          ui.Hex("#d8c382"),
	warningWash:         ui.Hex("#2e291c"),
	errorInk:            ui.Hex("#eba3ad"),
	errorWash:           ui.Hex("#321f23"),
	line:                ui.RGBA(248, 242, 232, .07),
	outline:             ui.RGBA(248, 242, 232, .13),
	hoverLine:           ui.RGBA(248, 242, 232, .26),
	controlBorder:       ui.Hex("#78736b"),
	controlBorderHover:  ui.Hex("#9a948b"),
	controlShadow:       ui.RGBA(0, 0, 0, .26),
	segThumb:            ui.Hex("#2e2b27"),
	topHighlight:        ui.RGBA(255, 248, 236, .08),
	glassBg:             ui.RGBA(20, 19, 17, .62),
	glassBorder:         ui.RGBA(255, 248, 236, .16),
	glassInk:            ui.Hex("#f5f2ec"),
	mediaBarTrack:       ui.RGBA(10, 9, 8, .50),
	windowCloseHoverBg:  ui.Hex("#c42b1c"),
	windowCloseHoverInk: ui.Hex("#ffffff"),
	scrim:               ui.RGBA(10, 9, 8, .64),
	popoverShadow:       ui.RGBA(0, 0, 0, .54),
	surfaceShadow:       ui.RGBA(0, 0, 0, .24),
	cardShadow:          ui.RGBA(0, 0, 0, .44),
	cardShadowHover:     ui.RGBA(0, 0, 0, .64),
}

func colors(c *ui.Context) *colorPalette {
	if c.Theme().Dark {
		return &darkPalette
	}
	return &lightPalette
}

func windowBackground() string {
	light, dark := lightPalette.canvas, darkPalette.canvas
	return fmt.Sprintf("light-dark(#%02x%02x%02x, #%02x%02x%02x)", light.R, light.G, light.B, dark.R, dark.G, dark.B)
}

func normalizeAppearance(value string) string {
	switch value {
	case appearanceDark, appearanceSystem:
		return value
	default:
		return appearanceLight
	}
}

func (s *State) darkAppearance(systemDark bool) bool {
	switch normalizeAppearance(s.Appearance) {
	case appearanceDark:
		return true
	case appearanceSystem:
		return systemDark
	default:
		return false
	}
}

func spectrumTheme(dark bool) *ui.Theme {
	p, t := lightPalette, ui.LightTheme()
	if dark {
		p, t = darkPalette, ui.DarkTheme()
	}
	t.Background = p.canvas
	t.Surface = p.surface
	t.SurfaceHover = p.surfaceHover
	t.SurfacePressed = p.sunken
	t.Text = p.ink
	t.TextMuted = p.muted
	t.Border = p.controlBorder
	t.Accent = p.accent
	t.AccentHover = p.accentHover
	t.AccentPressed = p.accentPressed
	t.Focus = p.accent
	t.AccentText = p.accentText
	t.Success = p.ink
	t.Warning = p.warningInk
	t.Danger = p.errorInk
	t.Selection = p.accent.Alpha(.28)
	if dark {
		t.Inverse = p.surfaceHover
		t.InverseText = p.ink
	} else {
		t.Inverse = ui.Hex("#23201c")
		t.InverseText = ui.Hex("#f7f5f0")
	}
	t.Font = uiFontFamily
	t.FontSize = float32(textControl)
	t.Radius = radiusSmall
	t.Spacing = 4
	return t
}

func (s *State) setAppearance(value string) {
	if s.Busy {
		return
	}
	previous := s.Appearance
	s.Appearance = normalizeAppearance(value)
	if err := s.savePreferences(); err != nil {
		s.Appearance = previous
		s.SaveError = appearanceText.saveError + err.Error()
		return
	}
	s.SaveError = ""
	if s.ApplyAppearance != nil {
		s.ApplyAppearance(s.Appearance)
	}
}

func (s *State) appearanceSettings(c *ui.Context) {
	pal := colors(c)
	ui.Text(c, appearanceText.title).FontSize(textSize(c, textBody)).FontWeight(500).TextColor(pal.ink).LineHeight(1.5)
	selected := normalizeAppearance(s.Appearance)
	row := ui.Row(c.Key("appearance-cards")).Wrap().Gap(12)
	row.Children(func() {
		var activeCard ui.Element
		activeKey := ""
		keyboard := false
		for _, choice := range []struct{ value, label string }{
			{appearanceLight, appearanceText.light},
			{appearanceDark, appearanceText.dark},
			{appearanceSystem, appearanceText.system},
		} {
			ch := choice
			active := selected == ch.value
			card := ui.ButtonBase(c.Key("appearance-"+ch.value)).
				Label(ch.label).
				Column().Gap(8).Padding(12).Radius(radiusControl).
				MinWidth(max(132, textSize(c, textBody)*8)).
				Background(pal.canvas).Border(1, pal.controlBorder).
				Cursor(ui.CursorPointer).Disabled(s.Busy)
			if card.FocusVisible() {
				keyboard = true
			}
			if active {
				activeCard = card
				activeKey = ch.value
				card.Background(ui.Transparent).Border(2, ui.Transparent)
			} else if card.Hovered() {
				card.Background(pal.surfaceHover).BorderColor(pal.controlBorderHover)
			}
			tactile(card).Children(func() {
				appearanceSwatch(c, ch.value)
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					label := ui.Text(c, ch.label).FontSize(textSize(c, textControl)).FontWeight(500).TextColor(pal.ink)
					if active {
						label.FontWeight(600).TextColor(pal.accentInk)
					}
				})
			}).OnClick(func() { s.setAppearance(ch.value) })
		}
		s.paintElasticIndicator(c, "appearance-cards", row, activeKey, activeCard, elasticIndicatorStyle{
			fill:        pal.accentWash,
			borderColor: pal.accent,
			borderWidth: 2,
			radius:      radiusControl,
		}, keyboard)
	})
}

func appearanceSwatch(c *ui.Context, mode string) {
	pal := colors(c)
	previewHalf := func(p *colorPalette) {
		ui.Row(c).Grow(1).FillHeight().Background(p.canvas).Children(func() {
			ui.Column(c).Width(24).FillHeight().Background(p.chrome).Padding(6, 4).Gap(4).Children(func() {
				ui.Box(c).Height(5).Radius(2).Background(p.accentWash).Border(1, p.outline)
				ui.Box(c).Height(4).Radius(2).Background(p.line)
				ui.Box(c).Height(4).Radius(2).Background(p.line)
			})
			ui.Column(c).Grow(1).FillHeight().Padding(6).Gap(5).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
					ui.Box(c).Width(28).Height(4).Radius(2).Background(p.ink).Opacity(0.55)
					ui.Spacer(c)
					ui.Box(c).Width(14).Height(5).Radius(2).Background(p.accent)
				})
				ui.Row(c).Grow(1).Gap(4).Children(func() {
					ui.Box(c).Grow(1).FillHeight().Radius(4).Background(p.surface).Border(1, p.outline)
					ui.Box(c).Grow(1).FillHeight().Radius(4).Background(p.sunken).Border(1, p.line)
					ui.Box(c).Grow(1).FillHeight().Radius(4).Background(p.surface).Border(1, p.outline)
				})
			})
		})
	}
	ui.Row(c).FillWidth().Height(54).Radius(radiusSmall).Clip().Border(1, pal.outline).Children(func() {
		switch mode {
		case appearanceLight:
			previewHalf(&lightPalette)
		case appearanceDark:
			previewHalf(&darkPalette)
		default:
			previewHalf(&lightPalette)
			previewHalf(&darkPalette)
		}
	})
}

// Motion tokens follow MyGo v0.9.0's velocity-preserving springs and Oklab color
// interpolation while honoring ReduceMotion / ReduceEffects.
const (
	gridReflowDuration         = 240 * time.Millisecond
	gridSearchDuration         = 220 * time.Millisecond
	gridKeyboardReflowDuration = 180 * time.Millisecond
	gridReducedDuration        = 150 * time.Millisecond
)

var (
	spectrumEase  = ui.CubicBezier(0, 0, .4, 1)
	tactileMotion = ui.Animation{
		Spring: ui.SpringOptions{Duration: 220 * time.Millisecond, Bounce: 0},
		Oklab:  true,
	}
	indicatorMotion = ui.Animation{
		Spring: ui.SpringOptions{Duration: 280 * time.Millisecond, Bounce: 0.08},
		Oklab:  true,
	}
	indicatorKeyboardMotion = ui.Animation{
		Spring: ui.SpringOptions{Duration: 190 * time.Millisecond, Bounce: 0.04},
		Oklab:  true,
	}
	panelMotion = ui.Animation{
		Spring: ui.SpringOptions{Duration: 280 * time.Millisecond, Bounce: 0.04},
		Oklab:  true,
	}
	libraryKeyboardMotion = ui.Animation{
		Spring: ui.SpringOptions{Duration: 200 * time.Millisecond, Bounce: 0.04},
		Oklab:  true,
	}
	menuHighlightMotion = ui.Animation{
		Spring: ui.SpringOptions{Duration: 180 * time.Millisecond, Bounce: 0},
		Oklab:  true,
	}
	reflowEase   = ui.CubicBezier(0.25, 0.1, 0.25, 1)
	reflowMotion = ui.Animation{
		Duration: 200 * time.Millisecond,
		Ease:     reflowEase,
		Oklab:    true,
	}
	reflowKeyboardMotion = ui.Animation{
		Duration: 150 * time.Millisecond,
		Ease:     reflowEase,
		Oklab:    true,
	}
	contentMotion = ui.Animation{
		Duration:  180 * time.Millisecond,
		Ease:      ui.EaseOut,
		Oklab:     true,
		NonMotion: true,
	}
	reducedFadeMotion = ui.Animation{
		Duration:  150 * time.Millisecond,
		Ease:      ui.EaseOut,
		Oklab:     true,
		NonMotion: true,
	}
	hoverTransition = ui.ElementTransition{
		Colors:    true,
		Shadows:   true,
		Animation: &tactileMotion,
	}
	revealTransition = ui.ElementTransition{
		Duration: 130 * time.Millisecond,
		Ease:     spectrumEase,
		Enter:    &ui.Motion{},
		Exit:     &ui.Motion{},
	}
	pageTransition = ui.ElementTransition{
		Duration:     200 * time.Millisecond,
		ExitDuration: 130 * time.Millisecond,
		Ease:         ui.EaseOut,
		ExitEase:     ui.EaseIn,
		Colors:       true,
		Enter:        &ui.Motion{Y: 6},
		Exit:         &ui.Motion{},
	}
	popupTransition = ui.ElementTransition{
		Colors:       true,
		Animation:    &panelMotion,
		ExitDuration: 120 * time.Millisecond,
		ExitEase:     ui.EaseIn,
		Enter:        &ui.Motion{Y: -6, Scale: 0.94, Opacity: 1, Flip: true},
		Exit:         &ui.Motion{Y: -4, Scale: 0.96, Flip: true},
	}
	submenuPopupTransition = ui.ElementTransition{
		Colors:       true,
		Animation:    &panelMotion,
		ExitDuration: 120 * time.Millisecond,
		ExitEase:     ui.EaseIn,
		Enter:        &ui.Motion{X: -6, Scale: 0.94, Flip: true},
		Exit:         &ui.Motion{X: -4, Scale: 0.96, Flip: true},
	}
	dialogTransition = ui.ElementTransition{
		Animation:    &panelMotion,
		ExitDuration: 130 * time.Millisecond,
		ExitEase:     ui.EaseIn,
		Enter:        &ui.Motion{Y: 8, Scale: 0.96},
		Exit:         &ui.Motion{Y: 4, Scale: 0.98},
	}
	fadeTransition = ui.ElementTransition{
		Duration: 180 * time.Millisecond,
		Ease:     ui.EaseOut,
		Colors:   true,
		Enter:    &ui.Motion{},
		Exit:     &ui.Motion{},
	}
	rowTransition = ui.ElementTransition{
		Animation:    &reflowMotion,
		ExitDuration: 60 * time.Millisecond,
		ExitEase:     ui.EaseIn,
		Position:     true,
		Colors:       true,
		Enter:        &ui.Motion{Y: 4},
		Exit:         &ui.Motion{},
	}
	collapseTransition = ui.ElementTransition{
		Colors:       true,
		Animation:    &panelMotion,
		ExitDuration: 160 * time.Millisecond,
		ExitEase:     ui.EaseIn,
		Enter:        &ui.Motion{Collapse: true},
		Exit:         &ui.Motion{Collapse: true},
	}
	emptyStaggerMotion = ui.Animation{
		Duration: 180 * time.Millisecond,
		Delay:    80 * time.Millisecond,
		Ease:     ui.EaseOut,
		Oklab:    true,
	}
	emptyImmediateMotion = ui.Animation{
		Duration: 180 * time.Millisecond,
		Ease:     ui.EaseOut,
		Oklab:    true,
	}
	listBodyMotion = ui.Animation{
		Duration: 180 * time.Millisecond,
		Ease:     ui.EaseOut,
		Oklab:    true,
	}
	posterOverlayTransition = ui.ElementTransition{
		Animation:    &tactileMotion,
		ExitDuration: 120 * time.Millisecond,
		ExitEase:     ui.EaseIn,
		Enter:        &ui.Motion{Y: 6},
		Exit:         &ui.Motion{Y: 4},
	}
)

type (
	sidebarNavMatch       struct{}
	seasonThumbMatch      struct{}
	dayUnderlineMatch     struct{}
	followFilterMatch     struct{}
	downloadFilterMatch   struct{}
	versionLangMatch      struct{}
	versionPriorityMatch  struct{}
	suggestedChoiceMatch  struct{ index int }
	proxyModeMatch        struct{}
	proxyTestButtonMatch  struct{}
	posterHeroMatch       struct{ animeID string }
	animeTitleMatch       struct{ animeID string }
	followCoverMatch      struct{ subscriptionID string }
	followTitleMatch      struct{ subscriptionID string }
	trackerListTitleMatch struct{ key string }
	menuHighlightMatch    struct{ scope string }
)

func (s *State) reducedMotion(c *ui.Context) bool {
	return s.ReduceEffects || c.Preferences().ReduceMotion
}

// menuStaggerOpacity computes the 25 ms staggered fade-in opacity for item order
// after a menu or popover opens at openedAt. Under reduced motion it returns 1
// immediately without scheduling extra frames.
func menuStaggerOpacity(c *ui.Context, openedAt time.Time, order int, reduced bool) float32 {
	return menuStaggerOpacityWithSpeed(c, openedAt, order, false, reduced)
}

func menuStaggerOpacityWithSpeed(c *ui.Context, openedAt time.Time, order int, keyboard, reduced bool) float32 {
	if reduced || openedAt.IsZero() {
		return 1
	}
	const (
		stepDelay = 25 * time.Millisecond
		fadeDur   = 90 * time.Millisecond
	)
	// Start revealing items once the panel spring has unfolded roughly halfway.
	baseDelay := 65 * time.Millisecond
	if keyboard {
		baseDelay = 45 * time.Millisecond
	}
	delay := baseDelay + time.Duration(min(order, 8))*stepDelay
	elapsed := c.Now().Sub(openedAt)
	if elapsed >= delay+fadeDur {
		return 1
	}
	c.After(16 * time.Millisecond)
	if elapsed <= delay {
		return 0
	}
	t := float32(elapsed-delay) / float32(fadeDur)
	// Quadratic ease-out so items settle smoothly once they start appearing.
	return 1 - (1-t)*(1-t)
}

func heroCoverTransition(animeID string) ui.ElementTransition {
	return heroCoverTransitionWithSpeed(animeID, false)
}

func heroCoverTransitionWithSpeed(animeID string, keyboard bool) ui.ElementTransition {
	anim := &panelMotion
	if keyboard {
		anim = &libraryKeyboardMotion
	}
	return ui.ElementTransition{
		Shadows:      true,
		Animation:    anim,
		Match:        posterHeroMatch{animeID: animeID},
		Fly:          true,
		ScaleContent: true,
	}
}

func heroTitleTransition(animeID string) ui.ElementTransition {
	return heroTitleTransitionWithSpeed(animeID, false)
}

func heroTitleTransitionWithSpeed(animeID string, keyboard bool) ui.ElementTransition {
	anim := &panelMotion
	if keyboard {
		anim = &libraryKeyboardMotion
	}
	return ui.ElementTransition{
		Colors:       true,
		Animation:    anim,
		Match:        animeTitleMatch{animeID: animeID},
		Fly:          true,
		ScaleContent: true,
	}
}

func followHeroTransitions(sub Subscription, keyboard bool) (cover, title ui.ElementTransition) {
	cover, title = heroCoverTransitionWithSpeed(sub.AnimeID, keyboard), heroTitleTransitionWithSpeed(sub.AnimeID, keyboard)
	cover.Match, title.Match = followCoverMatch{sub.ID}, followTitleMatch{sub.ID}
	return cover, title
}

func (s *State) browseDetailHeroTransitions(c *ui.Context, animeID string) (cover, title ui.ElementTransition) {
	if s.windowResized || s.reducedMotion(c) || s.versionHero.flight != nil {
		return ui.ElementTransition{Duration: -1}, ui.ElementTransition{Duration: -1}
	}
	keyboard := s.browseDetailNav.animeID == animeID && s.browseDetailNav.keyboard
	return heroCoverTransitionWithSpeed(animeID, keyboard), heroTitleTransitionWithSpeed(animeID, keyboard)
}

func (s *State) detailHeroTransitions(c *ui.Context, animeID string) (cover, title ui.ElementTransition) {
	if s.windowResized || s.reducedMotion(c) || s.versionHero.flight != nil {
		return ui.ElementTransition{Duration: -1}, ui.ElementTransition{Duration: -1}
	}
	if s.DetailReturn == "following" {
		if s.followDetailNav.fromNewResources && s.followDetailNav.animeID == animeID {
			return ui.ElementTransition{Duration: -1}, ui.ElementTransition{Duration: -1}
		}
		keyboard := s.followDetailNav.subID != "" && s.followDetailNav.keyboard
		if s.followDetailNav.fromBrowseHero && s.followDetailNav.animeID == animeID {
			if s.followDetailNav.entryHeroStarted.IsZero() {
				s.followDetailNav.entryHeroStarted = c.Now()
			}
			const entryWindow = 320 * time.Millisecond
			elapsed := c.Now().Sub(s.followDetailNav.entryHeroStarted)
			if elapsed < entryWindow {
				c.After(entryWindow - elapsed)
				return heroCoverTransitionWithSpeed(animeID, keyboard), heroTitleTransitionWithSpeed(animeID, keyboard)
			}
			s.followDetailNav.fromBrowseHero = false
		}
		if sub, ok := s.subscription(s.EditID); ok {
			return followHeroTransitions(sub, keyboard)
		}
	}
	if s.DetailReturn == "downloads" {
		keyboard := s.downloadDetailNav.animeID == animeID && s.downloadDetailNav.keyboard
		if s.downloadDetailNav.animeID == animeID {
			return heroCoverTransitionWithSpeed(animeID, keyboard), ui.ElementTransition{Duration: -1}
		}
		return heroCoverTransitionWithSpeed(animeID, keyboard), heroTitleTransitionWithSpeed(animeID, keyboard)
	}
	return s.browseDetailHeroTransitions(c, animeID)
}

func downloadFilterViewTransition(dir float32, keyboard bool) ui.ElementTransition {
	return directionalViewTransition(dir, 16, keyboard)
}

func trackerListTitleTransition(key string, keyboard bool) ui.ElementTransition {
	anim := &panelMotion
	if keyboard {
		anim = &libraryKeyboardMotion
	}
	return ui.ElementTransition{
		Colors:       true,
		Animation:    anim,
		Match:        trackerListTitleMatch{key: key},
		Fly:          true,
		ScaleContent: true,
	}
}

func (s *State) trackerViewTransition(c *ui.Context, dir float32, keyboard bool) ui.ElementTransition {
	if s.windowResized || s.reducedMotion(c) {
		return ui.ElementTransition{Duration: -1}
	}
	return directionalViewTransition(dir, 16, keyboard)
}

func (s *State) trackerPageTransition(c *ui.Context, dir float32, keyboard bool) ui.ElementTransition {
	if s.windowResized || s.reducedMotion(c) {
		return ui.ElementTransition{Duration: -1}
	}
	return directionalViewTransition(dir, 16, keyboard)
}

func detailStepTransition(dir float32, animateEnter, keyboard, resized bool) ui.ElementTransition {
	if resized {
		return ui.ElementTransition{Colors: true}
	}
	tr := directionalViewTransition(dir, 16, keyboard)
	if dir == 0 && animateEnter {
		tr.Enter = &ui.Motion{}
	}
	return tr
}

func reorderRowTransition(resized bool) ui.ElementTransition {
	if resized {
		return ui.ElementTransition{Colors: true}
	}
	return rowTransition
}

func tactileReorderTransition(resized bool) ui.ElementTransition {
	if resized {
		return ui.ElementTransition{Colors: true, Shadows: true}
	}
	return ui.ElementTransition{
		Animation:    &reflowMotion,
		ExitDuration: 60 * time.Millisecond,
		ExitEase:     ui.EaseIn,
		Position:     true,
		Colors:       true,
		Shadows:      true,
		Enter:        &ui.Motion{Y: 4},
		Exit:         &ui.Motion{},
	}
}

func (s *State) collapseShiftTransition(c *ui.Context) ui.ElementTransition {
	if s.windowResized || s.reducedMotion(c) {
		return ui.ElementTransition{Duration: -1}
	}
	tr := collapseTransition
	tr.Position = true
	return tr
}

func (s *State) panelPositionTransition(c *ui.Context) ui.ElementTransition {
	if s.windowResized || s.reducedMotion(c) {
		return ui.ElementTransition{Duration: -1}
	}
	return ui.ElementTransition{
		Position:  true,
		Animation: &reflowMotion,
	}
}

func (s *State) contentTextTransition(c *ui.Context) ui.ContentTransition {
	if s.windowResized {
		return ui.ContentTransition{}
	}
	if s.reducedMotion(c) {
		return ui.ContentTransition{Animation: &reducedFadeMotion}
	}
	return ui.ContentTransition{Animation: &contentMotion}
}

func (s *State) titleWordChipTransition(c *ui.Context) ui.ElementTransition {
	if s.windowResized || s.reducedMotion(c) {
		return ui.ElementTransition{Duration: -1}
	}
	return rowTransition
}

func (s *State) downloadGroupTransition(c *ui.Context) ui.ElementTransition {
	if s.windowResized || s.reducedMotion(c) {
		return ui.ElementTransition{Duration: -1}
	}
	anim := &reflowMotion
	exitDur := 60 * time.Millisecond
	if s.downloadFilterNav.keyboard {
		anim = &reflowKeyboardMotion
		exitDur = 45 * time.Millisecond
	}
	return ui.ElementTransition{
		Position:     true,
		Colors:       true,
		Animation:    anim,
		ExitDuration: exitDur,
		ExitEase:     ui.EaseIn,
		Enter:        &ui.Motion{Y: 6},
		Exit:         &ui.Motion{},
	}
}

func (s *State) listEmptyTransition(c *ui.Context, stagger bool) ui.ElementTransition {
	if s.windowResized || s.reducedMotion(c) {
		return ui.ElementTransition{Duration: -1}
	}
	anim := &emptyImmediateMotion
	if stagger {
		anim = &emptyStaggerMotion
	}
	return ui.ElementTransition{
		Animation:    anim,
		ExitDuration: 110 * time.Millisecond,
		ExitEase:     ui.EaseIn,
		ExitDelay:    -1,
		Enter:        &ui.Motion{Y: 6},
		Exit:         &ui.Motion{},
	}
}

func (s *State) listBodyTransition(c *ui.Context, animate bool) ui.ElementTransition {
	if !animate || s.windowResized || s.reducedMotion(c) {
		return ui.ElementTransition{Duration: -1}
	}
	return ui.ElementTransition{
		Animation:    &listBodyMotion,
		ExitDuration: 120 * time.Millisecond,
		ExitEase:     ui.EaseIn,
		Enter:        &ui.Motion{Y: 4},
		Exit:         &ui.Motion{},
	}
}

func (s *State) dialogBackdropTransition(c *ui.Context) ui.ElementTransition {
	if s.windowResized || s.reducedMotion(c) {
		return ui.ElementTransition{Duration: -1}
	}
	return fadeTransition
}

func (s *State) dialogPanelTransition(c *ui.Context) ui.ElementTransition {
	if s.windowResized || s.reducedMotion(c) {
		return ui.ElementTransition{Duration: -1}
	}
	return dialogTransition
}

func (s *State) selectPopupTransition(c *ui.Context, keyboard bool) ui.ElementTransition {
	if s.windowResized || s.reducedMotion(c) {
		return ui.ElementTransition{Duration: -1}
	}
	tr := popupTransition
	if keyboard {
		tr.Animation = &libraryKeyboardMotion
	}
	return tr
}

func (s *State) modalPanelTransition(c *ui.Context, origin ui.Rect, keyboard bool) ui.ElementTransition {
	if s.windowResized || s.reducedMotion(c) {
		return ui.ElementTransition{Duration: -1}
	}
	anim := &panelMotion
	exitDur := 180 * time.Millisecond
	if keyboard {
		anim = &libraryKeyboardMotion
		exitDur = 140 * time.Millisecond
	}
	if origin.W <= 0 || origin.H <= 0 {
		tr := dialogTransition
		tr.Animation = anim
		tr.ExitDuration = exitDur
		tr.ExitEase = elasticCapsuleCurve
		return tr
	}
	winW, winH := c.Size()
	originX, originY := origin.X+origin.W/2, origin.Y+origin.H/2
	pullY := float32(0.60)
	enterScale, exitScale := float32(0.90), float32(0.92)
	// Top notice banners expand as mini-bars directly downward into the dialog
	// without scaling the desktop window.
	if origin.W >= winW*0.40 && origin.Y < 160 {
		pullY = 0.68
		enterScale, exitScale = 0.88, 0.90
	}
	dx := max(float32(-240), min(float32(240), (originX-winW/2)*0.6))
	dy := max(float32(-220), min(float32(220), (originY-winH/2)*pullY))
	return ui.ElementTransition{
		Animation:    anim,
		ExitDuration: exitDur,
		ExitEase:     elasticCapsuleCurve,
		Enter:        &ui.Motion{X: dx, Y: dy, Scale: enterScale},
		Exit:         &ui.Motion{X: dx, Y: dy, Scale: exitScale},
	}
}

// applyReducedPageFade drives a 150 ms pure opacity fade-in across all top-level
// and sub-page transitions when reduced motion is active, without spatial shift
// or first-frame flash.
func (s *State) applyReducedPageFade(c *ui.Context, page ui.Element) {
	prevPage := s.lastRenderedPage
	s.lastRenderedPage = s.Page
	if !s.reducedMotion(c) || s.windowResized || s.viewFrame <= 1 {
		s.pageFadeStarted = time.Time{}
		return
	}
	if prevPage != "" && prevPage != s.Page {
		s.pageFadeStarted = c.Now()
	}
	if s.pageFadeStarted.IsZero() {
		return
	}
	const duration = 150 * time.Millisecond
	elapsed := c.Now().Sub(s.pageFadeStarted)
	if elapsed >= duration {
		s.pageFadeStarted = time.Time{}
		return
	}
	t := float32(elapsed) / float32(duration)
	if t < 0 {
		t = 0
	}
	page.Opacity(t)
	c.AnimationFrame()
}

// dialogBodyOpacity reveals modal interior content once the dialog container
// has expanded roughly halfway under normal motion. Under reduced motion or
// resize it returns 1 so the 150 ms container fade drives visibility cleanly.
func (s *State) dialogBodyOpacity(c *ui.Context, key string, keyboard bool) float32 {
	if s.revealFades == nil {
		s.revealFades = map[string]revealFadeState{}
	}
	fullKey := "dialog-body:" + key
	prev, existed := s.revealFades[fullKey]
	next := revealFadeState{
		present:   true,
		started:   prev.started,
		lastFrame: s.viewFrame,
	}
	if s.reducedMotion(c) || s.windowResized || s.viewFrame <= 1 {
		next.started = time.Time{}
		s.revealFades[fullKey] = next
		return 1
	}
	if !existed || prev.lastFrame+1 < s.viewFrame {
		next.started = c.Now()
	}
	s.revealFades[fullKey] = next
	if next.started.IsZero() {
		return 1
	}
	delay := 70 * time.Millisecond
	fadeDur := 90 * time.Millisecond
	if keyboard {
		delay = 50 * time.Millisecond
		fadeDur = 75 * time.Millisecond
	}
	elapsed := c.Now().Sub(next.started)
	if elapsed >= delay+fadeDur {
		next.started = time.Time{}
		s.revealFades[fullKey] = next
		return 1
	}
	c.AnimationFrame()
	if elapsed <= delay {
		return 0
	}
	t := float32(elapsed-delay) / float32(fadeDur)
	return 1 - (1-t)*(1-t)
}

type revealFadeState struct {
	present   bool
	started   time.Time
	lastFrame uint64
}

func (s *State) pruneRevealFadesLocked() {
	if len(s.revealFades) <= 256 {
		return
	}
	for k, v := range s.revealFades {
		if v.started.IsZero() && v.lastFrame+2 < s.viewFrame {
			delete(s.revealFades, k)
		}
	}
}

func (s *State) clearReducedReveal(key string) {
	if !s.lastReducedMotion {
		return
	}
	if s.revealFades == nil {
		s.revealFades = map[string]revealFadeState{}
	}
	s.revealFades[key] = revealFadeState{
		present:   false,
		lastFrame: s.viewFrame,
	}
	s.pruneRevealFadesLocked()
}

// markReducedScope tracks whether a dynamic container (such as the title rule
// chip strip) was already visible on the preceding frame so newly appearing
// items inside it fade in over 150 ms under reduced motion without fading
// already-settled items on initial page entry.
func (s *State) markReducedScope(scopeKey string) bool {
	if !s.lastReducedMotion {
		return false
	}
	if s.revealFades == nil {
		s.revealFades = map[string]revealFadeState{}
	}
	fullKey := "scope:" + scopeKey
	prev, existed := s.revealFades[fullKey]
	ready := existed && prev.present && prev.lastFrame+1 == s.viewFrame
	s.revealFades[fullKey] = revealFadeState{
		present:   true,
		lastFrame: s.viewFrame,
	}
	s.pruneRevealFadesLocked()
	return ready
}

func (s *State) applyReducedAppear(c *ui.Context, key string, scopeReady bool, el ui.Element) ui.Element {
	if !s.reducedMotion(c) {
		return el
	}
	if s.revealFades == nil {
		s.revealFades = map[string]revealFadeState{}
	}
	prev, existed := s.revealFades[key]
	next := revealFadeState{
		present:   true,
		started:   prev.started,
		lastFrame: s.viewFrame,
	}
	if s.windowResized || s.viewFrame <= 1 {
		next.started = time.Time{}
		s.revealFades[key] = next
		return el
	}
	if scopeReady && (!existed || !prev.present || prev.lastFrame+1 < s.viewFrame) {
		next.started = c.Now()
	}
	if next.started.IsZero() {
		s.revealFades[key] = next
		s.pruneRevealFadesLocked()
		return el
	}
	const duration = 150 * time.Millisecond
	elapsed := c.Now().Sub(next.started)
	if elapsed >= duration {
		next.started = time.Time{}
		s.revealFades[key] = next
		return el
	}
	t := float32(elapsed) / float32(duration)
	if t < 0 {
		t = 0
	}
	opacity := 1 - (1-t)*(1-t)
	s.revealFades[key] = next
	c.AnimationFrame()
	return el.Opacity(opacity)
}

// applyReducedReveal drives a 150 ms pure opacity fade-in when a collapsible
// banner or conditional settings row appears under reduced motion, without any
// spatial shift or layout reflow.
func (s *State) applyReducedReveal(c *ui.Context, key string, el ui.Element) ui.Element {
	if !s.reducedMotion(c) {
		return el
	}
	if s.revealFades == nil {
		s.revealFades = map[string]revealFadeState{}
	}
	prev, existed := s.revealFades[key]
	next := revealFadeState{
		present:   true,
		started:   prev.started,
		lastFrame: s.viewFrame,
	}
	if s.windowResized || s.viewFrame <= 1 {
		next.started = time.Time{}
		s.revealFades[key] = next
		return el
	}
	if existed && !prev.present && prev.lastFrame+1 == s.viewFrame {
		next.started = c.Now()
	}
	if next.started.IsZero() {
		s.revealFades[key] = next
		s.pruneRevealFadesLocked()
		return el
	}
	const duration = 150 * time.Millisecond
	elapsed := c.Now().Sub(next.started)
	if elapsed >= duration {
		next.started = time.Time{}
		s.revealFades[key] = next
		return el
	}
	t := float32(elapsed) / float32(duration)
	if t < 0 {
		t = 0
	}
	// Quadratic ease-out keeps reduced-motion reveals gentle without spatial motion.
	opacity := 1 - (1-t)*(1-t)
	s.revealFades[key] = next
	c.AnimationFrame()
	return el.Opacity(opacity)
}

func directionalPageTransition(dir float32, keyboard bool) ui.ElementTransition {
	anim := &panelMotion
	if keyboard {
		anim = &libraryKeyboardMotion
	}
	return ui.ElementTransition{
		Animation:    anim,
		ExitDuration: 130 * time.Millisecond,
		ExitEase:     ui.EaseIn,
		Colors:       true,
		Enter:        &ui.Motion{Y: 12 * dir},
		Exit:         &ui.Motion{Y: -12 * dir},
	}
}

func directionalViewTransition(dir, offset float32, keyboard bool) ui.ElementTransition {
	anim := &panelMotion
	if keyboard {
		anim = &libraryKeyboardMotion
	}
	tr := ui.ElementTransition{
		Animation:    anim,
		ExitDuration: 130 * time.Millisecond,
		ExitEase:     ui.EaseIn,
		Exit:         &ui.Motion{X: -offset * dir},
	}
	if dir != 0 {
		tr.Enter = &ui.Motion{X: offset * dir}
	}
	return tr
}

func tactile(e ui.Element) ui.Element {
	e.Transition(hoverTransition)
	pose := ui.Pose{}
	if e.Pressed() {
		pose.Scale = .975
	}
	return e.AnimatePose(pose, tactileMotion)
}

func indicatorAnim(keyboardFocused bool) *ui.Animation {
	if keyboardFocused {
		return &indicatorKeyboardMotion
	}
	return &indicatorMotion
}

func (s *State) glidingSegmented(c *ui.Context, key, label string, selected int, labels []string, match any, disabled bool, choose func(int)) {
	s.glidingSegmentedWithInput(c, key, label, selected, labels, match, disabled, func(idx int, _ bool) {
		choose(idx)
	})
}

func (s *State) glidingSegmentedWithInput(c *ui.Context, key, label string, selected int, labels []string, _ any, disabled bool, choose func(int, bool)) {
	pal := colors(c)
	activeIndex := selected
	parts := ui.SegmentedBase(c.Key(key), &selected, len(labels))
	keyboard := parts.Track.FocusVisible()
	parts.Track.Label(label).Shrink(0).Gap(4).Padding(4).Radius(radiusControl).Background(pal.sunken).Border(1, pal.line).Disabled(disabled).Children(func() {
		var activeSeg ui.Element
		activeKey := ""
		for index, text := range labels {
			idx := index
			active := activeIndex == idx
			seg := parts.Segment(idx).Label(text).Padding(compactPaddingY, 12).Radius(radiusSmall).Center().Shrink(0).
				FontSize(textSize(c, textControl)).FontWeight(500).Cursor(ui.CursorPointer).TextColor(pal.muted).Disabled(disabled)
			if seg.FocusVisible() {
				keyboard = true
			}
			if active {
				seg.TextColor(pal.ink).FontWeight(600)
				activeSeg = seg
				activeKey = fmt.Sprintf("%d", idx)
			} else if seg.Hovered() {
				seg.TextColor(pal.ink)
			}
			tactile(seg).Children(func() {
				ui.Text(c, text).SingleLine()
			})
			if active {
				seg.OnClick(func() {
					if !disabled {
						choose(idx, seg.FocusVisible())
					}
				})
			}
		}
		s.paintElasticIndicator(c, key, parts.Track, activeKey, activeSeg, elasticIndicatorStyle{
			fill:         pal.segThumb,
			radius:       radiusSmall,
			shadow:       true,
			shadowColor:  pal.cardShadow,
			topHighlight: pal.topHighlight,
		}, keyboard)
	}).OnChange(func() {
		if !disabled {
			choose(selected, keyboard)
		}
	})
}
