package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestDesignSystemRegistersGeistWeights(t *testing.T) {
	uiTestImages.Do(loadTestImages)
	families := ui.FontFamilies()
	found := false
	for _, f := range families {
		if f.Name == "Geist" && f.Registered {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("Geist font is not registered in MyGo: %+v", families)
	}
	measureWidth := func(weight int) float32 {
		var w float32
		tt := newTestUI(t, func(c *ui.Context) {
			installTheme(c, false)
			ui.Row(c).Children(func() {
				el := ui.Text(c, "Dipper 0123456789 Release Title").Font("Geist").FontSize(24).FontWeight(weight)
				w = el.Bounds().W
			})
		}, 800, 120)
		tt.Frame()
		tt.Frame()
		return w
	}
	w400 := measureWidth(400)
	w500 := measureWidth(500)
	w600 := measureWidth(600)
	w700 := measureWidth(700)
	if w400 <= 0 || w700 <= w400 {
		t.Fatalf("Geist weights did not resolve distinct faces: w400=%g w500=%g w600=%g w700=%g", w400, w500, w600, w700)
	}
	if w500 == w400 && w600 == w400 {
		t.Fatalf("Geist intermediate weights collapsed to regular: w400=%g w500=%g w600=%g w700=%g", w400, w500, w600, w700)
	}
}

func TestDesignSystemIconsUseReiconStrokeAndBox(t *testing.T) {
	uiTestImages.Do(loadTestImages)
	if !strings.Contains(reiconSVGPrefix, `stroke-width="1.5"`) || !strings.Contains(reiconSVGPrefix, `stroke="currentColor"`) {
		t.Fatalf("icon SVG prefix does not enforce Reicon 1.5px outline stroke: %s", reiconSVGPrefix)
	}
	if len(icons) != len(iconPaths) || len(icons) < 20 {
		t.Fatalf("loaded %d icons, want %d", len(icons), len(iconPaths))
	}
	var outer ui.Rect
	t2 := newTestUI(t, func(c *ui.Context) {
		installTheme(c, false)
		ui.Row(c).Children(func() {
			wrap := ui.Box(c.Key("icon-wrap")).Children(func() {
				icon(c, "settings")
			})
			outer = wrap.Bounds()
		})
	}, 120, 120)
	t2.Frame()
	t2.Frame()
	if outer.W != 24 || outer.H != 24 {
		t.Fatalf("icon layout box = %.0fx%.0f, want 24x24", outer.W, outer.H)
	}
}

func TestDesignSystemFlatLayoutAndNoBeginnerStrip(t *testing.T) {
	if textMeta < 14 || textControl < 14 || textBody < 14 || textSection < 14 || textTitle < 14 {
		t.Fatalf("minimum font size violated: meta=%g control=%g body=%g section=%g title=%g", textMeta, textControl, textBody, textSection, textTitle)
	}

	// Browse omits beginner hint strip and source-name caption.
	browse := uiFixture(t, "browse")
	browse.IntroHidden = false
	bt := newTestUI(t, browse.view, 1320, 860)
	for _, banned := range []string{"第一次追番？", "了解怎么追", "来源：蜜柑计划"} {
		if bt.HasText(banned) {
			t.Errorf("browse still renders banned copy %q", banned)
		}
	}

	// Settings sections sit directly on canvas (no framed surface cards).
	for _, appearance := range []string{appearanceLight, appearanceDark} {
		t.Run("settings/"+appearance, func(t *testing.T) {
			s := uiFixture(t, "settings")
			s.Appearance = appearance
			tt := newTestUIWith(t, s.view, 1320, 860, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
			pal := lightPalette
			if appearance == appearanceDark {
				pal = darkPalette
			}
			sec, ok := tt.Find("外观与动效")
			if !ok {
				t.Fatal("missing settings section heading")
			}
			// Sample background immediately left of section heading: must be canvas, not a framed card.
			frame := tt.Image()
			bg := color.NRGBAModel.Convert(frame.At(int(sec.X)-10, int(sec.Y+sec.H/2))).(color.NRGBA)
			want := color.NRGBA{R: pal.canvas.R, G: pal.canvas.G, B: pal.canvas.B, A: 255}
			if bg != want {
				t.Errorf("settings section background = %v, want flat canvas %v", bg, want)
			}
		})
	}

	// Download rows sit directly on canvas (no card boxes) and have no green completion marks.
	dl := uiFixture(t, "downloads")
	dl.Appearance = appearanceDark
	dt := newTestUIWith(t, dl.view, 1320, 860, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	rowTitle, ok := dt.Find(dl.Downloads[0].Title)
	if !ok {
		t.Fatal("missing download row title")
	}
	frame := dt.Image()
	bg := color.NRGBAModel.Convert(frame.At(int(rowTitle.X)-4, int(rowTitle.Y+rowTitle.H/2))).(color.NRGBA)
	wantCanvas := color.NRGBA{R: darkPalette.canvas.R, G: darkPalette.canvas.G, B: darkPalette.canvas.B, A: 255}
	if bg != wantCanvas {
		t.Errorf("download row rests on %v, want flat canvas %v (no card box)", bg, wantCanvas)
	}
}

func TestDesignSystemNeutralAccentBudget(t *testing.T) {
	for _, page := range []string{"downloads", "settings"} {
		for _, appearance := range []string{appearanceLight, appearanceDark} {
			t.Run(page+"/"+appearance, func(t *testing.T) {
				s := uiFixture(t, page)
				s.Appearance = appearance
				tt := newTestUIWith(t, s.view, 1320, 860, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
				img := tt.Image()
				bounds := img.Bounds()
				total, neutral, accent := 0, 0, 0
				for y := bounds.Min.Y; y < bounds.Max.Y; y += 2 {
					for x := bounds.Min.X; x < bounds.Max.X; x += 2 {
						c := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
						total++
						spread := max(c.R, c.G, c.B) - min(c.R, c.G, c.B)
						if spread <= 16 {
							neutral++
						} else if c.B > c.R+24 {
							accent++
						}
					}
				}
				neutralRatio := float64(neutral) / float64(total)
				accentRatio := float64(accent) / float64(total)
				if neutralRatio < 0.85 {
					t.Errorf("%s/%s neutral pixel ratio = %.2f, want >= 0.85", page, appearance, neutralRatio)
				}
				if accentRatio > 0.12 {
					t.Errorf("%s/%s accent pixel ratio = %.2f, want <= 0.12", page, appearance, accentRatio)
				}
				_ = image.Point{}
			})
		}
	}
}

func relativeLuminance(c ui.Color) float64 {
	channel := func(v uint8) float64 {
		s := float64(v) / 255.0
		if s <= 0.03928 {
			return s / 12.92
		}
		return math.Pow((s+0.055)/1.055, 2.4)
	}
	return 0.2126*channel(c.R) + 0.7152*channel(c.G) + 0.0722*channel(c.B)
}

func wcagContrastRatio(a, b ui.Color) float64 {
	la, lb := relativeLuminance(a), relativeLuminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

func TestDesignSystemControlBorderContrastMeetsThreeToOne(t *testing.T) {
	for _, tc := range []struct {
		name string
		pal  colorPalette
	}{
		{"light", lightPalette},
		{"dark", darkPalette},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := tc.pal.controlBorder
			if b.A != 255 {
				t.Fatalf("%s controlBorder must be opaque for deterministic contrast, got alpha=%d", tc.name, b.A)
			}
			if b.R < b.G || b.G < b.B {
				t.Fatalf("%s controlBorder %+v has cold tint, want warm neutral R>=G>=B", tc.name, b)
			}
			if spread := max(int(b.R), max(int(b.G), int(b.B))) - min(int(b.R), min(int(b.G), int(b.B))); spread > 14 {
				t.Fatalf("%s controlBorder %+v spread=%d exceeds neutral budget <=14", tc.name, b, spread)
			}
			for _, surface := range []struct {
				label string
				col   ui.Color
			}{
				{"canvas", tc.pal.canvas},
				{"surface", tc.pal.surface},
				{"chrome", tc.pal.chrome},
			} {
				ratio := wcagContrastRatio(b, surface.col)
				if ratio < 3.0 {
					t.Errorf("%s controlBorder vs %s contrast = %.2f:1, want >= 3.0:1", tc.name, surface.label, ratio)
				}
			}
		})
	}
}

func TestDesignSystemRegistersGeistMonoAndTabularNumerals(t *testing.T) {
	uiTestImages.Do(loadTestImages)
	families := ui.FontFamilies()
	found := false
	for _, f := range families {
		if f.Name == "Geist Mono" && f.Registered {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("Geist Mono font is not registered in MyGo: %+v", families)
	}
	narrowW, _ := ui.ShapeText("11111", ui.Font{Family: "Geist", Size: 18, Weight: 500, Features: "tnum"}, 0).Size()
	wideW, _ := ui.ShapeText("88888", ui.Font{Family: "Geist", Size: 18, Weight: 500, Features: "tnum"}, 0).Size()
	if narrowW <= 0 || math.Abs(float64(narrowW-wideW)) > 0.25 {
		t.Fatalf("Geist tnum digits did not align: width(11111)=%.2f width(88888)=%.2f", narrowW, wideW)
	}
}

func TestDesignSystemNoHardcodedHexColorsOutsideAppearance(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") || name == "appearance.go" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(".", name))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), "ui.Hex(") {
			t.Errorf("%s contains hardcoded ui.Hex(...) outside appearance.go; use colorPalette tokens", name)
		}
	}
}

func TestDesignSystemFourDIPGridInSourceAndTokens(t *testing.T) {
	for _, tok := range []struct {
		name string
		val  float32
	}{
		{"radiusSmall", radiusSmall},
		{"radiusControl", radiusControl},
		{"radiusPanel", radiusPanel},
		{"radiusSheet", radiusSheet},
		{"radiusDialog", radiusDialog},
		{"radiusLargeSheet", radiusLargeSheet},
		{"posterOverlayInset", posterOverlayInset},
		{"posterOverlayRadius", posterOverlayRadius},
		{"controlGap", controlGap},
		{"controlPaddingY", controlPaddingY},
		{"controlPaddingX", controlPaddingX},
		{"compactPaddingY", compactPaddingY},
		{"compactPaddingX", compactPaddingX},
		{"iconButtonSize", iconButtonSize},
		{"chevronBoxSize", chevronBoxSize},
		{"progressBarHeight", progressBarHeight},
		{"statusDotSize", statusDotSize},
		{"sidebarWidth", sidebarWidth},
		{"topbarHeight", topbarHeight},
		{"posterGapX", posterGapX},
		{"posterGapY", posterGapY},
		{"settingsMaxWidth", settingsMaxWidth},
	} {
		if tok.val <= 0 || math.Mod(float64(tok.val), 4) != 0 {
			t.Errorf("token %s = %g is not a positive multiple of 4 DIP", tok.name, tok.val)
		}
	}
	if progressBarRadius != 2 || statusDotRadius != 2 {
		t.Errorf("sub-grid end-cap radii = (%g, %g), want (2, 2)", progressBarRadius, statusDotRadius)
	}

	spacingMethods := map[string]bool{
		"Padding": true, "PaddingStart": true, "PaddingEnd": true,
		"Gap": true, "Margin": true,
	}
	sizeAndRadiusMethods := map[string]bool{
		"Radius": true, "Width": true, "Height": true,
		"MinHeight": true, "MinWidth": true, "MaxWidth": true, "MaxHeight": true,
		"Size": true, "Top": true, "Bottom": true, "Left": true, "Right": true,
	}

	fset := token.NewFileSet()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, filepath.Join(".", name), nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) == 0 {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			method := sel.Sel.Name
			isSpacing := spacingMethods[method]
			isSizeOrRadius := sizeAndRadiusMethods[method]
			if !isSpacing && !isSizeOrRadius {
				return true
			}
			for _, arg := range call.Args {
				lit, ok := arg.(*ast.BasicLit)
				if !ok || (lit.Kind != token.INT && lit.Kind != token.FLOAT) {
					continue
				}
				v, err := strconv.ParseFloat(lit.Value, 64)
				if err != nil {
					continue
				}
				pos := fset.Position(lit.Pos())
				if isSpacing {
					if math.Mod(v, 4) != 0 {
						t.Errorf("%s:%d: %s(%s) violates 4 DIP spacing grid", name, pos.Line, method, lit.Value)
					}
					continue
				}
				// Size, inset, and radius literals: must be multiples of 4 DIP, except 0, 1 (outline), or 2 (underline / semicircular cap).
				if math.Mod(v, 4) != 0 && v != 0 && v != 1 && v != 2 {
					t.Errorf("%s:%d: %s(%s) violates 4 DIP geometry/radius grid", name, pos.Line, method, lit.Value)
				}
			}
			return true
		})
	}
}

func TestDesignSystemUnifiedProgressBars(t *testing.T) {
	requireProgressHeights := func(t *testing.T, scope string, tt *ui.Tester, wantCount int) {
		t.Helper()
		count := 0
		for _, info := range tt.AccessAll() {
			if info.Role != ui.RoleProgress || info.Bounds.W <= 0 || info.Bounds.H <= 0 {
				continue
			}
			count++
			if info.Bounds.H != progressBarHeight {
				t.Errorf("%s progress bar #%d (%q) height = %.1f DIP, want unified %g DIP",
					scope, count, info.Name, info.Bounds.H, progressBarHeight)
			}
		}
		if count < wantCount {
			t.Errorf("%s rendered %d visible RoleProgress bars, want at least %d", scope, count, wantCount)
		}
	}

	// 1. Episode library: completed mid-episode watch-resume bar + active episode download bar.
	episodes := uiFixture(t, "episodes")
	episodes.LibraryID = episodes.Subscriptions[0].ID
	episodes.Downloads[2].Watched = false
	episodes.Downloads[2].WatchPosSec = 754
	episodes.Downloads[2].WatchDurSec = 1440
	ett := newTestUIWith(t, episodes.view, 1320, 860, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	requireProgressHeights(t, "episodes", ett, 2)

	// 2. Downloads page: series aggregate bar + active/completed task transfer bars.
	dl := uiFixture(t, "downloads")
	dtt := newTestUIWith(t, dl.view, 1320, 860, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	requireProgressHeights(t, "downloads", dtt, 4)

	// 3. Settings page: software update download progress bar.
	settings := uiFixture(t, "settings")
	settings.SoftwareUpdate.Busy = true
	settings.SoftwareUpdate.Progress = 50
	settings.SoftwareUpdate.Total = 100
	stt := newTestUIWith(t, settings.view, 1320, 860, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	uiScrollTo(t, stt, "更新下载进度")
	requireProgressHeights(t, "settings", stt, 1)
}
