<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  import type { deviceCell } from '../lib/devicecell.svelte';
  import { ACT, can, canMirror, capsOf, deviceFeature, nameOf } from '../lib/devices';
  import { featureOn } from '../lib/features.svelte';
  import { actionNeed } from '../lib/gate.svelte';
  import { byId, run, selfId } from '../lib/store.svelte';
  import GatedButton from './GatedButton.svelte';
  import Icon from './Icon.svelte';
  import VolumeSlider from './VolumeSlider.svelte';
  import { openSheet } from '../lib/ui.svelte';

  let { c, camera = false, labels = false, compact = false }: { c: ReturnType<typeof deviceCell>; camera?: boolean; labels?: boolean; compact?:boolean } = $props();
  const d = $derived(c.d);
  const actions = $derived(['wake', 'lock', 'sleep', 'screen_off', d.keepAwake ? 'keep_awake_off' : 'keep_awake_on',
    c.ringing ? 'ring_stop' : 'ring'].filter(a => can(d, a, selfId())));
</script>

{#if c.notHome}<small>{c.notHomeWhy}</small>
{:else}
  <div class="actions" class:labels class:compact>
    {#each compact?actions.slice(0,c.phone?2:4):actions as a (a)}
      {@const gate = actionNeed({ id: d.id, name: c.name }, a, { self: c.self, here: nameOf(byId(selfId())) })}
      <GatedButton {gate} block class="btn" onclick={() => run(d, a)} title={ACT[a][0]} aria-label={ACT[a][0]}>
        <Icon name={ACT[a][1]} size={18} />{#if labels}{ACT[a][0]}{/if}
      </GatedButton>
    {/each}
    {#if canMirror(d) && d.online && deviceFeature(d,'phone-screen',featureOn('phone-screen'))}
      <button type="button" class="btn" title="Phone screen" aria-label="Phone screen" onclick={() => openSheet('mirror', d.id)}><Icon name="phone" /></button>
    {/if}
    {#if camera}
      <button type="button" class="btn" title="Camera" aria-label="Camera" onclick={() => openSheet('camera', d.id)}><Icon name="camera" /></button>
    {/if}
  </div>
  {#if d.os !== 'ios' && !compact && d.online && d.volume && capsOf(d, selfId()).has('volume')}<VolumeSlider {d} />{/if}
{/if}

<style>
  .actions { display: grid; grid-auto-flow: column; grid-auto-columns: 1fr; gap: 6px; }
  .compact :global(.btn) {padding:5px; min-width:0; width:100%; border:0; background:var(--raised);}
  .actions:empty { display: none; }
  .labels { grid-auto-flow: row; grid-template-columns: repeat(auto-fit,minmax(min(100%, max(80px, 5.5em)),1fr)); }
  .labels :global(.btn) { width: 100%; min-height: 66px; white-space: normal; overflow-wrap: anywhere; flex-direction: column; padding: 6px; font-size: 12px; text-align: center; }
  small { color: var(--muted); }
</style>
