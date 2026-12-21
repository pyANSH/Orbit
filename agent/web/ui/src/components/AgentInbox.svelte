<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // The Agent inbox (docs/NOTES.md 6): every message agents sent — questions, reports, alerts — newest first, to
  // reopen, answer or delete. A drawer like Notifications (the whole width in the narrow window). Opening a row
  // shows it full page (AgentPage); an open question can still be answered there. On top, "Running now": the agent
  // sessions Orbit hears from through hooks or MCP (docs/PROTOCOL.md 42) and what each is doing.
  import { onMount } from 'svelte';
  import { flip } from 'svelte/animate';
  import { fade, fly, slide } from 'svelte/transition';
  import Icon from './Icon.svelte';
  import MorningCard from './MorningCard.svelte';
  import { AGENT_FILTERS, agents, deleteAllMsgs, deleteMsg, filterMsgs, forgetSession, kindIcon, levelOf, loadAgentMsgs, loadSessions, markRead, openInApp, sessionLabel, sessions, showMsg, stateLabel, stepLine, when, waiting, type AgentFilter, type AgentMsg } from '../lib/agentmsg.svelte';
  import AgentSessionView from './AgentSessionView.svelte';
  import { excerpt } from '../lib/markdown';
  import { reduced, toast } from '../lib/ui.svelte';

  const ms = (n: number) => (reduced() ? 0 : n);
  let panel: HTMLElement, filter = $state<AgentFilter>('all');
  let stepsOpen = $state<Record<string, boolean>>({}); // the sessions whose steps are shown
  let openId = $state(''); // the session whose page is shown instead (PROTOCOL 62)
  const shown = $derived(filterMsgs(agents.list, filter));
  const counts = $derived(Object.fromEntries(AGENT_FILTERS.map((f) => [f.id, filterMsgs(agents.list, f.id).length])) as Record<AgentFilter, number>);
  const clearable = $derived(agents.list.some((m) => !waiting(m, agents.now))); // an open question stays until it's answered
  const close = () => { agents.inbox = false; };

  onMount(() => {
    panel.focus();
    agents.now = Date.now();
    loadAgentMsgs();
    loadSessions();
    const t = window.setInterval(() => { agents.now = Date.now(); }, 15000);
    const key = (e: KeyboardEvent) => { if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); if (openId) openId = ''; else close(); } };
    panel.addEventListener('keydown', key);
    return () => { clearInterval(t); panel?.removeEventListener('keydown', key); };
  });
  const run = (p: Promise<unknown>) => p.catch((e) => toast((e as Error).message, { error: true }));
  function rowKey(e: KeyboardEvent, m: AgentMsg) { if (e.key === 'Delete' || e.key === 'Backspace') { e.preventDefault(); run(deleteMsg(m.id)); } }
</script>

<div class="nc" role="presentation" onpointerdown={(e) => { if (e.target === e.currentTarget) close(); }} transition:fade={{ duration: ms(160) }}>
  <div class="panel" role="dialog" aria-modal="true" aria-labelledby="ai-h" tabindex="-1" bind:this={panel} transition:fly={{ x: 40, duration: ms(260), opacity: 0 }}>
    <header>
      <h2 id="ai-h">Agent inbox</h2>
      {#if agents.unread}<button type="button" class="btn sm ghost press" onclick={() => run(markRead())}><Icon name="check" size={14} />Mark all read</button>{/if}
      {#if clearable}<button type="button" class="btn sm ghost press" onclick={() => run(deleteAllMsgs())}><Icon name="trash" size={14} />Delete all</button>{/if}
      <button type="button" class="ib press" onclick={close} aria-label="Close" title="Close · Esc"><Icon name="close" /></button>
    </header>
    {#if openId}
      {#key openId}<AgentSessionView id={openId} onback={() => { openId = ''; loadSessions(); }} />{/key}
    {:else}
    <MorningCard />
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
                  <button type="button" class="stb press" onclick={() => (openId = r.id)} aria-label={`Open ${r.agent}${r.project ? ' in ' + r.project : ''}`}>Open<Icon name="chevron_right" size={13} /></button>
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
                <button type="button" class="stb press" onclick={() => (openId = r.id)} aria-label={`Open the ended ${r.agent} session${r.project ? ' in ' + r.project : ''}`}>Open<Icon name="chevron_right" size={13} /></button>
              </span>
              <button type="button" class="ib sm press x" onclick={() => run(forgetSession(r.id))} aria-label={`Hide the ended ${r.agent} session`} title="Hide"><Icon name="close" size={14} /></button>
            </li>
          {/each}
        </ul>
      </section>
    {/if}
    <div class="chips" role="radiogroup" aria-label="Show">
      {#each AGENT_FILTERS as f (f.id)}
        <button type="button" class="fc press" role="radio" aria-checked={filter === f.id} onclick={() => (filter = f.id)}>{f.label}{#if counts[f.id]}<small>{counts[f.id]}</small>{/if}</button>
      {/each}
    </div>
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
    {/if}
  </div>
</div>

<style>
  .nc { position: fixed; inset: 0; z-index: 60; background: color-mix(in srgb, var(--bg) 50%, transparent); display: flex; justify-content: flex-end; }
  .panel { width: min(420px, 100%); height: 100%; background: var(--surface); border-left: 1px solid var(--line); display: flex; flex-direction: column; outline: none; box-shadow: -20px 0 50px -20px #000a; }
  header { display: flex; align-items: center; gap: 6px; padding: 14px 12px 8px 16px; }
  h2 { flex: 1; font-size: 17px; font-weight: 600; }
  .chips { display: flex; gap: 6px; padding: 2px 12px 10px 14px; overflow-x: auto; scrollbar-width: none; }
  .fc { display: inline-flex; align-items: center; gap: 6px; height: 30px; padding: 0 12px; border-radius: 999px; background: var(--raised); border: 1px solid transparent; color: var(--muted); font-size: 12.5px; font-weight: 500; white-space: nowrap; flex: none; }
  .fc:hover { color: var(--text); }
  .fc[aria-checked='true'] { background: var(--accent); color: var(--accent-text); }
  .fc small { font-size: 11px; opacity: .7; }
  .body { flex: 1; overflow: auto; padding: 0 12px 24px; scrollbar-width: thin; }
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
  .run { padding: 0 12px 10px; }
  h3 { font-size: 12px; font-weight: 600; color: var(--muted); text-transform: uppercase; letter-spacing: .04em; padding: 2px 4px 6px; }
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
