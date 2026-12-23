<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Which device does a kind of heavy work, with the way to the one place it's chosen: the paired Windows PC's page
  // (PcAccess.svelte). Nothing without one: then Settings → Voice has the choices themselves (WorkSettings.svelte).
  import { onMount } from 'svelte';
  import Icon from './Icon.svelte';
  import { getWork, KIND_ICON, KIND_LABEL, whereText, workPlace, type Work, type WorkKindId } from '../lib/work';
  import { host } from '../lib/session.svelte';
  import { byId } from '../lib/store.svelte';
  import { openAccess } from '../lib/ui.svelte';

  let { kinds, from = null }: { kinds: WorkKindId[]; from?: Work | null } = $props(); // from: already read by the page around it
  let own = $state<Work | null>(null);
  const w = $derived(from ?? own), place = $derived(w ? workPlace(w, host.win, byId) : '');
  onMount(() => { if (!from) getWork().then((x) => (own = x)).catch(() => {}); });
</script>

{#if w && place}
  {#each w.kinds.filter((k) => kinds.includes(k.id)) as k (k.id)}
    <div class="row"><Icon name={KIND_ICON[k.id]} /><span class="grow">{KIND_LABEL[k.id]}<small>{whereText(w, k, host.here)}</small></span>
      <button type="button" class="btn sm press" aria-label="Change where {KIND_LABEL[k.id].toLowerCase()} runs" onclick={() => openAccess(place, 'work')}>Change</button></div>
  {/each}
{/if}
