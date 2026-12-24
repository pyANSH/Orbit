// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"context"
	"time"

	"orbit/internal/audio"
)

// The listen response also keeps the reverse mic alive. Its reader owns the
// current player and keeps draining, without buffering PCM, during repairs.
type macPCOutput struct {
	ctx                                  context.Context
	state                                func(string)
	player                               audio.Player
	opening                              chan macOpenResult
	progress                             func() (uint64, int32, bool)
	lastReport, lastFailure              time.Time
	retries                              int
	playing                              bool
	lastRead, lastProgress, healthySince time.Time
	frames, callbacks                    uint64
}

type macOpenResult struct {
	player audio.Player
	err    error
}

func (o *macPCOutput) stop() {
	if o.player != nil {
		o.player.Stop()
	}
}

// Hand off ownership only to this response. Cancellation also covers an open
// that returns after the reader has exited. Never hold up the reader on Stop.
func (o *macPCOutput) openAfter(delay time.Duration) {
	old := o.player
	o.player = nil
	ch := make(chan macOpenResult)
	o.opening = ch
	ctx, open := o.ctx, linkRender
	go func() {
		if old != nil {
			old.Stop()
		}
		if delay > 0 {
			select {
			case <-ctx.Done():
				return
			case <-time.After(delay):
			}
		}
		if ctx.Err() != nil {
			return
		}
		p, err := open("", audio.ListenRate, audio.ListenChannels)
		select {
		case ch <- macOpenResult{p, err}:
		case <-ctx.Done():
			if p != nil {
				p.Stop()
			}
		}
	}()
}

func (o *macPCOutput) start() {
	o.openAfter(0)
	// Keep the first packet on a normal open. Drain the network if the
	// device takes longer than a jitter buffer to start.
	select {
	case result := <-o.opening:
		o.accept(result)
	case <-o.ctx.Done():
	case <-time.After(100 * time.Millisecond):
	}
}

func (o *macPCOutput) accept(result macOpenResult) {
	o.opening = nil
	o.player = result.player
	if o.ctx.Err() != nil {
		return
	}
	if result.err != nil {
		o.repair("open", 0, result.err)
		return
	}
	o.lastReport = time.Now()
	o.frames, o.callbacks = 0, 0
	o.lastRead, o.lastProgress, o.healthySince = time.Time{}, time.Time{}, time.Time{}
	if p, ok := o.player.(interface {
		WatchRender() func() (uint64, int32, bool)
	}); ok {
		o.progress = p.WatchRender()
		// Buffers may have returned before ownership passed to this reader.
		o.callbacks, _, _ = o.progress()
	}
}

func (o *macPCOutput) repair(reason string, status int32, openErr error) {
	if o.ctx.Err() != nil {
		return
	}
	o.state(soundNoOut)
	o.playing = false
	o.progress = nil
	// Fast retries for a route transition, then at most one attempt every
	// 20 seconds until the output returns. Keep the same listen response.
	delay := pcSoundRetryMax
	if o.retries < 3 {
		delay = time.Second << o.retries
	}
	if o.retries <= 3 || time.Since(o.lastFailure) >= time.Minute {
		o.lastFailure = time.Now()
		if openErr != nil {
			logf("pc sound: Mac output open failed: %v, retry in %s", openErr, delay)
		} else {
			logf("pc sound: Mac output %s, status=%d frames_received=%d buffers_returned=%d retry_in=%s", reason, status, o.frames, o.callbacks, delay)
		}
	}
	o.openAfter(delay)
	o.retries++
}

func (o *macPCOutput) write(b []byte) {
	if len(b) == 0 || o.ctx.Err() != nil {
		return
	}
	select {
	case result := <-o.opening:
		o.accept(result)
	default:
	}
	if o.player == nil || o.ctx.Err() != nil {
		return
	}
	o.frames += uint64(len(b) / pcSoundFrame)
	select {
	case <-o.player.Done():
		o.repair("stopped", 0, nil)
		return
	default:
	}
	if o.progress != nil {
		n, st, diverged := o.progress()
		if st != 0 {
			o.repair("enqueue", st, nil)
			return
		}
		if diverged {
			o.repair("route changed", 0, nil)
			return
		}
		now := time.Now()
		// Re-priming, an underrun or silent input still returns buffers.
		// A gap in network reads starts a fresh grace period.
		if o.lastRead.IsZero() || now.Sub(o.lastRead) > 500*time.Millisecond {
			o.lastProgress = now
			o.healthySince = time.Time{}
		}
		o.lastRead = now
		if n != o.callbacks {
			if !o.playing {
				o.state(soundPlaying)
				o.playing = true
			}
			o.callbacks = n
			o.lastProgress = now
			if o.healthySince.IsZero() {
				o.healthySince = now
			}
			if now.Sub(o.healthySince) >= 5*time.Second {
				o.retries = 0
			}
		}
		if now.Sub(o.lastReport) >= time.Minute {
			logf("pc sound: Mac output frames_received=%d buffers_returned=%d", o.frames, n)
			o.lastReport = now
		}
		if now.Sub(o.lastProgress) >= 2*time.Second {
			o.repair("stalled", 0, nil)
			return
		}
	}
	o.player.Write(b)
}
