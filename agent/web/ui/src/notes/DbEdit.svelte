<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Create a database, or change an existing one's name and fields (docs/NOTES.md 2). A database is a folder with
  // _database.json; its rows are the notes in it. Removing a field here keeps the values in the rows' properties.
  import { untrack } from 'svelte';
  import { fade, fly } from 'svelte/transition';
  import Icon from '../components/Icon.svelte';
  import { FIELD_TYPES, cleanName, vault, type DB, type Field, type FieldType } from '../lib/notes.svelte';
  import { reduced, toast } from '../lib/ui.svelte';

  let { db = null, onclose }: { db?: DB | null; onclose: (saved?: DB) => void } = $props();
  const ms = (n: number) => (reduced() ? 0 : n);
  type F = { name: string; type: FieldType; options: string; default?: string }; // default: what a new row gets, kept as it is
  const init = untrack(() => db);
  let name = $state(init?.name || ''), desc = $state(init?.description || ''), busy = $state(false), err = $state('');
  let fields = $state<F[]>(init ? init.fields.map((f) => ({ name: f.name, type: f.type, options: (f.options || []).join(', '), default: f.default }))
    : [{ name: 'status', type: 'select', options: 'todo, doing, done' }, { name: 'due', type: 'date', options: '' }]);
  const folder = $derived(init ? init.path : `Databases/${cleanName(name) || 'Untitled'}`);

  async function save(e: Event) {
    e.preventDefault();
    if (!name.trim()) { err = 'Give it a name'; return; }
    busy = true; err = '';
    const fs: Field[] = fields.filter((f) => f.name.trim()).map((f) => ({ name: f.name.trim(), type: f.type,
      ...(f.type === 'select' || f.type === 'multi' ? { options: f.options.split(',').map((x) => x.trim()).filter(Boolean) } : {}), ...(f.default ? { default: f.default } : {}) }));
    try { const d = await vault.createDb(folder, name.trim(), fs, desc.trim()); toast(init ? 'Database saved' : `${d.name} created`); onclose(d); }
    catch (er) { err = (er as Error).message; }
    finally { busy = false; }
  }
  function key(e: KeyboardEvent) { if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); onclose(); } }
</script>

<div class="ask" role="presentation" onpointerdown={(e) => { if (e.target === e.currentTarget) onclose(); }} transition:fade={{ duration: ms(140) }}>
  <div class="box" role="dialog" aria-modal="true" aria-label={init ? 'Edit database' : 'New database'} tabindex="-1" onkeydown={key} transition:fly={{ y: 16, duration: ms(220), opacity: 0 }}>
  <form class="fm" onsubmit={save}>
    <h3><Icon name="database" size={18} />{init ? 'Edit database' : 'New database'}</h3>
    <!-- svelte-ignore a11y_autofocus -->
    <label class="lb">Name<input class="input" bind:value={name} placeholder="Tasks, Reading list, Contacts…" autofocus={!init} /></label>
    <label class="lb">Description <span class="muted">(optional, agents read it)</span><input class="input" bind:value={desc} placeholder="What goes in here" /></label>
    <p class="hint">Folder: <span class="mono">{folder}</span>. Every row is a note there; title, path and mtime are built in.</p>
    <div class="fl">
      {#each fields as f, i (i)}
        <div class="f">
          <input class="input" bind:value={f.name} placeholder="Field" aria-label="Field name" />
          <select class="input ty" bind:value={f.type} aria-label="Type">{#each FIELD_TYPES as t (t.id)}<option value={t.id}>{t.label}</option>{/each}</select>
          <button type="button" class="ib sm press" onclick={() => (fields = fields.filter((_, j) => j !== i))} aria-label="Remove field"><Icon name="close" size={14} /></button>
          {#if f.type === 'select' || f.type === 'multi'}<input class="input opts" bind:value={f.options} placeholder="Options, comma separated" aria-label="Options" />{/if}
        </div>
      {/each}
      <button type="button" class="btn sm ghost press add" onclick={() => (fields = [...fields, { name: '', type: 'text', options: '' }])}><Icon name="plus" size={14} />Field</button>
    </div>
    {#if err}<p class="err" role="alert">{err}</p>{/if}
    <div class="acts">
      <button type="button" class="btn sm ghost press" onclick={() => onclose()}>Cancel</button>
      <button type="submit" class="btn sm primary press" disabled={busy}>{init ? 'Save' : 'Create'}</button>
    </div>
  </form>
  </div>
</div>

<style>
  .ask { position: fixed; inset: 0; z-index: 70; background: color-mix(in srgb, var(--bg) 55%, transparent); backdrop-filter: blur(4px); display: flex; align-items: center; justify-content: center; padding: 16px; }
  .box { width: min(520px, 100%); max-height: calc(100vh - 32px); overflow: auto; padding: 18px; border-radius: 18px; background: var(--surface); border: 1px solid var(--line); box-shadow: 0 30px 70px -20px #000c; outline: none; }
  .fm { display: grid; gap: 12px; }
  h3 { display: flex; align-items: center; gap: 8px; font-size: 15px; font-weight: 600; }
  .lb { display: grid; gap: 5px; font-size: 13px; color: var(--muted); }
  .lb .input { color: var(--text); }
  .fl { display: grid; gap: 8px; }
  .f { display: grid; grid-template-columns: 1fr 130px auto; gap: 6px; align-items: center; }
  .opts { grid-column: 1 / 3; }
  .add { justify-self: start; }
  .acts { display: flex; justify-content: flex-end; gap: 8px; }
</style>
