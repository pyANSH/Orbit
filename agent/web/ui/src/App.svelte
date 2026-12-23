<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // The dashboard shell: session gates (reopen / lock), then Home and the device view — one column in the tray
  // flyout (the primary surface, ≤ 440 px), two columns from 820 px (up to 1640 px across: Home fills a wide window)
  // — plus sheets, palette, notifications, toast.
  import { onMount } from 'svelte';
  import DeviceView from './components/DeviceView.svelte';
  import Gate from './components/Gate.svelte';
  import Home from './components/Home.svelte';
  import Launcher from './components/Launcher.svelte'; // the quick launcher window (PROTOCOL 23.4)
  import ControlScreen from './components/control/ControlScreen.svelte'; // the control screen window (PROTOCOL 55)
  import CtlOff from './components/control/CtlOff.svelte'; // … dark while the PC is idle
  import LeftBehind from './components/LeftBehind.svelte'; // PROTOCOL 32
  import LockScreen from './components/LockScreen.svelte';
  import MiniPlayer from './components/MiniPlayer.svelte';
  import Notifications from './components/Notifications.svelte';
  import AgentInbox from './components/AgentInbox.svelte'; // agent messages (docs/NOTES.md 6)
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
  import TourPill from './components/TourPill.svelte';
  import WhatsNew from './components/WhatsNew.svelte';
  import { api, post } from './lib/api';
  import { vertStep } from './lib/core';
  import { isPhone, isSelf } from './lib/devices';
  import { introShown, launcherShown, setupState, shouldShowWhatsNew } from './lib/guide';
  import { DEVICE_SHEETS, INTENT_PALETTE, parseSheetIntent } from './lib/launcher';
  import { appWinArg } from './screen/appwin';
  import { K, KG, load, save } from './lib/prefs';
  import { session, watchIdle } from './lib/session.svelte';
  import { go, shortcutList } from './lib/shortcuts.svelte';
  import { byId, conn, devices, extra, live, loadDevices, mods, selfId, startLive, stopLive } from './lib/store.svelte';
  import { applyTheme, sysAccent, themeOf, watchSystemAccent } from './lib/theme.svelte'; // PROTOCOL 34
  import { closeDevice, closeSheet, guide, markDone, noteIntro, openDevice, openGuide, openPalette, openSheet, runUndo, setOnboarded, ui } from './lib/ui.svelte';
  import { featureOn } from './lib/features.svelte'; // Settings → Features
  import { applySaver } from './lib/saver.svelte'; // Orbit power saver (PROTOCOL 18)
  import { saverOf } from './lib/saver';
  import { isMeetingPath, meetingsHere } from './lib/meetings'; // the Meetings page (PROTOCOL 49.9)
  import { host } from './lib/session.svelte';
  $effect(() => applySaver(saverOf(byId(selfId())))); // this PC's Orbit power saver: the dashboard goes easy too

  const dev = $derived(ui.device ? byId(ui.device) : ui.wide ? devices().find((d) => isSelf(d, selfId())) : undefined);
  const overlay = $derived(!!ui.sheet || ui.palette || ui.notifs || agents.inbox || agents.queue.length > 0);
  // The quick launcher window (#launcher=1, PROTOCOL 23.4) shows only the search box (Launcher.svelte): the live store
  // for the palette, the theme and the lock — no Home, sheets, guide, toasts, shortcut sync, and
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
  // link, or the feature turned off while it's open, lands on Home)
  const meetOn = $derived(meetingsHere(host.os, featureOn('meetings')));
  const meetings = $derived(ui.sheet === 'meetings' && meetOn ? import('./components/Meetings.svelte') : null);
  $effect(() => { if (ui.sheet === 'meetings' && !meetOn) closeSheet(); });

  $effect(() => {
    if (session.view !== 'app') { stopLive(); return; }
    startLive();
    loadAgentMsgs(); // the Agent inbox and its badge (docs/NOTES.md 6)
    if (session.popout || session.launcher || session.control) return; // a pop-out window shows its viewer only; the launcher its search; the control screen its page
    checkIntent();
    // setup done is the PC's (boot JSON "onboarded"), so a window or browser that didn't run it doesn't show it again
    const here = !!load(K.onboarded, 0), setup = setupState(session.boot?.onboarded, here);
    if (setup.done) {
      // finished in another window or browser: no "New in" slides here for this version either
      if (!here && !load(KG.seenVersion, '') && session.boot?.version) save(KG.seenVersion, session.boot.version);
      setOnboarded(setup.tell);
    } else {
      api('/api/paired').then((r) => {
        if (!(Array.isArray(r.devices) && r.devices.length)) { if (!ui.sheet) openSheet('onboarding'); }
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
    if (session.view !== 'app' || session.popout || session.launcher || session.control || !guide.onboarded || ui.sheet || ui.palette || ui.notifs) return;
    const t = setTimeout(() => {
      const cur = session.boot?.version, prev = load(KG.seenVersion, '');
      if (!shouldShowWhatsNew({ current: cur, lastSeen: prev, onboarded: guide.onboarded, busy: !!ui.sheet || ui.palette || ui.notifs })) return;
      save(KG.seenVersion, cur);
      openGuide('new', String(prev || ''));
    }, 1500);
    return () => clearTimeout(t);
  });
  // Quick-start steps that leave no trace in the data: remembered when tried
  $effect(() => { if (ui.palette) markDone('palette'); });
  $effect(() => { if (ui.sheet === 'screen') markDone('screen'); });
  $effect(() => { if (Object.keys(extra.ringing).some((id) => isPhone(byId(id)))) markDone('ring'); });
  // the introduction (help menu, corner pill) counts its week from the first time Home shows it after setup
  $effect(() => { if (session.view === 'app' && !lnch && guide.onboarded) noteIntro(); });
  const intro = $derived(introShown(guide.introSince, extra.tick >= 0 ? Date.now() : 0)); // extra.tick: re-checked as time passes
  const pill = $derived(session.view === 'app' && !lnch && launcherShown({ dismissed: guide.pillOff, onboarded: guide.onboarded, intro, overlay, deviceOpen: !!ui.device, wide: ui.wide }));

  // Home's shortcuts go to this PC's agent for the island (SYNC 2b), once devices and scenes are in, when they change.
  let sentShortcuts = '';
  $effect(() => {
    if (session.view !== 'app' || session.popout || session.launcher || session.control || !conn.loaded || !extra.scenes) return;
    const items = shortcutList().map((s) => ({ id: s.id, label: s.label, icon: s.icon, sub: s.sub, hold: s.hold }));
    const j = JSON.stringify(items);
    if (j === sentShortcuts) return;
    const t = setTimeout(() => api('/api/app/shortcuts', { method: 'PUT', body: { items } }).then(() => (sentShortcuts = j)).catch(() => {}), 400);
    return () => clearTimeout(t);
  });
  // a device that disappears (unpaired, hidden) closes its view
  $effect(() => { if (ui.device && session.view === 'app' && devices().length && !byId(ui.device)) ui.device = ''; });

  // The control screen (PROTOCOL 55) stays open for days: when its session is gone, the agent loads it again at a fresh
  // launch URL (POST /api/app/control/window {op:"reset"} needs no session), after a pause so a broken agent isn't hammered.
  // The desktop clock's page (PROTOCOL 58.6) names its display, so only that window loads again.
  $effect(() => {
    if (!session.control || session.deskHere || session.view !== 'dead') return;
    const body = session.desk ? { op: 'reset', desk: session.desk } : { op: 'reset' };
    const t = setTimeout(() => post('/api/app/control/window', body, { raw: true }).catch(() => {}), 5000);
    return () => clearTimeout(t);
  });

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
    if (session.view !== 'app' || session.popout || session.launcher || session.control || intentBusy) return;
    intentBusy = true;
    try {
      const r = await post('/api/app/intent', {}, { timeout: 4000, raw: true });
      const open = String(r.open || '');
      if (open === 'notifs' && mods().notifications) ui.notifs = true;
      else if (open === 'screen') { ui.paletteInit = 'remote '; ui.palette = true; }
      else if (open === INTENT_PALETTE) openPalette(); // the global hotkey without a launcher window, the launcher's "Open Orbit" (PROTOCOL 23.4)
      else if (open.startsWith('sheet:')) { // the quick launcher opens a sheet here (lib/launcher.ts)
        const s = parseSheetIntent(open);
        if (s && DEVICE_SHEETS.has(s.sheet)) { await loadDevices(); if (byId(s.arg)) openSheet(s.sheet, s.arg); }
        else if (s) openSheet(s.sheet, s.arg);
      }
      else if (open.startsWith('agent:')) { if (!(await showMsg(open.slice(6)))) agents.inbox = true; } // a toast's or the island's "Open" on an agent message (docs/NOTES.md 6)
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
    if (session.launcher || session.control || session.view !== 'app' || e.defaultPrevented || ui.sheet === 'screen' || ui.sheet === 'mirror' || ui.sheet === 'appwin') return;
    if ((e.ctrlKey || e.metaKey) && !e.altKey && !e.shiftKey && e.key.toLowerCase() === 'k') {
      e.preventDefault();
      ui.paletteInit = '';
      ui.palette = !ui.palette;
      return;
    }
    if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'z' && !typing(e.target)) {
      runUndo().then((ok) => { if (ok) e.preventDefault(); });
      return;
    }
    if (e.key === 'Escape') {
      if (ui.palette) { ui.palette = false; return; }
      if (ui.notifs) { ui.notifs = false; return; }
      if (agents.inbox) { agents.inbox = false; return; }
      if (ui.sheet && ui.sheet !== 'onboarding') { closeSheet(); return; }
      if (ui.device && !ui.wide) { closeDevice(); return; }
      if (ui.device) ui.device = '';
      return;
    }
    if (overlay || e.ctrlKey || e.metaKey || e.altKey || typing(e.target)) return;
    if (document.querySelector('[role="menu"]')) return;
    if (/^[1-9]$/.test(e.key)) {
      const s = shortcutList()[Number(e.key) - 1];
      if (!s) return;
      e.preventDefault();
      if (s.hold) { document.querySelectorAll<HTMLElement>('.sc .chip')[Number(e.key) - 1]?.focus(); return; }
      go(s);
      return;
    }
    if (e.key.startsWith('Arrow') || e.key === 'Home' || e.key === 'End') return gridNav(e);
    if (e.key.toLowerCase() === 'n' && mods().notifications) { e.preventDefault(); ui.notifs = true; return; }
    if (e.key.length === 1 && e.key !== ' ') { e.preventDefault(); ui.paletteInit = e.key; ui.palette = true; }
  }

  // Arrow keys move between tiles: ←/→ in reading order, ↑/↓ to the tile visually above/below.
  function gridNav(e: KeyboardEvent) {
    const el = e.target as HTMLElement;
    if (!el.closest?.('[data-card]')) return;
    const tiles = [...document.querySelectorAll<HTMLElement>('[data-home]:not([inert]) [data-card] > button.open')];
    const i = tiles.indexOf(el.closest('[data-card]')!.querySelector('button.open')!);
    if (i < 0) return;
    const boxes = () => tiles.map((t) => t.getBoundingClientRect());
    const j = e.key === 'ArrowRight' ? i + 1 : e.key === 'ArrowLeft' ? i - 1 : e.key === 'Home' ? 0 : e.key === 'End' ? tiles.length - 1
      : vertStep(boxes(), i, e.key === 'ArrowDown' ? 1 : -1);
    if (j < 0 || !tiles[j]) return;
    e.preventDefault();
    tiles[j].focus();
    tiles[j].scrollIntoView({ block: 'nearest' });
  }

  $effect(() => { void sysAccent.color; const t = themeOf(live.config); applyTheme(session.control ? { ...t, mode: 'dark' } : t); }); // Settings → Appearance; the control screen is always dark
  // Only once signed in: before the launch token is traded this would 401 and end the session ("Reopen Orbit").
  $effect(() => { if (session.view === 'app') return watchSystemAccent(); });
  onMount(() => {
    if (!session.launcher && !session.control) watchIdle(); // the launcher: hidden most of the time, its idle would relock every window; the control screen: always on, untouched for hours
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

<svelte:window onkeydown={onKey} />

{#if session.control && !session.desk}<CtlOff />{/if}<!-- the desktop clock never goes black: the wallpaper shows through it -->
{#if lnch}
  <Launcher />
{:else if session.control && session.view === 'app'}
  <ControlScreen />
{:else if session.view === 'dead'}
  <Gate />
{:else if session.view === 'lock'}
  <LockScreen />
{:else if session.view === 'app'}
  <div class="app" class:wide={ui.wide} class:dev={!!ui.device}>
    <main class="col home" data-home hidden={!ui.wide && !!ui.device} inert={(!ui.wide && !!ui.device) || overlay}>
      <Home />
    </main>
    {#if dev}
      <aside class="col side" inert={overlay}>
        {#key ui.wide ? '' : dev.id}<DeviceView d={dev} />{/key}
      </aside>
    {/if}
  </div>
  {#if !ui.sheet && (ui.wide || !ui.device)}<MiniPlayer />{/if}
  {#if pill}<TourPill />{/if}
  {#if ui.sheet === 'settings'}<Settings />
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
  {#if ui.notifs && mods().notifications}<Notifications />{/if}
  {#if agents.inbox}<AgentInbox />{/if}
  {#if ui.palette}<Palette />{/if}
  {#if agents.queue.length && !session.popout}<AgentPage />{/if}<!-- full-page agent messages, over everything -->
{/if}
{#if !lnch}
  {#if featureOn('alerts')}<LeftBehind />{/if}<!-- PROTOCOL 32; Settings → Features -->
  <Toast />
{/if}

<style>
  .app { min-height: 100vh; }
  .col { padding: 0 var(--pad) 96px; min-width: 0; }
  .home { max-width: 760px; margin: 0 auto; }
  .wide { display: grid; grid-template-columns: minmax(380px, 1fr) minmax(340px, 420px); gap: 8px; max-width: 1640px; margin: 0 auto; }
  .wide .home { max-width: none; width: 100%; margin: 0; }
  /* the device panel scrolls with the page: one scroll bar */
  .wide .side { align-self: start; border-left: 1px solid var(--line); padding-bottom: 32px; }
  .app:not(.wide) .side { max-width: 560px; margin: 0 auto; }
</style>
