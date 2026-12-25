package source

import (
	"bytes"
	"encoding/binary"
	"errors"
	"net/http"
	"testing"

	"golang.org/x/image/webp"
)

// appendWebPChunk appends a valid RIFF metadata chunk to a captured WebP
// fixture and updates the RIFF container length so the image remains decodable.
func appendWebPChunk(t *testing.T, src []byte, fourCC string, payload []byte) []byte {
	t.Helper()
	if len(src) < 12 || string(src[:4]) != "RIFF" || string(src[8:12]) != "WEBP" {
		t.Fatal("fixture is not a RIFF/WEBP image")
	}
	out := append([]byte(nil), src...)
	if len(out)%2 == 1 {
		out = append(out, 0)
	}
	out = append(out, []byte(fourCC)...)
	var chunkSize [4]byte
	binary.LittleEndian.PutUint32(chunkSize[:], uint32(len(payload)))
	out = append(out, chunkSize[:]...)
	out = append(out, payload...)
	if len(payload)%2 == 1 {
		out = append(out, 0)
	}
	binary.LittleEndian.PutUint32(out[4:8], uint32(len(out)-8))
	return out
}

func TestCoverSkipsChallengeScanForValidImage(t *testing.T) {
	// Use a real captured Mikan WebP poster with challenge-marker text stored
	// in a valid RIFF metadata chunk, and confirm it decodes as a real image.
	posterWithMarker := appendWebPChunk(t, fixture(t, "poster-original.webp"), "XMP ", []byte("<title>Just a moment</title> cf-chl-token"))
	if _, err := webp.Decode(bytes.NewReader(posterWithMarker)); err != nil {
		t.Fatalf("captured poster fixture with metadata chunk is not decodable: %v", err)
	}

	// Derive a challenge HTML response from a captured Mikan HTML page.
	capturedPage := fixture(t, "bangumi-4063.html")
	titleStart := bytes.Index(capturedPage, []byte("<title>"))
	titleEnd := bytes.Index(capturedPage, []byte("</title>"))
	if titleStart < 0 || titleEnd < titleStart {
		t.Fatal("captured bangumi-4063.html fixture is missing <title>")
	}
	challengeHTML := append([]byte(nil), capturedPage[:titleStart]...)
	challengeHTML = append(challengeHTML, []byte("<title>Just a moment...</title>")...)
	challengeHTML = append(challengeHTML, capturedPage[titleEnd+len("</title>"):]...)

	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/poster.webp":
			w.Header().Set("Content-Type", "image/webp")
			_, _ = w.Write(posterWithMarker)
		case "/challenge-html":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write(challengeHTML)
		case "/challenge-spoofed":
			// Even if a WAF sends a misleading image Content-Type header, body
			// sniffing must still detect HTML and run the challenge check.
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write(challengeHTML)
		default:
			http.NotFound(w, r)
		}
	})

	got, err := c.Cover(t.Context(), c.base.String()+"/poster.webp")
	if err != nil {
		t.Fatalf("valid image cover rejected: %v", err)
	}
	if !bytes.Equal(got, posterWithMarker) {
		t.Fatalf("cover bytes mismatch: got %d bytes, want %d", len(got), len(posterWithMarker))
	}
	if _, err := webp.Decode(bytes.NewReader(got)); err != nil {
		t.Fatalf("returned cover failed WebP decode: %v", err)
	}

	for _, path := range []string{"/challenge-html", "/challenge-spoofed"} {
		c.currentRate().retryUntil = c.currentRate().retryUntil.Add(-timeReset)
		c.currentRate().coverRefill = c.currentRate().coverRefill.Add(-timeReset)
		_, err := c.Cover(t.Context(), c.base.String()+path)
		if !errors.Is(err, ErrChallenge) {
			t.Fatalf("%s: err = %v, want ErrChallenge", path, err)
		}
	}
}

const timeReset = 10 * 60 * 1e9

func TestHasClosingTableTagZeroAllocAndCaseInsensitive(t *testing.T) {
	for _, tc := range []struct {
		name string
		body []byte
		want bool
	}{
		{name: "empty", body: nil, want: false},
		{name: "short", body: []byte("</tabl>"), want: false},
		{name: "lowercase", body: []byte("<table><tr></tr></table>"), want: true},
		{name: "uppercase", body: []byte("<TABLE><TR></TR></TABLE>"), want: true},
		{name: "mixed", body: []byte("<div></TaBlE><footer>ok</footer></div>"), want: true},
		{name: "unterminated", body: []byte(`<div class="episode-table"><table><tbody><tr><td>ep</td></tr>`), want: false},
		{name: "real history fixture", body: fixture(t, "probe-b227-g161-take1523.html"), want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := hasClosingTableTag(tc.body); got != tc.want {
				t.Fatalf("hasClosingTableTag = %v, want %v", got, tc.want)
			}
		})
	}

	large := make([]byte, 512<<10)
	for i := range large {
		large[i] = 'a'
	}
	copy(large[len(large)-32:], "</TABLE>")
	allocs := testing.AllocsPerRun(50, func() {
		if !hasClosingTableTag(large) {
			t.Fatal("expected closing table tag")
		}
	})
	if allocs != 0 {
		t.Fatalf("hasClosingTableTag allocated %.1f times per call, want 0", allocs)
	}

	// Verify document() accepts uppercase </TABLE> and rejects truncated tables.
	upperHistory := bytes.ReplaceAll(fixture(t, "probe-b4063-g370-take65.html"), []byte("</table>"), []byte("</TABLE>"))
	truncatedHistory := bytes.ReplaceAll(fixture(t, "probe-b4063-g370-take65.html"), []byte("</table>"), nil)
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("bangumiId") == "4063" {
			_, _ = w.Write(upperHistory)
			return
		}
		_, _ = w.Write(truncatedHistory)
	})
	items, err := c.History(t.Context(), "4063", "370")
	if err != nil || len(items) != 3 {
		t.Fatalf("uppercase closing table failed: items=%d err=%v", len(items), err)
	}
	if _, err := c.History(t.Context(), "4064", "370"); !errors.Is(err, ErrStructure) {
		t.Fatalf("truncated history err = %v, want ErrStructure", err)
	}
}

func BenchmarkHasClosingTableTag(b *testing.B) {
	body := make([]byte, 2<<20)
	for i := range body {
		body[i] = 'x'
	}
	copy(body[len(body)-64:], "</table>")
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if !hasClosingTableTag(body) {
			b.Fatal("expected match")
		}
	}
}

func BenchmarkCoverIsImageBody(b *testing.B) {
	body := make([]byte, 2<<20)
	copy(body, "\x89PNG\r\n\x1a\n")
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if !isImageBody(body) {
			b.Fatal("expected image")
		}
	}
}
