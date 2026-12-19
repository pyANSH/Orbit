// SPDX-License-Identifier: GPL-3.0-or-later
import { describe, expect, test } from 'vitest';
import { choicesOf, lookOf } from '../src/lib/islandlook';
import { ISLAND_STYLES, stylePatch, styleOf } from '../src/lib/islandstyles';
import type { Island } from '../src/lib/types';
// GET /api/island/look as the agent serves it, with its default (platform.DefaultIslandLook)
import served from './islandlook.fixture.json';

// isl: an island config with patch p applied over a new install's (shortcuts on, beside: floatShortcuts' default)
const isl = (p: Record<string, unknown> = {}) => ({ bar: true, rest: 'notch', player: 'card', shortcuts: true, floatShortcuts: true,
  shortcutStyle: 'icons', background: 'art', outline: 'thin', corners: 'round', accent: '', ...p }) as unknown as Island;

describe("the island's styles", () => {
  test('Classic is the default look', () => {
    const d = (served as any).default;
    const classic = ISLAND_STYLES.find((s) => s.id === 'classic')!.look;
    expect({ rest: classic.rest, player: classic.player, tiles: classic.tiles, background: classic.background, outline: classic.outline, corners: classic.corners })
      .toEqual({ rest: d.rest, player: d.player, tiles: d.tiles, background: d.background, outline: d.outline, corners: d.corners });
    expect(styleOf(lookOf(isl()))).toBe('classic');
  });

  test('every style uses choices the agent serves, and the styles differ', () => {
    const c = choicesOf(served)!;
    const ids = (l: { id: string }[]) => l.map((o) => o.id);
    for (const s of ISLAND_STYLES) {
      expect(ids(c.rest)).toContain(s.look.rest);
      expect(ids(c.player)).toContain(s.look.player);
      expect(ids(c.shortcutsAt)).toContain(s.look.shortcutsAt);
      expect(ids(c.background)).toContain(s.look.background);
      expect(ids(c.outline)).toContain(s.look.outline);
      expect(ids(c.corners)).toContain(s.look.corners);
    }
    expect(new Set(ISLAND_STYLES.map((s) => JSON.stringify(s.look))).size).toBe(ISLAND_STYLES.length);
    expect(ISLAND_STYLES.length).toBeGreaterThanOrEqual(3);
  });

  test("picking a style sends all its choices, and the look it gives is that style's", () => {
    for (const s of ISLAND_STYLES) {
      const p = stylePatch(s);
      expect(Object.keys(p).sort()).toEqual(['background', 'bar', 'corners', 'floatShortcuts', 'outline', 'player', 'rest', 'shortcutStyle', 'shortcuts']);
      expect(styleOf(lookOf(isl({ ...p, accent: '#ff0000' })))).toBe(s.id); // the accent isn't a style's
    }
  });

  test('a look that is no style is Custom', () => {
    expect(styleOf(lookOf(isl({ corners: 'square' })))).toBe('');
    expect(styleOf(lookOf(isl({ shortcuts: false })))).toBe('');
    expect(styleOf(lookOf(isl({ bar: false })))).toBe('');
  });
});
