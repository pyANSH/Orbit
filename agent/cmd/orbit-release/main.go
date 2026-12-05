// SPDX-License-Identifier: GPL-3.0-or-later

// Command orbit-release packages parts of an Orbit release on the build machine.
//
//	orbit-release macapp <darwin-arm64> <darwin-amd64> <version> <out.zip>
//	                                         zip Orbit.app (universal binary, Info.plist, icon) reproducibly
//	orbit-release isotimes <image>           pin every timestamp in an ISO 9660 image (Orbit.dmg) to SOURCE_DATE_EPOCH
//
// Orbit doesn't update itself (since 4.7), so there is no update signing key and no signed manifest any more.
package main

import (
	"flag"
	"fmt"
	"os"
)

func main() {
	fs := flag.NewFlagSet("orbit-release", flag.ExitOnError)
	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: orbit-release macapp <darwin-arm64> <darwin-amd64> <version> <out.zip> | zipapp <Orbit.app> <out.zip> | isotimes <image>")
	}
	fs.Parse(os.Args[1:])
	args := fs.Args()
	if len(args) == 0 {
		fs.Usage()
		os.Exit(2)
	}
	mtime, err := sourceDateEpoch()
	if err == nil {
		switch cmd := args[0]; {
		case cmd == "macapp" && len(args) == 5:
			err = macapp(args[1], args[2], args[3], args[4], mtime)
		case cmd == "zipapp" && len(args) == 3:
			err = zipapp(args[1], args[2], mtime)
		case cmd == "isotimes" && len(args) == 2:
			err = isoTimes(args[1], mtime)
		default:
			fs.Usage()
			os.Exit(2)
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "orbit-release:", err)
		os.Exit(1)
	}
}

// writeFile replaces path with b through a temporary file next to it.
func writeFile(path string, b []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
