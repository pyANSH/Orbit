<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // An accessory inside its host's card on Home (Groups): a small ring, its name, battery and where it is, its one
  // action (ring it, or open Find Hub) and a map pin when it dropped off somewhere. Click → its device view.
  import Icon from '../Icon.svelte';
  import OrbitRing from '../OrbitRing.svelte';
  import { deviceCell } from '../../lib/devicecell.svelte';
  import { openDevice } from '../../lib/ui.svelte';
  import type { Device } from '../../lib/types';

  let { d }: { d: Device } = $props();
  const c = deviceCell(() => d);
</script>

<div class="ar" class:off={c.off} data-card data-id={d.id}>
  <button type="button" class="open press" onclick={() => openDevice(d.id)} aria-label={`${c.label}. Open controls`}>
    <OrbitRing ring={c.ring} icon={c.icon} pic={c.pic} size={36} state={c.state} key={d.id} />
    <span class="tx">
      <span class="name">{c.name}</span>
      <span class="meta" class:warn={c.warn}>{c.meta}</span>
    </span>
  </button>
  {#if c.spot}
    <button type="button" class="ib sm press" class:lost={c.lost} onclick={c.showSpot} title="Show where it was last connected" aria-label={`Show where ${c.name} was last connected on a map`}><Icon name="map_pin" size={15} /></button>
  {/if}
  {#if c.action}
    <button type="button" class="ib sm press" class:on={c.ringing} disabled={c.actionOff} onclick={c.tap} aria-label={`${c.actionLabel} ${c.name}`} title={c.findHub ? 'Open Find Hub' : c.actionLabel}><Icon name={c.actionIcon} size={15} /></button>
  {/if}
</div>

<style>
  .ar { display: flex; align-items: center; gap: 2px; min-width: 0; border-radius: 12px; margin: 0 -6px; padding: 0 2px 0 0; }
  .ar:hover { background: color-mix(in srgb, var(--text) 5%, transparent); }
  .open { display: flex; align-items: center; gap: 10px; flex: 1; min-width: 0; padding: 5px 6px; border-radius: 12px; }
  .tx { display: grid; min-width: 0; line-height: 1.25; }
  .name { font-size: 13px; font-weight: 500; overflow-wrap: anywhere; }
  .meta { font-size: var(--fs-meta); color: var(--muted); overflow-wrap: anywhere; }
  .meta.warn, .lost { color: var(--warn); }
  .off .name { color: var(--muted); }
</style>
