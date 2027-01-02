<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Orbit Notes (docs/NOTES.md): the vault — Markdown notes, shared files and databases — as a full-window sheet.
  // Wide window: sidebar (search, tree, tags, databases, bases, sync status) beside the open note. Narrow (the tray
  // column): the sidebar is a drawer. Everything refetches on the live "vault" event (edits on other PCs, by
  // agents, in Obsidian). Files and whole folders dropped anywhere are imported; "+" has the other ways in.
  // Keys: Ctrl/⌘ K or / search · Ctrl/⌘ N new note · ↑ ↓ Enter in the results and the tree.
  import './notes.css';
  import { onMount, untrack } from 'svelte';
  import { fade, fly } from 'svelte/transition';
  import Icon from '../components/Icon.svelte';
  import Ask from './Ask.svelte';
  import BaseView from './BaseView.svelte';
  import ChecklistView from './ChecklistView.svelte';
  import Crm from './Crm.svelte';
  import CrmRecord from './CrmRecord.svelte';
  import DbEdit from './DbEdit.svelte';
  import DbView from './DbView.svelte';
  import FileView from './FileView.svelte';
  import FolderBook from './FolderBook.svelte';
  import FolderView from './FolderView.svelte';
  import ImportPanel from './ImportPanel.svelte';
  import Menu, { type MenuItem } from './Menu.svelte';
  import NoteView from './NoteView.svelte';
  import Tree from './Tree.svelte';
  import { data as crmData } from './crmdata.svelte';
  import { provideLinks } from './links';
  import { ApiError } from '../lib/api';
  import { bases as basesApi, isBasePath, isoDay, type BaseInfo } from '../lib/bases';
  import { bookFinder, shelfOf, type BookInfo } from '../lib/folderbook';
  import { goesWhen, liveChecklists, progressText } from '../lib/checklist';
  import { buildTree, fileIcon, fmtSize, fmtWhen, highlight, joinPath, noteFile, parentOf, stem, syncStatus, vault, vaultLive, type DB, type Entry, type Hit, type VaultInfo } from '../lib/notes.svelte';
  import { fromDrop, fromFileList, hasFiles, importArchive, importBusy, importFiles, importer, isZip, topFolder, type ImportItem } from '../lib/vaultImport.svelte';
  import { host } from '../lib/session.svelte';
  import { backPage, enterPage, reduced, toast, ui } from '../lib/ui.svelte';

  type View = { kind: 'home' | 'note' | 'file' | 'folder' | 'db' | 'base' | 'crm'; path: string; edit?: boolean; raw?: boolean }; // raw: a checklist as a plain note; crm: the CRM's page, or the record of a note (path)
  type ImportKind = 'files' | 'folder' | 'zip';
  const ms = (n: number) => (reduced() ? 0 : n);
  const mod = host.mac ? '⌘' : 'Ctrl';

  let entries = $state<Entry[]>([]), dbs = $state<DB[]>([]), bases = $state<BaseInfo[]>([]), tags = $state<{ tag: string; count: number }[]>([]), recent = $state<Hit[]>([]);
  let info = $state<VaultInfo | null>(null), err = $state(''), loaded = $state(false), now = $state(Date.now());
  let view = $state<View>({ kind: 'home', path: '' }), back = $state<View[]>([]);
  let q = $state(''), hits = $state<Hit[] | null>(null), sel = $state(0), searching = $state(false), drawer = $state(false), open = $state<Record<string, boolean>>({});
  let books = $state<BookInfo[]>([]), reading = $state<{ root: string; at: string } | null>(null); // reading: a folder open as a book, from chapter at
  let capture = $state(''), capBusy = $state(false), newDb = $state(false), addMenu = $state(false), allTags = $state(false);
  let searchEl = $state<HTMLInputElement>(), sideEl = $state<HTMLElement>(), rootEl = $state<HTMLElement>();
  let pickFiles = $state<HTMLInputElement>(), pickFolder = $state<HTMLInputElement>(), pickZip = $state<HTMLInputElement>(), pickInto = '';
  let dragging = $state(false), dropAt = $state<string | null>(null), dragN = 0;
  let asking = $state<{ title: string; text?: string; value: string; ok?: string; danger?: boolean; field?: boolean; done: (v: string | null) => void } | null>(null);
  const tree = $derived(buildTree(entries));
  const byPath = $derived(new Map(entries.map((e) => [e.path.toLowerCase(), e])));
  const checklists = $derived(liveChecklists(entries, now)); // docs/NOTES.md 8: newest first, never an expired one
  const shelf = $derived(shelfOf(entries, books));
  const whole = $derived(view.kind === 'note' ? bookFinder(entries, books)(view.path) || '' : ''); // the book the open note is a chapter of
  const wide = $derived(ui.wide);
  const sync = $derived(syncStatus(info, now));
  // where "+" puts things: the folder being looked at
  const here = $derived(view.kind === 'folder' ? view.path : view.kind === 'note' || view.kind === 'file' || view.kind === 'base' ? parentOf(view.path) : view.kind === 'db' ? view.path : '');

  // ask: a promise around the Ask dialog (names, paths, confirmations)
  function ask(o: { title: string; text?: string; value?: string; ok?: string; danger?: boolean; field?: boolean }): Promise<string | null> {
    return new Promise((done) => { asking = { ...o, value: o.value ?? '', done: (v) => { asking = null; done(v); } }; });
  }

  async function loadAll() {
    try {
      // bases: an older Orbit has no such route; the rest works without them
      const [e, d, t, r, i, b, k] = await Promise.all([vault.tree(), vault.dbs(), vault.tags(), vault.recent(8), vault.info(), basesApi.list().catch(() => [] as BaseInfo[]), vault.books().catch(() => [] as BookInfo[])]);
      entries = e; dbs = d; crmData.use(e, d); tags = t; recent = r; info = i; bases = b; books = k; err = ''; loaded = true; now = Date.now();
    } catch (e) { err = (e as ApiError).status === 404 ? 'Update Orbithread on this PC to use Notes.' : (e as Error).message; loaded = true; }
  }
  let reloadT = 0;
  let seen = vaultLive.tick;
  $effect(() => { const t = vaultLive.tick; if (t !== seen) { seen = t; untrack(() => { clearTimeout(reloadT); reloadT = window.setTimeout(() => { loadAll(); if (q.trim()) runSearch(); }, importBusy() ? 1500 : 250); }); } });

  // a note asked for while the sheet is open (a checklist's notification, the palette)
  let argSeen = ui.sheetArg;
  $effect(() => { const a = ui.sheetArg; if (a !== argSeen) { argSeen = a; untrack(() => { if (a) loadAll().then(() => go(a)); else show({ kind: 'home', path: '' }); }); } });

  onMount(() => {
    loadAll().then(() => { if (ui.sheetArg) go(ui.sheetArg); });
    rootEl?.focus({ preventScroll: true });
    // the sync pill keeps its "… min ago" and the peers' state fresh while the sheet is open
    const tick = window.setInterval(() => { now = Date.now(); if (document.visibilityState === 'visible') vault.info().then((i) => (info = i)).catch(() => {}); }, 30000);
    return () => { clearTimeout(reloadT); clearInterval(tick); };
  });

  // a [[link]] in a property opens its note, wherever it shows
  provideLinks({ open: (target, from) => { const p = crmData.resolve(target, from); if (p) go(p); else toast(`There is no note called ${target}`); } });

  // kindOf: what a path is, from the tree (a database is a folder with _database.json)
  function kindOf(p: string): View['kind'] {
    if (!p) return 'home';
    if (isBasePath(p)) return 'base';
    if (dbs.some((d) => d.path.toLowerCase() === p.toLowerCase())) return 'db';
    const e = byPath.get(p.toLowerCase());
    if (e) return e.kind;
    return /\.md$/i.test(p) ? 'note' : /\.[a-z0-9]{1,8}$/i.test(p) ? 'file' : 'folder';
  }
  function show(v: View) {
    if (view.kind !== v.kind || view.path !== v.path) back = [...back.slice(-30), view];
    view = v;
    if (!wide) drawer = false;
    for (let d = parentOf(v.path); d; d = parentOf(d)) open[d] = true; // reveal it in the tree
  }
  // "crm:" is the CRM's page and "crm:<path>" a record's (no vault path holds a ":"); anything else is a path
  function go(p: string, edit = false) { show(p.startsWith('crm:') ? { kind: 'crm', path: p.slice(4) } : { kind: kindOf(p), path: p, edit }); }
  function goBack() { const v = back.at(-1); if (!v) return; back = back.slice(0, -1); view = v; }
  function gone(newPath?: string) {
    loadAll();
    if (newPath) { view = { kind: kindOf(newPath), path: newPath }; return; }
    view = parentOf(view.path) ? { kind: 'folder', path: parentOf(view.path) } : { kind: 'home', path: '' };
  }

  let sT = 0;
  async function runSearch() {
    const s = q.trim();
    if (!s) { hits = null; searching = false; return; }
    try { const h = await vault.search(s, 40); if (q.trim() === s) { hits = h; sel = Math.min(sel, Math.max(0, h.length - 1)); } }
    catch (e) { toast((e as Error).message, { error: true }); }
    finally { if (q.trim() === s) searching = false; }
  }
  function typed() { clearTimeout(sT); sel = 0; if (!q.trim()) { hits = null; searching = false; return; } searching = true; sT = window.setTimeout(runSearch, 120); }
  function clearSearch() { q = ''; hits = null; searching = false; sel = 0; }
  function tag(t: string) { q = `#${t}`; sel = 0; searching = true; runSearch(); if (!wide) drawer = true; }
  function focusSearch() { if (!wide) drawer = true; requestAnimationFrame(() => { searchEl?.focus(); searchEl?.select(); }); }
  function searchKey(e: KeyboardEvent) {
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault();
      if (hits?.length) { sel = (sel + (e.key === 'ArrowDown' ? 1 : -1) + hits.length) % hits.length; requestAnimationFrame(() => sideEl?.querySelector('.hit.sel')?.scrollIntoView({ block: 'nearest' })); }
      else if (e.key === 'ArrowDown' && !hits) sideEl?.querySelector<HTMLElement>('[role="treeitem"][tabindex="0"]')?.focus();
    } else if (e.key === 'Enter' && hits?.[sel]) { e.preventDefault(); go(hits[sel].path); }
    else if (e.key === 'Escape' && q) { e.preventDefault(); e.stopPropagation(); clearSearch(); }
  }

  async function newItem(folder: string, kind: 'note' | 'folder') {
    const name = await ask({ title: kind === 'note' ? 'New note' : 'New folder', text: folder ? `In ${folder}` : undefined, ok: 'Create', value: '' });
    if (!name) return;
    if (kind === 'folder') {
      try { await vault.mkdir(joinPath(folder, name)); await loadAll(); go(joinPath(folder, name)); } catch (e) { toast((e as Error).message, { error: true }); }
      return;
    }
    const p = joinPath(folder, noteFile(name));
    try { await vault.save(p, `# ${name.replace(/\.md$/i, '')}\n\n`, 'new'); await loadAll(); show({ kind: 'note', path: p, edit: true }); }
    catch (e) { toast((e as ApiError).status === 409 ? `${p} already exists` : (e as Error).message, { error: true }); }
  }
  const newNote = () => newItem(view.kind === 'db' ? '' : here, 'note');

  // quick capture: a line in today's Inbox note
  async function captureIt(e: Event) {
    e.preventDefault();
    const t = capture.trim();
    if (!t) return;
    capBusy = true;
    const d = new Date(), pad = (n: number) => String(n).padStart(2, '0');
    const p = `Inbox/${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}.md`;
    try { await vault.append(p, `- ${pad(d.getHours())}:${pad(d.getMinutes())} ${t.replace(/\n+/g, ' ')}`); capture = ''; toast('Added to today’s Inbox'); loadAll(); }
    catch (er) { toast((er as Error).message, { error: true }); }
    finally { capBusy = false; }
  }

  // ---- import: pickers, drag and drop (docs/NOTES.md 3) ----
  function pick(kind: ImportKind, folder: string) {
    if (importBusy()) { toast('An import is already running'); return; }
    pickInto = folder;
    (kind === 'files' ? pickFiles : kind === 'folder' ? pickFolder : pickZip)?.click();
  }
  async function picked(e: Event, kind: ImportKind) {
    const el = e.currentTarget as HTMLInputElement, files = [...(el.files || [])];
    el.value = '';
    if (!files.length) return;
    if (kind === 'zip') return unzip(files[0], pickInto);
    // loose files picked from Home go to the shared Files folder; a picked folder keeps its own name under the target
    await bring(fromFileList(files), kind === 'files' && !pickInto && view.kind !== 'folder' ? 'Files' : pickInto);
  }
  async function bring(items: ImportItem[], folder: string) {
    if (!items.length) { toast('Nothing to import there'); return; }
    const job = await importFiles(items, folder, { onchange: loadAll });
    if (!job) { toast(importBusy() ? 'An import is already running' : 'Nothing to import there'); return; }
    if (job.phase === 'done' && !job.failed.length && !job.skipped.length && job.total <= 3) { // small and clean: a toast is enough
      importer.job = null;
      toast(job.total === 1 ? `${job.label} added to ${job.folder || 'the vault'}` : `${job.total} files added to ${job.folder || 'the vault'}`);
    }
  }
  async function unzip(zip: File, folder: string) {
    if (!isZip(zip)) { toast('Pick a .zip file — a Notion or Obsidian export', { error: true }); return; }
    await importArchive(zip, folder ? joinPath(folder, stem(zip.name)) : '', { onchange: loadAll });
  }
  const dropFolder = (el: EventTarget | null) => (el as HTMLElement | null)?.closest?.<HTMLElement>('[data-drop]')?.dataset.drop ?? null;
  function dragOver(e: DragEvent) {
    if (!hasFiles(e.dataTransfer)) return;
    e.preventDefault();
    if (e.dataTransfer) e.dataTransfer.dropEffect = 'copy';
    dragging = true; dropAt = dropFolder(e.target);
  }
  function dragEnter(e: DragEvent) { if (hasFiles(e.dataTransfer)) { dragN++; dragging = true; } }
  function dragLeave(e: DragEvent) { if (hasFiles(e.dataTransfer) && --dragN <= 0) { dragN = 0; dragging = false; dropAt = null; } }
  async function drop(e: DragEvent) {
    if (!hasFiles(e.dataTransfer)) return;
    e.preventDefault();
    const at = dropFolder(e.target);
    dragging = false; dropAt = null; dragN = 0;
    if (importBusy()) { toast('An import is already running'); return; }
    const items = await fromDrop(e.dataTransfer);
    if (items.length === 1 && isZip(items[0].file) && !items[0].path.includes('/')) {
      const v = await ask({ title: `Unpack ${items[0].file.name}?`, text: 'This imports the notes and files inside it (a Notion or Obsidian export). To store the .zip itself as a file, use Upload files instead.', ok: 'Unpack', field: false });
      if (v !== null) await unzip(items[0].file, at ?? (view.kind === 'folder' ? view.path : ''));
      return;
    }
    // onto a folder: there. Otherwise the folder on screen; from Home, loose files go to Files and folders to the root.
    const into = at ?? (view.kind === 'folder' || view.kind === 'db' ? view.path : view.kind === 'note' ? parentOf(view.path) : topFolder(items) || items.some((i) => i.path.includes('/') || /\.md$/i.test(i.path)) ? '' : 'Files');
    await bring(items, into);
  }
  const dropLabel = $derived(dropAt ?? (view.kind === 'folder' || view.kind === 'db' ? view.path : view.kind === 'note' ? parentOf(view.path) : ''));

  const addItems = $derived<MenuItem[]>([
    { id: 'note', label: 'New note', icon: 'note', hint: `${mod} N` },
    { id: 'folder', label: 'New folder', icon: 'folder_plus' },
    { id: 'db', label: 'New database', icon: 'database' },
    { id: 'files', label: 'Upload files…', icon: 'upload', sep: true },
    { id: 'dir', label: 'Import folder…', icon: 'folder_up' },
    { id: 'zip', label: 'Import .zip (Notion / Obsidian export)…', icon: 'archive' },
  ]);
  function add(id: string) {
    const into = view.kind === 'db' ? '' : here;
    if (id === 'note') newNote();
    else if (id === 'folder') newItem(into, 'folder');
    else if (id === 'db') newDb = true;
    else if (id === 'files') pick('files', here);
    else if (id === 'dir') pick('folder', into);
    else if (id === 'zip') pick('zip', into);
  }

  const typing = (t: EventTarget | null) => { const el = t as HTMLElement | null; return !!el && (el.isContentEditable || ['INPUT', 'TEXTAREA', 'SELECT'].includes(el.tagName)); };
  function key(e: KeyboardEvent) {
    if (e.defaultPrevented || asking || newDb || reading) return;
    const cmd = (e.ctrlKey || e.metaKey) && !e.altKey && !e.shiftKey, k = e.key.toLowerCase();
    if ((cmd && (k === 'k' || k === 'p')) || (k === '/' && !e.ctrlKey && !e.metaKey && !e.altKey && !typing(e.target))) { e.preventDefault(); focusSearch(); }
    else if (cmd && k === 'n') { e.preventDefault(); newNote(); }
    else if (e.key === 'Escape' && drawer && !wide) { e.preventDefault(); drawer = false; }
  }
</script>

<!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
<div class="notes board-page" class:wide class:dragging role="dialog" aria-label="Notes" tabindex="-1" bind:this={rootEl} {@attach enterPage} onkeydown={key}
  ondragenter={dragEnter} ondragover={dragOver} ondragleave={dragLeave} ondrop={drop}>
  <header>
    {#if !ui.visibleButtons.includes('notes') && !ui.canBack}
      <button type="button" class="ib press" onclick={backPage} aria-label="Close Notes"><Icon name="close" size={20}/></button>
    {/if}
    {#if ui.canBack && !back.length}<button type="button" class="ib back press" onclick={backPage} aria-label="Back" title="Back"><Icon name="chevron_left" size={20} /></button>{/if}
    {#if !wide}<button type="button" class="ib press" onclick={() => (drawer = !drawer)} aria-label="Notes list" aria-expanded={drawer}><Icon name="menu" size={18} /></button>{/if}
    <h2><button type="button" class="home" onclick={() => show({ kind: 'home', path: '' })}>Notes</button></h2>
    {#if !wide && sync}<button type="button" class="dot {sync.tone}" onclick={() => show({ kind: 'home', path: '' })} aria-label={sync.text} title={`${sync.text}\n${sync.detail}`}></button>{/if}
    {#if back.length}<button type="button" class="ib press" onclick={goBack} aria-label="Previous page" title="Previous page"><Icon name="undo" size={17} /></button>{/if}
    {#if !wide}<button type="button" class="ib press" onclick={focusSearch} aria-label="Search" title={`Search · ${mod} K`}><Icon name="search" size={17} /></button>{/if}
    <div class="mw">
      <button type="button" class="ib press" class:on={addMenu} onclick={() => (addMenu = !addMenu)} aria-label="New or import" aria-haspopup="menu" aria-expanded={addMenu} title="New or import"><Icon name="plus" size={19} /></button>
      {#if addMenu}<Menu label="New or import" items={addItems} onpick={add} onclose={() => (addMenu = false)} />{/if}
    </div>
  </header>

  <div class="cols">
    {#if wide || drawer}
      {#if !wide}<div class="scrim" role="presentation" onclick={() => (drawer = false)} transition:fade={{ duration: ms(140) }}></div>{/if}
      <nav class="side" aria-label="Notes" bind:this={sideEl} transition:fly={{ x: wide ? 0 : -24, duration: wide ? 0 : ms(200), opacity: wide ? 1 : 0 }}>
        <div class="sr-box">
          <Icon name="search" size={15} />
          <input type="text" role="searchbox" class="si" bind:this={searchEl} bind:value={q} oninput={typed} onkeydown={searchKey} placeholder="Search notes and files" aria-label="Search notes and files"
            aria-controls="n-hits" autocomplete="off" spellcheck="false" />
          {#if searching}<span class="spin sp"></span>
          {:else if q}<button type="button" class="clr" onclick={() => { clearSearch(); searchEl?.focus(); }} aria-label="Clear search"><Icon name="close" size={13} /></button>
          {:else}<kbd title={`${mod} K`}>/</kbd>{/if}
        </div>
        <div class="scroll">
          {#if q.trim()}
            <p class="label sh" aria-live="polite">{hits === null ? 'Searching…' : hits.length ? `${hits.length} result${hits.length === 1 ? '' : 's'}` : 'Nothing found'}</p>
            <ul class="hits" id="n-hits">
              {#each hits || [] as h, i (h.path)}
                <li><button type="button" class="hit" class:on={view.path === h.path} class:sel={i === sel} onclick={() => go(h.path)} onpointermove={() => (sel = i)}>
                  <span class="ht"><Icon name={fileIcon(h)} size={14} /><span>{#each highlight(h.title, q) as s, j (j)}{#if s.hit}<mark>{s.t}</mark>{:else}{s.t}{/if}{/each}</span></span>
                  {#if h.snippet}<span class="sn">{#each highlight(h.snippet, q) as s, j (j)}{#if s.hit}<mark>{s.t}</mark>{:else}{s.t}{/if}{/each}</span>{/if}
                  <small>{parentOf(h.path) || 'Vault'} · {fmtWhen(h.mtime, now)}</small>
                </button></li>
              {/each}
            </ul>
            {#if hits && !hits.length}<p class="hint tip">Try fewer words, or the start of a word.</p>{/if}
            <p class="hint tip"><span class="mono">"exact words"</span> · <span class="mono">#tag</span> · <span class="mono">in:Folder</span> · <span class="mono">-word</span><br /><kbd>↑</kbd> <kbd>↓</kbd> to move, <kbd>Enter</kbd> to open, <kbd>Esc</kbd> to clear</p>
          {:else}
            <button type="button" class="nav press" class:on={view.kind === 'home'} onclick={() => show({ kind: 'home', path: '' })}><Icon name="home" size={15} /><span class="grow">Home</span></button>
            <button type="button" class="nav press" class:on={view.kind === 'folder' && view.path === 'Inbox'} data-drop="Inbox" class:drop={dropAt === 'Inbox'} onclick={() => show({ kind: 'folder', path: 'Inbox' })}><Icon name="inbox" size={15} /><span class="grow">Inbox</span></button>
            <button type="button" class="nav press" class:on={view.kind === 'folder' && view.path === 'Files'} data-drop="Files" class:drop={dropAt === 'Files'} onclick={() => show({ kind: 'folder', path: 'Files' })}><Icon name="folder" size={15} /><span class="grow">Shared files</span></button>
            <button type="button" class="nav press" class:on={view.kind === 'crm'} onclick={() => go('crm:')}><Icon name="briefcase" size={15} /><span class="grow">CRM</span></button>

            {#if checklists.length}
              <div class="sec"><h3 class="label">Checklists</h3></div>
              {#each checklists as c (c.path)}
                <button type="button" class="nav press" class:on={view.kind === 'note' && view.path === c.path} onclick={() => go(c.path)} title={goesWhen(c.checklist, now)}>
                  <Icon name="list_checks" size={15} /><span class="grow">{c.title || stem(c.path.split('/').pop() || '')}</span><small>{c.checklist.done} of {c.checklist.steps}</small></button>
              {/each}
            {/if}

            <div class="sec"><h3 class="label">Databases</h3><button type="button" class="ib sm press" onclick={() => (newDb = true)} aria-label="New database" title="New database"><Icon name="plus" size={14} /></button></div>
            {#if !loaded}<span class="nsk row"></span>
            {:else}
              {#each dbs as d (d.path)}
                <button type="button" class="nav press" class:on={view.kind === 'db' && view.path === d.path} onclick={() => show({ kind: 'db', path: d.path })}><Icon name="database" size={15} /><span class="grow">{d.name}</span><small>{d.rows}</small></button>
              {:else}<p class="hint none">Tables of notes — tasks, reading lists, contacts.</p>{/each}
            {/if}

            {#if shelf.length}
              <div class="sec"><h3 class="label">Books</h3></div>
              {#each shelf as b (b.path)}
                <button type="button" class="nav press" onclick={() => (reading = { root: b.path, at: '' })} title={`Read ${b.path} from where you left it`}><Icon name="book" size={15} /><span class="grow">{b.title}</span><small>{b.chapters}</small></button>
              {/each}
            {/if}

            {#if bases.length}
              <div class="sec"><h3 class="label">Bases</h3></div>
              {#each bases as b (b.path)}
                <button type="button" class="nav press" class:on={view.kind === 'base' && view.path === b.path} onclick={() => show({ kind: 'base', path: b.path })} title={b.path}>
                  <Icon name="dashboard" size={15} /><span class="grow">{b.name}</span>{#if b.views?.length > 1}<small>{b.views.length} views</small>{/if}</button>
              {/each}
            {/if}

            <div class="sec"><h3 class="label">Vault</h3><button type="button" class="ib sm press" onclick={() => newItem('', 'folder')} aria-label="New folder" title="New folder"><Icon name="folder_plus" size={14} /></button></div>
            {#if !loaded}<span class="nsk row"></span><span class="nsk row w8"></span><span class="nsk row w9"></span><span class="nsk row w6"></span>
            {:else if !tree.length}<p class="hint none">Empty so far.</p>
            {:else}<Tree nodes={tree} cur={view.path} {open} dbs={dbs.map((d) => d.path)} drop={dropAt} onpick={(p) => go(p)} ontoggle={(p, on) => (open[p] = on)} />{/if}

            {#if tags.length}
              <div class="sec"><h3 class="label">Tags</h3>{#if tags.length > 14}<button type="button" class="more" onclick={() => (allTags = !allTags)} aria-expanded={allTags}>{allTags ? 'Fewer' : `All ${tags.length}`}</button>{/if}</div>
              <div class="tags">{#each tags.slice(0, allTags ? 200 : 14) as t (t.tag)}<button type="button" class="tg press" onclick={() => tag(t.tag)}>#{t.tag}<small>{t.count}</small></button>{/each}</div>
            {/if}
          {/if}
        </div>
        {#if sync}
          <div class="foot">
            <span class="pill {sync.tone}" title={sync.detail} role="status"><i></i><span>{sync.text}</span></span>
          </div>
        {/if}
      </nav>
    {/if}

    <main class="main">
      <div class="inner {view.kind}" class:one={!!view.path}>
        {#if err}<p class="err banner" role="alert"><Icon name="alert" size={15} />{err}<button type="button" class="btn sm press" onclick={loadAll}>Try again</button></p>{/if}
        {#if view.kind === 'note'}
          {#key `${view.path}|${!!view.raw}`}
            {#if byPath.get(view.path.toLowerCase())?.checklist && !view.raw}
              <ChecklistView path={view.path} onopen={(p, ed) => go(p, ed)} onraw={() => show({ kind: 'note', path: view.path, edit: true, raw: true })} ongone={gone} {ask} />
            {:else}
              <NoteView path={view.path} edit={!!view.edit} {whole} onbook={() => (reading = { root: whole, at: view.path })} onopen={(p, ed) => go(p, ed)} ontag={tag} ongone={gone} {ask} />
            {/if}
          {/key}
        {:else if view.kind === 'file'}
          {@const e = byPath.get(view.path.toLowerCase())}
          {#if e}<FileView entry={e} onopen={(p) => go(p)} ongone={gone} {ask} />
          {:else if loaded}<div class="nempty"><Icon name="file" size={34} stroke={1.5} /><strong>Not in the vault anymore</strong><p>{view.path} was moved or deleted.</p></div>
          {:else}<div class="skv"><span class="nsk w4"></span><span class="nsk t"></span><span class="nsk card"></span></div>{/if}
        {:else if view.kind === 'folder'}
          {#key view.path}<FolderView path={view.path} {entries} {loaded} {now} dbs={dbs.map((d) => d.path)} drop={dragging ? dropAt : null} onbook={() => (reading = { root: view.path, at: '' })} onopen={(p) => go(p)} onnew={newItem} onimport={(k) => pick(k, view.path)} ongone={gone} {ask} />{/key}
        {:else if view.kind === 'db'}
          {#key view.path}<DbView path={view.path} onopen={(p, ed) => go(p, ed)} ongone={gone} onbase={async (p) => { await loadAll(); show({ kind: 'base', path: p }); }} {ask} />{/key}
        {:else if view.kind === 'base'}
          {#key view.path}<BaseView path={view.path} onopen={(p, ed) => go(p, ed)} ontag={tag} ongone={gone} {ask} />{/key}
        {:else if view.kind === 'crm'}
          {#if view.path}{#key view.path}<CrmRecord path={view.path} today={isoDay(new Date(now))} ready={loaded} onopen={(p) => go(p)} onchange={loadAll} />{/key}
          {:else}<Crm today={isoDay(new Date(now))} ready={loaded} onopen={(p) => go(p)} onchange={loadAll} />{/if}
        {:else}
          <section class="hm nview">
            <form class="cap" onsubmit={captureIt}>
              <input class="input" bind:value={capture} placeholder={wide ? 'Jot something down — it goes to today’s Inbox' : 'Jot something down'} aria-label="Quick note" disabled={capBusy} />
              <button type="submit" class="btn primary press" disabled={capBusy || !capture.trim()}><Icon name="plus" size={16} />Add</button>
            </form>
            <div class="qa">
              <button type="button" class="qb press" onclick={() => newItem('', 'note')}><Icon name="note" size={18} /><span>New note</span></button>
              <button type="button" class="qb press" onclick={() => (newDb = true)}><Icon name="database" size={18} /><span>New database</span></button>
              <button type="button" class="qb press" onclick={() => pick('files', '')}><Icon name="upload" size={18} /><span>Upload files</span></button>
              <button type="button" class="qb press" onclick={() => show({ kind: 'folder', path: '' })}><Icon name="folder" size={18} /><span>Browse all</span></button>
            </div>

            <div class="imp">
              <div class="imp-t"><Icon name="download" size={16} /><div><strong>Bring your notes in</strong><p class="hint">Drop files or whole folders anywhere on this window — the folders are kept. Markdown becomes notes, everything else is a file on all your PCs.</p></div></div>
              <div class="imp-a">
                <button type="button" class="btn sm press" onclick={() => pick('folder', '')}><Icon name="folder_up" size={14} />Import folder…</button>
                <button type="button" class="btn sm press" onclick={() => pick('zip', '')}><Icon name="archive" size={14} />Import .zip (Notion / Obsidian export)…</button>
              </div>
            </div>

            {#if checklists.length}
              <h3 class="label">Checklists</h3>
              <ul class="rec">
                {#each checklists.slice(0, 6) as c (c.path)}
                  <li><button type="button" class="rc cli press" onclick={() => go(c.path)}>
                    <span class="rt"><Icon name="list_checks" size={15} />{c.title || stem(c.path.split('/').pop() || '')}</span>
                    <span class="pb" aria-hidden="true"><i style:width="{c.checklist.steps ? Math.round((c.checklist.done / c.checklist.steps) * 100) : 0}%"></i></span>
                    <small>{progressText(c.checklist)} · {goesWhen(c.checklist, now)}</small>
                  </button></li>
                {/each}
              </ul>
            {/if}

            <h3 class="label">Recent</h3>
            {#if !loaded}
              <div class="rec"><span class="nsk card"></span><span class="nsk card"></span><span class="nsk card"></span></div>
            {:else if recent.length}
              <ul class="rec">
                {#each recent as h (h.path)}
                  <li><button type="button" class="rc press" onclick={() => go(h.path)}>
                    <span class="rt">{h.title}</span>
                    {#if h.snippet}<span class="sn">{h.snippet}</span>{/if}
                    <small>{parentOf(h.path) || 'Vault'} · {fmtWhen(h.mtime, now)}</small>
                  </button></li>
                {/each}
              </ul>
            {:else if !err}
              <div class="nempty"><Icon name="note" size={34} stroke={1.5} /><strong>No notes yet</strong><p>Write one, import a folder, or ask an AI agent to keep notes here — it can use Orbithread’s notes tools.</p>
                <div class="acts"><button type="button" class="btn sm primary press" onclick={() => newItem('', 'note')}><Icon name="plus" size={14} />New note</button></div></div>
            {/if}
            {#if info}
              <div class="stat">
                {#if sync}<span class="pill {sync.tone}" title={sync.detail} role="status"><i></i><span>{sync.text}</span></span>{/if}
                <span class="hint">{info.notes} note{info.notes === 1 ? '' : 's'} · {info.files} file{info.files === 1 ? '' : 's'} · {fmtSize(info.bytes)}</span>
                <span class="hint mono root" title={info.root}>{info.root}</span>
              </div>
            {/if}
          </section>
        {/if}
      </div>
    </main>
  </div>

  {#if dragging}
    <div class="dropbar" transition:fly={{ y: 12, duration: ms(160), opacity: 0 }}><Icon name="download" size={16} />Drop to import into <strong>{dropLabel || 'the vault'}</strong></div>
  {/if}
  <ImportPanel onopen={(f) => { if (f) go(f); else show({ kind: 'folder', path: '' }); }} />
  <input type="file" multiple hidden bind:this={pickFiles} onchange={(e) => picked(e, 'files')} aria-hidden="true" tabindex="-1" />
  <input type="file" multiple webkitdirectory hidden bind:this={pickFolder} onchange={(e) => picked(e, 'folder')} aria-hidden="true" tabindex="-1" />
  <input type="file" accept=".zip,application/zip" hidden bind:this={pickZip} onchange={(e) => picked(e, 'zip')} aria-hidden="true" tabindex="-1" />
</div>

{#if reading}
    {#key `${reading.root}|${reading.at}`}<FolderBook root={reading.root} at={reading.at} {entries} {books} onclose={() => (reading = null)} onopen={(p) => go(p)} ontag={tag} />{/key}
  {/if}
  {#if asking}<Ask title={asking.title} text={asking.text} bind:value={asking.value} ok={asking.ok} danger={asking.danger} field={asking.field ?? true} onanswer={asking.done} />{/if}
{#if newDb}<DbEdit onclose={async (d) => { newDb = false; if (d) { await loadAll(); show({ kind: 'db', path: d.path }); } }} />{/if}

<style>
  .notes { display: flex; flex-direction: column; outline: none; }
  .notes.dragging::after { content: ''; position: absolute; inset: 4px; z-index: 50; border: 2px dashed color-mix(in srgb, var(--live) 70%, transparent); border-radius: 14px; pointer-events: none; }
  header { display: flex; align-items: center; gap: 2px; padding: 8px calc(var(--pad) - 6px) 8px; border-bottom: 1px solid var(--line); }
  h2 { flex: 1; min-width: 0; font-size: 17px; font-weight: 600; padding-left: 4px; }
  .home { font: inherit; color: inherit; border-radius: 6px; }
  .mw { position: relative; }
  .dot { width: 26px; height: 26px; display: grid; place-items: center; border-radius: 50%; }
  .dot::before { content: ''; width: 8px; height: 8px; border-radius: 50%; background: var(--c); }
  .cols { flex: 1; display: flex; min-height: 0; position: relative; }
  .side { width: 288px; flex: none; display: flex; flex-direction: column; border-right: 1px solid var(--line); background: var(--board-bg); min-height: 0; }
  .notes:not(.wide) .side { position: absolute; z-index: 3; top: 0; bottom: 0; left: 0; width: min(320px, 86vw); box-shadow: 20px 0 50px -20px #000a; }
  .scroll { flex: 1; min-height: 0; overflow-y: auto; padding: 2px 10px 24px; display: flex; flex-direction: column; gap: 1px; scrollbar-width: thin; }
  .scrim { position: absolute; inset: 0; z-index: 2; background: color-mix(in srgb, var(--bg) 55%, transparent); backdrop-filter: blur(1px); }
  .main { flex: 1; min-width: 0; overflow-y: auto; scrollbar-gutter: stable; }
  .inner { max-width: 860px; margin: 0 auto; padding: 16px var(--pad) 96px; }
  .inner.note, .inner.file { max-width: 780px; }
  .inner.db, .inner.crm { max-width: 1320px; }
  .inner.crm.one { max-width: 780px; }
  .inner.base { max-width: 1680px; }
  .sr-box { display: flex; align-items: center; gap: 8px; height: 36px; padding: 0 8px 0 10px; margin: 12px 10px 8px; border-radius: 10px; border: 1px solid var(--line); background: var(--surface); color: var(--muted); transition: border-color 140ms ease-out, box-shadow 140ms ease-out; }
  .sr-box:focus-within { border-color: color-mix(in srgb, var(--live) 70%, var(--line)); box-shadow: 0 0 0 3px color-mix(in srgb, var(--live) 18%, transparent); }
  .si { flex: 1; min-width: 0; height: 100%; border: 0; background: none; outline: none; color: var(--text); font-size: 13.5px; }
  .si::placeholder { color: var(--faint); }
  .clr { display: grid; place-items: center; width: 22px; height: 22px; border-radius: 6px; color: var(--muted); }
  .clr:hover { background: var(--raised); color: var(--text); }
  .sp { width: 12px; height: 12px; margin-right: 4px; }
  .nav { display: flex; align-items: center; gap: 8px; height: 32px; padding: 0 8px; border-radius: 8px; font-size: 13.5px; color: var(--text); flex: none; }
  @media (pointer: coarse) { .nav { height: 44px; } header :global(.ib) { width: 44px; height: 44px; } }
  .nav:hover { background: var(--raised); }
  .nav.on { background: var(--raised-hover); font-weight: 500; }
  .nav.drop { background: color-mix(in srgb, var(--live) 16%, var(--surface)); box-shadow: inset 0 0 0 1.5px var(--live); }
  .nav :global(svg) { color: var(--muted); }
  .nav.on :global(svg) { color: var(--live); }
  .nav .grow { flex: 1; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; text-align: left; }
  .nav small { color: var(--faint); font-size: 11.5px; font-weight: 400; }
  .sec { display: flex; align-items: center; justify-content: space-between; min-height: 30px; margin: 12px 0 0 8px; flex: none; }
  .more { font-size: 12px; color: var(--muted); padding: 2px 6px; border-radius: 6px; }
  .more:hover { color: var(--text); background: var(--raised); }
  .none { padding: 2px 8px 4px; }
  .scroll > :global(.nsk) { margin: 2px 8px; flex: none; }
  .tags { display: flex; flex-wrap: wrap; gap: 4px; padding: 2px 6px; }
  .tg { display: inline-flex; gap: 5px; align-items: baseline; padding: 2px 9px; border-radius: 999px; background: var(--surface); border: 1px solid var(--line); color: var(--text); font-size: 12.5px; }
  .tg:hover { background: var(--raised); }
  .tg small { color: var(--faint); font-size: 11px; }
  .sh { margin: 4px 8px 6px; }
  .hits { list-style: none; padding: 0; display: grid; gap: 2px; }
  .hit { display: grid; gap: 3px; width: 100%; padding: 8px 10px; border-radius: 10px; text-align: left; color: var(--text); }
  .hit.sel { background: var(--raised); }
  .hit.on { background: var(--raised-hover); }
  .ht { display: flex; align-items: center; gap: 7px; font-weight: 550; font-size: 13.5px; min-width: 0; }
  .ht > span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .ht :global(svg) { color: var(--muted); flex: none; }
  .sn { color: var(--muted); font-size: 12.5px; line-height: 1.45; display: -webkit-box; -webkit-line-clamp: 2; line-clamp: 2; -webkit-box-orient: vertical; overflow: hidden; overflow-wrap: anywhere; }
  mark { background: color-mix(in srgb, var(--warn) 32%, transparent); color: var(--text); border-radius: 3px; padding: 0 1px; }
  .hit small, .rc small { color: var(--faint); font-size: 11.5px; }
  .tip { padding: 8px 10px; line-height: 1.9; }
  .foot { flex: none; padding: 8px 10px 10px; border-top: 1px solid var(--line); }

  /* sync status pill: a dot in the state's color and one line */
  .pill { display: inline-flex; align-items: center; gap: 8px; max-width: 100%; min-height: 28px; padding: 0 11px 0 10px; border-radius: 999px; background: var(--surface); border: 1px solid var(--line); font-size: 12px; color: var(--muted); }
  .pill span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .pill i { width: 7px; height: 7px; border-radius: 50%; background: var(--c); flex: none; }
  .ok { --c: var(--live); } .busy { --c: var(--warn); } .warn { --c: var(--warn); } .err { --c: var(--danger); } .off { --c: var(--offline); }
  .pill.err { color: var(--text); border-color: color-mix(in srgb, var(--danger) 45%, var(--line)); }
  .pill.busy i { animation: pulse 1.2s ease-in-out infinite; }
  @keyframes pulse { 50% { opacity: .35; } }

  .banner { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; padding: 10px 12px; margin-bottom: 12px; border-radius: 12px; background: color-mix(in srgb, var(--bad) 10%, var(--surface)); font-size: 13px; }
  .banner .btn { margin-left: auto; color: var(--text); }
  .skv { display: grid; gap: 12px; padding-top: 8px; }
  .hm { display: grid; gap: 14px; }
  .cap { display: flex; gap: 8px; }
  .cap .input { background: var(--surface); }
  .qa { display: grid; grid-template-columns: repeat(auto-fill, minmax(150px, 1fr)); gap: 8px; }
  .qb { display: flex; align-items: center; gap: 10px; padding: 12px 14px; border-radius: 14px; background: var(--surface); border: 1px solid var(--line); color: var(--text); font-weight: 500; font-size: 13.5px; }
  .qb:hover { background: var(--raised); }
  .qb :global(svg) { color: var(--live); }
  .imp { display: grid; gap: 10px; padding: 14px; border-radius: 14px; border: 1px dashed color-mix(in srgb, var(--muted) 45%, var(--line)); }
  .imp-t { display: flex; gap: 10px; }
  .imp-t > :global(svg) { color: var(--muted); margin-top: 2px; }
  .imp-t strong { font-weight: 600; font-size: 13.5px; }
  .imp-t .hint { margin-top: 2px; }
  .imp-a { display: flex; flex-wrap: wrap; gap: 6px; padding-left: 26px; }
  .imp-a .btn { white-space: normal; text-align: left; justify-content: flex-start; padding-top: 6px; padding-bottom: 6px; }
  .rec { list-style: none; padding: 0; display: grid; gap: 6px; }
  .rc { display: grid; gap: 3px; width: 100%; padding: 11px 14px; border-radius: 12px; background: var(--surface); border: 1px solid var(--line); text-align: left; color: var(--text); }
  .rc:hover { background: var(--raised); }
  .rt { font-weight: 550; }
  .cli .rt { display: flex; align-items: center; gap: 8px; }
  .cli .rt :global(svg) { color: var(--live); flex: none; }
  .pb { display: block; height: 4px; margin: 4px 0 2px; border-radius: 999px; background: var(--raised); overflow: hidden; }
  .pb i { display: block; height: 100%; border-radius: inherit; background: var(--live); }
  .stat { display: flex; align-items: center; gap: 6px 12px; flex-wrap: wrap; margin-top: 4px; }
  .root { flex: 1 1 100%; overflow-wrap: anywhere; font-size: 11.5px; color: var(--faint); }
  .dropbar { position: absolute; z-index: 55; left: 50%; bottom: 24px; translate: -50% 0; display: flex; align-items: center; gap: 8px; max-width: calc(100vw - 32px); padding: 10px 16px; border-radius: 999px; background: var(--accent); color: var(--accent-text); font-size: 13.5px; box-shadow: 0 16px 40px -14px #000c; pointer-events: none; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
  .dropbar strong { font-weight: 600; overflow: hidden; text-overflow: ellipsis; }
</style>
