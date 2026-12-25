package downloader

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/anacrolix/generics"
	"github.com/anacrolix/torrent/metainfo"
	"github.com/anacrolix/torrent/storage"
)

const (
	defaultMaxOpenHandles    = 16
	maxPackOpenHandles       = 128
	maxExtraPayloadHandles   = 3 * (maxPackOpenHandles - defaultMaxOpenHandles)
	defaultHandleIdleTimeout = 5 * time.Second
)

type handleBudget struct{ used atomic.Int32 }

func (b *handleBudget) reserve(count int) bool {
	if b == nil {
		return true
	}
	for {
		used := b.used.Load()
		next := used + int32(count)
		if next > maxExtraPayloadHandles {
			return false
		}
		if b.used.CompareAndSwap(used, next) {
			return true
		}
	}
}

type taskFailure struct{ err error }

type diskStorage struct {
	folder       string
	completion   storage.PieceCompletion
	failure      *atomic.Pointer[taskFailure]
	task         Task
	ownership    *ownership
	now          func() time.Time
	maxOpen      int
	handleBudget *handleBudget
	idleTimeout  time.Duration

	mu      sync.Mutex
	closed  bool
	current *diskTorrent
}

type diskFile struct {
	name           string
	offset, length int64
}

type pooledFile struct {
	fileIndex int
	file      *os.File
	writable  bool
	refs      int
	retired   bool
	lastUsed  time.Time
	prev      *pooledFile
	next      *pooledFile
}

type fileSyncState struct {
	writeSeq      uint64
	syncedSeq     uint64
	syncInFlight  bool
	syncTargetSeq uint64
	lastSyncErr   error
	syncGen       uint64
}

type diskTorrent struct {
	root       *os.Root
	files      []diskFile
	completion storage.PieceCompletion
	hash       metainfo.Hash
	failure    *atomic.Pointer[taskFailure]

	poolMu       sync.Mutex
	poolCond     *sync.Cond
	closed       bool
	rootClosed   bool
	handles      map[int]*pooledFile
	lruHead      *pooledFile
	lruTail      *pooledFile
	openCount    int
	opening      int
	retiredOpen  int
	maxOpen      int
	baseOpen     int
	packOpen     int
	handleBudget *handleBudget
	idleTimeout  time.Duration
	now          func() time.Time
	fileSync     []fileSyncState

	// Optional hooks for tests and benchmarks.
	onOpenPayload func(name string, flags int)
	onSyncFile    func(name string)
	syncFunc      func(*os.File, string) error
}

func (s *diskStorage) OpenTorrent(_ context.Context, info *metainfo.Info, hash metainfo.Hash) (storage.TorrentImpl, error) {
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	if closed {
		return storage.TorrentImpl{}, os.ErrClosed
	}
	d, err := s.open(info, hash)
	if err != nil {
		s.failure.Store(&taskFailure{err})
		return storage.TorrentImpl{}, err
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		_ = d.Close()
		return storage.TorrentImpl{}, os.ErrClosed
	}
	prev := s.current
	s.current = d
	s.mu.Unlock()
	if prev != nil {
		_ = prev.Close()
	}
	return storage.TorrentImpl{
		Piece:        d.piece,
		Close:        d.Close,
		CloseWriters: d.releaseWriters,
	}, nil
}

func (s *diskStorage) torrent() *diskTorrent {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.current
}

func (s *diskStorage) evictIdle(now time.Time) {
	if d := s.torrent(); d != nil {
		d.evictIdle(now)
	}
}

func (s *diskStorage) releaseFiles() error {
	if d := s.torrent(); d != nil {
		return d.releaseFiles()
	}
	return nil
}

func (s *diskStorage) releaseWriters() error {
	if d := s.torrent(); d != nil {
		return d.releaseWriters()
	}
	return nil
}

func (s *diskStorage) close() error {
	s.mu.Lock()
	s.closed = true
	d := s.current
	s.current = nil
	s.mu.Unlock()
	if d != nil {
		return d.Close()
	}
	return nil
}

func (s *diskStorage) open(info *metainfo.Info, hash metainfo.Hash) (_ *diskTorrent, err error) {
	files, err := torrentFiles(info)
	if err != nil {
		return nil, err
	}
	var local sync.Mutex
	lock := &local
	if s.ownership != nil {
		lock = &s.ownership.mu
	}
	lock.Lock()
	defer lock.Unlock()
	if s.ownership == nil {
		canonical, err := canonicalPath(s.folder)
		if err != nil {
			return nil, err
		}
		s.folder = canonical
	}
	fresh := false
	if s.ownership != nil {
		_, exists := s.ownership.claims[s.task.ID]
		fresh = !exists
		if err := s.ownership.reserve(s.task, hash.HexString(), files); err != nil {
			return nil, err
		}
	}
	root, err := checkedRoot(s.folder)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			root.Close()
		}
	}()
	maxOpen := s.maxOpen
	packOpen := maxOpen
	if maxOpen <= 0 {
		maxOpen = defaultMaxOpenHandles
		packOpen = min(len(files), maxPackOpenHandles)
	}
	idleTimeout := s.idleTimeout
	if idleTimeout == 0 {
		idleTimeout = defaultHandleIdleTimeout
	}
	d := &diskTorrent{
		root:         root,
		completion:   s.completion,
		hash:         hash,
		failure:      s.failure,
		handles:      make(map[int]*pooledFile, min(len(files), maxOpen)),
		maxOpen:      maxOpen,
		baseOpen:     maxOpen,
		packOpen:     packOpen,
		handleBudget: s.handleBudget,
		idleTimeout:  idleTimeout,
		now:          s.now,
	}
	d.poolCond = sync.NewCond(&d.poolMu)
	for _, file := range files {
		name := file.name
		if err = checkPath(root, name); err != nil {
			return nil, err
		}
		if err = root.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			return nil, err
		}
		f, openErr := root.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o644)
		if errors.Is(openErr, os.ErrExist) {
			if fresh && s.task.Shared {
				return nil, fmt.Errorf("file appeared during admission: %s", name)
			}
			f, openErr = openPayload(root, name, os.O_RDWR)
		}
		if openErr != nil {
			return nil, openErr
		}
		stat, statErr := f.Stat()
		closeErr := f.Close()
		if statErr != nil {
			return nil, statErr
		}
		if closeErr != nil {
			return nil, closeErr
		}
		if !stat.Mode().IsRegular() || stat.Size() > file.length {
			return nil, fmt.Errorf("existing file has incompatible type or size: %s", name)
		}
		d.files = append(d.files, file)
	}
	// Start writeSeq at 1 so the first MarkComplete on any file still executes
	// a Sync before recording completion, even when verifying pre-existing data.
	d.fileSync = make([]fileSyncState, len(d.files))
	for i := range d.fileSync {
		d.fileSync[i].writeSeq = 1
	}
	return d, nil
}

func (d *diskTorrent) currentTime() time.Time {
	if d.now != nil {
		return d.now()
	}
	return time.Now()
}

func (d *diskTorrent) lruRemoveLocked(h *pooledFile) {
	if h.prev != nil {
		h.prev.next = h.next
	} else if d.lruHead == h {
		d.lruHead = h.next
	}
	if h.next != nil {
		h.next.prev = h.prev
	} else if d.lruTail == h {
		d.lruTail = h.prev
	}
	h.prev = nil
	h.next = nil
}

func (d *diskTorrent) lruPushFrontLocked(h *pooledFile) {
	h.prev = nil
	h.next = d.lruHead
	if d.lruHead != nil {
		d.lruHead.prev = h
	} else {
		d.lruTail = h
	}
	d.lruHead = h
}

func (d *diskTorrent) lruMoveToFrontLocked(h *pooledFile) {
	if d.lruHead == h {
		return
	}
	d.lruRemoveLocked(h)
	d.lruPushFrontLocked(h)
}

func (d *diskTorrent) evictExcessLocked() []*pooledFile {
	var toClose []*pooledFile
	for cur := d.lruTail; cur != nil && len(d.handles) > d.maxOpen; {
		prev := cur.prev
		if cur.refs == 0 {
			delete(d.handles, cur.fileIndex)
			d.lruRemoveLocked(cur)
			cur.retired = true
			toClose = append(toClose, cur)
		}
		cur = prev
	}
	return toClose
}

func (d *diskTorrent) finishClosing(files []*pooledFile, retiredClosed int) error {
	if len(files) == 0 {
		return nil
	}
	var errs []error
	for _, h := range files {
		if err := h.file.Close(); err != nil {
			errs = append(errs, err)
		}
	}
	d.poolMu.Lock()
	d.openCount -= len(files)
	d.retiredOpen -= retiredClosed
	if d.openCount <= d.baseOpen && d.maxOpen > d.baseOpen {
		if d.handleBudget != nil {
			d.handleBudget.used.Add(-int32(d.maxOpen - d.baseOpen))
		}
		d.maxOpen = d.baseOpen
	}
	d.poolCond.Broadcast()
	d.poolMu.Unlock()
	return errors.Join(errs...)
}

func (d *diskTorrent) acquireFile(fileIndex int, writable bool) (*pooledFile, error) {
	d.poolMu.Lock()
	if d.closed {
		d.poolMu.Unlock()
		return nil, os.ErrClosed
	}
	var upgradeClose *pooledFile
	if h, ok := d.handles[fileIndex]; ok {
		if !writable || h.writable {
			h.refs++
			h.lastUsed = d.currentTime()
			d.lruMoveToFrontLocked(h)
			d.poolMu.Unlock()
			return h, nil
		}
		// Upgrade cached read-only handle to read-write.
		delete(d.handles, fileIndex)
		d.lruRemoveLocked(h)
		h.retired = true
		if h.refs == 0 {
			upgradeClose = h
		} else {
			d.retiredOpen++
		}
	}
	// Pin root open while openPayload executes outside poolMu.
	d.opening++
	name := d.files[fileIndex].name
	openHook := d.onOpenPayload
	d.poolMu.Unlock()

	if upgradeClose != nil {
		_ = d.finishClosing([]*pooledFile{upgradeClose}, 0)
	}

	flags := os.O_RDONLY
	if writable {
		flags = os.O_RDWR
	}
	if openHook != nil {
		openHook(name, flags)
	}
	f, err := openPayload(d.root, name, flags)
	if err != nil {
		d.poolMu.Lock()
		d.opening--
		d.poolCond.Broadcast()
		d.poolMu.Unlock()
		return nil, err
	}

	now := d.currentTime()
	d.poolMu.Lock()
	if d.closed {
		// Keep d.opening pinned until f.Close completes so Close never returns
		// with an OS handle still open.
		d.poolMu.Unlock()
		_ = f.Close()
		d.poolMu.Lock()
		d.opening--
		d.poolCond.Broadcast()
		d.poolMu.Unlock()
		return nil, os.ErrClosed
	}

	var toClose []*pooledFile
	if existing, ok := d.handles[fileIndex]; ok {
		if !writable || existing.writable {
			existing.refs++
			existing.lastUsed = now
			d.lruMoveToFrontLocked(existing)
			d.poolMu.Unlock()
			_ = f.Close()
			d.poolMu.Lock()
			d.opening--
			d.poolCond.Broadcast()
			d.poolMu.Unlock()
			return existing, nil
		}
		delete(d.handles, fileIndex)
		d.lruRemoveLocked(existing)
		existing.retired = true
		if existing.refs == 0 {
			toClose = append(toClose, existing)
		} else {
			d.retiredOpen++
		}
	}

	h := &pooledFile{
		fileIndex: fileIndex,
		file:      f,
		writable:  writable,
		refs:      1,
		lastUsed:  now,
	}
	d.handles[fileIndex] = h
	d.lruPushFrontLocked(h)
	d.openCount++
	d.opening--
	// Borrow cache capacity only once writes exceed the ordinary LRU.
	if writable && len(d.handles) > d.maxOpen && d.packOpen > d.maxOpen &&
		d.handleBudget.reserve(d.packOpen-d.maxOpen) {
		d.maxOpen = d.packOpen
	}
	toClose = append(toClose, d.evictExcessLocked()...)
	d.poolCond.Broadcast()
	d.poolMu.Unlock()

	if len(toClose) > 0 {
		_ = d.finishClosing(toClose, 0)
	}
	return h, nil
}

func (d *diskTorrent) releaseFile(h *pooledFile, wrote bool, ioErr error) error {
	now := d.currentTime()
	var toClose []*pooledFile
	retiredClosed := 0

	d.poolMu.Lock()
	if wrote {
		d.fileSync[h.fileIndex].writeSeq++
	}
	if ioErr != nil && !errors.Is(ioErr, io.EOF) && !h.retired {
		delete(d.handles, h.fileIndex)
		d.lruRemoveLocked(h)
		h.retired = true
		if h.refs > 1 {
			d.retiredOpen++
		}
		h.refs--
		if h.refs == 0 {
			toClose = append(toClose, h)
		}
	} else {
		h.refs--
		if h.retired {
			if h.refs == 0 {
				toClose = append(toClose, h)
				retiredClosed = 1
			}
		} else if h.refs == 0 {
			h.lastUsed = now
			d.lruMoveToFrontLocked(h)
			toClose = d.evictExcessLocked()
		}
	}
	d.poolMu.Unlock()

	if len(toClose) == 0 {
		return nil
	}
	return d.finishClosing(toClose, retiredClosed)
}

func (d *diskTorrent) evictIdle(now time.Time) {
	d.poolMu.Lock()
	if d.closed || d.idleTimeout <= 0 {
		d.poolMu.Unlock()
		return
	}
	var toClose []*pooledFile
	for cur := d.lruTail; cur != nil; {
		prev := cur.prev
		if cur.refs == 0 && now.Sub(cur.lastUsed) >= d.idleTimeout {
			delete(d.handles, cur.fileIndex)
			d.lruRemoveLocked(cur)
			cur.retired = true
			toClose = append(toClose, cur)
		}
		cur = prev
	}
	d.poolMu.Unlock()
	if len(toClose) > 0 {
		_ = d.finishClosing(toClose, 0)
	}
}

func (d *diskTorrent) releaseWriters() error {
	d.poolMu.Lock()
	var toClose []*pooledFile
	for index, h := range d.handles {
		if !h.writable {
			continue
		}
		delete(d.handles, index)
		d.lruRemoveLocked(h)
		h.retired = true
		if h.refs == 0 {
			toClose = append(toClose, h)
		} else {
			d.retiredOpen++
		}
	}
	d.poolMu.Unlock()

	err := d.finishClosing(toClose, 0)

	d.poolMu.Lock()
	for d.retiredOpen > 0 {
		d.poolCond.Wait()
	}
	d.poolMu.Unlock()
	return err
}

func (d *diskTorrent) releaseFiles() error {
	d.poolMu.Lock()
	var toClose []*pooledFile
	for index, h := range d.handles {
		delete(d.handles, index)
		d.lruRemoveLocked(h)
		h.retired = true
		if h.refs == 0 {
			toClose = append(toClose, h)
		} else {
			d.retiredOpen++
		}
	}
	d.poolMu.Unlock()

	err := d.finishClosing(toClose, 0)

	d.poolMu.Lock()
	for d.retiredOpen > 0 {
		d.poolCond.Wait()
	}
	d.poolMu.Unlock()
	return err
}

func (d *diskTorrent) openHandleCount() int {
	d.poolMu.Lock()
	defer d.poolMu.Unlock()
	return d.openCount
}

func (d *diskTorrent) Close() error {
	d.poolMu.Lock()
	if d.closed {
		for !d.rootClosed {
			d.poolCond.Wait()
		}
		d.poolMu.Unlock()
		return nil
	}
	d.closed = true
	var toClose []*pooledFile
	for index, h := range d.handles {
		delete(d.handles, index)
		d.lruRemoveLocked(h)
		h.retired = true
		if h.refs == 0 {
			toClose = append(toClose, h)
		} else {
			d.retiredOpen++
		}
	}
	d.poolCond.Broadcast()
	d.poolMu.Unlock()

	closeErr := d.finishClosing(toClose, 0)

	d.poolMu.Lock()
	for d.openCount > 0 || d.opening > 0 {
		d.poolCond.Wait()
	}
	d.poolMu.Unlock()

	rootErr := d.root.Close()

	d.poolMu.Lock()
	d.rootClosed = true
	d.poolCond.Broadcast()
	d.poolMu.Unlock()

	return errors.Join(closeErr, rootErr)
}

func (d *diskTorrent) syncFile(fileIndex int) error {
	d.poolMu.Lock()
	if d.closed {
		d.poolMu.Unlock()
		return os.ErrClosed
	}
	state := &d.fileSync[fileIndex]
	target := state.writeSeq
	for {
		if d.closed {
			d.poolMu.Unlock()
			return os.ErrClosed
		}
		if state.syncedSeq >= target {
			d.poolMu.Unlock()
			return nil
		}
		if state.syncInFlight {
			gen := state.syncGen
			covers := state.syncTargetSeq >= target
			for !d.closed && state.syncInFlight && state.syncGen == gen {
				d.poolCond.Wait()
			}
			if d.closed {
				d.poolMu.Unlock()
				return os.ErrClosed
			}
			if state.syncedSeq >= target {
				d.poolMu.Unlock()
				return nil
			}
			if covers && state.lastSyncErr != nil {
				err := state.lastSyncErr
				d.poolMu.Unlock()
				return err
			}
			continue
		}

		// Record the latest completed write sequence before Sync starts so any
		// write that finishes concurrently during Sync requires a follow-up Sync.
		syncSeq := state.writeSeq
		state.syncInFlight = true
		state.syncTargetSeq = syncSeq
		state.syncGen++
		state.lastSyncErr = nil
		syncHook := d.onSyncFile
		syncFn := d.syncFunc
		name := d.files[fileIndex].name
		d.poolMu.Unlock()

		h, err := d.acquireFile(fileIndex, true)
		if err == nil {
			if syncHook != nil {
				syncHook(name)
			}
			if syncFn != nil {
				err = syncFn(h.file, name)
			} else {
				err = h.file.Sync()
			}
			closeErr := d.releaseFile(h, false, err)
			err = errors.Join(err, closeErr)
		}

		d.poolMu.Lock()
		state.syncInFlight = false
		if err == nil {
			if syncSeq > state.syncedSeq {
				state.syncedSeq = syncSeq
			}
			state.lastSyncErr = nil
		} else {
			state.lastSyncErr = err
		}
		d.poolCond.Broadcast()
		if err != nil {
			d.poolMu.Unlock()
			return err
		}
		if state.syncedSeq >= target {
			d.poolMu.Unlock()
			return nil
		}
	}
}

func safeComponent(s string) error {
	if s == "" || s == "." || s == ".." || strings.ContainsAny(s, "/\\:\x00<>\"|?*") || strings.TrimRight(s, " .") != s {
		return fmt.Errorf("unsafe torrent path component %q", s)
	}
	stem := strings.ToUpper(strings.SplitN(s, ".", 2)[0])
	if stem == "CON" || stem == "PRN" || stem == "AUX" || stem == "NUL" || len(stem) == 4 && (strings.HasPrefix(stem, "COM") || strings.HasPrefix(stem, "LPT")) && stem[3] >= '0' && stem[3] <= '9' {
		return fmt.Errorf("reserved torrent path component %q", s)
	}
	return nil
}

func (d *diskTorrent) piece(p metainfo.Piece) storage.PieceImpl {
	return &diskPiece{diskTorrent: d, pieceInfo: p}
}

type diskPiece struct {
	*diskTorrent
	pieceInfo metainfo.Piece
}

func (p *diskPiece) ReadAt(b []byte, off int64) (int, error) {
	return p.transfer(b, off, false)
}

func (p *diskPiece) WriteAt(b []byte, off int64) (int, error) {
	n, err := p.transfer(b, off, true)
	if err != nil {
		p.failure.Store(&taskFailure{err})
	}
	return n, err
}

func firstFileForOffset(files []diskFile, pos int64) int {
	return sort.Search(len(files), func(i int) bool {
		return files[i].offset+files[i].length > pos
	})
}

func (p *diskPiece) transfer(b []byte, off int64, write bool) (int, error) {
	if off < 0 || off > p.pieceInfo.Length() {
		return 0, io.ErrUnexpectedEOF
	}
	truncated := int64(len(b)) > p.pieceInfo.Length()-off
	if truncated {
		if write {
			return 0, io.ErrShortWrite
		}
		b = b[:p.pieceInfo.Length()-off]
	}
	pos := p.pieceInfo.Offset() + off
	n := 0
	idx := firstFileForOffset(p.files, pos)
	for i := idx; i < len(p.files) && len(b) > 0; i++ {
		file := p.files[i]
		if file.offset > pos {
			break
		}
		if file.length == 0 {
			continue
		}
		chunk := b[:min(int64(len(b)), file.offset+file.length-pos)]
		h, err := p.acquireFile(i, write)
		if err != nil {
			return n, err
		}
		var count int
		if write {
			count, err = h.file.WriteAt(chunk, pos-file.offset)
		} else {
			count, err = h.file.ReadAt(chunk, pos-file.offset)
		}
		releaseErr := p.releaseFile(h, write && count > 0, err)
		err = errors.Join(err, releaseErr)
		n += count
		if err != nil {
			return n, err
		}
		pos += int64(count)
		b = b[count:]
	}
	if len(b) != 0 {
		return n, io.ErrUnexpectedEOF
	}
	if truncated {
		return n, io.EOF
	}
	return n, nil
}

func (p *diskPiece) key() metainfo.PieceKey {
	return metainfo.PieceKey{InfoHash: p.hash, Index: p.pieceInfo.Index()}
}

func (p *diskPiece) MarkComplete() (result error) {
	defer func() {
		if result != nil {
			p.failure.Store(&taskFailure{result})
		}
	}()
	// Persist content before publishing its completion checkpoint.
	start, end := p.pieceInfo.Offset(), p.pieceInfo.Offset()+p.pieceInfo.Length()
	idx := firstFileForOffset(p.files, start)
	for i := idx; i < len(p.files) && p.files[i].offset < end; i++ {
		if err := p.syncFile(i); err != nil {
			return err
		}
	}
	return p.completion.Set(p.key(), generics.Some(true))
}

func (p *diskPiece) MarkNotComplete() error {
	err := p.completion.Set(p.key(), generics.Some(false))
	if err != nil {
		p.failure.Store(&taskFailure{err})
	}
	return err
}

func (p *diskPiece) Completion() storage.Completion {
	c, err := p.completion.Get(p.key())
	c.Err = errors.Join(c.Err, err)
	if c.Err != nil {
		p.failure.Store(&taskFailure{c.Err})
	}
	return c
}
