// SPDX-License-Identifier: GPL-3.0-or-later
// Screen viewer protocol helpers (Labs): video + changed-tiles parsers, MJPEG parts, key mapping, shortcuts, presets,
// input queue, targets and sizing.
import { readFileSync } from 'node:fs';
import { expect, test } from 'vitest';
import {
  PRESETS, PRESET_ORDER, SHORTCUTS, SHORTCUT_KEYS, appBox, canvasBox, cursorCss, filterWins, fitSize, inputQueue, isCtl, keyEvent, nextPreset, presetOf,
  rememberedWindow, shortcutAction, shortcutFor, shortcutLabel, shortcutName, streamScale, takePart, tileParser, videoParser, videoQuery, videoScale, winList,
  type Frame, type VRec,
} from '../src/screen/stream';

const key = (o: Partial<KeyboardEvent>) => keyEvent({ key: '', code: '', ctrlKey: false, altKey: false, shiftKey: false, metaKey: false, isComposing: false, ...o } as KeyboardEvent);

test('keyEvent: text, named keys, layout-independent combos', () => {
  expect(key({ key: 'a' })).toEqual({ t: 'text', s: 'a' });
  expect(key({ key: 'Enter' })).toEqual({ t: 'key', k: 'enter' });
  expect(key({ key: 'c', code: 'KeyC', ctrlKey: true })).toEqual({ t: 'key', k: 'ctrl+c' });
  expect(key({ key: 'ф', code: 'KeyA', ctrlKey: true, shiftKey: true })).toEqual({ t: 'key', k: 'ctrl+shift+a' });
  expect(key({ key: '/', code: 'Slash', ctrlKey: true })).toEqual({ t: 'key', k: 'ctrl+slash' });
  expect(key({ key: 'F5' })).toEqual({ t: 'key', k: 'f5' });
  expect(key({ key: 'Shift' })).toBeNull();
  expect(key({ key: 'x', code: 'constructor', ctrlKey: true })).toBeNull();
  expect(keyEvent({ key: '@', code: 'KeyQ', ctrlKey: true, altKey: true, shiftKey: false, metaKey: false, isComposing: false, getModifierState: (k: string) => k === 'AltGraph' } as unknown as KeyboardEvent)).toEqual({ t: 'text', s: '@' });
});

test('takePart splits multipart frames by Content-Length', () => {
  const enc = new TextEncoder(), part = enc.encode('--b\r\nContent-Type: image/jpeg\r\nContent-Length: 3\r\n\r\nabc--b');
  const r = takePart(part)!;
  expect(new TextDecoder().decode(r.part)).toBe('abc');
  expect(new TextDecoder().decode(r.rest)).toBe('--b');
  expect(takePart(enc.encode('Content-Length: 9\r\n\r\nabc'))).toBeNull();
  expect(takePart(enc.encode('partial'))).toBeNull();
  expect(() => takePart(enc.encode('X: 1\r\n\r\n'))).toThrow();
});

test('tileParser reassembles frames across arbitrary chunk boundaries', () => {
  const tile = (x: number, bytes: number[]) => { const h = new DataView(new ArrayBuffer(12)); h.setUint16(0, x); h.setUint16(2, 0); h.setUint16(4, 8); h.setUint16(6, 8); h.setUint32(8, bytes.length); return [...new Uint8Array(h.buffer), ...bytes]; };
  const head = (full: boolean, n: number) => { const h = new DataView(new ArrayBuffer(14)); [79, 84, 1, full ? 1 : 0].forEach((v, i) => h.setUint8(i, v)); h.setUint16(4, 64); h.setUint16(6, 32); h.setUint16(8, n); h.setUint32(10, 1234); return [...new Uint8Array(h.buffer)]; };
  const all = new Uint8Array([...head(true, 2), ...tile(0, [1, 2, 3]), ...tile(8, [4]), ...head(false, 0)]);
  for (const step of [1, 3, 7, all.length]) {
    const got: Frame[] = [];
    const feed = tileParser((f) => got.push(f));
    for (let i = 0; i < all.length; i += step) feed(all.subarray(i, i + step));
    expect(got.map((f) => [f.full, f.w, f.h, f.ms, f.tiles.map((t) => [t.x, [...t.b!]])])).toEqual([[true, 64, 32, 1234, [[0, [1, 2, 3]], [8, [4]]]], [false, 64, 32, 1234, []]]);
  }
  expect(() => tileParser(() => {})(new Uint8Array(14))).toThrow('Unexpected screen stream');
});

test('streamScale: enough pixels for the view, clamped to 0.2–1; 1:1 = every pixel', () => {
  expect(streamScale(false, 800, 1.6, 3840)).toBe(1);
  expect(streamScale(true, 1000, 1.6, 3840)).toBe(0.42);
  expect(streamScale(true, 4000, 1.6, 1920)).toBe(1);
  expect(streamScale(true, 100, 0.6, 3840)).toBe(0.2);
});

// ---- v3.4: H.264 records, presets, shortcuts, input queue, targets, sizing ----
const rec = (type: number, flags: number, payload: number[] | Uint8Array) => {
  const h = new DataView(new ArrayBuffer(8));
  [79, 86, type, flags].forEach((v, i) => h.setUint8(i, v));
  h.setUint32(4, payload.length);
  return [...new Uint8Array(h.buffer), ...payload];
};
const js = (o: unknown) => [...new TextEncoder().encode(JSON.stringify(o))];
const frame = (ms: number, au: number[]) => { const b = new DataView(new ArrayBuffer(4)); b.setUint32(0, ms); return [...new Uint8Array(b.buffer), ...au]; };

test('videoParser: records across arbitrary chunk boundaries', () => {
  const cfg = { codec: 'avc1.640028', w: 1920, h: 1080, fps: 60, encoder: 'NVIDIA', hw: true, target: { monitor: 0, window: '1a2b', title: 'T3', area: 'full' } };
  const all = new Uint8Array([
    ...rec(1, 0, js(cfg)), ...rec(2, 1, frame(4000000000, [0, 0, 0, 1, 0x67, 9])), ...rec(2, 0, frame(17, [0, 0, 1, 0x41])), ...rec(0, 0, []),
    ...rec(3, 0, js({ x: 0.5, y: 0.25, on: true, shape: 'text' })), ...rec(4, 0, js({ fps: 58, lat: 38 })), ...rec(9, 0, [1, 2, 3]), ...rec(4, 0, [123, 125, 125]),
  ]);
  for (const step of [1, 2, 5, 9, 64, all.length]) {
    const got: VRec[] = [];
    const feed = videoParser((r) => got.push(r));
    for (let i = 0; i < all.length; i += step) feed(all.subarray(i, i + step));
    expect(got.map((r) => r.type)).toEqual([1, 2, 2, 0, 3, 4]); // unknown type 9 and bad JSON skipped
    const [c, k, dl, , cur, inf] = got as any[];
    expect(c.config).toMatchObject({ codec: 'avc1.640028', w: 1920, h: 1080, hw: true, target: { window: '1a2b' } });
    expect([k.key, k.ms, [...k.data]]).toEqual([true, 4000000000, [0, 0, 0, 1, 0x67, 9]]);
    expect([dl.key, dl.ms, [...dl.data]]).toEqual([false, 17, [0, 0, 1, 0x41]]);
    expect(cur.cursor).toEqual({ x: 0.5, y: 0.25, on: true, shape: 'text' });
    expect(inf.info).toEqual({ fps: 58, lat: 38 });
  }
  // one chunk: frame data is a view, not a copy
  const one = new Uint8Array(rec(2, 1, frame(1, [5, 6, 7]))), got: VRec[] = [];
  videoParser((r) => got.push(r))(one);
  expect((got[0] as any).data.buffer).toBe(one.buffer);
  // a config without codec gets the default; one without size is dropped
  const cf: VRec[] = [];
  videoParser((r) => cf.push(r))(new Uint8Array([...rec(1, 0, js({ w: 640, h: 480 })), ...rec(1, 0, js({ codec: 'x' }))]));
  expect(cf.map((r: any) => r.config.codec)).toEqual(['avc1.640028']);
  expect(() => videoParser(() => {})(new Uint8Array(8))).toThrow('Unexpected screen stream');
  expect(() => videoParser(() => {})(new Uint8Array([79, 86, 2, 0, 255, 255, 255, 255]))).toThrow('Unexpected screen stream');
});

test('presets: both formats, legacy scrQ values, cycling', () => {
  for (const k of PRESET_ORDER) {
    const p = PRESETS[k];
    expect(p.fps).toBeGreaterThanOrEqual(5); expect(p.fps).toBeLessThanOrEqual(60);
    expect(p.kbps).toBeGreaterThanOrEqual(300); expect(p.scale).toBeLessThanOrEqual(1);
    expect(p.tiles).toHaveLength(3);
  }
  expect(PRESETS.auto.auto).toBe(true);
  expect([presetOf('sharp'), presetOf('low'), presetOf('med'), presetOf('high'), presetOf(undefined), presetOf('constructor')]).toEqual(['sharp', 'saver', 'balanced', 'auto', 'auto', 'auto']);
  expect(nextPreset('auto')).toBe('smooth');
  expect(nextPreset('saver')).toBe('auto');
  expect(nextPreset('high')).toBe('smooth'); // legacy → auto → next
});

const kev = (o: Partial<KeyboardEvent> & { altGr?: boolean }) => ({ code: '', ctrlKey: true, altKey: true, shiftKey: false, metaKey: false, getModifierState: (k: string) => k === 'AltGraph' && !!o.altGr, ...o });
test('shortcuts: Ctrl+Alt+<key>, never AltGr, Shift or Win', () => {
  expect(shortcutFor(kev({ code: 'Enter' }))).toEqual({ act: 'full' });
  expect(shortcutFor(kev({ code: 'NumpadEnter' }))).toEqual({ act: 'full' });
  expect(shortcutFor(kev({ code: 'Home' }))).toEqual({ act: 'bar' });
  expect(shortcutFor(kev({ code: 'KeyW' }))).toEqual({ act: 'windows' });
  expect(shortcutFor(kev({ code: 'Slash' }))).toEqual({ act: 'help' });
  expect(shortcutFor(kev({ code: 'Digit2' }))).toEqual({ act: 'monitor', n: 1 });
  expect(shortcutFor(kev({ code: 'Numpad1' }))).toEqual({ act: 'monitor', n: 0 });
  expect(shortcutFor(kev({ code: 'Digit0' }))).toBeNull();
  expect(shortcutFor(kev({ code: 'KeyZ' }))).toBeNull(); // not ours: goes to the PC
  expect(shortcutFor(kev({ code: 'KeyQ', altGr: true }))).toBeNull(); // "@" on a German keyboard
  expect(shortcutFor(kev({ code: 'KeyQ', shiftKey: true }))).toBeNull();
  expect(shortcutFor(kev({ code: 'KeyQ', metaKey: true }))).toBeNull();
  expect(shortcutFor(kev({ code: 'KeyQ', altKey: false }))).toBeNull();
  expect(shortcutName(kev({ code: 'End' }))).toBe('end');
  // the native hook's names
  expect(shortcutAction('enter')).toEqual({ act: 'full' });
  expect(shortcutAction('X')).toEqual({ act: 'bye' });
  expect(shortcutAction('9')).toEqual({ act: 'monitor', n: 8 });
  expect(shortcutAction('end')).toBeNull();
  expect(shortcutAction('constructor')).toBeNull();
  // every listed key has a label; PC names go in
  for (const k of SHORTCUT_KEYS) expect(shortcutLabel(k, 'Z')).not.toBe('');
  expect(shortcutLabel('p', 'Desk')).toContain('Desk');
  expect(Object.values(SHORTCUTS).map(([a]) => a)).toContain('taskbar');
});

test('inputQueue: coalesces moves, merges text, keeps only the latest ack and sends it after input', () => {
  const q = inputQueue();
  q.push({ t: 'ack', ms: 1 });
  q.push({ t: 'move', x: 0.1, y: 0.1 });
  q.push({ t: 'ack', ms: 2 });
  q.push({ t: 'move', x: 0.2, y: 0.2 });
  q.push({ t: 'text', s: 'he' });
  q.push({ t: 'text', s: 'llo' });
  q.push({ t: 'idr' }); q.push({ t: 'idr' });
  expect(q.size).toBe(4);
  expect(q.take()).toEqual([{ t: 'move', x: 0.2, y: 0.2 }, { t: 'text', s: 'hello' }, { t: 'idr' }, { t: 'ack', ms: 2 }]);
  expect(q.size).toBe(0);
  q.push({ t: 'key', k: 'a' }); q.push({ t: 'key', k: 'b' }); q.push({ t: 'ack', ms: 3 });
  expect(q.take(1)).toEqual([{ t: 'key', k: 'a' }]); // the ack waits behind input
  expect(q.take(1)).toEqual([{ t: 'key', k: 'b' }, { t: 'ack', ms: 3 }]);
  q.push({ t: 'ack', ms: 4 }); q.clear();
  expect(q.size).toBe(0);
  expect([isCtl({ t: 'ack', ms: 1 }), isCtl({ t: 'fit', w: 1, h: 1 }), isCtl({ t: 'target', monitor: 0, window: '', area: 'full' }), isCtl({ t: 'move', x: 0, y: 0 })]).toEqual([true, true, true, false]);
});

test('cursorCss: keywords from a fixed list, PNG data URLs only', () => {
  expect(cursorCss({ x: 0, y: 0, on: true, shape: 'text' })).toBe('text');
  expect(cursorCss({ x: 0, y: 0, on: true, shape: 'url(x)' })).toBe('default');
  expect(cursorCss({ x: 0, y: 0, on: false, shape: 'text' })).toBe('default');
  expect(cursorCss(null)).toBe('default');
  expect(cursorCss({ x: 0, y: 0, on: true, shape: 'image', png: 'data:image/png;base64,iVBORw0K', hx: 4.4, hy: 900 })).toBe('url("data:image/png;base64,iVBORw0K") 4 255, default');
  expect(cursorCss({ x: 0, y: 0, on: true, shape: 'image', png: 'data:image/png;base64,a") ;x' })).toBe('default');
});

test('windows: checked list, filter, remembered window', () => {
  const list = winList({ windows: [
    { id: '1a2b3c', title: 'orbit — T3 Code', app: 'T3 Code', icon: 'data:image/png;base64,AAAA', w: 1600, h: 1000, min: false },
    { id: '4d', title: 'notes.md — T3 Code', app: 'T3 Code', icon: 'javascript:x', w: 800, h: 600 },
    { id: 'zz', title: 'bad id' }, null, { id: '5e', title: 'Inbox', app: 'Mail', w: -1 },
  ] });
  expect(list.map((w) => [w.id, w.icon !== '', w.w])).toEqual([['1a2b3c', true, 1600], ['4d', false, 800], ['5e', false, 0]]);
  expect(winList(null)).toEqual([]);
  expect(filterWins(list, ' t3 ').map((w) => w.id)).toEqual(['1a2b3c', '4d']);
  expect(filterWins(list, 'inbox').map((w) => w.id)).toEqual(['5e']);
  expect(filterWins(list, '')).toHaveLength(3);
  expect(rememberedWindow(list, { app: 'T3 Code', title: 'notes.md — T3 Code' })?.id).toBe('4d');
  expect(rememberedWindow(list, { app: 'T3 Code', title: 'gone' })?.id).toBe('1a2b3c'); // the app's front window
  expect(rememberedWindow(list, { app: 'Slack' })).toBeNull();
  expect(rememberedWindow(list, { monitor: 1 })).toBeNull();
});

test('sizing: app window, canvas box, fit, video scale, stream query', () => {
  expect(appBox(1600, 1000, 1.5, 1920, 1080)).toEqual({ w: 1067, h: 667 }); // 1:1 device pixels, fits
  expect(appBox(3840, 2000, 1, 1920, 1040)).toEqual({ w: 1632, h: 850 }); // scaled into 85 %
  expect(canvasBox(1600, 1000, 1067, 667, 1.5, true)).toEqual({ w: 1600 / 1.5, h: 1000 / 1.5, crisp: true });
  expect(canvasBox(1920, 1080, 960, 600, 1, true)).toEqual({ w: 960, h: 540, crisp: false });
  expect(canvasBox(960, 540, 800, 600, 2, false, 1920)).toEqual({ w: 960, h: 540, crisp: false }); // half-scale stream, actual size
  expect(canvasBox(1920, 1080, 800, 600, 1, false)).toEqual({ w: 1920, h: 1080, crisp: true });
  expect(canvasBox(0, 0, 800, 600, 1, true)).toBeNull();
  expect(fitSize(1067, 667, 1.5)).toEqual({ w: 1601, h: 1001 });
  expect(videoScale(1, true, 1920, 3840)).toBe(0.5);
  expect(videoScale(0.75, true, 4000, 1920)).toBe(0.75);
  expect(videoScale(1, false, 100, 3840)).toBe(1);
  expect(videoScale(0.75, true, 100, 7680)).toBe(0.25);
  const q = (o: Parameters<typeof videoQuery>[2]) => Object.fromEntries(new URLSearchParams(videoQuery('s1', PRESETS.saver, o)));
  expect(q({ scale: 0.75, monitor: 1, area: 'work' })).toEqual({ session: 's1', fmt: 'h264', fps: '15', kbps: '1500', auto: '0', scale: '0.75', monitor: '1', area: 'work' });
  expect(q({ scale: 1, window: '1a2b', monitor: 1, area: 'work', fitw: 1600, fith: 1000 })).toEqual({ session: 's1', fmt: 'h264', fps: '15', kbps: '1500', auto: '0', scale: '1', window: '1a2b', fitw: '1600', fith: '1000' });
});

test('keyboard capture setting reads old boolean prefs and new modes', async () => {
  const { grabOf } = await import('../src/screen/stream');
  expect(grabOf(true, 'off')).toBe('all');
  expect(grabOf(false, 'all')).toBe('off');
  expect(grabOf('win', 'all')).toBe('win');
  expect(grabOf(undefined, 'all')).toBe('all');
  expect(grabOf('bogus', 'off')).toBe('off');
});

test('streamFormat goes by type, then by the first bytes', async () => {
  const { streamFormat } = await import('../src/screen/stream');
  expect(streamFormat('application/x-orbit-video', undefined)).toBe('h264');
  expect(streamFormat('application/octet-stream', new Uint8Array([79, 86, 1, 0]))).toBe('h264');
  expect(streamFormat('application/octet-stream', new Uint8Array([79, 84, 1, 0]))).toBe('tiles');
  expect(streamFormat('multipart/x-mixed-replace; boundary=frame', new Uint8Array([79, 86, 1]))).toBe('mjpeg');
  expect(streamFormat('application/octet-stream', new Uint8Array([45, 45, 102]))).toBe('mjpeg');
});

test('winList keeps each window id once (the picker keys rows by it)', () => {
  expect(winList({ windows: [{ id: '1a', title: 'a' }, { id: '1A', title: 'b' }, { id: '2b', title: 'c' }] }).map((w) => w.title)).toEqual(['a', 'c']);
});

test('tileParser refuses a tile length over the record cap', () => {
  const head = new Uint8Array(14), t = new Uint8Array(12);
  head.set([79, 84, 1, 0]); new DataView(head.buffer).setUint16(8, 1);
  new DataView(t.buffer).setUint32(8, 0xffffffff);
  const feed = tileParser(() => {});
  expect(() => feed(new Uint8Array([...head, ...t]))).toThrow();
});

test('tileParser refuses a frame whose tiles together pass the record cap', () => {
  const head = new Uint8Array(14), t = new Uint8Array(12), tile = 40 << 20;
  head.set([79, 84, 1, 0]); new DataView(head.buffer).setUint16(8, 3);
  new DataView(t.buffer).setUint32(8, tile);
  const feed = tileParser(() => {});
  feed(new Uint8Array([...head, ...t]));
  feed(new Uint8Array(tile)); // first tile fits
  expect(() => feed(t)).toThrow('Unexpected screen stream');
});

test('the picture pans with no scrollbar on its edges', () => {
  const s = readFileSync(new URL('../src/screen/ScreenViewer.svelte', import.meta.url), 'utf8');
  expect(s).toContain('class="view" role="presentation" class:pan={!fit && !immersive}');
  const pan = s.match(/\n\s*\.view\.pan \{([^}]*)\}/)![1];
  expect(pan).toMatch(/overflow: auto;/); // still pans (wheel, touch, keys)
  expect(pan).toMatch(/scrollbar-width: none;/);
  expect(s).toMatch(/\.view\.pan::-webkit-scrollbar \{ display: none; \}/);
});
