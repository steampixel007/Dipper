package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/steampixel007/Dipper/internal/proxy"
)

type softwareUpdaterFixture struct {
	enabled bool
	check   func(context.Context) (*softwareRelease, error)
}

func (f softwareUpdaterFixture) Enabled() bool { return f.enabled }

func (f softwareUpdaterFixture) Check(ctx context.Context) (*softwareRelease, error) {
	if f.check == nil {
		return nil, nil
	}
	return f.check(ctx)
}

func softwareTestRelease() softwareRelease {
	return softwareRelease{
		Version: "9.0.0",
		Notes:   "## 更新内容\n\n- 支持签名增量更新\n- 查看 [发布页](https://example.com/release) 或跳转 [细节](#details)\n\n### 细节 {#details}\n\n![忽略远端图片](https://127.0.0.1:1/never-fetched.png)",
	}
}

func softwareFixture(t *testing.T) (*State, *ui.Tester, chan func()) {
	t.Helper()
	s := uiFixture(t, "settings")
	s.Platform = "windows"
	ctx, cancel := context.WithCancel(context.Background())
	s.Ctx = ctx
	queue := make(chan func(), 32)
	s.Update = func(fn func()) { queue <- fn }
	tt := newTestUI(t, func(c *ui.Context) {
		if !s.SoftwareUpdate.Dialog {
			s.softwareUpdateSettings(c)
		}
		s.softwareUpdateDialog(c)
	}, 1320, 860)
	t.Cleanup(func() {
		s.abortSoftwareUpdate()
		cancel()
	})
	return s, tt, queue
}

func softwareApply(t *testing.T, tt *ui.Tester, queue chan func()) {
	t.Helper()
	select {
	case fn := <-queue:
		fn()
		tt.Frame()
	case <-time.After(5 * time.Second):
		t.Fatal("software operation did not post its UI result")
	}
}

func softwareDrain(t *testing.T, tt *ui.Tester, queue chan func(), done func() bool) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for !done() {
		select {
		case fn := <-queue:
			fn()
			tt.Frame()
		case <-deadline:
			t.Fatal("timed out waiting for software update state")
		}
	}
}

func TestUISoftwareUpdateCheckDownloadAndRelaunch(t *testing.T) {
	oldVersion := version
	version = "0.5.0"
	t.Cleanup(func() { version = oldVersion })

	s, tt, queue := softwareFixture(t)
	var relaunched atomic.Int32
	var openedURL string
	s.Relaunch = func() { relaunched.Add(1) }
	s.OpenURL = func(raw string) { openedURL = raw }

	installStarted := make(chan struct{}, 1)
	finishInstall := make(chan struct{})
	s.SoftwareUpdater = softwareUpdaterFixture{
		enabled: true,
		check: func(context.Context) (*softwareRelease, error) {
			rel := softwareTestRelease()
			rel.Install = func(ctx context.Context, progress func(downloaded, total int64)) error {
				installStarted <- struct{}{}
				progress(50, 100)
				<-finishInstall
				progress(100, 100)
				return nil
			}
			return &rel, nil
		},
	}

	uiClick(t, tt, softwareText.check)
	softwareApply(t, tt, queue)
	if !s.SoftwareUpdate.Available || displayVersionTag(s.SoftwareUpdate.Release.Version) != "v9.0.0" {
		t.Fatalf("unexpected check state: %+v", s.SoftwareUpdate)
	}
	uiRequireText(t, tt, "v9.0.0", "更新内容", "支持签名增量更新", softwareText.download)

	// External Markdown link routes through OpenURL, and #anchor updates Anchor in place.
	s.softwareNotesMarkdown.OnLink("https://example.com/release")
	if openedURL != "https://example.com/release" {
		t.Fatalf("external link opened %q, want https://example.com/release", openedURL)
	}
	s.softwareNotesMarkdown.OnLink("#details")
	if s.softwareNotesMarkdown.Anchor != "#details" {
		t.Fatalf("anchor = %q, want #details", s.softwareNotesMarkdown.Anchor)
	}

	// Start download & install.
	uiClick(t, tt, softwareText.download)
	<-installStarted
	softwareDrain(t, tt, queue, func() bool { return s.SoftwareUpdate.Progress == 50 && s.SoftwareUpdate.Total == 100 })
	if !s.SoftwareUpdate.Busy {
		t.Fatal("expected busy state while installing")
	}

	close(finishInstall)
	softwareDrain(t, tt, queue, func() bool { return !s.SoftwareUpdate.Busy })
	if !s.SoftwareUpdate.Installed {
		t.Fatalf("expected installed state after Install succeeded: %+v", s.SoftwareUpdate)
	}
	uiRequireText(t, tt, softwareText.install, softwareText.ready)

	// Clicking 重启更新 saves preferences and calls Relaunch.
	uiClick(t, tt, softwareText.install)
	if relaunched.Load() != 1 {
		t.Fatalf("relaunch count = %d, want 1", relaunched.Load())
	}
}

func TestUISoftwareUpdateAutoCheckThrottleAndAutoDownload(t *testing.T) {
	oldVersion := version
	version = "0.5.0"
	t.Cleanup(func() { version = oldVersion })

	s := uiFixture(t, "browse")
	ctx, cancel := context.WithCancel(context.Background())
	s.Ctx = ctx
	queue := make(chan func(), 32)
	s.Update = func(fn func()) { queue <- fn }
	var checks, installs, relaunched atomic.Int32
	s.Relaunch = func() { relaunched.Add(1) }
	s.SoftwareAuto = true
	s.SoftwareAutoDownload = true
	s.SoftwareUpdater = softwareUpdaterFixture{
		enabled: true,
		check: func(context.Context) (*softwareRelease, error) {
			checks.Add(1)
			rel := softwareTestRelease()
			rel.Install = func(ctx context.Context, progress func(int64, int64)) error {
				installs.Add(1)
				progress(100, 100)
				return nil
			}
			return &rel, nil
		},
	}
	tt := newTestUI(t, s.view, 1320, 860)
	t.Cleanup(func() {
		s.abortSoftwareUpdate()
		cancel()
	})

	// First startup check discovers v9.0.0 and installs it in the background without opening the dialog.
	s.startAutomaticSoftwareCheck()
	softwareDrain(t, tt, queue, func() bool { return s.SoftwareUpdate.Installed && !s.SoftwareUpdate.Busy })
	if checks.Load() != 1 || installs.Load() != 1 {
		t.Fatalf("expected 1 check and 1 install, got checks=%d installs=%d", checks.Load(), installs.Load())
	}
	if s.SoftwareUpdate.Dialog {
		t.Fatal("background auto-download unexpectedly opened the update dialog")
	}
	if s.SoftwareCheckedAt.IsZero() {
		t.Fatal("expected SoftwareCheckedAt to be persisted")
	}

	// Ready notice appears in the top bar and triggers relaunch directly when clicked.
	restartLabel := fmt.Sprintf(softwareText.downloadedRestart, "v9.0.0")
	uiRequireText(t, tt, restartLabel, softwareText.notes)
	uiClick(t, tt, restartLabel)
	if relaunched.Load() != 1 {
		t.Fatalf("clicking ready banner relaunched %d times, want 1", relaunched.Load())
	}

	// Within 24h, a fresh state with saved preferences skips the automatic check.
	s.SoftwareUpdate = softwareUpdate{}
	s.startAutomaticSoftwareCheck()
	if checks.Load() != 1 {
		t.Fatalf("24h throttle did not skip repeat automatic check: checks=%d", checks.Load())
	}
}

func TestUISoftwareUpdateCancelAndStaleRevision(t *testing.T) {
	oldVersion := version
	version = "0.5.0"
	t.Cleanup(func() { version = oldVersion })

	s, tt, queue := softwareFixture(t)
	started := make(chan struct{}, 1)
	canceled := make(chan struct{}, 1)
	s.SoftwareUpdater = softwareUpdaterFixture{
		enabled: true,
		check: func(context.Context) (*softwareRelease, error) {
			rel := softwareTestRelease()
			rel.Install = func(ctx context.Context, _ func(int64, int64)) error {
				started <- struct{}{}
				<-ctx.Done()
				canceled <- struct{}{}
				return ctx.Err()
			}
			return &rel, nil
		},
	}

	uiClick(t, tt, softwareText.check)
	softwareApply(t, tt, queue)
	uiClick(t, tt, softwareText.download)
	<-started

	uiClick(t, tt, softwareText.cancel)
	<-canceled
	if s.SoftwareUpdate.Busy || s.SoftwareUpdate.Installed || s.SoftwareUpdate.Status != softwareText.cancelled {
		t.Fatalf("unexpected state after cancel: %+v", s.SoftwareUpdate)
	}
	// Drain any stale callback posted by the canceled goroutine and verify it does not overwrite state.
	for len(queue) > 0 {
		(<-queue)()
	}
	tt.Frame()
	if s.SoftwareUpdate.Error != "" || s.SoftwareUpdate.Status != softwareText.cancelled {
		t.Fatalf("stale canceled callback mutated state: %+v", s.SoftwareUpdate)
	}
}

func TestUISoftwareUpdateRelaunchSaveVetoRestoresWindow(t *testing.T) {
	s, tt, queue := softwareFixture(t)
	// Point ConfigDir at a file so savePreferences fails and vetoes relaunch.
	blocker := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(blocker, []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	s.ConfigDir = blocker
	var shown, relaunched atomic.Int32
	s.ShowWindow = func() { shown.Add(1) }
	s.Relaunch = func() { relaunched.Add(1) }
	s.SoftwareUpdate = softwareUpdate{
		Available: true,
		Installed: true,
		Release:   softwareTestRelease(),
		Dialog:    true,
	}
	tt.Frame()

	uiClick(t, tt, softwareText.install)
	if relaunched.Load() != 0 {
		t.Fatalf("save failure must veto relaunch, got %d calls", relaunched.Load())
	}
	softwareApply(t, tt, queue)
	if shown.Load() != 1 {
		t.Fatalf("quit veto must restore window visibility, got %d calls", shown.Load())
	}
	if !s.SoftwareUpdate.Installed {
		t.Fatal("save veto cleared installed update state")
	}
}

func TestUISoftwareUpdateDisabledAndQuietAutoFailure(t *testing.T) {
	oldVersion := version
	t.Cleanup(func() { version = oldVersion })

	// Development build: automatic check stays silent without calling Check; manual check explains why.
	version = "dev"
	s, tt, queue := softwareFixture(t)
	var calls atomic.Int32
	s.SoftwareUpdater = softwareUpdaterFixture{
		enabled: false,
		check: func(context.Context) (*softwareRelease, error) {
			calls.Add(1)
			return nil, mygo.ErrUpdatesDisabled
		},
	}
	s.startAutomaticSoftwareCheck()
	if calls.Load() != 0 || s.SoftwareUpdate.Busy || s.SoftwareUpdate.Error != "" {
		t.Fatalf("disabled updater should not run automatic checks: calls=%d state=%+v", calls.Load(), s.SoftwareUpdate)
	}
	uiClick(t, tt, softwareText.check)
	if !s.SoftwareUpdate.Dialog || s.SoftwareUpdate.Status != softwareText.disabled {
		t.Fatalf("manual check on dev build: dialog=%v status=%q", s.SoftwareUpdate.Dialog, s.SoftwareUpdate.Status)
	}

	// Packaged build where updater is disabled (e.g. .deb in /opt): shows unavailable guidance.
	version = "0.5.0"
	s.closeSoftwareUpdateDialog()
	tt.Frame()
	uiClick(t, tt, softwareText.check)
	if s.SoftwareUpdate.Status != softwareText.unavailable {
		t.Fatalf("manual check on read-only install: status=%q, want %q", s.SoftwareUpdate.Status, softwareText.unavailable)
	}

	// Automatic check failure stays quiet; manual check failure surfaces error + retry.
	s.closeSoftwareUpdateDialog()
	s.SoftwareUpdate = softwareUpdate{}
	s.SoftwareUpdater = softwareUpdaterFixture{
		enabled: true,
		check:   func(context.Context) (*softwareRelease, error) { return nil, errors.New("dial timeout") },
	}
	s.checkSoftware(false)
	softwareApply(t, tt, queue)
	if s.SoftwareUpdate.Error != "" || s.SoftwareUpdate.Dialog {
		t.Fatalf("automatic check failure should stay quiet: %+v", s.SoftwareUpdate)
	}
	uiClick(t, tt, softwareText.check)
	softwareApply(t, tt, queue)
	if !strings.Contains(s.SoftwareUpdate.Error, "dial timeout") {
		t.Fatalf("manual check failure did not report error: %q", s.SoftwareUpdate.Error)
	}
	uiRequireText(t, tt, softwareText.retry)
}

func TestSoftwareUpdateHTTPClientUsesConfiguredProxy(t *testing.T) {
	t.Cleanup(func() { proxy.Configure(proxy.ModeDirect, "") })

	var proxied atomic.Int32
	proxyServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		proxied.Add(1)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))
	defer proxyServer.Close()

	proxy.Configure(proxy.ModeCustom, proxyServer.URL)
	client := newSoftwareUpdateHTTPClient()
	resp, err := client.Get("http://updates.example.invalid/update-windows-amd64.json")
	if err != nil {
		t.Fatalf("request through configured proxy failed: %v", err)
	}
	resp.Body.Close()
	if proxied.Load() != 1 {
		t.Fatalf("expected updater HTTP client to route through configured proxy, got %d requests", proxied.Load())
	}
}

func TestLegacyUpdateRestartHandshake(t *testing.T) {
	token := strings.Repeat("a1", 32)
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	received := make(chan string, 2)
	go func() {
		for _, pair := range [][2]string{
			{"authorize:" + token, "authorized"},
			{"ready:" + token, "accepted"},
		} {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			line, _ := bufio.NewReader(conn).ReadString('\n')
			line = strings.TrimSuffix(line, "\n")
			received <- line
			if line == pair[0] {
				_, _ = fmt.Fprintln(conn, pair[1])
			} else {
				_, _ = fmt.Fprintln(conn, "rejected")
			}
			conn.Close()
		}
	}()

	if err := authorizeLegacyUpdateRestart(ln.Addr().String(), token); err != nil {
		t.Fatalf("authorizeLegacyUpdateRestart: %v", err)
	}
	if err := notifyLegacyUpdateReady(ln.Addr().String(), token); err != nil {
		t.Fatalf("notifyLegacyUpdateReady: %v", err)
	}
	if got := <-received; got != "authorize:"+token {
		t.Fatalf("first handshake message = %q, want authorize:%s", got, token)
	}
	if got := <-received; got != "ready:"+token {
		t.Fatalf("second handshake message = %q, want ready:%s", got, token)
	}

	// Non-loopback addresses and malformed tokens must be rejected without dialing.
	if err := authorizeLegacyUpdateRestart("192.0.2.1:1234", token); err == nil {
		t.Fatal("expected non-loopback handshake address to be rejected")
	}
	if err := notifyLegacyUpdateReady(ln.Addr().String(), "short"); err == nil {
		t.Fatal("expected malformed handshake token to be rejected")
	}

	// Empty flags are a no-op for ordinary launches.
	if err := authorizeLegacyUpdateRestart("", ""); err != nil {
		t.Fatalf("empty authorize handshake failed: %v", err)
	}
	if err := notifyLegacyUpdateReady("", ""); err != nil {
		t.Fatalf("empty ready handshake failed: %v", err)
	}

	// Transitional helper flags are stripped from os.Args while preserving user flags.
	filtered := stripLegacyUpdateArgs([]string{
		"--data", "/tmp/dipper",
		"--software-update-ready-address", "127.0.0.1:4321",
		"--software-update-ready-token=" + token,
		"--source", "https://mikanime.tv",
	})
	want := []string{"--data", "/tmp/dipper", "--source", "https://mikanime.tv"}
	if !slices.Equal(filtered, want) {
		t.Fatalf("stripLegacyUpdateArgs = %v, want %v", filtered, want)
	}
}
