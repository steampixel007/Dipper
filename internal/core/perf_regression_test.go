package core

import (
	"bytes"
	"fmt"
	"runtime"
	"strings"
	"testing"
)

func TestNormalizeZeroAllocOnCanonicalASCII(t *testing.T) {
	input := "subsplease 1080p hevc chs"
	if got := Normalize(input); got != input {
		t.Fatalf("Normalize(%q) = %q, want %q", input, got, input)
	}
	allocs := testing.AllocsPerRun(100, func() {
		if Normalize(input) != input {
			t.Fatal("unexpected mismatch")
		}
	})
	if allocs > 0 {
		t.Fatalf("Normalize allocated %.1f times on canonical ASCII input, want 0", allocs)
	}
}

func TestResourceHashZeroAllocOnLowercaseMagnet(t *testing.T) {
	const want = "0123456789abcdef0123456789abcdef01234567"
	res := Resource{Magnet: "magnet:?xt=urn:btih:" + want + "&dn=Episode+01&tr=udp%3A%2F%2Ftracker.example.com%3A1337"}
	got, err := ResourceHash(res)
	if err != nil || got != want {
		t.Fatalf("ResourceHash = %q, %v; want %q, nil", got, err, want)
	}
	allocs := testing.AllocsPerRun(100, func() {
		h, err := ResourceHash(res)
		if err != nil || h != want {
			t.Fatalf("ResourceHash = %q, %v", h, err)
		}
	})
	if allocs > 0 {
		t.Fatalf("ResourceHash allocated %.1f times on canonical lowercase magnet, want 0", allocs)
	}
}

func TestTorrentHashAvoidsCopyingLargePiecesPayload(t *testing.T) {
	pieces := bytes.Repeat([]byte{'a'}, 2<<20)
	var torrent bytes.Buffer
	torrent.WriteString("d8:announce19:http://example.test4:infod6:lengthi1024e4:name9:video.mkv12:piece lengthi16384e6:pieces")
	fmt.Fprintf(&torrent, "%d:", len(pieces))
	torrent.Write(pieces)
	torrent.WriteString("ee")
	raw := torrent.Bytes()

	hash, err := torrentHash(raw)
	if err != nil || len(hash) != 40 {
		t.Fatalf("torrentHash = %q, %v; want 40-char hex", hash, err)
	}

	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	for range 4 {
		h, err := torrentHash(raw)
		if err != nil || h != hash {
			t.Fatalf("torrentHash = %q, %v; want %q", h, err, hash)
		}
	}
	runtime.ReadMemStats(&after)
	allocatedPerCall := (after.TotalAlloc - before.TotalAlloc) / 4
	if allocatedPerCall > 16<<10 {
		t.Fatalf("torrentHash allocated %d bytes/call on a 2 MiB pieces payload, want <= 16 KiB", allocatedPerCall)
	}
}

func TestReleaseTagsAndVersionStayWithinAllocationBudget(t *testing.T) {
	title := "[LoliHouse] 葬送的芙莉莲 / Sousou no Frieren - 01 [WebRip 1080p HEVC-10bit AAC][简繁内封字幕][MKV]"
	if tags := ReleaseTags(title); len(tags) == 0 {
		t.Fatalf("ReleaseTags(%q) returned empty", title)
	}
	if v := ParseReleaseVersion(title); v.Height != 1080 || v.Video != "HEVC" || v.BitDepth != 10 {
		t.Fatalf("ParseReleaseVersion(%q) = %+v", title, v)
	}
	allocs := testing.AllocsPerRun(50, func() {
		_ = ReleaseTags(title)
		_ = ParseReleaseVersion(title)
	})
	if allocs > 20 {
		t.Fatalf("ReleaseTags + ParseReleaseVersion allocated %.1f times, want <= 20", allocs)
	}
}

func TestReleaseVersionStripsOnlyOnEAC3(t *testing.T) {
	if v := ParseReleaseVersion("[Group] Show - 01 [1080p HEVC AAC EAC3][CHS].mkv"); !strings.Contains(v.Audio, "EAC3") || !strings.Contains(v.Audio, "AAC") {
		t.Fatalf("expected both EAC3 and AAC in %+v", v)
	}
	if v := ParseReleaseVersion("[Group] Show - 01 [1080p HEVC EAC3][CHS].mkv"); v.Audio != "EAC3" {
		t.Fatalf("expected only EAC3 (not AC3) in %+v", v)
	}
}

func TestResourceHashFallsBackForPercentEncodedMagnetKey(t *testing.T) {
	const want = "0123456789abcdef0123456789abcdef01234567"
	for _, magnet := range []string{
		"magnet:?x%74=urn:btih:" + want,
		"magnet:?%78t=urn:btih:" + want + "&dn=Episode+01",
	} {
		got, err := ResourceHash(Resource{Magnet: magnet})
		if err != nil || got != want {
			t.Fatalf("ResourceHash(%q) = %q, %v; want %q, nil", magnet, got, err, want)
		}
	}
}

func TestParseEpisodeBacktracksBeforeDotResolution(t *testing.T) {
	cases := []struct {
		title string
		want  string
	}{
		{"Show EP01.1080p.mkv", "1"},
		{"Show Episode 01.720p.mkv", "1"},
		{"Show E12.2160p.HEVC.mkv", "12"},
		{"Show EP01.5.1080p.mkv", "1.5"},
		{"Show EP01.5", "1.5"},
		{"Show EP01.50.mkv", "1.5"},
	}
	for _, tc := range cases {
		if got := ParseEpisode(tc.title); got != tc.want {
			t.Fatalf("ParseEpisode(%q) = %q, want %q", tc.title, got, tc.want)
		}
	}
}
