package core

import (
	"regexp"
	"strconv"
	"strings"
)

type releaseEpisodes struct {
	first, last int
	batch       bool
}

func (e releaseEpisodes) collection() bool {
	return e.batch || e.last > e.first
}

func (e releaseEpisodes) doubleEpisode() bool {
	return !e.batch && e.last == e.first+1
}

var (
	collectionLabel = regexp.MustCompile(`合[集辑輯]|全集|整季|打包|批量|全\s*(?:[2-9]|[1-9][0-9]+)\s*[集话話]|\b(?:batch|complete)\b`)
	rangeSeparator  = regexp.MustCompile(`\d\s*[-~至–—]`)
	episodeRange    = regexp.MustCompile(
		`(\b(?:s\d+[\s.-]*)?(?:ep?|episode)|\btv|第|[\[(]|^|\s)\s*` +
			`(\d{1,4})(\s*[-~至–—]\s*)(?:ep?|第)?\s*(\d{1,4})` +
			`(?:fin|end|tv|[集话話完])?(?:$|[\s\]\[()+./])`)
)

// The input has already been folded and its title brackets normalized.
func parseReleaseEpisodes(text string) releaseEpisodes {
	var result releaseEpisodes
	if strings.ContainsAny(text, "合全整打批") || strings.Contains(text, "batch") || strings.Contains(text, "complete") {
		body := stripLeadingGroupPrefix(text)
		result.batch = collectionLabel.MatchString(body)
		if !result.batch && len(body) < len(text) {
			// A leading [Batch] is a label, while [Batch Fansubs] is a group.
			first := strings.Trim(text[:len(text)-len(body)], " []\t\n\r")
			result.batch = first != "" && collectionLabel.FindString(first) == first
		}
	}
	if !strings.ContainsAny(text, "-~至–—") || !rangeSeparator.MatchString(text) {
		return result
	}
	for _, match := range episodeRange.FindAllStringSubmatch(text, -1) {
		prefix, start, separator, end := match[1], match[2], match[3], match[4]
		// A bare "2 - 03" usually separates a sequel number from a single episode.
		if strings.TrimSpace(prefix) == "" && strings.TrimSpace(separator) == "-" && separator != "-" {
			continue
		}
		if knownResolutionHeight(start) != 0 && knownResolutionHeight(end) != 0 {
			continue
		}
		first, _ := strconv.Atoi(start)
		last, _ := strconv.Atoi(end)
		if last <= first || (first >= 1900 && first <= 2099 && last <= 2099) {
			continue
		}
		if result.last != 0 && (first != result.first || last != result.last) {
			return releaseEpisodes{batch: true}
		}
		result.first, result.last = first, last
		if strings.HasSuffix(match[0], "+") {
			result.batch = true
		}
	}
	return result
}

func coveredEpisodes(sub Subscription) map[int]bool {
	covered := make(map[int]bool)
	for _, item := range sub.Items {
		if item.Status != ItemDownloaded && item.Status != ItemPending {
			continue
		}
		title := Normalize(item.Resource.Title)
		version, episodes := parseReleaseNormalized(title)
		version.Collection = false
		if sub.Rule.Version != nil && version != *sub.Rule.Version {
			continue
		}
		if episodes.last > episodes.first {
			for n := episodes.first; n <= episodes.last; n++ {
				covered[n] = true
			}
		} else if !episodes.batch {
			if n, err := strconv.Atoi(ParseEpisode(releaseTextNormalizer.Replace(title))); err == nil {
				covered[n] = true
			}
		}
	}
	return covered
}
