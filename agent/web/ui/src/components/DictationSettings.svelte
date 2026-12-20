<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Settings → Voice → Dictation (PROTOCOL 49.18, lib/dictate.ts), while it's on: Claude's cleanup with its model on the
  // same row, and Your words. Its check box and speech model are in the Voice table (VoiceSettings.svelte), its shortcuts
  // on the Keyboard shortcuts page; what's dictated is always copied too and shown at the pointer.
  import Icon from './Icon.svelte';
  import ClaudeModelPick from './ClaudeModelPick.svelte'; // Claude's cleanup (PROTOCOL 49.20)
  import DictWords from './DictWords.svelte';
  import { dictOf, putDictation, type Dictation, type DictPatch } from '../lib/dictate';
  import { CLEAN_SENDS, cleanHint, modelLabel } from '../lib/voicekey';
  import { openSheet, toast } from '../lib/ui.svelte';

  let { d = $bindable() }: { d: Dictation | null } = $props();
  let busy = $state(false);
  const ch = $derived(cleanHint(!!d?.clean, !!d?.found));
  async function save(p: DictPatch, msg: string) {
    busy = true;
    try { d = dictOf(await putDictation(p)); toast(msg); } catch (e) { toast((e as Error).message, { error: true }); } finally { busy = false; }
  }
</script>

{#if d}
  <h3 class="label">Dictation</h3>
  <div class="group">
    <div class="row clean" id="s-voice-dictate-clean"><Icon name="sparkles" /><span class="grow">Clean up with Claude<small class:err={ch.tone === 'err'}>{ch.text}</small>{#if d.clean}<small>{CLEAN_SENDS}</small>{/if}</span>
      {#if d.clean}<span class="pick"><ClaudeModelPick saved={d.cleanModel} def={d.fastModel} label="Model for the cleanup" disabled={busy}
        onsave={(m) => save({ cleanModel: m }, `The cleanup uses ${modelLabel(m || d!.fastModel)}`)} /></span>{/if}
      <button type="button" class="switch" role="switch" aria-checked={d.clean} aria-label="Clean up with Claude" disabled={busy || (!d.clean && !d.found)}
        onclick={() => d && save({ clean: !d.clean }, d.clean ? 'Claude’s cleanup off' : 'Claude cleans up what you dictate')}></button></div>
    <DictWords />
    <div class="row"><Icon name="keyboard" /><span class="grow">Dictation shortcuts</span><button type="button" class="btn sm press" onclick={() => openSheet('settings', 'keys')}>Keyboard shortcuts</button></div>
  </div>
{/if}

<style>
  .label { padding: 14px 4px 2px; }
  small.err { color: var(--bad, var(--err)); }
  .pick { flex: none; width: 170px; }
  @media (max-width: 560px) { .clean { flex-wrap: wrap; } .clean .grow { flex: 1 1 60%; } .pick { order: 3; flex: 1 1 100%; width: auto; padding-left: 32px; } }
</style>
