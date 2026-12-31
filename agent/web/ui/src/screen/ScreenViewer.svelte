<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Screen view and control of another PC (Labs, docs/REDESIGN.md 9.4; PROTOCOL 19.6 session → stream/input, 20.5
  // changed tiles, 20.6 H.264 + one window + input pipe). Lazy chunk: only loaded when opened. The other PC asks its
  // user first. H.264 when both ends can (WebCodecs, drawn the moment a frame decodes), else tiles, else MJPEG.
  // Modes: 'screen' (the Orbit window, toolbar), 'app' (one shared window in a window of its own shape, no chrome),
  // 'full' (borderless over the monitor). Typing goes through a hidden textarea (IME, dictation, Ctrl+V) unless the
  // keyboard is captured natively (/api/app/keys); Ctrl+Alt shortcuts arrive from either side.
  import { onMount, tick, untrack } from 'svelte';
  import Icon from '../components/Icon.svelte';
  import Menu, { type Item } from '../components/Menu.svelte';
  import { api, enc, hooks, post, type ApiError } from '../lib/api';
  import { dict, screenMonitors } from '../lib/core';
  import { nameOf } from '../lib/devices';
  import { appShortcut, pref, screenShortcut, setPref } from '../lib/prefs';
  import { isPinned, noteApp, togglePin } from '../lib/shortcuts.svelte';
  import { host } from '../lib/session.svelte';
  import { byId, selfId, sendDropTo } from '../lib/store.svelte';
  import { backPage, toast } from '../lib/ui.svelte';
  import { pcCamBusy, pcCamFor, pcCamLabel, pcCamPick, pcCamSaid, pcCamShown } from '../lib/webcam';
  import { pcCam, setPcCam, watchPcCam } from '../lib/webcam.svelte';
  import { streamFormat, grabOf, type Grab,
    BTN, PRESETS, PRESET_ORDER, SCR_KEYS, SHORTCUT_KEYS, appBox, canvasBox, cursorCss, cursorPng, filterWins, fitSize, inputQueue, isCtl, keyEvent,
    nextPreset, presetOf, rememberedWindow, shortcutAction, shortcutCap, shortcutFor, shortcutLabel, streamScale, takePart, tileParser, videoParser,
    videoQuery, videoScale, winList, type Area, type Frame, type InputEv, type RWin, type Shortcut, type TargetMem, type VConfig, type VCursor, type VInfo, type VRec,
  } from './stream';

  // pop: this page is a pop-out window (POST /api/app/popout): no native window modes or keyboard grab there.
  // take: the session the Orbit window let go of for it (toOrbit): streamed on first, so the other PC doesn't ask again.
  let { id, pop = false, take = '' }: { id: string; pop?: boolean; take?: string } = $props();
  const d = $derived(byId(id));
  const name = $derived(nameOf(d) || 'the other PC');
  // this PC's camera as that PC's webcam (PROTOCOL 29.8); it goes on when this window closes, as its device page shows
  const camFor = $derived(pcCamFor(d, selfId())), cam = $derived(pcCam(id));
  $effect(() => { if (camFor) return watchPcCam(id); });
  let camWas = untrack(() => pcCam(id).phase);
  $effect(() => {
    const said = pcCamSaid(camWas, cam, name);
    if (said) toast(said, { error: cam.phase === 'error' });
    camWas = cam.phase;
  });

  type Mode = 'screen' | 'app' | 'full';
  let mons = $state<{ width: number; height: number; primary: boolean }[]>([]), mon = $state(0);
  let caps = $state({ video: false, windows: false }), noVideo = false; // noVideo: 409 (no encoder there) → tiles for this session
  let fmt = $state<'' | 'h264' | 'tiles' | 'mjpeg'>(''), win = $state<RWin | null>(null), title = $state(''), area = $state<Area>(pref<boolean>('scrTaskbar', false) === true ? 'work' : 'full');
  let control = $state(pref<boolean>('scrControl', true) !== false), quality = $state(presetOf(pref<string>('scrQ', 'auto'))), fit = $state(pref<boolean>('scrFit', true) !== false);
  let ptrCtl = $state(pref<boolean>('scrPtr', false) === true), ptrView = $state(pref<boolean>('scrPtrView', true) !== false), match = $state(pref<boolean>('scrMatch', true) !== false);
  // keyboard capture per mode: 'all' keys, just the 'win' key (+ its shortcuts), or 'off' (older prefs were booleans)
  let grabFull = $state(grabOf(pref<unknown>('scrGrab', null), 'all')), grabApp = $state(grabOf(pref<unknown>('scrGrabApp', null), 'off'));
  let session = $state(''), status = $state('Connecting…'), err = $state(false), retry = $state(''), waiting = $state(false), live = $state(false);
  let bar = $state(true), pin = $state(pref<boolean>('scrPin', false) === true), menu = $state<'' | 'q' | 'keys' | 'more'>(''), mode = $state<Mode>('screen');
  let stats = $state(false), help = $state(false), picker = $state(false), dropping = $state(false), focused = $state(true), released = $state(false);
  let cur = $state<VCursor | null>(null), st = $state({ fps: 0, kbps: 0, lat: 0, efps: 0, ekbps: 0, q: '', enc: '', hw: false, w: 0, h: 0, codec: '', drop: 0 });
  let view: HTMLElement, canvas: HTMLCanvasElement, kb: HTMLTextAreaElement, barEl: HTMLElement, qBtn = $state<HTMLElement>(), keysBtn = $state<HTMLElement>(), moreBtn = $state<HTMLElement>();
  let ask = $state<AbortController | null>(null);
  let ctl: AbortController | null = null, sending = false, rx = 0, tickT = 0, barT = 0, edgeT = 0, fitT = 0, nFrames = 0, nBytes = 0;
  let tq: Frame[] = [], pumping = false, paint: { fr: Frame; bmps: (ImageBitmap | undefined)[] }[] = [], raf = 0, drawing = false, next: Uint8Array | null = null;
  let helpBtn = $state<HTMLElement>();
  let wantT = '', wantAt = 0, wheel = 0, wheelX = 0, lastFit = '', sentScale = 1, domFull = false;
  // H.264 decoding (not reactive: touched per frame)
  let dec: VideoDecoder | null = null, vcfg: VConfig | null = null, needKey = true, idrAt = 0, decErrs = 0, g: CanvasRenderingContext2D | null = null;
  let swDecode = $state(false); // after a hardware decoder error
  const iq = inputQueue();

  const immersive = $derived(mode !== 'screen');
  const showPtr = $derived(control ? ptrCtl : ptrView);
  const preset = $derived(PRESETS[quality]);
  const canWindows = $derived(caps.video && caps.windows && fmt !== 'tiles' && fmt !== 'mjpeg');
  const grabMode = $derived(mode === 'app' ? grabApp : grabFull), grabOn = $derived(grabMode !== 'off');
  const barTitle = $derived(win ? `${title || win.title || win.app} · ${name}` : name);
  const say = (msg: string, o: { err?: boolean; retry?: string; wait?: boolean } = {}) => { status = msg; err = !!o.err; retry = o.retry || ''; waiting = !!o.wait; };
  const dpr = () => devicePixelRatio || 1;
  const ctx = () => (g ??= canvas.getContext('2d', { alpha: false, desynchronized: true }));
  const useVideo = () => caps.video && !noVideo;
  const focusScreen = () => kb?.focus({ preventScroll: true });

  // ---- per-device memory: the last window (app + title) or monitor and taskbar choice ----
  const memAll = () => dict<TargetMem>(pref<unknown>('scrTarget', null));
  const memory = (): TargetMem => memAll()[id] || {};
  function remember(m: TargetMem) { const all = memAll(); all[id] = m; setPref('scrTarget', { ...all }); }

  function closeDecoder() {
    try { if (dec && dec.state !== 'closed') dec.close(); } catch { /* already closed */ }
    dec = null; needKey = true;
  }
  function stopStream() {
    ask?.abort(); ask = null; ctl?.abort(); ctl = null; session = ''; live = false; locked = false;
    clearInterval(tickT); cancelAnimationFrame(raf); raf = 0;
    for (const p of paint) for (const b of p.bmps) b?.close();
    paint = []; tq = []; iq.clear(); closeDecoder(); vcfg = null;
  }

  async function canDecode() {
    if (typeof VideoDecoder === 'undefined') return false;
    try { return (await VideoDecoder.isConfigSupported({ codec: 'avc1.640028' })).supported === true; } catch { return false; }
  }
  async function info() {
    say('Connecting…', { wait: true });
    try {
      const r = await api(`/api/devices/${enc(id)}/screen/info`);
      if (!r.enabled) throw new Error(`Screen sharing is turned off on ${name}`);
      mons = screenMonitors(r.monitors);
      const m = memory();
      mon = Number.isInteger(m.monitor) && m.monitor! >= 0 && m.monitor! < mons.length ? m.monitor! : Math.max(0, mons.findIndex((x) => x.primary));
      if (m.area === 'work' || m.area === 'full') area = m.area;
      caps = { video: Array.isArray(r.video) && r.video.includes('h264') && (await canDecode()), windows: r.windows === true };
      noVideo = false;
      const reuse = took ? '' : take;
      took = true;
      start(reuse);
    } catch (e) { say((e as Error).message, { err: true, retry: 'Try again' }); }
  }

  // start asks the other PC for a session (it shows a prompt there), reopens the remembered window, then streams.
  // reuse: a session handed over by the Orbit window (take): no asking; if it's gone, the stream asks anew.
  let took = false;
  async function start(reuse = '') {
    stopStream();
    const a = new AbortController();
    ask = a;
    say(reuse ? 'Connecting…' : `Waiting for approval on ${name}…`, { wait: true });
    try {
      const r = reuse ? { session: reuse } : await post(`/api/devices/${enc(id)}/screen/session`, { monitor: mon, control }, { timeout: 55000, signal: a.signal });
      if (ask !== a) return;
      if (!r.session) throw new Error('The screen didn’t open. Try again.');
      session = r.session;
      const m = memory();
      if (useVideo() && caps.windows && m.app) {
        say('Connecting…', { wait: true });
        const w = await api(`/api/devices/${enc(id)}/screen/windows?session=${enc(r.session)}`, { signal: a.signal }).then((j) => rememberedWindow(winList(j), m), () => null);
        if (ask !== a) return;
        if (w) setWin(w); else { dropWin(); toast(`${m.app} isn’t open on ${name} · showing the whole screen`); }
      }
      ask = null;
      stream(r.session, !!reuse, !!reuse);
    } catch (e) {
      const x = e as ApiError;
      if (ask !== a || x.cancelled) return;
      ask = null;
      say(x.timeout ? `No answer from ${name}. Nobody allowed it in time.` : x.status === 403 && /isn't allowed/.test(x.message) ? `${name} said no: ${x.message}.`
        : x.status === 429 ? `${name}'s screen is already shared with too many devices.` : x.message, { err: true, retry: 'Ask again' });
    }
  }
  // restream: a new stream on the same session (a window picked while nothing streamed).
  function restream() {
    const s = session;
    if (!s) return start();
    ctl?.abort(); ctl = null; closeDecoder(); live = false;
    stream(s, true);
  }

  const vScale = () => (win ? videoScale(preset.scale, false, 0, 0) : videoScale(preset.scale, fit || immersive, (view?.clientWidth || innerWidth) * dpr(), mons[mon]?.width || 0));

  // takeover: replace a stream still running on the session (the Orbit window's, handed over to this pop-out)
  async function stream(s: string, again = false, takeover = false) {
    if (document.visibilityState !== 'visible') return;
    const c = new AbortController(), video = useVideo(), m = mons[mon] || { width: 1920 };
    ctl = c;
    let url = `/api/devices/${enc(id)}/screen/stream?`;
    if (video) url += videoQuery(s, preset, { scale: (sentScale = vScale()), window: win?.id, monitor: mon, area });
    else {
      const [fps, f, jq] = preset.tiles, scale = streamScale(fit, (view?.clientWidth || innerWidth) * dpr(), f, m.width);
      url += `session=${enc(s)}&fps=${fps}&scale=${scale}&q=${jq}&fmt=tiles${control && !showPtr ? '&cursor=0' : ''}`;
    }
    if (takeover) url += '&takeover=1';
    say('Connecting…', { wait: true });
    try {
      const res = await fetch(url, { cache: 'no-store', credentials: 'same-origin', signal: c.signal });
      if (!res.ok) {
        const j = await res.json().catch(() => null);
        if (ctl !== c) return;
        if (video && res.status === 409) { noVideo = true; return void stream(s, again, takeover); } // no H.264 encoder there: tiles
        if (video && res.status === 404 && win) { const a = win.app; clearWin(); toast(`${a || 'That window'} isn’t open on ${name} any more`); return void stream(s, again, takeover); }
        if (res.status === 401 && j?.error === 'unauthorized') hooks.lost();
        if (again && [403, 404, 410].includes(res.status)) return void start(); // the session ended with the last stream
        throw new Error(j?.error || `Orbithread couldn’t do that (${res.status}). Try again.`);
      }
      const reader = res.body!.getReader(), ct = res.headers.get('content-type') || '';
      let first: ReadableStreamReadResult<Uint8Array> | null = await reader.read(); // the format by its type, else by its first bytes (an older relay may relabel it)
      if (ctl !== c) return;
      fmt = streamFormat(ct, first.value);
      st.drop = 0; decErrs = 0; lastFit = ''; cur = null; wantT = '';
      let buf = new Uint8Array(0);
      rx = Date.now();
      clearInterval(tickT);
      tickT = window.setInterval(() => {
        if (ctl !== c) return;
        // tiles and video send a keep-alive every 2 s: 8 s of silence = gone
        if (fmt !== 'mjpeg' && Date.now() - rx > 8000) { stopStream(); say('The connection to the other PC stopped.', { err: true, retry: 'Reconnect' }); return; }
        st.fps = nFrames; st.kbps = Math.round((nBytes * 8) / 1000); nFrames = 0; nBytes = 0;
        if (fmt === 'h264' && needKey && vcfg && dec) wantKey(); // still waiting for a key frame
      }, 1000);
      const feed = fmt === 'h264' ? videoParser((r) => onRec(r, c)) : fmt === 'tiles' ? tileParser((fr) => { if (fr.tiles.length) ready(); queue(fr, c); }) : null;
      for (;;) {
        const { done, value } = first ?? (await reader.read());
        first = null;
        if (done) break;
        rx = Date.now(); nBytes += value.length;
        if (feed) { feed(value); continue; }
        // an older Orbit there ignores fmt and sends MJPEG
        const nb = new Uint8Array(buf.length + value.length);
        nb.set(buf); nb.set(value, buf.length); buf = nb;
        for (let p; (p = takePart(buf));) { buf = p.rest; ready(); drawFrame(p.part, c); }
      }
      if (!c.signal.aborted && !handing) {
        ctl = null; session = ''; live = false; say('The screen session ended.', { err: true, retry: 'Reconnect' });
      }
    } catch (e) {
      if (!c.signal.aborted && !handing) { if (ctl === c) ctl = null; session = ''; live = false; say((e as Error).name === 'TypeError' ? 'Can’t reach Orbithread' : (e as Error).message, { err: true, retry: 'Reconnect' }); }
    } finally { if (ctl === c || !ctl) clearInterval(tickT); }
  }
  function ready() {
    if (live) return;
    live = true; say('');
    if (control && !picker) focusScreen();
  }

  // ---- H.264 (20.6) ----
  function onRec(r: VRec, c: AbortController) {
    if (ctl !== c) return;
    if (locked && (r.type === 1 || r.type === 2)) { locked = false; say(live ? '' : 'Connecting…', { wait: !live }); } // the desktop is back
    if (r.type === 2) onFrame(r.key, r.ms, r.data);
    else if (r.type === 3) onCursor(r.cursor);
    else if (r.type === 1) onConfig(r.config);
    else if (r.type === 4) onInfo(r.info);
  }
  function configure() {
    if (!vcfg) return;
    try {
      if (!dec || dec.state === 'closed') {
        const dd: VideoDecoder = new VideoDecoder({ output: (f) => onOutput(f, dd), error: () => onDecErr(dd) });
        dec = dd;
      }
      dec.configure({
        codec: vcfg.codec, codedWidth: vcfg.w, codedHeight: vcfg.h, optimizeForLatency: true, hardwareAcceleration: swDecode ? 'no-preference' : 'prefer-hardware',
        colorSpace: { primaries: 'bt709', transfer: 'bt709', matrix: 'bt709', fullRange: false },
      });
      needKey = true;
    } catch { closeDecoder(); onDecErr(null); }
  }
  function onConfig(cf: VConfig) {
    vcfg = cf;
    Object.assign(st, { enc: String(cf.encoder || ''), hw: cf.hw === true, codec: cf.codec, w: cf.w, h: cf.h });
    const t = cf.target, tk = t && typeof t === 'object' ? (t.window ? `w${t.window}` : `m${t.monitor}`) : '';
    if (wantT && (tk === wantT || Date.now() - wantAt > 3000)) wantT = '';
    if (t && typeof t === 'object' && !wantT) { // not while a target change is on its way
      if (Number.isInteger(t.monitor) && t.monitor >= 0 && t.monitor < mons.length) mon = t.monitor;
      if (!t.window) { dropWin(); if (t.area === 'work' || t.area === 'full') area = t.area; }
      else if (win?.id !== t.window) win = { id: String(t.window), title: String(t.title || ''), app: '', icon: '', w: cf.w, h: cf.h, min: false };
      if (typeof t.title === 'string') title = t.title;
    }
    configure();
    lastFit = '';
    scheduleFit();
  }
  function onFrame(key: boolean, ms: number, data: Uint8Array) {
    send({ t: 'ack', ms }); // on arrival: the other PC paces itself by what reached us (decoding is ours to keep up)
    if (!vcfg) return;
    if (!dec || dec.state !== 'configured') {
      if (!key) return void wantKey();
      configure();
      if (!dec) return;
    }
    if (!key && needKey) { st.drop++; return void wantKey(); } // key frames are big: ask only when the picture is lost
    try { dec.decode(new EncodedVideoChunk({ type: key ? 'key' : 'delta', timestamp: ms * 1000, data })); needKey = false; }
    catch { closeDecoder(); wantKey(true); }
  }
  function wantKey(now = false) {
    if (!now && Date.now() - idrAt < 2000) return;
    idrAt = Date.now();
    send({ t: 'idr' });
  }
  function onOutput(f: VideoFrame, dd: VideoDecoder) {
    try {
      if (dd !== dec || !canvas || !ctl) return;
      const w = f.displayWidth, h = f.displayHeight;
      if (canvas.width !== w || canvas.height !== h) { canvas.width = w; canvas.height = h; sizeCanvas(); }
      ctx()?.drawImage(f, 0, 0, w, h); // now: no rAF wait (the canvas is desynchronized where supported)
    } finally { f.close(); }
    nFrames++; decErrs = 0;
    ready();
  }
  function onDecErr(dd: VideoDecoder | null) {
    if (dd && dd !== dec) return;
    dec = null; needKey = true; swDecode = true; st.drop++;
    if (++decErrs > 5) { noVideo = true; toast(`Video doesn’t play here — showing ${name} in a slower mode`, { error: true }); return restream(); }
    wantKey(true);
  }
  function onCursor(c: VCursor) {
    if (!c || typeof c !== 'object') return;
    const x = Math.min(1, Math.max(0, Number(c.x) || 0)), y = Math.min(1, Math.max(0, Number(c.y) || 0));
    // an image pointer's PNG comes once per shape: keep the last one
    const keep = c.shape === 'image' && !c.png && cur?.shape === 'image' ? { png: cur.png, hx: cur.hx, hy: cur.hy } : {};
    cur = { ...c, ...keep, x, y, on: c.on !== false, shape: String(c.shape || 'default') };
  }
  let blockedTold = 0, heldTold = 0, locked = false;
  function onInfo(i: VInfo) {
    if (i.locked === true && !locked) { // locked, or a UAC prompt: nothing to capture until it's answered (PROTOCOL 20.6)
      locked = true;
      say(`${name} is locked or showing an admin prompt · waiting for it`, { wait: true });
    }
    if (i.blocked === true && Date.now() - blockedTold > 20_000) { // Windows drops input into an admin window from a non-admin Orbit
      blockedTold = Date.now();
      toast(`${name} ignores clicks and keys: it’s locked, or an admin window is in front. Someone there has to close or answer it.`, { error: true });
    }
    if (i.held === true && Date.now() - heldTold > 20_000) { // a game holds the pointer: Orbit stops sending (PROTOCOL 48.4)
      heldTold = Date.now();
      toast(`A game or another program on ${name} is holding the pointer, so Orbithread can’t control it. Close it there to go on.`, { error: true });
    }
    if (typeof i.lat === 'number') st.lat = Math.round(i.lat);
    if (typeof i.fps === 'number') st.efps = Math.round(i.fps);
    if (typeof i.kbps === 'number') st.ekbps = Math.round(i.kbps);
    if (typeof i.q === 'string') st.q = i.q.slice(0, 40);
    if (typeof i.title === 'string' && i.title && i.title !== title) {
      title = i.title.slice(0, 300);
      if (mode === 'app') post('/api/app/window', { mode: 'app', title: appTitle() }).catch(() => {});
    }
    if (i.closed === true && win) {
      const a = win.app || title || 'The window';
      clearWin(); // the stream goes on with the window's screen (a config follows)
      openPicker(`${a} was closed on ${name}.`);
    }
  }

  // ---- tiles (20.5) and MJPEG ----
  function queue(fr: Frame, c: AbortController) {
    if (!fr.tiles.length || ctl !== c) return;
    if (fr.full) tq = [];
    tq.push(fr);
    pump(c);
  }
  async function pump(c: AbortController) {
    if (pumping) return;
    pumping = true;
    try {
      while (tq.length && ctl === c) {
        const fr = tq.shift()!;
        const bmps = (await Promise.allSettled(fr.tiles.map((t) => createImageBitmap(new Blob([t.b as BlobPart], { type: 'image/jpeg' }))))).map((r) => (r.status === 'fulfilled' ? r.value : undefined));
        if (ctl !== c) { for (const b of bmps) b?.close(); break; }
        if (fr.full) { for (const p of paint) for (const b of p.bmps) b?.close(); paint = []; }
        paint.push({ fr, bmps });
        raf ||= requestAnimationFrame(paintTiles);
      }
    } finally { pumping = false; }
    if (tq.length && ctl) pump(ctl);
  }
  function paintTiles() {
    raf = 0;
    const todo = paint;
    paint = [];
    const gg = canvas && ctl ? ctx() : null;
    for (const { fr, bmps } of todo) {
      if (gg && fr.full && (canvas.width !== fr.w || canvas.height !== fr.h)) { canvas.width = fr.w; canvas.height = fr.h; st.w = fr.w; st.h = fr.h; sizeCanvas(); }
      fr.tiles.forEach((t, i) => { const b = bmps[i]; if (b) { gg?.drawImage(b, t.x, t.y); b.close(); } });
      nFrames++;
    }
  }
  async function drawFrame(bytes: Uint8Array, c: AbortController) {
    if (drawing) { next = bytes; return; }
    drawing = true;
    try {
      for (let b: Uint8Array | null = bytes; b; b = next) {
        next = null;
        const bmp = await createImageBitmap(new Blob([b as BlobPart], { type: 'image/jpeg' }));
        if (canvas && ctl === c) {
          if (canvas.width !== bmp.width || canvas.height !== bmp.height) { canvas.width = bmp.width; canvas.height = bmp.height; st.w = bmp.width; st.h = bmp.height; sizeCanvas(); }
          ctx()?.drawImage(bmp, 0, 0);
          nFrames++;
        }
        bmp.close();
      }
    } catch { /* a corrupt frame: wait for the next */ } finally { drawing = false; }
  }

  // sizeCanvas: contained in the view (1:1 device pixels when the picture matches it: crisp), or 1:1 with the
  // other PC's pixels (the view scrolls; screen mode only).
  let cw = $state(0), ch = $state(0), crisp = $state(false);
  function sizeCanvas() {
    if (!view || !canvas || canvas.width < 32) return;
    const src = win ? canvas.width / (sentScale || 1) : mons[mon]?.width || canvas.width;
    const b = canvasBox(canvas.width, canvas.height, view.clientWidth, view.clientHeight, dpr(), fit || immersive, src);
    if (b) { cw = b.w; ch = b.h; crisp = b.crisp; }
  }
  // After the view settles (300 ms): the shared window follows it 1:1 (match), or a desktop stream gets the pixels it needs.
  function scheduleFit() {
    clearTimeout(fitT);
    fitT = window.setTimeout(() => {
      if (fmt !== 'h264' || !ctl || !session) return;
      if (win) {
        if (!match || mode === 'screen' || !view) return;
        const f = fitSize(view.clientWidth, view.clientHeight, dpr()), k = `${f.w}x${f.h}`;
        if (k !== lastFit && f.w > 64 && f.h > 64) { lastFit = k; send({ t: 'fit', ...f }); }
      } else if (vScale() !== sentScale) sendRate();
    }, 300);
  }
  function sendRate() {
    sentScale = vScale();
    send({ t: 'rate', fps: preset.fps, kbps: preset.kbps, auto: preset.auto, scale: sentScale });
  }

  // ---- input: in order, one request at a time; moves coalesce, text merges, the latest ack rides last ----
  function send(...evs: InputEv[]) {
    if (!session) return;
    for (const e of evs) if (control || isCtl(e)) iq.push(e);
    flush();
  }
  async function flush() {
    if (sending || !iq.size || !session) return;
    const s = session, events = iq.take(200);
    sending = true;
    try { await post(`/api/devices/${enc(id)}/screen/input?session=${enc(s)}`, { monitor: mon, events }, { timeout: 8000 }); }
    catch (e) { iq.clear(); if (session === s && events.some((x) => !isCtl(x))) toast((e as Error).message, { error: true }); }
    finally { sending = false; flush(); }
  }
  const pos = (ev: PointerEvent): InputEv => {
    const r = canvas.getBoundingClientRect(), f = (v: number, a: number, b: number) => Math.min(1, Math.max(0, (v - a) / (b || 1)));
    return { t: 'move', x: Math.round(f(ev.clientX, r.left, r.width) * 1e4) / 1e4, y: Math.round(f(ev.clientY, r.top, r.height) * 1e4) / 1e4 };
  };
  function pointer(ev: PointerEvent) {
    if (ev.type === 'pointermove') return send(pos(ev));
    ev.preventDefault();
    if (ev.type === 'pointerdown') { released = false; focusScreen(); }
    const b = BTN[ev.button];
    if (!b) return;
    if (ev.type === 'pointerdown') canvas.setPointerCapture?.(ev.pointerId);
    send(pos(ev), { t: ev.type === 'pointerdown' ? 'down' : 'up', b });
  }
  function onWheel(ev: WheelEvent) {
    ev.preventDefault();
    const px = ev.deltaMode === 1 ? 33 : ev.deltaMode === 2 ? 400 : 1;
    wheel += ev.deltaY * px; wheelX += ev.deltaX * px;
    const dy = Math.trunc(wheel / 100), dx = Math.trunc(wheelX / 100);
    wheel -= dy * 100; wheelX -= dx * 100;
    if (dy || dx) send({ t: 'scroll', dy: -dy, dx }); // Windows signs: dy > 0 = wheel up
  }
  function onKey(ev: KeyboardEvent) {
    ev.stopPropagation(); // Esc, Tab and shortcuts belong to the remote PC while the screen has focus
    const sc = shortcutFor(ev);
    if (sc) { ev.preventDefault(); return act(sc); }
    if (!control) return;
    const pasteKey = host.mac ? ev.metaKey && !ev.ctrlKey : ev.ctrlKey && !ev.metaKey; // ⌘V on a Mac, Ctrl+V on Windows
    if ((pasteKey && !ev.altKey && ev.code === 'KeyV') || (ev.shiftKey && ev.key === 'Insert')) return; // paste event follows
    const e = keyEvent(ev);
    if (!e) return;
    ev.preventDefault();
    send(e);
    if (pasteKey && !ev.altKey && (ev.code === 'KeyC' || ev.code === 'KeyX')) setTimeout(() => clipRun(() => clipPull(false)), 500); // copied there: bring it here
  }
  function onPaste(ev: ClipboardEvent) {
    ev.preventDefault();
    ev.stopPropagation();
    if (!control) return;
    const s = ev.clipboardData?.getData('text/plain') || '';
    if (!s || ev.clipboardData?.types.includes('Files')) return void pasteThere(); // files or an image: copied over first
    if (new TextEncoder().encode(s).length > 1 << 20) return toast('That clipboard is over 1 MB — too big to paste there', { error: true });
    send({ t: 'paste', s });
  }
  function onText() {
    const s = kb.value;
    kb.value = '';
    if (s && control) send({ t: 'text', s });
  }
  // keys outside the screen (toolbar, overlays): only the shortcuts, plus Esc for overlays
  function onWinKey(ev: KeyboardEvent) {
    if (ev.defaultPrevented) return;
    const sc = shortcutFor(ev);
    if (sc) { ev.preventDefault(); return act(sc); }
    if (ev.key === 'Escape' && help) { ev.preventDefault(); help = false; focusScreen(); }
  }

  // ---- shortcuts: Ctrl+Alt+<key> from keydown, or from the native hook while the keyboard is captured ----
  function act(s: Shortcut | null) {
    if (!s) return;
    switch (s.act) {
      case 'full': return toggleFull();
      case 'bar': released = true; showBar(); tick().then(() => barEl?.querySelector<HTMLElement>('button')?.focus()); return;
      case 'windows': return picker ? closePicker() : openPicker();
      case 'desktop': return pickMonitor(mon);
      case 'monitor': if ((s.n ?? 99) < mons.length) pickMonitor(s.n!); return;
      case 'pointer': return togglePtr(true);
      case 'quality': return setQuality(nextPreset(quality), true);
      case 'stats': stats = !stats; return;
      case 'control': return setControl(!control);
      case 'keys': return toggleKeys();
      case 'taskbar': return toggleTaskbar();
      case 'match': return toggleMatch();
      case 'orbit': return void toOrbit();
      case 'bye': return void backPage();
      case 'help': help = !help; if (help) tick().then(() => helpBtn?.focus()); else focusScreen(); return;
    }
  }
  const onNativeKey = (k: unknown) => act(shortcutAction(String(k)));

  // ---- targets: one window (H.264 only) or a whole monitor ----
  let wins = $state<RWin[]>([]), pickQ = $state(''), sel = $state(0), pickNote = $state(''), loadingWins = $state(false), pickIn = $state<HTMLInputElement>(), pickList = $state<HTMLElement>();
  type PickItem = { key: string; label: string; sub: string; icon: string; on: boolean; win?: RWin; mon?: number };
  const pickItems = $derived.by<PickItem[]>(() => {
    const q = pickQ.trim().toLowerCase();
    const ws = filterWins(wins, pickQ).map((w) => ({ key: `w${w.id}`, label: w.app || w.title, sub: w.app ? w.title : '', icon: w.icon, on: win?.id === w.id, win: w }));
    const ms = mons.map((m, i) => ({ key: `m${i}`, label: mons.length > 1 ? `Whole screen ${i + 1}` : 'Whole screen', sub: `${m.width}×${m.height}${m.primary ? ' · main' : ''}`, icon: '', on: !win && mon === i, mon: i }));
    return [...ws, ...ms.filter((m) => !q || m.label.toLowerCase().includes(q))];
  });
  async function openPicker(note = '') {
    pickNote = note; pickQ = ''; sel = 0; picker = true; menu = '';
    wins = [];
    if (!useVideo() || !caps.windows) pickNote ||= `${name} can share whole screens only here.`;
    else if (session) {
      loadingWins = true;
      try { wins = winList(await api(`/api/devices/${enc(id)}/screen/windows?session=${enc(session)}`)); }
      catch (e) { pickNote ||= (e as Error).message; } finally { loadingWins = false; }
    }
    await tick();
    pickIn?.focus();
  }
  function closePicker() { picker = false; focusScreen(); }
  function pickKey(e: KeyboardEvent) {
    e.stopPropagation();
    const sc = shortcutFor(e);
    if (sc) { e.preventDefault(); return act(sc); }
    const n = pickItems.length;
    if ((e.key === 'ArrowDown' || e.key === 'ArrowUp') && n) {
      e.preventDefault();
      sel = (sel + (e.key === 'ArrowDown' ? 1 : n - 1)) % n;
      tick().then(() => pickList?.querySelector(`[data-i="${sel}"]`)?.scrollIntoView({ block: 'nearest' }));
    } else if (e.key === 'Enter') { e.preventDefault(); const it = pickItems[sel]; if (it) pick(it); }
    else if (e.key === 'Escape') { e.preventDefault(); closePicker(); }
  }
  function pick(it: PickItem) {
    if (it.win) pickWindow(it.win); else if (it.mon != null) pickMonitor(it.mon);
  }
  const appTitle = () => `${title || win?.title || win?.app || 'Screen'} — ${name}`;
  // setWin: share this window; outside full screen the Orbit window takes its shape (app mode).
  function setWin(w: RWin) {
    const same = mode === 'app' && win?.id === w.id; // a reconnect: keep the window as the user left it
    win = w; title = w.title; lastFit = '';
    if (mode !== 'full' && !same) { mode = 'app'; bar = false; menu = ''; winMode('app', appBox(w.w, w.h, dpr(), screen.availWidth, screen.availHeight)); }
  }
  // dropWin: back to a whole screen (the Orbit window too); clearWin also forgets the window for next time.
  function dropWin() {
    if (!win) return;
    win = null; title = '';
    if (mode === 'app') { mode = 'screen'; winMode('screen'); }
  }
  function clearWin() {
    dropWin();
    remember({ monitor: mon, area });
  }
  function pickWindow(w: RWin) {
    picker = false; pickNote = '';
    if (!useVideo() || !caps.windows) return;
    setWin(w);
    remember({ app: w.app, title: w.title, monitor: mon, area });
    noteApp(id, w.app);
    if (fmt === 'h264' && ctl) { wantT = `w${w.id}`; wantAt = Date.now(); send({ t: 'target', monitor: mon, window: w.id, area: 'full' }); }
    else restream();
    focusScreen();
  }
  function pickMonitor(i: number) {
    picker = false; pickNote = '';
    if (i < 0 || i >= mons.length) return;
    const same = !win && i === mon;
    if (win) clearWin();
    mon = i;
    remember({ monitor: i, area });
    if (fmt === 'h264' && ctl) { if (!same) { wantT = `m${i}`; wantAt = Date.now(); send({ t: 'target', monitor: i, window: '', area }); } }
    else if (!same) start(); // tiles: a session is per monitor
    focusScreen();
  }

  // ---- back to Orbit during a session: the screen moves to a window of its own (Windows) on the same session (the
  // other PC doesn't ask again), Orbit's window shows Orbit again; in that window the same button brings Orbit's
  // window up. A Mac has no such window yet: the screen closes. ----
  const canPop = $derived(host.win);
  let handing = false; // letting go of the stream for the new window: its end is no error
  async function toOrbit() {
    if (pop) return void post('/api/app/popout', { show: 'orbit' }).catch(() => {});
    if (!canPop) { backPage(); return toast(`Closed ${name}’s screen · on ${host.here} it can’t stay open in a window of its own yet`); }
    if (handing) return;
    handing = true;
    const s = session ? await handOff(session) : '';
    try {
      const r = await post<{ native?: boolean }>('/api/app/popout', { kind: 'screen', device: id, ...(s ? { session: s } : {}) });
      if (r.native === false) { resumeHere(s); return toast(`A separate screen window isn’t available on ${host.here}`, { error: true }); }
      backPage(); // the new window streams on the session (an older Orbit there asks its user again)
    } catch (e) { resumeHere(s); toast((e as Error).message, { error: true }); }
  }
  // handOff: the other PC keeps the session while this window lets go of its stream; '' when it can't (an older Orbit
  // there: the stream goes on, and the new window asks for a session of its own).
  async function handOff(s: string): Promise<string> {
    try { await post(`/api/devices/${enc(id)}/screen/release?session=${enc(s)}`, {}, { timeout: 10000 }); return s; }
    catch { return ''; }
  }
  // resumeHere: no new window after all: stream again here, on the kept session
  function resumeHere(s: string) {
    handing = false;
    if (s && session === s) restream();
  }

  // ---- modes ----
  async function winMode(m: Mode, box?: { w: number; h: number }) {
    if (pop) { // a pop-out window has no native modes: the DOM goes full screen in it
      if (m === 'full') { if (!document.fullscreenElement) { domFull = true; await document.documentElement.requestFullscreen?.().catch(() => { domFull = false; }); } }
      else if (document.fullscreenElement) { domFull = false; document.exitFullscreen().catch(() => {}); }
      return;
    }
    // a Mac has no native full screen here: ask the DOM while the key press / click still counts as a gesture
    if (m === 'full' && host.mac && !document.fullscreenElement) { domFull = true; document.documentElement.requestFullscreen?.().catch(() => { domFull = false; }); }
    const r = await post<{ native?: boolean }>('/api/app/window', m === 'app' ? { mode: 'app', title: appTitle(), ...(box || {}) } : { mode: m }).catch(() => null);
    if (m === 'full') { if ((!r || r.native === false) && !document.fullscreenElement && !domFull) { domFull = true; await document.documentElement.requestFullscreen?.().catch(() => { domFull = false; }); } }
    else if (document.fullscreenElement) { domFull = false; document.exitFullscreen().catch(() => {}); }
  }
  function toggleFull() {
    if (mode === 'full') {
      mode = win ? 'app' : 'screen';
      winMode(mode, win ? appBox(vcfg?.w || win.w, vcfg?.h || win.h, dpr(), screen.availWidth, screen.availHeight) : undefined);
      showBar(1500);
    } else { mode = 'full'; menu = ''; bar = false; winMode('full'); }
    lastFit = '';
    focusScreen();
  }

  // ---- toggles ----
  function togglePtr(loud = false) {
    if (control) { ptrCtl = !ptrCtl; setPref('scrPtr', ptrCtl); } else { ptrView = !ptrView; setPref('scrPtrView', ptrView); }
    if (loud) toast(showPtr ? `Showing ${name}’s pointer` : `${name}’s pointer hidden`);
    if (fmt === 'tiles' && control && session) start(); // tiles draw it into the picture (cursor=1)
  }
  function setQuality(k: string, loud = false) {
    quality = presetOf(k); setPref('scrQ', quality);
    if (loud) toast(`Quality: ${preset.label}`);
    if (fmt === 'h264' && ctl) sendRate(); else if (session || ctl) start();
  }
  function setControl(on: boolean) {
    control = on; setPref('scrControl', on);
    toast(on ? `Controlling ${name}` : `Viewing ${name} only`);
    start();
  }
  function setGrab(g: Grab) {
    if (mode === 'app') { grabApp = g; setPref('scrGrabApp', g); } else { grabFull = g; setPref('scrGrab', g); }
    const where = mode === 'screen' ? ' in full screen' : '';
    toast(g === 'all' ? `Every key, Win and Alt+Tab too, goes to ${name}${where}` : g === 'win' ? `The Windows key goes to ${name}${where}; other keys work as usual`
      : `Windows keys stay on ${host.here}`);
  }
  function toggleKeys() { // Ctrl+Alt+K: off → Windows key → all keys
    setGrab(grabMode === 'off' ? 'win' : grabMode === 'win' ? 'all' : 'off');
  }
  function toggleTaskbar() {
    if (fmt !== 'h264' || win) return toast(`Hiding the taskbar works while sharing ${name}’s whole desktop`);
    area = area === 'work' ? 'full' : 'work';
    setPref('scrTaskbar', area === 'work');
    remember({ monitor: mon, area });
    send({ t: 'target', monitor: mon, window: '', area });
  }
  function toggleMatch() {
    match = !match; setPref('scrMatch', match);
    toast(match ? 'The shared window follows this window’s size' : 'The shared window keeps its size');
    lastFit = ''; scheduleFit();
  }

  // ---- keyboard capture (native hook): full screen (and app mode when chosen), control, in front, not released ----
  const grabWant = $derived(!pop && control && live && focused && !released && !picker && !help && !menu && immersive && grabOn ? `${grabMode}|${session}` : '');
  let grabbed = '';
  $effect(() => {
    const s = grabWant;
    if (s === grabbed) return;
    grabbed = s;
    const [keys, sess] = s.split('|');
    post('/api/app/keys', s ? { grab: true, keys, device: id, session: sess } : { grab: false }).catch(() => {});
  });

  // ---- toolbar: auto-hides; in app / full mode it is gone until the pointer rests at the top edge or Ctrl+Alt+Home ----
  function showBar(ms = 0) {
    clearTimeout(barT);
    bar = true;
    if (ms && (!pin || immersive)) barT = window.setTimeout(() => { if (!menu && !barEl?.contains(document.activeElement)) bar = false; }, ms);
  }
  function onViewMove(e: PointerEvent) {
    if (!immersive) { if (e.clientY < 60) showBar(1500); return; }
    if (e.clientY <= 4) { if (!edgeT && !bar) edgeT = window.setTimeout(() => { edgeT = 0; showBar(2500); }, 250); }
    else if (edgeT) { clearTimeout(edgeT); edgeT = 0; }
  }
  const tick1 = (on: boolean) => (on ? '✓ ' : '');
  const qItems = $derived<Item[]>(PRESET_ORDER.map((k) => ({ label: `${tick1(quality === k)}${PRESETS[k].label}`, icon: 'gauge', run: () => setQuality(k) })));
  const keysItems = $derived<Item[]>(SCR_KEYS.map(([k, l]) => ({ label: `${l} · ${k}`, icon: 'keyboard', run: () => send({ t: 'key', k }) })));
  // Pin to the board: this PC's screen, or the shared app (opening the shortcut shares that app's window again)
  const pinApp = $derived(win ? win.app || memory().app || '' : '');
  const pinId = $derived(pinApp ? appShortcut(id, pinApp) : screenShortcut(id));
  const pinName = $derived(pinApp ? `${pinApp} on ${name}` : `Screen · ${name}`);
  const moreItems = $derived<Item[]>([
    { label: isPinned(pinId) ? `Remove “${pinName}” from the board` : `Pin “${pinName}” to the board`, icon: isPinned(pinId) ? 'pin_off' : 'pin', run: () => togglePin(pinId, pinName) },
    ...(fmt === 'h264' && !win ? [{ label: `${tick1(area === 'work')}Hide ${name}’s taskbar`, icon: 'monitor', sep: true, run: toggleTaskbar }] : []),
    ...(win ? [{ label: `${tick1(match)}Match window to my screen`, icon: 'expand', run: toggleMatch }] : []),
    ...(control && host.win && !pop ? ([['off', `Keys stay on ${host.here}`], ['win', `Windows key to ${name}`], ['all', `All keys to ${name} (Win, Alt+Tab…)`]] as [Grab, string][])
      .map(([g, l], i) => ({ label: `${tick1(grabMode === g)}${l}${mode === 'screen' && i ? ' · full screen' : ''}`, icon: 'keyboard', sep: i === 0, run: () => setGrab(g) })) : []),
    ...(!immersive ? [
      { label: `${tick1(fit)}Fit to window`, icon: 'expand', sep: true, run: () => { fit = true; setPref('scrFit', true); sizeCanvas(); if (fmt === 'h264') scheduleFit(); else start(); } },
      { label: `${tick1(!fit)}Actual size (1:1)`, icon: 'search', run: () => { fit = false; setPref('scrFit', false); sizeCanvas(); if (fmt === 'h264') scheduleFit(); else start(); } },
    ] : []),
    { label: `${tick1(!control)}View only`, icon: 'show', sep: true, run: () => setControl(false) },
    { label: `${tick1(control)}Control: mouse + keyboard`, icon: 'mouse', run: () => setControl(true) },
    { label: `${tick1(stats)}Stats`, icon: 'gauge', sep: true, run: () => (stats = !stats) },
    { label: 'Keyboard shortcuts', icon: 'help', run: () => act({ act: 'help' }) },
  ]);
  // ---- copy & paste between the PCs (PROTOCOL 20.7): files, folders and images ----
  // Entering the viewer puts what you copied here on the other PC's clipboard (up to 256 MB); leaving it, or Ctrl+C /
  // Ctrl+X in it, brings what you copied there onto this PC's clipboard. Ctrl+V in the viewer pastes this PC's copy there.
  let clipQ: Promise<unknown> = Promise.resolve();
  const clipRun = <T,>(f: () => Promise<T>): Promise<T> => { const p = clipQ.then(f, f); clipQ = p.catch(() => {}); return p; };
  const clipUrl = (op: string, q: string) => `/api/devices/${enc(id)}/screen/clip/${op}?session=${enc(session)}${q}`;
  const mb = (n: number) => (n >= 1 << 30 ? `${(n / (1 << 30)).toFixed(1)} GB` : `${Math.max(1, Math.round(n / (1 << 20)))} MB`);
  const what = (r: { kind: string; n?: number; names?: string[] }) =>
    r.kind === 'image' ? 'An image' : r.names?.length === 1 && (r.n ?? 1) === 1 ? r.names[0] : `${r.n} file${r.n === 1 ? '' : 's'}`;
  async function clipPush(paste: boolean, auto: boolean): Promise<string> {
    if (!session || !control) return 'none';
    try {
      const r = await post(clipUrl('push', `${paste ? '' : '&paste=0'}${auto ? '&auto=1' : ''}`), {}, { timeout: 60 * 60000 });
      if (r.kind === 'files' || r.kind === 'image') toast(paste ? `${what(r)} pasted on ${name}` : `${what(r)} ready to paste on ${name}`);
      else if (r.kind === 'big' && !auto) toast(`${mb(r.total)} is too much to copy over (2 GB at most)`, { error: true });
      return r.kind;
    } catch (e) { if (!auto) toast((e as Error).message, { error: true }); return 'error'; }
  }
  async function clipPull(auto: boolean) {
    if (!session || !control) return;
    try {
      const r = await post(clipUrl('pull', auto ? '&auto=1' : ''), {}, { timeout: 60 * 60000 });
      if (r.kind === 'files' || r.kind === 'image') toast(`${what(r)} copied from ${name} — paste anywhere on ${host.here}`);
      else if (r.kind === 'big') toast(`${name} has ${mb(r.total)} copied — ${auto ? 'press Ctrl+C there in the viewer' : 'over 2 GB, too much'} to bring it here`, { error: !auto });
    } catch (e) { if (!auto) toast((e as Error).message, { error: true }); }
  }
  // Ctrl+V in the viewer: this PC's files or image are copied over and pasted; otherwise the other PC pastes its own
  async function pasteThere() {
    const k = await clipRun(() => clipPush(true, false));
    if (k !== 'files' && k !== 'image' && k !== 'big') send({ t: 'key', k: host.mac ? 'cmd+v' : 'ctrl+v' });
  }
  $effect(() => { // the viewer opened: note what the other PC has, put what was copied here there
    if (!live || !control || !session) return;
    clipRun(() => post(clipUrl('pull', '&mark=1'), {}).catch(() => {}));
    clipRun(() => clipPush(false, true));
  });

  async function pasteClip() {
    try { const s = await navigator.clipboard.readText(); if (s) send({ t: 'paste', s }); else void pasteThere(); }
    catch { toast(`Click the screen and press ${host.mac ? '⌘V' : 'Ctrl+V'} to paste ${host.here}’s clipboard there`); }
    focusScreen();
  }
  const capMods = $derived(host.mac ? ['⌃', '⌥'] : ['Ctrl', 'Alt']);

  // ---- drop files onto the screen: send them to that PC ----
  const hasFiles = (e: DragEvent) => !!e.dataTransfer && [...e.dataTransfer.types].includes('Files');
  function onDrop(e: DragEvent) {
    if (!hasFiles(e)) return;
    e.preventDefault();
    dropping = false;
    if (d && e.dataTransfer?.files.length) sendDropTo(d, e.dataTransfer);
  }

  // the window title follows the shared window
  const t0 = document.title;
  $effect(() => { document.title = win ? appTitle() : t0; });

  onMount(() => {
    if (!pop) post('/api/app/window', { mode: 'screen' }).catch(() => {});
    (window as any).orbitScreenKey = onNativeKey;
    focused = document.hasFocus();
    info();
    showBar(3000);
    const ro = new ResizeObserver(() => { sizeCanvas(); scheduleFit(); });
    ro.observe(view);
    const fs = () => {
      if (!document.fullscreenElement && mode === 'full' && domFull) { domFull = false; toggleFull(); } // Esc left the DOM full screen
      sizeCanvas();
    };
    const vis = () => { if (document.visibilityState !== 'visible' && (ctl || ask)) { stopStream(); say('Paused while the window was hidden.', { retry: 'Resume' }); } };
    const foc = () => { focused = document.hasFocus(); };
    const clipIn = () => { if (live) clipRun(() => clipPush(false, true)); }; // PROTOCOL 20.7
    const clipOut = () => { if (live) clipRun(() => clipPull(true)); };
    document.addEventListener('fullscreenchange', fs);
    document.addEventListener('visibilitychange', vis);
    addEventListener('focus', foc);
    addEventListener('blur', foc);
    addEventListener('focus', clipIn);
    addEventListener('blur', clipOut);
    return () => {
      stopStream();
      ro.disconnect();
      clearTimeout(fitT); clearTimeout(barT); clearTimeout(edgeT);
      document.removeEventListener('fullscreenchange', fs);
      document.removeEventListener('visibilitychange', vis);
      removeEventListener('focus', foc);
      removeEventListener('blur', foc);
      removeEventListener('focus', clipIn);
      removeEventListener('blur', clipOut);
      if ((window as any).orbitScreenKey === onNativeKey) delete (window as any).orbitScreenKey;
      if (grabbed) post('/api/app/keys', { grab: false }).catch(() => {});
      document.title = t0;
      if (document.fullscreenElement) document.exitFullscreen().catch(() => {});
      if (!pop) post('/api/app/window', { mode: 'normal' }).catch(() => {}); // a pop-out window closes instead (App)
    };
  });

  const ptrImg = $derived(cursorPng(cur));
  const localCursor = $derived(control && showPtr ? 'none' : control && fmt === 'h264' ? cursorCss(cur) : 'default');
</script>

<svelte:window onkeydown={onWinKey} />

<div class="scr" role="dialog" aria-modal="true" aria-label={`Screen of ${name}`} tabindex="-1"
  ondragenter={(e) => { if (hasFiles(e)) dropping = true; }} ondragover={(e) => { if (hasFiles(e)) e.preventDefault(); }} ondrop={onDrop}>
  <div class="view" role="presentation" class:pan={!fit && !immersive} bind:this={view} onpointermove={onViewMove}>
    <div class="stage" style:width={cw ? `${cw}px` : null} style:height={ch ? `${ch}px` : null}>
      <canvas bind:this={canvas} width="16" height="9" class:crisp style:cursor={localCursor}
        onpointerdown={pointer} onpointermove={pointer} onpointerup={pointer} oncontextmenu={(e) => e.preventDefault()} onwheel={onWheel}
        aria-label={`Screen of ${name}: click to control, then type`}></canvas>
      {#if showPtr && fmt === 'h264' && cur?.on}
        <div class="rp" style:left={`${cur.x * 100}%`} style:top={`${cur.y * 100}%`} aria-hidden="true">
          {#if ptrImg}<img src={ptrImg} alt="" style:translate={`${-(cur.hx || 0)}px ${-(cur.hy || 0)}px`} />
          {:else if cur.shape === 'text'}<svg width="10" height="20" viewBox="0 0 10 20"><path d="M1 1h8M5 1v18M1 19h8" stroke="#000" stroke-width="3" /><path d="M1 1h8M5 1v18M1 19h8" stroke="#fff" stroke-width="1.4" /></svg>
          {:else}<svg width="16" height="22" viewBox="0 0 16 22"><path d="M1 1v17l4.5-4.2 3 6.7 2.6-1.2-3-6.6H14z" fill="#000" stroke="#fff" stroke-width="1.2" stroke-linejoin="round" /></svg>{/if}
        </div>
      {/if}
    </div>
    <textarea class="kb" bind:this={kb} onkeydown={onKey} onpaste={onPaste} oninput={(e) => { if (!(e as unknown as InputEvent).isComposing) onText(); }}
      oncompositionend={onText} aria-label={`Keyboard for ${name}`} autocomplete="off" autocapitalize="off" spellcheck="false"></textarea>
    {#if status}
      <div class="st" class:err role="status">
        {#if waiting}<span class="spin"></span>{/if}<span>{status}</span>
        {#if retry}<button type="button" class="btn sm press" onclick={() => (retry === 'Try again' ? info() : start())}>{retry}</button>{/if}
        {#if waiting && ask}<button type="button" class="btn sm press" onclick={() => { stopStream(); say('Cancelled.', { retry: 'Ask again' }); }}>Cancel</button>{/if}
      </div>
    {/if}
    {#if stats}
      <div class="stats mono" aria-hidden="true">
        <span>{fmt === 'h264' ? 'H.264' : fmt === 'tiles' ? 'Tiles (JPEG)' : fmt === 'mjpeg' ? 'MJPEG' : '—'} · {st.w}×{st.h}{fmt === 'h264' && st.codec ? ` · ${st.codec}` : ''}{crisp ? ' · 1:1' : ''}</span>
        <span>{st.fps} fps shown · {st.kbps} kbps in{fmt === 'h264' ? ` · lat ${st.lat} ms` : ''}</span>
        {#if fmt === 'h264'}<span>{st.enc || 'encoder ?'} ({st.hw ? 'hw' : 'sw'}) · sent {st.efps} fps {st.ekbps} kbps{st.q ? ` · ${st.q}` : ''}</span>
        <span>dropped {st.drop} · decode {swDecode ? 'sw' : 'hw pref'} · {preset.label}</span>{/if}
      </div>
    {/if}
  </div>

  <div class="bar" class:open={bar || (pin && !immersive)} class:gone={immersive} role="toolbar" aria-label="Screen controls" tabindex="-1" bind:this={barEl}
    onpointerenter={() => showBar()} onpointerleave={() => showBar(immersive ? 400 : 700)} onfocusin={() => showBar()} onfocusout={() => showBar(1500)}>
    {#if !immersive}<button type="button" class="ib sm" class:on={pin} aria-pressed={pin} onclick={() => { pin = !pin; setPref('scrPin', pin); }} aria-label={pin ? 'Unpin the toolbar' : 'Pin the toolbar'}><Icon name={pin ? 'pin' : 'pin_off'} size={15} /></button>{/if}
    <span class="nm" title={barTitle}>{barTitle}</span>
    {#if canWindows}<button type="button" class="ib sm" class:on={!!win} onclick={() => openPicker()} aria-label="Share a window or app" title="Windows · Ctrl+Alt+W"><Icon name="app_window" size={15} /></button>{/if}
    {#if mons.length > 1}
      {#each mons as mm, i (i)}
        <button type="button" class="ib sm mon" class:on={!win && i === mon} aria-pressed={!win && i === mon} onclick={() => pickMonitor(i)} title={`Monitor ${i + 1}${mm.primary ? ' (main)' : ''} · ${mm.width}×${mm.height}`}>{i + 1}</button>
      {/each}
    {/if}
    <button type="button" class="ib sm" bind:this={qBtn} onclick={() => (menu = menu === 'q' ? '' : 'q')} aria-label={`Quality: ${preset.label}`} title={`Quality: ${preset.label}`} aria-haspopup="menu"><Icon name="gauge" size={15} /></button>
    <button type="button" class="ib sm" class:on={showPtr} aria-pressed={showPtr} onclick={() => togglePtr()} aria-label={`Show ${name}’s pointer`} title="Pointer · Ctrl+Alt+P"><Icon name="pointer" size={15} /></button>
    {#if control}
      <button type="button" class="ib sm" bind:this={keysBtn} onclick={() => (menu = menu === 'keys' ? '' : 'keys')} aria-label="Keys: Win, Alt+Tab and more" aria-haspopup="menu"><Icon name="keyboard" size={15} /></button>
      <button type="button" class="ib sm" disabled={!session} onclick={pasteClip} aria-label={`Paste ${host.here}’s clipboard there`}><Icon name="clipboard" size={15} /></button>
    {/if}
    {#if camFor && pcCamShown(cam)}
      <button type="button" class="ib sm" class:on={cam.phase === 'on'} disabled={pcCamBusy(cam)} aria-busy={pcCamBusy(cam)} aria-pressed={cam.phase === 'on'} onclick={() => setPcCam(id, name, cam.phase !== 'on')}
        aria-label={pcCamLabel(name, host.here)} title={cam.phase === 'on' ? pcCamPick(name) : pcCamLabel(name, host.here)}>{#if pcCamBusy(cam)}<span class="spin"></span>{:else}<Icon name="webcam" size={15} />{/if}</button>
    {/if}
    <button type="button" class="ib sm" onclick={toOrbit} aria-label={pop ? 'Show Orbithread' : canPop ? 'Back to Orbithread: open this screen in a new window' : 'Back to Orbithread: close this screen'}
      title={pop ? 'Show Orbithread · Ctrl+Alt+O' : canPop ? 'Open in a new window, back to Orbithread · Ctrl+Alt+O' : 'Close the screen, back to Orbithread · ⌃⌥O'}><Icon name="orbit" size={15} /></button>
    <button type="button" class="ib sm" onclick={toggleFull} aria-label={mode === 'full' ? 'Exit full screen' : 'Full screen'} title="Full screen · Ctrl+Alt+Enter"><Icon name={mode === 'full' ? 'shrink' : 'expand'} size={15} /></button>
    <button type="button" class="ib sm" bind:this={moreBtn} onclick={() => (menu = menu === 'more' ? '' : 'more')} aria-label="More options" aria-haspopup="menu"><Icon name="ellipsis" size={15} /></button>
    <button type="button" class="ib sm bye" onclick={() => backPage()} aria-label="Disconnect" title="Disconnect · Ctrl+Alt+X"><Icon name="close" size={15} /></button>
  </div>
  <!-- full screen / app mode hide the toolbar: this tab stays to bring it back (and Orbit with it) -->
  {#if immersive && !bar}<button type="button" class="tab" onclick={() => showBar(2500)} aria-label="Show the screen controls" title="Screen controls · Ctrl+Alt+Home"></button>{/if}
  {#if menu === 'q' && qBtn}<Menu anchor={qBtn} items={qItems} onclose={() => (menu = '')} />{/if}
  {#if menu === 'keys' && keysBtn}<Menu anchor={keysBtn} items={keysItems} onclose={() => (menu = '')} />{/if}
  {#if menu === 'more' && moreBtn}<Menu anchor={moreBtn} items={moreItems} onclose={() => (menu = '')} />{/if}

  {#if picker}
    <div class="ovl" role="presentation" onpointerdown={(e) => { if (e.target === e.currentTarget) closePicker(); }}>
      <div class="pbox" role="dialog" aria-modal="true" aria-label="Share a window or a screen">
        {#if pickNote}<p class="pnote">{pickNote}</p>{/if}
        <input class="input" bind:this={pickIn} bind:value={pickQ} oninput={() => (sel = 0)} onkeydown={pickKey} placeholder={`Search ${name}’s windows`}
          role="combobox" aria-expanded="true" aria-controls="scr-pick" aria-activedescendant={pickItems[sel] ? `scr-pick-${sel}` : undefined} aria-label={`Search ${name}’s windows`} autocomplete="off" spellcheck="false" />
        <div class="plist" id="scr-pick" role="listbox" aria-label="Windows and screens" bind:this={pickList}>
          {#each pickItems as it, i (it.key)}
            <button type="button" role="option" id={`scr-pick-${i}`} data-i={i} tabindex="-1" aria-selected={i === sel} class:sel={i === sel} class:cur={it.on}
              onpointermove={() => (sel = i)} onclick={() => pick(it)}>
              {#if it.icon}<img src={it.icon} alt="" width="20" height="20" />{:else}<Icon name={it.win ? 'app_window' : 'monitor'} size={18} />{/if}
              <span class="pa">{it.label}</span>{#if it.sub}<span class="pt">{it.sub}</span>{/if}
              {#if it.on}<Icon name="check" size={14} />{/if}
            </button>
          {/each}
          {#if loadingWins}<p class="pempty">Loading windows…</p>{:else if !pickItems.length}<p class="pempty">Nothing matches “{pickQ}”</p>{/if}
        </div>
        <p class="phint muted">↑↓ to choose · Enter to share · Esc to close</p>
      </div>
    </div>
  {/if}

  {#if help}
    <div class="ovl" role="presentation" onpointerdown={(e) => { if (e.target === e.currentTarget) { help = false; focusScreen(); } }}>
      <div class="pbox" role="dialog" aria-modal="true" aria-label="Keyboard shortcuts">
        <h2>Keyboard shortcuts</h2>
        <table>
          <tbody>
            {#each SHORTCUT_KEYS as k (k)}
              <tr><td>{#each capMods as m (m)}<kbd>{m}</kbd>{/each}<kbd>{shortcutCap(k)}</kbd></td><td>{shortcutLabel(k, name)}</td></tr>
            {/each}
          </tbody>
        </table>
        <p class="phint muted">They work while {name}’s keys are captured too. Drop files on the screen to send them to {name}.</p>
        <button type="button" class="btn sm press" bind:this={helpBtn} onclick={() => { help = false; focusScreen(); }}>Close</button>
      </div>
    </div>
  {/if}

  {#if dropping}
    <div class="drop" role="presentation" ondragleave={(e) => { if (e.target === e.currentTarget) dropping = false; }} ondragover={(e) => e.preventDefault()} ondrop={onDrop}>
      <span>Drop to send to {name}</span>
    </div>
  {/if}
</div>

<style>
  .scr { position: fixed; inset: 0; z-index: 45; background: #000; }
  .view { position: absolute; inset: 0; display: grid; place-items: center; overflow: hidden; }
  .view.pan { overflow: auto; place-items: start; scrollbar-width: none; } /* pans without a scrollbar over the picture */
  .view.pan::-webkit-scrollbar { display: none; }
  .stage { position: relative; }
  canvas { display: block; width: 100%; height: 100%; touch-action: none; image-rendering: auto; }
  canvas.crisp { image-rendering: pixelated; }
  .rp { position: absolute; pointer-events: none; width: 0; height: 0; }
  .rp img, .rp svg { position: absolute; left: 0; top: 0; max-width: none; }
  .rp svg { filter: drop-shadow(0 1px 1px #0008); }
  .kb { position: absolute; left: -9999px; width: 1px; height: 1px; opacity: 0; }
  .st { position: absolute; display: flex; align-items: center; gap: 10px; padding: 10px 14px; border-radius: 14px; background: var(--raised); color: var(--text); font-size: 13px; }
  .st.err { color: var(--bad); }
  .stats {
    position: absolute; top: 8px; left: 8px; display: flex; flex-direction: column; gap: 1px; padding: 6px 9px; border-radius: 9px; pointer-events: none;
    background: #000b; color: #e6e6e6; font-size: 11px; line-height: 1.4; white-space: nowrap;
  }
  .bar {
    position: absolute; top: 8px; left: 50%; display: flex; align-items: center; gap: 2px; padding: 4px 6px; border-radius: 14px; z-index: 2;
    background: var(--glass); backdrop-filter: blur(16px); border: 1px solid var(--line); transform: translate(-50%, calc(-100% + 6px));
    transition: transform var(--dur-smooth) var(--ease-smooth);
  }
  .bar.gone { transform: translate(-50%, calc(-100% - 12px)); }
  .tab {
    position: absolute; top: 0; left: 50%; z-index: 2; width: 56px; height: 10px; transform: translateX(-50%); border-radius: 0 0 8px 8px;
    background: var(--glass); border: 1px solid var(--line); border-top: 0; opacity: 0.55; transition: opacity var(--dur-snappy) ease, height var(--dur-snappy) ease;
  }
  .tab:hover, .tab:focus-visible { opacity: 1; height: 14px; }
  .bar.open { transform: translate(-50%, 0); }
  .nm { padding: 0 8px; font-size: 12px; font-weight: 500; max-width: 260px; overflow: hidden; white-space: nowrap; text-overflow: ellipsis; }
  .mon { font-size: 12px; font-weight: 600; }
  .bye:hover { color: var(--danger) !important; }
  .ovl { position: absolute; inset: 0; z-index: 3; display: grid; place-items: start center; padding-top: 12vh; background: #0007; }
  .pbox {
    display: flex; flex-direction: column; gap: 8px; width: min(560px, calc(100vw - 32px)); max-height: 70vh; padding: 12px; border-radius: 16px;
    background: var(--raised); border: 1px solid var(--line); box-shadow: 0 24px 60px -16px #000c; color: var(--text);
  }
  .pbox h2 { font-size: 15px; font-weight: 600; padding: 2px 4px; }
  .pnote { font-size: 13px; color: var(--muted); padding: 0 4px; }
  .plist { display: flex; flex-direction: column; gap: 1px; overflow: auto; min-height: 0; }
  .plist button { display: flex; align-items: center; gap: 10px; width: 100%; padding: 7px 10px; border-radius: 9px; font-size: 13px; color: var(--text); }
  .plist button.sel { background: var(--raised-hover); }
  .plist button.cur { color: var(--live); }
  .plist img { width: 20px; height: 20px; flex: none; }
  .pa { flex: none; max-width: 45%; font-weight: 500; overflow: hidden; white-space: nowrap; text-overflow: ellipsis; }
  .pt { flex: 1; min-width: 0; color: var(--muted); overflow: hidden; white-space: nowrap; text-overflow: ellipsis; }
  .pempty, .phint { font-size: 12px; padding: 4px; }
  .pempty { color: var(--muted); }
  table { border-collapse: collapse; font-size: 13px; }
  td { padding: 4px; vertical-align: middle; }
  td:first-child { white-space: nowrap; display: flex; gap: 3px; }
  .pbox .btn { align-self: flex-end; }
  .drop {
    position: absolute; inset: 0; z-index: 4; display: grid; place-items: center; background: color-mix(in srgb, var(--live) 16%, #000a);
    border: 2px dashed var(--live); color: var(--text); font-size: 15px; font-weight: 500;
  }
  .drop span { pointer-events: none; }
</style>
