package main

import (
	"testing"
)

func TestUIPreviewEmptyFilterOffersClear(t *testing.T) {
	s := uiFixture(t, "detail")
	s.ViewResources, s.Backfill = true, true
	tt := newTestUI(t, s.view, 1320, 860)

	if _, ok := tt.Find("没有符合筛选的资源"); ok {
		t.Fatal("an unfiltered preview must not show the empty state")
	}

	uiClick(t, tt, "只看已有任务")
	s.EpisodeFilter = "03"
	tt.Frame()
	uiRequireText(t, tt, "没有符合筛选的资源")

	uiClick(t, tt, "清除筛选")
	if s.OnlyDownloaded || s.OnlyMatches || s.OnlyNew || s.EpisodeFilter != "" {
		t.Fatalf("clearing must reset the view filters: onlyDownloaded=%v onlyMatches=%v onlyNew=%v episode=%q", s.OnlyDownloaded, s.OnlyMatches, s.OnlyNew, s.EpisodeFilter)
	}
	uiRequireText(t, tt, "[回归测试组甲] 星海旅记 - 01")
}
