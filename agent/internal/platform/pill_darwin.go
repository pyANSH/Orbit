// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"math"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/ebitengine/purego/objc"

	"orbit/internal/cocoa"
)

// The panel engine shared by the macOS islands (mediaisland_darwin.go, callisland_darwin.go; their pure logic is in
// islandmac.go). An island is one borderless, non-activating NSPanel above other apps' windows (status level, on
// every Space and over full-screen apps, hidden from screenshots and recordings like the Windows islands). Each
// panel's buttons, labels and an invisible "hit" view that gets the body's clicks and drags are plain AppKit views;
// everything here runs on the main thread. The Objective-C classes are defined once per process (purego callbacks
// are never freed).
//
// The motion (docs/wayfinder/island-smoothness/SPEC.md 3.2, 5): the window has a fixed size, large enough for the
// island's shapes (mxEnvelope), and isn't resized while it shows unless a shape no longer fits. The island's shape is
// a clipping, layer-backed view (the clip) that Core Animation moves inside it: its width and x on one curve, its
// height, y and corner radius on another (mxPlan). An open is a CASpringAnimation, model first; a close is a
// CABasicAnimation ease-out that keeps the old size (the model) until it ends, then hands over in a transaction's
// completion block. A motion starts from what is on screen (the presentation layer) at its current speed, so
// interrupting one is smooth. The shadow is a layer shadow behind the clip whose path follows it (keyframes from
// the same plan). Each layout is a content box at the clip's top-left; a new one fades in as the old one fades out,
// so nothing is built during a motion. While the clip changes width, each element of a box rides its edge (mxEdge,
// SPEC addendum): left-half elements move with the clip's left edge (they need no animation), right-half ones with
// its right edge, plain full-width views stretch and centred ones stay centred, all on the width's curve. The window ignores mouse events except while the
// pointer is on the shape (click hand-off): a tracking area on the shape's rectangle switches it, and moves inside
// it test the rounded corners; a tucked-away shape (mxGoal.Passive) never takes clicks. A swipe moves and fades the stage (everything in the window), never the window; its
// spring-back and fly-away run on the view's display link. With Reduce motion it all happens at once.
//
// mxHoverArea (the window that watches an island's hover area by tracking-area events, SPEC 3.1), mxQuietWatch
// (the full-screen check on app, Space and display changes, its window list read off the main thread),
// mxScreenWindows (other apps' window frames for it: CGWindowListCopyWindowInfo, bounds only — no window names, so
// no Screen Recording permission), settings chips and a soft pulse for the call island's folded bar are here too.

// Mouse events a hit view or the root reports (islandPanel.onMouse). Enter and exit carry no event (ev 0).
const (
	mxMouseDown = iota
	mxMouseDragged
	mxMouseUp
	mxMouseRight
	mxMouseEnter
	mxMouseExit
	mxMouseMoved // over the shape
	mxMouseOther // a middle (or other) button let go anywhere on the island
)

const (
	mxAnim        = 0.2 // seconds: the island fading in and out
	mxShadowAlpha = 0.3 // the shape's shadow
)

// mxGoal is where an island wants its shape: R (top-down screen points) rounded by Rad, on the display Mon (its
// bounds). The window also holds Room (a bigger shape it may open into soon; zero = none), so that open needs no
// new window. Fills are the shape's fill views (islandPanel.addFill) and their opacity there. Passive: the island
// is tucked away, so the window ignores clicks even on the shape (SPEC 5); its tracking area still reports hover.
// Flush: the shape sits flush with the display's top (the notch layout), so only its bottom corners round.
type mxGoal struct {
	R        iRect
	Rad      float64
	Mon      iRect
	Room     iRect
	PrimaryH float64
	NoShadow bool
	Passive  bool
	Flush    bool
	Shoulder float64 // radius of each small return where the notch meets the screen edge
	Fills    []mxFill
	Card     bool // the media island's card (or settings): a motion to or from it moves on the opening style (mxStyleOf)
}

// mxFill is a fill view's opacity in a goal. Snap: a motion that raises it does so at its start, not over the fade
// (the invisible pill turns opaque as the open starts, decision 11).
type mxFill struct {
	View  ID
	Alpha float64
	Snap  bool
}

// mxPinned is a content box in the clip, at its top-left, laid out w points wide.
type mxPinned struct {
	view    ID
	w       float64
	elems   []mxElem // the box and what is in it, with the edge each rides (found when it is first placed)
	placed  bool     // shown at least once (else it waits for the next place or motion)
	leaving bool     // replaced: it fades out and goes when the motion ends
	stowed  bool     // kept built out of sight: it fades out like a replaced box and stays (stow, unstow)
}

// mxElem is one view of a content box (the box itself first): its frame in its parent as laid out, and its edge.
type mxElem struct {
	view ID
	f    cocoa.Rect
	edge mxEdge
}

// islandPanel is one island's window.
type islandPanel struct {
	panel  ID // OrbitIslandPanel (retained)
	root   ID // OrbitIslandRoot: the content view; it owns the tracking area
	target ID // OrbitIslandTarget: buttons and menu items send press: here, the display link frame: (retained)
	key    bool
	shared int // the panel's sharing type as setShared set it: 0 = as made (none), 1 = hidden, 2 = in screen shares

	onPress    func(tag int)         // a button or menu item (its tag)
	onMouse    func(kind int, ev ID) // the body (hit views) and the shape's tracking area
	onEsc      func()                // Escape while the panel is key
	onRelayout func()                // the appearance or the displays changed
	onSettled  func()                // a motion reached its end

	shown bool // wanted on screen
	gen   int  // bumps on every show / hide: a fade-out only orders out the panel it was started for

	env    iRect // the window's frame (top-down screen points)
	stage  ID    // the whole window's box: a swipe moves and fades it
	shadow ID    // the shadow's layer (layer-hosting, y-up)
	clip   ID    // the shape
	fills  []ID  // views that fill the shape, under the content
	boxes  mxBoxes
	shape  mxShape // where the shape goes, or is (window points)
	model  mxShape // where its model is (a close leaves it at the old shape until it ends)
	goal   mxGoal  // the last goal
	gkind  mxMotion
	shadOn bool

	moving bool    // a motion runs
	mgen   int     // bumps when a motion starts or stops: a completion only ends its own
	plan   mxPlan  // the running motion
	planAt float64 // when it started (CACurrentMediaTime)

	track  ID   // the tracking area over the shape
	over   bool // the pointer is on the shape (its tracking area)
	accept bool // the window takes mouse events

	link   ID // the running display link (nil = none)
	linkFn func(t float64) bool
	linkT0 float64
}

// islandOf maps the panel and its target to the island (the Objective-C side of the classes below).
var islandOf cocoa.Ivar[*islandPanel]

var (
	islandClassesOnce sync.Once
	islandScreensOnce sync.Once
	islandPanels      []*islandPanel // every island made (main thread), for display changes
)

// defineIslandClasses defines the island classes (once).
func defineIslandClasses() {
	islandClassesOnce.Do(func() {
		cocoa.Load("AppKit")
		cocoa.Load("QuartzCore")
		owner := func(view ID) *islandPanel { return islandOf.Get(cocoa.Send(view, "window")) }
		cocoa.Define("OrbitIslandPanel", "NSPanel", nil,
			cocoa.Method{Sel: "canBecomeKeyWindow", Fn: func(self ID, _ cocoa.SEL) bool {
				p := islandOf.Get(self)
				return p != nil && p.key
			}},
			cocoa.Method{Sel: "canBecomeMainWindow", Fn: func(self ID, _ cocoa.SEL) bool { return false }},
			// AppKit keeps windows below the menu bar (it moved the island and its hover strip down by the menu
			// bar's height on displays without a notch): the island goes exactly where it is put, flush with the top.
			cocoa.Method{Sel: "constrainFrameRect:toScreen:", Fn: func(self ID, _ cocoa.SEL, frame cocoa.Rect, screen ID) cocoa.Rect {
				return frame
			}},
			cocoa.Method{Sel: "cancelOperation:", Fn: func(self ID, _ cocoa.SEL, sender ID) {
				defer cocoa.Recover("island escape")
				if p := islandOf.Get(self); p != nil && p.onEsc != nil {
					p.onEsc()
				}
			}},
		)
		cocoa.Define("OrbitIslandRoot", "NSView", nil,
			cocoa.Method{Sel: "isFlipped", Fn: func(self ID, _ cocoa.SEL) bool { return true }},
			cocoa.Method{Sel: "mouseEntered:", Fn: func(self ID, _ cocoa.SEL, ev ID) {
				defer cocoa.Recover("island enter")
				if p := owner(self); p != nil {
					p.hover(true)
				}
			}},
			cocoa.Method{Sel: "mouseExited:", Fn: func(self ID, _ cocoa.SEL, ev ID) {
				defer cocoa.Recover("island exit")
				if p := owner(self); p != nil {
					p.hover(false)
				}
			}},
			cocoa.Method{Sel: "mouseMoved:", Fn: func(self ID, _ cocoa.SEL, ev ID) {
				defer cocoa.Recover("island move")
				if p := owner(self); p != nil {
					p.moved(ev)
				}
			}},
			// other buttons' events go up the responder chain from the view under the mouse to the root
			cocoa.Method{Sel: "otherMouseUp:", Fn: func(self ID, _ cocoa.SEL, ev ID) {
				defer cocoa.Recover("island other mouse")
				if p := owner(self); p != nil && p.onMouse != nil {
					p.onMouse(mxMouseOther, ev)
				}
			}},
			cocoa.Method{Sel: "viewDidChangeEffectiveAppearance", Fn: func(self ID, _ cocoa.SEL) {
				defer cocoa.Recover("island appearance")
				if p := owner(self); p != nil && p.onRelayout != nil {
					cocoa.Async(p.onRelayout) // not inside AppKit's appearance pass
				}
			}},
		)
		cocoa.Define("OrbitIslandBox", "NSView", nil,
			cocoa.Method{Sel: "isFlipped", Fn: func(self ID, _ cocoa.SEL) bool { return true }},
		)
		mouse := func(kind int) func(self ID, _ cocoa.SEL, ev ID) {
			return func(self ID, _ cocoa.SEL, ev ID) {
				defer cocoa.Recover("island mouse")
				p := owner(self)
				if p == nil || p.onMouse == nil {
					return
				}
				if kind == mxMouseDown && !p.onShape(ev) { // a press that the window got just outside the shape
					p.setAccept(false)
					return
				}
				p.onMouse(kind, ev)
				if kind == mxMouseUp && !p.over { // a drag let go outside: clicks go through again
					p.setAccept(false)
				}
			}
		}
		cocoa.Define("OrbitIslandHit", "NSView", nil,
			cocoa.Method{Sel: "isFlipped", Fn: func(self ID, _ cocoa.SEL) bool { return true }},
			cocoa.Method{Sel: "acceptsFirstMouse:", Fn: func(self ID, _ cocoa.SEL, ev ID) bool { return true }},
			cocoa.Method{Sel: "needsPanelToBecomeKey", Fn: func(self ID, _ cocoa.SEL) bool {
				p := owner(self)
				return p != nil && p.key
			}},
			cocoa.Method{Sel: "mouseDownCanMoveWindow", Fn: func(self ID, _ cocoa.SEL) bool { return false }},
			cocoa.Method{Sel: "mouseDown:", Fn: mouse(mxMouseDown)},
			cocoa.Method{Sel: "mouseDragged:", Fn: mouse(mxMouseDragged)},
			cocoa.Method{Sel: "mouseUp:", Fn: mouse(mxMouseUp)},
			cocoa.Method{Sel: "rightMouseDown:", Fn: mouse(mxMouseRight)},
		)
		// buttons work on the first click without activating anything
		cocoa.Define("OrbitIslandButton", "NSButton", nil,
			cocoa.Method{Sel: "acceptsFirstMouse:", Fn: func(self ID, _ cocoa.SEL, ev ID) bool { return true }},
		)
		defineShelfClasses()
		cocoa.Define("OrbitIslandTarget", "NSObject", nil,
			cocoa.Method{Sel: "press:", Fn: func(self ID, _ cocoa.SEL, sender ID) {
				defer cocoa.Recover("island button")
				if p := islandOf.Get(self); p != nil && p.onPress != nil {
					if cocoa.Get[bool](sender, "isKindOfClass:", cocoa.Class("NSView")) {
						i := p.boxes.current()
						if i < 0 || !cocoa.Get[bool](sender, "isDescendantOf:", p.boxes[i].view) {
							return
						}
					}
					p.onPress(int(cocoa.Get[int64](sender, "tag")))
				}
			}},
			cocoa.Method{Sel: "screensChanged:", Fn: func(self ID, _ cocoa.SEL, note ID) {
				defer cocoa.Recover("island screens")
				for _, p := range islandPanels {
					if p.onRelayout != nil {
						p.onRelayout()
					}
				}
			}},
			cocoa.Method{Sel: "islandFrame:", Fn: func(self ID, _ cocoa.SEL, link ID) {
				defer cocoa.Recover("island frame")
				if p := islandOf.Get(self); p != nil {
					p.frame(link)
				}
			}},
		)
	})
}

// setShared shows the panel in screen shares, recordings and screenshots (island.inShare) or keeps it out of them
// (NSWindowSharingNone, as it is made).
func (p *islandPanel) setShared(on bool) {
	want := map[bool]int{false: 1, true: 2}[on]
	if p == nil || p.panel == 0 || p.shared == want || itraceOn() { // the bench's recorder needs it read-only always
		return
	}
	cocoa.Send(p.panel, "setSharingType:", uint64(want-1)) // NSWindowSharingNone = 0, NSWindowSharingReadOnly = 1
	p.shared = want
}

// newIslandPanel makes an island's panel (hidden). key: the panel may become key when its body is clicked (Escape,
// Return, Tab), still without activating Orbit.
func newIslandPanel(title string, key bool) *islandPanel {
	defineIslandClasses()
	p := &islandPanel{key: key, shadOn: true}
	const style = 1 << 7 // NSWindowStyleMaskBorderless (0) | NSWindowStyleMaskNonactivatingPanel
	w := cocoa.Send(cocoa.Send(cocoa.Class("OrbitIslandPanel"), "alloc"), "initWithContentRect:styleMask:backing:defer:",
		cocoa.Rect{W: 100, H: 40}, uint64(style), uint64(2), false) // NSBackingStoreBuffered
	cocoa.Send(w, "setReleasedWhenClosed:", false)
	cocoa.Send(w, "setTitle:", cocoa.String(title)) // VoiceOver names the window by it
	cocoa.Send(w, "setLevel:", int64(25))           // NSStatusWindowLevel: above other apps' windows and the Dock
	// canJoinAllSpaces | stationary | ignoresCycle | fullScreenAuxiliary: on every Space, over full-screen apps,
	// not moved by Mission Control and not in Command-` cycling.
	cocoa.Send(w, "setCollectionBehavior:", uint64(1|1<<4|1<<6|1<<8))
	cocoa.Send(w, "setHidesOnDeactivate:", false)
	cocoa.Send(w, "setBecomesKeyOnlyIfNeeded:", true)
	cocoa.Send(w, "setOpaque:", false)
	cocoa.Send(w, "setBackgroundColor:", cocoa.Send(cocoa.Class("NSColor"), "clearColor"))
	cocoa.Send(w, "setHasShadow:", false)            // a layer shadow follows the shape instead
	cocoa.Send(w, "setIgnoresMouseEvents:", true)    // clicks go through, except on the shape (setAccept)
	cocoa.Send(w, "setMovable:", false)              // it moves only where the island puts it
	cocoa.Send(w, "setSharingType:", uint64(0))      // NSWindowSharingNone: not in screenshots / recordings
	cocoa.Send(w, "setAnimationBehavior:", int64(2)) // NSWindowAnimationBehaviorNone: the island fades itself
	if itraceOn() {
		cocoa.Send(w, "setSharingType:", uint64(1)) // read-only: the bench's frame recorder (bench/frames.swift) sees it
	}

	root := cocoa.Send(cocoa.Send(cocoa.Class("OrbitIslandRoot"), "alloc"), "initWithFrame:", cocoa.Rect{W: 100, H: 40})
	cocoa.Send(root, "setAutoresizingMask:", uint64(2|16)) // follows the window
	cocoa.Send(root, "setWantsLayer:", true)
	cocoa.Send(w, "setContentView:", root)
	cocoa.Release(root) // the window holds it

	p.stage = mxBox(root, cocoa.Rect{W: 100, H: 40}, 2|16)
	cocoa.Send(p.stage, "setWantsLayer:", true)
	// the shadow: a layer-hosting view under the clip; the shadow is a sublayer in its own, y-up space
	host := cocoa.Send(cocoa.Send(cocoa.Class("NSView"), "alloc"), "initWithFrame:", cocoa.Rect{W: 100, H: 40})
	hl := cocoa.New("CALayer")
	cocoa.Send(host, "setLayer:", hl)
	cocoa.Release(hl) // the view holds it
	cocoa.Send(host, "setWantsLayer:", true)
	cocoa.Send(host, "setAutoresizingMask:", uint64(2|16))
	p.shadow = cocoa.New("CAShapeLayer")
	cocoa.Send(p.shadow, "setFrame:", cocoa.Rect{W: 100, H: 40})
	cocoa.Send(p.shadow, "setAutoresizingMask:", uint32(2|16)) // kCALayerWidthSizable | kCALayerHeightSizable
	cocoa.Send(hl, "addSublayer:", p.shadow)
	cocoa.Release(p.shadow) // its superlayer holds it
	cocoa.Send(p.shadow, "setShadowColor:", cocoa.Get[uintptr](cocoa.RGB(0, 0, 0), "CGColor"))
	cocoa.Send(p.shadow, "setShadowOpacity:", float32(mxShadowAlpha))
	cocoa.Send(p.shadow, "setShadowRadius:", float64(12))
	cocoa.Send(p.shadow, "setShadowOffset:", cocoa.Size{W: 0, H: -4})
	mxAdd(p.stage, host, cocoa.Rect{W: 100, H: 40})
	// the shape: it clips the fills and the content to its rounded rectangle
	p.clip = mxBox(p.stage, cocoa.Rect{}, 0)
	cocoa.Send(p.clip, "setWantsLayer:", true)
	cocoa.Send(p.clip, "setClipsToBounds:", true) // false by default with the macOS 14 SDK
	cl := cocoa.Send(p.clip, "layer")
	cocoa.Send(cl, "setMasksToBounds:", true)
	if cocoa.Get[bool](cl, "respondsToSelector:", cocoa.Sel("setCornerCurve:")) {
		cocoa.Send(cl, "setCornerCurve:", caConst("kCACornerCurveContinuous", "continuous"))
	}

	p.panel, p.root = w, root
	p.target = cocoa.Send(cocoa.Class("OrbitIslandTarget"), "new")
	islandOf.Set(w, p)
	islandOf.Set(p.target, p)
	islandPanels = append(islandPanels, p)
	islandScreensOnce.Do(func() {
		name := cocoa.StringConst("AppKit", "NSApplicationDidChangeScreenParametersNotification")
		if name == 0 {
			name = cocoa.String("NSApplicationDidChangeScreenParametersNotification")
		}
		center := cocoa.Send(cocoa.Class("NSNotificationCenter"), "defaultCenter")
		cocoa.Send(center, "addObserver:selector:name:object:", p.target, cocoa.Sel("screensChanged:"), name, ID(0))
	})
	return p
}

// dark: the island draws in a dark appearance.
func (p *islandPanel) dark() bool { return cocoa.Dark(cocoa.Send(p.panel, "effectiveAppearance")) }

// ---- content ------------------------------------------------------------------------------------------------

// addFill puts view in the shape, under the content, larger than any shape the window holds, so it fills the clip
// however the clip moves (the island sets its opacity through mxGoal.Fills).
func (p *islandPanel) addFill(view ID) {
	cocoa.Send(view, "setWantsLayer:", true)
	cocoa.Send(p.clip, "addSubview:positioned:relativeTo:", view, int64(-1), ID(0)) // NSWindowBelow: under the boxes
	cocoa.Release(view)
	p.fills = append(p.fills, view)
	p.frameFills()
}

// solidFill adds a fill of colour c, see-through until a goal raises it.
func (p *islandPanel) solidFill(c uint32) ID {
	v := cocoa.Send(cocoa.Send(cocoa.Class("NSView"), "alloc"), "initWithFrame:", cocoa.Rect{})
	cocoa.Send(v, "setWantsLayer:", true)
	setFillColor(v, c)
	cocoa.Send(v, "setAlphaValue:", float64(0))
	p.addFill(v)
	return v
}

// setFillColor gives fill v (solidFill's) colour c.
func setFillColor(v ID, c uint32) {
	cocoa.Send(cocoa.Send(v, "layer"), "setBackgroundColor:", cocoa.Get[uintptr](mxColor(c, 1), "CGColor"))
}

// frameFills sizes the fills to three windows around the clip's origin.
func (p *islandPanel) frameFills() {
	w, h := float64(max(p.env.w(), 100)), float64(max(p.env.h(), 40))
	for _, f := range p.fills {
		cocoa.Send(f, "setFrame:", cocoa.Rect{X: -w, Y: -h, W: 3 * w, H: 3 * h})
	}
}

// mxBoxes are a panel's content boxes, oldest first: replaced ones fading out, stowed ones, and the current one
// (the newest of the rest). Its methods keep the list only; the panel adds and removes the views.
type mxBoxes []mxPinned

// current is the index of the box the island shows (or will), -1 = none.
func (bs mxBoxes) current() int {
	for i := len(bs) - 1; i >= 0; i-- {
		if !bs[i].leaving && !bs[i].stowed {
			return i
		}
	}
	return -1
}

// stowed is the index of the stowed box view, -1 = none.
func (bs mxBoxes) stowed(view ID) int {
	return slices.IndexFunc(bs, func(b mxPinned) bool { return b.stowed && b.view == view })
}

// stow marks the current box, view, stowed. false: view isn't current, or was never shown (gone: remove it).
func (bs *mxBoxes) stow(view ID) (ok bool, gone ID) {
	i := bs.current()
	if i < 0 || (*bs)[i].view != view {
		return false, 0
	}
	if !(*bs)[i].placed {
		*bs = slices.Delete(*bs, i, i+1)
		return false, view
	}
	(*bs)[i].stowed = true
	return true, 0
}

// unstow makes the stowed box view current again, newest; the current one is replaced (gone: never shown, remove
// it). false: view isn't stowed.
func (bs *mxBoxes) unstow(view ID) (ok bool, gone ID) {
	i := bs.stowed(view)
	if i < 0 {
		return false, 0
	}
	b := (*bs)[i]
	*bs = slices.Delete(*bs, i, i+1)
	if c := bs.current(); c >= 0 {
		if (*bs)[c].placed {
			(*bs)[c].leaving = true
		} else {
			gone = (*bs)[c].view
			*bs = slices.Delete(*bs, c, c+1)
		}
	}
	b.stowed = false
	*bs = append(*bs, b)
	return true, gone
}

// drop takes the stowed box view off the list: true = remove it.
func (bs *mxBoxes) drop(view ID) bool {
	i := bs.stowed(view)
	if i >= 0 {
		*bs = slices.Delete(*bs, i, i+1)
	}
	return i >= 0
}

// removeView takes view out of the window (0 = nothing).
func removeView(view ID) {
	if view != 0 {
		cocoa.Send(view, "removeFromSuperview")
	}
}

// newContent makes the box (w×h points, laid out from its top-left) for the island's next layout. It shows with the
// next place or motion, at the shape's top-left, and the box it replaces fades out. During a motion it takes the
// replaced box's opacity at once (the motion that follows moves what is in it).
func (p *islandPanel) newContent(w, h int32) ID {
	box := mxBox(p.clip, mxFr(0, 0, w, h), 0)
	cocoa.Send(box, "setWantsLayer:", true)
	if i := p.boxes.current(); i >= 0 {
		old := &p.boxes[i]
		switch {
		case !old.placed:
			cocoa.Send(old.view, "removeFromSuperview")
			p.boxes = slices.Delete(p.boxes, i, i+1)
		case p.moving:
			cocoa.Send(box, "setAlphaValue:", cocoa.Get[float64](old.view, "alphaValue"))
			ol, nl := cocoa.Send(old.view, "layer"), cocoa.Send(box, "layer")
			if a := cocoa.Send(ol, "animationForKey:", cocoa.String("opacity")); a != 0 {
				cocoa.Send(nl, "addAnimation:forKey:", a, cocoa.String("opacity"))
			}
			cocoa.Send(old.view, "removeFromSuperview")
			old.view, old.w, old.elems = box, float64(w), nil
			return box
		default:
			old.leaving = true
		}
	}
	cocoa.Send(box, "setAlphaValue:", float64(0))
	p.boxes = append(p.boxes, mxPinned{view: box, w: float64(w)})
	return box
}

// newStowed makes a box (like newContent) that is stowed from the start: built out of sight for a later unstow, while
// the box on screen stays.
func (p *islandPanel) newStowed(w, h int32) ID {
	box := mxBox(p.clip, mxFr(0, 0, w, h), 0)
	cocoa.Send(box, "setWantsLayer:", true)
	cocoa.Send(box, "setAlphaValue:", float64(0))
	cocoa.Send(box, "setHidden:", true) // AppKit hit-tests a see-through view: a hidden one takes no click
	p.boxes = append(p.boxes, mxPinned{view: box, w: float64(w), stowed: true})
	return box
}

// stow keeps the box on screen, view, built: it fades out with the next place or motion, like a replaced one, and
// stays for unstow. false: view isn't the box on screen, or was never shown (it goes).
func (p *islandPanel) stow(view ID) bool {
	ok, gone := p.boxes.stow(view)
	removeView(gone)
	return ok
}

// unstow makes the stowed box view the island's content again, in place of the one there: it fades in with the next
// place or motion. false: view isn't stowed here.
func (p *islandPanel) unstow(view ID) bool {
	ok, gone := p.boxes.unstow(view)
	removeView(gone)
	if ok { // over the box it replaces, which takes clicks until it goes (NSWindowAbove)
		cocoa.Send(view, "setHidden:", false)
		cocoa.Send(p.clip, "addSubview:positioned:relativeTo:", view, int64(1), ID(0))
	}
	return ok
}

// dropStowed removes the stowed box view (what it shows went out of date, or the display goes to a call).
func (p *islandPanel) dropStowed(view ID) {
	if p.boxes.drop(view) {
		removeView(view)
	}
}

// shownAlpha is b's opacity at the end of a motion (a replaced box goes before then).
func (b *mxPinned) shownAlpha() float64 {
	if b.stowed {
		return 0
	}
	return 1
}

// edges finds b's elements and the edge each rides (mxEdgeOf), once its layout is in it: the box itself (it
// stretches, so nothing in it is cut off), then its subviews, and theirs inside a box that stretches. A view added
// later stays where it was laid out.
func (b *mxPinned) edges() {
	if b.elems != nil {
		return
	}
	f := cocoa.Get[cocoa.Rect](b.view, "frame")
	b.elems = []mxElem{{b.view, cocoa.Rect{W: b.w, H: f.H}, mxEdgeStretch}}
	plain := []ID{cocoa.Class("NSView"), cocoa.Class("OrbitIslandBox"), cocoa.Class("OrbitIslandHit")}
	var in func(parent ID, w float64)
	in = func(parent ID, w float64) {
		for _, v := range cocoa.Items(cocoa.Send(parent, "subviews")) {
			f := cocoa.Get[cocoa.Rect](v, "frame")
			isPlain := slices.ContainsFunc(plain, func(c ID) bool { return cocoa.Get[bool](v, "isMemberOfClass:", c) })
			e := mxEdgeOf(f.X, f.W, w, isPlain)
			if e == mxEdgeLeft { // it rides the clip's left edge with the box: nothing to move
				continue
			}
			cocoa.Send(v, "setWantsLayer:", true)
			b.elems = append(b.elems, mxElem{v, f, e})
			if e == mxEdgeStretch && cocoa.Get[bool](v, "isMemberOfClass:", plain[1]) {
				in(v, f.W)
			}
		}
	}
	in(b.view, b.w)
}

// at is e's frame in a shape w points wide.
func (b *mxPinned) at(e mxElem, w float64) cocoa.Rect {
	x, ew := mxEdgeAt(e.edge, e.f.X, e.f.W, w-b.w)
	return cocoa.Rect{X: x, Y: e.f.Y, W: ew, H: e.f.H}
}

// place puts b's elements' models where a shape w points wide has them.
func (b *mxPinned) place(w float64) {
	b.edges()
	for _, e := range b.elems {
		cocoa.Send(e.view, "setFrame:", b.at(e, w))
	}
}

// move animates b's elements from where a shape from points wide has them to where one to wide does, on c (the
// width's curve) from t0; hold keeps them there (a close's deferred model).
func (b *mxPinned) move(from, to float64, c mxCurve, t0 float64, hold bool) {
	b.edges()
	for _, e := range b.elems {
		f0, f1 := b.at(e, from), b.at(e, to)
		l := cocoa.Send(e.view, "layer")
		ax, _ := anchor(l)
		if a, z := f0.X+ax*f0.W, f1.X+ax*f1.W; math.Abs(z-a) >= 0.01 {
			caAnimate(l, "position.x", a, z, c, t0, hold)
		}
		if math.Abs(f1.W-f0.W) >= 0.01 {
			caAnimate(l, "bounds.size.width", f0.W, f1.W, c, t0, hold)
		}
	}
}

// boxPoint is ev's location in view's coordinates (a content box: top-down from its top-left).
func (p *islandPanel) boxPoint(ev, view ID) (float64, float64) {
	pt := cocoa.Get[cocoa.Point](view, "convertPoint:fromView:", cocoa.Get[cocoa.Point](ev, "locationInWindow"), ID(0))
	return pt.X, pt.Y
}

// ---- placing and moving the shape ---------------------------------------------------------------------------

// place shows the island at g: fading in when it was hidden, gliding there when it moves or changes size, the new
// content (newContent) at once when the shape stays.
func (p *islandPanel) place(g mxGoal) {
	ordered := cocoa.Get[bool](p.panel, "isVisible")
	to := p.inWindow(g.R, g.Rad)
	if !ordered {
		p.shown = true
		p.gen++
		p.set(g, true)
		cocoa.Send(cocoa.Send(p.stage, "layer"), "removeAllAnimations")
		cocoa.Send(p.stage, "setFrameOrigin:", cocoa.Point{})
		cocoa.Send(p.panel, "orderFrontRegardless") // shows without activating Orbit
		p.fadeStage(0, 1, 0, mxAnim)
		return
	}
	if p.shown && !p.moving && to == p.shape && mxHolds(p.env, g.Mon, g.R, g.Room) {
		p.set(g, false)
		return
	}
	if !p.shown {
		p.shown = true
		p.gen++
	}
	p.run(g, mxMotionOpen, false)
}

// motion moves the visible island's shape to g with a motion of kind (an open's spring, a close's ease-out): the
// content made since (newContent) fades in as the old one fades out. Hidden, or with Reduce motion, it all happens
// at once.
func (p *islandPanel) motion(g mxGoal, kind mxMotion) {
	if !p.visible() || mxReduceMotion() {
		p.set(g, false)
		return
	}
	p.run(g, kind, false)
}

// hide fades the island out, folding it into its middle, then orders it out.
func (p *islandPanel) hide() {
	if !p.shown {
		return
	}
	p.shown = false
	p.gen++
	gen := p.gen
	p.over = false
	p.setAccept(false)
	out := func() {
		if p.gen == gen && !p.shown {
			cocoa.Send(p.panel, "orderOut:", ID(0))
		}
	}
	if mxReduceMotion() || !cocoa.Get[bool](p.panel, "isVisible") {
		out()
		return
	}
	g, r := p.goal, p.onScreen()
	g.R = iRect{r.L + r.w()*3/10, r.T + r.h()*35/100, r.L + r.w()*7/10, r.T + r.h()*35/100 + max(r.h()*3/10, 1)}
	g.Rad = min(g.Rad, float64(g.R.h())/2)
	g.Room = iRect{}
	g.Fills = nil
	p.run(g, mxMotionClose, true)
	p.fadeStage(p.opacityNow(p.stage), 0, 0, mxAnim)
	cocoa.After(int64(mxAnim*1000)+40, out)
}

// visible: the island is on screen (shown and ordered in).
func (p *islandPanel) visible() bool { return p.shown && cocoa.Get[bool](p.panel, "isVisible") }

// closing: a close runs (the island folds away; pointing at it again reopens it at once, SPEC 3.2.7).
func (p *islandPanel) closing() bool { return p.moving && p.gkind == mxMotionClose }

// movingTo: a motion runs toward r.
func (p *islandPanel) movingTo(r iRect) bool { return p.moving && p.goal.R == r }

// contains: the top-down point (x, y) is on the visible island's shape (where it goes, when it moves).
func (p *islandPanel) contains(x, y int32) bool {
	if !p.visible() {
		return false
	}
	s := p.shape
	s.X, s.Y = s.X+float64(p.env.L), s.Y+float64(p.env.T)
	return mxInShape(s, p.goal.Flush, float64(x)+0.5, float64(y)+0.5)
}

// onScreen is where the shape goes (top-down screen points).
func (p *islandPanel) onScreen() iRect { return p.shape.rect().offset(p.env.L, p.env.T) }

// inWindow is r (top-down screen points) in the window, rounded by rad.
func (p *islandPanel) inWindow(r iRect, rad float64) mxShape {
	return mxShapeOf(r.offset(-p.env.L, -p.env.T), min(rad, float64(min(r.w(), r.h()))/2))
}

// fit moves (or resizes) the window when it doesn't hold g and keep (a shape in window points that must stay where
// it is on screen), and returns how far the window's top-left moved.
func (p *islandPanel) fit(g mxGoal, keep *mxShape) (dx, dy float64) {
	shapes := []iRect{g.R}
	if g.Room.w() > 0 {
		shapes = append(shapes, g.Room)
	}
	if keep != nil {
		shapes = append(shapes, keep.rect().offset(p.env.L, p.env.T))
	}
	if mxHolds(p.env, g.Mon, shapes...) {
		return 0, 0
	}
	env := mxEnvelope(g.Mon, shapes...)
	dx, dy = float64(p.env.L-env.L), float64(p.env.T-env.T)
	p.env = env
	x, y, w, h := mxUnflip(env, g.PrimaryH)
	cocoa.Send(p.panel, "setFrame:display:", cocoa.Rect{X: x, Y: y, W: w, H: h}, false)
	p.frameFills()
	caBegin(nil)
	cocoa.Send(p.shadow, "setFrame:", cocoa.Rect{W: w, H: h})
	caCommit()
	itrace("panel.fit", env.L, env.T, env.w(), env.h())
	return dx, dy
}

// set puts the shape, its shadow, the content and the fills at g at once (no motion), and the window around it.
// fresh: the window was hidden, so it may shrink back to what g needs.
func (p *islandPanel) set(g mxGoal, fresh bool) {
	p.finish()
	if fresh {
		p.env = iRect{}
	}
	p.fit(g, nil)
	p.goal, p.gkind = g, mxMotionOpen
	to := p.inWindow(g.R, g.Rad)
	caBegin(nil)
	p.setCorners(g.Flush)
	p.shape, p.model = to, to
	p.setModel(to)
	p.setShadowOn(!g.NoShadow)
	keep := p.boxes[:0]
	for _, b := range p.boxes {
		if b.leaving {
			cocoa.Send(b.view, "removeFromSuperview")
			continue
		}
		b.placed = true
		b.place(to.W)
		cocoa.Send(b.view, "setAlphaValue:", b.shownAlpha())
		cocoa.Send(b.view, "setHidden:", b.stowed)
		keep = append(keep, b)
	}
	p.boxes = keep
	for _, f := range g.Fills {
		cocoa.Send(cocoa.Send(f.View, "layer"), "removeAllAnimations")
		cocoa.Send(f.View, "setAlphaValue:", f.Alpha)
	}
	caCommit()
	p.setTrack(to)
}

// finish ends a running motion at its end at once.
func (p *islandPanel) finish() {
	if !p.moving {
		return
	}
	p.mgen++
	p.moving = false
	p.removeAnims()
	caBegin(nil)
	p.model = p.shape
	p.setModel(p.shape)
	p.setShadowOn(!p.goal.NoShadow)
	p.dropLeaving()
	for _, b := range p.boxes {
		cocoa.Send(b.view, "setAlphaValue:", b.shownAlpha())
	}
	for _, f := range p.goal.Fills {
		cocoa.Send(f.View, "setAlphaValue:", f.Alpha)
	}
	if p.shown {
		cocoa.Send(p.stage, "setAlphaValue:", float64(1))
	}
	caCommit()
	p.traceDone(p.gkind)
}

// run starts a motion of kind from what is on screen now to g. hiding: it folds the island away (its content
// stays and needs no fade).
func (p *islandPanel) run(g mxGoal, kind mxMotion, hiding bool) {
	now := caNow()
	from, vel := p.shape, mxShape{}
	fromShoulder := p.goal.Shoulder
	if p.moving {
		from, vel = p.presented(), p.plan.Velocity(now-p.planAt)
	}
	type fade struct {
		view     ID
		from, to float64
	}
	var boxFades, fillFades []fade
	var snaps []mxFill
	for _, b := range p.boxes {
		to := b.shownAlpha()
		if b.leaving {
			to = 0
		}
		if !b.placed {
			cocoa.Send(b.view, "setAlphaValue:", float64(0))
		}
		if a := p.opacityNow(b.view); a != to {
			boxFades = append(boxFades, fade{b.view, a, to})
		}
	}
	for _, f := range g.Fills {
		switch a := p.opacityNow(f.View); {
		case a == f.Alpha:
		case f.Snap && f.Alpha > a && !hiding:
			snaps = append(snaps, f)
		default:
			fillFades = append(fillFades, fade{f.View, a, f.Alpha})
		}
	}
	stageA := p.opacityNow(p.stage)
	p.mgen++
	gen := p.mgen
	p.removeAnims()
	if dx, dy := p.fit(g, &from); dx != 0 || dy != 0 { // a bigger shape: the window grows; nothing moves on screen
		from.X, from.Y = from.X+dx, from.Y+dy
		p.model.X, p.model.Y = p.model.X+dx, p.model.Y+dy
		caBegin(nil)
		p.setModel(p.model) // a close below keeps it
		caCommit()
	}
	to := p.inWindow(g.R, g.Rad)
	pl := mxPlanFor(kind, from, to, vel, mxStyleOf(mxOpeningNow(), p.goal.Card, g.Card))
	p.goal, p.gkind, p.shape, p.plan, p.planAt, p.moving = g, kind, to, pl, now, true
	p.setTrack(to)
	if kind == mxMotionSwell { // not an open or a close (bench/analyze.py reads morph.*)
		itrace("swell.start", to.W > from.W, math.Round(from.W), math.Round(from.H), to.W, to.H)
	} else {
		itrace("morph.start", kind == mxMotionOpen, math.Round(from.W), math.Round(from.H), to.W, to.H)
	}

	deferred := kind == mxMotionClose
	outAt, outFor, inAt, inFor := pl.Fades()
	caBegin(func() {
		if p.mgen != gen {
			return
		}
		p.moving = false
		caBegin(nil)
		if deferred { // the close's hand-off: the model takes the end, and the animations that held it there go
			p.model = to
			p.setModel(to)
			p.removeGeometry()
			p.setShadowOn(!g.NoShadow)
		}
		p.dropLeaving()
		caCommit()
		p.traceDone(kind)
		if p.onSettled != nil {
			p.onSettled()
		}
	})
	if !deferred {
		p.model = to
		p.setModel(to)
	}
	shadowWas := p.shadOn
	if !deferred || !g.NoShadow { // a close into a shape without one keeps its shadow until it ends
		p.setShadowOn(!g.NoShadow)
	}
	if shadowWas && deferred && g.NoShadow {
		caFadeLayer(p.shadow, "shadowOpacity", mxShadowAlpha, 0, now+outAt, outFor)
	}
	if p.shadOn && !shadowWas { // it comes in with the new content
		caFadeLayer(p.shadow, "shadowOpacity", 0, mxShadowAlpha, now+inAt, inFor)
	}
	p.setCorners(g.Flush)
	cl := cocoa.Send(p.clip, "layer")
	ax, ay := anchor(cl)
	geo := []struct {
		key      string
		from, to float64
		c        mxCurve
	}{
		{"bounds.size.width", from.W, to.W, pl.W},
		{"position.x", from.X + ax*from.W, to.X + ax*to.W, pl.W},
		{"bounds.size.height", from.H, to.H, pl.H},
		{"position.y", from.Y + ay*from.H, to.Y + ay*to.H, pl.H},
		{"cornerRadius", from.Rad, to.Rad, pl.H},
	}
	for _, t := range geo {
		caAnimate(cl, t.key, t.from, t.to, t.c, now, deferred)
	}
	if p.shadOn || fromShoulder > 0 || g.Shoulder > 0 {
		caShadow(p.shadow, pl, float64(p.env.h()), g.Flush, now, deferred, fromShoulder, g.Shoulder)
	}
	for i := range p.boxes { // each element from where the shape on screen has it to where the new one does
		b := &p.boxes[i]
		if b.stowed && cocoa.Get[bool](b.view, "isHidden") { // out of sight: unstow's motion places it
			continue
		}
		b.place(p.model.W)
		b.placed = true
		b.move(from.W, to.W, pl.W, now, deferred)
	}
	if !hiding {
		for _, f := range boxFades {
			at, d := inAt, inFor
			if f.to == 0 {
				at, d = outAt, outFor
			}
			caFade(f.view, f.from, f.to, now+at, d)
		}
		for _, f := range fillFades {
			caFade(f.view, f.from, f.to, now, inAt+inFor)
		}
		for _, f := range snaps {
			cocoa.Send(f.View, "setAlphaValue:", f.Alpha)
		}
		if stageA < 1 {
			caFade(p.stage, stageA, 1, now+inAt, inFor)
		}
	}
	caCommit()
}

// presented is the shape on screen now (the clip's presentation layer).
func (p *islandPanel) presented() mxShape {
	l := cocoa.Send(p.clip, "layer")
	pl := cocoa.Send(l, "presentationLayer")
	if pl == 0 {
		return p.plan.At(caNow() - p.planAt)
	}
	b, pos := cocoa.Get[cocoa.Rect](pl, "bounds"), cocoa.Get[cocoa.Point](pl, "position")
	a := cocoa.Get[cocoa.Point](pl, "anchorPoint")
	return mxShape{X: pos.X - a.X*b.W, Y: pos.Y - a.Y*b.H, W: b.W, H: b.H, Rad: cocoa.Get[float64](pl, "cornerRadius")}
}

// opacityNow is a view's opacity on screen now.
func (p *islandPanel) opacityNow(view ID) float64 {
	l := cocoa.Send(view, "layer")
	if pl := cocoa.Send(l, "presentationLayer"); pl != 0 {
		l = pl
	}
	return float64(cocoa.Get[float32](l, "opacity"))
}

// anchor is layer's anchor point, as parts of its size: its position is its top-left plus that much of its size.
func anchor(layer ID) (float64, float64) {
	a := cocoa.Get[cocoa.Point](layer, "anchorPoint")
	return a.X, a.Y
}

// setModel sets the clip's and the shadow's model to s (inside a transaction without actions), and the boxes'
// elements' to their edges in it.
func (p *islandPanel) setModel(s mxShape) {
	cocoa.Send(p.clip, "setFrame:", cocoa.Rect{X: s.X, Y: s.Y, W: max(s.W, 0), H: max(s.H, 0)})
	cocoa.Send(cocoa.Send(p.clip, "layer"), "setCornerRadius:", s.Rad)
	// Fill the actual notch outline behind the clipped subviews. The same
	// path supplies the shadow and the flush top edge, including the upper
	// corners which CALayer.renderInContext can otherwise round on export.
	path := mxShadowPath(s, float64(p.env.h()), p.goal.Flush, p.goal.Shoulder)
	cocoa.Send(p.shadow, "setShadowPath:", path)
	if p.goal.Shoulder == 0 {
		path = 0
	}
	cocoa.Send(p.shadow, "setPath:", path)
	for i := range p.boxes {
		if p.boxes[i].placed {
			p.boxes[i].place(s.W)
		}
	}
}

// setShadowOn shows or hides the shadow (a goal's NoShadow).
func (p *islandPanel) setShadowOn(on bool) {
	if on != p.shadOn {
		p.shadOn = on
		a := float32(0)
		if on {
			a = mxShadowAlpha
		}
		cocoa.Send(p.shadow, "removeAnimationForKey:", cocoa.String("shadowOpacity"))
		cocoa.Send(p.shadow, "setShadowOpacity:", a)
	}
}

// setCorners rounds the clip's four corners, or (flush, the notch layout) only its bottom two: the top sits flush
// with the display's top like the notch. The clip is flipped, so its bottom is its layer's max y.
func (p *islandPanel) setCorners(flush bool) {
	cl := cocoa.Send(p.clip, "layer")
	mask := uint64(1 | 2 | 4 | 8) // kCALayerMinXMinYCorner | MaxXMinY | MinXMaxY | MaxXMaxY
	if flush {
		mask = 1 | 2
		if cocoa.Get[bool](cl, "contentsAreFlipped") {
			mask = 4 | 8
		}
	}
	cocoa.Send(cl, "setMaskedCorners:", mask)
}

// traceDone marks the end of a motion of kind in the island trace.
func (p *islandPanel) traceDone(kind mxMotion) {
	if kind == mxMotionSwell {
		itrace("swell.done")
	} else {
		itrace("morph.done", kind == mxMotionOpen)
	}
}

// removeAnims stops every animation of the shape, its shadow, the content and the fills where they are drawn
// (their models are where the next motion or set puts them).
func (p *islandPanel) removeAnims() {
	p.removeGeometry()
	for _, b := range p.boxes {
		cocoa.Send(b.view, "setAlphaValue:", p.opacityNow(b.view))
		cocoa.Send(cocoa.Send(b.view, "layer"), "removeAllAnimations")
	}
	for _, f := range p.fills {
		cocoa.Send(f, "setAlphaValue:", p.opacityNow(f))
		cocoa.Send(cocoa.Send(f, "layer"), "removeAllAnimations")
	}
	cocoa.Send(p.stage, "setAlphaValue:", p.opacityNow(p.stage))
	cocoa.Send(cocoa.Send(p.stage, "layer"), "removeAllAnimations")
}

// removeGeometry stops the shape's, the shadow's and the boxes' elements' moving (not their own animations, such
// as a pulse or the progress bar's run).
func (p *islandPanel) removeGeometry() {
	cocoa.Send(cocoa.Send(p.clip, "layer"), "removeAllAnimations")
	cocoa.Send(p.shadow, "removeAllAnimations")
	for _, b := range p.boxes {
		for _, e := range b.elems {
			l := cocoa.Send(e.view, "layer")
			cocoa.Send(l, "removeAnimationForKey:", cocoa.String("position.x"))
			cocoa.Send(l, "removeAnimationForKey:", cocoa.String("bounds.size.width"))
		}
	}
}

// dropLeaving removes the boxes that were replaced, and hides the stowed ones (faded out by now): AppKit hit-tests a
// see-through view, and a hidden one takes no click.
func (p *islandPanel) dropLeaving() {
	keep := p.boxes[:0]
	for _, b := range p.boxes {
		if b.leaving {
			cocoa.Send(b.view, "removeFromSuperview")
			continue
		}
		if b.stowed {
			cocoa.Send(b.view, "setHidden:", true)
		}
		keep = append(keep, b)
	}
	p.boxes = keep
}

// fadeStage fades the whole island from a to b, at seconds from now for d seconds.
func (p *islandPanel) fadeStage(a, b, at, d float64) {
	caBegin(nil)
	cocoa.Send(cocoa.Send(p.stage, "layer"), "removeAnimationForKey:", cocoa.String("opacity"))
	if mxReduceMotion() {
		cocoa.Send(p.stage, "setAlphaValue:", b)
	} else {
		caFade(p.stage, a, b, caNow()+at, d)
	}
	caCommit()
}

// swipeTo moves the stage dy points down (negative: up) and fades it to alpha: a swipe, never the window.
func (p *islandPanel) swipeTo(dy, alpha float64) {
	caBegin(nil)
	cocoa.Send(p.stage, "setFrameOrigin:", cocoa.Point{X: 0, Y: dy})
	cocoa.Send(p.stage, "setAlphaValue:", alpha)
	caCommit()
}

// ---- the pointer ----------------------------------------------------------------------------------------------

// setTrack puts the tracking area on shape s (enter, exit and moves: mouseEnteredAndExited | mouseMoved |
// activeAlways) and tells the island when the pointer is now on or off it (the old area sends nothing once it
// goes).
func (p *islandPanel) setTrack(s mxShape) {
	if p.track != 0 {
		cocoa.Send(p.root, "removeTrackingArea:", p.track)
		cocoa.Release(p.track)
		p.track = 0
	}
	r := cocoa.Rect{X: s.X, Y: s.Y, W: s.W, H: s.H}
	p.track = cocoa.Send(cocoa.Send(cocoa.Class("NSTrackingArea"), "alloc"), "initWithRect:options:owner:userInfo:",
		r, uint64(0x01|0x02|0x80), p.root, ID(0))
	cocoa.Send(p.root, "addTrackingArea:", p.track)
	if p.goal.Passive {
		p.setAccept(false)
	}
	if !p.shown {
		return
	}
	pt := cocoa.Get[cocoa.Point](cocoa.Class("NSEvent"), "mouseLocation")
	x, y := pt.X-float64(p.env.L), p.goal.PrimaryH-pt.Y-float64(p.env.T)
	// The cursor can already be inside when passive wings open. AppKit
	// sends no second enter in that case. Make the first click count.
	if p.over && !p.goal.Passive && cocoa.Get[uint64](cocoa.Class("NSEvent"), "pressedMouseButtons") == 0 {
		p.setAccept(mxInShape(s, p.goal.Flush, x, y))
	}
	if in := x >= s.X && x < s.X+s.W && y >= s.Y && y < s.Y+s.H; in != p.over {
		cocoa.Async(func() { // not inside the island's own refresh
			if p.track != 0 && cocoa.Get[cocoa.Rect](p.track, "rect") == r {
				p.hover(in)
			}
		})
	}
}

// hover: the pointer came onto the shape's rectangle (in) or left it. The window takes clicks while it is on it; a
// drag that leaves keeps them until its button is let go.
func (p *islandPanel) hover(in bool) {
	if in == p.over {
		return
	}
	p.over = in
	if in || cocoa.Get[uint64](cocoa.Class("NSEvent"), "pressedMouseButtons") == 0 {
		p.setAccept(in)
	}
	if p.onMouse != nil {
		kind := mxMouseExit
		if in {
			kind = mxMouseEnter
		}
		p.onMouse(kind, 0)
	}
}

// moved: the pointer moved over the shape's rectangle: the window takes clicks only inside its rounded corners.
func (p *islandPanel) moved(ev ID) {
	if cocoa.Get[uint64](cocoa.Class("NSEvent"), "pressedMouseButtons") == 0 {
		p.setAccept(p.over && p.onShape(ev))
	}
	if p.over && p.onMouse != nil {
		p.onMouse(mxMouseMoved, ev)
	}
}

// onShape: ev (a mouse event) is inside the shape's rounded corners.
func (p *islandPanel) onShape(ev ID) bool {
	pt := cocoa.Get[cocoa.Point](ev, "locationInWindow")
	o := cocoa.Get[cocoa.Rect](p.stage, "frame") // a swipe moves the stage
	return mxInShape(p.shape, p.goal.Flush, pt.X-o.X, float64(p.env.h())-pt.Y-o.Y)
}

// setAccept lets the window take mouse events (on the shape) or pass them to the app below. A passive goal's
// window never takes them.
func (p *islandPanel) setAccept(on bool) {
	on = on && !p.goal.Passive
	if on != p.accept {
		p.accept = on
		cocoa.Send(p.panel, "setIgnoresMouseEvents:", !on)
	}
}

// ---- per-frame work ---------------------------------------------------------------------------------------------

// frames runs f on every frame of the island's display (NSView.displayLink, on the main thread) with the seconds
// since the first, until it returns false or another frames starts.
func (p *islandPanel) frames(f func(t float64) bool) {
	p.stopFrames()
	link := cocoa.Send(p.root, "displayLinkWithTarget:selector:", p.target, cocoa.Sel("islandFrame:"))
	if link == 0 {
		f(math.Inf(1))
		return
	}
	p.link, p.linkFn, p.linkT0 = link, f, -1
	mode := cocoa.StringConst("Foundation", "NSRunLoopCommonModes")
	if mode == 0 {
		mode = cocoa.String("kCFRunLoopCommonModes")
	}
	cocoa.Send(link, "addToRunLoop:forMode:", cocoa.Send(cocoa.Class("NSRunLoop"), "mainRunLoop"), mode)
}

// frame is one display link frame.
func (p *islandPanel) frame(link ID) {
	if link != p.link || p.linkFn == nil {
		cocoa.Send(link, "invalidate")
		return
	}
	ts := cocoa.Get[float64](link, "targetTimestamp")
	if p.linkT0 < 0 {
		p.linkT0 = ts
	}
	if !p.linkFn(ts - p.linkT0) {
		p.stopFrames()
	}
}

// stopFrames stops the display link.
func (p *islandPanel) stopFrames() {
	if p.link != 0 {
		cocoa.Send(p.link, "invalidate")
		p.link, p.linkFn = 0, nil
	}
}

// ---- Core Animation -----------------------------------------------------------------------------------------

var (
	caNowOnce sync.Once
	caNowFn   func() float64
)

// caNow is CACurrentMediaTime: the clock animations' beginTime counts in.
func caNow() float64 {
	caNowOnce.Do(func() {
		if !cocoa.Func(&caNowFn, "QuartzCore", "CACurrentMediaTime") {
			caNowFn = nil
		}
	})
	if caNowFn == nil {
		return 0
	}
	return caNowFn()
}

// caConst is a QuartzCore string constant (its value when the symbol can't be found).
func caConst(name, value string) ID {
	if k := cocoa.StringConst("QuartzCore", name); k != 0 {
		return k
	}
	return cocoa.String(value)
}

// caBegin opens a transaction without implicit animations; done (nil = none) runs when its animations end.
func caBegin(done func()) {
	tx := cocoa.Class("CATransaction")
	cocoa.Send(tx, "begin")
	cocoa.Send(tx, "setDisableActions:", true)
	if done != nil {
		blk := cocoa.Block(func(_ objc.Block) {
			defer cocoa.Recover("island motion done")
			done()
		})
		cocoa.Send(tx, "setCompletionBlock:", ID(blk))
		blk.Release() // the transaction copied it
	}
}

// caCommit commits the transaction caBegin opened.
func caCommit() { cocoa.Send(cocoa.Class("CATransaction"), "commit") }

// caNum is an NSNumber.
func caNum(v float64) ID { return cocoa.Send(cocoa.Class("NSNumber"), "numberWithDouble:", v) }

// caAnimate animates layer's key from a to b on curve c of a motion that started at t0 (CACurrentMediaTime): a
// CASpringAnimation for an open or a swell (the curve's spring), the ease-out for a close. hold: it stays at b when it ends (the close keeps the
// model at the old shape until its completion block).
func caAnimate(layer ID, key string, a, b float64, c mxCurve, t0 float64, hold bool) {
	if math.Abs(b-a) < 0.01 && !hold { // the model is there already
		return
	}
	var anim ID
	if c.Kind == mxMotionClose {
		anim = cocoa.Send(cocoa.Class("CABasicAnimation"), "animationWithKeyPath:", cocoa.String(key))
		e := mxCloseEase
		cocoa.Send(anim, "setTimingFunction:", cocoa.Send(cocoa.Class("CAMediaTimingFunction"), "functionWithControlPoints::::",
			float32(e[0]), float32(e[1]), float32(e[2]), float32(e[3])))
		cocoa.Send(anim, "setDuration:", c.Ease)
	} else {
		anim = cocoa.Send(cocoa.Class("CASpringAnimation"), "animationWithKeyPath:", cocoa.String(key))
		k, d := mxCASpring(c.spring())
		cocoa.Send(anim, "setMass:", float64(1))
		cocoa.Send(anim, "setStiffness:", k)
		cocoa.Send(anim, "setDamping:", d)
		cocoa.Send(anim, "setInitialVelocity:", c.V0)
		cocoa.Send(anim, "setDuration:", cocoa.Get[float64](anim, "settlingDuration")) // else it is cut short
	}
	cocoa.Send(anim, "setFromValue:", caNum(a))
	cocoa.Send(anim, "setToValue:", caNum(b))
	caTiming(anim, t0+c.Delay, hold)
	cocoa.Send(layer, "addAnimation:forKey:", anim, cocoa.String(key))
}

// caTiming starts anim at begin (it shows its start value until then) and, with hold, keeps it at its end.
func caTiming(anim ID, begin float64, hold bool) {
	cocoa.Send(anim, "setBeginTime:", begin)
	cocoa.Send(anim, "setFillMode:", caConst("kCAFillModeBoth", "both"))
	if hold {
		cocoa.Send(anim, "setRemovedOnCompletion:", false)
	}
}

// caFade fades view's opacity from a to b over d seconds from begin; its model takes b now.
func caFade(view ID, a, b, begin, d float64) {
	cocoa.Send(view, "setAlphaValue:", b)
	if d <= 0 || a == b {
		return
	}
	anim := cocoa.Send(cocoa.Class("CABasicAnimation"), "animationWithKeyPath:", cocoa.String("opacity"))
	cocoa.Send(anim, "setFromValue:", caNum(a))
	cocoa.Send(anim, "setToValue:", caNum(b))
	cocoa.Send(anim, "setDuration:", d)
	caTiming(anim, begin, false)
	cocoa.Send(cocoa.Send(view, "layer"), "addAnimation:forKey:", anim, cocoa.String("opacity"))
}

// caFadeLayer animates layer's float key from a to b over d seconds from begin; its model takes b now.
func caFadeLayer(layer ID, key string, a, b, begin, d float64) {
	cocoa.Send(layer, "setValue:forKey:", caNum(b), cocoa.String(key))
	anim := cocoa.Send(cocoa.Class("CABasicAnimation"), "animationWithKeyPath:", cocoa.String(key))
	cocoa.Send(anim, "setFromValue:", caNum(a))
	cocoa.Send(anim, "setToValue:", caNum(b))
	cocoa.Send(anim, "setDuration:", d)
	caTiming(anim, begin, false)
	cocoa.Send(layer, "addAnimation:forKey:", anim, cocoa.String(key))
}

// caShadow animates the shadow's path along plan pl (a window h points tall; flush: square top corners): keyframes
// every 1/120 s from the same curves as the clip, so it follows both sides.
func caShadow(layer ID, pl mxPlan, h float64, flush bool, t0 float64, hold bool, start, end float64) {
	d := pl.Dur()
	n := max(int(math.Ceil(d*120)), 1)
	vals := make([]ID, n+1)
	for i := range vals {
		t := d * float64(i) / float64(n)
		u, _ := pl.H.at(t)
		vals[i] = mxShadowPath(pl.At(t), h, flush, start+(end-start)*u)
	}
	paths := cocoa.Array(vals...)
	for _, key := range []string{"shadowPath", "path"} {
		anim := cocoa.Send(cocoa.Class("CAKeyframeAnimation"), "animationWithKeyPath:", cocoa.String(key))
		cocoa.Send(anim, "setValues:", paths)
		cocoa.Send(anim, "setDuration:", d)
		caTiming(anim, t0, hold)
		cocoa.Send(layer, "addAnimation:forKey:", anim, cocoa.String(key))
	}
}

// mxShadowPath is shape s as a CGPath in the shadow layer's own y-up space (a window h points tall). flush: only
// its bottom corners round (the notch layout).
func mxShadowPath(s mxShape, h float64, flush bool, shoulder float64) ID {
	r := max(min(s.Rad, s.W/2, s.H/2), 0)
	x0, y0, x1, y1 := s.X, h-s.Y-max(s.H, 0), s.X+max(s.W, 0), h-s.Y // y0 is the bottom (y-up)
	var path ID
	if flush {
		pt := func(x, y float64) cocoa.Point { return cocoa.Point{X: x, Y: y} }
		path = cocoa.Send(cocoa.Class("NSBezierPath"), "bezierPath")
		// Quarter-circle returns where each side meets the screen edge.
		q := max(0, min(shoulder, y1-y0-r))
		k := q * 0.55228475
		cocoa.Send(path, "moveToPoint:", pt(x0, y1-q))
		cocoa.Send(path, "curveToPoint:controlPoint1:controlPoint2:", pt(x0-q, y1), pt(x0, y1-q+k), pt(x0-q+k, y1))
		cocoa.Send(path, "lineToPoint:", pt(x1+q, y1))
		cocoa.Send(path, "curveToPoint:controlPoint1:controlPoint2:", pt(x1, y1-q), pt(x1+q-k, y1), pt(x1, y1-q+k))
		cocoa.Send(path, "appendBezierPathWithArcFromPoint:toPoint:radius:", pt(x1, y0), pt(x0, y0), r)
		cocoa.Send(path, "appendBezierPathWithArcFromPoint:toPoint:radius:", pt(x0, y0), pt(x0, y1), r)
		cocoa.Send(path, "closePath")
	} else {
		path = cocoa.Send(cocoa.Class("NSBezierPath"), "bezierPathWithRoundedRect:xRadius:yRadius:",
			cocoa.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}, r, r)
	}
	return ID(cocoa.Get[uintptr](path, "CGPath")) // macOS 14
}

// ---- the hover area ------------------------------------------------------------------------------------------

// mxHoverArea is a window over an island's hover area (SPEC 3.1): a borderless, non-activating panel exactly the
// area's size that never takes a click (menu bar clicks go through it), with a tracking area (mouseEnteredAndExited
// | activeAlways | inVisibleRect) that reports the pointer coming and going. It stays ordered in and is moved,
// rather than made again, when the area moves. Not over full-screen Spaces (no fullScreenAuxiliary).
type mxHoverArea struct {
	panel    ID
	r        iRect // where it is (top-down screen points; zero = not shown)
	primaryH float64
	in       bool // the pointer was in it at the last event or read
	on       func(in bool)
}

var hoverOf cocoa.Ivar[*mxHoverArea]

var hoverClassOnce sync.Once

// newHoverArea makes a hover-area window (hidden) that calls on with each enter and exit, on the main thread.
func newHoverArea(title string, on func(in bool)) *mxHoverArea {
	hoverClassOnce.Do(func() {
		cocoa.Load("AppKit")
		owner := func(view ID) *mxHoverArea { return hoverOf.Get(cocoa.Send(view, "window")) }
		cocoa.Define("OrbitHoverView", "NSView", nil,
			cocoa.Method{Sel: "mouseEntered:", Fn: func(self ID, _ cocoa.SEL, ev ID) {
				defer cocoa.Recover("hover enter")
				if h := owner(self); h != nil {
					h.report(true)
				}
			}},
			cocoa.Method{Sel: "mouseExited:", Fn: func(self ID, _ cocoa.SEL, ev ID) {
				defer cocoa.Recover("hover exit")
				if h := owner(self); h != nil {
					h.report(false)
				}
			}},
		)
	})
	h := &mxHoverArea{on: on}
	defineIslandClasses() // OrbitIslandPanel: never pushed below the menu bar (it is never key: no island owns it)
	const style = 1 << 7  // NSWindowStyleMaskBorderless (0) | NSWindowStyleMaskNonactivatingPanel
	w := cocoa.Send(cocoa.Send(cocoa.Class("OrbitIslandPanel"), "alloc"), "initWithContentRect:styleMask:backing:defer:",
		cocoa.Rect{W: 10, H: 10}, uint64(style), uint64(2), false) // NSBackingStoreBuffered
	cocoa.Send(w, "setReleasedWhenClosed:", false)
	cocoa.Send(w, "setTitle:", cocoa.String(title))
	cocoa.Send(w, "setLevel:", int64(25)) // NSStatusWindowLevel, like the islands
	// canJoinAllSpaces | stationary | ignoresCycle, without fullScreenAuxiliary: no hover over a full-screen app
	cocoa.Send(w, "setCollectionBehavior:", uint64(1|1<<4|1<<6))
	cocoa.Send(w, "setHidesOnDeactivate:", false)
	cocoa.Send(w, "setOpaque:", false)
	cocoa.Send(w, "setBackgroundColor:", cocoa.Send(cocoa.Class("NSColor"), "clearColor"))
	cocoa.Send(w, "setHasShadow:", false)
	cocoa.Send(w, "setIgnoresMouseEvents:", true) // always: clicks on the menu bar under it go through
	cocoa.Send(w, "setMovable:", false)
	cocoa.Send(w, "setSharingType:", uint64(0))      // NSWindowSharingNone
	cocoa.Send(w, "setAnimationBehavior:", int64(2)) // NSWindowAnimationBehaviorNone
	view := cocoa.Send(cocoa.Send(cocoa.Class("OrbitHoverView"), "alloc"), "initWithFrame:", cocoa.Rect{W: 10, H: 10})
	cocoa.Send(view, "setAutoresizingMask:", uint64(2|16))
	cocoa.Send(w, "setContentView:", view)
	cocoa.Release(view) // the window holds it
	// mouseEnteredAndExited | activeAlways | inVisibleRect: the area follows the view, so moving the window keeps it
	track := cocoa.Send(cocoa.Send(cocoa.Class("NSTrackingArea"), "alloc"), "initWithRect:options:owner:userInfo:",
		cocoa.Rect{}, uint64(0x01|0x80|0x200), view, ID(0))
	cocoa.Send(view, "addTrackingArea:", track)
	cocoa.Release(track) // the view holds it
	h.panel = w
	hoverOf.Set(w, h)
	return h
}

// show puts the window over r (top-down screen points), ordering it in or moving it only when that changes, and
// then reads the pointer once: an enter may not come until the pointer moves.
func (h *mxHoverArea) show(r iRect, primaryH float64) {
	if r == h.r && primaryH == h.primaryH {
		return
	}
	shown := h.r != iRect{}
	h.r, h.primaryH = r, primaryH
	itrace("hover", h.panel, r.L, r.T, r.R, r.B)
	x, y, w, ht := mxUnflip(r, primaryH)
	cocoa.Send(h.panel, "setFrame:display:", cocoa.Rect{X: x, Y: y, W: w, H: ht}, false)
	if !shown {
		cocoa.Send(h.panel, "orderFrontRegardless")
	}
	if in := h.still(); in != h.in {
		cocoa.Async(func() { // not inside the island's own refresh
			if h.r == r && h.still() == in {
				h.report(in)
			}
		})
	}
}

// hide orders the window out; the pointer counts as gone (the island resets its zone).
func (h *mxHoverArea) hide() {
	if h.r == (iRect{}) {
		return
	}
	h.r, h.in = iRect{}, false
	itrace("hover", h.panel, 0, 0, 0, 0)
	cocoa.Send(h.panel, "orderOut:", ID(0))
}

// still: the pointer is in the area now (one NSEvent.mouseLocation read).
func (h *mxHoverArea) still() bool {
	if h.r == (iRect{}) {
		return false
	}
	x, y := mxMouseScreen(h.primaryH)
	return mxInZone(h.r, x, y)
}

// report passes an enter or exit on to the island (an exit after the area went is dropped).
func (h *mxHoverArea) report(in bool) {
	if h.r == (iRect{}) && in {
		return
	}
	h.in = in
	if itraceOn() {
		x, y := mxMouseScreen(h.primaryH)
		itrace("edge.in", in, h.r.L, h.r.T, h.r.R, h.r.B, x, y)
	}
	h.on(in)
}

// ---- full screen ----------------------------------------------------------------------------------------------

// mxQuietWatch runs the full-screen check (mxQuiet) for an island when the active app, the Space or the displays
// change (SPEC 3.2 "Main-thread work"), never on a timer: the presentation options are read on the main thread, the
// window list off it, and the result comes back to the main thread. Only the newest check's result counts.
type mxQuietWatch struct {
	gen     int
	mon     iRect // the display the last check was for
	checked bool
	on      func(quiet bool) // main thread
}

var (
	quietWatchOnce sync.Once
	quietWatches   []*mxQuietWatch // main thread
	quietTarget    ID
)

// newQuietWatch makes a watch that calls on with each check's result.
func newQuietWatch(on func(quiet bool)) *mxQuietWatch {
	q := &mxQuietWatch{on: on}
	quietWatchOnce.Do(func() {
		cocoa.Load("AppKit")
		cocoa.Define("OrbitQuietTarget", "NSObject", nil,
			cocoa.Method{Sel: "changed:", Fn: func(self ID, _ cocoa.SEL, note ID) {
				defer cocoa.Recover("quiet watch")
				for _, q := range quietWatches {
					q.recheck()
				}
			}},
		)
		quietTarget = cocoa.New("OrbitQuietTarget")
		ws := cocoa.Send(cocoa.Class("NSWorkspace"), "sharedWorkspace")
		center := cocoa.Send(ws, "notificationCenter")
		for _, name := range []string{"NSWorkspaceDidActivateApplicationNotification",
			"NSWorkspaceActiveSpaceDidChangeNotification"} {
			n := cocoa.StringConst("AppKit", name)
			if n == 0 {
				n = cocoa.String(name)
			}
			cocoa.Send(center, "addObserver:selector:name:object:", quietTarget, cocoa.Sel("changed:"), n, ID(0))
		}
		// the displays changing: the islands' screensChanged: refreshes them, which checks again (mon changes) or not
		n := cocoa.StringConst("AppKit", "NSApplicationDidChangeScreenParametersNotification")
		if n == 0 {
			n = cocoa.String("NSApplicationDidChangeScreenParametersNotification")
		}
		cocoa.Send(cocoa.Send(cocoa.Class("NSNotificationCenter"), "defaultCenter"), "addObserver:selector:name:object:",
			quietTarget, cocoa.Sel("changed:"), n, ID(0))
	})
	quietWatches = append(quietWatches, q)
	return q
}

// watch makes sure the island's display mon was checked (the first time, or after it moved to another display).
func (q *mxQuietWatch) watch(mon iRect) {
	if q.checked && mon == q.mon {
		return
	}
	q.mon, q.checked = mon, true
	q.check()
}

// stop ends the watch (its display went): no more checks, and a running check's result is dropped. watch starts it
// again.
func (q *mxQuietWatch) stop() {
	q.gen++
	q.checked = false
}

// recheck checks again (something changed), when the island watches a display.
func (q *mxQuietWatch) recheck() {
	if q.checked {
		q.check()
	}
}

// check reads the presentation options here (0.1 ms) and the window list on another thread.
func (q *mxQuietWatch) check() {
	q.gen++
	gen, mon, opts := q.gen, q.mon, mxPresentationOptions()
	go cocoa.Pool(func() {
		t := time.Now()
		wins, listed := mxScreenWindows()
		quiet := mxQuiet(opts, wins, listed, islandMonitor{Bounds: mon})
		itrace("quiet.check", usSince(t), len(wins))
		cocoa.Async(func() {
			if q.gen == gen {
				q.on(quiet)
			}
		})
	})
}

var (
	cgWindowListOnce sync.Once
	cgWindowList     func(option, relativeTo uint32) uintptr // CGWindowListCopyWindowInfo
)

// mxScreenWindows lists the frames (top-down points, like mxScreens) of other apps' on-screen windows at the normal
// window level (layer 0) — what mxQuiet looks for a full-screen window in. false: the list can't be read.
func mxScreenWindows() ([]iRect, bool) {
	cgWindowListOnce.Do(func() {
		if !cocoa.Func(&cgWindowList, "CoreGraphics", "CGWindowListCopyWindowInfo") {
			cgWindowList = nil
		}
	})
	if cgWindowList == nil {
		return nil, false
	}
	// kCGWindowListOptionOnScreenOnly | kCGWindowListExcludeDesktopElements, kCGNullWindowID
	arr := ID(cgWindowList(1|1<<4, 0))
	if arr == 0 {
		return nil, false
	}
	defer cocoa.Release(arr) // a Copy function's result
	key := func(name string) ID {
		if k := cocoa.StringConst("CoreGraphics", name); k != 0 {
			return k
		}
		return cocoa.String(name) // the constants' values are their names
	}
	layerK, pidK, boundsK := key("kCGWindowLayer"), key("kCGWindowOwnerPID"), key("kCGWindowBounds")
	num := func(d, k ID) (float64, bool) {
		n := cocoa.Send(d, "objectForKey:", k)
		return cocoa.Get[float64](n, "doubleValue"), n != 0
	}
	me := float64(os.Getpid())
	var out []iRect
	for _, d := range cocoa.Items(arr) {
		layer, ok := num(d, layerK)
		if !ok || layer != 0 {
			continue
		}
		if pid, _ := num(d, pidK); pid == me {
			continue
		}
		b := cocoa.Send(d, "objectForKey:", boundsK)
		x, ok1 := num(b, cocoa.String("X"))
		y, ok2 := num(b, cocoa.String("Y"))
		w, ok3 := num(b, cocoa.String("Width"))
		h, ok4 := num(b, cocoa.String("Height"))
		if !ok1 || !ok2 || !ok3 || !ok4 {
			continue
		}
		r := func(v float64) int32 { return int32(math.Round(v)) }
		out = append(out, iRect{r(x), r(y), r(x + w), r(y + h)})
	}
	return out, true
}

// mxPresentationOptions is NSApp.currentSystemPresentationOptions: the active app's (full screen, hidden menu bar…).
func mxPresentationOptions() uint64 {
	return cocoa.Get[uint64](cocoa.App(), "currentSystemPresentationOptions")
}

// mxAnimate runs set on win's animator proxy inside an NSAnimationContext group (or on win itself when still).
func mxAnimate(still bool, set func(target ID), win ID) {
	if still {
		set(win)
		return
	}
	ac := cocoa.Class("NSAnimationContext")
	cocoa.Send(ac, "beginGrouping")
	cocoa.Send(cocoa.Send(ac, "currentContext"), "setDuration:", float64(mxAnim))
	set(cocoa.Send(win, "animator"))
	cocoa.Send(ac, "endGrouping")
}

// mxPulse makes view (layer-backed) breathe softly — its opacity down to mxPulseAlpha and back — until it goes
// (a CABasicAnimation on its layer); nothing with Reduce motion.
func mxPulse(view ID) {
	cls := cocoa.Class("CABasicAnimation")
	l := cocoa.Send(view, "layer")
	if cls == 0 || l == 0 || mxReduceMotion() {
		return
	}
	a := cocoa.Send(cls, "animationWithKeyPath:", cocoa.String("opacity"))
	n := cocoa.Class("NSNumber")
	cocoa.Send(a, "setFromValue:", cocoa.Send(n, "numberWithDouble:", float64(1)))
	cocoa.Send(a, "setToValue:", cocoa.Send(n, "numberWithDouble:", float64(mxPulseAlpha)))
	cocoa.Send(a, "setDuration:", float64(mxPulsePeriod))
	cocoa.Send(a, "setAutoreverses:", true)
	cocoa.Send(a, "setRepeatDuration:", float64(24*3600)) // a double, unlike repeatCount (a float)
	name := cocoa.StringConst("QuartzCore", "kCAMediaTimingFunctionEaseInEaseOut")
	if name == 0 {
		name = cocoa.String("easeInEaseOut")
	}
	cocoa.Send(a, "setTimingFunction:", cocoa.Send(cocoa.Class("CAMediaTimingFunction"), "functionWithName:", name))
	cocoa.Send(l, "addAnimation:forKey:", a, cocoa.String("orbitPulse"))
}

// mxReduceMotion is System Settings → Accessibility → Display → Reduce motion.
func mxReduceMotion() bool {
	ws := cocoa.Send(cocoa.Class("NSWorkspace"), "sharedWorkspace")
	return cocoa.Get[bool](ws, "respondsToSelector:", cocoa.Sel("accessibilityDisplayShouldReduceMotion")) &&
		cocoa.Get[bool](ws, "accessibilityDisplayShouldReduceMotion")
}

// mxScreens lists the displays as islandMonitors (top-down points, DPI 96 so 1 px = 1 point; the primary display
// — the one with the menu bar — first) and the primary display's height.
func mxScreens() ([]islandMonitor, float64) {
	screens := cocoa.Items(cocoa.Send(cocoa.Class("NSScreen"), "screens"))
	if len(screens) == 0 {
		return nil, 0
	}
	primaryH := cocoa.Get[cocoa.Rect](screens[0], "frame").H
	names := make([]string, len(screens))
	ids := make([]uint64, len(screens))
	key := cocoa.String("NSScreenNumber")
	for i, s := range screens {
		ids[i] = cocoa.Get[uint64](cocoa.Send(cocoa.Send(s, "deviceDescription"), "objectForKey:", key), "unsignedLongLongValue")
		if cocoa.Get[bool](s, "respondsToSelector:", cocoa.Sel("localizedName")) { // macOS 10.15
			names[i] = cocoa.GoString(cocoa.Send(s, "localizedName"))
		}
	}
	names = mxScreenNames(names, ids)
	mons := make([]islandMonitor, len(screens))
	for i, s := range screens {
		f, v := cocoa.Get[cocoa.Rect](s, "frame"), cocoa.Get[cocoa.Rect](s, "visibleFrame")
		mons[i] = islandMonitor{Name: names[i], Bounds: mxFlip(f.X, f.Y, f.W, f.H, primaryH),
			Work: mxFlip(v.X, v.Y, v.W, v.H, primaryH), DPI: 96, Primary: i == 0}
		// the notch: the menu bar's parts beside it and the safe area's top inset (macOS 12)
		if in := cocoa.Get[struct{ T, L, B, R float64 }](s, "safeAreaInsets"); in.T > 0 {
			l, r := cocoa.Get[cocoa.Rect](s, "auxiliaryTopLeftArea"), cocoa.Get[cocoa.Rect](s, "auxiliaryTopRightArea")
			mons[i].Notch = mxNotchAt(mons[i].Bounds, l.W, r.W, in.T)
		}
	}
	return mons, primaryH
}

// ---- views ------------------------------------------------------------------------------------------------

// mxFr is a frame in a flipped parent (top-down).
func mxFr(x, y, w, h int32) cocoa.Rect {
	return cocoa.Rect{X: float64(x), Y: float64(y), W: float64(w), H: float64(h)}
}

func mxAdd(parent, v ID, frame cocoa.Rect) ID {
	cocoa.Send(v, "setFrame:", frame)
	cocoa.Send(parent, "addSubview:", v)
	cocoa.Release(v) // the parent holds it
	return v
}

// mxBox is a flipped container in parent (a pill); mask is its autoresizing mask.
func mxBox(parent ID, frame cocoa.Rect, mask uint64) ID {
	v := cocoa.Send(cocoa.Send(cocoa.Class("OrbitIslandBox"), "alloc"), "initWithFrame:", frame)
	cocoa.Send(v, "setAutoresizingMask:", mask)
	return mxAdd(parent, v, frame)
}

// mxColor is an autoreleased sRGB NSColor from 0xRRGGBB and alpha.
func mxColor(c uint32, a float64) ID {
	return cocoa.Send(cocoa.Class("NSColor"), "colorWithSRGBRed:green:blue:alpha:",
		float64(c>>16&0xFF)/255, float64(c>>8&0xFF)/255, float64(c&0xFF)/255, a)
}

// mxSystemColor is a named system colour (labelColor, secondaryLabelColor, systemRedColor …), else fallback.
func mxSystemColor(name string, fallback ID) ID {
	cls := cocoa.Class("NSColor")
	if cocoa.Get[bool](cls, "respondsToSelector:", cocoa.Sel(name)) {
		return cocoa.Send(cls, name)
	}
	return fallback
}

// mxChip is a plain layer-backed view filled with color (0xRRGGBB, alpha a) and rounded by rad.
func mxChip(parent ID, frame cocoa.Rect, c uint32, a, rad float64) ID {
	v := cocoa.Send(cocoa.Send(cocoa.Class("NSView"), "alloc"), "initWithFrame:", frame)
	cocoa.Send(v, "setWantsLayer:", true)
	l := cocoa.Send(v, "layer")
	cocoa.Send(l, "setBackgroundColor:", cocoa.Get[uintptr](mxColor(c, a), "CGColor"))
	cocoa.Send(l, "setCornerRadius:", rad)
	return mxAdd(parent, v, frame)
}

// mxBarFill is the progress bar's fill over track (in parent): a layer-hosting view whose own layer holds the fill,
// a CALayer anchored at its left edge (anchorPoint (0, 0.5)), so its width grows to the right and its ends stay
// round. It starts as the round dot; caBar moves it.
func mxBarFill(parent ID, track cocoa.Rect, c uint32, a float64) ID {
	host := cocoa.Send(cocoa.Send(cocoa.Class("NSView"), "alloc"), "initWithFrame:", track)
	caBegin(nil)
	cocoa.Send(host, "setLayer:", cocoa.Send(cocoa.Class("CALayer"), "layer")) // the layer first: layer-hosting
	cocoa.Send(host, "setWantsLayer:", true)
	fill := cocoa.Send(cocoa.Class("CALayer"), "layer")
	cocoa.Send(fill, "setAnchorPoint:", cocoa.Point{X: 0, Y: 0.5})
	cocoa.Send(fill, "setBounds:", cocoa.Rect{W: track.H, H: track.H})
	cocoa.Send(fill, "setPosition:", cocoa.Point{X: 0, Y: track.H / 2})
	cocoa.Send(fill, "setBackgroundColor:", cocoa.Get[uintptr](mxColor(c, a), "CGColor"))
	cocoa.Send(fill, "setCornerRadius:", track.H/2)
	cocoa.Send(cocoa.Send(host, "layer"), "addSublayer:", fill)
	caCommit()
	mxAdd(parent, host, track)
	return fill
}

// mxBarShown is the bar fill's width on screen now.
func mxBarShown(fill ID) float64 {
	l := fill
	if pl := cocoa.Send(fill, "presentationLayer"); pl != 0 {
		l = pl
	}
	return cocoa.Get[cocoa.Rect](l, "bounds").W
}

// caBar runs the bar fill along run on a track w points long and h tall: one linear animation of its width (the
// width, not a scale, which would stretch the round ends). The model takes the last key at once, so the fill stays
// there when the animation ends; one key just moves it there.
func caBar(fill, thumb ID, run mxBar, w, h float64) {
	last := run.Keys[len(run.Keys)-1]
	caBegin(nil)
	defer caCommit()
	move := func(layer ID, key string, offset float64) {
		cocoa.Send(layer, "removeAnimationForKey:", cocoa.String(key))
		d := last.T.Seconds()
		if len(run.Keys) < 2 || d <= 0 {
			return
		}
		vals, times := make([]ID, len(run.Keys)), make([]ID, len(run.Keys))
		for i, k := range run.Keys {
			vals[i], times[i] = caNum(mxBarWidth(k.F, w, h)+offset), caNum(k.T.Seconds()/d)
		}
		anim := cocoa.Send(cocoa.Class("CAKeyframeAnimation"), "animationWithKeyPath:", cocoa.String(key))
		cocoa.Send(anim, "setValues:", cocoa.Array(vals...))
		cocoa.Send(anim, "setKeyTimes:", cocoa.Array(times...))
		cocoa.Send(anim, "setDuration:", d)
		cocoa.Send(layer, "addAnimation:forKey:", anim, cocoa.String(key))
	}
	width := mxBarWidth(last.F, w, h)
	cocoa.Send(fill, "setBounds:", cocoa.Rect{W: width, H: h})
	move(fill, "bounds.size.width", 0)
	if thumb != 0 {
		cocoa.Send(thumb, "setPosition:", cocoa.Point{X: width - h/2, Y: h / 2})
		move(thumb, "position.x", -h/2)
	}
}

// mxAccent is the system accent colour as 0xRRGGBB (the default blue before macOS 10.14).
func mxAccent(dark bool) uint32 {
	fallback := uint32(0x007AFF)
	if dark {
		fallback = 0x0A84FF
	}
	cls := cocoa.Class("NSColor")
	if !cocoa.Get[bool](cls, "respondsToSelector:", cocoa.Sel("controlAccentColor")) {
		return fallback
	}
	c := cocoa.Send(cocoa.Send(cls, "controlAccentColor"), "colorUsingColorSpace:", cocoa.Send(cocoa.Class("NSColorSpace"), "sRGBColorSpace"))
	if c == 0 {
		return fallback
	}
	ch := func(sel string) uint32 { return uint32(math.Round(min(max(cocoa.Get[float64](c, sel), 0), 1) * 255)) }
	return ch("redComponent")<<16 | ch("greenComponent")<<8 | ch("blueComponent")
}

// mxLabel is a one-line label (truncated with …) in the system font.
func mxLabel(parent ID, frame cocoa.Rect, text string, size, weight float64, color ID, mono bool, align int64) ID {
	v := cocoa.Send(cocoa.Class("NSTextField"), "labelWithString:", cocoa.String(text))
	cocoa.Retain(v) // addView releases
	font := cocoa.Send(cocoa.Class("NSFont"), "systemFontOfSize:weight:", size, weight)
	if mono {
		font = cocoa.Send(cocoa.Class("NSFont"), "monospacedDigitSystemFontOfSize:weight:", size, weight)
	}
	cocoa.Send(v, "setFont:", font)
	cocoa.Send(v, "setTextColor:", color)
	cocoa.Send(v, "setLineBreakMode:", uint64(4)) // NSLineBreakByTruncatingTail
	cocoa.Send(v, "setMaximumNumberOfLines:", int64(1))
	// Our existing labels use 0 left, 1 right, 2 centre. NSTextAlignment
	// swaps right and centre on Apple Silicon (TARGET_ABI_USES_IOS_VALUES).
	if runtime.GOARCH == "arm64" && (align == 1 || align == 2) {
		align = 3 - align
	}
	cocoa.Send(v, "setAlignment:", align)
	cocoa.Send(v, "setAutoresizingMask:", uint64(0))
	return mxAdd(parent, v, frame)
}

// mxSymbol is an SF Symbol at size points (nil on macOS 10 or when the symbol doesn't exist there).
func mxSymbol(name, desc string, size, weight float64) ID {
	cls := cocoa.Class("NSImage")
	if name == "" || !cocoa.Get[bool](cls, "respondsToSelector:", cocoa.Sel("imageWithSystemSymbolName:accessibilityDescription:")) {
		return 0
	}
	img := cocoa.Send(cls, "imageWithSystemSymbolName:accessibilityDescription:", cocoa.String(name), cocoa.String(desc))
	if img == 0 {
		return 0
	}
	if cfgCls := cocoa.Class("NSImageSymbolConfiguration"); cfgCls != 0 {
		cfg := cocoa.Send(cfgCls, "configurationWithPointSize:weight:", size, weight)
		if c := cocoa.Send(img, "imageWithSymbolConfiguration:", cfg); c != 0 {
			img = c
		}
	}
	return img
}

// Font weights (NSFontWeight*).
const (
	mxRegular  = 0.0
	mxMedium   = 0.23
	mxSemibold = 0.3
)

// mxAttr is an attributed-string key constant (its value when the symbol can't be found: a nil key would throw).
func mxAttr(name, value string) ID {
	if k := cocoa.StringConst("AppKit", name); k != 0 {
		return k
	}
	return cocoa.String(value)
}

// mxButtonWidth is how wide b is at height h: round for an icon, a capsule that fits its title otherwise.
func mxButtonWidth(b mxBtn, h int32) int32 {
	switch {
	case b.Style == mxClose:
		return h * 2 / 3
	case b.Title == "":
		return h
	}
	font := cocoa.Send(cocoa.Class("NSFont"), "systemFontOfSize:weight:", float64(12), mxMedium)
	attrs := cocoa.Send(cocoa.Class("NSDictionary"), "dictionaryWithObject:forKey:", font,
		mxAttr("NSFontAttributeName", "NSFont"))
	tw := cocoa.Get[cocoa.Size](cocoa.String(b.Title), "sizeWithAttributes:", attrs).W
	w := int32(tw) + 28
	if b.Symbol != "" {
		w += 18
	}
	return w
}

// mxTextWidth is how wide text is in the system font at size and weight (points, rounded up).
func mxTextWidth(text string, size, weight float64) int32 {
	font := cocoa.Send(cocoa.Class("NSFont"), "systemFontOfSize:weight:", size, weight)
	attrs := cocoa.Send(cocoa.Class("NSDictionary"), "dictionaryWithObject:forKey:", font,
		mxAttr("NSFontAttributeName", "NSFont"))
	return int32(math.Ceil(cocoa.Get[cocoa.Size](cocoa.String(text), "sizeWithAttributes:", attrs).W))
}

// Notification actions use the card accent for the primary button. Light
// artwork can produce an accent too bright for white button text.
func (p *islandPanel) mxPrefChip(parent ID, frame cocoa.Rect, b mxBtn, tag int, dark bool, accent uint32) ID {
	bg, alpha := uint32(0xFFFFFF), 0.14
	if !dark {
		bg, alpha = 0x000000, 0.07
	}
	tint := mxSystemColor("labelColor", cocoa.RGB(0, 0, 0))
	if b.Style == mxOn {
		bg, alpha, tint = accent, 1, cocoa.RGB(255, 255, 255)
		if contrastRatio(0xffffff, accent) < 4.5 {
			tint = cocoa.RGB(0, 0, 0)
		}
	}
	mxChip(parent, frame, bg, alpha, frame.H/2)
	font := cocoa.Send(cocoa.Class("NSFont"), "systemFontOfSize:weight:", float64(11), mxMedium)
	btn := cocoa.Retain(cocoa.Send(cocoa.Class("OrbitIslandButton"), "buttonWithTitle:target:action:", cocoa.String(b.Title), p.target, cocoa.Sel("press:")))
	cocoa.Send(btn, "setBordered:", false)
	cocoa.Send(btn, "setTag:", int64(tag))
	attrs := cocoa.Send(cocoa.Class("NSDictionary"), "dictionaryWithObjects:forKeys:", cocoa.Array(tint, font),
		cocoa.Array(mxAttr("NSForegroundColorAttributeName", "NSColor"), mxAttr("NSFontAttributeName", "NSFont")))
	at := cocoa.Send(cocoa.Send(cocoa.Class("NSAttributedString"), "alloc"), "initWithString:attributes:", cocoa.String(b.Title), attrs)
	cocoa.Send(btn, "setAttributedTitle:", at)
	cocoa.Release(at)
	tip := b.Tip
	if b.Style == mxOn {
		tip += " (selected)"
		if cocoa.Get[bool](btn, "respondsToSelector:", cocoa.Sel("setAccessibilityValue:")) {
			cocoa.Send(btn, "setAccessibilityValue:", cocoa.String("selected"))
		}
	}
	cocoa.Send(btn, "setToolTip:", cocoa.String(tip))
	return mxAdd(parent, btn, frame)
}

// mxButton puts button b (tag: what onPress gets) at frame on a chip of its style.
func (p *islandPanel) mxButton(parent ID, frame cocoa.Rect, b mxBtn, tag int, dark bool) ID {
	h := frame.H
	var bg uint32
	var alpha float64
	tint := mxSystemColor("labelColor", cocoa.RGB(0, 0, 0))
	switch b.Style {
	case mxGreen:
		bg, alpha, tint = 0x15763E, 1, cocoa.RGB(255, 255, 255)
		if !dark {
			bg = 0x28C840
		}
	case mxRed:
		bg, alpha, tint = 0xBD3439, 1, cocoa.RGB(255, 255, 255)
		if !dark {
			bg = 0xFF3B30
		}
	case mxBig:
		bg, alpha, tint = 0xFFFFFF, 0.92, cocoa.RGB(0x18, 0x18, 0x1B)
		if !dark {
			bg, tint = 0x18181B, cocoa.RGB(255, 255, 255)
		}
	case mxOn:
		bg, alpha = 0xFFFFFF, 0.9
		tint = cocoa.RGB(0x18, 0x18, 0x1B)
		if !dark {
			bg, tint = 0x18181B, cocoa.RGB(255, 255, 255)
		}
	case mxClose:
		bg, alpha = 0x808080, 0.18
	default:
		bg, alpha = 0xFFFFFF, 0.14
		if !dark {
			bg, alpha = 0x000000, 0.07
		}
	}
	mxChip(parent, frame, bg, alpha, h/2)
	size := h * 0.42
	if b.Style == mxClose {
		size = h * 0.45
	}
	img := mxSymbol(b.Symbol, b.Tip, size, mxSemibold)
	if img == 0 && strings.HasPrefix(b.Act, "sc:") { // a shortcut's symbol may be newer than this macOS
		img = mxSymbol(islandSymbolDefault, b.Tip, size, mxSemibold)
	}
	var btn ID
	if b.Title != "" {
		btn = cocoa.Send(cocoa.Class("OrbitIslandButton"), "buttonWithTitle:target:action:", cocoa.String(b.Title), p.target, cocoa.Sel("press:"))
		cocoa.Send(btn, "setFont:", cocoa.Send(cocoa.Class("NSFont"), "systemFontOfSize:weight:", float64(12), mxMedium))
		if img != 0 {
			cocoa.Send(btn, "setImage:", img)
			cocoa.Send(btn, "setImagePosition:", uint64(2)) // NSImageLeft
			cocoa.Send(btn, "setImageHugsTitle:", true)
		}
		// the title in the tint colour (contentTintColor only tints templates on some versions)
		attrs := cocoa.Send(cocoa.Class("NSDictionary"), "dictionaryWithObjects:forKeys:",
			cocoa.Array(tint, cocoa.Send(cocoa.Class("NSFont"), "systemFontOfSize:weight:", float64(12), mxMedium)),
			cocoa.Array(mxAttr("NSForegroundColorAttributeName", "NSColor"), mxAttr("NSFontAttributeName", "NSFont")))
		at := cocoa.Send(cocoa.Send(cocoa.Class("NSAttributedString"), "alloc"), "initWithString:attributes:", cocoa.String(b.Title), attrs)
		cocoa.Send(btn, "setAttributedTitle:", at)
		cocoa.Release(at)
	} else {
		if img == 0 { // no SF Symbols: a text glyph
			btn = cocoa.Send(cocoa.Class("OrbitIslandButton"), "buttonWithTitle:target:action:", cocoa.String(mxGlyph(b.Act)), p.target, cocoa.Sel("press:"))
		} else {
			btn = cocoa.Send(cocoa.Class("OrbitIslandButton"), "buttonWithImage:target:action:", img, p.target, cocoa.Sel("press:"))
			cocoa.Send(btn, "setImagePosition:", uint64(1)) // NSImageOnly
		}
	}
	cocoa.Retain(btn) // addView releases
	cocoa.Send(btn, "setBordered:", false)
	cocoa.Send(btn, "setTag:", int64(tag))
	if cocoa.Get[bool](btn, "respondsToSelector:", cocoa.Sel("setContentTintColor:")) { // macOS 10.14
		cocoa.Send(btn, "setContentTintColor:", tint)
	}
	if b.Tip != "" {
		cocoa.Send(btn, "setToolTip:", cocoa.String(b.Tip))
		cocoa.Send(btn, "setAccessibilityLabel:", cocoa.String(b.Tip))
	}
	if p.key && b.Style == mxGreen {
		cocoa.Send(btn, "setKeyEquivalent:", cocoa.String("\r")) // Return presses it while the island is key
	}
	return mxAdd(parent, btn, frame)
}

// mxLink is a borderless text button (the dial pill's "Call from <phone> ▾").
func (p *islandPanel) mxLink(parent ID, frame cocoa.Rect, text, tip string, tag int) ID {
	btn := cocoa.Retain(cocoa.Send(cocoa.Class("OrbitIslandButton"), "buttonWithTitle:target:action:", cocoa.String(text), p.target, cocoa.Sel("press:")))
	cocoa.Send(btn, "setBordered:", false)
	cocoa.Send(btn, "setTag:", int64(tag))
	cocoa.Send(btn, "setAlignment:", int64(0))
	attrs := cocoa.Send(cocoa.Class("NSDictionary"), "dictionaryWithObjects:forKeys:",
		cocoa.Array(mxSystemColor("secondaryLabelColor", cocoa.RGB(0x71, 0x71, 0x7A)), cocoa.Send(cocoa.Class("NSFont"), "systemFontOfSize:", float64(11))),
		cocoa.Array(mxAttr("NSForegroundColorAttributeName", "NSColor"), mxAttr("NSFontAttributeName", "NSFont")))
	at := cocoa.Send(cocoa.Send(cocoa.Class("NSAttributedString"), "alloc"), "initWithString:attributes:", cocoa.String(text), attrs)
	cocoa.Send(btn, "setAttributedTitle:", at)
	cocoa.Release(at)
	cocoa.Send(btn, "setToolTip:", cocoa.String(tip))
	cocoa.Send(btn, "setAccessibilityLabel:", cocoa.String(tip))
	return mxAdd(parent, btn, frame)
}

// mxGlyph is a button's text when SF Symbols are missing.
func mxGlyph(act string) string {
	switch act {
	case "previous":
		return "⏮"
	case "next":
		return "⏭"
	case "play_pause":
		return "⏯"
	case "close", "dial_cancel":
		return "×"
	case "settings":
		return "⚙"
	case "sc_more":
		return "⋯"
	}
	if strings.HasPrefix(act, "sc:") {
		return "⚡"
	}
	return "✆"
}

// mxSpinner is a small spinning progress indicator centred in frame (a shortcut running).
func mxSpinner(parent ID, frame cocoa.Rect) ID {
	const s = 16
	f := cocoa.Rect{X: math.Round(frame.X + (frame.W-s)/2), Y: math.Round(frame.Y + (frame.H-s)/2), W: s, H: s}
	v := cocoa.Send(cocoa.Send(cocoa.Class("NSProgressIndicator"), "alloc"), "initWithFrame:", f)
	cocoa.Send(v, "setStyle:", uint64(1))       // NSProgressIndicatorStyleSpinning
	cocoa.Send(v, "setControlSize:", uint64(1)) // NSControlSizeSmall
	cocoa.Send(v, "setIndeterminate:", true)
	cocoa.Send(v, "setDisplayedWhenStopped:", false)
	mxAdd(parent, v, f)
	cocoa.Send(v, "startAnimation:", ID(0))
	return v
}

// mxHit is the invisible view that takes the body's clicks and drags (under the buttons, over everything else).
func mxHit(parent ID, frame cocoa.Rect) ID {
	v := cocoa.Send(cocoa.Send(cocoa.Class("OrbitIslandHit"), "alloc"), "initWithFrame:", frame)
	return mxAdd(parent, v, frame)
}

// mxImageView shows img in frame with rounded corners (rad).
func mxImageView(parent ID, frame cocoa.Rect, img ID, rad float64) ID {
	v := cocoa.Send(cocoa.Send(cocoa.Class("NSImageView"), "alloc"), "initWithFrame:", frame)
	cocoa.Send(v, "setImage:", img)
	cocoa.Send(v, "setImageScaling:", uint64(3)) // NSImageScaleProportionallyUpOrDown
	cocoa.Send(v, "setWantsLayer:", true)
	l := cocoa.Send(v, "layer")
	cocoa.Send(l, "setCornerRadius:", rad)
	cocoa.Send(l, "setMasksToBounds:", true)
	return mxAdd(parent, v, frame)
}

// mxSymbolView shows SF Symbol name (size points) centred in frame, tinted; a text glyph without SF Symbols.
func mxSymbolView(parent ID, frame cocoa.Rect, name, glyph string, size float64, tint ID) ID {
	img := mxSymbol(name, "", size, mxSemibold)
	if img == 0 {
		return mxLabel(parent, frame, glyph, size, mxSemibold, tint, false, 2)
	}
	v := cocoa.Send(cocoa.Send(cocoa.Class("NSImageView"), "alloc"), "initWithFrame:", frame)
	cocoa.Send(v, "setImage:", img)
	cocoa.Send(v, "setImageScaling:", uint64(0)) // NSImageScaleProportionallyDown: centred at its size
	if cocoa.Get[bool](v, "respondsToSelector:", cocoa.Sel("setContentTintColor:")) {
		cocoa.Send(v, "setContentTintColor:", tint)
	}
	return mxAdd(parent, v, frame)
}

// mxMouseScreen is the mouse position, top-down against the primary display.
func mxMouseScreen(primaryH float64) (int32, int32) {
	pt := cocoa.Get[cocoa.Point](cocoa.Class("NSEvent"), "mouseLocation")
	return int32(pt.X + 0.5), int32(primaryH - pt.Y + 0.5)
}
