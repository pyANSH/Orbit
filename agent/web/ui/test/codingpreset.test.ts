// SPDX-License-Identifier: GPL-3.0-or-later
// Coding mode's strength presets (lib/codingpreset.ts): Balanced is the defaults, every number is in its limits,
// a preset's patch makes presetOf say that preset, and numbers that match none are custom.
import { describe, expect, test } from 'vitest';
import { PRESETS, PRESET_LIST, presetOf, presetPatch, type PresetName } from '../src/lib/codingpreset';
import { LIMITS, numberIn, type CodingConfig, type LimitKey } from '../src/lib/coding';
import { codingDefaults } from '../mock/coding';

const defaults = () => codingDefaults() as unknown as CodingConfig;
const merge = (a: any, b: any): any => {
  if (!b || typeof b !== 'object' || Array.isArray(b)) return b;
  const out = { ...a };
  for (const [k, v] of Object.entries(b)) out[k] = a && typeof a[k] === 'object' && !Array.isArray(a[k]) ? merge(a[k], v) : v;
  return out;
};

describe('coding presets', () => {
  test('Balanced is the defaults (agent and mock)', () => {
    expect(presetOf(defaults())).toBe('balanced');
    const d = defaults();
    expect(merge(d, presetPatch('balanced'))).toEqual(d);
  });
  test('every preset number is inside its limits', () => {
    for (const p of Object.values(PRESETS))
      for (const [k, v] of Object.entries(p)) expect(numberIn(v, k as LimitKey), k).toBe(v);
    expect(Object.keys(PRESETS.light).every((k) => k in LIMITS)).toBe(true);
  });
  test('Light is gentler and Aggressive stronger than Balanced', () => {
    const { light: l, balanced: b, aggressive: a } = PRESETS;
    expect(l.idleMinutes > b.idleMinutes && b.idleMinutes > a.idleMinutes).toBe(true);
    expect(l.cpuMaxPercent > b.cpuMaxPercent && b.cpuMaxPercent > a.cpuMaxPercent).toBe(true);
    expect(l.cpuPercent > b.cpuPercent && b.cpuPercent > a.cpuPercent).toBe(true);
    expect(l.maxKillsPerHour < b.maxKillsPerHour && b.maxKillsPerHour < a.maxKillsPerHour).toBe(true);
  });
  test('a preset’s patch makes it that preset; other settings stay', () => {
    for (const [name] of PRESET_LIST) {
      const c = merge(defaults(), presetPatch(name as PresetName));
      expect(presetOf(c)).toBe(name);
      expect(c.profile.screenOffAfterMinutes).toBe(2);
      expect(c.watchdog.cpuFullLoadWatts).toBe(65);
    }
  });
  test('one changed number is custom', () => {
    const c = defaults();
    c.watchdog.autoKill.graceSeconds = 16;
    expect(presetOf(c)).toBe('custom');
    expect(presetOf(null)).toBe('custom');
  });
});
