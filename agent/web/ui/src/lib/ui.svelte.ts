// SPDX-License-Identifier: GPL-3.0-or-later
// UI state shared by components: which surface is open, the toast (with Undo), and navigation with View
// Transitions (tile → device view shared element; crossfade with reduced motion).
import { saver } from './saver.svelte'; // Orbit power saver forces reduced motion
import { tick } from 'svelte';
import { refusalIn } from './access';
import { api } from './api';
import { guideArg, normMarks, type GuideAt, type Mark } from './guide';
import { K, KG, load, save } from './prefs';

export type Sheet = '' | 'settings' | 'shortcuts' | 'player' | 'onboarding' | 'screen' | 'mirror' | 'tour' | 'whatsnew'
  | 'rules' // smart triggers (PROTOCOL 26)
  | 'clips' // clipboard history (PROTOCOL 27)
  | 'camera' // a phone's camera (PROTOCOL 29), arg = device id
  | 'photos' // a phone's photos (PROTOCOL 45), arg = device id
  | 'notes' // Orbit Notes (docs/NOTES.md), arg = a vault path to open
  | 'meetings' // the Meetings page (PROTOCOL 49.9), arg = a meeting's id or a vault path of one
  | 'appwin' // a phone app's viewer in the Orbit window (no native app window here), arg = screen/appwin.ts appWinArg
  | 'phoneapps' // a phone's apps, each opened in a window of its own (the device page's Phone apps), arg = device id
  | 'claude'; // no sheet: the palette with Claude's last answer (openSheet, PROTOCOL 49.14)

export const ui = $state({
  device: '' as string, // device view open (id)
  access: '' as string, // what its Permissions and work section opens at: 'work', 'there' or a permission (openAccess)
  sheet: '' as Sheet,
  sheetArg: '' as string,
  palette: false,
  paletteInit: '',
  paletteAsk: false, // open the palette on Claude's last answer
  notifs: false,
  wide: false, // ≥ 820 px: two columns
});

// reduced: no motion (the system asks for less, or Orbit power saver is on: lib/saver.svelte.ts).
export const reduced = () => saver.on || (typeof matchMedia === 'function' && matchMedia('(prefers-reduced-motion: reduce)').matches);

// ---- toast + undo ----
export interface Toast { id: number; msg: string; error: boolean; undo?: { until: number; run: () => Promise<string | void> | void }; fix?: { label: string; run: () => void } }
export const toastState = $state({ cur: null as Toast | null });
let toastT = 0, seq = 0;

export function toast(msg: string, o: { error?: boolean; ms?: number; undo?: Toast['undo'] } = {}) {
  const no = o.error ? refusalIn(msg) : null; // refused by another Windows PC: the way to ask it (lib/access.ts)
  const t: Toast = { id: ++seq, msg, error: !!o.error, undo: o.undo, fix: no ? { label: `Ask ${no.name}`, run: () => { hideToast(); openAccess(no.id, no.perm); } } : undefined };
  toastState.cur = t;
  clearTimeout(toastT);
  const ms = o.undo ? Math.max(1500, o.undo.until - Date.now()) : o.ms ?? (no ? 9000 : o.error ? 4500 : 2600);
  if (ms) toastT = window.setTimeout(() => { if (toastState.cur?.id === t.id) toastState.cur = null; }, ms);
}
export const hideToast = () => { toastState.cur = null; };

export async function runUndo(): Promise<boolean> {
  const u = toastState.cur?.undo;
  if (!u || Date.now() > u.until) return false;
  hideToast();
  try { const m = await u.run(); toast(m || 'Undone'); } catch (e) { toast((e as Error).message, { error: true }); }
  return true;
}

// ---- navigation ----
type VT = { finished: Promise<void>; ready: Promise<void> };
const startVT = (fn: () => Promise<void>): VT | null => {
  const d = document as Document & { startViewTransition?: (cb: () => Promise<void>) => VT };
  if (!d.startViewTransition) return null;
  return d.startViewTransition(fn);
};

const sel = (id: string) => `[data-ring="${CSS.escape(id)}"]`;

// morph runs a state change inside a View Transition. shared = device id whose tile ring/card and the device
// view's hero share names (the "expand" effect); without the API, or with reduced motion, it's a plain update or
// a crossfade (the CSS shortens it to 120 ms).
export async function morph(change: () => void, shared = '') {
  if (typeof document === 'undefined' || document.visibilityState !== 'visible') { change(); return; }
  const named: HTMLElement[] = [];
  const name = (root: ParentNode | null) => {
    if (!shared || reduced() || !root) return;
    const ring = root.querySelector<HTMLElement>(sel(shared));
    const card = ring?.closest<HTMLElement>('[data-card]');
    if (ring) { ring.style.viewTransitionName = 'vt-ring'; named.push(ring); }
    if (card) { card.style.viewTransitionName = 'vt-card'; named.push(card); }
  };
  const clear = () => { for (const el of named.splice(0)) el.style.viewTransitionName = ''; };
  name(document.querySelector('[data-home]'));
  const vt = startVT(async () => {
    clear();
    change();
    await tick();
    name(document.querySelector('[data-home]:not([inert])'));
  });
  if (!vt) { clear(); change(); return; }
  vt.ready.catch(() => {}); // a skipped transition (another one started) rejects ready: nothing to do
  vt.finished.catch(() => {}).finally(clear);
}

export const openDevice = (id: string) => morph(() => { ui.device = id; ui.access = ''; }, ui.wide ? '' : id);
// openAccess: a paired Windows PC's page at its Permissions and work section ('work', 'there', or a permission there)
export const openAccess = (id: string, at = 'there') => morph(() => { ui.sheet = ''; ui.sheetArg = ''; ui.device = id; ui.access = at; });
export const closeDevice = () => { const id = ui.device; return morph(() => { ui.device = ''; }, ui.wide ? '' : id); };
// 'claude' (the island's Reply, the "last answer" shortcut): Quick search's palette with Claude's last answer, no window of its own
export const openSheet = (s: Sheet, arg = '') => s === 'claude' ? (ui.paletteAsk = true, Promise.resolve(openPalette())) : morph(() => { ui.sheet = s; ui.sheetArg = arg; });
// Customise Home: Settings → Appearance, at the Home page part (the same page its sidebar opens)
export const openCustomise = () => openSheet('settings', 'look');
export const closeSheet = () => morph(() => { ui.sheet = ''; ui.sheetArg = ''; });

// easing: a motion token's CSS easing (linear() spring) for WAAPI, which can't read var().
const eases: Record<string, string> = {};
export function easing(name: 'snappy' | 'smooth' | 'bouncy'): string {
  if (reduced()) return 'ease-out';
  return (eases[name] ||= getComputedStyle(document.documentElement).getPropertyValue(`--ease-${name}`).trim() || 'ease-out');
}
export const dur = (name: 'snappy' | 'smooth' | 'bouncy') => (reduced() ? 120 : parseFloat(getComputedStyle(document.documentElement).getPropertyValue(`--dur-${name}`)) || 300);

// ---- guide: the slideshow (New in X → what Orbit does → Quick start) and the changelog (lib/guide.ts) ----
export const guide = $state({
  marks: normMarks(load(KG.marks, [])), // quick-start steps tried
  pillOff: !!load(KG.pillOff, 0), // the corner launcher was dismissed
  onboarded: !!load(K.onboarded, 0),
  introSince: Number(load(KG.introSince, 0)) || 0, // when Home first showed the introduction (Quick start, What's new, the tour)
});
// noteIntro: remember when Home first showed the introduction (once; lib/guide.ts introShown counts the week from it).
export function noteIntro(t = Date.now()) {
  if (guide.introSince > 0) return;
  guide.introSince = t;
  save(KG.introSince, t);
}
export function markDone(id: Mark) {
  if (guide.marks.includes(id)) return;
  guide.marks = [...guide.marks, id];
  save(KG.marks, guide.marks);
}
// openGuide: the slideshow, opened on its New in / tour / Quick start part (prev: the version seen before an update)
export const openGuide = (at: GuideAt = 'tour', prev?: string | null) => openSheet('tour', guideArg(at, prev));
// setOnboarded: setup is finished; the PC remembers it (config "onboarded") so no other window or browser shows it again.
export function setOnboarded(tell = true) {
  save(K.onboarded, 1);
  guide.onboarded = true;
  if (tell) api('/api/config', { method: 'PUT', body: { onboarded: true } }).catch(() => {});
}
export function hidePill() { guide.pillOff = true; save(KG.pillOff, 1); }
// openPalette: the search-and-run palette, over Home (a sheet in the way closes first)
export function openPalette(init = '') {
  const show = () => { ui.paletteInit = init; ui.palette = true; };
  if (ui.sheet) closeSheet().then(show); else show();
}
