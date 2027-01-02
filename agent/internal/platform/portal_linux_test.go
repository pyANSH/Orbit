// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package platform

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

func TestDecodePortalStreams(t *testing.T) {
	// As godbus decodes a(ua{sv}) off the wire: structs are []any, (ii) too.
	wire := dbus.MakeVariant([][]any{
		{uint32(44), map[string]dbus.Variant{
			"position":    dbus.MakeVariant([]any{int32(1920), int32(0)}),
			"size":        dbus.MakeVariant([]any{int32(2560), int32(1440)}),
			"source_type": dbus.MakeVariant(uint32(1)),
		}},
		{uint32(45), map[string]dbus.Variant{"size": dbus.MakeVariant([]any{int32(1920), int32(1080)})}},
		{uint32(46), map[string]dbus.Variant{}}, // no size: dropped
	})
	got := decodePortalStreams(wire)
	want := []portalStream{{Node: 44, X: 1920, W: 2560, H: 1440, HasPos: true}, {Node: 45, W: 1920, H: 1080}}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("got %+v", got)
	}
	if decodePortalStreams(dbus.Variant{}) != nil || decodePortalStreams(dbus.MakeVariant("x")) != nil {
		t.Fatal("garbage decoded")
	}
}

func TestProcGrabber(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	// 2×2 frames of 16 bytes: a steady stream, then a process that dies after one frame.
	script := `i=0; while :; do printf '%016d' $i; i=$((i+1)); sleep 0.02; done`
	launches := 0
	g, err := newProcGrabber(2, 2, func(cursor bool) (*exec.Cmd, io.ReadCloser, *capTail, error) {
		launches++
		return startCapture(sh, []string{"-c", script}, nil, 1)
	}, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	f, err := g.GrabRaw()
	if err != nil || f.W != 2 || f.H != 2 || f.Stride != 8 || !f.BGRA || len(f.Pix) != 16 {
		t.Fatalf("frame %+v %v", f, err)
	}
	first := string(f.Pix)
	for end := time.Now().Add(10 * time.Second); string(f.Pix) <= first && time.Now().Before(end); { // a busy machine is slow
		time.Sleep(20 * time.Millisecond)
		if f, err = g.GrabRaw(); err != nil {
			t.Fatal(err)
		}
	}
	if string(f.Pix) <= first {
		t.Fatalf("no newer frame: %q then %q", first, f.Pix)
	}
	img, err := g.Grab()
	if err != nil || img.Rect.Dx() != 2 || img.Pix[3] != 0xFF {
		t.Fatalf("Grab: %v", err)
	}
	g.HideCursor(true) // restarts the process
	if _, err := g.GrabRaw(); err != nil || launches != 2 {
		t.Fatalf("after HideCursor: %v, %d launches", err, launches)
	}
	g.Close()
	g.Close()
	if _, err := g.GrabRaw(); err == nil {
		t.Fatal("grab after Close")
	}

	g, err = newProcGrabber(2, 2, func(bool) (*exec.Cmd, io.ReadCloser, *capTail, error) {
		return startCapture(sh, []string{"-c", `printf '%016d' 1 >&3; echo "pipeline: boom" >&2; exit 3`}, nil, 3)
	}, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	deadline := time.Now().Add(3 * time.Second)
	for {
		_, err = g.GrabRaw()
		if err != nil || time.Now().After(deadline) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !errors.Is(err, ErrCaptureLost) || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("dead process: %v", err)
	}

	// A process that fails before its first frame fails the open with its stderr.
	_, err = newProcGrabber(2, 2, func(bool) (*exec.Cmd, io.ReadCloser, *capTail, error) {
		return startCapture(sh, []string{"-c", `echo "no element pipewiresrc" >&2; exit 1`}, nil, 1)
	}, nil, false)
	if err == nil || !strings.Contains(err.Error(), "pipewiresrc") {
		t.Fatalf("early death: %v", err)
	}
}

// ---- fake portal on a private bus ----------------------------------------------------------------------

type fakePortal struct {
	conn    *dbus.Conn
	mu      sync.Mutex
	calls   []string
	opts    map[string]map[string]dbus.Variant // last options per method
	cancel  bool
	token   int
	session dbus.ObjectPath
	keep    []*os.File // fds handed out stay open until the test ends
}

func (p *fakePortal) record(s string, opts map[string]dbus.Variant) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls = append(p.calls, s)
	if opts != nil {
		p.opts[strings.Fields(s)[0]] = opts
	}
}

func (p *fakePortal) opt(method string) map[string]dbus.Variant {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.opts[method]
}

// respond answers a request after its reply went out, like the real portal.
func (p *fakePortal) respond(sender dbus.Sender, opts map[string]dbus.Variant, code uint32, res map[string]dbus.Variant) dbus.ObjectPath {
	path := dbus.ObjectPath(portalRequestPath(string(sender), vString(opts["handle_token"])))
	go func() {
		time.Sleep(20 * time.Millisecond)
		p.conn.Emit(path, ifaceRequest+".Response", code, res)
	}()
	return path
}

type fakeProps struct{ p *fakePortal }

func (f fakeProps) Get(iface, name string) (dbus.Variant, *dbus.Error) {
	switch iface + "." + name {
	case ifaceCast + ".version":
		return dbus.MakeVariant(uint32(5)), nil
	case ifaceRemote + ".version":
		return dbus.MakeVariant(uint32(2)), nil
	case ifaceRemote + ".AvailableDeviceTypes":
		return dbus.MakeVariant(uint32(7)), nil
	case ifaceCast + ".AvailableCursorModes":
		return dbus.MakeVariant(uint32(7)), nil
	}
	return dbus.Variant{}, dbus.MakeFailedError(errors.New("no such property"))
}

type fakeRemote struct{ p *fakePortal }

func (f fakeRemote) CreateSession(sender dbus.Sender, opts map[string]dbus.Variant) (dbus.ObjectPath, *dbus.Error) {
	f.p.record("CreateSession", opts)
	sess := dbus.ObjectPath(portalSessionPath(string(sender), vString(opts["session_handle_token"])))
	f.p.mu.Lock()
	f.p.session = sess
	f.p.mu.Unlock()
	f.p.conn.Export(fakeSession{f.p}, sess, ifaceSession)
	return f.p.respond(sender, opts, 0, map[string]dbus.Variant{"session_handle": dbus.MakeVariant(string(sess))}), nil
}

func (f fakeRemote) SelectDevices(sender dbus.Sender, s dbus.ObjectPath, opts map[string]dbus.Variant) (dbus.ObjectPath, *dbus.Error) {
	f.p.record("SelectDevices", opts)
	return f.p.respond(sender, opts, 0, map[string]dbus.Variant{}), nil
}

func (f fakeRemote) Start(sender dbus.Sender, s dbus.ObjectPath, parent string, opts map[string]dbus.Variant) (dbus.ObjectPath, *dbus.Error) {
	f.p.record("Start", opts)
	f.p.mu.Lock()
	cancel := f.p.cancel
	f.p.token++
	tok := fmt.Sprintf("tok%d", f.p.token)
	f.p.mu.Unlock()
	if cancel {
		return f.p.respond(sender, opts, 1, map[string]dbus.Variant{}), nil
	}
	streams := []struct {
		Node  uint32
		Props map[string]dbus.Variant
	}{
		{61, map[string]dbus.Variant{"position": dbus.MakeVariant(struct{ X, Y int32 }{1920, 0}),
			"size": dbus.MakeVariant(struct{ W, H int32 }{1280, 1024})}},
		{60, map[string]dbus.Variant{"position": dbus.MakeVariant(struct{ X, Y int32 }{0, 0}),
			"size": dbus.MakeVariant(struct{ W, H int32 }{1920, 1080})}},
	}
	return f.p.respond(sender, opts, 0, map[string]dbus.Variant{"devices": dbus.MakeVariant(uint32(3)),
		"streams": dbus.MakeVariant(streams), "restore_token": dbus.MakeVariant(tok)}), nil
}

func (f fakeRemote) NotifyPointerMotionAbsolute(s dbus.ObjectPath, o map[string]dbus.Variant, stream uint32, x, y float64) *dbus.Error {
	f.p.record(fmt.Sprintf("abs %d %g %g", stream, x, y), nil)
	return nil
}

func (f fakeRemote) NotifyPointerMotion(s dbus.ObjectPath, o map[string]dbus.Variant, dx, dy float64) *dbus.Error {
	f.p.record(fmt.Sprintf("rel %g %g", dx, dy), nil)
	return nil
}

func (f fakeRemote) NotifyPointerButton(s dbus.ObjectPath, o map[string]dbus.Variant, button int32, state uint32) *dbus.Error {
	f.p.record(fmt.Sprintf("button %#x %d", button, state), nil)
	return nil
}

func (f fakeRemote) NotifyPointerAxisDiscrete(s dbus.ObjectPath, o map[string]dbus.Variant, axis uint32, steps int32) *dbus.Error {
	f.p.record(fmt.Sprintf("axis %d %d", axis, steps), nil)
	return nil
}

func (f fakeRemote) NotifyKeyboardKeycode(s dbus.ObjectPath, o map[string]dbus.Variant, code int32, state uint32) *dbus.Error {
	f.p.record(fmt.Sprintf("key %d %d", code, state), nil)
	return nil
}

func (f fakeRemote) NotifyKeyboardKeysym(s dbus.ObjectPath, o map[string]dbus.Variant, sym int32, state uint32) *dbus.Error {
	f.p.record(fmt.Sprintf("sym %#x %d", sym, state), nil)
	return nil
}

type fakeCast struct{ p *fakePortal }

func (f fakeCast) SelectSources(sender dbus.Sender, s dbus.ObjectPath, opts map[string]dbus.Variant) (dbus.ObjectPath, *dbus.Error) {
	f.p.record("SelectSources", opts)
	return f.p.respond(sender, opts, 0, map[string]dbus.Variant{}), nil
}

func (f fakeCast) OpenPipeWireRemote(s dbus.ObjectPath, opts map[string]dbus.Variant) (dbus.UnixFD, *dbus.Error) {
	f.p.record("OpenPipeWireRemote", nil)
	r, w, err := os.Pipe()
	if err != nil {
		return -1, dbus.MakeFailedError(err)
	}
	w.Close()
	f.p.mu.Lock()
	f.p.keep = append(f.p.keep, r)
	f.p.mu.Unlock()
	return dbus.UnixFD(r.Fd()), nil
}

type fakeSession struct{ p *fakePortal }

func (f fakeSession) Close() *dbus.Error {
	f.p.record("Session.Close", nil)
	return nil
}

// privateBus starts a dbus-daemon for the test and points the session bus at it.
func privateBus(t *testing.T) {
	t.Helper()
	daemon, err := exec.LookPath("dbus-daemon")
	if err != nil {
		t.Skip("no dbus-daemon")
	}
	dir := t.TempDir()
	cfg := filepath.Join(dir, "bus.conf")
	os.WriteFile(cfg, []byte(`<!DOCTYPE busconfig PUBLIC "-//freedesktop//DTD D-Bus Bus Configuration 1.0//EN"
 "http://www.freedesktop.org/standards/dbus/1.0/busconfig.dtd">
<busconfig><type>session</type><listen>unix:path=`+filepath.Join(dir, "bus")+`</listen>
<auth>EXTERNAL</auth><policy context="default"><allow send_destination="*" eavesdrop="true"/>
<allow eavesdrop="true"/><allow own="*"/></policy></busconfig>`), 0o600)
	cmd := exec.Command(daemon, "--config-file="+cfg, "--nofork", "--print-address=1")
	out, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Skip("dbus-daemon:", err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	addr, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Skip("dbus-daemon gave no address")
	}
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", strings.TrimSpace(addr))
}

func TestPortalSessionFakeBus(t *testing.T) {
	if uinputWritable() {
		t.Skip("/dev/uinput is writable: the session would be ScreenCast-only with this fake's versions")
	}
	privateBus(t)
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	p := &fakePortal{conn: conn, opts: map[string]map[string]dbus.Variant{}}
	conn.Export(fakeProps{p}, portalObj, "org.freedesktop.DBus.Properties")
	conn.Export(fakeRemote{p}, portalObj, ifaceRemote)
	conn.Export(fakeCast{p}, portalObj, ifaceCast)
	if r, err := conn.RequestName(portalDest, dbus.NameFlagDoNotQueue); err != nil || r != dbus.RequestNameReplyPrimaryOwner {
		t.Fatal("name:", r, err)
	}
	tokFile := filepath.Join(t.TempDir(), "screen-portal.json")
	oldPath := portalTokenPath
	portalTokenPath = func() string { return tokFile }
	t.Cleanup(func() { portalTokenPath = oldPath })

	s, err := openPortalSession()
	if err != nil {
		t.Fatal(err)
	}
	if !s.remote || s.devices != 3 || s.handle != p.session {
		t.Fatalf("session %+v (fake %s)", s, p.session)
	}
	if len(s.mons) != 2 || s.mons[0] != (Monitor{Index: 0, Width: 1920, Height: 1080, Primary: true}) ||
		s.streams[0].Node != 60 || s.streams[1].Node != 61 || s.mons[1].X != 1920 {
		t.Fatalf("monitors %+v streams %+v", s.mons, s.streams)
	}
	if sd := p.opt("SelectDevices"); vInt64(sd["persist_mode"]) != 2 || vInt64(sd["types"]) != 3 || sd["restore_token"].Value() != nil {
		t.Fatalf("SelectDevices options %v", sd)
	}
	if ss := p.opt("SelectSources"); vInt64(ss["cursor_mode"]) != 2 || vInt64(ss["types"]) != 1 || !vBool(ss["multiple"]) ||
		ss["persist_mode"].Value() != nil {
		t.Fatalf("SelectSources options %v", ss)
	}
	if got := loadPortalToken(tokFile); got != (portalToken{Kind: "remote", Token: "tok1"}) {
		t.Fatalf("token file %+v", got)
	}
	f, err := s.pipewireFD()
	if err != nil {
		t.Fatal(err)
	}
	f.Close()

	// Input through the portal: the session is the process's.
	portal.Lock()
	portal.s = s
	portal.Unlock()
	t.Cleanup(func() { portal.Lock(); portal.s = nil; portal.Unlock() })
	keys, _ := ParseKeys("ctrl+v")
	p.mu.Lock()
	p.calls = nil
	p.mu.Unlock()
	err = portalInput(s.mons[1], []InputEvent{
		{Kind: "move", X: 1, Y: 0.5},
		{Kind: "rel", DX: 3, DY: -2},
		{Kind: "click", Button: "right"},
		{Kind: "scroll", DY: 2, DX: -1},
		{Kind: "key", Keys: keys},
		{Kind: "text", Text: "é\r\n"},
		{Kind: "vk", Keys: []Key{{VK: 0x11, Ext: true}}, Up: false},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"abs 61 1279 512", "rel 3 -2", "button 0x111 1", "button 0x111 0", "axis 0 -2", "axis 1 -1",
		"key 29 1", "key 47 1", "key 47 0", "key 29 0", "sym 0xe9 1", "sym 0xe9 0", "sym 0xff0d 1", "sym 0xff0d 0",
		"key 97 1"}
	p.mu.Lock()
	got := append([]string(nil), p.calls...)
	p.mu.Unlock()
	if strings.Join(got, ", ") != strings.Join(want, ", ") {
		t.Fatalf("input calls\n got %q\nwant %q", got, want)
	}

	s.close()
	time.Sleep(50 * time.Millisecond)
	p.mu.Lock()
	closed := strings.Contains(strings.Join(p.calls, ","), "Session.Close")
	p.mu.Unlock()
	if !closed || !s.ended() {
		t.Fatal("Session.Close not called")
	}

	// The next session sends the stored token and stores the new one.
	s2, err := openPortalSession()
	if err != nil {
		t.Fatal(err)
	}
	s2.close()
	if vString(p.opt("SelectDevices")["restore_token"]) != "tok1" {
		t.Fatalf("restore token not sent: %v", p.opt("SelectDevices"))
	}
	if got := loadPortalToken(tokFile); got.Token != "tok2" {
		t.Fatalf("token not rotated: %+v", got)
	}

	// The user stops sharing on the PC: the portal closes the session.
	s3, err := openPortalSession()
	if err != nil {
		t.Fatal(err)
	}
	portal.Lock()
	portal.s, portal.failErr = s3, nil
	portal.Unlock()
	conn.Emit(s3.handle, ifaceSession+".Closed", map[string]dbus.Variant{})
	for i := 0; i < 100 && !s3.ended(); i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if !s3.ended() {
		t.Fatal("Closed signal not seen")
	}
	if got := loadPortalToken(tokFile); got.Token != "" {
		t.Fatalf("token kept after the user stopped sharing: %+v", got)
	}
	if _, err := portalEnsure(); !errors.Is(err, errPortalClosed) {
		t.Fatalf("reopened right after a stop: %v", err)
	}
	s3.close()
	portal.Lock()
	portal.failErr = nil
	portal.Unlock()

	// The user cancels the dialog.
	p.mu.Lock()
	p.cancel = true
	p.mu.Unlock()
	if _, err := openPortalSession(); !errors.Is(err, errPortalCancelled) {
		t.Fatalf("cancelled: %v", err)
	}
}
