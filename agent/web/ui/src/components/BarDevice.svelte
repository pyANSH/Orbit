<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  import { onDestroy, tick } from 'svelte';
  import { api, enc } from '../lib/api';
  import { deviceCell } from '../lib/devicecell.svelte';
  import type { Device } from '../lib/types';
  import { pressBar, ui } from '../lib/ui.svelte';
  import { priv } from '../lib/privacy.svelte';
  import Icon from './Icon.svelte';
  import DeviceControls from './DeviceControls.svelte';
  import BoardRing from './BoardRing.svelte';

  let { d, active }: { d: Device; active: boolean } = $props();
  const c = deviceCell(() => d);
  const label = $derived((active ? 'Close ' : '') + c.label);
  let button: HTMLButtonElement, card = $state<HTMLElement>();
  let timer = 0, left = $state(0), show = $state(false), camera = $state(false);

  function close() { clearTimeout(timer); show = false; }
  function leave() {
    clearTimeout(timer);
    if (!card?.contains(document.activeElement)) timer = window.setTimeout(close, 180);
  }
  async function peek(keyboard = false) {
    clearTimeout(timer);
    if (active) return;
    const r = button.getBoundingClientRect();
    left = Math.max(12, Math.min(innerWidth - 292, r.left + r.width / 2 - 140));
    show = true;
    if (keyboard) {
      await tick();
      (card?.querySelector<HTMLElement>('button, input') || card)?.focus();
    }
  }
  function key(e: KeyboardEvent) {
    if (e.key === 'ArrowDown' && !active) { e.preventDefault(); peek(true); }
  }
  function escape(e: KeyboardEvent) {
    if (show && e.key === 'Escape') {
      e.preventDefault(); e.stopPropagation();
      if (card?.contains(document.activeElement)) button.focus();
      close();
    }
  }
  $effect(() => {
    void ui.sheet; void ui.device; void ui.palette;
    close();
  });
  $effect(() => {
    if (!show) return;
    const out = (e: Event) => { if (!card?.contains(e.target as Node) && !button.contains(e.target as Node)) close(); };
    document.addEventListener('pointerdown', out, true);
    document.addEventListener('focusin', out);
    document.addEventListener('keydown', escape);
    window.addEventListener('resize', close);
    return () => {
      document.removeEventListener('pointerdown', out, true);
      document.removeEventListener('focusin', out);
      document.removeEventListener('keydown', escape);
      window.removeEventListener('resize', close);
    };
  });
  const linkId = $derived(show && c.phone && d.online && !c.notHome ? d.id : '');
  $effect(() => {
    if (!linkId) return;
    // Like PhoneLink, only offer the camera on phones whose agent has the link endpoint.
    const ctl = new AbortController();
    api('/api/devices/' + enc(linkId) + '/link', { signal: ctl.signal }).then(() => { if (!ctl.signal.aborted) camera = true; }).catch(() => {});
    return () => { ctl.abort(); camera = false; };
  });
  onDestroy(close);
</script>

<button type="button" class="bar-device" class:off={c.off} data-bar={'device:' + d.id} aria-label={label}
  aria-expanded={active} aria-keyshortcuts="ArrowDown" aria-describedby={active ? undefined : 'peek-help'} bind:this={button}
  onpointerenter={(e) => { if (e.pointerType !== 'touch' && !active) { clearTimeout(timer); timer = window.setTimeout(peek, 260); } }}
  onpointerleave={leave} onkeydown={key} onclick={() => { close(); pressBar(button, '', '', d.id); }}>
  {#if active}<Icon name="close" size={18} />
  {:else}<BoardRing {d} ringing={c.ringing} state={c.state} />{/if}
</button>
{#if show && !active}
  <div data-peek role="group" aria-label={'Quick controls for ' + c.name} tabindex="-1" bind:this={card} style:left={left + 'px'}
    onpointerenter={() => clearTimeout(timer)} onpointerleave={leave}>
    <div class="name">
      <BoardRing {d} ringing={c.ringing} size={40} state={c.state} />
      <div><b>{c.name}</b><small>{c.base}{c.bat && d.online ? ', ' + c.bat.lv + '%' : ''}</small></div>
    </div>
    <DeviceControls {c} {camera} />
    {#if c.playing && priv.v?.on === false}<small><Icon name="music" size={13} /> {c.playing}</small>{/if}
  </div>
{/if}

<style>
  .bar-device { display: grid; place-items: center; width: var(--device-size, 44px); height: 44px; border-radius: 14px; }
  .bar-device.off { opacity: .55; }
  .bar-device:hover { background: var(--surface); }
  .bar-device[aria-expanded=true] { background: var(--accent); color: var(--accent-text); opacity: 1; }
  [data-peek] { position: fixed; z-index: 65; top: var(--bar); width: 280px; max-height: calc(100vh - var(--bar) - 12px); overflow: auto;
    border-radius: 20px; padding: 16px; background: var(--surface); border: 1px solid var(--line); box-shadow: 0 12px 32px #0003; white-space: normal;
    display: grid; gap: 12px; overflow-wrap: anywhere; }
  .name { display: flex; align-items: center; gap: 12px; }
  small { display: block; color: var(--muted); }
</style>
