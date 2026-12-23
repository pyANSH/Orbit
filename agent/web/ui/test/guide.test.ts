// SPDX-License-Identifier: GPL-3.0-or-later
// The guide: version compare, when What's new opens by itself, quick-start completion, tour timing, the launcher.
import { describe, expect, test } from 'vitest';
import { readFileSync } from 'node:fs';
import {
  MAX_NEW, RELEASES, STEP_IDS, TOUR_FEATURES, TOUR_IDS, TOUR_MS, TOUR_SCENES, cmpVersion, guideArg, guideSlides, hasOtherPC, hasPhone,
  INTRO_DAYS, introShown, launcherShown, newReleases, normMarks, parseGuideArg, parseVersion, quickSteps, releaseSlides, setupState, shouldShowWhatsNew, startIndex, stepScene,
  swipeDir, tourCounter, tourScenes, tourTiming, unseen, type Release, type StepCtx,
} from '../src/lib/guide';
import { I } from '../src/lib/icons';
import tour from '../src/lib/shared/tour.json';
import type { Device } from '../src/lib/types';

const SELF = 'self';
const desk: Device = { id: SELF, name: 'Desk', kind: 'pc', source: 'self', agent: true, online: true };
const lap: Device = { id: 'lap', name: 'Laptop', kind: 'laptop', source: 'agent', agent: true, online: false };
const phone: Device = { id: 'px', name: 'Pixel', kind: 'phone', source: 'report', online: true, actions: ['ring'] };
const tsPhone: Device = { id: 'ts', name: 'Old phone', kind: 'phone', source: 'tailscale', online: true };
const buds: Device = { id: 'acc:b', name: 'Buds', kind: 'earbuds', source: 'accessory', parentId: 'px' };
const OFF = { calls: false, notifications: false, screen: false };
const ctx = (o: Partial<StepCtx> = {}): StepCtx => ({ devices: [desk], selfId: SELF, mods: OFF, scenes: 0, marks: [], ...o });
const state = (c: StepCtx) => Object.fromEntries(quickSteps(c).map((s) => [s.id, [s.done, s.need]]));

describe('setup done', () => {
  test('the PC remembers it for every window and browser', () => {
    expect(setupState(true, false)).toEqual({ done: true, tell: false }); // finished in another window: skip setup here
    expect(setupState(true, true)).toEqual({ done: true, tell: false });
    expect(setupState(undefined, false)).toEqual({ done: false, tell: false }); // a fresh PC shows setup
    expect(setupState(false, true)).toEqual({ done: true, tell: true }); // finished before the PC kept it: tell the PC
    expect(setupState('true', false).done).toBe(false);
  });
});

describe('versions', () => {
  test('parse', () => {
    expect(parseVersion('3.4.1')).toEqual([3, 4, 1]);
    expect(parseVersion('v3.4')).toEqual([3, 4, 0]);
    expect(parseVersion('3.4.0-beta.2')).toEqual([3, 4, 0]);
    for (const v of ['', 'dev', null, undefined, {}]) expect(parseVersion(v)).toBeNull();
  });
  test('compare: numeric, not lexical; missing parts are 0; unparseable is oldest', () => {
    expect(cmpVersion('3.10', '3.9')).toBeGreaterThan(0);
    expect(cmpVersion('3.4', '3.4.0')).toBe(0);
    expect(cmpVersion('3.4.1', '3.4')).toBeGreaterThan(0);
    expect(cmpVersion('3.3.9', '3.4')).toBeLessThan(0);
    expect(cmpVersion('dev', '3.1')).toBeLessThan(0);
    expect(cmpVersion('3.1', '')).toBeGreaterThan(0);
    expect(cmpVersion('', 'dev')).toBe(0);
  });
});

describe("what's new", () => {
  test('release notes: newest first, every item one short line with an icon', () => {
    for (let k = 1; k < RELEASES.length; k++) expect(cmpVersion(RELEASES[k - 1].v, RELEASES[k].v)).toBeGreaterThan(0);
    for (const r of RELEASES) for (const it of r.items) { expect(it.icon).toBeTruthy(); expect(it.text.length).toBeLessThanOrEqual(80); }
  });
  test('slides: optional; when there, 2–6 word headlines, one short line, known icons, art a drawn tour scene', () => {
    const words = (t: string) => t.split(/\s+/).filter((w) => w && !/^[&—–-]$/.test(w));
    for (const r of RELEASES) {
      for (const it of r.items) expect(Object.hasOwn(I, it.icon), `${r.v}: ${it.icon}`).toBe(true);
      if (r.slides === undefined) continue;
      expect(Array.isArray(r.slides), r.v).toBe(true);
      for (const sl of r.slides) {
        expect(Object.hasOwn(I, sl.icon), `${r.v}: ${sl.icon}`).toBe(true);
        expect(words(sl.h).length, sl.h).toBeGreaterThanOrEqual(2);
        expect(words(sl.h).length, sl.h).toBeLessThanOrEqual(6);
        expect(sl.p.length, sl.p).toBeLessThanOrEqual(90);
        if (sl.art !== undefined) expect(TOUR_IDS.slice(0, -1), sl.art).toContain(sl.art);
      }
    }
    expect(RELEASES[0].slides?.length).toBeGreaterThan(0); // the newest release has slides
  });
  test('unseen: newer than last seen, not newer than the running version', () => {
    expect(unseen('3.1.0', '3.4.0').map((r) => r.v)).toEqual(['3.4', '3.3']);
    expect(unseen('3.3.2', '3.3.5')).toEqual([]);
    expect(unseen('', '3.3.0').map((r) => r.v)).toEqual(['3.3', '3.1']); // upgrade from a build without the guide
    expect(unseen('3.1', 'dev')).toEqual([]);
  });
  const show = (o: Partial<Parameters<typeof shouldShowWhatsNew>[0]>) =>
    shouldShowWhatsNew({ current: '3.4.0', lastSeen: '3.3.1', onboarded: true, busy: false, ...o });
  test('opens once after an update', () => {
    expect(show({})).toBe(true);
    expect(show({ lastSeen: '3.4.0' })).toBe(false); // already seen
    expect(show({ lastSeen: '3.4.2' })).toBe(false); // downgrade
    expect(show({ current: '3.4.1', lastSeen: '3.4.0' })).toBe(false); // a patch with no new notes
    expect(show({ lastSeen: '' })).toBe(true); // first version with the guide, after an upgrade
  });
  test('never on first run, over something else, or for a dev build', () => {
    expect(show({ onboarded: false })).toBe(false);
    expect(show({ busy: true })).toBe(false);
    expect(show({ current: 'dev' })).toBe(false);
    expect(show({ current: '' })).toBe(false);
  });
});

describe('quick start', () => {
  test('a fresh PC: nothing done, ring waits for a phone, remote for another PC', () => {
    const s = state(ctx());
    expect(Object.keys(s)).toEqual(STEP_IDS);
    expect(s).toEqual({ phone: [false, ''], perms: [false, ''], ring: [false, 'phone'], palette: [false, ''], modules: [false, ''], shortcut: [false, ''], remote: [false, 'pc'] });
  });
  test('a paired phone counts; a plain Tailscale phone or an accessory does not', () => {
    expect(hasPhone([desk, tsPhone, buds])).toBe(false);
    expect(hasPhone([desk, { ...phone, note: 'not paired' }])).toBe(false);
    expect(hasPhone([desk, phone])).toBe(true);
    expect(state(ctx({ devices: [desk, phone] })).ring).toEqual([false, '']);
  });
  test('another PC counts even offline; this PC does not', () => {
    expect(hasOtherPC([desk], SELF)).toBe(false);
    expect(hasOtherPC([desk, lap], SELF)).toBe(true);
    expect(state(ctx({ devices: [desk, lap] })).remote).toEqual([false, 'labs']);
    expect(state(ctx({ devices: [desk, lap], mods: { ...OFF, screen: true } })).remote).toEqual([false, '']);
  });
  test('permissions: done once Settings → Permissions was opened', () => {
    expect(state(ctx()).perms).toEqual([false, '']);
    expect(state(ctx({ marks: ['perms'] })).perms).toEqual([true, '']);
    expect(STEP_IDS[1]).toBe('perms'); // right after pairing a phone
  });
  test('done from data and from marks', () => {
    const s = state(ctx({ devices: [desk, lap, phone], mods: { calls: false, notifications: true, screen: true }, scenes: 2, marks: ['ring', 'palette', 'screen', 'perms'] }));
    expect(Object.values(s).every(([done, need]) => done && need === '')).toBe(true);
    expect(state(ctx({ mods: { ...OFF, calls: true } })).modules[0]).toBe(true);
  });
  test('tolerates junk', () => {
    expect(quickSteps(ctx({ devices: null as unknown as Device[] })).length).toBe(7);
    expect(normMarks(['ring', 'ring', 'nope', 3, 'screen', 'perms'])).toEqual(['ring', 'screen', 'perms']);
    expect(normMarks('ring')).toEqual([]);
  });
});

describe('tour', () => {
  test('timing: auto-advance normally, still frames and manual with reduced motion', () => {
    expect(tourTiming(false)).toEqual({ auto: true, ms: TOUR_MS, still: false });
    expect(tourTiming(true)).toEqual({ auto: false, ms: 0, still: true });
    expect(TOUR_MS).toBeGreaterThanOrEqual(3000);
  });
  test('stepScene clamps to the ends', () => {
    expect(stepScene(0, 1, 6)).toBe(1);
    expect(stepScene(5, 1, 6)).toBe(5);
    expect(stepScene(0, -1, 6)).toBe(0);
    expect(stepScene(NaN, 2, 6)).toBe(2);
  });
  // words of a headline / label, not counting '&' or a dash
  const words = (s: string) => s.split(/\s+/).filter((w) => w && !/^[&—–-]$/.test(w));
  test('scenes: all of shared/tour.json, unique ids, a 2–5 word headline and one short line each, the palette key filled in', () => {
    const s = tourScenes('Ctrl');
    expect(TOUR_SCENES).toBe(tour.scenes.length);
    expect(TOUR_SCENES).toBe(14); // 5.1 took out the Focus scene
    expect(TOUR_IDS).not.toContain('focus');
    expect(s.length).toBe(TOUR_SCENES);
    expect(s.map((x) => x.id)).toEqual(TOUR_IDS);
    expect(new Set(TOUR_IDS).size).toBe(TOUR_SCENES);
    expect(new Set(s.map((x) => x.h)).size).toBe(s.length);
    for (const { id, icon, h, p } of s) {
      expect(id, h).toMatch(/^[a-z][a-z0-9_]*$/);
      expect(Object.hasOwn(I, icon), `${id}: ${icon}`).toBe(true);
      expect(words(h).length, h).toBeGreaterThanOrEqual(2);
      expect(words(h).length, h).toBeLessThanOrEqual(5);
      expect(p.length, p).toBeLessThanOrEqual(90);
      expect(p).not.toMatch(/\n/);
      expect(h + p, id).not.toMatch(/\{mod\}/);
    }
    // the palette key: every {mod} in the JSON is filled in, for Ctrl and for ⌘
    const raw = tour.scenes.findIndex((x) => x.p.includes('{mod}'));
    expect(raw).toBeGreaterThanOrEqual(0);
    expect(s[raw].p).toContain('Ctrl K');
    expect(tourScenes('⌘')[raw].p).toContain('⌘ K');
    expect(TOUR_IDS[TOUR_SCENES - 1]).toBe('wall');
    expect(s[s.length - 1].h).toBe('And everything else');
  });
  test('art: TourArt draws every scene but the last (the feature wall) by its id, each with its own keyframes', () => {
    const src = readFileSync(new URL('../src/components/TourArt.svelte', import.meta.url), 'utf8');
    const drawn = [...src.matchAll(/\{[#:](?:else )?if id === '([a-z0-9_]+)'\}/g)].map((m) => m[1]);
    expect(drawn.length).toBe(new Set(drawn).size);
    expect([...drawn].sort()).toEqual(TOUR_IDS.slice(0, -1).sort()); // none missing, none unused, none falling through to the wall
    expect(src).toMatch(/\{:else if wall\}/);
    expect(src).toMatch(/scene >= TOUR_SCENES - 1/);
    for (const id of TOUR_IDS.slice(0, -1)) {
      expect(src, id).toMatch(new RegExp(`\\.${id}-[a-z]`));
      expect(src, id).toMatch(new RegExp(`@keyframes ${id}-[a-z]`));
    }
  });
  test('feature wall: 16–20 chips, each a known icon and 1–4 short words, no repeats', () => {
    expect(TOUR_FEATURES.length).toBeGreaterThanOrEqual(16);
    expect(TOUR_FEATURES.length).toBeLessThanOrEqual(20);
    expect(TOUR_FEATURES.length % 2).toBe(0); // two full columns in the flyout
    expect(new Set(TOUR_FEATURES.map((f) => f.label)).size).toBe(TOUR_FEATURES.length);
    for (const f of TOUR_FEATURES) {
      expect(Object.hasOwn(I, f.icon), f.icon).toBe(true);
      expect(f.label.length, f.label).toBeLessThanOrEqual(22);
      expect(words(f.label).length, f.label).toBeGreaterThanOrEqual(1);
      expect(words(f.label).length, f.label).toBeLessThanOrEqual(4);
    }
    expect(TOUR_FEATURES.filter((f) => f.kbd).length).toBe(1); // the palette chip shows Ctrl K / ⌘K
    expect(TOUR_FEATURES).toEqual(tour.features);
  });
  test('counter: 1-based, clamped', () => {
    expect(tourCounter(5, TOUR_SCENES)).toBe(`6 / ${TOUR_SCENES}`);
    expect(tourCounter(0, TOUR_SCENES)).toBe(`1 / ${TOUR_SCENES}`);
    expect(tourCounter(99, TOUR_SCENES)).toBe(`${TOUR_SCENES} / ${TOUR_SCENES}`);
    expect(tourCounter(NaN, TOUR_SCENES)).toBe(`1 / ${TOUR_SCENES}`);
    expect(stepScene(TOUR_SCENES - 1, 1, TOUR_SCENES)).toBe(TOUR_SCENES - 1); // the tour stops on the wall
  });
  test('swipe: far enough and mostly sideways', () => {
    expect(swipeDir(-80, 10)).toBe(1);
    expect(swipeDir(80, 10)).toBe(-1);
    expect(swipeDir(30, 0)).toBe(0);
    expect(swipeDir(-60, 70)).toBe(0); // a scroll
  });
  test('launcher: after onboarding, not dismissed, nothing on top', () => {
    const o = { dismissed: false, onboarded: true, overlay: false, deviceOpen: false, wide: false, intro: true };
    expect(launcherShown(o)).toBe(true);
    expect(launcherShown({ ...o, intro: false })).toBe(false); // the introduction's week is over
    expect(launcherShown({ ...o, dismissed: true })).toBe(false);
    expect(launcherShown({ ...o, onboarded: false })).toBe(false);
    expect(launcherShown({ ...o, overlay: true })).toBe(false);
    expect(launcherShown({ ...o, deviceOpen: true })).toBe(false); // the flyout shows the device view instead
    expect(launcherShown({ ...o, deviceOpen: true, wide: true })).toBe(true);
  });
  test('introduction: shown for a week from first seen', () => {
    const day = 86_400_000, t0 = Date.UTC(2026, 11, 1);
    expect(INTRO_DAYS).toBe(7);
    expect(introShown(0, t0)).toBe(true); // not seen yet
    expect(introShown(undefined, t0)).toBe(true);
    expect(introShown('junk', t0)).toBe(true);
    expect(introShown(t0, t0)).toBe(true);
    expect(introShown(t0, t0 + 7 * day - 1)).toBe(true);
    expect(introShown(t0, t0 + 7 * day)).toBe(false);
    expect(introShown(t0, t0 + 30 * day)).toBe(false);
    expect(introShown(t0 + day, t0)).toBe(true); // a clock set back: not hidden early
  });
});

const R = (v: string, slides = false): Release => ({ v, title: `T${v}`, items: [{ icon: 'pc', text: `i${v}` }, { icon: 'phone', text: `j${v}` }],
  ...(slides ? { slides: [{ icon: 'mic', h: `A ${v}`, p: 'a', art: 'audio' }, { icon: 'shield', h: `B ${v}`, p: 'b' }] } : {}) });
const LIST = [R('5.2', true), R('5.1'), R('5.0', true), R('4.9'), R('4.8')];

describe('slideshow', () => {
  test('arg: where it opens, and the version seen before', () => {
    expect(parseGuideArg('new@3.4.0')).toEqual({ at: 'new', prev: '3.4.0' });
    expect(parseGuideArg('new@')).toEqual({ at: 'new', prev: '' });
    expect(parseGuideArg('start')).toEqual({ at: 'start', prev: null });
    expect(parseGuideArg('first')).toEqual({ at: 'first', prev: null });
    for (const junk of ['', 'nope', null, undefined, 'pair']) expect(parseGuideArg(junk).at).toBe('tour');
    expect(parseGuideArg(guideArg('new', '4.1'))).toEqual({ at: 'new', prev: '4.1' });
    expect(guideArg('tour')).toBe('tour');
  });
  test('new releases: unseen ones (at most MAX_NEW), the latest when asked with nothing unseen, none on first run', () => {
    expect(newReleases('new', '5.0', '5.2', LIST).map((r) => r.v)).toEqual(['5.2', '5.1']);
    expect(newReleases('new', '', '5.2', LIST).length).toBe(MAX_NEW); // upgrade from a build without the guide
    expect(newReleases('new', '5.2', '5.2', LIST).map((r) => r.v)).toEqual(['5.2']); // header "What's new": the latest
    expect(newReleases('new', '5.1', '5.1.3', LIST).map((r) => r.v)).toEqual(['5.1']); // never newer than running
    expect(newReleases('new', '', 'dev', LIST).map((r) => r.v)).toEqual(['5.2']); // dev build: the newest
    expect(newReleases('tour', '5.2', '5.2', LIST)).toEqual([]); // the pill: only what is unseen
    expect(newReleases('tour', '5.1', '5.2', LIST).map((r) => r.v)).toEqual(['5.2']);
    expect(newReleases('first', '', '5.2', LIST)).toEqual([]);
  });
  test('release slides: its own (art → TourArt index), else one card of notes', () => {
    const own = releaseSlides(LIST[0], true);
    expect(own.map((x) => [x.kind, x.h, x.v, x.fresh])).toEqual([['new', 'A 5.2', '5.2', true], ['new', 'B 5.2', '5.2', true]]);
    expect(own[0].art).toBe(TOUR_IDS.indexOf('audio'));
    expect(own[1].art).toBe(-1);
    const card = releaseSlides(LIST[1], false);
    expect(card).toHaveLength(1);
    expect(card[0]).toMatchObject({ kind: 'new', h: 'T5.1', art: -1, fresh: false, items: LIST[1].items });
  });
  test('order: new (newest first) → every tour scene → Quick start; unique keys', () => {
    const sl = guideSlides({ mod: 'Ctrl', releases: newReleases('new', '5.0', '5.2', LIST), fresh: ['5.2', '5.1'] });
    expect(sl.map((x) => x.kind)).toEqual(['new', 'new', 'new', ...TOUR_IDS.map(() => 'scene'), 'start']);
    expect(sl.slice(0, 3).map((x) => x.v)).toEqual(['5.2', '5.2', '5.1']);
    expect(sl.filter((x) => x.kind === 'scene').map((x) => x.key)).toEqual(TOUR_IDS);
    expect(sl.filter((x) => x.kind === 'scene').map((x) => x.art)).toEqual(TOUR_IDS.map((_, k) => k));
    expect(new Set(sl.map((x) => x.key)).size).toBe(sl.length);
    expect(sl.at(-1)).toMatchObject({ kind: 'start', h: 'Quick start' });
    // the real notes: after an update from 4.1.6 the newest release's own slides lead
    const real = guideSlides({ mod: 'Ctrl', releases: newReleases('new', '4.1.6', RELEASES[0].v), fresh: [RELEASES[0].v] });
    expect(real[0]).toMatchObject({ kind: 'new', v: RELEASES[0].v, fresh: true, h: RELEASES[0].slides![0].h });
  });
  test('opens on: new → first slide, tour → first scene, start → Quick start; first run has no "New in"', () => {
    const withNew = guideSlides({ mod: 'Ctrl', releases: [LIST[0]], fresh: [] });
    expect(startIndex(withNew, 'new')).toBe(0);
    expect(startIndex(withNew, 'tour')).toBe(2);
    expect(startIndex(withNew, 'start')).toBe(withNew.length - 1);
    const none = guideSlides({ mod: 'Ctrl', releases: newReleases('first', '', '5.2', LIST), fresh: [] });
    expect(startIndex(none, 'first')).toBe(0);
    expect(none[0].kind).toBe('scene');
  });
});
