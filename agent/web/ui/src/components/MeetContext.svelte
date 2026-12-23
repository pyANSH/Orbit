<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Context for Claude (lib/meetcontext.ts), on the Meetings page: a text (saved as it is typed) and files, for the
  // next meeting or the one on. It empties when a recorded meeting ends: the meeting keeps them.
  import { onDestroy, onMount, untrack } from 'svelte';
  import Icon from './Icon.svelte';
  import { addContextFile, contextLine, dropContext, FILES, getContext, saveContext, type MeetContext } from '../lib/meetcontext';
  import { fmtSize, vaultLive } from '../lib/notes.svelte';
  import { toast } from '../lib/ui.svelte';

  let { on = false }: { on?: boolean } = $props();
  let ctx = $state<MeetContext | null>(null), text = $state(''), dirty = $state(false), adding = $state(0), over = $state(false);
  let input = $state<HTMLInputElement>(), timer: ReturnType<typeof setTimeout> | undefined, saving: Promise<void> | null = null;
  const some = $derived(!!ctx && (!!text.trim() || ctx.files.length > 0));

  function take(c: MeetContext) { ctx = c; if (!dirty) text = c.text; }
  const failed = (e: unknown) => toast((e as Error).message, { error: true });
  async function load() { try { take(await getContext()); } catch { /* an older Orbit, or not reachable: as it was */ } }

  function typed() { dirty = true; clearTimeout(timer); timer = setTimeout(save, 800); }
  async function save() {
    clearTimeout(timer);
    while (saving) await saving;
    if (!dirty) return;
    const t = text;
    saving = (async () => {
      try { const c = await saveContext(t); if (text === t) dirty = false; take(c); } catch (e) { failed(e); }
    })();
    await saving;
    saving = null;
  }
  async function add(files: FileList | File[] | null | undefined) {
    const list = [...(files || [])];
    adding += list.length;
    for (const f of list) {
      try { take(await addContextFile(f)); } catch (e) { failed(e); } finally { adding--; }
    }
    if (input) input.value = '';
  }
  async function drop(name = '') {
    if (!name) { await save(); dirty = false; }
    try { take(await dropContext(name)); } catch (e) { failed(e); }
  }

  onMount(load);
  onDestroy(() => { if (dirty) void save(); });
  // again when a meeting starts or ends, and when the vault changes (a file put there in Notes or by an agent)
  $effect(() => { void on; void vaultLive.tick; untrack(load); });
</script>

{#if ctx}
  <section class="ctx" class:over aria-label="Context for Claude" ondragover={(e) => { if (e.dataTransfer?.types.includes('Files')) { e.preventDefault(); over = true; } }}
    ondragleave={() => (over = false)} ondrop={(e) => { e.preventDefault(); e.stopPropagation(); over = false; void add(e.dataTransfer?.files); }}>
    <div class="head">
      <label for="meet-ctx">Context for Claude</label>
      {#if some}<button type="button" class="btn sm ghost press" onclick={() => drop()}>Clear</button>{/if}
      <button type="button" class="btn sm press" disabled={adding > 0} onclick={() => input?.click()}><Icon name="plus" size={15} />{adding ? 'Adding…' : 'Add files'}</button>
    </div>
    <textarea id="meet-ctx" class="input" rows="3" maxlength="200000" bind:value={text} oninput={typed} onblur={save}
      placeholder="What is it about, who is in it, what should Claude know?"></textarea>
    {#if ctx.files.length}
      <ul>
        {#each ctx.files as f (f.name)}
          <li>
            <Icon name="file" size={15} /><span class="nm" title={f.name}>{f.name}</span>
            <small class:bad={!f.read}>{f.read ? fmtSize(f.size) : 'Claude can’t read this'}</small>
            <button type="button" class="x press" aria-label="Remove {f.name}" title="Remove" onclick={() => drop(f.name)}><Icon name="close" size={14} /></button>
          </li>
        {/each}
      </ul>
    {/if}
    <small class="hint">{contextLine({ ...ctx, text }, on)}</small>
    <input bind:this={input} type="file" multiple accept={FILES} hidden onchange={() => add(input?.files)} />
  </section>
{/if}

<style>
  .ctx { display: grid; gap: 8px; padding: 12px 14px; border-radius: var(--r-card); background: var(--surface); }
  .ctx.over { outline: 2px dashed var(--live); outline-offset: -2px; }
  .head { display: flex; align-items: center; gap: 6px; }
  .head label { flex: 1; font-weight: 600; font-size: 14px; }
  textarea { width: 100%; min-height: 64px; max-height: 40vh; resize: vertical; field-sizing: content; line-height: 1.45; }
  ul { list-style: none; margin: 0; padding: 0; display: grid; gap: 2px; }
  li { display: flex; align-items: center; gap: 8px; min-height: 30px; font-size: 13px; }
  .nm { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  small { color: var(--muted); font-size: var(--fs-meta); }
  .bad { color: var(--warn); }
  .x { display: grid; place-items: center; width: 28px; height: 28px; border-radius: 8px; color: var(--muted); flex: none; }
  .x:hover { background: var(--raised); color: var(--text); }
</style>
