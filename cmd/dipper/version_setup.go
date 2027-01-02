package main

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/steampixel007/Dipper/internal/core"
	"github.com/steampixel007/Dipper/internal/source"
)

type versionPriority int

const (
	preferQuality versionPriority = iota
	preferCompatibility
	preferSize
)

type versionOption struct {
	core.ReleaseVersion
	manualOnly   bool
	count        int
	episodes     int
	typicalBytes int64
}

type versionPreferences struct {
	filter   core.SubtitleLanguage
	priority versionPriority
	order    subtitleLanguageOrder
}

type versionRanking struct {
	versionPreferences
	mainstreamMin int
	preferredMin  int
}

func (s *State) versionPreferences() versionPreferences {
	prefs := versionPreferences{filter: s.VersionLanguage, priority: s.VersionPriority}
	if prefs.filter == core.SubtitleUnknown {
		prefs.order = s.SubtitleLanguages
	}
	return prefs
}

type detailStep string

const (
	detailStepNone           detailStep = ""
	detailStepDetailLoading  detailStep = "detail-loading"
	detailStepDetailError    detailStep = "detail-error"
	detailStepNoGroups       detailStep = "no-groups"
	detailStepGroupPicker    detailStep = "group-picker"
	detailStepHistoryLoading detailStep = "history-loading"
	detailStepHistoryError   detailStep = "history-error"
	detailStepVersionCard    detailStep = "version-card"
	detailStepTitleSample    detailStep = "title-sample"
	detailStepTitleRule      detailStep = "title-rule"
)

type detailStepNavigation struct {
	animeID      string
	lastStep     detailStep
	dir          int
	keyboard     bool
	entered      bool
	fadePending  bool
	fadeStarted  time.Time
	focusTarget  string
	focusPending bool
}

type wordPanelMotion struct {
	lastRow     string
	lastWord    string
	fadeStarted time.Time
}

func versionChoiceKey(v core.ReleaseVersion) string {
	return fmt.Sprintf("version-%x", hashReleaseVersion(resourceHashOffset, v))
}

func (s *State) titleSetupStepOne() bool {
	return s.TitleTemplateID == "" && !hasTitleConditions(s.Rule) && !s.TitleManualInput && len(s.resources()) > 0
}

func (s *State) focusedDetailStep() detailStep {
	switch {
	case s.DetailLoading:
		return detailStepDetailLoading
	case s.DetailError != "":
		return detailStepDetailError
	case len(s.Groups) == 0 && s.GroupSearch == "":
		return detailStepNoGroups
	case !s.hasGroup() || s.ChoosingGroup:
		return detailStepGroupPicker
	case s.HistoryLoading && !s.HistoryPreviewOnly:
		return detailStepHistoryLoading
	case s.HistoryError != "":
		return detailStepHistoryError
	case s.TitleSetup:
		if s.titleSetupStepOne() {
			return detailStepTitleSample
		}
		return detailStepTitleRule
	default:
		return detailStepVersionCard
	}
}

func detailStepDirection(prev, curr detailStep) int {
	switch {
	case curr == detailStepGroupPicker && (prev == detailStepVersionCard || prev == detailStepTitleSample || prev == detailStepTitleRule):
		return 1
	case prev == detailStepGroupPicker && (curr == detailStepVersionCard || curr == detailStepTitleSample || curr == detailStepTitleRule):
		return -1
	case prev == detailStepVersionCard && (curr == detailStepTitleSample || curr == detailStepTitleRule):
		return 1
	case (prev == detailStepTitleSample || prev == detailStepTitleRule) && curr == detailStepVersionCard:
		return -1
	case prev == detailStepTitleSample && curr == detailStepTitleRule:
		return 1
	case prev == detailStepTitleRule && curr == detailStepTitleSample:
		return -1
	default:
		return 0
	}
}

func (s *State) requestDetailStepFocus(target string, keyboard bool) {
	if s.Page != "detail" {
		return
	}
	s.detailStepNav.keyboard = keyboard
	s.detailStepNav.focusTarget = target
	s.detailStepNav.focusPending = true
}

func (s *State) consumeDetailStepFocus(target string, el ui.Element) bool {
	if !s.detailStepNav.focusPending || s.detailStepNav.focusTarget != target || !el.Valid() || el.IsDisabled() {
		return false
	}
	s.detailStepNav.focusPending = false
	s.detailStepNav.focusTarget = ""
	el.Focus(ui.FocusOptions{PreventScroll: true})
	return true
}

func (s *State) openDetailGroupPicker(keyboard bool) {
	s.ChoosingGroup = true
	s.requestDetailStepFocus("group-picker", keyboard)
}

func (s *State) closeDetailGroupPicker(keyboard bool) {
	s.ChoosingGroup = false
	s.requestDetailStepFocus("group-return", keyboard)
}

func (s *State) switchVersionModeWithMotion(manual, keyboard bool) {
	s.switchVersionMode(manual)
	if manual {
		s.requestDetailStepFocus("title-enter", keyboard)
		return
	}
	s.requestDetailStepFocus("version-return", keyboard)
}

func (s *State) fadeDetailStepNavigation(c *ui.Context, host ui.Element) {
	nav := &s.detailStepNav
	startNow := nav.fadeStarted.IsZero() && nav.fadePending
	if startNow || !s.reducedMotion(c) || s.windowResized {
		nav.fadePending = false
	}
	if opacity, active := s.stepReducedFade(c, &nav.fadeStarted, startNow, false); active {
		host.Opacity(opacity)
	}
}

func (s *State) focusedVersionSetup() bool {
	return !s.viewingResources()
}

func collectVersions(resources []Resource) ([]versionOption, int, int) {
	var versions []versionOption
	indexByVersion := map[core.ReleaseVersion]int{}
	var sizes [][]int64
	var episodeSets []map[string]bool
	collections, unclassified := 0, 0
	for _, resource := range resources {
		version := resource.releaseVersion()
		if version.Collection {
			collections++
			continue
		}
		if version.Ambiguous || version == (core.ReleaseVersion{}) {
			unclassified++
			continue
		}
		index, found := indexByVersion[version]
		if !found {
			index = len(versions)
			indexByVersion[version] = index
			versions = append(versions, versionOption{ReleaseVersion: version, manualOnly: true})
			sizes = append(sizes, nil)
			episodeSets = append(episodeSets, map[string]bool{})
		}
		versions[index].count++
		if !resource.automaticChoice() {
			continue
		}
		versions[index].manualOnly = false
		if resource.Episode != "" {
			episodeSets[index][resource.Episode] = true
		}
		if bytes := sizeBytes(resource.Bytes, resource.MB); bytes > 0 {
			sizes[index] = append(sizes[index], bytes)
		}
	}
	for index := range versions {
		versions[index].episodes = len(episodeSets[index])
		if len(sizes[index]) > 0 {
			slices.Sort(sizes[index])
			versions[index].typicalBytes = sizes[index][len(sizes[index])/2]
		}
	}
	return versions, collections, unclassified
}

func (s *State) setupVersions() {
	s.setupVersionsFrom(nil)
}

func (s *State) setupVersionsFrom(preview *groupPreviewEntry) {
	s.VersionSetup = !s.Backfill && !s.ViewResources
	if !s.VersionSetup {
		s.Rule.Version = nil
		s.Versions = nil
		s.CollectionCount, s.UnclassifiedCount = 0, 0
		return
	}
	if preview != nil {
		// Sorting follows the current preferences, not the preview's source order.
		s.Versions = slices.Clone(preview.versions)
		s.CollectionCount, s.UnclassifiedCount = preview.collections, preview.unclassified
	} else {
		s.Versions, s.CollectionCount, s.UnclassifiedCount = collectVersions(s.resources())
	}
	s.sortVersions()
	if s.EditID != "" {
		s.TitleSetup = s.Rule.Version == nil
		s.OnlyMatches = !s.TitleSetup
		if s.Rule.Version != nil && s.VersionLanguage != core.SubtitleUnknown &&
			!versionMatchesLanguage(versionOption{ReleaseVersion: *s.Rule.Version}, s.VersionLanguage) {
			s.VersionLanguage = core.SubtitleUnknown
		}
		if s.TitleSetup && !hasTitleConditions(s.Rule) {
			s.TitleManualInput = true
		}
		return
	}
	if len(s.Versions) == 0 && len(s.resources()) > 0 && !s.HistoryPreviewOnly {
		s.TitleSetup = true
		s.Rule = Rule{}
		s.OnlyMatches = true
		s.Checked = map[string]bool{}
		return
	}
	if !s.TitleSetup {
		if s.ManualVersion && s.Rule.Version != nil {
			if slices.ContainsFunc(s.Versions, func(option versionOption) bool {
				return option.ReleaseVersion == *s.Rule.Version
			}) {
				s.OnlyMatches = true
				s.Checked = map[string]bool{}
				s.initSelection()
			} else {
				s.Rule = Rule{}
				s.Checked = map[string]bool{}
				s.ManualVersion = false
				s.versionOptionsOpen = true
			}
			return
		}
		s.applyRecommendedVersion()
	}
}

func versionMatchesLanguage(option versionOption, language core.SubtitleLanguage) bool {
	return language == core.SubtitleUnknown || option.Language&language != 0
}

func mainstreamEpisodeThreshold(versions []versionOption, language core.SubtitleLanguage) int {
	maxEpisodes := 0
	for _, option := range versions {
		if !versionMatchesLanguage(option, language) {
			continue
		}
		if option.episodes > maxEpisodes {
			maxEpisodes = option.episodes
		}
	}
	if maxEpisodes < 3 {
		return 0
	}
	return max(2, (maxEpisodes+1)/2)
}

func (order subtitleLanguageOrder) maxEpisodes(versions []versionOption) int {
	maxEpisodes := 0
	for _, option := range versions {
		if !option.manualOnly && order.rank(option.Language) > 0 {
			maxEpisodes = max(maxEpisodes, option.episodes)
		}
	}
	return maxEpisodes
}

func (prefs versionPreferences) ranking(versions []versionOption) versionRanking {
	rank := versionRanking{versionPreferences: prefs, mainstreamMin: mainstreamEpisodeThreshold(versions, prefs.filter)}
	if prefs.order[0] != core.SubtitleUnknown {
		rank.preferredMin = max(0, prefs.order.maxEpisodes(versions)-1)
	}
	return rank
}

func compatibilityScore(option versionOption) int {
	score := 0
	switch option.Container {
	case "MP4":
		score += 40
	case "":
		score += 15
	case "MKV":
		score += 5
	}
	switch option.Video {
	case "AVC":
		score += 30
	case "":
		score += 15
	case "HEVC":
		score += 5
	}
	switch option.Subtitles {
	case "内嵌":
		score += 20
	case "":
		score += 10
	case "内封":
		score += 5
	}
	if option.BitDepth <= 8 {
		score += 15
	}
	if !option.HDR {
		score += 15
	}
	if option.Audio == "" || option.Audio == "AAC" {
		score += 10
	} else {
		score += 5
	}
	return score
}

func isStrictlyCompatible(option versionOption) bool {
	return (option.Container == "MP4" || option.Container == "") &&
		(option.Video == "AVC" || option.Video == "") &&
		(option.Audio == "" || option.Audio == "AAC") &&
		option.BitDepth <= 8 && !option.HDR &&
		option.Subtitles != "外挂" && option.Subtitles != "内封"
}

func compareVersionQuality(left, right versionOption) int {
	if order := cmp.Compare(left.Height, right.Height); order != 0 {
		return order
	}
	rank := func(source string) int {
		switch source {
		case "BD":
			return 4
		case "WEB-DL":
			return 3
		case "WEB", "WEBRip":
			return 2
		case "TV", "DVD":
			return 1
		default:
			return 0
		}
	}
	return cmp.Compare(rank(left.Source), rank(right.Source))
}

func codecCompressionRank(video string) int {
	switch video {
	case "AV1":
		return 3
	case "HEVC":
		return 2
	case "AVC":
		return 1
	default:
		return 0
	}
}

func (rank versionRanking) compare(left, right versionOption) int {
	if left.manualOnly != right.manualOnly {
		if left.manualOnly {
			return -1
		}
		return 1
	}
	leftRank, rightRank := 0, 0
	if rank.order[0] != core.SubtitleUnknown && !left.manualOnly {
		leftRank, rightRank = rank.order.rank(left.Language), rank.order.rank(right.Language)
	}
	if leftRank > 0 || rightRank > 0 {
		if leftRank == 0 || rightRank == 0 {
			if leftRank > 0 {
				return 1
			}
			return -1
		}
		leftClose := left.episodes >= rank.preferredMin
		rightClose := right.episodes >= rank.preferredMin
		if !leftClose || !rightClose {
			if order := cmp.Compare(left.episodes, right.episodes); order != 0 {
				return order
			}
		} else if order := cmp.Compare(leftRank, rightRank); order != 0 {
			return order
		}
	} else if rank.mainstreamMin > 0 {
		leftMain := left.episodes >= rank.mainstreamMin
		rightMain := right.episodes >= rank.mainstreamMin
		if leftMain != rightMain {
			if leftMain {
				return 1
			}
			return -1
		}
	}
	if leftRank == 0 && rightRank == 0 && rank.filter == core.SubtitleUnknown {
		leftChinese, rightChinese := hasChineseSubtitles(left.Language), hasChineseSubtitles(right.Language)
		if leftChinese != rightChinese {
			if leftChinese {
				return 1
			}
			return -1
		}
	}
	switch rank.priority {
	case preferCompatibility:
		if order := cmp.Compare(compatibilityScore(left), compatibilityScore(right)); order != 0 {
			return order
		}
		if order := compareVersionQuality(left, right); order != 0 {
			return order
		}
	case preferSize:
		leftKnown, rightKnown := left.typicalBytes > 0, right.typicalBytes > 0
		if leftKnown != rightKnown {
			if leftKnown {
				return 1
			}
			return -1
		}
		if leftKnown {
			if order := cmp.Compare(right.typicalBytes, left.typicalBytes); order != 0 {
				return order
			}
		} else {
			if left.Height > 0 && right.Height > 0 && left.Height != right.Height {
				return cmp.Compare(right.Height, left.Height)
			}
			if order := cmp.Compare(codecCompressionRank(left.Video), codecCompressionRank(right.Video)); order != 0 {
				return order
			}
		}
	default:
		if order := compareVersionQuality(left, right); order != 0 {
			return order
		}
	}
	if order := cmp.Compare(left.episodes, right.episodes); order != 0 {
		return order
	}
	return cmp.Compare(left.count, right.count)
}

func (rank versionRanking) recommended(versions []versionOption) int {
	best := -1
	for index, option := range versions {
		if !versionMatchesLanguage(option, rank.filter) {
			continue
		}
		if best < 0 || rank.compare(option, versions[best]) > 0 {
			best = index
		}
	}
	return best
}

func (rank versionRanking) sort(versions []versionOption) {
	slices.SortStableFunc(versions, func(left, right versionOption) int {
		leftMatch := versionMatchesLanguage(left, rank.filter)
		rightMatch := versionMatchesLanguage(right, rank.filter)
		if leftMatch != rightMatch {
			if leftMatch {
				return -1
			}
			return 1
		}
		return -rank.compare(left, right)
	})
}

func (s *State) sortVersions() {
	if len(s.Versions) > 1 {
		s.currentVersionRanking().sort(s.Versions)
	}
}

func (s *State) currentVersionRanking() versionRanking {
	rank := s.versionPreferences().ranking(s.Versions)
	if rank.order == s.selectedGroupCoverage.order {
		rank.preferredMin = max(rank.preferredMin, s.selectedGroupCoverage.minimum)
	}
	return rank
}

func (s *State) recommendedVersion() int {
	return s.currentVersionRanking().recommended(s.Versions)
}

func (s *State) applyRecommendedVersion() {
	s.ManualVersion = false
	s.sortVersions()
	index := s.recommendedVersion()
	if index < 0 {
		s.Rule = Rule{}
		s.Checked = map[string]bool{}
		return
	}
	s.pickVersion(s.Versions[index].ReleaseVersion, false)
}

func (s *State) pickVersion(version core.ReleaseVersion, manual bool) {
	s.Rule = Rule{Version: &version, VersionFormat: core.CurrentReleaseVersionFormat}
	s.ManualVersion = manual
	s.OnlyMatches = true
	s.EpisodeFilter = ""
	s.Checked = map[string]bool{}
	s.initSelection()
}

type groupCandidate struct {
	index        int
	nonEmpty     bool
	langTier     int
	rawPenalty   bool
	hasVersions  bool
	bestEpisodes int
	bestOption   versionOption
	truncated    bool
	count        int
}

func isRawGroupName(name string) bool {
	return strings.Contains(name, "生肉") || strings.Contains(name, "不明字幕")
}

type groupPreviewEntry struct {
	ready          bool
	resources      []Resource
	signature      uint64
	summary        string
	versions       []versionOption
	sortedVersions []versionOption
	sortedBestVer  int
	sortedRank     versionRanking
	sortedReady    bool
	episodeCount   int
	collections    int
	unclassified   int
	magnets        []string
	hashes         map[string]string
}

type subtitleCoverage struct {
	order   subtitleLanguageOrder
	minimum int
}

type bestDefaultGroupCache struct {
	ready     bool
	signature uint64
	prefs     versionPreferences
	coverage  subtitleCoverage
	result    int
}

type altGroupCache struct {
	ready     bool
	signature uint64
	group     int
	language  core.SubtitleLanguage
	priority  versionPriority
	result    int
}

func groupPreviewSignature(preview []source.Resource) uint64 {
	hash := resourceHashOffset
	hash = hashUint64(hash, uint64(len(preview)))
	for _, r := range preview {
		hash = hashString(hash, r.ID)
		hash = hashString(hash, r.Title)
		hash = hashUint64(hash, uint64(r.Size))
		hash = hashString(hash, r.Published)
	}
	return hash
}

func (entry groupPreviewEntry) matches(preview []source.Resource) bool {
	if !entry.ready || len(entry.resources) != len(preview) {
		return false
	}
	for i := range preview {
		raw, parsed := &preview[i], &entry.resources[i]
		if raw.ID != parsed.ID || raw.Title != parsed.Title || raw.Size != parsed.Bytes || raw.Published != parsed.Published {
			return false
		}
	}
	return true
}

func computeGroupPreviewEntry(preview []source.Resource) groupPreviewEntry {
	entry := groupPreviewEntry{ready: true, signature: groupPreviewSignature(preview)}
	if len(preview) == 0 {
		return entry
	}
	resources := buildResources(preview)
	entry.resources = resources
	entry.versions, entry.collections, entry.unclassified = collectVersions(resources)
	versions := entry.versions
	eps := map[string]bool{}
	for _, r := range resources {
		if r.Episode != "" {
			eps[r.Episode] = true
		}
	}
	entry.episodeCount = len(eps)
	if len(versions) == 0 {
		return entry
	}
	var heights []int
	var combinedLang core.SubtitleLanguage
	containers := map[string]bool{}
	for _, option := range versions {
		if option.Height > 0 && !slices.Contains(heights, option.Height) {
			heights = append(heights, option.Height)
		}
		combinedLang |= option.Language
		if option.Container != "" {
			containers[option.Container] = true
		}
	}
	slices.SortFunc(heights, func(a, b int) int { return cmp.Compare(b, a) })
	var parts []string
	if len(heights) > 0 {
		limit := min(2, len(heights))
		resParts := make([]string, 0, limit)
		for _, h := range heights[:limit] {
			resParts = append(resParts, fmt.Sprintf("%dp", h))
		}
		parts = append(parts, strings.Join(resParts, "/"))
	}
	if combinedLang != core.SubtitleUnknown {
		parts = append(parts, languageLabel(combinedLang))
	}
	if len(containers) == 1 {
		for c := range containers {
			parts = append(parts, c)
		}
	}
	entry.summary = strings.Join(parts, " · ")
	return entry
}

func (s *State) precomputeGroupPreviews() {
	s.bestDefaultGroupCache = bestDefaultGroupCache{}
	s.altGroupCache = altGroupCache{}
	if len(s.GroupPreviews) == 0 {
		s.groupPreviewCache = nil
		return
	}
	entries := make([]groupPreviewEntry, len(s.GroupPreviews))
	for i, preview := range s.GroupPreviews {
		entries[i] = computeGroupPreviewEntry(preview)
	}
	s.groupPreviewCache = entries
}

func (s *State) invalidateGroupPreview(index int) {
	s.bestDefaultGroupCache = bestDefaultGroupCache{}
	s.altGroupCache = altGroupCache{}
	if index >= 0 && index < len(s.groupPreviewCache) {
		s.groupPreviewCache[index] = groupPreviewEntry{}
	}
}

func (s *State) groupPreviewSortedVersions(index int) ([]versionOption, int) {
	data := s.groupPreviewData(index)
	if len(data.versions) == 0 {
		return nil, -1
	}
	prefs := s.versionPreferences()
	rank := prefs.ranking(data.versions)
	if cache := s.bestDefaultGroupCache; cache.ready && cache.result == index && cache.prefs == prefs {
		rank.preferredMin = max(rank.preferredMin, cache.coverage.minimum)
	}
	if data.sortedReady && data.sortedRank == rank {
		return data.sortedVersions, data.sortedBestVer
	}
	versions := slices.Clone(data.versions)
	rank.sort(versions)
	bestVer := rank.recommended(versions)
	if bestVer < 0 {
		bestVer = (versionPreferences{priority: prefs.priority}).ranking(versions).recommended(versions)
	}
	if index >= 0 && index < len(s.groupPreviewCache) && s.groupPreviewCache[index].ready {
		entry := &s.groupPreviewCache[index]
		entry.sortedVersions = versions
		entry.sortedBestVer = bestVer
		entry.sortedRank = rank
		entry.sortedReady = true
	}
	return versions, bestVer
}

func (s *State) groupPreviewData(index int) groupPreviewEntry {
	if index < 0 || index >= len(s.GroupPreviews) {
		return groupPreviewEntry{}
	}
	preview := s.GroupPreviews[index]
	if index < len(s.groupPreviewCache) && s.groupPreviewCache[index].matches(preview) {
		return s.groupPreviewCache[index]
	}
	entry := computeGroupPreviewEntry(preview)
	if len(s.groupPreviewCache) < len(s.GroupPreviews) {
		grown := make([]groupPreviewEntry, len(s.GroupPreviews))
		copy(grown, s.groupPreviewCache)
		s.groupPreviewCache = grown
	}
	s.groupPreviewCache[index] = entry
	return entry
}

func (s *State) allGroupsPreviewSignature() uint64 {
	hash := resourceHashOffset
	hash = hashUint64(hash, uint64(len(s.Groups)))
	for i, name := range s.Groups {
		hash = hashString(hash, name)
		if i < len(s.GroupIDs) {
			hash = hashString(hash, s.GroupIDs[i])
		}
		if i < len(s.GroupCounts) {
			hash = hashUint64(hash, uint64(s.GroupCounts[i]))
		}
		if i < len(s.GroupPreviews) {
			hash = hashUint64(hash, s.groupPreviewData(i).signature)
		}
	}
	return hash
}

func (s *State) evaluateGroupCandidate(index int, groupRank versionRanking) groupCandidate {
	cand := groupCandidate{index: index}
	if index < len(s.GroupCounts) {
		cand.count = s.GroupCounts[index]
		cand.truncated = cand.count == -1
	}
	var preview []source.Resource
	if index < len(s.GroupPreviews) {
		preview = s.GroupPreviews[index]
	}
	cand.nonEmpty = len(preview) > 0 || cand.count > 0 || cand.truncated
	if len(preview) == 0 {
		return cand
	}
	data := s.groupPreviewData(index)
	versions := data.versions
	cand.hasVersions = len(versions) > 0
	prefs := groupRank.versionPreferences
	if cand.hasVersions {
		rank := prefs.ranking(versions)
		rank.preferredMin = max(rank.preferredMin, groupRank.preferredMin)
		best := rank.recommended(versions)
		if best < 0 {
			best = (versionPreferences{priority: prefs.priority}).ranking(versions).recommended(versions)
		}
		cand.bestOption = versions[best]
		cand.bestEpisodes = cand.bestOption.episodes
	}
	if !cand.bestOption.manualOnly && prefs.order.rank(cand.bestOption.Language) > 0 {
		cand.langTier = 2
	} else {
		for _, option := range versions {
			if prefs.filter != core.SubtitleUnknown && versionMatchesLanguage(option, prefs.filter) {
				cand.langTier = 2
				break
			}
			if hasChineseSubtitles(option.Language) {
				cand.langTier = 1
			}
		}
	}
	if cand.langTier == 0 && index < len(s.Groups) && isRawGroupName(s.Groups[index]) {
		cand.rawPenalty = true
	}
	if cand.bestEpisodes == 0 {
		cand.bestEpisodes = data.episodeCount
	}
	return cand
}

func compareGroupCandidates(left, right groupCandidate, rank versionRanking) int {
	if left.nonEmpty != right.nonEmpty {
		if left.nonEmpty {
			return 1
		}
		return -1
	}
	if order := cmp.Compare(left.langTier, right.langTier); order != 0 {
		return order
	}
	if left.rawPenalty != right.rawPenalty {
		if !left.rawPenalty {
			return 1
		}
		return -1
	}
	if left.hasVersions != right.hasVersions {
		if left.hasVersions {
			return 1
		}
		return -1
	}
	maxEp := max(left.bestEpisodes, right.bestEpisodes)
	if maxEp >= 3 && (rank.order[0] == core.SubtitleUnknown || left.langTier < 2) {
		threshold := max(2, (maxEp+1)/2)
		leftMain, rightMain := left.bestEpisodes >= threshold, right.bestEpisodes >= threshold
		if leftMain != rightMain {
			if leftMain {
				return 1
			}
			return -1
		}
	}
	if left.hasVersions && right.hasVersions {
		if order := rank.compare(left.bestOption, right.bestOption); order != 0 {
			return order
		}
	}
	if order := cmp.Compare(left.bestEpisodes, right.bestEpisodes); order != 0 {
		return order
	}
	if left.truncated != right.truncated {
		if left.truncated {
			return 1
		}
		return -1
	}
	return cmp.Compare(left.count, right.count)
}

func (s *State) bestDefaultGroup() int {
	if len(s.Groups) == 0 || len(s.GroupIDs) == 0 {
		return -1
	}
	sig := s.allGroupsPreviewSignature()
	prefs := s.versionPreferences()
	if s.bestDefaultGroupCache.ready &&
		s.bestDefaultGroupCache.signature == sig &&
		s.bestDefaultGroupCache.prefs == prefs {
		return s.bestDefaultGroupCache.result
	}
	hasPreviews := slices.ContainsFunc(s.GroupPreviews, func(rows []source.Resource) bool { return len(rows) > 0 })
	bestIndex := -1
	rank := versionRanking{versionPreferences: prefs}
	if !hasPreviews {
		for index, count := range s.GroupCounts {
			if index < len(s.GroupIDs) && s.GroupIDs[index] != "" && count >= 0 && (bestIndex < 0 || count > s.GroupCounts[bestIndex]) {
				bestIndex = index
			}
		}
	} else {
		if prefs.order[0] != core.SubtitleUnknown {
			for index, id := range s.GroupIDs {
				if id != "" && index < len(s.Groups) {
					rank.preferredMin = max(rank.preferredMin, prefs.order.maxEpisodes(s.groupPreviewData(index).versions)-1)
				}
			}
		}
		var bestCand groupCandidate
		for index := range s.Groups {
			if index >= len(s.GroupIDs) || s.GroupIDs[index] == "" {
				continue
			}
			cand := s.evaluateGroupCandidate(index, rank)
			if bestIndex < 0 || compareGroupCandidates(cand, bestCand, rank) > 0 {
				bestIndex = index
				bestCand = cand
			}
		}
	}
	s.bestDefaultGroupCache = bestDefaultGroupCache{
		ready:     true,
		signature: sig,
		prefs:     prefs,
		coverage:  subtitleCoverage{order: prefs.order, minimum: rank.preferredMin},
		result:    bestIndex,
	}
	return bestIndex
}

func (s *State) alternativeGroupWithLanguage(language core.SubtitleLanguage) int {
	if language == core.SubtitleUnknown {
		return -1
	}
	sig := s.allGroupsPreviewSignature()
	if s.altGroupCache.ready &&
		s.altGroupCache.signature == sig &&
		s.altGroupCache.group == s.Group &&
		s.altGroupCache.language == language &&
		s.altGroupCache.priority == s.VersionPriority {
		return s.altGroupCache.result
	}
	bestIndex := -1
	var bestCand groupCandidate
	rank := versionRanking{versionPreferences: versionPreferences{filter: language, priority: s.VersionPriority}}
	for index := range s.Groups {
		if index == s.Group || index >= len(s.GroupIDs) || s.GroupIDs[index] == "" {
			continue
		}
		cand := s.evaluateGroupCandidate(index, rank)
		if cand.langTier < 2 {
			continue
		}
		if bestIndex < 0 || compareGroupCandidates(cand, bestCand, rank) > 0 {
			bestIndex = index
			bestCand = cand
		}
	}
	s.altGroupCache = altGroupCache{
		ready:     true,
		signature: sig,
		group:     s.Group,
		language:  language,
		priority:  s.VersionPriority,
		result:    bestIndex,
	}
	return bestIndex
}

func (s *State) groupPreviewSummary(index int) string {
	return s.groupPreviewData(index).summary
}

func collisionEpisodes(s *State, matches []Resource) int {
	byEpisode := map[string][]Resource{}
	for _, r := range matches {
		if r.Episode == "" {
			continue
		}
		byEpisode[r.Episode] = append(byEpisode[r.Episode], r)
	}
	collisions := 0
	for _, list := range byEpisode {
		if len(list) <= 1 {
			continue
		}
		titlesByRev := map[int]string{}
		for _, r := range list {
			rev := s.cachedEpisodeRevision(r)
			norm := normalize(r.Title)
			if prev, exists := titlesByRev[rev]; exists && prev != norm {
				collisions++
				break
			}
			titlesByRev[rev] = norm
		}
	}
	return collisions
}

func (s *State) canSaveDetailRule() bool {
	if s.ChoosingGroup || !s.detailReady() {
		return false
	}
	if !s.VersionSetup || s.Rule.Version != nil || (s.TitleSetup && hasTitleConditions(s.Rule)) {
		return true
	}
	sub, saved := s.subscription(s.EditID)
	return s.TitleSetup && s.Editing && saved && sub.Rule.Version == nil && !hasTitleConditions(sub.Rule)
}

func hasTitleConditions(rule Rule) bool {
	return len(rule.All)+len(rule.None)+len(rule.Any) > 0
}

func hasChineseSubtitles(language core.SubtitleLanguage) bool {
	return language&(core.SubtitleSimplified|core.SubtitleTraditional|core.SubtitleChinese) != 0
}

func languageLabel(language core.SubtitleLanguage) string {
	var parts []string
	switch language & (core.SubtitleSimplified | core.SubtitleTraditional) {
	case core.SubtitleSimplified:
		parts = append(parts, "简体中文")
	case core.SubtitleTraditional:
		parts = append(parts, "繁体中文")
	case core.SubtitleSimplified | core.SubtitleTraditional:
		parts = append(parts, "简繁中文")
	default:
		if language&core.SubtitleChinese != 0 {
			parts = append(parts, "中文字幕")
		}
	}
	for _, entry := range [...]struct {
		flag  core.SubtitleLanguage
		label string
	}{
		{core.SubtitleJapanese, "日文"}, {core.SubtitleEnglish, "英文"},
		{core.SubtitleGerman, "德文"}, {core.SubtitleFrench, "法文"},
		{core.SubtitleItalian, "意大利文"}, {core.SubtitleSpanish, "西班牙文"},
		{core.SubtitleKorean, "韩文"}, {core.SubtitleRussian, "俄文"},
	} {
		if language&entry.flag != 0 {
			parts = append(parts, entry.label)
		}
	}
	if len(parts) == 0 {
		return "字幕未标"
	}
	return strings.Join(parts, "、")
}

func versionLanguageLabel(version core.ReleaseVersion) string {
	if version.NoSubtitles {
		return "无字幕"
	}
	if version.NoChineseSubtitles && version.Language == core.SubtitleUnknown {
		return "无中文字幕"
	}
	return languageLabel(version.Language)
}

func versionCoreLabel(version core.ReleaseVersion) string {
	var parts []string
	if resolution := version.Resolution(); resolution != "" {
		parts = append(parts, resolution)
	}
	parts = append(parts, versionLanguageLabel(version))
	return strings.Join(parts, " · ")
}

func versionTechLabel(version core.ReleaseVersion) string {
	var parts []string
	for _, label := range []string{version.Source, version.Video, version.VideoProfile, version.VideoTier, version.Audio, version.Container, version.Subtitles, version.SubtitleCodec, version.Edition} {
		if label != "" {
			parts = append(parts, label)
		}
	}
	if version.BitDepth > 0 {
		parts = append(parts, fmt.Sprintf("%d-bit", version.BitDepth))
	}
	if version.VideoLevel != "" {
		parts = append(parts, "Level "+version.VideoLevel)
	}
	if version.FrameRate != "" {
		parts = append(parts, version.FrameRate+" fps")
	}
	if version.DynamicRange != "" {
		parts = append(parts, version.DynamicRange)
	} else if version.HDR {
		parts = append(parts, "HDR")
	}
	return strings.Join(parts, " · ")
}

func versionLabel(version core.ReleaseVersion) string {
	coreText := versionCoreLabel(version)
	techText := versionTechLabel(version)
	if techText == "" {
		return coreText
	}
	return coreText + " · " + techText
}

func versionMetricsLabel(option versionOption, previewOnly bool) string {
	var parts []string
	switch {
	case option.episodes > 0 && previewOnly:
		parts = append(parts, fmt.Sprintf("已预览 %d 集", option.episodes))
	case option.episodes > 0:
		parts = append(parts, fmt.Sprintf("共 %d 集", option.episodes))
	case previewOnly:
		parts = append(parts, fmt.Sprintf("已预览 %d 条", option.count))
	default:
		parts = append(parts, fmt.Sprintf("共 %d 条", option.count))
	}
	if option.typicalBytes > 0 {
		parts = append(parts, "约 "+byteSizeText(option.typicalBytes)+"/集")
	}
	return strings.Join(parts, " · ")
}

func (s *State) versionRecommendationNote(option versionOption) string {
	switch s.VersionPriority {
	case preferCompatibility:
		if isStrictlyCompatible(option) {
			return ""
		}
		return "该字幕组未提供更通用的 MP4 版本，已推荐相对更易播放的版本。"
	case preferSize:
		if option.typicalBytes == 0 {
			return "来源未提供文件大小，按预计体积较小的版本推荐。"
		}
	}
	return ""
}

func (s *State) switchVersionMode(manual bool) {
	if !manual {
		s.TitleRuleDraft = cloneRule(s.Rule)
	}
	s.TitleSetup = manual
	s.Checked = map[string]bool{}
	s.UndoFilters, s.RedoFilters = nil, nil
	s.ActiveTitleWord, s.ActiveTitleRow = "", ""
	s.FilterFeedback = ""
	s.WordOpen = false
	s.OnlyMatches = true
	s.EpisodeFilter = ""
	s.ShowEpisodeDetails = false
	s.DownloadExistingChoice = true
	s.ResourceScroll = ui.ScrollState{}
	if manual {
		s.Rule = cloneRule(s.TitleRuleDraft)
		if !hasTitleConditions(s.Rule) {
			s.TitleTemplateID = ""
			s.TitleManualInput = false
		}
		s.initSelection()
	} else {
		s.applyRecommendedVersion()
	}
}

func setupChoice(c *ui.Context, key, label string, active bool, action func()) {
	pal := colors(c)
	button := compactSecondary(c, key, label, action)
	if active {
		button.Background(pal.accentWash).BorderColor(pal.accent).TextColor(pal.accentInk)
	}
}

func (s *State) setupRadio(c *ui.Context, button ui.Element, label string, active bool, action func()) {
	pal := colors(c)
	button.Label(label).Padding(compactPaddingY, compactPaddingX).Radius(radiusSmall).Border(1, pal.outline).
		Background(pal.surface).TextColor(pal.ink).Cursor(ui.CursorPointer)
	if active {
		button.Background(pal.accentWash).BorderColor(pal.accent).TextColor(pal.accentInk)
	} else if button.Hovered() {
		button.Background(pal.chrome)
	}
	bindRadio(button, active, action)
	tactile(button).Children(func() {
		text := ui.Text(c, label).FontSize(textSize(c, textControl)).FontWeight(500)
		if !s.windowResized && !s.reducedMotion(c) {
			text.ContentTransition(ui.ContentTransition{Animation: &contentMotion})
		}
	})
}

func bindRadio(radio ui.Element, active bool, action func()) {
	if active {
		radio.OnClick(action)
	} else {
		radio.OnChange(action)
	}
}

func radioDot(c *ui.Context, active bool) {
	pal := colors(c)
	border := pal.outline
	if active {
		border = pal.accent
	}
	ui.Box(c).Size(16, 16).Radius(8).Border(1.5, border).Center().Children(func() {
		if active {
			ui.Box(c).Size(8, 8).Radius(4).Background(pal.accent)
		}
	})
}

func (s *State) setVersionLanguage(lang core.SubtitleLanguage) {
	s.versionOptionsOpen = !s.ChoosingGroup
	if s.VersionLanguage == lang {
		return
	}
	s.VersionLanguage = lang
	s.ShowAllVersions = false
	s.saveVersionPreferences()
	if s.Editing && s.ChoosingGroup {
		s.sortVersions()
		return
	}
	s.applyRecommendedVersion()
}

func (s *State) setVersionPriority(priority versionPriority) {
	s.versionOptionsOpen = !s.ChoosingGroup
	s.VersionPriority = priority
	s.ManualVersion = false
	s.ShowAllVersions = false
	s.saveVersionPreferences()
	if s.Editing && s.ChoosingGroup {
		s.sortVersions()
		return
	}
	s.applyRecommendedVersion()
}

func (s *State) setDownloadExisting(download bool) {
	s.DownloadExistingChoice = download
	choices, _ := s.episodeChoices(s.matchingResources())
	for _, r := range s.resources() {
		s.Checked[r.ID] = false
	}
	if download {
		for _, r := range choices {
			s.Checked[r.ID] = true
		}
	}
}

func (s *State) detailPreviewReady() bool {
	return s.hasGroup() && !s.DetailLoading && s.DetailError == "" && s.HistoryError == "" && (!s.HistoryLoading || s.HistoryPreviewOnly)
}

func (s *State) focusedDetail(c *ui.Context, a Anime) {
	embeddedFooter := textScale(c) > 1
	pal := colors(c)
	nav := &s.detailStepNav
	if nav.animeID != a.ID {
		*nav = detailStepNavigation{animeID: a.ID}
	}
	curr := s.focusedDetailStep()
	if s.windowResized {
		nav.lastStep = curr
		nav.dir = 0
		nav.entered = false
		nav.fadePending = false
		nav.fadeStarted = time.Time{}
	} else if nav.lastStep == detailStepNone {
		nav.lastStep = curr
		nav.dir = 0
		nav.entered = false
		nav.fadePending = false
		nav.fadeStarted = time.Time{}
	} else if nav.lastStep != curr {
		nav.dir = detailStepDirection(nav.lastStep, curr)
		nav.lastStep = curr
		nav.entered = true
		nav.fadePending = true
		nav.fadeStarted = time.Time{}
	}

	ui.Column(c).Grow(1).MinHeight(0).Children(func() {
		scrollHost := ui.Box(c).Grow(1).MinHeight(0)
		scrollHost.Children(func() {
			scroll := ui.Scroll(c.Key("focused-detail-scroll")).TrackScroll(&s.ResourceScroll).Fill()
			s.versionHero.viewport = scroll
			s.resourceTitle.viewport = scroll
			scroll.Children(func() {
				bottomPad := float32(56)
				if embeddedFooter {
					bottomPad = 40
				}
				ui.Column(c).FillWidth().AlignItems(ui.Center).Padding(16, pageInsetX(c), bottomPad).Children(func() {
					ui.Column(c).FillWidth().MaxWidth(760).Gap(24).Children(func() {
						backBtn := s.focusedDetailHeader(c, a)
						stepHost := ui.Box(c.Key("focused-detail-step-host")).FillWidth()
						if !s.windowResized {
							stepHost.ChildExit(ui.Motion{X: -16 * float32(nav.dir)})
						}
						s.fadeDetailStepNavigation(c, stepHost)
						s.fadeReselectedVersion(c, stepHost)
						stepHost.Children(func() {
							ui.Column(c.Key("focused-step-" + string(curr))).FillWidth().Gap(24).
								Transition(detailStepTransition(float32(nav.dir), nav.entered, nav.keyboard, s.windowResized)).
								Children(func() {
									switch curr {
									case detailStepDetailLoading:
										s.focusedCard(c, func() { pageLoading(c, "正在加载字幕组…") })
									case detailStepDetailError:
										s.focusedCard(c, func() { s.empty(c, "字幕组加载失败", s.DetailError, "重试加载", s.refreshDetail) })
									case detailStepNoGroups:
										s.focusedCard(c, func() {
											s.empty(c, "暂无字幕组", "来源尚未提供字幕组信息。", "重新加载", s.refreshDetail)
										})
									case detailStepGroupPicker:
										s.focusedCard(c, func() {
											var cancelBtn ui.Element
											ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
												if len(s.Groups) == 0 {
													heading(c, "暂无字幕组")
												} else if s.comparingVersions() {
													heading(c, "选择观看版本")
												} else {
													heading(c, "选择字幕组")
												}
												ui.Spacer(c)
												if s.hasGroup() {
													cancelBtn = compactQuiet(c, "cancel-choose-group", "返回", func() {
														s.closeDetailGroupPicker(cancelBtn.FocusVisible())
													}).TextColor(colors(c).accentInk)
												}
											})
											s.groupPicker(c)
											if cancelBtn.Valid() {
												s.consumeDetailStepFocus("group-picker", cancelBtn)
											}
										})
									case detailStepHistoryLoading:
										s.focusedCard(c, func() { pageLoading(c, "正在加载发布记录…") })
									case detailStepHistoryError:
										s.focusedCard(c, func() { s.empty(c, "发布记录加载失败", s.HistoryError, "重试加载资源", s.refreshHistory) })
									case detailStepTitleSample, detailStepTitleRule:
										s.focusedTitleSetup(c)
									default:
										s.focusedVersionCard(c)
										if s.Rule.Version != nil {
											section := ui.Column(c.Key("focused-episodes-section")).FillWidth().Transition(s.collapseShiftTransition(c)).Children(func() {
												if s.Editing {
													s.focusedEditMatchesPreview(c)
												} else {
													s.focusedEpisodesCard(c)
												}
											})
											s.applyReducedReveal(c, "focused-episodes-section", section)
										} else {
											s.clearReducedReveal("focused-episodes-section")
										}
									}
								})
						})
						if nav.focusPending && curr != detailStepDetailLoading && curr != detailStepHistoryLoading && backBtn.Valid() {
							nav.focusPending = false
							nav.focusTarget = ""
							backBtn.Focus(ui.FocusOptions{PreventScroll: true})
						}
						if embeddedFooter {
							s.detailFooter(c, true)
						}
					})
				})
			})
			s.measureResourceRows(c, scroll)
			s.mountGroupSearchMotion(c, scroll)
			if s.setupEpisodeMotion.frame == s.viewFrame {
				s.setupEpisodeMotion.measureViewport(scrollHost)
				s.setupEpisodeMotion.paint(c, "setup-episode-motion", true)
			}
			if s.setupVersionMotion.frame == s.viewFrame {
				s.setupVersionMotion.measureViewport(scroll)
				s.setupVersionMotion.paint(c, "setup-version-motion", false)
			}
			if !embeddedFooter && s.hasMoreBelow(s.ResourceScroll) {
				bottomScrollEdge(c, pal.canvas)
			}
		})
		if !embeddedFooter {
			s.detailFooter(c, false)
		}
	})
}

func (s *State) focusedCard(c *ui.Context, body func()) {
	ui.Column(c).FillWidth().Gap(16).Children(body)
}

func (s *State) focusedDetailHeader(c *ui.Context, a Anime) ui.Element {
	coverTransition, titleTransition := s.detailHeroTransitions(c, a.ID)
	if s.versionHero.flight != nil {
		coverTransition, titleTransition = ui.ElementTransition{Duration: -1}, ui.ElementTransition{Duration: -1}
	}
	var back ui.Element
	ui.Column(c).FillWidth().Gap(12).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Children(func() {
			back = s.detailBackButton(c)
		})
		ui.Row(c).Wrap().Gap(16).AlignItems(ui.Center).Children(func() {
			cover := ui.Box(c.Key("focused-cover-" + a.ID)).Radius(coverRadius).
				Transition(coverTransition).Children(func() {
				s.featuredCover(c, a, 52, 72)
			})
			if flight := s.versionHero.flight; flight != nil && (flight.reduced || !browseRectVisible(s.versionHero.coverFrom.box)) {
				s.fadeReselectedVersion(c, cover)
			}
			s.trackVersionHero(cover, ui.Element{})
			ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
				title := pageTitle(c.Key("focused-title-"+a.ID), a.Title).Transition(titleTransition)
				if s.browseDetailNav.animeID == a.ID || s.followDetailNav.animeID == a.ID {
					title.ContentTransition(ui.ContentTransition{Morph: true})
				}
				s.resourcePageTitle(title)
				if flight := s.versionHero.flight; flight != nil && (flight.reduced || !browseRectVisible(flight.from.title)) {
					s.fadeReselectedVersion(c, title)
				}
				s.trackVersionHero(ui.Element{}, title)
				if s.versionHero.flight == nil && s.DetailReturn == "downloads" && s.downloadDetailNav.animeID == a.ID && s.ResourceScroll.Y <= topbarSubpageCollapseStart {
					s.trackDownloadDetailTitle(c, title, ui.Element{}, a.ID, pageTitleFont(c))
				}
				s.fadeReselectedVersion(c, caption(c, dayName(a.Day)))
			})
		})
	})
	return back
}

func (s *State) focusedGroupStrip(c *ui.Context) {
	pal := colors(c)
	ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
		caption(c, "字幕组："+s.Groups[s.Group])
		if len(s.Groups) > 1 || (!s.TitleSetup && (s.Rule.Version != nil || len(s.Versions) > 0)) {
			var btn ui.Element
			btn = compactSecondary(c, "change-group", "更换", func() {
				s.openDetailGroupPicker(btn.FocusVisible())
			}).TextColor(pal.accentInk).Disabled(s.exclusiveBusy())
			s.consumeDetailStepFocus("group-return", btn)
		}
	})
}

func (s *State) versionPreferencesBar(c *ui.Context, showPriority bool) {
	ui.Row(c).Wrap().Gap(20).AlignItems(ui.Center).Children(func() {
		languages := []core.SubtitleLanguage{0, core.SubtitleSimplified, core.SubtitleTraditional}
		ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
			caption(c, "字幕")
			s.glidingSegmentedWithInput(c, "focused-language", "字幕", slices.Index(languages, s.VersionLanguage), []string{"不限", "简体", "繁体"}, false, func(index int, keyboard bool) {
				s.setupPreferenceKeyboard = keyboard
				s.setVersionLanguage(languages[index])
			})
		})
		if showPriority {
			activePriority := int(s.VersionPriority)
			if s.ManualVersion {
				activePriority = -1
			}
			ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
				caption(c, "偏好")
				s.glidingSegmentedWithInput(c, "focused-priority", "偏好", activePriority, []string{"画质", "兼容性", "省空间"}, false, func(index int, keyboard bool) {
					s.setupPreferenceKeyboard = keyboard
					s.setVersionPriority(versionPriority(index))
				})
			})
		}
	})
}

func (s *State) versionTechnicalToggle(c *ui.Context) {
	label := "查看版本技术信息"
	if s.showVersionTechnical {
		label = "收起版本技术信息"
	}
	s.disclosureToggle(c, "toggle-version-technical", label, label, s.showVersionTechnical, false, colors(c).accentInk, func() {
		s.showVersionTechnical = !s.showVersionTechnical
	}).AlignSelf(ui.Start)
}

func (s *State) titleRulesButton(c *ui.Context) {
	s.titleRulesButtonWithLabel(c, "都不是想要的？按原标题自选")
}

func (s *State) titleRulesButtonWithLabel(c *ui.Context, label string) {
	var titleRulesBtn ui.Element
	titleRulesBtn = compactQuiet(c, "switch-title-rules", label, func() {
		s.ChoosingGroup = false
		s.versionOptionsOpen = true
		s.switchVersionModeWithMotion(true, titleRulesBtn.FocusVisible())
	}).TextColor(colors(c).accentInk)
	s.consumeDetailStepFocus("version-return", titleRulesBtn)
}

func (s *State) matchingVersions(versions []versionOption) ([]int, map[string]int) {
	if len(versions) == 0 {
		return nil, nil
	}
	var matchingIndices []int
	labels := make(map[string]int)
	for index, option := range versions {
		if versionMatchesLanguage(option, s.VersionLanguage) {
			matchingIndices = append(matchingIndices, index)
			labels[versionCoreLabel(option.ReleaseVersion)]++
		}
	}
	return matchingIndices, labels
}

func (s *State) focusedVersionCard(c *ui.Context) {
	pal := colors(c)
	recommended := s.recommendedVersion()
	matchingIndices, labels := s.matchingVersions(s.Versions)
	selected := -1
	for _, i := range matchingIndices {
		if s.Rule.Version != nil && *s.Rule.Version == s.Versions[i].ReleaseVersion {
			selected = i
			break
		}
	}
	summary := selected >= 0 && !s.versionOptionsOpen
	s.focusedCard(c, func() {
		ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
			heading(c, "观看版本")
			ui.Spacer(c)
			s.focusedGroupStrip(c)
			if selected >= 0 && s.versionOptionsOpen {
				s.disclosureToggle(c, "version-options", "收起选项", "收起选项", true, false, pal.accentInk, func() {
					s.versionOptionsOpen = false
				}).MinHeight(buttonHeight(c))
			}
		})
		if s.HistoryPreviewOnly {
			caption(c, "已基于最新记录生成推荐，正在后台加载完整剧集…")
		}
		if summary {
			option := s.Versions[selected]
			s.selectedVersionSummary(c, option, selected == recommended, labels[versionCoreLabel(option.ReleaseVersion)] > 1)
			s.versionCollisionWarning(c)
			return
		}
		if s.Editing && s.Rule.Version != nil && !s.versionOptionsOpen {
			s.savedVersionSummary(c, *s.Rule.Version)
			s.versionCollisionWarning(c)
			ui.Row(c.Key("version-card-footer-row")).FillWidth().Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
				if len(s.Versions) == 0 {
					caption(c, "这个字幕组的版本暂未自动识别，可以直接按原标题自选。")
				}
				ui.Spacer(c)
				s.titleRulesButtonWithLabel(c, "按原标题自选")
			})
			return
		}
		singleUnified := len(s.Versions) == 1 && len(matchingIndices) == 1 && s.VersionLanguage == core.SubtitleUnknown
		const initialVersionLimit = 4
		const emptyKey = "setup-version-empty"
		initialCount := min(len(matchingIndices), initialVersionLimit)
		visibleCount := initialCount
		if s.ShowAllVersions {
			visibleCount = len(matchingIndices)
		}
		ids := make([]string, 0, visibleCount)
		for _, index := range matchingIndices[:visibleCount] {
			ids = append(ids, versionChoiceKey(s.Versions[index].ReleaseVersion))
		}
		if len(matchingIndices) == 0 && len(s.Versions) > 0 {
			ids = append(ids, emptyKey)
		}
		motion := &s.setupVersionMotion
		preferences := fmt.Sprintf("%d/%d/%t", s.VersionLanguage, s.VersionPriority, s.ShowAllVersions)
		duration := gridReflowDuration
		if s.setupPreferenceKeyboard {
			duration = gridKeyboardReflowDuration
		}
		s.setupPreferenceKeyboard = false
		motion.sync(c, s.viewFrame, preferences, 0, ids, duration, 0, s.reducedMotion(c), s.windowResized)
		motion.ownsSearchExits = true

		if !singleUnified && len(s.Versions) > 0 {
			s.versionPreferencesBar(c, len(matchingIndices) > 1)
		}

		switch {
		case len(s.Versions) == 0:
			caption(c, "这个字幕组的版本暂未自动识别，可以直接按原标题自选。")
			var fallbackBtn ui.Element
			fallbackBtn = primary(c, "fallback-title-setup", "按原标题自选", func() {
				s.switchVersionModeWithMotion(true, fallbackBtn.FocusVisible())
			}).AlignSelf(ui.Start)
		case len(matchingIndices) == 0:
			langText := languageLabel(s.VersionLanguage)
			empty := ui.Column(c.Key(emptyKey)).FillWidth().Gap(16)
			motion.capture(emptyKey, "", empty, nil)
			empty.Children(func() {
				caption(c, fmt.Sprintf("当前字幕组没有标注「%s」的版本。", langText))
				ui.Row(c).Wrap().Gap(8).Children(func() {
					var reset ui.Element
					reset = compactSecondary(c, "reset-language-any", "查看全部语言", func() {
						s.setupPreferenceKeyboard = reset.FocusVisible()
						s.setVersionLanguage(core.SubtitleUnknown)
					})
					if alt := s.alternativeGroupWithLanguage(s.VersionLanguage); alt >= 0 {
						compactSecondary(c, "switch-alt-group", fmt.Sprintf("切到「%s」（含%s）", s.Groups[alt], langText), func() { s.chooseGroup(alt) }).TextColor(pal.accentInk).BorderColor(pal.accent).Background(pal.accentWash)
					}
				})
			})
		default:
			if recommended >= 0 {
				if note := s.versionRecommendationNote(s.Versions[recommended]); note != "" {
					caption(c, note)
				}
			}
			ui.Column(c).FillWidth().Gap(8).Children(func() {
				for _, index := range matchingIndices[:initialCount] {
					option := s.Versions[index]
					active := s.Rule.Version != nil && *s.Rule.Version == option.ReleaseVersion
					isRec := index == recommended
					s.versionChoiceRow(c, option, active, isRec, labels[versionCoreLabel(option.ReleaseVersion)] > 1)
				}
				if s.ShowAllVersions && len(matchingIndices) > initialVersionLimit {
					ui.Column(c.Key("extra-version-choices")).FillWidth().Gap(8).Children(func() {
						for _, index := range matchingIndices[initialVersionLimit:] {
							option := s.Versions[index]
							active := s.Rule.Version != nil && *s.Rule.Version == option.ReleaseVersion
							isRec := index == recommended
							s.versionChoiceRow(c, option, active, isRec, labels[versionCoreLabel(option.ReleaseVersion)] > 1)
						}
					})
				}
			})
			hasHiddenDetails := false
			for _, index := range matchingIndices {
				version := s.Versions[index].ReleaseVersion
				if labels[versionCoreLabel(version)] == 1 && versionTechLabel(version) != "" {
					hasHiddenDetails = true
					break
				}
			}
			if s.VersionPriority != preferCompatibility && hasHiddenDetails {
				s.versionTechnicalToggle(c)
			}
			if len(matchingIndices) > initialVersionLimit {
				toggleLabel := fmt.Sprintf("展开更多版本（另有 %d 个）", len(matchingIndices)-initialVersionLimit)
				if s.ShowAllVersions {
					toggleLabel = "收起更多版本"
				}
				ui.Box(c.Key("toggle-all-versions-host")).AlignSelf(ui.Start).Transition(s.panelPositionTransition(c)).Children(func() {
					var toggle ui.Element
					toggle = s.disclosureToggle(c, "toggle-all-versions", toggleLabel, toggleLabel, s.ShowAllVersions, false, pal.accentInk, func() {
						s.setupPreferenceKeyboard = toggle.FocusVisible()
						s.ShowAllVersions = !s.ShowAllVersions
					})
				})
			}
			if s.Rule.Version != nil {
				s.versionCollisionWarning(c)
			} else {
				s.clearReducedReveal("version-collision-warning")
			}
		}

		ui.Row(c.Key("version-card-footer-row")).Wrap().Gap(8).AlignItems(ui.Center).Transition(s.panelPositionTransition(c)).Children(func() {
			if s.CollectionCount > 0 || s.UnclassifiedCount > 0 {
				var extras []string
				if s.CollectionCount > 0 {
					extras = append(extras, fmt.Sprintf("%d 条合集", s.CollectionCount))
				}
				if s.UnclassifiedCount > 0 {
					extras = append(extras, fmt.Sprintf("%d 条未归类资源", s.UnclassifiedCount))
				}
				caption(c, "另有 "+strings.Join(extras, "、")+"，可在明细或按原标题自选中查看。")
			}
			ui.Spacer(c)
			if len(s.Versions) > 0 {
				s.titleRulesButton(c)
			}
		})
	})
}

func (s *State) selectedVersionSummary(c *ui.Context, option versionOption, recommended, ambiguous bool) {
	pal := colors(c)
	ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(8).Children(func() {
		if recommended {
			statusPill(c, "推荐", pal.accentInk, pal.accentWash)
		}
		ui.Text(c, versionCoreLabel(option.ReleaseVersion)).FontSize(textSize(c, textBody)).FontWeight(500).TextColor(pal.ink)
		if ambiguous || s.VersionPriority == preferCompatibility {
			if tech := versionTechLabel(option.ReleaseVersion); tech != "" {
				caption(c, tech)
			}
		}
		ui.Spacer(c)
		tabular(caption(c, versionMetricsLabel(option, s.HistoryPreviewOnly)))
	})
	if recommended {
		if note := s.versionRecommendationNote(option); note != "" {
			caption(c, note)
		}
	}
}

func (s *State) savedVersionSummary(c *ui.Context, version core.ReleaseVersion) {
	pal := colors(c)
	ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(8).Children(func() {
		ui.Text(c, versionCoreLabel(version)).FontSize(textSize(c, textBody)).FontWeight(500).TextColor(pal.ink)
		if tech := versionTechLabel(version); tech != "" {
			caption(c, tech)
		}
		ui.Spacer(c)
		caption(c, "当前追番版本")
	})
}

func (s *State) versionCollisionWarning(c *ui.Context) {
	collisions := s.collisionEpisodeCount()
	if collisions == 0 {
		s.clearReducedReveal("version-collision-warning")
		return
	}
	pal := colors(c)
	warn := ui.Column(c.Key("version-collision-warning")).FillWidth().Padding(12, 16).Gap(8).Radius(radiusControl).Background(pal.warningWash).Transition(s.collapseShiftTransition(c)).Children(func() {
		ui.Textf(c, "这个版本下有 %d 集存在多条不同发布，可能包含未识别的版本差异。", collisions).FontSize(textSize(c, textMeta)).TextColor(pal.warningInk)
		ui.Row(c).Wrap().Gap(8).Children(func() {
			compactQuiet(c, "collision-show-details", "查看明细", func() { s.ShowEpisodeDetails = true }).TextColor(pal.accentInk)
			var collisionTitleBtn ui.Element
			collisionTitleBtn = compactQuiet(c, "collision-title-setup", "按原标题精确区分", func() {
				s.versionOptionsOpen = true
				s.switchVersionModeWithMotion(true, collisionTitleBtn.FocusVisible())
			}).TextColor(pal.accentInk)
		})
	})
	s.applyReducedReveal(c, "version-collision-warning", warn)
}

type versionChoice struct {
	key, groupName                              string
	option                                      versionOption
	active, recommended, ambiguous, previewOnly bool
}

func (s *State) versionChoiceRow(c *ui.Context, option versionOption, active, recommended, ambiguous bool) {
	choice := versionChoice{
		key: versionChoiceKey(option.ReleaseVersion), option: option, active: active,
		recommended: recommended, ambiguous: ambiguous, previewOnly: s.HistoryPreviewOnly,
	}
	s.renderVersionChoice(c, &s.setupVersionMotion, choice, func(bool) {
		s.pickVersion(option.ReleaseVersion, !recommended)
	})
}

func (s *State) renderVersionChoice(c *ui.Context, motion *downloadListMotion, choice versionChoice, onPick func(bool)) {
	option, active := choice.option, choice.active
	pal := colors(c)
	coreText := versionCoreLabel(option.ReleaseVersion)
	techText := versionTechLabel(option.ReleaseVersion)
	metrics := versionMetricsLabel(option, choice.previewOnly)
	accLabel := versionLabel(option.ReleaseVersion) + " · " + metrics
	if choice.groupName != "" {
		accLabel = choice.groupName + " · " + accLabel
	}
	if choice.recommended {
		accLabel = "推荐 · " + accLabel
	}
	key := choice.key
	row := ui.Box(c.Key(key + "-row")).FillWidth()
	if motion.duration == 0 {
		row.Transition(reorderRowTransition(s.windowResized))
	}
	motion.capture(key, "", row, nil)
	row.Children(func() {
		btn := ui.ButtonBase(c.Key(key)).Label(accLabel).
			Row().FillWidth().Gap(12).AlignItems(ui.Start).Padding(12, 16).Radius(radiusControl).
			Border(1, pal.line).Background(pal.surface).Cursor(ui.CursorPointer)
		if active {
			btn.BorderColor(pal.accent).Background(pal.accentWash)
		} else if btn.Hovered() {
			btn.BorderColor(pal.hoverLine).Background(pal.surfaceHover)
		}
		pick := func() { onPick(btn.FocusVisible()) }
		if choice.groupName != "" {
			btn.Disabled(s.exclusiveBusy())
			s.consumeDetailStepFocus("group-picker", btn)
		}
		motion.bindAction(key, btn, pick)
		tactile(btn).Children(func() {
			ui.Box(c).Padding(4, 0, 0, 0).Children(func() { radioDot(c, active) })
			ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
				ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
					if choice.groupName != "" {
						ui.Text(c, choice.groupName).FontSize(textSize(c, textBody)).FontWeight(600).TextColor(pal.ink)
					}
					if choice.recommended {
						pillBg := pal.sunken
						if active {
							pillBg = pal.surface
						}
						statusPill(c, "推荐", pal.accentInk, pillBg)
					}
					ui.Text(c, coreText).FontSize(textSize(c, textBody)).FontWeight(500).TextColor(pal.ink)
					ui.Spacer(c)
					tabular(caption(c, metrics))
				})
				if techText != "" && (s.showVersionTechnical || choice.ambiguous || s.VersionPriority == preferCompatibility) {
					caption(c, techText)
				}
			})
		}).OnClick(pick)
	})
}

func (s *State) focusedEditMatchesPreview(c *ui.Context) {
	matches := s.matchingResources()
	count, eps, _ := s.matchSummary()
	pal := colors(c)

	s.focusedCard(c, func() {
		if count == 0 {
			message := "当前没有已播出的匹配资源，保存后将按条件自动下载后续更新。"
			if len(s.resources()) == 0 {
				message = "这组暂无已发布资源，保存后将按条件检查后续更新。"
			}
			ui.Text(c, message).FontSize(textSize(c, textMeta)).TextColor(pal.warningInk).Padding(12).Background(pal.warningWash).Radius(radiusControl)
		}
		if len(s.resources()) == 0 {
			s.clearReducedReveal("focused-episode-filter-bar")
			s.clearReducedReveal("episode-details-panel")
			return
		}
		ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
			if count > 0 {
				summary := fmt.Sprintf("当前匹配 %d 条", count)
				if eps > 0 && eps == count {
					summary = fmt.Sprintf("当前匹配 %d 集", eps)
				} else if eps > 0 {
					summary = fmt.Sprintf("当前匹配 %d 条（覆盖 %d 集）", count, eps)
				}
				tabular(caption(c, summary))
			}
			if s.EpisodeFilter != "" {
				epBadge := ui.Row(c.Key("focused-episode-filter-bar")).AlignItems(ui.Center).Gap(8).Children(func() {
					statusPill(c, "只看"+episodeLabel(s.EpisodeFilter), pal.accentInk, pal.accentWash)
					var clear ui.Element
					clear = compactQuiet(c, "clear-episode-filter", "返回全部集数", func() {
						s.resourceFilterKeyboard = clear.FocusVisible()
						s.resourceFilterFocus = s.resourceEpisodeAnchor
						s.toggleEpisodeFilter(s.EpisodeFilter)
					}).TextColor(pal.accentInk)
				})
				if !s.windowResized && !s.reducedMotion(c) {
					epBadge.Transition(fadeTransition)
				}
				s.applyReducedReveal(c, "focused-episode-filter-bar", epBadge)
			} else {
				s.clearReducedReveal("focused-episode-filter-bar")
			}
			ui.Spacer(c)
			toggleText := fmt.Sprintf("查看匹配明细 (%d)", len(matches))
			toggleAccess := fmt.Sprintf("查看匹配明细 (%d) ▾", len(matches))
			if s.ShowEpisodeDetails {
				toggleText, toggleAccess = "收起明细", "收起明细 ▴"
			}
			s.disclosureToggle(c, "toggle-episode-details", toggleText, toggleAccess, s.ShowEpisodeDetails, false, pal.accentInk, func() { s.ShowEpisodeDetails = !s.ShowEpisodeDetails })
		})

		if s.ShowEpisodeDetails {
			panel := ui.Column(c.Key("episode-details-panel")).FillWidth().Gap(16).Transition(s.collapseShiftTransition(c)).Children(func() {
				ui.Divider(c).Background(pal.line)
				s.focusedEpisodesDetailList(c, matches, nil, nil)
			})
			s.applyReducedReveal(c, "episode-details-panel", panel)
		} else {
			s.clearReducedReveal("episode-details-panel")
		}
	})
}

func (s *State) focusedEpisodesCard(c *ui.Context) {
	matches := s.matchingResources()
	choices, byEpisode := s.episodeChoices(matches)
	selected, _ := s.selected()
	totalSize := resourceSizes(choices)
	selectedSize := resourceSizes(selected)
	allSelected := len(choices) > 0 && len(selected) == len(choices)
	noneSelected := len(selected) == 0
	pal := colors(c)

	recognizedCount := 0
	for _, r := range choices {
		if r.Episode != "" {
			recognizedCount++
		}
	}
	unit := "集"
	sectionHeading := fmt.Sprintf("已播出的 %d 集", len(choices))
	if recognizedCount < len(choices) {
		unit = "个资源"
		sectionHeading = fmt.Sprintf("匹配的 %d 个资源", len(choices))
	}

	s.focusedCard(c, func() {
		ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
			if len(choices) > 0 {
				heading(c, sectionHeading)
			} else {
				heading(c, "追番方式")
			}
		})

		if len(choices) == 0 {
			message := "当前没有已播出的匹配资源，开启后将按条件自动下载后续更新。"
			if len(s.resources()) == 0 {
				message = "这组暂无已发布资源，开启追番后将按条件检查后续更新。"
			}
			ui.Text(c, message).FontSize(textSize(c, textMeta)).TextColor(pal.warningInk).Padding(12).Background(pal.warningWash).Radius(radiusControl)
			return
		}

		ui.Column(c).FillWidth().Gap(8).Children(func() {
			downloadBtn := ui.ButtonBase(c.Key("download-existing-all")).
				Label(fmt.Sprintf("下载全部 %d %s", len(choices), unit)).
				Row().FillWidth().Wrap().Gap(12).AlignItems(ui.Center).Padding(12, 16).Radius(radiusControl).
				Border(1, pal.line).Background(pal.surface).Cursor(ui.CursorPointer)
			if allSelected {
				downloadBtn.BorderColor(pal.accent).Background(pal.accentWash)
			} else if downloadBtn.Hovered() {
				downloadBtn.BorderColor(pal.hoverLine).Background(pal.surfaceHover)
			}
			tactile(downloadBtn).Children(func() {
				radioDot(c, allSelected)
				tabular(ui.Textf(c, "下载全部 %d %s", len(choices), unit)).FontSize(textSize(c, textBody)).FontWeight(500).TextColor(pal.ink)
				ui.Spacer(c)
				tabular(caption(c, totalSize))
			}).OnClick(func() { s.setDownloadExisting(true) })

			futureBtn := ui.ButtonBase(c.Key("download-future-only")).
				Label("仅追后续更新").
				Row().FillWidth().Gap(12).AlignItems(ui.Center).Padding(12, 16).Radius(radiusControl).
				Border(1, pal.line).Background(pal.surface).Cursor(ui.CursorPointer)
			if noneSelected {
				futureBtn.BorderColor(pal.accent).Background(pal.accentWash)
			} else if futureBtn.Hovered() {
				futureBtn.BorderColor(pal.hoverLine).Background(pal.surfaceHover)
			}
			tactile(futureBtn).Children(func() {
				radioDot(c, noneSelected)
				ui.Text(c, "仅追后续更新").FontSize(textSize(c, textBody)).TextColor(pal.ink).Grow(1).MinWidth(0)
			}).OnClick(func() { s.setDownloadExisting(false) })
		})

		if !allSelected && !noneSelected {
			caption(c, fmt.Sprintf("已自定义选择 %d / %d %s（%s）", len(selected), len(choices), unit, selectedSize))
		}

		ui.Row(c).Wrap().Gap(8).AlignItems(ui.Center).Children(func() {
			if s.EpisodeFilter != "" {
				epBadge := ui.Row(c.Key("focused-episode-filter-bar")).AlignItems(ui.Center).Gap(8).Children(func() {
					statusPill(c, "只看"+episodeLabel(s.EpisodeFilter), pal.accentInk, pal.accentWash)
					var clear ui.Element
					clear = compactQuiet(c, "clear-episode-filter", "返回全部集数", func() {
						s.resourceFilterKeyboard = clear.FocusVisible()
						s.resourceFilterFocus = s.resourceEpisodeAnchor
						s.toggleEpisodeFilter(s.EpisodeFilter)
					}).TextColor(pal.accentInk)
				})
				if !s.windowResized && !s.reducedMotion(c) {
					epBadge.Transition(fadeTransition)
				}
				s.applyReducedReveal(c, "focused-episode-filter-bar", epBadge)
			} else {
				s.clearReducedReveal("focused-episode-filter-bar")
			}
			ui.Spacer(c)
			toggleText := fmt.Sprintf("自选集数 / 查看明细 (%d)", len(choices))
			toggleAccess := fmt.Sprintf("自选集数 / 查看明细 (%d) ▾", len(choices))
			if s.ShowEpisodeDetails {
				toggleText, toggleAccess = "收起明细", "收起明细 ▴"
			}
			s.disclosureToggle(c, "toggle-episode-details", toggleText, toggleAccess, s.ShowEpisodeDetails, false, pal.accentInk, func() { s.ShowEpisodeDetails = !s.ShowEpisodeDetails })
		})

		if s.ShowEpisodeDetails {
			panel := ui.Column(c.Key("episode-details-panel")).FillWidth().Gap(16).Transition(s.collapseShiftTransition(c)).Children(func() {
				ui.Divider(c).Background(pal.line)
				s.focusedEpisodesDetailList(c, choices, byEpisode, selected)
			})
			s.applyReducedReveal(c, "episode-details-panel", panel)
		} else {
			s.clearReducedReveal("episode-details-panel")
		}
	})
}

func (s *State) hasAnyDownloadForResources() bool {
	if len(s.Downloads) == 0 {
		return false
	}
	cache := s.resourceListSnapshot()
	if s.downloadBases != nil && cache.hasAnyDownloadReady && cache.hasAnyDownloadRev == s.downloadQueueRevision {
		return cache.hasAnyDownload
	}
	foundAny := false
	for _, r := range s.resources() {
		if _, _, found := s.downloadForResource(r); found {
			foundAny = true
			break
		}
	}
	if s.downloadBases != nil {
		s.resourceListCache.hasAnyDownloadReady = true
		s.resourceListCache.hasAnyDownloadRev = s.downloadQueueRevision
		s.resourceListCache.hasAnyDownload = foundAny
	}
	return foundAny
}

func (s *State) focusedEpisodesDetailList(c *ui.Context, choices []Resource, byEpisode map[string]Resource, selected []Resource) {
	all := len(choices) > 0 && len(selected) == len(choices)
	cache := s.resourceListSnapshot()
	resources := cache.sorted
	visible, dupCounts, ids := s.previewResourceRows(false, byEpisode)
	motion := &s.setupEpisodeMotion
	duration := gridSearchDuration
	if s.resourceFilterKeyboard {
		duration = gridKeyboardReflowDuration
	}
	s.resourceFilterKeyboard = false
	filter := s.resourceFilterKey()
	motion.sync(c, s.viewFrame, filter, 0, ids, duration, 0, s.reducedMotion(c), s.windowResized)
	motion.ownsSearchExits = true
	var selectAll, selectNone, onlyMatches ui.Element
	ui.Row(c).Wrap().Gap(controlGap).AlignItems(ui.Center).Children(func() {
		if !s.Editing {
			selectAll = ui.Checkbox(c.Key("select-all"), &all, "全选符合条件的集数").Disabled(len(choices) == 0).OnChange(func() {
				s.setDownloadExisting(all)
			})
			selectNone = compactQuiet(c, "select-none", "清空选择", func() { s.setDownloadExisting(false) }).TextColor(colors(c).muted)
			ui.Spacer(c)
		}
		onlyMatches = ui.Checkbox(c.Key("only-matches"), &s.OnlyMatches, "只看匹配").OnChange(func() {
			s.resourceFilterKeyboard = onlyMatches.FocusVisible()
		})
		if onlyMatches.Changed() && onlyMatches.FocusVisible() {
			s.resourceFilterKeyboard = true
		}
		if !s.TitleSetup {
			ui.Checkbox(c.Key("show-original-titles"), &s.ShowOriginalTitles, "显示原标题")
		}
		if s.hasAnyDownloadForResources() {
			var onlyDownloaded ui.Element
			onlyDownloaded = ui.Checkbox(c.Key("only-downloaded"), &s.OnlyDownloaded, "只看已有任务").OnChange(func() {
				s.resourceFilterKeyboard = onlyDownloaded.FocusVisible()
			})
			if onlyDownloaded.Changed() && onlyDownloaded.FocusVisible() {
				s.resourceFilterKeyboard = true
			}
		}
	})

	host := ui.Column(c.Key("focused-resource-rows")).FillWidth().Gap(0)
	host.Children(func() {
		labels := s.resourceListCache.rowLabels
		s.mountResourceRows(c, host, ids, true, func(i int) ui.Element {
			res := visible[i]
			ok, reason := cache.match(res, s.Rule)
			return s.focusedResourceRow(c, res, labels[i], ok, reason, byEpisode[res.Episode].ID == res.ID, dupCounts[res.Episode])
		})
		if s.resourceFilterFocus != "" {
			target := selectAll
			if s.resourceFilterFocus == "only-matches" || !target.Valid() {
				target = onlyMatches
			} else if target.IsDisabled() && selectNone.Valid() {
				target = selectNone
			}
			if target.Valid() {
				target.Focus(ui.FocusOptions{PreventScroll: true})
			}
			s.resourceFilterFocus = ""
		}
		if len(visible) == 0 && len(resources) > 0 {
			host := ui.Column(c.Key("focused-episodes-empty")).Grow(1).FillWidth().Background(colors(c).surface)
			motion.capture("empty", "", host, nil)
			host.Children(func() {
				var clearBtn ui.Element
				clearBtn = s.empty(c, "没有符合筛选的资源", "试试清除筛选，看看这个字幕组的全部资源。", "清除筛选", func() {
					if clearBtn.FocusVisible() {
						s.resourceFilterKeyboard = true
						s.resourceFilterFocus = "only-matches"
					}
					s.clearPreviewFilters()
				})
			})
		} else {
			s.clearReducedReveal("focused-episodes-empty")
		}
	})
}

func (s *State) focusedResourceRow(c *ui.Context, r Resource, labels resourceRowLabels, ok bool, reason string, episodeChoice bool, dupCount int) ui.Element {
	pal := colors(c)
	showTitle := s.TitleSetup || s.ShowOriginalTitles || r.Episode == "" || s.EpisodeFilter != "" || !s.OnlyMatches || (s.Editing && dupCount > 1)
	motion := &s.setupEpisodeMotion
	row := ui.Column(c.Key("resource-"+r.ID)).FillWidth().Padding(8, 0).Gap(4).BorderWidth(0, 0, 1, 0).BorderColor(pal.line)
	if motion.duration == 0 {
		row.Transition(s.resourceRowTransition())
	}
	motion.capture(r.ID, "", row, nil)
	row.Children(func() {
		ui.Row(c).Wrap().Gap(controlGap).AlignItems(ui.Center).Children(func() {
			if !s.Editing {
				on := s.Checked[r.ID] && ok
				pickKey := labels.pickKey
				var checkbox ui.Element
				pick := func(checked bool) {
					if s.EpisodeFilter != "" && s.EpisodeFilter == r.Episode {
						s.resourceFilterKeyboard = checkbox.FocusVisible()
					}
					s.setResourceChecked(r, checked)
					selected, _ := s.selected()
					s.DownloadExistingChoice = len(selected) > 0
				}
				checkbox = ui.Checkbox(c.Key(pickKey), &on, "").Label(labels.pickLabel).Disabled(!ok).OnChange(func() { pick(on) })
				motion.bindAction(pickKey, checkbox, func() { pick(!on) })
			}
			ui.Text(c, labels.episode).FontSize(textSize(c, textBody)).FontWeight(500).TextColor(pal.ink)
			if !s.Editing && dupCount > 1 && ok && episodeChoice {
				label := labels.compare
				if labels.revision != "" {
					label = labels.revision
				}
				if s.EpisodeFilter == r.Episode {
					label = "返回全部集数"
				}
				s.resourceEpisodeFilterButton(c, r, labels.filterKey, label, motion)
			}
			if d, idx, found := s.downloadForResource(r); found {
				s.resourceDownloadBadges(c, r, d, idx, nil)
			}
			ui.Spacer(c)
			if r.Published != "" {
				caption(c, r.Published)
			}
			caption(c, labels.size)
		})
		origTitleKey := "orig-title-" + r.ID
		if showTitle {
			if s.TitleSetup {
				s.clearReducedReveal(origTitleKey)
				s.originalTitle(c, r)
			} else {
				titleBox := ui.Box(c.Key(origTitleKey)).FillWidth()
				if motion.duration == 0 {
					titleBox.Transition(s.collapseShiftTransition(c))
				}
				titleBox.Children(func() {
					ui.Text(c, r.Title).FontSize(textSize(c, textMeta)).LineHeight(1.5).Selectable().TextColor(pal.muted)
				})
				s.applyReducedReveal(c, origTitleKey, titleBox)
			}
		} else {
			s.clearReducedReveal(origTitleKey)
		}
		if !ok {
			caption(c, reason)
		}
	})
	return row
}

var titleWordPattern = regexp.MustCompile(`[\p{Latin}\p{N}]+(?:[-.+×][\p{Latin}\p{N}]+)*|[\p{L}]+`)

func (s *State) originalTitle(c *ui.Context, resource Resource) {
	pal := colors(c)
	ui.Row(c).Wrap().Gap(0).Children(func() {
		offset := 0
		for index, span := range titleWordPattern.FindAllStringIndex(resource.Title, -1) {
			if span[0] > offset {
				ui.Text(c, resource.Title[offset:span[0]]).FontSize(textSize(c, textBody)).LineHeight(1.5).TextColor(pal.muted)
			}
			word := resource.Title[span[0]:span[1]]
			active := s.ActiveTitleRow == resource.ID && s.ActiveTitleWord == word
			choice := s.wordChoice(word)
			button := ui.ButtonBase(c.Key(fmt.Sprintf("title-word-%d", index))).
				Label("查看标题词「" + word + "」").
				Padding(4).Radius(radiusSmall).Cursor(ui.CursorPointer).
				FontSize(textSize(c, textBody)).FontWeight(500).TextColor(pal.ink)
			tactile(button)
			if active || choice == wordWant {
				button.Background(pal.accentWash).TextColor(pal.accentInk)
			} else if choice == wordAvoid {
				button.Background(pal.sunken).TextColor(pal.muted)
			} else if button.Hovered() {
				button.Background(pal.accentWash).TextColor(pal.accentInk)
			}
			button.Children(func() { ui.Text(c, word) }).OnClick(func() {
				if s.ActiveTitleRow == resource.ID && s.ActiveTitleWord == word {
					s.ActiveTitleWord, s.ActiveTitleRow = "", ""
					return
				}
				s.ActiveTitleWord, s.ActiveTitleRow = word, resource.ID
			})
			offset = span[1]
		}
		if offset < len(resource.Title) {
			ui.Text(c, resource.Title[offset:]).FontSize(textSize(c, textBody)).LineHeight(1.5).TextColor(pal.muted)
		}
	})
	if s.ActiveTitleRow == "" || s.ActiveTitleWord == "" {
		s.wordPanel = wordPanelMotion{}
		return
	}
	if s.ActiveTitleRow != resource.ID {
		return
	}
	word := s.ActiveTitleWord
	panel := ui.Column(c.Key("original-title-word-panel-"+resource.ID)).FillWidth().Padding(12, 16).Gap(8).Radius(radiusControl).Background(pal.sunken)
	if s.windowResized {
		s.wordPanel = wordPanelMotion{lastRow: resource.ID, lastWord: word}
		panel.Transition(ui.ElementTransition{Colors: true})
	} else if s.reducedMotion(c) {
		if s.wordPanel.lastRow != resource.ID || s.wordPanel.lastWord != word {
			s.wordPanel = wordPanelMotion{lastRow: resource.ID, lastWord: word, fadeStarted: c.Now()}
		}
		if !s.wordPanel.fadeStarted.IsZero() {
			const duration = 150 * time.Millisecond
			elapsed := c.Now().Sub(s.wordPanel.fadeStarted)
			if elapsed >= duration {
				s.wordPanel.fadeStarted = time.Time{}
			} else {
				panel.Opacity(float32(elapsed) / float32(duration))
				c.AnimationFrame()
			}
		}
	} else {
		s.wordPanel = wordPanelMotion{lastRow: resource.ID, lastWord: word}
		panel.Transition(collapseTransition)
	}
	panel.Children(func() {
		meaning := caption(c, word+" · "+core.ReleaseWordMeaning(word))
		if !s.windowResized && !s.reducedMotion(c) {
			meaning.ContentTransition(ui.ContentTransition{Animation: &contentMotion})
		}
		selected := s.wordChoice(word)
		ui.RadioGroup(c, func() {
			for _, option := range []struct {
				label  string
				choice wordChoice
			}{{"包含", wordWant}, {"不包含", wordAvoid}} {
				count := s.countRuleMatchesWithWord(word, option.choice)
				label := fmt.Sprintf("%s「%s」 · 剩 %d 条", option.label, word, count)
				radio := ui.RadioBase(c.Key(fmt.Sprintf("title-rule-%d", option.choice)), &selected, option.choice)
				s.setupRadio(c, radio, label, selected == option.choice, func() {
					s.setWord(word, option.choice)
				})
			}
		}).Label("标题词条件").Row().Wrap().Gap(8)
		clearKey := "title-rule-clear-" + resource.ID
		if s.wordChoice(word) != wordUnrestricted {
			clearHost := ui.Box(c.Key(clearKey)).AlignSelf(ui.Start).Transition(s.collapseShiftTransition(c)).Children(func() {
				compactQuiet(c, "title-rule-clear", "不再限制", func() { s.setWord(word, wordUnrestricted) }).TextColor(pal.muted)
			})
			s.applyReducedReveal(c, clearKey, clearHost)
		} else {
			s.clearReducedReveal(clearKey)
		}
	})
}
