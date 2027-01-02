<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // An agent message, full page (docs/NOTES.md 6): an alert, a question the agent is waiting on, or a report — over
  // everything, one at a time ("1 of 3" when several wait). Questions: the answer buttons (keys 1–6), a text box
  // (Enter sends), the time left. Esc never drops anything: it puts the message away in the Inbox, where a
  // question stays open. A form (several questions) shows them all with one Send (AgentForm). Urgent ones ("call me") say that the phones are ringing until this is answered or dismissed.
  import '../lib/md.css';
  import { onMount, tick, untrack } from 'svelte';
  import { fade, fly, scale } from 'svelte/transition';
  import Icon from './Icon.svelte';
  import AgentForm from './AgentForm.svelte';
  import LiveCall from './LiveCall.svelte';
  import { ApiError } from '../lib/api';
  import { RING_SECONDS, agents, answerForm, answerMsg, byMsgId, callLine, countdown, dismissMsg, hurry, kindIcon, leaveAll, leavePage, levelOf, loadAgentMsgs, markRead, openInApp, optionKey, pageOrder, showMsg, stateOf, waiting, when } from '../lib/agentmsg.svelte';
  import { callOpen, livecall, loadCall } from '../lib/livecall.svelte';
  import { renderMarkdown } from '../lib/markdown';
  import { openSheet, reduced, toast, ui } from '../lib/ui.svelte';

  import { answers } from '../lib/drafts';
  const dur = (n: number) => (reduced() ? 0 : n);
  let el = $state<HTMLElement>(), curId = $state(''), busy = $state(''), err = $state('');
  const text = $derived(answers.read(curId));
  let sent = $state<{ id: string; text: string; sub: string } | null>(null);

  const order = $derived(pageOrder(agents.queue, agents.list, agents.now, agents.pinned));
  // the one on screen stays there while it is in the queue (a newer message doesn't push it away mid-answer)
  $effect(() => { if (!order.includes(untrack(() => curId)) && !sent) curId = order[0] || ''; });
  // …except by an urgent one that just arrived ("call me"), unless an answer is being typed or sent
  const urgentSeen = new Set<string>();
  $effect(() => {
    const first = byMsgId(order[0] || '');
    if (!first?.urgent || urgentSeen.has(first.id)) return;
    urgentSeen.add(first.id);
    untrack(() => { if (first.id !== curId && !text.trim() && !busy && !sent && agents.pinned !== curId) curId = first.id; });
  });
  const m = $derived(byMsgId(curId));
  // a message that opened a live call shows the call; the PC keeps an ended one for a few minutes only
  const talk = $derived(m?.live && livecall.v?.id === m.live ? livecall.v : null);
  let gone = $state('');
  $effect(() => {
    const id = m?.live;
    if (id && !talk) loadCall(id).then((e) => { if (livecall.v?.id === id || m?.live !== id) return; if (e && e.status !== 404) err = e.message; else gone = id; });
  });
  // from the call to the agent's permission question, and back to the call once that is answered
  async function openFromCall(id: string) { if (await showMsg(id)) { agents.pinned = ''; curId = id; } else err = 'That request isn’t open anymore.'; }
  const pos = $derived(order.indexOf(curId));
  const st = $derived(m ? stateOf(m, agents.now) : 'done');
  const open = $derived(!!m && waiting(m, agents.now));
  // a form's body is written for apps without forms: the page shows the agent's own text and the questions instead
  const html = $derived(m?.questions ? (m.details ? renderMarkdown(m.details) : '') : m?.body ? renderMarkdown(m.body) : '');
  const left = $derived(m && open ? countdown(m.expires, agents.now) : '');
  const ring = $derived(m && !m.live ? callLine(m, agents.now) : null);
  const ringing = $derived(!!ring);
  const kindName = $derived(!m ? '' : m.live ? 'Live call' : ring?.priority ? 'Priority call' : m.call && open ? 'Call' : m.kind === 'question' ? (m.urgent ? 'Urgent question' : 'Question') : m.kind === 'report' ? 'Report' : m.urgent ? 'Urgent' : 'Alert');

  onMount(() => {
    const from = document.activeElement as HTMLElement | null;
    const t = window.setInterval(() => { agents.now = Date.now(); }, 1000);
    agents.now = Date.now();
    // keys the page owns never reach the app behind it (its Esc would close a sheet)
    const key = (e: KeyboardEvent) => {
      if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); later(); return; }
      if (e.key === 'Tab') { trap(e); return; }
      const typing = ['INPUT', 'TEXTAREA'].includes((e.target as HTMLElement).tagName);
      if (!typing && !e.ctrlKey && !e.metaKey && !e.altKey && m && open && !busy && !m.questions && !m.live) {
        const i = optionKey(e.key, m.options);
        if (i >= 0) { e.preventDefault(); e.stopPropagation(); answer(m.options![i]); return; }
      }
      if (!typing && order.length > 1 && (e.key === 'ArrowRight' || e.key === 'ArrowLeft')) { e.preventDefault(); e.stopPropagation(); step(e.key === 'ArrowRight' ? 1 : -1); }
    };
    el?.addEventListener('keydown', key);
    return () => { clearInterval(t); el?.removeEventListener('keydown', key); if (from?.isConnected) from.focus({ preventScroll: true }); };
  });
  // a new message on screen: its first answer (or the text box, or the main button) has the focus
  $effect(() => { void curId; void !!talk; untrack(() => { err = ''; tick().then(() => (el?.querySelector<HTMLElement>('[data-first]') || el)?.focus({ preventScroll: true })); }); });

  function trap(e: KeyboardEvent) {
    const f = [...(el?.querySelectorAll<HTMLElement>('button:not(:disabled), textarea, a[href], [tabindex="0"]') || [])].filter((x) => x.offsetParent !== null);
    if (!f.length) return;
    const i = f.indexOf(document.activeElement as HTMLElement);
    if (e.shiftKey && i <= 0) { e.preventDefault(); f[f.length - 1].focus(); }
    else if (!e.shiftKey && (i < 0 || i === f.length - 1)) { e.preventDefault(); f[0].focus(); }
  }
  const step = (d: number) => { if (order.length) curId = order[(pos + d + order.length) % order.length]; };

  // done: a short confirmation, then the next message (or the page closes)
  function done(id: string, textLine: string, sub = '') {
    sent = { id, text: textLine, sub };
    window.setTimeout(() => { sent = null; leavePage(id); }, reduced() ? 700 : 1150);
  }
  async function answer(a: string) {
    const v = a.trim();
    if (!m || !v || busy) return;
    busy = a; err = '';
    const cur = m;
    try { await answerMsg(cur.id, v); done(cur.id, `Sent to ${cur.agent}`, v.length > 80 ? `${v.slice(0, 79)}…` : v); }
    catch (e) { err = (e as ApiError).status === 409 ? 'This question isn’t open anymore.' : (e as Error).message; if ((e as ApiError).status === 409 || (e as ApiError).status === 404) loadAgentMsgs(); }
    finally { busy = ''; }
  }
  async function sendForm(answers: string[]) {
    if (!m || busy) return;
    busy = 'form'; err = '';
    const cur = m;
    try { await answerForm(cur.id, answers); done(cur.id, `Sent to ${cur.agent}`, `${answers.length} answers`); }
    catch (e) { err = (e as ApiError).status === 409 ? (e as Error).message || 'This question isn’t open anymore.' : (e as Error).message; if ((e as ApiError).status === 409 || (e as ApiError).status === 404) loadAgentMsgs(); }
    finally { busy = ''; }
  }
  async function dismiss() {
    if (!m || busy) return;
    busy = 'dismiss'; err = '';
    const cur = m, was = open;
    try { await dismissMsg(cur.id); if (was) done(cur.id, 'Dismissed', `${cur.agent} knows you won’t answer`); else leavePage(cur.id); }
    catch (e) { if ((e as ApiError).status === 404) leavePage(cur.id); else err = (e as Error).message; }
    finally { busy = ''; }
  }
  // later: off the screen, kept in the inbox (an open question stays open: the agent keeps waiting)
  function later() {
    if (!m || sent) { if (!m) leaveAll(); return; }
    const cur = m;
    leavePage(cur.id);
    if (cur.live) { if (callOpen(talk)) toast(`The call with ${cur.agent} stays open on your board`); }
    else if (waiting(cur, Date.now())) toast(`Kept in the Inbox — ${cur.agent} is still waiting`);
    else if (!cur.read && cur.kind !== 'alert') markRead([cur.id]).catch(() => {});
  }
  function close() { if (m) { const cur = m; leavePage(cur.id); if (!cur.read) markRead([cur.id]).catch(() => {}); } }
  async function openNote(path: string) {
    leaveAll();
    if (ui.sheet === 'notes') { ui.sheet = ''; await tick(); }
    openSheet('notes', path);
  }
  // back to the agent's chat in its app, on this PC (PROTOCOL 42.6)
  async function openApp() {
    if (!m || busy) return;
    busy = 'app'; err = '';
    try { toast(await openInApp(m.id)); }
    catch (e) { err = (e as Error).message; }
    finally { busy = ''; }
  }
  function textKey(e: KeyboardEvent) { if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) { e.preventDefault(); answer(text); } }
  // links inside the body: notes open in Notes; tags and task boxes do nothing here
  function click(e: MouseEvent) {
    const t = e.target as HTMLElement;
    if (t.closest('input[data-task]')) { e.preventDefault(); return; }
    const a = t.closest<HTMLAnchorElement>('a.wl, a.tag');
    if (!a) return;
    e.preventDefault();
    const target = a.classList.contains('wl') ? a.dataset.path || a.dataset.target || '' : '';
    if (target) openNote(/\.[a-z0-9]{1,8}$/i.test(target) ? target : `${target}.md`);
  }
</script>

<div class="ap {m ? levelOf(m) : 'info'}" class:urgent={ringing && (ring?.priority || !m?.call)} class:calling={!!ring && !ring.priority && !!m?.call} role="dialog" aria-modal="true" aria-labelledby="ap-t" aria-describedby={html ? 'ap-b' : undefined} tabindex="-1" bind:this={el} transition:fade={{ duration: dur(180) }}>
  <div class="top">
    {#if order.length > 1}
      <div class="pager" role="group" aria-label="Messages">
        <button type="button" class="ib sm press" onclick={() => step(-1)} aria-label="Previous message" title="Previous · ←"><Icon name="chevron_left" size={16} /></button>
        <span aria-live="polite">{pos + 1} of {order.length}</span>
        <button type="button" class="ib sm press" onclick={() => step(1)} aria-label="Next message" title="Next · →"><Icon name="chevron_right" size={16} /></button>
      </div>
    {/if}
    <span class="grow"></span>
    <button type="button" class="btn sm ghost press" onclick={later} title={m?.live ? 'Back to Orbithread · Esc' : 'Put it in the Inbox · Esc'}>{open && !m?.live ? 'Later' : 'Close'}<kbd>Esc</kbd></button>
  </div>

  <div class="scroll">
    {#if m}
      {#key m.id}
        <article class="card" in:fly={{ y: 14, duration: dur(260), opacity: 0 }}>
          {#if !talk}<!-- a live call has a header of its own -->
          <header class="who">
            <span class="av"><Icon name={kindIcon(m)} size={20} /></span>
            <div class="grow">
              <b>{m.agent}</b>
              <small>{m.device ? `on ${m.device} · ` : ''}<time datetime={m.created}>{when(m.created, agents.now)}</time></small>
            </div>
            <span class="kind">{kindName}</span>
          </header>
          {/if}

          {#if m.live}
            {#if talk}{#key talk.id}<LiveCall call={talk} full onmsg={openFromCall} />{/key}
            {:else}
              <h1 id="ap-t">{gone === m.live ? 'This live call is over' : 'Opening the call…'}</h1>
              {#if gone === m.live}<p class="res"><Icon name="call_end" size={16} /><span>Orbithread doesn’t keep what was said.</span></p>{/if}
            {/if}
          {:else}
          {#if ring}
            <p class="ring" class:prio={ring.priority} role="status"><span class="pulse" aria-hidden="true"><i></i><i></i><Icon name="call" size={14} /></span><span><b>{ring.title}{ring.priority ? ' — breaks through Do Not Disturb' : '.'}</b> {ring.priority ? `Your phones ring at full volume for ${RING_SECONDS} seconds.` : ring.text}</span></p>
          {/if}

          <h1 id="ap-t">{m.title}</h1>
          {#if m.callReason}<p class="why"><Icon name="call" size={14} /><span><b>Why {m.agent} called:</b> {m.callReason}</span></p>{/if}
          <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
          {#if html}<div class="md" id="ap-b" onclick={click}>{@html html}</div>{/if}

          {#if m.kind === 'question' && open && m.questions}
            <AgentForm id={m.id} questions={m.questions} agent={m.agent} busy={busy === 'form'} onsend={sendForm} />
          {:else if m.kind === 'question' && open}
            <div class="ans">
              {#if m.options?.length}
                <div class="opts" class:two={m.options.length === 2} role="group" aria-label="Answers">
                  {#each m.options as o, i (o)}
                    <button type="button" class="opt press" data-first={i === 0 ? '' : undefined} disabled={!!busy} onclick={() => answer(o)} aria-keyshortcuts={String(i + 1)}>
                      <kbd>{i + 1}</kbd><span>{o}</span>{#if busy === o}<span class="spin"></span>{/if}
                    </button>
                  {/each}
                </div>
              {/if}
              {#if m.allowText}
                <form class="say" onsubmit={(e) => { e.preventDefault(); answer(text); }}>
                  <textarea class="input" rows="1" value={text} oninput={e=>answers.write(curId,e.currentTarget.value)} onkeydown={textKey} data-first={m.options?.length ? undefined : ''} disabled={!!busy} maxlength="4000"
                    placeholder={m.options?.length ? 'Or type your own answer…' : `Answer ${m.agent}…`} aria-label="Your answer"></textarea>
                  <button type="submit" class="btn primary press" disabled={!text.trim() || !!busy}>{#if busy && busy === text}<span class="spin"></span>{:else}<Icon name="send" size={15} />{/if}Send</button>
                </form>
                <p class="hint keys"><kbd>Enter</kbd> sends · <kbd>Shift</kbd> <kbd>Enter</kbd> new line</p>
              {/if}
            </div>
          {:else if m.kind === 'question' && st === 'answered' && m.questions}
            <div class="res answered"><Icon name="check_circle" size={16} />
              <div>Answered{m.answeredBy ? ` on ${m.answeredBy}` : ''}:
                <ol class="fa">{#each m.questions as q, i (i)}<li>{q.question} <b>{m.answers?.[i] ? `“${m.answers[i]}”` : 'not answered'}</b></li>{/each}</ol></div>
            </div>
          {:else if m.kind === 'question'}
            <p class="res {st}"><Icon name={st === 'answered' ? 'check_circle' : st === 'expired' ? 'clock' : 'close'} size={16} />
              {#if st === 'answered'}<span>Answered{m.answeredBy ? ` on ${m.answeredBy}` : ''}: <b>“{m.answer}”</b></span>
              {:else if st === 'expired'}<span>This question expired — {m.agent} stopped waiting.</span>
              {:else}<span>Dismissed{m.answeredBy ? ` on ${m.answeredBy}` : ''}.</span>{/if}
            </p>
          {/if}
          {/if}

          {#if err}<p class="err" role="alert">{err}</p>{/if}

          <footer class="foot">
            {#if m.kind === 'question' && open && !m.live}
              {#if left}<span class="left" class:hurry={hurry(m.expires, agents.now)} title="After that the agent stops waiting"><Icon name="clock" size={14} /><span>Expires in <b>{left}</b></span></span>{/if}
              <span class="grow"></span>
              {#if m.open}<button type="button" class="btn ghost press" disabled={!!busy} onclick={openApp}>{#if busy === 'app'}<span class="spin"></span>{/if}{m.open.label}</button>{/if}
              <button type="button" class="btn ghost press" disabled={!!busy} onclick={dismiss}>{#if busy === 'dismiss'}<span class="spin"></span>{/if}Dismiss</button>
            {:else}
              {#if m.note}<button type="button" class="btn press" onclick={() => openNote(m.note!)}><Icon name="note" size={15} />Open in Notes</button>{/if}
              {#if m.open}<button type="button" class="btn press" disabled={!!busy} onclick={openApp}>{#if busy === 'app'}<span class="spin"></span>{/if}{m.open.label}</button>{/if}
              <span class="grow"></span>
              {#if m.kind === 'alert' && (!m.read || m.urgent)}
                <button type="button" class="btn primary press" data-first disabled={!!busy} onclick={dismiss}>{#if busy === 'dismiss'}<span class="spin"></span>{:else}<Icon name="check" size={15} />{/if}Got it</button>
              {:else}
                <button type="button" class="btn primary press" data-first onclick={close}>Close</button>
              {/if}
            {/if}
          </footer>
        </article>
      {/key}
    {/if}
  </div>

  {#if sent}
    <div class="sent" role="status" transition:fade={{ duration: dur(140) }}>
      <span class="tick" in:scale={{ start: 0.6, duration: dur(320), opacity: 0 }}><Icon name="check" size={30} stroke={2.4} /></span>
      <b>{sent.text}</b>
      {#if sent.sub}<small>{sent.sub}</small>{/if}
    </div>
  {/if}
</div>

<style>
  .ap { --c: hsl(215 85% 58%); position: fixed; inset: 0; z-index: 85; display: flex; flex-direction: column; outline: none;
    background: radial-gradient(120% 55% at 50% -8%, color-mix(in srgb, var(--c) 16%, transparent), transparent 72%) var(--bg); }
  .ap.success { --c: var(--ok); } .ap.warn, .ap.calling { --c: var(--warn); } .ap.error, .ap.urgent { --c: var(--danger); }
  .top { display: flex; align-items: center; gap: 8px; min-height: 52px; padding: 8px var(--pad); }
  .grow { flex: 1; min-width: 0; }
  .pager { display: flex; align-items: center; gap: 2px; padding: 2px; border-radius: 999px; background: var(--surface); border: 1px solid var(--line); font-size: 12.5px; color: var(--muted); }
  .pager span { padding: 0 6px; white-space: nowrap; }
  .pager .ib { border-radius: 50%; width: 28px; height: 28px; }
  .top .btn kbd { margin-left: 2px; }
  .scroll { flex: 1; min-height: 0; overflow-y: auto; padding: 0 var(--pad) 40px; display: flex; flex-direction: column; scrollbar-width: thin; }
  .card { width: 100%; max-width: 680px; margin: auto; padding: 8px 0 24px; display: grid; gap: 16px; }
  .who { display: flex; align-items: center; gap: 12px; }
  .av { display: grid; place-items: center; width: 40px; height: 40px; border-radius: 13px; background: color-mix(in srgb, var(--c) 16%, var(--surface)); color: color-mix(in srgb, var(--c) 78%, var(--text)); flex: none; }
  .who b { display: block; font-weight: 600; font-size: 14.5px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .who small { display: block; color: var(--muted); font-size: var(--fs-meta); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .kind { padding: 3px 10px; border-radius: 999px; font-size: 12px; font-weight: 600; letter-spacing: .02em; background: color-mix(in srgb, var(--c) 14%, var(--surface)); color: color-mix(in srgb, var(--c) 72%, var(--text)); flex: none; }
  .ring { display: flex; align-items: center; gap: 12px; padding: 10px 14px; border-radius: 14px; background: color-mix(in srgb, var(--danger) 9%, var(--surface)); border: 1px solid color-mix(in srgb, var(--danger) 30%, var(--line)); font-size: 13px; color: var(--muted); }
  .ring b { color: var(--text); font-weight: 600; }
  .ring.prio { background: color-mix(in srgb, var(--danger) 20%, var(--surface)); border: 1.5px solid var(--danger); color: var(--text); }
  .ring.prio b { color: color-mix(in srgb, var(--danger) 80%, var(--text)); font-weight: 680; }
  .ring:not(.prio) { background: color-mix(in srgb, var(--warn) 9%, var(--surface)); border-color: color-mix(in srgb, var(--warn) 32%, var(--line)); }
  .ring:not(.prio) .pulse { background: var(--warn); color: var(--bg); }
  .ring:not(.prio) .pulse i { border-color: var(--warn); }
  .why { display: flex; gap: 9px; align-items: flex-start; margin-top: -6px; font-size: 14.5px; line-height: 1.5; color: var(--muted); overflow-wrap: anywhere; }
  .why :global(svg) { margin-top: 4px; color: var(--c); }
  .why b { color: var(--text); font-weight: 600; }
  .pulse { margin: 2px 4px; position: relative; display: grid; place-items: center; width: 30px; height: 30px; border-radius: 50%; background: var(--danger); color: #fff; flex: none; }
  .pulse i { position: absolute; inset: 0; border-radius: 50%; border: 2px solid var(--danger); animation: ring 1.8s ease-out infinite; }
  .pulse i + i { animation-delay: .9s; }
  @keyframes ring { from { transform: scale(1); opacity: .7; } to { transform: scale(1.9); opacity: 0; } }
  @media (prefers-reduced-motion: reduce) { .pulse i { animation: none; opacity: 0; } }
  h1 { font-size: clamp(24px, 4.4vw, 34px); line-height: 1.18; font-weight: 680; letter-spacing: -.022em; text-wrap: balance; overflow-wrap: anywhere; }
  .md { max-height: none; }
  .ans { display: grid; gap: 10px; margin-top: 4px; }
  .opts { display: grid; gap: 8px; }
  @media (min-width: 560px) { .opts.two { grid-template-columns: 1fr 1fr; } }
  .opt { display: flex; align-items: center; gap: 12px; min-height: 52px; padding: 10px 16px 10px 12px; border-radius: 14px; background: var(--surface); border: 1px solid var(--line); color: var(--text); font-weight: 550; font-size: 15px; text-align: left;
    transition: transform var(--dur-snappy) var(--ease-snappy), background-color 120ms ease-out, border-color 120ms ease-out; }
  .opt:hover:not(:disabled), .opt:focus-visible { background: color-mix(in srgb, var(--c) 9%, var(--surface)); border-color: color-mix(in srgb, var(--c) 55%, var(--line)); }
  .opt:disabled { opacity: .55; }
  .opt span:not(.spin) { flex: 1; min-width: 0; overflow-wrap: anywhere; }
  .opt kbd { min-width: 22px; line-height: 20px; font-size: 12px; }
  .say { display: flex; gap: 8px; align-items: flex-end; }
  .say textarea { flex: 1; min-height: 44px; max-height: 30vh; field-sizing: content; padding: 11px 14px; border-radius: 14px; background: var(--surface); font-size: 15px; }
  .say .btn { min-height: 44px; border-radius: 14px; }
  .keys { margin-top: -4px; }
  .res { display: flex; align-items: flex-start; gap: 10px; padding: 12px 14px; border-radius: 14px; background: var(--surface); border: 1px solid var(--line); font-size: 14px; color: var(--muted); overflow-wrap: anywhere; }
  .res :global(svg) { margin-top: 2px; }
  .res b { color: var(--text); font-weight: 600; }
  .res.answered :global(svg) { color: var(--live); }
  .fa { margin: 6px 0 0; padding-left: 20px; display: grid; gap: 4px; }
  .foot { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; margin-top: 4px; padding-top: 16px; border-top: 1px solid var(--line); }
  .left { display: inline-flex; align-items: center; gap: 7px; color: var(--muted); font-size: 13px; }
  .left b { color: var(--text); font-weight: 600; font-variant-numeric: tabular-nums; }
  .left.hurry, .left.hurry b { color: var(--danger); }
  .sent { position: absolute; inset: 0; z-index: 2; display: grid; place-content: center; justify-items: center; gap: 8px; padding: 24px; text-align: center; background: color-mix(in srgb, var(--bg) 88%, transparent); backdrop-filter: blur(8px); }
  .tick { display: grid; place-items: center; width: 64px; height: 64px; margin-bottom: 8px; border-radius: 50%; background: var(--live); color: var(--bg); }
  .sent b { font-size: 20px; font-weight: 650; letter-spacing: -.01em; }
  .sent small { color: var(--muted); font-size: 13.5px; max-width: 420px; overflow-wrap: anywhere; }
</style>
