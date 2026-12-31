<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // One line of a card. The whole line is the target and lights up under the pointer, its own buttons included.
  import type { Snippet } from 'svelte';
  import Icon from '../Icon.svelte';
  let { title, sub = '', icon, img, lead, trail, value = '', onclick, label, dim = false, disabled = false, on, warn = false, bar, wrap = false }: {
    title: string; sub?: string; icon?: string; img?: string; lead?: Snippet; trail?: Snippet; value?: string; onclick?: (e: MouseEvent) => void;
    label?: string; dim?: boolean; disabled?: boolean; on?: boolean; warn?: boolean; bar?: number; wrap?: boolean;
  } = $props();
</script>

<div class="kr" class:act={onclick && !disabled} class:dim class:wrap class:done={on}>
  {#if onclick}<button type="button" class="hit" {onclick} {disabled} role={on === undefined ? undefined : 'checkbox'} aria-checked={on} aria-label={label || [title,sub,value].filter(Boolean).join(', ')}></button>{/if}
  {#if lead}<span class="lead">{@render lead()}</span>
  {:else if img}<span class="lead pic"><img src={img} alt="" draggable="false"/></span>
  {:else if icon}<span class="lead box"><Icon name={icon} size={16}/></span>{/if}
  <span class="tx">
    <span class="a"><b>{title}</b>{#if value}<span class="v" class:warn>{value}</span>{/if}</span>
    {#if bar !== undefined}<span class="bar" class:warn style:--p={Math.max(.015,Math.min(1,bar))}></span>{/if}
    {#if sub}<small class:warn>{sub}</small>{/if}
  </span>
  {#if trail}<span class="trail">{@render trail()}</span>{/if}
</div>

<style>
  .kr { position:relative; display:flex; align-items:center; gap:12px; flex:none; height:48px; margin:0 8px; padding:0 8px; border-radius:12px; min-width:0; }
  .kr.wrap { height:auto; min-height:40px; padding-block:8px; }
  .act:hover { background:var(--raised); }
  .act:active { background:var(--raised-hover); }
  .hit { position:absolute; inset:0; border-radius:inherit; }
  .hit:focus-visible { outline-offset:-2px; border-radius:12px; }
  .lead { flex:none; display:grid; place-items:center; width:34px; height:34px; }
  .box { border-radius:10px; background:var(--raised); color:var(--text); }
  .act:hover .box { background:var(--raised-hover); }
  .pic { border-radius:9px; overflow:hidden; background:var(--raised); }
  .pic img { width:100%; height:100%; object-fit:cover; }
  .lead, .tx { pointer-events:none; }
  .tx { flex:1; min-width:0; display:grid; gap:2px; line-height:1.3; }
  .a { display:flex; align-items:baseline; gap:10px; min-width:0; }
  b { flex:1; min-width:0; font-size:13.5px; font-weight:500; overflow:hidden; text-overflow:ellipsis; white-space:nowrap; }
  .wrap b { white-space:normal; overflow-wrap:anywhere; }
  small { font-size:12px; color:var(--muted); overflow:hidden; text-overflow:ellipsis; white-space:nowrap; }
  .v { flex:none; font-size:12px; color:var(--muted); font-variant-numeric:tabular-nums; }
  small.warn, .v.warn { color:var(--warn); }
  .bar { position:relative; height:5px; margin:3px 0 2px; border-radius:3px; background:var(--raised-hover); overflow:hidden; }
  .bar::after { content:''; position:absolute; inset:0; border-radius:3px; background:var(--live); transform:scaleX(var(--p)); transform-origin:left; }
  .bar.warn::after { background:var(--warn); }
  .dim :is(b,.lead) { opacity:.6; }
  .done b { color:var(--muted); text-decoration:line-through; }
  .trail { position:relative; display:flex; align-items:center; gap:2px; flex:none; margin-right:-4px; pointer-events:none; }
  .trail :global(:is(button,input,a,label,[role=slider])) { pointer-events:auto; }
</style>
