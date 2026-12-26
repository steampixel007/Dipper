package source

import (
	"bytes"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"testing"
)

func TestPublicAPICatalog(t *testing.T) {
	body := fixture(t, "catalog.json")
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/bangumi" || r.URL.Query().Get("year") != "2026" || r.URL.Query().Get("season") != "秋" {
			t.Errorf("wrong seasonal catalog: %s", r.URL)
		}
		w.Write(body)
	})
	rows, err := c.Catalog(t.Context(), 2026, "autumn")
	if err != nil || len(rows) != 99 {
		t.Fatalf("catalog: %d, %v", len(rows), err)
	}
	found := map[string]Anime{}
	for _, a := range rows {
		found[a.ID] = a
	}
	if a := found["4031"]; a.Title != "天是红河岸" || a.Day != "2" || !strings.HasPrefix(a.Cover, c.Origin()+"/images/") {
		t.Fatalf("TV metadata: %+v", a)
	}
	for _, id := range []string{"3975", "4122", "4121"} {
		if a := found[id]; a.ID == "" || a.Day != "" {
			t.Errorf("movie/OVA %s: %+v", id, a)
		}
	}
	body = fixture(t, "catalog-empty.json")
	if empty, err := c.Catalog(t.Context(), 2026, "秋"); err != nil || len(empty) != 0 {
		t.Fatalf("empty catalog: %v, %v", empty, err)
	}
}

func TestPublicAPIHistoryPagesAndRSS(t *testing.T) {
	pages := [][]byte{fixture(t, "history-page1.json"), fixture(t, "history-page2.json"), fixture(t, "history-page3.json")}
	rss := fixture(t, "rss-4063-370.xml")
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.URL.Path == "/RSS/Bangumi" && q.Get("bangumiId") == "4063" && q.Get("subgroupid") == "370" {
			w.Write(rss)
			return
		}
		page, _ := strconv.Atoi(q.Get("page"))
		if r.URL.Path != "/api/v1/bangumi/4063/episodes" || q.Get("subtitleGroupId") != "370" || page < 1 || page > len(pages) {
			http.NotFound(w, r)
			return
		}
		w.Write(pages[page-1])
	})
	rows, err := c.History(t.Context(), "4063", "370")
	if err != nil || len(rows) != 7 {
		t.Fatalf("full paged history: %d, %v", len(rows), err)
	}
	if r := rows[0]; r.ID != "07d91209d0710e5bf3c9ef92773aa624d59f5bf5" || !strings.HasPrefix(r.TorrentURL, c.Origin()+"/Download/") || !strings.HasPrefix(r.Magnet, "magnet:") || r.Size != 539492352 || r.Published != "2026-11-17T16:24:00" {
		t.Fatalf("episode: %+v", r)
	}
	feed, err := c.Feed(t.Context(), "4063", "370")
	if err != nil || len(feed) != 3 || feed[0].Published != "2026-10-20T14:19:00" || feed[0].Size != 512124512 {
		t.Fatalf("RSS: %d %v", len(feed), err)
	}
	for i, r := range feed {
		if r.ID != rows[i+4].ID || r.Magnet != "" || r.TorrentURL == "" {
			t.Fatalf("RSS and history disagree at %d", i)
		}
	}
}

func TestPublicAPIHistoryRejectsPartialResults(t *testing.T) {
	first := fixture(t, "history-page1.json")
	second := fixture(t, "history-page2.json")
	for name, body := range map[string][]byte{
		"truncated":         second[:len(second)/2],
		"repeated page":     first,
		"duplicate episode": bytes.Replace(first, []byte(`"page":1`), []byte(`"page":2`), 1),
		"wrong group":       bytes.Replace(second, []byte(`"subtitleGroupId":370`), []byte(`"subtitleGroupId":371`), 1),
		"wrong anime":       bytes.Replace(second, []byte(`"bangumiId":4063`), []byte(`"bangumiId":4064`), 1),
		"shifted total":     bytes.Replace(second, []byte(`"total":7`), []byte(`"total":8`), 1),
		"premature end":     bytes.Replace(second, []byte(`"hasMore":true`), []byte(`"hasMore":false`), 1),
		"bad magnet":        bytes.Replace(second, []byte("btih:"), []byte("btih:0"), 1),
		"bad torrent":       bytes.Replace(second, []byte(".torrent"), []byte(".bad"), 1),
		"missing items":     []byte(`{"total":0,"page":2,"pageSize":3,"hasMore":false}`),
		"http error":        nil,
	} {
		t.Run(name, func(t *testing.T) {
			c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Query().Get("page") {
				case "1":
					w.Write(first)
				case "2":
					if body == nil {
						w.WriteHeader(503)
					} else {
						w.Write(body)
					}
				case "3":
					w.Write(fixture(t, "history-page3.json"))
				default:
					http.NotFound(w, r)
				}
			})
			rows, err := c.History(t.Context(), "4063", "370")
			if rows != nil || !errors.Is(err, ErrIncompleteHistory) {
				t.Fatalf("accepted partial history: %d, %v", len(rows), err)
			}
		})
	}
}
