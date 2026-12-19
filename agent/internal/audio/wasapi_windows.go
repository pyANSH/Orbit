// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package audio

import (
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Shared WASAPI pieces of the streams (stream_windows.go, loopback_windows.go, ring_windows.go): a pipe is a
// capture and / or render stream on its own locked OS thread in the MTA. Both sides use one fixed format
// (16 kHz mono PCM16); AUTOCONVERTPCM | SRC_DEFAULT_QUALITY makes Windows resample / remix to each endpoint's
// mix format. The render buffer's fill is capped at renderTarget (drift between clocks is absorbed by dropping
// on overflow and re-priming with renderPrime of silence on underrun).

const (
	pcmRate      = 16000
	frameBytes   = 2                   // mono PCM16
	captureBuf   = 100 * 10000         // REFERENCE_TIME (100 ns): capacity only, not latency
	renderTarget = pcmRate * 40 / 1000 // frames queued at most in the render buffer (40 ms)
	renderPrime  = pcmRate * 20 / 1000 // silence written at start and after an underrun (20 ms)

	streamflagsEventCallback = 0x00040000
	streamflagsAutoConvert   = 0x80000000
	streamflagsSRCDefault    = 0x08000000
	bufferflagsSilent        = 0x2
	audclntSBufferEmpty      = 0x08890001

	// IAudioClient
	slotACInitialize        = 3
	slotACGetBufferSize     = 4
	slotACGetCurrentPadding = 6
	slotACStart             = 10
	slotACStop              = 11
	slotACSetEventHandle    = 13
	slotACGetService        = 14
	// IAudioCaptureClient / IAudioRenderClient
	slotGetBuffer         = 3
	slotReleaseBuffer     = 4
	slotGetNextPacketSize = 5
)

// waveFormatEx is WAVEFORMATEX (18 bytes used; Go pads the struct to 20, which Windows ignores for PCM).
type waveFormatEx struct {
	formatTag      uint16
	channels       uint16
	samplesPerSec  uint32
	avgBytesPerSec uint32
	blockAlign     uint16
	bitsPerSample  uint16
	cbSize         uint16
}

var pcmFormat = waveFormatEx{formatTag: 1, channels: 1, samplesPerSec: pcmRate,
	avgBytesPerSec: pcmRate * frameBytes, blockAlign: frameBytes, bitsPerSample: 16}

// pipe is one capture and / or render stream. All fields are owned by its goroutine.
type pipe struct {
	name               string
	en                 unsafe.Pointer
	capDev, renDev     unsafe.Pointer
	capClient, capSvc  unsafe.Pointer
	renClient, renSvc  unsafe.Pointer
	event              windows.Handle
	capStarted, renRun bool
	renFrames          uint32
	// target / prime override renderTarget / renderPrime (network playback needs more slack for jitter).
	target, prime uint32
	// gaps counts the times the render buffer ran empty while playing, cut the frames dropped for being too many.
	gaps, cut uint64
}

func activateClient(dev unsafe.Pointer, flags uint32, bufDur int64) (unsafe.Pointer, error) {
	var ac unsafe.Pointer
	if err := hrErr("Activate IAudioClient", comCall(dev, slotDevActivate, uintptr(unsafe.Pointer(&iidIAudioClient)), clsctxAll, 0,
		uintptr(unsafe.Pointer(&ac)))); err != nil {
		return nil, err
	}
	if ac == nil {
		return nil, errors.New("Activate IAudioClient: nil")
	}
	fmtPtr := pcmFormat
	hr := comCall(ac, slotACInitialize, 0 /* AUDCLNT_SHAREMODE_SHARED */, uintptr(flags|streamflagsAutoConvert|streamflagsSRCDefault),
		uintptr(bufDur), 0, uintptr(unsafe.Pointer(&fmtPtr)), 0)
	if err := hrErr("IAudioClient.Initialize", hr); err != nil {
		release(ac)
		return nil, err
	}
	return ac, nil
}

func service(client unsafe.Pointer, iid *windows.GUID) (unsafe.Pointer, error) {
	var svc unsafe.Pointer
	if err := hrErr("IAudioClient.GetService", comCall(client, slotACGetService, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&svc)))); err != nil {
		return nil, err
	}
	if svc == nil {
		return nil, errors.New("IAudioClient.GetService: nil")
	}
	return svc, nil
}

// write queues frames of data (or silence) on the render stream, re-priming after an underrun and
// dropping what exceeds renderTarget.
func (s *pipe) write(data unsafe.Pointer, frames uint32, silent bool) error {
	var padding uint32
	if err := hrErr("render GetCurrentPadding", comCall(s.renClient, slotACGetCurrentPadding, uintptr(unsafe.Pointer(&padding)))); err != nil {
		return err
	}
	target, primeN := uint32(renderTarget), uint32(renderPrime)
	if s.target > 0 {
		target, primeN = s.target, s.prime
	}
	var prime uint32
	if padding == 0 {
		prime = primeN
		if s.renRun && !silent {
			s.gaps++
		}
	}
	limit := min(target, s.renFrames)
	if padding+prime >= limit {
		s.cut += uint64(frames)
		return nil
	}
	n := min(frames, limit-padding-prime)
	s.cut += uint64(frames - n)
	total := prime + n
	if total == 0 {
		return nil
	}
	var buf unsafe.Pointer
	if err := hrErr("render GetBuffer", comCall(s.renSvc, slotGetBuffer, uintptr(total), uintptr(unsafe.Pointer(&buf)))); err != nil {
		return err
	}
	flags := uintptr(0)
	if silent || buf == nil {
		flags = bufferflagsSilent
	} else {
		dst := unsafe.Slice((*byte)(buf), int(total)*frameBytes)
		clear(dst[:int(prime)*frameBytes])
		copy(dst[int(prime)*frameBytes:], unsafe.Slice((*byte)(data), int(n)*frameBytes))
	}
	return hrErr("render ReleaseBuffer", comCall(s.renSvc, slotReleaseBuffer, uintptr(total), flags))
}

// close stops the streams and releases every COM object and the event (any subset may be set).
func (s *pipe) close() {
	if s.capStarted {
		comCall(s.capClient, slotACStop)
	}
	if s.renRun {
		comCall(s.renClient, slotACStop)
	}
	for _, p := range []*unsafe.Pointer{&s.capSvc, &s.renSvc, &s.capClient, &s.renClient, &s.capDev, &s.renDev, &s.en} {
		release(*p)
		*p = nil
	}
	if s.event != 0 {
		windows.CloseHandle(s.event)
		s.event = 0
	}
}
