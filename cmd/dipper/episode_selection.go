package main

import (
	"regexp"
	"strconv"

	"github.com/steampixel007/Dipper/internal/core"
)

var episodeRevisionPattern = regexp.MustCompile(`(?i)(?:\[|\s-\s|\bs\d{1,2}[\s._-]*e\s*p?\s*)(\d{1,4}(?:\.\d+)?)v(\d+)\b`)

type episodeRevisionKey struct {
	id      string
	title   string
	episode string
}

func episodeRevision(resource Resource) int {
	episode, known := episodeNumber(resource.Episode)
	if known {
		for _, match := range episodeRevisionPattern.FindAllStringSubmatch(core.Normalize(resource.Title), -1) {
			if number, ok := episodeNumber(match[1]); ok && number == episode {
				if revision, err := strconv.Atoi(match[2]); err == nil {
					return revision
				}
			}
		}
	}
	return 1
}

func (s *State) cachedEpisodeRevision(resource Resource) int {
	if s.episodeRevisionCache == nil {
		s.episodeRevisionCache = make(map[episodeRevisionKey]int)
	}
	key := episodeRevisionKey{id: resource.ID, title: resource.Title, episode: resource.Episode}
	if revision, ok := s.episodeRevisionCache[key]; ok {
		return revision
	}
	revision := episodeRevision(resource)
	s.episodeRevisionCache[key] = revision
	return revision
}

func (s *State) selectsOnePerEpisode() bool {
	return s.VersionSetup && !s.Editing && !s.Backfill && (s.Rule.Version != nil || (s.TitleSetup && hasTitleConditions(s.Rule)))
}

func (s *State) episodeChoices(matches []Resource) ([]Resource, map[string]Resource) {
	if !s.selectsOnePerEpisode() {
		return matches, nil
	}
	cache := s.resourceListSnapshot()
	useCache := len(matches) == len(cache.matching) && (len(matches) == 0 || &matches[0] == &cache.matching[0])
	if useCache {
		// With one release per known episode, checking a row cannot change the choices.
		if cache.choicesReady && len(cache.byEpisode) == len(matches) {
			return cache.choices, cache.byEpisode
		}
		signature := checkedResourcesSignature(cache.signature, cache.matching, s.Checked)
		if cache.choicesReady && cache.choicesSignature == signature {
			return cache.choices, cache.byEpisode
		}
		choices, byEpisode := s.computeEpisodeChoices(matches)
		cache.choicesSignature = signature
		cache.choicesReady = true
		cache.choices = choices
		cache.byEpisode = byEpisode
		s.resourceListCache = cache
		return choices, byEpisode
	}
	return s.computeEpisodeChoices(matches)
}

func (s *State) computeEpisodeChoices(matches []Resource) ([]Resource, map[string]Resource) {
	byEpisode := make(map[string]Resource, len(matches))
	for _, resource := range matches {
		if resource.Episode == "" {
			continue
		}
		current, exists := byEpisode[resource.Episode]
		picked, currentPicked := s.Checked[resource.ID], s.Checked[current.ID]
		if !exists || (picked && !currentPicked) ||
			(picked == currentPicked && s.preferredEpisodeRelease(resource, current)) {
			byEpisode[resource.Episode] = resource
		}
	}
	if len(byEpisode) == len(matches) {
		return matches, byEpisode
	}
	choices := make([]Resource, 0, len(byEpisode))
	for _, resource := range matches {
		if resource.Episode == "" || byEpisode[resource.Episode].ID == resource.ID {
			choices = append(choices, resource)
		}
	}
	return choices, byEpisode
}

func (s *State) preferredEpisodeRelease(candidate, current Resource) bool {
	revision, currentRevision := s.cachedEpisodeRevision(candidate), s.cachedEpisodeRevision(current)
	if revision != currentRevision {
		return revision > currentRevision
	}
	return candidate.Published > current.Published
}

func preferredEpisodeRelease(candidate, current Resource) bool {
	revision, currentRevision := episodeRevision(candidate), episodeRevision(current)
	if revision != currentRevision {
		return revision > currentRevision
	}
	return candidate.Published > current.Published
}

func (s *State) setResourceChecked(resource Resource, checked bool) {
	if checked && s.selectsOnePerEpisode() && resource.Episode != "" {
		for _, alternative := range s.resources() {
			if alternative.Episode == resource.Episode {
				s.Checked[alternative.ID] = false
			}
		}
		if s.EpisodeFilter == resource.Episode {
			s.EpisodeFilter = ""
			s.ResourceScroll.Y = s.EpisodeFilterScroll
		}
	}
	s.Checked[resource.ID] = checked
}
