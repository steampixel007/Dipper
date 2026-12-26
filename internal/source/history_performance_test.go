package source

import (
	"encoding/json"
	"net/url"
	"os"
	"testing"
)

func historyParseFixture(t testing.TB) ([]apiEpisode, *url.URL) {
	t.Helper()
	body, err := os.ReadFile("testdata/history-4063-370.json")
	if err != nil {
		t.Fatal(err)
	}
	var page apiPage[apiEpisode]
	if err := json.Unmarshal(body, &page); err != nil {
		t.Fatal(err)
	}
	return page.Items, &url.URL{Scheme: "https", Host: "mikanani.me"}
}

func BenchmarkParseCapturedHistory(b *testing.B) {
	items, base := historyParseFixture(b)
	b.ReportAllocs()
	for b.Loop() {
		for _, e := range items {
			if _, err := e.resource(base, "4063", "370"); err != nil {
				b.Fatal(err)
			}
		}
	}
}

func TestParseCapturedHistoryAllocationBudget(t *testing.T) {
	body := fixture(t, "episodes-227.json")
	base := &url.URL{Scheme: "https", Host: "mikanani.me"}
	allocs := testing.AllocsPerRun(3, func() {
		var page apiPage[apiEpisode]
		if err := json.Unmarshal(body, &page); err != nil || len(page.Items) != 100 {
			t.Fatalf("page: %d, %v", len(page.Items), err)
		}
		for _, e := range page.Items {
			if _, err := e.resource(base, "227", e.SubtitleGroupID.String()); err != nil {
				t.Fatal(err)
			}
		}
	})
	if perRelease := allocs / 100; perRelease > 35 {
		t.Fatalf("history allocated %.1f times per release, want at most 35", perRelease)
	}
}
