<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  import Icon from './Icon.svelte';
  import Pause from './Pause.svelte';
  import Sheet from './Sheet.svelte';
  import { canMirror, gamingText, isPhone, isSelf, nameOf } from '../lib/devices';
  import { dndPaused, toggleDND } from '../lib/dnd.svelte';
  import { featureIds } from '../lib/features';
  import { featureOn } from '../lib/features.svelte';
  import { priv, togglePrivacy } from '../lib/privacy.svelte';
  import { saverHere, saverOf } from '../lib/saver';
  import { host, relock, session } from '../lib/session.svelte';
  import { codingHere, toggleCoding, toggleGaming, toggleSaver } from '../lib/shortcuts.svelte';
  import { byId, devices, extra, selfId } from '../lib/store.svelte';
  import { openGuide, openSheet } from '../lib/ui.svelte';

  const self = $derived(byId(selfId()));
  const phones = $derived(devices().filter(d => isPhone(d) && !isSelf(d, selfId()) && d.source === 'report'));
  const local = $derived(featureIds(host.os));
  const enabled = (id: string) => local.has(id) && featureOn(id);
  const quiet = $derived(extra.tick >= 0 && dndPaused());
</script>

{#snippet tool(icon: string, label: string, run: () => unknown, on?: boolean)}
  <button type="button" onclick={run} aria-pressed={on}><Icon name={icon} size={24} />{label}</button>
{/snippet}

<Sheet title="All tools" wide>
  <div>
    <div class="tools">
      {#if enabled('clip-history')}{@render tool('clipboard', 'Clipboard', () => openSheet('clips'))}{/if}
      {#each phones as phone (phone.id)}
        {@const suffix = phones.length > 1 ? ' on ' + nameOf(phone) : ''}
        {#if enabled('files')}{@render tool('image', 'Photos' + suffix, () => openSheet('photos', phone.id))}{/if}
        {#if enabled('phone-screen') && canMirror(phone)}{@render tool('grid', 'Phone apps' + suffix, () => openSheet('phoneapps', phone.id))}{/if}
      {/each}
      {#if enabled('sharemouse')}{@render tool('mouse', 'Shared mouse', () => openSheet('settings', 'share-arrange'))}{/if}
      {#if enabled('commands')}{@render tool('terminal', 'Commands', () => openSheet('settings', 'feature:commands'))}{/if}
      {@render tool('music', 'Now playing', () => openSheet('player'))}
      {@render tool('pin', 'Shortcuts', () => openSheet('shortcuts'))}
      {@render tool('plus', 'Add a device', () => openSheet('settings', 'pair'))}
    </div>
    <h3>Modes</h3>
    <div class="tools">
      {@render tool('moon', quiet ? 'End alert pause' : 'Pause alerts for an hour', toggleDND, quiet)}
      {#if priv.v}{@render tool('shield', 'Privacy mode', togglePrivacy, priv.v.on)}{/if}
      {#if gamingText(self) && featureOn('agents')}{@render tool('gamepad', self?.gaming && !self.gamingUntil ? 'Gaming mode settings' : 'Gaming mode', toggleGaming, !!self?.gaming)}{/if}
      {#if enabled('coding') && codingHere(self)}{@render tool('leaf', 'Coding mode', toggleCoding, !!self?.codingMode?.on)}{/if}
      {#if saverHere(self)}{@render tool('eco', 'Power saver', toggleSaver, saverOf(self))}{/if}
      {#if enabled('voice')}{@render tool('mic', 'Voice settings', () => openSheet('settings', 'feature:voice'))}{/if}
    </div>
    <h3>Orbithread</h3>
    <div class="tools">
      <Pause />
      {#if session.lockMode}{@render tool('lock', 'Lock Orbithread', relock)}
      {:else}{@render tool('lock', 'Set up app lock', () => openSheet('settings', 'lock'))}{/if}
      {@render tool('list_checks', 'Quick start', () => openGuide('start'))}
      {@render tool('sparkles', 'What’s new', () => openGuide('new'))}
      {@render tool('play', 'Tour', () => openGuide('tour'))}
      {@render tool('refresh', 'Run setup again', () => openSheet('onboarding'))}
    </div>
  </div>
</Sheet>

<style>
  .tools { display: grid; grid-template-columns: repeat(auto-fit, minmax(132px, 1fr)); gap: 8px; }
  .tools > :global(button) { display: flex; flex-direction: column; align-items: center; justify-content: center; gap: 12px;
    min-height: 96px; padding: 12px; border-radius: 16px; background: var(--surface); font-weight: 500; text-align: center; text-wrap: balance; overflow-wrap: anywhere; }
  .tools > :global(button:hover) { background: var(--raised); }
  .tools > button[aria-pressed=true] { background: var(--accent); color: var(--accent-text); }
  h3 { margin: 24px 0 12px; font-size: 16px; }
</style>
