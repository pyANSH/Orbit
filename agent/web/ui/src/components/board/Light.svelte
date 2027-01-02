<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  import { brightnessCommand, colourCommand, lightView, needsConfirm, protectedAsk, swatchHex, type Command, type HomeDevice } from '../../lib/home';
  import Icon from '../Icon.svelte';

  let {d,control,active}:{d:HomeDevice;control:(d:HomeDevice,c:Command)=>Promise<void>;active:boolean}=$props();
  const s=$derived(d.state), light=$derived(lightView(d));
  const ready=$derived(active && !d.readOnly && s?.online && typeof s.on==='boolean');
  const dim=$derived(ready && s?.on && light?.brightness);
  let asking=$state(false);
  $effect(() => { if (!s?.on || !ready || !d.protected) asking=false; });
  let level=$state<number>(), sent=0, seq=0;
  const value=$derived(level ?? s?.brightness ?? 100);
  let drag:{id:number;x:number;left:number;width:number}|undefined;
  let moved=false, lastSent:number|undefined;
  // Match the device slider's limit and always commit the release position.
  async function change(next:number,end=false) {
    level=next;
    if (!dim || (!end && Date.now()-sent<200)) return;
    if(end && next===lastSent) {level=undefined;lastSent=undefined;return;}
    lastSent=end?undefined:next;
    sent=Date.now();
    const n=++seq;
    await control(d,brightnessCommand(next));
    if (end && seq===n) level=undefined;
  }
  function start(e:PointerEvent) {
    moved=false;
    if (!dim || !e.isPrimary || e.button!==0) return;
    const el=e.currentTarget as HTMLElement;
    const {left,width}=el.getBoundingClientRect();
    drag={id:e.pointerId,x:e.clientX,left,width};
    el.setPointerCapture(e.pointerId);
  }
  function move(e:PointerEvent, end=false) {
    if (drag?.id!==e.pointerId) return;
    if (Math.abs(e.clientX-drag.x)>4) moved=true;
    if (moved) change(Math.max(1,Math.min(100,Math.round(100*(e.clientX-drag.left)/drag.width))),end);
    if (end) drag=undefined;
  }
  function toggle(e:MouseEvent) {
    if (moved && e.detail) return;
    const cmd:Command={on:!s?.on};
    if (needsConfirm(d,cmd)) asking=true;
    else control(d,cmd);
  }
  function key(e:KeyboardEvent) {
    if (!dim) return;
    const values:Record<string,number>={ArrowRight:value+5,ArrowUp:value+5,ArrowLeft:value-5,ArrowDown:value-5,Home:1,End:100};
    if (e.key in values) {
      e.preventDefault();
      change(Math.min(100,Math.max(1,values[e.key])));
    }
  }
  function cancel(){ drag=undefined; level=undefined; lastSent=undefined; }
  $effect(()=>{ if(!dim)cancel(); });
</script>

<div class="light" class:on={s?.on && s.online} style:--level={value+'%'}>
  {#if asking && ready && s?.on}
    <div class="confirm">
      <span role="alert">{protectedAsk(d)}</span>
      <button class="btn sm" type="button" onclick={()=>asking=false}>Cancel</button>
      <button class="btn sm danger" type="button" onclick={()=>{asking=false;control(d,{on:false,confirm:true});}}>Turn off</button>
    </div>
  {:else}
  <button class="tile" type="button" title={d.name} role="switch" aria-checked={!!s?.on} disabled={!ready}
    aria-label={d.name+(dim?', '+value+'%, use arrow keys to dim':'')} onpointerdown={start} onpointermove={e=>move(e)}
    onpointerup={e=>move(e,true)} onpointercancel={cancel} onlostpointercapture={()=>{if(drag)cancel();}} onclick={toggle} onkeydown={key}
    onkeyup={e=>{if(dim && level!==undefined && (e.key.startsWith('Arrow') || e.key==='Home' || e.key==='End')) change(value,true);}}>
    {#snippet face()}
      <Icon name="sun" size={18}/>
    <span class="caption"><b>{d.name}</b><small>{!s?.online?'Offline':!s.on?'Off':s.brightness!=null?value+'%':'On'}</small></span>
    {/snippet}
    <span class="face">{@render face()}</span>
    {#if s?.on && s.online}<span aria-hidden="true" class="face lit">{@render face()}</span>{/if}
  </button>
  {#if ready && s?.on && light?.colour}
    <label title="Colour options"><Icon name="ellipsis" size={18}/>
      <input type="color" value={swatchHex(s.color)} aria-label={d.name+' colour options'} onchange={e=>{const c=colourCommand(e.currentTarget.value,d);if(c)control(d,c);}}/>
    </label>
  {/if}
  {/if}
</div>
<style>
  .confirm { display:flex; flex-wrap:wrap; gap:4px; padding:6px; font-size:12px; overflow-wrap:anywhere; }
  .light:has(.confirm) { background:var(--raised); }
  .light {position:relative;min-width:0;min-height:5em;container-type:inline-size;border-radius:18px;background:var(--surface);}
  .tile {position:relative;width:100%;height:100%;display:block;border-radius:inherit;touch-action:pan-y;overflow:hidden;}
  .on .tile {background:var(--raised);}
  .face {position:absolute;inset:0;display:flex;flex-direction:column;justify-content:space-between;gap:4px;padding:12px 14px;}
  .lit {clip-path:inset(0 calc(100% - var(--level)) 0 0);background:#ffcf89;color:var(--amber-text);}
  .caption {display:flex;gap:6px;align-items:center;justify-content:space-between;width:100%;text-align:left;font-size:13px;}
  .tile b {font-weight:500;white-space:nowrap;overflow:hidden;text-overflow:ellipsis;min-width:0;}
  small {font-size:12px;font-variant-numeric:tabular-nums;}
  label {position:absolute;right:5px;top:4px;width:44px;height:44px;display:grid;place-items:center;border-radius:10px;cursor:pointer;color:var(--text);background:var(--raised);}
  label:focus-within {outline:2px solid var(--live);}
  input {position:absolute;width:100%;height:100%;inset:0;opacity:0;cursor:pointer;}
  @container (width < 140px) {
    .face {padding:8px;}
    .caption {flex-direction:column;align-items:start;gap:1px;}
    .tile b {max-width:100%;}
    label {top:0;right:0;}
  }
</style>
