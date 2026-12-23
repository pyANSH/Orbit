<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Orbit power saver (PROTOCOL 18), on the Coding and power page: Orbit's own low-resource mode and the battery rule.
  // GET|PUT /api/saver. The system's own power saver is coding mode's step (CodingSettings). Linux has no coding mode:
  // there this is the Power saver section.
  import { onMount } from 'svelte';
  import Icon from './Icon.svelte';
  import { AUTO_LEVELS } from '../lib/saver';
  import { loadSaver, putSaver, saver } from '../lib/saver.svelte';
  import { toast } from '../lib/ui.svelte';

  onMount(() => { loadSaver(); });
  const v = $derived(saver.v);
  const since = (s?: string) => (s ? new Date(s).toLocaleTimeString([], { hour: 'numeric', minute: '2-digit' }) : '');

  async function set(body: { on?: boolean; autoBelow?: number }, msg: string) {
    try { await putSaver(body); toast(msg); } catch (e) { toast((e as Error).message, { error: true }); }
  }
</script>

{#if v}
  <h3 class="label">Orbithread itself</h3>
  <div class="group">
    <div class="row" id="s-saver"><Icon name="eco" /><span class="grow">Orbithread power saver
      <small>Orbithread uses as little as it can: voice, meetings and animations pause, and it looks around less often. It turns on with the system's battery saver, and turns that on too.</small>
      {#if v.on}<small class="on">On{v.since ? ` since ${since(v.since)}` : ''}{v.why === 'battery' ? ', for the low battery' : v.why === 'system' ? ", with the system's battery saver" : ''}.</small>{/if}
      {#if v.waiting.length}<small>{v.waiting.length} recorded {v.waiting.length === 1 ? 'meeting waits' : 'meetings wait'} for it to end, to be written up.</small>{/if}</span>
      <button type="button" class="switch" role="switch" aria-checked={v.on} aria-label="Orbithread power saver" disabled={saver.busy}
        onclick={() => set({ on: !v.on }, v.on ? 'Orbithread power saver off' : 'Orbithread power saver on')}></button></div>
    {#if v.hasBattery}
    <div class="row" id="s-saver-auto"><span class="grow">Turn on by itself on battery
      <small>{v.autoBelow ? `On at ${v.autoBelow}% or less on battery, off again on the charger.` : 'Off: only you turn it on.'}</small></span>
      <div class="seg" role="radiogroup" aria-label="Turn on by itself on battery at">
        {#each AUTO_LEVELS as n (n)}<button type="button" role="radio" aria-checked={v.autoBelow === n} disabled={saver.busy}
          onclick={() => set({ autoBelow: n }, n ? `On by itself at ${n}% on battery` : 'Only by hand')}>{n ? `${n}%` : 'Off'}</button>{/each}
      </div></div>
    {/if}
  </div>
{:else}
  <p class="hint lead">Loading…</p>
{/if}

<style>
  .label { padding: 14px 4px 2px; scroll-margin-top: 8px; }
  .on { color: var(--ok); }
</style>
