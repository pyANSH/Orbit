<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // A question form (PROTOCOL 67): an agent's open questions one below another, each with its own buttons and, where
  // allowed, a typed answer; one Send sends every answer together. A button picks (another click unpicks); typing
  // replaces the picked button. Send waits until every question has an answer, so the agent never gets half a form.
  import { forms } from '../lib/drafts';
  import Icon from './Icon.svelte';
  import { formReady, type AgentQuestion } from '../lib/agentmsg.svelte';
  import { renderMarkdown } from '../lib/markdown';

  let { id, questions, agent, busy = false, onsend }: { id:string; questions: AgentQuestion[]; agent: string; busy?: boolean; onsend: (answers: string[]) => void } = $props();
  const picked = $derived(forms.get(id)?.picked || []);
  const typed = $derived(forms.get(id)?.typed || []);
  function update(i:number, choice:string, text:string) {
    const next = {picked:[...picked],typed:[...typed]};
    next.picked[i] = choice;
    next.typed[i] = text;
    forms.set(id,next);
  }
  const answers = $derived(questions.map((_, i) => (typed[i] || '').trim() || picked[i] || ''));
  const ready = $derived(formReady(questions, answers));
  const missing = $derived(answers.filter((a) => !a).length);

  function pick(i: number, o: string) { update(i,picked[i] === o ? '' : o,''); }
  function type(i: number, v: string) { update(i,v.trim() ? '' : picked[i],v); }
  function send(e: SubmitEvent) { e.preventDefault(); if (ready && !busy) onsend(answers); }
  // Ctrl/⌘ Enter sends from any text box; Enter alone is a new line (several boxes: Enter shouldn't send half-typed ones)
  function key(e: KeyboardEvent) { if (e.key === 'Enter' && (e.ctrlKey || e.metaKey) && !e.isComposing) { e.preventDefault(); if (ready && !busy) onsend(answers); } }
</script>

<form class="form" onsubmit={send} aria-label="Answer all questions">
  <ol>
    {#each questions as q, i (i)}
      <li class:done={!!answers[i]}>
        <p class="q" id="fq-{i}"><span class="n">{i + 1}</span><b>{q.question}</b></p>
        {#if q.details}<div class="md small">{@html renderMarkdown(q.details)}</div>{/if}
        {#if q.options.length}
          <div class="opts" role="group" aria-labelledby="fq-{i}">
            {#each q.options as o, j (o)}
              <button type="button" class="opt press" aria-pressed={picked[i] === o} data-first={i === 0 && j === 0 ? '' : undefined} disabled={busy} onclick={() => pick(i, o)}>
                {#if picked[i] === o}<Icon name="check" size={14} />{/if}<span>{o}</span>
              </button>
            {/each}
          </div>
        {/if}
        {#if q.allowText}
          <textarea class="input" rows="1" value={typed[i] || ''} oninput={(e) => type(i, e.currentTarget.value)} onkeydown={key} disabled={busy} maxlength="4000"
            data-first={i === 0 && !q.options.length ? '' : undefined} aria-labelledby="fq-{i}"
            placeholder={q.options.length ? 'Or type your own answer…' : `Answer ${agent}…`}></textarea>
        {/if}
      </li>
    {/each}
  </ol>
  <div class="send">
    <small>{missing ? `${missing} of ${questions.length} still to answer` : 'All answered'} · <kbd>Ctrl</kbd> <kbd>Enter</kbd> sends</small>
    <button type="submit" class="btn primary press" disabled={!ready || busy}>{#if busy}<span class="spin"></span>{:else}<Icon name="send" size={15} />{/if}Send {questions.length} answers</button>
  </div>
</form>

<style>
  .form { display: grid; gap: 14px; margin-top: 4px; }
  ol { list-style: none; display: grid; gap: 12px; padding: 0; margin: 0; }
  li { display: grid; gap: 8px; padding: 14px; border-radius: 16px; background: color-mix(in srgb, var(--surface) 60%, transparent); border: 1px solid var(--line); }
  li.done { border-color: color-mix(in srgb, var(--live) 40%, var(--line)); }
  .q { display: flex; align-items: baseline; gap: 10px; font-size: 16px; line-height: 1.35; overflow-wrap: anywhere; }
  .q b { font-weight: 620; }
  .n { display: inline-grid; place-items: center; min-width: 22px; height: 22px; border-radius: 50%; font-size: 12px; font-weight: 650; background: color-mix(in srgb, var(--c) 16%, var(--surface)); color: color-mix(in srgb, var(--c) 78%, var(--text)); flex: none; }
  li.done .n { background: var(--live); color: var(--bg); }
  .small { font-size: 13.5px; color: var(--muted); }
  .opts { display: flex; flex-wrap: wrap; gap: 8px; }
  .opt { display: inline-flex; align-items: center; gap: 6px; min-height: 40px; padding: 8px 14px; border-radius: 12px; background: var(--surface); border: 1px solid var(--line); color: var(--text); font-weight: 550; font-size: 14.5px; text-align: left;
    transition: transform var(--dur-snappy) var(--ease-snappy), background-color 120ms ease-out, border-color 120ms ease-out; }
  .opt span { overflow-wrap: anywhere; }
  .opt:hover:not(:disabled), .opt:focus-visible { border-color: color-mix(in srgb, var(--c) 55%, var(--line)); }
  .opt[aria-pressed='true'] { background: color-mix(in srgb, var(--c) 16%, var(--surface)); border-color: var(--c); }
  .opt:disabled { opacity: .55; }
  textarea { min-height: 40px; max-height: 24vh; field-sizing: content; padding: 9px 12px; border-radius: 12px; background: var(--surface); font-size: 14.5px; }
  .send { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; justify-content: flex-end; }
  .send small { flex: 1; min-width: 0; color: var(--muted); font-size: 12.5px; }
  .send .btn { min-height: 44px; border-radius: 14px; }
</style>
