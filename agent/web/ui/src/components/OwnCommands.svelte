<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Quick search → Your own commands: a phrase and what it runs (GET|PUT /api/voice "custom" and "targets"). Typed in
  // quick search or said to Orbit. "Did you mean…?" answers Orbit learned are in the list too.
  import { onMount } from 'svelte';
  import Icon from './Icon.svelte';
  import { getVoice, putVoice, type VoiceSettings } from '../lib/voice';
  import { toast } from '../lib/ui.svelte';

  let v = $state<VoiceSettings | null>(null), busy = $state(false), phrase = $state(''), target = $state('');
  onMount(() => { getVoice().then((x) => (v = x)).catch(() => { /* no voice here: no list */ }); });
  const body = (list: { phrase: string; target: string }[]) => list.map(({ phrase, target }) => ({ phrase, target }));
  async function save(custom: { phrase: string; target: string }[], msg: string) {
    busy = true;
    try { v = await putVoice({ custom }); toast(msg); return true; }
    catch (e) { toast((e as Error).message, { error: true }); return false; } finally { busy = false; }
  }
  async function add(e: SubmitEvent) {
    e.preventDefault();
    const p = phrase.trim();
    if (!v || !p || !target) return;
    if (await save([...body(v.custom), { phrase: p, target }], `Added “${p}”`)) { phrase = ''; target = ''; }
  }
  const remove = (i: number) => v && save(body(v.custom.filter((_, j) => j !== i)), 'Command removed');
</script>

{#if v}
  <h3 class="label" id="s-voice-own">Your own commands</h3>
  <div class="group">
    <div class="row"><span class="grow"><small>Add a phrase and pick what it runs. Type it in quick search, or say “Orbit” and the phrase.</small></span></div>
    {#each v.custom as c, i (c.phrase + c.target)}
      <div class="row"><span class="grow">“{c.phrase}”<small>runs {c.label || c.target}{#if c.learned}{' '}· learned from your answer{/if}</small></span>
        <button type="button" class="btn sm ghost press" aria-label={`Remove “${c.phrase}”`} disabled={busy} onclick={() => remove(i)}><Icon name="close" size={14} /></button></div>
    {/each}
    <form class="row add" onsubmit={add}>
      <input class="input" bind:value={phrase} placeholder="Phrase, e.g. game time" maxlength="80" aria-label="Phrase" />
      <span class="pick"><select class="input" bind:value={target} aria-label="What it runs">
        <option value="" disabled>Runs…</option>
        {#each v.targets as t (t.id)}<option value={t.id}>{t.label}</option>{/each}
      </select>
      <button class="btn sm primary press" disabled={busy || !phrase.trim() || !target}>Add</button></span>
    </form>
  </div>
{/if}

<style>
  .add { gap: 8px; flex-wrap: wrap; }
  .add .input { flex: 1 1 14em; min-width: 0; }
  .add .pick { display: flex; gap: 8px; flex: 1 1 12em; min-width: 0; }
  .add .pick .input { flex: 1 1 0; }
</style>
