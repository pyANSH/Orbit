// SPDX-License-Identifier: GPL-3.0-or-later

//go:build amd64

package render

import (
	"image"
	imgcolor "image/color"
	"image/png"
	"os"
	"os/exec"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"orbit/internal/glass/core"
	"orbit/internal/platform"
)

// fakeHost is a PC that never changes by itself.
type fakeHost struct {
	mu      sync.Mutex
	st      core.State
	changed func()
	acts    []core.Action
}

func (h *fakeHost) State() core.State { h.mu.Lock(); defer h.mu.Unlock(); return h.st }

func (h *fakeHost) Watch(f func()) func() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.changed = f
	return func() {}
}

func (h *fakeHost) change(f func(*core.State)) {
	h.mu.Lock()
	f(&h.st)
	c := h.changed
	h.mu.Unlock()
	if c != nil {
		c()
	}
}

func (h *fakeHost) Act(a core.Action) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.acts = append(h.acts, a)
	return nil
}

func (h *fakeHost) Search(string) []core.Result { return nil }

var tiles = [][3]any{{"folder", uint32(0xFFFFC65C), uint32(0xFFF08A1C)}, {"globe", uint32(0xFF5AA9FF), uint32(0xFF2563EB)},
	{"terminal", uint32(0xFF3D3D48), uint32(0xFF141418)}, {"code", uint32(0xFF8492FF), uint32(0xFF4338CA)}, {"music", uint32(0xFF4ADE80), uint32(0xFF15933F)}}

func label(id, text string, r core.Rect, size, weight float64) *core.Node {
	return &core.Node{ID: id, Kind: core.Text, R: r, Text: text, Size: size, Weight: weight}
}

// smallScene is a dock with every kind of node, and a panel that grows out of it.
func smallScene(_ core.Settings, sc core.Screen, st core.State, ui core.UI) core.Frame {
	dock := core.Rect{X: sc.W/2 - 230, Y: sc.H - 82, W: 460, H: 64}
	root := &core.Node{ID: "root", R: core.Rect{W: dock.W, H: dock.H}, Mat: core.Glass, Radius: 32}
	root.Kids = append(root.Kids, &core.Node{ID: "orb", Mat: core.Orb, R: core.Rect{X: 12, Y: 10, W: 44, H: 44}, Radius: 22, Toggle: core.PanelLauncher,
		Kids: []*core.Node{{ID: "orb.i", Kind: core.Icon, Icon: "orbit", Size: 25, Weight: 2, R: core.Rect{W: 44, H: 44}}}})
	for i, t := range tiles {
		id := t[0].(string)
		n := &core.Node{ID: id, Mat: core.Solid, Color: t[1].(uint32), Color2: t[2].(uint32), Radius: 12, Lift: true,
			R: core.Rect{X: 70 + float64(i)*54, Y: 10, W: 44, H: 44}, Click: &core.Action{Kind: "app", ID: id},
			Kids: []*core.Node{{ID: id + ".i", Kind: core.Icon, Icon: id, Size: 24, Weight: 2, R: core.Rect{W: 44, H: 44}}}}
		if i == 3 {
			n.Kids = append(n.Kids, &core.Node{ID: "badge", Mat: core.Solid, Color: 0xFFFF453A, Radius: 9, R: core.Rect{X: 31, Y: -4, W: 17, H: 17},
				Kids: []*core.Node{{ID: "badge.t", Kind: core.Text, Text: "3", Size: 10, Weight: 600, Align: core.Center, R: core.Rect{W: 17, H: 17}}}})
		}
		root.Kids = append(root.Kids, n)
	}
	root.Kids = append(root.Kids, &core.Node{ID: "art", Kind: core.Picture, Color: 0xFFFFB36B, Color2: 0xFF7B2FF7, Radius: 12, R: core.Rect{X: 346, Y: 10, W: 44, H: 44}},
		&core.Node{ID: "eq", Kind: core.Eq, R: core.Rect{X: 400, Y: 24, W: 24, H: 16}})
	f := core.Frame{Surfaces: []core.Surface{{ID: "dock", R: dock, Root: root}}}
	if ui.IsOpen(core.PanelLauncher) {
		r := core.Rect{X: dock.X, Y: dock.Y - 330, W: 400, H: 310}
		p := &core.Node{ID: "p", Mat: core.DarkGlass, Radius: 30, R: core.Rect{W: r.W, H: r.H}, Kids: []*core.Node{
			{ID: "search", Mat: core.Cell, Radius: 22, R: core.Rect{X: 14, Y: 14, W: 372, H: 44}, Kids: []*core.Node{
				{ID: "s.i", Kind: core.Icon, Icon: "search", Size: 18, R: core.Rect{X: 14, W: 20, H: 44}},
				{ID: "s.t", Kind: core.Text, Text: ui.Query, Caret: true, Size: 13, R: core.Rect{X: 44, W: 300, H: 44}}}},
			{ID: "on", Mat: core.CellOn, Radius: 22, R: core.Rect{X: 14, Y: 70, W: 180, H: 62}, Kids: []*core.Node{
				{ID: "on.t", Kind: core.Text, Text: "Wi-Fi", Size: 13, Weight: 600, Color: 0xFF101014, R: core.Rect{X: 58, Y: 12, W: 100, H: 18}}}},
			{ID: "sl", Mat: core.Cell, Radius: 20, Clip: true, Drag: "volume", R: core.Rect{X: 204, Y: 80, W: 180, H: 40}, Kids: []*core.Node{
				{ID: "sl.f", Kind: core.Fill, Color: 0xEDFFFFFF, R: core.Rect{W: 180 * st.Volume.Value, H: 40}},
				{ID: "sl.i", Kind: core.Icon, Icon: "vol", Size: 18, Color: 0xFF26262C, R: core.Rect{X: 14, W: 18, H: 40}}}},
			{ID: "head", Kind: core.Text, Text: "RECENT", Size: 11, Weight: 600, Spacing: 0.06, Color: 0xA8FFFFFF, R: core.Rect{X: 18, Y: 144, W: 200, H: 14}},
			{ID: "long", Kind: core.Text, Text: "Needs your pick: which shell design to build? This one is far too long for a line.", Size: 13, R: core.Rect{X: 18, Y: 164, W: 200, H: 18}},
			{ID: "two", Kind: core.Text, Lines: 2, Text: "Needs your pick: which shell design to build? This one is far too long for two lines as well, so it is cut.", Size: 13, R: core.Rect{X: 18, Y: 188, W: 200, H: 36}},
			{ID: "scroll", Mat: core.Cell, Radius: 14, Scroll: true, R: core.Rect{X: 230, Y: 140, W: 156, H: 90}, Kids: []*core.Node{
				label("r1", "First row 🙂", core.Rect{X: 10, Y: 8, W: 130, H: 20}, 13, 400), label("r2", "Second row", core.Rect{X: 10, Y: 38, W: 130, H: 20}, 13, 600),
				label("r3", "Third row", core.Rect{X: 10, Y: 68, W: 130, H: 20}, 13, 700), label("r4", "Fourth", core.Rect{X: 10, Y: 98, W: 130, H: 20}, 13, 400)}},
			label("clock", "9:41", core.Rect{X: 18, Y: 240, W: 150, H: 50}, 46, 600),
			{ID: "thumb", Kind: core.Thumb, Icon: "code", HWND: thumbOf, Mat: core.Cell, Radius: 10, R: core.Rect{X: 230, Y: 238, W: 110, H: 62}},
		}}
		f.Surfaces = append(f.Surfaces, core.Surface{ID: "launcher", R: r, From: core.Rect{X: dock.X + 12, Y: dock.Y + 10, W: 44, H: 44}, Focus: true, Order: 1, Root: p})
	}
	return f
}

var thumbOf uintptr

func openSmall(t *testing.T, h core.Host) *Shell {
	t.Helper()
	s, err := Open(Options{Settings: core.Settings{Style: core.Float, Dir: t.TempDir()}, Scene: smallScene, Host: h})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// ---- looking at it -------------------------------------------------------------------------------------

var (
	procGetDC          = user32.NewProc("GetDC")
	procReleaseDC      = user32.NewProc("ReleaseDC")
	procCreateCompatDC = gdi32.NewProc("CreateCompatibleDC")
	procCreateDIB      = gdi32.NewProc("CreateDIBSection")
	procSelectObject   = gdi32.NewProc("SelectObject")
	procPrintWindow    = user32.NewProc("PrintWindow")
	procBitBlt         = gdi32.NewProc("BitBlt")
	procDeleteDC       = gdi32.NewProc("DeleteDC")
	procSetDIBitsToDev = gdi32.NewProc("SetDIBitsToDevice")
)

type dibHeader struct {
	size         uint32
	w, h         int32
	planes, bits uint16
	_            [6]uint32
}

func grab(r box4) *image.RGBA {
	w, h := r.r-r.l, r.b-r.t
	screen, _, _ := procGetDC.Call(0)
	defer procReleaseDC.Call(0, screen)
	dc, _, _ := procCreateCompatDC.Call(screen)
	defer procDeleteDC.Call(dc)
	hd := dibHeader{size: 40, w: w, h: -h, planes: 1, bits: 32}
	var bits unsafe.Pointer
	bmp, _, _ := procCreateDIB.Call(screen, uintptr(unsafe.Pointer(&hd)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	defer procDeleteObject.Call(bmp)
	old, _, _ := procSelectObject.Call(dc, bmp)
	procBitBlt.Call(dc, 0, 0, uintptr(w), uintptr(h), screen, uintptr(r.l), uintptr(r.t), 0x40CC0020)
	procSelectObject.Call(dc, old)
	img := image.NewRGBA(image.Rect(0, 0, int(w), int(h)))
	px := unsafe.Slice((*uint32)(bits), w*h)
	for i, p := range px {
		img.SetRGBA(i%int(w), i/int(w), imgcolor.RGBA{uint8(p >> 16), uint8(p >> 8), uint8(p), 255})
	}
	return img
}

// grabWindow is what a window draws, without what is behind it: it works while the PC is locked too.
func grabWindow(h uintptr, r box4) *image.RGBA {
	w, ht := r.r-r.l, r.b-r.t
	screen, _, _ := procGetDC.Call(0)
	defer procReleaseDC.Call(0, screen)
	dc, _, _ := procCreateCompatDC.Call(screen)
	defer procDeleteDC.Call(dc)
	hd := dibHeader{size: 40, w: r.r, h: -r.b, planes: 1, bits: 32}
	var bits unsafe.Pointer
	bmp, _, _ := procCreateDIB.Call(screen, uintptr(unsafe.Pointer(&hd)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	defer procDeleteObject.Call(bmp)
	old, _, _ := procSelectObject.Call(dc, bmp)
	procPrintWindow.Call(h, dc, 2) // PW_RENDERFULLCONTENT
	procSelectObject.Call(dc, old)
	img := image.NewRGBA(image.Rect(0, 0, int(w), int(ht)))
	px := unsafe.Slice((*uint32)(bits), r.r*r.b)
	for y := range ht {
		for x := range w {
			p := px[(y+r.t)*r.r+x+r.l]
			img.SetRGBA(int(x), int(y), imgcolor.RGBA{uint8(p >> 16), uint8(p >> 8), uint8(p), 255})
		}
	}
	return img
}

func savePNG(t *testing.T, path string, img image.Image) {
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}

// curtain covers the screen with the mockup's wallpaper (and a white window), so that nothing of the user's is seen.
func curtain(mon box4) (hwnd uintptr, end func()) {
	made, quit := make(chan uintptr), make(chan struct{})
	gone := make(chan struct{})
	go func() {
		defer close(gone)
		runtime.LockOSThread()
		procSetThreadDpiContext.Call(^uintptr(3))
		registerClass()
		h := newWindow(wsExToolWindow|wsExNoActivate|wsExTopmost, mon)
		procShowWindow.Call(h, 4)
		w, ht := int(mon.r-mon.l), int(mon.b-mon.t)
		px := make([]uint32, w*ht)
		blobs := [][6]float64{{.12, .95, .5, 255, 77, 141}, {.88, .08, .45, 61, 107, 255}, {.62, .78, .4, 255, 154, 61}, {.22, .12, .45, 138, 63, 252}, {.5, .4, .3, 18, 194, 176}}
		for i := range px {
			x, y := float64(i%w)/float64(w), float64(i/w)/float64(ht)
			c := [3]float64{10, 13, 36}
			for _, b := range blobs {
				d := ((x-b[0])*(x-b[0]) + (y-b[1])*(y-b[1])*0.6) / (b[2] * b[2])
				if a := 1 - d*2.4; a > 0 {
					for k := range c {
						c[k] += (b[3+k] - c[k]) * a
					}
				}
			}
			if x > .5 && x < .62 && y > .5 && y < .97 {
				c = [3]float64{244, 244, 247}
				if (i/w)%24 < 8 {
					c = [3]float64{43, 45, 58}
				}
			}
			px[i] = uint32(c[0])<<16 | uint32(c[1])<<8 | uint32(c[2])
		}
		dc, _, _ := procGetDC.Call(h)
		hd := dibHeader{size: 40, w: int32(w), h: -int32(ht), planes: 1, bits: 32}
		procSetDIBitsToDev.Call(dc, 0, 0, uintptr(w), uintptr(ht), 0, 0, 0, uintptr(ht), uintptr(unsafe.Pointer(&px[0])), uintptr(unsafe.Pointer(&hd)), 0)
		procReleaseDC.Call(h, dc)
		made <- h
		for {
			pump()
			select {
			case <-quit:
				destroyWindow(h)
				return
			case <-time.After(10 * time.Millisecond):
			}
		}
	}()
	h := <-made
	return h, func() { close(quit); <-gone; debug.FreeOSMemory() } // its picture isn't the shell's memory (TestLoad)
}

// TestLook saves pictures of the small scene for a person to look at: ORBIT_GLASS_SHOT is their folder.
func TestLook(t *testing.T) {
	dir := os.Getenv("ORBIT_GLASS_SHOT")
	if dir == "" {
		t.Skip("ORBIT_GLASS_SHOT isn't set")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	procSetThreadDpiContext.Call(^uintptr(3))
	env := readEnv(true)
	h, end := curtain(env.mon)
	defer end()
	thumbOf = h
	defer func() { thumbOf = 0 }()
	host := &fakeHost{st: core.State{Volume: core.Level{Value: 0.45, OK: true}, Media: &core.Media{Playing: true}}}
	screen := composing()
	standStill = !screen // the display is off: animations stand still, so go without
	defer func() { standStill = false }()
	s := openSmall(t, host)
	defer s.Close()
	at := env.mon
	k := int32(env.scale() * 100)
	r := box4{(at.l+at.r)/2 - 330*k/100, at.b - 440*k/100, (at.l+at.r)/2 + 330*k/100, at.b}
	time.Sleep(700 * time.Millisecond)
	savePNG(t, dir+`\rest.png`, grab(r))
	s.do(func() { s.measuring++; s.toggle(core.PanelLauncher) }) // measuring: don't take the keyboard
	for i := range 4 {
		time.Sleep(50 * time.Millisecond)
		if screen {
			savePNG(t, dir+`\grow`+string(rune('0'+i))+`.png`, grab(r))
		}
	}
	time.Sleep(800 * time.Millisecond)
	s.do(func() {
		for _, f := range s.surfaces {
			for _, p := range f.places {
				if p.Key == "globe" {
					s.pointer = core.Point{X: p.r.X + 20, Y: p.r.Y + 20}
					s.inside = true
					s.move(f)
				}
			}
		}
	})
	time.Sleep(500 * time.Millisecond)
	savePNG(t, dir+`\open.png`, grab(r))
	var hs = map[string]uintptr{}
	s.wait(func() {
		for id, f := range s.surfaces {
			hs[id] = f.hwnd
		}
	})
	rel := box4{r.l - at.l, r.t - at.t, r.r - at.l, r.b - at.t}
	for id, h := range hs {
		savePNG(t, dir+`\win_`+id+`.png`, grabWindow(h, rel))
	}
	// Windows' own picture of each window, put over the wallpaper.
	var on []uintptr
	for _, id := range []string{"dock", "launcher"} {
		th, ok := registerThumb(h, hs[id])
		if ok && placeThumb(th, box4{0, 0, at.r - at.l - 1, at.b - at.t}, 0, 255) {
			on = append(on, th)
		}
	}
	time.Sleep(200 * time.Millisecond)
	savePNG(t, dir+`\both.png`, grabWindow(h, rel))
	for _, th := range on {
		freeThumb(th)
	}
	t.Logf("report %+v", s.Stats())
}

// ---- opening and closing -------------------------------------------------------------------------------

var (
	procEnumWindows     = user32.NewProc("EnumWindows")
	procGetHandleCount  = kernel32.NewProc("GetProcessHandleCount")
	procGetGuiResources = user32.NewProc("GetGuiResources")
	enumOurs            []uintptr
	enumMu              sync.Mutex
	enumProc            = sync.OnceValue(func() uintptr {
		return windows.NewCallback(func(h, _ uintptr) uintptr {
			var pid uint32
			windows.GetWindowThreadProcessId(windows.HWND(h), &pid)
			var name [64]uint16
			n, _, _ := procGetClassNameW.Call(h, uintptr(unsafe.Pointer(&name[0])), uintptr(len(name)))
			if pid == windows.GetCurrentProcessId() && windows.UTF16ToString(name[:n]) == className {
				enumOurs = append(enumOurs, h)
			}
			return 1
		})
	})
)

func ourWindows() []uintptr {
	enumMu.Lock()
	defer enumMu.Unlock()
	enumOurs = nil
	procEnumWindows.Call(enumProc(), 0)
	return enumOurs
}

type load struct {
	handles   uint32
	user, gdi uintptr
	private   uint64
}

func measureLoad() (l load) {
	debug.FreeOSMemory() // what Go has freed and keeps for later is nothing that was left behind
	procGetHandleCount.Call(uintptr(windows.CurrentProcess()), uintptr(unsafe.Pointer(&l.handles)))
	l.gdi, _, _ = procGetGuiResources.Call(uintptr(windows.CurrentProcess()), 0)
	l.user, _, _ = procGetGuiResources.Call(uintptr(windows.CurrentProcess()), 1)
	l.private = privateBytes()
	return l
}

// openPanel opens the launcher without taking the user's keyboard.
func openPanel(s *Shell, on bool) {
	s.wait(func() {
		if on {
			s.measuring++
		}
		if s.desk.IsOpen(core.PanelLauncher) != on {
			s.toggle(core.PanelLauncher)
		}
		if !on {
			s.measuring--
		}
	})
}

func TestOpenAndClose(t *testing.T) {
	host := &fakeHost{st: core.State{Media: &core.Media{Playing: true}}}
	s := openSmall(t, host)
	if _, err := Open(Options{Settings: core.Settings{Style: core.Float}, Scene: smallScene, Host: host}); err == nil {
		t.Error("a second shell opened")
	}
	if n := len(ourWindows()); n < 3 { // control, dock, its input
		t.Errorf("%d windows", n)
	}
	openPanel(s, true)
	var ids []string
	s.wait(func() {
		for id := range s.surfaces {
			ids = append(ids, id)
		}
	})
	if s.full { // the lock screen or a game is in front: nothing shows then, and that is right
		t.Log("a full-screen app is in front")
	} else if len(ids) != 2 {
		t.Errorf("surfaces %v", ids)
	}
	host.change(func(st *core.State) { st.Volume.Value = 0.7 })
	time.Sleep(100 * time.Millisecond)
	s.Hide(true)
	time.Sleep(600 * time.Millisecond)
	s.wait(func() {
		if len(s.surfaces) != 0 {
			t.Errorf("%d surfaces while hidden", len(s.surfaces))
		}
	})
	if !s.Stats().Hidden {
		t.Error("not reported as hidden")
	}
	s.Hide(false)
	s.wait(func() {
		if len(s.surfaces) != 1 && !s.full {
			t.Errorf("%d surfaces after it came back", len(s.surfaces))
		}
	})
	if r := s.Stats(); r.Error != "" || r.Glass == "" || r.Device == "" || r.PrivateBytes == 0 {
		t.Errorf("report %+v", r)
	}
	s.Close()
	s.Close()
	s.Toggle("x")
	if w := ourWindows(); len(w) != 0 {
		t.Errorf("%d windows left", len(w))
	}
	select {
	case <-s.Done():
	default:
		t.Error("not done")
	}
}

// TestFiftyOpens looks for what an open leaves behind.
func TestFiftyOpens(t *testing.T) {
	once := func() {
		s := openSmall(t, &fakeHost{st: core.State{Media: &core.Media{Playing: true}}})
		openPanel(s, true)
		openPanel(s, false)
		if e := s.Stats().Error; e != "" {
			t.Fatal(e)
		}
		s.Close()
	}
	for range 8 { // what Windows loads once
		once()
	}
	before := measureLoad()
	n := 50
	if v, err := strconv.Atoi(os.Getenv("ORBIT_GLASS_OPENS")); err == nil {
		n = v
	}
	for range n {
		once()
	}
	time.Sleep(300 * time.Millisecond)
	after := measureLoad()
	t.Logf("before %+v, after %+v", before, after)
	if w := ourWindows(); len(w) != 0 {
		t.Errorf("%d windows left", len(w))
	}
	if after.handles > before.handles+25 || after.user > before.user+5 || after.gdi > before.gdi+5 {
		t.Errorf("handles grew: %+v to %+v", before, after)
	}
	if after.private > before.private+8<<20 {
		t.Errorf("memory grew by %.1f MB", float64(after.private-before.private)/(1<<20))
	}
}

// A scene that panics must not take the program with it: the shell closes and says why.
func TestPanicCloses(t *testing.T) {
	var bad atomic.Bool
	host := &fakeHost{}
	s, err := Open(Options{Settings: core.Settings{Style: core.Float}, Host: host, Scene: func(a core.Settings, b core.Screen, c core.State, d core.UI) core.Frame {
		if bad.Load() {
			panic("the scene broke")
		}
		return smallScene(a, b, c, d)
	}})
	if err != nil {
		t.Fatal(err)
	}
	bad.Store(true)
	host.change(func(*core.State) {})
	select {
	case <-s.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("still open")
	}
	if e := s.Stats().Error; e != "the scene broke" {
		t.Errorf("error %q", e)
	}
	if w := ourWindows(); len(w) != 0 {
		t.Errorf("%d windows left", len(w))
	}
}

func TestLostDevice(t *testing.T) {
	s := openSmall(t, &fakeHost{})
	defer s.Close()
	var old *ink
	s.wait(func() { old = s.i })
	s.do(func() { panic(hresult{"BeginDraw", 0x887A0005}) })
	time.Sleep(700 * time.Millisecond)
	s.wait(func() {
		if s.i == old || s.lost || len(s.surfaces) != 1 && !s.full {
			t.Errorf("not built again: %d surfaces", len(s.surfaces))
		}
	})
}

// The compositor must hold what the animations were given: wrong slots or registers would show here.
func TestAnimationsArrive(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	procRoInitialize.Call(0)
	k := newCompositor(false, clock)
	defer k.close()
	for _, slot := range []int{10, 11} {
		a := newObj("spring", k.c4, slot)
		must("SetDampingRatio", call(a, 7, f32(0.8)))
		must("SetPeriod", call(a, 9, uintptr(250*time.Millisecond/100)))
		var z float32
		var p int64
		call(a, 6, uintptr(unsafe.Pointer(&z)))
		call(a, 8, uintptr(unsafe.Pointer(&p)))
		if z != 0.8 || p != 2500000 {
			t.Errorf("damping %v, period %v", z, p)
		}
		iid, ref := &iidNatural2, ref2()
		if slot == 11 {
			iid, ref = &iidNatural3, ref3()
		}
		n := mustQuery(a, iid)
		ref.v = [3]float32{12, 34, 0}
		must("SetFinalValue", call(n, 7, uintptr(unsafe.Pointer(ref))))
		ref.v = [3]float32{}
		var got [3]float32
		box := newObj("FinalValue", n, 6)
		call(box, 6, uintptr(unsafe.Pointer(&got)))
		if got[0] != 12 || got[1] != 34 {
			t.Errorf("goal %v", got)
		}
		if slot == 10 {
			must("SetInitialVelocity", call(n, 11, vec2(5, -6)))
		} else {
			v := [3]float32{5, -6}
			must("SetInitialVelocity", call(n, 11, uintptr(unsafe.Pointer(&v))))
		}
		call(n, 10, uintptr(unsafe.Pointer(&got)))
		if got[0] != 5 || got[1] != -6 {
			t.Errorf("speed %v", got)
		}
		release(box, n, a)
	}
	v := k.container()
	v.setOpacity(0.25)
	v.setSize(30, 40)
	var o float32
	var size [2]float32
	call(v.v, 22, uintptr(unsafe.Pointer(&o)))
	call(v.v, 35, uintptr(unsafe.Pointer(&size)))
	if o != 0.25 || size != [2]float32{30, 40} {
		t.Errorf("opacity %v, size %v", o, size)
	}
	v.setOffset(0, 0)
	v.setZoom(1)
	v.moveTo(10, 20, core.FeelMove)
	v.moveTo(0, 5, core.FeelMove) // turns round
	v.sizeTo(50, 60, core.FeelMove)
	v.zoomTo(2, core.FeelPress)
	v.fadeTo(1, time.Second)
	v.sway("Scale.Y", 0.3, 1, time.Second, 0)
	v.halt("Scale.Y")
	v.free()
	if b := k.behind(core.Glass); b == nil || k.plain {
		t.Error("no colour effect")
	}
}

const aloneEnv = "ORBIT_GLASS_LOAD_ALONE"

// TestLoad measures the small scene at rest and moving, and fails over budget.
func TestLoad(t *testing.T) {
	if testing.Short() {
		t.Skip("takes a while")
	}
	if os.Getenv(aloneEnv) == "" { // the budget is one shell's: in this process there is what every test before it has left
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		c := exec.Command(exe, "-test.run=^TestLoad$", "-test.v", "-test.timeout=60s")
		c.Env = append(os.Environ(), aloneEnv+"=1")
		out, err := c.CombinedOutput()
		t.Logf("%s", out)
		if err != nil || !strings.Contains(string(out), "--- PASS: TestLoad") {
			t.Errorf("in a process of its own: %v", err)
		}
		return
	}
	s := openSmall(t, &fakeHost{})
	defer s.Close()
	time.Sleep(time.Second)
	s.Measure(6*time.Second, false)
	r := s.Measure(4*time.Second, true)
	t.Logf("%+v", r)
	if r.Frames == 0 {
		t.Log("the display is off: no frames measured")
	}
	if drawnInSoftware(t, "the time between two frames and how many are missing") {
		r.Frames = 0 // core.Over skips what nobody measured
	}
	for _, o := range core.Over(r) {
		t.Error(o)
	}
}

// ---- the pointer and the keyboard, by messages to our own windows --------------------------------------

// drawnInSoftware says whether the processor draws this desktop, as on a virtual machine: how fast pictures come there shows nobody's shell. What a
// test doesn't judge then it says in the log.
func drawnInSoftware(t *testing.T, notJudged string) bool {
	t.Helper()
	software, draws := SoftwareDesktop()
	t.Logf("the desktop is drawn by %q, in software: %v; Direct3D has %+v", draws, software, cards())
	if software {
		t.Logf("NOT JUDGED, for no graphics card draws here: %s", notJudged)
	}
	return software
}

var procSendMessageW = user32.NewProc("SendMessageW")

// place finds a node on the screen: its window and its middle there.
func whereIs(t *testing.T, s *Shell, key string) (hwnd uintptr, x, y int32) {
	t.Helper()
	s.wait(func() {
		for _, f := range s.surfaces {
			for _, p := range f.places {
				if p.Key == key && f.gone == 0 {
					r := s.phys(p.r)
					var w box4
					procGetWindowRect.Call(f.input, uintptr(unsafe.Pointer(&w)))
					hwnd, x, y = f.input, (r.l+r.r)/2-w.l, (r.t+r.b)/2-w.t
				}
			}
		}
	})
	if hwnd == 0 {
		t.Fatalf("no %s", key)
	}
	return hwnd, x, y
}

func mouseTo(t *testing.T, s *Shell, key string, dx int32, msgs ...uint32) {
	t.Helper()
	h, x, y := whereIs(t, s, key)
	for _, m := range msgs {
		procSendMessageW.Call(h, uintptr(m), 0, uintptr(uint32(uint16(x+dx))|uint32(uint16(y))<<16))
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 100 {
		if ok() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Errorf("never: %s", what)
}

func TestPointer(t *testing.T) {
	host := &fakeHost{st: core.State{Volume: core.Level{Value: 0.2, OK: true}}}
	s := openSmall(t, host)
	defer s.Close()
	s.wait(func() { s.measuring++ }) // leave the user's keyboard alone
	if s.full {
		t.Skip("a full-screen app is in front")
	}
	// Windows sees that the real pointer isn't there and says so at the next message: look before that.
	h, x, y := whereIs(t, s, "globe")
	s.wait(func() {
		procSendMessageW.Call(h, wmMouseMove, 0, uintptr(uint32(uint16(x))|uint32(uint16(y))<<16))
		if s.hover != (spot{"dock", "globe"}) {
			t.Errorf("hover %v", s.hover)
		}
		if _, y := s.surfaces["dock"].st.views["globe"].base.pos.goal(); y != s.px(5) {
			t.Errorf("not lifted: %v", y)
		}
	})
	mouseTo(t, s, "globe", 0, wmLButtonDown, wmLButtonUp)
	eventually(t, "the app is opened", func() bool {
		host.mu.Lock()
		defer host.mu.Unlock()
		return len(host.acts) == 1 && host.acts[0] == core.Action{Kind: "app", ID: "globe"}
	})
	mouseTo(t, s, "orb", 0, wmMouseMove, wmLButtonDown, wmLButtonUp)
	s.wait(func() {
		if !s.desk.IsOpen(core.PanelLauncher) || s.surfaces["launcher"] == nil {
			t.Error("the launcher didn't open")
		}
	})
	// Pressed on one thing and let go on another: nothing happens.
	mouseTo(t, s, "folder", 0, wmMouseMove, wmLButtonDown)
	mouseTo(t, s, "terminal", 0, wmLButtonUp)

	mouseTo(t, s, "sl", 0, wmMouseMove, wmLButtonDown)
	mouseTo(t, s, "sl", int32(45*s.env.scale()), wmMouseMove, wmLButtonUp)
	s.wait(func() {
		if v := s.now().Volume.Value; v < 0.73 || v > 0.77 {
			t.Errorf("the slider is at %v", v)
		}
	})
	eventually(t, "the volume is set", func() bool {
		host.mu.Lock()
		defer host.mu.Unlock()
		a := host.acts[len(host.acts)-1]
		return a.Kind == "volume" && a.Value > 0.73 && a.Value < 0.77
	})
	host.mu.Lock()
	for _, a := range host.acts {
		if a.ID == "folder" || a.ID == "terminal" {
			t.Errorf("acted %+v", a)
		}
	}
	host.mu.Unlock()

	s.wait(func() {
		f := s.surfaces["launcher"]
		for _, p := range f.places {
			if p.Key == "scroll" {
				s.pointer = core.Point{X: p.r.X + 20, Y: p.r.Y + 20}
			}
		}
		s.wheel(f, -1)
		if y := s.scroll["launcher"]["scroll"]; y != 28 {
			t.Errorf("wound to %v", y)
		}
		s.wheel(f, 5)
		if y := s.scroll["launcher"]["scroll"]; y != 0 {
			t.Errorf("wound back to %v", y)
		}
	})

	h = s.ctl
	for _, c := range "hi" {
		procSendMessageW.Call(h, wmChar, uintptr(c), 0)
	}
	s.wait(func() {
		if s.desk.Query != "hi" {
			t.Errorf("typed %q", s.desk.Query)
		}
	})
	procSendMessageW.Call(h, wmKeyDown, 0x1B, 0) // Esc: the text, then the panel
	procSendMessageW.Call(h, wmKeyDown, 0x1B, 0)
	s.wait(func() {
		if len(s.desk.Open) != 0 || s.surfaces["launcher"].gone == 0 {
			t.Error("Esc didn't close it")
		}
		s.toggle(core.PanelLauncher) // back while it sinks
		if s.surfaces["launcher"].gone != 0 {
			t.Error("it didn't turn round")
		}
	})
	time.Sleep(600 * time.Millisecond)
	s.wait(func() {
		if s.surfaces["launcher"] == nil {
			t.Error("it was thrown away")
		}
	})
}

func TestTakeoverKeys(t *testing.T) {
	thumbs := func(_ core.Settings, sc core.Screen, st core.State, ui core.UI) core.Frame {
		f := core.Frame{Surfaces: []core.Surface{{ID: "bead", R: core.Rect{X: 10, Y: 10, W: 60, H: 6}, Root: &core.Node{ID: "b", Mat: core.Bead, Radius: 3, R: core.Rect{W: 60, H: 6}}}}}
		if ui.IsOpen(core.PanelHub) {
			root := &core.Node{ID: "hub", Mat: core.DarkGlass, Radius: 20, R: core.Rect{W: 300, H: 100}}
			for i := range 3 {
				id := string(rune('1' + i))
				root.Kids = append(root.Kids, &core.Node{ID: id, R: core.Rect{X: float64(i) * 100, W: 90, H: 90}, Pick: i + 1, Click: &core.Action{Kind: "window", ID: id}})
			}
			f.Surfaces = append(f.Surfaces, core.Surface{ID: "hub", R: core.Rect{X: 100, Y: 100, W: 300, H: 100}, Order: 1, Root: root})
		}
		return f
	}
	host := &fakeHost{st: core.State{Active: 1}}
	s, err := Open(Options{Settings: core.Settings{Style: core.Hub}, Scene: thumbs, Host: host})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.wait(func() { s.measuring++ })
	key := func(m core.KeyMsg) { procSendMessageW.Call(s.ctl, wmKey, uintptr(m), 0) }
	last := func() (a core.Action, n int) {
		host.mu.Lock()
		defer host.mu.Unlock()
		if n = len(host.acts); n > 0 {
			a = host.acts[n-1]
		}
		return a, n
	}
	key(core.KeyNext)
	key(core.KeySwitch)
	eventually(t, "the window before", func() bool { a, n := last(); return n == 1 && a.ID == "2" })
	key(core.KeyPrev)
	key(core.KeySwitch)
	eventually(t, "the last window", func() bool { a, n := last(); return n == 2 && a.ID == "3" })
	host.change(func(st *core.State) { st.Active = 2 }) // the first of the list stays on top of it
	eventually(t, "the new state", func() (ok bool) { s.wait(func() { ok = s.now().Active == 2 }); return ok })
	key(core.KeyNext)
	key(core.KeySwitch)
	eventually(t, "the one after the active window", func() bool { a, n := last(); return n == 3 && a.ID == "3" })
	key(core.KeyNext)
	key(core.KeyCancel)
	key(core.KeySwitch) // Alt goes up after Esc: nothing is chosen any more
	s.wait(func() {
		if len(s.desk.Open) != 0 {
			t.Error("Esc left the hub open")
		}
	})
	time.Sleep(50 * time.Millisecond)
	if _, n := last(); n != 3 {
		t.Error("switched after Esc")
	}
	key(core.KeyToggle)
	s.wait(func() {
		if !s.desk.IsOpen(core.PanelHub) {
			t.Error("Win didn't open the hub")
		}
	})
	key(core.KeyToggle)
	s.wait(func() {
		if s.desk.IsOpen(core.PanelHub) {
			t.Error("Win didn't close the hub")
		}
	})
}

func TestHotEdge(t *testing.T) {
	scene := func(_ core.Settings, sc core.Screen, st core.State, ui core.UI) core.Frame {
		var f core.Frame
		if ui.IsOpen(core.PanelDock) {
			f.Surfaces = []core.Surface{{ID: "dock", R: core.Rect{X: 300, Y: 300, W: 200, H: 60}, Root: &core.Node{ID: "d", Mat: core.Glass, Radius: 30, R: core.Rect{W: 200, H: 60}}}}
		} else {
			f.HotEdges = []core.Edge{{Edge: "bottom", Panel: core.PanelDock, Span: core.Rect{X: 100, W: 400, H: 1}}}
		}
		return f
	}
	s, err := Open(Options{Settings: core.Settings{Style: core.Bar, HideTaskbar: false}, Scene: scene, Host: &fakeHost{}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if s.full {
		t.Skip("a full-screen app is in front")
	}
	var h uintptr
	s.wait(func() {
		if len(s.edges) != 1 || s.edges[0].r.b-s.edges[0].r.t != 2 || s.edges[0].r.b != s.env.area.b {
			t.Errorf("edges %+v", s.edges)
			return
		}
		h = s.edges[0].hwnd
	})
	procSendMessageW.Call(h, wmMouseMove, 1, 0) // dragging something past it
	time.Sleep(3 * dwellAtEdge)
	s.wait(func() {
		if len(s.desk.Open) != 0 {
			t.Error("a drag opened it")
		}
	})
	opened := false
	s.wait(func() {
		procSendMessageW.Call(h, wmMouseMove, 0, 0)
		if s.edge == nil || len(s.desk.Open) != 0 {
			t.Error("it opens at a touch, or doesn't wait there")
		}
		s.edgeHeld() // the timer's work: by then the real pointer has "left"
		if !s.desk.IsOpen(core.PanelDock) || s.desk.held() {
			t.Error("the dock didn't open, or took the keyboard")
		}
	})
	// The real pointer isn't on it: it goes again.
	eventually(t, "the dock goes", func() bool { s.wait(func() { opened = s.desk.IsOpen(core.PanelDock) }); return !opened })
}

// Something dragged to the edge is let go there: no move came before that would have said when the pointer leaves. The
// real pointer is elsewhere, so the dock has to go.
func TestDockGoesAfterTap(t *testing.T) {
	scene := func(_ core.Settings, sc core.Screen, st core.State, ui core.UI) core.Frame { // as style B: the edge stays
		f := core.Frame{HotEdges: []core.Edge{{Edge: "bottom", Panel: core.PanelDock, Span: core.Rect{X: 100, W: 400, H: 1}}},
			Surfaces: []core.Surface{{ID: "bar", R: core.Rect{X: 100, Y: 10, W: 200, H: 40}, Root: &core.Node{ID: "b", Mat: core.Glass, Radius: 20, R: core.Rect{W: 200, H: 40}}}}}
		if ui.IsOpen(core.PanelDock) {
			f.Surfaces = append(f.Surfaces, core.Surface{ID: "dock", R: core.Rect{X: 300, Y: 300, W: 200, H: 60}, Root: &core.Node{ID: "d", Mat: core.Glass, Radius: 30, R: core.Rect{W: 200, H: 60}}})
		}
		return f
	}
	s, err := Open(Options{Settings: core.Settings{Style: core.Bar}, Scene: scene, Host: &fakeHost{}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	open := func() (on bool) { s.wait(func() { on = s.desk.IsOpen(core.PanelDock) }); return on }
	away := false
	s.wait(func() { away = !s.over(s.cursor()) })
	if s.full || !away {
		t.Skip("a full-screen app is in front, or the pointer is on the test's shell")
	}
	for _, drag := range []bool{false, true} {
		s.wait(func() {
			if drag {
				procSendMessageW.Call(s.edges[0].hwnd, wmMouseMove, 1, 0)
			}
			procSendMessageW.Call(s.edges[0].hwnd, wmLButtonUp, 0, 0)
			if !s.desk.IsOpen(core.PanelDock) {
				t.Error("a tap at the edge doesn't open it")
			}
		})
		eventually(t, "the dock goes", func() bool { return !open() })
	}
	s.wait(func() { // what keeps it: its edge and itself, not the bar
		s.desk.open(core.PanelDock, true)
		s.update()
		mid := func(r core.Rect) core.Point { return core.Point{X: r.X + r.W/2, Y: r.Y + r.H/2} }
		if !s.holds(core.PanelDock, mid(s.surfaces["dock"].R)) || !s.holds(core.PanelDock, core.Point{X: 200, Y: s.env.screen().H - 0.5}) {
			t.Error("the pointer on the dock or at its edge doesn't keep it")
		}
		if p := mid(s.surfaces["bar"].R); !s.over(p) || s.holds(core.PanelDock, p) {
			t.Error("the pointer on the bar keeps the dock")
		}
		s.desk.closeAll()
	})
}

// One function of a batch loses the graphics device: the others still run, or Close would wait for ever.
func TestLostDeviceKeepsQueue(t *testing.T) {
	s := openSmall(t, &fakeHost{})
	started, goOn := make(chan struct{}), make(chan struct{})
	s.do(func() { close(started); <-goOn })
	<-started // what follows is one batch
	s.do(func() { panic(hresult{"BeginDraw", 0x887A0005}) })
	waited := make(chan bool, 1)
	go func() { waited <- s.wait(func() {}) }()
	for n := 0; n < 2; time.Sleep(time.Millisecond) {
		n = 0
		for w := s.todo.Load(); w != nil; w = w.next {
			n++
		}
	}
	closed := make(chan struct{})
	go func() { s.Close(); close(closed) }()
	for n := 0; n < 3; time.Sleep(time.Millisecond) {
		n = 0
		for w := s.todo.Load(); w != nil; w = w.next {
			n++
		}
	}
	close(goOn)
	for what, ok := range map[string]func() bool{
		"the one who waited": func() bool {
			select {
			case r := <-waited:
				return r
			case <-time.After(5 * time.Second):
				return false
			}
		},
		"Close": func() bool {
			select {
			case <-closed:
				return true
			case <-time.After(5 * time.Second):
				return false
			}
		},
	} {
		if !ok() {
			t.Fatalf("%s hangs", what)
		}
	}
}

// The hotkey while a full-screen app hides the shell brings it, instead of putting it away unseen.
func TestHotkeyWhileFull(t *testing.T) {
	s := openSmall(t, &fakeHost{})
	defer s.Close()
	s.wait(func() {
		s.full = true
		s.update()
		s.control(wmHotkey, 1, 0)
		if s.full || s.desk.Hidden || s.surfaces["dock"] == nil || s.surfaces["dock"].gone != 0 {
			t.Errorf("full %v, hidden %v", s.full, s.desk.Hidden)
		}
		front := fullScreenApp(s.env.mon)
		s.control(wmHotkey, 1, 0)
		if s.full != front || s.desk.Hidden == front || s.surfaces["dock"].gone == 0 {
			t.Errorf("the second press: full %v, hidden %v", s.full, s.desk.Hidden)
		}
	})
	if !s.Stats().Hidden {
		t.Error("not reported as hidden")
	}
}

// Muted speakers: the wheel starts from the level they go back to.
func TestWheelOnMuted(t *testing.T) {
	host := &fakeHost{st: core.State{Volume: core.Level{Value: 0.5, OK: true, Muted: true}}}
	s := openSmall(t, host)
	defer s.Close()
	s.wait(func() {
		s.full = false
		s.measuring++
		s.toggle(core.PanelLauncher)
		f := s.surfaces["launcher"]
		for _, p := range f.places {
			if p.Key == "sl" {
				s.pointer = core.Point{X: p.r.X + 20, Y: p.r.Y + 20}
			}
		}
		s.wheel(f, 1)
		if l := s.now().Volume; l.Value != 0.54 || l.Muted {
			t.Errorf("the slider is at %+v", l)
		}
	})
	eventually(t, "the volume is set", func() bool {
		host.mu.Lock()
		defer host.mu.Unlock()
		return len(host.acts) == 1 && host.acts[0].Kind == "volume" && host.acts[0].Value == 0.54
	})
}

// A notch down on a muted output changes nothing: any level it set would end the mute.
func TestWheelDownOnMuted(t *testing.T) {
	host := &fakeHost{st: core.State{Volume: core.Level{Value: 0.5, OK: true, Muted: true}}}
	s := openSmall(t, host)
	defer s.Close()
	s.wait(func() {
		s.full = false
		s.measuring++
		s.toggle(core.PanelLauncher)
		f := s.surfaces["launcher"]
		for _, p := range f.places {
			if p.Key == "sl" {
				s.pointer = core.Point{X: p.r.X + 20, Y: p.r.Y + 20}
			}
		}
		s.wheel(f, -1)
		if l := s.now().Volume; l.Value != 0.5 || !l.Muted {
			t.Errorf("the slider is at %+v", l)
		}
	})
	time.Sleep(200 * time.Millisecond)
	host.mu.Lock()
	defer host.mu.Unlock()
	if len(host.acts) != 0 {
		t.Errorf("the volume was set: %+v", host.acts)
	}
}

// The monitor can't do 0.53 and stays at 0.5. It has said so while the slider was held, and has nothing new to say later.
func TestHeldLevelEnds(t *testing.T) {
	// A real move of the pointer over the slider would drag it: the user's hand, or what keeps the PC from locking.
	var was struct{ x, y int32 }
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&was)))
	defer procSetCursorPos.Call(uintptr(was.x), uintptr(was.y))
	mon := readEnv(false).mon
	procSetCursorPos.Call(uintptr((mon.l+mon.r)/2+300), uintptr((mon.t+mon.b)/2))
	host := &fakeHost{st: core.State{Volume: core.Level{Value: 0.5, OK: true}}}
	s := openSmall(t, host)
	defer s.Close()
	at := func() (v float64) {
		s.wait(func() {
			for _, f := range s.surfaces {
				for _, it := range f.st.items {
					if it.Key == "sl.f" {
						v = it.Node.R.W / 180
					}
				}
			}
		})
		return v
	}
	s.wait(func() {
		s.full = false
		s.measuring++
		s.toggle(core.PanelLauncher)
		s.press, s.dragging = spot{"launcher", "sl"}, true
		s.setLevel("volume", 0.53)
	})
	host.change(func(st *core.State) { st.Volume.Value = 0.5 })
	time.Sleep(holdLevelFor + 300*time.Millisecond)
	if v := at(); v != 0.53 {
		t.Errorf("under the finger it goes to %v", v)
	}
	s.wait(func() { s.setLevel("volume", 0.53); s.press, s.dragging = spot{}, false; s.update() })
	if v := at(); v != 0.53 {
		t.Errorf("just let go it is at %v", v)
	}
	eventually(t, "the slider shows what the PC does", func() bool { return at() == 0.5 })
}

// A look at the screen that began before another ends after it: what it saw is old.
func TestSlowLookIsDropped(t *testing.T) {
	s := openSmall(t, &fakeHost{})
	defer s.Close()
	slow := make(chan struct{})
	var is, was screenEnv
	built := func() (e screenEnv) { s.wait(func() { e = s.env }); return e }
	s.wait(func() {
		is = s.env
		was = is
		was.dpi = is.dpi * 2
		s.readEnv = func(bool) screenEnv { <-slow; return was }
		s.lookAround()
		now := is
		now.dpi = is.dpi * 3 / 2
		s.readEnv = func(bool) screenEnv { return now }
		s.lookAround()
	})
	eventually(t, "the later look counts", func() bool { return built().dpi == is.dpi*3/2 })
	close(slow)
	time.Sleep(300 * time.Millisecond)
	if d := built().dpi; d != is.dpi*3/2 {
		t.Errorf("the earlier one came last, and the shell is made for %d dpi", d)
	}
}

// composing asks with a structure whose size Windows checks: wrong, and the display always counted as off.
func TestComposing(t *testing.T) {
	if platform.ScreenLocked() || !displayOn(t) {
		t.Skip("the PC is locked or the display is off")
	}
	if !composing() {
		t.Error("Windows draws frames, composing says it doesn't")
	}
}

// displayOn takes the time of a few of the display's frames: DwmFlush returns at once while it is off. It does too, for a few frames, when a
// busy PC makes up for a pause, and then the display is on: so it counts as off only when it seems so for a second.
func displayOn(t *testing.T) bool {
	t.Helper()
	took, failed := time.Duration(0), uint32(0)
	for begin := clock(); clock()-begin < time.Second; time.Sleep(20 * time.Millisecond) {
		procDwmFlush.Call()
		from := clock()
		failed = 0
		for range 5 {
			if hr, _, _ := procDwmFlush.Call(); int32(hr) < 0 {
				failed = uint32(hr)
			}
		}
		if took = clock() - from; failed == 0 && took > 5*time.Millisecond {
			return true
		}
	}
	t.Logf("the display seems to be off: 5 frames in %v, error %#x", took, failed)
	return false
}

// The pointer rests at the edge while the hotkey puts the shell away: Windows reports it as a move at the new edge, and the
// shell must not come back for it.
func TestRestingPointer(t *testing.T) {
	scene := func(_ core.Settings, _ core.Screen, _ core.State, ui core.UI) core.Frame {
		return core.Frame{HotEdges: []core.Edge{{Edge: "bottom", Span: core.Rect{X: 100, W: 400, H: 1}}}}
	}
	s, err := Open(Options{Settings: core.Settings{Style: core.Float}, Scene: scene, Host: &fakeHost{}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.wait(func() {
		if s.full = false; len(s.edges) == 0 {
			s.update()
		}
		e := s.edges[0]
		e.rested = true
		s.hide(true)
		s.atEdge(e, wmMouseMove, 0)
		if s.edge != nil {
			t.Error("a pointer that rests there counts as a touch")
		}
		s.atEdge(e, wmMouseLeave, 0)
		s.atEdge(e, wmMouseMove, 0)
		if s.edge != e {
			t.Error("it isn't noticed when it comes back")
		}
		s.edgeHeld()
		if s.desk.Hidden {
			t.Error("the edge doesn't bring the shell back")
		}
	})
}
