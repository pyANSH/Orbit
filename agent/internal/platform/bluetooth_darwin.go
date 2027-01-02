// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"context"
	"errors"
	"log"
	"sort"
	"strings"
	"sync"

	"orbit/internal/cocoa"
	"orbit/internal/model"
)

// btPaired is one device of [IOBluetoothDevice pairedDevices].
type btPaired struct {
	id, name  string
	connected bool
	class     int64
}

var errNoIOBluetooth = errors.New("bluetooth: IOBluetooth is not available")

// btScan reads the paired devices from IOBluetooth (read-only: name, address, class of device, connected). The Info.plist of the app must carry NSBluetoothAlwaysUsageDescription (macOS asks once).
func btScan(ctx context.Context) ([]btPaired, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var out []btPaired
	var err error
	cocoa.Pool(func() {
		cocoa.Load("IOBluetooth")
		cls := cocoa.Class("IOBluetoothDevice")
		if cls == 0 {
			err = errNoIOBluetooth
			return
		}
		for _, d := range cocoa.Items(cocoa.Send(cls, "pairedDevices")) {
			if d == 0 {
				continue
			}
			id := btAddrID(cocoa.GoString(cocoa.Send(d, "addressString")))
			if id == "" {
				continue
			}
			p := btPaired{id: id, name: strings.TrimSpace(cocoa.GoString(cocoa.Send(d, "name"))),
				connected: cocoa.Get[bool](d, "isConnected"), class: int64(cocoa.Get[uint32](d, "classOfDevice"))}
			out = append(out, p)
		}
	})
	return out, err
}

// PairedBluetooth lists the Bluetooth devices paired with this Mac and whether each is connected right now.
func PairedBluetooth(ctx context.Context) ([]BTDevice, error) {
	devs, err := btScan(ctx)
	if err != nil {
		return nil, err
	}
	var out []BTDevice
	for _, d := range devs {
		if d.name != "" {
			out = append(out, BTDevice{ID: d.id, Name: d.name, Connected: d.connected})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !strings.EqualFold(out[i].Name, out[j].Name) {
			return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// Accessories lists every Bluetooth device paired with this Mac, connected or not, with its kind (name, then
// class of device) and connection state. The registry tracks observed connections. A connected accessory's battery is what macOS shows for it
// (btbattery_darwin.go: ioreg, system_profiler); one macOS doesn't report has none, rather than a guess. No ring:
// audio.Ring is Windows only.
func Accessories(ctx context.Context) []model.Accessory {
	devs, err := btScan(ctx)
	btLog(ctx, err)
	var levels map[string]int
	for _, d := range devs {
		if d.connected {
			levels = btBatteries()
			break
		}
	}
	out := make([]model.Accessory, 0, len(devs))
	for _, d := range devs {
		name := cleanBTName(d.name)
		if name == "" {
			name = "Bluetooth device"
		}
		kind := guessKind(name, d.class, 0)
		if (d.class>>8)&0x1f == 0x02 { // a phone even if its name resembles an accessory
			kind = "phone"
		}
		a := model.Accessory{ID: d.id, Name: name, Kind: kind, Connected: d.connected}
		if n, ok := levels[d.id]; ok && d.connected {
			a.Battery = &model.Battery{Level: n}
		}
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Connected != out[j].Connected {
			return out[i].Connected
		}
		if !strings.EqualFold(out[i].Name, out[j].Name) {
			return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
		}
		return out[i].ID < out[j].ID
	})
	return out
}

var btLastErr struct {
	sync.Mutex
	msg string
}

// btLog logs a scan failure once per distinct message (not every poll); a caller cancelling is no failure.
func btLog(ctx context.Context, err error) {
	if ctx.Err() != nil {
		return
	}
	msg := ""
	if err != nil {
		msg = err.Error()
	}
	btLastErr.Lock()
	defer btLastErr.Unlock()
	if msg != btLastErr.msg && msg != "" {
		log.Printf("bluetooth accessories: %s", msg)
	}
	btLastErr.msg = msg
}
