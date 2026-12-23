package main

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

type pooledUITester struct {
	view func(*ui.Context)
	tt   *ui.Tester
}

// uiTesterPool reuses headless ui.Tester instances keyed by immutable startup
// options so Linux Pango/fontconfig font maps and glyph atlases stay warm across
// tests instead of re-initializing on every subtest.
var uiTesterPool = map[ui.TesterOptions][]*pooledUITester{}

func newTestUI(t *testing.T, view func(*ui.Context), width, height int) *ui.Tester {
	t.Helper()
	return newTestUIWith(t, view, width, height, ui.TesterOptions{})
}

func newTestUIWith(t *testing.T, view func(*ui.Context), width, height int, opts ui.TesterOptions) *ui.Tester {
	t.Helper()
	var slot *pooledUITester
	if free := uiTesterPool[opts]; len(free) > 0 {
		slot = free[len(free)-1]
		uiTesterPool[opts] = free[:len(free)-1]
	} else {
		slot = &pooledUITester{}
		slot.tt = ui.NewTesterWith(func(c *ui.Context) {
			if slot.view != nil {
				slot.view(c)
			} else {
				c.CloseToast("")
			}
		}, width, height, opts)
	}
	slot.view = view
	slot.tt.SetSize(width, height)
	t.Cleanup(func() {
		slot.view = nil
		slot.tt.ClickAt(-100, -100)
		slot.tt.Frame()
		slot.tt.Advance(2 * time.Second)
		uiTesterPool[opts] = append(uiTesterPool[opts], slot)
	})
	return slot.tt
}
