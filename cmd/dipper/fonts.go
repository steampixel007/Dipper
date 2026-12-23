package main

import (
	"embed"
	"sync"

	"github.com/egoist/mygo/ui"
)

//go:embed assets/fonts/Geist-Regular.ttf assets/fonts/Geist-Medium.ttf assets/fonts/Geist-SemiBold.ttf assets/fonts/Geist-Bold.ttf assets/fonts/GeistMono-Regular.ttf assets/fonts/GeistMono-Medium.ttf
var geistFonts embed.FS

const (
	uiFontFamily     = "Geist, Microsoft YaHei UI, PingFang SC, Noto Sans CJK SC"
	uiMonoFontFamily = "Geist Mono, Cascadia Mono, Consolas, SF Mono, ui-monospace, Microsoft YaHei UI, PingFang SC, Noto Sans CJK SC"
)

var embeddedFonts = []struct {
	path, family string
}{
	{"assets/fonts/Geist-Regular.ttf", "Geist"},
	{"assets/fonts/Geist-Medium.ttf", "Geist"},
	{"assets/fonts/Geist-SemiBold.ttf", "Geist"},
	{"assets/fonts/Geist-Bold.ttf", "Geist"},
	{"assets/fonts/GeistMono-Regular.ttf", "Geist Mono"},
	{"assets/fonts/GeistMono-Medium.ttf", "Geist Mono"},
}

var loadFontsOnce sync.Once

// loadFonts registers the embedded Geist sans (400, 500, 600, 700) and
// Geist Mono (400, 500) static weights with MyGo once so text and technical
// slots stay offline and consistent with native CJK fallback.
func loadFonts() {
	loadFontsOnce.Do(func() {
		for _, font := range embeddedFonts {
			data, err := geistFonts.ReadFile(font.path)
			if err != nil {
				panic("read embedded font " + font.path + ": " + err.Error())
			}
			if err := ui.RegisterFont(data, font.family); err != nil {
				panic("register embedded font " + font.path + ": " + err.Error())
			}
		}
	})
}
