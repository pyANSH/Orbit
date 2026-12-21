<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // One agent session, in the Agent inbox's drawer (docs/PROTOCOL.md 62): what it is doing, the files it changed with
  // their diffs, its output and replies, and a box to write to it. Every message shows where it really is: waiting,
  // handed over, delivered (the session said so) or failed.
  import { onMount } from 'svelte';
  import Icon from './Icon.svelte';
  import { ApiError } from '../lib/api';
  import { agents, sessionLabel, talkNews, when } from '../lib/agentmsg.svelte';
  import { MAX_PROMPT, canStop, cutText, diffLines, filesChanged, hiddenText, loadView, promptLabel, sendPrompt, stopPrompt, type SessionView } from '../lib/agentsession';
  import { openSheet, toast } from '../lib/ui.svelte';

  let { id, onback }: { id: string; onback: () => void } = $props();
  let v = $state<SessionView | null>(null), gone = $state(''), text = $state(''), busy = $state(false);
  let shown = $state<Record<string, boolean>>({});
  let timer: number | undefined, loading = false, again = false;

  async function load() {
    if (loading) { again = true; return; }
    loading = true;
    try { v = await loadView(id); gone = v ? '' : 'This session can’t be shown.'; }
    catch (e) { if (!v || (e as ApiError).status === 404) gone = (e as ApiError).status === 404 ? 'This session isn’t there any more.' : (e as Error).message; }
    finally { loading = false; if (again) { again = false; soon(); } }
  }
  function soon() { clearTimeout(timer); timer = window.setTimeout(load, 250); }
  $effect(() => { if (talkNews.n && talkNews.id === id) soon(); });
  onMount(() => { load(); const t = window.setInterval(() => { if (!document.hidden) load(); }, 10000); return () => { clearInterval(t); clearTimeout(timer); }; });

  const files = $derived(v ? filesChanged(v.items) : []);
  const talk = $derived(v?.items.filter((i) => i.kind !== 'diff').toReversed() ?? []);
  const left = $derived(MAX_PROMPT - [...text.trim()].length);

  async function send() {
    const t = text.trim();
    if (!t || busy || !v?.talk.can || left < 0) return;
    busy = true;
    try { await sendPrompt(id, t, v.talk.how === 'resume'); text = ''; }
    catch (e) { toast((e as Error).message, { error: true }); }
    finally { busy = false; load(); }
  }
  const stop = (p: string) => stopPrompt(p).catch((e) => toast((e as Error).message, { error: true })).finally(load);
  function key(e: KeyboardEvent) { if (e.key === 'Enter' && (e.ctrlKey || e.metaKey) && !e.isComposing) { e.preventDefault(); send(); } }
</script>

<div class="head">
  <button type="button" class="ib sm press" onclick={onback} aria-label="Back to the Agent inbox" title="Back"><Icon name="chevron_left" size={16} /></button>
  <span class="grow"><b>{v?.session.agent ?? 'Session'}</b>{#if v?.session.project}{' · '}{v.session.project}{/if}</span>
  {#if v}{@const l = sessionLabel(v.session)}<span class="sc {l.tone}">{l.text}</span>{/if}
</div>
<div class="body">
  {#if gone}<p class="hint">{gone}</p>
  {:else if !v}<p class="hint">Loading…</p>
  {:else}
    {#if v.session.detail}<p class="detail">{v.session.detail}</p>{/if}

    {#if v.prompts.length}
      <h3>Your messages</h3>
      <ul class="msgs" aria-live="polite">
        {#each v.prompts.toReversed() as p (p.id)}
          {@const l = promptLabel(p)}
          <li>
            <p class="msg">{p.text}</p>
            <span class="meta"><span class="sc {l.tone}">{l.text}</span><small>{p.by} · {when(p.created, agents.now)}</small>
              {#if canStop(p)}<button type="button" class="btn sm press" onclick={() => stop(p.id)}>{canStop(p)}</button>{/if}</span>
            {#if p.reason}<small class="why">{p.reason}</small>{/if}
          </li>
        {/each}
      </ul>
    {/if}

    {#if v.content}
      <h3>Files changed</h3>
      {#if !files.length}<p class="hint">None yet.</p>{/if}
      <ul>
        {#each files as f (f.file)}
          <li class="card">
            <button type="button" class="open" aria-expanded={!!shown[f.file]} onclick={() => (shown[f.file] = !shown[f.file])}>
              <span class="grow mono">{f.file || 'A file'}</span>
              {#if f.created}<small>New</small>{/if}<small class="add">+{f.added}</small><small class="del">−{f.removed}</small>
              <span class="chev" class:on={shown[f.file]}><Icon name="chevron_down" size={13} /></span>
            </button>
            {#if shown[f.file]}
              {#each f.changes as c (c.id)}
                {#if c.hidden}<p class="hint">{hiddenText(c)}</p>
                {:else}<pre class="diff">{#each diffLines(c.text) as d}<span class={d.kind}>{d.text || ' '}</span>{/each}</pre>{/if}
                {#if c.cut}<small class="why">{cutText(c.cut)}</small>{/if}
              {/each}
            {/if}
          </li>
        {/each}
      </ul>
      <h3>Output and replies</h3>
      {#if !talk.length}<p class="hint">None yet.</p>{/if}
      <ul>
        {#each talk as i (i.id)}
          <li class="card">
            <button type="button" class="open" aria-expanded={shown[i.id] ?? i.kind === 'reply'} onclick={() => (shown[i.id] = !(shown[i.id] ?? i.kind === 'reply'))}>
              <span class="grow" class:mono={i.kind === 'output'}>{i.kind === 'reply' ? 'Reply' : i.title || i.tool}</span>
              {#if i.failed}<small class="del">Failed</small>{/if}<small>{when(i.at, agents.now)}</small>
              <span class="chev" class:on={shown[i.id] ?? i.kind === 'reply'}><Icon name="chevron_down" size={13} /></span>
            </button>
            {#if shown[i.id] ?? i.kind === 'reply'}
              {#if i.hidden}<p class="hint">{hiddenText(i)}</p>
              {:else if i.text}<pre class:reply={i.kind === 'reply'}>{i.text}</pre>
              {:else}<p class="hint">No output.</p>{/if}
              {#if i.cut}<small class="why">{cutText(i.cut)}</small>{/if}
            {/if}
          </li>
        {/each}
      </ul>
    {:else}
      <p class="hint">Code changes and output are off. <button type="button" class="link" onclick={() => { agents.inbox = false; openSheet('settings', 'n-content'); }}>Turn them on in Settings</button></p>
    {/if}

    <h3>Steps</h3>
    {#if !v.session.steps.length}<p class="hint">None yet.</p>{/if}
    <ol class="steps">
      {#each v.session.steps.toReversed() as st}
        <li class:you={st.kind === 'prompt'}><span class="sl"><b>{st.kind === 'prompt' ? 'You:' : st.tool || 'Tool'}</b> {st.text}</span>{#if st.at}<time datetime={st.at}>{when(st.at, agents.now)}</time>{/if}</li>
      {/each}
    </ol>
  {/if}
</div>
{#if v && !gone}
  <div class="send">
    {#if v.talk.text}<small class="note">{v.talk.text}</small>{/if}
    {#if v.talk.can}
      <div class="box">
        <textarea class="input" rows="2" bind:value={text} onkeydown={key} placeholder={v.talk.how === 'resume' && v.ended ? 'Continue this session…' : 'Write to this session…'} aria-label="Message to {v.session.agent}"></textarea>
        <button type="button" class="btn sm primary press" disabled={busy || !text.trim() || left < 0} onclick={send} title="Ctrl+Enter">Send</button>
      </div>
      {#if left < 500}<small class="note" class:del={left < 0}>{left < 0 ? `${-left} characters too long` : `${left} characters left`}</small>{/if}
    {/if}
  </div>
{/if}

<style>
  .head { display: flex; align-items: center; gap: 8px; padding: 2px 12px 10px; font-size: 13.5px; }
  .grow { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .body { flex: 1; overflow: auto; padding: 0 12px 16px; scrollbar-width: thin; }
  h3 { font-size: 12px; font-weight: 600; color: var(--muted); text-transform: uppercase; letter-spacing: .04em; padding: 14px 4px 6px; }
  .detail { padding: 0 4px; font-size: 13px; overflow-wrap: anywhere; }
  .hint { padding: 2px 4px; font-size: 12.5px; color: var(--muted); }
  .link { color: var(--text); text-decoration: underline; font-size: inherit; }
  ul, ol { list-style: none; padding: 0; margin: 0; display: grid; gap: 6px; }
  li { min-width: 0; }
  .card, .msgs li { border-radius: 14px; background: var(--raised); }
  .msgs li { padding: 10px 12px; display: grid; gap: 6px; }
  .msg { font-size: 13px; white-space: pre-wrap; overflow-wrap: anywhere; max-height: 160px; overflow: auto; }
  .meta { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
  small { font-size: 11.5px; color: var(--muted); }
  .why { display: block; }
  .card > .why, .card > .hint { padding: 0 12px 10px; }
  .open { display: flex; align-items: center; gap: 8px; width: 100%; padding: 10px 12px; font-size: 12.5px; text-align: left; border-radius: 14px; }
  .mono, pre { font: 11.5px/1.5 ui-monospace, 'Cascadia Mono', Consolas, monospace; }
  pre { margin: 0 8px 8px; padding: 8px; border-radius: 8px; background: var(--surface); overflow: auto; max-height: 320px; scrollbar-width: thin; }
  .reply { font: 13px/1.5 inherit; font-family: inherit; white-space: pre-wrap; overflow-wrap: anywhere; }
  .diff span { display: block; min-width: max-content; }
  .diff .add { background: color-mix(in srgb, var(--ok) 14%, transparent); }
  .diff .del { background: color-mix(in srgb, var(--danger) 13%, transparent); }
  .diff .hunk { color: var(--muted); }
  small.add { color: color-mix(in srgb, var(--ok) 62%, var(--text)); }
  small.del { color: color-mix(in srgb, var(--danger) 70%, var(--text)); }
  .chev { display: inline-grid; transition: transform .18s; }
  .chev.on { transform: rotate(180deg); }
  .steps li { display: flex; gap: 8px; align-items: baseline; padding: 0 4px; font-size: 12px; color: var(--muted); }
  .steps .you { color: var(--text); }
  .sl { flex: 1; min-width: 0; overflow: hidden; white-space: nowrap; text-overflow: ellipsis; }
  .sl b { color: var(--text); font-weight: 600; }
  time { color: var(--faint); font-size: 11px; flex: none; }
  .send { padding: 10px 12px 12px; border-top: 1px solid var(--line); display: grid; gap: 8px; }
  .box { display: flex; gap: 8px; align-items: flex-end; }
  .box textarea { flex: 1; max-height: 180px; field-sizing: content; }
  .sc { max-width: 100%; padding: 2px 9px; border-radius: 999px; font-size: 11.5px; font-weight: 500; background: var(--surface); color: var(--muted); }
  .sc.wait { background: color-mix(in srgb, var(--warn) 18%, var(--surface)); color: color-mix(in srgb, var(--warn) 62%, var(--text)); }
  .sc.ok { background: color-mix(in srgb, var(--ok) 15%, var(--surface)); color: color-mix(in srgb, var(--ok) 62%, var(--text)); }
  .sc.error { background: color-mix(in srgb, var(--danger) 14%, var(--surface)); color: color-mix(in srgb, var(--danger) 70%, var(--text)); }
  .sc.info { background: color-mix(in srgb, hsl(215 85% 58%) 14%, var(--surface)); color: color-mix(in srgb, hsl(215 85% 50%) 65%, var(--text)); }
  @media (prefers-reduced-motion: reduce) { .chev { transition: none; } }
</style>
