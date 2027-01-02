<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // The Inbox (docs/NOTES.md 6): every message agents sent — questions, reports, alerts — newest first, to
  // reopen, answer or delete. Opening a row shows it full page (AgentPage). "Running now" shows the agent
  // sessions Orbit hears from through hooks or MCP (docs/PROTOCOL.md 42) and what each is doing.
  import { onMount, tick } from 'svelte';
  import { flip } from 'svelte/animate';
  import { slide } from 'svelte/transition';
  import Sheet from './Sheet.svelte';
  import InboxQuestion from './InboxQuestion.svelte';
  import LiveCallCard from './LiveCallCard.svelte';
  import { livecall } from '../lib/livecall.svelte';
  import Notifications from './Notifications.svelte';
  import Menu from './Menu.svelte';
  import { inboxContents, type InboxTab } from '../lib/shell';
  import { featureOn } from '../lib/features.svelte';
  import { unpaired } from '../lib/devices';
  import { devices, live, mods } from '../lib/store.svelte';
  import Icon from './Icon.svelte';
  import MorningCard from './MorningCard.svelte';
  import { AGENT_FILTERS, agents, agentsError, deleteAllMsgs, deleteMsg, filterMsgs, forgetSession, kindIcon, levelOf, loadAgentMsgs, loadSessions, markRead, openInApp, sessionLabel, sessions, showMsg, stateLabel, stepLine, when, waiting, type AgentFilter, type AgentMsg } from '../lib/agentmsg.svelte';
  import AgentSessionView from './AgentSessionView.svelte';
  import { excerpt } from '../lib/markdown';
  import { openSheet, reduced, toast, ui } from '../lib/ui.svelte';

  const ms = (n: number) => (reduced() ? 0 : n);
  const tab = $derived(ui.sheetArg === 'phone' ? 'phone' : AGENT_FILTERS.find(f => f.id === ui.sheetArg)?.id || 'all');
  let menu = $state(false), anchor = $state<HTMLButtonElement>();
  const agentOn = $derived(featureOn('agents'));
  const phone = $derived(featureOn('notifications') && mods().notifications &&
    devices().some(d => d.source === 'report' && d.os !== 'ios' && d.kind === 'phone' && !unpaired(d) && !d.hidden));
  const content = $derived(inboxContents(tab, agentOn, phone));
  const filter = $derived(content.selected === 'phone' ? 'all' : content.selected);
  $effect(() => {
    openId = ui.sheetArg.startsWith('session:') ? ui.sheetArg.slice(8) : '';
  });
  function select(next: InboxTab) {
    // Keep the current tab in sync with notification intents, including a second one while Inbox is open.
    ui.sheetArg = next;
  }
  let stepsOpen = $state<Record<string, boolean>>({}); // the sessions whose steps are shown
  let carded = $state(false); // the live call's card is on the page
  let openId = $state(''); // the session whose page is shown instead (PROTOCOL 62)
  const filtered = $derived(filterMsgs(agents.list, filter));
  // Keep open questions mounted across tab changes so an unsent answer survives a look at Phone.
  const pending = $derived(agents.list.filter(m => !m.live && waiting(m, agents.now)));
  const showPending = $derived(content.messages && (filter === 'all' || filter === 'question') && pending.length > 0);
  // a live call is its card at the top while it is shown, and a row that opens it afterwards: never an answer form
  const shown = $derived(filtered.filter(m => m.live ? m.live !== livecall.v?.id || !carded : !waiting(m, agents.now)));
  const counts = $derived(Object.fromEntries(AGENT_FILTERS.map((f) => [f.id, filterMsgs(agents.list, f.id).length])) as Record<AgentFilter, number>);
  const clearable = $derived(agents.list.some((m) => !waiting(m, agents.now))); // an open question stays until it's answered
  async function openSession(id: string) {
    openId = id;
    await tick();
    document.querySelector<HTMLElement>('[data-session-back]')?.focus();
  }
  async function back() {
    const id = openId;
    openId = '';
    loadSessions();
    await tick();
    document.querySelector<HTMLElement>('[data-session="' + CSS.escape(id) + '"]')?.focus();
  }
  function key(e: KeyboardEvent) {
    if (openId && e.key === 'Escape' && !e.defaultPrevented && !ui.palette && !agents.queue.length && !document.querySelector('[data-peek], [role=menu]')) {
      e.preventDefault();
      back();
    }
  }
  onMount(() => {
    agents.now = Date.now();
    loadAgentMsgs();
    loadSessions();
    const t = window.setInterval(() => { if (!document.hidden && !agents.queue.length) agents.now = Date.now(); }, 1000);
    window.addEventListener('keydown', key, true);
    return () => { clearInterval(t); window.removeEventListener('keydown', key, true); };
  });
  const run = (p: Promise<unknown>) => p.catch((e) => toast((e as Error).message, { error: true }));
  function rowKey(e: KeyboardEvent, m: AgentMsg) { if (e.key === 'Delete' || e.key === 'Backspace') { e.preventDefault(); run(deleteMsg(m.id)); } }
</script>

<Sheet title="Inbox" full onback={openId ? back : undefined}>
  {#snippet tools()}
    <button type="button" class="ib" bind:this={anchor} aria-label="Inbox options" aria-haspopup="menu" aria-expanded={menu} onclick={() => menu = !menu}><Icon name="ellipsis" /></button>
    {#if menu && anchor}
      <Menu {anchor} onclose={() => menu = false} items={[
        ...(agentOn && agents.unread ? [{ label: 'Mark all read', icon: 'check', run: () => run(markRead()) }] : []),
        ...(agentOn && clearable ? [{ label: 'Delete all agent messages', icon: 'trash', danger: true, run: () => run(deleteAllMsgs()) }] : []),
        { label: 'Agent settings', icon: 'sparkles', run: () => openSheet('settings', 'feature:agents') },
        { label: 'Notification settings', icon: 'bell', run: () => openSheet('settings', 'modules') },
      ]} />
    {/if}
  {/snippet}
  <div>
    {#if openId}
      {#key openId}<AgentSessionView id={openId} onback={back} />{/key}
    {/if}
    <div hidden={!!openId}>
      <div class="chips" role="group" aria-label="Show">
        {#each AGENT_FILTERS as f (f.id)}
          {#if f.id === 'all' || agentOn}
            <button type="button" class="fc" aria-pressed={content.selected === f.id} onclick={() => select(f.id)}>{f.label}{f.id !== 'all' && counts[f.id] ? ' ' + counts[f.id] : ''}</button>
          {/if}
        {/each}
        {#if phone}<button type="button" class="fc" aria-pressed={content.selected === 'phone'} onclick={() => select('phone')}>Phone{live.notifs?.length ? ' ' + live.notifs.length : ''}</button>{/if}
      </div>
      {#if agentOn}<div class="live" hidden={!content.messages}><LiveCallCard bind:shown={carded} /></div>{/if}
      {#if agentOn && pending.length}
        <div class="questions" hidden={!showPending}>
          {#each pending as m (m.id)}
            <InboxQuestion {m} session={openSession} />
          {/each}
        </div>
      {/if}
      <div class="columns" class:both={content.messages && content.notifications}>
        {#if content.messages}
        <section aria-label="Agent messages">
          {#if content.sessions}
            {@render activity()}
          {/if}
          {#if agentsError()}
            <p class="hint pad" role="alert">Couldn’t refresh messages. {agentsError()} <button type="button" class="btn sm press" onclick={loadAgentMsgs}>Try again</button></p>
          {:else if shown.length || !showPending}
            {@render messageHistory()}
          {/if}
        </section>
        {/if}
        {#if phone}
          <section hidden={!content.notifications} aria-label="Notifications">
            <Notifications visible={!openId && content.notifications} />
          </section>
        {/if}
      </div>
    </div>
  </div>
</Sheet>

{#snippet activity()}
  <MorningCard />
  {#if sessions.error}
    <p class="hint pad" role="alert">Couldn’t refresh sessions. {sessions.error} <button type="button" class="btn sm press" onclick={loadSessions}>Try again</button></p>
  {/if}
  {#if sessions.list.length}
    <section class="run" aria-labelledby="run-h">
      <h3 id="run-h">Running now</h3>
      <ul>
        {#each sessions.list as r (r.id)}
          {@const l = sessionLabel(r)}
          <li class="ss" class:needs={r.state === 'needs'} out:slide={{ duration: ms(200) }} animate:flip={{ duration: ms(240) }}>
            <span class="dot {r.state}" aria-hidden="true"></span>
            <span class="tx">
              <span class="row1"><b>{r.agent}{#if r.project}<span class="pj"> · {r.project}</span>{/if}</b><time datetime={r.updated}>{when(r.updated, agents.now)}</time></span>
              {#if r.detail}<span class="ex one">{r.detail}</span>
              {:else if r.state === 'working' && r.steps.length}<span class="ex one">{stepLine(r.steps[r.steps.length - 1])}</span>{/if}
              <span class="meta">
                <span class="sc {l.tone}">{l.text}</span>
                {#if r.steps.length}
                  <button type="button" class="stb press" aria-expanded={!!stepsOpen[r.id]} aria-controls={`steps-${r.id}`} onclick={() => (stepsOpen[r.id] = !stepsOpen[r.id])}>
                    {r.steps.length} {r.steps.length === 1 ? 'step' : 'steps'}<span class="chev" class:on={stepsOpen[r.id]}><Icon name="chevron_down" size={13} /></span>
                  </button>
                {/if}
                <button type="button" class="stb press" data-session={r.id} onclick={() => openSession(r.id)} aria-label={`Open ${r.agent}${r.project ? ' in ' + r.project : ''}`}>Open<Icon name="chevron_right" size={13} /></button>
              </span>
              {#if stepsOpen[r.id] && r.steps.length}
                <ol class="steps" id={`steps-${r.id}`} aria-label={`What ${r.agent} did lately, newest first`} transition:slide={{ duration: ms(180) }}>
                  {#each r.steps.toReversed() as st}
                    <li class:you={st.kind === 'prompt'} title={stepLine(st)}>
                      <span class="sl">{#if st.kind === 'prompt'}<b>You:</b>{st.text}{:else}<b>{st.tool || 'Tool'}</b>{st.text}{/if}</span>
                      {#if st.at}<time datetime={st.at}>{when(st.at, agents.now)}</time>{/if}
                    </li>
                  {/each}
                </ol>
              {/if}
            </span>
            <button type="button" class="ib sm press x" onclick={() => run(forgetSession(r.id))} aria-label={`Hide ${r.agent}${r.project ? ' in ' + r.project : ''}`} title="Hide (comes back with its next update)"><Icon name="close" size={14} /></button>
          </li>
        {/each}
      </ul>
    </section>
  {/if}
  {#if sessions.ended.length}
    <section class="run" aria-labelledby="end-h">
      <h3 id="end-h">Ended</h3>
      <ul>
        {#each sessions.ended as r (r.id)}
          <li class="ss">
            <span class="dot" aria-hidden="true"></span>
            <span class="tx">
              <span class="row1"><b>{r.agent}{#if r.project}<span class="pj"> · {r.project}</span>{/if}</b><time datetime={r.updated}>{when(r.updated, agents.now)}</time></span>
              {#if r.detail}<span class="ex one">{r.detail}</span>{/if}
              <button type="button" class="stb press" data-session={r.id} onclick={() => openSession(r.id)} aria-label={`Open the ended ${r.agent} session${r.project ? ' in ' + r.project : ''}`}>Open<Icon name="chevron_right" size={13} /></button>
            </span>
            <button type="button" class="ib sm press x" onclick={() => run(forgetSession(r.id))} aria-label={`Hide the ended ${r.agent} session`} title="Hide"><Icon name="close" size={14} /></button>
          </li>
        {/each}
      </ul>
    </section>
  {/if}
{/snippet}

{#snippet messageHistory()}
  <h3>{filter === 'all' ? 'Messages' : AGENT_FILTERS.find(f => f.id === filter)?.label}</h3>
  <div class="body">
    {#if !agents.loaded}
      <p class="hint pad">Loading…</p>
    {:else if !shown.length}
      <div class="empty"><Icon name="sparkles" size={22} />
        <p>{agents.list.length ? 'Nothing of this kind.' : 'No messages from agents yet.'}</p>
        <small>Claude Code and other agents can ask you questions, send alerts and leave reports here (Orbithread’s MCP tools: ask, alert, report, call_me), and ask you to approve a command (Orbithread hook).</small></div>
    {/if}
    <ul>
      {#each shown as m (m.id)}
        {@const s = stateLabel(m, agents.now)}
        <li class="it {levelOf(m)}" class:unread={!m.read} class:urgent={m.urgent && m.call !== 'call'} class:warn={m.call === 'call'} out:slide={{ duration: ms(200) }} animate:flip={{ duration: ms(240) }}>
          <button type="button" class="open" onclick={() => showMsg(m.id)} onkeydown={(e) => rowKey(e, m)} aria-label={`${m.kind} from ${m.agent}: ${m.title}. ${s.text}${m.read ? '' : '. Unread'}`}>
            <span class="ic"><Icon name={kindIcon(m)} size={16} /></span>
            <span class="tx">
              <span class="row1"><b>{m.agent}</b><time datetime={m.created}>{when(m.created, agents.now)}</time></span>
              <span class="tt">{m.title}</span>
              {#if m.callReason}<span class="ex">{m.callReason}</span>{/if}
              {#if m.body && m.kind !== 'question'}<span class="ex">{excerpt(m.body, 110)}</span>{/if}
              <span class="sc {s.tone}">{s.text}</span>
            </span>
          </button>
          {#if m.open}<button type="button" class="btn sm ghost press app" onclick={() => run(openInApp(m.id).then((t) => toast(t)))} title={`${m.open.label} on this PC`}>{m.open.label}</button>{/if}
          <button type="button" class="ib sm press x" onclick={() => run(deleteMsg(m.id))} aria-label={`Delete “${m.title}”`} title="Delete"><Icon name="trash" size={14} /></button>
        </li>
      {/each}
    </ul>
    {#if shown.length}<p class="hint pad">Messages delete themselves after 30 days. A question you haven’t answered stays.</p>{/if}
  </div>
{/snippet}

<style>
  .questions { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(360px, 100%), 1fr)); gap: 12px; margin-bottom: 20px; }
  .live:not(:empty) { max-width: 720px; margin: 0 auto 20px; }
  .chips { display: flex; gap: 2px; padding: 3px; background: var(--surface); border-radius: 12px; max-width: 100%; width: fit-content; margin-bottom: 16px; overflow-x: auto; scrollbar-width: thin; }
  .fc { padding: 0 12px; height: 32px; border-radius: 9px; color: var(--muted); white-space: nowrap; font-size: 13px; }
  .fc:hover, .fc[aria-pressed=true] { color: var(--text); background: var(--raised); }
  .columns { display: grid; grid-template-columns: minmax(0, 1fr); gap: 24px; max-width: 720px; margin: auto; }
  @media (min-width: 920px) { .both { max-width: none; grid-template-columns: repeat(2, minmax(0, 1fr)); } }
  h3 { font-size: 14px; margin-bottom: 8px; }
  ul { list-style: none; padding: 0; display: grid; gap: 6px; }
  .it { --c: hsl(215 85% 58%); position: relative; border-radius: 14px; background: var(--raised); }
  .it.success { --c: var(--ok); } .it.warn { --c: var(--warn); } .it.error, .it.urgent { --c: var(--danger); }
  .it:hover { background: var(--raised-hover); }
  .open { display: flex; gap: 12px; width: 100%; padding: 12px 40px 12px 12px; border-radius: 14px; color: var(--text); text-align: left; }
  .open:focus-visible { outline-offset: -2px; }
  .ic { position: relative; display: grid; place-items: center; width: 32px; height: 32px; border-radius: 10px; background: color-mix(in srgb, var(--c) 16%, var(--surface)); color: color-mix(in srgb, var(--c) 78%, var(--text)); flex: none; }
  .unread .ic::after { content: ''; position: absolute; top: -3px; right: -3px; width: 9px; height: 9px; border-radius: 50%; background: var(--live); border: 2px solid var(--raised); }
  .tx { flex: 1; min-width: 0; display: grid; gap: 3px; justify-items: start; }
  .row1 { display: flex; align-items: baseline; gap: 8px; width: 100%; }
  .row1 b { flex: 1; min-width: 0; font-size: 12px; font-weight: 500; color: var(--muted); overflow: hidden; white-space: nowrap; text-overflow: ellipsis; }
  time { color: var(--faint); font-size: 11px; flex: none; }
  .tt { font-size: 13.5px; font-weight: 500; overflow-wrap: anywhere; display: -webkit-box; -webkit-line-clamp: 2; line-clamp: 2; -webkit-box-orient: vertical; overflow: hidden; }
  .unread .tt { font-weight: 650; }
  .ex { font-size: 12.5px; color: var(--muted); display: -webkit-box; -webkit-line-clamp: 2; line-clamp: 2; -webkit-box-orient: vertical; overflow: hidden; overflow-wrap: anywhere; }
  .sc { max-width: 100%; margin-top: 3px; padding: 2px 9px; border-radius: 999px; font-size: 11.5px; font-weight: 500; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; background: var(--surface); color: var(--muted); }
  .sc.wait { background: color-mix(in srgb, var(--warn) 18%, var(--surface)); color: color-mix(in srgb, var(--warn) 62%, var(--text)); }
  .sc.ok { background: color-mix(in srgb, var(--ok) 15%, var(--surface)); color: color-mix(in srgb, var(--ok) 62%, var(--text)); }
  .sc.warn { background: color-mix(in srgb, var(--warn) 15%, var(--surface)); color: color-mix(in srgb, var(--warn) 62%, var(--text)); }
  .sc.error { background: color-mix(in srgb, var(--danger) 14%, var(--surface)); color: color-mix(in srgb, var(--danger) 70%, var(--text)); }
  .sc.info { background: color-mix(in srgb, hsl(215 85% 58%) 14%, var(--surface)); color: color-mix(in srgb, hsl(215 85% 50%) 65%, var(--text)); }
  .x { position: absolute; top: 8px; right: 6px; opacity: 0; }
  .app { position: absolute; bottom: 8px; right: 8px; }
  .it:hover .x, .x:focus-visible, .open:focus-visible + .x { opacity: 1; }
  @media (hover: none) { .x { opacity: .7; } }
  .empty { display: grid; justify-items: center; gap: 6px; padding: 48px 16px; color: var(--muted); text-align: center; }
  .empty p { color: var(--text); font-weight: 500; }
  .empty small { font-size: 12.5px; line-height: 1.5; max-width: 300px; }
  .pad { padding: 12px; }
  .run { margin-bottom: 12px; }
  .ss { position: relative; display: flex; gap: 10px; align-items: flex-start; padding: 10px 40px 10px 12px; border-radius: 14px; background: var(--raised); }
  .ss.needs { background: color-mix(in srgb, var(--warn) 10%, var(--raised)); }
  .ss:hover .x, .ss .x:focus-visible { opacity: 1; }
  .dot { width: 9px; height: 9px; margin-top: 4px; border-radius: 50%; flex: none; background: var(--faint); }
  .dot.working { background: hsl(215 85% 58%); animation: pulse 1.6s ease-in-out infinite; }
  .dot.needs { background: var(--warn); }
  .dot.done { background: var(--ok); }
  .pj { font-weight: 400; }
  .one { -webkit-line-clamp: 1; line-clamp: 1; }
  .meta { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; }
  .stb { display: inline-flex; align-items: center; gap: 3px; margin-top: 3px; padding: 2px 6px 2px 9px; border-radius: 999px; font-size: 11.5px; font-weight: 500; color: var(--muted); background: transparent; }
  .stb:hover { color: var(--text); background: var(--surface); }
  .chev { display: inline-grid; transition: transform .18s; }
  .chev.on { transform: rotate(180deg); }
  .steps { list-style: none; width: 100%; margin: 6px 0 0; padding: 2px 0 0 10px; border-left: 2px solid var(--line); display: grid; gap: 4px; max-height: 240px; overflow: auto; scrollbar-width: thin; }
  .steps li { display: flex; gap: 8px; align-items: baseline; font-size: 12px; color: var(--muted); min-width: 0; }
  .steps li.you { color: var(--text); }
  .sl { flex: 1; min-width: 0; overflow: hidden; white-space: nowrap; text-overflow: ellipsis; font: 11.5px/1.5 ui-monospace, 'Cascadia Mono', Consolas, monospace; }
  .you .sl { font: inherit; }
  .sl b { font-weight: 600; color: var(--text); margin-right: .5em; }
  @keyframes pulse { 50% { opacity: .35; } }
  @media (prefers-reduced-motion: reduce) { .dot.working { animation: none; } .chev { transition: none; } }
</style>
