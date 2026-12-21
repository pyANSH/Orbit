// SPDX-License-Identifier: GPL-3.0-or-later
// Pop-ups (lib/popups.ts): config.popups with its defaults, and the drawer's "Allow pop-ups from <app>".
import { describe, expect, test } from 'vitest';
import { MAX_POPUP_APPS, canAllowPopups, popupsOf, withPopupApp } from '../src/lib/popups';

describe('popups', () => {
  test('defaults: important, no apps, Pop up', () => {
    expect(popupsOf(undefined)).toEqual({ mode: 'important', apps: [], quiet: undefined, inOrbitOnly: false });
    expect(popupsOf({ mode: 'loud', apps: 'x', inOrbitOnly: 'yes' })).toEqual({ mode: 'important', apps: [], quiet: undefined, inOrbitOnly: false });
    expect(popupsOf({ mode: 'none', apps: ['com.a', 7, ''], inOrbitOnly: true })).toMatchObject({ mode: 'none', apps: ['com.a'], inOrbitOnly: true });
  });
  test('Allow pop-ups is offered only in In Orbithread only, for an app that stays quiet', () => {
    const p = popupsOf({ inOrbitOnly: true, apps: ['com.whatsapp'] });
    expect(canAllowPopups(p, 'com.shop')).toBe(true);
    expect(canAllowPopups(p, 'com.whatsapp')).toBe(false); // allowed already
    expect(canAllowPopups(p, 'com.google.android.apps.messaging')).toBe(false); // texts always pop up
    expect(canAllowPopups(p, '')).toBe(false);
    expect(canAllowPopups(popupsOf({ apps: [] }), 'com.shop')).toBe(false); // Pop up
  });
  test('the allowlist grows once, up to its limit', () => {
    const p = popupsOf({ inOrbitOnly: true, apps: ['com.a'] });
    expect(withPopupApp(p, 'com.b')).toEqual(['com.a', 'com.b']);
    expect(withPopupApp(p, 'com.a')).toEqual(['com.a']);
    const full = popupsOf({ inOrbitOnly: true, apps: Array.from({ length: MAX_POPUP_APPS }, (_, i) => `com.a${i}`) });
    expect(withPopupApp(full, 'com.b')).toBeNull();
  });
});
