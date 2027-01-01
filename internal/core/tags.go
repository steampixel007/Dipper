package core

import (
	"slices"
	"strings"
	"unicode/utf8"
)

const (
	tagCatResolution = iota
	tagCatCodec
	tagCatContainer
	tagCatSource
	tagCatStreaming
	tagCatSubtitle
	tagCatStandaloneSubtitle
	tagCatCJKFlags
	tagCatAudio
	tagCatHDR
	tagCatFlags
	tagCatCollection
	tagCatMetadata
	tagCatCount
)

type tagHit struct {
	cat  uint8
	word string
}

func isASCIIWord(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_'
}

func asciiEqualLower(s, lower string) bool {
	if len(s) != len(lower) {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != lower[i] {
			return false
		}
	}
	return true
}

func isASCIIWordEnd(s string, pos int) bool {
	return pos >= len(s) || !isASCIIWord(s[pos])
}

func isHanRune(r rune) bool {
	return r >= 0x4e00 && r <= 0x9fff
}

// ReleaseTags pulls the technical labels out of a release title and returns
// them in a stable order. Each returned word is a normalized literal that the
// rule engine can match against the title, so recognized and unrecognized
// labels stay the same kind of input for the user.
func ReleaseTags(title string) []string {
	var stackHits [16]tagHit
	hits := stackHits[:0]
	var catMask uint16
	record := func(cat uint8, word string) {
		catMask |= 1 << cat
		hits = append(hits, tagHit{cat: cat, word: word})
	}

	n := len(title)
	hasNonASCII := false
	for i := 0; i < n; {
		c := title[i]
		if c >= 0x80 {
			hasNonASCII = true
			i++
			continue
		}
		if !isASCIIWord(c) {
			i++
			continue
		}
		end := i + 1
		for end < n && isASCIIWord(title[end]) {
			end++
		}
		word := title[i:end]
		next := end
		// Match ASCII word-bounded tags in one pass; multi-word compound tags
		// (h.264/h.265, web-dl/web-rip, b-global, at-x, hdr10+, dolby.?vision)
		// inspect the immediate separator and following word.
		switch len(word) {
		case 1:
			lc := word[0]
			if lc >= 'A' && lc <= 'Z' {
				lc += 'a' - 'A'
			}
			if lc == 'h' && end+4 <= n && title[end] == '.' && isASCIIWordEnd(title, end+4) {
				if title[end+1:end+4] == "265" {
					record(tagCatCodec, "h.265")
					next = end + 4
				} else if title[end+1:end+4] == "264" {
					record(tagCatCodec, "h.264")
					next = end + 4
				}
			} else if lc == 'b' && end+7 <= n && title[end] == '-' && asciiEqualLower(title[end+1:end+7], "global") && isASCIIWordEnd(title, end+7) {
				record(tagCatStreaming, "b-global")
				next = end + 7
			}
		case 2:
			switch {
			case asciiEqualLower(word, "4k"):
				record(tagCatResolution, "4k")
			case asciiEqualLower(word, "dv"):
				record(tagCatHDR, "dv")
			case asciiEqualLower(word, "gb"):
				record(tagCatFlags, "gb")
			case asciiEqualLower(word, "at") && end+2 <= n && title[end] == '-' && asciiEqualLower(title[end+1:end+2], "x") && isASCIIWordEnd(title, end+2):
				record(tagCatStreaming, "at-x")
				next = end + 2
			case (word[0] == 'v' || word[0] == 'V') && word[1] >= '0' && word[1] <= '9':
				if word[0] == 'v' {
					record(tagCatFlags, word)
				} else {
					record(tagCatFlags, "v"+word[1:])
				}
			}
		case 3:
			switch {
			case asciiEqualLower(word, "av1"):
				record(tagCatCodec, "av1")
			case asciiEqualLower(word, "avc"):
				record(tagCatCodec, "avc")
			case asciiEqualLower(word, "mkv"):
				record(tagCatContainer, "mkv")
			case asciiEqualLower(word, "mp4"):
				record(tagCatContainer, "mp4")
			case asciiEqualLower(word, "aac"):
				record(tagCatContainer, "aac")
			case asciiEqualLower(word, "ac3"):
				record(tagCatContainer, "ac3")
			case asciiEqualLower(word, "dts"):
				record(tagCatContainer, "dts")
			case asciiEqualLower(word, "web"):
				if end+3 <= n && title[end] == '-' && asciiEqualLower(title[end+1:end+3], "dl") && isASCIIWordEnd(title, end+3) {
					record(tagCatSource, "web-dl")
					next = end + 3
				} else if end+4 <= n && title[end] == '-' && asciiEqualLower(title[end+1:end+4], "rip") && isASCIIWordEnd(title, end+4) {
					record(tagCatSource, "web-rip")
					next = end + 4
				} else {
					record(tagCatSource, "web")
				}
			case asciiEqualLower(word, "atx"):
				record(tagCatStreaming, "atx")
			case asciiEqualLower(word, "hdr"):
				record(tagCatHDR, "hdr")
			case asciiEqualLower(word, "hlg"):
				record(tagCatHDR, "hlg")
			case asciiEqualLower(word, "chs"):
				record(tagCatFlags, "chs")
			case asciiEqualLower(word, "cht"):
				record(tagCatFlags, "cht")
			case (word[0] == 'v' || word[0] == 'V') && isAllDigits(word[1:]):
				if word[0] == 'v' {
					record(tagCatFlags, word)
				} else {
					record(tagCatFlags, "v"+word[1:])
				}
			}
		case 4:
			switch {
			case asciiEqualLower(word, "720p"):
				record(tagCatResolution, "720p")
			case asciiEqualLower(word, "480p"):
				record(tagCatResolution, "480p")
			case asciiEqualLower(word, "360p"):
				record(tagCatResolution, "360p")
			case asciiEqualLower(word, "hevc"):
				record(tagCatCodec, "hevc")
			case asciiEqualLower(word, "h265"):
				record(tagCatCodec, "h265")
			case asciiEqualLower(word, "x265"):
				record(tagCatCodec, "x265")
			case asciiEqualLower(word, "h264"):
				record(tagCatCodec, "h264")
			case asciiEqualLower(word, "x264"):
				record(tagCatCodec, "x264")
			case asciiEqualLower(word, "flac"):
				record(tagCatContainer, "flac")
			case asciiEqualLower(word, "eac3"):
				record(tagCatContainer, "eac3")
			case asciiEqualLower(word, "opus"):
				record(tagCatContainer, "opus")
			case asciiEqualLower(word, "hdtv"):
				record(tagCatSource, "hdtv")
			case asciiEqualLower(word, "baha"):
				record(tagCatStreaming, "baha")
			case asciiEqualLower(word, "8bit"):
				record(tagCatAudio, "8bit")
			case asciiEqualLower(word, "dovi"):
				record(tagCatHDR, "dovi")
			case asciiEqualLower(word, "big5"):
				record(tagCatFlags, "big5")
			case (word[0] == 'v' || word[0] == 'V') && isAllDigits(word[1:]):
				if word[0] == 'v' {
					record(tagCatFlags, word)
				} else {
					record(tagCatFlags, "v"+word[1:])
				}
			}
		case 5:
			switch {
			case asciiEqualLower(word, "2160p"):
				record(tagCatResolution, "2160p")
			case asciiEqualLower(word, "1440p"):
				record(tagCatResolution, "1440p")
			case asciiEqualLower(word, "1080p"):
				record(tagCatResolution, "1080p")
			case asciiEqualLower(word, "webdl"):
				record(tagCatSource, "webdl")
			case asciiEqualLower(word, "bdrip"):
				record(tagCatSource, "bdrip")
			case asciiEqualLower(word, "tvrip"):
				record(tagCatSource, "tvrip")
			case asciiEqualLower(word, "10bit"):
				record(tagCatAudio, "10bit")
			case asciiEqualLower(word, "hdr10"):
				if end < n && title[end] == '+' {
					record(tagCatHDR, "hdr10+")
					next = end + 1
				} else {
					record(tagCatHDR, "hdr10")
				}
			case asciiEqualLower(word, "dolby"):
				if end < n && title[end] != '\n' {
					r, rw := utf8.DecodeRuneInString(title[end:])
					if r != '\n' && end+rw+6 <= n && asciiEqualLower(title[end+rw:end+rw+6], "vision") && isASCIIWordEnd(title, end+rw+6) {
						if r == ' ' {
							record(tagCatHDR, "dolby vision")
						} else if r == '.' {
							record(tagCatHDR, "dolby.vision")
						} else if r == '-' {
							record(tagCatHDR, "dolby-vision")
						} else {
							record(tagCatHDR, Normalize(title[i:end+rw+6]))
						}
						next = end + rw + 6
					}
				}
			case (word[0] == 'v' || word[0] == 'V') && isAllDigits(word[1:]):
				if word[0] == 'v' {
					record(tagCatFlags, word)
				} else {
					record(tagCatFlags, "v"+word[1:])
				}
			}
		case 6:
			switch {
			case asciiEqualLower(word, "webrip"):
				record(tagCatSource, "webrip")
			case asciiEqualLower(word, "dvdrip"):
				record(tagCatSource, "dvdrip")
			case asciiEqualLower(word, "disney"):
				record(tagCatStreaming, "disney")
			case (word[0] == 'v' || word[0] == 'V') && isAllDigits(word[1:]):
				if word[0] == 'v' {
					record(tagCatFlags, word)
				} else {
					record(tagCatFlags, "v"+word[1:])
				}
			}
		case 7:
			switch {
			case asciiEqualLower(word, "bglobal"):
				record(tagCatStreaming, "bglobal")
			case asciiEqualLower(word, "bahamut"):
				record(tagCatStreaming, "bahamut")
			case asciiEqualLower(word, "netflix"):
				record(tagCatStreaming, "netflix")
			case (word[0] == 'v' || word[0] == 'V') && isAllDigits(word[1:]):
				if word[0] == 'v' {
					record(tagCatFlags, word)
				} else {
					record(tagCatFlags, "v"+word[1:])
				}
			}
		case 8:
			switch {
			case asciiEqualLower(word, "bilibili"):
				record(tagCatStreaming, "bilibili")
			case (word[0] == 'v' || word[0] == 'V') && isAllDigits(word[1:]):
				if word[0] == 'v' {
					record(tagCatFlags, word)
				} else {
					record(tagCatFlags, "v"+word[1:])
				}
			}
		case 11:
			switch {
			case asciiEqualLower(word, "crunchyroll"):
				record(tagCatStreaming, "crunchyroll")
			case asciiEqualLower(word, "dolbyvision"):
				record(tagCatHDR, "dolbyvision")
			case (word[0] == 'v' || word[0] == 'V') && isAllDigits(word[1:]):
				if word[0] == 'v' {
					record(tagCatFlags, word)
				} else {
					record(tagCatFlags, "v"+word[1:])
				}
			}
		case 12:
			if asciiEqualLower(word[:5], "dolby") && asciiEqualLower(word[6:], "vision") {
				record(tagCatHDR, Normalize(word))
			} else if (word[0] == 'v' || word[0] == 'V') && isAllDigits(word[1:]) {
				if word[0] == 'v' {
					record(tagCatFlags, word)
				} else {
					record(tagCatFlags, "v"+word[1:])
				}
			}
		default:
			if len(word) >= 2 && (word[0] == 'v' || word[0] == 'V') && isAllDigits(word[1:]) {
				if word[0] == 'v' {
					record(tagCatFlags, word)
				} else {
					record(tagCatFlags, "v"+word[1:])
				}
			}
		}
		i = next
	}

	if hasNonASCII {
		scanCJKSubtitleTags(title, record)
		scanCJKStandaloneSubtitles(title, record)
		scanCJKFlags(title, record)
		scanCJKCollections(title, record)
	}
	recordReleaseMetadataTags(title, record)

	if len(hits) == 0 {
		return nil
	}
	out := make([]string, 0, len(hits))
	for cat := uint8(0); cat < tagCatCount; cat++ {
		if catMask&(1<<cat) == 0 {
			continue
		}
		for _, h := range hits {
			if h.cat == cat && !slices.Contains(out, h.word) {
				out = append(out, h.word)
			}
		}
	}
	return out
}

func isAllDigits(s string) bool {
	if len(s) == 0 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// Prefix order matches the original subtitlePattern alternation.
var cjkSubtitlePrefixes = [...]string{
	"简繁日", "中日", "繁日", "简日", "简繁", "简体", "繁体",
	"简", "繁", "日", "英", "中",
}

func hasCJKSubtitleSuffix(s string) bool {
	if len(s) < 6 {
		return false
	}
	switch s[:6] {
	case "双语", "多语", "内嵌", "内封", "外挂", "字幕":
		return true
	}
	return false
}

func scanCJKSubtitleTags(title string, record func(uint8, string)) {
	for i := 0; i+9 <= len(title); {
		if title[i] < 0xe4 || title[i] > 0xe9 {
			i++
			continue
		}
		matched := 0
		for _, prefix := range cjkSubtitlePrefixes {
			pl := len(prefix)
			if i+pl+6 <= len(title) && title[i:i+pl] == prefix && hasCJKSubtitleSuffix(title[i+pl:]) {
				matched = pl + 6
				break
			}
		}
		if matched > 0 {
			record(tagCatSubtitle, title[i:i+matched])
			i += matched
			continue
		}
		_, rw := utf8.DecodeRuneInString(title[i:])
		i += rw
	}
}

func scanCJKStandaloneSubtitles(title string, record func(uint8, string)) {
	for i := 0; i+6 <= len(title); {
		if title[i] != 0xe7 { // Both '简' (0xE7 0xAE 0x80) and '繁' (0xE7 0xB9 0x81) start with 0xE7.
			i++
			continue
		}
		switch title[i : i+6] {
		case "简体", "繁体", "简中", "繁中", "简日", "繁日", "简繁":
			end := i + 6
			if end == len(title) {
				record(tagCatStandaloneSubtitle, title[i:end])
				return
			}
			r, rw := utf8.DecodeRuneInString(title[end:])
			if !isHanRune(r) {
				record(tagCatStandaloneSubtitle, title[i:end])
				i = end + rw
				continue
			}
		}
		_, rw := utf8.DecodeRuneInString(title[i:])
		i += rw
	}
}

// Go's \b matches an ASCII word boundary, so CJK flags standing on their own
// are bounded by start-of-string or a non-Han rune immediately preceding them.
func scanCJKFlags(title string, record func(uint8, string)) {
	for i := 0; i+6 <= len(title); {
		c := title[i]
		if c != 0xe5 { // '外' (0xE5 0xA4 0x96) and '内' (0xE5 0x86 0x85) both start with 0xE5.
			i++
			continue
		}
		switch title[i : i+6] {
		case "外挂", "内嵌", "内封":
			ok := i == 0
			if !ok {
				prev, _ := utf8.DecodeLastRuneInString(title[:i])
				ok = !isHanRune(prev)
			}
			if ok {
				record(tagCatCJKFlags, title[i:i+6])
				i += 6
				continue
			}
		}
		_, rw := utf8.DecodeRuneInString(title[i:])
		i += rw
	}
}

func scanCJKCollections(title string, record func(uint8, string)) {
	if !strings.Contains(title, "集") {
		return
	}
	for i := 0; i+6 <= len(title); {
		c := title[i]
		if c == 0xe5 { // '全' (0xE5 0x85 0xA8) and '合' (0xE5 0x90 0x88) both start with 0xE5.
			s := title[i : i+6]
			if s == "全集" || s == "合集" {
				record(tagCatCollection, s)
				i += 6
				continue
			}
		}
		i++
	}
}
