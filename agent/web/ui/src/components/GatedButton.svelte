<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // A button that needs a permission (lib/gate.ts). Granted: a plain button. Not granted: the button is disabled
  // (aria-disabled, so it stays in the Tab order and can tell why) and a tooltip on hover and focus says what's
  // missing and how to turn it on. The tooltip hangs off a wrapper, so hovering works although the button is
  // disabled; it's also the button's accessible description. A click (or a tap, where nothing hovers) shows the
  // same words as a toast and does nothing else.
  import type { Snippet } from 'svelte';
  import type { HTMLButtonAttributes } from 'svelte/elements';
  import { gateText, type Gate } from '../lib/gate';
  import { toast } from '../lib/ui.svelte';

  let { gate, block = false, class: cls = '', onclick, children, ...rest }: HTMLButtonAttributes & {
    gate: Gate; block?: boolean; class?: string; onclick?: (e: MouseEvent) => void; children: Snippet;
  } = $props();

  const uid = $props.id();
  const text = $derived(gateText(gate));
  function blocked(e: MouseEvent) {
    e.preventDefault();
    e.stopPropagation();
    toast(text, { error: true });
  }
</script>

{#if gate.ok}
  <button type="button" class={cls} {onclick} {...rest}>{@render children()}</button>
{:else}
  <span class="gated" class:block>
    <button type="button" class="{cls} off" {...rest} aria-disabled="true" aria-describedby="gt-{uid}" onclick={blocked}>{@render children()}</button>
    <span class="tip" id="gt-{uid}" role="tooltip">{text}</span>
  </span>
{/if}

<style>
  .gated { position: relative; display: inline-flex; }
  .gated.block { display: flex; }
  .gated.block > button { flex: 1; min-width: 0; }
  .off { opacity: 0.5; cursor: not-allowed; }
  .tip {
    position: absolute; left: 50%; bottom: calc(100% + 6px); translate: -50% 0; z-index: 30;
    width: max-content; max-width: min(320px, 80vw); padding: 7px 10px; border-radius: 8px;
    background: var(--text); color: var(--bg); font-size: 12px; line-height: 1.35; text-align: left; white-space: normal;
    pointer-events: none; opacity: 0; visibility: hidden; transition: opacity 0.12s;
  }
  .gated:hover .tip, .gated:focus-within .tip { opacity: 1; visibility: visible; }
  @media (prefers-reduced-motion: reduce) { .tip { transition: none; } }
</style>
