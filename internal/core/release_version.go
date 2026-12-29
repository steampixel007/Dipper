package core

import (
	"regexp"
	"regexp/syntax"
	"strconv"
	"strings"
)

type SubtitleLanguage uint8

const (
	SubtitleUnknown     SubtitleLanguage = 0
	SubtitleSimplified  SubtitleLanguage = 1
	SubtitleTraditional SubtitleLanguage = 2
)

type ReleaseVersion struct {
	Height                                              int
	Language                                            SubtitleLanguage
	Video, Audio, Container, Source, Subtitles, Edition string
	BitDepth                                            int
	HDR, Collection, Ambiguous                          bool
}

type releaseLabel struct {
	pattern  *regexp.Regexp
	literals []string
	value    string
	meaning  string
}

func releaseLabels(labels ...[3]string) []releaseLabel {
	result := make([]releaseLabel, 0, len(labels))
	for _, label := range labels {
		pattern := regexp.MustCompile(label[0])
		expr, err := syntax.Parse(label[0], syntax.Perl)
		if err != nil {
			panic(err)
		}
		result = append(result, releaseLabel{pattern, requiredLiterals(expr), label[1], label[2]})
	}
	return result
}

// Every match must contain at least one of these literals. Derive them from
// the expression so new aliases cannot silently get filtered out.
func requiredLiterals(expr *syntax.Regexp) []string {
	switch expr.Op {
	case syntax.OpLiteral:
		if expr.Flags&syntax.FoldCase == 0 {
			return []string{string(expr.Rune)}
		}
	case syntax.OpConcat:
		var best []string
		for _, part := range expr.Sub {
			words := requiredLiterals(part)
			// Prefer a mandatory prefix like "bd" over common alternatives
			// like "720", "1080" and "2160" in the same branch.
			if len(words) == 0 {
				continue
			}
			if len(words) == 1 && len(words[0]) >= 2 {
				return words
			}
			if len(best) == 0 || len(words[0]) > len(best[0]) {
				best = words
			}
		}
		return best
	case syntax.OpAlternate:
		var candidates []string
		for _, branch := range expr.Sub {
			words := requiredLiterals(branch)
			if len(words) == 0 {
				return nil
			}
			candidates = append(candidates, words...)
		}
		return candidates
	}
	return nil
}

func (label releaseLabel) possible(text string) bool {
	for _, literal := range label.literals {
		if strings.Contains(text, literal) {
			return true
		}
	}
	return len(label.literals) == 0
}

func (label releaseLabel) matches(text string) bool {
	return label.possible(text) && label.pattern.MatchString(text)
}

var releaseVideo = releaseLabels(
	[3]string{`\b(?:avc|[hx][. ]?264)\b`, "AVC", "视频编码，通常更容易在旧设备上播放"},
	[3]string{`\b(?:hevc|[hx][. ]?265)\b`, "HEVC", "视频编码，压缩效率较高，部分旧设备可能不支持"},
	[3]string{`\bav1\b`, "AV1", "视频编码，压缩效率较高，需要设备支持"},
)

var releaseAudio = releaseLabels(
	[3]string{`\b(?:heaac|he-aac|aac(?:-lc)?)(?:[257][.]?[01])?\b`, "AAC", "音频编码，和画面清晰度无关"},
	[3]string{`\bflac(?:x\d+)?\b`, "FLAC", "无损音频编码，和画面清晰度无关"},
	[3]string{`\b(?:\d?e-?ac-?3|ddp)(?:[257][.]?[01])?\b|\bdd\+(?:[257][.]?[01])?`, "EAC3", "杜比数字增强音频编码"},
	[3]string{`\b(?:ac-?3|dd)(?:[257][.]?[01])?\b`, "AC3", "杜比数字音频编码"},
	[3]string{`\bdts(?:-hd)?\b`, "DTS", "音频编码，和画面清晰度无关"},
	[3]string{`\btruehd\b`, "TrueHD", "音频编码，和画面清晰度无关"},
	[3]string{`\bopus\b`, "Opus", "音频编码，和画面清晰度无关"},
)

var releaseContainer = releaseLabels(
	[3]string{`\bmp4\b`, "MP4", "视频文件格式，通常更容易在不同设备上播放"},
	[3]string{`\bmkv\b`, "MKV", "视频文件格式，可以封装多条字幕或音轨"},
	[3]string{`\bavi\b`, "AVI", "视频文件格式"},
	[3]string{`\brmvb\b`, "RMVB", "视频文件格式"},
	[3]string{`\bwebm\b`, "WebM", "视频文件格式"},
)

var releaseSource = releaseLabels(
	[3]string{`\b(?:bd[- ]?rip|blu[- ]?ray|(?:bd)?remux|bdmv|jpbd)\b|\[bd\]|\bbd(?:720|1080|2160)[pi]\b`, "BD", "蓝光来源"},
	[3]string{`\bweb[- .]?dl\b`, "WEB-DL", "网络来源，标题标注为直接获取的版本"},
	[3]string{`\bweb[- .]?rip\b`, "WEBRip", "网络来源的转制版本"},
	[3]string{`\b(?:b-?global|baha(?:mut)?|crunchyroll|netflix|bilibili)\b|\[web\]`, "WEB", "网络来源"},
	[3]string{`\b(?:tv-?rip|hdtv|at-?x)\b`, "TV", "电视播出来源"},
	[3]string{`\bdvd[- ]?rip\b|\[dvd\]`, "DVD", "DVD 来源"},
)

var releaseSubtitleFormat = releaseLabels(
	[3]string{`内嵌|內嵌|硬字幕|硬压|硬壓|\b(?:hardsub|hard[ -]sub)\b`, "内嵌", "字幕已压进画面，播放时不能关闭"},
	[3]string{`内封|內封|内挂|內掛|软字幕|軟字幕|\b(?:softsub|soft[ -]sub)\b`, "内封", "字幕封装在视频里，需要播放器支持"},
	[3]string{`外挂|外掛|\b(?:external sub(?:title)?s?)\b`, "外挂", "字幕与视频分开，需要播放器支持加载字幕文件"},
)

var releaseEdition = releaseLabels(
	[3]string{`\b(?:uncensored|unrated)\b|无修正|無修正|无修版|無修版`, "无修正", "标题标注为无修正版"},
	[3]string{`修正版|\bv[2-9]\d*\b`, "修订", "标题标注为修订发布"},
	[3]string{`先行版|\bpreview\b`, "先行", "标题标注为先行发布"},
)

var (
	release4K                  = regexp.MustCompile(`\b(?:4k|uhd)\b`)
	releaseDepth               = regexp.MustCompile(`\b(?:(8|10|12)[- ]?bits?|(?:hi|ma(?:in)?)(10)p)\b`)
	releaseHDR                 = regexp.MustCompile(`\b(?:hdr(?:10\+?)?|hlg|dolby[. -]?vision|dovi)\b`)
	releaseCollectionKeyword   = regexp.MustCompile(`合[集輯]|全集|全(?:[2-9]|[1-9][0-9]+)[集话話]|批量|\b(?:batch|complete)\b`)
	releaseSeasonEpisodeRange  = regexp.MustCompile(`\bs\d+e\d+\s*[-~]\s*\d+\b`)
	releaseLanguageBoth        = regexp.MustCompile(`[简簡]繁|繁[简簡](?:[日中英双雙内內外字]|$|[^[:alnum:]\p{Han}])|[简簡][体體][&+ /]*繁[体體]|[\[(][简簡]\s*[/&+]\s*繁[\])]`)
	releaseLanguageASCII       = regexp.MustCompile(`\b(?:zh[- ]?hans|zh[- ]?cn|chs|gbk?|gb2312)\b`)
	releaseTraditionalASCII    = regexp.MustCompile(`\b(?:zh[- ]?hant|zh[- ]?(?:tw|hk)|cht|big[- ]?5)\b`)
	releaseSimplifiedShort     = regexp.MustCompile(`[\[(/+&]sc[\])/+&]`)
	releaseTraditionalShort    = regexp.MustCompile(`[\[(/+&]tc[\])/+&]`)
	releaseCamera              = regexp.MustCompile(`\b(?:cam(?:-rip)?|telecine|telesync)\b`)
	releaseSizeGB              = regexp.MustCompile(`\d+(?:\.\d+)?\s*gb\b`)
	releaseNoChineseSubtitles  = regexp.MustCompile(`[无無](?:中文字幕|中文字|字幕)|[日英]语无字|[日英]語無字|[\[(]生肉`)
	releaseLanguageSimple      = regexp.MustCompile(`简体|簡體|简中|簡中|[简簡][日英](?:[双雙内內外字]|[\])]|$)|[简簡](?:[双雙]语|[双雙]語|内嵌|內嵌|内封|內封|外挂|外掛|字幕)|[\[(][简簡](?:[\])]|$)`)
	releaseLanguageTraditional = regexp.MustCompile(`繁[体體中]|繁[日英](?:[双雙内內外字]|[\])]|$)|繁(?:[双雙]语|[双雙]語|内嵌|內嵌|内封|內封|外挂|外掛|字幕)|[\[(]繁(?:[\])]|$)`)
	releaseTextNormalizer      = strings.NewReplacer("【", "[", "】", "]", "_", " ")
)

func hasASCIIWord(text, word string) bool {
	wl := len(word)
	off := 0
	for {
		idx := strings.Index(text[off:], word)
		if idx < 0 {
			return false
		}
		start := off + idx
		end := start + wl
		if (start == 0 || !isASCIIWord(text[start-1])) && isASCIIWordEnd(text, end) {
			return true
		}
		off = start + 1
	}
}

func scanBracketRangeCollection(text string) bool {
	n := len(text)
	for i := 0; i < n; i++ {
		if text[i] != '[' && text[i] != '(' {
			continue
		}
		j := i + 1
		d1 := j
		for j < n && j-d1 < 4 && text[j] >= '0' && text[j] <= '9' {
			j++
		}
		if j == d1 {
			continue
		}
		for j < n && isRegexSpace(text[j]) {
			j++
		}
		if j >= n || (text[j] != '-' && text[j] != '~') {
			continue
		}
		j++
		for j < n && isRegexSpace(text[j]) {
			j++
		}
		d2 := j
		for j < n && j-d2 < 4 && text[j] >= '0' && text[j] <= '9' {
			j++
		}
		if j == d2 {
			continue
		}
		if j < n && (text[j] == ']' || text[j] == ')') {
			return true
		}
		k := j
		for k < n && isRegexSpace(text[k]) {
			k++
		}
		if k+3 <= n && text[k:k+3] == "fin" {
			k += 3
			if k < n && (text[k] == ']' || text[k] == ')') {
				return true
			}
		} else if k+6 <= n && (text[k:k+6] == "合集" || text[k:k+6] == "合輯") {
			k += 6
			if k < n && (text[k] == ']' || text[k] == ')') {
				return true
			}
		}
	}
	return false
}

// scanPrefixedEpisodeRange matches \bep?\s*\d{1,4}\s*[-~]\s*(?:ep?\s*)?\d{1,4}\b without regexp.
func scanPrefixedEpisodeRange(text string) bool {
	n := len(text)
	for i := 0; i < n; i++ {
		if text[i] != 'e' || (i > 0 && isASCIIWord(text[i-1])) {
			continue
		}
		j := i + 1
		if j < n && text[j] == 'p' {
			j++
		}
		for j < n && isRegexSpace(text[j]) {
			j++
		}
		d1 := j
		for j < n && j-d1 < 4 && text[j] >= '0' && text[j] <= '9' {
			j++
		}
		if j == d1 {
			continue
		}
		for j < n && isRegexSpace(text[j]) {
			j++
		}
		if j >= n || (text[j] != '-' && text[j] != '~') {
			continue
		}
		j++
		for j < n && isRegexSpace(text[j]) {
			j++
		}
		if j < n && text[j] == 'e' {
			k := j + 1
			if k < n && text[k] == 'p' {
				k++
			}
			for k < n && isRegexSpace(text[k]) {
				k++
			}
			if k < n && text[k] >= '0' && text[k] <= '9' {
				j = k
			}
		}
		d2 := j
		for j < n && j-d2 < 4 && text[j] >= '0' && text[j] <= '9' {
			j++
		}
		if j > d2 && isASCIIWordEnd(text, j) {
			return true
		}
	}
	return false
}

func stripLeadingGroupPrefix(text string) string {
	i := 0
	for i < len(text) {
		switch text[i] {
		case ' ', '\t', '\n', '\r', '\f', '\v':
			i++
			continue
		}
		break
	}
	if i >= len(text) || text[i] != '[' {
		return text
	}
	end := strings.IndexByte(text[i+1:], ']')
	if end <= 0 {
		return text
	}
	after := i + 1 + end + 1
	if after < len(text) {
		return text[after:]
	}
	return text
}

func matchesReleaseCollection(text string) bool {
	if (strings.Contains(text, "合") || strings.Contains(text, "全") || strings.Contains(text, "批") ||
		strings.Contains(text, "batch") || strings.Contains(text, "complete")) &&
		releaseCollectionKeyword.MatchString(text) {
		return true
	}
	hasRangeSep := strings.IndexByte(text, '-') >= 0 || strings.IndexByte(text, '~') >= 0
	if !hasRangeSep {
		return false
	}
	if (strings.IndexByte(text, '[') >= 0 || strings.IndexByte(text, '(') >= 0) && scanBracketRangeCollection(text) {
		return true
	}
	if strings.IndexByte(text, 'e') >= 0 {
		if strings.IndexByte(text, 's') >= 0 && releaseSeasonEpisodeRange.MatchString(text) {
			return true
		}
		if scanPrefixedEpisodeRange(text) {
			return true
		}
	}
	return false
}

func matchesReleaseContainer(text string) (string, bool) {
	var value string
	check := func(word, label string) bool {
		if !hasASCIIWord(text, word) {
			return false
		}
		if value != "" && value != label {
			value = ""
			return true
		}
		value = label
		return false
	}
	if check("mp4", "MP4") || check("mkv", "MKV") || check("avi", "AVI") || check("rmvb", "RMVB") || check("webm", "WebM") {
		return "", true
	}
	return value, false
}

func matchesReleaseHDR(text string) bool {
	if strings.Contains(text, "hdr") || strings.Contains(text, "hlg") ||
		strings.Contains(text, "dolby") || strings.Contains(text, "dovi") {
		return releaseHDR.MatchString(text)
	}
	return false
}

func matchesRelease4K(text string) bool {
	if strings.Contains(text, "4k") || strings.Contains(text, "uhd") {
		return release4K.MatchString(text)
	}
	return false
}

func knownResolutionHeight(s string) int {
	switch s {
	case "2160":
		return 2160
	case "1440":
		return 1440
	case "1080":
		return 1080
	case "960":
		return 960
	case "900":
		return 900
	case "820":
		return 820
	case "818":
		return 818
	case "816":
		return 816
	case "810":
		return 810
	case "800":
		return 800
	case "768":
		return 768
	case "720":
		return 720
	case "576":
		return 576
	case "540":
		return 540
	case "480":
		return 480
	case "360":
		return 360
	}
	return 0
}

func isRegexSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\f'
}

// scanReleaseResolutions matches releaseResolution without allocating submatch slices.
func scanReleaseResolutions(text string) (height int, ambiguous bool) {
	n := len(text)
	for i := 0; i < n; {
		if !isASCIIWord(text[i]) || (i > 0 && isASCIIWord(text[i-1])) {
			i++
			continue
		}
		// Form 1: \b(?:bd|ai)?(height)[pi]\b
		j := i
		if j+2 < n && ((text[j] == 'b' && text[j+1] == 'd') || (text[j] == 'a' && text[j+1] == 'i')) {
			j += 2
		}
		if j < n && text[j] >= '0' && text[j] <= '9' {
			dEnd := j
			for dEnd < n && text[dEnd] >= '0' && text[dEnd] <= '9' {
				dEnd++
			}
			if dEnd < n && (text[dEnd] == 'p' || text[dEnd] == 'i') && isASCIIWordEnd(text, dEnd+1) {
				if h := knownResolutionHeight(text[j:dEnd]); h != 0 {
					if height != 0 && height != h {
						ambiguous = true
					}
					height = h
					i = dEnd + 1
					continue
				}
			}
		}
		// Form 2: \b\d{3,4}\s*[x×*]\s*(height)p?\b
		if text[i] >= '0' && text[i] <= '9' {
			dEnd := i
			for dEnd < n && text[dEnd] >= '0' && text[dEnd] <= '9' {
				dEnd++
			}
			dLen := dEnd - i
			if dLen == 3 || dLen == 4 {
				k := dEnd
				for k < n && isRegexSpace(text[k]) {
					k++
				}
				sepWidth := 0
				if k < n && (text[k] == 'x' || text[k] == '*') {
					sepWidth = 1
				} else if k+1 < n && text[k] == 0xc3 && text[k+1] == 0x97 { // '×'
					sepWidth = 2
				}
				if sepWidth > 0 {
					k += sepWidth
					for k < n && isRegexSpace(text[k]) {
						k++
					}
					hStart := k
					for k < n && text[k] >= '0' && text[k] <= '9' {
						k++
					}
					if h := knownResolutionHeight(text[hStart:k]); h != 0 {
						end := k
						if end < n && text[end] == 'p' {
							end++
						}
						if isASCIIWordEnd(text, end) {
							if height != 0 && height != h {
								ambiguous = true
							}
							height = h
							i = end
							continue
						}
					}
				}
			}
		}
		for i < n && isASCIIWord(text[i]) {
			i++
		}
	}
	return height, ambiguous
}

func releaseLanguage(text string) SubtitleLanguage {
	if strings.Contains(text, "gb") && releaseSizeGB.MatchString(text) {
		text = releaseSizeGB.ReplaceAllString(text, " ")
	}
	if (strings.Contains(text, "无") || strings.Contains(text, "無") || strings.Contains(text, "生肉")) &&
		releaseNoChineseSubtitles.MatchString(text) {
		return SubtitleUnknown
	}
	trad := strings.Index(text, "繁")
	simp := strings.Index(text, "简")
	if alt := strings.Index(text, "簡"); alt >= 0 && (simp < 0 || alt < simp) {
		simp = alt
	}
	// These expressions start at a script marker or its opening bracket.
	if trad >= 0 && simp >= 0 && releaseLanguageBoth.MatchString(text[max(0, min(simp, trad)-1):]) {
		return SubtitleSimplified | SubtitleTraditional
	}
	var language SubtitleLanguage
	if (simp >= 0 && releaseLanguageSimple.MatchString(text[max(0, simp-1):])) ||
		((strings.Contains(text, "zh") || strings.Contains(text, "chs") || strings.Contains(text, "gb")) && releaseLanguageASCII.MatchString(text)) ||
		(strings.Contains(text, "sc") && releaseSimplifiedShort.MatchString(text)) {
		language |= SubtitleSimplified
	}
	if (trad >= 0 && releaseLanguageTraditional.MatchString(text[max(0, trad-1):])) ||
		(strings.Contains(text, "tc") && releaseTraditionalShort.MatchString(text) && !releaseCamera.MatchString(text)) ||
		((strings.Contains(text, "zh") || strings.Contains(text, "cht") || strings.Contains(text, "big")) && releaseTraditionalASCII.MatchString(text)) {
		language |= SubtitleTraditional
	}
	return language
}

func singleReleaseLabel(text string, labels []releaseLabel) (string, bool) {
	var value string
	for _, label := range labels {
		if !label.matches(text) {
			continue
		}
		if value != "" && value != label.value {
			return "", true
		}
		value = label.value
	}
	return value, false
}

func ParseReleaseVersion(title string) ReleaseVersion {
	return parseReleaseVersionNormalized(Normalize(title))
}

func parseReleaseVersionNormalized(text string) ReleaseVersion {
	if strings.Contains(text, "_") || strings.Contains(text, "【") || strings.Contains(text, "】") {
		text = releaseTextNormalizer.Replace(text)
	}
	text = stripLeadingGroupPrefix(text)
	var version ReleaseVersion
	version.Language = releaseLanguage(text)
	version.Collection = matchesReleaseCollection(text)
	version.HDR = matchesReleaseHDR(text)
	version.Height, version.Ambiguous = scanReleaseResolutions(text)
	if matchesRelease4K(text) {
		if version.Height != 0 && version.Height != 2160 {
			version.Ambiguous = true
		}
		version.Height = 2160
	}
	if strings.Contains(text, "bit") || strings.Contains(text, "10p") {
		rest := text
		for {
			match := releaseDepth.FindStringSubmatchIndex(rest)
			if match == nil {
				break
			}
			depth := releaseNumber(rest, match)
			if version.BitDepth != 0 && version.BitDepth != depth {
				version.Ambiguous = true
			}
			version.BitDepth = depth
			if match[1] <= 0 || match[1] >= len(rest) {
				break
			}
			rest = rest[match[1]:]
		}
	}
	if value, ambiguous := singleReleaseLabel(text, releaseVideo); value != "" || ambiguous {
		version.Video = value
		version.Ambiguous = version.Ambiguous || ambiguous
	}
	if value, ambiguous := matchesReleaseContainer(text); value != "" || ambiguous {
		version.Container = value
		version.Ambiguous = version.Ambiguous || ambiguous
	}
	if value, ambiguous := matchesReleaseSubtitleFormat(text); value != "" || ambiguous {
		version.Subtitles = value
		version.Ambiguous = version.Ambiguous || ambiguous
	}
	version.Audio = releaseAudioValue(text)
	for _, label := range releaseSource {
		if label.matches(text) {
			version.Source = label.value
			break
		}
	}
	for _, label := range releaseEdition {
		if label.value != "修订" && label.matches(text) {
			version.Edition = label.value
			break
		}
	}
	return version
}

// Resolution and bit depth each have two mutually exclusive numeric captures.
func releaseNumber(text string, match []int) int {
	start, end := match[2], match[3]
	if start < 0 {
		start, end = match[4], match[5]
	}
	number, _ := strconv.Atoi(text[start:end])
	return number
}

func ReleaseWordMeaning(word string) string {
	text := releaseTextNormalizer.Replace(Normalize(strings.TrimSpace(word)))
	if h, _ := scanReleaseResolutions(text); h != 0 || matchesRelease4K(text) {
		return "画面分辨率，数字越大通常越清晰"
	}
	if (strings.Contains(text, "bit") || strings.Contains(text, "10p")) && releaseDepth.MatchString(text) {
		return "视频色深，影响色彩过渡和设备兼容性"
	}
	if matchesReleaseHDR(text) {
		return "高动态范围，需要屏幕和播放器支持"
	}
	switch releaseLanguage("[" + text + "]") {
	case SubtitleSimplified | SubtitleTraditional:
		return "标题标注有简体和繁体中文字幕"
	case SubtitleSimplified:
		return "简体中文字幕"
	case SubtitleTraditional:
		return "繁体中文字幕"
	}
	for _, labels := range [][]releaseLabel{releaseVideo, releaseAudio, releaseContainer, releaseSource, releaseSubtitleFormat, releaseEdition} {
		for _, label := range labels {
			if label.matches(text) {
				return label.meaning
			}
		}
	}
	if matchesReleaseCollection(text) {
		return "包含多集的发布"
	}
	return "含义未识别"
}

func matchesReleaseSubtitleFormat(text string) (string, bool) {
	var value string
	record := func(v string) bool {
		if value != "" && value != v {
			value = ""
			return true
		}
		value = v
		return false
	}
	if strings.Contains(text, "内嵌") || strings.Contains(text, "內嵌") ||
		strings.Contains(text, "硬字幕") || strings.Contains(text, "硬压") || strings.Contains(text, "硬壓") ||
		(strings.Contains(text, "hard") && releaseSubtitleFormat[0].pattern.MatchString(text)) {
		if record("内嵌") {
			return "", true
		}
	}
	if strings.Contains(text, "内封") || strings.Contains(text, "內封") ||
		strings.Contains(text, "内挂") || strings.Contains(text, "內掛") ||
		strings.Contains(text, "软字幕") || strings.Contains(text, "軟字幕") ||
		(strings.Contains(text, "soft") && releaseSubtitleFormat[1].pattern.MatchString(text)) {
		if record("内封") {
			return "", true
		}
	}
	if strings.Contains(text, "外挂") || strings.Contains(text, "外掛") ||
		(strings.Contains(text, "external") && releaseSubtitleFormat[2].pattern.MatchString(text)) {
		if record("外挂") {
			return "", true
		}
	}
	return value, false
}

func releaseAudioValue(text string) string {
	remaining := text
	var first string
	var values []string
	add := func(v string) {
		if first == "" {
			first = v
			return
		}
		if values == nil {
			values = []string{first, v}
			return
		}
		values = append(values, v)
	}
	for _, label := range releaseAudio {
		if !label.possible(remaining) {
			continue
		}
		// Only EAC3 patterns (e-ac3, e-ac-3, dd+2.0) can overlap a subsequent
		// pattern (AC3). Other codecs never overlap later patterns, so they
		// can test without allocating match indices or rewriting remaining.
		if label.value == "EAC3" {
			if !((strings.IndexByte(remaining, '3') >= 0 && strings.Contains(remaining, "ac")) ||
				strings.Contains(remaining, "ddp") || strings.Contains(remaining, "dd+")) {
				continue
			}
			matches := label.pattern.FindAllStringIndex(remaining, -1)
			if len(matches) == 0 {
				continue
			}
			add(label.value)
			if strings.Contains(remaining, "ac") || strings.Contains(remaining, "dd") {
				var rest strings.Builder
				rest.Grow(len(remaining))
				last := 0
				for _, match := range matches {
					rest.WriteString(remaining[last:match[0]])
					rest.WriteByte(' ')
					last = match[1]
				}
				rest.WriteString(remaining[last:])
				remaining = rest.String()
			}
			continue
		}
		if label.pattern.MatchString(remaining) {
			add(label.value)
		}
	}
	if values == nil {
		return first
	}
	return strings.Join(values, "+")
}
