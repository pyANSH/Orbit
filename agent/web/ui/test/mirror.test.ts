// SPDX-License-Identifier: GPL-3.0-or-later
// A phone's screen over adb (PROTOCOL 24): setup state, event mapping, shortcuts, sizing; the mirror:<device> pin.
import { describe, expect, test } from 'vitest';
import {
  APP_SHORTCUTS, MIRROR_SHORTCUTS, actEvent, adbStatus, appButton, appShortcut, buttonAction, mirrorInfo, mirrorKey, mirrorQuery, mirrorQueue, mirrorShortcut, parseCode, parsePort,
  phoneWindow, setupStep, splitText, statsLines, streamMax, touchAt, wheelNotches, phoneApps, appList, appLetter, pushPlan, fmtSize, pushLine, MAX_PUSH,
} from '../src/screen/mirror';
import { noteRecent } from '../src/screen/phoneapps.svelte';
import { canMirror, describePin, pinOptions } from '../src/lib/devices';
import { devActions } from '../src/lib/palette';
import { mirrorShortcut as mirrorPin, normShortcuts, parseShortcut, phoneAppShortcut, validPkg } from '../src/lib/prefs';
import { pkgLabel } from '../src/lib/devices';
import type { Device } from '../src/lib/types';

const SELF = 'self1';
const phone: Device = { id: 'px', name: 'Pixel 8', kind: 'phone', source: 'report', online: true, actions: ['ring'] };
const tablet: Device = { id: 'tb', name: 'Tab', kind: 'tablet', source: 'report', online: true, actions: [] };
const pc: Device = { id: 'lap', name: 'Laptop', kind: 'laptop', source: 'agent', agent: true, online: true, actions: ['lock'] };

describe('setup', () => {
  const s = (o: Record<string, unknown>) => adbStatus({ adb: 'C:\\pt\\adb.exe', version: '35', serial: '', connected: false, state: '', host: '100.64.0.5', ...o });
  test('steps: adb → pair → connect → ready', () => {
    expect(setupStep(null, false)).toBe('adb');
    expect(setupStep(adbStatus({ adb: '' }), true)).toBe('adb');
    expect(setupStep(s({}), false)).toBe('pair');
    expect(setupStep(s({}), true)).toBe('connect'); // paired before (or "Already paired")
    expect(setupStep(s({ serial: '100.64.0.5:41237' }), false)).toBe('connect'); // remembered: just connect again
    expect(setupStep(s({ serial: '100.64.0.5:41237', state: 'unauthorized' }), true)).toBe('pair'); // the phone forgot this PC
    expect(setupStep(s({ serial: '100.64.0.5:41237', connected: true, state: 'device' }), false)).toBe('ready');
  });
  test('the reply is checked', () => {
    expect(adbStatus(null)).toEqual({ adb: '', version: '', serial: '', connected: false, state: '', host: '', mirroring: false });
    expect(adbStatus({ connected: 'yes', error: 'boom', host: 5 })).toMatchObject({ connected: false, error: 'boom', host: '' });
  });
  test('ports and codes as typed', () => {
    expect(parsePort('41237')).toBe(41237);
    expect(parsePort(' 192.168.1.5:37099 ')).toBe(37099);
    expect(parsePort('[fd7a::1]:5555')).toBe(5555);
    for (const bad of ['', '0', '65536', 'abc', '12.5', '1;2', '1 2', null]) expect(parsePort(bad)).toBeNull();
    expect(parseCode('123 456')).toBe('123456');
    expect(parseCode('123-456')).toBe('123456');
    for (const bad of ['12345', '1234567', '12345a', '', '١٢٣٤٥٦']) expect(parseCode(bad)).toBeNull();
  });
});

describe('input', () => {
  const rect = { left: 100, top: 50, width: 200, height: 400 };
  test('pointer → 0..1 of the phone, clamped; buttons', () => {
    expect(touchAt(200, 250, rect)).toEqual({ x: 0.5, y: 0.5 });
    expect(touchAt(0, 1000, rect)).toEqual({ x: 0, y: 1 });
    expect(touchAt(133.33333, 50, rect)).toEqual({ x: 0.1667, y: 0 });
    expect([0, 1, 2, 3].map(buttonAction)).toEqual(['touch', 'home', 'back', null]);
  });
  test('wheel → notches, + = up, remainder kept', () => {
    const w = wheelNotches();
    expect(w(-100, 0)).toEqual({ dy: 1, dx: 0 });
    expect(w(40, 0)).toBeNull();
    expect(w(60, 0)).toEqual({ dy: -1, dx: 0 });
    expect(w(0, 0, 1)).toBeNull();
    expect(w(3, 0, 1)).toBeNull(); // 99 px: not yet
    expect(w(0, 150)).toEqual({ dy: 0, dx: 1 }); // 99 + … sideways
  });
  test('keys: text, phone keys, Esc = Back; combos left to the caller', () => {
    const k = (key: string, o: Partial<KeyboardEvent> = {}) => mirrorKey({ key, ctrlKey: false, altKey: false, metaKey: false, isComposing: false, ...o } as KeyboardEvent);
    expect(k('a')).toEqual({ t: 'text', s: 'a' });
    expect(k('é')).toEqual({ t: 'text', s: 'é' });
    expect(k('Enter')).toEqual({ t: 'key', k: 'enter' });
    expect(k('Backspace')).toEqual({ t: 'key', k: 'del' });
    expect(k('Escape')).toEqual({ t: 'key', k: 'back' });
    expect(k('ArrowUp')).toEqual({ t: 'key', k: 'up' });
    expect(k('Tab')).toEqual({ t: 'key', k: 'tab' });
    expect(k('F5')).toBeNull();
    expect(k('Shift')).toBeNull();
    expect(k('v', { ctrlKey: true })).toBeNull();
    expect(k('a', { isComposing: true })).toBeNull();
    expect(k('@', { ctrlKey: true, altKey: true, getModifierState: (m: string) => m === 'AltGraph' } as any)).toEqual({ t: 'text', s: '@' });
  });
  test('queue: moves coalesce, text merges, order kept', () => {
    const q = mirrorQueue();
    q.push({ t: 'down', x: 0, y: 0 });
    q.push({ t: 'move', x: 0.1, y: 0 });
    q.push({ t: 'move', x: 0.2, y: 0 });
    q.push({ t: 'up', x: 0.2, y: 0 });
    q.push({ t: 'text', s: 'h' });
    q.push({ t: 'text', s: 'i' });
    q.push({ t: 'key', k: 'enter' });
    expect(q.take()).toEqual([{ t: 'down', x: 0, y: 0 }, { t: 'move', x: 0.2, y: 0 }, { t: 'up', x: 0.2, y: 0 }, { t: 'text', s: 'hi' }, { t: 'key', k: 'enter' }]);
    expect(q.size).toBe(0);
  });
  test('pasted text in ≤ 4 KB pieces, characters whole', () => {
    const parts = splitText('😀'.repeat(1500));
    expect(parts.length).toBe(2);
    expect(parts.join('')).toBe('😀'.repeat(1500));
    expect(parts.every((p) => new TextEncoder().encode(p).length <= 4000)).toBe(true);
  });
});

describe('shortcuts', () => {
  const ev = (code: string, o: Partial<KeyboardEvent> = {}) => ({ code, ctrlKey: true, altKey: true, shiftKey: false, metaKey: false, ...o });
  test('Ctrl+Alt+letter', () => {
    expect(mirrorShortcut(ev('KeyB'))).toBe('back');
    expect(mirrorShortcut(ev('KeyH'))).toBe('home');
    expect(mirrorShortcut(ev('KeyR'))).toBe('recents');
    expect(mirrorShortcut(ev('Enter'))).toBe('full');
    expect(mirrorShortcut(ev('Slash'))).toBe('help');
    expect(mirrorShortcut(ev('KeyB', { shiftKey: true }))).toBeNull();
    expect(mirrorShortcut(ev('KeyB', { altKey: false }))).toBeNull();
    expect(mirrorShortcut(ev('KeyQ'))).toBeNull();
  });
  test('toolbar actions → phone events', () => {
    expect(actEvent('rotate')).toEqual({ t: 'rotate' });
    expect(actEvent('volume_up')).toEqual({ t: 'key', k: 'volume_up' });
    expect(actEvent('full')).toBeNull();
    expect(actEvent('orbit')).toBeNull(); // back to Orbit stays on this PC
    for (const [a] of Object.values(MIRROR_SHORTCUTS)) if (!['full', 'orbit', 'bye', 'help', 'apps', 'sound'].includes(a)) expect(actEvent(a)).not.toBeNull();
  });
});

describe('sizing, stream, info', () => {
  test('the window takes the phone’s shape', () => {
    const p = phoneWindow(720, 1600, 1920, 1040);
    expect(p.h).toBeLessThanOrEqual(1040);
    expect(Math.abs((p.w - 16) / (p.h - 44 - 16) - 720 / 1600)).toBeLessThan(0.01);
    const l = phoneWindow(1600, 720, 1920, 1040);
    expect(l.w).toBeGreaterThan(l.h);
    expect(l.w).toBeLessThanOrEqual(1920);
  });
  test('stream query', () => {
    expect(streamMax(1080, 1)).toBe(1088);
    expect(streamMax(2560, 1.5)).toBe(1920);
    expect(streamMax(600, 1)).toBe(960);
    expect(mirrorQuery(6000, 1600)).toBe('kbps=6000&max=1600');
  });
  test('info records are checked', () => {
    expect(mirrorInfo({ fps: 59.6, kbps: 3000, input: false, why: 'x', fatal: 'no' })).toEqual({ fps: 60, kbps: 3000, input: false, why: 'x' });
    expect(mirrorInfo({ error: 'screenrecord failed', fatal: true })).toEqual({ error: 'screenrecord failed', fatal: true });
    expect(mirrorInfo('nope')).toEqual({});
    // Orbit's framed capture: delays, the link and the phone's encoder; odd values dropped
    expect(mirrorInfo({ fps: 30, rate: 2500.4, queue: 40, e2e: 95, link: 'tailscale', mode: 'framed', phone: { enc: 'c2.mtk.avc.encoder', hw: true, out: 31, lag: 22, x: 1 } }))
      .toEqual({ fps: 30, rate: 2500, queue: 40, e2e: 95, link: 'tailscale', mode: 'framed', phone: { enc: 'c2.mtk.avc.encoder', hw: true, out: 31, lag: 22 } });
    expect(mirrorInfo({ stall: true, screen: 'off', link: 'moon', mode: 'x', queue: NaN })).toEqual({ stall: true, screen: 'off' });
  });
  test('the stats readout', () => {
    const base = { w: 720, h: 1600, codec: 'avc1.42C02A', fps: 44, kbps: 4100, decodeMs: 3.4, dropped: 0, input: true };
    expect(statsLines({ ...base, info: { fps: 45, rate: 6000, queue: 12, e2e: 80, link: 'wifi', mode: 'framed', phone: { enc: 'c2.mtk.avc.encoder', hw: true, out: 46, lag: 25 } } })).toEqual([
      '720×1600 · avc1.42C02A · c2.mtk.avc.encoder',
      '44 fps shown of 46 made · 4100 kbps · aiming at 6000',
      'delay ms: encode 25 · link queue 12 · phone → PC ≈80 · decode 3',
      'Wi-Fi · Orbithread capture · input on',
    ]);
    expect(statsLines({ ...base, dropped: 7, input: false, info: { fps: 40, mode: 'screenrecord', link: 'usb' } })).toEqual([
      '720×1600 · avc1.42C02A',
      '44 fps shown of 40 sent · 4100 kbps',
      'delay ms: decode 3',
      'USB · screenrecord · 7 dropped here · input off',
    ]);
    // the phone dropped late pictures (the link carries less than its encoder makes)
    expect(statsLines({ ...base, info: { mode: 'framed', link: 'tailscale', phone: { out: 30, drop: 12, hw: false, enc: 'c2.android.avc.encoder' } } })[3])
      .toBe('Tailscale · Orbithread capture · 12 late dropped on the phone · input on');
    expect(mirrorInfo({ phone: { drop: 4.2, block: 300 } })).toEqual({ phone: { drop: 4, block: 300 } });
  });
});

describe('entry points', () => {
  test('phones only', () => {
    expect(canMirror(phone)).toBe(true);
    expect(canMirror(tablet)).toBe(false);
    expect(canMirror(pc)).toBe(false);
    expect(canMirror({ ...phone, parentId: 'x' })).toBe(false);
  });
  test('palette: "phone screen pixel"', () => {
    expect(devActions(phone, SELF, {}, false)).toContain('mirror');
    expect(devActions(pc, SELF, {}, true)).not.toContain('mirror');
  });
  test('pin id mirror:<device>', () => {
    expect(mirrorPin('acc:x y')).toBe('mirror:acc%3Ax%20y');
    expect(parseShortcut('mirror:px')).toEqual({ t: 'mirror', dev: 'px' });
    expect(parseShortcut('mirror:')).toBeNull();
    expect(parseShortcut('mirror:px:extra')).toBeNull();
    expect(normShortcuts(['mirror:px', 'mirror:px'])).toEqual(['mirror:px']);
    expect(pinOptions(phone, SELF).map((o) => o.id)).toContain('mirror:px');
    expect(pinOptions(pc, SELF).map((o) => o.id)).not.toContain('mirror:lap');
    const ON = { screen: false, loaded: true };
    expect(describePin({ t: 'mirror', dev: 'px' }, [phone], SELF, ON)).toMatchObject({ short: 'Phone screen', icon: 'phone', disabled: '', label: 'Phone screen · Pixel 8' });
    expect(describePin({ t: 'mirror', dev: 'lap' }, [pc], SELF, ON).disabled).toMatch(/isn’t an Android phone/);
    expect(describePin({ t: 'mirror', dev: 'gone' }, [phone], SELF, ON).disabled).toMatch(/gone/);
  });
});

describe('the phone’s apps', () => {
  test('the reply is checked', () => {
    expect(phoneApps(null)).toEqual([]);
    expect(phoneApps({ apps: [{ pkg: 'com.a.b', label: ' Mail ' }, { pkg: 'com.a.b', label: 'dup' }, { pkg: 'bad;x', label: 'x' }, { pkg: 'org.x.y' }, 5] }))
      .toEqual([{ pkg: 'com.a.b', label: 'Mail' }, { pkg: 'org.x.y', label: 'org.x.y' }]);
  });
  const apps = [{ pkg: 'com.z.zed', label: 'Zed' }, { pkg: 'com.a.alpha', label: 'alpha' }, { pkg: 'com.c.cafe', label: 'Café' }, { pkg: 'com.m.maps', label: 'Maps' }];
  test('recently launched first, then by name; search', () => {
    expect(appList(apps, []).map((a) => a.label)).toEqual(['alpha', 'Café', 'Maps', 'Zed']);
    expect(appList(apps, ['com.m.maps', 'gone.app', 'com.z.zed']).map((a) => a.label)).toEqual(['Maps', 'Zed', 'alpha', 'Café']);
    expect(appList(apps, [], 'cafe').map((a) => a.label)).toEqual(['Café']);
    expect(appList(apps, [], 'A').map((a) => a.label)).toEqual(['alpha', 'Café', 'Maps']); // names starting with it first
    expect(appList(apps, [], 'com.z').map((a) => a.label)).toEqual(['Zed']);
    expect(appList(apps, [], 'nothing')).toEqual([]);
  });
  test('recents, letters', () => {
    expect(noteRecent(['a', 'b', 'c'], 'c')).toEqual(['c', 'a', 'b']);
    expect(noteRecent(['a', 'b'], 'x', 2)).toEqual(['x', 'a']);
    expect(appLetter(' émail')).toBe('É');
    expect(appLetter('“Quotes”')).toBe('Q');
    expect(appLetter('')).toBe('?');
  });
  test('pin id phoneapp:<device>:<base64url package>', () => {
    const id = phoneAppShortcut('acc:x', 'com.android.chrome');
    expect(id).toBe('phoneapp:acc%3Ax:Y29tLmFuZHJvaWQuY2hyb21l');
    expect(parseShortcut(id)).toEqual({ t: 'phoneapp', dev: 'acc:x', pkg: 'com.android.chrome' });
    expect(parseShortcut('phoneapp:px')).toBeNull();
    expect(parseShortcut(phoneAppShortcut('px', 'not a package'))).toBeNull();
    expect(parseShortcut('phoneapp:px:Y29tLmFuZHJvaWQuY2hyb21l=')).toBeNull(); // one spelling only
    expect(validPkg('com.x.' + 'y'.repeat(100))).toBe(false); // the island's id limit
    const ON = { screen: false, loaded: true };
    const r = { t: 'phoneapp' as const, dev: 'px', pkg: 'com.android.chrome' };
    expect(describePin(r, [phone], SELF, ON)).toMatchObject({ short: 'Chrome', label: 'Chrome on Pixel 8', icon: 'app_window', disabled: '' });
    expect(describePin(r, [phone], SELF, { ...ON, appLabel: () => 'Google Chrome' }).short).toBe('Google Chrome');
    expect(describePin({ ...r, dev: 'lap' }, [pc], SELF, ON).disabled).toMatch(/isn’t an Android phone/);
    expect(pkgLabel('org.telegram.messenger')).toBe('Messenger');
    expect(pkgLabel('com.google.android.youtube')).toBe('Youtube');
  });
});

describe('files dropped on the phone', () => {
  test('folders and files over 2 GB are refused, the rest go in order', () => {
    const f = (name: string, size: number, dir = false) => ({ name, size, dir });
    const p = pushPlan([f('a.jpg', 10), f('Photos', 0, true), f('big.iso', MAX_PUSH + 1), f('b.pdf', MAX_PUSH)]);
    expect(p.go.map((x) => x.name)).toEqual(['a.jpg', 'b.pdf']);
    expect(p.skip.map((x) => [x.file.name, x.why])).toEqual([['Photos', 'a folder — zip it first'], ['big.iso', 'over 2 GB']]);
  });
  test('progress line', () => {
    expect(fmtSize(0)).toBe('0 B');
    expect(fmtSize(1536)).toBe('1.5 KB');
    expect(fmtSize(26 * 1024 ** 2)).toBe('26 MB');
    expect(fmtSize(2 * 1024 ** 3)).toBe('2.0 GB');
    expect(pushLine('photo.jpg', 12 * 1024 ** 2, 26 * 1024 ** 2)).toBe('photo.jpg · 46% · 12 MB of 26 MB');
    expect(pushLine('photo.jpg', 5, 5, 2, 3)).toBe('2/3 · photo.jpg · Saving on the phone…');
    expect(pushLine('x', 0, 0)).toBe('x · 0% · 0 B of 0 B');
  });
});

describe('a phone app window’s input', () => {
  test('left = a finger, right and the mouse’s back button = Back, no Home', () => {
    expect([0, 1, 2, 3, 4].map(appButton)).toEqual(['touch', null, 'back', 'back', null]);
  });
  test('Ctrl+Alt shortcuts: Back, volume, sound, phone screen, close; no Home, Recents, Power, rotate', () => {
    const ev = (code: string) => ({ code, ctrlKey: true, altKey: true, shiftKey: false, metaKey: false, getModifierState: () => false });
    expect(appShortcut(ev('KeyB'))).toBe('back');
    expect(appShortcut(ev('KeyU'))).toBe('volume_up');
    expect(appShortcut(ev('KeyO'))).toBe('phone');
    expect(appShortcut(ev('KeyX'))).toBe('bye');
    for (const k of ['KeyH', 'KeyR', 'KeyP', 'KeyT', 'KeyN']) expect(appShortcut(ev(k))).toBeNull();
    expect(Object.values(APP_SHORTCUTS).map((x) => x[0]).every((a) => a === 'sound' || a === 'phone' || a === 'bye' || actEvent(a)?.t === 'key')).toBe(true);
  });
});
