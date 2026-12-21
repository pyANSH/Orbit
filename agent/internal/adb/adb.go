// SPDX-License-Identifier: GPL-3.0-or-later

// Package adb runs Google's Android Debug Bridge for "a phone's screen on a PC" (PROTOCOL 24). Orbit never ships
// or downloads adb: it is found on this PC (config "adbPath", PATH, the standard SDK folders) and run only with the
// fixed argument lists below — version, kill-server (Orbit's own server only), pair, connect, disconnect, devices -l, exec-out screenrecord, shell pm path,
// the injector's app_process, pkill of a stuck screenrecord, an app window's capture and its pkill, push of one file
// into the phone's Download folder, the same-device check (a random hex value written to and read back from /data/local/tmp)
// and, for "Shared mouse and keyboard" (PROTOCOL 51, pointer.go), the app's pointer wake broadcast, its overlay
// appop and a forward to its pointer socket and that forward's removal — never a shell string here
// and never an arbitrary command there.
//
// Orbit runs its own adb server on ServerPort, not adb's shared 5037: any other adb on this PC (Android Studio, an
// older platform-tools on PATH, or one inside WSL, which shares Windows' loopback) whose version differs kills the
// server it finds on 5037 and starts its own, dropping the phone's wireless connection mid-stream. Every host, port, pairing code, serial, APK path, local file and phone path is
// validated before it reaches an argument.
package adb

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Package and class of the injector inside the Orbit APK (PROTOCOL 24).
const (
	Package       = "dev.orbit" // the APK's applicationId
	InjectorClass = "dev.orbit.app.mirror.Injector"
)

// Timeouts of the short commands (the first one may start adb's server, which takes a few seconds).
var (
	timeoutQuick   = 15 * time.Second // version, devices, disconnect, pm path
	timeoutConnect = 20 * time.Second
	timeoutPair    = 30 * time.Second
)

const maxOutput = 256 << 10

// ServerPort is the port of Orbit's own adb server (ANDROID_ADB_SERVER_PORT).
const ServerPort = 15037

// ---- discovery ---------------------------------------------------------------------------------------------

// Finder looks for adb; its fields are the outside world (tests replace them).
type Finder struct {
	GOOS     string
	Getenv   func(string) string
	LookPath func(string) (string, error)
	IsFile   func(string) bool
	Home     string
}

// DefaultFinder looks on this PC.
func DefaultFinder() Finder {
	home, _ := os.UserHomeDir()
	return Finder{GOOS: runtime.GOOS, Getenv: os.Getenv, LookPath: exec.LookPath, IsFile: isFile, Home: home}
}

func isFile(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular()
}

// ExeName is adb's file name on goos.
func ExeName(goos string) string {
	if goos == "windows" {
		return "adb.exe"
	}
	return "adb"
}

// Candidates lists where adb is looked for, in order: the configured path, PATH, then the standard
// platform-tools folders (Android Studio's SDK, a stand-alone platform-tools, Homebrew on a Mac).
func (f Finder) Candidates(configured string) []string {
	exe := ExeName(f.GOOS)
	var out []string
	add := func(p string) {
		if p != "" && !containsPath(out, p) {
			out = append(out, p)
		}
	}
	if configured != "" {
		add(configured)
	}
	if f.LookPath != nil {
		if p, err := f.LookPath(exe); err == nil && filepath.IsAbs(p) {
			add(p)
		}
	}
	env := func(k string) string {
		if f.Getenv == nil {
			return ""
		}
		return f.Getenv(k)
	}
	under := func(base string, parts ...string) {
		if base != "" {
			add(filepath.Join(append([]string{base}, append(parts, exe)...)...))
		}
	}
	switch f.GOOS {
	case "windows":
		under(env("LOCALAPPDATA"), "Android", "Sdk", "platform-tools")
		if env("LOCALAPPDATA") == "" && f.Home != "" {
			under(f.Home, "AppData", "Local", "Android", "Sdk", "platform-tools")
		}
		for _, pf := range []string{env("ProgramFiles"), env("ProgramFiles(x86)")} {
			under(pf, "platform-tools")
			under(pf, "Android", "platform-tools")
			under(pf, "Android", "android-sdk", "platform-tools")
		}
	case "darwin":
		under(f.Home, "Library", "Android", "sdk", "platform-tools")
		add("/opt/homebrew/bin/adb") // Homebrew's android-platform-tools; apps started from the Dock have no shell PATH
		add("/usr/local/bin/adb")
	default:
		under(f.Home, "Android", "Sdk", "platform-tools")
	}
	return out
}

func containsPath(list []string, p string) bool {
	for _, x := range list {
		if x == p {
			return true
		}
	}
	return false
}

// Find returns the first candidate that is a file, "" when adb isn't on this PC.
func (f Finder) Find(configured string) string {
	for _, p := range f.Candidates(configured) {
		if f.IsFile != nil && f.IsFile(p) {
			return p
		}
	}
	return ""
}

// CheckPath validates a path the user typed for adb: absolute, adb itself (or the platform-tools folder holding
// it) and present. It returns the cleaned path to adb.
func (f Finder) CheckPath(p string) (string, error) {
	p = strings.TrimSpace(strings.Trim(strings.TrimSpace(p), `"'`))
	exe := ExeName(f.GOOS)
	if p == "" || len(p) > 1024 || strings.ContainsAny(p, "\x00\r\n") || !filepath.IsAbs(p) {
		return "", errors.New("give the full path to " + exe)
	}
	p = filepath.Clean(p)
	if b := filepath.Base(p); b != exe && !(f.GOOS == "windows" && strings.EqualFold(b, exe)) {
		p = filepath.Join(p, exe) // the platform-tools folder
	}
	if f.IsFile == nil || !f.IsFile(p) {
		return "", fmt.Errorf("%s isn't there", p)
	}
	return p, nil
}

// ValidConfigPath: a stored adbPath is absolute and names adb (checked again by Find before it runs).
func ValidConfigPath(p, goos string) bool {
	exe := ExeName(goos)
	b := filepath.Base(p)
	return p != "" && len(p) <= 1024 && filepath.IsAbs(p) && !strings.ContainsAny(p, "\x00\r\n") && (b == exe || goos == "windows" && strings.EqualFold(b, exe))
}

// ---- validation --------------------------------------------------------------------------------------------

// Endpoint is host:port for adb pair / connect: an IP address (no zone, no name) and a port 1–65535.
func Endpoint(host string, port int) (string, error) {
	a, err := netip.ParseAddr(host)
	if err != nil || a.Zone() != "" || !a.IsValid() || a.IsUnspecified() {
		return "", errors.New("the phone has no usable IP address")
	}
	if port < 1 || port > 65535 {
		return "", errors.New("the port is a number from 1 to 65535")
	}
	return netip.AddrPortFrom(a.Unmap(), uint16(port)).String(), nil
}

// ValidSerial: a phone's serial Orbit passes to adb -s: a wireless endpoint (ValidEndpoint), or a phone on a USB
// cable as adb lists it (letters, digits, '.', '_' and '-', not starting with '-'; 4–64 characters).
func ValidSerial(s string) bool {
	return ValidEndpoint(s) || validUSB(s)
}

func validUSB(s string) bool {
	if len(s) < 4 || len(s) > 64 || !isAlnum(s[0]) {
		return false
	}
	for i := range len(s) {
		if c := s[i]; !isAlnum(c) && c != '.' && c != '_' && c != '-' {
			return false
		}
	}
	return true
}

func isAlnum(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// ValidEndpoint: a wireless serial, exactly as Endpoint writes it.
func ValidEndpoint(s string) bool {
	ap, err := netip.ParseAddrPort(s)
	if err != nil || ap.Port() == 0 || ap.Addr().Zone() != "" || ap.Addr().IsUnspecified() {
		return false
	}
	e, err := Endpoint(ap.Addr().String(), int(ap.Port()))
	return err == nil && e == s
}

// ValidCode: the six digits Wireless debugging shows under "Pair device with pairing code".
func ValidCode(c string) bool {
	if len(c) != 6 {
		return false
	}
	for i := 0; i < len(c); i++ {
		if c[i] < '0' || c[i] > '9' {
			return false
		}
	}
	return true
}

// validAPK: what `pm path` may answer — an absolute path to an .apk of plain characters, safe as one word on the
// phone's shell command line (adb shell joins arguments with spaces).
func validAPK(p string) bool {
	if !strings.HasPrefix(p, "/") || !strings.HasSuffix(p, ".apk") || len(p) > 512 || strings.Contains(p, "..") {
		return false
	}
	for i := 0; i < len(p); i++ {
		c := p[i]
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("/._~=+-", c) >= 0) {
			return false
		}
	}
	return true
}

// ---- the client --------------------------------------------------------------------------------------------

// Exec builds a command (platform.HiddenCommandContext: no console window on Windows; tests fake it).
type Exec func(ctx context.Context, name string, args ...string) *exec.Cmd

// Client runs one adb binary.
type Client struct {
	Path string
	Exec Exec
	Port int // adb server port (ANDROID_ADB_SERVER_PORT); 0 = adb's default
}

// cmd builds one adb command, pointed at the client's server port.
func (c Client) cmd(ctx context.Context, args ...string) *exec.Cmd {
	cmd := c.Exec(ctx, c.Path, args...)
	if c.Port > 0 {
		env := cmd.Env
		if env == nil {
			env = os.Environ()
		}
		cmd.Env = append(env, "ANDROID_ADB_SERVER_PORT="+strconv.Itoa(c.Port))
	}
	return cmd
}

// ErrTimeout: adb didn't finish in time.
var ErrTimeout = errors.New("adb didn't answer in time")

type capWriter struct {
	b bytes.Buffer
}

func (w *capWriter) Write(p []byte) (int, error) {
	if room := maxOutput - w.b.Len(); room > 0 {
		w.b.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

// run runs adb with args and returns its combined output.
func (c Client) run(ctx context.Context, timeout time.Duration, args ...string) (string, error) {
	if c.Path == "" || c.Exec == nil {
		return "", errors.New("adb isn't on this PC")
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := c.cmd(ctx, args...)
	var out capWriter
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return out.b.String(), ErrTimeout
	}
	return out.b.String(), err
}

// firstLine: the first non-empty line of adb's output, trimmed to 200 bytes (for messages).
func firstLine(s string) string {
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "* daemon") {
			if len(l) > 200 {
				l = l[:200]
			}
			return l
		}
	}
	return ""
}

// Version returns adb's version ("35.0.2-12147458", else its first line).
func (c Client) Version(ctx context.Context) (string, error) {
	out, err := c.run(ctx, timeoutQuick, "version")
	if err != nil {
		return "", errWith(err, out)
	}
	for _, l := range strings.Split(out, "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(l), "Version "); ok && v != "" {
			return v, nil
		}
	}
	return firstLine(out), nil
}

func errWith(err error, out string) error {
	if errors.Is(err, ErrTimeout) {
		return err
	}
	if l := firstLine(out); l != "" {
		return errors.New(strings.TrimPrefix(l, "error: "))
	}
	return err
}

// Pair runs `adb pair <host:port> <code>` (Wireless debugging → Pair device with pairing code).
func (c Client) Pair(ctx context.Context, endpoint, code string) error {
	if !ValidEndpoint(endpoint) || !ValidCode(code) {
		return errors.New("invalid address or pairing code")
	}
	out, err := c.run(ctx, timeoutPair, "pair", endpoint, code)
	if strings.Contains(out, "Successfully paired") {
		return nil
	}
	if errors.Is(err, ErrTimeout) {
		return errors.New("the phone didn't answer — check the port and that Pair device with pairing code is still open")
	}
	msg := firstLine(out)
	switch {
	case strings.Contains(msg, "Wrong password"), strings.Contains(msg, "wrong password"):
		return errors.New("wrong pairing code (or the pairing window closed) — try a new code")
	case msg == "" && err != nil:
		return err
	case msg == "":
		return errors.New("pairing didn't work")
	}
	return errors.New(strings.TrimPrefix(strings.TrimPrefix(msg, "error: "), "Failed: "))
}

// Connect runs `adb connect <host:port>`; adb exits 0 on failure too, so its answer is read.
func (c Client) Connect(ctx context.Context, endpoint string) error {
	if !ValidEndpoint(endpoint) {
		return errors.New("invalid address")
	}
	out, err := c.run(ctx, timeoutConnect, "connect", endpoint)
	l := firstLine(out)
	low := strings.ToLower(l)
	if strings.HasPrefix(low, "connected to") || strings.HasPrefix(low, "already connected to") {
		return nil
	}
	if errors.Is(err, ErrTimeout) {
		return errors.New("the phone didn't answer — check the port Wireless debugging shows")
	}
	if l == "" {
		if err != nil {
			return err
		}
		return errors.New("couldn't connect")
	}
	if strings.Contains(low, "refused") || strings.Contains(low, "failed to connect") || strings.Contains(low, "cannot connect") {
		return fmt.Errorf("couldn't connect to %s — check the port on the Wireless debugging screen (it changes when debugging is turned off and on), and pair first", endpoint)
	}
	return errors.New(strings.TrimPrefix(l, "error: "))
}

// Disconnect runs `adb disconnect <host:port>`.
func (c Client) Disconnect(ctx context.Context, endpoint string) error {
	if !ValidEndpoint(endpoint) { // a USB cable isn't disconnected by adb
		return errors.New("invalid address")
	}
	out, err := c.run(ctx, timeoutQuick, "disconnect", endpoint)
	if err != nil {
		return errWith(err, out)
	}
	return nil
}

// SharedPort is adb's own default server port, which other programs on this PC use: Orbit never stops that server.
const SharedPort = 5037

// KillServer runs `adb kill-server` against Orbit's own server (c.Port). It refuses adb's shared server: a client
// without a port of its own (0 or SharedPort) does nothing.
func (c Client) KillServer(ctx context.Context) error {
	if c.Port <= 0 || c.Port == SharedPort {
		return errors.New("not Orbithread's own adb server")
	}
	out, err := c.run(ctx, timeoutQuick, "kill-server")
	if err != nil {
		return errWith(err, out)
	}
	return nil
}

// Device is one line of `adb devices -l`.
type Device struct {
	Serial string `json:"serial"`
	State  string `json:"state"` // device | offline | unauthorized | …
	Model  string `json:"model,omitempty"`
	USB    bool   `json:"usb,omitempty"` // on a USB cable (`usb:` in the listing)
}

// ParseDevices reads `adb devices -l`.
func ParseDevices(out string) []Device {
	var list []Device
	for _, l := range strings.Split(out, "\n") {
		f := strings.Fields(l)
		if len(f) < 2 || strings.HasPrefix(l, "List of devices") || strings.HasPrefix(l, "*") {
			continue
		}
		d := Device{Serial: f[0], State: f[1]}
		for _, kv := range f[2:] {
			if m, ok := strings.CutPrefix(kv, "model:"); ok {
				d.Model = strings.ReplaceAll(m, "_", " ")
			}
			if strings.HasPrefix(kv, "usb:") {
				d.USB = true
			}
		}
		list = append(list, d)
	}
	return list
}

// Devices runs `adb devices -l`.
func (c Client) Devices(ctx context.Context) ([]Device, error) {
	out, err := c.run(ctx, timeoutQuick, "devices", "-l")
	if err != nil {
		return nil, errWith(err, out)
	}
	return ParseDevices(out), nil
}

// State is the serial's state in `adb devices -l` ("" = not listed).
func (c Client) State(ctx context.Context, serial string) (string, error) {
	list, err := c.Devices(ctx)
	if err != nil {
		return "", err
	}
	for _, d := range list {
		if d.Serial == serial {
			return d.State, nil
		}
	}
	return "", nil
}

// RecordOpts are screenrecord's options.
type RecordOpts struct {
	Kbps      int
	W, H      int    // 0 = the display's own size
	TimeLimit bool   // pass --time-limit 0 (no 3-minute limit; older Androids refuse it)
	APK       string // set: record with Orbit's own capture from this APK instead of screenrecord
	Framed    bool   // with APK: ask for the framed stream (framed.go; an older app ignores it)
	MaxSide   int    // with Framed: the capture fits the screen within this itself and follows rotation (0 = W × H)
	FPS       int    // with Framed: frames per second at most (0 = the capture's default, 60)
	Fixed     bool   // with Framed: no bitrate brake of the capture's own (for measuring a link)
	Win       string // with APK: an app window with this id (AppWindowClass): a display of its own, W × H at DPI, framed
	DPI       int    // with Win: the display's density
	App       string // with Win: the app started on it ("" = none)
}

// AppWindowClass is an app window: one app on a display of its own, streamed like the phone's screen (PROTOCOL 24).
const AppWindowClass = "dev.orbit.app.mirror.AppWindow"

// ValidWin: an app window's id, 4–32 ASCII letters, digits, '-' and '_' (it goes on the phone's command line).
func ValidWin(s string) bool {
	if len(s) < 4 || len(s) > 32 {
		return false
	}
	for i := range len(s) {
		if c := s[i]; !isAlnum(c) && c != '-' && c != '_' {
			return false
		}
	}
	return true
}

// windowArgs: `-s <serial> exec-out CLASSPATH=<apk> app_process / dev.orbit.app.mirror.AppWindow win=<id> <kbps> <w> <h>
// <dpi> [max=N] [fps=N] [app=<package>] [fixed]`.
func windowArgs(serial string, o RecordOpts) ([]string, error) {
	if !ValidWin(o.Win) || !validAPK(o.APK) || o.W < 16 || o.H < 16 || o.DPI < 72 || o.DPI > 640 || o.App != "" && !ValidPackage(o.App) {
		return nil, errors.New("invalid app window options")
	}
	args := []string{"-s", serial, "exec-out", "CLASSPATH=" + o.APK, "app_process", "/", AppWindowClass, "win=" + o.Win,
		strconv.Itoa(o.Kbps), strconv.Itoa(o.W), strconv.Itoa(o.H), strconv.Itoa(o.DPI)}
	if o.MaxSide > 0 {
		args = append(args, "max="+strconv.Itoa(o.MaxSide))
	}
	if o.FPS > 0 {
		args = append(args, "fps="+strconv.Itoa(o.FPS))
	}
	if o.App != "" {
		args = append(args, "app="+o.App)
	}
	if o.Fixed {
		args = append(args, "fixed")
	}
	return args, nil
}

// CaptureClass is Orbit's own screen capture inside its APK, for phones whose screenrecord is missing or crashes.
const CaptureClass = "dev.orbit.app.mirror.Capture"

// RecordArgs: `-s <serial> exec-out screenrecord --output-format=h264 --bit-rate N [--size WxH] [--time-limit 0] -`,
// or with o.APK `-s <serial> exec-out CLASSPATH=<apk> app_process / dev.orbit.app.mirror.Capture <kbps> <w> <h>`
// (the same H.264 Annex B stream on stdout), plus `framed [max=N] [fps=N]` with o.Framed (framed.go).
func RecordArgs(serial string, o RecordOpts) ([]string, error) {
	if !ValidSerial(serial) {
		return nil, errors.New("invalid serial")
	}
	if o.Kbps < 100 || o.Kbps > 100000 || o.W < 0 || o.H < 0 || o.W > 8192 || o.H > 8192 || o.MaxSide < 0 || o.MaxSide > 8192 || o.FPS < 0 || o.FPS > 240 {
		return nil, errors.New("invalid screenrecord options")
	}
	if o.Win != "" {
		return windowArgs(serial, o)
	}
	if o.APK != "" {
		if !validAPK(o.APK) {
			return nil, errors.New("invalid APK path")
		}
		args := []string{"-s", serial, "exec-out", "CLASSPATH=" + o.APK, "app_process", "/", CaptureClass,
			strconv.Itoa(o.Kbps), strconv.Itoa(o.W), strconv.Itoa(o.H)}
		if o.Framed {
			args = append(args, "framed")
			if o.MaxSide > 0 {
				args = append(args, "max="+strconv.Itoa(o.MaxSide))
			}
			if o.FPS > 0 {
				args = append(args, "fps="+strconv.Itoa(o.FPS))
			}
			if o.Fixed {
				args = append(args, "fixed")
			}
		}
		return args, nil
	}
	args := []string{"-s", serial, "exec-out", "screenrecord", "--output-format=h264", "--bit-rate", strconv.Itoa(o.Kbps * 1000)}
	if o.W > 0 && o.H > 0 {
		args = append(args, "--size", strconv.Itoa(o.W)+"x"+strconv.Itoa(o.H))
	}
	if o.TimeLimit {
		args = append(args, "--time-limit", "0")
	}
	return append(args, "-"), nil
}

// ScreenRecord returns the screenrecord command (not started): its stdout is the H.264 Annex B stream (and, in
// exec-out's raw mode, screenrecord's own error text).
func (c Client) ScreenRecord(ctx context.Context, serial string, o RecordOpts) (*exec.Cmd, error) {
	args, err := RecordArgs(serial, o)
	if err != nil {
		return nil, err
	}
	if c.Path == "" || c.Exec == nil {
		return nil, errors.New("adb isn't on this PC")
	}
	return c.cmd(ctx, args...), nil
}

// StopRecorder runs `adb -s <serial> shell pkill screenrecord; pkill -f dev.orbit.app.mirror.Captur[e]`: a recorder
// left running on the phone after its stream was cut (it keeps the encoder) makes the next one fail. Errors are
// ignored; there may be none running. (The bracket keeps pkill -f from matching the shell running it.)
func (c Client) StopRecorder(ctx context.Context, serial string) {
	if ValidSerial(serial) {
		c.run(ctx, timeoutQuick, "-s", serial, "shell", "pkill screenrecord; pkill -f "+CaptureClass[:len(CaptureClass)-1]+"[e]")
	}
}

// StopWindow runs `adb -s <serial> shell pkill -f 'dev.orbit.app.mirror.AppWindo[w] win=<id> '`: the app window's
// capture, if it outlived its stream (a dropped Wi-Fi leaves adb's connection open), so its display and app go.
// Errors are ignored.
func (c Client) StopWindow(ctx context.Context, serial, win string) {
	if ValidSerial(serial) && ValidWin(win) {
		c.run(ctx, timeoutQuick, "-s", serial, "shell", "pkill -f '"+AppWindowClass[:len(AppWindowClass)-1]+"[w] win="+win+" '")
	}
}

// AudioClass is the Orbit app's capture of the phone's sound (Android 11+), for hearing the phone on the PC.
const AudioClass = "dev.orbit.app.mirror.Audio"

// AudioMagic starts the audio capture's stdout; raw PCM (48 kHz, stereo, s16le) follows. Anything else is its error.
const AudioMagic = "ORBA1\n"

// Audio returns `adb -s <serial> exec-out CLASSPATH=<apk> app_process / dev.orbit.app.mirror.Audio` (not started).
func (c Client) Audio(ctx context.Context, serial, apk string) (*exec.Cmd, error) {
	if !ValidSerial(serial) || !validAPK(apk) {
		return nil, errors.New("invalid serial or APK path")
	}
	if c.Path == "" || c.Exec == nil {
		return nil, errors.New("adb isn't on this PC")
	}
	return c.cmd(ctx, "-s", serial, "exec-out", "CLASSPATH="+apk, "app_process", "/", AudioClass), nil
}

// StopAudio runs `adb -s <serial> shell pkill -f dev.orbit.app.mirror.Audi[o]`: one left from a cut stream keeps
// the phone's sound off its speaker. Errors are ignored.
func (c Client) StopAudio(ctx context.Context, serial string) {
	if ValidSerial(serial) {
		c.run(ctx, timeoutQuick, "-s", serial, "shell", "pkill -f "+AudioClass[:len(AudioClass)-1]+"[o]")
	}
}

// Lost reports adb output that means the connection to the phone dropped (not that the command failed on it):
// adb's server was restarted, or the phone isn't connected any more.
func Lost(out string) bool {
	l := strings.ToLower(out)
	if strings.Contains(l, "device '") && strings.Contains(l, "not found") {
		return true
	}
	for _, s := range []string{"daemon not running", "no devices/emulators", "device offline", "protocol fault", "cannot connect to daemon"} {
		if strings.Contains(l, s) {
			return true
		}
	}
	return false
}

// Crashed reports screenrecord output that means it crashed on the phone.
func Crashed(out string) bool {
	l := strings.ToLower(out)
	return strings.Contains(l, "segmentation fault") || strings.Contains(l, "aborted") || strings.Contains(l, "sigsegv")
}

// NoRecorder reports screenrecord output that means the phone has no working screenrecord: it crashed, or it
// isn't there (some builds leave it out).
func NoRecorder(out string) bool {
	l := strings.ToLower(out)
	return Crashed(out) || strings.Contains(l, "screenrecord: not found") || strings.Contains(l, "screenrecord: inaccessible or not found")
}

// CaptureMissing reports capture output that means the phone's Orbit app is too old to have the capture class.
func CaptureMissing(out string) bool {
	return strings.Contains(out, "ClassNotFoundException") || strings.Contains(out, "Could not find class")
}

// ErrNotInstalled: Orbit isn't installed on the phone (input needs its injector).
var ErrNotInstalled = errors.New("Orbithread isn't installed on the phone")

// ParsePackagePath picks base.apk (else the first APK) from `pm path` output; "" when there's none or it looks odd.
func ParsePackagePath(out string) string {
	first := ""
	for _, l := range strings.Split(out, "\n") {
		p, ok := strings.CutPrefix(strings.TrimSpace(l), "package:")
		if !ok || !validAPK(p) {
			continue
		}
		if strings.HasSuffix(p, "/base.apk") {
			return p
		}
		if first == "" {
			first = p
		}
	}
	return first
}

// checkFile: where SameDevice leaves its one-time value on the phone (the shell user's own folder, which apps can't
// read).
const checkFile = "/data/local/tmp/.orbit-same-device"

// SameDevice tells whether other (an endpoint just connected over the home network) reaches the same phone as
// trusted (the endpoint reached through Tailscale). adb proves the PC to the phone, never the phone to the PC: any
// device at that address that answers adb's handshake is listed as "device". So a random value is written on the
// phone through trusted and must be read back through other; the read also deletes it.
func (c Client) SameDevice(ctx context.Context, trusted, other string) bool {
	if !ValidSerial(trusted) || !ValidSerial(other) || trusted == other {
		return false
	}
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return false
	}
	want := hex.EncodeToString(b)
	if _, err := c.run(ctx, timeoutQuick, "-s", trusted, "shell", "echo", want, ">", checkFile); err != nil {
		return false
	}
	out, err := c.run(ctx, timeoutQuick, "-s", other, "shell", "cat", checkFile, ";", "rm", "-f", checkFile)
	if err != nil || strings.TrimSpace(out) != want {
		c.run(ctx, timeoutQuick, "-s", trusted, "shell", "rm", "-f", checkFile) // best effort
		return false
	}
	return true
}

// PackagePath runs `adb -s <serial> shell pm path dev.orbit`.
func (c Client) PackagePath(ctx context.Context, serial string) (string, error) {
	if !ValidSerial(serial) {
		return "", errors.New("invalid serial")
	}
	out, err := c.run(ctx, timeoutQuick, "-s", serial, "shell", "pm", "path", Package)
	if p := ParsePackagePath(out); p != "" {
		return p, nil
	}
	if errors.Is(err, ErrTimeout) {
		return "", err
	}
	if strings.Contains(out, "package:") { // there, but at a path we won't put on a command line
		return "", errors.New("unexpected path of the Orbithread app on the phone")
	}
	return "", ErrNotInstalled
}

// InjectorArgs: `-s <serial> shell CLASSPATH=<apk> app_process / dev.orbit.app.mirror.Injector`.
func InjectorArgs(serial, apk string) ([]string, error) {
	if !ValidSerial(serial) || !validAPK(apk) {
		return nil, errors.New("invalid serial or APK path")
	}
	return []string{"-s", serial, "shell", "CLASSPATH=" + apk, "app_process", "/", InjectorClass}, nil
}

// WindowInjectorArgs: InjectorArgs plus `display=<n>`, the injector of an app window's display n.
func WindowInjectorArgs(serial, apk string, display int) ([]string, error) {
	args, err := InjectorArgs(serial, apk)
	if err != nil || display < 1 || display > 1_000_000 {
		return nil, errors.New("invalid serial, APK path or display")
	}
	return append(args, "display="+strconv.Itoa(display)), nil
}

// Injector returns the injector command (not started): one command per line on stdin, events on stdout. display > 0:
// an app window's display instead of the phone's screen.
func (c Client) Injector(ctx context.Context, serial, apk string, display int) (*exec.Cmd, error) {
	args, err := InjectorArgs(serial, apk)
	if display > 0 {
		args, err = WindowInjectorArgs(serial, apk, display)
	}
	if err != nil {
		return nil, err
	}
	if c.Path == "" || c.Exec == nil {
		return nil, errors.New("adb isn't on this PC")
	}
	return c.cmd(ctx, args...), nil
}

// ---- files onto the phone: push ------------------------------------------------------------------------------

// DownloadDir is the only folder on the phone files are pushed into (its Download folder).
const DownloadDir = "/sdcard/Download/"

// MaxNameBytes caps a pushed file's name (ext4 / f2fs allow 255 bytes; room is left for " (999)").
const MaxNameBytes = 200

// ValidName: a file name (no folder) safe to push: UTF-8, not empty, at most MaxNameBytes, no path separators,
// control or format characters, none of the characters FAT-style storage refuses, not starting with "." or "-",
// not ending with " " or ".".
func ValidName(n string) bool {
	if n == "" || len(n) > MaxNameBytes || !utf8.ValidString(n) || n[0] == '.' || n[0] == '-' || strings.HasSuffix(n, " ") || strings.HasSuffix(n, ".") {
		return false
	}
	return !strings.ContainsFunc(n, func(r rune) bool {
		return r < 0x20 || r == 0x7f || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == utf8.RuneError || strings.ContainsRune(`<>:"/\|?*`, r)
	})
}

// ValidPushTarget: DownloadDir + a valid name, nothing else.
func ValidPushTarget(p string) bool {
	n, ok := strings.CutPrefix(p, DownloadDir)
	return ok && ValidName(n)
}

// validLocal: the PC side of a push — an absolute, clean path of plain text that can't be read as an option.
func validLocal(p string) bool {
	return p != "" && len(p) <= 4096 && filepath.IsAbs(p) && filepath.Clean(p) == p && !strings.HasPrefix(p, "-") &&
		utf8.ValidString(p) && !strings.ContainsFunc(p, func(r rune) bool { return r < 0x20 || r == 0x7f })
}

// PushArgs: `-s <serial> push <local file> /sdcard/Download/<name>`.
func PushArgs(serial, local, remote string) ([]string, error) {
	if !ValidSerial(serial) || !validLocal(local) || !ValidPushTarget(remote) {
		return nil, errors.New("invalid serial, file or phone path")
	}
	return []string{"-s", serial, "push", local, remote}, nil
}

// Push runs `adb -s <serial> push <local> <remote>` (adb's sync protocol: the phone path never meets a shell);
// timeout covers the whole copy.
func (c Client) Push(ctx context.Context, serial, local, remote string, timeout time.Duration) error {
	args, err := PushArgs(serial, local, remote)
	if err != nil {
		return err
	}
	out, err := c.run(ctx, timeout, args...)
	if err == nil {
		return nil
	}
	if errors.Is(err, ErrTimeout) {
		return errors.New("copying to the phone took too long")
	}
	if l := lastLine(out); l != "" {
		return errors.New(strings.TrimPrefix(strings.TrimPrefix(l, "adb: "), "error: "))
	}
	return err
}

// lastLine: the last non-empty line (adb push prints progress first, its error last), 200 bytes at most.
func lastLine(s string) string {
	ls := strings.Split(s, "\n")
	for i := len(ls) - 1; i >= 0; i-- {
		if l := strings.TrimSpace(ls[i]); l != "" {
			if len(l) > 200 {
				l = l[:200]
			}
			return l
		}
	}
	return ""
}

// ValidPackage: an Android application id — two or more parts of ASCII letters, digits and _, each starting with a
// letter, ≤ 255 bytes. What the injector's launch and icon commands accept.
func ValidPackage(p string) bool {
	if len(p) < 3 || len(p) > 255 {
		return false
	}
	parts := strings.Split(p, ".")
	if len(parts) < 2 {
		return false
	}
	for _, s := range parts {
		if s == "" || !(s[0] >= 'a' && s[0] <= 'z' || s[0] >= 'A' && s[0] <= 'Z') {
			return false
		}
		for i := 0; i < len(s); i++ {
			c := s[i]
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_') {
				return false
			}
		}
	}
	return true
}
