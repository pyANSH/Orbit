<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // What takes the whole control screen over (PROTOCOL 55.2), over the layout or the resting clock, each only when
  // the layout lets it (layout.takeover): a ringing call first, then an agent's message, then a new notification
  // (lib/control.ts pickTakeover). One card in the middle of a blurred screen, set to be read from across the desk.
  //
  // - A ringing call (live.calls, as CallCard.svelte): who, on which phone, Decline and Answer on phone. A call that
  //   is on is no takeover: a small capsule at the bottom shows who and for how long, and ends it.
  // - An agent's alert or question (lib/agentmsg.svelte.ts, as AgentPage.svelte shows them): the kind and the agent,
  //   the title, the body, the answers as big buttons, the time left, "1 of 3"; "Sent", then the next one. Later puts
  //   it away (a question stays open in the inbox); an alert has OK. This window never has the keyboard, so an answer
  //   that has to be typed is typed in the Orbit window.
  // - A notification that arrives while the screen is open shows for layout.takeover.seconds (a thin line counts it
  //   down), a tap puts it away, and a few wait their turn (the newest win). Not in Do Not Disturb or Gaming mode;
  //   in Privacy mode only the app and the phone show.
  // taken: something has the screen (the clock doesn't rest meanwhile).
  import '../../lib/md.css';
  import { untrack } from 'svelte';
  import { fade, fly, scale } from 'svelte/transition';
  import Icon from '../Icon.svelte';
  import { ApiError } from '../../lib/api';
  import { agents, answerMsg, byMsgId, callLine, countdown, hurry, kindIcon, leavePage, levelOf, loadAgentMsgs, markRead, pageOrder, stateOf, waiting, when } from '../../lib/agentmsg.svelte';
  import { arrivals, elapsed, optCols, pickTakeover, queueNotifs } from '../../lib/control';
  import type { Layout } from '../../lib/controllayout';
  import { initialOf } from '../../lib/core';
  import { ago, nameOf } from '../../lib/devices';
  import { dndPaused } from '../../lib/dnd.svelte';
  import { renderMarkdown } from '../../lib/markdown';
  import { priv } from '../../lib/privacy.svelte';
  import { byId, callAct, extra, live, selfId } from '../../lib/store.svelte';
  import { reduced } from '../../lib/ui.svelte';
  import type { Call, FeedItem } from '../../lib/types';

  let { layout, now, taken = $bindable(false) }: { layout: Layout; now: number; taken?: boolean } = $props();
  const dur = (n: number) => (reduced() ? 0 : n);

  // ---- calls ----
  const calls = $derived((live.calls || []) as Call[]);
  const ringing = $derived(calls.find((c) => c.state === 'ringing' || c.state === 'answering'));
  const onCall = $derived(calls.find((c) => c.state === 'active'));
  const who = (c: Call) => c.name || c.number || 'Unknown caller';
  const callTime = (c: Call) => elapsed(c.since, now - live.skew);
  // the capsule: a call that is on, one that just ended, or one that rings while calls may not take the screen
  const capsule = $derived(onCall ? { c: onCall, st: 'on' as const } : ringing && !layout.takeover.calls ? { c: ringing, st: 'ring' as const }
    : extra.endedCall ? { c: extra.endedCall as Call, st: 'ended' as const } : null);

  // ---- agents' messages ----
  let curId = $state(''), busy = $state(''), err = $state('');
  let sent = $state<{ id: string; text: string; sub: string } | null>(null);
  const order = $derived(pageOrder(agents.queue, agents.list, now, agents.pinned));
  // the one on screen stays while it is in the queue (a newer message doesn't push it away mid-answer)
  $effect(() => { if (!order.includes(untrack(() => curId)) && !sent) curId = order[0] || ''; });
  $effect(() => { void curId; untrack(() => { err = ''; }); });
  const m = $derived(byMsgId(curId));
  const pos = $derived(order.indexOf(curId));
  const open = $derived(!!m && waiting(m, now));
  const st = $derived(m ? stateOf(m, now) : 'done');
  const html = $derived(m?.body ? renderMarkdown(m.body) : '');
  const left = $derived(m && open ? countdown(m.expires, now) : '');
  const ring = $derived(m ? callLine(m, now) : null);
  const kindName = $derived(!m ? '' : ring?.priority ? 'Priority call' : m.call && open ? 'Call' : m.kind === 'question' ? (m.urgent ? 'Urgent question' : 'Question') : m.kind === 'report' ? 'Report' : m.urgent ? 'Urgent' : 'Alert');

  function done(id: string, text: string, sub = '') {
    sent = { id, text, sub };
    window.setTimeout(() => { sent = null; leavePage(id); }, reduced() ? 700 : 1300);
  }
  async function answer(a: string) {
    if (!m || busy || sent) return;
    busy = a; err = '';
    const cur = m;
    try { await answerMsg(cur.id, a); done(cur.id, `Sent to ${cur.agent}`, a.length > 80 ? `${a.slice(0, 79)}…` : a); }
    catch (e) { err = (e as ApiError).status === 409 ? 'This question isn’t open anymore.' : (e as Error).message; if ((e as ApiError).status === 409 || (e as ApiError).status === 404) loadAgentMsgs(); }
    finally { busy = ''; }
  }
  // Later: off the screen, kept in the inbox (an open question stays open: the agent keeps waiting)
  function later() { if (m && !sent) leavePage(m.id); }
  // OK: an alert (or a question that was settled elsewhere) is read
  function ok() {
    if (!m || sent) return;
    const cur = m;
    leavePage(cur.id);
    if (!cur.read) markRead([cur.id]).catch(() => {});
  }
  // links in the body go nowhere here (the Orbit window opens them)
  function bodyClick(e: MouseEvent) { if ((e.target as HTMLElement).closest('a, input')) e.preventDefault(); }

  // ---- new notifications ----
  // New is what the list didn't hold when it first loaded. A phone stamps its own time on a notification, so the
  // time only rules out old ones that come back into the list later (five minutes allow for a phone's clock).
  const seen = new Set<string>(), since = Date.now() - 300_000;
  let loaded = false;
  let queue = $state<FeedItem[]>([]);
  $effect(() => {
    const items = live.notifs as FeedItem[] | null;
    if (!items) return; // not read yet
    untrack(() => {
      if (!loaded) { loaded = true; for (const i of items) seen.add(i.id); return; }
      const fresh = arrivals(items, seen, since);
      for (const f of fresh) seen.add(f.id);
      if (!fresh.length || !layout.takeover.notifications || dndPaused() || byId(selfId())?.gaming) return;
      queue = queueNotifs(queue, fresh);
    });
  });
  $effect(() => { if (!layout.takeover.notifications) untrack(() => { queue = []; }); });
  const n = $derived(queue[0]);
  const drop = (id: string) => { queue = queue.filter((q) => q.id !== id); };
  const hidden = $derived(!!priv.v?.on);
  const phoneOf = (i: FeedItem) => i.fromName || nameOf(byId(i.from || '')) || '';

  // ---- which one ----
  const kind = $derived(pickTakeover({ call: !!ringing, agent: !!m, notif: !!n }, layout.takeover));
  $effect(() => { taken = kind !== ''; });
  // a notification stays its time while it shows (one a call pushed aside starts again when it's back)
  $effect(() => {
    const id = kind === 'notif' ? n?.id : '';
    if (!id) return;
    const t = window.setTimeout(() => drop(id), layout.takeover.seconds * 1000);
    return () => clearTimeout(t);
  });
  const key = $derived(kind === 'call' ? `call:${ringing?.phoneId}` : kind === 'agent' ? `agent:${curId}` : kind === 'notif' ? `notif:${n?.id}` : '');
</script>

{#if kind}
  <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
  <div class="tk" transition:fade={{ duration: dur(400) }} onclick={(e) => { if (kind === 'notif' && n && e.target === e.currentTarget) drop(n.id); }}>
    {#key key}
      <div class="slot" in:fly={{ y: 24, duration: dur(420), opacity: 0 }} out:fade={{ duration: dur(160) }}>
        {#if kind === 'call' && ringing}
          {@const answering = ringing.state === 'answering'}
          <div class="card call" role="alertdialog" aria-labelledby="tk-call" aria-describedby="tk-call-sub">
            <div class="halo" class:still={answering} aria-hidden="true"><i></i><i></i><i></i><span>{initialOf(who(ringing))}</span></div>
            <h1 id="tk-call">{who(ringing)}</h1>
            {#if ringing.name && ringing.number}<p class="num">{ringing.number}</p>{/if}
            <p class="sub" id="tk-call-sub">{answering ? `Answering on ${ringing.phoneName || 'the phone'}…` : `Incoming call · ${ringing.phoneName || 'phone'}`}</p>
            <div class="acts">
              <button type="button" class="big no press" disabled={answering} onclick={() => callAct(ringing.phoneId, 'decline')}><Icon name="call_end" /><span>Decline</span></button>
              <button type="button" class="big yes press" disabled={answering} onclick={() => callAct(ringing.phoneId, 'answer')}><Icon name="call" /><span>Answer on phone</span></button>
            </div>
          </div>
        {:else if kind === 'agent' && m}
          <div class="card agent lv-{levelOf(m)}" class:urgent={!!ring} role="alertdialog" aria-labelledby="tk-t">
            <header class="meta">
              <span class="kic" aria-hidden="true"><Icon name={kindIcon(m)} /></span>
              <span class="src"><b>{kindName}</b><small>{[m.agent, m.device && `on ${m.device}`, when(m.created, now)].filter(Boolean).join(' · ')}</small></span>
              {#if order.length > 1}<span class="pos">{pos + 1} of {order.length}</span>{/if}
            </header>
            {#if ring}<p class="rl" role="status"><span class="pulse" aria-hidden="true"></span>{ring.title}{ring.priority ? ' · through Do Not Disturb' : ''}</p>{/if}
            <h1 id="tk-t">{m.title}</h1>
            {#if m.callReason}<p class="why"><b>Why {m.agent} called:</b> {m.callReason}</p>{/if}
            <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
            {#if html}<div class="md body" onclick={bodyClick}>{@html html}</div>{/if}
            {#if m.kind === 'question' && open}
              {#if m.options?.length}
                <div class="opts" style:--n={optCols(m.options.length)} role="group" aria-label="Answers">
                  {#each m.options as o (o)}
                    <button type="button" class="opt press" disabled={!!busy || !!sent} onclick={() => answer(o)}><span>{o}</span>{#if busy === o}<i class="spin" aria-hidden="true"></i>{/if}</button>
                  {/each}
                </div>
              {:else}
                <p class="note"><Icon name="keyboard" /><span>Type your answer in the Orbithread window</span></p>
              {/if}
            {:else if m.kind === 'question'}
              <p class="note res {st}"><Icon name={st === 'answered' ? 'check_circle' : st === 'expired' ? 'clock' : 'close'} />
                <span>{#if st === 'answered'}Answered{m.answeredBy ? ` on ${m.answeredBy}` : ''}: <b>“{m.answer}”</b>{:else if st === 'expired'}This question expired: {m.agent} stopped waiting.{:else}Dismissed{m.answeredBy ? ` on ${m.answeredBy}` : ''}.{/if}</span>
              </p>
            {/if}
            {#if err}<p class="err" role="alert">{err}</p>{/if}
            <footer class="foot">
              {#if left}<span class="left" class:hurry={hurry(m.expires, now)}><Icon name="clock" /><span>Expires in <b>{left}</b></span></span>{/if}
              <span class="grow"></span>
              {#if open}
                <button type="button" class="pill press" disabled={!!sent} onclick={later}>Later</button>
              {:else}
                <button type="button" class="pill main press" disabled={!!sent} onclick={ok}><Icon name="check" /><span>OK</span></button>
              {/if}
            </footer>
            {#if sent}
              <div class="sent" role="status" transition:fade={{ duration: dur(160) }}>
                <span class="tick" in:scale={{ start: 0.6, duration: dur(320), opacity: 0 }}><Icon name="check" /></span>
                <b>{sent.text}</b>
                {#if sent.sub}<small>{sent.sub}</small>{/if}
              </div>
            {/if}
          </div>
        {:else if kind === 'notif' && n}
          <button type="button" class="card notif" onclick={() => drop(n.id)} aria-label={`${hidden ? n.app || 'Notification' : n.title || n.app || 'Notification'}. Tap to put it away.`}>
            <span class="nhead">
              <span class="av" aria-hidden="true">{initialOf(n.app || n.title)}</span>
              <span class="src"><b>{hidden ? 'New notification' : n.app || 'Notification'}</b><small>{phoneOf(n)}</small></span>
              <time datetime={n.time}>{n.time ? ago(n.time, now) : 'now'}</time>
            </span>
            {#if hidden}
              <span class="ntitle">{n.app || 'A notification'}</span>
              <span class="ntext priv"><Icon name="hide" /><span>Hidden in Privacy mode</span></span>
            {:else}
              <span class="ntitle">{n.title || n.app || 'Notification'}</span>
              {#if n.text}<span class="ntext">{n.text}</span>{/if}
            {/if}
            {#if queue.length > 1}<span class="more">{queue.length - 1} more after this</span>{/if}
            <span class="stay" aria-hidden="true"><i style:--stay={`${layout.takeover.seconds}s`}></i></span>
          </button>
        {/if}
      </div>
    {/key}
  </div>
{/if}

{#if capsule && !(kind === 'call')}
  {@const c = capsule.c}
  <div class="cap" class:ended={capsule.st === 'ended'} role="status" aria-label={`Call with ${who(c)}`} transition:fly={{ y: 30, duration: dur(300), opacity: 0 }}>
    <span class="cav" class:live={capsule.st === 'on'} aria-hidden="true">{initialOf(who(c))}</span>
    <span class="ctx"><b>{who(c)}</b><small>{capsule.st === 'ring' ? `Incoming call · ${c.phoneName || 'phone'}` : capsule.st === 'ended' ? 'Call ended' : callTime(c) || `On ${c.phoneName || 'the phone'}`}</small></span>
    {#if capsule.st === 'ring'}
      <button type="button" class="rb no press" onclick={() => callAct(c.phoneId, 'decline')} aria-label="Decline"><Icon name="call_end" /></button>
      <button type="button" class="rb yes press" onclick={() => callAct(c.phoneId, 'answer')} aria-label="Answer on phone"><Icon name="call" /></button>
    {:else if capsule.st === 'on'}
      <button type="button" class="rb no press" onclick={() => callAct(c.phoneId, 'hangup')} aria-label="End call"><Icon name="call_end" /></button>
    {/if}
  </div>
{/if}

<style>
  /* ---- the screen taken over: a blurred scrim, one card in the middle ---- */
  .tk {
    position: absolute; inset: 0; z-index: 10; display: grid; place-items: center; padding: 2em; overflow: hidden;
    background: color-mix(in srgb, var(--bg) 85%, transparent); backdrop-filter: blur(calc(var(--u) * 1.6)); -webkit-backdrop-filter: blur(calc(var(--u) * 1.6));
  }
  .slot { grid-area: 1 / 1; display: grid; place-items: center; width: 100%; max-height: 100%; min-height: 0; }
  .card {
    --c: hsl(215 85% 60%);
    position: relative; display: flex; flex-direction: column; width: min(46em, 100%); max-height: calc(100vh - 4em); min-height: 0;
    padding: 2.4em 2.6em 2.2em; border-radius: 2.4em; text-align: left; color: var(--text); overflow: hidden;
    background: radial-gradient(130% 70% at 50% -12%, color-mix(in srgb, var(--c) 13%, transparent), transparent 70%), var(--surface);
    box-shadow: var(--edge), 0 2.4em 5em -1.6em var(--shade);
  }
  .card h1 { font-size: 2.5em; font-weight: 650; line-height: 1.12; letter-spacing: -0.025em; text-wrap: balance; overflow-wrap: anywhere; }

  /* ---- a ringing call ---- */
  .card.call { --c: var(--live); align-items: center; width: min(36em, 100%); text-align: center; padding: 4em 2.4em 2.4em; }
  .halo { position: relative; display: grid; place-items: center; width: 8.4em; height: 8.4em; margin-bottom: 1.8em; }
  .halo span {
    position: relative; display: grid; place-items: center; width: 100%; height: 100%; border-radius: 50%;
    font-size: 3.4em; font-weight: 500; letter-spacing: -0.02em; color: var(--text);
    background: color-mix(in srgb, var(--live) 16%, var(--raised)); box-shadow: inset 0 0 0 1px color-mix(in srgb, var(--live) 40%, transparent);
  }
  .halo i { position: absolute; inset: 0; border-radius: 50%; border: 1px solid color-mix(in srgb, var(--live) 60%, transparent); opacity: 0; animation: tk-ring 3.6s cubic-bezier(0.2, 0.6, 0.3, 1) infinite; }
  .halo i:nth-child(2) { animation-delay: 1.2s; }
  .halo i:nth-child(3) { animation-delay: 2.4s; }
  .halo.still i { animation: none; }
  @keyframes tk-ring { 0% { transform: scale(1); opacity: 0.8; } 100% { transform: scale(1.6); opacity: 0; } }
  .card.call h1 { font-size: 3em; }
  .num { margin-top: 0.35em; font-size: 1.2em; color: var(--muted); font-variant-numeric: tabular-nums; }
  .sub { margin-top: 0.6em; font-size: 1.15em; color: var(--muted); }
  .acts { display: grid; grid-template-columns: 1fr 1fr; gap: 1em; width: 100%; margin-top: 2.4em; }
  .big {
    display: flex; align-items: center; justify-content: center; gap: 0.6em; min-width: 0; height: 4.6em; padding: 0 1.2em; border-radius: 2.3em;
    font-size: 1.1em; font-weight: 600;
  }
  .big :global(svg.icon) { width: 1.35em; height: 1.35em; flex: none; }
  .big span { overflow-wrap: anywhere; line-height: 1.15; }
  .big:disabled { opacity: 0.5; }
  .no { background: var(--danger); color: #fff; }
  .yes { background: var(--live); color: #04140d; }
  :global(.light) .yes { color: #fff; }

  /* ---- an agent's message ---- */
  .lv-success { --c: var(--ok); } .lv-warn { --c: var(--warn); } .lv-error, .urgent { --c: var(--danger); }
  .meta { display: flex; align-items: center; gap: 0.9em; min-width: 0; margin-bottom: 1.4em; flex: none; }
  .kic { display: grid; place-items: center; flex: none; width: 3em; height: 3em; border-radius: 1em; background: color-mix(in srgb, var(--c) 16%, var(--raised)); color: color-mix(in srgb, var(--c) 80%, var(--text)); }
  .kic :global(svg.icon) { width: 1.4em; height: 1.4em; }
  .src { display: grid; flex: 1; min-width: 0; gap: 0.1em; }
  .src b { font-size: 1.1em; font-weight: 600; overflow-wrap: anywhere; }
  .src small { font-size: 0.95em; color: var(--muted); overflow-wrap: anywhere; }
  .pos { flex: none; padding: 0.4em 0.9em; border-radius: 1em; background: var(--wash); font-size: 0.95em; font-weight: 500; color: var(--muted); font-variant-numeric: tabular-nums; }
  .rl { display: flex; align-items: center; gap: 0.6em; align-self: flex-start; margin: -0.4em 0 1em; padding: 0.45em 1em 0.45em 0.8em; border-radius: 1.2em; font-size: 0.95em; font-weight: 600;
    background: color-mix(in srgb, var(--danger) 14%, transparent); color: color-mix(in srgb, var(--danger) 75%, var(--text)); }
  .pulse { width: 0.6em; height: 0.6em; border-radius: 50%; background: var(--danger); animation: tk-blink 1.4s ease-in-out infinite; }
  @keyframes tk-blink { 50% { opacity: 0.3; } }
  .why { margin-top: 0.6em; font-size: 1.1em; line-height: 1.45; color: var(--muted); }
  .why b { color: var(--text); font-weight: 600; }
  .body.md { flex: 0 1 auto; min-height: 1.6em; margin-top: 0.8em; overflow-y: auto; overscroll-behavior: contain; scrollbar-width: thin; font-size: 1.2em; line-height: 1.55; color: var(--muted); user-select: text; -webkit-user-select: text; }
  .opts { display: grid; grid-template-columns: repeat(var(--n), minmax(0, 1fr)); gap: 0.8em; margin-top: 1.8em; flex: none; }
  .opt {
    display: flex; align-items: center; justify-content: center; gap: 0.6em; min-width: 0; min-height: 4.4em; padding: 0.8em 1.2em; border-radius: 1.4em;
    background: color-mix(in srgb, var(--text) 7%, var(--surface)); box-shadow: inset 0 0 0 1px color-mix(in srgb, var(--text) 11%, transparent); font-size: 1.15em; font-weight: 600; line-height: 1.2; text-align: center;
  }
  .opt span { min-width: 0; overflow-wrap: anywhere; }
  .opt:disabled { opacity: 0.55; }
  .spin { flex: none; width: 1em; height: 1em; border-radius: 50%; border: 2px solid currentColor; border-right-color: transparent; animation: tk-spin 0.8s linear infinite; }
  @keyframes tk-spin { to { transform: rotate(360deg); } }
  .note { display: flex; align-items: center; gap: 0.7em; margin-top: 1.8em; font-size: 1.15em; line-height: 1.35; color: var(--muted); flex: none; }
  .note :global(svg.icon) { flex: none; width: 1.3em; height: 1.3em; color: var(--faint); }
  .note b { color: var(--text); font-weight: 600; }
  .note.answered :global(svg.icon) { color: var(--live); }
  .err { margin-top: 1em; font-size: 1em; color: var(--danger); flex: none; }
  .foot { display: flex; align-items: center; gap: 1em; margin-top: 1.8em; flex: none; }
  .grow { flex: 1; }
  .left { display: flex; align-items: center; gap: 0.5em; font-size: 1em; color: var(--muted); }
  .left :global(svg.icon) { width: 1.1em; height: 1.1em; }
  .left b { color: var(--text); font-weight: 600; font-variant-numeric: tabular-nums; }
  .left.hurry, .left.hurry b { color: var(--danger); }
  .pill { display: flex; align-items: center; justify-content: center; gap: 0.5em; min-width: 8.5em; height: 4em; padding: 0 1.8em; border-radius: 2em; background: var(--wash); font-size: 1.05em; font-weight: 600; }
  .pill.main { background: var(--accent); color: var(--accent-text); }
  .pill :global(svg.icon) { width: 1.2em; height: 1.2em; }
  .sent {
    position: absolute; inset: 0; display: grid; place-content: center; justify-items: center; gap: 0.5em; padding: 2em; text-align: center;
    background: inherit; border-radius: inherit;
  }
  .tick { display: grid; place-items: center; width: 5em; height: 5em; margin-bottom: 0.8em; border-radius: 50%; background: var(--live); color: var(--bg); }
  .tick :global(svg.icon) { width: 2.2em; height: 2.2em; }
  :global(.light) .tick { color: #fff; }
  .sent b { font-size: 1.8em; font-weight: 650; letter-spacing: -0.015em; }
  .sent small { max-width: 30em; font-size: 1.15em; color: var(--muted); overflow-wrap: anywhere; }

  /* ---- a new notification: a tap anywhere puts it away ---- */
  .card.notif { --c: var(--text); gap: 0; cursor: default; background: var(--surface); }
  .nhead { display: flex; align-items: center; gap: 0.9em; min-width: 0; margin-bottom: 1.4em; }
  .av { display: grid; place-items: center; flex: none; width: 3em; height: 3em; border-radius: 50%; background: var(--wash); color: var(--muted); font-size: 1.1em; font-weight: 600; }
  .nhead time { flex: none; font-size: 0.95em; color: var(--faint); font-variant-numeric: tabular-nums; }
  .ntitle { display: block; font-size: 2.4em; font-weight: 650; line-height: 1.14; letter-spacing: -0.022em; overflow-wrap: anywhere; text-wrap: balance; }
  .ntext {
    display: -webkit-box; margin-top: 0.55em; font-size: 1.4em; line-height: 1.4; color: var(--muted); overflow: hidden; overflow-wrap: anywhere;
    -webkit-line-clamp: 6; line-clamp: 6; -webkit-box-orient: vertical;
  }
  .ntext.priv { display: flex; align-items: center; gap: 0.5em; font-size: 1.15em; }
  .ntext.priv :global(svg.icon) { width: 1.1em; height: 1.1em; flex: none; }
  .more { display: block; margin-top: 1.4em; font-size: 0.95em; font-weight: 500; color: var(--faint); }
  .stay { position: absolute; left: 0; right: 0; bottom: 0; height: 0.25em; background: var(--wash); }
  .stay i { display: block; height: 100%; width: 100%; background: color-mix(in srgb, var(--text) 55%, transparent); transform-origin: left; animation: tk-stay var(--stay) linear forwards; }
  @keyframes tk-stay { to { transform: scaleX(0); } }

  /* ---- a call that is on: a capsule at the bottom, over whatever shows ---- */
  .cap {
    position: absolute; left: 50%; bottom: 1.6em; z-index: 9; display: flex; align-items: center; gap: 0.8em; max-width: calc(100% - 3em);
    translate: -50% 0; padding: 0.55em 0.55em 0.55em 0.6em; border-radius: 2.6em;
    background: color-mix(in srgb, var(--surface) 92%, transparent); box-shadow: var(--edge), 0 1.2em 3em -1em var(--shade);
    backdrop-filter: blur(calc(var(--u) * 1.2)); -webkit-backdrop-filter: blur(calc(var(--u) * 1.2));
  }
  .cap.ended { opacity: 0.8; padding-right: 1.6em; }
  .cav { position: relative; display: grid; place-items: center; flex: none; width: 3.3em; height: 3.3em; border-radius: 50%; background: var(--raised); font-weight: 600; font-size: 1.05em; }
  .cav.live { box-shadow: 0 0 0 2px var(--live); }
  .ctx { display: grid; min-width: 0; margin-right: 0.6em; }
  .ctx b { font-size: 1.1em; font-weight: 600; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
  .ctx small { font-size: 0.95em; color: var(--muted); font-variant-numeric: tabular-nums; }
  .rb { display: grid; place-items: center; flex: none; width: 3.5em; height: 3.5em; border-radius: 50%; }
  .rb :global(svg.icon) { width: 1.4em; height: 1.4em; }

  @media (max-aspect-ratio: 1/1) {
    .tk { padding: 1.2em; font-size: max(var(--u), 2.6vw); } /* a tall narrow screen: the card's type a little larger */
    .card { padding: 2em 1.8em 1.8em; }
    .opts { grid-template-columns: minmax(0, 1fr); }
    .acts { grid-template-columns: minmax(0, 1fr); }
  }
  @media (prefers-reduced-motion: reduce) { .halo i, .pulse, .spin { animation: none; } .halo i { opacity: 0; } }
</style>
