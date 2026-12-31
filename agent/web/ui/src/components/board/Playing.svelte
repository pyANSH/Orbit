<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  import MediaCard from '../MediaCard.svelte';
  import type { Device } from '../../lib/types';
  let { d, active, mask = false, pw, ph, cover }: { d: Device; active: boolean; mask?: boolean; pw: number; ph: number; cover: boolean } = $props();
  const big = $derived(ph > 280), side = $derived(big && pw > 560);
</script>
<div class="playing" class:low={!big} class:side class:cover={big && !side && cover && !mask}><MediaCard {d} big={big} showDevice running={active}/></div>
<style>
  .playing { height:100%; display:grid; }
  .playing :global(.mc) { height:100%; background:none; border-radius:20px; }
  /* one row: the cover at the left, what plays and its buttons beside it */
  .low :global(.mc) { grid-template:minmax(0,1fr) auto 40px / auto auto minmax(0,1fr); gap:0 14px; padding:14px; }
  .low :global(.art) { grid-row:1 / 4; width:min(118px,100cqh - 28px); height:auto; aspect-ratio:1; border-radius:12px; align-self:center; background:var(--raised); }
  .low :global(.tx) { grid-column:2 / -1; align-self:center; gap:2px; }
  .low :global(.tl) { grid-column:2 / -1; grid-row:2; gap:8px; }
  .low :global(.ctl) { grid-column:2; grid-row:3; align-self:end; margin-left:-8px; }
  .low :global(.out) { grid-column:3; grid-row:3; justify-self:end; align-self:end; margin-bottom:5px; padding:3px 8px; background:none; }
  .low :global(.out:hover) { background:var(--raised); }
  .playing:not(.low) :global(.big) { padding:14px 16px; gap:8px; align-content:end; justify-items:stretch; text-align:left; grid-template-rows:minmax(0,1fr); }
  .playing:not(.low) :global(.big .art) { width:auto; height:100%; min-height:0; max-width:100%; justify-self:center; border-radius:14px; box-shadow:none; }
  .playing:not(.low) :global(.big .ctl) { justify-content:center; }
  .playing:not(.low) :global(.big .pp) { width:44px; height:44px; }
  .playing:not(.low) :global(.big .tx b) { font-size:17px; }
  .side :global(.big) { grid-template:minmax(0,1fr) auto auto auto / auto minmax(0,1fr); gap:8px 24px; padding:20px; }
  .side :global(.big .art) { grid-row:1 / 5; height:100%; aspect-ratio:1; }
  .side :global(.big > :not(.art)) { grid-column:2; }
  .side :global(.big .tx) { align-self:end; }
  .side :global(.big .tx b) { font-size:24px; white-space:normal; }
  /* on the card only: its output menu is beside it and keeps the solid colours */
  .cover :global(.mc) { --muted:#ffffffc4; --text:#fff; --raised:#ffffff24; --raised-hover:#ffffff3a; --surface:#ffffff1f; --line:#ffffff40; --accent:#fff; --accent-text:#0a0a0a; color:#fff; }
  .cover :global(.big) { position:relative; isolation:isolate; overflow:hidden; }
  .playing.cover :global(.big .art) { position:absolute; inset:0; z-index:-1; width:100%; max-width:none; height:100%; aspect-ratio:auto; border-radius:0; background:#26262b; }
  .cover :global(.big .art)::after { content:''; position:absolute; inset:0; background:linear-gradient(#0000 20%,#000a 58%,#000e 80%,#000f); }
  .cover :global(.big .tx) { grid-row:1; align-self:end; }
</style>
