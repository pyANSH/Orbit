<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // One computer or phone: how it is, what it looks like, and what you can do with it from here.
  import Card from '../kit/Card.svelte';
  import Tile from '../kit/Tile.svelte';
  import Tiles from '../kit/Tiles.svelte';
  import BoardRing from '../BoardRing.svelte';
  import Icon from '../Icon.svelte';
  import VolumeSlider from '../VolumeSlider.svelte';
  import Picture from './Picture.svelte';
  import { deviceCell } from '../../lib/devicecell.svelte';
  import { ACT, can, canMirror, capsOf, deviceFeature, isPhone, nameOf } from '../../lib/devices';
  import { featureOn } from '../../lib/features.svelte';
  import { actionNeed } from '../../lib/gate.svelte';
  import { byId, run, selfId, sendFiles } from '../../lib/store.svelte';
  import { openDevice, openSheet, toast } from '../../lib/ui.svelte';
  import type { Device } from '../../lib/types';

  let { d, style, pw, ph }: { d: Device; style: string; pw: number; ph: number } = $props();
  const c = deviceCell(() => d);
  const phone = $derived(isPhone(d)), low = $derived(ph < 200), wide = $derived(pw > 560 && !low);
  let files = $state<HTMLInputElement>();
  const act = (a: string) => ({ id:a, name: a === 'keep_awake_on' || a === 'keep_awake_off' ? 'Keep awake' : ACT[a][0], icon:ACT[a][1], on: a === 'keep_awake_off' ? true : a === 'keep_awake_on' ? false : undefined,
    gate:actionNeed({id:d.id,name:c.name},a,{self:c.self,here:nameOf(byId(selfId()))}), off:c.notHome, run:() => run(d,a) });
  const open = (id: string, name: string, icon: string, go: () => void, off = false) => ({ id, name, icon, on:undefined, gate:undefined, off, run:go });
  // The iPhone's camera starts only while its app is open and allowed to use it.
  const cameraNeed = $derived(!d.ios ? '' : !d.ios.cameraEnabled ? 'On your iPhone, turn on Phone microphone and camera in Orbithread → Settings.'
    : d.ios.camera === 'denied' ? 'On your iPhone, allow the camera in Settings → Apps → Orbithread.'
    : !d.ios.foreground ? 'Open Orbithread on your iPhone, then click Camera again.' : '');
  const does = $derived.by(() => {
    if (!phone) return ['wake','lock','sleep','screen_off',d.keepAwake ? 'keep_awake_off' : 'keep_awake_on'].filter(a => can(d,a,selfId())).map(act);
    return [
      ...(can(d,'ring',selfId()) ? [{...act(c.ringing ? 'ring_stop' : 'ring'),on:c.ringing || undefined}] : []),
      ...(canMirror(d) && d.online && deviceFeature(d,'phone-screen',featureOn('phone-screen')) ? [open('mirror','Screen','phone',() => openSheet('mirror',d.id))] : []),
      ...(c.phone && featureOn('camera') ? [open('camera','Camera','camera',() => cameraNeed ? toast(cameraNeed) : openSheet('camera',d.id),!d.online)] : []),
      ...(c.sendable && featureOn('files') ? [open('send','Send files','upload',() => files!.click())] : []),
      ...(c.phone && featureOn('files') ? [open('photos','Photos','image',() => openSheet('photos',d.id))] : []),
    ];
  });
  const room = $derived(low ? Math.max(2,Math.floor(pw/84)) : phone ? 4 : wide ? 6 : 4);
  const note = $derived([c.self ? c.here[0].toUpperCase()+c.here.slice(1) : '',c.notHome ? 'Not at home' : c.base === 'Online' && c.self ? '' : c.base].filter(Boolean).join(' · '));
</script>

<!-- svelte-ignore a11y_no_static_element_interactions (files dropped anywhere on the card; the button does the same) -->
<div class="dev" class:off={c.off} class:side={phone && !low || wide} class:low ondragover={c.over} ondragleave={c.leave} ondrop={c.dropped}>
  <Card title={c.name} {note} open={e => openDevice(d.id,e.currentTarget as HTMLElement)} inset={false}>
    {#snippet actions()}
      {#if c.bat}<span class="bat tone-{c.ring.tone}">{#if c.ring.charging}<Icon name="wake" size={12}/>{/if}{c.bat.lv}%</span>{/if}
    {/snippet}
    <div class="in">
      {#if !low}
        <div class="art">
          {#if style === 'rings'}<BoardRing {d} size={Math.min(150,ph-150)} state={c.state} ringing={c.ringing}/>
          {:else if style === 'line'}<span class="charge"><i style:height={(c.bat?.lv ?? 0)+'%'}></i></span>
          {:else}<Picture {d} tight/>{/if}
        </div>
      {/if}
      <div class="does">
        <Tiles min={phone && !low ? 120 : wide ? 130 : 60}>
          {#each does.slice(0,room) as a (a.id)}
            <Tile icon={a.icon} name={a.name} on={a.on} gate={a.gate} disabled={a.off} stack={low || !phone && !wide} onclick={a.run}/>
          {:else}<p>{d.online ? '' : 'Offline'}</p>{/each}
        </Tiles>
        {#if wide && d.online && d.volume && capsOf(d,selfId()).has('volume')}<div class="vol"><VolumeSlider {d}/></div>{/if}
      </div>
    </div>
  </Card>
  {#if c.drop}<span class="drop"><Icon name="upload" size={18}/>Send to {c.name}</span>{/if}
  <input type="file" multiple hidden bind:this={files} onchange={e => { sendFiles(d,e.currentTarget.files); e.currentTarget.value = ''; }}/>
</div>

<style>
  .dev { position:relative; height:100%; cursor:pointer; }
  .in { flex:1; min-height:0; display:flex; flex-direction:column; }
  .art { flex:1; min-height:0; display:grid; place-items:center; padding:2px 16px 12px; }
  .does { flex:none; height:70px; display:flex; flex-direction:column; min-width:0; }
  .low .does { flex:1; height:auto; min-height:0; }
  .side .in { flex-direction:row; }
  .side .art { flex:1 1 46%; padding:0 4px 14px 16px; min-width:0; }
  .side .does { flex:1 1 54%; height:auto; }
  .vol { padding:0 12px 12px; }
  .off .art { opacity:.75; }
  .bat { display:inline-flex; align-items:center; gap:3px; padding-right:8px; font-size:12px; font-weight:500; color:var(--muted); }
  .bat.tone-live { color:var(--live); } .bat.tone-warn { color:var(--warn); } .bat.tone-bad { color:var(--bad); }
  .charge { width:14px; height:80%; display:flex; align-items:end; border-radius:7px; background:var(--raised); overflow:hidden; }
  .charge i { width:100%; background:var(--live); }
  p { place-self:center; grid-column:1/-1; color:var(--muted); font-size:13px; }
  .drop { position:absolute; inset:0; z-index:2; display:flex; align-items:center; justify-content:center; gap:8px; border-radius:20px; font-weight:500; color:var(--live);
    background:color-mix(in srgb,var(--surface) 88%,var(--live)); outline:2px dashed var(--live); outline-offset:-8px; pointer-events:none; }
</style>
