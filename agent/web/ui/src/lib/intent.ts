// SPDX-License-Identifier: GPL-3.0-or-later
// Plain sentences in the palette and Quick search (PROTOCOL 49.11): the agent reads "do not disturb",
// "put the desk to sleep in half an hour" or "lock my laptop" (GET /api/intent, agent package intent) and the palette
// shows what it understood as its top row, run the way its own rows run (lib/palette.ts: the same ids, so a row the
// terse search also found shows once). Text it doesn't understand can go to Ask Claude when that is on. Pure:
// reading the agent's answer and building the rows; covered by test/intent.test.ts. The live part (the debounced
// request, stale answers dropped) is in palette.svelte.ts.
import { humanDelay } from './core';
import { DELAYABLE, HOLD, KIND_LABEL, actIcon, can, isPhone, isSelf, metaLine, nameOf } from './devices';
import { devActions, type PalCtx, type PalItem } from './palette';
import type { Device } from './types';

export interface Intent {
  kind: string; text: string; action?: string; device?: string; delaySec?: number;
  minutes?: number; until?: string; // coding_on: for how long, or until "HH:MM"
  contact?: string; scene?: string;
}

// The agent's answer for one query (q: the query it answers, trimmed).
export interface IntentAnswer { q: string; intent: Intent | null; claude: boolean; meeting: boolean }

const str = (v: unknown, max = 200) => (typeof v === 'string' ? v.slice(0, max) : '');
const num = (v: unknown) => (typeof v === 'number' && Number.isFinite(v) ? v : 0);

// normIntent: GET /api/intent's answer for q (anything malformed: no intent).
export function normIntent(q: string, v: unknown): IntentAnswer {
  const o = (v && typeof v === 'object' ? v : {}) as Record<string, unknown>;
  const i = (o.intent && typeof o.intent === 'object' ? o.intent : null) as Record<string, unknown> | null;
  const intent: Intent | null = i && str(i.kind) && str(i.text) ? {
    kind: str(i.kind), text: str(i.text), action: str(i.action), device: str(i.device), delaySec: num(i.delaySec),
    minutes: num(i.minutes), until: str(i.until, 5), contact: str(i.contact), scene: str(i.scene),
  } : null;
  return { q: q.trim(), intent, claude: o.claude === true, meeting: o.meeting === true };
}

// What the rows run, beyond the palette's own context.
export interface SaidCtx {
  meet: ((record: boolean) => unknown) | null; // start / end listening to a meeting (null: not on this OS)
  answer: (() => unknown) | null; // "Answer that" in a meeting
  ask: (text: string) => unknown; // Ask Claude
  remote?: boolean; shots?: boolean; // as palItems has them
}

// The device action a media intent is on d now ('' = none: "play" while it plays, a pause with nothing playing).
export function mediaAct(d: Device, a: string, selfId: string): string {
  const playing = d.media?.state === 'playing', report = d.source === 'report' && !!d.media && !!d.online;
  const has = (x: string) => can(d, x, selfId) || ((x === 'play_pause' || x === 'next' || x === 'previous') && report);
  switch (a) {
    case 'pause': return has('pause_media') ? 'pause_media' : playing && has('play_pause') ? 'play_pause' : '';
    case 'play': return !playing && has('play_pause') ? 'play_pause' : '';
    case 'next': case 'previous': case 'volume_up': case 'volume_down': return has(a) ? a : '';
    case 'mute': return has('mute_on') ? 'mute_on' : has('mute') ? 'mute' : '';
    case 'unmute': return has('mute_off') ? 'mute_off' : '';
  }
  return '';
}

// callQuery: the contact a call intent asks for ('' = none, or a number), for the palette's contact search.
export const callQuery = (a: IntentAnswer | null) => {
  const c = a?.intent?.kind === 'call' ? a.intent.contact || '' : '';
  return /^\+?[\d\s]+$/.test(c) ? '' : c;
};

// saidItems: the rows for what the agent understood (the top of the results), or the Ask Claude row for what it
// didn't. a is the answer for the query now (the caller drops stale ones).
export function saidItems(a: IntentAnswer | null, c: PalCtx, x: SaidCtx): PalItem[] {
  if (!a || !a.q) return [];
  const it = a.intent;
  if (!it) return a.claude ? [{ k: 'Claude', id: 'i|claude', label: `Ask Claude: ${a.q}`, sub: 'The answer shows here', icon: 'message', text: a.q, stay: true, run: () => x.ask(a.q) }] : [];
  const row = (r: Omit<PalItem, 'k' | 'label' | 'text'> & { label?: string }): PalItem => ({ k: 'Action', label: it.text, text: a.q, ...r });
  const dev = (id = it.device) => c.devices.find((d) => d.id === id) || null;
  const sub = (d: Device) => [isSelf(d, c.selfId) ? c.here || 'This PC' : KIND_LABEL[d.kind || ''] || 'Device', metaLine(d)].join(' · ');
  switch (it.kind) {
    case 'dnd_on': case 'dnd_off': { // "do not disturb", "pause notifications", "focus" (the agent's Focus words)
      const d = c.dnd;
      if (!d || d.on === (it.kind === 'dnd_on')) return [];
      return [row({ id: 'x|dnd', icon: 'moon', sub: d.on ? 'Phone notifications pop up again' : 'Phone notifications wait in Orbithread', run: d.toggle })];
    }
    case 'scene': {
      const sc = c.scenes.find((s) => s.id === it.scene);
      return sc ? [row({ id: `s|${sc.id}`, label: sc.name || it.text, icon: 'play', sub: `${sc.steps?.length || 0} step${sc.steps?.length === 1 ? '' : 's'}`, run: () => c.runScene(sc) })] : [];
    }
    case 'call': {
      const p = c.phone;
      if (!p) return [];
      const n = it.contact || '';
      if (/^\+?[\d\s]+$/.test(n)) return [{ k: 'Call', id: `n|${n}`, label: it.text, icon: 'call', sub: `with ${nameOf(p)}`, text: a.q, run: () => c.dial(p, n) }];
      const cts = c.contacts?.q === n ? c.contacts.items : [];
      return cts.flatMap((ct) => ct.numbers.slice(0, 2).map((nb) => ({
        k: 'Contact' as const, id: `c|${nb.number}`, label: `Call ${ct.name || nb.number}`, sub: `${nb.label ? `${nb.label} · ` : ''}${nb.number} · ${nameOf(p)}`,
        icon: 'call', text: a.q, run: () => c.dial(p, nb.number),
      }))).slice(0, 4);
    }
    case 'meeting_on': case 'record_on':
      return x.meet && !a.meeting ? [row({ id: `m|${it.kind}`, icon: it.kind === 'record_on' ? 'film' : 'mic', sub: 'The island shows how it went', run: () => x.meet!(it.kind === 'record_on') })] : [];
    case 'meeting_off': case 'record_off':
      return x.meet && a.meeting ? [row({ id: `m|${it.kind}`, icon: 'mic', sub: 'A recording is saved, with its notes', run: () => x.meet!(false) })] : [];
    case 'meeting_answer':
      return x.answer ? [row({ id: 'm|answer', icon: 'message', sub: 'Claude suggests what to say', run: x.answer })] : [];
    case 'media': {
      const d = dev(), m = d ? mediaAct(d, it.action || '', c.selfId) : '';
      return d && m ? [row({ id: `a|${d.id}|${m}|`, icon: actIcon(m), sub: sub(d), run: () => c.act(d, m, {}) })] : [];
    }
    case 'action': {
      const a2 = it.action || '';
      if (!it.device && (a2 === 'ring' || a2 === 'ring_stop')) { // every phone
        const ps = c.devices.filter((d) => isPhone(d) && can(d, 'ring', c.selfId));
        if (!ps.length) return [];
        if (ps.length === 1) return [row({ id: `a|${ps[0].id}|${a2}|`, icon: actIcon(a2), sub: sub(ps[0]), run: () => c.act(ps[0], a2, {}) })];
        return [row({ id: `i|${a2}-all`, icon: actIcon(a2), sub: ps.map(nameOf).join(', '), run: () => Promise.all(ps.map((d) => c.act(d, a2, {}))) })];
      }
      const d = dev();
      if (!d) return [];
      const delay = DELAYABLE.has(a2) && it.delaySec ? it.delaySec : 0;
      const ok = a2 === 'ring_stop' ? can(d, 'ring_stop', c.selfId) : devActions(d, c.selfId, c.ringing, x.remote, x.shots).includes(a2);
      if (!ok || (it.delaySec && !delay)) return [];
      const extra: Record<string, unknown> = delay ? { delaySec: delay } : {};
      if (a2 === 'coding_on' && it.minutes) extra.value = it.minutes;
      else if (a2 === 'coding_on' && it.until) extra.until = it.until;
      return [row({
        id: `a|${d.id}|${a2}|${delay || ''}${extra.value || extra.until || ''}`, icon: actIcon(a2), hold: HOLD.has(a2), sub: sub(d),
        run: () => c.act(d, a2, extra),
      })];
    }
  }
  return [];
}

// withSaid: the palette's results with what was understood on top, and Ask Claude at the end: whatever isn't one of
// Orbit's commands can go to Claude. A row the terse search already found keeps its place
// (terse searches rank as they always did: "lock" still puts the device locked most often first).
export function withSaid(items: PalItem[], said: PalItem[]): PalItem[] {
  const claude = said.find((s) => s.k === 'Claude');
  const top = said.filter((s) => s.k !== 'Claude' && !items.some((i) => i.id === s.id));
  const out = [...top, ...items].slice(0, 10);
  if (claude) out.push(claude);
  return out;
}

// saidHint: the footer's hint for the top row when it runs later ("Runs in 30 min"), '' otherwise.
export const saidHint = (a: IntentAnswer | null) => {
  const d = a?.intent?.kind === 'action' && DELAYABLE.has(a.intent.action || '') ? a.intent.delaySec || 0 : 0;
  return d ? `Runs in ${humanDelay(d)}` : '';
};
