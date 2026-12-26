package downloader

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/anacrolix/generics"
	"github.com/anacrolix/torrent/metainfo"
	"github.com/anacrolix/torrent/storage"
)

type spyPieceCompletion struct {
	mu    sync.Mutex
	inner storage.PieceCompletion
	onSet func(metainfo.PieceKey, bool)
}

func (s *spyPieceCompletion) Get(pk metainfo.PieceKey) (storage.Completion, error) {
	return s.inner.Get(pk)
}

func (s *spyPieceCompletion) Set(pk metainfo.PieceKey, b generics.Option[bool]) error {
	if s.onSet != nil {
		s.onSet(pk, b.Value)
	}
	return s.inner.Set(pk, b)
}

func (s *spyPieceCompletion) Close() error {
	return s.inner.Close()
}

func openTestDiskTorrent(t *testing.T, folder string, info *metainfo.Info, completion storage.PieceCompletion, maxOpen int, idleTimeout time.Duration, now func() time.Time) (*diskTorrent, *atomic.Pointer[taskFailure]) {
	t.Helper()
	if completion == nil {
		completion = storage.NewMapPieceCompletion()
	}
	if len(info.Pieces) == 0 && info.PieceLength > 0 {
		total := info.TotalLength()
		n := int((total + info.PieceLength - 1) / info.PieceLength)
		if n == 0 {
			n = 1
		}
		info.Pieces = make([]byte, n*20)
	}
	var failure atomic.Pointer[taskFailure]
	store := &diskStorage{
		folder:      folder,
		completion:  completion,
		failure:     &failure,
		maxOpen:     maxOpen,
		idleTimeout: idleTimeout,
		now:         now,
	}
	d, err := store.open(info, metainfo.Hash{1, 2, 3, 4})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := d.Close(); err != nil {
			t.Errorf("close diskTorrent: %v", err)
		}
	})
	return d, &failure
}

func TestDiskTorrentRetainsLargeFileWorkingSet(t *testing.T) {
	const fileCount = 120
	const fileSize = 16 << 10
	info := &metainfo.Info{Name: "season", PieceLength: fileSize}
	for i := range fileCount {
		info.Files = append(info.Files, metainfo.FileInfo{
			Path: []string{fmt.Sprintf("episode-%03d.mkv", i)}, Length: fileSize,
		})
	}
	d, _ := openTestDiskTorrent(t, canonicalTempDir(t), info, nil, 0, 0, nil)
	opens := 0
	d.onOpenPayload = func(string, int) { opens++ }
	for range 2 {
		for i := range fileCount {
			if _, err := d.piece(info.Piece(i)).WriteAt([]byte{1}, 0); err != nil {
				t.Fatal(err)
			}
		}
	}
	if opens != fileCount {
		t.Fatalf("two passes over %d files opened %d handles, want one open per file", fileCount, opens)
	}
}

func TestDiskTorrentLargePackCapacityReturnsToEngine(t *testing.T) {
	const fileCount, fileSize = 120, 16 << 10
	info := &metainfo.Info{Name: "season", PieceLength: fileSize}
	for i := range fileCount {
		info.Files = append(info.Files, metainfo.FileInfo{
			Path: []string{fmt.Sprintf("episode-%03d.mkv", i)}, Length: fileSize,
		})
	}
	var budget handleBudget
	var packs [4]*diskTorrent
	for i := range packs {
		packs[i], _ = openTestDiskTorrent(t, canonicalTempDir(t), info, nil, 0, 0, nil)
		packs[i].handleBudget = &budget
	}
	write := func(d *diskTorrent) {
		t.Helper()
		for i := range fileCount {
			if _, err := d.piece(info.Piece(i)).WriteAt([]byte{1}, 0); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, pack := range packs {
		write(pack)
	}
	if got := packs[3].openHandleCount(); got != defaultMaxOpenHandles {
		t.Fatalf("fourth pack cached %d handles while the engine's extra capacity was in use", got)
	}
	if err := packs[0].releaseWriters(); err != nil {
		t.Fatal(err)
	}
	for i := range fileCount {
		if _, err := packs[0].piece(info.Piece(i)).ReadAt(make([]byte, 1), 0); err != nil {
			t.Fatal(err)
		}
	}
	if got := packs[0].openHandleCount(); got != defaultMaxOpenHandles {
		t.Fatalf("seeding opened %d cached handles, want %d", got, defaultMaxOpenHandles)
	}
	write(packs[3])
	if got := packs[3].openHandleCount(); got != fileCount {
		t.Fatalf("the waiting pack received %d of %d handles after writers closed", got, fileCount)
	}
	packs[1].evictIdle(time.Now().Add(2 * defaultHandleIdleTimeout))
	if err := packs[2].releaseFiles(); err != nil {
		t.Fatal(err)
	}
	if err := packs[3].Close(); err != nil {
		t.Fatal(err)
	}
	if got := budget.used.Load(); got != 0 {
		t.Fatalf("idle sweep, queue release, and close left %d extra slots reserved", got)
	}
}

func TestDiskTorrentHandlePoolReusesHandlesAndBoundsLRU(t *testing.T) {
	dir := canonicalTempDir(t)
	var clockMu sync.Mutex
	nowTime := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	now := func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return nowTime
	}
	advance := func(dt time.Duration) {
		clockMu.Lock()
		nowTime = nowTime.Add(dt)
		clockMu.Unlock()
	}

	const (
		fileCount = 8
		fileSize  = 64 << 10
		pieceLen  = 64 << 10
		maxOpen   = 3
	)
	files := make([]metainfo.FileInfo, fileCount)
	for i := range fileCount {
		files[i] = metainfo.FileInfo{Path: []string{fmt.Sprintf("ep-%02d.mkv", i)}, Length: fileSize}
	}
	info := &metainfo.Info{Name: "pack", PieceLength: pieceLen, Files: files}
	d, _ := openTestDiskTorrent(t, dir, info, nil, maxOpen, 5*time.Second, now)

	var opensMu sync.Mutex
	opens := make(map[string]int)
	d.onOpenPayload = func(name string, _ int) {
		opensMu.Lock()
		opens[name]++
		opensMu.Unlock()
	}

	// 1. Write 4 x 16 KiB chunks, read all 4 back, and MarkComplete on file 0.
	// All operations must reuse the single cached O_RDWR handle.
	piece0 := d.piece(info.Piece(0))
	payload := bytes.Repeat([]byte{0x5a}, 16<<10)
	buf := make([]byte, 16<<10)
	for off := int64(0); off < pieceLen; off += 16 << 10 {
		if n, err := piece0.WriteAt(payload, off); err != nil || n != len(payload) {
			t.Fatalf("WriteAt off=%d: n=%d err=%v", off, n, err)
		}
	}
	for off := int64(0); off < pieceLen; off += 16 << 10 {
		if n, err := piece0.ReadAt(buf, off); err != nil || n != len(buf) {
			t.Fatalf("ReadAt off=%d: n=%d err=%v", off, n, err)
		}
		if !bytes.Equal(buf, payload) {
			t.Fatalf("read data mismatch at off=%d", off)
		}
	}
	if err := piece0.MarkComplete(); err != nil {
		t.Fatalf("MarkComplete: %v", err)
	}
	file0Name := filepath.Join("pack", "ep-00.mkv")
	opensMu.Lock()
	gotOpens0 := opens[file0Name]
	opensMu.Unlock()
	if gotOpens0 != 1 {
		t.Fatalf("expected 1 openPayload for %s across write+read+MarkComplete, got %d", file0Name, gotOpens0)
	}

	// 2. Read file 1 first (opens O_RDONLY), then write file 1 (upgrades to O_RDWR).
	piece1 := d.piece(info.Piece(1))
	if _, err := piece1.ReadAt(buf[:1], 0); err != nil && !errors.Is(err, io.EOF) {
		t.Fatalf("initial ReadAt on file 1: %v", err)
	}
	if _, err := piece1.WriteAt(payload, 0); err != nil {
		t.Fatalf("WriteAt upgrade on file 1: %v", err)
	}
	file1Name := filepath.Join("pack", "ep-01.mkv")
	opensMu.Lock()
	gotOpens1 := opens[file1Name]
	opensMu.Unlock()
	if gotOpens1 != 2 {
		t.Fatalf("expected 2 openPayload calls (O_RDONLY then upgrade O_RDWR) for %s, got %d", file1Name, gotOpens1)
	}

	// 3. Access files 0..7 and verify openHandleCount never exceeds maxOpen (3)
	// and LRU keeps the 3 most recently used files (5, 6, 7).
	for i := range fileCount {
		advance(100 * time.Millisecond)
		p := d.piece(info.Piece(i))
		if _, err := p.WriteAt(payload[:1024], 0); err != nil {
			t.Fatalf("WriteAt file %d: %v", i, err)
		}
		if got := d.openHandleCount(); got > maxOpen {
			t.Fatalf("openHandleCount=%d exceeded maxOpen=%d after file %d", got, maxOpen, i)
		}
	}
	if got := d.openHandleCount(); got != maxOpen {
		t.Fatalf("openHandleCount=%d, want %d", got, maxOpen)
	}
	// Touching file 5, 6, 7 again must hit the cache (no new openPayload).
	opensMu.Lock()
	before5 := opens[filepath.Join("pack", "ep-05.mkv")]
	opensMu.Unlock()
	if _, err := d.piece(info.Piece(5)).ReadAt(buf[:1024], 0); err != nil {
		t.Fatalf("cached ReadAt file 5: %v", err)
	}
	opensMu.Lock()
	after5 := opens[filepath.Join("pack", "ep-05.mkv")]
	opensMu.Unlock()
	if after5 != before5 {
		t.Fatalf("MRU file 5 was evicted unexpectedly: opens before=%d after=%d", before5, after5)
	}

	// 4. Advance clock past idleTimeout and evictIdle: all handles must close
	// so Windows permits immediate deletion of a previously active file.
	advance(6 * time.Second)
	d.evictIdle(now())
	if got := d.openHandleCount(); got != 0 {
		t.Fatalf("openHandleCount after evictIdle=%d, want 0", got)
	}
	if err := os.Remove(filepath.Join(dir, "pack", "ep-07.mkv")); err != nil {
		t.Fatalf("file remained locked after idle eviction: %v", err)
	}
}

func TestDiskTorrentPoolRevalidatesSecurityAfterEvictionOrRelease(t *testing.T) {
	t.Run("hardlink", func(t *testing.T) {
		root := canonicalTempDir(t)
		folder := filepath.Join(root, "content")
		if err := os.MkdirAll(folder, 0o755); err != nil {
			t.Fatal(err)
		}
		info := &metainfo.Info{Name: "episode.mkv", Length: 32 << 10, PieceLength: 16 << 10}
		d, failure := openTestDiskTorrent(t, folder, info, nil, 4, 5*time.Second, nil)

		p0 := d.piece(info.Piece(0))
		if _, err := p0.WriteAt(bytes.Repeat([]byte{1}, 16<<10), 0); err != nil {
			t.Fatal(err)
		}
		if err := d.releaseFiles(); err != nil {
			t.Fatal(err)
		}
		outside := filepath.Join(root, "protected.mkv")
		if err := os.WriteFile(outside, []byte("do not touch"), 0o644); err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(folder, "episode.mkv")
		if err := os.Remove(target); err != nil {
			t.Fatal(err)
		}
		if err := os.Link(outside, target); err != nil {
			t.Fatal(err)
		}
		if _, err := p0.WriteAt([]byte("corrupt"), 0); err == nil {
			t.Fatal("pooled storage wrote through a hardlink after release")
		}
		if failure.Load() == nil {
			t.Fatal("hardlink write failure was not recorded on taskFailure")
		}
		if got, err := os.ReadFile(outside); err != nil || string(got) != "do not touch" {
			t.Fatalf("outside hardlink target was modified: %q, %v", got, err)
		}
	})

	t.Run("reparse_escape", func(t *testing.T) {
		root := canonicalTempDir(t)
		folder := filepath.Join(root, "content")
		outside := filepath.Join(root, "outside")
		if err := os.MkdirAll(folder, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(outside, 0o755); err != nil {
			t.Fatal(err)
		}
		outsideFile := filepath.Join(outside, "ep.mkv")
		if err := os.WriteFile(outsideFile, []byte("secret"), 0o644); err != nil {
			t.Fatal(err)
		}
		info := &metainfo.Info{
			Name:        "pack",
			PieceLength: 16 << 10,
			Files:       []metainfo.FileInfo{{Path: []string{"sub", "ep.mkv"}, Length: 16 << 10}},
		}
		d, _ := openTestDiskTorrent(t, folder, info, nil, 4, 5*time.Second, nil)

		p0 := d.piece(info.Piece(0))
		if _, err := p0.WriteAt([]byte("ok"), 0); err != nil {
			t.Fatal(err)
		}
		if err := d.releaseFiles(); err != nil {
			t.Fatal(err)
		}
		subDir := filepath.Join(folder, "pack", "sub")
		if err := os.RemoveAll(subDir); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, subDir); err != nil {
			if runtime.GOOS != "windows" {
				t.Skipf("symlinks unavailable: %v", err)
			}
			if out, jErr := exec.Command("cmd", "/c", "mklink", "/J", subDir, outside).CombinedOutput(); jErr != nil {
				t.Skipf("symlinks and junctions unavailable: %v: %s", jErr, out)
			}
		}
		if _, err := p0.WriteAt([]byte("pwn"), 0); err == nil {
			t.Fatal("pooled storage followed symlink/junction escape after release")
		}
		if got, err := os.ReadFile(outsideFile); err != nil || string(got) != "secret" {
			t.Fatalf("outside file was modified through reparse point: %q, %v", got, err)
		}
	})

	t.Run("case_collision", func(t *testing.T) {
		folder := canonicalTempDir(t)
		info := &metainfo.Info{Name: "episode.mkv", Length: 16 << 10, PieceLength: 16 << 10}
		d, _ := openTestDiskTorrent(t, folder, info, nil, 4, 5*time.Second, nil)

		p0 := d.piece(info.Piece(0))
		if _, err := p0.WriteAt([]byte("ok"), 0); err != nil {
			t.Fatal(err)
		}
		if err := d.releaseFiles(); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(filepath.Join(folder, "episode.mkv")); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(folder, "EPISODE.MKV"), []byte("other"), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := p0.ReadAt(make([]byte, 4), 0); err == nil {
			t.Fatal("pooled storage accepted case-colliding file after release")
		}
	})
}

func TestDiskTorrentCloseAndReleaseFilesAllowImmediateDeletion(t *testing.T) {
	dir := canonicalTempDir(t)
	folder := filepath.Join(dir, "content")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	info := &metainfo.Info{
		Name:        "pack",
		PieceLength: 16 << 10,
		Files: []metainfo.FileInfo{
			{Path: []string{"a.mkv"}, Length: 16 << 10},
			{Path: []string{"b.mkv"}, Length: 16 << 10},
		},
		Pieces: make([]byte, 2*20),
	}
	var failure atomic.Pointer[taskFailure]
	store := &diskStorage{
		folder:     folder,
		completion: storage.NewMapPieceCompletion(),
		failure:    &failure,
	}
	d, err := store.open(info, metainfo.Hash{9, 9})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close() })

	data := bytes.Repeat([]byte{0x33}, 16<<10)
	if _, err := d.piece(info.Piece(0)).WriteAt(data, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := d.piece(info.Piece(1)).WriteAt(data, 0); err != nil {
		t.Fatal(err)
	}
	if err := d.piece(info.Piece(0)).MarkComplete(); err != nil {
		t.Fatal(err)
	}
	if d.openHandleCount() != 2 {
		t.Fatalf("expected 2 cached handles before release, got %d", d.openHandleCount())
	}

	if err := d.releaseFiles(); err != nil {
		t.Fatal(err)
	}
	if d.openHandleCount() != 0 {
		t.Fatalf("expected 0 open handles after releaseFiles, got %d", d.openHandleCount())
	}
	if err := os.Remove(filepath.Join(folder, "pack", "a.mkv")); err != nil {
		t.Fatalf("Windows/OS deletion failed after releaseFiles: %v", err)
	}

	// Touch b.mkv again, then Close() must release both b.mkv and os.Root so
	// removing the entire folder succeeds immediately on Windows.
	if _, err := d.piece(info.Piece(1)).ReadAt(make([]byte, 16), 0); err != nil {
		t.Fatal(err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(folder); err != nil {
		t.Fatalf("folder removal failed immediately after Close: %v", err)
	}
}

func TestDiskTorrentCloseWaitsForInFlightSyncAndOpen(t *testing.T) {
	t.Run("inflight_sync", func(t *testing.T) {
		dir := canonicalTempDir(t)
		folder := filepath.Join(dir, "content")
		if err := os.MkdirAll(folder, 0o755); err != nil {
			t.Fatal(err)
		}
		info := &metainfo.Info{Name: "episode.mkv", Length: 16 << 10, PieceLength: 16 << 10, Pieces: make([]byte, 20)}
		var failure atomic.Pointer[taskFailure]
		store := &diskStorage{folder: folder, completion: storage.NewMapPieceCompletion(), failure: &failure}
		d, err := store.open(info, metainfo.Hash{1})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = d.Close() })

		syncEntered := make(chan struct{})
		releaseSync := make(chan struct{})
		d.syncFunc = func(f *os.File, _ string) error {
			close(syncEntered)
			<-releaseSync
			return f.Sync()
		}

		if _, err := d.piece(info.Piece(0)).WriteAt(bytes.Repeat([]byte{2}, 16<<10), 0); err != nil {
			t.Fatal(err)
		}

		markDone := make(chan error, 1)
		go func() {
			markDone <- d.piece(info.Piece(0)).MarkComplete()
		}()
		<-syncEntered

		closeDone := make(chan error, 1)
		go func() {
			closeDone <- d.Close()
		}()

		select {
		case err := <-closeDone:
			t.Fatalf("Close returned while Sync was still in flight: %v", err)
		case <-time.After(40 * time.Millisecond):
		}

		close(releaseSync)
		if err := <-markDone; err != nil {
			t.Fatalf("in-flight MarkComplete failed: %v", err)
		}
		if err := <-closeDone; err != nil {
			t.Fatalf("Close failed: %v", err)
		}
		if got := d.openHandleCount(); got != 0 {
			t.Fatalf("openHandleCount after Close=%d, want 0", got)
		}
		if err := os.RemoveAll(folder); err != nil {
			t.Fatalf("RemoveAll after Close failed: %v", err)
		}
	})

	t.Run("inflight_open", func(t *testing.T) {
		dir := canonicalTempDir(t)
		folder := filepath.Join(dir, "content")
		if err := os.MkdirAll(folder, 0o755); err != nil {
			t.Fatal(err)
		}
		info := &metainfo.Info{Name: "episode.mkv", Length: 16 << 10, PieceLength: 16 << 10, Pieces: make([]byte, 20)}
		var failure atomic.Pointer[taskFailure]
		store := &diskStorage{folder: folder, completion: storage.NewMapPieceCompletion(), failure: &failure}
		d, err := store.open(info, metainfo.Hash{2})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = d.Close() })

		openEntered := make(chan struct{})
		releaseOpen := make(chan struct{})
		d.onOpenPayload = func(string, int) {
			close(openEntered)
			<-releaseOpen
		}

		writeDone := make(chan error, 1)
		go func() {
			_, err := d.piece(info.Piece(0)).WriteAt([]byte("abc"), 0)
			writeDone <- err
		}()
		<-openEntered

		closeDone := make(chan error, 1)
		go func() {
			closeDone <- d.Close()
		}()

		select {
		case err := <-closeDone:
			t.Fatalf("Close returned while openPayload was still in flight: %v", err)
		case <-time.After(40 * time.Millisecond):
		}

		close(releaseOpen)
		if err := <-writeDone; !errors.Is(err, os.ErrClosed) {
			t.Fatalf("WriteAt racing Close = %v, want os.ErrClosed", err)
		}
		if err := <-closeDone; err != nil {
			t.Fatalf("Close failed: %v", err)
		}
		if got := d.openHandleCount(); got != 0 {
			t.Fatalf("openHandleCount after Close=%d, want 0", got)
		}
		if err := os.RemoveAll(folder); err != nil {
			t.Fatalf("RemoveAll after Close failed: %v", err)
		}
	})
}

func TestDiskTorrentHandlePoolConcurrentIOEvictionAndClose(t *testing.T) {
	dir := canonicalTempDir(t)
	folder := filepath.Join(dir, "content")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	const (
		fileCount = 10
		fileSize  = 32 << 10
		pieceLen  = 16 << 10
	)
	files := make([]metainfo.FileInfo, fileCount)
	for i := range fileCount {
		files[i] = metainfo.FileInfo{Path: []string{fmt.Sprintf("f-%02d.bin", i)}, Length: fileSize}
	}
	info := &metainfo.Info{Name: "stress", PieceLength: pieceLen, Files: files}
	totalPieces := int(info.TotalLength() / pieceLen)
	info.Pieces = make([]byte, totalPieces*20)

	var failure atomic.Pointer[taskFailure]
	store := &diskStorage{
		folder:      folder,
		completion:  storage.NewMapPieceCompletion(),
		failure:     &failure,
		maxOpen:     3,
		idleTimeout: time.Millisecond,
	}
	d, err := store.open(info, metainfo.Hash{7, 7})
	if err != nil {
		t.Fatal(err)
	}

	stop := make(chan struct{})
	var wg sync.WaitGroup
	for worker := range 8 {
		wg.Go(func() {
			chunk := bytes.Repeat([]byte{byte(worker + 1)}, 4<<10)
			buf := make([]byte, 4<<10)
			for i := 0; ; i++ {
				select {
				case <-stop:
					return
				default:
				}
				pIdx := (worker + i) % totalPieces
				p := d.piece(info.Piece(pIdx))
				off := int64((i % 4) * (4 << 10))
				switch i % 4 {
				case 0:
					_, err := p.WriteAt(chunk, off)
					if err != nil && !errors.Is(err, os.ErrClosed) {
						t.Errorf("concurrent WriteAt: %v", err)
						return
					}
				case 1:
					_, err := p.ReadAt(buf, off)
					if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, os.ErrClosed) {
						t.Errorf("concurrent ReadAt: %v", err)
						return
					}
				case 2:
					err := p.MarkComplete()
					if err != nil && !errors.Is(err, os.ErrClosed) {
						t.Errorf("concurrent MarkComplete: %v", err)
						return
					}
				case 3:
					d.evictIdle(time.Now().Add(time.Second))
					if i%8 == 3 {
						_ = d.releaseWriters()
					} else {
						_ = d.releaseFiles()
					}
				}
			}
		})
	}

	time.Sleep(80 * time.Millisecond)

	// Concurrently close from two goroutines while workers are active.
	var closeWG sync.WaitGroup
	for range 2 {
		closeWG.Go(func() {
			if err := d.Close(); err != nil {
				t.Errorf("concurrent Close: %v", err)
			}
		})
	}
	closeWG.Wait()
	close(stop)
	wg.Wait()

	if got := d.openHandleCount(); got != 0 {
		t.Fatalf("openHandleCount after concurrent Close=%d, want 0", got)
	}
	if _, err := d.piece(info.Piece(0)).ReadAt(make([]byte, 16), 0); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("ReadAt after Close = %v, want os.ErrClosed", err)
	}
	if _, err := d.piece(info.Piece(0)).WriteAt([]byte("x"), 0); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("WriteAt after Close = %v, want os.ErrClosed", err)
	}
	if err := d.piece(info.Piece(0)).MarkComplete(); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("MarkComplete after Close = %v, want os.ErrClosed", err)
	}
	if err := os.RemoveAll(folder); err != nil {
		t.Fatalf("RemoveAll after concurrent stress Close failed: %v", err)
	}
}

func TestDiskPieceMarkCompleteSyncsBeforeCheckpointAndCoalesces(t *testing.T) {
	t.Run("order_and_reverify_skip", func(t *testing.T) {
		dir := canonicalTempDir(t)
		var mu sync.Mutex
		var events []string
		spy := &spyPieceCompletion{
			inner: storage.NewMapPieceCompletion(),
			onSet: func(pk metainfo.PieceKey, complete bool) {
				mu.Lock()
				events = append(events, fmt.Sprintf("set:%d:%t", pk.Index, complete))
				mu.Unlock()
			},
		}
		info := &metainfo.Info{Name: "episode.mkv", Length: 64 << 10, PieceLength: 16 << 10}
		d, _ := openTestDiskTorrent(t, dir, info, spy, 4, 5*time.Second, nil)
		d.onSyncFile = func(name string) {
			mu.Lock()
			events = append(events, "sync:"+name)
			mu.Unlock()
		}

		// First WriteAt + MarkComplete must sync BEFORE setting checkpoint.
		if _, err := d.piece(info.Piece(0)).WriteAt(bytes.Repeat([]byte{1}, 16<<10), 0); err != nil {
			t.Fatal(err)
		}
		if err := d.piece(info.Piece(0)).MarkComplete(); err != nil {
			t.Fatal(err)
		}
		want := []string{"sync:episode.mkv", "set:0:true"}
		if !reflect.DeepEqual(events, want) {
			t.Fatalf("first MarkComplete events=%v, want %v", events, want)
		}

		// Second MarkComplete on another piece in the same file with NO new writes
		// skips redundant Sync while still recording completion.
		events = nil
		if err := d.piece(info.Piece(1)).MarkComplete(); err != nil {
			t.Fatal(err)
		}
		want = []string{"set:1:true"}
		if !reflect.DeepEqual(events, want) {
			t.Fatalf("unmodified reverify MarkComplete events=%v, want %v", events, want)
		}

		// Writing new bytes forces a fresh Sync BEFORE the next checkpoint.
		events = nil
		if _, err := d.piece(info.Piece(2)).WriteAt(bytes.Repeat([]byte{2}, 16<<10), 0); err != nil {
			t.Fatal(err)
		}
		if err := d.piece(info.Piece(2)).MarkComplete(); err != nil {
			t.Fatal(err)
		}
		want = []string{"sync:episode.mkv", "set:2:true"}
		if !reflect.DeepEqual(events, want) {
			t.Fatalf("post-write MarkComplete events=%v, want %v", events, want)
		}
	})

	t.Run("write_during_inflight_sync_requires_second_sync", func(t *testing.T) {
		dir := canonicalTempDir(t)
		var mu sync.Mutex
		var syncCount int
		firstSyncEntered := make(chan struct{})
		releaseFirstSync := make(chan struct{})

		info := &metainfo.Info{Name: "episode.mkv", Length: 64 << 10, PieceLength: 16 << 10}
		d, _ := openTestDiskTorrent(t, dir, info, nil, 4, 5*time.Second, nil)
		d.syncFunc = func(f *os.File, _ string) error {
			mu.Lock()
			syncCount++
			call := syncCount
			mu.Unlock()
			if call == 1 {
				close(firstSyncEntered)
				<-releaseFirstSync
			}
			return f.Sync()
		}

		if _, err := d.piece(info.Piece(0)).WriteAt(bytes.Repeat([]byte{1}, 16<<10), 0); err != nil {
			t.Fatal(err)
		}
		done0 := make(chan error, 1)
		go func() { done0 <- d.piece(info.Piece(0)).MarkComplete() }()
		<-firstSyncEntered

		// Piece 1 finishes writing AFTER Sync #1 already started.
		if _, err := d.piece(info.Piece(1)).WriteAt(bytes.Repeat([]byte{2}, 16<<10), 0); err != nil {
			t.Fatal(err)
		}
		done1 := make(chan error, 1)
		go func() { done1 <- d.piece(info.Piece(1)).MarkComplete() }()

		// Unblock Sync #1; Piece 1 must trigger Sync #2 before succeeding.
		close(releaseFirstSync)
		if err := <-done0; err != nil {
			t.Fatalf("piece 0 MarkComplete: %v", err)
		}
		if err := <-done1; err != nil {
			t.Fatalf("piece 1 MarkComplete: %v", err)
		}
		mu.Lock()
		got := syncCount
		mu.Unlock()
		if got != 2 {
			t.Fatalf("write during in-flight Sync executed %d syncs, want 2", got)
		}
	})

	t.Run("concurrent_mark_complete_coalesces_single_sync", func(t *testing.T) {
		dir := canonicalTempDir(t)
		var mu sync.Mutex
		var syncCount int
		syncEntered := make(chan struct{})
		releaseSync := make(chan struct{})

		info := &metainfo.Info{Name: "episode.mkv", Length: 64 << 10, PieceLength: 16 << 10}
		d, _ := openTestDiskTorrent(t, dir, info, nil, 4, 5*time.Second, nil)
		d.syncFunc = func(f *os.File, _ string) error {
			mu.Lock()
			syncCount++
			call := syncCount
			mu.Unlock()
			if call == 1 {
				close(syncEntered)
				<-releaseSync
			}
			return f.Sync()
		}

		// Both writes complete BEFORE either MarkComplete begins Sync.
		if _, err := d.piece(info.Piece(0)).WriteAt(bytes.Repeat([]byte{1}, 16<<10), 0); err != nil {
			t.Fatal(err)
		}
		if _, err := d.piece(info.Piece(1)).WriteAt(bytes.Repeat([]byte{2}, 16<<10), 0); err != nil {
			t.Fatal(err)
		}

		done0 := make(chan error, 1)
		go func() { done0 <- d.piece(info.Piece(0)).MarkComplete() }()
		<-syncEntered

		done1 := make(chan error, 1)
		go func() { done1 <- d.piece(info.Piece(1)).MarkComplete() }()

		// Give goroutine 1 a moment to park on the in-flight sync.
		time.Sleep(20 * time.Millisecond)
		close(releaseSync)

		if err := <-done0; err != nil {
			t.Fatalf("piece 0 MarkComplete: %v", err)
		}
		if err := <-done1; err != nil {
			t.Fatalf("piece 1 MarkComplete: %v", err)
		}
		mu.Lock()
		got := syncCount
		mu.Unlock()
		if got != 1 {
			t.Fatalf("coalesced concurrent MarkComplete executed %d syncs, want 1", got)
		}
	})

	t.Run("sync_error_blocks_checkpoint", func(t *testing.T) {
		dir := canonicalTempDir(t)
		setCalled := false
		spy := &spyPieceCompletion{
			inner: storage.NewMapPieceCompletion(),
			onSet: func(metainfo.PieceKey, bool) { setCalled = true },
		}
		info := &metainfo.Info{Name: "episode.mkv", Length: 16 << 10, PieceLength: 16 << 10}
		d, failure := openTestDiskTorrent(t, dir, info, spy, 4, 5*time.Second, nil)
		wantErr := errors.New("injected disk sync error")
		d.syncFunc = func(*os.File, string) error { return wantErr }

		if _, err := d.piece(info.Piece(0)).WriteAt(bytes.Repeat([]byte{1}, 16<<10), 0); err != nil {
			t.Fatal(err)
		}
		if err := d.piece(info.Piece(0)).MarkComplete(); !errors.Is(err, wantErr) {
			t.Fatalf("MarkComplete = %v, want %v", err, wantErr)
		}
		if setCalled {
			t.Fatal("completion checkpoint was written despite Sync failure")
		}
		if got := failure.Load(); got == nil || !errors.Is(got.err, wantErr) {
			t.Fatalf("failure = %+v, want %v", got, wantErr)
		}
	})
}

func TestDiskPieceBinarySearchMatchesLinearLookup(t *testing.T) {
	cases := []struct {
		name     string
		info     *metainfo.Info
		pieceLen int64
	}{
		{
			name:     "single_file",
			pieceLen: 1024,
			info:     &metainfo.Info{Name: "single.mkv", Length: 2500, PieceLength: 1024},
		},
		{
			name:     "multi_file_with_zero_length_boundaries",
			pieceLen: 512,
			info: &metainfo.Info{
				Name:        "pack",
				PieceLength: 512,
				Files: []metainfo.FileInfo{
					{Path: []string{"00-empty-start.txt"}, Length: 0},
					{Path: []string{"01-small.bin"}, Length: 300},
					{Path: []string{"02-empty-mid-a.txt"}, Length: 0},
					{Path: []string{"03-empty-mid-b.txt"}, Length: 0},
					{Path: []string{"04-cross.bin"}, Length: 700},
					{Path: []string{"05-exact-boundary.bin"}, Length: 512},
					{Path: []string{"06-empty-on-piece-edge.txt"}, Length: 0},
					{Path: []string{"07-tail.bin"}, Length: 200},
					{Path: []string{"08-empty-end.txt"}, Length: 0},
				},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := canonicalTempDir(t)
			d, _ := openTestDiskTorrent(t, dir, tc.info, nil, 4, 5*time.Second, nil)

			totalLen := tc.info.TotalLength()
			fullData := make([]byte, totalLen)
			for i := range fullData {
				fullData[i] = byte((i*31 + 17) % 251)
			}

			// Verify MarkComplete overlap indices match linear scan for every piece.
			numPieces := tc.info.NumPieces()
			for pi := range numPieces {
				pInfo := tc.info.Piece(pi)
				start, end := pInfo.Offset(), pInfo.Offset()+pInfo.Length()
				var linearIdx []int
				for i, f := range d.files {
					if f.offset >= end || f.offset+f.length <= start {
						continue
					}
					linearIdx = append(linearIdx, i)
				}
				var binaryIdx []int
				idx := firstFileForOffset(d.files, start)
				for i := idx; i < len(d.files) && d.files[i].offset < end; i++ {
					binaryIdx = append(binaryIdx, i)
				}
				if !reflect.DeepEqual(binaryIdx, linearIdx) {
					t.Fatalf("piece %d [%d,%d): binary=%v linear=%v", pi, start, end, binaryIdx, linearIdx)
				}
			}

			// Write every piece in small odd-sized chunks crossing file boundaries,
			// then verify ReadAt and on-disk file bytes match exact ground truth.
			for pi := range numPieces {
				pInfo := tc.info.Piece(pi)
				p := d.piece(pInfo)
				pieceData := fullData[pInfo.Offset() : pInfo.Offset()+pInfo.Length()]
				for off := int64(0); off < pInfo.Length(); off += 137 {
					end := min(off+137, pInfo.Length())
					n, err := p.WriteAt(pieceData[off:end], off)
					if err != nil || int64(n) != end-off {
						t.Fatalf("piece %d WriteAt[%d:%d]: n=%d err=%v", pi, off, end, n, err)
					}
				}
				if err := p.MarkComplete(); err != nil {
					t.Fatalf("piece %d MarkComplete: %v", pi, err)
				}
			}

			for pi := range numPieces {
				pInfo := tc.info.Piece(pi)
				p := d.piece(pInfo)
				want := fullData[pInfo.Offset() : pInfo.Offset()+pInfo.Length()]
				got := make([]byte, pInfo.Length())
				if n, err := p.ReadAt(got, 0); err != nil || int64(n) != pInfo.Length() {
					t.Fatalf("piece %d ReadAt: n=%d err=%v", pi, n, err)
				}
				if !bytes.Equal(got, want) {
					t.Fatalf("piece %d content mismatch", pi)
				}
				// Truncated read past piece end returns io.EOF.
				over := make([]byte, pInfo.Length()+10)
				if n, err := p.ReadAt(over, 0); !errors.Is(err, io.EOF) || int64(n) != pInfo.Length() {
					t.Fatalf("piece %d over-read: n=%d err=%v", pi, n, err)
				}
				// Write past piece end returns io.ErrShortWrite.
				if _, err := p.WriteAt(over, 0); !errors.Is(err, io.ErrShortWrite) {
					t.Fatalf("piece %d over-write: err=%v, want io.ErrShortWrite", pi, err)
				}
				// Negative offset returns io.ErrUnexpectedEOF.
				if _, err := p.ReadAt(got[:1], -1); !errors.Is(err, io.ErrUnexpectedEOF) {
					t.Fatalf("piece %d negative offset: err=%v", pi, err)
				}
			}

			// Verify actual files on disk match slices of fullData.
			for _, f := range d.files {
				diskBytes, err := os.ReadFile(filepath.Join(dir, f.name))
				if err != nil {
					t.Fatalf("read %s: %v", f.name, err)
				}
				want := fullData[f.offset : f.offset+f.length]
				if !bytes.Equal(diskBytes, want) {
					t.Fatalf("disk file %s mismatch", f.name)
				}
			}
		})
	}
}

func TestEngineLifecycleReleasesPooledHandles(t *testing.T) {
	f := newFixture(t, 256<<10)
	root := canonicalTempDir(t)
	e := testEngine(t, Config{DataDir: filepath.Join(root, "state"), UploadLimit: 256 << 10})

	var clockMu sync.Mutex
	fakeNow := time.Now()
	e.mu.Lock()
	e.now = func() time.Time {
		clockMu.Lock()
		defer clockMu.Unlock()
		return fakeNow
	}
	e.mu.Unlock()

	task := Task{ID: "pool-lifecycle", Magnet: f.magnet, Folder: filepath.Join(root, "content")}
	if err := e.Ensure(task); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "download completes", 30*time.Second, func() bool { return one(t, e).Complete })

	// Once seeding (and after PlayableFiles), no writable handles remain open.
	if files, err := e.PlayableFiles(task.ID); err != nil || len(files) != 3 {
		t.Fatalf("PlayableFiles: %v, %v", files, err)
	}
	e.mu.Lock()
	dt := e.tasks[task.ID].storage.torrent()
	e.mu.Unlock()
	if dt == nil {
		t.Fatal("expected active diskTorrent while seeding")
	}
	dt.poolMu.Lock()
	for _, h := range dt.handles {
		if h != nil && h.writable {
			dt.poolMu.Unlock()
			t.Fatalf("writable handle remained open while seeding: %s", dt.files[h.fileIndex].name)
		}
	}
	dt.poolMu.Unlock()

	// Trigger a seeding read into the pool, then advance clock past idleTimeout
	// and run a sample tick: idle handles must drop to 0.
	if _, err := dt.piece(dt.completionPieceInfo(t, f)).ReadAt(make([]byte, 16), 0); err != nil {
		t.Fatalf("seeding ReadAt: %v", err)
	}
	if dt.openHandleCount() == 0 {
		t.Fatal("expected cached read handle after seeding ReadAt")
	}
	clockMu.Lock()
	fakeNow = fakeNow.Add(defaultHandleIdleTimeout + time.Second)
	clockMu.Unlock()
	e.runSampleTick()
	if got := dt.openHandleCount(); got != 0 {
		t.Fatalf("idle seeding handle was not evicted on sample tick: open=%d", got)
	}

	// Re-open a handle, then Pause must close it immediately so file rename/remove is unblocked.
	if _, err := dt.piece(dt.completionPieceInfo(t, f)).ReadAt(make([]byte, 16), 0); err != nil {
		t.Fatalf("ReadAt before Pause: %v", err)
	}
	if err := e.Pause(task.ID); err != nil {
		t.Fatal(err)
	}
	if got := dt.openHandleCount(); got != 0 {
		t.Fatalf("Pause left %d open handles", got)
	}

	// Resume, touch a handle, and Remove directly: Windows must delete every file cleanly.
	if err := e.Resume(task.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "resumed seeding", 30*time.Second, func() bool { return one(t, e).Complete })
	e.mu.Lock()
	dt2 := e.tasks[task.ID].storage.torrent()
	e.mu.Unlock()
	if dt2 != nil {
		_, _ = dt2.piece(dt2.completionPieceInfo(t, f)).ReadAt(make([]byte, 16), 0)
	}
	if err := e.Remove(task.ID); err != nil {
		t.Fatalf("Remove while pooled handles active failed: %v", err)
	}
	if _, err := os.Stat(task.Folder); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("content folder survived Remove: %v", err)
	}
}

func (d *diskTorrent) completionPieceInfo(t *testing.T, f *fixture) metainfo.Piece {
	t.Helper()
	info, err := f.mi.UnmarshalInfo()
	if err != nil {
		t.Fatal(err)
	}
	return info.Piece(0)
}
