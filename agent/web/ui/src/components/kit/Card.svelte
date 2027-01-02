<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // The frame every card on the board has: a heading in the same place, its buttons at the right, then the content.
  // Cards don't scroll, so the wheel always moves the board. Text to read (scroll) is the exception.
  import type { Snippet } from 'svelte';
  import Icon from '../Icon.svelte';
  let { title, sub = '', note = '', count = 0, open, actions, children, scroll = false, inset = true }: {
    title: string; sub?: string; note?: string; count?: number; open?: (e: MouseEvent) => void; actions?: Snippet; children?: Snippet; scroll?: boolean; inset?: boolean;
  } = $props();
</script>

<div class="card">
  <header class:tall={note}>
    {#if open}
      <button type="button" class="title" onclick={open}><span class="t">{title}</span>{#if count}<span class="n">{count}</span>{/if}<Icon name="chevron_right" size={14}/>{#if sub}<small>{sub}</small>{/if}</button>
    {:else}<h2 class="title"><span class="t">{title}</span>{#if count}<span class="n">{count}</span>{/if}{#if sub}<small>{sub}</small>{/if}</h2>{/if}
    {#if note}<small class="note">{note}</small>{/if}
    {#if actions}<div class="acts">{@render actions()}</div>{/if}
  </header>
  <div class="body" class:scroll class:inset>{@render children?.()}</div>
</div>

<style>
  .card { display:flex; flex-direction:column; height:100%; min-width:0; }
  header { display:flex; align-items:center; gap:8px; flex:none; height:44px; padding:4px 8px 0 16px; }
  .title { display:flex; align-items:center; gap:6px; min-width:0; flex:1; height:32px; font-size:14px; font-weight:600; text-align:left; color:var(--text); }
  .t { overflow:hidden; text-overflow:ellipsis; white-space:nowrap; }
  .n { color:var(--muted); font-weight:500; }
  .title small { color:var(--muted); font-size:12px; font-weight:400; margin-left:auto; padding-right:8px; white-space:nowrap; }
  .title :global(.icon) { color:var(--muted); opacity:0; translate:-4px 0; transition:opacity .15s,translate .15s; }
  button.title:is(:hover,:focus-visible) :global(.icon) { opacity:1; translate:0 0; }
  .tall { position:relative; height:60px; padding-bottom:20px; }
  .note { position:absolute; left:16px; right:16px; top:34px; font-size:12px; color:var(--muted); overflow:hidden; text-overflow:ellipsis; white-space:nowrap; }
  .acts { display:flex; align-items:center; gap:2px; }
  .body { flex:1; min-height:0; overflow:hidden; display:flex; flex-direction:column; }
  .body.inset { padding:0 16px 14px; }
  .scroll { overflow:auto; scrollbar-width:thin; scrollbar-color:var(--line) transparent; }
</style>
