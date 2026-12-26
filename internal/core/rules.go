package core

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Normalize folds only ASCII case and full-width ASCII; script and punctuation
// differences outside that range retain their literal matching meaning.
func Normalize(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 0xff01 && r <= 0xff5e {
			r -= 0xfee0
		}
		if r == 0x3000 {
			r = ' '
		}
		if r >= 'A' && r <= 'Z' {
			r += 'a' - 'A'
		}
		return r
	}, s)
}

func cleanWords(words []string) []string {
	var out []string
	seen := map[string]bool{}
	for _, w := range words {
		w = strings.TrimSpace(Normalize(w))
		if w != "" && !seen[w] {
			out = append(out, w)
			seen[w] = true
		}
	}
	return out
}

func NormalizeRule(r Rule) Rule {
	out := Rule{All: cleanWords(r.All), None: cleanWords(r.None), Version: r.Version}
	for _, group := range r.Any {
		if words := cleanWords(group); len(words) > 0 {
			out.Any = append(out.Any, words)
		}
	}
	return out
}

func Match(title string, rule Rule) MatchResult {
	if rule.Version != nil {
		return MatchRelease(title, ParseReleaseVersion(title), rule)
	}
	return matchTitle(title, rule)
}

func MatchRelease(title string, version ReleaseVersion, rule Rule) MatchResult {
	if rule.Version != nil && version != *rule.Version {
		return MatchResult{false, "标题标注的版本不同"}
	}
	return matchTitle(title, rule)
}

func matchTitle(title string, rule Rule) MatchResult {
	if len(rule.All) == 0 && len(rule.None) == 0 && len(rule.Any) == 0 {
		return MatchResult{true, "符合条件"}
	}
	title = Normalize(title)
	rule = NormalizeRule(rule)
	for _, w := range rule.All {
		if !strings.Contains(title, w) {
			return MatchResult{false, "缺少必需词：" + w}
		}
	}
	for _, w := range rule.None {
		if strings.Contains(title, w) {
			return MatchResult{false, "包含排除词：" + w}
		}
	}
	for _, group := range rule.Any {
		found := false
		for _, w := range group {
			if strings.Contains(title, w) {
				found = true
				break
			}
		}
		if !found {
			return MatchResult{false, "缺少任意词组：" + strings.Join(group, " / ")}
		}
	}
	return MatchResult{true, "符合条件"}
}

func (r Rule) Match(title string) MatchResult { return Match(title, r) }

var episodePatterns = []*regexp.Regexp{
	regexp.MustCompile(`第\s*(\d{1,3}(?:\.\d+)?)\s*[集话話]`),
	regexp.MustCompile(`(?i)\bs\d{1,2}[\s._-]*e\s*p?\s*(\d{1,4}(?:\.\d+)?)(?:v\d+)?\b`),
	regexp.MustCompile(`(?i)(?:^|[\s\[(_-])(?:EP?|Episode)\s*(\d{1,3}(?:\.\d+)?)(?:[\s\])_.-]|$)`),
	regexp.MustCompile(`(?:\s-\s|\[)(\d{1,3}(?:\.\d+)?)(?:v\d+)?(?:[\s\]]|$)`),
}

func ParseEpisode(title string) string {
	title = Normalize(title)
	for _, re := range episodePatterns {
		if m := re.FindStringSubmatch(title); m != nil {
			v, err := strconv.ParseFloat(m[1], 64)
			if err == nil {
				return strconv.FormatFloat(v, 'f', -1, 64)
			}
		}
	}
	return ""
}

// SuggestWords is kept for callers that want a quick suggestion list; it is
// the recognized release labels in title order.
func SuggestWords(title string) []string {
	return ReleaseTags(title)
}

func SubscriptionID(animeID, groupID string) string {
	return fmt.Sprintf("%d:%s%s", len(animeID), animeID, groupID)
}
