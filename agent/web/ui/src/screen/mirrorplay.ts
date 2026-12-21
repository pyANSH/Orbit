// SPDX-License-Identifier: GPL-3.0-or-later
// What the whole-phone viewer (PhoneMirror.svelte) and a phone app window (AppWindow.svelte) share (PROTOCOL 24):
// opening a mirror stream and reading its 20.6 records, decoding its H.264 with WebCodecs onto a canvas, and sending
// touch and keys in order, one request at a time.
import { hooks, post, type ApiError } from '../lib/api';
import { mirrorQueue, type MEv } from './mirror';
import { videoParser, type VConfig, type VRec } from './stream';

// A stream the agent refused before it started: status and its words (said: the agent's own, '' when it gave none).
export class StreamRefused extends Error {
  status: number;
  said: string;
  constructor(status: number, said: string) { super(said || `Orbithread couldn’t do that (${status}). Try again.`); this.status = status; this.said = said; }
}

// openStream: GET a mirror stream → its reader; a refusal throws StreamRefused (a lost session goes to hooks.lost).
export async function openStream(url: string, signal: AbortSignal): Promise<ReadableStreamDefaultReader<Uint8Array>> {
  const res = await fetch(url, { cache: 'no-store', credentials: 'same-origin', signal });
  if (!res.ok) {
    const j = await res.json().catch(() => null);
    if (res.status === 401 && j?.error === 'unauthorized') hooks.lost();
    throw new StreamRefused(res.status, typeof j?.error === 'string' ? j.error : '');
  }
  return res.body!.getReader();
}

// readRecords: the stream's bytes → records, until it ends; bytes(n) on each chunk (the keep-alive clock, kbps).
export async function readRecords(reader: ReadableStreamDefaultReader<Uint8Array>, onRec: (r: VRec) => void, bytes: (n: number) => void) {
  const feed = videoParser(onRec);
  for (;;) {
    const { done, value } = await reader.read();
    if (done) return;
    bytes(value.length);
    feed(value);
  }
}

// What a decoder needs from its viewer.
export interface DecoderHost {
  canvas(): HTMLCanvasElement | undefined;
  active(): boolean; // the stream this decoder draws for is still the viewer's
  askKey(): void; // ask the capture for a key frame now (POST …/mirror/key)
  resized(): void; // the canvas took the picture's new size
  drew(): void; // a picture is on the canvas
  failed(gaveUp: boolean): void; // the decoder failed: start the stream again (a new config + key frame), or give up
}

// MirrorDecoder: the stream's pictures → the canvas, with what the stats show.
export class MirrorDecoder {
  cfg: VConfig | null = null;
  frames = 0; // pictures drawn since the last takeStats
  dropped = 0; // pictures skipped to the next key frame
  private dec: VideoDecoder | null = null;
  private needKey = true;
  private errs = 0;
  private g: CanvasRenderingContext2D | null = null;
  private readonly decAt = new Map<number, number>(); // a chunk's timestamp → when it went to the decoder
  private decSum = 0;
  private decN = 0;
  private keyAsked = 0;
  constructor(private readonly h: DecoderHost) {}

  // close: the decoder goes; the next picture waits for a key frame.
  close() {
    try { if (this.dec && this.dec.state !== 'closed') this.dec.close(); } catch { /* closed */ }
    this.dec = null; this.needKey = true;
  }
  // reset: the stream ended: nothing of it is kept but the failures in a row.
  reset() { this.close(); this.cfg = null; this.g = null; this.decAt.clear(); this.dropped = 0; }
  // takeStats: decode time (ms, average) and pictures drawn since the last call.
  takeStats(): { fps: number; decodeMs: number } {
    const r = { fps: this.frames, decodeMs: this.decN ? this.decSum / this.decN : 0 };
    this.frames = 0; this.decSum = 0; this.decN = 0;
    return r;
  }

  config(cf: VConfig) { this.cfg = cf; this.configure(); }
  private configure() {
    const cf = this.cfg;
    if (!cf) return;
    try {
      if (!this.dec || this.dec.state === 'closed') {
        const dd: VideoDecoder = new VideoDecoder({ output: (f) => this.output(f, dd), error: () => this.fail(dd) });
        this.dec = dd;
      }
      this.dec.configure({ codec: cf.codec, codedWidth: cf.w, codedHeight: cf.h, optimizeForLatency: true, hardwareAcceleration: this.errs ? 'no-preference' : 'prefer-hardware' });
      this.needKey = true;
    } catch { this.close(); this.fail(null); }
  }
  frame(key: boolean, ms: number, data: Uint8Array) {
    if (!this.cfg) return;
    if (!this.dec || this.dec.state !== 'configured') { if (!key) return; this.configure(); if (!this.dec) return; }
    const dec = this.dec;
    // The decoder fell behind (a busy PC): pictures are skipped up to the next key frame instead of piling up in front
    // of it, and Orbit's capture is asked for one now.
    if (!key && !this.needKey && dec.decodeQueueSize > 3) { this.needKey = true; this.askKey(); }
    if (!key && this.needKey) { this.dropped++; return; } // a key frame comes with the next config, or when asked for
    try {
      const ts = ms * 1000;
      this.decAt.set(ts, performance.now());
      if (this.decAt.size > 120) this.decAt.delete(this.decAt.keys().next().value!);
      dec.decode(new EncodedVideoChunk({ type: key ? 'key' : 'delta', timestamp: ts, data })); this.needKey = false;
    } catch { this.close(); }
  }
  private askKey() {
    if (Date.now() - this.keyAsked < 1000) return;
    this.keyAsked = Date.now();
    this.h.askKey();
  }
  private output(f: VideoFrame, dd: VideoDecoder) {
    const at = this.decAt.get(f.timestamp);
    if (at != null) { this.decAt.delete(f.timestamp); this.decSum += performance.now() - at; this.decN++; }
    const canvas = this.h.canvas();
    try {
      if (dd !== this.dec || !canvas || !this.h.active()) return;
      const w = f.displayWidth, h = f.displayHeight;
      if (canvas.width !== w || canvas.height !== h) { canvas.width = w; canvas.height = h; this.g = null; this.h.resized(); }
      (this.g ??= canvas.getContext('2d', { alpha: false, desynchronized: true }))?.drawImage(f, 0, 0, w, h);
    } finally { f.close(); }
    this.frames++; this.errs = 0;
    this.h.drew();
  }
  private fail(dd: VideoDecoder | null) {
    if (dd && dd !== this.dec) return;
    this.dec = null; this.needKey = true;
    this.h.failed(++this.errs > 5);
  }
}

// inputSender: touch and keys to POST url, in order (moves coalesce, text merges), one request at a time. active()
// false drops what's sent; fail gets a refused request (what was queued is dropped).
export function inputSender(url: () => string, active: () => boolean, fail: (e: ApiError) => void) {
  const q = mirrorQueue();
  let sending = false;
  async function flush() {
    if (sending || !q.size || !active()) return;
    const events = q.take(200);
    sending = true;
    try { await post(url(), { events }, { timeout: 8000 }); }
    catch (e) { q.clear(); fail(e as ApiError); }
    finally { sending = false; flush(); }
  }
  return {
    send(...evs: MEv[]) {
      if (!active()) return;
      for (const e of evs) q.push(e);
      flush();
    },
    clear() { q.clear(); },
  };
}
