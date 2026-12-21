// SPDX-License-Identifier: GPL-3.0-or-later

package platform

// A very small X11 client for shared mouse and keyboard on an X11 session (PROTOCOL 51.7): where the pointer is and
// which buttons and modifiers are held (QueryPointer), putting it somewhere (WarpPointer), and hiding it while the
// mouse is on another device (XFixes HideCursor / ShowCursor; X shows it again by itself if Orbit's connection
// ends). One connection, kept open, so the edge watcher's poll costs one round trip on a local socket and no
// process. Pure Go over a net.Conn, so the wire format is tested everywhere with a fake server.
//
// Requests (X11 core protocol, little-endian client): QueryPointer (38), WarpPointer (41), QueryExtension (98);
// XFIXES QueryVersion (0), HideCursor (29), ShowCursor (30). Auth: MIT-MAGIC-COOKIE-1 from XAUTHORITY or
// ~/.Xauthority, else none (a server that allows this user by xhost).

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
)

var le = binary.LittleEndian

// xwDisplay is a parsed DISPLAY.
type xwDisplay struct {
	Network string // "unix" or "tcp"
	Addr    string // socket path, or host:port
	Number  string // the display number ("0")
	Host    string // "" for the local socket
}

// xwParseDisplay parses DISPLAY: ":0", ":1.0", "unix:0", "localhost:10.0", "[::1]:0", "/path/to/socket:0".
func xwParseDisplay(d string) (xwDisplay, error) {
	if d == "" {
		return xwDisplay{}, errors.New("DISPLAY is empty")
	}
	if strings.HasPrefix(d, "/") { // a socket path ending in :N (XQuartz style)
		i := strings.LastIndex(d, ":")
		if i < 0 {
			return xwDisplay{}, fmt.Errorf("bad DISPLAY %q", d)
		}
		num, _, _ := strings.Cut(d[i+1:], ".")
		return xwDisplay{Network: "unix", Addr: d, Number: num}, nil
	}
	i := strings.LastIndex(d, ":")
	if i < 0 {
		return xwDisplay{}, fmt.Errorf("bad DISPLAY %q", d)
	}
	host, rest := d[:i], d[i+1:]
	num, _, _ := strings.Cut(rest, ".")
	n, err := strconv.Atoi(num)
	if err != nil || n < 0 || n > 65535-6000 {
		return xwDisplay{}, fmt.Errorf("bad DISPLAY %q", d)
	}
	host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	if host == "" || host == "unix" {
		return xwDisplay{Network: "unix", Addr: "/tmp/.X11-unix/X" + num, Number: num}, nil
	}
	return xwDisplay{Network: "tcp", Addr: net.JoinHostPort(host, strconv.Itoa(6000+n)), Number: num, Host: host}, nil
}

// xauth families.
const (
	xauthLocal = 256
	xauthWild  = 65535
)

// xwAuth picks the MIT-MAGIC-COOKIE-1 entry for display number num from an Xauthority file's bytes: one for this
// host (hostname) or any host, else a local one for another host name (the machine was renamed). ok false: none.
func xwAuth(file []byte, num, hostname string) (name string, data []byte, ok bool) {
	type entry struct {
		family       uint16
		addr, number string
		name         string
		data         []byte
	}
	r := bytes.NewReader(file)
	field := func() ([]byte, bool) {
		var n uint16
		if binary.Read(r, binary.BigEndian, &n) != nil || int(n) > r.Len() {
			return nil, false
		}
		b := make([]byte, n)
		_, err := io.ReadFull(r, b)
		return b, err == nil
	}
	var fallback *entry
	for r.Len() > 0 {
		var fam uint16
		if binary.Read(r, binary.BigEndian, &fam) != nil {
			break
		}
		addr, ok1 := field()
		number, ok2 := field()
		nm, ok3 := field()
		dt, ok4 := field()
		if !ok1 || !ok2 || !ok3 || !ok4 {
			break
		}
		e := entry{fam, string(addr), string(number), string(nm), dt}
		if e.name != "MIT-MAGIC-COOKIE-1" || len(e.data) == 0 || e.number != "" && e.number != num {
			continue
		}
		if e.family == xauthWild || e.family == xauthLocal && e.addr == hostname {
			return e.name, e.data, true
		}
		if e.family == xauthLocal && fallback == nil {
			fallback = &e
		}
	}
	if fallback != nil {
		return fallback.name, fallback.data, true
	}
	return "", nil, false
}

func pad4(n int) int { return (4 - n%4) % 4 }

// xwSetupRequest is the connection setup a little-endian client sends.
func xwSetupRequest(authName string, authData []byte) []byte {
	b := make([]byte, 12, 12+len(authName)+pad4(len(authName))+len(authData)+pad4(len(authData)))
	b[0] = 'l'
	le.PutUint16(b[2:], 11) // protocol 11.0
	le.PutUint16(b[6:], uint16(len(authName)))
	le.PutUint16(b[8:], uint16(len(authData)))
	b = append(b, authName...)
	b = append(b, make([]byte, pad4(len(authName)))...)
	b = append(b, authData...)
	b = append(b, make([]byte, pad4(len(authData)))...)
	return b
}

// xwSetupReply reads the server's answer to the setup and returns the first screen's root window.
func xwSetupReply(r io.Reader) (root uint32, err error) {
	st, err := xwSetupReplyFull(r)
	return st.root, err
}

// xwSetup is what Orbit keeps of the setup answer.
type xwSetup struct {
	root           uint32
	minKey, maxKey byte // the keycode range (hotkey_linux.go)
}

// xwSetupReplyFull reads the setup answer: the first screen's root window and the keycode range.
func xwSetupReplyFull(r io.Reader) (st xwSetup, err error) {
	var h [8]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return st, fmt.Errorf("X11 setup: %w", err)
	}
	extra := make([]byte, int(le.Uint16(h[6:]))*4)
	if _, err := io.ReadFull(r, extra); err != nil {
		return st, fmt.Errorf("X11 setup: %w", err)
	}
	switch h[0] {
	case 0: // failed: h[1] is the reason's length
		reason := extra[:min(int(h[1]), len(extra))]
		return st, fmt.Errorf("the display refused Orbithread: %s", strings.TrimSpace(string(reason)))
	case 2:
		return st, errors.New("the display asks for an authentication Orbithread doesn't do")
	case 1:
	default:
		return st, fmt.Errorf("X11 setup: unexpected answer %d", h[0])
	}
	if len(extra) < 32 {
		return st, errors.New("X11 setup: short answer")
	}
	vendor := int(le.Uint16(extra[16:]))
	screens := int(extra[20])
	formats := int(extra[21])
	off := 32 + vendor + pad4(vendor) + 8*formats
	if screens < 1 || off+4 > len(extra) {
		return st, errors.New("X11 setup: no screen")
	}
	return xwSetup{root: le.Uint32(extra[off:]), minKey: extra[26], maxKey: extra[27]}, nil
}

// Request encoders.

func xwQueryPointer(win uint32) []byte {
	b := make([]byte, 8)
	b[0] = 38
	le.PutUint16(b[2:], 2)
	le.PutUint32(b[4:], win)
	return b
}

func xwWarpPointer(root uint32, x, y int) []byte {
	b := make([]byte, 24)
	b[0] = 41
	le.PutUint16(b[2:], 6)
	le.PutUint32(b[8:], root) // src-window None, dst-window root
	le.PutUint16(b[20:], uint16(int16(min(max(x, -32768), 32767))))
	le.PutUint16(b[22:], uint16(int16(min(max(y, -32768), 32767))))
	return b
}

func xwQueryExtension(name string) []byte {
	n := len(name)
	b := make([]byte, 8, 8+n+pad4(n))
	b[0] = 98
	le.PutUint16(b[2:], uint16(2+(n+pad4(n))/4))
	le.PutUint16(b[4:], uint16(n))
	b = append(b, name...)
	return append(b, make([]byte, pad4(n))...)
}

func xwFixesQueryVersion(major byte) []byte {
	b := make([]byte, 12)
	b[0], b[1] = major, 0
	le.PutUint16(b[2:], 3)
	le.PutUint32(b[4:], 4) // client version 4.0
	return b
}

func xwFixesCursor(major byte, hide bool, win uint32) []byte {
	b := make([]byte, 8)
	b[0], b[1] = major, 30 // ShowCursor
	if hide {
		b[1] = 29
	}
	le.PutUint16(b[2:], 2)
	le.PutUint32(b[4:], win)
	return b
}

// xwPointer is a QueryPointer reply.
type xwPointer struct {
	X, Y int
	Mask uint16
	Same bool // the pointer is on the screen of the window asked about
}

// Key and button masks of the pointer state.
const (
	xwShiftMask   = 0x0001
	xwLockMask    = 0x0002
	xwControlMask = 0x0004
	xwMod1Mask    = 0x0008 // Alt
	xwButton1Mask = 0x0100
	xwButton2Mask = 0x0200
	xwButton3Mask = 0x0400
)

func xwParsePointer(r []byte) (xwPointer, error) {
	if len(r) < 32 || r[0] != 1 {
		return xwPointer{}, errors.New("X11: bad QueryPointer reply")
	}
	return xwPointer{X: int(int16(le.Uint16(r[16:]))), Y: int(int16(le.Uint16(r[18:]))), Mask: le.Uint16(r[24:]), Same: r[1] != 0}, nil
}

// xwError is an X error for one request.
type xwError struct {
	Code  byte
	Major byte
}

func (e *xwError) Error() string { return fmt.Sprintf("X11 error %d (request %d)", e.Code, e.Major) }

// xwConn is a connection to the X server. Safe for concurrent use.
type xwConn struct {
	mu    sync.Mutex
	c     net.Conn
	seq   uint16
	root  uint32
	keys  [2]byte // min and max keycode
	fixes byte    // XFIXES' major opcode once it is set up; 0 = none
	tried bool    // XFIXES was looked for
	wait  time.Duration
}

// xwHandshake runs the connection setup on c.
func xwHandshake(c net.Conn, authName string, authData []byte, wait time.Duration) (*xwConn, error) {
	c.SetDeadline(time.Now().Add(wait))
	if _, err := c.Write(xwSetupRequest(authName, authData)); err != nil {
		return nil, fmt.Errorf("X11 setup: %w", err)
	}
	st, err := xwSetupReplyFull(c)
	if err != nil {
		return nil, err
	}
	c.SetDeadline(time.Time{})
	return &xwConn{c: c, root: st.root, keys: [2]byte{st.minKey, st.maxKey}, wait: wait}, nil
}

func (x *xwConn) Close() error { return x.c.Close() }

// send writes a request without a reply; its sequence number is returned.
func (x *xwConn) send(req []byte) (uint16, error) {
	x.c.SetWriteDeadline(time.Now().Add(x.wait))
	if _, err := x.c.Write(req); err != nil {
		return 0, err
	}
	x.seq++
	return x.seq, nil
}

// call writes a request and reads its reply (32 bytes and any more it carries). Events and errors of earlier
// requests are skipped on the way.
func (x *xwConn) call(req []byte) ([]byte, error) {
	seq, err := x.send(req)
	if err != nil {
		return nil, err
	}
	x.c.SetReadDeadline(time.Now().Add(x.wait))
	for {
		var b [32]byte
		if _, err := io.ReadFull(x.c, b[:]); err != nil {
			return nil, err
		}
		s := le.Uint16(b[2:])
		switch b[0] {
		case 0:
			if s == seq {
				return nil, &xwError{Code: b[1], Major: b[10]}
			}
		case 1:
			more := make([]byte, int(le.Uint32(b[4:]))*4)
			if _, err := io.ReadFull(x.c, more); err != nil {
				return nil, err
			}
			if s == seq {
				return append(b[:], more...), nil
			}
		default:
			if b[0]&0x7f == 35 { // GenericEvent: 32 bytes plus its length
				more := make([]byte, int(le.Uint32(b[4:]))*4)
				if _, err := io.ReadFull(x.c, more); err != nil {
					return nil, err
				}
			}
		}
	}
}

// Pointer is where the pointer is on the root window, with the button and modifier mask.
func (x *xwConn) Pointer() (xwPointer, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	r, err := x.call(xwQueryPointer(x.root))
	if err != nil {
		return xwPointer{}, err
	}
	return xwParsePointer(r)
}

// Warp puts the pointer at x, y of the root window.
func (x *xwConn) Warp(px, py int) error {
	x.mu.Lock()
	defer x.mu.Unlock()
	_, err := x.send(xwWarpPointer(x.root, px, py))
	return err
}

// HideCursor hides (true) or shows the pointer, through XFIXES (no-op without it).
func (x *xwConn) HideCursor(hide bool) error {
	x.mu.Lock()
	defer x.mu.Unlock()
	if !x.tried {
		x.tried = true
		r, err := x.call(xwQueryExtension("XFIXES"))
		if err != nil {
			return err
		}
		if r[8] == 0 {
			return errors.New("X11: no XFIXES")
		}
		if _, err := x.call(xwFixesQueryVersion(r[9])); err != nil {
			return err
		}
		x.fixes = r[9]
	}
	if x.fixes == 0 {
		return errors.New("X11: no XFIXES")
	}
	_, err := x.send(xwFixesCursor(x.fixes, hide, x.root))
	return err
}
