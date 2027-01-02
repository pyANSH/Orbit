<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script module lang="ts">
  import { saver } from '../../lib/saver.svelte';
  import { slowMs } from '../../lib/saver';
  import { source, keyed } from '../../lib/widgetSource';
  import { api } from '../../lib/api';
  import { vault, labelOf, freeName, noteFile, vaultLive } from '../../lib/notes.svelte';
  import { getLimits, limitTone, resetText } from '../../lib/limits';
  import { upcoming } from '../../lib/widgets';
  import { getCommands, getRun, testCommand, stopRun, runWord, runGone, needsRunConfirmation, type SavedCommand, type Run } from '../../lib/commands';
  import { loadSessions, sessions, sessionLabel } from '../../lib/agentmsg.svelte';
  import { getMeetings, dayLabel, clock } from '../../lib/meetings';
  import { getVoice, pauseMeeting, setMeeting, recordMeeting } from '../../lib/voice';
  import { ClaudeAsk } from '../../lib/claudeask.svelte';
  const conversations = new Map<string,ClaudeAsk>();
  interface Event { id:string; title:string; start:string; end:string; location?:string }
  const calendar=source(signal=>api<{events:Event[]}>('/api/calendar',{signal}));
  const recordings=source(()=>getMeetings(8));
  const voice=source(getVoice,()=>slowMs(20000,saver.on));
  const commands=source(getCommands,()=>slowMs(4000,saver.on)), plans=source(getLimits,60000), agents=source(async()=>{ await loadSessions(); return true; });
  const tree=source(vault.tree), checklists=source(vault.checklists), notes=keyed(vault.note);
</script>
<script lang="ts">
  import { dataFor } from '../../lib/widgetData.svelte';
  import { choices } from '../../lib/board.svelte';
  import { calendarTick,extra } from '../../lib/store.svelte';
  import { openSheet,toast } from '../../lib/ui.svelte';
  import type { WidgetProps } from '../../lib/widgets';
  import { parseChecklist,tickStep } from '../../lib/checklist';
  import { featureOn } from '../../lib/features.svelte';
  import { renderMarkdown, splitFrontMatter } from '../../lib/markdown';
  import { nowWords } from '../../lib/meetings';
  import { osNeed } from '../../lib/gate.svelte';
  import { untrack } from 'svelte';
  import { widgetDrafts } from '../../lib/drafts';
  import { board } from '../../lib/board.svelte';
  import ClaudeAnswer from '../ClaudeAnswer.svelte';
  import GatedButton from '../GatedButton.svelte';
  import Icon from '../Icon.svelte';
  import Card from '../kit/Card.svelte';
  import Empty from '../kit/Empty.svelte';
  import Row from '../kit/Row.svelte';
  import Rows from '../kit/Rows.svelte';

  let {item,active,ph,pw,mask}:WidgetProps=$props();
  const type=$derived(item.type);
  const reading=dataFor(()=>active && type==='meeting' && voice);
  const agenda=$derived(type==='calendar' || type==='meeting' && featureOn('calendar'));
  const events=dataFor(()=>active && agenda && calendar);
  const past=dataFor(()=>active && type==='meeting' && recordings);
  const now=$derived(active && (agenda || type==='usage') ? extra.tick : Date.now());
  const remaining=$derived(upcoming(events.value?.events || [],now));
  const next=$derived(remaining[0]);
  const week=$derived.by(()=>{
    const today=new Date(now);
    return Array.from({length:7},(_,i)=>{
      const date=new Date(today.getFullYear(),today.getMonth(),today.getDate()+i);
      return {date,count:remaining.filter(e=>new Date(e.start).toDateString()===date.toDateString()).length};
    });
  });
  const cmds=dataFor(()=>active && type==='commands' && commands);
  const limits=dataFor(()=>active && type==='usage' && plans);
  const windows=$derived((limits.value || []).flatMap(p=>p.windows.map(w=>({...w,id:p.agent+w.id,name:p.name}))));
  const noClaude=$derived(limits.value && !limits.value.some(p=>/claude/i.test(p.agent+p.name)));
  const running=dataFor(()=>active && type==='agents' && agents);
  const entries=dataFor(()=>active && (type==='list'?checklists:type==='pinned'?tree:false));
  const path=$derived(item.option || entries.value?.find(e=>e.kind==='note')?.path);
  const note=dataFor(()=>active && path && (type==='list' || type==='pinned') ? notes(path!) : false);
  const check=$derived(note.value && parseChecklist(note.value.content,note.value.props));
  const id = untrack(() => item.id);
  const ask = conversations.get(id) || new ClaudeAsk();
  const text = $derived(widgetDrafts.read(id));
  let busy = $state(false);
  $effect(() => {
    if (type !== 'claude') return;
    conversations.set(id,ask);
    return () => {
      ask.observe(false);
      if (!board.current.items.some(i => i.id === id && i.type === 'claude')) {
        ask.close();
        conversations.delete(id);
      }
    };
  });
  $effect(() => {
    const visible = active;
    if (type === 'claude') untrack(() => ask.observe(visible));
  });
  $effect(()=>{
    if (entries.value) choices[type]=entries.value.filter(e=>e.kind==='note').map(e=>({id:e.path,name:labelOf(e)}));
  });
  $effect(()=>{
    if (active && agenda) calendar.changed(calendarTick.value);
    if (active && type==='meeting') recordings.changed(vaultLive.tick);
    if (active && (type==='list'||type==='pinned')) {
      (type==='list'?checklists:tree).changed(vaultLive.tick);
      if (path) notes(path).changed(vaultLive.tick);
    }
  });
  async function act(fn:()=>Promise<unknown>) {
    if (busy) return;
    busy=true;
    try { await fn(); }
    catch(e) { toast((e as Error).message,{error:true}); }
    finally { busy=false; }
  }
  let confirm = $state<SavedCommand>(), watch = $state<Run>();
  function run(c: SavedCommand, confirmed = false) {
    if (!confirmed && needsRunConfirmation(c)) { confirm = c; return; }
    confirm = undefined;
    act(async () => { watch = await testCommand(c.id); await commands.refresh(); });
  }
  // The run endpoint includes output. The list alone only has a summary of the latest run.
  $effect(() => {
    if (!active || watch?.state !== 'running') return;
    const runId = watch.id;
    let stopped = false, timer = window.setTimeout(follow,slowMs(350,saver.on));
    async function follow() {
      try {
        const result = await getRun(runId);
        if (stopped) return;
        watch = result;
        if (result.state !== 'running') void commands.refresh();
      } catch (e) {
        if (stopped) return;
        if (runGone(e)) {
          watch = undefined;
          toast('This run is no longer available');
          void commands.refresh();
        } else timer = window.setTimeout(follow,slowMs(1000,saver.on));
      }
    }
    return () => { stopped = true; clearTimeout(timer); };
  });
  const meet=(fn:()=>Promise<unknown>)=>act(async()=>{ await fn(); await voice.refresh(); });
  function save() {
    const sent=text;
    if (mask || !sent.trim()) return;
    act(async()=>{
      if (type==='claude') {
        await ask.ask(sent);
        if (!ask.err) widgetDrafts.sent(id,sent);
        return;
      }
      const taken=await vault.tree();
      const name=freeName('',noteFile(sent.split('\n')[0].slice(0,55)),taken.map(e=>e.path));
      await vault.save(name,sent,'new');
      widgetDrafts.sent(id,sent);
      toast('Saved to Notes');
    });
  }
</script>
{#if type==='note' || type==='claude'}
  {@const prompt=type==='note'?'Write a note':'Ask Claude'}
  <div class="writer" class:open={!mask && ask.open}>
    <form onsubmit={e=>{e.preventDefault();save();}}>
      <textarea value={mask?'':text} readonly={mask} oninput={e=>{if(!mask)widgetDrafts.write(id,e.currentTarget.value)}}
        placeholder={mask?'Hidden by privacy mode':prompt+'…'} aria-label={prompt} onkeydown={e=>{if(e.key==='Enter' && (e.metaKey||e.ctrlKey)){e.preventDefault();save();}}}></textarea>
      {#if !mask}<div class="foot">
        {#if type==='note'}<button type="button" class="btn sm ghost" onclick={()=>openSheet('notes')}>All notes</button>{/if}
        <button type="submit" class="btn sm" class:primary={!!text.trim()} disabled={busy||!text.trim()||ask.busy||(!active && type==='claude')}>{type==='note'?'Save note':'Ask'}</button>
      </div>{/if}
    </form>
    {#if !mask && ask.open}<div class="answer"><ClaudeAnswer a={ask}/></div>{/if}
  </div>
{:else if type==='list' || type==='pinned'}
  {@const n=note.value}
  <Card title={n?.title || (type==='list'?'Checklist':'Note')} open={()=>openSheet('notes',path || '')} scroll inset={type==='pinned' && !!n}>
    {#if !n && (note.error || entries.error)}<Empty icon="note" text={note.error || entries.error || ''} action="Try again" onclick={()=>entries.error?(type==='list'?checklists:tree).refresh():notes(path!).refresh()}/>
    {:else if entries.value && !path}<Empty icon={type==='list'?'check_square':'note'} text={type==='list'?'Make a note with a checklist and tick it off here':'Pick a note to keep in view'} action="Open notes" onclick={()=>openSheet('notes')}/>
    {:else if !n}<Empty busy text="Loading…"/>
    {:else if type==='list' && check}
      {#each check.steps as step}
        <Row title={step.text} on={step.done} disabled={busy} wrap onclick={()=>act(async()=>{await vault.save(n.path,tickStep(n.content,step.line),n.hash);await notes(n.path).refresh();})}>
          {#snippet lead()}<Icon name={step.done?'check_square':'square'} size={18}/>{/snippet}
        </Row>
      {/each}
    {:else}
      {@const content=splitFrontMatter(n.content).body.replace(/^\s*#\s+([^\n]+)\n?/, (all,title)=>title.trim()===n.title?'':all)}
      <div class="text">{@html renderMarkdown(content,{print:true})}</div>
    {/if}
  </Card>
{:else if type==='agents'}
  <Card title="Agents" count={sessions.list.length} open={()=>openSheet('inbox')} inset={false}>
    {#if sessions.list.length}
      <Rows items={sessions.list} {ph}>
        {#snippet row(s)}
          <Row icon="terminal" title={mask ? s.agent : s.project || s.agent} value={sessionLabel(s).text} warn={s.state==='needs'} sub={mask?'':s.detail || s.agent} onclick={()=>openSheet('inbox','session:'+s.id)}/>
        {/snippet}
      </Rows>
    {:else if running.error}<Empty icon="terminal" text={running.error} action="Try again" onclick={agents.refresh}/>
    {:else}<Empty icon="terminal" busy={!running.value} text={!running.value?'Loading…':'Claude Code and Codex show here while they work'}/>{/if}
  </Card>
{:else if type==='usage'}
  <Card title="Agent limits" open={()=>openSheet('settings','n-usage')} inset={false}>
    {#if windows.length || noClaude}
      <Rows items={noClaude?[...windows,{id:'claude',name:'',label:'',used:0,resetsAt:0}]:windows} {ph}>
        {#snippet row(w)}
          {#if w.name}<Row title={w.name+' · '+w.label.toLowerCase()} value={w.used+'%'+(w.resetsAt?' · resets '+resetText(w.resetsAt,now):' used')} bar={w.used/100} warn={!!limitTone(w.used)} onclick={()=>openSheet('settings','n-usage')}/>
          {:else}<Row icon="sparkles" title="Claude’s limits" sub="Claude Code on this computer gave none" onclick={()=>openSheet('settings','n-usage')}/>{/if}
        {/snippet}
      </Rows>
    {:else if limits.error}<Empty icon="gauge" text={limits.error} action="Try again" onclick={plans.refresh}/>
    {:else}<Empty busy text="Loading…"/>{/if}
  </Card>
{:else if type==='commands'}
  <Card title="Commands" count={cmds.value?.commands.length || 0} open={()=>openSheet('settings','feature:commands')} inset={false} scroll={!!watch || !!confirm}>
    {#if !cmds.value}<Empty busy={!cmds.error} icon="terminal" text={cmds.error || 'Loading…'}/>
    {:else if !cmds.value.commands.length}<Empty icon="terminal" text="Save a command to run it from here" action="Add a command" onclick={()=>openSheet('settings','feature:commands')}/>
    {:else}
      <Rows items={cmds.value.commands} ph={watch || confirm ? 9999 : ph}>
        {#snippet row(c)}
          <Row icon="play" title={c.name} sub={c.running?'Running…':c.last ? runWord(c.last) : c.shell} disabled={busy || c.running || watch?.state==='running'} onclick={()=>run(c)}>
            {#snippet trail()}{#if c.running && c.last && watch?.id!==c.last.id}<button class="btn sm" type="button" onclick={()=>watch=c.last}>Output</button>{/if}{/snippet}
          </Row>
          {#if confirm?.id===c.id && confirm.text===c.text && confirm.shell===c.shell}
            <div class="ask"><span>Run {c.name}?</span>
              <button type="button" class="btn sm ghost" onclick={()=>confirm=undefined}>Cancel</button>
              <button type="button" class="btn sm primary" disabled={busy || c.running} onclick={()=>run(c,true)}>Run</button>
            </div>
          {/if}
          {#if watch?.command===c.id}
            {@const r=watch}
            <div class="ask"><span role="status">{runWord(r)}</span>
              {#if r.state==='running'}<button type="button" class="btn sm danger" disabled={busy} onclick={()=>act(()=>stopRun(r.id))}>Stop</button>
              {:else}<button type="button" class="btn sm ghost" onclick={()=>watch=undefined}>Close</button>{/if}
            </div>
            <pre class="mono" aria-label="Output">{mask?'Hidden by privacy mode':r.error || r.output || (r.state==='running'?'Waiting for output…':'No output')}</pre>
          {/if}
        {/snippet}
      </Rows>
    {/if}
  </Card>
{:else if type==='calendar'}
  <Card title="Calendar" sub={new Date(now).toLocaleDateString(undefined,{weekday:'long',day:'numeric',month:'long'})} open={()=>openSheet('settings','feature:calendar')} inset={false}>
    {#if remaining.length}
      {#if ph>=290}
        <div class="week">{#each week as day,i}<span class:today={!i} class:event={day.count}><small>{day.date.toLocaleDateString(undefined,{weekday:'narrow'})}</small>{day.date.getDate()}</span>{/each}</div>
      {/if}
      <Rows items={remaining} {ph} used={ph>=290?100:44}>
        {#snippet row(e)}<Row title={mask?'Event':e.title} value={clock(e.start)} sub={[dayLabel(new Date(e.start),new Date(now)),!mask && e.location].filter(Boolean).join(' · ')} icon="calendar" onclick={()=>openSheet('meetings')}/>{/snippet}
      </Rows>
    {:else}<Empty icon="calendar" busy={!events.value && !events.error} text={events.error || (events.value?'No events today or tomorrow. They come from your phone’s calendar.':'Loading…')}/>{/if}
  </Card>
{:else if type==='meeting'}
  {@const m=reading.value?.meeting}
  {@const rows=(past.value?.meetings || []).filter(r=>r.kind!=='test')}
  <Card title="Meetings" open={()=>openSheet('meetings')} inset={false}>
    {#if !m}<Empty busy={!reading.error} icon="users" text={reading.error || 'Loading…'}/>
    {:else}
      {#if m.on}
        {@const label=nowWords(m,active?extra.tick:Date.now())}
        <Row icon="mic" title={mask?'Meeting in progress':label.title} sub={label.line}>
          {#snippet trail()}
            {#if m.recording==='asking'}<GatedButton class="btn sm primary" gate={osNeed('mic')} disabled={busy} onclick={()=>meet(()=>recordMeeting(true))}>Record</GatedButton>{/if}
            <button class="btn sm" type="button" disabled={busy} onclick={()=>meet(()=>pauseMeeting(!m.paused))}>{m.paused?'Resume':'Pause'}</button>
            <button class="btn sm danger" type="button" disabled={busy} onclick={()=>meet(()=>setMeeting(false))}>End</button>
          {/snippet}
        </Row>
      {:else if m.supported}
        <Row icon={next?'calendar':'mic'} title={next?(mask?'Next event':next.title):'Record a meeting'} sub={next?dayLabel(new Date(next.start),new Date(now))+' at '+clock(next.start):'Transcript and notes, kept on this computer'}>
          {#snippet trail()}<GatedButton gate={osNeed('mic')} class="btn sm" disabled={busy} onclick={()=>meet(()=>setMeeting(true))}>Start</GatedButton>{/snippet}
        </Row>
      {:else}<Row icon="settings" title="Set up meeting recording" sub="Record, transcribe and keep notes here" onclick={()=>openSheet('settings','voice-meeting')}/>{/if}
      <Rows items={rows} ph={ph-48}>
        {#snippet row(r)}<Row icon="note" title={mask?'Meeting':r.title || r.call || 'Meeting'} sub={dayLabel(new Date(r.start))+' at '+clock(r.start)} onclick={()=>openSheet('meetings',r.id)}/>{/snippet}
      </Rows>
    {/if}
  </Card>
{/if}
<style>
  .writer { display:flex; flex-direction:column; height:100%; }
  form { display:flex; flex-direction:column; flex:1; min-height:0; }
  .open form { flex:none; height:112px; border-bottom:1px solid var(--line); }
  textarea { flex:1; min-height:0; padding:14px 16px 4px; background:transparent; border:0; outline:none; resize:none; font-size:14px; line-height:1.45; }
  textarea::placeholder { color:var(--muted); }
  .foot { display:flex; justify-content:flex-end; gap:6px; padding:0 12px 12px; }
  .foot .ghost { margin-right:auto; color:var(--muted); }
  .answer { flex:1; min-height:0; overflow:auto; padding:12px 16px; }
  .text { font-size:14px; line-height:1.5; overflow-wrap:anywhere; }
  .text :global(:is(ul,ol)) { padding-left:18px; }
  .text :global(:is(p,ul,ol,pre)) { margin:0 0 10px; white-space:pre-wrap; }
  .text :global(.wl) { color:var(--live); text-decoration:underline; }
  .text :global(:is(h1,h2,h3)) { font-size:15px; margin-bottom:8px; }
  .ask { display:flex; align-items:center; gap:6px; padding:2px 12px 8px 62px; font-size:13px; }
  .ask span { flex:1; color:var(--muted); }
  pre { margin:0 16px 10px; padding:10px 12px; max-height:14em; overflow:auto; white-space:pre-wrap; overflow-wrap:anywhere; font-size:12px; border-radius:10px; background:var(--bg); }
  .week { display:grid; grid-template-columns:repeat(7,1fr); flex:none; height:52px; padding:0 12px; }
  .week span { display:grid; justify-items:center; align-content:start; gap:1px; font-size:14px; font-weight:500; }
  .week small { font-size:11px; color:var(--muted); }
  .week span::after { content:''; width:4px; height:4px; border-radius:50%; }
  .week .event::after { background:var(--live); }
  .today { color:var(--live); }
</style>
