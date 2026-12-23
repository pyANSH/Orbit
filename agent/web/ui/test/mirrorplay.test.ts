// SPDX-License-Identifier: GPL-3.0-or-later
// What the phone viewers share (screen/mirrorplay.ts), with fakes for the agent and WebCodecs: input in order one
// request at a time, the decoder skipping to key frames and starting over when it fails, a refused stream.
import { afterEach, beforeEach, describe, expect, test, vi } from 'vitest';

const posts: { path: string; body: unknown; done: () => void; fail: (e: unknown) => void }[] = [];
vi.mock('../src/lib/api', () => ({
  hooks: { lost: vi.fn() },
  post: (path: string, body: unknown) => new Promise<void>((done, fail) => { posts.push({ path, body, done, fail }); }),
}));
const { MirrorDecoder, StreamRefused, inputSender, openStream, readRecords } = await import('../src/screen/mirrorplay');
const { hooks } = await import('../src/lib/api');

const flushed = () => new Promise((r) => setTimeout(r, 0));

describe('inputSender', () => {
  beforeEach(() => { posts.length = 0; });
  test('one request at a time, in order; what queues meanwhile goes next, moves coalesced', async () => {
    let on = true;
    const io = inputSender(() => '/api/devices/px/mirror/input?win=w1234', () => on, () => {});
    io.send({ t: 'down', x: 0.1, y: 0.1 });
    io.send({ t: 'move', x: 0.2, y: 0.2 }, { t: 'move', x: 0.3, y: 0.3 });
    expect(posts).toHaveLength(1);
    expect(posts[0]).toMatchObject({ path: '/api/devices/px/mirror/input?win=w1234', body: { events: [{ t: 'down', x: 0.1, y: 0.1 }] } });
    posts[0].done();
    await flushed();
    expect(posts).toHaveLength(2);
    expect(posts[1].body).toEqual({ events: [{ t: 'move', x: 0.3, y: 0.3 }] });
    on = false;
    io.send({ t: 'up', x: 0.3, y: 0.3 }); // the stream went: nothing is sent
    posts[1].done();
    await flushed();
    expect(posts).toHaveLength(2);
  });
  test('a refused request drops what was queued and says why', async () => {
    const fail = vi.fn();
    const io = inputSender(() => '/x', () => true, fail);
    io.send({ t: 'key', k: 'back' });
    io.send({ t: 'text', s: 'hi' });
    posts[0].fail(Object.assign(new Error('view only'), { status: 409 }));
    await flushed();
    expect(fail).toHaveBeenCalledWith(expect.objectContaining({ status: 409 }));
    expect(posts).toHaveLength(1);
  });
});

// A fake WebCodecs decoder: configure/decode recorded, the queue size settable, output and error driven by the test.
class FakeDecoder {
  static all: FakeDecoder[] = [];
  state = 'unconfigured'; decodeQueueSize = 0; chunks: { type: string; timestamp: number }[] = [];
  constructor(public o: { output: (f: unknown) => void; error: () => void }) { FakeDecoder.all.push(this); }
  configure() { this.state = 'configured'; }
  decode(c: { type: string; timestamp: number }) { this.chunks.push(c); }
  close() { this.state = 'closed'; }
}

describe('MirrorDecoder', () => {
  beforeEach(() => {
    FakeDecoder.all = [];
    vi.stubGlobal('VideoDecoder', FakeDecoder);
    vi.stubGlobal('EncodedVideoChunk', class { type: string; timestamp: number; constructor(o: { type: string; timestamp: number }) { this.type = o.type; this.timestamp = o.timestamp; } });
  });
  afterEach(() => vi.unstubAllGlobals());
  const host = () => {
    const canvas = { width: 9, height: 20, getContext: () => ({ drawImage: vi.fn() }) } as unknown as HTMLCanvasElement;
    return { canvas: () => canvas, active: () => true, askKey: vi.fn(), resized: vi.fn(), drew: vi.fn(), failed: vi.fn(), c: canvas };
  };
  const data = new Uint8Array([0, 0, 0, 1]);
  test('pictures before a key frame are skipped; a key frame starts decoding', () => {
    const h = host(), d = new MirrorDecoder(h);
    d.frame(true, 0, data); // no config yet: nothing
    d.config({ codec: 'avc1.42E01F', w: 720, h: 1600 });
    d.frame(false, 10, data);
    expect(d.dropped).toBe(1);
    d.frame(true, 20, data);
    d.frame(false, 30, data);
    expect(FakeDecoder.all[0].chunks.map((c) => c.type)).toEqual(['key', 'delta']);
  });
  test('a decoder that falls behind asks for a key frame (once a second) and skips to it', () => {
    const h = host(), d = new MirrorDecoder(h);
    d.config({ codec: 'avc1.42E01F', w: 720, h: 1600 });
    d.frame(true, 0, data);
    FakeDecoder.all[0].decodeQueueSize = 4;
    d.frame(false, 10, data);
    d.frame(false, 20, data);
    expect(h.askKey).toHaveBeenCalledTimes(1);
    expect(d.dropped).toBe(2);
  });
  test('a drawn picture sizes the canvas and counts; a failure starts over, the sixth in a row gives up', () => {
    const h = host(), d = new MirrorDecoder(h);
    d.config({ codec: 'avc1.42E01F', w: 720, h: 1600 });
    d.frame(true, 0, data);
    FakeDecoder.all[0].o.output({ timestamp: 0, displayWidth: 720, displayHeight: 1600, close: vi.fn() });
    expect([h.c.width, h.c.height]).toEqual([720, 1600]);
    expect(h.resized).toHaveBeenCalledTimes(1);
    expect(h.drew).toHaveBeenCalledTimes(1);
    expect(d.takeStats().fps).toBe(1);
    expect(d.takeStats().fps).toBe(0);
    for (let i = 0; i < 6; i++) { d.config({ codec: 'avc1.42E01F', w: 720, h: 1600 }); FakeDecoder.all[FakeDecoder.all.length - 1].o.error(); }
    expect(h.failed.mock.calls.map((c) => c[0])).toEqual([false, false, false, false, false, true]);
  });
});

describe('openStream', () => {
  afterEach(() => vi.unstubAllGlobals());
  test('a refusal carries the status and the agent’s words; a lost session goes to hooks.lost', async () => {
    vi.stubGlobal('fetch', async () => ({ ok: false, status: 409, json: async () => ({ error: 'close a phone app window first' }) }));
    const e = await openStream('/s', new AbortController().signal).catch((x) => x);
    expect(e).toBeInstanceOf(StreamRefused);
    expect(e).toMatchObject({ status: 409, said: 'close a phone app window first', message: 'close a phone app window first' });
    vi.stubGlobal('fetch', async () => ({ ok: false, status: 401, json: async () => ({ error: 'unauthorized' }) }));
    await openStream('/s', new AbortController().signal).catch(() => {});
    expect(hooks.lost).toHaveBeenCalled();
    vi.stubGlobal('fetch', async () => ({ ok: false, status: 502, json: async () => { throw new Error('not JSON'); } }));
    expect(await openStream('/s', new AbortController().signal).catch((x) => x)).toMatchObject({ status: 502, said: '', message: 'Orbithread couldn’t do that (502). Try again.' });
  });
  test('readRecords reads to the end and counts the bytes', async () => {
    const rec = [79, 86, 0, 0, 0, 0, 0, 0]; // a keep-alive record (20.6), cut across two chunks
    const chunks = [new Uint8Array(rec.slice(0, 3)), new Uint8Array(rec.slice(3))];
    const reader = { read: async () => (chunks.length ? { done: false, value: chunks.shift()! } : { done: true, value: undefined }) } as unknown as ReadableStreamDefaultReader<Uint8Array>;
    let n = 0, recs = 0;
    await readRecords(reader, () => { recs++; }, (b) => { n += b; });
    expect([n, recs]).toEqual([8, 1]);
  });
});
