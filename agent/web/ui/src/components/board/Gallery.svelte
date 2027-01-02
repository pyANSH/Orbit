<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  import Icon from '../Icon.svelte';
  import Menu from '../Menu.svelte';
  import Picture from './Picture.svelte';
  import BoardRing from '../BoardRing.svelte';
  import { priv } from '../../lib/privacy.svelte';
  import { widgets, concealed, masked } from '../../lib/widgets';
  import { looks, layout, arrange, tidy, type Columns } from '../../lib/board';
  import { board, boardDevices, target } from '../../lib/board.svelte';
  import { host } from '../../lib/session.svelte';
  import { featureOn } from '../../lib/features.svelte';
  import { nameOf } from '../../lib/devices';
  import { batteryState } from '../../lib/core';
  import { agents, sessions, waiting } from '../../lib/agentmsg.svelte';
  import { routineLog } from '../../lib/routinelog.svelte';
  import { shortcutList } from '../../lib/shortcuts.svelte';
  import { isAcc,can,spotMap } from '../../lib/devices';
  import { choices } from '../../lib/board.svelte';
  import { live, selfId, players } from '../../lib/store.svelte';
  import { closeSheet } from '../../lib/ui.svelte';

  let { cols, rows, add, begin, say }: { cols: Columns; rows: number; add: (type:string) => void;
    begin: (e:PointerEvent,type:string) => void; say: (s:string) => void } = $props();
  let group = $state('All'), query = $state(''), hidden = $state(false), menu = $state(false), anchor = $state<HTMLElement>();
  const list = $derived(widgets.filter(d => !d.os || d.os.includes(host.os)));
  const groups = $derived(['All',...new Set(list.map(d => d.group))]);
  const shown = $derived(list.filter(d => query.trim() ? [d.name,d.group,d.words].join(' ').toLowerCase().includes(query.trim().toLowerCase()) : group === 'All' || group === d.group));
  const devs = $derived(boardDevices());
  const question = $derived(agents.list.find(m => !m.live && waiting(m,agents.now)));
  const player = $derived(players()[0]?.media);
  const descriptions:Record<string,string> = {
    hub:'Device cards, music and everyday tools',
    overview:'A summary above your devices',
    focus:'A large headline and pending questions',
    console:'Compact rows and a device table',
    rings:'Battery rings beside your shortcuts',
  };
  const samples = looks.map(id => arrange(layout(id),12,8));
  const day = new Date();
  const labels:Record<string,string> = {
    clips:'Clipboard history', photos:'Recent pictures', apps:'Phone app grid',
    calendar:'Upcoming events', meeting:'Next meeting', note:'Write a note…', pinned:'Choose a note', list:'Choose a checklist',
    claude:'Ask a question…', commands:'Saved commands', agents:'Agent sessions', usage:'Plan limits and usage',
    smart:'Home controls', lights:'Light controls', light:'Brightness', camera:'Live view', scenes:'Saved scenes',
    coding:'Coding mode', modes:'Do Not Disturb', hogs:'Power by app', meter:'Energy history', mouse:'Shared mouse',
    view:'View a screen', drop:'Drop files here', volume:'Volume',
  };
  const layouts = $derived(looks.map(id => ({ label:id[0].toUpperCase()+id.slice(1),icon:board.current.look === id ? 'check' : '',
    run:() => { board.apply(layout(id)); document.querySelector('[data-board-scroll]')?.scrollTo(0,0); say('Applied '+id+' layout'); } })));
</script>

<section class="gallery" aria-label="Customise the board">
  <header>
    <label><Icon name="search" size={16} /><input type="search" aria-label="Find a widget" placeholder="Find a widget" bind:value={query} oninput={() => hidden = false} /></label>
    <div class="groups" role="group" aria-label="Kind">
      {#each groups as g (g)}
        <button type="button" aria-pressed={group === g && !query} onclick={() => { group = g; query = ''; hidden = false; }}>{g}</button>
      {/each}
    </div>
    <button type="button" bind:this={anchor} onclick={() => menu = !menu} aria-label="Layouts" title="Layouts"><Icon name="dashboard" size={16} /><span>Layouts</span></button>
    <button type="button" aria-label="Tidy up" title="Tidy up" onclick={() => { board.apply(tidy(board.current,cols,rows)); say('Board tidied'); }}><Icon name="sparkles" size={16} /><span>Tidy up</span></button>
    <button type="button" aria-label="Undo" title="Undo" disabled={!board.canUndo} onclick={() => { board.undo(); say('Undid board change'); }}><Icon name="undo" size={16} /><span>Undo</span></button>
    <button type="button" aria-label={hidden ? 'Show widgets' : 'Hide widgets'} onclick={() => hidden = !hidden}><Icon name={hidden ? 'chevron_up' : 'chevron_down'} size={16} /></button>
    <button type="button" class="done" onclick={() => closeSheet()}>Done</button>
  </header>
  {#if !hidden}
    <div class="strip">
      {#each shown as w (w.id)}
        {@const n = board.current.items.filter(i => i.type === w.id).length}
        {@const off = w.feature && !featureOn(w.feature)}
        <button class="entry" type="button" aria-label={'Add '+w.name} data-new={w.id} onclick={() => add(w.id)} onpointerdown={e => begin(e,w.id)}>
          <!-- Read-only projections. No widget is mounted here, even for the player. -->
          <span class="preview" class:amber={w.id === 'ask' && !masked(w,priv.v?.on) && !!question} inert>
            {#if off}<Icon name={w.icon} /><small>Feature off</small>
            {:else if concealed(w,priv.v?.on)}<Icon name="lock" /><small>Private</small>
            {:else if masked(w,priv.v?.on) && ['player','ask','notif','calls','agents'].includes(w.id)}
              <Icon name={w.icon}/><b>{w.id==='ask' && question ? question.agent : w.name}</b>
              <small>Private</small>
            {:else if w.id === 'device' && devs[0]}<div class="pic"><Picture d={devs[0]}/></div><b>{nameOf(devs[0])}</b>
            {:else if w.id === 'devices'}
              {#each devs.slice(0,4) as d (d.id)}<span class="sample"><BoardRing {d} size={20} />{nameOf(d)}</span>{/each}
            {:else if w.id === 'battery'}
              <span class="sample">{#each devs.filter(d => batteryState(d.battery)).slice(0,3) as d (d.id)}
                <span><BoardRing {d} size={36} /><br/>{batteryState(d.battery)!.lv}%</span>
              {:else}No levels reported{/each}</span>
            {:else if w.id === 'quick'}
              {#each shortcutList().slice(0,4) as s (s.id)}<span class="sample"><Icon name={s.icon} size={14}/>{s.short}</span>{:else}No pinned actions{/each}
            {:else if w.id === 'routines'}
              {#each (routineLog.rules || []).slice(0,3) as r (r.id)}<span class="sample"><Icon name="list_checks" size={13}/>{r.name}</span>{:else}{routineLog.error ? 'Automations unavailable' : routineLog.rules ? 'No recent automations' : 'Automations'}{/each}
            {:else if w.id === 'player'}
              <Icon name="music" size={28}/><b>{player?.title || player?.app || 'Nothing playing'}</b><small>{player?.artist || ''}</small>
            {:else if w.id === 'ask'}<Icon name="terminal" /><b>{question?.title || 'No pending questions'}</b>
            {:else if w.id === 'glance' || w.id === 'now'}<Icon name={w.icon} /><b>{devs.filter(d => d.online).length} of {devs.length} online</b>
            {:else if w.id==='acc' || w.id==='find' || w.id==='where' || w.id==='power' || w.id==='mixer'}
              {#each devs.filter(d=>w.id==='acc'?isAcc(d):w.id==='find'?can(d,'ring',selfId()):w.id==='where'?!!spotMap(d):w.id==='mixer'?d.volume:can(d,'lock',selfId())).slice(0,4) as d (d.id)}
                <span class="sample"><Icon name={w.icon} size={15}/>{nameOf(d)}{w.id==='mixer'?' · '+d.volume?.level+'%':''}</span>
              {:else}<Icon name={w.icon}/><small>No available devices</small>{/each}
            {:else if w.id==='notif' || w.id==='calls'}
              {#each (live.notifs || []).filter(n=>w.id==='notif' || n.category==='msg').slice(0,3) as msg (msg.id)}
                <span class="sample"><Icon name={w.icon} size={14}/>{msg.title || msg.app}</span>
              {:else}<Icon name={w.icon}/><small>No messages</small>{/each}
            {:else if w.id==='agents' && sessions.list.length}
              {#each sessions.list.slice(0,3) as s}<span class="sample"><Icon name="terminal" size={14}/>{s.agent} · {s.project}</span>{/each}
            {:else if choices[w.id==='lights'?'light':w.id]?.length}
              {#each choices[w.id==='lights'?'light':w.id].slice(0,3) as choice}
                <span class="sample"><Icon name={w.icon} size={16}/>{choice.name}</span>
              {/each}
            {:else if w.id==='clock'}<b>{new Date().toLocaleTimeString([],{hour:'2-digit',minute:'2-digit'})}</b><span class="sample">{#each devs.slice(0,4) as d}<BoardRing {d} size={25}/>{/each}</span>
            {:else if w.id==='view' && target('view')}
              {@const d=target('view')!}
              <div class="pic"><Picture {d}/></div><b>{nameOf(d)}</b>
            {:else if w.id==='volume'}
              {@const d=target('volume')}
              <Icon name={w.icon}/><b>{nameOf(d) || 'Volume'}</b>
              {#if d?.volume}<meter value={d.volume.level} max="100"></meter><small>{d.volume.level}%</small>{:else}<small>Unavailable</small>{/if}
            {:else if w.id==='calendar' || w.id==='meeting'}
              <b>{day.toLocaleDateString([],{weekday:'long',day:'numeric',month:'short'})}</b>
              <span class="sample"><Icon name={w.icon} size={16}/>{labels[w.id]}</span>
              <span class="lines"></span>
            {:else if ['photos','apps','lights','scenes'].includes(w.id)}
              <span class="cells">{#each [0,1,2,3] as n}<i><Icon name={w.icon} size={n%2 ? 14 : 18}/></i>{/each}</span>
              <b>{labels[w.id]}</b>
            {:else if ['meter','usage','hogs'].includes(w.id)}
              <span class="chart">{#each [4,6,3,5,7,2,6,4] as h}<i style:height={h*6+'px'}></i>{/each}</span>
              <b>{labels[w.id]}</b>
            {:else if w.id==='drop'}
              <span class="drop"><Icon name="upload"/>{labels.drop}<b>{nameOf(target('drop'))}</b></span>
            {:else if w.id==='coding'||w.id==='modes'}
              <span class="sample"><Icon name={w.icon}/>{labels[w.id]}</span>
              <span class="sample"><Icon name="toggle"/>{w.id==='modes'?'Privacy mode':'Power saver'}</span>
            {:else}
              <span class="sample"><Icon name={w.icon}/><b>{labels[w.id] || w.name}</b></span>
              <span class="lines"></span>
            {/if}
          </span>
          <b>{w.name}</b><small>{n ? n === 1 ? 'On the board' : n+' on the board' : ''}</small>
        </button>
      {:else}<p>No widget has that name.</p>{/each}
    </div>
  {/if}
</section>
{#if menu && anchor}
  <Menu {anchor} items={layouts} onclose={() => menu = false}>
    {#snippet row(it,i)}
      <svg width="58" height="46" viewBox="0 0 120 90" aria-hidden="true">
        {#each samples[i] as spot}
          <rect x={spot.x*10} y={spot.y*10} width={spot.w*10-3} height={spot.h*10-3} rx="3" fill="currentColor"/>
        {/each}
      </svg>
      <span class="description"><b>{it.label}</b><small>{descriptions[looks[i]]}</small></span>
      {#if it.icon}<Icon name={it.icon} size={16}/>{/if}
    {/snippet}
  </Menu>
{/if}

<style>
  .description { display:grid; flex:1; gap:3px; text-align:left; }
  .description small,svg { color:var(--muted); }
  .lines { width:90%;height:20px;background:repeating-linear-gradient(var(--line) 0 3px,transparent 3px 8px); }
  .cells { display:grid; grid-template-columns:repeat(2,38px); gap:4px; }
  .cells i { display:grid;place-items:center;background:var(--surface);border-radius:6px;height:26px; }
  .chart { display:flex;gap:4px;align-items:end; }
  .chart i { width:8px;border-radius:3px;background:var(--live); }
  .drop { padding:10px;border:1px dashed var(--muted);display:grid;justify-items:center;gap:3px;width:100%;border-radius:10px; }
  .pic {width:104px;height:70px;}
  .gallery { position: relative; z-index: 5; background: var(--surface); box-shadow: 0 -8px 26px #0002; border-radius: 22px 22px 0 0;
    border-top: 1px solid var(--line); padding: 12px 0 8px; color: var(--muted); font-size: 13px; }
  header, .groups, header button, label, .strip, .sample { display: flex; align-items: center; gap: 8px; }
  header { padding: 0 16px; }
  .groups { flex: 1; gap: 2px; overflow-x: auto; scrollbar-width: none; }
  header button { flex:none; min-width:44px; justify-content:center; }
  header button, label { padding: 0 10px; height: 44px; border-radius: 10px; white-space: nowrap; }
  header button:hover, header button[aria-pressed=true], label { background: var(--raised); color: var(--text); }
  header button:disabled { opacity: .45; }
  input { border: 0; background: transparent; width: 130px; min-width: 0; }
  .strip { gap: 16px; padding: 12px 16px 4px; overflow-x: auto; scrollbar-width: thin; }
  .entry { display: grid; justify-items: center; gap: 5px; cursor: grab; text-align: center; touch-action: pan-x; user-select: none; }
  .entry > b { color: var(--text); font-weight: 550; }
  .entry small { min-height: 16px; font-size: 12px; }
  .preview { background: var(--raised); display: grid; align-content: center; justify-items: center; gap: 5px; width: 164px; height: min(118px,19vh);
    color: var(--text); border-radius: 14px; padding: 10px; font-size: 10px; overflow: hidden; pointer-events: none; }
  .preview.amber { color: var(--amber-text); background: var(--amber); }
  .preview b { overflow-wrap: anywhere; }
  .entry:hover .preview { outline: 2px solid var(--faint); }
  .sample { width: 100%; overflow: hidden; white-space: nowrap; }
  .done { display: none; }
  @media (max-width: 900px) { header button span { display: none; } }
  @media (max-width: 680px) {
    header { padding: 0 10px; gap: 2px; flex-wrap: wrap; }
    header button { padding: 0 7px; }
    label { flex: 1; min-width: 82px; } input { width: 100%; }
    .groups { order: 2; flex-basis: 100%; }
    .done { display: block; }
    .preview { width: 132px; }
  }
  @media (max-height: 550px) { .preview { display: none; } .strip { padding-block: 4px; } .gallery { padding-block: 4px; } }
</style>
