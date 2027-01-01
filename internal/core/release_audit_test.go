package core

import (
	"bufio"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestExpandedReleaseCorpus(t *testing.T) {
	file, err := os.Open("testdata/mikan-release-audit.tsv")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()

	oldAnime, seen := map[string]bool{}, map[string]bool{}
	for _, row := range readReleaseCorpus(t) {
		oldAnime[row.anime], seen[row.title] = true, true
	}
	type fieldCheck struct {
		name   string
		via    func(string, ReleaseVersion) (present, correct bool)
		total  int
		passed int
	}
	simple := func(name, pattern, expected string, value func(ReleaseVersion) string) fieldCheck {
		marker := regexp.MustCompile(pattern)
		return fieldCheck{name: name, via: func(title string, v ReleaseVersion) (bool, bool) {
			return marker.MatchString(title), value(v) == expected
		}}
	}
	captured := func(name, pattern string, value func(ReleaseVersion) string) fieldCheck {
		marker := regexp.MustCompile(pattern)
		return fieldCheck{name: name, via: func(title string, v ReleaseVersion) (bool, bool) {
			match := marker.FindStringSubmatch(title)
			return match != nil, match != nil && value(v) == match[1]
		}}
	}
	heights := regexp.MustCompile(`\b(?:bd|ai|web(?:[-. ]?(?:dl|rip))?)?([0-9]{3,4})[pi]\b|\b[0-9]{3,4}\s*[x×*]\s*([0-9]{3,4})[pi]?\b`)
	subs := regexp.MustCompile(`\[(?:简体(?:中文|字幕)?|简中|简|chs|gb|sc|zh-cn|zh-hans|繁体(?:中文|字幕)?|繁中|繁|cht|big5|tc|zh-tw|zh-hant|简繁(?:双语|内封|外挂)?|简繁日(?:多语mkv)?)\]`)
	compactJapanese := regexp.MustCompile(`\[(?:简日双语(?:mp4)?|繁日双语(?:mp4)?|简日内嵌|繁日内嵌|简繁日内封(?:字幕)?|简繁日外挂|简繁日多语mkv)\]`)
	subtitleCodec := func(label string) func(ReleaseVersion) string {
		return func(v ReleaseVersion) string {
			if slices.Contains(strings.Split(v.SubtitleCodec, "/"), label) {
				return label
			}
			return v.SubtitleCodec
		}
	}
	checks := []fieldCheck{
		{name: "numeric resolution", via: func(title string, v ReleaseVersion) (bool, bool) {
			var declared int
			for _, match := range heights.FindAllStringSubmatch(title, -1) {
				height, _ := strconv.Atoi(match[1] + match[2])
				if declared != 0 && height != declared {
					return true, v.Ambiguous
				}
				declared = height
			}
			return declared != 0, v.Height == declared
		}},
		{name: "Chinese subtitle script", via: func(title string, v ReleaseVersion) (bool, bool) {
			var expected SubtitleLanguage
			for _, marker := range subs.FindAllString(title, -1) {
				switch marker {
				case "[chs]", "[gb]", "[sc]", "[zh-cn]", "[zh-hans]":
					expected |= SubtitleSimplified
				case "[cht]", "[big5]", "[tc]", "[zh-tw]", "[zh-hant]":
					expected |= SubtitleTraditional
				default:
					if strings.Contains(marker, "简") {
						expected |= SubtitleSimplified
					}
					if strings.Contains(marker, "繁") {
						expected |= SubtitleTraditional
					}
				}
			}
			return expected != SubtitleUnknown, v.Language&expected == expected
		}},
		{name: "Japanese in compact subtitle labels", via: func(title string, v ReleaseVersion) (bool, bool) {
			return compactJapanese.MatchString(title), v.Language&SubtitleJapanese != 0
		}},
		{name: "subtitle delivery", via: auditSubtitleDelivery},
		simple("PGS subtitles", `\bpgs\b`, "PGS", subtitleCodec("PGS")),
		simple("SRT subtitles", `\bsrt\b`, "SRT", subtitleCodec("SRT")),
		simple("ASS subtitles", `\[ass\]`, "ASS", subtitleCodec("ASS")),
		captured("codec level", `\b(?:high|main(?:\s*10)?)@l([1-7](?:\.[1-3]|b)?)(?:\.0)?\b(?:$|[^.])`, func(v ReleaseVersion) string { return v.VideoLevel }),
		captured("video frame rate", `\b([1-9][0-9](?:\.[0-9]+)?)\s*fps\b`, func(v ReleaseVersion) string { return v.FrameRate }),
		captured("video bit depth", `\b(8|10|12)[ -]?bits?\b`, func(v ReleaseVersion) string { return strconv.Itoa(v.BitDepth) }),
		simple("video HDR", `\bhdr\b`, "hdr", func(v ReleaseVersion) string {
			if v.HDR {
				return "hdr"
			}
			return ""
		}),
		simple("video HDR10+", `\bhdr10\+`, "HDR10+", func(v ReleaseVersion) string { return strings.Split(v.DynamicRange, "/")[0] }),
		simple("no subtitles", `\[(?:[^\[\]]*\+)?(?:无字幕|無字幕|no[ -]subs?)\]`, "none", func(v ReleaseVersion) string {
			if v.NoSubtitles {
				return "none"
			}
			return ""
		}),
	}

	scanner := bufio.NewScanner(file)
	const firstYear, lastYear = 2013, 2026
	type annualCoverage struct {
		anime             map[string]bool
		titles            int
		verified, correct int
	}
	var years [lastYear - firstYear + 1]annualCoverage
	quarters, anime, groups := map[string]bool{}, map[string]bool{}, map[string]bool{}
	titles := 0
	for scanner.Scan() {
		fields := strings.Split(scanner.Text(), "\t")
		if len(fields) != 4 || fields[0] == "" || fields[1] == "" || fields[2] == "" || fields[3] == "" {
			t.Fatalf("invalid audit row %d", titles+1)
		}
		quarter, animeID, group, title := fields[0], fields[1], fields[2], fields[3]
		yearText, season, _ := strings.Cut(quarter, "-")
		year, err := strconv.Atoi(yearText)
		if err != nil || year < firstYear || year > lastYear ||
			!slices.Contains([]string{"winter", "spring", "summer", "autumn"}, season) || year == firstYear && season != "autumn" {
			t.Fatalf("invalid catalog quarter on audit row %d: %q", titles+1, quarter)
		}
		if oldAnime[animeID] || seen[title] {
			t.Fatalf("audit row %d overlaps another sample: %q", titles+1, title)
		}
		seen[title], quarters[quarter], anime[animeID], groups[group] = true, true, true, true
		titles++
		annual := &years[year-firstYear]
		if annual.anime == nil {
			annual.anime = make(map[string]bool)
		}
		annual.anime[animeID] = true
		annual.titles++
		version := ParseReleaseVersion(title)
		text := auditTitle.Replace(strings.ToLower(title))
		for i := range checks {
			check := &checks[i]
			present, correct := check.via(text, version)
			if !present {
				continue
			}
			check.total++
			annual.verified++
			if correct {
				check.passed++
				annual.correct++
			} else if check.total-check.passed <= 4 {
				t.Logf("%s: %q yielded %+v", check.name, title, version)
			}
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	if want := (lastYear-firstYear)*4 + 1; len(quarters) != want {
		t.Errorf("audit sample has %d catalog quarters, want %d", len(quarters), want)
	}
	t.Logf("independent title sample: %d titles from %d anime, %d groups and %d quarters", titles, len(anime), len(groups), len(quarters))
	for offset, annual := range years {
		year := firstYear + offset
		if len(annual.anime) < 10 || annual.titles < 75 || annual.verified < 75 {
			t.Errorf("%d coverage fell below 10 anime, 75 titles or 75 explicit marker checks", year)
		}
		t.Logf("%d: %d anime, %d titles, %d/%d explicit marker checks", year, len(annual.anime), annual.titles, annual.correct, annual.verified)
	}
	for _, check := range checks {
		if check.total == 0 {
			t.Logf("%s: no matching titles", check.name)
			continue
		}
		if check.passed*100 < check.total*99 {
			t.Errorf("%s: %d/%d, want at least 99%%", check.name, check.passed, check.total)
		} else {
			t.Logf("%s: %d/%d", check.name, check.passed, check.total)
		}
	}
}

var auditTitle = strings.NewReplacer("【", "[", "】", "]", "_", " ", "簡", "简", "體", "体")

func auditSubtitleDelivery(title string, v ReleaseVersion) (present, correct bool) {
	var declared string
	for _, term := range [...]struct{ marker, value string }{
		{"内嵌", "内嵌"}, {"內嵌", "内嵌"}, {"硬字幕", "内嵌"},
		{"内封", "内封"}, {"內封", "内封"}, {"软字幕", "内封"}, {"軟字幕", "内封"},
		{"外挂", "外挂"}, {"外掛", "外挂"},
	} {
		if !strings.Contains(title, term.marker) {
			continue
		}
		if declared != "" && declared != term.value {
			return true, v.Ambiguous
		}
		declared = term.value
	}
	return declared != "", v.Subtitles == declared
}

func TestSearchedReleaseMetadata(t *testing.T) {
	file, err := os.Open("testdata/mikan-release-targeted.tsv")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	checked, matched := map[string]int{}, map[string]int{}
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		fields := strings.Split(scanner.Text(), "\t")
		if len(fields) != 4 || fields[3] == "" {
			t.Fatalf("invalid targeted sample: %q", scanner.Text())
		}
		term, title := fields[0], fields[3]
		version := ParseReleaseVersion(title)
		var passes bool
		switch term {
		case "PGS", "SRT":
			passes = slices.Contains(strings.Split(version.SubtitleCodec, "/"), term)
		case "HDR10", "HDR10+", "Dolby Vision":
			passes = slices.Contains(strings.Split(version.DynamicRange, "/"), term)
		case "60FPS":
			passes = version.FrameRate == "60"
		case "Main10":
			passes = version.VideoProfile == "Main 10" && version.BitDepth == 10
		case "Hi10P":
			passes = version.VideoProfile == "High 10" && version.BitDepth == 10
		case "1080i":
			passes = version.Resolution() == "1080i"
		case "DTS-HD":
			passes = slices.Contains(strings.Split(version.Audio, "+"), term)
		default:
			t.Fatalf("unknown search term %q", term)
		}
		checked[term]++
		if passes {
			matched[term]++
		} else {
			t.Errorf("%s: %q yielded %+v", term, title, version)
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	for _, term := range []string{"1080i", "PGS", "SRT", "HDR10", "HDR10+", "Dolby Vision", "60FPS", "Main10", "Hi10P", "DTS-HD"} {
		if checked[term] == 0 {
			t.Errorf("no targeted examples for %s", term)
		}
		t.Logf("%s: %d/%d", term, matched[term], checked[term])
	}
}
