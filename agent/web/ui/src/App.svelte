<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Keep the board in its own scroll container. Pages share the bar, viewers take the whole window.
  import { onMount, untrack } from 'svelte';
  import DeviceView from './components/DeviceView.svelte';
  import Gate from './components/Gate.svelte';
  import Board from './components/Board.svelte';
  import { board } from './lib/board.svelte';
  import Launcher from './components/Launcher.svelte'; // the quick launcher window (PROTOCOL 23.4)
  import LeftBehind from './components/LeftBehind.svelte'; // PROTOCOL 32
  import LockScreen from './components/LockScreen.svelte';
  import CallCard from './components/CallCard.svelte';
  import MiniPlayer from './components/MiniPlayer.svelte';
  import Bar from './components/Bar.svelte';
  import { fullWindow } from './lib/shell';
  import AgentPage from './components/AgentPage.svelte';
  import { agents, loadAgentMsgs, showMsg } from './lib/agentmsg.svelte';
  import Onboarding from './components/Onboarding.svelte';
  import Palette from './components/Palette.svelte';
  import ClipHistory from './components/ClipHistory.svelte'; // PROTOCOL 27
  import Player from './components/Player.svelte';
  import Settings from './components/Settings.svelte';
  import ShortcutsEditor from './components/ShortcutsEditor.svelte';
  import Rules from './components/Rules.svelte'; // smart triggers (PROTOCOL 26)
  import Toast from './components/Toast.svelte';
  import Tour from './components/Tour.svelte';

  import WhatsNew from './components/WhatsNew.svelte';
  import { api, post } from './lib/api';
  import { isPhone, nameOf } from './lib/devices';
  import { introShown, setupState, shouldShowWhatsNew } from './lib/guide';
  import { DEVICE_SHEETS, INTENT_PALETTE, parseSheetIntent } from './lib/launcher';
  import { appWinArg } from './screen/appwin';
  import { K, KG, load, save } from './lib/prefs';
  import { session, watchIdle } from './lib/session.svelte';
  import { go, shortcutList } from './lib/shortcuts.svelte';
  import { byId, conn, extra, live, loadDevices, mods, players, selfId, startLive, stopLive } from './lib/store.svelte';
  import { applyTheme, sysAccent, themeOf, watchSystemAccent } from './lib/theme.svelte'; // PROTOCOL 34
  import { backPage, closeDevice, closeSheet, enterPage, guide, markDone, noteIntro, openDevice, openGuide, openPalette, openSheet, runUndo, setOnboarded, ui } from './lib/ui.svelte';
  import { featureOn } from './lib/features.svelte'; // Settings → Features
  import { applySaver } from './lib/saver.svelte'; // Orbit power saver (PROTOCOL 18)
  import { saverOf } from './lib/saver';
  import { isMeetingPath, meetingsHere } from './lib/meetings'; // the Meetings page (PROTOCOL 49.9)
  import { priv } from './lib/privacy.svelte';
  import { host } from './lib/session.svelte';
  $effect(() => applySaver(saverOf(byId(selfId())))); // this PC's Orbit power saver: the dashboard goes easy too

  const dev = $derived(ui.device ? byId(ui.device) : undefined);
  const page = $derived(!!ui.sheet || !!ui.device);
  const modal = $derived(ui.palette || (!session.popout && agents.queue.length > 0));
  const overlay = $derived(page || modal);
  let callHeight = $state(0);
  const ringing = $derived(featureOn('calls') && mods().calls ? live.calls.filter(c => c.state === 'ringing') : []);
  const callSpace = $derived(ringing.length && !session.popout ? callHeight + 6 : 0);
  const inbox = $derived(ui.sheet === 'inbox' ? import('./components/AgentInbox.svelte') : null);
  const tools = $derived(ui.sheet === 'tools' ? import('./components/AllTools.svelte') : null);
  const home = $derived(ui.sheet === 'home' ? import('./components/HomeQuick.svelte') : null);
  const focusPage = (el: HTMLElement) => { el.focus({ preventScroll: true }); };
  // The quick launcher window (#launcher=1, PROTOCOL 23.4) shows only the search box (Launcher.svelte): the live store
  // for the palette, the theme and the lock — no board, sheets, guide, toasts, shortcut sync, and
  // never the window intents (POST /api/app/intent hands each out once: they are the Orbit window's).
  const lnch = $derived(session.launcher);
  // the screen viewer is its own chunk, loaded on first use (Labs)
  const viewer = $derived(ui.sheet === 'screen' ? import('./screen/ScreenViewer.svelte') : null);
  // a phone's screen over adb (PROTOCOL 24): its own chunk too
  const mirror = $derived(ui.sheet === 'mirror' ? import('./screen/PhoneMirror.svelte') : null);
  // a phone app in a window of its own (screen/appwin.ts), and the device page's list of a phone's apps
  const appwin = $derived(ui.sheet === 'appwin' ? import('./screen/AppWindow.svelte') : null);
  const phoneapps = $derived(ui.sheet === 'phoneapps' ? import('./screen/PhoneAppsSheet.svelte') : null);
  // a phone's camera (PROTOCOL 29): its own chunk (it shares the 20.6 parser with the viewers)
  const camera = $derived(ui.sheet === 'camera' ? import('./components/CameraViewer.svelte') : null);
  // a phone's photos (PROTOCOL 45): its own chunk
  const photos = $derived(ui.sheet === 'photos' ? import('./components/PhotosView.svelte') : null);
  // Orbit Notes (docs/NOTES.md): its own chunk
  const notes = $derived(ui.sheet === 'notes' ? import('./notes/Notes.svelte') : null);
  // the Meetings page (PROTOCOL 49.9): its own chunk; only where meetings exist and while the feature is on (an old
  // link, or the feature turned off while it's open, lands on the board)
  const meetOn = $derived(meetingsHere(host.os, featureOn('meetings')));
  const meetings = $derived(ui.sheet === 'meetings' && meetOn ? import('./components/Meetings.svelte') : null);
  $effect(() => { if (ui.sheet === 'meetings' && !meetOn) closeSheet(); });

  $effect(() => {
    if (session.view !== 'app') { stopLive(); return; }
    untrack(startLive);
    loadAgentMsgs(); // the Inbox and its badge (docs/NOTES.md 6)
    if (session.popout || session.launcher) return; // a pop-out window shows its viewer only; the launcher its search
    checkIntent();
    // setup done is the PC's (boot JSON "onboarded"), so a window or browser that didn't run it doesn't show it again
    const here = !!load(K.onboarded, 0), setup = setupState(session.boot?.onboarded, here);
    if (setup.done) {
      // finished in another window or browser: no "New in" slides here for this version either
      if (!here && !load(KG.seenVersion, '') && session.boot?.version) save(KG.seenVersion, session.boot.version);
      setOnboarded(setup.tell);
    } else {
      api('/api/paired').then((r) => {
        if (!(Array.isArray(r.devices) && r.devices.length)) { if (!overlay) openSheet('onboarding'); }
        else { // paired during onboarding but closed before "Open Orbit": still a first run, no "New in" slides
          setOnboarded();
          if (!load(KG.seenVersion, '') && session.boot?.version) save(KG.seenVersion, session.boot.version);
        }
      }).catch(() => {});
    }
  });
  // Guide (lib/guide.ts): the slideshow opens by itself on its "New in" slides once after an update — never on first
  // run (Onboarding records the version), never over a sheet, the palette or the screen viewer (it waits until they close).
  $effect(() => {
    if (session.view !== 'app' || session.popout || session.launcher || !guide.onboarded || overlay) return;
    const t = setTimeout(() => {
      const cur = session.boot?.version, prev = load(KG.seenVersion, '');
      if (!shouldShowWhatsNew({ current: cur, lastSeen: prev, onboarded: guide.onboarded, busy: overlay })) return;
      save(KG.seenVersion, cur);
      openGuide('new', String(prev || ''));
    }, 1500);
    return () => clearTimeout(t);
  });
  // Quick-start steps that leave no trace in the data: remembered when tried
  $effect(() => { if (ui.palette) markDone('palette'); });
  $effect(() => { if (ui.sheet === 'screen') markDone('screen'); });
  $effect(() => { if (Object.keys(extra.ringing).some((id) => isPhone(byId(id)))) markDone('ring'); });
  // the introduction (help menu, corner pill) counts its week from the first time the board shows it after setup
  $effect(() => { if (session.view === 'app' && !lnch && guide.onboarded) noteIntro(); });
  const intro = $derived(introShown(guide.introSince, extra.tick >= 0 ? Date.now() : 0)); // extra.tick: re-checked as time passes
  const mini = $derived(!board.current.items.some(i => i.type === 'player') && players().some(d => d.media?.title || d.media?.app));

  // The board’s shortcuts go to this PC's agent for the island (SYNC 2b), once devices and scenes are in, when they change.
  let sentShortcuts = '';
  $effect(() => {
    if (session.view !== 'app' || session.popout || session.launcher || !conn.loaded || !extra.scenes) return;
    const items = shortcutList().map((s) => ({ id: s.id, label: s.label, icon: s.icon, sub: s.sub, hold: s.hold }));
    const j = JSON.stringify(items);
    if (j === sentShortcuts) return;
    const t = setTimeout(() => api('/api/app/shortcuts', { method: 'PUT', body: { items } }).then(() => (sentShortcuts = j)).catch(() => {}), 400);
    return () => clearTimeout(t);
  });
  // a device that disappears (unpaired, hidden) closes its view
  $effect(() => { if (ui.device && session.view === 'app' && conn.loaded && (!dev || dev.hidden)) closeDevice(); });

  // A pop-out window (POST /api/app/popout, Windows): it opens with its viewer, and closing the viewer closes it.
  let popShown = false;
  $effect(() => {
    const p = session.popout, s = ui.sheet;
    if (!p || session.view !== 'app') return;
    if (s) popShown = true;
    else if (!popShown) openSheet(p.kind === 'app' ? 'appwin' : p.kind, p.kind === 'app' ? appWinArg({ device: p.device, pkg: p.pkg!, win: p.win! }) : p.device);
    else post('/api/app/popout', p.kind === 'app' ? { win: p.win, close: true } : { close: true }).catch(() => {});
  });

  // The tray / toasts / Jump List leave an "open" intent for this window (PROTOCOL 19.7, 23).
  let intentBusy = false;
  async function checkIntent() {
    if (session.view !== 'app' || session.popout || session.launcher || intentBusy) return;
    intentBusy = true;
    try {
      const r = await post('/api/app/intent', {}, { timeout: 4000, raw: true });
      const open = String(r.open || '');
      if (open === 'notifs' && featureOn('notifications') && mods().notifications) openSheet('inbox', 'phone');
      else if (open === 'screen') { ui.paletteInit = 'remote '; ui.palette = true; }
      else if (open === INTENT_PALETTE) openPalette(); // the global hotkey without a launcher window, the launcher's "Open Orbit" (PROTOCOL 23.4)
      else if (open.startsWith('sheet:')) { // the quick launcher opens a sheet here (lib/launcher.ts)
        const s = parseSheetIntent(open);
        if (s && DEVICE_SHEETS.has(s.sheet)) { await loadDevices(); if (byId(s.arg)) openSheet(s.sheet, s.arg); }
        else if (s) openSheet(s.sheet, s.arg);
      }
      else if (open.startsWith('agent:')) { if (!(await showMsg(open.slice(6)))) openSheet('inbox'); } // a toast's or the island's "Open" on an agent message (docs/NOTES.md 6)
      else if (open.startsWith('settings:')) openSheet('settings', open.slice(9)); // e.g. the media island menu (docs/SYNC.md 2)
      else if (open.startsWith('note:')) { // the island's "Open" on a meeting's notes: on the Meetings page while it's there (PROTOCOL 49.9)
        const p = open.slice(5);
        openSheet(meetOn && isMeetingPath(p) ? 'meetings' : 'notes', p);
      }
      else if (open.startsWith('device:')) { await loadDevices(); if (byId(open.slice(7))) openDevice(open.slice(7)); }
      else if (open.startsWith('shortcut:')) { // a screen / app shortcut clicked on the island (SYNC 2b)
        await loadDevices();
        const s = shortcutList().find((x) => x.id === open.slice(9));
        if (s && !s.disabled) go(s);
      }
    } catch { /* older agent */ }
    intentBusy = false;
  }

  const typing = (t: EventTarget | null) => {
    const el = t as HTMLElement | null;
    return !!el && (el.isContentEditable || ['INPUT', 'TEXTAREA', 'SELECT'].includes(el.tagName));
  };

  function onKey(e: KeyboardEvent) {
    if (ui.sheet === 'onboarding' || document.querySelector('dialog[open]') || session.launcher || session.popout || agents.queue.length || session.view !== 'app' || e.defaultPrevented || ui.sheet === 'screen' || ui.sheet === 'mirror' || ui.sheet === 'appwin') return;
    if ((e.ctrlKey || e.metaKey) && !e.altKey && !e.shiftKey && e.key.toLowerCase() === 'k') {
      e.preventDefault();
      ui.paletteInit = '';
      if (ui.palette) ui.palette = false;
      else openPalette();
      return;
    }
    if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'z' && !typing(e.target)) {
      if (ui.edit) e.preventDefault();
      runUndo().then(ok => { if (!ok && ui.edit) board.undo(); });
      return;
    }
    if (e.key === 'Escape') {
      if (ui.palette) { ui.palette = false; return; }
      if (page || ui.edit) backPage();
      return;
    }
    if (overlay || e.ctrlKey || e.metaKey || e.altKey || typing(e.target)) return;
    if (document.querySelector('[role="menu"]')) return;
    if (ui.edit) return;
    if (/^[1-9]$/.test(e.key)) {
      const s = shortcutList()[Number(e.key) - 1];
      if (!s) return;
      e.preventDefault();
      if (s.hold) { document.querySelectorAll<HTMLElement>('.sc .chip')[Number(e.key) - 1]?.focus(); return; }
      go(s);
      return;
    }
    if (e.key.startsWith('Arrow') || e.key === 'Home' || e.key === 'End') return gridNav(e);
    if (e.key.toLowerCase() === 'n' && featureOn('notifications') && mods().notifications) { e.preventDefault(); openSheet('inbox', 'phone'); return; }
    if (e.key.length === 1 && e.key !== ' ') { e.preventDefault(); ui.paletteInit = e.key; ui.palette = true; }
  }

  // A short step along the requested axis wins over a large sideways jump.
  function gridNav(e: KeyboardEvent) {
    const from = e.target as HTMLElement;
    if (from.closest?.('[role=slider],[role=radiogroup],[role=menu]')) return;
    const nodes = [...document.querySelectorAll<HTMLElement>('[data-bar], [data-widget]')].filter(el => el.offsetWidth);
    const box = from.closest?.<HTMLElement>('[data-widget],[data-bar]');
    let next: HTMLElement | undefined;
    if (!box || e.key === 'Home') next = nodes[0];
    else if (e.key === 'End') next = nodes.at(-1);
    else {
      const horizontal = /Left|Right/.test(e.key), sign = /Right|Down/.test(e.key) ? 1 : -1;
      const r = box.getBoundingClientRect();
      let best = Infinity;
      for (const el of nodes) {
        const t = el.getBoundingClientRect();
        const x = t.left-r.left+(t.width-r.width)/2, y = t.top-r.top+(t.height-r.height)/2;
        const forward = sign*(horizontal ? x : y), distance = forward+2.2*Math.abs(horizontal ? y : x);
        if (forward > 4 && distance < best) { best = distance; next = el; }
      }
    }
    if (next) { e.preventDefault(); next.focus({preventScroll:true}); next.scrollIntoView({block:'nearest'}); }
  }

  $effect(() => { void sysAccent.color; const t = themeOf(live.config); applyTheme(t); }); // Settings → Appearance
  // Only once signed in: before the launch token is traded this would 401 and end the session ("Reopen Orbit").
  $effect(() => { if (session.view === 'app') return watchSystemAccent(); });
  onMount(() => {
    if (!session.launcher) watchIdle(); // the launcher: hidden most of the time, its idle would relock every window
    const mq = matchMedia('(min-width: 820px)');
    const wide = () => { ui.wide = mq.matches; };
    wide();
    mq.addEventListener('change', wide);
    const vis = () => { document.documentElement.dataset.vis = document.visibilityState; };
    vis();
    document.addEventListener('visibilitychange', vis);
    addEventListener('focus', checkIntent);
    // a file dropped outside a tile must not navigate the window away
    for (const t of ['dragover', 'drop']) document.addEventListener(t, (e) => { if (!e.defaultPrevented) { e.preventDefault(); if ((e as DragEvent).dataTransfer) (e as DragEvent).dataTransfer!.dropEffect = 'none'; } });
  });
</script>

<svelte:window onkeydown={onKey} onmouseup={(e) => {
  if (e.button === 3 && session.view === 'app' && !session.popout && !modal && page && !fullWindow(ui.sheet)) {
    e.preventDefault();
    backPage();
  }
}} />

{#snippet incoming()}
  {#if ringing.length}
    <div class="incoming" bind:clientHeight={callHeight} class:floating={overlay} class:top={modal || fullWindow(ui.sheet)}>
      {#each ringing as call (call.phoneId)}
        <CallCard {call} compact privateMode={priv.v?.on !== false}/>
      {/each}
    </div>
  {/if}
{/snippet}

{#if lnch}
  <Launcher />
{:else if session.view === 'dead'}
  <Gate />
{:else if session.view === 'lock'}
  <LockScreen />
{:else if session.view === 'app'}
  {#if !session.popout}
    <div class="shell" inert={modal || fullWindow(ui.sheet)}>
      <Bar />
      {#if !overlay}{@render incoming()}{/if}
      <Board active={!overlay} />
      {#if !overlay && !ui.edit && mini}
        <div class="rail">
          <MiniPlayer />
        </div>
      {/if}
    </div>
    {#if page && !fullWindow(ui.sheet)}
      <div class="scrim" role="presentation" onpointerdown={() => ui.sheet === 'phoneapps' ? backPage() : closeSheet()}></div>
    {/if}
  {/if}
  <div inert={modal} class="pages" class:full={fullWindow(ui.sheet)} style:--call-height={callSpace+'px'}>
    {#if dev}
      {#key dev.id}
        <div class="board-page device" role="dialog" aria-label={nameOf(dev)} tabindex="-1" {@attach focusPage} {@attach enterPage}>
          <DeviceView d={dev} active={!modal} />
        </div>
      {/key}
    {:else if inbox}
      {#await inbox then m}<m.default />{/await}
    {:else if tools}
      {#await tools then m}<m.default />{/await}
    {:else if home}
      {#await home then m}<m.default />{/await}
    {:else if ui.sheet === 'settings'}{#key ui.sheetArg}<Settings />{/key}
    {:else if ui.sheet === 'shortcuts'}<ShortcutsEditor />
    {:else if ui.sheet === 'rules'}<Rules /><!-- smart triggers (PROTOCOL 26) -->
    {:else if ui.sheet === 'clips'}<ClipHistory /><!-- clipboard history (PROTOCOL 27) -->
    {:else if ui.sheet === 'player'}<Player />
    {:else if ui.sheet === 'onboarding'}<Onboarding />
    {:else if ui.sheet === 'tour'}<Tour />
    {:else if ui.sheet === 'whatsnew'}<WhatsNew />
    {:else if viewer}
      {#await viewer then m}<m.default id={ui.sheetArg} pop={!!session.popout} take={session.popout?.session} />{/await}
    {:else if mirror}
      {#await mirror then m}<m.default id={ui.sheetArg} pop={!!session.popout} />{/await}
    {:else if appwin}
      {#await appwin then m}{#key ui.sheetArg}<m.default arg={ui.sheetArg} pop={session.popout?.kind === 'app'} />{/key}{/await}
    {:else if phoneapps}
      {#await phoneapps then m}{#key ui.sheetArg}<m.default id={ui.sheetArg} />{/key}{/await}
    {:else if camera}
      {#await camera then m}{#key ui.sheetArg}<m.default id={ui.sheetArg} />{/key}{/await}
    {:else if photos}
      {#await photos then m}{#key ui.sheetArg}<m.default id={ui.sheetArg} />{/key}{/await}
    {:else if notes}
      {#await notes then m}<m.default />{/await}
    {:else if meetings}
      {#await meetings then m}{#key ui.sheetArg}<m.default arg={ui.sheetArg} />{/key}{/await}
    {/if}
  </div>
  {#if overlay && !session.popout}{@render incoming()}{/if}
  <div class="full" style:--call-height={callSpace+'px'}>
    {#if ui.palette}<Palette />{/if}
    {#if agents.queue.length && !session.popout}<AgentPage />{/if}
  </div>
{/if}
{#if !lnch}
  {#if featureOn('alerts')}<LeftBehind />{/if}<!-- PROTOCOL 32; Settings → Features -->
  <Toast />
{/if}

<style>
  .incoming { width:min(580px,calc(100% - 16px)); margin:0 auto 6px; display:grid; gap:4px; }
  .incoming.floating { position:fixed; inset:var(--bar) 0 auto; z-index:95; }
  .incoming.top {
    top:0; width:100%; padding:6px max(8px,50% - 290px) 0;
    max-height:40dvh; overflow:auto; background:var(--board-bg); box-shadow:0 6px var(--board-bg);
  }
  .full > :global([role=dialog]), .full > :global(.pal) { top:var(--call-height); }
  .pages :global(.board-page) {
    top:calc(var(--bar) + var(--call-height));
    --page-height:calc(100dvh - var(--bar) - var(--call-height) - var(--areas) - var(--edge));
  }
  .shell { background: var(--board-bg); height: calc(100dvh - var(--areas)); display: flex; flex-direction: column; }
  .rail { position: relative; flex: none; padding: 6px 12px 12px; min-height: 56px; }
  .scrim { position: fixed; inset: var(--bar) 0 var(--areas); z-index: 35; background: var(--board-bg); }
  .device { inset:var(--bar) 0 var(--areas); max-width:none; border-radius:0; }
</style>
