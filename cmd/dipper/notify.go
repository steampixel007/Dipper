package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

var notifyText = struct {
	sectionTitle    string
	enableLabel     string
	silentLabel     string
	singleTitle     string
	singleBody      string
	singleBodyTitle string
	batchTitle      string
	batchBody       string
	saveError       string
}{
	sectionTitle:    "更新提醒",
	enableLabel:     "新剧集下载完成时发送桌面通知",
	silentLabel:     "桌面通知静音",
	singleTitle:     "《%s》已下载完成",
	singleBody:      "%s 已就绪，点击打开剧集库观看",
	singleBodyTitle: "新剧集已就绪，点击打开剧集库观看",
	batchTitle:      "《%s》已下载完成 %d 集",
	batchBody:       "点击打开剧集库观看",
	saveError:       "提醒设置保存失败：",
}

type downloadNotice struct {
	AnimeID        string
	SubscriptionID string
	Title          string
	Body           string
	CoverURL       string
	CoverBytes     []byte
	Silent         bool
}

type notifyBatch struct {
	AnimeID        string
	SubscriptionID string
	AnimeTitle     string
	Episodes       []string
	timer          *time.Timer
}

func (s *State) observeDownloadCompletions(downloads []Download) {
	if s.knownCompletion == nil {
		s.knownCompletion = map[string]bool{}
	}
	if !s.completionInitialized {
		for _, d := range downloads {
			s.knownCompletion[d.ID] = d.Progress >= 1 || !d.CompletedAt.IsZero()
		}
		s.completionInitialized = true
		return
	}

	var newlyCompleted []Download
	for _, d := range downloads {
		wasDone := s.knownCompletion[d.ID]
		switch {
		case d.Progress >= 1 && !d.Failed:
			s.knownCompletion[d.ID] = true
			if !wasDone {
				newlyCompleted = append(newlyCompleted, d)
			}
		case d.Progress < 1 && !d.Failed:
			// Only reset completion history when a task genuinely restarts
			// downloading, never on a transient error (e.g. checkpointErr)
			// attached to an already-completed download.
			s.knownCompletion[d.ID] = false
		}
	}
	if len(newlyCompleted) == 0 {
		return
	}

	hashes := make([]string, 0, len(newlyCompleted))
	for _, d := range newlyCompleted {
		hashes = append(hashes, d.ID)
	}
	if s.Core != nil {
		ctx := s.Ctx
		if ctx == nil {
			ctx = context.Background()
		}
		coreRef := s.Core
		go func() {
			_ = coreRef.RecordTaskCompleted(ctx, hashes)
		}()
	}

	if !s.NotifyDownloadComplete {
		return
	}
	for _, d := range newlyCompleted {
		s.enqueueDownloadNotification(d)
	}
}

func (s *State) subscriptionForAnime(animeID string) (Subscription, bool) {
	for _, sub := range s.Subscriptions {
		if sub.AnimeID == animeID {
			return sub, true
		}
	}
	return Subscription{}, false
}

func (s *State) enqueueDownloadNotification(d Download) {
	if s.notifyBatches == nil {
		s.notifyBatches = map[string]*notifyBatch{}
	}
	batch := s.notifyBatches[d.AnimeID]
	if batch == nil {
		sub, _ := s.subscriptionForAnime(d.AnimeID)
		batch = &notifyBatch{
			AnimeID:        d.AnimeID,
			SubscriptionID: sub.ID,
			AnimeTitle:     s.anime(d.AnimeID).Title,
		}
		s.notifyBatches[d.AnimeID] = batch
	}
	ep := ""
	if strings.TrimSpace(d.Episode) != "" {
		ep = episodeLabel(d.Episode)
	}
	batch.Episodes = append(batch.Episodes, ep)

	if s.notifyDebounce <= 0 {
		s.flushNotifyBatch(d.AnimeID)
		return
	}
	if batch.timer != nil {
		batch.timer.Stop()
	}
	animeID := d.AnimeID
	batch.timer = time.AfterFunc(s.notifyDebounce, func() {
		s.Update(func() {
			s.flushNotifyBatch(animeID)
		})
	})
}

func (s *State) flushNotifyBatch(animeID string) {
	batch := s.notifyBatches[animeID]
	if batch == nil {
		return
	}
	if batch.timer != nil {
		batch.timer.Stop()
		batch.timer = nil
	}
	delete(s.notifyBatches, animeID)
	if len(batch.Episodes) == 0 || !s.NotifyDownloadComplete {
		return
	}

	title := batch.AnimeTitle
	if title == "" {
		title = "追番更新"
	}
	var noticeTitle, noticeBody string
	if len(batch.Episodes) == 1 {
		noticeTitle = fmt.Sprintf(notifyText.singleTitle, title)
		if batch.Episodes[0] != "" {
			noticeBody = fmt.Sprintf(notifyText.singleBody, batch.Episodes[0])
		} else {
			noticeBody = notifyText.singleBodyTitle
		}
	} else {
		noticeTitle = fmt.Sprintf(notifyText.batchTitle, title, len(batch.Episodes))
		noticeBody = notifyText.batchBody
	}

	notice := downloadNotice{
		AnimeID:        batch.AnimeID,
		SubscriptionID: batch.SubscriptionID,
		Title:          noticeTitle,
		Body:           noticeBody,
		CoverURL:       coverURL(s.anime(batch.AnimeID).Cover),
		Silent:         s.NotifySilent,
	}
	if s.SendNotification != nil {
		s.SendNotification(notice)
	}
}

func (s *State) deliverNotificationAsync(n downloadNotice, deliver func(downloadNotice)) {
	if deliver == nil {
		return
	}
	coverDir := s.CoverDir
	ctx := s.Ctx
	go func() {
		if ctx != nil && ctx.Err() != nil {
			return
		}
		if len(n.CoverBytes) == 0 && n.CoverURL != "" {
			n.CoverBytes = s.readCachedCoverBytes(coverDir, n.CoverURL)
		}
		if ctx != nil && ctx.Err() != nil {
			return
		}
		deliver(n)
	}()
}

func (s *State) readCachedCoverBytes(coverDir, url string) []byte {
	if coverDir == "" || url == "" {
		return nil
	}
	hash := coverCacheKey(url)
	data, ok := s.coverLoader.disk.read(coverDir, hash)
	if !ok || len(data) == 0 {
		data, ok = s.coverLoader.preparedDisk.read(preparedCoverDir(coverDir), hash)
	}
	if !ok || len(data) == 0 {
		return nil
	}
	return data
}

func (s *State) cachedCoverBytes(animeID string) []byte {
	return s.readCachedCoverBytes(s.CoverDir, coverURL(s.anime(animeID).Cover))
}

func (s *State) handleNotificationClick(animeID, subID string) {
	if s.ShowWindow != nil {
		s.ShowWindow()
	}
	if subID != "" {
		if _, ok := s.subscription(subID); ok {
			s.openLibrary(subID)
			return
		}
	}
	if sub, ok := s.subscriptionForAnime(animeID); ok {
		s.openLibrary(sub.ID)
		return
	}
	s.enterPage("following")
}

func (s *State) cancelNotifyTimers() {
	for _, b := range s.notifyBatches {
		if b != nil && b.timer != nil {
			b.timer.Stop()
			b.timer = nil
		}
	}
	clear(s.notifyBatches)
}

func (s *State) setNotifyDownloadComplete(enabled bool) {
	if s.Busy {
		return
	}
	prev := s.NotifyDownloadComplete
	s.NotifyDownloadComplete = enabled
	if err := s.savePreferences(); err != nil {
		s.NotifyDownloadComplete = prev
		s.SaveError = notifyText.saveError + err.Error()
		return
	}
	s.SaveError = ""
}

func (s *State) setNotifySilent(silent bool) {
	if s.Busy {
		return
	}
	prev := s.NotifySilent
	s.NotifySilent = silent
	if err := s.savePreferences(); err != nil {
		s.NotifySilent = prev
		s.SaveError = notifyText.saveError + err.Error()
		return
	}
	s.SaveError = ""
}

func (s *State) notificationSettings(c *ui.Context) {
	pal := colors(c)
	enabled := s.NotifyDownloadComplete
	silent := s.NotifySilent
	ui.Column(c).FillWidth().Gap(16).Children(func() {
		heading(c, notifyText.sectionTitle)
		ui.Column(c).FillWidth().Gap(0).Children(func() {
			ui.Box(c).FillWidth().Padding(0, 0, 12, 0).Children(func() {
				ui.Checkbox(c.Key("notify-download-complete"), &enabled, notifyText.enableLabel).
					OnChange(func() { s.setNotifyDownloadComplete(enabled) }).Disabled(s.Busy)
			})
			if s.NotifyDownloadComplete {
				panel := ui.Column(c.Key("notify-silent-panel")).FillWidth().Gap(0).
					Transition(s.collapseShiftTransition(c)).
					Children(func() {
						ui.Divider(c).Background(pal.line)
						ui.Box(c).FillWidth().Padding(12, 0, 0, 0).Children(func() {
							ui.Checkbox(c.Key("notify-silent"), &silent, notifyText.silentLabel).
								OnChange(func() { s.setNotifySilent(silent) }).Disabled(s.Busy)
						})
					})
				s.applyReducedReveal(c, "notify-silent-panel", panel)
			} else {
				s.clearReducedReveal("notify-silent-panel")
			}
		})
	})
}
