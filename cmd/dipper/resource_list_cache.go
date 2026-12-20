package main

import (
	"cmp"
	"encoding/binary"
	"slices"
)

type resourceListCache struct {
	signature        uint64
	sorted           []Resource
	matching         []Resource
	matchingIDs      map[string]struct{}
	evaluations      map[string]resourceEvaluation
	episodeRevisions map[string]int
	visibleSignature uint64
	visibleReady     bool
	visible          []Resource
	visibleIDs       []string
	duplicateCounts  map[string]int
}

type resourceEvaluation struct {
	matches bool
	reason  string
}

func (s *State) resourceListSnapshot() resourceListCache {
	contentSignature := s.resourceListContentSignatureValue
	if s.viewFrame == 0 || !s.resourceListContentSignatureReady || s.resourceListContentSignatureFrame != s.viewFrame {
		contentSignature = resourceListContentSignature(s)
		if s.viewFrame != 0 {
			s.resourceListContentSignatureFrame = s.viewFrame
			s.resourceListContentSignatureValue = contentSignature
			s.resourceListContentSignatureReady = true
		}
	}
	signature := hashUint64(contentSignature, hashRule(resourceHashOffset, s.Rule))
	cache := s.resourceListCache
	if cache.signature == signature {
		return cache
	}

	sorted := slices.Clone(s.resources())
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

	matching := make([]Resource, 0, len(sorted))
	matchingIDs := make(map[string]struct{})
	evaluations := make(map[string]resourceEvaluation, len(sorted))
	for _, resource := range sorted {
		ok, reason := matchResource(resource, s.Rule)
		evaluations[resource.ID] = resourceEvaluation{matches: ok, reason: reason}
		if ok {
			matching = append(matching, resource)
			matchingIDs[resource.ID] = struct{}{}
		}
	}

	cache = resourceListCache{
		signature:   signature,
		sorted:      sorted,
		matching:    matching,
		matchingIDs: matchingIDs,
		evaluations: evaluations,
	}
	s.resourceListCache = cache
	return cache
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
	for _, resource := range cache.sorted {
		ok := cache.evaluations[resource.ID].matches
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
		if s.OnlyNew && s.ViewResources && s.EditID != "" && !s.isNewRelease(resource.Title) {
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

func (s *State) resourceEvaluation(resource Resource) resourceEvaluation {
	cache := s.resourceListSnapshot()
	if evaluation, ok := cache.evaluations[resource.ID]; ok {
		return evaluation
	}
	ok, reason := matchResource(resource, s.Rule)
	return resourceEvaluation{matches: ok, reason: reason}
}

func (s *State) cachedEpisodeRevision(resource Resource) int {
	cache := s.resourceListSnapshot()
	if revision, ok := cache.episodeRevisions[resource.ID]; ok {
		return revision
	}
	revision := episodeRevision(resource)
	if cache.episodeRevisions == nil {
		cache.episodeRevisions = make(map[string]int)
	}
	cache.episodeRevisions[resource.ID] = revision
	s.resourceListCache = cache
	return revision
}

func resourceFilterSignature(s *State, sorted []Resource, base uint64, manual bool, byEpisode map[string]Resource) uint64 {
	hash := base
	if manual {
		hash = hashUint64(hash, 1)
	}
	for _, value := range []bool{s.OnlyMatches, s.OnlyDownloaded, s.OnlyNew, s.ViewResources} {
		if value {
			hash = hashUint64(hash, 1)
		} else {
			hash = hashUint64(hash, 0)
		}
	}
	hash = hashString(hash, s.EpisodeFilter)
	hash = hashString(hash, s.EditID)
	for _, resource := range sorted {
		if choice, ok := byEpisode[resource.Episode]; ok {
			hash = hashString(hash, resource.Episode)
			hash = hashString(hash, choice.ID)
		}
		if s.OnlyNew && s.ViewResources && s.EditID != "" {
			if s.isNewRelease(resource.Title) {
				hash = hashUint64(hash, 1)
			} else {
				hash = hashUint64(hash, 0)
			}
		}
	}
	if s.OnlyDownloaded {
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
	version := rule.Version
	hash = hashUint64(hash, 1)
	hash = hashUint64(hash, uint64(version.Height))
	hash = hashUint64(hash, uint64(version.Language))
	hash = hashString(hash, version.Video)
	hash = hashString(hash, version.Audio)
	hash = hashString(hash, version.Container)
	hash = hashString(hash, version.Source)
	hash = hashString(hash, version.Subtitles)
	hash = hashString(hash, version.Edition)
	hash = hashUint64(hash, uint64(version.BitDepth))
	for _, value := range []bool{version.HDR, version.Collection, version.Ambiguous} {
		if value {
			hash = hashUint64(hash, 1)
		} else {
			hash = hashUint64(hash, 0)
		}
	}
	return hash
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
	version := resource.Version
	hash = hashUint64(hash, uint64(version.Height))
	hash = hashUint64(hash, uint64(version.Language))
	hash = hashString(hash, version.Video)
	hash = hashString(hash, version.Audio)
	hash = hashString(hash, version.Container)
	hash = hashString(hash, version.Source)
	hash = hashString(hash, version.Subtitles)
	hash = hashString(hash, version.Edition)
	hash = hashUint64(hash, uint64(version.BitDepth))
	for _, value := range []bool{version.HDR, version.Collection, version.Ambiguous} {
		if value {
			hash = hashUint64(hash, 1)
		} else {
			hash = hashUint64(hash, 0)
		}
	}
	return hash
}
