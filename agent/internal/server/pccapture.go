// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"errors"
	"time"

	"orbit/internal/audio"
)

// Only Windows PC loopback reports sustained delivery after its COM thread exits.
type pcCapture interface {
	audio.Stream
	Stable() bool
	OutputID() string
	RouteChanged() bool
}

// A native open cannot be interrupted. Leave room for one reconnect while
// an earlier first open is stuck. Established listeners have a separate slot.
var (
	pcOpening   = make(chan struct{}, 2)
	pcReopening = make(chan struct{}, 1)
)

// The opener owns the stream until the listener accepts it. After cancellation
// it still owns the slot until the native call returns and cleanup finishes.
func openPCStream(ctx context.Context, slots chan struct{}, open func() (audio.Stream, error)) (audio.Stream, error) {
	select {
	case slots <- struct{}{}:
	default:
		return nil, errors.New("PC capture open pending")
	}
	type result struct {
		stream audio.Stream
		err    error
	}
	ready := make(chan result)
	go func() {
		defer func() { <-slots }()
		if ctx.Err() != nil {
			return
		}
		stream, err := open()
		select {
		case ready <- result{stream, err}:
		case <-ctx.Done():
			if stream != nil {
				stream.Stop()
			}
		}
	}()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case r := <-ready:
		return r.stream, r.err
	}
}

func reopenPCCapture(ctx context.Context, open func() (audio.Stream, error)) pcCapture {
	next, err := openPCStream(ctx, pcReopening, open)
	pc, ok := next.(pcCapture)
	if err != nil || !ok {
		if next != nil {
			next.Stop()
		}
		return nil
	}
	return pc
}

// A pending request supersedes earlier opens for this peer, but only a
// successful, still-current open can replace an established listener.
func (h *linkHub) startPCCapture(ctx context.Context, device string, u *uploadStop, open func() (audio.Stream, error), now func() time.Time) (audio.Stream, *activeLink, error) {
	key := linkKey(device, linkPCListen)
	pending := &activeLink{stop: u.cancel}
	h.mu.Lock()
	if err := ctx.Err(); err != nil {
		h.mu.Unlock()
		return nil, nil, err
	}
	previous := h.pcStarts[key]
	h.pcStarts[key] = pending
	h.mu.Unlock()
	if previous != nil {
		previous.stop()
	}

	capture, err := openPCStream(ctx, pcOpening, open)
	started := now()
	h.mu.Lock()
	superseded := h.pcStarts[key] != pending
	if superseded {
		err = context.Canceled
	} else {
		delete(h.pcStarts, key)
		if ctx.Err() != nil {
			err = ctx.Err()
		}
	}
	if err != nil {
		h.mu.Unlock()
		if superseded {
			pending.stop()
		}
		if capture != nil {
			capture.Stop()
		}
		return nil, nil, err
	}
	link, old := h.beginLocked(key, false, started, u.stop)
	h.mu.Unlock()
	if old != nil {
		old.stop()
	}
	return capture, link, nil
}

// keepPCCapture owns the capture, never the request, mic or speaker mute.
// The writer continues sending silence even while a device open is blocked.
func keepPCCapture(ctx context.Context, current pcCapture, q *pcmPacer, open func() (audio.Stream, error), follow func(pcCapture) bool) {
	attempt := 0
	delay := time.Second
	for {
		select {
		case <-ctx.Done():
			current.Stop()
			return
		case <-current.Done():
		}
		current.Stop()
		q.trim(0)
		if current.Stable() {
			attempt = 0
			delay = time.Second
		}
		if current.RouteChanged() && attempt == 0 {
			delay = 0 // follow a new default immediately, but back off if it flaps
		} else {
			logf("pc sound: capture stopped")
		}
		for {
			// The same default endpoint can return after a long outage.
			select {
			case <-ctx.Done():
				return
			case <-time.After(delay):
			}
			if ctx.Err() != nil {
				return
			}
			attempt++
			delay = max(time.Second, min(2*delay, 20*time.Second))
			next := reopenPCCapture(ctx, open)
			if next == nil {
				if attempt == 3 {
					logf("pc sound: capture still unavailable, slowing retries")
				}
				continue
			}
			if ctx.Err() != nil {
				next.Stop()
				return
			}
			current = next
			logf("pc sound: capture reopened on attempt %d", attempt)
			if follow != nil {
				followPCMute(ctx, current, follow)
			}
			break
		}
	}
}

func pcCaptureLive(ctx context.Context, c pcCapture) bool {
	select {
	case <-ctx.Done():
		return false
	case <-c.Done():
		return false
	default:
		return true
	}
}

// The route can still be settling when capture starts. Stop at the first
// successful hold so a subsequent manual unmute stays in effect.
func followPCMute(ctx context.Context, current pcCapture, hold func(pcCapture) bool) {
	for _, delay := range [...]time.Duration{0, time.Second, 2 * time.Second, 4 * time.Second} {
		if delay > 0 {
			select {
			case <-ctx.Done():
				return
			case <-current.Done():
				return
			case <-time.After(delay):
			}
		}
		if !pcCaptureLive(ctx, current) || hold(current) {
			return
		}
	}
	logf("pc sound: could not mute replacement output after retries")
}
