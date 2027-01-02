// SPDX-License-Identifier: GPL-3.0-or-later

// Package sys is what the glass shell shows of Windows itself (apps, windows, notifications, switches, sliders,
// recent files) and what its buttons do. It waits for Windows to say that something changed and then reads only
// that; nothing polls, so at rest it costs nothing. What a notification says stays in memory: it is never logged
// and never written anywhere.
package sys

import (
	"errors"
	"fmt"
	"log"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"orbit/internal/glass/core"
)

// part is one thing that is read on its own.
type part int

const (
	partWindows part = iota
	partPins
	partNotices
	partRadios
	partFocus
	partAudio
	partBright
	partNet
	partBattery
	partRecent
	partIndex   // Ready waits for those before it
	partHotspot // whether Windows shares its connection
	partWifi    // from here on the pages' lists, read while they are in sight (pages.go)
	partDevices
	partOutputs
	partTray
	parts
)

// How long a change of each part is held back, and at most.
var pace = [parts]struct{ quiet, longest time.Duration }{
	partWindows: {40 * time.Millisecond, 250 * time.Millisecond},
	partPins:    {500 * time.Millisecond, 3 * time.Second},
	partNotices: {100 * time.Millisecond, 1000 * time.Millisecond},
	partRadios:  {300 * time.Millisecond, 2 * time.Second},
	partFocus:   {100 * time.Millisecond, time.Second},
	partAudio:   {30 * time.Millisecond, 150 * time.Millisecond},
	partBright:  {300 * time.Millisecond, 2 * time.Second},
	partNet:     {500 * time.Millisecond, 3 * time.Second},
	partBattery: {200 * time.Millisecond, 2 * time.Second},
	partRecent:  {time.Second, 5 * time.Second},
	partIndex:   {time.Second, 5 * time.Second},
	partHotspot: {500 * time.Millisecond, 3 * time.Second},
	partWifi:    {200 * time.Millisecond, time.Second},
	partDevices: {300 * time.Millisecond, 2 * time.Second},
	partOutputs: {100 * time.Millisecond, time.Second},
	partTray:    {100 * time.Millisecond, time.Second},
}

const (
	// noticesEvery: in case Windows didn't tell of a change.
	noticesEvery = 5 // minutes
	// indexAge: a search after this long also reads the Start menu again, for the next one.
	indexAge = 10 * time.Minute
	// levelHold: after a slider moved, what Windows says about it is its past.
	levelHold = 400 * time.Millisecond
	// When Windows doesn't say which radios there are it is asked again after radioFirst, then after twice as long each time.
	radioFirst = 2 * time.Second
	radioMost  = 5 * time.Minute
)

// told is how the PC reports. Both return at once and may be called from any thread.
type told struct {
	changed func(part)
	flash   func(hwnd uintptr) // the window asks for attention
	stop    <-chan struct{}    // closes before stop is called: give up what takes long
}

// pc is the computer. The Windows one is in the _windows files; tests have their own.
type pc interface {
	start(told) error
	stop()

	windows() (front []win, active uintptr) // as Windows stacks them
	pins() []pin
	app(id, exe string) (name string, icon *core.Image)
	notices() (list []note, status string, err error)
	noticeStatus() string
	askNotices(halt <-chan struct{}) (string, error)           // gives up with ErrStopped when halt closes (nil: never)
	radios() (wifi, bt radio, btNames []string, airplane bool) // a radio Windows said nothing of is unread, not absent
	focus() (on, ok bool)
	audio() (volume core.Level, micMuted, micOK bool)
	bright(ask bool) core.Level // ask false: what is known already, without asking the monitor
	net() core.Net
	battery() *core.Battery
	saver() (on bool, page string) // energy saver, and its settings page; "" this Windows has none on this PC
	hotspot() hotspot
	recent() []recentFile
	index() []entry

	watchWifi(on bool) // its page is in sight: Windows tells of changes
	scanWifi()         // the news comes as a change of partWifi
	networks() wifiSeen
	devices() ([]core.BTDevice, error)
	outputs() ([]core.Output, error)
	tray() ([]trayIcon, string)

	launch(target string) error // a file, a link or a URI
	launchApp(id string) error
	activate(hwnd uintptr) error
	minimize(hwnd uintptr) error
	closeWindow(hwnd uintptr) error
	setRadio(id string, on bool) error // wifi or bluetooth
	setHotspot(on bool) error
	joinWifi(n wnet) error // with Windows' stored profile, waits for the result
	leaveWifi(iface string) error
	setOutput(id string) error
	clickTray(id string, menu bool) error
	project() error // Windows' own menu of Win+P
	setFocus(on bool) error
	muteMic(on bool) error
	setVolume(v float64) error
	setBright(v float64) error
	lock() error
	removeNotice(id uint32) error
	clearNotices() error
}

// run is what lives from a Start to its Stop.
type run struct {
	stop    chan struct{}
	kick    [parts]chan struct{}
	changed func()
	unread  atomic.Int32  // parts that Ready still waits for
	whole   chan struct{} // closes when there is none
	pinned  atomic.Bool   // the pins were read
	turn    chan struct{} // a page came into sight or left it
}

// first is the reading of p, which tells when it was done for the first time.
func (r *run) first(p part, read func()) func() {
	var once sync.Once
	return func() {
		had := r.pinned.Load()
		read()
		if p == partWindows && !had { // a window came to the front meanwhile: the apps aren't whole without the pins
			return
		}
		once.Do(func() {
			if r.unread.Add(-1) == 0 {
				close(r.whole)
			}
		})
	}
}

// poke asks for a part to be read again. It never waits: one request that is still open is enough.
func (r *run) poke(p part) {
	select {
	case r.kick[p] <- struct{}{}:
	default:
	}
}

type meta struct {
	name string
	icon *core.Image
}

// Sys follows Windows between Start and Stop. Its methods may be called from any goroutine.
type Sys struct {
	pc   pc
	self string // our AppUserModelID

	life sync.Mutex // Start and Stop
	wg   sync.WaitGroup
	run  atomic.Pointer[run] // nil: stopped

	missed atomic.Bool // the last reading of the notifications failed

	// Of readNotices alone: when it was done last, and how long Windows took.
	listed  time.Time
	listing time.Duration

	asking  sync.Mutex // one app at a time
	mu      sync.Mutex
	f       facts
	raw     []pin // the pins as read, for the next grouping
	flash   map[uintptr]bool
	front   uintptr // the active window when they were read last
	order   ranks
	used    recency
	metas   map[string]meta
	entry   []entry
	senders map[uint32]string    // the notifications' apps
	gone    map[uint32]time.Time // notifications that were taken away since the last listing began
	read    time.Time            // when entry was read
	volume  time.Time            // until when Windows' word on the volume is old
	bright  time.Time

	pages   map[string]int // the pages in sight, by the number of their opening
	pageNo  int
	opened  time.Time        // when the last one was
	changed [parts]time.Time // when a switch of that part was changed: a reading from before is old
	unheard time.Duration    // the pause before the radios are asked again; 0: Windows said which there are

	again *time.Timer // for that

	volumes, brights latest
}

func newSys(p pc, self string) *Sys { return &Sys{pc: p, self: self} }

// Start begins to follow Windows. changed is called (from any goroutine) whenever Fill would give something else, and
// once a minute for the clock; it has to return at once. A second Start does nothing.
func (s *Sys) Start(changed func()) {
	s.life.Lock()
	defer s.life.Unlock()
	if s.run.Load() != nil {
		return
	}
	r := &run{stop: make(chan struct{}), whole: make(chan struct{}), turn: make(chan struct{}, 1), changed: changed}
	r.unread.Store(int32(partIndex)) // all that come before the index
	for i := range r.kick {
		r.kick[i] = make(chan struct{}, 1)
	}
	s.mu.Lock()
	s.f, s.raw, s.order, s.used, s.front = facts{noticeOK: "unknown"}, nil, ranks{}, recency{}, 0
	s.flash, s.metas, s.entry = map[uintptr]bool{}, map[string]meta{}, nil
	s.volume, s.bright = time.Time{}, time.Time{}
	s.gone = map[uint32]time.Time{}
	s.pages, s.opened, s.changed, s.unheard = map[string]int{}, time.Time{}, [parts]time.Time{}, 0
	s.mu.Unlock()
	s.listed, s.listing = time.Time{}, 0
	s.run.Store(r)
	err := s.pc.start(told{changed: r.poke, flash: func(h uintptr) {
		s.mu.Lock()
		if s.flash != nil {
			s.flash[h] = true
		}
		s.mu.Unlock()
		r.poke(partWindows)
	}, stop: r.stop})
	if err != nil {
		log.Printf("glass: following Windows: %v", err) // what does work still shows
	}
	reads := [parts]func(){partWindows: s.readWindows, partPins: s.readPins, partNotices: s.readNotices,
		partRadios: s.readRadios, partFocus: s.readFocus, partAudio: s.readAudio, partBright: s.readBright, partNet: s.readNet,
		partBattery: s.readBattery, partRecent: s.readRecent, partIndex: s.readIndex, partHotspot: s.readHotspot,
		partWifi: s.readWifi, partDevices: s.readDevices, partOutputs: s.readOutputs, partTray: s.readTray}
	for p := range parts {
		if p < partIndex { // only a search needs it, and only a page what comes after it
			reads[p] = r.first(p, reads[p])
		}
		if p != partWindows { // the pins' reading asks for the windows', so icons don't move at the start
			r.poke(p)
		}
		s.wg.Go(func() { follow(r.stop, r.kick[p], pace[p].quiet, pace[p].longest, reads[p]) })
	}
	s.wg.Go(func() { s.clock(r) })
	s.wg.Go(func() { s.turnPages(r) })
}

// Ready waits until all that the panels show has been read once, or for so long. false: something is still to come. A panel that
// opened before would change its size under the pointer.
func (s *Sys) Ready(most time.Duration) bool {
	r := s.run.Load()
	if r == nil {
		return false
	}
	t := time.NewTimer(most)
	defer t.Stop()
	select {
	case <-r.whole:
		return true
	case <-r.stop:
	case <-t.C:
	}
	return false
}

// Stop ends all of it: no goroutine, hook or handle is left when it returns. Only an Act that is still at work may
// call changed once more.
func (s *Sys) Stop() {
	s.life.Lock()
	defer s.life.Unlock()
	r := s.run.Load()
	if r == nil {
		return
	}
	close(r.stop)
	s.wg.Wait()
	s.mu.Lock()
	if s.again != nil {
		s.again.Stop()
		s.again = nil
	}
	s.mu.Unlock()
	s.pc.stop()
	s.run.Store(nil)
	s.mu.Lock() // notifications and pictures don't outlive the shell
	s.f, s.raw, s.metas, s.entry, s.flash, s.senders, s.gone = facts{noticeOK: "unknown"}, nil, nil, nil, nil, nil, nil
	s.pages = nil
	s.mu.Unlock()
}

// clock tells the minute, on the minute.
func (s *Sys) clock(r *run) {
	t := time.NewTimer(untilMinute(time.Now()))
	defer t.Stop()
	for n := 1; ; n++ {
		select {
		case <-r.stop:
			return
		case <-t.C:
		}
		if n%noticesEvery == 0 || s.missed.Load() {
			r.poke(partNotices)
		}
		if s.isWifi() { // the signal has no event worth waking up for
			r.poke(partNet)
		}
		s.seenBright()
		s.tell()
		t.Reset(untilMinute(time.Now()))
	}
}

func untilMinute(now time.Time) time.Duration {
	return now.Truncate(time.Minute).Add(time.Minute).Sub(now)
}

func (s *Sys) isWifi() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.f.net.Kind == "wifi"
}

func (s *Sys) tell() {
	if r := s.run.Load(); r != nil && r.changed != nil {
		r.changed()
	}
}

// update changes the facts and tells the shell when do says that something is different.
func (s *Sys) update(do func(f *facts) bool) {
	s.mu.Lock()
	diff := do(&s.f)
	s.mu.Unlock()
	if diff {
		s.tell()
	}
}

// put sets one fact and says whether it is another.
func put[T any](to *T, v T) bool {
	if reflect.DeepEqual(*to, v) {
		return false
	}
	*to = v
	return true
}

// ---- reading -------------------------------------------------------------------------------------------

// meta is an app's name and picture, asked for once.
func (s *Sys) meta(id, exe string) meta {
	k := strings.ToLower(id)
	s.mu.Lock()
	m, ok := s.metas[k]
	s.mu.Unlock()
	if ok {
		return m
	}
	s.asking.Lock() // the windows and the notifications may want the same app: one picture for both
	defer s.asking.Unlock()
	s.mu.Lock()
	m, ok = s.metas[k]
	s.mu.Unlock()
	if ok {
		return m
	}
	m.name, m.icon = s.pc.app(id, exe)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.metas != nil {
		s.metas[k] = m
	}
	return m
}

func (s *Sys) readPins() {
	pins := s.pc.pins()
	s.mu.Lock()
	s.raw = pins
	s.mu.Unlock()
	if r := s.run.Load(); r != nil {
		r.pinned.Store(true)
	}
	s.poke(partWindows)
}

func (s *Sys) readWindows() {
	wins, active := s.pc.windows()
	exes := map[string]string{}
	open := map[uintptr]bool{}
	for _, w := range wins {
		exes[strings.ToLower(w.id)] = w.exe
		open[w.h] = true
	}
	app := map[uintptr]string{}
	for _, w := range wins {
		app[w.h] = strings.ToLower(w.id)
	}
	s.mu.Lock()
	came := active != 0 && active != s.front // an app that comes to the front has the attention it asked for, whichever window it is
	s.front = active
	for h := range s.flash {
		if h == active || !open[h] || came && app[h] == app[active] {
			delete(s.flash, h)
		}
	}
	for _, p := range s.raw {
		exes[strings.ToLower(p.id)] = p.exe
	}
	apps, list := group(s.used.sort(wins, active), s.raw, active, s.flash, &s.order)
	s.mu.Unlock()
	for i := range apps {
		m := s.meta(apps[i].ID, exes[strings.ToLower(apps[i].ID)])
		apps[i].Icon = m.icon
		if apps[i].Name == "" {
			apps[i].Name = m.name
		}
	}
	s.update(func(f *facts) bool {
		a, b, c := put(&f.apps, apps), put(&f.windows, list), put(&f.active, active)
		return a || b || c
	})
}

func (s *Sys) readNotices() {
	// A long list takes Windows seconds. While one comes after the other it isn't kept busy with that all the time.
	if r := s.run.Load(); r != nil {
		select {
		case <-r.stop:
			return
		case <-time.After(time.Until(s.listed.Add(s.listing))):
		}
	}
	from := time.Now()
	raw, status, err := s.pc.notices()
	s.listed = time.Now()
	s.listing = min(s.listed.Sub(from), 5*time.Second)
	if s.missed.Store(err != nil); err != nil && status == "allowed" {
		return // the list from before is nearer to the truth than none
	}
	s.mu.Lock()
	for id, at := range s.gone {
		if at.Before(from) { // Windows knew of it when it listed them
			delete(s.gone, id)
		}
	}
	raw = slices.DeleteFunc(raw, func(n note) bool { return !s.gone[n.id].IsZero() })
	s.mu.Unlock()
	list := notices(raw, s.self, func(id string) (string, *core.Image) {
		m := s.meta(id, "")
		return m.name, m.icon
	})
	apps := make(map[uint32]string, len(raw))
	for _, n := range raw {
		apps[n.id] = n.app
	}
	s.update(func(f *facts) bool {
		s.senders = apps
		a, b := put(&f.notices, list), put(&f.noticeOK, status)
		return a || b
	})
}

// readRadios takes what Windows says. When it says nothing, what was known stays, and it is asked again: a slow first answer must not
// leave a laptop without its Wi-Fi switch.
func (s *Sys) readRadios() {
	from := time.Now()
	wifi, bt, names, plane := s.pc.radios()
	quiet := wifi.unread || bt.unread
	var again time.Duration
	s.update(func(f *facts) bool {
		if s.changed[partRadios].After(from) { // a click has changed it meanwhile
			again = pace[partRadios].quiet
			return false
		}
		if wifi.unread && f.wifi.present {
			wifi = f.wifi
		}
		if bt.unread && f.bt.present {
			bt, names = f.bt, f.btNames
		}
		if s.unheard = min(max(s.unheard*2, radioFirst), radioMost); !quiet {
			s.unheard = 0
		}
		again = s.unheard
		a, b, c, d := put(&f.wifi, wifi), put(&f.bt, bt), put(&f.btNames, names), put(&f.airplane, plane)
		e := s.pages[core.PageWifi] != 0 && f.layWifi()
		return a || b || c || d || e
	})
	if r := s.run.Load(); r != nil && again > 0 {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.again != nil { // one at a time, whatever else asked for a reading
			s.again.Stop()
		}
		s.again = time.AfterFunc(again, func() { r.poke(partRadios) })
	}
}

func (s *Sys) readHotspot() {
	from := time.Now()
	h := s.pc.hotspot()
	s.update(func(f *facts) bool { return !s.changed[partHotspot].After(from) && put(&f.hotspot, h) })
}

func (s *Sys) readFocus() {
	from := time.Now()
	on, ok := s.pc.focus()
	s.update(func(f *facts) bool {
		if s.changed[partFocus].After(from) {
			return false
		}
		a, b := put(&f.focus, on), put(&f.focusOK, ok)
		return a || b
	})
}

func (s *Sys) readAudio() {
	from := time.Now()
	v, muted, ok := s.pc.audio()
	again := false
	s.update(func(f *facts) bool {
		if s.changed[partAudio].After(from) {
			muted = f.mic
		}
		a, b := put(&f.mic, muted), put(&f.micOK, ok)
		if again = time.Now().Before(s.volume); again {
			return a || b
		}
		return put(&f.volume, v) || a || b
	})
	if again {
		s.later(partAudio, levelHold)
	}
}

func (s *Sys) readBright() { s.setSeenBright(s.pc.bright(true)) }

// seenBright takes over what the keyboard's brightness keys did meanwhile. The monitor itself is not asked.
func (s *Sys) seenBright() { s.setSeenBright(s.pc.bright(false)) }

func (s *Sys) setSeenBright(v core.Level) {
	again := false
	s.update(func(f *facts) bool {
		if again = time.Now().Before(s.bright); again {
			return false
		}
		return put(&f.bright, v)
	})
	if again {
		s.later(partBright, levelHold)
	}
}

// later reads a part again after d, while it still runs.
func (s *Sys) later(p part, d time.Duration) {
	r := s.run.Load()
	if r == nil {
		return
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-r.stop:
	case <-t.C:
		r.poke(p)
	}
}

func (s *Sys) readNet() {
	n := s.pc.net()
	s.update(func(f *facts) bool { return put(&f.net, n) })
}

func (s *Sys) readBattery() {
	b := s.pc.battery()
	on, page := s.pc.saver()
	s.update(func(f *facts) bool {
		x, y, z := put(&f.battery, b), put(&f.saver, on), put(&f.saverPage, page)
		return x || y || z
	})
}

func (s *Sys) readRecent() {
	r := s.pc.recent()
	s.update(func(f *facts) bool { return put(&f.recent, r) })
}

func (s *Sys) readIndex() {
	x := s.pc.index()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(x) > 0 || s.entry == nil {
		s.entry = x
	}
	s.read = time.Now()
}

// ---- for the shell -------------------------------------------------------------------------------------

// Fill puts what Windows shows into st: Apps, Windows, Active, Recent, the levels, Net, Battery and Quiet. Notices
// and Switches join those already in st, in their order. Wifi, Bluetooth, Outputs and Tray are empty while their page isn't in sight.
// The rest is left alone.
func (s *Sys) Fill(st *core.State) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f := &s.f
	if st.Now.IsZero() {
		st.Now = time.Now()
	}
	st.Apps, st.Windows, st.Active = f.apps, f.windows, f.active
	st.Notices = mergeNotices(st.Notices, f.notices)
	st.Switches = mergeSwitches(st.Switches, switches(f))
	st.Bright, st.Volume = f.bright, f.volume
	st.Net, st.Battery = f.net, f.battery
	st.Recent = recentLines(f.recent, st.Now)
	st.Quiet = st.Quiet || f.focus
	st.Wifi, st.Bluetooth, st.Outputs, st.TrayWhy = f.wifiPage, f.devices, f.outputs, f.trayWhy
	st.BluetoothTold, st.OutputsTold = f.devicesTold, f.outputsTold
	if st.Tray = nil; len(f.tray) > 0 {
		st.Tray = make([]core.TrayItem, len(f.tray))
		for i := range f.tray {
			st.Tray[i] = f.tray[i].TrayItem
		}
	}
}

// Search finds apps of the Start menu. Result.ID is the App.ID, so a result on the dock has its icon there.
func (s *Sys) Search(q string) []core.Result {
	s.mu.Lock()
	index, old := s.entry, time.Since(s.read) > indexAge
	dock := make(map[string]bool, len(s.f.apps))
	for _, a := range s.f.apps {
		dock[a.ID] = true
	}
	if old && index != nil {
		s.poke(partIndex)
	}
	s.mu.Unlock()
	return search(index, q, func(id string) bool { return dock[id] })
}

// Unavailable is the NoticeStatus of the Microsoft Store version. Windows gives a package its notifications only when its
// manifest asks for the userNotificationListener capability, which ours doesn't: nobody can allow it.
const Unavailable = "unavailable"

// NoticeStatus says whether Windows lets us read its notifications: allowed, denied, unknown (not asked yet, or a Windows
// without them) or Unavailable.
func (s *Sys) NoticeStatus() string { return s.pc.noticeStatus() }

// AskNotices asks Windows for the notifications and says what it answered, as NoticeStatus does. When the user turned
// it off before, Windows doesn't ask again: only its settings page (ms-settings:privacy-notifications) helps then.
func (s *Sys) AskNotices() (string, error) {
	var halt chan struct{}
	if r := s.run.Load(); r != nil {
		halt = r.stop
	}
	status, err := s.pc.askNotices(halt)
	if status == "allowed" {
		s.poke(partNotices)
	}
	return status, err
}

func (s *Sys) poke(p part) {
	if r := s.run.Load(); r != nil {
		r.poke(p)
	}
}

// ErrStopped is the answer when the shell is switched off meanwhile.
var ErrStopped = errors.New("the shell is off")

// Act does what was clicked and may take its time. handled false: it isn't Windows' (an Orbithread notification, a
// card, a search result of the host). clearNotices clears Windows' only, the host clears its own as well.
func (s *Sys) Act(a core.Action) (handled bool, err error) {
	switch a.Kind {
	case "app", "window", "closeWindow", "bright", "volume", "clearNotices", "recent", "calendar",
		"page", "wifi", "wifiMore", "btDevice", "btMore", "output", "soundMore", "tray":
	case "switch":
		if switchOrder[a.ID] == 0 || a.ID == "coding" {
			return false, nil
		}
	case "notice", "noticeButton":
		if !strings.HasPrefix(a.ID, noticePrefix) {
			return false, nil
		}
	case "result":
		if !s.indexed(a.ID) {
			return false, nil
		}
	default:
		return false, nil
	}
	if s.run.Load() == nil {
		return true, ErrStopped
	}
	switch a.Kind {
	case "app":
		return true, s.openApp(a.ID, a.Arg)
	case "result":
		return true, s.openApp(a.ID, "show")
	case "page":
		return true, s.showPage(a.ID, a.Value != 0)
	case "wifi":
		return true, s.wifiClick(a.ID, a.Arg)
	case "wifiMore":
		return true, s.pc.launch(wifiPicker)
	case "btDevice", "btMore": // Windows lets nobody else connect a paired device
		return true, s.pc.launch(btSettings)
	case "output":
		return true, s.pickOutput(a.ID)
	case "soundMore":
		return true, s.pc.launch(soundPage)
	case "tray":
		return true, s.clickTray(a.ID, a.Arg == "menu")
	case "window", "closeWindow":
		h, err := s.window(a.ID)
		if err != nil {
			return true, err
		}
		if a.Kind == "closeWindow" {
			return true, s.pc.closeWindow(h)
		}
		return true, s.bringUp(h)
	case "bright":
		return true, s.setLevel(a.Value, &s.brights, &s.bright, partBright, func(f *facts) *core.Level { return &f.bright }, s.pc.setBright)
	case "volume":
		return true, s.setLevel(a.Value, &s.volumes, &s.volume, partAudio, func(f *facts) *core.Level { return &f.volume }, s.pc.setVolume)
	case "switch":
		return true, s.flip(a.ID, a.Value != 0)
	case "clearNotices":
		s.mu.Lock()
		var all []uint32
		for id := range s.senders {
			all = append(all, id)
		}
		s.mu.Unlock()
		return true, s.putAway(s.pc.clearNotices, all...)
	case "notice", "noticeButton":
		return true, s.notice(a)
	case "recent":
		return true, s.openRecent(a.ID)
	}
	return true, s.pc.launch("ms-actioncenter:") // calendar: Windows' own is in there
}

func (s *Sys) indexed(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.entry {
		if s.entry[i].id == id {
			return true
		}
	}
	return false
}

// window is a window of the list. Others are refused: the number may belong to something else by now.
func (s *Sys) window(id string) (uintptr, error) {
	n, err := strconv.ParseUint(id, 0, strconv.IntSize)
	if err != nil {
		return 0, fmt.Errorf("no window %q", id)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, w := range s.f.windows {
		if w.HWND == uintptr(n) {
			return w.HWND, nil
		}
	}
	return 0, errors.New("that window is closed")
}

// bringUp brings a window to the front and remembers at once that it was: the next click may come before Windows' list was read.
func (s *Sys) bringUp(h uintptr) error {
	err := s.pc.activate(h)
	if err == nil {
		s.moved(h, false)
	}
	return err
}

func (s *Sys) moved(h uintptr, away bool) {
	s.update(func(f *facts) bool {
		if away {
			f.active = 0
		} else {
			f.active = h
			s.used.touch(h)
		}
		f.windows = slices.Clone(f.windows)
		for i := range f.windows {
			if f.windows[i].HWND == h {
				f.windows[i].Minimized = away
			}
		}
		return true
	})
	s.poke(partWindows)
}

// nextWindow is the one of an app's windows that a click on the app or Win+number brings up: the one used last, and while
// one of them is in front the one unused for longest, so that clicking again goes through them all. open has them in the
// order of the last reading, at says when each was last in front: that may be newer, as a second click comes before Windows'
// list was read again.
func nextWindow(open []core.Window, at map[uintptr]int, active uintptr) uintptr {
	last, longest, front := -1, -1, false
	for i, w := range open {
		front = front || w.HWND == active && !w.Minimized
		if longest < 0 || at[w.HWND] <= at[open[longest].HWND] {
			longest = i
		}
		switch { // as recency.sort has it: what was put away comes after all that wasn't
		case last < 0, open[last].Minimized && !w.Minimized, open[last].Minimized == w.Minimized && at[w.HWND] > at[open[last].HWND]:
			last = i
		}
	}
	switch {
	case last < 0:
		return 0
	case front:
		return open[longest].HWND
	}
	return open[last].HWND
}

// openApp is what core.Action says of an app, by arg: "" a click in the dock, "show", "new" or "close".
func (s *Sys) openApp(id, arg string) error {
	s.mu.Lock()
	var open []core.Window // the last used first
	for _, w := range s.f.windows {
		if strings.EqualFold(w.App, id) {
			open = append(open, w)
		}
	}
	active, next := s.f.active, nextWindow(open, s.used.at, s.f.active)
	known, link := false, ""
	for _, p := range s.raw {
		if strings.EqualFold(p.id, id) {
			known, link = true, p.link
		}
	}
	for _, a := range s.f.apps {
		known = known || a.ID == id
	}
	s.mu.Unlock()
	switch {
	case arg == "close":
		if len(open) == 0 {
			return errors.New("that app has no window open")
		}
		var first error
		for _, w := range open { // each may ask whether to save something
			if err := s.pc.closeWindow(w.HWND); err != nil && first == nil {
				first = err
			}
		}
		return first
	case arg == "new" || len(open) == 0:
	case arg == "show":
		return s.bringUp(open[0].HWND)
	case len(open) > 1: // never away: from the dock there would be no way back to that one
		return s.bringUp(next)
	case open[0].HWND == active && !open[0].Minimized:
		err := s.pc.minimize(active)
		if err == nil {
			s.moved(active, true)
		}
		return err
	default:
		return s.bringUp(open[0].HWND)
	}
	if !known && !s.indexed(id) {
		return errors.New("that app is gone")
	}
	if link != "" {
		return s.pc.launch(link)
	}
	return s.pc.launchApp(id)
}

func (s *Sys) openRecent(id string) error {
	s.mu.Lock()
	var link string
	for _, r := range s.f.recent {
		if recentPrefix+r.link == id {
			link = r.link
		}
	}
	s.mu.Unlock()
	if link == "" {
		return errors.New("that file is no longer in the list")
	}
	return s.pc.launch(link)
}

// notice is a click on one of Windows' notifications (it opens the app and the notification goes, as in Windows), or
// with Arg "dismiss" only its removal.
func (s *Sys) notice(a core.Action) error {
	n, err := strconv.ParseUint(strings.TrimPrefix(a.ID, noticePrefix), 10, 32)
	if err != nil {
		return fmt.Errorf("no notification %q", a.ID)
	}
	id := uint32(n)
	if a.Arg == "dismiss" {
		return s.putAway(func() error { return s.pc.removeNotice(id) }, id)
	}
	var open uintptr
	s.mu.Lock()
	app, found := s.senders[id]
	for _, w := range s.f.windows {
		if open == 0 && app != "" && strings.EqualFold(w.App, app) {
			open = w.HWND
		}
	}
	s.mu.Unlock()
	switch {
	case !found:
		return errors.New("that notification is gone")
	case open != 0:
		err = s.bringUp(open)
	case app != "":
		err = s.pc.launchApp(app)
	default:
		err = errors.New("Windows doesn't say which app sent it")
	}
	if err != nil {
		return err
	}
	return s.putAway(func() error { return s.pc.removeNotice(id) }, id)
}

// putAway takes notifications out of the list and then lets Windows remove them, which may take it seconds while it lists them. What it
// refuses to remove comes back.
func (s *Sys) putAway(remove func() error, ids ...uint32) error {
	var out []core.Notice
	mark := func(at time.Time) {
		for _, id := range ids {
			if s.gone != nil {
				s.gone[id] = at
			}
		}
	}
	s.update(func(f *facts) bool {
		mark(time.Now().Add(24 * time.Hour)) // no listing has it, until Windows is done with it
		var left []core.Notice
		for _, n := range f.notices {
			if slices.ContainsFunc(ids, func(id uint32) bool { return n.ID == noticeID(id) }) {
				out = append(out, n)
			} else {
				left = append(left, n)
			}
		}
		return put(&f.notices, left)
	})
	err := remove()
	s.update(func(f *facts) bool {
		if err == nil { // a listing that began before Windows removed them still has them
			mark(time.Now())
			return false
		}
		for _, id := range ids {
			delete(s.gone, id)
		}
		if s.senders == nil { // stopped meanwhile
			return false
		}
		back := slices.DeleteFunc(out, func(n core.Notice) bool {
			return slices.ContainsFunc(f.notices, func(have core.Notice) bool { return have.ID == n.ID })
		})
		return len(back) > 0 && put(&f.notices, mergeNotices(f.notices, back))
	})
	s.poke(partNotices)
	return err
}

func (s *Sys) setLevel(v float64, w *latest, until *time.Time, p part, of func(*facts) *core.Level, write func(float64) error) error {
	if v != v {
		return errors.New("not a level")
	}
	v = min(max(v, 0), 1)
	ok := false
	s.update(func(f *facts) bool {
		l := of(f)
		if ok = l.OK; !ok {
			return false
		}
		*until = time.Now().Add(levelHold)
		return put(l, l.Moved(v))
	})
	if !ok {
		return errors.New("this PC can't change that")
	}
	err := w.put(v, write)
	if err != nil {
		s.mu.Lock()
		*until = time.Time{} // it didn't move: show what it really is
		s.mu.Unlock()
	}
	s.poke(p)
	return err
}

// settingsPages are Windows' own pages for the switches it doesn't let anyone else turn, or didn't say anything about.
var settingsPages = map[string]string{
	"wifi":          "ms-settings:network-wifi",
	"bluetooth":     btSettings,
	"airplane":      "ms-settings:network-airplanemode",
	"night":         "ms-settings:nightlight",
	"hotspot":       "ms-settings:network-mobilehotspot",
	"cast":          "ms-settings-connectabledevices:devicediscovery",
	"accessibility": "ms-settings:easeofaccess",
}

// flips are the switches Windows lets us turn: their part, and where the facts keep them.
var flips = map[string]struct {
	part part
	set  func(f *facts, on bool)
}{
	"wifi":      {partRadios, func(f *facts, on bool) { f.wifi.on = on }},
	"bluetooth": {partRadios, func(f *facts, on bool) { f.bt.on = on }},
	"focus":     {partFocus, func(f *facts, on bool) { f.focus = on }},
	"hotspot":   {partHotspot, func(f *facts, on bool) { f.hotspot.on = on }},
	"mic":       {partAudio, func(f *facts, on bool) { f.mic = on }},
}

func (s *Sys) flip(id string, on bool) error {
	s.mu.Lock()
	var now core.Switch
	for _, w := range switches(&s.f) {
		if w.ID == id {
			now = w
		}
	}
	page := settingsPages[id]
	if id == "energy" {
		page = s.f.saverPage
	}
	s.mu.Unlock()
	switch {
	case now.Missing:
		return errors.New(now.Line)
	case id == "shot":
		return s.pc.launch("ms-screenclip:")
	case id == "lock":
		return s.pc.lock()
	case id == "project":
		return s.pc.project()
	case now.Opens:
		return s.pc.launch(page)
	}
	mine := false
	s.update(func(f *facts) bool {
		if mine = !f.busy[id]; mine {
			f.setBusy(id, true)
		}
		return mine
	})
	if !mine {
		return nil // the click before this one is still at work, and the switch says so
	}
	var err error
	switch id {
	case "wifi", "bluetooth":
		err = s.pc.setRadio(id, on)
	case "focus":
		err = s.pc.setFocus(on)
	case "hotspot":
		err = s.pc.setHotspot(on)
	case "mic":
		err = s.pc.muteMic(on)
	}
	of := flips[id]
	s.update(func(f *facts) bool { // in one step: a switch that is ready again and still shows its old state gets the wrong click
		f.setBusy(id, false)
		if err == nil {
			of.set(f, on)
			s.changed[of.part] = time.Now()
			if id == "wifi" && s.pages[core.PageWifi] != 0 {
				f.layWifi()
			}
		}
		return true
	})
	s.poke(of.part)
	return err
}

// setBusy replaces the map: the shell's snapshots don't see it, but Fill may be reading it.
func (f *facts) setBusy(id string, on bool) {
	m := map[string]bool{}
	for k := range f.busy {
		m[k] = true
	}
	if m[id] = on; !on {
		delete(m, id)
	}
	f.busy = m
}
