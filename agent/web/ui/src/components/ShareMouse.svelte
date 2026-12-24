<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Settings → Features → Shared mouse and keyboard (SHARE-CONTRACT 2): this PC's screens drawn to scale with the
  // owner's other PCs and Android phones beside them, where the mouse carries on when it leaves the screen there.
  // A phone is dragged (mouse or touch) along a side of a screen or to another side, and always lands on a spot the
  // agent accepts (lib/sharemouse.ts landing: the free spot nearest the pointer); the dashed outline shows where while
  // dragging, and dropping saves. Another PC is drawn with every one of its displays and dragged freely: it lands
  // where it was dropped, moved the little it takes to lie on nothing and touch a screen (lib/sharemouse.ts settle),
  // and the mouse crosses wherever a side of its displays lies on a side of a screen. Without a mouse: a device on the drawing takes focus and the arrow keys move it along
  // its side (Shift: bigger steps), Delete takes it off; each device's "Side" choice in the list does what a drag does.
  // Devices not placed are listed with Place (the first free spot) and can be dragged onto the drawing.
  // Every system that can share ("can": Windows, macOS, Linux) shows the arrangement (SHAREX-CONTRACT 3). What the
  // person must allow first ("needs": a Mac's Accessibility and Input Monitoring, Linux's input devices…) is at the
  // top, each with Open settings (the agent opens the system page) or its command with Copy; the page refetches on
  // focus, so coming back from the settings clears it. Until then the mouse stays here. "how": "keys" (Linux on
  // Wayland) says Ctrl+Alt and an arrow key instead of pushing the mouse off the side. On a system that can't share
  // at all ("can" false) only the phones and how they are controlled show. Copy and paste across devices and the
  // brightness keys are always on (the settings file has them).
  // A phone's row also carries how this PC controls it (the Orbit app or Wireless debugging, PhoneControl.svelte,
  // CTRL-CONTRACT 3), and its "setup" line says which of the two needs setting up ("why").
  // Beside another Windows PC (lib isAround) a phone can also sit at that PC's screens, nothing lies on anything (a PC put
  // where a phone is moves the phone aside: tidy), and the PC's screens can be laid out here: "Move screens" in its row
  // makes each of them a tile of its own (drag, arrow keys), "Use its own layout" puts them back as Windows has them.
  // There's no limit on how many devices are placed: only room beside the screens.
  // The arithmetic is lib/sharemouse.ts; the live state lib/sharemouse.svelte.ts.
  import { onMount } from 'svelte';
  import Icon from './Icon.svelte';
  import PhoneControl from './PhoneControl.svelte';
  import { DIFF, stateOf, twoWays } from '../lib/phonecontrol';
  import { pc, watchPhoneControl } from '../lib/phonecontrol.svelte';
  import { dragDone, fixNeed, loadShare, moveScreen, setAdmin, setDevices, setOption, setPointer, setScroll, setSound, setWiFi, sm } from '../lib/sharemouse.svelte';
  import { host } from '../lib/session.svelte';
  import { toast } from '../lib/ui.svelte';
  import {
    POINTER_MAX, pointerLine, SCROLL_MIN, SCROLL_MAX, scrollLine, EDGES, SIDE_WORD, backKeys, jumpKeys, capRect, deviceLabel, fitCaps, stateWords, firstFree, firstSpot, fromPx, isAround, isPlaced, landing, nudge, nudgeAround, nudgeDisplay, nudgeSpot, ownLayout, placeCaps, capSpots, settleDisplay, surfaceOf, throughWords, tidy, placeAt, screenOf, settle, settleScreen, sides, soundLine, spotOnSide, tileRect, toPx, touchOf, vertical, view, whereOf, withPlace, withSpot,
    type Edge, type Place, type Point, type Rect, type Screen, type ShareDevice, type View,
  } from '../lib/sharemouse';
  import { openAccess, openSheet, reduced } from '../lib/ui.svelte';

  onMount(() => {
    loadShare();
    const again = () => { if (document.visibilityState === 'visible') loadShare(); };
    addEventListener('focus', again);
    document.addEventListener('visibilitychange', again);
    const unwatch = watchPhoneControl();
    return () => { removeEventListener('focus', again); document.removeEventListener('visibilitychange', again); unwatch(); };
  });
  // the agent's "sharemouse" event
  // The admin password of a Windows PC, typed here for its permission prompts (setAdmin): never kept on this page.
  let adminPw = $state<Record<string, string>>({}), adminErr = $state<Record<string, string>>({}), adminBusy = $state(''), wifiBusy = $state(false);
  async function saveAdmin(id: string) {
    adminBusy = id;
    adminErr[id] = await setAdmin(id, adminPw[id] ?? '');
    if (!adminErr[id]) adminPw[id] = '';
    adminBusy = '';
  }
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
  const placed = $derived(share ? share.devices.filter((d) => isPlaced(share, d)) : []);
  const listed = $derived(share ? [...placed, ...share.devices.filter((d) => !placed.includes(d))] : []);
  // a phone's way of control, when the agent offers the choice
  const ctlOf = (d: ShareDevice) => (d.kind === 'phone' && pc.known ? pc.list.find((p) => p.id === d.id) : undefined);
  const anyCtl = $derived(listed.some((d) => twoWays(ctlOf(d))));
  const restPhones = $derived(pc.known ? pc.list.filter((p) => !share?.can || !share.devices.some((d) => d.id === p.id)) : []);
  const besideWord = $derived(many ? 'your screens' : 'your screen');

  const px = (r: Rect) => toPx(v!, r);
  const rectOf = (d: ShareDevice, p: Place) => tileRect(surfaceOf(share!, p)!, p.edge, p.at, d.tile);
  // where a placed device is drawn: a phone's tile, the box round a PC's displays
  const boxOf = (d: ShareDevice, at: Point): Rect => ({ x: at.x, y: at.y, w: d.tile.w, h: d.tile.h });
  const drawn = (d: ShareDevice): Rect => (d.free ? boxOf(d, d.spot!) : rectOf(d, d.place!));
  // the display of a PC that carries its name: the biggest
  const mainOf = (d: ShareDevice) => (d.displays ?? []).reduce((a, b) => (b.w * b.h > a.w * a.h ? b : a), d.displays?.[0] ?? { x: 0, y: 0, ...d.tile });
  const style = (r: Rect) => `left:${ox + r.x}px;top:${r.y}px;width:${r.w}px;height:${r.h}px`;
  // a device drawn big enough carries its name; a small one only its icon, with its name beside it on the screen
  const roomy = (r: Rect) => r.w >= 72 && r.h >= 44;
  // the names of small devices that fit beside them (lib/sharemouse.ts fitCaps): not over each other, a screen's label
  // ("1 This PC", "This Mac") or another device; the others are in the list and say their name on hover
  const capsShown = $derived.by(() => {
    if (!share || !v || v.scale <= 0) return new Set<string>();
    const tiles = placed.map((d) => ({ d, r: px(drawn(d)) }));
    const labels = share.screens.map((s) => { const r = px(s); return { x: r.x + 5, y: r.y + 3, w: many ? 70 : 52, h: 18 }; });
    const caps = tiles.filter((t) => !t.d.free && !roomy(t.r)).map((t) => ({ id: t.d.id, r: capRect(t.r, t.d.place!.edge, t.d.name, share.now === t.d.id) }));
    return fitCaps(caps, [...labels, ...tiles.map((t) => t.r)]);
  });
  const around = $derived(!!share && isAround(share));
  // the same where nothing may be drawn over a neighbour: each name inside its device or in free space beside it
  const capsAt = $derived.by(() => {
    if (!share || !v || v.scale <= 0 || !around) return new Map<string, Rect>();
    const tiles = placed.flatMap((d) => (d.free ? (d.displays ?? []).map((m) => px({ x: d.spot!.x + m.x, y: d.spot!.y + m.y, w: m.w, h: m.h })) : [px(drawn(d))]));
    const caps = placed.flatMap((d) => {
      const m = mainOf(d), own = d.free ? px({ x: d.spot!.x + m.x, y: d.spot!.y + m.y, w: m.w, h: m.h }) : px(drawn(d));
      return roomy(own) ? [] : [{ id: d.id, own, rs: capSpots(own, d.name, share.now === d.id) }];
    });
    return placeCaps(caps, [...share.screens.map(px), ...tiles], { x: -ox, y: 0, w: boxW, h: v.h });
  });
  const icon = (d: ShareDevice) => (d.kind === 'phone' ? 'phone' : d.os === 'mac' || d.os === 'darwin' ? 'laptop' : 'pc');

  // put: what a person did with a device, and the phones it is in the way of moved aside
  const put = (devices: ShareDevice[], later = false) => { if (share) setDevices(tidy({ ...share, devices }, share), later); };
  const swapDev = (n: ShareDevice) => share!.devices.map((x) => (x.id === n.id ? n : x));

  // ---- the screens of another PC, one by one ----
  let apart = $state(''); // the PC whose screens are moved one by one
  const canLay = (d: ShareDevice) => !!d.around && !!d.spot && (d.displays?.length ?? 0) > 1;
  interface DispDrag { id: string; i: number; dx: number; dy: number; x0: number; y0: number; moved: boolean; at: Point | null; to: ShareDevice | null }
  let disp = $state<DispDrag | null>(null);
  let dispEls = $state<Record<number, HTMLElement>>({});
  function dispDown(e: PointerEvent, d: ShareDevice, i: number) {
    if (e.button !== 0 || !share || !v || drag || scr) return;
    e.preventDefault();
    const p = toDesk(e), m = d.displays![i];
    if (!p) return;
    (e.currentTarget as HTMLElement).setPointerCapture(e.pointerId);
    sm.dragging = true;
    disp = { id: d.id, i, dx: p.x - d.spot!.x - m.x, dy: p.y - d.spot!.y - m.y, x0: e.clientX, y0: e.clientY, moved: false, at: null, to: null };
  }
  function dispMove(e: PointerEvent) {
    if (!disp || !share || (!disp.moved && Math.hypot(e.clientX - disp.x0, e.clientY - disp.y0) < 4)) return;
    const m = share.devices.find((x) => x.id === disp!.id)?.displays?.[disp.i];
    if (!m) return;
    if (!disp.moved && v) frozen = view(share, boxW, Math.max(1, v.h), { w: m.w, h: m.h });
    disp.moved = true;
    const p = toDesk(e);
    if (!p) return;
    disp.at = { x: p.x - disp.dx, y: p.y - disp.dy };
    disp.to = settleDisplay(share, disp.id, disp.i, disp.at, v && v.scale > 0 ? 12 / v.scale : 0);
  }
  function dispUp() {
    const g = disp;
    if (!g) return;
    disp = null;
    if (g.moved && g.to) put(swapDev(g.to));
    frozen = null;
    dragDone();
    if (!g.moved) dispEls[g.i]?.focus();
  }
  function dispKey(e: KeyboardEvent, d: ShareDevice, i: number) {
    if (!share) return;
    if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); if (disp) cancel(); else apart = ''; return; }
    const dx = e.key === 'ArrowLeft' ? -1 : e.key === 'ArrowRight' ? 1 : 0, dy = e.key === 'ArrowUp' ? -1 : e.key === 'ArrowDown' ? 1 : 0;
    if (!dx && !dy) return;
    e.preventDefault();
    const n = nudgeDisplay(share, d.id, i, dx, dy, e.shiftKey);
    if (n) put(swapDev(n), true);
  }
  function useOwn(d: ShareDevice) {
    const n = share && ownLayout(share, d.id);
    if (n) put(swapDev(n));
  }

  // ---- dragging ----
  interface Drag { id: string; from: 'tile' | 'list'; dx: number; dy: number; c: Point | null; land: Place | null; spot: Point | null; x0: number; y0: number; moved: boolean; over: boolean; cx: number; cy: number }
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
    if (from === 'tile' && isPlaced(share, d)) {
      e.preventDefault(); // no text selection
      const p = toDesk(e), r = drawn(d);
      if (p) { dx = p.x - (r.x + r.w / 2); dy = p.y - (r.y + r.h / 2); }
    }
    (e.currentTarget as HTMLElement).setPointerCapture(e.pointerId);
    sm.dragging = true;
    drag = { id: d.id, from, dx, dy, c: null, land: null, spot: null, x0: e.clientX, y0: e.clientY, moved: false, over: from === 'tile', cx: e.clientX, cy: e.clientY };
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
    if (!p || !drag.over) { drag.c = null; drag.land = null; drag.spot = null; return; }
    drag.c = { x: p.x - drag.dx, y: p.y - drag.dy };
    const d = share.devices.find((x) => x.id === drag!.id);
    if (d?.free) drag.spot = settle(share, d.id, { x: drag.c.x - d.tile.w / 2, y: drag.c.y - d.tile.h / 2 }, v && v.scale > 0 ? 12 / v.scale : 0);
    else drag.land = landing(share, drag.id, drag.c);
  }
  function up() {
    const g = drag;
    if (!g) return;
    drag = null;
    if (g.moved && g.spot && sm.share) put(withSpot(sm.share.devices, g.id, g.spot));
    else if (g.moved && g.land && sm.share) put(withPlace(sm.share.devices, g.id, g.land));
    frozen = null;
    dragDone();
    if (!g.moved && g.from === 'tile') tileEls[g.id]?.focus();
  }
  function cancel() {
    scr = null;
    if (disp) { disp = null; frozen = null; dragDone(); }
    if (!drag) return;
    drag = null;
    frozen = null;
    dragDone();
  }

  // ---- dragging one of this PC's own screens (where the system lets Orbit move them: share.arrange) ----
  interface ScrDrag { index: number; dx: number; dy: number; x0: number; y0: number; moved: boolean; at: Point | null; to: Point | null }
  let scr = $state<ScrDrag | null>(null);
  function scrDown(e: PointerEvent, s: Screen) {
    if (e.button !== 0 || !share?.arrange || !v || drag || disp) return;
    e.preventDefault();
    const p = toDesk(e);
    if (!p) return;
    (e.currentTarget as HTMLElement).setPointerCapture(e.pointerId);
    sm.dragging = true;
    scr = { index: s.index, dx: p.x - s.x, dy: p.y - s.y, x0: e.clientX, y0: e.clientY, moved: false, at: null, to: null };
  }
  function scrMove(e: PointerEvent) {
    if (!scr || !share) return;
    if (!scr.moved && Math.hypot(e.clientX - scr.x0, e.clientY - scr.y0) < 4) return;
    const s = screenOf(share, scr.index);
    if (!s) return;
    if (!scr.moved && v) frozen = view(share, boxW, Math.max(1, v.h), { w: s.w / 2, h: s.h / 2 });
    scr.moved = true;
    const p = toDesk(e);
    if (!p) return;
    scr.at = { x: p.x - scr.dx, y: p.y - scr.dy };
    scr.to = settleScreen(share, scr.index, scr.at, v && v.scale > 0 ? 12 / v.scale : 0);
  }
  function scrUp() {
    const g = scr;
    if (!g) return;
    scr = null;
    frozen = null;
    const s = sm.share && screenOf(sm.share, g.index);
    const go = g.moved && g.to && s && (g.to.x !== s.x || g.to.y !== s.y) ? g.to : null;
    dragDone();
    if (go) void moveScreen(g.index, go);
  }

  // ---- without a mouse ----
  let tileEls = $state<Record<string, HTMLElement>>({});
  function key(e: KeyboardEvent, d: ShareDevice) {
    if (!share || !isPlaced(share, d)) return;
    if (e.key === 'Escape' && drag) { e.preventDefault(); e.stopPropagation(); cancel(); return; }
    if (e.key === 'Delete' || e.key === 'Backspace') { e.preventDefault(); remove(d); return; }
    if (d.free) { // a PC moves any way on the plane
      const dx = e.key === 'ArrowLeft' ? -1 : e.key === 'ArrowRight' ? 1 : 0, dy = e.key === 'ArrowUp' ? -1 : e.key === 'ArrowDown' ? 1 : 0;
      if (!dx && !dy) return;
      e.preventDefault();
      const p = nudgeSpot(share, d.id, dx, dy, e.shiftKey);
      if (p && (p.x !== d.spot!.x || p.y !== d.spot!.y)) put(withSpot(share.devices, d.id, p), true);
      return;
    }
    if (!d.place) return;
    if (around) { // along its side, and on to the next one
      const dx = e.key === 'ArrowLeft' ? -1 : e.key === 'ArrowRight' ? 1 : 0, dy = e.key === 'ArrowUp' ? -1 : e.key === 'ArrowDown' ? 1 : 0;
      if (!dx && !dy) return;
      e.preventDefault();
      const p = nudgeAround(share, d.id, dx, dy, e.shiftKey);
      if (p && sideVal(p) + p.at !== sideVal(d.place) + d.place.at) setDevices(withPlace(share.devices, d.id, p), true);
      return;
    }
    const vert = vertical(d.place.edge);
    const dir = vert ? (e.key === 'ArrowUp' ? -1 : e.key === 'ArrowDown' ? 1 : 0) : (e.key === 'ArrowLeft' ? -1 : e.key === 'ArrowRight' ? 1 : 0);
    if (!dir) return;
    e.preventDefault();
    const p = nudge(share, d.id, dir, e.shiftKey);
    if (p && p.at !== d.place.at) setDevices(withPlace(share.devices, d.id, p), true);
  }
  function place(d: ShareDevice) {
    if (!share) return;
    if (d.free) {
      const at = firstSpot(share, d.id);
      if (at) put(withSpot(share.devices, d.id, at));
      return;
    }
    const p = firstFree(share, d.id);
    if (p) setDevices(withPlace(share.devices, d.id, p));
  }
  function remove(d: ShareDevice) {
    if (!share) return;
    put(d.free ? withSpot(share.devices, d.id, null) : withPlace(share.devices, d.id, null));
  }
  function side(d: ShareDevice, val: string) {
    if (!share || !val) return;
    const [s, e, ...o] = val.split(':'), on = o.join(':') || undefined;
    if (d.free) {
      const at = spotOnSide(share, d.id, Number(s), e as Edge);
      if (at) put(withSpot(share.devices, d.id, at));
      return;
    }
    const p = placeAt(share, d.id, Number(s), e as Edge, undefined, undefined, on);
    if (p) setDevices(withPlace(share.devices, d.id, p));
  }
  const sideVal = (p?: { screen: number; edge: Edge; on?: string } | null) => (p ? `${p.screen}:${p.edge}${p.on ? `:${p.on}` : ''}` : '');
  // the side a device is on now, and the sides it could go to: a PC by what it touches
  const sideNow = (d: ShareDevice) => sideVal(d.free ? touchOf(share!, d) : d.place);
  const sidesFor = (d: ShareDevice): { screen: number; edge: Edge; on?: string; free: boolean }[] => (d.free
    ? [...share!.screens].sort((a, b) => Number(b.primary) - Number(a.primary) || a.index - b.index).flatMap((s) => EDGES.map((e) => ({ screen: s.index, edge: e, free: !!spotOnSide(share!, d.id, s.index, e) })))
    : sides(share!, d.id));
  const sideText = (screen: number, e: Edge, on?: string) => {
    const o = on ? share!.devices.find((x) => x.id === on) : undefined;
    return o ? `${o.name}${(o.displays?.length ?? 0) > 1 ? ` screen ${screen + 1}` : ''}, ${SIDE_WORD[e].toLowerCase()}` : hereText(screen, e);
  };
  const hereText = (screen: number, e: Edge) => (many || around ? `Screen ${screen + 1}, ${SIDE_WORD[e].toLowerCase()}` : SIDE_WORD[e]);
  // a phone at a PC that is being dragged goes along with it
  const alongBy = (d: ShareDevice): Point => { const o = d.place?.on && drag?.id === d.place.on && drag.moved && drag.c ? share!.devices.find((x) => x.id === drag!.id) : undefined;
    return o?.spot ? { x: drag!.c!.x - o.tile.w / 2 - o.spot.x, y: drag!.c!.y - o.tile.h / 2 - o.spot.y } : { x: 0, y: 0 }; };
  const roomFor = $derived(share ? Object.fromEntries(share.devices.map((d) => [d.id, d.free ? !!firstSpot(share, d.id) : !!firstFree(share, d.id)])) : {} as Record<string, boolean>);
  // a device dragged from the list follows the pointer (one on the drawing is drawn there itself)
  // ---- what to allow first ----
  let opening = $state('');
  let ptrDraft = $state(0); // the pointer size while its slider is dragged (0: not dragged)
  let scrollDraft = $state(0); // the scroll speed, the same
  async function openFix(id: string) {
    opening = id;
    try { await fixNeed(id); } finally { opening = ''; }
  }
  const copy = (v: string) => navigator.clipboard.writeText(v).then(() => toast('Copied. Paste it in a terminal.'), () => toast('Couldn’t copy. Select the command and copy it by hand.', { error: true }));
  const st0 = (d: ShareDevice) => stateWords(d).short;
  const ghost = $derived(drag && drag.from === 'list' && drag.moved && share ? share.devices.find((x) => x.id === drag!.id) : undefined);
</script>

<svelte:window onpointermove={(e) => { move(e); scrMove(e); dispMove(e); }} onpointerup={() => { up(); scrUp(); dispUp(); }} onpointercancel={cancel} />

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
    <h3 class="label" id="s-share-needs">First, allow Orbithread</h3>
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
        <small>This desktop doesn’t let Orbithread see the mouse reach the side of the screen, so the keys take it over.</small>
      {:else}Push the mouse against the side where a device is, and it carries on there
        <small>Not in a corner or with a button held. The keyboard goes with it.</small>
      {/if}</span></div>
    <div class="row" id="s-share-back"><Icon name="keyboard" /><span class="grow">To bring the mouse back to {host.here}, press {#each backKeys(share.back) as k, i (i)}{#if i}+{/if}<kbd>{k}</kbd>{/each}
      <small>It works at any time, wherever the mouse is.</small></span></div>
    {#if share.wifi}
      <div class="row"><Icon name="wifi" /><span class="grow">Keep the mouse smooth over Wi-Fi
        <small>AirDrop and direct AirPlay make the pointer stop twice a second. This turns them off while a mouse is shared and for 5 minutes after. macOS asks for your password once.</small></span>
        <button type="button" class="switch" role="switch" aria-checked={share.wifi === 'on'} aria-label="Keep the mouse smooth over Wi-Fi" disabled={wifiBusy}
          onclick={async () => { wifiBusy = true; await setWiFi(share.wifi !== 'on'); wifiBusy = false; }}></button></div>
    {/if}
  </div>

  <h3 class="label" id="s-share-arrange">Where your devices are</h3>
  <p class="hint sub">{share.devices.length ? 'Drag your devices to where they are around your screen.' : 'Your screen, as Orbithread sees it.'}{#if share.arrange}{' '}Drag one of {host.here}’s own screens to move it too: the display moves for real, as in the system’s display settings.{/if}</p>
  <div class="arr" class:dragging={!!drag?.moved || !!disp?.moved} bind:this={box} bind:clientWidth={boxW} style:height={v ? `${v.h}px` : '0'}>
    {#if v && v.scale > 0}
      {#each share.screens as s (s.index)}
        {@const lifted = scr?.index === s.index && scr.moved && !!scr.at}
        {@const r = px(lifted ? { ...s, x: scr!.at!.x, y: scr!.at!.y } : s)}
        <!-- svelte-ignore a11y_no_static_element_interactions -->
        <div class="scr" class:primary={s.primary} class:can={!!share.arrange} class:lifted class:anim={!lifted && !reduced()} style={style(r)} aria-hidden="true"
          onpointerdown={(e) => scrDown(e, s)}>
          <span class="sn">{#if many}<b>{s.index + 1}</b>{/if}<span>{host.Here}</span></span>
        </div>
      {/each}
      {#if scr?.moved && scr.to}
        {@const s = screenOf(share, scr.index)}
        {#if s}<div class="land" style={style(px({ x: scr.to.x, y: scr.to.y, w: s.w, h: s.h }))} aria-hidden="true"></div>{/if}
      {/if}
      {#if drag?.land}
        {@const d = share.devices.find((x) => x.id === drag!.id)}
        {#if d}<div class="land" style={style(px(rectOf(d, drag.land)))} aria-hidden="true"></div>{/if}
      {:else if drag?.spot}
        {@const d = share.devices.find((x) => x.id === drag!.id)}
        {#each d?.displays ?? [] as r, i (i)}<div class="land" style={style(px({ x: drag.spot.x + r.x, y: drag.spot.y + r.y, w: r.w, h: r.h }))} aria-hidden="true"></div>{/each}
      {/if}
      {#each placed as d (d.id)}
        {@const moving = drag?.id === d.id && drag.moved && !!drag.c}
        {@const r = moving ? px({ x: drag!.c!.x - d.tile.w / 2, y: drag!.c!.y - d.tile.h / 2, w: d.tile.w, h: d.tile.h }) : px({ ...drawn(d), x: drawn(d).x + alongBy(d).x, y: drawn(d).y + alongBy(d).y })}
        {@const big = roomy(r)}
        {@const here = share.now === d.id}
        {#if d.free && apart === d.id && canLay(d)}
        <!-- its screens one by one -->
        {#each d.displays ?? [] as m, i (i)}
          {@const lifted = disp?.i === i && disp.moved && !!disp.at}
          {@const mr = px(lifted ? { x: disp!.at!.x, y: disp!.at!.y, w: m.w, h: m.h } : { x: d.spot!.x + m.x, y: d.spot!.y + m.y, w: m.w, h: m.h })}
          <div class="tile one" class:quiet={d.state !== 'ready'} class:moving={lifted} class:anim={!lifted && !reduced()} style={style(mr)}
            role="button" tabindex="0" title={`${d.name}, screen ${i + 1}`} aria-label={`${d.name}, screen ${i + 1} of ${d.displays!.length}`} aria-describedby="sm-keys-one" bind:this={dispEls[i]}
            onpointerdown={(e) => dispDown(e, d, i)} onkeydown={(e) => dispKey(e, d, i)}>
            <b>{i + 1}</b>{#if roomy(mr)}<span class="tn">{d.name}</span>{/if}
          </div>
        {/each}
        {#each disp?.moved && disp.to ? disp.to.displays! : [] as m, i (i)}<div class="land" style={style(px({ x: disp!.to!.spot!.x + m.x, y: disp!.to!.spot!.y + m.y, w: m.w, h: m.h }))} aria-hidden="true"></div>{/each}
        {:else if d.free}
        {@const main = mainOf(d)}
        <div class="tile pc" class:quiet={d.state !== 'ready'} class:here class:moving class:anim={!moving && !reduced()} style={style(r)}
          role="button" tabindex="0" title={d.around ? `${d.name}. ${st0(d)}` : undefined} aria-label={deviceLabel(share, d, host.here)} aria-describedby="sm-keys-pc" bind:this={tileEls[d.id]}
          onpointerdown={(e) => down(e, d, 'tile')} onkeydown={(e) => key(e, d)}>
          {#each d.displays ?? [] as m, i (i)}
            {@const mr = { x: m.x * v.scale, y: m.y * v.scale, w: m.w * v.scale, h: m.h * v.scale }}
            <div class="disp" style={`left:${mr.x}px;top:${mr.y}px;width:${mr.w}px;height:${mr.h}px`}>
              {#if d.around && (d.displays?.length ?? 0) > 1}<b class="no">{i + 1}</b>{/if}
              {#if m === main}
                <Icon name={icon(d)} size={roomy(mr) ? 18 : Math.max(10, Math.min(16, Math.floor(Math.min(mr.w, mr.h) - 6)))} />
                {#if roomy(mr)}
                  <span class="tn">{d.name}</span>
                  {#if here}<span class="ts now">The mouse is here</span>{:else if d.state !== 'ready'}<span class="ts">{stateWords(d).short}</span>{/if}
                  <button type="button" class="x press" aria-label={`Remove ${d.name}`} title="Remove" tabindex="-1" onpointerdown={(e) => e.stopPropagation()} onclick={() => remove(d)}><Icon name="close" size={12} /></button>
                {/if}
              {/if}
            </div>
          {/each}
        </div>
        {:else}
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
        {/if}
        {#if around}
          {@const at = capsAt.get(d.id)}
          {#if at && !drag?.moved && !disp?.moved && apart !== d.id}
            <span class="cap" class:here style={`left:${ox + at.x}px;top:${at.y}px;width:${at.w}px;align-items:center`} aria-hidden="true">{d.name}{#if here}<em>The mouse is here</em>{/if}</span>
          {/if}
        {:else if !d.free && !big && !moving && capsShown.has(d.id)}
          <span class="cap {d.place!.edge}" class:here style={`left:${ox + r.x + (d.place!.edge === 'left' ? r.w + 4 : d.place!.edge === 'right' ? -4 : r.w / 2)}px;top:${r.y + (d.place!.edge === 'top' ? r.h + 4 : d.place!.edge === 'bottom' ? -4 : r.h / 2)}px`} aria-hidden="true">
            {d.name}{#if here}<em>The mouse is here</em>{/if}
          </span>
        {/if}
      {/each}
    {/if}
  </div>
  <p class="sr" id="sm-keys">Arrow keys move it along its side, Shift for bigger steps. Delete takes it off.</p>
  <p class="sr" id="sm-keys-pc">Arrow keys move it, Shift for bigger steps. Delete takes it off.</p>
  <p class="sr" id="sm-keys-one">Arrow keys move this screen, Shift for bigger steps. Escape when you’re done.</p>
  {#if ghost}
    {@const r = px({ x: 0, y: 0, w: ghost.tile.w, h: ghost.tile.h })}
    <div class="ghost" style={`left:${drag!.cx - r.w / 2}px;top:${drag!.cy - r.h / 2}px;width:${r.w}px;height:${r.h}px`} aria-hidden="true"><Icon name={icon(ghost)} size={14} /></div>
  {/if}

  {#if !share.devices.length}
    <div class="group">
      <div class="row"><Icon name="phone" /><span class="grow">Nothing to place yet
        <small>Add an Android phone or another PC with Orbithread, and it shows up here to place beside your screen.</small></span>
        <button type="button" class="btn sm press" onclick={() => openSheet('onboarding', 'phone')}><Icon name="plus" size={14} />Add a phone</button></div>
    </div>
  {:else}
    <div class="group devs">
      {#each listed as d (d.id)}
        {@const st = stateWords(d)}
        {@const ctl = ctlOf(d)}
        {@const ctlSays = !!ctl && !stateOf(ctl).ready}
        <div class="row dev" class:quiet={d.state !== 'ready'}>
          {#if isPlaced(share, d)}<Icon name={icon(d)} />
          {:else}<button type="button" class="grip" aria-label={`Drag ${d.name} onto your screen`} title="Drag onto your screen" onpointerdown={(e) => down(e, d, 'list')}><Icon name="grip" size={16} /><Icon name={icon(d)} /></button>{/if}
          <span class="grow">{d.name}
            <small>{whereOf(share, d, host.here)}{#if share.now === d.id}{' '}· The mouse is on it now{/if}</small>
            {#if d.state !== 'ready' && !ctlSays}<small class="st {d.state}">{st.line}</small>{/if}
            {#if d.around && (d.state === 'ask' || d.state === 'refused')}<!-- its page asks that PC for it -->
              <button type="button" class="link press" onclick={() => openAccess(d.id, 'screen_control')}>What {host.here} may do on {d.name}</button>{/if}
            {#if throughWords(share, d)}<small class="st">{throughWords(share, d)}</small>{/if}
            {#if canLay(d) || d.own}
              <span class="lay">
                {#if canLay(d)}<button type="button" class="link press" aria-pressed={apart === d.id} onclick={() => (apart = apart === d.id ? '' : d.id)}>{apart === d.id ? 'Done moving screens' : 'Move its screens'}</button>{/if}
                {#if d.own}<button type="button" class="link press" onclick={() => useOwn(d)}>Use {d.name}’s own layout</button>{/if}
              </span>
              {#if d.own}<small>You arranged {d.name}’s screens here. {d.name}’s own mouse still follows its Windows settings.</small>{/if}
            {/if}
            {#if !isPlaced(share, d) && !roomFor[d.id]}<small>No free spot beside {besideWord} for it. Move a device along its side, or take one off, to make room.</small>{/if}
            {#if d.state === 'setup' && !ctlSays}
              <button type="button" class="link press" onclick={() => openSheet('mirror', d.id)}>Open Phone screen</button>
            {/if}
          </span>
          {#if isPlaced(share, d)}
            <span class="ctl">
            <select class="input sel" class:wide={around} aria-label={`Side for ${d.name}`} value={sideNow(d)} onchange={(e) => side(d, (e.currentTarget as HTMLSelectElement).value)}>
              {#each sidesFor(d) as o (sideVal(o))}
                <option value={sideVal(o)} disabled={!o.free && sideNow(d) !== sideVal(o)}>{sideText(o.screen, o.edge, o.on)}</option>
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

  {#if share.devices.some((d) => d.kind === 'pc')}
  <div class="group">
    <!-- per-PC rows carry no s- id: one not in the settings index would be hidden on this feature's page -->
    {#each share.devices.filter((d) => d.kind === 'pc') as d (d.id)}
      <div class="row" data-pc={d.id}><Icon name="speaker" /><span class="grow">Play {d.name}’s sound on {host.here}
        <small>{soundLine(d, host.here)}</small></span>
        <button type="button" class="switch" role="switch" aria-checked={!!d.sound} aria-label={`Play ${d.name}’s sound on ${host.here}`} onclick={() => setSound(d.id, !d.sound)}></button></div>
      {#if d.admin || d.adminCan}
        <div class="row" data-pc={d.id}><Icon name="shield" /><span class="grow">Use the mouse on {d.name}’s permission prompts
          {#if d.admin}<small>On. The mouse and keyboard work on UAC prompts and admin windows on {d.name}. {host.here} keeps a key made from the admin password, not the password.</small>
          {:else}<small>Type the admin password you set in Orbithread on {d.name} (Settings, Screens, Admin mode). Without it the mouse comes back here while a UAC prompt is open there.</small>
            <form class="admin-pw" onsubmit={(e) => { e.preventDefault(); saveAdmin(d.id); }}>
              <input type="password" autocomplete="off" placeholder="Admin password" aria-label={`${d.name}’s admin password`} bind:value={adminPw[d.id]} disabled={adminBusy === d.id} />
              <button type="submit" class="btn sm press" disabled={!adminPw[d.id] || adminBusy === d.id}>{adminBusy === d.id ? 'Checking…' : 'Save'}</button>
            </form>
            {#if adminErr[d.id]}<small class="err">{adminErr[d.id]}</small>{/if}
          {/if}</span>
          {#if d.admin}<button type="button" class="btn sm press" onclick={() => setAdmin(d.id, '')}>Forget</button>{/if}</div>
      {/if}
    {/each}
  </div>
  {/if}
  <h3 class="label" id="s-share-pointer">Pointer size</h3>
  <div class="group">
    <div class="row"><Icon name="mouse" /><span class="grow">
      <input class="psize" type="range" min="1" max={POINTER_MAX} step="1" value={ptrDraft || share.pointer || 1} aria-label="Pointer size on every device"
        oninput={(e) => (ptrDraft = Number(e.currentTarget.value))} onchange={(e) => { ptrDraft = 0; setPointer(Number(e.currentTarget.value)); }} />
      <small>{pointerLine(ptrDraft || share.pointer)}</small></span>
      {#if share.pointer > 0}<button type="button" class="btn sm press" onclick={() => { ptrDraft = 0; setPointer(0); }}>Use own sizes</button>{/if}</div>
  </div>
  <h3 class="label" id="s-share-scroll">Scroll speed</h3>
  <div class="group">
    <div class="row"><Icon name="mouse" /><span class="grow">
      <input class="psize" type="range" min={SCROLL_MIN} max={SCROLL_MAX} step="25" value={scrollDraft || share.scroll} aria-label="Scroll speed on your other devices"
        oninput={(e) => (scrollDraft = Number(e.currentTarget.value))} onchange={(e) => { scrollDraft = 0; setScroll(Number(e.currentTarget.value)); }} />
      <small>{scrollLine(scrollDraft || share.scroll, host.here)}</small></span>
      {#if share.scroll !== 100}<button type="button" class="btn sm press" onclick={() => { scrollDraft = 0; setScroll(100); }}>Use 100%</button>{/if}</div>
  </div>
  {@render accept()}
{/if}

{#snippet accept()}
  {#if restPhones.length}<!-- phones the drawing doesn't list: how this PC controls them -->
    <h3 class="label">Your phones</h3>
    <div class="group devs">
      {#each restPhones as p (p.id)}
        <div class="row dev"><Icon name="phone" /><span class="grow">{p.name}</span><div class="via"><PhoneControl {p} /></div></div>
      {/each}
    </div>
  {/if}
  {#if share && !share.accept}<!-- part of the page's one switch; off alone only when it was turned off before -->
  <div class="group">
    <div class="row"><Icon name="pc" /><span class="grow">Your other PCs can’t use their mouse and keyboard here
      <small>Their mouse stops at the side of their screen.</small></span>
      <button type="button" class="btn sm press" onclick={() => setOption('accept', true)}>Allow</button></div>
  </div>
  {/if}
{/snippet}

<style>
  .label { display: block; padding: 14px 4px 2px; scroll-margin-top: 8px; }
  .row :global(.icon) { color: var(--muted); flex: none; }
  .sub { padding: 0 4px 8px; }
  .group + .group { margin-top: 10px; }
  kbd { font-size: 12px; }
  .psize { display: block; width: 100%; max-width: 320px; margin: 2px 0 4px; accent-color: var(--live); }

  .arr { position: relative; margin: 2px 0 12px; touch-action: pan-y; user-select: none; -webkit-user-select: none; overflow: hidden; }
  .arr.dragging { overflow: visible; } /* a device dragged past the drawing's margin stays in sight */
  .scr { position: absolute; box-sizing: border-box; border: 2px solid var(--line); border-radius: 6px; background: var(--raised);
    display: flex; align-items: flex-start; justify-content: flex-start; padding: 5px 7px; color: var(--muted); font-size: var(--fs-meta); overflow: hidden; }
  .scr.anim { transition: left var(--dur-smooth) var(--ease-smooth), top var(--dur-smooth) var(--ease-smooth), width var(--dur-smooth) var(--ease-smooth), height var(--dur-smooth) var(--ease-smooth); }
  .scr.primary { border-color: color-mix(in srgb, var(--live) 45%, var(--line)); }
  .scr.can { cursor: grab; touch-action: none; }
  .scr.lifted { cursor: grabbing; opacity: .82; z-index: 2; box-shadow: 0 6px 18px rgb(0 0 0 / .25); }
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
  /* another PC: the box round its displays takes the pointer and the focus, each display is drawn inside it */
  .tile.pc { border: 0; background: none; padding: 0; overflow: visible; display: block; border-radius: 0; }
  .tile.pc.moving, .tile.pc.here { box-shadow: none; }
  .disp { position: absolute; box-sizing: border-box; border-radius: 6px; border: 2px solid var(--live); background: color-mix(in srgb, var(--live) 16%, var(--surface));
    display: flex; flex-direction: column; align-items: center; justify-content: center; gap: 2px; padding: 2px; overflow: hidden; }
  .tile.pc.quiet .disp { border-style: dashed; border-color: var(--faint); background: color-mix(in srgb, var(--faint) 10%, var(--surface)); }
  .tile.pc.here .disp { box-shadow: 0 0 0 3px color-mix(in srgb, var(--ok) 55%, transparent); border-color: var(--ok); }
  .tile.pc.moving .disp { box-shadow: 0 6px 18px rgb(0 0 0 / .25); }
  .tile.pc:focus-visible { box-shadow: none; }
  .tile.pc:focus-visible .disp { box-shadow: 0 0 0 3px var(--surface), 0 0 0 5px var(--live); }
  .tile.one b { font-size: 15px; font-weight: 600; }
  .no { position: absolute; left: 6px; top: 3px; font-size: 12px; font-weight: 600; color: var(--muted); }
  .lay { display: flex; flex-wrap: wrap; gap: 2px 14px; }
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
  .sel.wide { max-width: 240px; }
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
  .admin-pw { display: flex; gap: 8px; margin-top: 6px; }
  .admin-pw input { flex: 1; min-width: 0; }
</style>
