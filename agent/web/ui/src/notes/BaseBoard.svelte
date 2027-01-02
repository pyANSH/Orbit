<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // A base's board view (docs/NOTES.md 9): one column per value of the group-by property (a select field's unused
  // options too, so every column is there to drop on), one card per row. Dragging a card to another column sets
  // that property on the row's note; without a mouse, a card's "Move to" menu does the same. "+" at the foot of a
  // column adds a row with that value. A click on a card opens its note.
  import { tick } from 'svelte';
  import Icon from '../components/Icon.svelte';
  import Menu, { type MenuItem } from './Menu.svelte';
  import PropValue from './PropValue.svelte';
  import { chipHue } from '../lib/notes.svelte';
  import { valueForKey, valueOf, type BaseRow, type Column, type Group } from '../lib/bases';

  let { groups, groupCol, shown, cur = '', loaded = true, totals, onset, onopen, onadd }: {
    groups: Group<BaseRow>[]; groupCol: Column; shown: Column[]; cur?: string; loaded?: boolean; totals?: Record<string, string>; // totals: a text per column, by its key, under its name
    onset: (r: BaseRow, c: Column, v: unknown) => void; onopen: (r: BaseRow) => void; onadd?: (title: string, props: Record<string, unknown>) => Promise<boolean>;
  } = $props();

  const movable = $derived(groupCol.editable !== false && !/^(file|formula|this)\./.test(groupCol.id));
  let drag = $state<string | null>(null), over = $state<string | null>(null);
  // the "Move to" menu: fixed where its button is, so the scrolling columns don't cut it off
  let menuFor = $state<{ path: string; x: number; y: number; w: number; h: number } | null>(null);
  let addAt = $state<string | null>(null), newTitle = $state(''), busy = $state(false), boardEl = $state<HTMLElement>();
  const label = (k: string) => k || `No ${groupCol.name}`;
  const rowOf = (p: string) => groups.flatMap((g) => g.rows).find((r) => r.path === p);
  const menuRow = $derived(menuFor ? rowOf(menuFor.path) : undefined);
  let menuPath = ''; // the menu closes before it says what was picked, and menuFor is empty by then

  function move(r: BaseRow, key: string) {
    const v = valueForKey(key, groupCol.type);
    onset(r, groupCol, v);
    tick().then(() => boardEl?.querySelector<HTMLElement>(`[data-card="${CSS.escape(r.path)}"]`)?.focus());
  }
  function dragStart(e: DragEvent, r: BaseRow) {
    if (!movable || !e.dataTransfer) return;
    drag = r.path;
    e.dataTransfer.effectAllowed = 'move';
    e.dataTransfer.setData('application/x-orbit-row', r.path);
    e.dataTransfer.setData('text/plain', r.title);
  }
  function dragOver(e: DragEvent, key: string) {
    if (!drag) return;
    e.preventDefault();
    if (e.dataTransfer) e.dataTransfer.dropEffect = 'move';
    over = key;
  }
  function drop(e: DragEvent, key: string) {
    if (!drag) return;
    e.preventDefault();
    const r = rowOf(drag);
    drag = null; over = null;
    if (r && groups.find((g) => g.rows.includes(r))?.key !== key) move(r, key);
  }
  function openMove(e: MouseEvent, r: BaseRow) {
    if (menuFor?.path === r.path) { menuFor = null; return; }
    const b = (e.currentTarget as HTMLElement).getBoundingClientRect();
    menuPath = r.path;
    menuFor = { path: r.path, x: b.left, y: b.top, w: b.width, h: b.height };
  }
  $effect(() => {
    if (!menuFor) return;
    const close = (e: Event) => { if (!(e.target as HTMLElement)?.closest?.('.fixm')) menuFor = null; };
    document.addEventListener('scroll', close, true);
    return () => document.removeEventListener('scroll', close, true);
  });
  const moveItems = (r: BaseRow): MenuItem[] => { const at = groups.find((g) => g.rows.includes(r))?.key; return groups.map((g) => ({ id: `k:${g.key}`, label: label(g.key), checked: g.key === at })); };

  async function add(e: Event, key: string) {
    e.preventDefault();
    const t = newTitle.trim();
    if (!onadd || !t || busy) return;
    busy = true;
    const k = groupCol.id.startsWith('note.') ? groupCol.id.slice(5) : groupCol.id;
    try { if (await onadd(t, key && movable ? { [k]: valueForKey(key, groupCol.type) } : {})) { newTitle = ''; addAt = null; } }
    finally { busy = false; }
  }
  const addFocus = (el: HTMLInputElement) => { el.focus(); el.scrollIntoView({ block: 'nearest' }); };
</script>

<div class="board touch" bind:this={boardEl} role="list" aria-label={`Board by ${groupCol.name}`}>
  {#if !loaded}
    {#each [0, 1, 2] as i (i)}<div class="col" role="listitem"><span class="nsk w6"></span><span class="nsk card"></span><span class="nsk card"></span></div>{/each}
  {/if}
  {#each groups as g (g.key)}
    {@const h = chipHue(g.key, groupCol.options)}
    <section class="col" class:over={over === g.key && drag !== null} role="listitem" aria-label={`${label(g.key)}, ${g.rows.length}`}
      ondragover={(e) => dragOver(e, g.key)} ondragleave={(e) => { if (!(e.currentTarget as HTMLElement).contains(e.relatedTarget as Node)) over = null; }} ondrop={(e) => drop(e, g.key)}>
      <h3 class="ch">{#if g.key}<span class="nchip" class:n={h < 0} style:--h={h}>{g.key}</span>{:else}<span class="nov">{label('')}</span>{/if}<small>{g.rows.length}</small>{#if totals?.[g.key]}<small class="tot">{totals[g.key]}</small>{/if}</h3>
      <ul class="cards">
        {#each g.rows as r (r.path)}
          <li class="card" class:cur={cur === r.path} class:dragging={drag === r.path} draggable={movable} ondragstart={(e) => dragStart(e, r)} ondragend={() => { drag = null; over = null; }}>
            <button type="button" class="ct" data-card={r.path} onclick={() => onopen(r)} title="Open this row’s note">{r.title}</button>
            {#each shown as c (c.id)}
              {@const v = valueOf(r, c.id)}
              {#if v !== null && v !== undefined && v !== '' && !(Array.isArray(v) && !v.length)}<div class="pv" title={c.name}><PropValue col={c} value={v} from={r.path} /></div>{/if}
            {/each}
            {#if movable}
              <button type="button" class="ib sm mv" class:on={menuFor?.path === r.path} onclick={(e) => openMove(e, r)} aria-haspopup="menu" aria-expanded={menuFor?.path === r.path} aria-label={`Move ${r.title} to…`} title="Move to…"><Icon name="swap" size={14} /></button>
            {/if}
          </li>
        {/each}
      </ul>
      {#if onadd}
        {#if addAt === g.key}
          <form class="addf" onsubmit={(e) => add(e, g.key)}>
            <input use:addFocus bind:value={newTitle} placeholder="Title" aria-label={`New row in ${label(g.key)}`} disabled={busy} autocomplete="off"
              onkeydown={(e) => { if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); addAt = null; newTitle = ''; } }} onblur={() => { if (!newTitle.trim()) addAt = null; }} />
            {#if busy}<span class="spin"></span>{/if}
          </form>
        {:else}
          <button type="button" class="addb" onclick={() => { addAt = g.key; newTitle = ''; }} aria-label={`New row in ${label(g.key)}`}><Icon name="plus" size={14} />New</button>
        {/if}
      {/if}
    </section>
  {/each}
</div>

<svelte:window onresize={() => (menuFor = null)} />
{#if menuFor && menuRow}
  {@const r = menuRow}
  <div class="fixm" style:left={`${menuFor.x}px`} style:top={`${menuFor.y}px`} style:width={`${menuFor.w}px`} style:height={`${menuFor.h}px`}>
    <Menu label={`Move ${r.title} to`} items={moveItems(r)} onpick={(id) => { const to = rowOf(menuPath); if (to) move(to, id.slice(2)); }} onclose={() => (menuFor = null)} />
  </div>
{/if}

<style>
  .board { display: flex; gap: 10px; align-items: flex-start; overflow-x: auto; padding-bottom: 8px; min-height: 160px; scrollbar-width: thin; overscroll-behavior-x: contain; }
  .col { flex: 0 0 272px; display: flex; flex-direction: column; gap: 6px; max-height: calc(100vh - 290px); padding: 8px; border-radius: 14px; background: color-mix(in srgb, var(--surface) 60%, var(--bg)); border: 1px solid var(--line); transition: background-color 120ms ease-out, box-shadow 120ms ease-out; }
  .col.over { background: color-mix(in srgb, var(--live) 10%, var(--surface)); box-shadow: inset 0 0 0 1.5px var(--live); }
  @media (max-width: 560px) { .col { flex-basis: min(300px, 80vw); max-height: none; scroll-snap-align: center; } .board { scroll-snap-type: x proximity; } }
  .ch { display: flex; align-items: center; gap: 8px; min-height: 28px; padding: 0 4px; font-size: 13px; font-weight: 500; }
  .ch small { color: var(--faint); font-size: 11.5px; font-weight: 400; }
  .ch .tot { margin-left: auto; color: var(--muted); font-variant-numeric: tabular-nums; }
  .nov { color: var(--muted); }
  .cards { list-style: none; padding: 0; margin: 0; display: grid; gap: 6px; overflow-y: auto; min-height: 8px; scrollbar-width: thin; }
  .card { position: relative; display: grid; gap: 5px; padding: 9px 10px; border-radius: 11px; background: var(--surface); border: 1px solid var(--line); font-size: 12.5px; cursor: grab; transition: box-shadow 120ms ease-out, opacity 120ms ease-out; }
  .card:hover { box-shadow: 0 6px 18px -10px #0008; }
  .card.cur { box-shadow: inset 0 0 0 1.5px var(--live); }
  .card.dragging { opacity: .45; }
  .card[draggable='false'] { cursor: default; }
  .ct { text-align: left; font-weight: 550; font-size: 13.5px; color: var(--text); padding-right: 28px; overflow-wrap: anywhere; border-radius: 5px; }
  .ct:hover { text-decoration: underline; text-decoration-color: var(--faint); text-underline-offset: 3px; }
  .pv { display: flex; flex-wrap: wrap; gap: 4px; align-items: center; min-width: 0; color: var(--muted); }
  .mv { position: absolute; top: 5px; right: 5px; width: 26px; height: 26px; opacity: 0; }
  .fixm { position: fixed; z-index: 60; pointer-events: none; }
  .fixm > :global(*) { pointer-events: auto; }
  .card:hover .mv, .mv:focus-visible, .mv.on { opacity: 1; }
  @media (hover: none) { .mv { opacity: 1; } }
  .addb, .addf { display: flex; align-items: center; gap: 8px; width: 100%; height: 32px; padding: 0 8px; border-radius: 9px; color: var(--muted); font-size: 13px; }
  .addb:hover { background: var(--raised); color: var(--text); }
  .addf { background: var(--surface); box-shadow: inset 0 0 0 1.5px var(--live); }
  .addf input { flex: 1; min-width: 0; border: 0; background: none; outline: none; color: var(--text); font-size: 13px; }
  @media (pointer: coarse) {
    .mv { top: 0; right: 0; width: 44px; height: 44px; }
    .ct { min-height: 34px; padding-right: 38px; }
    .addb, .addf { height: 44px; }
    .addf input { height: 100%; font-size: 16px; }
  }
  .addf .spin { width: 12px; height: 12px; }
  @media (prefers-reduced-motion: reduce) { .col, .card { transition: none; } }
</style>
