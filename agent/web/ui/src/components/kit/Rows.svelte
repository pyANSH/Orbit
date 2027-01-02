<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts" generics="T extends { id: string }">
  // As many whole lines as the card has room for. The heading opens the full list.
  import type { Snippet } from 'svelte';
  let { items, ph, used = 44, row }: { items: T[]; ph: number; used?: number; row: Snippet<[T]> } = $props();
  const room = $derived(Math.max(1,Math.floor((ph-used)/48)));
</script>

{#each items.slice(0,room) as it (it.id)}{@render row(it)}{/each}
