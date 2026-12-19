<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  import { adv } from '../lib/advanced.svelte'; // Advanced settings (About)
  // Settings → Orbit power saver (PROTOCOL 18): Orbit's own low-resource mode. The switch, the battery rule, what the
  // mode pauses (each on its own line, lib/saver.ts SAVER_LIST), the scans it slows with their intervals, and what
  // waits for it to end. GET|PUT /api/saver. The system's power plan is Coding mode's now (its own power saver step).
  import { onMount } from 'svelte';
  import Icon from './Icon.svelte';
  import { AUTO_LEVELS, SAVER_LIST, SCAN_LABEL, everyText } from '../lib/saver';
  import { loadSaver, putSaver, saver } from '../lib/saver.svelte';
  import { host } from '../lib/session.svelte';
  import { toast } from '../lib/ui.svelte';

  onMount(() => { loadSaver(); });
  const v = $derived(saver.v);
  const since = (s?: string) => (s ? new Date(s).toLocaleTimeString([], { hour: 'numeric', minute: '2-digit' }) : '');

  async function set(body: { on?: boolean; autoBelow?: number }, msg: string) {
    try { await putSaver(body); toast(msg); } catch (e) { toast((e as Error).message, { error: true }); }
  }
</script>

{#if v}
  <div class="group">
    <div class="row" id="s-saver"><Icon name="eco" /><span class="grow">Orbit power saver
      <small>Orbit itself uses as little as it can. Your apps and {host.here}’s own power settings stay as they are.</small>
      {#if v.on}<small class="on">On{v.since ? ` since ${since(v.since)}` : ''}{v.why === 'battery' ? ', for the low battery' : ''}.</small>{/if}</span>
      <button type="button" class="switch" role="switch" aria-checked={v.on} aria-label="Orbit power saver" disabled={saver.busy}
        onclick={() => set({ on: !v.on }, v.on ? 'Orbit power saver off' : 'Orbit power saver on')}></button></div>
    {#if v.hasBattery || adv.on}<!-- a PC without a battery: Advanced settings only -->
    <div class="row" id="s-saver-auto"><span class="grow">Turn on by itself on battery
      <small>{v.autoBelow ? `On at ${v.autoBelow}% or less on battery, off again on the charger.` : 'Off: only you turn it on.'}{v.hasBattery ? '' : ` ${host.here} has no battery.`}</small></span>
      <div class="seg" role="radiogroup" aria-label="Turn on by itself on battery at">
        {#each AUTO_LEVELS as n (n)}<button type="button" role="radio" aria-checked={v.autoBelow === n} disabled={saver.busy}
          onclick={() => set({ autoBelow: n }, n ? `On by itself at ${n}% on battery` : 'Only by hand')}>{n ? `${n}%` : 'Off'}</button>{/each}
      </div></div>
    {/if}
  </div>
  <h3 class="label">What it pauses</h3>
  <div class="group" id="s-saver-list">
    {#each SAVER_LIST as it (it.id)}
      <div class="row"><Icon name={it.icon} /><span class="grow">{it.title}<small>{it.detail}</small></span></div>
    {/each}
    {#each v.scans as sc (sc.id)}
      <div class="row sub"><span class="grow">{SCAN_LABEL[sc.id] || sc.id}<small>{everyText(sc.saver)} instead of {everyText(sc.every)}</small></span></div>
    {/each}
  </div>
  <h3 class="label">Waiting for it to end</h3>
  <div class="group" id="s-saver-waiting">
    {#if v.waiting.length}
      {#each v.waiting as w, i (i)}<div class="row"><Icon name="mic" /><span class="grow">{w.title}<small>Its transcript and notes are written when Orbit power saver is off.</small></span></div>{/each}
    {:else}
      <div class="row"><span class="grow">Nothing<small>Meetings recorded while it’s on are read and written up when it’s off.</small></span></div>
    {/if}
  </div>
  <p class="hint">The power plan, Low Power Mode and energy saver switch with Coding mode now (Settings → Coding mode).</p>
{:else}
  <p class="hint lead">Loading…</p>
{/if}

<style>
  .row.sub { padding-left: 42px; }
  .on { color: var(--ok); }
</style>
