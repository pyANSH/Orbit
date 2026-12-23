<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // The corner launcher: a small glass pill, bottom-left, with an orbiting dot — "What can Orbit do?" opens the
  // Tour; × hides it for good (the Tour stays in Settings → About and the header's help menu). It never covers
  // Home (it sits in the column's bottom padding) nor the mini player: while music plays it steps aside unless the
  // window is wide enough for both side by side. Fades out while a toast shows.
  import Icon from './Icon.svelte';
  import { players } from '../lib/store.svelte';
  import { hidePill, openGuide, toast, toastState } from '../lib/ui.svelte';

  const mini = $derived(players().some((d) => d.media?.title || d.media?.app));
  function hide() {
    hidePill();
    toast('The tour is in Settings → About');
  }
</script>

<div class="tp" class:mini class:away={!!toastState.cur}>
  <button type="button" class="go press" onclick={() => openGuide('tour')} aria-label="What can Orbithread do? Take the tour" title="What can Orbithread do?">
    <span class="orb" aria-hidden="true"><i></i></span>
    <span class="tx">What can Orbithread do?</span>
  </button>
  <button type="button" class="x press" onclick={hide} aria-label="Hide the tour button" title="Hide"><Icon name="close" size={12} stroke={2.4} /></button>
</div>

<style>
  .tp {
    position: fixed; left: 12px; bottom: 12px; z-index: 29; display: flex; align-items: center; gap: 0; padding: 3px;
    border-radius: 999px; background: var(--glass); backdrop-filter: blur(18px) saturate(1.4);
    border: 1px solid color-mix(in srgb, var(--line) 85%, transparent); box-shadow: 0 14px 30px -14px rgb(0 0 0 / .55);
    animation: in var(--dur-bouncy) var(--ease-bouncy) both 600ms;
    transition: opacity var(--dur-snappy) ease-out;
  }
  .tp.mini { display: none; }
  @media (min-width: 980px) { .tp.mini { display: flex; } }
  .tp.away { opacity: 0; pointer-events: none; }
  @keyframes in { from { transform: translateY(16px) scale(.9); opacity: 0; } }
  .go { display: inline-flex; align-items: center; gap: 8px; height: 30px; padding: 0 10px 0 4px; border-radius: 999px; font-size: 12.5px; font-weight: 500; color: var(--text); }
  .go:hover { background: var(--raised); }
  .orb { position: relative; display: grid; place-items: center; width: 24px; height: 24px; border-radius: 50%; background: color-mix(in srgb, var(--live) 16%, transparent); }
  .orb::before { content: ''; width: 8px; height: 8px; border-radius: 50%; background: var(--live); box-shadow: 0 0 8px var(--live); }
  .orb::after { content: ''; position: absolute; inset: 2px; border-radius: 50%; border: 1px solid color-mix(in srgb, var(--live) 45%, transparent); }
  .orb i { position: absolute; inset: 0; animation: spin 3.2s linear infinite; will-change: transform; }
  .orb i::before { content: ''; position: absolute; left: 50%; top: 0; width: 5px; height: 5px; margin-left: -2.5px; border-radius: 50%; background: var(--text); }
  @keyframes spin { to { transform: rotate(360deg); } }
  .x { display: grid; place-items: center; width: 24px; height: 24px; margin-right: 1px; border-radius: 50%; color: var(--muted); }
  .x:hover { background: var(--raised); color: var(--text); }
  @media (prefers-reduced-motion: reduce) { .orb i { animation: none; } }
</style>
