package main

import (
	"testing"

	"github.com/steampixel007/Dipper/internal/core"
	"github.com/steampixel007/Dipper/internal/downloader"
	"github.com/steampixel007/Dipper/internal/source"
)

func TestLocalSearchPreservesNormalizedTitlesAndRebuildsIndex(t *testing.T) {
	s := newState("")
	s.Year, s.Season = "2026", "春"
	s.setKnownAnime("a1", Anime{ID: "a1", Title: "葬送的芙莉莲"})
	s.setKnownAnime("a2", Anime{ID: "a2", Title: "迷宫饭"})

	got := s.localSearchMatches("芙莉莲")
	if len(got) != 1 || got[0].anime.ID != "a1" {
		t.Fatalf("initial localSearchMatches = %+v, want [a1]", got)
	}
	if len(s.searchNormalizedTitles) < 2 {
		t.Fatalf("expected searchNormalizedTitles populated, got %d", len(s.searchNormalizedTitles))
	}

	// Invalidating global search must preserve the normalized-title cache while
	// marking the flat search index dirty so new entries are immediately visible.
	s.setKnownAnime("a3", Anime{ID: "a3", Title: "葬送的芙莉莲 第二季"})
	if _, kept := s.searchNormalizedTitles["葬送的芙莉莲"]; !kept {
		t.Fatal("invalidateGlobalSearch wiped searchNormalizedTitles cache")
	}
	got = s.localSearchMatches("芙莉莲")
	if len(got) != 2 {
		t.Fatalf("updated localSearchMatches = %+v, want 2 matches", got)
	}
}

func TestLocalSearchPreservesAlternateTitlesAcrossSources(t *testing.T) {
	s := newState("")
	s.Year, s.Season = "2026", "春"
	s.Catalog = []Anime{{ID: "3141", Title: "葬送的芙莉莲 第二季", Day: 5}}
	s.cachedSeasonsLoaded = true
	s.cachedSeasonsLoadedDir = s.Dir
	s.cachedSeasonsLoadedOrigin = s.sourceOriginKey()
	s.cachedSeasons = []catalogSnapshot{{
		Key:  catalogKey{Origin: s.sourceOriginKey(), Year: 2025, Season: "秋"},
		Rows: []source.Anime{{ID: "3141", Title: "Frieren Legacy Title"}},
	}}

	byCurrent := s.localSearchMatches("芙莉莲")
	if len(byCurrent) != 1 || byCurrent[0].anime.ID != "3141" {
		t.Fatalf("search by current title = %+v, want [3141]", byCurrent)
	}
	byAlternate := s.localSearchMatches("Legacy")
	if len(byAlternate) != 1 || byAlternate[0].anime.ID != "3141" {
		t.Fatalf("search by historical alternate title = %+v, want [3141]", byAlternate)
	}
}

func TestBestDefaultGroupZeroAllocWhenCached(t *testing.T) {
	s := newState("")
	s.Groups = []string{"生肉组", "字幕组A"}
	s.GroupIDs = []string{"1", "2"}
	s.GroupCounts = []int{12, 12}
	s.GroupPreviews = [][]source.Resource{
		{{ID: "r1", Title: "[生肉组] Show - 01 [1080p].mp4", Size: 500 << 20}},
		{
			{ID: "r2", Title: "[字幕组A] Show - 01 [720p AVC][CHS].mp4", Size: 200 << 20},
			{ID: "r3", Title: "[字幕组A] Show - 01 [1080p HEVC][CHS].mkv", Size: 400 << 20},
		},
	}
	s.VersionLanguage = core.SubtitleSimplified
	s.VersionPriority = preferQuality

	if best := s.bestDefaultGroup(); best != 1 {
		t.Fatalf("bestDefaultGroup = %d, want 1", best)
	}
	allocs := testing.AllocsPerRun(50, func() {
		if best := s.bestDefaultGroup(); best != 1 {
			t.Fatalf("bestDefaultGroup = %d, want 1", best)
		}
	})
	if allocs > 0 {
		t.Fatalf("cached bestDefaultGroup allocated %.1f times, want 0", allocs)
	}
}

func TestDayNameAndCatalogYearsZeroAlloc(t *testing.T) {
	if got := dayName(3); got != "周三" {
		t.Fatalf("dayName(3) = %q, want 周三", got)
	}
	if years := catalogYears(); len(years) == 0 {
		t.Fatal("catalogYears returned empty")
	}
	dayAllocs := testing.AllocsPerRun(100, func() {
		if dayName(3) != "周三" {
			t.Fatal("unexpected dayName")
		}
	})
	if dayAllocs > 0 {
		t.Fatalf("dayName allocated %.1f times, want 0", dayAllocs)
	}
	yearAllocs := testing.AllocsPerRun(100, func() {
		if len(catalogYears()) == 0 {
			t.Fatal("empty catalogYears")
		}
	})
	if yearAllocs > 0 {
		t.Fatalf("catalogYears allocated %.1f times, want 0", yearAllocs)
	}
}

func TestCachedDownloadRowVersionSummaryRetainsLiveAndPrunesRemoved(t *testing.T) {
	s := newState(t.TempDir())
	h1 := "1111111111111111111111111111111111111111"
	h2 := "2222222222222222222222222222222222222222"
	title1 := "[Group] Show - 01 [1080p HEVC][CHS].mkv"
	title2 := "[Group] Show - 02 [720p AVC][CHT].mp4"
	stateTwo := core.State{
		Tasks: []core.TaskRecord{
			{Task: core.DownloadTask{Hash: h1, AnimeID: "a1", Resource: core.Resource{Title: title1}}},
			{Task: core.DownloadTask{Hash: h2, AnimeID: "a1", Resource: core.Resource{Title: title2}}},
		},
	}
	s.project(stateTwo, []downloader.Snapshot{{ID: h1}, {ID: h2}})

	v1 := s.cachedDownloadRowVersionSummary(s.Downloads[0])
	v2 := s.cachedDownloadRowVersionSummary(s.Downloads[1])
	if v1 == "" || v2 == "" || v1 == v2 {
		t.Fatalf("unexpected summaries: v1=%q v2=%q", v1, v2)
	}
	if len(s.parsedVersionSummaries) != 2 {
		t.Fatalf("parsedVersionSummaries len = %d, want 2", len(s.parsedVersionSummaries))
	}

	s.project(core.State{Tasks: stateTwo.Tasks[:1]}, []downloader.Snapshot{{ID: h1}})
	if _, kept := s.parsedVersionSummaries[title1]; !kept {
		t.Fatal("live task version summary was dropped on project()")
	}
	if _, stale := s.parsedVersionSummaries[title2]; stale {
		t.Fatal("removed task version summary was not pruned on project()")
	}
}
