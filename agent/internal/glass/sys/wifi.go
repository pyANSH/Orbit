// SPDX-License-Identifier: GPL-3.0-or-later

package sys

import (
	"cmp"
	"errors"
	"fmt"
	"hash/fnv"
	"slices"
	"strings"
	"unicode"

	"orbit/internal/glass/core"
)

// The Wi-Fi page: what Windows sees around it, as one list. Names of networks stay in memory and in the page.

// wnet is one network as one Wi-Fi card reports it. The same network comes once with its profile and once without, and once
// per card.
type wnet struct {
	iface              string // the card's GUID
	ssid               string // the bytes as they are sent, not always text
	profile            string // Windows' stored profile, "" none: only with one can it be connected without a password
	signal             int    // 0 to 100
	secured, connected bool
}

// wifiSeen is one look at the networks.
type wifiSeen struct {
	nets     []wnet
	scanning bool
	err      error
}

// Why there is no list. The words are for the page.
var (
	errWifiPlace = errors.New("Windows shows networks only to apps that may use your location. Its own list works without that")
	errNoWifi    = errors.New("No Wi-Fi in this PC")
	errWifiOff   = errors.New("Wi-Fi is off")
	errWifiStop  = errors.New("Windows' Wi-Fi service isn't running, so it can't say which networks are here")
	errWifiQuiet = errors.New("Windows doesn't answer about Wi-Fi. Try its own list")
)

// unlisted is the Wi-Fi radio when Windows' list of radios has none, by what the Wi-Fi service says of it (ok false: nothing). Only the
// service's word makes it absent: at sign-in the list may just not have it yet.
func unlisted(w radio, ok bool) radio {
	if !ok {
		return radio{unread: true}
	}
	return w
}

func netID(ssid string) string {
	h := fnv.New64a()
	h.Write([]byte(ssid))
	return fmt.Sprintf("net:%x", h.Sum64())
}

// netName is a network's name as text, without anything that could upset a line of it.
func netName(ssid string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.In(r, unicode.Bidi_Control) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(ssid, "?")))
}

// wifiNets joins the reports by name: the connected network first, then the known ones, then by strength. by has for each ID the report
// that a click works with. A hidden network has no name and isn't listed.
func wifiNets(in []wnet, busy string) (out []core.WifiNet, by map[string]wnet) {
	by = map[string]wnet{}
	at := map[string]int{}
	signal := map[string]int{}
	for _, n := range in {
		name := netName(n.ssid)
		if name == "" {
			continue
		}
		id := netID(n.ssid)
		i, ok := at[id]
		if !ok {
			i = len(out)
			at[id], by[id] = i, n
			out = append(out, core.WifiNet{ID: id, Name: name, Busy: id == busy})
		} else if had := by[id]; better(n, had) {
			by[id] = n
		}
		signal[id] = max(signal[id], n.signal)
		w := &out[i]
		w.Bars = bars(signal[id])
		w.Secured, w.Known, w.Connected = w.Secured || n.secured, w.Known || n.profile != "", w.Connected || n.connected
	}
	first := func(b bool) int {
		if b {
			return 0
		}
		return 1
	}
	slices.SortStableFunc(out, func(a, b core.WifiNet) int {
		return cmp.Or(first(a.Connected)-first(b.Connected), first(a.Known)-first(b.Known), b.Bars-a.Bars,
			strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)))
	})
	return out, by
}

// better says whether a click should rather work with n than with had.
func better(n, had wnet) bool {
	if n.connected != had.connected {
		return n.connected
	}
	if (n.profile != "") != (had.profile != "") {
		return n.profile != ""
	}
	return n.signal > had.signal
}

// wifiPage is the page for what was seen. The radio's own state comes first: with Wi-Fi off Windows still lists what it saw before.
func wifiPage(r radio, seen wifiSeen, busy string) (core.WifiList, map[string]wnet) {
	err := seen.err
	if r.present && !r.on {
		err = errWifiOff
	}
	if err != nil {
		return core.WifiList{Why: err.Error()}, nil
	}
	nets, by := wifiNets(seen.nets, busy)
	l := core.WifiList{OK: true, Scanning: seen.scanning, Nets: nets}
	if len(nets) == 0 && !seen.scanning {
		l.Why = "No network in range"
	}
	return l, by
}
