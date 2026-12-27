package downloader

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/anacrolix/torrent"
)

func playableBatchFixture(tb testing.TB, count int) (*Engine, []string, string) {
	tb.Helper()
	folder, err := filepath.EvalSymlinks(tb.TempDir())
	if err != nil {
		tb.Fatal(err)
	}
	e := &Engine{tasks: make(map[string]*entry, count), ownership: &ownership{claims: make(map[string]fileClaim, count)}}
	ids := make([]string, count)
	for i := range ids {
		id := fmt.Sprintf("%040x", i)
		name := fmt.Sprintf("episode-%04d.mkv", i)
		if err := os.WriteFile(filepath.Join(folder, name), []byte("video"), 0o600); err != nil {
			tb.Fatal(err)
		}
		task := Task{ID: id, Folder: folder}
		e.tasks[id] = &entry{savedTask: savedTask{Task: task, Complete: true}}
		e.ownership.claims[id] = fileClaim{Folder: folder, Files: []ownedFile{{Path: name, Length: 5}}}
		ids[i] = id
	}
	return e, ids, folder
}

func TestPlayableFilesBatchPreservesIndependentResults(t *testing.T) {
	e, ids, folder := playableBatchFixture(t, 4)
	if err := os.WriteFile(filepath.Join(folder, "episode-0001-extra.mkv"), []byte("video"), 0o600); err != nil {
		t.Fatal(err)
	}
	e.ownership.claims[ids[1]] = fileClaim{Folder: folder, Files: []ownedFile{
		{Path: "episode-0001.mkv", Length: 5},
		{Path: "episode-0001-extra.mkv", Length: 5},
	}}
	missing := "missing"
	unfinished := "unfinished"
	e.tasks[unfinished] = &entry{savedTask: savedTask{Task: Task{ID: unfinished, Folder: folder}}}
	delete(e.ownership.claims, ids[2])
	if err := os.WriteFile(filepath.Join(folder, "episode-0003.mkv"), []byte("too short"), 0o600); err != nil {
		t.Fatal(err)
	}
	requested := []string{ids[1], missing, ids[0], ids[2], unfinished, ids[3]}
	paths, errs := e.PlayableFilesBatch(requested)
	if len(paths) != len(requested) || len(errs) != len(requested) {
		t.Fatalf("result shape: paths=%d errors=%d", len(paths), len(errs))
	}
	for i, id := range requested {
		want, wantErr := e.PlayableFiles(id)
		if !reflect.DeepEqual(paths[i], want) || !errors.Is(errs[i], wantErr) {
			t.Fatalf("task %s: batch=(%v, %v), single=(%v, %v)", id, paths[i], errs[i], want, wantErr)
		}
	}
	if !errors.Is(errs[1], ErrNotFound) || errs[3] == nil || len(paths[0]) != 2 || len(paths[2]) != 1 || len(paths[4]) != 0 || len(paths[5]) != 0 {
		t.Fatalf("partial failure changed sibling files: paths=%v errors=%v", paths, errs)
	}
	if want := []string{filepath.Join(folder, "episode-0001-extra.mkv"), filepath.Join(folder, "episode-0001.mkv")}; !reflect.DeepEqual(paths[0], want) {
		t.Fatalf("release order = %v, want %v", paths[0], want)
	}
	e.closed = true
	_, errs = e.PlayableFilesBatch(requested)
	for i, err := range errs {
		if !errors.Is(err, ErrClosed) {
			t.Fatalf("closed result %d: %v", i, err)
		}
	}
}

func TestPlayableFilesBatchRejectsUnsafeOwnedPaths(t *testing.T) {
	e, ids, folder := playableBatchFixture(t, 3)
	e.ownership.claims[ids[0]] = fileClaim{Folder: folder, Files: []ownedFile{{Path: "../outside.mkv", Length: 5}}}
	if err := os.Link(filepath.Join(folder, "episode-0001.mkv"), filepath.Join(folder, "linked.mkv")); err != nil {
		t.Skipf("hard links unavailable: %v", err)
	}
	paths, errs := e.PlayableFilesBatch(ids)
	if len(paths[0]) != 0 || len(paths[1]) != 0 || len(paths[2]) != 1 {
		t.Fatalf("unsafe file affected sibling: paths=%v errors=%v", paths, errs)
	}
}

func TestPlayableFilesBatchKeepsPerFileCompletion(t *testing.T) {
	f := newFixture(t, 128<<10)
	info, err := f.mi.UnmarshalInfo()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	folder, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	data := consumerStorage(dir)
	t.Cleanup(func() {
		if err := data.Close(); err != nil {
			t.Error(err)
		}
	})
	tor, err := data.OpenTorrent(context.Background(), &info, f.mi.HashInfoBytes())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := tor.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := os.MkdirAll(filepath.Join(dir, "release", "subs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "release", "subs", "empty.txt"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	var offset int64 = -1
	for _, file := range info.UpvertedFiles() {
		if filepath.ToSlash(filepath.Join(file.BestPath()...)) == "subs/字幕.ass" {
			offset = file.TorrentOffset + file.Length - 1
		}
	}
	if offset < 0 {
		t.Fatal("subtitle fixture missing")
	}
	pieceInfo := info.Piece(int(offset / info.PieceLength))
	if _, err := tor.Piece(pieceInfo).WriteAt([]byte{1}, offset-pieceInfo.Offset()); err != nil {
		t.Fatal(err)
	}
	e := testEngine(t, Config{DataDir: filepath.Join(t.TempDir(), "state")})
	manifest, err := torrentFiles(&info)
	if err != nil {
		t.Fatal(err)
	}
	task := Task{ID: "partial", Folder: folder}
	e.ownership.mu.Lock()
	err = e.ownership.reserve(task, f.mi.HashInfoBytes().HexString(), manifest)
	e.ownership.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	e.mu.Lock()
	spec := torrent.TorrentSpecFromMetaInfo(&f.mi)
	spec.Storage = data
	attached, _, err := e.client.AddTorrentSpec(spec)
	if err != nil {
		e.mu.Unlock()
		t.Fatal(err)
	}
	e.tasks[task.ID] = &entry{savedTask: savedTask{Task: task, Complete: true}, torrent: attached}
	e.mu.Unlock()
	paths, errs := e.PlayableFilesBatch([]string{task.ID})
	if errs[0] != nil || len(paths[0]) != 1 || filepath.Base(paths[0][0]) != "empty.txt" {
		t.Fatalf("partially verified torrent offered files: %v, %v", paths, errs)
	}
}

func TestPlayableFilesBatchReusesSharedFolderWork(t *testing.T) {
	e, ids, _ := playableBatchFixture(t, 48)
	batchAllocs := testing.AllocsPerRun(3, func() {
		files, errs := e.PlayableFilesBatch(ids)
		if len(files) != len(ids) || errs[0] != nil {
			t.Fatal("shared-folder batch failed")
		}
	})
	individualAllocs := testing.AllocsPerRun(3, func() {
		for _, id := range ids {
			if _, err := e.PlayableFiles(id); err != nil {
				t.Fatal(err)
			}
		}
	})
	if batchAllocs*2 >= individualAllocs {
		t.Fatalf("shared-folder batch allocations = %.0f, repeated lookup = %.0f", batchAllocs, individualAllocs)
	}
}

func BenchmarkPlayableFilesSharedFolder(b *testing.B) {
	e, ids, _ := playableBatchFixture(b, 160)
	b.Run("batch", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			files, errs := e.PlayableFilesBatch(ids)
			if len(files) != len(ids) || errs[0] != nil {
				b.Fatal("shared-folder playlist failed")
			}
		}
	})
	b.Run("per-task", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			for _, id := range ids {
				if _, err := e.PlayableFiles(id); err != nil {
					b.Fatal(err)
				}
			}
		}
	})
}
