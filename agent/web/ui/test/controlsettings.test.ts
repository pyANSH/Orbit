// SPDX-License-Identifier: GPL-3.0-or-later
// The control screen's page in Settings (lib/settings.ts, ControlScreenSettings.svelte): listed in "This PC" on
// every computer, found by the words people use for it, old deep links land on it, every row it indexes is drawn, and a
// Mac and Linux (no window of its own) list it without the rows of that window: they show it in their Orbit window and
// as the desk clock (PROTOCOL 55.5).
import { describe, expect, test } from 'vitest';
import { readFileSync } from 'node:fs';
import { CATS, WIN_ONLY, hereOf, placeOf, searchPages, sectionGone, settingsItems, type SettingsHost } from '../src/lib/settings';

const WIN: SettingsHost = { mac: false, Here: 'This PC', login: 'Start with Windows', hello: 'Windows Hello', os: 'windows' };
const MAC: SettingsHost = { mac: true, Here: 'This Mac', login: 'Open at Login', hello: 'Touch ID', os: 'darwin' };
const win = settingsItems(WIN), mac = settingsItems(MAC), here = hereOf(WIN), macHere = hereOf(MAC);
const rows = win.filter((i) => i.cat === 'control').map((i) => i.anchor!);
// the page and the music screen's rows it holds (MusicSettings.svelte, PROTOCOL 58)
const page = readFileSync(new URL('../src/components/ControlScreenSettings.svelte', import.meta.url), 'utf8') +
  readFileSync(new URL('../src/components/MusicSettings.svelte', import.meta.url), 'utf8');

describe('the control screen page', () => {
  test('is a page of its own in This PC, after General', () => {
    const pc = CATS.filter((c) => c.group === 'pc').map((c) => c.id);
    expect(pc.slice(0, 2)).toEqual(['general', 'control']);
    expect(sectionGone('control', win, here)).toBe(false);
    expect(win.some((i) => i.cat === 'general' && i.anchor?.startsWith('control'))).toBe(false);
  });
  test('draws every row it indexes, each with its id', () => {
    expect(rows.length).toBeGreaterThanOrEqual(18);
    for (const a of rows) expect(page, a).toContain(`id="s-${a}"`);
    // only the window of its own on a display you pick, the music screen and the desktop clock are Windows only
    expect(rows.filter((a) => WIN_ONLY.has(a))).toEqual(['control-display', 'control-window', 'control-open', 'control-startup', 'music', 'music-on', 'music-mood', 'music-control', 'deskclock', 'deskclock-on', 'deskclock-place', 'deskclock-size', 'deskclock-display']);
  });
  test.each(['control screen', 'second monitor', 'agent monitor', 'edge light', 'small screen', 'kiosk', 'alert sound', 'portrait', 'dot matrix', 'film mode', 'desk clock', 'bedside'])(
    'search “%s” leads to it', (q) => {
      const hits = searchPages(q, win, here);
      expect(hits.length, q).toBeGreaterThan(0);
      expect(hits[0].page, q).toBe('control');
    });
  test('old deep links land on it', () => {
    expect(placeOf('control', win, here)).toEqual({ page: 'control', anchor: '' });
    for (const a of ['control-display', 'control-open', 'control-startup', 'control-window', 'control-idle', 'control-layout', 'control-alerts'])
      expect(placeOf(a, win, here), a).toEqual({ page: 'control', anchor: a });
    // rows that went: the look follows the window, sound and edge light are on or off per alert
    expect(placeOf('control-theme', win, here)).toEqual({ page: 'control', anchor: '' });
    expect(placeOf('control-edge', win, here)).toEqual({ page: 'control', anchor: 'control-alerts' });
  });
  test('a Mac lists it without the rows of a window of its own, and finds the desk clock', () => {
    expect(sectionGone('control', mac, macHere)).toBe(false);
    expect(mac.filter((i) => i.cat === 'control').map((i) => i.anchor)).toEqual(rows.filter((a) => !WIN_ONLY.has(a)));
    expect(searchPages('desk clock', mac, macHere)[0].page).toBe('control');
    expect(searchPages('second monitor', mac, macHere).flatMap((h) => h.items).some((i) => i.anchor === 'control-display')).toBe(false);
  });
});
