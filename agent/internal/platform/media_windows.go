// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package platform

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"orbit/internal/model"
)

// Now playing through WinRT's GlobalSystemMediaTransportControlsSessionManager (PROTOCOL 22), in-process with
// raw vtable calls like the toasts (no script hosts, no cgo):
//
//	SessionManager.RequestAsync → GetCurrentSession → SourceAppUserModelId, GetPlaybackInfo (status, controls),
//	TryGetMediaPropertiesAsync (title, artist, album, thumbnail), GetTimelineProperties (position, duration)
//
// Interface layouts are from windows.media.control.h (slots 0–5 are IUnknown + IInspectable). The objects are
// agile, so a fresh multithreaded apartment per call (withWinRT) is enough.

var (
	procWindowsGetStringRawBuffer   = combase.NewProc("WindowsGetStringRawBuffer")
	procCreateStreamOverRAStream    = windows.NewLazySystemDLL("shcore.dll").NewProc("CreateStreamOverRandomAccessStream")
	procSHCreateItemFromParsingName = windows.NewLazySystemDLL("shell32.dll").NewProc("SHCreateItemFromParsingName")
	procCoTaskMemFreeMedia          = windows.NewLazySystemDLL("ole32.dll").NewProc("CoTaskMemFree")

	iidGSMTCManagerStatics = mustGUID("{2050C4EE-11A0-57DE-AED7-C97C70338245}")
	iidIStream             = mustGUID("{0000000C-0000-0000-C000-000000000046}")
	iidIShellItem          = mustGUID("{43826D1E-E718-42EE-BC55-A1E261C37BFE}")
)

const (
	gsmtcClass = "Windows.Media.Control.GlobalSystemMediaTransportControlsSessionManager"
	mediaWait  = 3 * time.Second

	slotMgrRequestAsync = 6 // IGlobalSystemMediaTransportControlsSessionManagerStatics
	slotMgrCurrent      = 6 // IGlobalSystemMediaTransportControlsSessionManager::GetCurrentSession

	// IGlobalSystemMediaTransportControlsSession
	slotSessAUMID      = 6
	slotSessProps      = 7 // TryGetMediaPropertiesAsync
	slotSessTimeline   = 8
	slotSessPlayback   = 9
	slotSessPlay       = 10
	slotSessPause      = 11
	slotSessStop       = 12
	slotSessNext       = 16
	slotSessPrevious   = 17
	slotSessToggle     = 20
	slotSessChangePos  = 24 // TryChangePlaybackPositionAsync(INT64 ticks)
	slotPropTitle      = 6  // IGlobalSystemMediaTransportControlsSessionMediaProperties
	slotPropAlbumArt   = 8  // AlbumArtist
	slotPropArtist     = 9
	slotPropAlbum      = 10
	slotPropThumbnail  = 15
	slotTLStart        = 6 // IGlobalSystemMediaTransportControlsSessionTimelineProperties (TimeSpan, 100 ns)
	slotTLEnd          = 7
	slotTLPosition     = 10
	slotTLUpdated      = 11 // DateTime (FILETIME ticks)
	slotPBControls     = 6  // IGlobalSystemMediaTransportControlsSessionPlaybackInfo
	slotPBStatus       = 7
	slotCtlNext        = 12 // IGlobalSystemMediaTransportControlsSessionPlaybackControls (boolean getters)
	slotCtlPrevious    = 13
	slotCtlPosition    = 20 // IsPlaybackPositionEnabled
	slotStreamOpenRead = 6  // IRandomAccessStreamReference::OpenReadAsync
	slotIStreamRead    = 3  // ISequentialStream::Read
	slotShellItemName  = 5  // IShellItem::GetDisplayName

	pbClosed, pbOpened, pbChanging, pbStopped, pbPlaying, pbPaused = 0, 1, 2, 3, 4, 5
)

// NowPlaying reads the current media session; nil, nil when no app has one. The thumbnail is read (and turned
// into ≤ 96×96 JPEG art) only when the track's Key differs from artKey.
func NowPlaying(artKey string) (np *MediaInfo, err error) {
	err = withMedia(func(sess unsafe.Pointer) error {
		n := &MediaInfo{State: model.MediaPaused, At: time.Now().UTC()}
		var h hstring
		if int32(comCall(sess, slotSessAUMID, uintptr(unsafe.Pointer(&h)))) >= 0 {
			n.AUMID = takeHString(h)
		}
		status := int32(pbOpened)
		var pb unsafe.Pointer
		if int32(comCall(sess, slotSessPlayback, uintptr(unsafe.Pointer(&pb)))) >= 0 && pb != nil {
			comCall(pb, slotPBStatus, uintptr(unsafe.Pointer(&status)))
			var ctl unsafe.Pointer
			if int32(comCall(pb, slotPBControls, uintptr(unsafe.Pointer(&ctl)))) >= 0 && ctl != nil {
				n.CanNext, n.CanPrev, n.CanSeek = boolProp(ctl, slotCtlNext), boolProp(ctl, slotCtlPrevious), boolProp(ctl, slotCtlPosition)
				release(ctl)
			}
			release(pb)
		}
		switch status {
		case pbPlaying, pbChanging:
			n.State = model.MediaPlaying
		case pbStopped, pbClosed:
			n.State = model.MediaStopped
		}
		var props unsafe.Pointer
		var op unsafe.Pointer
		if int32(comCall(sess, slotSessProps, uintptr(unsafe.Pointer(&op)))) >= 0 && op != nil {
			if awaitOp(op, mediaWait) == nil {
				comCall(op, slotGetResults, uintptr(unsafe.Pointer(&props)))
			}
			release(op)
		}
		if props != nil {
			defer release(props)
			n.Title = strProp(props, slotPropTitle)
			n.Artist = strProp(props, slotPropArtist)
			if n.Artist == "" {
				n.Artist = strProp(props, slotPropAlbumArt)
			}
			n.Album = strProp(props, slotPropAlbum)
		}
		if status == pbClosed && n.Title == "" {
			return nil
		}
		var tl unsafe.Pointer
		if int32(comCall(sess, slotSessTimeline, uintptr(unsafe.Pointer(&tl)))) >= 0 && tl != nil {
			var start, end, pos, updated int64
			comCall(tl, slotTLStart, uintptr(unsafe.Pointer(&start)))
			comCall(tl, slotTLEnd, uintptr(unsafe.Pointer(&end)))
			comCall(tl, slotTLPosition, uintptr(unsafe.Pointer(&pos)))
			comCall(tl, slotTLUpdated, uintptr(unsafe.Pointer(&updated)))
			release(tl)
			if end > start {
				n.Duration = time.Duration(end-start) * 100
				n.Position = time.Duration(min(max(pos-start, 0), end-start)) * 100
			}
			if updated > 0 {
				ft := windows.Filetime{LowDateTime: uint32(updated), HighDateTime: uint32(updated >> 32)}
				if at := time.Unix(0, ft.Nanoseconds()).UTC(); at.Before(n.At) && n.At.Sub(at) < 24*time.Hour {
					n.At = at
				}
			}
		}
		n.CanSeek = n.CanSeek && n.Duration > 0
		n.App = mediaAppName(n.AUMID)
		if props != nil && artKey != ArtSkip && n.Key() != artKey {
			n.ArtRead = true
			if raw := thumbnail(props); len(raw) > 0 {
				n.setArt(raw)
			}
		}
		np = n
		return nil
	})
	if errors.Is(err, ErrNoMedia) {
		return nil, nil
	}
	return np, err
}

// MediaControl runs a PC media action (model.Media*) on the current session.
func MediaControl(action string, pos time.Duration) error {
	return withMedia(func(sess unsafe.Pointer) error {
		var slot int
		var args []uintptr
		switch action {
		case model.MediaPlayPause:
			slot = slotSessToggle
		case model.MediaPlay:
			slot = slotSessPlay
		case model.MediaPause:
			slot = slotSessPause
		case model.MediaStop:
			slot = slotSessStop
		case model.MediaNext:
			slot = slotSessNext
		case model.MediaPrevious:
			slot = slotSessPrevious
		case model.MediaSeek:
			var start int64
			var tl unsafe.Pointer
			if int32(comCall(sess, slotSessTimeline, uintptr(unsafe.Pointer(&tl)))) >= 0 && tl != nil {
				comCall(tl, slotTLStart, uintptr(unsafe.Pointer(&start)))
				release(tl)
			}
			slot, args = slotSessChangePos, []uintptr{uintptr(start + int64(pos/100))}
		default:
			return fmt.Errorf("unknown media action %q", action)
		}
		var op unsafe.Pointer
		if err := hrErr("media "+action, comCall(sess, slot, append(args, uintptr(unsafe.Pointer(&op)))...)); err != nil {
			return err
		}
		if op == nil {
			return errors.New("media " + action + ": no operation")
		}
		defer release(op)
		if err := awaitOp(op, mediaWait); err != nil {
			return err
		}
		var done uint8
		if err := hrErr("media "+action, comCall(op, slotGetResults, uintptr(unsafe.Pointer(&done)))); err != nil {
			return err
		}
		if done == 0 {
			return errors.New("the app didn't accept that")
		}
		return nil
	})
}

// withMedia runs f with the current session (ErrNoMedia without one) on a WinRT thread; panics become errors.
func withMedia(f func(sess unsafe.Pointer) error) error {
	return withWinRT(func() (err error) {
		defer func() {
			if r := recover(); r != nil {
				err = fmt.Errorf("media: panic: %v", r)
			}
		}()
		statics, err := activationFactory(gsmtcClass, &iidGSMTCManagerStatics)
		if err != nil {
			return err
		}
		defer release(statics)
		var op unsafe.Pointer
		if err := hrErr("RequestAsync", comCall(statics, slotMgrRequestAsync, uintptr(unsafe.Pointer(&op)))); err != nil {
			return err
		}
		if op == nil {
			return errors.New("RequestAsync: no operation")
		}
		defer release(op)
		if err := awaitOp(op, mediaWait); err != nil {
			return err
		}
		var mgr unsafe.Pointer
		if err := hrErr("RequestAsync results", comCall(op, slotGetResults, uintptr(unsafe.Pointer(&mgr)))); err != nil {
			return err
		}
		if mgr == nil {
			return ErrNoMedia
		}
		defer release(mgr)
		var sess unsafe.Pointer
		if int32(comCall(mgr, slotMgrCurrent, uintptr(unsafe.Pointer(&sess)))) < 0 || sess == nil {
			return ErrNoMedia
		}
		defer release(sess)
		return f(sess)
	})
}

// awaitOp waits for a WinRT async operation to complete; an error if it failed, was cancelled or timed out.
func awaitOp(op unsafe.Pointer, timeout time.Duration) error {
	info, err := queryInterface(op, &iidIAsyncInfo)
	if err != nil {
		return err
	}
	defer release(info)
	deadline := time.Now().Add(timeout)
	for wait := time.Millisecond; ; wait = min(wait*2, 50*time.Millisecond) {
		var st int32
		if err := hrErr("IAsyncInfo.Status", comCall(info, slotAsyncStatus, uintptr(unsafe.Pointer(&st)))); err != nil {
			return err
		}
		switch st {
		case asyncCompleted:
			return nil
		case asyncStarted:
		default:
			var code int32
			comCall(info, slotAsyncErrorCode, uintptr(unsafe.Pointer(&code)))
			return fmt.Errorf("async status %d (0x%08X)", st, uint32(code))
		}
		if time.Now().After(deadline) {
			comCall(info, slotAsyncCancel)
			return errors.New("no answer in time")
		}
		time.Sleep(wait)
	}
}

// takeHString copies an HSTRING the callee handed us and frees it.
func takeHString(h hstring) string {
	if h == 0 {
		return ""
	}
	defer h.free()
	var n uint32
	p, _, _ := procWindowsGetStringRawBuffer.Call(uintptr(h), uintptr(unsafe.Pointer(&n)))
	if p == 0 || n == 0 {
		return ""
	}
	return windows.UTF16ToString(unsafe.Slice(*(**uint16)(unsafe.Pointer(&p)), n))
}

func strProp(obj unsafe.Pointer, slot int) string {
	var h hstring
	if int32(comCall(obj, slot, uintptr(unsafe.Pointer(&h)))) < 0 {
		return ""
	}
	return strings.TrimSpace(takeHString(h))
}

func boolProp(obj unsafe.Pointer, slot int) bool {
	var b uint8
	return int32(comCall(obj, slot, uintptr(unsafe.Pointer(&b)))) >= 0 && b != 0
}

// thumbnail reads the track's thumbnail stream (IRandomAccessStreamReference → IStream), at most maxArtIn bytes.
func thumbnail(props unsafe.Pointer) []byte {
	var ref unsafe.Pointer
	if int32(comCall(props, slotPropThumbnail, uintptr(unsafe.Pointer(&ref)))) < 0 || ref == nil {
		return nil
	}
	defer release(ref)
	var op unsafe.Pointer
	if int32(comCall(ref, slotStreamOpenRead, uintptr(unsafe.Pointer(&op)))) < 0 || op == nil {
		return nil
	}
	defer release(op)
	if awaitOp(op, mediaWait) != nil {
		return nil
	}
	var ras unsafe.Pointer
	if int32(comCall(op, slotGetResults, uintptr(unsafe.Pointer(&ras)))) < 0 || ras == nil {
		return nil
	}
	defer release(ras)
	var st unsafe.Pointer
	if hr, _, _ := procCreateStreamOverRAStream.Call(uintptr(ras), uintptr(unsafe.Pointer(&iidIStream)), uintptr(unsafe.Pointer(&st))); int32(hr) < 0 || st == nil {
		return nil
	}
	defer release(st)
	var out []byte
	buf := make([]byte, 64<<10)
	for len(out) < maxArtIn {
		var n uint32
		hr := comCall(st, slotIStreamRead, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), uintptr(unsafe.Pointer(&n)))
		if int32(hr) < 0 {
			return nil
		}
		out = append(out, buf[:n]...)
		if n == 0 || hr == sFalse {
			break
		}
	}
	return out
}

var appNames sync.Map // AUMID → display name

// mediaAppName is the app's name as the Start menu shows it (shell:AppsFolder), else a guess from the AUMID.
func mediaAppName(aumid string) string {
	if aumid == "" {
		return ""
	}
	if v, ok := appNames.Load(aumid); ok {
		return v.(string)
	}
	n := shellAppName(aumid)
	if n == "" || strings.HasSuffix(strings.ToLower(n), ".exe") || len(n) > 64 {
		n = AppFromAUMID(aumid)
	}
	appNames.Store(aumid, n)
	return n
}

// shellAppName looks the AUMID up in the Apps folder (works for packaged apps and Start menu shortcuts with an
// AppUserModelID, e.g. "Chrome", Firefox's hash). Caller holds COM.
func shellAppName(aumid string) string {
	if strings.ContainsAny(aumid, `\/:`) {
		return ""
	}
	p, err := windows.UTF16PtrFromString(`shell:AppsFolder\` + aumid)
	if err != nil {
		return ""
	}
	var item unsafe.Pointer
	if hr, _, _ := procSHCreateItemFromParsingName.Call(uintptr(unsafe.Pointer(p)), 0, uintptr(unsafe.Pointer(&iidIShellItem)),
		uintptr(unsafe.Pointer(&item))); int32(hr) < 0 || item == nil {
		return ""
	}
	defer release(item)
	var name *uint16
	if int32(comCall(item, slotShellItemName, 0 /* SIGDN_NORMALDISPLAY */, uintptr(unsafe.Pointer(&name)))) < 0 || name == nil {
		return ""
	}
	defer procCoTaskMemFreeMedia.Call(uintptr(unsafe.Pointer(name)))
	return strings.TrimSpace(windows.UTF16PtrToString(name))
}
