package main

import "github.com/egoist/mygo/ui"

type versionHeroFrame struct {
	cover libraryCoverFrame
	title browseFrame
}

type versionHeroMotion struct {
	page, animeID          string
	viewport, cover, title ui.Element
	flight                 *browseFlight
	coverFrom              libraryCoverFrame
	painted, shown         versionHeroFrame
}

func (s *State) prepareVersionHero(c *ui.Context) {
	m := &s.versionHero
	page, id := "", ""
	switch {
	case s.Page == "browse" && s.browseDetail != nil && !s.isFollowingAnime(s.browseDetail.anime.ID):
		page, id = "browse", s.browseDetail.anime.ID
	case s.Page == "detail" && s.DetailReturn == browseDetailReturn && s.focusedVersionSetup() &&
		s.browseDetailNav.returnTarget == "browse-detail-action":
		page, id = "detail", s.AnimeID
	}
	if page == "" || s.windowResized || s.reducedMotion(c) {
		*m = versionHeroMotion{}
		return
	}
	if m.page != page || m.animeID != id {
		next := versionHeroMotion{page: page, animeID: id}
		if m.animeID == id && s.browseDetailNav.returnTarget == "browse-detail-action" {
			anime := s.anime(id)
			from := m.painted
			if m.flight != nil && (browseRectVisible(m.shown.cover.box) || browseRectVisible(m.shown.title.title)) {
				from = m.shown
			} else if m.page == "browse" && s.browseMotion.flight != nil {
				current := s.browseMotion.shown
				if browseRectVisible(current.cover) {
					from.cover.box = current.cover
				}
				if browseRectVisible(current.title) {
					from.title = current
				}
			}
			from.title.box = from.cover.box
			if !browseRectVisible(from.title.box) {
				from.title.box = from.title.title
			}
			if browseRectVisible(from.title.box) {
				if len(from.title.titleGlyphs) == 0 {
					from.title.titleGlyphs, _ = from.title.titleLayout.glyphs([]rune(anime.Title))
				}
				from.title.opacity = 1
				next.flight = newBrowseFlight(c, anime, from.title, page == "browse", s.browseDetailNav.keyboard, false)
				if s.browseDetailNav.keyboard {
					next.flight.duration = libraryKeyboardMotion.Spring.Duration
				}
				next.coverFrom, next.shown = from.cover, from
			}
		}
		*m = next
	}
	if flight := m.flight; flight != nil {
		if remaining := flight.duration - c.Now().Sub(flight.started); remaining > 0 {
			c.After(remaining)
		} else {
			m.flight, m.shown = nil, versionHeroFrame{}
		}
	}
	m.viewport, m.cover, m.title = ui.Element{}, ui.Element{}, ui.Element{}
}

func (s *State) trackVersionHero(cover, title ui.Element) {
	m := &s.versionHero
	if m.page == "" {
		return
	}
	if cover.Valid() {
		m.cover = cover
		if m.flight != nil && browseRectVisible(m.coverFrom.box) {
			cover.Opacity(0)
		}
	}
	if title.Valid() {
		m.title = title
		if m.flight != nil && browseRectVisible(m.flight.from.title) {
			title.Opacity(0)
		}
	}
}

func (s *State) paintVersionHero(c *ui.Context) {
	m := &s.versionHero
	if !m.viewport.Valid() || !m.cover.Valid() || !m.title.Valid() {
		return
	}
	flight := m.flight
	pal, font := colors(c), pageTitleFont(c)
	cover, title, viewport := m.cover, m.title, m.viewport
	coverKey := coverURL(s.anime(m.animeID).Cover)
	bitmap := cachedCover(coverKey)
	var shadow libraryCoverShadow
	if m.page == "browse" {
		shadow = libraryCoverShadow{8, 20, -4, pal.cardShadowHover}
	}
	ui.Overlay(c, func() {
		ui.Box(c.Key("version-hero-motion")).Absolute().Left(0).Right(0).Top(0).Bottom(0).
			IgnoreInput(true).AccessHidden(true).Draw(func(p *ui.Painter, window ui.Rect) {
			clip := viewport.Bounds()
			to := versionHeroFrame{
				cover: libraryCoverFrame{box: cover.Bounds(), clip: clip, bitmap: bitmap, missing: coverKey == "", radius: coverRadius, shadow: shadow},
				title: browseFrame{title: title.Bounds(), titleScale: 1, titleClip: clip, opacity: 1},
			}
			if !browseRectVisible(intersectBrowseRects(to.cover.box, clip)) {
				to.cover.box = ui.Rect{}
			}
			if browseRectVisible(intersectBrowseRects(to.title.title, clip)) {
				to.title.titleLayout = browseTitleLayout{box: to.title.title, font: font, width: title.LayoutBounds().W}
			} else {
				to.title.title = ui.Rect{}
			}
			m.painted = to
			if flight == nil || m.flight != flight {
				return
			}
			progress := flight.progress(p.Now())
			shown := m.shown
			if browseRectVisible(m.coverFrom.box) && browseRectVisible(to.cover.box) {
				shown.cover = m.coverFrom.travel(to.cover, progress, window)
				shown.cover.draw(p, pal)
			}
			if browseRectVisible(flight.from.title) && browseRectVisible(to.title.title) {
				shown.title = browseFrame{
					title: mixBrowseRect(flight.from.title, to.title.title, progress), opacity: 1,
				}
				flight.moveTitle(&shown.title, to.title, progress)
				shown.title.drawTitle(p, pal.ink)
			}
			m.shown = shown
			if progress < 1 {
				p.AnimationFrame()
			}
		})
	})
}
