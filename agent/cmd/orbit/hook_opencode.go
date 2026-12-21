// SPDX-License-Identifier: GPL-3.0-or-later

package main

// opencode has no hook config, only plugins (https://opencode.ai/v1/docs/plugins/): `Orbit hook install opencode
// --write` puts a small plugin in ~/.config/opencode/plugins/orbit.js that runs `Orbit hook opencode` with a few of
// opencode's events (docs/PROTOCOL.md 42.5). It is opencode 1.x's plugin API; opencode 2 doesn't run 1.x plugins.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// opencodeMark is in every plugin Orbit writes: uninstall removes only a file that has it.
const opencodeMark = "orbit-opencode-plugin"

// opencodePlugin is the plugin's source for the program and its arguments (c.prog, c.args).
func opencodePlugin(c hookCmd) []byte {
	argv, _ := json.Marshal(append([]string{c.prog}, c.args...))
	return []byte(`// Orbithread's opencode plugin (` + opencodeMark + `): tells Orbithread what your opencode sessions do, for "Running now"
// and a status when one finishes or waits for you. Written by "orbit hook install opencode --write"; remove it with
// "orbit hook uninstall opencode --write". It sends Orbithread the session id, the folder, tool names with their command,
// file or pattern, the first words of your prompt and what a permission is for: never file contents or tool output.
import { spawn } from "node:child_process"

const ORBIT = ` + string(argv) + `
const KEYS = ["command", "description", "filePath", "path", "pattern", "url", "query"]
// Orbit.exe started from WSL sees only the variables WSLENV names: pass the ones "Open in T3 Code" needs.
const WSL = process.env.WSL_DISTRO_NAME && /^\/mnt\/[a-z]\/.*\.exe$/i.test(ORBIT[0])
const ENV = WSL ? { ...process.env, WSLENV: (process.env.WSLENV ? process.env.WSLENV + ":" : "") + "` + wslEnvVars + `" } : process.env

function send(directory, ev) {
  try {
    const p = spawn(ORBIT[0], ORBIT.slice(1), { stdio: ["pipe", "ignore", "ignore"], windowsHide: true, env: ENV })
    p.on("error", () => {})
    p.stdin.on("error", () => {})
    p.stdin.end(JSON.stringify({ ...ev, directory }))
  } catch {}
}

function pick(args) {
  const out = {}
  for (const k of KEYS) if (typeof args?.[k] === "string") out[k] = args[k].slice(0, 2000)
  return out
}

export const OrbitPlugin = async ({ directory }) => ({
  event: async ({ event }) => {
    const p = event?.properties ?? {}
    const sessionID = p.sessionID ?? p.info?.id
    switch (event?.type) {
      case "session.created":
      case "session.idle":
      case "session.error":
      case "session.deleted":
        return send(directory, { type: event.type, sessionID })
      case "session.status":
        return send(directory, { type: event.type, sessionID, status: p.status?.type })
      case "permission.asked":
      case "permission.updated":
        return send(directory, { type: event.type, sessionID, title: p.title, permission: p.permission ?? p.type,
          patterns: [].concat(p.patterns ?? p.pattern ?? []).filter((x) => typeof x === "string").slice(0, 5) })
    }
  },
  "chat.message": async (input, output) => {
    const text = (output?.parts ?? []).filter((x) => x?.type === "text" && !x.synthetic).map((x) => x.text).join(" ").slice(0, 300)
    if (text) send(directory, { type: "chat.message", sessionID: input?.sessionID, text })
  },
  "tool.execute.after": async (input) => {
    send(directory, { type: "tool.execute.after", sessionID: input?.sessionID, tool: input?.tool, args: pick(input?.args) })
  },
})
`)
}

// installOpencode prints the plugin, or (write) puts it in place / takes Orbit's plugin away.
func installOpencode(out io.Writer, path string, c hookCmd, remove, write bool) int {
	if !write {
		if remove {
			fmt.Fprintln(out, "Run again with --write to remove Orbithread's plugin", path)
			return 0
		}
		fmt.Fprintf(out, "// Save as %s (or run this again with --write to do it for you):\n%s", path, opencodePlugin(c))
		return 0
	}
	msg, err := writeOpencodePlugin(path, c, remove, time.Now())
	if err != nil {
		fmt.Fprintln(os.Stderr, "Orbithread hook:", err)
		return 1
	}
	fmt.Fprintln(out, msg)
	return 0
}

func writeOpencodePlugin(path string, c hookCmd, remove bool, now time.Time) (string, error) {
	old, err := os.ReadFile(path)
	exists := err == nil
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if remove {
		switch {
		case !exists:
			return "Nothing to take out: " + path + " doesn't exist.", nil
		case !bytes.Contains(old, []byte(opencodeMark)):
			return "", fmt.Errorf("%s isn't Orbithread's plugin (nothing was changed)", path)
		}
		return removeWithBackup(path, old, now, "Removed Orbithread's plugin "+path+". Restart opencode.")
	}
	next := opencodePlugin(c)
	if bytes.Equal(old, next) {
		return "Orbithread's plugin is already " + path + "; nothing changed.", nil
	}
	if exists && !bytes.Contains(old, []byte(opencodeMark)) {
		return "", fmt.Errorf("%s is another plugin; name another file with --settings (nothing was changed)", path)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}
	msg, err := saveWithBackup(path, old, exists, next, now, false, " Restart opencode to load it (opencode 1.x).")
	return strings.Replace(msg, "Added Orbithread's hooks to", "Added Orbithread's plugin", 1), err
}
