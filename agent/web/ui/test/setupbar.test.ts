// SPDX-License-Identifier: GPL-3.0-or-later
// Home's "Set up Orbit" bar and the feature counts (lib/setupbar.ts): the steps in the groups' order, where it resumes,
// when it shows by itself, what a step offers, and "N of M features on" for this computer and another PC.
import { describe, expect, test } from 'vitest';
import { FEATURE_GROUPS, groupsHere, shownById, shownHere } from '../src/lib/featuregroups';
import { NO_BAR, barOf, barShows, barSteps, countHere, countLine, countOf, decide, firstOpen, someOff, stepKind } from '../src/lib/setupbar';

const set = (...x: string[]) => new Set(x);

describe('the steps', () => {
  test('every shown feature here, once, in the groups’ order', () => {
    for (const os of ['windows', 'darwin', 'linux']) {
      const ids = barSteps(os).map((f) => f.id);
      expect([...ids].sort()).toEqual(shownHere(os).map((f) => f.id).sort());
      expect(new Set(ids).size).toBe(ids.length);
      expect(ids).toEqual(groupsHere(os).flatMap((g) => g.features.map((f) => f.id)));
    }
    const first = FEATURE_GROUPS[0].features.find((id) => shownById('windows', id));
    expect(barSteps('windows')[0].id).toBe(first);
  });

  test('resumes at the first feature not decided, then the last step', () => {
    const steps = barSteps('windows');
    expect(firstOpen(steps, [])).toBe(0);
    expect(firstOpen(steps, [steps[0].id, steps[2].id])).toBe(1);
    expect(firstOpen(steps, steps.map((f) => f.id))).toBe(steps.length);
    expect(firstOpen(steps, ['not-a-feature'])).toBe(0);
  });

  test('a decision is remembered once', () => {
    const b = decide(NO_BAR, 'files');
    expect(b.seen).toEqual(['files']);
    expect(decide(b, 'files')).toBe(b);
    expect(NO_BAR.seen).toEqual([]);
  });

  test('what a step offers', () => {
    const files = shownById('windows', 'files')!;
    expect(stepKind(files, set())).toBe('on');
    expect(stepKind(files, new Set(files.parts))).toBe('off');
    const voice = barSteps('windows').find((f) => !f.main.length)!; // one that sets up first (Voice and others)
    const allOff = new Set(voice.parts);
    expect(stepKind(voice, allOff)).toBe('setup');
    expect(stepKind(voice, set())).toBe('on');
  });
});

describe('the bar', () => {
  test('config "setupBar" read safely', () => {
    expect(barOf(undefined)).toEqual(NO_BAR);
    expect(barOf({ done: 'yes', later: true, seen: ['a', 'a', 3, '', 'b'] })).toEqual({ done: false, later: true, seen: ['a', 'b'] });
  });

  test('shows by itself after setup until done or put away', () => {
    expect(barShows(true, NO_BAR, true)).toBe(true);
    expect(barShows(false, NO_BAR, true)).toBe(false); // first-run setup isn't finished
    expect(barShows(true, NO_BAR, false)).toBe(false); // not read yet: no flash of a finished bar
    expect(barShows(true, { ...NO_BAR, later: true }, true)).toBe(false);
    expect(barShows(true, { ...NO_BAR, done: true }, true)).toBe(false);
  });
});

describe('the counts', () => {
  test('this computer: its shown features on, of all it has', () => {
    const all = shownHere('windows').length;
    expect(countHere('windows', set())).toEqual({ on: all, of: all });
    // a shown feature is off only when every part of it here is off
    const files = shownById('windows', 'files')!;
    expect(countHere('windows', new Set(files.parts))).toEqual({ on: all - 1, of: all });
    expect(countLine({ on: 10, of: 14 })).toBe('10 of 14 features on');
    expect(countLine({ on: 1, of: 1 })).toBe('1 of 1 feature on');
  });

  test('shown only while a feature is off', () => {
    expect(someOff({ on: 10, of: 14 })).toBe(true);
    expect(someOff({ on: 14, of: 14 })).toBe(false);
    expect(someOff({ on: 0, of: 0 })).toBe(false);
    expect(someOff(null)).toBe(false);
  });

  test('another PC: from its status, only the features it has', () => {
    const win = shownHere('windows');
    const parts = win.flatMap((f) => f.parts);
    const files = shownById('windows', 'files')!;
    const d = { os: 'windows', features: { on: parts.filter((x) => !files.parts.includes(x)), off: files.parts } };
    expect(countOf(d)).toEqual({ on: win.length - 1, of: win.length });
    // an older PC lists fewer: the features it doesn't have don't count
    expect(countOf({ os: 'windows', features: { on: files.parts, off: [] } })).toEqual({ on: 1, of: 1 });
    // a phone, or a PC that doesn't say: nothing
    expect(countOf({ os: 'android' })).toBeNull();
    expect(countOf({ os: 'windows' })).toBeNull();
    expect(countOf({ os: 'windows', features: { on: 'x' } })).toBeNull();
    expect(countOf({ features: { on: parts, off: [] } })).toBeNull();
  });
});
