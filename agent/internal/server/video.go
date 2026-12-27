// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"image"
	"io"
	"math"
	"net/http"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"orbit/internal/platform"
)

// Video screen stream (PROTOCOL 20.6): the desktop (or one window on it) as H.264 from the PC's own encoder, only
// when something changed, paced by the viewer's acks so frames never queue up on a slow path. The pointer is sent
// as its own record: the viewer shows one pointer, its own, shaped like this PC's.

const (
	videoType = "application/x-orbit-video"

	recKeep, recConfig, recFrame, recCursor, recInfo = 0, 1, 2, 3, 4

	videoRefines  = 3                       // re-encodes of a still picture after a change (sharper text)
	videoMaxSide  = 4096                    // H.264 encoders' limit
	swMaxPixels   = 1920 * 1088             // Microsoft's software encoder can't keep up beyond 1080p
	minKbps       = 300                     // rate control floor
	maxKbpsLimit  = 50000                   // what a viewer may ask for
	resizeSettle  = 150 * time.Millisecond  // a window's size must hold this long before the encoder follows it
	videoMaxWait  = 50 * time.Millisecond   // longest capture wait: controls and the cursor are looked at this often
	slowWrite     = 100 * time.Millisecond  // a write blocked this long counts as congestion
	ackTimeout    = 2 * time.Second         // no acks for this long while frames are out: the viewer doesn't ack
	congestionCut = 500 * time.Millisecond  // at most one bitrate cut per this
	calmRaise     = 1500 * time.Millisecond // this long without a late frame raises the bitrate
	autoStart     = 3000                    // kbps an adaptive stream starts at (a relayed tailnet path carries a few Mbit/s)
)

// Stream pacing; tests shorten them.
var (
	videoKeep   = 2 * time.Second
	videoRefine = 100 * time.Millisecond
)

// VideoScreen is the capture side of the video stream and window sharing; platformScreen implements it on Windows
// and macOS, tests replace it.
type VideoScreen interface {
	VideoOK() bool
	OpenDuplicator(m platform.Monitor) (platform.Duplicator, error)
	OpenH264(o platform.EncoderOptions) (platform.VideoEncoder, error)
	Windows() ([]platform.WindowInfo, error)
	WindowState(id uint64) (r image.Rectangle, minimized, ok bool)
	WindowTitle(id uint64) string
	FocusWindow(id uint64) error
	IsFrontWindow(id uint64) bool
	FitWindow(id uint64, w, h int) (restore func(), err error)
	WorkArea(m platform.Monitor) image.Rectangle
	Cursor(prev uintptr) platform.Cursor
}

func (platformScreen) VideoOK() bool { return runtime.GOOS == "windows" || runtime.GOOS == "darwin" }
func (platformScreen) OpenDuplicator(m platform.Monitor) (platform.Duplicator, error) {
	return platform.OpenDuplicator(m)
}
func (platformScreen) OpenH264(o platform.EncoderOptions) (platform.VideoEncoder, error) {
	return platform.OpenH264(o)
}
func (platformScreen) Windows() ([]platform.WindowInfo, error) { return platform.ListWindows() }
func (platformScreen) WindowState(id uint64) (image.Rectangle, bool, bool) {
	return platform.WindowState(id)
}
func (platformScreen) WindowTitle(id uint64) string { return platform.WindowTitle(id) }
func (platformScreen) FocusWindow(id uint64) error  { return platform.FocusWindow(id) }
func (platformScreen) IsFrontWindow(id uint64) bool { return platform.IsFrontWindow(id) }
func (platformScreen) FitWindow(id uint64, w, h int) (func(), error) {
	return platform.FitWindow(id, w, h)
}
func (platformScreen) WorkArea(m platform.Monitor) image.Rectangle { return platform.WorkArea(m) }
func (platformScreen) Cursor(prev uintptr) platform.Cursor         { return platform.CursorNow(prev) }

// videoScreen is the video capture side when this PC can stream video.
func (s *Server) videoScreen() (VideoScreen, bool) {
	vs, ok := s.opt.Screen.(VideoScreen)
	return vs, ok && !s.opt.Demo && vs.VideoOK()
}

// ---- viewer requests ---------------------------------------------------------------------------------------

// videoCtl carries a viewer's requests (ack, idr, rate, target, fit) to its session's running video stream.
type videoCtl struct {
	mu     sync.Mutex
	rate   *videoRate
	target *videoTarget
	fit    [2]int
	idr    bool
	acks   chan videoAck

	blocked atomic.Int64 // UnixNano of the last input the OS refused (an admin window in front); see second
	held    atomic.Int64 // UnixNano of the last input refused because a program holds the pointer (a game); see second
}

type videoAck struct {
	ms uint32
	at time.Time
}

type videoRate struct {
	fps, kbps int
	auto      bool
	scale     float64
}

type videoTarget struct {
	monitor int
	window  uint64
	work    bool
}

func newVideoCtl() *videoCtl { return &videoCtl{acks: make(chan videoAck, 64)} }

func (c *videoCtl) ack(ms uint32, at time.Time) {
	select {
	case c.acks <- videoAck{ms, at}:
	default: // the stream is behind on acks; a later one says as much
	}
}

// take returns and clears the pending requests.
func (c *videoCtl) take() (rate *videoRate, target *videoTarget, fit [2]int, idr bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	rate, target, fit, idr = c.rate, c.target, c.fit, c.idr
	c.rate, c.target, c.fit, c.idr = nil, nil, [2]int{}, false
	return
}

// ---- rate control ------------------------------------------------------------------------------------------

// rateCtl keeps the delay even on a slow or relayed path (PROTOCOL 20.6 Rate control). The viewer acks every frame
// as it arrives; frames out but not acked are what sits in the path. A new frame is only captured while that is
// under one round trip plus extraDelay worth of what the path delivers (and the oldest frame isn't overdue) — so
// frames are skipped, never queued. Frames that overstay cut the bitrate to what the path delivered; calm raises it.
// Pure: the stream feeds it the clock.
type rateCtl struct {
	auto      bool
	kbps, max int
	sent      []sentFrame   // not acked yet, oldest first
	inflight  int           // their bytes
	acked     bool          // the viewer acks (false until its first ack)
	ackless   bool          // it didn't ack within ackGrace: don't wait for acks
	first     time.Time     // the first frame out
	rtt       minWindow     // round trips of small frames (no queue, no long transmission in them)
	lat       time.Duration // capture → ack of the latest acked frame
	win       time.Time     // the delivery window's start
	winBytes  int           // bytes acked in it
	deliv     int           // kbps the path delivered in the last window
	calm, cut time.Time     // since when no frame was late; the last cut
	late      bool          // a frame overstayed limit (or a write blocked) since the last tick
	held      time.Time     // the last frame held back because enough bytes were out
	drain     time.Time     // the last time the path was let run empty to measure the round trip
	draining  bool
	clean     bool // rtt has a sample from a frame with little ahead of it
}

type sentFrame struct {
	ms    uint32
	at    time.Time
	bytes int
	ahead int // bytes still out when it was sent
}

// minWindow is the lowest sample of the last 5–10 s.
type minWindow struct {
	cur, prev time.Duration
	at        time.Time
}

func (m *minWindow) add(v time.Duration, now time.Time) {
	if now.Sub(m.at) >= 5*time.Second {
		m.prev, m.cur, m.at = m.cur, 0, now
	}
	if m.cur == 0 || v < m.cur {
		m.cur = v
	}
}

func (m *minWindow) get() time.Duration {
	switch {
	case m.prev == 0:
		return m.cur
	case m.cur == 0:
		return m.prev
	}
	return min(m.cur, m.prev)
}

const (
	maxUnacked = 240
	ackGrace   = 3 * time.Second        // a viewer that hasn't acked by then never will (an older one)
	extraDelay = 60 * time.Millisecond  // queueing allowed on top of the best round trip
	minFlight  = 24 << 10               // bytes always allowed out (one ordinary frame)
	delivWin   = 500 * time.Millisecond // delivery rate window
	drainEvery = 10 * time.Second       // let the path run empty this often to see the real round trip
)

func newRateCtl(kbps int, auto bool, now time.Time) rateCtl {
	r := rateCtl{calm: now, win: now, drain: now}
	r.setRate(kbps, auto)
	return r
}

// setRate: a fixed kbps, or (auto) up to 1.5 × kbps, starting low and climbing while the path keeps up.
func (r *rateCtl) setRate(kbps int, auto bool) {
	r.auto, r.kbps, r.max = auto, kbps, kbps
	if auto {
		r.kbps, r.max = min(kbps, autoStart), min(kbps*3/2, maxKbpsLimit)
	}
}

func (r *rateCtl) sentFrame(ms uint32, at time.Time, n int) {
	if r.first.IsZero() {
		r.first = at
	}
	if len(r.sent) >= maxUnacked {
		r.inflight -= r.sent[0].bytes
		r.sent = r.sent[1:]
	}
	r.sent = append(r.sent, sentFrame{ms, at, n, r.inflight})
	r.inflight += n
}

// ack: the viewer got frame ms (and so every frame before it) at at.
func (r *rateCtl) ack(ms uint32, at time.Time) {
	n := 0
	for n < len(r.sent) && int32(r.sent[n].ms-ms) <= 0 {
		f := r.sent[n]
		r.inflight -= f.bytes
		r.winBytes += f.bytes
		if f.ahead <= minFlight/2 && (f.bytes <= minFlight/2 || r.deliv > 0) { // a clean round trip, less its own transmission
			rt := at.Sub(f.at)
			if r.deliv > 0 {
				rt = max(rt/2, rt-time.Duration(int64(f.bytes)*8*int64(time.Millisecond)/int64(r.deliv)))
			}
			r.rtt.add(rt, at)
			r.clean = true
		}
		n++
	}
	if n == 0 {
		return
	}
	r.acked, r.ackless = true, false
	r.lat = max(at.Sub(r.sent[n-1].at), 0)
	if !r.clean { // no clean sample yet: this one will do until the path runs empty once
		r.rtt.add(r.lat, at)
	}
	r.sent = append(r.sent[:0], r.sent[n:]...)
}

// best is the path's round trip without queueing.
func (r *rateCtl) best() time.Duration { return r.rtt.get() }

// limit is how long a frame may stay un-acked: twice the best round trip plus room for a relay's jitter.
func (r *rateCtl) limit() time.Duration {
	return max(120*time.Millisecond, 2*r.best()+50*time.Millisecond)
}

// flight is how many bytes may be out: what the path carries (or the bitrate, if more) over one best round trip
// plus extraDelay. Encoders overshoot while the screen scrolls, so the measured rate counts, not just the target.
func (r *rateCtl) flight() int {
	return max(minFlight, int(int64(max(r.kbps, r.deliv))*1000/8*int64(r.best()+extraDelay)/int64(time.Second)))
}

// slowWrite: a write to the viewer blocked — queueing, even without acks.
func (r *rateCtl) slowWrite() { r.late = true }

// congested: hold the next frame back — too much is still on its way. Never once acks were seen (a stalled path
// is exactly when holding back matters); only a viewer that never acked isn't waited for.
func (r *rateCtl) congested(now time.Time) bool {
	if !r.acked {
		if len(r.sent) > 0 && (r.ackless || now.Sub(r.first) > ackGrace) {
			r.ackless, r.sent, r.inflight = true, r.sent[:0], 0
		}
		return false
	}
	if r.draining || now.Sub(r.drain) >= drainEvery || !r.clean && now.Sub(r.drain) >= time.Second {
		// run empty once: the next frame sees the real round trip
		r.draining = len(r.sent) > 0
		if r.draining {
			return true
		}
		r.drain = now
	}
	switch {
	case len(r.sent) == 0:
		return false
	case now.Sub(r.sent[0].at) > r.limit():
		r.late = true
		return true
	case r.inflight >= r.flight():
		r.held = now
		return true
	}
	return false
}

// tick runs the bitrate: each delivery window measures what the path carried. A late frame (real queueing) drops
// the bitrate to 85 % of that (at most every 500 ms, at least 25 % down); calmRaise without one raises it 20 % — up
// to what the path delivered while frames were being held back for it. True when kbps changed.
func (r *rateCtl) tick(now time.Time) bool {
	late := r.late
	r.late = false
	if !r.auto {
		return false
	}
	old := r.kbps
	if el := now.Sub(r.win); el >= delivWin {
		r.deliv = int(int64(r.winBytes) * 8 * int64(time.Second) / 1000 / int64(el))
		r.win, r.winBytes = now, 0
	}
	switch {
	case late:
		r.calm = now
		if now.Sub(r.cut) >= congestionCut {
			r.cut = now
			to := r.kbps * 3 / 4
			if r.deliv > 0 {
				to = min(to, r.deliv*85/100)
			}
			r.kbps = max(minKbps, to)
		}
	case now.Sub(r.calm) >= calmRaise:
		r.calm = now
		up := min(r.max, max(r.kbps*6/5, r.kbps+100))
		if now.Sub(r.held) < delivWin && r.deliv > 0 { // the path is full: no further than it carries
			up = min(up, max(r.kbps, r.deliv))
		}
		r.kbps = up
	}
	return r.kbps != old
}

// ---- sizes -------------------------------------------------------------------------------------------------

// encSize is the encoded picture for a w×h area at scale: within the encoder's limits (and maxPixels when > 0),
// aspect kept, even.
func encSize(w, h int, scale float64, maxPixels int) (int, int) {
	fw, fh := float64(w)*scale, float64(h)*scale
	if m := max(fw, fh); m > videoMaxSide {
		fw, fh = fw*videoMaxSide/m, fh*videoMaxSide/m
	}
	if p := fw * fh; maxPixels > 0 && p > float64(maxPixels) {
		k := math.Sqrt(float64(maxPixels) / p)
		fw, fh = fw*k, fh*k
	}
	even := func(v float64) int { return max(16, int(v)&^1) }
	return even(fw), even(fh)
}

// bestMonitor is the monitor holding most of r (fallback when r is off every screen).
func bestMonitor(mons []platform.Monitor, r image.Rectangle, fallback platform.Monitor) platform.Monitor {
	best, area := fallback, 0
	for _, m := range mons {
		in := r.Intersect(monRect(m))
		if a := in.Dx() * in.Dy(); a > area {
			best, area = m, a
		}
	}
	return best
}

func monRect(m platform.Monitor) image.Rectangle {
	return image.Rect(m.X, m.Y, m.X+m.Width, m.Y+m.Height)
}

// ---- records -----------------------------------------------------------------------------------------------

func recHeader(typ, flags byte, n int) []byte {
	b := []byte{'O', 'V', typ, flags, 0, 0, 0, 0}
	binary.BigEndian.PutUint32(b[4:], uint32(n))
	return b
}

type videoTargetJSON struct {
	Monitor int    `json:"monitor"`
	Window  string `json:"window"`
	Title   string `json:"title"`
	Area    string `json:"area"`
}

type videoConfig struct {
	Codec   string          `json:"codec"`
	W       int             `json:"w"`
	H       int             `json:"h"`
	FPS     int             `json:"fps"`
	Kbps    int             `json:"kbps"`
	Encoder string          `json:"encoder"`
	HW      bool            `json:"hw"`
	Target  videoTargetJSON `json:"target"`
	Color   string          `json:"color"`
}

type cursorJSON struct {
	X     float64 `json:"x"`
	Y     float64 `json:"y"`
	On    bool    `json:"on"`
	Shape string  `json:"shape"`
	PNG   string  `json:"png,omitempty"`
	HX    int     `json:"hx,omitempty"`
	HY    int     `json:"hy,omitempty"`
}

// ---- the stream --------------------------------------------------------------------------------------------

// videoOpts are a video stream's query parameters.
type videoOpts struct {
	monitor   int // -1 = the session's
	fps, kbps int
	auto      bool
	scale     float64
	window    uint64
	work      bool
	fitW      int
	fitH      int
}

// vstream is one running video stream.
type vstream struct {
	s    *Server
	vs   VideoScreen
	w    io.Writer
	rc   *http.ResponseController
	hash string
	ctl  *videoCtl

	fps   int
	scale float64
	rate  rateCtl

	mon      platform.Monitor
	window   uint64
	work     bool
	title    string
	area     image.Rectangle // desktop px on screen now
	min      bool            // the shared window is minimised: nothing to capture
	dup      platform.Duplicator
	enc      platform.VideoEncoder
	sw       bool // the software encoder: keep to swMaxPixels
	encW     int
	encH     int
	srcW     int // the area size the encoder was sized for
	srcH     int
	resizing time.Time // when the area's size started to differ from srcW×srcH
	nv12     []byte
	start    time.Time

	needConfig, key, dirty bool
	next                   time.Time // the earliest next encode (fps)
	refine                 int
	refineAt               time.Time

	cur     cursorJSON
	curID   uintptr
	curSent bool
	began   bool // the first config went out (nothing precedes it)

	wrote, secAt  time.Time
	frames, bytes int
	changes       int // desktop changes seen this second
	mons          []platform.Monitor
	monsAt        time.Time
	ctx           context.Context
}

// openVideo prepares a stream for the session's monitor or opts.window; an apiError when the stream can't run
// (404 window gone, 409 no capture or encoder: the viewer falls back to tiles).
func (s *Server) openVideo(vs VideoScreen, m platform.Monitor, o videoOpts) (*vstream, *apiError) {
	now := time.Now()
	v := &vstream{s: s, vs: vs, fps: o.fps, scale: o.scale, rate: newRateCtl(o.kbps, o.auto, now), mon: m,
		window: o.window, work: o.work, start: now}
	if v.window != 0 {
		if _, minimized, ok := vs.WindowState(v.window); !ok {
			return nil, &apiError{http.StatusNotFound, "that window is closed"}
		} else if minimized {
			vs.FocusWindow(v.window)
		}
	}
	if !v.place() {
		return nil, &apiError{http.StatusNotFound, "that window is closed"}
	}
	d, err := vs.OpenDuplicator(v.mon)
	switch {
	case errors.Is(err, platform.ErrCaptureLost):
		// Locked, or a UAC prompt / secure desktop is up: start anyway, run waits in recover until it's back.
		// Tiles can't see the secure desktop either, so a 409 here only left the viewer with nothing.
		logf("screen: video capture waits for the desktop: %v", err)
	case err != nil:
		logf("screen: video capture: %v", err)
		return nil, &apiError{http.StatusConflict, "this PC can't capture video"}
	}
	v.dup = d
	if err := v.openEncoder(); err != nil {
		v.close()
		logf("screen: video encoder: %v", err)
		return nil, &apiError{http.StatusConflict, "this PC has no working H.264 encoder"}
	}
	return v, nil
}

func (v *vstream) close() {
	if v.enc != nil {
		v.enc.Close()
		v.enc = nil
	}
	if v.dup != nil {
		v.dup.Close()
		v.dup = nil
	}
}

// place resolves the target into a monitor and the area shown (desktop px); false: the window is gone.
func (v *vstream) place() bool {
	mons := v.monitors()
	if len(mons) == 0 {
		return true // keep what we have
	}
	if v.window == 0 {
		m := mons[0]
		if v.mon.Index >= 0 && v.mon.Index < len(mons) {
			m = mons[v.mon.Index]
		}
		v.mon, v.area, v.min = m, monRect(m), false
		if v.work {
			if wa := v.vs.WorkArea(m).Intersect(monRect(m)); !wa.Empty() {
				v.area = wa
			}
		}
		return true
	}
	r, minimized, ok := v.vs.WindowState(v.window)
	if !ok {
		return false
	}
	v.min = minimized
	if minimized {
		return true
	}
	m := bestMonitor(mons, r, v.mon)
	if in := r.Intersect(monRect(m)); !in.Empty() {
		v.mon, v.area = m, in
	}
	return true
}

// monitors is the display layout, read at most once a second.
func (v *vstream) monitors() []platform.Monitor {
	if now := time.Now(); now.Sub(v.monsAt) >= time.Second {
		if mons, err := v.s.opt.Screen.Monitors(); err == nil {
			v.mons, v.monsAt = mons, now
		}
	}
	return v.mons
}

// openEncoder opens an encoder for the area's size (the hardware one when it works).
func (v *vstream) openEncoder() error {
	if v.enc != nil {
		v.enc.Close()
		v.enc = nil
	}
	v.srcW, v.srcH, v.resizing = v.area.Dx(), v.area.Dy(), time.Time{}
	limit := 0
	if v.sw {
		limit = swMaxPixels
	}
	w, h := encSize(v.srcW, v.srcH, v.scale, limit)
	enc, err := v.vs.OpenH264(platform.EncoderOptions{W: w, H: h, FPS: v.fps, Kbps: v.rate.kbps, Software: v.sw})
	if err != nil && !v.sw {
		v.sw = true
		return v.openEncoder()
	}
	if err != nil {
		return err
	}
	if !enc.Info().Hardware && !v.sw && w*h > swMaxPixels {
		enc.Close()
		v.sw = true
		return v.openEncoder()
	}
	v.enc, v.encW, v.encH = enc, w, h
	v.needConfig, v.key, v.dirty = true, true, true
	return nil
}

// rel is the area relative to the monitor being duplicated.
func (v *vstream) rel() image.Rectangle { return v.area.Sub(image.Pt(v.mon.X, v.mon.Y)) }

// write sends one record; false when the viewer is gone.
func (v *vstream) write(typ, flags byte, parts ...[]byte) bool {
	n := 0
	for _, p := range parts {
		n += len(p)
	}
	start := time.Now()
	v.rc.SetWriteDeadline(start.Add(frameWrite))
	if _, err := v.w.Write(recHeader(typ, flags, n)); err != nil {
		return false
	}
	for _, p := range parts {
		if _, err := v.w.Write(p); err != nil {
			return false
		}
	}
	if v.rc.Flush() != nil {
		return false
	}
	now := time.Now()
	if now.Sub(start) > slowWrite {
		v.rate.slowWrite()
	}
	v.wrote, v.bytes = now, v.bytes+n+8
	return true
}

func (v *vstream) writeJSON(typ byte, x any) bool {
	b, _ := json.Marshal(x)
	return v.write(typ, 0, b)
}

func (v *vstream) targetJSON() videoTargetJSON {
	t := videoTargetJSON{Monitor: v.mon.Index, Title: v.title, Area: "full"}
	if v.window != 0 {
		t.Window = platform.WindowID(v.window)
	} else if v.work {
		t.Area = "work"
	}
	return t
}

// publish tells the session what the stream shows, for input coordinates.
func (v *vstream) publish() {
	v.s.screenMu.Lock()
	if ss, ok := v.s.ext().screen.byHash[v.hash]; ok {
		ss.monitor, ss.area, ss.window = v.mon.Index, v.area, v.window
	}
	v.s.screenMu.Unlock()
}

// run streams until the viewer goes, the session ends or screen control is turned off.
func (v *vstream) run(ctx context.Context) {
	defer v.close()
	v.ctx = ctx
	v.publish()
	v.secAt, v.wrote = time.Now(), time.Now()
	if v.window != 0 {
		v.title = v.vs.WindowTitle(v.window)
	}
	for ctx.Err() == nil {
		now := time.Now()
		if !v.requests(now) || !v.track(now) || !v.second(now) {
			return
		}
		cong := v.rate.congested(now)
		if v.rate.tick(now) && v.enc != nil {
			v.enc.SetBitrate(v.rate.kbps)
		}
		if cong || v.min {
			if !v.idle(ctx, now) {
				return
			}
			continue
		}
		wait := videoMaxWait
		if v.dirty {
			wait = max(0, v.next.Sub(now))
		}
		if v.refine > 0 {
			wait = min(wait, max(0, v.refineAt.Sub(now)))
		}
		if v.dup == nil { // opened while the desktop was unavailable
			if !v.recover(ctx, platform.ErrCaptureLost) {
				return
			}
			continue
		}
		f, changed, err := v.dup.Next(v.rel(), wait)
		if err != nil {
			if !v.recover(ctx, err) {
				return
			}
			continue
		}
		now = time.Now()
		if changed {
			v.dirty, v.refine = true, 0
			v.changes++
		}
		if !v.cursor() {
			return
		}
		switch {
		case v.dirty && !now.Before(v.next):
			v.nv12 = platform.BGRAToNV12(v.nv12, f, v.encW, v.encH)
			v.dirty = false
			if !v.encode(now) {
				return
			}
			v.next = now.Add(time.Second / time.Duration(v.fps))
			v.refine, v.refineAt = videoRefines, now.Add(videoRefine)
			if v.needConfig || v.key { // not sent yet
				v.refine = 0
			}
		case !v.dirty && v.refine > 0 && !now.Before(v.refineAt) && v.nv12 != nil:
			v.refine--
			v.refineAt = now.Add(videoRefine)
			if !v.encode(now) {
				return
			}
		}
		if now.Sub(v.wrote) >= videoKeep && !v.write(recKeep, 0) {
			return
		}
	}
}

// idle waits a little while frames are overdue or the window is minimised, keeping acks and the stream moving.
func (v *vstream) idle(ctx context.Context, now time.Time) bool {
	t := time.NewTimer(10 * time.Millisecond)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case a := <-v.ctl.acks:
		v.rate.ack(a.ms, a.at)
	case <-t.C:
	}
	if v.min && !v.cursor() {
		return false
	}
	return now.Sub(v.wrote) < videoKeep || v.write(recKeep, 0)
}

// recover reopens the capture after it was lost (display change, secure desktop); false when the viewer is gone.
func (v *vstream) recover(ctx context.Context, err error) bool {
	if !errors.Is(err, platform.ErrCaptureLost) {
		logf("screen: video capture: %v", err)
	}
	if v.dup != nil {
		v.dup.Close()
		v.dup = nil
	}
	var told time.Time
	for ctx.Err() == nil {
		v.place()
		if d, err := v.vs.OpenDuplicator(v.mon); err == nil {
			v.dup, v.dirty = d, true
			if v.area.Dx() != v.srcW || v.area.Dy() != v.srcH {
				if v.openEncoder() != nil {
					return false
				}
			}
			v.publish()
			return true
		}
		// locked or secure desktop (a UAC prompt): the viewer says so, at once and every keep-alive interval
		if time.Since(told) >= videoKeep {
			if !v.writeJSON(recInfo, map[string]any{"locked": true}) {
				return false
			}
			told = time.Now()
		}
		select { // try again
		case <-ctx.Done():
		case <-time.After(250 * time.Millisecond):
		}
		if time.Since(v.wrote) >= videoKeep && !v.write(recKeep, 0) {
			return false
		}
	}
	v.dup = nil
	return false
}

// encode compresses nv12, captured at now, and sends it (a config first when the picture changed); false when the
// viewer is gone.
func (v *vstream) encode(now time.Time) bool {
	au, err := v.enc.Encode(v.nv12, now.Sub(v.start), v.key)
	if err != nil {
		logf("screen: video encode: %v", err)
		if v.openEncoder() != nil {
			return false
		}
		return true
	}
	if len(au) == 0 {
		return true
	}
	key := platform.IsKeyAU(au)
	if v.needConfig {
		if !key { // the decoder can't start here: ask again
			v.key, v.dirty = true, true
			return true
		}
		info := v.enc.Info()
		codec := platform.AVCCodec(au)
		if codec == "" {
			codec = "avc1.640028"
		}
		if !v.writeJSON(recConfig, videoConfig{Codec: codec, W: v.encW, H: v.encH, FPS: v.fps, Kbps: v.rate.kbps,
			Encoder: info.Name, HW: info.Hardware, Target: v.targetJSON(), Color: "bt709"}) {
			return false
		}
		v.needConfig, v.began = false, true
	}
	if key {
		v.key = false
	}
	flags := byte(0)
	if key {
		flags = 1
	}
	ms := captureMs(now)
	var head [4]byte
	binary.BigEndian.PutUint32(head[:], ms)
	if !v.write(recFrame, flags, head[:], au) {
		return false
	}
	v.rate.sentFrame(ms, now, 14+len(au))
	v.frames++
	return true
}

// requests applies the viewer's pending acks, rate, target, fit and key frame requests.
func (v *vstream) requests(now time.Time) bool {
	for drained := false; !drained; {
		select {
		case a := <-v.ctl.acks:
			v.rate.ack(a.ms, a.at)
		default:
			drained = true
		}
	}
	rate, target, fit, idr := v.ctl.take()
	if idr {
		v.key, v.dirty = true, true
	}
	if rate != nil {
		resize := rate.scale != v.scale
		v.fps, v.scale = rate.fps, rate.scale
		v.rate.setRate(rate.kbps, rate.auto)
		if v.enc != nil {
			v.enc.SetBitrate(v.rate.kbps)
		}
		if resize && v.openEncoder() != nil {
			return false
		}
		v.needConfig, v.key, v.dirty = true, true, true // the config carries fps and kbps
	}
	if target != nil && !v.retarget(*target) {
		return false
	}
	if fit[0] > 0 && v.window != 0 {
		v.s.fitWindow(v.hash, v.vs, v.window, fit[0], fit[1])
	}
	return true
}

// retarget switches to another monitor or window without reconnecting.
func (v *vstream) retarget(t videoTarget) bool {
	oldMon, oldWin := v.mon, v.window
	if t.window != 0 {
		if _, _, ok := v.vs.WindowState(t.window); !ok {
			v.writeJSON(recInfo, map[string]any{"closed": true})
			return true
		}
	} else if mons, err := v.s.opt.Screen.Monitors(); err == nil && t.monitor >= 0 && t.monitor < len(mons) {
		v.mon = mons[t.monitor]
	}
	if oldWin != 0 && oldWin != t.window {
		v.s.restoreWindow(v.hash)
	}
	v.window, v.work, v.title = t.window, t.work, ""
	if v.window != 0 {
		v.vs.FocusWindow(v.window)
		v.title = v.vs.WindowTitle(v.window)
	}
	if !v.place() {
		v.window = 0
		v.place()
	}
	return v.moved(oldMon)
}

// moved follows the area after a target change or a window move: another monitor reopens the capture, another size
// the encoder (at once for a new target, after resizeSettle while a window is being resized).
func (v *vstream) moved(oldMon platform.Monitor) bool {
	if v.mon != oldMon {
		if v.dup != nil {
			v.dup.Close()
			v.dup = nil
		}
		d, err := v.vs.OpenDuplicator(v.mon)
		if err != nil {
			logf("screen: video capture: %v", err)
			return v.recover(v.ctx, err)
		}
		v.dup = d
	}
	v.publish()
	v.dirty = true
	if v.area.Dx() != v.srcW || v.area.Dy() != v.srcH {
		return v.openEncoder() == nil
	}
	v.needConfig, v.key = true, true
	return true
}

// track follows the shared window: moved, resized, minimised or closed (then the stream shows its monitor).
func (v *vstream) track(now time.Time) bool {
	if v.window == 0 {
		return true
	}
	oldMon, oldArea, wasMin := v.mon, v.area, v.min
	if !v.place() {
		v.window, v.title = 0, ""
		v.s.dropWindow(v.hash)
		if !v.writeJSON(recInfo, map[string]any{"closed": true}) {
			return false
		}
		v.place()
		return v.moved(oldMon)
	}
	if v.min {
		return true
	}
	if wasMin {
		v.dirty = true
	}
	if v.mon != oldMon {
		return v.moved(oldMon)
	}
	if v.area != oldArea {
		v.publish()
	}
	if v.area.Dx() == v.srcW && v.area.Dy() == v.srcH {
		v.resizing = time.Time{}
		return true
	}
	if v.resizing.IsZero() || v.area.Size() != oldArea.Size() {
		v.resizing = now // meanwhile the new size is scaled into the old picture
		return true
	}
	if now.Sub(v.resizing) >= resizeSettle {
		return v.openEncoder() == nil
	}
	return true
}

// second does the once-a-second work: is screen control still on, the window's title, the info record.
func (v *vstream) second(now time.Time) bool {
	if now.Sub(v.secAt) < time.Second {
		return true
	}
	if v.s.screenOn() != nil {
		return false
	}
	if v.window != 0 {
		if t := v.vs.WindowTitle(v.window); t != "" && t != v.title {
			v.title = t
			if !v.writeJSON(recInfo, map[string]any{"title": t}) {
				return false
			}
		}
	}
	el := now.Sub(v.secAt).Seconds()
	info := map[string]any{"fps": int(math.Round(float64(v.frames) / el)), "kbps": int(float64(v.bytes) * 8 / 1000 / el),
		"target": v.rate.kbps, "lat": v.rate.lat.Milliseconds(), "changes": int(math.Round(float64(v.changes) / el))}
	if b := v.ctl.blocked.Load(); b != 0 && now.Sub(time.Unix(0, b)) < 3*time.Second {
		info["blocked"] = true // the viewer says why clicks do nothing
	}
	if h := v.ctl.held.Load(); h != 0 && now.Sub(time.Unix(0, h)) < 3*time.Second {
		info["held"] = true // the viewer says a game or another program holds the pointer
	}
	v.frames, v.bytes, v.changes, v.secAt = 0, 0, 0, now
	return v.writeJSON(recInfo, info)
}

// cursor sends the pointer when it moved or changed shape; false when the viewer is gone.
func (v *vstream) cursor() bool {
	if !v.began {
		return true
	}
	c := v.vs.Cursor(v.curID)
	a := v.area
	on := c.Visible && image.Pt(c.X, c.Y).In(a) && a.Dx() > 0 && a.Dy() > 0
	cur := cursorJSON{On: on, Shape: c.Shape}
	if cur.Shape == "" {
		cur.Shape = "default"
	}
	if on {
		q := func(p, o, n int) float64 { return math.Round(float64(p-o)/float64(n)*1e4) / 1e4 }
		cur.X, cur.Y = q(c.X, a.Min.X, a.Dx()), q(c.Y, a.Min.Y, a.Dy())
	}
	newShape := c.ID != v.curID
	if v.curSent && !newShape && cur == v.cur {
		return true
	}
	v.cur, v.curID, v.curSent = cur, c.ID, true
	if newShape && cur.Shape == "image" && len(c.Image) > 0 {
		cur.PNG = "data:image/png;base64," + base64.StdEncoding.EncodeToString(c.Image)
		cur.HX, cur.HY = c.HotX, c.HotY
	}
	return v.writeJSON(recCursor, cur)
}

// ---- session side ------------------------------------------------------------------------------------------

// fitWindow resizes the session's shared window; the first fit's restore puts it back when the session
// ends or shows something else.
func (s *Server) fitWindow(hash string, vs VideoScreen, id uint64, w, h int) {
	restore, err := vs.FitWindow(id, w, h)
	if err != nil {
		logf("screen: fit window: %v", err)
		return
	}
	s.screenMu.Lock()
	ss, ok := s.ext().screen.byHash[hash]
	if ok && ss.restore == nil {
		ss.restore, ss.fitted = restore, id
	}
	s.screenMu.Unlock()
	if !ok {
		restore()
	}
}

// restoreOther puts the session's fitted window back unless it is id: a new stream may show something else (the
// whole screen in admin mode), and only one restore is kept.
func (s *Server) restoreOther(hash string, id uint64) {
	s.screenMu.Lock()
	ss, ok := s.ext().screen.byHash[hash]
	other := ok && ss.restore != nil && ss.fitted != id
	s.screenMu.Unlock()
	if other {
		s.restoreWindow(hash)
	}
}

// restoreWindow puts the session's fitted window back.
func (s *Server) restoreWindow(hash string) {
	s.screenMu.Lock()
	var restore func()
	if ss, ok := s.ext().screen.byHash[hash]; ok {
		restore, ss.restore = ss.restore, nil
	}
	s.screenMu.Unlock()
	if restore != nil {
		restore()
	}
}

// dropWindow forgets the session's window (it closed).
func (s *Server) dropWindow(hash string) {
	s.screenMu.Lock()
	if ss, ok := s.ext().screen.byHash[hash]; ok {
		ss.restore, ss.window = nil, 0
	}
	s.screenMu.Unlock()
}

// streamVideo serves fmt=h264 for a session (headers not written yet). A stream that can't start leaves the
// session open, so the viewer can fall back to tiles without asking again.
func (s *Server) streamVideo(ctx context.Context, w http.ResponseWriter, hash string, done chan struct{}, ctl *videoCtl, m platform.Monitor, o videoOpts) {
	vs, _ := s.videoScreen()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	v, aerr := s.openVideo(vs, m, o)
	if aerr != nil {
		s.releaseStream(hash, done)
		writeErr(w, aerr.code, aerr.msg)
		return
	}
	defer s.streamOver(hash, done)
	v.hash, v.ctl = hash, ctl
	if v.window != 0 {
		vs.FocusWindow(v.window)
		if o.fitW > 0 && o.fitH > 0 {
			s.fitWindow(hash, vs, v.window, o.fitW, o.fitH)
			v.place()
			if v.area.Dx() != v.srcW || v.area.Dy() != v.srcH {
				if err := v.openEncoder(); err != nil {
					v.close()
					writeErr(w, http.StatusConflict, "this PC has no working H.264 encoder")
					return
				}
			}
		}
	}
	logf("screen: video stream started (%s)", v.enc.Info().Name)
	defer logf("screen: video stream ended")
	rc := http.NewResponseController(w)
	rc.SetReadDeadline(time.Time{})
	h := w.Header()
	h.Set("Content-Type", videoType)
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(http.StatusOK)
	rc.Flush()
	v.w, v.rc = w, rc
	v.run(ctx)
}
