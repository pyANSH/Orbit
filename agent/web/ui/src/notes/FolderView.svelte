<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // A folder (or the whole vault): what's in it as a list or a grid (images show as thumbnails), new note /
  // folder, and the ways to bring things in — upload files, import a folder or a .zip, or drop them anywhere
  // (Notes.svelte runs the import; folders shown here are drop targets). Everything lands in the vault, so it
  // reaches every paired PC.
  import { untrack } from 'svelte';
  import Icon from '../components/Icon.svelte';
  import Menu, { type MenuItem } from './Menu.svelte';
  import { isImagePath } from '../lib/markdown';
  import { baseName, fileIcon, fileUrl, fmtSize, fmtWhen, hiddenFile, labelOf, parentOf, vault, type Entry } from '../lib/notes.svelte';
  import { toast } from '../lib/ui.svelte';

  type AskFn = (o: { title: string; text?: string; value?: string; ok?: string; danger?: boolean; field?: boolean }) => Promise<string | null>;
  let { path, entries, loaded = true, now = Date.now(), dbs = [], drop = null, onbook, onopen, onnew, onimport, ongone, ask }: {
    path: string; entries: Entry[]; loaded?: boolean; now?: number; dbs?: string[]; drop?: string | null; onbook?: () => void; onopen: (p: string) => void; onnew: (folder: string, kind: 'note' | 'folder') => void;
    onimport: (kind: 'files' | 'folder' | 'zip') => void; ongone: (newPath?: string) => void; ask: AskFn;
  } = $props();

  const pref = (k: string) => { try { return localStorage.getItem(k); } catch { return null; } };
  const kids = $derived(entries.filter((e) => parentOf(e.path).toLowerCase() === path.toLowerCase() && !hiddenFile(e.path))
    .sort((a, b) => (a.kind === 'folder') !== (b.kind === 'folder') ? (a.kind === 'folder' ? -1 : 1) : a.kind === 'folder' ? a.path.localeCompare(b.path, undefined, { numeric: true, sensitivity: 'base' }) : (b.mtime || 0) - (a.mtime || 0)));
  const inside = $derived.by(() => { const m = new Map<string, number>(), pre = path ? `${path.toLowerCase()}/` : ''; for (const e of entries) { if (e.kind === 'folder' || !e.path.toLowerCase().startsWith(pre)) continue; const rest = e.path.slice(pre.length), i = rest.indexOf('/'); if (i > 0) m.set(rest.slice(0, i).toLowerCase(), (m.get(rest.slice(0, i).toLowerCase()) || 0) + 1); } return m; });
  const dbSet = $derived(new Set(dbs.map((d) => d.toLowerCase())));
  const hasNotes = $derived(!!path && !dbSet.has(path.toLowerCase()) && entries.some((e) => e.kind === 'note' && e.path.toLowerCase().startsWith(`${path.toLowerCase()}/`)));
  const pictures = $derived(kids.filter((e) => e.kind === 'file' && isImagePath(e.path)).length);
  // a folder of pictures opens as a grid; the choice made by hand is remembered
  let chosen = $state(untrack(() => pref('orbit.notes.grid')));
  const grid = $derived(chosen ? chosen === '1' : pictures > 0 && pictures >= kids.length / 2);
  let menu = $state(false), broken = $state<Record<string, boolean>>({});
  function setGrid(on: boolean) { chosen = on ? '1' : '0'; try { localStorage.setItem('orbit.notes.grid', chosen); } catch { /* private mode */ } }
  const crumbs = $derived(path ? path.split('/').slice(0, -1) : []);
  const meta = (e: Entry) => (e.kind === 'folder' ? (inside.get(baseName(e.path).toLowerCase()) ? `${inside.get(baseName(e.path).toLowerCase())} inside` : 'Empty') : e.kind === 'file' ? `${fmtSize(e.size)} · ${fmtWhen(e.mtime, now)}` : fmtWhen(e.mtime, now));
  const icon = (e: Entry) => (e.kind === 'folder' && dbSet.has(e.path.toLowerCase()) ? 'database' : fileIcon(e));

  const items: MenuItem[] = [
    { id: 'files', label: 'Upload files…', icon: 'upload' },
    { id: 'folder', label: 'Import folder…', icon: 'folder_up' },
    { id: 'zip', label: 'Import .zip (Notion / Obsidian export)…', icon: 'archive' },
  ];

  async function rename() {
    const v = await ask({ title: 'Rename folder', text: 'Everything inside moves with it.', value: path, ok: 'Rename' });
    if (!v || v === path) return;
    try { await vault.move(path, v); ongone(v); } catch (e) { toast((e as Error).message, { error: true }); }
  }
  async function remove() {
    const v = await ask({ title: `Delete ${baseName(path)} and everything in it?`, text: 'It moves to the vault’s .trash folder on this PC, and is deleted on your other PCs.', ok: 'Delete', danger: true, field: false });
    if (v === null) return;
    try { await vault.del(path); toast('Moved to the trash'); ongone(); } catch (e) { toast((e as Error).message, { error: true }); }
  }
</script>

<div class="fo nview" role="region" aria-label={path || 'Vault'} data-drop={path}>
  {#if crumbs.length}
    <nav class="crumb" aria-label="Folder">{#each crumbs as c, i (i)}<button type="button" onclick={() => onopen(crumbs.slice(0, i + 1).join('/'))}>{c}</button><span aria-hidden="true">/</span>{/each}</nav>
  {/if}
  <div class="bar">
    <h1><Icon name="folder" size={20} /><span>{path ? baseName(path) : 'All notes and files'}</span></h1>
    {#if path}
      <button type="button" class="ib sm press" onclick={rename} aria-label="Rename or move" title="Rename or move"><Icon name="edit" size={16} /></button>
      <button type="button" class="ib sm press" onclick={remove} aria-label="Delete folder" title="Delete folder"><Icon name="trash" size={16} /></button>
    {/if}
  </div>
  <div class="acts">
    <button type="button" class="btn sm primary press" onclick={() => onnew(path, 'note')}><Icon name="plus" size={14} />Note</button>
    <button type="button" class="btn sm press" onclick={() => onnew(path, 'folder')}><Icon name="folder_plus" size={14} />Folder</button>
    <div class="mw">
      <button type="button" class="btn sm press" onclick={() => (menu = !menu)} aria-haspopup="menu" aria-expanded={menu}><Icon name="upload" size={14} />Import<Icon name="chevron_down" size={12} /></button>
      {#if menu}<Menu label="Import" {items} align="left" onpick={(id) => onimport(id as 'files' | 'folder' | 'zip')} onclose={() => (menu = false)} />{/if}
    </div>
    {#if hasNotes && onbook}<button type="button" class="btn sm press" onclick={onbook} title="Every note in this folder and its folders, page after page"><Icon name="book" size={14} />Read as a book</button>{/if}
    <span class="grow"></span>
    <div class="seg" role="radiogroup" aria-label="Layout">
      <button type="button" role="radio" aria-checked={!grid} aria-label="List" title="List" onclick={() => setGrid(false)}><Icon name="list" size={14} /></button>
      <button type="button" role="radio" aria-checked={grid} aria-label="Grid" title="Grid" onclick={() => setGrid(true)}><Icon name="grid" size={14} /></button>
    </div>
  </div>

  {#if !loaded}
    <div class="list"><span class="nsk row"></span><span class="nsk row"></span><span class="nsk row"></span><span class="nsk row"></span></div>
  {:else if kids.length && grid}
    <ul class="grid">
      {#each kids as e (e.path)}
        {@const pic = e.kind === 'file' && isImagePath(e.path) && !broken[e.path]}
        <li><button type="button" class="card press" class:drop={drop === e.path && e.kind === 'folder'} data-drop={e.kind === 'folder' ? e.path : undefined} onclick={() => onopen(e.path)} title={baseName(e.path)}>
          <span class="th" class:pic>
            {#if pic}<img src={fileUrl(e.path)} alt="" loading="lazy" decoding="async" onerror={() => (broken[e.path] = true)} />
            {:else}<Icon name={icon(e)} size={30} stroke={1.5} />{#if e.kind === 'file'}<em>{(/\.([^./]+)$/.exec(e.path)?.[1] || '').slice(0, 5)}</em>{/if}{/if}
          </span>
          <span class="nm">{labelOf(e)}</span>
          <small>{meta(e)}</small>
        </button></li>
      {/each}
    </ul>
  {:else if kids.length}
    <ul class="list">
      {#each kids as e (e.path)}
        {@const pic = e.kind === 'file' && isImagePath(e.path) && !broken[e.path]}
        <li><button type="button" class="it press" class:drop={drop === e.path && e.kind === 'folder'} data-drop={e.kind === 'folder' ? e.path : undefined} onclick={() => onopen(e.path)}>
          {#if pic}<img class="mini" src={fileUrl(e.path)} alt="" loading="lazy" decoding="async" onerror={() => (broken[e.path] = true)} />{:else}<span class="ic" class:dir={e.kind === 'folder'}><Icon name={icon(e)} size={16} /></span>{/if}
          <span class="nm">{labelOf(e)}</span>
          <small>{meta(e)}</small>
        </button></li>
      {/each}
    </ul>
  {:else}
    <div class="nempty box">
      <Icon name="folder" size={36} stroke={1.5} />
      <strong>{path ? 'Nothing here yet' : 'The vault is empty'}</strong>
      <p>Write a note, or drop files and folders here — they’re on all your paired PCs a moment later.</p>
      <div class="acts">
        <button type="button" class="btn sm primary press" onclick={() => onnew(path, 'note')}><Icon name="plus" size={14} />New note</button>
        <button type="button" class="btn sm press" onclick={() => onimport('files')}><Icon name="upload" size={14} />Upload files</button>
        <button type="button" class="btn sm press" onclick={() => onimport('folder')}><Icon name="folder_up" size={14} />Import folder</button>
      </div>
    </div>
  {/if}
</div>

<style>
  .fo { min-height: 60vh; display: grid; align-content: start; gap: 12px; }
  .crumb { display: flex; align-items: center; gap: 2px; margin-bottom: -8px; color: var(--muted); font-size: var(--fs-meta); white-space: nowrap; overflow: hidden; }
  .crumb button { padding: 3px 5px; border-radius: 6px; color: inherit; }
  .crumb button:hover { background: var(--raised); color: var(--text); }
  .crumb span { color: var(--faint); }
  .bar { display: flex; align-items: center; gap: 4px; }
  h1 { flex: 1; display: flex; align-items: center; gap: 10px; font-size: 22px; font-weight: 660; letter-spacing: -.015em; min-width: 0; }
  h1 :global(svg) { color: var(--live); }
  h1 span { min-width: 0; overflow-wrap: anywhere; }
  .acts { display: flex; gap: 6px; flex-wrap: wrap; align-items: center; }
  .acts .grow { flex: 1; }
  .mw { position: relative; }
  .seg > button { min-height: 26px; padding: 0 8px; }
  .list { list-style: none; padding: 0; display: grid; gap: 1px; }
  .it { display: flex; align-items: center; gap: 12px; width: 100%; min-height: 44px; padding: 5px 10px 5px 6px; border-radius: 10px; color: var(--text); }
  .it:hover { background: var(--surface); }
  .ic, .mini { width: 32px; height: 32px; border-radius: 8px; flex: none; }
  .ic { display: grid; place-items: center; background: var(--surface); color: var(--muted); border: 1px solid var(--line); }
  .ic.dir { color: var(--live); }
  .mini { object-fit: cover; background: var(--surface); border: 1px solid var(--line); }
  .nm { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; font-weight: 500; }
  .it small, .card small { color: var(--faint); font-size: 12px; white-space: nowrap; }
  .grid { list-style: none; padding: 0; display: grid; grid-template-columns: repeat(auto-fill, minmax(132px, 1fr)); gap: 10px; }
  .card { display: grid; gap: 3px; width: 100%; padding: 6px 6px 9px; border-radius: 14px; color: var(--text); text-align: left; }
  .card:hover { background: var(--surface); }
  .th { position: relative; display: grid; place-items: center; aspect-ratio: 4 / 3; margin-bottom: 5px; border-radius: 10px; background: var(--surface); border: 1px solid var(--line); color: var(--faint); overflow: hidden; }
  .card:hover .th { background: var(--raised); }
  .th img { width: 100%; height: 100%; object-fit: cover; }
  .th em { position: absolute; bottom: 7px; right: 8px; font: 600 10px var(--font); letter-spacing: .04em; text-transform: uppercase; color: var(--faint); }
  .card .nm, .card small { padding: 0 4px; }
  .card .nm { font-size: 13px; }
  .drop { background: color-mix(in srgb, var(--live) 14%, var(--surface)); box-shadow: inset 0 0 0 1.5px var(--live); }
  .box { border: 1px dashed color-mix(in srgb, var(--muted) 45%, var(--line)); border-radius: 16px; }
</style>
