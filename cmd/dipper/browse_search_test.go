package main

import (
	"fmt"
	"testing"
)

func TestUIBrowseSearchClearsAndResetsScroll(t *testing.T) {
	s := uiFixture(t, "browse")
	for i := 2; i <= 14; i++ {
		s.Catalog = append(s.Catalog, Anime{ID: fmt.Sprintf("browse-extra-%d", i), Title: fmt.Sprintf("星海旅记 第%d部", i), Day: i % 7})
	}
	tt := newTestUI(t, s.view, 1320, 860)
	s.CatalogScroll.Y = 400
	tt.Frame()
	if s.CatalogScroll.Y <= 0 {
		t.Fatalf("precondition: the catalog should stay scrolled, got %v", s.CatalogScroll.Y)
	}

	uiClick(t, tt, "搜索番剧")
	tt.Type("星海")
	if s.CatalogScroll.Y != 0 {
		t.Fatalf("typing a search kept the catalog scroll at %v", s.CatalogScroll.Y)
	}
	uiRequireText(t, tt, "星海旅记")

	uiClick(t, tt, "清空搜索")
	if s.Search != "" {
		t.Fatalf("the clear button left the search text %q", s.Search)
	}
	uiRequireText(t, tt, "雨后的星期天")
}

func TestUIBrowseSearchAcrossWeekdaysRestoresSelectedDay(t *testing.T) {
	for _, tc := range []struct {
		name, query, result, clear string
	}{
		{"match on another day", "花与远方", "花与远方", "清空搜索"},
		{"no match", "不存在的番剧", "本季没有找到这部番剧", "清除筛选"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := uiFixture(t, "browse")
			tt := newTestUI(t, s.view, 1320, 860)
			uiClick(t, tt, "周一")
			uiRequireText(t, tt, "星海旅记")
			if tt.HasText("花与远方") {
				t.Fatal("Monday browsing showed the Friday anime")
			}

			uiClick(t, tt, "搜索番剧")
			tt.Type(tc.query)
			uiRequireText(t, tt, tc.result)
			if tt.HasText("星海旅记") {
				t.Fatal("search included an anime that did not match the title")
			}
			day := requireLayoutBound(t, tt, "周二", 1320, 860)
			tt.ClickAt(day.X+day.W/2, day.Y+day.H/2)
			if s.Day != 1 {
				t.Fatal("clicking a weekday during search changed the saved weekday")
			}

			uiClick(t, tt, tc.clear)
			uiRequireText(t, tt, "星海旅记")
			if tt.HasText("花与远方") {
				t.Fatal("clearing the search did not restore Monday browsing")
			}
		})
	}
}
