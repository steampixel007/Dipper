package core

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/steampixel007/Dipper/internal/proxy"
)

var (
	base32NoPad    = base32.StdEncoding.WithPadding(base32.NoPadding)
	bencodeInfoKey = []byte("info")
)

func canonicalHash(s string) (string, error) {
	if len(s) == 40 {
		hasUpper := false
		valid := true
		for i := 0; i < 40; i++ {
			c := s[i]
			if (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') {
				continue
			}
			if c >= 'A' && c <= 'F' {
				hasUpper = true
				continue
			}
			valid = false
			break
		}
		if valid {
			if !hasUpper {
				return s, nil
			}
			var buf [40]byte
			for i := 0; i < 40; i++ {
				c := s[i]
				if c >= 'A' && c <= 'F' {
					c += 'a' - 'A'
				}
				buf[i] = c
			}
			return string(buf[:]), nil
		}
	}
	if len(s) == 32 {
		var upper [32]byte
		for i := 0; i < 32; i++ {
			c := s[i]
			if c >= 'a' && c <= 'z' {
				c -= 'a' - 'A'
			}
			upper[i] = c
		}
		var raw [20]byte
		n, err := base32NoPad.Decode(raw[:], upper[:])
		if err == nil && n == 20 {
			var out [40]byte
			hex.Encode(out[:], raw[:])
			return string(out[:]), nil
		}
	}
	return "", errors.New("invalid BT info hash")
}

func fastMagnetHash(raw string) (string, bool, error) {
	if len(raw) < len("magnet:?") {
		return "", false, nil
	}
	if !strings.EqualFold(raw[:8], "magnet:?") {
		return "", false, nil
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] < 0x20 || raw[i] == 0x7f {
			return "", false, nil
		}
	}
	query := raw[8:]
	if hashIdx := strings.IndexByte(query, '#'); hashIdx >= 0 {
		query = query[:hashIdx]
	}
	var hash string
	for len(query) > 0 {
		var part string
		if amp := strings.IndexByte(query, '&'); amp >= 0 {
			part = query[:amp]
			query = query[amp+1:]
		} else {
			part = query
			query = ""
		}
		if strings.IndexByte(part, ';') >= 0 {
			return "", false, nil
		}
		if !strings.HasPrefix(part, "xt=") {
			eq := strings.IndexByte(part, '=')
			if eq < 0 || strings.IndexByte(part[:eq], '%') >= 0 {
				return "", false, nil
			}
			continue
		}
		xt := part[3:]
		if strings.IndexByte(xt, '%') >= 0 || strings.IndexByte(xt, '+') >= 0 {
			return "", false, nil
		}
		if len(xt) >= len("urn:btih:") && strings.EqualFold(xt[:9], "urn:btih:") {
			h, err := canonicalHash(xt[9:])
			if err != nil {
				return "", true, err
			}
			if hash != "" && h != hash {
				return "", true, errors.New("magnet has conflicting info hashes")
			}
			hash = h
		}
	}
	if hash != "" {
		return hash, true, nil
	}
	return "", true, errors.New("magnet has no v1 BT info hash")
}

// ResourceHash returns the v1 info hash when the resource already provides one.
// A torrent with an opaque URL is resolved later, after its intent is committed.
func ResourceHash(r Resource) (string, error) {
	if r.Magnet != "" {
		if hash, handled, err := fastMagnetHash(r.Magnet); handled {
			return hash, err
		}
		u, err := url.Parse(r.Magnet)
		if err != nil {
			return "", err
		}
		if !strings.EqualFold(u.Scheme, "magnet") {
			return "", errors.New("invalid magnet scheme")
		}
		var hash string
		for _, xt := range u.Query()["xt"] {
			if len(xt) >= len("urn:btih:") && strings.EqualFold(xt[:9], "urn:btih:") {
				h, err := canonicalHash(xt[len("urn:btih:"):])
				if err != nil {
					return "", err
				}
				if hash != "" && h != hash {
					return "", errors.New("magnet has conflicting info hashes")
				}
				hash = h
			}
		}
		if hash != "" {
			return hash, nil
		}
		return "", errors.New("magnet has no v1 BT info hash")
	}
	return "", errors.New("resource requires torrent info hash resolution")
}

var torrentHTTPClient = newTorrentHTTPClient()

func newTorrentHTTPClient() *http.Client {
	return &http.Client{
		Timeout: 30 * time.Second,
		Transport: &http.Transport{
			Proxy:               proxy.Func,
			ForceAttemptHTTP2:   true,
			MaxIdleConns:        16,
			MaxIdleConnsPerHost: 4,
			IdleConnTimeout:     90 * time.Second,
		},
	}
}

func resolveHash(ctx context.Context, r Resource) (string, error) {
	return resolveHashWithClient(ctx, torrentHTTPClient, r)
}

func resolveHashWithClient(ctx context.Context, client *http.Client, r Resource) (string, error) {
	hash, _, err := resolveResourceWithClient(ctx, client, r)
	return hash, err
}

func resolveResourceWithClient(ctx context.Context, client *http.Client, r Resource) (string, []byte, error) {
	if hash, err := ResourceHash(r); err == nil {
		return hash, nil, nil
	}
	if r.TorrentURL == "" {
		return "", nil, errors.New("resource has neither a valid magnet nor a torrent URL")
	}
	if client == nil {
		client = torrentHTTPClient
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.TorrentURL, nil)
	if err != nil {
		return "", nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", nil, fmt.Errorf("torrent HTTP status %d", resp.StatusCode)
	}
	const maxTorrent = 8 << 20
	if resp.ContentLength > maxTorrent {
		return "", nil, errors.New("torrent exceeds 8 MiB")
	}
	var buf bytes.Buffer
	if resp.ContentLength > 0 {
		capHint := resp.ContentLength + 1
		if capHint > 2<<20 {
			capHint = 2 << 20
		}
		buf.Grow(int(capHint))
	}
	if _, err := buf.ReadFrom(io.LimitReader(resp.Body, maxTorrent+1)); err != nil {
		return "", nil, err
	}
	b := buf.Bytes()
	if len(b) > maxTorrent {
		return "", nil, errors.New("torrent exceeds 8 MiB")
	}
	hash, err := torrentHash(b)
	if err != nil {
		return "", nil, err
	}
	return hash, b, nil
}

func torrentHash(b []byte) (string, error) {
	if len(b) == 0 || b[0] != 'd' {
		return "", errors.New("invalid torrent dictionary")
	}
	p := 1
	var info []byte
	for p < len(b) && b[p] != 'e' {
		key, end, err := bencodeBytes(b, p)
		if err != nil {
			return "", err
		}
		p = end
		end, err = bencodeEnd(b, p, 0)
		if err != nil {
			return "", err
		}
		if bytes.Equal(key, bencodeInfoKey) {
			if info != nil || b[p] != 'd' {
				return "", errors.New("invalid torrent info dictionary")
			}
			info = b[p:end]
		}
		p = end
	}
	if p >= len(b) || p+1 != len(b) || len(info) == 0 {
		return "", errors.New("torrent has no valid info dictionary")
	}
	h := sha1.Sum(info)
	var out [40]byte
	hex.Encode(out[:], h[:])
	return string(out[:]), nil
}

func bencodeBytes(b []byte, p int) ([]byte, int, error) {
	if p >= len(b) || b[p] < '0' || b[p] > '9' {
		return nil, 0, errors.New("invalid bencode string")
	}
	n := 0
	for p < len(b) && b[p] >= '0' && b[p] <= '9' {
		d := int(b[p] - '0')
		if n > (math.MaxInt-d)/10 {
			return nil, 0, errors.New("bencode string out of bounds")
		}
		n = n*10 + d
		p++
	}
	if p >= len(b) || b[p] != ':' {
		return nil, 0, errors.New("invalid bencode string length")
	}
	if n < 0 || n > len(b)-p-1 {
		return nil, 0, errors.New("bencode string out of bounds")
	}
	return b[p+1 : p+1+n], p + 1 + n, nil
}

func validBencodeInt(raw []byte) bool {
	if len(raw) == 0 {
		return false
	}
	neg := false
	i := 0
	if raw[0] == '-' {
		neg = true
		i = 1
		if len(raw) == 1 {
			return false
		}
	} else if raw[0] == '+' {
		i = 1
		if len(raw) == 1 {
			return false
		}
	}
	var limit uint64 = math.MaxInt64
	if neg {
		limit = math.MaxInt64 + 1
	}
	var v uint64
	for ; i < len(raw); i++ {
		c := raw[i]
		if c < '0' || c > '9' {
			return false
		}
		d := uint64(c - '0')
		if v > (limit-d)/10 {
			return false
		}
		v = v*10 + d
	}
	return true
}

func bencodeEnd(b []byte, p, depth int) (int, error) {
	if p >= len(b) || depth > 100 {
		return 0, errors.New("invalid bencode nesting")
	}
	switch b[p] {
	case 'i':
		end := p + 1
		for end < len(b) && b[end] != 'e' {
			end++
		}
		if end >= len(b) {
			return 0, errors.New("unterminated bencode integer")
		}
		if !validBencodeInt(b[p+1 : end]) {
			return 0, errors.New("invalid bencode integer")
		}
		return end + 1, nil
	case 'l', 'd':
		dict := b[p] == 'd'
		p++
		for p < len(b) && b[p] != 'e' {
			if dict {
				_, end, err := bencodeBytes(b, p)
				if err != nil {
					return 0, err
				}
				p = end
			}
			end, err := bencodeEnd(b, p, depth+1)
			if err != nil {
				return 0, err
			}
			p = end
		}
		if p >= len(b) {
			return 0, errors.New("unterminated bencode collection")
		}
		return p + 1, nil
	default:
		_, end, err := bencodeBytes(b, p)
		return end, err
	}
}
