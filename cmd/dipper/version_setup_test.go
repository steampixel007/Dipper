package main

import (
	"context"
	"crypto/sha1"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/steampixel007/Dipper/internal/core"
	"github.com/steampixel007/Dipper/internal/source"
)

type versionTestRelease struct {
	title string
	size  int
}

func TestReleaseMetadataFlowsIntoVersionSelection(t *testing.T) {
	resources := buildResources([]source.Resource{
		{ID: "upper-level", Title: "[组] 番剧 - 01 [AVC High@L4.2][1080i][内封日字][PGS]"},
		{ID: "lower-level", Title: "[组] 番剧 - 01 [AVC High@L4.1][1080i][内封日字][PGS]"},
	})
	versions, _, _ := collectVersions(resources)
	if len(versions) != 2 || versionChoiceKey(versions[0].ReleaseVersion) == versionChoiceKey(versions[1].ReleaseVersion) {
		t.Fatalf("different codec levels share the same version choice: %+v", versions)
	}
	upper := versions[0].ReleaseVersion
	for _, label := range []string{"1080i", "日文", "PGS", "Level 4.2"} {
		if !strings.Contains(versionLabel(upper), label) {
			t.Errorf("version label %q lacks %q", versionLabel(upper), label)
		}
	}
	rule := uiRule(core.Rule{Version: &upper, VersionFormat: core.CurrentReleaseVersionFormat})
	if ok, _ := matchResource(resources[0], rule); !ok {
		t.Fatal("the selected level did not match")
	}
	if ok, _ := matchResource(resources[1], rule); ok {
		t.Fatal("a different codec level matched the selection")
	}
}

func TestMissingLanguageRecoveryKeepsVersionsExpanded(t *testing.T) {
	for _, tc := range []struct{ name, label string }{{"all", "查看全部语言"}, {"simplified", "简体"}} {
		t.Run(tc.name, func(t *testing.T) {
			s := uiFixture(t, "detail")
			s.Subscriptions, s.Downloads = nil, nil
			s.VersionLanguage = core.SubtitleTraditional
			s.setupVersions()
			tt := newTestUI(t, s.view, 1320, 860)
			uiRequireText(t, tt, "查看全部语言")
			uiClick(t, tt, tc.label)
			if !tt.HasText("720p · 简体中文") || !tt.HasText("1080p · 简体中文") || !tt.HasText("收起选项") {
				t.Fatal("language recovery hid the alternate versions")
			}
			uiClick(t, tt, "省空间")
			uiClick(t, tt, "收起选项")
			if !tt.HasText("更换") || tt.HasText("省空间") || s.Rule.Version == nil || s.Rule.Version.Height != 720 {
				t.Fatal("explicit collapse did not keep the chosen preference")
			}
		})
	}
}

func TestChangeVersionAcrossGroups(t *testing.T) {
	s := uiFixture(t, "detail")
	s.Subscriptions, s.Downloads = nil, nil
	s.Groups, s.GroupIDs = []string{"甲组", "乙组"}, []string{"a", "b"}
	s.GroupCounts = []int{1, 2}
	s.GroupPreviews = [][]source.Resource{
		{{ID: "a1", Title: "[甲组] 星海旅记 - 01 [1080p][CHS][AVC].mp4"}},
		{
			{ID: "b1", Title: "[乙组] 星海旅记 - 01 [1080p][CHS][AVC].mp4"},
			{ID: "b2", Title: "[乙组] 星海旅记 - 01 [720p][CHS][AVC].mp4"},
		},
	}
	s.setHistory(s.GroupPreviews[0])
	tt := newTestUI(t, s.view, 1320, 860)
	uiClick(t, tt, "更换")
	const other = "乙组 · 720p · 简体中文 · AVC · MP4 · 共 1 集"
	uiRequireText(t, tt, "选择观看版本", "1080p · 简体中文", other)
	uiClick(t, tt, other)
	if s.Group != 1 || s.ChoosingGroup || s.Rule.Version == nil || s.Rule.Version.Height != 720 || !tt.Focused("更换") {
		t.Fatalf("version pick did not return to the chosen group and version: group=%d version=%+v", s.Group, s.Rule.Version)
	}
	if ids := s.planSubmission().IDs; !slices.Equal(ids, []string{"b2"}) {
		t.Fatalf("download plan after switching = %v", ids)
	}
	uiRequireText(t, tt, "字幕组：乙组", "720p · 简体中文")
	if tt.HasText("调整版本") || tt.HasText("1080p · 简体中文") {
		t.Fatal("summary still shows a second picker or another version")
	}
	s.setDownloadExisting(false)
	uiClick(t, tt, "更换")
	uiClick(t, tt, "甲组")
	if s.Group != 0 || s.DownloadExistingChoice || len(s.planSubmission().IDs) != 0 {
		t.Fatal("changing group lost the future-only choice")
	}

	s.GroupCounts[1] = 3
	uiClick(t, tt, "更换")
	uiClick(t, tt, "搜索字幕组")
	tt.Type("乙组")
	uiClick(t, tt, "乙组 · 720p · 简体中文 · AVC · MP4 · 已预览 1 集")
	if !s.HistoryPreviewOnly || s.canSaveDetailRule() {
		t.Fatal("a partial result allowed submission")
	}
	full := append(slices.Clone(s.GroupPreviews[1]), source.Resource{ID: "b3", Title: "[乙组] 星海旅记 - 02 [1080p][CHS][AVC].mp4"})
	s.setHistory(full)
	if !s.canSaveDetailRule() || s.Rule.Version.Height != 720 || len(s.planSubmission().IDs) != 0 {
		t.Fatal("full history replaced the chosen version or selected existing episodes")
	}
	s.setHistory(full[:1])
	if s.Rule.Version != nil || s.canSaveDetailRule() {
		t.Fatal("a vanished manual choice was silently replaced")
	}
}

func TestFullHistoryKeepsManualVersionEpisodeFilter(t *testing.T) {
	s := uiFixture(t, "detail")
	s.Subscriptions, s.Downloads = nil, nil
	rows := []source.Resource{
		{ID: "a1", Title: "[甲组] 星海旅记 - 01 [1080p][CHS][AVC].mp4"},
		{ID: "a1v2", Title: "[甲组] 星海旅记 - 01v2 [1080p][CHS][AVC].mp4"},
		{ID: "a2", Title: "[甲组] 星海旅记 - 02 [1080p][CHS][AVC].mp4"},
	}
	s.setPreviewHistory(computeGroupPreviewEntry(rows[:2]))
	s.pickVersion(s.Versions[0].ReleaseVersion, true)
	s.toggleEpisodeFilter("01")
	s.setHistory(rows)
	if s.EpisodeFilter != "01" {
		t.Fatalf("full history interrupted the episode comparison: filter = %q", s.EpisodeFilter)
	}
}

func TestVersionSummaryKeepsChosenVersion(t *testing.T) {
	s := uiFixture(t, "detail")
	s.Subscriptions, s.Downloads = nil, nil
	s.Groups, s.GroupIDs = s.Groups[:1], s.GroupIDs[:1]
	s.setupVersions()
	tt := newTestUI(t, s.view, 1040, 720)
	if tt.HasText("720p") || tt.HasText("省空间") {
		t.Fatal("the initial recommendation still shows other versions and preferences")
	}
	uiRequireText(t, tt, "1080p · 简体中文", "下载并追番")
	uiClick(t, tt, "更换")
	uiClick(t, tt, "720p · 简体中文")
	uiRequireText(t, tt, "720p · 简体中文", "下载并追番")
	if s.Rule.Version == nil || s.Rule.Version.Height != 720 || tt.HasText("1080p") || tt.HasText("省空间") {
		t.Fatal("collapsing the options lost the manual selection")
	}
}

func TestUIVersionTechnicalDetailsDisclosure(t *testing.T) {
	s := uiFixture(t, "detail")
	s.Subscriptions, s.Downloads = nil, nil
	s.setupVersions()
	tt := newTestUI(t, s.view, 1320, 1000)
	uiClick(t, tt, "更换")
	var technical []string
	for _, version := range s.Versions {
		if label := versionTechLabel(version.ReleaseVersion); label != "" {
			technical = append(technical, label)
		}
	}
	if len(technical) == 0 {
		t.Fatal("fixture must include technical version details")
	}
	for _, label := range technical {
		if _, found := tt.Find(label); found {
			t.Fatalf("technical information %q visible before disclosure", label)
		}
	}
	uiScrollTo(t, tt, "查看版本技术信息")
	uiClick(t, tt, "查看版本技术信息")
	if _, found := tt.Find(technical[0]); !found {
		t.Fatal("technical details did not appear after disclosure")
	}
	uiScrollTo(t, tt, "收起版本技术信息")
	uiClick(t, tt, "收起版本技术信息")
	if _, found := tt.Find(technical[0]); found {
		t.Fatal("technical details remain visible after collapse")
	}
}

func versionTestTorrent(index int) (string, string) {
	name := fmt.Sprintf("episode-%d.mkv", index)
	info := fmt.Sprintf("d6:lengthi1e4:name%d:%se", len(name), name)
	return fmt.Sprintf("%x", sha1.Sum([]byte(info))), "d4:info" + info + "e"
}

func versionTestEpisodes(animeID, groupID, offset int, releases []versionTestRelease) []map[string]any {
	rows := make([]map[string]any, 0, len(releases))
	for i, release := range releases {
		id, _ := versionTestTorrent(i + offset)
		rows = append(rows, map[string]any{"bangumiId": animeID, "subtitleGroupId": groupID, "hash": id, "title": release.title,
			"magnetUrl": "magnet:?xt=urn:btih:" + id, "size": fmt.Sprintf("%d MB", release.size), "publishedAt": "2026-10-23T08:00:00", "torrentUrl": "/Download/20261023/" + id + ".torrent"})
	}
	return rows
}

func writeVersionPage(w http.ResponseWriter, rows []map[string]any, total int) {
	json.NewEncoder(w).Encode(map[string]any{"items": rows, "page": 1, "pageSize": len(rows), "total": total, "hasMore": len(rows) < total})
}

func awaitVersionState(t *testing.T, updates chan func(), ready func() bool) {
	t.Helper()
	timeout := time.NewTimer(5 * time.Second)
	defer timeout.Stop()
	for !ready() {
		select {
		case update := <-updates:
			update()
		case <-timeout.C:
			t.Fatal("version setup did not reach the requested state")
		}
	}
}

func TestVersionSetupEndToEnd(t *testing.T) {
	history := []versionTestRelease{
		{"[示例组] 示例番剧 [01][2160p][BDRip][CHT][HEVC][MKV]", 1200},
		{"[示例组] 示例番剧 [01][1080p][简体][AVC][AAC][MP4]", 400},
		{"[示例组] 示例番剧 [02][1080p][简体][AVC][AAC][MP4]", 420},
		{"[示例组] 示例番剧 [01][720p][简体][HEVC][MKV]", 170},
		{"[示例组] 示例番剧 [03][1080p][CHS][HEVC][10bit][MKV]", 600},
	}
	future := []versionTestRelease{
		{"[示例组] 示例番剧 [04][1920x1080][CHS][H.264][AAC][MP4]", 410},
		{"[示例组] 示例番剧 [04][1080p][繁体][AVC][AAC][MP4]", 410},
		{"[示例组] 示例番剧 [07][1080p][GB][HEVC][10bit][MKV]", 410},
		{"[示例组] 示例番剧 [07][1080p][CHS][HEVC][10bit][MKV][样片]", 410},
		{"[示例组] 示例番剧 [07][1080p][CHS][HEVC][10bit][MKV]", 410},
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/api/v1/bangumi/1":
			io.WriteString(w, `{"id":1,"title":"示例番剧","coverUrl":"/cover.png","subtitleGroups":[{"id":2,"name":"较少资源组","episodeCount":1},{"id":3,"name":"最多资源组","episodeCount":5}]}`)
		case "/api/v1/bangumi/1/episodes":
			switch req.URL.Query().Get("subtitleGroupId") {
			case "3":
				writeVersionPage(w, versionTestEpisodes(1, 3, 0, history), len(history))
			case "":
				rows := versionTestEpisodes(1, 2, 3, history[3:4])
				writeVersionPage(w, append(rows, versionTestEpisodes(1, 3, 0, history[:1])...), len(history)+1)
			default:
				http.NotFound(w, req)
			}
		case "/RSS/Bangumi":
			if req.URL.Query().Get("subgroupid") != "3" {
				http.NotFound(w, req)
				return
			}
			io.WriteString(w, `<rss version="2.0"><channel><title>示例番剧</title><link>/RSS/Bangumi?bangumiId=1&amp;subgroupid=3</link>`)
			for index, release := range future {
				id, _ := versionTestTorrent(len(history) + index)
				fmt.Fprintf(w, `<item><title>%[2]s</title><link>/Home/Episode/%[1]s</link><pubDate>2026-10-24 08:00:00</pubDate><enclosure url="/Download/20261024/%[1]s.torrent" length="1" type="application/x-bittorrent" /></item>`, id, html.EscapeString(release.title))
			}
			io.WriteString(w, `</channel></rss>`)
		default:
			for index := range len(history) + len(future) {
				id, torrent := versionTestTorrent(index)
				if strings.HasSuffix(req.URL.Path, "/"+id+".torrent") {
					io.WriteString(w, torrent)
					return
				}
			}
			http.NotFound(w, req)
		}
	})
	server := httptest.NewServer(handler)
	defer server.Close()

	t.Run("truncated-preview-allows-switching-group-and-blocks-submit", func(t *testing.T) {
		releaseHistory := make(chan struct{})
		slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if req.URL.Path == "/api/v1/bangumi/1/episodes" && req.URL.Query().Get("subtitleGroupId") == "3" {
				select {
				case <-releaseHistory:
				case <-req.Context().Done():
					return
				}
			}
			handler.ServeHTTP(w, req)
		}))
		defer slow.Close()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		s := uiFixture(t, "detail")
		s.Source, s.Ctx = source.New(slow.URL), ctx
		updates := make(chan func(), 16)
		s.Update = func(update func()) { updates <- update }
		s.openAnime("1", "browse")
		awaitVersionState(t, updates, func() bool { return !s.DetailLoading })
		if !s.HistoryPreviewOnly || !s.HistoryLoading || s.canSaveDetailRule() {
			t.Fatalf("truncated group should show preview while blocking submit: preview=%v loading=%v canSave=%v", s.HistoryPreviewOnly, s.HistoryLoading, s.canSaveDetailRule())
		}
		tt := newTestUI(t, s.view, 1320, 1000)
		uiRequireText(t, tt, "2160p · 繁体中文", "正在加载完整剧集…")
		uiClick(t, tt, "更换")
		uiClick(t, tt, "较少资源组")
		close(releaseHistory)
		if !s.detailReady() || s.GroupIDs[s.Group] != "2" || len(s.History) != 1 {
			t.Fatalf("switching to complete non-truncated group should be instant: ready=%v group=%d rows=%d", s.detailReady(), s.Group, len(s.History))
		}
	})

	for _, mode := range []string{"recommended", "original-title"} {
		t.Run(mode, func(t *testing.T) {
			s := uiFixture(t, "detail")
			engine := &submissionTestEngine{}
			client := source.New(server.URL)
			root := t.TempDir()
			database := filepath.Join(root, "state.db")
			opts := core.Options{DownloadRoot: root, Downloader: engine, DisableScheduler: true,
				Feed: func(ctx context.Context, animeID, groupID string) ([]core.Resource, error) {
					rows, err := client.Feed(ctx, animeID, groupID)
					return coreResources(rows), err
				},
			}
			open := func() *core.Core {
				t.Helper()
				kernel, err := core.Open(database, opts)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { kernel.Close() })
				return kernel
			}
			s.Core, s.Engine, s.Source, s.Ctx = open(), engine, client, context.Background()
			updates := make(chan func(), 16)
			s.Update = func(update func()) { updates <- update }
			s.openAnime("1", "browse")
			awaitVersionState(t, updates, func() bool { return !s.DetailLoading && !s.HistoryLoading })
			if !s.detailReady() || s.GroupIDs[s.Group] != "3" || !slices.Equal(s.GroupCounts, []int{1, 5}) {
				t.Fatalf("did not select group 3 and load full history: group=%d counts=%v detail=%q history=%q", s.Group, s.GroupCounts, s.DetailError, s.HistoryError)
			}
			if s.Rule.Version == nil || s.Rule.Version.Height != 2160 {
				t.Fatalf("quality recommendation = %+v", s.Rule.Version)
			}
			width := 1320
			if mode == "original-title" {
				width = 960
			}
			tt := newTestUI(t, s.view, width, 1000)
			uiClick(t, tt, "更换")
			var expected []string
			if mode == "recommended" {
				uiClick(t, tt, "简体")
				if s.Rule.Version == nil || s.Rule.Version.Height != 1080 || s.Rule.Version.Language != core.SubtitleSimplified {
					t.Fatalf("language did not constrain quality: %+v", s.Rule.Version)
				}
				uiClick(t, tt, "省空间")
				if s.Rule.Version == nil || s.Rule.Version.Height != 720 {
					t.Fatalf("size did not use known resource bytes: %+v", s.Rule.Version)
				}
				uiClick(t, tt, "兼容性")
				if s.Rule.Version == nil || s.Rule.Version.Container != "MP4" {
					t.Fatalf("compatibility did not prefer MP4/AVC: %+v", s.Rule.Version)
				}
				uiClick(t, tt, "最多资源组 · 720p · 简体中文 · HEVC · MKV · 共 1 集 · 约 178.26 MB/集")
				if s.Rule.Version == nil || s.Rule.Version.Height != 720 || !s.ManualVersion {
					t.Fatalf("manual version choice did not override recommendation: %+v manual=%v", s.Rule.Version, s.ManualVersion)
				}
				uiClick(t, tt, "更换")
				uiClick(t, tt, "兼容性")
				uiClick(t, tt, "返回")
				if s.ManualVersion {
					t.Fatal("clicking a priority did not clear manual override")
				}
				first, _ := versionTestTorrent(1)
				second, _ := versionTestTorrent(2)
				uiScrollTo(t, tt, "自选集数 / 查看明细 (2) ▾")
				uiClick(t, tt, "自选集数 / 查看明细 (2) ▾")
				uiScrollTo(t, tt, "选择 "+first)
				uiClick(t, tt, "选择 "+first)
				uiClick(t, tt, "下载并追番")
				expected = append(expected, second)
			} else {
				uiScrollTo(t, tt, "都不是想要的？按原标题自选")
				uiClick(t, tt, "都不是想要的？按原标题自选")
				if s.canSaveDetailRule() {
					t.Fatal("empty title rules can save a new subscription")
				}
				uiScrollTo(t, tt, "没有想要的？手动输入关键词 ›")
				uiClick(t, tt, "没有想要的？手动输入关键词 ›")
				uiScrollTo(t, tt, "查看标题词「CHS」")
				uiClick(t, tt, "查看标题词「CHS」")
				uiRequireText(t, tt, "CHS · 简体中文字幕")
				uiScrollTo(t, tt, "包含「CHS」 · 剩 1 条")
				uiClick(t, tt, "包含「CHS」 · 剩 1 条")
				uiScrollTo(t, tt, "标题关键词")
				uiClick(t, tt, "标题关键词")
				tt.Type("样片")
				uiScrollTo(t, tt, "不要这个词")
				uiClick(t, tt, "不要这个词")
				uiScrollTo(t, tt, "标题关键词")
				uiClick(t, tt, "标题关键词")
				tt.Type("07")
				uiScrollTo(t, tt, "只要这个词")
				uiClick(t, tt, "只要这个词")
				if s.countRuleMatches(s.Rule) != 0 || !s.canSaveDetailRule() {
					t.Fatal("zero historical matches should permit a future-only subscription")
				}
				uiClick(t, tt, "开启自动追番")
			}
			finishSubmission(t, s, updates)
			snapshot := submissionSnapshot(t, s)
			if len(snapshot.Subscriptions) != 1 || len(snapshot.Subscriptions[0].Items) != len(history) || s.SaveError != "" {
				t.Fatalf("subscription did not save history: %+v error=%q", snapshot.Subscriptions, s.SaveError)
			}
			if got := engine.submittedIDs(); !slices.Equal(got, expected) {
				t.Fatalf("history delivery = %v, want %v", got, expected)
			}
			if err := s.Core.Close(); err != nil {
				t.Fatal(err)
			}
			s.Core = open()
			sub := submissionSnapshot(t, s).Subscriptions[0]
			s.project(submissionSnapshot(t, s), nil)
			s.editSubscription(sub.ID)
			awaitVersionState(t, updates, func() bool { return !s.DetailLoading && !s.HistoryLoading })
			if !s.detailReady() || s.GroupIDs[s.Group] != sub.Group.ID || s.TitleSetup != (mode == "original-title") {
				t.Fatalf("reopened subscription has group=%d title setup=%v", s.Group, s.TitleSetup)
			}
			if mode == "recommended" {
				id, _ := versionTestTorrent(len(history))
				expected = append(expected, id)
			} else {
				id, _ := versionTestTorrent(len(history) + 4)
				expected = append(expected, id)
			}
			for range 2 {
				if err := s.Core.Check(s.Ctx, sub.ID); err != nil {
					t.Fatal(err)
				}
			}
			if got := engine.submittedIDs(); !slices.Equal(got, expected) {
				t.Fatalf("history plus RSS delivery after reopening = %v, want %v", got, expected)
			}
			tt = newTestUI(t, s.view, width, 1000)
			uiRequireText(t, tt, "我的追番 / 修改条件", "保存追番条件")
			if tt.HasText("下载已有资源") {
				t.Fatal("unified edit mode must not offer the legacy backfill switch")
			}
			s.viewSubscriptionResources(sub.ID)
			awaitVersionState(t, updates, func() bool { return !s.DetailLoading && !s.HistoryLoading })
			tt = newTestUI(t, s.view, width, 1000)
			uiRequireText(t, tt, "下载选中资源", "全选匹配资源")
			if s.VersionSetup || s.TitleSetup || !s.Backfill || !s.ViewResources {
				t.Fatal("resource view kept the subscription setup controls")
			}
		})
	}
}

func TestBrowseDetailCacheAvoidsDuplicateDetailFetch(t *testing.T) {
	releases := []versionTestRelease{
		{"[风车] 示例番剧 [01][1080p][简体][MP4]", 350},
		{"[风车] 示例番剧 [02][1080p][简体][MP4]", 360},
	}
	detailCalls, historyCalls := 0, 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/api/v1/bangumi/99":
			detailCalls++
			io.WriteString(w, `{"id":99,"title":"示例番剧","description":"一段简短介绍。","coverUrl":"/cover.png","subtitleGroups":[{"id":10,"name":"风车","episodeCount":2}]}`)
		case "/api/v1/bangumi/99/episodes":
			if !req.URL.Query().Has("subtitleGroupId") {
				writeVersionPage(w, versionTestEpisodes(99, 10, 0, releases), 2)
				return
			}
			historyCalls++
			http.NotFound(w, req)
		default:
			http.NotFound(w, req)
		}
	}))
	defer server.Close()

	s := uiFixture(t, "browse")
	s.Subscriptions = nil
	s.Source, s.Ctx = source.New(server.URL), context.Background()
	updates := make(chan func(), 8)
	s.Update = func(update func()) { updates <- update }

	anime := Anime{ID: "99", Title: "示例番剧"}
	s.openBrowseDetail(anime)
	awaitVersionState(t, updates, func() bool { return s.browseDetail != nil && !s.browseDetail.loading })
	if detailCalls != 1 {
		t.Fatalf("detail calls after synopsis = %d, want 1", detailCalls)
	}

	s.openFollowedResources("99", browseDetailReturn)
	if detailCalls != 1 || historyCalls != 0 {
		t.Fatalf("entering watch version reused cache poorly: detailCalls=%d historyCalls=%d", detailCalls, historyCalls)
	}
	if !s.detailReady() || s.Group != 0 || len(s.History) != 2 || s.Rule.Version == nil {
		t.Fatalf("cached detail did not immediately populate watch version: ready=%v group=%d history=%d version=%+v", s.detailReady(), s.Group, len(s.History), s.Rule.Version)
	}
}

func TestVersionScoringMainstreamCoverageAndGradedCompatibility(t *testing.T) {
	t.Run("mainstream-coverage-beats-single-4k-special", func(t *testing.T) {
		s := uiFixture(t, "detail")
		s.VersionSetup = true
		var rows []source.Resource
		for ep := 1; ep <= 8; ep++ {
			rows = append(rows, source.Resource{
				ID:    fmt.Sprintf("hd-%d", ep),
				Title: fmt.Sprintf("[风车] 柯南 [%02d][1080P][简体][MP4]", ep),
				Size:  400 * 1024 * 1024,
			})
		}
		rows = append(rows, source.Resource{
			ID:    "uhd-special",
			Title: "[风车] 柯南 [01][2160P][简体][MP4]",
			Size:  1200 * 1024 * 1024,
		})
		s.setHistory(rows)
		if s.Rule.Version == nil || s.Rule.Version.Height != 1080 {
			t.Fatalf("quality recommendation = %+v, want mainstream 1080p over 1-episode 2160p special", s.Rule.Version)
		}
	})

	t.Run("compatibility-scores-untagged-mp4-and-never-blanks-hevc-mkv", func(t *testing.T) {
		s := uiFixture(t, "detail")
		s.VersionSetup = true
		s.VersionPriority = preferCompatibility
		// Neither row explicitly writes "AVC", yet MP4 is the compatible choice.
		s.setHistory([]source.Resource{
			{ID: "mkv-1", Title: "[字幕组] 番剧 [01][1080P][简体][HEVC][MKV]", Size: 300 * 1024 * 1024},
			{ID: "mp4-1", Title: "[字幕组] 番剧 [01][1080P][简体][MP4]", Size: 420 * 1024 * 1024},
		})
		if s.Rule.Version == nil || s.Rule.Version.Container != "MP4" {
			t.Fatalf("compatibility failed to recommend MP4 without explicit AVC: %+v", s.Rule.Version)
		}

		// A group with only HEVC+MKV must still recommend a version and explain honestly.
		s.setHistory([]source.Resource{
			{ID: "hevc-1", Title: "[字幕组] 番剧 [01][1080P][简体][HEVC][MKV]", Size: 300 * 1024 * 1024},
		})
		if s.Rule.Version == nil || s.Rule.Version.Video != "HEVC" {
			t.Fatalf("compatibility cleared selection on HEVC/MKV-only group: %+v", s.Rule.Version)
		}
		if !strings.Contains(s.versionRecommendationNote(s.Versions[0]), "未提供更通用的 MP4") {
			t.Fatalf("unexpected compatibility note: %q", s.versionRecommendationNote(s.Versions[0]))
		}
	})

	t.Run("size-priority-falls-back-when-sizes-unknown", func(t *testing.T) {
		s := uiFixture(t, "detail")
		s.VersionSetup = true
		s.VersionPriority = preferSize
		s.setHistory([]source.Resource{
			{ID: "a", Title: "[字幕组] 番剧 [01][1080P][简体][AVC][MP4]"},
			{ID: "b", Title: "[字幕组] 番剧 [01][720P][简体][HEVC][MKV]"},
		})
		if s.Rule.Version == nil || s.Rule.Version.Height != 720 {
			t.Fatalf("size fallback with unknown bytes = %+v, want 720p", s.Rule.Version)
		}
	})
}

func TestVersionPreferencesPersistAcrossOpens(t *testing.T) {
	dir := t.TempDir()
	s := newState(dir)
	s.Source = source.New(source.DefaultOrigin)
	s.setVersionLanguage(core.SubtitleSimplified)
	s.setVersionPriority(preferCompatibility)

	reopened := newState(dir)
	reopened.Source = source.New(source.DefaultOrigin)
	if err := reopened.loadPreferences(); err != nil {
		t.Fatal(err)
	}
	reopened.openAnime("42", "browse")
	if reopened.VersionLanguage != core.SubtitleSimplified || reopened.VersionPriority != preferCompatibility {
		t.Fatalf("restored preferences = (%v, %v), want (simplified, compatibility)", reopened.VersionLanguage, reopened.VersionPriority)
	}
}

func TestPickByExampleTitleSetupExtractsDistinguishingKeywordAndDownloads(t *testing.T) {
	state, engine, updates, _ := submissionFixture(t, false)
	state.VersionSetup = true
	rows := []source.Resource{
		{ID: "cn-1", Title: "[双语组] 星海旅记 - 01 [1080p][国语][简日内嵌][MP4]", Published: "2026/10/01 20:00", Size: 400e6},
		{ID: "jp-1", Title: "[双语组] 星海旅记 - 01 [1080p][日语][简日内嵌][MP4]", Published: "2026/10/01 20:00", Size: 400e6},
		{ID: "cn-2", Title: "[双语组] 星海旅记 - 02 [1080p][国语][简日内嵌][MP4]", Published: "2026/10/08 20:00", Size: 410e6},
		{ID: "jp-2", Title: "[双语组] 星海旅记 - 02 [1080p][日语][简日内嵌][MP4]", Published: "2026/10/08 20:00", Size: 410e6},
	}
	for index := range rows {
		rows[index].Magnet = fmt.Sprintf("magnet:?xt=urn:btih:%040x", index+1)
	}
	state.setHistory(rows)

	tester := newTestUI(t, state.view, 1320, 1000)
	// Same-signature collision between 国语 and 日语 triggers proactive guidance.
	uiRequireText(t, tester, "这个版本下有 2 集存在多条不同发布，可能包含未识别的版本差异。")
	if tester.HasText("来源：蜜柑计划") {
		t.Fatal("version setup header should not repeat 来源：蜜柑计划")
	}
	uiClick(t, tester, "按原标题精确区分")
	uiRequireText(t, tester, "点一条你想要的资源")
	if tester.HasText("第 1 步") || tester.HasText("系统会照着你选的这条") {
		t.Fatal("original-title sample picker should omit numbered steps and instructional captions")
	}

	// Pick the Mandarin sample; system extracts "国语" automatically and matches both cn episodes.
	uiClick(t, tester, "选择模板 "+rows[2].Title)
	if !slices.Contains(state.Rule.All, "国语") {
		t.Fatalf("extracted keywords = %v, want to include 国语", state.Rule.All)
	}
	if got := state.planSubmission().IDs; !slices.Equal(got, []string{"cn-1", "cn-2"}) {
		t.Fatalf("planned downloads after picking example = %v, want [cn-1 cn-2]", got)
	}
	uiClick(t, tester, "下载并追番")
	finishSubmission(t, state, updates)
	if got := engine.submittedIDs(); !slices.Equal(got, []string{"cn-1", "cn-2"}) {
		t.Fatalf("submitted downloads from pick-by-example = %v, want [cn-1 cn-2]", got)
	}
}

func TestUIEditSubscriptionUsesUnifiedSingleColumnVersionFlow(t *testing.T) {
	t.Run("version_edit_switches_version_without_legacy_two_pane_or_backfill_button", func(t *testing.T) {
		s, engine, updates, saved := submissionFixture(t, true)
		s.Subscriptions = []Subscription{{
			ID:        saved.ID,
			AnimeID:   s.AnimeID,
			GroupID:   "submission-group",
			GroupName: "新字幕组",
			Folder:    filepath.Join(s.Root, "提交测试"),
		}}
		s.History = []source.Resource{
			{ID: "e1", Title: "[新字幕组] 提交测试 - 01 [1080p][CHS][HEVC].mkv", Published: "2026/10/01 20:00", Size: 480e6, Magnet: fmt.Sprintf("magnet:?xt=urn:btih:%040x", 21)},
			{ID: "e2", Title: "[新字幕组] 提交测试 - 02 [1080p][CHS][HEVC].mkv", Published: "2026/10/08 20:00", Size: 490e6, Magnet: fmt.Sprintf("magnet:?xt=urn:btih:%040x", 22)},
			{ID: "e3", Title: "[新字幕组] 提交测试 - 01 [720p][CHS][AVC].mp4", Published: "2026/10/01 20:10", Size: 240e6, Magnet: fmt.Sprintf("magnet:?xt=urn:btih:%040x", 23)},
			{ID: "e4", Title: "[新字幕组] 提交测试 - 01 [1080p][CHT][HEVC].mkv", Published: "2026/10/01 20:20", Size: 470e6, Magnet: fmt.Sprintf("magnet:?xt=urn:btih:%040x", 24)},
		}
		s.setResourceList(buildResources(s.History))
		versions, _, _ := collectVersions(s.resources())
		var trad core.ReleaseVersion
		for _, v := range versions {
			if v.Language == core.SubtitleTraditional {
				trad = v.ReleaseVersion
				break
			}
		}
		s.EditID = saved.ID
		s.Editing = true
		s.DetailReturn = "following"
		s.VersionLanguage = core.SubtitleSimplified // differs from saved traditional version
		s.Rule = Rule{Version: &trad, VersionFormat: core.CurrentReleaseVersionFormat}
		s.setupVersions()

		tt := newTestUI(t, s.view, 1320, 860)
		uiRequireText(t, tt, "我的追番 / 修改条件", "观看版本", "1080p · 繁体中文", "当前匹配 1 集", "查看匹配明细 (1)", "保存追番条件")
		for _, legacy := range []string{"浏览番剧 / 开始追番", "选字幕语言", "下载已有资源", "下载全部", "仅追后续更新"} {
			if tt.HasText(legacy) {
				t.Fatalf("unified edit view still renders legacy or new-follow text %q; texts=%q", legacy, tt.Texts())
			}
		}

		// Expand read-only match preview: no selection checkboxes should appear.
		uiClick(t, tt, "查看匹配明细 (1) ▾")
		uiRequireText(t, tt, "第 1 集")
		if tt.HasText("全选符合条件的集数") || tt.HasText("选择 e4") {
			t.Fatalf("edit match preview offered download selection checkboxes; texts=%q", tt.Texts())
		}

		// Open unified version picker, filter by language, then cancel without mutating the saved rule.
		uiClick(t, tt, "更换")
		uiRequireText(t, tt, "选择观看版本", "720p · 简体中文")
		uiClick(t, tt, "简体")
		uiClick(t, tt, "返回")
		if s.Rule.Version == nil || s.Rule.Version.Language != core.SubtitleTraditional {
			t.Fatalf("canceling edit picker mutated saved version: %+v", s.Rule.Version)
		}

		// Re-open unified picker and pick a different version of the same group.
		uiClick(t, tt, "更换")
		uiClick(t, tt, "720p · 简体中文")
		if s.ChoosingGroup || !s.Editing || s.EditID != saved.ID || s.Rule.Version == nil || s.Rule.Version.Height != 720 {
			t.Fatalf("same-group version switch in edit mode failed: choosing=%v editing=%v editID=%q version=%+v",
				s.ChoosingGroup, s.Editing, s.EditID, s.Rule.Version)
		}
		uiRequireText(t, tt, "720p · 简体中文", "保存追番条件")

		// Saving persists the updated version rule without downloading existing episodes.
		uiClick(t, tt, "保存追番条件")
		finishSubmission(t, s, updates)
		if got := engine.submittedIDs(); len(got) != 0 {
			t.Fatalf("editing rule unexpectedly submitted existing downloads: %v", got)
		}
		after := submissionSnapshot(t, s)
		if len(after.Subscriptions) != 1 || after.Subscriptions[0].Rule.Version == nil || after.Subscriptions[0].Rule.Version.Height != 720 {
			t.Fatalf("saved edited rule did not persist 720p version: %+v", after.Subscriptions)
		}
	})

	t.Run("title_rule_edit_opens_focused_title_card_with_readonly_preview", func(t *testing.T) {
		s := uiFixture(t, "detail")
		s.EditID = s.Subscriptions[0].ID
		s.Editing = true
		s.DetailReturn = "following"
		s.Rule = Rule{All: []string{"1080p"}}
		s.setupVersions()

		tt := newTestUI(t, s.view, 1320, 860)
		uiRequireText(t, tt, "我的追番 / 修改条件", "按标题词追番", "只要 1080p ×", "当前匹配 2 集", "查看匹配明细 (2)", "保存追番条件")
		if tt.HasText("下载已有资源") || tt.HasText("下载全部") || tt.HasText("仅追后续更新") {
			t.Fatalf("title-rule edit rendered legacy or new-follow download controls; texts=%q", tt.Texts())
		}
	})

	t.Run("unrecognized_saved_version_keeps_title_rule_fallback_reachable", func(t *testing.T) {
		s, engine, updates, saved := submissionFixture(t, true)
		s.Subscriptions = []Subscription{{
			ID:        saved.ID,
			AnimeID:   s.AnimeID,
			GroupID:   "submission-group",
			GroupName: "新字幕组",
			Folder:    filepath.Join(s.Root, "提交测试"),
		}}
		// History has releases without recognized version metadata (no resolution/codec/container/subtitle tags).
		s.History = []source.Resource{
			{ID: "u1", Title: "[新字幕组] 提交测试 - 01 [国语版]", Published: "2026/10/01 20:00", Size: 420e6, Magnet: fmt.Sprintf("magnet:?xt=urn:btih:%040x", 31)},
			{ID: "u2", Title: "[新字幕组] 提交测试 - 02 [国语版]", Published: "2026/10/08 20:00", Size: 430e6, Magnet: fmt.Sprintf("magnet:?xt=urn:btih:%040x", 32)},
		}
		s.setResourceList(buildResources(s.History))
		obsolete := core.ReleaseVersion{Height: 1080, Language: core.SubtitleSimplified}
		s.EditID = saved.ID
		s.Editing = true
		s.DetailReturn = "following"
		s.Rule = Rule{Version: &obsolete, VersionFormat: core.CurrentReleaseVersionFormat}
		s.setupVersions()
		if len(s.Versions) != 0 {
			t.Fatalf("expected zero recognized versions in fixture, got %d", len(s.Versions))
		}

		tt := newTestUI(t, s.view, 1320, 860)
		// Saved version summary must still keep the title-rule fallback reachable directly.
		uiRequireText(t, tt, "当前追番版本", "按原标题自选")

		// Opening the group picker must also keep the title-rule fallback reachable when no versions are recognized.
		uiClick(t, tt, "更换")
		uiRequireText(t, tt, "按原标题自选")
		uiClick(t, tt, "返回")

		// Switch from the obsolete version rule to title-based filtering from the saved-version summary and save.
		uiClick(t, tt, "按原标题自选")
		if !s.TitleSetup {
			t.Fatal("clicking 按原标题自选 did not enter title setup")
		}
		uiRequireText(t, tt, "点一条你想要的资源")
		uiClick(t, tt, "选择模板 [新字幕组] 提交测试 - 02 [国语版]")
		uiClick(t, tt, "保存追番条件")
		finishSubmission(t, s, updates)
		if got := engine.submittedIDs(); len(got) != 0 {
			t.Fatalf("replacing obsolete version with title rule submitted downloads: %v", got)
		}
		after := submissionSnapshot(t, s)
		if len(after.Subscriptions) != 1 || after.Subscriptions[0].Rule.Version != nil || len(after.Subscriptions[0].Rule.All) == 0 {
			t.Fatalf("saved rule did not replace obsolete version with title rule: %+v", after.Subscriptions)
		}
	})
}
