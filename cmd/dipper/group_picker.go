package main

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

func groupRowKey(groupIDs []string, index int) string {
	if index < len(groupIDs) && groupIDs[index] != "" {
		return "group-id-" + groupIDs[index]
	}
	return fmt.Sprintf("group-%d", index)
}

func (s *State) filteredGroupIndices() []int {
	query := ""
	if s.GroupSearch != "" {
		query = strings.TrimSpace(normalize(s.GroupSearch))
	}
	matches := make([]int, 0, len(s.Groups))
	for index, name := range s.Groups {
		if query == "" || strings.Contains(normalize(name), query) {
			matches = append(matches, index)
		}
	}
	return matches
}

func (s *State) previewGroupIndex(matches []int) int {
	if s.hasGroup() {
		return s.Group
	}
	if len(matches) == 0 {
		return -1
	}
	if best := s.bestDefaultGroup(); best >= 0 && slices.Contains(matches, best) {
		return best
	}
	for _, idx := range matches {
		if idx >= 0 && idx < len(s.GroupIDs) && s.GroupIDs[idx] != "" {
			return idx
		}
	}
	return -1
}

func (s *State) comparingVersions() bool {
	return s.focusedVersionSetup() && s.hasGroup() && !s.TitleSetup
}

type groupPickerRow struct {
	index  int
	choice *versionChoice
}

func (s *State) groupVersions(idx int) (versions []versionOption, recommended int, partial bool) {
	if idx == s.Group {
		return s.Versions, s.recommendedVersion(), s.HistoryPreviewOnly
	}
	if idx >= len(s.GroupIDs) || s.GroupIDs[idx] == "" || s.followedGroup(s.GroupIDs[idx]) {
		return nil, -1, false
	}
	versions, recommended = s.groupPreviewSortedVersions(idx)
	partial = idx >= len(s.GroupCounts) || idx >= len(s.GroupPreviews) || len(s.GroupPreviews[idx]) != s.GroupCounts[idx]
	return versions, recommended, partial
}

func (s *State) groupPickerRows(matches []int, compare bool, recommended int) ([]groupPickerRow, []string, int) {
	rows := make([]groupPickerRow, 0, len(matches))
	keys := make([]string, 0, len(matches))
	groupCount := 0
	for _, idx := range matches {
		key := groupRowKey(s.GroupIDs, idx)
		var versions []versionOption
		var best int
		var partial bool
		if compare {
			versions, best, partial = s.groupVersions(idx)
		}
		indices, labels := s.matchingVersions(versions)
		if len(indices) == 0 {
			if len(versions) > 0 && (!partial || idx == s.Group) {
				continue
			}
			// Followed groups and incomplete previews still need the group-level action.
			groupCount++
			rows = append(rows, groupPickerRow{index: idx})
			keys = append(keys, key)
			continue
		}
		groupCount++
		for _, i := range indices {
			option := versions[i]
			choice := &versionChoice{
				key:         key + "-" + versionChoiceKey(option.ReleaseVersion),
				groupName:   s.Groups[idx],
				option:      option,
				previewOnly: partial,
				active:      idx == s.Group && s.Rule.Version != nil && *s.Rule.Version == option.ReleaseVersion,
				recommended: idx == recommended && i == best,
				ambiguous:   labels[versionCoreLabel(option.ReleaseVersion)] > 1,
			}
			rows = append(rows, groupPickerRow{index: idx, choice: choice})
			keys = append(keys, choice.key)
		}
	}
	return rows, keys, groupCount
}

func (s *State) groupPicker(c *ui.Context) {
	pal := colors(c)
	query := strings.TrimSpace(normalize(s.GroupSearch))
	matches := s.filteredGroupIndices()
	recommended := s.bestDefaultGroup()
	previewIdx := s.previewGroupIndex(matches)
	compare := s.comparingVersions()
	rows, keys, groupCount := s.groupPickerRows(matches, compare, recommended)
	if compare {
		if len(s.Groups) > 1 || len(s.Versions) > 1 || s.VersionLanguage != 0 {
			s.versionPreferencesBar(c, len(rows) > 1)
		}
		if len(rows) == 0 {
			keys = []string{"empty"}
		}
	}
	motion := &s.groupListMotion
	if motion.frame+1 != s.viewFrame || s.groupListAnimeID != s.AnimeID {
		*motion = downloadListMotion{}
	}
	s.groupListAnimeID = s.AnimeID
	duration := 220 * time.Millisecond
	if query == "" {
		duration = 180 * time.Millisecond
	}
	motionQuery := query
	if compare {
		motionQuery = fmt.Sprintf("%s/%d/%d", query, s.VersionLanguage, s.VersionPriority)
		if s.setupPreferenceKeyboard {
			duration = gridKeyboardReflowDuration
		}
		s.setupPreferenceKeyboard = false
	}
	motion.sync(c, s.viewFrame, motionQuery, 0, keys, duration, 0, s.reducedMotion(c), s.windowResized)
	if len(s.Groups) > 1 || s.GroupSearch != "" {
		search := applyControlShadow(c, ui.SearchField(c.Key("group-search"), &s.GroupSearch)).Label("搜索字幕组").Placeholder("输入字幕组名称").FillWidth().MinHeight(inputHeight(c)).Radius(radiusSmall).Background(pal.surface).Disabled(s.exclusiveBusy())
		s.consumeDetailStepFocus("group-picker", search)
		if query == "" && groupCount == len(s.Groups) {
			tabular(caption(c, fmt.Sprintf("%d 个字幕组", groupCount)))
		} else {
			tabular(caption(c, fmt.Sprintf("找到 %d / %d 个字幕组", groupCount, len(s.Groups))))
		}
	}
	if len(rows) == 0 {
		emptyBox := ui.Box(c.Key("group-picker-empty")).FillWidth()
		motion.capture("empty", "", emptyBox, nil)
		emptyBox.Children(func() {
			if len(matches) > 0 {
				caption(c, "没有找到符合字幕偏好的版本。")
			} else if query != "" {
				caption(c, "没有找到这个字幕组。")
			} else {
				caption(c, "来源暂未提供字幕组。")
			}
		})
		return
	}
	hasHiddenDetails := false
	ui.Column(c).FillWidth().Gap(8).Children(func() {
		for matchPos, item := range rows {
			idx := item.index
			rowKey := keys[matchPos]
			if choice := item.choice; choice != nil {
				if !choice.ambiguous && versionTechLabel(choice.option.ReleaseVersion) != "" {
					hasHiddenDetails = true
				}
				s.renderVersionChoice(c, motion, *choice, func(keyboard bool) {
					s.chooseGroupWithVersion(idx, &choice.option.ReleaseVersion)
					s.versionOptionsOpen = false
					s.GroupSearch = ""
					s.ResourceScroll = ui.ScrollState{}
					s.requestDetailStepFocus("group-return", keyboard)
				})
				continue
			}
			name := s.Groups[idx]
			selected := s.Group == idx
			previewed := !s.hasGroup() && idx == previewIdx
			row := ui.Box(c.Key(rowKey + "-row")).FillWidth()
			motion.capture(rowKey, "", row, nil)
			row.Children(func() {
				button := ui.ButtonBase(c.Key(rowKey)).
					Label("选择字幕组 "+name).
					Row().AlignItems(ui.Center).Gap(12).FillWidth().
					Padding(12, 16).Radius(radiusControl).
					Background(pal.surface).Border(1, pal.line).Cursor(ui.CursorPointer)
				switch {
				case selected:
					button.Background(pal.accentWash).BorderColor(pal.accent)
				case previewed:
					button.Background(pal.accentWash).BorderColor(pal.outline)
				case button.Hovered():
					button.Background(pal.surfaceHover).BorderColor(pal.hoverLine)
				}
				followed := idx < len(s.GroupIDs) && s.followedGroup(s.GroupIDs[idx])
				isRec := idx == recommended && len(s.Groups) > 1
				pillBg := pal.sunken
				if selected || previewed {
					pillBg = pal.surface
				}
				tactile(button).Children(func() {
					ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
						ui.Row(c).Wrap().AlignItems(ui.Center).Gap(8).Children(func() {
							textColor := pal.ink
							weight := 500
							if selected || previewed {
								textColor = pal.accentInk
								weight = 600
							}
							ui.Text(c, name).FontWeight(weight).FontSize(textSize(c, textBody)).TextColor(textColor).LineHeight(1.4)
							if followed {
								statusPill(c, "正在追", pal.accentInk, pillBg)
							} else if isRec {
								statusPill(c, "推荐", pal.accentInk, pillBg)
							}
						})
						if summary := s.groupPreviewSummary(idx); summary != "" {
							caption(c, summary)
						}
					})
					count := "查看发布记录"
					if idx < len(s.GroupCounts) && s.GroupCounts[idx] >= 0 {
						count = fmt.Sprintf("%d 条资源", s.GroupCounts[idx])
					}
					ui.Row(c).AlignItems(ui.Center).Gap(8).Shrink(0).Children(func() {
						countText := tabular(caption(c, count)).SingleLine()
						if selected || previewed {
							countText.TextColor(pal.ink)
						}
						if selected {
							ui.Box(c).TextColor(pal.accentInk).Children(func() { icon(c, "check") })
						}
					})
				}).OnClick(func() {
					s.chooseGroup(idx)
					s.requestDetailStepFocus("group-return", button.FocusVisible())
				}).Disabled(s.exclusiveBusy() || idx >= len(s.GroupIDs) || s.GroupIDs[idx] == "")
				if matchPos == 0 {
					s.consumeDetailStepFocus("group-picker", button)
				}
			})
		}
	})
	if compare {
		ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(8).Children(func() {
			if hasHiddenDetails && s.VersionPriority != preferCompatibility {
				s.versionTechnicalToggle(c)
			}
			if len(s.Versions) > 0 && slices.Contains(matches, s.Group) {
				ui.Spacer(c)
				caption(c, s.Groups[s.Group])
				s.titleRulesButton(c)
			}
		})
	}
}

func (s *State) groupPreviewPane(c *ui.Context, embedded bool) {
	pal := colors(c)
	matches := s.filteredGroupIndices()
	idx := s.previewGroupIndex(matches)
	if idx < 0 || idx >= len(s.Groups) {
		msg := "暂未找到可选字幕组。"
		if strings.TrimSpace(s.GroupSearch) != "" {
			msg = "没有找到匹配的字幕组。"
		}
		ui.Column(c).Grow(1).Center().Children(func() {
			caption(c, msg)
		})
		return
	}
	name := s.Groups[idx]
	recommended := s.bestDefaultGroup()
	followed := idx < len(s.GroupIDs) && s.followedGroup(s.GroupIDs[idx])
	count := -1
	if idx < len(s.GroupCounts) {
		count = s.GroupCounts[idx]
	}
	truncated := count < 0
	data := s.groupPreviewData(idx)
	var summaryParts []string
	switch {
	case count > 0:
		summaryParts = append(summaryParts, fmt.Sprintf("%d 条资源", count))
	case count == 0:
		summaryParts = append(summaryParts, "0 条资源")
	default:
		summaryParts = append(summaryParts, "发布记录待加载")
	}
	if data.episodeCount > 0 {
		summaryParts = append(summaryParts, fmt.Sprintf("覆盖 %d 集", data.episodeCount))
	}
	if data.summary != "" {
		summaryParts = append(summaryParts, data.summary)
	}
	disabled := s.exclusiveBusy() || idx >= len(s.GroupIDs) || s.GroupIDs[idx] == ""

	renderBody := func() {
		ui.Column(c.Key("group-preview-pane")).FillWidth().Gap(20).Children(func() {
			ui.Row(c).Wrap().AlignItems(ui.Center).Gap(12).Children(func() {
				ui.Column(c).Grow(1).MinWidth(0).Gap(4).Children(func() {
					ui.Row(c).Wrap().AlignItems(ui.Center).Gap(8).Children(func() {
						heading(c, name)
						if followed {
							statusPill(c, "正在追", pal.accentInk, pal.accentWash)
						} else if idx == recommended && len(s.Groups) > 1 {
							statusPill(c, "推荐", pal.accentInk, pal.accentWash)
						}
					})
					tabular(caption(c, strings.Join(summaryParts, " · ")))
				})
				var confirm ui.Element
				confirm = primary(c, "confirm-preview-group", "选择此字幕组", func() {
					s.chooseGroup(idx)
					s.requestDetailStepFocus("group-return", confirm.FocusVisible())
				}).Disabled(disabled)
			})

			if versions, bestVer := s.groupPreviewSortedVersions(idx); len(versions) > 0 {
				limit := min(4, len(versions))
				ui.Column(c).FillWidth().Gap(8).Children(func() {
					ui.Text(c, "版本预览").FontSize(textSize(c, textControl)).FontWeight(600).TextColor(pal.muted)
					ui.Column(c).FillWidth().Gap(0).Children(func() {
						for pos, opt := range versions[:limit] {
							if pos > 0 {
								ui.Divider(c).Background(pal.line)
							}
							ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(8).Padding(12, 0).Children(func() {
								if pos == bestVer {
									statusPill(c, "推荐", pal.accentInk, pal.accentWash)
								}
								ui.Text(c, versionCoreLabel(opt.ReleaseVersion)).FontSize(textSize(c, textBody)).FontWeight(500).TextColor(pal.ink)
								if tech := versionTechLabel(opt.ReleaseVersion); tech != "" {
									caption(c, tech)
								}
								ui.Spacer(c)
								tabular(caption(c, versionMetricsLabel(opt, truncated)))
							})
						}
					})
				})
			}

			if len(data.resources) > 0 {
				limit := min(3, len(data.resources))
				ui.Column(c).FillWidth().Gap(8).Children(func() {
					ui.Text(c, "近期发布").FontSize(textSize(c, textControl)).FontWeight(600).TextColor(pal.muted)
					ui.Column(c).FillWidth().Gap(0).Children(func() {
						for pos, res := range data.resources[:limit] {
							if pos > 0 {
								ui.Divider(c).Background(pal.line)
							}
							ui.Column(c).FillWidth().Gap(4).Padding(12, 0).Children(func() {
								ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(8).Children(func() {
									tabular(ui.Text(c, releaseLabelOrUnknown(res.Episode, res.Title))).FontSize(textSize(c, textControl)).FontWeight(500).TextColor(pal.ink)
									ui.Spacer(c)
									if res.Published != "" {
										tabular(caption(c, res.Published))
									}
									if bytes := sizeBytes(res.Bytes, res.MB); bytes > 0 {
										tabular(caption(c, byteSizeText(bytes)))
									} else {
										caption(c, "大小未知")
									}
								})
								ui.Text(c, res.Title).FontSize(textSize(c, textMeta)).LineHeight(1.5).TextColor(pal.muted)
							})
						}
					})
				})
			} else {
				switch {
				case count == 0:
					caption(c, "该字幕组暂无已发布资源，选择后可在有新发布时自动追番。")
				case count > 0:
					tabular(caption(c, fmt.Sprintf("共有 %d 条发布记录，选择此字幕组以加载完整列表。", count)))
				default:
					caption(c, "选择此字幕组以加载完整发布记录。")
				}
			}
		})
	}

	if embedded {
		ui.Column(c).FillWidth().Padding(0, 0, 24).Children(renderBody)
		return
	}
	insetX := pageInsetX(c)
	ui.Scroll(c.Key("group-preview-scroll")).Grow(1).MinHeight(0).Padding(0, insetX, 48, 24).Children(renderBody)
}

func (s *State) mountGroupSearchMotion(c *ui.Context, scroll ui.Element) {
	if s.groupListMotion.frame == s.viewFrame {
		s.groupListMotion.measureViewport(scroll)
		s.groupListMotion.paint(c, "group-picker-search-motion", false)
	}
}

// followedGroup reports whether the current anime already follows the named
// group, so the picker can mark it 正在追.
func (s *State) followedGroup(groupID string) bool {
	for _, sub := range s.Subscriptions {
		if sub.AnimeID == s.AnimeID && sub.GroupID == groupID {
			return true
		}
	}
	return false
}
