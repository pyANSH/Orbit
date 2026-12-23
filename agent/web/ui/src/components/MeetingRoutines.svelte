<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // The Meetings page's Routines panel (PROTOCOL 66, lib/meetroutines.ts): each routine says "meetings like this →
  // this project, these instructions, hand to a coding agent". Add one from a template (Fix what testing found, Do
  // what the meeting agreed) or blank, edit, turn off, delete; Copy agent prompt copies the prompt for a scheduled
  // task in T3 Code or Claude Code that picks the hand-offs up through Orbithread's MCP tools. Under them the
  // hand-offs, with Cancel for those not finished and Mark done, Send back, Dismiss for those that ended partial or failed. Saved with PUT /api/meeting/routines (the whole list).
  import { onMount } from 'svelte';
  import { fade, fly } from 'svelte/transition';
  import Icon from './Icon.svelte';
  import { cancelJob, cancellable, getRoutines, jobChip, newRoutine, putRoutines, routineProblem, settleActs, settleJob, settleSaid, TEMPLATES, WHEN, whenWords,
    type Routine, type Routines, type Settle } from '../lib/meetroutines';
  import { toast, reduced } from '../lib/ui.svelte';

  let { onclose }: { onclose: (changed: boolean) => void } = $props();
  const ms = (n: number) => (reduced() ? 0 : n);

  let data = $state<Routines | null>(null), loadErr = $state(''), busy = $state(false), changed = false;
  let edit = $state<Routine | null>(null), isNew = $state(false), adding = $state(false), problem = $state('');
  let box = $state<HTMLElement>();

  async function load() {
    try { data = await getRoutines(); loadErr = ''; } catch (e) {
      loadErr = (e as { status?: number }).status === 404 ? 'This Orbithread has no meeting routines yet. Update it.' : (e as Error).message;
    }
  }
  onMount(() => {
    const from = document.activeElement as HTMLElement | null;
    box?.focus({ preventScroll: true });
    load();
    return () => { if (from?.isConnected) from.focus({ preventScroll: true }); };
  });

  async function save(list: Routine[], said: string): Promise<boolean> {
    busy = true;
    try {
      const r = await putRoutines(list);
      data = { routines: r.routines.length || !list.length ? r.routines : list, jobs: r.jobs.length ? r.jobs : data?.jobs ?? [], agentPrompt: r.agentPrompt || data?.agentPrompt || '' };
      changed = true;
      if (said) toast(said);
      return true;
    } catch (e) { toast((e as Error).message, { error: true }); return false; } finally { busy = false; }
  }
  function start(template: string) { adding = false; isNew = true; problem = ''; edit = newRoutine(template); }
  function open(r: Routine) { isNew = false; problem = ''; edit = { ...r }; }
  async function keep() {
    if (!edit || !data) return;
    problem = routineProblem(edit, data.routines);
    if (problem) return;
    const r = edit;
    const list = isNew ? [...data.routines, r] : data.routines.map((x) => (x.id === r.id ? r : x));
    if (await save(list, isNew ? 'Routine added' : 'Routine saved')) edit = null;
  }
  async function drop(r: Routine) {
    if (!data) return;
    if (await save(data.routines.filter((x) => x.id !== r.id), 'Routine deleted')) edit = null;
  }
  const flip = (r: Routine) => data && save(data.routines.map((x) => (x.id === r.id ? { ...x, on: !x.on } : x)), '');
  async function cancel(id: string) {
    busy = true;
    try { await cancelJob(id); toast('Hand-off cancelled'); changed = true; await load(); } catch (e) { toast((e as Error).message, { error: true }); } finally { busy = false; }
  }
  async function settle(id: string, how: Settle) {
    busy = true;
    try { await settleJob(id, how); toast(settleSaid[how]); changed = true; await load(); } catch (e) { toast((e as Error).message, { error: true }); } finally { busy = false; }
  }
  async function copyPrompt() {
    if (!data?.agentPrompt) return;
    try { await navigator.clipboard.writeText(data.agentPrompt); toast('Copied. Paste it into a scheduled task in T3 Code or Claude Code, every hour.'); }
    catch { toast('Couldn’t copy. Click the window and try again.', { error: true }); }
  }
  function key(e: KeyboardEvent) {
    if (e.key !== 'Escape') return;
    e.preventDefault(); e.stopPropagation();
    if (edit) edit = null; else if (adding) adding = false; else onclose(changed);
  }
</script>

<div class="ask" role="presentation" onpointerdown={(e) => { if (e.target === e.currentTarget && !busy) onclose(changed); }} transition:fade={{ duration: ms(140) }}>
  <div class="box" role="dialog" aria-modal="true" aria-label="Routines" tabindex="-1" bind:this={box} onkeydown={key} transition:fly={{ y: 16, duration: ms(220), opacity: 0 }}>
    <header class="hd">
      {#if edit}<button type="button" class="ib sm press" onclick={() => (edit = null)} aria-label="Back to routines" title="Back · Esc"><Icon name="chevron_left" /></button>{/if}
      <h3 class="grow">{edit ? (isNew ? 'New routine' : edit.name || 'Routine') : 'Routines'}</h3>
      <button type="button" class="ib sm press" onclick={() => onclose(changed)} aria-label="Close" title="Close"><Icon name="close" /></button>
    </header>

    {#if loadErr}
      <p class="hint">{loadErr}</p>
    {:else if !data}
      <div class="sk" aria-hidden="true"></div>
    {:else if edit}
      <form class="fm" onsubmit={(e) => { e.preventDefault(); keep(); }}>
        <label class="fl"><span>Name</span><input class="input" bind:value={edit.name} maxlength="80" spellcheck="false" autocomplete="off" /></label>
        <label class="fl"><span>For</span>
          <select class="input" bind:value={edit.when}>{#each WHEN as w (w.id)}<option value={w.id}>{w.label} · {w.hint}</option>{/each}</select></label>
        <label class="fl"><span>Only when the title has <em>(optional)</em></span><input class="input" bind:value={edit.titleHas} placeholder="shop" maxlength="80" spellcheck="false" autocomplete="off" /></label>
        <label class="fl"><span>Project folder</span><input class="input mono" bind:value={edit.project} placeholder="C:\code\shop or /home/you/shop" spellcheck="false" autocomplete="off" />
          <small>The repository the agent works in.</small></label>
        <label class="fl"><span>Forge project <em>(optional)</em></span><input class="input" bind:value={edit.forge} placeholder="shop" spellcheck="false" autocomplete="off" />
          <small>The agent runs it with <code>forge start</code> to check its fixes.</small></label>
        <label class="fl"><span>Instructions for the agent</span><textarea class="input" rows="5" bind:value={edit.instructions} maxlength="4000"
          placeholder="What to do with what the meeting found, in your own words."></textarea></label>
        <div class="group">
          <div class="row"><span class="grow">On<small>Off: no new hand-offs from this routine.</small></span>
            <button type="button" class="switch" role="switch" aria-checked={edit.on} aria-label="On" onclick={() => (edit!.on = !edit!.on)}></button></div>
          <div class="row"><span class="grow">Hand over by itself<small>{edit.autoHand ? 'Each matching meeting is handed over when its notes are written.' : 'Only when you choose Hand to routine on a meeting.'}</small></span>
            <button type="button" class="switch" role="switch" aria-checked={edit.autoHand} aria-label="Hand over by itself" onclick={() => (edit!.autoHand = !edit!.autoHand)}></button></div>
        </div>
        {#if problem}<p class="err" role="alert">{problem}</p>{/if}
        <div class="acts">
          {#if !isNew}<button type="button" class="btn sm ghost press danger del" disabled={busy} onclick={() => drop(edit!)}><Icon name="trash" size={15} />Delete</button>{/if}
          <button type="button" class="btn sm ghost press" onclick={() => (edit = null)}>Cancel</button>
          <button type="submit" class="btn sm primary press" disabled={busy}>{isNew ? 'Add' : 'Save'}</button>
        </div>
      </form>
    {:else}
      <p class="hint">A routine hands meetings like these to a coding agent (Claude Code, in T3 Code or on its own, run as a scheduled task). The agent picks each hand-off up through Orbithread’s MCP tools, writes the user stories, fixes what was found in a pull request and reports back here.</p>
      {#if data.routines.length}
        <div class="group">
          {#each data.routines as r (r.id)}
            <div class="row">
              <button type="button" class="grow open press" onclick={() => open(r)}><b>{r.name || 'Untitled'}</b><small>{whenWords(r)}</small></button>
              <button type="button" class="switch" role="switch" aria-checked={r.on} aria-label={`${r.name} on`} disabled={busy} onclick={() => flip(r)}></button>
            </div>
          {/each}
        </div>
      {/if}
      {#if adding || !data.routines.length}
        <div class="tpl">
          {#each TEMPLATES as t (t.id)}
            <button type="button" class="tp press" onclick={() => start(t.id)}><b>{t.name}</b><small>{t.hint}</small></button>
          {/each}
          <button type="button" class="tp press" onclick={() => start('')}><b>Blank</b><small>Your own rules and instructions.</small></button>
        </div>
      {/if}
      <div class="acts left">
        {#if data.routines.length && !adding}<button type="button" class="btn sm press" onclick={() => (adding = true)}><Icon name="plus" size={15} />Add a routine</button>{/if}
        <button type="button" class="btn sm press" disabled={!data.agentPrompt} onclick={copyPrompt} title="The prompt for a scheduled task that picks up hand-offs (also: orbit routine prompt)"><Icon name="copy" size={15} />Copy agent prompt</button>
      </div>

      {#if data.jobs.length}
        <h4 class="label">Hand-offs</h4>
        <div class="group">
          {#each data.jobs as j (j.id)}
            {@const c = jobChip(j)}{@const acts = settleActs(j)}
            <div class="row jr">
              <span class="grow"><b class="jt">{j.title || j.meeting}</b><small>{[j.routineName, j.issues ? `${j.issues} issue${j.issues === 1 ? '' : 's'}` : ''].filter(Boolean).join(' · ')}</small></span>
              <span class="chipx {c.tone}">{c.text}</span>
              {#if cancellable(j.state)}<button type="button" class="btn sm ghost press" disabled={busy} onclick={() => cancel(j.id)}>Cancel</button>{/if}
              {#if acts.length}<span class="jacts">{#each acts as a (a.do)}<button type="button" class="btn sm press" class:ghost={a.do !== 'done'} disabled={busy} onclick={() => settle(j.id, a.do)}>{a.label}</button>{/each}</span>{/if}
            </div>
          {/each}
        </div>
      {/if}
    {/if}
  </div>
</div>

<style>
  .ask { position: fixed; inset: 0; z-index: 70; background: color-mix(in srgb, var(--bg) 55%, transparent); backdrop-filter: blur(4px); display: flex; align-items: center; justify-content: center; padding: 16px; }
  .box { width: min(620px, 100%); max-height: calc(100vh - 32px); overflow: auto; padding: 16px 18px 18px; border-radius: 18px; background: var(--surface); border: 1px solid var(--line);
    box-shadow: 0 30px 70px -20px #000c; outline: none; display: grid; gap: 12px; align-content: start; }
  .hd { display: flex; align-items: center; gap: 6px; }
  .hd .grow { flex: 1; min-width: 0; }
  h3 { font-size: 15px; font-weight: 600; }
  .box .group { background: var(--bg); }
  .open { display: grid; gap: 2px; text-align: left; min-width: 0; }
  .open b, .jt { font-weight: 600; font-size: 14px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .open small { overflow-wrap: anywhere; }
  .tpl { display: grid; grid-template-columns: repeat(auto-fit, minmax(170px, 1fr)); gap: 8px; }
  .tp { display: grid; gap: 4px; text-align: left; padding: 12px 14px; border-radius: var(--r-card); background: var(--bg); border: 1px solid var(--line); align-content: start; }
  .tp:hover { background: var(--raised); }
  .tp b { font-weight: 600; font-size: 14px; }
  .tp small { color: var(--muted); font-size: var(--fs-meta); line-height: 1.4; }
  .fm { display: grid; gap: 12px; }
  .fl { display: grid; gap: 6px; font-size: 13px; }
  .fl > span:first-child { color: var(--muted); font-size: var(--fs-meta); }
  .fl em { font-style: normal; color: var(--faint); }
  .fl small { color: var(--muted); font-size: var(--fs-meta); }
  .mono { font-family: var(--mono, ui-monospace, monospace); font-size: 13px; }
  textarea.input { resize: vertical; font: inherit; }
  .acts { display: flex; justify-content: flex-end; flex-wrap: wrap; gap: 8px; }
  .acts.left { justify-content: flex-start; }
  .del { margin-right: auto; color: var(--danger); }
  .err { color: var(--danger); font-size: 13px; }
  .label { padding: 6px 4px 0; }
  .jr { flex-wrap: wrap; }
  .jacts { display: flex; flex-wrap: wrap; gap: 6px; flex-basis: 100%; justify-content: flex-end; }
  .chipx { font-size: 12px; color: var(--muted); white-space: nowrap; }
  .chipx.busy { color: var(--text); }
  .chipx.warn { color: var(--warn); }
  .chipx.ok { color: var(--ok); }
  .sk { height: 160px; border-radius: 14px; background: var(--raised); }
</style>
