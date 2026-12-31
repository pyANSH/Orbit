// SPDX-License-Identifier: GPL-3.0-or-later

package platform

// macOS system layer. By topic:
//
//	system_darwin.go     computer name, Tailscale CLI, battery, uptime, idle time, keep awake, quarantine, free space
//	net_darwin.go        Network, WakeInfos
//	bluetooth_darwin.go  Accessories, PairedBluetooth (IOBluetooth)
//	actions_darwin.go    Do (power, lock, volume, media keys, ring), RunDetached, HiddenCommand, OpenBrowser/OpenPath
//	clipboard_darwin.go  clipboard (NSPasteboard)
//	media_darwin.go      now playing + control for Music and Spotify (PROTOCOL 22)
//	macsys.go            the pure parsers behind them (tested on every OS)
//
// System tools run by absolute path (never through a shell, never with PATH lookups) with a timeout.

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"orbit/internal/cocoa"
	"orbit/internal/model"
)

// toolWait bounds every system tool Orbit runs and waits for.
const toolWait = 10 * time.Second

// tool runs a system tool (absolute path) and returns its stdout; stderr becomes the error text.
func tool(timeout time.Duration, path string, args ...string) (string, error) {
	return toolIn(timeout, "", path, args...)
}

// toolIn is tool for one that reads its commands from stdin (scutil).
func toolIn(timeout time.Duration, in, path string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.WaitDelay = time.Second
	if in != "" {
		cmd.Stdin = strings.NewReader(in)
	}
	var stderr strings.Builder
	cmd.Stderr = &stderr
	began := time.Now()
	out, err := cmd.Output()
	if d := time.Since(began); d > time.Second {
		log.Printf("system: %s %v took %s", path, args, d.Round(time.Millisecond))
	}
	if err != nil {
		name := path[strings.LastIndexByte(path, '/')+1:]
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return string(out), fmt.Errorf("%s: %s", name, msg)
		}
		return string(out), fmt.Errorf("%s: %w", name, err)
	}
	return string(out), nil
}

func isFile(p string) bool { st, err := os.Stat(p); return err == nil && !st.IsDir() }

// ---- names ---------------------------------------------------------------------------------------------

var compName struct {
	sync.Mutex
	name string
	at   time.Time
}

// computerName is the name in System Settings → General → Sharing (cached 5 min): os.Hostname is the Bonjour
// name ("Alexs-MacBook-Pro.local"), not what the user calls the Mac.
func computerName() string {
	compName.Lock()
	defer compName.Unlock()
	if !compName.at.IsZero() && time.Since(compName.at) < 5*time.Minute {
		return compName.name
	}
	out, err := tool(3*time.Second, "/usr/sbin/scutil", "--get", "ComputerName")
	if err != nil {
		log.Printf("computer name: %v", err)
	}
	compName.name, compName.at = strings.TrimSpace(out), time.Now()
	return compName.name
}

// TailscaleCLI: override when it exists, else the tailscale CLI (Homebrew / standalone install: on PATH,
// /usr/local/bin, /opt/homebrew/bin), else the Mac app's own binary, which also works as the CLI.
func TailscaleCLI(override string) string {
	if override != "" && isFile(override) {
		return override
	}
	if p, err := exec.LookPath("tailscale"); err == nil {
		return p
	}
	for _, p := range []string{"/usr/local/bin/tailscale", "/opt/homebrew/bin/tailscale",
		"/Applications/Tailscale.app/Contents/MacOS/Tailscale"} {
		if isFile(p) {
			return p
		}
	}
	return ""
}

// ---- power state ---------------------------------------------------------------------------------------

var batt struct {
	sync.Mutex
	b  *model.Battery
	at time.Time
}

// Battery reads `pmset -g batt` (cached 30 s); nil on Macs without a battery.
func Battery() *model.Battery {
	batt.Lock()
	defer batt.Unlock()
	if batt.at.IsZero() || time.Since(batt.at) > 30*time.Second {
		out, err := tool(5*time.Second, "/usr/bin/pmset", "-g", "batt")
		if err != nil {
			log.Printf("battery: %v", err)
		}
		batt.b, batt.at = parsePmsetBatt(out), time.Now()
	}
	if batt.b == nil {
		return nil
	}
	b := *batt.b
	return &b
}

// Uptime is the time since boot (sysctl kern.boottime).
func Uptime() time.Duration {
	tv, err := unix.SysctlTimeval("kern.boottime")
	if err != nil {
		return 0
	}
	return time.Since(time.Unix(tv.Unix()))
}

// HibernateAvailable: macOS decides about hibernation (hibernatemode) itself; Orbit doesn't offer it.
func HibernateAvailable() bool { return false }

var idleFn struct {
	once sync.Once
	f    func(state int32, eventType uint32) float64
}

// UserIdle is the time since the last keyboard, mouse or trackpad input (CGEventSourceSecondsSinceLastEventType on
// the HID system state; no permission needed). 0 if unknown.
func UserIdle() time.Duration {
	idleFn.once.Do(func() {
		if !cocoa.Func(&idleFn.f, "CoreGraphics", "CGEventSourceSecondsSinceLastEventType") {
			idleFn.f = nil
		}
	})
	if idleFn.f == nil {
		return 0
	}
	const hidSystemState, anyInput = 1, 0xFFFFFFFF // kCGEventSourceStateHIDSystemState, kCGAnyInputEventType
	s := idleFn.f(hidSystemState, anyInput)
	if s <= 0 || s > 365*24*3600 {
		return 0
	}
	return time.Duration(s * float64(time.Second))
}

// IdleKnown: UserIdle can tell here (asked after it).
func IdleKnown() bool { return idleFn.f != nil }

// ---- keep awake (PROTOCOL 16) ----------------------------------------------------------------------------

var awake struct {
	sync.Mutex
	cmd  *exec.Cmd
	done chan struct{}
}

// SetKeepAwake keeps the Mac and its display awake (on) or lets them sleep again. It runs `caffeinate -dims -w
// <Orbit's pid>`: visible in Activity Monitor and `pmset -g assertions`, and it ends by itself when Orbit does.
// Not persisted.
func SetKeepAwake(on bool) error {
	awake.Lock()
	defer awake.Unlock()
	running := false
	if awake.done != nil {
		select {
		case <-awake.done:
		default:
			running = true
		}
	}
	if on {
		if running {
			return nil
		}
		// No timeout: it runs for as long as keep awake is on (-w ends it with Orbit).
		cmd := exec.Command("/usr/bin/caffeinate", "-dims", "-w", strconv.Itoa(os.Getpid()))
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		if err := cmd.Start(); err != nil {
			return fmt.Errorf("caffeinate: %w", err)
		}
		done := make(chan struct{})
		go func() { cmd.Wait(); close(done) }()
		awake.cmd, awake.done = cmd, done
		return nil
	}
	if running {
		awake.cmd.Process.Kill()
		select {
		case <-awake.done:
		case <-time.After(2 * time.Second):
			return errors.New("caffeinate didn't stop")
		}
	}
	awake.cmd, awake.done = nil, nil
	return nil
}

// caffeinated is one `caffeinate -s` of Orbit's (the system stays awake, the display may sleep): Coding mode's and
// the away rule's, each on its own.
type caffeinated struct {
	sync.Mutex
	cmd  *exec.Cmd
	done chan struct{}
}

var sysAwake, awayAwake caffeinated

// SetSystemAwake keeps the Mac awake while the display may sleep (Coding mode), or lets it sleep again:
// `caffeinate -s -w <Orbit's pid>`, independent of SetKeepAwake. Not persisted.
func SetSystemAwake(on bool) error { return sysAwake.set(on) }

// SetAwayAwake is the same hold for the away rule (the server's awaypower.go), independent of the other two.
func SetAwayAwake(on bool) error { return awayAwake.set(on) }

func (c *caffeinated) set(on bool) error {
	c.Lock()
	defer c.Unlock()
	running := false
	if c.done != nil {
		select {
		case <-c.done:
		default:
			running = true
		}
	}
	if on {
		if running {
			return nil
		}
		cmd := exec.Command("/usr/bin/caffeinate", "-s", "-w", strconv.Itoa(os.Getpid()))
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		if err := cmd.Start(); err != nil {
			return fmt.Errorf("caffeinate: %w", err)
		}
		done := make(chan struct{})
		go func() { cmd.Wait(); close(done) }()
		c.cmd, c.done = cmd, done
		return nil
	}
	if running {
		c.cmd.Process.Kill()
		select {
		case <-c.done:
		case <-time.After(2 * time.Second):
			return errors.New("caffeinate didn't stop")
		}
	}
	c.cmd, c.done = nil, nil
	return nil
}

// ---- files ---------------------------------------------------------------------------------------------

// MarkDownloaded puts the com.apple.quarantine attribute on a received file, so Gatekeeper checks it on first open
// like a browser download (the Mac's Mark of the Web).
func MarkDownloaded(path string) error {
	if err := unix.Setxattr(path, "com.apple.quarantine", quarantineAttr(time.Now()), 0); err != nil {
		return fmt.Errorf("quarantine %s: %w", path, err)
	}
	return nil
}

// FreeSpace returns the bytes available to this user on dir's volume.
func FreeSpace(dir string) (uint64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0, err
	}
	return uint64(st.Bavail) * uint64(st.Bsize), nil
}
