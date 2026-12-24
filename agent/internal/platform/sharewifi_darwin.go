// SPDX-License-Identifier: GPL-3.0-or-later

//go:build darwin

package platform

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/exec"
	"os/user"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
)

// A Mac's Wi-Fi leaves the network's channel twice a second for its direct link to other Apple devices (AWDL), 75 to
// 95 ms each time, and a shared mouse stands still meanwhile. No class of traffic keeps it from that; only switching
// the link off does, which takes root. Orbit gets that through a sudoers rule for exactly these two commands
// (awdl.go), installed once with macOS's own administrator prompt when the person turns the setting on.

const (
	SteadyWiFiAsks  = true            // it needs the person's leave first (SteadyWiFiAllow)
	SteadyWiFiEvery = 2 * time.Second // macOS may switch the link on again by itself
	// Switching the link makes macOS look for networks for a few seconds, so it stays off over short trips home.
	SteadyWiFiKeep = 5 * time.Minute
)

// awdlGuardShell waits until its input closes, which it does when Orbit ends in any way, and switches the link on.
const awdlGuardShell = "read -r _; exec /usr/bin/sudo -n " + ifconfigIt + " " + awdlIface + " up"

var awdl struct {
	sync.Mutex
	guard *exec.Cmd // running: Orbit switched the link off
	in    io.WriteCloser
	again bool // said that macOS switched it on again
	meter awdlMeter
	busy  bool // said that the link is in use
}

func awdlUp() bool {
	i, err := net.InterfaceByName(awdlIface)
	return err == nil && i.Flags&net.FlagUp != 0
}

func awdlSwitch(to string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/bin/sudo", "-n", ifconfigIt, awdlIface, to).CombinedOutput()
	if err != nil {
		return fmt.Errorf("AirDrop's direct link couldn't be switched %s: %w: %s", to, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// SteadyWiFi switches the direct link off, or on again if Orbit switched it off. Off already (someone else did that),
// in use, or no Wi-Fi: it is left alone.
func SteadyWiFi(on bool) error {
	awdl.Lock()
	defer awdl.Unlock()
	if !on {
		return awdlRestore()
	}
	if !awdlUp() {
		return nil
	}
	if !slices.ContainsFunc(LANNets(), func(n LANNet) bool { return n.Type == "wifi" }) {
		return nil
	}
	out, err := tool(3*time.Second, "/usr/sbin/netstat", "-I", awdlIface, "-b", "-n")
	if err != nil {
		return err
	}
	bytes, ok := awdlBytes(out)
	if !ok {
		return errors.New("netstat doesn't say what goes over AirDrop's direct link")
	}
	first := awdl.meter.at.IsZero() || time.Since(awdl.meter.at) > awdlMeterOld
	if !awdl.meter.idle(bytes, time.Now()) {
		if !first && !awdl.busy {
			awdl.busy = true
			log.Printf("sharemouse: AirDrop's direct link is in use: it stays on until that ends")
		}
		return nil // asked again in SteadyWiFiEvery
	}
	awdl.busy = false
	if awdl.guard != nil && !awdl.again {
		awdl.again = true
		log.Printf("sharemouse: macOS switched AirDrop's direct link on again: it goes off once more")
	}
	if awdl.guard == nil { // before the switch, so there is no moment nobody would undo it in
		c := exec.Command("/bin/sh", "-c", awdlGuardShell)
		c.SysProcAttr = &syscall.SysProcAttr{Setsid: true} // what ends Orbit doesn't end it
		in, err := c.StdinPipe()
		if err != nil {
			return err
		}
		if err := c.Start(); err != nil {
			return err
		}
		awdl.guard, awdl.in, awdl.again = c, in, false
	}
	if err := awdlSwitch("down"); err != nil {
		awdlRestore()
		return err
	}
	if !awdl.again {
		log.Printf("sharemouse: AirDrop's direct link is off while a mouse is shared")
	}
	return nil
}

// awdlRestore lets the guard switch the link on, and does it itself if the guard couldn't (under awdl's lock).
func awdlRestore() error {
	if awdl.guard == nil {
		return nil
	}
	c := awdl.guard
	awdl.in.Close()
	awdl.guard, awdl.in = nil, nil
	late := time.AfterFunc(5*time.Second, func() { c.Process.Kill() })
	err := c.Wait()
	late.Stop()
	if err != nil || !awdlUp() {
		if err := awdlSwitch("up"); err != nil {
			return err
		}
	}
	log.Printf("sharemouse: AirDrop's direct link is on again")
	return nil
}

// SteadyWiFiAllow asks the person once, with macOS's administrator prompt, for the rule that lets Orbit switch the
// link. nil when it is there (already).
func SteadyWiFiAllow() error {
	path := awdlRulePath(os.Getuid())
	if exists(path) {
		if _, err := tool(5*time.Second, "/usr/bin/sudo", "-n", "-l", ifconfigIt, awdlIface, "down"); err == nil {
			return nil
		}
	}
	u, err := user.Current()
	if err != nil {
		return err
	}
	rule := awdlRule(u.Username)
	if rule == "" {
		return errors.New("your user name can't be used in the rule this needs")
	}
	_, err = osascript(3*time.Minute, `on run argv
do shell script (item 1 of argv) with prompt (item 2 of argv) with administrator privileges
end run`, awdlInstallShell(rule, path), "Orbithread wants to turn AirDrop's direct Wi-Fi link off while a mouse is shared, and on again. You're asked once.")
	switch {
	case err == nil:
		return nil
	case strings.Contains(err.Error(), "-128"):
		return errors.New("You didn't allow it, so nothing changed.")
	}
	log.Printf("sharemouse: the rule for AirDrop's direct link wasn't installed: %v", err)
	return errors.New("macOS didn't let Orbithread set this up. Nothing changed.")
}
