package main

import (
	"errors"
	"slices"
	"testing"
)

type batchResumeTestEngine struct {
	resumeAllTestEngine
	batchIDs []string
	failure  error
}

func (e *batchResumeTestEngine) BatchPause(ids []string) map[string]error {
	e.batchIDs = slices.Clone(ids)
	return nil
}

func (e *batchResumeTestEngine) BatchResume(ids []string) map[string]error {
	e.batchIDs = slices.Clone(ids)
	return map[string]error{ids[1]: e.failure}
}

func TestUIBatchIntentUsesEngineBatchAndReportsFailure(t *testing.T) {
	wantErr := errors.New("fixture resume failed")
	engine := &batchResumeTestEngine{failure: wantErr}
	s := &State{Engine: engine}
	ids := []string{"queued", "stopped"}
	failed, err := s.batchDownloadIntent(ids, false)
	if failed != 1 || !errors.Is(err, wantErr) || !slices.Equal(engine.batchIDs, ids) {
		t.Fatalf("batch resume: failed=%d err=%v ids=%v", failed, err, engine.batchIDs)
	}
	if len(engine.resumed) != 0 {
		t.Fatalf("batch path called per-task Resume: %v", engine.resumed)
	}
}
