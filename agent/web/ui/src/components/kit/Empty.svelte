<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // What a card says when it has nothing to list, with the one thing to do about it.
  import Icon from '../Icon.svelte';
  let { icon, text, action, onclick, busy = false }: { icon?: string; text: string; action?: string; onclick?: (e: MouseEvent) => void; busy?: boolean } = $props();
</script>
<div class="none" role="status">
  {#if busy}<span class="spin"></span>{:else if icon}<Icon name={icon} size={20}/>{/if}
  <p>{text}</p>
  {#if action && onclick}<button type="button" class="btn sm" {onclick}>{action}</button>{/if}
</div>
<style>
  .none { flex:1; min-height:0; display:flex; flex-direction:column; align-items:center; justify-content:center; gap:8px; padding:0 20px 16px; text-align:center; color:var(--muted); font-size:13px; line-height:1.4; }
  p { max-width:34ch; text-wrap:balance; }
  .btn { color:var(--text); }
  @container (width < 230px) { .none { gap:6px; padding:0 12px 10px; font-size:12px; } .none > :global(.icon) { display:none; } }
  @container (height < 190px) and (width >= 230px) { .none { flex-direction:row; gap:10px; text-align:left; } p { min-width:0; } .btn { flex:none; } }
</style>
