<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  import Glance from '../homepage/Glance.svelte';
  import InboxQuestion from '../InboxQuestion.svelte';
  import Needs from '../homepage/Needs.svelte';
  import { agents, stateOf } from '../../lib/agentmsg.svelte';
  import { glance, stats } from '../../lib/glance';
  import { clockNow, glanceInput, waitingQuestions } from '../../lib/needs.svelte';
  import { firstQuestion } from '../../lib/widgets';
  import type { WidgetProps } from '../../lib/widgets';
  import { board } from '../../lib/board.svelte';
  import { openSheet } from '../../lib/ui.svelte';
  import { openDevice } from '../../lib/ui.svelte';
  import Card from '../kit/Card.svelte';
  import Empty from '../kit/Empty.svelte';
  let { item, active, pw, ph, mask }: WidgetProps = $props();
  const t = $derived(clockNow(active));
  let shown=$state('');
  const pending = $derived(waitingQuestions(t));
  const question = $derived(firstQuestion(pending,shown));
  // Leave a non-interactive gap when the previous question expires or is answered elsewhere.
  const retired = $derived(!!shown && question[0]?.id !== shown);
  const nextId = $derived(question[0]?.id || '');
  $effect(() => {
    if (retired) {
      const timer = setTimeout(() => shown='',650);
      return () => clearTimeout(timer);
    }
    shown = nextId;
  });
  const input = $derived(glanceInput(t,!!mask));
  const g = $derived(glance(input));
  const st = $derived(stats(input, g.count));

  // Right now owns the headline only when that widget is present.
  const headline = $derived(!board.current.items.some(i => i.type === 'now') && g.count > 0);
  const needs = $derived((headline ? [g.head,...g.needs] : g.needs).filter(i => i.kind !== 'question'));
  const needsShown = $derived(board.current.items.some(i => i.type === 'ask'));
  const hour = $derived(new Date(t).getHours());
</script>

{#snippet stat(value:string,label:string,tone:string,go:()=>void)}
  <button type="button" onclick={go}><b class={tone}>{value}</b><small>{label}</small></button>
{/snippet}
{#if item.type === 'now'}
  <div class="headline" class:compact={ph<210}>
    <Glance {g} style={ph<130?'compact':item.style} {hour} {needsShown} />
  </div>
{:else if item.type === 'glance'}
  {@const next=st.next.kind}
  <Card title="At a glance" inset={false}>
    <div class="stats">
      {@render stat(st.online.on+' of '+st.online.all,'online','',()=>openSheet('settings','paired'))}
      {#if st.low}{@render stat(st.low.level+'%',st.low.name,st.low.tone,()=>openDevice(st.low!.id))}{/if}
      {@render stat(String(st.needs),st.needs===1?'needs you':'need you',st.needs?'warn':'',()=>openSheet('inbox'))}
      {#if next==='next'}{@render stat(st.next.value,st.next.label,'',()=>openSheet('rules',st.next.arg))}
      {:else if next==='playing'}{@render stat(st.next.value,st.next.label,'',()=>openSheet('player',st.next.arg))}{/if}
    </div>
  </Card>
{:else if retired}
  {@const old=agents.list.find(m=>m.id===shown)}
  <Empty text={old && stateOf(old,t)==='expired'?'Expired':old && stateOf(old,t)==='answered'?'Answered':'Question closed'}/>
{:else if pending.length || needs.length}
  <div class="needs">
    {#each question as m (m.id)}
      <InboxQuestion {mask} boardCount={pending.length} {m} clock={t} session={id => openSheet('inbox','session:'+id)} />
    {/each}
    {#if needs.length}<div class="more"><Needs items={needs} /></div>{/if}
  </div>
{:else}
  <Card title="Needs you"><Empty icon="check" text="No agent is waiting for an answer"/></Card>
{/if}

<style>
  .stats { flex:1; min-height:0; display:grid; grid-auto-flow:column; grid-auto-columns:minmax(0,1fr); padding:0 8px 10px; }
  .stats button { display:flex; flex-direction:column; justify-content:center; gap:3px; min-width:0; padding:0 8px; border-radius:12px; text-align:left; }
  .stats button:hover { background:var(--raised); }
  .stats :is(b,small) { overflow:hidden; text-overflow:ellipsis; white-space:nowrap; }
  .stats b { font-size:20px; font-weight:600; letter-spacing:-.01em; }
  .stats small { font-size:12px; color:var(--muted); }
  .stats .warn { color:var(--warn); } .stats .bad { color:var(--bad); }
  .headline, .needs { --frame:16px; }
  .headline { display:grid; min-height:100%; align-content:center; padding:var(--frame); }
  .headline :global(.kind) { display:none; }
  .headline :global(.gl h2) {font-size:clamp(19px,5cqw,34px);}
  .compact :global(.notes),.compact :global(.detail),.compact :global(.dt) {display:none;}

  .compact :global(h2) { font-size:19px; }
  @container (height < 125px) {
    .headline :global(.acts) {display:none;}
  }
  .needs { display: grid; gap: 8px; grid-template-columns: minmax(0,1fr); }
  .more { padding:var(--frame); }
  .needs:has(:global(article)) .more { --text:var(--amber-text); --muted:#4f3813; --line:color-mix(in srgb,var(--amber-text) 27%,transparent); }
  .more :global(.acts .btn) { max-width:100%;height:auto;white-space:normal; }
  @container (width < 242px) { .more :global(.nd .ic) {display:none;} }
  .needs :global(article.board) { padding:var(--frame); gap:6px; min-height:100cqh; display:flex; flex-direction:column; border-radius:0; }
  .needs :global(article.board .options) { margin-top:auto; align-self:stretch; }
  .needs :global(article.board header) {font-size:13px;}
  .needs :global(article.board .options:empty) {display:none;}
  .needs :global(article.board header small) { min-width:0; overflow:hidden; display:block; white-space:nowrap; text-overflow:ellipsis; }
  .needs :global(article.board :is(h3,header,form,footer,.options)) {flex:none;}
  .needs :global(article.board h3 button) { text-align:left; }
  @container (height < 334px) {
    .needs :global(article.board .details) {overflow:visible;max-height:none;display:block;}
    .needs :global(article.board .details > :not(:first-child)) {display:none;}
    .needs :global(article.board .details > :first-child) {display:-webkit-box;-webkit-box-orient:vertical;-webkit-line-clamp:2;line-clamp:2;overflow:hidden;}
  }
  @container (height < 276px) or ((width < 362px) and (height < 290px)) {
    .needs :global(article.board .details) {display:none;}
  }
  @container (height >= 350px) {
    .needs :global(article) { display:flex; flex-direction:column; gap:12px; padding:20px; }
    .needs :global(article .options) { margin-top:auto; align-self:flex-start; }
    .needs :global(article h3) {font-size:clamp(20px,4cqw,30px);}
  }
  .needs :global(article .details) { overflow:visible; }
  @container (height < 245px) or (width < 362px) {
    .needs :global(article.board) {padding:10px;gap:5px;}
    .needs :global(article.board header button) {white-space:nowrap;}
    .needs :global(article) { padding: 10px; gap: 4px; }
    .needs :global(article h3) { font-size: 16px; }
    .needs :global(article header small) { white-space:nowrap; overflow:hidden; text-overflow:ellipsis; display:block; font-size:11px; }
    .needs :global(article footer) {gap:4px;}
    .needs :global(article .options) {gap:4px;}
    .needs :global(article .options button) {padding:5px 7px;font-size:12px;}
  }
</style>
