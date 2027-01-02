<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // The open live call, above the board and in the Inbox. Once it ended the card says why for a minute, in a window
  // that saw it end.
  import LiveCall from './LiveCall.svelte';
  import { featureOn } from '../lib/features.svelte';
  import { callOpen, livecall } from '../lib/livecall.svelte';
  import { extra } from '../lib/store.svelte';
  let { mask = false, shown = $bindable(false) }: { mask?: boolean; shown?: boolean } = $props();
  const call = $derived(featureOn('agents') && livecall.v && (callOpen(livecall.v) || (livecall.endedAt > 0 && extra.tick - livecall.endedAt < 60000)) ? livecall.v : null);
  $effect(() => { shown = !!call; });
</script>

{#if call}{#key call.id}<LiveCall {call} {mask} onclose={() => (livecall.endedAt = 0)} />{/key}{/if}
