package source

import (
	"fmt"
	"math"
	"net/url"
	"strconv"
	"strings"
)

const maxDocumentBytes int64 = 64 << 20

var (
	seasonMap = map[string]string{
		"冬": "冬", "春": "春", "夏": "夏", "秋": "秋",
		"winter": "冬", "spring": "春", "summer": "夏", "autumn": "秋", "fall": "秋",
	}
	weekdayMap = map[string]string{
		"星期日": "0", "星期天": "0", "星期一": "1", "星期二": "2",
		"星期三": "3", "星期四": "4", "星期五": "5", "星期六": "6",
	}
)

func isNumericID(s string) bool {
	if len(s) == 0 || s[0] < '1' || s[0] > '9' {
		return false
	}
	for i := 1; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func isHashID(s string) bool {
	if len(s) != 40 {
		return false
	}
	for i := 0; i < 40; i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

func asciiLowerIfNeeded(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] >= 'A' && s[i] <= 'Z' {
			return strings.ToLower(s)
		}
	}
	return s
}

func clean(s string) string {
	n := len(s)
	if n == 0 {
		return ""
	}
	if s[0] != ' ' && s[n-1] != ' ' {
		alreadyClean := true
		prevSpace := false
		for i := 0; i < n; i++ {
			c := s[i]
			if c == ' ' {
				if prevSpace {
					alreadyClean = false
					break
				}
				prevSpace = true
				continue
			}
			prevSpace = false
			if c < ' ' || c == 0x7f {
				alreadyClean = false
				break
			}
			// Non-ASCII whitespace (U+0085, U+00A0, U+1680, U+2000-U+205F, U+3000)
			// always starts with 0xC2, 0xE1, 0xE2, or 0xE3 0x80 0x80.
			if c >= 0x80 {
				if c == 0xc2 || c == 0xe1 || c == 0xe2 || (c == 0xe3 && i+2 < n && s[i+1] == 0x80 && s[i+2] == 0x80) {
					alreadyClean = false
					break
				}
			}
		}
		if alreadyClean {
			return s
		}
	}
	return strings.Join(strings.Fields(s), " ")
}

func absoluteURL(base *url.URL, raw string) (string, error) {
	resolved, _, err := resolveHTTPURLPath(base, raw)
	return resolved, err
}

func isCleanRootRelativePath(raw string) bool {
	if len(raw) < 2 || raw[0] != '/' || raw[1] == '/' {
		return false
	}
	for i := 1; i < len(raw); i++ {
		c := raw[i]
		if c <= ' ' || c == 0x7f || c == '?' || c == '#' || c == '%' || c == '\\' {
			return false
		}
		if c == '.' && raw[i-1] == '/' && (i+1 == len(raw) || raw[i+1] == '/' || (raw[i+1] == '.' && (i+2 == len(raw) || raw[i+2] == '/'))) {
			return false
		}
	}
	return true
}

func resolveHTTPURLPath(base *url.URL, raw string) (string, string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", "", fmt.Errorf("%w: missing or invalid URL", ErrStructure)
	}
	if base != nil && (base.Scheme == "http" || base.Scheme == "https") && base.Host != "" && base.User == nil && isCleanRootRelativePath(trimmed) {
		return base.Scheme + "://" + base.Host + trimmed, trimmed, nil
	}
	ref, err := url.Parse(trimmed)
	if err != nil {
		return "", "", fmt.Errorf("%w: missing or invalid URL", ErrStructure)
	}
	u := base.ResolveReference(ref)
	if u == nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
		return "", "", fmt.Errorf("%w: mikan: expected an absolute HTTP(S) URL", ErrStructure)
	}
	return u.String(), u.Path, nil
}

func idFromURL(raw, prefix string) (string, error) {
	// Fast path for plain root-relative paths like /Home/Episode/<hash>.
	if len(raw) >= len(prefix) && raw[0] == '/' && strings.EqualFold(raw[:len(prefix)], prefix) {
		rest := raw[len(prefix):]
		cleanPath := true
		for i := 0; i < len(rest); i++ {
			c := rest[i]
			if c <= ' ' || c == 0x7f || c == '?' || c == '#' || c == '%' {
				cleanPath = false
				break
			}
		}
		if cleanPath {
			return strings.TrimSuffix(rest, "/"), nil
		}
	}
	u, err := url.Parse(raw)
	if err != nil || len(u.Path) < len(prefix) || !strings.EqualFold(u.Path[:len(prefix)], prefix) {
		return "", fmt.Errorf("%w: invalid %s link", ErrStructure, prefix)
	}
	return strings.TrimSuffix(u.Path[len(prefix):], "/"), nil
}

func episodeMagnetMatches(raw, id string) bool {
	if len(raw) >= len("magnet:?xt=urn:btih:")+len(id) &&
		strings.HasPrefix(raw, "magnet:?xt=urn:btih:") {
		rest := raw[len("magnet:?xt=urn:btih:"):]
		if strings.EqualFold(rest[:len(id)], id) {
			after := len(id)
			if after == len(rest) || rest[after] == '&' || rest[after] == '#' {
				valid := true
				for i := 0; i < len(raw); i++ {
					if raw[i] < 0x20 || raw[i] == 0x7f {
						valid = false
						break
					}
				}
				if valid {
					return true
				}
			}
		}
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "magnet" {
		return false
	}
	if rest, ok := strings.CutPrefix(u.RawQuery, "xt=urn:btih:"); ok {
		hash := rest
		if amp := strings.IndexByte(rest, '&'); amp >= 0 {
			hash = rest[:amp]
		}
		if strings.EqualFold(hash, id) {
			return true
		}
	}
	return strings.EqualFold(u.Query().Get("xt"), "urn:btih:"+id)
}

func episodeTorrentURL(base *url.URL, raw, id string) (string, error) {
	resolved, path, err := resolveHTTPURLPath(base, raw)
	if err != nil {
		return "", err
	}
	const ext = ".torrent"
	need := 1 + len(id) + len(ext)
	if len(path) < need ||
		path[len(path)-need] != '/' ||
		!strings.EqualFold(path[len(path)-need+1:len(path)-len(ext)], id) ||
		!strings.EqualFold(path[len(path)-len(ext):], ext) {
		return resolved, fmt.Errorf("%w: mismatched torrent path", ErrStructure)
	}
	return resolved, nil
}

func parseSize(text string) (int64, error) {
	// Older releases may omit their size.
	if text == "" {
		return 0, nil
	}
	n := len(text)
	i := 0
	// Parse integer part with optional valid 3-digit comma grouping.
	digitsStart := i
	for i < n && text[i] >= '0' && text[i] <= '9' {
		i++
	}
	firstGroupLen := i - digitsStart
	if firstGroupLen == 0 {
		return 0, fmt.Errorf("invalid source size %q", text)
	}
	hasComma := false
	if i < n && text[i] == ',' {
		if firstGroupLen > 3 {
			return 0, fmt.Errorf("invalid source size %q", text)
		}
		hasComma = true
		for i < n && text[i] == ',' {
			i++
			gStart := i
			for i < n && text[i] >= '0' && text[i] <= '9' {
				i++
			}
			if i-gStart != 3 {
				return 0, fmt.Errorf("invalid source size %q", text)
			}
		}
	}
	// Optional fractional part.
	if i < n && text[i] == '.' {
		i++
		fStart := i
		for i < n && text[i] >= '0' && text[i] <= '9' {
			i++
		}
		if i == fStart {
			return 0, fmt.Errorf("invalid source size %q", text)
		}
	}
	numEnd := i
	// Skip optional whitespace before unit.
	for i < n && (text[i] == ' ' || text[i] == '\t' || text[i] == '\n' || text[i] == '\r' || text[i] == '\f') {
		i++
	}
	unit := text[i:]
	var mult float64
	switch len(unit) {
	case 1:
		if unit[0] == 'B' || unit[0] == 'b' {
			mult = 1
		}
	case 2:
		if unit[1] == 'B' || unit[1] == 'b' {
			switch unit[0] | 0x20 {
			case 'k':
				mult = 1024
			case 'm':
				mult = 1024 * 1024
			case 'g':
				mult = 1024 * 1024 * 1024
			case 't':
				mult = 1024 * 1024 * 1024 * 1024
			}
		}
	case 3:
		if (unit[1] == 'I' || unit[1] == 'i') && (unit[2] == 'B' || unit[2] == 'b') {
			switch unit[0] | 0x20 {
			case 'k':
				mult = 1024
			case 'm':
				mult = 1024 * 1024
			case 'g':
				mult = 1024 * 1024 * 1024
			case 't':
				mult = 1024 * 1024 * 1024 * 1024
			}
		}
	}
	if mult == 0 {
		return 0, fmt.Errorf("invalid source size %q", text)
	}
	numStr := text[:numEnd]
	if hasComma {
		var buf [64]byte
		if len(numStr) <= len(buf) {
			out := buf[:0]
			for j := 0; j < len(numStr); j++ {
				if numStr[j] != ',' {
					out = append(out, numStr[j])
				}
			}
			numStr = string(out)
		} else {
			numStr = strings.ReplaceAll(numStr, ",", "")
		}
	}
	v, err := strconv.ParseFloat(numStr, 64)
	if err != nil {
		return 0, err
	}
	v *= mult
	if math.IsInf(v, 0) || v >= math.MaxInt64 {
		return 0, fmt.Errorf("source size overflow")
	}
	return int64(math.Round(v)), nil
}
