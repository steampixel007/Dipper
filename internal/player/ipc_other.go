//go:build !windows

package player

import (
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
)

func platformCandidates() []string {
	if runtime.GOOS == "darwin" {
		return []string{
			"/opt/homebrew/bin/mpv",
			"/usr/local/bin/mpv",
			"/Applications/mpv.app/Contents/MacOS/mpv",
			"/Applications/IINA.app/Contents/MacOS/iina-cli",
		}
	}
	return []string{
		"/usr/bin/mpv",
		"/usr/local/bin/mpv",
	}
}

func newIPCPath(sessionID string) string {
	return filepath.Join(os.TempDir(), "dipper-mpv-"+sessionID+".sock")
}

func dialIPC(ctx context.Context, path string) (io.ReadWriteCloser, error) {
	var d net.Dialer
	return d.DialContext(ctx, "unix", path)
}

func cleanupIPC(path string) {
	if path != "" {
		_ = os.Remove(path)
	}
}
