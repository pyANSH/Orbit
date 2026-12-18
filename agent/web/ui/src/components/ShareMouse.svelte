<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Settings → Features → Shared mouse and keyboard (SHARE-CONTRACT 2): this PC's screens drawn to scale with the
  // owner's other PCs and Android phones beside them, where the mouse carries on when it leaves the screen there.
  // A device is dragged (mouse or touch) along a side of a screen or to another side, and always lands on a spot the
  // agent accepts (lib/sharemouse.ts landing: the free spot nearest the pointer); the dashed outline shows where while
  // dragging, and dropping saves. Without a mouse: a device on the drawing takes focus and the arrow keys move it along
  // its side (Shift: bigger steps), Delete takes it off; each device's "Side" choice in the list does what a drag does.
  // Devices not placed are listed with Place (the first free spot) and can be dragged onto the drawing.
  // Every system that can share ("can": Windows, macOS, Linux) shows the arrangement (SHAREX-CONTRACT 3). What the
  // person must allow first ("needs": a Mac's Accessibility and Input Monitoring, Linux's input devices…) is at the
  // top, each with Open settings (the agent opens the system page) or its command with Copy; the page refetches on
  // focus, so coming back from the settings clears it. Until then the mouse stays here. "how": "keys" (Linux on
  // Wayland) says Ctrl+Alt and an arrow key instead of pushing the mouse off the side. On a system that can't share
  // at all ("can" false) only the "accept" row shows.
  // A phone's row also carries how this PC controls it (the Orbit app or Wireless debugging, PhoneControl.svelte,
  // CTRL-CONTRACT 3), and its "setup" line says which of the two needs setting up ("why").
  // There's no limit on how many devices are placed: only room beside the screens.
  // The arithmetic is lib/sharemouse.ts; the live state lib/sharemouse.svelte.ts.
  import { onMount } from 'svelte';
  import Icon from './Icon.svelte';
  import PhoneControl from './PhoneControl.svelte';
  import { DIFF, stateOf } from '../lib/phonecontrol';
  import { pc, watchPhoneControl } from '../lib/phonecontrol.svelte';
  import { dragDone, fixNeed, loadShare, setDevices, setOption, sm } from '../lib/sharemouse.svelte';
  import { host } from '../lib/session.svelte';
  import { toast } from '../lib/ui.svelte';
  import {
    SIDE_WORD, backKeys, jumpKeys, capRect, deviceLabel, fitCaps, stateWords, firstFree, fromPx, landing, nudge, placeAt, screenOf, sides, tileRect, toPx, vertical, view, whereWords, withPlace,
    type Edge, type Place, type Point, type Rect, type ShareDevice, type View,
  } from '../lib/sharemouse';
  import { openSheet, reduced } from '../lib/ui.svelte';

  onMount(() => {
    loadShare();
    const again = () => { if (document.visibilityState === 'visible') loadShare(); };
    addEventListener('focus', again);
    document.addEventListener('visibilitychange', again);
    const unwatch = watchPhoneControl();
    return () => { removeEventListener('focus', again); document.removeEventListener('visibilitychange', again); unwatch(); };
  });
  // the agent's "sharemouse" event
  let seenTick = sm.tick;
  $effect(() => { if (sm.tick !== seenTick) { seenTick = sm.tick; loadShare(); } });

  const share = $derived(sm.share);
  let boxW = $state(0), box = $state<HTMLElement>();
  const maxH = $derived(boxW < 600 ? 320 : 420);
  // the drawing's scale; kept while a device is dragged so the drawing doesn't move under the pointer
  let frozen = $state<View | null>(null);
  const v = $derived(frozen ?? (share ? view(share, boxW, maxH) : null));
  const ox = $derived(v ? Math.max(0, (boxW - v.w) / 2) : 0); // the drawing is centred in the box
  const many = $derived((share?.screens.length || 0) > 1);
  const placed = $derived(share ? share.devices.filter((d) => d.place && screenOf(share, d.place.screen)) : []);
  const listed = $derived(share ? [...placed, ...share.devices.filter((d) => !placed.includes(d))] : []);
  // a phone's way of control, when the agent offers the choice
  const ctlOf = (d: ShareDevice) => (d.kind === 'phone' && pc.known ? pc.list.find((p) => p.id === d.id) : undefined);
  const anyCtl = $derived(listed.some((d) => !!ctlOf(d)));
  const besideWord = $derived(many ? 'your screens' : 'your screen');

  const px = (r: Rect) => toPx(v!, r);
  const rectOf = (d: ShareDevice, p: Place) => tileRect(screenOf(share!, p.screen)!, p.edge, p.at, d.tile);
  const style = (r: Rect) => `left:${ox + r.x}px;top:${r.y}px;width:${r.w}px;height:${r.h}px`;
  // a device drawn big enough carries its name; a small one only its icon, with its name beside it on the screen
  const roomy = (r: Rect) => r.w >= 72 && r.h >= 44;
  // the names of small devices that fit beside them (lib/sharemouse.ts fitCaps): not over each other, a screen's label
  // ("1 This PC", "This Mac") or another device; the others are in the list and say their name on hover
  const capsShown = $derived.by(() => {
    if (!share || !v || v.scale <= 0) return new Set<string>();
    const tiles = placed.map((d) => ({ d, r: px(rectOf(d, d.place!)) }));
    const labels = share.screens.map((s) => { const r = px(s); return { x: r.x + 5, y: r.y + 3, w: many ? 70 : 52, h: 18 }; });
    const caps = tiles.filter((t) => !roomy(t.r)).map((t) => ({ id: t.d.id, r: capRect(t.r, t.d.place!.edge, t.d.name, share.now === t.d.id) }));
    return fitCaps(caps, [...labels, ...tiles.map((t) => t.r)]);
  });
  const icon = (d: ShareDevice) => (d.kind === 'phone' ? 'phone' : d.os === 'mac' || d.os === 'darwin' ? 'laptop' : 'pc');

  // ---- dragging ----
  interface Drag { id: string; from: 'tile' | 'list'; dx: number; dy: number; c: Point | null; land: Place | null; x0: number; y0: number; moved: boolean; over: boolean; cx: number; cy: number }
  let drag = $state<Drag | null>(null);
  const toDesk = (e: PointerEvent): Point | null => {
    if (!box || !v) return null;
    const b = box.getBoundingClientRect();
    return fromPx(v, { x: e.clientX - b.left - ox, y: e.clientY - b.top });
  };
  const near = (e: PointerEvent) => {
    if (!box) return false;
    const b = box.getBoundingClientRect(), m = 24;
    return e.clientX >= b.left - m && e.clientX <= b.right + m && e.clientY >= b.top - m && e.clientY <= b.bottom + m;
  };
  function down(e: PointerEvent, d: ShareDevice, from: 'tile' | 'list') {
    if (e.button !== 0 || !share || !v) return;
    let dx = 0, dy = 0;
    if (from === 'tile' && d.place) {
      e.preventDefault(); // no text selection
      const p = toDesk(e), r = rectOf(d, d.place);
      if (p) { dx = p.x - (r.x + r.w / 2); dy = p.y - (r.y + r.h / 2); }
    }
    (e.currentTarget as HTMLElement).setPointerCapture(e.pointerId);
    sm.dragging = true;
    drag = { id: d.id, from, dx, dy, c: null, land: null, x0: e.clientX, y0: e.clientY, moved: false, over: from === 'tile', cx: e.clientX, cy: e.clientY };
  }
  function move(e: PointerEvent) {
    if (!drag || !share) return;
    drag.cx = e.clientX; drag.cy = e.clientY;
    if (!drag.moved && Math.hypot(e.clientX - drag.x0, e.clientY - drag.y0) < 4) return;
    if (!drag.moved && v) {
      // the drawing makes room for this device on every side, in the same height so the page below doesn't move
      const d = share.devices.find((x) => x.id === drag!.id);
      if (d) frozen = view(share, boxW, Math.max(1, v.h), d.tile);
    }
    drag.moved = true;
    const p = toDesk(e);
    drag.over = drag.from === 'tile' || near(e);
    if (!p || !drag.over) { drag.c = null; drag.land = null; return; }
    drag.c = { x: p.x - drag.dx, y: p.y - drag.dy };
    drag.land = landing(share, drag.id, drag.c);
  }
  function up() {
    const g = drag;
    if (!g) return;
    drag = null;
    if (g.moved && g.land && sm.share) setDevices(withPlace(sm.share.devices, g.id, g.land));
    frozen = null;
    dragDone();
    if (!g.moved && g.from === 'tile') tileEls[g.id]?.focus();
  }
  function cancel() {
    if (!drag) return;
    drag = null;
    frozen = null;
    dragDone();
  }

  // ---- without a mouse ----
  let tileEls = $state<Record<string, HTMLElement>>({});
  function key(e: KeyboardEvent, d: ShareDevice) {
    if (!share || !d.place) return;
    if (e.key === 'Escape' && drag) { e.preventDefault(); e.stopPropagation(); cancel(); return; }
    if (e.key === 'Delete' || e.key === 'Backspace') { e.preventDefault(); remove(d); return; }
    const vert = vertical(d.place.edge);
    const dir = vert ? (e.key === 'ArrowUp' ? -1 : e.key === 'ArrowDown' ? 1 : 0) : (e.key === 'ArrowLeft' ? -1 : e.key === 'ArrowRight' ? 1 : 0);
    if (!dir) return;
    e.preventDefault();
    const p = nudge(share, d.id, dir, e.shiftKey);
    if (p && p.at !== d.place.at) setDevices(withPlace(share.devices, d.id, p), true);
  }
  function place(d: ShareDevice) {
    if (!share) return;
    const p = firstFree(share, d.id);
    if (p) setDevices(withPlace(share.devices, d.id, p));
  }
  function remove(d: ShareDevice) {
    if (!share) return;
    setDevices(withPlace(share.devices, d.id, null));
  }
  function side(d: ShareDevice, val: string) {
    if (!share || !val) return;
    const [s, e] = val.split(':');
    const p = placeAt(share, d.id, Number(s), e as Edge);
    if (p) setDevices(withPlace(share.devices, d.id, p));
  }
  const sideVal = (p?: Place) => (p ? `${p.screen}:${p.edge}` : '');
  const sideText = (screen: number, e: Edge) => (many ? `Screen ${screen + 1}, ${SIDE_WORD[e].toLowerCase()}` : SIDE_WORD[e]);
  const roomFor = $derived(share ? Object.fromEntries(share.devices.map((d) => [d.id, !!firstFree(share, d.id)])) : {} as Record<string, boolean>);
  // a device dragged from the list follows the pointer (one on the drawing is drawn there itself)
  // ---- what to allow first ----
  let opening = $state('');
  async function openFix(id: string) {
    opening = id;
    try { await fixNeed(id); } finally { opening = ''; }
  }
  const copy = (v: string) => navigator.clipboard.writeText(v).then(() => toast('Copied. Paste it in a terminal.'), () => toast('Couldn’t copy. Select the command and copy it by hand.', { error: true }));
  const ghost = $derived(drag && drag.from === 'list' && drag.moved && share ? share.devices.find((x) => x.id === drag!.id) : undefined);
</script>

<svelte:window onpointermove={move} onpointerup={up} onpointercancel={cancel} />

{#if !share}
  {#if sm.err}<p class="err" role="alert">{sm.err}</p>{:else}<p class="hint">Loading…</p>{/if}
{:else if !share.can}
  <div class="group">
    <div class="row" id="s-share-arrange"><Icon name="mouse" /><span class="grow">{host.Here} can’t share its own mouse and keyboard.
      <small>Your other PCs can still use their mouse and keyboard here.</small></span></div>
  </div>
  {@render accept()}
{:else}
  {#if share.needs.length}
    <h3 class="label" id="s-share-needs">First, allow Orbit</h3>
    <p class="hint sub">Until then the mouse stays on {host.here}. This page updates when you come back.</p>
    <div class="group needs">
      {#each share.needs as n (n.id)}
        <div class="row need"><Icon name={n.action === 'copy' ? 'terminal' : 'shield'} /><span class="grow">{n.text}
          {#if n.action === 'copy' && n.command}
            <span class="cmd"><code class="mono">{n.command}</code><button type="button" class="btn sm press" aria-label="Copy the command" onclick={() => copy(n.command!)}><Icon name="copy" size={14} />Copy</button></span>
          {/if}</span>
          {#if n.action === 'open'}<button type="button" class="btn sm press" disabled={opening === n.id} onclick={() => openFix(n.id)}><Icon name="external" size={14} />Open settings</button>{/if}
        </div>
      {/each}
    </div>
  {/if}

  <div class="group">
    <div class="row" id="s-share-how"><Icon name="mouse" /><span class="grow">
      {#if share.how === 'keys'}Press {#each jumpKeys(share.back) as k, i (i)}{#if i}+{/if}<kbd>{k}</kbd>{/each} and an arrow key to move the mouse to the device on that side
        <small>This desktop doesn’t let Orbit see the mouse reach the side of the screen, so the keys take it over.</small>
      {:else}Push the mouse against the side where a device is, and it carries on there
        <small>Not in a corner or with a button held. The keyboard goes with it.</small>
      {/if}</span></div>
    <div class="row" id="s-share-back"><Icon name="keyboard" /><span class="grow">To bring the mouse back to {host.here}, press {#each backKeys(share.back) as k, i (i)}{#if i}+{/if}<kbd>{k}</kbd>{/each}
      <small>It works at any time, wherever the mouse is.</small></span></div>
  </div>

  <h3 class="label" id="s-share-arrange">Where your devices are</h3>
  <p class="hint sub">{share.devices.length ? 'Drag your devices to where they are around your screen.' : 'Your screen, as Orbit sees it.'}</p>
  <div class="arr" class:dragging={!!drag?.moved} bind:this={box} bind:clientWidth={boxW} style:height={v ? `${v.h}px` : '0'}>
    {#if v && v.scale > 0}
      {#each share.screens as s (s.index)}
        {@const r = px(s)}
        <div class="scr" class:primary={s.primary} class:anim={!reduced()} style={style(r)} aria-hidden="true">
          <span class="sn">{#if many}<b>{s.index + 1}</b>{/if}<span>{host.Here}</span></span>
        </div>
      {/each}
      {#if drag?.land}
        {@const d = share.devices.find((x) => x.id === drag!.id)}
        {#if d}<div class="land" style={style(px(rectOf(d, drag.land)))} aria-hidden="true"></div>{/if}
      {/if}
      {#each placed as d (d.id)}
        {@const moving = drag?.id === d.id && drag.moved && !!drag.c}
        {@const r = moving ? px({ x: drag!.c!.x - d.tile.w / 2, y: drag!.c!.y - d.tile.h / 2, w: d.tile.w, h: d.tile.h }) : px(rectOf(d, d.place!))}
        {@const big = roomy(r)}
        {@const here = share.now === d.id}
        <div class="tile" class:quiet={d.state !== 'ready'} class:here class:moving class:anim={!moving && !reduced()} style={style(r)}
          role="button" tabindex="0" title={big ? undefined : d.name} aria-label={deviceLabel(share, d, host.here)} aria-describedby="sm-keys" bind:this={tileEls[d.id]}
          onpointerdown={(e) => down(e, d, 'tile')} onkeydown={(e) => key(e, d)}>
          <Icon name={icon(d)} size={big ? 18 : Math.max(10, Math.min(16, Math.floor(Math.min(r.w, r.h) - 6)))} />
          {#if big}
            <span class="tn">{d.name}</span>
            {#if here}<span class="ts now">The mouse is here</span>{:else if d.state !== 'ready'}<span class="ts">{stateWords(d).short}</span>{/if}
            <button type="button" class="x press" aria-label={`Remove ${d.name}`} title="Remove" tabindex="-1" onpointerdown={(e) => e.stopPropagation()} onclick={() => remove(d)}><Icon name="close" size={12} /></button>
          {/if}
        </div>
        {#if !big && !moving && capsShown.has(d.id)}
          <span class="cap {d.place!.edge}" class:here style={`left:${ox + r.x + (d.place!.edge === 'left' ? r.w + 4 : d.place!.edge === 'right' ? -4 : r.w / 2)}px;top:${r.y + (d.place!.edge === 'top' ? r.h + 4 : d.place!.edge === 'bottom' ? -4 : r.h / 2)}px`} aria-hidden="true">
            {d.name}{#if here}<em>The mouse is here</em>{/if}
          </span>
        {/if}
      {/each}
    {/if}
  </div>
  <p class="sr" id="sm-keys">Arrow keys move it along its side, Shift for bigger steps. Delete takes it off.</p>
  {#if ghost}
    {@const r = px({ x: 0, y: 0, w: ghost.tile.w, h: ghost.tile.h })}
    <div class="ghost" style={`left:${drag!.cx - r.w / 2}px;top:${drag!.cy - r.h / 2}px;width:${r.w}px;height:${r.h}px`} aria-hidden="true"><Icon name={icon(ghost)} size={14} /></div>
  {/if}

  {#if !share.devices.length}
    <div class="group">
      <div class="row"><Icon name="phone" /><span class="grow">Nothing to place yet
        <small>Add an Android phone or another PC with Orbit, and it shows up here to place beside your screen.</small></span>
        <button type="button" class="btn sm press" onclick={() => openSheet('onboarding', 'phone')}><Icon name="plus" size={14} />Add a phone</button></div>
    </div>
  {:else}
    <div class="group devs">
      {#each listed as d (d.id)}
        {@const st = stateWords(d)}
        {@const ctl = ctlOf(d)}
        {@const ctlSays = !!ctl && !stateOf(ctl).ready}
        <div class="row dev" class:quiet={d.state !== 'ready'}>
          {#if d.place}<Icon name={icon(d)} />
          {:else}<button type="button" class="grip" aria-label={`Drag ${d.name} onto your screen`} title="Drag onto your screen" onpointerdown={(e) => down(e, d, 'list')}><Icon name="grip" size={16} /><Icon name={icon(d)} /></button>{/if}
          <span class="grow">{d.name}
            <small>{whereWords(share, d.place, host.here)}{#if share.now === d.id}{' '}· The mouse is on it now{/if}</small>
            {#if d.state !== 'ready' && !ctlSays}<small class="st {d.state}">{st.line}</small>{/if}
            {#if !d.place && !roomFor[d.id]}<small>No free spot beside {besideWord} for it. Move a device along its side, or take one off, to make room.</small>{/if}
            {#if d.state === 'setup' && !ctlSays}
              {#if d.why === 'adb'}<button type="button" class="link press" onclick={() => openSheet('mirror', d.id)}>Set up Wireless debugging</button>
              {:else if !d.why}<button type="button" class="link press" onclick={() => openSheet('settings', 'feature:phone-screen')}>Open Phone screen</button>{/if}
            {/if}
          </span>
          {#if d.place}
            <span class="ctl">
            <select class="input sel" aria-label={`Side for ${d.name}`} value={sideVal(d.place)} onchange={(e) => side(d, (e.currentTarget as HTMLSelectElement).value)}>
              {#each sides(share, d.id) as o (`${o.screen}:${o.edge}`)}
                <option value={`${o.screen}:${o.edge}`} disabled={!o.free && sideVal(d.place) !== `${o.screen}:${o.edge}`}>{sideText(o.screen, o.edge)}</option>
              {/each}
            </select>
            <button type="button" class="ib press" aria-label={`Remove ${d.name}`} title="Remove" onclick={() => remove(d)}><Icon name="close" size={14} /></button>
            </span>
          {:else}
            <button type="button" class="btn sm press" disabled={!roomFor[d.id]} title={roomFor[d.id] ? `Put it beside ${besideWord}` : `No free spot beside ${besideWord}`} onclick={() => place(d)}>Place</button>
          {/if}
          {#if ctl}<div class="via"><PhoneControl p={ctl} /></div>{/if}
        </div>
      {/each}
    </div>
    {#if anyCtl}<p class="hint sub diff">{DIFF}</p>{/if}
  {/if}

  <div class="group">
    <div class="row" id="s-share-clip"><Icon name="clipboard" /><span class="grow">Copy and paste across devices
      <small>Copy on one device and paste on the one the mouse is on.</small></span>
      <button type="button" class="switch" role="switch" aria-checked={share.clipboard} aria-label="Copy and paste across devices" onclick={() => setOption('clipboard', !share.clipboard)}></button></div>
  </div>
  {@render accept()}
{/if}

{#snippet accept()}
  <div class="group">
    <div class="row" id="s-share-accept"><Icon name="pc" /><span class="grow">Let my other PCs use their mouse and keyboard here
      <small>{share?.accept ? `When their mouse comes over to ${host.here}, it works here.` : 'Their mouse stops at the side of their screen.'}</small></span>
      <button type="button" class="switch" role="switch" aria-checked={share?.accept} aria-label="Let my other PCs use their mouse and keyboard here" onclick={() => share && setOption('accept', !share.accept)}></button></div>
  </div>
{/snippet}

<style>
  .label { display: block; padding: 14px 4px 2px; scroll-margin-top: 8px; }
  .row :global(.icon) { color: var(--muted); flex: none; }
  .sub { padding: 0 4px 8px; }
  .group + .group { margin-top: 10px; }
  kbd { font-size: 12px; }

  .arr { position: relative; margin: 2px 0 12px; touch-action: pan-y; user-select: none; -webkit-user-select: none; overflow: hidden; }
  .arr.dragging { overflow: visible; } /* a device dragged past the drawing's margin stays in sight */
  .scr { position: absolute; box-sizing: border-box; border: 2px solid var(--line); border-radius: 6px; background: var(--raised);
    display: flex; align-items: flex-start; justify-content: flex-start; padding: 5px 7px; color: var(--muted); font-size: var(--fs-meta); overflow: hidden; }
  .scr.anim { transition: left var(--dur-smooth) var(--ease-smooth), top var(--dur-smooth) var(--ease-smooth), width var(--dur-smooth) var(--ease-smooth), height var(--dur-smooth) var(--ease-smooth); }
  .scr.primary { border-color: color-mix(in srgb, var(--live) 45%, var(--line)); }
  .sn { display: flex; align-items: baseline; gap: 5px; line-height: 1.1; white-space: nowrap; }
  .sn b { font-size: 15px; font-weight: 600; color: var(--text); }

  .tile { position: absolute; box-sizing: border-box; border-radius: 6px; border: 2px solid var(--live); background: color-mix(in srgb, var(--live) 16%, var(--surface));
    color: var(--text); display: flex; flex-direction: column; align-items: center; justify-content: center; gap: 2px; padding: 2px; overflow: hidden;
    cursor: grab; touch-action: none; outline: none; z-index: 2; }
  .tile :global(.icon) { color: var(--live); flex: none; }
  .tile.anim { transition: left var(--dur-smooth) var(--ease-smooth), top var(--dur-smooth) var(--ease-smooth), width var(--dur-smooth) var(--ease-smooth), height var(--dur-smooth) var(--ease-smooth); }
  .tile.quiet { border-style: dashed; border-color: var(--faint); background: color-mix(in srgb, var(--faint) 10%, var(--surface)); color: var(--muted); }
  .tile.quiet :global(.icon) { color: var(--muted); }
  .tile.here { box-shadow: 0 0 0 3px color-mix(in srgb, var(--ok) 55%, transparent); border-color: var(--ok); }
  .tile:focus-visible { box-shadow: 0 0 0 3px var(--surface), 0 0 0 5px var(--live); z-index: 3; }
  .tile.moving { cursor: grabbing; opacity: .78; z-index: 4; box-shadow: 0 6px 18px rgb(0 0 0 / .25); }
  .tn { font-size: 12px; font-weight: 600; max-width: 100%; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .ts { font-size: 11px; color: var(--muted); max-width: 100%; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .ts.now { color: var(--ok); font-weight: 600; }
  .x { position: absolute; top: 2px; right: 2px; width: 20px; height: 20px; border: 0; border-radius: 50%; background: transparent; color: var(--muted);
    display: grid; place-items: center; opacity: 0; cursor: pointer; }
  .x :global(.icon) { color: var(--muted); }
  .tile:hover .x, .tile:focus-visible .x { opacity: 1; }
  .x:hover { background: var(--raised-hover); }
  @media (hover: none) { .x { opacity: 1; } }

  .cap { position: absolute; z-index: 1; font-size: 11px; font-weight: 600; color: var(--text); white-space: nowrap; pointer-events: none;
    display: flex; flex-direction: column; line-height: 1.2; }
  .cap em { font-style: normal; font-weight: 400; color: var(--muted); }
  .cap.here em { color: var(--ok); font-weight: 600; }
  .cap.left { transform: translate(0, -50%); }
  .cap.right { transform: translate(-100%, -50%); align-items: flex-end; text-align: right; }
  .cap.top { transform: translate(-50%, 0); align-items: center; }
  .cap.bottom { transform: translate(-50%, -100%); align-items: center; }

  .land { position: absolute; box-sizing: border-box; border: 2px dashed var(--live); border-radius: 6px; background: color-mix(in srgb, var(--live) 10%, transparent); z-index: 1; }
  .ghost { position: fixed; z-index: 50; box-sizing: border-box; border: 2px solid var(--live); border-radius: 6px; background: color-mix(in srgb, var(--live) 16%, var(--surface));
    display: grid; place-items: center; opacity: .8; pointer-events: none; min-width: 16px; min-height: 16px; }

  .dev { flex-wrap: wrap; }
  .dev.quiet > :global(.icon) { opacity: .6; }
  .grip { display: flex; align-items: center; gap: 2px; border: 0; background: none; padding: 4px 2px; margin: -4px 0; cursor: grab; touch-action: none; color: var(--muted); border-radius: 6px; }
  .grip:active { cursor: grabbing; }
  .st { color: var(--warn); }
  .st.offline, .st.ask { color: var(--muted); }
  .ctl { display: flex; align-items: center; gap: 4px; margin-left: auto; }
  .link { display: inline-block; border: 0; background: none; padding: 2px 0; color: var(--live); font: inherit; font-size: var(--fs-meta); cursor: pointer; text-decoration: underline; }
  .sel { width: auto; max-width: 190px; }
  .via { flex-basis: 100%; padding: 0 0 2px 32px; min-width: 0; }
  .diff { padding-top: 8px; }
  .err { color: var(--bad); }
  .need { align-items: flex-start; flex-wrap: wrap; row-gap: 8px; }
  .need > :global(.icon) { color: var(--warn); margin-top: 1px; }
  .need > .grow { flex: 1 1 260px; min-width: 0; } /* narrow: the button goes under the words */
  .need > .btn { flex: none; margin-left: auto; }
  .cmd { display: flex; align-items: center; gap: 6px; min-width: 0; margin-top: 6px; }
  .cmd code { flex: 1; min-width: 0; overflow-wrap: anywhere; font-size: 12.5px; line-height: 1.45; padding: 6px 8px; border-radius: 8px; background: var(--fill, rgba(127, 127, 127, .12)); color: var(--text); user-select: all; }
  .cmd .btn { flex: none; }
  .sr { position: absolute; width: 1px; height: 1px; overflow: hidden; clip: rect(0 0 0 0); white-space: nowrap; }
</style>
