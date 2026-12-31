<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  import Icon from '../Icon.svelte';
  import Row from '../kit/Row.svelte';
  import { deviceCell } from '../../lib/devicecell.svelte';
  import { openDevice } from '../../lib/ui.svelte';
  import type { Device } from '../../lib/types';
  let { d }: { d: Device } = $props();
  const c = deviceCell(() => d);
</script>
<Row title={c.name} sub={c.base} warn={c.warn} dim={c.off} value={c.bat && !c.off ? c.bat.lv+'%' : ''} onclick={e => openDevice(d.id,e.currentTarget as HTMLElement)}>
  {#snippet lead()}{#if c.pic}<img src={c.pic} alt="" draggable="false"/>{:else}<span class="box"><Icon name={c.icon} size={16}/></span>{/if}{/snippet}
  {#snippet trail()}
    {#if c.spot}<button type="button" class="ib sm" title="Show where it was last connected" aria-label="Show on a map" onclick={c.showSpot}><Icon name="map_pin" size={15}/></button>{/if}
    {#if c.action}<button type="button" class="ib sm" class:on={c.ringing} title={c.actionLabel} aria-label={c.actionLabel+' '+c.name} onclick={c.tap}><Icon name={c.actionIcon} size={15}/></button>{/if}
  {/snippet}
</Row>
<style>
  img { width:34px; height:34px; object-fit:contain; }
  .box { display:grid; place-items:center; width:34px; height:34px; border-radius:10px; background:var(--raised); }
</style>
