<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // A phone's quick actions on Home: the button beside "Phone screen" on its card, whatever the style.
  import Icon from '../Icon.svelte';
  import Menu, { type Item } from '../Menu.svelte';
  import { featureOn } from '../../lib/features.svelte';
  import type { DeviceCell } from '../../lib/devicecell.svelte';
  import { mods, run, sendClip, sendFiles } from '../../lib/store.svelte';
  import { openSheet } from '../../lib/ui.svelte';

  let { c, size = 15 }: { c: DeviceCell; size?: number } = $props();
  let btn = $state<HTMLElement>(), files = $state<HTMLInputElement>(), open = $state(false);
  const items = $derived<Item[]>([
    ...(c.canRing && !c.ringing ? [{ label: 'Ring', icon: 'bell', run: () => { run(c.d, 'ring'); } }] : []),
    ...(c.sendable ? [{ label: 'Send files', icon: 'upload', run: () => files?.click() }, { label: 'Send the clipboard', icon: 'clipboard', run: () => { sendClip(c.d); } }] : []),
    ...(c.d.os === 'ios' || !c.off ? [{ label: 'Photos', icon: 'image', run: () => openSheet('photos', c.d.id) }] : []),
    ...(c.d.os !== 'ios' && !c.off && featureOn('phone-screen') && mods().screen !== false ? [{ label: 'Phone apps', icon: 'grip', run: () => openSheet('phoneapps', c.d.id) }] : []),
  ]);
</script>

{#if items.length && !c.notHome}
  <button type="button" class="ib sm press" bind:this={btn} onclick={() => (open = !open)} aria-haspopup="menu" aria-expanded={open} aria-label={`Quick actions for ${c.name}`} title="Quick actions"><Icon name="ellipsis" {size} /></button>
  <input type="file" multiple hidden bind:this={files} onchange={(e) => { sendFiles(c.d, e.currentTarget.files); e.currentTarget.value = ''; }} />
  {#if open && btn}<Menu anchor={btn} {items} onclose={() => (open = false)} />{/if}
{/if}
