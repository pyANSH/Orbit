<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Settings → Processing device (PROTOCOL 61, lib/work.ts): the one place that says which device does heavy work: voice,
  // dictation, meetings, Claude prompts, agents' jobs and recordings from a phone. One choice for all of it; under
  // Advanced each kind may have its own, Auto its order and the devices it leaves out, and Claude can be kept out.
  import { onDestroy, onMount } from 'svelte';
  import { slide } from 'svelte/transition';
  import Icon from './Icon.svelte';
  import { refusalIn } from '../lib/access';
  import { AUTO, AUTO_LABEL, HERE, SAME_LABEL, advancedLine, canAskIt, choicesOf, getWork, KIND_ICON, KIND_LABEL, kindLine, moved, optionsOf, putWork, whereText, type Work, type WorkPatch } from '../lib/work';
  import { host } from '../lib/session.svelte';
  import { byId } from '../lib/store.svelte';
  import { openAccess, openSheet, reduced, toast } from '../lib/ui.svelte';

  let w = $state<Work | null>(null), gone = $state(''), busy = $state(false), picking = $state<string | null>(null);
  let { goal = '' }: { goal?: string } = $props(); // the row a link or search opens (Settings.svelte go)
  let adv = $state(false);
  $effect(() => { if (goal === 'voice-work-claude') adv = true; }); // it's under Advanced
  // what a refused choice said, under the row it was made on (at: 'device', a kind's id, 'auto' or 'claude')
  let err = $state<{ at: string; text: string; ask: { name: string; id: string; perm: string } | null } | null>(null);
  let timer: ReturnType<typeof setInterval> | undefined, soon: ReturnType<typeof setTimeout> | undefined, turn = 0;
  // an answer asked for before a change was saved is old: it isn't shown
  const load = () => {
    const at = turn;
    return getWork().then((x) => { if (at === turn && !busy) { w = x; gone = x ? '' : 'This Orbithread is too old for this. Update it.'; } }).catch((e) => { if (!w) gone = (e as Error).message; });
  };
  onMount(() => { load(); soon = setTimeout(load, 1500); timer = setInterval(() => { if (!document.hidden) load(); }, 5000); });
  onDestroy(() => { clearTimeout(soon); clearInterval(timer); });

  const auto = $derived(!!w && (w.device === AUTO || w.kinds.some((k) => k.effective === AUTO)));
  const ids = $derived(w?.devices.filter((d) => !d.out).map((d) => d.id) ?? []);
  const named = (id: string) => (id === AUTO ? AUTO_LABEL : w?.devices.find((d) => d.id === id)?.name ?? id);
  async function save(at: string, p: WorkPatch, msg: string) {
    if (busy) return;
    busy = true; turn++; err = null;
    try { w = await putWork(p); toast(msg); }
    catch (e) { const text = (e as Error).message; err = { at, text, ask: refusalIn(text) }; }
    finally { busy = false; picking = null; }
    load();
  }
  function pick(id: string, off: boolean) {
    if (off || busy || id === w?.device) return;
    picking = id;
    save('device', { device: id }, id ? `Processing device: ${named(id)}` : `Processing device: ${host.here}`);
  }
</script>

{#snippet wrong(at: string)}
  {#if err?.at === at}
    <div class="row no" role="alert"><small class="grow err">{err.text}</small>
      {#if err.ask}{@const a = err.ask}<button type="button" class="btn sm press" onclick={() => openAccess(a.id, a.perm)}>Ask {a.name}</button>{/if}</div>
  {/if}
{/snippet}

{#if !w}
  <p class="hint lead" role={gone ? 'alert' : undefined}>{gone || 'Checking…'}</p>
{:else}
  <p class="hint lead">Where voice, dictation, meetings, Claude prompts and agent jobs are worked on.</p>
  <div class="group" id="s-voice-work" role="radiogroup" aria-label="Processing device" aria-busy={busy}>
    {#each optionsOf(w, host.here, host.win) as o (o.id)}
      {@const d = w.devices.find((x) => x.id === o.id)}
      <div class="row opt" class:off={o.off}>
        <button type="button" class="pick" role="radio" aria-checked={w.device === o.id} aria-disabled={o.off || busy} onclick={() => pick(o.id, o.off)}>
          <span class="dot" aria-hidden="true"></span><Icon name={o.icon} />
          <span class="grow">{o.label}<small class:err={o.tone === 'err' && w.device === o.id}>{picking === o.id ? 'Checking…' : o.line}</small></span>
        </button>
        {#if d && canAskIt(d, host.win, byId(d.id))}<button type="button" class="btn sm press" onclick={() => openAccess(d.id, 'heavy_work')}>Ask {d.name}</button>{/if}
      </div>
    {/each}
    {@render wrong('device')}
    {#if !w.devices.length}
      <div class="row"><small class="grow">Pair another PC, laptop or server to let it do the work.</small>
        <button type="button" class="btn sm press" onclick={() => openSheet('settings', 'pair')}>Add a PC</button></div>
    {/if}
  </div>
  <p class="hint lead">Sound and text go straight to the device you choose, over your home network or Tailscale, encrypted all the way, and it keeps neither. When Tailscale goes through a relay, the relay can’t read them; it may only be slower. When it can’t be reached, {host.here} does the work.</p>

  <div class="group">
    <button type="button" class="row head press" id={adv ? undefined : 's-voice-work-claude'} aria-expanded={adv} aria-controls="work-adv" onclick={() => (adv = !adv)}>
      <Icon name="settings" /><span class="grow">Advanced<small>{advancedLine(w)}</small></span>
      <span class="chev" class:on={adv}><Icon name="chevron_down" size={16} /></span>
    </button>
  </div>
  {#if adv}
    <div class="adv" id="work-adv" transition:slide={{ duration: reduced() ? 0 : 220 }}>
      <h3 class="label">Each kind of work</h3>
      <div class="group">
        {#each w.kinds as k (k.id)}
          {@const l = kindLine(k, host.here, k.effective)}
          <div class="row"><Icon name={KIND_ICON[k.id]} /><span class="grow">{KIND_LABEL[k.id]}<small>{whereText(w, k, host.here)}</small>{#if l.text}<small class:err={l.tone === 'err'}>{l.text}</small>{/if}</span>
            <select class="input" aria-label="Where to run: {KIND_LABEL[k.id]}" value={k.where} disabled={busy}
              onchange={(e) => { const el = e.currentTarget as HTMLSelectElement, v = el.value; el.value = k.where; save(k.id, { where: { [k.id]: v } }, `${KIND_LABEL[k.id]}: ${!v ? SAME_LABEL.toLowerCase().replace('processing', 'Processing') : v === HERE ? host.here : named(v)}`); }}>
              {#each choicesOf(w, k) as c (c.id)}<option value={c.id} disabled={c.off}>{c.label}</option>{/each}
            </select></div>
          {@render wrong(k.id)}
        {/each}
      </div>
      {#if auto && w.devices.length}
        <h3 class="label">Auto tries them in this order</h3>
        <div class="group">
          {#each w.devices as d (d.id)}
            <div class="row"><Icon name={d.kind === 'laptop' || d.kind === 'server' ? d.kind : 'pc'} /><span class="grow">{d.name}{#if d.out}<small>Left out of Auto</small>{/if}</span>
              {#if !d.out}
                <button type="button" class="btn sm ghost press" aria-label="Try {d.name} earlier" disabled={busy || ids[0] === d.id} onclick={() => save('auto', { order: moved(ids, d.id, -1) }, `${d.name} is tried earlier`)}><span class="up"><Icon name="chevron_down" size={14} /></span></button>
                <button type="button" class="btn sm ghost press" aria-label="Try {d.name} later" disabled={busy || ids.at(-1) === d.id} onclick={() => save('auto', { order: moved(ids, d.id, 1) }, `${d.name} is tried later`)}><Icon name="chevron_down" size={14} /></button>
              {/if}
              <button type="button" class="switch" role="switch" aria-checked={!d.out} aria-label="Auto may use {d.name}" disabled={busy}
                onclick={() => save('auto', { out: d.out ? w!.devices.filter((x) => x.out && x.id !== d.id).map((x) => x.id) : [...w!.devices.filter((x) => x.out).map((x) => x.id), d.id] }, d.out ? `Auto may use ${d.name}` : `Auto leaves ${d.name} out`)}></button></div>
          {/each}
          {@render wrong('auto')}
        </div>
      {/if}
      {#if w.noClaude !== null}
        <h3 class="label">Claude</h3>
        <div class="group">
          <div class="row" id="s-voice-work-claude"><Icon name="lock" /><span class="grow">Keep Claude out<small>Nothing is sent to Claude: no questions, dictation cleanup, meeting answers or notes, here or for another device.</small></span>
            <button type="button" class="switch" role="switch" aria-checked={w.noClaude} aria-label="Keep Claude out" disabled={busy}
              onclick={() => save('claude', { noClaude: !w!.noClaude }, w!.noClaude ? 'Claude may be used again' : 'Claude is kept out')}></button></div>
          {@render wrong('claude')}
        </div>
        <p class="hint lead">Claude’s part goes to Anthropic whichever device runs it; a question may read that device’s Orbithread Notes when it lets {host.here} use its files.</p>
      {/if}
    </div>
  {/if}
{/if}

<style>
  .lead { padding: 0 4px 4px; }
  .adv { display: grid; gap: 8px; }
  .label { padding: 14px 4px 2px; }
  small { color: var(--muted); font-size: var(--fs-meta); }
  small.err { color: var(--bad, var(--err)); }
  .opt { padding: 0; }
  .opt > .btn { margin-right: 14px; flex: none; }
  .pick { flex: 1; min-width: 0; display: flex; align-items: center; gap: 12px; padding: 12px 14px; min-height: 52px; text-align: left; color: var(--text); }
  .pick .grow { flex: 1; min-width: 0; }
  .pick:hover:not([aria-disabled='true']) { background: var(--raised); }
  .pick[aria-disabled='true'] { cursor: default; }
  .off .pick > :global(.icon), .off .dot { opacity: .5; }
  .pick:focus-visible, .head:focus-visible { outline: 2px solid var(--live); outline-offset: -2px; }
  .dot { flex: none; width: 18px; height: 18px; border-radius: 50%; border: 2px solid var(--muted); transition: border var(--dur-snappy) ease; }
  .pick[aria-checked='true'] .dot { border: 5px solid var(--live); }
  .no { min-height: 0; }
  .head { width: 100%; text-align: left; color: var(--text); }
  .head:hover { background: var(--raised); }
  .chev { display: grid; color: var(--muted); transition: transform var(--dur-smooth) var(--ease-smooth); }
  .chev.on, .up { transform: rotate(180deg); }
  .up { display: inline-flex; }
  .row > select.input { flex: 0 1 auto; width: auto; min-width: 0; max-width: 260px; }
  @media (max-width: 560px) { .row > select.input { max-width: 50%; } }
</style>
