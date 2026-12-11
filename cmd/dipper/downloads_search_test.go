package main

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestUIDownloadsSearchFiltersGroups(t *testing.T) {
	s := uiFixture(t, "downloads")
	first, second := s.Downloads[0], s.Downloads[2]
	second.AnimeID = "render-2"
	second.Title = "[回归测试组乙] 雨后的星期天 - 01 [1080p][简日内嵌][HEVC].mkv"
	second.Folder = filepath.Join(s.Root, "雨后的星期天")
	second.ID = "render-download-3b"
	s.Downloads = []Download{first, second}
	tt := ui.NewTester(s.view, 1320, 860)
	uiRequireText(t, tt, "星海旅记", "雨后的星期天")

	uiClick(t, tt, "搜索下载")
	tt.Type("星期天")
	tt.Frame()
	if tt.HasText("星海旅记") {
		t.Fatalf("search must hide the non-matching anime group; texts=%q", tt.Texts())
	}
	uiRequireText(t, tt, "雨后的星期天")

	uiClick(t, tt, "搜索下载")
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("不存在的番剧名")
	tt.Frame()
	if s.DownloadSearch != "不存在的番剧名" {
		t.Fatalf("search replacement = %q, want %q", s.DownloadSearch, "不存在的番剧名")
	}
	uiRequireText(t, tt, "没有匹配的下载")

	// The release title also matches the search.
	uiClick(t, tt, "搜索下载")
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("回归测试组乙")
	tt.Frame()
	if s.DownloadSearch != "回归测试组乙" {
		t.Fatalf("release-title search = %q, want %q", s.DownloadSearch, "回归测试组乙")
	}
	if tt.HasText("星海旅记") {
		t.Fatalf("release-title search must hide the non-matching anime group; texts=%q", tt.Texts())
	}
	uiRequireText(t, tt, "雨后的星期天")

	uiClick(t, tt, "清空搜索")
	tt.Frame()
	uiRequireText(t, tt, "星海旅记", "雨后的星期天")
}

func TestUIDownloadSearchKeepsContentVisibleDuringReplacement(t *testing.T) {
	s := layoutFixture(t, "downloads")
	s.ReduceEffects = false
	s.Downloads = s.Downloads[:1]
	const noMatch = "没有这个任务"
	s.DownloadSearch = noMatch
	tt := ui.NewTester(s.view, 1320, 860)
	tt.Advance(400 * time.Millisecond)
	emptyTitle := requireLayoutBound(t, tt, "没有匹配的下载", 1320, 860)
	empty := cloneImage(tt.Image())
	uiClick(t, tt, "搜索下载")
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type(s.Catalog[0].Title)
	if s.DownloadSearch != s.Catalog[0].Title {
		t.Fatalf("search query = %q, want %q", s.DownloadSearch, s.Catalog[0].Title)
	}

	title := requireLayoutBound(t, tt, "收起 "+s.Catalog[0].Title, 1320, 860)
	// Sample after the early fade and before the 220 ms transition reaches halfway.
	tt.Advance(90 * time.Millisecond)
	if diff := countDiffPixels(empty, tt.Image(), title, 12); diff > 20 {
		t.Fatalf("matching title showed before halfway: %d changed pixels", diff)
	}
	if pixels := countNonBackgroundPixels(tt.Image(), emptyTitle, lightPalette.canvas); pixels < 80 {
		t.Fatalf("search list went blank before results appeared: only %d outgoing title pixels remain", pixels)
	}
	tt.Advance(300 * time.Millisecond)
	settled := cloneImage(tt.Image())
	if diff := countDiffPixels(empty, settled, title, 18); diff < 80 {
		t.Fatalf("matching title did not arrive: %d changed pixels", diff)
	}

	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type(noMatch)
	tt.Advance(90 * time.Millisecond)
	if pixels := countNonBackgroundPixels(tt.Image(), title, lightPalette.canvas); pixels < 80 {
		t.Fatalf("search list went blank before the empty state appeared: only %d outgoing title pixels remain", pixels)
	}
	tt.Advance(60 * time.Millisecond)
	if pixels := countNonBackgroundPixels(tt.Image(), emptyTitle, lightPalette.canvas); pixels < 80 {
		t.Fatalf("the empty state did not start appearing during the handoff: only %d title pixels", pixels)
	}
	beforeReverse := cloneImage(tt.Image())
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type(s.Catalog[0].Title)
	if diff := countDiffPixels(beforeReverse, tt.Image(), title, 12); diff > 20 {
		t.Fatalf("reversing a search jumped away from its last painted title: %d changed pixels", diff)
	}
	tt.Advance(17 * time.Millisecond)
	if diff := countDiffPixels(beforeReverse, tt.Image(), title, 60); diff > 120 {
		t.Fatalf("the outgoing and incoming layers swapped after the first reversal frame: %d changed pixels", diff)
	}
	tt.Advance(300 * time.Millisecond)
	if diff := countDiffPixels(settled, tt.Image(), title, 12); diff > 20 {
		t.Fatalf("reversed search did not settle back to the same result: %d changed pixels", diff)
	}
	if !tt.Focused("搜索下载") {
		t.Fatal("search lost keyboard focus during the result reveal")
	}
}
