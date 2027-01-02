<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // A small popup menu under its button (the "+" menu, a note's "…"). ↑ ↓ Home End move, Enter picks, Esc or a
  // click outside closes. The parent wraps button and menu in a position: relative box.
  import { onMount } from 'svelte';
  import { scale } from 'svelte/transition';
  import Icon from '../components/Icon.svelte';
  import { reduced } from '../lib/ui.svelte';

  export interface MenuItem { id: string; label: string; icon?: string; hint?: string; sep?: boolean; danger?: boolean; checked?: boolean }
  let { items, label, onpick, onclose, align = 'right' }: { items: MenuItem[]; label: string; onpick: (id: string) => void; onclose: () => void; align?: 'left' | 'right' } = $props();
  let el = $state<HTMLElement>(), dx = $state(0), up = $state(false);

  const btns = () => [...(el?.querySelectorAll<HTMLElement>('[role^="menuitem"]') || [])];
  onMount(() => {
    const from = document.activeElement as HTMLElement | null;
    // it stays on the screen: moved sideways at an edge, above its button when there is only room there
    const at = el?.offsetParent?.getBoundingClientRect();
    if (el && at) {
      const w = el.offsetWidth, h = el.offsetHeight, left = align === 'left' ? at.left : at.right - w;
      dx = Math.max(8, Math.min(left, innerWidth - 8 - w)) - left;
      up = at.bottom + 6 + h > innerHeight - 8 && at.top - 6 - h >= 8;
    }
    btns()[0]?.focus({ preventScroll: true });
    const out = (e: PointerEvent) => { if (el && !el.contains(e.target as Node) && !(e.target as HTMLElement).closest?.('[aria-haspopup="menu"]')) onclose(); };
    document.addEventListener('pointerdown', out, true);
    return () => { document.removeEventListener('pointerdown', out, true); if (from?.isConnected && el?.contains(document.activeElement)) from.focus({ preventScroll: true }); };
  });
  function key(e: KeyboardEvent) {
    const b = btns(), i = b.indexOf(document.activeElement as HTMLElement);
    const to = e.key === 'ArrowDown' ? (i + 1) % b.length : e.key === 'ArrowUp' ? (i - 1 + b.length) % b.length : e.key === 'Home' ? 0 : e.key === 'End' ? b.length - 1 : -1;
    if (to >= 0) { e.preventDefault(); e.stopPropagation(); b[to]?.focus(); }
    else if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); onclose(); }
    else if (e.key === 'Tab') onclose();
  }
</script>

<div class="menu" class:left={align === 'left'} class:up style:translate={dx ? `${dx}px` : undefined} role="menu" aria-label={label} tabindex="-1" bind:this={el} onkeydown={key} transition:scale={{ start: 0.96, duration: reduced() ? 0 : 120, opacity: 0 }}>
  {#each items as it (it.id)}
    {#if it.sep}<div class="sep" role="separator"></div>{/if}
    <button type="button" class="mi" class:danger={it.danger} role={it.checked === undefined ? 'menuitem' : 'menuitemcheckbox'} aria-checked={it.checked} onclick={() => { onclose(); onpick(it.id); }}>
      {#if it.icon}<Icon name={it.icon} size={15} />{/if}
      <span class="grow">{it.label}</span>
      {#if it.checked}<Icon name="check" size={14} />{/if}
      {#if it.hint}<span class="hk">{it.hint}</span>{/if}
    </button>
  {/each}
</div>

<style>
  .menu { position: absolute; z-index: 30; top: calc(100% + 6px); right: 0; min-width: 230px; max-width: min(300px, calc(100vw - 24px)); padding: 5px; border-radius: 14px; background: var(--surface); border: 1px solid var(--line); box-shadow: 0 18px 50px -18px #000b, 0 2px 8px -4px #0006; transform-origin: top right; outline: none; }
  .menu.left { right: auto; left: 0; transform-origin: top left; }
  .menu.up { top: auto; bottom: calc(100% + 6px); transform-origin: bottom right; }
  .menu.up.left { transform-origin: bottom left; }
  .mi { display: flex; align-items: center; gap: 10px; width: 100%; min-height: 34px; padding: 0 10px; border-radius: 9px; font-size: 13.5px; color: var(--text); text-align: left; }
  @media (pointer: coarse) { .mi { min-height: 44px; font-size: 14.5px; } }
  .mi:hover, .mi:focus-visible { background: var(--raised); outline: none; }
  .mi :global(svg) { color: var(--muted); }
  .mi.danger, .mi.danger :global(svg) { color: var(--danger); }
  .grow { flex: 1; min-width: 0; }
  .hk { color: var(--faint); font-size: 11.5px; white-space: nowrap; }
  .sep { height: 1px; margin: 5px 6px; background: var(--line); }
</style>
