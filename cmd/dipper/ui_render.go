package main

import (
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/steampixel007/Dipper/internal/core"
	"github.com/steampixel007/Dipper/internal/proxy"
	"github.com/steampixel007/Dipper/internal/source"
	"github.com/steampixel007/Dipper/internal/trackers"
)

// uiRenderFixture is used only by --render and UI tests; it never starts core or a source client.
func uiRenderFixture() *State {
	s := newState("")
	s.Year, s.Season = "2025", "春"
	s.Root = `C:\Downloads\Dipper`
	s.ProxyAuto = "跟随系统代理：http://127.0.0.1:7897"
	s.Catalog = []Anime{
		{
			ID:             "render-1",
			Title:          "星海旅记",
			Day:            1,
			Cover:          "3887.jpg",
			Summary:        "为了寻找失落的星图，少女与伙伴们踏上穿越群岛的旅途。在陌生的港口与夜空下，一段关于相遇、离别与成长的故事缓缓展开。",
			BroadcastStart: "4/7/2025",
			OfficialURL:    "https://example.invalid/star-voyage",
			BangumiURL:     "https://bgm.tv/subject/400001",
		},
		{ID: "render-2", Title: "雨后的星期天", Day: 0, Cover: "3984.jpg"},
		{ID: "render-3", Title: "向着下一站", Day: 3, Cover: "4031.jpg"},
		{ID: "render-4", Title: "花与远方", Day: 5, Cover: "4056.jpg"},
		{ID: "render-5", Title: "夏日来信", Day: 6, Cover: "4057.jpg"},
		{ID: "render-6", Title: "月下的约定", Day: -1, Cover: "4058.jpg"},
	}
	for _, a := range s.Catalog {
		s.KnownAnime[a.ID] = a
	}
	s.AnimeID, s.Group = s.Catalog[0].ID, 0
	s.Groups = []string{"回归测试组甲", "回归测试组乙", "回归测试组丙", "回归测试组丁"}
	s.GroupIDs = []string{"render-group-1", "render-group-2", "render-group-3", "render-group-4"}
	s.GroupCounts = []int{3, -1, 0, 12}
	s.ResourceList = []Resource{
		{ID: "render-resource-1", Title: "[回归测试组甲] 星海旅记 - 01 [1080p][简日内嵌][HEVC].mkv", Episode: "01", Published: "2025-04-07 21:30", MB: 486, Tokens: []string{"1080p", "简日内嵌", "HEVC"}},
		{ID: "render-resource-2", Title: "[回归测试组甲] 星海旅记 - 02 [1080p][简日内嵌][HEVC].mkv", Episode: "02", Published: "2025-04-14 21:30", Tokens: []string{"1080p", "简日内嵌", "HEVC"}},
		{ID: "render-resource-3", Title: "[回归测试组甲] 星海旅记 - 02 [720p][CHS][AVC].mp4", Episode: "02", Published: "2025-04-14 22:00", MB: 236, Tokens: []string{"720p", "CHS", "AVC"}},
	}
	s.initSelection()
	folder := filepath.Join(s.Root, s.Catalog[0].Title)
	s.Subscriptions = []Subscription{
		{ID: "render-sub-1", AnimeID: s.AnimeID, GroupID: s.GroupIDs[0], GroupName: s.Groups[0], Folder: folder, Rule: Rule{All: []string{"1080p"}}, LastCheck: "2025-04-14 22:01，新增 1 条"},
		{ID: "render-sub-2", AnimeID: s.AnimeID, GroupID: s.GroupIDs[1], GroupName: s.Groups[1], Folder: folder, LastCheck: "2025-04-14 22:02"},
	}
	s.Downloads = []Download{
		{ID: "render-download-1", AnimeID: s.AnimeID, ResourceID: s.ResourceList[0].ID, Title: s.ResourceList[0].Title, Episode: s.ResourceList[0].Episode, Folder: folder, MB: 486, Progress: .43, DownSpeed: 2.7, UpSpeed: .08},
		{ID: "render-download-2", AnimeID: s.AnimeID, ResourceID: s.ResourceList[1].ID, Title: s.ResourceList[1].Title, Episode: s.ResourceList[1].Episode, Folder: folder, MB: 486, Progress: .68, DownSpeed: 2.4, UpSpeed: .06},
		{ID: "render-download-3", AnimeID: s.AnimeID, ResourceID: s.ResourceList[2].ID, Title: s.ResourceList[2].Title, Episode: s.ResourceList[2].Episode, Folder: folder, MB: 236, Progress: 1, UploadedMB: 84, UpSpeed: .12, SeedSeconds: 720},
	}
	s.OpenFolder = func(string) {}
	s.RevealFile = func(string) {}
	s.OpenURL = func(string) {}
	s.PlayFile = func(string) error { return nil }
	s.CopyText = func(string) {}
	return s
}

func fileConflictRenderFixture(s *State) {
	s.LibraryID = s.Subscriptions[0].ID
	s.Downloads = s.Downloads[:1]
	d := &s.Downloads[0]
	d.Progress, d.DownSpeed, d.UpSpeed = 0, 0, 0
	d.Failed, d.NeedsManualRetry, d.UnownedFile = true, true, true
	d.ConflictPath = filepath.Join("[回归测试组甲] 星海旅记 - 01 [WebRip 1080p HEVC-10bit AAC]", d.Title)
	d.Error = core.FileConflictMessage(d.ConflictPath, true)
}

func followRemovalRenderFixture(s *State) {
	sub := s.Subscriptions[0]
	s.LibraryID = sub.ID
	for i := range s.Downloads {
		s.Downloads[i].removalOwner = sub.ID
	}
	s.openFollowRemoval(sub, "", ui.Rect{}, false)
}

func fixtureAssetsDir() (string, error) {
	candidates := []string{
		"assets",
		filepath.Join("cmd", "dipper", "assets"),
	}
	if exe, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exe)
		candidates = append(candidates,
			filepath.Join(exeDir, "assets"),
			filepath.Join(exeDir, "..", "cmd", "dipper", "assets"),
		)
	}
	for _, dir := range candidates {
		if info, err := os.Stat(filepath.Join(dir, "3887.jpg")); err == nil && !info.IsDir() {
			return dir, nil
		}
	}
	return "", fmt.Errorf("fixture cover assets directory not found")
}

func readFixtureAsset(name string) ([]byte, error) {
	dir, err := fixtureAssetsDir()
	if err != nil {
		return nil, err
	}
	return os.ReadFile(filepath.Join(dir, name))
}

func loadFixtureCovers() error {
	dir, err := fixtureAssetsDir()
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(strings.ToLower(entry.Name()), ".jpg") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			return err
		}
		bm, err := ui.DecodeBitmap(data)
		if err != nil {
			return fmt.Errorf("decode fixture cover %s: %w", entry.Name(), err)
		}
		storeCoverBitmap(entry.Name(), bm)
	}
	return nil
}

func groupPreviewRenderFixture(s *State) {
	s.GroupPreviews = [][]source.Resource{
		{
			{ID: "gp-1", Title: "[回归测试组甲] 星海旅记 - 01 [1080p][简日内嵌][HEVC].mkv", Published: "2025-04-07 21:30", Size: 486_000_000},
			{ID: "gp-2", Title: "[回归测试组甲] 星海旅记 - 02 [1080p][简日内嵌][HEVC].mkv", Published: "2025-04-14 21:30", Size: 492_000_000},
			{ID: "gp-3", Title: "[回归测试组甲] 星海旅记 - 02 [720p][CHS][AVC].mp4", Published: "2025-04-14 22:00", Size: 236_000_000},
		},
		{
			{ID: "gp-b1", Title: "[回归测试组乙] 星海旅记 - 01 [1080p][CHT][MP4]", Published: "2025-04-08 00:15", Size: 410_000_000},
		},
		nil,
		{
			{ID: "gp-d1", Title: "[回归测试组丁] 星海旅记 - 01 [1080p][简繁内封][HEVC].mkv", Published: "2025-04-07 22:00", Size: 512_000_000},
			{ID: "gp-d2", Title: "[回归测试组丁] 星海旅记 - 02 [1080p][简繁内封][HEVC].mkv", Published: "2025-04-14 22:00", Size: 518_000_000},
			{ID: "gp-d3", Title: "[回归测试组丁] 星海旅记 - 03 [1080p][简繁内封][HEVC].mkv", Published: "2025-04-21 22:00", Size: 504_000_000},
			{ID: "gp-d4", Title: "[回归测试组丁] 星海旅记 - 03 [720p][简繁内封][AVC].mp4", Published: "2025-04-21 22:10", Size: 248_000_000},
		},
	}
	s.precomputeGroupPreviews()
}

func editFollowRenderFixture(s *State) {
	groupPreviewRenderFixture(s)
	s.setHistory(s.GroupPreviews[0])
	s.EditID = s.Subscriptions[0].ID
	s.Editing = true
	s.DetailReturn = "following"
	s.Rule = Rule{
		Version:       &s.Versions[0].ReleaseVersion,
		VersionFormat: core.CurrentReleaseVersionFormat,
	}
	s.setupVersions()
	s.Notice = ""
}

func versionPickerRenderFixture(s *State) {
	s.Subscriptions, s.Downloads = nil, nil
	groupPreviewRenderFixture(s)
	s.setHistory(s.GroupPreviews[0])
	s.Notice = ""
	s.openDetailGroupPicker(false)
}

func renderScreens(dir string) error {
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	loadImages()
	if err := loadFixtureCovers(); err != nil {
		return err
	}
	type renderSlot struct {
		view func(*ui.Context)
		tt   *ui.Tester
	}
	slots := make(map[ui.TesterOptions]*renderSlot)
	for _, screen := range []struct {
		name, page string
		configure  func(*State)
		narrow     bool
		hover      string
		click      string
		menu       string
		scroll     float32
		scrollY    float32
		textScale  float32
	}{
		{name: "01-browse", page: "browse"},
		{name: "09-anime-summary", page: "browse", configure: func(s *State) {
			s.Subscriptions = nil
			s.IntroHidden = true
			s.cacheDetail(s.Catalog[0].ID, "", source.Detail{
				Anime: source.Anime{
					ID: s.Catalog[0].ID, Title: s.Catalog[0].Title, Cover: s.Catalog[0].Cover,
					Summary: s.Catalog[0].Summary, BroadcastStart: s.Catalog[0].BroadcastStart,
					OfficialURL: s.Catalog[0].OfficialURL, BangumiURL: s.Catalog[0].BangumiURL,
				},
				Groups: []source.Group{
					{ID: s.GroupIDs[0], Name: s.Groups[0], Count: s.GroupCounts[0]},
					{ID: s.GroupIDs[1], Name: s.Groups[1], Count: s.GroupCounts[1]},
					{ID: s.GroupIDs[2], Name: s.Groups[2], Count: s.GroupCounts[2]},
					{ID: s.GroupIDs[3], Name: s.Groups[3], Count: s.GroupCounts[3]},
				},
			})
			s.openBrowseDetail(s.Catalog[0])
		}},
		{name: "16-browse-detail-narrow", page: "browse", narrow: true, textScale: 2, configure: func(s *State) {
			s.IntroHidden = true
			s.cacheDetail(s.Catalog[0].ID, "", source.Detail{
				Anime: source.Anime{
					ID: s.Catalog[0].ID, Title: s.Catalog[0].Title, Cover: s.Catalog[0].Cover,
					Summary: s.Catalog[0].Summary, BroadcastStart: s.Catalog[0].BroadcastStart,
					OfficialURL: s.Catalog[0].OfficialURL, BangumiURL: s.Catalog[0].BangumiURL,
				},
				Groups: []source.Group{
					{ID: s.GroupIDs[0], Name: s.Groups[0], Count: s.GroupCounts[0]},
					{ID: s.GroupIDs[1], Name: s.Groups[1], Count: s.GroupCounts[1]},
					{ID: s.GroupIDs[2], Name: s.Groups[2], Count: s.GroupCounts[2]},
					{ID: s.GroupIDs[3], Name: s.Groups[3], Count: s.GroupCounts[3]},
				},
			})
			s.openBrowseDetail(s.Catalog[0])
		}},
		{name: "17-browse-hover", page: "browse", hover: "查看 星海旅记", configure: func(s *State) { s.IntroHidden = true }},
		{name: "02-filter", page: "detail", configure: func(s *State) {
			s.Subscriptions, s.Downloads = nil, nil
			s.setResourceList(append(s.ResourceList, Resource{
				ID: "render-resource-1v2", Title: "[回归测试组甲] 星海旅记 - 01v2 [1080p][简日内嵌][HEVC].mkv",
				Episode: "01", Published: "2025-04-08 12:00", MB: 492, Tokens: []string{"1080p", "简日内嵌", "HEVC"},
			}))
			s.setupVersions()
			s.Platform, s.CustomWindowControls = "windows", true
			s.WindowIsMaximized = func() bool { return false }
		}},
		{name: "22-original-title", page: "detail", configure: func(s *State) {
			s.Subscriptions, s.Downloads = nil, nil
			s.setupVersions()
			s.switchVersionMode(true)
		}},
		{name: "23-original-title-picked", page: "detail", configure: func(s *State) {
			s.Subscriptions, s.Downloads = nil, nil
			s.setupVersions()
			s.switchVersionMode(true)
			s.pickTitleSample(s.ResourceList[0])
		}},
		{name: "03-following", page: "following"},
		{name: "14-following-check-failure", page: "following", configure: func(s *State) {
			s.Subscriptions[1].CheckFailed = true
			s.Subscriptions[1].LastError = "RSS 请求超时"
		}},
		{name: "04-downloads", page: "downloads", hover: "收起 星海旅记"},
		{name: "24-download-group-removal", page: "downloads", menu: "下载分组操作 星海旅记", click: "批量删除 星海旅记"},
		{name: "05-settings", page: "settings"},
		{name: "06-source-error", page: "browse", configure: func(s *State) { s.SourceError = "无法连接番剧来源，请检查网络后重试。" }},
		{name: "07-edit-follow", page: "detail", configure: editFollowRenderFixture},
		{name: "07-edit-follow-narrow", page: "detail", narrow: true, configure: editFollowRenderFixture},
		{name: "07-edit-follow-large-text", page: "detail", narrow: true, textScale: 2, configure: editFollowRenderFixture},
		{name: "11-view-resources", page: "detail", configure: func(s *State) {
			s.EditID = s.Subscriptions[0].ID
			s.Backfill = true
			s.ViewResources = true
			s.DetailReturn = "following"
			s.Rule = cloneRule(s.Subscriptions[0].Rule)
			s.Checked = map[string]bool{}
		}},
		{name: "13-episode-library", page: "episodes", configure: func(s *State) {
			s.LibraryID = s.Subscriptions[0].ID
			s.Downloads[0].Progress, s.Downloads[0].DownSpeed, s.Downloads[0].UpSpeed = 1, 0, 0
			s.Downloads = append(s.Downloads, Download{
				ID: "render-download-4", AnimeID: s.AnimeID, Title: "[回归测试组甲] 星海旅记 [1080p][特典].mkv",
				Folder: s.Downloads[0].Folder, MB: 120, Progress: 1,
			})
		}},
		{name: "30-watch-undo", page: "episodes", narrow: true, textScale: 2, configure: func(s *State) {
			s.LibraryID = s.Subscriptions[0].ID
			s.Downloads[0].Progress = 1
			s.markAllWatched(s.AnimeID)
		}},
		{name: "31-settings-large-text", page: "settings", narrow: true, textScale: 2},
		{name: "32-version-setup-narrow", page: "detail", narrow: true, configure: func(s *State) {
			s.Subscriptions, s.Downloads = nil, nil
			s.setupVersions()
		}},
		{name: "33-version-setup-large-text", page: "detail", narrow: true, textScale: 2, configure: func(s *State) {
			s.Subscriptions, s.Downloads = nil, nil
			s.setupVersions()
		}},
		{name: "34-sharing-settings-large-text", page: "settings", narrow: true, textScale: 2, configure: func(s *State) {
			s.showAdvancedSettings, s.focusTransferSettings = true, true
		}},
		{name: "08-close-window", page: "browse", configure: func(s *State) {
			s.Platform, s.CustomWindowControls = "windows", true
			s.TrayAvailable = true
			s.ClosePrompt = true
			s.WindowIsMaximized = func() bool { return false }
		}},
		{name: "36-version-picker", page: "detail", configure: versionPickerRenderFixture},
		{name: "36-version-picker-narrow", page: "detail", narrow: true, configure: versionPickerRenderFixture},
		{name: "36-version-picker-large-text", page: "detail", narrow: true, textScale: 2, scroll: 380, scrollY: 540, configure: versionPickerRenderFixture},
		{name: "10-group-picker", page: "detail", configure: func(s *State) {
			s.Subscriptions = nil
			s.openBrowseDetail(s.Catalog[0])
			s.DetailReturn = browseDetailReturn
			s.Group = -1
			s.setResourceList(nil)
			s.Checked = nil
			groupPreviewRenderFixture(s)
		}},
		{name: "12-seed-settings", page: "settings", configure: func(s *State) {
			s.showAdvancedSettings, s.focusTransferSettings = true, true
			s.Seed, s.TransferLimits.duration.value = "30 分钟", "30"
		}},
		{name: "19-custom-proxy", page: "settings", scroll: 2400, configure: func(s *State) {
			s.showAdvancedSettings = true
			s.ProxyMode = proxyModeIndex(proxy.ModeCustom)
		}},
		{name: "18-tracker-manager", page: "settings", configure: func(s *State) {
			s.ExtraTrackers = "udp://tracker.example.net:1337/announce"
			s.TrackerLists = []core.TrackerList{{
				URL: "https://lists.example.net/trackers.txt", Trackers: []string{"https://tracker.example.net/announce"},
				FetchedAt: time.Date(2026, time.November, 22, 8, 0, 0, 0, time.Local),
			}}
			s.trackerAutomatic = trackers.List{URLs: []string{"udp://recommended.example.net:1337/announce"}}
			s.openTrackerManager()
		}},
		{name: "25-global-search", page: "browse", configure: func(s *State) {
			s.searchCache.Recent = []string{"齐木楠雄", "葬送的芙莉莲"}
			s.cachedSeasons = []catalogSnapshot{{
				Key:  catalogKey{Origin: "", Year: 2024, Season: "秋"},
				Rows: []source.Anime{{ID: "render-old-1", Title: "星海旅记 序章", Cover: "3984.jpg"}},
			}}
			s.openGlobalSearch("星海", ui.Rect{}, "", false, false)
		}},
		{name: "26-global-search-preview", page: "browse", configure: func(s *State) {
			s.cachedSeasons = []catalogSnapshot{{
				Key:  catalogKey{Origin: "", Year: 2024, Season: "秋"},
				Rows: []source.Anime{{ID: "render-old-1", Title: "星海旅记 序章", Cover: "3984.jpg"}},
			}}
			s.cacheDetail(s.Catalog[0].ID, "", source.Detail{
				Anime: source.Anime{
					ID: s.Catalog[0].ID, Title: s.Catalog[0].Title, Cover: s.Catalog[0].Cover,
					Summary: s.Catalog[0].Summary, BroadcastStart: s.Catalog[0].BroadcastStart,
					OfficialURL: s.Catalog[0].OfficialURL, BangumiURL: s.Catalog[0].BangumiURL,
				},
				Groups: []source.Group{
					{ID: s.GroupIDs[0], Name: s.Groups[0], Count: s.GroupCounts[0]},
					{ID: s.GroupIDs[1], Name: s.Groups[1], Count: s.GroupCounts[1]},
					{ID: s.GroupIDs[2], Name: s.Groups[2], Count: s.GroupCounts[2]},
					{ID: s.GroupIDs[3], Name: s.Groups[3], Count: s.GroupCounts[3]},
				},
			})
			s.openGlobalSearch("星海", ui.Rect{}, "", false, false)
			s.previewGlobalSearchAnime(s.Catalog[0])
		}},
		{name: "27-download-file-conflict", page: "downloads", configure: fileConflictRenderFixture},
		{name: "27-download-file-conflict-narrow", page: "downloads", narrow: true, configure: fileConflictRenderFixture},
		{name: "27-download-file-conflict-large-text", page: "downloads", narrow: true, textScale: 2, scroll: 400, scrollY: 540, configure: fileConflictRenderFixture},
		{name: "27-download-file-conflict-large-text-detail", page: "downloads", narrow: true, textScale: 2, scroll: 1200, scrollY: 540, click: "处理文件冲突 render-download-1", configure: fileConflictRenderFixture},
		{name: "28-episode-file-conflict", page: "episodes", configure: fileConflictRenderFixture},
		{name: "28-episode-file-conflict-narrow", page: "episodes", narrow: true, configure: fileConflictRenderFixture},
		{name: "28-episode-file-conflict-large-text", page: "episodes", narrow: true, textScale: 2, scroll: 1200, configure: fileConflictRenderFixture},
		{name: "29-file-conflict-removal", page: "episodes", configure: func(s *State) {
			fileConflictRenderFixture(s)
			s.RemovePrompt, s.RemoveID = true, s.Downloads[0].ID
		}},
		{name: "29-file-conflict-removal-narrow", page: "episodes", narrow: true, configure: func(s *State) {
			fileConflictRenderFixture(s)
			s.RemovePrompt, s.RemoveID = true, s.Downloads[0].ID
		}},
		{name: "29-file-conflict-removal-large-text", page: "episodes", narrow: true, textScale: 2, configure: func(s *State) {
			fileConflictRenderFixture(s)
			s.RemovePrompt, s.RemoveID = true, s.Downloads[0].ID
		}},
		{name: "35-unfollow", page: "episodes", configure: followRemovalRenderFixture},
		{name: "35-unfollow-narrow", page: "episodes", narrow: true, configure: followRemovalRenderFixture, click: "同时删除本地文件"},
		{name: "35-unfollow-large-text", page: "episodes", narrow: true, textScale: 2, configure: followRemovalRenderFixture, click: "同时删除本地文件"},
	} {
		for _, appearance := range []string{appearanceLight, appearanceDark} {
			s := uiRenderFixture()
			s.Page, s.Appearance = screen.page, appearance
			if screen.configure != nil {
				screen.configure(s)
			}
			width, height := 1320, 860
			if screen.narrow {
				width, height = 1040, 720
			}
			opts := ui.TesterOptions{
				Dark:        appearance == appearanceDark,
				Preferences: ui.Preferences{TextScale: screen.textScale, ReduceMotion: screen.textScale != 0},
			}
			slot := slots[opts]
			if slot == nil {
				slot = &renderSlot{}
				slot.tt = ui.NewTesterWith(func(c *ui.Context) {
					if slot.view != nil {
						slot.view(c)
					} else {
						c.CloseToast("")
					}
				}, width, height, opts)
				slots[opts] = slot
			} else {
				slot.view = nil
				slot.tt.ClickAt(-100, -100)
				slot.tt.Frame()
				slot.tt.Advance(2 * time.Second)
			}
			slot.view = s.view
			slot.tt.SetSize(width, height)
			tt := slot.tt
			tt.Advance(500 * time.Millisecond)
			if screen.scroll != 0 {
				y := screen.scrollY
				if y == 0 {
					y = float32(height) / 2
				}
				tt.Scroll(float32(width)*.6, y, 0, screen.scroll)
				tt.Advance(500 * time.Millisecond)
			}
			if screen.hover != "" {
				target, found := tt.Find(screen.hover)
				if !found || target.W <= 0 || target.H <= 0 {
					return fmt.Errorf("render %s: %q has no rendered bounds", screen.name, screen.hover)
				}
				tt.Move(target.X+target.W/2, target.Y+target.H/2)
				tt.Advance(200 * time.Millisecond)
			}
			if screen.click != "" {
				if screen.menu != "" {
					if err := tt.Click(screen.menu); err != nil {
						return fmt.Errorf("render %s: %w", screen.name, err)
					}
					tt.Advance(300 * time.Millisecond)
				}
				if err := tt.Click(screen.click); err != nil {
					return fmt.Errorf("render %s: %w", screen.name, err)
				}
				tt.Advance(500 * time.Millisecond)
			}
			name := screen.name
			if appearance == appearanceDark {
				name += "-dark"
			}
			path := filepath.Join(dir, name+".png")
			if err := writeUIScreen(path, tt); err != nil {
				return fmt.Errorf("render %s: %w", name, err)
			}
		}
	}
	return nil
}

func writeUIScreen(path string, tt *ui.Tester) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	err = png.Encode(f, tt.Image())
	closeErr := f.Close()
	if err != nil {
		return err
	}
	return closeErr
}
