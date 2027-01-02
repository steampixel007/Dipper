package main

import (
	"testing"
)

func TestUIResourceRowOpensDownloadFolder(t *testing.T) {
	s := uiFixture(t, "detail")
	s.ViewResources, s.Backfill = true, true
	var opened []string
	s.OpenFolder = func(folder string) { opened = append(opened, folder) }
	tt := newTestUI(t, s.view, 1320, 860)
	if _, ok := tt.Find("打开文件夹 render-resource-3"); !ok {
		t.Fatalf("a completed resource row must offer 打开文件夹; texts=%q", tt.Texts())
	}
	// Scroll the target row into the viewport before clicking.
	s.EpisodeFilter = "02"
	tt.Frame()
	uiScrollTo(t, tt, "打开文件夹 render-resource-3")
	uiClick(t, tt, "打开文件夹 render-resource-3")
	if len(opened) != 1 || opened[0] != s.Downloads[2].Folder {
		t.Fatalf("opened %q, want the task folder %q", opened, s.Downloads[2].Folder)
	}

	if _, ok := tt.Find("打开文件夹 render-resource-1"); ok {
		t.Fatal("an in-flight resource row must not offer 打开文件夹")
	}
}
