<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // A database as a table (docs/NOTES.md 2): one row per note in its folder, one column per field. Click a column
  // to sort, a cell to change it, a title to open the row's page. A change shows at once and is saved as the note's
  // property behind it; if the save fails the cell goes back to what it was. Select options are colored chips,
  // dates have a date picker, checkboxes toggle, and the last line adds a row. "Convert to base" writes an
  // Obsidian .base file over the same folder (docs/NOTES.md 9) and opens it; the database stays as it is.
  import { onDestroy, tick, untrack } from 'svelte';
  import Icon from '../components/Icon.svelte';
  import DbEdit from './DbEdit.svelte';
  import LinkText from './LinkText.svelte';
  import { linksIn } from '../lib/crm';
  import { ApiError } from '../lib/api';
  import { bases } from '../lib/bases';
  import { safeHref } from '../lib/markdown';
  import { FIELD_ICON, cellText, chipHue, fmtDate, fmtWhen, parseCell, sortRows, vault, vaultLive, type DB, type Field, type Row } from '../lib/notes.svelte';
  import { toast } from '../lib/ui.svelte';

  type AskFn = (o: { title: string; text?: string; value?: string; ok?: string; danger?: boolean; field?: boolean }) => Promise<string | null>;
  let { path, onopen, ongone, onbase, ask }: { path: string; onopen: (p: string, edit?: boolean) => void; ongone: (newPath?: string) => void; onbase?: (p: string) => void; ask: AskFn } = $props();

  const sortKey = untrack(() => `orbit.notes.sort.${path}`);
  const savedSort = (): { field: string; desc: boolean } => { try { const s = JSON.parse(localStorage.getItem(sortKey) || 'null'); if (s && typeof s.field === 'string') return { field: s.field, desc: !!s.desc }; } catch { /* none */ } return { field: 'title', desc: false }; };
  let db = $state<DB | null>(null), rows = $state<Row[]>([]), err = $state(''), loaded = $state(false), text = $state(''), editing = $state(false);
  let sort = $state(savedSort());
  let cell = $state<{ path: string; field: string; value: string } | null>(null); // the cell with an input in it
  let pop = $state<{ path: string; field: string; x: number; y: number; add: string } | null>(null); // the open options list
  let adding = $state(false), newTitle = $state(''), addBusy = $state(false), wrap = $state<HTMLElement>(), popEl = $state<HTMLElement>();
  let pending = 0, missed = false; // saves on their way; a live update that waited for them
  const shown = $derived(sortRows(rows, sort.field, sort.desc));
  const fields = $derived(db?.fields || []);
  const popRow = $derived(pop ? rows.find((r) => r.path === pop!.path) : undefined);
  const popField = $derived(pop ? fields.find((f) => f.name === pop!.field) : undefined);

  async function load() {
    try {
      const r = await vault.query(path, { limit: 1000, text: text.trim() || undefined });
      if (pending) { missed = true; return; }
      rows = r.rows || [];
      if (r.db) db = r.db; else db ??= (await vault.dbs()).find((d) => d.path === path) || null;
      err = '';
    } catch (e) { err = (e as Error).message; }
    finally { loaded = true; }
  }
  $effect(() => { void path; untrack(() => { load(); }); });
  let seen = vaultLive.tick;
  $effect(() => { const t = vaultLive.tick; if (t !== seen) { seen = t; untrack(() => { if (cell || pop || pending) missed = true; else load(); }); } });
  let tT = 0;
  function search() { clearTimeout(tT); tT = window.setTimeout(load, 180); }
  onDestroy(() => clearTimeout(tT));
  const catchUp = () => { if (missed && !pending && !cell && !pop) { missed = false; load(); } };

  function by(f: string) { sort = sort.field === f ? { field: f, desc: !sort.desc } : { field: f, desc: false }; try { localStorage.setItem(sortKey, JSON.stringify(sort)); } catch { /* private mode */ } }
  const aria = (f: string) => (sort.field === f ? (sort.desc ? 'descending' : 'ascending') : 'none');

  // set: the new value shows now; the save follows (one at a time per row, each with the row's newest hash).
  const chains = new Map<string, Promise<void>>();
  const same = (a: unknown, b: unknown) => JSON.stringify(a ?? null) === JSON.stringify(b ?? null);
  const put = (p: string, patch: (r: Row) => Row) => { rows = rows.map((r) => (r.path === p ? patch(r) : r)); };
  function set(r: Row, f: Field, value: unknown) {
    const before = r.props[f.name];
    if (same(before, value)) return;
    put(r.path, (x) => ({ ...x, props: { ...x.props, [f.name]: value ?? undefined } }));
    pending++;
    const run = async () => {
      const cur = rows.find((x) => x.path === r.path);
      try {
        const n = await vault.props(r.path, { [f.name]: value ?? null }, cur?.hash ?? r.hash);
        put(r.path, (x) => ({ ...x, hash: n.hash, mtime: n.mtime }));
      } catch (e) {
        put(r.path, (x) => ({ ...x, props: { ...x.props, [f.name]: before } })); // back to what it was
        const c = (e as ApiError).status === 409;
        toast(c ? `“${r.title}” changed somewhere else — reloaded` : `Couldn’t save ${f.name}: ${(e as Error).message}`, { error: true });
        if (c) missed = true;
      } finally { pending--; catchUp(); }
    };
    const chain = (chains.get(r.path) || Promise.resolve()).then(run);
    chains.set(r.path, chain);
  }

  function startEdit(r: Row, f: Field) { pop = null; cell = { path: r.path, field: f.name, value: cellText(r.props[f.name]) }; }
  function commit(r: Row, f: Field, v: string) { if (!live(r, f)) return; const was = cell?.value; cell = null; if (v !== was) set(r, f, parseCell(f.type, v)); catchUp(); }
  function cellKey(e: KeyboardEvent, r: Row, f: Field) {
    if (e.key === 'Enter') { e.preventDefault(); commit(r, f, (e.currentTarget as HTMLInputElement).value); refocus(r, f); }
    else if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); cell = null; refocus(r, f); catchUp(); }
  }
  const id = (r: Row, f: Field) => `${r.path}\n${f.name}`;
  const refocus = (r: Row, f: Field) => tick().then(() => [...(wrap?.querySelectorAll<HTMLElement>('[data-c]') || [])].find((el) => el.dataset.c === id(r, f))?.focus());
  const focus = (el: HTMLInputElement) => { el.focus(); if (el.type === 'date' || el.type === 'datetime-local') { try { el.showPicker(); } catch { /* needs a user gesture */ } } else el.select(); };
  const asList = (v: unknown): string[] => (Array.isArray(v) ? v.map(cellText) : v === null || v === undefined || v === '' ? [] : [cellText(v)]);
  const live = (r: Row, f: Field) => cell?.path === r.path && cell.field === f.name;
  const dateType = (v: unknown) => (/T\d/.test(cellText(v)) ? 'datetime-local' : 'date');

  // the options list (select, multi): under its cell, kept inside the window
  function openPop(e: MouseEvent, r: Row, f: Field) {
    if (pop?.path === r.path && pop.field === f.name) { pop = null; return; }
    cell = null;
    const b = (e.currentTarget as HTMLElement).getBoundingClientRect(), w = 232;
    pop = { path: r.path, field: f.name, x: Math.max(8, Math.min(b.left, window.innerWidth - w - 8)), y: b.bottom + 4 > window.innerHeight - 220 ? Math.max(8, b.top - 4 - 240) : b.bottom + 4, add: '' };
    tick().then(() => popEl?.querySelector<HTMLElement>('button, input')?.focus());
  }
  function closePop(back = false) { const r = popRow, f = popField; pop = null; if (back && r && f) refocus(r, f); catchUp(); }
  // every option worth offering: the field's own, then values other rows use
  const optionsOf = (f: Field) => { const s = new Map<string, string>(); for (const o of f.options || []) s.set(o.toLowerCase(), o); for (const r of rows) for (const v of asList(r.props[f.name])) if (!s.has(v.toLowerCase())) s.set(v.toLowerCase(), v); return [...s.values()]; };
  function choose(o: string | null) {
    if (!popRow || !popField) return;
    if (popField.type === 'multi') {
      const curv = asList(popRow.props[popField.name]);
      if (o === null) set(popRow, popField, null);
      else set(popRow, popField, curv.some((x) => x.toLowerCase() === o.toLowerCase()) ? (curv.filter((x) => x.toLowerCase() !== o.toLowerCase()).length ? curv.filter((x) => x.toLowerCase() !== o.toLowerCase()) : null) : [...curv, o]);
    } else { const r = popRow, f = popField; set(r, f, o); pop = null; refocus(r, f); catchUp(); }
  }
  function popKey(e: KeyboardEvent) {
    if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); closePop(true); return; }
    if (e.key !== 'ArrowDown' && e.key !== 'ArrowUp') return;
    const b = [...(popEl?.querySelectorAll<HTMLElement>('button, input') || [])], i = b.indexOf(document.activeElement as HTMLElement);
    e.preventDefault();
    b[(i + (e.key === 'ArrowDown' ? 1 : -1) + b.length) % b.length]?.focus();
  }
  function addOption(e: Event) { e.preventDefault(); const v = pop?.add.trim(); if (!v || !pop) return; pop.add = ''; choose(v); }
  function outside(e: PointerEvent) { if (pop && popEl && !popEl.contains(e.target as Node) && !(e.target as HTMLElement).closest?.('[data-pop]')) closePop(); }

  async function addRow(e: Event) {
    e.preventDefault();
    const t = newTitle.trim();
    if (!db || !t || addBusy) return;
    addBusy = true;
    try {
      const n = await vault.addRow(db.path, t);
      if (!rows.some((r) => r.path === n.path)) rows = [...rows, { path: n.path, title: n.title, props: n.props || {}, mtime: n.mtime, hash: n.hash }];
      newTitle = '';
    } catch (er) { toast((er as Error).message, { error: true }); }
    finally { addBusy = false; }
  }
  const startAdd = () => { adding = true; };
  const addFocus = (el: HTMLInputElement) => { el.focus(); el.scrollIntoView({ block: 'nearest' }); };
  let converting = $state(false);
  async function toBase() {
    if (!db || !onbase || converting) return;
    converting = true;
    try { const r = await bases.fromDb(path); toast('Base made — the same rows, with table, board and calendar views'); onbase(r.path); }
    catch (e) {
      if ((e as ApiError).status !== 409) { toast((e as Error).message, { error: true }); return; }
      const b = (await bases.list().catch(() => [])).find((x) => x.path.toLowerCase().startsWith(`${path.toLowerCase()}/`)); // there is one already: open it
      if (b) onbase(b.path); else toast('This folder has a base already', { error: true });
    } finally { converting = false; }
  }
  async function remove() {
    if (!db) return;
    const v = await ask({ title: `Delete ${db.name} and its ${rows.length} row${rows.length === 1 ? '' : 's'}?`, text: 'The folder moves to the vault’s .trash on this PC, and is deleted on your other PCs.', ok: 'Delete', danger: true, field: false });
    if (v === null) return;
    try { await vault.del(path); toast('Moved to the trash'); ongone(); } catch (e) { toast((e as Error).message, { error: true }); }
  }
</script>

<svelte:window onpointerdowncapture={outside} onresize={() => closePop()} />

<div class="dv nview">
  <div class="bar">
    <h1><Icon name="database" size={20} /><span>{db?.name || path.slice(path.lastIndexOf('/') + 1)}</span></h1>
    {#if onbase}<button type="button" class="btn sm ghost press" onclick={toBase} disabled={!db || converting} title="Make an Obsidian base (.base) over this database: table, board and calendar views">{#if converting}<span class="spin"></span>{:else}<Icon name="dashboard" size={14} />{/if}Convert to base</button>{/if}
    <button type="button" class="ib sm press" onclick={() => (editing = true)} disabled={!db} aria-label="Edit name and fields" title="Edit name and fields"><Icon name="settings" size={16} /></button>
    <button type="button" class="ib sm press" onclick={remove} disabled={!db} aria-label="Delete database" title="Delete database"><Icon name="trash" size={16} /></button>
  </div>
  {#if db?.description}<p class="desc">{db.description}</p>{/if}
  {#if err}<p class="err" role="alert">{err}</p>{/if}
  <div class="tools">
    <div class="q"><Icon name="search" size={14} /><input type="text" role="searchbox" bind:value={text} oninput={search} placeholder="Filter rows" aria-label="Filter rows" autocomplete="off" /></div>
    <span class="count" aria-live="polite">{loaded ? `${rows.length} row${rows.length === 1 ? '' : 's'}` : ''}</span>
    <button type="button" class="btn sm primary press" onclick={startAdd} disabled={!db}><Icon name="plus" size={14} />New</button>
  </div>

  <div class="tw" bind:this={wrap} onscroll={() => pop && closePop()}>
    <table>
      <thead><tr>
        <th class="ti" aria-sort={aria('title')}><button type="button" onclick={() => by('title')}><Icon name="type" size={13} /><span>Title</span>{#if sort.field === 'title'}<Icon name={sort.desc ? 'chevron_down' : 'chevron_up'} size={12} />{/if}</button></th>
        {#each fields as f (f.name)}
          <th aria-sort={aria(f.name)}><button type="button" onclick={() => by(f.name)} title={`${f.name} · ${f.type}`}><Icon name={FIELD_ICON[f.type] || 'type'} size={13} /><span>{f.name}</span>{#if sort.field === f.name}<Icon name={sort.desc ? 'chevron_down' : 'chevron_up'} size={12} />{/if}</button></th>
        {/each}
        <th aria-sort={aria('mtime')}><button type="button" onclick={() => by('mtime')}><Icon name="clock" size={13} /><span>Edited</span>{#if sort.field === 'mtime'}<Icon name={sort.desc ? 'chevron_down' : 'chevron_up'} size={12} />{/if}</button></th>
      </tr></thead>
      <tbody>
        {#if !loaded}
          {#each [0, 1, 2, 3] as i (i)}<tr class="skr"><td class="ti"><span class="nsk w8"></span></td>{#each [0, 1, 2] as j (j)}<td><span class="nsk w6"></span></td>{/each}</tr>{/each}
        {/if}
        {#each shown as r (r.path)}
          <tr>
            <td class="ti"><button type="button" class="open" onclick={() => onopen(r.path)} title="Open this row’s page"><span>{r.title}</span><Icon name="arrow_right" size={13} /></button></td>
            {#each fields as f (f.name)}
              {@const v = r.props[f.name]}
              <td class={f.type}>
                {#if f.type === 'checkbox'}
                  <button type="button" class="ck" role="checkbox" aria-checked={v === true} aria-label={`${f.name}, ${r.title}`} data-c={id(r, f)} onclick={() => set(r, f, v !== true)}><i></i></button>
                {:else if f.type === 'select' || f.type === 'multi'}
                  <button type="button" class="cv" class:act={pop?.path === r.path && pop.field === f.name} data-pop data-c={id(r, f)} aria-haspopup="listbox" aria-expanded={pop?.path === r.path && pop.field === f.name}
                    aria-label={`${f.name}, ${r.title}: ${cellText(v) || 'empty'}`} onclick={(e) => openPop(e, r, f)}>
                    {#each asList(v) as x (x)}{@const h = chipHue(x, f.options)}<span class="nchip" class:n={h < 0} style:--h={h}>{x}</span>{/each}
                  </button>
                {:else if live(r, f)}
                  <input class="ce" use:focus type={f.type === 'date' ? dateType(v) : f.type === 'number' ? 'number' : f.type === 'url' ? 'url' : 'text'} step={f.type === 'number' ? 'any' : undefined} value={cell?.value}
                    aria-label={`${f.name}, ${r.title}`} onkeydown={(e) => cellKey(e, r, f)} onblur={(e) => commit(r, f, (e.currentTarget as HTMLInputElement).value)} />
                {:else}
                  <button type="button" class="cv" data-c={id(r, f)} onclick={() => startEdit(r, f)} aria-label={`${f.name}, ${r.title}: ${cellText(v) || 'empty'}`}>
                    {#if linksIn(v).length}<!-- the links lie over the cell -->{:else if f.type === 'date'}<span class="tx">{fmtDate(v)}</span>
                    {:else if f.type === 'url' && v}<span class="tx url">{cellText(v).replace(/^https?:\/\/(www\.)?/i, '')}</span>
                    {:else}<span class="tx">{cellText(v)}</span>{/if}
                  </button>
                  {#if linksIn(v).length}<span class="lks"><LinkText value={v} from={r.path} /></span>{/if}
                  {#if f.type === 'url' && safeHref(cellText(v))}<a class="go" href={safeHref(cellText(v))} target="_blank" rel="noopener noreferrer" aria-label={`Open ${cellText(v)}`} title="Open link"><Icon name="external" size={13} /></a>{/if}
                {/if}
              </td>
            {/each}
            <td class="mt">{fmtWhen(r.mtime)}</td>
          </tr>
        {/each}
        {#if loaded && !shown.length}
          <tr><td class="none" colspan={fields.length + 2}>{text.trim() ? 'No rows match that filter.' : 'No rows yet — add the first one below.'}</td></tr>
        {/if}
      </tbody>
      {#if db}
        <tfoot><tr><td colspan={fields.length + 2}>
          {#if adding}
            <form class="addf" onsubmit={addRow}>
              <Icon name="plus" size={14} />
              <input use:addFocus bind:value={newTitle} placeholder="Title of the new row" aria-label="Title of the new row" disabled={addBusy} autocomplete="off"
                onkeydown={(e) => { if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); adding = false; newTitle = ''; } }} onblur={() => { if (!newTitle.trim()) adding = false; }} />
              {#if addBusy}<span class="spin"></span>{/if}
            </form>
          {:else}
            <button type="button" class="addb" onclick={startAdd}><Icon name="plus" size={14} />New row</button>
          {/if}
        </td></tr></tfoot>
      {/if}
    </table>
  </div>
  <p class="hint">Each row is a note in <span class="mono">{path}</span> — its properties are the columns. Agents query it with <span class="mono">db_query</span>.</p>
</div>

{#if pop && popRow && popField}
  {@const curv = asList(popRow.props[popField.name])}
  <div class="pop" role="listbox" aria-label={popField.name} aria-multiselectable={popField.type === 'multi'} tabindex="-1" bind:this={popEl} style:left={`${pop.x}px`} style:top={`${pop.y}px`} onkeydown={popKey}>
    {#each optionsOf(popField) as o (o)}
      {@const on = curv.some((x) => x.toLowerCase() === o.toLowerCase())}
      {@const h = chipHue(o, popField.options)}
      <button type="button" class="po" role="option" aria-selected={on} onclick={() => choose(popField.type === 'select' && on ? null : o)}><span class="nchip" class:n={h < 0} style:--h={h}>{o}</span>{#if on}<Icon name="check" size={14} />{/if}</button>
    {:else}<p class="hint pn">No options yet — type one below.</p>{/each}
    <form class="pa" onsubmit={addOption}><input bind:value={pop.add} placeholder={popField.type === 'multi' ? 'Add another…' : 'Something else…'} aria-label="A new option" autocomplete="off" /></form>
    {#if curv.length}<button type="button" class="po clear" onclick={() => { choose(null); if (popField.type === 'multi') closePop(true); }}><Icon name="close" size={13} />Clear</button>{/if}
  </div>
{/if}
{#if editing && db}<DbEdit {db} onclose={(d) => { editing = false; if (d) { db = d; load(); } }} />{/if}

<style>
  .dv { display: grid; gap: 12px; min-width: 0; }
  .bar { display: flex; align-items: center; gap: 4px; }
  h1 { flex: 1; display: flex; align-items: center; gap: 10px; font-size: 22px; font-weight: 660; letter-spacing: -.015em; min-width: 0; }
  h1 :global(svg) { color: var(--live); }
  h1 span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .desc { color: var(--muted); font-size: 13.5px; margin-top: -6px; }
  .tools { display: flex; align-items: center; gap: 10px; }
  .q { flex: 1; max-width: 320px; display: flex; align-items: center; gap: 8px; height: 32px; padding: 0 10px; border-radius: 10px; border: 1px solid var(--line); background: var(--surface); color: var(--muted); }
  .q:focus-within { border-color: color-mix(in srgb, var(--live) 70%, var(--line)); box-shadow: 0 0 0 3px color-mix(in srgb, var(--live) 18%, transparent); }
  .q input { flex: 1; min-width: 0; border: 0; background: none; outline: none; color: var(--text); font-size: 13px; }
  .q input::placeholder { color: var(--faint); }
  .count { flex: 1; color: var(--faint); font-size: 12px; white-space: nowrap; }

  /* the table scrolls inside its box, so the header row and the title column stay in view */
  .tw { container-type: inline-size; overflow: auto; max-height: calc(100vh - 250px); min-height: 120px; border-radius: 14px; border: 1px solid var(--line); background: var(--surface); scrollbar-width: thin; overscroll-behavior-x: contain; }
  table { border-collapse: separate; border-spacing: 0; width: 100%; font-size: 13.5px; }
  th { position: sticky; top: 0; z-index: 2; text-align: left; font-weight: 500; color: var(--muted); background: var(--surface); border-bottom: 1px solid var(--line); white-space: nowrap; padding: 0; }
  th + th, td + td { border-left: 1px solid color-mix(in srgb, var(--line) 60%, transparent); }
  th button { display: flex; align-items: center; gap: 6px; width: 100%; height: 36px; padding: 0 12px; color: inherit; font-size: 12.5px; }
  th button:hover { color: var(--text); background: var(--raised); }
  th button:focus-visible, .cv:focus-visible, .open:focus-visible, .ck:focus-visible, .addb:focus-visible { outline-offset: -2px; }
  th[aria-sort='ascending'], th[aria-sort='descending'] { color: var(--text); }
  td { position: relative; border-bottom: 1px solid color-mix(in srgb, var(--line) 60%, transparent); padding: 0; height: 38px; vertical-align: middle; min-width: 104px; max-width: 320px; }
  .ti { position: sticky; left: 0; z-index: 1; min-width: 180px; background: var(--surface); }
  th.ti { z-index: 3; }
  @media (max-width: 560px) { .ti { min-width: 132px; max-width: 46vw; } .tw { max-height: calc(100vh - 230px); } }
  tbody tr:hover td { background: color-mix(in srgb, var(--raised) 55%, var(--surface)); }
  .open { display: flex; align-items: center; gap: 6px; width: 100%; height: 38px; padding: 0 12px; font-weight: 550; color: var(--text); text-align: left; }
  .open span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; min-width: 0; }
  .open :global(svg) { color: var(--faint); opacity: 0; transition: opacity 120ms ease-out; }
  .open:hover span { text-decoration: underline; text-decoration-color: var(--faint); text-underline-offset: 3px; }
  .open:hover :global(svg), .open:focus-visible :global(svg) { opacity: 1; }
  .cv { display: flex; gap: 4px; align-items: center; width: 100%; height: 38px; padding: 0 12px; color: var(--text); text-align: left; overflow: hidden; cursor: text; }
  td.select .cv, td.multi .cv { cursor: pointer; }
  .cv:hover, .cv.act { background: var(--raised); }
  .cv.act { box-shadow: inset 0 0 0 1.5px var(--live); }
  .tx { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; min-width: 0; }
  .url { color: var(--live); }
  .lks { position: absolute; inset: 0 34px 0 12px; display: flex; align-items: center; gap: 4px; overflow: hidden; pointer-events: none; } /* beside the links a click edits */
  .lks :global(.nl) { pointer-events: auto; }
  td.url .cv { padding-right: 30px; }
  .go { position: absolute; right: 5px; top: 7px; display: grid; place-items: center; width: 24px; height: 24px; border-radius: 6px; color: var(--muted); opacity: 0; }
  td:hover .go, .go:focus-visible { opacity: 1; }
  .go:hover { background: var(--raised-hover); color: var(--text); }
  .ce { display: block; width: 100%; height: 38px; padding: 0 12px; border: 0; background: var(--bg); color: var(--text); outline: none; box-shadow: inset 0 0 0 1.5px var(--live); font-size: 13.5px; }
  td.checkbox { min-width: 72px; text-align: center; }
  .ck { display: grid; place-items: center; width: 100%; height: 38px; }
  .ck i { display: grid; place-content: center; width: 17px; height: 17px; border-radius: 5px; border: 1.5px solid var(--faint); transition: background-color 120ms ease-out, border-color 120ms ease-out; }
  .ck:hover i { border-color: var(--live); }
  .ck[aria-checked='true'] i { background: var(--live); border-color: var(--live); }
  .ck[aria-checked='true'] i::after { content: ''; width: 9px; height: 5px; border: solid var(--bg); border-width: 0 0 2px 2px; transform: translateY(-1px) rotate(-45deg); }
  .mt { color: var(--faint); padding: 0 12px; white-space: nowrap; font-size: 12px; }
  .none { padding: 26px 12px; color: var(--muted); text-align: center; height: auto; max-width: none; }
  .skr td { padding: 0 12px; }
  tfoot td { border-bottom: 0; max-width: none; }
  .addb, .addf { position: sticky; left: 0; max-width: 100cqw; display: flex; align-items: center; gap: 8px; width: 100%; height: 38px; padding: 0 12px; color: var(--muted); font-size: 13.5px; }
  .addb:hover { background: var(--raised); color: var(--text); }
  .addf input { flex: 1; min-width: 0; border: 0; background: none; outline: none; color: var(--text); }
  .addf input::placeholder { color: var(--faint); }
  .addf:focus-within { box-shadow: inset 0 0 0 1.5px var(--live); border-radius: 0 0 13px 13px; }

  .pop { position: fixed; z-index: 65; width: 232px; max-height: 240px; overflow-y: auto; display: grid; gap: 1px; padding: 5px; border-radius: 12px; background: var(--surface); border: 1px solid var(--line); box-shadow: 0 18px 50px -18px #000b, 0 2px 8px -4px #0006; outline: none; scrollbar-width: thin; animation: pop 110ms ease-out; }
  @keyframes pop { from { opacity: 0; transform: translateY(-3px); } }
  @media (prefers-reduced-motion: reduce) { .pop { animation: none; } }
  .po { display: flex; align-items: center; justify-content: space-between; gap: 8px; min-height: 32px; padding: 0 8px; border-radius: 8px; color: var(--text); font-size: 13px; }
  .po:hover, .po:focus-visible { background: var(--raised); outline: none; }
  .po :global(svg) { color: var(--live); }
  .po.clear { justify-content: flex-start; color: var(--muted); border-top: 1px solid var(--line); border-radius: 0 0 8px 8px; margin-top: 3px; }
  .po.clear :global(svg) { color: inherit; }
  .pa input { width: 100%; height: 30px; margin: 3px 0 1px; padding: 0 9px; border-radius: 8px; border: 1px solid var(--line); background: var(--bg); color: var(--text); outline: none; font-size: 13px; }
  .pa input:focus { border-color: color-mix(in srgb, var(--live) 70%, var(--line)); }
  .pn { padding: 6px 8px; }
</style>
