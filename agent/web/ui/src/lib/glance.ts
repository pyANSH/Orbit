// SPDX-License-Identifier: GPL-3.0-or-later
// What the top of the board says ("Right now", "At a glance", "Needs you"): one headline chosen from the state, most
// pressing first, the other things that need you, and what is only worth knowing. The computer's sibling of the
// phone's HomeGlance (android HomeGlance.kt): same rules where the facts are the same (what counts as low, who is
// left behind, accessories and this computer don't count as "offline" news). Every input is data the window already
// has; nothing here asks the agent for more. Pure; covered by test/glance.test.ts.
import { batteryState, orderDevices, playingList } from './core';
import { ago, can, clock, isAcc, isFindHub, isSelf, leftBehind, nameOf, pendingParts } from './devices';
import { comingUp } from './rules';
import type { Call, Device, Upcoming } from './types';

/** A battery at or under this (and not charging) is worth a line under "Needs you" (the phone's HomeGlance.LOW_BATTERY). */
export const LOW_BATTERY = 15;
/** A routine that ran this recently is news; one that failed stays up longer. */
export const RAN_MIN = 15, FAILED_MIN = 60;
/** A routine this close is "coming up". */
export const NEXT_MIN = 60;
/** At most this many "worth knowing" lines beside the headline. */
export const NOTES_MAX = 3;

/** urgent: someone is waiting for you (a call, a question); bad / warn: something is wrong or about to be; good; info; quiet: nothing to say yet. */
export type Tone = 'urgent' | 'bad' | 'warn' | 'good' | 'info' | 'quiet';
export type GlanceKind = 'loading' | 'call' | 'question' | 'pending' | 'left' | 'battery' | 'failed' | 'ran' | 'next' | 'playing' | 'first' | 'status';
/** What a button does: lib/glanceact.svelte.ts runs it (lib/glance.ts only names it). arg: a device id, a message id, a rule id or a link. */
export type ActId = 'answer' | 'decline' | 'hangup' | 'ask' | 'cancel' | 'map' | 'open' | 'rule' | 'media' | 'player' | 'pair' | 'wake';
export interface GlanceAct { id: ActId; label: string; icon: string; arg: string }

/**
 * One thing the glance can say. label: the small word over it ("Left behind"); lead + rest: the sentence, its
 * subject first ("realme Buds Air" + "left behind 2 h ago"); detail: one more line; acts: its buttons, the main one first.
 */
export interface GlanceItem {
  key: string; kind: GlanceKind; tone: Tone; icon: string; label: string; lead: string; rest: string; detail: string; acts: GlanceAct[];
  device?: string; // the device it is about, for "Open"
}

export interface Question { id: string; agent: string; title: string; expires?: string }
export interface RunNews { name: string; what: string; time: string; failed: string; rule: string }

export interface GlanceInput {
  now: number; loaded: boolean; selfId: string; devices: Device[];
  calls?: Call[]; // live calls, with the phone's name
  questions?: Question[]; // agent questions waiting for an answer
  runs?: RunNews[]; // routines that ran, newest first
  upcoming?: Upcoming[]; // routines about to run on this computer
}

export interface Glance {
  head: GlanceItem; // the headline
  needs: GlanceItem[]; // everything else that needs you, most pressing first
  notes: GlanceItem[]; // worth knowing, not pressing (at most NOTES_MAX)
  count: number; // how many things need you, the headline included
}

/** What was left behind, wherever the glance put it (the board shows these above its cards). */
export const leftItems = (g: Glance): GlanceItem[] => [g.head, ...g.needs].filter((i) => i.kind === 'left');

/** Morning until noon, afternoon until six, evening after (a 2 a.m. "Good night" reads like a goodbye). */
export const greeting = (hour: number) => (hour >= 5 && hour < 12 ? 'Good morning' : hour >= 12 && hour < 18 ? 'Good afternoon' : 'Good evening');

const act = (id: ActId, label: string, icon: string, arg = ''): GlanceAct => ({ id, label, icon, arg });
const here = (d: Device) => d.online === true && d.connected !== false;
const visible = (devs: Device[]) => (Array.isArray(devs) ? devs : []).filter((d) => d && typeof d === 'object' && d.id != null && !d.hidden);

/** The devices that count for "n of m online": Orbit's own top-level ones but this computer (accessories and plain Tailscale peers don't). */
export function others(devs: Device[], selfId: string): Device[] {
  const g = orderDevices(visible(devs), selfId);
  return [...g.online, ...g.offline].filter((d: Device) => !isSelf(d, selfId) && !isAcc(d));
}

/** d's battery level when it is low enough to mention, else null (not this computer, here, not charging, not left behind). */
export function lowBattery(d: Device, selfId: string, lost: Set<string>): number | null {
  const st = batteryState(d.battery);
  if (!st || isSelf(d, selfId) || !here(d) || lost.has(d.id)) return null;
  const idle = st.s === 'crit' || st.s === 'low' || st.s === 'ok'; // not charging, not plugged in
  return idle && st.lv >= 1 && st.lv <= LOW_BATTERY ? st.lv : null;
}

/** The device with the least battery that is here and not charging (accessories too, not this computer); null when none reports one. */
export function lowestBattery(devs: Device[], selfId: string): { d: Device; level: number } | null {
  let best: { d: Device; level: number } | null = null;
  for (const d of visible(devs)) {
    const st = batteryState(d.battery);
    if (!st || isSelf(d, selfId) || !here(d) || st.s === 'charging' || st.s === 'full' || st.s === 'plugged') continue;
    if (!best || st.lv < best.level) best = { d, level: st.lv };
  }
  return best;
}

const names = (list: Device[]) => (list.length === 1 ? nameOf(list[0]) : list.length === 2 ? `${nameOf(list[0])} and ${nameOf(list[1])}` : `${list.length} devices`);

/** The line that is always true: who is online. The headline when nothing else is worth saying. */
export function statusItem(i: Pick<GlanceInput, 'loaded' | 'devices' | 'selfId' | 'now'>): GlanceItem {
  const base = { key: 'status', kind: 'status' as GlanceKind, icon: 'orbit', rest: '', detail: '', acts: [] as GlanceAct[] };
  if (!i.loaded) return { ...base, key: 'loading', kind: 'loading', tone: 'quiet', label: '', lead: 'Checking your devices…' };
  const list = others(i.devices, i.selfId), self = visible(i.devices).find((d) => isSelf(d, i.selfId));
  if (!list.length) {
    return {
      ...base, key: 'first', kind: 'first', tone: 'info', icon: 'qr', label: 'Getting started', lead: `Only ${self ? nameOf(self) : 'this computer'}`, rest: 'so far',
      detail: 'Pair your phone to ring it, see its battery and send it files. Pair your other computers to wake and lock them from here.',
      acts: [act('pair', 'Add a phone', 'qr')],
    };
  }
  const off = list.filter((d) => d.online !== true), on = list.length - off.length;
  const wake = off.find((d) => can(d, 'wake', i.selfId));
  if (!off.length) {
    return list.length === 1
      ? { ...base, tone: 'good', label: 'All good', lead: nameOf(list[0]), rest: 'is online' }
      : { ...base, tone: 'good', label: 'All good', lead: 'All your devices', rest: 'are online' };
  }
  const acts = wake ? [act('wake', `Wake ${nameOf(wake)}`, 'wake', wake.id)] : [];
  if (!on) {
    return list.length === 1
      ? { ...base, tone: 'warn', icon: 'wifi_off', label: 'Offline', lead: nameOf(list[0]), rest: list[0].off === true ? 'is off' : 'is offline', detail: list[0].lastSeen ? `Seen ${ago(list[0].lastSeen, i.now)}` : '', acts, device: list[0].id }
      : { ...base, tone: 'warn', icon: 'wifi_off', label: 'Offline', lead: 'None of your devices', rest: 'answer', detail: `Only ${self ? nameOf(self) : 'this computer'} is online`, acts };
  }
  // who is not here, by name: the "n of m online" count is At a glance's alone (one place on the board)
  if (off.length === 1) {
    const d = off[0];
    return { ...base, tone: 'good', label: '', lead: nameOf(d), rest: d.off === true ? 'is off' : 'is offline',
      detail: d.lastSeen ? `Seen ${ago(d.lastSeen, i.now)}; the rest are online` : 'The rest are online', acts, device: d.id };
  }
  return { ...base, tone: 'good', label: '', lead: names(off), rest: 'are offline', detail: on === 1 ? `${nameOf(list.find(here) || list[0])} is online` : 'The rest are online', acts };
}

/** Everything the glance could say, in order: what needs you first (`needs`), then what is worth knowing (`notes`). */
export function glanceItems(i: GlanceInput): { needs: GlanceItem[]; notes: GlanceItem[] } {
  const devs = visible(i.devices), byId = new Map(devs.map((d) => [d.id, d]));
  const needs: GlanceItem[] = [], notes: GlanceItem[] = [];

  // a call rings, is on, or just ended (Home keeps an ended call for a moment: its card says so and offers Call back)
  for (const c of i.calls || []) {
    if (!c || !c.phoneId) continue;
    const who = c.name || c.number || 'Unknown caller', phone = c.phoneName || nameOf(byId.get(c.phoneId)) || 'your phone';
    const ringing = c.state === 'ringing', ended = c.state === 'ended';
    needs.push({
      key: `call:${c.phoneId}`, kind: 'call', tone: ended ? 'quiet' : 'urgent', icon: 'call', label: 'Call', lead: who,
      rest: ended ? 'hung up' : ringing ? (c.incoming === false ? 'is ringing' : 'is calling') : 'is on the line', detail: `On ${phone}`, device: c.phoneId,
      acts: ended ? [] : ringing && c.incoming !== false ? [act('answer', 'Answer on phone', 'call', c.phoneId), act('decline', 'Decline', 'call_end', c.phoneId)]
        : [act('hangup', 'Hang up', 'call_end', c.phoneId)],
    });
  }

  // agents asked something: the one that runs out first speaks for all
  const qs = [...(i.questions || [])].sort((a, b) => (Date.parse(a.expires || '') || Infinity) - (Date.parse(b.expires || '') || Infinity));
  if (qs.length) {
    const q = qs[0];
    needs.push({
      key: 'questions', kind: 'question', tone: 'urgent', icon: 'sparkles', label: 'Waiting for you',
      lead: qs.length === 1 ? q.agent || 'An agent' : `${qs.length} agent questions`, rest: qs.length === 1 ? 'is waiting for your answer' : 'are waiting for your answer',
      detail: q.title, acts: [act('ask', 'Answer', 'sparkles', q.id)],
    });
  }

  // a delayed shutdown / restart / sleep is about to run
  for (const d of devs) {
    const p = d.online ? pendingParts(d, i.now) : null;
    if (!p) continue;
    needs.push({
      key: `pending:${d.id}`, kind: 'pending', tone: 'warn', icon: 'timer', label: 'About to happen', lead: nameOf(d), rest: `${p.verb} in ${p.left}`,
      detail: `At ${p.clock}`, acts: [act('cancel', 'Cancel', 'close', d.id)], device: d.id,
    });
  }

  // an accessory dropped off its phone while the phone moved on
  const lost = new Set<string>();
  for (const d of devs) {
    if (!isAcc(d)) continue;
    const host = byId.get(d.parentId || ''), lb = leftBehind(d, i.now, host);
    if (!lb) continue;
    lost.add(d.id);
    const t = d.location?.time || d.lastConnected;
    needs.push({
      key: `left:${d.id}`, kind: 'left', tone: 'warn', icon: 'map_pin', label: 'Left behind', lead: nameOf(d), rest: lb.text.replace(/^L/, 'l'),
      detail: [host ? `Last with ${nameOf(host)}` : '', t ? `at ${clock(t, i.now)}` : ''].filter(Boolean).join(' ').replace(/^at /, 'At '),
      acts: [act('map', 'Show on map', 'map_pin', lb.map), act('open', 'Open', 'chevron_right', d.id)], device: d.id,
    });
  }

  // a battery elsewhere is nearly empty
  for (const d of devs) {
    const lv = isFindHub(d) ? null : lowBattery(d, i.selfId, lost);
    if (lv == null) continue;
    const host = isAcc(d) ? byId.get(d.parentId || '') : undefined;
    needs.push({
      key: `battery:${d.id}`, kind: 'battery', tone: lv < LOW_BATTERY ? 'bad' : 'warn', icon: 'battery_low', label: 'Low battery', lead: nameOf(d), rest: `is at ${lv}%`,
      detail: host ? `Not charging · with ${isSelf(host, i.selfId) ? 'this computer' : nameOf(host)}` : 'Not charging', acts: [act('open', 'Open', 'chevron_right', d.id)], device: d.id,
    });
  }

  // routines: one that didn't finish needs a look; one that just ran or is about to is worth knowing
  const runs = (i.runs || []).map((r) => ({ r, min: (i.now - Date.parse(r.time)) / 60e3 })).filter(({ min }) => Number.isFinite(min) && min > -1);
  const failed = runs.find(({ r, min }) => r.failed && min <= FAILED_MIN);
  if (failed) {
    needs.push({
      key: `failed:${failed.r.time}`, kind: 'failed', tone: 'warn', icon: 'alert', label: 'Routine', lead: failed.r.name, rest: 'didn’t finish',
      detail: failed.r.failed, acts: [act('rule', failed.r.rule ? 'Open routine' : 'Open routines', 'chevron_right', failed.r.rule)],
    });
  }
  const ran = runs.find(({ r, min }) => !r.failed && min <= RAN_MIN);
  if (ran) {
    notes.push({
      key: `ran:${ran.r.time}`, kind: 'ran', tone: 'info', icon: 'check_circle', label: 'Just ran', lead: ran.r.name, rest: 'just ran',
      detail: [ran.r.what, ago(ran.r.time, Math.max(i.now, Date.parse(ran.r.time)))].filter(Boolean).join(' · '),
      acts: [act('rule', ran.r.rule ? 'Open routine' : 'Open routines', 'chevron_right', ran.r.rule)],
    });
  }
  const next = comingUp(i.upcoming, i.now)[0], nextAt = next ? Math.min(...(i.upcoming || []).map((u) => Date.parse(u.at)).filter((t) => t > i.now)) : 0;
  if (next && (nextAt - i.now) / 60e3 <= NEXT_MIN) {
    notes.push({
      key: `next:${next.rule}:${next.what}`, kind: 'next', tone: 'info', icon: 'timer', label: 'Coming up', lead: next.what, rest: `in ${next.left}`,
      detail: [next.name, next.note].filter(Boolean).join(' · '), acts: [act('rule', 'Open routine', 'chevron_right', next.rule)],
    });
  }

  // what is playing
  const p = playingList<Device>(devs)[0], m = p?.media;
  if (p && m && m.state === 'playing' && (m.title || m.app)) {
    notes.push({
      key: `playing:${p.id}`, kind: 'playing', tone: 'info', icon: 'music', label: 'Now playing', lead: String(m.title || m.app), rest: `is playing on ${nameOf(p)}`,
      detail: [m.artist, m.title ? m.app : ''].filter(Boolean).join(' · '), acts: [act('media', 'Pause', 'pause', p.id), act('player', 'Open player', 'music', p.id)], device: p.id,
    });
  }
  return { needs, notes };
}

/** glance: the headline (what needs you first, else what is worth knowing, else who is online) and the rest. */
export function glance(i: GlanceInput): Glance {
  const status = statusItem(i);
  if (!i.loaded) return { head: status, needs: [], notes: [], count: 0 };
  const { needs, notes } = glanceItems(i);
  // the first run and "nothing answers" speak before the small talk: what just ran or plays matters less than
  // devices that are all gone (or not there yet)
  const first = status.kind === 'first', down = status.tone === 'warn';
  const head = needs[0] || (first || down ? status : notes[0]) || status;
  const restNotes = notes.filter((n) => n !== head);
  // who is online stays worth knowing while the headline talks about something else
  if (head !== status && !first && status.tone === 'warn') restNotes.unshift(status);
  return { head, needs: needs.filter((n) => n !== head), notes: restNotes.slice(0, NOTES_MAX), count: needs.length };
}

// ---- "At a glance": four numbers, each leading to what it counts ----
export interface Stats {
  online: { on: number; all: number; dots: boolean[] }; // this computer included; Home shows "n of m online" here only
  low: { id: string; name: string; level: number; tone: 'bad' | 'warn' | '' } | null;
  needs: number;
  next: { kind: 'next' | 'playing' | 'none'; value: string; label: string; arg: string };
}

export function stats(i: GlanceInput, needs: number): Stats {
  const g = orderDevices(visible(i.devices), i.selfId);
  const dots = [...g.online.map(() => true), ...g.offline.map(() => false)];
  const low = lowestBattery(i.devices, i.selfId);
  const up = comingUp(i.upcoming, i.now)[0];
  const p = playingList<Device>(visible(i.devices))[0];
  const next: Stats['next'] = up ? { kind: 'next', value: up.left, label: up.what, arg: up.rule }
    : p?.media?.state === 'playing' && (p.media.title || p.media.app) ? { kind: 'playing', value: String(p.media.title || p.media.app), label: `Playing on ${nameOf(p)}`, arg: p.id }
      : { kind: 'none', value: '', label: 'Nothing planned', arg: '' };
  return {
    online: { on: g.online.length, all: dots.length, dots },
    low: low ? { id: low.d.id, name: nameOf(low.d), level: low.level, tone: low.level < LOW_BATTERY ? 'bad' : low.level <= 30 ? 'warn' : '' } : null,
    needs, next,
  };
}

/** "6 devices · 2 offline · Buds at 12%": the whole list in one line (the battery only when it is low enough to warn about). */
export function devicesLine(devs: Device[], selfId: string): string {
  const all = visible(devs).filter((d) => !(d.source === 'tailscale' && !d.agent && !isSelf(d, selfId)));
  if (!all.length) return 'No devices yet';
  const off = all.filter((d) => !here(d) && !isFindHub(d)).length, low = lowestBattery(all, selfId);
  return [all.length === 1 ? '1 device' : `${all.length} devices`, off ? `${off} offline` : '', low && low.level <= 30 ? `${nameOf(low.d)} at ${low.level}%` : ''].filter(Boolean).join(' · ');
}
