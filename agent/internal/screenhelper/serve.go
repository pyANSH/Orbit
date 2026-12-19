// SPDX-License-Identifier: GPL-3.0-or-later

package screenhelper

import (
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"io"
	"os"
	"runtime"
	"time"

	"orbit/internal/platform"
)

// Backend captures and injects input in the helper (platform's, following the input desktop; tests use fakes).
type Backend interface {
	Monitors() ([]platform.Monitor, error)
	Open(m platform.Monitor, scale float64) (platform.Grabber, error)
	Input(m platform.Monitor, evs []platform.InputEvent) error
}

type openReq struct {
	M     platform.Monitor `json:"m"`
	Scale float64          `json:"scale"`
}

type inputReq struct {
	M      platform.Monitor      `json:"m"`
	Events []platform.InputEvent `json:"events"`
	// Share: the shared mouse and keyboard of another of the person's PCs (ShareInputter), which never stops for a
	// guessed game. A helper older than this field reads it as ordinary input.
	Share bool `json:"share,omitempty"`
}

// ShareInputter is a Backend that injects another PC's shared mouse and keyboard its own way.
type ShareInputter interface {
	ShareInput(m platform.Monitor, evs []platform.InputEvent) error
}

type hello struct {
	V   int `json:"v"`
	PID int `json:"pid,omitempty"`
}

type authReq struct {
	Proof []byte `json:"proof"`
}

type lockedAns struct {
	Wait int `json:"wait"` // seconds
}

type wrongAns struct {
	TriesLeft int `json:"triesLeft"`
}

// Serve answers one client connection until it closes. After hello, only challenge and auth are answered until the
// admin password was proven on this connection (gate); anything else is refused and the connection closed. The
// connection is served on one locked OS thread: GDI objects and the thread's desktop (switched to the input desktop
// by the backend) belong to it. The thread is thrown away afterwards (never unlocked), so a switched desktop doesn't
// leak into other goroutines.
func Serve(rw io.ReadWriter, b Backend, gate *Gate) error {
	if gate == nil || gate.Store == nil {
		return errors.New("screen helper: no admin password gate")
	}
	runtime.LockOSThread()
	var ca connAuth
	var g platform.Grabber
	defer func() {
		if g != nil {
			g.Close()
		}
	}()
	var enc frameEncoder
	var buf []byte
	greeted := false
	for {
		op, p, err := readMsg(rw, maxRequest, buf)
		buf = p
		if err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				return nil
			}
			return err
		}
		if !greeted && op != opHello {
			return fmt.Errorf("%w: no hello", ErrProtocol)
		}
		if greeted && !ca.authorised && op != opChallenge && op != opAuth {
			writeMsg(rw, stDenied, []byte(ErrNotAuthorised.Error()))
			return fmt.Errorf("%w: op %d before the admin password", ErrProtocol, op)
		}
		var werr error
		switch op {
		case opChallenge:
			if ca.authorised {
				return fmt.Errorf("%w: challenge after auth", ErrProtocol)
			}
			ch, err := gate.challenge(&ca)
			werr = writeAuthErr(rw, err)
			if err == nil {
				werr = writeJSON(rw, stOK, ch)
			}
		case opAuth:
			if ca.authorised {
				return fmt.Errorf("%w: auth twice", ErrProtocol)
			}
			var a authReq
			if err := json.Unmarshal(p, &a); err != nil {
				return fmt.Errorf("%w: %v", ErrProtocol, err)
			}
			err := gate.auth(&ca, a.Proof)
			werr = writeAuthErr(rw, err)
			if err == nil {
				werr = writeMsg(rw, stOK, nil)
			}
		case opHello:
			var h hello
			if json.Unmarshal(p, &h) != nil || h.V != Version {
				writeMsg(rw, stErr, []byte(fmt.Sprintf("the screen helper speaks version %d", Version)))
				return fmt.Errorf("%w: client version %d", ErrProtocol, h.V)
			}
			greeted = true
			werr = writeJSON(rw, stOK, hello{V: Version, PID: os.Getpid()})
		case opMonitors:
			mons, err := b.Monitors()
			if err != nil {
				werr = writeMsg(rw, stErr, []byte(err.Error()))
			} else {
				werr = writeJSON(rw, stOK, mons)
			}
		case opOpen:
			var o openReq
			if err := json.Unmarshal(p, &o); err != nil {
				return fmt.Errorf("%w: %v", ErrProtocol, err)
			}
			if g != nil {
				g.Close()
				g = nil
			}
			enc = frameEncoder{}
			ng, err := b.Open(o.M, o.Scale)
			if err != nil {
				werr = writeMsg(rw, stErr, []byte(err.Error()))
			} else {
				g = ng
				werr = writeMsg(rw, stOK, nil)
			}
		case opGrab:
			if g == nil {
				werr = writeMsg(rw, stErr, []byte("no screen opened"))
				break
			}
			f, err := grab(g)
			if err != nil {
				werr = writeMsg(rw, stErr, []byte(err.Error()))
			} else {
				werr = writeMsg(rw, stOK, enc.encode(f.Pix, f.Stride, f.W, f.H, f.BGRA))
			}
		case opCursor:
			var c struct {
				Hide bool `json:"hide"`
			}
			json.Unmarshal(p, &c)
			if h, ok := g.(platform.CursorHider); ok {
				h.HideCursor(c.Hide)
			}
			werr = writeMsg(rw, stOK, nil)
		case opInput:
			var in inputReq
			if err := json.Unmarshal(p, &in); err != nil {
				return fmt.Errorf("%w: %v", ErrProtocol, err)
			}
			input := b.Input
			if si, ok := b.(ShareInputter); ok && in.Share {
				input = si.ShareInput
			}
			switch err := input(in.M, in.Events); {
			case err == nil:
				werr = writeMsg(rw, stOK, nil)
			case errors.Is(err, platform.ErrInputBlocked):
				werr = writeMsg(rw, stBlocked, []byte(err.Error()))
			case errors.Is(err, platform.ErrPointerHeld):
				werr = writeMsg(rw, stHeld, []byte(err.Error()))
			default:
				werr = writeMsg(rw, stErr, []byte(err.Error()))
			}
		default:
			return fmt.Errorf("%w: op %d", ErrProtocol, op)
		}
		if werr != nil {
			return werr
		}
	}
}

// writeAuthErr answers a failed challenge or auth (nothing for nil).
func writeAuthErr(w io.Writer, err error) error {
	var le *LockedError
	var we *WrongPasswordError
	switch {
	case err == nil:
		return nil
	case errors.Is(err, ErrNoPassword):
		return writeMsg(w, stNoPassword, []byte(err.Error()))
	case errors.As(err, &le):
		return writeJSON(w, stLocked, lockedAns{Wait: int((le.Wait + time.Second - 1) / time.Second)})
	case errors.As(err, &we):
		return writeJSON(w, stWrong, wrongAns{TriesLeft: we.TriesLeft})
	}
	return writeMsg(w, stErr, []byte(err.Error()))
}

// grab takes a frame without converting it when the grabber can.
func grab(g platform.Grabber) (platform.Frame, error) {
	if rg, ok := g.(platform.RawGrabber); ok {
		return rg.GrabRaw()
	}
	img, err := g.Grab()
	if err != nil {
		return platform.Frame{}, err
	}
	return rgbaFrame(img), nil
}

func rgbaFrame(img *image.RGBA) platform.Frame {
	b := img.Bounds()
	return platform.Frame{Pix: img.Pix, Stride: img.Stride, W: b.Dx(), H: b.Dy()}
}
