<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  import DeviceGlyph from './DeviceGlyph.svelte';
  import { picOf } from '../lib/devicelook';
  import Icon from './Icon.svelte';
  import { ringOf } from '../lib/ring';
  import { kindIcon } from '../lib/devices';
  import type { Device } from '../lib/types';

  let { d, size = 34, ringing = false, state = '' }: { d: Device; size?: number; ringing?: boolean; state?: string } = $props();
  const ring = $derived(ringOf(d));
  const stroke = $derived(size < 40 ? 2.5 : size < 80 ? 3.5 : 6);
  const r = $derived((size - stroke - 1) / 2);
  const tone = $derived(ring.level === null ? 'faint' : !ring.charging && ring.level <= 15 ? 'bad' : ring.tone);
</script>
<span data-ring={d.id} aria-hidden="true" class:busy={state === 'busy'} style:width={size+'px'} style:height={size+'px'}>
  <svg width={size} height={size} fill="none" stroke-width={stroke}>
    <circle cx={size/2} cy={size/2} {r} stroke={ring.online ? 'var(--line)' : 'var(--offline)'} stroke-dasharray={ring.online ? undefined : '3 4'} />
    {#if ring.online && ring.fill}
      <circle cx={size/2} cy={size/2} {r} stroke={'var(--'+tone+')'} stroke-linecap="round" pathLength="100"
        stroke-dasharray="100" stroke-dashoffset={(1-ring.fill)*100} transform={'rotate(-90 '+size/2+' '+size/2+')'} />
    {/if}
  </svg>
  {#if ringing || state === 'done' || state === 'failed'}
    <Icon name={ringing ? 'bell' : state === 'done' ? 'check' : 'alert'} size={Math.round(size*.42)} />
  {:else}
    <DeviceGlyph {d} pic={picOf(d)} px={size - 2*stroke - 3} icon={kindIcon(d)} size={Math.round(size*.42)} />
  {/if}
  {#if ring.charging}<i><Icon name="plug" size={size < 40 ? 9 : 12} stroke={2.5} /></i>{/if}
</span>
<style>
  span, i { display: inline-grid; place-items: center; flex: none; }
  span { position: relative; }
  svg { position: absolute; inset: 0; }
  i { position: absolute; right: -1px; bottom: -1px; border-radius: 50%; background: var(--live); color: var(--bg);
    width: clamp(13px,32%,20px); aspect-ratio: 1; box-shadow: 0 0 0 2px var(--bg); }
  @media (prefers-reduced-motion: no-preference) { .busy svg { animation: spin .8s linear infinite; } }
</style>
