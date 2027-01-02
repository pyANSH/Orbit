// SPDX-License-Identifier: GPL-3.0-or-later
// UI state shared by components: which surface is open, the toast (with Undo), and page navigation.
import { saver } from './saver.svelte'; // Orbit power saver forces reduced motion
import { barKey, keepParent, replacesViewer, toggleTarget } from './shell';
import { tick, untrack } from 'svelte';
import { refusalIn } from './access';
import { api } from './api';
import { guideArg, normMarks, type GuideAt, type Mark } from './guide';
import { K, KG, load, save } from './prefs';

export type Sheet = '' | 'inbox' | 'home' | 'tools' | 'settings' | 'shortcuts' | 'player' | 'onboarding' | 'screen' | 'mirror' | 'tour' | 'whatsnew'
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
  access: '' as string, // what its Permissions and work section opens at: 'there' or a permission (openAccess)
  sheet: '' as Sheet,
  sheetArg: '' as string,
  edit: false, canBack: false, visibleButtons: [] as string[],
  palette: false,
  paletteInit: '',
  paletteAsk: false, // open the palette on Claude's last answer
  wide: false, // ≥ 820 px: split panes in Notes and Meetings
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
// Navigation commits synchronously. Only the outgoing picture lingers, with no event handlers or focus.
type Place = { sheet: Sheet; arg: string; device: string; access: string };
const trail: Place[] = [];
let origin: HTMLElement | null = null;
let picture: HTMLElement | undefined;
let ringStart: DOMRect | undefined;
let switching = false;
const ease = 'cubic-bezier(.22,.9,.24,1)';
const motion = () => !reduced() && document.visibilityState === 'visible';
export const currentButton = () => ui.edit ? 'customise' : barKey(ui.sheet, ui.sheetArg, ui.device);

// Only a picture in the actual opener is a valid origin. The active bar
// button replaces its ring with an X until the next render.
function deviceOrigin(button: HTMLElement | null, id: string) {
  if (!button?.isConnected || !button.closest('[data-board-scroll],[data-bar]')) return;
  const ring = button.querySelector('[data-ring="' + CSS.escape(id) + '"]')
    || (button.dataset.bar === 'device:' + id ? button : null);
  const r = ring?.getBoundingClientRect();
  if (!r?.width || !r.height || r.bottom <= 0 || r.top >= innerHeight || r.left >= innerWidth || r.right <= 0) return;
  const home = button.closest('[data-board-scroll]')?.getBoundingClientRect();
  if (home && (r.bottom <= home.top || r.top >= home.bottom)) return;
  return r;
}

function fly(hero: HTMLElement, target: DOMRect, reverse = false, current = 'none') {
  const r = hero.getBoundingClientRect();
  if (!r.width || !r.height) return;
  const x = target.left - r.left + (target.width-r.width)/2;
  const y = target.top - r.top + (target.height-r.height)/2;
  const scale = Math.min(target.width/r.width, target.height/r.height);
  const frames = [{ transform: `translate(${x}px,${y}px) scale(${scale})` }, { transform: current }];
  hero.animate(reverse ? frames.reverse() : frames, { duration: reverse ? 240 : 380, easing: ease });
}

export function enterPage(el: HTMLElement) {
  untrack(() => {
    if (!motion()) return;
    const hero = el.querySelector<HTMLElement>('[data-hero]');
    if (hero && ringStart) fly(hero, ringStart);
    // Keep the board covered when changing devices.
    if (switching && hero) return;
    el.animate([{ opacity: 0.35, transform: hero && ringStart ? 'none' : switching ? 'translateX(26px)' : 'translateY(10px) scale(.96)' },
      { opacity: 1, transform: 'none' }], { duration: switching ? 220 : 320, easing: ease });
  });
}

function leavePage() {
  const el = document.querySelector<HTMLElement>('.board-page');
  if (!el || !motion()) return;
  const copy = picture = el.cloneNode(true) as HTMLElement;
  copy.inert = true;
  copy.setAttribute('aria-hidden', 'true');
  copy.classList.remove('board-page');
  copy.classList.add('leaving');
  copy.querySelectorAll('[id]').forEach(x => x.removeAttribute('id'));
  document.body.append(copy);
  copy.scrollTop = el.scrollTop;
  for (const selector of ['.body', '.dv-scroll', '.strip']) {
    const body = el.querySelector(selector), other = copy.querySelector(selector);
    if (body && other) { other.scrollTop = body.scrollTop; other.scrollLeft = body.scrollLeft; }
  }
  const hero = copy.querySelector<HTMLElement>('[data-hero]');
  const source = el.querySelector<HTMLElement>('[data-hero]');
  const target = ui.device && deviceOrigin(origin, ui.device);
  if (hero && source && target) {
    // Interrupted halfway in, start at the current size and position.
    fly(hero, target, true, getComputedStyle(source).transform);
  }
  const { opacity, transform } = getComputedStyle(el);
  copy.animate([{ opacity, transform }, { opacity: 0, transform: hero && target ? 'none' : 'translateY(12px) scale(.95)' }],
    { duration: 240, easing: ease }).onfinish = () => { copy.remove(); if (picture === copy) picture = undefined; };
}

async function navigate(sheet: Sheet, arg = '', device = '', access = '', source?: HTMLElement, returning = false) {
  const edit = sheet === 'settings' && (arg === 'look' || arg === 'home-look');
  const closing = !sheet && !device;
  const was = !!ui.sheet || !!ui.device;
  if (typeof document !== 'undefined') {
    picture?.remove();
    picture = undefined;
    const button = source || document.activeElement as HTMLElement | null;
    if (!was || source) origin = button?.closest('.pal') ? document.querySelector<HTMLElement>('.shell .find') : button;
    switching = was;
    ringStart = device && motion() ? deviceOrigin(button, device) : undefined;
    if (was && closing) leavePage();
    if (!returning) {
      if (!source && was && !closing && !edit
        && keepParent(ui.sheet,sheet,ui.device,!!button?.closest('.board-page')) && (sheet !== ui.sheet || device !== ui.device)) {
        trail.push({ sheet: ui.sheet, arg: ui.sheetArg, device: ui.device, access: ui.access });
      } else if (!replacesViewer(ui.sheet,sheet)) trail.length = 0;
    }
  }
  ui.canBack = !!trail.length;
  ui.edit = edit;
  ui.device = device;
  ui.access = access;
  ui.sheet = edit ? '' : sheet;
  ui.sheetArg = edit ? '' : arg;
  if (typeof document === 'undefined' || !closing) return;
  await tick();
  if (!currentButton() && !ui.palette) {
    const target = origin?.isConnected && origin !== document.body && origin.getClientRects().length ? origin : document.querySelector<HTMLElement>('[data-board]');
    target?.focus({ preventScroll: true });
    origin = null;
  }
}

export function backPage() {
  const p = trail.pop();
  return p ? navigate(p.sheet, p.arg, p.device, p.access, undefined, true) : closeSheet();
}

export const openDevice = (id: string, source?: HTMLElement) => navigate('', '', id, '', source);
// Stepping replaces the current device, preserving any Back destination.
export const stepDevice = (id: string) => navigate('', '', id, '', undefined, true);
export const openAccess = (id: string, at = 'there') => navigate('', '', id, at);
export const closeDevice = () => ui.device ? navigate('') : Promise.resolve();
export const closeSheet = () => navigate('');
export const openSheet = (s: Sheet, arg = '') => s === 'claude' ? (ui.paletteAsk = true, Promise.resolve(openPalette())) : navigate(s, arg);
export const openCustomise = () => navigate('settings', 'look');

// Intents and deep links always open. Only the bar toggles.
export function pressBar(button: HTMLElement, sheet: Sheet, arg = '', device = '') {
  if (!toggleTarget(currentButton(), barKey(sheet, arg, device))) return ui.sheet === 'phoneapps' ? backPage() : closeSheet();
  return navigate(sheet, arg, device, '', button);
}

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
// openPalette: the search-and-run palette, over the board (close the current page first)
export function openPalette(init = '') {
  const show = () => { ui.paletteInit = init; ui.palette = true; };
  if (ui.sheet) closeSheet().then(show); else show();
}
