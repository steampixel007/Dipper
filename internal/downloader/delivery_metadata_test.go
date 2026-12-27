package downloader

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/anacrolix/torrent/bencode"
	"github.com/anacrolix/torrent/metainfo"
	"github.com/steampixel007/Dipper/internal/core"
)

func deliveryTorrent(t *testing.T, name string) (string, []byte) {
	t.Helper()
	info, err := bencode.Marshal(metainfo.Info{Name: name, PieceLength: 16384, Length: 1000, Pieces: make([]byte, 20)})
	if err != nil {
		t.Fatal(err)
	}
	meta := metainfo.MetaInfo{InfoBytes: info}
	var data bytes.Buffer
	if err := meta.Write(&data); err != nil {
		t.Fatal(err)
	}
	return meta.HashInfoBytes().HexString(), data.Bytes()
}

func deliveryEngine(t *testing.T, feed core.FeedFunc) (*core.Core, *Engine) {
	t.Helper()
	dir := t.TempDir()
	engine := testEngine(t, Config{DataDir: filepath.Join(dir, "state"), DownloadLimit: 3})
	kernel, err := core.Open(filepath.Join(dir, "core.db"), core.Options{
		DownloadRoot: filepath.Join(dir, "files"), Downloader: coreAdapter{engine},
		DisableScheduler: true, Feed: feed,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = kernel.Close() })
	return kernel, engine
}

func TestRSSReusesResolvedTorrentOnAdmission(t *testing.T) {
	hash, data := deliveryTorrent(t, "Example - 01.mkv")
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		_, _ = w.Write(data)
	}))
	defer server.Close()
	kernel, engine := deliveryEngine(t, func(context.Context, string, string) ([]core.Resource, error) {
		return []core.Resource{{ID: "opaque", Title: "Example - 01", TorrentURL: server.URL}}, nil
	})
	ctx := t.Context()
	sub, err := kernel.CreateSubscription(ctx, core.Anime{ID: "a", Title: "Example"}, core.Group{ID: "g"}, core.Rule{}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := kernel.Check(ctx, sub.ID); err != nil {
			t.Fatal(err)
		}
	}
	if got := requests.Load(); got != 1 {
		t.Fatalf("one new RSS torrent caused %d HTTP requests", got)
	}
	if snapshot := one(t, engine); snapshot.ID != hash || snapshot.TotalBytes != 1000 {
		t.Fatalf("missing verified HTTP metadata: %+v", snapshot)
	}
}

func TestDeliveryOverlapsMetadataAndPreservesQueueOrder(t *testing.T) {
	for _, withMagnet := range []bool{true, false} {
		t.Run(fmt.Sprintf("magnet=%t", withMagnet), func(t *testing.T) {
			started := make(chan struct{}, 16)
			release := make(chan struct{})
			torrents := make(map[string][]byte)
			var calls, active, peak atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				count := active.Add(1)
				defer active.Add(-1)
				for old := peak.Load(); old < count && !peak.CompareAndSwap(old, count); old = peak.Load() {
				}
				started <- struct{}{}
				select {
				case <-release:
					_, _ = w.Write(torrents[r.URL.Path])
				case <-r.Context().Done():
				}
			}))
			defer server.Close()
			kernel, engine := deliveryEngine(t, nil)
			var rows []core.Resource
			var ids, hashes []string
			for i := range 8 {
				title := fmt.Sprintf("Example - %02d.mkv", i+1)
				hash, data := deliveryTorrent(t, title)
				torrents["/"+hash] = data
				resource := core.Resource{ID: fmt.Sprint(i), Title: title, TorrentURL: server.URL + "/" + hash}
				if withMagnet {
					resource.Magnet = "magnet:?xt=urn:btih:" + hash
				}
				rows = append(rows, resource)
				ids = append(ids, resource.ID)
				hashes = append(hashes, hash)
			}
			done := make(chan error, 1)
			go func() {
				_, err := kernel.CreateSubscription(t.Context(), core.Anime{ID: "a", Title: "Example"}, core.Group{ID: "g"}, core.Rule{}, rows, ids)
				done <- err
			}()
			timer := time.NewTimer(5 * time.Second)
			defer timer.Stop()
			for range 2 {
				select {
				case <-started:
				case err := <-done:
					close(release)
					t.Fatalf("submission returned before two requests started: %v", err)
				case <-timer.C:
					close(release)
					err := <-done
					t.Fatalf("metadata requests stayed serial while the first response was held: peak=%d err=%v", peak.Load(), err)
				}
			}
			close(release)
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			if peak.Load() > 4 || int(calls.Load()) != len(rows) {
				t.Fatalf("expected bounded fetches and one request per release, peak=%d calls=%d", peak.Load(), calls.Load())
			}
			var order []string
			engine.mu.Lock()
			for _, task := range engine.orderedTasksLocked() {
				order = append(order, task.ID)
			}
			engine.mu.Unlock()
			slices.Sort(hashes)
			if !slices.Equal(order, hashes) {
				t.Fatalf("metadata completion changed queue order: got %v want %v", order, hashes)
			}
		})
	}
}

func TestDeliveryPrefetchErrorFallsBackToMagnetWithoutDuplicateHTTP(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		http.NotFound(w, r)
	}))
	defer server.Close()
	kernel, engine := deliveryEngine(t, nil)
	var rows []core.Resource
	var ids []string
	for i := range 3 {
		title := fmt.Sprintf("Fallback - %02d.mkv", i+1)
		hash, _ := deliveryTorrent(t, title)
		rows = append(rows, core.Resource{
			ID:         fmt.Sprint(i),
			Title:      title,
			Magnet:     "magnet:?xt=urn:btih:" + hash,
			TorrentURL: server.URL + "/" + hash,
		})
		ids = append(ids, fmt.Sprint(i))
	}
	if _, err := kernel.CreateSubscription(t.Context(), core.Anime{ID: "a", Title: "Fallback"}, core.Group{ID: "g"}, core.Rule{}, rows, ids); err != nil {
		t.Fatalf("CreateSubscription failed on magnet fallback: %v", err)
	}
	if got := calls.Load(); got != int32(len(rows)) {
		t.Fatalf("failed prefetch URLs were fetched %d times, want %d (once per release)", got, len(rows))
	}
	if snaps := engine.Snapshot(); len(snaps) != len(rows) {
		t.Fatalf("admitted %d tasks, want %d", len(snaps), len(rows))
	}
}
