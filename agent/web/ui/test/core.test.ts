// SPDX-License-Identifier: GPL-3.0-or-later
// Pure helpers ported from the v2 dashboard's core.js (and its bun tests): palette matching, timing, media,
// notifications, battery, device order and untrusted-data guards.
import { describe, expect, test } from 'vitest';
import {
  batteryState, countdown, dayOf, dict, fmtMs, fuzzy, groupNotifs, hueOf, humanDelay, initialOf, isCharging, matchScore, mediaPos,
  normCode, orderDevices, otpCode, own, parseCommand, parseWait, playingList, safeArt, safeDecode, screenMonitors, seekTo,
  signalBars, strList, tokens, vertStep, holdHint,
} from '../src/lib/core';

const T = Date.parse('2026-11-02T10:00:00Z'), ago = (h: number) => new Date(T - h * 3600e3).toISOString();
const PROTO = ['constructor', '__proto__', 'toString', 'hasOwnProperty', 'valueOf'];

describe('palette parsing', () => {
  test('fuzzy prefers word starts and substrings', () => {
    expect(fuzzy('lap', 'lock laptop')).toBeGreaterThan(fuzzy('lap', 'collapse'));
    expect(fuzzy('lk', 'lock')).toBe(0); // short words must match a word start
    expect(fuzzy('xyz', 'lock laptop')).toBe(0);
    expect(fuzzy('', 'x')).toBe(1);
  });
  test('matchScore needs every token; accents fold', () => {
    expect(matchScore(tokens('lock lap'), 'Lock Laptop')).toBeGreaterThan(0);
    expect(matchScore(tokens('lock desk'), 'Lock Laptop')).toBe(0);
    expect(matchScore(tokens('cafe'), 'Café')).toBeGreaterThan(0);
  });
  test('parseCommand splits a trailing delay', () => {
    expect(parseCommand('shutdown pc in 30')).toEqual({ text: 'shutdown pc', delaySec: 1800, capped: false });
    expect(parseCommand('sleep desk in 45 s')).toEqual({ text: 'sleep desk', delaySec: 45, capped: false });
    expect(parseCommand('restart in 2h')).toEqual({ text: 'restart', delaySec: 3600, capped: true });
    expect(parseCommand('lock in 1.5 min').delaySec).toBe(90);
    expect(parseCommand('in 30').delaySec).toBeNull(); // nothing to delay
    expect(parseCommand('call mom').delaySec).toBeNull();
  });
  test('humanDelay, countdown, parseWait, normCode', () => {
    expect([45, 1800, 3600, 5400].map(humanDelay)).toEqual(['45 s', '30 min', '1 h', '1 h 30 min']);
    expect(countdown(299)).toBe('4:59');
    expect(parseWait('Too many tries — try again in 30 s')).toBe(30);
    expect(parseWait('in 2 min')).toBe(120);
    expect(parseWait('nope')).toBe(0);
    expect(normCode('abcd-efgh')).toBe('ABCDEFGH');
    expect(normCode('O1IL 2345')).toBe('01112345');
    expect(normCode('ABCD')).toBe('');
    expect(normCode('ABCD-EFGU')).toBe(''); // U isn't Crockford
  });
});

describe('media', () => {
  const at = Date.parse('2026-11-02T10:00:00Z');
  test('mediaPos extrapolates while playing and clamps', () => {
    const m = { state: 'playing', positionMs: 61000, durationMs: 215000, at: '2026-11-02T10:00:00Z' };
    expect(mediaPos(m, at)).toBe(61000);
    expect(mediaPos(m, at + 4000)).toBe(65000);
    expect(mediaPos(m, at + 10 * 60000)).toBe(215000);
    expect(mediaPos(m, at - 5000)).toBe(61000);
    expect(mediaPos({ ...m, state: 'paused' }, at + 4000)).toBe(61000);
    expect(mediaPos({ state: 'playing', positionMs: 1000 }, at)).toBe(1000);
    expect(mediaPos(null)).toBe(0);
  });
  test('fmtMs', () => {
    expect([0, 61000, 3725000, -5, undefined].map(fmtMs)).toEqual(['0:00', '1:01', '1:02:05', '0:00', '0:00']);
  });
  test('playingList keeps device order, playing first, skips accessories', () => {
    const devs = [{ id: 'self', source: 'self', media: { state: 'paused' } }, { id: 'lap', agent: true }, { id: 'p1', source: 'report', media: { state: 'playing' } },
      { id: 'acc', source: 'accessory', parentId: 'p1', media: { state: 'playing' } }, { id: 'p2', source: 'report', media: { state: 'stopped' } }, null];
    expect(playingList<{ id: string }>(devs).map((d) => d.id)).toEqual(['p1', 'self', 'p2']);
    expect(playingList(null)).toEqual([]);
  });
  test('safeArt only passes JPEG/PNG data URIs', () => {
    expect(safeArt('data:image/jpeg;base64,/9j/4AAQ==')).toBe('data:image/jpeg;base64,/9j/4AAQ==');
    expect(safeArt('data:image/svg+xml;base64,PHN2Zz4=')).toBe('');
    expect(safeArt('data:image/jpeg;base64,abc" onerror="x')).toBe('');
    expect(safeArt('https://example.com/a.jpg')).toBe('');
    expect(safeArt(null)).toBe('');
  });
  test('seekTo', () => {
    const m = { canSeek: true, durationMs: 200000 };
    expect([seekTo(m, 0.5), seekTo(m, -1), seekTo(m, 2)]).toEqual([100000, 0, 200000]);
    expect(seekTo({ ...m, canSeek: false }, 0.5)).toBeNull();
    expect(seekTo({ canSeek: true }, 0.5)).toBeNull();
  });
});

describe('notifications', () => {
  test('otpCode finds the code near a keyword', () => {
    expect(otpCode('Your verification code is 482913')).toBe('482913');
    expect(otpCode('G-482913 is your Google verification code')).toBe('482913');
    expect(otpCode('Your login code: 123 456')).toBe('123456');
    expect(otpCode('482913 is the OTP for your txn of INR 1,249.00 at SWIGGY')).toBe('482913');
    expect(otpCode('Your OTP for the payment of Rs. 2500 is 731904')).toBe('731904');
  });
  test('otpCode ignores texts without a code', () => {
    for (const s of ['See you at 7, bring 2 cakes', 'Dinner at 1930?', 'Your code is ••••••', 'Verification code 123',
      'Call me on +91 98765 43210, code word: pineapple', 'PIN reset for card ending A1234B', '', null]) expect(otpCode(s)).toBe('');
  });
  test('dayOf buckets by local calendar day', () => {
    const at = new Date(2026, 10, 2, 9, 30).getTime();
    expect(dayOf(new Date(2026, 10, 2, 0, 5).toISOString(), at)).toBe('Today');
    expect(dayOf(new Date(2026, 10, 1, 23, 59).toISOString(), at)).toBe('Yesterday');
    expect(dayOf(new Date(2026, 9, 31, 23, 59).toISOString(), at)).toBe('Earlier');
    expect(dayOf('nope', at)).toBe('Earlier');
  });
  test('groupNotifs groups by phone + app, newest first', () => {
    const at = new Date(2026, 10, 2, 12, 0).getTime(), t = (d: number, h: number) => new Date(2026, 10, d, h).toISOString();
    const out = groupNotifs([
      { id: 1, from: 'p1', fromName: 'Pixel', app: 'WhatsApp', time: t(1, 20) }, { id: 2, from: 'p1', app: 'Gmail', time: t(2, 9) },
      { id: 3, from: 'p1', app: 'WhatsApp', time: t(2, 11) }, { id: 4, from: 'p2', app: 'WhatsApp', time: t(2, 10) }, { id: 5, from: 'p1', pkg: 'com.bank', time: t(1, 8) },
    ], at);
    expect(out.map((s) => s.day)).toEqual(['Today', 'Yesterday']);
    expect(out[0].groups.map((g) => g.k)).toEqual(['p1|WhatsApp', 'p2|WhatsApp', 'p1|Gmail']);
    expect(out[0].groups[0].items.map((i) => i.id)).toEqual([3, 1]);
    expect(out[1].groups.map((g) => g.app)).toEqual(['com.bank']);
    expect(groupNotifs(null, at)).toEqual([]);
  });
  test('avatar colour and initial are stable', () => {
    expect(hueOf('WhatsApp')).toBe(hueOf('WhatsApp'));
    expect(hueOf('WhatsApp')).toBeLessThan(8);
    expect(initialOf(' gmail')).toBe('G');
    expect(initialOf('')).toBe('?');
  });
});

describe('devices', () => {
  const devs = [
    { id: 'nas', name: 'nas', kind: 'server', source: 'tailscale', online: true },
    { id: 'tab', name: 'Tab', kind: 'tablet', source: 'report', online: true },
    { id: 'old', name: 'Old PC', kind: 'pc', source: 'agent', agent: true, online: false, lastSeen: ago(30) },
    { id: 'px', name: 'Pixel 8', kind: 'phone', source: 'report', online: true, battery: { level: 64, charging: true } },
    { id: 'gpc', name: 'Gaming PC', kind: 'pc', source: 'agent', agent: true, online: false, lastSeen: ago(3) },
    { id: 'buds', name: 'Buds', kind: 'earbuds', source: 'accessory', parentId: 'px', online: true, connected: true },
    { id: 'watch', name: 'Watch', kind: 'watch', source: 'accessory', parentId: 'px', online: false, connected: false },
    { id: 'lap', name: 'Laptop', kind: 'laptop', source: 'agent', agent: true, online: true },
    { id: 'man', name: 'NAS box', kind: 'server', source: 'manual', online: false, lastSeen: ago(50) },
    { id: 'self', name: 'Desk PC', kind: 'pc', source: 'self', agent: true, online: true },
  ];
  const ids = (l: { id: string }[]) => l.map((d) => d.id);
  test('online: this PC, PCs, phones, tablets; offline: most recently seen first; tailscale peers apart', () => {
    const g = orderDevices(devs, 'self');
    expect(ids(g.online)).toEqual(['self', 'lap', 'px', 'tab']);
    expect(ids(g.offline)).toEqual(['gpc', 'old', 'man']);
    expect(ids(g.other)).toEqual(['nas']);
    expect(ids(g.kids.get('px')!)).toEqual(['buds', 'watch']); // connected first
  });
  test('order depends on state only', () => {
    const a = orderDevices(devs, 'self'), b = orderDevices([...devs].reverse(), 'self');
    for (const k of ['online', 'offline', 'other'] as const) expect(ids(b[k])).toEqual(ids(a[k]));
    expect(orderDevices(null).online).toEqual([]);
  });
  test('batteryState', () => {
    expect(batteryState({ level: 64, charging: true })).toEqual({ lv: 64, s: 'charging', tone: 'ok' });
    expect(batteryState({ level: 100, plugged: true })).toEqual({ lv: 100, s: 'full', tone: 'ok' });
    expect(batteryState({ level: 70, plugged: true })!.s).toBe('plugged');
    expect(batteryState({ level: 23 })).toEqual({ lv: 23, s: 'low', tone: 'warn' });
    expect(batteryState({ level: 9 })!.tone).toBe('bad');
    expect(batteryState({ level: 150 })!.lv).toBe(100);
    expect(batteryState(null)).toBeNull();
  });
  test('isCharging, signalBars', () => {
    expect(isCharging({ online: true, battery: { level: 5, charging: true } })).toBe(true);
    expect(isCharging({ online: false, battery: { level: 5, charging: true } })).toBe(false);
    expect([undefined, 0, 1, 25, 26, 60, 100].map(signalBars)).toEqual([0, 0, 1, 1, 2, 3, 4]);
  });
});

describe('untrusted data', () => {
  test('own only sees a table\'s own keys', () => {
    const t: Record<string, string> = { wifi: 'Wi-Fi', 0: 'zero' };
    expect(own(t, 'wifi')).toBe('Wi-Fi');
    expect(own(t, 0)).toBe('zero');
    for (const k of [...PROTO, '', 'nope', undefined, null, {}, ['wifi']]) expect(own(t, k)).toBeUndefined();
  });
  test('strList keeps non-empty strings only', () => {
    expect(strList(['Home', '', 'Office', 3, null, { a: 1 }])).toEqual(['Home', 'Office']);
    for (const v of [undefined, null, 'Home', 5]) expect(strList(v)).toEqual([]);
  });
  test('screenMonitors keeps whole positive sizes', () => {
    const got = screenMonitors([{ width: 1920, height: 1080, primary: true }, { width: 1920, height: '1080"><img src=x>' }, { width: 0, height: 1 },
      { width: 1.5, height: 2 }, { width: 1e9, height: 1 }, null, 'x', { width: 1280, height: 720 }]);
    expect(got).toEqual([{ width: 1920, height: 1080, primary: true }, { width: 1280, height: 720, primary: false }]);
    expect(screenMonitors({ width: 1, height: 1 })).toEqual([]);
  });
  test('safeDecode never throws', () => {
    expect(safeDecode('abc%20d')).toBe('abc d');
    expect(safeDecode('%E0%A4%A')).toBe('');
    expect(safeDecode(undefined)).toBe('');
  });
  test('vertStep moves within the column', () => {
    const b = [{ left: 0, top: 0 }, { left: 500, top: 0 }, { left: 0, top: 200 }, { left: 500, top: 120 }, { left: 0, top: 400 }];
    expect([vertStep(b, 0, 1), vertStep(b, 1, 1), vertStep(b, 2, 1), vertStep(b, 3, 1), vertStep(b, 4, 1)]).toEqual([2, 3, 4, 2, -1]);
    expect([vertStep(b, 4, -1), vertStep(b, 3, -1), vertStep(b, 0, -1)]).toEqual([2, 1, -1]);
    expect(vertStep([], 0, 1)).toBe(-1);
  });
  test('dict copies stored maps without a prototype', () => {
    const d = dict(JSON.parse('{"lap":["shutdown"],"__proto__":["x"],"constructor":3}'), (v) => (Array.isArray(v) ? v : []));
    expect(Object.getPrototypeOf(d)).toBeNull();
    expect(d.lap).toEqual(['shutdown']);
    expect(d.constructor).toEqual([]);
    expect(d.toString).toBeUndefined();
  });
});

test('holdHint lowercases only the verb, so names keep their capitals', () => {
  expect(holdHint('Sign out')).toBe('Hold to sign out');
  expect(holdHint('Hibernate')).toBe('Hold to hibernate');
  expect(holdHint('unpair Pixel 8')).toBe('Hold to unpair Pixel 8');
  expect(holdHint('Run Movie Night')).toBe('Hold to run Movie Night');
  expect(holdHint('remove ThinkPad X1')).toBe('Hold to remove ThinkPad X1');
});
