<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  import BoardRing from '../BoardRing.svelte';
  import Card from '../kit/Card.svelte';
  import Empty from '../kit/Empty.svelte';
  import Row from '../kit/Row.svelte';
  import Rows from '../kit/Rows.svelte';
  import AccessoryRow from './AccessoryRow.svelte';
  import DeviceCard from './DeviceCard.svelte';
  import Picture from './Picture.svelte';
  import { ringOf } from '../../lib/ring';
  import { deviceGroups } from '../../lib/homedevices';
  import { boardDevices, deviceFor } from '../../lib/board.svelte';
  import { isAcc, nameOf } from '../../lib/devices';
  import { batteryState } from '../../lib/core';
  import { conn, devices, selfId } from '../../lib/store.svelte';
  import { openDevice, openSheet } from '../../lib/ui.svelte';
  import type { WidgetProps } from '../../lib/widgets';

  let { item, pw, ph }: WidgetProps = $props();
  const group = $derived(deviceGroups(devices(),selfId()));
  // This computer, the phones, the other computers, what is offline, then the accessories
  const list = $derived.by(() => {
    const hosts = [...(group.self ? [group.self] : []),...group.phones,...group.computers,...group.more,...group.offline];
    return [...hosts.map(x => x.d),...hosts.flatMap(x => x.kids)];
  });
  const places = (w: number, h: number) => ({ n:Math.max(1,Math.floor((pw-16)/w)), room:Math.max(1,Math.floor((pw-16)/w))*Math.max(1,Math.floor((ph-50)/h)) });
  const d = $derived(deviceFor(item.option));
  const batteries = $derived(boardDevices().filter(d => batteryState(d.battery)));
  const size = $derived(ph > 240 ? 64 : 46), across = $derived(Math.max(1,Math.floor((pw-16)/(size+34))));
</script>

{#if !conn.loaded}<Empty busy text="Loading devices…"/>
{:else if item.type === 'devices'}
  <Card title="All devices" count={list.length} open={() => openSheet('settings','paired')} inset={false}>
    {#if !list.length}<Empty icon="pc" text="Pair a phone or another computer to see it here" action="Pair a device" onclick={() => openSheet('settings','pair')}/>
    {:else if item.style === 'rings' || item.style === 'cards'}
      {@const pics = item.style === 'cards' && ph > 200}
      {@const at = pics ? places(150,132) : places(104,96)}
      <div class="rings" style:--n={Math.min(at.n,list.length)}>
        {#each list.slice(0,at.room) as x (x.id)}
          <button type="button" class:off={!ringOf(x).online} title={nameOf(x)} onclick={e => openDevice(x.id,e.currentTarget)}>
            {#if pics && !isAcc(x)}<span class="pic"><Picture d={x} tight/></span>{:else}<span class:pic={pics}><BoardRing d={x} size={pics ? 64 : 46}/></span>{/if}
            <b>{nameOf(x)}</b><small>{batteryState(x.battery) ? batteryState(x.battery)!.lv+'%' : ringOf(x).online ? 'Online' : 'Offline'}</small>
          </button>
        {/each}
      </div>
    {:else}
      {@const at = places(300,48)}
      <div class="lines" style:--n={Math.min(at.n,list.length)}>{#each list.slice(0,at.room) as x (x.id)}<AccessoryRow d={x}/>{/each}</div>
    {/if}
  </Card>
{:else if item.type === 'battery'}
  <Card title="Batteries" count={batteries.length} inset={false}>
    {#if !batteries.length}<Empty icon="battery_medium" text="No device reports its battery yet"/>
    {:else if item.style === 'bars'}
      <Rows items={batteries} {ph}>
        {#snippet row(x)}{@const lv = batteryState(x.battery)!.lv}<Row title={nameOf(x)} value={lv+'%'} bar={lv/100} warn={lv<=20} onclick={() => openDevice(x.id)}/>{/snippet}
      </Rows>
    {:else}
      <div class="rings" style:--n={across}>
        {#each batteries.slice(0,across*Math.max(1,Math.floor((ph-50)/(size+44)))) as x (x.id)}
          <button type="button" title={nameOf(x)} onclick={() => openDevice(x.id)}><BoardRing d={x} {size}/><b>{batteryState(x.battery)!.lv}%</b><small>{nameOf(x)}</small></button>
        {/each}
      </div>
    {/if}
  </Card>
{:else if d}<DeviceCard {d} style={item.style} {pw} {ph}/>
{:else if item.option === '@phone'}<Empty icon="phone" text="No phone paired yet" action="Pair a phone" onclick={() => openSheet('settings','pair')}/>
{:else}<Empty icon="pc" text="This device isn’t here any more" action="Pair a device" onclick={() => openSheet('settings','pair')}/>{/if}

<style>
  .lines { display:grid; grid-template-columns:repeat(var(--n),minmax(0,1fr)); align-content:start; }
  .pic { display:grid; place-items:center; width:100%; height:78px; }
  .off { opacity:.6; }
  .rings { flex:1; display:grid; grid-template-columns:repeat(var(--n),minmax(0,1fr)); align-content:space-evenly; padding:0 8px 10px; }
  .rings button { display:grid; justify-items:center; gap:2px; padding:4px; border-radius:12px; min-width:0; font-size:12px; }
  .rings button:hover { background:var(--raised); }
  .rings b { font-weight:600; }
  .rings small { max-width:100%; overflow:hidden; text-overflow:ellipsis; white-space:nowrap; color:var(--muted); }
</style>
