<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Automations' built-in ones (Settings → Automations, under your own triggers): what Orbit already does by itself,
  // in the same rows and the same editor as a trigger (Triggers.svelte). Each is an existing setting: meeting
  // reminders (config island.meetings and meetingLead), the meeting wake-up (PUT /api/meeting-wake, PROTOCOL 39), a
  // phone that left home (config leftHomeNotice) and left-behind and battery alerts (the agent's "alerts" switch).
  import { onMount } from 'svelte';
  import { slide } from 'svelte/transition';
  import Icon from './Icon.svelte';
  import { api } from '../lib/api';
  import { away, watchAway } from '../lib/away.svelte';
  import { meetingOf, wakeModeOf, wakeModePatch, type WakeMode } from '../lib/calendar';
  import { featureOn, setFeature } from '../lib/features.svelte';
  import { NEEDS_TS } from '../lib/homefirst';
  import { host } from '../lib/session.svelte';
  import { applyConfig, live } from '../lib/store.svelte';
  import { islandOf } from '../lib/sync';
  import type { Config } from '../lib/types';
  import { reduced, toast } from '../lib/ui.svelte';

  type Wake = { off: boolean; nudge: number; call: number; last: number; awayAfter: number; priority: boolean; workCall: boolean; workWords: string[] };
  let cfg = $state<Config | null>(null), wake = $state<Wake | null>(null), busy = $state(false);
  onMount(() => {
    api<Config>('/api/config').then((c) => (cfg = c)).catch(() => { /* the store's */ });
    api<Wake>('/api/meeting-wake', { timeout: 8000 }).then((w) => (wake = w)).catch(() => { /* an older Orbit */ });
  });
  $effect(() => { watchAway(); });
  const meet = $derived(meetingOf(cfg || live.config));
  const leftOn = $derived((cfg as any)?.leftHomeNotice as boolean | undefined);
  const tsOff = $derived(away.on === false);
  const alertsOn = $derived(featureOn('alerts'));

  async function run(f: () => Promise<unknown>, msg: string): Promise<boolean> {
    busy = true;
    try { await f(); toast(msg); return true; } catch (e) { toast((e as Error).message, { error: true }); return false; } finally { busy = false; }
  }
  const put = (patch: Record<string, unknown>, msg: string) => run(async () => {
    const c = await api('/api/config', { method: 'PUT', body: patch });
    cfg = { ...cfg, ...patch, ...(c && typeof c === 'object' ? c : {}) } as Config;
    applyConfig(patch);
  }, msg);
  const putMeet = (meetings: boolean, meetingLead: number, msg: string) => put({ island: { ...islandOf(cfg || live.config), meetings, meetingLead } }, msg);
  const putWake = (w: Wake, msg: string) => run(async () => { wake = await api<Wake>('/api/meeting-wake', { method: 'PUT', body: w }); }, msg);

  // one editor open at a time, on a copy: nothing changes until Save
  let open = $state<'' | 'meet' | 'wake'>(''), lead = $state(5), w = $state<Wake | null>(null), words = $state('');
  function edit(k: 'meet' | 'wake') {
    if (open === k) { open = ''; return; }
    if (k === 'meet') lead = meet.lead;
    else { w = { ...wake!, off: false }; words = (wake!.workWords || []).join(', '); }
    open = k;
  }
  const mins = (n: number, max: number) => Math.max(0, Math.min(max, Math.round(Number(n) || 0)));
  async function saveMeet() { if (await putMeet(true, Math.max(1, mins(lead, 15)), 'Meeting reminder saved')) open = ''; }
  async function saveWake() {
    if (!w) return;
    const next = { ...w, nudge: mins(w.nudge, 120), call: mins(w.call, 120), last: mins(w.last, 120), awayAfter: Math.max(1, mins(w.awayAfter, 60)), workWords: words.split(',').map((x) => x.trim()).filter(Boolean) };
    if (await putWake(next, 'Meeting wake-up saved')) open = '';
  }
  const modeLine = (x: Wake) => (wakeModeOf(x) === 'nudge' || (x.off && x.call <= 0 && x.last <= 0) ? `${x.nudge} min before: ask if you’re ready. Never calls.`
    : [x.nudge > 0 ? `${x.nudge} min before: ask if you’re ready` : '', x.call > 0 ? `${x.call} min before: call your phones` : '', x.last > 0 ? `${x.last} min before: call again` : ''].filter(Boolean).join(' · '));
  const ms = (n: number) => (reduced() ? 0 : n);
</script>

{#snippet sw(on: boolean, label: string, flip: () => void, off = false)}
  <button type="button" class="switch" role="switch" aria-checked={on} aria-label={label} disabled={busy || off} onclick={flip}></button>
{/snippet}
{#snippet pen(k: 'meet' | 'wake', label: string)}
  <button type="button" class="ib sm press" aria-expanded={open === k} aria-label={`Edit ${label}`} onclick={() => edit(k)}><Icon name="edit" size={15} /></button>
{/snippet}
{#snippet foot()}
  <div class="row foot"><span class="grow"></span>
    <button type="button" class="btn sm press" onclick={() => (open = '')}>Cancel</button>
    <button class="btn sm primary press" disabled={busy}>Save</button></div>
{/snippet}

<h3 class="label">Built in</h3>
<ul class="group lst">
  <li class="row" id="s-i-meet"><Icon name="calendar" /><span class="grow">Meeting reminder<small>{meet.lead} min before a meeting: a card with a Join button</small></span>
    {@render pen('meet', 'the meeting reminder')}{@render sw(meet.meetings, 'Meeting reminder', () => putMeet(!meet.meetings, meet.lead, meet.meetings ? 'Meeting reminder off' : 'Meeting reminder on'))}</li>
  {#if open === 'meet'}
    <li><form class="tged" onsubmit={(e) => { e.preventDefault(); saveMeet(); }} transition:slide={{ duration: ms(200) }}>
      <div class="row"><span class="lbl">When</span><label class="inl">a meeting starts in <input class="input num" type="number" min="1" max="15" bind:value={lead} aria-label="Minutes before" /> min</label></div>
      <div class="row"><span class="lbl">Then</span><span>show a card with a Join button on {host.here}</span></div>
      <p class="hint sub">Uses your phone’s calendar. In Orbithread on your phone, turn on “Show my calendar on my PCs”.</p>
      {@render foot()}
    </form></li>
  {/if}

  {#if wake}
    <li class="row" id="s-i-wake"><Icon name="call" /><span class="grow">Meeting wake-up<small>{modeLine(wake)}</small></span>
      {@render pen('wake', 'the meeting wake-up')}{@render sw(!wake.off, 'Meeting wake-up', () => wake && putWake({ ...wake, off: !wake.off }, wake.off ? 'Meeting wake-up on' : 'Meeting wake-up off'))}</li>
    {#if open === 'wake' && w}
      {@const calls = wakeModeOf(w) === 'call'}
      <li><form class="tged" onsubmit={(e) => { e.preventDefault(); saveWake(); }} transition:slide={{ duration: ms(200) }}>
        <div class="row"><span class="lbl">When</span><span>a meeting is near</span>
          <select class="input" aria-label="What the wake-up does" value={wakeModeOf(w)} onchange={(e) => { if (w) w = { ...w, ...wakeModePatch(e.currentTarget.value as WakeMode, w) }; }}>
            <option value="nudge">Only ask if I’m ready</option><option value="call">Ask, then call my phones</option></select></div>
        <span class="lbl">Then</span>
        <div class="row"><label class="inl"><input class="input num" type="number" min="0" max="120" bind:value={w.nudge} aria-label="Minutes before: ask if I’m ready" /> min before, ask if I’m ready</label></div>
        {#if calls}
          <div class="row"><label class="inl"><input class="input num" type="number" min="0" max="120" bind:value={w.call} aria-label="Minutes before: call my phones" /> min before, call my phones unless I’m ready</label></div>
          <div class="row"><label class="inl"><input class="input num" type="number" min="0" max="120" bind:value={w.last} aria-label="Minutes before: call again" /> min before, call again if {host.here} is still idle</label></div>
        {/if}
        <p class="hint sub">0 skips a step.</p>
        <div class="row"><label class="inl">{host.Here} is idle after <input class="input num" type="number" min="1" max="60" bind:value={w.awayAfter} aria-label="Idle minutes" /> min without keyboard or mouse</label></div>
        {#if calls}
          <div class="row"><span class="grow">Ring through Do Not Disturb</span>{@render sw(w.priority, 'Ring through Do Not Disturb', () => { if (w) w.priority = !w.priority; })}</div>
          <div class="row"><span class="grow">Call right away for work meetings<small>Teams, Zoom, Webex and Meet links, or a word below.</small></span>{@render sw(w.workCall, 'Call right away for work meetings', () => { if (w) w.workCall = !w.workCall; })}</div>
          {#if w.workCall}<div class="row"><input class="input" bind:value={words} placeholder="standup, client, review" aria-label="Work words, separated by commas" /></div>{/if}
        {/if}
        {@render foot()}
      </form></li>
    {/if}
  {/if}

  {#if leftOn !== undefined}
    <li class="row" id="s-c-left"><Icon name="home" /><span class="grow">Phone left home<small>{tsOff ? NEEDS_TS : `A phone leaves your home Wi-Fi: a notification on ${host.here}`}</small></span>
      {@render sw(!tsOff && leftOn, 'Phone left home', () => put({ leftHomeNotice: !leftOn }, leftOn ? 'Phone left home: off' : 'Phone left home: on'), tsOff)}</li>
  {/if}
  <li class="row" id="s-b-left"><Icon name="battery" /><span class="grow">Left behind and low battery<small>Earbuds or a watch stay behind, or a battery runs low: an alert</small></span>
    {@render sw(alertsOn, 'Left behind and low battery', () => setFeature('alerts', !alertsOn, 'Left behind and low battery'))}</li>
</ul>

<style>
  .label { padding: 14px 4px 2px; scroll-margin-top: 8px; }
  .lst { list-style: none; padding: 0; }
  .lst :global(.icon) { color: var(--muted); }
</style>
