package main

import (
	"time"

	"github.com/egoist/mygo/ui"
)

type libraryCoverMotion struct {
	page       string
	endpoints  map[string]libraryCoverEndpoint
	painted    map[string]libraryCoverFrame
	flight     *libraryCoverFlight
	shown      libraryCoverFrame
	navigation string
	posterSize ui.Point
	heroScroll ui.Element
	titles     map[string]browseFrame
	titleShown browseFrame
}

type libraryCoverEndpoint struct {
	element ui.Element
	bitmap  *ui.Bitmap
	missing bool
	hovered bool
	showCTA bool
}

type libraryCoverFrame struct {
	box, clip   ui.Rect
	bitmap      *ui.Bitmap
	placeholder browseImagePart
	missing     bool
	showCTA     bool
	details     float32
	radius      float32
	shadow      libraryCoverShadow
}

type libraryCoverShadow struct {
	y, blur, spread float32
	ink             ui.Color
}

type libraryCoverFlight struct {
	id      string
	started time.Time
	spring  ui.SpringOptions
	from    libraryCoverFrame
	title   browseFlight
}

func (s *State) prepareLibraryCoverMotion(c *ui.Context) {
	m := &s.libraryCover
	if s.windowResized || s.reducedMotion(c) {
		*m = libraryCoverMotion{page: s.Page, posterSize: m.posterSize}
		return
	}
	if m.page != s.Page {
		id := s.libraryPoster.id
		keyboard := s.libraryPoster.keyboard
		roundTrip := id != "" && id == s.LibraryID && s.LibraryReturn == "following" &&
			((m.page == "following" && s.Page == "episodes") || (m.page == "episodes" && s.Page == "following"))
		if nav := s.followDetailNav; nav.fromNewResources && nav.subID != "" {
			id, keyboard = nav.subID, nav.keyboard
			roundTrip = (m.page == "following" && s.Page == "detail") || (m.page == "detail" && s.Page == "following")
		}
		next := libraryCoverMotion{page: s.Page}
		if roundTrip {
			next.navigation = id
			from := m.painted[id]
			next.posterSize = m.posterSize
			interrupted := m.flight != nil && m.flight.id == id && browseRectVisible(m.shown.box)
			if interrupted {
				from = m.shown
			} else if m.page == "following" {
				from = s.libraryCoverFromGrid(id, from)
				next.posterSize = ui.Point{X: from.box.W, Y: from.box.H}
			}
			if browseRectVisible(from.box) && browseRectVisible(intersectBrowseRects(from.box, from.clip)) {
				spring := panelMotion.Spring
				if keyboard {
					spring = libraryKeyboardMotion.Spring
				}
				title := m.titles[id]
				if interrupted && browseRectVisible(m.titleShown.title) {
					title = m.titleShown
				} else if m.page == "following" {
					title = s.libraryTitleFromGrid(id, title)
				}
				sub, _ := s.subscription(id)
				next.flight = &libraryCoverFlight{
					id: id, started: c.Now(), spring: spring, from: from,
					title: browseFlight{from: title, anime: s.anime(sub.AnimeID), closing: s.Page == "following"},
				}
			}
		}
		*m = next
	} else if m.flight == nil {
		m.navigation = ""
	}
	if flight := m.flight; flight != nil {
		remaining := flight.spring.Duration - c.Now().Sub(flight.started)
		if remaining <= 0 {
			m.flight, m.shown, m.titleShown = nil, libraryCoverFrame{}, browseFrame{}
			m.navigation = ""
		} else {
			c.After(remaining)
		}
	}
	clear(m.endpoints)
	m.heroScroll = ui.Element{}
}

func (s *State) libraryTitleFromGrid(id string, title browseFrame) browseFrame {
	card, ok := s.followGridMotion.shown[id]
	if !ok || !browseRectVisible(card.ownerBox) {
		return title
	}
	scale := card.box.W / card.ownerBox.W
	box := title.title
	box.X = card.box.X + (box.X-card.ownerBox.X)*scale
	box.Y = card.box.Y + (box.Y-card.ownerBox.Y)*scale
	box.W *= scale
	box.H *= scale
	title.title, title.titleLayout.box = box, box
	title.titleScale *= scale
	return title
}

func (s *State) trackLibraryTitle(c *ui.Context, title ui.Element, subID string, font ui.Font, featured bool, scroll ui.Element) {
	m := &s.libraryCover
	if s.reducedMotion(c) {
		return
	}
	frame := s.viewFrame
	title.Cache().Effect(browseCaptureEffect{paint: func(p *ui.Painter, local ui.Rect, part browseImagePart) {
		if frame == s.viewFrame && title.Valid() {
			box, layout := title.Bounds(), title.LayoutBounds()
			clip := ui.Rect{X: sidebarWidth, W: s.lastWindowW - sidebarWidth, H: s.lastWindowH}
			if scroll.Valid() {
				clip = intersectBrowseRects(clip, scroll.Bounds())
			} else if !featured && browseRectVisible(s.followGridMotion.viewport) {
				clip = intersectBrowseRects(clip, s.followGridMotion.viewport)
			}
			if browseRectVisible(intersectBrowseRects(box, clip)) && layout.W > 0 {
				if m.titles == nil {
					m.titles = make(map[string]browseFrame)
				}
				var snapshot browseImagePart
				if flight := m.flight; flight != nil && flight.id == subID {
					snapshot = part
				} else {
					reuse := m.titles[subID].titleImage
					if flight := m.flight; flight != nil &&
						(flight.title.from.titleImage.canvas == reuse.canvas || m.titleShown.titleImage.canvas == reuse.canvas) {
						reuse = browseImagePart{}
					}
					snapshot = part.retain(p, reuse)
				}
				snapshot.box.X += box.X - local.X
				snapshot.box.Y += box.Y - local.Y
				m.titles[subID] = browseFrame{
					title: box, titleClip: clip, titleImage: snapshot,
					titleLayout: browseTitleLayout{box: box, font: font, width: layout.W},
					titleScale:  (font.Size / textSize(c, textBody)) * box.W / layout.W,
					opacity:     1,
				}
			} else {
				delete(m.titles, subID)
			}
		}
		flight := m.flight
		moving := flight != nil && flight.id == subID &&
			browseRectVisible(flight.title.from.title) && p.Now().Sub(flight.started) < flight.spring.Duration
		departed := s.departedLibraryCover(subID, featured)
		if !departed && !(moving && browseRectVisible(m.titles[subID].title)) {
			part.draw(p, part.box, 1)
		}
	}})
}

func (s *State) libraryCoverFromGrid(id string, from libraryCoverFrame) libraryCoverFrame {
	card, ok := s.followGridMotion.shown[id]
	if !ok || !browseRectVisible(card.ownerBox) {
		return from
	}
	scale := card.box.W / card.ownerBox.W
	from.box.X = card.box.X
	from.box.Y = card.box.Y
	from.box.W *= scale
	from.box.H *= scale
	from.radius *= scale
	return from
}

func (s *State) trackLibraryCover(c *ui.Context, element, surface ui.Element, subID, animeID string, featured, hovered, showCTA bool) {
	m := &s.libraryCover
	if s.reducedMotion(c) {
		return
	}
	key := coverURL(s.anime(animeID).Cover)
	endpoint := libraryCoverEndpoint{
		element: element, bitmap: cachedCover(key), missing: key == "",
		hovered: hovered, showCTA: showCTA,
	}
	if m.endpoints == nil {
		m.endpoints = make(map[string]libraryCoverEndpoint)
	}
	m.endpoints[subID] = endpoint
	frame := s.viewFrame
	margin := float32(0)
	if !featured {
		margin = gridCardCaptureMargin
		if hovered {
			margin = 48
		}
	}
	surface.Cache().Effect(browseCaptureEffect{margin: margin, paint: func(p *ui.Painter, _ ui.Rect, part browseImagePart) {
		if frame == s.viewFrame && element.Valid() {
			if m.painted == nil {
				m.painted = make(map[string]libraryCoverFrame)
			}
			saved := s.measureLibraryCover(endpoint, featured, colors(c))
			if saved.bitmap == nil && !saved.missing {
				// The loading glyph is centered in the existing cover.
				// Retain only that area so the artwork stays independent of the frame.
				local := ui.Rect{X: (part.box.W - 26) / 2, Y: (part.box.H - 26) / 2, W: 26, H: 26}
				reuse := m.painted[subID].placeholder
				if flight := m.flight; flight != nil &&
					(flight.from.placeholder.canvas == reuse.canvas || m.shown.placeholder.canvas == reuse.canvas) {
					reuse = browseImagePart{}
				}
				saved.placeholder = part.crop(local, part.box, p.Scale()).retain(p, reuse)
			}
			m.painted[subID] = saved
		}
		if !s.hideLibraryCover(subID, featured, p.Now()) {
			part.draw(p, part.box, 1)
		}
	}})
}

func (s *State) hideLibraryCover(id string, featured bool, now time.Time) bool {
	if s.departedLibraryCover(id, featured) {
		return true
	}
	flight := s.libraryCover.flight
	return flight != nil && flight.id == id && now.Sub(flight.started) < flight.spring.Duration
}

func (s *State) departedLibraryCover(id string, featured bool) bool {
	if s.libraryPoster.id == id && s.LibraryReturn == "following" &&
		((featured && s.Page == "following") || (!featured && s.Page == "episodes")) {
		return true
	}
	return s.followDetailNav.fromNewResources && s.followDetailNav.subID == id &&
		((featured && s.Page == "following") || (!featured && s.Page == "detail"))
}

func (s *State) measureLibraryCover(endpoint libraryCoverEndpoint, featured bool, pal *colorPalette) libraryCoverFrame {
	if !endpoint.element.Valid() {
		return libraryCoverFrame{}
	}
	screenW, screenH := s.lastWindowW, s.lastWindowH
	clip := ui.Rect{X: sidebarWidth, W: screenW - sidebarWidth, H: screenH}
	shadow := libraryCoverShadow{4, 12, -3, pal.cardShadow}
	details := float32(1)
	if featured {
		shadow = libraryCoverShadow{10, 24, -4, pal.cardShadowHover}
		if s.Page == "detail" {
			shadow = libraryCoverShadow{}
		}
		details = 0
		if scroll := s.libraryCover.heroScroll; scroll.Valid() {
			clip = intersectBrowseRects(clip, scroll.Bounds())
		}
	} else if browseRectVisible(s.followGridMotion.viewport) {
		clip = intersectBrowseRects(clip, s.followGridMotion.viewport)
	}
	if endpoint.hovered {
		shadow = libraryCoverShadow{14, 28, -6, pal.cardShadowHover}
	}
	box := endpoint.element.Bounds()
	radius := float32(coverRadius)
	if layout := endpoint.element.LayoutBounds(); layout.W > 0 {
		radius *= box.W / layout.W
	}
	return libraryCoverFrame{
		box: box, clip: clip, bitmap: endpoint.bitmap, missing: endpoint.missing, showCTA: endpoint.showCTA,
		details: details, shadow: shadow, radius: radius,
	}
}

func (s *State) paintLibraryCoverMotion(c *ui.Context, watch watchSummaries) {
	m := &s.libraryCover
	flight := m.flight
	if flight == nil {
		return
	}
	featured := s.Page != "following"
	endpoint, mounted := m.endpoints[flight.id]
	if !mounted {
		m.flight, m.shown = nil, libraryCoverFrame{}
		return
	}
	pal := colors(c)
	services := c.Services()
	ui.Overlay(c, func() {
		ui.Box(c.Key("library-cover-flight")).Absolute().Left(0).Right(0).Top(0).Bottom(0).
			IgnoreInput(true).AccessHidden(true).Draw(func(p *ui.Painter, viewport ui.Rect) {
			elapsed := p.Now().Sub(flight.started)
			if m.flight != flight || elapsed >= flight.spring.Duration {
				return
			}
			to := s.measureLibraryCover(endpoint, featured, pal)
			if !browseRectVisible(intersectBrowseRects(to.box, to.clip)) {
				m.flight, m.shown = nil, libraryCoverFrame{}
				services.Invalidate()
				return
			}
			progress := browseUnit(float32(flight.spring.Progress(elapsed) / flight.spring.Progress(flight.spring.Duration)))
			m.shown = flight.from.travel(to, progress, viewport)
			m.shown.draw(p, pal)
			from := flight.title.from
			titleInTopbar := s.Page == "episodes" && s.resourceTitle.progress > 0
			if titleInTopbar {
				m.titleShown = browseFrame{}
			} else if progress == 0 {
				if browseRectVisible(from.titleClip) {
					p.Clip(from.titleClip, 0, func() { from.drawTitle(p, pal.ink) })
					m.titleShown = from
				}
			} else if target := m.titles[flight.id]; browseRectVisible(target.title) && browseRectVisible(from.title) {
				title := browseFrame{
					title:      mixBrowseRect(from.title, target.title, progress),
					titleClip:  mixBrowseRect(from.titleClip, target.titleClip, progress),
					titleScale: mixBrowseValue(from.titleScale, target.titleScale, progress),
					opacity:    1,
				}
				flight.title.moveTitle(&title, target, progress)
				p.Clip(title.titleClip, 0, func() { title.drawTitle(p, pal.ink) })
				m.titleShown = title
			}
			p.AnimationFrame()
		})
		if sub, ok := s.subscription(flight.id); ok && m.posterSize.X > 0 && m.posterSize.Y > 0 {
			showCTA := endpoint.showCTA
			if featured {
				showCTA = flight.from.showCTA
			}
			decorations := ui.Box(c.Key("library-cover-details-flight")).Absolute().Top(0).Left(0).
				Size(m.posterSize.X, m.posterSize.Y).IgnoreInput(true).AccessHidden(true)
			decorations.Cache().Effect(browseCaptureEffect{paint: func(p *ui.Painter, _ ui.Rect, part browseImagePart) {
				frame := m.shown
				if m.flight == flight && frame.details > 0 && p.Now().Sub(flight.started) < flight.spring.Duration {
					p.Clip(frame.clip, 0, func() { part.draw(p, frame.box, frame.details) })
				}
			}})
			decorations.Children(func() {
				s.followCoverDetails(c, sub, m.posterSize.X, watch.forSubscription(sub).unwatched, showCTA, false)
			})
		}
	})
}

func (from libraryCoverFrame) travel(to libraryCoverFrame, progress float32, viewport ui.Rect) libraryCoverFrame {
	frame := from
	frame.box = mixBrowseRect(from.box, to.box, progress)
	frame.clip = mixBrowseRect(from.clip, viewport, browseUnit(progress/.25))
	if progress > .75 {
		frame.clip = mixBrowseRect(viewport, to.clip, browseUnit((progress-.75)/.25))
	}
	frame.radius = mixBrowseValue(from.radius, to.radius, progress)
	frame.shadow = libraryCoverShadow{
		y:      mixBrowseValue(from.shadow.y, to.shadow.y, progress),
		blur:   mixBrowseValue(from.shadow.blur, to.shadow.blur, progress),
		spread: mixBrowseValue(from.shadow.spread, to.shadow.spread, progress),
		ink:    from.shadow.ink.Mix(to.shadow.ink, progress),
	}
	frame.details = from.details * (1 - browseUnit(progress/.30))
	if progress > .5 {
		frame.details = to.details * browseUnit((progress-.5)/.5)
		frame.showCTA = to.showCTA
	}
	return frame
}

func (frame libraryCoverFrame) draw(p *ui.Painter, pal *colorPalette) {
	box := frame.box
	p.Clip(frame.clip, 0, func() {
		p.Shadow(box, frame.radius, 0, frame.shadow.y, frame.shadow.blur, frame.shadow.spread, frame.shadow.ink)
		p.Fill(box, pal.sunken, frame.radius)
		switch {
		case frame.bitmap != nil:
			width, height := frame.bitmap.Size()
			scale := min(box.W/float32(width), box.H/float32(height))
			w, h := float32(width)*scale, float32(height)*scale
			art := ui.Rect{X: box.X + (box.W-w)/2, Y: box.Y + (box.H-h)/2, W: w, H: h}
			p.Clip(art, frame.radius, func() { p.Image(frame.bitmap, art, ui.Contain) })
		case frame.missing:
			size := min(box.W, box.H) * .54
			p.Image(brandLogo, centeredLibraryArt(box, size), ui.Contain)
		case frame.placeholder.bitmap != nil:
			frame.placeholder.draw(p, centeredLibraryArt(box, 26), 1)
		}
	})
}

func centeredLibraryArt(box ui.Rect, size float32) ui.Rect {
	return ui.Rect{X: box.X + (box.W-size)/2, Y: box.Y + (box.H-size)/2, W: size, H: size}
}
