// SPDX-License-Identifier: GPL-3.0-or-later

package powersave

// Low Power Mode on a Mac (powersave_darwin.go), the parts that don't run anything: reading `pmset -g custom`,
// the value saved in powersave.json, the pmset commands that set it, and the sudoers rule that lets Orbit run
// exactly those commands as root without asking again. Kept free of build tags so the tests run everywhere.

import (
	"bufio"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// PmsetPath is macOS's power management tool.
const PmsetPath = "/usr/bin/pmset"

// SudoersPath is the rule Orbit installs (once, after the administrator prompt): only PmsetPath with the Low Power
// Mode keys, flags and values below, nothing else.
const SudoersPath = "/etc/sudoers.d/orbit-power"

// lpmKeys are the settings, in the order they are looked for: lowpowermode (macOS 12+ laptops, macOS 14+ desktops)
// and powermode (Macs with High Power Mode: 0 automatic, 1 low power, 2 high power).
var lpmKeys = []string{"lowpowermode", "powermode"}

// lpmSources are pmset's power sources: battery, charger (AC; the only one on a desktop) and UPS.
var lpmSources = map[string]string{"Battery Power": "b", "AC Power": "c", "UPS Power": "u"}

// lpmOn is the value that means Low Power Mode for both keys.
const lpmOn = 1

// lpmMax is the highest value a key takes (powermode 2 = high power).
const lpmMax = 2

// LowPower is the Low Power Mode setting as read: its key and the value per source flag ("b", "c", "u").
type LowPower struct {
	Key  string
	Vals map[string]int
}

// ParseLowPower reads `pmset -g custom`: a section per power source ("Battery Power:", "AC Power:") with one
// setting per line. An error when no source has a Low Power Mode setting (an older Mac or macOS).
func ParseLowPower(out string) (LowPower, error) {
	lp := LowPower{Vals: map[string]int{}}
	src := ""
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		line := sc.Text()
		if t := strings.TrimSpace(line); t != "" && line[0] != ' ' && line[0] != '\t' && strings.HasSuffix(t, ":") {
			src = lpmSources[strings.TrimSuffix(t, ":")]
			continue
		}
		f := strings.Fields(line)
		if src == "" || len(f) != 2 || !slices.Contains(lpmKeys, f[0]) {
			continue
		}
		v, err := strconv.Atoi(f[1])
		if err != nil || v < 0 || v > lpmMax {
			continue
		}
		if lp.Key != "" && lp.Key != f[0] {
			if slices.Index(lpmKeys, f[0]) > slices.Index(lpmKeys, lp.Key) {
				continue // both listed: lowpowermode wins
			}
			lp.Vals = map[string]int{}
		}
		lp.Key = f[0]
		lp.Vals[src] = v
	}
	if lp.Key == "" {
		return LowPower{}, errors.New("this Mac has no Low Power Mode (macOS 12 or later on a laptop, 14 or later on a desktop)")
	}
	return lp, nil
}

// Encode is the value kept in powersave.json: "lowpowermode b=0 c=1" (sources in order).
func (lp LowPower) Encode() string {
	var parts []string
	for _, s := range []string{"b", "c", "u"} {
		if v, ok := lp.Vals[s]; ok {
			parts = append(parts, fmt.Sprintf("%s=%d", s, v))
		}
	}
	return lp.Key + " " + strings.Join(parts, " ")
}

// DecodeLowPower reads Encode's form back, strictly: a known key, then source=value pairs.
func DecodeLowPower(s string) (LowPower, error) {
	f := strings.Fields(s)
	if len(f) < 2 || !slices.Contains(lpmKeys, f[0]) {
		return LowPower{}, fmt.Errorf("%q isn't a saved Low Power Mode value", s)
	}
	lp := LowPower{Key: f[0], Vals: map[string]int{}}
	for _, p := range f[1:] {
		src, val, ok := strings.Cut(p, "=")
		v, err := strconv.Atoi(val)
		if !ok || (src != "b" && src != "c" && src != "u") || err != nil || v < 0 || v > lpmMax || strconv.Itoa(v) != val {
			return LowPower{}, fmt.Errorf("%q isn't a saved Low Power Mode value", s)
		}
		if _, dup := lp.Vals[src]; dup {
			return LowPower{}, fmt.Errorf("%q names a power source twice", s)
		}
		lp.Vals[src] = v
	}
	return lp, nil
}

// On: Low Power Mode is on for every source listed.
func (lp LowPower) On() bool {
	for _, v := range lp.Vals {
		if v != lpmOn {
			return false
		}
	}
	return len(lp.Vals) > 0
}

// Commands are the pmset argument lists that set lp, one per source.
func (lp LowPower) Commands() [][]string {
	var out [][]string
	for _, s := range []string{"b", "c", "u"} {
		if v, ok := lp.Vals[s]; ok {
			out = append(out, []string{"-" + s, lp.Key, strconv.Itoa(v)})
		}
	}
	return out
}

// OnCommands turn Low Power Mode on for every source the Mac has.
func OnCommands(key string) [][]string { return [][]string{{"-a", key, strconv.Itoa(lpmOn)}} }

// ValidCommand: args is one of the pmset commands the sudoers rule allows (flag, key, value).
func ValidCommand(args []string) bool {
	if len(args) != 3 || !slices.Contains([]string{"-a", "-b", "-c", "-u"}, args[0]) || !slices.Contains(lpmKeys, args[1]) {
		return false
	}
	v, err := strconv.Atoi(args[2])
	return err == nil && v >= 0 && v <= lpmMax && strconv.Itoa(v) == args[2]
}

var userRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]{0,63}$`)

// SudoersRule is the rule's text for user: exactly PmsetPath with each allowed flag, key and value, no password.
// "" when the name has characters a sudoers user name can't carry plainly.
func SudoersRule(user string) string {
	if !userRe.MatchString(user) {
		return ""
	}
	var cmds []string
	for _, flag := range []string{"-a", "-b", "-c", "-u"} {
		for _, key := range lpmKeys {
			for v := 0; v <= lpmMax; v++ {
				cmds = append(cmds, fmt.Sprintf("%s %s %s %d", PmsetPath, flag, key, v))
			}
		}
	}
	return "# Orbithread: Low Power Mode (power saver, Coding mode) without a password prompt. Remove this file to undo.\n" +
		user + " ALL=(root) NOPASSWD: " + strings.Join(cmds, ", ") + "\n"
}

// AdminShell is the shell command the administrator prompt runs as root: install the sudoers rule (written to a
// temporary file in /etc/sudoers.d, checked with visudo, then moved in place; skipped when rule is ""), then the
// pmset commands. Only fixed text, user (checked by SudoersRule) and ValidCommand arguments go in; it fails
// without running anything when a command isn't valid.
func AdminShell(rule string, cmds [][]string) (string, error) {
	var b strings.Builder
	if rule != "" {
		b.WriteString("T=/etc/sudoers.d/.orbit-power.$$; umask 077; /bin/mkdir -p /etc/sudoers.d && /usr/bin/printf '%s' ")
		b.WriteString(shellQuote(rule))
		b.WriteString(` > "$T" && /bin/chmod 0440 "$T" && /usr/sbin/visudo -cf "$T" >/dev/null && /bin/mv -f "$T" ` + SudoersPath)
		b.WriteString(` || /bin/rm -f "$T"; `)
	}
	if len(cmds) == 0 {
		return "", errors.New("nothing to set")
	}
	for i, c := range cmds {
		if !ValidCommand(c) {
			return "", fmt.Errorf("%q isn't a Low Power Mode command", strings.Join(c, " "))
		}
		if i > 0 {
			b.WriteString(" && ")
		}
		b.WriteString(PmsetPath + " " + strings.Join(c, " "))
	}
	return b.String(), nil
}

// shellQuote quotes s for sh in single quotes; a quote inside closes the quoting, is escaped, and reopens it.
func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
