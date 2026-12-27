package main

import (
	"errors"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/steampixel007/Dipper/internal/core"
)

type playlistBatchEngine struct {
	perTaskPlayEngine
	requested   []string
	singleCalls int
	batchFiles  map[string][]string
	batchErrors map[string]error
}

func (e *playlistBatchEngine) PlayableFiles(id string) ([]string, error) {
	e.singleCalls++
	return e.perTaskPlayEngine.PlayableFiles(id)
}

func (e *playlistBatchEngine) PlayableFilesBatch(ids []string) ([][]string, []error) {
	e.requested = append(e.requested, ids...)
	paths := make([][]string, len(ids))
	errs := make([]error, len(ids))
	for i, id := range ids {
		paths[i], errs[i] = e.batchFiles[id], e.batchErrors[id]
	}
	return paths, errs
}

func TestMarkWatchedBatchSharesFileLookupAndUndo(t *testing.T) {
	for _, persisted := range []bool{false, true} {
		folder := t.TempDir()
		eng := &playlistBatchEngine{
			batchFiles: map[string][]string{
				"single": {filepath.Join(folder, "one.mkv"), filepath.Join(folder, "one.ass")},
				"pack":   {filepath.Join(folder, "notes.txt"), filepath.Join(folder, "two.mkv"), filepath.Join(folder, "three.mkv")},
			},
			batchErrors: map[string]error{"missing": errors.New("missing files")},
		}
		s := newState(folder)
		s.Ctx, s.Engine = t.Context(), eng
		if persisted {
			kernel, err := core.Open(filepath.Join(folder, "core.db"), core.Options{DownloadRoot: folder, DisableScheduler: true})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = kernel.Close() })
			s.Core = kernel
			s.Update = func(fn func()) { fn() }
			s.refreshState()
		}
		updates := make(chan func(), 4)
		s.Update = func(fn func()) { updates <- fn }
		s.Downloads = []Download{
			{ID: "single", AnimeID: "a", Progress: 1, Folder: folder},
			{ID: "missing", AnimeID: "a", Progress: 1, Folder: folder},
			{ID: "pack", AnimeID: "a", Progress: 1, Folder: folder},
			{ID: "partial", AnimeID: "a", Progress: .5},
		}
		s.WatchByFile = make(map[string]core.WatchRecord)
		s.markAllWatched("a")
		awaitVersionState(t, updates, func() bool { return !s.Busy })
		if !reflect.DeepEqual(eng.requested, []string{"single", "missing", "pack"}) || eng.singleCalls != 0 {
			t.Fatalf("persisted=%v: batch=%v individual lookups=%d", persisted, eng.requested, eng.singleCalls)
		}
		if len(s.WatchByFile) != 4 || !s.WatchByFile["pack|two.mkv"].Watched ||
			!s.WatchByFile["single|"].Watched || !s.WatchByFile["missing|"].Watched || !s.WatchByFile["pack|"].Watched || s.undoAction == nil {
			t.Fatalf("persisted=%v: batch lost task or primary-file state: %+v, %s", persisted, s.WatchByFile, s.SaveError)
		}
		s.undoAction()
		awaitVersionState(t, updates, func() bool { return !s.Busy })
		if len(s.WatchByFile) != 0 || s.Downloads[2].Watched {
			t.Fatalf("persisted=%v: undo left batch marks: %+v", persisted, s.WatchByFile)
		}
	}
}

func TestPlaybackRouterUsesBatchAndKeepsPartialPlaylist(t *testing.T) {
	folder := t.TempDir()
	primaryPath := filepath.Join(folder, "ep01.mkv")
	secondPath := filepath.Join(folder, "ep02.mkv")
	thirdPath := filepath.Join(folder, "ep03.mkv")
	eng := &playlistBatchEngine{
		batchFiles: map[string][]string{
			"second": {secondPath, filepath.Join(folder, "notes.txt")},
			"third":  {thirdPath},
		},
		batchErrors: map[string]error{"failed": errors.New("ownership unavailable")},
	}
	s := &State{Engine: eng}
	snap := playbackSnapshot{items: []playbackSnapshotItem{
		{id: "primary", folder: folder},
		{id: "second", folder: folder},
		{id: "failed", folder: folder},
		{id: "third", folder: folder},
	}}
	primary := playbackTarget{taskHash: "primary", folder: folder, isPrimary: true}
	router, playlist := s.buildPlaybackRouter(snap, primaryPath, primary, []string{primaryPath})
	if !reflect.DeepEqual(eng.requested, []string{"second", "failed", "third"}) || eng.singleCalls != 0 {
		t.Fatalf("playlist resolution: batch=%v individual=%d", eng.requested, eng.singleCalls)
	}
	if want := []string{primaryPath, secondPath, thirdPath}; !reflect.DeepEqual(playlist, want) {
		t.Fatalf("partial playlist=%v, want %v", playlist, want)
	}
	if got, ok := router.resolveTarget(secondPath); !ok || got.taskHash != "second" || !got.isPrimary {
		t.Fatalf("second target=%+v, found=%v", got, ok)
	}
}
