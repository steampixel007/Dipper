package main

import (
	"maps"
	"reflect"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestGroupChangeKeyboardReturnsToVersion(t *testing.T) {
	s := uiFixture(t, "detail")
	s.Subscriptions, s.Downloads = nil, nil
	s.setupVersions()
	tt := newTestUI(t, s.view, 1040, 720)
	uiClick(t, tt, "更换")
	tt.Key(0, ui.KeyEscape)
	if s.ChoosingGroup || s.Page != "detail" || !tt.Focused("更换") {
		t.Fatal("Escape did not return from group selection to the version control")
	}
	uiClick(t, tt, "更换")
	tt.Key(s.backShortcut())
	if s.ChoosingGroup || s.Page != "detail" || !tt.Focused("更换") {
		t.Fatal("Back left the version setup while choosing a group")
	}
}

func TestVersionPickerReselectPreservesScroll(t *testing.T) {
	s := uiFixture(t, "detail")
	s.Subscriptions, s.Downloads = nil, nil
	s.setupVersions()
	s.ShowEpisodeDetails = true
	tt := newTestUI(t, s.view, 1040, 720)
	uiClick(t, tt, "更换")
	tt.Scroll(600, 460, 0, 60)
	tt.Frame()
	before := s.ResourceScroll.Y
	if before <= 0 {
		t.Fatal("version picker did not scroll")
	}
	uiClick(t, tt, versionCoreLabel(*s.Rule.Version))
	if s.ChoosingGroup || s.ResourceScroll.Y != before {
		t.Fatalf("reselecting the current version moved the viewport from %v to %v", before, s.ResourceScroll.Y)
	}
}

func TestGroupChangeCannotSubmitPreviousSelection(t *testing.T) {
	s, engine, updates, _ := submissionFixture(t, false)
	s.Groups = append(s.Groups, "其他字幕组")
	s.GroupIDs = append(s.GroupIDs, "other")
	s.GroupCounts = append(s.GroupCounts, 1)
	s.DownloadExistingChoice = true
	s.setupVersions()
	tt := newTestUI(t, s.view, 1320, 860)
	uiClick(t, tt, "下载全部 8 个资源")
	uiRequireText(t, tt, "下载并追番")
	uiClick(t, tt, "更换")
	uiClick(t, tt, "搜索字幕组")
	tt.Type("其他")
	uiRequireText(t, tt, "找到 1 / 2 个字幕组")
	if tt.HasText("下载并追番") {
		t.Error("the picker still offers to download the previous group")
	}
	s.commit()
	finishSubmission(t, s, updates)
	if len(submissionSnapshot(t, s).Subscriptions) != 0 || len(engine.submittedIDs()) != 0 {
		t.Fatal("the picker submitted the previous group")
	}
	uiClick(t, tt, "返回")
	uiClick(t, tt, "下载并追番")
	finishSubmission(t, s, updates)
	subs := submissionSnapshot(t, s).Subscriptions
	if len(subs) != 1 || subs[0].Group.ID != "submission-group" {
		t.Fatalf("cancel did not restore the original choice: %+v", subs)
	}
}

func TestUIGroupSearchSelectsOriginalSourceGroup(t *testing.T) {
	for _, appearance := range []string{appearanceLight, appearanceDark} {
		t.Run(appearance, func(t *testing.T) {
			state := uiFixture(t, "detail")
			state.Appearance, state.Group = appearance, -1
			state.Groups = []string{"ANi", "银色子弹字幕组", "LoliHouse", "幻樱字幕组"}
			state.GroupCounts = []int{3, -1, 0, 18}
			tester := newTestUI(t, state.view, 1120, 760)
			uiClick(t, tester, "搜索字幕组")
			tester.Type("幻樱")
			uiRequireText(t, tester, "找到 1 / 4 个字幕组", "18 条资源", "幻樱字幕组")
			if tester.HasText("选择字幕组 ANi") {
				t.Fatal("search did not remove nonmatching choices")
			}
			uiClick(t, tester, "选择字幕组 幻樱字幕组")
			if state.Group != 3 || state.GroupIDs[state.Group] != "render-group-4" || state.ChoosingGroup {
				t.Fatal("filtered group click selected the filtered index instead of the source group")
			}
			state.openAnime(state.Catalog[1].ID, "browse")
			if state.GroupSearch != "" {
				t.Fatal("opening another anime retained the previous subtitle-group search")
			}
		})
	}
}

func TestUIGroupSearchPreservesCurrentDraftAndRecovers(t *testing.T) {
	state := uiFixture(t, "detail")
	state.Groups[0] = "ANi"
	state.ChoosingGroup = true
	state.setWord("1080p", wordWant)
	state.ResourceScroll.Y = 80
	tester := newTestUI(t, state.view, 1320, 860)
	checked, rule, scroll := maps.Clone(state.Checked), cloneRule(state.Rule), state.ResourceScroll
	uiClick(t, tester, "搜索字幕组")
	tester.Type("  ａｎＩ  ")
	uiRequireText(t, tester, "找到 1 / 4 个字幕组", "选择字幕组 ANi", "3 条资源")
	if state.Group != 0 || !reflect.DeepEqual(state.Checked, checked) || !reflect.DeepEqual(state.Rule, rule) || !reflect.DeepEqual(state.ResourceScroll, scroll) {
		t.Fatal("searching changed the active group, rule, selection or resource scroll")
	}
	uiClick(t, tester, "选择字幕组 ANi")
	if state.ChoosingGroup || !reflect.DeepEqual(state.Checked, checked) || !reflect.DeepEqual(state.Rule, rule) || !reflect.DeepEqual(state.ResourceScroll, scroll) {
		t.Fatal("reselecting the current group reset the release draft or scroll position")
	}
	uiClick(t, tester, "更换")
	uiClick(t, tester, "清空搜索")
	uiRequireText(t, tester, "4 个字幕组", "选择字幕组 "+state.Groups[3])
	uiClick(t, tester, "搜索字幕组")
	tester.Type("不存在的字幕组")
	uiRequireText(t, tester, "找到 0 / 4 个字幕组", "没有找到这个字幕组。")
	uiClick(t, tester, "清空搜索")
	if state.GroupSearch != "" || state.Group != 0 || !reflect.DeepEqual(state.Checked, checked) || !reflect.DeepEqual(state.Rule, rule) {
		t.Fatal("clearing an empty search changed the current version draft")
	}
}

func TestUIGroupCountsDoNotInventMissingTotals(t *testing.T) {
	for _, counts := range [][]int{{0, -1, 23}, nil} {
		state := uiFixture(t, "detail")
		state.Group, state.GroupCounts = -1, counts
		tester := newTestUI(t, state.view, 1320, 860)
		uiRequireText(t, tester, "查看发布记录")
		if counts == nil {
			if tester.HasText("0 条资源") {
				t.Fatal("missing metadata was presented as an empty resource history")
			}
		} else {
			uiRequireText(t, tester, "0 条资源", "23 条资源")
			if tester.HasText("-1 条资源") {
				t.Fatal("truncated history was presented as a negative total")
			}
		}
	}
}

func TestUIGroupSearchRemainsClearableAfterListShrinks(t *testing.T) {
	for _, groups := range [][]string{{"ANi"}, nil} {
		state := uiFixture(t, "detail")
		state.Group, state.GroupSearch = -1, "之前搜索的字幕组"
		state.Groups = groups
		tester := newTestUI(t, state.view, 1120, 760)
		uiRequireText(t, tester, "没有找到这个字幕组。")
		uiClick(t, tester, "清空搜索")
		if state.GroupSearch != "" {
			t.Fatal("a reduced group list trapped the previous search")
		}
		if len(groups) == 1 {
			uiRequireText(t, tester, "选择字幕组 ANi")
		} else {
			uiRequireText(t, tester, "来源暂未提供字幕组。")
		}
	}
}
