<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // What's switched on now, under the date, read at a glance and not tapped: Do Not Disturb, Orbit power saver, Coding
  // mode, Gaming mode, Privacy mode, Keep awake, and the next routine about to run here with its countdown (PROTOCOL 26.6).
  // Nothing on: nothing here.
  import { onMount } from 'svelte';
  import Icon from '../Icon.svelte';
  import { dndPaused } from '../../lib/dnd.svelte';
  import { priv } from '../../lib/privacy.svelte';
  import { comingUp } from '../../lib/rules';
  import { byId, now, selfId } from '../../lib/store.svelte';
  import { saverOf } from '../../lib/saver';
  import { every } from '../../lib/saver.svelte'; // Orbit power saver: the countdown moves less often

  let tick = $state(now());
  onMount(() => every(() => (tick = now()), 1000));
  const self = $derived(byId(selfId()));
  const next = $derived(comingUp(self?.upcoming, tick)[0]);
  const pills = $derived([
    dndPaused() && { icon: 'moon', text: 'Do Not Disturb' },
    saverOf(self) && { icon: 'eco', text: 'Orbithread power saver' },
    self?.codingMode?.on && { icon: 'leaf', text: 'Coding mode' },
    self?.gaming && { icon: 'gamepad', text: 'Gaming mode' },
    priv.v?.on && { icon: 'hide', text: 'Privacy mode' },
    self?.keepAwake && { icon: 'coffee', text: 'Keep awake' },
    next && { icon: 'timer', text: `${next.name || next.what} in ${next.left}` },
  ].filter((p): p is { icon: string; text: string } => !!p));
</script>

{#if pills.length}
  <ul class="pills" aria-label="On now">
    {#each pills as p (p.icon)}<li><Icon name={p.icon} /><span>{p.text}</span></li>{/each}
  </ul>
{/if}

<style>
  .pills { list-style: none; display: flex; flex-wrap: wrap; gap: 0.45em; margin: 0; padding: 0; min-width: 0; flex: none; }
  li { display: flex; align-items: center; gap: 0.4em; min-width: 0; max-width: 100%; height: 2em; padding: 0 0.8em 0 0.65em; border-radius: 1em; background: var(--wash); }
  li :global(svg.icon) { width: 1em; height: 1em; color: var(--muted); }
  span { font-size: 0.86em; font-weight: 500; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; font-variant-numeric: tabular-nums; }
</style>
