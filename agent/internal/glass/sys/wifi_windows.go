// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package sys

import (
	"errors"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The networks in range, and connecting to one that Windows has a profile of (wlanapi.dll). Windows gives the list only to programs that may
// use the location and asks the user once, when the page is opened for the first time.

var (
	wlanapi = windows.NewLazySystemDLL("wlanapi.dll")

	procWlanOpenHandle     = wlanapi.NewProc("WlanOpenHandle")
	procWlanCloseHandle    = wlanapi.NewProc("WlanCloseHandle")
	procWlanEnumInterfaces = wlanapi.NewProc("WlanEnumInterfaces")
	procWlanQueryInterface = wlanapi.NewProc("WlanQueryInterface")
	procWlanSetInterface   = wlanapi.NewProc("WlanSetInterface")
	procWlanFreeMemory     = wlanapi.NewProc("WlanFreeMemory")
	procWlanNotify         = wlanapi.NewProc("WlanRegisterNotification")
	procWlanScan           = wlanapi.NewProc("WlanScan")
	procWlanNetworks       = wlanapi.NewProc("WlanGetAvailableNetworkList")
	procWlanConnect        = wlanapi.NewProc("WlanConnect")
	procWlanDisconnect     = wlanapi.NewProc("WlanDisconnect")
)

const (
	wlanListHead  = 8 // count and index, before the items
	wlanMostCards = 16
	wlanMostNets  = 1024

	wlanRadioState = 4 // wlan_intf_opcode_radio_state
	wlanPhys       = 64
	dot11On        = 1
	dot11Off       = 2

	wlanConnected  = 1 // WLAN_AVAILABLE_NETWORK's flags
	wlanHasProfile = 2

	wlanFromACM      = 8 // the source of the notifications: the connection manager
	acmScanDone      = 7
	acmScanFailed    = 8
	acmConnected     = 10 // the end of an attempt, with its reason
	acmAvailable     = 19
	acmDisconnected  = 21
	acmFirstOfOthers = 9 // 9 to 15: connections, cards and profiles that came or went

	bssInfrastructure = 1

	scanMost = 5 * time.Second // Windows ends a scan within 4
	joinMost = 25 * time.Second
)

type wlanCard struct {
	guid  windows.GUID
	desc  [256]uint16
	state uint32
}

type dot11SSID struct {
	n uint32
	b [32]byte
}

func (s *dot11SSID) text() string { return string(s.b[:min(s.n, 32)]) }

type wlanNetwork struct {
	profile          [256]uint16
	ssid             dot11SSID
	bssType, bssids  uint32
	connectable, why uint32
	phys             uint32
	phy              [8]uint32
	morePhys         uint32
	signal           uint32
	secured          uint32
	auth, cipher     uint32
	flags, reserved  uint32
}

type wlanPhy struct{ index, software, hardware uint32 }

type wlanPhyList struct {
	n   uint32
	phy [wlanPhys]wlanPhy
}

type wlanConnection struct { // WLAN_CONNECTION_PARAMETERS
	mode    uint32 // 0: a stored profile
	profile *uint16
	ssid    *dot11SSID
	bssids  unsafe.Pointer
	bssType uint32
	flags   uint32
}

type wlanNews struct { // WLAN_NOTIFICATION_DATA
	source, code uint32
	card         windows.GUID
	size         uint32
	data         unsafe.Pointer
}

type wlanAttempt struct { // WLAN_CONNECTION_NOTIFICATION_DATA
	mode    uint32
	profile [256]uint16
	ssid    dot11SSID
	bssType uint32
	secured uint32
	reason  uint32
}

func wlanCheck(r uintptr) error {
	switch e := syscall.Errno(r); e {
	case 0:
		return nil
	case windows.ERROR_ACCESS_DENIED:
		return errWifiPlace
	case windows.ERROR_SERVICE_NOT_ACTIVE: // not yet, or it starts anew: that says nothing about the PC
		return errWifiStop
	default:
		return e
	}
}

// openWlan is a variable for the tests.
var openWlan = func() (h windows.Handle, err error) {
	if procWlanOpenHandle.Find() != nil {
		return 0, errNoWifi
	}
	var version uint32
	r, _, _ := procWlanOpenHandle.Call(2, 0, uintptr(unsafe.Pointer(&version)), uintptr(unsafe.Pointer(&h)))
	return h, wlanCheck(r)
}

func closeWlan(h windows.Handle) { procWlanCloseHandle.Call(uintptr(h), 0) }

func wlanCards(h windows.Handle) ([]windows.GUID, error) {
	var list unsafe.Pointer
	if r, _, _ := procWlanEnumInterfaces.Call(uintptr(h), 0, uintptr(unsafe.Pointer(&list))); r != 0 || list == nil {
		return nil, wlanCheck(r)
	}
	defer procWlanFreeMemory.Call(uintptr(list))
	var out []windows.GUID
	for _, c := range unsafe.Slice((*wlanCard)(unsafe.Add(list, wlanListHead)), min(*(*uint32)(list), wlanMostCards)) {
		out = append(out, c.guid)
	}
	return out, nil
}

// phys is a card's radio state, one per kind of Wi-Fi it speaks.
func phys(h windows.Handle, card *windows.GUID) []wlanPhy {
	var size, kind uint32
	var data unsafe.Pointer
	r, _, _ := procWlanQueryInterface.Call(uintptr(h), uintptr(unsafe.Pointer(card)), wlanRadioState, 0,
		uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(&data)), uintptr(unsafe.Pointer(&kind)))
	if r != 0 || data == nil {
		return nil
	}
	defer procWlanFreeMemory.Call(uintptr(data))
	if size < uint32(unsafe.Sizeof(wlanPhyList{})) {
		return nil
	}
	l := (*wlanPhyList)(data)
	return append([]wlanPhy(nil), l.phy[:min(l.n, wlanPhys)]...)
}

// wlanRadio is the Wi-Fi radio as the Wi-Fi service knows it; ok false: that doesn't say either. Without wlanapi.dll,
// or without a card in its list, there is none.
func wlanRadio() (w radio, ok bool) {
	h, err := openWlan()
	if err != nil {
		return radio{}, err == errNoWifi
	}
	defer closeWlan(h)
	cards, err := wlanCards(h)
	if err != nil {
		return radio{}, false
	}
	stuck := false // its hardware switch is off
	for i := range cards {
		w.present = true
		for _, p := range phys(h, &cards[i]) {
			w.on = w.on || p.software == dot11On && p.hardware == dot11On
			stuck = stuck || p.hardware == dot11Off
		}
	}
	w.blocked = stuck && !w.on
	return w, true
}

func setWlanRadio(on bool) error {
	h, err := openWlan()
	if err != nil {
		return err
	}
	defer closeWlan(h)
	cards, err := wlanCards(h)
	if err != nil {
		return err
	}
	to := uint32(dot11Off)
	if on {
		to = dot11On
	}
	done := false
	for i := range cards {
		for _, p := range phys(h, &cards[i]) {
			p.software = to
			r, _, _ := procWlanSetInterface.Call(uintptr(h), uintptr(unsafe.Pointer(&cards[i])), wlanRadioState, unsafe.Sizeof(p), uintptr(unsafe.Pointer(&p)), 0)
			if err := wlanCheck(r); err != nil {
				return err
			}
			done = true
		}
	}
	if !done {
		return errNoWifi
	}
	return nil
}

// wlan is the connection to the Wi-Fi service while the page is in sight or a network is being connected. Closed, it costs nothing.
type wlan struct {
	halt <-chan struct{}

	mu    sync.Mutex
	h     windows.Handle
	users int
	page  bool
	ended bool
}

// scanUntil is when a running scan is over at the latest, in Unix nanoseconds; Windows says when it ended.
var scanUntil atomic.Int64

// joins are the attempts under way, by the profile they wait for.
var joins struct {
	sync.Mutex
	m map[chan uint32]string
}

var wlanProc = sync.OnceValue(func() uintptr {
	return windows.NewCallback(func(n *wlanNews, ctx uintptr) uintptr {
		if n == nil || n.source != wlanFromACM {
			return 0
		}
		switch n.code {
		case acmScanDone, acmScanFailed:
			scanUntil.Store(0)
		case acmConnected:
			if n.data != nil && n.size >= uint32(unsafe.Sizeof(wlanAttempt{})) {
				a := (*wlanAttempt)(n.data)
				name := windows.UTF16ToString(a.profile[:])
				joins.Lock()
				for c, want := range joins.m {
					if want == name {
						select {
						case c <- a.reason:
						default:
						}
					}
				}
				joins.Unlock()
			}
		default:
			if (n.code < acmFirstOfOthers || n.code > 15) && n.code != acmAvailable && n.code != acmDisconnected {
				return 0
			}
		}
		report(partWifi)
		return 0
	})
})

// use opens the connection for one more user.
func (w *wlan) use() (windows.Handle, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.useLocked()
}

func (w *wlan) useLocked() (windows.Handle, error) {
	if w.ended { // a click that came late
		return 0, ErrStopped
	}
	if w.h == 0 {
		h, err := openWlan()
		if err != nil {
			return 0, err
		}
		procWlanNotify.Call(uintptr(h), wlanFromACM, 1, wlanProc(), 0, 0, 0)
		w.h = h
	}
	w.users++
	return w.h, nil
}

func (w *wlan) drop() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.dropLocked()
}

func (w *wlan) dropLocked() {
	if w.users--; w.users == 0 {
		closeWlan(w.h) // waits for a callback that runs; none of them needs w.mu
		w.h = 0
	}
}

func (w *wlan) follow(on bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	switch {
	case on && !w.page:
		_, err := w.useLocked()
		w.page = err == nil
	case !on && w.page:
		w.page = false
		w.dropLocked()
	}
}

// end closes it for good; a join that still runs gives up its own use.
func (w *wlan) end() {
	w.follow(false)
	w.mu.Lock()
	w.ended = true
	w.mu.Unlock()
}

func (w *wlan) scan() {
	h, err := w.use()
	if err != nil {
		return
	}
	defer w.drop()
	cards, _ := wlanCards(h)
	for i := range cards {
		if r, _, _ := procWlanScan.Call(uintptr(h), uintptr(unsafe.Pointer(&cards[i])), 0, 0, 0); r == 0 {
			scanUntil.Store(time.Now().Add(scanMost).UnixNano())
		}
	}
	time.AfterFunc(scanMost+100*time.Millisecond, func() { report(partWifi) }) // in case nothing says that it ended
}

func (w *wlan) see() wifiSeen {
	h, err := w.use()
	if err != nil {
		return wifiSeen{err: wifiWords(err)}
	}
	defer w.drop()
	cards, err := wlanCards(h)
	if err != nil {
		return wifiSeen{err: wifiWords(err)}
	}
	if len(cards) == 0 {
		return wifiSeen{err: errNoWifi}
	}
	out := wifiSeen{scanning: time.Now().UnixNano() < scanUntil.Load()}
	heard := false
	for i := range cards {
		nets, e := networks(h, &cards[i])
		if e != nil {
			err = e
			continue
		}
		heard = true
		out.nets = append(out.nets, nets...)
	}
	if !heard {
		return wifiSeen{err: wifiWords(err)}
	}
	return out
}

func wifiWords(err error) error {
	if err == errWifiPlace || err == errNoWifi || err == errWifiStop {
		return err
	}
	return errWifiQuiet
}

func networks(h windows.Handle, card *windows.GUID) ([]wnet, error) {
	var list unsafe.Pointer
	r, _, _ := procWlanNetworks.Call(uintptr(h), uintptr(unsafe.Pointer(card)), 0, 0, uintptr(unsafe.Pointer(&list)))
	if err := wlanCheck(r); err != nil {
		return nil, err
	}
	if list == nil {
		return nil, nil
	}
	defer procWlanFreeMemory.Call(uintptr(list))
	var out []wnet
	all := unsafe.Slice((*wlanNetwork)(unsafe.Add(list, wlanListHead)), min(*(*uint32)(list), wlanMostNets))
	for i := range all {
		a := &all[i]
		n := wnet{iface: card.String(), ssid: a.ssid.text(), signal: int(min(a.signal, 100)), secured: a.secured != 0, connected: a.flags&wlanConnected != 0}
		if a.flags&wlanHasProfile != 0 {
			n.profile = windows.UTF16ToString(a.profile[:])
		}
		out = append(out, n)
	}
	return out, nil
}

var errJoin = errors.New("That network didn't let this PC in. Try it from Windows' own list")

func (w *wlan) join(n wnet) error {
	card, err := windows.GUIDFromString(n.iface)
	if err != nil {
		return errJoin
	}
	h, err := w.use()
	if err != nil {
		return wifiWords(err)
	}
	defer w.drop()
	got := make(chan uint32, 1)
	joins.Lock()
	if joins.m == nil {
		joins.m = map[chan uint32]string{}
	}
	joins.m[got] = n.profile
	joins.Unlock()
	defer func() {
		joins.Lock()
		delete(joins.m, got)
		joins.Unlock()
	}()
	p := wlanConnection{profile: wide(n.profile), bssType: bssInfrastructure}
	if r, _, _ := procWlanConnect.Call(uintptr(h), uintptr(unsafe.Pointer(&card)), uintptr(unsafe.Pointer(&p)), 0); r != 0 {
		return errJoin
	}
	t := time.NewTimer(joinMost)
	defer t.Stop()
	select {
	case reason := <-got:
		if reason != 0 {
			return errJoin
		}
		return nil
	case <-w.halt:
		return ErrStopped
	case <-t.C:
		return errJoin
	}
}

func (w *wlan) leave(iface string) error {
	card, err := windows.GUIDFromString(iface)
	if err != nil {
		return errWifiQuiet
	}
	h, err := w.use()
	if err != nil {
		return wifiWords(err)
	}
	defer w.drop()
	if r, _, _ := procWlanDisconnect.Call(uintptr(h), uintptr(unsafe.Pointer(&card)), 0); r != 0 {
		return errWifiQuiet
	}
	return nil
}
