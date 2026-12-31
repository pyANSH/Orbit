<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // The quick launcher (PROTOCOL 23.4): the command palette in a borderless window of its own that the global hotkey
  // (Alt+Space / ⌥Space, Settings → This PC → Quick search) opens over any app. App.svelte renders only this when
  // the launch URL says launcher=1. The page fills the native window (680 px wide, rounded by the OS) and tells it its
  // natural height (POST /api/app/launcher {op:"size"}); the OS may give it less (a short screen), so the layout fits
  // the window it has (the list scrolls, the footer stays). The window stays loaded while hidden: each hide resets
  // the search and reports the empty height, so the next show opens empty at the right size. Typing filters, Enter
  // runs (a second Enter for what can't be undone), Esc clears the field, then hides ({op:"hide"}); the native side
  // hides it when it loses the focus too.
  //
  // Running: the palette's items (lib/palette.svelte.ts). Device actions, shortcuts, timers, calls and clips run from
  // here; what opens UI (a device, a sheet) asks the Orbit window to (a window intent through POST /api/app/open,
  // lib/launcher.ts), as this window would only open it inside itself. The store's actions report through toasts,
  // which this window doesn't show, and resolve once they have their answer: so the launcher waits for a run that
  // returns a promise (the row says "Working…"), then reads the toast it left. A failure keeps the window open with
  // the message in the footer; an Undo (shutdown / restart) stays a few seconds with its button and Ctrl+Z; anything
  // else hides it. A failure toast that arrives later (while no run is pending) becomes the footer's note, kept for
  // the next open if the window is hidden by then.
  //
  // App lock: the launcher has a session (and cookie jar) of its own and never skips the lock. Each show asks
  // GET /api/status first (the agent relocks a session idle 5 min), and Enter waits for that answer. Locked, the
  // field takes the PIN (lib/lock.ts, like the lock screen); rows offer Windows Hello / Touch ID (the window is held
  // open, below the system prompt, while that has the focus: {op:"hold"}) and opening the Orbit window ({op:"open"},
  // which works locked). A PIN that must be replaced is replaced there. A session that is gone (401) asks the native
  // side for a fresh page ({op:"reset"}, which needs no session; open: show it right away).
  import { onMount, tick } from 'svelte';
  import Icon from './Icon.svelte';
  import ClaudeAnswer from './ClaudeAnswer.svelte';
  import PaletteList from './PaletteList.svelte';
  import { api, post, type ApiError } from '../lib/api';
  import { copyClip } from '../lib/clips';
  import { countdown } from '../lib/core';
  import { deviceIntent, INTENT_PALETTE, isThenable, sheetIntent, sizeReport } from '../lib/launcher';
  import { unlockHello, unlockPin, type Unlock } from '../lib/lock';
  import { PaletteState } from '../lib/palette.svelte';
  import { dead, host, session, showLock, start } from '../lib/session.svelte';
  import { conn, loadDevices } from '../lib/store.svelte';
  import { hideToast, toastState, type Toast } from '../lib/ui.svelte';
  import { LauncherVoice } from '../lib/launchervoice.svelte'; // the shortcut or the microphone button listening (PROTOCOL 49.20)

  const UNDO_SHOW_MS = 6000; // an Undo stays this long (the delay itself may be 30 min: "shutdown desk in 30")

  const op = (body: Record<string, unknown>) => post('/api/app/launcher', body, { raw: true, timeout: 4000 });
  const hide = () => op({ op: 'hide' }).catch(() => {});
  // reset: this page's session is gone — the native side frees it and loads a fresh launch on the next open, or right
  // away (open: this page is showing and wanted)
  const reset = (open = true) => op({ op: 'reset', open }).catch(() => {});
  const intent = (open: string) => post('/api/app/open', { intent: open }, { timeout: 4000 });
  const there = (open: string) => intent(open || INTENT_PALETTE); // an id no intent can carry: the Orbit window's palette

  const lv = new LauncherVoice();
  async function mic() {
    if (lv.listening) lv.cancel();
    else { const why = await lv.listen(); if (why) setNote({ msg: why, error: true }); }
    input?.focus();
  }

  const pal = new PaletteState({
    device: (id) => there(deviceIntent(id)),
    sheet: (s, arg = '') => there(sheetIntent(s, s === 'clips' ? '' : arg)), // a clips search is free text: not in an intent
    copy: (c) => copyClip(c),
  });

  type Note = { msg: string; error?: boolean; undo?: NonNullable<Toast['undo']>; unseen?: boolean };
  let input = $state<HTMLInputElement>(), listEl = $state<HTMLElement>(), ansEl = $state<HTMLElement>(), root: HTMLElement;
  let busy = $state(''); // the item whose run is on its way
  // the footer's message: a failure (kept until the next run or open; unseen = it landed while hidden) or an Undo.
  // raw: the Undo timer compares it by identity (a $state proxy would never equal the object it was given)
  let note = $state.raw<Note | null>(null);
  let undoT = 0, gen = 0, away = false, busyRun = 0, runSeq = 0, handled = 0;
  let checking: Promise<void> | null = null; // the show's GET /api/status, Enter waits for it

  // ---- lock ----
  let pin = $state(''), lockSel = $state(0), helloBusy = $state(false), noHello = $state(false), unlocking = $state(false);
  let waitUntil = $state(0), waitT = 0;
  const locked = $derived(session.view === 'lock');
  const change = $derived(locked && session.lockView === 'change');
  type LockRow = { id: 'hello' | 'orbit'; icon: string; label: string; sub: string };
  const lockRows: LockRow[] = $derived(!locked ? []
    : change ? [{ id: 'orbit', icon: 'key', label: 'Choose a new PIN', sub: 'PINs now need at least 6 digits · opens Orbithread' }]
    : [
      ...(session.lockMode === 'hello' && !noHello ? [{ id: 'hello' as const, icon: 'scan_face', label: `Use ${host.hello}`, sub: helloBusy ? `Waiting for ${host.helloShort}…` : 'Or type your PIN' }] : []),
      { id: 'orbit', icon: 'orbit', label: 'Open Orbithread', sub: 'Unlock it in the Orbithread window' },
    ]);
  $effect(() => { if (lockSel >= lockRows.length) lockSel = 0; });

  const mod = $derived(host.mac ? '⌘' : 'Ctrl');
  const visible = () => document.visibilityState === 'visible' && document.hasFocus();

  function setNote(n: Note | null) {
    clearTimeout(undoT);
    note = n;
    if (n?.undo) undoT = window.setTimeout(() => { if (note === n) { note = null; hide(); } }, UNDO_SHOW_MS);
  }

  // outcome: after a run, the toast it left since `mark` decides — a failure stays, an Undo stays a moment, else hide.
  function outcome(mark: number, g: number, err = '') {
    const t = toastState.cur, fresh = t && t.id > mark ? t : null;
    if (fresh) handled = Math.max(handled, fresh.id);
    if (err || fresh?.error) { setNote({ msg: err || fresh!.msg, error: true, unseen: !visible() }); return; }
    if (g !== gen) return; // shown again meanwhile: a new search is on, leave it
    if (fresh?.undo && fresh.undo.until > Date.now()) { setNote({ msg: fresh.msg, undo: fresh.undo }); return; }
    hide();
  }
  // a failure toast that lands with no run pending (an action that fails after its answer, a stream event): the
  // footer's note, there on the next open if the window is hidden by then
  $effect(() => {
    const t = toastState.cur;
    if (!t?.error || t.id <= handled || busy) return;
    handled = t.id;
    setNote({ msg: t.msg, error: true, unseen: !visible() });
  });

  async function runAt(i: number) {
    if (busy) return;
    const it = pal.pick(i);
    if (!it) return;
    setNote(null);
    if (it.stay) { it.run(); return; } // Claude's answer shows here
    const mark = toastState.cur?.id ?? 0, g = gen;
    let r: unknown;
    try { r = it.run(); } catch (e) { outcome(mark, g, (e as Error).message || 'That didn’t work'); return; }
    if (!isThenable(r)) { outcome(mark, g); return; }
    const me = ++runSeq;
    busy = it.id;
    busyRun = me;
    let err = '';
    try { await r; } catch (e) { err = (e as Error).message || 'That didn’t work'; }
    if (busyRun === me) { busy = ''; busyRun = 0; } // a show since lets a new run start: it isn't this one's to clear
    outcome(mark, g, err);
  }

  async function undo() {
    const u = note?.undo;
    if (!u) return;
    setNote(null);
    if (Date.now() > u.until) return hide();
    hideToast();
    try { await u.run(); hide(); }
    catch (e) { setNote({ msg: (e as Error).message || 'Couldn’t undo that', error: true, unseen: !visible() }); }
  }

  // ---- lock: unlock here (PIN / Hello), or hand over to the Orbit window ----
  function unlocked(r: Extract<Unlock, { ok: true }>) {
    pin = '';
    setNote(null);
    if (r.mustChangePin) session.mustChangePin = true;
    start(); // a PIN to replace: the "change" rows (Orbit asks for it)
    if (session.view === 'app') loadDevices();
  }
  function failed(r: Extract<Unlock, { ok: false }>) {
    if (r.dead) { dead(); reset(); return; }
    if (r.wait) { waitUntil = Date.now() + r.wait; waitTick(); return; }
    setNote({ msg: r.msg, error: true });
  }
  function waitTick() {
    clearTimeout(waitT);
    const left = (waitUntil - Date.now()) / 1000;
    if (left <= 0) { waitUntil = 0; setNote(null); tick().then(() => input?.focus()); return; }
    setNote({ msg: `Too many wrong PINs. Try again in ${countdown(left)}.`, error: true });
    waitT = window.setTimeout(waitTick, 1000);
  }

  async function submitPin() {
    if (unlocking || helloBusy || Date.now() < waitUntil) return;
    unlocking = true;
    const r = await unlockPin(pin);
    unlocking = false;
    pin = '';
    tick().then(() => input?.focus()); // the field was disabled meanwhile
    if (r.ok) return unlocked(r);
    if (r.hello) { noHello = false; setNote({ msg: r.msg, error: true }); return hello(); }
    failed(r);
  }

  // hello: the system prompt takes the focus; {op:"hold"} keeps this window up (below the prompt) meanwhile and, when
  // released, gives it the focus back. Should the hold fail, the window hides as the prompt takes the focus: the
  // unlock still lands, and the next open finds this session unlocked.
  async function hello() {
    if (helloBusy || unlocking) return;
    helloBusy = true;
    setNote(null);
    const held = await op({ op: 'hold', on: true }).then(() => true, () => false);
    const r = await unlockHello();
    if (held) op({ op: 'hold', on: false }).catch(() => {});
    helloBusy = false;
    if (r.ok) { unlocked(r); input?.focus(); return; }
    if (r.noHello) noHello = true;
    failed(r);
    input?.focus();
  }

  // openOrbit: the Orbit window, on its palette (unlock there, or replace the PIN). {op:"open"} works locked and
  // hides this window itself.
  async function openOrbit() {
    try { await op({ op: 'open' }); }
    catch { setNote({ msg: `Open Orbithread from ${host.trayIcon} to unlock it.`, error: true }); }
  }

  function lockRun(row: LockRow | undefined) {
    if (row?.id === 'hello') hello();
    else if (row?.id === 'orbit') openOrbit();
  }

  function lockKey(e: KeyboardEvent) {
    const n = lockRows.length;
    if (e.key === 'Enter') {
      e.preventDefault();
      if (!change && pin.trim()) submitPin(); else lockRun(lockRows[lockSel]);
    } else if (e.key === 'Escape') {
      e.preventDefault();
      if (pin) pin = ''; else hide();
    } else if ((e.key === 'ArrowDown' || e.key === 'ArrowUp') && n) {
      e.preventDefault();
      lockSel = (lockSel + (e.key === 'ArrowDown' ? 1 : n - 1)) % n;
    } else if (e.key === 'Tab') e.preventDefault();
  }

  async function enter() {
    if (checking) await checking; // a session that relocked while hidden shows the PIN field, not a device error
    if (session.view === 'app') await pal.settle(); // a sentence typed fast: what the agent understands of it (PROTOCOL 49.11)
    if (session.view === 'app') runAt(pal.sel);
  }

  function key(e: KeyboardEvent) {
    if (session.view === 'lock') return lockKey(e);
    if (session.view !== 'app') {
      // a dead page: Enter loads a fresh one now, Esc frees it (a fresh one comes with the next open)
      if (e.key === 'Enter' || e.key === 'Escape') { e.preventDefault(); if (session.view === 'dead') reset(e.key === 'Enter'); else hide(); }
      return;
    }
    if (pal.nav(e, pal.ask.open ? ansEl : listEl)) return;
    if (e.key === 'Enter') { e.preventDefault(); if (!pal.ask.open) enter(); }
    else if (e.key === 'Escape') {
      e.preventDefault();
      if (pal.ask.open) { pal.ask.close(); input?.select(); } else if (lv.listening) { lv.cancel(); hide(); } else if (pal.q || pal.clipMode) { pal.q = ''; pal.clipMode = false; pal.typed(); } else hide();
    } else if ((e.ctrlKey || e.metaKey) && !e.shiftKey && e.key.toLowerCase() === 'z' && note?.undo) { e.preventDefault(); undo(); }
  }
  // a key while the field isn't focused (a click on the footer, the list): back to the field, and it counts there
  function winKey(e: KeyboardEvent) {
    if (!input || e.target === input || e.defaultPrevented) return;
    if ((e.key === 'Enter' || e.key === ' ') && (e.target as HTMLElement | null)?.tagName === 'BUTTON') return;
    input.focus();
    if (['Enter', 'Escape', 'ArrowUp', 'ArrowDown', 'Tab'].includes(e.key) || e.ctrlKey || e.metaKey) key(e);
  }

  // check: the session as the agent sees it now (it relocks after 5 min idle, and on the Orbit window's relock).
  async function check(g: number) {
    try {
      await api('/api/status', { raw: true, timeout: 5000 });
      if (g !== gen) return;
      start();
      if (session.view === 'app' && conn.mode !== 'stream') loadDevices();
    } catch (e) {
      if (g !== gen) return;
      const x = e as ApiError;
      if (x.status === 423) { if (session.view !== 'lock' || session.lockView !== 'unlock') showLock(); }
      else if (x.status === 401 && x.message === 'unauthorized') { dead(); reset(); }
    }
  }

  // fresh: the empty search (each hide, and each show for the first load). An unseen failure stays for the next open.
  function fresh() {
    pal.reset();
    pin = '';
    lockSel = 0;
    if (!note?.unseen) setNote(null);
  }

  // Each show is a fresh search. focus and visibilitychange may both fire: only the first after a hide / blur counts
  // (a key typed in between stays). A blur while Hello's prompt has the focus isn't a hide.
  // report: the launcher shows. What was typed in the glass shell before it opened this goes on here.
  async function report() {
    const q = await lv.shown();
    if (!q || away || pal.q || session.view !== 'app') return; // hidden again, or typed here meanwhile
    pal.q = q;
    pal.typed();
  }
  function shown() {
    input?.focus();
    if (session.view === 'app' || session.view === 'lock') report();
    if (!away) return;
    away = false;
    gen++;
    busy = ''; busyRun = 0; // a run still on its way from the last show doesn't block this one (outcome checks gen)
    fresh();
    if (note?.unseen) note = { ...note, unseen: false };
    if (session.view === 'dead') { reset(); return; }
    if (session.view === 'app' || session.view === 'lock') {
      const p: Promise<void> = check(gen).finally(() => { if (checking === p) checking = null; });
      checking = p;
    }
    input?.focus();
  }
  const left = () => { if (!helloBusy) away = true; };
  // hidden: final (the native window is gone), so reset now and report the empty height without waiting for a frame
  // (none comes while hidden): the next show opens empty, at its size
  async function gone() {
    away = true;
    lv.hidden();
    fresh();
    await tick();
    measureNow();
  }
  const onVis = () => (document.visibilityState === 'visible' ? shown() : gone());

  // ---- size: the native window follows the page's natural height (whole px, deduped, once a frame) ----
  // Natural = what the content wants, not what the window gave it: the list may be squeezed (a short screen), so its
  // scrollHeight counts, not its box.
  let lastH = 0, raf = 0;
  function natural() {
    let h = 0;
    for (const c of Array.from(root.children) as HTMLElement[]) h += c.scrollHeight > c.clientHeight ? c.offsetHeight - c.clientHeight + c.scrollHeight : c.offsetHeight;
    return h;
  }
  function measureNow() {
    cancelAnimationFrame(raf);
    raf = 0;
    if (!root || session.view === 'boot') return; // not laid out yet (a dead page may still ask: launcherGate)
    const h = sizeReport(natural());
    if (h === lastH) return;
    lastH = h;
    op({ op: 'size', h }).catch(() => { if (lastH === h) lastH = 0; });
  }
  function measure() {
    if (raf) return;
    raf = requestAnimationFrame(measureNow);
  }
  // what changes the natural height (the root's box may not change while the window clamps it)
  $effect(() => { void session.view; void session.lockView; void pal.items.length; void lockRows.length; void note; void pal.ask.open; void pal.ask.turn; void pal.ask.view; void pal.ask.err; measure(); });
  $effect(() => { if (session.view !== 'boot') input?.focus(); });
  // The first report of a cold opening waits for the session: sent before it, the agent refuses it (401) and the
  // text typed in the glass shell is lost. Later shows report from shown().
  let reported = false;
  $effect(() => {
    if (reported || (session.view !== 'app' && session.view !== 'lock')) return;
    reported = true;
    if (document.visibilityState === 'visible') report(); // opened by the press that started listening
  });

  onMount(() => {
    document.documentElement.classList.add('launcher');
    const ro = new ResizeObserver(measure);
    ro.observe(root);
    document.addEventListener('visibilitychange', onVis);
    addEventListener('resize', measure);
    input?.focus();
    return () => {
      ro.disconnect(); document.removeEventListener('visibilitychange', onVis); removeEventListener('resize', measure);
      cancelAnimationFrame(raf); clearTimeout(undoT); clearTimeout(waitT);
    };
  });
</script>

<svelte:window onfocus={shown} onblur={left} onkeydown={winKey} />

<div class="launcher" bind:this={root} role="dialog" aria-label="Orbithread quick search">
  <div class="in">
    <Icon name={locked ? 'lock' : lv.listening ? 'mic' : 'search'} size={20} />
    {#if locked && !change}
      <input bind:this={input} bind:value={pin} onkeydown={key} oninput={() => { if (note?.error && !waitUntil) setNote(null); }} type="password" inputmode="numeric"
        maxlength="16" autocomplete="off" spellcheck="false" aria-label="PIN" disabled={!!waitUntil || unlocking}
        aria-controls="lr-list" aria-activedescendant={pin ? undefined : lockRows.length ? `lo-lock-${lockSel}` : undefined}
        placeholder={unlocking ? 'Unlocking…' : 'Orbithread is locked · enter your PIN'} />
    {:else}
      <input bind:this={input} bind:value={pal.q} oninput={() => { lv.typed(); pal.typed(); if (note && !note.error) setNote(null); }} onkeydown={key} type="text" role="combobox"
        aria-expanded="true" aria-controls="lr-list" aria-autocomplete="list" readonly={session.view !== 'app'}
        aria-activedescendant={session.view === 'app' ? (pal.items.length ? `lo-${pal.sel}` : undefined) : locked ? `lo-lock-${lockSel}` : undefined}
        autocomplete="off" spellcheck="false" aria-label="Search Orbithread"
        placeholder={lv.listening ? lv.text || 'Listening… say what you want' : change ? 'Orbithread needs a new PIN' : pal.phone ? 'Search or run… lock laptop, call mom' : 'Search or run… lock laptop, timer 25 tea'} />
    {/if}
    {#if session.view === 'app' && (lv.can || lv.listening)}
      <button type="button" class="mic" class:on={lv.listening} aria-pressed={lv.listening} aria-label={lv.listening ? 'Stop listening' : 'Say it instead'}
        title={lv.listening ? 'Stop listening' : 'Say it instead'} onclick={mic}><Icon name="mic" size={18} /></button>
    {/if}
    <kbd>Esc</kbd>
  </div>
  {#if session.view === 'app' && pal.ask.open}
    <ClaudeAnswer a={pal.ask} lg bind:box={ansEl} />
  {:else if session.view === 'app'}
    <PaletteList {pal} id="lr-list" opt="lo" lg {busy} bind:list={listEl} onrun={runAt}
      empty={pal.q.trim() ? `Nothing matches “${pal.q.trim()}”.` : 'Try “set a timer for 25 minutes”, “lock my laptop”, “sleep desk in 30” or “clip”.'} />
  {:else if locked}
    <ul id="lr-list" role="listbox" aria-label="Unlock" class="one">
      {#each lockRows as row, i (row.id)}
        <!-- svelte-ignore a11y_click_events_have_key_events -->
        <li id="lo-lock-{i}" role="option" aria-selected={i === lockSel && !pin} aria-busy={(row.id === 'hello' && helloBusy) || undefined}
          onclick={() => { lockSel = i; lockRun(row); }} onpointermove={() => (lockSel = i)}>
          <span class="ic">{#if row.id === 'hello' && helloBusy}<span class="spin"></span>{:else}<Icon name={row.icon} size={18} />{/if}</span>
          <span class="t"><b>{row.label}</b><small>{row.sub}</small></span>
          {#if i === lockSel && !pin}<kbd>Enter</kbd>{/if}
        </li>
      {/each}
    </ul>
  {:else if session.view === 'dead'}
    <p class="msg" role="status">{session.deadMsg}</p>
  {/if}
  <p class="foot" class:err={note?.error} role="status" aria-live="polite">
    {#if note}
      {#if note.error}<Icon name="close" size={13} />{/if}
      <span class="nm" title={note.msg}>{note.msg}</span>
      {#if note.undo}<button type="button" class="btn sm press" onclick={undo} aria-keyshortcuts="Control+Z Meta+Z"><Icon name="undo" size={13} />Undo</button><kbd>{mod}</kbd><kbd>Z</kbd>{/if}
    {:else if session.view === 'app' && lv.listening}
      <span>Say what you want, no “Orbit” needed</span><span>Type to search instead</span><span><kbd>Esc</kbd> cancel</span>
    {:else if session.view === 'app' && pal.ask.open}
      <span>Type to ask something else</span><span><kbd>Esc</kbd> back</span>
    {:else if session.view === 'app'}
      <span><kbd>↑</kbd><kbd>↓</kbd> choose</span><span><kbd>Enter</kbd> run</span><span><kbd>Esc</kbd> close</span>
      <span class="r">{pal.clipQ != null ? 'Enter copies it · ' : pal.hint ? `${pal.hint} · ` : ''}{#if host.mac}<kbd>⇧</kbd><kbd>⌘</kbd><kbd>V</kbd>{:else}<kbd>Ctrl</kbd><kbd>Shift</kbd><kbd>V</kbd>{/if} {pal.clipQ != null ? 'back' : 'clips'}</span>
    {:else if locked && !change}
      <span><kbd>Enter</kbd> unlock</span><span><kbd>↑</kbd><kbd>↓</kbd> choose</span><span><kbd>Esc</kbd> close</span>
    {:else if session.view === 'dead'}
      <span><kbd>Enter</kbd> start again</span><span><kbd>Esc</kbd> close</span>
    {:else}
      <span>Orbithread</span>
    {/if}
  </p>
</div>

<style>
  /* the page is the box: no margin, no page scrollbars, the box colour to the window's (OS-rounded) edges */
  :global(html.launcher), :global(html.launcher body) { background: var(--raised); min-width: 0; min-height: 0; overflow: hidden; }
  /* at most the window the OS gave (it may clamp the reported height on a short screen): the list gives way */
  .launcher { display: flex; flex-direction: column; width: 100%; max-height: min(560px, 100vh); background: var(--raised); color: var(--text); }
  .launcher > :global(ul) { flex: 1 1 auto; min-height: 0; overflow: auto; }
  .in { display: flex; align-items: center; gap: 12px; height: 56px; padding: 0 16px 0 18px; color: var(--muted); flex: none; }
  .in input { flex: 1; min-width: 0; height: 100%; background: none; border: 0; outline: none; font-size: 18px; color: var(--text); }
  .in input::placeholder { color: var(--faint); }
  .in input[readonly] { cursor: default; }
  .in input[type='password'] { letter-spacing: .2em; }
  .in input[type='password']::placeholder { letter-spacing: normal; }
  .in + :global(ul), .in + .msg { border-top: 1px solid var(--line); }
  .one { list-style: none; padding: 6px 8px; }
  .one li { display: flex; align-items: center; gap: 12px; min-height: 48px; padding: 7px 10px; border-radius: 12px; cursor: pointer; }
  .one li[aria-selected='true'] { background: var(--raised-hover); }
  .one .ic { display: grid; place-items: center; width: 34px; height: 34px; border-radius: 10px; background: var(--surface); flex: none; }
  .one .t { flex: 1; display: grid; min-width: 0; }
  .one .t b { font-weight: 500; font-size: 15px; }
  .one .t small { color: var(--muted); font-size: var(--fs-meta); }
  .msg { padding: 14px 18px; color: var(--muted); font-size: 13px; flex: none; }
  .foot {
    display: flex; align-items: center; gap: 12px; height: 34px; padding: 0 14px; flex: none; border-top: 1px solid var(--line);
    color: var(--faint); font-size: 11px; white-space: nowrap; overflow: hidden;
  }
  .foot span { display: inline-flex; align-items: center; gap: 3px; }
  .foot .r { margin-left: auto; min-width: 0; }
  .foot .nm { display: block; flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; color: var(--muted); font-size: 12px; }
  .foot.err, .foot.err .nm { color: var(--bad); }
  .mic { display: grid; place-items: center; width: 32px; height: 32px; border: 0; border-radius: 10px; background: none; color: var(--muted); cursor: pointer; flex: none; }
  .mic:hover { background: var(--raised-hover); color: var(--text); }
  .mic.on { background: var(--accent); color: var(--accent-text); }
  .in:has(.mic.on) input::placeholder { color: var(--text); }
  .foot .btn.sm { min-height: 24px; padding: 0 8px; font-size: 12px; border-radius: 8px; }
</style>
