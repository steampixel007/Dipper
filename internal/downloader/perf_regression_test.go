package downloader

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestFailedAdmissionDoesNotPoisonHashIndex(t *testing.T) {
	f := newFixture(t, 64<<10)
	var torrentBytes bytes.Buffer
	if err := f.mi.Write(&torrentBytes); err != nil {
		t.Fatalf("encode fixture torrent: %v", err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write(torrentBytes.Bytes())
	}))
	defer srv.Close()

	root := canonicalTempDir(t)
	e := testEngine(t, Config{DataDir: filepath.Join(root, "state"), UploadLimit: 256 << 10})

	task := Task{
		ID:         "admission-retry",
		TorrentURL: srv.URL + "/release.torrent",
		Folder:     filepath.Join(root, "content"),
	}
	// Block metadata persistence by placing a directory at the .torrent path so
	// addLocked fails inside saveMetadataLocked on the first admission attempt.
	metaPath := e.metadataPath(task.ID)
	if err := os.Mkdir(metaPath, 0o755); err != nil {
		t.Fatalf("create blocking metadata dir: %v", err)
	}
	if err := e.Ensure(task); err == nil {
		t.Fatal("first Ensure unexpectedly succeeded despite blocked metadata path")
	}

	// Remove the blocker and retry admission: tasksByHash must not retain the
	// failed provisional entry.
	if err := os.Remove(metaPath); err != nil {
		t.Fatalf("remove blocking metadata dir: %v", err)
	}
	if err := e.Ensure(task); err != nil {
		t.Fatalf("retry Ensure after failed admission failed: %v", err)
	}
}
