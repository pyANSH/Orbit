<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  import { onMount } from 'svelte';
  import { featuresHere } from '../../lib/features';
  import { saver } from '../../lib/saver.svelte';
  import { host } from '../../lib/session.svelte';
  import { featureOn, flipFeature } from '../../lib/features.svelte';
  import type { BoardItem, Spot } from '../../lib/board';
  import { priv } from '../../lib/privacy.svelte';
  import { masked, widget, widgetState } from '../../lib/widgets';
  import { openSheet, ui } from '../../lib/ui.svelte';
  import Card from '../kit/Card.svelte';
  import Empty from '../kit/Empty.svelte';

  let { item, spot, active }: { item: BoardItem; spot: Spot; active: boolean } = $props();
  let pw=$state(0), ph=$state(0);
  let el: HTMLElement, visible = $state(false);
  const def = $derived(widget(item.type));
  const body = $derived(def.component());
  const availability = $derived(widgetState(def, priv.v?.on, saver.on));
  // Keep the draft input mounted when privacy changes under keyboard focus.
  const editor = $derived(item.type === 'note' || item.type === 'claude');
  const running = $derived(active && visible && !ui.edit);
  onMount(() => {
    const observer = new IntersectionObserver(([entry]) => { visible = entry.isIntersecting; },{ rootMargin: '200px' });
    observer.observe(el);
    return () => observer.disconnect();
  });
</script>

<div class="content" bind:this={el} bind:clientWidth={pw} bind:clientHeight={ph} data-sleep={!running || undefined} inert={ui.edit}>
  {#if def.os && !def.os.includes(host.os)}<Card title={def.name}><Empty icon={def.icon} text={def.name+' isn’t available on '+host.osName}/></Card>
  {:else if def.feature && !featureOn(def.feature)}
    {@const name = featuresHere(host.os).find(f => f.id === def.feature)?.name || def.name}
    <Card title={def.name}><Empty icon={def.icon} text={name === def.name ? 'Off' : name+' is off'} action="Turn it on" onclick={() => flipFeature(def.feature!,name,true,to => openSheet('settings',to))}/></Card>
  {:else if availability === 'private' && !editor}<Card title={def.name}><Empty icon="lock" busy={!priv.v} text={priv.v ? def.name+' is hidden by privacy mode' : 'Loading…'}/></Card>
  {:else if availability === 'paused'}<Card title={def.name}><Empty icon="eco" text={def.name+' is paused by power saver'} action="Power saver" onclick={()=>openSheet('settings','saver')}/></Card>
  {:else}
    {#await body then m}
      <m.default {item} mask={availability === 'private' || masked(def,priv.v?.on)} {pw} {ph} w={spot.w} h={spot.h} active={running && availability === 'ready'} />
    {/await}
  {/if}
</div>
<style>
  .content { width:100%; height:100%; overflow:hidden; border-radius:inherit; display:flex; flex-direction:column; }
  .content > :global(*) { flex:1; min-height:0; }
  .content[inert] { pointer-events:none; }
  [data-sleep] :global(*), [data-sleep] :global(*::after), [data-sleep] :global(*::before) {
    animation-play-state:paused !important; transition:none !important;
  }
</style>
