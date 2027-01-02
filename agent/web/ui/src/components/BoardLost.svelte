<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // What was left behind, above the board until it is back. The cards "Needs you" and "Right now" say it too, so with
  // one of them on the board this stays away.
  import Needs from './homepage/Needs.svelte';
  import { board } from '../lib/board.svelte';
  import { glance, leftItems } from '../lib/glance';
  import { clockNow, glanceInput } from '../lib/needs.svelte';
  import { priv } from '../lib/privacy.svelte';
  let { active }: { active: boolean } = $props();
  const told = $derived(board.current.items.some(i => i.type === 'ask' || i.type === 'now'));
  const items = $derived(told || priv.v?.on !== false ? [] : leftItems(glance(glanceInput(clockNow(active), false))));
</script>

{#if items.length}<div class="lost"><Needs {items} /></div>{/if}

<style>
  .lost { margin: 0 var(--board-pad) 12px; padding: 12px 16px 4px; border-radius: var(--r-card); background: var(--surface); }
</style>
