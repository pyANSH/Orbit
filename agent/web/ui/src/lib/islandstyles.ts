// SPDX-License-Identifier: GPL-3.0-or-later
// The island's named styles (Settings → Island → Look → Style): each a whole set of look choices (lib/islandlook.ts),
// so Advanced settings off still picks a look in one click; each choice is advanced (lib/advanced.ts). Classic is
// a new install's look (platform.DefaultIslandLook, the shortcuts beside it: config island.floatShortcuts' default).
// The accent isn't part of a style: it stays as set. Pure — tested in test/islandstyles.test.ts.

import { lookPatch, type Look, type LookKey } from './islandlook';

// StyleLook: the look choices a style sets (all but the accent).
export type StyleLook = Omit<Look, 'accent'>;
export interface IslandStyle { id: string; name: string; desc: string; look: StyleLook }

export const ISLAND_STYLES: IslandStyle[] = [
  { id: 'classic', name: 'Classic', desc: 'A notch at rest, the card player, tinted by the music. The default.',
    look: { rest: 'notch', player: 'card', shortcutsAt: 'beside', tiles: false, background: 'art', outline: 'thin', corners: 'round' } },
  { id: 'minimal', name: 'Minimal', desc: 'A thin line at rest, one compact row open, no outline.',
    look: { rest: 'line', player: 'compact', shortcutsAt: 'in', tiles: false, background: 'system', outline: 'none', corners: 'soft' } },
  { id: 'bold', name: 'Bold', desc: 'A pill at rest, the cover filling the left, dark with an accent ring.',
    look: { rest: 'pill', player: 'cover', shortcutsAt: 'beside', tiles: true, background: 'dark', outline: 'accent', corners: 'round' } },
  { id: 'glass', name: 'Glass', desc: 'A pill at rest, low and wide open, see-through with a soft glow.',
    look: { rest: 'pill', player: 'wide', shortcutsAt: 'beside', tiles: false, background: 'glass', outline: 'glow', corners: 'round' } },
];

const KEYS: (keyof StyleLook)[] = ['rest', 'player', 'shortcutsAt', 'tiles', 'background', 'outline', 'corners'];

// styleOf is the style look l is, '' (Custom) when it is none.
export function styleOf(l: Look): string {
  return ISLAND_STYLES.find((s) => KEYS.every((k) => s.look[k] === l[k]))?.id ?? '';
}

// stylePatch is what picking style s sends: every choice's lookPatch in one.
export function stylePatch(s: IslandStyle): Record<string, unknown> {
  return Object.assign({}, ...KEYS.map((k) => lookPatch(k as LookKey, s.look[k])));
}
