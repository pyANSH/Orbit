// SPDX-License-Identifier: GPL-3.0-or-later
// How this PC controls each phone (lib/phonecontrol.ts, CTRL-CONTRACT 1, 3): the agent's answer read safely, a change
// drawn at once, the words.
import { describe, expect, test } from 'vitest';
import { ADB_WORDS, APP_NO_SOUND, APP_WAITING, APP_WORDS, DIFF, VIA_NAME, normPhoneControl, stateOf, withVia } from '../src/lib/phonecontrol';
import { searchSettings, settingsItems } from '../src/lib/settings';

const ANSWER = { phones: [
  { id: 'a', name: 'Pixel 8', via: 'app', default: false, app: 'ready', adb: 'setup' },
  { id: 'b', name: 'Galaxy', via: 'adb', default: true, app: 'off', adb: 'ready' },
] };

describe('what the agent sends', () => {
  test('read as sent', () => {
    expect(normPhoneControl(ANSWER)).toEqual(ANSWER.phones);
  });
  test('a half answer is still a list', () => {
    expect(normPhoneControl(null)).toEqual([]);
    expect(normPhoneControl({ phones: [{ id: 'x', via: 'usb', app: 'weird' }, { name: 'no id' }] }))
      .toEqual([{ id: 'x', name: 'Phone', via: 'adb', default: false, app: 'offline', adb: 'offline' }]);
  });
  test('a change is drawn at once and is no longer the default', () => {
    const l = withVia(normPhoneControl(ANSWER), 'b', 'app');
    expect(l[1]).toMatchObject({ via: 'app', default: false });
    expect(l[0]).toEqual(ANSWER.phones[0]);
  });
});

describe('words', () => {
  const p = normPhoneControl(ANSWER);
  test('each way says its state; what to do only when it isn’t ready', () => {
    expect(stateOf(p[0])).toMatchObject({ ready: true, short: 'Ready' });
    expect(stateOf(p[0], 'adb')).toMatchObject({ ready: false, line: 'This PC isn’t paired with the phone yet' });
    expect(stateOf(p[1], 'app')).toMatchObject({ ready: false, line: 'On the phone, turn on Control from your PC' });
    expect(APP_WORDS.off.more).toMatch(/notification/);
    expect(APP_WORDS.update.line).toBe('Update Orbithread on this phone');
  });
  test('the names people read', () => {
    expect(VIA_NAME).toEqual({ app: 'Orbithread app', adb: 'Wireless debugging' });
  });
  test('the line on what differs says the cost of each', () => {
    expect(DIFF).toMatch(/Android 14/);
    expect(DIFF).toMatch(/tap Start on the phone/);
    expect(DIFF).toMatch(/sound/);
    expect(DIFF).toMatch(/pairing/);
  });
  test('no "Accessibility service" alone, no device count, no jargon', () => {
    const all = [DIFF, APP_WAITING, APP_NO_SOUND, ...Object.values(APP_WORDS).flatMap((w) => [w.short, w.line, w.more || '']),
      ...Object.values(ADB_WORDS).flatMap((w) => [w.short, w.line, w.more || ''])].join(' ');
    expect(all).not.toMatch(/accessibility service/i);
    expect(all).not.toMatch(/\badb\b|\bup to \d|\bat most \d|\bmax/i);
  });
});

describe('search finds the choice', () => {
  const win = settingsItems({ mac: false, Here: 'This PC', login: 'Start with Windows', hello: 'Windows Hello' });
  test.each(['adb', 'wireless debugging', 'accessibility', 'control phone', 'without adb', 'orbit app'])('%s', (q) => {
    expect(searchSettings(q, win).flatMap((h) => h.items.map((i) => i.anchor))).toContain('share-arrange');
  });
});
