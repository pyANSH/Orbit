// SPDX-License-Identifier: GPL-3.0-or-later
// Clipboard history (PROTOCOL 27): palette queries, the agent's list checked, palette results, send:<device> pins.
import { describe, expect, test, vi } from 'vitest';
import { clipLabel, clipLine, clipPalItems, clipQuery, clipSub, normClips, sendTargets } from '../src/lib/clips';
import { normShortcuts, parseShortcut, sendShortcut } from '../src/lib/prefs';
import { palItems, type PalCtx } from '../src/lib/palette';
import type { Device } from '../src/lib/types';

const phone: Device = { id: 'px', name: 'Pixel 8', kind: 'phone', source: 'report', online: true, actions: ['ring'] };
const self: Device = { id: 'self', name: 'Desk', kind: 'pc', source: 'self', agent: true, online: true, actions: ['lock'] };
const lap: Device = { id: 'lap', name: 'Laptop', kind: 'laptop', source: 'agent', agent: true, online: true, actions: ['lock'] };

describe('clipboard history', () => {
  test('palette queries: "clip", "clips x", "v x"; not "v" alone or other words', () => {
    expect(clipQuery('clip')).toBe('');
    expect(clipQuery('clips  gate code ')).toBe('gate code');
    expect(clipQuery('v wifi')).toBe('wifi');
    expect(clipQuery('v ')).toBe('');
    expect(clipQuery('v')).toBeNull();
    expect(clipQuery('clipboard')).toBeNull();
    expect(clipQuery('lock laptop')).toBeNull();
  });
  test('the list from the agent is checked: bad entries and duplicates dropped, defaults filled', () => {
    const r = normClips({ on: true, stored: true, items: [{ id: 'a', text: 'hello', fromName: 'Pixel', time: '2026-11-05T10:00:00Z', pinned: true, size: 5 },
      { id: 'a', text: 'dup' }, { id: '', text: 'x' }, { id: 'b', text: 42 }, null, 'junk', { id: 'c', text: 'x'.repeat(100), truncated: true, self: true }] });
    expect(r.items.map((c) => c.id)).toEqual(['a', 'c']);
    expect(r).toMatchObject({ on: true, stored: true, max: 50, pinMax: 10 });
    expect(r.items[0].pinned).toBe(true);
    expect(normClips(null)).toMatchObject({ on: true, items: [] });
    expect(normClips({ on: false }).on).toBe(false);
  });
  test('image clips (PROTOCOL 41): a data: PNG thumbnail only, labelled with their size', () => {
    const thumb = 'data:image/png;base64,iVBORw0KGgo=';
    const r = normClips({ images: false, items: [
      { id: 'i', kind: 'image', text: 'ignored', thumb, w: 1920, h: 1080, size: 3 << 20, fromName: 'Pixel', time: '2026-11-05T10:00:00Z' },
      { id: 'x', kind: 'image', thumb: 'https://evil.example/x.png', w: 1, h: 1 },
      { id: 'y', kind: 'image', thumb: 'data:image/svg+xml;base64,PHN2Zz4=' },
      { id: 'z', kind: 'video', text: 'hm' },
    ] });
    expect(r.images).toBe(false);
    expect(r.items.map((c) => c.id)).toEqual(['i']);
    expect(r.items[0]).toMatchObject({ text: '', image: { thumb, w: 1920, h: 1080 } });
    expect(clipLabel(r.items[0])).toBe('Image · 1920 × 1080');
    expect(clipSub(r.items[0], 'This PC', Date.parse('2026-11-05T10:00:30Z'))).toBe('Pixel · just now · 3.0 MB');
    expect(normClips({}).images).toBe(true);
    const items = clipPalItems(r.items, { copy: vi.fn(), open: vi.fn() });
    expect(items[0]).toMatchObject({ label: 'Image · 1920 × 1080', icon: 'image' });
  });
  test('one-line previews and the source line', () => {
    expect(clipLine('a\n\n  b\tc')).toBe('a b c');
    expect(clipLine('x'.repeat(200), 10)).toBe(`${'x'.repeat(9)}…`);
    const at = Date.parse('2026-11-05T10:05:00Z');
    expect(clipSub({ id: 'a', text: 't', fromName: 'Pixel', time: '2026-11-05T10:00:00Z', size: 1, pinned: true }, 'This PC', at)).toBe('Pixel · 5 min ago · pinned');
    expect(clipSub({ id: 'a', text: 't', fromName: 'Desk', time: '2026-11-05T10:04:30Z', size: 2048, self: true, truncated: true }, 'This Mac', at)).toBe('This Mac · just now · 2 KB');
  });
  test('palette results copy the clip; the last one opens the sheet', () => {
    const copy = vi.fn(), open = vi.fn();
    const items = clipPalItems([{ id: 'a', text: 'one\ntwo', fromName: 'Pixel', time: '', size: 7 }], { copy, open });
    expect(items.map((i) => i.k)).toEqual(['Clip', 'Settings']);
    expect(items[0].label).toBe('one two');
    items[0].run();
    expect(copy).toHaveBeenCalledWith(expect.objectContaining({ id: 'a' }));
    items[1].run();
    expect(open).toHaveBeenCalled();
  });
  test('send targets: paired phones and online PCs, never this PC', () => {
    expect(sendTargets([self, phone, lap, { ...lap, id: 'off', online: false }], 'self').map((d) => d.id)).toEqual(['px', 'lap']);
  });
  test('"send clipboard to pixel" finds the action in Ctrl+K', () => {
    const c: PalCtx = { devices: [self, phone], selfId: 'self', scenes: [], ringing: {}, phone: null, contacts: null, settings: [],
      act: vi.fn(), openDevice: vi.fn(), runScene: vi.fn(), dial: vi.fn() };
    const items = palItems('send clipboard to pixel', c);
    expect(items[0]).toMatchObject({ k: 'Action', label: 'Send clipboard Pixel 8' });
    items[0].run();
    expect(c.act).toHaveBeenCalledWith(phone, 'send_clip', {});
  });
  test('send:<device> shortcut ids', () => {
    expect(sendShortcut('acc:bt:1')).toBe('send:acc%3Abt%3A1');
    expect(parseShortcut(sendShortcut('px'))).toEqual({ t: 'send', dev: 'px' });
    expect(parseShortcut('send:a:b')).toBeNull();
    expect(normShortcuts(['send:px', 'send:px', 'send:'])).toEqual(['send:px']);
  });
});
