package main

import (
	"time"

	"github.com/egoist/mygo/ui"
)

const downloadHistoryHeading = "下载记录"

var downloadHistoryTitleEase = ui.CubicBezier(.32, .72, 0, 1)

type downloadHistoryText struct {
	layout         *ui.TextLayout
	baseline       ui.Point
	baselineOffset float32
	fontSize       float32
	size           float32
	color          ui.Color
}

func (text downloadHistoryText) paint(p *ui.Painter) {
	if text.layout == nil || text.color.A == 0 {
		return
	}
	x, y := text.baseline.X, text.baseline.Y
	draw := func() { p.TextLayout(text.layout, x, y-text.baselineOffset, text.color) }
	if scale := text.size / text.fontSize; scale != 1 {
		p.Transform(ui.Scaling(scale, scale), x, y, draw)
	} else {
		draw()
	}
}

type downloadHistoryTextLayout struct {
	text           string
	font           ui.Font
	layout         *ui.TextLayout
	baselineOffset float32
}

func (shape *downloadHistoryTextLayout) textAt(text string, font ui.Font, color ui.Color, element ui.Element, rect ui.Rect) downloadHistoryText {
	if shape.layout == nil || shape.text != text || shape.font != font {
		layout := ui.ShapeText(text, font, 0)
		*shape = downloadHistoryTextLayout{text, font, layout, layout.Lines()[0].Baseline}
	}
	pose := downloadHistoryText{
		layout: shape.layout, baselineOffset: shape.baselineOffset, fontSize: font.Size, size: font.Size, color: color,
		baseline: ui.Point{X: rect.X, Y: rect.Y + shape.baselineOffset},
	}
	if element.Valid() {
		if bounds := element.Bounds(); rect.W > 0 && bounds.W > 0 && bounds != rect {
			// A click can start while the button still shows its tactile pose.
			pose.baseline.X, pose.baseline.Y = element.LocalToWindow(0, shape.baselineOffset)
			pose.size *= bounds.W / rect.W
		}
	}
	return pose
}

type downloadHistoryTitleFrame struct {
	title, count downloadHistoryText
}

type downloadHistoryTitleMotion struct {
	page, button, number downloadHistoryTextLayout
	last, from, target   downloadHistoryTitleFrame
	start                time.Time
	duration             time.Duration
	progress             float32
}

func (m *downloadHistoryTitleMotion) begin(keyboard bool, animate bool) {
	m.stop()
	m.from = m.last
	if !animate || m.from.title.layout == nil {
		return
	}
	m.duration = 240 * time.Millisecond
	if keyboard {
		m.duration = 180 * time.Millisecond
	}
}

func (m *downloadHistoryTitleMotion) stop() {
	m.start, m.duration, m.progress = time.Time{}, 0, 0
}

func (m *downloadHistoryTitleMotion) bodyEnterOpacity() float32 {
	if m.duration == 0 {
		return 1
	}
	return browseUnit((m.progress - .45) / .55)
}

func downloadHistoryBodyTransition(dir float32, keyboard, reduced, resized bool) ui.ElementTransition {
	if resized || reduced {
		return ui.ElementTransition{Duration: -1}
	}
	total := 240 * time.Millisecond
	if keyboard {
		total = 180 * time.Millisecond
	}
	enterDelay := total * 45 / 100
	enterDur := total - enterDelay
	exitDur := total * 30 / 100
	tr := ui.ElementTransition{
		Animation: &ui.Animation{
			Duration: enterDur,
			Delay:    enterDelay,
			Ease:     downloadHistoryTitleEase,
		},
		ExitDuration: exitDur,
		ExitEase:     ui.EaseIn,
		ExitDelay:    -1,
		Exit:         &ui.Motion{X: -12 * dir},
	}
	if dir != 0 {
		tr.Enter = &ui.Motion{X: 12 * dir}
	}
	return tr
}

func (m *downloadHistoryTitleMotion) prepare(c *ui.Context, instant bool) {
	m.target = downloadHistoryTitleFrame{}
	if instant {
		m.stop()
	}
	if m.duration == 0 {
		return
	}
	if m.start.IsZero() {
		m.start = c.Now()
	}
	if elapsed := c.Now().Sub(m.start); elapsed < m.duration {
		m.progress = float32(elapsed) / float32(m.duration)
		c.AnimationFrame()
	} else {
		m.stop()
	}
}

func (m *downloadHistoryTitleMotion) measureTitle(c *ui.Context, title ui.Element, heading bool, color ui.Color) {
	shape := &m.button
	font := downloadHistoryButtonFont(c)
	if heading {
		shape, font = &m.page, pageTitleFont(c)
	}
	if m.duration != 0 {
		title.TextColor(ui.Transparent)
	}
	title.Draw(func(_ *ui.Painter, rect ui.Rect) {
		if !title.Valid() {
			return
		}
		m.target.title = shape.textAt(downloadHistoryHeading, font, color, title, rect)
	})
}

func downloadHistoryButtonFont(c *ui.Context) ui.Font {
	return ui.Font{Family: c.Theme().Font, Size: textSize(c, textControl), Weight: 500}
}

func (m *downloadHistoryTitleMotion) measureCount(c *ui.Context, count ui.Element, value string, color ui.Color) {
	font := downloadHistoryButtonFont(c)
	font.Features = "tnum"
	if m.duration != 0 {
		count.TextColor(ui.Transparent)
	}
	count.Draw(func(_ *ui.Painter, rect ui.Rect) {
		if !count.Valid() {
			return
		}
		m.target.count = m.number.textAt(value, font, color, count, rect)
	})
}

func (s *State) paintDownloadHistoryTitle(c *ui.Context) {
	if s.Page != "downloads" {
		return
	}
	m := &s.downloadHistoryNav.title
	ui.Overlay(c, func() {
		ui.Box(c.Key("download-history-title-motion")).Absolute().Left(0).Right(0).Top(0).Bottom(0).
			IgnoreInput(true).AccessHidden(true).Draw(func(p *ui.Painter, _ ui.Rect) {
			m.last = m.target
			if m.duration == 0 || m.target.title.layout == nil {
				return
			}
			t := downloadHistoryTitleEase(m.progress)
			from, to := m.from.title, m.target.title
			title := to
			// Near rest, use the destination's unscaled text rasterization.
			// Tiny transforms can change hinting even within the same pixel.
			if t < .999 {
				if t < .5 {
					title = from
				}
				title.baseline.X = mixBrowseValue(from.baseline.X, to.baseline.X, t)
				title.baseline.Y = mixBrowseValue(from.baseline.Y, to.baseline.Y, t)
				title.size = mixBrowseValue(from.size, to.size, t)
				title.color = from.color.MixOklab(to.color, t)
			}
			count := m.from.count
			if s.DownloadHistory {
				count.color = count.color.Alpha(1 - browseUnit(m.progress/.3))
			} else {
				count = m.target.count
				count.color = count.color.Alpha(mixBrowseValue(float32(m.from.count.color.A)/255, 1, browseUnit((m.progress-.5)/.5)))
			}
			title.paint(p)
			count.paint(p)
			m.last = downloadHistoryTitleFrame{title: title, count: count}
		})
	})
}
