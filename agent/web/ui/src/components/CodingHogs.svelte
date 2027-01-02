<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script module lang="ts">
  import { source } from '../lib/widgetSource';
  import { codingHogs } from '../lib/coding';
  const samples=source(codingHogs,15000);
</script>
<script lang="ts">
  import { priv } from '../lib/privacy.svelte';
  import { dataFor } from '../lib/widgetData.svelte';
  // Power hogs on this PC's device view (Coding mode's watchdog, PROTOCOL 53): the programs keeping the CPU or GPU
  // busy, what each costs, what started it, and Throttle · Kill · Ignore · Always ignore. A countdown row (auto-kill's
  // warning) offers Keep · Always keep · Kill now; a closed one Restart it. Kill and Kill now need a hold, like the
  // other actions that can't be undone. Refreshed every 15 s while open (the agent samples every 60 s).
  import { slide } from 'svelte/transition';
  import HoldButton from './HoldButton.svelte';
  import Icon from './Icon.svelte';
  import { HOG_BTN, hogButtons, hogDo, hogFrom, hogLine, hogStage, type CodingHog, type HogBtn } from '../lib/coding';
  import { openSheet, reduced, toast } from '../lib/ui.svelte';

  let {active=true}:{active?:boolean}=$props();
  const data=dataFor(()=>active && samples);
  const hogs=$derived(data.value?.hogs ?? null), failed=$derived(!!data.error);
  let busy=$state(0), more=$state(false), tnow=$state(Date.now());
  const load=samples.refresh;
  $effect(()=>{
    if (!active) return;
    const clock=setInterval(()=>tnow=Date.now(),1000);
    return ()=>clearInterval(clock);
  });
  const top = $derived((hogs || []).filter((h) => h.hog || h.stage));
  const rest = $derived((hogs || []).filter((h) => !h.hog && !h.stage));

  const DONE: Record<HogBtn, string> = {
    throttle: 'slowed down', kill: 'closing', killtree: 'closing with what it started', killnow: 'closing', ignore: 'ignored for now', alwaysignore: 'always ignored', keep: 'kept',
    alwayskeep: 'never closed now', restart: 'started again',
  };
  async function act(h: CodingHog, b: HogBtn) {
    if (busy) return;
    busy = h.pid;
    try { await hogDo(h.pid, b); toast(`${h.name} ${DONE[b]}`); await load(); }
    catch (e) { toast((e as Error).message, { error: true }); load(); } finally { busy = 0; }
  }
</script>

{#snippet row(h: CodingHog)}
  {@const st = hogStage(h, tnow)}
  <li class:warn={h.stage === 'warning'}>
    <div class="hl"><b>{h.name}</b>{#if h.protected}<small class="tag">protected</small>{/if}{#if h.orphaned === 'yes'}<small class="tag w">left behind</small>{/if}
      <span class="grow"></span>{#if st}<small class="stg">{st}</small>{/if}</div>
    <small>{hogLine(h)}</small>
    {#if priv.v?.on === false && (hogFrom(h) || h.neverKill)}<small>{[hogFrom(h), h.neverKill ? `Never closed: ${h.neverKill}` : ''].filter(Boolean).join(' · ')}</small>{/if}
    {#if hogButtons(h).length}
      <div class="bs">
        {#each hogButtons(h) as b (b)}
          {#if b === 'kill' || b === 'killnow' || b === 'killtree'}
            <HoldButton cls="btn sm danger" label={`${HOG_BTN[b]} ${h.name}`} disabled={!!busy} onconfirm={() => act(h, b)}>{HOG_BTN[b]}</HoldButton>
          {:else}
            <button type="button" class="btn sm press" disabled={!!busy} onclick={() => act(h, b)}>{HOG_BTN[b]}</button>
          {/if}
        {/each}
      </div>
    {/if}
  </li>
{/snippet}

<section class="hogs" aria-label="Power hogs">
  <div class="hd"><Icon name="radar" size={16} /><h3 class="grow">Power hogs</h3>
    <button type="button" class="ib sm press" onclick={() => openSheet('settings', 'feature:coding')} aria-label="Coding mode settings" title="Coding mode settings"><Icon name="settings" size={15} /></button></div>
  {#if data.stale}<small role="status">Not up to date · Retrying…</small>{/if}
  {#if hogs === null}<p class="hint">{failed ? 'The watchdog can’t be read right now.' : 'Loading…'}</p>
  {:else if !top.length}<p class="hint">Nothing is using much power right now.</p>
  {:else}<ul>{#each top as h (h.pid)}{@render row(h)}{/each}</ul>{/if}
  {#if rest.length}
    <button type="button" class="btn sm ghost press" aria-expanded={more} onclick={() => (more = !more)}><Icon name={more ? 'chevron_up' : 'chevron_down'} size={14} />{more ? 'Hide other programs' : `Other busy programs (${rest.length})`}</button>
    {#if more}<ul transition:slide={{ duration: reduced() ? 0 : 180 }}>{#each rest as h (h.pid)}{@render row(h)}{/each}</ul>{/if}
  {/if}
</section>

<style>
  .hogs { display: grid; gap: 6px; padding: 12px 14px; border-radius: var(--r-card); background: var(--surface); }
  .hd { display: flex; align-items: center; gap: 8px; }
  .hd h3 { font-size: 14px; font-weight: 600; }
  .grow { flex: 1; min-width: 0; }
  ul { list-style: none; margin: 0; padding: 0; display: grid; gap: 2px; }
  li { display: grid; gap: 2px; padding: 8px 0; border-top: 1px solid var(--line); font-size: 13px; }
  li small { color: var(--muted); font-size: var(--fs-meta); }
  li.warn .stg { color: var(--warn); font-weight: 500; }
  .hl { display: flex; align-items: center; gap: 6px; min-width: 0; }
  .hl b { font-weight: 500; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .tag { padding: 0 6px; border-radius: 999px; background: var(--bg); }
  .tag.w { color: var(--warn); }
  .bs { display: flex; flex-wrap: wrap; gap: 6px; padding-top: 4px; }
</style>
