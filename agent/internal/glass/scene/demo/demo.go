// SPDX-License-Identifier: GPL-3.0-or-later

// Package demo has the content of the approved mockups, to look at and measure the glass shell without anyone's
// own windows and notifications in it.
package demo

import (
	"fmt"
	"math"
	"time"

	"orbit/internal/glass/core"
)

// State is what the mockups show, at now. The apps have no pictures: scene draws their tiles by these IDs.
func State(now time.Time) core.State {
	ago := func(m int) time.Time { return now.Add(-time.Duration(m) * time.Minute) }
	return core.State{
		Now: now,
		Apps: []core.App{
			{ID: "files", Name: "Files", Pinned: true},
			{ID: "web", Name: "Browser", Pinned: true, Running: true, Windows: 1},
			{ID: "term", Name: "Terminal", Pinned: true, Running: true, Windows: 1},
			{ID: "code", Name: "Code", Pinned: true, Running: true, Active: true, Badge: 1, Windows: 2},
			{ID: "music", Name: "Music", Pinned: true, Running: true, Windows: 1, Flash: true},
			{ID: "chat", Name: "Chat", Pinned: true, Badge: 3},
			{ID: "mail", Name: "Mail", Pinned: true},
			{ID: "notes", Name: "Notes", Pinned: true},
			// In the launcher only.
			{ID: "photos", Name: "Photos"},
			{ID: "cal", Name: "Calendar"},
			{ID: "set", Name: "Settings"},
			{ID: "orbit", Name: "Orbithread"},
		},
		Windows: []core.Window{
			{HWND: 1, App: "code", Title: "deck.go — orbit-public"},
			{HWND: 2, App: "web", Title: "Orbithread — Docs"},
			{HWND: 3, App: "term", Title: "build.sh"},
			{HWND: 4, App: "music", Title: "Slow Tide"},
			{HWND: 5, App: "code", Title: "notes"},
		},
		Active: 1,
		Media: &core.Media{Title: "Slow Tide", Artist: "Lumen", Device: "Phone", DeviceID: "phone", Playing: true,
			PosMs: 100800, DurMs: 240000, At: now},
		Devices: []core.Device{
			{ID: "phone", Name: "Phone", Kind: "phone", Line: "nearby", Online: true, Battery: 86},
			{ID: "mac", Name: "MacBook", Kind: "laptop", Line: "Online", Online: true, Battery: -1},
		},
		Notices: []core.Notice{
			{ID: "ask", Source: "orbit", App: "orbit", Title: "Claude Code · orbit-public", Text: "Needs your pick: which shell design to build?", At: now,
				Buttons: []core.Button{{ID: "answer", Label: "Answer", Primary: true}, {ID: "later", Label: "Later"}}},
			{ID: "deploy", Source: "windows", App: "chat", Title: "Priya", Text: "Deploy is green. Shipping 5.1.7 after lunch.", At: ago(2)},
			{ID: "review", Source: "windows", App: "cal", Title: "Calendar", Text: "Design review starts in 10 minutes", At: ago(8)},
		},
		Switches: []core.Switch{
			{ID: "wifi", Label: "Wi-Fi", Line: "Home 5G", Icon: "wifi", On: true, Page: core.PageWifi},
			{ID: "bluetooth", Label: "Bluetooth", Line: "Buds, Mouse", Icon: "bt", On: true, Page: core.PageBluetooth},
			{ID: "focus", Label: "Focus", Line: "Off", Icon: "moon"},
			{ID: "coding", Label: "Coding mode", Line: "Off", Icon: "code"},
			{ID: "airplane", Label: "Airplane mode", Line: "Off", Icon: "plane"},
			{ID: "night", Label: "Night light", Line: "On", Icon: "night", On: true},
			{ID: "energy", Label: "Energy saver", Line: "Opens Windows settings", Icon: "energy", Opens: true},
			{ID: "hotspot", Label: "Hotspot", Line: "Opens Windows settings", Icon: "hotspot", Opens: true},
			{ID: "project", Label: "Project", Line: "Opens Windows' own list", Icon: "project", Opens: true},
			{ID: "cast", Label: "Cast", Line: "Opens Windows' own list", Icon: "cast", Opens: true},
			{ID: "accessibility", Label: "Accessibility", Line: "Opens Windows settings", Icon: "accessibility", Opens: true},
			{ID: "shot", Label: "Screenshot", Line: "Pick an area", Icon: "shot"},
			{ID: "mic", Label: "Mute microphone", Line: "Microphone on", Icon: "mic"},
			{ID: "lock", Label: "Lock", Line: "Lock this PC", Icon: "lock"},
		},
		Bright:  core.Level{Value: 0.7, OK: true},
		Volume:  core.Level{Value: 0.45, OK: true},
		Net:     core.Net{Kind: "wifi", Name: "Home 5G", Bars: 4},
		Battery: &core.Battery{Percent: 86},
		Cards: []core.Card{
			{ID: "agent", Icon: "code", Title: "Claude Code", Text: "working", Live: true},
			{ID: "phone", Icon: "phone", Title: "Phone 86%"},
			{ID: "dictate", Icon: "mic", Title: "Dictate"},
		},
		Recent: []core.Recent{
			{ID: "design", Icon: "note", Title: "shell-design.md", Line: "Notes · 5 min ago"},
			{ID: "shot", Icon: "image", Title: "island-glass.png", Line: "Pictures · 1 h ago"},
			{ID: "deck", Icon: "code", Title: "deck.go", Line: "orbit-public · 2 h ago"},
		},
		Wifi: core.WifiList{OK: true, Nets: []core.WifiNet{
			{ID: "net1", Name: "Home 5G", Bars: 4, Secured: true, Known: true, Connected: true},
			{ID: "net2", Name: "Home", Bars: 3, Secured: true, Known: true},
			{ID: "net3", Name: "Library", Bars: 3},
			{ID: "net4", Name: "Upstairs", Bars: 2, Secured: true},
			{ID: "net5", Name: "Printer setup", Bars: 1, Secured: true},
		}},
		Bluetooth: []core.BTDevice{
			{ID: "bt1", Name: "Buds", Kind: "headphones", Connected: true, Battery: 72},
			{ID: "bt2", Name: "Mouse", Kind: "mouse", Connected: true, Battery: -1},
			{ID: "bt3", Name: "Keyboard", Kind: "keyboard", Battery: -1},
		},
		Outputs: []core.Output{
			{ID: "out1", Name: "Speakers", Icon: "speaker", Default: true},
			{ID: "out2", Name: "Buds", Icon: "headphones"},
			{ID: "out3", Name: "Monitor", Icon: "pc"},
		},
		BluetoothTold: core.Told{OK: true}, OutputsTold: core.Told{OK: true},
		Tray: []core.TrayItem{
			{ID: "tray1", Name: "File sync", CanMenu: true},
			{ID: "tray2", Name: "Game launcher", CanMenu: true},
			{ID: "tray3", Name: "Private network", CanMenu: true},
			{ID: "tray4", Name: "Voice chat"},
			{ID: "tray5", Name: "Updates", CanMenu: true},
			{ID: "tray6", Name: "Graphics", CanMenu: true},
			{ID: "tray7", Name: "Backup"},
		},
	}
}

// Heavy is what a PC in use has instead: 26 notifications of every length, 12 windows, 12 pinned apps with pictures. The speed is
// measured with it, since what a panel costs grows with its lists.
func Heavy(now time.Time) core.State {
	st := State(now)
	for i := range st.Apps {
		st.Apps[i].Pinned, st.Apps[i].Icon = true, picture(i, 64)
		st.Apps[i].Running = i%2 == 0
	}
	for i := len(st.Windows); i < 12; i++ {
		st.Windows = append(st.Windows, core.Window{HWND: uintptr(i + 1), App: st.Apps[i].ID, Title: fmt.Sprintf("%s: a document with a long name, number %d", st.Apps[i].Name, i), Minimized: i%4 == 3})
	}
	says := []string{"Done.", "The build is green and the package is on its way to everybody who asked for it.",
		"Can you look at this before the review? It is the part about the taskbar: what happens when Explorer starts again while the shell is hidden, and who puts it back then."}
	for i := len(st.Notices); i < 26; i++ {
		n := core.Notice{ID: fmt.Sprint("heavy", i), Source: "windows", App: st.Apps[i%len(st.Apps)].ID, Title: fmt.Sprintf("%s, message %d", st.Apps[i%len(st.Apps)].Name, i),
			Text: says[i%len(says)], At: now.Add(-time.Duration(i*i) * time.Minute)}
		if i%5 == 0 {
			n.Buttons = []core.Button{{ID: "a", Label: "Reply", Primary: true}, {ID: "b", Label: "Later"}}
		}
		st.Notices = append(st.Notices, n)
	}
	st.Media.Art = picture(40, 300)
	return st
}

// picture is a round spot of light on a colour, another for each i.
func picture(i, size int) *core.Image {
	img := &core.Image{Key: fmt.Sprintf("demo-%d-%d", i, size), W: size, H: size, Pix: make([]byte, 4*size*size)}
	for p := range size * size {
		x, y := float64(p%size)/float64(size)-0.35, float64(p/size)/float64(size)-0.3
		light := math.Max(0, 1-2*math.Hypot(x, y))
		for c := range 3 {
			base := 60 + 50*math.Sin(float64(i)+2*float64(c))
			img.Pix[4*p+c] = byte(base + light*(255-base))
		}
		img.Pix[4*p+3] = 255
	}
	return img
}
