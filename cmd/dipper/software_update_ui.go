package main

import (
	"bufio"
	"context"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/steampixel007/Dipper/internal/proxy"
)

type softwareRelease struct {
	Version string
	Notes   string
	Date    time.Time
	Install func(ctx context.Context, progress func(downloaded, total int64)) error
}

type softwareUpdater interface {
	Enabled() bool
	Check(ctx context.Context) (*softwareRelease, error)
}

type mygoSoftwareUpdater struct{}

func (mygoSoftwareUpdater) Enabled() bool {
	return mygo.Updater.Enabled()
}

func (mygoSoftwareUpdater) Check(ctx context.Context) (*softwareRelease, error) {
	up, err := mygo.Updater.Check(ctx)
	if err != nil || up == nil {
		return nil, err
	}
	return &softwareRelease{
		Version: up.Version,
		Notes:   up.Notes,
		Date:    up.Date,
		Install: up.Install,
	}, nil
}

func newSoftwareUpdateHTTPClient() *http.Client {
	return proxy.NewHTTPClient(0)
}

// Legacy pre-mygo.Updater helpers launch the replacement binary with
// --software-update-ready-address and --software-update-ready-token and wait
// for both authorize and ready acknowledgements before committing the swap.
func authorizeLegacyUpdateRestart(address, token string) error {
	return legacyUpdateHandshake(address, token, "authorize:", "authorized")
}

func notifyLegacyUpdateReady(address, token string) error {
	return legacyUpdateHandshake(address, token, "ready:", "accepted")
}

func legacyUpdateHandshake(address, token, prefix, expected string) error {
	if address == "" && token == "" {
		return nil
	}
	if !legacyUpdateLocalAddress(address) || !legacyUpdateToken(token) {
		return errors.New("invalid updater restart authentication")
	}
	conn, err := net.DialTimeout("tcp4", address, 5*time.Second)
	if err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := fmt.Fprintln(conn, prefix+token); err != nil {
		return err
	}
	line, err := bufio.NewReader(io.LimitReader(conn, 1024)).ReadString('\n')
	if err != nil {
		return err
	}
	actual := strings.TrimSuffix(line, "\n")
	if subtle.ConstantTimeCompare([]byte(actual), []byte(expected)) != 1 {
		return errors.New("updater handshake rejected")
	}
	return nil
}

func legacyUpdateLocalAddress(address string) bool {
	host, port, err := net.SplitHostPort(address)
	number, parseErr := strconv.Atoi(port)
	return err == nil && parseErr == nil && host == "127.0.0.1" && number > 0 && number <= 65535
}

func legacyUpdateToken(token string) bool {
	value, err := hex.DecodeString(token)
	return err == nil && len(value) == 32
}

func stripLegacyUpdateArgs(args []string) []string {
	out := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		name, _, hasValue := strings.Cut(args[i], "=")
		if strings.HasPrefix(name, "--software-update-") || strings.HasPrefix(name, "-software-update-") {
			if !hasValue && i+1 < len(args) {
				i++
			}
			continue
		}
		out = append(out, args[i])
	}
	return out
}

type softwareUpdate struct {
	Busy      bool
	Available bool
	Installed bool
	Manual    bool
	Release   softwareRelease
	Status    string
	Error     string
	Progress  int64
	Total     int64
	Dialog    bool
	revision  uint64
	cancel    context.CancelFunc
}

var softwareText = struct {
	title, current, automatic, check, checking, latest, available           string
	failed, download, downloading, cancel, cancelled, ready, install        string
	retry, notes, installLater, disabled, development, unavailable          string
	preferenceError, networkAdvice, downloadError, unchanged, noNotes       string
	installDetail, autoDownload, downloadedRestart, downloadPreferenceError string
}{
	title: "软件更新", current: "当前版本", automatic: "启动后自动检查",
	check: "立即检查", checking: "正在检查…", latest: "已是最新版本。",
	available: "发现新版本 ", failed: "检查失败", download: "下载更新",
	downloading: "正在下载并校验…", cancel: "取消下载", cancelled: "已取消，旧版本未改动。",
	ready: "更新已就绪，点击“重启更新”立即生效，或下次打开时自动生效。", install: "重启更新",
	retry: "重试", notes: "更新说明", installLater: "稍后",
	disabled:                "开发版不支持应用内更新。",
	development:             "开发版",
	unavailable:             "当前安装方式不支持应用内更新，请通过系统包管理器或官方发布页更新。",
	preferenceError:         "自动检查设置保存失败：",
	networkAdvice:           "。请检查网络和代理设置后重试。",
	downloadError:           "下载或安装失败：",
	unchanged:               "。请检查网络、代理或目录写入权限后重试，旧版本未被改动。",
	noNotes:                 "此版本没有附加说明。",
	installDetail:           "下载并校验签名后会直接更新程序文件；确认重启时将保存当前状态并自动重新打开，追番、下载和设置保留。",
	autoDownload:            "自动下载更新",
	downloadedRestart:       "新版本 %s 已就绪，点击重启更新",
	downloadPreferenceError: "自动下载设置保存失败：",
}

func isDevVersion(value string) bool {
	value = strings.TrimSpace(value)
	return value == "" || value == "dev" || value == "(devel)"
}

func displayVersionTag(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	if strings.HasPrefix(value, "v") || strings.HasPrefix(value, "V") {
		return "v" + value[1:]
	}
	return "v" + value
}

func updateVersionLabel(value string) string {
	if isDevVersion(value) {
		return softwareText.development
	}
	return value
}

func (s *State) softwareUpdaterAvailable() bool {
	return s.SoftwareUpdater != nil && s.SoftwareUpdater.Enabled()
}

func (s *State) softwareUnavailableMessage() string {
	if isDevVersion(version) {
		return softwareText.disabled
	}
	return softwareText.unavailable
}

func (s *State) setSoftwareAutomatic(value bool) {
	previous := s.SoftwareAuto
	s.SoftwareAuto = value
	if err := s.savePreferences(); err != nil {
		s.SoftwareAuto = previous
		s.SaveError = softwareText.preferenceError + err.Error()
	} else {
		s.SaveError = ""
	}
}

func (s *State) setSoftwareAutoDownload(value bool) {
	previous := s.SoftwareAutoDownload
	s.SoftwareAutoDownload = value
	if err := s.savePreferences(); err != nil {
		s.SoftwareAutoDownload = previous
		s.SaveError = softwareText.downloadPreferenceError + err.Error()
	} else {
		s.SaveError = ""
	}
}

func (s *State) startAutomaticSoftwareCheck() {
	if s.SoftwareUpdate.Busy || s.SoftwareUpdate.Installed {
		return
	}
	if !s.SoftwareAuto || !s.softwareUpdaterAvailable() {
		return
	}
	now := time.Now()
	if !s.SoftwareCheckedAt.IsZero() {
		elapsed := now.Sub(s.SoftwareCheckedAt)
		if elapsed >= 0 && elapsed < 24*time.Hour {
			return
		}
	}
	previous := s.SoftwareCheckedAt
	s.SoftwareCheckedAt = now
	if err := s.savePreferences(); err != nil {
		s.SoftwareCheckedAt = previous
		return
	}
	s.checkSoftware(false)
}

func (s *State) checkSoftware(manual bool) {
	if s.SoftwareUpdate.Busy {
		return
	}
	if s.SoftwareUpdate.Installed {
		if manual {
			s.SoftwareUpdate.Dialog = true
		}
		return
	}
	if !s.softwareUpdaterAvailable() {
		if manual {
			s.SoftwareUpdate.Available = false
			s.SoftwareUpdate.Release = softwareRelease{}
			s.setSoftwareStatus(s.softwareUnavailableMessage())
			s.SoftwareUpdate.Dialog = true
		}
		return
	}
	s.cancelSoftwareOperation()
	if s.softwareNotesMarkdown != nil {
		s.softwareNotesMarkdown.Anchor = ""
	}
	revision := s.SoftwareUpdate.revision
	ctx, cancel := context.WithTimeout(s.Ctx, 2*time.Minute)
	s.SoftwareUpdate = softwareUpdate{
		Busy:     true,
		Manual:   manual,
		Dialog:   manual,
		Status:   softwareText.checking,
		revision: revision,
		cancel:   cancel,
	}
	if !manual {
		s.SoftwareUpdate.Status = ""
	}
	updater := s.SoftwareUpdater
	go func() {
		rel, err := updater.Check(ctx)
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		s.Update(func() {
			if revision != s.SoftwareUpdate.revision || s.Ctx.Err() != nil {
				return
			}
			cancel()
			s.SoftwareUpdate.Busy = false
			s.SoftwareUpdate.cancel = nil
			if errors.Is(err, mygo.ErrUpdatesDisabled) {
				s.SoftwareUpdate.Available = false
				s.SoftwareUpdate.Release = softwareRelease{}
				if manual {
					s.setSoftwareStatus(s.softwareUnavailableMessage())
				} else {
					s.setSoftwareStatus("")
				}
				return
			}
			if err != nil {
				s.softwareCheckFailed(manual, err)
				return
			}
			if rel == nil || strings.TrimSpace(rel.Version) == "" {
				s.SoftwareUpdate.Available = false
				s.SoftwareUpdate.Release = softwareRelease{}
				if manual {
					s.setSoftwareStatus(softwareText.latest)
				} else {
					s.setSoftwareStatus("")
				}
				return
			}
			s.SoftwareUpdate.Available = true
			s.SoftwareUpdate.Release = *rel
			s.setSoftwareStatus(softwareText.available + displayVersionTag(rel.Version))
			if !manual && s.SoftwareAutoDownload && rel.Install != nil {
				s.startSoftwareDownload(false)
			}
		})
	}()
}

func (s *State) setSoftwareStatus(status string) {
	s.SoftwareUpdate.Status = status
	s.SoftwareUpdate.Error = ""
}

func (s *State) setSoftwareError(message string) {
	s.SoftwareUpdate.Status = ""
	s.SoftwareUpdate.Error = message
}

func (s *State) softwareCheckFailed(manual bool, err error) {
	s.SoftwareUpdate.Available = false
	s.SoftwareUpdate.Release = softwareRelease{}
	if manual {
		s.setSoftwareError(softwareText.failed + "：" + err.Error() + softwareText.networkAdvice)
	} else {
		s.setSoftwareStatus("")
	}
}

func (s *State) downloadSoftware() {
	s.startSoftwareDownload(true)
}

func (s *State) startSoftwareDownload(manual bool) {
	if !s.SoftwareUpdate.Available || s.SoftwareUpdate.Busy || s.SoftwareUpdate.Installed || s.SoftwareUpdate.Release.Install == nil {
		return
	}
	s.cancelSoftwareOperation()
	ctx, cancel := context.WithTimeout(s.Ctx, 45*time.Minute)
	s.SoftwareUpdate.Busy = true
	s.SoftwareUpdate.Manual = manual
	s.SoftwareUpdate.cancel = cancel
	s.SoftwareUpdate.Progress = 0
	s.SoftwareUpdate.Total = 0
	if manual {
		s.setSoftwareStatus(softwareText.downloading)
	}
	revision := s.SoftwareUpdate.revision
	rel := s.SoftwareUpdate.Release
	go func() {
		lastReport := time.Time{}
		err := rel.Install(ctx, func(done, total int64) {
			if time.Since(lastReport) < 200*time.Millisecond && done < total {
				return
			}
			lastReport = time.Now()
			s.Update(func() {
				if revision != s.SoftwareUpdate.revision {
					return
				}
				s.SoftwareUpdate.Progress, s.SoftwareUpdate.Total = done, total
			})
		})
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		s.Update(func() {
			if revision != s.SoftwareUpdate.revision || s.Ctx.Err() != nil {
				return
			}
			cancel()
			s.SoftwareUpdate.Busy = false
			s.SoftwareUpdate.cancel = nil
			if err != nil {
				s.softwareDownloadFailed(manual, err)
				return
			}
			s.SoftwareUpdate.Installed = true
			if s.SoftwareUpdate.Total > 0 {
				s.SoftwareUpdate.Progress = s.SoftwareUpdate.Total
			}
			s.setSoftwareStatus(softwareText.ready)
		})
	}()
}

func (s *State) softwareDownloadFailed(manual bool, err error) {
	if errors.Is(err, context.Canceled) {
		s.setSoftwareStatus(softwareText.cancelled)
		return
	}
	if !manual {
		s.setSoftwareStatus(softwareText.available + displayVersionTag(s.SoftwareUpdate.Release.Version))
		return
	}
	s.setSoftwareError(softwareText.downloadError + err.Error() + softwareText.unchanged)
}

func (s *State) cancelSoftwareOperation() {
	s.SoftwareUpdate.revision++
	if s.SoftwareUpdate.cancel != nil {
		s.SoftwareUpdate.cancel()
		s.SoftwareUpdate.cancel = nil
	}
}

func (s *State) cancelSoftwareDownload() {
	if !s.SoftwareUpdate.Busy {
		return
	}
	s.cancelSoftwareOperation()
	s.SoftwareUpdate.Busy = false
	s.setSoftwareStatus(softwareText.cancelled)
}

func (s *State) relaunchSoftware() {
	if s.SoftwareUpdate.Busy || !s.SoftwareUpdate.Installed || s.Busy {
		return
	}
	if !s.saveBeforeClose() {
		s.restoreAfterQuitVeto()
		return
	}
	if s.Relaunch != nil {
		s.Relaunch()
	} else if s.Quit != nil {
		s.Quit()
	}
}

func (s *State) abortSoftwareUpdate() {
	if !s.SoftwareUpdate.Busy {
		return
	}
	s.cancelSoftwareOperation()
	s.SoftwareUpdate.Busy = false
	s.setSoftwareStatus(softwareText.cancelled)
}

func (s *State) openSoftwareUpdateDialog(triggerKey string, origin ui.Rect, keyboard bool) {
	s.beginModalDialog(&s.softwareDialogNav, triggerKey, origin, keyboard)
	s.SoftwareUpdate.Dialog = true
}

func (s *State) closeSoftwareUpdateDialog() {
	s.SoftwareUpdate.Dialog = false
	s.closeModalDialog(&s.softwareDialogNav)
}

func (s *State) softwareNotice(c *ui.Context) {
	motion := &s.softwareNoticeMotion
	motion.returnTo = ui.Rect{}
	tag := ""
	if s.SoftwareUpdate.Available {
		tag = displayVersionTag(s.SoftwareUpdate.Release.Version)
	}
	if tag != motion.labelText {
		motion.labelText, motion.sourceLabel = tag, attachedPanelLabel{}
	}
	if tag == "" {
		s.clearReducedReveal("software-notice-banner")
		return
	}
	pal := colors(c)
	banner := ui.Row(c.Key("software-notice-banner")).FillWidth().Wrap().AlignItems(ui.Center).Gap(12).Padding(12, pageInsetX(c)).Background(pal.accentWash).
		Transition(s.collapseShiftTransition(c))
	if banner.InView() {
		motion.returnTo = banner.Bounds()
	}
	font := ui.Font{Family: c.Theme().Font, Size: textSize(c, textControl), Weight: 500}
	openFromNotice := func(btn ui.Element) {
		origin := banner.Bounds()
		if origin.W <= 0 || origin.H <= 0 {
			origin = btn.Bounds()
		}
		s.openSoftwareUpdateDialog("open-software-update", origin, btn.FocusVisible())
	}
	var openBtn ui.Element
	if s.SoftwareUpdate.Installed {
		banner.Children(func() {
			restartText := fmt.Sprintf(softwareText.downloadedRestart, tag)
			restart := compactQuiet(c, "restart-software-update", restartText, s.relaunchSoftware).
				TextColor(pal.accentInk).
				Disabled(s.Busy || s.SoftwareUpdate.Busy)
			if !restart.Hovered() {
				restart.Background(pal.accentWash)
			}
			motion.captureSourceLabel(restart, restartText, tag, font, compactPaddingX, compactPaddingY)
			openBtn = compactQuiet(c, "open-software-update", softwareText.notes, func() {
				openFromNotice(openBtn)
			})
		})
	} else {
		message := softwareText.available + tag
		banner.Children(func() {
			text := ui.Text(c, message).FontSize(font.Size).FontWeight(font.Weight).TextColor(pal.ink).LineHeight(1.5).Grow(1).MinWidth(0)
			font.LineHeight = 1.5
			motion.captureSourceLabel(text.Background(pal.accentWash), message, tag, font, 0, 0)
			openBtn = compactQuiet(c, "open-software-update", softwareText.notes, func() {
				openFromNotice(openBtn)
			})
		})
	}
	s.restoreModalDialogFocus(&s.softwareDialogNav, s.SoftwareUpdate.Dialog, "open-software-update", openBtn)
	s.applyReducedReveal(c, "software-notice-banner", banner)
}

func (s *State) softwareUpdateProgress(c *ui.Context, scope string) {
	key := "software-update-progress-" + scope
	if s.SoftwareUpdate.Busy && s.SoftwareUpdate.Total > 0 {
		pal := colors(c)
		progress := float64(s.SoftwareUpdate.Progress) / float64(s.SoftwareUpdate.Total)
		row := ui.Row(c.Key(key)).FillWidth().AlignItems(ui.Center).Gap(controlGap).
			Transition(s.collapseShiftTransition(c)).Children(func() {
			bar := ui.Box(c.Key(key + "-bar")).Grow(1).Height(progressBarHeight)
			val := bar.Animate("value", float32(progress), 320*time.Millisecond)
			bar.Children(func() {
				ui.Progress(c, float64(val)).Label("更新下载进度").FillWidth().Height(progressBarHeight).Radius(progressBarRadius).TextColor(pal.accent).Background(pal.sunken)
			})
			caption(c, fmt.Sprintf("%.0f%%", progress*100)).ContentTransition(ui.ContentTransition{Numeric: true, Animation: &contentMotion})
		})
		s.applyReducedReveal(c, key, row)
	} else {
		s.clearReducedReveal(key)
	}
}

func (s *State) softwareUpdateSettings(c *ui.Context) {
	pal := colors(c)
	ui.Column(c).FillWidth().Gap(16).Children(func() {
		heading(c, softwareText.title)
		ui.Column(c).FillWidth().Gap(0).Children(func() {
			ui.Column(c).FillWidth().Gap(12).Padding(0, 0, 16, 0).Children(func() {
				ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(16).Children(func() {
					tabular(ui.Text(c, softwareText.current+"："+updateVersionLabel(version))).FontSize(textSize(c, textBody)).FontWeight(500).TextColor(pal.ink).LineHeight(1.5).Grow(1).MinWidth(min(float32(180), textSize(c, textBody)*10))
					ui.Row(c).Wrap().AlignItems(ui.Center).Gap(16).Children(func() {
						automatic := s.SoftwareAuto
						ui.Checkbox(c.Key("software-auto"), &automatic, softwareText.automatic).OnChange(func() {
							s.setSoftwareAutomatic(automatic)
						}).Disabled(s.Busy || s.SoftwareUpdate.Busy)
						autoDownload := s.SoftwareAutoDownload
						ui.Checkbox(c.Key("software-auto-download"), &autoDownload, softwareText.autoDownload).OnChange(func() {
							s.setSoftwareAutoDownload(autoDownload)
						}).Disabled(s.Busy || s.SoftwareUpdate.Busy)
					})
				})
				if isDevVersion(version) {
					caption(c, softwareText.disabled)
				}
			})
			ui.Divider(c).Background(pal.line)
			ui.Column(c).FillWidth().Gap(12).Padding(16, 0, 0, 0).Children(func() {
				if s.SoftwareUpdate.Status != "" {
					status := ui.Box(c.Key("software-update-status-settings")).FillWidth().
						Transition(s.collapseShiftTransition(c)).
						Children(func() {
							ui.Text(c, s.SoftwareUpdate.Status).FontSize(textSize(c, textMeta)).TextColor(pal.ink).LineHeight(1.5)
						})
					s.applyReducedReveal(c, "software-update-status-settings", status)
				} else {
					s.clearReducedReveal("software-update-status-settings")
				}
				s.softwareUpdateProgress(c, "settings")
				ui.Row(c.Key("software-update-actions")).Wrap().Gap(12).Transition(s.panelPositionTransition(c)).Children(func() {
					var checkBtn ui.Element
					checkBtn = secondary(c, "software-check", softwareText.check, func() {
						s.beginModalDialog(&s.softwareDialogNav, "software-check", checkBtn.Bounds(), checkBtn.FocusVisible())
						s.checkSoftware(true)
					}).Disabled(s.Busy || s.SoftwareUpdate.Busy)
					s.restoreModalDialogFocus(&s.softwareDialogNav, s.SoftwareUpdate.Dialog, "software-check", checkBtn)
					switch {
					case s.SoftwareUpdate.Busy:
						quiet(c, "software-cancel", softwareText.cancel, s.cancelSoftwareDownload)
					case s.SoftwareUpdate.Installed:
						primary(c, "software-install", softwareText.install, s.relaunchSoftware).Disabled(s.Busy)
					case s.SoftwareUpdate.Available:
						primary(c, "software-download", softwareText.download, s.downloadSoftware).Disabled(s.Busy)
					}
					if s.SoftwareUpdate.Release.Version != "" {
						var notesBtn ui.Element
						notesBtn = quiet(c, "software-notes", softwareText.notes, func() {
							s.openSoftwareUpdateDialog("software-notes", notesBtn.Bounds(), notesBtn.FocusVisible())
						})
						s.restoreModalDialogFocus(&s.softwareDialogNav, s.SoftwareUpdate.Dialog, "software-notes", notesBtn)
					}
				})
				if s.SoftwareUpdate.Error != "" {
					errRow := ui.Box(c.Key("software-update-error-settings")).FillWidth().
						Transition(s.collapseShiftTransition(c)).
						Children(func() {
							ui.Text(c, s.SoftwareUpdate.Error).FontSize(textSize(c, textMeta)).TextColor(pal.errorInk).LineHeight(1.5)
						})
					s.applyReducedReveal(c, "software-update-error-settings", errRow)
				} else {
					s.clearReducedReveal("software-update-error-settings")
				}
			})
		})
	})
}

func softwareNotesTheme(c *ui.Context) *markdown.Theme {
	pal := colors(c)
	muted, border := pal.muted, pal.outline
	if c.Preferences().HighContrast {
		muted, border = c.Theme().TextMuted, c.Theme().Border
	}
	return &markdown.Theme{
		FontSize:       textSize(c, textBody),
		Font:           uiFontFamily,
		LineHeight:     1.5,
		Text:           pal.ink,
		Muted:          muted,
		Link:           pal.accentInk,
		LinkWeight:     500,
		Strong:         pal.ink,
		StrongWeight:   600,
		Code:           pal.ink,
		CodeBackground: pal.sunken,
		CodeSize:       0.875,
		Headings: [6]markdown.HeadingStyle{
			{Size: 1.25, Weight: 700, Color: pal.ink, Top: 1.0, Bottom: 0.4},
			{Size: 1.125, Weight: 600, Color: pal.ink, Top: 0.9, Bottom: 0.35},
			{Size: 1.0, Weight: 600, Color: pal.ink, Top: 0.8, Bottom: 0.3},
			{Size: 1.0, Weight: 600, Color: pal.ink, Top: 0.75, Bottom: 0.25},
			{Size: 0.9375, Weight: 600, Color: pal.ink, Top: 0.7, Bottom: 0.25},
			{Size: 0.875, Weight: 600, Color: muted, Top: 0.7, Bottom: 0.25},
		},
		QuoteBar:            border,
		QuoteText:           muted,
		Alerts:              [5]markdown.Color{pal.accentInk, pal.accentInk, pal.accentInk, pal.warningInk, pal.errorInk},
		Rule:                pal.line,
		CodeBlockBackground: pal.surface,
		CodeBlockBorder:     border,
		CodeBlockRadius:     radiusControl,
		TableBorder:         border,
		TableHeader:         pal.accentWash,
		Checkbox:            pal.accent,
	}
}

func (s *State) softwareReleaseNotes(c *ui.Context, notes string) {
	if s.softwareNotesMarkdown == nil {
		opts := &markdown.Options{}
		opts.OnLink = func(dest string) {
			if len(dest) > 1 && dest[0] == '#' {
				opts.Anchor = dest
				opts.AnchorVersion++
				return
			}
			s.openExternalURL(dest)
		}
		s.softwareNotesMarkdown = opts
	}
	s.softwareNotesMarkdown.Theme = softwareNotesTheme(c)
	markdown.View(c.Key("software-update-notes"), notes, s.softwareNotesMarkdown).AlignSelf(ui.Stretch)
}

func (s *State) softwareUpdateDialog(c *ui.Context) {
	pal := colors(c)
	nav := &s.softwareDialogNav
	open := s.SoftwareUpdate.Dialog
	motion := &s.softwareNoticeMotion
	var attached measuredModalPanel
	if nav.triggerKey == "open-software-update" {
		attached = measuredModalPanel{
			motion: motion, pointerDuration: 280 * time.Millisecond,
			keyboardDuration: 200 * time.Millisecond, sourceColor: pal.accentWash,
		}
	} else if motion.open || motion.duration > 0 {
		motion.open, motion.managed, motion.duration = false, false, 0
		motion.panel, motion.shown = browsePanelImage{}, attachedPanelFrame{}
	}
	if !open {
		if s.softwareNotesMarkdown != nil {
			s.softwareNotesMarkdown.Anchor = ""
		}
		s.clearReducedReveal("software-update-release-body")
		s.clearReducedReveal("software-update-status-dialog")
		s.clearReducedReveal("software-update-progress-dialog")
		s.clearReducedReveal("software-update-detail-dialog")
		s.clearReducedReveal("software-update-error-dialog")
	}
	s.modalDialogHost(c, "software-update", nav, open, s.closeSoftwareUpdateDialog, func(backdrop, panel ui.Element, panelTransition ui.ElementTransition) {
		measured := attached.motion != nil && motion.managed
		if measured {
			motion.labelBox = ui.Rect{}
		}
		s.dialogContentWithFooterTransition(c, backdrop, panel, "software-update", "software-update-content", 620, radiusDialog, panelTransition, func() {
			pageTitle(c, softwareText.title)
			tag := displayVersionTag(s.SoftwareUpdate.Release.Version)
			if tag != "" {
				releaseBody := ui.Column(c.Key("software-update-release-body")).FillWidth().Gap(16).
					Transition(s.listBodyTransition(c, true)).
					Children(func() {
						tagHeading := heading(c, tag)
						if measured && motion.labelText == tag {
							motion.measurePanelLabel(tagHeading, tag, ui.Font{
								Family: c.Theme().Font, Size: textSize(c, textSection), Weight: 600, LineHeight: 1.35,
							})
						}
						if s.SoftwareUpdate.Available {
							ui.Text(c, softwareText.available+updateVersionLabel(version)+" → "+tag).FontSize(textSize(c, textBody)).LineHeight(1.5).TextColor(pal.ink)
						}
						notes := strings.TrimSpace(s.SoftwareUpdate.Release.Notes)
						if notes == "" {
							ui.Text(c, softwareText.noNotes).FontSize(textSize(c, textBody)).LineHeight(1.5).TextColor(pal.ink).Selectable()
						} else {
							s.softwareReleaseNotes(c, notes)
						}
					})
				s.applyReducedReveal(c, "software-update-release-body", releaseBody)
			} else {
				s.clearReducedReveal("software-update-release-body")
			}
			if s.SoftwareUpdate.Status != "" {
				status := ui.Box(c.Key("software-update-status-dialog")).FillWidth().
					Transition(s.collapseShiftTransition(c)).
					Children(func() {
						ui.Text(c, s.SoftwareUpdate.Status).FontSize(textSize(c, textBody)).LineHeight(1.5).TextColor(pal.ink).Selectable()
					})
				s.applyReducedReveal(c, "software-update-status-dialog", status)
			} else {
				s.clearReducedReveal("software-update-status-dialog")
			}
			s.softwareUpdateProgress(c, "dialog")
			if s.SoftwareUpdate.Available {
				box := ui.Box(c.Key("software-update-detail-dialog")).FillWidth().Transition(s.collapseShiftTransition(c)).Children(func() {
					caption(c, softwareText.installDetail).ContentTransition(s.contentTextTransition(c))
				})
				s.applyReducedReveal(c, "software-update-detail-dialog", box)
			} else {
				s.clearReducedReveal("software-update-detail-dialog")
			}
			if s.SoftwareUpdate.Error != "" {
				errRow := ui.Box(c.Key("software-update-error-dialog")).FillWidth().
					Transition(s.collapseShiftTransition(c)).
					Children(func() {
						ui.Text(c, s.SoftwareUpdate.Error).FontSize(textSize(c, textMeta)).TextColor(pal.errorInk).LineHeight(1.5)
					})
				s.applyReducedReveal(c, "software-update-error-dialog", errRow)
			} else {
				s.clearReducedReveal("software-update-error-dialog")
			}
		}, func() {
			closeBtn := quiet(c, "software-close", softwareText.installLater, func() { s.closeSoftwareUpdateDialog() })
			s.focusModalInitial(nav, closeBtn)
			if s.SoftwareUpdate.Busy {
				quiet(c, "software-dialog-cancel", softwareText.cancel, s.cancelSoftwareDownload)
			}
			if s.SoftwareUpdate.Available && !s.SoftwareUpdate.Busy && !s.SoftwareUpdate.Installed {
				secondary(c, "software-dialog-download", softwareText.download, s.downloadSoftware).Disabled(s.Busy)
			}
			if s.SoftwareUpdate.Installed {
				primary(c, "software-dialog-install", softwareText.install, s.relaunchSoftware).Disabled(s.Busy)
			}
			if s.SoftwareUpdate.Error != "" {
				quiet(c, "software-retry", softwareText.retry, func() {
					if s.SoftwareUpdate.Available {
						s.downloadSoftware()
					} else {
						s.checkSoftware(true)
					}
				}).Disabled(s.SoftwareUpdate.Busy)
			}
		}, measured)
	}, attached)
}
