package downloader

import (
	"fmt"
	"slices"
	"testing"
)

func snapshotFixture(size int) *Engine {
	e := &Engine{tasks: make(map[string]*entry, size)}
	for i := range size {
		id := fmt.Sprintf("%040x", i)
		e.tasks[id] = &entry{savedTask: savedTask{Task: Task{ID: id}, Complete: true}}
	}
	return e
}

func BenchmarkPollDownloadSnapshots(b *testing.B) {
	e := snapshotFixture(5760)
	previous := e.Snapshot()
	b.ReportAllocs()
	for b.Loop() {
		if _, changed := e.SnapshotIfChanged(previous); changed {
			b.Fatal("idle download snapshots changed")
		}
	}
}

func BenchmarkScheduleFinishedTasks(b *testing.B) {
	e := snapshotFixture(5760)
	for _, task := range e.tasks {
		e.enqueueLocked(task)
	}
	b.ReportAllocs()
	for b.Loop() {
		e.scheduleLocked(true)
	}
}

func TestScheduleFinishedTasksSkipsQueueAllocation(t *testing.T) {
	e := snapshotFixture(120)
	for _, task := range e.tasks {
		e.enqueueLocked(task)
	}
	if allocs := testing.AllocsPerRun(5, func() { e.scheduleLocked(true) }); allocs != 0 {
		t.Fatalf("scheduling a finished library allocated %.0f times", allocs)
	}
}

func TestDownloadSnapshotPollReusesOnlyUnchangedSnapshots(t *testing.T) {
	e := snapshotFixture(120)
	previous := e.Snapshot()
	if allocs := testing.AllocsPerRun(5, func() {
		if _, changed := e.SnapshotIfChanged(previous); changed {
			t.Fatal("idle download snapshots changed")
		}
	}); allocs != 0 {
		t.Fatalf("idle download snapshot poll allocated %g times", allocs)
	}
	id := previous[10].ID
	e.tasks[id].Policy.Paused = true
	next, changed := e.SnapshotIfChanged(previous)
	if !changed || !slices.Equal(next, e.Snapshot()) || previous[10].Paused || !next[10].Paused {
		t.Fatal("pause did not produce an independent, ordered snapshot")
	}
	delete(e.tasks, id)
	e.tasks["replacement"] = &entry{savedTask: savedTask{Task: Task{ID: "replacement"}}}
	replaced, changed := e.SnapshotIfChanged(next)
	if !changed || !slices.Equal(replaced, e.Snapshot()) {
		t.Fatal("replacing a task at the same count did not refresh the snapshot")
	}
}
