<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  import { onMount, tick } from 'svelte';
  import Icon from './Icon.svelte';
  import {
    addExtension, getExtensions, openExtension, readManifest, removeExtension, saveExtension, scheduleProblem,
    type ExtensionList, type ExtensionManifest, type IslandExtension, type ReminderSchedule,
  } from '../lib/islandExtensions';

  const importing = ':import'; // Separate from the agent's installation keys.
  let picker = $state<HTMLInputElement>(), preview = $state<HTMLElement>();
  let pending = $state.raw<ExtensionManifest | null>(null);
  let list = $state<IslandExtension[] | null>(null);
  let drafts = $state<Record<string, ReminderSchedule>>({});
  let busy = $state(''), status = $state(''), confirming = $state('');
  let error = $state<{ id: string; message: string }>();

  function updateRows(extensions: IslandExtension[], reset = '') {
    list = extensions;
    // A replacement with the same manifest ID must not inherit a draft or pending confirmation.
    drafts = Object.fromEntries(list.map(ext => [
      ext.instance, ext.instance !== reset && drafts[ext.instance] ? drafts[ext.instance] : { ...ext.schedule },
    ]));
    if (!list.some(ext => ext.instance === confirming)) confirming = '';
  }

  async function run(id: string, message: string, request: () => Promise<ExtensionList | void>) {
    busy = id;
    status = message;
    error = undefined;
    try {
      const result = await request();
      if (result) {
        updateRows(result.extensions, id);
        if (id === importing) pending = null;
        confirming = '';
      }
    } catch (e) {
      // A failed profile deletion has already revoked the action. Also reconcile
      // stale tabs without discarding edits to other installed sites.
      if (id && id !== importing) {
        const current = await getExtensions().catch(() => null);
        if (current) {
          updateRows(current.extensions);
          if (!current.extensions.some(ext => ext.instance === id)) id = importing;
        }
      }
      error = { id, message: (e as Error).message };
    } finally {
      busy = status = '';
    }
  }

  function pick() {
    const file = picker?.files?.[0];
    if (!file || !picker) return;
    picker.value = '';
    run(importing, 'Reading extension…', async () => {
      const manifest = await readManifest(file);
      if (list?.some(ext => ext.id === manifest.id)) throw new Error('An extension with this ID is already installed.');
      pending = manifest;
      await tick();
      preview?.focus();
    });
  }

  const load = () => run('', 'Loading extensions…', getExtensions);
  onMount(load);
  const save = (ext: IslandExtension, enabled: boolean, schedule = ext.schedule) =>
    run(ext.instance, 'Saving…', () => saveExtension(ext.instance, enabled, schedule));
</script>

<div class="group">
  {#if !list}
    <div class="row">
      {#if error}
        <span class="grow err" role="alert">Could not load extensions. {error.message}</span>
        <button type="button" class="btn sm press" onclick={load}>Try again</button>
      {:else}<span class="hint" role="status">{status}</span>{/if}
    </div>
  {:else}
    {#if pending}
      {@const manifest = pending}
      <div class="row confirm">
        <div class="grow" tabindex="-1" bind:this={preview}>
          Add <bdi>{manifest.name}</bdi>?
          <dl>
            <dt>Destination</dt>
            <dd class="mono" dir="ltr">{manifest.url}</dd>
            <dt>Extra sign-in hosts</dt>
            <dd class="mono" dir="ltr">{manifest.loginHosts?.join(', ') || 'None'}</dd>
            <dt>Action label</dt>
            <dd><bdi>{manifest.title}</bdi></dd>
          </dl>
          <small>Adding this extension turns on the action in the Island. The site opens only when you choose the action. Scheduled reminders stay off.</small>
        </div>
        <button type="button" class="btn sm press" disabled={!!busy} onclick={() => { pending = null; error = undefined; }}>Cancel</button>
        <button type="button" class="btn sm primary press" disabled={!!busy}
          onclick={() => run(importing, 'Adding extension…', () => addExtension(manifest))}>Add</button>
      </div>
    {:else}
      <div class="row">
        <span class="grow">{list.length ? 'Add another site' : 'No extensions installed.'}
          <small>Choose a local JSON manifest up to 16 KiB.</small>
        </span>
        <button type="button" class="btn sm press" disabled={!!busy} onclick={() => picker?.click()}><Icon name="plus" size={14} />Add extension…</button>
        <input type="file" accept=".json,application/json" hidden bind:this={picker} onchange={pick} />
      </div>
    {/if}
    {#if busy === importing}<div class="row hint" role="status">{status}</div>{/if}
    {#if error?.id === importing}<div class="row err" role="alert">{error.message}</div>{/if}
    {#each list as ext (ext.instance)}
      <div class="row">
        <Icon name="puzzle" />
        <span class="grow"><bdi>{ext.name}</bdi><small dir="ltr">{ext.url}</small></span>
        <button type="button" class="switch" role="switch" aria-checked={ext.enabled} aria-label={ext.name} disabled={!!busy}
          onclick={() => save(ext, !ext.enabled)}></button>
      </div>
      {#if confirming === ext.instance}
        <div class="row confirm">
          <span class="grow" role="alert">Remove <bdi>{ext.name}</bdi>?<small>This clears the extension's sign-in and site data on this Mac. Your browser keeps its data.</small></span>
          <button type="button" class="btn sm press" disabled={!!busy} onclick={() => confirming = ''}>Cancel</button>
          <button type="button" class="btn sm danger press" disabled={!!busy} onclick={() => run(ext.instance, 'Removing…', () => removeExtension(ext.instance))}>Remove</button>
        </div>
      {:else}
        <div class="row actions">
          <button type="button" class="btn sm press" disabled={!!busy || !ext.enabled}
            onclick={() => run(ext.instance, 'Opening…', () => openExtension(ext.instance))}><Icon name="play" size={14} />{ext.title}</button>
          <button type="button" class="btn sm ghost danger press" disabled={!!busy} aria-label="Remove {ext.name}"
            onclick={() => confirming = ext.instance}><Icon name="trash" size={14} />Remove</button>
        </div>
      {/if}
      {#if ext.enabled}
        {@const s = ext.schedule}
        <div class="row">
          <Icon name="bell" />
          <span class="grow">Scheduled reminders<small>This Mac spaces reminders evenly across the window without contacting the site.</small></span>
          <button type="button" class="switch" role="switch" aria-checked={s.enabled} aria-label="Scheduled reminders for {ext.name}" disabled={!!busy}
            onclick={() => save(ext, true, { ...s, enabled: !s.enabled })}></button>
        </div>
        {#if s.enabled}
          {@const d = drafts[ext.instance]}
          {@const problem = scheduleProblem(d)}
          {@const changed = d.start !== s.start || d.end !== s.end || d.limit !== s.limit || d.gapMinutes !== s.gapMinutes}
          <form class="row" onsubmit={(e) => { e.preventDefault(); if (changed && !problem && !busy) save(ext, true, d); }}>
            <div class="fields">
              <label>Start<input class="input" type="time" required disabled={!!busy} bind:value={d.start} /></label>
              <label>End{d.start && d.end && d.end < d.start ? ' next day' : ''}<input class="input" type="time" required disabled={!!busy} bind:value={d.end} /></label>
              <label>Daily limit<input class="input" type="number" min="1" max="6" required disabled={!!busy} bind:value={d.limit} /></label>
              <label>Minimum gap in minutes<input class="input" type="number" min="15" max="360" required disabled={!!busy} bind:value={d.gapMinutes} /></label>
            </div>
            {#if problem}<span class="err" role="alert">{problem}</span>{/if}
            {#if changed}
              <button type="submit" class="btn sm primary press" disabled={!!busy || !!problem}>Save schedule</button>
              <button type="button" class="btn sm press" disabled={!!busy} onclick={() => drafts[ext.instance] = { ...s }}>Cancel</button>
            {/if}
          </form>
        {/if}
      {/if}
      {#if error?.id === ext.instance}<div class="row err" role="alert">{error.message}</div>{/if}
      {#if busy === ext.instance}<div class="row hint" role="status">{status}</div>{/if}
    {/each}
  {/if}
</div>

<style>
  .row > :global(.icon) { color: var(--muted); }
  .row { overflow-wrap: anywhere; }
  .actions .btn { white-space: normal; }
  dl { display: grid; gap: 4px; margin: 12px 0; }
  dt { color: var(--muted); font-size: var(--fs-meta); }
  dd { margin: 0; min-width: 0; }
  dd + dt { margin-top: 4px; }
  .actions { justify-content: space-between; }
  .confirm > .grow { flex-basis: 100%; }
  .fields { width: 100%; display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 12px; }
  label { display: grid; align-content: end; gap: 4px; font-size: var(--fs-meta); color: var(--muted); min-width: 0; }
  .input { min-width: 0; padding: 4px 8px; font-size: var(--fs-body); }
</style>
