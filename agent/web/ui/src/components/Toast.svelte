<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // One status line at the bottom. With Undo (shutdown / restart / shortcuts) a bar shows the time left; Ctrl+Z works too.
  import { fly } from 'svelte/transition';
  import Icon from './Icon.svelte';
  import { hideToast, reduced, runUndo, toastState } from '../lib/ui.svelte';

  const t = $derived(toastState.cur);
</script>

<div class="wrap" role="status" aria-live="polite">
  {#key t?.id}
    {#if t}
      <div class="toast" class:err={t.error} in:fly={{ y: 16, duration: reduced() ? 0 : 220 }} out:fly={{ y: 8, duration: reduced() ? 0 : 160 }}>
        {#if t.error}<Icon name="close" size={15} />{/if}
        <span class="msg">{t.msg}</span>
        {#if t.undo}
          <button type="button" class="btn sm press" onclick={runUndo} aria-keyshortcuts="Control+Z"><Icon name="undo" size={14} />Undo</button>
          <i class="bar" style:--d={`${Math.max(0, t.undo.until - Date.now())}ms`}></i>
        {:else}
          {#if t.fix}<button type="button" class="btn sm press" onclick={t.fix.run}>{t.fix.label}</button>{/if}
          <button type="button" class="ib sm press x" onclick={hideToast} aria-label="Dismiss"><Icon name="close" size={14} /></button>
        {/if}
      </div>
    {/if}
  {/key}
</div>

<style>
  .wrap { position: fixed; left: 0; right: 0; bottom: 76px; z-index: 90; display: flex; justify-content: center; pointer-events: none; padding: 0 12px; }
  .toast {
    pointer-events: auto; position: relative; overflow: hidden; display: flex; align-items: center; gap: 10px; max-width: 520px;
    padding: 8px 8px 8px 14px; border-radius: 16px; background: var(--raised); border: 1px solid var(--line); box-shadow: 0 16px 40px -14px #000c; font-size: 13px;
  }
  .toast.err { color: var(--bad); }
  .msg { flex: 1; color: var(--text); }
  .bar { position: absolute; left: 0; bottom: 0; height: 2px; width: 100%; background: var(--live); transform-origin: left; animation: drain var(--d) linear forwards; }
  @keyframes drain { to { transform: scaleX(0); } }
  .x { opacity: .7; }
</style>
