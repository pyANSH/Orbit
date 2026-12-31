// SPDX-License-Identifier: GPL-3.0-or-later
// The quick launcher's window intents and size reports (src/lib/launcher.ts, PROTOCOL 23.4).
import { expect, test } from 'vitest';
import { deviceIntent, intentArg, isThenable, parseSheetIntent, sheetIntent, sizeReport } from '../src/lib/launcher';

test('sheetIntent: what the launcher asks the Orbithread window to open', () => {
  expect(sheetIntent('settings')).toBe('sheet:settings');
  expect(sheetIntent('settings', 'pair')).toBe('sheet:settings:pair');
  expect(parseSheetIntent(sheetIntent('notes'))).toEqual({ sheet:'notes', arg:'' });
  expect(sheetIntent('rules')).toBe('sheet:rules');
  expect(sheetIntent('screen', 'lap-1')).toBe('sheet:screen:lap-1');
  expect(sheetIntent('mirror', 'ph:2.a_b')).toBe('sheet:mirror:ph:2.a_b');
  expect(sheetIntent('clips', 'gate code')).toBe('sheet:clips'); // free text doesn't travel
  expect(sheetIntent('settings', 'x'.repeat(65))).toBe('sheet:settings');
  expect(sheetIntent('screen')).toBe(''); // a viewer needs its device
  expect(sheetIntent('screen', 'a b')).toBe('');
  expect(sheetIntent('onboarding')).toBe(''); // not one an intent opens
  expect(sheetIntent('')).toBe('');
});

test('parseSheetIntent: the Orbithread window reads them back, strictly', () => {
  expect(parseSheetIntent('sheet:settings')).toEqual({ sheet: 'settings', arg: '' });
  expect(parseSheetIntent('sheet:settings:pair')).toEqual({ sheet: 'settings', arg: 'pair' });
  expect(parseSheetIntent('sheet:mirror:ph:2')).toEqual({ sheet: 'mirror', arg: 'ph:2' }); // ids may hold ":"
  expect(parseSheetIntent('sheet:camera:ph1')).toEqual({ sheet: 'camera', arg: 'ph1' });
  expect(parseSheetIntent('sheet:screen')).toBeNull();
  expect(parseSheetIntent('sheet:settings:')).toBeNull();
  expect(parseSheetIntent('sheet:settings:a b')).toBeNull();
  expect(parseSheetIntent(`sheet:settings:${'x'.repeat(65)}`)).toBeNull();
  expect(parseSheetIntent('sheet:Settings')).toBeNull();
  expect(parseSheetIntent('sheet:onboarding')).toBeNull();
  expect(parseSheetIntent('sheet:')).toBeNull();
  expect(parseSheetIntent('settings:pair')).toBeNull();
  expect(parseSheetIntent('')).toBeNull();
  // round trip
  for (const [s, a] of [['settings', 'lock'], ['shortcuts', ''], ['screen', 'desk.local']] as const) expect(parseSheetIntent(sheetIntent(s, a))).toEqual({ sheet: s, arg: a });
});

test('deviceIntent / intentArg: only ids that fit an intent', () => {
  expect(deviceIntent('lap-1')).toBe('device:lap-1');
  expect(deviceIntent('a/b')).toBe('');
  expect(deviceIntent('')).toBe('');
  expect(intentArg('A-z_0.9:x')).toBe('A-z_0.9:x');
  expect(intentArg(42)).toBe('');
});

test('sizeReport: whole px within the native window limits', () => {
  expect(sizeReport(120.2)).toBe(121);
  expect(sizeReport(10)).toBe(64);
  expect(sizeReport(900)).toBe(560);
  expect(sizeReport(NaN)).toBe(64);
});

test('isThenable', () => {
  expect(isThenable(Promise.resolve())).toBe(true);
  expect(isThenable(undefined)).toBe(false);
  expect(isThenable({ then: 1 })).toBe(false);
});
