// SPDX-License-Identifier: GPL-3.0-or-later

//go:build darwin

package platform

import (
	"errors"
	"fmt"
	"log"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ebitengine/purego"

	"orbit/internal/cocoa"
)

// See screenbright.go. On a Mac:
//
//   - The keys arrive as "system defined" events (type 14, subtype 8: the keyboard's special keys), which an event
//     tap may swallow. That needs Accessibility, like the shared mouse.
//   - An external monitor's backlight is reached through the display's AV service (IOAVService: private, what
//     MonitorControl and BetterDisplay use on Apple Silicon). Intel Macs have another way that isn't built here:
//     they get software dimming.
//   - The built-in screen is DisplayServices' (private too).
//   - Software dimming scales the display's transfer table. macOS takes such a table back when this process ends,
//     and whenever it loads the display's colours anew, so a slow watch puts it back.

var sb struct {
	once sync.Once
	err  error

	isBuiltin func(id uint32) uint32
	vendor    func(id uint32) uint32
	model     func(id uint32) uint32
	serial    func(id uint32) uint32
	getTable  func(id, capacity uint32, r, g, b *float32, n *uint32) int32
	setTable  func(id, n uint32, r, g, b *float32) int32

	matching    func(name string) uintptr // IOServiceMatching
	getServices func(port uint32, matching uintptr, it *uint32) int32
	iterNext    func(it uint32) uint32
	objRelease  func(o uint32) int32
	regProp     func(entry uint32, key, alloc uintptr, opts uint32) uintptr
	avCreate    func(alloc uintptr, service uint32) uintptr
	avRead      func(av uintptr, chip, offset uint32, buf *byte, n uint32) int32
	avWrite     func(av uintptr, chip, addr uint32, buf *byte, n uint32) int32

	dsGet func(id uint32, v *float32) int32
	dsSet func(id uint32, v float32) int32
}

func loadBright() error {
	sb.once.Do(func() {
		if err := loadShare(); err != nil {
			sb.err = err
			return
		}
		need := func(f any, fw, name string) {
			if !cocoa.Func(f, fw, name) && sb.err == nil {
				sb.err = fmt.Errorf("brightness: %s is missing on this macOS", name)
			}
		}
		const g, io = "CoreGraphics", "IOKit"
		need(&sb.isBuiltin, g, "CGDisplayIsBuiltin")
		need(&sb.vendor, g, "CGDisplayVendorNumber")
		need(&sb.model, g, "CGDisplayModelNumber")
		need(&sb.serial, g, "CGDisplaySerialNumber")
		need(&sb.getTable, g, "CGGetDisplayTransferByTable")
		need(&sb.setTable, g, "CGSetDisplayTransferByTable")
		av := cocoa.Func(&sb.matching, io, "IOServiceMatching") &&
			cocoa.Func(&sb.getServices, io, "IOServiceGetMatchingServices") &&
			cocoa.Func(&sb.iterNext, io, "IOIteratorNext") &&
			cocoa.Func(&sb.objRelease, io, "IOObjectRelease") &&
			cocoa.Func(&sb.regProp, io, "IORegistryEntryCreateCFProperty") &&
			cocoa.Func(&sb.avCreate, io, "IOAVServiceCreateWithService") &&
			cocoa.Func(&sb.avRead, io, "IOAVServiceReadI2C") &&
			cocoa.Func(&sb.avWrite, io, "IOAVServiceWriteI2C")
		if !av {
			sb.avCreate = nil // an Intel Mac, or a macOS without it: no monitor's backlight is reached
		}
		if h, err := purego.Dlopen("/System/Library/PrivateFrameworks/DisplayServices.framework/DisplayServices", purego.RTLD_NOW|purego.RTLD_GLOBAL); err == nil {
			get, e1 := purego.Dlsym(h, "DisplayServicesGetBrightness")
			set, e2 := purego.Dlsym(h, "DisplayServicesSetBrightness")
			if e1 == nil && e2 == nil {
				purego.RegisterFunc(&sb.dsGet, get)
				purego.RegisterFunc(&sb.dsSet, set)
			}
		}
	})
	return sb.err
}

// ---- which screen ----------------------------------------------------------------------------------------------

// brightDisplay is the display under the pointer (0: none).
func brightDisplay() uint32 {
	p, ok := pointerLocation()
	if !ok {
		return 0
	}
	var ids [16]uint32
	var n uint32
	if e := cg.activeList(uint32(len(ids)), &ids[0], &n); e != 0 {
		return 0
	}
	for _, id := range ids[:n] {
		if cg.bounds(id).contains(p.X, p.Y) {
			return id
		}
	}
	return 0
}

// ScreenBrightOwn: the pointer is on the built-in screen (or on none that is known), which the keys dim themselves.
func ScreenBrightOwn() bool {
	if loadBright() != nil {
		return true
	}
	id := brightDisplay()
	return id == 0 || sb.isBuiltin(id) != 0
}

// brightName is display id's name as System Settings shows it ("" when the app's loop isn't there to ask).
func brightName(id uint32) string {
	got := make(chan string, 1)
	go cocoa.Main(func() {
		defer cocoa.Recover("brightness screen name")
		name := ""
		key := cocoa.String("NSScreenNumber")
		for _, s := range cocoa.Items(cocoa.Send(cocoa.Class("NSScreen"), "screens")) {
			n := cocoa.Get[uint64](cocoa.Send(cocoa.Send(s, "deviceDescription"), "objectForKey:", key), "unsignedLongLongValue")
			if uint32(n) == id && cocoa.Get[bool](s, "respondsToSelector:", cocoa.Sel("localizedName")) {
				name = cocoa.GoString(cocoa.Send(s, "localizedName"))
			}
		}
		got <- name
	})
	select {
	case name := <-got:
		return name
	case <-time.After(time.Second):
		return ""
	}
}

// ---- the monitor's backlight (DDC/CI) ---------------------------------------------------------------------------

const (
	ddcChip, ddcAddr = 0x37, 0x51
	vcpBrightness    = 0x10
)

// macAVService is the AV service of external display id (0: none; the caller releases it). With one external
// display it is that one's; with more, the one whose EDID names this display.
func macAVService(id uint32) uintptr {
	if sb.avCreate == nil {
		return 0
	}
	var it uint32
	if sb.getServices(0, sb.matching("DCPAVServiceProxy"), &it) != 0 || it == 0 {
		return 0
	}
	defer sb.objRelease(it)
	var all []uintptr
	cocoa.Pool(func() {
		key := uintptr(cocoa.String("Location"))
		for s := sb.iterNext(it); s != 0; s = sb.iterNext(it) {
			loc := sb.regProp(s, key, 0, 0)
			external := loc != 0 && cocoa.GoString(cocoa.ID(loc)) == "External"
			if loc != 0 {
				cg.cfRelease(loc)
			}
			if external {
				if av := sb.avCreate(0, s); av != 0 {
					all = append(all, av)
				}
			}
			sb.objRelease(s)
		}
	})
	if len(all) == 1 {
		return all[0]
	}
	var found uintptr
	for _, av := range all {
		var e [16]byte
		if found == 0 && sb.avRead(av, 0x50, 0, &e[0], 16) == 0 {
			if v, m, s, ok := edidIdent(e[:]); ok && v == sb.vendor(id) && m == sb.model(id) && (s == sb.serial(id) || s == 0) {
				found = av
				continue
			}
		}
		cg.cfRelease(av)
	}
	return found
}

// macDDCGet asks the monitor behind av for VCP feature code.
func macDDCGet(av uintptr, code byte) (cur, max int, ok bool) {
	for range 3 {
		p := ddcGet(code)
		time.Sleep(20 * time.Millisecond)
		if sb.avWrite(av, ddcChip, ddcAddr, &p[0], uint32(len(p))) != 0 {
			continue
		}
		time.Sleep(50 * time.Millisecond)
		var r [11]byte
		if sb.avRead(av, ddcChip, ddcAddr, &r[0], uint32(len(r))) != 0 {
			continue
		}
		if cur, max, ok = ddcReply(r[:], code); ok {
			return cur, max, true
		}
	}
	return 0, 0, false
}

// macDDCSet sets VCP feature code to v (twice: a monitor busy drawing drops one now and then).
func macDDCSet(av uintptr, code byte, v int) bool {
	ok := false
	for range 2 {
		p := ddcSet(code, v)
		time.Sleep(20 * time.Millisecond)
		if sb.avWrite(av, ddcChip, ddcAddr, &p[0], uint32(len(p))) == 0 {
			ok = true
		}
	}
	return ok
}

// ---- the screens' state ------------------------------------------------------------------------------------------

// macBrightScreen is what is known of one external display.
type macBrightScreen struct {
	name    string
	key     string    // macBrightKey
	how     string    // BrightDDC | BrightSoft ("" not looked at yet)
	looked  time.Time // when the monitor was last asked whether it answers
	cur     int       // ddc: its value, of max
	max     int
	level   float64      // soft: 1 = as macOS draws it
	base    [3][]float32 // soft: the table macOS draws it with
	applied float32      // soft: the table's last red sample as this process set it
}

var macBright struct {
	mu      sync.Mutex // one change at a time (the monitor's wire takes one talker)
	screens map[uint32]*macBrightScreen
	// saved: the level each screen dimmed in software is to have, by key. A screen that shows up with one (at
	// the start, plugged in again, under a new display id) is dimmed to it by the watch.
	saved map[string]float64
	watch sync.Once
}

// macBrightKey names display id by what its monitor says of itself, which outlives a restart, another port and
// macOS's display ids.
func macBrightKey(id uint32) string {
	return fmt.Sprintf("%x-%x-%x", sb.vendor(id), sb.model(id), sb.serial(id))
}

// ScreenDimRestore: levels (BrightResult.Key → 0..1) are what the screens dimmed in software are to have from now
// on. Those connected are set to them at once, those that show up later when they do, and a dimmed screen that is
// not among them goes back to full. A monitor that answers brightness commands by now is left alone.
func ScreenDimRestore(levels map[string]float64) {
	if loadBright() != nil {
		return
	}
	macBright.mu.Lock()
	macBright.saved = map[string]float64{}
	for k, v := range levels {
		if v > 0 && v < 1 {
			macBright.saved[k] = max(v, brightSoftMin)
		}
	}
	for id, sc := range macBright.screens {
		if sc.how != BrightSoft || sc.base[0] == nil {
			continue
		}
		lv, ok := macBright.saved[sc.key]
		if !ok {
			lv = 1
		}
		if lv != sc.level {
			sc.level = lv
			macApplyTable(id, sc)
		}
	}
	macBright.mu.Unlock()
	macBright.watch.Do(func() { go macBrightWatch() })
}

// brightDDCAgain: a monitor that didn't answer is asked again after this long (another cable, a switch in its menu).
const brightDDCAgain = 10 * time.Minute

// ScreenBrightStep moves the screen under the pointer by steps sixteenths.
func ScreenBrightStep(steps int) (BrightResult, error) {
	if err := loadBright(); err != nil {
		return BrightResult{}, err
	}
	id := brightDisplay()
	if id == 0 {
		return BrightResult{}, errors.New("the pointer is on no screen")
	}
	return macBrightStep(id, steps)
}

// macBrightStep is ScreenBrightStep for display id.
func macBrightStep(id uint32, steps int) (BrightResult, error) {
	macBright.mu.Lock()
	defer macBright.mu.Unlock()
	if sb.isBuiltin(id) != 0 {
		if sb.dsGet == nil {
			return BrightResult{}, ErrUnsupported
		}
		var v float32
		if e := sb.dsGet(id, &v); e != 0 {
			return BrightResult{}, fmt.Errorf("the built-in screen's brightness can't be read (%d)", e)
		}
		lv := brightLevelStep(float64(v), steps, 0)
		if e := sb.dsSet(id, float32(lv)); e != 0 {
			return BrightResult{}, fmt.Errorf("the built-in screen's brightness can't be set (%d)", e)
		}
		return BrightResult{Screen: brightName(id), Level: lv, How: BrightPanel, at: uintptr(id)}, nil
	}
	if macBright.screens == nil {
		macBright.screens = map[uint32]*macBrightScreen{}
	}
	sc := macBright.screens[id]
	if sc == nil {
		sc = &macBrightScreen{key: macBrightKey(id), level: 1}
		macBright.screens[id] = sc
	}
	if sc.name == "" {
		sc.name = brightName(id)
	}
	if sc.how == "" || (sc.how == BrightSoft && sc.level >= 1 && time.Since(sc.looked) > brightDDCAgain) {
		sc.looked, sc.how = time.Now(), BrightSoft
		if av := macAVService(id); av != 0 {
			if cur, max, ok := macDDCGet(av, vcpBrightness); ok {
				sc.how, sc.cur, sc.max = BrightDDC, cur, max
				delete(macBright.saved, sc.key)
			}
			cg.cfRelease(av)
		}
	}
	if sc.how == BrightDDC {
		av := macAVService(id)
		v := brightDDCStep(sc.cur, sc.max, steps)
		ok := av != 0 && macDDCSet(av, vcpBrightness, v)
		if av != 0 {
			cg.cfRelease(av)
		}
		if ok {
			sc.cur = v
			return BrightResult{Screen: sc.name, Level: float64(v) / float64(sc.max), How: BrightDDC, Key: sc.key, at: uintptr(id)}, nil
		}
		sc.how, sc.looked = BrightSoft, time.Now() // it stopped answering: the picture is dimmed instead
	}
	if sc.base[0] == nil {
		base, ok := macReadTable(id)
		if !ok {
			return BrightResult{}, errors.New("this screen's colours can't be read")
		}
		sc.base = base
	}
	sc.level = brightLevelStep(sc.level, steps, brightSoftMin)
	if !macApplyTable(id, sc) {
		return BrightResult{}, errors.New("this screen's colours can't be set")
	}
	if macBright.saved == nil {
		macBright.saved = map[string]float64{}
	}
	if sc.level < 1 {
		macBright.saved[sc.key] = sc.level
	} else {
		delete(macBright.saved, sc.key)
	}
	macBright.watch.Do(func() { go macBrightWatch() })
	return BrightResult{Screen: sc.name, Level: sc.level, How: BrightSoft, Key: sc.key, at: uintptr(id)}, nil
}

func macReadTable(id uint32) (t [3][]float32, ok bool) {
	const n = 256
	r, g, b := make([]float32, n), make([]float32, n), make([]float32, n)
	var got uint32
	if sb.getTable(id, n, &r[0], &g[0], &b[0], &got) != 0 || got < 2 {
		return t, false
	}
	return [3][]float32{r[:got], g[:got], b[:got]}, true
}

// macApplyTable draws display id with sc's table scaled to its level.
func macApplyTable(id uint32, sc *macBrightScreen) bool {
	n := len(sc.base[0])
	var t [3][]float32
	for c := range t {
		t[c] = make([]float32, n)
		for i, v := range sc.base[c] {
			t[c][i] = v * float32(sc.level)
		}
	}
	if sb.setTable(id, uint32(n), &t[0][0], &t[1][0], &t[2][0]) != 0 {
		return false
	}
	sc.applied = t[0][n-1]
	return true
}

// macBrightWatch looks at the screens now and every few seconds from then on.
func macBrightWatch() {
	for {
		macBright.mu.Lock()
		macBrightLook()
		macBright.mu.Unlock()
		time.Sleep(3 * time.Second)
	}
}

// macBrightLook (under macBright.mu) does two things:
//
//   - It puts a dimmed screen's table back when macOS drew the screen anew with its own (a colour profile loaded,
//     Night Shift turning, the display woken): the table found then is the new one to scale.
//   - It dims a screen that has a level saved and hasn't been looked at since it showed up.
func macBrightLook() {
	for id, sc := range macBright.screens {
		if sc.how != BrightSoft || sc.level >= 1 || sc.base[0] == nil {
			continue
		}
		now, ok := macReadTable(id)
		if !ok || len(now[0]) != len(sc.base[0]) {
			continue // the display is gone, or changed: the next key press starts over
		}
		if last := now[0][len(now[0])-1]; last > sc.applied+0.01 { // brighter than it was left: macOS's own again
			sc.base = now
			macApplyTable(id, sc)
		}
	}
	if len(macBright.saved) == 0 {
		return
	}
	var ids [16]uint32
	var n uint32
	if cg.activeList(uint32(len(ids)), &ids[0], &n) != 0 {
		return
	}
	for _, id := range ids[:n] {
		if sb.isBuiltin(id) != 0 || macBright.screens[id] != nil {
			continue
		}
		key := macBrightKey(id)
		if lv, ok := macBright.saved[key]; ok {
			macBrightAgain(id, key, lv)
		}
	}
}

// macBrightAgain dims display id, new to this process, to the level saved for it. The monitor is asked first
// whether it answers brightness commands by now (another cable since): then its own backlight is what the keys
// change, and the picture stays as it is.
func macBrightAgain(id uint32, key string, level float64) {
	sc := &macBrightScreen{key: key, how: BrightSoft, looked: time.Now(), level: level}
	if av := macAVService(id); av != 0 {
		if cur, max, ok := macDDCGet(av, vcpBrightness); ok {
			sc.how, sc.cur, sc.max, sc.level = BrightDDC, cur, max, 1
		}
		cg.cfRelease(av)
	}
	if macBright.screens == nil {
		macBright.screens = map[uint32]*macBrightScreen{}
	}
	if sc.how == BrightDDC {
		delete(macBright.saved, key)
		macBright.screens[id] = sc
		log.Printf("brightness: screen %s answers brightness commands now: its saved dimming (%d%%) is dropped", key, int(level*100+0.5))
		return
	}
	base, ok := macReadTable(id)
	if !ok {
		return // not drawn yet: the next look tries again
	}
	sc.base = base
	if !macApplyTable(id, sc) {
		return
	}
	macBright.screens[id] = sc
	log.Printf("brightness: screen %s is dimmed in software to %d%% again, as it was left", key, int(level*100+0.5))
}

// ---- the keys ------------------------------------------------------------------------------------------------------

const (
	evSystemDefined   = 14 // NSEventTypeSystemDefined / NX_SYSDEFINED
	sysSubtypeAuxKeys = 8  // the keyboard's special keys
	nxBrightnessUp    = 2  // NX_KEYTYPE_BRIGHTNESS_UP
	nxBrightnessDown  = 3
	nxSoundUp         = 0 // NX_KEYTYPE_SOUND_UP
	nxSoundDown       = 1
	nxMute            = 7
	nxKeyDown         = 0x0A
	// Where a system-defined event keeps what NSEvent calls its subtype and data1: fields macOS doesn't name. They
	// are read from the event itself because making an NSEvent of it ends the process here: for Caps Lock AppKit
	// asks for the keyboard layouts, which it allows on the main thread only, and the tap has a thread of its own.
	// Data1 is only there for some subtypes (the special keys among them): reading it from others (6, 9) aborts.
	fieldSysSubtype = 83
	fieldSysData1   = 149
)

type macBrightKeys struct {
	take  func(up bool) bool
	quit  atomic.Bool
	port  atomic.Uintptr
	taken [2]atomic.Bool // down, up: its press was taken, so its release is too
	seen  atomic.Bool
}

var macBrightKeysCur atomic.Pointer[macBrightKeys]

var macBrightKeysCallback = sync.OnceValue(func() uintptr { return purego.NewCallback(macBrightKeyEvent) })

// WatchBrightKeys calls take for every press of a brightness key (held: again and again), on the tap's thread:
// true takes the press from macOS, false leaves it to dim the built-in screen. take must not block. The watch
// begins once macOS allows it (Accessibility) and tries again until then.
func WatchBrightKeys(take func(up bool) bool) (stop func(), err error) {
	if err := loadBright(); err != nil {
		return nil, err
	}
	k := &macBrightKeys{take: take}
	if !macBrightKeysCur.CompareAndSwap(nil, k) {
		return nil, errors.New("the brightness keys are watched already")
	}
	go k.loop()
	return func() {
		k.quit.Store(true)
		macBrightKeysCur.CompareAndSwap(k, nil)
	}, nil
}

func (k *macBrightKeys) loop() {
	runtime.LockOSThread() // never unlocked: the thread ends with the tap and its run loop
	said := false
	for !k.quit.Load() {
		port := ms.tapCreate(sessionTap, headInsert, tapDefault, 1<<evSystemDefined, macBrightKeysCallback(), 0)
		if port == 0 {
			if !said {
				said = true
				log.Printf("brightness keys: macOS doesn't let Orbithread watch them yet (Accessibility): trying again every 20 s")
			}
			for i := 0; i < 40 && !k.quit.Load(); i++ {
				time.Sleep(500 * time.Millisecond)
			}
			continue
		}
		src := ms.rlSource(0, port, 0)
		if src == 0 {
			ms.portInval(port)
			cg.cfRelease(port)
			return
		}
		rl := ms.rlCurrent()
		ms.rlAdd(rl, src, ms.modeCommon)
		k.port.Store(port)
		ms.tapEnable(port, true)
		log.Printf("brightness keys: watched (they act on the screen the pointer is on)")
		for !k.quit.Load() && ms.rlRunIn(ms.modeDef, 1, false) != runLoopFinished {
		}
		k.port.Store(0)
		ms.tapEnable(port, false)
		ms.rlRemove(rl, src, ms.modeCommon)
		ms.portInval(port)
		cg.cfRelease(src)
		cg.cfRelease(port)
	}
}

// macBrightKeyEvent is the tap's callback: NULL swallows. Any trouble lets the event through.
func macBrightKeyEvent(proxy, typ, ev, info uintptr) (ret uintptr) {
	ret = ev
	defer func() {
		if recover() != nil {
			ret = ev
		}
	}()
	k := macBrightKeysCur.Load()
	if k == nil || ev == 0 {
		return ev
	}
	t := uint32(typ)
	if t == evTapDisabledByTimeout || t == evTapDisabledByUser {
		if p := k.port.Load(); p != 0 && !k.quit.Load() {
			ms.tapEnable(p, true)
		}
		return ev
	}
	if t != evSystemDefined {
		return ev
	}
	if ms.getInt(ev, fieldSysSubtype) != sysSubtypeAuxKeys {
		return ev
	}
	data1 := ms.getInt(ev, fieldSysData1)
	key, down := int(data1>>16)&0xFFFF, (data1>>8)&0xFF == nxKeyDown
	if key == nxSoundUp || key == nxSoundDown || key == nxMute {
		return macVolumeKey(ev, key, down)
	}
	if key != nxBrightnessUp && key != nxBrightnessDown {
		return ev
	}
	i := key - nxBrightnessUp // 0 up, 1 down
	if !k.seen.Swap(true) {
		go log.Printf("brightness keys: the first press arrived")
	}
	if !down {
		if k.taken[i].Swap(false) {
			return 0
		}
		return ev
	}
	if k.take(key == nxBrightnessUp) {
		k.taken[i].Store(true)
		return 0
	}
	k.taken[i].Store(false)
	return ev
}

// The volume keys ride on the same tap (it runs while the brightness keys are watched): SetVolumeKeys says who is
// asked at each press.
var (
	macVolumeTake  atomic.Pointer[func(step int) bool]
	macVolumeTaken [3]atomic.Bool // up, down, mute: its press was taken, so its release is too
)

// SetVolumeKeys calls take at every press of a volume key (held: again and again) on the tap's thread: step +1 up,
// -1 down, 0 mute. true takes the press from macOS; false leaves it to change this Mac's volume. take must not block.
// nil stops asking. The keys are only seen while WatchBrightKeys watches.
func SetVolumeKeys(take func(step int) bool) {
	if take == nil {
		macVolumeTake.Store(nil)
		return
	}
	macVolumeTake.Store(&take)
}

func macVolumeKey(ev uintptr, key int, down bool) uintptr {
	i, step := 0, 1
	switch key {
	case nxSoundDown:
		i, step = 1, -1
	case nxMute:
		i, step = 2, 0
	}
	if !down {
		if macVolumeTaken[i].Swap(false) {
			return 0
		}
		return ev
	}
	if t := macVolumeTake.Load(); t != nil && (*t)(step) {
		macVolumeTaken[i].Store(true)
		return 0
	}
	macVolumeTaken[i].Store(false)
	return ev
}
