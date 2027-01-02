package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/steampixel007/Dipper/internal/core"
	"github.com/steampixel007/Dipper/internal/player"
	"github.com/steampixel007/Dipper/internal/source"
)

type sourceRoute struct {
	Label  string
	Origin string
}

var defaultSourceRoutes = []sourceRoute{
	{Label: "线路一（默认）：mikanani.me", Origin: source.DefaultOrigin},
	{Label: "线路二：mikanime.tv", Origin: "https://mikanime.tv"},
}

func (s *State) routeLabels() []string {
	labels := make([]string, len(s.SourceRoutes))
	for i, r := range s.SourceRoutes {
		labels[i] = r.Label
	}
	return labels
}

func (s *State) sourceOrigin(label string) string {
	for _, r := range s.SourceRoutes {
		if label == r.Label {
			return r.Origin
		}
	}
	return source.DefaultOrigin
}

func (s *State) sourceLabel(origin string) string {
	for _, r := range s.SourceRoutes {
		if origin == r.Origin {
			return r.Label
		}
	}
	return s.SourceRoutes[0].Label
}

func newState(dir string) *State {
	s := &State{Dir: dir, ConfigDir: dir, Platform: runtime.GOOS, Appearance: appearanceLight, CloseBehavior: closeAsk, Page: "browse", Day: -1, Group: -1, Checked: map[string]bool{}, KnownAnime: map[string]Anime{}, detailCache: map[string]cachedDetail{}, WatchByFile: map[string]core.WatchRecord{}, knownCompletion: map[string]bool{}, notifyBatches: map[string]*notifyBatch{}, notifyDebounce: 3 * time.Second, DownloadExistingChoice: true, PlayerMode: player.ModeAuto, NotifyDownloadComplete: true, Ctx: context.Background(), SourceRoutes: defaultSourceRoutes, SoftwareAuto: true, SoftwareUpdater: mygoSoftwareUpdater{}}
	if dir != "" {
		s.CoverDir = filepath.Join(dir, "covers")
	}
	s.Update = func(fn func()) { fn() }
	s.coverLoader.preparedDisk.limit = coverPreparedCap
	s.setCurrentSeason()
	s.Root, s.SaveError = initialDownloadRoot()
	s.downloadLimitDraft = downloadLimitText(s.DownloadLimit)
	s.loadTransferLimits(core.Settings{UploadLimitBytes: 1024 * 1024})
	s.SourceRoute = s.sourceLabel(source.DefaultOrigin)
	return s
}

func initialDownloadRoot() (string, string) {
	root, err := core.DefaultDownloadRoot()
	if err != nil {
		return "", "无法读取用户视频目录：" + err.Error()
	}
	return root, ""
}

func (s *State) setCurrentSeason() {
	now := time.Now()
	s.Year = strconv.Itoa(now.Year())
	s.Season = seasons[(int(now.Month())-1)/3]
}

func (s *State) currentSeason() {
	if s.Day != -1 {
		s.DayDirection = -1
	} else {
		s.DayDirection = 0
	}
	s.DayKeyboard = false
	s.setCurrentSeason()
	s.Day = -1
	s.Search = ""
	s.refreshCatalog()
}

func fromAnime(a source.Anime) Anime {
	day := -1
	if n, err := strconv.Atoi(a.Day); err == nil {
		day = n
	}
	return Anime{
		ID:             a.ID,
		Title:          a.Title,
		Cover:          coverURL(a.Cover),
		Day:            day,
		Source:         "蜜柑计划",
		Summary:        a.Summary,
		BroadcastStart: a.BroadcastStart,
		OfficialURL:    a.OfficialURL,
		BangumiURL:     a.BangumiURL,
	}
}

func mergeAnimeDetails(target, existing Anime) Anime {
	if target.Summary == "" {
		target.Summary = existing.Summary
	}
	if target.BroadcastStart == "" {
		target.BroadcastStart = existing.BroadcastStart
	}
	if target.OfficialURL == "" {
		target.OfficialURL = existing.OfficialURL
	}
	if target.BangumiURL == "" {
		target.BangumiURL = existing.BangumiURL
	}
	return target
}

func (s *State) refreshCatalog() {
	s.closeBrowseDetail()
	s.CatalogScroll = ui.ScrollState{}
	if s.Source == nil {
		return
	}
	s.retryVisibleCovers()
	if s.catalogCancel != nil {
		s.catalogCancel()
	}
	ctx, cancel := context.WithCancel(s.Ctx)
	s.catalogCancel = cancel
	s.catalogRevision++
	rev := s.catalogRevision
	year, _ := strconv.Atoi(s.Year)
	client, dir, update := s.Source, s.Dir, s.Update
	key := catalogKey{Origin: client.Origin(), Year: year, Season: s.Season}
	if s.catalogShown != key || len(s.Catalog) == 0 {
		s.clearCatalog()
		s.invalidateGlobalSearch()
		s.catalogShown = catalogKey{}
		s.catalogFromCache = false
		s.showCachedCatalog(key)
	}
	s.SourceLoading = true
	s.SourceError = ""
	loadDisk := s.needsCatalogCache(key.Origin)
	go func() {
		var diskSeasons []catalogSnapshot
		if loadDisk {
			diskSeasons = readCachedCatalogSeasons(dir, key.Origin)
			if len(diskSeasons) != 0 {
				update(func() {
					if rev == s.catalogRevision && s.SourceLoading && dir == s.Dir {
						s.restoreCatalogCache(key.Origin, diskSeasons)
						if s.catalogShown != key {
							s.showCachedCatalog(key)
						}
					}
				})
			}
		}
		rows, err := client.Catalog(ctx, key.Year, key.Season)
		if err == nil && client.Origin() == key.Origin {
			s.catalogDisk.write(ctx, dir, catalogSnapshot{Key: key, Rows: rows})
		}
		update(func() {
			if loadDisk && dir == s.Dir && s.needsCatalogCache(key.Origin) {
				s.restoreCatalogCache(key.Origin, diskSeasons)
			}
			if rev != s.catalogRevision {
				return
			}
			s.SourceLoading = false
			if err != nil {
				s.SourceError = sourceErrorMessage(err)
				return
			}
			s.setCatalog(key, rows)
			s.catalogFromCache = false
		})
	}()
}

func (s *State) showCachedCatalog(key catalogKey) {
	for _, snapshot := range s.cachedSeasons {
		if snapshot.Key == key && snapshot.Rows != nil {
			s.setCatalog(key, snapshot.Rows)
			s.catalogFromCache = true
			return
		}
	}
}

func (s *State) clearCatalog() {
	s.Catalog = nil
	s.catalogNormalizedTitles = nil
	s.catalogContentRevision++
	s.browseCatalogCache = browseCatalogCache{}
}

func (s *State) setCatalog(key catalogKey, rows []source.Anime) {
	s.invalidateGlobalSearch()
	s.Catalog = make([]Anime, 0, len(rows))
	s.catalogNormalizedTitles = make([]string, 0, len(rows))
	for _, row := range rows {
		anime := mergeAnimeDetails(fromAnime(row), s.KnownAnime[row.ID])
		s.Catalog = append(s.Catalog, anime)
		s.catalogNormalizedTitles = append(s.catalogNormalizedTitles, normalize(anime.Title))
		s.setKnownAnime(row.ID, anime)
	}
	s.catalogContentRevision++
	s.browseCatalogCache = browseCatalogCache{}
	s.catalogShown = key
	s.rememberCatalogSeason(key, rows)
}

type sourceFailureKind int

const (
	sourceFailureUnknown sourceFailureKind = iota
	sourceFailureTimeout
	sourceFailureConnection
	sourceFailureChallenge
	sourceFailureStructure
	sourceFailureNotFound
	sourceFailureTooLarge
	sourceFailureIncomplete
	sourceFailureRateLimited
	sourceFailureStatus
)

type sourceFailure struct {
	kind   sourceFailureKind
	status int
}

var sourceStatusPattern = regexp.MustCompile(`(?i)(?:http(?: status)?|status(?: code)?)\s*[:=]?\s*(\d{3})`)

func classifySourceErrorText(raw string) sourceFailure {
	text := strings.ToLower(strings.TrimSpace(raw))
	switch {
	case text == "":
		return sourceFailure{}
	case strings.Contains(text, "deadline exceeded"), strings.Contains(text, "timeout"), strings.Contains(text, "timed out"), strings.Contains(text, "超时"):
		return sourceFailure{kind: sourceFailureTimeout}
	case strings.Contains(text, "access challenge"), strings.Contains(text, "人机验证"), strings.Contains(text, "验证码"):
		return sourceFailure{kind: sourceFailureChallenge}
	case strings.Contains(text, "response structure"), strings.Contains(text, "unrecognized"),
		strings.Contains(text, "inconsistent response"), strings.Contains(text, "unexpected page structure"),
		strings.Contains(text, "页面结构"), strings.Contains(text, "结构发生变化"):
		return sourceFailure{kind: sourceFailureStructure}
	case strings.Contains(text, "exceeds size limit"), strings.Contains(text, "response too large"),
		strings.Contains(text, "body too large"), strings.Contains(text, "内容过大"):
		return sourceFailure{kind: sourceFailureTooLarge}
	case strings.Contains(text, "cannot confirm complete history"), strings.Contains(text, "incomplete history"),
		strings.Contains(text, "未能完整"):
		return sourceFailure{kind: sourceFailureIncomplete}
	case strings.Contains(text, "not found"), strings.Contains(text, "没有找到"), strings.Contains(text, "未找到"):
		return sourceFailure{kind: sourceFailureNotFound}
	case strings.Contains(text, "connection refused"), strings.Contains(text, "connection reset"),
		strings.Contains(text, "could not connect"), strings.Contains(text, "no connection could be made"),
		strings.Contains(text, "no such host"), strings.Contains(text, "network is unreachable"),
		strings.Contains(text, "dial tcp"), strings.Contains(text, "connectex"),
		strings.Contains(text, "连接失败"), strings.Contains(text, "连接不上"), strings.Contains(text, "无法连接"):
		return sourceFailure{kind: sourceFailureConnection}
	case strings.HasPrefix(text, "mikan:") && (strings.HasSuffix(text, ": eof") || strings.HasSuffix(text, "unexpected eof")):
		return sourceFailure{kind: sourceFailureConnection}
	}
	if match := sourceStatusPattern.FindStringSubmatch(text); match != nil {
		status, _ := strconv.Atoi(match[1])
		return sourceFailure{kind: sourceFailureStatus, status: status}
	}
	return sourceFailure{}
}

func classifySourceError(err error) sourceFailure {
	var httpErr *source.HTTPError
	switch {
	case errors.Is(err, source.ErrChallenge):
		return sourceFailure{kind: sourceFailureChallenge}
	case errors.Is(err, source.ErrStructure):
		return sourceFailure{kind: sourceFailureStructure}
	case errors.Is(err, source.ErrNotFound):
		return sourceFailure{kind: sourceFailureNotFound}
	case errors.Is(err, source.ErrResponseTooLarge):
		return sourceFailure{kind: sourceFailureTooLarge}
	case errors.Is(err, source.ErrIncompleteHistory):
		return sourceFailure{kind: sourceFailureIncomplete}
	case errors.As(err, &httpErr):
		return sourceFailure{kind: sourceFailureStatus, status: httpErr.StatusCode}
	case errors.Is(err, context.DeadlineExceeded):
		return sourceFailure{kind: sourceFailureTimeout}
	case errors.Is(err, context.Canceled):
		return sourceFailure{kind: sourceFailureConnection}
	case err != nil:
		return classifySourceErrorText(err.Error())
	}
	return sourceFailure{}
}

func sourceFailureMessage(failure sourceFailure) string {
	switch failure.kind {
	case sourceFailureTimeout:
		return "网络连接超时，请稍后再试。"
	case sourceFailureConnection:
		return "网络连接失败，请检查网络后重试。"
	case sourceFailureChallenge:
		return "来源网站要求人机验证，请稍后再试。"
	case sourceFailureStructure:
		return "来源页面的结构发生变化，请稍后再试。"
	case sourceFailureNotFound:
		return "没有找到这部番剧或字幕组，请返回后重试。"
	case sourceFailureTooLarge:
		return "来源网站返回的内容过大，请稍后再试。"
	case sourceFailureIncomplete:
		return "资源还没加载完整，请稍后再试。"
	case sourceFailureRateLimited:
		return "请求有些频繁，请稍后再试。"
	case sourceFailureStatus:
		switch failure.status {
		case 404:
			return "没有找到这部番剧或字幕组，请返回后重试。"
		case 429:
			return "请求有些频繁，请稍后再试。"
		}
		if failure.status >= 500 {
			return fmt.Sprintf("来源网站暂时不可用（%d），请稍后再试。", failure.status)
		}
		return fmt.Sprintf("来源网站拒绝了请求（%d），请稍后再试。", failure.status)
	}
	return "暂时无法获取来源网站的信息，请稍后再试。"
}

func sourceRouteFailureMessage(failure sourceFailure) string {
	switch failure.kind {
	case sourceFailureTimeout:
		return "这条线路连接超时，换一条线路试试。"
	case sourceFailureConnection:
		return "这条线路连接不上，换一条线路试试。"
	case sourceFailureChallenge:
		return "这条线路需要人机验证，稍后再试或换一条线路。"
	case sourceFailureStructure:
		return "这条线路返回的页面无法识别，换一条线路试试。"
	case sourceFailureNotFound:
		return "这条线路没有找到所需内容，换一条线路试试。"
	case sourceFailureTooLarge:
		return "这条线路返回的内容过大，换一条线路试试。"
	case sourceFailureIncomplete:
		return "这条线路没能完整加载资源，换一条线路试试。"
	case sourceFailureRateLimited:
		return "这条线路请求有些频繁，换一条线路试试。"
	case sourceFailureStatus:
		if failure.status == 404 {
			return "这条线路没有找到所需内容，换一条线路试试。"
		}
		if failure.status == 429 {
			return "这条线路请求有些频繁，换一条线路试试。"
		}
		if failure.status >= 500 {
			return fmt.Sprintf("这条线路暂时不可用（%d），换一条线路试试。", failure.status)
		}
		return fmt.Sprintf("这条线路暂时无法响应（%d），换一条线路试试。", failure.status)
	}
	return "这条线路暂时连不上，换一条线路试试。"
}

func sourceErrorMessage(err error) string {
	return sourceFailureMessage(classifySourceError(err))
}

func sourceLastErrorMessage(raw string) string {
	raw = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(raw), "检查更新失败："))
	if raw != "" && !strings.HasPrefix(raw, "mikan:") && raw != context.DeadlineExceeded.Error() && raw != "RSS 请求超时" {
		return raw
	}
	return sourceFailureMessage(classifySourceErrorText(raw))
}

func routeError(err error) string {
	if err == nil {
		return ""
	}
	return sourceRouteFailureMessage(classifySourceError(err))
}

func (s *State) switchSourceRoute(label string) {
	if s.Source == nil || s.SourceTesting {
		return
	}
	previousOrigin := s.Source.Origin()
	targetOrigin := s.sourceOrigin(label)
	// The dropdown writes the picked label into SourceRoute before OnChange runs,
	// so the route actually in effect is the engine's origin, not the label.
	if targetOrigin == previousOrigin {
		return
	}
	previousLabel := s.sourceLabel(previousOrigin)
	previousCatalog := s.catalogShown
	client, ctx, dir, update := s.Source, s.Ctx, s.Dir, s.Update
	yearStr, season := s.Year, s.Season
	year, _ := strconv.Atoi(yearStr)
	key := catalogKey{Origin: targetOrigin, Year: year, Season: season}
	s.SourceRoute = label
	s.SourceTesting = true
	s.SourceRouteError = ""
	s.Notice = ""
	go func() {
		if err := client.Retarget(targetOrigin); err != nil {
			update(func() {
				s.SourceRoute = previousLabel
				s.SourceTesting = false
				s.catalogShown = previousCatalog
				s.SourceRouteError = sourceRouteFailureMessage(classifySourceError(err))
			})
			return
		}
		rows, err := client.Catalog(ctx, year, season)
		var diskSeasons []catalogSnapshot
		if err == nil && client.Origin() == targetOrigin {
			s.catalogDisk.write(ctx, dir, catalogSnapshot{Key: key, Rows: rows})
			diskSeasons = readCachedCatalogSeasons(dir, targetOrigin)
		}
		update(func() {
			s.SourceTesting = false
			if err != nil {
				s.SourceRouteError = routeError(err)
				if rollbackErr := client.Retarget(previousOrigin); rollbackErr != nil {
					s.SourceRoute = s.sourceLabel(client.Origin())
					s.clearCatalog()
					s.invalidateGlobalSearch()
					s.catalogShown = catalogKey{}
					s.catalogFromCache = false
					s.SourceRouteError += "；切回原线路失败：" + routeError(rollbackErr)
				} else {
					s.SourceRoute = previousLabel
					s.catalogShown = previousCatalog
				}
				return
			}
			s.SourceRouteError = ""
			s.Notice = "已切换线路，现有追番不受影响。"
			s.clearDetailCache()
			if s.globalSearchCancel != nil {
				s.globalSearchCancel()
				s.globalSearchCancel = nil
			}
			s.globalSearchRevision++
			s.GlobalSearchLoading = false
			s.GlobalSearchError = ""
			s.GlobalSearchResults = nil
			s.GlobalSearchFromCache = false
			s.globalSearchActiveQuery = ""
			s.clearGlobalSearchPreview()
			s.cachedSeasons = nil
			s.cachedSeasonsLoaded = false
			s.cachedSeasonsLoadedOrigin = ""
			s.save()
			if s.Year == yearStr && s.Season == season && client.Origin() == targetOrigin {
				s.closeBrowseDetail()
				s.CatalogScroll = ui.ScrollState{}
				s.retryVisibleCovers()
				if s.catalogCancel != nil {
					s.catalogCancel()
					s.catalogCancel = nil
				}
				s.catalogRevision++
				s.SourceLoading = false
				s.SourceError = ""
				if dir == s.Dir {
					s.restoreCatalogCache(targetOrigin, diskSeasons)
				}
				s.setCatalog(key, rows)
				s.catalogFromCache = false
			} else {
				s.refreshCatalog()
			}
		})
	}()
}

func (s *State) prepareAnimeDetail(id, from string) {
	s.libraryPoster = libraryPosterNavigation{}
	s.browseDetailNav = browseDetailNavigation{}
	s.followDetailNav = followDetailNavigation{}
	if s.browseDetail != nil && s.browseDetail.cancel != nil {
		s.browseDetail.cancel()
		s.browseDetail.cancel = nil
		s.browseDetail.loading = false
	}
	s.AnimeID = id
	s.Page = "detail"
	s.Group = -1
	s.Groups = nil
	s.GroupIDs = nil
	s.GroupCounts = nil
	s.GroupPreviews = nil
	s.groupPreviewCache = nil
	s.altGroupCache = altGroupCache{}
	s.GroupCountLoading = false
	s.History = nil
	s.historyHashes = nil
	s.HistoryPreviewOnly = false
	s.setResourceList(nil)
	s.ChoosingGroup = false
	s.GroupSearch = ""
	s.Rule = Rule{}
	s.VersionSetup = true
	s.TitleSetup = false
	s.TitleRuleDraft = Rule{}
	s.Versions = nil
	s.VersionLanguage = s.defaultVersionLanguage()
	s.VersionPriority = s.SavedVersionPriority
	s.selectedGroupCoverage = subtitleCoverage{}
	s.ManualVersion = false
	s.UnclassifiedCount = 0
	s.CollectionCount = 0
	s.versionOptionsOpen = false
	s.ShowAllVersions = false
	s.showVersionTechnical = false
	s.ShowEpisodeDetails = false
	s.ShowOriginalTitles = false
	s.DownloadExistingChoice = true
	s.TitleTemplateID = ""
	s.TitleManualInput = false
	s.TitleShowAllSamples = false
	s.ActiveTitleWord, s.ActiveTitleRow = "", ""
	s.Checked = map[string]bool{}
	s.EditID = ""
	s.Editing = false
	s.Backfill = false
	s.ViewResources = false
	s.DetailReturn = from
	s.Keyword = ""
	s.WordOpen = false
	s.ShowAliases = false
	s.ShowViewRuleEditor = false
	s.UndoFilters, s.RedoFilters = nil, nil
	s.Suggestions = false
	s.FilterFeedback = ""
	s.AnyDraft = ""
	s.ResourceScroll = ui.ScrollState{}
	s.OnlyMatches = false
	s.EpisodeFilter = ""
	s.OnlyDownloaded = false
	s.OnlyNew = false
	s.Notice = ""
	s.HistoryError = ""
}

func (s *State) openAnime(id, from string) {
	s.prepareAnimeDetail(id, from)
	s.loadDetail(true)
}

// openFollowedResources opens an anime that already has a follow straight
// into its resource list; anime without a follow fall back to the normal
// version-selection flow.
func (s *State) openFollowedResources(id, from string) {
	s.prepareAnimeDetail(id, from)
	for _, sub := range s.Subscriptions {
		if sub.AnimeID == id {
			if s.Source != nil && s.cachedGroupMissingNewTitles(sub) {
				s.invalidateAnimeCaches(id)
			}
			s.EditID = sub.ID
			s.Backfill = true
			s.ViewResources = true
			s.VersionSetup = false
			s.Rule = cloneRule(sub.Rule)
			break
		}
	}
	s.loadDetail(true)
}

// openAnimeGroup opens an anime directly to a chosen subtitle group: if the
// user already follows that group, it enters its resource view; otherwise it
// opens version setup with that group preselected.
func (s *State) openAnimeGroup(id, groupID, from string) {
	s.prepareAnimeDetail(id, from)
	for _, sub := range s.Subscriptions {
		if sub.AnimeID == id && sub.GroupID == groupID {
			if s.Source != nil && s.cachedGroupMissingNewTitles(sub) {
				s.invalidateAnimeCaches(id)
			}
			s.EditID = sub.ID
			s.Backfill = true
			s.ViewResources = true
			s.VersionSetup = false
			s.Rule = cloneRule(sub.Rule)
			s.loadDetail(true)
			return
		}
	}
	s.loadDetailForGroup(true, groupID)
}

func (s *State) editSubscription(id string) {
	s.editSubscriptionWithMotion(id, false)
}

func (s *State) editSubscriptionWithMotion(id string, keyboard bool) {
	sub, ok := s.subscription(id)
	if !ok {
		return
	}
	fromBrowseHero := s.Page == "episodes" && s.LibraryReturn == browseDetailReturn
	s.prepareAnimeDetail(sub.AnimeID, "following")
	s.followDetailNav = followDetailNavigation{
		subID:          sub.ID,
		animeID:        sub.AnimeID,
		fromBrowseHero: fromBrowseHero,
		keyboard:       keyboard,
		focusBack:      true,
	}
	s.EditID = sub.ID
	s.Editing = true
	s.Rule = cloneRule(sub.Rule)
	s.loadDetail(true)
}

func (s *State) viewSubscriptionResources(id string) {
	s.viewSubscriptionResourcesWithMotion(id, false)
}

func (s *State) openPosterResources(id string, keyboard bool) {
	s.viewSubscriptionResourcesWithMotion(id, keyboard)
	s.followDetailNav.fromNewResources = true
	s.OnlyNew = true
}

func (s *State) viewSubscriptionResourcesWithMotion(id string, keyboard bool) {
	sub, ok := s.subscription(id)
	if !ok {
		return
	}
	if s.Source != nil && s.cachedGroupMissingNewTitles(sub) {
		s.invalidateAnimeCaches(sub.AnimeID)
	}
	fromBrowseHero := s.Page == "episodes" && s.LibraryReturn == browseDetailReturn
	s.prepareAnimeDetail(sub.AnimeID, "following")
	s.followDetailNav = followDetailNavigation{
		subID:          sub.ID,
		animeID:        sub.AnimeID,
		fromBrowseHero: fromBrowseHero,
		keyboard:       keyboard,
		focusBack:      true,
	}
	s.EditID = sub.ID
	s.Backfill = true
	s.ViewResources = true
	s.VersionSetup = false
	s.Rule = cloneRule(sub.Rule)
	s.Notice = ""
	s.loadDetail(true)
}

// openLibrary shows one follow's episode library: the anime's downloaded
// episodes, ready to play. The resource view behind it stays the way to pick
// releases or change the rule.
func (s *State) openLibrary(id string) {
	s.openLibraryFrom(id, "following")
}

func (s *State) openLibraryFrom(id, from string) {
	_, ok := s.subscription(id)
	if !ok {
		return
	}
	s.libraryPoster = libraryPosterNavigation{}
	s.browseDetailNav = browseDetailNavigation{}
	if from != browseDetailReturn {
		s.closeBrowseDetail()
	}
	s.LibraryID = id
	s.LibraryReturn = from
	s.LibraryMenuOpen = false
	s.EpisodesScroll = ui.ScrollState{}
	s.Page = "episodes"
	s.Notice = ""
}

func (s *State) refreshDetail() {
	s.invalidateAnimeCaches(s.AnimeID)
	s.loadDetail(false)
}

func (s *State) loadDetail(allowCache bool) {
	groupID := ""
	if s.hasGroup() {
		groupID = s.GroupIDs[s.Group]
	}
	s.loadDetailForGroup(allowCache, groupID)
}

func (s *State) loadDetailForGroup(allowCache bool, groupID string) {
	if s.Source == nil {
		if allowCache {
			if cached, ok := s.cachedDetail(s.AnimeID); ok {
				s.applyDetail(s.AnimeID, cached, "", groupID)
			}
		}
		return
	}
	if s.detailCancel != nil {
		s.detailCancel()
	}
	if s.historyCancel != nil {
		s.historyCancel()
	}
	s.historyRevision++
	s.detailRevision++
	rev := s.detailRevision
	id := s.AnimeID
	origin := s.Source.Origin()
	ctx, cancel := context.WithCancel(s.Ctx)
	s.detailCancel = cancel
	var metadata source.Detail
	var hasMetadata bool
	if allowCache {
		if cached, ok := s.cachedDetail(id); ok {
			s.DetailLoading = false
			s.GroupCountLoading = false
			s.DetailError = ""
			s.applyDetail(id, cached, "", groupID)
			if s.Core != nil {
				coreClient, title := s.Core, cached.Anime.Title
				go func() {
					folder, _ := coreClient.PreviewDirectory(core.Anime{ID: id, Title: title})
					if ctx.Err() != nil {
						return
					}
					s.Update(func() {
						if rev != s.detailRevision || s.AnimeID != id || origin != s.sourceOriginKey() {
							return
						}
						s.ProposedFolder = folder
					})
				}()
			}
			return
		}
		metadata, hasMetadata = s.cachedMetadata(id)
	}
	s.DetailLoading = true
	s.GroupCountLoading = false
	s.DetailError = ""
	go func() {
		d, err := fetchDetail(ctx, s.Source, id, metadata, hasMetadata)
		var previews []groupPreviewEntry
		if err == nil {
			previews = make([]groupPreviewEntry, len(d.Groups))
			for i, group := range d.Groups {
				if ctx.Err() != nil {
					return
				}
				previews[i] = computeGroupPreviewEntry(group.Preview)
			}
		}
		folder := ""
		if err == nil && s.Core != nil {
			folder, _ = s.Core.PreviewDirectory(core.Anime{ID: id, Title: d.Anime.Title})
		}
		s.Update(func() {
			if rev != s.detailRevision || s.AnimeID != id || origin != s.sourceOriginKey() {
				return
			}
			s.DetailLoading = false
			if err != nil {
				s.forgetMetadata(id)
				s.DetailError = sourceErrorMessage(err)
				return
			}
			s.cacheDetail(id, origin, d)
			s.applyPreparedDetail(id, d, folder, groupID, previews)
		})
	}()
}

func (s *State) applyDetail(id string, d source.Detail, folder, previousGroupID string) {
	s.applyPreparedDetail(id, d, folder, previousGroupID, nil)
}

func (s *State) applyPreparedDetail(id string, d source.Detail, folder, previousGroupID string, previews []groupPreviewEntry) {
	a := fromAnime(d.Anime)
	if old, ok := s.KnownAnime[id]; ok && a.Day < 0 {
		a.Day = old.Day
	}
	s.setKnownAnime(id, a)
	if s.browseDetail != nil && s.browseDetail.anime.ID == id {
		s.browseDetail.anime.Summary = a.Summary
		s.browseDetail.anime.BroadcastStart = a.BroadcastStart
		s.browseDetail.anime.OfficialURL = a.OfficialURL
		s.browseDetail.anime.BangumiURL = a.BangumiURL
		s.browseDetail.groups = slices.Clone(d.Groups)
		s.browseDetail.loaded = true
		s.browseDetail.loading = false
		s.browseDetail.failed = false
	}
	s.ProposedFolder = folder
	s.Groups = nil
	s.GroupIDs = nil
	s.GroupCounts = nil
	s.GroupPreviews = nil
	var hydratedPreviews []groupPreviewEntry
	for i, g := range d.Groups {
		count, previewRows := g.Count, g.Preview
		if count < 0 {
			if entry, ok := s.peekCachedHistory(id, g.ID); ok {
				count = len(entry.rows)
				previewRows = entry.rows
				if previews != nil && i < len(previews) {
					previews[i] = entry.preview
				} else {
					if hydratedPreviews == nil {
						hydratedPreviews = make([]groupPreviewEntry, len(d.Groups))
					}
					hydratedPreviews[i] = entry.preview
				}
			}
		}
		s.Groups = append(s.Groups, g.Name)
		s.GroupIDs = append(s.GroupIDs, g.ID)
		s.GroupCounts = append(s.GroupCounts, count)
		s.GroupPreviews = append(s.GroupPreviews, previewRows)
	}
	if previews == nil {
		if hydratedPreviews == nil {
			s.precomputeGroupPreviews()
		} else {
			for i, rows := range s.GroupPreviews {
				if len(hydratedPreviews[i].resources) == 0 && len(rows) > 0 {
					hydratedPreviews[i] = computeGroupPreviewEntry(rows)
				}
			}
			s.groupPreviewCache = hydratedPreviews
			s.altGroupCache = altGroupCache{}
		}
	} else {
		s.groupPreviewCache = previews
		s.altGroupCache = altGroupCache{}
	}
	if s.EditID != "" {
		for _, sub := range s.Subscriptions {
			if sub.ID == s.EditID {
				for i, gid := range s.GroupIDs {
					if gid == sub.GroupID {
						s.Group = i
						s.loadGroupHistory(i)
						return
					}
				}
			}
		}
	}
	if previousGroupID != "" {
		if index := slices.Index(s.GroupIDs, previousGroupID); index >= 0 {
			s.Group = index
			s.loadGroupHistory(index)
			return
		}
	}
	s.Group = -1
	if s.EditID == "" && len(d.Groups) > 0 {
		s.selectDefaultGroup()
	}
}

func (s *State) selectDefaultGroup() {
	s.GroupCountLoading = false
	if s.hasGroup() || s.ChoosingGroup || s.EditID != "" {
		return
	}
	best := s.bestDefaultGroup()
	if best >= 0 {
		s.setGroup(best)
		s.loadGroupHistory(best)
	}
}

func (s *State) loadGroupHistory(index int) {
	if index < 0 || index >= len(s.GroupIDs) {
		return
	}
	if entry, ok := s.cachedHistory(s.AnimeID, s.GroupIDs[index]); ok {
		if s.historyCancel != nil {
			s.historyCancel()
			s.historyCancel = nil
		}
		s.historyRevision++
		if index < len(s.GroupCounts) {
			s.GroupCounts[index] = len(entry.rows)
		}
		if index < len(s.GroupPreviews) {
			s.GroupPreviews[index] = entry.rows
			s.invalidateGroupPreview(index)
			if index < len(s.groupPreviewCache) {
				s.groupPreviewCache[index] = entry.preview
			}
		}
		s.publishHistory(entry.rows, &entry.preview)
		return
	}
	if index < len(s.GroupPreviews) && index < len(s.GroupCounts) &&
		s.GroupCounts[index] >= 0 && len(s.GroupPreviews[index]) == s.GroupCounts[index] &&
		(s.GroupCounts[index] > 0 || s.GroupPreviews[index] != nil) {
		if s.historyCancel != nil {
			s.historyCancel()
			s.historyCancel = nil
		}
		s.historyRevision++
		s.setHistory(s.GroupPreviews[index])
		return
	}
	if index < len(s.GroupPreviews) && len(s.GroupPreviews[index]) > 0 {
		s.setPreviewHistory(s.groupPreviewData(index))
	}
	s.refreshHistory()
}

func (s *State) chooseGroup(index int) {
	s.chooseGroupWithVersion(index, nil)
}

func (s *State) chooseGroupWithVersion(index int, version *core.ReleaseVersion) {
	if s.ViewResources {
		return
	}
	if index < 0 || index >= len(s.GroupIDs) {
		return
	}
	if s.Group != index {
		futureOnly := s.comparingVersions() && !s.DownloadExistingChoice
		s.setGroup(index)
		if !s.Editing {
			s.DownloadExistingChoice = !futureOnly
			if version != nil {
				// Publish the explicit choice before loading either a preview or full history.
				s.Rule = Rule{Version: version, VersionFormat: core.CurrentReleaseVersionFormat}
				s.ManualVersion = true
			}
		}
		s.loadGroupHistory(index)
	} else if version != nil && !s.Editing {
		if s.Rule.Version == nil || *s.Rule.Version != *version {
			s.pickVersion(*version, true)
		} else if s.HistoryPreviewOnly {
			s.ManualVersion = true
		}
	}
	s.ChoosingGroup = false
}

func (s *State) setGroup(index int) {
	s.Group = index
	s.selectedGroupCoverage = subtitleCoverage{}
	if prefs := s.versionPreferences(); prefs.order[0] != core.SubtitleUnknown && s.bestDefaultGroup() == index {
		// Keep the version shown in the recommended group's preview.
		s.selectedGroupCoverage = s.bestDefaultGroupCache.coverage
	}
	s.EditID = ""
	s.Editing = false
	s.Backfill = false
	s.Rule = Rule{}
	for _, sub := range s.Subscriptions {
		if sub.AnimeID == s.AnimeID && sub.GroupID == s.GroupIDs[index] {
			s.EditID = sub.ID
			s.Editing = true
			s.Rule = cloneRule(sub.Rule)
		}
	}
	s.Checked = map[string]bool{}
	s.UndoFilters, s.RedoFilters = nil, nil
	s.FilterFeedback = ""
	s.WordOpen = false
	s.Suggestions = false
	s.TitleSetup = false
	s.TitleRuleDraft = Rule{}
	s.TitleTemplateID = ""
	s.TitleManualInput = false
	s.TitleShowAllSamples = false
	s.ManualVersion = false
	s.versionOptionsOpen = false
	s.ShowAllVersions = false
	s.showVersionTechnical = false
	s.ShowEpisodeDetails = false
	s.DownloadExistingChoice = true
	s.HistoryPreviewOnly = false
	s.ActiveTitleWord, s.ActiveTitleRow = "", ""
	s.Keyword = ""
	s.ResourceScroll = ui.ScrollState{}
	s.EpisodeFilter = ""
	s.OnlyMatches = false
}

func (s *State) refreshHistory() {
	if s.Source == nil || s.Group < 0 || s.Group >= len(s.GroupIDs) {
		return
	}
	if s.historyCancel != nil {
		s.historyCancel()
	}
	ctx, cancel := context.WithCancel(s.Ctx)
	s.historyCancel = cancel
	s.historyRevision++
	rev := s.historyRevision
	animeID, groupID := s.AnimeID, s.GroupIDs[s.Group]
	origin := s.sourceOriginKey()
	s.forgetHistory(origin, animeID, groupID)
	groupIndex := s.Group
	s.HistoryLoading = true
	s.HistoryError = ""
	s.History = nil
	s.historyHashes = nil
	if !s.HistoryPreviewOnly {
		s.setResourceList(nil)
	}
	go func() {
		rows, err := s.Source.History(ctx, animeID, groupID)
		if ctx.Err() != nil {
			return
		}
		var preview groupPreviewEntry
		if err == nil {
			preview = computeGroupPreviewEntry(rows)
			preview.historyHashes(rows)
		}
		s.Update(func() {
			if rev != s.historyRevision || s.AnimeID != animeID || s.sourceOriginKey() != origin ||
				s.Group < 0 || s.Group >= len(s.GroupIDs) || s.GroupIDs[s.Group] != groupID || ctx.Err() != nil {
				return
			}
			s.HistoryLoading = false
			if err != nil {
				s.HistoryPreviewOnly = false
				s.setResourceList(nil)
				s.HistoryError = sourceErrorMessage(err)
				return
			}
			cached := s.cacheHistory(origin, animeID, groupID, rows, preview)
			if groupIndex >= 0 && groupIndex < len(s.GroupCounts) {
				s.GroupCounts[groupIndex] = len(rows)
			}
			if cached && groupIndex >= 0 && groupIndex < len(s.GroupPreviews) {
				s.GroupPreviews[groupIndex] = rows
				s.invalidateGroupPreview(groupIndex)
				if groupIndex < len(s.groupPreviewCache) {
					s.groupPreviewCache[groupIndex] = preview
				}
			}
			s.publishHistory(rows, &preview)
		})
	}()
}

func buildResources(rows []source.Resource) []Resource {
	list := make([]Resource, len(rows))
	workers := min(4, runtime.GOMAXPROCS(0), len(rows)/32)
	if workers < 2 {
		parseResources(list, rows)
		return list
	}
	var wg sync.WaitGroup
	for i := range workers {
		start, end := i*len(rows)/workers, (i+1)*len(rows)/workers
		wg.Go(func() { parseResources(list[start:end], rows[start:end]) })
	}
	wg.Wait()
	return list
}

func parseResources(list []Resource, rows []source.Resource) {
	for i, r := range rows {
		version := core.ParseReleaseVersion(r.Title)
		list[i] = Resource{ID: r.ID, Title: r.Title, Published: r.Published, Episode: core.ParseReleaseContent(r.Title).Episode, Bytes: r.Size, MB: legacySizeMB(r.Size), Tokens: core.ReleaseTags(r.Title), Version: &version}
	}
}

func (s *State) setPreviewHistory(preview groupPreviewEntry) {
	s.HistoryPreviewOnly = true
	s.HistoryError = ""
	s.History = nil
	s.historyHashes = nil
	s.setResourceList(preview.resources)
	s.setupVersionsFrom(&preview)
	s.initSelection()
}

func (s *State) setHistory(rows []source.Resource) {
	if s.Group >= 0 && s.Group < len(s.groupPreviewCache) && s.groupPreviewCache[s.Group].matches(rows) {
		s.publishHistory(rows, &s.groupPreviewCache[s.Group])
		return
	}
	preview := computeGroupPreviewEntry(rows)
	s.publishHistory(rows, &preview)
}

func (s *State) publishHistory(rows []source.Resource, preview *groupPreviewEntry) {
	s.HistoryPreviewOnly = false
	s.HistoryLoading = false
	s.HistoryError = ""
	s.History = rows
	s.historyHashes = preview.historyHashes(rows)
	s.setResourceList(preview.resources)
	s.setupVersionsFrom(preview)
	s.initSelection()
	s.Notice = fmt.Sprintf("已加载 %d 条历史资源", len(rows))
}

func (s *State) resources() []Resource { return s.ResourceList }
