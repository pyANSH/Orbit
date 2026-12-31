<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Mini player: what's playing (playing devices first). Tap → the full player.
  import Icon from './Icon.svelte';
  import { safeArt } from '../lib/core';
  import { saver } from '../lib/saver.svelte'; // Orbit power saver (PROTOCOL 18)
  import { nameOf } from '../lib/devices';
  import { visibleMedia } from '../lib/privacy';
  import { priv } from '../lib/privacy.svelte';
  import { media, players } from '../lib/store.svelte';
  import { openSheet } from '../lib/ui.svelte';

  const list = $derived(players());
  const d = $derived(list[0]);
  const m = $derived(visibleMedia(d?.media || {},priv.v?.on !== false));
  const playing = $derived(m.state === 'playing');
  const art = $derived(saver.on ? '' : safeArt(m.art)); // Orbit power saver: no cover art
</script>

{#if d && (m.title || m.app)}
  <div class="mini" class:on={playing}>
    <button type="button" class="open press" onclick={() => openSheet('player', d.id)} aria-label={`Now playing on ${nameOf(d)}: ${m.title || m.app}. Open the player`}>
      <span class="art">{#if art}<img src={art} alt="" draggable="false" />{:else}<Icon name="music" size={16} />{/if}</span>
      <span class="tx"><b>{m.title || m.app}</b><small>{[m.artist, nameOf(d)].filter(Boolean).join(' · ')}{list.length > 1 ? ` · +${list.length - 1}` : ''}</small></span>
    </button>
    <button type="button" class="ib press" disabled={!m.canPrev} onclick={() => media(d, 'previous')} aria-label="Previous"><Icon name="previous" size={16} /></button>
    <button type="button" class="pp press" onclick={() => media(d, 'play_pause')} aria-label={playing ? 'Pause' : 'Play'}><Icon name={playing ? 'pause' : 'play'} size={16} /></button>
    <button type="button" class="ib press" disabled={!m.canNext} onclick={() => media(d, 'next')} aria-label="Next"><Icon name="next" size={16} /></button>
  </div>
{/if}

<style>
  .mini {
    width: min(100%, 520px); margin: auto;
    display: flex; align-items: center; gap: 2px; padding: 6px 8px 6px 6px; border-radius: 22px;
    background: var(--glass); backdrop-filter: blur(20px) saturate(1.4); border: 1px solid color-mix(in srgb, var(--line) 80%, transparent);
    box-shadow: 0 18px 40px -16px #000c; animation: rise var(--dur-smooth) var(--ease-smooth);
  }
  @media (prefers-reduced-motion: reduce) { .mini { animation: none; } }
  @keyframes rise { from { transform: translateY(30px); opacity: 0; } }
  .open { display: flex; align-items: center; gap: 10px; flex: 1; min-width: 0; border-radius: 16px; padding-right: 6px; }
  .art { width: 40px; height: 40px; border-radius: 12px; background: var(--raised); display: grid; place-items: center; overflow: hidden; flex: none; color: var(--muted); }
  .art img { width: 100%; height: 100%; object-fit: cover; }
  .tx { display: grid; min-width: 0; }
  .tx b, .tx small { white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
  .tx b { font-size: 13px; font-weight: 600; }
  .tx small { font-size: 11px; color: var(--muted); }
  .pp { display: grid; place-items: center; width: 34px; height: 34px; border-radius: 50%; background: var(--accent); color: var(--accent-text); flex: none; }
</style>
