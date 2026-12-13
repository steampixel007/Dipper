package main

import (
	"time"

	"github.com/egoist/mygo/ui"
)

type downloadDetailTitleMotion struct {
	page, id string
	titles   map[string]browseFrame
	shown    browseFrame
	path     *browseFlight
	start    time.Time
	duration time.Duration
}

func (s *State) prepareDownloadDetailTitle(c *ui.Context) {
	m := &s.downloadDetailTitle
	page := s.Page
	if page == "downloads" && s.DownloadHistory {
		page = ""
	}
	if s.reducedMotion(c) || s.windowResized {
		*m = downloadDetailTitleMotion{page: page}
		return
	}
	if m.page != page {
		previous := *m
		*m = downloadDetailTitleMotion{page: page}
		id := s.downloadDetailNav.animeID
		if id != "" && ((previous.page == "downloads" && page == "detail") ||
			(previous.page == "detail" && page == "downloads")) {
			from := previous.titles[id]
			if previous.id == id && browseRectVisible(previous.shown.title) {
				from = previous.shown
			}
			if browseRectVisible(from.title) && browseRectVisible(intersectBrowseRects(from.title, from.titleClip)) {
				m.id, m.start, m.duration = id, c.Now(), 260*time.Millisecond
				if s.downloadDetailNav.keyboard {
					m.duration = 190 * time.Millisecond
				}
				m.path = &browseFlight{from: from, anime: s.anime(id), closing: true}
			}
		}
	}
	if m.path != nil && c.Now().Sub(m.start) >= m.duration {
		m.path, m.shown = nil, browseFrame{}
	}
}

func (s *State) trackDownloadDetailTitle(c *ui.Context, title, scroller ui.Element, id string, font ui.Font) {
	if s.reducedMotion(c) {
		return
	}
	m := &s.downloadDetailTitle
	frame := s.viewFrame
	title.Cache().Effect(browseCaptureEffect{paint: func(p *ui.Painter, bounds ui.Rect, part browseImagePart) {
		if frame != s.viewFrame || !title.Valid() {
			if m.path == nil || m.id != id {
				part.draw(p, part.box, 1)
			}
			return
		}
		box, layout := title.Bounds(), title.LayoutBounds()
		clip := ui.Rect{X: sidebarWidth, W: s.lastWindowW - sidebarWidth, H: s.lastWindowH}
		if scroller.Valid() {
			clip = intersectBrowseRects(clip, scroller.Bounds())
		}
		visible := layout.W > 0 && browseRectVisible(intersectBrowseRects(clip, box))
		if visible {
			if m.titles == nil {
				m.titles = make(map[string]browseFrame)
			}
			snapshot := part.retain(p, m.titles[id].titleImage)
			snapshot.box.X += box.X - bounds.X
			snapshot.box.Y += box.Y - bounds.Y
			m.titles[id] = browseFrame{
				title: box, titleClip: clip, titleImage: snapshot,
				titleLayout: browseTitleLayout{box: box, font: font, width: layout.W},
				titleScale:  font.Size / textSize(c, textBody) * box.W / layout.W,
				opacity:     1,
			}
		} else {
			delete(m.titles, id)
		}
		if !visible || m.path == nil || m.id != id || p.Now().Sub(m.start) >= m.duration {
			part.draw(p, part.box, 1)
		}
	}})
}

func (s *State) paintDownloadDetailTitle(c *ui.Context) {
	m := &s.downloadDetailTitle
	if m.path == nil {
		return
	}
	ink := colors(c).ink
	ui.Overlay(c, func() {
		ui.Box(c.Key("download-detail-title-motion")).Absolute().Left(0).Top(0).Right(0).Bottom(0).
			IgnoreInput(true).AccessHidden(true).
			Draw(func(p *ui.Painter, _ ui.Rect) {
				elapsed := p.Now().Sub(m.start)
				if m.path == nil || elapsed >= m.duration {
					return
				}
				to := m.titles[m.id]
				from := m.path.from
				if !browseRectVisible(to.title) {
					if m.page == "downloads" {
						from.opacity *= 1 - browseUnit(float32(elapsed)/float32(150*time.Millisecond))
					}
					p.Clip(from.titleClip, 0, func() { from.drawTitle(p, ink) })
					m.shown = from
					p.AnimationFrame()
					return
				}
				progress := downloadHistoryTitleEase(browseUnit(float32(elapsed) / float32(m.duration)))
				if progress > .999 {
					progress = 1
				}
				shown := browseFrame{
					title:      mixBrowseRect(from.title, to.title, progress),
					titleClip:  mixBrowseRect(from.titleClip, to.titleClip, progress),
					titleScale: mixBrowseValue(from.titleScale, to.titleScale, progress),
					opacity:    mixBrowseValue(from.opacity, 1, progress),
				}
				m.path.moveTitle(&shown, to, progress)
				p.Clip(shown.titleClip, 0, func() { shown.drawTitle(p, ink) })
				m.shown = shown
				p.AnimationFrame()
			})
	})
}
