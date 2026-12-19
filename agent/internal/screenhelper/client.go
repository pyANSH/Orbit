// SPDX-License-Identifier: GPL-3.0-or-later

package screenhelper

import (
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io"
	"sync"
	"time"

	"orbit/internal/platform"
)

// callTimeout bounds one request; a helper that doesn't answer in time is treated as gone (the connection closes).
const callTimeout = 10 * time.Second

// ErrGone: the helper's connection broke (it exited, or stopped answering).
var ErrGone = errors.New("the admin screen helper stopped")

// Client is one connection to the helper. Requests on it are serialised (an admin session's capture and input share
// its one authorised connection).
type Client struct {
	mu     sync.Mutex
	rw     io.ReadWriteCloser
	buf    []byte
	dec    frameDecoder
	img    *image.RGBA
	broken bool
	PID    int // the helper's process
}

// NewClient greets the helper on rw (closing rw when that fails).
func NewClient(rw io.ReadWriteCloser) (*Client, error) {
	c := &Client{rw: rw}
	var h hello
	if err := c.callJSON(opHello, hello{V: Version}, &h); err != nil {
		rw.Close()
		return nil, err
	}
	if h.V != Version {
		rw.Close()
		return nil, fmt.Errorf("%w: helper version %d", ErrProtocol, h.V)
	}
	c.PID = h.PID
	return c, nil
}

// Close ends the connection.
func (c *Client) Close() error { return c.rw.Close() }

// Broken reports whether the connection failed (the helper is gone).
func (c *Client) Broken() bool { c.mu.Lock(); defer c.mu.Unlock(); return c.broken }

// call sends one request and reads its answer. Caller holds no lock.
func (c *Client) call(op byte, payload []byte) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.callLocked(op, payload)
}

// callLocked is call with c.mu held: the answer (in c.buf) stays valid until the lock is let go.
func (c *Client) callLocked(op byte, payload []byte) ([]byte, error) {
	if c.broken {
		return nil, ErrGone
	}
	t := time.AfterFunc(callTimeout, func() { c.rw.Close() })
	defer t.Stop()
	if err := writeMsg(c.rw, op, payload); err != nil {
		c.broken = true
		return nil, fmt.Errorf("%w: %v", ErrGone, err)
	}
	st, p, err := readMsg(c.rw, maxAnswer, c.buf)
	c.buf = p
	if err != nil {
		c.broken = true
		return nil, fmt.Errorf("%w: %v", ErrGone, err)
	}
	switch st {
	case stOK:
		return p, nil
	case stBlocked:
		return nil, fmt.Errorf("%w: %s", platform.ErrInputBlocked, p)
	case stHeld:
		return nil, fmt.Errorf("%w: %s", platform.ErrPointerHeld, p)
	case stNoPassword:
		return nil, ErrNoPassword
	case stLocked:
		var l lockedAns
		json.Unmarshal(p, &l)
		return nil, &LockedError{Wait: time.Duration(l.Wait) * time.Second}
	case stWrong:
		var w wrongAns
		json.Unmarshal(p, &w)
		return nil, &WrongPasswordError{TriesLeft: w.TriesLeft}
	case stDenied: // the helper closes the connection
		c.broken = true
		c.rw.Close()
		return nil, ErrNotAuthorised
	default:
		return nil, errors.New(string(p))
	}
}

func (c *Client) callJSON(op byte, in, out any) error {
	b, err := json.Marshal(in)
	if err != nil {
		return err
	}
	p, err := c.call(op, b)
	if err != nil || out == nil {
		return err
	}
	if err := json.Unmarshal(p, out); err != nil {
		return fmt.Errorf("%w: %v", ErrProtocol, err)
	}
	return nil
}

// Challenge asks for a challenge: ErrNoPassword, *LockedError, or the salt, iterations and nonce for the proof.
func (c *Client) Challenge() (Challenge, error) {
	var ch Challenge
	err := c.callJSON(opChallenge, struct{}{}, &ch)
	return ch, err
}

// Auth sends the proof for the last challenge: nil (this connection may now capture and inject), a
// *WrongPasswordError, a *LockedError, or another error (no challenge, or it expired).
func (c *Client) Auth(proof []byte) error {
	return c.callJSON(opAuth, authReq{Proof: proof}, nil)
}

// Monitors lists the helper's displays.
func (c *Client) Monitors() ([]platform.Monitor, error) {
	var mons []platform.Monitor
	err := c.callJSON(opMonitors, struct{}{}, &mons)
	return mons, err
}

// Input injects evs in the helper.
func (c *Client) Input(m platform.Monitor, evs []platform.InputEvent) error {
	return c.callJSON(opInput, inputReq{M: m, Events: evs}, nil)
}

// ShareInput injects another PC's shared mouse and keyboard in the helper (inputReq.Share).
func (c *Client) ShareInput(m platform.Monitor, evs []platform.InputEvent) error {
	return c.callJSON(opInput, inputReq{M: m, Events: evs, Share: true}, nil)
}

// Open makes this connection capture m at scale.
func (c *Client) Open(m platform.Monitor, scale float64) error {
	c.mu.Lock()
	c.dec = frameDecoder{}
	c.mu.Unlock()
	return c.callJSON(opOpen, openReq{M: m, Scale: scale}, nil)
}

// HideCursor leaves the pointer out of the frames.
func (c *Client) HideCursor(hide bool) error {
	return c.callJSON(opCursor, struct {
		Hide bool `json:"hide"`
	}{hide}, nil)
}

// GrabRaw takes a frame (valid until the next grab on this connection).
func (c *Client) GrabRaw() (platform.Frame, error) {
	c.mu.Lock() // held until decoded: another request on the connection would reuse the answer's buffer
	defer c.mu.Unlock()
	p, err := c.callLocked(opGrab, nil)
	if err != nil {
		return platform.Frame{}, err
	}
	if err := c.dec.decode(p); err != nil {
		c.broken = true
		c.rw.Close()
		return platform.Frame{}, err
	}
	return platform.Frame{Pix: c.dec.pix, Stride: c.dec.w * 4, W: c.dec.w, H: c.dec.h, BGRA: c.dec.bgra}, nil
}

// Grab takes a frame as RGBA (the image is reused by the next grab).
func (c *Client) Grab() (*image.RGBA, error) {
	f, err := c.GrabRaw()
	if err != nil {
		return nil, err
	}
	if c.img == nil || c.img.Rect.Dx() != f.W || c.img.Rect.Dy() != f.H {
		c.img = image.NewRGBA(image.Rect(0, 0, f.W, f.H))
	}
	src, dst := f.Pix, c.img.Pix
	if !f.BGRA {
		copy(dst, src)
		return c.img, nil
	}
	for i := 0; i+3 < len(src); i += 4 {
		dst[i], dst[i+1], dst[i+2], dst[i+3] = src[i+2], src[i+1], src[i], 0xFF
	}
	return c.img, nil
}
