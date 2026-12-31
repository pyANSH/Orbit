// SPDX-License-Identifier: GPL-3.0-or-later

//go:build amd64

package render

import (
	"runtime"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"orbit/internal/glass/core"
)

var (
	procDwmTiming            = dwmapi.NewProc("DwmGetCompositionTimingInfo")
	procGetProcessMemoryInfo = psapi.NewProc("GetProcessMemoryInfo")
	procDwmFlush             = dwmapi.NewProc("DwmFlush")
	procHeapSetInformation   = kernel32.NewProc("HeapSetInformation")
)

type memoryCounters struct {
	size, faults                                         uint32
	peakWorking, working, peakPaged, paged, peakNonPaged uintptr
	nonPaged, pagefile, peakPagefile, private            uintptr
}

func privateBytes() uint64 {
	var m memoryCounters
	m.size = uint32(unsafe.Sizeof(m))
	procGetProcessMemoryInfo.Call(uintptr(windows.CurrentProcess()), uintptr(unsafe.Pointer(&m)), uintptr(m.size))
	return uint64(m.private)
}

// giveBackHeap hands what the process' heaps keep of freed memory back to Windows. Drawing in software takes and frees much, and the heaps keep
// up to 10 MB of that for the next time, which after the shell's end doesn't come. false: Windows doesn't know this (before 8.1).
func giveBackHeap() bool {
	const optimizeResources, version = 3, 1
	info := struct{ version, flags uint32 }{version: version}
	r, _, _ := procHeapSetInformation.Call(0, optimizeResources, uintptr(unsafe.Pointer(&info)), unsafe.Sizeof(info)) // of all heaps
	return r != 0
}

// composing says whether Windows draws frames now. It doesn't while the display is off, and DwmFlush returns at once
// then.
func composing() bool { _, ok := timing(); return ok }

// dark notices that the display is off although Windows still answers: DwmFlush comes back at once then, thousands of times a
// second. Those are no frames.
type dark struct {
	refresh time.Duration
	short   int
}

func (d *dark) is(frame time.Duration) bool {
	if d.refresh == 0 {
		d.refresh = max(refreshPeriod(), time.Millisecond)
	}
	if frame >= d.refresh/4 {
		d.short = 0
		return false
	}
	d.short++
	return d.short > 8
}

func timing() (info [292]byte, ok bool) { // DWM_TIMING_INFO, packed to 1 byte: any other size is refused
	*(*uint32)(unsafe.Pointer(&info[0])) = uint32(len(info))
	hr, _, _ := procDwmTiming.Call(0, uintptr(unsafe.Pointer(&info[0])))
	return info, int32(hr) >= 0
}

func cpuTime() time.Duration {
	var created, ended, kernel, user windows.Filetime
	if windows.GetProcessTimes(windows.CurrentProcess(), &created, &ended, &kernel, &user) != nil {
		return 0
	}
	t := func(f windows.Filetime) time.Duration {
		return time.Duration(uint64(f.HighDateTime)<<32|uint64(f.LowDateTime)) * 100
	}
	return t(kernel) + t(user)
}

// panelsOf are the panels a style animates in Measure.
var panelsOf = map[core.Style][]string{
	core.Float: {core.PanelLauncher, core.PanelStatus},
	core.Bar:   {core.PanelIsland, core.PanelActions, core.PanelLauncher},
	core.Rail:  {core.PanelSide},
	core.Hub:   {core.PanelHub},
}

// Measure watches the shell for d and adds what it saw to the report. At rest it measures the CPU time of the whole
// process. With animate it opens and closes the style's panels all the while, without taking the keyboard, and
// measures the display's frame intervals too. It blocks; nothing of it runs at any other time.
func (s *Shell) Measure(d time.Duration, animate bool) core.Report {
	var frames []time.Duration
	stop, stopped := make(chan struct{}), make(chan struct{})
	if animate {
		s.wait(func() { s.measuring++ })
		go func() {
			defer close(stopped)
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			procDwmFlush.Call()
			var off dark
			for last := clock(); ; {
				select {
				case <-stop:
					return
				default:
				}
				if hr, _, _ := procDwmFlush.Call(); int32(hr) < 0 || !composing() {
					frames = nil // the display is off: these would be no frames
					return
				}
				now := clock()
				if off.is(now - last) {
					frames = nil
					return
				}
				frames = append(frames, now-last)
				last = now
			}
		}()
	} else {
		close(stopped)
	}
	from, cpu := clock(), cpuTime()
	end := time.After(d)
	if animate {
		tick := time.NewTicker(420 * time.Millisecond)
		defer tick.Stop()
		for running := true; running; {
			select {
			case <-tick.C:
				s.do(func() {
					for _, p := range panelsOf[s.set.Style] {
						s.desk.toggle(p)
					}
					s.update()
				})
			case <-end:
				running = false
			case <-s.done:
				running = false
			}
		}
	} else {
		select {
		case <-end:
		case <-s.done:
		}
	}
	took := clock() - from
	used := 100 * float64(cpuTime()-cpu) / float64(took)
	close(stop)
	<-stopped
	if animate {
		s.wait(func() { s.desk.closeAll(); s.measuring--; s.update() })
	}
	s.mu.Lock()
	keys := s.keys
	s.mu.Unlock()
	n, p99 := keys.Latency()
	s.tell(func(r *core.Report) {
		if animate {
			r.AnimFor, r.AnimCPU, r.Frames = took, used, len(frames)
			r.Missed = core.MissedOf(frames, refreshPeriod())
			r.FrameP50, r.FrameP95 = core.Percentile(frames, 50), core.Percentile(frames, 95)
		} else {
			r.IdleFor, r.IdleCPU = took, used
		}
		r.KeyCount, r.KeyP99 = n, p99
	})
	return s.Stats()
}
