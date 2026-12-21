// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/ebitengine/purego/objc"

	"orbit/internal/cocoa"
)

// Notifications on macOS go through the User Notifications framework (Notification Center): the first one asks
// the user once; buttons become notification actions; a click on the body opens the note's URL or path or calls
// OnToast. A reply box (NoteReply, PROTOCOL 47) is a text-input action (UNTextInputNotificationAction) listed first:
// its Send calls OnToastReply with the typed text, as a Windows toast's does. An unbundled binary (development) can't use the framework, so it falls back to `osascript` (no
// buttons, no clicks).

var notes struct {
	sync.Mutex
	center     ID            // UNUserNotificationCenter, 0 = fallback
	categories map[string]ID // category id → UNNotificationCategory (retained)
	ready      bool          // SetupNotifications ran
	seq        int
}

const ringNoteID = "orbit-ring"

// SetupNotifications installs the delegate and asks for permission (once; later calls are no-ops). Call before
// the app runs so clicks that launched Orbit are delivered.
func SetupNotifications(iconPNG []byte) {
	notes.Lock()
	defer notes.Unlock()
	if notes.ready {
		return
	}
	notes.ready = true
	cocoa.Main(func() {
		if cocoa.Send(cocoa.Send(cocoa.Class("NSBundle"), "mainBundle"), "bundleIdentifier") == 0 {
			log.Printf("notifications: not running from Orbit.app, using osascript")
			return
		}
		cocoa.Load("UserNotifications")
		c := cocoa.Send(cocoa.Class("UNUserNotificationCenter"), "currentNotificationCenter")
		if c == 0 {
			return
		}
		cocoa.Send(c, "setDelegate:", cocoa.Send(noteDelegateClass(), "new"))
		done := cocoa.Block(func(_ objc.Block, granted bool, err ID) {
			if !granted {
				why := ""
				if err != 0 { // macOS's reason (UNErrorDomain 1 = not allowed): tells a denial from a refused request
					why = fmt.Sprintf(" [%s %d: %s]", cocoa.GoString(cocoa.Send(err, "domain")),
						cocoa.Get[int](err, "code"), cocoa.GoString(cocoa.Send(err, "localizedDescription")))
				}
				log.Printf("notifications: not allowed (System Settings → Notifications → Orbithread)%s", why)
			}
		})
		cocoa.Send(c, "requestAuthorizationWithOptions:completionHandler:", uint64(1|2|4), done) // badge, sound, alert
		notes.center = c
		notes.categories = map[string]ID{}
	})
}

// Notify shows a notification; never blocks, never fails loudly.
func Notify(n Note) {
	title := CleanDisplay(n.Title, 120)
	if d := CleanDisplay(n.Device, 60); d != "" {
		title = d + ": " + title // PROTOCOL 19.6: a remote device can't look like this Mac
	}
	text := CleanDisplay(n.Text, 600)
	notes.Lock()
	c := notes.center
	notes.Unlock()
	if c == 0 {
		go osascriptNote(title, text, n.Silent)
		return
	}
	cocoa.Async(func() { post(c, n, title, text) })
}

// NotifyAndWait is Notify, then a short wait so a process about to exit doesn't take the request with it.
func NotifyAndWait(n Note, max time.Duration) {
	Notify(n)
	time.Sleep(min(max, time.Second))
}

func post(c ID, n Note, title, text string) {
	content := cocoa.New("UNMutableNotificationContent")
	defer cocoa.Release(content)
	cocoa.Send(content, "setTitle:", cocoa.String(title))
	cocoa.Send(content, "setBody:", cocoa.String(text))
	if !n.Silent {
		cocoa.Send(content, "setSound:", cocoa.Send(cocoa.Class("UNNotificationSound"), "defaultSound"))
	}
	info := map[string]string{}
	if strings.HasPrefix(n.Args, ToastPrefix) {
		info["args"] = n.Args
	}
	if strings.HasPrefix(n.URL, "https://") || strings.HasPrefix(n.URL, "http://") {
		info["url"] = n.URL
	}
	if n.Path != "" {
		info["path"] = n.Path
	}
	cocoa.Send(content, "setUserInfo:", dict(info))
	if cat := category(c, n.Buttons, n.Reply); cat != "" {
		cocoa.Send(content, "setCategoryIdentifier:", cocoa.String(cat))
	}
	id := ringNoteID
	if !n.Ring {
		notes.seq++
		id = "orbit-" + time.Now().Format("150405") + "-" + itoa(notes.seq)
	}
	req := cocoa.Send(cocoa.Class("UNNotificationRequest"), "requestWithIdentifier:content:trigger:", cocoa.String(id), content, ID(0))
	cocoa.Send(c, "addNotificationRequest:withCompletionHandler:", req, ID(0))
}

// category returns (registering it first) the category whose actions are the reply box (first) and buttons; ""
// for none.
func category(c ID, buttons []NoteButton, reply *NoteReply) string {
	var keep []NoteButton
	for _, b := range buttons {
		if strings.HasPrefix(b.Args, ToastPrefix) && b.Label != "" {
			keep = append(keep, b)
		}
	}
	if reply != nil && !strings.HasPrefix(reply.Args, ToastReplyPrefix) {
		reply = nil
	}
	if len(keep) == 0 && reply == nil {
		return ""
	}
	h := sha256.New()
	if reply != nil {
		h.Write([]byte("reply\x00" + reply.Placeholder + "\x00" + reply.Label + "\x00" + reply.Args + "\x00"))
	}
	for _, b := range keep {
		h.Write([]byte(b.Label + "\x00" + b.Args + "\x00"))
	}
	id := "orbit-" + hex.EncodeToString(h.Sum(nil)[:8])
	if _, ok := notes.categories[id]; ok {
		return id
	}
	var actions []ID
	if reply != nil {
		send := CleanDisplay(reply.Label, 40)
		if send == "" {
			send = "Send"
		}
		actions = append(actions, cocoa.Send(cocoa.Class("UNTextInputNotificationAction"),
			"actionWithIdentifier:title:options:textInputButtonTitle:textInputPlaceholder:",
			cocoa.String(reply.Args), cocoa.String("Reply"), uint64(0), cocoa.String(send),
			cocoa.String(CleanDisplay(reply.Placeholder, 40))))
	}
	for _, b := range keep {
		actions = append(actions, cocoa.Send(cocoa.Class("UNNotificationAction"), "actionWithIdentifier:title:options:",
			cocoa.String(b.Args), cocoa.String(CleanDisplay(b.Label, 40)), uint64(0)))
	}
	cat := cocoa.Send(cocoa.Class("UNNotificationCategory"), "categoryWithIdentifier:actions:intentIdentifiers:options:",
		cocoa.String(id), cocoa.Array(actions...), cocoa.Array(), uint64(0))
	notes.categories[id] = cocoa.Retain(cat)
	if len(notes.categories) > 32 { // bounded: categories differ only by call/phone buttons and the reply's item
		for k, v := range notes.categories {
			if k != id {
				cocoa.Release(v)
				delete(notes.categories, k)
				break
			}
		}
	}
	var all []ID
	for _, v := range notes.categories {
		all = append(all, v)
	}
	cocoa.Send(c, "setNotificationCategories:", cocoa.Send(cocoa.Class("NSSet"), "setWithArray:", cocoa.Array(all...)))
	return id
}

func noteDelegateClass() ID {
	return cocoa.Define("OrbitNoteDelegate", "NSObject", []string{"UNUserNotificationCenterDelegate"},
		// Also show notifications while Orbit is the active app (its window is in front).
		cocoa.Method{Sel: "userNotificationCenter:willPresentNotification:withCompletionHandler:", Fn: func(self ID, _ cocoa.SEL, c, n, handler ID) {
			cocoa.CallBlock(handler, 2|8|16) // sound, list, banner
		}},
		cocoa.Method{Sel: "userNotificationCenter:didReceiveNotificationResponse:withCompletionHandler:", Fn: func(self ID, _ cocoa.SEL, c, resp, handler ID) {
			defer cocoa.CallBlock(handler)
			defer cocoa.Recover("notification click")
			action := cocoa.GoString(cocoa.Send(resp, "actionIdentifier"))
			info := cocoa.Send(cocoa.Send(cocoa.Send(cocoa.Send(resp, "notification"), "request"), "content"), "userInfo")
			get := func(k string) string { return cocoa.GoString(cocoa.Send(info, "objectForKey:", cocoa.String(k))) }
			switch {
			case strings.HasPrefix(action, ToastReplyPrefix):
				// only a text-input response carries typed text; the receiver validates the arguments, like OnToast
				if cocoa.Get[bool](resp, "isKindOfClass:", cocoa.Class("UNTextInputNotificationResponse")) {
					if f := OnToastReply; f != nil {
						go f(action, cocoa.GoString(cocoa.Send(resp, "userText")))
					}
				}
			case strings.HasPrefix(action, ToastPrefix):
				toast(action)
			case action != "com.apple.UNNotificationDefaultActionIdentifier":
				// dismissed
			case get("args") != "":
				toast(get("args"))
			case get("url") != "":
				go OpenBrowser(get("url"))
			case get("path") != "":
				go OpenPath(get("path"))
			}
		}},
	)
}

func toast(args string) {
	if args == ringStopArgs { // the ring notification's Stop (Windows: toastClicked)
		stopRing()
		return
	}
	if f := OnToast; f != nil {
		go f(args)
	}
}

func dict(m map[string]string) ID {
	var keys, vals []ID
	for k, v := range m {
		keys = append(keys, cocoa.String(k))
		vals = append(vals, cocoa.String(v))
	}
	if len(keys) == 0 {
		return cocoa.Send(cocoa.Class("NSDictionary"), "dictionary")
	}
	return cocoa.Send(cocoa.Class("NSDictionary"), "dictionaryWithObjects:forKeys:", cocoa.Array(vals...), cocoa.Array(keys...))
}

// osascriptNote: development builds outside Orbit.app. Values go in as arguments, never into the script text.
func osascriptNote(title, text string, silent bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := exec.CommandContext(ctx, "/usr/bin/osascript", osascriptNoteArgs(title, text, silent)...).Run(); err != nil {
		log.Printf("notify: osascript: %v", err)
	}
}

// osascriptNoteArgs ends osascript's options with "--": a title or text starting with "-" (a paired device's
// name, a remote notification) would otherwise be read as another -e line of script.
func osascriptNoteArgs(title, text string, silent bool) []string {
	script := []string{"-e", "on run argv", "-e", "display notification (item 2 of argv) with title (item 1 of argv)", "-e", "end run"}
	if !silent {
		script[3] += ` sound name "default"`
	}
	return append(script, "--", title, text)
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
