// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows

package platform

import (
	"cmp"
	"encoding/xml"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/sys/windows/registry"
)

// Toasts go straight through WinRT (ToastNotificationManager, see winrt_windows.go). An unpackaged exe needs an
// AppUserModelID: SetupNotifications registers HKCU\Software\Classes\AppUserModelId\Orbit (display name, icon,
// COM activator), and the activator routes toast clicks back into this process while it runs. The Microsoft
// Store package declares the same activator in its manifest (desktop:ToastNotificationActivation + com:ExeServer
// with toastCLSID) and has the package's AppUserModelID, so nothing is registered when packaged.

const (
	toastAppID   = "Orbit"
	toastAppKey  = `Software\Classes\AppUserModelId\` + toastAppID
	toastQueue   = 16
	toastTitleMx = 120
	toastTextMx  = 600
)

// toastCLSID is Orbit's INotificationActivationCallback class (also in packaging/windows/msix/AppxManifest.xml.in).
var toastCLSID = mustGUID("{7D2C9B1E-4A6F-4E83-9C55-0B1D2E3F4A61}")

var toasts struct {
	once sync.Once
	ch   chan string
	done chan struct{} // NotifyAndWait: one value per toastFlush taken off the queue
}

// toastFlush is queued behind a toast by NotifyAndWait (toastXML always starts with "<toast").
const toastFlush = "flush"

// SetupNotifications registers the AppUserModelID with the icon (written to DataDir) and the click activator.
func SetupNotifications(iconPNG []byte) {
	if Packaged() {
		startToasts()
		return
	}
	icon := ""
	if len(iconPNG) > 0 {
		p := filepath.Join(DataDir(), "icon.png")
		if old, err := os.ReadFile(p); err == nil && string(old) == string(iconPNG) {
			icon = p
		} else if err := os.WriteFile(p, iconPNG, 0o644); err == nil {
			icon = p
		}
	}
	k, _, err := registry.CreateKey(registry.CURRENT_USER, toastAppKey, registry.SET_VALUE)
	if err == nil {
		defer k.Close()
		err = errors.Join(k.SetStringValue("DisplayName", DisplayName), k.SetStringValue("CustomActivator", toastCLSID.String()))
		if icon != "" {
			err = errors.Join(err, k.SetStringValue("IconUri", icon))
		}
	}
	if err != nil {
		log.Printf("notifications: %v", err)
	}
	startToasts()
}

// toastReplyInput is the id of a toast's reply box (NoteReply); the activator reads its text under this key.
const toastReplyInput = "reply"

func replyOK(r *NoteReply) bool { return r != nil && strings.HasPrefix(r.Args, ToastReplyPrefix) }

// toastClicked runs when the user clicks a toast (or its button) while Orbit runs. input holds the toast's text
// boxes by id: Windows passes them with every activation of a toast that has one (Dismiss and a body click too), so
// only the Send button's arguments (ToastReplyPrefix) go to OnToastReply; everything else is a plain click.
func toastClicked(args string, input map[string]string) {
	text, typed := input[toastReplyInput]
	switch {
	case strings.HasPrefix(args, ToastReplyPrefix):
		if typed && OnToastReply != nil {
			OnToastReply(args, text) // the receiver validates the arguments, like OnToast
		}
	case args == "ring_stop":
		stopRing()
	case strings.HasPrefix(args, ToastPrefix):
		if OnToast != nil {
			OnToast(args) // the receiver validates: the activator is reachable by any local process
		}
	case strings.HasPrefix(args, "open:"):
		// Only what Orbit saved, resolved first: the activator is reachable by any local process.
		if err := openSaved(strings.TrimPrefix(args, "open:")); err != nil {
			log.Printf("toast: open refused: %v", err)
		}
	}
}

func startToasts() {
	toasts.once.Do(func() {
		toasts.ch = make(chan string, toastQueue)
		toasts.done = make(chan struct{}, toastQueue)
		go toastLoop()
	})
}

// Notify queues a toast; a full queue drops it (a flood of phone notifications must not pile up).
func Notify(n Note) {
	startToasts()
	select {
	case toasts.ch <- toastXML(n):
	default:
		log.Printf("toast dropped (queue full)")
	}
}

// NotifyAndWait shows n and waits (at most max) until Windows has it: for short-lived processes such as the
// update installer, which would otherwise exit before the toast loop got to it.
func NotifyAndWait(n Note, max time.Duration) {
	Notify(n)
	select {
	case toasts.ch <- toastFlush:
	default:
		return
	}
	select {
	case <-toasts.done:
	case <-time.After(max):
	}
}

// toastLoop shows toasts one by one on a thread that stays locked: it initialises the WinRT multithreaded
// apartment, which must outlive every toast and the click activator registered in it.
func toastLoop() {
	runtime.LockOSThread()
	err := winrtInit()
	if err != nil {
		log.Printf("toast: WinRT unavailable, notifications are off: %v", err)
	}
	for x := range toasts.ch {
		if x == toastFlush {
			select {
			case toasts.done <- struct{}{}:
			default:
			}
			continue
		}
		if err != nil {
			continue // drain the queue
		}
		if err := showToast(AppUserModelID(), x); err != nil {
			log.Printf("toast: %v", err)
		}
	}
}

// toastXML builds the ToastGeneric payload. A URL opens through protocol activation (works even when the
// click arrives after Orbit quit); paths and the Stop button come back through the COM activator.
func toastXML(n Note) string {
	act, launch := "foreground", ""
	switch {
	case n.URL != "" && (strings.HasPrefix(strings.ToLower(n.URL), "https://") || strings.HasPrefix(strings.ToLower(n.URL), "http://")):
		act, launch = "protocol", n.URL // only web links: never file:, ms-settings:, search-ms: …
	case n.Path != "":
		launch = "open:" + n.Path
	case strings.HasPrefix(n.Args, ToastPrefix):
		launch = n.Args
	}
	var b strings.Builder
	fmt.Fprintf(&b, `<toast activationType="%s" launch="%s"`, act, esc(launch))
	if n.Ring || n.Long {
		b.WriteString(` duration="long"`)
	}
	fmt.Fprintf(&b, `><visual><binding template="ToastGeneric"><text hint-maxLines="1">%s</text>`, esc(toastTitle(n)))
	if text := stripFormat(n.Text); text != "" {
		fmt.Fprintf(&b, `<text>%s</text>`, esc(clipRunes(text, toastTextMx)))
	}
	b.WriteString(`</binding></visual>`)
	if n.Silent || n.Ring { // the ring sound is played separately (and loops)
		b.WriteString(`<audio silent="true"/>`)
	}
	if n.Ring {
		b.WriteString(`<actions><action content="Stop" arguments="ring_stop" activationType="foreground"/></actions>`)
	} else if len(n.Buttons) > 0 || replyOK(n.Reply) {
		b.WriteString(`<actions>`)
		shown := 0
		if replyOK(n.Reply) { // PROTOCOL 47: the text box and its Send button come first
			fmt.Fprintf(&b, `<input id="%s" type="text" placeHolderContent="%s"/>`, toastReplyInput, esc(CleanDisplay(n.Reply.Placeholder, 40)))
			fmt.Fprintf(&b, `<action content="%s" arguments="%s" activationType="foreground" hint-inputId="%s"/>`,
				esc(CleanDisplay(cmp.Or(n.Reply.Label, "Send"), 40)), esc(n.Reply.Args), toastReplyInput)
			shown++
		}
		for _, btn := range n.Buttons {
			if shown == 5 || !strings.HasPrefix(btn.Args, ToastPrefix) { // Windows shows at most 5
				continue
			}
			fmt.Fprintf(&b, `<action content="%s" arguments="%s" activationType="foreground"/>`, esc(CleanDisplay(btn.Label, 40)), esc(btn.Args))
			shown++
		}
		b.WriteString(`</actions>`)
	}
	b.WriteString(`</toast>`)
	return b.String()
}

// toastTitle is "<Device>: <Title>" for notes about a device (the authenticated name always comes first and
// can't be reordered by bidi characters in the title), else the title.
func toastTitle(n Note) string {
	title := CleanDisplay(n.Title, toastTitleMx)
	if dev := CleanDisplay(n.Device, 40); dev != "" {
		if title == "" {
			return dev
		}
		return clipRunes(dev+": "+title, toastTitleMx)
	}
	return title
}

// stripFormat drops Unicode format characters (bidi overrides, zero-width joiners) from multi-line text.
func stripFormat(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Bidi_Control, r) {
			return -1
		}
		return r
	}, s)
}

// esc escapes for XML text and attributes, dropping characters XML 1.0 can't carry at all.
func esc(s string) string {
	s = strings.Map(func(r rune) rune {
		if (r < 0x20 && r != '\n' && r != '\t') || r == 0xFFFE || r == 0xFFFF {
			return -1
		}
		return r
	}, strings.ToValidUTF8(s, string(utf8.RuneError)))
	var b strings.Builder
	xml.EscapeText(&b, []byte(s))
	return b.String()
}

func clipRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n-1]) + "…"
}

// removeToastRegistration undoes SetupNotifications (uninstall).
func removeToastRegistration() error {
	if err := registry.DeleteKey(registry.CURRENT_USER, toastAppKey); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	return nil
}
