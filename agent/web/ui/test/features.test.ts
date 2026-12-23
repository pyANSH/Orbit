// SPDX-License-Identifier: GPL-3.0-or-later
// Settings → Features (lib/features.ts, PROTOCOL 48.5): the shared list (lib/shared/features.json, also read by the
// agent's tests and the phones), the dashboard's table of what each feature hides, and the lookups Quick search, Home
// shortcuts use. The agent's half is server/features_test.go.
import { describe, expect, test } from 'vitest';
import { ALWAYS_ON, hasPage, partsOf, shownOf } from '../src/lib/featuregroups';
import { FEATURES, FEATURE_UI, RETIRED, featuresHere, offOf, palFeature, platformOf, shortcutFeature } from '../src/lib/features';
import { settingsItems } from '../src/lib/settings';
import { BUILTIN, normShortcuts } from '../src/lib/prefs';

const PC = ['win', 'mac', 'linux'] as const;
const PLATFORMS = ['win', 'mac', 'linux', 'android', 'ios'];
const win = settingsItems({ mac: false, Here: 'This PC', login: 'Start with Windows', hello: 'Windows Hello', os: 'windows' });

describe('the shared list', () => {
  test('ids are unique, kebab case, and every feature is on some device', () => {
    const ids = FEATURES.map((f) => f.id);
    expect(new Set(ids).size).toBe(ids.length);
    for (const f of FEATURES) {
      expect(f.id).toMatch(/^[a-z]+(-[a-z]+)*$/);
      expect(f.on.length, f.id).toBeGreaterThan(0);
      for (const p of f.on) expect(PLATFORMS, f.id).toContain(p);
    }
  });
  // the words a computer shows (the phones check their own: android / ios words are the phone apps')
  test('words: short, sentence case, curly quotes, none of the banned names', () => {
    for (const f of FEATURES.filter((x) => x.on.some((p) => (PC as readonly string[]).includes(p)))) {
      const names = [f.name, ...PC.map((p) => f[p]?.name)].filter(Boolean) as string[];
      const lines = [f.line, ...PC.map((p) => f[p]?.line)].filter(Boolean) as string[];
      for (const n of names) {
        expect(n.length, f.id).toBeLessThanOrEqual(26);
        expect(n, f.id).toMatch(/^[A-Z]/);
        expect(n, f.id).not.toMatch(/[.!?]$/);
      }
      for (const s of [...names, ...lines]) expect(s, f.id).not.toMatch(/dynamic island|pomodoro|\bthe app\b|["']/i);
      for (const l of lines) expect(l, f.id).toMatch(/^[A-Z“].*[.”]$/);
    }
  });
  test('what this computer has, in its own words', () => {
    expect(platformOf('darwin')).toBe('mac');
    expect(platformOf('linux')).toBe('linux');
    expect(platformOf('windows')).toBe('win');
    expect(featuresHere('windows').length).toBe(FEATURES.filter((f) => f.on.includes('win') && !RETIRED.has(f.id)).length);
    for (const os of ['windows', 'darwin', 'linux']) expect(featuresHere(os).map((f) => f.id), os).not.toContain('music'); // the music screen, a demo: no longer offered
    expect(featuresHere('linux').map((f) => f.id)).not.toContain('island');
    expect(featuresHere('linux').map((f) => f.id)).not.toContain('coding');
    for (const os of ['windows', 'darwin', 'linux']) // voice, dictation, meetings, Ask Claude and Quick search on every desktop
      for (const id of ['voice', 'dictation', 'meetings', 'claude', 'quick-search']) expect(featuresHere(os).map((f) => f.id), `${os} ${id}`).toContain(id);
    for (const os of ['windows', 'darwin', 'linux']) expect(featuresHere(os).map((f) => f.id), os).not.toContain('push'); // the phones' own
  });
  // One file for every device (PROTOCOL 48.5): the phones' ids keep their meaning, the PC uses the same id for the
  // same feature, and a phone is in "on" only where the phone apps have the switch.
  test('shared with the phones', () => {
    const ids = FEATURES.map((f) => f.id);
    for (const id of ['calls', 'notifications', 'remote', 'screen', 'clipboard', 'screenshots', 'files', 'find', 'media', 'alerts',
      'sync', 'calendar', 'notes', 'meetings', 'agents', 'other-notifications', 'phone-mic', 'push']) expect(ids, id).toContain(id);
    const phones = (id: string) => FEATURES.find((f) => f.id === id)!.on.filter((p) => p === 'android' || p === 'ios');
    for (const id of ['phone-screen', 'clip-history', 'pc-shots', 'island', 'automation', 'voice', 'dictation', 'claude',
      'quick-search', 'downloads']) expect(phones(id), id).toEqual([]);
    // Meetings (MEET): the phones read the meetings a PC recorded (their own switch, a read-only screen).
    expect(phones('meetings')).toEqual(['android', 'ios']);
    expect(FEATURES.find((f) => f.id === 'meetings')!.on.filter((p) => !['android', 'ios'].includes(p))).toEqual(['win', 'mac', 'linux']);
    expect(phones('push')).toEqual(['ios']);
    expect(phones('other-notifications')).toEqual(['android']);
  });
});

describe('the dashboard table', () => {
  test('one entry per feature a computer has, and nothing else', () => {
    const pcIds = FEATURES.filter((f) => f.on.some((p) => (PC as readonly string[]).includes(p)) && !RETIRED.has(f.id)).map((f) => f.id);
    expect(Object.keys(FEATURE_UI).sort()).toEqual([...pcIds].sort());
  });
  test('Home cards and setup rows are real', () => {
    for (const [id, u] of Object.entries(FEATURE_UI)) {
      for (const h of u.home || []) expect(['calls', 'transfers', 'leftbehind'], id).toContain(h);
      if (u.setup) expect(win.find((i) => i.anchor === u.setup)?.feat, id).toBe(id); // the row is the feature's own
    }
  });
  test('every feature with Settings rows names them, and every feat is known', () => {
    const feats = new Set(win.map((i) => i.feat).filter(Boolean));
    for (const f of feats) expect(Object.keys(FEATURE_UI), f).toContain(f);
    // every feature a PC has hides something here (Settings rows or Home cards), so turning one off shows
    // (a part of a merged page may have no row of its own: one switch is all of it; "downloads" is always on; Media is one switch and nothing else;
    // a feature that is only a switch, lib/featuregroups.ts NO_PAGE, has none)
    for (const id of Object.keys(FEATURE_UI)) if (!ALWAYS_ON.includes(id) && id !== 'sync' && hasPage(id)) expect(partsOf(shownOf(id)).some((p) => feats.has(p) || !!FEATURE_UI[p]?.home?.length), id).toBe(true);
  });
});

describe('Quick search and Home shortcuts', () => {
  test('palFeature by the palette ids', () => {
    expect(palFeature('a|pixel|ring')).toBe('find');
    expect(palFeature('a|pixel|ring_stop')).toBe('find');
    expect(palFeature('a|pixel|mirror')).toBe('phone-screen');
    expect(palFeature('a|pc|screen')).toBe('screen');
    expect(palFeature('a|pc|lock')).toBe('');
    expect(palFeature('p|pixel|com.x')).toBe('phone-screen');
    expect(palFeature('n|mom')).toBe('calls');
    expect(palFeature('c|mom')).toBe('calls');
    expect(palFeature('x|latest-shot')).toBe('screenshots');
    expect(palFeature('x|Settings')).toBe('');
    expect(palFeature('x|dnd')).toBe(''); // Do Not Disturb, like the shortcut
  });
  test('shortcutFeature, the same as the agent’s (server/home_shortcuts.go)', () => {
    expect(Object.fromEntries(BUILTIN.map((b) => [b, shortcutFeature(b)]))).toEqual({
      find: 'find', lockall: '', clip: '', focus: '', privacy: '', gaming: 'agents', coding: 'coding', saver: '',
    });
    expect(shortcutFeature('act:pixel:ring')).toBe('find');
    expect(shortcutFeature('act:pc:lock')).toBe('');
    expect(shortcutFeature('screen:pc')).toBe('screen');
    expect(shortcutFeature('mirror:pixel')).toBe('phone-screen');
    expect(shortcutFeature('phoneapp:pixel:com.x')).toBe('phone-screen');
    expect(shortcutFeature('scene:x')).toBe('');
  });
  test('features removed in 5.1 (Focus, Leaving, Extensions) are gone, and their old ids mean nothing', () => {
    const ids = FEATURES.map((f) => f.id);
    for (const id of ['focus', 'leave', 'extensions']) expect(ids, id).not.toContain(id);
    expect(BUILTIN).not.toContain('leave');
    expect(normShortcuts(['find', 'leave', 'leave:30', 'focus'])).toEqual(['find', 'focus']); // focus is Do Not Disturb now
    expect(shortcutFeature('leave:30')).toBe('');
    expect([...offOf({ offFeatures: ['focus', 'calls'] })]).toEqual(['focus', 'calls']); // the agent drops them on load
  });
  test('offOf: the config event’s list, an older Orbithread none', () => {
    expect([...offOf({ offFeatures: ['calls', 3, 'island'] })]).toEqual(['calls', 'island']);
    expect(offOf({}).size).toBe(0);
    expect(offOf(null).size).toBe(0);
    expect(offOf({ offFeatures: 'calls' }).size).toBe(0);
  });
});
