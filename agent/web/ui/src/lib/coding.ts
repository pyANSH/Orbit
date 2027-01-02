// SPDX-License-Identifier: GPL-3.0-or-later
// Coding mode (feature "coding", PROTOCOL 53): a low-power profile for a PC that runs AI agents while nobody sits at
// it, a schedule that turns it on and off, and a watchdog for programs that burn power. The shapes GET /api/coding
// serves (agent/internal/codingmode, server/coding.go), the words the header chip, the shortcut and the palette use,
// and the checks the settings page runs before a save. Pure except the small API wrappers at the end: covered by
// test/coding.test.ts.
import { api, post } from './api';

// ---- what the agent sends ----

// Status.codingMode / Device.codingMode (only while the feature is on there).
export interface CodingStatus {
  on: boolean; source?: string; until?: string; schedule?: string; pausedUntil?: string; pausedBy?: string;
  watts?: number; costToday?: number; currency?: string; needsAdmin?: boolean;
  hand?: 'on' | 'off'; handUntil?: string; autoAt?: string; idleSince?: string; awaySince?: string; // PROTOCOL 53.2
}
export interface CodingWindow { name: string; start: string; end: string; days: string[] }
export interface CodingConfig {
  schedule: { mode: string; cheapWindows: CodingWindow[]; autoOnWhen: string; idleMinutes: number; exitWhenUserActive: boolean };
  profile: {
    powerSaver: boolean; keepAwake: boolean; screenOff: boolean; screenOffAfterMinutes: number; cpuBoost: string; cpuMaxPercent: number; elevate?: string;
    efficiencyMode: { enabled: boolean; apps: string[]; protect: string[] };
  };
  agents: { processNames: string[]; heavyRunPrompt: boolean };
  watchdog: {
    enabled: boolean; cpuPercent: number; gpuPercent: number; sustainedMinutes: number; onlyWhenAway: boolean; notify: string[];
    ignoreList: string[]; cpuFullLoadWatts: number;
    autoKill: {
      enabled: boolean; onlyInAutoMode: boolean; onlyWhenAway: boolean; throttleFirstMinutes: number; warningSeconds: number;
      graceSeconds: number; maxKillsPerHour: number; killOrphansOfProtected: boolean; neverKill: string[];
    };
  };
  nightSleep: { enabled: boolean; afterIdleMinutes: number; onlyWhenNoAgentRunning: boolean };
  meter: {
    enabled: boolean; source: string; tuya: { deviceId: string; localKey: string; ip: string; version: string };
    manualWatts: number; baselineWatts: number; ratePerUnit: number; cheapRatePerUnit: number; currency: string;
  };
}
// One change Coding mode makes (or made, or would make).
export interface CodingStep { id: string; name: string; detail?: string; status: 'ok' | 'failed' | 'skipped' | 'planned' | string; code?: string; message?: string }
export interface CodingHog {
  pid: number; createTime?: number; name: string; cpu: number; gpu: number; minutesOver: number; watts: number; parentPid?: number; parentName?: string;
  orphaned?: 'yes' | 'no' | 'unknown' | string; protected?: boolean; neverKill?: string; hard?: boolean; hog?: boolean; stage?: string; auto?: boolean;
  ends?: string; throttled?: boolean; result?: string; canRestart?: boolean;
}
// The power meter now: watts only from a reading under 2 minutes old; the saved local key never comes back (hasKey).
export interface CodingMeter {
  watts?: number; kwhToday: number; cheapKWhToday: number; costToday: number; currency: string; lastReading?: string; error?: string; hasKey: boolean;
  source?: 'computer' | 'tuya-local' | 'manual-watts' | string; // computer: what this computer reports about itself
}
export interface CodingView {
  config: CodingConfig; problems?: string[]; status: CodingStatus | null; reason: string; steps: CodingStep[]; hogs: CodingHog[];
  meter?: CodingMeter; os: string;
}
// GET /api/coding/meter/history: the PC's energy (30 days, 24 hours) and Coding mode's estimated saving against the
// baseline (the PC left alone without Coding mode: set by the user, or measured from idle hours; "" = not enough yet).
export interface MeterDay { day: string; kwh: number; cost: number; onH: number; onKWh: number; savedKWh: number; savedCost: number }
export interface MeterHour { at: string; kwh: number; onH: number; savedKWh: number }
export interface MeterHistory {
  currency: string; baselineWatts: number; baselineSource: 'set' | 'measured' | ''; idleHours: number; days: MeterDay[]; hours: MeterHour[];
  onWatts: number; month: { kwh: number; cost: number; savedKWh: number; savedCost: number }; projectedSavedCost: number;
}
export interface MeterTest { watts: number; volts?: number; amps?: number }
export interface CodingLogEntry { time: string; kind: string; text: string; steps?: CodingStep[]; hog?: CodingHog }

// ---- the status in words ----

const SYMBOL: Record<string, string> = { INR: '₹', USD: '$', EUR: '€', GBP: '£', JPY: '¥' };
// money: "₹11", "₹4.5", "CHF 3"
export function money(v: number, currency = 'INR'): string {
  const n = Math.abs(v) >= 10 ? String(Math.round(v)) : String(Math.round(v * 10) / 10);
  const s = SYMBOL[(currency || '').toUpperCase()];
  return s ? `${s}${n}` : `${(currency || '').toUpperCase()} ${n}`.trim();
}

// hm: an RFC 3339 time as the local "09:00" (24-hour, like the schedule), with the weekday when it isn't today.
export function hm(iso: string | undefined, now = Date.now()): string {
  if (!iso) return '';
  const t = new Date(iso);
  if (Number.isNaN(t.getTime())) return '';
  const s = `${String(t.getHours()).padStart(2, '0')}:${String(t.getMinutes()).padStart(2, '0')}`;
  return t.toDateString() === new Date(now).toDateString() || t.getTime() - now < 12 * 3600e3 ? s : `${t.toLocaleDateString('en-GB', { weekday: 'short' })} ${s}`;
}

const paused = (s: CodingStatus, now: number) => !!s.pausedUntil && Date.parse(s.pausedUntil) > now;

// codingChip: the coding chip in the bar, '' when it shows nothing (off and not paused):
// "Coding mode · auto · 96 W · ₹11 today", "Coding mode · until 09:00", "Coding mode · paused by Claude Code".
export function codingChip(s: CodingStatus | null | undefined, now = Date.now()): string {
  if (!s) return '';
  let what: string;
  if (paused(s, now) && !s.on) what = s.pausedBy ? `paused by ${s.pausedBy}` : `paused until ${hm(s.pausedUntil, now)}`;
  else if (!s.on) return '';
  else if (s.source === 'test') what = `test until ${hm(s.until, now)}`;
  else if (s.until) what = `until ${hm(s.until, now)}`;
  else if (s.source === 'auto') what = 'auto';
  else what = 'on';
  const meter = [typeof s.watts === 'number' && Number.isFinite(s.watts) ? `${Math.round(s.watts)} W` : '',
    typeof s.costToday === 'number' && Number.isFinite(s.costToday) ? `${money(s.costToday, s.currency || 'INR')} today` : ''].filter(Boolean);
  return ['Coding mode', what, ...meter].join(' · ');
}

// codingText: the shortcut's second line ('' = this PC has no Coding mode): "Off", "On · auto", "On until 09:00".
export function codingText(s: CodingStatus | null | undefined, has: boolean, now = Date.now()): string {
  if (!has) return '';
  if (!s) return 'Off';
  if (!s.on) return paused(s, now) ? `Paused until ${hm(s.pausedUntil, now)}` : 'Off';
  if (s.until) return `On until ${hm(s.until, now)}`;
  return s.source === 'auto' ? 'On · auto' : 'On';
}

// since: "12 min", "1 h 05 min" from an RFC 3339 start ('' if missing or ahead).
export function since(iso: string | undefined, now = Date.now()): string {
  const t = iso ? Date.parse(iso) : NaN;
  if (!Number.isFinite(t) || t > now) return '';
  const m = Math.floor((now - t) / 60000);
  return m < 60 ? `${m} min` : `${Math.floor(m / 60)} h ${String(m % 60).padStart(2, '0')} min`;
}

// presenceText: "No input for 12 min · away for 9 min", "No input for 3 min"; '' while in use.
export function presenceText(s: CodingStatus | null | undefined, now = Date.now()): string {
  if (!s) return '';
  const idle = since(s.idleSince, now), away = since(s.awaySince, now);
  return [idle && `No input for ${idle}`, away && `away for ${away}`].filter(Boolean).join(' · ');
}

// autoText: "Turns on by itself in 4:59" while auto is about to; "Off by hand until 09:00: auto waits" during a hand
// choice under the auto schedule; '' otherwise.
export function autoText(s: CodingStatus | null | undefined, now = Date.now()): string {
  if (!s || s.on) return '';
  if (s.schedule === 'auto' && s.hand === 'off') return s.handUntil ? `Off by hand until ${hm(s.handUntil, now)}: auto waits` : 'Off by hand: auto waits';
  const at = s.autoAt ? Date.parse(s.autoAt) : NaN;
  if (!Number.isFinite(at) || at <= now) return '';
  const sec = Math.ceil((at - now) / 1000);
  return `Turns on by itself in ${Math.floor(sec / 60)}:${String(sec % 60).padStart(2, '0')}`;
}

export const backToAuto = () => post<{ status: CodingStatus }>('/api/coding/mode', { auto: true });

// ---- how long ----

// A choice of the on/off menu: minutes, until a clock time, or neither (until I turn it off).
export interface CodingFor { label: string; minutes?: number; until?: string }
export const CODING_FOR: CodingFor[] = [
  { label: '30 min', minutes: 30 }, { label: '1 hour', minutes: 60 }, { label: '2 hours', minutes: 120 },
  { label: 'Until 09:00', until: '09:00' }, { label: 'Until I turn it off' },
];
// actionBody: what POST /api/action gets besides the action for coding_on (value = minutes, until = "HH:MM").
export const actionBody = (f: Pick<CodingFor, 'minutes' | 'until'>): Record<string, unknown> =>
  (f.minutes ? { value: f.minutes } : f.until ? { until: f.until } : {});

// durLabel: 30 → "30 min", 60 → "1 hour", 90 → "1 h 30 min", 120 → "2 hours".
export function durLabel(min: number): string {
  const h = Math.floor(min / 60), m = min % 60;
  if (!h) return `${m} min`;
  if (!m) return h === 1 ? '1 hour' : `${h} hours`;
  return `${h} h ${m} min`;
}

// parseDuration: what someone types for how long, as minutes (1–1440), 0 when it isn't one: "2h", "2 hours",
// "30m", "30 min", "1h30", "1.5h", "90".
export function parseDuration(v: unknown): number {
  const s = String(v ?? '').trim().toLowerCase().replace(/\s+/g, ' ');
  if (!s) return 0;
  let m = /^(\d+(?:\.\d+)?) ?(?:h|hr|hrs|hour|hours)(?: ?(\d+) ?(?:m|min|mins|minutes?)?)?$/.exec(s);
  let n = 0;
  if (m) n = Math.round(parseFloat(m[1]) * 60) + (m[2] ? parseInt(m[2], 10) : 0);
  else if ((m = /^(\d+) ?(?:m|min|mins|minutes?)?$/.exec(s))) n = parseInt(m[1], 10);
  return n >= 1 && n <= 1440 ? n : 0;
}

// ---- the settings page: checks and clean values ----

export const DAY_IDS = ['mon', 'tue', 'wed', 'thu', 'fri', 'sat', 'sun'];
const DAY_NAME: Record<string, string> = { mon: 'Mon', tue: 'Tue', wed: 'Wed', thu: 'Thu', fri: 'Fri', sat: 'Sat', sun: 'Sun' };
export const dayName = (d: string) => DAY_NAME[d] || d;
export const validHHMM = (v: unknown) => /^([01]\d|2[0-3]):[0-5]\d$/.test(String(v ?? ''));

// daysText: "every day", "Mon–Fri", "weekends", "Mon, Wed".
export function daysText(days: string[]): string {
  const set = DAY_IDS.filter((d) => days.includes(d));
  const k = set.join(',');
  if (set.length === 7 || !set.length) return 'every day';
  if (k === 'mon,tue,wed,thu,fri') return 'Mon–Fri';
  if (k === 'sat,sun') return 'weekends';
  return set.map(dayName).join(', ');
}
// windowText: "09:00–17:00 · every day" (an end before the start runs past midnight: "22:00–06:00 next day").
export const windowText = (w: CodingWindow) => `${w.start}–${w.end}${w.end < w.start ? ' next day' : ''} · ${daysText(w.days)}`;

// toggleDay: a day chip tapped; the days stay in week order.
export const toggleDay = (days: string[], d: string) => DAY_IDS.filter((x) => (x === d ? !days.includes(x) : days.includes(x)));

// windowProblem: what to fix in a cheap window before it is saved, or ''.
export function windowProblem(w: CodingWindow): string {
  if (!validHHMM(w.start) || !validHHMM(w.end)) return 'Pick a start and an end time';
  if (w.start === w.end) return 'The start and the end can’t be the same';
  if (!w.days.length) return 'Pick at least one day';
  if (w.name.trim().length > 60) return 'Keep the name under 60 characters';
  return '';
}
// cleanWindow: what PUT /api/coding gets for a window.
export const cleanWindow = (w: CodingWindow): CodingWindow =>
  ({ name: w.name.trim().slice(0, 60), start: w.start, end: w.end, days: DAY_IDS.filter((d) => w.days.includes(d)) });
export const newWindow = (): CodingWindow => ({ name: '', start: '22:00', end: '06:00', days: [...DAY_IDS] });

export const MAX_PATTERNS = 100;
// patternProblem: why a program name can't go on a list, or '': "node.exe", "python*.exe" and "claude*" are fine.
export function patternProblem(p: string, list: string[]): string {
  const s = p.trim();
  if (!s) return 'Type a program name, like node.exe';
  if (s.length > 260 || /[/\\]/.test(s)) return 'Type the program’s name, not a folder';
  if (list.some((x) => x.toLowerCase() === s.toLowerCase())) return `${s} is on the list already`;
  if (list.length >= MAX_PATTERNS) return `The list holds ${MAX_PATTERNS} names`;
  return '';
}
// cleanPatterns: trimmed, no blanks, no folders, each once (case-insensitive), at most MAX_PATTERNS.
export function cleanPatterns(list: unknown): string[] {
  const out: string[] = [];
  for (const v of Array.isArray(list) ? list : []) {
    const s = typeof v === 'string' ? v.trim() : '';
    if (s && !patternProblem(s, out)) out.push(s);
  }
  return out;
}
// matchPattern: the agent's rule (codingmode.Match): case-insensitive, * and ?, "node" matches "node.exe".
export function matchPattern(pattern: string, exe: string): boolean {
  const p = pattern.trim().toLowerCase(), e = exe.toLowerCase();
  if (!p || !e) return false;
  const re = (x: string) => new RegExp(`^${x.replace(/[.+^${}()|[\]\\]/g, '\\$&').replace(/\*/g, '.*').replace(/\?/g, '.')}$`);
  return re(p).test(e) || (!p.endsWith('.exe') && e.endsWith('.exe') && re(p).test(e.slice(0, -4)));
}

// A number field's limits (the agent's codingmode.Validate): [min, max].
export const LIMITS = {
  idleMinutes: [1, 240], screenOffAfterMinutes: [0, 240], cpuMaxPercent: [30, 100], cpuPercent: [1, 100], gpuPercent: [1, 100],
  sustainedMinutes: [1, 240], cpuFullLoadWatts: [1, 2000], throttleFirstMinutes: [1, 60], warningSeconds: [10, 600], graceSeconds: [1, 120],
  maxKillsPerHour: [0, 20], afterIdleMinutes: [1, 720], manualWatts: [0, 5000], baselineWatts: [0, 5000], ratePerUnit: [0, 1000], cheapRatePerUnit: [0, 1000],
} as const;
export type LimitKey = keyof typeof LIMITS;
// numberIn: a typed number within its limits, or null when it isn't one (the field shows its limits).
export function numberIn(v: unknown, key: LimitKey, int = true): number | null {
  const n = typeof v === 'number' ? v : parseFloat(String(v ?? '').trim());
  if (!Number.isFinite(n)) return null;
  const x = int ? Math.round(n) : Math.round(n * 100) / 100;
  const [lo, hi] = LIMITS[key];
  return x >= lo && x <= hi ? x : null;
}
export const limitText = (key: LimitKey) => `${LIMITS[key][0]}–${LIMITS[key][1]}`;

// The schedule's words.
export const MODES: [string, string, string][] = [
  ['auto', 'Automatic', 'Turns on by itself when the rules below are met, and off when you come back.'],
  ['manual', 'By hand', 'Only when you turn it on, from the board, the tray, the island or a phone.'],
  ['off', 'Off', 'The schedule is off. You can still turn it on by hand.'],
];
export const AUTO_ON: [string, string][] = [
  ['outsideCheapWindowsAndIdle', 'Outside cheap hours, once the PC is idle'],
  ['outsideCheapWindows', 'Outside cheap hours'],
  ['idleOnly', 'Whenever the PC is idle'],
];
export const BOOSTS: [string, string][] = [['off', 'Off'], ['efficient', 'Efficient'], ['on', 'On']];
export const METER_SOURCES: [string, string][] = [['none', 'None'], ['tuya-local', 'Tuya plug on this network'], ['manual-watts', 'Fixed watts']];
export const TUYA_VERSIONS = ['3.3', '3.4'];

// meterLine: "96 W · 1.24 kWh today · ₹18" (no watts without a fresh reading)
export function meterLine(m: CodingMeter | undefined): string {
  if (!m) return '';
  const kwh = Number.isFinite(m.kwhToday) ? m.kwhToday : 0;
  return [typeof m.watts === 'number' && Number.isFinite(m.watts) ? `${Math.round(m.watts)} W` : '',
    `${kwh < 10 ? kwh.toFixed(2) : kwh.toFixed(1)} kWh today`, money(m.costToday || 0, m.currency || 'INR')].filter(Boolean).join(' · ');
}

// problemText: one of the agent's problems ("schedule.idleMinutes: 0 isn't between 1 and 240; using 10") with the
// setting's name in place of its path.
const FIELD: Record<string, string> = {
  'schedule.mode': 'When it turns on', 'schedule.autoOnWhen': 'Turn on when', 'schedule.idleMinutes': 'Idle time', 'schedule.cheapWindows': 'Cheap hours',
  'profile.screenOffAfterMinutes': 'Screen off after', 'profile.cpuBoost': 'CPU boost', 'profile.cpuMaxPercent': 'Highest CPU speed',
  'profile.efficiencyMode.apps': 'Apps to slow down', 'profile.efficiencyMode.protect': 'Never slow down', 'agents.processNames': 'Agent programs',
  'watchdog.cpuPercent': 'CPU limit', 'watchdog.gpuPercent': 'GPU limit', 'watchdog.sustainedMinutes': 'Minutes over the limit',
  'watchdog.cpuFullLoadWatts': 'Watts at full CPU load', 'watchdog.notify': 'Tell me on', 'watchdog.ignoreList': 'Ignored programs',
  'watchdog.autoKill.throttleFirstMinutes': 'Slow it down first for', 'watchdog.autoKill.warningSeconds': 'Warning time',
  'watchdog.autoKill.graceSeconds': 'Time to close', 'watchdog.autoKill.maxKillsPerHour': 'Closes per hour', 'watchdog.autoKill.neverKill': 'Never close',
  'nightSleep.afterIdleMinutes': 'Sleep after', 'meter.source': 'Power meter', 'meter.manualWatts': 'Watts', 'meter.baselineWatts': 'Without Coding mode', 'meter.ratePerUnit': 'Price per unit',
  'meter.cheapRatePerUnit': 'Cheap price per unit', 'meter.currency': 'Currency', 'meter.tuya': 'Smart plug', 'meter.tuya.version': 'Plug version',
};
export function problemText(p: string): string {
  const m = /^([\w.]+)(\[(\d+)\])?(\.[\w]+)?: (.*)$/.exec(p);
  if (!m) return p;
  const name = FIELD[m[1] + (m[4] || '')] || FIELD[m[1]] || m[1];
  return `${name}${m[3] !== undefined ? ` ${Number(m[3]) + 1}` : ''}: ${m[5]}`;
}

// ---- steps, hogs and the log ----

export const STEP_LABEL: Record<string, string> = { ok: 'Done', failed: 'Failed', skipped: 'Skipped', planned: 'Will change' };
export const stepIcon = (s: CodingStep) => (s.status === 'ok' ? 'check' : s.status === 'failed' ? 'alert' : s.status === 'planned' ? 'arrow_right' : 'close');
export const needsAdmin = (steps: CodingStep[]) => steps.some((s) => s.code === 'needs-admin');

// countdown: what's left until iso as "1:45" ('' when it's over or unknown).
export function countdown(iso: string | undefined, now = Date.now()): string {
  const t = iso ? Date.parse(iso) : NaN;
  if (!Number.isFinite(t) || t <= now) return '';
  const s = Math.ceil((t - now) / 1000);
  return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`;
}

// hogLine: "45% CPU · 12% GPU · 20 min over · about 29 W"
export function hogLine(h: CodingHog): string {
  return [`${Math.round(h.cpu)}% CPU`, h.gpu >= 1 ? `${Math.round(h.gpu)}% GPU` : '', h.minutesOver > 0 ? `${h.minutesOver} min over` : '',
    h.watts >= 1 ? `about ${Math.round(h.watts)} W` : ''].filter(Boolean).join(' · ');
}
// hogFrom: "started by cmd.exe" / "its parent is gone" (orphaned) / ''.
export function hogFrom(h: CodingHog): string {
  if (h.orphaned === 'yes') return h.parentName ? `left behind by ${h.parentName}` : 'left behind: what started it is gone';
  return h.parentName ? `started by ${h.parentName}` : '';
}

// hogButtons: what a row offers by its stage. The countdown: Keep · Always keep · Kill now. Closed: Restart it
// (when its command line was saved). Never killed: no Kill.
export type HogBtn = 'throttle' | 'kill' | 'killtree' | 'ignore' | 'alwaysignore' | 'keep' | 'alwayskeep' | 'killnow' | 'restart';
export function hogButtons(h: CodingHog): HogBtn[] {
  switch (h.stage) {
    case 'warning': return h.hard ? ['keep', 'alwayskeep'] : ['keep', 'alwayskeep', 'killnow'];
    case 'closing': return [];
    case 'killed': return h.canRestart ? ['restart'] : [];
    case 'failed': return h.hard ? ['ignore'] : ['kill', 'ignore'];
    case 'kept': case 'ignored': return [];
  }
  const out: HogBtn[] = [];
  if (!h.throttled) out.push('throttle');
  if (!h.hard) out.push('kill', 'killtree');
  out.push('ignore', 'alwaysignore');
  return out;
}
// hogStage: a row's state in words ('' while it just shows): "Closing in 1:45", "Slowed down", "Closed".
export function hogStage(h: CodingHog, now = Date.now()): string {
  switch (h.stage) {
    case 'warning': { const t = countdown(h.ends, now); return t ? `Closing in ${t}` : 'Closing…'; }
    case 'closing': return 'Closing…';
    case 'killed': return h.result || 'Closed';
    case 'failed': return h.result || 'Couldn’t close it';
    case 'throttled': return 'Slowed down';
    case 'resolved': return 'Back under the limits';
    case 'kept': return 'Kept';
    case 'ignored': return 'Ignored';
  }
  return h.throttled ? 'Slowed down' : '';
}
export const HOG_BTN: Record<HogBtn, string> = {
  throttle: 'Throttle', kill: 'Kill', killtree: 'Kill tree', ignore: 'Ignore', alwaysignore: 'Always ignore', keep: 'Keep', alwayskeep: 'Always keep', killnow: 'Kill now', restart: 'Restart it',
};
// The path segment POST /api/coding/hogs/{pid}/{action} takes: Kill now is a confirmed kill.
export const hogAction = (b: HogBtn) => (b === 'killnow' ? 'kill' : b);
export const hogConfirm = (b: HogBtn) => b === 'kill' || b === 'killnow' || b === 'killtree';

const KIND_ICON: Record<string, string> = {
  enter: 'leaf', exit: 'power', recover: 'restart', manual: 'pointer', test: 'timer', pause: 'pause', efficiency: 'gauge', throttle: 'gauge',
  warn: 'alert', resolved: 'check', kill: 'close', restart: 'restart', sleep: 'sleep', settings: 'settings',
};
export const logIcon = (k: string) => KIND_ICON[k] || 'clock';

// ---- the API (this PC only) ----

export const getCoding = () => api<CodingView>('/api/coding');
export const putCoding = (patch: Record<string, unknown>) => api<CodingView>('/api/coding', { method: 'PUT', body: patch });
export const resetCoding = () => putCoding({ reset: true });
export const testCoding = () => post<{ steps: CodingStep[]; until: string; on: boolean }>('/api/coding/test', {});
export const meterHistory = () => api<MeterHistory>('/api/coding/meter/history');
// kwhText: "0.42 kWh", "12.3 kWh", "124 kWh"
export const kwhText = (v: number) => `${!Number.isFinite(v) ? '0' : v < 10 ? v.toFixed(2) : v < 100 ? v.toFixed(1) : Math.round(v)} kWh`;
export const testMeter = (meter: Record<string, unknown>) => post<MeterTest>('/api/coding/meter/test', meter, { timeout: 15000 });
export const dryRunCoding = () => api<{ steps: CodingStep[] }>('/api/coding/dryrun');
export const codingLog = (n = 20) => api<{ entries: CodingLogEntry[] }>(`/api/coding/log?n=${n}`);
export const codingHogs = () => api<{ hogs: CodingHog[] }>('/api/coding/hogs');
export const hogDo = (pid: number, b: HogBtn) =>
  post<{ ok: boolean; hog?: CodingHog }>(`/api/coding/hogs/${pid}/${hogAction(b)}`, hogConfirm(b) ? { confirm: true } : {});
