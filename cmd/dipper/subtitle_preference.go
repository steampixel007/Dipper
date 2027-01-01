package main

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/steampixel007/Dipper/internal/core"
)

var subtitleLanguages = [...]struct {
	language core.SubtitleLanguage
	key      string
	label    string
}{
	{core.SubtitleSimplified, "simplified", "简体"},
	{core.SubtitleTraditional, "traditional", "繁体"},
	{core.SubtitleJapanese, "japanese", "日文"},
	{core.SubtitleEnglish, "english", "英文"},
}

type subtitleLanguageOrder [len(subtitleLanguages)]core.SubtitleLanguage

func (order subtitleLanguageOrder) rank(language core.SubtitleLanguage) int {
	for i, preferred := range order {
		if language&preferred != 0 {
			return len(order) - i
		}
	}
	return 0
}

func (order subtitleLanguageOrder) names(labels bool) []string {
	var names []string
	for _, language := range order {
		for _, choice := range subtitleLanguages {
			if choice.language == language {
				name := choice.key
				if labels {
					name = choice.label
				}
				names = append(names, name)
				break
			}
		}
	}
	return names
}

func parseSubtitleLanguageOrder(keys []string) subtitleLanguageOrder {
	var order subtitleLanguageOrder
	index := 0
	for _, key := range keys {
		for _, choice := range subtitleLanguages {
			if choice.key == key && order.rank(choice.language) == 0 {
				order[index] = choice.language
				index++
				break
			}
		}
	}
	return order
}

func (s *State) subtitlePreferenceSettings(c *ui.Context) {
	pal := colors(c)
	order := s.SubtitleLanguages
	labels := order.names(true)
	summary := "未设置"
	if len(labels) > 0 {
		summary = strings.Join(labels, " → ")
	}
	ui.Column(c.Key("settings-section-subtitle-language")).FillWidth().Gap(12).Transition(s.panelPositionTransition(c)).Children(func() {
		ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(12).Children(func() {
			ui.Column(c).Grow(1).MinWidth(min(float32(220), textSize(c, textBody)*10)).Gap(4).Children(func() {
				ui.Text(c, "字幕语言优先").FontSize(textSize(c, textBody)).FontWeight(500).TextColor(pal.ink).LineHeight(1.5)
				caption(c, summary)
			})
			label, accessLabel := "设置顺序", "设置字幕语言顺序"
			if s.showSubtitleLanguageOrder {
				label, accessLabel = "收起", "收起字幕语言顺序"
			}
			s.disclosureToggle(c, "subtitle-language-order-toggle", label, accessLabel, s.showSubtitleLanguageOrder, false, pal.accentInk, func() {
				s.showSubtitleLanguageOrder = !s.showSubtitleLanguageOrder
			})
		})
		if s.showSubtitleLanguageOrder {
			ui.Column(c.Key("subtitle-language-order-form")).FillWidth().Gap(8).Transition(s.collapseShiftTransition(c)).Children(func() {
				caption(c, "加上能看的字幕语言。集数差不多时，排在前面的优先。")
				for index, label := range labels {
					s.subtitleLanguageOrderRow(c, order, labels, index, label)
				}
				if len(labels) < len(subtitleLanguages) {
					s.addSubtitleLanguageControl(c, order, len(labels))
				}
			})
		}
	})
}

func (s *State) subtitleLanguageOrderRow(c *ui.Context, order subtitleLanguageOrder, labels []string, index int, label string) {
	ui.Row(c.Key("subtitle-order-" + label)).FillWidth().Wrap().AlignItems(ui.Center).Gap(8).
		Transition(s.panelPositionTransition(c)).Children(func() {
		ui.Text(c, label).FontSize(textSize(c, textBody)).TextColor(colors(c).ink).Grow(1)
		secondary(c, "up", "上移", func() {
			order[index], order[index-1] = order[index-1], order[index]
			s.setSubtitleLanguageOrder(order)
		}).Label("上移" + label).Disabled(index == 0 || s.Busy)
		secondary(c, "down", "下移", func() {
			order[index], order[index+1] = order[index+1], order[index]
			s.setSubtitleLanguageOrder(order)
		}).Label("下移" + label).Disabled(index == len(labels)-1 || s.Busy)
		secondary(c, "remove", "移除", func() {
			copy(order[index:], order[index+1:])
			order[len(order)-1] = core.SubtitleUnknown
			s.setSubtitleLanguageOrder(order)
		}).Label("移除" + label).Disabled(s.Busy)
	})
}

func (s *State) addSubtitleLanguageControl(c *ui.Context, order subtitleLanguageOrder, index int) {
	var options []string
	for _, choice := range subtitleLanguages {
		if order.rank(choice.language) == 0 {
			options = append(options, choice.label)
		}
	}
	const label = "添加字幕语言"
	selected := label
	s.glidingSelect(c, "add-subtitle-language", label, &selected, options, max(132, textSize(c, textControl)*7+32), s.Busy, func() {
		for _, choice := range subtitleLanguages {
			if selected == choice.label {
				order[index] = choice.language
				s.setSubtitleLanguageOrder(order)
				return
			}
		}
	}).AlignSelf(ui.Start)
}

func (s *State) setSubtitleLanguageOrder(order subtitleLanguageOrder) {
	if s.Busy || s.SubtitleLanguages == order {
		return
	}
	previous, previousFilter := s.SubtitleLanguages, s.SavedVersionLanguage
	s.SubtitleLanguages = order
	s.SavedVersionLanguage = core.SubtitleUnknown
	if err := s.savePreferences(); err != nil {
		s.SubtitleLanguages, s.SavedVersionLanguage = previous, previousFilter
		s.SaveError = "字幕语言顺序保存失败：" + err.Error()
		return
	}
	s.SaveError = ""
}
