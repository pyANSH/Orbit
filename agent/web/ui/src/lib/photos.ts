// SPDX-License-Identifier: GPL-3.0-or-later
// A phone's photos in this PC's dashboard (docs/PROTOCOL.md 45): the pure parts of components/PhotosView.svelte —
// URLs, merging pages, grouping by day, labels, the lightbox's neighbours, what an error tells the user.

import { api, enc } from './api';

export interface PhotoItem {
  id: string; // "i<n>" photo, "v<n>" video
  name: string;
  mime?: string;
  w?: number;
  h?: number;
  size?: number;
  taken: string; // RFC 3339
  video?: boolean;
  durMs?: number;
  album?: string;
  hasThumb?: boolean;
}

export interface PhotoPage { items: PhotoItem[]; next: string }

export type PhotoFilter = 'all' | 'camera' | 'screenshots' | 'videos';
export const PHOTO_FILTERS: { id: PhotoFilter; label: string }[] = [
  { id: 'all', label: 'All' }, { id: 'camera', label: 'Camera' }, { id: 'screenshots', label: 'Screenshots' }, { id: 'videos', label: 'Videos' },
];
export const PAGE_SIZE = 60;

const ID = /^[iv][0-9]{1,19}$/;
export const validPhotoId = (id: unknown): id is string => typeof id === 'string' && ID.test(id);

export const listUrl = (dev: string, filter: PhotoFilter, before = '', limit = PAGE_SIZE) =>
  `/api/devices/${enc(dev)}/photos?filter=${filter}&limit=${limit}${before ? `&before=${enc(before)}` : ''}`;
export const thumbUrl = (dev: string, id: string) => `/api/devices/${enc(dev)}/photos/${enc(id)}/thumb`;
export const photoUrl = (dev: string, id: string) => `/api/devices/${enc(dev)}/photos/${enc(id)}`;
export const saveUrl = (dev: string, id: string) => `${photoUrl(dev, id)}/save`;
export const deleteUrl = (dev: string) => `/api/devices/${enc(dev)}/photos/delete`;

// pageOf: an API answer as a page, dropping anything malformed.
export function pageOf(r: unknown): PhotoPage {
  const o = (r && typeof r === 'object' ? r : {}) as { items?: unknown; next?: unknown };
  const items = Array.isArray(o.items)
    ? o.items.filter((x): x is PhotoItem => !!x && typeof x === 'object' && validPhotoId((x as PhotoItem).id) && typeof (x as PhotoItem).name === 'string')
    : [];
  return { items, next: typeof o.next === 'string' ? o.next : '' };
}

// mergePage: the next page after what is shown; an id already shown keeps its place (a photo taken while paging).
export function mergePage(cur: PhotoItem[], page: PhotoItem[]): PhotoItem[] {
  const seen = new Set(cur.map((p) => p.id));
  return [...cur, ...page.filter((p) => !seen.has(p.id) && seen.add(p.id))];
}

// afterDelete: the list without the gone ids, and the lightbox index to show (-1 = close it). showing = the id the
// lightbox shows now (undefined: it is closed); when that is the deleted one, the next photo after it (else the one
// before), found by id; otherwise the same photo at its new index.
export function afterDelete(cur: PhotoItem[], gone: string[], deleted: string, showing?: string): { items: PhotoItem[]; open: number } {
  const items = without(cur, gone);
  if (showing === undefined) return { items, open: -1 };
  if (showing !== deleted) return { items, open: items.findIndex((p) => p.id === showing) };
  const at = cur.findIndex((p) => p.id === deleted), out = new Set(gone);
  const next = cur.slice(at + 1).find((p) => !out.has(p.id)) ?? cur.slice(0, Math.max(at, 0)).reverse().find((p) => !out.has(p.id));
  return { items, open: next ? items.findIndex((p) => p.id === next.id) : -1 };
}

// without: the list after a delete.
export const without = (cur: PhotoItem[], ids: string[]) => {
  const gone = new Set(ids);
  return cur.filter((p) => !gone.has(p.id));
};

const dayKey = (d: Date) => `${d.getFullYear()}-${d.getMonth()}-${d.getDate()}`;

// dayLabel: "Today", "Yesterday", "Monday 1 Dec" this year, "1 Dec 2025" before.
export function dayLabel(taken: string, now = new Date()): string {
  const d = new Date(taken);
  if (Number.isNaN(d.getTime())) return 'Unknown date';
  const y = new Date(now); y.setDate(now.getDate() - 1);
  if (dayKey(d) === dayKey(now)) return 'Today';
  if (dayKey(d) === dayKey(y)) return 'Yesterday';
  const opts: Intl.DateTimeFormatOptions = d.getFullYear() === now.getFullYear()
    ? { weekday: 'long', day: 'numeric', month: 'short' } : { day: 'numeric', month: 'short', year: 'numeric' };
  return d.toLocaleDateString(undefined, opts);
}

// groupByDay: consecutive items of one day together (pages come newest first), each group labelled.
export function groupByDay(items: PhotoItem[], now = new Date()): { label: string; items: PhotoItem[] }[] {
  const out: { key: string; label: string; items: PhotoItem[] }[] = [];
  for (const it of items) {
    const d = new Date(it.taken);
    const key = Number.isNaN(d.getTime()) ? '?' : dayKey(d);
    const last = out[out.length - 1];
    if (last && last.key === key) last.items.push(it);
    else out.push({ key, label: dayLabel(it.taken, now), items: [it] });
  }
  return out.map(({ label, items }) => ({ label, items }));
}

// duration: 0:07, 1:02:03.
export function duration(ms?: number): string {
  if (!ms || ms < 0) return '';
  const s = Math.round(ms / 1000), h = Math.floor(s / 3600), m = Math.floor((s % 3600) / 60), r = s % 60;
  const pad = (n: number) => String(n).padStart(2, '0');
  return h ? `${h}:${pad(m)}:${pad(r)}` : `${m}:${pad(r)}`;
}

// size: 820 KB, 4.2 MB, 1.1 GB.
export function size(b?: number): string {
  if (!b || b < 0) return '';
  if (b < 1024 * 1024) return `${Math.max(1, Math.round(b / 1024))} KB`;
  if (b < 1024 ** 3) return `${(b / 1024 ** 2).toFixed(1)} MB`;
  return `${(b / 1024 ** 3).toFixed(1)} GB`;
}

// details: the lightbox's line under the name.
export function details(p: PhotoItem): string {
  const when = new Date(p.taken);
  const t = Number.isNaN(when.getTime()) ? '' : when.toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' });
  return [t, p.w && p.h ? `${p.w}×${p.h}` : '', p.video ? duration(p.durMs) : '', size(p.size), p.album || ''].filter(Boolean).join(' · ');
}

// neighbour: the index after moving dir (-1 / +1) in a list of n, or -1 past either end.
export const neighbour = (i: number, dir: number, n: number) => (i + dir >= 0 && i + dir < n ? i + dir : -1);

// needMore: the lightbox is near the end of what is loaded and there is more.
export const needMore = (i: number, n: number, next: string) => !!next && i >= n - 4;

// dragUrl: Chromium's DownloadURL drag data ("mime:name:url") so a photo dragged out lands as a file.
export function dragUrl(p: PhotoItem, dev: string, origin: string): string {
  const mime = p.mime || (p.video ? 'video/mp4' : 'image/jpeg');
  const name = p.name.replace(/[:\r\n]/g, '_') || `${p.id}${p.video ? '.mp4' : '.jpg'}`;
  return `${mime}:${name}:${origin}${saveUrlGet(dev, p.id)}`;
}
// The original's bytes over GET (what a drag downloads): the view URL with ?original=1.
export const saveUrlGet = (dev: string, id: string) => `${photoUrl(dev, id)}?original=1`;

// photosError: what an error from the PC (or the phone behind it) tells the user, and whether trying again helps.
export function photosError(status: number, msg: string, phone: string): { text: string; retry: boolean } {
  if (status === 404 && /paired phone/.test(msg)) return { text: `${phone} isn’t paired with this PC any more.`, retry: false };
  if (status === 403) return { text: msg || `${phone} doesn’t share its photos with this PC.`, retry: true };
  if (status === 409) return { text: msg || `Orbithread on ${phone} needs photo access.`, retry: true };
  if (status === 504) return { text: msg || `${phone} didn’t answer.`, retry: true };
  if (status === 501) return { text: msg || `${phone} can’t do that.`, retry: false };
  return { text: msg || 'That didn’t work. Try again.', retry: true };
}

export const listPhotos = (id:string,filter:PhotoFilter,next='',signal?:AbortSignal,limit=PAGE_SIZE) =>
  api(listUrl(id,filter,next,limit),{timeout:55000,signal}).then(pageOf);
