package source

import (
	"bytes"
	"net/url"
	"os"
	"testing"

	"github.com/PuerkitoBio/goquery"
)

func historyParseFixture(t testing.TB) (*goquery.Selection, *url.URL) {
	t.Helper()
	body, err := os.ReadFile("testdata/probe-b227-g161-take1523.html")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	return doc.Find(".episode-table"), &url.URL{Scheme: "https", Host: "mikanani.me"}
}

func BenchmarkParseCapturedHistory(b *testing.B) {
	table, base := historyParseFixture(b)
	b.ReportAllocs()
	for b.Loop() {
		items, err := parseTable(table, base)
		if err != nil || len(items) != 1522 {
			b.Fatalf("parse history: %d releases, %v", len(items), err)
		}
	}
}

func TestParseCapturedHistoryAllocationBudget(t *testing.T) {
	table, base := historyParseFixture(t)
	allocs := testing.AllocsPerRun(3, func() {
		items, err := parseTable(table, base)
		if err != nil || len(items) != 1522 {
			t.Fatalf("parse history: %d releases, %v", len(items), err)
		}
	})
	if perRelease := allocs / 1522; perRelease > 58 {
		t.Fatalf("history parser allocated %.1f times per release, want at most 58", perRelease)
	}
}
