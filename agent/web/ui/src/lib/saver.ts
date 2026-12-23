// SPDX-License-Identifier: GPL-3.0-or-later
// Orbit power saver (PROTOCOL 18): Orbit's own low-resource mode, read from this PC's status (orbitSaver). While it is
// on the dashboard goes easy too: no seconds on any clock, reduced motion forced, no blur, polling and refresh
// SLOW times less often, the media visualizer and cover art paused, the control screen's clock a still face. The
// pure parts are here; the live state is lib/saver.svelte.ts.
import type { Device } from './types';

// SLOW: how many times longer the dashboard's polls and refresh timers wait while the mode is on.
export const SLOW = 4;

// saverOf: the mode is on at d (only orbitSaver: an older PC's powerSaver was its power plan, not Orbit's mode).
export const saverOf = (d: Partial<Device> | null | undefined): boolean => d?.orbitSaver === true;

// saverHere: d has the switch (an older PC lists only power_saver_on, which is the same switch on a new one).
export const saverHere = (d: Partial<Device> | null | undefined): boolean => !!d?.actions?.includes('orbit_saver_on');

// slowMs: a poll's or a timer's interval, SLOW times longer while on.
export const slowMs = (ms: number, on: boolean): number => (on ? ms * SLOW : ms);

// noSeconds: Intl clock options without seconds while on.
export function noSeconds<T extends Intl.DateTimeFormatOptions>(o: T, on: boolean): T {
  if (!on || !('second' in o)) return o;
  const { second: _drop, ...rest } = o;
  return rest as T;
}

// tickMs: how often a clock's text changes: every second normally, once a minute while on (the clock shows no
// seconds then).
export const tickMs = (on: boolean): number => (on ? 60_000 : 1000);

// saverText: the shortcut's and the chip's second line.
export function saverText(d: Partial<Device> | null | undefined): string {
  if (!saverOf(d)) return 'Off';
  return d?.orbitSaverWhy === 'battery' ? 'On · low battery' : d?.orbitSaverWhy === 'system' ? 'On · with battery saver' : 'On · tap to turn off';
}

// What the mode pauses or slows, each on its own line (Settings → Orbit power saver). Every line is something the
// agent, the dashboard, the island or the phones really do.
export const SAVER_LIST: { id: string; icon: string; title: string; detail: string }[] = [
  { id: 'voice', icon: 'mic_off', title: 'Voice commands and the wake word', detail: 'Paused. The speech models are unloaded and none loads until it’s off.' },
  { id: 'dictation', icon: 'keyboard', title: 'Dictation and Ask Claude’s shortcut', detail: 'Paused with voice.' },
  { id: 'meetings', icon: 'mic', title: 'Meetings', detail: 'Recorded meetings keep recording their sound. Reading it, the notes and the screenshots wait until it’s off, also after a restart. A meeting that isn’t recorded doesn’t start.' },
  { id: 'meetshots', icon: 'image', title: 'Meeting screenshots', detail: 'One a minute instead of every 10 seconds.' },
  { id: 'shots', icon: 'phone', title: 'Screenshots to phones', detail: 'Screenshots taken here aren’t sent by themselves.' },
  { id: 'scans', icon: 'radar', title: 'Background scans', detail: 'Other devices, the battery, Bluetooth accessories, the walk-away lock and the power hog watchdog look less often.' },
  { id: 'clock', icon: 'timer', title: 'Clocks', detail: 'No seconds. The control screen shows a still clock that changes once a minute.' },
  { id: 'motion', icon: 'pause', title: 'Animations and blur', detail: 'Off on the dashboard and the island, as with reduced motion.' },
  { id: 'refresh', icon: 'refresh', title: 'Refresh', detail: `The dashboard checks for changes ${SLOW} times less often.` },
  { id: 'media', icon: 'music', title: 'Now playing', detail: 'No moving bars and no cover art.' },
  { id: 'views', icon: 'app_window', title: 'Hidden windows', detail: 'The tray flyout and the quick launcher are freed; a minimised Orbit window stops drawing.' },
  { id: 'phones', icon: 'phone', title: 'Phones', detail: 'Your phones see it’s on and go easy too: slower refresh, no animations.' },
];

// SCAN_LABEL names the agent's slowed scans (GET /api/saver scans).
export const SCAN_LABEL: Record<string, string> = {
  discovery: 'Other devices', battery: 'Battery', bluetooth: 'Bluetooth accessories', walkaway: 'Walk-away lock',
  hogs: 'Power hog watchdog', location: 'Location',
};

// every: "every 30 s", "every 2 min", "every hour".
export function everyText(sec: number): string {
  if (sec < 60) return `every ${sec} s`;
  if (sec < 3600) return `every ${Math.round(sec / 60)} min`;
  const h = Math.round(sec / 3600);
  return h === 1 ? 'every hour' : `every ${h} hours`;
}

// The agent's GET /api/saver.
export interface SaverView {
  on: boolean; why?: string; since?: string; autoBelow: number; hasBattery: boolean;
  waiting: { kind: string; title: string; at: string }[]; scans: { id: string; every: number; saver: number }[];
}

// normSaver: a view the page can trust (null for anything else).
export function normSaver(v: unknown): SaverView | null {
  if (!v || typeof v !== 'object') return null;
  const o = v as Record<string, unknown>;
  if (typeof o.on !== 'boolean') return null;
  const auto = Number(o.autoBelow);
  return {
    on: o.on, why: typeof o.why === 'string' ? o.why : undefined, since: typeof o.since === 'string' ? o.since : undefined,
    autoBelow: Number.isInteger(auto) && auto >= 0 && auto <= 80 ? auto : 0, hasBattery: o.hasBattery === true,
    waiting: Array.isArray(o.waiting) ? o.waiting.filter((w) => w && typeof w.title === 'string').slice(0, 50) : [],
    scans: Array.isArray(o.scans) ? o.scans.filter((s) => s && typeof s.id === 'string' && Number(s.every) > 0 && Number(s.saver) > 0) : [],
  };
}

// AUTO_LEVELS: the battery rule's choices (0 = off, the default).
export const AUTO_LEVELS = [0, 10, 15, 20, 30, 50];
