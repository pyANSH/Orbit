<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // A small panel under a toolbar button (a base's filter, sort, group and properties settings): the parent wraps
  // button and panel in a position: relative box, as for Menu. It takes the focus when it opens and gives it back
  // when it closes; Esc or a click outside closes it.
  import { onMount, type Snippet } from 'svelte';
  import { scale } from 'svelte/transition';
  import { reduced } from '../lib/ui.svelte';

  let { label, onclose, align = 'left', wide = false, children }: { label: string; onclose: () => void; align?: 'left' | 'right'; wide?: boolean; children: Snippet } = $props();
  let el = $state<HTMLElement>();

  onMount(() => {
    const from = document.activeElement as HTMLElement | null;
    (el?.querySelector<HTMLElement>('select, input, button') ?? el)?.focus({ preventScroll: true });
    const out = (e: PointerEvent) => { if (el && !el.contains(e.target as Node) && !(e.target as HTMLElement).closest?.('[aria-haspopup="dialog"], .menu')) onclose(); };
    document.addEventListener('pointerdown', out, true);
    return () => { document.removeEventListener('pointerdown', out, true); if (from?.isConnected && (el?.contains(document.activeElement) || document.activeElement === document.body)) from.focus({ preventScroll: true }); };
  });
  function key(e: KeyboardEvent) { if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); onclose(); } }
</script>

<div class="bp" class:right={align === 'right'} class:wide role="dialog" aria-label={label} tabindex="-1" bind:this={el} onkeydown={key} transition:scale={{ start: 0.96, duration: reduced() ? 0 : 120, opacity: 0 }}>
  {@render children()}
</div>

<style>
  .bp { position: absolute; z-index: 30; top: calc(100% + 6px); left: 0; width: 300px; max-width: calc(100vw - 24px); max-height: min(420px, 70vh); overflow-y: auto; display: grid; gap: 8px; padding: 10px; border-radius: 14px; background: var(--surface); border: 1px solid var(--line); box-shadow: 0 18px 50px -18px #000b, 0 2px 8px -4px #0006; transform-origin: top left; outline: none; scrollbar-width: thin; font-size: 13px; }
  .bp.wide { width: 360px; }
  .bp.right { left: auto; right: 0; transform-origin: top right; }
</style>
