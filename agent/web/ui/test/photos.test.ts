// SPDX-License-Identifier: GPL-3.0-or-later
import { describe, expect, it } from 'vitest';
import {
  afterDelete, dayLabel, details, dragUrl, duration, groupByDay, listUrl, mergePage, needMore, neighbour, pageOf, photosError, photoUrl,
  saveUrl, size, thumbUrl, validPhotoId, without, type PhotoItem,
} from '../src/lib/photos';

const at = (y: number, m: number, d: number, h = 12) => new Date(y, m, d, h).toISOString();
const p = (id: string, taken: string, o: Partial<PhotoItem> = {}): PhotoItem => ({ id, name: `${id}.jpg`, taken, ...o });

describe('photos', () => {
  const now = new Date(2026, 11, 3, 15);

  it('builds URLs with escaped ids and cursors', () => {
    expect(listUrl('android-1', 'camera')).toBe('/api/devices/android-1/photos?filter=camera&limit=60');
    expect(listUrl('a b', 'all', '1764000000000_5', 20)).toBe('/api/devices/a%20b/photos?filter=all&limit=20&before=1764000000000_5');
    expect(thumbUrl('ph', 'i7')).toBe('/api/devices/ph/photos/i7/thumb');
    expect(photoUrl('ph', 'v7')).toBe('/api/devices/ph/photos/v7');
    expect(saveUrl('ph', 'i7')).toBe('/api/devices/ph/photos/i7/save');
  });

  it('keeps only well-formed items of a page', () => {
    const pg = pageOf({ items: [p('i1', at(2026, 11, 3)), { id: '../x', name: 'x', taken: '' }, { id: 'i2' }, null], next: '1_2' });
    expect(pg.items.map((x) => x.id)).toEqual(['i1']);
    expect(pg.next).toBe('1_2');
    expect(pageOf(null)).toEqual({ items: [], next: '' });
    expect(pageOf({ items: 'nope', next: 5 })).toEqual({ items: [], next: '' });
    expect(validPhotoId('v123')).toBe(true);
    expect(validPhotoId('i')).toBe(false);
  });

  it('merges pages without duplicates and drops deleted ones', () => {
    const a = [p('i3', at(2026, 11, 3)), p('i2', at(2026, 11, 2))];
    const merged = mergePage(a, [p('i2', at(2026, 11, 2)), p('i1', at(2026, 11, 1)), p('i1', at(2026, 11, 1))]);
    expect(merged.map((x) => x.id)).toEqual(['i3', 'i2', 'i1']);
    expect(without(merged, ['i2']).map((x) => x.id)).toEqual(['i3', 'i1']);
  });

  it('groups by day, newest first, with friendly labels', () => {
    const items = [p('i5', at(2026, 11, 3, 14)), p('i4', at(2026, 11, 3, 9)), p('i3', at(2026, 11, 2)), p('i2', at(2026, 5, 1)), p('i1', at(2025, 0, 9)), p('i0', 'nope')];
    const g = groupByDay(items, now);
    expect(g.map((x) => x.items.length)).toEqual([2, 1, 1, 1, 1]);
    expect(g[0].label).toBe('Today');
    expect(g[1].label).toBe('Yesterday');
    expect(g[2].label).not.toMatch(/2026/); // this year: no year
    expect(g[3].label).toMatch(/2025/);
    expect(g[4].label).toBe('Unknown date');
    expect(dayLabel(at(2026, 0, 1), new Date(2026, 0, 2))).toBe('Yesterday'); // across a month
  });

  it('formats durations, sizes and details', () => {
    expect(duration(7000)).toBe('0:07');
    expect(duration(62_000)).toBe('1:02');
    expect(duration(3_723_000)).toBe('1:02:03');
    expect(duration(0)).toBe('');
    expect(size(500)).toBe('1 KB');
    expect(size(4.2 * 1024 * 1024)).toBe('4.2 MB');
    expect(size(3 * 1024 ** 3)).toBe('3.0 GB');
    const d = details(p('v1', at(2026, 11, 3), { video: true, durMs: 12_000, w: 1080, h: 1920, size: 50 * 1024 * 1024, album: 'Camera' }));
    expect(d).toContain('1080×1920');
    expect(d).toContain('0:12');
    expect(d).toContain('50.0 MB');
    expect(d).toContain('Camera');
  });

  it('moves in the lightbox and asks for more near the end', () => {
    expect(neighbour(0, -1, 5)).toBe(-1);
    expect(neighbour(0, 1, 5)).toBe(1);
    expect(neighbour(4, 1, 5)).toBe(-1);
    expect(needMore(56, 60, '1_2')).toBe(true);
    expect(needMore(10, 60, '1_2')).toBe(false);
    expect(needMore(59, 60, '')).toBe(false);
  });

  it('drags the original out as a download', () => {
    expect(dragUrl(p('i1', at(2026, 11, 3), { name: 'PXL:1.jpg', mime: 'image/jpeg' }), 'ph', 'http://127.0.0.1:17800'))
      .toBe('image/jpeg:PXL_1.jpg:http://127.0.0.1:17800/api/devices/ph/photos/i1?original=1');
    expect(dragUrl(p('v2', at(2026, 11, 3), { video: true }), 'ph', 'http://x').startsWith('video/mp4:v2.jpg:')).toBe(true);
  });

  it('picks what the lightbox shows after a delete', () => {
    const l = ['i5', 'i4', 'i3', 'i2'].map((x) => p(x, at(2026, 11, 3)));
    expect(afterDelete(l, ['i4'], 'i4', 'i4')).toMatchObject({ open: 1 }); // the next one, i3, now at 1
    expect(afterDelete(l, ['i4'], 'i4', 'i4').items.map((x) => x.id)).toEqual(['i5', 'i3', 'i2']);
    expect(afterDelete(l, ['i2'], 'i2', 'i2').open).toBe(2); // the last one: the one before
    expect(afterDelete([l[0]], ['i5'], 'i5', 'i5').open).toBe(-1); // nothing left
    expect(afterDelete(l, ['i4'], 'i4', undefined).open).toBe(-1); // closed meanwhile: stays closed
    expect(afterDelete(l, ['i4'], 'i4', 'i2').open).toBe(2); // moved on to i2: stays on i2
    expect(afterDelete(l, ['i5'], 'i5', 'i3').open).toBe(1);
  });

  it('explains errors', () => {
    expect(photosError(403, "Pixel doesn't share its photos with Desk.", 'Pixel')).toEqual({ text: "Pixel doesn't share its photos with Desk.", retry: true });
    expect(photosError(404, 'not a paired phone', 'Pixel').retry).toBe(false);
    expect(photosError(504, '', 'Pixel').text).toBe('Pixel didn’t answer.');
    expect(photosError(501, 'Deleting needs Android 11', 'Pixel').retry).toBe(false);
    expect(photosError(0, "Can't reach Orbithread", 'Pixel')).toEqual({ text: "Can't reach Orbithread", retry: true });
  });
});
