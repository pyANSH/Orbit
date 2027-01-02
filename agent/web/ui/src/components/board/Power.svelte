<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script module lang="ts">
  import { source } from '../../lib/widgetSource';
  import { getCoding, meterHistory, codingText, kwhText, money } from '../../lib/coding';
  const coding=source(getCoding,30000), history=source(meterHistory,120000);
</script>
<script lang="ts">
  import { dataFor } from '../../lib/widgetData.svelte';
  import type { WidgetProps } from '../../lib/widgets';
  import { extra, byId,selfId } from '../../lib/store.svelte';
  import { gamingText } from '../../lib/devices';
  import { saverHere,saverOf } from '../../lib/saver';
  import { codingHere,toggleGaming,toggleCoding,toggleSaver } from '../../lib/shortcuts.svelte';
  import { featureOn } from '../../lib/features.svelte';
  import { toggleDND,dndPaused } from '../../lib/dnd.svelte';
  import { priv,togglePrivacy } from '../../lib/privacy.svelte';
  import { host } from '../../lib/session.svelte';
  import { openSheet } from '../../lib/ui.svelte';
  import Pause from '../Pause.svelte';
  import Card from '../kit/Card.svelte';
  import Empty from '../kit/Empty.svelte';
  import Tile from '../kit/Tile.svelte';
  import Tiles from '../kit/Tiles.svelte';
  import Hogs from './Hogs.svelte';
  let { item,active,pw,ph }: WidgetProps=$props();
  const self=$derived(byId(selfId()));
  const data=dataFor(()=>active && (item.type==='meter'||item.type==='coding') && coding);
  const usage=dataFor(()=>active && item.type==='meter' && history);
  const time=$derived(active ? extra.tick : Date.now());
  const meter=$derived(data.value?.meter), own=$derived(meter?.source==='computer');
  // The last day by the hour; a tall card has room for the month below it.
  const hours=$derived(usage.value?.hours.slice(-24) || []), days=$derived(usage.value?.days || []);
  const bars=$derived(ph>220 && days.filter(d=>d.kwh>0).length>1
    ? days.map(d=>({kwh:d.kwh,name:new Date(d.day+'T12:00').toLocaleDateString([],{day:'numeric',month:'short'})}))
    : hours.map(x=>({kwh:x.kwh,name:new Date(x.at+':00').toLocaleTimeString([],{hour:'numeric'})})));
  const peak=$derived(Math.max(.0001,...bars.map(b=>b.kwh)));
  const profile=$derived(data.value?.config.profile);
  const does=$derived(profile ? [profile.keepAwake?'keeps '+host.here.replace(/^This/,'this')+' awake':'',profile.screenOffAfterMinutes?'turns the screen off after '+profile.screenOffAfterMinutes+' min':'',profile.powerSaver?'saves power':''].filter(Boolean).join(', ') : '');
</script>
{#if item.type==='hogs'}<Hogs {active} {ph}/>
{:else if item.type==='meter'}
  <Card title="Power meter" sub={pw>300?(ph>220 && bars.length>24?'Last 30 days':'Last 24 hours'):''} open={()=>openSheet('settings','cm-meter')}>
    {#if meter?.watts!=null || meter && meter.kwhToday>0}
      <div class="meter" class:tall={ph>220}>
        <div class="now">
          <p><b>{meter.watts!=null?(meter.watts<10?meter.watts.toFixed(1):Math.round(meter.watts)):'–'}</b> W</p>
          <small>{kwhText(meter.kwhToday)} today{own?'':' · '+money(meter.costToday,meter.currency)}</small>
        </div>
        {#if pw>260}
          <div class="chart" role="img" aria-label={'Energy used, '+bars.length+' readings, most '+kwhText(peak)}>
            {#each bars as b}<span title={b.name+': '+kwhText(b.kwh)}><i style:--p={b.kwh/peak}></i></span>{/each}
          </div>
        {/if}
      </div>
    {:else if data.error || meter?.error}<Empty icon="plug" text={data.error || meter?.error || ''} action="Check the meter" onclick={()=>openSheet('settings','cm-meter')}/>
    {:else if !data.value}<Empty busy text="Loading…"/>
    {:else}<Empty icon="plug" text={host.win?'Windows reports what it uses only on battery. A smart plug measures it always.':'This computer doesn’t report what it uses. A smart plug can measure it.'} action="Add a plug" onclick={()=>openSheet('settings','cm-meter')}/>{/if}
  </Card>
{:else if item.type==='coding'}
  <Card title="Coding mode" open={()=>openSheet('settings','feature:coding')}>
    {#snippet actions()}{#if codingHere(self)}<button role="switch" aria-label="Coding mode" type="button" class="switch" aria-checked={!!self?.codingMode?.on} onclick={toggleCoding}></button><i class="gap"></i>{/if}{/snippet}
    <p class="state" class:on={self?.codingMode?.on}>{codingText(self?.codingMode,true,time).replace('On · auto','On automatically')}</p>
    {#if does && pw>230}<p class="what">{does[0].toUpperCase()+does.slice(1)}{self?.codingMode?.on?'':' while agents work'}</p>{/if}
  </Card>
{:else}
  <Card title="Modes" inset={false}>
    <Tiles>
      <Tile icon="moon" name="Pause alerts" on={time>=0 && dndPaused()} onclick={toggleDND}/>
      {#if priv.v}<Tile icon="shield" name="Privacy" on={!!priv.v.on} disabled={priv.busy} onclick={togglePrivacy}/>{/if}
      {#if self && gamingText(self,time)}<Tile icon="gamepad" name="Gaming" on={!!self.gaming} onclick={toggleGaming}/>{/if}
      {#if codingHere(self) && featureOn('coding')}<Tile icon="leaf" name="Coding" on={!!self?.codingMode?.on} onclick={toggleCoding}/>{/if}
      {#if saverHere(self)}<Tile icon="eco" name="Power saver" on={saverOf(self)} onclick={toggleSaver}/>{/if}
      <span class="pause"><Pause/></span>
    </Tiles>
  </Card>
{/if}
<style>
  .meter { flex:1; min-height:0; display:flex; align-items:flex-end; gap:20px; }
  .tall { flex-direction:column; align-items:stretch; }
  .now { flex:none; }
  .now p { font-size:15px; color:var(--muted); line-height:1; }
  .now b { font-size:34px; font-weight:600; letter-spacing:-.02em; color:var(--text); font-variant-numeric:tabular-nums; }
  small, .what { font-size:12px; color:var(--muted); }
  .now small { display:block; margin-top:8px; }
  .chart { flex:1; min-width:0; min-height:0; align-self:stretch; display:flex; gap:3px; }
  .chart span { flex:1; display:flex; align-items:flex-end; border-radius:3px; }
  .chart i { width:100%; min-height:3px; height:calc(var(--p)*100%); border-radius:3px; background:color-mix(in srgb,var(--live) 60%,var(--raised)); }
  .chart span:hover i { background:var(--live); }
  .state { margin-top:auto; font-size:20px; font-weight:600; letter-spacing:-.01em; color:var(--muted); }
  .state.on { color:var(--live); }
  .what { margin-top:4px; }
  .gap { width:6px; }
  .pause { display:contents; }
  .pause :global(button) { display:flex; align-items:center; gap:10px; padding:0 12px; border-radius:14px; background:var(--raised); font-size:13px; font-weight:500; }
  .pause :global(button svg) { width:18px; height:18px; margin:0 1px; }
  .pause :global(button:hover) { background:var(--raised-hover); }
</style>
