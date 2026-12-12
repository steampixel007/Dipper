package main

import (
	"time"

	"github.com/egoist/mygo/ui"
)

type versionHeroFrame struct {
	cover libraryCoverFrame
	title browseFrame
}

type versionHeroMotion struct {
	page, animeID          string
	viewport, cover, title ui.Element
	titleViewport          ui.Element
	flight                 *browseFlight
	coverFrom              libraryCoverFrame
	painted, shown         versionHeroFrame
	reselect, keyboard     bool
	resourceBody           browsePanelImage
}

func (s *State) prepareVersionHero(c *ui.Context) {
	m := &s.versionHero
	page, id := "", ""
	switch {
	case s.Page == "browse" && s.browseDetail != nil:
		page, id = "browse", s.browseDetail.anime.ID
	case s.Page == "episodes" && s.LibraryReturn == browseDetailReturn &&
		s.browseDetailNav.returnTarget == "browse-detail-library":
		page, id = "library", s.browseDetailNav.animeID
	case s.Page == "detail" && s.DetailReturn == browseDetailReturn && s.focusedVersionSetup() &&
		s.browseDetailNav.returnTarget == "browse-detail-action":
		page, id = "detail", s.AnimeID
	case s.Page == "detail" && s.ViewResources:
		page, id = "resources", s.AnimeID
	}
	if s.Page == "detail" && s.focusedVersionSetup() && m.reselect && m.animeID == s.AnimeID {
		page, id = "reselect", s.AnimeID
	}
	reduced := s.reducedMotion(c)
	if page == "reselect" && m.page == "resources" && !s.windowResized {
		from := m.painted
		if title := s.resourceTitle.shown; browseRectVisible(title.title) {
			from.title = title
		}
		from.title.box = from.title.title
		flight := newBrowseFlight(c, s.anime(id), from.title, false, m.keyboard, reduced)
		switch {
		case reduced:
			flight.duration = 150 * time.Millisecond
		case m.keyboard:
			flight.duration = 190 * time.Millisecond
		default:
			flight.duration = 260 * time.Millisecond
		}
		*m = versionHeroMotion{
			page: page, animeID: id, flight: flight, coverFrom: from.cover,
			shown: from, reselect: true, resourceBody: m.resourceBody,
		}
	}
	if page == "" || s.windowResized || (reduced && page != "resources" && page != "reselect") {
		*m = versionHeroMotion{}
		return
	}
	if m.page != page || m.animeID != id {
		next := versionHeroMotion{page: page, animeID: id}
		target := ""
		switch s.browseDetailNav.returnTarget {
		case "browse-detail-action":
			target = "detail"
		case "browse-detail-library":
			target = "library"
		}
		if target != "" && (m.page == "browse" && page == target || m.page == target && page == "browse") && m.animeID == id {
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
		if remaining := flight.duration - c.Now().Sub(flight.started); remaining > 0 && flight.reduced == reduced {
			c.After(remaining)
		} else {
			m.flight, m.shown = nil, versionHeroFrame{}
			m.resourceBody = browsePanelImage{}
		}
	}
	m.viewport, m.cover, m.title, m.titleViewport = ui.Element{}, ui.Element{}, ui.Element{}, ui.Element{}
}

func (s *State) captureReselectSource(scroll ui.Element) {
	m := &s.versionHero
	m.viewport = scroll
	scroll.Effect(browseCaptureEffect{paint: func(p *ui.Painter, box ui.Rect, part browseImagePart) {
		part.draw(p, part.box, 1)
		if !scroll.Valid() {
			return
		}
		image := part.retain(p, m.resourceBody.whole)
		global := scroll.Bounds()
		image.box.X += global.X - box.X
		image.box.Y += global.Y - box.Y
		m.resourceBody = browsePanelImage{box: global, whole: image}
	}})
}

func (m *versionHeroMotion) reselectProgress(now time.Time) float32 {
	return browseUnit(float32(now.Sub(m.flight.started)) / float32(m.flight.duration))
}

func (m *versionHeroMotion) ownsReselectedTitle() bool {
	return m.page == "reselect" && m.flight != nil && !m.flight.reduced && browseRectVisible(m.flight.from.title)
}

func (s *State) fadeReselectedVersion(c *ui.Context, el ui.Element) {
	m := &s.versionHero
	if m.page != "reselect" || m.flight == nil {
		return
	}
	progress := m.reselectProgress(c.Now())
	if !m.flight.reduced {
		progress = browseUnit((progress - .5) / .5)
	}
	el.Opacity(progress)
	c.AnimationFrame()
}

func (s *State) trackVersionHero(cover, title ui.Element) {
	m := &s.versionHero
	if m.page == "" {
		return
	}
	if cover.Valid() {
		m.cover = cover
		if m.flight != nil && !m.flight.reduced && browseRectVisible(m.coverFrom.box) {
			cover.Opacity(0)
		}
	}
	if title.Valid() {
		m.title = title
		if m.flight != nil && !m.flight.reduced && browseRectVisible(m.flight.from.title) {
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
	titleViewport := m.titleViewport
	coverKey := coverURL(s.anime(m.animeID).Cover)
	bitmap := cachedCover(coverKey)
	var shadow libraryCoverShadow
	if m.page == "browse" {
		shadow = libraryCoverShadow{8, 20, -4, pal.cardShadowHover}
	} else if m.page == "library" {
		shadow = libraryCoverShadow{10, 24, -4, pal.cardShadowHover}
	}
	ui.Overlay(c, func() {
		ui.Box(c.Key("version-hero-motion")).Absolute().Left(0).Right(0).Top(0).Bottom(0).
			IgnoreInput(true).AccessHidden(true).Draw(func(p *ui.Painter, window ui.Rect) {
			if !viewport.Valid() || !cover.Valid() || !title.Valid() {
				return
			}
			clip := viewport.Bounds()
			titleClip := clip
			if titleViewport.Valid() {
				titleClip = intersectBrowseRects(clip, titleViewport.Bounds())
			}
			to := versionHeroFrame{
				cover: libraryCoverFrame{box: cover.Bounds(), clip: clip, bitmap: bitmap, missing: coverKey == "", radius: coverRadius, shadow: shadow},
				title: browseFrame{title: title.Bounds(), titleScale: 1, titleClip: titleClip, opacity: 1},
			}
			if m.page != "reselect" && !browseRectVisible(intersectBrowseRects(to.cover.box, clip)) {
				to.cover.box = ui.Rect{}
			}
			if browseRectVisible(intersectBrowseRects(to.title.title, titleClip)) {
				to.title.titleLayout = browseTitleLayout{box: to.title.title, font: font, width: title.LayoutBounds().W}
			} else {
				to.title.title = ui.Rect{}
			}
			m.painted = to
			if flight == nil || m.flight != flight {
				return
			}
			if m.ownsReselectedTitle() && s.resourceTitle.progress > 0 && browseRectVisible(s.resourceTitle.shown.title) {
				to.title = s.resourceTitle.shown
			}
			progress := flight.progress(p.Now())
			if m.page == "reselect" {
				linear := m.reselectProgress(p.Now())
				exit := 1 - browseUnit(linear/.30)
				if flight.reduced {
					exit = 1 - linear
				}
				old := m.resourceBody
				if !flight.reduced {
					old.cover.box, old.title.box = m.coverFrom.box, flight.from.title
				}
				drawBrowseBody(p, old, exit)
				if flight.reduced {
					p.AnimationFrame()
					return
				}
				progress = downloadHistoryTitleEase(linear)
			}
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
				if m.page == "reselect" && len(shown.title.titleGlyphs) == 0 {
					box := shown.title.title
					p.TextLayout(ui.ShapeText(flight.anime.Title, font, box.W), box.X, box.Y, pal.ink)
				} else {
					shown.title.drawTitle(p, pal.ink)
				}
			}
			m.shown = shown
			if progress < 1 {
				p.AnimationFrame()
			}
		})
	})
}
