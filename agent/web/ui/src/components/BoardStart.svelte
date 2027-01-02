<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  import { onMount } from 'svelte';
  import { fade } from 'svelte/transition';
  import Icon from './Icon.svelte';
  import Transfers from './Transfers.svelte'; // PROTOCOL 43
  import SetupBar from './homepage/SetupBar.svelte';
  import { away, answerHome, watchAway } from '../lib/away.svelte'; // 5.1 home first
  import { ASK_WHY, askLine } from '../lib/homefirst';
  import { barShows, setupExpanded, barSteps, countHere, countLine } from '../lib/setupbar';
  import { bar, loadBar } from '../lib/setupbar.svelte';
  import { host } from '../lib/session.svelte';
  import MorningCard from './MorningCard.svelte';
  import { featureOn, offNow } from '../lib/features.svelte';
  import { priv } from '../lib/privacy.svelte';
  import CallCard from './CallCard.svelte';
  import AskBar from './board/AskBar.svelte';
  import LiveCallCard from './LiveCallCard.svelte';
  import { allowLan, conn, devices, extra, live, mods, selfId } from '../lib/store.svelte';
  import { guide, openSheet, reduced } from '../lib/ui.svelte';
  let { active }: { active: boolean } = $props();
  let expanded = $state<boolean>();
  const calls = $derived(featureOn('calls') && mods().calls ? [...live.calls.filter(c=>c.state!=='ringing'),
    ...(extra.endedCall && !live.calls.some(c=>c.phoneId===extra.endedCall!.phoneId) ? [extra.endedCall] : [])] : []);
  let lanBusy = $state(false), askBusy = $state(false);
  // "Set up Orbit": every shown feature here in the groups' order, and this computer's count
  const steps = $derived(barSteps(host.os));
  onMount(() => { watchAway(); loadBar(() => steps); });
  const barOn = $derived(bar.open || barShows(guide.onboarded, bar.state, bar.loaded));
  const showing = $derived(setupExpanded(bar.state.seen,expanded));
  const count = $derived(countHere(host.os, offNow()));
  const peers = $derived(devices().filter(d => d.id !== selfId() && !d.parentId && d.source !== 'tailscale' && !d.hidden));
  const ms = (n: number) => (reduced() ? 0 : n);
</script>

<div class="start">
  <LiveCallCard mask={priv.v?.on !== false} />
  <AskBar {active}/>
  {#each calls as call (call.phoneId)}
    <CallCard {call} privateMode={priv.v?.on !== false} />
  {/each}
  {#if !conn.loaded && !conn.error}
    <p role="status" class="ask">Connecting to Orbithread…</p>
  {:else if conn.loaded && !peers.length}
    <div class="ask"><span class="grow">Pair a phone or another computer to see it here.</span>
      <button type="button" class="btn sm primary" onclick={()=>openSheet('settings','pair')}>Pair a device</button>
    </div>
  {:else if !conn.error && peers.length && !peers.some(d => d.online)}
    <p class="ask" role="status">Your other devices are offline. They’ll reconnect when they come online.</p>
  {/if}
  {#if live.config.lanPrompt}
    <section class="lan" transition:fade={{ duration: ms(200) }} aria-labelledby="lan-h">
      <span class="li"><Icon name="wifi" size={18} /></span>
      <div><h2 id="lan-h">Allow Orbithread on your home network?</h2>
        <p>Your phone reaches {host.here} over your home Wi-Fi (encrypted, paired devices only).{#if host.lanAsk}{' '}{host.lanAsk[0].toUpperCase() + host.lanAsk.slice(1)}.{/if}</p></div>
      <button type="button" class="btn sm primary press" disabled={lanBusy} onclick={async () => { lanBusy = true; await allowLan(); lanBusy = false; }}>Allow</button>
    </section>
  {/if}
  {#if barOn}
    {#if showing}<SetupBar {steps} />{:else}
    <button type="button" class="chip" aria-expanded="false" onclick={() => expanded = true}>
      <Icon name="toggle" size={15}/>Set up Orbithread · {countLine(count)}<Icon name="chevron_right" size={14}/>
    </button>
    {/if}
  {/if}
  <!-- each card goes with its feature (Settings → Features, lib/features.ts FEATURE_UI) -->
  {#if featureOn('files')}<Transfers {active} />{/if}<!-- file transfers, PROTOCOL 43 -->

  {#if away.ask && !live.config.lanPrompt}
    <!-- "Is this your home network?" once per network, until answered (5.1); Settings → Connections asks too -->
    <div class="ask" id="home-ask" transition:fade={{ duration: ms(200) }}>
      <Icon name="wifi" size={16} /><span class="grow">{askLine(away.ask)}<small>{ASK_WHY}</small></span>
      <button type="button" class="btn sm primary press" disabled={askBusy} onclick={async () => { askBusy = true; await answerHome(away.ask!.tag, true); askBusy = false; }}>Yes</button>
      <button type="button" class="btn sm press" disabled={askBusy} onclick={async () => { askBusy = true; await answerHome(away.ask!.tag, false); askBusy = false; }}>Not here</button>
    </div>
  {/if}
  {#if featureOn('agents') && priv.v?.on === false}<MorningCard compact />{/if}
</div>

<style>
  .start { display: flex; flex-wrap: wrap; align-items: center; gap: 6px 12px; }
  .start > :global(:not(.chip)) { flex-basis: 100%; }
  .start:not(:empty) { margin: 0 var(--board-pad) 8px; }
  @media (min-width: 980px) { .start :global(.mc ul) { grid-template-columns: repeat(4,minmax(0,1fr)); } }
  .ask { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; padding: 10px 14px; margin-bottom: 10px; border-radius: var(--r-card); background: var(--surface); }
  .ask > :global(.icon) { color: var(--live); flex: none; }
  .ask .grow { flex: 1; min-width: 12em; display: grid; gap: 1px; }
  .ask small { color: var(--muted); font-size: var(--fs-meta); }
  .lan { display: flex; flex-wrap: wrap; align-items: center; gap: 10px 12px; padding: 12px 14px; border-radius: var(--r-card); background: var(--surface); border: 1px solid color-mix(in srgb, var(--live) 30%, var(--line)); }
  .lan > div { flex: 1 1 200px; }
  .lan h2 { font-size: 14px; font-weight: 600; }
  .lan p { font-size: var(--fs-meta); color: var(--muted); margin-top: 2px; }
  .li { display: grid; place-items: center; width: 34px; height: 34px; border-radius: 11px; background: var(--raised); color: var(--live); }
  .chip { display: inline-flex; align-items: center; gap: 6px; max-width: 100%; padding: 4px 8px 4px 10px; border-radius: 999px; border: 1px solid var(--line); color: var(--muted); font-size: var(--fs-meta); font-variant-numeric: tabular-nums; }
  .chip:hover { background: var(--surface); color: var(--text); }
</style>
