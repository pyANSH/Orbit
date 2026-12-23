// SPDX-License-Identifier: GPL-3.0-or-later
// A phone app in a PC window of its own (screen/appwin.ts): shapes, zoom steps and densities, the window's first size,
// the fragment and the requests, what refusals and info records mean, what is remembered, where an app opens.
import { describe, expect, test } from 'vitest';
import {
  APP_BAR, CANT_MS, DPI_MAX, DPI_MIN, SHAPES, ZOOMS, appMemOf, appNews, appStreamQuery, appTitle, appWinArg, appWinRef, appWinSize, aspectBody, cantOf,
  displayBody, dpiOf, newWin, openBody, openPlan, openWhereOf, refusal, shapeOf, sizeBody, withAppMem, withCant, zoomKey, zoomLabel, zoomOf, zoomStep, zoomWheel,
} from '../src/screen/appwin';
import { mirrorInfo } from '../src/screen/mirror';

describe('shapes and zoom', () => {
  test('each shape is even-sized, its long side at most 1600, its density in range at every zoom', () => {
    for (const s of Object.values(SHAPES)) {
      expect(s.w % 2 + s.h % 2).toBe(0);
      expect(Math.max(s.w, s.h)).toBeLessThanOrEqual(1600);
      expect(Math.min(s.w, s.h)).toBeGreaterThanOrEqual(240);
    }
    for (const k of ['phone', 'tablet', 'wide'] as const) for (const z of ZOOMS) {
      const d = dpiOf(k, z);
      expect(d).toBeGreaterThanOrEqual(DPI_MIN);
      expect(d).toBeLessThanOrEqual(DPI_MAX);
    }
    expect(SHAPES.phone).toMatchObject({ w: 720, h: 1600, dpi: 320 }); // 360×800 dp, a phone
    expect(SHAPES.wide.w / SHAPES.wide.h).toBeCloseTo(16 / 9, 2);
    expect(shapeOf('tablet')).toBe('tablet');
    expect(shapeOf('square')).toBe('phone');
    expect(shapeOf('__proto__')).toBe('phone');
  });
  test('zoom: fixed steps, held at the ends, Ctrl+0 back to 100 %', () => {
    expect(ZOOMS).toContain(100);
    expect(zoomStep(100, 1)).toBe(110);
    expect(zoomStep(100, -1)).toBe(90);
    expect(zoomStep(150, 1)).toBe(150);
    expect(zoomStep(67, -1)).toBe(67);
    expect(zoomStep(125, 0)).toBe(100);
    expect(zoomOf(112)).toBe(110);
    expect(zoomOf('nope')).toBe(100);
    expect(zoomOf(999)).toBe(150);
    expect(dpiOf('phone', 100)).toBe(320);
    expect(dpiOf('phone', 150)).toBe(480); // bigger content = a higher density
    expect(dpiOf('wide', 67)).toBe(161);
    expect(zoomLabel(110)).toBe('110 %');
  });
  test('zoom keys: Ctrl (⌘ on a Mac) with = + - _ 0; nothing else', () => {
    const k = (key: string, o: { ctrlKey?: boolean; metaKey?: boolean; altKey?: boolean } = {}) => ({ key, ctrlKey: false, metaKey: false, altKey: false, ...o });
    expect(zoomKey(k('=', { ctrlKey: true }))).toBe(1);
    expect(zoomKey(k('+', { ctrlKey: true }))).toBe(1);
    expect(zoomKey(k('-', { ctrlKey: true }))).toBe(-1);
    expect(zoomKey(k('0', { ctrlKey: true }))).toBe(0);
    expect(zoomKey(k('=', {}))).toBeNull();
    expect(zoomKey(k('=', { ctrlKey: true, altKey: true }))).toBeNull();
    expect(zoomKey(k('=', { metaKey: true }))).toBeNull();
    expect(zoomKey(k('=', { metaKey: true }), true)).toBe(1);
    expect(zoomKey(k('v', { ctrlKey: true }))).toBeNull();
  });
  test('Ctrl+wheel: a notch is a step (up = in); a touchpad’s small deltas add up', () => {
    const w = zoomWheel();
    expect(w(-100)).toBe(1);
    expect(w(100)).toBe(-1);
    expect(w(-40)).toBe(0);
    expect(w(-40)).toBe(0);
    expect(w(-40)).toBe(1);
    expect(w(3, 1)).toBe(0); // lines: 99 px
  });
});

describe('the window', () => {
  test('first size: the shape, under 82 % of the screen’s height and half its width, plus the toolbar', () => {
    const p = appWinSize('phone', 1920, 1040);
    expect(p.h - APP_BAR).toBeLessThanOrEqual(1040 * 0.82);
    expect((p.h - APP_BAR) / p.w).toBeCloseTo(1600 / 720, 1);
    const w = appWinSize('wide', 1920, 1040);
    expect(w.w).toBeLessThanOrEqual(960);
    expect(w.w / (w.h - APP_BAR)).toBeCloseTo(16 / 9, 1);
    expect(appWinSize('phone', 0, 0).w).toBeGreaterThan(100); // no screen size: a sane default
    expect(appWinSize('tablet', 8000, 8000)).toEqual({ w: 1600, h: 1000 + APP_BAR }); // never above the display's own pixels
  });
  test('title, window ids', () => {
    expect(appTitle('YouTube', 'Pixel 8')).toBe('YouTube — Pixel 8');
    const w = newWin();
    expect(w).toMatch(/^[A-Za-z0-9_-]{12}$/);
    expect(newWin(() => new Uint8Array(12))).toBe('AAAAAAAAAAAA');
  });
  test('the fragment and the sheet arg: dev, pkg and win, checked', () => {
    const r = { device: 'px 1&x', pkg: 'com.google.android.youtube', win: 'aB3-_x9z' };
    expect(appWinRef(appWinArg(r))).toEqual(r);
    expect(appWinRef('#launch=t&pop=app&dev=px&pkg=com.x.y&win=abcd')).toEqual({ device: 'px', pkg: 'com.x.y', win: 'abcd' });
    expect(appWinRef('dev=px&pkg=com.x.y&win=abc')).toBeNull(); // win too short
    expect(appWinRef('dev=px&pkg=com.x.y&win=ab%20cd')).toBeNull();
    expect(appWinRef(`dev=px&pkg=com.x.y&win=${'a'.repeat(33)}`)).toBeNull();
    expect(appWinRef('dev=px&pkg=notapackage&win=abcd')).toBeNull();
    expect(appWinRef('dev=&pkg=com.x.y&win=abcd')).toBeNull();
    expect(appWinRef(`dev=${'d'.repeat(129)}&pkg=com.x.y&win=abcd`)).toBeNull();
  });
});

describe('requests', () => {
  test('the stream (A.1): win, app, size, density, bitrate, max', () => {
    const q = new URLSearchParams(appStreamQuery('w1234', 'com.x.y', 'phone', 110));
    expect(Object.fromEntries(q)).toEqual({ win: 'w1234', app: 'com.x.y', w: '720', h: '1600', dpi: '352', kbps: '6000', max: '1600' });
    expect(Object.fromEntries(new URLSearchParams(appStreamQuery('w1234', 'com.x.y', 'wide', 100, 4000)))).toMatchObject({ w: '1600', h: '900', dpi: '240', kbps: '4000', max: '1600' });
  });
  test('the display (A.3): zoom sends the density only, a shape all three', () => {
    expect(displayBody('phone', 125, false)).toEqual({ dpi: 400 });
    expect(displayBody('tablet', 100, true)).toEqual({ w: 1600, h: 1000, dpi: 240 });
  });
  test('the native window (B): open, aspect with the toolbar as padH, size', () => {
    expect(openBody('px', 'com.x.y', 'X — Pixel', { w: 360, h: 836 })).toEqual({ kind: 'app', device: 'px', pkg: 'com.x.y', title: 'X — Pixel', w: 360, h: 836 });
    expect(aspectBody('w1234', 'wide')).toEqual({ win: 'w1234', aspect: [1600, 900], padW: 0, padH: APP_BAR });
    expect(sizeBody('w1234', { w: 800, h: 486 })).toEqual({ win: 'w1234', size: [800, 486] });
  });
});

describe('what the agent says', () => {
  test('refusals before the stream: set up, this phone can’t, too many windows, anything else', () => {
    expect(refusal(409, 'not connected — set up Wireless debugging first')).toBe('setup');
    expect(refusal(409, 'adb isn\'t on this PC — install Android platform-tools')).toBe('setup');
    expect(refusal(409, 'More than one phone is plugged in. Unplug the others.')).toBe('setup');
    expect(refusal(409, 'the Orbithread app on the phone is too old for this — update it')).toBe('phone');
    expect(refusal(409, 'Apps in their own window need Android 10 or newer')).toBe('phone');
    expect(refusal(409, 'this needs android 11')).toBe('phone');
    expect(refusal(409, 'close a phone app window first')).toBe('full');
    expect(refusal(400, 'bad win')).toBe('other');
    expect(refusal(400, 'the Orbithread app on the phone is too old for this — update it')).toBe('other');
    expect(refusal(409, 'something new')).toBe('other');
  });
  test('info records: launched, couldn’t open (the window stays), fatal', () => {
    expect(mirrorInfo({ win: 'w1234', display: 7, fps: 30 })).toEqual({ win: 'w1234', display: 7, fps: 30 });
    expect(mirrorInfo({ win: 'bad win', display: -1, app: 'nope', launched: 'yes' })).toEqual({});
    const launched = mirrorInfo({ app: 'com.x.y', launched: true });
    expect(launched).toEqual({ app: 'com.x.y', launched: true });
    expect(appNews(launched, 'com.x.y')).toEqual({ k: 'launched' });
    expect(appNews(mirrorInfo({ app: 'com.other.app', launched: true }), 'com.x.y')).toBeNull(); // another window's app
    expect(appNews(mirrorInfo({ launched: true }), 'com.x.y')).toEqual({ k: 'launched' });
    expect(appNews(mirrorInfo({ error: 'couldn’t open the app: no launcher activity' }), 'com.x.y')).toEqual({ k: 'noapp', why: 'no launcher activity' });
    expect(appNews(mirrorInfo({ error: "couldn't open the app" }), 'com.x.y')).toEqual({ k: 'noapp', why: '' });
    expect(appNews(mirrorInfo({ error: 'the display went away', fatal: true }), 'com.x.y')).toEqual({ k: 'fatal', why: 'the display went away' });
    expect(appNews(mirrorInfo({ error: 'injector: something' }), 'com.x.y')).toBeNull();
    expect(appNews(mirrorInfo({ fps: 30 }), 'com.x.y')).toBeNull();
  });
});

describe('remembered', () => {
  test('shape and zoom per phone + app; the newest kept, at most 60', () => {
    expect(appMemOf(null, 'px', 'com.x.y')).toEqual({ shape: 'phone', zoom: 100 });
    let m: unknown = withAppMem(null, 'px', 'com.x.y', { shape: 'wide', zoom: 125 });
    expect(appMemOf(m, 'px', 'com.x.y')).toEqual({ shape: 'wide', zoom: 125 });
    expect(appMemOf(m, 'px2', 'com.x.y')).toEqual({ shape: 'phone', zoom: 100 });
    expect(appMemOf({ 'px\ncom.x.y': { shape: 'odd', zoom: 'x' } }, 'px', 'com.x.y')).toEqual({ shape: 'phone', zoom: 100 });
    for (let i = 0; i < 70; i++) m = withAppMem(m, 'px', `com.a${i}.b`, { shape: 'tablet', zoom: 90 });
    const keys = Object.keys(m as object);
    expect(keys).toHaveLength(60);
    expect(keys[keys.length - 1]).toBe('px\ncom.a69.b');
    expect(appMemOf(m, 'px', 'com.x.y')).toEqual({ shape: 'phone', zoom: 100 }); // the oldest went
  });
  test('a phone that refused app windows: kept 12 h, then forgotten', () => {
    const now = 1_000_000_000;
    const raw = withCant(null, 'px', { why: 'too old', at: now }, now);
    expect(cantOf(raw, 'px', now + 1000)).toEqual({ why: 'too old', at: now });
    expect(cantOf(raw, 'px', now + CANT_MS + 1)).toBeNull();
    expect(cantOf(raw, 'other', now)).toBeNull();
    expect(cantOf({ px: { why: 3, at: 'x' } }, 'px', now)).toBeNull();
    expect(withCant(raw, 'px', null, now)).toEqual({});
    expect(Object.keys(withCant(raw, 'px2', { why: 'old Android', at: now + CANT_MS }, now + CANT_MS + 5))).toEqual(['px2']); // the stale one drops
  });
});

describe('where a phone app opens', () => {
  test('the setting, and the fallback while the phone can’t (said once)', () => {
    expect(openWhereOf(null)).toBe('window');
    expect(openWhereOf('screen')).toBe('screen');
    expect(openWhereOf('elsewhere')).toBe('window');
    const cant = { why: 'the Orbithread app on the phone is too old for this — update it', at: 1 };
    expect(openPlan('auto', 'window', null)).toEqual({ to: 'window', tell: '' });
    expect(openPlan('auto', 'screen', null)).toEqual({ to: 'screen', tell: '' });
    expect(openPlan('auto', 'window', cant)).toEqual({ to: 'screen', tell: cant.why });
    expect(openPlan('auto', 'window', { ...cant, told: true })).toEqual({ to: 'screen', tell: '' });
    expect(openPlan('window', 'screen', cant)).toEqual({ to: 'window', tell: '' }); // asked for a window: it tries
  });
});
