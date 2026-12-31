<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  import { answers } from '../lib/drafts';
  import Icon from './Icon.svelte';
  import { agents, answerMsg, countdown, deleteMsg, dismissMsg, loadAgentMsgs, openInApp, showMsg, stateLabel, when, type AgentMsg } from '../lib/agentmsg.svelte';
  import { renderMarkdown } from '../lib/markdown';
  import { openSheet, toast } from '../lib/ui.svelte';
  import type { ApiError } from '../lib/api';

  let { m, session, mask = false, boardCount = 0, clock = agents.now }: { mask?: boolean; boardCount?: number; m: AgentMsg; clock?: number; session: (id: string) => void } = $props();
  const text = $derived(answers.read(m.id));
  let busy = $state(false);
  const left = $derived(countdown(m.expires, clock));
  // A tool approval needs its full context. Forms need the full page's validation and single Send.
  const full = $derived(!!m.tool || !!m.questions || (m.body?.length || 0) > 500);
  const body = $derived(!full && m.body ? renderMarkdown(m.body, { print: true }) : '');
  async function openChat() {
    try { toast(await openInApp(m.id)); }
    catch (e) { toast((e as Error).message, {error:true}); }
  }
  const remove = () => deleteMsg(m.id).catch(e => toast((e as Error).message, { error: true }));
  function rowKey(e: KeyboardEvent) {
    if (e.key === 'Delete' || e.key === 'Backspace') { e.preventDefault(); remove(); }
  }
  async function respond(answer?: string) {
    if (mask || busy || answer !== undefined && !answer.trim()) return;
    busy = true;
    try {
      if (answer === undefined) await dismissMsg(m.id);
      else await answerMsg(m.id, answer.trim());
      toast(answer === undefined ? 'Dismissed' : 'Sent to ' + m.agent);
    } catch (e) {
      toast((e as Error).message, { error: true });
      if ([404, 409].includes((e as ApiError).status)) loadAgentMsgs();
    } finally { busy = false; }
  }
</script>

<article class:board={!!boardCount}>
  {#if mask}
    <button type="button" onclick={()=>showMsg(m.id)}>
      <b>{m.agent}</b> · {boardCount} {boardCount===1?'question':'questions'} waiting · Open question
    </button>
  {:else}
    <header>
      <small><Icon name="terminal" size={14} /> {m.agent}{m.device ? ' on ' + m.device : ''}, {when(m.created, clock)}</small>
      {#if boardCount > 1}<button type="button" onclick={() => openSheet('inbox')}>{boardCount-1} more</button>{/if}
      <button type="button" disabled={busy} onclick={remove} title="Delete" aria-label={'Delete “' + m.title + '”'}><Icon name="trash" size={15} /></button>
    </header>
    <h3><button type="button" disabled={busy} onkeydown={rowKey} onclick={() => showMsg(m.id)}>{m.title}</button></h3>
    {#if !boardCount || m.call}<strong>{stateLabel(m,clock).text}</strong>{/if}
    {#if m.callReason}<p>{m.callReason}</p>{/if}
    {#if body}<div class="details">{@html body}</div>{/if}
    <div class="options">
      {#if full}
        <button type="button" onclick={() => showMsg(m.id)}>Review and answer</button>
      {:else}
        {#each m.options || [] as option}
          <button type="button" disabled={busy} onclick={() => respond(option)}>{option}</button>
        {/each}
      {/if}
    </div>
  {/if}
  {#if !full && m.allowText}
    <form onsubmit={(e) => { e.preventDefault(); respond(text); }}>
      <input value={mask?'':text} readonly={mask} oninput={e=>{if(!mask)answers.write(m.id,e.currentTarget.value)}} disabled={busy} maxlength="4000" aria-label={'Answer ' + m.agent} placeholder={mask ? 'Hidden by privacy mode' : m.options?.length ? 'Or write an answer' : 'Write an answer'} />
      {#if !mask}<button type="submit" disabled={!text.trim() || busy} aria-label="Send answer"><Icon name="send" size={16} /></button>{/if}
    </form>
  {/if}
  {#if !mask}
    <footer>
      {#if left}<small>Expires in {left}</small>{/if}
      {#if m.open && !boardCount}<button type="button" onclick={openChat} title={m.open.label+' on this PC'}>{m.open.label}</button>{/if}
      {#if m.session}<button data-session={m.session} type="button" onclick={() => session(m.session!)}>Open session</button>{/if}
      <button type="button" disabled={busy} onclick={() => respond()}>Dismiss</button>
    </footer>
  {/if}
</article>

<style>
  .board { grid-template-columns:minmax(0,1fr); }
  .board header small { flex:1; }
  .board :is(button,form) { max-width:100%; overflow-wrap:anywhere; }
  .board .options button, .board footer button, .board form { padding:6px 9px; font-size:13px; }
  .board .options { align-self:end; }
  .board .details { font-size:13px; }
  article { display: grid; gap: 12px; padding: 20px; border-radius: 20px; background: var(--amber); color: var(--amber-text); overflow-wrap: anywhere; }
  .details { display: grid; gap: 8px; overflow: auto; }
  .details :global(ul) { padding-left: 20px; }
  h3 { font-size: 20px; line-height: 1.2; }
  p { white-space: pre-wrap; }
  header { display: flex; align-items: center; justify-content: space-between; gap: 8px; }
  header button[title="Delete"] { display:grid; place-items:center; width:44px; height:44px; flex:none; margin:-10px -8px -10px 0; }
  small, .options, form, footer { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
  .options:empty { display: none; }
  .options button, footer button, form { background: color-mix(in srgb,var(--amber-text) 13%,transparent); border-radius: 10px; font-weight: 500; padding: 8px 12px; }
  .options button:first-child { background: var(--amber-text); color: white; }
  form { flex-wrap: nowrap; }
  input { min-width: 0; flex: 1; border: 0; background: transparent; }
  input::placeholder { color: var(--amber-text); }
  footer { justify-content: flex-end; font-size: 13px; }
  footer small { margin-right: auto; }
  article :focus-visible { outline-color: currentColor; }
</style>
