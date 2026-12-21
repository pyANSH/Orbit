<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Settings → Control screen (PROTOCOL 55), a page of its own in "This PC": pick a display (usually a small second
  // monitor), open the control screen there now, and whether it opens when Orbit starts; a drawing of the layout;
  // then the layout's options (55.2, lib/controllayout.ts) grouped: the clock, how agents alert (the edge light
  // and the sound per level, with a "Try it" that plays on the open screen), which blocks show in what order (wide
  // and tall displays), when it rests and what takes it over, and the whole layout as a file to export, edit and
  // import. Where the agent can't open the screen (GET /api/app/control "supported" false: no WebView2, not
  // Windows) the first rows say so; the layout can still be set. Every computer can show it in its own Orbit window
  // (full screen where it can: a Mac's or Linux's way to have it), and the desk clock (55.5) turns it into a clock
  // for a small display, dimmed in its night hours. Every change is saved whole (PUT layout) and the open screen
  // picks it up within two seconds.
  import { onMount } from 'svelte';
  import ControlPreview from './ControlPreview.svelte';
  import MusicSettings from './MusicSettings.svelte';
  import Icon from './Icon.svelte';
  import { closeControl, displayName, getControl, openControl, pickDefault, putControl, sizeLabel, tryControl, type ControlView } from '../lib/control';
  import {
    BLOCKS, BLOCK_HELP, BLOCK_NAMES, CLOCK_NAMES, CLOCK_STYLES, FILM_MODES, FILM_NAMES, IDLE_CHOICES,
    LEVELS, LEVEL_HELP, LEVEL_NAMES, blockOn, exportLayout, moveBlock, movePortrait, normLayout, parseLayout, portraitOrder,
    toggleBlock, windowLook, type Block, type Layout, type Level,
  } from '../lib/controllayout';
  import { LEVEL_COLORS, LEVEL_ICONS } from '../lib/controlalert';
  import { openDeskHere } from '../lib/control.svelte';
  import { closeSheet, toast } from '../lib/ui.svelte';

  let v = $state<ControlView | null>(null), pick = $state(''), busy = $state(false), loaded = $state(false);
  async function load() {
    try { v = await getControl(); if (!pick || !v.displays.some((d) => d.id === pick)) pick = pickDefault(v); } catch { /* an older agent: no rows */ }
    loaded = true;
  }
  onMount(() => {
    load();
    const i = setInterval(() => { if (document.visibilityState === 'visible') load(); }, 5000); // displays come and go
    return () => clearInterval(i);
  });
  const can = $derived(!!v?.supported);
  const chosen = $derived(v?.displays.find((d) => d.id === pick));
  async function step(f: () => Promise<unknown>, msg: string) {
    busy = true;
    try { await f(); if (msg) toast(msg); } catch (e) { toast((e as Error).message, { error: true }); } finally { busy = false; load(); }
  }
  const choose = (id: string) => {
    pick = id;
    const d = v?.displays.find((x) => x.id === id);
    if (d && (v?.open || v?.enabled)) step(() => putControl({ monitor: d.id, label: sizeLabel(d) }), 'Control screen display changed');
  };
  const openNow = () => chosen && step(() => openControl(chosen), '');
  const closeNow = () => step(() => closeControl(), 'Control screen closed');
  const setStartup = (on: boolean) => step(async () => {
    if (on && chosen && v?.monitor !== chosen.id) await putControl({ monitor: chosen.id, label: sizeLabel(chosen) });
    await putControl({ enabled: on });
  }, on ? 'The control screen opens when Orbithread starts' : 'The control screen no longer opens by itself');

  // ---- the layout (PROTOCOL 55.2): always PUT whole; the page shows the change at once ----
  let draft = $state<Layout | null>(null);
  const layout = $derived(draft || normLayout(v?.layout));
  $effect(() => { void v; draft = null; }); // what the agent has wins once it answers
  function save(l: Layout, msg = '') { draft = l; step(() => putControl({ layout: l }), msg); }
  const setIdle = (after: number) => save({ ...layout, idle: { after } });
  const idleOther = $derived(IDLE_CHOICES.some(([n]) => n === layout.idle.after) ? 0 : layout.idle.after);
  const setClock = (c: Partial<Layout['clock']>) => save({ ...layout, clock: { ...layout.clock, ...c } });
  const setEdge = (lv: Level, on: boolean) => save({ ...layout, alerts: { ...layout.alerts, edge: { ...layout.alerts.edge, [lv]: on } } });
  const setSound = (lv: Level, on: boolean) => save({ ...layout, alerts: { ...layout.alerts, sound: { ...layout.alerts.sound, [lv]: on } } });
  const lvColor = (l: Level) => LEVEL_COLORS[l].dark;
  async function tryIt(l: Level) {
    try { await tryControl(l); toast(`${LEVEL_NAMES[l]}: playing on the control screen`); } catch (e) { toast((e as Error).message, { error: true }); }
  }

  // blocks: what shows (landscape) in what order, and the portrait order
  const shown = $derived(layout.columns.flatMap((c, i) => c.blocks.map((b) => ({ b, col: i }))));
  const hidden = $derived(BLOCKS.filter((b) => !blockOn(layout, b)));
  const portrait = $derived(portraitOrder(layout));
  const onlyOne = $derived(shown.length <= 1);

  const MAX_FILE = 64 << 10;
  let fileIn = $state<HTMLInputElement>(), fileErr = $state('');
  async function importFile(f: File | undefined) {
    if (!f) return;
    fileErr = '';
    if (f.size > MAX_FILE) { fileErr = 'This file is too large for a layout (64 KB at most)'; return; }
    let text: string;
    try { text = await f.text(); } catch { fileErr = 'Couldn’t read this file'; return; }
    const r = parseLayout(text);
    if (!r.layout) { fileErr = r.error; return; }
    save(r.layout, 'Control screen layout imported');
  }
  // exportFile: the layout as a download, as the cameras' snapshots are saved (HomeCameraView.svelte)
  function exportFile() {
    const u = URL.createObjectURL(new Blob([exportLayout(layout)], { type: 'application/json' })), a = document.createElement('a');
    a.href = u; a.download = 'orbit-control-layout.json';
    document.body.append(a); a.click(); a.remove();
    setTimeout(() => URL.revokeObjectURL(u), 30000);
    toast(`Layout saved · ${a.download}`);
  }
  // the desk clock (55.5): on or off, and its night hours (the same hour twice: never)
  const setDesk = (d: Partial<Layout['desk']>) => save({ ...layout, desk: { ...layout.desk, ...d } });
  // show it here: Settings closes and this window becomes the control screen (full screen where it can)
  function showHere() { closeSheet(); openDeskHere(); }
  const resetLayout = () => { fileErr = ''; draft = null; step(() => putControl({ layout: null }), 'The control screen has its first layout again'); };
</script>

{#if v || loaded}
  <h3 class="label" id="s-control">Where it shows</h3>
  <div class="group">
    {#if !v}
      <div class="row" id="s-control-display"><Icon name="monitor" /><span class="grow">Can’t reach the control screen<small>Orbithread didn’t answer. Try again in a moment.</small></span></div>
    {:else if !can}
      <div class="row" id="s-control-display"><Icon name="monitor" /><span class="grow">No window of its own here<small>A control screen on a display you pick needs Windows with Microsoft Edge WebView2. Here it shows in this window instead, full screen.</small></span></div>
    {:else}
      <div class="row" id="s-control-display"><Icon name="monitor" /><label class="grow" for="ctl-pick">Display<small>A monitor for your AI agents and everything one tap away, full screen on a small second display: who needs you, shortcuts, music, your home, phones and notifications. Hold its close button for a second to close it.</small></label>
        <select id="ctl-pick" class="input" value={pick} disabled={busy || !v.displays.length} onchange={(e) => choose(e.currentTarget.value)}>
          {#if !pick}<option value="">Choose a display</option>{/if}
          {#each v.displays as d, i (d.id)}<option value={d.id}>{displayName(d, i)}</option>{/each}
          {#if v.monitor && !v.present}<option value={v.monitor} disabled>{v.label || 'A display'} · not connected</option>{/if}
        </select>
      </div>
      <div class="row" id="s-control-open"><span class="grow">{v.open ? 'Open' : 'Closed'}<small>{chosen?.primary ? 'This is your main display: the control screen will cover all of it.' : v.open && v.monitor && !v.present ? 'Its display isn’t connected. It comes back when the display does.' : 'It stays above other windows and never takes the keyboard from the app you’re typing in.'}</small></span>
        {#if v.open}<button type="button" class="btn press" disabled={busy} onclick={closeNow}>Close</button>
        {:else}<button type="button" class="btn primary press" disabled={busy || !chosen} onclick={openNow}>Open now</button>{/if}
      </div>
      <div class="row" id="s-control-startup"><span class="grow">Open when Orbithread starts</span>
        <button type="button" class="switch" role="switch" aria-checked={v.enabled} aria-label="Open the control screen when Orbithread starts" disabled={busy || (!v.enabled && !chosen)}
          onclick={() => setStartup(!v!.enabled)}></button></div>
      {#if typeof v.onTop === 'boolean'}<!-- an agent that can keep it behind or in front; its look goes with it -->
        <div class="row" id="s-control-window"><span class="grow">Always on top<small>{v.onTop ? 'In front of your other windows, on black.' : 'Behind your other windows, see-through, on the desktop.'}</small></span>
          <button type="button" class="switch" role="switch" aria-checked={v.onTop} aria-label="Control screen always on top" disabled={busy} onclick={() => { const on = !v!.onTop; step(() => putControl({ onTop: on }), on ? 'The control screen stays on top' : 'The control screen sits behind your windows'); }}></button></div>
      {/if}
    {/if}
    <div class="row" id="s-control-here"><Icon name="expand" /><span class="grow">Show it in this window<small>Full screen in this Orbithread window, for a laptop or a spare screen. Esc or a hold on its close button brings you back.</small></span>
      <button type="button" class="btn press" onclick={showHere}>Show here</button></div>
    <div class="pvrow" id="s-control-preview"><ControlPreview layout={windowLook(layout, v?.onTop)} /></div>
  </div>

  <h3 class="label">Desk clock</h3>
  <div class="group">
    <div class="row" id="s-control-desk"><Icon name="clock" /><span class="grow">Desk clock<small>The clock fills the screen, with the date, your next event, what’s playing and your agents around it. A tap brings the controls. A display under 800 × 480 shows it either way.</small></span>
      <button type="button" class="switch" role="switch" aria-checked={layout.desk.on} aria-label="Desk clock" disabled={busy} onclick={() => setDesk({ on: !layout.desk.on })}></button></div>
  </div>

  <MusicSettings />

  <h3 class="label">Clock</h3>
  <div class="group">
    <div class="row wrap" id="s-control-clock"><Icon name="clock" /><label class="grow" for="ctl-clock">Clock<small>Seconds, a 12- or 24-hour clock, and its face.</small></label>
      <div class="ctlrow">
        <select id="ctl-clock" class="input" value={layout.clock.style} disabled={busy} onchange={(e) => setClock({ style: e.currentTarget.value as Layout['clock']['style'] })}>
          {#each CLOCK_STYLES as s (s)}<option value={s}>{CLOCK_NAMES[s]}</option>{/each}
        </select>
        <div class="seg" role="group" aria-label="12 or 24 hours">
          <button type="button" aria-pressed={layout.clock.hour12 === null} onclick={() => setClock({ hour12: null })}>Auto</button>
          <button type="button" aria-pressed={layout.clock.hour12 === true} onclick={() => setClock({ hour12: true })}>12 h</button>
          <button type="button" aria-pressed={layout.clock.hour12 === false} onclick={() => setClock({ hour12: false })}>24 h</button>
        </div>
        <label class="inl"><button type="button" class="switch" role="switch" aria-checked={layout.clock.seconds} aria-label="Show seconds" disabled={busy} onclick={() => setClock({ seconds: !layout.clock.seconds })}></button>Seconds</label>
      </div>
    </div>
  </div>

  <h3 class="label">Agents and alerts</h3>
  <div class="group">
    <div class="row col" id="s-control-alerts"><span class="grow">How agents get your attention<small>The edges of the screen light up in the level’s colour and rhythm, and a short sound plays, until you tap the screen. Each level names its agent on the screen.</small></span>
      <div class="levels" role="table" aria-label="Alerts per level">
        <div class="lh" role="row"><span role="columnheader">Level</span><span role="columnheader">Edge light</span><span role="columnheader">Sound</span><span role="columnheader"><span class="vh">Try it</span></span></div>
        {#each LEVELS as l (l)}
          <div class="lr" role="row">
            <span class="ln" role="cell"><span class="lg" style:--lc={lvColor(l)} aria-hidden="true"><Icon name={LEVEL_ICONS[l]} size={14} /></span><span><b>{LEVEL_NAMES[l]}</b><small>{LEVEL_HELP[l]}</small></span></span>
            <span role="cell"><button type="button" class="switch" role="switch" aria-checked={layout.alerts.edge[l]} aria-label={`Edge light for ${LEVEL_NAMES[l]}`} disabled={busy} onclick={() => setEdge(l, !layout.alerts.edge[l])}></button></span>
            <span role="cell"><button type="button" class="switch" role="switch" aria-checked={layout.alerts.sound[l]} aria-label={`Sound for ${LEVEL_NAMES[l]}`} disabled={busy} onclick={() => setSound(l, !layout.alerts.sound[l])}></button></span>
            <span role="cell"><button type="button" class="btn sm press" disabled={!v?.open} title={v?.open ? undefined : 'Open the control screen to try it'} onclick={() => tryIt(l)}><Icon name="play" size={13} />Try it</button></span>
          </div>
        {/each}
      </div>
      {#if !v?.open}<small class="note">Try it plays on the open control screen.</small>{/if}
    </div>
    <div class="row" id="s-control-film"><Icon name="film" /><label class="grow" for="ctl-film">Film mode<small>Only urgent alerts make a sound, and the edges are dimmer. Do Not Disturb does the same.</small></label>
      <select id="ctl-film" class="input" value={layout.alerts.film} disabled={busy} onchange={(e) => save({ ...layout, alerts: { ...layout.alerts, film: e.currentTarget.value as Layout['alerts']['film'] } })}>
        {#each FILM_MODES as f (f)}<option value={f}>{FILM_NAMES[f]}</option>{/each}
      </select>
    </div>
  </div>

  <h3 class="label">Blocks</h3>
  <div class="group">
    <div class="row col" id="s-control-blocks"><span class="grow">On a wide display<small>Top to bottom, column by column. Moving a block past the top or foot of its column takes it to the next one.</small></span>
      <ol class="blist">
        {#each shown as s, i (s.b)}
          <li>
            <span class="bn"><b>{BLOCK_NAMES[s.b]}</b><small>Column {s.col + 1} · {BLOCK_HELP[s.b]}</small></span>
            <button type="button" class="btn sm ghost press" aria-label={`Move ${BLOCK_NAMES[s.b]} up`} disabled={busy || i === 0} onclick={() => save(moveBlock(layout, s.b, -1))}><Icon name="chevron_up" size={15} /></button>
            <button type="button" class="btn sm ghost press" aria-label={`Move ${BLOCK_NAMES[s.b]} down`} disabled={busy || i === shown.length - 1} onclick={() => save(moveBlock(layout, s.b, 1))}><Icon name="chevron_down" size={15} /></button>
            <button type="button" class="switch" role="switch" aria-checked="true" aria-label={`Show ${BLOCK_NAMES[s.b]}`} disabled={busy || onlyOne} onclick={() => save(toggleBlock(layout, s.b, false))}></button>
          </li>
        {/each}
        {#each hidden as b (b)}
          <li class="off">
            <span class="bn"><b>{BLOCK_NAMES[b]}</b><small>Hidden · {BLOCK_HELP[b]}</small></span>
            <button type="button" class="switch" role="switch" aria-checked="false" aria-label={`Show ${BLOCK_NAMES[b]}`} disabled={busy} onclick={() => save(toggleBlock(layout, b, true))}></button>
          </li>
        {/each}
      </ol>
    </div>
    <div class="row col" id="s-control-portrait"><span class="grow">On a display taller than wide<small>{layout.portrait.length ? 'Your own order, top to bottom.' : 'Arranged by itself: the agents first, the lists last.'} What doesn’t fit gives way from the bottom of this list.</small></span>
      <ol class="blist">
        {#each portrait as b, i (b)}
          <li>
            <span class="bn"><b>{BLOCK_NAMES[b]}</b></span>
            <button type="button" class="btn sm ghost press" aria-label={`Move ${BLOCK_NAMES[b]} up on a tall display`} disabled={busy || i === 0} onclick={() => save(movePortrait(layout, b, -1))}><Icon name="chevron_up" size={15} /></button>
            <button type="button" class="btn sm ghost press" aria-label={`Move ${BLOCK_NAMES[b]} down on a tall display`} disabled={busy || i === portrait.length - 1} onclick={() => save(movePortrait(layout, b, 1))}><Icon name="chevron_down" size={15} /></button>
          </li>
        {/each}
      </ol>
      {#if layout.portrait.length}<button type="button" class="btn sm press auto" disabled={busy} onclick={() => save({ ...layout, portrait: [] })}><Icon name="undo" size={14} />Arrange by itself</button>{/if}
    </div>
  </div>

  <h3 class="label">Rest and full screen</h3>
  <div class="group">
    <div class="row" id="s-control-idle"><Icon name="clock" /><label class="grow" for="ctl-idle">Clock only when not used<small>Agents that work or wait still show as a row of dots under it. Moving the pointer over it or a tap brings everything back.</small></label>
      <select id="ctl-idle" class="input" value={String(layout.idle.after)} disabled={busy} onchange={(e) => setIdle(Number(e.currentTarget.value))}>
        {#each IDLE_CHOICES as [n, label] (n)}<option value={String(n)}>{label}</option>{/each}
        {#if idleOther}<option value={String(idleOther)}>After {idleOther} seconds</option>{/if}
      </select>
    </div>
    <div class="row col" id="s-control-takeover"><span class="grow">Take the whole screen for<small>They show in the middle of the screen until answered or put away.</small></span>
      <div class="tks">
        {#each [['calls', 'Phone calls'], ['agents', 'Agents’ questions and alerts'], ['notifications', 'New notifications']] as const as [k, name] (k)}
          <label class="inl"><button type="button" class="switch" role="switch" aria-checked={layout.takeover[k]} aria-label={name} disabled={busy}
            onclick={() => save({ ...layout, takeover: { ...layout.takeover, [k]: !layout.takeover[k] } })}></button>{name}</label>
        {/each}
      </div>
    </div>
  </div>

  <h3 class="label">Layout file</h3>
  <div class="group">
    <div class="row" id="s-control-layout"><Icon name="file" /><span class="grow">Export or import<small>Everything above and single colours live in one JSON file: export it, edit it, import it here or on another PC. The open screen updates by itself.</small>
        {#if fileErr}<small class="err" role="alert">{fileErr}</small>{/if}</span>
      <div class="btns">
        <button type="button" class="btn sm press" disabled={busy} onclick={() => fileIn?.click()}><Icon name="upload" size={14} />Import…</button>
        <button type="button" class="btn sm press" disabled={busy} onclick={exportFile}><Icon name="download" size={14} />Export</button>
        <button type="button" class="btn sm press" disabled={busy || !v?.layout} onclick={resetLayout}><Icon name="undo" size={14} />Reset</button>
      </div>
      <input type="file" accept=".json,application/json" hidden bind:this={fileIn} onchange={(e) => { importFile(e.currentTarget.files?.[0]); e.currentTarget.value = ''; }} />
    </div>
  </div>
{/if}

<style>
  .btns { display: flex; gap: 6px; flex-wrap: wrap; }
  .row.col { display: grid; gap: 10px; } /* a column flex row that wraps (.st .row) grows its lines very tall */
  .row.wrap { flex-wrap: wrap; }
  .pvrow { border-top: 1px solid var(--line); }
  .ctlrow { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; }
  .inl { display: inline-flex; align-items: center; gap: 8px; font-size: 13px; color: var(--muted); }
  .note { color: var(--faint); font-size: 12px; }
  .vh { position: absolute; width: 1px; height: 1px; overflow: hidden; clip-path: inset(50%); }

  .levels { display: grid; gap: 2px; }
  .lh, .lr { display: grid; grid-template-columns: minmax(0, 1fr) 76px 60px 84px; align-items: center; gap: 10px; }
  .lh { font-size: 11px; color: var(--faint); padding: 0 2px; }
  .lr { padding: 6px 2px; border-top: 1px solid var(--line); }
  .ln { display: flex; align-items: center; gap: 10px; min-width: 0; }
  .ln > span:last-child { display: grid; min-width: 0; }
  .ln small { color: var(--muted); font-size: 12px; }
  .lg { display: grid; place-items: center; flex: none; width: 24px; height: 24px; border-radius: 50%; background: var(--lc); color: #0b0b0d; }

  .blist { list-style: none; margin: 0; padding: 0; display: grid; gap: 2px; }
  .blist li { display: flex; align-items: center; gap: 6px; padding: 6px 2px; border-top: 1px solid var(--line); }
  .blist li.off .bn b { color: var(--muted); }
  .bn { flex: 1; min-width: 0; display: grid; }
  .bn small { color: var(--faint); font-size: 12px; }
  .blist .switch { margin-left: 6px; }
  .auto { justify-self: start; }
  .tks { display: flex; flex-wrap: wrap; gap: 10px 18px; }
</style>
