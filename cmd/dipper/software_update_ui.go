package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/steampixel007/Dipper/internal/update"
)

type softwareClient interface {
	Check(context.Context, string, string, string) (update.Offer, error)
	Download(context.Context, update.Offer, string, func(int64, int64)) (update.Download, error)
}

type softwareInstaller interface {
	Commit() error
	Abort()
}

type softwareUpdate struct {
	Busy         bool
	Available    bool
	Development  bool
	Manual       bool
	Installing   bool
	Committed    bool
	Offer        update.Offer
	Downloaded   update.Download
	Installer    softwareInstaller
	Status       string
	Error        string
	StartupError string
	Progress     int64
	Total        int64
	Dialog       bool
	revision     uint64
	cancel       context.CancelFunc
}

func (s *State) restoreSoftwareFailure(executable string) error {
	report, err := update.ConsumeFailureReport(executable)
	switch {
	case report != "":
		s.SoftwareUpdate.StartupError = report
	case err != nil:
		s.SoftwareUpdate.StartupError = softwareText.startupError
	}
	return err
}

var softwareText = struct {
	title, current, automatic, automaticDetail, check, checking, latest, available         string
	failed, download, downloading, cancel, cancelled, ready, install, installing           string
	retry, notes, installLater, manualInstall, manualDetail, disabled                      string
	development, unavailable, preferenceError, networkAdvice, downloadError                string
	openError, installError, unchanged, noNotes, archiveDetail, debianDetail, startupError string
	preparing, startBlocked, handshakeRejected, manualWindows, manualMac, manualLinux      string
	autoDownload, autoDownloadDetail, downloadedRestart, downloadPreferenceError           string
}{
	title: "软件更新", current: "当前版本", automatic: "启动后自动检查",
	automaticDetail: "每天最多检查一次，只使用稳定版本；自动检查失败不会打扰你。",
	check:           "立即检查", checking: "正在检查…", latest: "已是最新版本。",
	available: "发现新版本 ", failed: "检查失败", download: "下载更新",
	downloading: "正在下载并校验…", cancel: "取消下载", cancelled: "已取消，旧版本未改动。",
	ready: "更新已下载并校验，点击“重启更新”完成安装。", install: "重启更新",
	installing: "正在退出并安装更新…", retry: "重试", notes: "更新说明",
	installLater: "稍后", manualInstall: "打开安装包",
	manualDetail: "下载已校验。请按安装包提示完成更新；Dipper 不会静默执行安装器。",
	disabled:     "开发版不自动检查；手动检查可选择切换到官方稳定版，无法比较新旧。",
	development:  "开发版", unavailable: "更新检查暂不可用。",
	preferenceError: "自动检查设置保存失败：", networkAdvice: "。请检查网络和代理设置后重试。",
	downloadError: "下载或校验失败：", openError: "无法打开安装包：", installError: "无法开始安装：",
	unchanged:               "。请检查目录写入权限或关闭占用程序后重试，旧版本未被改动。",
	noNotes:                 "此版本没有附加说明。",
	archiveDetail:           "确认后会保存当前状态、退出并替换程序文件，再自动启动；追番、下载和设置保留。程序所在目录需要可写。启动失败时可能保留旧程序备份，但不会回退用户数据。请先阅读版本说明。",
	debianDetail:            "确认后会保存当前状态、退出并由系统包管理器安装更新，再自动启动；追番、下载和设置保留。系统会要求授权安装。启动失败时需通过系统包管理器恢复，不支持直接回滚程序；用户数据不会回退。请先阅读版本说明。",
	startupError:            "软件更新启动确认失败，请保留旧程序备份并检查日志。",
	preparing:               "正在准备更新助手…",
	startBlocked:            "软件更新仍在进行，请稍后重新打开 Dipper：",
	handshakeRejected:       "软件更新交接验证失败：",
	manualWindows:           "请保存工作并退出 Dipper，再按官方安装包提示完成安装。不会自动运行安装器。",
	manualMac:               "下载官方安装包后，按提示完成安装。",
	manualLinux:             "下载官方安装包后，按提示完成安装。",
	autoDownload:            "自动下载更新",
	autoDownloadDetail:      "发现新版本后后台下载并校验，完成后提示重启更新；关闭时可手动下载。",
	downloadedRestart:       "新版本 %s 已下载，点击重启更新",
	downloadPreferenceError: "自动下载设置保存失败：",
}

func updateVersionLabel(value string) string {
	if update.Development(value) {
		return softwareText.development
	}
	return value
}

func (s *State) softwareAutomatic() bool {
	return s.SoftwareAuto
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

func (s *State) startAutomaticSoftwareCheck() {
	if s.SoftwareUpdate.Busy {
		return
	}
	if s.softwareRestartReady() {
		return
	}
	if s.SoftwarePending != nil {
		s.restoreSoftwarePending()
		return
	}
	if !s.softwareAutomatic() || update.Development(version) || s.SoftwareClient == nil {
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
	if s.softwareRestartReady() && s.SoftwarePending != nil {
		if s.validateSoftwarePending(s.SoftwarePending) == nil {
			if manual {
				s.SoftwareUpdate.Dialog = true
			}
			return
		}
		s.discardInvalidSoftwarePending(s.SoftwarePending)
	}
	if s.SoftwareClient == nil {
		if manual {
			s.SoftwareUpdate.Available = false
			s.SoftwareUpdate.Offer = update.Offer{}
			s.setSoftwareError(softwareText.unavailable)
		}
		return
	}
	s.discardSoftwareDownload()
	if s.softwareNotesMarkdown != nil {
		s.softwareNotesMarkdown.Anchor = ""
	}
	startupError := s.SoftwareUpdate.StartupError
	revision := s.SoftwareUpdate.revision
	ctx, cancel := context.WithTimeout(s.Ctx, 2*time.Minute)
	s.SoftwareUpdate = softwareUpdate{Busy: true, Manual: manual, cancel: cancel, Status: softwareText.checking, revision: revision, StartupError: startupError}
	if !manual {
		s.SoftwareUpdate.Status = ""
	}
	if manual {
		s.SoftwareUpdate.Dialog = true
	}
	client := s.SoftwareClient
	executable := s.SoftwareExecutable
	installationOffer := s.softwareInstallationOffer()
	platform := s.Platform
	if platform == "" {
		platform = runtime.GOOS
	}
	go func() {
		offer, err := client.Check(ctx, version, platform, runtime.GOARCH)
		if err == nil && offer.Available && executable != nil {
			path, pathErr := executable()
			if pathErr != nil {
				err = pathErr
			} else {
				offer, err = installationOffer(ctx, offer, path, platform)
			}
		}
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
			s.SoftwareUpdate.Offer = offer
			if err != nil {
				s.softwareCheckFailed(manual, err)
				return
			}
			s.SoftwareUpdate.Development = offer.Development
			s.SoftwareUpdate.Available = offer.Available
			switch {
			case offer.Development:
				s.setSoftwareStatus(softwareText.disabled)
			case offer.Available:
				s.setSoftwareStatus(softwareText.available + offer.Release.Tag)
			case manual:
				s.setSoftwareStatus(softwareText.latest)
			default:
				s.setSoftwareStatus("")
			}
			if !manual && s.SoftwareAutoDownload && s.softwarePersistent(offer) && offer.Available {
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
	s.SoftwareUpdate.Offer = update.Offer{}
	message := softwareText.failed + "：" + err.Error() + softwareText.networkAdvice
	if manual {
		s.setSoftwareError(message)
	} else {
		s.setSoftwareStatus("")
	}
}

func (s *State) downloadSoftware() {
	s.startSoftwareDownload(true)
}

func (s *State) startSoftwareDownload(manual bool) {
	if !s.SoftwareUpdate.Available || s.SoftwareUpdate.Busy || s.SoftwareClient == nil {
		return
	}
	if s.SoftwarePending != nil && s.softwareRestartReady() {
		if s.validateSoftwarePending(s.SoftwarePending) == nil {
			return
		}
		s.discardInvalidSoftwarePending(s.SoftwarePending)
	}
	offer := s.SoftwareUpdate.Offer
	s.discardSoftwareDownload()
	ctx, cancel := context.WithTimeout(s.Ctx, 45*time.Minute)
	s.SoftwareUpdate.Busy = true
	s.SoftwareUpdate.Manual = manual
	s.SoftwareUpdate.cancel = cancel
	s.setSoftwareStatus(softwareText.downloading)
	s.SoftwareUpdate.Progress = 0
	s.SoftwareUpdate.Total = offer.Package.Size
	s.SoftwareUpdate.revision++
	revision := s.SoftwareUpdate.revision
	client := s.SoftwareClient
	persistent := s.softwarePersistent(offer)
	go func() {
		lastReport := time.Time{}
		directory := os.TempDir()
		if persistent {
			var err error
			directory, err = s.softwareUpdateRoot()
			if err != nil {
				s.Update(func() { s.softwareDownloadFailed(revision, err) })
				return
			}
		}
		if err := os.MkdirAll(directory, 0700); err != nil {
			s.Update(func() { s.softwareDownloadFailed(revision, err) })
			return
		}
		download, err := client.Download(ctx, offer, directory, func(done, total int64) {
			if time.Since(lastReport) < 200*time.Millisecond {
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
		if err == nil && persistent {
			err = s.validateSoftwarePending(&softwarePending{Offer: offer, Download: download})
		}
		if err != nil && persistent {
			s.removeSoftwarePending(&softwarePending{Download: download})
			download = update.Download{}
		}
		if !persistent && download.Directory != "" {
			context.AfterFunc(s.Ctx, func() { os.RemoveAll(download.Directory) })
		}
		if ctx.Err() != nil {
			if persistent {
				s.removeSoftwarePending(&softwarePending{Download: download})
			} else {
				os.RemoveAll(download.Directory)
			}
			download = update.Download{}
			err = ctx.Err()
		}
		s.Update(func() {
			if revision != s.SoftwareUpdate.revision || s.Ctx.Err() != nil {
				if persistent {
					s.removeSoftwarePending(&softwarePending{Download: download})
				} else {
					os.RemoveAll(download.Directory)
				}
				return
			}
			cancel()
			s.SoftwareUpdate.Busy = false
			s.SoftwareUpdate.cancel = nil
			if err != nil {
				s.softwareDownloadFailed(revision, err)
				return
			}
			if persistent {
				pending := &softwarePending{Offer: offer, Download: download}
				s.SoftwarePending = pending
				if err := s.savePreferences(); err != nil {
					s.SoftwarePending = nil
					s.removeSoftwarePending(pending)
					s.softwareDownloadFailed(revision, err)
					return
				}
			}
			s.SoftwareUpdate.Downloaded = download
			s.setSoftwareStatus(softwareText.ready)
			s.SoftwareUpdate.Progress, s.SoftwareUpdate.Total = offer.Package.Size, offer.Package.Size
		})
	}()
}

func (s *State) softwareDownloadFailed(revision uint64, err error) {
	if revision != s.SoftwareUpdate.revision || s.Ctx.Err() != nil {
		return
	}
	s.SoftwareUpdate.Busy = false
	if s.SoftwareUpdate.cancel != nil {
		s.SoftwareUpdate.cancel()
		s.SoftwareUpdate.cancel = nil
	}
	if errors.Is(err, context.Canceled) {
		s.setSoftwareStatus(softwareText.cancelled)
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
	if s.SoftwareUpdate.Installer != nil && !s.SoftwareUpdate.Committed {
		s.SoftwareUpdate.Installer.Abort()
		s.SoftwareUpdate.Installer = nil
	}
}

func (s *State) discardSoftwareDownload() {
	s.cancelSoftwareOperation()
	if s.SoftwareUpdate.Downloaded.Directory != "" {
		os.RemoveAll(s.SoftwareUpdate.Downloaded.Directory)
		s.SoftwareUpdate.Downloaded = update.Download{}
	}
}

func (s *State) cancelSoftwareDownload() {
	if !s.SoftwareUpdate.Busy {
		return
	}
	if s.SoftwareUpdate.Installing {
		s.abortSoftwareUpdate()
		return
	}
	s.discardSoftwareDownload()
	s.SoftwareUpdate.Busy = false
	s.setSoftwareStatus(softwareText.cancelled)
}

func (s *State) installSoftware() {
	if s.SoftwareUpdate.Busy || s.SoftwareUpdate.Installing || s.Busy {
		return
	}
	switch {
	case s.softwareRestartReady():
		if !s.saveBeforeClose() {
			s.restoreAfterQuitVeto()
			return
		}
		if s.SoftwareExecutable == nil {
			s.setSoftwareError(softwareText.unavailable)
			return
		}
		executable, err := s.SoftwareExecutable()
		if err != nil {
			s.setSoftwareError(softwareText.installError + err.Error())
			return
		}
		ctx, cancel := context.WithTimeout(s.Ctx, 20*time.Second)
		s.SoftwareUpdate.revision++
		revision := s.SoftwareUpdate.revision
		s.SoftwareUpdate.cancel = cancel
		s.SoftwareUpdate.Busy = true
		s.SoftwareUpdate.Installing = true
		s.setSoftwareStatus(softwareText.preparing)
		downloaded := s.SoftwareUpdate.Downloaded
		pending := s.SoftwarePending
		prepare := s.PrepareSoftware
		if prepare == nil {
			prepare = func(ctx context.Context, target string, downloaded update.Download, args []string) (softwareInstaller, error) {
				return update.PrepareUpdate(ctx, target, downloaded, args)
			}
		}
		args := append([]string(nil), os.Args[1:]...)
		go func() {
			var installer softwareInstaller
			var err error
			invalidPending := false
			if pending != nil {
				err = s.validateSoftwarePending(pending)
				invalidPending = err != nil
			}
			if err == nil {
				installer, err = prepare(ctx, executable, downloaded, args)
			}
			if err != nil && ctx.Err() == nil && pending != nil {
				invalidPending = s.validateSoftwarePending(pending) != nil
			}
			if installer != nil {
				context.AfterFunc(s.Ctx, installer.Abort)
			}
			if ctx.Err() != nil {
				if installer != nil {
					installer.Abort()
				}
				installer = nil
				err = ctx.Err()
			}
			s.Update(func() {
				cancel()
				if revision != s.SoftwareUpdate.revision || s.Ctx.Err() != nil {
					if installer != nil {
						installer.Abort()
					}
					return
				}
				s.SoftwareUpdate.cancel = nil
				s.SoftwareUpdate.Busy = false
				if err != nil {
					s.SoftwareUpdate.Installing = false
					s.setSoftwareError(softwareText.installError + err.Error() + softwareText.unchanged)
					if invalidPending {
						s.discardInvalidSoftwarePending(pending)
					}
					return
				}
				s.SoftwareUpdate.Installer = installer
				s.setSoftwareStatus(softwareText.installing)
				if s.Quit != nil {
					s.Quit()
				}
			})
		}()
	case s.SoftwareUpdate.Downloaded.Package != "":
		if s.OpenSoftwareFile == nil {
			return
		}
		if err := update.VerifyDownload(s.SoftwareUpdate.Downloaded); err != nil {
			s.setSoftwareError(softwareText.openError + err.Error())
			return
		}
		if err := s.OpenSoftwareFile(s.SoftwareUpdate.Downloaded.Package); err != nil {
			s.setSoftwareError(softwareText.openError + err.Error())
			return
		}
		s.setSoftwareStatus(softwareText.manualDetail)
	}
}

func (s *State) commitSoftwareUpdate() bool {
	if s.SoftwareUpdate.Installer == nil || !s.SoftwareUpdate.Installing {
		s.abortSoftwareUpdate()
		return true
	}
	if err := s.SoftwareUpdate.Installer.Commit(); err != nil {
		s.SoftwareUpdate.Installer.Abort()
		s.SoftwareUpdate.Installer = nil
		s.SoftwareUpdate.Installing = false
		s.setSoftwareError(softwareText.installError + err.Error() + softwareText.unchanged)
		return false
	}
	s.SoftwareUpdate.Committed = true
	return true
}

func (s *State) abortSoftwareUpdate() {
	if s.SoftwareUpdate.Committed {
		return
	}
	wasBusy := s.SoftwareUpdate.Busy
	wasInstalling := s.SoftwareUpdate.Installing
	s.cancelSoftwareOperation()
	s.SoftwareUpdate.Busy = false
	if wasInstalling {
		s.SoftwareUpdate.Installing = false
	}
	if wasBusy || wasInstalling {
		s.setSoftwareStatus(softwareText.cancelled)
	}
}

type softwareDialogNavigation struct {
	origin        ui.Rect
	triggerKey    string
	keyboard      bool
	wasOpen       bool
	focusClose    bool
	restoreFocus  bool
	lastPanelRect ui.Rect
	reducedExitAt time.Time
}

func (s *State) openSoftwareUpdateDialog(triggerKey string, origin ui.Rect, keyboard bool) {
	s.softwareDialogNav = softwareDialogNavigation{
		origin:     origin,
		triggerKey: triggerKey,
		keyboard:   keyboard,
		focusClose: true,
	}
	s.SoftwareUpdate.Dialog = true
}

func (s *State) closeSoftwareUpdateDialog() {
	s.SoftwareUpdate.Dialog = false
	s.softwareDialogNav.focusClose = false
	if s.softwareDialogNav.triggerKey != "" {
		s.softwareDialogNav.restoreFocus = true
	}
}

func (s *State) restoreSoftwareDialogFocus(c *ui.Context, triggerKey string, target ui.Element) {
	nav := &s.softwareDialogNav
	if s.SoftwareUpdate.Dialog || !nav.restoreFocus || nav.triggerKey != triggerKey || !target.Valid() {
		return
	}
	nav.restoreFocus = false
	if target.IsDisabled() {
		return
	}
	if target.InView() {
		target.Focus(ui.FocusOptions{PreventScroll: true})
		return
	}
	target.Focus()
}

func (s *State) softwareNotice(c *ui.Context) {
	motion := &s.softwareNoticeMotion
	motion.returnTo = ui.Rect{}
	tag := s.SoftwareUpdate.Offer.Release.Tag
	if !s.SoftwareUpdate.Available {
		tag = ""
	}
	if tag != motion.labelText {
		motion.labelText, motion.sourceLabel = tag, attachedPanelLabel{}
	}
	if !s.SoftwareUpdate.Available && s.SoftwareUpdate.StartupError == "" {
		s.clearReducedReveal("software-notice-banner")
		return
	}
	message := s.SoftwareUpdate.StartupError
	if s.SoftwareUpdate.Available {
		message = softwareText.available + s.SoftwareUpdate.Offer.Release.Tag
	}
	if message == "" {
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
	if s.SoftwarePending != nil && s.softwareRestartReady() {
		banner.Children(func() {
			restartText := fmt.Sprintf(softwareText.downloadedRestart, s.SoftwareUpdate.Offer.Release.Tag)
			restart := compactQuiet(c, "restart-software-update", restartText, s.installSoftware).
				TextColor(pal.accentInk).
				Disabled(s.Busy || s.SoftwareUpdate.Busy || s.SoftwareUpdate.Installing)
			if !restart.Hovered() {
				restart.Background(pal.accentWash)
			}
			motion.captureSourceLabel(restart, restartText, tag, font, compactPaddingX, compactPaddingY)
			openBtn = compactQuiet(c, "open-software-update", softwareText.notes, func() {
				openFromNotice(openBtn)
			})
		})
	} else {
		banner.Children(func() {
			text := ui.Text(c, message).FontSize(font.Size).FontWeight(font.Weight).TextColor(pal.ink).LineHeight(1.5).Grow(1).MinWidth(0)
			font.LineHeight = 1.5
			if tag != "" {
				motion.captureSourceLabel(text.Background(pal.accentWash), message, tag, font, 0, 0)
			}
			openBtn = compactQuiet(c, "open-software-update", softwareText.notes, func() {
				openFromNotice(openBtn)
			})
		})
	}
	s.restoreSoftwareDialogFocus(c, "open-software-update", openBtn)
	s.applyReducedReveal(c, "software-notice-banner", banner)
}

func (s *State) softwareUpdateProgress(c *ui.Context, scope string) {
	key := "software-update-progress-" + scope
	if s.SoftwareUpdate.Busy && s.SoftwareUpdate.Total > 0 {
		progress := float64(s.SoftwareUpdate.Progress) / float64(s.SoftwareUpdate.Total)
		row := ui.Row(c.Key(key)).FillWidth().AlignItems(ui.Center).Gap(controlGap).
			Transition(s.collapseShiftTransition(c)).Children(func() {
			bar := ui.Box(c.Key(key + "-bar")).Grow(1)
			val := bar.Animate("value", float32(progress), 320*time.Millisecond)
			bar.Children(func() {
				ui.Progress(c, float64(val)).Label("更新下载进度").FillWidth()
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
	ui.Column(c).Gap(16).Children(func() {
		heading(c, softwareText.title)
		ui.Row(c).Wrap().AlignItems(ui.Center).Gap(24).Children(func() {
			ui.Text(c, softwareText.current+"："+updateVersionLabel(version)).FontSize(textSize(c, textBody)).FontWeight(500).TextColor(pal.ink).LineHeight(1.5).Grow(1).MinWidth(textSize(c, textBody) * 10)
			automatic := s.SoftwareAuto
			ui.Checkbox(c.Key("software-auto"), &automatic, softwareText.automatic).OnChange(func() {
				s.setSoftwareAutomatic(automatic)
			}).Disabled(s.Busy || s.SoftwareUpdate.Busy)
			autoDownload := s.SoftwareAutoDownload
			ui.Checkbox(c.Key("software-auto-download"), &autoDownload, softwareText.autoDownload).OnChange(func() {
				s.setSoftwareAutoDownload(autoDownload)
			}).Disabled(s.Busy || s.SoftwareUpdate.Busy)
		})
		if update.Development(version) {
			caption(c, softwareText.disabled)
		}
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
		if s.SoftwareUpdate.StartupError != "" {
			startupErr := ui.Box(c.Key("software-update-startup-error-settings")).FillWidth().
				Transition(s.collapseShiftTransition(c)).
				Children(func() {
					ui.Text(c, s.SoftwareUpdate.StartupError).FontSize(textSize(c, textMeta)).TextColor(pal.errorInk).LineHeight(1.5)
				})
			s.applyReducedReveal(c, "software-update-startup-error-settings", startupErr)
		} else {
			s.clearReducedReveal("software-update-startup-error-settings")
		}
		s.softwareUpdateProgress(c, "settings")
		ui.Row(c.Key("software-update-actions")).Wrap().Gap(12).Transition(s.panelPositionTransition(c)).Children(func() {
			var checkBtn ui.Element
			checkBtn = secondary(c, "software-check", softwareText.check, func() {
				s.softwareDialogNav = softwareDialogNavigation{
					origin:     checkBtn.Bounds(),
					triggerKey: "software-check",
					keyboard:   checkBtn.FocusVisible(),
					focusClose: true,
				}
				s.checkSoftware(true)
			}).Disabled(s.Busy || s.SoftwareUpdate.Busy)
			s.restoreSoftwareDialogFocus(c, "software-check", checkBtn)
			switch {
			case s.SoftwareUpdate.Busy:
				quiet(c, "software-cancel", softwareText.cancel, s.cancelSoftwareDownload)
			case s.softwareRestartReady():
				primary(c, "software-install", softwareText.install, s.installSoftware).Disabled(s.Busy || s.SoftwareUpdate.Installing)
			case s.SoftwareUpdate.Downloaded.Package != "":
				primary(c, "software-open-installer", softwareText.manualInstall, s.installSoftware).Disabled(s.Busy)
			case s.SoftwareUpdate.Available && !s.SoftwareUpdate.Installing:
				primary(c, "software-download", softwareText.download, s.downloadSoftware).Disabled(s.Busy)
			}
			if s.SoftwareUpdate.Offer.Release.Tag != "" {
				var notesBtn ui.Element
				notesBtn = quiet(c, "software-notes", softwareText.notes, func() {
					s.openSoftwareUpdateDialog("software-notes", notesBtn.Bounds(), notesBtn.FocusVisible())
				})
				s.restoreSoftwareDialogFocus(c, "software-notes", notesBtn)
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
}

func softwareNotesTheme(c *ui.Context) *markdown.Theme {
	pal := colors(c)
	muted, border := pal.muted, pal.outline
	if c.Preferences().HighContrast {
		muted, border = c.Theme().TextMuted, c.Theme().Border
	}
	return &markdown.Theme{
		FontSize:     textSize(c, textBody),
		Font:         uiFontFamily,
		LineHeight:   1.5,
		Text:         pal.ink,
		Muted:        muted,
		Link:         pal.accentInk,
		LinkWeight:   500,
		Strong:       pal.ink,
		StrongWeight: 600,
		Code:         pal.ink,
		// Sunken tint keeps inline code legible on dialogSurface in both light and dark themes.
		CodeBackground: pal.sunken,
		CodeSize:       0.875,
		// Scale headings below the 22 DIP dialog title while keeping H6 at the 14 DIP floor.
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
	nav := &s.softwareDialogNav
	if s.windowResized {
		nav.origin = ui.Rect{}
		nav.reducedExitAt = time.Time{}
	}
	open := s.SoftwareUpdate.Dialog
	motion := &s.softwareNoticeMotion
	measured := false
	if nav.triggerKey == "open-software-update" {
		measured = motion.prepare(c, open, nav.origin, motion.returnTo, nav.keyboard, s.reducedMotion(c), s.windowResized, 280*time.Millisecond, 200*time.Millisecond)
	} else if motion.open || motion.duration > 0 {
		motion.open, motion.managed, motion.duration = false, false, 0
		motion.panel, motion.shown = browsePanelImage{}, attachedPanelFrame{}
	}
	if open && !nav.wasOpen {
		nav.wasOpen = true
		nav.focusClose = true
		nav.restoreFocus = false
		nav.reducedExitAt = time.Time{}
	} else if !open && nav.wasOpen {
		nav.wasOpen = false
		nav.focusClose = false
		if !measured && s.reducedMotion(c) && !s.windowResized && browseRectVisible(nav.lastPanelRect) {
			nav.reducedExitAt = c.Now()
		}
		if nav.triggerKey != "" {
			nav.restoreFocus = true
			c.Invalidate()
		}
	}
	if !open {
		if s.softwareNotesMarkdown != nil {
			s.softwareNotesMarkdown.Anchor = ""
		}
		s.clearReducedReveal("software-update-release-body")
		s.clearReducedReveal("software-update-status-dialog")
		s.clearReducedReveal("software-update-startup-error-dialog")
		s.clearReducedReveal("software-update-progress-dialog")
		s.clearReducedReveal("software-update-error-dialog")
	}
	pal := colors(c)
	ui.Overlay(c, func() {
		// Keep a persistent overlay host so backdrop and panel exit independently
		// back toward the source trigger instead of dropping panel's Exit transition.
		host := ui.Box(c.Key("software-update-modal-host")).Absolute().Left(0).Top(0).Right(0).Bottom(0).Center()
		if !open {
			host.IgnoreInput(true).AccessHidden(true)
			if measured {
				host.Children(func() { motion.paint(c, "software-update", pal.accentWash, 0) })
			} else if !nav.reducedExitAt.IsZero() {
				host.Children(func() {
					s.paintReducedDialogExit(c, "software-update", &nav.reducedExitAt, nav.lastPanelRect, radiusDialog)
				})
			}
			return
		}
		host.Modal()
		if host.OverlayShortcut(0, ui.KeyEscape) {
			s.closeSoftwareUpdateDialog()
		}
		panelTransition := s.softwareUpdatePanelTransition(c, nav.origin, nav.keyboard)
		if measured {
			panelTransition = ui.ElementTransition{Duration: -1}
			motion.labelBox = ui.Rect{}
		}
		host.Children(func() {
			backdrop := ui.Box(c.Key("software-update-backdrop")).Absolute().Left(0).Top(0).Right(0).Bottom(0).
				ZIndex(0).OnClick(func() { s.closeSoftwareUpdateDialog() })
			panel := ui.Box(c.Key("software-update-panel")).Role(ui.RoleDialog).ZIndex(1).
				Draw(func(_ *ui.Painter, bounds ui.Rect) { nav.lastPanelRect = bounds }).
				OnClick(func() {})
			panel.Children(func() {
				s.dialogContentWithFooterTransition(c, backdrop, panel, "software-update", "software-update-content", 620, radiusDialog, panelTransition, func() {
					pageTitle(c, softwareText.title)
					offer := s.SoftwareUpdate.Offer
					if offer.Release.Tag != "" {
						releaseBody := ui.Column(c.Key("software-update-release-body")).FillWidth().Gap(16).
							Transition(s.listBodyTransition(c, true)).
							Children(func() {
								tag := heading(c, offer.Release.Tag)
								if measured && motion.labelText == offer.Release.Tag {
									motion.measurePanelLabel(tag, offer.Release.Tag, ui.Font{
										Family: c.Theme().Font, Size: textSize(c, textSection), Weight: 600, LineHeight: 1.35,
									})
								}
								if offer.Available {
									ui.Text(c, softwareText.available+updateVersionLabel(version)+" → "+offer.Release.Tag).FontSize(textSize(c, textBody)).LineHeight(1.5).TextColor(pal.ink)
								}
								notes := strings.TrimSpace(offer.Release.Notes)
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
					if s.SoftwareUpdate.StartupError != "" {
						startupErr := ui.Box(c.Key("software-update-startup-error-dialog")).FillWidth().
							Transition(s.collapseShiftTransition(c)).
							Children(func() {
								ui.Text(c, s.SoftwareUpdate.StartupError).FontSize(textSize(c, textMeta)).TextColor(pal.errorInk).LineHeight(1.5)
							})
						s.applyReducedReveal(c, "software-update-startup-error-dialog", startupErr)
					} else {
						s.clearReducedReveal("software-update-startup-error-dialog")
					}
					s.softwareUpdateProgress(c, "dialog")
					if s.softwareSelfUpdating(offer) {
						detail := softwareText.archiveDetail
						if softwareOfferMode(offer) == update.ModeDebian {
							detail = softwareText.debianDetail
						}
						ui.Box(c.Key("software-update-detail-dialog")).FillWidth().Transition(s.panelPositionTransition(c)).Children(func() {
							caption(c, detail)
						})
					} else if offer.Available {
						detail := softwareText.manualWindows
						if s.Platform == "darwin" {
							detail = softwareText.manualMac
						} else if s.Platform == "linux" {
							detail = softwareText.manualLinux
						}
						ui.Box(c.Key("software-update-detail-dialog")).FillWidth().Transition(s.panelPositionTransition(c)).Children(func() {
							caption(c, detail)
						})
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
					if nav.focusClose && closeBtn.Valid() {
						nav.focusClose = false
						closeBtn.Focus(ui.FocusOptions{PreventScroll: true})
					}
					if s.SoftwareUpdate.Busy {
						quiet(c, "software-dialog-cancel", softwareText.cancel, s.cancelSoftwareDownload)
					}
					if s.SoftwareUpdate.Available && !s.SoftwareUpdate.Busy && s.SoftwareUpdate.Downloaded.Package == "" {
						secondary(c, "software-dialog-download", softwareText.download, s.downloadSoftware).Disabled(s.Busy)
					}
					if s.softwareRestartReady() {
						primary(c, "software-dialog-install", softwareText.install, s.installSoftware).Disabled(s.Busy || s.SoftwareUpdate.Installing)
					} else if s.SoftwareUpdate.Downloaded.Package != "" {
						primary(c, "software-dialog-open", softwareText.manualInstall, s.installSoftware).Disabled(s.Busy)
					}
					if s.SoftwareUpdate.Error != "" {
						quiet(c, "software-retry", softwareText.retry, func() {
							if s.SoftwareUpdate.Downloaded.Package != "" {
								s.installSoftware()
							} else if s.SoftwareUpdate.Available {
								s.downloadSoftware()
							} else {
								s.checkSoftware(true)
							}
						}).Disabled(s.SoftwareUpdate.Busy)
					}
				}, measured)
			})
			if measured {
				motion.mount(c, "software-update", backdrop, panel, pal.accentWash, 0)
			}
		})
	})
}
