// SPDX-License-Identifier: GPL-3.0-or-later
// Do Not Disturb (PROTOCOL 33): the shortcut's and palette row's toggle. Pure, tested in test/dnd.test.ts. Do Not
// Disturb is on during quiet hours, while pop-ups are paused, and while a phone's own Do Not Disturb is on with Do Not
// Disturb sync (the agent's dnd.go). What still gets through (config.dnd) is only in the settings file.
import { normQuiet, pauseHour, paused } from './quiet';
import type { Quiet } from './types';

// dndToggled: the quiet value after the Do Not Disturb shortcut or palette row (the old Focus one): a pause that is
// running ends, else Do Not Disturb turns on for an hour. Quiet hours stay as they are. Same as the agent's ToggleDND.
export function dndToggled(q: Quiet | undefined, now: number): { quiet: Quiet; on: boolean } {
  const n = normQuiet(q);
  const base: Quiet = { hours: n.hours, from: n.from, to: n.to };
  return paused(n, now) ? { quiet: base, on: false } : { quiet: { ...base, until: pauseHour(now) }, on: true };
}
