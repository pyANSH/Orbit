// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package platform

// Desktop notifications on Linux through org.freedesktop.Notifications (GNOME Shell, KDE Plasma, notify-osd, dunst,
// mako, …). Buttons become notification actions when the server supports them ("actions" capability); a click on
// the body (the "default" action) opens the note's URL or path or calls OnToast. Ring, incoming-call and security
// notes are critical (urgency 2): they show even while the desktop's Do Not Disturb is on, like the Windows
// toasts. The notification server sends ActionInvoked to the connection that created the notification, so Orbit
// uses one private session-bus connection for both.

import (
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	notifyDest  = "org.freedesktop.Notifications"
	notifyPath  = dbus.ObjectPath("/org/freedesktop/Notifications")
	notifyIface = "org.freedesktop.Notifications"
)

var notes struct {
	sync.Mutex
	conn    *dbus.Conn
	icon    string            // app_icon: a file path or icon name
	caps    map[string]bool   // server capabilities (actions, body-markup, persistence, …)
	byID    map[uint32]Note   // shown notes with something to do on a click
	onClose map[uint32]func() // called once when that note is closed (share banner)
	ringID  uint32
}

// SetupNotifications remembers the icon: the installed theme icon "orbit" when the package put one there, else
// iconPNG written to DataDir.
func SetupNotifications(iconPNG []byte) {
	icon := "orbit"
	if !isFile("/usr/share/icons/hicolor/256x256/apps/orbit.png") && len(iconPNG) > 0 {
		p := filepath.Join(DataDir(), "orbit.png")
		if err := os.WriteFile(p, iconPNG, 0o600); err == nil {
			icon = p
		}
	}
	notes.Lock()
	notes.icon = icon
	notes.Unlock()
}

// notifyConn is the private connection (created on first use, with the signal watcher). Callers hold notes.
func notifyConnLocked() (*dbus.Conn, error) {
	if notes.conn != nil && notes.conn.Connected() {
		return notes.conn, nil
	}
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return nil, err
	}
	notes.conn = conn
	notes.byID, notes.onClose = map[uint32]Note{}, map[uint32]func(){}
	var caps []string
	if dbusCall(conn, notifyDest, notifyPath, notifyIface+".GetCapabilities", []any{&caps}) == nil {
		notes.caps = map[string]bool{}
		for _, c := range caps {
			notes.caps[c] = true
		}
	}
	if err := conn.AddMatchSignal(dbus.WithMatchObjectPath(notifyPath), dbus.WithMatchInterface(notifyIface)); err != nil {
		log.Printf("notifications: %v", err)
	}
	ch := make(chan *dbus.Signal, 32)
	conn.Signal(ch)
	go watchNotes(ch)
	return conn, nil
}

// watchNotes routes ActionInvoked and NotificationClosed.
func watchNotes(ch chan *dbus.Signal) {
	for sig := range ch {
		if len(sig.Body) < 2 {
			continue
		}
		id, _ := sig.Body[0].(uint32)
		switch sig.Name {
		case notifyIface + ".ActionInvoked":
			key, _ := sig.Body[1].(string)
			notes.Lock()
			n, ok := notes.byID[id]
			notes.Unlock()
			if ok {
				noteAction(n, key)
			}
		case notifyIface + ".NotificationClosed":
			notes.Lock()
			f := notes.onClose[id]
			delete(notes.byID, id)
			delete(notes.onClose, id)
			if notes.ringID == id {
				notes.ringID = 0
			}
			notes.Unlock()
			if f != nil {
				go f()
			}
		}
	}
}

// noteAction runs a click: a button's "orbit:…" args, or the body's URL / path / args.
func noteAction(n Note, key string) {
	if bannerAction(key) { // the share banner's and the consent prompt's buttons (window_linux.go)
		return
	}
	switch {
	case strings.HasPrefix(key, ToastPrefix):
		toast(key)
	case key != "default":
	case n.Args != "":
		toast(n.Args)
	case strings.HasPrefix(n.URL, "https://") || strings.HasPrefix(n.URL, "http://"):
		go OpenBrowser(n.URL)
	case n.Path != "":
		go OpenPath(n.Path)
	}
}

func toast(args string) {
	if args == ringStopArgs { // the ring notification's Stop (Windows: toastClicked)
		go stopRing()
		return
	}
	if f := OnToast; f != nil {
		go f(args)
	}
}

// Notify shows a notification; never blocks, never fails loudly.
func Notify(n Note) { go notify(n, 0, nil) }

// NotifyAndWait shows the notification and returns once the server has it (or after max).
func NotifyAndWait(n Note, max time.Duration) {
	done := make(chan struct{})
	go func() { notify(n, 0, nil); close(done) }()
	select {
	case <-done:
	case <-time.After(max):
	}
}

// notify sends n (replacing notification replaces when not 0) and returns its id (0 = not shown). onClose, when set,
// runs once when the notification is closed by the user or the server.
func notify(n Note, replaces uint32, onClose func()) uint32 {
	title := CleanDisplay(n.Title, 120)
	if d := CleanDisplay(n.Device, 60); d != "" {
		title = d + ": " + title // PROTOCOL 19.6: a remote device can't look like this computer
	}
	text := CleanDisplay(n.Text, 600)
	if testing.Testing() {
		log.Printf("notify (%d chars)", len(title)+len(text))
		return 0
	}
	notes.Lock()
	defer notes.Unlock()
	conn, err := notifyConnLocked()
	if err != nil {
		log.Printf("notifications: %v", err)
		return 0
	}
	if notes.caps["body-markup"] {
		text = markupEscape(text)
	}
	var actions []string
	if notes.caps["actions"] {
		if n.Args != "" || n.URL != "" || n.Path != "" {
			actions = append(actions, "default", "Open")
		}
		for _, b := range n.Buttons {
			if b.Args != "" {
				actions = append(actions, b.Args, CleanDisplay(b.Label, 24))
			}
		}
	}
	urgency := byte(1)
	if n.Security || n.Ring || n.Long {
		urgency = 2
	}
	hints := map[string]dbus.Variant{
		"urgency":       dbus.MakeVariant(urgency),
		"desktop-entry": dbus.MakeVariant("orbit"),
	}
	if n.Silent {
		hints["suppress-sound"] = dbus.MakeVariant(true)
	}
	if n.Ring || onClose != nil {
		hints["resident"] = dbus.MakeVariant(true)
	}
	timeout := int32(-1)
	switch {
	case n.Ring || onClose != nil:
		timeout = 0 // until dismissed
	case n.Long:
		timeout = 25000
	}
	icon := notes.icon
	if icon == "" {
		icon = "orbit"
	}
	var id uint32
	if err := dbusCall(conn, notifyDest, notifyPath, notifyIface+".Notify", []any{&id},
		"Orbithread", replaces, icon, title, text, actions, hints, timeout); err != nil {
		log.Printf("notifications: %v", err)
		return 0
	}
	if len(actions) > 0 {
		notes.byID[id] = n
	}
	if onClose != nil {
		notes.onClose[id] = onClose
	}
	if n.Ring {
		notes.ringID = id
	}
	return id
}

// closeNote closes a notification Orbit showed (its onClose doesn't run).
func closeNote(id uint32) {
	if id == 0 {
		return
	}
	notes.Lock()
	conn := notes.conn
	delete(notes.byID, id)
	delete(notes.onClose, id)
	notes.Unlock()
	if conn != nil {
		dbusCall(conn, notifyDest, notifyPath, notifyIface+".CloseNotification", nil, id)
	}
}

// closeRingNote closes the ring notification when the ringing stops by itself.
func closeRingNote() {
	notes.Lock()
	id := notes.ringID
	notes.ringID = 0
	notes.Unlock()
	go closeNote(id)
}

// notifyActions reports whether the notification server shows buttons.
func notifyActions() bool {
	notes.Lock()
	defer notes.Unlock()
	if _, err := notifyConnLocked(); err != nil {
		return false
	}
	return notes.caps["actions"]
}

// markupEscape escapes text for servers that read the body as markup.
func markupEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}
