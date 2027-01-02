<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script module lang="ts">
  import { source, keyed } from '../../lib/widgetSource';
  import { fetchClips, copyClip, pinClip, clipLabel, type Clip } from '../../lib/clips';
  import { listPhotos, thumbUrl } from '../../lib/photos';
  const clips=source(signal=>fetchClips('',signal),5000);
  const photos=keyed((id,signal)=>listPhotos(id,'all','',signal,24));
</script>
<script lang="ts">
  import { dataFor } from '../../lib/widgetData.svelte';
  import type { WidgetProps } from '../../lib/widgets';
  import { target } from '../../lib/board.svelte';
  import { ago, canSend, nameOf } from '../../lib/devices';
  import { extra, live, mods, now, selfId, sendDropTo, sendFiles, dismiss, loadNotifs, notifsError } from '../../lib/store.svelte';
  import { openPalette, openSheet, toast } from '../../lib/ui.svelte';
  import { featureOn } from '../../lib/features.svelte';
  import Icon from '../Icon.svelte';
  import Card from '../kit/Card.svelte';
  import Empty from '../kit/Empty.svelte';
  import Row from '../kit/Row.svelte';
  import Rows from '../kit/Rows.svelte';
  let { item,active,h,pw,ph,mask }:WidgetProps=$props();
  const type=$derived(item.type), d=$derived(target(type,item.option));
  const history=dataFor(()=>active && type==='clips' && clips);
  const id=$derived(active && type==='photos' && d?.source==='report' ? d.id : '');
  const pictures=dataFor(()=>id ? photos(id) : false);
  const feed=$derived(mods().notifications && featureOn('notifications') ? live.notifs || [] : []);
  const messages=$derived(type==='calls'?feed.filter(i=>i.category==='msg'||/sms|messag/i.test(i.pkg || '')):feed);
  const fail=(e:unknown)=>toast((e as Error).message,{error:true});
  const t=$derived(extra.tick>=0 ? now() : 0);
  // Three pictures a row on a normal card, near enough square to fill it.
  const across=$derived(Math.max(2,Math.round((pw-20)/118))), side=$derived((pw-24+6)/across);
  const down=$derived(Math.max(1,Math.round((ph-44-10+6)/side)));
  let recipient: typeof d, over=$state(false), copied=$state('');
  let input=$state<HTMLInputElement>();
  function copy(c:Clip) {
    copyClip(c).then(()=>{ copied=c.id; setTimeout(()=>{ if(copied===c.id)copied=''; },1400); }).catch(fail);
  }
</script>
{#if type==='photos'}
  <Card title="Photos" sub={d && pw>330?nameOf(d):''} open={d?()=>openSheet('photos',d!.id):undefined} inset={false}>
    {#if !d || d.source!=='report'}<Empty icon="image" text="Pair a phone to see its photos here" action="Pair a phone" onclick={()=>openSheet('settings','pair')}/>
    {:else if pictures.value?.items.length}
      <div class="photos" style:--n={across}>
        {#each pictures.value.items.slice(0,across*down) as pic (pic.id)}
          <button type="button" aria-label={'Open '+pic.name} onclick={()=>openSheet('photos',d!.id)}>
            {#if pic.hasThumb}<img alt="" src={thumbUrl(d.id,pic.id)} decoding="async" draggable="false"/>{:else}<Icon name="image" size={20}/>{/if}
            {#if pic.video}<i><Icon name="play" size={11}/></i>{/if}
          </button>
        {/each}
      </div>
    {:else if pictures.error}<Empty icon="image" text={pictures.error} action="Try again" onclick={()=>photos(d!.id).refresh()}/>
    {:else if pictures.value}<Empty icon="image" text={'No photos on '+nameOf(d)}/>
    {:else}<div class="photos" style:--n={across}>{#each Array(across*down) as _}<span class="wait"></span>{/each}</div>{/if}
  </Card>
{:else if type==='drop'}
  {#if d && canSend(d,selfId())}
    <button type="button" class="drop" class:over onclick={()=>{recipient=d;input!.click();}} ondragover={e=>{e.preventDefault();over=true;}} ondragleave={()=>over=false} ondrop={e=>{e.preventDefault();over=false;sendDropTo(d!,e.dataTransfer);}}>
      <span><Icon name="upload" size={20}/></span><b>Send files to {nameOf(d)}</b>
      {#if h>1 || pw>250}<small>{d.online?'Drop them here or click to choose':'It’s offline. Files wait until it’s back.'}</small>{/if}
    </button>
    <input hidden multiple type="file" bind:this={input} onchange={()=>{if(recipient)sendFiles(recipient,input!.files);recipient=undefined;input!.value='';}}/>
  {:else}<Empty icon="upload" text="Pair a phone or computer to send files" action="Pair a device" onclick={()=>openSheet('settings','pair')}/>{/if}
{:else if type==='clips'}
  <Card title="Clipboard" count={history.value?.items.length || 0} open={()=>openSheet('clips')} inset={false}>
    {#if !history.value}<Empty busy={!history.error} icon="clipboard" text={history.error || 'Loading…'}/>
    {:else if !history.value.on}<Empty icon="clipboard" text="Keep what you copy on every device" action="Turn on history" onclick={()=>openSheet('clips')}/>
    {:else if !history.value.items.length}<Empty icon="clipboard" text="What you copy shows up here"/>
    {:else}
      <Rows items={history.value.items} {ph}>
        {#snippet row(c)}
          {@const link=!c.image && /^https?:\/\/\S+$/.test(c.text.trim())}
          <Row title={c.image?'Picture':link?c.text.trim().replace(/^https?:\/\/(www\.)?/,''):clipLabel(c,90)} img={c.image?.thumb} icon={copied===c.id?'check':link?'link':'clipboard'}
            sub={copied===c.id?'Copied':[c.self?'This computer':c.fromName,ago(c.time,t),c.image?.w?c.image.w+' × '+c.image.h:''].filter(Boolean).join(' · ')} label={'Copy '+clipLabel(c,90)} onclick={()=>copy(c)}>
            {#snippet trail()}
              <button class="ib sm" class:on={c.pinned} type="button" title={c.pinned?'Unpin':'Pin'} aria-label={c.pinned?'Unpin':'Pin'} aria-pressed={!!c.pinned} onclick={()=>pinClip(c,!c.pinned).then(clips.refresh).catch(fail)}><Icon name="pin" size={14}/></button>
            {/snippet}
          </Row>
        {/snippet}
      </Rows>
    {/if}
  </Card>
{:else}
  <Card title={type==='calls'?'Calls and texts':'Notifications'} count={messages.length} open={()=>openSheet('inbox','phone')} inset={false}>
    {#snippet actions()}{#if type==='calls'}<button type="button" class="btn sm ghost" onclick={()=>openPalette('call ')}><Icon name="call" size={14}/>Call</button>{/if}{/snippet}
    {#if mask}<Empty icon="lock" text={messages.length+(type==='calls'?' texts':' notifications')+', hidden by privacy mode'}/>
    {:else if notifsError() && !live.notifs}<Empty icon="bell" text={notifsError()} action="Try again" onclick={loadNotifs}/>
    {:else if !live.notifs}<Empty busy text="Loading…"/>
    {:else if !messages.length}<Empty icon={type==='calls'?'call':'bell'} text={target('phone','@phone')?.os==='ios'?(type==='calls'?'An iPhone keeps its calls and texts to itself. An Android phone’s show here.':'iPhones don’t pass notifications on to computers. An Android phone’s show here.'):type==='calls'?'No recent texts':'Nothing new from your phone'}/>
    {:else}
      <Rows items={messages} {ph}>
        {#snippet row(msg)}
          <Row title={msg.title || msg.app || "Notification"} sub={msg.text || msg.fromName || ''} icon={type==='calls'?'call':'bell'} onclick={()=>openSheet('inbox','phone')}>
            {#snippet trail()}<button type="button" class="ib sm" title="Dismiss" aria-label="Dismiss" onclick={()=>dismiss([msg.id])}><Icon name="close" size={14}/></button>{/snippet}
          </Row>
        {/snippet}
      </Rows>
    {/if}
  </Card>
{/if}
<style>
  .photos { flex:1; min-height:0; display:grid; grid-auto-rows:minmax(0,1fr); gap:6px; padding:0 12px 12px; grid-template-columns:repeat(var(--n),minmax(0,1fr)); }
  .photos > * { position:relative; min-height:0; border-radius:10px; overflow:hidden; background:var(--raised); display:grid; place-items:center; color:var(--muted); }
  img { width:100%; height:100%; object-fit:cover; transition:transform .25s ease-out; }
  .photos button:hover img { transform:scale(1.04); }
  .photos i { position:absolute; right:6px; bottom:6px; display:grid; place-items:center; width:20px; height:20px; border-radius:50%; background:#0009; color:#fff; }
  .wait { opacity:.7; }
  .drop { display:flex; flex-direction:column; align-items:center; justify-content:center; gap:4px; width:100%; height:100%; padding:12px; text-align:center; border-radius:20px; }
  .drop span { display:grid; place-items:center; width:42px; height:42px; margin-bottom:4px; border-radius:14px; background:var(--raised); }
  .drop b { font-size:14px; font-weight:600; } .drop small { font-size:12px; color:var(--muted); }
  .drop:hover span { background:var(--raised-hover); }
  .drop.over { outline:2px dashed var(--live); outline-offset:-8px; color:var(--live); }
</style>
