package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/steampixel007/Dipper/internal/core"
	"github.com/steampixel007/Dipper/internal/source"
)

func TestSubtitlePreferenceSettings(t *testing.T) {
	s := uiFixture(t, "settings")
	s.setVersionLanguage(core.SubtitleTraditional)
	tt := newTestUI(t, s.view, 1320, 860)
	uiScrollTo(t, tt, "设置字幕语言顺序")
	uiClick(t, tt, "设置字幕语言顺序")
	for _, language := range []string{"繁体", "简体", "英文"} {
		uiScrollTo(t, tt, "添加字幕语言")
		uiClick(t, tt, "添加字幕语言")
		uiClick(t, tt, language)
	}
	uiScrollTo(t, tt, "上移简体")
	uiClick(t, tt, "上移简体")
	uiScrollTo(t, tt, "移除英文")
	uiClick(t, tt, "移除英文")
	uiRequireText(t, tt, "简体 → 繁体")

	reopened := newState(s.ConfigDir)
	reopened.Source = source.New(source.DefaultOrigin)
	if err := reopened.loadPreferences(); err != nil {
		t.Fatal(err)
	}
	rows := append(subtitlePreferenceRows("简体", "720p", 7), subtitlePreferenceRows("繁体", "1080p", 8)...)
	reopened.prepareAnimeDetail("42", "browse")
	reopened.setHistory(rows)
	if version := reopened.Rule.Version; version == nil || version.Language != core.SubtitleSimplified {
		t.Fatalf("reopened recommendation = %+v, want Simplified", version)
	}
	reopened.setVersionLanguage(core.SubtitleTraditional)
	if version := reopened.Rule.Version; version == nil || version.Language != core.SubtitleTraditional {
		t.Fatalf("explicit language filter selected %+v, want Traditional", version)
	}
	reopened.prepareAnimeDetail("43", "browse")
	reopened.setHistory(rows)
	if version := reopened.Rule.Version; version == nil || version.Language != core.SubtitleSimplified {
		t.Fatalf("next title inherited explicit filter, selected %+v", version)
	}
}

func TestSubtitlePreferenceRanksActualVersions(t *testing.T) {
	for _, test := range []struct {
		name   string
		simple int
		want   core.SubtitleLanguage
		group  int
	}{
		{"one episode behind", 7, core.SubtitleSimplified, 1},
		{"two episodes behind", 6, core.SubtitleTraditional, 0},
		{"one episode available", 1, core.SubtitleTraditional, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := groupDefaultState(t)
			s.Source = source.New(source.DefaultOrigin)
			path := filepath.Join(s.ConfigDir, "preferences.json")
			if err := os.WriteFile(path, []byte(`{"SubtitleLanguages":["simplified","traditional"]}`), 0600); err != nil {
				t.Fatal(err)
			}
			if err := s.loadPreferences(); err != nil {
				t.Fatal(err)
			}
			traditional := subtitlePreferenceRows("繁体", "1080p", 8)
			simplified := subtitlePreferenceRows("简体", "720p", test.simple)
			s.Groups = []string{"风车", "星海"}
			s.GroupPreviews = [][]source.Resource{traditional, simplified}
			s.GroupCounts = []int{len(traditional), len(simplified)}
			if group := s.bestDefaultGroup(); group != test.group {
				t.Errorf("recommended group = %d, want %d", group, test.group)
			}

			mixed := append(traditional, simplified...)
			s.GroupPreviews[0], s.GroupCounts[0] = mixed, len(mixed)
			versions, best := s.groupPreviewSortedVersions(0)
			if best != 0 || versions[best].Language != test.want {
				t.Errorf("preview recommended index %d from %+v, want %v first", best, versions, test.want)
			}
			s.setHistory(mixed)
			if version := s.Rule.Version; version == nil || version.Language != test.want {
				t.Errorf("history recommended %+v, want %v", version, test.want)
			}
		})
	}
}

func TestSubtitlePreferenceMatchesHighestLanguageInMultilingualRelease(t *testing.T) {
	s := groupDefaultState(t)
	s.Source = source.New(source.DefaultOrigin)
	path := filepath.Join(s.ConfigDir, "preferences.json")
	if err := os.WriteFile(path, []byte(`{"SubtitleLanguages":["english","japanese","traditional","simplified"]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := s.loadPreferences(); err != nil {
		t.Fatal(err)
	}
	traditional := subtitlePreferenceRows("繁体", "1080p", 8)
	japanese := subtitlePreferenceRows("日文字幕", "720p", 8)
	multilingual := subtitlePreferenceRows("简体字幕][英文字幕", "480p", 7)
	s.Groups = []string{"风车", "星海", "蓝天"}
	s.GroupPreviews = [][]source.Resource{traditional, japanese, multilingual}
	s.GroupCounts = []int{len(traditional), len(japanese), len(multilingual)}
	s.selectDefaultGroup()
	if version := s.Rule.Version; s.Group != 2 || version == nil || version.Language != core.SubtitleSimplified|core.SubtitleEnglish {
		t.Fatalf("group %d recommended %+v, want the version with English and Simplified subtitles", s.Group, version)
	}

	s.setHistory(append(append(traditional, japanese...), multilingual...))
	if version := s.Rule.Version; version == nil || version.Language&core.SubtitleEnglish == 0 {
		t.Fatalf("history recommended %+v, want English first", version)
	}
}

func TestSubtitlePreferenceUsesSameCoverageAcrossGroups(t *testing.T) {
	s := groupDefaultState(t)
	s.SubtitleLanguages = parseSubtitleLanguageOrder([]string{"simplified", "traditional", "english"})
	s.Groups = []string{"风车", "星海"}
	mixed := append(subtitlePreferenceRows("简体", "1080p", 6), subtitlePreferenceRows("繁体", "720p", 7)...)
	english := subtitlePreferenceRows("英文字幕", "1080p", 8)
	s.GroupPreviews = [][]source.Resource{mixed, english}
	s.GroupCounts = []int{len(mixed), len(english)}
	s.selectDefaultGroup()
	if version := s.Rule.Version; s.Group != 0 || version == nil || version.Language != core.SubtitleTraditional {
		t.Fatalf("selected group %d and version %+v, want Traditional with seven episodes", s.Group, version)
	}
	versions, best := s.groupPreviewSortedVersions(s.Group)
	if best != 0 || versions[best].Language != core.SubtitleTraditional {
		t.Fatalf("preview selected index %d from %+v, want Traditional first", best, versions)
	}
	s.chooseGroup(1)
	s.chooseGroup(0)
	if version := s.Rule.Version; s.Group != 0 || version == nil || version.Language != core.SubtitleTraditional {
		t.Fatalf("choosing the recommended group selected %+v, want the same Traditional version as its preview", version)
	}

	s.setSubtitleLanguageOrder(parseSubtitleLanguageOrder([]string{"english", "traditional", "simplified"}))
	if group := s.bestDefaultGroup(); group != 1 {
		t.Errorf("reordered preference kept stale recommended group %d, want 1", group)
	}
	versions, best = s.groupPreviewSortedVersions(0)
	if best != 0 || versions[best].Language != core.SubtitleTraditional {
		t.Errorf("preview after reorder selected index %d from %+v, want Traditional first", best, versions)
	}
}

func TestSubtitlePreferenceFailedSaveKeepsPreviousOrder(t *testing.T) {
	s := uiFixture(t, "settings")
	s.ConfigDir = filepath.Join(s.ConfigDir, "missing")
	s.SubtitleLanguages = parseSubtitleLanguageOrder([]string{"traditional", "simplified"})
	s.showSubtitleLanguageOrder = true
	tt := newTestUI(t, s.view, 1320, 860)
	uiScrollTo(t, tt, "上移简体")
	uiClick(t, tt, "上移简体")
	uiRequireText(t, tt, "繁体 → 简体")
	if s.SaveError == "" {
		t.Fatal("failed save did not report an error")
	}
}

func subtitlePreferenceRows(language, resolution string, episodes int) []source.Resource {
	var rows []source.Resource
	for ep := 1; ep <= episodes; ep++ {
		rows = append(rows, source.Resource{
			ID:    fmt.Sprintf("%s-%d", resolution, ep),
			Title: fmt.Sprintf("[风车] 柯南 [%02d][%s][%s][MP4]", ep, resolution, language),
		})
	}
	return rows
}
