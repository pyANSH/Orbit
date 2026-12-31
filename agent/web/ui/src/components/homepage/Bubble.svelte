<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // One device as a ring on Home: on the orbit (Rings), or as a pill with its name beside it (One line).
  // Click → the device view; files dropped on a phone or computer are sent to it.
  import Icon from '../Icon.svelte';
  import OrbitRing from '../OrbitRing.svelte';
  import { deviceCell } from '../../lib/devicecell.svelte';
  import { openDevice } from '../../lib/ui.svelte';
  import type { Device } from '../../lib/types';

  // size: the ring's diameter. label: 'under' / 'over' the ring (the orbit), 'beside' it (a pill), 'none' (a moon: the name is its tooltip).
  let { d, size = 56, label = 'under', hero = false }: { d: Device; size?: number; label?: 'under' | 'over' | 'beside' | 'none'; hero?: boolean } = $props();
  const c = deviceCell(() => d);
  const sub = $derived(c.warn ? c.base : c.bat ? `${c.bat.lv}%` : c.off ? 'Offline' : '');
</script>

<div class="bb l-{label}" class:off={c.off} class:drop={c.drop} class:warn={c.warn} data-card data-id={d.id} role="group" aria-label={c.name} ondragover={c.over} ondragleave={c.leave} ondrop={c.dropped}>
  <button type="button" class="open press" onclick={() => openDevice(d.id)} aria-label={`${c.label}. Open controls`} title={label === 'none' ? `${c.name} · ${c.meta}` : undefined}>
    <OrbitRing ring={c.ring} icon={c.icon} pic={c.pic} {size} {hero} state={c.state} key={d.id} />
    {#if label !== 'none'}
      <span class="tx">
        <span class="name">{c.name}</span>
        {#if hero}<span class="sub">{c.here} · {c.base}</span>
        {:else if sub}<span class="sub" class:w={c.warn}>{#if c.ring.charging}<Icon name="wake" size={10} stroke={2.4} />{/if}{sub}</span>{/if}
      </span>
    {/if}
  </button>
  {#if c.drop}<span class="dropl" aria-hidden="true"><Icon name="upload" size={16} /></span>{/if}
</div>

<style>
  .bb { position: relative; display: inline-grid; }
  .open { position: relative; display: grid; justify-items: center; border-radius: 999px; }
  .tx { display: grid; justify-items: center; line-height: 1.2; text-align: center; }
  .name { font-size: var(--fs-meta); font-weight: 500; color: var(--text); overflow-wrap: anywhere; display: -webkit-box; -webkit-box-orient: vertical; -webkit-line-clamp: 2; line-clamp: 2; overflow: hidden; }
  .sub { display: inline-flex; align-items: center; gap: 2px; font-size: 11px; color: var(--muted); white-space: nowrap; }
  .sub.w { color: var(--warn); }
  .sub :global(.icon) { color: var(--live); }
  .off .name { color: var(--muted); }
  /* on the orbit: the name hangs under (or over) the ring without moving it */
  .l-under .tx, .l-over .tx { position: absolute; left: 50%; translate: -50% 0; width: max-content; max-width: 104px; }
  .l-under .tx { top: calc(100% + 5px); }
  .l-over .tx { bottom: calc(100% + 5px); }
  /* a pill: ring, then name and battery */
  .l-beside .open { grid-auto-flow: column; align-items: center; gap: 9px; padding: 5px 14px 5px 6px; background: var(--hp-panel, var(--surface)); border: 1px solid var(--hp-edge, transparent); text-align: left; }
  .l-beside .open:hover { background: color-mix(in srgb, var(--text) 7%, var(--hp-panel, var(--surface))); }
  .l-beside .tx { justify-items: start; text-align: left; }
  .l-beside .name { font-size: 13px; max-width: 16em; }
  .drop .open { outline: 2px solid var(--live); outline-offset: 2px; }
  .dropl { position: absolute; inset: 0; display: grid; place-items: center; border-radius: 999px; background: color-mix(in srgb, var(--bg) 70%, transparent); color: var(--live); pointer-events: none; }
</style>
