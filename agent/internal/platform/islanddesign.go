// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The island's look (docs/SYNC.md 2f): a few separate choices instead of named designs — its shape at rest, the
// player's layout, how the shortcuts look, its background, outline, corners and accent. composeIsland turns them
// into islandStyle, the one description both renderers read — the Windows island (mediaisland_windows.go,
// mediaisland_slim_windows.go, islanddesign_windows.go) and the Mac Island (mediaisland_darwin.go, islandmac.go) —
// and the dashboard draws its previews from (GET /api/island/look, islandlook.go), so the three never drift. The
// player layouts' geometry is playerLayout's, the same on both. Behaviour — peeks, cards, calls, the edge, drag and
// drop — is the same in every combination.
//
// Sizes are logical px on Windows and points on the Mac.

// IslandLook is the island's look as the user chose it (config.Island's rest, player, shortcutStyle, background,
// outline, corners and accent; island.bar off is RestHidden).
type IslandLook struct {
	Rest       string `json:"rest"`       // IslandRests: its shape while nothing happens
	Player     string `json:"player"`     // IslandPlayers: what the open island's media part looks like
	Tiles      bool   `json:"tiles"`      // the shortcuts are tiles with their names under them (else round icons)
	Background string `json:"background"` // IslandBackgrounds
	Outline    string `json:"outline"`    // IslandOutlines
	Corners    string `json:"corners"`    // IslandCornerStyles
	Accent     uint32 `json:"accent"`     // 0xRRGGBB; 0 = Same as Orbit (Settings → Appearance, else the art's)
}

// The choices' values, in the order the settings show them.
const (
	RestNotch  = "notch"  // a black tab hanging from its edge; the open island hangs from it too (the default)
	RestPill   = "pill"   // a floating capsule, which shows what plays or a waiting card
	RestLine   = "line"   // a thin short line
	RestHidden = "hidden" // nothing until there is news (island.bar off)

	PlayerCompact = "compact" // one row: small art, title over artist, controls at the right, progress round ⏯
	PlayerCard    = "card"    // art at the left, title and artist, a progress line with times, controls under it
	PlayerWide    = "wide"    // low and wide: art, "title · artist", controls, a thin progress line along the bottom
	PlayerCover   = "cover"   // the art fills the left part edge to edge; text and controls on a tint from it

	ShortcutIcons = "icons" // round buttons
	ShortcutTiles = "tiles" // rounded squares with the name under them

	BgArt    = "art"    // tinted by the album art (Follows the music)
	BgDark   = "dark"   // always dark
	BgLight  = "light"  // always light
	BgSystem = "system" // dark or light like the system
	BgGlass  = "glass"  // see-through: the desktop shows faintly behind it

	OutlineNone   = "none"
	OutlineThin   = "thin"   // a hairline a shade off the body
	OutlineAccent = "accent" // a ring in the accent colour
	OutlineGlow   = "glow"   // a soft glow of the accent instead of a shadow

	CornersRound  = "round"
	CornersSoft   = "soft"
	CornersSquare = "square"
)

var (
	IslandRests          = []string{RestNotch, RestPill, RestLine, RestHidden}
	IslandPlayers        = []string{PlayerCompact, PlayerCard, PlayerWide, PlayerCover}
	IslandShortcutStyles = []string{ShortcutIcons, ShortcutTiles}
	IslandBackgrounds    = []string{BgArt, BgDark, BgLight, BgSystem, BgGlass}
	IslandOutlines       = []string{OutlineNone, OutlineThin, OutlineAccent, OutlineGlow}
	IslandCornerStyles   = []string{CornersRound, CornersSoft, CornersSquare}
)

// DefaultIslandLook was every new install's look before 5.2, and is the Mac's (DefaultLookOn): Notch, Card, Follows the music, Thin line, Round, the shortcuts as
// icons and Orbit's accent.
var DefaultIslandLook = IslandLook{Rest: RestNotch, Player: PlayerCard, Background: BgArt, Outline: OutlineThin,
	Corners: CornersRound}

// DefaultLookOn is the one look Orbit gives the island on goos since 5.2 (the dashboard no longer picks one): on the Mac
// DefaultIslandLook, which hangs from the notch; elsewhere a line at rest and a compact, see-through, soft island
// without an outline.
func DefaultLookOn(goos string) IslandLook {
	if goos == "darwin" {
		return DefaultIslandLook
	}
	return IslandLook{Rest: RestLine, Player: PlayerCompact, Background: BgGlass, Outline: OutlineNone, Corners: CornersSoft}
}

// pick is v when it is one of vals, else def.
func pick(v string, vals []string, def string) string {
	if slices.Contains(vals, v) {
		return v
	}
	return def
}

// valid is l with every unknown choice the default's.
func (l IslandLook) valid() IslandLook {
	d := DefaultIslandLook
	l.Rest = pick(l.Rest, IslandRests, d.Rest)
	l.Player = pick(l.Player, IslandPlayers, d.Player)
	l.Background = pick(l.Background, IslandBackgrounds, d.Background)
	l.Outline = pick(l.Outline, IslandOutlines, d.Outline)
	l.Corners = pick(l.Corners, IslandCornerStyles, d.Corners)
	l.Accent &= 0xFFFFFF
	return l
}

// The twenty designs 5.0's first builds had (island.design) and the island.layout values before them, each as the
// nearest combination of choices, so a stored design keeps its shape, layout and colours on update. Notch stays
// Notch; a minimal-type layout is Wide, compact Compact, classic Card; Split's panel behind the art is Cover.
var legacyDesigns = []struct {
	id   string
	look IslandLook
}{
	{"minimal", IslandLook{Rest: RestPill, Player: PlayerWide, Background: BgArt, Outline: OutlineThin, Corners: CornersRound}},
	{"compact", IslandLook{Rest: RestLine, Player: PlayerCompact, Background: BgArt, Outline: OutlineThin, Corners: CornersRound}},
	{"classic", IslandLook{Rest: RestLine, Player: PlayerCard, Background: BgArt, Outline: OutlineThin, Corners: CornersRound}},
	{"notch", IslandLook{Rest: RestNotch, Player: PlayerWide, Background: BgDark, Outline: OutlineNone, Corners: CornersSoft}},
	{"tab", IslandLook{Rest: RestNotch, Player: PlayerWide, Background: BgSystem, Outline: OutlineThin, Corners: CornersSoft}},
	{"ink", IslandLook{Rest: RestPill, Player: PlayerWide, Background: BgDark, Outline: OutlineThin, Corners: CornersSoft}},
	{"paper", IslandLook{Rest: RestLine, Player: PlayerCard, Background: BgLight, Outline: OutlineThin, Corners: CornersSoft}},
	{"frost", IslandLook{Rest: RestPill, Player: PlayerWide, Background: BgGlass, Outline: OutlineThin, Corners: CornersRound}},
	{"outline", IslandLook{Rest: RestLine, Player: PlayerCompact, Background: BgSystem, Outline: OutlineAccent, Corners: CornersRound}},
	{"halo", IslandLook{Rest: RestPill, Player: PlayerWide, Background: BgDark, Outline: OutlineGlow, Corners: CornersRound}},
	{"slate", IslandLook{Rest: RestLine, Player: PlayerCard, Background: BgDark, Outline: OutlineThin, Corners: CornersSoft}},
	{"ember", IslandLook{Rest: RestPill, Player: PlayerWide, Background: BgDark, Outline: OutlineThin, Corners: CornersRound, Accent: 0xF59E0B}},
	{"mint", IslandLook{Rest: RestPill, Player: PlayerCompact, Background: BgLight, Outline: OutlineThin, Corners: CornersRound, Accent: 0x10B981}},
	{"split", IslandLook{Rest: RestPill, Player: PlayerCover, Background: BgSystem, Outline: OutlineThin, Corners: CornersSoft}},
	{"underline", IslandLook{Rest: RestLine, Player: PlayerCard, Background: BgSystem, Outline: OutlineNone, Corners: CornersSoft}},
	{"capsule", IslandLook{Rest: RestPill, Player: PlayerWide, Background: BgArt, Outline: OutlineThin, Corners: CornersRound}},
	{"block", IslandLook{Rest: RestLine, Player: PlayerCard, Background: BgSystem, Outline: OutlineThin, Corners: CornersSquare}},
	{"double", IslandLook{Rest: RestPill, Player: PlayerWide, Background: BgSystem, Outline: OutlineThin, Corners: CornersRound}},
	{"mono", IslandLook{Rest: RestLine, Player: PlayerCompact, Background: BgSystem, Outline: OutlineThin, Corners: CornersRound, Accent: 0x71717A}},
	{"neon", IslandLook{Rest: RestPill, Player: PlayerWide, Background: BgDark, Outline: OutlineAccent, Corners: CornersRound}},
}

// LegacyIslandDesigns are the old island.design values (still read, and written for an older Orbit).
func LegacyIslandDesigns() []string {
	ids := make([]string, len(legacyDesigns))
	for i, d := range legacyDesigns {
		ids[i] = d.id
	}
	return ids
}

// IslandLookOfDesign is the look an old island.design (or island.layout) value stands for; false: not one.
func IslandLookOfDesign(id string) (IslandLook, bool) {
	for _, d := range legacyDesigns {
		if d.id == id {
			return d.look, true
		}
	}
	return IslandLook{}, false
}

// LegacyDesignOf is the old island.design nearest to l, which an older Orbit reading the same config draws:
// the Notch, else the layout the player builds on.
func LegacyDesignOf(l IslandLook) string {
	switch {
	case l.Rest == RestNotch:
		return "notch"
	case l.Player == PlayerCompact:
		return LayoutCompact
	case l.Player == PlayerCard:
		return LayoutClassic
	}
	return LayoutMinimal
}

// LegacyLayoutOf is the old island.layout an older Orbit builds l on.
func LegacyLayoutOf(l IslandLook) string {
	switch l.Player {
	case PlayerCompact:
		return LayoutCompact
	case PlayerCard:
		return LayoutClassic
	}
	return LayoutMinimal
}

// islandStyle is the island's look composed from the choices: what the renderers draw.
type islandStyle struct {
	IslandLook

	// At rest (Windows: the bar; the Mac: the resting shape on a display without a notch).
	BarW, BarH int32   // without text
	TextH      int32   // its height while it holds text: the time, or (Pill) what plays
	Round      float64 // the bar's ends as a share of half its height: 1 = round, 0 = square
	BarColor   uint32  // the bar's colour (0 = a neutral grey); it takes the accent while something plays
	BarText    bool    // the bar shows what plays or a waiting card (Pill)

	// The island, open (and the bar while it holds text).
	Hang   bool    // hangs from its edge like a notch: square corners there, no gap
	Margin int32   // from its edge (Windows; 0 with Hang)
	Rad    int32   // its corners (the Mac: the bottom ones)
	Theme  string  // "" the system's, or always "dark" / "light"
	Tint   bool    // the body takes the album art's colour (else the theme's neutral)
	Alpha  float64 // the body's opacity (1 = solid)
	Edge   string  // OutlineNone | OutlineThin | OutlineAccent (a ring EdgeW wide)
	EdgeW  int32   //
	Glow   float64 // a halo of the accent around it (0 = none … 1)
	Shadow float64 // the drop shadow (1 = the usual, 0 = none)
	Wide   int32   // added to island.width when open (the Mac only takes it when it is negative)

	// The Mac.
	Wings int32  // each wing's width beside the notch (or half the pill on a display without one)
	Ink   uint32 // its colour on a display without a notch (always dark there: the content is light)
}

// composeIsland is the style look l stands for.
func composeIsland(l IslandLook) islandStyle {
	l = l.valid()
	st := islandStyle{IslandLook: l, Round: 1, Shadow: 1, Wings: 48, Ink: 0x0E0E10}
	switch l.Rest {
	case RestNotch:
		st.BarW, st.BarH, st.TextH, st.Hang, st.Shadow = 96, 8, 24, true, 0.6
		st.BarColor = 0x050505
		if l.Background == BgLight {
			st.BarColor = 0xE4E4E7
		}
	case RestPill:
		st.BarW, st.BarH, st.TextH, st.Margin, st.BarText, st.Wings = 64, 10, 26, 8, true, 52
	default: // the line, and the line nobody sees (Hidden: the island grows out of it)
		st.BarW, st.BarH, st.TextH, st.Margin = 48, 4, 24, 10
	}
	switch l.Corners {
	case CornersSoft:
		st.Rad, st.Round = 12, 0.6
	case CornersSquare:
		st.Rad, st.Round = 4, 0.25
	default:
		st.Rad = 20
	}
	switch l.Background {
	case BgArt:
		st.Tint = true
	case BgDark:
		st.Theme = "dark"
	case BgLight:
		st.Theme, st.Ink = "light", 0x262626
	case BgGlass:
		st.Alpha = 0.82
	}
	switch l.Outline {
	case OutlineNone:
		st.Edge = OutlineNone
	case OutlineAccent:
		st.Edge, st.EdgeW, st.Shadow = OutlineAccent, 2, st.Shadow*0.6
	case OutlineGlow:
		st.Edge, st.Glow = OutlineNone, 0.5
	default:
		st.Edge = OutlineThin
	}
	switch l.Player {
	case PlayerWide:
		st.Wide = 100
	case PlayerCover: // the art takes its height in width
		st.Tint, st.Wide = true, 40
	}
	return st
}

// dark: the style draws dark, given the system's theme.
func (st islandStyle) dark(system bool) bool {
	switch st.Theme {
	case "dark":
		return true
	case "light":
		return false
	}
	return system
}

// barRad is the corner radius of a shape h high (the bar, a small pill): Round of half its height.
func (st islandStyle) barRad(h float64) float64 { return h / 2 * min(max(st.Round, 0), 1) }

// shapeRad is the corner radius (device px) of the island's shape h px high at scale rad (the style's Rad in
// device px): a small pill's ends, never more than the style's corners.
func (st islandStyle) shapeRad(h, rad float64) float64 { return min(st.barRad(h), rad) }

// openW is the open island's width (logical px / points) for island.width width; mac: the Mac's, which the
// player only ever makes narrower (its notch panel never outgrows island.width).
func (st islandStyle) openW(width string, mac bool) int32 {
	w := islandWidthPx(width)
	if mac {
		return w + min(st.Wide, 0)
	}
	return w + st.Wide
}

// The bar while it holds text (the time): this much either side of the text (logical px / points), at least.
const barTextPad = 10

// textBar is the bar's size holding text textW wide (logical px; 0 = no text: the plain bar).
func (st islandStyle) textBar(textW int32) (w, h int32) {
	if textW <= 0 {
		return st.BarW, st.BarH
	}
	pad := max(int32(barTextPad), st.TextH/2-2)
	return max(st.BarW, textW+2*pad), st.TextH
}

// islandBody is the open island's colours in style st: its body's gradient (b0 on the art's side, b1 across) and
// the accent. base is the theme's neutral body; tint is the art's (or the device tile's) colour when tinted, which
// also gives the accent; orbit is Settings → Appearance's accent (0 = none), which tints the body only while
// nothing plays. The user's own accent (Accent) wins for the accent. The accent always keeps 3:1 against the body
// (it marks progress and selection), moved towards the text's colour when it doesn't.
func (st islandStyle) islandBody(dark bool, base, fallback, tint uint32, tinted, playing bool, orbit uint32) (b0, b1, acc uint32) {
	b0, b1, acc = base, base, fallback
	if orbit != 0 && (!tinted || !playing) {
		tint, tinted = orbit, true // cards, settings, nothing playing: the chosen colour
	}
	tinted = tinted && (playing || orbit != 0)
	if tinted {
		body, a := islandTint(tint, dark)
		acc = a
		if st.Tint {
			b0, b1 = body, mix(base, body, 0.3)
		}
		if orbit != 0 { // buttons, progress and selection take the chosen colour; the art still tints the body
			_, acc = islandTint(orbit, dark)
		}
	}
	switch {
	case st.Tint && tinted:
	case dark:
		b0 = mix(base, 0xFFFFFF, 0.04)
	default:
		b1 = mix(base, 0x000000, 0.03)
	}
	if st.Accent != 0 {
		acc = st.Accent
	}
	return b0, b1, legibleAccent(acc, mix(b0, b1, 0.5), dark)
}

// legibleAccent is acc moved towards white (dark) or black until it has 3:1 against body and the text on it
// (readableOn: a selected chip's) 4.5:1.
// legibleOn is c moved towards to (in 5 % steps) until it reads at need:1 or more on each of bgs (to if it never
// does): quieter text and icons keep a computed contrast on every background.
func legibleOn(c, to uint32, need float64, bgs ...uint32) uint32 {
	for k := 0.0; k <= 1; k += 0.05 {
		m, ok := mix(c, to, k), true
		for _, b := range bgs {
			ok = ok && contrastRatio(m, b) >= need
		}
		if ok {
			return m
		}
	}
	return to
}

// tileInk is the note's colour on a coloured art tile: white, or near-black where white reads below 3:1.
func tileInk(tile uint32) uint32 {
	if contrastRatio(0xFFFFFF, tile) >= 3 {
		return 0xFFFFFF
	}
	return 0x09090B
}

func legibleAccent(acc, body uint32, dark bool) uint32 {
	to := uint32(0x000000)
	if dark {
		to = 0xFFFFFF
	}
	for k := 0.0; k <= 1; k += 0.05 {
		if c := mix(acc, to, k); contrastRatio(c, body) >= 3 && contrastRatio(readableOn(c), c) >= 4.5 {
			return c
		}
	}
	return to
}

// contrastRatio is the WCAG contrast between two colours (1 … 21).
func contrastRatio(a, b uint32) float64 {
	la, lb := luminance(a)+0.05, luminance(b)+0.05
	return max(la, lb) / min(la, lb)
}

// mix blends a towards b by t (0..1).
func mix(a, b uint32, t float64) uint32 {
	ch := func(sh uint) uint32 {
		x, y := float64(a>>sh&0xFF), float64(b>>sh&0xFF)
		return uint32(x+(y-x)*t+0.5) << sh
	}
	return ch(16) | ch(8) | ch(0)
}

// ---- the player layouts ---------------------------------------------------------------------------------------

// pRect is a rectangle in logical px / points (W 0 = none).
type pRect struct {
	X int32 `json:"x"`
	Y int32 `json:"y"`
	W int32 `json:"w"`
	H int32 `json:"h"`
}

func (r pRect) r() int32     { return r.X + r.W }
func (r pRect) b() int32     { return r.Y + r.H }
func (r pRect) none() bool   { return r.W <= 0 || r.H <= 0 }
func (r pRect) cy() int32    { return r.Y + r.H/2 }
func sq(x, y, d int32) pRect { return pRect{x, y, d, d} }

// playerGeom is where a player layout puts the media part's pieces in an island W wide, from its top.
type playerGeom struct {
	H        int32 `json:"h"`        // the media part's height
	Art      pRect `json:"art"`      //
	ArtRad   int32 `json:"artRad"`   // its corners (0 with ArtFlush: the island's own)
	ArtFlush bool  `json:"artFlush"` // the art fills the island's left part edge to edge (Cover)
	Title    pRect `json:"title"`    // with Sub empty it holds "title · artist" on one line (Wide)
	Sub      pRect `json:"sub"`      //
	Prog     pRect `json:"prog"`     // the progress line (none: ProgRing, or no line)
	ProgRing bool  `json:"progRing"` // the progress runs round ⏯ (Compact)
	TimeL    pRect `json:"timeL"`    // the time played (none: not shown)
	TimeR    pRect `json:"timeR"`    // the time left
	Prev     pRect `json:"prev"`     // ⏮ (none without one)
	Play     pRect `json:"play"`     // ⏯ (none without an item)
	Next     pRect `json:"next"`     // ⏭
	Gear     pRect `json:"gear"`     // ⚙ (Windows; the Mac has it beside the notch)
	Ring     pRect `json:"ring"`     // the battery ring (none without one)
}

// playerLayout lays player out in an island W wide: item, prev and next say whether something plays and has ⏮ ⏭;
// ring whether the battery ring shows. Each layout differs in structure: where the art, the text, the progress and
// the controls go.
func playerLayout(player string, W int32, item, prev, next, ring bool) playerGeom {
	var g playerGeom
	place := func(r *pRect, x, cy, s int32) { *r = pRect{x, cy - s/2, s, s} }
	// the controls that exist in a row from x rightwards, centred on cy; returns their right end
	leftRow := func(x, cy, small, big, gap int32) int32 {
		if !item {
			return x
		}
		if prev {
			place(&g.Prev, x, cy, small)
			x += small + gap
		}
		place(&g.Play, x, cy, big)
		x += big
		if next {
			place(&g.Next, x+gap, cy, small)
			x += gap + small
		}
		return x
	}
	// … from x leftwards; returns their left end
	rightRow := func(x, cy, small, big, gap int32) int32 {
		if !item {
			return x
		}
		if next {
			x -= small
			place(&g.Next, x, cy, small)
			x -= gap
		}
		x -= big
		place(&g.Play, x, cy, big)
		if prev {
			x -= gap + small
			place(&g.Prev, x, cy, small)
		}
		return x
	}
	rowW := func(small, big, gap int32) int32 {
		w := big
		if prev {
			w += small + gap
		}
		if next {
			w += small + gap
		}
		return w
	}
	// ⚙ at the right, the ring left of it, centred on row cy; returns the left of what they take
	corner := func(cy, gear, rd int32) int32 {
		place(&g.Gear, W-8-gear, cy, gear)
		x := g.Gear.X - 6
		if ring {
			place(&g.Ring, x-rd, cy, rd)
			x = g.Ring.X - 8
		}
		return x
	}
	switch player {
	case PlayerCompact: // ( [art] Title          ⏮ (⏯) ⏭  ◎ ⚙ )   one row; the progress runs round ⏯
		//                 (       Artist                       )
		g.H = 56
		g.Art, g.ArtRad = sq(8, 8, 40), 10
		x := rightRow(corner(g.H/2, 26, 28)-2, g.H/2, 30, 36, 2)
		g.Title = pRect{g.Art.r() + 12, 9, x - 10 - (g.Art.r() + 12), 20}
		g.Sub = pRect{g.Title.X, 29, g.Title.W, 17}
		g.ProgRing = true
	case PlayerWide: // ( [a] Title · Artist             ⏮ ⏯ ⏭  ◎ ⚙ )   low and wide
		//              ( ━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━ )   a thin line along the bottom
		g.H = 48
		g.Art, g.ArtRad = sq(8, 8, 32), 8
		x := rightRow(corner(g.H/2, 24, 26)-2, g.H/2, 28, 32, 2)
		g.Title = pRect{g.Art.r() + 12, 14, x - 10 - (g.Art.r() + 12), 20}
		g.Prog = pRect{14, g.H - 4, W - 28, 2}
	case PlayerCover: // (ART | Title                   ◎ ⚙ )   the art edge to edge at the left; the rest on a
		//               (ART | Artist · on Pixel 8         )   tint taken from it
		//               (ART | ━━━━━━━━━━━━━━━━━━━━━━━━━━━ )
		//               (ART | ⏮ ⏯ ⏭                       )
		g.H = 104
		g.Art, g.ArtFlush = sq(0, 0, g.H), true
		x := corner(21, 26, 26)
		tx := g.Art.r() + 16
		g.Title = pRect{tx, 16, x - 4 - tx, 20}
		g.Sub = pRect{tx, 37, W - 16 - tx, 17}
		g.Prog = pRect{tx, 64, W - 16 - tx, 3}
		leftRow(tx-4, 86, 28, 34, 6)
	default: // PlayerCard: ( [ART] Title                      ◎ ⚙ )
		//                  ( [ART] Artist · on Pixel 8            )
		//                  ( [ART] ━━━━━━━━━━━━━━━━━━━━━━━━━━━━━ )
		//                  ( [ART] 1:35                     -2:28 )
		//                  ( [ART]        ⏮    ⏯    ⏭            )
		g.H = 128
		g.Art, g.ArtRad = sq(16, 16, 96), 14
		x := corner(21, 26, 26)
		tx := g.Art.r() + 14
		g.Title = pRect{tx, 18, x - 4 - tx, 20}
		g.Sub = pRect{tx, 39, W - 16 - tx, 17}
		g.Prog = pRect{tx, 66, W - 16 - tx, 4}
		g.TimeL = pRect{tx, 73, 64, 14}
		g.TimeR = pRect{W - 16 - 64, 73, 64, 14}
		leftRow((tx+W-16)/2-rowW(32, 38, 18)/2, 98, 32, 38, 18)
	}
	return g
}

// The shortcuts (island.shortcutStyle), logical px / points: round icons, or tiles with the name under them; the
// row inside the island and the pill beside it.
const (
	scTileW, scTileH = 64, 52 // a tile in the row (narrower when six share it)
	scTileRad        = 12
	scTileRowH       = 64 // the row with tiles (icons: mRowH / mxMediaRowH)
	scFloatTileW     = 64 // a tile in the floating pill
	scFloatTileH     = 50
)

// scTileName shortens a shortcut's name for a tile (it has room for about ten characters).
func scTileName(name string) string { return CleanDisplay(name, 12) }

// songTime is a playback time: 1:35, 1:02:14.
func songTime(ms int64) string {
	d := max(ms, 0) / 1000
	if d >= 3600 {
		return strconv.FormatInt(d/3600, 10) + ":" + pad2(d/60%60) + ":" + pad2(d%60)
	}
	return strconv.FormatInt(d/60, 10) + ":" + pad2(d%60)
}

func pad2(v int64) string {
	if v < 10 {
		return "0" + strconv.FormatInt(v, 10)
	}
	return strconv.FormatInt(v, 10)
}

// The tail of this file: the bar's clock, and how the Windows island moves.

// clockStyle is how the user's clock shows the time: 12- or 24-hour, the hour with or without a leading zero, what
// goes between hours and minutes ("" = ":"), and AM / PM (12-hour formats that name it) after the time or before it.
type clockStyle struct {
	h12, pad, ampm, ampmFirst bool
	sep                       string
}

// clockStyleOf reads a Windows time format (Control Panel → Region, "sShortTime": "HH:mm", "H.mm", "h:mm tt",
// "tt hh:mm", "HH 'h' mm"). Text in single quotes is literal. "" or no hour in it: the 24-hour clock, "09:05".
func clockStyleOf(f string) clockStyle {
	// text is f without the quotes; code is the same with quoted text masked, so the indexes match
	var text, code strings.Builder
	lit := false
	for _, r := range f {
		switch {
		case r == '\'':
			lit = !lit
		case lit:
			text.WriteRune(r)
			code.WriteString(strings.Repeat("_", len(string(r))))
		default:
			text.WriteRune(r)
			code.WriteRune(r)
		}
	}
	cs := code.String()
	i := strings.IndexAny(cs, "hH")
	if i < 0 {
		return clockStyle{pad: true}
	}
	t, j := strings.IndexByte(cs, 't'), i
	for j < len(cs) && cs[j] == cs[i] {
		j++
	}
	h12 := cs[i] == 'h'
	c := clockStyle{h12: h12, pad: j-i > 1, ampm: h12 && t >= 0, ampmFirst: h12 && t >= 0 && t < i}
	if m := strings.IndexByte(cs[j:], 'm'); m > 0 && m <= 8 {
		c.sep = text.String()[j : j+m]
	}
	return c
}

// islandClock is the time the bar shows (island.showTime), in the user's clock style: "14:05", "9:05", "2:05 PM".
func islandClock(now time.Time, c clockStyle) string {
	now = now.Local()
	h := now.Hour()
	if c.h12 {
		h = (h+11)%12 + 1
	}
	s := strconv.Itoa(h)
	if c.pad && h < 10 {
		s = "0" + s
	}
	sep := c.sep
	if sep == "" {
		sep = ":"
	}
	s += sep + now.Format("04")
	if !c.ampm {
		return s
	}
	ap := now.Format("PM")
	if c.ampmFirst {
		return ap + " " + s
	}
	return s + " " + ap
}

// clockSamples are the widest times the bar shows in style c ("00:00", "00:00 AM" and "00:00 PM"), so its width
// never changes with the minutes.
func clockSamples(c clockStyle) []string {
	c.pad = true
	zero := func(r rune) rune {
		if r >= '0' && r <= '9' {
			return '0'
		}
		return r
	}
	am, pm := time.Date(2000, 1, 1, 10, 0, 0, 0, time.Local), time.Date(2000, 1, 1, 22, 0, 0, 0, time.Local)
	if !c.ampm {
		return []string{strings.Map(zero, islandClock(am, c))}
	}
	return []string{strings.Map(zero, islandClock(am, c)), strings.Map(zero, islandClock(pm, c))}
}

// clockNextTick is how long until the bar's time changes (the next minute).
func clockNextTick(now time.Time) time.Duration {
	return now.Truncate(time.Minute).Add(time.Minute).Sub(now) + 5*time.Millisecond
}

// winMotion is how the Windows island moves in an opening style (island.opening, Openings): its open spring
// (response s, damping ratio) and its close (an ease-out this long). Classic is the Windows island's motion before 5.0.
type winMotion struct {
	Resp, Damp float64
	Close      time.Duration
}

var winMotions = map[string]winMotion{
	"classic": {Resp: 0.38, Damp: 0.75, Close: 180 * time.Millisecond},
	"swell":   {Resp: 0.30, Damp: 0.70, Close: 170 * time.Millisecond},
	"bouncy":  {Resp: 0.34, Damp: 0.55, Close: 200 * time.Millisecond},
	"snappy":  {Resp: 0.20, Damp: 1.0, Close: 120 * time.Millisecond},
}

// winMotionOf is an opening style's Windows motion (unknown: the default's).
func winMotionOf(opening string) winMotion {
	if m, ok := winMotions[opening]; ok {
		return m
	}
	return winMotions[DefaultOpening]
}

// springAt is a damped spring's position at t s (0 → 1; overshooting a little when damp < 1).
func springAt(t, damp, resp float64) float64 {
	if t <= 0 {
		return 0
	}
	omega := 2 * math.Pi / resp
	if damp >= 1 {
		x, _ := critSpring(-1, 0, omega, t)
		return 1 + x
	}
	wd := omega * math.Sqrt(1-damp*damp)
	return 1 - math.Exp(-damp*omega*t)*(math.Cos(wd*t)+damp*omega/wd*math.Sin(wd*t))
}
