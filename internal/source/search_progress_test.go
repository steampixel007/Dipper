package source

import (
	"bytes"
	"errors"
	"net/http"
	"reflect"
	"sync/atomic"
	"testing"
)

func TestSearchProgressPublishesValidatedPrefixButRejectsLaterFailure(t *testing.T) {
	first := fixture(t, "search-1.json")
	second := fixture(t, "search-2.json")
	third := fixture(t, "search-3.json")

	cases := []struct {
		name  string
		page1 []byte
		page2 []byte
		ok    bool
		snaps int
	}{
		{name: "complete", page1: first, page2: second, ok: true, snaps: 3},
		{name: "truncated_page2", page1: first, page2: second[:len(second)/2], ok: false, snaps: 1},
		{name: "snapshot_version_changed", page1: first, page2: bytes.Replace(second, []byte(`"cacheKeyVersion":"`), []byte(`"cacheKeyVersion":"stale-`), 1), ok: false, snaps: 1},
		{name: "malformed_page1", page1: first[:len(first)/2], page2: second, ok: false, snaps: 0},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var snapshots [][]Anime
			c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Query().Get("page") {
				case "1":
					_, _ = w.Write(tc.page1)
				case "2":
					_, _ = w.Write(tc.page2)
				case "3":
					_, _ = w.Write(third)
				default:
					http.NotFound(w, r)
				}
			})
			rows, err := c.SearchProgress(t.Context(), "Saiki", func(prefix []Anime) {
				cloned := append([]Anime(nil), prefix...)
				if len(prefix) > 0 {
					prefix[0].Title = "mutated-by-caller"
				}
				snapshots = append(snapshots, cloned)
			})
			if len(snapshots) != tc.snaps {
				t.Fatalf("snapshots = %d, want %d", len(snapshots), tc.snaps)
			}
			if tc.snaps > 0 && (len(snapshots[0]) == 0 || snapshots[0][0].Title == "mutated-by-caller") {
				t.Fatalf("first valid page was missing or shared backing slice: %+v", snapshots)
			}
			if !tc.ok {
				if rows != nil || !errors.Is(err, ErrStructure) {
					t.Fatalf("failed search committed partial rows: rows=%v err=%v", rows, err)
				}
				return
			}
			if err != nil || len(rows) != 4 || rows[0].Title == "mutated-by-caller" {
				t.Fatalf("complete search = %+v, err=%v", rows, err)
			}
		})
	}
}

func TestDetailWithMetadataReusesValidatedMetadataWithoutMutatingCaller(t *testing.T) {
	metaBody := fixture(t, "bangumi-764.json")
	episodesBody := fixture(t, "episodes-764.json")
	var metaCalls, episodeCalls atomic.Int32
	c := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/bangumi/764":
			metaCalls.Add(1)
			_, _ = w.Write(metaBody)
		case "/api/v1/bangumi/764/episodes":
			episodeCalls.Add(1)
			_, _ = w.Write(episodesBody)
		default:
			http.NotFound(w, r)
		}
	})

	meta, err := c.Metadata(t.Context(), "764")
	if err != nil {
		t.Fatalf("Metadata: %v", err)
	}
	if metaCalls.Load() != 1 || episodeCalls.Load() != 0 {
		t.Fatalf("Metadata calls: meta=%d episodes=%d", metaCalls.Load(), episodeCalls.Load())
	}
	origGroups := append([]Group(nil), meta.Groups...)

	got1, err := c.DetailWithMetadata(t.Context(), meta)
	if err != nil {
		t.Fatalf("DetailWithMetadata first call: %v", err)
	}
	if !reflect.DeepEqual(meta.Groups, origGroups) {
		t.Fatalf("DetailWithMetadata mutated caller metadata.Groups: got %+v, want %+v", meta.Groups, origGroups)
	}
	got2, err := c.DetailWithMetadata(t.Context(), meta)
	if err != nil {
		t.Fatalf("DetailWithMetadata second call: %v", err)
	}
	if metaCalls.Load() != 1 || episodeCalls.Load() != 2 {
		t.Fatalf("DetailWithMetadata issued unexpected metadata request: meta=%d episodes=%d", metaCalls.Load(), episodeCalls.Load())
	}

	want, err := c.Detail(t.Context(), "764")
	if err != nil {
		t.Fatalf("Detail reference call: %v", err)
	}
	if !reflect.DeepEqual(got1, want) || !reflect.DeepEqual(got2, want) {
		t.Fatalf("DetailWithMetadata output differed from Detail:\ngot1=%+v\ngot2=%+v\nwant=%+v", got1, got2, want)
	}

	// Already-processed Detail with Count == -1 must be rejected as raw metadata input.
	if _, err := c.DetailWithMetadata(t.Context(), got1); !errors.Is(err, ErrStructure) {
		t.Fatalf("accepted mutated Count=-1 metadata: err=%v, want ErrStructure", err)
	}
}
