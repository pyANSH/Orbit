<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // A form of the CRM over the Notes sheet. It takes the focus and gives it back; Esc or a click outside closes it. Keys
  // stay in it, so the sheet's shortcuts don't run behind it.
  import { onMount, type Snippet } from 'svelte';
  import { fade, fly } from 'svelte/transition';
  import { reduced } from '../lib/ui.svelte';

  let { title, onclose, children }: { title: string; onclose: () => void; children: Snippet } = $props();
  const ms = (n: number) => (reduced() ? 0 : n);
  let box = $state<HTMLElement>();
  const inside = () => [...(box?.querySelectorAll<HTMLElement>('input, select, textarea, button') || [])].filter((x) => !(x as HTMLInputElement).disabled && x.tabIndex >= 0);

  onMount(() => {
    const from = document.activeElement as HTMLElement | null;
    (box?.querySelector<HTMLElement>('[data-first]') ?? inside()[0] ?? box)?.focus({ preventScroll: true });
    return () => { if (from?.isConnected) from.focus({ preventScroll: true }); };
  });
  function key(e: KeyboardEvent) {
    e.stopPropagation();
    if (e.key === 'Escape') { e.preventDefault(); onclose(); } else if (e.key === 'Tab') {
      const l = inside(), at = document.activeElement;
      if (e.shiftKey ? at === l[0] || at === box : at === l.at(-1)) { e.preventDefault(); l.at(e.shiftKey ? -1 : 0)?.focus(); }
    }
  }
</script>

<div class="ask touch" role="presentation" onpointerdown={(e) => { if (e.target === e.currentTarget) onclose(); }} transition:fade={{ duration: ms(140) }}>
  <div class="box" role="dialog" aria-modal="true" aria-label={title} tabindex="-1" bind:this={box} onkeydown={key} transition:fly={{ y: 16, duration: ms(220), opacity: 0 }}>
    <h3>{title}</h3>
    {@render children()}
  </div>
</div>

<style>
  .ask { position: fixed; inset: 0; z-index: 70; background: color-mix(in srgb, var(--bg) 55%, transparent); backdrop-filter: blur(4px); display: flex; align-items: center; justify-content: center; padding: 16px; }
  .box { display: grid; gap: 12px; width: min(480px, 100%); max-height: calc(100vh - 32px); max-height: calc(100dvh - 32px); overflow: auto; padding: 18px; border-radius: 18px; background: var(--surface); border: 1px solid var(--line); box-shadow: 0 30px 70px -20px #000c; outline: none; }
  h3 { font-size: 15px; font-weight: 600; }
  @media (max-width: 560px) { .ask { padding: 8px; align-items: flex-end; } .box { max-height: calc(100vh - 16px); max-height: calc(100dvh - 16px); padding: 16px; } }
</style>
