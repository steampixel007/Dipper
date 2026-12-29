package main

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestUIBrowseNextSeasonStopsAtCurrentYear(t *testing.T) {
	year := time.Now().Year()
	for _, failed := range []bool{false, true} {
		state := uiFixture(t, "browse")
		if failed {
			state.Catalog = nil
			state.SourceError = "来源返回 HTTP 503"
		}
		state.Year, state.Season = fmt.Sprint(year-1), "秋"
		tester := newTestUI(t, state.view, 1320, 860)
		uiClick(t, tester, "下一季")
		if state.Year != fmt.Sprint(year) || state.Season != "冬" {
			t.Fatalf("source failed=%t: historical year did not advance to %d winter: %s %s", failed, year, state.Year, state.Season)
		}

		state.Season = "夏"
		tester.Frame()
		uiClick(t, tester, "下一季")
		if state.Year != fmt.Sprint(year) || state.Season != "秋" {
			t.Fatalf("source failed=%t: current year did not advance to %d autumn: %s %s", failed, year, state.Year, state.Season)
		}

		next := requireLayoutBound(t, tester, "下一季", 1320, 860)
		tester.ClickAt(next.X+next.W/2, next.Y+next.H/2)
		if tester.Focused("下一季") {
			t.Errorf("source failed=%t: next season still takes focus at the year boundary", failed)
		}
		if state.Year != fmt.Sprint(year) || state.Season != "秋" {
			t.Errorf("source failed=%t: next season crossed into a future year: %s %s", failed, state.Year, state.Season)
		}
	}

	state := uiFixture(t, "browse")
	state.Year, state.Season = fmt.Sprint(year), "秋"
	state.changeSeason(1)
	if state.Year != fmt.Sprint(year) || state.Season != "秋" {
		t.Errorf("season handler crossed into a future year: %s %s", state.Year, state.Season)
	}
	if years := catalogYears(); len(years) == 0 || years[0] != fmt.Sprint(year) {
		t.Errorf("year picker does not start at the current year: %v", years)
	}
}

func TestUIBrowseCardWeekdayOnlyInAllDays(t *testing.T) {
	for day := -1; day <= 6; day++ {
		t.Run(fmt.Sprint(day), func(t *testing.T) {
			state := uiFixture(t, "browse")
			state.Day = day
			state.Subscriptions = nil
			state.Downloads = nil
			anime := state.Catalog[0]
			if day >= 0 {
				anime.Day = day
			}
			tester := newTestUI(t, func(c *ui.Context) {
				state.animeCard(c, anime, 180)
			}, 300, 500)
			if got, want := tester.HasText(dayName(anime.Day)), day == -1; got != want {
				t.Fatalf("card weekday visible = %v, want %v for day filter %d", got, want, day)
			}
			if tester.HasText("·") || tester.HasText("选择版本") || tester.HasText("查看详情") {
				t.Fatalf("unexpected idle card metadata: %q", tester.Texts())
			}
			uiRequireText(t, tester, anime.Title)
		})
	}
}

func TestUIBrowseFiltersShareOneCompactBand(t *testing.T) {
	state := uiFixture(t, "browse")
	tester := newTestUIWith(t, state.view, 1040, 720, ui.TesterOptions{Preferences: ui.Preferences{TextScale: 1, ReduceMotion: true}})

	search := requireLayoutBound(t, tester, "搜索番剧", 1040, 720)
	season := requireLayoutBound(t, tester, "春季", 1040, 720)
	if delta := (search.Y + search.H/2) - (season.Y + season.H/2); delta > 8 || delta < -8 {
		t.Fatalf("search and season controls sit on different bands: search=%+v season=%+v", search, season)
	}

	days := requireLayoutBound(t, tester, "全部", 1040, 720)
	if gap := days.Y - (season.Y + season.H); gap > 26 {
		t.Fatalf("weekday filter floats %.0f DIP below the season band: season=%+v days=%+v", gap, season, days)
	}
	firstCard := requireLayoutBound(t, tester, "查看 星海旅记", 1040, 720)
	if stack := firstCard.Y - search.Y; stack > 180 {
		t.Fatalf("browse chrome pushes the first poster %.0f DIP down: search=%+v card=%+v", stack, search, firstCard)
	}
}

func TestUIBrowseYearFitsAlongsideDetail(t *testing.T) {
	state := uiFixture(t, "browse")
	tt := newTestUI(t, state.view, 1320, 860)
	uiClick(t, tt, "查看 "+state.Catalog[0].Title)
	year := requireLayoutBound(t, tt, state.Year, 1320, 860)
	if width, _ := ui.ShapeText(state.Year, ui.Font{Family: uiFontFamily, Size: float32(textControl), Weight: 500}, 0).Size(); year.W < width {
		t.Fatalf("split view gives the year %.1f DIP for %.1f DIP of text", year.W, width)
	}
}

func TestUIBrowseControlsStayInsideAtDoubleTextScale(t *testing.T) {
	state := uiFixture(t, "browse")
	tester := newTestUIWith(t, state.view, 1040, 720, ui.TesterOptions{Preferences: ui.Preferences{TextScale: 2, ReduceMotion: true}})
	for _, label := range []string{"搜索番剧", "冬季", "春季", "夏季", "秋季", "全部", "周日", "回到当季"} {
		requireLayoutBound(t, tester, label, 1040, 720)
	}
}
