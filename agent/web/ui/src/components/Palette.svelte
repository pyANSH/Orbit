<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Command palette: Ctrl+K or start typing anywhere. ↑/↓ choose, Enter runs, Esc closes. "in 30" delays power
  // actions; actions that can't be undone ask for a second Enter. With the calls module on, "call mom" searches
  // the phone's contacts.
  import { onMount, untrack } from 'svelte';
  import { fade, scale } from 'svelte/transition';
  import Icon from './Icon.svelte';
  import ClaudeAnswer from './ClaudeAnswer.svelte';
  import PaletteList from './PaletteList.svelte';
  import { copyClip, type Clip } from '../lib/clips'; // PROTOCOL 27
  import { hotkeyKeys } from '../lib/host';
  import { PaletteState, loadQuickKey, quickKey } from '../lib/palette.svelte';
  import { openDevice, openSheet, reduced, toast, ui } from '../lib/ui.svelte';

  // The query, items, contacts and clips live in lib/palette.svelte.ts (shared with the quick launcher); here
  // opening means this window's device view and sheets.
  const copyFromPalette = (c: Clip) => copyClip(c).then(() => toast('Copied')).catch((e) => toast((e as Error).message, { error: true }));
  const pal = new PaletteState({
    device: openDevice, sheet: openSheet, copy: copyFromPalette,
  }, ui.paletteInit);
  let input: HTMLInputElement, listEl = $state<HTMLElement>(), ansEl = $state<HTMLElement>();
  // the quick launcher's hotkey (PROTOCOL 23.4), when it works: "Alt+Space opens this from anywhere"
  const quick = $derived(hotkeyKeys(quickKey.name));

  function close() { ui.palette = false; ui.paletteInit = ''; }
  function runAt(i: number) {
    const it = pal.pick(i);
    if (!it) return;
    if (!it.stay) close(); // Claude's answer shows here
    it.run();
  }
  function key(e: KeyboardEvent) {
    if (pal.nav(e, pal.ask.open ? ansEl : listEl)) return;
    if (e.key === 'Enter') { e.preventDefault(); if (pal.ask.open) return; if (pal.items.length) runAt(pal.sel); else pal.settle().then(() => runAt(pal.sel)); } // a sentence typed fast waits for its row (PROTOCOL 49.11)
    else if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); if (pal.ask.open) { pal.ask.close(); input.select(); } else close(); }
  }
  $effect(() => { if (ui.paletteAsk) { ui.paletteAsk = false; untrack(() => { pal.ask.last(); }); } }); // the island's Reply on an answer
  onMount(() => {
    const from = document.activeElement as HTMLElement | null;
    input.focus();
    input.setSelectionRange(pal.q.length, pal.q.length);
    loadQuickKey();
    return () => { pal.ask.close(); if (from?.isConnected) from.focus({ preventScroll: true }); };
  });
</script>

<div class="pal" role="presentation" onpointerdown={(e) => { if (e.target === e.currentTarget) close(); }} transition:fade={{ duration: reduced() ? 0 : 140 }}>
  <div class="box" role="dialog" aria-modal="true" aria-label="Search and run" transition:scale={{ start: 0.96, duration: reduced() ? 0 : 200, opacity: 0 }}>
    <div class="in">
      <Icon name="search" />
      <input bind:this={input} bind:value={pal.q} oninput={() => pal.typed()} onkeydown={key} type="text" role="combobox"
        aria-expanded="true" aria-controls="pal-list" aria-autocomplete="list" aria-activedescendant={pal.items.length ? `po-${pal.sel}` : undefined}
        autocomplete="off" spellcheck="false" placeholder={pal.phone ? 'Search or run… lock laptop, call mom' : 'Search or run… lock laptop, sleep desk in 30'} />
      <kbd>Esc</kbd>
    </div>
    {#if pal.ask.open}<ClaudeAnswer a={pal.ask} bind:box={ansEl} />
    {:else}<PaletteList {pal} id="pal-list" opt="po" bind:list={listEl} onrun={runAt}
      empty={pal.q.trim() ? `Nothing matches “${pal.q.trim()}”.` : 'Type a device, an action or a contact.'} />{/if}
    <p class="foot">{#if pal.ask.open}Type to ask something else · <kbd>Esc</kbd> back{:else}<kbd>↑</kbd><kbd>↓</kbd> choose · <kbd>Enter</kbd> run · {pal.clipQ != null ? 'Enter copies it here · Ctrl+Shift+V back' : pal.hint || 'add “in 30” to delay power actions · Ctrl+Shift+V clips'}
      {#if quick.length && pal.clipQ == null && !pal.hint}<span class="qk">{#each quick as k, i (i)}<kbd>{k}</kbd>{/each} opens this from anywhere</span>{/if}{/if}</p>
  </div>
</div>

<style>
  .pal { position: fixed; inset: 0; z-index: 70; background: color-mix(in srgb, var(--bg) 55%, transparent); backdrop-filter: blur(6px); display: flex; justify-content: center; align-items: flex-start; padding: 8vh 12px 12px; }
  .box { width: min(560px, 100%); max-height: 76vh; display: flex; flex-direction: column; border-radius: 20px; background: var(--raised); border: 1px solid var(--line); box-shadow: 0 30px 70px -20px #000c; overflow: hidden; }
  .in { display: flex; align-items: center; gap: 10px; padding: 12px 14px; border-bottom: 1px solid var(--line); color: var(--muted); }
  .in input { flex: 1; background: none; border: 0; outline: none; font-size: 15px; color: var(--text); min-width: 0; }
  .qk { margin-left: auto; display: inline-flex; gap: 3px; align-items: center; }
  .foot { padding: 8px 14px; border-top: 1px solid var(--line); color: var(--faint); font-size: 11px; display: flex; gap: 4px; align-items: center; flex-wrap: wrap; }
</style>
