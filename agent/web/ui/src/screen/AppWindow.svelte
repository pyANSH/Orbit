<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // One phone app in a window of its own (appwin.ts): the app runs on the phone on a display of its own, which the
  // agent streams like the whole phone (PROTOCOL 24, mirrorplay.ts). Lazy chunk (sheet "appwin", arg = appWinArg):
  // the page of a native app window (pop: POST /api/app/popout kind "app"), or a sheet in the Orbit window where the
  // platform has no such window. The picture fills the window under a thin toolbar; the native window keeps the
  // picture's shape (aspect), elsewhere it's letterboxed. Zoom changes the display's density in steps, the shape menu
  // its size (Phone, Tablet, Wide), both remembered per phone + app. Mouse → one finger (right-click or the mouse's
  // back button = Back), wheel = scroll (Ctrl+wheel zooms), keyboard → text, Esc = Back.
  import { onMount, tick } from 'svelte';
  import Icon from '../components/Icon.svelte';
  import Menu, { type Item } from '../components/Menu.svelte';
  import { api, enc, post, type ApiError } from '../lib/api';
  import { nameOf, pkgLabel } from '../lib/devices';
  import { sheetIntent } from '../lib/launcher';
  import { load, pref, save, setPref } from '../lib/prefs';
  import { host } from '../lib/session.svelte';
  import { byId } from '../lib/store.svelte';
  import { closeSheet, openSheet, toast } from '../lib/ui.svelte';
  import {
    APP_BAR, MEM_KEY, SHAPES, SHAPE_ORDER, appMemOf, appNews, appStreamQuery, appTitle, appWinRef, appWinSize, aspectBody, displayBody, refusal, sizeBody,
    withAppMem, zoomKey, zoomLabel, zoomOf, zoomStep, zoomWheel, type Refusal, type Shape,
  } from './appwin';
  import { APP_SHORTCUTS, actEvent, adbStatus, appButton, appShortcut, mirrorInfo, mirrorKey, splitText, statsLines, touchAt, wheelNotches, type AppAct, type MEv, type MInfo } from './mirror';
  import { MirrorDecoder, StreamRefused, inputSender, openStream, readRecords } from './mirrorplay';
  import { onTop, rememberTop, topWanted } from './ontop.svelte';
  import { playPhoneSound } from './phoneaudio';
  import { clearCant, noteCant, openOnScreen, phoneAppLabel } from './phoneapps.svelte';
  import { canvasBox, type VRec } from './stream';

  // pop: this page is a native app window (its fragment named the app); else a sheet in the Orbit window
  let { arg, pop = false }: { arg: string; pop?: boolean } = $props();
  const ref = $derived(appWinRef(arg));
  const dev = $derived(ref?.device || ''), pkg = $derived(ref?.pkg || ''), win = $derived(ref?.win || '');
  const phone = $derived(nameOf(byId(dev)) || 'the phone');
  const app = $derived(phoneAppLabel(dev, pkg) || pkgLabel(pkg || 'app'));
  const base = $derived(`/api/devices/${enc(dev)}/mirror`);
  const q = $derived(`win=${enc(win)}`);

  // ---- what's showing: one state at a time, each with plain words and a way forward ----
  type St = 'starting' | 'setup' | 'refused' | 'noapp' | 'live' | 'ended';
  let st = $state<St>('starting'), msg = $state(''), why = $state(''), warn = $state(''), kind = $state<Refusal>('other');
  let live = $state(false), input = $state(false), stalled = $state(false), info = $state<MInfo>({}), busy = $state(false);
  let stats = $state(pref<boolean>('mirStats', false) === true);
  let st2 = $state({ fps: 0, kbps: 0, w: 0, h: 0, codec: '', decodeMs: 0, dropped: 0 });

  // ---- shape and zoom, remembered per phone + app ----
  const mem = (() => { const r = appWinRef(arg); return r ? appMemOf(load(MEM_KEY, null), r.device, r.pkg) : { shape: 'phone' as Shape, zoom: 100 }; })();
  let shape = $state<Shape>(mem.shape), zoom = $state(mem.zoom);
  const remember = () => save(MEM_KEY, withAppMem(load(MEM_KEY, null), dev, pkg, { shape, zoom }));

  let view = $state<HTMLElement>(), canvas = $state<HTMLCanvasElement>()!, kb = $state<HTMLTextAreaElement>()!;
  let ctl: AbortController | null = null, tickT = 0, rx = 0, nBytes = 0, down = false;
  const wheel = wheelNotches(), zwheel = zoomWheel();
  const dpr = () => devicePixelRatio || 1;
  const focusScreen = () => kb?.focus({ preventScroll: true });
  const dec = new MirrorDecoder({
    canvas: () => canvas, active: () => !!ctl, askKey: () => void post(`${base}/key?${q}`, {}).catch(() => {}), resized: () => sizeCanvas(),
    drew: () => { if (!live) { live = true; if (st === 'starting') st = 'live'; focusScreen(); } },
    failed: (gaveUp) => { if (gaveUp) { stopStream(); end('This window couldn’t play the app’s video.'); } else start(); },
  });
  const io = inputSender(() => `${base}/input?${q}`, () => !!ctl, (x: ApiError) => { if (x.status === 409) why = x.message; else toast(x.message, { error: true }); });
  const send = (...evs: MEv[]) => io.send(...evs);

  function end(m: string) { st = 'ended'; msg = m; live = false; }
  function stopStream() {
    stopSound();
    ctl?.abort(); ctl = null; live = false; down = false;
    clearInterval(tickT); io.clear(); dec.reset();
    stalled = false; info = {}; st2.dropped = 0;
  }

  // ---- the stream (contract A.1): a new display on the phone with the app on it ----
  async function start() {
    stopStream();
    st = 'starting'; msg = ''; why = ''; warn = ''; input = false;
    if (!ref) return end('This window doesn’t say which app to show. Close it and open the app again.');
    if (typeof VideoDecoder === 'undefined') return end('This window can’t play video, so the app can’t show here.');
    const c = new AbortController();
    ctl = c;
    await tick();
    try {
      let reader: ReadableStreamDefaultReader<Uint8Array>;
      try { reader = await openStream(`${base}/stream?${appStreamQuery(win, pkg, shape, zoom)}`, c.signal); }
      catch (e) {
        if (ctl !== c) return;
        if (e instanceof StreamRefused) { ctl = null; return refused(e); }
        throw e;
      }
      rx = Date.now();
      clearInterval(tickT);
      tickT = window.setInterval(() => {
        if (ctl !== c) return;
        if (Date.now() - rx > 8000) { stopStream(); end(`${phone} stopped sending ${app}. The link may have dropped.`); return; } // keep-alives every 2 s
        const s = dec.takeStats();
        st2.fps = s.fps; st2.kbps = Math.round((nBytes * 8) / 1000); nBytes = 0;
        st2.decodeMs = s.decodeMs; st2.dropped = dec.dropped;
      }, 1000);
      await readRecords(reader, (r) => onRec(r, c), (n) => { rx = Date.now(); nBytes += n; });
      if (!c.signal.aborted && ctl === c) { ctl = null; stopStream(); end(`${app} closed.`); }
    } catch (e) {
      if (!c.signal.aborted && ctl === c) { ctl = null; stopStream(); end((e as Error).name === 'TypeError' ? 'Can’t reach Orbithread' : (e as Error).message); }
    } finally { if (ctl === c || !ctl) clearInterval(tickT); }
  }
  // refused: the agent said no before the stream started (A.1).
  async function refused(e: StreamRefused) {
    kind = refusal(e.status, e.said);
    msg = e.message;
    if (kind === 'phone') { // this phone can't: the app opens on its own screen instead (the Orbit window's viewer)
      noteCant(dev, e.said);
      st = 'refused';
      openOnScreen(dev, pkg);
      if (!pop) toast(`${phone} can’t open apps in their own window (${e.said}). ${app} opens on its screen instead.`);
      return;
    }
    if (kind === 'setup') { // adb missing or the phone not connected: is Phone screen set up at all?
      try { const a = adbStatus(await api(`/api/devices/${enc(dev)}/adb`, { timeout: 30000 })); if (!a.adb || !a.connected) { st = 'setup'; return; } }
      catch { /* say what the stream said */ }
    }
    st = 'refused';
  }
  function onRec(r: VRec, c: AbortController) {
    if (ctl !== c) return;
    if (r.type === 1) { Object.assign(st2, { w: r.config.w, h: r.config.h, codec: r.config.codec }); dec.config(r.config); }
    else if (r.type === 2) dec.frame(r.key, r.ms, r.data);
    else if (r.type === 4) onInfo(r.info);
  }
  function onInfo(raw: unknown) {
    const i = mirrorInfo(raw), n = appNews(i, pkg);
    if (i.fps != null) info = i; // the once-a-second report
    if (i.stall != null) stalled = i.stall;
    if (i.input != null) { input = i.input; if (i.input) why = ''; }
    if (i.why) why = i.why;
    if (n?.k === 'launched') { clearCant(dev); if (st === 'noapp') st = live ? 'live' : 'starting'; }
    else if (n?.k === 'noapp') { st = 'noapp'; msg = n.why; }
    else if (n?.k === 'fatal') { stopStream(); end(n.why); }
    else if (i.error) { warn = i.error; setTimeout(() => { if (warn === i.error) warn = ''; }, 6000); }
  }
  // tryLaunch: the app again on this window's display (POST …/mirror/launch?win=).
  async function tryLaunch() {
    busy = true;
    try { await post(`${base}/launch?${q}`, { pkg }, { timeout: 35000 }); st = live ? 'live' : 'starting'; msg = ''; focusScreen(); }
    catch (e) { msg = (e as Error).message; } finally { busy = false; }
  }

  // ---- the window: the picture fills it under the toolbar; a native window keeps the picture's shape (B) ----
  let cw = $state(0), ch = $state(0);
  function sizeCanvas() {
    if (!view || !canvas || canvas.width < 16) return;
    const b = canvasBox(canvas.width, canvas.height, view.clientWidth, view.clientHeight, dpr(), true);
    if (b) { cw = b.w; ch = b.h; }
  }
  // popPost: a request to this native window (contract B); false when there's none (in the Orbit window, or no native
  // windows here).
  async function popPost(body: Record<string, unknown>): Promise<boolean> {
    if (!pop) return false;
    const r = await post<{ native?: boolean }>('/api/app/popout', body).catch(() => null);
    return r?.native !== false && !!r;
  }

  // ---- zoom: the display's density in steps; a wheel spin sends one request ----
  let zoomT = 0, shownZoom = $state(false), shownT = 0;
  function setZoom(z: number) {
    const v = zoomOf(z);
    shownZoom = true; clearTimeout(shownT); shownT = window.setTimeout(() => (shownZoom = false), 1200);
    if (v === zoom) return;
    zoom = v; remember();
    clearTimeout(zoomT); zoomT = window.setTimeout(() => sendDisplay(false), 250);
  }
  const zoomBy = (dir: number) => setZoom(zoomStep(zoom, dir));
  // sendDisplay: the display's new density (and size) to the agent (A.3); while nothing streams, the next start uses them.
  async function sendDisplay(shapeToo: boolean) {
    if (!ctl || !ref) return;
    try { await post(`${base}/window?${q}`, displayBody(shape, zoom, shapeToo), { timeout: 15000 }); }
    catch (e) { const x = e as ApiError; if (x.status !== 409) toast(x.message, { error: true }); }
  }
  // ---- shape: Phone, Tablet, Wide: the display and the window change together ----
  let shapeBtn = $state<HTMLElement>(), shapeMenu = $state(false);
  const shapeItems = $derived<Item[]>(SHAPE_ORDER.map((s) => ({
    label: `${SHAPES[s].label}${s === shape ? ' ✓' : ''} · ${SHAPES[s].hint}`, icon: s === 'phone' ? 'phone' : s === 'tablet' ? 'tablet' : 'film', run: () => setShape(s),
  })));
  async function setShape(s: Shape) {
    if (s === shape) return;
    shape = s; remember();
    sendDisplay(true);
    if (await popPost(aspectBody(win, s))) await popPost(sizeBody(win, appWinSize(s, screen.availWidth, screen.availHeight)));
    focusScreen();
  }

  // ---- the phone's sound (A.6: the whole phone's, as the phone screen plays it) ----
  let sound = $state(false), soundCtl: AbortController | null = null;
  async function toggleSound() {
    if (sound) return stopSound();
    if (!live) return void toast('Sound starts once the app shows');
    const c = new AbortController();
    soundCtl = c; sound = true;
    try {
      await playPhoneSound(`${base}/audio`, c.signal);
      if (!c.signal.aborted) toast('The phone’s sound stopped here. It plays on the phone, or in another window of Orbithread’s.');
    } catch (e) {
      if (!c.signal.aborted) toast((e as Error).name === 'TypeError' ? 'Can’t reach Orbithread' : (e as Error).message, { error: true });
    } finally {
      if (soundCtl === c) { soundCtl = null; sound = false; }
    }
  }
  function stopSound() { soundCtl?.abort(); soundCtl = null; sound = false; }

  // ---- keep on top: the native window (B top), or the Orbit window in-page (ontop.svelte.ts) ----
  const top = onTop('app', () => false);
  let ntop = $state({ can: false, on: false });
  const canTop = $derived(pop ? ntop.can : top.can), isTop = $derived(pop ? ntop.on : top.on);
  async function toggleTop() {
    if (!pop) return top.toggle();
    const on = !ntop.on;
    ntop.on = on; rememberTop('app', on);
    if (!(await popPost({ win, top: on }))) ntop = { can: false, on: false };
  }

  // ---- the whole phone's screen, in the Orbit window ----
  function phoneScreen() {
    if (!pop) return void openSheet('mirror', dev); // one sheet at a time there: this app window closes
    const it = sheetIntent('mirror', dev);
    if (!it) return void toast('Open the phone’s screen from the Orbithread window', { error: true });
    post('/api/app/open', { intent: it }).catch((e) => toast((e as Error).message, { error: true }));
  }
  const bye = () => void closeSheet(); // a native window closes with its viewer (App.svelte)

  // ---- input: in order, one request at a time ----
  function noInput() {
    if (input) return false;
    toast(why ? `View only: ${why}` : 'Touch and keys start once the phone’s input helper is ready', { error: !!why });
    return true;
  }
  function pointer(ev: PointerEvent) {
    const at = touchAt(ev.clientX, ev.clientY, canvas.getBoundingClientRect());
    if (ev.type === 'pointermove') { if (down) send({ t: 'move', ...at }); return; }
    ev.preventDefault();
    focusScreen();
    const a = appButton(ev.button);
    if (ev.type === 'pointerdown') {
      if (noInput()) return;
      if (a === 'touch') { down = true; canvas.setPointerCapture?.(ev.pointerId); send({ t: 'down', ...at }); }
      else if (a === 'back') send({ t: 'key', k: 'back' });
    } else if (down && a === 'touch') { down = false; send({ t: 'up', ...at }); }
  }
  function cancelTouch(ev: PointerEvent) {
    if (!down) return;
    down = false;
    send({ t: 'up', ...touchAt(ev.clientX, ev.clientY, canvas.getBoundingClientRect()) });
  }
  function onWheel(ev: WheelEvent) {
    ev.preventDefault();
    if (ev.ctrlKey || ev.metaKey) { const n = zwheel(ev.deltaY, ev.deltaMode); if (n) zoomBy(n); return; } // also a touchpad's pinch
    if (!canvas || ev.target !== canvas) return;
    const n = wheel(ev.deltaY, ev.deltaX, ev.deltaMode);
    if (n && input) send({ t: 'scroll', ...touchAt(ev.clientX, ev.clientY, canvas.getBoundingClientRect()), ...n });
  }
  function act(a: AppAct) {
    if (a === 'bye') return bye();
    if (a === 'phone') return phoneScreen();
    if (a === 'sound') return void toggleSound();
    const e = actEvent(a);
    if (e && !noInput()) send(e);
    focusScreen();
  }
  // keys: Ctrl+Alt shortcuts, Ctrl+= / − / 0 zoom; the rest types on the phone (Esc = Back)
  function keys(ev: KeyboardEvent): boolean {
    const sc = appShortcut(ev);
    if (sc) { ev.preventDefault(); act(sc); return true; }
    const z = zoomKey(ev, host.mac);
    if (z !== null) { ev.preventDefault(); zoomBy(z); return true; }
    return false;
  }
  function onKey(ev: KeyboardEvent) {
    ev.stopPropagation(); // Esc, Tab and arrows belong to the phone while its picture has focus
    if (keys(ev)) return;
    const pasteKey = host.mac ? ev.metaKey && !ev.ctrlKey : ev.ctrlKey && !ev.metaKey;
    if ((pasteKey && !ev.altKey && ev.code === 'KeyV') || (ev.shiftKey && ev.key === 'Insert')) return; // the paste event follows
    const e = mirrorKey(ev);
    if (!e || e.t === 'text') return; // text arrives through the textarea (IME, dictation)
    ev.preventDefault();
    if (!noInput()) send(e);
  }
  function onText() {
    const s = kb.value;
    kb.value = '';
    if (s && !noInput()) send({ t: 'text', s });
  }
  function onPaste(ev: ClipboardEvent) {
    ev.preventDefault(); ev.stopPropagation();
    const s = ev.clipboardData?.getData('text/plain') || '';
    if (!s || noInput()) return;
    if (s.length > 64000) return toast('That’s too much text to type on the phone', { error: true });
    send(...splitText(s).map((x): MEv => ({ t: 'text', s: x })));
  }
  function onWinKey(ev: KeyboardEvent) {
    if (ev.defaultPrevented || keys(ev)) return;
    if (ev.key === 'Escape' && st !== 'live' && st !== 'starting') { ev.preventDefault(); bye(); }
  }

  function toggleStats() { stats = !stats; setPref('mirStats', stats); }
  let moreBtn = $state<HTMLElement>(), more = $state(false);
  const moreItems = $derived<Item[]>([
    { label: 'Volume up', icon: 'volume_up', run: () => act('volume_up') },
    { label: 'Volume down', icon: 'volume_down', run: () => act('volume_down') },
    { label: stats ? 'Hide stats' : 'Show stats', icon: 'gauge', run: () => toggleStats() },
    { label: 'Open phone screen', icon: 'phone', sep: true, run: () => act('phone') },
  ]);
  const capMods = $derived(host.mac ? '⌃+⌥' : 'Ctrl+Alt');
  const zmod = $derived(host.mac ? '⌘' : 'Ctrl');
  const tip = (a: AppAct) => { const k = Object.keys(APP_SHORTCUTS).find((x) => APP_SHORTCUTS[x][0] === a); return `${APP_SHORTCUTS[k!][1]} · ${capMods}+${k!.toUpperCase()}`; };

  // The native window's title and shape (B); the window was opened at the remembered shape's size.
  $effect(() => { if (pop && ref) popPost({ win, title: appTitle(app, phone) }); });
  onMount(() => {
    if (pop && ref) {
      popPost(aspectBody(ref.win, shape));
      const on = topWanted('app');
      popPost({ win: ref.win, top: on }).then((ok) => { ntop = { can: ok, on: ok && on }; });
    } else top.open();
    start();
    return () => {
      stopStream();
      clearTimeout(zoomT); clearTimeout(shownT);
      if (!pop) top.close();
    };
  });
  $effect(() => {
    const v = view;
    if (!v) return;
    const ro = new ResizeObserver(() => sizeCanvas());
    ro.observe(v);
    return () => ro.disconnect();
  });
</script>

<svelte:window onkeydown={onWinKey} />

<div class="aw" role="dialog" aria-modal="true" aria-label={`${app} on ${phone}`} tabindex="-1">
  <div class="bar" role="toolbar" aria-label="App controls" style:height={`${APP_BAR}px`}>
    <span class="nm" title={`${app} — ${phone}`}>{app}</span>
    <button type="button" class="ib sm" onclick={() => act('back')} title={`${tip('back')} · Esc`} aria-label="Back"><Icon name="chevron_left" size={16} /></button>
    <span class="sep"></span>
    <button type="button" class="ib sm zb" onclick={() => zoomBy(-1)} disabled={zoom <= 67} title={`Zoom out · ${zmod}+−`} aria-label="Zoom out">−</button>
    <button type="button" class="zl" class:on={shownZoom} onclick={() => setZoom(100)} title={`Zoom: how big the app’s content is. Click for 100 % · ${zmod}+0`} aria-label={`Zoom ${zoomLabel(zoom)}, click for 100 %`}>{zoomLabel(zoom)}</button>
    <button type="button" class="ib sm zb" onclick={() => zoomBy(1)} disabled={zoom >= 150} title={`Zoom in · ${zmod}+=`} aria-label="Zoom in">+</button>
    <button type="button" class="ib sm" bind:this={shapeBtn} class:on={shapeMenu} onclick={() => (shapeMenu = !shapeMenu)} title={`Shape: ${SHAPES[shape].label}`}
      aria-label={`Shape: ${SHAPES[shape].label}`} aria-haspopup="menu" aria-expanded={shapeMenu}><Icon name={shape === 'phone' ? 'phone' : shape === 'tablet' ? 'tablet' : 'film'} size={15} /></button>
    <span class="sep"></span>
    <button type="button" class="ib sm" class:on={sound} onclick={() => act('sound')} aria-pressed={sound}
      title={sound ? 'Play sound on the phone again' : tip('sound')} aria-label={sound ? 'Play sound on the phone again' : 'Play the phone’s sound here'}><Icon name={sound ? 'volume_up' : 'sound_off'} size={15} /></button>
    {#if canTop}<button type="button" class="ib sm" class:on={isTop} onclick={toggleTop} aria-pressed={isTop}
      title={isTop ? 'Stop keeping on top' : 'Keep on top'} aria-label={isTop ? 'Stop keeping on top' : 'Keep on top'}><Icon name="pin" size={15} /></button>{/if}
    <button type="button" class="ib sm" bind:this={moreBtn} class:on={more} onclick={() => (more = !more)} title="More" aria-label="More" aria-haspopup="menu" aria-expanded={more}><Icon name="ellipsis" size={16} /></button>
    <button type="button" class="ib sm bye" onclick={bye} title={tip('bye')} aria-label="Close"><Icon name="close" size={15} /></button>
  </div>
  <div class="view" bind:this={view} style:top={`${APP_BAR}px`} role="presentation" onwheel={onWheel}>
    <div class="pic" class:stale={live && stalled} style:width={cw ? `${cw}px` : null} style:height={ch ? `${ch}px` : null}>
      <canvas bind:this={canvas} width="9" height="20" onpointerdown={pointer} onpointermove={pointer} onpointerup={pointer} onpointercancel={cancelTouch}
        onlostpointercapture={cancelTouch} oncontextmenu={(e) => e.preventDefault()} onauxclick={(e) => e.preventDefault()} onmouseup={(e) => { if (e.button === 3 || e.button === 4) e.preventDefault(); }}
        ondblclick={toggleStats} aria-label={`${app} on ${phone}: click to touch, type to write`}></canvas>
    </div>
    <textarea class="kb" bind:this={kb} onkeydown={onKey} onpaste={onPaste} oninput={(e) => { if (!(e as unknown as InputEvent).isComposing) onText(); }}
      oncompositionend={onText} aria-label={`Keyboard for ${app}`} autocomplete="off" autocapitalize="off" spellcheck="false"></textarea>
    {#if st === 'starting' && !live}
      <div class="st" role="status"><span class="spin"></span><span>Opening {app} on {phone}…</span></div>
    {:else if st === 'setup'}
      <div class="st col" role="alert">
        <b>{phone} isn’t set up for Phone screen yet</b>
        <span class="muted">It needs Wireless debugging (or a USB cable) and the Orbithread app on the phone. Set it up once, then open {app} again.</span>
        <div class="row"><button type="button" class="btn sm primary press" onclick={phoneScreen}>Set up Phone screen</button><button type="button" class="btn sm press" onclick={start}>Try again</button></div>
      </div>
    {:else if st === 'refused'}
      <div class="st col" role="alert">
        {#if kind === 'phone'}
          <b>{phone} can’t open apps in their own window</b>
          <span class="muted">{msg}</span>
          <span class="muted">{app} opens on the phone’s screen in the Orbithread window instead.</span>
          <div class="row"><button type="button" class="btn sm press" onclick={bye}>Close</button></div>
        {:else if kind === 'full'}
          <b>4 phone app windows are open</b>
          <span class="muted">That’s the most {phone} can show at once. Close one, then try again.</span>
          <div class="row"><button type="button" class="btn sm primary press" onclick={start}>Try again</button><button type="button" class="btn sm press" onclick={bye}>Close</button></div>
        {:else}
          <b>{app} can’t show here</b>
          <span class="muted">{msg}</span>
          <div class="row"><button type="button" class="btn sm primary press" onclick={start}>Try again</button><button type="button" class="btn sm press" onclick={bye}>Close</button></div>
        {/if}
      </div>
    {:else if st === 'noapp'}
      <div class="st col" role="alert">
        <b>{app} didn’t open</b>
        <span class="muted">{msg || 'The phone didn’t say why.'} Some apps don’t run on a second display.</span>
        <div class="row">
          <button type="button" class="btn sm primary press" disabled={busy} onclick={tryLaunch}>{#if busy}<span class="spin"></span>{/if}Try again</button>
          <button type="button" class="btn sm press" onclick={() => { openOnScreen(dev, pkg); if (pop) bye(); }}>Open on the phone’s screen</button>
        </div>
      </div>
    {:else if st === 'ended'}
      <div class="st col" role="alert">
        <b>{msg || `${app} closed.`}</b>
        <div class="row"><button type="button" class="btn sm primary press" onclick={start}>Reopen</button><button type="button" class="btn sm press" onclick={bye}>Close</button></div>
      </div>
    {/if}
    {#if live && st === 'live'}
      {#if stalled}
        <div class="note" role="status"><span class="spin"></span> {phone} isn’t sending {app}. Waiting for the connection…</div>
      {:else if warn || (!input && why)}
        <div class="note" role="status">{warn || `View only · ${why}`}</div>
      {/if}
    {/if}
    {#if stats}
      <div class="stats mono" aria-hidden="true">
        {#each statsLines({ ...st2, info, input }) as l, i (i)}<span>{l}</span>{/each}
        <span>{SHAPES[shape].label} · {zoomLabel(zoom)}{info.display != null ? ` · display ${info.display}` : ''}</span>
      </div>
    {/if}
  </div>
  {#if more && moreBtn}<Menu anchor={moreBtn} items={moreItems} onclose={() => { more = false; focusScreen(); }} />{/if}
  {#if shapeMenu && shapeBtn}<Menu anchor={shapeBtn} items={shapeItems} onclose={() => { shapeMenu = false; focusScreen(); }} />{/if}
</div>

<style>
  .aw { position: fixed; inset: 0; z-index: 45; background: #000; color: var(--text); }
  .bar {
    position: absolute; top: 0; left: 0; right: 0; display: flex; align-items: center; gap: 1px; padding: 0 4px; z-index: 2;
    background: var(--glass); backdrop-filter: blur(16px); border-bottom: 1px solid var(--line); overflow: hidden;
  }
  .nm { flex: 1; min-width: 24px; padding: 0 6px; font-size: 12px; font-weight: 500; overflow: hidden; white-space: nowrap; text-overflow: ellipsis; }
  .sep { flex: none; width: 1px; height: 16px; margin: 0 3px; background: var(--line); }
  .zb { font-size: 16px; font-weight: 500; line-height: 1; }
  .zl { flex: none; min-width: 46px; padding: 2px 4px; border-radius: 6px; background: none; color: var(--muted); font-size: 11.5px; font-variant-numeric: tabular-nums; }
  .zl.on, .zl:hover { color: var(--text); }
  .bye:hover { color: var(--danger) !important; }
  .view { position: absolute; left: 0; right: 0; bottom: 0; display: grid; place-items: center; overflow: hidden; }
  .pic { position: relative; overflow: hidden; background: #000; min-width: 40px; min-height: 40px; }
  canvas { display: block; width: 100%; height: 100%; touch-action: none; cursor: default; }
  .kb { position: absolute; left: -9999px; width: 1px; height: 1px; opacity: 0; }
  .st { position: absolute; display: flex; align-items: center; gap: 10px; padding: 12px 14px; border-radius: 14px; background: var(--raised); font-size: 13px; max-width: calc(100% - 24px); }
  .st.col { flex-direction: column; align-items: flex-start; gap: 6px; width: min(340px, calc(100% - 24px)); }
  .st .muted { font-size: 12.5px; }
  .row { display: flex; gap: 8px; flex-wrap: wrap; margin-top: 4px; }
  .note { position: absolute; bottom: 10px; left: 50%; translate: -50% 0; padding: 6px 12px; border-radius: 10px; background: #000c; color: #eee; font-size: 12px; max-width: calc(100% - 24px); text-align: center; }
  .pic.stale canvas { opacity: .45; transition: opacity .3s; }
  .stats { position: absolute; top: 8px; left: 8px; display: flex; flex-direction: column; padding: 6px 9px; border-radius: 9px; background: #000b; color: #e6e6e6; font-size: 11px; pointer-events: none; }
</style>
