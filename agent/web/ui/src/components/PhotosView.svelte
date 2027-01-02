<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // A phone's photos on this PC (docs/PROTOCOL.md 45). Lazy chunk (sheet "photos", arg = device id). Pages of
  // GET /api/devices/{id}/photos (newest first, 60 at a time, the next one when the end scrolls into view), grouped
  // by day; thumbnails come from this PC (…/{mid}/thumb, kept from the page). A photo opens full size
  // (…/{mid}: a copy a browser shows; videos play), ← / → move, Save keeps the original in Downloads\Orbit, Delete
  // asks the phone, where Android's own confirmation decides. Dragging a tile out saves the original there too
  // (Chromium's DownloadURL). Pure parts: lib/photos.ts.
  import { onMount } from 'svelte';
  import Icon from './Icon.svelte';
  import { api, enc, post, type ApiError } from '../lib/api';
  import { nameOf } from '../lib/devices';
  import {
    PHOTO_FILTERS, deleteUrl, details, dragUrl, duration, groupByDay, listPhotos, mergePage, needMore, neighbour, photoUrl,
    photosError, saveUrl, thumbUrl, afterDelete, type PhotoFilter, type PhotoItem,
  } from '../lib/photos';
  import { byId } from '../lib/store.svelte';
  import { backPage, enterPage, toast, ui } from '../lib/ui.svelte';

  let { id }: { id: string } = $props();
  const iphone = $derived(byId(id)?.os === 'ios');
  const name = $derived(nameOf(byId(id)) || 'the phone');

  let filter = $state<PhotoFilter>('all');
  let items = $state<PhotoItem[]>([]);
  let next = $state(''), loading = $state(false), done = $state(false);
  let err = $state<{ text: string; retry: boolean } | null>(null);
  let open = $state(-1); // lightbox index
  let busy = $state(''), saved = $state(''), asking = $state(false), full = $state(false), fullErr = $state('');
  let sentinel = $state<HTMLElement>(), scroller = $state<HTMLElement>();
  let gen = 0; // a filter change or reload makes older answers stale

  const groups = $derived(groupByDay(items));
  const cur = $derived(open >= 0 ? items[open] : undefined);

  async function load(reset = false) {
    if (loading && !reset) return;
    const g = reset ? ++gen : gen;
    if (reset) { items = []; next = ''; done = false; err = null; open = -1; }
    if (done) return;
    loading = true;
    try {
      const p = await listPhotos(id, filter, next);
      if (g !== gen) return;
      items = mergePage(items, p.items);
      next = p.next;
      done = !p.next;
      err = null;
    } catch (e) {
      if (g !== gen) return;
      const x = e as ApiError;
      err = photosError(x.status, x.message, name);
    } finally {
      if (g === gen) loading = false;
    }
    // A first page that doesn't fill the window: the end is still in view, so the observer won't fire again.
    if (g === gen && !err && !done && sentinel && scroller &&
      sentinel.getBoundingClientRect().top < scroller.getBoundingClientRect().bottom + 600) queueMicrotask(() => load());
  }

  function setFilter(f: PhotoFilter) {
    if (f === filter) return;
    filter = f;
    scroller?.scrollTo({ top: 0 });
    load(true);
  }

  // ---- lightbox ----
  function show(i: number) { open = i; saved = ''; asking = false; full = false; fullErr = ''; if (needMore(i, items.length, next)) load(); }
  function move(dir: number) {
    const i = neighbour(open, dir, items.length);
    if (i >= 0) show(i);
  }
  function close() { open = -1; asking = false; }

  async function save(p: PhotoItem) {
    busy = 'save';
    try {
      const r = await post<{ name: string }>(saveUrl(id, p.id), {}, { timeout: 30 * 60000 });
      saved = r.name;
      toast(`Saved to Downloads/Orbit · ${r.name}`);
    } catch (e) { toast((e as Error).message, { error: true }); }
    finally { busy = ''; }
  }
  async function reveal() {
    try { await post('/api/photos/show', { name: saved }); } catch (e) { toast((e as Error).message, { error: true }); }
  }
  async function remove(p: PhotoItem) {
    const pid = p.id; // the user may close the lightbox or move on while the phone asks
    busy = 'delete';
    try {
      const r = await post<{ deleted: string[] }>(deleteUrl(id), { ids: [pid] }, { timeout: 4 * 60000 });
      const gone = Array.isArray(r.deleted) ? r.deleted : [];
      if (!gone.includes(pid)) { toast(`Not deleted on ${name}`); return; }
      const showing = open >= 0 ? items[open]?.id : undefined;
      const after = afterDelete(items, gone, pid, showing);
      items = after.items;
      toast(`Moved to ${name}’s trash`);
      if (showing === undefined) return; // the lightbox was closed meanwhile: leave it closed
      if (after.open < 0) close();
      else if (showing === pid) show(after.open); // still on the deleted one: the next photo
      else open = after.open; // moved on: stay on that photo (its index may have shifted)
    } catch (e) { toast((e as Error).message, { error: true }); }
    finally { busy = ''; asking = false; }
  }

  function onDrag(e: DragEvent, p: PhotoItem) {
    e.dataTransfer?.setData('DownloadURL', dragUrl(p, id, location.origin));
  }

  // Capture phase: the lightbox takes ←/→/Esc before the app's own Esc closes the whole sheet.
  function onKey(e: KeyboardEvent) {
    if (open < 0 || e.ctrlKey || e.metaKey || e.altKey) return;
    if (e.key === 'Escape') { e.preventDefault(); e.stopImmediatePropagation(); if (asking) asking = false; else close(); }
    else if (e.key === 'ArrowLeft') { e.preventDefault(); move(-1); }
    else if (e.key === 'ArrowRight') { e.preventDefault(); move(1); }
  }

  onMount(() => {
    load(true);
    window.addEventListener('keydown', onKey, true);
    const io = new IntersectionObserver((es) => { if (es.some((x) => x.isIntersecting) && !err) load(); }, { root: scroller, rootMargin: '600px' });
    if (sentinel) io.observe(sentinel);
    return () => { window.removeEventListener('keydown', onKey, true); io.disconnect(); gen++; };
  });
</script>

<div class="ph board-page" {@attach enterPage} tabindex="-1" {@attach (el) => { el.focus({ preventScroll: true }); }} role="dialog" aria-label={`${name}’s photos`}>
  <div class="bar">
    {#if ui.canBack}<button type="button" class="ib sm" onclick={backPage} aria-label="Back"><Icon name="chevron_left" /></button>{/if}
    <span class="nm" title={name}><Icon name="image" size={15} />{name}’s photos</span>
    <div class="chips" role="radiogroup" aria-label="Show">
      {#each PHOTO_FILTERS as f (f.id)}
        <button type="button" class="chip" role="radio" aria-checked={filter === f.id} class:on={filter === f.id} onclick={() => setFilter(f.id)}>{f.label}</button>
      {/each}
    </div>
    <button type="button" class="ib sm" onclick={() => load(true)} disabled={loading} title="Refresh" aria-label="Refresh"><Icon name="refresh" size={16} /></button>
  </div>

  <div class="body" bind:this={scroller}>
    {#each groups as g, gi (gi + g.label)}
      <h3 class="day">{g.label}</h3>
      <div class="grid">
        {#each g.items as p (p.id)}
          {@const i = items.indexOf(p)}
          <button type="button" class="tile press" draggable="true" ondragstart={(e) => onDrag(e, p)} onclick={() => show(i)}
            title={p.name} aria-label={`${p.video ? 'Video' : 'Photo'} ${p.name}`}>
            {#if p.hasThumb}<img src={thumbUrl(id, p.id)} alt="" loading="lazy" decoding="async" draggable="false" />
            {:else}<span class="ph-ic"><Icon name={p.video ? 'film' : 'image'} size={22} /></span>{/if}
            {#if p.video}<span class="dur"><Icon name="play" size={11} />{duration(p.durMs)}</span>{/if}
          </button>
        {/each}
      </div>
    {/each}

    {#if err}
      <div class="st err" role="alert">
        <span>{err.text}</span>
        {#if err.retry}<button type="button" class="btn sm press" onclick={() => (items.length ? load() : load(true))}>Try again</button>{/if}
      </div>
    {:else if loading}
      <div class="st" role="status"><span class="spin"></span><span>{items.length ? 'Loading more…' : `Asking ${name}…`}</span></div>
    {:else if done && !items.length}
      <div class="st" role="status"><span>No {filter === 'all' ? 'photos or videos' : PHOTO_FILTERS.find((f) => f.id === filter)?.label.toLowerCase()} on {name}.</span></div>
    {/if}
    <div class="sentinel" bind:this={sentinel} aria-hidden="true"></div>
  </div>

  {#if cur}
    <div class="lb" role="dialog" aria-modal="true" aria-label={cur.name}>
      <div class="lbar">
        <span class="nm"><span class="t">{cur.name}</span><small>{details(cur)}</small></span>
        {#if saved}<button type="button" class="btn sm ghost press" onclick={reveal}><Icon name="folder" size={14} />Show in folder</button>{/if}
        <button type="button" class="btn sm press" disabled={!!busy} aria-busy={busy === 'save'} onclick={() => save(cur)} title="Save the original to Downloads/Orbit">
          {#if busy === 'save'}<span class="spin"></span>{:else}<Icon name="download" size={14} />{/if}Save to PC</button>
        {#if !iphone}<button type="button" class="btn sm ghost danger press" disabled={!!busy} onclick={() => (asking = true)}><Icon name="trash" size={14} />Delete</button>{/if}
        <span class="sep"></span>
        <button type="button" class="ib sm" onclick={close} title="Back to the grid · Esc" aria-label="Back to the grid"><Icon name="close" size={16} /></button>
      </div>
      <div class="stage">
        <button type="button" class="nav l" disabled={open <= 0} onclick={() => move(-1)} aria-label="Previous · ←"><Icon name="chevron_left" size={22} /></button>
        {#key cur.id}
          {#if cur.video}
            <!-- svelte-ignore a11y_media_has_caption -->
            <video src={photoUrl(id, cur.id)} controls autoplay poster={cur.hasThumb ? thumbUrl(id, cur.id) : undefined}
              onerror={() => (fullErr = 'This video can’t play here. Save it to the PC instead.')}></video>
          {:else}
            {#if cur.hasThumb && !full}<img class="pre" src={thumbUrl(id, cur.id)} alt="" />{/if}
            <img class="full" class:ready={full} src={photoUrl(id, cur.id)} alt={cur.name}
              onload={() => (full = true)} onerror={() => (fullErr = `Couldn’t get it from ${name}. Try again, or save it to the PC.`)} />
            {#if !full && !fullErr}<span class="ld"><span class="spin"></span></span>{/if}
          {/if}
        {/key}
        {#if fullErr}<div class="st err over" role="alert">{fullErr}</div>{/if}
        <button type="button" class="nav r" disabled={open >= items.length - 1} onclick={() => move(1)} aria-label="Next · →"><Icon name="chevron_right" size={22} /></button>
      </div>
      {#if asking}
        <div class="ask" role="alertdialog" aria-label="Delete">
          {#if busy === 'delete'}
            <span class="spin"></span><span class="grow">Confirm it on {name}…</span>
          {:else}
            <span class="grow">Delete <b>{cur.name}</b> from {name}? You’ll confirm on the phone; it goes to the phone’s trash.</span>
            <button type="button" class="btn sm ghost press" onclick={() => (asking = false)}>Cancel</button>
            <button type="button" class="btn sm danger press" onclick={() => remove(cur)}>Ask {name}</button>
          {/if}
        </div>
      {/if}
    </div>
  {/if}
</div>

<style>
  .ph { display: flex; flex-direction: column; color: var(--text); }
  .bar, .lbar { display: flex; align-items: center; gap: 6px; min-height: 44px; padding: 0 8px; background: var(--glass); backdrop-filter: blur(16px); border-bottom: 1px solid var(--line); }
  .nm { flex: 1; min-width: 0; display: flex; align-items: center; gap: 8px; padding: 0 6px; font-size: 13px; font-weight: 500; overflow: hidden; white-space: nowrap; text-overflow: ellipsis; }
  .lbar .nm { flex-direction: column; align-items: flex-start; gap: 0; }
  .nm .t { max-width: 100%; overflow: hidden; text-overflow: ellipsis; }
  .nm small { color: var(--muted); font-size: 12px; font-weight: 400; max-width: 100%; overflow: hidden; text-overflow: ellipsis; }
  .chips { display: flex; gap: 4px; overflow-x: auto; }
  .chip { height: 28px; padding: 0 11px; border-radius: 999px; border: 1px solid var(--line); background: transparent; color: var(--muted); font-size: 12.5px; cursor: pointer; white-space: nowrap; }
  .chip.on { background: var(--accent); border-color: var(--accent); color: var(--accent-text); }
  .sep { width: 1px; height: 18px; margin: 0 4px; background: var(--line); }
  .body { flex: 1; min-height: 0; overflow-y: auto; padding: 4px 16px 24px; }
  .day { margin: 16px 2px 8px; font-size: 13px; font-weight: 600; color: var(--muted); }
  .grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(118px, 1fr)); gap: 4px; }
  .tile { position: relative; aspect-ratio: 1; padding: 0; border: 0; border-radius: 6px; overflow: hidden; background: var(--raised); cursor: zoom-in; }
  .tile img { width: 100%; height: 100%; object-fit: cover; display: block; }
  .tile:focus-visible { outline: 2px solid var(--accent); outline-offset: 2px; }
  .ph-ic { display: grid; place-items: center; width: 100%; height: 100%; color: var(--muted); }
  .dur { position: absolute; right: 5px; bottom: 5px; display: flex; align-items: center; gap: 3px; padding: 1px 6px; border-radius: 6px; background: #000a; color: #fff; font-size: 11px; font-variant-numeric: tabular-nums; }
  .st { display: flex; align-items: center; justify-content: center; gap: 10px; padding: 24px 12px; font-size: 13px; color: var(--muted); text-align: center; }
  .st.err { color: var(--bad); flex-wrap: wrap; overflow-wrap: anywhere; }
  .sentinel { height: 1px; }
  .lb { position: fixed; inset: 0; z-index: 46; display: flex; flex-direction: column; background: #0b0b0d; }
  .stage { position: relative; flex: 1; min-height: 0; display: grid; place-items: center; overflow: hidden; }
  .stage img, .stage video { grid-area: 1 / 1; max-width: calc(100% - 112px); max-height: calc(100% - 24px); object-fit: contain; }
  .stage .pre { width: min(70vw, 70vh); height: auto; filter: blur(2px); opacity: .7; }
  .stage .full { opacity: 0; }
  .stage .full.ready { opacity: 1; }
  .ld { grid-area: 1 / 1; }
  .over { position: absolute; bottom: 16px; left: 50%; transform: translateX(-50%); padding: 10px 14px; border-radius: 12px; background: var(--raised); }
  .nav { position: absolute; top: 50%; transform: translateY(-50%); width: 44px; height: 64px; border: 0; border-radius: 12px; background: #ffffff14; color: #fff; display: grid; place-items: center; cursor: pointer; }
  .nav:disabled { opacity: .2; cursor: default; }
  .nav.l { left: 8px; }
  .nav.r { right: 8px; }
  .ask { display: flex; align-items: center; gap: 10px; padding: 10px 14px; background: var(--raised); border-top: 1px solid var(--line); font-size: 13px; }
  .grow { flex: 1; min-width: 0; }
  @media (max-width: 520px) {
    .body { padding: 4px 8px 24px; }
    .grid { grid-template-columns: repeat(auto-fill, minmax(92px, 1fr)); }
    .stage img, .stage video { max-width: 100%; }
    .nav { width: 36px; }
  }
</style>
