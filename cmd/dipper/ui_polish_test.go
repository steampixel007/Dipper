package main

import (
	"image/color"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/steampixel007/Dipper/internal/downloader"
	"github.com/steampixel007/Dipper/internal/source"
)

func TestUIBackfillStatusPillDoesNotStretchFullWidth(t *testing.T) {
	s := uiFixture(t, "detail")
	s.Editing, s.EditID = true, s.Subscriptions[0].ID
	s.Rule = cloneRule(s.Subscriptions[0].Rule)
	s.beginBackfill()

	tt := newTestUIWith(t, s.view, 1320, 860, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	pill := requireLayoutBound(t, tt, "下载已有资源", 1320, 860)
	if pill.W > 260 {
		t.Fatalf("backfill status pill stretched across the header: %+v", pill)
	}
}

func TestUISidebarSelectsReturnDestinationOnDetailPage(t *testing.T) {
	cases := []struct {
		name          string
		detailReturn  string
		viewResources bool
		wantSelected  string
	}{
		{"browse", "", false, "浏览番剧"},
		{"browse_detail", browseDetailReturn, true, "浏览番剧"},
		{"following", "following", true, "我的追番"},
		{"downloads", "downloads", true, "下载"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := uiFixture(t, "detail")
			s.DetailReturn = tc.detailReturn
			s.ViewResources = tc.viewResources
			tt := newTestUIWith(t, s.view, 1040, 720, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
			item, ok := tt.AccessByRole(ui.RoleTreeItem, tc.wantSelected)
			if !ok || !item.Selected {
				t.Fatalf("sidebar did not select %q for detailReturn=%q viewResources=%v: %+v", tc.wantSelected, tc.detailReturn, tc.viewResources, item)
			}
		})
	}
}

func TestUIDownloadGroupTitleClickCollapsesAndExpands(t *testing.T) {
	s := uiFixture(t, "downloads")
	tt := newTestUIWith(t, s.view, 1320, 860, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})

	uiRequireText(t, tt, "分享率 0.36")
	uiClick(t, tt, "收起 星海旅记")
	if tt.HasText("分享率 0.36") || !s.CollapsedDownloads["render-1"] {
		t.Fatalf("clicking group title did not collapse group: collapsed=%v", s.CollapsedDownloads)
	}
	uiClick(t, tt, "展开 星海旅记")
	uiRequireText(t, tt, "分享率 0.36")
	if s.CollapsedDownloads["render-1"] {
		t.Fatal("clicking collapsed group title did not expand group")
	}
}

func TestUIBrowseSplitToolbarStaysSingleRow(t *testing.T) {
	s := uiFixture(t, "browse")
	s.cacheDetail(s.Catalog[0].ID, "", source.Detail{
		Anime: source.Anime{ID: s.Catalog[0].ID, Title: s.Catalog[0].Title, Summary: s.Catalog[0].Summary},
		Groups: []source.Group{
			{ID: s.GroupIDs[0], Name: s.Groups[0], Count: 3},
			{ID: s.GroupIDs[1], Name: s.Groups[1], Count: 2},
		},
	})
	s.openBrowseDetail(s.Catalog[0])

	tt := newTestUIWith(t, s.view, 1320, 860, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	search := requireLayoutBound(t, tt, "搜索番剧", 1320, 860)
	season := requireLayoutBound(t, tt, "春季", 1320, 860)
	if delta := (search.Y + search.H/2) - (season.Y + season.H/2); delta > 8 || delta < -8 {
		t.Fatalf("opening browse detail wrapped the search bar: search=%+v season=%+v", search, season)
	}
}

func TestUIBrowseDetailGroupChipOpensSelectedGroup(t *testing.T) {
	s := uiFixture(t, "browse")
	s.Subscriptions = nil
	s.cacheDetail(s.Catalog[0].ID, "", source.Detail{
		Anime: source.Anime{ID: s.Catalog[0].ID, Title: s.Catalog[0].Title, Summary: s.Catalog[0].Summary},
		Groups: []source.Group{
			{ID: s.GroupIDs[0], Name: s.Groups[0], Count: 1, Preview: []source.Resource{{ID: "r1", Title: "[甲] 星海旅记 - 01 [1080p].mkv"}}},
			{ID: s.GroupIDs[1], Name: s.Groups[1], Count: 1, Preview: []source.Resource{{ID: "r2", Title: "[乙] 星海旅记 - 01 [1080p].mkv"}}},
		},
	})
	s.openBrowseDetail(s.Catalog[0])

	tt := newTestUIWith(t, s.view, 1320, 860, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	uiClick(t, tt, "选择字幕组 "+s.Groups[1])
	if s.Page != "detail" || s.Group != 1 || s.GroupIDs[s.Group] != s.GroupIDs[1] {
		t.Fatalf("clicking group chip did not open selected group: page=%q group=%d ids=%v", s.Page, s.Group, s.GroupIDs)
	}
}

func TestUIDownloadsDeduplicatesSharedFolderAndPolicyLinksToSettings(t *testing.T) {
	s := uiFixture(t, "downloads")
	tt := newTestUIWith(t, s.view, 1320, 860, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})

	folderLabel := "保存位置：" + s.Downloads[0].Folder
	occurrences := 0
	for _, text := range tt.Texts() {
		if text == folderLabel {
			occurrences++
		}
	}
	if occurrences != 1 {
		t.Fatalf("shared folder appeared %d times, want 1 in group summary", occurrences)
	}

	policy := "全局上传上限 " + s.Upload + "；完成后" + s.seedStopRule() + "。"
	uiClick(t, tt, policy)
	if s.Page != "settings" {
		t.Fatalf("clicking policy footer opened %q, want settings", s.Page)
	}
	requireLayoutBound(t, tt, "上传与分享", 1320, 860)
	requireLayoutBound(t, tt, "全局上传上限", 1320, 860)
}

func TestUIFilesDialogCopyShowsFeedbackAndShortcutsNavigate(t *testing.T) {
	s := uiFixture(t, "downloads")
	var copied string
	s.CopyText = func(v string) { copied = v }
	s.FilesOpen = true
	s.FilesID = s.Downloads[2].ID
	s.Files = []downloader.DownloadedFile{{Path: `C:\Downloads\Dipper\星海旅记\ep02.mkv`, Size: 236_000_000}}

	tt := newTestUIWith(t, s.view, 1320, 860, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	uiClick(t, tt, "复制路径 "+s.Files[0].Path)
	if copied != s.Files[0].Path {
		t.Fatalf("copied path = %q, want %q", copied, s.Files[0].Path)
	}
	uiRequireText(t, tt, "已复制")
	tt.Advance(1600 * time.Millisecond)
	if tt.HasText("已复制") {
		t.Fatal("copy confirmation did not clear after timeout")
	}

	// Shortcuts: Ctrl+F focuses active search field, Alt+Left returns from library.
	s.FilesOpen = false
	s.Page = "browse"
	tt.Frame()
	tt.Key(ui.Ctrl, ui.KeyF)
	tt.Frame()
	if !tt.Focused("搜索番剧") {
		t.Fatal("Ctrl+F did not focus browse search field")
	}

	s.openLibrary(s.Subscriptions[0].ID)
	tt.Frame()
	tt.Key(ui.Alt, ui.KeyLeft)
	tt.Frame()
	if s.Page != "following" {
		t.Fatalf("Alt+Left from library went to %q, want following", s.Page)
	}
}

func TestUITopbarOmitsDuplicateHelpAndTitleScalesAboveSection(t *testing.T) {
	if textTitle <= textSection {
		t.Fatalf("textTitle (%v) should scale above textSection (%v)", textTitle, textSection)
	}
	s := uiFixture(t, "browse")
	tt := newTestUIWith(t, s.view, 1320, 860, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	if _, found := tt.Find("打开追番指南"); found {
		t.Fatal("topbar still renders duplicate help button")
	}
	if _, found := tt.Find("追番小指南"); !found {
		t.Fatal("sidebar help entry is missing")
	}
	// Verify current-season hiding when already on current season with no filters.
	s.setCurrentSeason()
	s.Day = -1
	s.Search = ""
	tt.Frame()
	if tt.HasText("回到当季") {
		t.Fatalf("current-season button still rendered while already viewing current season: %s", strings.Join(tt.Texts(), ", "))
	}
}

func TestUISidebarFocusedSelectionKeepsHighTextContrast(t *testing.T) {
	for _, appearance := range []string{appearanceLight, appearanceDark} {
		t.Run(appearance, func(t *testing.T) {
			s := uiFixture(t, "browse")
			s.Appearance = appearance
			tt := newTestUIWith(t, s.view, 1040, 720, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})

			// Clicking a sidebar item gives the sidebar focus (chosen && focused).
			uiClick(t, tt, "下载")
			if s.Page != "downloads" {
				t.Fatalf("clicking downloads opened %q", s.Page)
			}
			item, ok := tt.AccessByRole(ui.RoleTreeItem, "下载")
			if !ok || !item.Selected {
				t.Fatalf("downloads sidebar item not selected: %+v", item)
			}
			pal := lightPalette
			if appearance == appearanceDark {
				pal = darkPalette
			}
			frame := tt.Image()
			bgSample := color.NRGBAModel.Convert(frame.At(int(item.Bounds.X+item.Bounds.W*0.75), int(item.Bounds.Y+item.Bounds.H/2))).(color.NRGBA)
			wantBg := color.NRGBA{R: pal.accentWash.R, G: pal.accentWash.G, B: pal.accentWash.B, A: 255}
			if bgSample != wantBg {
				t.Fatalf("%s focused sidebar item fill=%v, want accentWash %v", appearance, bgSample, wantBg)
			}
			labelRect := ui.Rect{X: item.Bounds.X + 8, Y: item.Bounds.Y + 4, W: item.Bounds.W * 0.65, H: item.Bounds.H - 8}
			if inkPixels := countNonBackgroundPixels(frame, labelRect, pal.accentWash); inkPixels < 40 {
				t.Fatalf("%s focused sidebar item label/icon has too few readable pixels (%d) on fill %v", appearance, inkPixels, bgSample)
			}
		})
	}
}

func TestUIBrowseDetailSurfaceStaysUniformAcrossThemes(t *testing.T) {
	if lightPalette.dialogSurface != lightPalette.canvas {
		t.Fatalf("light dialogSurface=%v differs from canvas=%v", lightPalette.dialogSurface, lightPalette.canvas)
	}
	for _, appearance := range []string{appearanceLight, appearanceDark} {
		t.Run(appearance, func(t *testing.T) {
			s := uiFixture(t, "browse")
			s.Appearance = appearance
			s.openBrowseDetail(s.Catalog[0])
			tt := newTestUIWith(t, s.view, 1040, 720, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})

			closeBtn := requireLayoutBound(t, tt, "关闭番剧详情", 1040, 720)
			pal := lightPalette
			if appearance == appearanceDark {
				pal = darkPalette
			}
			frame := tt.Image()
			// Sample the dialog header area beside the close button: must match
			// uniform pal.dialogSurface instead of a blurred cover tint band or stark white.
			sample := color.NRGBAModel.Convert(frame.At(int(closeBtn.X-120), int(closeBtn.Y+closeBtn.H/2))).(color.NRGBA)
			want := color.NRGBA{R: pal.dialogSurface.R, G: pal.dialogSurface.G, B: pal.dialogSurface.B, A: 255}
			if sample != want {
				t.Fatalf("%s browse detail top surface=%v, want uniform pal.dialogSurface %v", appearance, sample, want)
			}
		})
	}
}

func TestUIViewResourcesBreadcrumbSingleColumnAndLibraryPrimaryCTA(t *testing.T) {
	// 1. In Browse Detail for a followed anime, 进入剧集库 is primary and 查看资源 is secondary.
	s := uiFixture(t, "browse")
	s.cacheDetail(s.Catalog[0].ID, "", source.Detail{
		Anime: source.Anime{ID: s.Catalog[0].ID, Title: s.Catalog[0].Title, Summary: s.Catalog[0].Summary},
		Groups: []source.Group{
			{
				ID: s.GroupIDs[0], Name: s.Groups[0], Count: 1,
				Preview: []source.Resource{{ID: "r1", Title: "[回归测试组甲] 星海旅记 - 01 [1080p][HEVC].mkv", Size: 486_000_000}},
			},
		},
	})
	s.openBrowseDetail(s.Catalog[0])
	tt := newTestUIWith(t, s.view, 1320, 860, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	libBounds := requireLayoutBound(t, tt, "进入剧集库", 1320, 860)
	resBounds := requireLayoutBound(t, tt, "查看资源", 1320, 860)
	frame := tt.Image()
	libFill := color.NRGBAModel.Convert(frame.At(int(libBounds.X-12), int(libBounds.Y+libBounds.H/2))).(color.NRGBA)
	wantPrimary := color.NRGBA{R: lightPalette.accent.R, G: lightPalette.accent.G, B: lightPalette.accent.B, A: 255}
	if libFill != wantPrimary {
		t.Fatalf("进入剧集库 fill=%v, want primary accent %v", libFill, wantPrimary)
	}
	resFill := color.NRGBAModel.Convert(frame.At(int(resBounds.X-12), int(resBounds.Y+resBounds.H/2))).(color.NRGBA)
	wantSecondary := color.NRGBA{R: lightPalette.surface.R, G: lightPalette.surface.G, B: lightPalette.surface.B, A: 255}
	if resFill != wantSecondary {
		t.Fatalf("查看资源 fill=%v, want secondary surface %v", resFill, wantSecondary)
	}

	// 2. Clicking 查看资源 from Browse Detail uses 浏览番剧 / 查看资源 breadcrumb and
	// collapses the temporary keyword rule editor by default.
	uiClick(t, tt, "查看资源")
	uiRequireText(t, tt, "浏览番剧 / 查看资源", "返回番剧详情", "已追番资源")
	if tt.HasText("标题关键词") {
		t.Fatal("view resources still renders the full keyword rule editor expanded by default")
	}
	uiClick(t, tt, "▸ 临时筛选条件")
	uiRequireText(t, tt, "标题关键词", "重置全部条件")

	// 3. Entering from Downloads shows 下载 / 查看资源.
	s.DetailReturn = "downloads"
	tt.Frame()
	uiRequireText(t, tt, "下载 / 查看资源", "返回下载")
}

func TestUISidebarSelectionPillGlidesAcrossItems(t *testing.T) {
	s := uiFixture(t, "browse")
	s.Appearance = appearanceDark
	s.ReduceEffects = false
	tt := newTestUI(t, s.view, 1040, 720)
	tt.Advance(200 * time.Millisecond)

	following, ok := tt.AccessByRole(ui.RoleTreeItem, "我的追番")
	if !ok {
		t.Fatal("missing following sidebar item")
	}
	downloads, ok := tt.AccessByRole(ui.RoleTreeItem, "下载")
	if !ok {
		t.Fatal("missing downloads sidebar item")
	}

	// Click "下载" without fast-forwarding so we can inspect mid-flight spring frames.
	if err := tt.Click("下载"); err != nil {
		t.Fatalf("click downloads: %v", err)
	}
	// Sample mid-flight frames: the gliding pill must pass through the middle item ("我的追番")
	// before settling on "下载".
	wantWash := color.NRGBA{R: darkPalette.accentWash.R, G: darkPalette.accentWash.G, B: darkPalette.accentWash.B, A: 255}
	sawMidFlight := false
	for step := 0; step < 12; step++ {
		tt.Advance(16 * time.Millisecond)
		frame := tt.Image()
		midPx := color.NRGBAModel.Convert(frame.At(int(following.Bounds.X+following.Bounds.W*0.75), int(following.Bounds.Y+following.Bounds.H/2))).(color.NRGBA)
		if midPx == wantWash {
			sawMidFlight = true
			break
		}
	}
	if !sawMidFlight {
		t.Fatal("sidebar selection pill jumped directly without gliding across intermediate items")
	}
	tt.Advance(400 * time.Millisecond)
	settled := color.NRGBAModel.Convert(tt.Image().At(int(downloads.Bounds.X+downloads.Bounds.W*0.75), int(downloads.Bounds.Y+downloads.Bounds.H/2))).(color.NRGBA)
	if settled != wantWash {
		t.Fatalf("settled downloads pill fill=%v, want accentWash %v", settled, wantWash)
	}
}

func TestUIPlatformShortcutsAndKeyShortcutsMetadata(t *testing.T) {
	t.Run("darwin", func(t *testing.T) {
		s := uiFixture(t, "browse")
		s.Platform = "darwin"
		tt := newTestUIWith(t, s.view, 1320, 860, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})

		if !tt.HasText("⌘K") || tt.HasText("Ctrl+K") {
			t.Fatalf("darwin sidebar search badge texts=%q, want ⌘K without Ctrl+K", tt.Texts())
		}
		searchBtn, ok := tt.AccessByRole(ui.RoleButton, "全站搜索")
		if !ok {
			t.Fatal("missing 全站搜索 button")
		}
		if !strings.Contains(searchBtn.Description, "(⌘K)") {
			t.Fatalf("darwin 全站搜索 description = %q, want (⌘K)", searchBtn.Description)
		}
		if want := ui.ShortcutText(ui.Super, ui.KeyK); searchBtn.KeyShortcuts != want {
			t.Fatalf("darwin 全站搜索 KeyShortcuts = %q, want %q", searchBtn.KeyShortcuts, want)
		}

		// Ctrl+K must not trigger global search on darwin; Cmd (Super)+K opens and closes it.
		tt.Key(ui.Ctrl, ui.KeyK)
		if s.GlobalSearchOpen {
			t.Fatal("Ctrl+K opened global search when Platform=darwin")
		}
		tt.Key(ui.Super, ui.KeyK)
		if !s.GlobalSearchOpen {
			t.Fatal("⌘K (Super+K) did not open global search on darwin")
		}
		tt.Key(ui.Super, ui.KeyK)
		if s.GlobalSearchOpen {
			t.Fatal("⌘K (Super+K) did not dismiss global search on darwin")
		}

		// ⌘F focuses the page search field.
		tt.Key(ui.Super, ui.KeyF)
		tt.Frame()
		if !tt.Focused("搜索番剧") {
			t.Fatal("⌘F (Super+F) did not focus browse search field on darwin")
		}

		// Detail filter undo/redo uses ⌘Z and ⇧⌘Z (never Ctrl+Y), with KeyShortcuts metadata.
		s.Page = "detail"
		s.VersionSetup = false
		s.setWord("1080p", wordWant)
		tt.Frame()
		undoBtn, ok := tt.AccessByRole(ui.RoleButton, "撤销上一步")
		if !ok {
			t.Fatal("missing 撤销上一步 button after rule edit")
		}
		if !strings.Contains(undoBtn.Description, "(⌘Z)") {
			t.Fatalf("darwin undo description = %q, want (⌘Z)", undoBtn.Description)
		}
		if want := ui.ShortcutText(ui.Super, ui.KeyZ); undoBtn.KeyShortcuts != want {
			t.Fatalf("darwin undo KeyShortcuts = %q, want %q", undoBtn.KeyShortcuts, want)
		}
		tt.Key(ui.Super, ui.KeyZ)
		tt.Frame()
		if len(s.Rule.All) != 0 || len(s.RedoFilters) != 1 {
			t.Fatalf("⌘Z did not undo filter on darwin: rule=%+v redo=%d", s.Rule, len(s.RedoFilters))
		}
		redoBtn, ok := tt.AccessByRole(ui.RoleButton, "重做筛选")
		if !ok {
			t.Fatal("missing 重做筛选 button after undo")
		}
		if !strings.Contains(redoBtn.Description, "(⇧⌘Z)") {
			t.Fatalf("darwin redo description = %q, want (⇧⌘Z)", redoBtn.Description)
		}
		if want := ui.ShortcutText(ui.Super|ui.Shift, ui.KeyZ); redoBtn.KeyShortcuts != want {
			t.Fatalf("darwin redo KeyShortcuts = %q, want %q", redoBtn.KeyShortcuts, want)
		}
		tt.Key(ui.Ctrl, ui.KeyY)
		tt.Frame()
		if len(s.Rule.All) != 0 {
			t.Fatal("Ctrl+Y unexpectedly redid filter on darwin")
		}
		tt.Key(ui.Super|ui.Shift, ui.KeyZ)
		tt.Frame()
		if len(s.Rule.All) != 1 {
			t.Fatalf("⇧⌘Z did not redo filter on darwin: rule=%+v", s.Rule)
		}

		// Back navigation on darwin uses ⌘[ (and not Alt+Left), and advertises KeyShortcuts.
		backDetail, ok := tt.AccessByRole(ui.RoleButton, "返回番剧列表")
		if !ok {
			t.Fatal("missing 返回番剧列表 button")
		}
		if want := ui.ShortcutText(ui.Super, ui.KeyBracketLeft); backDetail.KeyShortcuts != want {
			t.Fatalf("darwin detail back KeyShortcuts = %q, want %q", backDetail.KeyShortcuts, want)
		}
		// Move focus away from any text input before testing back shortcuts.
		backDetail.Bounds.X += 1
		tt.Key(ui.Alt, ui.KeyLeft)
		tt.Frame()
		if s.Page != "detail" {
			t.Fatalf("Alt+Left unexpectedly left detail on darwin: page=%q", s.Page)
		}
		tt.Key(ui.Super, ui.KeyBracketLeft)
		tt.Frame()
		if s.Page != "browse" {
			t.Fatalf("⌘[ from detail went to %q, want browse", s.Page)
		}

		s.openLibrary(s.Subscriptions[0].ID)
		tt.Frame()
		backLib, ok := tt.AccessByRole(ui.RoleButton, "返回我的追番")
		if !ok {
			t.Fatal("missing 返回我的追番 button")
		}
		wantLibKeys := ui.ShortcutText(ui.Super, ui.KeyBracketLeft) + " " + ui.ShortcutText(0, ui.KeyEscape)
		if backLib.KeyShortcuts != wantLibKeys {
			t.Fatalf("darwin library back KeyShortcuts = %q, want %q", backLib.KeyShortcuts, wantLibKeys)
		}
		tt.Key(ui.Super, ui.KeyBracketLeft)
		tt.Frame()
		if s.Page != "following" {
			t.Fatalf("⌘[ from library went to %q, want following", s.Page)
		}

		s.Page = "downloads"
		s.DownloadHistory = true
		tt.Frame()
		backHist, ok := tt.AccessByRole(ui.RoleButton, "返回当前下载")
		if !ok || backHist.KeyShortcuts != wantLibKeys {
			t.Fatalf("darwin history back = %+v, want KeyShortcuts=%q", backHist, wantLibKeys)
		}
		tt.Key(ui.Super, ui.KeyBracketLeft)
		tt.Frame()
		if s.DownloadHistory {
			t.Fatal("⌘[ did not leave download history on darwin")
		}
	})

	t.Run("windows", func(t *testing.T) {
		s := uiFixture(t, "detail")
		s.Platform = "windows"
		s.VersionSetup = false
		s.setWord("1080p", wordWant)
		tt := newTestUIWith(t, s.view, 1320, 860, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})

		searchBtn, ok := tt.AccessByRole(ui.RoleButton, "全站搜索")
		if !ok || searchBtn.KeyShortcuts != ui.ShortcutText(ui.Ctrl, ui.KeyK) {
			t.Fatalf("windows 全站搜索 = %+v, want KeyShortcuts=%q", searchBtn, ui.ShortcutText(ui.Ctrl, ui.KeyK))
		}
		undoBtn, ok := tt.AccessByRole(ui.RoleButton, "撤销上一步")
		if !ok || undoBtn.KeyShortcuts != ui.ShortcutText(ui.Ctrl, ui.KeyZ) {
			t.Fatalf("windows undo = %+v, want KeyShortcuts=%q", undoBtn, ui.ShortcutText(ui.Ctrl, ui.KeyZ))
		}
		tt.Key(ui.Ctrl, ui.KeyZ)
		tt.Frame()
		redoBtn, ok := tt.AccessByRole(ui.RoleButton, "重做筛选")
		wantRedo := ui.ShortcutText(ui.Ctrl, ui.KeyY) + " " + ui.ShortcutText(ui.Ctrl|ui.Shift, ui.KeyZ)
		if !ok || redoBtn.KeyShortcuts != wantRedo {
			t.Fatalf("windows redo = %+v, want KeyShortcuts=%q", redoBtn, wantRedo)
		}
		backBtn, ok := tt.AccessByRole(ui.RoleButton, "返回番剧列表")
		if !ok || backBtn.KeyShortcuts != ui.ShortcutText(ui.Alt, ui.KeyLeft) {
			t.Fatalf("windows detail back = %+v, want KeyShortcuts=%q", backBtn, ui.ShortcutText(ui.Alt, ui.KeyLeft))
		}
	})
}

func TestUIPrimaryControlsAndIconButtonsMeet44DIPMinimumHitTarget(t *testing.T) {
	requireMinSize := func(t *testing.T, tt *ui.Tester, role ui.Role, name string, minW, minH float32) {
		t.Helper()
		info, ok := tt.AccessByRole(role, name)
		if !ok {
			t.Fatalf("missing control role=%v name=%q", role, name)
		}
		if info.Bounds.W < minW || info.Bounds.H < minH {
			t.Errorf("control %q bounds = %.1f×%.1f, want at least %.0f×%.0f", name, info.Bounds.W, info.Bounds.H, minW, minH)
		}
	}

	// Browse + split detail drawer at minimum split width (1208) and standard width (1320).
	for _, width := range []int{1208, 1320} {
		s := uiFixture(t, "browse")
		s.cacheDetail(s.Catalog[0].ID, "", source.Detail{
			Anime:  source.Anime{ID: s.Catalog[0].ID, Title: s.Catalog[0].Title, Summary: s.Catalog[0].Summary},
			Groups: []source.Group{{ID: s.GroupIDs[0], Name: s.Groups[0], Count: 3}},
		})
		s.openBrowseDetail(s.Catalog[0])
		tt := newTestUIWith(t, s.view, width, 860, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})

		requireMinSize(t, tt, ui.RoleButton, "全站搜索", 44, 44)
		requireMinSize(t, tt, ui.RoleButton, "追番小指南", 44, 44)
		requireMinSize(t, tt, ui.RoleButton, "上一季", 44, 44)
		requireMinSize(t, tt, ui.RoleButton, "下一季", 44, 44)
		requireMinSize(t, tt, ui.RoleButton, "关闭番剧详情", 44, 44)

		search := requireLayoutBound(t, tt, "搜索番剧", float32(width), 860)
		season := requireLayoutBound(t, tt, "春季", float32(width), 860)
		if delta := (search.Y + search.H/2) - (season.Y + season.H/2); delta > 8 || delta < -8 {
			t.Errorf("width=%d split browse toolbar wrapped after 44×44 icon buttons: search=%+v season=%+v", width, search, season)
		}
	}

	// Detail (both focused version setup and classic resource header).
	for _, versionSetup := range []bool{true, false} {
		s := uiFixture(t, "detail")
		s.VersionSetup = versionSetup
		tt := newTestUIWith(t, s.view, 1320, 860, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
		requireMinSize(t, tt, ui.RoleButton, "返回番剧列表", 44, 44)
	}

	// Episode library hero + row actions (completed, paused, failed).
	episodes := uiFixture(t, "episodes")
	episodes.LibraryID = episodes.Subscriptions[0].ID
	episodes.Downloads[0].Paused = true
	episodes.Downloads[1].Failed = true
	episodes.Downloads[1].Error = "连接中断"
	ett := newTestUIWith(t, episodes.view, 1320, 860, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	requireMinSize(t, ett, ui.RoleButton, "返回我的追番", 44, 44)
	requireMinSize(t, ett, ui.RoleButton, "打开文件夹", 44, 44)
	requireMinSize(t, ett, ui.RoleButton, "更多操作", 44, 44)
	requireMinSize(t, ett, ui.RoleButton, "继续 "+episodes.Downloads[0].ID, 44, 44)
	requireMinSize(t, ett, ui.RoleButton, "重试 "+episodes.Downloads[1].ID, 44, 44)
	requireMinSize(t, ett, ui.RoleMenuButton, "剧集操作 "+episodes.Downloads[2].ID, 44, 44)
	requireMinSize(t, ett, ui.RoleButton, "播放 "+episodes.Downloads[2].ID, 44, 44)

	// Downloads group overflow trigger + modal close icon buttons.
	dl := uiFixture(t, "downloads")
	dtt := newTestUIWith(t, dl.view, 1320, 860, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	requireMinSize(t, dtt, ui.RoleMenuButton, "下载分组操作 星海旅记", 44, 44)

	dl.GlobalSearchOpen = true
	dtt.Frame()
	requireMinSize(t, dtt, ui.RoleButton, "关闭全站搜索", 44, 44)
	dl.GlobalSearchOpen = false

	dl.FilesOpen = true
	dl.FilesID = dl.Downloads[2].ID
	dtt.Frame()
	requireMinSize(t, dtt, ui.RoleButton, "关闭文件列表", 44, 44)
	dl.FilesOpen = false

	dl.Help = true
	dtt.Frame()
	requireMinSize(t, dtt, ui.RoleButton, "关闭指南", 44, 44)
}
