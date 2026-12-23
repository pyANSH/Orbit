// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"bytes"
	"encoding/binary"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

func TestXwParseDisplay(t *testing.T) {
	cases := []struct {
		in                 string
		network, addr, num string
	}{
		{":0", "unix", "/tmp/.X11-unix/X0", "0"},
		{":1.0", "unix", "/tmp/.X11-unix/X1", "1"},
		{"unix:2", "unix", "/tmp/.X11-unix/X2", "2"},
		{"localhost:10.0", "tcp", "localhost:6010", "10"},
		{"[::1]:0", "tcp", "[::1]:6000", "0"},
		{"/private/tmp/com.apple.launchd.x/org.xquartz:0", "unix", "/private/tmp/com.apple.launchd.x/org.xquartz:0", "0"},
	}
	for _, c := range cases {
		d, err := xwParseDisplay(c.in)
		if err != nil || d.Network != c.network || d.Addr != c.addr || d.Number != c.num {
			t.Errorf("%q: %+v %v", c.in, d, err)
		}
	}
	for _, bad := range []string{"", "nocolon", ":x", ":-1"} {
		if _, err := xwParseDisplay(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func xauthEntry(family uint16, addr, num, name string, data []byte) []byte {
	var b bytes.Buffer
	binary.Write(&b, binary.BigEndian, family)
	for _, f := range [][]byte{[]byte(addr), []byte(num), []byte(name), data} {
		binary.Write(&b, binary.BigEndian, uint16(len(f)))
		b.Write(f)
	}
	return b.Bytes()
}

func TestXwAuth(t *testing.T) {
	var file []byte
	file = append(file, xauthEntry(xauthLocal, "other", "0", "MIT-MAGIC-COOKIE-1", []byte("renamed"))...)
	file = append(file, xauthEntry(xauthLocal, "box", "1", "MIT-MAGIC-COOKIE-1", []byte("display1"))...)
	file = append(file, xauthEntry(xauthLocal, "box", "0", "XDM-AUTHORIZATION-1", []byte("xdm"))...)
	file = append(file, xauthEntry(xauthLocal, "box", "0", "MIT-MAGIC-COOKIE-1", []byte("mine"))...)
	if n, d, ok := xwAuth(file, "0", "box"); !ok || n != "MIT-MAGIC-COOKIE-1" || string(d) != "mine" {
		t.Fatalf("this host: %q %q %v", n, d, ok)
	}
	if _, d, ok := xwAuth(file, "1", "box"); !ok || string(d) != "display1" {
		t.Fatalf("display 1: %q %v", d, ok)
	}
	if _, d, ok := xwAuth(file, "0", "renamedhost"); !ok || string(d) != "renamed" {
		t.Fatalf("fallback: %q %v", d, ok)
	}
	wild := append(xauthEntry(xauthWild, "", "", "MIT-MAGIC-COOKIE-1", []byte("any")), file...)
	if _, d, ok := xwAuth(wild, "5", "x"); !ok || string(d) != "any" {
		t.Fatalf("wild: %q %v", d, ok)
	}
	if _, _, ok := xwAuth(file, "7", "box"); ok {
		t.Fatal("no entry for display 7")
	}
	// A file cut short in its last (matching) entry: that entry is ignored, the renamed-host one is the fallback.
	if _, d, ok := xwAuth(file[:len(file)-3], "0", "box"); !ok || string(d) != "renamed" {
		t.Fatalf("truncated: %q %v", d, ok)
	}
	if _, _, ok := xwAuth([]byte{0, 1, 0xff}, "0", "box"); ok {
		t.Fatal("garbage")
	}
}

func TestXwSetupWire(t *testing.T) {
	req := xwSetupRequest("MIT-MAGIC-COOKIE-1", []byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16})
	want := []byte{'l', 0, 11, 0, 0, 0, 18, 0, 16, 0, 0, 0}
	want = append(want, "MIT-MAGIC-COOKIE-1"...)
	want = append(want, 0, 0)
	want = append(want, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16)
	if !bytes.Equal(req, want) {
		t.Fatalf("setup request\n%v\n%v", req, want)
	}
	if r := xwSetupRequest("", nil); len(r) != 12 {
		t.Fatalf("no auth: %v", r)
	}
	root, err := xwSetupReply(bytes.NewReader(setupOK(0x4a1)))
	if err != nil || root != 0x4a1 {
		t.Fatalf("root %#x %v", root, err)
	}
	fail := []byte{0, 22, 11, 0, 0, 0, 6, 0}
	fail = append(fail, "Authorization required"...)
	fail = append(fail, 0, 0)
	if _, err := xwSetupReply(bytes.NewReader(fail)); err == nil || !strings.Contains(err.Error(), "Authorization required") {
		t.Fatalf("refused: %v", err)
	}
	if _, err := xwSetupReply(bytes.NewReader([]byte{1, 0, 11})); err == nil {
		t.Fatal("short")
	}
}

// setupOK is a server's successful setup answer with one screen whose root is root.
func setupOK(root uint32) []byte {
	vendor := "Orbithread test"
	var extra []byte
	h := make([]byte, 32)
	binary.LittleEndian.PutUint16(h[16:], uint16(len(vendor)))
	h[20], h[21] = 1, 2 // one screen, two formats
	extra = append(extra, h...)
	extra = append(extra, vendor...)
	extra = append(extra, make([]byte, pad4(len(vendor)))...)
	extra = append(extra, make([]byte, 16)...) // two pixmap formats
	scr := make([]byte, 40)
	binary.LittleEndian.PutUint32(scr, root)
	extra = append(extra, scr...)
	out := []byte{1, 0, 11, 0, 0, 0, 0, 0}
	binary.LittleEndian.PutUint16(out[6:], uint16(len(extra)/4))
	return append(out, extra...)
}

func TestXwRequests(t *testing.T) {
	if got := xwQueryPointer(0x4a1); !bytes.Equal(got, []byte{38, 0, 2, 0, 0xa1, 4, 0, 0}) {
		t.Errorf("QueryPointer %v", got)
	}
	got := xwWarpPointer(0x4a1, 2559, -5)
	want := []byte{41, 0, 6, 0, 0, 0, 0, 0, 0xa1, 4, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0xff, 0x09, 0xfb, 0xff}
	if !bytes.Equal(got, want) {
		t.Errorf("WarpPointer %v", got)
	}
	if got := xwQueryExtension("XFIXES"); !bytes.Equal(got, []byte{98, 0, 4, 0, 6, 0, 0, 0, 'X', 'F', 'I', 'X', 'E', 'S', 0, 0}) {
		t.Errorf("QueryExtension %v", got)
	}
	if got := xwFixesQueryVersion(140); !bytes.Equal(got, []byte{140, 0, 3, 0, 4, 0, 0, 0, 0, 0, 0, 0}) {
		t.Errorf("XFixesQueryVersion %v", got)
	}
	if got := xwFixesCursor(140, true, 0x4a1); !bytes.Equal(got, []byte{140, 29, 2, 0, 0xa1, 4, 0, 0}) {
		t.Errorf("HideCursor %v", got)
	}
	if got := xwFixesCursor(140, false, 0x4a1); got[1] != 30 {
		t.Errorf("ShowCursor %v", got)
	}
	r := make([]byte, 32)
	r[0], r[1] = 1, 1
	binary.LittleEndian.PutUint16(r[16:], uint16(0xfffe)) // -2
	binary.LittleEndian.PutUint16(r[18:], 1439)
	binary.LittleEndian.PutUint16(r[24:], xwButton1Mask|xwControlMask|xwLockMask)
	p, err := xwParsePointer(r)
	if err != nil || p.X != -2 || p.Y != 1439 || !p.Same || p.Mask&xwButton1Mask == 0 || p.Mask&xwLockMask == 0 {
		t.Fatalf("pointer %+v %v", p, err)
	}
}

// fakeX is a scripted X server on the other end of a pipe: it answers the setup, then each request by its opcode.
// It records the requests it got.
type fakeX struct {
	t      *testing.T
	c      net.Conn
	seq    uint16
	got    [][]byte
	fixes  bool
	before []byte // sent ahead of the next reply (an event, an error of an earlier request)
}

func (f *fakeX) serve() {
	h := make([]byte, 12)
	if _, err := io.ReadFull(f.c, h); err != nil {
		return
	}
	n := int(binary.LittleEndian.Uint16(h[6:]))
	d := int(binary.LittleEndian.Uint16(h[8:]))
	io.ReadFull(f.c, make([]byte, n+pad4(n)+d+pad4(d)))
	f.c.Write(setupOK(0x4a1))
	for {
		hd := make([]byte, 4)
		if _, err := io.ReadFull(f.c, hd); err != nil {
			return
		}
		body := make([]byte, int(binary.LittleEndian.Uint16(hd[2:]))*4-4)
		io.ReadFull(f.c, body)
		req := append(hd, body...)
		f.got = append(f.got, req)
		f.seq++
		reply := make([]byte, 32)
		reply[0] = 1
		binary.LittleEndian.PutUint16(reply[2:], f.seq)
		switch req[0] {
		case 38: // QueryPointer
			reply[1] = 1
			binary.LittleEndian.PutUint16(reply[16:], 1234)
			binary.LittleEndian.PutUint16(reply[18:], 567)
			binary.LittleEndian.PutUint16(reply[24:], xwButton3Mask)
		case 98: // QueryExtension
			if f.fixes {
				reply[8], reply[9] = 1, 140
			}
		case 140: // XFIXES
			if req[1] != 0 {
				continue // HideCursor / ShowCursor: no reply
			}
		default:
			continue // WarpPointer: no reply
		}
		if f.before != nil {
			f.c.Write(f.before)
			f.before = nil
		}
		f.c.Write(reply)
	}
}

func TestXwConnOverAFakeServer(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	f := &fakeX{t: t, c: b, fixes: true}
	go f.serve()
	x, err := xwHandshake(a, "MIT-MAGIC-COOKIE-1", []byte("0123456789abcdef"), 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer x.Close()
	if x.root != 0x4a1 {
		t.Fatalf("root %#x", x.root)
	}
	if err := x.Warp(100, 200); err != nil {
		t.Fatal(err)
	}
	// An event and an error of the warp come in before the pointer's reply: skipped.
	ev := make([]byte, 32)
	ev[0] = 6 // MotionNotify
	er := make([]byte, 32)
	er[0], er[1] = 0, 3
	binary.LittleEndian.PutUint16(er[2:], 1)
	f.before = append(ev, er...)
	p, err := x.Pointer()
	if err != nil || p.X != 1234 || p.Y != 567 || p.Mask != xwButton3Mask || !p.Same {
		t.Fatalf("pointer %+v %v", p, err)
	}
	if err := x.HideCursor(true); err != nil {
		t.Fatal(err)
	}
	if err := x.HideCursor(false); err != nil {
		t.Fatal(err)
	}
	if _, err := x.Pointer(); err != nil { // a round trip, so the server has read everything before
		t.Fatal(err)
	}
	var ops []string
	for _, r := range f.got {
		ops = append(ops, string(rune('0'+r[0]/100))+string(rune('0'+r[0]/10%10))+string(rune('0'+r[0]%10))+":"+string(rune('0'+r[1]/10))+string(rune('0'+r[1]%10)))
	}
	want := "041:00 038:00 098:00 140:00 140:29 140:30 038:00"
	if strings.Join(ops, " ") != want {
		t.Fatalf("requests %v, want %s", ops, want)
	}
	if !bytes.Equal(f.got[0], xwWarpPointer(0x4a1, 100, 200)) {
		t.Fatalf("warp bytes %v", f.got[0])
	}
}

func TestXwConnWithoutXFixesAndErrors(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	f := &fakeX{t: t, c: b}
	go f.serve()
	x, err := xwHandshake(a, "", nil, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if err := x.HideCursor(true); err == nil || !strings.Contains(err.Error(), "XFIXES") {
		t.Fatalf("no XFIXES: %v", err)
	}
	if err := x.HideCursor(true); err == nil {
		t.Fatal("asked again without XFIXES")
	}
	// The server going away: the next call fails (the caller drops the connection).
	b.Close()
	if _, err := x.Pointer(); err == nil {
		t.Fatal("pointer after close")
	}
	// A server that never answers the setup times out.
	c, d := net.Pipe()
	defer d.Close()
	go io.Copy(io.Discard, d)
	if _, err := xwHandshake(c, "", nil, 50*time.Millisecond); err == nil {
		t.Fatal("setup without an answer")
	}
}
