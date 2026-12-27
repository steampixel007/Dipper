package main

import (
	"errors"
	"path/filepath"
	"reflect"
	"testing"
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
