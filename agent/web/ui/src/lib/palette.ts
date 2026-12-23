// SPDX-License-Identifier: GPL-3.0-or-later
// Command palette (Ctrl+K or just type): devices, their actions ("lock laptop", "shutdown desk in 30"), shortcuts,
// settings and, with the calls module on, contacts ("call mom"). Pure: the caller passes what to search and what
// running an item does; covered by test/palette.test.ts.
import { humanDelay, matchScore, own, parseCommand, tokens } from './core';
import { ALIAS, DELAYABLE, HOLD, KIND_LABEL, actIcon, actLabel, can, isAcc, isPC, isSelf, kindIcon, metaLine, nameOf, unpaired } from './devices';
import type { Device, Scene } from './types';

export interface PalItem {
  k: 'Action' | 'Device' | 'Shortcut' | 'Settings' | 'Call' | 'Contact' | 'Clip' | 'Claude'; // Clip: clipboard history (lib/clips.ts); Claude: Ask Claude (lib/intent.ts)
  id: string; label: string; sub?: string; icon: string; text: string; hold?: boolean; boost?: number; score?: number;
  run: () => unknown; // a promise when it does something async (the launcher waits for it, Launcher.svelte)
  stay?: boolean; // the search stays open: Claude's answer shows there (ClaudeAnswer.svelte)
}

export interface Contact { name?: string; starred?: boolean; numbers: { number: string; label?: string }[] }

export interface PalCtx {
  devices: Device[];
  selfId: string;
  here?: string; // how this computer is named: "This PC" / "This Mac" (host.Here)
  scenes: Scene[];
  ringing: Record<string, number>;
  usage?: (deviceId: string, action: string) => number;
  phone: Device | null; // the phone calls go through (calls module on), else null
  contacts?: { q: string; items: Contact[] } | null;
  settings: { label: string; icon: string; words: string; run: () => unknown }[];
  act: (d: Device, a: string, extra: Record<string, unknown>) => unknown;
  openDevice: (d: Device) => unknown;
  runScene: (s: Scene) => unknown;
  dial: (phone: Device, number: string) => unknown;
  dnd?: { on: boolean; toggle: () => unknown } | null; // Do Not Disturb for an hour, or end that (lib/dnd.svelte.ts)
  latestShot?: (() => unknown) | null; // opens the newest screenshot received here (PROTOCOL 31.3)
  phoneApps?: PhoneAppRow[]; // the recently opened apps of phones whose screen this PC shows (screen/phoneapps.svelte.ts)
}

// A phone's recently opened app (pref mirApps): "YouTube on Pixel", opened as Settings → Phone apps open says.
export interface PhoneAppRow { dev: Device; pkg: string; label: string; sub: string; run: () => unknown }

// What the palette offers per device, in the device's usual order.
const ORDER_PC = ['wake', 'lock', 'sleep', 'screen_off', 'shutdown', 'restart', 'logoff', 'hibernate', 'play_pause', 'next', 'previous',
  'mute', 'volume_up', 'volume_down', 'keep_awake_on', 'keep_awake_off', 'ring', 'send_clip', 'screen', 'screenshot'];
const ORDER_PHONE = ['ring', 'send_clip', 'play_pause', 'next', 'previous', 'mirror'];

// remote = the remote sheet may open (modules screen + remote); shots = "Screenshot" may show (module screen only,
// same as the device page's button, PROTOCOL 31.2).
export function devActions(d: Device, selfId: string, ringing: Record<string, number> = {}, remote = false, shots = remote): string[] {
  if (unpaired(d)) return [];
  const order = isAcc(d) ? ['ring'] : d.kind === 'phone' || d.kind === 'tablet' ? ORDER_PHONE : ORDER_PC;
  const out = order.filter((a) => {
    if (a === 'screen') return remote && can(d, a, selfId);
    if (a === 'screenshot') return shots && isPC(d, selfId) && can(d, a, selfId);
    if (a === 'keep_awake_on') return can(d, a, selfId) && !d.keepAwake;
    if (a === 'keep_awake_off') return can(d, a, selfId) && !!d.keepAwake;
    if (a === 'play_pause' && d.source === 'report') return !!d.media && !!d.online;
    return can(d, a, selfId);
  }).map((a) => (a === 'ring' && own(ringing, d.id) ? 'ring_stop' : a));
  if (d.online) out.push(...(d.actions || []).filter((a) => typeof a === 'string' && a.startsWith('custom:')));
  return out;
}

// contactQuery: what a query means as a contact search: "call mom" → "mom".
export const contactQuery = (text: string) => String(text || '').replace(/^(call|dial|phone|ring up|text|sms|message|msg)\s+/i, '').trim();

export function palItems(q: string, c: PalCtx, remote = false, shots = remote): PalItem[] {
  const { text, delaySec, capped } = parseCommand(q), toks = tokens(text), out: PalItem[] = [];
  const add = (it: PalItem) => {
    const s = toks.length ? matchScore(toks, it.text) : 1;
    if (s > 0) out.push({ ...it, score: s + Math.min(25, (it.boost || 0) * 3) });
  };
  for (const d of c.devices.filter((x) => !unpaired(x))) {
    for (const a of devActions(d, c.selfId, c.ringing, remote, shots)) {
      if (delaySec != null && !DELAYABLE.has(a)) continue;
      const l = actLabel(d, a);
      const when = delaySec != null ? ` in ${humanDelay(delaySec)}${capped ? ' (max 1 h)' : ''}` : '';
      add({
        k: 'Action', id: `a|${d.id}|${a}|${delaySec ?? ''}`, label: `${l} ${nameOf(d)}${when}`, icon: actIcon(a),
        sub: [isSelf(d, c.selfId) ? c.here || 'This PC' : KIND_LABEL[d.kind || ''] || 'Device', metaLine(d)].join(' · '),
        text: `${l} ${ALIAS[a] || ''} ${nameOf(d)} ${d.kind || ''} ${isSelf(d, c.selfId) ? (c.here || 'this pc').toLowerCase() : ''}`,
        hold: HOLD.has(a), boost: c.usage?.(d.id, a) || 0,
        run: () => c.act(d, a, delaySec != null ? { delaySec } : {}),
      });
    }
    if (delaySec == null) add({ k: 'Device', id: `d|${d.id}`, label: nameOf(d), sub: metaLine(d), icon: kindIcon(d), text: `${nameOf(d)} ${d.kind || ''} ${d.dns || ''}`, run: () => c.openDevice(d) });
  }
  if (delaySec != null) return rank(out, toks);
  for (const sc of c.scenes) {
    add({ k: 'Shortcut', id: `s|${sc.id}`, label: sc.name || 'Shortcut', sub: `${sc.steps?.length || 0} step${sc.steps?.length === 1 ? '' : 's'}`, icon: 'play', text: `shortcut scene run ${sc.name || ''}`, boost: 2, run: () => c.runScene(sc) });
  }
  if (c.dnd) {
    const d = c.dnd;
    add({ k: 'Action', id: 'x|dnd', label: d.on ? 'End Do Not Disturb' : 'Do Not Disturb for an hour', sub: d.on ? 'Phone notifications pop up again' : 'Phone notifications wait in Orbithread', icon: 'moon', text: 'do not disturb dnd focus quiet mute silence pause resume notifications', run: d.toggle });
  }
  if (c.phone) {
    const m = /^(?:call|dial|ring up)\s+(\+?\d[\d\s\-().]{2,})$/i.exec(text);
    if (m) add({ k: 'Call', id: `n|${m[1]}`, label: `Call ${m[1].trim()}`, sub: `with ${nameOf(c.phone)}`, icon: 'call', text: `call dial ${m[1]}`, boost: 9, run: () => c.dial(c.phone!, m[1].trim()) });
    const cts = c.contacts;
    if (cts && cts.q === contactQuery(text)) {
      for (const ct of cts.items) for (const n of ct.numbers.slice(0, 2)) {
        add({
          k: 'Contact', id: `c|${n.number}`, label: `Call ${ct.name || n.number}`, sub: `${n.label ? `${n.label} · ` : ''}${n.number} · ${nameOf(c.phone)}`,
          icon: 'call', text: `call dial phone ${ct.name || ''} ${n.number}`, boost: ct.starred ? 4 : 2, run: () => c.dial(c.phone!, n.number),
        });
      }
    }
  }
  if (toks.length) for (const p of c.phoneApps || []) { // only for a typed name: the rows stay out of the empty list
    add({ k: 'Action', id: `p|${p.dev.id}|${p.pkg}`, label: `${p.label} on ${nameOf(p.dev)}`, sub: p.sub, icon: 'app_window', text: `${p.label} app open phone ${nameOf(p.dev)}`, run: p.run });
  }
  if (c.latestShot) add({ k: 'Action', id: 'x|latest-shot', label: 'Open the latest screenshot', sub: 'From a phone, or grabbed from a PC', icon: 'image', text: 'latest last newest screenshot screen shot phone picture image open', run: c.latestShot });
  for (const s of c.settings) add({ k: 'Settings', id: `x|${s.label}`, label: s.label, icon: s.icon, text: `${s.label} ${s.words}`, run: s.run });
  return rank(out, toks);
}

function rank(items: PalItem[], toks: string[]): PalItem[] {
  if (!toks.length) {
    // nothing typed: shortcuts and the most used actions
    return items.filter((i) => i.k === 'Shortcut' || (i.k === 'Action' && (i.boost || 0) > 0))
      .sort((a, b) => (b.boost || 0) - (a.boost || 0)).slice(0, 8);
  }
  return items.sort((a, b) => (b.score || 0) - (a.score || 0) || a.label.localeCompare(b.label)).slice(0, 10);
}

// The palette hint when a typed delay keeps only delayable power actions.
export const delayHint = (q: string) => { const p = parseCommand(q); return p.delaySec != null ? `Runs in ${humanDelay(p.delaySec)}${p.capped ? ' (the most)' : ''}` : ''; };
