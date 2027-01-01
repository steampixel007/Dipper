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

func coveredEpisodes(items map[string]Item, normRule Rule) map[int]bool {
	covered := make(map[int]bool)
	for _, item := range items {
		if item.Status != ItemDownloaded && item.Status != ItemPending {
			continue
		}
		title := Normalize(item.Resource.Title)
		version, episodes := parseReleaseWithFormat(title, normRule.Version != nil && normRule.VersionFormat != 0)
		version.Collection = false
		if !matchReleaseWithNormalizedRule(title, version, normRule).Matches {
			continue
		}
		if episodes.last > episodes.first {
			for n := episodes.first; n <= episodes.last; n++ {
				covered[n] = true
			}
		} else if !episodes.batch {
			if n, err := strconv.Atoi(ParseReleaseContent(title).Episode); err == nil {
				covered[n] = true
			}
		}
	}
	return covered
}

var (
	movieTag      = regexp.MustCompile(`\[movie(?:\]|\s*[+&])|\(movie\)`)
	bundledExtras = regexp.MustCompile(`(?:正片|本篇|本編|movie)\s*\]?\s*[+&]\s*\[?(?:特典|映像特典|extras?\b|sp\b)|(?:附带|附帶|附赠|附贈)(?:剧场版|劇場版)?特典`)
	// A note such as 字幕仅重映片头及下集预告 describes the subtitles.
	previewTag = regexp.MustCompile(`\bpv\d*\b|(?:^|[\s\[\]():/]|剧场版|劇場版|\d+(?:集|话|話|s|秒))` +
		`(?:正式|先导|先導|终极|終極)?[预預]告(?:片)?(?:$|[\s\[\]():/*]|\d)`)
	specialTag = regexp.MustCompile(`\bsp\d*\b`)
)

// Only numbered episodes use Episode as a choice key. Several releases
// can have the same display label and must remain independently selectable.
type ReleaseContent struct {
	Episode string
	Label   string
	Feature bool
}

func (c ReleaseContent) Automatic() bool {
	return c.Episode != "" || c.Feature
}

func ParseReleaseContent(title string) ReleaseContent {
	text := releaseTextNormalizer.Replace(Normalize(title))
	marked := strings.Contains(text, "movie") && movieTag.MatchString(text)
	movie := marked || strings.Contains(text, "剧场版") || strings.Contains(text, "劇場版") || hasASCIIWord(text, "the movie")
	if (movie || strings.Contains(text, "正片")) && bundledExtras.MatchString(text) {
		return ReleaseContent{Label: "剧场版正片＋特典", Feature: true}
	}
	if label := extraLabel(text); label != "" {
		return ReleaseContent{Label: label}
	}
	if marked || strings.Contains(text, "[正片]") || movie && (strings.Contains(text, "正片") || strings.Contains(text, "本篇") || strings.Contains(text, "本編")) {
		return ReleaseContent{Label: "剧场版正片", Feature: true}
	}
	if episode := ParseEpisode(text); episode != "" {
		return ReleaseContent{Episode: episode}
	}
	if movie {
		return ReleaseContent{Label: "剧场版"}
	}
	return ReleaseContent{}
}

func extraLabel(text string) string {
	switch {
	case strings.Contains(text, "观影礼仪讲座"), strings.Contains(text, "觀影禮儀講座"):
		return "观影礼仪讲座"
	case strings.Contains(text, "特别舞台问候"), strings.Contains(text, "特別舞台問候"):
		return "特别舞台问候"
	case strings.Contains(text, "舞台问候"), strings.Contains(text, "舞台問候"), strings.Contains(text, "舞台挨拶"):
		return "舞台问候"
	case hasASCIIWord(text, "trailer"), (strings.Contains(text, "告") || strings.Contains(text, "pv")) && previewTag.MatchString(text):
		return "预告片"
	case strings.Contains(text, "花絮"), strings.Contains(text, "behind the scenes"):
		return "花絮"
	case strings.Contains(text, "访谈"), strings.Contains(text, "訪談"), hasASCIIWord(text, "interview"):
		return "访谈"
	case strings.Contains(text, "特典"), hasASCIIWord(text, "extras"), strings.Contains(text, "sp") && specialTag.MatchString(text):
		return "特典"
	default:
		return ""
	}
}
