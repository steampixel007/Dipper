package core

import (
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestReleaseMetadataFromCorpus(t *testing.T) {
	both := SubtitleSimplified | SubtitleTraditional
	cases := []struct {
		name, marker string
		value        string
		read         func(ReleaseVersion) string
	}{
		{"dimensions", `(?i)\b1920x1080\b`, "1080p", ReleaseVersion.Resolution},
		{"cropped-dimensions", `(?i)\b1880x1080\b`, "1080p", ReleaseVersion.Resolution},
		{"both-chinese-scripts", `[\[/]简日繁(?:多语|(?i:mkv))`, "yes", func(v ReleaseVersion) string {
			if v.Language&both == both {
				return "yes"
			}
			return ""
		}},
		{"chinese-and-japanese", `中日双字`, "yes", func(v ReleaseVersion) string {
			if v.Language == SubtitleChinese|SubtitleJapanese {
				return "yes"
			}
			return ""
		}},
		{"japanese-soft-subtitles", `内封日字`, "yes", func(v ReleaseVersion) string {
			if v.Language == SubtitleJapanese && v.Subtitles == "内封" {
				return "yes"
			}
			return ""
		}},
		{"german-soft-subtitles", `德文内封`, "yes", func(v ReleaseVersion) string {
			if v.Language == SubtitleGerman && v.Subtitles == "内封" {
				return "yes"
			}
			return ""
		}},
		{"subtitle-codec", `(?i)[\[(]pgs[\])]`, "PGS", func(v ReleaseVersion) string { return v.SubtitleCodec }},
		{"hevc-profile", `(?i)\bmain10p\b`, "Main 10", func(v ReleaseVersion) string { return v.VideoProfile }},
		{"frame-rate", `(?i)50fps\b`, "50", func(v ReleaseVersion) string { return v.FrameRate }},
		{"sdr", `(?i)(?:\.|_)sdr\b`, "SDR", func(v ReleaseVersion) string { return v.DynamicRange }},
		{"high-definition-audio", `(?i)\bdts-hd\b`, "DTS-HD", func(v ReleaseVersion) string { return v.Audio }},
		{"hd-rip", `(?i)\bhdrip\b`, "HDRip", func(v ReleaseVersion) string { return v.Source }},
		{"uhd-bluray", `(?i)\buhdbdrip\b`, "BD", func(v ReleaseVersion) string { return v.Source }},
	}
	corpus := readReleaseCorpus(t)
	total, correct := 0, 0
	for _, test := range cases {
		pattern := regexp.MustCompile(test.marker)
		checked, matched := 0, 0
		for _, release := range corpus {
			if !pattern.MatchString(release.title) {
				continue
			}
			checked++
			if got := test.read(ParseReleaseVersion(release.title)); got == test.value {
				matched++
			} else if checked-matched <= 3 {
				t.Logf("%s: %q yielded %q, want %q", test.name, release.title, got, test.value)
			}
		}
		if checked == 0 {
			t.Fatalf("no corpus samples for %s", test.name)
		}
		if matched*100 < checked*99 {
			t.Errorf("%s: %d/%d, want at least 99%%", test.name, matched, checked)
		}
		t.Logf("%s: %d/%d", test.name, matched, checked)
		total += checked
		correct += matched
	}
	heights := regexp.MustCompile(`(?i)\b(?:bd|ai)?([0-9]{3,4})[pi]\b|\b[0-9]{3,4}\s*[x×*]\s*([0-9]{3,4})p?\b`)
	resolutionCorrect, resolutionTotal := 0, 0
	for _, release := range corpus {
		var declared int
		multiple := false
		for _, match := range heights.FindAllStringSubmatch(release.title, -1) {
			height, _ := strconv.Atoi(match[1] + match[2])
			multiple = multiple || declared != 0 && declared != height
			declared = height
		}
		if declared == 0 {
			continue
		}
		resolutionTotal++
		version := ParseReleaseVersion(release.title)
		if multiple && version.Ambiguous || !multiple && version.Height == declared {
			resolutionCorrect++
		} else if resolutionTotal-resolutionCorrect <= 3 {
			t.Logf("resolution: %q yielded %+v", release.title, version)
		}
	}
	t.Logf("explicit resolution: %d/%d", resolutionCorrect, resolutionTotal)
	if resolutionCorrect*100 < resolutionTotal*99 {
		t.Errorf("resolution extraction: %d/%d, want at least 99%%", resolutionCorrect, resolutionTotal)
	}
	t.Logf("explicit field assertions: %d/%d", correct, total)
	if correct*100 < total*99 {
		t.Errorf("explicit field extraction: %d/%d, want at least 99%%", correct, total)
	}
}

func TestReleaseMetadataUsesExplicitContext(t *testing.T) {
	cases := []struct {
		title string
		want  ReleaseVersion
	}{
		{"[组] 番剧 [1080i][AVC High@L4.1][简繁外挂 ASS]", ReleaseVersion{Height: 1080, Interlaced: true, Video: "AVC", VideoProfile: "High", VideoLevel: "4.1", Language: SubtitleSimplified | SubtitleTraditional, Subtitles: "外挂", SubtitleCodec: "ASS"}},
		{"[组] 番剧 [HEVC Main 10@L5.1 High Tier][2160p][HDR10+][Dolby Vision]", ReleaseVersion{Height: 2160, Video: "HEVC", VideoProfile: "Main 10", VideoLevel: "5.1", VideoTier: "High tier", BitDepth: 10, HDR: true, DynamicRange: "HDR10+/Dolby Vision"}},
		{"[组] 番剧 [HEVC Level 4.10][2026][4.5GB][日语音轨]", ReleaseVersion{Video: "HEVC"}},
		{"[组] 番剧 [4.1][1080p][2026][TC][CAM-RIP]", ReleaseVersion{Height: 1080, Source: "CAM"}},
		{"[组] 番剧 [英文字幕][无中文字幕]", ReleaseVersion{Language: SubtitleEnglish, NoChineseSubtitles: true}},
		{"[组] 番剧 [Sub JPN][Subs ENG][日语音轨]", ReleaseVersion{Language: SubtitleJapanese | SubtitleEnglish}},
		{"[组] 番剧 [MKV][简体字幕][1280×720]", ReleaseVersion{Height: 720, Language: SubtitleSimplified, Container: "MKV"}},
		{"[组] 番剧 [7680x4320][8K]", ReleaseVersion{Height: 4320}},
		{"[组] 番剧 [720p][4K]", ReleaseVersion{Height: 720, Ambiguous: true}},
		{"[组] 番剧 [1080i][1920x1080]", ReleaseVersion{Height: 1080, Interlaced: true}},
		{"[组] 番剧 [WEBRip1080i]", ReleaseVersion{Height: 1080, Interlaced: true, Source: "WEBRip"}},
		{"[组] 番剧 [HEVC Main Level 5]", ReleaseVersion{Video: "HEVC", VideoProfile: "Main", VideoLevel: "5"}},
		{"[组] 番剧 [WEBRip1080p][简中内封]", ReleaseVersion{Height: 1080, Language: SubtitleSimplified, Source: "WEBRip", Subtitles: "内封"}},
		{"[组] 番剧 [简中内封][繁中外挂]", ReleaseVersion{Language: SubtitleSimplified | SubtitleTraditional, Ambiguous: true}},
		{"[组] 番剧 [外挂][ASS/SSA/SRT]", ReleaseVersion{Subtitles: "外挂", SubtitleCodec: "ASS/SRT/SSA"}},
		{"[组] 番剧 [无字幕][1080p]", ReleaseVersion{Height: 1080, NoSubtitles: true, NoChineseSubtitles: true}},
		{"[组] Kick Ass [720p][日语配音]", ReleaseVersion{Height: 720}},
		{"[60FPS Fansubs] 番剧 [720p]", ReleaseVersion{Height: 720}},
	}
	for _, test := range cases {
		if got := ParseReleaseVersion(test.title); got != test.want {
			t.Errorf("%q: got %+v, want %+v", test.title, got, test.want)
		}
	}
}

func TestSavedReleaseVersionKeepsLegacyMatching(t *testing.T) {
	var saved Rule
	if err := json.Unmarshal([]byte(`{"Version":{"Height":1080,"Container":"MKV"}}`), &saved); err != nil {
		t.Fatal(err)
	}
	title := "[组] 番剧 - 01 [1080p][简日繁MKV]"
	version := ParseReleaseVersion(title)
	if !Match(title, saved).Matches || !MatchRelease(title, version, saved).Matches {
		t.Fatal("the existing rule lost this release after re-parsing")
	}
	current := NormalizeRule(Rule{Version: &version, VersionFormat: CurrentReleaseVersionFormat})
	if !Match(title, current).Matches || !MatchRelease(title, version, current).Matches {
		t.Fatal("the revised rule does not match the release it was created from")
	}
	if Match("[组] 番剧 - 02 [1080p][CHT][MKV]", current).Matches {
		t.Fatal("the revised rule also matched a traditional-only release")
	}
	legacy8K := Rule{Version: &ReleaseVersion{Height: 1080}}
	title = "[组] 番剧 - 01 [1080p][7680x4320]"
	if !Match(title, legacy8K).Matches || !MatchRelease(title, ParseReleaseVersion(title), legacy8K).Matches {
		t.Fatal("8K detection changed what the existing 1080p rule matched")
	}
}

func TestResolutionScanModeRequiresExplicitConflict(t *testing.T) {
	for _, markers := range []string{"[1920x1080][1080i]", "[1080i][1920x1080]", "[1920x1080][1440x1080i]"} {
		version := ParseReleaseVersion("[组] 番剧 " + markers)
		if version.Resolution() != "1080i" || version.Ambiguous {
			t.Errorf("%s yielded %+v, want unambiguous 1080i", markers, version)
		}
	}
	for _, markers := range []string{"[1920x1080p][1080i]", "[1080i][1920x1080][1080p]", "[1080i][720p]"} {
		if version := ParseReleaseVersion("[组] 番剧 " + markers); !version.Ambiguous {
			t.Errorf("%s yielded %+v, want conflicting resolutions", markers, version)
		}
	}
}

func TestReleaseVersionMatchesReorderedSubtitleCodecs(t *testing.T) {
	first := ParseReleaseVersion("[组] 番剧 - 01 [1080p][PGS][ASS]")
	nextTitle := "[组] 番剧 - 02 [1080p][ASS][PGS][PGS]"
	next := ParseReleaseVersion(nextTitle)
	if first.SubtitleCodec != "ASS/PGS" || next.SubtitleCodec != first.SubtitleCodec {
		t.Errorf("subtitle codecs changed across episodes: %q and %q, want ASS/PGS", first.SubtitleCodec, next.SubtitleCodec)
	}
	rule := Rule{Version: &first, VersionFormat: CurrentReleaseVersionFormat}
	if !Match(nextTitle, rule).Matches || !MatchRelease(nextTitle, next, rule).Matches {
		t.Error("reordered subtitle codecs did not match the selected version")
	}
}

func TestReleaseVersionMatchesEquivalentChineseSubtitleLabels(t *testing.T) {
	for _, test := range []struct {
		short, long string
		want        SubtitleLanguage
	}{
		{"简体字幕", "简体中文字幕", SubtitleSimplified},
		{"繁体字幕", "繁体中文字幕", SubtitleTraditional},
		{"简繁字幕", "简繁字幕][中文字幕", SubtitleSimplified | SubtitleTraditional},
		{"中文字幕", "中文字幕", SubtitleChinese},
	} {
		firstTitle := "[组] 番剧 - 01 [1080p][" + test.short + "][英文字幕]"
		nextTitle := "[组] 番剧 - 02 [1080p][" + test.long + "][英文字幕]"
		first, next := ParseReleaseVersion(firstTitle), ParseReleaseVersion(nextTitle)
		want := test.want | SubtitleEnglish
		if first.Language != want || next.Language != want {
			t.Errorf("%q and %q yielded %d and %d, want %d", test.short, test.long, first.Language, next.Language, want)
		}
		rule := Rule{Version: &first, VersionFormat: CurrentReleaseVersionFormat}
		if !Match(nextTitle, rule).Matches || !MatchRelease(nextTitle, next, rule).Matches {
			t.Errorf("version selected from %q did not match %q", test.short, test.long)
		}
	}
}

func TestReleaseVersionMatchesCompactSubtitleLanguages(t *testing.T) {
	for _, test := range []struct {
		compact, expanded string
		want              SubtitleLanguage
	}{
		{"[简日内嵌]", "[简体字幕][日文字幕][内嵌]", SubtitleSimplified | SubtitleJapanese},
		{"[简繁日外挂]", "[简繁字幕][日文字幕][外挂]", SubtitleSimplified | SubtitleTraditional | SubtitleJapanese},
		{"[繁日雙語]", "[繁體字幕][日文字幕]", SubtitleTraditional | SubtitleJapanese},
		{"[简日双语MP4]", "[简体字幕][日文字幕][MP4]", SubtitleSimplified | SubtitleJapanese},
		{"[简日繁多语MKV]", "[简繁字幕][日文字幕][MKV]", SubtitleSimplified | SubtitleTraditional | SubtitleJapanese},
		{"[简日MP4]", "[简体字幕][日文字幕][MP4]", SubtitleSimplified | SubtitleJapanese},
		{"[简繁英日字幕]", "[简繁字幕][英文字幕][日文字幕]", SubtitleSimplified | SubtitleTraditional | SubtitleEnglish | SubtitleJapanese},
		{"[繁简英日内封字幕]", "[简繁字幕][英文字幕][日文字幕][内封]", SubtitleSimplified | SubtitleTraditional | SubtitleEnglish | SubtitleJapanese},
		{"[简英内嵌]", "[简体字幕][英文字幕][内嵌]", SubtitleSimplified | SubtitleEnglish},
		{"[简日/繁英]", "[简繁字幕][日文字幕][英文字幕]", SubtitleSimplified | SubtitleTraditional | SubtitleJapanese | SubtitleEnglish},
		{"[简体字幕][日语音轨]", "[简体字幕]", SubtitleSimplified},
		{"[夏日简日物语][1080p]", "[假日][1080p]", SubtitleUnknown},
	} {
		firstTitle := "[组] 番剧 - 01 [720p]" + test.compact
		nextTitle := "[组] 番剧 - 02 [720p]" + test.expanded
		first, next := ParseReleaseVersion(firstTitle), ParseReleaseVersion(nextTitle)
		if first.Language != test.want || next.Language != test.want {
			t.Errorf("%q and %q yielded language flags %d and %d, want %d", test.compact, test.expanded, first.Language, next.Language, test.want)
		}
		rule := Rule{Version: &first, VersionFormat: CurrentReleaseVersionFormat}
		if !Match(nextTitle, rule).Matches || !MatchRelease(nextTitle, next, rule).Matches {
			t.Errorf("version selected from %q did not match %q", test.compact, test.expanded)
		}
	}
}

func TestReleaseVersionMatchesEquivalentFrameRates(t *testing.T) {
	for _, test := range []struct {
		first, next, want string
		matches           bool
	}{
		{"60fps", "60.000FPS", "60", true},
		{"59.940fps", "59.94FPS", "59.94", true},
		{"59.94fps", "60.000FPS", "60", false},
	} {
		first := ParseReleaseVersion("[Group] Anime - 01 [1080p][" + test.first + "]")
		nextTitle := "[Group] Anime - 02 [1080p][" + test.next + "]"
		next := ParseReleaseVersion(nextTitle)
		if next.FrameRate != test.want {
			t.Errorf("%q yielded frame rate %q, want %q", test.next, next.FrameRate, test.want)
		}
		rule := Rule{Version: &first, VersionFormat: CurrentReleaseVersionFormat}
		if got := Match(nextTitle, rule).Matches; got != test.matches {
			t.Errorf("Match for %q and %q = %t, want %t", test.first, test.next, got, test.matches)
		}
		if got := MatchRelease(nextTitle, next, rule).Matches; got != test.matches {
			t.Errorf("MatchRelease for %q and %q = %t, want %t", test.first, test.next, got, test.matches)
		}
	}
}

func TestReleaseVersionMatchesEquivalentCodecLevels(t *testing.T) {
	for _, test := range []struct {
		first, next, want string
		matches           bool
	}{
		{"HEVC Main@L4", "HEVC Main@L4.0", "4", true},
		{"HEVC Main@L4.0", "HEVC Main@L4.1", "4.1", false},
		{"AVC Baseline@L1.0", "AVC Baseline@L1b", "1b", false},
	} {
		first := ParseReleaseVersion("[Group] Anime - 01 [1080p][" + test.first + "]")
		nextTitle := "[Group] Anime - 02 [1080p][" + test.next + "]"
		next := ParseReleaseVersion(nextTitle)
		if next.VideoLevel != test.want {
			t.Errorf("%q yielded level %q, want %q", test.next, next.VideoLevel, test.want)
		}
		rule := Rule{Version: &first, VersionFormat: CurrentReleaseVersionFormat}
		if got := Match(nextTitle, rule).Matches; got != test.matches {
			t.Errorf("Match for %q and %q = %t, want %t", test.first, test.next, got, test.matches)
		}
		if got := MatchRelease(nextTitle, next, rule).Matches; got != test.matches {
			t.Errorf("MatchRelease for %q and %q = %t, want %t", test.first, test.next, got, test.matches)
		}
	}
}

func TestReleaseMetadataTagsStayLiteral(t *testing.T) {
	title := "[组] 番剧 [1920X1080][AVC High@L4.0][简日繁多语MKV][PGS][50.000FPS]"
	tags := ReleaseTags(title)
	for _, word := range []string{"1920x1080", "@l4.0", "简日繁多语", "pgs", "50.000fps"} {
		if !slices.Contains(tags, word) {
			t.Errorf("tags %v lack %q", tags, word)
		}
		if !strings.Contains(Normalize(title), word) || ReleaseWordMeaning(word) == "含义未识别" {
			t.Errorf("tag %q is not a recognized literal", word)
		}
	}
}
