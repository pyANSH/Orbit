<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script module lang="ts">
  import { saver } from '../../lib/saver.svelte';
  import { slowMs } from '../../lib/saver';
  import { source } from '../../lib/widgetSource';
  import { getHome } from '../../lib/home';
  import { conn } from '../../lib/store.svelte';
  const streams=$state<Record<string,string>>({});
  const home = source(getHome,()=>slowMs(5000,saver.on),()=>conn.mode !== 'stream');
  let nextRead:ReturnType<typeof setTimeout>;
  function refresh() { clearTimeout(nextRead); nextRead=setTimeout(home.refresh,150); }
</script>
<script lang="ts">
  import { dataFor } from '../../lib/widgetData.svelte';
  import { choices } from '../../lib/board.svelte';
  import { widget, type WidgetProps } from '../../lib/widgets';
  import { homeLive } from '../../lib/home.svelte';
  import { controlDevice, deviceLine, protectedRefusal, kindIcon, runScene, motionText, type HomeDevice, type Command } from '../../lib/home';
  import { openSheet, toast } from '../../lib/ui.svelte';
  import HomeDeviceControl from '../HomeDeviceControl.svelte';
  import Light from './Light.svelte';
  import Card from '../kit/Card.svelte';
  import Empty from '../kit/Empty.svelte';
  import Row from '../kit/Row.svelte';
  import Rows from '../kit/Rows.svelte';
  import Tile from '../kit/Tile.svelte';
  import Tiles from '../kit/Tiles.svelte';

  let { item, active, pw, ph, mask }:WidgetProps=$props();
  const data=dataFor(()=>active && home);
  const all=$derived(data.value?.devices.filter(d=>!d.hidden) || []);
  const lights=$derived(all.filter(d=>d.kind==='light'));
  const cameras=$derived(data.value?.cameras.filter(c=>!c.hidden) || []);
  const camera=$derived(item.option ? cameras.find(c=>c.id===item.option) : cameras[0]);
  const light=$derived(item.option ? lights.find(d=>d.id===item.option) : lights[0]);
  let working=$state('');
  const fail=(e:unknown)=>toast((e as Error).message,{error:true});
  let seen:number | undefined;
  $effect(()=>{
    const tick=active?homeLive.tick:undefined;
    if (tick!==undefined && seen!==undefined && seen!==tick) refresh();
    seen=tick;
  });
  const liveId=$derived(item.type==='camera' && active && !mask ? camera?.id : undefined);
  $effect(()=>{
    const id=liveId, owner=item.id;
    if (!id) return;
    return ()=>{ if (streams[id]===owner) delete streams[id]; };
  });
  $effect(()=>{
    if (data.value) {
      choices.light=lights.map(({id,name})=>({id,name}));
      choices.camera=cameras.map(({id,name})=>({id,name}));
    }
  });
  async function control(d:HomeDevice,c:Command) {
    try { await controlDevice(d.id,c); }
    catch(e) { if (protectedRefusal(e)) toast('Turn off again to confirm',{error:true}); else fail(e); }
    finally { refresh(); }
  }
  async function play(id:string) {
    working=id;
    try {
      const r=await runScene(id);
      toast(r.message || (r.ok?'Scene complete':r.done+' of '+r.total+' done'),{error:!r.ok});
    } catch(e) { fail(e); } finally { working=''; refresh(); }
  }
</script>

{#snippet setup(text:string,icon:string)}<Empty {icon} {text} action="Connect your home" onclick={()=>openSheet('settings','hm-devices')}/>{/snippet}
{#if !data.value}<Card title={widget(item.type).name}><Empty busy={!data.error} icon="home" text={data.error || 'Loading your home…'} action={data.error?'Try again':undefined} onclick={home.refresh}/></Card>
{:else if item.type==='light'}
  {#if light}<div class="one"><Light d={light} {control} {active}/></div>{:else}<Card title="Light">{@render setup('Dim a light from here','sun')}</Card>{/if}
{:else if item.type==='lights'}
  <Card title="Lights" sub={lights.length?lights.filter(d=>d.state?.on && d.state.online).length+' on':''} open={()=>openSheet('home')} inset={false}>
    {#if lights.length}
      {@const n=Math.max(1,Math.floor((pw-16)/150))}
      <div class="lights" style:--n={Math.min(n,lights.length)}>{#each lights.slice(0,n*Math.max(1,Math.floor((ph-50)/88))) as d (d.id)}<Light {d} {control} {active}/>{/each}</div>
    {:else}{@render setup('Turn your lights on and dim them from here','sun')}{/if}
  </Card>
{:else if item.type==='camera'}
  <Card title={camera?.name || 'Camera'} sub={camera?motionText(camera.motion):''} open={camera?()=>openSheet('home'):undefined} inset={false}>
    {#if camera && mask}<Empty icon="lock" text="Hidden by privacy mode"/>
    {:else if camera && active && streams[camera.id]===item.id}
      <div class="viewer">
        {#await import('../HomeCameraView.svelte') then m}<m.default {camera}/>{/await}
        <button type="button" class="btn sm" onclick={()=>delete streams[camera!.id]}>Stop</button>
      </div>
    {:else if camera}<Empty icon="webcam" text="The camera only streams while you watch" action="Watch live" onclick={()=>streams[camera!.id]=item.id}/>
    {:else}{@render setup('See a door or room camera here','webcam')}{/if}
  </Card>
{:else if item.type==='scenes'}
  {@const scenes=all.filter(x=>x.kind==='scene')}
  <Card title="Scenes" open={()=>openSheet('home')} inset={false}>
    {#if data.value.scenes.length || scenes.length}
      <Tiles>
        {#each data.value.scenes as s}<Tile icon="film" name={s.name} busy={working===s.id} disabled={!s.id || !!working} onclick={()=>play(s.id!)}/>{/each}
        {#each scenes as d (d.id)}<Tile icon="moon" name={d.name} disabled={d.readOnly || d.state?.online===false} onclick={()=>control(d,{on:true})}/>{/each}
      </Tiles>
    {:else}{@render setup('Run a scene from your smart home with one click','film')}{/if}
  </Card>
{:else}
  <Card title="Home" count={all.length} open={()=>openSheet('home')} inset={false}>
    {#if all.length}
      <Rows items={all} {ph}>{#snippet row(d)}<Row icon={kindIcon(d.kind)} title={d.name} sub={deviceLine(d)} dim={d.state?.online===false} onclick={()=>openSheet('home')}>{#snippet trail()}<HomeDeviceControl {d} oncontrol={control}/>{/snippet}</Row>{/snippet}</Rows>
    {:else}{@render setup('Plugs, locks and climate from your smart home','plug')}{/if}
  </Card>
{/if}
<style>
  .one { height:100%; }
  .one :global(.light) { height:100%; border-radius:20px; }
  .lights { flex:1; min-height:0; display:grid; gap:8px; padding:0 12px 12px; grid-template-columns:repeat(var(--n),minmax(0,1fr)); grid-auto-rows:minmax(0,1fr); }
  .lights :global(.light) { min-height:0; border-radius:14px; background:var(--raised); }
  .viewer { position:relative; flex:1; min-height:0; padding:0 12px 12px; }
  .viewer .btn { position:absolute; right:20px; top:8px; }
</style>
