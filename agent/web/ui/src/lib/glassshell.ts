// SPDX-License-Identifier: GPL-3.0-or-later
// The Windows glass shell (docs/SHELL.md, PROTOCOL 70): what GET|PUT /api/app/glass answers, and the words of
// Settings → Glass shell. No Svelte and no requests here (test/glassshell.test.ts).

export type GlassStyle = 'off' | 'float' | 'bar' | 'rail' | 'hub';
export type GlassRest = 'always' | 'small' | 'notch' | 'none' | 'clear';
export type Access = 'allowed' | 'denied' | 'unknown' | 'unavailable';

export interface GlassView {
  supported: boolean; reason: string;
  style: GlassStyle; rest: GlassRest; hideTaskbar: boolean; light: boolean; takeKeys: boolean;
  running: boolean; error: string;
  hotkey: string; hotkeyError: string;
  notices: Access;
  speed: GlassSpeed | null; // while it runs
}
// How fast the shell is on this PC, from its own record (core.PerfReport).
export interface GlassSpeed { openings: number; opensInMs: number; missedPercent: number; stuttered: number; slow: boolean; slowMs: number; cause: string; glass: string; glassWhy: string }
export type GlassPatch = Partial<Pick<GlassView, 'style' | 'rest' | 'hideTaskbar' | 'light' | 'takeKeys'>>;

export const GLASS_STYLES: { id: GlassStyle; name: string; about: string }[] = [
  { id: 'off', name: 'Off', about: 'Windows’ own taskbar, and the island as it is now.' },
  { id: 'float', name: 'A Float', about: 'A small handle at the bottom brings search, apps and status.' },
  { id: 'bar', name: 'B Bar and island', about: 'A handle at the top brings three tabs: your apps, the island and status.' },
  { id: 'rail', name: 'C Rail and sidecar', about: 'A handle on the left brings your apps. Clock, music and more on the right.' },
  { id: 'hub', name: 'D Nothing, then the hub', about: 'A small handle at the bottom opens everything at once.' },
];

// What a style shows while nobody uses it. The agent's default comes first and is the one to recommend; what was saved stays.
export const GLASS_RESTS: { id: GlassRest; name: string; about: string; recommended?: true }[] = [
  { id: 'clear', name: 'When there is room', about: 'All of it while no window is there, else a small handle.', recommended: true },
  { id: 'notch', name: 'A notch', about: 'A small handle at the edge.' },
  { id: 'small', name: 'Small', about: 'Grows when you point at it.' },
  { id: 'always', name: 'Always shown', about: 'All of it, over your windows.' },
  { id: 'none', name: 'Nothing', about: 'Point at the edge, or use a key.' },
];

const ACCESS: Access[] = ['allowed', 'denied', 'unknown', 'unavailable'];
const text = (v: unknown) => (typeof v === 'string' ? v : '');
const num = (v: unknown) => (typeof v === 'number' && Number.isFinite(v) ? v : 0);
const obj = (v: unknown) => (v && typeof v === 'object' ? v : {}) as Record<string, unknown>;
const list = (v: unknown) => (Array.isArray(v) ? v : []).map(obj);

function speedOf(v: unknown): GlassSpeed | null {
  if (!v || typeof v !== 'object') return null;
  const o = obj(v);
  return { openings: num(o.openings), opensInMs: num(o.opensInMs), missedPercent: num(o.missedPercent), stuttered: num(o.stuttered), slow: o.slow === true, slowMs: num(o.slowMs), cause: text(o.cause), glass: text(o.glass), glassWhy: text(o.glassWhy) };
}

// glassOf reads the agent's answer; null when it is none (an older Orbithread, an error page).
export function glassOf(r: unknown): GlassView | null {
  if (!r || typeof r !== 'object') return null;
  const o = r as Record<string, unknown>;
  if (typeof o.supported !== 'boolean') return null;
  return {
    supported: o.supported, reason: text(o.reason),
    style: GLASS_STYLES.find((s) => s.id === o.style)?.id ?? 'off', rest: GLASS_RESTS.find((s) => s.id === o.rest)?.id ?? 'notch',
    hideTaskbar: o.hideTaskbar !== false, light: o.light === true, takeKeys: o.takeKeys === true,
    running: o.running === true, error: text(o.error),
    hotkey: text(o.hotkey), hotkeyError: text(o.hotkeyError),
    notices: ACCESS.find((a) => a === o.notices) ?? 'unknown',
    speed: speedOf(o.speed),
  };
}

// savedLine: the toast after a change.
export function savedLine(p: GlassPatch): string {
  if (p.style) return p.style === 'off' ? 'Glass shell off' : `${GLASS_STYLES.find((s) => s.id === p.style)!.name} on`;
  if (p.rest) return { always: 'The shell is always shown', small: 'The shell stays small until you point at it', notch: 'The shell rests as a notch', none: 'Nothing shows until you call the shell', clear: 'The shell shows while no window is in its place' }[p.rest];
  if (p.hideTaskbar !== undefined) return p.hideTaskbar ? 'The Windows taskbar hides' : 'The Windows taskbar stays';
  if (p.light !== undefined) return p.light ? 'Lighter glass on' : 'Lighter glass off';
  return p.takeKeys ? 'The Win key opens the shell' : 'Windows has its keys back';
}

// keysLine says what the switch takes, for the style chosen: Alt+Tab goes to the hub only.
export const keysLine = (s: GlassStyle) => `${s === 'hub' ? 'Win alone and Win+Tab open the hub' : 'Win alone opens the shell’s launcher, Win+Tab all your windows'
}, Win+A the quick actions, Win+N notifications. Win+1 to 0 open your apps in the dock’s order. ${s === 'hub' ? 'In the hub, Alt+Tab switches windows' : 'Alt+Tab is only taken in D'}.`;

// restLine: what the choice does in the style chosen. No style takes room from the windows. D has only its handle to show or hide.
export const restLine = (s: GlassStyle, r: GlassRest) => (s === 'hub'
  ? 'D has only its handle: Nothing hides that too, the others show it.'
  : r === 'notch' ? 'Only the handle shows until you point at it, also on an empty desktop.'
    : 'Your windows keep the whole screen with all of them.');

// noticesLine says what the shell shows of Windows' own notifications. The Microsoft Store version can't read them, and
// no page of Windows' changes that.
export const noticesLine = (a: Access) => ({
  allowed: 'Shown in the shell.',
  denied: 'Windows doesn’t let Orbithread show them. Phone and agent notifications still come.',
  unknown: 'Windows asks you once when you turn the shell on.',
  unavailable: 'Not available in the Microsoft Store version. Phone and agent notifications still come.',
})[a];

// speedLine: how soon the shell opens here, null while it is off. warn: it is over its limits.
export function speedLine(v: GlassView): { text: string; warn: boolean } | null {
  const s = v.speed;
  if (!v.running || !s) return null;
  const missed = Math.round(s.missedPercent);
  const cause = s.cause ? ` ${s.cause[0].toUpperCase()}${s.cause.slice(1)}.` : '';
  if (s.slow && !s.slowMs) return { text: `Stutters on this PC: ${s.stuttered} of ${s.openings} openings.${cause}`, warn: true };
  if (!s.slow && !s.opensInMs) return { text: 'How fast it opens shows here after you have used it.', warn: false };
  if (s.slow) return { text: `Slow on this PC: about ${Math.round(s.slowMs)} ms${missed ? `, ${missed} % of the frames missing` : ''}.${cause}`, warn: true };
  return { text: `Opens in about ${Math.round(s.opensInMs)} ms on this PC${missed ? `, ${missed} % of the frames missing` : ''}`, warn: false };
}

// glassLine: which glass is in use, and why it isn't the full one.
export function glassLine(s: GlassSpeed): string {
  if (s.glass === 'tint') return `Tinted glass without blur: ${s.glassWhy}.`;
  if (s.glass === 'opaque') return `Solid glass: ${s.glassWhy}.`;
  return 'Blurred glass.';
}

// perfText is the shell's record (GET /api/app/glass/perf) as text to paste to support. It has times, counts and what this PC is.
export function perfText(r: unknown): string {
  const o = obj(r), a = obj(o.around), all = obj(o.all);
  const ms = (v: unknown) => `${num(v)} ms`;
  const phases = (v: unknown) => Object.entries(obj(v)).sort((x, y) => num(y[1]) - num(x[1])).slice(0, 4).map(([k, n]) => `${k} ${num(n)}`).join(', ');
  const out = [
    'Orbithread glass shell, its own speed',
    `${text(o.since)} to ${text(o.at)}`,
    `Opens in ${ms(o.opensInMs)} (${num(o.openings)} openings), ${num(o.missedPercent)} % of the frames missing${o.slow === true ? `, SLOW: ${num(o.slowMs) ? ms(o.slowMs) : `${num(o.stuttered)} stuttered`}, ${text(o.phase)}` : ''}`,
    `Processor: ${text(a.cpu)}, ${num(a.cores)} threads`,
    `Graphics: ${(Array.isArray(a.graphics) ? a.graphics : []).map(text).join(', ')}; the desktop: ${text(a.draws)}`,
    `Screen: ${text(a.screen)} at ${num(a.scalePercent)} %, ${num(a.hz)} Hz, ${num(a.screens)} in all`,
    `Power: ${text(a.power)}, ${text(a.powerMode)}${a.energySaver === true ? ', energy saver on' : ''}`,
    `Windows: transparency ${a.transparencyEffects === false ? 'off' : 'on'}, animations ${a.animationEffects === false ? 'off' : 'on'}`,
    `Shell: ${text(a.style)}, at rest ${text(a.rest)}, glass ${text(a.glass)} (${text(a.glassWhy)}), drawn by ${text(a.raster)}, Win key ${a.takeKeys === true ? 'on' : 'off'}`,
    `Memory: ${num(a.memoryMB)} MB, heap ${num(a.heapMB)} MB`,
  ];
  if (text(a.throttled)) out.push(`Slowed down for a test: ${text(a.throttled)}`);
  out.push('', 'What | count | first frame, 95 % | stands, 95 % | all drawn, 95 % | longest stall | frames missed | longest frame, 95 % | never stood');
  for (const k of [{ ...all, kind: 'all' }, ...list(o.kinds)] as Record<string, unknown>[])
    out.push(`${text(k.kind)} | ${num(k.count)} | ${ms(k.firstP95Ms)} | ${ms(k.restP95Ms)} | ${ms(k.wholeP95Ms)} | ${ms(k.stallMaxMs)} | ${num(k.missedPercent)} % | ${ms(k.longestFrameP95Ms)} | ${num(k.unfinished)}`);
  const stalls = list(o.stalls);
  if (stalls.length) out.push('', `Stalls over 16 ms: ${num(o.stallCount)}, the longest:`);
  for (const s of stalls) out.push(`${text(s.at)} ${text(s.turn)}: ${ms(s.ms)} (${ms(s.cpuMs)} of work), ${phases(s.phasesMs)}${s.gc === true ? ', garbage collection' : ''}`);
  const calls = Object.entries(obj(o.calls));
  if (calls.length) out.push('', 'Calls | count | half within | 95 % within | longest');
  for (const [k, c] of calls) { const x = obj(c); out.push(`${k} | ${num(x.count)} | ${ms(x.p50Ms)} | ${ms(x.p95Ms)} | ${ms(x.worstMs)}`); }
  const mins = list(o.minutes).slice(0, 10);
  if (mins.length) out.push('', 'Minute | changes | without any difference | pictures made | of them the same');
  for (const m of mins) out.push(`${text(m.at)} | ${num(m.changed)} | ${num(m.changedNothing)} | ${num(m.updates)} | ${num(m.same)}`);
  const last = list(o.interactions).slice(0, 40);
  if (last.length) out.push('', 'The latest:');
  for (const i of last) out.push(`${text(i.at)} ${[text(i.kind), text(i.what)].filter(Boolean).join(' ')} by ${text(i.by)}: ${text(i.kind) === 'act' ? `took ${ms(i.actMs)}` : `first ${ms(i.firstMs)}, ${num(i.unfinishedMs) ? `unfinished after ${ms(i.unfinishedMs)}` : `stands ${ms(i.restMs)}, all ${ms(i.wholeMs)}`}, stall ${ms(i.stallMs)}, missed ${num(i.missed)} of ${num(i.frames) + num(i.missed)}, longest frame ${ms(i.longestFrameMs)}`}${phases(i.phasesMs) ? ` (${phases(i.phasesMs)})` : ''}`);
  return out.join('\n');
}
