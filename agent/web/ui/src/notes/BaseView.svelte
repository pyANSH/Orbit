<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // An Obsidian base (docs/NOTES.md 9): a .base file's saved query over the vault's notes, shown as its views —
  // Table, Board, Calendar or Cards — with tabs to switch. The toolbar changes the open view: filter chips (simple
  // `prop op value` conditions; anything else in the filters shows as read-only text), sort, group, the date or
  // picture property, and which properties show in what order. Every such change is written to the .base file at
  // once (with its hash: if it changed elsewhere meanwhile, it is read again and the change made on that), so the
  // same file keeps working in Obsidian. Cell edits, drags and new rows change the notes themselves: they show at
  // once and go back if the save fails. A click on a row opens its note beside the base (wide window) or over it.
  // Embedded (a ```base block in a note, NoteView): the block's own query, read-only settings, rows open as pages.
  import { onDestroy, tick, untrack } from 'svelte';
  import Icon from '../components/Icon.svelte';
  import BaseBoard from './BaseBoard.svelte';
  import BaseCalendar from './BaseCalendar.svelte';
  import BaseCards from './BaseCards.svelte';
  import BasePop from './BasePop.svelte';
  import BaseTable from './BaseTable.svelte';
  import Menu, { type MenuItem } from './Menu.svelte';
  import NoteView from './NoteView.svelte';
  import { ApiError } from '../lib/api';
  import {
    OPS, VIEW_TYPES, bases, buildFilters, condText, filterChips, filterText, groupRows, propKey, propLabel, valueOf, viewKind, withValue,
    type Base, type BaseFile, type BaseQuery, type BaseResult, type BaseRow, type BaseViewDef, type Column, type Cond, type Op, type ViewType,
  } from '../lib/bases';
  import { baseName, cellText, parentOf, stem, vault, vaultLive } from '../lib/notes.svelte';
  import { toast, ui } from '../lib/ui.svelte';

  type AskFn = (o: { title: string; text?: string; value?: string; ok?: string; danger?: boolean; field?: boolean }) => Promise<string | null>;
  let { path = '', inline = '', from = '', embedded = false, onopen, ontag = () => {}, ongone = () => {}, ask }: {
    path?: string; inline?: string; from?: string; embedded?: boolean; onopen: (p: string, edit?: boolean) => void; ontag?: (t: string) => void; ongone?: (newPath?: string) => void; ask: AskFn;
  } = $props();

  const FILE_PROPS = ['file.name', 'file.path', 'file.folder', 'file.ext', 'file.mtime', 'file.ctime', 'file.size', 'file.tags', 'file.links'];
  const viewKey = untrack(() => `orbit.notes.baseview.${path || from}`);
  const savedView = () => { try { return Math.max(0, Number(localStorage.getItem(viewKey)) || 0); } catch { return 0; } };
  let file = $state<BaseFile | null>(null), res = $state<BaseResult | null>(null), err = $state(''), loaded = $state(false), text = $state('');
  let viewIdx = $state(untrack(savedView)), panel = $state<string | null>(null), pop = $state<'filter' | 'sort' | 'group' | 'props' | 'opt' | null>(null);
  let viewMenu = $state(false), addMenu = $state(false), moreMenu = $state(false), ww = $state(typeof window === 'undefined' ? 1280 : window.innerWidth);
  let draft = $state<{ i: number; prop: string; op: Op; value: string } | null>(null); // the filter being written (i = -1: a new one)
  let pending = 0, missed = false, seq = 0;
  let server: BaseFile | null = null; // the .base file as the agent last answered (changes are made on it)

  const canEdit = $derived(!!path && !!file && !embedded);
  const views = $derived(file?.base.views?.length ? file.base.views.map((v) => ({ name: String(v.name ?? ''), type: String(v.type ?? 'table') })) : res?.views || []);
  const def = $derived<BaseViewDef | undefined>(file?.base.views?.[viewIdx]);
  const vtype = $derived(viewKind(String(def?.type ?? res?.view.type ?? views[viewIdx]?.type ?? 'table')));
  const known = $derived(VIEW_TYPES.some((t) => t.id === vtype));
  const columns = $derived(res?.columns || []);
  const rows = $derived(res?.rows || []);
  const name = $derived(file?.name || (path ? stem(baseName(path)) : 'Base'));
  const label = (id: string) => propLabel(id, file?.base, columns);
  // every property worth offering in the pickers: the columns, the notes' own properties, formulas, file.*
  const allProps = $derived.by(() => {
    const s = new Set<string>(columns.map((c) => c.id));
    for (const k of Object.keys(file?.base.properties || {})) s.add(k);
    for (const r of rows) for (const k of Object.keys(r.props || {})) if (!['title', 'tags', 'tag', 'aliases'].includes(k)) s.add(k);
    for (const k of Object.keys(file?.base.formulas || {})) s.add(`formula.${k}`);
    for (const k of FILE_PROPS) s.add(k);
    return [...s];
  });
  const colOf = (id: string): Column => columns.find((c) => c.id === id) ?? { id, name: label(id), type: guessType(id), editable: !!propKey(id) };
  function guessType(id: string): string {
    for (const r of rows) {
      const v = valueOf(r, id);
      if (v === null || v === undefined || v === '') continue;
      return typeof v === 'number' ? 'number' : typeof v === 'boolean' ? 'checkbox' : Array.isArray(v) ? 'multi' : /^\d{4}-\d{2}-\d{2}/.test(String(v)) ? 'date' : 'text';
    }
    return 'text';
  }

  // the open view's settings (the file's, else what the agent answered)
  const groupId = $derived(def?.groupBy?.property || res?.groupBy || '');
  const groupDesc = $derived(String(def?.groupBy?.direction ?? '').toUpperCase() === 'DESC');
  const groupCol = $derived(groupId ? colOf(groupId) : null);
  const groups = $derived.by(() => {
    if (!groupCol) return null;
    const order = [...(res?.groups || []).map((g) => g.key), ...(vtype === 'board' ? groupCol.options || [] : [])];
    return groupRows(rows, (r) => valueOf(r, groupCol.id), order, vtype === 'board', groupDesc);
  });
  const dateId = $derived(String(def?.date ?? (res?.view as Record<string, unknown> | undefined)?.date ?? columns.find((c) => c.type === 'date')?.id ?? ''));
  const imageId = $derived(String(def?.image ?? (res?.view as Record<string, unknown> | undefined)?.image ?? columns.find((c) => /cover|image|picture|photo|thumb/i.test(c.id))?.id ?? ''));
  const shownCols = $derived(columns.filter((c) => c.id !== 'file.name' && c.id !== groupId && c.id !== imageId));
  const sort = $derived(def?.sort || []);
  const chips = $derived(filterChips(def?.filters));
  const order = $derived(def?.order?.length ? def.order : columns.map((c) => c.id));
  const split = $derived(!embedded && ui.wide && ww >= 1100);
  const panelRow = $derived(panel ? rows.find((r) => r.path === panel) : undefined);

  // ---- loading -------------------------------------------------------------------------------------------------
  function query(): Promise<BaseResult> {
    const o: BaseQuery = path ? { path, view: viewIdx, text: text.trim() || undefined } : { base: inline, from: from || undefined, view: viewIdx, text: text.trim() || undefined };
    return bases.query(o);
  }
  async function load(first = false) {
    const n = ++seq;
    try {
      const [f, r] = await Promise.all([path && !embedded ? bases.get(path) : Promise.resolve(null), query()]);
      if (n !== seq) return;
      if (pending) { missed = true; return; }
      if (f && !saving) { file = f; server = f; }
      res = r;
      if (typeof r.view?.index === 'number' && r.view.index !== viewIdx) viewIdx = r.view.index;
      err = '';
    } catch (e) {
      if (n !== seq) return;
      const s = (e as ApiError).status;
      if (s === 404 && path && !first && file) { ongone(); return; }
      err = s === 404 && !res ? (path ? `${path} isn’t in the vault, or this Orbithread doesn’t know bases yet — update it.` : 'This Orbithread doesn’t know bases yet — update it.') : (e as Error).message;
    } finally { if (n === seq) loaded = true; }
  }
  async function requery() {
    const n = ++seq;
    try { const r = await query(); if (n === seq && !pending) { res = r; err = ''; } else if (n === seq) missed = true; }
    catch (e) { if (n === seq) toast((e as Error).message, { error: true }); }
  }
  $effect(() => { void path; void inline; untrack(() => { load(true); }); });
  let seen = vaultLive.tick;
  $effect(() => { const t = vaultLive.tick; if (t !== seen) { seen = t; untrack(() => { if (pending || saving) missed = true; else load(); }); } });
  let tT = 0;
  function search() { clearTimeout(tT); tT = window.setTimeout(requery, 180); }
  onDestroy(() => clearTimeout(tT));
  const catchUp = () => { if (missed && !pending && !saving) { missed = false; load(); } };

  function pickView(i: number) {
    if (i === viewIdx) return;
    viewIdx = i; pop = null; draft = null;
    try { localStorage.setItem(viewKey, String(i)); } catch { /* private mode */ }
    requery();
  }
  function tabKey(e: KeyboardEvent, i: number) {
    const n = views.length, to = e.key === 'ArrowRight' ? (i + 1) % n : e.key === 'ArrowLeft' ? (i - 1 + n) % n : e.key === 'Home' ? 0 : e.key === 'End' ? n - 1 : -1;
    if (to < 0) return;
    e.preventDefault();
    pickView(to);
    tick().then(() => (e.currentTarget as HTMLElement | null)?.parentElement?.querySelector<HTMLElement>(`[data-tab="${to}"]`)?.focus());
  }

  // ---- the .base file: every change made on the newest copy, saved with its hash ---------------------------------
  let saving = $state(0), chain: Promise<void> = Promise.resolve();
  const clone = <T,>(x: T): T => JSON.parse(JSON.stringify(x));
  function viewIn(b: Base, name: string | undefined, i: number): BaseViewDef {
    if (!Array.isArray(b.views) || !b.views.length) b.views = [{ type: vtype || 'table', name: res?.view.name || 'Table' }];
    return b.views.find((v) => name !== undefined && v.name === name) ?? b.views[Math.min(i, b.views.length - 1)];
  }
  // change: fn edits a copy of the base (v = the open view in it); shown at once, then written
  function change(fn: (b: Base, v: BaseViewDef) => void, after?: () => void) {
    if (!canEdit || !file) return;
    const vname = def?.name, vi = viewIdx;
    const apply = (b: Base) => { const n = clone(b); fn(n, viewIn(n, vname, vi)); return n; };
    file = { ...file, base: apply(file.base) };
    after?.();
    saving++;
    chain = chain.then(async () => {
      const base0 = server ?? file!;
      try {
        let f: BaseFile;
        try { f = await bases.put(path, apply(base0.base), base0.hash); }
        catch (e) {
          if ((e as ApiError).status !== 409) throw e;
          const fresh = await bases.get(path); // changed elsewhere (Obsidian, another PC): make the change again on it
          server = fresh;
          f = await bases.put(path, apply(fresh.base), fresh.hash);
        }
        server = f;
        if (saving === 1) file = f;
      } catch (e) {
        if (server) file = server; // back to what the file holds
        toast(`Couldn’t save the base: ${(e as Error).message}`, { error: true });
      } finally {
        saving--;
        if (!saving) { if (missed) catchUp(); else requery(); }
      }
    });
  }

  // ---- rows: a cell, a drag, a new row ------------------------------------------------------------------------------
  const chains = new Map<string, Promise<void>>();
  const same = (a: unknown, b: unknown) => JSON.stringify(a ?? null) === JSON.stringify(b ?? null);
  const put = (p: string, patch: (r: BaseRow) => BaseRow) => { if (res) res = { ...res, rows: res.rows.map((r) => (r.path === p ? patch(r) : r)) }; };
  function setProp(r: BaseRow, c: Column, value: unknown) {
    const key = propKey(c.id);
    if (!key || c.editable === false) return;
    const before = r.props?.[key];
    if (same(before, value)) return;
    put(r.path, (x) => withValue(x, key, value));
    pending++;
    const run = async () => {
      const cur = res?.rows.find((x) => x.path === r.path);
      try {
        const n = await vault.props(r.path, { [key]: value ?? null }, cur?.hash ?? r.hash);
        put(r.path, (x) => ({ ...x, hash: n.hash, mtime: n.mtime }));
      } catch (e) {
        put(r.path, (x) => withValue(x, key, before)); // back to what it was
        const conflict = (e as ApiError).status === 409;
        toast(conflict ? `“${r.title}” changed somewhere else — reloaded` : `Couldn’t save ${c.name}: ${(e as Error).message}`, { error: true });
        if (conflict) missed = true;
      } finally { pending--; catchUp(); }
    };
    const ch = (chains.get(r.path) || Promise.resolve()).then(run);
    chains.set(r.path, ch);
  }
  async function addRow(title: string, props: Record<string, unknown> = {}): Promise<boolean> {
    if (!path || embedded) return false;
    try {
      const n = await bases.addRow({ path, view: def?.name ?? viewIdx, title, props });
      await requery();
      if (!rows.some((r) => r.path === n.path)) toast(`Added “${n.title}” — it doesn’t match this view’s filters`);
      return true;
    } catch (e) { toast((e as Error).message, { error: true }); return false; }
  }
  function open(r: BaseRow) {
    if (embedded) { onopen(r.path); return; }
    panel = panel === r.path ? null : r.path;
    if (panel) tick().then(() => document.querySelector<HTMLElement>('.bv-panel')?.focus({ preventScroll: true }));
  }
  function panelKey(e: KeyboardEvent) { if (e.key === 'Escape' && !e.defaultPrevented && !document.querySelector('.ask')) { e.preventDefault(); e.stopPropagation(); panel = null; } }

  // ---- toolbar ---------------------------------------------------------------------------------------------------
  function sortBy(id: string) {
    change((_, v) => {
      const s = v.sort?.[0];
      v.sort = [{ property: id, direction: s?.property === id && String(s.direction).toUpperCase() !== 'DESC' ? 'DESC' : 'ASC' }];
    });
  }
  // the value typed for a filter, as the property's type wants it
  function typedValue(prop: string, s: string): Cond['value'] {
    const t = s.trim(), ty = colOf(prop).type;
    if (ty === 'number' && t !== '' && Number.isFinite(Number(t))) return Number(t);
    if (ty === 'checkbox' && /^(true|false)$/i.test(t)) return t.toLowerCase() === 'true';
    if (t === 'null') return null;
    return t;
  }
  function editChip(i: number) {
    const c = chips.chips[i]?.cond;
    draft = c ? { i, prop: c.prop, op: c.op, value: c.value === null ? '' : String(c.value) } : { i: -1, prop: columns.find((x) => x.editable !== false && propKey(x.id))?.id || allProps[0] || 'file.name', op: '==', value: '' };
    pop = 'filter';
  }
  function saveDraft(e: Event) {
    e.preventDefault();
    const d = draft;
    if (!d || !d.prop) return;
    const s = condText({ prop: d.prop, op: d.op, value: typedValue(d.prop, d.value) });
    const items = chips.chips.map((c) => c.item);
    if (d.i >= 0) items[d.i] = s; else items.push(s);
    change((_, v) => { const f = buildFilters(items); if (f === undefined) delete v.filters; else v.filters = f; });
    draft = null; pop = null;
  }
  function dropChip(i: number) {
    const items = chips.chips.map((c) => c.item).filter((_, j) => j !== i);
    change((_, v) => { const f = buildFilters(items); if (f === undefined) delete v.filters; else v.filters = f; });
  }
  const chipText = (c: Cond) => `${label(c.prop)} ${OPS.find((o) => o.id === c.op)?.label || c.op} ${c.value === null ? 'empty' : cellText(c.value)}`;
  function setSort(i: number, patch: { property?: string; direction?: string } | null) {
    change((_, v) => {
      const s = [...(v.sort || [])];
      if (patch === null) s.splice(i, 1);
      else if (i >= s.length) s.push({ property: patch.property || allProps[0], direction: patch.direction || 'ASC' });
      else s[i] = { ...s[i], ...patch };
      if (s.length) v.sort = s; else delete v.sort;
    });
  }
  function setGroup(id: string, dir?: string) {
    change((_, v) => { if (v.groupBy?.property !== id) delete v.groupOrder; if (!id) delete v.groupBy; else v.groupBy = { ...(v.groupBy || {}), property: id, direction: dir || v.groupBy?.direction || 'ASC' }; });
  }
  function setOpt(k: 'date' | 'image', id: string) { change((_, v) => { if (id) v[k] = id; else delete v[k]; }); }
  function toggleProp(id: string) {
    const cur = [...order];
    const next = cur.includes(id) ? cur.filter((x) => x !== id) : [...cur, id];
    change((_, v) => { v.order = next; });
  }
  function moveProp(id: string, by: number) {
    const cur = [...order], i = cur.indexOf(id), j = i + by;
    if (i < 0 || j < 0 || j >= cur.length) return;
    [cur[i], cur[j]] = [cur[j], cur[i]];
    change((_, v) => { v.order = cur; });
    tick().then(() => document.querySelector<HTMLElement>(`[data-mv="${CSS.escape(id)}:${by}"]`)?.focus());
  }

  // ---- views and the base itself ----------------------------------------------------------------------------------
  const viewItems = $derived<MenuItem[]>(VIEW_TYPES.map((t) => ({ id: t.id, label: t.label, icon: t.icon })));
  async function addView(type: ViewType) {
    const t = VIEW_TYPES.find((x) => x.id === type)!;
    let nm = t.label, k = 2;
    while (views.some((v) => v.name === nm)) nm = `${t.label} ${k++}`;
    const v = await ask({ title: `New ${t.label.toLowerCase()} view`, value: nm, ok: 'Add' });
    if (!v) return;
    if (views.some((x) => x.name === v)) { toast(`There is a view called ${v} already`, { error: true }); return; }
    const nv: BaseViewDef = { type, name: v };
    if (def?.order?.length) nv.order = [...def.order];
    if (def?.filters !== undefined) nv.filters = clone(def.filters);
    if (type === 'board') { const g = columns.find((c) => c.type === 'select' && c.editable !== false) ?? columns.find((c) => c.editable !== false && propKey(c.id) && c.type !== 'date'); if (g) nv.groupBy = { property: g.id, direction: 'ASC' }; }
    if (type === 'calendar') { const d = columns.find((c) => c.type === 'date'); if (d) nv.date = d.id; }
    if (type === 'cards' && imageId) nv.image = imageId;
    const at = file?.base.views?.length || 1;
    change((b) => { b.views!.push(nv); }, () => { viewIdx = at; try { localStorage.setItem(viewKey, String(at)); } catch { /* private mode */ } });
  }
  const tabItems = $derived<MenuItem[]>([
    { id: 'rename', label: 'Rename view…', icon: 'edit' },
    { id: 'dup', label: 'Duplicate view', icon: 'copy' },
    ...VIEW_TYPES.filter((t) => t.id !== vtype).map((t, i) => ({ id: `as:${t.id}`, label: `Show as ${t.label.toLowerCase()}`, icon: t.icon, sep: i === 0 })),
    { id: 'delete', label: 'Delete view', icon: 'trash', danger: true, sep: true },
  ]);
  async function tabAct(id: string) {
    if (!def) return;
    const vname = def.name;
    if (id === 'rename') {
      const v = await ask({ title: 'Rename view', value: vname, ok: 'Rename' });
      if (!v || v === vname) return;
      if (views.some((x) => x.name === v)) { toast(`There is a view called ${v} already`, { error: true }); return; }
      change((_, cv) => { cv.name = v; });
    } else if (id === 'dup') {
      let nm = `${vname} copy`, k = 2;
      while (views.some((v) => v.name === nm)) nm = `${vname} copy ${k++}`;
      const at = viewIdx + 1;
      change((b, cv) => { b.views!.splice(b.views!.indexOf(cv) + 1, 0, { ...clone(cv), name: nm }); }, () => { viewIdx = at; });
    } else if (id.startsWith('as:')) {
      const t = id.slice(3) as ViewType;
      change((_, cv) => {
        cv.type = t;
        if (t === 'board' && !cv.groupBy) { const g = columns.find((c) => c.type === 'select' && c.editable !== false); if (g) cv.groupBy = { property: g.id, direction: 'ASC' }; }
        if (t === 'calendar' && !cv.date) { const d = columns.find((c) => c.type === 'date'); if (d) cv.date = d.id; }
      });
    } else if (id === 'delete') {
      if (views.length < 2) { toast('A base keeps at least one view'); return; }
      const v = await ask({ title: `Delete the view ${vname}?`, text: 'The notes stay as they are; only this way of showing them goes.', ok: 'Delete', danger: true, field: false });
      if (v === null) return;
      const at = Math.max(0, viewIdx - 1);
      change((b, cv) => { b.views = b.views!.filter((x) => x !== cv); }, () => { viewIdx = at; });
    }
  }
  const moreItems = $derived<MenuItem[]>([
    { id: 'rename', label: 'Rename or move…', icon: 'edit' },
    { id: 'delete', label: 'Delete base', icon: 'trash', danger: true, sep: true },
  ]);
  async function moreAct(id: string) {
    if (id === 'rename') {
      const v = await ask({ title: 'Rename base', text: 'A path moves it to another folder. The notes it shows stay where they are.', value: path, ok: 'Rename' });
      if (!v || v === path) return;
      const to = /\.base$/i.test(v) ? v : `${v}.base`;
      try { await vault.move(path, to); ongone(to); } catch (e) { toast((e as Error).message, { error: true }); }
    } else if (id === 'delete') {
      const v = await ask({ title: `Delete the base ${name}?`, text: 'Only the .base file goes (to the vault’s .trash); the notes it shows stay.', ok: 'Delete', danger: true, field: false });
      if (v === null) return;
      try { await vault.del(path); toast('Moved to the trash'); ongone(); } catch (e) { toast((e as Error).message, { error: true }); }
    }
  }
  const togglePop = (p: NonNullable<typeof pop>) => { pop = pop === p ? null : p; if (pop !== 'filter') draft = null; };
</script>

<svelte:window bind:innerWidth={ww} />

<div class="bv" class:nview={!embedded} class:embedded class:split={split && !!panel}>
  <div class="body">
    {#if !embedded}
      <div class="bar">
        <h1><Icon name="dashboard" size={20} /><span>{name}</span></h1>
        {#if saving}<span class="spin sv" title="Saving the base"></span>{/if}
        <div class="mw">
          <button type="button" class="ib sm press" class:on={moreMenu} onclick={() => (moreMenu = !moreMenu)} aria-label="More" aria-haspopup="menu" aria-expanded={moreMenu} title="More" disabled={!file}><Icon name="ellipsis" size={17} /></button>
          {#if moreMenu}<Menu label="Base" items={moreItems} onpick={moreAct} onclose={() => (moreMenu = false)} />{/if}
        </div>
      </div>
    {/if}
    {#if err}<p class="err" role="alert">{err}</p>{/if}

    <div class="tabs">
      <div class="tl" role="tablist" aria-label="Views">
        {#each views as v, i (i)}
          {@const t = VIEW_TYPES.find((x) => x.id === viewKind(v.type))}
          <button type="button" class="tab press" role="tab" data-tab={i} aria-selected={i === viewIdx} tabindex={i === viewIdx ? 0 : -1} onclick={() => pickView(i)} onkeydown={(e) => tabKey(e, i)}>
            <Icon name={t?.icon || 'list'} size={14} /><span>{v.name || t?.label || v.type}</span>
          </button>
        {/each}
      </div>
      {#if canEdit && def}
        <div class="mw">
          <button type="button" class="ib xs press" class:on={viewMenu} onclick={() => (viewMenu = !viewMenu)} aria-label={`View ${def.name} options`} aria-haspopup="menu" aria-expanded={viewMenu} title="View options"><Icon name="chevron_down" size={13} /></button>
          {#if viewMenu}<Menu label="View" items={tabItems} align="left" onpick={tabAct} onclose={() => (viewMenu = false)} />{/if}
        </div>
      {/if}
      {#if canEdit}
        <div class="mw">
          <button type="button" class="ib sm press" class:on={addMenu} onclick={() => (addMenu = !addMenu)} aria-label="Add a view" aria-haspopup="menu" aria-expanded={addMenu} title="Add a view"><Icon name="plus" size={15} /></button>
          {#if addMenu}<Menu label="Add a view" items={viewItems} onpick={(id) => addView(id as ViewType)} onclose={() => (addMenu = false)} />{/if}
        </div>
      {/if}
    </div>

    <div class="tools">
      <div class="q"><Icon name="search" size={14} /><input type="text" role="searchbox" bind:value={text} oninput={search} placeholder="Search rows" aria-label="Search rows" autocomplete="off" /></div>
      {#if canEdit}
        <div class="mw">
          <button type="button" class="tb press" class:on={pop === 'filter'} onclick={() => { if (pop === 'filter') { pop = null; draft = null; } else editChip(-1); }} disabled={!chips.editable} aria-haspopup="dialog" aria-expanded={pop === 'filter'} title={chips.editable ? 'Add a filter' : 'This view’s filters are written as one expression: change them in the .base file'}><Icon name="plus" size={13} /><span>Filter</span></button>
          {#if pop === 'filter' && draft}
            {@const dc = colOf(draft.prop)}
            <BasePop label={draft.i >= 0 ? 'Change filter' : 'Add a filter'} onclose={() => { pop = null; draft = null; }}>
              <form class="fx" onsubmit={saveDraft}>
                <label class="fl"><span class="label">Property</span>
                  <select class="input sm" bind:value={draft.prop}>{#each allProps as p (p)}<option value={p}>{label(p)}</option>{/each}</select></label>
                <label class="fl"><span class="label">Condition</span>
                  <select class="input sm" bind:value={draft.op}>{#each OPS as o (o.id)}<option value={o.id}>{o.label}</option>{/each}</select></label>
                <label class="fl"><span class="label">Value</span>
                  {#if dc.type === 'checkbox'}
                    <select class="input sm" bind:value={draft.value}><option value="true">checked</option><option value="false">not checked</option></select>
                  {:else}
                    <input class="input sm" type={dc.type === 'date' ? 'date' : dc.type === 'number' ? 'number' : 'text'} step={dc.type === 'number' ? 'any' : undefined} bind:value={draft.value} list={dc.options?.length ? 'bv-opts' : undefined} autocomplete="off" />
                    {#if dc.options?.length}<datalist id="bv-opts">{#each dc.options as o (o)}<option value={o}></option>{/each}</datalist>{/if}
                  {/if}</label>
                <p class="hint mono">{condText({ prop: draft.prop, op: draft.op, value: typedValue(draft.prop, draft.value) })}</p>
                <div class="acts"><button type="button" class="btn sm ghost press" onclick={() => { pop = null; draft = null; }}>Cancel</button><button type="submit" class="btn sm primary press">{draft.i >= 0 ? 'Save' : 'Add'}</button></div>
              </form>
            </BasePop>
          {/if}
        </div>
        <div class="mw">
          <button type="button" class="tb press" class:on={pop === 'sort' || sort.length > 0} onclick={() => togglePop('sort')} aria-haspopup="dialog" aria-expanded={pop === 'sort'}><Icon name="swap" size={13} /><span>Sort{sort.length ? ` · ${sort.length}` : ''}</span></button>
          {#if pop === 'sort'}
            <BasePop label="Sort" onclose={() => (pop = null)} wide>
              {#each sort as s, i (i)}
                {@const desc = String(s.direction).toUpperCase() === 'DESC'}
                <div class="sr">
                  <select class="input sm" value={s.property} onchange={(e) => setSort(i, { property: (e.currentTarget as HTMLSelectElement).value })} aria-label={`Sort ${i + 1}: property`}>
                    {#each allProps.includes(s.property) ? allProps : [s.property, ...allProps] as p (p)}<option value={p}>{label(p)}</option>{/each}</select>
                  <button type="button" class="btn sm press" onclick={() => setSort(i, { direction: desc ? 'ASC' : 'DESC' })} aria-label={`Direction: ${desc ? 'descending' : 'ascending'}`}><Icon name={desc ? 'chevron_down' : 'chevron_up'} size={13} />{desc ? 'Desc' : 'Asc'}</button>
                  <button type="button" class="ib sm press" onclick={() => setSort(i, null)} aria-label="Remove this sort" title="Remove"><Icon name="close" size={14} /></button>
                </div>
              {:else}<p class="hint">Rows come in the order the agent finds them.</p>{/each}
              <button type="button" class="btn sm ghost press add" onclick={() => setSort(sort.length, { property: columns.find((c) => !sort.some((s) => s.property === c.id))?.id || allProps[0] })}><Icon name="plus" size={13} />Add a sort</button>
            </BasePop>
          {/if}
        </div>
        {#if vtype === 'table' || vtype === 'board'}
          <div class="mw">
            <button type="button" class="tb press" class:on={pop === 'group' || !!groupId} onclick={() => togglePop('group')} aria-haspopup="dialog" aria-expanded={pop === 'group'}><Icon name="dashboard" size={13} /><span>{groupId ? `Group · ${label(groupId)}` : 'Group'}</span></button>
            {#if pop === 'group'}
              <BasePop label="Group by" onclose={() => (pop = null)}>
                <label class="fl"><span class="label">{vtype === 'board' ? 'Columns by' : 'Group by'}</span>
                  <select class="input sm" value={groupId} onchange={(e) => setGroup((e.currentTarget as HTMLSelectElement).value)}>
                    <option value="">{vtype === 'board' ? 'Pick a property…' : 'No groups'}</option>
                    {#each allProps as p (p)}<option value={p}>{label(p)}</option>{/each}</select></label>
                {#if groupId}
                  <div class="seg" role="radiogroup" aria-label="Group order">
                    <button type="button" role="radio" aria-checked={!groupDesc} onclick={() => setGroup(groupId, 'ASC')}>Ascending</button>
                    <button type="button" role="radio" aria-checked={groupDesc} onclick={() => setGroup(groupId, 'DESC')}>Descending</button>
                  </div>
                {/if}
                {#if vtype === 'board'}<p class="hint">Dragging a card to another column sets this property on its note.</p>{/if}
              </BasePop>
            {/if}
          </div>
        {:else if vtype === 'calendar' || vtype === 'cards'}
          {@const k = vtype === 'calendar' ? 'date' : 'image'}
          {@const curId = k === 'date' ? String(def?.date ?? '') : String(def?.image ?? '')}
          <div class="mw">
            <button type="button" class="tb press" class:on={pop === 'opt' || !!curId} onclick={() => togglePop('opt')} aria-haspopup="dialog" aria-expanded={pop === 'opt'}><Icon name={k === 'date' ? 'calendar' : 'image'} size={13} /><span>{k === 'date' ? 'Date' : 'Picture'}{curId ? ` · ${label(curId)}` : ''}</span></button>
            {#if pop === 'opt'}
              <BasePop label={k === 'date' ? 'Date property' : 'Picture property'} onclose={() => (pop = null)}>
                <label class="fl"><span class="label">{k === 'date' ? 'Rows go on the day in' : 'Each card’s picture from'}</span>
                  <select class="input sm" value={curId} onchange={(e) => setOpt(k, (e.currentTarget as HTMLSelectElement).value)}>
                    <option value="">{k === 'date' ? 'The first date column' : 'No picture'}</option>
                    {#each allProps as p (p)}<option value={p}>{label(p)}</option>{/each}</select></label>
                <p class="hint">{k === 'date' ? 'Dragging a row to another day changes this property.' : 'A picture in the vault: [[cover.png]], or a path. Web pictures aren’t loaded.'}</p>
              </BasePop>
            {/if}
          </div>
        {/if}
        <div class="mw">
          <button type="button" class="tb press" class:on={pop === 'props'} onclick={() => togglePop('props')} aria-haspopup="dialog" aria-expanded={pop === 'props'}><Icon name="show" size={13} /><span>Properties</span></button>
          {#if pop === 'props'}
            <BasePop label="Properties" align="right" onclose={() => (pop = null)}>
              <ul class="pl">
                {#each [...order, ...allProps.filter((p) => !order.includes(p))] as p (p)}
                  {@const on = order.includes(p)}
                  {@const i = order.indexOf(p)}
                  <li class:off={!on}>
                    <button type="button" class="pc" role="checkbox" aria-checked={on} onclick={() => toggleProp(p)}><i></i><span>{label(p)}</span>{#if p !== label(p)}<small class="mono">{p}</small>{/if}</button>
                    {#if on}
                      <button type="button" class="ib xs press" data-mv={`${p}:-1`} onclick={() => moveProp(p, -1)} disabled={i === 0} aria-label={`Move ${label(p)} up`} title="Move up"><Icon name="chevron_up" size={13} /></button>
                      <button type="button" class="ib xs press" data-mv={`${p}:1`} onclick={() => moveProp(p, 1)} disabled={i === order.length - 1} aria-label={`Move ${label(p)} down`} title="Move down"><Icon name="chevron_down" size={13} /></button>
                    {/if}
                  </li>
                {/each}
              </ul>
            </BasePop>
          {/if}
        </div>
      {/if}
      <span class="count" aria-live="polite">{res ? `${res.total ?? rows.length} row${(res.total ?? rows.length) === 1 ? '' : 's'}${res.total > rows.length ? ` · ${rows.length} shown` : ''}` : ''}</span>
    </div>

    {#if file?.base.filters !== undefined || chips.chips.length}
      <div class="chips" aria-label="Filters">
        {#if file?.base.filters !== undefined}
          <span class="chip ro all" title={`Every view of this base: ${filterText(file.base.filters)}`}><Icon name="lock" size={12} /><span class="mono">{filterText(file.base.filters)}</span></span>
        {/if}
        {#each chips.chips as c, i (i)}
          {#if c.cond && canEdit}
            <span class="chip"><button type="button" class="cb" onclick={() => editChip(i)} title={c.text}>{chipText(c.cond)}</button><button type="button" class="cx" onclick={() => dropChip(i)} aria-label={`Remove the filter ${chipText(c.cond)}`}><Icon name="close" size={12} /></button></span>
          {:else}
            <span class="chip ro" title={canEdit ? 'Change this one in the .base file (Obsidian, or a text editor)' : c.text}><span class="mono">{c.text}</span>{#if canEdit && chips.editable}<button type="button" class="cx" onclick={() => dropChip(i)} aria-label={`Remove the filter ${c.text}`}><Icon name="close" size={12} /></button>{/if}</span>
          {/if}
        {/each}
      </div>
    {/if}
    {#if res?.errors?.length}
      <details class="errs"><summary><Icon name="alert" size={13} />{res.errors.length} expression{res.errors.length === 1 ? '' : 's'} couldn’t be worked out</summary>
        <ul>{#each res.errors as x, i (i)}<li><span class="mono">{x.expr}</span> — {x.error}</li>{/each}</ul></details>
    {/if}

    <div class="vw">
      {#if !known}<p class="hint unk">Orbithread can’t show {vtype} views yet — here it is as a table.</p>{/if}
      {#if vtype === 'board'}
        {#if groupCol && groups}
          <BaseBoard {groups} {groupCol} shown={shownCols} cur={panel || ''} {loaded} onset={setProp} onopen={open} onadd={canEdit ? addRow : undefined} />
        {:else}
          <div class="nempty"><Icon name="dashboard" size={30} stroke={1.5} /><strong>Pick what the columns are</strong><p>A board has one column per value of a property — a status, a stage, a priority.</p>
            {#if canEdit}<div class="acts"><button type="button" class="btn sm primary press" onclick={() => togglePop('group')}>Group by…</button></div>{/if}</div>
        {/if}
      {:else if vtype === 'calendar'}
        <BaseCalendar {rows} dateCol={dateId ? colOf(dateId) : null} cur={panel || ''} {loaded} {ask} onset={setProp} onopen={open} onadd={canEdit ? addRow : undefined} />
      {:else if vtype === 'cards'}
        <BaseCards {rows} shown={shownCols} {imageId} cur={panel || ''} {loaded} empty={text.trim() ? 'No rows match that search.' : 'No notes match this base yet.'} onopen={open} />
      {:else}
        <BaseTable {columns} {rows} groups={groupCol ? groups : null} groupLabel={groupCol ? label(groupCol.id) : ''} {sort} {loaded} cur={panel || ''}
          empty={text.trim() ? 'No rows match that search.' : 'No notes match this base yet.'} onsort={canEdit ? sortBy : undefined} onset={setProp} onopen={open} onadd={canEdit ? (t) => addRow(t) : undefined} />
      {/if}
    </div>
    {#if !embedded && path}<p class="hint">A base: <span class="mono">{path}</span>, read by Obsidian too. Its rows are notes; edits here change those notes.</p>{/if}
  </div>

  {#if panel && !embedded}
    <!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
    <aside class="bv-panel" class:sheet={!split} role={split ? 'complementary' : 'dialog'} aria-label={panelRow?.title || 'Row'} aria-modal={split ? undefined : 'true'} tabindex="-1" onkeydown={panelKey}>
      <div class="ph">
        <button type="button" class="ib sm press" onclick={() => (panel = null)} aria-label="Close" title="Close · Esc"><Icon name={split ? 'close' : 'chevron_left'} size={17} /></button>
        <span class="pt">{panelRow?.title || stem(baseName(panel))}</span>
        <button type="button" class="btn sm ghost press" onclick={() => { const p = panel!; panel = null; onopen(p); }}><Icon name="expand" size={14} />Open as page</button>
      </div>
      {#key panel}
        <NoteView path={panel} onopen={(p, ed) => { panel = null; onopen(p, ed); }} {ontag} ongone={(np) => { panel = np || null; load(); }} {ask} />
      {/key}
    </aside>
  {/if}
</div>

<style>
  .bv { display: grid; gap: 16px; min-width: 0; }
  .bv.split { grid-template-columns: minmax(0, 1fr) minmax(380px, 42%); align-items: start; }
  .body { display: grid; gap: 12px; min-width: 0; align-content: start; }
  .bv.embedded { margin: 14px 0; padding: 12px; border-radius: 16px; border: 1px solid var(--line); background: color-mix(in srgb, var(--surface) 40%, var(--bg)); font-size: 13.5px; line-height: 1.4; }
  .bar { display: flex; align-items: center; gap: 6px; }
  .mw { position: relative; }
  h1 { flex: 1; display: flex; align-items: center; gap: 10px; font-size: 22px; font-weight: 660; letter-spacing: -.015em; min-width: 0; }
  h1 :global(svg) { color: var(--live); }
  h1 span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .sv { width: 12px; height: 12px; border-width: 1.5px; }

  .tabs { display: flex; align-items: center; gap: 4px; border-bottom: 1px solid var(--line); min-width: 0; }
  .tl { display: flex; align-items: center; gap: 2px; min-width: 0; overflow-x: auto; scrollbar-width: none; }
  .tab { position: relative; display: inline-flex; align-items: center; gap: 6px; height: 34px; padding: 0 10px; border-radius: 8px 8px 0 0; color: var(--muted); font-size: 13px; font-weight: 500; white-space: nowrap; }
  .tab:hover { color: var(--text); background: var(--raised); }
  .tab[aria-selected='true'] { color: var(--text); }
  .tab[aria-selected='true']::after { content: ''; position: absolute; left: 8px; right: 8px; bottom: -1px; height: 2px; border-radius: 2px; background: var(--live); }
  .tab[aria-selected='true'] :global(svg) { color: var(--live); }
  .tab:focus-visible { outline-offset: -2px; }
  .ib.xs { width: 22px; height: 22px; border-radius: 6px; }
  .tabs > .mw { margin-left: 2px; }

  .tools { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; }
  .q { flex: 1 1 180px; max-width: 280px; display: flex; align-items: center; gap: 8px; height: 32px; padding: 0 10px; border-radius: 10px; border: 1px solid var(--line); background: var(--surface); color: var(--muted); }
  .q:focus-within { border-color: color-mix(in srgb, var(--live) 70%, var(--line)); box-shadow: 0 0 0 3px color-mix(in srgb, var(--live) 18%, transparent); }
  .q input { flex: 1; min-width: 0; border: 0; background: none; outline: none; color: var(--text); font-size: 13px; }
  .q input::placeholder { color: var(--faint); }
  .tb { display: inline-flex; align-items: center; gap: 6px; height: 32px; padding: 0 10px; border-radius: 10px; color: var(--muted); font-size: 12.5px; white-space: nowrap; max-width: 220px; }
  .tb span { overflow: hidden; text-overflow: ellipsis; }
  .tb:hover:not(:disabled) { background: var(--raised); color: var(--text); }
  .tb.on { color: var(--text); background: var(--raised); }
  .tb.on :global(svg) { color: var(--live); }
  .tb:disabled { opacity: .45; }
  .count { flex: 1; text-align: right; color: var(--faint); font-size: 12px; white-space: nowrap; }

  .fx { display: grid; gap: 8px; }
  .fl { display: grid; gap: 4px; }
  .input.sm { height: 32px; padding: 0 9px; font-size: 13px; border-radius: 9px; }
  .acts { display: flex; justify-content: flex-end; gap: 6px; }
  .fx .hint { overflow-wrap: anywhere; font-size: 11.5px; }
  .sr { display: grid; grid-template-columns: minmax(0, 1fr) auto auto; gap: 6px; align-items: center; }
  .sr .btn { min-width: 70px; }
  .add { justify-self: start; }
  .pl { list-style: none; padding: 0; margin: 0; display: grid; gap: 1px; }
  .pl li { display: flex; align-items: center; gap: 2px; }
  .pc { flex: 1; min-width: 0; display: flex; align-items: center; gap: 8px; min-height: 30px; padding: 0 6px; border-radius: 8px; color: var(--text); text-align: left; }
  .pc:hover { background: var(--raised); }
  .pc span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .pc small { margin-left: auto; color: var(--faint); font-size: 11px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .pc i { flex: none; display: grid; place-content: center; width: 15px; height: 15px; border-radius: 4px; border: 1.5px solid var(--faint); }
  .pc[aria-checked='true'] i { background: var(--live); border-color: var(--live); }
  .pc[aria-checked='true'] i::after { content: ''; width: 8px; height: 4px; border: solid var(--bg); border-width: 0 0 2px 2px; transform: translateY(-1px) rotate(-45deg); }
  .pl li.off .pc span { color: var(--muted); }

  .chips { display: flex; flex-wrap: wrap; gap: 6px; margin-top: -4px; }
  .chip { display: inline-flex; align-items: center; max-width: 100%; height: 26px; border-radius: 999px; background: color-mix(in srgb, var(--live) 12%, var(--surface)); border: 1px solid color-mix(in srgb, var(--live) 30%, var(--line)); font-size: 12px; color: var(--text); overflow: hidden; }
  .chip.ro { gap: 6px; padding: 0 4px 0 10px; background: var(--surface); border-color: var(--line); color: var(--muted); }
  .chip.ro.all { padding-right: 10px; }
  .chip .mono { font-size: 11.5px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .cb { height: 100%; padding: 0 4px 0 10px; color: inherit; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .cb:focus-visible, .cx:focus-visible { outline-offset: -2px; }
  .cx { display: grid; place-items: center; width: 24px; height: 24px; border-radius: 999px; color: var(--muted); flex: none; }
  .cx:hover { color: var(--text); background: var(--raised-hover); }
  .errs { font-size: 12.5px; color: var(--warn); }
  .errs summary { display: inline-flex; align-items: center; gap: 6px; cursor: pointer; }
  .errs ul { margin: 6px 0 0; padding-left: 20px; color: var(--muted); display: grid; gap: 3px; }
  .vw { min-width: 0; }
  .unk { margin-bottom: 8px; }

  /* the row's note: beside the base (wide window), else a sheet over it */
  .bv-panel { position: sticky; top: 8px; max-height: calc(100vh - 88px); overflow-y: auto; padding: 16px var(--pad) 32px; border-radius: 16px; border: 1px solid var(--line); background: var(--bg); outline: none; scrollbar-width: thin; animation: pin 180ms ease-out; }
  .bv-panel.sheet { position: fixed; inset: 0; z-index: 45; max-height: none; border: 0; border-radius: 0; padding-top: 0; animation: sheet 200ms ease-out; }
  @keyframes pin { from { opacity: 0; transform: translateX(8px); } }
  @keyframes sheet { from { opacity: 0; transform: translateY(12px); } }
  @media (prefers-reduced-motion: reduce) { .bv-panel, .bv-panel.sheet { animation: none; } }
  .ph { display: flex; align-items: center; gap: 6px; margin: 0 0 16px; }
  .sheet .ph { position: sticky; top: 0; z-index: 6; margin: 0 calc(var(--pad) * -1) 16px; padding: 8px var(--pad); background: var(--bg); border-bottom: 1px solid var(--line); }
  .pt { flex: 1; min-width: 0; font-weight: 600; font-size: 14px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  /* NoteView's own bar sits under the panel's */
  .bv-panel :global(.note > .bar) { top: 0; }
  .sheet :global(.note > .bar) { top: 49px; }
</style>
