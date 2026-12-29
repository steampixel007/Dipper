package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/steampixel007/Dipper/internal/core"
	"github.com/steampixel007/Dipper/internal/downloader"
)

var uiTestImages sync.Once

func loadTestImages() {
	loadImages()
	if err := loadFixtureCovers(); err != nil {
		panic(err)
	}
}

func uiFixture(t *testing.T, page string) *State {
	t.Helper()
	uiTestImages.Do(loadTestImages)
	s := uiRenderFixture()
	s.Dir = t.TempDir()
	s.ConfigDir = s.Dir
	s.CoverDir = filepath.Join(s.Dir, "covers")
	s.Page = page
	s.ReduceEffects = true
	if page == "settings" {
		s.showAdvancedSettings = true
		s.showPlayerPath = true
	}
	if s.Core != nil || s.Engine != nil || s.Source != nil {
		t.Fatal("UI fixtures must not start core, a downloader, or a network source")
	}
	return s
}

func uiClick(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	if err := tt.Click(label); err != nil {
		t.Fatalf("click %q: %v; texts=%q", label, err, tt.Texts())
	}
	tt.Advance(300 * time.Millisecond)
}

func uiScrollTo(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	bounds := tt.Image().Bounds()
	height := float32(bounds.Dy())
	var r ui.Rect
	for attempt := 0; attempt < 6; attempt++ {
		var ok bool
		r, ok = tt.Find(label)
		if !ok {
			t.Fatalf("missing scroll target %q", label)
		}
		if r.W > 0 && r.H > 0 && r.Y >= 64 && r.Y+r.H <= height {
			return
		}
		dy := r.Y - 80
		if r.Y <= 64 {
			dy = -height / 2
		} else if dy < 1 {
			dy = height / 2
		}
		tt.Scroll(float32(bounds.Dx())*.6, height/2, 0, dy)
	}
	t.Fatalf("scroll target %q remains outside content viewport: %+v", label, r)
}

func uiRequireText(t *testing.T, tt *ui.Tester, texts ...string) {
	t.Helper()
	for _, text := range texts {
		if !tt.HasText(text) {
			t.Errorf("missing %q; texts=%q", text, tt.Texts())
		}
	}
}

func TestUIViewPagesAndWindowSizes(t *testing.T) {
	for _, size := range [][2]int{{1120, 760}, {1320, 860}, {1560, 980}} {
		for _, page := range []struct{ id, text string }{
			{"browse", "2025 年春季番剧"}, {"detail", "可下载资源"}, {"following", "我的追番"}, {"downloads", "总下载速度"}, {"settings", "上传与分享"},
		} {
			t.Run(fmt.Sprintf("%s/%dx%d", page.id, size[0], size[1]), func(t *testing.T) {
				s := uiFixture(t, page.id)
				tt := newTestUI(t, s.view, size[0], size[1])
				uiRequireText(t, tt, page.text)
				for _, text := range tt.Texts() {
					if strings.Contains(text, "原型") || strings.Contains(text, "模拟") || strings.Contains(text, "演示") || strings.Contains(text, "样例") || strings.Contains(text, "快照") {
						t.Errorf("product page exposes development UI: %q", text)
					}
				}
				image := tt.Image()
				if image.Bounds().Dx() != size[0] || image.Bounds().Dy() != size[1] {
					t.Fatalf("wrong rendered size: %v", image.Bounds())
				}
			})
		}
	}
}

func TestUISettingsProgressiveDisclosure(t *testing.T) {
	s := uiFixture(t, "settings")
	s.showAdvancedSettings, s.showPlayerPath = false, false
	tt := newTestUI(t, s.view, 1320, 860)
	uiRequireText(t, tt, "下载位置", watchText.sectionTitle, "高级设置")
	if tt.HasText("上传与分享") || tt.HasText(watchText.pathLabel) {
		t.Fatal("advanced settings or custom player path visible by default")
	}
	uiScrollTo(t, tt, "高级设置")
	uiClick(t, tt, "高级设置")
	uiRequireText(t, tt, "上传与分享", "蜜柑计划线路", "网络与代理")
	uiScrollTo(t, tt, "自定义播放器路径")
	uiClick(t, tt, "自定义播放器路径")
	uiRequireText(t, tt, watchText.pathLabel)
}

func TestUIBrowseOlderSeasonSearchAndUnknownDay(t *testing.T) {
	s := uiFixture(t, "browse")
	s.Year = "2014"
	tt := newTestUI(t, s.view, 1320, 860)
	uiRequireText(t, tt, "2014 年春季番剧", s.Catalog[0].Title, "更新时间未知")
	uiClick(t, tt, "搜索番剧")
	tt.Type("星海")
	uiRequireText(t, tt, s.Catalog[0].Title)
	if tt.HasText(s.Catalog[1].Title) {
		t.Fatal("search did not filter catalog")
	}
	uiClick(t, tt, "上一季")
	if s.Year != "2014" || s.Season != "冬" {
		t.Fatalf("previous season: %s %s", s.Year, s.Season)
	}
	uiClick(t, tt, "上一季")
	if s.Year != "2013" || s.Season != "秋" {
		t.Fatalf("season did not cross year: %s %s", s.Year, s.Season)
	}
	uiClick(t, tt, "回到当季")
	if s.Year != strconv.Itoa(time.Now().Year()) || s.Season != seasons[(int(time.Now().Month())-1)/3] || s.Search != "" || s.Day != -1 {
		t.Fatal("current season must use the clock and clear filters")
	}
}

func TestUIBrowseSeasonBounds(t *testing.T) {
	currentYear := strconv.Itoa(time.Now().Year())
	for _, boundary := range []struct {
		name, year, blocked, allowed, nextYear, nextSeason string
		delta                                              int
	}{
		{"earliest", "2013", "上一季", "下一季", "2014", "冬", -1},
		{"latest", currentYear, "下一季", "上一季", currentYear, "夏", 1},
	} {
		for _, sourceError := range []bool{false, true} {
			page := "toolbar"
			if sourceError {
				page = "source_error"
			}
			t.Run(boundary.name+"/"+page, func(t *testing.T) {
				s := uiFixture(t, "browse")
				s.Year, s.Season = boundary.year, "秋"
				if sourceError {
					s.SourceError, s.Catalog = "来源返回 HTTP 503", nil
				}
				tt := newTestUI(t, s.view, 1320, 860)
				bounds, ok := tt.Find(boundary.blocked)
				if !ok || bounds.W <= 0 || bounds.H <= 0 {
					t.Fatalf("%q must remain visible", boundary.blocked)
				}
				tt.ClickAt(bounds.X+bounds.W/2, bounds.Y+bounds.H/2)
				if s.Year != boundary.year || s.Season != "秋" || tt.Focused(boundary.blocked) {
					t.Fatalf("%q took input at the boundary", boundary.blocked)
				}
				s.changeSeason(boundary.delta)
				if s.Year != boundary.year || s.Season != "秋" {
					t.Fatalf("blocked navigation changed the selection to %s %s", s.Year, s.Season)
				}
				uiClick(t, tt, boundary.allowed)
				if s.Year != boundary.nextYear || s.Season != boundary.nextSeason {
					t.Fatalf("inward navigation reached %s %s", s.Year, s.Season)
				}
			})
		}
	}
}

func TestUIBrowseEarliestYearSelection(t *testing.T) {
	s := uiFixture(t, "browse")
	s.Year, s.Season = "2014", "冬"
	tt := newTestUI(t, s.view, 1320, 860)
	uiClick(t, tt, "年份")
	uiClick(t, tt, "2013")
	if s.Year != "2013" || s.Season != "秋" {
		t.Fatalf("earliest year opened at %s %s, want 2013 秋", s.Year, s.Season)
	}
	for _, label := range []string{"冬季", "春季", "夏季"} {
		bounds, ok := tt.Find(label)
		if !ok || bounds.W <= 0 || bounds.H <= 0 {
			t.Fatalf("%q must remain visible", label)
		}
		tt.ClickAt(bounds.X+bounds.W/2, bounds.Y+bounds.H/2)
		if s.Season != "秋" {
			t.Fatalf("clicking %q changed the season to %s", label, s.Season)
		}
	}
}

func TestCatalogYearRange(t *testing.T) {
	years := catalogYears()
	if years[0] != strconv.Itoa(time.Now().Year()) || years[len(years)-1] != "2013" {
		t.Fatalf("unexpected catalog year range: %v", years)
	}
}

func TestUICatalogKeepsSameKeyRowsWhileRefreshing(t *testing.T) {
	for _, failed := range []bool{false, true} {
		t.Run(fmt.Sprint(failed), func(t *testing.T) {
			s := uiFixture(t, "browse")
			if failed {
				s.SourceError = "来源返回 HTTP 503"
			} else {
				s.SourceLoading = true
			}
			tt := newTestUI(t, s.view, 1320, 860)
			uiRequireText(t, tt, s.Catalog[0].Title)
			if tt.HasText("正在加载番剧目录") {
				t.Fatal("same-key refresh replaced usable rows with a full-page loader")
			}
		})
	}
}

func TestUIDynamicGroupsAndEmptyGroups(t *testing.T) {
	s := uiFixture(t, "detail")
	s.Group = -1
	tt := newTestUI(t, s.view, 1320, 860)
	uiRequireText(t, tt, s.Groups[3])
	uiClick(t, tt, "搜索字幕组")
	tt.Type(s.Groups[3])
	uiClick(t, tt, "选择字幕组 "+s.Groups[3])
	if s.Group != 3 {
		t.Fatal("fourth source group was not selected")
	}
	s.Groups, s.GroupIDs = nil, nil
	tt.Frame()
	uiRequireText(t, tt, "暂无字幕组")
	uiClick(t, tt, "开启自动追番")
	if s.Busy {
		t.Fatal("missing groups started a follow submission")
	}
}

func TestUIDetailUnavailableDisablesFollowAndSubmit(t *testing.T) {
	for _, state := range []struct {
		name, text string
		configure  func(*State)
	}{
		{"detail-loading", "正在加载字幕组", func(s *State) { s.DetailLoading = true }},
		{"detail-error", "字幕组请求失败", func(s *State) { s.DetailError = "字幕组请求失败" }},
		{"history-loading", "正在加载发布记录", func(s *State) { s.HistoryLoading = true }},
		{"history-error", "RSS 发布记录不可用", func(s *State) { s.HistoryError = "RSS 发布记录不可用" }},
		{"stale-group", "请先加载字幕组和资源", func(s *State) { s.Group = 99 }},
		{"missing-id", "请先加载字幕组和资源", func(s *State) { s.GroupIDs = nil }},
	} {
		t.Run(state.name, func(t *testing.T) {
			s := uiFixture(t, "detail")
			state.configure(s)
			tt := newTestUI(t, s.view, 1320, 860)
			uiRequireText(t, tt, state.text)
			if tt.HasText(s.ResourceList[0].Title) {
				t.Fatal("unavailable detail must hide stale resource choices")
			}
			uiClick(t, tt, "开启自动追番")
			if s.Busy {
				t.Fatal("unavailable detail submitted an operation")
			}
		})
	}
}

func TestUIRawResourcesUnknownSizeAndFilterUndo(t *testing.T) {
	s := uiFixture(t, "detail")
	s.Downloads = nil
	tt := newTestUI(t, s.view, 1320, 860)
	uiRequireText(t, tt, s.ResourceList[0].Title, s.ResourceList[0].Published, "已知大小 722 MB，另有 1 条大小未知")
	uiClick(t, tt, "筛选 1080p")
	uiClick(t, tt, "只要含「1080p」的")
	uiRequireText(t, tt, "匹配 2 条", "已知大小 486 MB，另有 1 条大小未知")
	uiClick(t, tt, "撤销上一步")
	uiRequireText(t, tt, "匹配 3 条")
	uiClick(t, tt, "重做筛选")
	uiClick(t, tt, "下载并追番")
	if s.Busy || tt.HasText("确认开始追番") {
		t.Fatal("direct submit opened a confirmation")
	}
}

func TestUISortedQuickWordsByFrequency(t *testing.T) {
	s := uiFixture(t, "detail")
	tt := newTestUI(t, s.view, 1320, 860)
	words := s.quickWords()
	want := []string{"1080p", "HEVC", "简日内嵌", "720p", "AVC", "CHS"}
	if !slices.Equal(words, want) {
		t.Fatalf("quick words not sorted by frequency: %v", words)
	}
	for _, w := range want {
		if !tt.HasText(w) {
			t.Errorf("missing quick word %q", w)
		}
	}
}
func TestUIUnknownResourceSizeNeverInventsTotals(t *testing.T) {
	s := uiFixture(t, "detail")
	s.Downloads = nil
	s.ResourceList = s.ResourceList[1:2]
	s.ResourceList[0].MB = -1
	s.ResourceList[0].Published = ""
	tt := newTestUI(t, s.view, 1320, 860)
	uiRequireText(t, tt, "大小未知", "发布时间未知", "1 条大小未知")
	for _, text := range tt.Texts() {
		if strings.Contains(text, "0 MB") || strings.Contains(text, "-1 MB") {
			t.Errorf("unknown size rendered as measured bytes: %q", text)
		}
	}
	uiClick(t, tt, "下载并追番")
	if s.Busy || tt.HasText("确认开始追番") {
		t.Fatal("direct submit opened a confirmation")
	}
}

func TestUIBusyBlocksSaveAndFollow(t *testing.T) {
	for _, editing := range []bool{false, true} {
		t.Run(fmt.Sprint(editing), func(t *testing.T) {
			s := uiFixture(t, "detail")
			s.Downloads = nil
			s.Busy, s.Editing = true, editing
			tt := newTestUI(t, s.view, 1320, 860)
			if editing {
				uiClick(t, tt, "下载已有资源")
				if s.Backfill {
					t.Fatal("busy edit entered backfill")
				}
			}
			label := "下载并追番"
			if editing {
				label = "保存追番条件"
			}
			uiClick(t, tt, label)
			if !s.Busy || s.SaveError != "" || s.Page != "detail" {
				t.Fatal("busy action changed state")
			}
		})
	}
}

func TestUIBackfillEntryRequiresExplicitSelectionAndKeepsSavedRule(t *testing.T) {
	s := uiFixture(t, "detail")
	s.Downloads = nil
	s.Editing = true
	s.EditID = s.Subscriptions[0].ID
	s.Rule = cloneRule(s.Subscriptions[0].Rule)
	savedRule := cloneRule(s.Subscriptions[0].Rule)
	editID := s.EditID
	tt := newTestUI(t, s.view, 1320, 860)
	uiClick(t, tt, "下载已有资源")
	if !s.Backfill || s.Editing || s.EditID != editID {
		t.Fatalf("wrong backfill state: backfill=%v editing=%v id=%q", s.Backfill, s.Editing, s.EditID)
	}
	for id, checked := range s.Checked {
		if checked {
			t.Fatalf("backfill automatically selected %s", id)
		}
	}
	uiRequireText(t, tt, "浏览番剧 / 下载已有资源", "请选择要下载的已有资源", "下载选中资源", "下载已有资源")
	if tt.HasText("开始追番") || tt.HasText("默认全选") {
		t.Fatal("backfill must not present itself as a new subscription")
	}
	uiClick(t, tt, "下载选中资源")
	if s.Busy {
		t.Fatal("empty backfill submitted")
	}
	uiClick(t, tt, "选择 "+s.ResourceList[0].ID)
	uiClick(t, tt, "下载选中资源")
	if s.Busy {
		t.Fatal("selected backfill opened a confirmation")
	}
	uiRequireText(t, tt, "本次下载 1 个资源", "下载已有资源")
	if !reflect.DeepEqual(savedRule, s.Subscriptions[0].Rule) || !reflect.DeepEqual(savedRule, s.Rule) {
		t.Fatal("entering backfill changed the saved rule")
	}
}

func TestUIFollowingSearchFiltersByTitle(t *testing.T) {
	s := uiFixture(t, "following")
	tt := newTestUI(t, s.view, 1320, 860)
	s.FollowSearch = "组乙"
	tt.Frame()
	uiRequireText(t, tt, "1 部追番", "清空搜索")
	if tt.HasText(s.Subscriptions[0].GroupName) {
		t.Fatal("follow search did not filter out the other subscription")
	}
	uiClick(t, tt, "清空搜索")
	if s.FollowSearch != "" {
		t.Fatal("clearing the follow search did not clear the query")
	}
	s.FollowSearch = "不存在的追番"
	tt.Frame()
	uiRequireText(t, tt, "没有找到这部追番")
	uiClick(t, tt, "清除搜索")
}

func TestUIFollowingShowsPendingAndActiveSummary(t *testing.T) {
	s := uiFixture(t, "following")
	s.Subscriptions[0].NewCount = 2
	s.Subscriptions[0].Recent = []string{"[桥接字幕组] 桥接番剧 - 03 [1080p].mkv", "[桥接字幕组] 桥接番剧 - 04 [1080p].mkv"}
	s.Subscriptions[1].Active = true
	tt := newTestUI(t, s.view, 1320, 860)
	uiRequireText(t, tt, "新资源 2 条", "下载中")
	if tt.HasText("最近新到：") || tt.HasText("[桥接字幕组] 桥接番剧 - 03") {
		t.Error("following tiles still list recent release titles")
	}
}

func TestUIFollowingUsesSubscriptionIdentityAndRSSResult(t *testing.T) {
	s := uiFixture(t, "following")
	s.Subscriptions[1].CheckFailed = true
	s.Subscriptions[1].LastError = "RSS 请求超时"
	s.Catalog = nil
	tt := newTestUI(t, s.view, 1320, 860)
	uiRequireText(t, tt, s.KnownAnime[s.AnimeID].Title, s.Subscriptions[0].GroupName, s.Subscriptions[1].GroupName, "检查失败")
	wantID := s.Subscriptions[1].ID
	uiClick(t, tt, "打开追番 "+s.Subscriptions[1].GroupName)
	if s.Page != "episodes" || s.LibraryID != wantID {
		t.Fatalf("wrong library opened: page=%q library=%q", s.Page, s.LibraryID)
	}
	uiRequireText(t, tt, "检查更新失败：网络连接超时，请稍后再试。")
	uiClick(t, tt, "更多操作")
	uiClick(t, tt, "修改条件")
	if s.EditID != wantID || !s.Editing || s.Page != "detail" {
		t.Fatalf("edited wrong subscription: id=%q, want %q", s.EditID, wantID)
	}
}

func TestUIFollowingFailedCheckOffersInlineRetry(t *testing.T) {
	kernel, err := core.Open(filepath.Join(t.TempDir(), "dipper.db"), core.Options{
		DisableScheduler: true,
		Feed: func(context.Context, string, string) ([]core.Resource, error) {
			return nil, errors.New("RSS 请求超时")
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { kernel.Close() })
	ctx := context.Background()
	res := core.Resource{ID: "retry-1", Title: "1080p", Magnet: "magnet:?xt=urn:btih:" + strings.Repeat("ab", 20), Size: 100}
	sub, err := kernel.CreateSubscription(ctx, core.Anime{ID: "retry-anime", Title: "追番丙"}, core.Group{ID: "retry-group", Name: "字幕组丙"}, core.Rule{}, []core.Resource{res}, []string{"retry-1"})
	if err != nil && sub.ID == "" {
		t.Fatalf("subscription not committed: %v", err)
	}
	if err := kernel.Check(ctx, sub.ID); err == nil {
		t.Fatal("expected the seeded feed failure to fail the check")
	}
	s := uiFixture(t, "following")
	s.Core = kernel
	s.Engine = &downloader.Engine{}
	s.Ctx = ctx
	updates := make(chan func(), 2)
	s.Update = func(fn func()) { updates <- fn }
	snapshot, err := kernel.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	s.project(snapshot, nil)
	tt := newTestUI(t, s.view, 1320, 860)
	uiClick(t, tt, "打开追番 字幕组丙")
	uiRequireText(t, tt, "检查更新失败：网络连接超时，请稍后再试。")
	uiClick(t, tt, "重试检查 字幕组丙")
	finishSubmission(t, s, updates)
	if s.SaveError != "网络连接超时，请稍后再试。" || s.Notice != "" {
		t.Fatalf("check result: error=%q notice=%q", s.SaveError, s.Notice)
	}
	tt.Frame()
	uiRequireText(t, tt, "检查更新失败：网络连接超时，请稍后再试。")
}

func TestUIFollowingActionsSurviveSearchFilter(t *testing.T) {
	kernel, err := core.Open(filepath.Join(t.TempDir(), "dipper.db"), core.Options{
		DisableScheduler: true,
		Feed:             func(context.Context, string, string) ([]core.Resource, error) { return nil, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { kernel.Close() })
	ctx := context.Background()
	res := core.Resource{ID: "filter-1", Title: "1080p", Magnet: "magnet:?xt=urn:btih:" + strings.Repeat("ab", 20), Size: 100}
	subA, err := kernel.CreateSubscription(ctx, core.Anime{ID: "filter-anime-a", Title: "追番甲"}, core.Group{ID: "filter-group-a", Name: "字幕组甲"}, core.Rule{}, []core.Resource{res}, []string{"filter-1"})
	if err != nil && subA.ID == "" {
		t.Fatalf("first subscription not committed: %v", err)
	}
	subB, err := kernel.CreateSubscription(ctx, core.Anime{ID: "filter-anime-b", Title: "追番乙"}, core.Group{ID: "filter-group-b", Name: "字幕组乙"}, core.Rule{}, []core.Resource{res}, []string{"filter-1"})
	if err != nil && subB.ID == "" {
		t.Fatalf("second subscription not committed: %v", err)
	}
	s := uiFixture(t, "following")
	s.Core = kernel
	s.Engine = &downloader.Engine{}
	s.Ctx = ctx
	// Keep action results off the action goroutine, as the window does.
	updates := make(chan func(), 2)
	s.Update = func(fn func()) { updates <- fn }
	snapshot, err := kernel.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	s.project(snapshot, nil)
	s.FollowSearch = "字幕组乙"
	tt := newTestUI(t, s.view, 1320, 860)

	uiClick(t, tt, "打开追番 字幕组乙")
	uiClick(t, tt, "更多操作")
	uiClick(t, tt, "修改条件")
	if s.EditID != subB.ID || !s.Editing || s.Page != "detail" {
		t.Fatalf("edit after filter picked id=%q, want %q", s.EditID, subB.ID)
	}

	s.Page = "following"
	tt.Frame()
	uiClick(t, tt, "打开追番 字幕组乙")
	uiClick(t, tt, "更多操作")
	uiClick(t, tt, "查看资源")
	if s.EditID != subB.ID || !s.Backfill || !s.ViewResources || s.Page != "detail" {
		t.Fatalf("view after filter picked id=%q, want %q", s.EditID, subB.ID)
	}

	s.Page = "following"
	tt.Frame()
	uiClick(t, tt, "打开追番 字幕组乙")
	uiClick(t, tt, "更多操作")
	uiClick(t, tt, "暂停追番")
	deadline := time.NewTimer(2 * time.Second)
	defer deadline.Stop()
	for s.Notice != "追番状态已更新" {
		select {
		case fn := <-updates:
			fn()
		case <-deadline.C:
			t.Fatalf("notice = %q", s.Notice)
		}
	}
	snapshot, err = kernel.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	paused := map[string]bool{}
	for _, sub := range snapshot.Subscriptions {
		paused[sub.ID] = sub.Paused
	}
	if !paused[subB.ID] || paused[subA.ID] {
		t.Fatalf("pause after filter hit the wrong follow: a=%v b=%v", paused[subA.ID], paused[subB.ID])
	}
}

func TestUIFollowingCardClickOpensEpisodeLibrary(t *testing.T) {
	for _, activation := range []string{"cover", "title", "keyboard"} {
		t.Run(activation, func(t *testing.T) {
			s := uiFixture(t, "following")
			s.Subscriptions = s.Subscriptions[:1]
			tt := newTestUI(t, s.view, 1320, 860)
			sub := s.Subscriptions[0]
			label := "打开追番 " + sub.GroupName
			switch activation {
			case "cover":
				card := requireLayoutBound(t, tt, label, 1320, 860)
				tt.ClickAt(card.X+card.W/2, card.Y+60)
			case "title":
				title := requireLayoutBound(t, tt, s.anime(sub.AnimeID).Title, 1320, 860)
				tt.ClickAt(title.X+title.W/2, title.Y+title.H/2)
			case "keyboard":
				for steps := 0; steps < 20 && !tt.Focused(label); steps++ {
					tt.Key(0, ui.KeyTab)
				}
				if !tt.Focused(label) {
					t.Fatal("Tab did not reach the follow card")
				}
				tt.Key(0, ui.KeyEnter)
			}
			if s.Page != "episodes" || s.LibraryID != sub.ID {
				t.Fatalf("%s activation: page=%q library=%q", activation, s.Page, s.LibraryID)
			}
			uiClick(t, tt, "更多操作")
			uiRequireText(t, tt, "查看资源", "修改条件", "已完成 1 个下载")
		})
	}
}

func TestUIBrowseCardOpensFollowedResourceList(t *testing.T) {
	s := uiFixture(t, "browse")
	tt := newTestUI(t, s.view, 1320, 860)
	title := s.KnownAnime[s.AnimeID].Title
	wantID := s.Subscriptions[0].ID
	uiClick(t, tt, "查看 "+title)
	uiClick(t, tt, "查看资源")
	if s.Page != "detail" || !s.ViewResources || !s.Backfill || s.EditID != wantID || s.DetailReturn != browseDetailReturn {
		t.Fatalf("followed anime state: page=%q view=%v backfill=%v edit=%q return=%q", s.Page, s.ViewResources, s.Backfill, s.EditID, s.DetailReturn)
	}
}

func TestUIDetailFreshSelectionFromResourceView(t *testing.T) {
	s := uiFixture(t, "following")
	s.openFollowedResources(s.Subscriptions[0].AnimeID, "following")
	tt := newTestUI(t, s.view, 1320, 860)
	uiClick(t, tt, "重新选字幕组")
	if s.ViewResources || s.Backfill || s.EditID != "" || !s.ChoosingGroup {
		t.Fatalf("fresh selection state: view=%v backfill=%v edit=%q choosing=%v", s.ViewResources, s.Backfill, s.EditID, s.ChoosingGroup)
	}
	if !reflect.DeepEqual(s.Rule, Rule{}) {
		t.Fatalf("fresh selection kept the saved rule: %+v", s.Rule)
	}
}

func TestUIFollowingListScrollSurvivesNavigation(t *testing.T) {
	s := uiFixture(t, "following")
	tt := newTestUI(t, s.view, 1320, 480)
	tt.Frame()
	bounds := tt.Image().Bounds()
	tt.Scroll(float32(bounds.Dx())*.5, float32(bounds.Dy())-40, 0, 400)
	tt.Advance(300 * time.Millisecond)
	if s.FollowScroll.Y == 0 {
		t.Fatal("following list scroll position was not tracked")
	}
	s.Page = "downloads"
	tt.Frame()
	s.Page = "following"
	tt.Frame()
	if s.FollowScroll.Y == 0 {
		t.Fatal("returning to following reset the scroll position")
	}
	uiClick(t, tt, "搜索追番")
	tt.Type("星")
	if s.FollowScroll.Y != 0 {
		t.Fatalf("searching did not reset the follow scroll: %v", s.FollowScroll.Y)
	}
}

func TestUIDownloadListScrollResetsOnFilterChange(t *testing.T) {
	s := uiFixture(t, "downloads")
	tt := newTestUI(t, s.view, 1320, 860)
	tt.Frame()
	s.DownloadScroll.Y = 260
	tt.Frame()
	uiClick(t, tt, "分享中")
	if s.DownloadScroll.Y != 0 {
		t.Fatalf("filter change did not reset the download scroll: %v", s.DownloadScroll.Y)
	}
}

func TestUIFollowingRetryFailedChecksBatch(t *testing.T) {
	kernel, err := core.Open(filepath.Join(t.TempDir(), "dipper.db"), core.Options{
		DisableScheduler: true,
		Feed: func(_ context.Context, _, groupID string) ([]core.Resource, error) {
			if groupID == "batch-group-a" {
				return nil, errors.New("RSS 请求超时")
			}
			return nil, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { kernel.Close() })
	ctx := context.Background()
	res := core.Resource{ID: "batch-1", Title: "1080p", Magnet: "magnet:?xt=urn:btih:" + strings.Repeat("ab", 20), Size: 100}
	subA, err := kernel.CreateSubscription(ctx, core.Anime{ID: "batch-anime-a", Title: "追番甲"}, core.Group{ID: "batch-group-a", Name: "字幕组甲"}, core.Rule{}, []core.Resource{res}, []string{"batch-1"})
	if err != nil && subA.ID == "" {
		t.Fatalf("first subscription not committed: %v", err)
	}
	subB, err := kernel.CreateSubscription(ctx, core.Anime{ID: "batch-anime-b", Title: "追番乙"}, core.Group{ID: "batch-group-b", Name: "字幕组乙"}, core.Rule{}, nil, nil)
	if err != nil && subB.ID == "" {
		t.Fatalf("second subscription not committed: %v", err)
	}
	snapshot, err := kernel.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	seeded := map[string]core.Subscription{}
	for _, sub := range snapshot.Subscriptions {
		seeded[sub.ID] = sub
	}
	if seeded[subA.ID].LastError == "" || seeded[subA.ID].Failures != 1 || seeded[subB.ID].LastError != "" {
		t.Fatalf("seed state: a-err=%q a-failures=%d b-err=%q", seeded[subA.ID].LastError, seeded[subA.ID].Failures, seeded[subB.ID].LastError)
	}
	s := uiFixture(t, "following")
	s.Core = kernel
	s.Engine = &downloader.Engine{}
	s.Ctx = ctx
	updates := make(chan func(), 4)
	s.Update = func(fn func()) { updates <- fn }
	snapshot, err = kernel.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	s.project(snapshot, nil)
	tt := newTestUI(t, s.view, 1320, 860)
	uiRequireText(t, tt, "重试检查")
	uiClick(t, tt, "重试检查")
	deadline := time.NewTimer(4 * time.Second)
	defer deadline.Stop()
	for {
		snapshot, err = kernel.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		state := map[string]core.Subscription{}
		for _, sub := range snapshot.Subscriptions {
			state[sub.ID] = sub
		}
		if state[subA.ID].Failures >= 2 {
			if !state[subB.ID].LastCheck.IsZero() {
				t.Fatal("batch retry checked a healthy follow")
			}
			break
		}
		select {
		case fn := <-updates:
			fn()
		case <-deadline.C:
			t.Fatalf("batch retry state: failures=%d", state[subA.ID].Failures)
		}
	}
}

func TestUIFollowingHidesRetryWhenChecksHealthy(t *testing.T) {
	s := uiFixture(t, "following")
	for i := range s.Subscriptions {
		s.Subscriptions[i].CheckFailed = false
		s.Subscriptions[i].LastError = ""
	}
	tt := newTestUI(t, s.view, 1320, 860)
	if tt.HasText("重试检查") {
		t.Fatal("healthy follows still offered the batch retry action")
	}
}

func TestUIFollowingHidesRetryWhenOnlyPausedFollowsFailed(t *testing.T) {
	s := uiFixture(t, "following")
	for i := range s.Subscriptions {
		s.Subscriptions[i].CheckFailed = true
		s.Subscriptions[i].Paused = true
	}
	tt := newTestUI(t, s.view, 1320, 860)
	if tt.HasText("重试检查") {
		t.Fatal("batch retry offered for follows it would skip")
	}
}

func TestSpeedTextFormatsTransferRates(t *testing.T) {
	for _, tc := range []struct {
		mbps   float64
		want   string
		upload bool
	}{
		{0, "↓ —", false},
		{-1, "↓ —", false},
		{0.08, "↓ 78 KiB/s", false},
		{0.999, "↑ 976 KiB/s", true},
		{1, "↓ 977 KiB/s", false},
		{2.7, "↓ 2.6 MiB/s", false},
	} {
		if got := speedText(tc.mbps, tc.upload); got != tc.want {
			t.Fatalf("speedText(%v, %v) = %q; want %q", tc.mbps, tc.upload, got, tc.want)
		}
	}
}

func TestUIDownloadsShowDashForStoppedTransfers(t *testing.T) {
	s := uiFixture(t, "downloads")
	tt := newTestUI(t, s.view, 1320, 860)
	uiRequireText(t, tt, "↓ —", "↑ 117 KiB/s")
}

func TestUINavigationCallsOutFailedChecks(t *testing.T) {
	s := uiFixture(t, "browse")
	s.Subscriptions[1].CheckFailed = true
	s.Subscriptions[1].LastError = "RSS 请求超时"
	s.Downloads[1].Failed = true
	s.Downloads[1].Error = "连接超时，请重试"
	tt := newTestUI(t, s.view, 1320, 860)
	uiRequireText(t, tt, "1 失败")
	s.Subscriptions[1].CheckFailed = false
	s.Subscriptions[1].LastError = ""
	s.Downloads[1].Failed = false
	s.Downloads[1].Error = ""
	healthy := newTestUI(t, s.view, 1320, 860)
	if healthy.HasText("失败") {
		t.Fatal("healthy follows still flagged a failure in the navigation")
	}
}

func TestUIFollowingCancelSubscriptionUndo(t *testing.T) {
	s := uiFixture(t, "following")
	s.Downloads[1].Failed = true
	s.Downloads[1].Error = "连接超时，请重试"
	sub := s.Subscriptions[0]
	tt := newTestUI(t, s.view, 1320, 860)
	uiClick(t, tt, "打开追番 "+sub.GroupName)
	uiClick(t, tt, "更多操作")
	uiClick(t, tt, "取消追番")
	if _, exists := s.subscription(sub.ID); exists || s.Page != "following" {
		t.Fatal("cancel did not remove the subscription and return to following")
	}
	uiClick(t, tt, "撤销")
	if restored, exists := s.subscription(sub.ID); !exists || restored.GroupName != sub.GroupName || restored.Folder != sub.Folder {
		t.Fatalf("subscription after undo: %+v, exists=%v", restored, exists)
	}
}

func TestUIRemoveSubscriptionForwardsToCore(t *testing.T) {
	kernel, err := core.Open(filepath.Join(t.TempDir(), "dipper.db"), core.Options{
		DownloadRoot:     t.TempDir(),
		DisableScheduler: true,
		Feed:             func(context.Context, string, string) ([]core.Resource, error) { return nil, nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { kernel.Close() })
	res := core.Resource{ID: "bridge-1", Title: "1080p", Magnet: "magnet:?xt=urn:btih:" + strings.Repeat("ab", 20), Size: 100}
	sub, err := kernel.CreateSubscription(context.Background(), core.Anime{ID: "bridge-anime", Title: "桥接番剧"}, core.Group{ID: "bridge-group", Name: "桥接字幕组"}, core.Rule{}, []core.Resource{res}, []string{"bridge-1"})
	if err != nil && sub.ID == "" {
		t.Fatalf("subscription not committed: %v", err)
	}
	s := uiFixture(t, "following")
	s.Core = kernel
	s.Engine = &downloader.Engine{}
	s.Ctx = context.Background()
	// Keep action results off the action goroutine, as the window does.
	updates := make(chan func(), 2)
	s.Update = func(fn func()) { updates <- fn }
	snapshot, err := kernel.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	s.project(snapshot, nil)
	tt := newTestUI(t, s.view, 1320, 860)
	uiClick(t, tt, "打开追番 桥接字幕组")
	uiClick(t, tt, "更多操作")
	uiClick(t, tt, "取消追番")
	deadline := time.NewTimer(2 * time.Second)
	defer deadline.Stop()
	for s.Busy {
		select {
		case fn := <-updates:
			fn()
		case <-deadline.C:
			t.Fatalf("notice = %q", s.undoNotice)
		}
	}
	snapshot, err = kernel.Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Subscriptions) != 0 {
		t.Fatalf("core still tracks %d subscriptions", len(snapshot.Subscriptions))
	}
	if len(s.Subscriptions) != 0 {
		t.Fatalf("ui subscriptions after removal: %d", len(s.Subscriptions))
	}
	tt.Frame()
	uiClick(t, tt, "撤销")
	for s.Busy {
		select {
		case fn := <-updates:
			fn()
		case <-deadline.C:
			t.Fatal("undo timed out")
		}
	}
	snapshot, err = kernel.Snapshot()
	if err != nil || len(snapshot.Subscriptions) != 1 || len(snapshot.Tasks) != 1 || snapshot.Subscriptions[0].ID != sub.ID {
		t.Fatalf("restored snapshot = %+v, error=%v", snapshot, err)
	}
}

func TestUIDownloadsOfferPauseDeleteAndKeepTaskDismissal(t *testing.T) {
	s := uiFixture(t, "downloads")
	tt := newTestUI(t, s.view, 1320, 860)
	uiRequireText(t, tt, "暂停", "删除")
	uiClick(t, tt, "暂停")
	if s.Downloads[0].Paused || s.Downloads[0].Progress != .43 {
		t.Fatal("UI changed download state without an engine")
	}
	uiClick(t, tt, "删除")
	uiRequireText(t, tt, "删除任务和文件？", "取消", "删除并重新下载", "删除任务和文件")
	uiClick(t, tt, "取消")
	if s.RemovePrompt {
		t.Fatal("keep must dismiss the dialog")
	}
	if len(s.Downloads) != 3 {
		t.Fatal("dismissal changed the download list")
	}
}

func TestUIDownloadsOfferOneTransferActionPerState(t *testing.T) {
	for _, tc := range []struct {
		name     string
		progress float64
		paused   bool
		stopped  bool
		failed   bool
		action   string
	}{
		{name: "downloading", progress: .43, action: "暂停"},
		{name: "paused", progress: .43, paused: true, action: "继续"},
		{name: "stopped", progress: .43, stopped: true, action: "继续"},
		{name: "failed", progress: .43, failed: true, action: "重试"},
		{name: "seeding", progress: 1, action: "停止分享"},
		{name: "seeding-paused", progress: 1, paused: true, action: "继续"},
		{name: "completed", progress: 1, stopped: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := uiFixture(t, "downloads")
			s.Downloads = s.Downloads[:1]
			d := &s.Downloads[0]
			d.Progress, d.Paused, d.Stopped, d.Failed = tc.progress, tc.paused, tc.stopped, tc.failed
			tt := newTestUI(t, s.view, 1320, 860)
			for _, action := range []string{"暂停", "继续", "重试", "停止下载", "停止分享"} {
				_, visible := tt.Find(action)
				if visible != (action == tc.action) {
					t.Errorf("transfer action %q visible=%v; want only %q", action, visible, tc.action)
				}
			}
			if tc.name == "completed" {
				uiRequireText(t, tt, "当前没有进行中的任务")
			} else {
				uiRequireText(t, tt, "删除", "打开文件夹")
			}
		})
	}
}

func TestUIRemoveDialogStopButtonAndLayout(t *testing.T) {
	s := uiFixture(t, "downloads")
	s.Downloads = s.Downloads[:1]
	s.Downloads[0].Stopped = true
	tt := newTestUI(t, s.view, 1320, 860)
	uiRequireText(t, tt, "已停止")
	if tt.HasText("已完成，分享中") || tt.HasText("已完成，已停止分享") {
		t.Fatal("a stopped mid-download task must not read as completed")
	}
	if _, ok := tt.Find("停止下载"); ok {
		t.Fatal("a stopped task must not offer stopping again")
	}
	if _, ok := tt.Find("继续"); !ok {
		t.Fatal("a stopped task must keep its resume action")
	}
}

func TestUIRemoveDownloadForwardsDeleteAndRedownloadToCore(t *testing.T) {
	for _, tc := range []struct {
		name   string
		button string
		notice string
		want   core.ItemStatus
	}{
		{name: "delete", button: "确认删除任务和文件", notice: "已删除任务", want: core.ItemSkipped},
		{name: "redownload", button: "确认删除并重新下载", notice: "已删除任务，将重新下载", want: core.ItemPending},
	} {
		t.Run(tc.name, func(t *testing.T) {
			kernel, err := core.Open(filepath.Join(t.TempDir(), "dipper.db"), core.Options{
				DisableScheduler: true,
				Feed:             func(context.Context, string, string) ([]core.Resource, error) { return nil, nil },
			})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { kernel.Close() })
			res := core.Resource{ID: "bridge-1", Title: "1080p", Magnet: "magnet:?xt=urn:btih:" + strings.Repeat("ab", 20), Size: 100}
			sub, err := kernel.CreateSubscription(context.Background(), core.Anime{ID: "bridge-anime", Title: "桥接番剧"}, core.Group{ID: "bridge-group", Name: "桥接字幕组"}, core.Rule{}, []core.Resource{res}, []string{"bridge-1"})
			if err != nil && sub.ID == "" {
				t.Fatalf("subscription not committed: %v", err)
			}
			hash, _ := core.ResourceHash(res)
			s := uiFixture(t, "downloads")
			s.Core = kernel
			s.Engine = &downloader.Engine{}
			s.Ctx = context.Background()
			// Keep action results off the action goroutine, as the window does.
			updates := make(chan func(), 2)
			s.Update = func(fn func()) { updates <- fn }
			snapshot, err := kernel.Snapshot()
			if err != nil {
				t.Fatal(err)
			}
			s.project(snapshot, nil)
			if len(s.Downloads) != 1 || s.Downloads[0].ID != hash {
				t.Fatalf("projected downloads: %+v", s.Downloads)
			}
			tt := newTestUI(t, s.view, 1320, 860)
			uiClick(t, tt, "删除")
			uiClick(t, tt, tc.button)
			deadline := time.NewTimer(2 * time.Second)
			defer deadline.Stop()
			for s.Notice != tc.notice {
				select {
				case fn := <-updates:
					fn()
				case <-deadline.C:
					t.Fatalf("notice = %q (error %q)", s.Notice, s.SaveError)
				}
			}
			subs, err := kernel.Subscriptions()
			if err != nil {
				t.Fatal(err)
			}
			item := subs[0].Items["bridge-1"]
			if item.Status != tc.want {
				t.Fatalf("item status = %q, want %q", item.Status, tc.want)
			}
			if tasks, _ := kernel.ListTasks(); len(tasks) != 0 {
				t.Fatalf("outbox kept the task: %+v", tasks)
			}
		})
	}
}

func TestUIActionsDelegateInsteadOfChangingFixtureState(t *testing.T) {
	s := uiFixture(t, "downloads")
	s.Downloads[1].Failed = true
	s.Downloads[1].Error = "连接超时，请重试"
	tt := newTestUI(t, s.view, 1320, 860)
	uiClick(t, tt, "暂停全部下载（1）")
	uiClick(t, tt, "暂停")
	uiClick(t, tt, "重试")
	uiScrollTo(t, tt, "停止分享")
	uiClick(t, tt, "停止分享")
	if s.Downloads[0].Paused || !s.Downloads[1].Failed || s.Downloads[2].Stopped {
		t.Fatal("UI changed download state without an engine")
	}
	s.Page = "following"
	tt.Frame()
	uiClick(t, tt, "打开追番 "+s.Subscriptions[0].GroupName)
	uiClick(t, tt, "更多操作")
	uiClick(t, tt, "暂停追番")
	uiClick(t, tt, "更多操作")
	uiClick(t, tt, "检查更新")
	if s.Subscriptions[0].Paused || s.Subscriptions[0].LastCheck != "2025-04-14 22:01，新增 1 条" {
		t.Fatal("UI simulated a subscription operation without core")
	}
}

func TestUIDownloadsGroupByAnimeWithSummary(t *testing.T) {
	s := uiFixture(t, "downloads")
	s.Downloads[1].Failed = true
	s.Downloads[1].Error = "连接超时，请重试"
	s.Downloads[1].MB = 0
	tt := newTestUI(t, s.view, 1320, 860)
	headers := 0
	for _, text := range tt.Texts() {
		if text == "星海旅记" {
			headers++
		}
	}
	if headers != 1 {
		t.Errorf("anime header shown %d times; want one per group; texts=%q", headers, tt.Texts())
	}
	uiRequireText(t, tt, "3 个下载任务，下载中 1，分享中 1，失败 1", "已下载 444.98 MB / 722 MB（另有 1 条大小未知）")
}

func TestUIDownloadsFilterHidesOtherStates(t *testing.T) {
	s := uiFixture(t, "downloads")
	s.Downloads = []Download{
		{ID: "filter-running", AnimeID: s.AnimeID, Title: "下载中的资源", Progress: .5},
		{ID: "filter-completed", AnimeID: s.AnimeID, Title: "已完成的资源", Progress: 1},
		{ID: "filter-failed", AnimeID: s.AnimeID, Title: "失败的资源", Failed: true, Error: "连接超时，请重试"},
	}
	s.DownloadFilter = downloadsSeeding
	tt := newTestUI(t, s.view, 1320, 860)
	uiRequireText(t, tt, "已完成的资源")
	if tt.HasText("下载中的资源") {
		t.Error("downloading resource visible under completed filter")
	}
	if tt.HasText("失败的资源") {
		t.Error("failed resource visible under completed filter")
	}
}

func TestUIDownloadsEmptyFilterOffersReset(t *testing.T) {
	s := uiFixture(t, "downloads")
	s.Downloads[1].Failed = true
	s.Downloads[1].Error = "连接超时，请重试"
	s.DownloadFilter = downloadsPaused
	tt := newTestUI(t, s.view, 1320, 860)
	uiRequireText(t, tt, "这个筛选下没有下载", "查看全部下载")
	uiClick(t, tt, "查看全部下载")
	if s.DownloadFilter != downloadsAll {
		t.Fatalf("filter is %d; want downloadsAll", s.DownloadFilter)
	}
	uiRequireText(t, tt, "3 个下载任务，下载中 1，分享中 1，失败 1")
}

func TestUIDownloadsUseMeasuredSpeedsErrorsAndOpenFolder(t *testing.T) {
	s := uiFixture(t, "downloads")
	s.Downloads = s.Downloads[:1]
	s.Downloads[0].MB = 0
	opened := ""
	s.OpenFolder = func(path string) { opened = path }
	tt := newTestUI(t, s.view, 1320, 860)
	uiRequireText(t, tt, "↓ 2.6 MiB/s", "↑ 78 KiB/s", "大小未知")
	if tt.HasText("4.2 MB/s") || tt.HasText("0 MB / 0 MB") {
		t.Fatal("download shows fabricated speed or size")
	}
	uiClick(t, tt, "打开文件夹")
	if opened != s.Downloads[0].Folder {
		t.Fatalf("opened %q, want %q", opened, s.Downloads[0].Folder)
	}
	s.Downloads[0].Failed = true
	s.Downloads[0].Error = "磁盘空间不足"
	tt.Frame()
	uiRequireText(t, tt, "磁盘空间不足", "重试")
	s.Downloads[0].Failed = false
	s.Downloads[0].Error = ""
	s.Downloads[0].Progress = 1
	tt.Frame()
	uiRequireText(t, tt, "分享率未知", "停止分享")
}

type playTestEngine struct{ files []string }

func (*playTestEngine) Snapshot() []downloader.Snapshot {
	return []downloader.Snapshot{{ID: "render-download-3", Progress: 1}}
}
func (*playTestEngine) Pause(string) error                    { return fmt.Errorf("unexpected pause") }
func (*playTestEngine) Resume(string) error                   { return fmt.Errorf("unexpected resume") }
func (*playTestEngine) Stop(string) error                     { return fmt.Errorf("unexpected stop") }
func (*playTestEngine) Remove(string) error                   { return fmt.Errorf("unexpected removal") }
func (*playTestEngine) SetUploadLimit(int64) error            { return fmt.Errorf("unexpected upload limit") }
func (*playTestEngine) SetDownloadLimit(int)                  {}
func (*playTestEngine) SetSeedTarget(time.Duration)           {}
func (*playTestEngine) SetRatioTarget(float64)                {}
func (*playTestEngine) SetTrackerSettings([]string, []string) {}
func (*playTestEngine) SetRemoteTrackers([]string)            {}

func (e *playTestEngine) PlayableFiles(string) ([]string, error) {
	if e.files == nil {
		return nil, fmt.Errorf("no files")
	}
	return e.files, nil
}
func (e *playTestEngine) DownloadFiles(string) ([]downloader.DownloadedFile, error) {
	if e.files == nil {
		return nil, fmt.Errorf("no files")
	}
	result := make([]downloader.DownloadedFile, 0, len(e.files))
	for _, path := range e.files {
		result = append(result, downloader.DownloadedFile{Path: path})
	}
	return result, nil
}

func TestUIDownloadPlayButtonOpensFirstVideo(t *testing.T) {
	s := uiFixture(t, "downloads")
	s.Downloads = s.Downloads[2:3]
	played := ""
	s.Engine = &playTestEngine{files: []string{"C:\\Downloads\\Dipper\\episode.mkv", "C:\\Downloads\\Dipper\\extra.txt"}}
	s.PlayFile = func(path string) error { played = path; return nil }
	updates := make(chan func(), 2)
	s.Update = func(fn func()) { updates <- fn }
	tt := newTestUI(t, s.view, 1320, 860)
	if _, ok := tt.Find("播放"); !ok {
		t.Fatal("a finished download must offer 播放")
	}
	uiClick(t, tt, "播放")
	uiRequireText(t, tt, "打开中")
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for s.Busy {
		select {
		case fn := <-updates:
			fn()
		case <-deadline.C:
			t.Fatal("play did not open a file")
		}
	}
	if played != "C:\\Downloads\\Dipper\\episode.mkv" {
		t.Fatalf("played %q, want the first video file", played)
	}
	tt.Frame()
	if tt.HasText("打开中") {
		t.Fatal("the player launch indicator remained after playback started")
	}
	if _, ok := tt.Find("播放"); !ok {
		t.Fatal("播放 must stay visible after playing")
	}
}

func TestUIDownloadPlayRejectsNonMediaFiles(t *testing.T) {
	s := uiFixture(t, "downloads")
	s.Downloads = s.Downloads[2:3]
	played := ""
	s.Engine = &playTestEngine{files: []string{"C:\\Downloads\\readme.txt", "C:\\Downloads\\setup.exe"}}
	s.PlayFile = func(path string) error { played = path; return nil }
	updates := make(chan func(), 2)
	s.Update = func(fn func()) { updates <- fn }
	tt := newTestUI(t, s.view, 1320, 860)
	if _, ok := tt.Find("播放"); !ok {
		t.Fatal("finished download must offer 播放")
	}
	uiClick(t, tt, "播放")
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for s.Busy {
		select {
		case fn := <-updates:
			fn()
		case <-deadline.C:
			t.Fatal("play never settled")
		}
	}
	if played != "" {
		t.Fatalf("unrecognized file was opened: %q", played)
	}
	if s.SaveError != "未找到可播放的文件" {
		t.Fatalf("missing-media error not reported: %q", s.SaveError)
	}
}

func TestUIDownloadPlayReportsMissingFiles(t *testing.T) {
	s := uiFixture(t, "downloads")
	s.Downloads = s.Downloads[2:3]
	s.Engine = &playTestEngine{files: nil}
	s.PlayFile = func(string) error { return nil }
	updates := make(chan func(), 2)
	s.Update = func(fn func()) { updates <- fn }
	tt := newTestUI(t, s.view, 1320, 860)
	uiClick(t, tt, "播放")
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for s.SaveError == "" {
		select {
		case fn := <-updates:
			fn()
		case <-deadline.C:
			t.Fatal("missing files must surface a save error")
		}
	}
}

type filesTestEngine struct{ files []downloader.DownloadedFile }

func (*filesTestEngine) Snapshot() []downloader.Snapshot {
	return []downloader.Snapshot{{ID: "render-download-3", Progress: 1}}
}
func (*filesTestEngine) Pause(string) error                    { return fmt.Errorf("unexpected pause") }
func (*filesTestEngine) Resume(string) error                   { return fmt.Errorf("unexpected resume") }
func (*filesTestEngine) Stop(string) error                     { return fmt.Errorf("unexpected stop") }
func (*filesTestEngine) Remove(string) error                   { return fmt.Errorf("unexpected removal") }
func (*filesTestEngine) SetUploadLimit(int64) error            { return fmt.Errorf("unexpected upload limit") }
func (*filesTestEngine) SetDownloadLimit(int)                  {}
func (*filesTestEngine) SetSeedTarget(time.Duration)           {}
func (*filesTestEngine) SetRatioTarget(float64)                {}
func (*filesTestEngine) SetTrackerSettings([]string, []string) {}
func (*filesTestEngine) SetRemoteTrackers([]string)            {}

func (*filesTestEngine) PlayableFiles(string) ([]string, error) {
	return nil, fmt.Errorf("unexpected play")
}
func (e *filesTestEngine) DownloadFiles(string) ([]downloader.DownloadedFile, error) {
	return e.files, nil
}

func TestUIDownloadFilesDialogShowsEntriesAndActions(t *testing.T) {
	s := uiFixture(t, "downloads")
	s.Downloads = s.Downloads[2:3]
	played, copied := "", ""
	s.Engine = &filesTestEngine{files: []downloader.DownloadedFile{
		{Path: `C:\Downloads\Dipper\release\video.mkv`, Size: 1024},
		{Path: `C:\Downloads\Dipper\release\subs\字幕.ass`, Size: 2048},
	}}
	s.PlayFile = func(path string) error { played = path; return nil }
	s.CopyText = func(text string) { copied = text }
	updates := make(chan func(), 4)
	s.Update = func(fn func()) { updates <- fn }
	tt := newTestUI(t, s.view, 1320, 860)
	uiClick(t, tt, "查看文件")
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for len(s.Files) == 0 {
		select {
		case fn := <-updates:
			fn()
		case <-deadline.C:
			t.Fatal("file list did not load")
		}
	}
	tt.Frame()
	uiRequireText(t, tt, "video.mkv", "字幕.ass", "复制路径", "播放此文件")
	uiClick(t, tt, `播放此文件 C:\Downloads\Dipper\release\video.mkv`)
	for s.Busy {
		select {
		case fn := <-updates:
			fn()
		case <-deadline.C:
			t.Fatal("file playback did not settle")
		}
	}
	tt.Frame()
	if played != `C:\Downloads\Dipper\release\video.mkv` {
		t.Fatalf("played %q, want the mkv file", played)
	}
	uiClick(t, tt, "复制路径")
	if copied != `C:\Downloads\Dipper\release\video.mkv` {
		t.Fatalf("copied %q, want the mkv path", copied)
	}
}

func TestUIDownloadFilesEntryHiddenBeforeFinish(t *testing.T) {
	s := uiFixture(t, "downloads")
	s.Downloads = s.Downloads[:1]
	s.Engine = &filesTestEngine{}
	s.CopyText = func(string) {}
	tt := newTestUI(t, s.view, 1320, 860)
	if _, ok := tt.Find("查看文件"); ok {
		t.Fatal("a downloading task must not offer 查看文件")
	}
}
func TestUIDownloadOffersNoPlayButtonBeforeFinish(t *testing.T) {
	s := uiFixture(t, "downloads")
	s.Downloads = s.Downloads[:1]
	s.PlayFile = func(string) error { return nil }
	tt := newTestUI(t, s.view, 1320, 860)
	if _, ok := tt.Find("播放"); ok {
		t.Fatal("a downloading task must not offer 播放")
	}
	s.Downloads[0].Progress = 1
	s.Downloads[0].Failed = true
	tt.Frame()
	if _, ok := tt.Find("播放"); ok {
		t.Fatal("a failed task must not offer 播放")
	}
}

func TestUICompletedPausedDownloadCanResume(t *testing.T) {
	s := uiFixture(t, "downloads")
	s.Downloads = s.Downloads[2:3]
	s.Downloads[0].Paused = true
	tt := newTestUI(t, s.view, 1320, 860)
	uiRequireText(t, tt, "100%", "已暂停")
	if _, ok := tt.Find("继续"); !ok {
		t.Fatal("completed paused task must retain its resume action")
	}
	if _, ok := tt.Find("停止分享"); ok {
		t.Fatal("stop seeding must not replace resume while paused")
	}
	uiClick(t, tt, "继续")
	if !s.Downloads[0].Paused {
		t.Fatal("resume must delegate to the engine instead of changing fixture state")
	}
	s.Downloads[0].Paused = false
	tt.Frame()
	uiRequireText(t, tt, "已完成，分享中", "停止分享")
	if _, ok := tt.Find("继续"); ok {
		t.Fatal("resumed task still shows the paused action")
	}
}

func TestUISettingsBusyDisablesChangesAndQuit(t *testing.T) {
	for _, height := range []int{720, 860} {
		t.Run(strconv.Itoa(height), func(t *testing.T) {
			s := uiFixture(t, "settings")
			s.Busy = true
			picked, quit := false, false
			s.PickFolder = func() { picked = true }
			s.Quit = func() { quit = true }
			tt := newTestUI(t, s.view, 1320, height)
			uiClick(t, tt, "选择文件夹")
			before := s.ReduceEffects
			uiClick(t, tt, "减少动态效果")
			uiScrollTo(t, tt, windowText.quit)
			uiClick(t, tt, windowText.quit)
			if picked || quit || before != s.ReduceEffects || s.SaveError != "" {
				t.Fatal("busy settings invoked an operation")
			}
		})
	}
}

func TestUISettingsProxyModesAndCustomAddress(t *testing.T) {
	s := uiFixture(t, "settings")
	tt := newTestUI(t, s.view, 1320, 860)
	uiScrollTo(t, tt, "自定义")
	uiRequireText(t, tt, "网络与代理", "代理", "跟随系统代理：http://127.0.0.1:7897", "自动", "关闭", "自定义")

	uiClick(t, tt, "关闭")
	if s.ProxyMode != 1 || s.ProxyURL != "" {
		t.Fatalf("direct mode = %d, address = %q", s.ProxyMode, s.ProxyURL)
	}

	uiClick(t, tt, "自定义")
	if s.ProxyMode != 2 {
		t.Fatalf("custom mode = %d", s.ProxyMode)
	}
	uiRequireText(t, tt, "代理地址")
	uiScrollTo(t, tt, "代理地址")
	if rect, ok := tt.Find("代理地址"); ok {
		tt.ClickAt(rect.X+rect.W/2, rect.Y+rect.H/2)
	}
	tt.Type("127.0.0.1:7897")
	if s.ProxyURL != "127.0.0.1:7897" {
		t.Fatalf("typed address = %q", s.ProxyURL)
	}
}

func TestUISettingsSeedDurationSavesAndUpdatesCopy(t *testing.T) {
	s := uiFixture(t, "settings")
	tt := newTestUI(t, s.view, 1320, 860)
	s.TransferLimits.duration.value = "37"
	tt.Frame()
	uiScrollTo(t, tt, "保存限额")
	uiClick(t, tt, "保存限额")
	if s.Seed != "37 分钟" {
		t.Fatalf("seed choice = %q", s.Seed)
	}
	uiRequireText(t, tt, "分享率达到 1:1 或分享满 37 分钟后停止分享。")
	uiScrollTo(t, tt, "分享时长不限")
	uiClick(t, tt, "分享时长不限")
	uiScrollTo(t, tt, "保存限额")
	uiClick(t, tt, "保存限额")
	uiRequireText(t, tt, "分享率达到 1:1 后停止分享。")
	// The download page must reflect the same choice through seedStopRule.
	s.Page = "downloads"
	tt.Frame()
	uiRequireText(t, tt, "分享率达到 1:1 后停止分享")
}
func TestUISeedStopRuleFollowsDownloadsPage(t *testing.T) {
	s := uiFixture(t, "downloads")
	s.Downloads = s.Downloads[2:3]
	s.Seed = "不限时长"
	tt := newTestUI(t, s.view, 1320, 860)
	uiRequireText(t, tt, "分享率达到 1:1 后停止分享")
	s.Seed = "30 分钟"
	s.SeedRatio = "2:1"
	tt.Frame()
	uiRequireText(t, tt, "分享率达到 2:1 或分享满 30 分钟后停止分享")
}

func TestUISeedStopRuleWithoutLimitsSaysSo(t *testing.T) {
	s := uiFixture(t, "downloads")
	s.Downloads = s.Downloads[2:3]
	s.Seed = "不限时长"
	s.SeedRatio = "不限"
	tt := newTestUI(t, s.view, 1320, 860)
	uiRequireText(t, tt, "不会自动停止分享。")
}

func TestUISettingsShowSeedAdvancedOptions(t *testing.T) {
	s := uiFixture(t, "settings")
	tt := newTestUI(t, s.view, 1320, 860)
	uiScrollTo(t, tt, "分享率上限")
	uiRequireText(t, tt, "分享率上限", "分享率上限不限", "保存限额")
	if s.SeedRatio != "1:1" {
		t.Fatalf("default seed ratio = %q, want 1:1", s.SeedRatio)
	}
}

func TestUIRenderFixtureShowsNoFailures(t *testing.T) {
	s := uiRenderFixture()
	for _, sub := range s.Subscriptions {
		if sub.CheckFailed || sub.LastError != "" {
			t.Fatalf("render fixture follow %q carries a failure: %+v", sub.ID, sub)
		}
	}
	for _, download := range s.Downloads {
		if download.Failed || download.Error != "" {
			t.Fatalf("render fixture download %q carries a failure: %+v", download.ID, download)
		}
	}
	for _, page := range []string{"browse", "following", "downloads"} {
		s.Page = page
		tt := newTestUI(t, s.view, 1320, 860)
		tt.Frame()
		for _, text := range tt.Texts() {
			if text == "检查失败" || text == "重试检查" || text == "失败 1" || text == "失败 2" {
				t.Errorf("%s screenshot shows a failure mark: %q", page, text)
			}
		}
	}
}

func TestUIRenderScreensOffline(t *testing.T) {
	dir := t.TempDir()
	if err := renderScreens(dir); err != nil {
		t.Fatal(err)
	}
	var previous []byte
	for _, name := range []string{"01-browse", "02-filter", "03-following", "04-downloads", "05-settings", "06-source-error", "07-backfill", "08-close-window", "11-view-resources", "13-episode-library", "12-seed-settings"} {
		data, err := os.ReadFile(filepath.Join(dir, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := png.DecodeConfig(bytes.NewReader(data))
		if err != nil || cfg.Width != 1320 || cfg.Height != 860 {
			t.Fatalf("invalid %s image: %+v %v", name, cfg, err)
		}
		if bytes.Equal(previous, data) {
			t.Fatalf("%s repeated the previous page", name)
		}
		previous = data
	}
	for _, screen := range []struct {
		name          string
		width, height int
	}{
		{"27-download-file-conflict", 1320, 860},
		{"27-download-file-conflict-narrow", 1040, 720},
		{"27-download-file-conflict-large-text", 1040, 720},
		{"27-download-file-conflict-large-text-detail", 1040, 720},
		{"28-episode-file-conflict", 1320, 860},
		{"28-episode-file-conflict-narrow", 1040, 720},
		{"28-episode-file-conflict-large-text", 1040, 720},
		{"29-file-conflict-removal", 1320, 860},
		{"29-file-conflict-removal-narrow", 1040, 720},
		{"29-file-conflict-removal-large-text", 1040, 720},
	} {
		for _, theme := range []string{"", "-dark"} {
			name := screen.name + theme + ".png"
			data, err := os.ReadFile(filepath.Join(dir, name))
			if err != nil {
				t.Fatal(err)
			}
			cfg, err := png.DecodeConfig(bytes.NewReader(data))
			if err != nil || cfg.Width != screen.width || cfg.Height != screen.height {
				t.Fatalf("invalid %s image: %+v %v", name, cfg, err)
			}
		}
	}
}

func countPixels(tt *ui.Tester, x0, y0, x1, y1 int, match func(r, g, b int) bool) int {
	img := tt.Image()
	b := img.Bounds()
	n := 0
	for y := max(y0, b.Min.Y); y < min(y1, b.Max.Y); y++ {
		for x := max(x0, b.Min.X); x < min(x1, b.Max.X); x++ {
			cr, cg, cb, _ := img.At(x, y).RGBA()
			if match(int(cr>>8), int(cg>>8), int(cb>>8)) {
				n++
			}
		}
	}
	return n
}

func isWarmStoneMark(r, g, b int) bool {
	return r >= 120 && r <= 124 && g >= 113 && g <= 117 && b >= 102 && b <= 106
}

// The bird mark replaced the letter-D placeholders: no bare "D" text node
// remains, the sidebar chip shows the ink bird on a Xuan-paper tile rather than
// a solid ink square, drawn large enough to read next to the wordmark, and a
// cover-less card shows the transparent stone bird mark rather than a letter.
func TestUIBrandMarkReplacesLetterPlaceholders(t *testing.T) {
	s := uiFixture(t, "browse")
	s.Catalog[0].Cover = ""
	tt := newTestUI(t, s.view, 1320, 860)
	if slices.Contains(tt.Texts(), "D") {
		t.Errorf("bare D placeholder still rendered; texts=%q", tt.Texts())
	}
	word, ok := tt.Find("Dipper")
	if !ok {
		t.Fatal("wordmark missing")
	}
	chip := countPixels(tt, int(word.X)-56, int(word.Y)-12, int(word.X)-10, int(word.Y+word.H)+12, func(r, g, b int) bool {
		return max(r, g, b) < 60
	})
	if chip < 150 || chip > 700 {
		t.Errorf("sidebar chip ink pixels = %d; want the bird at reading scale on a tile, not a solid square (150-700)", chip)
	}
	title, ok := tt.Find("星海旅记")
	if !ok {
		t.Fatal("cover-less card title missing")
	}
	if n := countPixels(tt, int(title.X)-20, int(title.Y)-210, int(title.X)+140, int(title.Y)-8, isWarmStoneMark); n < 300 {
		t.Errorf("cover fallback mark pixels = %d; want the bird mark (>=300)", n)
	}
}

// A cover whose load is in flight shows the loading indicator: the card says it
// is loading and the bird fallback waits for a cover that truly has none.
func TestUICoverInFlightShowsLoadingIndicator(t *testing.T) {
	s := uiFixture(t, "browse")
	url := s.Catalog[0].Cover
	saved := covers[url]
	delete(covers, url)
	t.Cleanup(func() {
		if saved != nil {
			covers[url] = saved
		}
	})
	tt := newTestUI(t, s.view, 1320, 860)
	if _, ok := tt.Find("正在加载封面"); !ok {
		t.Fatal("in-flight cover shows no loading indicator")
	}
	title, ok := tt.Find("星海旅记")
	if !ok {
		t.Fatal("card title missing")
	}
	if n := countPixels(tt, int(title.X)-20, int(title.Y)-210, int(title.X)+140, int(title.Y)-8, isWarmStoneMark); n != 0 {
		t.Errorf("bird fallback painted over a loading cover (%d mark pixels)", n)
	}
}

func TestUIResourcePreviewSortsByEpisode(t *testing.T) {
	s := uiFixture(t, "detail")
	s.ResourceList = []Resource{
		{ID: "ep-10", Title: "[回归测试组甲] 星海旅记 - 10 [1080p][简日内嵌].mkv", Episode: "10", Published: "2025-06-09 21:30"},
		{ID: "ep-02", Title: "[回归测试组甲] 星海旅记 - 02 [1080p][简日内嵌].mkv", Episode: "02", Published: "2025-04-14 21:30"},
		{ID: "ep-none", Title: "[回归测试组甲] 星海旅记 特别篇 [1080p][简日内嵌].mkv", Published: "2025-04-07 21:30"},
		{ID: "ep-01", Title: "[回归测试组甲] 星海旅记 - 01 [1080p][简日内嵌].mkv", Episode: "01", Published: "2025-04-07 21:30"},
		{ID: "ep-35", Title: "[回归测试组甲] 星海旅记 - 3.5 [1080p][简日内嵌].mkv", Episode: "3.5", Published: "2025-05-07 21:30"},
	}
	tt := newTestUI(t, s.view, 1320, 860)
	position := func(label string) int {
		for i, text := range tt.Texts() {
			if text == label {
				return i
			}
		}
		t.Fatalf("preview is missing %q", label)
		return -1
	}
	labels := []string{"第 1 集", "第 2 集", "第 3.5 集", "第 10 集", "未识别集数"}
	previous := -1
	for _, label := range labels {
		position := position(label)
		if position <= previous {
			t.Fatalf("preview rows are not in episode order: %q landed after %d", label, previous)
		}
		previous = position
	}
}

func TestUIDownloadNavCallsOutFailures(t *testing.T) {
	s := uiFixture(t, "browse")
	for i := range s.Downloads {
		s.Downloads[i].Failed = false
		s.Downloads[i].Error = ""
	}
	tt := newTestUI(t, s.view, 1320, 860)
	uiRequireText(t, tt, "3")
	s.Downloads[0].Failed = true
	s.Downloads[2].Failed = true
	broken := newTestUI(t, s.view, 1320, 860)
	uiRequireText(t, broken, "2 失败")
}

func TestUIResourceRowShowsStoppedTransfer(t *testing.T) {
	s := uiFixture(t, "detail")
	s.Downloads[0].Stopped = true
	tt := newTestUI(t, s.view, 1320, 860)
	uiRequireText(t, tt, "已停止")
	if tt.HasText("下载中 43%") {
		t.Fatal("stopped transfer still shows live progress on the resource row")
	}
}

func TestUIProjectionSkipsStoppedTransferForActiveMarker(t *testing.T) {
	s := uiFixture(t, "following")
	// project reads the previous s.Downloads while rebuilding them, so seed
	// the stale view with the stopped transfer exactly as a live refresh would.
	s.Downloads = []Download{{ID: "task-x", AnimeID: "render-1", Progress: .4, Stopped: true}}
	s.project(core.State{
		Subscriptions: []core.Subscription{{ID: "sub-x", Anime: core.Anime{ID: "render-1"}, Group: core.Group{ID: "g1", Name: "组"}}},
		Tasks:         []core.TaskRecord{{Task: core.DownloadTask{Hash: "task-x", AnimeID: "render-1", Resource: core.Resource{Title: "星海旅记 - 01"}, Directory: `C:Downloads`}}},
	}, []downloader.Snapshot{{ID: "task-x", ManuallyStopped: true, TotalBytes: 100, CompletedBytes: 40, Progress: .4}})
	if len(s.Subscriptions) != 1 || s.Subscriptions[0].ID != "sub-x" {
		t.Fatalf("projection lost the subscription: %+v", s.Subscriptions)
	}
	if s.Subscriptions[0].Active {
		t.Fatal("stopped transfer marks the follow as downloading")
	}
	if len(s.Downloads) != 1 || !s.Downloads[0].Stopped {
		t.Fatalf("stopped state was not projected: %+v", s.Downloads)
	}
}

type resumeAllTestEngine struct {
	playTestEngine
	resumed []string
}

func (e *resumeAllTestEngine) Resume(id string) error {
	e.resumed = append(e.resumed, id)
	return nil
}

func TestUIDownloadsPauseAllIgnoresStoppedTransfers(t *testing.T) {
	s := uiFixture(t, "downloads")
	s.Downloads[1].Failed = true
	s.Downloads[1].Error = "连接超时，请重试"
	s.Downloads[0].Stopped = true
	s.Downloads = append(s.Downloads, Download{ID: "finished-paused", Progress: 1, Stopped: true, Paused: true})
	engine := &resumeAllTestEngine{}
	s.Engine = engine
	updates := make(chan func(), 4)
	s.Update = func(fn func()) { updates <- fn }
	tt := newTestUI(t, s.view, 1320, 860)
	uiRequireText(t, tt, "继续全部下载（1）")
	uiClick(t, tt, "继续全部下载（1）")
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for {
		var update func()
		select {
		case update = <-updates:
		case <-deadline.C:
			t.Fatal("resume-all never completed")
		}
		// Executing the completion callback synchronizes with the action
		// goroutine; only then may the recorded IDs be read.
		update()
		if s.SaveError != "" || len(engine.resumed) > 0 {
			break
		}
	}
	if !slices.Equal(engine.resumed, []string{"render-download-1"}) {
		t.Fatalf("resume-all resumed %v, want the stopped transfer", engine.resumed)
	}
}

func TestUIDownloadsFilterResetSurvivesEmptyFilter(t *testing.T) {
	s := uiFixture(t, "downloads")
	s.DownloadScroll = ui.ScrollState{Y: 400}
	s.DownloadFilter = downloadsPaused
	tt := newTestUI(t, s.view, 1320, 860)
	uiClick(t, tt, "查看全部下载")
	if s.DownloadFilter != downloadsAll {
		t.Fatal("return-to-all click did not apply")
	}
	if s.DownloadScroll.X != 0 || s.DownloadScroll.Y != 0 {
		t.Fatalf("scroll was not reset through the empty filter: %+v", s.DownloadScroll)
	}
}

type gatedFilesEngine struct {
	playTestEngine
	gates map[string]chan struct{}
	calls chan string
	files map[string][]downloader.DownloadedFile
}

func (e *gatedFilesEngine) DownloadFiles(id string) ([]downloader.DownloadedFile, error) {
	e.calls <- id
	<-e.gates[id]
	return e.files[id], nil
}

func TestUIFilesDialogScopesResultsToTask(t *testing.T) {
	s := uiFixture(t, "downloads")
	first, second := s.Downloads[2], s.Downloads[2]
	first.ID, second.ID = "files-a", "files-b"
	s.Downloads = []Download{first, second}
	engine := &gatedFilesEngine{
		gates: map[string]chan struct{}{
			"files-a": make(chan struct{}),
			"files-b": make(chan struct{}),
		},
		calls: make(chan string, 2),
		files: map[string][]downloader.DownloadedFile{
			"files-a": {{Path: `C:\Downloads\first.mkv`, Size: 1}},
			"files-b": {{Path: `C:\Downloads\second.mkv`, Size: 2}},
		},
	}
	s.Engine = engine
	s.PlayFile = func(string) error { return nil }
	updates := make(chan func(), 8)
	s.Update = func(fn func()) { updates <- fn }
	tt := newTestUI(t, s.view, 1320, 860)
	uiClick(t, tt, "查看文件")
	if got := <-engine.calls; got != "files-a" {
		t.Fatalf("first open requested %q, want files-a", got)
	}
	s.openFiles(1)
	if got := <-engine.calls; got != "files-b" {
		t.Fatalf("second open requested %q, want files-b", got)
	}
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	close(engine.gates["files-b"])
	for len(s.Files) == 0 {
		select {
		case fn := <-updates:
			fn()
		case <-deadline.C:
			t.Fatal("second task's file list never applied")
		}
	}
	if s.Files[0].Path != `C:\Downloads\second.mkv` {
		t.Fatalf("dialog shows %q, want the second task's file", s.Files[0].Path)
	}
	close(engine.gates["files-a"])
	for {
		select {
		case fn := <-updates:
			fn()
			if s.Files[0].Path != `C:\Downloads\second.mkv` {
				t.Fatalf("stale first-task result overwrote the dialog: %q", s.Files[0].Path)
			}
			return
		case <-deadline.C:
			t.Fatal("stale first-task result never arrived")
		}
	}
}

func TestUIFilesDialogClearsStaleEntriesOnOpen(t *testing.T) {
	s := uiFixture(t, "downloads")
	first, second := s.Downloads[2], s.Downloads[2]
	first.ID, second.ID = "files-a", "files-b"
	s.Downloads = []Download{first, second}
	engine := &gatedFilesEngine{
		gates: map[string]chan struct{}{
			"files-a": make(chan struct{}),
			"files-b": make(chan struct{}),
		},
		calls: make(chan string, 2),
		files: map[string][]downloader.DownloadedFile{
			"files-a": {{Path: `C:\Downloads\first.mkv`, Size: 1}},
			"files-b": {{Path: `C:\Downloads\second.mkv`, Size: 2}},
		},
	}
	s.Engine = engine
	s.PlayFile = func(string) error { return nil }
	updates := make(chan func(), 8)
	s.Update = func(fn func()) { updates <- fn }
	t.Cleanup(func() {
		close(engine.gates["files-a"])
		select {
		case fn := <-updates:
			fn()
		case <-time.After(5 * time.Second):
		}
	})
	tt := newTestUI(t, s.view, 1320, 860)
	s.openFiles(1)
	if got := <-engine.calls; got != "files-b" {
		t.Fatalf("first open requested %q, want files-b", got)
	}
	close(engine.gates["files-b"])
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for len(s.Files) == 0 {
		select {
		case fn := <-updates:
			fn()
		case <-deadline.C:
			t.Fatal("file list did not load")
		}
	}
	tt.Frame()
	uiRequireText(t, tt, "second.mkv")
	s.openFiles(0)
	if got := <-engine.calls; got != "files-a" {
		t.Fatalf("second open requested %q, want files-a", got)
	}
	if len(s.Files) != 0 {
		t.Fatalf("previous task's entries stayed during loading: %v", s.Files)
	}
}

func TestUIFilesDialogEmptyResultIsTerminal(t *testing.T) {
	s := uiFixture(t, "downloads")
	s.Downloads = s.Downloads[2:3]
	s.Engine = &filesTestEngine{files: []downloader.DownloadedFile{}}
	s.PlayFile = func(string) error { return nil }
	updates := make(chan func(), 4)
	s.Update = func(fn func()) { updates <- fn }
	tt := newTestUI(t, s.view, 1320, 860)
	uiClick(t, tt, "查看文件")
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	select {
	case fn := <-updates:
		fn()
	case <-deadline.C:
		t.Fatal("empty result never applied")
	}
	tt.Frame()
	if tt.HasText("正在读取文件") {
		t.Fatal("an empty file list must not leave the dialog loading forever")
	}
	uiRequireText(t, tt, "没有找到文件，可能已被移动或删除。")
}

func TestUIResourceTagOpensFilterPopover(t *testing.T) {
	s := uiFixture(t, "detail")
	tt := newTestUI(t, func(c *ui.Context) { s.tagChip(c, "tag-render-resource-3-1", "CHS") }, 420, 320)
	uiClick(t, tt, "筛选 CHS")
	uiRequireText(t, tt, "筛选「CHS」", "只要含「CHS」的", "不要含「CHS」的")
	uiClick(t, tt, "只要含「CHS」的")
	if !slices.Contains(s.Rule.All, "CHS") {
		t.Fatalf("tag popover did not add the rule: %+v", s.Rule)
	}
}
