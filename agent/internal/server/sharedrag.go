// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"time"

	"orbit/internal/auth"
	"orbit/internal/model"
	"orbit/internal/platform"
	"orbit/internal/sharemouse"
)

// Dragged files cross with the mouse (PROTOCOL 51.9): drag files to the side of the screen that leads to another PC,
// keep going, and let go over a folder or a program there.
//
// The PC the mouse leaves (a Mac for now: it can read what a drag carries):
//
//   - The edge watcher asks shareDragWatch whether the held button drags files. If so the mouse crosses with the
//     button held (sharemouse.DragTaker), which a held button otherwise never does.
//   - The "enter" line says "drag". The drag ends here as Esc ends it, so nothing is dropped on this PC when the
//     button comes up over there, and the files are uploaded like copied ones (sharefiles.go) with "drag" in the put.
//
// The PC the mouse arrives on:
//
//   - Until the files are there the left button that PC holds isn't pressed here: it would press on whatever lies
//     at the side of the screen.
//   - The files arrived and the button is still held: they go under the pointer as a real drag (Windows:
//     platform.ShareDragBegin) and the button is pressed on them. From then on the PC's own movement drags them, and
//     its button coming up drops them.
//   - The button came up first (a big file, a quick hand): the drop is played where it came up, if the same window
//     still lies there and not too long passed.
//   - Anything else (this PC can't hold a drag, the person clicked on meanwhile): the files go on the clipboard and a
//     note says so.
//
// The way back: files dragged on the PC the mouse is on, back to the PC it belongs to (that PC's "enter" says
// shareHelloDragBack, and it can start a drag under its own pointer: a Mac, platform.ShareDragHere).
//
//   - The sharing PC holds the pointer at the side while a button is held over here. With the left one held there,
//     this PC looks under the pointer for a drag of files (Windows: platform.ShareDropProbeAt, nudging the pointer
//     a pixel so the drag notices the new window). Found, it says "drag" with ok; the button coming up says it
//     without.
//   - Told so, the sharing PC's machine lets the held button through the side that leads home
//     (sharemouse.DragBacker): "leave" says "drag", this PC ends its own drag with Esc and sends the files after
//     the mouse like copied ones, with "drag" in the put.
//   - The sharing PC, its button still held, starts a drag of them under its pointer; its button coming up drops
//     them. Its button came up first, or the drag couldn't start: they go on its clipboard and a note says so.

const (
	shareHelloDrag     = 2 // "hello" v from this version on: "enter" with "drag" is understood
	shareHelloDragBack = 3 // "enter" v from this version on: files dragged here may go back with the mouse
	// shareDragMax: what one drag carries. Someone dragged these on purpose, so much more than a crossing's copy.
	shareDragMax = 8 << 30
	// shareDragIdle: how often the drag pasteboard's counter is read while no button is held.
	shareDragIdle = 250 * time.Millisecond
	// shareDragLate: files arriving this long after the button came up are still dropped where it did.
	shareDragLate = 30 * time.Second
	// shareDragArmWait: how long the files' window may take to be under the pointer.
	shareDragArmWait = 2 * time.Second
)

// The operating system's part; tests replace these.
var (
	shareDragSeq    = platform.DragSeq
	shareDragFiles  = platform.DragFiles
	shareDragCancel = platform.ShareDragCancel
	shareDragCan    = platform.ShareDragSupported
	shareDragBegin  = platform.ShareDragBegin
	shareWindowAt   = platform.ShareWindowAt
	shareDragSleep  = time.Sleep
	shareDropProbe  = platform.ShareDropProbeAt
	shareDragHere   = platform.ShareDragHere
)

// ---- the PC the mouse leaves ----------------------------------------------------------------------------------

// shareDragWatch tells the edge watcher whether the button held now drags files. The drag pasteboard keeps the last
// drag's files after it ended, so only its counter moving since the button went down says a drag began with this
// press. One goroutine uses it (the watcher).
type shareDragWatch struct {
	was   bool      // a button was held at the last sample
	upSeq int       // the counter while none was held
	upAt  time.Time // when it was read
	seq   int       // the counter paths was read at
	paths []string
}

// sample: the files being dragged (nil: none). near: the pointer is by a side that leads somewhere, the only place
// the answer matters (the counter is read every sample there).
func (d *shareDragWatch) sample(buttons, near bool, now time.Time) []string {
	if !buttons {
		if d.was || now.Sub(d.upAt) >= shareDragIdle {
			d.upSeq, d.upAt = shareDragSeq(), now
		}
		d.was, d.paths, d.seq = false, nil, d.upSeq
		return nil
	}
	d.was = true
	if !near {
		return nil
	}
	seq := shareDragSeq()
	if seq < 0 || seq == d.upSeq {
		return nil
	}
	if seq != d.seq {
		d.seq, d.paths = seq, shareDragFiles()
	}
	return d.paths
}

var shareDragHeld sync.Map // *Server → []string: the files the edge watcher last saw dragged

// shareDragSeen notes what the edge watcher saw dragged, for the link that takes the crossing.
func (s *Server) shareDragSeen(paths []string) { shareDragHeld.Store(s, paths) }

// shareDragPaths is the files being dragged as the mouse crosses.
func (s *Server) shareDragPaths() []string {
	v, _ := shareDragHeld.Load(s)
	paths, _ := v.([]string)
	return paths
}

// shareDragOut sends the dragged files after the mouse to dev, which holds them under it.
func (s *Server) shareDragOut(dev model.Device, paths []string) {
	shareDragCancel() // the drag ends here; over there it begins when the files arrived
	ctx, cancel := context.WithTimeout(context.Background(), shareFilesTimeout)
	defer cancel()
	start := time.Now()
	n, total, names, err := s.shareFilesSend(ctx, dev, paths, shareDragMax, shareDragMax, true)
	var big errShareBig
	switch {
	case errors.As(err, &big):
		logf("sharemouse: the dragged files stay here: %v", err)
		s.notify(platform.Note{Title: "Too much to drag to " + dev.Name, Silent: true,
			Text: fmt.Sprintf("That is %s. A drag between PCs carries up to %s.", humanSize(big.total), humanSize(big.limit))})
	case err != nil:
		logf("sharemouse: the dragged files didn't reach %s: %v", dev.Name, err)
		s.notify(platform.Note{Title: "The files didn't reach " + dev.Name, Silent: true,
			Text: fmt.Sprintf("%s (%v)", shareFilesNames(pathNames(paths)), err)})
	default:
		logf("sharemouse: %d dragged file(s) (%s: %s) reached %s after %s", n, humanSize(total), shareFilesNames(names), dev.Name,
			time.Since(start).Round(time.Millisecond))
	}
}

// pathNames is the last element of each path.
func pathNames(paths []string) []string {
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		out = append(out, filepath.Base(p))
	}
	return out
}

// ---- the PC the mouse arrives on ------------------------------------------------------------------------------

// shareDragIn is what a session knows about files its PC's mouse brought along (under the session's mu).
type shareDragIn struct {
	wait bool // the mouse came holding files that aren't here yet: its left button isn't pressed here meanwhile
	held bool // … and that PC still holds the button
	// The button came up before the files arrived: when, where (this desktop's pixels) and over which window.
	upAt     time.Time
	upX, upY int
	upWin    uintptr
	on       bool // the files are under the mouse now, as a drag
}

// dragArrive starts a visit: drag says the mouse comes holding files.
func (in *shareInSession) dragArrive(drag bool) {
	in.mu.Lock()
	in.drag = shareDragIn{wait: drag, held: drag}
	in.mu.Unlock()
}

// dragWaits: that PC holds, or held, files that aren't here yet.
func (in *shareInSession) dragWaits() bool {
	in.mu.Lock()
	defer in.mu.Unlock()
	return in.drag.wait
}

// button is the buttons to press here for b, the ones that PC holds with the pointer at desktop pixel (x, y): while
// the files are on their way its left button waits.
func (d *shareDragIn) button(x, y int, b uint8, now time.Time) uint8 {
	if !d.wait {
		return b
	}
	switch left := b&1 != 0; {
	case !left && d.held: // let go before the files arrived
		d.held, d.upAt, d.upX, d.upY, d.upWin = false, now, x, y, shareWindowAt(x, y)
	case left && !d.held: // pressed again: the person went on working, and the files won't be dropped under them
		d.wait = false
		return b
	}
	return b &^ 1
}

// shareDragTake holds paths under the mouse p's PC has here, as a drag, or plays the drop where that PC's button
// came up meanwhile; false when neither can be (the caller puts the files on the clipboard).
func (s *Server) shareDragTake(p *auth.Peer, paths []string) bool {
	st := s.smState()
	st.mu.Lock()
	in := st.ins[p.DeviceID]
	st.mu.Unlock()
	if in == nil || !in.entered.Load() {
		return false
	}
	in.imu.Lock() // that PC's positions wait: the pointer stays where the files' window goes
	defer in.imu.Unlock()
	in.mu.Lock()
	d := in.drag
	in.mu.Unlock()
	giveUp := func(why string) bool {
		in.mu.Lock()
		in.drag.wait = false
		in.mu.Unlock()
		logf("sharemouse: %s's dragged files go on the clipboard: %s", p.Name, why)
		return false
	}
	o, _ := in.desk()
	switch {
	case !d.wait:
		return giveUp("the mouse isn't holding them any more")
	case !shareDragCan():
		return giveUp("this PC can't hold files under another PC's mouse")
	case !d.held && s.now().Sub(d.upAt) > shareDragLate:
		return giveUp("the button came up too long ago")
	case !d.held && (d.upWin == 0 || shareWindowAt(d.upX, d.upY) != d.upWin):
		return giveUp("another window lies where the button came up")
	}
	late := !d.held
	if late { // back to where the button came up
		in.inject(in.pos(d.upX-o.X, d.upY-o.Y, 0))
		shareDragSleep(30 * time.Millisecond)
	}
	drag, err := shareDragBegin(paths)
	if err != nil {
		return giveUp(err.Error())
	}
	select {
	case <-drag.Armed:
	case <-drag.Done:
		return giveUp(fmt.Sprint(drag.Err))
	case <-time.After(shareDragArmWait):
		return giveUp("the files' window didn't come up")
	}
	in.mu.Lock()
	in.drag.wait, in.drag.on = false, true
	in.buttons |= 1 // pressed here now: that PC's button coming up lets go
	in.mu.Unlock()
	in.inject(nil, []platform.InputEvent{{Kind: "down", Button: "left"}})
	go func() {
		<-drag.Done
		in.mu.Lock()
		in.drag.on = false
		in.mu.Unlock()
		switch {
		case drag.Err != nil:
			logf("sharemouse: %s's dragged files: %v", p.Name, drag.Err)
		case drag.Dropped:
			logf("sharemouse: %s's %d dragged file(s) or folder(s) were dropped and taken", p.Name, len(paths))
		default:
			logf("sharemouse: %s's dragged files were let go where nothing takes them, or Esc was pressed", p.Name)
		}
	}()
	if !late {
		logf("sharemouse: %s's %d file(s) or folder(s) are under the mouse", p.Name, len(paths))
		return true
	}
	// Play the drop: the drag has to see the pointer move over its target before the button comes up.
	logf("sharemouse: %s's %d file(s) or folder(s) arrived after the button came up: dropping them where it did", p.Name, len(paths))
	shareDragSleep(120 * time.Millisecond)
	in.inject(in.pos(d.upX-o.X+6, d.upY-o.Y+6, 1))
	shareDragSleep(60 * time.Millisecond)
	in.inject(in.pos(d.upX-o.X, d.upY-o.Y, 1))
	shareDragSleep(150 * time.Millisecond)
	in.inject(in.pos(d.upX-o.X, d.upY-o.Y, 0))
	select {
	case <-drag.Done:
	case <-time.After(3 * time.Second):
	}
	return true
}

// ---- the way back ---------------------------------------------------------------------------------------------

// shareDragOut is what a session knows about files dragged here that may go back with that PC's mouse (under the
// session's mu).
type shareDragOut struct {
	tried bool                     // looked under the pointer while it is at this side with this press
	probe *platform.ShareDropProbe // looking now
	paths []string                 // the files the held button drags ("drag" with ok was said)
}

// deskSide is whether desktop pixel (x, y) (from the desktop's corner) lies on a side of this PC's desktop, and the
// way into it from there.
func deskSide(o sharemouse.Point, mons []platform.Monitor, x, y int) (side bool, ix, iy int) {
	w, h := 0, 0
	for _, m := range mons {
		w, h = max(w, m.X+m.Width-o.X), max(h, m.Y+m.Height-o.Y)
	}
	switch {
	case w == 0 || h == 0:
		return false, 0, 0
	case x <= 0:
		ix = 1
	case x >= w-1:
		ix = -1
	}
	switch {
	case y <= 0:
		iy = 1
	case y >= h-1:
		iy = -1
	}
	return ix != 0 || iy != 0, ix, iy
}

// dragOutSee follows that PC's buttons and pointer (x, y: this desktop's pixels from its corner): with the left
// button held at a side of the screen it looks for a drag of files under the pointer, and says what it found.
func (in *shareInSession) dragOutSee(x, y int, b uint8) {
	o, mons := in.desk()
	in.mu.Lock()
	if b&1 == 0 { // let go: whatever was dragged was dropped here
		out := in.out
		in.out = shareDragOut{}
		in.mu.Unlock()
		if out.probe != nil {
			out.probe.Close()
		}
		if out.paths != nil {
			in.write(shareLine{T: "drag"})
		}
		return
	}
	if in.backV < shareHelloDragBack || in.drag.on || in.out.paths != nil || in.out.probe != nil {
		in.mu.Unlock()
		return
	}
	side, ix, iy := deskSide(o, mons, x, y)
	if !side || in.out.tried {
		in.out.tried = in.out.tried && side
		in.mu.Unlock()
		return
	}
	in.out.tried = true
	in.mu.Unlock()
	probe, err := shareDropProbe(o.X+x, o.Y+y)
	if err != nil {
		if !errors.Is(err, platform.ErrUnsupported) {
			logf("sharemouse: couldn't look for dragged files at the side: %v", err)
		}
		return
	}
	in.mu.Lock()
	in.out.probe = probe
	in.mu.Unlock()
	go in.dragOutWatch(probe, x, y, ix, iy, b)
}

// dragOutWatch nudges the pointer a pixel in and back, so a drag under way notices the probe's window, and waits
// for what it finds.
func (in *shareInSession) dragOutWatch(probe *platform.ShareDropProbe, x, y, ix, iy int, b uint8) {
	in.imu.Lock()
	in.inject(in.pos(x+ix, y+iy, b))
	shareDragSleep(20 * time.Millisecond)
	in.inject(in.pos(x, y, b))
	in.imu.Unlock()
	var paths []string
	select {
	case paths = <-probe.Files:
	case <-probe.Done:
		select {
		case paths = <-probe.Files:
		default:
		}
	}
	in.mu.Lock()
	mine := in.out.probe == probe
	if mine {
		in.out.probe = nil
		if len(paths) > 0 {
			in.out.paths = paths
		}
	}
	in.mu.Unlock()
	if mine && len(paths) > 0 {
		in.write(shareLine{T: "drag", OK: true})
		logf("sharemouse: %s's mouse drags %d file(s) or folder(s) at the side: they go along if it goes back (%s)",
			in.p.Name, len(paths), shareFilesNames(pathNames(paths)))
	}
}

// shareAwayDrag: dev, which this PC's mouse is on, says whether the left button held there drags files.
func (s *Server) shareAwayDrag(dev model.Device, ok bool) {
	s.smState().m.AwayDrag(dev.ID, ok)
	if ok {
		logf("sharemouse: %s says the held button drags files there: they come along if the mouse comes back", dev.Name)
	}
}

type shareBackWait struct {
	dev string
	at  time.Time
}

var shareDragBack sync.Map // *Server → shareBackWait: the mouse came home holding files dev sends after it

// shareDragBackWait notes that the mouse came home from dev holding files dev sends after it.
func (s *Server) shareDragBackWait(dev string) { shareDragBack.Store(s, shareBackWait{dev, s.now()}) }

// shareDragHome holds paths, which p sent after this PC's mouse came home holding them, under the pointer as a
// drag; false when it can't (the caller puts them on the clipboard).
func (s *Server) shareDragHome(p *auth.Peer, paths []string) bool {
	v, ok := shareDragBack.Load(s)
	w, _ := v.(shareBackWait)
	if !ok || w.dev != p.DeviceID {
		return false
	}
	shareDragBack.Delete(s)
	if s.now().Sub(w.at) > shareDragLate {
		logf("sharemouse: %s's dragged files go on the clipboard: they came too long after the mouse", p.Name)
		return false
	}
	if err := shareDragHere(paths); err != nil {
		logf("sharemouse: %s's dragged files go on the clipboard: %v", p.Name, err)
		return false
	}
	logf("sharemouse: %d file(s) or folder(s) dragged on %s are under the mouse here", len(paths), p.Name)
	return true
}
