<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // A Home camera's live picture on the Home page (feature "home", PROTOCOL 54). It reads GET /api/home/cameras/{id}/live:
  // 20.6 records (screen/stream.ts videoParser, as CameraViewer and the screen viewers), decoded with WebCodecs and
  // drawn on a canvas. The default stream is the camera's small H.264 one. Snapshot saves the frame on the canvas as a
  // JPEG, since many cameras' own snapshot address fails. A camera that can pan and tilt gets a pad: holding an arrow
  // moves it at half speed, letting go stops it.
  import { onMount } from 'svelte';
  import Icon from './Icon.svelte';
  import { enc, hooks } from '../lib/api';
  import { ptz, snapshotName, type HomeCamera, type PtzDir } from '../lib/home';
  import { toast } from '../lib/ui.svelte';
  import { videoParser, type VConfig, type VRec } from '../screen/stream';

  let { camera }: { camera: HomeCamera } = $props();

  let status = $state('Connecting…'), err = $state(false), live = $state(false), size = $state('');
  let canvas = $state<HTMLCanvasElement>();
  let ctl: AbortController | null = null, retryT = 0, tickT = 0, rx = 0, closed = false;
  let cfg: VConfig | null = null, dec: VideoDecoder | null = null, needKey = true, decErrs = 0, g: CanvasRenderingContext2D | null = null;
  const say = (m: string, isErr = false) => { status = m; err = isErr; };

  function closeDecoder() {
    try { if (dec && dec.state !== 'closed') dec.close(); } catch { /* closed already */ }
    dec = null; needKey = true;
  }
  function stopStream() {
    ctl?.abort(); ctl = null;
    clearTimeout(retryT); clearInterval(tickT); closeDecoder(); g = null;
  }
  const retry = (ms: number) => { clearTimeout(retryT); retryT = window.setTimeout(() => { if (!closed) connect(); }, ms); };

  async function connect() {
    stopStream();
    live = false; cfg = null;
    if (typeof VideoDecoder === 'undefined') { say('This window can’t play video, so the camera can’t show here.', true); return; }
    say('Connecting…');
    const c = new AbortController();
    ctl = c;
    try {
      const res = await fetch(`/api/home/cameras/${enc(camera.id)}/live`, { cache: 'no-store', credentials: 'same-origin', signal: c.signal });
      if (ctl !== c) return;
      if (!res.ok) {
        const j = await res.json().catch(() => null);
        if (ctl !== c) return;
        if (res.status === 401 && j?.error === 'unauthorized') hooks.lost();
        ctl = null;
        say(j?.error || `Orbithread couldn’t do that (${res.status}). Try again.`, true);
        return;
      }
      const reader = res.body!.getReader(), feed = videoParser((r) => onRec(r, c));
      rx = Date.now();
      // The agent sends a keep-alive every 2 s while the camera is quiet: 10 s of nothing means the stream is gone.
      tickT = window.setInterval(() => { if (ctl === c && Date.now() - rx > 10000) { stopStream(); say('Reconnecting…'); retry(500); } }, 1000);
      for (;;) {
        const { done, value } = await reader.read();
        if (done) break;
        rx = Date.now();
        feed(value);
      }
      if (!c.signal.aborted && ctl === c) { stopStream(); say('Reconnecting…'); retry(1500); }
    } catch (e) {
      if (!c.signal.aborted && ctl === c) {
        stopStream();
        say((e as Error).name === 'TypeError' ? 'Can’t reach Orbithread' : (e as Error).message, true);
      }
    }
  }

  function onRec(r: VRec, c: AbortController) {
    if (ctl !== c) return;
    if (r.type === 1) onConfig(r.config);
    else if (r.type === 2) onFrame(r.key, r.ms, r.data);
  }
  function configure() {
    if (!cfg) return;
    try {
      if (!dec || dec.state === 'closed') {
        const dd: VideoDecoder = new VideoDecoder({ output: (f) => onOutput(f, dd), error: () => onDecErr(dd) });
        dec = dd;
      }
      dec.configure({ codec: cfg.codec, codedWidth: cfg.w, codedHeight: cfg.h, optimizeForLatency: true, hardwareAcceleration: decErrs ? 'no-preference' : 'prefer-hardware' });
      needKey = true;
    } catch { closeDecoder(); onDecErr(null); }
  }
  function onConfig(c: VConfig) {
    const prev = cfg;
    cfg = c;
    size = c.w ? `${c.w}×${c.h}` : '';
    if (!prev || prev.codec !== c.codec || prev.w !== c.w || prev.h !== c.h || !dec) configure();
    else needKey = true;
    if (!live) say('Waiting for the picture…');
  }
  function onFrame(key: boolean, ms: number, data: Uint8Array) {
    if (!cfg) return;
    if (!dec || dec.state !== 'configured') { if (!key) return; configure(); if (!dec) return; }
    if (!key && needKey) return;
    try { dec.decode(new EncodedVideoChunk({ type: key ? 'key' : 'delta', timestamp: ms * 1000, data })); needKey = false; }
    catch { closeDecoder(); }
  }
  function onOutput(f: VideoFrame, dd: VideoDecoder) {
    try {
      if (dd !== dec || !canvas || !ctl) return;
      const w = f.displayWidth, h = f.displayHeight;
      if (canvas.width !== w || canvas.height !== h) { canvas.width = w; canvas.height = h; g = null; }
      g ??= canvas.getContext('2d', { alpha: false });
      g?.drawImage(f, 0, 0, w, h);
    } finally { f.close(); }
    decErrs = 0;
    if (!live) { live = true; say(''); }
  }
  function onDecErr(dd: VideoDecoder | null) {
    if (dd && dd !== dec) return;
    dec = null; needKey = true;
    if (++decErrs > 5) { stopStream(); say('This window couldn’t play the camera’s video.', true); return; }
    connect(); // the agent sends the config again and starts from the next key frame
  }

  // snapshot: the frame on the canvas as a JPEG download.
  function snapshot() {
    if (!canvas || !live) return;
    canvas.toBlob((b) => {
      if (!b) { toast('Couldn’t take a snapshot', { error: true }); return; }
      const u = URL.createObjectURL(b), a = document.createElement('a');
      a.href = u; a.download = snapshotName(camera.name, new Date());
      document.body.append(a); a.click(); a.remove();
      setTimeout(() => URL.revokeObjectURL(u), 30000);
      toast(`Snapshot saved · ${a.download}`);
    }, 'image/jpeg', 0.92);
  }

  // ---- pan and tilt: move while held, stop when let go ----
  let moving: PtzDir | null = null;
  function ptzDown(e: PointerEvent, dir: PtzDir) {
    (e.currentTarget as HTMLElement).setPointerCapture?.(e.pointerId);
    moving = dir;
    ptz(camera.id, dir).catch((x) => toast((x as Error).message, { error: true }));
  }
  function ptzUp() {
    if (!moving) return;
    moving = null;
    ptz(camera.id, null).catch(() => {});
  }

  onMount(() => {
    connect();
    return () => { closed = true; stopStream(); if (moving) ptz(camera.id, null).catch(() => {}); };
  });
</script>

<div class="hcv">
  <div class="pic" class:live>
    <canvas bind:this={canvas} width="16" height="9" aria-label={`${camera.name}, live`}></canvas>
    {#if camera.motion?.motion}<span class="mo" role="status"><span class="dot"></span>Motion</span>{/if}
    {#if status}
      <div class="st" class:err role="status">
        {#if !err}<span class="spin"></span>{/if}<span>{status}</span>
        {#if err}<button type="button" class="btn sm press" onclick={connect}>Try again</button>{/if}
      </div>
    {/if}
    {#if camera.ptz}
      <div class="pad" role="group" aria-label="Pan and tilt">
        {#each [['up', 'chevron_up', 'Tilt up'], ['left', 'chevron_left', 'Pan left'], ['right', 'chevron_right', 'Pan right'], ['down', 'chevron_down', 'Tilt down']] as [d, ic, lbl] (d)}
          <button type="button" class={`ib sm ${d}`} aria-label={lbl} title={lbl} onpointerdown={(e) => ptzDown(e, d as PtzDir)} onpointerup={ptzUp} onpointercancel={ptzUp} onlostpointercapture={ptzUp}><Icon name={ic} size={16} /></button>
        {/each}
      </div>
    {/if}
  </div>
  <div class="bar">
    <small>{size ? `Live · ${size}` : 'Live'}</small>
    <button type="button" class="btn sm press" disabled={!live} onclick={snapshot}><Icon name="image" size={14} />Snapshot</button>
  </div>
</div>

<style>
  .hcv { display: grid; gap: 6px; width: 100%; }
  .pic { position: relative; aspect-ratio: 16 / 9; border-radius: 12px; overflow: hidden; background: #000; display: grid; place-items: center; }
  canvas { display: block; width: 100%; height: 100%; object-fit: contain; visibility: hidden; }
  .pic.live canvas { visibility: visible; }
  .st { position: absolute; display: flex; align-items: center; gap: 10px; padding: 8px 12px; border-radius: 12px; background: var(--raised); font-size: 13px; max-width: calc(100% - 24px); }
  .st.err { color: var(--bad); }
  .mo { position: absolute; top: 8px; left: 8px; display: inline-flex; align-items: center; gap: 6px; padding: 2px 8px; border-radius: 999px; background: #000a; color: #fff; font-size: 12px; }
  .dot { width: 8px; height: 8px; border-radius: 50%; background: var(--bad); }
  .pad { position: absolute; right: 8px; bottom: 8px; display: grid; grid-template-columns: repeat(3, 32px); grid-template-rows: repeat(3, 32px); }
  .pad button { background: #000a; color: #fff; border-radius: 50%; touch-action: none; }
  .pad .up { grid-column: 2; grid-row: 1; }
  .pad .left { grid-column: 1; grid-row: 2; }
  .pad .right { grid-column: 3; grid-row: 2; }
  .pad .down { grid-column: 2; grid-row: 3; }
  .bar { display: flex; align-items: center; justify-content: space-between; gap: 8px; }
  .bar small { color: var(--muted); }
</style>
