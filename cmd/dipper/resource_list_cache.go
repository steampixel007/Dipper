package main

import (
	"cmp"
	"encoding/binary"
	"fmt"
	"slices"

	"github.com/steampixel007/Dipper/internal/core"
)

type resourceMatchResult struct {
	ok     bool
	reason string
}

type wordCountKey struct {
	word   string
	choice wordChoice
}

type resourceContentCache struct {
	signature         uint64
	ready             bool
	quickWords        []string
	quickWordsReady   bool
	titleSamples      []titleSample
	titleSamplesReady bool
}

type resourceListCache struct {
	contentSignature    uint64
	signature           uint64
	sorted              []Resource
	matching            []Resource
	matches             map[string]resourceMatchResult
	wordChoices         map[string]wordChoice
	wordMatchCounts     map[wordCountKey]int
	matchSummaryReady   bool
	matchEpisodes       int
	matchMB             int
	choicesSignature    uint64
	choicesReady        bool
	choices             []Resource
	byEpisode           map[string]Resource
	visibleSignature    uint64
	visibleReady        bool
	visible             []Resource
	visibleIDs          []string
	duplicateCounts     map[string]int
	rowLabels           []resourceRowLabels
	collisionReady      bool
	collisions          int
	hasAnyDownloadReady bool
	hasAnyDownloadRev   uint64
	hasAnyDownload      bool
	planSignature       uint64
	planReady           bool
	plan                submissionPlan
}

type resourceRowLabels struct {
	episode, size, pickKey, pickLabel string
	filterKey, compare, revision      string
}

func (c resourceListCache) match(resource Resource, rule Rule) (bool, string) {
	if resource.ID != "" {
		if result, ok := c.matches[resource.ID]; ok {
			return result.ok, result.reason
		}
	}
	return matchResource(resource, rule)
}

// setResourceList replaces the history projection. Published entries are immutable.
func (s *State) setResourceList(resources []Resource) {
	if s.resourceListManaged && len(resources) > 0 && len(resources) == len(s.ResourceList) && &resources[0] == &s.ResourceList[0] {
		// Magnets are stored separately from the immutable display rows.
		s.resourceListCache.planReady = false
		return
	}
	s.ResourceList = resources
	s.resourceListManaged = true
	s.resourceListCache = resourceListCache{}
	s.resourceContentCache = resourceContentCache{}
	s.resourceListContentSignatureReady = false
}

func (s *State) currentResourceListContentSignature() uint64 {
	if s.resourceListManaged {
		if !s.resourceListContentSignatureReady {
			s.resourceListContentSignatureValue = resourceListContentSignature(s)
			s.resourceListContentSignatureReady = true
		}
		return s.resourceListContentSignatureValue
	}
	contentSignature := s.resourceListContentSignatureValue
	if s.viewFrame == 0 || !s.resourceListContentSignatureReady || s.resourceListContentSignatureFrame != s.viewFrame {
		contentSignature = resourceListContentSignature(s)
		if s.viewFrame != 0 {
			s.resourceListContentSignatureFrame = s.viewFrame
			s.resourceListContentSignatureValue = contentSignature
			s.resourceListContentSignatureReady = true
		}
	}
	return contentSignature
}

func (s *State) resourceListSnapshot() resourceListCache {
	contentSignature := s.currentResourceListContentSignature()
	signature := hashUint64(contentSignature, hashRule(resourceHashOffset, s.Rule))
	cache := s.resourceListCache
	sameContent := cache.matches != nil && cache.contentSignature == contentSignature
	if sameContent && cache.signature == signature {
		return cache
	}

	sorted := cache.sorted
	if !sameContent {
		s.episodeRevisionCache = nil
		sorted = slices.Clone(s.resources())
		slices.SortStableFunc(sorted, func(a, b Resource) int {
			ea, oka := episodeNumber(a.Episode)
			eb, okb := episodeNumber(b.Episode)
			switch {
			case oka && okb:
				return cmp.Compare(ea, eb)
			case oka:
				return -1
			case okb:
				return 1
			default:
				return 0
			}
		})
	}

	matching := make([]Resource, 0, len(sorted))
	matches := make(map[string]resourceMatchResult, len(sorted))
	for _, resource := range sorted {
		ok, reason := matchResource(resource, s.Rule)
		if resource.ID != "" {
			matches[resource.ID] = resourceMatchResult{ok: ok, reason: reason}
		}
		if ok {
			matching = append(matching, resource)
		}
	}

	cache = resourceListCache{
		contentSignature: contentSignature,
		signature:        signature,
		sorted:           sorted,
		matching:         matching,
		matches:          matches,
	}
	s.resourceListCache = cache
	return cache
}

func checkedResourcesSignature(base uint64, resources []Resource, checked map[string]bool) uint64 {
	hash := base
	for _, resource := range resources {
		if checked[resource.ID] {
			hash = hashUint64(hash, 1)
		} else {
			hash = hashUint64(hash, 0)
		}
	}
	return hash
}

func (s *State) countRuleMatchesWithWord(word string, choice wordChoice) int {
	cache := s.resourceListSnapshot()
	key := wordCountKey{word: word, choice: choice}
	if cache.wordMatchCounts != nil {
		if count, ok := cache.wordMatchCounts[key]; ok {
			return count
		}
	}
	count := s.countRuleMatches(ruleWithWord(s.Rule, word, choice))
	if s.resourceListCache.wordMatchCounts == nil {
		s.resourceListCache.wordMatchCounts = make(map[wordCountKey]int, 4)
	}
	s.resourceListCache.wordMatchCounts[key] = count
	return count
}

func (s *State) collisionEpisodeCount() int {
	cache := s.resourceListSnapshot()
	if !cache.collisionReady {
		cache.collisions = collisionEpisodes(s, cache.matching)
		cache.collisionReady = true
		s.resourceListCache = cache
	}
	return cache.collisions
}

func (s *State) previewResourceRows(manual bool, byEpisode map[string]Resource) ([]Resource, map[string]int, []string) {
	cache := s.resourceListSnapshot()
	signature := resourceFilterSignature(s, cache.sorted, cache.signature, manual, byEpisode)
	if cache.visibleReady && cache.visibleSignature == signature {
		return cache.visible, cache.duplicateCounts, cache.visibleIDs
	}

	visible := make([]Resource, 0, len(cache.sorted))
	ids := make([]string, 0, len(cache.sorted))
	duplicateCounts := make(map[string]int)
	var newTitles map[string]bool
	filterNew := s.OnlyNew && s.viewingResources() && s.EditID != ""
	if filterNew {
		if sub, ok := s.subscription(s.EditID); ok {
			newTitles = sub.NewTitles
		}
	}
	for _, resource := range cache.sorted {
		ok, _ := cache.match(resource, s.Rule)
		if ok && resource.Episode != "" {
			duplicateCounts[resource.Episode]++
		}
		if !manual && s.OnlyMatches && !ok {
			continue
		}
		if s.EpisodeFilter != "" && resource.Episode != s.EpisodeFilter {
			continue
		}
		if choice, exists := byEpisode[resource.Episode]; exists && s.EpisodeFilter == "" &&
			!s.OnlyDownloaded && choice.ID != resource.ID {
			continue
		}
		if s.OnlyDownloaded {
			if _, _, found := s.downloadForResource(resource); !found {
				continue
			}
		}
		if filterNew && !newTitles[normalize(resource.Title)] {
			continue
		}
		visible = append(visible, resource)
		ids = append(ids, resource.ID)
	}

	cache.visibleSignature = signature
	cache.visibleReady = true
	cache.visible = visible
	cache.visibleIDs = ids
	cache.duplicateCounts = duplicateCounts
	cache.rowLabels = make([]resourceRowLabels, len(visible))
	for i, resource := range visible {
		labels := &cache.rowLabels[i]
		labels.episode = releaseLabelOrUnknown(resource.Episode, resource.Title)
		labels.size = "大小未知"
		if bytes := sizeBytes(resource.Bytes, resource.MB); bytes > 0 {
			labels.size = byteSizeText(bytes)
		}
		labels.pickKey, labels.pickLabel = "pick-"+resource.ID, "选择 "+resource.ID
		if count := duplicateCounts[resource.Episode]; count > 1 {
			labels.filterKey = "filter-episode-" + resource.ID
			labels.compare = fmt.Sprintf("同集 %d 条 · 更换", count)
			if rev := s.cachedEpisodeRevision(resource); rev > 1 {
				labels.revision = fmt.Sprintf("已选 v%d · 更换发布 (%d)", rev, count)
			}
		}
	}
	s.resourceListCache = cache
	return visible, duplicateCounts, ids
}

func resourceListContentSignature(s *State) uint64 {
	hash := resourceHashOffset
	hash = hashString(hash, s.AnimeID)
	hash = hashUint64(hash, uint64(len(s.resources())))
	for _, resource := range s.resources() {
		hash = hashResource(hash, resource)
	}
	return hash
}

func resourceFilterSignature(s *State, sorted []Resource, base uint64, manual bool, byEpisode map[string]Resource) uint64 {
	hash := base
	var flags uint64
	if manual {
		flags |= 1 << 0
	}
	if s.OnlyMatches {
		flags |= 1 << 1
	}
	if s.OnlyDownloaded {
		flags |= 1 << 2
	}
	if s.OnlyNew {
		flags |= 1 << 3
	}
	if s.viewingResources() {
		flags |= 1 << 4
	}
	hash = hashUint64(hash, flags)
	hash = hashString(hash, s.EpisodeFilter)
	hash = hashString(hash, s.EditID)
	filterNew := s.OnlyNew && s.viewingResources() && s.EditID != ""
	var newTitles map[string]bool
	if filterNew {
		if sub, ok := s.subscription(s.EditID); ok {
			newTitles = sub.NewTitles
		}
	}
	for _, resource := range sorted {
		if choice, ok := byEpisode[resource.Episode]; ok {
			hash = hashString(hash, resource.Episode)
			hash = hashString(hash, choice.ID)
		}
		if filterNew {
			if newTitles[normalize(resource.Title)] {
				hash = hashUint64(hash, 1)
			} else {
				hash = hashUint64(hash, 0)
			}
		}
	}
	if s.OnlyDownloaded {
		for _, resource := range sorted {
			hash = hashString(hash, s.resourceHashes[resource.ID])
		}
		hash = hashUint64(hash, uint64(len(s.Downloads)))
		for _, download := range s.Downloads {
			hash = hashString(hash, download.ID)
			hash = hashString(hash, download.ResourceID)
		}
	}
	return hash
}

const resourceHashOffset = uint64(14695981039346656037)
const resourceHashPrime = uint64(1099511628211)

func hashUint64(hash, value uint64) uint64 {
	var bytes [8]byte
	binary.LittleEndian.PutUint64(bytes[:], value)
	for _, b := range bytes {
		hash ^= uint64(b)
		hash *= resourceHashPrime
	}
	return hash
}

func hashBool(hash uint64, value bool) uint64 {
	if value {
		return hashUint64(hash, 1)
	}
	return hashUint64(hash, 0)
}

func hashString(hash uint64, value string) uint64 {
	for i := 0; i < len(value); i++ {
		hash ^= uint64(value[i])
		hash *= resourceHashPrime
	}
	return hashUint64(hash, uint64(len(value)))
}

func hashRule(hash uint64, rule Rule) uint64 {
	for _, word := range rule.All {
		hash = hashString(hash, word)
	}
	hash = hashUint64(hash, uint64(len(rule.All)))
	for _, word := range rule.None {
		hash = hashString(hash, word)
	}
	hash = hashUint64(hash, uint64(len(rule.None)))
	for _, group := range rule.Any {
		for _, word := range group {
			hash = hashString(hash, word)
		}
		hash = hashUint64(hash, uint64(len(group)))
	}
	hash = hashUint64(hash, uint64(len(rule.Any)))
	if rule.Version == nil {
		return hashUint64(hash, 0)
	}
	hash = hashUint64(hash, 1)
	hash = hashUint64(hash, uint64(rule.VersionFormat))
	return hashReleaseVersion(hash, *rule.Version)
}

func hashResource(hash uint64, resource Resource) uint64 {
	hash = hashString(hash, resource.ID)
	hash = hashString(hash, resource.Title)
	hash = hashString(hash, resource.Episode)
	hash = hashString(hash, resource.Published)
	hash = hashUint64(hash, uint64(resource.Bytes))
	hash = hashUint64(hash, uint64(resource.MB))
	for _, token := range resource.Tokens {
		hash = hashString(hash, token)
	}
	hash = hashUint64(hash, uint64(len(resource.Tokens)))
	if resource.Version == nil {
		return hashUint64(hash, 0)
	}
	hash = hashUint64(hash, 1)
	return hashReleaseVersion(hash, *resource.Version)
}

func hashReleaseVersion(hash uint64, version core.ReleaseVersion) uint64 {
	hash = hashUint64(hash, uint64(version.Height))
	hash = hashUint64(hash, uint64(version.Language))
	hash = hashString(hash, version.Video)
	hash = hashString(hash, version.Audio)
	hash = hashString(hash, version.Container)
	hash = hashString(hash, version.Source)
	hash = hashString(hash, version.Subtitles)
	hash = hashString(hash, version.Edition)
	hash = hashString(hash, version.SubtitleCodec)
	hash = hashString(hash, version.VideoProfile)
	hash = hashString(hash, version.VideoLevel)
	hash = hashString(hash, version.VideoTier)
	hash = hashString(hash, version.DynamicRange)
	hash = hashString(hash, version.FrameRate)
	hash = hashUint64(hash, uint64(version.BitDepth))
	for _, value := range []bool{version.HDR, version.Collection, version.Ambiguous, version.Interlaced, version.NoSubtitles, version.NoChineseSubtitles} {
		if value {
			hash = hashUint64(hash, 1)
		} else {
			hash = hashUint64(hash, 0)
		}
	}
	return hash
}
