package player

import (
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const (
	ModeAuto   = "auto"
	ModeMPV    = "mpv"
	ModeSystem = "system"

	MinResumeSec        = 5.0
	ResumeBacktrackSec  = 3.0
	WatchedRatio        = 0.90
	WatchedRemainingSec = 90.0
	MinLongEpisodeSec   = 300.0
	FlushInterval       = 5 * time.Second
)

type Kind string

const (
	KindNone Kind = ""
	KindMPV  Kind = "mpv"
	KindIINA Kind = "iina"
)

type Detected struct {
	Kind Kind
	Path string
	Auto bool
}

type Progress struct {
	FilePath    string
	PositionSec float64
	DurationSec float64
	Watched     bool
	Final       bool
}

type LaunchOptions struct {
	FilePath  string
	ResumeSec float64
	// Playlist holds an optional ordered list of video paths for the session.
	// When it contains FilePath alongside other entries, Dipper populates the
	// player's playlist over IPC so previous/next switching stays in-session.
	Playlist []string
	// ResumeForFile optionally returns the saved resume position (in seconds)
	// when the player switches to another file within the same session.
	ResumeForFile func(filePath string) float64
	OnProgress    func(Progress)
	OnExit        func(error)
}

func NormalizeMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case ModeMPV:
		return ModeMPV
	case ModeSystem:
		return ModeSystem
	default:
		return ModeAuto
	}
}

func InferKind(binPath string) Kind {
	base := strings.ToLower(filepath.Base(strings.TrimSpace(binPath)))
	if base == "" {
		return KindNone
	}
	if strings.Contains(base, "iina") {
		return KindIINA
	}
	return KindMPV
}

// Detect locates a supported external player according to mode and an optional
// user-selected binary path. ModeSystem always returns KindNone so callers fall
// back to the operating system's default player.
func Detect(mode, customPath string) Detected {
	return detectWithLazyCandidates(mode, customPath, exec.LookPath, isExecutableFile, platformCandidates)
}

func detectWith(mode, customPath string, lookPath func(string) (string, error), exists func(string) bool, candidates []string) Detected {
	return detectWithLazyCandidates(mode, customPath, lookPath, exists, func() []string { return candidates })
}

func detectWithLazyCandidates(mode, customPath string, lookPath func(string) (string, error), exists func(string) bool, candidatesFn func() []string) Detected {
	norm := NormalizeMode(mode)
	if norm == ModeSystem {
		return Detected{}
	}
	trimmed := strings.TrimSpace(customPath)
	if trimmed != "" {
		if exists(trimmed) {
			return Detected{Kind: InferKind(trimmed), Path: trimmed}
		}
		if resolved, err := lookPath(trimmed); err == nil && exists(resolved) {
			return Detected{Kind: InferKind(resolved), Path: resolved}
		}
		if norm == ModeMPV {
			return Detected{}
		}
	}
	for _, name := range lookupNames() {
		if resolved, err := lookPath(name); err == nil && exists(resolved) {
			return Detected{Kind: InferKind(resolved), Path: resolved, Auto: true}
		}
	}
	if candidatesFn != nil {
		for _, candidate := range candidatesFn() {
			if candidate != "" && exists(candidate) {
				return Detected{Kind: InferKind(candidate), Path: candidate, Auto: true}
			}
		}
	}
	return Detected{}
}

func lookupNames() []string {
	if runtime.GOOS == "darwin" {
		return []string{"mpv", "iina-cli"}
	}
	return []string{"mpv"}
}

func isExecutableFile(path string) bool {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return false
	}
	return true
}

// CanonicalPathKey normalizes a local file path for cross-platform equality
// checks between Dipper's download library and paths reported by mpv/IINA.
func CanonicalPathKey(path string) string {
	trimmed := strings.TrimSpace(path)
	if trimmed == "" {
		return ""
	}
	cleaned := filepath.Clean(trimmed)
	if abs, err := filepath.Abs(cleaned); err == nil {
		cleaned = abs
	}
	if resolved, err := filepath.EvalSymlinks(cleaned); err == nil {
		cleaned = resolved
	}
	key := filepath.ToSlash(cleaned)
	if runtime.GOOS == "windows" {
		key = strings.ToLower(key)
	}
	return key
}

// ResumeStart computes the seek target passed to the player, rewinding a few
// seconds for conversational context when resuming mid-episode.
func ResumeStart(positionSec float64) float64 {
	if math.IsNaN(positionSec) || math.IsInf(positionSec, 0) || positionSec < MinResumeSec {
		return 0
	}
	start := positionSec - ResumeBacktrackSec
	if start < 0 {
		return 0
	}
	return start
}

// IsWatched reports whether the observed position qualifies as finished.
func IsWatched(positionSec, durationSec float64, eof bool) bool {
	if eof {
		return true
	}
	if durationSec <= 0 || positionSec <= 0 {
		return false
	}
	if positionSec/durationSec >= WatchedRatio {
		return true
	}
	if durationSec >= MinLongEpisodeSec && durationSec-positionSec <= WatchedRemainingSec {
		return true
	}
	return false
}

// EffectiveProgress converts raw playback telemetry into a durable update.
// Returns ok=false when the user barely opened the file (< MinResumeSec) and
// has not reached the watched threshold.
func EffectiveProgress(positionSec, durationSec float64, eof bool) (Progress, bool) {
	if math.IsNaN(positionSec) || math.IsInf(positionSec, 0) || positionSec < 0 {
		positionSec = 0
	}
	if math.IsNaN(durationSec) || math.IsInf(durationSec, 0) || durationSec < 0 {
		durationSec = 0
	}
	if IsWatched(positionSec, durationSec, eof) {
		return Progress{PositionSec: 0, DurationSec: durationSec, Watched: true}, true
	}
	if positionSec < MinResumeSec {
		return Progress{}, false
	}
	return Progress{PositionSec: positionSec, DurationSec: durationSec, Watched: false}, true
}

// BuildArgs returns the CLI arguments for launching mpv or iina-cli with JSON
// IPC enabled and optional second-level resume.
func BuildArgs(kind Kind, ipcPath string, opts LaunchOptions) []string {
	start := ResumeStart(opts.ResumeSec)
	if kind == KindIINA {
		args := []string{
			"--keep-running",
			"--mpv-input-ipc-server=" + ipcPath,
			"--mpv-save-position-on-quit=no",
		}
		if start > 0 {
			args = append(args, fmt.Sprintf("--mpv-start=%.1f", start))
		}
		return append(args, "--", opts.FilePath)
	}
	args := []string{
		"--input-ipc-server=" + ipcPath,
		"--save-position-on-quit=no",
		"--force-window=yes",
	}
	if len(opts.Playlist) > 1 {
		args = append(args, "--script-opt=autoload-disabled=yes")
	}
	if start > 0 {
		args = append(args, fmt.Sprintf("--start=%.1f", start))
	}
	return append(args, "--", opts.FilePath)
}
