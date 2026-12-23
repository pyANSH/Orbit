// SPDX-License-Identifier: GPL-3.0-or-later
// Clipboard history (docs/PROTOCOL.md 27.1): the last 50 clips of this PC and your devices, kept by the agent
// (GET /api/clips); pinned ones stay. The palette shows them for "clip …" / "v …" or Ctrl+Shift+V; the
// "Clipboard history" sheet searches, pins, copies and sends them. Image clips (PROTOCOL 41) come with a small
// thumbnail (a data: PNG made by the agent). Pure helpers are covered by test/clips.test.ts.
import { api, enc, post } from './api';
import { ago, canSend, nameOf } from './devices';
import type { PalItem } from './palette';
import type { Device } from './types';

export interface Clip {
  id: string; text: string; fromName: string; time: string; size: number;
  from?: string; pinned?: boolean; truncated?: boolean; self?: boolean;
  image?: { thumb: string; w: number; h: number }; // an image clip (text is "")
}
export interface Clips { on: boolean; images: boolean; stored: boolean; max: number; pinMax: number; items: Clip[] }

const THUMB = /^data:image\/png;base64,[A-Za-z0-9+/=]+$/;

const str = (v: unknown, max = 70000) => (typeof v === 'string' ? v.slice(0, max) : '');

// normClips: GET /api/clips's answer, checked (it comes from the agent, but the text came from anywhere).
export function normClips(r: unknown): Clips {
  const o = (r && typeof r === 'object' ? r : {}) as Record<string, unknown>;
  const items: Clip[] = [];
  for (const x of Array.isArray(o.items) ? o.items : []) {
    if (!x || typeof x !== 'object') continue;
    const c = x as Record<string, unknown>;
    const id = str(c.id, 64), thumb = c.kind === 'image' ? str(c.thumb, 70000) : '';
    const image = thumb && THUMB.test(thumb) ? { thumb, w: Math.max(0, Math.trunc(Number(c.w) || 0)), h: Math.max(0, Math.trunc(Number(c.h) || 0)) } : undefined;
    const text = image ? '' : str(c.text);
    if (!id || (!text && !image) || (c.kind != null && !image) || items.some((i) => i.id === id)) continue;
    items.push({ id, text, fromName: str(c.fromName, 256), time: str(c.time, 64), size: Number(c.size) || text.length,
      from: str(c.from, 64) || undefined, pinned: c.pinned === true, truncated: c.truncated === true, self: c.self === true, ...(image ? { image } : {}) });
  }
  return { on: o.on !== false, images: o.images !== false, stored: o.stored === true, max: Number(o.max) || 50, pinMax: Number(o.pinMax) || 10, items };
}

// clipQuery: what a palette query means as a history search — "clip", "clips gate code", "v ", "v wifi" → the
// search ("" = everything); null = not a history query.
export function clipQuery(q: string): string | null {
  const m = /^(?:clips?(?:\s+|$)|v\s+)(.*)$/i.exec(String(q || '').trimStart());
  return m ? m[1].trim() : null;
}

// clipLine: one line of a clip for lists (whitespace folded, at most max characters).
export function clipLine(text: string, max = 120): string {
  const s = String(text || '').replace(/\s+/g, ' ').trim();
  return s.length > max ? `${s.slice(0, max - 1)}…` : s;
}

// clipLabel: a clip's one line: its text, or "Image · 1920 × 1080".
export const clipLabel = (c: Clip, max = 120) => (c.image ? `Image${c.image.w && c.image.h ? ` · ${c.image.w} × ${c.image.h}` : ''}` : clipLine(c.text, max));

// clipSub: "Pixel · 2 min ago · pinned", with this computer named as host.Here.
export function clipSub(c: Clip, here = 'This PC', at = Date.now()): string {
  return [c.self ? here : c.fromName || 'A device', ago(c.time, at), c.pinned ? 'pinned' : '', c.truncated || c.image ? clipSize(c.size) : '']
    .filter(Boolean).join(' · ');
}

const clipSize = (n: number) => (n >= 1 << 20 ? `${(n / (1 << 20)).toFixed(1)} MB` : `${Math.round(n / 1024)} KB`);

// sendTargets: devices a clip can go to (paired phones and online PCs, not this one).
export const sendTargets = (devs: Device[], selfId: string) => devs.filter((d) => canSend(d, selfId) && !d.hidden && !d.parentId);

// ---- agent calls (local dashboard) ----
export const fetchClips = (q = '', signal?: AbortSignal) => api(`/api/clips?q=${enc(q.slice(0, 256))}`, { signal }).then(normClips);
export const copyClip = (c: Clip) => post(`/api/clips/${enc(c.id)}/copy`);
export const pinClip = (c: Clip, pinned: boolean) => post(`/api/clips/${enc(c.id)}/pin`, { pinned });
export const sendClipTo = (c: Clip, d: Device) => post(`/api/clips/${enc(c.id)}/send`, { to: d.id }).then(() => `Sent to ${nameOf(d)}`);
export const deleteClip = (c: Clip) => api(`/api/clips/${enc(c.id)}`, { method: 'DELETE' });
export const clearClips = (pinsToo = false) => api(`/api/clips${pinsToo ? '?pinned=1' : ''}`, { method: 'DELETE' });
export const setClipSettings = (patch: { history?: boolean; images?: boolean }) => api('/api/clips/settings', { method: 'PUT', body: patch });

// clipPalItems: the palette's history results (Enter copies the clip here), then "Clipboard history…".
export function clipPalItems(list: Clip[], o: { here?: string; at?: number; copy: (c: Clip) => void; open: () => void }): PalItem[] {
  const out: PalItem[] = list.slice(0, 9).map((c) => ({
    k: 'Clip', id: `clip|${c.id}`, label: clipLabel(c, 90) || '(blank)', sub: clipSub(c, o.here, o.at), icon: c.pinned ? 'pin' : c.image ? 'image' : 'clipboard',
    text: c.image ? 'image picture screenshot' : c.text, run: () => o.copy(c),
  }));
  out.push({ k: 'Settings', id: 'clip|open', label: 'Clipboard history…', sub: 'Search, pin and send your clips', icon: 'list_checks', text: 'clipboard history', run: o.open });
  return out;
}
