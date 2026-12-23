<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Settings → Control screen: the desktop clock (PROTOCOL 58, Windows, off by default): the control screen's page on
  // the desktop behind the windows, for a PC without a spare screen.
  import { onMount } from 'svelte';
  import Icon from './Icon.svelte';
  import { PLACES, PLACE_NAMES, SIZES, SIZE_NAMES, getDesk, putDesk, type DeskView } from '../lib/music';
  import { toast } from '../lib/ui.svelte';

  let dv = $state<DeskView | null>(null), busy = $state(false);
  async function load() {
    try { dv = await getDesk(); } catch { /* an older agent: no rows */ }
  }
  onMount(() => {
    load();
    const i = setInterval(() => { if (document.visibilityState === 'visible') load(); }, 5000);
    return () => clearInterval(i);
  });
  async function step(f: () => Promise<unknown>, msg = '') {
    busy = true;
    try { await f(); if (msg) toast(msg); } catch (e) { toast((e as Error).message, { error: true }); } finally { busy = false; load(); }
  }
  const setDesk = (p: Parameters<typeof putDesk>[0], msg = '') => step(() => putDesk(p), msg);
  const deskState = $derived.by(() => {
    const s = dv?.status;
    if (!s?.shown) return 'Off';
    if (s.error) return s.error;
    const where = s.windows === 1 ? 'On the desktop' : `On ${s.windows} displays`;
    const why: Record<string, string> = { covered: 'resting: windows cover it', fullscreen: 'resting: something is full screen' };
    return `${where}, behind your windows${s.paused ? ` · ${why[s.paused] || s.paused}` : ''}`;
  });
  const displayLabel = (d: DeskView['displays'][number], i: number) => `${d.primary ? 'Main display' : `Display ${i + 1}`} · ${d.w} × ${d.h}`;
</script>

{#if dv}
  <h3 class="label" id="s-deskclock">Desktop clock</h3>
  <div class="group">
    <div class="row" id="s-deskclock-on"><Icon name="clock" /><span class="grow">Show on the desktop<small>{dv.supported
      ? `For one screen: the control screen on your desktop, behind every window, above the wallpaper. Its clock, desk clock and music are the control screen’s settings; it rests while windows cover it. ${deskState}.`
      : 'Needs Windows with Microsoft Edge WebView2.'}</small></span>
      <button type="button" class="switch" role="switch" aria-checked={dv.enabled} aria-label="Show the clock on the desktop" disabled={busy || !dv.supported}
        onclick={() => setDesk({ enabled: !dv!.enabled }, dv!.enabled ? 'Desktop clock off' : 'Desktop clock on')}></button></div>
    {#if dv.enabled}
      <div class="row" id="s-deskclock-place"><label class="grow" for="dk-place">Where<small>A corner, or the whole desktop instead of the wallpaper.</small></label>
        <select id="dk-place" class="input" value={dv.place} disabled={busy} onchange={(e) => setDesk({ place: e.currentTarget.value })}>
          {#each PLACES as p (p)}<option value={p}>{PLACE_NAMES[p]}</option>{/each}
        </select></div>
      {#if dv.place !== 'full'}
        <div class="row" id="s-deskclock-size"><label class="grow" for="dk-size">Size</label>
          <select id="dk-size" class="input" value={dv.size} disabled={busy} onchange={(e) => setDesk({ size: e.currentTarget.value })}>
            {#each SIZES as z (z)}<option value={z}>{SIZE_NAMES[z]}</option>{/each}
          </select></div>
      {/if}
      <div class="row" id="s-deskclock-display"><label class="grow" for="dk-mon">Display</label>
        <select id="dk-mon" class="input" value={dv.monitor} disabled={busy} onchange={(e) => setDesk({ monitor: e.currentTarget.value })}>
          <option value="">Main display</option>
          {#if dv.displays.length > 1}<option value="all">Every display</option>{/if}
          {#each dv.displays as d, i (d.id)}{#if !d.primary}<option value={d.id}>{displayLabel(d, i)}</option>{/if}{/each}
        </select></div>
    {/if}
  </div>
{/if}
