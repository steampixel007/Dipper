package main

import (
	"fmt"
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

func (s *State) groupPicker(c *ui.Context) {
	pal := colors(c)
	query := strings.TrimSpace(normalize(s.GroupSearch))
	var matches []int
	var keys []string
	for index, name := range s.Groups {
		if strings.Contains(normalize(name), query) {
			matches = append(matches, index)
			keys = append(keys, groupRowKey(s.GroupIDs, index))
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
	motion.sync(c, s.viewFrame, query, 0, keys, duration, 0, s.reducedMotion(c), s.windowResized)
	if len(s.Groups) > 1 || s.GroupSearch != "" {
		search := ui.SearchField(c.Key("group-search"), &s.GroupSearch).Label("搜索字幕组").Placeholder("输入字幕组名称").FillWidth().MinHeight(inputHeight(c)).Radius(radiusSmall).Background(pal.surface).Disabled(s.Busy)
		s.consumeDetailStepFocus("group-picker", search)
		if query == "" {
			caption(c, fmt.Sprintf("%d 个字幕组", len(s.Groups)))
		} else {
			caption(c, fmt.Sprintf("找到 %d / %d 个字幕组", len(matches), len(s.Groups)))
		}
	}
	if len(matches) == 0 {
		emptyBox := ui.Box(c.Key("group-picker-empty")).FillWidth()
		motion.capture("empty", "", emptyBox, nil)
		emptyBox.Children(func() {
			if query != "" {
				caption(c, "没有找到这个字幕组。")
			} else {
				caption(c, "来源暂未提供字幕组。")
			}
		})
		return
	}
	ui.Column(c).FillWidth().Gap(8).Children(func() {
		for matchPos, index := range matches {
			idx := index
			name := s.Groups[idx]
			rowKey := keys[matchPos]
			row := ui.Box(c.Key(rowKey + "-row")).FillWidth()
			motion.capture(rowKey, "", row, nil)
			row.Children(func() {
				button := ui.ButtonBase(c.Key(rowKey)).
					Label("选择字幕组 "+name).
					Column().AlignItems(ui.Start).Gap(4).FillWidth().
					Padding(12, 16).Radius(radiusControl).Cursor(ui.CursorPointer)
				if s.Group == idx {
					button.Background(pal.accentWash)
				} else if button.Hovered() {
					button.Background(pal.chrome)
				}
				followed := idx < len(s.GroupIDs) && s.followedGroup(s.GroupIDs[idx])
				tactile(button).Children(func() {
					ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
						if followed {
							statusPill(c, "正在追", pal.accentInk, pal.accentWash)
						}
						textColor := pal.ink
						if s.Group == idx {
							textColor = pal.accentInk
						}
						ui.Text(c, name).FontWeight(500).FontSize(textSize(c, textBody)).TextColor(textColor).LineHeight(1.5).Grow(1).MinWidth(0)
						if s.Group == idx {
							ui.Box(c).TextColor(pal.accentInk).Children(func() { icon(c, "check") })
						}
					})
					count := "查看发布记录"
					if idx < len(s.GroupCounts) && s.GroupCounts[idx] >= 0 {
						count = fmt.Sprintf("%d 条资源", s.GroupCounts[idx])
					}
					if summary := s.groupPreviewSummary(idx); summary != "" {
						caption(c, summary+" · "+count)
					} else {
						caption(c, count)
					}
				}).OnClick(func() {
					s.chooseGroup(idx)
					s.requestDetailStepFocus("group-return", button.FocusVisible())
				}).Disabled(s.Busy || idx >= len(s.GroupIDs) || s.GroupIDs[idx] == "")
				if matchPos == 0 {
					s.consumeDetailStepFocus("group-picker", button)
				}
			})
		}
	})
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
