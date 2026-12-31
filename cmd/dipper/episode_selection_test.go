package main

import (
	"fmt"
	"slices"
	"testing"

	"github.com/steampixel007/Dipper/internal/source"
)

func TestUIMovieReleaseLabels(t *testing.T) {
	s, engine, updates, _ := submissionFixture(t, false)
	s.VersionSetup = true
	const title = "[Prejudice-Studio] 剧场版「BanG Dream! Ave Mujica prima aurora」"
	const quality = " [Bilibili WEB-DL 1080P AVC 8Bit AAC MP4][简体内嵌]"
	rows := []source.Resource{
		{ID: "guide", Title: title + "观影礼仪讲座剧场" + quality},
		{ID: "greeting", Title: title + "特别舞台问候" + quality},
		{ID: "film", Title: title + " 剧场版「BANG DREAM! AVE MUJICA PRIMA AURORA」 [Movie][Bilibili 1080P WEB-DL AVC 8Bit AAC MP4][简体内嵌]"},
	}
	for i := range rows {
		rows[i].Magnet = fmt.Sprintf("magnet:?xt=urn:btih:%040x", i+1)
	}
	rows[0].Size, rows[1].Size, rows[2].Size = 13_740_000, 959_660_000, 700_030_000
	s.setHistory(rows)
	if got := s.planSubmission().IDs; !slices.Equal(got, []string{"film"}) {
		t.Fatalf("default movie selection = %v, want only the feature", got)
	}
	tt := newTestUI(t, s.view, 1320, 1000)
	uiClick(t, tt, "自选集数 / 查看明细 (3) ▾")
	for _, label := range []string{"观影礼仪讲座", "特别舞台问候", "剧场版正片"} {
		if !slices.Contains(tt.Texts(), label) {
			t.Errorf("missing movie row label %q", label)
		}
	}
	if tt.HasText("未识别集数") {
		t.Fatal("movie release was presented as an unknown episode")
	}
	uiClick(t, tt, "选择 greeting")
	uiClick(t, tt, "下载并追番")
	finishSubmission(t, s, updates)
	if got := engine.submittedIDs(); !slices.Equal(got, []string{"greeting", "film"}) {
		t.Fatalf("submitted %v, want the feature and the selected greeting", got)
	}
}

func TestMovieDefaultVersion(t *testing.T) {
	s, _, _, _ := submissionFixture(t, false)
	s.setHistory([]source.Resource{
		{ID: "trailer", Title: "[组] 剧场版 星海旅记 [PV][2160P][简体]"},
		{ID: "unknown", Title: "[组] 剧场版 星海旅记 [1080P][简体]"},
		{ID: "bundle", Title: "[组] 剧场版 星海旅记 [Movie+SP][1080P][简体]"},
	})
	if got := s.planSubmission().IDs; !slices.Equal(got, []string{"bundle"}) {
		t.Fatalf("recommended selection = %v, want feature with extras", got)
	}
	s.setDownloadExisting(true)
	if got := s.planSubmission().IDs; !slices.Equal(got, []string{"unknown", "bundle"}) {
		t.Fatalf("explicit select all = %v", got)
	}
}

func TestUIMovieLibraryLabels(t *testing.T) {
	s := uiFixture(t, "episodes")
	s.LibraryID = s.Subscriptions[0].ID
	s.Downloads = []Download{
		{ID: "film", AnimeID: s.AnimeID, Title: "[组] 劇場版 星海旅记 [本編][1080p]", Progress: 1},
		{ID: "greeting", AnimeID: s.AnimeID, Title: "[组] 劇場版 星海旅记 特別舞台問候", Progress: 1},
		{ID: "guide", AnimeID: s.AnimeID, Title: "[组] 星海旅记 [Movie] 觀影禮儀講座", Progress: 1},
		{ID: "episode", AnimeID: s.AnimeID, Title: "[组] 星海旅记 [03][剧场版联动]", Episode: "3", Progress: 1, Watched: true},
	}
	tt := newTestUI(t, s.view, 1320, 860)
	uiRequireText(t, tt, "观看 剧场版正片", "第 3 集", "特别舞台问候", "观影礼仪讲座")
	if tt.HasText("未识别集数") {
		t.Fatal("library rendered a movie release with an unknown episode label")
	}
}

func TestVersionSetupOneReleasePerEpisode(t *testing.T) {
	state, engine, updates, _ := submissionFixture(t, false)
	state.VersionSetup = true
	state.Checked = map[string]bool{}
	const original = "[桜都字幕组] 学生会也有洞！ / 生徒会にも穴はある！ [01][1080P][简繁内封]"
	const revision = "[桜都字幕组] 学生会也有洞！ / Seitokai ni mo Ana wa Aru! [01v2][1080P][简繁内封]"
	rows := []source.Resource{
		{ID: "original", Title: original, Published: "2026/10/07 23:28"},
		{ID: "revision", Title: revision, Published: "2026/10/10 04:49"},
		{ID: "second-older", Title: "[桜都字幕组] 学生会也有洞！ [02][1080P][简繁内封]", Published: "2026/10/13 04:49"},
		{ID: "second-newer", Title: "[桜都字幕组] 学生会也有洞！ [02][1080P][简繁内封]", Published: "2026/10/15 04:49"},
		{ID: "unknown-one", Title: "[桜都字幕组] 学生会也有洞！ [预告][1080P][简繁内封]"},
		{ID: "unknown-two", Title: "[桜都字幕组] 学生会也有洞！ [访谈][1080P][简繁内封]"},
	}
	for index := range rows {
		rows[index].Size = 170 * 1024 * 1024
		rows[index].Magnet = fmt.Sprintf("magnet:?xt=urn:btih:%040x", index+1)
	}
	state.setHistory(rows)
	defaults := []string{"revision", "second-newer"}
	all := []string{"revision", "second-newer", "unknown-one", "unknown-two"}
	requireSelection := func(want ...string) {
		t.Helper()
		if got := state.planSubmission().IDs; !slices.Equal(got, want) {
			t.Fatalf("downloads selected = %v, want %v", got, want)
		}
	}
	requireSelection(defaults...)

	tester := newTestUI(t, state.view, 1320, 1000)
	if tester.HasText(original) || tester.HasText(revision) {
		t.Fatal("episode details should start collapsed in focused watch-version setup")
	}
	uiClick(t, tester, "仅追后续更新")
	requireSelection()
	uiClick(t, tester, "下载全部 4 个资源")
	requireSelection(all...)

	uiClick(t, tester, "自选集数 / 查看明细 (4) ▾")
	// Unknown-episode rows show their original title automatically; recognized
	// episode rows stay compact until 显示原标题 or comparison opens them.
	uiRequireText(t, tester, "[桜都字幕组] 学生会也有洞！ [预告][1080P][简繁内封]")
	if tester.HasText(revision) {
		t.Fatal("recognized episode should hide repetitive BT title before 显示原标题 is enabled")
	}
	uiClick(t, tester, "显示原标题")
	if tester.HasText(original) {
		t.Fatal("unselected alternative is visible before opening the episode")
	}
	uiRequireText(t, tester, revision)
	uiClick(t, tester, "全选符合条件的集数")
	requireSelection()
	uiClick(t, tester, "全选符合条件的集数")
	requireSelection(all...)
	state.OnlyMatches = false
	tester.Frame()
	if tester.HasText(original) {
		t.Fatal("an alternative appeared after showing non-matching rows")
	}
	uiRequireText(t, tester, revision)
	state.OnlyMatches = true
	tester.Frame()
	uiClick(t, tester, "已选 v2 · 更换发布 (2)")
	uiRequireText(t, tester, original, revision)
	uiClick(t, tester, "选择 original")
	chosen := []string{"original", "second-newer", "unknown-one", "unknown-two"}
	requireSelection(chosen...)
	if tester.HasText(revision) {
		t.Fatal("choosing an alternative did not return to the compact episode list")
	}
	uiRequireText(t, tester, original, "本次下载 4 个资源")
	uiClick(t, tester, "下载并追番")
	finishSubmission(t, state, updates)
	if got := engine.submittedIDs(); !slices.Equal(got, chosen) {
		t.Fatalf("submitted downloads = %v, want %v", got, chosen)
	}
}

func TestEpisodeRevisionTakesPrecedenceOverPublishOrder(t *testing.T) {
	original := Resource{Episode: "1", Title: "[字幕组] 番剧 [01][1080P]", Published: "2026/10/15 16:00"}
	revision := Resource{Episode: "1", Title: "[字幕组] 番剧 [01V2][1080P]", Published: "2026/10/10 16:00"}
	if !preferredEpisodeRelease(revision, original) || preferredEpisodeRelease(original, revision) {
		t.Fatal("an explicit revision should win even if the unversioned row has a later timestamp")
	}

	original = Resource{Episode: "7", Title: "[字幕组] 番剧 S01E07 [1080P]", Published: "2026/10/15 16:00"}
	revision = Resource{Episode: "7", Title: "[字幕组] 番剧 S01E07v2 [1080P]", Published: "2026/10/10 16:00"}
	if !preferredEpisodeRelease(revision, original) || preferredEpisodeRelease(original, revision) {
		t.Fatal("a season episode revision should win over publish time")
	}
}
