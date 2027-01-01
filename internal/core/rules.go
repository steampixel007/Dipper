package core

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Normalize folds only ASCII case and full-width ASCII; script and punctuation
// differences outside that range retain their literal matching meaning.
func Normalize(s string) string {
	n := len(s)
	first := -1
	for i := 0; i < n; i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			first = i
			break
		}
		if c == 0xe3 && i+2 < n && s[i+1] == 0x80 && s[i+2] == 0x80 {
			first = i
			break
		}
		if c == 0xef && i+2 < n {
			b1, b2 := s[i+1], s[i+2]
			if (b1 == 0xbc && b2 >= 0x81 && b2 <= 0xbf) || (b1 == 0xbd && b2 >= 0x80 && b2 <= 0x9e) {
				first = i
				break
			}
		}
	}
	if first < 0 {
		return s
	}
	var b strings.Builder
	b.Grow(n)
	b.WriteString(s[:first])
	last := first
	for i := first; i < n; {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			b.WriteString(s[last:i])
			b.WriteByte(c + ('a' - 'A'))
			i++
			last = i
			continue
		}
		if c == 0xe3 && i+2 < n && s[i+1] == 0x80 && s[i+2] == 0x80 {
			b.WriteString(s[last:i])
			b.WriteByte(' ')
			i += 3
			last = i
			continue
		}
		if c == 0xef && i+2 < n {
			b1, b2 := s[i+1], s[i+2]
			var ascii byte
			if b1 == 0xbc && b2 >= 0x81 && b2 <= 0xbf {
				ascii = b2 - 0x60
			} else if b1 == 0xbd && b2 >= 0x80 && b2 <= 0x9e {
				ascii = b2 - 0x20
			}
			if ascii != 0 {
				if ascii >= 'A' && ascii <= 'Z' {
					ascii += 'a' - 'A'
				}
				b.WriteString(s[last:i])
				b.WriteByte(ascii)
				i += 3
				last = i
				continue
			}
		}
		i++
	}
	b.WriteString(s[last:])
	return b.String()
}

func cleanWords(words []string) []string {
	if len(words) == 0 {
		return nil
	}
	out := make([]string, 0, len(words))
	if len(words) <= 8 {
		for _, w := range words {
			w = strings.TrimSpace(Normalize(w))
			if w != "" && !slices.Contains(out, w) {
				out = append(out, w)
			}
		}
		if len(out) == 0 {
			return nil
		}
		return out
	}
	seen := make(map[string]struct{}, len(words))
	for _, w := range words {
		w = strings.TrimSpace(Normalize(w))
		if w != "" {
			if _, ok := seen[w]; !ok {
				seen[w] = struct{}{}
				out = append(out, w)
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func NormalizeRule(r Rule) Rule {
	out := Rule{All: cleanWords(r.All), None: cleanWords(r.None), Version: r.Version, VersionFormat: r.VersionFormat}
	for _, group := range r.Any {
		if words := cleanWords(group); len(words) > 0 {
			out.Any = append(out.Any, words)
		}
	}
	return out
}

func Match(title string, rule Rule) MatchResult {
	if rule.Version != nil {
		norm := Normalize(title)
		version, _ := parseReleaseWithFormat(norm, rule.VersionFormat != 0)
		if version != *rule.Version {
			return MatchResult{false, "标题标注的版本不同"}
		}
		if len(rule.All) == 0 && len(rule.None) == 0 && len(rule.Any) == 0 {
			return MatchResult{true, "符合条件"}
		}
		return matchNormalizedTitle(norm, NormalizeRule(rule))
	}
	return matchTitle(title, rule)
}

func MatchRelease(title string, version ReleaseVersion, rule Rule) MatchResult {
	if rule.Version != nil && !matchesReleaseVersion(title, version, rule) {
		return MatchResult{false, "标题标注的版本不同"}
	}
	return matchTitle(title, rule)
}

func matchReleaseWithNormalizedRule(title string, version ReleaseVersion, rule Rule) MatchResult {
	if rule.Version != nil && version != *rule.Version {
		return MatchResult{false, "标题标注的版本不同"}
	}
	if len(rule.All) == 0 && len(rule.None) == 0 && len(rule.Any) == 0 {
		return MatchResult{true, "符合条件"}
	}
	return matchNormalizedTitle(title, rule)
}

func matchesReleaseVersion(title string, version ReleaseVersion, rule Rule) bool {
	if rule.VersionFormat == 0 {
		collection := version.Collection
		version, _ = parseReleaseWithFormat(Normalize(title), false)
		version.Collection = collection
	}
	return version == *rule.Version
}

func matchTitle(title string, rule Rule) MatchResult {
	if len(rule.All) == 0 && len(rule.None) == 0 && len(rule.Any) == 0 {
		return MatchResult{true, "符合条件"}
	}
	return matchNormalizedTitle(Normalize(title), NormalizeRule(rule))
}

func matchNormalizedTitle(title string, rule Rule) MatchResult {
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
	regexp.MustCompile(`第\s*(\d{1,4}(?:\.\d+)?)(?:\(\d{1,4}\))?\s*[集话話]`),
	regexp.MustCompile(`\bs\d{1,2}[\s._-]*e\s*p?\s*(\d{1,4}(?:\.\d+)?)(?:v\d+)?\b`),
}

func formatEpisodeNumber(raw string) (string, bool) {
	if len(raw) == 0 {
		return "", false
	}
	if len(raw) <= 10 {
		dot := strings.IndexByte(raw, '.')
		if dot < 0 {
			i := 0
			for i+1 < len(raw) && raw[i] == '0' {
				i++
			}
			return raw[i:], true
		}
		intPart := raw[:dot]
		fracPart := raw[dot+1:]
		i := 0
		for i+1 < len(intPart) && intPart[i] == '0' {
			i++
		}
		end := len(fracPart)
		for end > 0 && fracPart[end-1] == '0' {
			end--
		}
		if end == 0 {
			return intPart[i:], true
		}
		return raw[i : dot+1+end], true
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return "", false
	}
	return strconv.FormatFloat(v, 'f', -1, 64), true
}

func scanEpisodeNumber(s string, pos int, maxIntDigits int) (intEnd, fullEnd int, ok bool) {
	n := len(s)
	d := pos
	for d < n && d-pos < maxIntDigits && s[d] >= '0' && s[d] <= '9' {
		d++
	}
	if d == pos {
		return pos, pos, false
	}
	intEnd = d
	if d+1 < n && s[d] == '.' && s[d+1] >= '0' && s[d+1] <= '9' {
		d++
		for d < n && s[d] >= '0' && s[d] <= '9' {
			d++
		}
	}
	return intEnd, d, true
}

func isEpisodePattern2Delim(c byte) bool {
	return isRegexSpace(c) || c == ']' || c == ')' || c == '_' || c == '.' || c == '-'
}

// scanEpisodePattern2 matches (?:^|[\s\[(_-])(?:ep?|episode)\s*(\d{1,4}(?:\.\d+)?)(?:[\s\])_.-]|$).
func scanEpisodePattern2(title string) string {
	n := len(title)
	for i := 0; i < n; i++ {
		if title[i] != 'e' {
			continue
		}
		if i > 0 {
			prev := title[i-1]
			if !isRegexSpace(prev) && prev != '[' && prev != '(' && prev != '_' && prev != '-' {
				continue
			}
		}
		// Match leftmost alternation order: ep | e | episode.
		var offsets [3]int
		oc := 0
		if i+1 < n && title[i+1] == 'p' {
			offsets[oc] = i + 2
			oc++
		}
		offsets[oc] = i + 1
		oc++
		if i+7 <= n && title[i:i+7] == "episode" {
			offsets[oc] = i + 7
			oc++
		}
		for k := 0; k < oc; k++ {
			j := offsets[k]
			for j < n && isRegexSpace(title[j]) {
				j++
			}
			intEnd, fullEnd, ok := scanEpisodeNumber(title, j, 4)
			if !ok {
				continue
			}
			if fullEnd == n || isEpisodePattern2Delim(title[fullEnd]) {
				return title[j:fullEnd]
			}
			// Backtrack over the optional fractional part when trailing text
			// (such as ".1080p") is not a valid fractional-episode delimiter.
			if fullEnd > intEnd {
				return title[j:intEnd]
			}
		}
	}
	return ""
}

// scanEpisodePattern3 matches (?:\s-\s|\[)(\d{1,4}(?:\.\d+)?)(?:v\d+)?(?:[\s\]]|$).
func scanEpisodePattern3(title string) string {
	n := len(title)
	for i := 0; i < n; i++ {
		var start int
		if title[i] == '[' {
			start = i + 1
		} else if i+2 < n && isRegexSpace(title[i]) && title[i+1] == '-' && isRegexSpace(title[i+2]) {
			start = i + 3
		} else {
			continue
		}
		intEnd, end, ok := scanEpisodeNumber(title, start, 4)
		if !ok {
			continue
		}
		// Four bare digits can also be a release year or a resolution.
		if intEnd-start == 4 {
			number := title[start:intEnd]
			if (number >= "1900" && number <= "2099") || knownResolutionHeight(number) != 0 {
				continue
			}
		}
		after := end
		if after+1 < n && title[after] == 'v' && title[after+1] >= '0' && title[after+1] <= '9' {
			after += 2
			for after < n && title[after] >= '0' && title[after] <= '9' {
				after++
			}
		}
		if after == n || isRegexSpace(title[after]) || title[after] == ']' {
			return title[start:end]
		}
	}
	return ""
}

func ParseEpisode(title string) string {
	title = Normalize(title)
	if strings.Contains(title, "第") {
		if m := episodePatterns[0].FindStringSubmatchIndex(title); m != nil {
			if out, ok := formatEpisodeNumber(title[m[2]:m[3]]); ok {
				return out
			}
		}
	}
	hasE := strings.IndexByte(title, 'e') >= 0
	if hasE && strings.IndexByte(title, 's') >= 0 {
		if m := episodePatterns[1].FindStringSubmatchIndex(title); m != nil {
			if out, ok := formatEpisodeNumber(title[m[2]:m[3]]); ok {
				return out
			}
		}
	}
	if hasE {
		if raw := scanEpisodePattern2(title); raw != "" {
			if out, ok := formatEpisodeNumber(raw); ok {
				return out
			}
		}
	}
	if strings.IndexByte(title, '[') >= 0 || strings.IndexByte(title, '-') >= 0 {
		if raw := scanEpisodePattern3(title); raw != "" {
			if out, ok := formatEpisodeNumber(raw); ok {
				return out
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
