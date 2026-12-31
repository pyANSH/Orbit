<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Keep the page’s own Back action independent of the bar’s Close button.
  import { onMount, type Snippet } from 'svelte';
  import Icon from './Icon.svelte';
  import { backPage, closeSheet, currentButton, enterPage, ui } from '../lib/ui.svelte';

  let { title, children, tools, onback, wide = false, full = false }: { title: string; children: Snippet; tools?: Snippet; onback?: () => void; wide?: boolean; full?: boolean } = $props(); // wide: up to 1040 px (Settings' sidebar); full: the window's width, up to 1680 px (a list beside a reading pane: Meetings)
  let el: HTMLElement;
  onMount(() => {
    (el.querySelector<HTMLElement>('[autofocus]') || el).focus({ preventScroll: true });
  });
</script>

<div class="sheet board-page" class:wide class:full role="dialog" aria-label={title} tabindex="-1" bind:this={el} {@attach enterPage}>
  <header>
    {#if onback || ui.canBack}<button type="button" class="ib back press" onclick={onback || backPage} aria-label="Back" title="Back · Esc"><Icon name="chevron_left" size={20} /></button>{/if}
    {#if !onback && !ui.canBack && !ui.visibleButtons.includes(currentButton())}
      <button type="button" class="ib press" onclick={closeSheet} aria-label={'Close '+title}><Icon name="close" size={20}/></button>
    {/if}
    <h2>{title}</h2>
    {#if tools}<div class="tools">{@render tools()}</div>{/if}
  </header>
  <div class="body">{@render children()}</div>
</div>

<style>
  .sheet {
    display: flex; flex-direction: column; outline: none;
  }
  header { display: flex; flex-wrap: wrap; align-items: center; gap: 6px; padding: 12px var(--pad); max-width: 720px; width: 100%; margin: 0 auto; }
  h2 { flex: 1; font-size: 22px; font-weight: 600; letter-spacing: -.025em; }
  .tools { display: flex; flex-wrap: wrap; gap: 6px; }
  .body { flex: 1; overflow: auto; scrollbar-gutter: stable; scrollbar-width: thin; scrollbar-color: var(--line) transparent; }
  .body > :global(*) { max-width: 720px; margin: 0 auto; padding: 0 var(--pad) 32px; }
  .wide header, .wide .body > :global(*) { max-width: 1040px; }
  .full header, .full .body > :global(*) { max-width: 1680px; }
</style>
