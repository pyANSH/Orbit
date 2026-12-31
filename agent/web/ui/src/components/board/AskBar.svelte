<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // An agent waits for an answer and the board has no "Needs you" card: the question sits above the cards until it is
  // answered. Nothing is kept on the board for it.
  import Icon from '../Icon.svelte';
  import { answerMsg, showMsg } from '../../lib/agentmsg.svelte';
  import { board } from '../../lib/board.svelte';
  import { clockNow, waitingQuestions } from '../../lib/needs.svelte';
  import { priv } from '../../lib/privacy.svelte';
  import { openSheet, toast } from '../../lib/ui.svelte';
  let { active }: { active: boolean } = $props();
  const waiting = $derived(board.current.items.some(i => i.type === 'ask') ? [] : waitingQuestions(clockNow(active)));
  const m = $derived(waiting[0]), hidden = $derived(priv.v?.on !== false);
  const quick = $derived(m && !hidden && !m.tool && !m.questions && (m.options?.length || 0) <= 3 ? m.options || [] : []);
  let busy = $state(false);
  async function answer(text: string) {
    if (busy) return;
    busy = true;
    try { await answerMsg(m.id,text); toast('Sent to '+m.agent); }
    catch (e) { toast((e as Error).message,{error:true}); }
    finally { busy = false; }
  }
</script>
{#if m}
  <section class="askbar" aria-label="Waiting for your answer">
    <span class="ic"><Icon name="help" size={18}/></span>
    <button type="button" class="q" onclick={() => showMsg(m.id)}><b>{hidden ? m.agent+' has a question' : m.title}</b><small>{m.agent}{m.device ? ' on '+m.device : ''}</small></button>
    {#each quick as o, i}<button type="button" class="btn sm" class:primary={!i} disabled={busy} onclick={() => answer(o)}>{o}</button>{/each}
    {#if !quick.length}<button type="button" class="btn sm primary" onclick={() => showMsg(m.id)}>Answer</button>{/if}
    {#if waiting.length > 1}<button type="button" class="btn sm ghost" onclick={() => openSheet('inbox')}>{waiting.length-1} more</button>{/if}
  </section>
{/if}
<style>
  .askbar { display:flex; align-items:center; flex-wrap:wrap; gap:8px; padding:10px 14px 10px 12px; border-radius:16px; background:color-mix(in srgb,var(--amber) 16%,var(--surface)); }
  .ic { display:grid; place-items:center; width:34px; height:34px; border-radius:10px; background:var(--amber); color:var(--amber-text); }
  .q { flex:1; min-width:12em; display:grid; gap:1px; padding:0 6px; border-radius:8px; }
  .q:hover b { text-decoration:underline; text-underline-offset:3px; }
  b { font-size:14px; font-weight:600; overflow:hidden; display:-webkit-box; -webkit-box-orient:vertical; -webkit-line-clamp:2; line-clamp:2; }
  small { font-size:12px; color:var(--muted); }
</style>
