<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Home, the Orbit window's first page: the header, then one page of sections the user arranges (Customise Home,
  // lib/homelook.ts): Right now (the glance: one sentence chosen from the state, lib/glance.ts), At a glance, Needs
  // you, Shortcuts, Devices (this computer, phones, computers, accessories inside their host) and Routines. A look
  // decides how they are drawn and whether some stand in a second column once the page is wide enough.
  // After first-run setup, "Set up Orbit" (homepage/SetupBar.svelte) walks the features at the top until it is done or
  // put away; "10 of 14 features on" for this computer brings it back (lib/setupbar.ts).
  import { onMount } from 'svelte';
  import { fade } from 'svelte/transition';
  import Header from './Header.svelte';
  import Icon from './Icon.svelte';
  import RoutinesCard from './RoutinesCard.svelte'; // PROTOCOL 26
  import Shortcuts from './Shortcuts.svelte';
  import Transfers from './Transfers.svelte'; // PROTOCOL 43
  import DeviceCards from './homepage/DeviceCards.svelte';
  import DeviceGroups from './homepage/DeviceGroups.svelte';
  import DeviceLine from './homepage/DeviceLine.svelte';
  import DeviceRings from './homepage/DeviceRings.svelte';
  import DeviceTable from './homepage/DeviceTable.svelte';
  import Glance from './homepage/Glance.svelte';
  import Needs from './homepage/Needs.svelte';
  import OtherDevices from './homepage/OtherDevices.svelte';
  import SetupBar from './homepage/SetupBar.svelte';
  import Stats from './homepage/Stats.svelte';
  import { agents, waiting } from '../lib/agentmsg.svelte';
  import { away, answerHome, watchAway } from '../lib/away.svelte'; // 5.1 home first
  import { featureOn, offNow } from '../lib/features.svelte';
  import { glance, stats } from '../lib/glance';
  import { deviceGroups } from '../lib/homedevices';
  import { ASK_WHY, askLine } from '../lib/homefirst';
  import { arrange, styleOf, type BlockId } from '../lib/homelook';
  import { home } from '../lib/homelook.svelte';
  import { routineLog, watchRoutines } from '../lib/routinelog.svelte';
  import { recentRuns, showCard } from '../lib/routines';
  import { barShows, barSteps, countHere, countLine, firstOpen, someOff } from '../lib/setupbar';
  import { bar, loadBar, openBar } from '../lib/setupbar.svelte';
  import { host } from '../lib/session.svelte';
  import { allowLan, conn, devices, extra, live, mods, now, selfId } from '../lib/store.svelte';
  import { guide, openCustomise, openSheet, reduced } from '../lib/ui.svelte';

  let lanBusy = $state(false), askBusy = $state(false), pw = $state(0);
  // "Set up Orbit": every shown feature here in the groups' order, and this computer's count
  const steps = $derived(barSteps(host.os));
  onMount(() => { watchAway(); loadBar(() => steps); });
  const barOn = $derived(bar.open || barShows(guide.onboarded, bar.state, bar.loaded));
  const count = $derived(countHere(host.os, offNow()));
  // the chip: back to the first feature not decided yet; with every one decided, Settings → Features
  const chip = () => (firstOpen(steps, bar.state.seen) < steps.length ? openBar(steps) : openSheet('settings', 'features'));
  const ms = (n: number) => (reduced() ? 0 : n);
  const auto = $derived(featureOn('automation'));
  $effect(() => { if (auto) return watchRoutines(); }); // the glance says what just ran even while the Routines section is off

  const calls = $derived(mods().calls ? [...live.calls, ...(extra.endedCall && !live.calls.some((c) => c.phoneId === extra.endedCall!.phoneId) ? [extra.endedCall] : [])] : []);
  const t = $derived(extra.tick >= 0 ? now() : 0);
  const groups = $derived(deviceGroups(devices(), selfId()));
  const recent = $derived(auto ? recentRuns(routineLog.runs, routineLog.rules, t) : []);
  const input = $derived({
    now: t, loaded: conn.loaded, selfId: selfId(), devices: devices(), calls,
    questions: agents.list.filter((m) => waiting(m, t)).map((m) => ({ id: m.id, agent: m.agent, title: m.title, expires: m.expires })),
    runs: recent.map((r) => ({ name: r.name, what: r.what, time: r.key.split('|')[0], failed: r.failed, rule: r.rule })),
    upcoming: auto ? groups.self?.d.upcoming : undefined,
  });
  const g = $derived(glance(input));
  const st = $derived(stats(input, g.count));

  const layout = $derived(home.layout);
  const look = $derived(layout.look);
  const flat = $derived(look.surface === 'flat');
  // nothing to sum up before a second device is paired: the four numbers would be dashes
  const has = $derived({ needs: g.needs.length > 0, routines: showCard(auto, routineLog.rules, recent.length), summary: !conn.loaded || groups.count > 0 });
  const page = $derived(arrange(layout, pw, has));
  const withStats = $derived(page.top.includes('summary'));
  const needsShown = $derived([...page.main, ...page.side].includes('needs'));
  const hour = $derived(new Date(t || Date.now()).getHours());
  const devStyle = $derived(styleOf(layout, 'devices'));
</script>

{#snippet block(id: BlockId)}
  {#if id === 'header'}
    <Glance {g} style={styleOf(layout, 'header')} {calls} {hour} {needsShown} />
  {:else if id === 'summary'}
    <Stats s={st} style={styleOf(layout, 'summary')} />
  {:else if id === 'needs'}
    <Needs items={g.needs} {flat} />
  {:else if id === 'shortcuts'}
    <Shortcuts style={styleOf(layout, 'shortcuts')} />
  {:else if id === 'routines'}
    {#if auto}<RoutinesCard {flat} />{/if}<!-- smart triggers that just ran, PROTOCOL 26 -->
  {:else if id === 'devices'}
    <section class="devs ds-{devStyle}" aria-labelledby="dev-h">
      <h2 class="label dh" id="dev-h">Devices</h2>
      {#if away.ask && !live.config.lanPrompt}
        <!-- "Is this your home network?" once per network, until answered (5.1); Settings → Connections asks too -->
        <div class="ask" id="home-ask" transition:fade={{ duration: ms(200) }}>
          <Icon name="wifi" size={16} /><span class="grow">{askLine(away.ask)}<small>{ASK_WHY}</small></span>
          <button type="button" class="btn sm primary press" disabled={askBusy} onclick={async () => { askBusy = true; await answerHome(away.ask!.tag, true); askBusy = false; }}>Yes</button>
          <button type="button" class="btn sm press" disabled={askBusy} onclick={async () => { askBusy = true; await answerHome(away.ask!.tag, false); askBusy = false; }}>Not here</button>
        </div>
      {/if}
      {#if !conn.loaded}
        <div class="sk-grid" aria-busy="true" aria-label="Loading devices">
          {#each [0, 1, 2, 3] as i (i)}<div class="sk"></div>{/each}
        </div>
      {:else}
        {#if devStyle === 'cards'}<DeviceCards />
        {:else if devStyle === 'table'}<DeviceTable g={groups} />
        {:else if devStyle === 'rings'}<DeviceRings g={groups} />
        {:else if devStyle === 'line'}<DeviceLine g={groups} />
        {:else}<DeviceGroups g={groups} />{/if}
        <OtherDevices list={groups.other} />
      {/if}
    </section>
  {/if}
{/snippet}

<Header />

<div class="page look-{look.id}" class:flat class:two={page.side.length > 0} class:stage={page.stage} bind:clientWidth={pw}>
  {#if live.config.lanPrompt}
    <section class="lan" transition:fade={{ duration: ms(200) }} aria-labelledby="lan-h">
      <span class="li"><Icon name="wifi" size={18} /></span>
      <div><h2 id="lan-h">Allow Orbit on your home network?</h2>
        <p>Your phone reaches {host.here} over your home Wi-Fi (encrypted, paired devices only).{#if host.lanAsk}{' '}{host.lanAsk[0].toUpperCase() + host.lanAsk.slice(1)}.{/if}</p></div>
      <button type="button" class="btn sm primary press" disabled={lanBusy} onclick={async () => { lanBusy = true; await allowLan(); lanBusy = false; }}>Allow</button>
    </section>
  {/if}
  {#if barOn}
    <SetupBar {steps} />
  {:else if guide.onboarded && bar.loaded && someOff(count)}<!-- not before the bar's state is read: no chip in its place for a moment; none with every feature on -->
    <p class="fc"><button type="button" class="chip press" onclick={chip} title={firstOpen(steps, bar.state.seen) < steps.length ? 'Set up Orbit' : 'Settings → Features'}><Icon name="toggle" size={14} /><span>{countLine(count)}</span><Icon name="chevron_right" size={14} /></button></p>
  {/if}
  <!-- each card goes with its feature (Settings → Features, lib/features.ts FEATURE_UI) -->
  {#if featureOn('files')}<Transfers />{/if}<!-- file transfers, PROTOCOL 43 -->

  {#if page.top.length}
    <div class="top">
      {#if withStats}
        <Glance {g} style={styleOf(layout, 'header')} {calls} {hour} {needsShown}>
          {#snippet stats()}<Stats s={st} style="tiles" inPanel />{/snippet}
        </Glance>
      {:else}
        {@render block('header')}
      {/if}
    </div>
  {/if}
  <div class="cols">
    <div class="col main">
      {#each page.main as id (id)}<div class="blk b-{id}">{@render block(id)}</div>{/each}
    </div>
    {#if page.side.length}
      <div class="col rail">
        {#each page.side as id (id)}<div class="blk b-{id}">{@render block(id)}</div>{/each}
      </div>
    {/if}
  </div>
  <p class="foot"><button type="button" class="cust press" onclick={openCustomise}><Icon name="dashboard" size={14} />Customise Home</button></p>
</div>

<style>
  .page { display: grid; gap: var(--hp-gap, 18px); min-width: 0; padding-top: 2px; }
  /* Console: no filled panels, the page's own colour and hairlines */
  .page.flat { --hp-panel: transparent; --hp-tile: transparent; --hp-edge: var(--line); --hp-r: 12px; --hp-r-top: 12px; --hp-gap: 16px; }
  .top { min-width: 0; }
  .cols { display: grid; gap: var(--hp-gap, 18px) 20px; min-width: 0; align-items: start; }
  .col { display: grid; gap: var(--hp-gap, 18px); min-width: 0; align-content: start; }
  .blk { min-width: 0; }
  .blk:empty { display: none; }
  /* a rail beside the page (Overview: what needs you, what ran) */
  .two .cols { grid-template-columns: minmax(0, 1fr) minmax(260px, 30%); }
  /* a stage: the second column is the big one (Rings: the map) */
  .two.stage .cols { grid-template-columns: minmax(300px, 5fr) minmax(0, 7fr); }
  .two.stage .rail { position: sticky; top: 12px; }

  .ask { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; padding: 10px 14px; margin-bottom: 10px; border-radius: var(--r-card); background: var(--surface); }
  .ask > :global(.icon) { color: var(--live); flex: none; }
  .ask .grow { flex: 1; min-width: 12em; display: grid; gap: 1px; }
  .ask small { color: var(--muted); font-size: var(--fs-meta); }
  .lan { display: flex; flex-wrap: wrap; align-items: center; gap: 10px 12px; padding: 12px 14px; border-radius: var(--r-card); background: var(--surface); border: 1px solid color-mix(in srgb, var(--live) 30%, var(--line)); }
  .lan > div { flex: 1 1 200px; }
  .lan h2 { font-size: 14px; font-weight: 600; }
  .lan p { font-size: var(--fs-meta); color: var(--muted); margin-top: 2px; }
  .li { display: grid; place-items: center; width: 34px; height: 34px; border-radius: 11px; background: var(--raised); color: var(--live); }
  .fc { display: flex; min-width: 0; }
  .chip { display: inline-flex; align-items: center; gap: 6px; max-width: 100%; padding: 4px 8px 4px 10px; border-radius: 999px; border: 1px solid var(--line); color: var(--muted); font-size: var(--fs-meta); font-variant-numeric: tabular-nums; }
  .chip span { overflow: hidden; white-space: nowrap; text-overflow: ellipsis; }
  .chip:hover { background: var(--surface); color: var(--text); }
  .devs { min-width: 0; scroll-margin-top: 16px; }
  .dh { font-size: var(--fs-meta); margin-bottom: 8px; scroll-margin-top: 16px; }
  /* the grouped styles name their own groups: "Devices" stays for screen readers and the keyboard's landmark */
  .ds-groups .dh, .ds-rings .dh { position: absolute; width: 1px; height: 1px; overflow: hidden; clip-path: inset(50%); white-space: nowrap; }
  .sk-grid { display: grid; gap: 10px; grid-template-columns: repeat(auto-fill, minmax(150px, 1fr)); }
  .sk { height: 172px; border-radius: var(--r-tile); background: var(--surface); animation: sk 1.2s ease-in-out infinite alternate; }
  @keyframes sk { to { opacity: .5; } }
  .foot { display: flex; justify-content: center; margin-top: 6px; }
  .cust { display: inline-flex; align-items: center; gap: 7px; padding: 6px 12px; border-radius: 10px; color: var(--faint); font-size: 13px; }
  .cust:hover { background: var(--surface); color: var(--text); }
</style>
