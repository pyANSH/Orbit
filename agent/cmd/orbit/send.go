// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"orbit/internal/config"
	"orbit/internal/platform"
	"orbit/internal/server"
)

// `Orbit.exe send --device <id> [--text <text>] [<file>…]` (docs/PROTOCOL.md 27.3): what Explorer's "Send to"
// entries run with the selected files. The named pipe carries one 128-byte line, so the job goes into a file in
// DataDir\send (this user's folder) and the pipe only says "send <job id>"; the running copy reads the file,
// deletes it, checks it again and sends. Orbit is started in the tray first when it isn't running (as for tel:
// links). Nothing is sent to a device this PC isn't paired with.

const (
	sendJobDir     = "send"
	sendJobMaxAge  = 5 * time.Minute
	sendJobMaxSize = 2 << 20 // bytes of a job file (paths, or up to 1 MB of text)
	sendMaxText    = 1 << 20
	sendMaxFiles   = 32
	sendMaxFile    = 8 << 30
	sendStartWait  = 20 * time.Second
)

// sendReq is one `send` command.
type sendReq struct {
	Device string   `json:"device"`
	Text   string   `json:"text,omitempty"`
	Files  []string `json:"files,omitempty"`
}

// parseSendArgs reads and checks the command line after "send"; stat is os.Stat (tests fake it). Files become
// absolute paths, duplicates dropped.
func parseSendArgs(args []string, stat func(string) (os.FileInfo, error)) (sendReq, error) {
	var job sendReq
	fs := flag.NewFlagSet("send", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&job.Device, "device", "", "paired device id")
	fs.StringVar(&job.Text, "text", "", "text or a link to send")
	if err := fs.Parse(args); err != nil {
		return job, err
	}
	for _, f := range fs.Args() {
		if f == "" {
			continue
		}
		abs, err := filepath.Abs(f)
		if err != nil {
			return job, fmt.Errorf("%s: not a valid path", f)
		}
		if !slices.Contains(job.Files, abs) {
			job.Files = append(job.Files, abs)
		}
	}
	return job, checkSendJob(job, stat)
}

// checkSendJob: a valid device id; text and/or files; text ≤ 1 MB; at most 32 files or folders, each existing,
// given by its full path, a file at most 8 GB. The running copy checks a job again before it sends it.
func checkSendJob(job sendReq, stat func(string) (os.FileInfo, error)) error {
	switch {
	case job.Device == "":
		return errors.New("which device? --device <id> is missing")
	case !server.ValidDeviceArg(job.Device):
		return errors.New("that isn't a device id")
	case job.Text == "" && len(job.Files) == 0:
		return errors.New("nothing to send: give files or --text")
	case job.Text != "" && strings.TrimSpace(job.Text) == "":
		return errors.New("the text is blank")
	case len(job.Text) > sendMaxText:
		return errors.New("the text is larger than 1 MB")
	case len(job.Files) > sendMaxFiles:
		return fmt.Errorf("at most %d files at a time", sendMaxFiles)
	}
	for _, f := range job.Files {
		name := filepath.Base(f)
		if !filepath.IsAbs(f) {
			return fmt.Errorf("%s: not a full path", name)
		}
		st, err := stat(f)
		switch {
		case err != nil:
			return fmt.Errorf("%s: can't be found", name)
		case st.IsDir(): // a folder goes as its files (PROTOCOL 43.3); the running copy checks its contents
		case !st.Mode().IsRegular():
			return fmt.Errorf("%s: not a file", name)
		case st.Size() > sendMaxFile:
			return fmt.Errorf("%s is larger than 8 GB", name)
		}
	}
	return nil
}

// cmdSend runs `send`: 0 = handed to the running copy, 1 = Orbit didn't answer, 2 = bad command line.
func cmdSend(args []string) int {
	job, err := parseSendArgs(args, os.Stat)
	if err != nil {
		platform.AttachConsole()
		fmt.Fprintln(os.Stderr, "send:", err)
		fmt.Fprintln(os.Stderr, "usage: Orbit.exe send --device <id> [--text <text>] [<file>…]")
		if !errors.Is(err, flag.ErrHelp) {
			platform.Alert("Orbithread", "Couldn't send: "+err.Error())
		}
		return 2
	}
	dir := filepath.Join(platform.DataDir(), sendJobDir)
	id, err := writeSendJob(dir, job)
	if err != nil {
		platform.Alert("Orbithread", "Couldn't send: "+err.Error())
		return 1
	}
	cmd := "send " + id
	resp, err := platform.PipeCall(cmd, 2*time.Second)
	if err != nil && runtime.GOOS == "windows" && !errors.Is(err, platform.ErrUnsupported) {
		// Not running (or still starting): start it in the tray, then hand the job over once it listens.
		exe, xerr := os.Executable()
		if xerr == nil {
			xerr = exec.Command(exe, "--background").Start()
		}
		for deadline := time.Now().Add(sendStartWait); xerr == nil && err != nil && time.Now().Before(deadline); {
			time.Sleep(500 * time.Millisecond)
			resp, err = platform.PipeCall(cmd, 2*time.Second)
		}
	}
	if err == nil && resp == "ok" {
		return 0
	}
	os.Remove(filepath.Join(dir, id+".json"))
	msg := "Orbithread isn't running."
	if err == nil {
		msg = "Orbithread refused it (" + resp + ")."
	}
	platform.AttachConsole()
	fmt.Fprintln(os.Stderr, "send:", msg)
	platform.Alert("Orbithread", "Couldn't send: "+msg)
	return 1
}

// writeSendJob stores a job for the running copy and returns its id (16 hex digits).
func writeSendJob(dir string, job sendReq) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	data, err := json.Marshal(job)
	if err != nil {
		return "", err
	}
	id := config.RandomHex(8)
	f, err := os.OpenFile(filepath.Join(dir, id+".json"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", err
	}
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return id, err
}

func validJobID(id string) bool {
	_, err := hex.DecodeString(id)
	return len(id) == 16 && err == nil && strings.ToLower(id) == id
}

// takeSendJob reads and deletes job id from dir (at most 5 min old, checked again) and deletes jobs left
// behind for longer than that.
func takeSendJob(dir, id string, now time.Time, stat func(string) (os.FileInfo, error)) (sendReq, error) {
	var job sendReq
	if entries, err := os.ReadDir(dir); err == nil {
		for _, e := range entries {
			if info, err := e.Info(); err == nil && now.Sub(info.ModTime()) > sendJobMaxAge {
				os.Remove(filepath.Join(dir, e.Name()))
			}
		}
	}
	if !validJobID(id) {
		return job, errors.New("bad job")
	}
	p := filepath.Join(dir, id+".json")
	st, err := os.Lstat(p)
	if err != nil || !st.Mode().IsRegular() || st.Size() > sendJobMaxSize {
		os.Remove(p)
		return job, errors.New("no such job")
	}
	data, err := os.ReadFile(p)
	os.Remove(p)
	if err != nil || json.Unmarshal(data, &job) != nil {
		return job, errors.New("bad job")
	}
	return job, checkSendJob(job, stat)
}

// sendServer is the running server, for "send" on the named pipe (nil until it runs).
var sendServer atomic.Pointer[server.Server]

// sendPipe handles "send <job id>" on the named pipe: the job runs in the background; handled is false for
// every other command.
func sendPipe(cmd string) (resp string, handled bool) {
	id, ok := strings.CutPrefix(cmd, "send ")
	if !ok {
		return "", false
	}
	srv := sendServer.Load()
	if srv == nil {
		return "not ready", true
	}
	job, err := takeSendJob(filepath.Join(platform.DataDir(), sendJobDir), id, time.Now(), os.Stat)
	if err != nil {
		log.Printf("send: %v", err)
		return "bad job", true
	}
	go runSendJob(srv, job)
	return "ok", true
}

// runSendJob sends a job's text and files, with toasts saying how it went.
func runSendJob(srv *server.Server, job sendReq) {
	note := func(title, text string) { platform.Notify(platform.Note{Title: title, Text: text, Silent: true}) }
	if job.Text != "" {
		t, err := srv.SendTextTo(job.Device, job.Text)
		if err != nil {
			note("Not sent", err.Error())
			return
		}
		note("Sent to "+t.Name, "")
	}
	if len(job.Files) == 0 {
		return
	}
	what := fmt.Sprintf("%d files", len(job.Files))
	if len(job.Files) == 1 {
		what = filepath.Base(job.Files[0])
	}
	t, sent, queued, err := srv.SendPaths(job.Device, job.Files)
	switch {
	case sent == 0 && err != nil:
		note("Not sent", err.Error())
	case err != nil:
		note(fmt.Sprintf("Sent %d of %d files to %s", sent, len(job.Files), t.Name), err.Error())
	case queued:
		note("Waiting for "+t.Name, what+" · goes when "+t.Name+" is back online")
	default:
		note("Sent to "+t.Name, what+" · they arrive when "+t.Name+" picks them up")
	}
}
