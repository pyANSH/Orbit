<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // A base's calendar view (docs/NOTES.md 9): a month of the view's date property, each row on its day. Drag a row
  // to another day (or Alt + arrows on a focused row: a day, Alt + ↑ ↓ a week) to change its date, its time kept;
  // rows without a date wait in the list under the month and can be dragged onto a day. "+" on a day adds a row
  // dated that day. ‹ › change month, Today comes back.
  import { tick } from 'svelte';
  import Icon from '../components/Icon.svelte';
  import { addDays, dayOf, isoDay, monthGrid, moveDay, propKey, valueOf, type BaseRow, type Column } from '../lib/bases';

  type AskFn = (o: { title: string; text?: string; value?: string; ok?: string }) => Promise<string | null>;
  let { rows, dateCol, cur = '', loaded = true, ask, onset, onopen, onadd }: {
    rows: BaseRow[]; dateCol: Column | null; cur?: string; loaded?: boolean; ask: AskFn;
    onset: (r: BaseRow, c: Column, v: unknown) => void; onopen: (r: BaseRow) => void; onadd?: (title: string, props: Record<string, unknown>) => Promise<boolean>;
  } = $props();

  const now = new Date();
  let year = $state(now.getFullYear()), month = $state(now.getMonth()), gridEl = $state<HTMLElement>();
  let drag = $state<string | null>(null), over = $state<string | null>(null);
  const weeks = $derived(monthGrid(year, month, 1, now));
  const title = $derived(new Date(year, month, 1).toLocaleDateString(undefined, { month: 'long', year: 'numeric' }));
  const dayNames = $derived(weeks[0]?.map((d) => { const [y, m, dd] = d.date.split('-').map(Number); return new Date(y, m - 1, dd).toLocaleDateString(undefined, { weekday: 'short' }); }) || []);
  const editable = $derived(!!dateCol && dateCol.editable !== false && !!propKey(dateCol.id));
  const byDay = $derived.by(() => {
    const m = new Map<string, BaseRow[]>();
    if (!dateCol) return m;
    for (const r of rows) { const d = dayOf(valueOf(r, dateCol.id)); if (d) { const l = m.get(d); if (l) l.push(r); else m.set(d, [r]); } }
    return m;
  });
  const unscheduled = $derived(dateCol ? rows.filter((r) => !dayOf(valueOf(r, dateCol.id))) : []);
  const longDay = (day: string) => { const [y, m, d] = day.split('-').map(Number); return new Date(y, m - 1, d).toLocaleDateString(undefined, { weekday: 'long', day: 'numeric', month: 'long' }); };
  const timeOf = (v: unknown) => /T(\d{2}:\d{2})/.exec(typeof v === 'string' ? v : '')?.[1] || '';

  function shift(n: number) { const d = new Date(year, month + n, 1); year = d.getFullYear(); month = d.getMonth(); }
  function today() { year = now.getFullYear(); month = now.getMonth(); }

  function setDay(r: BaseRow, day: string, refocus = false) {
    if (!dateCol || !editable) return;
    const v = valueOf(r, dateCol.id);
    if (dayOf(v) === day) return;
    onset(r, dateCol, moveDay(v, day));
    const [y, m] = day.split('-').map(Number);
    if (y !== year || m - 1 !== month) { year = y; month = m - 1; } // follow the row to its month
    if (refocus) tick().then(() => gridEl?.querySelector<HTMLElement>(`[data-row="${CSS.escape(r.path)}"]`)?.focus());
  }
  function itemKey(e: KeyboardEvent, r: BaseRow) {
    if (!e.altKey || !dateCol) return;
    const n = e.key === 'ArrowLeft' ? -1 : e.key === 'ArrowRight' ? 1 : e.key === 'ArrowUp' ? -7 : e.key === 'ArrowDown' ? 7 : 0;
    if (!n) return;
    e.preventDefault();
    const d = dayOf(valueOf(r, dateCol.id)) || isoDay(now);
    setDay(r, dayOf(valueOf(r, dateCol.id)) ? addDays(d, n) : d, true);
  }
  function dragStart(e: DragEvent, r: BaseRow) {
    if (!editable || !e.dataTransfer) return;
    drag = r.path;
    e.dataTransfer.effectAllowed = 'move';
    e.dataTransfer.setData('application/x-orbit-row', r.path);
    e.dataTransfer.setData('text/plain', r.title);
  }
  function dragOver(e: DragEvent, day: string) { if (!drag) return; e.preventDefault(); if (e.dataTransfer) e.dataTransfer.dropEffect = 'move'; over = day; }
  function drop(e: DragEvent, day: string) {
    if (!drag) return;
    e.preventDefault();
    const r = rows.find((x) => x.path === drag);
    drag = null; over = null;
    if (r) setDay(r, day);
  }
  async function addOn(day: string) {
    if (!onadd || !dateCol || !editable) return;
    const t = await ask({ title: `New row on ${longDay(day)}`, ok: 'Add' });
    if (t) await onadd(t, { [propKey(dateCol.id)!]: day });
  }
</script>

{#snippet item(r: BaseRow)}
  {@const v = dateCol ? valueOf(r, dateCol.id) : null}
  <li><button type="button" class="it" class:cur={cur === r.path} class:dragging={drag === r.path} data-row={r.path} draggable={editable}
    ondragstart={(e) => dragStart(e, r)} ondragend={() => { drag = null; over = null; }} onclick={() => onopen(r)} onkeydown={(e) => itemKey(e, r)}
    title={editable ? `${r.title} — drag to another day, or Alt + arrows` : r.title}>{#if timeOf(v)}<small>{timeOf(v)}</small>{/if}<span>{r.title}</span></button></li>
{/snippet}

{#if !dateCol}
  <div class="nempty"><Icon name="calendar" size={30} stroke={1.5} /><strong>No date property</strong><p>Pick the date this calendar shows in the view’s settings above (Date).</p></div>
{:else}
  <div class="cal">
    <div class="nav">
      <h3>{title}</h3>
      <button type="button" class="btn sm ghost press" onclick={today}>Today</button>
      <button type="button" class="ib sm press" onclick={() => shift(-1)} aria-label="Previous month" title="Previous month"><Icon name="chevron_left" size={17} /></button>
      <button type="button" class="ib sm press" onclick={() => shift(1)} aria-label="Next month" title="Next month"><Icon name="chevron_right" size={17} /></button>
    </div>
    <div class="grid" role="table" aria-label={`${title}, by ${dateCol.name}`} aria-busy={!loaded} bind:this={gridEl}>
      <div class="wk hd" role="row">{#each dayNames as n, i (i)}<span role="columnheader">{n}</span>{/each}</div>
      {#each weeks as w (w[0].date)}
        <div class="wk" role="row">
          {#each w as d (d.date)}
            {@const list = byDay.get(d.date) || []}
            <!-- svelte-ignore a11y_interactive_supports_focus (a drop target; its + button and the rows' Alt + arrows are the keyboard way) -->
            <div class="day" class:out={!d.inMonth} class:today={d.today} class:we={d.weekend} class:over={over === d.date && drag !== null} role="cell" aria-label={`${longDay(d.date)}, ${list.length} row${list.length === 1 ? '' : 's'}`}
              ondragover={(e) => dragOver(e, d.date)} ondragleave={(e) => { if (!(e.currentTarget as HTMLElement).contains(e.relatedTarget as Node)) over = null; }} ondrop={(e) => drop(e, d.date)}>
              <div class="dh">
                <span class="dn">{d.day}</span>
                {#if onadd && editable}<button type="button" class="add" onclick={() => addOn(d.date)} aria-label={`New row on ${longDay(d.date)}`} title="New row on this day"><Icon name="plus" size={13} /></button>{/if}
              </div>
              {#if list.length}<ul class="its">{#each list as r (r.path)}{@render item(r)}{/each}</ul>{/if}
            </div>
          {/each}
        </div>
      {/each}
    </div>
    {#if unscheduled.length}
      <section class="un" aria-label="Without a date">
        <h3 class="label">No {dateCol.name} <small>{unscheduled.length}</small></h3>
        <ul class="its row">{#each unscheduled as r (r.path)}{@render item(r)}{/each}</ul>
        {#if editable}<p class="hint">Drag one onto a day to give it that date.</p>{/if}
      </section>
    {/if}
  </div>
{/if}

<style>
  .cal { display: grid; gap: 10px; }
  .nav { display: flex; align-items: center; gap: 4px; }
  .nav h3 { flex: 1; font-size: 15px; font-weight: 600; }
  .grid { display: grid; border-radius: 14px; border: 1px solid var(--line); background: var(--surface); overflow: hidden; }
  .wk { display: grid; grid-template-columns: repeat(7, minmax(0, 1fr)); }
  .wk + .wk { border-top: 1px solid color-mix(in srgb, var(--line) 60%, transparent); }
  .hd span { padding: 7px 8px; font-size: 11.5px; color: var(--muted); text-align: left; }
  .day { min-height: 96px; padding: 4px; display: flex; flex-direction: column; gap: 3px; min-width: 0; transition: background-color 120ms ease-out; }
  .day + .day { border-left: 1px solid color-mix(in srgb, var(--line) 60%, transparent); }
  .day.we { background: color-mix(in srgb, var(--raised) 25%, var(--surface)); }
  .day.out { background: color-mix(in srgb, var(--bg) 55%, var(--surface)); }
  .day.out .dn { color: var(--faint); }
  .day.over { background: color-mix(in srgb, var(--live) 12%, var(--surface)); box-shadow: inset 0 0 0 1.5px var(--live); }
  .dh { display: flex; align-items: center; justify-content: space-between; min-height: 22px; }
  .dn { display: grid; place-items: center; min-width: 22px; height: 22px; padding: 0 5px; border-radius: 999px; font-size: 12px; color: var(--muted); font-variant-numeric: tabular-nums; }
  .today .dn { background: var(--live); color: var(--bg); font-weight: 600; }
  .add { display: grid; place-items: center; width: 22px; height: 22px; border-radius: 6px; color: var(--muted); opacity: 0; }
  .day:hover .add, .add:focus-visible { opacity: 1; }
  @media (hover: none) { .add { opacity: .7; } }
  .add:hover { background: var(--raised-hover); color: var(--text); }
  .its { list-style: none; padding: 0; margin: 0; display: grid; gap: 2px; min-width: 0; }
  .its.row { display: flex; flex-wrap: wrap; gap: 6px; }
  .it { display: flex; align-items: center; gap: 5px; width: 100%; min-height: 22px; padding: 1px 6px; border-radius: 6px; font-size: 12px; text-align: left; color: var(--text); background: color-mix(in srgb, var(--live) 13%, var(--surface)); cursor: grab; }
  .it span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; min-width: 0; }
  .it small { color: var(--muted); font-size: 11px; font-variant-numeric: tabular-nums; }
  .it:hover { background: color-mix(in srgb, var(--live) 22%, var(--surface)); }
  .it.cur { box-shadow: inset 0 0 0 1.5px var(--live); }
  .it.dragging { opacity: .45; }
  .it[draggable='false'] { cursor: pointer; }
  .row .it { width: auto; max-width: 260px; min-height: 28px; padding: 0 10px; font-size: 12.5px; background: var(--surface); border: 1px solid var(--line); }
  .un { display: grid; gap: 8px; }
  .un small { color: var(--faint); margin-left: 4px; }
  @media (max-width: 560px) { .day { min-height: 64px; padding: 2px; } .it small { display: none; } .hd span { padding: 6px 4px; } }
  @media (prefers-reduced-motion: reduce) { .day { transition: none; } }
</style>
