// SPDX-License-Identifier: GPL-3.0-or-later
// The phone mirror's apps and dropped files (PROTOCOL 24): the launch a Home shortcut (phoneapp:<device>:<pkg>) asks
// the viewer for, the recently launched apps per phone (pref mirApps, newest first, with their names for Home's
// tiles), the upload of one dropped file with progress, and opening a phone app in a PC window of its own
// (openPhoneAppWin: the one way every place that opens a phone app does it).
import { dict } from '../lib/core';
import { api, hooks, enc, post } from '../lib/api';
import { nameOf, pkgLabel } from '../lib/devices';
import { sheetIntent } from '../lib/launcher';
import { load, pref, save, setPref, validPkg } from '../lib/prefs';
import { session } from '../lib/session.svelte';
import { byId } from '../lib/store.svelte';
import { openSheet, toast } from '../lib/ui.svelte';
import {
  CANT_KEY, MEM_KEY, OPEN_KEY, WIN_RE, appMemOf, appTitle, appWinArg, appWinSize, cantOf, newWin, openBody, openPlan, openWhereOf, withCant, type OpenWhere,
} from './appwin';
import type { PhoneApp } from './mirror'; // types only: the board’s chunk doesn't load the viewer's code

// A launch waiting for the viewer of dev (its injector must be up first); at = when it was asked.
export const phoneLaunch = $state({ dev: '', pkg: '', at: 0 });
export function openPhoneApp(dev: string, pkg: string) {
  phoneLaunch.dev = dev; phoneLaunch.pkg = pkg; phoneLaunch.at = Date.now();
  openSheet('mirror', dev);
}

// The Orbit window itself (not a pop-out window, not the quick launcher): only it shows sheets for the others.
const orbitWindow = () => !session.popout && !session.launcher;
// A launch handed to the Orbit window by another window of Orbit's (a phone app window, the quick launcher): kept in
// storage, which the windows share, and claimed by the whole-phone viewer there when it opens (claimLaunch).
const LAUNCH_KEY = 'orbit.phoneLaunch';
// openOnScreen: dev's app on the phone's own screen, in the whole-phone viewer of the Orbit window.
export function openOnScreen(dev: string, pkg: string) {
  if (orbitWindow()) return openPhoneApp(dev, pkg);
  const it = sheetIntent('mirror', dev);
  if (!it) return void toast('Open the phone’s screen from the Orbithread window', { error: true });
  save(LAUNCH_KEY, { dev, pkg, at: Date.now() });
  post('/api/app/open', { intent: it }).catch((e) => toast((e as Error).message, { error: true }));
}
// claimLaunch: the whole-phone viewer of dev opened: a launch another window handed over is now its own.
export function claimLaunch(dev: string) {
  const v = load<{ dev?: unknown; pkg?: unknown; at?: unknown } | null>(LAUNCH_KEY, null);
  if (!v || v.dev !== dev) return;
  save(LAUNCH_KEY, null);
  if (validPkg(v.pkg) && typeof v.at === 'number') { phoneLaunch.dev = dev; phoneLaunch.pkg = v.pkg; phoneLaunch.at = v.at; }
}

// Where shortcuts and Quick search open a phone app (Settings → Screen sharing → Phone apps open). Read from storage
// each time: the Orbit window, the quick launcher and app windows are separate pages.
export const phoneAppsOpen = (): OpenWhere => openWhereOf(load(OPEN_KEY, null));
export const setPhoneAppsOpen = (v: OpenWhere) => save(OPEN_KEY, v === 'window' ? null : v);
// noteCant / clearCant: dev refused app windows (why), or opened one after all.
export const noteCant = (dev: string, why: string) => save(CANT_KEY, withCant(load(CANT_KEY, null), dev, { why, at: Date.now() }, Date.now()));
export function clearCant(dev: string) {
  const raw = load(CANT_KEY, null);
  if (cantOf(raw, dev, Date.now())) save(CANT_KEY, withCant(raw, dev, null, Date.now()));
}

export const phoneIconUrl = (dev:string,pkg:string) => `/api/devices/${enc(dev)}/mirror/icon?pkg=${enc(pkg)}`;

// appIcon: the app's icon (GET …/mirror/icon) as base64 PNG for its window's taskbar entry; '' when it has none, is
// too big for the request (PROTOCOL 20.6) or doesn't come within a second and a half (the window opens without).
async function appIcon(dev: string, pkg: string): Promise<string> {
  try {
    const r = await fetch(phoneIconUrl(dev,pkg), { signal: AbortSignal.timeout(1500) });
    if (!r.ok) return '';
    const b = new Uint8Array(await r.arrayBuffer());
    if (!b.length || b.length > 44000) return '';
    let s = '';
    for (const c of b) s += String.fromCharCode(c);
    return btoa(s);
  } catch { return ''; }
}

// openPhoneAppWin: dev's app in a PC window of its own (POST /api/app/popout kind "app"); where the platform has no
// such window, in the Orbit window as a sheet (one at a time there). via 'auto' (a Home shortcut, Quick search) goes
// by the setting, and to the phone's screen while this phone can't do app windows (saying why once); 'window' (the
// Apps grid's "Open in its own window", the device page's Phone apps) always tries the window.
export async function openPhoneAppWin(dev: string, app: PhoneApp, via: 'auto' | 'window' = 'window') {
  const raw = load(CANT_KEY, null), cant = cantOf(raw, dev, Date.now()), plan = openPlan(via, phoneAppsOpen(), cant);
  const phone = nameOf(byId(dev)) || 'the phone', label = app.label || phoneAppLabel(dev, app.pkg) || pkgLabel(app.pkg);
  if (plan.to === 'screen') {
    if (plan.tell && cant) {
      toast(`${label} opens on ${phone}’s screen: ${plan.tell}`);
      save(CANT_KEY, withCant(raw, dev, { ...cant, told: true }, Date.now()));
    }
    return openOnScreen(dev, app.pkg);
  }
  notePhoneApp(dev, { pkg: app.pkg, label });
  const mem = appMemOf(load(MEM_KEY, null), dev, app.pkg);
  try {
    const body = openBody(dev, app.pkg, appTitle(label, phone), appWinSize(mem.shape, screen.availWidth, screen.availHeight));
    const icon = await appIcon(dev, app.pkg);
    type Opened = { native?: boolean; win?: unknown };
    // The icon is only for the taskbar: an agent that refuses it still opens the window without.
    const r = icon ? await post<Opened>('/api/app/popout', { ...body, icon }).catch(() => post<Opened>('/api/app/popout', body))
      : await post<Opened>('/api/app/popout', body);
    if (r.native === true) return;
    const win = typeof r.win === 'string' && WIN_RE.test(r.win) ? r.win : newWin();
    if (orbitWindow()) openSheet('appwin', appWinArg({ device: dev, pkg: app.pkg, win }));
    else openOnScreen(dev, app.pkg); // the quick launcher can't show a viewer: the phone's screen in the Orbit window
  } catch (e) { toast((e as Error).message, { error: true }); }
}

// The apps of each phone, as GET …/mirror/apps last listed them (the Apps grid's, kept while the page lives).
export const phoneAppLists = $state<Record<string, PhoneApp[]>>({});

type Mem = { recent: string[]; labels: Record<string, string> };
const mems = () => dict<Mem>(pref<unknown>('mirApps', null), (v) => {
  const o = (v && typeof v === 'object' ? v : {}) as Record<string, unknown>;
  return { recent: Array.isArray(o.recent) ? o.recent.filter((x): x is string => typeof x === 'string').slice(0, 8) : [],
    labels: dict<string>(o.labels, (x) => (typeof x === 'string' ? x.slice(0, 80) : '')) };
});
export const phoneRecents = (dev: string): string[] => mems()[dev]?.recent || [];
export const phoneAppLabel = (dev: string, pkg: string): string => mems()[dev]?.labels[pkg] || '';
// noteRecent: pkg to the front of the recently launched list (at most max).
export const noteRecent = (recent: string[], pkg: string, max = 8) => [pkg, ...recent.filter((p) => p !== pkg)].slice(0, max);
// notePhoneApp: app launched on dev — to the front of its recents; its name kept for the board’s tile.
export function notePhoneApp(dev: string, app: PhoneApp) {
  const all = mems(), cur = all[dev] || { recent: [], labels: {} };
  const recent = noteRecent(cur.recent, app.pkg), labels: Record<string, string> = {};
  for (const [k, v] of Object.entries(cur.labels).slice(-40)) labels[k] = v;
  labels[app.pkg] = app.label;
  all[dev] = { recent, labels };
  setPref('mirApps', { ...all });
}

// pushFile: one file onto dev's Download folder; progress = bytes sent to Orbit (the copy to the phone follows).
export function pushFile(dev: string, file: File, progress: (sent: number, total: number) => void, signal?: AbortSignal):
  Promise<{ name: string; path: string; size: number }> {
  return new Promise((resolve, reject) => {
    const x = new XMLHttpRequest();
    x.open('POST', `/api/devices/${enc(dev)}/mirror/push`);
    x.setRequestHeader('X-Orbit-Name', enc(file.name));
    x.setRequestHeader('Content-Type', 'application/octet-stream');
    x.upload.onprogress = (e) => progress(e.loaded, e.lengthComputable ? e.total : file.size);
    x.onload = () => {
      let j: Record<string, unknown> | null = null;
      try { j = JSON.parse(x.responseText); } catch { /* not JSON */ }
      if (x.status === 401 && j?.error === 'unauthorized') hooks.lost();
      if (x.status >= 200 && x.status < 300 && typeof j?.name === 'string') resolve({ name: j.name, path: String(j.path || ''), size: Number(j.size) || 0 });
      else reject(new Error(typeof j?.error === 'string' ? j.error : `Couldn’t send it (${x.status})`));
    };
    x.onerror = () => reject(new Error('Can’t reach Orbithread'));
    x.onabort = () => reject(new Error('Cancelled'));
    signal?.addEventListener('abort', () => x.abort());
    x.send(file);
  });
}

export async function loadPhoneApps(id:string,signal?:AbortSignal) {
  const { phoneApps } = await import('./mirror');
  return phoneApps(await api(`/api/devices/${enc(id)}/mirror/apps`, { timeout:40000, signal }));
}
