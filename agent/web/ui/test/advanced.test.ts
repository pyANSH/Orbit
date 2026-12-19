// SPDX-License-Identifier: GPL-3.0-or-later
// Advanced settings (Settings → About, lib/advanced.ts): off, the advanced rows hide and search leaves them out;
// on, every row is where it was.
import { describe, expect, test } from 'vitest';
import { ADVANCED, advancedOf, basicItems, catAdvanced, isAdvanced } from '../src/lib/advanced';
import { featurePage, hereOf, pageMarks, searchPages, settingsItems, type SettingsHost } from '../src/lib/settings';

const WIN: SettingsHost = { mac: false, Here: 'This PC', login: 'Start with Windows', hello: 'Windows Hello', os: 'windows' };
const items = settingsItems(WIN), here = hereOf(WIN), none = new Set<string>();

describe('advanced settings', () => {
  test('off by default; only true turns it on', () => {
    expect([advancedOf(undefined), advancedOf({}), advancedOf({ advancedSettings: 'yes' }), advancedOf({ advancedSettings: true })]).toEqual([false, false, false, true]);
  });
  test('every advanced row is a row of the index', () => {
    const anchors = new Set(items.map((i) => i.anchor));
    expect([...ADVANCED].filter((a) => !anchors.has(a))).toEqual([]);
  });
  test('the switch itself and the essentials stay basic', () => {
    for (const a of ['advanced', 'theme', 'colour', 'version', 'voice', 'voice-model', 'voice-language', 'n-priority', 'cm-screen', 'popups-quiet', 'i-look', 'i-media'])
      expect(isAdvanced(a), a).toBe(false);
  });
  test('search leaves the advanced rows out while it is off', () => {
    const hits = (on: boolean) => searchPages('wsl distribution', basicItems(items, on), here).flatMap((h) => h.items.map((i) => i.anchor));
    expect(hits(false)).not.toContain('voice-claude-distro');
    expect(hits(true)).toContain('voice-claude-distro');
    expect(basicItems(items, true)).toBe(items);
  });
  test('a page hides the advanced rows while it is off, and only those more', () => {
    const page = featurePage('island');
    const on = pageMarks(page, items, here, none, 'windows'), off = pageMarks(page, items, here, none, 'windows', false);
    expect([...off.off].sort()).toEqual([...new Set([...on.off, ...ADVANCED])].sort());
    expect(on.off.has('i-hide')).toBe(false);
    expect(off.keep).toEqual(on.keep);
  });
  test('a section of advanced rows only is not listed while it is off', () => {
    expect(catAdvanced('labs', items)).toBe(true);
    expect(catAdvanced('about', items)).toBe(false);
  });
});
