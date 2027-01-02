<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Settings → AI agents (docs/NOTES.md 6, PRESENCE.md, PROTOCOL.md 40 and 46), in the order a person meets it: connect
  // an agent, how agents reach you, when they stay quiet, calls, where answers stay, and what's left of Claude's and
  // Codex's plans (lib/limits.ts) with what Orbit itself used. How far a message may go by urgency, alerts over
  // everything and telling agents you stepped away are in the Settings file. The n-* ids are deep links and search
  // anchors (lib/settings.ts).
  import { onMount } from 'svelte';
  import Icon from './Icon.svelte';
  import RemoteAgents from './RemoteAgents.svelte'; // agents on other machines, PROTOCOL 46
  import { api, post } from '../lib/api';
  import { PACES, agentLink, agentSettings, answerAgentLink, calibratePresence, loadAgentLink, paceLine, presence, putAgentSettings, revokeAgentLink, type AgentSettings, type AgentSettingsPatch, type DeskPrint, type Pace, type Presence } from '../lib/agentmsg.svelte';
  import { isMuted, muteList, toggleMute } from '../lib/quiet';
  import { featureOn } from '../lib/features.svelte';
  import { loadUsage, nothingCounted, usageCells, type UsagePeriod } from '../lib/usage';
  import { host } from '../lib/session.svelte';
  import { hereOf } from '../lib/settings';
  import { applyConfig, live } from '../lib/store.svelte';
  import { islandOf } from '../lib/sync';
  import type { Island } from '../lib/types';
  import { openSheet, toast } from '../lib/ui.svelte';
  import { getLimits, limitTone, resetText, statusCommand, type AgentLimits } from '../lib/limits';

  // how long Claude's answers stay on the island
  const isl = $derived(islandOf(live.config));
  const ANSWER_STAYS: [Island['answerStay'], string][] = [['read', 'As long as they take to read'], ['closed', 'Until I close them']];
  async function setStay(k: Island['answerStay'], l: string) {
    const before = isl;
    applyConfig({ island: { ...before, answerStay: k } });
    try { await api('/api/config', { method: 'PUT', body: { island: { ...before, answerStay: k } } }); toast(`Answers stay: ${l.toLowerCase()}`); }
    catch (e) { applyConfig({ island: before }); toast((e as Error).message, { error: true }); }
  }
  // which of the agents' hook events notify (agents.finishedOnly)
  const NOTIFY_ON: [boolean, string][] = [[false, 'Everything'], [true, 'Only when finished']];
  // what agents may do (docs/NOTES.md 6): shown at once, put back if the save fails
  let ag = $state<AgentSettings | null>(null), agBusy = $state(false);
  onMount(() => { agentSettings().then((a) => (ag = a)).catch(() => { /* an older Orbit: no calls */ }); });
  async function setAgent(patch: AgentSettingsPatch, msg: string) {
    if (!ag || agBusy) return;
    const before = ag;
    const { gaming, ...rest } = patch;
    ag = { ...ag, ...rest, gaming: gaming ? { ...ag.gaming, ...(gaming.auto !== undefined ? { auto: gaming.auto } : {}), ...(gaming.on !== undefined ? { on: gaming.on } : {}) } : ag.gaming }; agBusy = true;
    try { ag = await putAgentSettings(patch); toast(msg); } catch (e) { ag = before; toast((e as Error).message, { error: true }); }
    finally { agBusy = false; }
  }
  // muted agents: the ones that wrote, and muted ones that never did (so they can be unmuted)
  const muteNames = $derived(ag ? muteList(ag.known, ag.muted) : []);
  function mute(name: string) {
    if (!ag) return;
    const on = isMuted(ag.muted, name);
    setAgent({ muted: toggleMute(ag.muted, name) }, on ? `${name} can reach you again` : `${name} muted`);
  }
  // Orbit's MCP server (docs/PROTOCOL.md 40): allowed once, revocable; a request waiting for Allow shows here too
  let linkBusy = $state(false);
  onMount(loadAgentLink);
  async function linkDo(f: () => Promise<void>, msg: string) {
    if (linkBusy) return;
    linkBusy = true;
    try { await f(); toast(msg); } catch (e) { toast((e as Error).message, { error: true }); } finally { linkBusy = false; }
  }
  // At my PC? (docs/PRESENCE.md): agents put things on this screen while you're here and call your phone when you're away.
  let pres = $state<Presence | null>(null), desk = $state<DeskPrint | null>(null), calBusy = $state(false);
  const loadPresence = () => presence().then((r) => { pres = r.presence; desk = Object.values(r.desk)[0] || null; }).catch(() => { /* an older Orbit */ });
  onMount(loadPresence);
  async function calibrate() {
    calBusy = true;
    try {
      const r = await calibratePresence();
      const d = Object.values(r.saved)[0];
      toast(d ? `Benchmark saved: ${Math.round(d.dbm)} dBm ±${Math.round(d.band)}` : 'Benchmark saved');
      await loadPresence();
    } catch (e) { toast((e as Error).message, { error: true }); }
    finally { calBusy = false; }
  }
  const hm = (iso: string) => new Date(iso).toLocaleTimeString([], { hour: 'numeric', minute: '2-digit' });
  // phone notifications for agents (docs/PROTOCOL.md 40): only while Phone notifications is on
  const notifsOn = $derived(featureOn('notifications'));
  // the agents' own hooks (docs/NOTES.md 5.1): the ones found here, connected only on Connect
  type Hooked = { id: string; name: string; connected: boolean };
  let hooks = $state<Hooked[]>([]), hookBusy = $state('');
  const loadHooks = () => api<{ agents: Hooked[] }>('/api/setup/agents').then((r) => (hooks = r.agents || [])).catch(() => {});
  onMount(loadHooks);
  async function connectHook(a: Hooked) {
    hookBusy = a.id;
    try {
      const r = (await post<{ results: { ok: boolean; message: string }[] }>('/api/setup/agents', { agents: [a.id] })).results[0];
      toast(r?.ok ? `${a.name} connected` : r?.message || 'Not connected', r?.ok ? {} : { error: true });
      await loadHooks();
    } catch (e) { toast((e as Error).message, { error: true }); } finally { hookBusy = ''; }
  }
  // the daily digest (docs/NOTES.md 6.1): its time, or off
  const digestOn = $derived(!!ag && ag.digestAt !== 'off');
  // what's left of Claude's and Codex's plans (lib/limits.ts), looked at again every minute; null on an older Orbit
  let limits = $state<AgentLimits[] | null>(null), now = $state(Date.now());
  onMount(() => {
    const look = () => { now = Date.now(); getLimits().then((l) => (limits = l)).catch(() => {}); };
    look();
    const id = setInterval(() => { if (!document.hidden) look(); }, 60000);
    return () => clearInterval(id);
  });
  // what Claude cost Orbit here (PROTOCOL 49.21): today, 7 and 30 days; null while loading or on an older Orbit
  let usage = $state<UsagePeriod[] | null>(null), usageFailed = $state(false);
  onMount(() => { loadUsage().then((u) => (usage = u)).catch(() => (usageFailed = true)); });
</script>

<h3 class="label first">Connect an agent</h3>
<div class="group">
  <div class="row" id="s-n-ai"><Icon name="sparkles" /><span class="grow">Connect an agent
    <small>Add Orbithread’s MCP server to Claude Code, Codex or another agent. For Claude Code, run this in a terminal:</small>
    <small class="mono cmd">{agentLink.v.command || 'claude mcp add --scope user orbit -- orbit mcp'}</small>
    <small>It can then use your notes, ask you questions, show alerts and call you. Orbithread asks you to allow it the first time.</small></span></div>
  <div class="row" id="s-n-link"><Icon name="lock" /><span class="grow">Orbithread MCP connection<small>{agentLink.v.pending ? 'An agent on this computer wants to use Orbithread: notifications, island cards, questions, calls and your notes.' : agentLink.v.connected ? `Connected${agentLink.v.addedAt ? ` since ${new Date(agentLink.v.addedAt).toLocaleDateString()}` : ''}. Revoking access cuts off every agent until you allow it again.` : 'Not connected. Orbithread asks you when an agent first connects.'}</small></span>
    {#if agentLink.v.pending}
      {@const rq = agentLink.v.pending.request}
      <button type="button" class="btn sm press" disabled={linkBusy} onclick={() => linkDo(() => answerAgentLink(rq, false), 'Orbithread MCP denied')}>Deny</button>
      <button type="button" class="btn sm primary press" disabled={linkBusy} onclick={() => linkDo(() => answerAgentLink(rq, true), 'Orbithread MCP connected')}>Allow</button>
    {:else if agentLink.v.connected}
      <button type="button" class="btn sm press" disabled={linkBusy} onclick={() => linkDo(revokeAgentLink, 'Access revoked')}>Revoke access</button>
    {/if}</div>
  {#if hooks.length}
    <div class="row col" id="s-n-hooks"><Icon name="plug" /><span class="grow">Agent hooks
      <small>With Orbithread’s hooks, an agent’s permission prompts and finished tasks reach the island and your phone. Orbithread adds them to the agent’s settings file and keeps a copy of the old one.</small></span>
      <ul class="ml" aria-label="Agents found on this PC">
        {#each hooks as a (a.id)}
          <li><span class="grow">{a.name}</span>
            {#if a.connected}<small class="ok">Connected</small>
            {:else}<button type="button" class="btn sm press" disabled={!!hookBusy} onclick={() => connectHook(a)}>{hookBusy === a.id ? 'Connecting…' : 'Connect'}</button>{/if}</li>
        {/each}
      </ul></div>
  {/if}
  <RemoteAgents />
</div>

<h3 class="label">How agents reach you</h3>
<div class="group">
  <div class="row" id="s-n-presence"><Icon name="phone" /><span class="grow">At my PC or away
    <small>Agents show things here while you’re at {host.here}, and call your phone when you’re away.</small>
    <small>{desk ? `Benchmark: ${Math.round(desk.mean)} dBm${desk.bt ? ', Bluetooth reachable' : ''}.` : `No benchmark yet: take it with your phone next to ${host.here}.`}{pres ? ` Now: ${pres.atPC ? 'at the PC' : 'away'} (${pres.reason}).` : ''}</small></span>
    <button type="button" class="btn sm press" disabled={calBusy} onclick={calibrate}>{calBusy ? 'Measuring…' : desk ? 'Measure again' : 'Take benchmark'}</button></div>
  {#if ag}
    <div class="row" id="s-n-read-notifs" class:off={!notifsOn}><Icon name="bell" /><span class="grow">Let AI agents read phone notifications
      <small>An agent on this PC can see your recent phone notifications: the app, who sent it, the text and the time. Ask it “Did Priya message me?”</small>
      <small>Orbithread removes codes, long numbers, email addresses and links first. Names stay.</small>
      {#if !notifsOn}<small>Turn on Phone notifications first.</small>{/if}</span>
      <button type="button" class="switch" role="switch" aria-checked={notifsOn && ag.readNotifications} aria-label="Let AI agents read phone notifications" disabled={agBusy || !notifsOn} onclick={() => ag && setAgent({ readNotifications: !ag.readNotifications }, ag.readNotifications ? 'Agents can’t read phone notifications' : 'Agents can read phone notifications')}></button></div>
    <div class="row" id="s-n-talk"><Icon name="message" /><span class="grow">Write to Claude Code sessions
      <small>Send a message to a session from the Inbox. An open session gets it when it’s next listening, marked as not typed by you, so Claude may refuse it or ask you to confirm. An ended one continues in the background on {host.here}.</small>
      <small>A phone or another PC can write only after you allow it in Permissions. Claude Code still asks before it runs what it always asks about. Codex and other agents can’t be written to.</small></span>
      <button type="button" class="switch" role="switch" aria-checked={ag.talk} aria-label="Write to Claude Code sessions" disabled={agBusy} onclick={() => ag && setAgent({ talk: !ag.talk }, ag.talk ? 'Nobody can write to sessions' : 'You can write to Claude Code sessions')}></button></div>
    <div class="row" id="s-n-content"><Icon name="file" /><span class="grow">Show code changes and output
      <small>What Claude Code changed, what its commands printed and its replies, here and on devices that get your notifications.</small>
      <small>Kept in memory only, until Orbithread closes. Orbithread hides secrets it recognizes, but it can miss some.</small></span>
      <button type="button" class="switch" role="switch" aria-checked={ag.content} aria-label="Show code changes and output" disabled={agBusy} onclick={() => ag && setAgent({ content: !ag.content }, ag.content ? 'Code changes and output are off' : 'Code changes and output are shown')}></button></div>
    <div class="row digest" id="s-n-digest"><Icon name="calendar" /><span class="grow">Daily digest
      <small>Once a day, Orbithread reads the reports your routines and agents left in Orbithread Notes (Agents/Reports) and sends you one summary: what needs you first.</small>
      <small>{digestOn ? `Every day at ${ag.digestAt}, when there is something to tell.` : 'Off.'}</small></span>
      {#if digestOn}<input class="input sel" type="time" aria-label="Digest time" value={ag.digestAt} disabled={agBusy}
        onchange={(e) => { const v = (e.currentTarget as HTMLInputElement).value; if (v) setAgent({ digestAt: v }, `Digest at ${v}`); }} />{/if}
      <button type="button" class="switch" role="switch" aria-checked={digestOn} aria-label="Daily digest" disabled={agBusy} onclick={() => ag && setAgent({ digestAt: digestOn ? 'off' : '08:00' }, digestOn ? 'Daily digest off' : 'Daily digest at 08:00')}></button></div>
  {/if}
</div>

{#if ag}
  <h3 class="label">Quiet</h3>
  <div class="group">
    <div class="row wrap" id="s-n-finished"><Icon name="bell" /><span class="grow">Notify me about agents<small>With “Only when finished”, permission requests and questions stay in the agent’s own app. Messages and calls an agent sends through Orbithread still reach you.</small></span>
      <div class="seg" role="radiogroup" aria-label="Notify me about agents">
        {#each NOTIFY_ON as [v, l] (l)}
          <button type="button" role="radio" aria-checked={ag.finishedOnly === v} disabled={agBusy} onclick={() => setAgent({ finishedOnly: v }, `Notify me about agents: ${l.toLowerCase()}`)}>{l}</button>
        {/each}
      </div></div>
    <div class="row"><Icon name="moon" /><span class="grow">Do Not Disturb and quiet hours<small>One place for phones, notifications and agents.</small></span>
      <button type="button" class="btn sm press" onclick={() => openSheet('settings', 'misc')}>Open</button></div>
    <div class="row" id="s-n-morning"><Icon name="sun" /><span class="grow">Morning card<small>Once a day, when you’re back after quiet hours: what agents finished, what failed and what waits for you. Made on {host.here}, without AI.</small></span>
      <button type="button" class="switch" role="switch" aria-checked={ag.morning} aria-label="Morning card" disabled={agBusy} onclick={() => ag && setAgent({ morning: !ag.morning }, ag.morning ? 'Morning card off' : 'Morning card on')}></button></div>
    <!-- gaming mode (docs/NOTES.md 6): agents stay quiet, only priority calls ring; meetings and voice are off -->
    <div class="row" id="s-n-gaming"><Icon name="gamepad" /><span class="grow">Gaming mode<small>Agents show nothing and normal calls don’t ring. Messages wait in the Inbox. {ag.quietPriority && ag.priority ? 'Priority calls still ring.' : 'Nothing rings.'}</small>
      {#if ag.gaming.on && ag.gaming.until}<small>On until {hm(ag.gaming.until)}.</small>{:else if ag.gamingNow}<small>On now: a full-screen game is running.</small>{/if}</span>
      {#if ag.gaming.on}
        <button type="button" class="btn sm press" disabled={agBusy} onclick={() => setAgent({ gaming: { on: false } }, 'Gaming mode off')}>Turn off</button>
      {:else}
        <button type="button" class="btn sm press" disabled={agBusy} onclick={() => setAgent({ gaming: { on: true, hours: 3 } }, 'Gaming mode on for 3 hours')}>Turn on for 3 hours</button>
      {/if}</div>
    {#if host.win}<!-- full-screen games are noticed on Windows only (platform/gaming_other.go) -->
    <div class="row" id="s-n-gaming-auto"><Icon name="app_window" /><span class="grow">Gaming mode during full-screen games<small>Turns on while a game or another app runs full screen on {host.here}, and off when it closes. Windows only.</small></span>
      <button type="button" class="switch" role="switch" aria-checked={ag.gaming.auto} aria-label="Gaming mode during full-screen games" disabled={agBusy} onclick={() => ag && setAgent({ gaming: { auto: !ag.gaming.auto } }, ag.gaming.auto ? 'Full-screen games don’t turn on gaming mode' : 'Full-screen games turn on gaming mode')}></button></div>
    {/if}
    <div class="row col" id="s-n-muted"><Icon name="mute" /><span class="grow">Muted agents<small>A muted agent’s messages go only to the Inbox. Nothing shows or rings on any device.</small></span>
      {#if muteNames.length}
        <ul class="ml" aria-label="Agents">
          {#each muteNames as n (n)}
            <li><span class="grow">{n}</span>
              <button type="button" class="switch" role="switch" aria-checked={isMuted(ag.muted, n)} aria-label={`Mute ${n}`} disabled={agBusy} onclick={() => mute(n)}></button></li>
          {/each}
        </ul>
      {:else}
        <small class="none">Agents that message you show up here.</small>
      {/if}
    </div>
  </div>

  <h3 class="label">Calls</h3>
  <div class="group">
    <div class="row" id="s-n-calls"><Icon name="call" /><span class="grow">Agents can call me<small>An agent can call your phones with a question, like an incoming call.</small><small>A question rings at most twice. News rings as a normal call.</small></span>
      <button type="button" class="switch" role="switch" aria-checked={ag.calls} aria-label="Agents can call me" disabled={agBusy} onclick={() => ag && setAgent({ calls: !ag.calls }, ag.calls ? 'Agents can’t call you' : 'Agents can call you')}></button></div>
    {#if ag.calls}
    {#if ag.live !== undefined}<!-- an older Orbithread has no live calls -->
    <div class="row" id="s-n-live"><Icon name="message" /><span class="grow">Live calls<small>An agent can keep a call open while it works: you talk or type whenever you want, and it answers. On Silent or Do Not Disturb it’s text only.</small><small>Nothing you say approves a permission request. That stays a tap.</small></span>
      <button type="button" class="switch" role="switch" aria-checked={ag.live} aria-label="Live calls" disabled={agBusy} onclick={() => ag && setAgent({ live: !ag.live }, ag.live ? 'Live calls off' : 'Live calls on')}></button></div>
    {/if}
    <div class="row" id="s-n-pace"><Icon name="clock" /><span class="grow">How often agents may call<small>{paceLine(ag.pace)}</small></span>
      <select class="input sel" aria-label="How often agents may call" value={ag.pace} disabled={agBusy} onchange={(e) => { const p = (e.currentTarget as HTMLSelectElement).value as Pace; setAgent({ pace: p }, `Agents may call ${PACES.find((x) => x.id === p)?.label.toLowerCase()}`); }}>
        {#each PACES as p (p.id)}<option value={p.id}>{p.label}</option>{/each}
      </select></div>
    <div class="row" id="s-n-priority"><Icon name="alert" /><span class="grow">Ring through Silent<small>Agent calls ring through Silent, Do Not Disturb and Focus. Agents call only when it can’t wait.</small></span>
      <button type="button" class="switch" role="switch" aria-checked={ag.priority} aria-label="Ring through Silent" disabled={agBusy} onclick={() => ag && setAgent({ priority: !ag.priority }, ag.priority ? 'Agent calls respect Silent' : 'Agent calls ring through Silent')}></button></div>
    <div class="row" id="s-n-bypass"><Icon name="bell" /><span class="grow">Alarm mode<small>The agent can call again every 2 minutes until you answer, 5 times at most. With “Ring through Silent” on, it rings as an alarm.</small></span>
      <button type="button" class="switch" role="switch" aria-checked={ag.bypass} aria-label="Alarm mode" disabled={agBusy} onclick={() => ag && setAgent({ bypass: !ag.bypass }, ag.bypass ? 'Alarm mode off' : 'Alarm mode on')}></button></div>
    {/if}
  </div>
{/if}

{#if hereOf(host).has('island')}<!-- Claude's answers on the island (PUT /api/config island.answerStay) -->
  <h3 class="label">Answers</h3>
  <div class="group">
    <div class="row wrap" id="s-i-answers"><Icon name="clock" /><span class="grow">Answers stay<small>How long an answer stays on the island.</small></span>
      <div class="seg" role="radiogroup" aria-label="Answers stay">
        {#each ANSWER_STAYS as [k, l] (k)}
          <button type="button" role="radio" aria-checked={isl.answerStay === k} onclick={() => setStay(k, l)}>{l}</button>
        {/each}
      </div></div>
  </div>
{/if}

<h3 class="label">Usage and limits</h3>
<div class="group" id="s-n-usage">
  {#each limits || [] as l (l.agent)}
    <div class="row col"><Icon name="gauge" /><span class="grow">{l.name}<small>What’s left of your plan{l.at ? `, as of ${hm(new Date(l.at * 1000).toISOString())}` : ''}.</small></span>
      <div class="lim">
        {#each l.windows as w (w.id)}
          <div class="lw"><span>{w.label}</span><b>{100 - w.used}% left</b><small>Starts over {resetText(w.resetsAt, now)}</small>
            <span class="bar {limitTone(w.used)}" role="meter" aria-label="{l.name}, {w.label}: used" aria-valuemin="0" aria-valuemax="100" aria-valuenow={w.used}><span style:width="{w.used}%"></span></span></div>
        {/each}
      </div></div>
  {/each}
  {#if limits && !limits.some((l) => l.agent.startsWith('claude'))}
    <div class="row col"><Icon name="gauge" /><span class="grow">Claude’s limits
      <small>Orbithread asks Claude Code on this computer, and it gave none: it isn’t installed, or isn’t signed in with a subscription. Its status line can send them too. Run this in {host.win ? 'PowerShell' : 'a terminal'}, then use Claude Code once:</small>
      <small class="mono cmd">{statusCommand(host.win, host.mac)}</small>
      {#if host.win}<small>Claude Code in WSL? Run “Orbit.exe statusline install” there to see its command.</small>{/if}</span></div>
  {/if}
  <div class="row col"><Icon name="gauge" /><span class="grow">What Orbithread used
    <small>What Orbithread asked Claude Code for you: questions, chat, meeting notes and cleanups. The price is Claude Code’s estimate, not a bill.</small></span>
    {#if usage && !nothingCounted(usage)}
      <div class="use" role="table" aria-label="Claude usage">
        <div class="use-row head" role="row"><span role="columnheader"></span>{#each usageCells(usage[0].use) as c (c.label)}<span role="columnheader">{c.label}</span>{/each}</div>
        {#each usage as p (p.days)}
          <div class="use-row" role="row"><span class="when" role="rowheader">{p.label}</span>{#each usageCells(p.use) as c (c.label)}<span class="num" role="cell">{c.value}</span>{/each}</div>
        {/each}
      </div>
    {:else if usage}
      <small class="none">Nothing counted yet. Ask Claude something with Orbithread and it shows up here.</small>
    {:else if usageFailed}
      <small class="none">Usage can’t be read right now.</small>
    {:else}
      <small class="none">Loading…</small>
    {/if}
    <small class="none">These numbers stay on this PC. They’re never synced or sent.</small>
  </div>
</div>

<style>
  .label { padding: 14px 4px 2px; scroll-margin-top: 8px; }
  .label.first { padding-top: 2px; }
  .sel { width: auto; min-height: 32px; padding: 4px 8px; font-size: 13px; }
  @media (max-width: 520px) { .digest { flex-wrap: wrap; } .digest > .sel { order: 1; margin-left: 32px; } .digest > .grow { flex-basis: calc(100% - 90px); } }
  .row.col { flex-wrap: wrap; }
  .row.off > .grow, .row.off > :global(svg) { opacity: .55; }
  .switch:disabled { opacity: .5; cursor: default; }
  .ml { flex: 1 1 100%; list-style: none; padding: 0; margin: 0; display: grid; gap: 2px; }
  .ml li { display: flex; align-items: center; gap: 10px; padding: 6px 0 6px 32px; font-size: 13px; }
  .ml .grow { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .none { flex: 1 1 100%; padding-left: 32px; color: var(--muted); }
  .ok { color: var(--live); }
  .cmd { overflow-wrap: anywhere; user-select: all; font-size: 12px; }
  .lim { flex: 1 1 100%; display: grid; gap: 10px; padding-left: 32px; font-size: 13px; }
  .lw { display: grid; grid-template-columns: minmax(70px, auto) auto 1fr; gap: 4px 12px; align-items: baseline; }
  .lw b { font-weight: 500; font-variant-numeric: tabular-nums; }
  .lw small { color: var(--muted); text-align: right; }
  .bar { grid-column: 1 / -1; display: block; height: 6px; border-radius: 3px; background: var(--line); overflow: hidden; }
  .bar > span { display: block; height: 100%; border-radius: 3px; background: var(--accent); }
  .bar.warn > span { background: var(--warn); }
  .bar.bad > span { background: var(--bad); }
  .use { flex: 1 1 100%; display: grid; gap: 2px; padding-left: 32px; font-size: 13px; }
  .use-row { display: grid; grid-template-columns: minmax(90px, 1.2fr) repeat(4, minmax(64px, 1fr)); gap: 8px; padding: 4px 0; align-items: baseline; }
  .use-row.head { color: var(--muted); font-size: 12px; }
  .use-row .num { font-variant-numeric: tabular-nums; }
  .use-row .when { color: var(--muted); }
  @media (max-width: 520px) { .use, .lim { padding-left: 0; } .use-row { grid-template-columns: 1fr repeat(4, auto); gap: 6px; font-size: 12px; } }
</style>
