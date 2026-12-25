package main

import (
	"slices"
	"sort"

	"github.com/egoist/mygo/ui"
)

const resourceWindowThreshold = 32
const resourceRowOverscan = 3

func (s *State) resourceRowTransition() ui.ElementTransition {
	transition := reorderRowTransition(s.windowResized)
	if s.resourceRows.frame == s.viewFrame {
		// Scrolling virtual rows out of the tree must not leave exit copies
		// with the same focus identity as a row that scrolls back into view.
		transition.Enter, transition.Exit = nil, nil
	}
	return transition
}

type resourceRowLayout struct {
	content             uint64
	width, textScale    float32
	focused, showTitles bool
}

type measuredResourceRow struct {
	index   int
	element ui.Element
}

// The rows share the detail page's scroller with the header and footer.
// A pair of spacers reserves the extent of rows outside each built range.
type resourceRowWindow struct {
	layout        resourceRowLayout
	heights       map[string]float32
	ids           []string
	offsets       []float32
	estimate      float32
	dirty         bool
	frame         uint64
	host          ui.Element
	rows          []measuredResourceRow
	top, viewport float32
	first, last   int
	focused       string
	revealFocus   bool
}

func (s *State) bindResourceFilterFocus(id string, button ui.Element) {
	if s.resourceFilterFocus != id {
		return
	}
	button.Focus(ui.FocusOptions{PreventScroll: true})
	if s.resourceRows.revealFocus {
		button.ScrollIntoView()
	}
	s.resourceFilterFocus = ""
}

func (w *resourceRowWindow) updateOffsets() {
	w.offsets = slices.Grow(w.offsets[:0], len(w.ids)+1)[:len(w.ids)+1]
	for i, id := range w.ids {
		height := w.heights[id]
		if height == 0 {
			height = w.estimate
		}
		w.offsets[i+1] = w.offsets[i] + height
	}
	w.dirty = false
}

func (w *resourceRowWindow) rowAt(y float32) int {
	return min(len(w.ids)-1, sort.Search(len(w.ids), func(i int) bool { return w.offsets[i+1] > y }))
}

func (w *resourceRowWindow) visible(y, viewport float32) (int, int) {
	end := w.offsets[len(w.ids)]
	y = min(y, max(0, end-viewport))
	return w.rowAt(y), w.rowAt(y + viewport)
}

func (s *State) mountResourceRows(c *ui.Context, host ui.Element, ids []string, focused bool, render func(int) ui.Element) {
	w := &s.resourceRows
	w.revealFocus = false
	if len(ids) <= resourceWindowThreshold {
		w.revealFocus = s.resourceFilterFocus != "" && w.frame+1 == s.viewFrame
		for i := range ids {
			render(i)
		}
		return
	}

	width, height := c.Size()
	scale := textScale(c)
	layout := resourceRowLayout{
		content: s.currentResourceListContentSignature(), width: width, textScale: scale,
		focused: focused, showTitles: s.TitleSetup || s.ShowOriginalTitles || s.EpisodeFilter != "" || !s.OnlyMatches,
	}
	if w.layout != layout {
		clear(w.heights)
		w.layout, w.dirty = layout, true
	}
	if w.heights == nil {
		w.heights = make(map[string]float32)
	}
	w.estimate = 100 * scale
	if focused && !layout.showTitles {
		w.estimate = 52 * scale
	}
	if len(w.ids) != len(ids) || &w.ids[0] != &ids[0] || w.dirty {
		w.ids = ids
		w.updateOffsets()
	}
	w.host, w.frame = host, s.viewFrame
	viewport := w.viewport
	if viewport == 0 || s.windowResized {
		viewport = height
	}
	scrollY := s.ResourceScroll.Y
	first, last := w.visible(scrollY-w.top, viewport)
	w.first, w.last = max(0, first-resourceRowOverscan), min(len(ids)-1, last+resourceRowOverscan)
	keep := w.focused
	if s.resourceFilterFocus != "" {
		keep = s.resourceFilterFocus
	}
	// Keep a focused control and its Tab neighbors alive if the pointer scrolls
	// it away. A pending filter focus may also be outside the current range.
	keepIndex := -1
	if keep != "" {
		keepIndex = slices.Index(ids, keep)
	}
	if keepIndex >= 0 && s.resourceFilterFocus == keep {
		w.revealFocus = keepIndex < first || keepIndex > last
	}
	w.rows = w.rows[:0]
	space := func(start, end int) {
		if end > start {
			ui.Box(c).Height(w.offsets[end] - w.offsets[start]).Shrink(0).AccessHidden(true)
		}
	}
	build := func(first, last int) {
		for i := first; i <= last; i++ {
			w.rows = append(w.rows, measuredResourceRow{i, render(i)})
		}
	}
	keepFirst, keepLast := max(0, keepIndex-1), min(len(ids)-1, keepIndex+1)
	switch {
	case keepIndex >= 0 && keepLast < w.first:
		space(0, keepFirst)
		build(keepFirst, keepLast)
		space(keepLast+1, w.first)
		build(w.first, w.last)
		space(w.last+1, len(ids))
	case keepIndex >= 0 && keepFirst > w.last:
		space(0, w.first)
		build(w.first, w.last)
		space(w.last+1, keepFirst)
		build(keepFirst, keepLast)
		space(keepLast+1, len(ids))
	default:
		if keepIndex >= 0 {
			w.first, w.last = min(w.first, keepFirst), max(w.last, keepLast)
		}
		space(0, w.first)
		build(w.first, w.last)
		space(w.last+1, len(ids))
	}
}

func (s *State) measureResourceRows(c *ui.Context, scroll ui.Element) {
	w := &s.resourceRows
	if w.frame != s.viewFrame {
		return
	}
	services := c.Services()
	scroll.DrawOver(func(_ *ui.Painter, _ ui.Rect) {
		if !w.host.Valid() {
			return
		}
		viewport, host := scroll.LayoutBounds(), w.host.LayoutBounds()
		previousTop, previousViewport := w.top, w.viewport
		scrollY := s.ResourceScroll.Y
		w.top, w.viewport = host.Y-viewport.Y+scrollY, viewport.H
		y := scrollY - w.top
		first, last := w.visible(y, w.viewport)
		var adjustment float32
		w.focused = ""
		for _, row := range w.rows {
			id := w.ids[row.index]
			if row.element.FocusWithin() {
				w.focused = id
			}
			measured := row.element.LayoutBounds().H
			if measured <= 0 || w.heights[id] == measured {
				continue
			}
			adjustment += measured - (w.offsets[row.index+1] - w.offsets[row.index])
			w.heights[id], w.dirty = measured, true
		}
		// Layout has already included the actual heights in MaxY.
		estimatedEnd := s.ResourceScroll.MaxY - adjustment
		if adjustment > 0 && estimatedEnd > 0 && scrollY >= estimatedEnd-0.5 && !s.ResourceScroll.Scrolling() {
			s.ResourceScroll.Y = s.ResourceScroll.MaxY
		}
		if w.dirty || first < w.first || last > w.last || previousTop != w.top || previousViewport != w.viewport {
			services.Invalidate()
		}
	})
}
