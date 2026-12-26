package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/steampixel007/Dipper/internal/source"
)

func TestCatalogRefreshRetainsLoadedAnimeSummary(t *testing.T) {
	state := uiFixture(t, "browse")
	state.Subscriptions = nil
	body, err := os.ReadFile(filepath.Join("..", "..", "internal", "source", "testdata", "catalog.json"))
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/api/v1/bangumi" {
			t.Errorf("unexpected request: %s", request.URL)
			http.NotFound(writer, request)
			return
		}
		writer.Write(body)
	}))
	defer server.Close()
	var catalog struct{ Items []struct{ CoverURL string } }
	if err := json.Unmarshal(body, &catalog); err != nil {
		t.Fatal(err)
	}
	var coverURLs []string
	for _, row := range catalog.Items {
		coverURLs = append(coverURLs, server.URL+row.CoverURL)
	}
	coversMu.Lock()
	for _, coverURL := range coverURLs {
		covers[coverURL] = covers["3887.jpg"]
	}
	coversMu.Unlock()
	t.Cleanup(func() {
		coversMu.Lock()
		defer coversMu.Unlock()
		for _, coverURL := range coverURLs {
			delete(covers, coverURL)
		}
	})
	state.Ctx, state.Source = context.Background(), source.New(server.URL)
	state.Year, state.Season = "2026", "秋"
	state.KnownAnime["4031"] = Anime{ID: "4031", Title: "旧标题", Summary: "已经读过的番剧简介。"}
	updates := make(chan func(), 1)
	state.Update = func(update func()) { updates <- update }
	state.refreshCatalog()
	select {
	case update := <-updates:
		update()
	case <-time.After(5 * time.Second):
		t.Fatal("catalog refresh did not report a result")
	}
	if state.SourceError != "" || state.SourceLoading {
		t.Fatalf("catalog did not load: %q", state.SourceError)
	}
	if anime := state.anime("4031"); anime.Title != "天是红河岸" || anime.Summary != "已经读过的番剧简介。" {
		t.Fatalf("catalog refresh lost the loaded synopsis or retained stale catalog data: %+v", anime)
	}
}
