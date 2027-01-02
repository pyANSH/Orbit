<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // One note: the reading view (rendered Markdown, properties, tags, backlinks) and the editor (the Markdown
  // source; saves itself shortly after typing stops, Ctrl/⌘ S saves now, Ctrl/⌘ E switches). Saves carry the hash
  // that was read, so an edit made meanwhile elsewhere (another PC, an agent, Obsidian) is never overwritten
  // silently. When Orbit can't be reached the text is kept and saved as soon as it answers again.
  import '../lib/md.css';
  import { onDestroy, tick, untrack } from 'svelte';
  import Icon from '../components/Icon.svelte';
  import BaseView from './BaseView.svelte';
  import LinkText from './LinkText.svelte';
  import { addType } from './crmdata.svelte';
  import OneBook from './OneBook.svelte';
  import Menu, { type MenuItem } from './Menu.svelte';
  import { api, ApiError } from '../lib/api';
  import { continueList, indentLines, relPath, renderMarkdown, splitEmbeds, toggleTask, wordCount, wrapSelection, type TextEdit } from '../lib/markdown';
  import { hereWay, markBroken, paperHtml, pdfMenuItem, savePdf } from '../lib/notepdf';
  import { KINDS, kindInfo, linksIn, prop, recordKind, type Kind } from '../lib/crm';
  import { nextSpeed, speedLabel } from '../lib/fileview';
  import { askReveal, baseName, canReveal, cellText, copyPath, fmtWhen, joinPath, noteFile, parentOf, propText, reveal, revealName, shownProps, vault, vaultLive, type Note } from '../lib/notes.svelte';
  import { host } from '../lib/session.svelte';
  import { toast } from '../lib/ui.svelte';

  type AskFn = (o: { title: string; text?: string; value?: string; ok?: string; danger?: boolean; field?: boolean }) => Promise<string | null>;
  let { path, edit = false, whole = '', onbook, onopen, ontag, ongone, ask }:
    { path: string; edit?: boolean; whole?: string; onbook?: () => void; onopen: (p: string, edit?: boolean) => void; ontag: (t: string) => void; ongone: (newPath?: string) => void; ask: AskFn } = $props();

  const pref = (k: string, d: string) => { try { return localStorage.getItem(k) ?? d; } catch { return d; } };
  let note = $state<Note | null>(null), err = $state(''), mode = $state<'read' | 'book' | 'edit'>(untrack(() => (edit ? 'edit' : 'read')));
  let text = $state(''), saving = $state(false), conflict = $state(false), stale = $state(false), offline = $state(false);
  let mono = $state(pref('orbit.notes.mono', '0') === '1'), menu = $state(false), kinds = $state(false); // kinds: the menu of Add to CRM
  let saveT = 0, area = $state<HTMLTextAreaElement>();
  let pdfBusy = $state(false), saved = $state(''), savedT = 0;
  const way = hereWay(); // how this page makes a PDF (null: Orbit's Mac window can't)
  const dirty = $derived(!!note && text !== note.content);
  const linkMap = $derived(new Map((note?.links || []).map((l) => [l.target, l.path || null])));
  const md = (print = false) => renderMarkdown(note?.content || '', { resolve: (t) => linkMap.get(t) ?? null, dir: parentOf(path), print });
  const html = $derived(note ? md() : '');
  const parts = $derived(splitEmbeds(html)); // the text, and the ```base blocks shown live between its pieces
  const propList = $derived(note ? shownProps(note) : []);
  const words = $derived(note ? wordCount(mode === 'edit' ? text : note.content) : 0);
  const crumbs = $derived(parentOf(path) ? parentOf(path).split('/') : []);
  const mod = host.mac ? '⌘' : 'Ctrl';
  // what the save indicator says
  const status = $derived(conflict || stale ? 'conflict' : offline ? 'offline' : saving ? 'saving' : dirty ? 'dirty' : 'saved');

  async function load(first = false) {
    try {
      const n = await vault.note(path);
      if (!first && note && dirty) { if (n.hash !== note.hash) stale = true; return; } // keep what's being typed
      note = n; text = n.content; err = ''; stale = false; conflict = false;
    } catch (e) {
      if ((e as ApiError).status === 404 && !first) { ongone(); return; }
      if (first || !note) err = (e as ApiError).status === 404 ? `${path} isn’t in the vault anymore.` : (e as Error).message;
    }
  }
  $effect(() => { void path; untrack(() => { note = null; err = ''; load(true); }); });
  let seen = vaultLive.tick;
  $effect(() => { const t = vaultLive.tick; if (t !== seen) { seen = t; untrack(() => { if (!saving) load(); }); } });
  $effect(() => { if (mode === 'edit' && area) untrack(() => area!.focus({ preventScroll: true })); });

  async function save(force = false): Promise<boolean> {
    clearTimeout(saveT);
    if (!note || (!dirty && !force)) return true;
    if (saving) { saveT = window.setTimeout(() => save(), 300); return false; }
    saving = true;
    const sent = text;
    try {
      const n = await vault.save(note.path, sent, force ? '' : note.hash);
      note = n;
      if (text === sent) text = n.content;
      conflict = stale = offline = false;
      return true;
    } catch (e) {
      const er = e as ApiError;
      if (er.status === 409) conflict = true;
      else if (er.network || er.timeout) { offline = true; saveT = window.setTimeout(() => save(), 4000); } // kept; tried again until Orbit answers
      else toast(er.message, { error: true });
      return false;
    } finally { saving = false; }
  }
  function typed() { clearTimeout(saveT); if (!conflict) saveT = window.setTimeout(() => save(), offline ? 4000 : 900); }
  onDestroy(() => { clearTimeout(saveT); clearTimeout(savedT); if (note && text !== note.content && !conflict) vault.save(note.path, text, note.hash).catch(() => toast(`Couldn’t save ${note!.title}`, { error: true })); });

  async function setMode(m: 'read' | 'book' | 'edit') { if (m !== 'edit' && !offline) await save(); mode = m; }

  // apply: an edit through the browser's own editing, so Ctrl Z still undoes it
  function apply(ed: TextEdit, select = false) {
    if (!area) return;
    area.focus();
    area.setSelectionRange(ed.from, ed.to);
    const ok = ed.insert ? document.execCommand('insertText', false, ed.insert) : ed.from === ed.to || document.execCommand('delete');
    if (!ok) { area.setRangeText(ed.insert, ed.from, ed.to, 'end'); text = area.value; typed(); }
    if (ed.caret !== undefined) area.setSelectionRange(ed.caret, ed.caret);
    else if (select) area.setSelectionRange(ed.from, ed.from + ed.insert.length);
  }
  function edKey(e: KeyboardEvent) {
    if (!area || e.isComposing) return;
    const cmd = (e.ctrlKey || e.metaKey) && !e.altKey, k = e.key.toLowerCase(), s = area.selectionStart, en = area.selectionEnd;
    if (cmd && k === 's') { e.preventDefault(); save().then((ok) => ok && toast('Saved', { ms: 1200 })); }
    else if (cmd && !e.shiftKey && (k === 'b' || k === 'i')) { e.preventDefault(); apply(wrapSelection(text, s, en, k === 'b' ? '**' : '*'), s !== en); }
    else if (e.key === 'Escape') { e.preventDefault(); setMode('read'); } // keeps the sheet open (App's Esc skips handled keys)
    else if (e.key === 'Enter' && !e.shiftKey && !cmd && s === en) {
      const ed = continueList(text, s);
      if (ed) { e.preventDefault(); apply(ed); }
    } else if (e.key === 'Tab' && !cmd) { // indent instead of leaving the editor
      e.preventDefault();
      if (s === en && !e.shiftKey) apply({ from: s, to: s, insert: '  ' });
      else { const ed = indentLines(text, s, en, e.shiftKey); if (ed.insert !== text.slice(ed.from, ed.to)) apply(ed, s !== en); }
    }
  }
  function winKey(e: KeyboardEvent) {
    if (e.defaultPrevented || !note || document.querySelector('.ask')) return;
    if ((e.ctrlKey || e.metaKey) && !e.altKey && !e.shiftKey && e.key.toLowerCase() === 'e') { e.preventDefault(); setMode(mode === 'edit' ? 'read' : 'edit'); }
  }
  async function keepMine() { await save(true); }
  async function takeTheirs() { clearTimeout(saveT); conflict = stale = offline = false; note = null; await load(true); }

  // reading view clicks: links open notes (a missing one is created), tags search, task boxes toggle
  async function click(e: MouseEvent) {
    const t = e.target as HTMLElement;
    if (t.closest('.bv')) return; // a base shown in the note handles its own clicks
    const box = t.closest<HTMLInputElement>('input[data-task]');
    if (box && note) {
      e.preventDefault();
      const was = note, next = toggleTask(note.content, Number(box.dataset.task));
      if (next === note.content) return;
      note = { ...note, content: next }; text = next; // shown at once; put back if the save fails
      try { note = await vault.save(was.path, next, was.hash); text = note.content; }
      catch (er) { note = was; text = was.content; toast((er as ApiError).status === 409 ? 'The note changed somewhere else — try again' : (er as Error).message, { error: true }); load(true); }
      return;
    }
    const rate = t.closest<HTMLButtonElement>('.snd .rate'); // a sound link's speed: 1×, 1.5×, 2×
    if (rate) {
      const au = rate.parentElement?.querySelector('audio');
      if (au) { au.playbackRate = nextSpeed(au.playbackRate); rate.textContent = speedLabel(au.playbackRate); rate.setAttribute('aria-label', `Playback speed ${speedLabel(au.playbackRate)}`); }
      return;
    }
    const img = t.closest<HTMLImageElement>('.md .pic img');
    if (img?.dataset.path) { e.preventDefault(); onopen(img.dataset.path); return; } // opens large, as a picture file does
    const a = t.closest<HTMLAnchorElement>('a');
    if (!a) return;
    if (a.classList.contains('tag')) { e.preventDefault(); ontag(a.dataset.tag || ''); return; }
    if (a.classList.contains('wl')) {
      e.preventDefault();
      if (a.dataset.path) return onopen(a.dataset.path);
      const target = a.dataset.target || '';
      if (!target) return;
      const rel = /^\.\.?\//.test(target); // ./x, ../x: next to this note, never outside the vault
      const at = rel ? relPath(parentOf(path), target) : target;
      if (!at) return;
      const p = at.includes('/') ? (/\.md$/i.test(at) ? at : `${at}.md`) : joinPath(parentOf(path), noteFile(at));
      try { await vault.save(p, `# ${baseName(target).replace(/\.md$/i, '')}\n\n`, 'new'); }
      catch (er) { if ((er as ApiError).status !== 409) { toast((er as Error).message, { error: true }); return; } }
      onopen(p, true);
    }
  }

  async function rename() {
    if (!note) return;
    const v = await ask({ title: 'Rename note', text: 'A path moves it to another folder. Links that name it by path follow it.', value: note.path, ok: 'Rename' });
    if (!v || v === note.path) return;
    const to = /\.md$/i.test(v) ? v : `${v}.md`;
    if (!(await save())) return;
    try { await vault.move(note.path, to); ongone(to); } catch (e) { toast((e as Error).message, { error: true }); }
  }
  async function remove() {
    if (!note) return;
    const v = await ask({ title: `Delete “${note.title}”?`, text: 'It moves to the vault’s .trash folder on this PC, and is deleted on your other PCs.', ok: 'Delete', danger: true, field: false });
    if (v === null) return;
    clearTimeout(saveT);
    const p = note.path;
    note = null;
    try { await vault.del(p); toast('Moved to the trash'); ongone(); } catch (e) { toast((e as Error).message, { error: true }); load(true); }
  }
  // the CRM (docs/NOTES.md 11): a note becomes a record by its `type`; one that has another type is left alone
  const isRecord = $derived(!!note && !!recordKind(note));
  const KIND_ITEMS: MenuItem[] = KINDS.map((k) => ({ id: k.id, label: k.label, icon: k.icon }));
  function askKind() {
    const has = cellText(prop(note!, 'type')).trim();
    if (has) toast(`This note already has the type “${has}”.`); else tick().then(() => (kinds = true));
  }
  async function addToCrm(kind: Kind) {
    if (!note || !(await save())) return;
    const { path: p, title } = note;
    try {
      const has = await addType(p, kind);
      if (has) { toast(`This note already has the type “${has}”.`); return; }
      toast(`“${title}” is in the CRM as a ${kindInfo(kind).label.toLowerCase()}`);
      await load();
    } catch (e) { toast((e as ApiError).status === 409 ? 'The note changed somewhere else. Try again.' : (e as Error).message, { error: true }); load(); }
  }
  const items = $derived<MenuItem[]>([
    { id: 'rename', label: 'Rename or move…', icon: 'edit' },
    { id: 'copy', label: 'Copy link to this note', icon: 'link' },
    { id: 'agent', label: 'Copy path for agent', icon: 'sparkles' },
    ...(canReveal.ok ? [{ id: 'reveal', label: `Reveal in ${revealName(host)}`, icon: 'folder' }] : []),
    ...pdfMenuItem(way),
    ...(note && !isRecord && !baseName(note.path).startsWith('_') ? [{ id: 'crm', label: 'Add to CRM…', icon: 'briefcase' }] : []),
    { id: 'mono', label: 'Monospace editor', icon: 'type', checked: mono },
    { id: 'delete', label: 'Delete', icon: 'trash', danger: true, sep: true },
  ]);
  // Download as PDF: the reading view's text with its properties under the title, saved or printed (lib/notepdf.ts)
  async function pdf() {
    if (!note || !way || pdfBusy) return;
    if (mode === 'edit') { await setMode('read'); await tick(); }
    pdfBusy = true; saved = ''; clearTimeout(savedT);
    try {
      const r = await savePdf({ title: note.title, html: paperHtml(propList, note.tags, note.content, md(true)), way });
      if (r.saved) { saved = r.saved; savedT = window.setTimeout(() => (saved = ''), 15000); }
    } catch (e) { toast((e as Error).message || 'Couldn’t make the PDF', { error: true }); }
    finally { pdfBusy = false; }
  }
  async function showPdf() {
    try { await api('/api/app/pdf', { method: 'POST', body: { show: true } }); } catch (e) { toast((e as Error).message, { error: true }); }
  }
  function act(id: string) {
    if (id === 'rename') rename();
    else if (id === 'delete') remove();
    else if (id === 'pdf') pdf();
    else if (id === 'crm') askKind();
    else if (id === 'agent') copyPath(note!.path);
    else if (id === 'reveal') reveal(note!.path);
    else if (id === 'mono') { mono = !mono; try { localStorage.setItem('orbit.notes.mono', mono ? '1' : '0'); } catch { /* private mode */ } }
    else if (id === 'copy' && note) navigator.clipboard?.writeText(`[[${note.path.replace(/\.md$/i, '')}]]`).then(() => toast('Link copied'), () => toast('Couldn’t copy', { error: true }));
  }
</script>

<svelte:window onkeydown={winKey} />

{#if err}
  <div class="nempty" role="alert"><Icon name="alert" size={34} stroke={1.5} /><strong>Can’t open this note</strong><p>{err}</p>
    <div class="acts"><button type="button" class="btn sm press" onclick={() => { err = ''; load(true); }}>Try again</button></div></div>
{:else if !note}
  <div class="sk" aria-busy="true" aria-label="Loading"><span class="nsk w4"></span><span class="nsk t"></span><span class="nsk w9"></span><span class="nsk w8"></span><span class="nsk w9"></span><span class="nsk w6"></span></div>
{:else}
  <article class="note nview">
    <div class="bar">
      <nav class="crumb" aria-label="Folder">
        {#each crumbs as c, i (i)}<button type="button" onclick={() => onopen(crumbs.slice(0, i + 1).join('/'))}>{c}</button><span aria-hidden="true">/</span>{:else}<span class="root">Vault</span>{/each}
      </nav>
      <span class="st {status}" role="status" title={status === 'offline' ? 'Orbithread isn’t answering. Your text is kept here and saved as soon as it is back.' : status === 'saved' ? `Saved · edited ${fmtWhen(note.mtime)}` : undefined}>
        {#if status === 'saving'}<span class="spin"></span>Saving…
        {:else if status === 'offline'}<Icon name="wifi_off" size={13} />Offline
        {:else if status === 'conflict'}<Icon name="alert" size={13} />Changed elsewhere
        {:else if status === 'dirty'}<i></i>Edited
        {:else if mode === 'edit'}<Icon name="check" size={13} />Saved
        {:else}{fmtWhen(note.mtime)}{/if}
      </span>
      <div class="seg" role="radiogroup" aria-label="View">
        <button type="button" role="radio" aria-checked={mode === 'read'} onclick={() => setMode('read')} title={`Read · ${mod} E`}><Icon name="note" size={14} /><span>Read</span></button>
        <button type="button" role="radio" aria-checked={mode === 'book'} onclick={async () => { if (whole && onbook) { if (!offline) await save(); mode = 'read'; onbook(); } else setMode('book'); }} disabled={!note.content.trim()} title={whole ? `Read “${baseName(whole)}” as a book, from here` : 'Book: pages that turn'}><Icon name="book" size={14} /><span>Book</span></button>
        <button type="button" role="radio" aria-checked={mode === 'edit'} onclick={() => setMode('edit')} title={`Edit · ${mod} E`}><Icon name="pen" size={14} /><span>Edit</span></button>
      </div>
      {#if isRecord}<button type="button" class="btn sm ghost press oc" onclick={async () => { if (await save()) onopen(`crm:${note!.path}`); }} title="Open in CRM"><Icon name="briefcase" size={14} /><span>Open in CRM</span></button>{/if}
      <div class="mw">
        <button type="button" class="ib sm press" class:on={menu} onclick={() => (menu = !menu)} onpointerenter={askReveal} onfocus={askReveal} aria-label="More" aria-haspopup="menu" aria-expanded={menu} title="More"><Icon name="ellipsis" size={17} /></button>
        {#if menu}<Menu label="Note" {items} onpick={act} onclose={() => (menu = false)} />{/if}
        {#if kinds}<Menu label="Add to CRM as" items={KIND_ITEMS} onpick={(id) => addToCrm(id as Kind)} onclose={() => (kinds = false)} />{/if}
      </div>
    </div>

    {#if conflict || stale}
      <div class="warn" role="alert">
        <Icon name="swap" size={16} />
        <span class="grow">{conflict ? 'This note changed somewhere else since you opened it.' : 'This note changed somewhere else while you were typing.'}</span>
        <button type="button" class="btn sm press" onclick={takeTheirs}>Load theirs</button>
        <button type="button" class="btn sm primary press" onclick={keepMine}>Keep mine</button>
      </div>
    {/if}

    {#if pdfBusy || saved}
      <div class="pdfst" role="status">
        {#if pdfBusy}<span class="spin"></span><span class="grow">Making the PDF…</span>
        {:else}<Icon name="check" size={16} /><span class="grow">Saved to Downloads <small>{saved}</small></span>
          <button type="button" class="btn sm press" onclick={showPdf}>Show in folder</button>
          <button type="button" class="ib sm press" onclick={() => (saved = '')} aria-label="Close" title="Close"><Icon name="close" size={15} /></button>{/if}
      </div>
    {/if}

    {#if mode === 'edit'}
      <textarea class="src" class:mono bind:this={area} bind:value={text} oninput={typed} onkeydown={edKey} spellcheck="true" aria-label={`Edit ${note.title}`}
        placeholder={'# Title\n\nWrite in Markdown. [[Links]] to other notes, #tags, - [ ] tasks.'}></textarea>
      <p class="hint keys"><span>Markdown · saves by itself</span><span><kbd>{mod}</kbd> <kbd>B</kbd> bold</span><span><kbd>{mod}</kbd> <kbd>I</kbd> italic</span><span><kbd>{mod}</kbd> <kbd>S</kbd> save now</span><span><kbd>Esc</kbd> read</span><span class="wc">{words} word{words === 1 ? '' : 's'}</span></p>
    {:else if mode === 'book'}
      <OneBook title={note.title} {html} {path} onclose={() => (mode = 'read')} onclick={click} />
    {:else}
      {#if propList.length || note.tags.length}
        <dl class="props">
          {#each propList as [k, v] (k)}
            <dt>{k}</dt><dd>{#if typeof v === 'boolean'}<Icon name={v ? 'check' : 'close'} size={14} />{:else if linksIn(v).length}<LinkText value={v} from={note.path} />{:else if Array.isArray(v)}{#each v as x, i (i)}<span class="pill">{cellText(x)}</span>{/each}{:else}{propText(v)}{/if}</dd>
          {/each}
          {#if note.tags.length}
            <dt>tags</dt><dd>{#each note.tags as t (t)}<button type="button" class="pill tagp press" onclick={() => ontag(t)}>#{t}</button>{/each}</dd>
          {/if}
        </dl>
      {/if}
      <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
      <div class="mdw" onclick={click} onerrorcapture={(e) => { if (e.target instanceof HTMLImageElement && e.target.closest('.md')) markBroken(e.target); }}>
        {#each parts as part, i (i)}
          {#if part.base !== undefined}
            <BaseView inline={part.base} from={path} embedded {onopen} {ontag} {ask} />
          {:else}<div class="md">{@html part.html}</div>{/if}
        {/each}
      </div>
      {#if !note.content.trim()}
        <div class="nempty"><Icon name="pen" size={30} stroke={1.5} /><strong>{note.title}</strong><p>This note is empty.</p>
          <div class="acts"><button type="button" class="btn sm primary press" onclick={() => setMode('edit')}>Start writing</button></div></div>
      {/if}

      {#if note.backlinks.length || note.links.length}
        <section class="rel">
          {#if note.backlinks.length}
            <h3 class="label">Linked from</h3>
            <ul>{#each note.backlinks as b (b.path)}<li><button type="button" class="rl press" onclick={() => onopen(b.path)}><Icon name="link" size={14} /><span>{b.title}</span><small>{parentOf(b.path)}</small></button></li>{/each}</ul>
          {/if}
          {#if note.links.length}
            <h3 class="label">Links to</h3>
            <ul>{#each note.links as l (l.target)}<li><button type="button" class="rl press" class:missing={!l.path} disabled={!l.path} onclick={() => l.path && onopen(l.path)}><Icon name={l.path && !/\.md$/i.test(l.path) ? 'file' : 'note'} size={14} /><span>{l.target}</span>{#if !l.path}<small>not created yet</small>{/if}</button></li>{/each}</ul>
          {/if}
        </section>
      {/if}
      {#if note.content.trim()}<p class="hint end">{words} word{words === 1 ? '' : 's'} · edited {fmtWhen(note.mtime)}</p>{/if}
    {/if}
  </article>
{/if}

<style>
  .note { display: flex; flex-direction: column; min-height: 100%; }
  .bar { position: sticky; top: 0; z-index: 5; display: flex; align-items: center; gap: 6px; margin: -16px calc(var(--pad) * -1) 14px; padding: 8px var(--pad); background: color-mix(in srgb, var(--bg) 86%, transparent); backdrop-filter: blur(10px); }
  .mw { position: relative; }
  .crumb { flex: 1; min-width: 0; display: flex; align-items: center; gap: 2px; color: var(--muted); font-size: var(--fs-meta); white-space: nowrap; overflow: hidden; }
  .crumb button { padding: 3px 5px; border-radius: 6px; color: inherit; overflow: hidden; text-overflow: ellipsis; min-width: 20px; }
  .crumb button:hover { background: var(--raised); color: var(--text); }
  .crumb span { color: var(--faint); }
  .crumb .root { padding: 3px 5px; }
  .st { display: inline-flex; align-items: center; gap: 5px; color: var(--faint); font-size: var(--fs-meta); margin-right: 2px; white-space: nowrap; }
  .st .spin { width: 10px; height: 10px; border-width: 1.5px; }
  .st i { width: 6px; height: 6px; border-radius: 50%; background: var(--warn); }
  .st.saved :global(svg) { color: var(--live); }
  .st.offline { color: var(--bad); }
  .st.conflict { color: var(--warn); }
  @media (max-width: 480px) { .seg span, .oc span { display: none; } .seg > button { padding: 0 10px; } }
  .warn { display: flex; align-items: center; flex-wrap: wrap; gap: 8px; padding: 10px 12px; margin-bottom: 12px; border-radius: 12px; background: color-mix(in srgb, var(--warn) 12%, var(--surface)); color: var(--text); font-size: 13px; }
  .warn .grow { flex: 1 1 200px; }
  .pdfst { display: flex; align-items: center; flex-wrap: wrap; gap: 8px; padding: 8px 8px 8px 12px; margin-bottom: 12px; border-radius: 12px; background: color-mix(in srgb, var(--live) 10%, var(--surface)); color: var(--text); font-size: 13px; }
  .pdfst .grow { flex: 1 1 200px; min-width: 0; }
  .pdfst small { margin-left: 4px; color: var(--muted); overflow-wrap: anywhere; }
  .pdfst > :global(svg) { color: var(--live); }
  .pdfst .spin { width: 12px; height: 12px; border-width: 1.5px; }
  .md :global(.pic img) { cursor: zoom-in; } /* a click opens it large */
  .src {
    flex: 1; min-height: 62vh; field-sizing: content; width: 100%; resize: none; padding: 18px 20px; border-radius: 14px; border: 1px solid var(--line); background: var(--surface);
    font: 15.5px/1.7 var(--font); color: var(--text); outline: none; tab-size: 2; overflow-wrap: break-word; caret-color: var(--live);
    transition: border-color 140ms ease-out, box-shadow 140ms ease-out;
  }
  .src.mono { font: 13.5px/1.7 ui-monospace, 'Cascadia Mono', 'Cascadia Code', Consolas, monospace; }
  .src:focus { border-color: color-mix(in srgb, var(--live) 55%, var(--line)); box-shadow: 0 0 0 3px color-mix(in srgb, var(--live) 12%, transparent); }
  .src::placeholder { color: var(--faint); }
  .keys { display: flex; flex-wrap: wrap; gap: 4px 14px; margin-top: 8px; }
  .keys .wc { margin-left: auto; }
  .props { display: grid; grid-template-columns: minmax(70px, max-content) 1fr; gap: 7px 16px; padding: 12px 14px; margin-bottom: 18px; border-radius: 14px; background: var(--surface); border: 1px solid var(--line); font-size: 13px; }
  .props dt { color: var(--muted); }
  .props dd { display: flex; flex-wrap: wrap; gap: 4px; align-items: center; min-width: 0; overflow-wrap: anywhere; }
  .pill { display: inline-flex; align-items: center; padding: 1px 8px; border-radius: 999px; background: var(--raised); font-size: 12px; }
  .tagp { color: var(--live); }
  .rel { margin-top: 36px; padding-top: 16px; border-top: 1px solid var(--line); display: grid; gap: 6px; }
  .rel ul { list-style: none; padding: 0; display: grid; gap: 2px; margin-bottom: 8px; }
  .rl { display: flex; align-items: center; gap: 8px; width: 100%; padding: 7px 8px; border-radius: 9px; color: var(--text); font-size: 13.5px; }
  .rl > span { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .rl :global(svg) { color: var(--muted); }
  .rl:hover:not(:disabled) { background: var(--surface); }
  .rl small { color: var(--faint); margin-left: auto; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
  .rl.missing { color: var(--faint); }
  .end { margin-top: 28px; color: var(--faint); }
  .sk { display: grid; gap: 12px; padding-top: 6px; }
  .sk :global(.t) { margin: 6px 0 8px; }

</style>
