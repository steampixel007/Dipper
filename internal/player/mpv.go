package player

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/url"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	ipcConnectTimeout = 8 * time.Second
	ipcDialInterval   = 50 * time.Millisecond
)

var observeProperties = []string{
	"time-pos",
	"duration",
	"pause",
	"eof-reached",
	"path",
	"working-directory",
}

type ipcMessage struct {
	Event  string          `json:"event"`
	Name   string          `json:"name"`
	Data   json.RawMessage `json:"data"`
	Reason string          `json:"reason"`
}

type trackConfig struct {
	FlushInterval    time.Duration
	Now              func() time.Time
	OnProgress       func(Progress)
	InitialPath      string
	ClearStartOnLoad bool
	Playlist         []string
	ResumeForFile    func(string) float64
}

// Session tracks one live mpv/IINA playback process over JSON IPC.
type Session struct {
	mu          sync.Mutex
	filePath    string
	filePathKey string
	rawPath     string
	workingDir  string
	pos         float64
	dur         float64
	eof         bool
	hasEmitted  bool
	lastEmitted Progress
	lastFlush   time.Time
	onProgress  func(Progress)
	done        chan struct{}
}

func newSession(onProgress func(Progress)) *Session {
	return newSessionForFile("", onProgress)
}

func newSessionForFile(initialPath string, onProgress func(Progress)) *Session {
	resolved := resolvePlayerPath("", initialPath)
	return &Session{
		filePath:    resolved,
		filePathKey: CanonicalPathKey(resolved),
		rawPath:     strings.TrimSpace(initialPath),
		onProgress:  onProgress,
		done:        make(chan struct{}),
	}
}

// Done is closed once the playback process and IPC reader have finished.
func (s *Session) Done() <-chan struct{} {
	return s.done
}

// Flush immediately reports the latest valid in-memory playback position if it
// differs from the last emitted value. Safe to call during application exit
// without terminating the external player window.
func (s *Session) Flush() {
	s.emitIfNeeded(true, time.Now())
}

func (s *Session) currentFilePath() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.filePath
}

func (s *Session) setWorkingDir(dir string) {
	trimmed := strings.TrimSpace(dir)
	if trimmed == "" {
		return
	}
	s.mu.Lock()
	s.workingDir = trimmed
	if s.rawPath != "" && !filepath.IsAbs(s.rawPath) {
		s.filePath = resolvePlayerPath(trimmed, s.rawPath)
		s.filePathKey = CanonicalPathKey(s.filePath)
	}
	s.mu.Unlock()
}

// observePath updates the active file path. When mpv switches to a different
// file without a preceding end-file event, the previous file's progress is
// flushed and reset before recording telemetry for the new file.
func (s *Session) observePath(rawPath string, now time.Time) bool {
	trimmed := strings.TrimSpace(rawPath)
	if trimmed == "" {
		return false
	}
	s.mu.Lock()
	resolved := resolvePlayerPath(s.workingDir, trimmed)
	if resolved == "" {
		s.mu.Unlock()
		return false
	}
	prevPath := s.filePath
	resolvedKey := CanonicalPathKey(resolved)
	same := prevPath == "" || s.filePathKey == resolvedKey
	if same {
		s.rawPath = trimmed
		s.filePath = resolved
		s.filePathKey = resolvedKey
		s.mu.Unlock()
		return false
	}
	s.mu.Unlock()

	s.emitIfNeeded(true, now)

	s.mu.Lock()
	s.resetPlaybackLocked()
	s.rawPath = trimmed
	s.filePath = resolved
	s.filePathKey = resolvedKey
	s.mu.Unlock()
	return true
}

func (s *Session) endFile(eof bool, now time.Time) {
	if eof {
		s.mu.Lock()
		s.eof = true
		s.mu.Unlock()
	}
	s.emitIfNeeded(true, now)
	s.mu.Lock()
	s.resetPlaybackLocked()
	s.mu.Unlock()
}

func (s *Session) resetPlaybackLocked() {
	s.pos = 0
	s.dur = 0
	s.eof = false
	s.hasEmitted = false
	s.lastEmitted = Progress{}
	s.lastFlush = time.Time{}
}

func (s *Session) observe(name string, raw json.RawMessage, now time.Time, flushInterval time.Duration) bool {
	var force bool
	var validPlayback bool
	s.mu.Lock()
	switch name {
	case "time-pos":
		if val, ok := parseNonNullFloat(raw); ok && val >= 0 {
			s.pos = val
			validPlayback = true
		}
	case "duration":
		if val, ok := parseNonNullFloat(raw); ok && val > 0 {
			s.dur = val
			validPlayback = true
		}
	case "eof-reached":
		if b, ok := parseNonNullBool(raw); ok && b {
			s.eof = true
			force = true
		}
	case "pause":
		if b, ok := parseNonNullBool(raw); ok && b {
			force = true
		}
	}
	shouldThrottleEmit := !force && (s.lastFlush.IsZero() || now.Sub(s.lastFlush) >= flushInterval)
	s.mu.Unlock()

	if force || shouldThrottleEmit {
		s.emitIfNeeded(force, now)
	}
	return validPlayback
}

func (s *Session) emitIfNeeded(final bool, now time.Time) {
	s.mu.Lock()
	prog, ok := EffectiveProgress(s.pos, s.dur, s.eof)
	if !ok {
		s.mu.Unlock()
		return
	}
	prog.FilePath = s.filePath
	prog.Final = final
	if !final && s.hasEmitted {
		sameFile := prog.FilePath == s.lastEmitted.FilePath
		sameWatched := prog.Watched == s.lastEmitted.Watched
		smallDelta := math.Abs(prog.PositionSec-s.lastEmitted.PositionSec) < 1.0
		if sameFile && sameWatched && smallDelta {
			s.mu.Unlock()
			return
		}
	}
	if final && s.hasEmitted && prog.FilePath == s.lastEmitted.FilePath && prog.Watched == s.lastEmitted.Watched && math.Abs(prog.PositionSec-s.lastEmitted.PositionSec) < 0.5 && s.lastEmitted.Final {
		s.mu.Unlock()
		return
	}
	s.hasEmitted = true
	s.lastEmitted = prog
	s.lastFlush = now
	cb := s.onProgress
	s.mu.Unlock()

	if cb != nil {
		cb(prog)
	}
}

var (
	jsonNullBytes  = []byte("null")
	jsonTrueBytes  = []byte("true")
	jsonFalseBytes = []byte("false")
	jsonEventKey   = []byte(`"event"`)
)

func parseNonNullFloat(raw json.RawMessage) (float64, bool) {
	b := bytes.TrimSpace(raw)
	if len(b) == 0 || bytes.Equal(b, jsonNullBytes) {
		return 0, false
	}
	// JSON numbers start with '-' or '0'..'9' and never contain '_' or hex.
	c := b[0]
	if c != '-' && (c < '0' || c > '9') {
		return 0, false
	}
	for i := 1; i < len(b); i++ {
		if b[i] == '_' || b[i] == 'x' || b[i] == 'X' {
			return 0, false
		}
	}
	v, err := strconv.ParseFloat(string(b), 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return v, true
}

func parseNonNullBool(raw json.RawMessage) (bool, bool) {
	b := bytes.TrimSpace(raw)
	if bytes.Equal(b, jsonTrueBytes) {
		return true, true
	}
	if bytes.Equal(b, jsonFalseBytes) {
		return false, true
	}
	return false, false
}

func parseNonNullString(raw json.RawMessage) (string, bool) {
	b := bytes.TrimSpace(raw)
	if len(b) < 2 || b[0] != '"' {
		return "", false
	}
	var v string
	if err := json.Unmarshal(b, &v); err != nil {
		return "", false
	}
	return v, true
}

func resolvePlayerPath(workingDir, rawPath string) string {
	p := strings.TrimSpace(rawPath)
	if p == "" {
		return ""
	}
	if strings.HasPrefix(p, "file://") {
		if u, err := url.Parse(p); err == nil && u.Path != "" {
			p = u.Path
			if runtime.GOOS == "windows" && len(p) >= 3 && p[0] == '/' && p[2] == ':' {
				p = p[1:]
			}
		}
	} else if strings.Contains(p, "://") {
		return p
	}
	if !filepath.IsAbs(p) && strings.TrimSpace(workingDir) != "" {
		p = filepath.Join(strings.TrimSpace(workingDir), p)
	}
	return filepath.Clean(p)
}

func encodeIPCCommand(args ...any) (string, error) {
	b, err := json.Marshal(struct {
		Command []any `json:"command"`
	}{Command: args})
	if err != nil {
		return "", err
	}
	return string(b) + "\n", nil
}

// ipcWriter drains outbound JSON IPC commands on its own goroutine so writing
// playlist or seek commands never stalls the inbound event scanner on a full
// pipe buffer.
type ipcWriter struct {
	mu     sync.Mutex
	cond   *sync.Cond
	queue  []string
	closed bool
	done   chan struct{}
}

func newIPCWriter(w io.Writer) *ipcWriter {
	iw := &ipcWriter{
		done: make(chan struct{}),
	}
	iw.cond = sync.NewCond(&iw.mu)
	go iw.run(w)
	return iw
}

func (iw *ipcWriter) send(args ...any) {
	line, err := encodeIPCCommand(args...)
	if err != nil {
		return
	}
	iw.mu.Lock()
	if !iw.closed {
		iw.queue = append(iw.queue, line)
		iw.cond.Signal()
	}
	iw.mu.Unlock()
}

func (iw *ipcWriter) close() {
	iw.mu.Lock()
	iw.closed = true
	iw.cond.Broadcast()
	iw.mu.Unlock()
	<-iw.done
}

func (iw *ipcWriter) run(w io.Writer) {
	defer close(iw.done)
	for {
		iw.mu.Lock()
		for len(iw.queue) == 0 && !iw.closed {
			iw.cond.Wait()
		}
		if len(iw.queue) == 0 && iw.closed {
			iw.mu.Unlock()
			return
		}
		batch := iw.queue
		iw.queue = nil
		iw.mu.Unlock()

		if len(batch) == 1 {
			if _, err := io.WriteString(w, batch[0]); err != nil {
				return
			}
			continue
		}
		total := 0
		for _, line := range batch {
			total += len(line)
		}
		var combined strings.Builder
		combined.Grow(total)
		for _, line := range batch {
			combined.WriteString(line)
		}
		if _, err := io.WriteString(w, combined.String()); err != nil {
			return
		}
	}
}

func enqueueObserveCommands(w *ipcWriter) {
	for i, prop := range observeProperties {
		w.send("observe_property", i+1, prop)
	}
}

func playlistAdditions(initialPath string, playlist []string) (after []string, before []string) {
	if len(playlist) <= 1 || strings.TrimSpace(initialPath) == "" {
		return nil, nil
	}
	initKey := CanonicalPathKey(initialPath)
	seen := make(map[string]bool, len(playlist))
	dedup := make([]string, 0, len(playlist))
	startIdx := -1
	for _, raw := range playlist {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		key := CanonicalPathKey(trimmed)
		if seen[key] {
			continue
		}
		seen[key] = true
		if key == initKey {
			startIdx = len(dedup)
		}
		dedup = append(dedup, trimmed)
	}
	if startIdx < 0 || len(dedup) <= 1 {
		return nil, nil
	}
	return dedup[startIdx+1:], dedup[:startIdx]
}

// enqueuePlaylistCommands appends episodes after the initial file, then appends
// prior episodes and moves each into its ordered slot before the active item so
// previous/next navigation works across older mpv releases and IINA alike.
func enqueuePlaylistCommands(w *ipcWriter, initialPath string, playlist []string) {
	after, before := playlistAdditions(initialPath, playlist)
	for _, p := range after {
		w.send("loadfile", p, "append")
	}
	baseLen := 1 + len(after)
	for i, p := range before {
		w.send("loadfile", p, "append")
		w.send("playlist-move", baseLen+i, i)
	}
}

func trackIPC(ctx context.Context, conn io.ReadWriteCloser, sess *Session, cfg trackConfig) error {
	if cfg.FlushInterval <= 0 {
		cfg.FlushInterval = FlushInterval
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	writer := newIPCWriter(conn)
	defer func() {
		_ = conn.Close()
		writer.close()
	}()
	stopClose := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stopClose()

	enqueueObserveCommands(writer)

	initialPath := cfg.InitialPath
	if initialPath == "" {
		initialPath = sess.currentFilePath()
	}
	initialReady := false
	startCleared := !cfg.ClearStartOnLoad
	playlistSent := len(cfg.Playlist) <= 1
	switched := false
	resumedCurrentFile := false

	clearStart := func() {
		if !startCleared {
			startCleared = true
			writer.send("set_property", "start", "none")
		}
	}
	markInitialReady := func() {
		if initialReady {
			return
		}
		initialReady = true
		clearStart()
		if !playlistSent {
			playlistSent = true
			enqueuePlaylistCommands(writer, initialPath, cfg.Playlist)
		}
	}
	maybeResumeSwitched := func() {
		if !switched || resumedCurrentFile {
			return
		}
		resumedCurrentFile = true
		if cfg.ResumeForFile == nil {
			return
		}
		currentPath := sess.currentFilePath()
		if currentPath == "" {
			return
		}
		resumeSec := cfg.ResumeForFile(currentPath)
		if target := ResumeStart(resumeSec); target > 0 {
			writer.send("seek", math.Round(target*10)/10, "absolute")
		}
	}

	scanner := bufio.NewScanner(conn)
	scanner.Buffer(make([]byte, 0, 16*1024), 256*1024)
	for scanner.Scan() {
		if ctx.Err() != nil {
			break
		}
		line := scanner.Bytes()
		if !bytes.Contains(line, jsonEventKey) {
			continue
		}
		var msg ipcMessage
		if err := json.Unmarshal(line, &msg); err != nil {
			continue
		}
		switch msg.Event {
		case "property-change":
			switch msg.Name {
			case "working-directory":
				if dir, ok := parseNonNullString(msg.Data); ok {
					sess.setWorkingDir(dir)
				}
			case "path":
				if rawPath, ok := parseNonNullString(msg.Data); ok {
					if sess.observePath(rawPath, cfg.Now()) {
						switched = true
						resumedCurrentFile = false
						clearStart()
					}
				}
			default:
				if sess.observe(msg.Name, msg.Data, cfg.Now(), cfg.FlushInterval) {
					markInitialReady()
				}
			}
		case "start-file":
			if initialReady {
				switched = true
				resumedCurrentFile = false
				clearStart()
			}
		case "file-loaded":
			if !initialReady {
				markInitialReady()
			} else {
				maybeResumeSwitched()
			}
		case "end-file":
			clearStart()
			sess.endFile(msg.Reason == "eof", cfg.Now())
			markInitialReady()
			switched = true
			resumedCurrentFile = false
		}
	}
	sess.emitIfNeeded(true, cfg.Now())
	if ctx.Err() != nil {
		return nil
	}
	return scanner.Err()
}

// Manager coordinates active mpv/IINA playback sessions so application shutdown
// can flush any unthrottled progress cleanly without killing player windows.
type Manager struct {
	mu       sync.Mutex
	sessions map[*Session]struct{}
	dial     func(context.Context, string) (io.ReadWriteCloser, error)
}

func NewManager() *Manager {
	return &Manager{
		sessions: make(map[*Session]struct{}),
		dial:     dialIPC,
	}
}

func (m *Manager) register(s *Session) {
	m.mu.Lock()
	m.sessions[s] = struct{}{}
	m.mu.Unlock()
}

func (m *Manager) unregister(s *Session) {
	m.mu.Lock()
	delete(m.sessions, s)
	m.mu.Unlock()
}

// FlushAll synchronously emits the latest observed playback position for every
// running session.
func (m *Manager) FlushAll() {
	m.mu.Lock()
	active := make([]*Session, 0, len(m.sessions))
	for s := range m.sessions {
		active = append(active, s)
	}
	m.mu.Unlock()
	for _, s := range active {
		s.Flush()
	}
}

func randomSessionID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b[:])
}

// TrackConn attaches an already-connected IPC stream to the manager so callers
// and tests can observe live progress and flush it on shutdown without spawning
// an external binary.
func (m *Manager) TrackConn(ctx context.Context, conn io.ReadWriteCloser, onProgress func(Progress)) *Session {
	return m.TrackConnWithOptions(ctx, conn, LaunchOptions{OnProgress: onProgress})
}

// TrackConnWithOptions attaches an already-connected IPC stream with full
// playlist and resume options.
func (m *Manager) TrackConnWithOptions(ctx context.Context, conn io.ReadWriteCloser, opts LaunchOptions) *Session {
	if ctx == nil {
		ctx = context.Background()
	}
	sess := newSessionForFile(opts.FilePath, opts.OnProgress)
	m.register(sess)
	go func() {
		defer close(sess.done)
		defer m.unregister(sess)
		_ = trackIPC(ctx, conn, sess, trackConfig{
			FlushInterval:    FlushInterval,
			OnProgress:       opts.OnProgress,
			InitialPath:      opts.FilePath,
			ClearStartOnLoad: ResumeStart(opts.ResumeSec) > 0,
			Playlist:         opts.Playlist,
			ResumeForFile:    opts.ResumeForFile,
		})
	}()
	return sess
}

// Launch starts the detected external player for opts.FilePath and attaches a
// background IPC tracker to report playback progress.
func (m *Manager) Launch(ctx context.Context, target Detected, opts LaunchOptions) (*Session, error) {
	if target.Kind == KindNone || target.Path == "" {
		return nil, errors.New("player not configured")
	}
	if opts.FilePath == "" {
		return nil, errors.New("empty video file path")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ipcPath := newIPCPath(randomSessionID())
	args := BuildArgs(target.Kind, ipcPath, opts.FilePath, opts.ResumeSec)
	cmd := exec.Command(target.Path, args...)
	if err := cmd.Start(); err != nil {
		cleanupIPC(ipcPath)
		return nil, fmt.Errorf("启动播放器失败：%w", err)
	}

	sess := newSessionForFile(opts.FilePath, opts.OnProgress)
	m.register(sess)

	procDone := make(chan struct{})
	var procErr error
	go func() {
		procErr = cmd.Wait()
		close(procDone)
	}()

	go func() {
		defer close(sess.done)
		defer m.unregister(sess)
		defer cleanupIPC(ipcPath)

		conn := m.waitForIPC(ctx, ipcPath, procDone)
		if conn != nil {
			_ = trackIPC(ctx, conn, sess, trackConfig{
				FlushInterval:    FlushInterval,
				OnProgress:       opts.OnProgress,
				InitialPath:      opts.FilePath,
				ClearStartOnLoad: ResumeStart(opts.ResumeSec) > 0,
				Playlist:         opts.Playlist,
				ResumeForFile:    opts.ResumeForFile,
			})
		}
		var waitErr error
		select {
		case <-procDone:
			waitErr = procErr
		case <-ctx.Done():
			sess.Flush()
		}
		if opts.OnExit != nil {
			opts.OnExit(waitErr)
		}
	}()

	return sess, nil
}

func (m *Manager) waitForIPC(ctx context.Context, ipcPath string, procDone <-chan struct{}) io.ReadWriteCloser {
	dial := m.dial
	if dial == nil {
		dial = dialIPC
	}
	deadline := time.NewTimer(ipcConnectTimeout)
	defer deadline.Stop()
	ticker := time.NewTicker(ipcDialInterval)
	defer ticker.Stop()

	for {
		conn, err := dial(ctx, ipcPath)
		if err == nil {
			return conn
		}
		select {
		case <-ctx.Done():
			return nil
		case <-procDone:
			return nil
		case <-deadline.C:
			return nil
		case <-ticker.C:
		}
	}
}
