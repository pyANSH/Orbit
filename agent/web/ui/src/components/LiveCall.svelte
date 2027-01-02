<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // A live call with an agent: who and about what, its state in words, the transcript, what the agent does now, the
  // answers its newest line offers, and a text box that works at any time, also while a phone holds the voice. A
  // card on the board and in the Inbox; `full` on the message's own page. No microphone here. Lines are plain text.
  // A permission question of the agent opens its own page: nothing said in a call answers it.
  import { tick, untrack } from 'svelte';
  import Icon from './Icon.svelte';
  import { showMsg } from '../lib/agentmsg.svelte';
  import { answers } from '../lib/drafts';
  import { MAX_LINE, afterSent, callOpen, doingLine, endCall, joinCall, openOptions, sendLine, stateLine, type LiveCallView } from '../lib/livecall.svelte';

  let { call, full = false, mask = false, onclose, onmsg = (id) => void showMsg(id) }:
    { call: LiveCallView; full?: boolean; mask?: boolean; onclose?: () => void; onmsg?: (id: string) => void } = $props();
  const open = $derived(callOpen(call));
  const key = $derived(call.msg || call.id); // the card and the page share one draft
  const text = $derived(answers.read(key));
  const offer = $derived(openOptions(call));
  const doing = $derived(open && call.state !== 'ringing' ? doingLine(call.doing) : '');
  let busy = $state(''), err = $state('');
  let log = $state<HTMLElement>(), follow = $state(true);

  // the newest line stays in view, unless the reader scrolled up
  $effect(() => {
    void call.last; void call.lines.length;
    if (untrack(() => follow)) tick().then(bottom);
  });
  function bottom() { if (log) log.scrollTop = log.scrollHeight; }
  function scrolled() { if (log) follow = log.scrollHeight - log.scrollTop - log.clientHeight < 32; }
  function newest() { follow = true; bottom(); }

  async function act(what: string, go: () => Promise<unknown>) {
    if (busy) return false;
    busy = what; err = '';
    try { await go(); return true; }
    catch (e) { err = (e as Error).message; return false; }
    finally { busy = ''; }
  }
  async function send() {
    const t = text, line = t.trim(), k = key;
    if (!line) return;
    if (await act('send', () => sendLine(call.id, line))) { answers.write(k, afterSent(answers.read(k), t)); newest(); }
  }
  const choose = (seq: number, o: string) => act(`o${o}`, () => sendLine(call.id, o, `option ${seq}`)).then((ok) => { if (ok) newest(); });
  function keydown(e: KeyboardEvent) { if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) { e.preventDefault(); send(); } }
</script>

<section class="lc s-{call.state}" class:full aria-label={`Live call with ${call.agent}`}>
  <header>
    <span class="av"><Icon name={open ? 'call' : 'call_end'} size={18} /></span>
    <div class="who">
      <b><span>{call.agent}{#if call.topic && !mask && !full}<span class="topic">{` · ${call.topic}`}</span>{/if}</span></b>
      <small role="status">{stateLine(call)}{call.device && !mask ? ` · on ${call.device}` : ''}{call.project && !mask ? ` · ${call.project}` : ''}</small>
    </div>
    <div class="acts">
    {#if !open}
      {#if onclose}<button type="button" class="btn sm press" onclick={onclose}>Close</button>{/if}
    {:else}
      {#if call.state === 'ringing' && !mask}<button type="button" class="btn sm primary press" disabled={!!busy} onclick={() => act('join', () => joinCall(call.id))} title="Your phone stops ringing. You type here.">Answer here</button>{/if}
      {#if !full && call.msg}<button type="button" class={mask ? 'btn sm press' : 'ib sm press'} aria-label="Open the call" title="Open the call" onclick={() => onmsg(call.msg)}>{#if mask}Open{:else}<Icon name="expand" size={15} />{/if}</button>{/if}
      <button type="button" class="btn sm danger press" disabled={!!busy} onclick={() => act('end', () => endCall(call.id))}><Icon name="call_end" size={15} />{call.state === 'ringing' ? 'Decline' : 'End'}</button>
    {/if}
    </div>
  </header>

  {#if !mask}
    {#if full}<h1 id="ap-t">{call.topic || `A call with ${call.agent}`}</h1>{/if}
    {#if call.reason && call.state === 'ringing'}<p class="why">{call.reason}</p>{/if}
    <div class="logbox">
      <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
      <div class="log" role="log" aria-live="polite" aria-label="Transcript" tabindex="0" bind:this={log} onscroll={scrolled}>
        {#each call.lines as l (l.seq)}
          <div class="line {l.from}" data-seq={l.seq}>
            <small>{l.from === 'agent' ? call.agent : 'You'}{l.by ? ` on ${l.by}` : ''}{l.spoken ? ', spoken' : ''}{l.from === 'user' && !l.heard && open ? ' · not read yet' : ''}</small>
            <p dir="auto">{l.text}</p>
          </div>
        {:else}<p class="none">Nothing said yet.</p>{/each}
      </div>
      {#if !follow}<button type="button" class="btn sm down press" onclick={newest}><Icon name="chevron_down" size={14} />Newest</button>{/if}
    </div>
    {#if doing}<p class="doing {call.doing?.state}"><span class="dot" aria-hidden="true"></span><span>{doing}</span></p>{/if}
    {#if open && call.pending}
      {@const p = call.pending}
      <button type="button" class="tap press" onclick={() => onmsg(p.id)}><Icon name="lock" size={16} /><span><b>Needs your tap</b><small>{p.title || 'A permission request'}</small></span><Icon name="chevron_right" size={16} /></button>
    {/if}
    {#if open}
      {#if offer}
        <div class="opts" role="group" aria-label="Answers">
          {#each offer.options as o (o)}<button type="button" class="btn sm press" disabled={!!busy} onclick={() => choose(offer.seq, o)}>{o}</button>{/each}
        </div>
      {/if}
      <form onsubmit={(e) => { e.preventDefault(); send(); }}>
        <textarea class="input" rows="1" value={text} oninput={(e) => answers.write(key, e.currentTarget.value)} onkeydown={keydown} maxlength={MAX_LINE} data-first={full ? '' : undefined}
          placeholder={`Say something to ${call.agent}…`} aria-label={`Say something to ${call.agent}`}></textarea>
        <button type="submit" class="btn primary press" disabled={!text.trim() || !!busy} aria-label="Send">{#if busy === 'send'}<span class="spin"></span>{:else}<Icon name="send" size={15} />{/if}</button>
      </form>
      {#if full}<p class="hint"><kbd>Enter</kbd> sends · <kbd>Shift</kbd> <kbd>Enter</kbd> new line · nothing you say here approves a permission request</p>{/if}
    {/if}
  {/if}
  {#if err}<p class="err" role="alert">{err}</p>{/if}
</section>

<style>
  .lc { --c: var(--live); display: grid; grid-template-columns: minmax(0, 1fr); gap: 10px; padding: 12px; border-radius: var(--r-card); background: var(--surface); border: 1px solid color-mix(in srgb, var(--c) 40%, var(--line)); }
  .s-ringing { --c: var(--warn); } .s-ended { --c: var(--muted); }
  .full { gap: 16px; padding: 0; border: 0; background: none; }
  header { display: flex; flex-wrap: wrap; align-items: center; gap: 8px; }
  .av { display: grid; place-items: center; width: 36px; height: 36px; border-radius: 50%; flex: none; background: color-mix(in srgb, var(--c) 18%, var(--raised)); color: color-mix(in srgb, var(--c) 78%, var(--text)); }
  .acts { display: flex; align-items: center; gap: 8px; margin-left: auto; }
  .who { flex: 1 1 160px; min-width: 0; display: grid; gap: 1px; }
  .who b { font-weight: 600; overflow-wrap: anywhere; display: -webkit-box; -webkit-box-orient: vertical; -webkit-line-clamp: 2; line-clamp: 2; overflow: hidden; }
  .topic { font-weight: 400; }
  small { color: var(--muted); font-size: var(--fs-meta); overflow-wrap: anywhere; }
  h1 { font-size: clamp(22px, 4vw, 30px); line-height: 1.2; font-weight: 680; letter-spacing: -.02em; overflow-wrap: anywhere; }
  .why { font-size: 13.5px; color: var(--muted); overflow-wrap: anywhere; }
  .logbox { position: relative; min-width: 0; }
  .log { display: flex; flex-direction: column; gap: 8px; max-height: 220px; padding: 10px; border-radius: 12px; background: var(--bg); overflow-y: auto; scrollbar-width: thin; overscroll-behavior: contain; }
  .full .log { max-height: none; height: min(46dvh, 520px); }
  .log:focus-visible { outline-offset: -2px; }
  .line { max-width: 86%; display: grid; gap: 2px; align-self: flex-start; }
  .line p { width: fit-content; padding: 7px 11px; border-radius: 12px; background: var(--raised); white-space: pre-wrap; overflow-wrap: anywhere; line-height: 1.45; }
  .line.user { align-self: flex-end; justify-items: end; }
  .line.user p { background: color-mix(in srgb, var(--live) 18%, var(--raised)); }
  .none { color: var(--muted); font-size: 13px; }
  .down { position: absolute; right: 12px; bottom: 10px; box-shadow: 0 4px 14px -6px #000; }
  .doing { display: flex; align-items: center; gap: 8px; min-width: 0; font-size: 12.5px; color: var(--muted); }
  .doing span:last-child { min-width: 0; overflow: hidden; white-space: nowrap; text-overflow: ellipsis; }
  .dot { width: 8px; height: 8px; border-radius: 50%; flex: none; background: var(--faint); }
  .working .dot { background: var(--live); animation: pulse 1.6s ease-in-out infinite; }
  .needs .dot { background: var(--warn); }
  @keyframes pulse { 50% { opacity: .35; } }
  @media (prefers-reduced-motion: reduce) { .working .dot { animation: none; } }
  .tap { display: flex; align-items: center; gap: 10px; width: 100%; padding: 9px 12px; border-radius: 12px; text-align: left; background: color-mix(in srgb, var(--warn) 16%, var(--raised)); color: var(--text); }
  .tap span { flex: 1; min-width: 0; display: grid; }
  .tap b { font-size: 13.5px; font-weight: 600; }
  .opts { display: flex; flex-wrap: wrap; gap: 6px; }
  .opts .btn { min-width: 0; max-width: 100%; white-space: normal; padding-block: 5px; text-align: left; overflow-wrap: anywhere; }
  form { display: flex; align-items: flex-end; gap: 8px; }
  textarea { flex: 1; min-width: 0; max-height: 24vh; field-sizing: content; }
  .err { color: var(--danger); font-size: 13px; overflow-wrap: anywhere; }
</style>
