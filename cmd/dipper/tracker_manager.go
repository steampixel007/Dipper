package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/steampixel007/Dipper/internal/core"
	"github.com/steampixel007/Dipper/internal/trackers"
)

type trackerManagerDraft struct {
	automaticOn bool
	lists       []core.TrackerList
	listInput   string
	manualText  string
	message     string
	failed      bool
	reading     bool
}

func (s *State) openTrackerManager() {
	s.trackerManager = &trackerManagerDraft{
		automaticOn: !s.AutomaticTrackersDisabled,
		lists:       slices.Clone(s.TrackerLists),
		manualText:  strings.Join(core.ParseTrackers(s.ExtraTrackers), "\n"),
	}
	s.trackerManagerOpen = true
}

func (draft *trackerManagerDraft) report(message string, failed bool) {
	draft.message, draft.failed = message, failed
}

func (s *State) fetchTrackerList(ctx context.Context, address string) (core.TrackerList, error) {
	fetch := s.trackerFetcher
	if fetch == nil {
		fetch = trackers.FetchHTTP
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	return trackers.ReadSubscription(ctx, address, fetch)
}

func (s *State) readTrackerList(draft *trackerManagerDraft, index int) {
	if draft.reading || s.Update == nil {
		return
	}
	address := strings.TrimSpace(draft.listInput)
	if index >= 0 {
		if index >= len(draft.lists) {
			return
		}
		address = draft.lists[index].URL
	} else {
		if !core.ValidTrackerListURL(address) {
			draft.report("请输入以 http:// 或 https:// 开头的在线清单链接。", true)
			return
		}
		if slices.ContainsFunc(draft.lists, func(list core.TrackerList) bool { return list.URL == address }) {
			draft.report("已经添加了这个清单。", true)
			return
		}
		if len(draft.lists) >= core.MaxTrackerLists {
			draft.report(fmt.Sprintf("最多可添加 %d 份在线清单。", core.MaxTrackerLists), true)
			return
		}
	}
	draft.reading = true
	draft.report("正在读取在线清单…", false)
	go func() {
		list, err := s.fetchTrackerList(s.Ctx, address)
		s.Update(func() {
			if !s.trackerManagerOpen || s.trackerManager != draft {
				return
			}
			draft.reading = false
			if err != nil {
				message := "无法读取清单。请检查链接和网络，确认它是每行一个地址的纯文本文件。"
				if index >= 0 {
					message = "更新失败，已保留上次读取的地址。"
				}
				draft.report(message, true)
				return
			}
			if index >= 0 {
				target := slices.IndexFunc(draft.lists, func(existing core.TrackerList) bool { return existing.URL == address })
				if target >= 0 {
					list.Disabled = draft.lists[target].Disabled
					draft.lists[target] = list
				}
				draft.report("清单已更新，保存修改后生效。", false)
				return
			}
			if !slices.ContainsFunc(draft.lists, func(existing core.TrackerList) bool { return existing.URL == list.URL }) {
				draft.lists = append(draft.lists, list)
			}
			draft.listInput = ""
			draft.report(fmt.Sprintf("已添加清单（%d 个地址），保存修改后生效。", len(list.Trackers)), false)
		})
	}()
}

func (s *State) saveTrackerSettings(manual string, lists []core.TrackerList, disabled []string, automaticOff bool) error {
	settings, err := s.Core.GetSettings()
	if err != nil {
		return err
	}
	settings.ExtraTrackers, settings.TrackerLists = manual, lists
	settings.DisabledTrackers = disabled
	settings.AutomaticTrackersDisabled = automaticOff
	if err := s.Core.SetSettings(settings); err != nil {
		return err
	}
	s.ExtraTrackers, s.TrackerLists = manual, lists
	s.DisabledTrackers = slices.Clone(disabled)
	if s.Engine != nil {
		s.Engine.SetTrackerSettings(settings.ActiveExtraTrackers(), disabled)
	}
	if s.AutomaticTrackersDisabled != automaticOff {
		s.AutomaticTrackersDisabled = automaticOff
		s.applyAutomaticTrackerList()
	}
	return nil
}

func (s *State) saveTrackerManager(draft *trackerManagerDraft) {
	if s.Core == nil || s.Busy || draft.reading {
		return
	}
	if err := core.ValidateTrackers(draft.manualText); err != nil {
		var invalid *core.TrackerError
		if errors.As(err, &invalid) {
			draft.report("无法识别这个下载来源地址 "+strconv.Quote(invalid.Line)+"。", true)
		} else {
			draft.report("无法识别下载来源地址，请检查格式。", true)
		}
		return
	}
	manual := core.ParseTrackers(draft.manualText)
	var disabled []string
	if len(s.DisabledTrackers) > 0 {
		previousManual := core.ParseTrackers(s.ExtraTrackers)
		previousSet := make(map[string]struct{}, len(previousManual))
		for _, address := range previousManual {
			previousSet[address] = struct{}{}
		}
		addedManual := make(map[string]struct{}, len(manual))
		for _, address := range manual {
			if _, existed := previousSet[address]; !existed {
				addedManual[address] = struct{}{}
			}
		}
		for _, address := range s.DisabledTrackers {
			if _, restored := addedManual[address]; !restored {
				disabled = append(disabled, address)
			}
		}
	}
	automaticOff := !draft.automaticOn
	restoreAutomatic := s.AutomaticTrackersDisabled && !automaticOff
	if err := s.saveTrackerSettings(strings.Join(manual, "\n"), draft.lists, disabled, automaticOff); err != nil {
		draft.report("无法保存下载来源设置，请重试。", true)
		return
	}
	s.trackerManagerOpen, s.trackerManager = false, nil
	s.closeModalDialog(&s.trackerDialogNav)
	if restoreAutomatic {
		s.refreshAutomaticTrackerList()
	}
}

func activeAutomaticTrackers(list trackers.List, disabled bool) []string {
	if disabled {
		return nil
	}
	return list.URLs
}

func (s *State) applyAutomaticTrackerList() {
	if s.Engine != nil {
		s.Engine.SetRemoteTrackers(activeAutomaticTrackers(s.trackerAutomatic, s.AutomaticTrackersDisabled))
	}
}

func (s *State) refreshAutomaticTrackerList() {
	if s.AutomaticTrackersDisabled || s.automaticTrackerRefreshRunning || s.Update == nil ||
		s.Ctx == nil || !s.trackerAutomatic.Stale(time.Now()) {
		return
	}
	path := filepath.Join(s.Dir, "trackers.json")
	fetch := s.trackerFetcher
	if fetch == nil {
		fetch = trackers.FetchHTTP
	}
	s.automaticTrackerRefreshRunning = true
	go func() {
		ctx, cancel := context.WithTimeout(s.Ctx, 30*time.Second)
		defer cancel()
		list, err := trackers.Refresh(ctx, path, time.Now(), fetch)
		if err != nil {
			slog.Warn("tracker list refresh failed", "error", err)
		}
		s.Update(func() {
			s.automaticTrackerRefreshRunning = false
			s.trackerAutomatic = list
			s.applyAutomaticTrackerList()
		})
	}()
}

func (s *State) refreshTrackerSubscriptions() {
	if s.trackerRefreshRunning || s.trackerManagerOpen || s.Core == nil || s.Update == nil {
		return
	}
	var stale []core.TrackerList
	now := time.Now()
	for _, list := range s.TrackerLists {
		if !list.Disabled && now.Sub(list.FetchedAt) >= trackers.RefreshAfter {
			stale = append(stale, list)
		}
	}
	if len(stale) == 0 {
		return
	}
	s.trackerRefreshRunning = true
	go func() {
		fresh := make(map[string]core.TrackerList)
		for _, list := range stale {
			if s.Ctx.Err() != nil {
				break
			}
			if updated, err := s.fetchTrackerList(s.Ctx, list.URL); err == nil {
				fresh[list.URL] = updated
			}
		}
		s.Update(func() {
			s.trackerRefreshRunning = false
			if s.trackerManagerOpen || len(fresh) == 0 {
				return
			}
			lists := slices.Clone(s.TrackerLists)
			changed := false
			for index, list := range lists {
				for _, previous := range stale {
					if updated, ok := fresh[list.URL]; ok && !list.Disabled && previous.URL == list.URL && previous.FetchedAt.Equal(list.FetchedAt) {
						lists[index], changed = updated, true
						break
					}
				}
			}
			if changed {
				if err := s.saveTrackerSettings(s.ExtraTrackers, lists, s.DisabledTrackers, s.AutomaticTrackersDisabled); err != nil {
					slog.Warn("save refreshed tracker subscriptions", "error", err)
				}
			}
		})
	}()
}
