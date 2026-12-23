// SPDX-License-Identifier: GPL-3.0-or-later

//go:build darwin

package powersave

// Power saver on a Mac: Low Power Mode (pmset lowpowermode, or powermode on Macs with High Power Mode), per power
// source. The plan functions carry the saved value per source ("lowpowermode b=0 c=1", lowpower.go); PlanPowerSaver
// means Low Power Mode on every source. There is no separate power mode or energy saver: those parts are skipped
// (sys.overlay and sys.readES stay nil), like on Linux.
//
// Reading needs no rights. Writing needs root: first `sudo -n` through the rule Orbit installs in
// /etc/sudoers.d/orbit-power (only pmset with the Low Power Mode keys and values, SudoersRule), and when that rule
// isn't there yet, one macOS administrator prompt that installs it and makes the change. Afterwards no prompt
// appears again. The prompt is shown only while someone uses the Mac (input in the last 2 minutes): a switch from a
// phone or a schedule while nobody is there fails with errNeedsApproval instead of leaving a dialog waiting.

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"os/user"
	"strings"
	"sync"
	"time"

	"orbit/internal/platform"
)

// promptWhenIdleUnder: the administrator prompt is shown only when the Mac had input this recently.
const promptWhenIdleUnder = 2 * time.Minute

var errNeedsApproval = errors.New("Low Power Mode needs a one-time approval on the Mac: turn power saver on from Orbithread on the Mac itself and enter an administrator password")

func init() {
	PartPlan = "Low Power Mode"
	sys = api{
		activeScheme:    lpmActive,
		setActiveScheme: lpmSet,
		schemeExists:    func(string) bool { _, err := readLowPower(); return err == nil },
		systemOn:        func() (bool, error) { lp, err := readLowPower(); return err == nil && lp.On(), err },
	}
	available = func() bool {
		lpmAvail.once.Do(func() { _, err := readLowPower(); lpmAvail.ok = err == nil })
		return lpmAvail.ok
	}
}

// lpmAvail: whether this Mac has Low Power Mode, read once (it depends on the model and the macOS version only).
var lpmAvail struct {
	once sync.Once
	ok   bool
}

func readLowPower() (LowPower, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, PmsetPath, "-g", "custom").Output()
	if err != nil {
		return LowPower{}, fmt.Errorf("pmset: %w", err)
	}
	return ParseLowPower(string(out))
}

func lpmActive() (string, error) {
	lp, err := readLowPower()
	if err != nil {
		return "", err
	}
	return lp.Encode(), nil
}

// lpmSet sets Low Power Mode on (PlanPowerSaver) or back to a saved value; sources already at the value are left
// alone, so nothing runs (and nothing asks) when there is nothing to change.
func lpmSet(plan string) error {
	cur, err := readLowPower()
	if err != nil {
		return err
	}
	var cmds [][]string
	if plan == PlanPowerSaver {
		if cur.On() {
			return nil
		}
		cmds = OnCommands(cur.Key)
	} else {
		want, err := DecodeLowPower(plan)
		if err != nil {
			return err
		}
		for _, c := range want.Commands() {
			src := strings.TrimPrefix(c[0], "-")
			if v, ok := cur.Vals[src]; ok && want.Key == cur.Key && fmt.Sprint(v) == c[2] {
				continue
			}
			cmds = append(cmds, c)
		}
	}
	if len(cmds) == 0 {
		return nil
	}
	return runRoot(cmds)
}

// runRoot runs each pmset command as root: through sudo without a password (the installed rule), else through one
// administrator prompt that also installs the rule.
func runRoot(cmds [][]string) error {
	for _, c := range cmds {
		if !ValidCommand(c) {
			return fmt.Errorf("%q isn't a Low Power Mode command", strings.Join(c, " "))
		}
	}
	if sudoAll(cmds) == nil {
		return nil
	}
	if idle := platform.UserIdle(); idle > promptWhenIdleUnder {
		return errNeedsApproval
	}
	rule := ""
	if u, err := user.Current(); err == nil {
		rule = SudoersRule(u.Username)
	}
	sh, err := AdminShell(rule, cmds)
	if err != nil {
		return err
	}
	return adminPrompt(sh)
}

func sudoAll(cmds [][]string) error {
	for _, c := range cmds {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		err := exec.CommandContext(ctx, "/usr/bin/sudo", append([]string{"-n", PmsetPath}, c...)...).Run()
		cancel()
		if err != nil {
			return err
		}
	}
	return nil
}

// adminPrompt runs sh as root through macOS's own administrator prompt (osascript "with administrator
// privileges"). The command and the prompt's text go in as arguments, never into the AppleScript source.
func adminPrompt(sh string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	const script = `on run argv
do shell script (item 1 of argv) with prompt (item 2 of argv) with administrator privileges
end run`
	prompt := "Orbithread wants to turn Low Power Mode on and off for power saver and Coding mode. You're asked once."
	out, err := exec.CommandContext(ctx, "/usr/bin/osascript", "-e", script, sh, prompt).CombinedOutput()
	if err == nil {
		return nil
	}
	msg := strings.TrimSpace(string(out))
	switch {
	case strings.Contains(msg, "-128"):
		return errors.New("the administrator prompt was cancelled: Low Power Mode left as it was")
	case ctx.Err() != nil:
		return errors.New("nobody answered the administrator prompt: Low Power Mode left as it was")
	case msg != "":
		return fmt.Errorf("Low Power Mode: %s", msg)
	}
	return fmt.Errorf("Low Power Mode: %w", err)
}
