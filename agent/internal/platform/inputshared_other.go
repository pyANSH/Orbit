// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows

package platform

// ShareInputEvents injects the shared mouse and keyboard of another of the person's own PCs (Windows: without the
// pointer watch; elsewhere there is none).
func ShareInputEvents(m Monitor, evs []InputEvent) error { return SendInputEvents(m, evs) }

// ShareNeedsAdmin: only Windows has input that an unelevated process can't reach (UAC prompts, admin windows).
func ShareNeedsAdmin() bool { return false }
