<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Command palette: Ctrl+K or start typing anywhere. ↑/↓ choose, Enter runs, Esc closes. "in 30" delays power
  // actions; actions that can't be undone ask for a second Enter. With the calls module on, "call mom" searches
  // the phone's contacts.
  import { onMount, untrack } from 'svelte';
  import Icon from './Icon.svelte';
  import ClaudeAnswer from './ClaudeAnswer.svelte';
  import PaletteList from './PaletteList.svelte';
  import { copyClip, type Clip } from '../lib/clips'; // PROTOCOL 27
  import { hotkeyKeys } from '../lib/host';
  import { PaletteState, loadQuickKey, quickKey } from '../lib/palette.svelte';
  import { openDevice, openSheet, reduced, toast, ui } from '../lib/ui.svelte';

  // The query, items, contacts and clips live in lib/palette.svelte.ts (shared with the quick launcher); here
  // opening means this window’s device and tool pages.
  const copyFromPalette = (c: Clip) => copyClip(c).then(() => toast('Copied')).catch((e) => toast((e as Error).message, { error: true }));
  const pal = new PaletteState({
    device: openDevice, sheet: openSheet, copy: copyFromPalette,
  }, ui.paletteInit);
  let box: HTMLElement;
  let input: HTMLInputElement, listEl = $state<HTMLElement>(), ansEl = $state<HTMLElement>();
  // the quick launcher's hotkey (PROTOCOL 23.4), when it works: "Alt+Space opens this from anywhere"
  const quick = $derived(hotkeyKeys(quickKey.name));

  function keepFocus(e: KeyboardEvent) {
    if (e.key !== 'Tab') return;
    const controls = box.querySelectorAll<HTMLElement>('input,button:not(:disabled),a[href]');
    const first = controls[0], last = controls[controls.length-1];
    if (e.shiftKey && e.target === first || !e.shiftKey && e.target === last) {
      e.preventDefault();
      (e.shiftKey ? last : first).focus();
    }
  }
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
    if (!reduced()) box.animate([{opacity:0, transform:'translateY(-8px)'},{opacity:1, transform:'none'}], {duration:160, easing:'ease-out'});
    input.focus();
    input.setSelectionRange(pal.q.length, pal.q.length);
    loadQuickKey();
    return () => { pal.ask.close(); if (!ui.sheet && !ui.device) queueMicrotask(() => {
      const target = from?.isConnected && from !== document.body ? from : document.querySelector<HTMLElement>('.shell .find');
      target?.focus({ preventScroll:true });
    }); };
  });
</script>

<svelte:window onkeydown={keepFocus} />

<div class="pal" role="presentation" onpointerdown={(e) => { if (e.target === e.currentTarget) close(); }}>
  <div class="box" role="dialog" aria-modal="true" aria-label="Search and run" bind:this={box}>
    <div class="in">
      <Icon name="search" />
      <input bind:this={input} bind:value={pal.q} oninput={() => pal.typed()} onkeydown={key} type="text" role="combobox" aria-label="Search or run anything"
        aria-expanded={!pal.ask.open} aria-controls={pal.ask.open ? undefined : "pal-list"} aria-autocomplete="list" aria-activedescendant={!pal.ask.open && pal.items.length ? `po-${pal.sel}` : undefined}
        autocomplete="off" spellcheck="false" placeholder={pal.phone ? 'Search or run… lock laptop, call mom' : 'Search or run… lock laptop, sleep desk in 30'} />
      <button type="button" class="ib" aria-label="Close search" title="Close search · Esc" onclick={close}><Icon name="close" /></button>
    </div>
    {#if pal.ask.open}<ClaudeAnswer a={pal.ask} bind:box={ansEl} />
    {:else}<PaletteList {pal} id="pal-list" opt="po" bind:list={listEl} onrun={runAt}
      empty={pal.q.trim() ? `Nothing matches “${pal.q.trim()}”.` : 'Type a device, an action or a contact.'} />{/if}
    <p class="foot">{#if pal.ask.open}Type to ask something else · <kbd>Esc</kbd> back{:else}<kbd>↑</kbd><kbd>↓</kbd> choose · <kbd>Enter</kbd> run · {pal.clipQ != null ? 'Enter copies it here · Ctrl+Shift+V back' : pal.hint || 'add “in 30” to delay power actions · Ctrl+Shift+V clips'}
      {#if quick.length && pal.clipQ == null && !pal.hint}<span class="qk">{#each quick as k, i (i)}<kbd>{k}</kbd>{/each} opens this from anywhere</span>{/if}{/if}</p>
  </div>
</div>

<style>
  .pal { position: fixed; inset: 0; z-index: 70; background: rgb(0 0 0 / .34); display: flex; justify-content: center; align-items: flex-start; padding: 10px 12px; }
  .box { width: min(680px, 100%); max-height: min(740px, 100%); display: flex; flex-direction: column; border-radius: 20px; background: var(--surface); border: 1px solid var(--line); box-shadow: 0 30px 70px -20px #000c; overflow: hidden; }
  .in { display: flex; align-items: center; gap: 10px; padding: 12px 14px; border-bottom: 1px solid var(--line); color: var(--muted); }
  .in input { flex: 1; background: none; border: 0; outline: none; font-size: 15px; color: var(--text); min-width: 0; }
  @media (max-height: 440px) { .foot { display: none; } }
  .qk { margin-left: auto; display: inline-flex; gap: 3px; align-items: center; }
  .foot { padding: 8px 14px; border-top: 1px solid var(--line); color: var(--faint); font-size: 11px; display: flex; gap: 4px; align-items: center; flex-wrap: wrap; }
</style>
