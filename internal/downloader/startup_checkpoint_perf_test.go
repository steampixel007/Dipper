package downloader

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestPeriodicCheckpointThrottlesCounterOnlyUpdatesAndFlushesOnClose(t *testing.T) {
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	var clockMu sync.Mutex
	currentTime := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		clockMu.Lock()
		now = now.Add(d)
		clockMu.Unlock()
	}

	folder := t.TempDir()
	task := &entry{
		queueOrder: 1,
		savedTask: savedTask{
			Task:       Task{ID: strings.Repeat("a", 40), Folder: filepath.Join(folder, "content")},
			TotalBytes: 1000,
		},
	}
	e := &Engine{
		dir:                folder,
		tasks:              map[string]*entry{task.ID: task},
		removals:           map[string]*entry{},
		now:                currentTime,
		awake:              func() time.Duration { return time.Second },
		online:             func() bool { return true },
		checkpointInterval: 20 * time.Second,
	}
	path := filepath.Join(folder, "tasks.json")

	// Initial save persists the v3 checkpoint in compact JSON.
	e.runSampleTick()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read initial checkpoint: %v", err)
	}
	if bytes.Contains(raw, []byte("\n")) {
		t.Fatalf("expected compact JSON checkpoint without indentation, got %q", raw)
	}

	stamp := time.Unix(1000000000, 0)
	if err := os.Chtimes(path, stamp, stamp); err != nil {
		t.Fatal(err)
	}

	// Counter-only changes within the throttle window must not rewrite tasks.json.
	for _, delta := range []time.Duration{500 * time.Millisecond, 5 * time.Second, 14 * time.Second} {
		advance(delta)
		e.mu.Lock()
		task.CompletedBytes += 100
		task.Policy.DownloadedBytes += 100
		task.Policy.UploadedBytes += 50
		task.Policy.SeedingTime += delta
		e.mu.Unlock()
		e.runSampleTick()
		info, err := os.Stat(path)
		if err != nil || !info.ModTime().Equal(stamp) {
			t.Fatalf("counter-only tick at +%v rewrote checkpoint early", delta)
		}
	}

	// Crossing the 20s interval flushes the accumulated counters.
	advance(1 * time.Second)
	e.runSampleTick()
	info, err := os.Stat(path)
	if err != nil || info.ModTime().Equal(stamp) {
		t.Fatalf("counter-only checkpoint did not flush after interval: %v, %v", info, err)
	}
	var saved checkpoint
	data, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(data, &saved) != nil {
		t.Fatalf("read flushed checkpoint: %v", err)
	}
	if len(saved.Tasks) != 1 || saved.Tasks[0].CompletedBytes != 300 || saved.Tasks[0].Policy.UploadedBytes != 150 {
		t.Fatalf("flushed counters mismatch: %+v", saved.Tasks)
	}

	// Structural/state changes must flush immediately regardless of throttle window.
	if err := os.Chtimes(path, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	advance(500 * time.Millisecond)
	e.mu.Lock()
	task.Complete = true
	task.CompletedBytes = 1000
	e.mu.Unlock()
	e.runSampleTick()
	info, err = os.Stat(path)
	if err != nil || info.ModTime().Equal(stamp) {
		t.Fatalf("structural change (Complete=true) was throttled: %v, %v", info, err)
	}

	// Close must flush pending counter-only progress even within the throttle window.
	root := canonicalTempDir(t)
	realEngine := testEngine(t, Config{DataDir: filepath.Join(root, "state")})
	realEngine.mu.Lock()
	realEngine.now = currentTime
	realEngine.checkpointInterval = 20 * time.Second
	realTask := Task{
		ID:     strings.Repeat("b", 40),
		Magnet: "magnet:?xt=urn:btih:" + strings.Repeat("b", 40),
		Folder: filepath.Join(root, "content"),
	}
	realEngine.mu.Unlock()
	if err := realEngine.Ensure(realTask); err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	// Let the initial sample settle engine-applied policy fields before testing counter throttling.
	realEngine.runSampleTick()
	realPath := filepath.Join(root, "state", "tasks.json")
	if err := os.Chtimes(realPath, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	advance(500 * time.Millisecond)
	realEngine.mu.Lock()
	realEngine.tasks[realTask.ID].Policy.UploadedBytes = 98765
	realEngine.tasks[realTask.ID].Policy.SeedingTime = 30 * time.Second
	realEngine.mu.Unlock()
	realEngine.runSampleTick()
	if info, err := os.Stat(realPath); err != nil || !info.ModTime().Equal(stamp) {
		t.Fatalf("real engine counter tick rewrote before interval: %v, %v", info, err)
	}
	if err := realEngine.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	data, err = os.ReadFile(realPath)
	if err != nil || json.Unmarshal(data, &saved) != nil {
		t.Fatalf("read checkpoint after Close: %v", err)
	}
	if len(saved.Tasks) != 1 || saved.Tasks[0].Policy.UploadedBytes != 98765 || saved.Tasks[0].Policy.SeedingTime != 30*time.Second {
		t.Fatalf("Close did not flush throttled counters: %+v", saved.Tasks)
	}
}

func TestPeriodicCheckpointWriteDoesNotHoldEngineMuOrOverwriteNewerSave(t *testing.T) {
	folder := t.TempDir()
	first := &entry{
		queueOrder: 1,
		savedTask:  savedTask{Task: Task{ID: "first", Folder: filepath.Join(folder, "a")}},
	}
	e := &Engine{
		dir:      folder,
		tasks:    map[string]*entry{"first": first},
		removals: map[string]*entry{},
		now:      time.Now,
		awake:    func() time.Duration { return time.Second },
		online:   func() bool { return true },
	}

	// Hold saveMu so runSampleTick blocks on disk write outside e.mu.
	e.saveMu.Lock()
	tickDone := make(chan struct{})
	go func() {
		defer close(tickDone)
		e.runSampleTick()
	}()

	// Snapshot must acquire e.mu promptly even while runSampleTick is blocked on saveMu.
	deadline := time.Now().Add(2 * time.Second)
	for {
		e.mu.Lock()
		seq := e.checkpointSeq
		e.mu.Unlock()
		if seq > 0 {
			break
		}
		if time.Now().After(deadline) {
			e.saveMu.Unlock()
			t.Fatal("runSampleTick did not release e.mu before waiting on saveMu")
		}
		time.Sleep(time.Millisecond)
	}
	snap := e.Snapshot()
	if len(snap) != 1 || snap[0].ID != "first" {
		e.saveMu.Unlock()
		t.Fatalf("unexpected Snapshot during blocked checkpoint write: %+v", snap)
	}

	// Simulate a newer synchronous save completing first: stale seq must not overwrite it.
	newer := checkpoint{
		Version: 3,
		Tasks: []savedTask{
			{Task: Task{ID: "first", Folder: filepath.Join(folder, "a")}},
			{Task: Task{ID: "second", Folder: filepath.Join(folder, "b")}},
		},
	}
	e.mu.Lock()
	e.checkpointSeq++
	newerSeq := e.checkpointSeq
	e.mu.Unlock()
	b, err := json.Marshal(newer)
	if err != nil {
		e.saveMu.Unlock()
		t.Fatal(err)
	}
	if err := atomicWrite(filepath.Join(folder, "tasks.json"), b); err != nil {
		e.saveMu.Unlock()
		t.Fatal(err)
	}
	e.writtenSeq = newerSeq
	e.mu.Lock()
	e.savedCheckpoint = newer
	e.savedCheckpointSeq = newerSeq
	e.mu.Unlock()
	e.saveMu.Unlock()

	<-tickDone

	data, err := os.ReadFile(filepath.Join(folder, "tasks.json"))
	if err != nil {
		t.Fatal(err)
	}
	var onDisk checkpoint
	if err := json.Unmarshal(data, &onDisk); err != nil {
		t.Fatal(err)
	}
	if len(onDisk.Tasks) != 2 {
		t.Fatalf("older periodic checkpoint overwrote newer save: %+v", onDisk.Tasks)
	}
}

func bruteForceFolderConflict(tasks []Task) bool {
	for i := range tasks {
		for j := i + 1; j < len(tasks); j++ {
			if foldersConflict(tasks[i], tasks[j]) {
				return true
			}
		}
	}
	return false
}

func TestHasFolderConflictMatchesPairwiseOnEdgeCasesAndRandomSets(t *testing.T) {
	root := filepath.Join(t.TempDir(), "root")
	edgeCases := []struct {
		name  string
		tasks []Task
	}{
		{
			name: "separator_vs_hyphen_and_space_distractors",
			tasks: []Task{
				{ID: "1", Folder: filepath.Join(root, "a", "b")},
				{ID: "2", Folder: filepath.Join(root, "a", "b-2")},
				{ID: "3", Folder: filepath.Join(root, "a", "b 2")},
				{ID: "4", Folder: filepath.Join(root, "a", "b_2")},
				{ID: "5", Folder: filepath.Join(root, "a", "b", "c")},
			},
		},
		{
			name: "shared_case_mismatch_conflicts",
			tasks: []Task{
				{ID: "1", Folder: filepath.Join(root, "Anime", "Fansub"), Shared: true},
				{ID: "2", Folder: filepath.Join(root, "Anime", "fansub"), Shared: true},
			},
		},
		{
			name: "shared_exact_match_allowed",
			tasks: []Task{
				{ID: "1", Folder: filepath.Join(root, "Anime", "Fansub"), Shared: true},
				{ID: "2", Folder: filepath.Join(root, "Anime", "Fansub"), Shared: true},
			},
		},
		{
			name: "shared_and_nonshared_same_folder_conflicts",
			tasks: []Task{
				{ID: "1", Folder: filepath.Join(root, "Anime", "Fansub"), Shared: true},
				{ID: "2", Folder: filepath.Join(root, "Anime", "Fansub"), Shared: false},
			},
		},
		{
			name: "shared_trailing_separator_conflicts",
			tasks: []Task{
				{ID: "1", Folder: filepath.Join(root, "Anime", "Fansub"), Shared: true},
				{ID: "2", Folder: filepath.Join(root, "Anime", "Fansub") + string(os.PathSeparator), Shared: true},
			},
		},
		{
			name: "shared_same_folder_with_child_conflicts",
			tasks: []Task{
				{ID: "1", Folder: filepath.Join(root, "Anime", "Fansub"), Shared: true},
				{ID: "2", Folder: filepath.Join(root, "Anime", "Fansub"), Shared: true},
				{ID: "3", Folder: filepath.Join(root, "Anime", "Fansub", "Sub"), Shared: true},
			},
		},
		{
			name: "disjoint_similar_prefixes_allowed",
			tasks: []Task{
				{ID: "1", Folder: filepath.Join(root, "a", "b")},
				{ID: "2", Folder: filepath.Join(root, "a", "b-2")},
				{ID: "3", Folder: filepath.Join(root, "a", "b 2")},
				{ID: "4", Folder: filepath.Join(root, "a", "b_2")},
				{ID: "5", Folder: filepath.Join(root, "a", "bc")},
			},
		},
	}

	for _, tc := range edgeCases {
		t.Run(tc.name, func(t *testing.T) {
			got := hasFolderConflict(tc.tasks)
			want := bruteForceFolderConflict(tc.tasks)
			if got != want {
				t.Fatalf("hasFolderConflict = %v, want %v for %+v", got, want, tc.tasks)
			}
		})
	}

	rng := rand.New(rand.NewPCG(42, 99))
	pool := []string{
		filepath.Join(root, "a"),
		filepath.Join(root, "a", "b"),
		filepath.Join(root, "a", "B"),
		filepath.Join(root, "a", "b-1"),
		filepath.Join(root, "a", "b 1"),
		filepath.Join(root, "a", "b_1"),
		filepath.Join(root, "a", "b", "c"),
		filepath.Join(root, "a", "b", "c") + string(os.PathSeparator),
		filepath.Join(root, "a", "b2"),
		filepath.Join(root, "a-2"),
		filepath.Join(root, "a 2", "x"),
		filepath.Join(root, "z", "y", "w"),
	}
	for trial := range 300 {
		n := 2 + rng.IntN(10)
		tasks := make([]Task, n)
		for i := range n {
			tasks[i] = Task{
				ID:     fmt.Sprintf("t-%d", i),
				Folder: pool[rng.IntN(len(pool))],
				Shared: rng.IntN(2) == 0,
			}
		}
		if got, want := hasFolderConflict(tasks), bruteForceFolderConflict(tasks); got != want {
			t.Fatalf("trial %d: hasFolderConflict = %v, want %v; tasks=%+v", trial, got, want, tasks)
		}
	}
}

func TestOpenOwnershipValidationEquivalenceAndLargeScaleStartup(t *testing.T) {
	root := canonicalTempDir(t)
	stateDir := filepath.Join(root, "state")
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	sharedDir := filepath.Join(root, "Anime", "Fansub")

	// Equivalent conflict detection across edge cases.
	conflictCases := []struct {
		name     string
		claims   map[string]fileClaim
		wantErr  bool
		wantConf bool
	}{
		{
			name: "shared_subdir_same_casing_ok",
			claims: map[string]fileClaim{
				"t1": {Folder: sharedDir, Hash: "h1", Files: []ownedFile{{Path: filepath.Join("Subs", "01.ass"), Length: 10}}},
				"t2": {Folder: sharedDir, Hash: "h2", Files: []ownedFile{{Path: filepath.Join("Subs", "02.ass"), Length: 10}}},
			},
			wantErr: false,
		},
		{
			name: "shared_subdir_case_mismatch_conflict",
			claims: map[string]fileClaim{
				"t1": {Folder: sharedDir, Hash: "h1", Files: []ownedFile{{Path: filepath.Join("Subs", "01.ass"), Length: 10}}},
				"t2": {Folder: sharedDir, Hash: "h2", Files: []ownedFile{{Path: filepath.Join("subs", "02.ass"), Length: 10}}},
			},
			wantErr:  true,
			wantConf: true,
		},
		{
			name: "file_vs_directory_prefix_conflict",
			claims: map[string]fileClaim{
				"t1": {Folder: sharedDir, Hash: "h1", Files: []ownedFile{{Path: "Subs", Length: 10}}},
				"t2": {Folder: sharedDir, Hash: "h2", Files: []ownedFile{{Path: filepath.Join("Subs", "01.ass"), Length: 10}}},
			},
			wantErr:  true,
			wantConf: true,
		},
		{
			name: "same_file_different_case_conflict",
			claims: map[string]fileClaim{
				"t1": {Folder: sharedDir, Hash: "h1", Files: []ownedFile{{Path: "Episode.mkv", Length: 10}}},
				"t2": {Folder: sharedDir, Hash: "h2", Files: []ownedFile{{Path: "episode.mkv", Length: 10}}},
			},
			wantErr:  true,
			wantConf: true,
		},
		{
			name: "intra_task_case_collision",
			claims: map[string]fileClaim{
				"t1": {Folder: sharedDir, Hash: "h1", Files: []ownedFile{
					{Path: filepath.Join("Subs", "01.ass"), Length: 10},
					{Path: filepath.Join("subs", "02.ass"), Length: 10},
				}},
			},
			wantErr:  true,
			wantConf: false,
		},
	}

	for _, tc := range conflictCases {
		t.Run(tc.name, func(t *testing.T) {
			err := validateOwnershipClaims(stateDir, tc.claims)
			if (err != nil) != tc.wantErr {
				t.Fatalf("validateOwnershipClaims err = %v, wantErr=%v", err, tc.wantErr)
			}
			var conflict *FileConflictError
			if tc.wantConf && !errors.As(err, &conflict) {
				t.Fatalf("expected FileConflictError, got %T (%v)", err, err)
			}
		})
	}

	// Large-scale startup check: 2,000 tasks + 2,000 ownership claims load cleanly.
	const count = 2000
	claims := make(map[string]fileClaim, count)
	cp := checkpoint{Version: 3, Tasks: make([]savedTask, 0, count)}
	for i := range count {
		id := fmt.Sprintf("%040x", i+1)
		folder := filepath.Join(root, "downloads", fmt.Sprintf("Anime-%03d", i/12), "Fansub")
		claims[id] = fileClaim{
			Folder: folder,
			Hash:   id,
			Files: []ownedFile{
				{Path: fmt.Sprintf("ep-%04d.mkv", i), Length: 1024},
				{Path: filepath.Join("Subs", fmt.Sprintf("ep-%04d.ass", i)), Length: 128},
			},
		}
		cp.Tasks = append(cp.Tasks, savedTask{
			Task:     Task{ID: id, Folder: folder, Shared: true},
			InfoHash: id,
			Policy:   policyState{Paused: true},
		})
	}
	claimsBody, err := json.Marshal(claims)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stateDir, "files.json"), claimsBody, 0o600); err != nil {
		t.Fatal(err)
	}
	cpBody, err := json.Marshal(cp)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stateDir, "tasks.json"), cpBody, 0o600); err != nil {
		t.Fatal(err)
	}

	start := time.Now()
	owners, err := openOwnership(stateDir)
	if err != nil {
		t.Fatalf("openOwnership(%d claims): %v", count, err)
	}
	if len(owners.claims) != count {
		t.Fatalf("loaded claims = %d, want %d", len(owners.claims), count)
	}
	e := &Engine{dir: stateDir, tasks: make(map[string]*entry), removals: make(map[string]*entry)}
	if err := e.load(); err != nil {
		t.Fatalf("Engine.load(%d tasks): %v", count, err)
	}
	if len(e.tasks) != count {
		t.Fatalf("loaded tasks = %d, want %d", len(e.tasks), count)
	}
	t.Logf("validated %d ownership claims and %d checkpoint tasks in %v", count, count, time.Since(start))
}

func TestEngineLoadRejectsOverlappingTaskAndRemovalFolders(t *testing.T) {
	root := canonicalTempDir(t)
	cases := []struct {
		name string
		cp   checkpoint
		want string
	}{
		{
			name: "task_task_overlap_with_distractor",
			cp: checkpoint{
				Version: 3,
				Tasks: []savedTask{
					{Task: Task{ID: "t1", Folder: filepath.Join(root, "a", "b")}},
					{Task: Task{ID: "t2", Folder: filepath.Join(root, "a", "b-2")}},
					{Task: Task{ID: "t3", Folder: filepath.Join(root, "a", "b", "c")}},
				},
			},
			want: "checkpoint task folders overlap",
		},
		{
			name: "removal_removal_overlap",
			cp: checkpoint{
				Version: 3,
				Removing: []savedTask{
					{Task: Task{ID: "r1", Folder: filepath.Join(root, "a", "b")}},
					{Task: Task{ID: "r2", Folder: filepath.Join(root, "a", "b", "c")}},
				},
			},
			want: "checkpoint removal folders overlap",
		},
		{
			name: "task_removal_overlap",
			cp: checkpoint{
				Version: 3,
				Tasks: []savedTask{
					{Task: Task{ID: "t1", Folder: filepath.Join(root, "a", "b"), Shared: true}},
				},
				Removing: []savedTask{
					{Task: Task{ID: "r1", Folder: filepath.Join(root, "a", "b", "c"), Shared: true}},
				},
			},
			want: "removal folder overlaps a checkpoint task",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stateDir := filepath.Join(t.TempDir(), "state")
			if err := os.MkdirAll(stateDir, 0o700); err != nil {
				t.Fatal(err)
			}
			body, err := json.Marshal(tc.cp)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(stateDir, "tasks.json"), body, 0o600); err != nil {
				t.Fatal(err)
			}
			e := &Engine{dir: stateDir, tasks: make(map[string]*entry), removals: make(map[string]*entry)}
			err = e.load()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("load() err = %v, want substring %q", err, tc.want)
			}
		})
	}
}
