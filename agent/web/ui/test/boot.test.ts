// SPDX-License-Identifier: GPL-3.0-or-later
// Window bootstrap parsing (PROTOCOL 19.4).
import { expect, test } from 'vitest';
import { LAUNCHER_HASH, lastInput, launcherOf, launchToken, lockModeOf, popoutOf, readBoot } from '../src/lib/boot';
import { BUILTIN, MAX_SHORTCUTS, normShortcuts } from '../src/lib/prefs';
import { cleanStep, sceneUndoable } from '../src/lib/scenes';

const b64 = (o: unknown) => Buffer.from(JSON.stringify(o)).toString('base64');

test('readBoot: base64 JSON with an id; nothing when not injected', () => {
  expect(readBoot(b64({ id: 'a1', port: 17800, version: '3.0.0', os: 'darwin', lock: 'pin' }))).toEqual({ id: 'a1', port: 17800, version: '3.0.0', os: 'darwin', lock: 'pin' });
  expect(readBoot('__ORBIT_BOOT__')).toBeNull();
  expect(readBoot('')).toBeNull();
  expect(readBoot('not base64 !!')).toBeNull();
  expect(readBoot(b64({ port: 1 }))).toBeNull();
  expect(readBoot(b64('x'))).toBeNull();
  expect(readBoot(Buffer.from('{"id":"é"}').toString('base64'))).toEqual({ id: 'é' }); // UTF-8
});

test('launchToken reads the fragment only', () => {
  expect(launchToken('#launch=abc123')).toBe('abc123');
  expect(launchToken('#x=1&launch=a%20b')).toBe('a b');
  expect(launchToken('#launch=%E0%A4%A')).toBe(''); // malformed → the window asks to be reopened
  expect(launchToken('')).toBe('');
  expect(lockModeOf('hello')).toBe('hello');
  expect(lockModeOf('off')).toBe('');
});

test('popoutOf: the viewer a pop-out window shows; nothing in the Orbithread window', () => {
  expect(popoutOf('#launch=abc&pop=screen&dev=lap1')).toEqual({ kind: 'screen', device: 'lap1' });
  expect(popoutOf('#launch=abc&pop=mirror&dev=lap+1%26x')).toEqual({ kind: 'mirror', device: 'lap 1&x' }); // Go's QueryEscape
  expect(launchToken('#launch=abc&pop=screen&dev=lap1')).toBe('abc');
  expect(popoutOf('#launch=abc')).toBeNull();
  expect(popoutOf('')).toBeNull();
  expect(popoutOf('#pop=files&dev=x')).toBeNull();
  expect(popoutOf('#pop=screen&dev=')).toBeNull();
  expect(popoutOf(`#pop=screen&dev=${'x'.repeat(129)}`)).toBeNull();
  // the screen session the Orbit window handed over (a token: base64url only)
  expect(popoutOf('#launch=abc&pop=screen&dev=lap1&ses=aB3-_x')).toEqual({ kind: 'screen', device: 'lap1', session: 'aB3-_x' });
  expect(popoutOf('#pop=screen&dev=lap1&ses=a%26b')).toEqual({ kind: 'screen', device: 'lap1' });
  expect(popoutOf(`#pop=screen&dev=lap1&ses=${'x'.repeat(129)}`)).toEqual({ kind: 'screen', device: 'lap1' });
  // a phone app window (many at once): the app and the window's id too
  expect(popoutOf('#launch=abc&pop=app&dev=px+1&pkg=com.google.android.youtube&win=aB3-_x9z')).toEqual({ kind: 'app', device: 'px 1', pkg: 'com.google.android.youtube', win: 'aB3-_x9z' });
  expect(popoutOf('#pop=app&dev=px&pkg=com.x.y')).toBeNull(); // no window id
  expect(popoutOf('#pop=app&dev=px&pkg=nope&win=abcd')).toBeNull();
  expect(popoutOf('#pop=app&dev=px&pkg=com.x.y&win=a/b%20c')).toBeNull();
  expect(popoutOf('#pop=app&pkg=com.x.y&win=abcd')).toBeNull();
  expect(launchToken('#launch=abc&pop=app&dev=px&pkg=com.x.y&win=abcd')).toBe('abc');
});

test('lastInput: input in another Orbithread window (a pop-out) keeps this one from relocking', () => {
  const now = 1_000_000;
  expect(lastInput(now - 400_000, String(now - 10_000), now)).toBe(now - 10_000); // the pop-out is in use
  expect(lastInput(now - 10_000, String(now - 400_000), now)).toBe(now - 10_000); // this window is newer
  expect(lastInput(now - 400_000, null, now)).toBe(now - 400_000); // nothing shared (storage off)
  expect(lastInput(now - 400_000, 'junk', now)).toBe(now - 400_000);
  expect(lastInput(now - 400_000, String(now + 60_000), now)).toBe(now - 400_000); // from the future: ignored
});

test('shortcut ids: known ids only, no duplicates, at most MAX_SHORTCUTS (device ids: test/shortcuts.test.ts)', () => {
  expect(normShortcuts(['find', 'find', 'scene:s1', 'saver', 'act:x:y', 3, null, 'clip'])).toEqual(['find', 'scene:s1', 'saver', 'clip']);
  expect(normShortcuts(Array.from({ length: 20 }, (_, i) => `scene:${i}`))).toHaveLength(MAX_SHORTCUTS);
  expect(normShortcuts('nope')).toEqual([]);
  expect(BUILTIN).toContain('saver'); // Orbit power saver (PROTOCOL 18)
});

test('scenes: undoable only when every destructive step is a delayed shutdown/restart', () => {
  const sc = (steps: { action: string; delaySec?: number }[]) => ({ id: 's', name: 'S', steps: steps.map((s) => ({ deviceId: 'd', ...s })) });
  expect(sceneUndoable(sc([{ action: 'shutdown', delaySec: 60 }, { action: 'sleep' }]))).toBe(true);
  expect(sceneUndoable(sc([{ action: 'shutdown' }]))).toBe(false);
  expect(sceneUndoable(sc([{ action: 'logoff', delaySec: 60 }]))).toBe(false);
  expect(sceneUndoable(sc([{ action: 'lock' }]))).toBe(false); // nothing to undo
  expect(cleanStep({ deviceId: 'd', action: 'lock', delaySec: 0, value: 3 })).toEqual({ deviceId: 'd', action: 'lock' });
  expect(cleanStep({ deviceId: 'd', action: 'sleep', delaySec: 60 })).toEqual({ deviceId: 'd', action: 'sleep', delaySec: 60 });
  expect(cleanStep({ deviceId: 'd', action: 'volume_set', value: 140 })).toEqual({ deviceId: 'd', action: 'volume_set', value: 100 });
});

test('launcherOf: the quick launcher window (PROTOCOL 23.4), from the launch fragment or the one kept after boot', () => {
  expect(launcherOf('#launch=abc&launcher=1')).toBe(true);
  expect(launcherOf(LAUNCHER_HASH)).toBe(true); // a reload: no token, the fragment the boot kept
  expect(launcherOf('#launch=abc')).toBe(false);
  expect(launcherOf('#launch=abc&launcher=0')).toBe(false);
  expect(launcherOf('#launch=abc&pop=screen&dev=x')).toBe(false);
  expect(launcherOf('')).toBe(false);
  expect(launchToken('#launch=abc&launcher=1')).toBe('abc');
  expect(popoutOf('#launch=abc&launcher=1')).toBeNull();
});
