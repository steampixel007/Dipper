package main

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func menuItemFocused(tt *ui.Tester, label string) bool {
	item, ok := tt.AccessByRole(ui.RoleMenuItem, label)
	return ok && item.Focused
}

func TestLibraryMenuFlattenedActionsAndKeyboard(t *testing.T) {
	s := uiFixture(t, "episodes")
	s.LibraryID = s.Subscriptions[0].ID
	s.ReduceEffects = true
	openedFolder := ""
	s.OpenFolder = func(path string) { openedFolder = path }
	tt := newTestUIWith(t, s.view, 1320, 860, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})

	uiClick(t, tt, "更多操作")
	if !s.LibraryMenuOpen {
		t.Fatal("clicking library menu trigger did not open menu")
	}
	if _, ok := tt.Find("文件与记录"); ok {
		t.Fatal("flattened library menu must not render cascading submenu trigger 文件与记录")
	}
	if _, ok := tt.Find("查看下载记录"); ok {
		t.Fatal("flattened library menu must not expose cross-anime 查看下载记录")
	}
	requireLayoutBound(t, tt, "打开番剧文件夹", 1320, 860)
	requireLayoutBound(t, tt, "查看下载任务", 1320, 860)

	// Activate 打开番剧文件夹 directly from the top-level menu.
	uiClick(t, tt, "打开番剧文件夹")
	if openedFolder != s.Subscriptions[0].Folder {
		t.Fatalf("clicking folder item opened %q, want %q", openedFolder, s.Subscriptions[0].Folder)
	}
	if s.LibraryMenuOpen {
		t.Fatal("activating a menu item left the menu open")
	}
	if _, ok := tt.Find("打开文件夹"); ok {
		t.Fatal("the episode library header duplicates the folder action in the menu")
	}
	if !tt.Focused("更多操作") {
		t.Fatal("activating the folder action did not restore trigger focus")
	}

	// Reopen via keyboard Space and step directly to 查看下载任务 without a submenu.
	tt.Key(0, ui.KeySpace)
	if !s.LibraryMenuOpen {
		t.Fatal("Space on trigger did not reopen menu")
	}
	for i := 0; i < 8 && !menuItemFocused(tt, "查看下载任务"); i++ {
		tt.Key(0, ui.KeyDown)
	}
	if !menuItemFocused(tt, "查看下载任务") {
		t.Fatal("keyboard Down navigation did not reach 查看下载任务")
	}
	tt.Key(0, ui.KeyEscape)
	if s.LibraryMenuOpen || !tt.Focused("更多操作") {
		t.Fatal("Escape did not close the menu and restore trigger focus")
	}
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
				if !menuItemFocused(tt, "取消追番") {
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
				tt.Key(0, ui.KeyUp)
				if !menuItemFocused(tt, "查看下载任务") {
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
