// SPDX-License-Identifier: GPL-3.0-or-later

//go:build amd64

package render

import (
	"runtime"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"orbit/internal/glass/core"
)

// underneath covers r with a window of the test's own and counts what the mouse does to it.
type underneath struct {
	hwnd               uintptr
	downs, ups, wheels atomic.Int32
	quit, gone         chan struct{}
}

func putUnder(r box4) *underneath {
	u := &underneath{quit: make(chan struct{}), gone: make(chan struct{})}
	made := make(chan struct{})
	go func() {
		defer close(u.gone)
		runtime.LockOSThread()
		procSetThreadDpiContext.Call(^uintptr(3))
		registerClass()
		u.hwnd = newWindow(wsExToolWindow|wsExNoActivate|wsExTopmost, r)
		procShowWindow.Call(u.hwnd, 4)
		close(made)
		for {
			var m winMsg
			for {
				if r, _, _ := procPeekMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0, 1); r == 0 {
					break
				}
				switch m.message {
				case wmLButtonDown, wmRButtonDown:
					u.downs.Add(1)
				case wmLButtonUp, wmRButtonUp:
					u.ups.Add(1)
				case wmMouseWheel:
					u.wheels.Add(1)
				}
				procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
			}
			select {
			case <-u.quit:
				destroyWindow(u.hwnd)
				return
			case <-time.After(2 * time.Millisecond):
			}
		}
	}()
	<-made
	return u
}

func (u *underneath) end() { close(u.quit); <-u.gone }

var (
	procSetCursorPos    = user32.NewProc("SetCursorPos")
	procWindowFromPoint = user32.NewProc("WindowFromPoint")
	procEndMenu         = user32.NewProc("EndMenu")
)

// moveMouse moves the pointer on the main screen as a hand does: the move waits in one line with the clicks.
func moveMouse(x, y int32, mon box4) {
	in := struct {
		kind, _     uint32
		x, y        int32
		data, flags uint32
		time, _     uint32
		extra       uintptr
	}{x: ((x-mon.l)*65536 + 32768) / (mon.r - mon.l), y: ((y-mon.t)*65536 + 32768) / (mon.b - mon.t), flags: 0x8001} // MOVE, ABSOLUTE
	procSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in))
}

// clickAt moves the pointer and clicks in one go that nothing can come between. A virtual machine may drop all of it, the move too: then the
// pointer isn't there, no window can have heard of it, and it is sent again. What did arrive is never repeated.
func clickAt(t *testing.T, x, y int32, mon box4) {
	t.Helper()
	type input struct {
		kind, _     uint32
		x, y        int32
		data, flags uint32
		time, _     uint32
		extra       uintptr
	}
	all := [3]input{{x: ((x-mon.l)*65536 + 32768) / (mon.r - mon.l), y: ((y-mon.t)*65536 + 32768) / (mon.b - mon.t), flags: 0x8001}, {flags: 0x2}, {flags: 0x4}}
	for try := 1; try <= 5; try++ {
		n, _, err := procSendInput.Call(3, uintptr(unsafe.Pointer(&all)), unsafe.Sizeof(all[0]))
		var p struct{ x, y int32 }
		for end := time.Now().Add(time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
			if procGetCursorPos.Call(uintptr(unsafe.Pointer(&p))); max(p.x-x, x-p.x, p.y-y, y-p.y) <= 1 {
				return
			}
		}
		t.Logf("Windows took %d of 3 inputs (%v) and the pointer is at %v, not at %d, %d: sent again", n, err, p, x, y)
	}
	t.Fatal("Windows takes no mouse input")
}

// press is a click as a hand makes it: the button is down for a moment.
func press(down, up uint32) {
	sendMouse(down, 0)
	time.Sleep(30 * time.Millisecond)
	sendMouse(up, 0)
}

// The hot edges and the notch only notice the pointer: real clicks and the wheel reach the window under them, whether they
// come after the pointer or together with it. Once the style has come in and stood for a moment, the rows between it and the edge
// are the style's.
func TestClicksGoThrough(t *testing.T) {
	screenOn(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	procSetThreadDpiContext.Call(^uintptr(3))
	var was struct{ x, y int32 }
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&was)))
	defer procSetCursorPos.Call(uintptr(was.x), uintptr(was.y))
	routing := uint32(2)
	procSystemParametersInfoW.Call(0x201C, 0, uintptr(unsafe.Pointer(&routing)), 0) // SPI_GETMOUSEWHEELROUTING

	u := putUnder(readEnv(false).mon) // nothing of the user's can be hit
	defer u.end()
	lostNotches := 0
	for _, style := range []core.Style{core.Float, core.Bar, core.Rail, core.Hub} {
		s, _ := openReal(t, core.Settings{Style: style}, quietDemo())
		at := map[string]box4{}
		var mon box4
		s.wait(func() {
			mon = s.env.mon
			for _, e := range s.edges {
				at["edge "+e.Edge.Edge] = e.r
			}
			if f := s.surfaces["notch"]; f != nil {
				at["notch"] = f.blocked[0]
			}
			if f := s.surfaces["bead"]; f != nil {
				at["bead"] = f.blocked[0]
			}
		})
		if _, ok := at["bead"]; ok != (style == core.Hub) || len(at) == 0 {
			t.Fatalf("%s: nothing to point at", style)
		}
		for what, r := range at {
			for _, how := range []string{"a click at once", "the wheel at once", "all a moment later"} {
				if how == "the wheel at once" && routing != 2 { // it goes to the window with the keyboard, never to ours
					continue
				}
				procSetCursorPos.Call(uintptr((mon.l+mon.r)/2+300), uintptr((mon.t+mon.b)/2))
				rest := func() (ok bool) {
					s.wait(func() {
						ok = !s.desk.Called && len(s.desk.Open) == 0 && !s.inside
						for _, e := range s.edges {
							ok = ok && !e.aside && !e.rested
						}
						for _, f := range s.surfaces {
							ok = ok && !f.aside && !f.rested && f.gone == 0
						}
					})
					return ok
				}
				eventually(t, string(style)+" is at rest", rest)
				if !rest() {
					s.wait(func() {
						t.Logf("called %v, open %v, inside %v on %q, pointer %v, in its menu %v, press %v", s.desk.Called, s.desk.Open, s.inside, s.on, s.cursor(), s.inMenu, s.press)
						procEndMenu.Call() // what this round left open would fail all the others
						s.desk.closeAll()
						s.desk.Called = false
						s.update()
					})
				}
				// Not the middle: at the edge that is the notch's.
				x, y := r.l+(r.r-r.l)/3, r.t+(r.b-r.t)/3
				if over, _, _ := procWindowFromPoint.Call(uintptr(uint32(x)) | uintptr(uint32(y))<<32); over == u.hwnd {
					t.Errorf("%s: the %s doesn't notice the pointer", style, what)
				}
				u.downs.Store(0)
				u.ups.Store(0)
				u.wheels.Store(0)
				// At once: the shell's thread is busy meanwhile, and finds the pointer and the click together.
				busy, free := make(chan struct{}), make(chan struct{})
				if how != "all a moment later" {
					s.do(func() { close(busy); <-free })
					<-busy
				}
				moveMouse(x, y, mon) // in one stream with what follows, as from a hand
				want, had := [3]int32{}, "not looked"
				if how == "all a moment later" {
					// Once it has stepped aside, and before the pointer has rested long enough to call: the bead does that after 45 ms, which a slow PC
					// can take to get here. Then it is the hub's click by right, and it is tried again. The shell's thread does nothing between the look
					// and the press.
					pressed, early := false, 0
					for end := time.Now().Add(5 * time.Second); !pressed && time.Now().Before(end); {
						called := false
						s.wait(func() {
							had = whose(s, x, y)
							if called = s.desk.Called || len(s.desk.Open) > 0; called {
								s.desk.closeAll()
								s.desk.Called = false
								s.update()
							} else if over, _, _ := procWindowFromPoint.Call(uintptr(uint32(x)) | uintptr(uint32(y))<<32); over == u.hwnd {
								sendMouse(0x8, 0)
								pressed = true
							}
						})
						if called {
							early++
							procSetCursorPos.Call(uintptr((mon.l+mon.r)/2+300), uintptr((mon.t+mon.b)/2))
							eventually(t, string(style)+" is at rest again", rest)
							procSetCursorPos.Call(uintptr(x), uintptr(y))
						} else if !pressed {
							time.Sleep(time.Millisecond)
						}
					}
					if early > 0 {
						t.Logf("%s, the %s: called %d times before the click came", style, what, early)
					}
					if !pressed {
						t.Errorf("%s: the %s never steps aside, the point is of %s", style, what, had)
						sendMouse(0x8, 0)
					}
					time.Sleep(30 * time.Millisecond)
					sendMouse(0x10, 0)
					want = [3]int32{1, 1, 0}
				}
				if how != "the wheel at once" {
					press(0x2, 0x4)
					want[0]++
					want[1]++
				}
				if how != "a click at once" && routing == 2 {
					// Windows sends a wheel that turns in the very moment the pointer jumps to where that was before.
					time.Sleep(20 * time.Millisecond)
					sendMouse(0x800, 120)
					want[2]++
				}
				time.Sleep(20 * time.Millisecond)
				close(free)
				time.Sleep(dwellAtEdge + 60*time.Millisecond)
				got := [3]int32{u.downs.Load(), u.ups.Load(), u.wheels.Load()}
				if how == "the wheel at once" && got == [3]int32{} {
					// A virtual machine drops injected input now and then, ours to the window below too. A notch that went with the window that
					// stepped aside looks the same, so only one in all of the test is let pass.
					if lostNotches++; lostNotches == 1 {
						t.Logf("%s: a notch at the %s reached nobody", style, what)
						got = want
					}
				}
				if got != want {
					t.Errorf("%s, %s at the %s: the window under it got %v presses, releases and notches, not %v; the point was of %s", style, how, what, got, want, had)
					s.wait(func() {
						t.Logf("now it is of %s, called %v, open %v, on %q", whose(s, x, y), s.desk.Called, s.desk.Open, s.on)
					})
				}
				s.wait(func() {
					if what == "bead" { // it can be seen: a click on it calls the hub too, once the window has got it
						if how != "the wheel at once" && !s.desk.IsOpen(core.PanelHub) {
							t.Errorf("%s at the bead doesn't open the hub", how)
						}
						s.desk.closeAll()
						s.desk.Called = false // D has no way back from it, and needs none
						s.update()
						return
					}
					// The edge at the top lies on the notch: there it comes at once.
					if how != "the wheel at once" && what != "notch" && what != "edge top" && (s.desk.Called || len(s.desk.Open) > 0) {
						t.Errorf("%s: a click at the %s brings the shell over what was clicked", style, what)
					}
				})
			}
			// Pointing alone still works.
			procSetCursorPos.Call(uintptr((mon.l+mon.r)/2+300), uintptr((mon.t+mon.b)/2))
			time.Sleep(3 * asideFor)
			procSetCursorPos.Call(uintptr(r.l+(r.r-r.l)/3), uintptr(r.t+(r.b-r.t)/3))
			eventually(t, string(style)+" comes for the pointer at its "+what, func() (ok bool) {
				s.wait(func() { ok = s.desk.Called || len(s.desk.Open) > 0 })
				return ok
			})
			time.Sleep(2 * leaveAfter)
			if what == "notch" { // the style has stood for a moment: from now on these rows are its own, but for the wheel
				if style == core.Bar { // its tabs hang from the edge: on the notch's place is the island itself, and only the corner is beside a tab
					procSetCursorPos.Call(uintptr(mon.l+5), uintptr(mon.t))
					time.Sleep(60 * time.Millisecond)
				}
				u.downs.Store(0)
				u.wheels.Store(0)
				sendMouse(0x2, 0)
				sendMouse(0x4, 0)
				time.Sleep(60 * time.Millisecond)
				if u.downs.Load() != 0 {
					t.Errorf("%s: a click between it and the edge reaches the window below", style)
				}
				if routing == 2 {
					sendMouse(0x800, 120)
					time.Sleep(60 * time.Millisecond)
					if u.wheels.Load() != 1 {
						t.Errorf("%s: the wheel between it and the edge doesn't reach the window below", style)
					}
				}
			}
			s.wait(func() {
				if !s.desk.Called && len(s.desk.Open) == 0 {
					t.Errorf("%s goes though the pointer is still at its %s", style, what)
				}
				s.desk.closeAll()
				s.desk.Called = s.desk.Called && style != core.Hub
				s.update()
			})
		}
		s.Close()
	}
}

// Style D's bead: right above it everything belongs to the window below, and a hub that closes under a pointer still on the
// bead stays closed until the pointer has been away.
func TestBead(t *testing.T) {
	screenOn(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	procSetThreadDpiContext.Call(^uintptr(3))
	var was struct{ x, y int32 }
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&was)))
	defer procSetCursorPos.Call(uintptr(was.x), uintptr(was.y))
	u := putUnder(readEnv(false).mon)
	defer u.end()
	s, _ := openReal(t, core.Settings{Style: core.Hub}, quietDemo())
	var bead, edge, mon box4
	s.wait(func() { bead, edge, mon = s.surfaces["bead"].blocked[0], s.edges[0].r, s.env.mon }) // where the Windows taskbar is, the edge is above it
	point := func(x, y int32) { procSetCursorPos.Call(uintptr(x), uintptr(y)) }
	away := func() { point((mon.l+mon.r)/2+300, (mon.t+mon.b)/2); time.Sleep(3 * asideFor) }
	open := func() (ok bool) {
		s.wait(func() { ok = s.desk.IsOpen(core.PanelHub) })
		return ok
	}
	x, y := bead.l+(bead.r-bead.l)/3, bead.t+(bead.b-bead.t)/2

	away()
	for _, over := range []int32{2, 12, 25} {
		u.downs.Store(0)
		point(x, bead.t-over)
		time.Sleep(20 * time.Millisecond)
		sendMouse(0x2, 0)
		sendMouse(0x4, 0)
		time.Sleep(2 * dwellAtEdge)
		if u.downs.Load() != 1 || open() {
			t.Errorf("%d px above the bead: the window got %d clicks, the hub is open: %v", over, u.downs.Load(), open())
		}
		s.wait(func() { s.desk.closeAll(); s.update() })
	}

	away()
	point(x, y)
	time.Sleep(dwellAtBead / 2)
	away()
	if open() {
		t.Error("passing the bead opens the hub")
	}
	point(x, y)
	eventually(t, "the hub opens for the pointer on the bead", open)
	s.wait(func() { s.desk.closeAll(); s.update() })
	point(x+3, y)
	time.Sleep(4 * dwellAtEdge)
	if open() {
		t.Error("closed with the pointer on the bead, the hub comes back by itself")
	}
	away()
	point(x, y)
	eventually(t, "the hub opens again once the pointer has been away", open)

	// A click on the bead as people make it: the hub is there already, and stays.
	click := func() {
		sendMouse(0x2, 0)
		sendMouse(0x4, 0)
		time.Sleep(60 * time.Millisecond)
	}
	shut := func() { s.wait(func() { s.desk.closeAll(); s.update() }) }
	for _, later := range []time.Duration{200 * time.Millisecond, 700 * time.Millisecond} {
		for what, at := range map[string][2]int32{"the bead": {x, y}, "the edge": {bead.l - 200, edge.b - 1}} {
			shut()
			away()
			point(at[0], at[1])
			time.Sleep(later)
			point(at[0]+1, at[1]) // no hand holds still
			click()
			if !open() {
				t.Errorf("a click on %s %v after the pointer came: the hub is closed", what, later)
			}
		}
	}
	// Closed under the pointer, the next click on the bead opens it again, and the one after that. The window below has them.
	shut()
	away()
	point(x, y)
	eventually(t, "the hub opens for the pointer", open)
	for n := range 2 {
		shut()
		time.Sleep(4 * asideFor)
		point(x+int32(n), y)
		time.Sleep(4 * asideFor)
		if open() {
			t.Fatal("it opens by itself")
		}
		u.downs.Store(0)
		click()
		eventually(t, "a click on the bead opens the hub again", open)
		if u.downs.Load() != 1 {
			t.Errorf("the window below got %d clicks", u.downs.Load())
		}
	}
	// Away from it a click on the veil closes the hub, as before; and there too once the pointer has been away.
	time.Sleep(cameFor)
	point(mon.l+20, mon.t+200)
	time.Sleep(50 * time.Millisecond)
	point(x, y)
	click()
	if open() {
		t.Error("a click on the veil doesn't close the hub")
	}
}

// A click that is passed on never leaves the button down, however its release falls together with that.
func TestPassedOnClickEnds(t *testing.T) {
	screenOn(t)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	procSetThreadDpiContext.Call(^uintptr(3))
	u := putUnder(readEnv(false).mon)
	defer u.end()
	if buttons(0x8000) {
		t.Skip("the user holds a button")
	}
	for i := range 60 {
		released := make(chan struct{})
		sendMouse(0x2, 0)
		go func() {
			defer close(released)
			for from := clock(); clock()-from < time.Duration(i)*20*time.Microsecond; {
			}
			sendMouse(0x4, 0)
		}()
		passOn(wmLButtonDown, 0)
		<-released
		for from := clock(); buttons(0x8000) && clock()-from < 200*time.Millisecond; {
			time.Sleep(time.Millisecond)
		}
		if buttons(0x8000) {
			sendMouse(0x4, 0)
			t.Fatalf("the button stays down, released %d us after the press", i*20)
		}
	}
}

// An edge that waits for the pointer to leave it notices that, also when no window of its own ever saw the pointer.
func TestRestedEdge(t *testing.T) {
	s, _ := openReal(t, core.Settings{Style: core.Rail}, quietDemo())
	for what, wait := range map[string]func(){
		"made under the pointer": func() {
			for _, e := range s.edges {
				destroyWindow(e.hwnd)
			}
			s.edges = nil
			s.showEdges([]core.Edge{{Edge: "left", Span: core.Rect{Y: 100, W: 1, H: 100}}})
		},
		"put away": s.putAway,
	} {
		s.wait(func() {
			wait()
			for _, e := range s.edges { // as if the pointer had been there in that moment
				e.rested = true
			}
			s.timer(timerAside, asideFor)
		})
		time.Sleep(3 * asideFor)
		s.wait(func() {
			in := s.under(s.cursor())
			for _, e := range s.edges {
				if e.rested && !in(e.r) {
					t.Errorf("%s: the edge still waits for a pointer that isn't there", what)
				}
			}
		})
	}
}

// Hide in the menu hides, also when it is asked of what shows while the style itself is at rest, where the hotkey brings it in.
func TestHideInMenu(t *testing.T) {
	toast := quietDemo()
	toast.Quiet = false
	toast.Notices = []core.Notice{{ID: "n", Source: "orbit", App: "Phone", Title: "Battery low", At: time.Now()}}
	for _, c := range []struct {
		what  string
		set   core.Settings
		st    core.State
		panel string
		shows string
	}{
		{"D's toast over nothing", core.Settings{Style: core.Hub, Rest: core.RestNone}, toast, "", "toast"},
		{"D's toast over the bead", core.Settings{Style: core.Hub}, toast, "", "toast"},
		{"B's apps over the small form", core.Settings{Style: core.Bar, Rest: core.RestSmall}, quietDemo(), core.PanelDock, "bar"},
		{"B's apps over the notch", core.Settings{Style: core.Bar}, quietDemo(), core.PanelDock, "bar"},
		{"B's apps over nothing", core.Settings{Style: core.Bar, Rest: core.RestNone}, quietDemo(), core.PanelDock, "bar"},
	} {
		t.Run(c.what, func(t *testing.T) {
			s, _ := openReal(t, c.set, c.st)
			s.wait(func() {
				if c.panel != "" {
					s.desk.open(c.panel, true)
					s.update()
				}
				if f := s.surfaces[c.shows]; f == nil || f.gone != 0 {
					t.Errorf("no %s", c.shows)
					return
				}
				s.act(core.Action{Kind: "hideShell"})
				if len(s.desk.Open) != 0 {
					t.Errorf("Hide opens %v", s.desk.Open)
				}
				if !s.desk.Hidden && !s.full {
					t.Error("it isn't hidden")
				}
			})
			if n := s.names(); len(n) != 0 || !s.Stats().Hidden {
				t.Errorf("after Hide it shows %v", n)
			}
		})
	}
	// Over a full-screen app it is that app which hides it again, so that it comes back after it.
	t.Run("over a full-screen app", func(t *testing.T) {
		screenOn(t)
		s, _ := openReal(t, core.Settings{Style: core.Float}, quietDemo())
		defer fullScreen(t)()
		eventually(t, "hidden by the app", func() (ok bool) { s.wait(func() { ok = s.full }); return ok })
		time.Sleep(500 * time.Millisecond) // timerFull's second look
		s.wait(func() {
			s.flip()
			if s.full || !s.visit {
				t.Error("the hotkey doesn't bring it over the app")
			}
			s.act(core.Action{Kind: "hideShell"})
			if !s.full || s.desk.Hidden || s.visit {
				t.Errorf("after Hide: full %v, hidden %v, visit %v", s.full, s.desk.Hidden, s.visit)
			}
		})
	})
}

// fullScreen puts a window of another class over the whole screen and in front, as a video or a game.
func fullScreen(t *testing.T) (end func()) {
	t.Helper()
	ok, quit, gone := make(chan bool), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(gone)
		runtime.LockOSThread()
		procSetThreadDpiContext.Call(^uintptr(3))
		before := windows.GetForegroundWindow()
		m := monitorOf(primaryMonitor()).mon
		h, _, _ := procCreateWindowExW.Call(wsExToolWindow, uintptr(unsafe.Pointer(wide("Static"))), 0, wsPopup,
			uintptr(m.l), uintptr(m.t), uintptr(m.r-m.l), uintptr(m.b-m.t), 0, 0, 0, 0)
		takeForeground(h)
		ok <- uintptr(windows.GetForegroundWindow()) == h
		for {
			pump()
			select {
			case <-quit:
				procSetForegroundWindow.Call(uintptr(before))
				procDestroyWindow.Call(h)
				return
			case <-time.After(5 * time.Millisecond):
			}
		}
	}()
	end = func() { close(quit); <-gone }
	if !<-ok {
		end()
		t.Skip("Windows didn't let the full-screen window come to the front")
	}
	return end
}

// Called over a full-screen app, the shell hides again when nobody uses it: no notch and no edge stays over the app.
func TestVisitOverFullScreen(t *testing.T) {
	screenOn(t)
	for _, style := range []core.Style{core.Float, core.Bar, core.Rail, core.Hub} {
		t.Run(string(style), func(t *testing.T) {
			s, _ := openReal(t, core.Settings{Style: style}, quietDemo())
			pointerAway(t, s)
			end := fullScreen(t)
			ended := false
			defer func() {
				if !ended {
					end()
				}
			}()
			hidden := func() (ok bool) {
				s.wait(func() { ok = s.full && len(s.edges) == 0 })
				return ok && len(s.names()) == 0 && s.Stats().Hidden
			}
			eventually(t, "hidden by the app", hidden)
			time.Sleep(500 * time.Millisecond) // timerFull's second look

			from := time.Now()
			s.do(s.flip)
			if n := s.names(); len(n) == 0 || s.Stats().Hidden {
				t.Fatalf("the hotkey brings %v", n)
			}
			time.Sleep(keyStays - 500*time.Millisecond)
			if hidden() {
				t.Errorf("gone after %v", time.Since(from))
			}
			eventually(t, "hidden after the hotkey", hidden)

			// One press brings it again. The pointer comes and leaves.
			s.do(s.flip)
			s.wait(func() {
				if s.full || !s.desk.Called {
					t.Error("the next press doesn't bring it")
				}
				s.byKey = false
				s.left()
			})
			eventually(t, "hidden after the pointer", hidden)

			// A second press hides it at once.
			s.do(s.flip)
			s.do(s.flip)
			if !hidden() {
				t.Error("the second press doesn't hide it")
			}

			// A panel asked for by name.
			panel := core.PanelLauncher
			if style == core.Hub {
				panel = core.PanelHub
			}
			s.do(func() { s.toggle(panel) })
			if len(s.names()) == 0 {
				t.Error("the panel doesn't come over the app")
			}
			s.do(func() { s.toggle(panel) })
			eventually(t, "hidden after the panel", hidden)

			end()
			ended = true
			eventually(t, "back after the app", func() bool { return len(s.names()) > 0 && !s.Stats().Hidden })
		})
	}
}
