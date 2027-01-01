// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import "path/filepath"

// The demo (Orbit.exe --demo) runs on made-up data: it must not read or change what is really on this computer. With a
// sandbox every folder Orbithread keeps something in is inside it: settings, data, downloads and documents.
var sandbox string

// UseSandbox puts those folders inside dir ("" = the real ones). Call it before anything asks for one.
func UseSandbox(dir string) { sandbox = dir }

// inSandbox is the sandbox's folder name (made if missing), or ok false without a sandbox.
func inSandbox(name string) (dir string, ok bool) {
	if sandbox == "" {
		return "", false
	}
	return ensure(filepath.Join(sandbox, name)), true
}
