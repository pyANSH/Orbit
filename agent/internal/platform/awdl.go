// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// A Mac's direct link to other Apple devices (AWDL: AirDrop, AirPlay without a network, Sidecar), the parts that run
// nothing: the sudoers rule that lets Orbit switch it, and the shell line that installs the rule. Free of build tags
// so the tests run everywhere; sharewifi_darwin.go does the rest.

const (
	awdlIface  = "awdl0"
	ifconfigIt = "/sbin/ifconfig"
)

var sudoersUserRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]{0,63}$`)

// awdlRulePath is where the rule of the user with this id is: one each, so two people on a Mac don't replace each
// other's.
func awdlRulePath(uid int) string { return fmt.Sprintf("/etc/sudoers.d/orbit-wifi-%d", uid) }

// awdlRule lets user run exactly two commands as root without a password: the link off, and on. "" when the name has
// characters a sudoers user name can't carry plainly.
func awdlRule(user string) string {
	if !sudoersUserRe.MatchString(user) || user == strings.ToUpper(user) { // (in capitals sudoers reads an alias, or ALL)
		return ""
	}
	return "# Orbithread: AirDrop's direct Wi-Fi link off while a mouse is shared, and on again. Remove this file to undo.\n" +
		user + " ALL=(root) NOPASSWD: " + ifconfigIt + " " + awdlIface + " down, " + ifconfigIt + " " + awdlIface + " up\n"
}

// awdlInstallShell is what the administrator prompt runs as root: the rule goes to a temporary file beside its place,
// is checked with visudo (a broken file there would stop sudo working) and only then moved in. rule and path hold
// nothing but fixed text, a checked user name and a number.
func awdlInstallShell(rule, path string) string {
	return "T=/etc/sudoers.d/.orbit-wifi.$$; umask 077; /bin/mkdir -p /etc/sudoers.d && /usr/bin/printf '%s' '" +
		strings.ReplaceAll(rule, "'", `'\''`) + `' > "$T" && /bin/chmod 0440 "$T" && /usr/sbin/visudo -cf "$T" >/dev/null && ` +
		`/bin/mv -f "$T" ` + path + ` || { /bin/rm -f "$T"; exit 1; }`
}

// awdlBytes reads what went over the link, both ways, from "netstat -I awdl0 -b -n". Counted from the line's end,
// because an interface without an address has one column less.
func awdlBytes(netstat string) (int64, bool) {
	for l := range strings.Lines(netstat) {
		f := strings.Fields(l)
		if len(f) < 10 || f[0] != awdlIface || !strings.HasPrefix(f[2], "<Link#") {
			continue
		}
		in, err1 := strconv.ParseInt(f[len(f)-5], 10, 64)
		out, err2 := strconv.ParseInt(f[len(f)-2], 10, 64)
		return in + out, err1 == nil && err2 == nil
	}
	return 0, false
}

// awdlMeter tells whether something uses the link (an AirDrop, a Sidecar screen) by what goes over it: nothing at all
// while it is idle. ifconfig's "status: active" doesn't say it: it is there whenever the link is on.
type awdlMeter struct {
	bytes int64
	at    time.Time
}

const (
	awdlBusyRate = 20 << 10         // bytes a second: more than devices finding each other
	awdlMeterOld = 10 * time.Second // a reading from before this says nothing about now
)

// idle takes a reading and compares it with the last one; false too when there is none to compare with yet.
func (m *awdlMeter) idle(bytes int64, now time.Time) bool {
	last := *m
	*m = awdlMeter{bytes, now}
	d := now.Sub(last.at)
	return d > 0 && d <= awdlMeterOld && float64(bytes-last.bytes) < awdlBusyRate*d.Seconds()
}
