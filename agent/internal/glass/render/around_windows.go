// SPDX-License-Identifier: GPL-3.0-or-later

//go:build amd64

package render

import (
	"fmt"
	"math"
	"runtime"
	"runtime/metrics"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"orbit/internal/glass/core"
)

// The PC the shell runs on, for its record. Read when someone asks for it, never at rest.

var (
	powrprof                = windows.NewLazySystemDLL("powrprof.dll")
	procOverlayScheme       = powrprof.NewProc("PowerGetEffectiveOverlayScheme")
	procSystemPower         = kernel32.NewProc("GetSystemPowerStatus")
	procEnumDisplayDevices  = user32.NewProc("EnumDisplayDevicesW")
	procEnumDisplaySettings = user32.NewProc("EnumDisplaySettingsW")
)

// surroundings are what the UI thread knows of it.
type surroundings struct {
	env    screenEnv
	set    core.Settings
	look   core.Look
	glass  string
	raster string
}

var processor = sync.OnceValues(func() (name string, mhz uint64) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `HARDWARE\DESCRIPTION\System\CentralProcessor\0`, registry.QUERY_VALUE)
	if err != nil {
		return "", 0
	}
	defer k.Close()
	name, _, _ = k.GetStringValue("ProcessorNameString")
	mhz, _, _ = k.GetIntegerValue("~MHz")
	return strings.Join(strings.Fields(name), " "), mhz
})

// cyclesPerNano is how fast a thread's cycle counter runs: at the processor's nominal speed, whatever it runs at now.
func cyclesPerNano() float64 {
	if _, mhz := processor(); mhz > 0 {
		return float64(mhz) / 1000
	}
	return 3
}

// adapters are this PC's graphics adapters by the names of their drivers.
func adapters() (out []string) {
	const class = `SYSTEM\CurrentControlSet\Control\Class\{4d36e968-e325-11ce-bfc1-08002be10318}`
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, class, registry.ENUMERATE_SUB_KEYS)
	if err != nil {
		return nil
	}
	defer k.Close()
	names, _ := k.ReadSubKeyNames(-1)
	for _, n := range names {
		a, err := registry.OpenKey(registry.LOCAL_MACHINE, class+`\`+n, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		if s, _, err := a.GetStringValue("DriverDesc"); err == nil {
			out = append(out, s)
		}
		a.Close()
	}
	return out
}

type displayDevice struct {
	size  uint32
	name  [32]uint16
	about [128]uint16
	flags uint32
	id    [128]uint16
	key   [128]uint16
}

// displays gives the adapter of the main screen, how often that shows a picture and how often each of the others does.
func displays() (draws string, hz float64, others []float64) {
	for i := uintptr(0); ; i++ {
		d := displayDevice{}
		d.size = uint32(unsafe.Sizeof(d))
		if ok, _, _ := procEnumDisplayDevices.Call(0, i, uintptr(unsafe.Pointer(&d)), 0); ok == 0 {
			return draws, hz, others
		}
		const attached, primary = 1, 4
		if d.flags&attached == 0 {
			continue
		}
		var mode [220]byte // DEVMODEW: its size at 68, the refresh rate at 184
		*(*uint16)(unsafe.Pointer(&mode[68])) = uint16(len(mode))
		const current = 0xFFFFFFFF
		rate := 0.0
		if ok, _, _ := procEnumDisplaySettings.Call(uintptr(unsafe.Pointer(&d.name)), current, uintptr(unsafe.Pointer(&mode))); ok != 0 {
			rate = float64(*(*uint32)(unsafe.Pointer(&mode[184])))
		}
		if d.flags&primary != 0 {
			draws, hz = windows.UTF16ToString(d.about[:]), rate
		} else {
			others = append(others, rate)
		}
	}
}

func powerNow() (source, mode string, saver bool) {
	var p struct {
		ac, battery, percent, saver uint8
		left, full                  uint32
	}
	source = "mains"
	if ok, _, _ := procSystemPower.Call(uintptr(unsafe.Pointer(&p))); ok != 0 {
		if p.ac == 0 {
			source = "battery"
		}
		saver = p.saver == 1
	}
	var g windows.GUID
	if procOverlayScheme.Find() != nil {
		return source, "unknown", saver
	}
	if r, _, _ := procOverlayScheme.Call(uintptr(unsafe.Pointer(&g))); r != 0 {
		return source, "unknown", saver
	}
	switch g.Data1 {
	case 0:
		mode = "balanced"
	case 0x961cc777:
		mode = "best power efficiency"
	case 0x3af9b8d9:
		mode = "better performance"
	case 0xded574b5:
		mode = "best performance"
	default:
		mode = "another"
	}
	return source, mode, saver
}

func (s *Shell) around() (a core.Around) {
	a.Cores = runtime.NumCPU()
	a.CPU, _ = processor()
	a.Graphics = adapters()
	var others []float64
	a.Draws, a.Hz, others = displays()
	a.Screens = 1 + len(others)
	if c := s.counts.Load(); c != nil {
		a.CountsMs = math.Round(float64(c.every)/1e4) / 100
	}
	if a.FramesBy = "pace"; s.byScreen() {
		a.FramesBy = "screen"
	}
	a.Power, a.PowerMode, a.Saver = powerNow()
	a.MemoryMB = math.Round(float64(privateBytes())/(1<<20)*10) / 10
	heap := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}} // without stopping the world for it
	if metrics.Read(heap); heap[0].Value.Kind() == metrics.KindUint64 {
		a.HeapMB = math.Round(float64(heap[0].Value.Uint64())/(1<<20)*10) / 10
	}
	a.Throttled = throttled
	w := s.seen.Load()
	if w == nil {
		return a
	}
	a.Screen = fmt.Sprintf("%dx%d", w.env.mon.r-w.env.mon.l, w.env.mon.b-w.env.mon.t)
	a.Scale = int(math.Round(w.env.scale() * 100))
	a.Clear, a.Moves = !w.env.opaque, !w.env.still
	a.Style, a.Rest, a.TakeKeys = string(w.set.Style), string(w.set.Rest), w.set.TakeKeys
	a.Raster = w.raster
	switch w.glass {
	case "opaque":
		a.Glass, a.GlassWhy = "opaque", "Windows' transparency effects are off, or its high contrast is on"
	case "light":
		if a.Glass, a.GlassWhy = "tint", "the graphics card was too slow or too busy for the blur, which is tried again later"; w.set.Light {
			a.GlassWhy = "chosen in the settings"
		}
	case "plain":
		a.Glass, a.GlassWhy = "blur", "without its colour effect, which can't be made here"
	default:
		a.Glass, a.GlassWhy = "blur", fmt.Sprintf("%d of the last %d openings stuttered", w.look.Slow(), w.look.Seen)
	}
	return a
}
