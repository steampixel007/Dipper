package core

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func TestDeliveryWritesOnlyOneLibraryCheckpoint(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	opts := Options{Downloader: &fakeDownloader{}}
	c := openTest(t, path, opts)
	rows := make([]Resource, 24)
	ids := make([]string, len(rows))
	for i := range rows {
		ids[i] = fmt.Sprint(i)
		rows[i] = resource(ids[i], i+1, fmt.Sprintf("[Test] Example - %02d", i+1))
	}
	counts := installWriteAuditTriggers(t, c)
	sub := create(t, c, anime, group, Rule{}, rows, ids)
	if state, tasks := counts(); state != 1 || tasks != len(rows)*2 {
		t.Fatalf("delivering %d releases rewrote the library %d times and wrote %d task records", len(rows), state, tasks)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := openTest(t, path, opts)
	got := current(t, reopened, sub.ID)
	for _, id := range ids {
		if item := got.Items[id]; !item.Read || item.Status != ItemDownloaded || item.Hash != sub.Items[id].Hash {
			t.Fatalf("lost acceptance for %s after restart: %+v", id, item)
		}
	}
	if err := reopened.DeleteTask(t.Context(), sub.Items[ids[0]].Hash); err != nil {
		t.Fatal(err)
	}
	if err := reopened.Close(); err != nil {
		t.Fatal(err)
	}
	got = current(t, openTest(t, path, opts), sub.ID)
	if got.Items[ids[0]].Status != ItemSkipped || got.Items[ids[1]].Status != ItemDownloaded {
		t.Fatal("a stale acceptance overwrote a later deletion")
	}
}

func TestCheckAndProgressRefreshSkipUnrelatedHistory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	now := time.Date(2026, 12, 27, 8, 0, 0, 0, time.UTC)
	episode := resource("1", 1, "Example - 01")
	var feedErr error
	opts := Options{
		Downloader: &fakeDownloader{},
		Now:        func() time.Time { return now },
		Feed:       func(context.Context, string, string) ([]Resource, error) { return []Resource{episode}, feedErr },
	}
	c := openTest(t, path, opts)
	sub := create(t, c, anime, group, Rule{}, []Resource{episode}, []string{episode.ID})
	ctx := t.Context()
	initial, err := c.RefreshSince(0)
	if err != nil {
		t.Fatal(err)
	}
	counts := installWriteAuditTriggers(t, c)
	hash := sub.Items[episode.ID].Hash
	for i := 1; i <= 2; i++ {
		if err := c.RecordWatchProgress(ctx, hash, "", float64(i*60), 1440, false); err != nil {
			t.Fatal(err)
		}
		if err := c.Check(ctx, sub.ID); err != nil {
			t.Fatal(err)
		}
	}
	now = now.Add(time.Minute)
	feedErr = errors.New("offline")
	if err := c.Check(ctx, sub.ID); !errors.Is(err, feedErr) {
		t.Fatalf("check returned %v", err)
	}
	update, err := c.RefreshSince(initial.Revision)
	if err != nil || update.State != nil || len(update.Progress) != 2 || update.Progress[0].PositionSec != 60 || update.Progress[1].PositionSec != 120 {
		t.Fatalf("check forced a library reload or lost playback: full=%v progress=%+v err=%v", update.State != nil, update.Progress, err)
	}
	if state, tasks := counts(); state != 0 || tasks != 0 {
		t.Fatalf("checks rewrote unrelated data: library=%d tasks=%d", state, tasks)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := openTest(t, path, opts)
	got := current(t, reopened, sub.ID)
	if !got.LastCheck.Equal(now) || !got.LastSuccess.Equal(now.Add(-time.Minute)) || got.Failures != 1 ||
		got.LastError != feedErr.Error() || !got.NextCheck.Equal(now.Add(time.Minute)) || !got.Items[episode.ID].Read {
		t.Fatalf("lost check status or accepted item on restart: %+v", got)
	}
	if err := reopened.RemoveSubscription(ctx, sub.ID); err != nil {
		t.Fatal(err)
	}
	create(t, reopened, anime, group, Rule{}, nil, nil)
	if err := reopened.Close(); err != nil {
		t.Fatal(err)
	}
	got = current(t, openTest(t, path, opts), sub.ID)
	if !got.LastCheck.IsZero() || got.LastError != "" || len(got.Items) != 0 {
		t.Fatal("an earlier follow leaked checks or items into its replacement")
	}
}
