<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Settings → Voice → Heavy work runs on (PROTOCOL 61, lib/work.ts): for each kind of heavy work, this computer,
  // Automatic or one of the paired computers; with Automatic, the devices in the order they're tried. Shown once a
  // computer is paired.
  import { onDestroy, onMount } from 'svelte';
  import Icon from './Icon.svelte';
  import { AUTO, choicesOf, deviceLine, getWork, KIND_LABEL, kindLine, moved, putWork, type Work, type WorkPatch } from '../lib/work';
  import { host } from '../lib/session.svelte';
  import { toast } from '../lib/ui.svelte';

  let w = $state<Work | null>(null), busy = $state(false), timer: ReturnType<typeof setInterval> | undefined;
  const load = () => getWork().then((x) => { if (!busy) w = x; }).catch(() => {});
  onMount(() => { load(); setTimeout(load, 1500); timer = setInterval(() => { if (!document.hidden) load(); }, 5000); });
  onDestroy(() => clearInterval(timer));
  const auto = $derived(!!w?.kinds.some((k) => k.where === AUTO)), away = $derived(!!w?.kinds.some((k) => k.where));
  const ids = $derived(w?.devices.filter((d) => !d.out).map((d) => d.id) ?? []);
  async function save(p: WorkPatch, msg: string) {
    busy = true;
    try { w = await putWork(p); toast(msg); } catch (e) { toast((e as Error).message, { error: true }); } finally { busy = false; }
    load();
  }
</script>

{#if w && (w.devices.length || away || w.noClaude)}
  <h3 class="label" id="s-voice-work">Heavy work runs on</h3>
  <div class="group">
    {#each w.kinds as k (k.id)}
      {@const l = kindLine(k, host.here)}
      <div class="row"><Icon name={k.id === 'dictation' ? 'mic' : k.id === 'meetings' ? 'call' : 'message'} /><span class="grow">{KIND_LABEL[k.id]}{#if l.text}<small class:err={l.tone === 'err'}>{l.text}</small>{/if}</span>
        <select class="input" aria-label="Where {KIND_LABEL[k.id].toLowerCase()} runs" value={k.where} disabled={busy}
          onchange={(e) => { const el = e.currentTarget as HTMLSelectElement, v = el.value; el.value = k.where; save({ where: { [k.id]: v } }, v ? `${KIND_LABEL[k.id]}: ${v === AUTO ? 'the best device each time' : w!.devices.find((d) => d.id === v)?.name ?? v}` : `${KIND_LABEL[k.id]}: on ${host.here}`); }}>
          {#each choicesOf(w, k, host.here) as c (c.id)}<option value={c.id} disabled={c.off}>{c.label}</option>{/each}
        </select></div>
    {/each}
    {#each w.devices as d (d.id)}
      {@const l = deviceLine(d)}
      <div class="row dev"><Icon name="server" /><span class="grow">{d.name}<small class:err={l.tone === 'err' && away}>{d.out ? 'Left out of Automatic. ' : ''}{l.text}</small></span>
        {#if auto}
          {#if !d.out}
            <button type="button" class="btn sm ghost press" aria-label="Try {d.name} earlier" disabled={busy || ids[0] === d.id} onclick={() => save({ order: moved(ids, d.id, -1) }, `${d.name} is tried earlier`)}><span class="up"><Icon name="chevron_down" size={14} /></span></button>
            <button type="button" class="btn sm ghost press" aria-label="Try {d.name} later" disabled={busy || ids.at(-1) === d.id} onclick={() => save({ order: moved(ids, d.id, 1) }, `${d.name} is tried later`)}><Icon name="chevron_down" size={14} /></button>
          {/if}
          <button type="button" class="switch" role="switch" aria-checked={!d.out} aria-label="Automatic may use {d.name}" disabled={busy}
            onclick={() => save({ out: d.out ? w!.devices.filter((x) => x.out && x.id !== d.id).map((x) => x.id) : [...w!.devices.filter((x) => x.out).map((x) => x.id), d.id] }, d.out ? `Automatic may use ${d.name}` : `Automatic leaves ${d.name} out`)}></button>
        {/if}</div>
    {/each}
    {#if w.noClaude !== null}
      <div class="row" id="s-voice-work-claude"><Icon name="lock" /><span class="grow">Keep Claude out<small>Nothing is sent to Claude: no questions, dictation cleanup, meeting answers or notes, here or for another device.</small></span>
        <button type="button" class="switch" role="switch" aria-checked={w.noClaude} aria-label="Keep Claude out" disabled={busy}
          onclick={() => save({ noClaude: !w!.noClaude }, w!.noClaude ? 'Claude may be used again' : 'Claude is kept out')}></button></div>
    {/if}
    <div class="row"><span class="grow"><small>Sound and text go straight to the device you choose, over your home network or Tailscale, encrypted all the way, and it keeps neither. Nothing is sent while Tailscale reports a relay on the way. When it can’t be reached, {host.here} does the work.{#if w.kinds.some((k) => k.id === 'prompts')}{' '}Claude’s part goes to Anthropic whichever device runs it; a question may read that device’s Orbithread Notes when it lets {host.here} use its files.{/if}</small></span></div>
  </div>
{/if}

<style>
  .label { padding: 14px 4px 2px; scroll-margin-top: 8px; }
  small { color: var(--muted); font-size: var(--fs-meta); }
  small.err { color: var(--bad, var(--err)); }
  .row > select.input { flex: 0 1 auto; width: auto; min-width: 0; max-width: 260px; }
  .up { display: inline-flex; transform: rotate(180deg); }
  @media (max-width: 560px) { .row > select.input { max-width: 55%; } }
</style>
