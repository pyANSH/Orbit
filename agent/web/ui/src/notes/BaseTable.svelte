<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // A base's table view (docs/NOTES.md 9): one row per note the base finds, one column per property of the view's
  // order. Cells edit as a database's do (DbView): text, numbers and dates in place, select options from a list,
  // checkboxes toggle; computed columns (file.*, formula.*) are read-only. A header click sorts the view (saved
  // in the .base file). With a group-by property the rows come in groups, each under its header.
  import { tick } from 'svelte';
  import Icon from '../components/Icon.svelte';
  import LinkText from './LinkText.svelte';
  import { linksIn } from '../lib/crm';
  import { safeHref } from '../lib/markdown';
  import { FIELD_ICON, cellText, chipHue, fmtDate, parseCell, type FieldType } from '../lib/notes.svelte';
  import { valueOf, type BaseRow, type Column, type Group, type SortRule } from '../lib/bases';

  let { columns, rows, groups = null, groupLabel = '', sort = [], loaded = true, cur = '', empty = 'Nothing here yet.', onsort, onset, onopen, onadd }: {
    columns: Column[]; rows: BaseRow[]; groups?: Group<BaseRow>[] | null; groupLabel?: string; sort?: SortRule[]; loaded?: boolean; cur?: string; empty?: string;
    onsort?: (id: string) => void; onset: (r: BaseRow, c: Column, v: unknown) => void; onopen: (r: BaseRow) => void; onadd?: (title: string) => Promise<boolean>;
  } = $props();

  let cell = $state<{ path: string; col: string; value: string } | null>(null);
  let pop = $state<{ path: string; col: string; x: number; y: number; add: string } | null>(null);
  let adding = $state(false), newTitle = $state(''), addBusy = $state(false), wrap = $state<HTMLElement>(), popEl = $state<HTMLElement>();
  // the name column opens the row; when the view doesn't show file.name, a Name column comes first anyway
  const hasName = $derived(columns.some((c) => c.id === 'file.name'));
  const cols = $derived(columns.filter((c) => c.id !== 'file.name'));
  const span = $derived(cols.length + 1);
  const sections = $derived(groups ?? [{ key: '\u0000', rows }]);
  const popRow = $derived(pop ? rows.find((r) => r.path === pop!.path) : undefined);
  const popCol = $derived(pop ? cols.find((c) => c.id === pop!.col) : undefined);
  const dir = (id: string) => { const s = sort[0]; return s && s.property === id ? (String(s.direction).toUpperCase() === 'DESC' ? 'descending' : 'ascending') : 'none'; };
  const nameCol = $derived(columns.find((c) => c.id === 'file.name'));

  const asList = (v: unknown): string[] => (Array.isArray(v) ? v.map(cellText) : v === null || v === undefined || v === '' ? [] : [cellText(v)]);
  const id = (r: BaseRow, c: Column) => `${r.path}\n${c.id}`;
  const live = (r: BaseRow, c: Column) => cell?.path === r.path && cell.col === c.id;
  const can = (c: Column) => c.editable !== false && !/^(file|formula|this)\./.test(c.id);
  const dateType = (v: unknown) => (/T\d/.test(cellText(v)) ? 'datetime-local' : 'date');
  const refocus = (r: BaseRow, c: Column) => tick().then(() => [...(wrap?.querySelectorAll<HTMLElement>('[data-c]') || [])].find((el) => el.dataset.c === id(r, c))?.focus());
  const focus = (el: HTMLInputElement) => { el.focus(); if (el.type === 'date' || el.type === 'datetime-local') { try { el.showPicker(); } catch { /* needs a user gesture */ } } else el.select(); };

  function startEdit(r: BaseRow, c: Column) { pop = null; cell = { path: r.path, col: c.id, value: cellText(valueOf(r, c.id)) }; }
  function commit(r: BaseRow, c: Column, v: string) { if (!live(r, c)) return; const was = cell?.value; cell = null; if (v !== was) onset(r, c, parseCell((c.type as FieldType) || 'text', v)); }
  function cellKey(e: KeyboardEvent, r: BaseRow, c: Column) {
    if (e.key === 'Enter') { e.preventDefault(); commit(r, c, (e.currentTarget as HTMLInputElement).value); refocus(r, c); }
    else if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); cell = null; refocus(r, c); }
  }

  // the options list (select, multi): under its cell, kept inside the window
  function openPop(e: MouseEvent, r: BaseRow, c: Column) {
    if (pop?.path === r.path && pop.col === c.id) { pop = null; return; }
    cell = null;
    const b = (e.currentTarget as HTMLElement).getBoundingClientRect(), w = 232;
    pop = { path: r.path, col: c.id, x: Math.max(8, Math.min(b.left, window.innerWidth - w - 8)), y: b.bottom + 4 > window.innerHeight - 220 ? Math.max(8, b.top - 4 - 240) : b.bottom + 4, add: '' };
    tick().then(() => popEl?.querySelector<HTMLElement>('button, input')?.focus());
  }
  function closePop(back = false) { const r = popRow, c = popCol; pop = null; if (back && r && c) refocus(r, c); }
  const optionsOf = (c: Column) => { const s = new Map<string, string>(); for (const o of c.options || []) s.set(o.toLowerCase(), o); for (const r of rows) for (const v of asList(valueOf(r, c.id))) if (!s.has(v.toLowerCase())) s.set(v.toLowerCase(), v); return [...s.values()]; };
  function choose(o: string | null) {
    if (!popRow || !popCol) return;
    if (popCol.type === 'multi') {
      const curv = asList(valueOf(popRow, popCol.id)), lo = o?.toLowerCase();
      if (o === null) onset(popRow, popCol, null);
      else { const rest = curv.filter((x) => x.toLowerCase() !== lo); onset(popRow, popCol, rest.length < curv.length ? (rest.length ? rest : null) : [...curv, o]); }
    } else { const r = popRow, c = popCol; onset(r, c, o); pop = null; refocus(r, c); }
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
    if (!onadd || !t || addBusy) return;
    addBusy = true;
    try { if (await onadd(t)) newTitle = ''; } finally { addBusy = false; }
  }
  const addFocus = (el: HTMLInputElement) => { el.focus(); el.scrollIntoView({ block: 'nearest' }); };
</script>

<svelte:window onpointerdowncapture={outside} onresize={() => closePop()} />

{#snippet head(cid: string, label: string, icon: string)}
  <th class:ti={cid === 'file.name'} aria-sort={dir(cid)}>
    {#if onsort}<button type="button" onclick={() => onsort(cid)} title={cid}><Icon name={icon} size={13} /><span>{label}</span>{#if dir(cid) !== 'none'}<Icon name={dir(cid) === 'descending' ? 'chevron_down' : 'chevron_up'} size={12} />{/if}</button>
    {:else}<span class="hl"><Icon name={icon} size={13} /><span>{label}</span></span>{/if}
  </th>
{/snippet}

<div class="tw" bind:this={wrap} onscroll={() => pop && closePop()}>
  <table>
    <thead><tr>
      {@render head('file.name', nameCol?.name || 'Name', 'type')}
      {#each cols as c (c.id)}{@render head(c.id, c.name, /^formula\./.test(c.id) ? 'sparkles' : FIELD_ICON[c.type as FieldType] || 'type')}{/each}
    </tr></thead>
    {#if !loaded}
      <tbody>{#each [0, 1, 2, 3] as i (i)}<tr class="skr"><td class="ti"><span class="nsk w8"></span></td>{#each cols.slice(0, 4) as c (c.id)}<td><span class="nsk w6"></span></td>{/each}</tr>{/each}</tbody>
    {/if}
    {#each sections as g (g.key)}
      <tbody>
        {#if groups}
          <tr class="gh"><th colspan={span} scope="rowgroup"><span class="gk">{#if g.key}{@const h = chipHue(g.key)}<span class="nchip" class:n={h < 0} style:--h={h}>{g.key}</span>{:else}<span class="nov">No {groupLabel || 'value'}</span>{/if}<small>{g.rows.length}</small></span></th></tr>
        {/if}
        {#each g.rows as r (r.path)}
          <tr class:cur={cur === r.path}>
            <td class="ti"><button type="button" class="open" onclick={() => onopen(r)} title="Open this row’s note"><span>{r.title}</span><Icon name="arrow_right" size={13} /></button></td>
            {#each cols as c (c.id)}
              {@const v = valueOf(r, c.id)}
              <td class={c.type}>
                {#if !can(c)}
                  <span class="ro" title={`${c.name} is computed`}>{#if c.type === 'checkbox' || typeof v === 'boolean'}{#if v === true}<Icon name="check" size={14} />{/if}{:else if c.type === 'date'}{fmtDate(v)}{:else}{cellText(v)}{/if}</span>
                {:else if c.type === 'checkbox'}
                  <button type="button" class="ck" role="checkbox" aria-checked={v === true} aria-label={`${c.name}, ${r.title}`} data-c={id(r, c)} onclick={() => onset(r, c, v !== true)}><i></i></button>
                {:else if c.type === 'select' || c.type === 'multi'}
                  <button type="button" class="cv" class:act={pop?.path === r.path && pop.col === c.id} data-pop data-c={id(r, c)} aria-haspopup="listbox" aria-expanded={pop?.path === r.path && pop.col === c.id}
                    aria-label={`${c.name}, ${r.title}: ${cellText(v) || 'empty'}`} onclick={(e) => openPop(e, r, c)}>
                    {#each asList(v) as x (x)}{@const h = chipHue(x, c.options)}<span class="nchip" class:n={h < 0} style:--h={h}>{x}</span>{/each}
                  </button>
                {:else if live(r, c)}
                  <input class="ce" use:focus type={c.type === 'date' ? dateType(v) : c.type === 'number' ? 'number' : c.type === 'url' ? 'url' : 'text'} step={c.type === 'number' ? 'any' : undefined} value={cell?.value}
                    aria-label={`${c.name}, ${r.title}`} onkeydown={(e) => cellKey(e, r, c)} onblur={(e) => commit(r, c, (e.currentTarget as HTMLInputElement).value)} />
                {:else}
                  <button type="button" class="cv" data-c={id(r, c)} onclick={() => startEdit(r, c)} aria-label={`${c.name}, ${r.title}: ${cellText(v) || 'empty'}`}>
                    {#if linksIn(v).length}<!-- the links lie over the cell -->{:else if c.type === 'date'}<span class="tx">{fmtDate(v)}</span>
                    {:else if c.type === 'url' && v}<span class="tx url">{cellText(v).replace(/^https?:\/\/(www\.)?/i, '')}</span>
                    {:else}<span class="tx">{cellText(v)}</span>{/if}
                  </button>
                  {#if linksIn(v).length}<span class="lks"><LinkText value={v} from={r.path} /></span>{/if}
                  {#if c.type === 'url' && safeHref(cellText(v))}<a class="go" href={safeHref(cellText(v))} target="_blank" rel="noopener noreferrer" aria-label={`Open ${cellText(v)}`} title="Open link"><Icon name="external" size={13} /></a>{/if}
                {/if}
              </td>
            {/each}
          </tr>
        {/each}
      </tbody>
    {/each}
    {#if loaded && !rows.length}
      <tbody><tr><td class="none" colspan={span}>{empty}</td></tr></tbody>
    {/if}
    {#if onadd}
      <tfoot><tr><td colspan={span}>
        {#if adding}
          <form class="addf" onsubmit={addRow}>
            <Icon name="plus" size={14} />
            <input use:addFocus bind:value={newTitle} placeholder="Title of the new row" aria-label="Title of the new row" disabled={addBusy} autocomplete="off"
              onkeydown={(e) => { if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); adding = false; newTitle = ''; } }} onblur={() => { if (!newTitle.trim()) adding = false; }} />
            {#if addBusy}<span class="spin"></span>{/if}
          </form>
        {:else}
          <button type="button" class="addb" onclick={() => (adding = true)}><Icon name="plus" size={14} />New row</button>
        {/if}
      </td></tr></tfoot>
    {/if}
  </table>
</div>

{#if pop && popRow && popCol}
  {@const curv = asList(valueOf(popRow, popCol.id))}
  <div class="pop" role="listbox" aria-label={popCol.name} aria-multiselectable={popCol.type === 'multi'} tabindex="-1" bind:this={popEl} style:left={`${pop.x}px`} style:top={`${pop.y}px`} onkeydown={popKey}>
    {#each optionsOf(popCol) as o (o)}
      {@const on = curv.some((x) => x.toLowerCase() === o.toLowerCase())}
      {@const h = chipHue(o, popCol.options)}
      <button type="button" class="po" role="option" aria-selected={on} onclick={() => choose(popCol.type === 'select' && on ? null : o)}><span class="nchip" class:n={h < 0} style:--h={h}>{o}</span>{#if on}<Icon name="check" size={14} />{/if}</button>
    {:else}<p class="hint pn">No options yet — type one below.</p>{/each}
    <form class="pa" onsubmit={addOption}><input bind:value={pop.add} placeholder={popCol.type === 'multi' ? 'Add another…' : 'Something else…'} aria-label="A new option" autocomplete="off" /></form>
    {#if curv.length}<button type="button" class="po clear" onclick={() => { choose(null); if (popCol.type === 'multi') closePop(true); }}><Icon name="close" size={13} />Clear</button>{/if}
  </div>
{/if}

<style>
  /* the table scrolls inside its box, so the header row and the name column stay in view (as DbView) */
  .tw { container-type: inline-size; overflow: auto; max-height: calc(100vh - 290px); min-height: 120px; border-radius: 14px; border: 1px solid var(--line); background: var(--surface); scrollbar-width: thin; overscroll-behavior-x: contain; }
  table { border-collapse: separate; border-spacing: 0; width: 100%; font-size: 13.5px; }
  thead th { position: sticky; top: 0; z-index: 2; text-align: left; font-weight: 500; color: var(--muted); background: var(--surface); border-bottom: 1px solid var(--line); white-space: nowrap; padding: 0; }
  th + th, td + td { border-left: 1px solid color-mix(in srgb, var(--line) 60%, transparent); }
  th button, .hl { display: flex; align-items: center; gap: 6px; width: 100%; height: 36px; padding: 0 12px; color: inherit; font-size: 12.5px; }
  th button:hover { color: var(--text); background: var(--raised); }
  th button:focus-visible, .cv:focus-visible, .open:focus-visible, .ck:focus-visible, .addb:focus-visible { outline-offset: -2px; }
  th[aria-sort='ascending'], th[aria-sort='descending'] { color: var(--text); }
  td { position: relative; border-bottom: 1px solid color-mix(in srgb, var(--line) 60%, transparent); padding: 0; height: 38px; vertical-align: middle; min-width: 104px; max-width: 320px; }
  .ti { position: sticky; left: 0; z-index: 1; min-width: 180px; background: var(--surface); }
  thead th.ti { z-index: 3; }
  @media (max-width: 560px) { .ti { min-width: 132px; max-width: 46vw; } .tw { max-height: calc(100vh - 260px); } }
  tbody tr:hover td, tr.cur td { background: color-mix(in srgb, var(--raised) 55%, var(--surface)); }
  tr.cur .open { box-shadow: inset 3px 0 0 var(--live); }
  .gh th { position: sticky; left: 0; padding: 14px 12px 6px; background: var(--surface); border-bottom: 1px solid var(--line); text-align: left; font-weight: 500; }
  .gk { position: sticky; left: 12px; display: inline-flex; align-items: center; gap: 8px; }
  .gk small { color: var(--faint); font-size: 11.5px; }
  .nov { color: var(--muted); font-size: 12.5px; }
  .open { display: flex; align-items: center; gap: 6px; width: 100%; height: 38px; padding: 0 12px; font-weight: 550; color: var(--text); text-align: left; }
  .open span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; min-width: 0; }
  .open :global(svg) { color: var(--faint); opacity: 0; transition: opacity 120ms ease-out; }
  .open:hover span { text-decoration: underline; text-decoration-color: var(--faint); text-underline-offset: 3px; }
  .open:hover :global(svg), .open:focus-visible :global(svg) { opacity: 1; }
  .ro { display: flex; align-items: center; height: 38px; padding: 0 12px; color: var(--muted); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .ro :global(svg) { color: var(--live); }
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
  @media (prefers-reduced-motion: reduce) { .ck i, .open :global(svg) { transition: none; } }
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
