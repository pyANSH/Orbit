<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts" module>
  export interface Item { label: string; icon?: string; danger?: boolean; sep?: boolean; head?: string; run: () => void }
</script>

<script lang="ts">
  // A small popover menu anchored to a button: arrow keys move, Enter runs, Esc / outside click closes and returns
  // focus to the anchor.
  import { onMount, tick, type Snippet } from 'svelte';
  import { scale } from 'svelte/transition';
  import Icon from './Icon.svelte';
  import { reduced } from '../lib/ui.svelte';

  let { anchor, items, onclose, row }: { row?: Snippet<[Item,number]>; anchor: HTMLElement; items: Item[]; onclose: () => void } = $props();

  let el: HTMLElement;
  let top = $state(0), left = $state(0), up = $state(false);

  function place() {
    const r = anchor.getBoundingClientRect(), w = el?.offsetWidth || 220, h = el?.offsetHeight || 200;
    up = r.bottom + h + 8 > innerHeight && r.top - h - 8 > 0;
    top = up ? r.top - h - 6 : r.bottom + 6;
    left = Math.max(8, Math.min(innerWidth - w - 8, r.right - w));
  }
  function close(refocus = true) {
    const target = anchor;
    onclose();
    if (refocus) target.focus();
  }
  function key(e: KeyboardEvent) {
    const bs = [...el.querySelectorAll<HTMLButtonElement>('button')], i = bs.indexOf(document.activeElement as HTMLButtonElement);
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') { e.preventDefault(); bs[(i + (e.key === 'ArrowDown' ? 1 : bs.length - 1)) % bs.length]?.focus(); }
    else if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); close(); }
    else if (e.key === 'Tab') close(false);
  }
  onMount(() => {
    // Fixed descendants of a contained widget would otherwise be clipped to its bounds.
    if (el.closest('[data-widget]')) {
      el.popover = 'manual';
      el.showPopover();
    }
    place();
    tick().then(() => { place(); el.querySelector('button')?.focus(); });
    const out = (e: PointerEvent) => { if (!el.contains(e.target as Node) && !anchor.contains(e.target as Node)) close(false); };
    const re = () => place();
    document.addEventListener('pointerdown', out, true);
    addEventListener('resize', re);
    return () => { document.removeEventListener('pointerdown', out, true); removeEventListener('resize', re); };
  });
</script>

<div class="menu" class:up role="menu" tabindex="-1" bind:this={el} onkeydown={key} style:top={`${top}px`} style:left={`${left}px`}
  transition:scale={{ start: 0.92, duration: reduced() ? 0 : 160, opacity: 0 }}>
  {#each items as it, i (i)}
    {#if it.sep}<hr />{/if}
    {#if it.head}<p class="mh" role="presentation">{it.head}</p>{/if}
    <button type="button" role="menuitem" class:danger={it.danger} onclick={() => { close(); it.run(); }}>
      {#if row}{@render row(it,i)}
      {:else}{#if it.icon}<Icon name={it.icon} size={15} />{/if}<span>{it.label}</span>{/if}
    </button>
  {/each}
</div>

<style>
  .menu {
    position: fixed; margin: 0; inset: auto; color: var(--text); z-index: 80; min-width: 200px; max-width: min(320px, calc(100vw - 16px)); max-height: 60vh; overflow: auto; padding: 5px;
    border-radius: 14px; background: var(--raised); border: 1px solid var(--line); box-shadow: 0 18px 40px -12px #000a; transform-origin: top right;
  }
  .menu.up { transform-origin: bottom right; }
  button { display: flex; align-items: center; gap: 10px; width: 100%; padding: 8px 10px; border-radius: 9px; font-size: 13px; color: var(--text); }
  button:hover, button:focus-visible { background: var(--raised-hover); outline: none; }
  button span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .mh { padding: 6px 10px 3px; font-size: 11px; font-weight: 500; color: var(--muted); }
  .danger { color: var(--danger); }
  hr { border: 0; border-top: 1px solid var(--line); margin: 4px 2px; }
</style>
