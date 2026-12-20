<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Claude's answer in the palette and Quick search (lib/claudeask.svelte.ts): the question, the answer as it is written
  // (the notes' Markdown renderer, which escapes everything), and the command that continues the conversation in a
  // terminal. There is no chat window: typing another question asks it in the same conversation.
  import '../lib/md.css';
  import Icon from './Icon.svelte';
  import type { ClaudeAsk } from '../lib/claudeask.svelte';
  import { pasteWhere, turnLine } from '../lib/claudechat';
  import { renderMarkdown } from '../lib/markdown';
  import { host } from '../lib/session.svelte';
  let { a, lg = false, box = $bindable() }: { a: ClaudeAsk; lg?: boolean; box?: HTMLElement } = $props();

  let copied = $state('');
  const line = $derived(a.err ? { text: a.err, tone: 'err' } : a.turn ? turnLine(a.turn) : { text: 'Asking Claude…', tone: '' });
  const done = $derived(!!a.turn && a.turn.state !== 'asking');
  const resume = $derived(done ? a.view?.resume ?? '' : '');
  async function copy(text: string, what: string) {
    try { await navigator.clipboard.writeText(text); copied = what; setTimeout(() => (copied = ''), 1600); } catch { copied = 'no'; }
  }
</script>

<div class="ca" class:lg bind:this={box} role="region" aria-label="Claude’s answer" aria-busy={a.busy}>
  {#if a.q}<p class="q">{a.q}</p>{/if}
  {#if a.turn?.a}<div class="md ans" aria-live="polite">{@html renderMarkdown(a.turn.a)}</div>{/if}
  {#if line.text}<p class="st" class:err={line.tone === 'err'} role="status">{#if a.busy}<span class="spin" aria-hidden="true"></span>{/if}{line.text}</p>{/if}
  {#if a.busy && a.turn}<div class="bt"><button type="button" class="btn sm press" onclick={() => a.stop()}>Stop</button></div>{/if}
  {#if done && a.turn?.a}
    <div class="bt"><button type="button" class="btn sm press" onclick={() => copy(a.turn!.a, 'answer')}><Icon name={copied === 'answer' ? 'check' : 'copy'} size={14} />{copied === 'answer' ? 'Copied' : 'Copy answer'}</button></div>
  {/if}
  {#if resume}
    <div class="res"><small>Continue in a terminal. {pasteWhere(a.view!.where, host.here)}:</small>
      <div class="cmd"><code>{resume}</code><button type="button" class="btn sm press" aria-label="Copy the command" onclick={() => copy(resume, 'command')}><Icon name={copied === 'command' ? 'check' : 'copy'} size={14} />{copied === 'command' ? 'Copied' : 'Copy'}</button></div></div>
  {/if}
  {#if copied === 'no'}<p class="st err" role="status">Couldn’t copy. Select it and copy it by hand.</p>{/if}
</div>

<style>
  .ca { flex: 1 1 auto; min-height: 0; overflow: auto; padding: 12px 16px 14px; display: grid; gap: 10px; align-content: start; user-select: text; }
  .ca.lg { border-top: 1px solid var(--line); padding: 14px 18px; }
  .q { color: var(--muted); font-size: 13px; overflow-wrap: anywhere; }
  .ans { font-size: 14px; min-width: 0; overflow-wrap: anywhere; }
  .st { display: flex; align-items: center; gap: 8px; color: var(--muted); font-size: 13px; }
  .st.err { color: var(--bad, var(--err)); }
  .bt { display: flex; gap: 6px; }
  .res { display: grid; gap: 6px; padding-top: 10px; border-top: 1px solid var(--line); }
  .res small { color: var(--muted); font-size: 12px; }
  .cmd { display: flex; align-items: center; gap: 8px; }
  .cmd code { flex: 1; min-width: 0; padding: 6px 10px; border-radius: 8px; background: var(--bg); border: 1px solid var(--line); font-size: 12px; overflow-wrap: anywhere; user-select: all; }
  .spin { width: 12px; height: 12px; border-radius: 50%; border: 2px solid var(--line); border-top-color: var(--accent); animation: caspin .8s linear infinite; flex: none; }
  @keyframes caspin { to { transform: rotate(1turn); } }
  @media (prefers-reduced-motion: reduce) { .spin { animation-duration: 3s; } }
</style>
