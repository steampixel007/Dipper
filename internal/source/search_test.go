package source

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestSearchRealSample(t *testing.T) {
	body := fixture(t, "search-source.html")
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/Home/Search" || r.URL.Query().Get("searchstr") != "齐木楠雄" {
			t.Errorf("unexpected search URL: %s", r.URL)
		}
		_, _ = w.Write(body)
	})
	items, err := c.Search(t.Context(), "  齐木楠雄  ")
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		id, title string
	}{
		{"764", "齐木楠雄的灾难"},
		{"1499", "齐木楠雄的灾难 第二季"},
		{"2155", "齐木楠雄的灾难 再始动篇"},
		{"1876", "齐木楠雄的灾难 完结篇"},
	}
	if len(items) != len(want) {
		t.Fatalf("search returned %d entries, want %d: %+v", len(items), len(want), items)
	}
	for i, w := range want {
		got := items[i]
		if got.ID != w.id || got.Title != w.title || got.Day != "" {
			t.Fatalf("item[%d] = %+v, want id=%s title=%q day=\"\"", i, got, w.id, w.title)
		}
		if !strings.HasPrefix(got.Cover, c.base.String()+"/images/Bangumi/") {
			t.Fatalf("item[%d] cover = %q, want absolute image URL", i, got.Cover)
		}
	}
}

func TestSearchEmptyRealSample(t *testing.T) {
	body := fixture(t, "search-empty.html")
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/Home/Search" || r.URL.Query().Get("searchstr") != "zzznosuchanime99999" {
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

func TestSearchDeduplicatesAndAllowsEpisodesOnly(t *testing.T) {
	t.Run("dedup", func(t *testing.T) {
		body := `<div class="central-container"><ul class="an-ul">` +
			`<li><a href="/Home/Bangumi/764"><span data-src="/images/a.jpg"></span><div class="an-text">齐木楠雄的灾难</div></a></li>` +
			`<li><a href="/Home/Bangumi/764"><span data-src="/images/b.jpg"></span><div class="an-text">重复条目</div></a></li>` +
			`<li><a href="/Home/Bangumi/1499"><span data-src="/images/c.jpg"></span><div class="an-info-group"><div title="齐木楠雄的灾难 第二季"></div></div></a></li>` +
			`</ul></div>`
		c := testClient(t, func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, body) })
		items, err := c.Search(t.Context(), "齐木")
		if err != nil {
			t.Fatal(err)
		}
		if len(items) != 2 || items[0].Title != "齐木楠雄的灾难" || items[1].ID != "1499" || items[1].Title != "齐木楠雄的灾难 第二季" {
			t.Fatalf("unexpected deduped items: %+v", items)
		}
	})

	t.Run("episodes_only", func(t *testing.T) {
		body := `<div class="central-container"><div class="episode-table"><table><tbody></tbody></table></div></div>`
		c := testClient(t, func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, body) })
		items, err := c.Search(t.Context(), "only-episodes")
		if err != nil {
			t.Fatalf("episodes-only search failed: %v", err)
		}
		if len(items) != 0 {
			t.Fatalf("episodes-only search returned %+v, want empty", items)
		}
	})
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
		{
			name: "empty_central_container",
			body: `<div class="central-container"><p>changed layout</p></div>`,
			want: ErrStructure,
		},
		{
			name: "bad_bangumi_link",
			body: `<div class="central-container"><ul class="an-ul"><li><a href="/Home/Other/764"><span data-src="/images/a.jpg"></span><div class="an-text">标题</div></a></li></ul></div>`,
			want: ErrStructure,
		},
		{
			name: "missing_cover",
			body: `<div class="central-container"><ul class="an-ul"><li><a href="/Home/Bangumi/764"><div class="an-text">标题</div></a></li></ul></div>`,
			want: ErrStructure,
		},
		{
			name: "truncated_episode_table",
			body: `<div class="central-container"><ul class="an-ul"><li><a href="/Home/Bangumi/764"><span data-src="/images/a.jpg"></span><div class="an-text">标题</div></a></li></ul><div class="episode-table"><table><tbody><tr><td>cut off`,
			want: ErrStructure,
		},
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
