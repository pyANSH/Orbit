// SPDX-License-Identifier: GPL-3.0-or-later

// Command orbit is the Orbit agent: tray app + dashboard window + HTTP API (docs/PROTOCOL.md).
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"orbit/internal/audio"
	"orbit/internal/config"
	"orbit/internal/logx"
	"orbit/internal/model"
	"orbit/internal/platform"
	"orbit/internal/registry"
	"orbit/internal/screenhelper"
	"orbit/internal/server"
)

var version = "dev" // -ldflags "-X main.version=1.0.0"

type flags struct {
	background, headless, dryRun, demo, portable bool
	keepalive                                    bool // started by the keep-running job (platform/keepalive.go)
	port                                         int
	config                                       string
	task                                         string // Jump List entry (shell.go), validated
	quiet, purge                                 bool   // install / uninstall
}

const usageText = `Orbithread %s — your devices over Tailscale.

Usage: Orbit.exe [flags] [command]   (orbit on macOS and Linux)

Commands:
%s  status                         print this PC's status as JSON
  devices                        run one discovery round and print the device list as JSON
  dial <tel:number>              call a number with your phone (what tel: links run)
  notify [--title T] <text>      tell your phones (through the running Orbithread)
  coding on [--for 2h|--until 09:00] | off | status | dry-run
                                 Coding mode on this PC (through the running Orbithread); dry-run changes nothing
  saver on | off | toggle | status
                                 Orbithread power saver on this PC (through the running Orbithread)
  routine prompt                 print the prompt for a scheduled coding agent that picks up meeting hand-offs
  done -- <command> [args…]      run a command here, then tell your phones it finished
  send --device <id> [--text <text>] [<file>…]
                                 send files or text to a paired device (what "Send to" entries run)
  mcp                            MCP server on stdin/stdout: AI agents (Claude Code…) notify you through Orbithread
  hook                           an AI agent's hook (Claude Code, Codex): status, and approvals from the island or phone
  hook install claude|codex      print the hooks to add (--write: merge them into ~/.claude/settings.json)
  statusline                     Claude Code's status line: shows its usage limits and tells Orbithread (JSON on stdin)
  statusline install             print the setting to add (--write: put it in ~/.claude/settings.json); uninstall too
  agent-pair <pc> <code>         let the AI agents on this machine reach you through Orbithread on that PC (Tailscale);
                                 then: mcp --remote <pc>, hook --remote <pc>
  version                        print the version

Flags:
`

func main() {
	platform.HardenDLLSearch() // before anything can load a DLL (PROTOCOL 19.4)
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	args = activationArgs(args)            // a toast click starting the packaged app (activation.go)
	if len(args) > 0 && args[0] == "mcp" { // stdio MCP server for AI agents: before update seeding, GUI, pipe, logs (mcp.go)
		return runMCP(args[1:])
	}
	if len(args) > 0 && args[0] == "meeting-mcp" { // a meeting's Claude session's tools: like mcp (meeting_mcp.go, hidden)
		return runMeetingMCP(args[1:])
	}
	if len(args) > 0 && args[0] == "hook" { // an AI agent's hook (Claude Code, Codex): like mcp, before anything else (hook.go)
		return runHook(args[1:])
	}
	if len(args) > 0 && args[0] == "statusline" { // Claude Code's status line: like hook (statusline.go)
		return runStatusline(args[1:])
	}
	if len(args) > 0 && args[0] == "screen-admin" { // the elevated screen helper: setup, the task, the helper (PROTOCOL 48.4)
		return screenhelper.Main(args[1:])
	}
	if len(args) > 0 && args[0] == "coding-admin" { // Coding mode's elevated CPU settings, started by Orbit through UAC (coding.go)
		return runCodingAdmin(args[1:])
	}
	if len(args) > 0 && args[0] == "agent-pair" { // pair this machine's agents with Orbit on a PC (remote.go, PROTOCOL 46)
		return runAgentPair(args[1:])
	}
	var f flags
	fs := flagSet("orbit", &f, false)
	if err := fs.Parse(args); err != nil {
		return parseExit(err)
	}
	if rest := fs.Args(); len(rest) > 0 {
		cmd := rest[0]
		if cmd == "dial" { // its argument is a tel: URI from Windows, not flags (dial.go)
			return runDial(rest[1:])
		}
		if cmd == "notify" || cmd == "done" { // their own flags and a command line (jobs.go, PROTOCOL 28.3)
			return runJobCommand(cmd, rest[1:])
		}
		if cmd == "send" { // its own flags and files (send.go, PROTOCOL 27.3)
			return cmdSend(rest[1:])
		}
		if cmd == "coding" { // its own verbs and flags (coding.go, PROTOCOL 53)
			return runCoding(rest[1:])
		}
		if cmd == "routine" { // meeting routines: print the scheduled-task prompt (routine.go, PROTOCOL 66)
			return runRoutine(rest[1:], os.Stdout, os.Stderr)
		}
		if cmd == "saver" { // Orbit power saver: on | off | toggle | status (saver.go, PROTOCOL 18)
			return runSaver(rest[1:])
		}
		if err := flagSet(cmd, &f, true).Parse(rest[1:]); err != nil {
			return parseExit(err)
		}
		switch cmd {
		case "install":
			return cmdInstall(f)
		case "uninstall":
			return cmdUninstall(f)
		case "status":
			return cmdStatus(f)
		case "devices":
			return cmdDevices(f)
		case "version":
			platform.AttachConsole()
			fmt.Println(version)
			return 0
		case "help":
			fs.Usage()
			return 0
		}
		platform.AttachConsole()
		fmt.Fprintf(os.Stderr, "unknown command %q (try: Orbit.exe help)\n", cmd)
		return 2
	}
	if f.task != "" && !validTask(f.task) {
		log.Printf("ignoring unknown --task")
		f.task = ""
	}
	if !platformSupported(runtime.GOOS, f.demo) {
		fmt.Fprintln(os.Stderr, "Orbithread runs on Windows, macOS and Linux (and Android). On "+runtime.GOOS+" only the development demo runs: --demo")
		return 2
	}
	if f.demo {
		done, err := demoFolders()
		if err != nil {
			fmt.Fprintln(os.Stderr, "demo:", err)
			return 1
		}
		defer done()
	}
	if guiOS(runtime.GOOS) && !f.headless {
		return runGUI(f)
	}
	return runHeadless(f)
}

// demoFolders gives the demo empty folders of its own, so it never opens this computer's real inbox, notes or files;
// done deletes them.
func demoFolders() (done func(), err error) {
	dir, err := os.MkdirTemp("", "orbit-demo-")
	if err != nil {
		return nil, err
	}
	platform.UseSandbox(dir)
	return func() { platform.UseSandbox(""); _ = os.RemoveAll(dir) }, nil
}

func flagSet(name string, f *flags, sub bool) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.BoolVar(&f.background, "background", f.background, "start in the tray without opening the window (used by autostart)")
	fs.BoolVar(&f.keepalive, "keepalive", f.keepalive, "start in the tray unless Orbithread runs already or was quit since the PC started (used by the keep-running task)")
	fs.BoolVar(&f.headless, "headless", f.headless, "server only: no tray or window, log to stderr")
	fs.BoolVar(&f.dryRun, "dry-run", f.dryRun, "log actions instead of running them")
	fs.BoolVar(&f.demo, "demo", f.demo, "serve a fake tailnet for screenshots (in-memory config, 127.0.0.1 only)")
	fs.IntVar(&f.port, "port", f.port, "HTTP port (default: config port, 17800; env PORT also works)")
	fs.StringVar(&f.config, "config", f.config, "config file (default: "+filepath.Join("<DataDir>", "config.json")+")")
	fs.BoolVar(&f.portable, "portable", f.portable, "run from here without offering to install")
	fs.StringVar(&f.task, "task", f.task, "Jump List task for the running copy: open, find-phone, lock-all, send-clipboard, screen, notifications, device:<id>")
	if sub {
		fs.BoolVar(&f.quiet, "quiet", f.quiet, "install/uninstall: no dialogs")
		fs.BoolVar(&f.purge, "purge", f.purge, "uninstall: also delete settings and logs")
	}
	fs.Usage = func() {
		platform.AttachConsole()
		fs.SetOutput(os.Stderr)
		fmt.Fprintf(os.Stderr, usageText, version, installUsage)
		fs.PrintDefaults()
	}
	fs.SetOutput(io.Discard) // parse errors are printed by parseExit once a console is attached
	return fs
}

func parseExit(err error) int {
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	fmt.Fprintln(os.Stderr, err)
	return 2
}

func configPath(f flags) string {
	if f.config != "" {
		return f.config
	}
	return config.DefaultPath()
}

// loadConfig returns the config store; --demo uses an in-memory config and never touches the real one. The
// default config moves once from %APPDATA%\Orbit to %LOCALAPPDATA%\Orbit (PROTOCOL 19.3); Load drops the old
// network key.
func loadConfig(f flags) (cfg *config.Store, created bool, path string, err error) {
	if f.demo {
		return config.Memory(registry.DemoConfig()), false, "", nil
	}
	if f.config == "" {
		if err := config.MigrateDefault(); err != nil {
			log.Printf("config: moving to %s: %v", platform.DataDir(), err)
		}
	}
	path = configPath(f)
	cfg, created, err = config.Load(path)
	return cfg, created, path, err
}

// portOf: --port, then env PORT (dev), then config.
func portOf(f flags, cfgPort int) int {
	if f.port > 0 && f.port < 65536 {
		return f.port
	}
	if p, err := strconv.Atoi(os.Getenv("PORT")); err == nil && p > 0 && p < 65536 {
		return p
	}
	if cfgPort > 0 {
		return cfgPort
	}
	return model.DefaultPort
}

func newRegistry(f flags, cfg *config.Store, path string, port int) *registry.Registry {
	reports, accs := "", ""
	if path != "" {
		reports = filepath.Join(filepath.Dir(path), "reports.json")
		accs = filepath.Join(filepath.Dir(path), "accessories.json")
	}
	return registry.New(registry.Options{Config: cfg, Version: version, Port: port, DryRun: f.dryRun, Demo: f.demo,
		ReportsPath: reports, AccessoriesPath: accs, Actions: func() []string { return server.SupportedActions(cfg.Get(), f.demo, f.dryRun) }})
}

func newServer(f flags, cfg *config.Store, reg *registry.Registry, port int, onShow, onQuit func(), onScreen func(int),
	onScenes func(), onUnread func(int), callPopup func() bool, shell server.Shell) *server.Server {
	if !f.demo && !f.dryRun {
		audio.InitCableMic(filepath.Join(platform.DataDir(), "cable-mic.json")) // undo a switch a crash left behind
	}
	var setAutostart func(bool) error
	if guiOS(runtime.GOOS) {
		setAutostart = platform.SetAutostart
	}
	srv := server.New(server.Options{Config: cfg, Registry: reg, Version: version, Port: port, DryRun: f.dryRun,
		Demo: f.demo, OnShow: onShow, OnQuit: onQuit, SetAutostart: setAutostart, OnScreen: onScreen, OnScenes: onScenes,
		OnUnread: onUnread, CallPopup: callPopup, Shell: shell, OnCalls: func() {
			if callPopup != nil {
				callPopup()
			}
		}, AgentHooks: agentHooksIf(!f.demo && !f.dryRun)})
	jobSrv.Store(srv) // notify / done over the pipe (jobs.go)
	if !f.demo && !f.dryRun {
		setCodingAdmin()            // Coding mode's CPU settings with admin rights (coding.go)
		go upgradeHooks(time.Now()) // Orbit's own agent hooks an older Orbit wrote, brought up to date (hook_setup.go)
	}
	return srv
}

func runHeadless(f flags) int {
	platform.AttachConsole()
	cfg, _, path, err := loadConfig(f)
	if err != nil {
		fmt.Fprintln(os.Stderr, "config:", err)
		return 1
	}
	logs := logx.Init(platform.DataDir(), true)
	defer logs.Close()
	port := portOf(f, cfg.Port())
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	reg := newRegistry(f, cfg, path, port)
	srv := newServer(f, cfg, reg, port, nil, stop, nil, nil, nil, nil, nil)
	sendServer.Store(srv) // "send" on the named pipe (send.go)
	if err := srv.Start(":" + strconv.Itoa(port)); err != nil {
		log.Printf("can't listen on port %d: %v", port, err)
		return 1
	}
	reg.Start()
	if !f.demo {
		if stopPipe, err := servePipe(nil, stop, nil); err == nil {
			defer stopPipe()
		}
	}
	log.Printf("Orbithread %s serving on 127.0.0.1:%d and this PC's Tailscale addresses (headless%s)", version, port, modeNote(f))
	if f.demo {
		// Never logged outside demo: the launch token is a credential. Demo tokens last 24 h and may be reused.
		fmt.Fprintf(os.Stderr, "demo dashboard: %s\n", srv.LaunchURL())
	}
	<-ctx.Done()
	shutdown(srv, reg)
	return 0
}

func modeNote(f flags) string {
	s := ""
	if f.demo {
		s += ", demo"
	}
	if f.dryRun {
		s += ", dry-run"
	}
	return s
}

func shutdown(srv *server.Server, reg *registry.Registry) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	srv.Shutdown(ctx)
	audio.FlushCableMic()
	reg.Close()
	log.Printf("Orbithread stopped")
}

func cmdStatus(f flags) int {
	platform.AttachConsole()
	cfg, _, path, err := loadConfig(f)
	if err != nil {
		fmt.Fprintln(os.Stderr, "config:", err)
		return 1
	}
	reg := newRegistry(f, cfg, path, portOf(f, cfg.Port()))
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	reg.RefreshAccessories(ctx)
	cancel()
	return printJSON(reg.SelfStatus())
}

func cmdDevices(f flags) int {
	platform.AttachConsole()
	cfg, _, path, err := loadConfig(f)
	if err != nil {
		fmt.Fprintln(os.Stderr, "config:", err)
		return 1
	}
	reg := newRegistry(f, cfg, path, portOf(f, cfg.Port()))
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	reg.RunOnce(ctx)
	cancel()
	return printJSON(model.DevicesResponse{Self: cfg.ID(), Devices: reg.Snapshot(false), Time: time.Now().UTC()})
}

func printJSON(v any) int {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

// servePipe answers "show" and "quit" from a second launch or the installer on the per-user named pipe
// (PROTOCOL 19.4); it replaces the HTTP calls that needed the network key. "task <name>" runs a Jump List task
// (allowlisted, PROTOCOL 23).
func servePipe(show, quit func(), task func(name string)) (stop func(), err error) {
	stop, err = platform.PipeServe(func(cmd string) string {
		if resp, ok := dialPipe(cmd); ok { // "dial <number>" from a tel: link (dial.go)
			return resp
		}
		if resp, ok := jobPipe(cmd); ok { // "notify …" / "jobdone …" (jobs.go)
			return resp
		}
		if resp, ok := sendPipe(cmd); ok { // "send <job>" from `Orbit.exe send` (send.go)
			return resp
		}
		if resp, ok := codingPipe(cmd); ok { // "coding …" from `Orbit.exe coding` (coding.go)
			return resp
		}
		if resp, ok := saverPipe(cmd); ok { // "saver …" from `Orbit.exe saver` (saver.go)
			return resp
		}
		if name, isTask := strings.CutPrefix(cmd, "task "); isTask {
			switch {
			case task == nil:
				return "headless"
			case !validTask(name):
				return "unknown"
			}
			go task(name)
			return "ok"
		}
		switch cmd {
		case "show":
			if show == nil {
				return "headless"
			}
			go show()
			return "ok"
		case "quit":
			if quit == nil {
				return "no"
			}
			go func() {
				time.Sleep(100 * time.Millisecond)
				quit()
			}()
			return "ok"
		}
		return "unknown"
	})
	if err != nil && !errors.Is(err, platform.ErrUnsupported) {
		log.Printf("named pipe: %v", err)
	}
	return stop, err
}

// callRunning sends cmd to this user's running instance over the named pipe.
func callRunning(cmd string) error {
	resp, err := platform.PipeCall(cmd, 2*time.Second)
	if err != nil {
		return err
	}
	if resp != "ok" {
		return fmt.Errorf("%s: %s", cmd, resp)
	}
	return nil
}

// platformSupported: a real agent on Windows, macOS and Linux (docs/LINUX.md); elsewhere the stub platform code
// runs the demo for development only.
func platformSupported(goos string, demo bool) bool {
	return guiOS(goos) || demo
}

// guiOS: the systems with a tray, a dashboard window and autostart (runGUI); --headless runs the server alone.
func guiOS(goos string) bool { return goos == "windows" || goos == "darwin" || goos == "linux" }
