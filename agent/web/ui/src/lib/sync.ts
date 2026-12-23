// SPDX-License-Identifier: GPL-3.0-or-later
// Media island + cross-device sync settings (docs/SYNC.md 1, 3, 4): normalising the config the agent sends,
// snooze times and texts, and the per-device notes Settings shows. Pure functions — tested in test/sync.test.ts.
import type { Config, Device, Island, IslandLayout, IslandWidth, Opening, RingPlace, Side, SyncFlags } from './types';

const isObj = (v: unknown): v is Record<string, any> => !!v && typeof v === 'object' && !Array.isArray(v);

// FOREVER is "until I turn it back on" (config.IslandForever on the agent).
export const FOREVER = '9999-01-01T00:00:00Z';

// islandOf: the island settings with defaults (island on, this PC included, quiet island 2a: tuck away after 10 s,
// calls stay open, bar + edge reveal + pop-up on) for an agent that predates them.
export function islandOf(cfg: Config): Island {
  const i = isObj(cfg.island) ? cfg.island : {};
  const pos = isObj(i.pos) && typeof i.pos.x === 'number' && typeof i.pos.y === 'number'
    ? { monitor: String(i.pos.monitor || ''), x: i.pos.x, y: i.pos.y } : null;
  return {
    media: i.media !== false,
    thisPc: i.thisPc !== false,
    snoozeUntil: typeof i.snoozeUntil === 'string' && !Number.isNaN(Date.parse(i.snoozeUntil)) ? i.snoozeUntil : null,
    snoozedDevices: Array.isArray(i.snoozedDevices) ? i.snoozedDevices.filter((d: unknown) => typeof d === 'string') : [],
    pos,
    hideAfter: secs(i.hideAfter, 3, 10),
    callHideAfter: secs(i.callHideAfter, 5, 0),
    bar: i.bar !== false,
    reveal: i.reveal !== false,
    popUp: i.popUp !== false,
    shortcuts: i.shortcuts !== false,
    opening: openingOf(i.opening),
    side: sideOf(i.side),
    width: widthOf(i.width),
    inShare: i.inShare === true,
    timerPill: i.timerPill !== false,
    layout: layoutOf(i.layout),
    design: typeof i.design === 'string' && /^[a-z]+$/.test(i.design) ? i.design : layoutOf(i.layout), // an older agent: its layout
    showTime: i.showTime === true,
    showDate: i.showDate === true,
    batteryRing: i.batteryRing !== false,
    batteryRingAt: i.batteryRingAt === 'island' ? 'island' : 'taskbar', // the taskbar by default (4.9)
    floatShortcuts: i.floatShortcuts !== false,
    floatStatus: i.floatStatus !== false,
    listenButtons: i.listenButtons !== false,
    answerStay: i.answerStay === 'closed' ? 'closed' : 'read', // an older agent: as long as they take to read
    // the look's choices (SYNC 2f); an older agent has none: 5.0's defaults
    rest: pick(i.rest, ['notch', 'pill', 'line', 'hidden'], 'notch'),
    player: pick(i.player, ['compact', 'card', 'wide', 'cover'], 'card'),
    shortcutStyle: i.shortcutStyle === 'tiles' ? 'tiles' : 'icons',
    background: pick(i.background, ['art', 'dark', 'light', 'system', 'glass'], 'art'),
    outline: pick(i.outline, ['none', 'thin', 'accent', 'glow'], 'thin'),
    corners: pick(i.corners, ['round', 'soft', 'square'], 'round'),
    accent: typeof i.accent === 'string' && /^#[0-9a-fA-F]{6}$/.test(i.accent) ? i.accent.toLowerCase() : '',
  };
}

// pick is v when it is one of vals, else d.
const pick = (v: unknown, vals: string[], d: string): string => (typeof v === 'string' && vals.includes(v) ? v : d);

// OPENINGS are the Mac Island's opening styles (island.opening, config.Openings on the agent); Swell is the default.
export const OPENINGS: readonly Opening[] = ['classic', 'swell', 'bouncy', 'snappy'];
const openingOf = (v: unknown): Opening => (OPENINGS.includes(v as Opening) ? (v as Opening) : 'swell');

// SIDES are where on the top edge the Mac Island can sit (island.side, config.Sides on the agent); the centre is the
// default (the notch, where there is one).
export const SIDES: readonly Side[] = ['center', 'left', 'right'];
const sideOf = (v: unknown): Side => (SIDES.includes(v as Side) ? (v as Side) : 'center');

// WIDTHS are how wide the open island can be (island.width, config.Widths on the agent); Normal is the default.
export const WIDTHS: readonly IslandWidth[] = ['normal', 'wide', 'wider'];
const widthOf = (v: unknown): IslandWidth => (WIDTHS.includes(v as IslandWidth) ? (v as IslandWidth) : 'normal');

// LAYOUTS are how the Windows island can be built (island.layout, config.Layouts on the agent; each design builds on
// one, SYNC 2f); Minimal is the default.
export const LAYOUTS: readonly IslandLayout[] = ['minimal', 'compact', 'classic'];
const layoutOf = (v: unknown): IslandLayout => (LAYOUTS.includes(v as IslandLayout) ? (v as IslandLayout) : 'minimal');

// secs: an island timeout — 0 or min..60 s, anything else the default.
const secs = (v: unknown, min: number, def: number) =>
  typeof v === 'number' && (v === 0 || (Number.isInteger(v) && v >= min && v <= 60)) ? v : def;

// syncOf: both sync switches, off unless the agent says on.
export function syncOf(cfg: Config): SyncFlags {
  const s = isObj(cfg.sync) ? cfg.sync : {};
  return { media: s.media === true, dnd: s.dnd === true };
}

export type SnoozeKind = '1h' | 'tomorrow' | 'forever';

// snoozeUntil: the end of a snooze started at now — 1 h, tomorrow 07:00 local time, or until turned back on.
export function snoozeUntil(kind: SnoozeKind, now = new Date()): string {
  if (kind === 'forever') return FOREVER;
  if (kind === '1h') return new Date(now.getTime() + 3600_000).toISOString();
  const t = new Date(now.getFullYear(), now.getMonth(), now.getDate() + 1, 7, 0, 0, 0);
  return t.toISOString();
}

// dndOn: the device reports Do Not Disturb on.
export const dndOn = (d: Device) => d.dnd === true;

// dndLine: what a device view shows about Do Not Disturb ('' = nothing known).
export function dndLine(d: Device): string {
  if (typeof d.dnd !== 'boolean') return '';
  if (d.dnd && typeof d.dndFollowing === 'string' && d.dndFollowing) return `Do Not Disturb · following ${d.dndFollowing} (Orbithread stays quiet here)`;
  return d.dnd ? 'Do Not Disturb is on' : 'Do Not Disturb is off';
}
