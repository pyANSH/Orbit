<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Settings → Settings file (lib/settingsfile.ts): export every setting as JSON, import one after seeing what it
  // changes, and copy a prompt that tells an AI agent how to change them.
  import { tick } from 'svelte';
  import Icon from './Icon.svelte';
  import { applyDoc, getDoc, getPrompt, parseDoc, previewDoc, show, type SettingsDoc, type SettingsPlan } from '../lib/settingsfile';
  import { toast } from '../lib/ui.svelte';

  let { onapplied }: { onapplied: () => void } = $props();
  let text = $state(''), open = $state(false), busy = $state(false), err = $state('');
  let doc = $state.raw<SettingsDoc | null>(null), plan = $state.raw<SettingsPlan | null>(null);
  let picker = $state<HTMLInputElement>(), head = $state<HTMLElement>();

  const run = async (f: () => Promise<void>) => {
    busy = true; err = '';
    try { await f(); } catch (e) { err = (e as Error).message; } finally { busy = false; }
  };
  const copyText = async (v: string) => { try { await navigator.clipboard.writeText(v); } catch { throw new Error('Couldn’t copy. Click the window and try again.'); } toast('Copied'); };
  const asText = async () => JSON.stringify(await getDoc(), null, 2);
  const download = () => run(async () => {
    const url = URL.createObjectURL(new Blob([await asText()], { type: 'application/json' }));
    const a = Object.assign(document.createElement('a'), { href: url, download: 'orbit-settings.json' });
    a.click();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
  });
  const copy = () => run(async () => { await copyText(await asText()); });
  const prompt = () => run(async () => { await copyText(await getPrompt()); });

  const preview = () => run(async () => {
    plan = null;
    const d = parseDoc(text);
    const p = await previewDoc(d);
    doc = d; plan = p;
    tick().then(() => head?.focus());
  });
  async function pick(e: Event) {
    const el = e.currentTarget as HTMLInputElement, f = el.files?.[0];
    el.value = '';
    if (!f) return;
    if (f.size > 1 << 20) { err = 'That file is too big to be a settings file'; return; }
    text = await f.text(); open = true;
    preview();
  }
  const apply = () => run(async () => {
    if (!doc) return;
    const p = await applyDoc(doc);
    close();
    toast(p.changes.length === 1 ? '1 setting changed' : `${p.changes.length} settings changed`);
    onapplied();
  });
  function close() { open = false; text = ''; doc = null; plan = null; err = ''; }
</script>

<p class="hint lead">Every setting in one JSON file, also the ones without a row here. Passwords, keys, paired devices and permissions are never in it.</p>
<div class="group">
  <div class="row wrap" id="s-file-export"><Icon name="download" /><span class="grow">Export<small>A copy of your settings as they are now.</small></span>
    <span class="acts"><button type="button" class="btn sm press" disabled={busy} onclick={copy}><Icon name="copy" size={14} />Copy</button>
      <button type="button" class="btn sm press" disabled={busy} onclick={download}><Icon name="download" size={14} />Save file</button></span></div>
  <div class="row wrap" id="s-file-import"><Icon name="upload" /><span class="grow">Import<small>You see what changes before anything does.</small></span>
    <span class="acts"><button type="button" class="btn sm press" aria-expanded={open} onclick={() => (open ? close() : (open = true))}><Icon name="clipboard" size={14} />Paste</button>
      <button type="button" class="btn sm press" disabled={busy} onclick={() => picker?.click()}><Icon name="file" size={14} />Pick a file</button></span>
    <input type="file" accept=".json,application/json" hidden bind:this={picker} onchange={pick} /></div>
  {#if open}
    <form class="row paste" onsubmit={(e) => { e.preventDefault(); preview(); }}>
      <textarea class="input mono" rows="7" bind:value={text} oninput={() => { plan = null; doc = null; err = ''; }} aria-label="Settings to import" placeholder={'{ "orbit": "settings", "version": 1, "settings": { … } }'} spellcheck="false"></textarea>
      {#if !plan}<button class="btn sm primary press" disabled={busy || !text.trim()}>Show what changes</button>{/if}
      <button type="button" class="btn sm ghost press" onclick={close}>Cancel</button>
    </form>
  {/if}
  <div class="row wrap" id="s-file-prompt"><Icon name="sparkles" /><span class="grow">Let an AI agent do it<small>Copy a prompt, give it to any AI agent and say what you want. Paste its answer in Import.</small></span>
    <button type="button" class="btn sm press" disabled={busy} onclick={prompt}><Icon name="copy" size={14} />Copy prompt</button></div>
</div>
{#if err}<p class="err" role="alert">{err}</p>{/if}

{#if plan}
  <h3 class="label" tabindex="-1" bind:this={head}>{plan.changes.length === 0 ? 'Nothing changes' : plan.changes.length === 1 ? '1 setting changes' : `${plan.changes.length} settings change`}</h3>
  {#if plan.changes.length}
    <div class="group">
      {#each plan.changes as c (c.key)}<div class="row ch"><code class="grow">{c.key}</code><span class="ft"><s>{show(c.from)}</s><Icon name="chevron_right" size={14} /><b>{show(c.to)}</b></span></div>{/each}
      <div class="row"><small class="grow">Nothing has changed yet.</small><button type="button" class="btn sm primary press" disabled={busy} onclick={apply}>Apply</button></div>
    </div>
  {/if}
  {#if plan.skipped.length}
    <h3 class="label">Left out</h3>
    <div class="group">{#each plan.skipped as s (s.key)}<div class="row ch"><code class="grow">{s.key}</code><small>{s.why}</small></div>{/each}</div>
  {/if}
{/if}

<style>
  .lead { padding: 0 4px 4px; }
  .wrap, .paste, .ch { flex-wrap: wrap; }
  .wrap > .grow { flex: 1 1 200px; }
  .acts { display: inline-flex; flex-wrap: wrap; gap: 6px; }
  textarea { flex: 1 1 100%; min-width: 0; resize: vertical; font-size: 12px; }
  code { font-size: 12.5px; overflow-wrap: anywhere; }
  .ft { display: inline-flex; align-items: center; flex-wrap: wrap; gap: 4px; font-size: 13px; overflow-wrap: anywhere; }
  .ft s { color: var(--muted); text-decoration: none; }
  .ft b { font-weight: 500; }
  h3:focus { outline: none; }
</style>
