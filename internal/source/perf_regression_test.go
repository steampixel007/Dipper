package source

import (
	"bytes"
	"net/url"
	"testing"
)

func TestChallengeScannerZeroAlloc(t *testing.T) {
	clean := bytes.Repeat([]byte("<div><a href=\"/Home/Bangumi/227\">Normal Catalog Row</a></div>\n"), 2048)
	if challenge(clean) {
		t.Fatal("clean HTML unexpectedly matched challenge()")
	}
	allocs := testing.AllocsPerRun(50, func() {
		if challenge(clean) {
			t.Fatal("clean HTML unexpectedly matched challenge()")
		}
	})
	if allocs > 0 {
		t.Fatalf("challenge() allocated %.1f times on 128 KiB HTML, want 0", allocs)
	}

	mixedCase := []byte("<html><title>Just a Moment...</title><body>__CF_CHL_OPT</body></html>")
	if !challenge(mixedCase) {
		t.Fatal("mixed-case challenge page was not detected")
	}
}

func TestEpisodeMagnetMatchesFastPathWithTrackers(t *testing.T) {
	const hash = "0123456789abcdef0123456789abcdef01234567"
	magnet := "magnet:?xt=urn:btih:" + hash + "&tr=http%3A%2F%2Ft.nyaatracker.com%2Fannounce&tr=udp%3A%2F%2Ftracker.opentrackr.org%3A1337"
	if !episodeMagnetMatches(magnet, hash) {
		t.Fatal("episodeMagnetMatches rejected valid magnet with trackers")
	}
	allocs := testing.AllocsPerRun(100, func() {
		if !episodeMagnetMatches(magnet, hash) {
			t.Fatal("episodeMagnetMatches rejected valid magnet with trackers")
		}
	})
	if allocs > 0 {
		t.Fatalf("episodeMagnetMatches allocated %.1f times on canonical magnet with trackers, want 0", allocs)
	}
}

func TestParseCapturedHistoryTightAllocationBudget(t *testing.T) {
	table, base := historyParseFixture(t)
	allocs := testing.AllocsPerRun(3, func() {
		items, err := parseTable(table, base)
		if err != nil || len(items) != 1522 {
			t.Fatalf("parse history: %d releases, %v", len(items), err)
		}
	})
	if perRelease := allocs / 1522; perRelease > 3 {
		t.Fatalf("history parser allocated %.2f times per release, want <= 3", perRelease)
	}
}

func TestAbsoluteURLRootRelativeFastPath(t *testing.T) {
	base := &url.URL{Scheme: "https", Host: "mikanani.me"}
	const rel = "/Download/20260401/0123456789abcdef0123456789abcdef01234567.torrent"
	got, err := absoluteURL(base, rel)
	want := "https://mikanani.me" + rel
	if err != nil || got != want {
		t.Fatalf("absoluteURL = %q, %v; want %q, nil", got, err, want)
	}
	allocs := testing.AllocsPerRun(100, func() {
		u, err := absoluteURL(base, rel)
		if err != nil || u != want {
			t.Fatalf("unexpected mismatch: %q, %v", u, err)
		}
	})
	if allocs > 1 {
		t.Fatalf("absoluteURL allocated %.1f times on root-relative path, want <= 1", allocs)
	}
}
