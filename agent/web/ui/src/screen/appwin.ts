// SPDX-License-Identifier: GPL-3.0-or-later
// A phone app in a PC window of its own (PROTOCOL 24, phone app windows): the app runs on the phone on a display of
// its own, streamed like the whole phone (mirror.ts, stream.ts). Shapes and their sizes, zoom steps (the display's
// density), the window's first size, the requests the page sends, what the agent's answers and info records mean,
// and what is remembered per phone + app. Pure; covered by test/appwin.test.ts.
import { dict } from '../lib/core';
import { validPkg } from '../lib/prefs';
import type { MInfo } from './mirror'; // types only: the board’s chunk (phoneapps.svelte.ts) doesn't load the viewer's code

// ---- shapes: the display made on the phone ----
export type Shape = 'phone' | 'tablet' | 'wide';
// w×h in px (long side at most 1600, the agent's default max), dpi = the density at 100 %: a phone of 360×800 dp, a
// 16:10 tablet of 1067×667 dp (Android's tablet layouts start at 600 dp), 16:9 at the same density for video.
export const SHAPES: Record<Shape, { label: string; hint: string; w: number; h: number; dpi: number }> = {
  phone: { label: 'Phone', hint: 'Tall, like the phone', w: 720, h: 1600, dpi: 320 },
  tablet: { label: 'Tablet', hint: '16:10, the app’s tablet layout', w: 1600, h: 1000, dpi: 240 },
  wide: { label: 'Wide', hint: '16:9, for video', w: 1600, h: 900, dpi: 240 },
};
export const SHAPE_ORDER: Shape[] = ['phone', 'tablet', 'wide'];
export const shapeOf = (v: unknown): Shape => (typeof v === 'string' && Object.hasOwn(SHAPES, v) ? (v as Shape) : 'phone');

// ---- zoom: how big the app's content is (the display's density), in fixed steps; the shape stays ----
export const ZOOMS = [67, 80, 90, 100, 110, 125, 150];
export const DPI_MIN = 72, DPI_MAX = 640;
// zoomOf: a remembered or asked-for zoom → the nearest step.
export function zoomOf(v: unknown): number {
  const n = Number(v);
  if (!Number.isFinite(n)) return 100;
  return ZOOMS.reduce((best, z) => (Math.abs(z - n) < Math.abs(best - n) ? z : best), 100);
}
// zoomStep: one step in (dir 1) or out (-1) from z, held at the ends; dir 0 = back to 100 %.
export function zoomStep(z: number, dir: number): number {
  if (!dir) return 100;
  const i = ZOOMS.indexOf(zoomOf(z));
  return ZOOMS[Math.min(ZOOMS.length - 1, Math.max(0, i + (dir > 0 ? 1 : -1)))];
}
// dpiOf: the density for a shape at a zoom, within what the agent takes.
export const dpiOf = (s: Shape, zoom: number) => Math.min(DPI_MAX, Math.max(DPI_MIN, Math.round((SHAPES[s].dpi * zoomOf(zoom)) / 100)));
// zoomLabel: the toolbar's readout.
export const zoomLabel = (z: number) => `${zoomOf(z)} %`;

type KeyLike = Pick<KeyboardEvent, 'key' | 'ctrlKey' | 'metaKey' | 'altKey'>;
// zoomKey: Ctrl (⌘ on a Mac) with = / + (in), - (out) or 0 (100 %) → the step's direction; null for anything else.
export function zoomKey(ev: KeyLike, mac = false): 1 | -1 | 0 | null {
  if (ev.altKey || !(mac ? ev.metaKey : ev.ctrlKey)) return null;
  if (ev.key === '=' || ev.key === '+') return 1;
  if (ev.key === '-' || ev.key === '_') return -1;
  return ev.key === '0' ? 0 : null;
}
// zoomWheel: Ctrl + wheel → wheel deltas gathered into steps (a touchpad sends many small ones; up = in).
export function zoomWheel() {
  let acc = 0;
  return (deltaY: number, mode = 0): number => {
    acc += (Number(deltaY) || 0) * (mode === 1 ? 33 : mode === 2 ? 400 : 1);
    const n = Math.trunc(acc / 100);
    acc -= n * 100;
    return -n || 0;
  };
}

// ---- the window ----
export const APP_BAR = 36; // the thin toolbar above the picture, CSS px (contract B padH)
// appWinSize: the window's first client size (CSS px) for a shape: the picture at most 82 % of the screen's height and
// half its width, plus the toolbar.
export function appWinSize(s: Shape, availW: number, availH: number): { w: number; h: number } {
  const { w, h } = SHAPES[s], aw = availW > 0 ? availW : 1366, ah = availH > 0 ? availH : 768;
  const k = Math.min((ah * 0.82 - APP_BAR) / h, (aw * 0.5) / w, 1);
  return { w: Math.max(200, Math.round(w * k)), h: Math.max(200, Math.round(h * k)) + APP_BAR };
}
// appTitle: the window's title.
export const appTitle = (app: string, phone: string) => `${app} — ${phone}`;

// ---- a window id: [A-Za-z0-9_-]{4,32}, made by the native window (B) or by the page for the in-page viewer ----
export const WIN_RE = /^[A-Za-z0-9_-]{4,32}$/;
export function newWin(rand: (n: number) => Uint8Array = (n) => crypto.getRandomValues(new Uint8Array(n))): string {
  const abc = 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_'; // 64: each byte's low 6 bits, unbiased
  return [...rand(12)].map((b) => abc[b & 63]).join('');
}

// ---- where the viewer is: the native window's fragment (lib/boot.ts popoutOf) and the in-page sheet's arg ----
export interface AppWinRef { device: string; pkg: string; win: string }
// appWinRef: dev / pkg / win from a query string (`dev=…&pkg=…&win=…`), checked; null when one is missing or odd.
export function appWinRef(q: URLSearchParams | string): AppWinRef | null {
  const p = typeof q === 'string' ? new URLSearchParams(q.replace(/^#/, '')) : q;
  const device = p.get('dev') || '', pkg = p.get('pkg') || '', win = p.get('win') || '';
  return device && device.length <= 128 && validPkg(pkg) && WIN_RE.test(win) ? { device, pkg, win } : null;
}
// appWinArg: the in-page sheet's arg (ui.sheetArg) for a ref.
export const appWinArg = (r: AppWinRef) => new URLSearchParams({ dev: r.device, pkg: r.pkg, win: r.win }).toString();

// ---- requests ----
// appStreamQuery: GET …/mirror/stream?win=&app=&w=&h=&dpi=&kbps=&max= (contract A.1).
export function appStreamQuery(win: string, pkg: string, s: Shape, zoom: number, kbps = 6000): string {
  const { w, h } = SHAPES[s];
  return new URLSearchParams({ win, app: pkg, w: String(w), h: String(h), dpi: String(dpiOf(s, zoom)), kbps: String(kbps), max: String(Math.max(w, h)) }).toString();
}
// displayBody: POST …/mirror/window?win= (A.3): a new shape (w, h and dpi) or only a new zoom (dpi).
export function displayBody(s: Shape, zoom: number, shapeToo: boolean): { w?: number; h?: number; dpi: number } {
  return shapeToo ? { w: SHAPES[s].w, h: SHAPES[s].h, dpi: dpiOf(s, zoom) } : { dpi: dpiOf(s, zoom) };
}
// The native window's requests (POST /api/app/popout, contract B).
export const openBody = (device: string, pkg: string, title: string, size: { w: number; h: number }) => ({ kind: 'app', device, pkg, title, w: size.w, h: size.h });
export const aspectBody = (win: string, s: Shape) => ({ win, aspect: [SHAPES[s].w, SHAPES[s].h], padW: 0, padH: APP_BAR });
export const sizeBody = (win: string, size: { w: number; h: number }) => ({ win, size: [size.w, size.h] });

// ---- what the agent says ----
// refusal: why the stream was refused before it started (A.1's 409s, 400s): 'setup' = adb missing or the phone not
// connected (the whole-phone viewer's setup helps), 'phone' = this phone can't open apps in windows of their own
// (the Orbit app on it is too old, or its Android), 'full' = too many app windows open, 'other' = anything else.
export type Refusal = 'setup' | 'phone' | 'full' | 'other';
export function refusal(status: number, msg: string): Refusal {
  const m = String(msg || '');
  if (status !== 409) return 'other';
  if (/close a phone app window/i.test(m)) return 'full';
  if (/too old|update it|needs? android|android \d/i.test(m) && !/\badb\b/i.test(m)) return 'phone';
  if (/\badb\b|not connected|wireless debugging|plugged in|no ip address/i.test(m)) return 'setup';
  return 'other';
}
// The app on its display, from the info records: 'launched' once it opened, or why it couldn't (the window stays);
// a fatal error ends the stream.
export type AppNews = { k: 'launched' } | { k: 'noapp'; why: string } | { k: 'fatal'; why: string } | null;
export function appNews(i: MInfo, pkg: string): AppNews {
  if (i.error && i.fatal) return { k: 'fatal', why: i.error };
  if (i.launched && (!i.app || i.app === pkg)) return { k: 'launched' };
  if (i.error && /^couldn.t open the app/i.test(i.error)) return { k: 'noapp', why: i.error.replace(/^couldn.t open the app:?\s*/i, '') };
  return null;
}

// ---- remembered per phone + app (straight from storage: each window is a page of its own) ----
export const MEM_KEY = 'orbit.appWins';
export interface AppMem { shape: Shape; zoom: number }
const memKey = (dev: string, pkg: string) => `${dev}\n${pkg}`;
export function appMemOf(raw: unknown, dev: string, pkg: string): AppMem {
  const v = dict(raw)[memKey(dev, pkg)] as Partial<AppMem> | undefined;
  return { shape: shapeOf(v?.shape), zoom: zoomOf(v?.zoom ?? 100) };
}
// withAppMem: the stored map with this app's choice, newest last, at most max apps.
export function withAppMem(raw: unknown, dev: string, pkg: string, m: AppMem, max = 60): Record<string, AppMem> {
  const all = dict(raw, (v) => v as AppMem), k = memKey(dev, pkg);
  delete all[k];
  const keys = Object.keys(all).slice(-(max - 1)), out: Record<string, AppMem> = {};
  for (const x of keys) out[x] = all[x];
  out[k] = { shape: shapeOf(m.shape), zoom: zoomOf(m.zoom) };
  return out;
}

// ---- where a phone app opens (Settings → Screen sharing → Phone apps open) ----
export const OPEN_KEY = 'orbit.phoneAppsOpen';
export type OpenWhere = 'window' | 'screen';
export const openWhereOf = (v: unknown): OpenWhere => (v === 'screen' ? 'screen' : 'window');

// A phone that refused app windows (the Orbit app on it too old, or its Android): shortcuts and Quick search open its
// apps on its screen for a while instead, and say so once. Kept per phone, for CANT_MS.
export const CANT_KEY = 'orbit.appWinNo';
export const CANT_MS = 12 * 3600_000;
export interface Cant { why: string; at: number; told?: boolean }
export function cantOf(raw: unknown, dev: string, now: number): Cant | null {
  const v = dict(raw)[dev] as Partial<Cant> | undefined;
  if (!v || typeof v.at !== 'number' || now - v.at > CANT_MS || now < v.at - 60_000) return null;
  return { why: typeof v.why === 'string' ? v.why.slice(0, 200) : '', at: v.at, ...(v.told ? { told: true } : {}) };
}
// withCant: the stored map with dev's refusal set (c) or cleared (null); stale entries dropped.
export function withCant(raw: unknown, dev: string, c: Cant | null, now: number): Record<string, Cant> {
  const out: Record<string, Cant> = {};
  for (const [k, v] of Object.entries(dict(raw))) { const x = cantOf({ [k]: v }, k, now); if (x && k !== dev) out[k] = x; }
  if (c) out[dev] = c;
  return out;
}
// openPlan: how a phone app opens from a shortcut or Quick search ('auto'), or from an explicit "Open in its own
// window" ('window'): in a window of its own, or on the phone's screen (and whether to say why, once).
export function openPlan(via: 'auto' | 'window', where: OpenWhere, cant: Cant | null): { to: 'window' | 'screen'; tell: string } {
  if (via === 'auto' && where === 'screen') return { to: 'screen', tell: '' };
  if (via === 'auto' && cant) return { to: 'screen', tell: cant.told ? '' : cant.why };
  return { to: 'window', tell: '' };
}
