// SPDX-License-Identifier: GPL-3.0-or-later

package sys

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"orbit/internal/glass/core"
)

// The words and icons for what Windows says, and how it joins what the host already has.

// radio is a kind of radio in this PC.
type radio struct {
	present, on bool
	blocked     bool // off by a hardware switch or a policy: only that can turn it on
	unread      bool // Windows didn't say: it may be there or not
}

// hotspot is Windows sharing its connection. ok false: it can't be switched from here.
type hotspot struct{ ok, on bool }

// facts is all that was read of Windows. Slices are replaced, never changed.
type facts struct {
	apps     []core.App
	windows  []core.Window
	active   uintptr
	notices  []core.Notice
	noticeOK string // allowed denied unknown
	wifi, bt radio
	btNames  []string // connected devices
	airplane bool
	focus    bool
	focusOK  bool
	volume   core.Level
	mic      bool // muted
	micOK    bool
	bright   core.Level
	net      core.Net
	battery  *core.Battery
	recent   []recentFile
	busy     map[string]bool // switches being changed

	saver     bool
	saverPage string
	hotspot   hotspot

	// The pages' lists.
	wifiSeen wifiSeen
	wifiPage core.WifiList
	nets     map[string]wnet // what is behind the page's networks
	joining  string          // the network being connected or left
	devices  []core.BTDevice
	outputs  []core.Output
	// What Windows said about those two.
	devicesTold, outputsTold core.Told
	tray                     []trayIcon
	trayWhy                  string
}

type recentFile struct {
	link, target string
	folder       bool
	at           time.Time
}

func onOff(on bool) string {
	if on {
		return "On"
	}
	return "Off"
}

const inSettings = "Opens Windows settings"

// switches are the tiles this package answers for, in the shell's order. Coding mode is the host's.
func switches(f *facts) []core.Switch {
	// lay words a radio's tile; one that Windows says nothing about opens Windows' own page.
	lay := func(w core.Switch, r radio, on, none string) core.Switch {
		w.On = r.present && r.on
		switch {
		case r.unread:
			w.Line, w.On, w.Opens = inSettings, false, true
		case !r.present:
			w.Line, w.Missing = none, true
		case r.blocked:
			w.Line, w.Missing = "Switched off on the device", true
		case !r.on:
			w.Line = "Off"
		default:
			w.Line = on
		}
		if !w.Missing {
			w.Page = w.ID
		}
		return w
	}
	on := "On"
	if f.net.Kind == "wifi" {
		if on = f.net.Name; on == "" { // Windows tells the name only to apps that may use the location
			on = "Connected"
		}
	}
	wifi := lay(core.Switch{ID: "wifi", Label: "Wi-Fi", Icon: "wifi"}, f.wifi, on, errNoWifi.Error())
	on = "On"
	if len(f.btNames) > 0 {
		on = strings.Join(f.btNames[:min(len(f.btNames), 2)], ", ")
	}
	bt := lay(core.Switch{ID: "bluetooth", Label: "Bluetooth", Icon: "bt"}, f.bt, on, "No Bluetooth in this PC")
	focus := core.Switch{ID: "focus", Label: "Focus", Icon: "moon", On: f.focus, Line: onOff(f.focus)}
	if !f.focusOK {
		focus.Line, focus.Missing = "This Windows can't switch it from here", true
	}
	plane := core.Switch{ID: "airplane", Label: "Airplane mode", Icon: "plane", On: f.airplane, Line: inSettings, Opens: true}
	if !f.wifi.present && !f.bt.present && !f.wifi.unread && !f.bt.unread {
		plane.Line, plane.Missing = "No radios in this PC", true
	}
	energy := core.Switch{ID: "energy", Label: "Energy saver", Icon: "energy", On: f.saver, Line: inSettings, Opens: true}
	if f.saverPage == "" {
		energy.On, energy.Line, energy.Missing = false, "Only for a PC with a battery", true
	}
	share := core.Switch{ID: "hotspot", Label: "Mobile hotspot", Icon: "hotspot", On: f.hotspot.on, Line: onOff(f.hotspot.on)}
	if !f.hotspot.ok {
		share.On, share.Line, share.Opens = false, inSettings, true
	}
	mic := core.Switch{ID: "mic", Label: "Mute microphone", Icon: "mic", On: f.mic, Line: "Microphone on"}
	switch {
	case !f.micOK:
		mic.Line, mic.Missing = "No microphone", true
	case f.mic:
		mic.Line = "Muted"
	}
	out := []core.Switch{wifi, bt, focus, plane,
		{ID: "night", Label: "Night light", Icon: "night", Line: inSettings, Opens: true},
		energy, share,
		{ID: "project", Label: "Project", Icon: "project", Line: "Opens Windows' own menu", Opens: true},
		{ID: "cast", Label: "Cast", Icon: "cast", Line: "Opens Windows' own list", Opens: true},
		{ID: "accessibility", Label: "Accessibility", Icon: "accessibility", Line: inSettings, Opens: true},
		{ID: "shot", Label: "Screenshot", Icon: "shot", Line: "Pick an area"},
		mic,
		{ID: "lock", Label: "Lock", Icon: "lock", Line: "Lock this PC"}}
	for i := range out {
		out[i].Busy = f.busy[out[i].ID]
	}
	return out
}

var switchOrder = map[string]int{"wifi": 1, "bluetooth": 2, "focus": 3, "coding": 4, "airplane": 5, "night": 6,
	"energy": 7, "hotspot": 8, "project": 9, "cast": 10, "accessibility": 11, "shot": 12, "mic": 13, "lock": 14}

// btDevices puts the connected devices first, then goes by name.
func btDevices(in []core.BTDevice) []core.BTDevice {
	out := append([]core.BTDevice(nil), in...)
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Connected != out[j].Connected {
			return out[i].Connected
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out
}

// outputList gives the sound devices their icons, by what they are called.
func outputList(in []core.Output) []core.Output {
	out := append([]core.Output(nil), in...)
	for i := range out {
		name := strings.ToLower(out[i].Name)
		has := func(words ...string) bool {
			for _, w := range words {
				if strings.Contains(name, w) {
					return true
				}
			}
			return false
		}
		switch {
		case has("headphone", "headset", "earphone", "buds", "airpods"):
			out[i].Icon = "headphones"
		case has("hdmi", "display", "monitor", "nvidia high"):
			out[i].Icon = "pc"
		default:
			out[i].Icon = "speaker"
		}
	}
	return out
}

// mergeSwitches adds ours to what is there, in the shell's order; one that is there already stays.
func mergeSwitches(have, ours []core.Switch) []core.Switch {
	out := append(make([]core.Switch, 0, len(have)+len(ours)), have...)
	for _, o := range ours {
		dup := false
		for _, h := range have {
			dup = dup || h.ID == o.ID
		}
		if !dup {
			out = append(out, o)
		}
	}
	rank := func(id string) int {
		if n := switchOrder[id]; n > 0 {
			return n
		}
		return 100
	}
	sort.SliceStable(out, func(i, j int) bool { return rank(out[i].ID) < rank(out[j].ID) })
	return out
}

// mergeNotices adds ours to what is there, newest first.
func mergeNotices(have, ours []core.Notice) []core.Notice {
	if len(have)+len(ours) == 0 {
		return nil
	}
	out := append(append(make([]core.Notice, 0, len(have)+len(ours)), have...), ours...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].At.After(out[j].At) })
	return out
}

// note is one toast in Windows' notification centre.
type note struct {
	id      uint32
	app     string // AppUserModelID
	appName string
	texts   []string
	at      time.Time
}

const (
	maxNotices = 50
	maxTitle   = 200
	maxText    = 1000
)

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// notices makes Windows' toasts into the shell's, newest first. Those of skip are left out: Orbithread's own come
// from the host, with their buttons.
func notices(in []note, skip string, app func(id string) (string, *core.Image)) []core.Notice {
	sort.SliceStable(in, func(i, j int) bool { return in[i].at.After(in[j].at) })
	var out []core.Notice
	for _, n := range in {
		if n.app != "" && strings.EqualFold(n.app, skip) {
			continue
		}
		x := core.Notice{ID: noticeID(n.id), Source: "windows", App: n.appName, At: n.at}
		if n.app != "" {
			name, icon := app(n.app)
			x.Icon = icon
			if x.App == "" {
				x.App = name
			}
		}
		if len(n.texts) > 0 {
			x.Title = clip(n.texts[0], maxTitle)
			x.Text = clip(strings.Join(n.texts[1:], "\n"), maxText)
		}
		if x.Title == "" {
			x.Title = x.App
		}
		if out = append(out, x); len(out) == maxNotices {
			break
		}
	}
	return out
}

const noticePrefix = "win:"

func noticeID(id uint32) string { return fmt.Sprintf("%s%d", noticePrefix, id) }

const (
	recentPrefix = "recent:"
	maxRecent    = 8
)

// recentLines words the recent files as of now.
func recentLines(in []recentFile, now time.Time) []core.Recent {
	var out []core.Recent
	for _, r := range in {
		line := ago(now.Sub(r.at))
		if p := parent(r.target); p != "" {
			line = p + " · " + line
		}
		out = append(out, core.Recent{ID: recentPrefix + r.link, Icon: fileIcon(r), Title: base(r.target), Line: line})
	}
	return out
}

func ago(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return fmt.Sprintf("%d min ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%d h ago", int(d.Hours()))
	case d < 48*time.Hour:
		return "yesterday"
	}
	return fmt.Sprintf("%d days ago", int(d.Hours()/24))
}

func fileIcon(r recentFile) string {
	if r.folder {
		return "folder"
	}
	switch ext(r.target) {
	case "png", "jpg", "jpeg", "gif", "webp", "bmp", "svg", "heic", "avif", "tif", "tiff", "ico", "psd", "fig":
		return "image"
	case "mp3", "flac", "wav", "m4a", "ogg", "opus", "aac", "wma":
		return "music"
	case "mp4", "mkv", "mov", "avi", "webm", "wmv", "m4v":
		return "play"
	case "go", "js", "ts", "tsx", "jsx", "py", "rs", "c", "h", "cpp", "cs", "java", "kt", "swift", "rb", "php", "lua",
		"html", "css", "svelte", "vue", "json", "yml", "yaml", "toml", "xml", "sql", "gradle", "sln", "csproj":
		return "code"
	case "ps1", "sh", "bat", "cmd":
		return "terminal"
	case "eml", "msg":
		return "mail"
	}
	return "note"
}

// bars is a signal of 0 to 100 as 1 to 4 bars.
func bars(signal int) int { return min(max((signal+24)/25, 1), 4) }

// panelLevel is where cur stands between the panel's lowest and highest step.
func panelLevel(steps []byte, cur byte) float64 {
	lo, hi := steps[0], steps[len(steps)-1]
	if hi <= lo {
		return 1
	}
	return min(max((float64(cur)-float64(lo))/float64(hi-lo), 0), 1)
}

// panelStep is the panel's step nearest to level.
func panelStep(steps []byte, level float64) byte {
	want := float64(steps[0]) + level*(float64(steps[len(steps)-1])-float64(steps[0]))
	best := steps[0]
	for _, s := range steps {
		if math.Abs(float64(s)-want) < math.Abs(float64(best)-want) {
			best = s
		}
	}
	return best
}
