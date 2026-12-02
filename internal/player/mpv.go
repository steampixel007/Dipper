package player

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os/exec"
	"sync"
	"time"
)

const (
	ipcConnectTimeout = 8 * time.Second
	ipcDialInterval   = 50 * time.Millisecond
)

type ipcMessage struct {
	Event string          `json:"event"`
	Name  string          `json:"name"`
	Data  json.RawMessage `json:"data"`
}

type trackConfig struct {
	FlushInterval time.Duration
	Now           func() time.Time
	OnProgress    func(Progress)
}

// Session tracks one live mpv/IINA playback process over JSON IPC.
type Session struct {
	mu          sync.Mutex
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
	return &Session{
		onProgress: onProgress,
		done:       make(chan struct{}),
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

func (s *Session) observe(name string, raw json.RawMessage, now time.Time, flushInterval time.Duration) {
	var force bool
	s.mu.Lock()
	switch name {
	case "time-pos":
		if val, ok := parseNonNullFloat(raw); ok && val >= 0 {
			s.pos = val
		}
	case "duration":
		if val, ok := parseNonNullFloat(raw); ok && val > 0 {
			s.dur = val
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
}

func (s *Session) emitIfNeeded(final bool, now time.Time) {
	s.mu.Lock()
	prog, ok := EffectiveProgress(s.pos, s.dur, s.eof)
	if !ok {
		s.mu.Unlock()
		return
	}
	prog.Final = final
	if !final && s.hasEmitted {
		sameWatched := prog.Watched == s.lastEmitted.Watched
		smallDelta := math.Abs(prog.PositionSec-s.lastEmitted.PositionSec) < 1.0
		if sameWatched && smallDelta {
			s.mu.Unlock()
			return
		}
	}
	if final && s.hasEmitted && prog.Watched == s.lastEmitted.Watched && math.Abs(prog.PositionSec-s.lastEmitted.PositionSec) < 0.5 && s.lastEmitted.Final {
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

func parseNonNullFloat(raw json.RawMessage) (float64, bool) {
	if len(raw) == 0 || string(raw) == "null" {
		return 0, false
	}
	var v float64
	if err := json.Unmarshal(raw, &v); err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return v, true
}

func parseNonNullBool(raw json.RawMessage) (bool, bool) {
	if len(raw) == 0 || string(raw) == "null" {
		return false, false
	}
	var v bool
	if err := json.Unmarshal(raw, &v); err != nil {
		return false, false
	}
	return v, true
}

func writeObserveCommands(w io.Writer) error {
	cmds := []string{
		`{"command":["observe_property",1,"time-pos"]}` + "\n",
		`{"command":["observe_property",2,"duration"]}` + "\n",
		`{"command":["observe_property",3,"pause"]}` + "\n",
		`{"command":["observe_property",4,"eof-reached"]}` + "\n",
	}
	for _, line := range cmds {
		if _, err := io.WriteString(w, line); err != nil {
			return err
		}
	}
	return nil
}

func trackIPC(ctx context.Context, conn io.ReadWriteCloser, sess *Session, cfg trackConfig) error {
	defer conn.Close()
	if cfg.FlushInterval <= 0 {
		cfg.FlushInterval = FlushInterval
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	stopClose := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stopClose()
	if err := writeObserveCommands(conn); err != nil {
		return err
	}
	scanner := bufio.NewScanner(conn)
	scanner.Buffer(make([]byte, 0, 16*1024), 256*1024)
	for scanner.Scan() {
		if ctx.Err() != nil {
			break
		}
		var msg ipcMessage
		if err := json.Unmarshal(scanner.Bytes(), &msg); err != nil {
			continue
		}
		if msg.Event == "property-change" {
			sess.observe(msg.Name, msg.Data, cfg.Now(), cfg.FlushInterval)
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
	if ctx == nil {
		ctx = context.Background()
	}
	sess := newSession(onProgress)
	m.register(sess)
	go func() {
		defer close(sess.done)
		defer m.unregister(sess)
		_ = trackIPC(ctx, conn, sess, trackConfig{
			FlushInterval: FlushInterval,
			OnProgress:    onProgress,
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

	sess := newSession(opts.OnProgress)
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
				FlushInterval: FlushInterval,
				OnProgress:    opts.OnProgress,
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
