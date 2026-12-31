<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  import type { WidgetProps } from '../../lib/widgets';
  import { players } from '../../lib/store.svelte';
  import { openSheet } from '../../lib/ui.svelte';
  import Empty from '../kit/Empty.svelte';
  import Playing from './Playing.svelte';
  import Routines from './Routines.svelte';
  import Shortcuts from './Shortcuts.svelte';
  let { item, active, pw, ph, mask }: WidgetProps = $props();
  const player = $derived(players()[0]);
</script>

{#if item.type === 'quick'}<Shortcuts {pw} {ph} chips={item.style === 'chips'}/>
{:else if item.type === 'routines'}<Routines {active} {ph}/>
{:else if player}<Playing d={player} {active} {mask} {pw} {ph} cover={item.style === 'cover'}/>
{:else}<Empty icon="music" text="Nothing is playing. Music and videos from your devices show here." action="Open player" onclick={() => openSheet('player')}/>{/if}
