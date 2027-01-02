// SPDX-License-Identifier: GPL-3.0-or-later
// The quick launcher (PROTOCOL 23.4): the command palette in a small window of its own that a global hotkey opens over
// any app (components/Launcher.svelte). What it runs runs right there; what opens UI (a device, a sheet) asks the
// Orbit window to open it — a window intent through POST /api/app/open, read back by App.svelte's checkIntent:
//   "palette"                    the Orbit window's Ctrl+K palette (the fallback when no launcher window is possible)
//   "sheet:<name>[:<arg>]"       a sheet; name ^[a-z]{1,24}$, arg [A-Za-z0-9-_.:]{1,64} (server/shell.go validIntent)
//   "device:<id>"                a device's view (existing)
// Pure; covered by test/launcher.test.ts.
import type { Sheet } from './ui.svelte';

export const INTENT_PALETTE = 'palette';
const SHEET_NAME = /^[a-z]{1,24}$/;
const INTENT_ARG = /^[A-Za-z0-9._:-]{1,64}$/;

// The sheets an intent may open in the Orbit window: what the palette opens. screen / mirror / camera need a device.
const INTENT_SHEETS = new Set<Sheet>(['settings', 'shortcuts', 'rules', 'clips', 'player', 'screen', 'mirror', 'camera', 'photos',
  'claude', // Claude's last answer in the palette: the island's Reply opens it (PROTOCOL 49.14)
  'inbox', 'meetings', 'notes']); // the Meetings page (PROTOCOL 49.9)
export const DEVICE_SHEETS = new Set<Sheet>(['screen', 'mirror', 'camera', 'photos']);

// intentArg: an argument that fits an intent, else '' (free text such as a clips search is dropped).
export const intentArg = (arg: unknown) => (typeof arg === 'string' && INTENT_ARG.test(arg) ? arg : '');

// sheetIntent: "sheet:settings:pair", "sheet:clips"; '' for a sheet no intent opens.
export function sheetIntent(name: Sheet, arg = ''): string {
  if (!INTENT_SHEETS.has(name)) return '';
  const a = intentArg(arg);
  if (DEVICE_SHEETS.has(name) && !a) return '';
  return `sheet:${name}${a ? `:${a}` : ''}`;
}

// deviceIntent: "device:<id>" ('' when the id can't travel in an intent).
export const deviceIntent = (id: string) => (intentArg(id) ? `device:${id}` : '');

// parseSheetIntent: what "sheet:<name>[:<arg>]" opens; null when it isn't one, or names a sheet intents don't open.
// The arg may hold ":" itself (device ids do).
export function parseSheetIntent(open: string): { sheet: Sheet; arg: string } | null {
  const m = /^sheet:([^:]*)(?::(.*))?$/.exec(String(open || ''));
  if (!m || !SHEET_NAME.test(m[1]) || !INTENT_SHEETS.has(m[1] as Sheet)) return null;
  const sheet = m[1] as Sheet, arg = m[2] ?? '';
  if (m[2] !== undefined && !intentArg(arg)) return null;
  if (DEVICE_SHEETS.has(sheet) && !arg) return null;
  return { sheet, arg };
}

// Launcher window geometry (platform/launcher.go): the page reports its height, the window clamps it to these.
export const LAUNCHER_MIN_H = 64;
export const LAUNCHER_MAX_H = 560;

// sizeReport: the height to report for a measured one: whole CSS px, within the native limits.
export const sizeReport = (h: number) => Math.min(LAUNCHER_MAX_H, Math.max(LAUNCHER_MIN_H, Math.ceil(Number(h) || 0)));

// isThenable: an item's run() started something async (lib/palette.ts PalItem.run).
export const isThenable = (v: unknown): v is PromiseLike<unknown> => !!v && typeof (v as PromiseLike<unknown>).then === 'function';
