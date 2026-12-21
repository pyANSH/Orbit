// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package platform

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"runtime"
	"testing"
	"unsafe"
)

// TestClipboardImagePrivate puts an image on the real clipboard privately (PROTOCOL 31.4, a received screenshot's
// Copy) and checks the private markers and both image formats are there; a normal image has no markers. It
// replaces the clipboard (the text on it before is put back), so it only runs with
//
//	ORBIT_CLIPBOARD=1 platform.test.exe -test.run TestClipboardImagePrivate -test.v
func TestClipboardImagePrivate(t *testing.T) {
	if os.Getenv("ORBIT_CLIPBOARD") != "1" {
		t.Skip("set ORBIT_CLIPBOARD=1 to use this machine's clipboard")
	}
	before, _ := ClipboardText()
	t.Cleanup(func() { SetClipboardText(before) })
	img := image.NewRGBA(image.Rect(0, 0, 4, 3))
	img.Set(1, 1, color.RGBA{200, 10, 10, 255})
	var b bytes.Buffer
	png.Encode(&b, img)

	if err := SetClipboardImagePrivate(b.Bytes()); err != nil {
		t.Fatal(err)
	}
	if _, sensitive, err := ClipboardSnapshot(); err != nil || !sensitive {
		t.Fatalf("private image: sensitive %v, %v", sensitive, err)
	}
	if !imageFormats(t) {
		t.Fatal("private image: CF_DIB / PNG missing")
	}
	if seq := ClipboardSeq(); seq == 0 || seq != ownImageSeq.Load() {
		t.Errorf("not noted as Orbithread's own (seq %d, own %d)", seq, ownImageSeq.Load())
	}

	if err := SetClipboardImage(b.Bytes()); err != nil {
		t.Fatal(err)
	}
	if _, sensitive, err := ClipboardSnapshot(); err != nil || sensitive {
		t.Fatalf("normal image: sensitive %v, %v", sensitive, err)
	}
	if !imageFormats(t) {
		t.Fatal("normal image: CF_DIB / PNG missing")
	}
}

func imageFormats(t *testing.T) bool {
	t.Helper()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := openClipboard(); err != nil {
		t.Fatal(err)
	}
	defer procCloseClipboard.Call()
	pngFormat, _, _ := procRegisterClipboardFormatW.Call(uintptr(unsafe.Pointer(wstr("PNG"))))
	return formatAvailable(cfDIB) && formatAvailable(pngFormat)
}
