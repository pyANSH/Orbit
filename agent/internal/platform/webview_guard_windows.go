// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package platform

import (
	"log"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"unsafe"

	"golang.org/x/sys/windows"
	"orbit/internal/webview2/edge"
	"orbit/internal/webview2/loader"
)

// WebView2 hardening (PROTOCOL 19.4): the dashboard window only ever shows the dashboard origin, opens no
// windows, has no devtools / context menu / autofill / host objects / web messages in release builds, and
// ignores WEBVIEW2_* environment overrides (browser folder, user data, extra arguments such as
// --remote-debugging-port) inherited from whoever started Orbit.

// vtable slots (WebView2.h)
const (
	slotControllerGetCoreWebView2   = 25 // ICoreWebView2Controller::get_CoreWebView2
	slotAddNavigationStarting       = 7  // ICoreWebView2::add_NavigationStarting
	slotAddFrameNavigationStarting  = 17 // ICoreWebView2::add_FrameNavigationStarting
	slotAddNewWindowRequested       = 44 // ICoreWebView2::add_NewWindowRequested
	slotNavArgsGetURI               = 3  // ICoreWebView2NavigationStartingEventArgs::get_Uri
	slotNavArgsPutCancel            = 8  // ICoreWebView2NavigationStartingEventArgs::put_Cancel
	slotNewWindowArgsGetURI         = 3  // ICoreWebView2NewWindowRequestedEventArgs::get_Uri
	slotNewWindowArgsPutHandled     = 6  // ICoreWebView2NewWindowRequestedEventArgs::put_Handled
	slotSettingsPutPasswordAutosave = 26 // ICoreWebView2Settings4::put_IsPasswordAutosaveEnabled
	slotSettingsPutGeneralAutofill  = 28 // ICoreWebView2Settings4::put_IsGeneralAutofillEnabled
)

// IID_ICoreWebView2Settings4
var iidSettings4 = mustGUID("{CB56846C-4168-4D53-B04F-03B6D6796FF2}")

// navOrigin is "http://127.0.0.1:<port>" of the window being shown.
var navOrigin atomic.Value

// comHandler is a minimal COM event handler: IUnknown (static object, no ref counting) + Invoke.
type comHandler struct{ vtbl *comHandlerVtbl }

type comHandlerVtbl struct{ QueryInterface, AddRef, Release, Invoke uintptr }

var handlers = sync.OnceValue(func() (h struct{ nav, newWindow *comHandler }) {
	qi := windows.NewCallback(func(this *comHandler, riid unsafe.Pointer, out *unsafe.Pointer) uintptr {
		*out = unsafe.Pointer(this)
		return 0
	})
	ref := windows.NewCallback(func(this *comHandler) uintptr { return 1 })
	h.nav = &comHandler{&comHandlerVtbl{qi, ref, ref, windows.NewCallback(onNavigationStarting)}}
	h.newWindow = &comHandler{&comHandlerVtbl{qi, ref, ref, windows.NewCallback(onNewWindowRequested)}}
	return h
})

// takeString reads and frees a CoTaskMem string returned by a getter.
func takeString(p *uint16) string {
	if p == nil {
		return ""
	}
	s := windows.UTF16PtrToString(p)
	windows.CoTaskMemFree(unsafe.Pointer(p))
	return s
}

// dashboardURL reports whether u is on the dashboard origin.
func dashboardURL(u string) bool {
	origin, _ := navOrigin.Load().(string)
	p, err := url.Parse(u)
	return err == nil && origin != "" && p.User == nil && strings.EqualFold(p.Scheme+"://"+p.Host, origin)
}

func onNavigationStarting(this *comHandler, sender, args unsafe.Pointer) uintptr {
	var uri *uint16
	comCall(args, slotNavArgsGetURI, uintptr(unsafe.Pointer(&uri)))
	if u := takeString(uri); !dashboardURL(u) {
		comCall(args, slotNavArgsPutCancel, 1)
		log.Printf("window: blocked a navigation away from the dashboard")
	}
	return 0
}

func onNewWindowRequested(this *comHandler, sender, args unsafe.Pointer) uintptr {
	comCall(args, slotNewWindowArgsPutHandled, 1) // handled without a NewWindow: nothing opens
	log.Printf("window: blocked a new window")
	return 0
}

// webView2Env prepares the process environment for WebView2, once, before the first window creates its environment:
// the Orbit window and the pop-out run on threads of their own, and changing the environment while the other one
// reads it would race.
// Every window shares one browser process (one data folder), so its arguments are set here for all of them: audio
// may play without a click first (a window may sound before it was ever clicked). The guard keeps every window on the dashboard's own origin.
var webView2Env = sync.OnceFunc(func() {
	clearWebView2Env()
	os.Setenv("WEBVIEW2_DEFAULT_BACKGROUND_COLOR", "FF09090B")                                       // read when a controller is created
	os.Setenv("WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS", "--autoplay-policy=no-user-gesture-required") // read when the environment is created
})

// clearWebView2Env drops WEBVIEW2_* overrides before the WebView2 environment is created.
func clearWebView2Env() {
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if k != "" && strings.HasPrefix(strings.ToUpper(k), "WEBVIEW2_") {
			os.Unsetenv(k)
		}
	}
}

// originOf returns scheme://host of u.
func originOf(u string) string {
	p, err := url.Parse(u)
	if err != nil || p.Scheme == "" || p.Host == "" {
		return ""
	}
	return strings.ToLower(p.Scheme) + "://" + strings.ToLower(p.Host)
}

// guardWebView applies the settings and installs the navigation guards. Called after Embed, before Navigate.
func guardWebView(c *edge.Chromium) {
	if s, err := c.GetSettings(); err == nil {
		s.PutIsStatusBarEnabled(false)
		s.PutAreDevToolsEnabled(debugWebView)
		s.PutAreDefaultContextMenusEnabled(debugWebView)
		s.PutAreHostObjectsAllowed(false)
		s.PutIsWebMessageEnabled(false)
		disableAutofill(unsafe.Pointer(s))
	} else {
		log.Printf("window: webview2 settings: %v", err)
	}
	for _, k := range []edge.CoreWebView2PermissionKind{edge.CoreWebView2PermissionKindMicrophone, edge.CoreWebView2PermissionKindCamera,
		edge.CoreWebView2PermissionKindGeolocation, edge.CoreWebView2PermissionKindNotifications, edge.CoreWebView2PermissionKindOtherSensors} {
		c.SetPermission(k, edge.CoreWebView2PermissionStateDeny)
	}
	ctrl := c.GetController()
	if ctrl == nil {
		return
	}
	var wv unsafe.Pointer
	if hr := comCall(unsafe.Pointer(ctrl), slotControllerGetCoreWebView2, uintptr(unsafe.Pointer(&wv))); int32(hr) < 0 || wv == nil {
		log.Printf("window: get_CoreWebView2 failed: %#x", uint32(hr))
		return
	}
	defer release(wv)
	h := handlers() // static objects, reachable for as long as native code may call them
	var token int64
	for _, add := range []struct {
		slot int
		h    *comHandler
	}{{slotAddNavigationStarting, h.nav}, {slotAddFrameNavigationStarting, h.nav}, {slotAddNewWindowRequested, h.newWindow}} {
		if hr := comCall(wv, add.slot, uintptr(unsafe.Pointer(add.h)), uintptr(unsafe.Pointer(&token))); int32(hr) < 0 {
			log.Printf("window: adding a navigation guard failed: %#x", uint32(hr))
		}
	}
}

// disableAutofill turns off password saving and form autofill (ICoreWebView2Settings4). Runtimes too old for
// the interface (or a failing QueryInterface on a runtime ≥ 100, where it always exists) fall back to the
// merged vtable, as go-webview2 does for the later settings.
func disableAutofill(settings unsafe.Pointer) {
	var s4 unsafe.Pointer
	if hr := comCall(settings, 0, uintptr(unsafe.Pointer(&iidSettings4)), uintptr(unsafe.Pointer(&s4))); int32(hr) >= 0 && s4 != nil {
		defer release(s4)
	} else if runtimeMajor() >= 100 {
		s4 = settings
	} else {
		log.Printf("window: autofill settings unavailable")
		return
	}
	comCall(s4, slotSettingsPutPasswordAutosave, 0)
	comCall(s4, slotSettingsPutGeneralAutofill, 0)
}

func runtimeMajor() int {
	v, err := loader.GetInstalledVersion()
	if err != nil {
		return 0
	}
	major, _, _ := strings.Cut(v, ".")
	n, _ := strconv.Atoi(major)
	return n
}
