<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script module lang="ts">
  import { source } from '../../lib/widgetSource';
  import { codingHogs } from '../../lib/coding';
  const samples=source(codingHogs,15000);
</script>
<script lang="ts">
  // What uses the most power here, busiest first (Coding mode's watchdog, PROTOCOL 53). Its ⋯ slows a program down, closes
  // it (asking once) or leaves it alone from now on.
  import { dataFor } from '../../lib/widgetData.svelte';
  import { HOG_BTN, hogButtons, hogDo, hogStage, type CodingHog, type HogBtn } from '../../lib/coding';
  import { openSheet, toast } from '../../lib/ui.svelte';
  import Icon from '../Icon.svelte';
  import Menu from '../Menu.svelte';
  import Card from '../kit/Card.svelte';
  import Empty from '../kit/Empty.svelte';
  import Row from '../kit/Row.svelte';
  import Rows from '../kit/Rows.svelte';
  let { active, ph }: { active: boolean; ph: number } = $props();
  const data=dataFor(()=>active && samples);
  const hogs=$derived((data.value?.hogs || []).map(h=>({...h,id:h.pid+':'+(h.createTime || '')})));
  const most=$derived(Math.max(10,...hogs.map(h=>Math.max(h.cpu,h.gpu))));
  let busy=$state(0), tnow=$state(Date.now()), menu=$state.raw<{h:CodingHog;at:HTMLElement}>(), asking=$state.raw<{h:CodingHog;b:HogBtn}>();
  const counting=$derived(hogs.some(h=>h.stage==='warning'));
  $effect(()=>{
    if (!active || !counting) return;
    const clock=setInterval(()=>tnow=Date.now(),1000);
    return ()=>clearInterval(clock);
  });
  const ends=(b:HogBtn)=>b==='kill' || b==='killtree' || b==='killnow';
  async function act(h:CodingHog,b:HogBtn) {
    if (busy) return;
    asking=undefined; busy=h.pid;
    try { await hogDo(h.pid,b); }
    catch(e) { toast((e as Error).message,{error:true}); }
    finally { busy=0; samples.refresh(); }
  }
  const pct=(n:number)=>n>=9.5?Math.round(n)+'%':n.toFixed(1)+'%';
</script>
<Card title="Power use" open={()=>openSheet('settings','feature:coding')} inset={false}>
  {#if hogs.length}
    <Rows items={hogs} {ph}>
      {#snippet row(h)}
        {@const stage=hogStage(h,tnow)}
        {#if asking?.h.pid===h.pid}
          {@const b=asking.b}
          <Row title={'Close '+h.name+'?'} sub="Unsaved work in it is lost">
            {#snippet trail()}<button type="button" class="btn sm ghost" onclick={()=>asking=undefined}>Cancel</button><button type="button" class="btn sm danger" onclick={()=>act(h,b)}>Close</button>{/snippet}
          </Row>
        {:else}
          <Row title={h.name} value={[h.watts>=1?'about '+Math.round(h.watts)+' W':'',pct(Math.max(h.cpu,h.gpu))+(h.gpu>h.cpu?' GPU':' CPU')].filter(Boolean).join(' · ')}
            bar={Math.max(h.cpu,h.gpu)/most} warn={!!h.hog || h.stage==='warning'} sub={stage} label={'Options for '+h.name}
            onclick={hogButtons(h).length && !busy ? e=>menu={h,at:e.currentTarget as HTMLElement} : undefined}>
            {#snippet trail()}
              {#if hogButtons(h).length}<span class="more"><Icon name="ellipsis" size={16}/></span>{/if}
            {/snippet}
          </Row>
        {/if}
      {/snippet}
    </Rows>
  {:else if data.error}<Empty icon="gauge" text={data.error} action="Try again" onclick={samples.refresh}/>
  {:else}<Empty icon="gauge" busy={!data.value} text={data.value?'Measuring. The first reading takes a minute.':'Loading…'}/>{/if}
</Card>
{#if menu}
  {@const h=menu.h}
  <Menu anchor={menu.at} onclose={()=>menu=undefined} items={hogButtons(h).map(b=>({label:HOG_BTN[b],danger:ends(b),run:()=>{ if(ends(b))asking={h,b}; else act(h,b); }}))}/>
{/if}
<style>.more { display:grid; padding:0 8px; color:var(--muted); pointer-events:none; }</style>
