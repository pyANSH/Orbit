// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"orbit/assets"
	"orbit/internal/config"
	"orbit/internal/logx"
	"orbit/internal/model"
	"orbit/internal/platform"
	"orbit/internal/registry"
	"orbit/internal/server"
	"orbit/internal/tray"
)

// runGUI is the normal Windows and macOS start: install/update offer, single instance, server, tray / menu bar (blocks).
func runGUI(f flags) int {
	if f.keepalive { // the keep-running job: quiet, and never against the person's Quit (platform/keepalive.go)
		if platform.QuitSinceBoot() {
			return 0
		}
		f.background = true
	}
	if !f.portable && !f.demo && !f.keepalive { // the keep-running job never offers to install or move Orbit
		flow := installFlow
		switch runtime.GOOS {
		case "darwin":
			flow = installFlowMac // gui_darwin.go: "Move to Applications"
		case "linux":
			flow = installFlowLinux // gui_linux.go: the package installs Orbit; nothing to offer
		}
		if done, code := flow(f); done {
			return code
		}
	}
	if !f.demo {
		release, running := platform.SingleInstance()
		if running {
			if !f.keepalive {
				showRunning(f)
			}
			return 0
		}
		defer release()
		if !f.dryRun {
			server.RecoverGlass() // first of all: the last one may have been killed with the Windows taskbar hidden (docs/SHELL.md)
		}
		platform.ClearQuit() // running again: a Quit before this is over
		go func() {
			if err := platform.RefreshKeepAlive(); err != nil {
				log.Printf("keep running: %v", err)
			}
		}()
		platform.SetProcessAppID()    // before any window: window, Start entry, pins, Jump List and toasts are one app
		platform.RemoveReplacedExes() // old versions an update renamed aside while an "Orbit mcp" still ran them
	}

	cfg, created, path, err := loadConfig(f)
	if err != nil {
		platform.Alert("Orbithread", "Orbithread couldn't read its settings:\n\n"+err.Error())
		return 1
	}
	logs := logx.Init(platform.DataDir(), false)
	defer logs.Close()
	crashLog() // gui_darwin.go: a panic lands in <DataDir>/crash.log (a Finder-started app's stderr goes nowhere)
	if !f.demo {
		platform.SetupNotifications(assets.IconPNG)
	}
	port := portOf(f, cfg.Port())
	var srv *server.Server
	// Every opening gets a fresh one-time launch token in the URL fragment (PROTOCOL 19.4).
	open := func() { platform.OpenWindow(srv.LaunchURL()) }
	flyout := func() { // the notification centre in a compact window above the tray (tray click, hotkey)
		platform.OpenFlyout(func() string { srv.WantNotifications(); return srv.LaunchURL() })
	}
	// The quick launcher (PROTOCOL 23.4): its hotkey and the tray's "Quick search" toggle the launcher window; where
	// there is none (no WebView2), the Orbit window comes up with its Ctrl+K palette open instead.
	launcher := func() {
		if !platform.OpenLauncher(func() string { return srv.LauncherURL() }) {
			srv.Show(server.IntentPalette)
		}
	}
	var shell *shellGlue
	var shellOpt server.Shell
	if !f.demo {
		shell = newShellGlue(filepath.Join(platform.DataDir(), "shell.json"), flyout, func() {
			// during a meeting it asks Claude what to say instead (PROTOCOL 49.8); it may open voice (49.20)
			if !srv.LauncherHotkey() && !srv.LauncherVoice() {
				launcher()
			}
		})
		shell.onLauncherKey = tray.SetSearchKey // the hotkey next to "Quick search" in the menu
		// the meeting shortcuts (PROTOCOL 49.10)
		shell.onAction = map[string]func(){
			platform.HotkeyMeeting: func() { srv.MeetingHotkey() },
			platform.HotkeyRecord:  func() { srv.RecordHotkey() },
		}
		for _, a := range platform.ClaudeHotkeys { // Ask Claude's (PROTOCOL 49.16)
			shell.onAction[a] = func() { srv.ClaudeHotkey(a) }
		}
		shellOpt = shell
	}

	reg := newRegistry(f, cfg, path, port)
	srv = newServer(f, cfg, reg, port, open, tray.Quit, func(n int) {
		viewers.Store(int32(n))
		setTooltip(reg)
	}, func() { traySceneList(srv) }, func(n int) {
		tray.SetNotifications(n)
		platform.SetTaskbarBadge(n)
	}, func() bool { return showCalls(srv) }, shellOpt)
	srv.OnOrbitOff(tray.SetOff)            // "Turn Orbit off" / "Turn Orbit on" in the tray (PROTOCOL 48.2)
	srv.OnCodingTray(tray.SetCoding)       // "Coding mode" in the tray while the feature is on (PROTOCOL 53)
	srv.OnSaverTray(tray.SetSaver)         // "Orbit power saver"'s check in the tray (PROTOCOL 18)
	platform.OnToast = srv.ToastAction     // call toast buttons (Answer/Decline) and "open Orbit" clicks
	platform.SavedDir = srv.SavedDir       // … and a saved file's "Open", in the folder the user chose
	platform.OnToastReply = srv.ToastReply // a phone notification's reply typed into its toast (PROTOCOL 47)
	sendServer.Store(srv)                  // "send" on the named pipe, "Send to" entries (send.go, sendto.go)
	sendToEntries = newSendToEntries(f)
	platform.OnTaskbarMedia = taskbarButton(srv)
	if runtime.GOOS == "windows" {
		platform.OnTrayRing = tray.SetRing // the battery ring in the taskbar (docs/SYNC.md 2e)
	}
	platform.OnJumpTask = func(task string) { // macOS Dock menu (Windows: --task through the pipe)
		if validTask(task) {
			runTask(srv, task)
		}
	}
	if err := srv.Start(":" + strconv.Itoa(port)); err != nil {
		log.Printf("can't listen on port %d: %v", port, err)
		platform.Alert("Orbithread", fmt.Sprintf("Port %d is already in use, so Orbithread can't start.\n\n"+
			"Close the program using it (or another copy of Orbithread) and try again.", port))
		return 1
	}
	reg.Start()
	stopIsland := srv.StartMediaIsland() // the media island (docs/SYNC.md 2): native pill, off via island.media
	stopGlass := srv.StartGlass()        // the Windows glass shell (docs/SHELL.md): off until chosen, never in the demo or a dry run
	log.Printf("Orbithread %s serving on 127.0.0.1:%d and this PC's Tailscale addresses (%s%s)", version, port, path, modeNote(f))
	if !f.demo {
		if stopPipe, err := servePipe(open, tray.Quit, func(task string) { runTask(srv, task) }); err == nil {
			defer stopPipe()
		}
		if exe, err := os.Executable(); err == nil && samePath(exe, platform.InstalledExe()) {
			go platform.FixShortcuts(platform.InstalledExe()) // installs from before the AppUserModelID
		}
		shell.start()
	}

	var once sync.Once
	stop := func() {
		once.Do(func() {
			stopGlass() // first: the Windows taskbar is back whatever the rest does
			stopIsland()
			platform.CloseWindow()
			shutdown(srv, reg)
		})
	}
	done := make(chan struct{})
	tray.Run(tray.Handler{
		Icon:     assets.IconICO,
		IconPNG:  assets.IconPNG,
		MenuIcon: assets.MenuBarPNG,
		Tooltip:  "Orbithread",
		OnOpenURL: func(u string) { // macOS: a tel: link opened with Orbit (Windows runs `Orbit.exe dial`)
			if number, err := parseTel(u); err == nil {
				dialPipe("dial " + number)
			}
		},
		OnReady: func() {
			switch {
			case f.task != "" && !created: // started from the Jump List while Orbit wasn't running
				go func() {
					if !windowTask(f.task) {
						time.Sleep(4 * time.Second) // let discovery find the other devices first
					}
					runTask(srv, f.task)
				}()
			case !f.background || created:
				open()
			}
			go tooltips(reg, srv, shell, done)
			if shell != nil {
				go taskbarMedia(srv, done)
			}
		},
		OnOpen:          open,
		OnFlyout:        flyout,
		OnNotifications: func() { srv.ShowNotifications() },
		OnSearch:        launcher,
		OnLock:          func() { go trayAction(f, model.ActLock) },
		OnSleep:         func() { go trayAction(f, model.ActSleep) },
		OnFindPhone:     func() { findPhones(srv) },
		OnPower:         func() { go srv.TogglePower() }, // PROTOCOL 48.2
		OnCoding:        codingTray(func() error { return srv.ToggleCoding() }),
		OnCodingFor:     codingTray(func() error { return srv.CodingFor(120) }),
		OnSaver: func() { // Orbit power saver (PROTOCOL 18)
			go func() {
				if _, err := srv.SaverCommand("toggle"); err != nil {
					log.Printf("tray: Orbithread power saver: %v", err)
				}
			}()
		},
		OnScene:     func(id string) { runTrayScene(srv, reg, id) },
		OnClipboard: func() { sendClipboard(srv) },
		OnSendTo:    func(id string) { sendClipboardTo(srv, id) }, // "Send clipboard to…" (PROTOCOL 27.3)
		OnOpenShots: func() { // macOS menu bar (PROTOCOL 31.3)
			if err := srv.OpenShotsFolder(); err != nil {
				log.Printf("screenshots: open folder: %v", err)
			}
		},
		Autostart: platform.Autostart,
		SetAutostart: func(on bool) error {
			if err := platform.SetAutostart(on); err != nil {
				return err
			}
			_, err := cfg.Update(func(c *config.Config) error { c.Autostart = on; return nil })
			return err
		},
		OnQuit: func() {
			platform.MarkQuit() // the person quit: the keep-running job leaves Orbit off until the PC restarts
			stop()
		},
	})
	close(done)
	stop()
	return 0
}

// popupMu orders call popup refreshes: OnCalls runs on a goroutine per change, and the newest list must win.
var popupMu sync.Mutex

// showCalls shows the current calls in the native call popup (PROTOCOL 14) and reports whether it is up.
func showCalls(srv *server.Server) bool {
	popupMu.Lock()
	defer popupMu.Unlock()
	var list []platform.PopupCall
	for _, c := range srv.Calls() {
		list = append(list, platform.PopupCall{PhoneID: c.PhoneID, Phone: c.PhoneName, Caller: cmp.Or(c.Name, c.Number),
			Ringing: c.State == model.CallRinging && c.Incoming})
	}
	return platform.ShowCalls(list, func(id, act string) error { return callButton(srv, id, act) })
}

// callButton runs a call popup button through the same checks and flow as the dashboard.
func callButton(srv *server.Server, id, act string) error {
	var err error
	switch act {
	case platform.CallAnswerPhone:
		err = srv.CallAction(id, model.CallAnswer)
	case platform.CallDecline:
		err = srv.CallAction(id, model.CallDecline)
	case platform.CallHangup:
		err = srv.CallAction(id, model.CallHangup)
	default:
		err = errors.New("unknown call action")
	}
	if err != nil {
		log.Printf("call popup: %s: %v", act, err)
	}
	return err
}

func plural(n int, what string) string {
	if n == 1 {
		return "to 1 " + what
	}
	return fmt.Sprintf("to %d %ss", n, what)
}

// viewers is the number of open screen streams (PROTOCOL 15: "Screen shared" in the tooltip meanwhile).
var viewers atomic.Int32

func setTooltip(reg *registry.Registry) {
	tray.SetTooltip(tooltipText(reg.Snapshot(false), int(viewers.Load())))
}

// tooltips refreshes the tray tooltip, the Scenes submenu and the Jump List (shell may be nil).
func tooltips(reg *registry.Registry, srv *server.Server, shell *shellGlue, done <-chan struct{}) {
	traySceneList(srv) // this PC's scenes right away; other agents' once discovery found them
	if shell != nil {
		shell.refreshJumpList(srv.JumpDevices()) // the tasks right away
	}
	t := time.NewTimer(5 * time.Second) // first update once discovery had a chance
	defer t.Stop()
	for {
		select {
		case <-done:
			return
		case <-t.C:
			setTooltip(reg)
			traySceneList(srv)
			refreshSendTargets(srv) // tray "Send clipboard to…", Explorer "Send to" (sendto.go)
			if shell != nil {
				shell.refreshJumpList(srv.JumpDevices())
			}
			t.Reset(30 * time.Second)
		}
	}
}

// traySceneList refreshes the tray "Scenes" submenu from the merged scene list (PROTOCOL 16).
func traySceneList(srv *server.Server) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var list []tray.Scene
	for _, sc := range srv.Scenes(ctx) {
		list = append(list, tray.Scene{ID: sc.ID, Name: sc.Name})
	}
	tray.SetScenes(list)
}

// runTrayScene runs a scene from the tray menu; scenes that shut down, restart, sign out or hibernate a
// device ask first, like every other client.
func runTrayScene(srv *server.Server, reg *registry.Registry, id string) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	sc, ok := srv.FindScene(ctx, id)
	if !ok {
		platform.Notify(platform.Note{Title: "Shortcut not found", Text: "It may have been deleted on another PC.", Silent: true})
		return
	}
	if sc.Destructive() {
		var lines []string
		for _, st := range sc.Steps {
			if model.Destructive[st.Action] {
				name := st.DeviceID
				if d, found := reg.Device(st.DeviceID); found {
					name = d.Name
				}
				lines = append(lines, "• "+server.Message(st.Action, name, "", st.DelaySec))
			}
		}
		if !platform.Confirm("Run "+sc.Name, "Run the shortcut “"+sc.Name+"”?\n\n"+strings.Join(lines, "\n")) {
			return
		}
	}
	run, then := srv.RunScene(ctx, sc)
	then()
	var failed []string
	for _, r := range run.Results {
		if !r.OK {
			failed = append(failed, r.Message)
		}
	}
	platform.Notify(platform.Note{Title: run.Message, Text: strings.Join(failed, "\n"), Silent: true})
}

func trayAction(f flags, action string) {
	if f.dryRun || f.demo {
		log.Printf("dry-run: %s (tray)", action)
		return
	}
	time.Sleep(300 * time.Millisecond) // let the menu close first
	if err := platform.Do(action, 0); err != nil {
		log.Printf("tray %s: %v", action, err)
	}
}

func installOptions(f flags) platform.InstallOptions {
	c, _ := config.Read(configPath(f))
	return platform.InstallOptions{Version: version, Port: portOf(f, c.Port), Autostart: true, Firewall: true,
		TelHandler: true, QuitRunning: quitRunning(f)}
}

func launchInstalled(args []string) int {
	if err := platform.RunDetached(platform.InstalledExe(), args); err != nil {
		platform.Alert("Orbithread", "Orbithread couldn't be started:\n\n"+err.Error())
		return 1
	}
	return 0
}

// quitRunning asks this user's running instance to exit (named pipe) and waits up to 3 s for its port to free up.
func quitRunning(f flags) func() {
	return func() {
		c, _ := config.Read(configPath(f))
		port := portOf(f, c.Port)
		if err := callRunning("quit"); err != nil && legacyQuit(port) != nil {
			return
		}
		addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
		for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			conn, err := net.DialTimeout("tcp", addr, 200*time.Millisecond)
			if err != nil {
				return
			}
			conn.Close()
		}
	}
}

// legacyQuit stops a running Orbit from before PROTOCOL 19 (no named pipe) during an update: its HTTP quit
// with the network key still in the old %APPDATA% config. Loopback only; the key is dropped on the next start.
func legacyQuit(port int) error {
	data, err := os.ReadFile(filepath.Join(platform.ConfigDir(), "config.json"))
	if err != nil {
		return err
	}
	var old struct {
		Key string `json:"key"`
	}
	if json.Unmarshal(data, &old) != nil || old.Key == "" {
		return errors.New("no legacy key")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, fmt.Sprintf("http://127.0.0.1:%d/api/app/quit", port), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+old.Key)
	resp, err := (&http.Client{Transport: &http.Transport{Proxy: nil}}).Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("legacy quit: HTTP %d", resp.StatusCode)
	}
	return nil
}

func showRunning(f flags) {
	if f.task != "" && callRunning("task "+f.task) == nil {
		return
	}
	if err := callRunning("show"); err != nil {
		log.Printf("show running instance: %v", err)
		platform.Alert("Orbithread", "Orbithread is already running — look for it in the "+trayName()+".")
	}
}

func samePath(a, b string) bool { return strings.EqualFold(canonical(a), canonical(b)) }

func canonical(p string) string {
	if q, err := filepath.EvalSymlinks(p); err == nil {
		p = q
	}
	if q, err := filepath.Abs(p); err == nil {
		p = q
	}
	return filepath.Clean(p)
}

func sameContent(a, b string) bool {
	ha, errA := fileHash(a)
	hb, errB := fileHash(b)
	return errA == nil && errB == nil && ha == hb
}

func fileHash(path string) ([32]byte, error) {
	var sum [32]byte
	f, err := os.Open(path)
	if err != nil {
		return sum, err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return sum, err
	}
	copy(sum[:], h.Sum(nil))
	return sum, nil
}

// codingTray is a tray item's handler for Coding mode (PROTOCOL 53): nil on Linux (no such feature there).
func codingTray(f func() error) func() {
	if runtime.GOOS == "linux" {
		return nil
	}
	return func() {
		go func() {
			if err := f(); err != nil {
				log.Printf("tray: coding mode: %v", err)
			}
		}()
	}
}
