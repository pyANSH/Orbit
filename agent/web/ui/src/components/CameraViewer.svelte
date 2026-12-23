<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // A phone's camera in this PC's dashboard (docs/PROTOCOL.md 29.2/29.3). Lazy chunk (sheet "camera", arg = device
  // id). Opening it starts the link (POST …/link {"kind":"camera","op":"start"}) unless it already runs, waits for
  // the phone to allow it, then reads GET …/camera: 20.6 records (screen/stream.ts videoParser, as the screen and
  // phone-screen viewers), H.264 decoded with WebCodecs, drawn turned by the config's rotation (lib/medialink.ts).
  // Switch camera, torch (when the phone has one), snapshot (PNG download), and the camera as this PC's webcam (29.8);
  // closing it stops the camera unless it is the webcam.
  import { onMount } from 'svelte';
  import Icon from './Icon.svelte';
  import { api, enc, hooks, post } from '../lib/api';
  import { nameOf } from '../lib/devices';
  import { camConfig, keepsCamera, linkBody, linkStateOf, otherFacing, rotatedSize, rotationTransform, snapshotName, type CamConfig, type LinkInfo, type LinkState, type WebcamInfo } from '../lib/medialink';
  import { host } from '../lib/session.svelte';
  import { byId } from '../lib/store.svelte';
  import { closeSheet, toast, ui } from '../lib/ui.svelte';
  import { webcamPick } from '../lib/webcam';
  import { webcamAsked } from '../lib/webcam.svelte';
  import { canvasBox, videoParser, type VRec } from '../screen/stream';

  let { id }: { id: string } = $props();
  const name = $derived(nameOf(byId(id)) || 'the phone');
  const linkUrl = () => `/api/devices/${enc(id)}/link`;

  let status = $state('Connecting…'), err = $state(false), live = $state(false), cfg = $state<CamConfig | null>(null), pending = $state('');
  let view = $state<HTMLElement>(), canvas = $state<HTMLCanvasElement>();
  let ctl: AbortController | null = null, retryT = 0, tickT = 0, rx = 0, closed = false, started = false, seen = false;
  let dec: VideoDecoder | null = null, needKey = true, decErrs = 0, g: CanvasRenderingContext2D | null = null;
  let cw = $state(0), ch = $state(0);
  const say = (m: string, isErr = false) => { status = m; err = isErr; };

  function closeDecoder() {
    try { if (dec && dec.state !== 'closed') dec.close(); } catch { /* closed */ }
    dec = null; needKey = true;
  }
  function stopStream() {
    ctl?.abort(); ctl = null; live = false;
    clearTimeout(retryT); clearInterval(tickT); closeDecoder(); g = null;
  }
  const retry = (ms: number) => { clearTimeout(retryT); retryT = window.setTimeout(() => { if (!closed) connect(); }, ms); };

  // open: start the link unless it runs or is being asked already, then read the stream.
  async function open() {
    stopStream();
    cfg = null; seen = false; say('Connecting…');
    if (typeof VideoDecoder === 'undefined') { say('This window can’t play video, so the camera can’t show here.', true); return; }
    try {
      const r = linkStateOf(await api(linkUrl(), { timeout: 8000 })), cam = r.links.camera;
      if (!closed) onLink(r);
      if (!cam?.on && !cam?.waiting) await post(linkUrl(), linkBody('camera', 'start'), { timeout: 15000 });
      started = true;
      if (closed) return;
      if (!cam?.on) say(`Waiting for ${name} · allow the camera on the phone`);
      connect();
    } catch (e) { if (!closed) say((e as Error).message, true); }
  }

  // why: after a 404 or the end of the stream, what the link does now → wait, read again, or show why it ended.
  async function why(): Promise<'retry' | 'wait' | string> {
    try {
      const cam = linkStateOf(await api(linkUrl(), { timeout: 8000 })).links.camera;
      if (cam?.on) return 'retry';
      if (cam?.waiting) return 'wait';
      return cam?.error || (seen ? `${name}’s camera closed` : `${name} didn’t open its camera`);
    } catch (e) { return (e as Error).message; }
  }
  async function after(prev: 'gone' | 'ended') {
    if (closed) return;
    const w = await why();
    if (closed) return;
    if (w === 'wait') { say(`Waiting for ${name} · allow the camera on the phone`); retry(1000); }
    else if (w === 'retry') { if (prev === 'ended') say('Reconnecting…'); retry(prev === 'gone' ? 700 : 300); }
    else { started = false; say(w, true); }
  }

  async function connect() {
    stopStream();
    const c = new AbortController();
    ctl = c;
    try {
      const res = await fetch(`/api/devices/${enc(id)}/camera`, { cache: 'no-store', credentials: 'same-origin', signal: c.signal });
      if (ctl !== c) return;
      if (!res.ok) {
        const j = await res.json().catch(() => null);
        if (ctl !== c) return;
        if (res.status === 401 && j?.error === 'unauthorized') hooks.lost();
        ctl = null;
        if (res.status === 404) { after('gone'); return; } // no camera stream yet
        say(j?.error || `Orbithread couldn’t do that (${res.status}). Try again.`, true);
        return;
      }
      const reader = res.body!.getReader(), feed = videoParser((r) => onRec(r, c));
      rx = Date.now();
      tickT = window.setInterval(() => { if (ctl === c && Date.now() - rx > 8000) { stopStream(); after('ended'); } }, 1000); // keep-alives every 2 s
      for (;;) {
        const { done, value } = await reader.read();
        if (done) break;
        rx = Date.now();
        feed(value);
      }
      if (!c.signal.aborted && ctl === c) { stopStream(); after('ended'); }
    } catch (e) {
      if (!c.signal.aborted && ctl === c) {
        stopStream();
        if ((e as Error).name === 'TypeError') { say('Can’t reach Orbithread', true); return; }
        say((e as Error).message, true);
      }
    }
  }

  function onRec(r: VRec, c: AbortController) {
    if (ctl !== c) return;
    if (r.type === 1) onConfig(camConfig(r.config));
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
  function onConfig(c: CamConfig) {
    const prev = cfg;
    cfg = c; seen = true;
    if (pending === 'switch' && prev && prev.facing !== c.facing) pending = '';
    if (pending === 'torch' && prev && prev.torch !== c.torch) pending = '';
    if (!prev || prev.codec !== c.codec || prev.w !== c.w || prev.h !== c.h || !dec) configure();
    else needKey = true; // a key frame follows every config
    if (!live) say(`Waiting for ${name}’s picture…`);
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
      if (dd !== dec || !canvas || !ctl || !cfg) return;
      const w = f.displayWidth, h = f.displayHeight, rot = cfg.rotation, sz = rotatedSize(w, h, rot);
      if (canvas.width !== sz.w || canvas.height !== sz.h) { canvas.width = sz.w; canvas.height = sz.h; g = null; sizeCanvas(); }
      g ??= canvas.getContext('2d', { alpha: false });
      if (!g) return;
      g.setTransform(...rotationTransform(rot, w, h));
      g.drawImage(f, 0, 0, w, h);
      g.setTransform(1, 0, 0, 1, 0, 0);
    } finally { f.close(); }
    decErrs = 0;
    if (!live) { live = true; say(''); }
  }
  function onDecErr(dd: VideoDecoder | null) {
    if (dd && dd !== dec) return;
    dec = null; needKey = true;
    if (++decErrs > 5) { stopStream(); say('This window couldn’t play the camera’s video.', true); return; }
    connect(); // the PC replays the config and starts from the next key frame
  }

  // ---- sizing ----
  function sizeCanvas() {
    if (!view || !canvas || canvas.width < 16) return;
    const b = canvasBox(canvas.width, canvas.height, view.clientWidth - 24, view.clientHeight - 24, devicePixelRatio || 1, true);
    if (b) { cw = b.w; ch = b.h; }
  }

  // ---- controls ----
  async function send(op: 'switch' | 'torch') {
    if (!cfg || pending) return;
    pending = op;
    try {
      await post(linkUrl(), op === 'switch' ? linkBody('camera', 'switch', { facing: otherFacing(cfg.facing) }) : linkBody('camera', 'torch', { on: !cfg.torch }));
      setTimeout(() => { if (pending === op) pending = ''; }, 6000); // the next config shows the change
    } catch (e) { pending = ''; toast((e as Error).message, { error: true }); }
  }

  // ---- the camera as this PC's webcam ----
  let web = $state<WebcamInfo | null>(null), webOn = $state(false);
  let webPost: Promise<unknown> | null = null, webActs = 0; // webActs: a poll from before a click says nothing about now
  function onLink(r: LinkState) {
    web = r.webcam;
    const cam: LinkInfo | undefined = r.links.camera, was = webOn;
    webOn = cam?.webcam === true;
    if (webOn) webcamAsked.set(id, 'on');
    else if (was && cam?.on && cam.error) toast(cam.error, { error: true }); // the webcam ended, the camera goes on
  }
  async function pollLink() {
    const at = webActs;
    try { const r = linkStateOf(await api(linkUrl(), { timeout: 8000 })); if (!closed && at === webActs) onLink(r); } catch { /* the next one */ }
  }
  async function toggleWebcam() {
    if (!cfg || pending || !web?.supported) return;
    if (!webOn && !web.ready) { toast(web.hint || `Needs OBS Studio on ${host.here}`, { error: true }); return; }
    const on = !webOn, dev = id;
    pending = 'webcam'; webActs++;
    try {
      webPost = post(linkUrl(), linkBody('camera', 'webcam', { on }), { timeout: 15000 });
      await webPost;
      webOn = on;
      if (on) { webcamAsked.set(dev, 'on'); if (!closed) toast(webcamPick(web.name)); } else webcamAsked.delete(dev);
    } catch (e) { if (!closed) toast((e as Error).message, { error: true }); }
    finally { webPost = null; webActs++; pending = ''; }
  }
  // leave: closing the window stops the camera, unless it is this PC's webcam (the server knows; it may have been made
  // that elsewhere) or the window is open again.
  async function leave() {
    const dev = id, url = linkUrl(); // read now: once the window is gone its id is too
    if (web?.supported) {
      await webPost?.catch(() => {});
      let keep = webOn;
      try { keep = keepsCamera(linkStateOf(await api(url, { timeout: 8000 })).links.camera, webcamAsked.get(dev) ?? ''); } catch { /* what it was */ }
      if (keep || (ui.sheet === 'camera' && ui.sheetArg === dev)) return;
    }
    api(`${url}/camera`, { method: 'DELETE' }).catch(() => {});
  }
  function snapshot() {
    if (!canvas || !live) return;
    canvas.toBlob((b) => {
      if (!b) { toast('Couldn’t take a snapshot', { error: true }); return; }
      const u = URL.createObjectURL(b), a = document.createElement('a');
      a.href = u; a.download = snapshotName(name, new Date());
      document.body.append(a); a.click(); a.remove();
      setTimeout(() => URL.revokeObjectURL(u), 30000);
      toast(`Snapshot saved · ${a.download}`);
    }, 'image/png');
  }
  function onKey(e: KeyboardEvent) {
    if (e.ctrlKey || e.metaKey || e.altKey || (e.target as HTMLElement)?.closest?.('input, textarea, select')) return;
    const k = e.key.toLowerCase();
    if (k === 'c') { e.preventDefault(); send('switch'); }
    else if (k === 't' && cfg?.torchAvailable) { e.preventDefault(); send('torch'); }
    else if (k === 's') { e.preventDefault(); snapshot(); }
    else if (k === 'w' && web?.supported) { e.preventDefault(); toggleWebcam(); }
  }

  onMount(() => {
    open();
    const ro = new ResizeObserver(sizeCanvas);
    if (view) ro.observe(view);
    const linkT = window.setInterval(() => { if (web?.supported) pollLink(); }, 4000);
    return () => {
      closed = true;
      clearInterval(linkT);
      ro.disconnect();
      stopStream();
      if (started) leave();
    };
  });
</script>

<svelte:window onkeydown={onKey} />

<div class="cam" role="dialog" aria-modal="true" aria-label={`${name}’s camera`}>
  <div class="bar" role="toolbar" aria-label="Camera controls">
    <span class="nm" title={name}><Icon name="camera" size={15} />{name}’s camera{#if cfg}<small>{cfg.facing === 'front' ? 'Front' : 'Back'} · {cfg.w}×{cfg.h}</small>{/if}</span>
    <button type="button" class="ib sm" disabled={!cfg || !!pending} aria-busy={pending === 'switch'} onclick={() => send('switch')}
      title="Switch camera · C" aria-label={`Switch to the ${cfg ? otherFacing(cfg.facing) : 'other'} camera`}>
      {#if pending === 'switch'}<span class="spin"></span>{:else}<Icon name="camera_switch" size={16} />{/if}</button>
    {#if cfg?.torchAvailable}
      <button type="button" class="ib sm" class:on={cfg.torch} disabled={!!pending} aria-busy={pending === 'torch'} aria-pressed={cfg.torch} onclick={() => send('torch')}
        title={`${cfg.torch ? 'Flashlight off' : 'Flashlight on'} · T`} aria-label="Flashlight">
        {#if pending === 'torch'}<span class="spin"></span>{:else}<Icon name={cfg.torch ? 'flashlight' : 'flashlight_off'} size={16} />{/if}</button>
    {/if}
    {#if web?.supported}
      <button type="button" class="ib sm" class:on={webOn} disabled={!cfg || !!pending} aria-busy={pending === 'webcam'} aria-pressed={webOn} onclick={toggleWebcam}
        title={webOn ? `${webcamPick(web.name)} · W` : `Use as ${host.here}’s webcam · W`} aria-label={`Use as ${host.here}’s webcam`}>
        {#if pending === 'webcam'}<span class="spin"></span>{:else}<Icon name="webcam" size={16} />{/if}</button>
    {/if}
    <button type="button" class="ib sm" disabled={!live} onclick={snapshot} title="Snapshot (PNG) · S" aria-label="Save a snapshot"><Icon name="image" size={16} /></button>
    <span class="sep"></span>
    <button type="button" class="ib sm bye" onclick={() => closeSheet()} title="Close · Esc" aria-label="Close the camera"><Icon name="close" size={16} /></button>
  </div>
  <div class="view" bind:this={view}>
    <div class="pic" class:live style:width={live && cw ? `${cw}px` : null} style:height={live && ch ? `${ch}px` : null}>
      <canvas bind:this={canvas} width="16" height="9" aria-label={`${name}’s camera`}></canvas>
    </div>
    {#if status}
      <div class="st" class:err role="status">
        {#if !err}<span class="spin"></span>{/if}<span>{status}</span>
        {#if err}<button type="button" class="btn sm press" onclick={open}>Try again</button>{/if}
      </div>
    {/if}
  </div>
</div>

<style>
  .cam { position: fixed; inset: 0; z-index: 45; display: flex; flex-direction: column; background: #0b0b0d; color: var(--text); }
  .bar { display: flex; align-items: center; gap: 2px; height: 44px; padding: 0 8px; background: var(--glass); backdrop-filter: blur(16px); border-bottom: 1px solid var(--line); }
  .nm { flex: 1; min-width: 0; display: flex; align-items: center; gap: 8px; padding: 0 6px; font-size: 13px; font-weight: 500; overflow: hidden; white-space: nowrap; text-overflow: ellipsis; }
  .nm small { color: var(--muted); font-size: 12px; font-weight: 400; }
  .sep { width: 1px; height: 18px; margin: 0 4px; background: var(--line); }
  .bye:hover { color: var(--danger) !important; }
  .view { position: relative; flex: 1; min-height: 0; display: grid; place-items: center; overflow: hidden; }
  .pic { border-radius: 14px; overflow: hidden; background: #000; box-shadow: 0 0 0 1px #ffffff1a, 0 18px 50px -20px #000; display: none; }
  .pic.live { display: block; }
  canvas { display: block; width: 100%; height: 100%; }
  .st { position: absolute; display: flex; align-items: center; gap: 10px; padding: 10px 14px; border-radius: 14px; background: var(--raised); font-size: 13px; max-width: calc(100% - 24px); }
  .st.err { color: var(--bad); }
</style>
