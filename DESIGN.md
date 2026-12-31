# Dipper design system

Native desktop software for finding anime, following a release group, and
watching downloaded episodes. It renders with Go and MyGo.

This document is the target design. The screens under `cmd/dipper` migrate to
it; when one does, [docs/subsystems/gui.md](docs/subsystems/gui.md) and the
reference renders under `docs/assets/ui` change in the same commit. Until then
the renders linked at the end are the baseline, not the target.

## Principles

1. **Quiet.** The artwork supplies the color. The application supplies a calm,
   tactile frame: warm paper-and-inkstone neutrals (Xuan Paper Light and
   Pine-Soot Dark) paired with a monochrome ink/ivory accent (Wu-Mo in light,
   Ya-Bai in dark), large type for what matters, and space for the rest.
2. **Flat.** Content sits on the page. A boundary is made with space and
   alignment, not with a box. Liquid Glass overlays are used only where artwork
   or scrolling content sits behind them (poster status pills, poster hover
   actions, and the top/bottom scroll edges); a subtle cached blurred cover
   backdrop appears only behind the dark-mode episode library hero so light
   paper surfaces and modal dialogs stay uniform.
3. **Silent.** The interface does not describe itself. Controls are named by
   their label; nothing explains them.
4. **On intent.** A secondary action appears when the user shows interest in
   its region.
5. **Task first.** Surface the decisions and outcomes needed for the current
   task. Reveal technical fields, exceptional cases and advanced settings
   through labeled controls when they are needed to act or distinguish items.
6. **Recoverable.** Apply reversible watch-state and follow changes immediately
   with a visible undo action. Confirm permanent file deletion explicitly.
   Feedback identifies the outcome and available recovery in a short Chinese
   message close to the affected task.

## Product contract

- Browse posters, choose a release group, preview the matching resources, then
  confirm the follow. New matching releases download automatically, and
  recognized collections are skipped during follow checks.
- My Follows is a poster library. The whole tile opens that follow's episode
  library. A completed episode offers playback; an unfinished one shows
  progress.
- Resource selection, rule changes, pause, cancellation and folder access are
  secondary actions. A poster carries no play button.
- A preview writes nothing. Choosing existing resources and setting rules for
  future resources are separate choices.
- RSS, BT, regular expressions and source URLs are implementation details, not
  prerequisites.

## Layout and information

- **No box inside a box.** Pages carry no cards, no bordered groups and no panel
  wrapped around a group of controls. A settings section is a heading and its
  rows on the page. A download row is a row. Only a layer that floats above the
  page (dialog, popover, menu, side drawer) has a surface.
- **No extra dividers.** A hairline separates list rows only when whitespace
  alone cannot. A heading is never underlined, and a section is never framed.
- **No explanatory text.** No slogans, subtitles, secondary tags, hint strips,
  helper captions or descriptions under a control. A screen shows its title, its
  data and its actions. The only prose allowed is a terse state message with its
  action: an empty list, a failed load, a failed check or download, a
  destructive confirmation.
- **Hierarchy comes from type and space.** Weight, brightness and distance say
  what is a title, what is content and what is metadata. Do not add a label or a
  sentence to say it again.
- Titles wrap. Group names, file paths and resource titles wrap or scroll in
  their region; no line limit may hide the part of a release name that tells it
  apart from another.

## Color

**90% of any screen is black, white and gray; at most 10% is the single accent.**
The accent marks the core action (a primary button, the selected item, focus)
and key live data (progress, speed). It is never used for decoration.

No gradients on controls or cards, no saturated or neon colors, no frosted or
translucent navigation, toolbar, or dialog chrome (glass blur is reserved
exclusively for poster overlays above artwork, while scroll edges use an
unblurred background fade), no glow, no stacked or soft multi-layer shadows.
Rows rest without shadow; posters deepen a quiet single shadow on hover.

Values live in `cmd/dipper/appearance.go`. Text meets 4.5:1 against its actual
surface in both themes.

| Token | Light | Dark | Use |
| --- | --- | --- | --- |
| `canvas` | `#F7F5F0` | `#141311` | Window and page ground (warm Xuan paper / pine-soot) |
| `chrome` | `#EFECE5` | `#1A1816` | Opaque warm navigation rail and hover fill |
| `dialogSurface` | `#F7F5F0` | `#1C1A17` | Modal dialogs and browse detail drawer (same paper tone as canvas) |
| `surface` | `#FAF8F4` | `#22201D` | Menus, inputs, secondary buttons, selected segment |
| `surfaceHover` | `#F3F0E9` | `#2B2824` | Interactive surface hover |
| `sunken` | `#E7E3DA` | `#0F0E0C` | Segmented well, progress wells and cover placeholders |
| `segThumb` | `#FCFBF8` | `#2E2B27` | Active thumb inside a `sunken` segmented well |
| `ink` | `#23201C` | `#F2EFE9` | Titles, body, controls |
| `muted` | `#615B52` | `#BEB7AC` | Metadata, inactive controls |
| `subtle` | `#68625A` | `#98928A` | Shortcut badges, zero-count filters, breadcrumb separators |
| `accent` | `#23201C` | `#EFECE6` | Primary button fill (Wu-Mo ink / Ya-Bai ivory) |
| `accentHover` | `#38332D` | `#FAF8F4` | Primary hover |
| `accentPressed` | `#141210` | `#DCD6CC` | Primary press |
| `accentWash` | `#E5E1D8` | `#2C2925` | Selected navigation, tonal row actions, filters and inclusion |
| `accentInk` | `#23201C` | `#F2EFE9` | Links, active navigation ink and focus |
| `accentText` | `#FCFBF8` | `#161513` | Text on `accent` |
| `controlBorder` / `controlBorderHover` | `#89837B` / `#6A645D` | `#78736B` / `#9A948B` | Opaque `>= 3:1` interactive input and secondary control borders |
| `warningInk` / `warningWash` | `#6E5A20` / `#F4EFE0` | `#D8C382` / `#2E291C` | Muted antique-gold failed check or download notices |
| `errorInk` / `errorWash` | `#8E2936` / `#F5E8EA` | `#EBA3AD` / `#321F23` | Restrained crimson blocking errors and deletion |
| `glassBg` / `glassBorder` / `glassInk` | `rgba(24,22,19,.64)` / `rgba(255,250,240,.24)` / `#FCFBF8` | `rgba(20,19,17,.62)` / `rgba(255,248,236,.16)` / `#F5F2EC` | Media-only Liquid Glass poster pills and hover CTAs over artwork |
| `mediaBarTrack` | `rgba(24,22,19,.42)` | `rgba(10,9,8,.50)` | Translucent track behind the flush poster bottom progress bar |
| `scrim` | `rgba(24,22,19,.34)` | `rgba(10,9,8,.64)` | Modal dialog backdrop dimming |
| `topHighlight` | `rgba(255,252,245,.85)` | `rgba(255,248,236,.08)` | 1 DIP top specular rim on active thumbs and dark floating layers |
| `controlShadow` / `surfaceShadow` / `cardShadow` / `cardShadowHover` / `popoverShadow` | `ink` at 8% / 5% / 10% / 20% / 14% | `#000` at 26% / 24% / 44% / 64% / 54% | Tactile light control edge, poster hover depth, and floating popover elevation |
| `windowCloseHoverBg` / `windowCloseHoverInk` | `#C42B1C` / `#FFFFFF` | `#C42B1C` / `#FFFFFF` | Custom Windows titlebar close-button hover state |

`line`, `outline` and `hoverLine` are neutral alpha hairlines: `ink` at 8%, 16%
and 30% in light; at 7%, 13% and 26% in dark. They separate list rows and edge
floating layers without decorating. Interactive inputs, selectors and secondary
buttons use opaque warm-neutral `controlBorder` (`#89837B` in light, `#78736B`
in dark, `>= 3:1` non-text contrast against `canvas`, `surface` and `chrome`)
with `controlBorderHover` on hover and a subtle light-mode `controlShadow`
(`0 1 2`) so enabled controls stay clearly distinct from disabled states;
floating dark layers carry a subtle 1 DIP `topHighlight` inset shadow.

Warning and error colors appear only when something needs the user, always with
a text label. A healthy or finished state is plain `ink` or `muted` text, never
a green mark. Weight and brightness carry emphasis: titles are bold and `ink`;
body and metadata are lighter in weight and `muted`.

High contrast strengthens outlines and focus rings. The app icon is a
rounded-square warm Xuan-parchment tile (`#E7E3DA` with an 11% Wu-Mo hairline
edge) carrying a right-facing white-throated dipper (`#23201C` Wu-Mo ink
plumage, `#FCFBF8` warm-white throat bib and eye) poised over a calm warm-stone
stream (`#A39B8F`). Tray marks stay transparent single-ink cuts (`#23201C` for
light bars, `#F2EFE9` for dark bars) with a closed outer breast and knocked-out
inset bib and eye so they read cleanly on Windows taskbars and macOS template
menu bars. The cover fallback renders the transparent warm-stone symbol
(`assets/dipper.svg`) directly on `sunken`. Brand masters under `build/icon` and
the embedded copies under `cmd/dipper/assets` stay synchronized.

## Whitespace

Space is the main material. Padding inside components and margins between them
are 1.5 times what a conventional desktop page uses, and every value is on the
4 DIP grid. When a screen is crowded, remove content or give it another place;
do not tighten spacing.

## Typography

The font is **Geist**, registered with `ui.RegisterFont` in weights 400, 500, 600
and 700 and used for every text role. **Geist Mono** (weights 400 and 500) is
embedded offline for local file paths, tracker URLs, keyboard shortcut badges,
and raw release filenames. Both family lists continue
`Microsoft YaHei UI, PingFang SC, Noto Sans CJK SC` so Chinese text falls back to
a native face per platform. Dynamic numbers (speeds, progress percentages, file
sizes, ETAs, counts, and playback clocks) enable OpenType tabular numerals
(`tnum`) so live updates align without horizontal jitter. Every role scales with
the MyGo text scale.

| Role | Size | Weight | Color | Use |
| --- | --- | --- | --- | --- |
| Title | 24 | 700 | `ink` | Page and anime titles |
| Section | 18 | 600 | `ink` | Section and dialog headings |
| Body | 16 | 500 emphasis, 400 content | `ink` | Poster titles, row titles, content |
| Control | 14 | 500 | `ink` | Buttons, navigation, status labels |
| Meta | 14 | 400 | `muted` | Sizes, times, group names, speeds |

Nothing is smaller than 14. Line height is 1.3 for 24, 1.35 for 18 and 1.5 for 14 and 16.
Large text is never solved by shrinking it.

## Geometry

All spacing, sizes and radii are whole multiples of 4 DIP, without exception.
Only a 1 DIP outline and a 2 DIP underline, indicator dot radius, or progress
end cap sit below the grid; the icon stroke below is a drawing weight, not a
spacing value. Type sizes are a separate scale.

Scale: 4, 8, 12, 16, 20, 24, 32, 40, 48, 64.

| Element | Rule |
| --- | --- |
| Page insets | 40 left and right; 32 at the minimum window width |
| Page header | 36 above the title; 32 between groups; 16 within one |
| Navigation rail | 224 wide; 24 top and bottom, 16 side insets; items 44 high, 12 × 16 padding |
| Top bar | Fixed 64 slot on `canvas`, no divider, clear of native window controls |
| Buttons and inputs | 44 high at 100% text; 12 × 20 padding; 8 between icon and label |
| Compact controls | 8 × 16 padding; inline only |
| Icon buttons | 44 × 44 hit area around the 24 × 24 icon box |
| Poster grid | 24 horizontal gap, 36 vertical gap, 3–6 columns, rows top-aligned |
| Dialog | 40 padding; 24 between groups; footer outside the scroll region |
| Menu and popover | 12 outer padding; items 8 × 12; 4 between items |
| Status pill | 4 × 8 padding; failures, live progress, unwatched counts, and mode or recommendation tags |
| Progress bar | 4 high on `sunken` track; 2 semicircular end cap (`0` when flush along a poster bottom edge) |
| Indicator dot | 4 × 4 circle (2 radius); unread, followed, and poster status marks |

The window starts at 1320 × 900, supports 1040 × 720, and the reference fixture
is 1320 × 860. The grid's outer edges align with the page title.

### Radius

Radius follows component size and level, from 8 to 24, with 4 DIP concentric
inner radius (`coverRadius - 8`) for overlays inset 8 DIP inside a 12 DIP
poster.

| Radius | Components |
| --- | --- |
| 4 | Concentric poster glass pills and poster hover CTA (`12 - 8`) |
| 8 | Inputs, inline and compact buttons, segment items, menu items, pills |
| 12 | Buttons, navigation items, posters, segmented well |
| 16 | Menus, popovers, select panels |
| 24 | Browse side drawer, confirmation dialogs, large dialogs and sheets |

### Icons

Icons come from Reicon, <https://reicon.dev/docs>, in the outline style. The
glyph is 18 × 18 DIP with a 1.5 DIP stroke (`stroke-width="1.5"`, round caps and
joins, `stroke="currentColor"`, no fill), centered in a transparent 24 × 24 DIP
box. The box, not the glyph, is what layout aligns and spaces. The bird brand
mark is not an icon and is not replaced.

## Components

**Navigation.** A flat `chrome` rail. The selected item uses a gliding
`accentWash` capsule with `accentInk` text and its outline icon, never a colored
stripe; healthy unwatched counts on My Follows carry a 4 DIP `accent` dot. A
count shares the label row at 100% text and moves below it when text is
enlarged. The bottom holds Settings and the guide.

**Buttons, inputs and tabs.**

| Kind | Appearance |
| --- | --- |
| Primary | `accent` fill, `accentText` label, weight 500 |
| Secondary | `surface`, 1 DIP `controlBorder` + light `controlShadow`, `ink` label |
| Tonal row action | `accentWash` fill, `ink` label (`muted` when watched); elevates to `accent` fill with `accentText` on hover, press, or focus (episode library `播放`) |
| Quiet | No fill; `chrome` on hover |
| Input | `surface`, 1 DIP `controlBorder`, `accent` focus ring |
| Segmented | `sunken` well, 4 padding, gliding `segThumb` selected segment |
| Text tab | `muted`; `ink` with a gliding 2 DIP `accent` underline when selected |

A page has one primary button. Disabled and busy controls stay recognizable and
cannot start work twice. Focus stays visible without hover.

**Posters.** The whole tile, title included, is the target. The poster is shown
whole at the column width and its original image ratio; while loading or
missing, 1:1.36. A tile carries the title and, only when it needs the user, a
failure or live-progress pill anchored top-left and an unwatched count pill
anchored top-right (moving to bottom-right whenever the measured pill widths do
not fit side by side within the poster width, and lifting above a hover CTA or
colliding bottom-left secondary status so badges never stack over the artwork
center or overlap). Poster overlays use
4 DIP concentric corners inside the 12 DIP poster with 8 DIP inset. Metadata is
`muted` Meta text. 查看详情 appears on hover or focus. Wrapped titles may
lengthen a row but never move neighboring posters.

**Lists.** Rows are separated by 16 DIP above and below their content, with a
`chrome` fill on hover. A hairline is allowed between episode rows. A group
(a setting section, a download series) has a Section heading and 40 DIP above
it; it has no frame.

**Dialogs and menus.** A dialog is the one place a surface appears over the
page, with a scrim. Its action footer is outside the scroll region; Escape and
cancel keep their meaning. Reach every action at 1040 × 720 and 200% text.

## Interaction

### Controls on intent

Secondary actions are hidden at rest on posters, episode rows, resource rows,
download rows and group headings. They show when the pointer is over the
region, keyboard focus is inside it, scrolling brings it toward the viewport
edge, or the user starts working in it (selecting, typing, dragging).

- Showing a control never moves layout or scroll position. Its space is
  reserved, and only opacity changes, over 130 ms.
- Keyboard focus reveals the same controls, and hidden controls stay reachable
  by Tab.
- Actions that fix a failure (retry) and the page's primary action are never
  hidden.

### Cascading menus

A desktop menu whose item opens a submenu implements all three of the following
together, for parent menu A and submenu B:

1. **Open delay.** B opens after the pointer rests on its item for 120 ms. A
   click or Right Arrow opens it at once.
2. **Close delay.** B closes 300 ms after the pointer leaves both A's item and
   B. Entering either cancels the close. Escape, Left Arrow and a click outside
   close it at once.
3. **Safe triangle.** While B is open, take the current pointer position and the
   top and bottom edge points of B's side nearest A (extended by 8 DIP). While
   the pointer is inside that triangle and moving toward B, B stays open and the
   other items it crosses on the way do not take over. Leaving the triangle, or
   stopping inside A for longer than the open delay, lets the item under the
   pointer take over.

Up and Down move within a menu, Right enters a submenu and Left or Escape
leaves it. Reduced motion removes spatial transitions (using 150 ms in-place
fades) and keeps the timers.

In the episode library's More Actions menu, both levels grow from their
attached corner after window-edge placement, then shrink back to it. The
submenu's corner follows its parent row as the main panel moves. Opening
uses the 280 ms panel spring (200 ms by keyboard), with item fades staggered
by 25 ms after the panel starts to unfold. Closing uses the standard
fast-start curve over 160 ms (120 ms by keyboard). Hit targets use the
settled layout, and closing panels immediately release input and
accessibility focus. Left and Escape return focus to the opener of the
closed level. Resizing settles both levels immediately.

### Motion

Motion explains spatial continuity between states and settles promptly using
MyGo's velocity-preserving springs, cubic-bezier curves, and Oklab color
interpolation. Do not animate decoration.

#### Boundaries and workflow

- Stay within Dipper's existing Go + MyGo stack, tokens, components, and resting
  layouts. Preserve every action's behavior, copy, and final resting bounds —
  change only the transition between states.
- Operated elements morph and travel into the next state rather than vanishing
  and reappearing. Never add demo chrome, mock data, extra fonts, or
  unrequested dependencies or routing rewrites.
- Before adding or changing transitions, inventory the affected screens,
  overlays, timing curves, input paths, and reduced-motion hooks; prioritize
  continuity gaps by interaction frequency, disorientation risk, and scope; then
  implement and verify one cohesive slice at a time.

#### Continuity patterns

1. **Page navigation and scroll-to-topbar handoff.** Shared covers and titles
   carry into destination pages via keyed `Match` + `Fly` + `ScaleContent`
   (browse, following, and downloads into detail or episode library) and reverse
   on back navigation. From a Following poster to the episode library, the
   cover uses one image held for the full flight. Its frame and corner radius
   interpolate between the measured endpoints for that subscription. One title
   travels with the cover, moving glyph groups between baselines if wrapping
   differs. Both reverse from the last painted frame. Returning to a filtered,
   deleted, or offscreen poster settles directly.
   Browse detail carries the same cover and title into version setup, View
   Resources, subtitle-group chips, or the episode library from either the split
   drawer or the centered dialog. Back navigation reverses from the visible
   frame, including during entry or after scrolling the title into the topbar.
   Reselecting the subtitle group from View Resources carries its visible cover
   and title into version setup in `260 ms` (`190 ms` by keyboard). The old
   resource body fades out early, the picker appears after halfway, and focus
   moves into group search or to the first available group.
   Top-level sidebar switches glide vertically by tab order
   (`±12 DIP` `ChildExit`). In Settings, one title travels from the scrolled
   page heading to the compact topbar title across `12–68 DIP` of scroll,
   using smoothstep progress. It scales around the moving baseline and follows
   the same path in either scroll direction. Reduced motion fades between the
   two static positions in about `150 ms`. A resize settles the title directly.
   View Resources, version setup, and page-scrolling edit/backfill detail carry
   the anime title into the compact topbar beside the breadcrumb across
   `48–108 DIP` of scroll. A wrapped title brings its visible prefix into the
   single-line slot, and reduced motion fades the two positions in place in
   about `150 ms`. The episode library uses the same path when enlarged text
   puts the hero inside its scrolling viewport.
   In Downloads, the history entry label scales around its baseline into the
   history heading and retraces the path on return. The drawing starts from the
   last visible title on interruption. This flight uses
   `cubic-bezier(.32, .72, 0, 1)` for `240 ms` with the pointer or `180 ms` with
   the keyboard. The count fades at the queue entry, with the latest count
   appearing after halfway on return. Both navigation controls land at their
   final hit targets immediately.
2. **Card and modal expansion.** Browse posters expand into the right split
   drawer (wide windows) or centered dialog (narrow windows) on an opaque
   `dialogSurface`, scaling a single high-resolution title bitmap without a
   midpoint swap, fading secondary body content in after ~45–55% travel, and
   shrinking back to the originating poster on close. General modal dialogs use
   a persistent overlay host (`modalDialogHost`) so panels grow from and return
   to the trigger's bounds and preserve backdrop/panel exit transitions when
   state clears on confirm, cancel, or Escape. The file list measures its entry
   control and final dialog bounds, and its surface returns to the surviving
   button when the entry was a menu item. The update notice expands from the
   banner's full bounds, carrying the version into the release notes heading.
   Both reveal the dialog body after halfway and reverse from the last painted
   frame. Reduced motion fades the rendered dialog in place over `150 ms`.
   The update dialog opened in Settings also fades its full content and scrim
   in place, with an immediate return of focus on close.
   The queue's remove confirmation grows from the task button and reverses
   toward it on dismissal. If the task leaves the queue, the panel fades in
   place and focus returns to the download search field.
   The download-history confirmation grows from the selected menu item and
   returns to the row's management button. When that button is unavailable,
   the panel fades in place and focus returns to the history back button.
3. **Search, filtering, and list reveals.** Filtering and search keep toolbars
   anchored, translate retained items from old to new bounds (`ease-in-out`),
   fade departing items out early (`0–30%`), fade arriving items in late
   (`45–100%`), and stagger empty, loading, error, and body state reveals in
   place. Download search moves the matching group headings and task rows for
   `220 ms` and reveals new results from halfway. When no opaque item remains
   visible, part of the departing content stays visible into the reveal
   to avoid exposing an empty list. A new query retargets from the last painted
   frame.
   View Resources keeps the selected episode row moving between its list
   positions when filtering and clearing. Clearing restores the original scroll
   position and returns focus to the episode control when it is available.
   Version setup uses the same row continuity for episode comparison. Changing
   subtitle or release preferences retains version rows across the boundary
   between the first four choices and the expanded list.
   The resource filter button label takes `260 ms` (`190 ms` by keyboard) to
   travel into the filter panel heading as the page returns to the top. Closing
   returns focus to the source button when visible, with the local filter
   toggle as the fallback. Tracker address search matches rows by address
   across the reset to page one, taking `220 ms` to filter and `180 ms` to
   clear. Ordinary pagination still slides by direction.
4. **Control-anchored panels.** Cascading menus (`···`), row action menus,
   `glidingSelect` dropdowns, and word popovers unfold from the trigger's corner
   (`AttachedOrigin`), stagger internal items by `25 ms` (after a `50 ms` open
   settle), and slide a shared `Match` highlight (`180 ms` spring) under pointer
   or keyboard selection. Inserting, removing, or reordering rows shifts
   siblings smoothly into place without jumping. With reduced motion, the
   episode row and download-history management menus and word popovers fade in
   place over `150 ms` in either direction, releasing focus and input immediately on
   close. Reopening continues from the current opacity. With standard motion,
   the episode management menu reverses from its last painted size and keeps
   the same item hit areas.
5. **Elastic shared-capsule indicators.** The sidebar selection pill, season and
   version/proxy segmented thumbs, weekday underline, following and download
   filter pills, suggested-word choice pills, and appearance preview frames
   share a single painted indicator (`paintElasticIndicator`). On change, the
   leading edge moves first and the trailing edge follows along
   `cubic-bezier(.32, .72, 0, 1)`, stretching mid-flight with up to `15%`
   perpendicular compression before settling; switched tab content enters from
   the selected tab's side.
6. **Layout reflow.** Poster-grid changes (weekday switches, search filtering,
   and opening or closing the wide browse split drawer) and collapsible panels
   (`Collapse` with rotating chevrons) move every retained element from its old
   coordinate to its new coordinate. Download groups commit the new layout
   immediately. Chevron rotation, the task reveal beneath the header, and the
   translation of following groups share one `ease-in-out` progress and
   reverse from the last painted frame. Pointer transitions take `240 ms`,
   or `300 ms` for groups with six or more tasks. Keyboard transitions take
   `180 ms`. Reduced motion uses a `150 ms` in-place task fade.
   Completed or removed queue tasks fade while siblings move into the vacated
   space. The queue reveals its empty state after the last task leaves.
   Cross-row grid items exit past their old
   row's trailing edge and enter from the next row's leading edge rather than
   crossing diagonally over the grid.
   During a season or year change, the outgoing grid stays visible as a
   non-interactive snapshot for up to `350 ms`. The loading status sits beside
   the catalog heading above the grid. If rows arrive during this interval,
   shared posters move to their new positions by anime ID. If loading takes
   longer, the outgoing posters fade away and the catalog shows its loading
   state until rows arrive. Navigation and filters remain available.
7. **Live data and inline state.** Progress bars (follow tiles, episode watch
   resume, downloads, software updates) interpolate smoothly (`Animate`) instead
   of snapping; live speeds and counts use `ContentTransition{Numeric: true}`;
   controls that relocate between layout states (such as the settings proxy test
   button) travel via shared `Match` + `Fly`. Any future compact-bar or summary
   expansion follows the same rule: shared marks, titles, and primary controls
   travel continuously onto an opaque surface instead of redraw-replacing.

#### Rendering, timing, and desktop rules

- **Single element and zero-reflow painting.** Reuse the same element or a keyed
  `Match` shared element; measure start and end bounds (`Effect`/`PaintEffect`,
  `Bounds()`, and `LayoutBounds()`) and animate via transform/composited
  drawing (`browse_motion.go`, `grid_motion.go`, `indicator_motion.go`) rather
  than animating layout-reflowing `width`, `height`, `top`, or `margin` on
  siblings.
- **Fade windows and text scaling.** Source-only content fades out within the
  first `25%–35%` of travel; destination-only content fades in after `45%–55%`.
  Text that changes size scales a single rendered node/bitmap directly instead
  of cross-fading duplicated text nodes.
- **Layering and radii.** Expanded panels stay opaque so underlying content
  never bleeds through. Moving elements paint above siblings while in flight and
  return to normal z-order on rest. Corners follow the `8–24 DIP` radius scale
  with concentric inset padding.
- **Desktop curves and durations.** Desktop durations are roughly two-thirds of
  mobile timings and shorten further for keyboard navigation:
  - Tactile color, hover, shadow, and press: `220 ms` critically-damped spring
    (`Bounce: 0`, `Oklab: true`), press scale `0.975`; poster hover lifts
    `-4 DIP` with deepened shadow and glass CTA `6 DIP` slide.
  - Panels, hero flights, dialogs, menus, and popovers: `280 ms` pointer spring
    (`Bounce: 0.04`) / `200 ms` keyboard (`220 ms` for browse poster-to-panel
    flights; `120–160 ms` `EaseIn` exits); menu highlight `180 ms` spring
    (`Bounce: 0`).
  - Elastic shared-capsule indicators: `cubic-bezier(.32, .72, 0, 1)`, `280 ms`
    pointer / `190 ms` keyboard.
  - Grid reflow and same-screen moves: `ease-in-out`, `240 ms` pointer /
    `180 ms` keyboard / `220 ms` search. Season changes use the same grid
    reflow for shared posters and retain the title `Morph`.
  - Stagger and live updates: `25 ms` menu/select item stagger (within the
    `20–50 ms` band), `130 ms` controls-on-intent opacity reveal, `320 ms`
    (`360 ms` on downloads) progress-bar interpolation, and `180 ms` `EaseOut`
    numeric transitions.
- **Interruptibility and desktop ergonomics.** Mid-flight actions immediately
  retarget from the current rendered frame without waiting for prior motion to
  finish or locking input. Click hit targets remain at committed resting bounds
  during animation so rapid clicks never miss. Hover never triggers layout
  shifts. Desktop drawers and dialogs grow from their trigger rather than
  scaling the application window, and split views animate only the affected pane
  (plus sibling grid reflow when the split opens or closes).
- **Static exemption.** Window resize and responsive breakpoint changes are not
  transitions and never animate (`windowResized` settles active motion
  immediately).
- **Reduced motion and accessibility.** `State.ReduceEffects` and the system
  reduce-motion preference remove spatial translation and scaling, keeping state
  updates, focus indicators, contrast, menu timers, and ~`150 ms` in-place
  opacity fades. Opening a drawer, dialog, sub-page, or menu moves focus to its
  heading or safe initial control, and closing returns focus to the triggering
  element (or a safe fallback if off-screen or absent); screen-reader semantics
  stay unchanged.

#### MyGo implementation mechanisms

Dipper implements these rules natively in `cmd/dipper` using MyGo primitives:
`Match` + `Fly` + `ScaleContent` (`appearance.go`) for cross-state shared
elements, `ChildExit` + `Morph` for directional views, `Collapse` enter/exit
for disclosures and conditional forms, `AttachedOrigin` popovers/menus
(`cascading_menu.go`), persistent `modalDialogHost` overlays (`typography.go`,
avoiding `DialogBase` teardown before exit transitions finish), and
`Draw`/`Effect`/`LayoutBounds()` composited capture/painting
(`browse_motion.go`, `grid_motion.go`, `library_cover_motion.go`,
`indicator_motion.go`) for zero-reflow flight and elastic indicators.

### Behavior that stays

- Keyboard navigation, visible focus, tooltips and accessible labels.
- Selection, undo and redo, preview isolation, stale-result cancellation and
  persistence.
- No click moves a scroll position, and a state update never replaces a keyed
  scroll container.
- At 200% text, controls wrap and long content scrolls; every primary action is
  reachable at the minimum window size in both themes.

## Pages

Every page obeys the rules above. What is specific to each:

1. **Browse.** The season title, then the year, season, and search controls on
   one wrapping row, then weekday tabs, then the poster grid. No hint strip. The
   detail panel opens beside the grid, or as a dialog at narrow widths, with the
   cover, title, update day, premiere date, follow state (with followed subtitle
   group names), synopsis, available subtitle groups and external links; its
   body scrolls on its own, its primary action reuses the loaded detail, and
   followed anime also offer 进入剧集库. Back restores its reading position.
2. **Choose and follow.** The anime title, release group and watch version lead
   with unnumbered section headings (`观看版本`, `已播出的 N 集`). Version
   choices show resolution, subtitle language, episode coverage and typical size
   with tabular numerals. Encoding, container and similar technical fields
   expand on request and appear immediately when needed to distinguish versions
   or assess playback compatibility. Download all aired episodes or follow
   future updates with one confirmation. The anchored footer sits flat on
   `canvas` under a subtle `line` divider, shows the selection size and
   destination, and leaves safe scroll padding so the last item is never
   occluded. When selecting a subtitle group before an explicit pick, the
   recommended group highlights on the left (with tabular resource counts) and
   shows its version and recent-release preview immediately on the right.
   Original-title filtering and exact release selection remain available when
   needed.
3. **My Follows.** The title, search and add, then the poster grid. Failed checks
   sort first and keep their retry. The main click opens the episode library.
4. **Episode library.** The anime title with its group and status, a management
   menu, and the episode list in episode order, unknown numbers last. A finished
   episode shows its number, watch state and playback action. The file list
   carries its original title. Duplicate episodes show the distinguishing
   release information, and unidentified or unfinished episodes retain the
   original title. A failed episode offers recovery. Batch watched marking
   and cancelling a follow while keeping files offer undo in a floating top-right toast that
   preserves the list's layout. Undo restores saved progress and leaves
   subsequent playback changes intact. For exclusive downloads, the
   [cancellation dialog](docs/assets/ui/35-unfollow.png) offers an unchecked
   file deletion option. Selecting it reveals a permanent deletion warning
   and a [destructive confirmation](docs/assets/ui/35-unfollow-narrow-dark.png).
5. **Downloads.** Series headings toggle their groups. Batch pause remains
   directly available and group folder access, details and batch deletion are
   in an overflow menu. Known-episode rows lead with episode number and parsed
   version summary above a single-line ellipsized raw release filename, followed
   by progress and tabular metrics. A file conflict opens one recovery panel
   from either Downloads or the episode library, with the saved location and
   applicable actions. Stop, remove-task and delete-files retain their distinct
   effects. Each row's single primary transfer action (`暂停`, `继续`,
   `停止分享`, or `重试`) stays visible at rest while secondary row actions
   appear on intent.
6. **Settings.** Appearance, download location, playback, notifications,
   window behavior and updates lead inside a `720 DIP` maximum-width column with
   standard left-label/value and right-action row alignment separated by subtle
   `line` hairlines between sibling rows. Advanced download parameters,
   trackers, source routes, upload/sharing and proxy settings expand together
   under 高级设置. Automatic player detection reports the result and makes
   custom path editing optional. The download sharing-policy link reveals and
   scrolls to the appropriate settings. Saved light, dark and system preferences
   apply at once.

Close-window behavior keeps the existing ask, background or quit preference.
Platform-specific close and activation behavior is not a visual decision.

## Verification

The real rendered picture decides. A computed size, padding or color is not
evidence; an image is.

After each UI change, render with `--render` and look at the actual images, in
both themes, at 1320 × 860, at 1040 × 720 and at 200% text. Check on the image:

- alignment of every edge to the title and grid;
- line breaks, including long titles, group names and file paths;
- whitespace, including that no gap is tighter than the spec;
- clipping and occlusion by the top bar, footers, popovers and dialogs.

Then:

- drive `ui.Tester` through navigation, playback entry, intent reveals and the
  cascading menu (including a pointer path inside and outside the safe
  triangle), and check text contrast;
- verify continuity motion invariants: first and last frames match the true
  resting state with no pixel jump on handoff; exercise long and short text,
  missing artwork, first/last items, empty lists, scrolled lists, rapid
  consecutive clicks, mid-flight reversal/retargeting, window resize static
  exemption, light/dark themes, `State.ReduceEffects` / OS reduced motion, and
  keyboard navigation with focus handoff and return;
- prove each behavioral regression with `cmd/redcheck` against the previous
  implementation;
- run `scripts/build.ps1 -Test`, `gofmt -l cmd internal`, and the Linux and macOS
  cross-builds;
- refresh the images under `docs/assets/ui` for each screen the change touches.

Fixture renders prove layout and appearance. They do not prove live source
availability, real downloads, native Windows DPI, screen-reader behavior, or
runtime behavior on macOS and Linux; a report says so.

Baseline renders from the design this document replaces:
[Browse, light](docs/assets/ui/01-browse.png),
[Browse, dark](docs/assets/ui/01-browse-dark.png),
[My Follows](docs/assets/ui/03-following.png),
[Episode library](docs/assets/ui/13-episode-library-dark.png),
[Downloads](docs/assets/ui/04-downloads-dark.png) and
[Settings](docs/assets/ui/05-settings.png).
