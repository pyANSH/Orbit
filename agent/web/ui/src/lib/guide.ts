// SPDX-License-Identifier: GPL-3.0-or-later
// The guide: one story-style slideshow (Tour.svelte) — "New in X" slides for versions not seen yet, then what Orbit
// does (animated scenes), then Quick start (a checklist, permissions included) — plus the full changelog
// (WhatsNew.svelte). Pure logic only — version compare, when the slideshow opens by itself, which slides it shows,
// quick-start completion from the live device list, tour timing. The reactive bits (marks, launcher) live in
// ui.svelte.ts; the pages are Tour / QuickSteps / WhatsNew.svelte.
import { isAcc, isPC, isPhone, isSelf, unpaired } from './devices';
import type { Device } from './types';
import releases from './shared/releases.json';
import tour from './shared/tour.json';

// ---- versions ----

// parseVersion: "3.4.1", "v3.4", "3.4.0-beta.2" → [3, 4, 1]; null when there is no leading number ("dev", "").
export function parseVersion(v: unknown): number[] | null {
  const m = /^\s*v?(\d+)(?:\.(\d+))?(?:\.(\d+))?/.exec(String(v ?? ''));
  return m ? [Number(m[1]), Number(m[2] || 0), Number(m[3] || 0)] : null;
}

// cmpVersion: <0, 0, >0 like a sort comparator. Unparseable versions sort first (older than anything).
export function cmpVersion(a: unknown, b: unknown): number {
  const x = parseVersion(a), y = parseVersion(b);
  if (!x || !y) return (x ? 1 : 0) - (y ? 1 : 0);
  for (let i = 0; i < 3; i++) if (x[i] !== y[i]) return x[i] - y[i];
  return 0;
}

// ---- What's new ----

export interface NoteItem { icon: string; text: string }
// A "New in X" slide: an icon from lib/icons.ts, a 2–6 word headline, one line (≤ 90 chars); art = a TourArt scene
// id (shared/tour.json) to animate it, else a plain icon card.
export interface ReleaseSlide { icon: string; h: string; p: string; art?: string }
export interface Release { v: string; title: string; items: NoteItem[]; slides?: ReleaseSlide[] }

// Newest first, in shared/releases.json, shared with the phone app (android/app/build.gradle.kts bundles it).
// One line per item (≤ 80 chars), an icon from lib/icons.ts each. `slides` is optional (older apps ignore it).
export const RELEASES: Release[] = releases;

// unseen: releases newer than the last version seen, up to the running one. An empty lastSeen (an upgrade from a
// build without What's new) counts as "saw nothing".
export function unseen(lastSeen: unknown, current: unknown, list: Release[] = RELEASES): Release[] {
  if (!parseVersion(current)) return [];
  return list.filter((r) => cmpVersion(r.v, lastSeen) > 0 && cmpVersion(r.v, current) <= 0);
}

// shouldShowWhatsNew: open the slideshow (its "New in" slides) by itself once after the version changes. Never on first run (Onboarding
// handles that), never over another sheet / the palette / the screen viewer (the caller retries when they close),
// never for a dev build without a version, never when nothing new has notes.
export function shouldShowWhatsNew(o: { current: unknown; lastSeen: unknown; onboarded: boolean; busy: boolean }): boolean {
  if (!o.onboarded || o.busy || !parseVersion(o.current)) return false;
  if (parseVersion(o.lastSeen) && cmpVersion(o.current, o.lastSeen) <= 0) return false;
  return unseen(o.lastSeen, o.current).length > 0;
}

// setupState (first-run pages): setup is done when this PC says so (boot JSON "onboarded": the agent keeps it for
// every window and browser) or when this browser finished it before the PC kept it; tell: hand that to the PC.
export function setupState(pc: unknown, browser: boolean): { done: boolean; tell: boolean } {
  return { done: pc === true || browser, tell: browser && pc !== true };
}

// ---- Quick start ----

export type StepId = 'phone' | 'perms' | 'ring' | 'palette' | 'modules' | 'shortcut' | 'remote';
export const STEP_IDS: StepId[] = ['phone', 'perms', 'ring', 'palette', 'modules', 'shortcut', 'remote'];
// what a step waits for before it can be tried: a phone, another PC, the Labs switch
export type Need = '' | 'phone' | 'pc' | 'labs';
export interface StepState { id: StepId; done: boolean; need: Need }
export interface StepCtx {
  devices: Device[]; selfId: string; mods: { calls: boolean; notifications: boolean; screen: boolean };
  scenes: number; marks: readonly string[];
}

export const hasPhone = (ds: Device[]) => ds.some((d) => isPhone(d) && d.source === 'report' && !unpaired(d));
export const hasOtherPC = (ds: Device[], selfId: string) => ds.some((d) => isPC(d, selfId) && !isSelf(d, selfId) && !isAcc(d) && !unpaired(d));

// quickSteps: each step's state from real data where there is some (paired devices, modules, scenes), else from
// marks remembered when it was tried (palette opened, phone rung, a screen opened, Settings → Permissions seen).
export function quickSteps(c: StepCtx): StepState[] {
  const ds = Array.isArray(c.devices) ? c.devices.filter(Boolean) : [];
  const phone = hasPhone(ds), pc = hasOtherPC(ds, c.selfId), m = new Set(c.marks);
  const st: Record<StepId, [boolean, Need]> = {
    phone: [phone, ''],
    perms: [m.has('perms'), ''],
    ring: [m.has('ring'), phone ? '' : 'phone'],
    palette: [m.has('palette'), ''],
    modules: [!!(c.mods.calls || c.mods.notifications), ''],
    shortcut: [c.scenes > 0, ''],
    remote: [m.has('screen'), !pc ? 'pc' : !c.mods.screen ? 'labs' : ''],
  };
  return STEP_IDS.map((id) => ({ id, done: st[id][0], need: st[id][0] ? '' : st[id][1] }));
}

export const MARKS = ['ring', 'palette', 'screen', 'perms'] as const;
export type Mark = (typeof MARKS)[number];
// normMarks: known mark ids only, once each (they come from localStorage).
export const normMarks = (v: unknown): string[] =>
  [...new Set((Array.isArray(v) ? v : []).filter((x): x is string => (MARKS as readonly string[]).includes(x)))];

// ---- Tour ----

export const TOUR_MS = 4500;
// tourTiming: with reduced motion the tour shows still frames and waits for the user; otherwise every scene
// auto-advances after TOUR_MS (paused while hovered / focused).
export const tourTiming = (reduced: boolean) => ({ auto: !reduced, ms: reduced ? 0 : TOUR_MS, still: reduced });
// stepScene: the next scene index, clamped to the ends (the tour stops on its last scene).
export const stepScene = (i: number, d: number, n: number) => Math.max(0, Math.min(n - 1, (Number.isFinite(i) ? i : 0) + d));
// swipeDir: a horizontal swipe of at least 40 px that is more sideways than vertical → +1 (next) / -1 (back), else 0.
export function swipeDir(dx: number, dy: number): -1 | 0 | 1 {
  if (Math.abs(dx) < 40 || Math.abs(dx) < Math.abs(dy) * 1.2) return 0;
  return dx < 0 ? 1 : -1;
}

// The tour's scenes in order, in shared/tour.json (shared with the phone app): an id, an icon from lib/icons.ts, a
// headline (2–5 words) and one short line (≤ 90 chars) each, everyday life first; `{mod}` is the palette key (Ctrl / ⌘).
// TourArt draws each scene by its id; the last scene ("wall") is the feature wall (TOUR_FEATURES) and ends the tour.
export interface TourScene { id: string; icon: string; h: string; p: string }
const fill = (s: string, mod: string) => s.replaceAll('{mod}', mod);
export const tourScenes = (mod: string): TourScene[] =>
  tour.scenes.map((s) => ({ id: s.id, icon: s.icon, h: fill(s.h, mod), p: fill(s.p, mod) }));
export const TOUR_IDS: string[] = tour.scenes.map((s) => s.id);
export const TOUR_SCENES = TOUR_IDS.length;
// tourCounter: "6 / 27" for scene index 5 (clamped like stepScene).
export const tourCounter = (i: number, n: number) => `${stepScene(i, 0, n) + 1} / ${n}`;

// The feature wall (the tour's last scene): what the other scenes don't show, an icon from lib/icons.ts and 1–3
// words each; 16 = 8 rows of 2 in the 400 px flyout, inside the scene box. kbd: the chip ends with the palette
// shortcut (Ctrl K / ⌘K). Also in shared/tour.json.
export interface TourFeature { icon: string; label: string; kbd?: boolean }
export const TOUR_FEATURES: TourFeature[] = tour.features;

// ---- the slideshow: New in X → what Orbit does → Quick start ----

// Where the slideshow opens (the sheet arg, Tour.svelte): new = the "New in" slides (after an update, header / About
// "What's new"); tour = the first capability scene (the pill, "What can Orbit do?"); start = Quick start; first =
// right after Onboarding (no "New in" slides). "new@3.4.0" carries the version seen before (App's auto-open).
export type GuideAt = 'new' | 'tour' | 'start' | 'first';
const AT: GuideAt[] = ['new', 'tour', 'start', 'first'];
export function parseGuideArg(arg: unknown): { at: GuideAt; prev: string | null } {
  const s = String(arg ?? ''), k = s.indexOf('@');
  const at = (k >= 0 ? s.slice(0, k) : s) as GuideAt;
  return { at: AT.includes(at) ? at : 'tour', prev: k >= 0 ? s.slice(k + 1) : null };
}
export const guideArg = (at: GuideAt, prev?: string | null) => (prev == null ? at : `${at}@${prev}`);

// at most this many versions get "New in" slides (an upgrade over many versions); the rest are in the changelog
export const MAX_NEW = 3;

// newReleases: the versions the "New in" slides cover — the unseen ones, newest first; asked for explicitly
// (at = new) with nothing unseen, the latest one up to the running version (any, for a dev build).
export function newReleases(at: GuideAt, lastSeen: unknown, current: unknown, list: Release[] = RELEASES): Release[] {
  if (at === 'first') return [];
  const u = unseen(lastSeen, current, list);
  if (u.length || at !== 'new') return u.slice(0, MAX_NEW);
  return (parseVersion(current) ? list.filter((r) => cmpVersion(r.v, current) <= 0) : list).slice(0, 1);
}

export type SlideKind = 'new' | 'scene' | 'start';
export interface Slide {
  kind: SlideKind; key: string; icon: string; h: string; p: string;
  art: number; // TourArt scene index; -1 = no TourArt (a "New in" icon card, or Quick start)
  v?: string; fresh?: boolean; // "New in" slides: the version, and whether it is unseen (the New badge)
  items?: NoteItem[]; // a release without slides: one card listing its notes
}

const artOf = (id: string | undefined) => (id ? TOUR_IDS.indexOf(id) : -1);

// releaseSlides: a release's own slides, or one card with its title and first notes when it has none.
export function releaseSlides(r: Release, fresh: boolean): Slide[] {
  const base = { kind: 'new' as const, v: r.v, fresh };
  if (r.slides?.length) {
    return r.slides.map((s, k) => ({ ...base, key: `${r.v}:${k}`, icon: s.icon, h: s.h, p: s.p, art: artOf(s.art) }));
  }
  return [{ ...base, key: `${r.v}:0`, icon: r.items[0]?.icon || 'sparkles', h: r.title, p: '', art: -1, items: r.items.slice(0, 5) }];
}

export const START_SLIDE: Omit<Slide, 'art'> = {
  kind: 'start', key: 'start', icon: 'list_checks', h: 'Quick start', p: 'A few minutes, and your devices feel like one.',
};

// guideSlides: every slide in order — "New in" (newest first), the tour's scenes, Quick start last.
export function guideSlides(o: { mod: string; releases: Release[]; fresh: readonly string[] }): Slide[] {
  const fresh = new Set(o.fresh);
  return [
    ...o.releases.flatMap((r) => releaseSlides(r, fresh.has(r.v))),
    ...tourScenes(o.mod).map((s, k): Slide => ({ kind: 'scene', key: s.id, icon: s.icon, h: s.h, p: s.p, art: k })),
    { ...START_SLIDE, art: -1 },
  ];
}

// startIndex: the slide the slideshow opens on.
export function startIndex(slides: Slide[], at: GuideAt): number {
  if (at === 'start') return Math.max(0, slides.length - 1);
  if (at === 'tour') return Math.max(0, slides.findIndex((s) => s.kind === 'scene'));
  return 0;
}

// ---- the introduction on Home: a week, then out of the way ----

// Quick start, What's new and "What can Orbit do?" (the header's help menu and the corner pill) are an introduction:
// they leave Home INTRO_DAYS after this browser first showed them (the Tour stays in Settings → About).
export const INTRO_DAYS = 7;
const DAY_MS = 86_400_000;
// introShown: no first-seen time yet (or one from the future: a clock set back) → still shown.
export function introShown(firstSeen: unknown, now: number): boolean {
  const t = Number(firstSeen);
  if (!Number.isFinite(t) || t <= 0 || t > now) return true;
  return now - t < INTRO_DAYS * DAY_MS;
}

// launcherShown: the corner "What can Orbit do?" pill — after onboarding, during the introduction, not dismissed, nothing else on top.
export const launcherShown = (o: { dismissed: boolean; onboarded: boolean; overlay: boolean; deviceOpen: boolean; wide: boolean; intro: boolean }) =>
  !o.dismissed && o.onboarded && o.intro && !o.overlay && (o.wide || !o.deviceOpen);
