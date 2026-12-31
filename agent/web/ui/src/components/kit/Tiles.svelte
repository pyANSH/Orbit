<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  import type { Snippet } from 'svelte';
  let { children, min = 148 }: { children: Snippet; min?: number } = $props();
</script>
<div class="tiles" style:--min={min+'px'}>{@render children()}</div>
<style>
  .tiles { flex:1; min-height:0; display:grid; gap:8px; padding:0 12px 12px; overflow:hidden;
    grid-template-columns:repeat(auto-fit,minmax(min(100%,var(--min)),1fr)); grid-auto-rows:minmax(44px,1fr); }
</style>
