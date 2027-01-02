<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script module lang="ts">
  import { source, keyed } from '../../lib/widgetSource';
  import { loadShare, sm } from '../../lib/sharemouse.svelte';
  import { phoneIconUrl, loadPhoneApps, openPhoneAppWin } from '../../screen/phoneapps.svelte';
  const shared = source(async () => { await loadShare(); return true; });
  const apps = keyed(loadPhoneApps);
</script>
<script lang="ts">
  import { dataFor } from '../../lib/widgetData.svelte';
  import type { WidgetProps } from '../../lib/widgets';
  import { target, boardDevices } from '../../lib/board.svelte';
  import { canMirror, can, capsOf, isAcc, isSelf, nameOf, spotMap, ACT } from '../../lib/devices';
  import { extra, run, byId, openUrl, selfId, mods } from '../../lib/store.svelte';
  import { actionNeed } from '../../lib/gate.svelte';
  import { openDevice, openSheet } from '../../lib/ui.svelte';
  import { featureOn } from '../../lib/features.svelte';
  import { away } from '../../lib/away.svelte';
  import { notAtHome } from '../../lib/homefirst';
  import { clock, dayLabel } from '../../lib/meetings';
  import Picture from './Picture.svelte';
  import BoardRing from '../BoardRing.svelte';
  import { view, rectsOf, toPx, stateWords } from '../../lib/sharemouse';
  import MediaCard from '../MediaCard.svelte';
  import VolumeSlider from '../VolumeSlider.svelte';
  import Icon from '../Icon.svelte';
  import Card from '../kit/Card.svelte';
  import Empty from '../kit/Empty.svelte';
  import Row from '../kit/Row.svelte';
  import Rows from '../kit/Rows.svelte';
  import Tile from '../kit/Tile.svelte';
  import Tiles from '../kit/Tiles.svelte';
  import AccessoryRow from './AccessoryRow.svelte';

  let { item, active, h, pw, ph, mask }:WidgetProps=$props();
  const type=$derived(item.type), list=$derived(boardDevices()), sid=$derived(selfId());
  const self=$derived(byId(sid)), phone=$derived(target('apps',item.option));
  const d=$derived(target(type,item.option));
  let closing=$state('');
  let missing=$state<Record<string,boolean>>({});
  const appId=$derived(type==='apps' && active && phone?.online ? phone.id : '');
  const appList=dataFor(()=>appId ? apps(appId) : false);
  const sharing=dataFor(()=>type==='mouse' && active && shared);
  const time=$derived(new Date(active ? extra.tick : Date.now()));
  $effect(()=>{ if (active && type==='mouse') shared.changed(sm.tick); });
</script>

{#if type==='clock'}
  <div class="clock"><b>{time.toLocaleTimeString([],{hour:'numeric',minute:'2-digit'})}</b>
    <small>{time.toLocaleDateString([],{weekday:pw>220?'long':'short',day:'numeric',month:pw>220?'long':'short'})}</small>
    {#if h>1 || pw>300}<div class="rings">{#each list.slice(0,Math.max(1,Math.floor((pw-32)/42))) as x (x.id)}<button type="button" title={nameOf(x)} aria-label={nameOf(x)} onclick={()=>openDevice(x.id)}><BoardRing d={x}/></button>{/each}</div>{/if}
  </div>
{:else if type==='acc'}
  {@const items=list.filter(x=>isAcc(x) && x.kind!=='phone' && x.kind!=='tablet').sort((a,b)=>Number(!!b.online && b.connected!==false)-Number(!!a.online && a.connected!==false))}
  <Card title="Accessories" count={items.length} inset={false}>
    {#if items.length}<Rows {items} {ph}>{#snippet row(x)}<AccessoryRow d={x}/>{/snippet}</Rows>
    {:else}<Empty icon="headphones" text="Headphones, mice and keyboards connected to your devices show here"/>{/if}
  </Card>
{:else if type==='where'}
  {@const items=list.filter(x=>isAcc(x) && spotMap(x))}
  <Card title="Last seen" count={items.length} inset={false}>
    {#if items.length}
      <Rows {items} {ph}>
        {#snippet row(x)}
          {@const t=x.location?.time || x.lastConnected}
          <Row icon="map_pin" title={nameOf(x)} sub={mask?'Hidden by privacy mode':(t?dayLabel(new Date(t))+' at '+clock(t)+' · ':'')+'Open in Maps'} onclick={()=>openUrl(spotMap(x))}/>
        {/snippet}
      </Rows>
    {:else}<Empty icon="map_pin" text="Where an accessory was last connected shows here once your phone reports it"/>{/if}
  </Card>
{:else if type==='find'}
  {@const items=list.filter(x=>can(x,'ring',sid))}
  <Card title="Find" inset={false}>
    {#if items.length}<Tiles>{#each items as x (x.id)}
      {@const a=extra.ringing[x.id]?'ring_stop':'ring'}
      <Tile icon={ACT[a][1]} name={nameOf(x)} sub={a==='ring'?'Ring':'Stop'} on={a==='ring_stop' || undefined} disabled={notAtHome(x,away.on)} gate={actionNeed({id:x.id,name:nameOf(x)},a,{self:isSelf(x,sid),here:nameOf(self)})} onclick={()=>run(x,a)}/>
    {/each}</Tiles>
    {:else}<Empty icon="bell" text="None of your devices can ring from here right now"/>{/if}
  </Card>
{:else if type==='mouse'}
  <Card title="Shared mouse" open={()=>openSheet('settings','share-arrange')} inset={false}>
    {#if sm.err || sharing.error}<Empty icon="mouse" text={sm.err || sharing.error || ''} action="Open settings" onclick={()=>openSheet('settings','share-arrange')}/>
    {:else if !sm.share}<Empty busy text="Loading…"/>
    {:else if !sm.share.devices.length}<Empty icon="mouse" text="Move the pointer off this screen onto another one" action="Set it up" onclick={()=>openSheet('settings','share-arrange')}/>
    {:else}
      {@const share=sm.share}
      {@const v=view(share,Math.max(pw-32,1),Math.max(ph-44-14-Math.min(2,share.devices.length)*48,60))}
      {#if v.scale && ph>220}
        <button type="button" class="screens" aria-label="Arrange screens" onclick={()=>openSheet('settings','share-arrange')}>
          <svg viewBox={'0 0 '+v.w+' '+v.h} height={v.h} width="100%" aria-hidden="true">
            {#each share.screens as screen}
              {@const at=toPx(v,screen)}
              <rect x={at.x+1} y={at.y+1} width={Math.max(1,at.w-2)} height={Math.max(1,at.h-2)} rx="8" fill="var(--raised-hover)"/>
              <text x={at.x+at.w/2} y={at.y+at.h/2} font-size={Math.min(12,at.w/Math.max(6,(nameOf(self) || 'This PC').length*.65))}>{nameOf(self) || 'This PC'}</text>
            {/each}
            {#each share.devices as device}{#each rectsOf(share,device) as r}
              {@const at=toPx(v,r)}
              <rect x={at.x+1} y={at.y+1} width={Math.max(1,at.w-2)} height={Math.max(1,at.h-2)} rx="8" fill={device.state==='ready'?'color-mix(in srgb,var(--live) 22%,var(--raised))':'var(--raised)'}/>
              {#if at.w>46}<text x={at.x+at.w/2} y={at.y+at.h/2} font-size={Math.min(12,at.w/device.name.length*1.5)}>{device.name}</text>{/if}
            {/each}{/each}
          </svg>
        </button>
      {/if}
      <Rows items={share.devices} ph={ph>220?44+96:ph}>
        {#snippet row(x)}<Row icon={x.kind} title={x.name} sub={stateWords(x).short+(x.place?.edge?' · '+x.place.edge+' of this screen':'')} onclick={()=>openSheet('settings','share-arrange')}/>{/snippet}
      </Rows>
    {/if}
  </Card>
{:else if type==='apps'}
  <Card title="Phone apps" sub={phone && pw>300?nameOf(phone):''} open={phone?()=>openSheet('phoneapps',phone!.id):undefined} inset={false}>
    {#if !phone || !canMirror(phone)}<Empty icon="grid" text="Opens an Android phone’s apps in windows here. iPhones don’t allow it."/>
    {:else if !phone.online}<Empty icon="phone" text={nameOf(phone)+' is offline'}/>
    {:else if !appList.value}<Empty busy={!appList.error} icon="grid" text={appList.error || 'Loading apps…'} action={appList.error?'Try again':undefined} onclick={()=>apps(phone!.id).refresh()}/>
    {:else}
      {@const n=Math.max(2,Math.floor((pw-16)/78))}
      <div class="apps" style:--n={n}>{#each appList.value.slice(0,n*Math.max(1,Math.floor((ph-50)/84))) as app (app.pkg)}
        <button type="button" onclick={()=>openPhoneAppWin(phone!.id,app,'auto')}>
          {#if active && !missing[app.pkg]}<img alt="" width="40" height="40" src={phoneIconUrl(phone.id,app.pkg)} loading="lazy" onerror={()=>missing[app.pkg]=true}/>
          {:else}<Icon name={app.pkg.endsWith('camera')?'camera':app.pkg.endsWith('settings')?'settings':'grid'} size={30}/>{/if}
          <span>{app.label || app.pkg}</span>
        </button>
      {/each}</div>
    {/if}
  </Card>
{:else if type==='mixer'}
  {@const items=list.filter(x=>x.online && x.volume && capsOf(x,sid).has('volume'))}
  <Card title="Sound" open={()=>openSheet('player')} inset={false}>
    {#if items.length}<div class="mixer">{#each items.slice(0,Math.max(1,Math.floor((ph-52)/78))) as x (x.id)}
      <div><header><b>{nameOf(x)}</b><MediaCard d={x} outputOnly running={false}/></header><VolumeSlider d={x}/></div>
    {/each}</div>
    {:else}<Empty icon="speaker" text="No device here lets you set its volume right now"/>{/if}
  </Card>
{:else if !d}<Empty icon="pc" text="This device isn’t here any more"/>
{:else if type==='power'}
  {@const items=['wake','lock','sleep','screen_off','restart','shutdown'].filter(a=>can(d!,a,sid))}
  <Card title={nameOf(d)} open={e=>openDevice(d!.id,e.currentTarget as HTMLElement)} inset={false}>
    {#if closing}
      <div class="ask"><p>{ACT[closing][0]} {nameOf(d)}?</p><button type="button" class="btn sm ghost" onclick={()=>closing=''}>Cancel</button><button type="button" class="btn sm danger" onclick={()=>{ run(d!,closing); closing=''; }}>{ACT[closing][0]}</button></div>
    {:else if items.length}<Tiles min={pw>500?110:62}>{#each items as a (a)}
      <Tile stack icon={ACT[a][1]} name={ACT[a][0]} disabled={notAtHome(d,away.on)} gate={actionNeed({id:d!.id,name:nameOf(d)},a,{self:isSelf(d,sid),here:nameOf(self)})} onclick={()=>{ if(a==='restart'||a==='shutdown')closing=a; else run(d!,a); }}/>
    {/each}</Tiles>
    {:else}<Empty icon="power" text={d.online?'This device takes no power actions':'It’s offline'}/>{/if}
  </Card>
{:else if type==='volume'}
  <Card title="Volume" sub={pw>260?nameOf(d):''} inset>
    {#if d.online && d.volume && capsOf(d,sid).has('volume')}<div class="vol"><VolumeSlider {d}/></div>{:else}<Empty icon="volume_up" text={d.online?'Its volume can’t be set from here':'It’s offline'}/>{/if}
  </Card>
{:else if type==='view'}
  <Card title={nameOf(d)} open={e=>openDevice(d!.id,e.currentTarget as HTMLElement)} inset={false}>
    <div class="drawing"><Picture {d}/></div>
    <div class="foot">
      {#if canMirror(d) && featureOn('phone-screen') && mods().screen}<button type="button" class="btn" disabled={!d.online} onclick={()=>openSheet('mirror',d!.id)}>Open phone screen</button>
      {:else if mods().screen && capsOf(d,sid).has('screen')}<button type="button" class="btn" disabled={!d.online} onclick={()=>openSheet('screen',d!.id)}>{d.online?'Open its screen':'It’s offline'}</button>
      {:else}<small>Turn on Screen sharing on {nameOf(d)} to see its screen here</small>{/if}
    </div>
  </Card>
{/if}
<style>
  .clock { display:flex; flex-direction:column; justify-content:center; gap:2px; height:100%; padding:14px 16px; }
  .clock b { font-size:clamp(28px,20cqmin + 8px,64px); font-weight:600; letter-spacing:-.03em; line-height:1.05; white-space:nowrap; font-variant-numeric:tabular-nums; }
  small { font-size:12px; color:var(--muted); }
  .rings { display:flex; gap:8px; margin-top:10px; }
  .screens { padding:0 16px 8px; border-radius:12px; }
  .screens text { fill:var(--text); text-anchor:middle; dominant-baseline:central; }
  .apps { display:grid; grid-template-columns:repeat(var(--n),minmax(0,1fr)); padding:0 8px; }
  .apps button { display:grid; justify-items:center; align-content:center; gap:6px; height:84px; min-width:0; padding:4px; border-radius:12px; font-size:12px; }
  .apps button:hover { background:var(--raised); }
  .apps span { max-width:100%; overflow:hidden; text-overflow:ellipsis; white-space:nowrap; }
  .apps img { object-fit:contain; border-radius:9px; }
  .mixer { display:grid; gap:10px; padding:0 16px 14px; }
  .mixer header { display:flex; align-items:center; justify-content:space-between; gap:8px; min-height:26px; font-size:13px; }
  .mixer b { font-weight:500; overflow:hidden; text-overflow:ellipsis; white-space:nowrap; }
  .vol { margin:auto 0; }
  .drawing { flex:1; min-height:0; padding:4px 16px; }
  .foot { display:flex; justify-content:center; padding:10px 16px 16px; }
  .foot .btn { width:100%; }
  .ask { flex:1; display:flex; align-items:center; gap:6px; padding:0 14px 12px 16px; } .ask p { flex:1; font-weight:500; }
</style>
