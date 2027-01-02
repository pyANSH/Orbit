// SPDX-License-Identifier: GPL-3.0-or-later

// Package core is the contract of the Windows glass shell: the settings, the data it shows, the scene tree the
// layouts build, and the pure logic around it (springs, tree diff, key takeover, budgets). The taskbar guard, the
// keyboard hook and the shell's hotkey are here too, because they must work when nothing is drawn.
package core

import (
	"errors"
	"slices"
	"time"
)

// ErrUnsupported is returned where there is no glass shell: it needs Windows.
var ErrUnsupported = errors.New("the glass shell needs Windows")

// ErrTaskbar is what Host.Act returns for something only Windows' own taskbar can do. The renderer shows that taskbar then
// (peekTaskbar).
var ErrTaskbar = errors.New("this needs Windows' own taskbar")

// Style is one of the shell's looks. The names people see: Off, A Float, B Bar and island, C Rail and sidecar,
// D Nothing then the hub.
type Style string

const (
	Off   Style = "off"
	Float Style = "float"
	Bar   Style = "bar"
	Rail  Style = "rail"
	Hub   Style = "hub"
)

// Styles lists every style: Off, then the ones that show something, the default first.
func Styles() []Style { return []Style{Off, Float, Bar, Rail, Hub} }

// ValidStyle says whether s names a style.
func ValidStyle(s string) bool {
	for _, x := range Styles() {
		if string(x) == s {
			return true
		}
	}
	return false
}

// Rest is what a style shows while nobody uses it. No style takes room from the windows, whatever it is. Style D has only
// its bead, and shows that with all of them but RestNone.
type Rest string

const (
	RestNotch  Rest = "notch"  // only the notch, until the pointer or a key brings the style in; "" is this too
	RestSmall  Rest = "small"  // the style in a small form over the windows, until the pointer on it or a key makes it grow
	RestAlways Rest = "always" // the whole style, over the windows
	RestNone   Rest = "none"   // nothing: the screen's edge or a key brings it in
	// RestClear is the whole style while no window is where it stands, else the notch: it gives way at once and comes back when its place was
	// free for a moment. The dashboard recommends it, and a PC where nobody chose has it (config.GlassShell).
	RestClear Rest = "clear"
)

// Rests lists them, first the one that "" is.
func Rests() []Rest { return []Rest{RestNotch, RestSmall, RestAlways, RestNone, RestClear} }

// ValidRest says whether s names one.
func ValidRest(s string) bool { return slices.Contains(Rests(), Rest(s)) }

// Form is how much of a style shows.
type Form uint8

const (
	FormFull  Form = iota // all of it
	FormSmall             // its small form
	FormNotch             // only the notch, or style D's bead
	FormNone              // nothing
)

// Form decides how much of a style shows now. in: someone brought it in (UI.In); covered: a window is where it stands
// (State.Covered).
func (r Rest) Form(in, covered bool) Form {
	switch {
	case in || r == RestAlways || r == RestClear && !covered:
		return FormFull
	case r == RestSmall:
		return FormSmall
	case r == RestNone:
		return FormNone
	}
	return FormNotch
}

// Settings is what the user chose. Dir is where the taskbar's restore marker and what this PC can draw (Look) are kept.
type Settings struct {
	Style       Style
	Rest        Rest
	HideTaskbar bool
	Light       bool // no blur and no sheen under the pointer: a tint, for a slow PC
	TakeKeys    bool // a lone Win, Win+A, Win+N, Win+Tab and Win+1 to 0 are the shell's; in style D also Alt+Tab
	Dir         string
	Guard       string // cmd/orbit-guard's exe, for a package that Windows can remove while it runs (guard.go); "" none
}

// ---- what the shell shows ------------------------------------------------------------------------------

// State is one snapshot of the PC and Orbithread. The slices and images are never changed after it is handed out.
type State struct {
	Now      time.Time
	Apps     []App // dock order: pinned first, then the others that run
	Windows  []Window
	Active   uintptr
	Media    *Media
	Devices  []Device
	Notices  []Notice // newest first
	Switches []Switch
	Bright   Level
	Volume   Level
	Net      Net
	Battery  *Battery // nil: no battery
	Cards    []Card   // the island's cards, newest first
	Recent   []Recent
	Results  []Result // answers to UI.Query; the renderer fills it from Host.Search

	// The lists of the pages (UI.Page) and of the panel PanelTray, each only filled while its page or panel is open.
	Wifi      WifiList
	Bluetooth []BTDevice
	Outputs   []Output
	Tray      []TrayItem
	TrayWhy   string // why some or all of them are missing

	BluetoothTold, OutputsTold Told // how it stands with those two lists

	Quiet        bool // notifications only collect, none pops up
	Private      bool // others may see the screen: no notification is shown, whoever sent it
	FullScreen   bool
	Covered      bool // a window is where the style stands (Frame.Place), or was until a moment ago; the renderer looks, for RestClear only
	ReduceMotion bool
}

type App struct {
	ID      string
	Name    string
	Icon    *Image
	Pinned  bool
	Running bool
	Active  bool
	Badge   int
	Windows int
	Flash   bool // a window of it asks for attention
}

// DockApps is what the dock shows, in its order: the pinned apps, then the others that run. The numbers of Win+1 to 0, the
// layouts and the renderer all count in it; the launcher shows the rest too.
func DockApps(st State) []App {
	pinned := 0 // so many come first; from there on all have to run
	for pinned < len(st.Apps) && st.Apps[pinned].Pinned {
		pinned++
	}
	if !slices.ContainsFunc(st.Apps[pinned:], func(a App) bool { return a.Pinned || !a.Running }) {
		return st.Apps // as it mostly is
	}
	out := make([]App, 0, len(st.Apps))
	for _, first := range []bool{true, false} {
		for _, a := range st.Apps {
			if a.Pinned == first && (a.Pinned || a.Running) {
				out = append(out, a)
			}
		}
	}
	return out
}

// WifiList is the Wi-Fi page. Why says in a sentence why there is no list, or no whole one.
type WifiList struct {
	OK, Scanning bool
	Why          string
	Nets         []WifiNet // the connected one first, then the known ones, then by strength
}

// Told is what Windows said about a list. The zero value: nothing yet, it is being asked.
type Told struct {
	OK  bool   // it gave the list, which may be empty
	Why string // why there is no list, in a sentence
}

// WifiNet is one network in range. ID is opaque: it only goes back in Action wifi.
type WifiNet struct {
	ID, Name                        string
	Bars                            int
	Secured, Known, Connected, Busy bool
}

type BTDevice struct {
	ID, Name, Kind string
	Connected      bool
	Battery        int // -1: unknown
}

// Output is a device sound can come out of.
type Output struct {
	ID, Name, Icon string
	Default        bool
}

// TrayItem is another program's icon in Windows' notification area.
type TrayItem struct {
	ID, Name string
	Icon     *Image
	CanMenu  bool // its menu can be opened from here
}

type Window struct {
	HWND      uintptr
	App       string // App.ID
	Title     string
	Minimized bool
}

type Media struct {
	Title, Artist    string
	Device, DeviceID string
	Playing          bool
	PosMs, DurMs     int64 // PosMs as of At
	At               time.Time
	Art              *Image
}

type Device struct {
	ID, Name, Kind, Line string
	Online               bool
	Battery              int // -1: unknown
}

// Notice is one notification. Source is "windows" or "orbit".
type Notice struct {
	ID, Source, App string
	Title, Text     string
	Icon            *Image
	At              time.Time
	Buttons         []Button
}

type Button struct {
	ID, Label string
	Primary   bool
}

// Card is something live on the island: a call, a question, a timer. A Secret one never shows its text while the
// screen may be shared.
type Card struct {
	ID, Icon, Title, Text string
	Buttons               []Button
	Live, Secret          bool
}

// Switch ids, in the order they are shown: wifi bluetooth focus coding airplane night energy hotspot project cast
// accessibility shot mic lock.
type Switch struct {
	ID, Label, Line, Icon string
	On, Busy              bool
	Missing               bool   // this PC has none; Line says so
	Opens                 bool   // opens a Windows page instead of toggling, and Line says so
	Page                  string // the page a second target of its tile opens: PageWifi or PageBluetooth
}

// Level is a slider's value, 0 to 1; OK false: this PC can't do it. A muted output keeps its Value: that is what it goes
// back to.
type Level struct {
	Value float64
	OK    bool
	Muted bool
}

// Moved is the level after someone set it to v: a slider that is moved up ends the mute.
func (l Level) Moved(v float64) Level {
	l.Value, l.Muted = v, l.Muted && v == 0
	return l
}

// Heard is what of it can be heard or seen.
func (l Level) Heard() float64 {
	if l.Muted {
		return 0
	}
	return l.Value
}

type Net struct {
	Kind, Name string // Kind: "wifi" "ethernet" "" (offline)
	Bars       int
}

type Battery struct {
	Percent  int
	Charging bool
}

type Recent struct{ ID, Icon, Title, Line string }

type Result struct{ ID, Icon, Title, Line string }

// Image is premultiplied BGRA, top row first, never changed. Key names its content: two images with one Key are
// the same picture.
type Image struct {
	Key  string
	W, H int
	Pix  []byte
}

// ---- what the shell does -------------------------------------------------------------------------------

// Host is the shell's way to the PC and Orbithread. Every method may be called from any goroutine.
type Host interface {
	State() State
	// Watch calls changed (on any goroutine, it returns at once) whenever State would differ, until stop.
	Watch(changed func()) (stop func())
	// Act does what was clicked. It never runs on the shell's UI thread and may take its time.
	Act(a Action) error
	Search(q string) []Result
}

// Action is one thing to do. Kinds: app window closeWindow media (ID prev, toggle or next) switch bright volume
// notice noticeButton (ID the notice, Arg the button) clearNotices card (ID the card, Arg the button) result recent
// ask (the question in Arg) settings, and
//
//   - app, by Arg: "" is a click in the dock or Win+number (none running: start it; one window: to the front, or minimised
//     when it is in front; more: the one used last, and while one of them is in front the one used longest ago, never
//     minimised), "show" never minimises (the launcher, the hub, and every result), "new" starts another one, "close" asks all
//     its windows to close.
//   - page: ID is a page, or "" for the switches. The renderer sets UI.Page, and tells the Host too, with Value 1 when a
//     page (or, with ID PageTray, the panel PanelTray) comes into sight and 0 when it leaves: its list is read only meanwhile.
//   - wifi (ID the network, Arg connect or disconnect), wifiMore (Windows' own list of networks, which also asks for
//     passwords), btDevice, btMore (Windows' Bluetooth page), output (ID becomes the default), soundMore (Windows' sound page).
//   - tray: ID is another program's icon, Arg "" a click on it, "menu" its menu.
//   - month (Value -1, 1, or 0 for today), calendar (folds and unfolds the month), showTaskbar, peekTaskbar (Windows' taskbar
//     until the pointer has left it) and hideShell are the renderer's own.
//
// An error Act returns is a short sentence for people, without a title or a name, or ErrTaskbar.
type Action struct {
	Kind, ID, Arg string
	Value         float64 // bright and volume: 0 to 1; switch: 1 on, 0 off; page and month: above
}

// The pages: what UI.Page, Switch.Page and the ID of Action page name.
const (
	PageWifi      = "wifi"
	PageBluetooth = "bluetooth"
	PageSound     = "sound"
	PageTray      = "tray" // only in Action page
)

// ---- the scene -----------------------------------------------------------------------------------------

// Panel ids: what UI.Open, Node.Toggle and Edge.Panel name.
const (
	PanelLauncher = "launcher"
	PanelStatus   = "status" // notifications and quick actions in style A
	PanelDock     = "dock"
	PanelIsland   = "island"
	PanelActions  = "actions"
	PanelSide     = "side"
	PanelFly      = "fly"
	PanelHub      = "hub"
	PanelToast    = "toast"
	PanelNews     = "news"     // notifications with the calendar
	PanelTray     = "overflow" // other programs' icons
)

// UI is what the user is doing with the shell; the renderer keeps it.
type UI struct {
	Open    []string // open panels, oldest first
	Hover   string   // ID of the node under the pointer that can be clicked ("" none)
	Press   string   // ID of the node held down
	Query   string   // typed into the Focus surface
	FlyApp  string   // App.ID whose windows the fly panel shows
	Pointer Point    // screen, logical px; only as fresh as the last frame
	Hidden  bool     // sunk away by the hotkey, the menu or a full-screen app
	Ahead   bool     // nobody sees this frame: it is made ahead
	Called  bool     // the pointer, the hotkey or a panel brought the style in from its notch or its small form
	At      Point    // where the pointer was on the small form when it grew: that stays under it. Zero: a key made it grow
	Sel     int      // keyboard selection: the node with Pick == Sel+1

	Page     string // what stands in place of the switches: PageWifi, PageBluetooth or PageSound; "" the switches
	Month    int    // the month the calendar shows, counted from now
	Calendar bool   // the month is unfolded
	Numbers  bool   // Win is held: the dock is there in every style, its first ten apps with the numbers 1 to 9 and 0
	Say      string // one short line for a few seconds, such as why a click did nothing
}

// IsOpen says whether a panel is open.
func (u UI) IsOpen(panel string) bool {
	for _, p := range u.Open {
		if p == panel {
			return true
		}
	}
	return false
}

// In says whether styles A to C are brought in from their notch: someone called them, or a panel is open that grows out of
// one of their parts, or Win is held and their dock shows the numbers. B's apps are in its left tab, so PanelDock brings that in with
// the rest. The sidecar of C comes from an edge of its own, without the rest, and the overview (PanelHub) stands alone.
func (u UI) In() bool {
	return u.Called || u.Numbers || slices.ContainsFunc(u.Open, func(p string) bool { return p != PanelSide && p != PanelHub })
}

// Screen is the primary monitor in logical px (96 per inch at Scale 1). (0,0) is its top left corner.
type Screen struct {
	W, H, Scale float64
	Mon         string
}

type Point struct{ X, Y float64 }

type Rect struct{ X, Y, W, H float64 }

func (r Rect) Contains(p Point) bool {
	return p.X >= r.X && p.X < r.X+r.W && p.Y >= r.Y && p.Y < r.Y+r.H
}

func (r Rect) Empty() bool { return r.W <= 0 || r.H <= 0 }

// Kind is what a node draws on top of its material.
type Kind uint8

const (
	Box     Kind = iota // only its material and its kids
	Text                // Text, one line with an ellipsis, or up to Lines lines
	Icon                // the line icon named Icon, centred in R
	Picture             // Img, filling R; the Color to Color2 gradient while Img is nil
	Thumb               // live preview of the window HWND; Img or Icon in the middle when there is none
	Eq                  // four music bars in R, moving while State.Media plays
	Fill                // a flat Color, for a slider's or a progress bar's filled part
)

// Mat is what a node is made of.
type Mat uint8

const (
	None      Mat = iota // nothing
	Glass                // light glass over the live desktop: capsules, bar, dock, rail
	DarkGlass            // dark glass over the live desktop: panels, notifications, toasts
	Island               // nearly black glass
	Cell                 // a button or tile inside a panel: white 13 %
	CellOn               // the same, switched on: white 93 % (put dark text on it)
	Solid                // Color, flat; with a Color2 the gradient of an app tile, its top light and its small shadow
	Orb                  // Orbithread's round glass button
	Veil                 // dims and blurs all behind it; a click on it closes the panels
	Bead                 // the bright little handle
	// Frost is the quick actions' panel: the blurred desktop under a nearly solid dark tint, about rgba(24,25,38,.86), so that
	// nothing behind it can be read. No rim, no bright edge; a soft shadow, 0 10 30 at 35 %. In the light glass (no blur) and
	// with Windows' transparency off it is a solid dark tint.
	Frost
)

type Align uint8

const (
	Left Align = iota
	Center
	Right
)

// Node is one element. The renderer matches nodes of successive frames by ID: IDs are unique inside a Surface and
// stay the same for the same thing. A node that is new fades and scales in, one that moved springs, one that is
// gone fades out, one that is equal costs nothing.
type Node struct {
	ID     string
	Kind   Kind
	R      Rect // relative to the parent's top left corner
	Radius float64
	Mat    Mat
	// Hang: it hangs from the screen's top edge. Its two top corners are square, the two bottom ones have Radius, and it has no
	// rim, light line or shadow along its top side. For Glass, Island and Bead; the others may ignore it. With Surface.R.Y == 0
	// its first pixel row is the monitor's first row, at every scale and also in the middle of a movement.
	Hang bool

	// Colours are 0xAARRGGBB. Color 0 means white for Text, Icon, Eq and Fill.
	Color, Color2 uint32
	Opacity       float64 // 0 means 1; for the kids too

	Text    string
	Size    float64 // Text: font px (0: 13). Icon: px of the glyph (0: the smaller side of R)
	Weight  float64 // Text: 400 to 700 (0: 400). Icon: stroke on the 24 px grid (0: 1.8)
	Align   Align
	Lines   int     // Text: 0 or 1 is one line, centred vertically in R; more start at R's top
	Spacing float64 // Text: letter spacing in em
	Caret   bool    // Text: a typing caret after the text

	Icon string // see render.Icons
	Img  *Image
	HWND uintptr

	Click  *Action
	Toggle string // panel a click opens or closes
	Drag   string // "bright" or "volume": a slider, its value is the pointer's place across R
	Call   bool   // the pointer on it, or a tap, brings the style in from its notch, or style D's hub; clicks go to the window below
	Scroll bool   // kids may reach below R; the wheel moves them, R clips them
	Clip   bool   // R and Radius clip the kids

	Lift bool   // rises a little under the pointer (dock icons)
	Fly  string // App.ID: pointing here opens the fly panel for that app
	Tip  bool   // takes the pointer and becomes UI.Hover; a click does nothing
	Peek bool   // a click, or the pointer resting on it, is peekTaskbar
	Pick int    // place in the keyboard order from 1 (0: not in it); arrows move UI.Sel, Enter clicks it

	Kids []*Node // drawn in order, over this node
}

// Surface is one window of the shell. It grows out of From (screen, logical px) when it appears and sinks back
// into it; an empty From means it slides in from the nearest screen edge; one that comes out
// of itself (From is R) only fades. Root.R is the whole surface (0,0,W,H).
type Surface struct {
	ID    string
	R     Rect // screen, logical px, without the shadow
	From  Rect
	Hold  Point // screen: what stays in its place while it grows out of From and sinks back; zero: From's middle
	Small bool  // a part of the small form: the pointer on it makes the style grow. Its buttons work as they are
	Focus bool  // takes the keyboard while it is open: typing goes to UI.Query
	Order int   // higher is in front
	Root  *Node
}

// Edge is a strip along a screen edge that opens Panel when the pointer touches it; without a Panel it brings the shell
// in or back. Span is the part of the edge that counts (screen, logical px); only its extent along the edge matters.
type Edge struct {
	Edge  string // top bottom left right
	Panel string
	Span  Rect
}

// Frame is all the shell shows for one state. Lengths and insets are logical px.
type Frame struct {
	Surfaces []Surface
	HotEdges []Edge
	Place    Rect // where the style stands when it is in: a window there covers it. Windows don't make room for it
	// Next is when the frame would change though nothing happened (a toast that goes, a progress bar's next
	// second). Zero: not before the next minute.
	Next time.Time
}

// Scene draws a state as a frame. It is pure: the same arguments give an equal frame.
type Scene func(Settings, Screen, State, UI) Frame
