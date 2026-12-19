package main

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/steampixel007/Dipper/internal/core"
)

func versionComparisonFixture(episodes int) *State {
	s := uiRenderFixture()
	s.Page = "detail"
	s.Subscriptions, s.Downloads = nil, nil
	s.ResourceList = nil
	for episode := 1; episode <= episodes; episode++ {
		for _, variant := range []string{"[1080p][简日内嵌][HEVC]", "[1080p][简日内嵌][HEVC][v2]", "[720p][CHS][AVC]"} {
			title := fmt.Sprintf("[回归测试组甲] 星海旅记 - %02d %s.mkv", episode, variant)
			version := core.ParseReleaseVersion(title)
			s.ResourceList = append(s.ResourceList, Resource{
				ID: fmt.Sprintf("resource-%d", len(s.ResourceList)), Title: title,
				Episode: fmt.Sprint(episode), MB: 486, Version: &version,
			})
		}
	}
	s.setupVersions()
	s.ShowEpisodeDetails = true
	return s
}

func BenchmarkUIVersionComparisonRebuild(b *testing.B) {
	uiTestImages.Do(loadImages)
	for _, episodes := range []int{24, 120, 240} {
		b.Run(fmt.Sprintf("%dEpisodes", episodes), func(b *testing.B) {
			s := versionComparisonFixture(episodes)
			tt := ui.NewTester(s.view, 1320, 860)
			tt.Advance(500 * time.Millisecond)
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				tt.Frame()
			}
		})
	}
}

func TestUIVersionComparisonRebuildAllocationsScaleWithList(t *testing.T) {
	uiTestImages.Do(loadImages)
	allocations := func(episodes int) float64 {
		s := versionComparisonFixture(episodes)
		tt := newTestUI(t, s.view, 1320, 860)
		tt.Advance(500 * time.Millisecond)
		if !tt.HasText("同集 2 条 · 更换") {
			t.Fatal("episode comparison does not show matching alternatives")
		}
		return testing.AllocsPerRun(3, tt.Frame)
	}
	small, large := allocations(120), allocations(240)
	t.Logf("frame allocations for 120 and 240 episodes: %.0f and %.0f", small, large)
	if large > 3*small {
		t.Fatalf("doubling the episode list more than tripled frame allocations: %.0f -> %.0f", small, large)
	}
}

func followingHistoryFixture(animeCount, episodes int) *State {
	s := uiRenderFixture()
	s.Page = "following"
	s.Subscriptions, s.Downloads = nil, nil
	for i := 0; i < animeCount; i++ {
		id := fmt.Sprintf("anime-%d", i)
		s.KnownAnime[id] = Anime{ID: id, Title: fmt.Sprintf("星海旅记 %d", i), Cover: s.Catalog[i%len(s.Catalog)].Cover}
		s.Subscriptions = append(s.Subscriptions, Subscription{
			ID: "sub-" + id, AnimeID: id, GroupName: "回归测试组甲",
			LastCompletedAt: time.Unix(int64((i*37)%animeCount), 0),
		})
		for episode := 1; episode <= episodes; episode++ {
			s.Downloads = append(s.Downloads, Download{
				ID: fmt.Sprintf("%s-%d", id, episode), AnimeID: id, Episode: fmt.Sprint(episode),
				Progress: 1, Watched: i%3 == 0 || episode <= episodes/2,
			})
		}
	}
	return s
}

func BenchmarkUIFollowingHistoryRebuild(b *testing.B) {
	uiTestImages.Do(loadImages)
	for _, count := range []int{24, 120} {
		b.Run(fmt.Sprintf("%dAnime", count), func(b *testing.B) {
			s := followingHistoryFixture(count, 48)
			tt := ui.NewTester(s.view, 1320, 860)
			tt.Advance(500 * time.Millisecond)
			b.ReportAllocs()
			b.ResetTimer()
			for b.Loop() {
				tt.Frame()
			}
		})
	}
}

func BenchmarkUIFollowingFilterTransition(b *testing.B) {
	uiTestImages.Do(loadImages)
	s := followingHistoryFixture(120, 48)
	tt := ui.NewTester(s.view, 1320, 860)
	tt.Advance(500 * time.Millisecond)
	b.ReportAllocs()
	for b.Loop() {
		for _, label := range []string{"待看 1920", "全部"} {
			if err := tt.Click(label); err != nil {
				b.Fatal(err)
			}
			tt.Advance(350 * time.Millisecond)
		}
	}
}

func TestUIFollowingSummariesTrackLiveDownloadsAndFallbacks(t *testing.T) {
	s := uiFixture(t, "following")
	s.Subscriptions = []Subscription{
		{ID: "first", AnimeID: "render-1", GroupName: "第一组"},
		{ID: "second", AnimeID: "render-1", GroupName: "第二组"},
		{ID: "fallback", AnimeID: "render-2", GroupName: "缓存组", Completed: 4, Unwatched: 2, LastWatchedEpisode: "02"},
	}
	s.Downloads = []Download{
		{AnimeID: "render-1", Episode: "01", Progress: 1, Watched: true},
		{AnimeID: "render-1", Episode: "03", Progress: 1},
		{AnimeID: "render-1", Episode: "04", Progress: 1, Failed: true},
		{AnimeID: "render-1", Episode: "05", Progress: .5},
		{AnimeID: "unfollowed", Episode: "01", Progress: 1},
	}
	tt := newTestUI(t, s.view, 1320, 860)
	uiRequireText(t, tt, "3 未看", "待看 3", "未看 1 集", "未看 2 集", "已完成 2 个下载", "已完成 4 个下载", "看到第 1 集", "看到第 2 集")

	s.Downloads[1].Watched = true
	s.Downloads[3].Progress = 1
	s.Downloads = append(s.Downloads, Download{AnimeID: "render-2", Episode: "06", Progress: 1})
	tt.Frame()
	uiRequireText(t, tt, "2 未看", "待看 2", "已完成 3 个下载", "已完成 1 个下载", "看到第 3 集")
	if tt.HasText("未看 2 集") || tt.HasText("已完成 4 个下载") {
		t.Fatal("following cards retained the old download summary after live downloads changed")
	}
}
