package core

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

var (
	releaseSubtitleCodecWords = regexp.MustCompile(`[\[(/](?:pgs|ass|ssa|srt|vobsub)(?:/\s*(?:pgs|ass|ssa|srt|vobsub))*[\])\s]|\b(?:pgs|srt|vobsub)(?:x[1-9][0-9]?)?\b|(?:字幕|外[挂掛]|[内內]封)\s+(?:ass|ssa)\b|\.(?:ass|ssa)\b`)
	releaseSDR                = regexp.MustCompile(`\bsdr\b`)
	releaseEastAsianSubtitle  = regexp.MustCompile(`[简簡繁](?:[日英])?(?:[中体體])?(?:[内內][封嵌挂掛]|外[挂掛]|硬字幕|软字幕|軟字幕)`)
	releaseCompactLanguages   = regexp.MustCompile(`([简簡繁]{1,2}[日英][简簡繁日英]{0,2})(?:[中体體])?(?:mkv|mp4|[多双雙][语語]|[内內][封嵌挂掛]|外[挂掛]|[硬软軟]?字幕|[\])/+&\s]|$)`)
	releaseSubtitleWords      = regexp.MustCompile(`(?:[简簡]中|[简簡]体|繁中|繁[体體]|[简簡]繁|[简簡]日繁|中日|日中|中英|英中|中文|日文|英文|德文|法文|意大利文|西班牙文|韩文|韓文|俄文)(?:[双雙]字|字幕|內封|内封|內嵌|内嵌|外掛|外挂|硬字幕|軟字幕|软字幕)|(?:^|[\[(/])(?:[内內]封)?(?:中|日|英|德|法|意|西|韩|韓|俄)字(?:[\])/\s]|$)|(?:(?:sub(?:title)?s?)[ .:-]+(?:jpn?|eng?|ger|deu|fre|fra|ita|spa|kor|rus)|(?:jpn?|eng?|ger|deu|fre|fra|ita|spa|kor|rus)[ .:-]+sub(?:title)?s?)\b`)
	releaseSubtitleCodecs     = releaseLabels(
		[3]string{`\bpgs(?:x[1-9][0-9]?)?\b`, "PGS", "图形字幕格式"},
		[3]string{`\bass\b`, "ASS", "文本字幕格式，支持样式"},
		[3]string{`\bssa\b`, "SSA", "文本字幕格式，支持样式"},
		[3]string{`\bsrt(?:x[1-9][0-9]?)?\b`, "SRT", "文本字幕格式"},
		[3]string{`\bvobsub(?:x[1-9][0-9]?)?\b`, "VobSub", "图形字幕格式"},
	)
	releaseWithoutSubtitles  = regexp.MustCompile(`[无無](?:任何)?字幕|[日英][语語][无無]字|\b(?:no[ -]sub(?:title)?s?|unsubbed)\b`)
	releaseVideoProfile      = regexp.MustCompile(`\b(?:constrained[ -]?baseline|baseline|main[ -]?10p?|main|hi(?:gh)?[ -]?10p?|high)(?:[ -]?profile\b|@|\s+level\b)|\b(?:main[ -]?10p?|hi(?:gh)?[ -]?10p?)\b`)
	releaseVideoLevel        = regexp.MustCompile(`(?:@l|(?:\blevel[ :=-]*|[级級][别別][ :=-]*)l?|\b(?:avc|hevc|av1)[ -]+l)([1-7](?:\.[0-9]+|b)?)(?:\b|$)`)
	releaseVideoTier         = regexp.MustCompile(`\b(?:main|high)[ -]+tier\b|@(?:main|high)(?:\b|$)`)
	releaseFrameRate         = regexp.MustCompile(`\b([1-9]\d?(?:\.\d{1,3})?|1\d\d(?:\.\d{1,3})?)\s*fps\b`)
	releaseNamedResolution   = regexp.MustCompile(`\b(?:fhd|full[ -]?hd|qhd|uhd(?:bd(?:rip)?)?|[248]k)\b|全高清|超高清`)
	releaseExtraSubtitleTags = regexp.MustCompile(`[简簡]日繁(?:多[语語])?|中日[双雙]字|(?:德文|日文|英文|意大利文)(?:字幕|内封|內封|外挂|外掛)|(?:内封|內封)日字|(?:[无無](?:中文字幕|字幕))`)
	releasePackedResolution  = regexp.MustCompile(`\b(?:web(?:[-. ]?(?:dl|rip))?|uhdbd(?:rip)?|bd[-. ]?rip|dvd|hdtv)?(\d{3,4})[pi](?:[2-9]\d|1\d\d)?\b`)
	releaseCompoundQuality   = regexp.MustCompile(`\b(?:ai|bd|web(?:[-. ]?(?:dl|rip))?|hdtv|dvd)\d{3,4}[pi]\b|\b\d{3,4}i\b`)
	releaseDynamicRanges     = releaseLabels(
		[3]string{`\bhdr10\+`, "HDR10+", "HDR10+ 高动态范围"},
		[3]string{`\bhdr10\b`, "HDR10", "HDR10 高动态范围"},
		[3]string{`\bhlg\b`, "HLG", "HLG 高动态范围"},
		[3]string{`\b(?:dolby[. -]?vision|dovi)\b|杜比[视視]界`, "Dolby Vision", "杜比视界高动态范围"},
	)
	releaseExtraSources = releaseLabels(
		[3]string{`\buhdbd(?:rip)?\b`, "BD", "超高清蓝光来源"},
		[3]string{`\bweb[-. ]?dl(?:2160|1080|720|480)[pi]\b`, "WEB-DL", "网络来源，标题标注为直接获取的版本"},
		[3]string{`\bweb[-. ]?rip(?:2160|1080|720|480)[pi]\b`, "WEBRip", "网络来源的转制版本"},
		[3]string{`\bcam(?:[ -]?rip)?\b|枪版|槍版`, "CAM", "影院录制来源"},
		[3]string{`\bhdrip\b`, "HDRip", "高清转制来源"},
		[3]string{`\b(?:tver|iqiyi|youku)\b`, "WEB", "网络来源"},
	)
)

func recordPatternMatches(text string, cat uint8, pattern *regexp.Regexp, record func(uint8, string)) {
	for _, word := range pattern.FindAllString(text, -1) {
		record(cat, word)
	}
}

func recordReleaseMetadataTags(title string, record func(uint8, string)) {
	text := Normalize(title)
	if strings.ContainsAny(text, "x×*") {
		scanReleaseResolutions(text, false, func(word string) { record(tagCatResolution, word) })
	}
	if hasNamedReleaseResolution(text) {
		recordPatternMatches(text, tagCatResolution, releaseNamedResolution, record)
	}
	if strings.Contains(text, "bd1") || strings.Contains(text, "bd2") || strings.Contains(text, "bd7") ||
		strings.Contains(text, "web1") || strings.Contains(text, "web2") || strings.Contains(text, "ai2") ||
		strings.Contains(text, "80i") || strings.Contains(text, "76i") {
		recordPatternMatches(text, tagCatResolution, releaseCompoundQuality, record)
	}
	if strings.Contains(text, "fps") {
		recordPatternMatches(text, tagCatMetadata, releaseFrameRate, record)
	}
	if strings.Contains(text, "sdr") {
		recordPatternMatches(text, tagCatHDR, releaseSDR, record)
	}
	if strings.Contains(text, "profile") || hasRelease10BitProfile(text) || strings.Contains(text, "tier") ||
		strings.Contains(text, "@") || strings.Contains(text, "level") ||
		strings.Contains(text, "级别") || strings.Contains(text, "級別") {
		for _, pattern := range []*regexp.Regexp{releaseVideoProfile, releaseVideoLevel, releaseVideoTier} {
			for _, word := range pattern.FindAllString(text, -1) {
				record(tagCatMetadata, strings.TrimSuffix(word, "@"))
			}
		}
	}
	if strings.Contains(text, "日繁") || strings.Contains(text, "双字") || strings.Contains(text, "雙字") ||
		strings.Contains(text, "德文") || strings.Contains(text, "日文") || strings.Contains(text, "英文") ||
		strings.Contains(text, "意大利文") || strings.Contains(text, "日字") ||
		strings.Contains(text, "无字") || strings.Contains(text, "無字") || strings.Contains(text, "无中") || strings.Contains(text, "無中") {
		recordPatternMatches(text, tagCatSubtitle, releaseExtraSubtitleTags, record)
	}
	if strings.Contains(text, "日繁") || strings.Contains(text, "中内") || strings.Contains(text, "中內") ||
		strings.Contains(text, "中外") {
		recordPatternMatches(text, tagCatSubtitle, releaseEastAsianSubtitle, record)
	}
	scanReleaseSubtitleCodecs(text, func(word, _ string) { record(tagCatMetadata, word) })
}

func scanReleaseSubtitleCodecs(text string, visit func(word, value string)) {
	if !strings.Contains(text, "pgs") && !strings.Contains(text, "srt") &&
		!strings.Contains(text, "ass") && !strings.Contains(text, "ssa") && !strings.Contains(text, "vobsub") {
		return
	}
	for _, span := range releaseSubtitleCodecWords.FindAllString(text, -1) {
		for _, label := range releaseSubtitleCodecs {
			if word := label.pattern.FindString(span); word != "" {
				visit(word, label.value)
			}
		}
	}
}

func enrichReleaseVersion(text string, version *ReleaseVersion) {
	enrichReleaseSubtitles(text, version)
	enrichReleasePicture(text, version)
	if version.Source == "" {
		version.Source, _ = singleReleaseLabel(text, releaseExtraSources)
	}
	if strings.Contains(text, "dts") {
		if strings.Contains(text, "dts-hd") || strings.Contains(text, "dts.hd") || strings.Contains(text, "dts hd") {
			version.Audio = strings.ReplaceAll(version.Audio, "DTS", "DTS-HD")
		}
	}
}

func enrichReleaseSubtitles(text string, version *ReleaseVersion) {
	hasSimplified := strings.Contains(text, "简") || strings.Contains(text, "簡")
	hasTraditional := strings.Contains(text, "繁")
	if (hasSimplified || hasTraditional) && strings.ContainsAny(text, "日英") {
		for _, match := range releaseCompactLanguages.FindAllStringSubmatchIndex(text, -1) {
			prev, _ := utf8.DecodeLastRuneInString(text[:match[0]])
			if isHanRune(prev) {
				continue
			}
			word := text[match[2]:match[3]]
			version.Language |= subtitleWordLanguage(word)
			if strings.Contains(word, "日") {
				version.Language |= SubtitleJapanese
			}
			if strings.Contains(word, "英") {
				version.Language |= SubtitleEnglish
			}
		}
	}
	if version.Language&(SubtitleSimplified|SubtitleTraditional) == 0 && (hasSimplified || hasTraditional) &&
		(strings.Contains(text, "内") || strings.Contains(text, "內") || strings.Contains(text, "外") ||
			strings.Contains(text, "字幕")) {
		for _, word := range releaseEastAsianSubtitle.FindAllString(text, -1) {
			version.Language |= subtitleWordLanguage(word) & (SubtitleSimplified | SubtitleTraditional)
		}
	}
	if strings.Contains(text, "字") || strings.Contains(text, "sub") ||
		strings.Contains(text, "德文") || strings.Contains(text, "日文") || strings.Contains(text, "英文") ||
		strings.Contains(text, "法文") || strings.Contains(text, "意大利文") || strings.Contains(text, "西班牙文") ||
		strings.Contains(text, "韩文") || strings.Contains(text, "韓文") || strings.Contains(text, "俄文") ||
		strings.Contains(text, "中文") || strings.Contains(text, "中日内") || strings.Contains(text, "中日外") {
		for _, word := range releaseSubtitleWords.FindAllString(text, -1) {
			version.Language |= subtitleWordLanguage(word)
		}
	}
	var codecs []string
	scanReleaseSubtitleCodecs(text, func(_, value string) { codecs = append(codecs, value) })
	slices.Sort(codecs)
	version.SubtitleCodec = strings.Join(slices.Compact(codecs), "/")
	version.NoSubtitles = (strings.Contains(text, "无") || strings.Contains(text, "無") || strings.Contains(text, "sub")) &&
		releaseWithoutSubtitles.MatchString(text)
	version.NoChineseSubtitles = version.NoSubtitles ||
		(strings.Contains(text, "无") || strings.Contains(text, "無")) && releaseNoChineseSubtitles.MatchString(text)
	if version.NoSubtitles {
		version.Ambiguous = version.Ambiguous || version.Subtitles != "" || version.SubtitleCodec != ""
		version.Language = SubtitleUnknown
	} else if version.NoChineseSubtitles {
		version.Language &^= SubtitleChinese | SubtitleSimplified | SubtitleTraditional
	} else if version.Language&(SubtitleSimplified|SubtitleTraditional) != 0 {
		version.Language &^= SubtitleChinese
	}
}

func subtitleWordLanguage(word string) SubtitleLanguage {
	var language SubtitleLanguage
	for _, pair := range [...]struct {
		markers string
		value   SubtitleLanguage
	}{
		{"简|簡", SubtitleSimplified}, {"繁", SubtitleTraditional},
		{"中文|中日|日中|中英|英中|中字", SubtitleChinese},
		{"日文|日字|中日|日中", SubtitleJapanese},
		{"英文|英字|中英|英中", SubtitleEnglish},
		{"德文|德字|ger|deu", SubtitleGerman}, {"法文|法字|fre|fra", SubtitleFrench},
		{"意大利文|意字|ita", SubtitleItalian}, {"西班牙文|西字|spa", SubtitleSpanish},
		{"韩文|韓文|韩字|韓字|kor", SubtitleKorean}, {"俄文|俄字|rus", SubtitleRussian},
	} {
		for marker := range strings.SplitSeq(pair.markers, "|") {
			if strings.Contains(word, marker) {
				language |= pair.value
				break
			}
		}
	}
	if hasASCIIWord(word, "jp") || hasASCIIWord(word, "jpn") {
		language |= SubtitleJapanese
	}
	if hasASCIIWord(word, "en") || hasASCIIWord(word, "eng") {
		language |= SubtitleEnglish
	}
	return language
}

func enrichReleasePicture(text string, version *ReleaseVersion) {
	if version.Height == 0 && (strings.Contains(text, "web") || strings.Contains(text, "rip") ||
		strings.Contains(text, "p6") || strings.Contains(text, "p5")) {
		for _, match := range releasePackedResolution.FindAllStringSubmatch(text, -1) {
			if height := knownResolutionHeight(match[1]); height != 0 {
				interlaced := strings.Contains(match[0], match[1]+"i")
				version.Ambiguous = version.Ambiguous || version.Height != 0 &&
					(version.Height != height || version.Interlaced != interlaced)
				version.Height, version.Interlaced = height, interlaced
			}
		}
	}
	if hasNamedReleaseResolution(text) {
		hasNumericHeight := version.Height != 0
		for _, word := range releaseNamedResolution.FindAllString(text, -1) {
			if height := namedReleaseHeight(word); height != 0 {
				if strings.HasPrefix(word, "uhdbd") && hasNumericHeight {
					continue
				}
				version.Ambiguous = version.Ambiguous || version.Height != 0 && version.Height != height
				if !hasNumericHeight {
					version.Height = max(version.Height, height)
				}
			}
		}
	}
	if strings.Contains(text, "fps") {
		version.FrameRate = firstReleaseCapture(text, releaseFrameRate)
		if whole, fraction, decimal := strings.Cut(version.FrameRate, "."); decimal {
			version.FrameRate = whole
			if fraction = strings.TrimRight(fraction, "0"); fraction != "" {
				version.FrameRate += "." + fraction
			}
		}
	}
	if strings.Contains(text, "profile") || hasRelease10BitProfile(text) || strings.Contains(text, "@") || strings.Contains(text, "level") {
		if word := releaseVideoProfile.FindString(text); word != "" {
			version.VideoProfile = normalizedVideoProfile(word)
			if version.VideoProfile == "Main 10" || version.VideoProfile == "High 10" {
				version.Ambiguous = version.Ambiguous || (version.BitDepth != 0 && version.BitDepth != 10)
				if version.BitDepth == 0 {
					version.BitDepth = 10
				}
			}
		}
	}
	if (version.Video != "" || version.VideoProfile != "") && (strings.Contains(text, "@l") || strings.Contains(text, "level") ||
		strings.Contains(text, "级") || strings.Contains(text, "級") || strings.Contains(text, " l")) {
		if level := firstReleaseCapture(text, releaseVideoLevel); len(level) == 1 || level == "1b" || len(level) == 3 && level[2] <= '3' {
			version.VideoLevel = strings.TrimSuffix(level, ".0")
		}
	}
	if strings.Contains(text, "tier") || strings.Contains(text, "@") {
		if word := releaseVideoTier.FindString(text); word != "" {
			if strings.Contains(word, "high") {
				version.VideoTier = "High tier"
			} else {
				version.VideoTier = "Main tier"
			}
		}
	}
	for _, label := range releaseDynamicRanges {
		if label.value == "HDR10" && strings.Contains(version.DynamicRange, "HDR10+") {
			continue
		}
		if label.matches(text) {
			version.DynamicRange = addReleaseValue(version.DynamicRange, label.value)
			version.HDR = true
		}
	}
	if strings.Contains(text, "sdr") && releaseSDR.MatchString(text) {
		version.DynamicRange = addReleaseValue(version.DynamicRange, "SDR")
		version.Ambiguous = version.Ambiguous || version.HDR
	}
}

func hasNamedReleaseResolution(text string) bool {
	return strings.Contains(text, "fhd") || strings.Contains(text, "qhd") || strings.Contains(text, "uhd") ||
		strings.Contains(text, "full") && strings.Contains(text, "hd") || strings.Contains(text, "高清") ||
		strings.Contains(text, "2k") || strings.Contains(text, "4k") || strings.Contains(text, "8k")
}

func hasRelease10BitProfile(text string) bool {
	return strings.Contains(text, "10") && (strings.Contains(text, "main") || strings.Contains(text, "hi"))
}

func namedReleaseHeight(word string) int {
	switch word {
	case "8k":
		return 4320
	case "qhd":
		return 1440
	case "fhd", "fullhd", "full hd", "full-hd", "全高清":
		return 1080
	case "2k":
		// Cinema 2K names a width and does not specify an exact height.
		return 0
	default:
		return 2160
	}
}

func normalizedVideoProfile(word string) string {
	switch {
	case strings.HasPrefix(word, "main") && strings.Contains(word, "10"):
		return "Main 10"
	case strings.HasPrefix(word, "main"):
		return "Main"
	case strings.HasPrefix(word, "constrained"):
		return "Constrained Baseline"
	case strings.HasPrefix(word, "baseline"):
		return "Baseline"
	case strings.Contains(word, "10"):
		return "High 10"
	default:
		return "High"
	}
}

func firstReleaseCapture(text string, pattern *regexp.Regexp) string {
	match := pattern.FindStringSubmatchIndex(text)
	if match == nil {
		return ""
	}
	return text[match[2]:match[3]]
}

func addReleaseValue(values, value string) string {
	if values == "" {
		return value
	}
	for old := range strings.SplitSeq(values, "/") {
		if old == value {
			return values
		}
	}
	return values + "/" + value
}

// Resolution formats the title's vertical resolution for display.
func (v ReleaseVersion) Resolution() string {
	if v.Height == 0 {
		return ""
	}
	suffix := "p"
	if v.Interlaced {
		suffix = "i"
	}
	return strconv.Itoa(v.Height) + suffix
}
