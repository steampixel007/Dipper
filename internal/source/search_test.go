package source

import (
	"errors"
	"io"
	"net/http"
	"strconv"
	"testing"
)

func TestSearchRealSample(t *testing.T) {
	pages := [][]byte{fixture(t, "search-1.json"), fixture(t, "search-2.json"), fixture(t, "search-3.json")}
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/search" || r.URL.Query().Get("q") != "齐木楠雄" {
			t.Errorf("unexpected search URL: %s", r.URL)
		}
		page, _ := strconv.Atoi(r.URL.Query().Get("page"))
		if page < 1 || page > 3 {
			http.NotFound(w, r)
			return
		}
		w.Write(pages[page-1])
	})
	items, err := c.Search(t.Context(), "  齐木楠雄  ")
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		id, title string
	}{
		{"2155", "齐木楠雄的灾难 再始动篇"},
		{"1876", "齐木楠雄的灾难 完结篇"},
		{"1499", "齐木楠雄的灾难 第二季"},
		{"764", "齐木楠雄的灾难"},
	}
	if len(items) != len(want) {
		t.Fatalf("search returned %d entries, want %d: %+v", len(items), len(want), items)
	}
	for i, w := range want {
		got := items[i]
		if got.ID != w.id || got.Title != w.title || got.Day != "" {
			t.Fatalf("item[%d] = %+v, want id=%s title=%q day=\"\"", i, got, w.id, w.title)
		}
	}
}

func TestSearchEmptyRealSample(t *testing.T) {
	body := fixture(t, "search-empty.json")
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/search" || r.URL.Query().Get("q") != "zzznosuchanime99999" {
			t.Errorf("unexpected search URL: %s", r.URL)
		}
		_, _ = w.Write(body)
	})
	items, err := c.Search(t.Context(), "zzznosuchanime99999")
	if err != nil {
		t.Fatalf("empty search returned error: %v", err)
	}
	if len(items) != 0 {
		t.Fatalf("empty search returned %d items, want 0", len(items))
	}
}

func TestSearchEmptyQueryRejected(t *testing.T) {
	calls := 0
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		_, _ = io.WriteString(w, "unexpected")
	})
	if _, err := c.Search(t.Context(), "   \t\n "); err == nil {
		t.Fatal("expected error for blank query")
	}
	if calls != 0 {
		t.Fatalf("blank query sent %d HTTP requests, want 0", calls)
	}
}

func TestSearchRejectsMalformedAndChallengeResponses(t *testing.T) {
	cases := []struct {
		name string
		body string
		want error
	}{
		{
			name: "missing_container",
			body: `<html><body><div>unexpected page</div></body></html>`,
			want: ErrStructure,
		},
		{"missing identity", `{"items":[{}],"page":1,"pageSize":100,"total":1,"hasMore":false}`, ErrStructure},
		{"missing title", `{"items":[{"bangumiId":764}],"page":1,"pageSize":100,"total":1,"hasMore":false}`, ErrStructure},
		{"missing items", `{"page":1,"pageSize":100,"total":0,"hasMore":false}`, ErrStructure},
		{"truncated", `{"items":[`, ErrStructure},
		{
			name: "challenge_page",
			body: `<html><head><title>Just a moment...</title></head><body>Verify you are human</body></html>`,
			want: ErrChallenge,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := testClient(t, func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, tc.body) })
			_, err := c.Search(t.Context(), "test")
			if !errors.Is(err, tc.want) {
				t.Fatalf("Search err = %v, want %v", err, tc.want)
			}
		})
	}
}
