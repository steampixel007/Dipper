package main

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestSafeTriangleGeometry(t *testing.T) {
	subRight := ui.Rect{X: 300, Y: 100, W: 200, H: 120}
	anchor := ui.Point{X: 200, Y: 140}

	// Diagonal path from anchor toward top/bottom of submenu stays inside.
	if !pointInSafeTriangle(ui.Point{X: 250, Y: 160}, anchor, subRight, 8) {
		t.Fatal("diagonal point toward submenu must be inside safe triangle")
	}
	// Extended 8 DIP margin above top edge of submenu is included.
	if !pointInSafeTriangle(ui.Point{X: 298, Y: 94}, anchor, subRight, 8) {
		t.Fatal("point inside 8 DIP extended top margin must be inside safe triangle")
	}
	// Straight down away from submenu slope is outside.
	if pointInSafeTriangle(ui.Point{X: 200, Y: 200}, anchor, subRight, 8) {
		t.Fatal("point straight below anchor must be outside safe triangle")
	}
	// Moving left away from right-side submenu is outside.
	if pointInSafeTriangle(ui.Point{X: 160, Y: 140}, anchor, subRight, 8) {
		t.Fatal("point moving away from submenu must be outside safe triangle")
	}
	// Flipped submenu on the left of parent menu.
	subLeft := ui.Rect{X: 40, Y: 100, W: 140, H: 120}
	anchorRight := ui.Point{X: 260, Y: 140}
	if !pointInSafeTriangle(ui.Point{X: 220, Y: 170}, anchorRight, subLeft, 8) {
		t.Fatal("diagonal point toward left-flipped submenu must be inside safe triangle")
	}
	if pointInSafeTriangle(ui.Point{X: 280, Y: 140}, anchorRight, subLeft, 8) {
		t.Fatal("point moving away from left-flipped submenu must be outside safe triangle")
	}
}

func TestCascadingMenuOpenCloseDelaysSafeTriangleAndKeyboard(t *testing.T) {
	openHeroMenu := func(t *testing.T, reduceMotion bool) (*State, *ui.Tester, ui.Rect, ui.Rect) {
		t.Helper()
		s := uiFixture(t, "episodes")
		s.LibraryID = s.Subscriptions[0].ID
		s.ReduceEffects = reduceMotion
		tt := ui.NewTester(s.view, 1320, 860)
		if reduceMotion {
			tt.SetPreferences(ui.Preferences{ReduceMotion: true})
		}
		uiClick(t, tt, "更多操作")
		if !s.LibraryMenuOpen {
			t.Fatal("clicking library menu trigger did not open cascading menu")
		}
		subTrigger := requireLayoutBound(t, tt, "文件与记录", 1320, 860)
		nextItem := requireLayoutBound(t, tt, watchText.markAllWatched, 1320, 860)
		return s, tt, subTrigger, nextItem
	}

	t.Run("open_close_delays_with_reduced_motion", func(t *testing.T) {
		for _, reduce := range []bool{false, true} {
			_, tt, subTrigger, _ := openHeroMenu(t, reduce)
			subLabel := "打开番剧文件夹"

			// Hover submenu trigger: must NOT open before 120 ms.
			tt.Move(subTrigger.X+subTrigger.W/2, subTrigger.Y+subTrigger.H/2)
			tt.Advance(80 * time.Millisecond)
			if _, ok := tt.Find(subLabel); ok {
				t.Fatalf("reduce=%v: submenu opened before 120 ms open delay", reduce)
			}

			// Advancing past 120 ms opens submenu.
			tt.Advance(60 * time.Millisecond)
			subItem := requireLayoutBound(t, tt, subLabel, 1320, 860)

			// Leave both parent item and submenu: must stay open at 200 ms.
			tt.Move(40, 40)
			tt.Advance(200 * time.Millisecond)
			if _, ok := tt.Find(subLabel); !ok {
				t.Fatalf("reduce=%v: submenu closed before 300 ms close delay", reduce)
			}

			// Re-entering submenu cancels the close timer.
			tt.Move(subItem.X+subItem.W/2, subItem.Y+subItem.H/2)
			tt.Advance(200 * time.Millisecond)
			if _, ok := tt.Find(subLabel); !ok {
				t.Fatalf("reduce=%v: re-entering submenu did not cancel close timer", reduce)
			}

			// Leaving again past 300 ms closes submenu.
			tt.Move(40, 40)
			tt.Advance(340 * time.Millisecond)
			if err := tt.Click(subLabel); err == nil {
				t.Fatalf("reduce=%v: submenu remained interactive past 300 ms close delay", reduce)
			}
			tt.Advance(160 * time.Millisecond)
			if _, ok := tt.Find(subLabel); ok {
				t.Fatalf("reduce=%v: submenu stayed visible after exit settled", reduce)
			}
		}
	})

	t.Run("safe_triangle_protection", func(t *testing.T) {
		_, tt, subTrigger, nextItem := openHeroMenu(t, true)
		subLabel := "打开番剧文件夹"

		// Click opens submenu immediately (no 120 ms wait).
		tt.ClickAt(subTrigger.X+subTrigger.W/2, subTrigger.Y+subTrigger.H/2)
		subItem := requireLayoutBound(t, tt, subLabel, 1320, 860)

		// Determine direction toward submenu (left or right of parent menu).
		dir := float32(1)
		if subItem.X < subTrigger.X {
			dir = -1
		}
		// Start on the far side of subTrigger so diagonal step across nextItem moves toward submenu.
		startX := subTrigger.X + subTrigger.W/2 - dir*40
		tt.Move(startX, subTrigger.Y+subTrigger.H/2)
		tt.Frame()

		// Step diagonally onto nextItem (below subTrigger) moving toward submenu edge:
		// inside the safe triangle -> submenu MUST stay open!
		diagX := startX + dir*90
		diagY := nextItem.Y + nextItem.H/2
		tt.Move(diagX, diagY)
		tt.Advance(40 * time.Millisecond)
		if _, ok := tt.Find(subLabel); !ok {
			t.Fatal("moving diagonally inside safe triangle closed submenu prematurely")
		}

		// Stopping inside parent menu on nextItem for > 120 ms lets nextItem take over.
		tt.Advance(140 * time.Millisecond)
		if err := tt.Click(subLabel); err == nil {
			t.Fatal("stopping inside parent menu past open delay did not hand over to hovered item")
		}

		// Re-open submenu and move AWAY from submenu (outside safe triangle) onto nextItem:
		// must yield immediately!
		tt.ClickAt(subTrigger.X+subTrigger.W/2, subTrigger.Y+subTrigger.H/2)
		requireLayoutBound(t, tt, subLabel, 1320, 860)
		tt.Move(subTrigger.X+subTrigger.W/2, subTrigger.Y+subTrigger.H/2)
		tt.Frame()
		tt.Move(subTrigger.X+subTrigger.W/2-dir*30, nextItem.Y+nextItem.H/2)
		tt.Frame()
		if err := tt.Click(subLabel); err == nil {
			t.Fatal("moving outside safe triangle onto sibling did not close submenu immediately")
		}
	})

	t.Run("keyboard_navigation", func(t *testing.T) {
		s, tt, _, _ := openHeroMenu(t, true)
		openedFolder := ""
		s.OpenFolder = func(path string) { openedFolder = path }
		subLabel := "打开番剧文件夹"

		// Move down 5 times to reach "文件与记录" (index 4: view, edit, pause, check, files-group).
		for i := 0; i < 5; i++ {
			tt.Key(0, ui.KeyDown)
		}
		// Right arrow opens submenu immediately.
		tt.Key(0, ui.KeyRight)
		requireLayoutBound(t, tt, subLabel, 1320, 860)
		if !tt.Focused(subLabel) {
			t.Fatal("Right arrow did not focus the first submenu item")
		}

		// Left arrow closes submenu immediately while keeping parent menu open.
		tt.Key(0, ui.KeyLeft)
		if !tt.Focused("文件与记录") || tt.Click(subLabel) == nil {
			t.Fatal("Left arrow did not return focus and release the submenu's input immediately")
		}
		if !s.LibraryMenuOpen {
			t.Fatal("Left arrow closed the entire menu instead of only the submenu")
		}

		// Right arrow again, then Enter activates first submenu item (打开番剧文件夹).
		tt.Key(0, ui.KeyRight)
		requireLayoutBound(t, tt, subLabel, 1320, 860)
		tt.Key(0, ui.KeyEnter)
		if openedFolder != s.Subscriptions[0].Folder {
			t.Fatalf("Enter in submenu opened %q, want %q", openedFolder, s.Subscriptions[0].Folder)
		}
		if s.LibraryMenuOpen {
			t.Fatal("activating a submenu item left the menu open")
		}
		if _, ok := tt.Find("打开文件夹"); ok {
			t.Fatal("the episode library header duplicates the folder action in the menu")
		}

		// Reopen with Space from the restored trigger focus.
		if !tt.Focused("更多操作") {
			t.Fatal("activating the folder action did not restore trigger focus")
		}
		tt.Key(0, ui.KeySpace)
		if !tt.Focused("查看资源") {
			t.Fatal("Space on the trigger did not focus the first menu item")
		}
		for i := 0; i < 4; i++ {
			tt.Key(0, ui.KeyDown)
		}
		tt.Key(0, ui.KeyRight)
		requireLayoutBound(t, tt, subLabel, 1320, 860)
		tt.Key(0, ui.KeyEscape)
		if !tt.Focused("文件与记录") || !s.LibraryMenuOpen {
			t.Fatal("first Escape should close only the submenu and return focus to its row")
		}
		tt.Key(0, ui.KeyEscape)
		if s.LibraryMenuOpen || !tt.Focused("更多操作") {
			t.Fatal("second Escape did not close the parent menu and restore the trigger's focus")
		}
	})
}

func TestLibraryMenuKeepsTargetsAcrossWatchUpdates(t *testing.T) {
	for _, input := range []string{"pointer", "keyboard"} {
		t.Run(input, func(t *testing.T) {
			s := uiFixture(t, "episodes")
			s.LibraryID = s.Subscriptions[0].ID
			s.Update = func(update func()) { update() }
			tt := newTestUI(t, s.view, 1320, 860)
			uiClick(t, tt, "更多操作")
			mark := requireLayoutBound(t, tt, watchText.markAllWatched, 1320, 860)
			cancel := requireLayoutBound(t, tt, "取消追番", 1320, 860)
			x, y := mark.X+mark.W/2, mark.Y+mark.H/2
			if input == "pointer" {
				tt.Move(x, y)
			} else {
				tt.Key(0, ui.KeyUp)
				if !tt.Focused("取消追番") {
					t.Fatal("could not select the last item")
				}
			}
			d := s.Downloads[2]
			s.recordWatchProgress(d.ID, d.Folder, "", 0, 1440, true)
			tt.Frame()
			tt.Advance(300 * time.Millisecond)
			if current, _ := tt.Find("取消追番"); current != cancel {
				t.Fatalf("watch progress moved cancel from %+v to %+v", cancel, current)
			}
			if input == "pointer" {
				tt.ClickAt(x, y)
				if len(s.Subscriptions) != 2 || s.undoNotice != "" {
					t.Fatal("the former mark-all target dispatched a different action")
				}
			} else {
				tt.Key(0, ui.KeyRight)
				if !tt.Focused("取消追番") {
					t.Fatal("last item lost focus after the watch update")
				}
				tt.Key(0, ui.KeyUp)
				if !tt.Focused("文件与记录") {
					t.Fatal("the unavailable mark-all action is still selectable")
				}
			}
			if s.LibraryMenuOpen {
				tt.Key(0, ui.KeyEscape)
			}
			tt.Advance(300 * time.Millisecond)
			uiClick(t, tt, "更多操作")
			if tt.HasText(watchText.markAllWatched) {
				t.Fatal("reopening the menu retained an obsolete action")
			}
		})
	}
}

func TestCascadingMenuTracksReorderedKeys(t *testing.T) {
	items := []cascadingMenuItem{
		{Key: "first", Label: "First"},
		{Key: "files", Label: "Files", Submenu: []cascadingMenuItem{{Key: "folder", Label: "Folder"}}},
		{Key: "last", Label: "Last"},
	}
	open := true
	tt := newTestUI(t, func(c *ui.Context) {
		anchor := ui.Button(c.Key("trigger"), "Menu")
		cascadingMenu(c, "menu", anchor, &open, true, false, items)
	}, 640, 480)
	for i := 0; i < len(items) && !tt.Focused("Files"); i++ {
		tt.Key(0, ui.KeyDown)
	}
	items = items[1:]
	tt.Frame()
	tt.Key(0, ui.KeyRight)
	if !tt.Focused("Folder") {
		t.Fatal("right arrow did not open the reordered Files submenu")
	}
	items = items[1:]
	tt.Frame()
	tt.Key(0, ui.KeyRight)
	if !tt.Focused("Last") {
		t.Fatal("removing the active submenu did not restore a valid target")
	}
}

func TestUICascadingMenuKeepsFlippedAnchorAndStableHitTargets(t *testing.T) {
	const width, height = 640, 420
	var open bool
	var lastWidth float32
	acts := 0
	items := []cascadingMenuItem{
		{Key: "group", Label: "Files and records", Submenu: []cascadingMenuItem{
			{Key: "folder", Label: "Show anime folder", Action: func() { acts++ }},
			{Key: "downloads", Label: "Show downloads"},
		}},
		{Key: "last", Label: "Last action"},
	}
	tt := newTestUI(t, func(c *ui.Context) {
		w, h := c.Size()
		resized := lastWidth != 0 && lastWidth != w
		lastWidth = w
		ui.Box(c).Fill().Background(ui.RGB(20, 30, 40)).Children(func() {
			trigger := ui.ButtonBase(c.Key("trigger")).Label("More actions").
				Absolute().Left(w-100).Top(h-64).Size(60, 28)
			if trigger.Clicked() {
				open = !open
			}
			cascadingMenu(c, "menu", trigger, &open, false, resized, items)
		})
	}, width, height)
	tt.Frame()

	if err := tt.Click("More actions"); err != nil {
		t.Fatal(err)
	}
	first := requireLayoutBound(t, tt, "Files and records", width, height)
	last := requireLayoutBound(t, tt, "Last action", width, height)
	trigger := requireLayoutBound(t, tt, "More actions", width, height)
	if last.Y+last.H >= trigger.Y {
		t.Fatalf("test requires the main menu to flip above its trigger: last=%+v trigger=%+v", last, trigger)
	}
	above := ui.Rect{X: last.X + last.W - 42, Y: last.Y + last.H - 4, W: 38, H: 12}
	far := ui.Rect{X: first.X, Y: first.Y, W: 32, H: 12}
	surface := lightPalette.surface
	if countColorNearPixels(tt.Image(), above, surface, 6) != 0 {
		t.Fatal("the main menu occupied visible area in the opening frame")
	}
	tt.Advance(45 * time.Millisecond)
	if countColorNearPixels(tt.Image(), above, surface, 6) < 50 ||
		countColorNearPixels(tt.Image(), far, surface, 6) != 0 {
		t.Fatal("the main menu did not expand from its flipped bottom-right corner")
	}
	if got, _ := tt.Find("Files and records"); got != first {
		t.Fatalf("the main menu's hit target shifted during opening: got %+v, want %+v", got, first)
	}
	if countColorNearPixels(tt.Image(), first, surface, 6) != 0 {
		t.Fatal("fixture requires the submenu trigger to still be outside the painted panel")
	}
	if err := tt.Click("Files and records"); err != nil {
		t.Fatalf("the final row hit target during opening was unavailable: %v", err)
	}
	subItem := requireLayoutBound(t, tt, "Show anime folder", width, height)
	if subItem.X+subItem.W >= first.X {
		t.Fatalf("test requires the submenu to flip left: submenu=%+v parent=%+v", subItem, first)
	}
	tt.Advance(400 * time.Millisecond)

	// Open the submenu again from the settled parent so its own anchor is isolated.
	tt.Key(0, ui.KeyLeft)
	tt.Advance(160 * time.Millisecond)
	tt.Key(0, ui.KeyRight)
	tt.Advance(45 * time.Millisecond)
	nearSub := ui.Rect{X: subItem.X + subItem.W - 35, Y: subItem.Y, W: 32, H: 12}
	farSub := ui.Rect{X: subItem.X, Y: subItem.Y, W: 32, H: 12}
	if countColorNearPixels(tt.Image(), nearSub, surface, 6) < 50 ||
		countColorNearPixels(tt.Image(), farSub, surface, 6) != 0 {
		t.Fatal("the submenu did not expand from its flipped right corner")
	}

	tt.Key(0, ui.KeyLeft)
	tt.Advance(20 * time.Millisecond)
	tt.Frame()
	beforeReopen := cloneImage(tt.Image())
	if err := tt.Click("Show anime folder"); err == nil {
		t.Fatal("the exiting submenu retained its row's hit target")
	}
	tt.Key(0, ui.KeyRight)
	subArea := ui.Rect{X: subItem.X, Y: subItem.Y - 8, W: subItem.W, H: subItem.H}
	if diff := countDiffPixels(tt.Image(), beforeReopen, subArea, 14); diff != 0 {
		t.Fatalf("reversing the submenu changed %d pixels in the same frame", diff)
	}
	tt.SetSize(width-20, height)
	tt.Frame()
	resized := requireLayoutBound(t, tt, "Show anime folder", width-20, height)
	// The focused first row uses the highlight color. The second row shows the panel surface.
	unfocused := requireLayoutBound(t, tt, "Show downloads", width-20, height)
	if countColorNearPixels(tt.Image(), unfocused, surface, 6) < int(unfocused.W*unfocused.H)/2 {
		t.Fatalf("resizing did not immediately settle the submenu at its new bounds: before=%+v after=%+v", subItem, resized)
	}
	if tt.FramePending() {
		t.Fatal("resizing left the menu transition running")
	}
	if err := tt.Click("Show anime folder"); err != nil || acts != 1 || open {
		t.Fatalf("submenu action after resize: err=%v acts=%d open=%v", err, acts, open)
	}
	tt.Advance(20 * time.Millisecond)
	tt.Frame()
	reopenArea := ui.Rect{X: above.X - 20, Y: above.Y + 6, W: above.W, H: 6}
	beforeMainReopen := cloneImage(tt.Image())
	if countColorNearPixels(beforeMainReopen, reopenArea, surface, 6) < 50 {
		t.Fatal("fixture requires a visible region of the closing parent panel")
	}
	if err := tt.Click("More actions"); err != nil || !open {
		t.Fatalf("reopening the exiting main menu failed: err=%v open=%v", err, open)
	}
	if diff := countDiffPixels(tt.Image(), beforeMainReopen, reopenArea, 14); diff != 0 {
		t.Fatalf("reversing the main menu changed %d panel pixels in the same frame", diff)
	}
	trigger = requireLayoutBound(t, tt, "More actions", width-20, height)
	tt.ClickAt(trigger.X+trigger.W/2, trigger.Y+trigger.H/2)
	if open || !tt.Focused("More actions") {
		t.Fatal("clicking the open main menu trigger did not close the menu and return focus")
	}
}
