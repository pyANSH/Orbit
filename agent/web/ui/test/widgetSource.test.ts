// SPDX-License-Identifier: GPL-3.0-or-later
import { describe, expect, it, vi } from 'vitest';
import { source, keyed, sameSource } from '../src/lib/widgetSource';
import { firstQuestion, firstUnusedDevice, widgets } from '../src/lib/widgets';
import { arrange, layout } from '../src/lib/board';

describe('visible widgets', () => {
  it('shares one read and timer until the last widget stops showing', async () => {
    vi.useFakeTimers();
    try {
      const load = vi.fn(async () => 21);
      const data = source(load, 5000);
      const a = vi.fn(), b = vi.fn();
      const first = data.subscribe(a), second = data.subscribe(b);
      await vi.advanceTimersByTimeAsync(0);
      expect(load).toHaveBeenCalledTimes(1);
      expect(a).toHaveBeenLastCalledWith({value:21});
      expect(b).toHaveBeenLastCalledWith({value:21});
      first();
      await vi.advanceTimersByTimeAsync(5000);
      expect(load).toHaveBeenCalledTimes(2);
      second();
      await data.refresh();
      await vi.advanceTimersByTimeAsync(50000);
      expect(load).toHaveBeenCalledTimes(2);
      expect(vi.getTimerCount()).toBe(0);
    } finally { vi.useRealTimers(); }
  });

  it('reads once per stream event across both widgets, including after hiding', async () => {
    const load = vi.fn(async () => 1);
    const data = source(load);
    const a = data.subscribe(vi.fn()), b = data.subscribe(vi.fn());
    data.changed(12);
    data.changed(12);
    await Promise.resolve();
    expect(load).toHaveBeenCalledTimes(1);
    data.changed(13);
    data.changed(13);
    await Promise.resolve();
    expect(load).toHaveBeenCalledTimes(2);
    a(); b();
    data.changed(14);
    const back = data.subscribe(vi.fn());
    data.changed(15);
    await Promise.resolve();
    expect(load).toHaveBeenCalledTimes(3);
    back();
  });

  it('retains the last good data, backs off, and recovers without an interval or another event', async () => {
    vi.useFakeTimers();
    try {
      const load=vi.fn().mockResolvedValueOnce('first').mockRejectedValueOnce(new Error('offline'))
        .mockRejectedValueOnce(new Error('retry')).mockResolvedValue('current');
      const data=source(load), receive=vi.fn();
      const stop=data.subscribe(receive);
      await vi.advanceTimersByTimeAsync(0);
      await data.refresh();
      expect(receive).toHaveBeenLastCalledWith({value:'first',error:'offline'});
      await vi.advanceTimersByTimeAsync(1000);
      expect(receive).toHaveBeenLastCalledWith({value:'first',error:'retry'});
      await vi.advanceTimersByTimeAsync(1999);
      expect(load).toHaveBeenCalledTimes(3);
      await vi.advanceTimersByTimeAsync(1);
      expect(receive).toHaveBeenLastCalledWith({value:'current'});
      expect(vi.getTimerCount()).toBe(0);
      load.mockRejectedValueOnce(new Error('again'));
      await data.refresh();
      stop();
      expect(vi.getTimerCount()).toBe(0);
    } finally { vi.useRealTimers(); }
  });
  it('slows shared polling while still accepting events in saver mode', async () => {
    vi.useFakeTimers();
    try {
      let interval = 20000;
      const load = vi.fn(async () => true);
      const data = source(load,()=>interval);
      const stop = data.subscribe(vi.fn());
      data.changed(1);
      await vi.advanceTimersByTimeAsync(5000);
      expect(load).toHaveBeenCalledTimes(1);
      interval = 5000;
      data.changed(2);
      await vi.advanceTimersByTimeAsync(5000);
      expect(load).toHaveBeenCalledTimes(3);
      stop();
    } finally { vi.useRealTimers(); }
  });
  it('aborts and ignores late data when the last reader goes away', async () => {
    const reads: AbortSignal[] = [];
    const data = source(async signal => { reads.push(signal); return reads.length; });
    const read = vi.fn();
    data.subscribe(read)();
    data.subscribe(read)();
    await Promise.resolve();
    expect(reads.length).toBe(2);
    expect(reads.every(s=>s.aborted)).toBe(true);
    expect(read.mock.calls).toEqual([[{}],[{}]]);
  });

  it('keeps the last value for the same loader and key across an unsubscribe', () => {
    const notes = keyed(async id=>id), apps = keyed(async id=>id);
    const previous = notes('a');
    previous.subscribe(vi.fn())();
    expect(sameSource(previous,notes('a'))).toBe(true);
    expect(sameSource(previous,notes('b'))).toBe(false);
    expect(sameSource(previous,apps('a'))).toBe(false);
  });

  it('keeps the two phones separate and shares duplicate readers of one', async () => {
    const load=vi.fn(async (id:string)=>id);
    const photos=keyed(load);
    const stop=[photos('a'),photos('b'),photos('a')].map(d=>d.subscribe(vi.fn()));
    await Promise.resolve();
    expect(load.mock.calls.map(c=>c[0])).toEqual(['a','b']);
    stop.forEach(fn=>fn());
    await photos('a').refresh();
    expect(load).toHaveBeenCalledTimes(2);
  });

  it('keeps a typed answer on its original keyed form when messages reorder', () => {
    const first={id:'first'}, other={id:'other'};
    expect(firstQuestion([other,first],first.id)).toEqual([first]);
    expect(firstQuestion([other,first],'')).toEqual([other]);
    expect(firstQuestion([other],first.id)).toEqual([]);
    expect(firstQuestion([other],'')).toEqual([other]);
    expect(firstQuestion([],first.id)).toEqual([]);
  });

  it('chooses the first device not already shown, falling back only when all are used', () => {
    const devices=['desktop','phone','laptop'];
    expect(firstUnusedDevice(devices,[])).toBe('desktop');
    expect(firstUnusedDevice(devices,['desktop','gone',undefined,'laptop'])).toBe('phone');
    expect(firstUnusedDevice(devices,devices)).toBe('desktop');
    expect(firstUnusedDevice([],[])).toBe('@self');
  });

  it('registers 42 widget types with valid size ranges', () => {
    expect(new Set(widgets.map(w=>w.id)).size).toBe(42);
    expect(widgets.length).toBe(42);
    for (const {sizes,styles} of widgets) {
      expect(styles.length).toBeGreaterThan(0);
      for (const axis of [0,1]) {
        expect(sizes.min[axis]).toBeLessThanOrEqual(sizes.normal[axis]);
        expect(sizes.max[axis]).toBeGreaterThanOrEqual(sizes.normal[axis]);
      }
    }
  });

  it('leaves no holes above a card in Hub', () => {
    for (const [cols,rows] of [[12,7],[16,10],[20,14]] as const) {
      const spots=arrange(layout(),cols,rows);
      for (const s of spots) for (let x=s.x;x<s.x+s.w;x++) for (let y=0;y<s.y;y++)
        expect(spots.filter(p=>p.x<=x && p.x+p.w>x && p.y<=y && p.y+p.h>y)).toHaveLength(1);
    }
  });
});
