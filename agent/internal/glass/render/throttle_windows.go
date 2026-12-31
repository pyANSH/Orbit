// SPDX-License-Identifier: GPL-3.0-or-later

//go:build amd64

package render

import (
	"log"
	"os"
	"strconv"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// For development only: ORBIT_GLASS_SLOW makes a fast PC treat this process as a laptop on battery treats an app in the tray. It
// is read once at the start and is no setting. A list of "background" (Windows' efficiency mode: slow cores, low clock, coarse
// timers) and "scale=1.25" (the shell draws as on a screen of that scale). cmd/orbit-shell's installed test uses it.
const slowEnv = "ORBIT_GLASS_SLOW"

var (
	throttled   string  // what of it is on, for the record
	forcedScale float64 // 0: the screen's own

	procSetProcessInformation = kernel32.NewProc("SetProcessInformation")

	throttleOnce = sync.OnceFunc(func() {
		var on []string
		for _, w := range strings.FieldsFunc(os.Getenv(slowEnv), func(r rune) bool { return r == ',' || r == ' ' }) {
			if v, ok := strings.CutPrefix(w, "scale="); ok {
				if k, err := strconv.ParseFloat(v, 64); err == nil && k >= 1 && k <= 3 {
					forcedScale = k
					on = append(on, w)
				}
			} else if w == "background" && efficiency() {
				on = append(on, w)
			}
		}
		if throttled = strings.Join(on, " "); throttled != "" {
			log.Printf("glass: slowed down for a test: %s", throttled)
		}
	})
)

// efficiency asks Windows to run this process as it does programs in the background on battery.
func efficiency() bool {
	const powerThrottling, speed, timers, idle = 4, 1, 4, 0x40
	state := struct{ version, control, state uint32 }{1, speed | timers, speed | timers}
	windows.SetPriorityClass(windows.CurrentProcess(), idle)
	r, _, _ := procSetProcessInformation.Call(uintptr(windows.CurrentProcess()), powerThrottling, uintptr(unsafe.Pointer(&state)), unsafe.Sizeof(state))
	return r != 0
}
