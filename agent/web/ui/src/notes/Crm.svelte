<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // The CRM's page (docs/NOTES.md 11): today's follow-ups and the people not contacted lately, the deals by stage with
  // their totals, and the lists of people, companies and projects. Everything shown is worked out from the notes
  // themselves (lib/crm.ts); a change writes one property of one note.
  import { tick } from 'svelte';
  import Icon from '../components/Icon.svelte';
  import BaseBoard from './BaseBoard.svelte';
  import CrmAdd from './CrmAdd.svelte';
  import CrmFollow from './CrmFollow.svelte';
  import CrmForm from './CrmForm.svelte';
  import CrmLog from './CrmLog.svelte';
  import LinkText from './LinkText.svelte';
  import Menu, { type MenuItem } from './Menu.svelte';
  import type { BaseRow, Column } from '../lib/bases';
  import { KINDS, crm, day, fmtValue, followUps, isSetUp, kindInfo, linksIn, optionsOf, pipeline, prop, stale, text, totalText, type CrmRecord, type Kind } from '../lib/crm';
  import { cellText, chipHue, fmtDate } from '../lib/notes.svelte';
  import { toast } from '../lib/ui.svelte';
  import { data, useCrm, type Tab } from './crmdata.svelte';

  let { today, ready, onopen, onchange }: { today: string; ready: boolean; onopen: (p: string) => void; onchange: () => Promise<unknown> } = $props(); // ready: the vault's files are known
  useCrm((p) => onopen(p));

  const TABS: { id: Tab; label: string; kind?: Kind }[] = [{ id: 'today', label: 'Today' }, { id: 'deals', label: 'Deals' }, { id: 'people', label: 'People', kind: 'person' }, { id: 'companies', label: 'Companies', kind: 'company' }, { id: 'projects', label: 'Projects', kind: 'project' }];
  let menu = $state(false), form = $state<{ kind: Kind; set?: Record<string, string> } | null>(null), adding = $state(false), allStale = $state(false), logAt = $state(''), q = $state(''), busy = $state(false);
  let el = $state<HTMLElement>();
  const records = $derived(data.records), set = $derived(isSetUp(data.files)), kind = $derived(TABS.find((t) => t.id === data.tab)?.kind);

  const due = $derived(followUps(records, today));
  const GROUPS = $derived([{ label: 'Overdue', rows: due.overdue }, { label: 'Today', rows: due.today }, { label: 'Next 7 days', rows: due.week }, { label: 'Later', rows: due.later, fold: true }, { label: 'No date', rows: due.undated, fold: true }]);
  const none = $derived(GROUPS.every((g) => !g.rows.length));
  const lately = $derived(stale(records, today));

  // the deals as the board takes them
  const stages = $derived(optionsOf(data.dbs, 'deal', 'stage')), pipe = $derived(pipeline(records, stages));
  const stageCol = $derived<Column>({ id: 'stage', name: 'stage', type: 'select', options: stages, editable: true });
  const CARD: Column[] = [{ id: 'company', name: 'Company', type: 'text' }, { id: 'person', name: 'Person', type: 'text' }, { id: 'value', name: 'Value', type: 'text' }, { id: 'close', name: 'Expected close', type: 'date' }];
  const card = (r: CrmRecord): BaseRow => { const v = prop(r, 'value'); return { ...r, values: { company: prop(r, 'company'), person: prop(r, 'person'), value: typeof v === 'number' ? fmtValue(v) : v, close: prop(r, 'close') } }; };
  const groups = $derived(pipe.columns.map((c) => ({ key: c.stage, rows: c.records.map(card) })));
  const totals = $derived(Object.fromEntries(pipe.columns.map((c) => [c.stage, `${fmtValue(c.value)}${c.noValue ? ` · ${c.noValue} without` : ''}`])));
  const stage = (r: BaseRow, _: Column, v: unknown) => { data.set(data.byPath.get(r.path)!, { stage: text(v) || null }); };
  async function newDeal(title: string, props: Record<string, unknown>): Promise<boolean> {
    try { await data.create('deal', title, { stage: text(props.stage) || null }); return true; } catch (e) { toast((e as Error).message, { error: true }); return false; }
  }

  const name = (v: unknown, from: string) => linksIn(v).map((l) => data.byPath.get(data.resolve(l.target, from) ?? '')?.title ?? l.label).join(' ');
  const list = $derived.by(() => {
    const words = q.toLowerCase().split(/\s+/).filter(Boolean);
    return records.filter((r) => r.kind === kind && words.every((w) => `${r.title}\n${Object.values(r.props).map((v) => `${cellText(v)} ${name(v, r.path)}`).join('\n')}`.toLowerCase().includes(w)))
      .sort((a, b) => a.title.localeCompare(b.title, undefined, { numeric: true, sensitivity: 'base' }) || (a.path < b.path ? -1 : 1));
  });
  const contact = (r: CrmRecord) => { const d = day(prop(r, 'last_contact')); return d ? `Last contact ${fmtDate(d)}` : 'Never contacted'; };

  const items: MenuItem[] = [...KINDS.map((k) => ({ id: k.id, label: k.label, icon: k.icon })), { id: 'add', label: 'Add existing notes…', icon: 'note', sep: true }];
  const pick = (id: string) => { if (id === 'add') adding = true; else form = { kind: id as Kind, set: id === 'follow-up' ? { due: today } : undefined }; };
  function made(path?: string) {
    const k = form?.kind;
    form = null;
    if (path) { onchange(); if (k !== 'follow-up') onopen(`crm:${path}`); }
  }
  async function setup() {
    busy = true;
    try { await crm.setup(); await onchange(); toast('The CRM is set up'); } catch (e) { toast((e as Error).message, { error: true }); } finally { busy = false; }
  }
  function show(t: Tab) { data.tab = t; q = ''; logAt = ''; }
  function tabKey(e: KeyboardEvent, i: number) {
    const n = TABS.length, to = e.key === 'ArrowRight' ? (i + 1) % n : e.key === 'ArrowLeft' ? (i - 1 + n) % n : e.key === 'Home' ? 0 : e.key === 'End' ? n - 1 : -1;
    if (to < 0) return;
    e.preventDefault();
    show(TABS[to].id);
    tick().then(() => el?.querySelector<HTMLElement>(`[data-tab="${TABS[to].id}"]`)?.focus());
  }
  async function logged(path: string, saved: boolean) {
    logAt = '';
    await tick();
    (saved ? el?.querySelector<HTMLElement>('#crm-lately') : el?.querySelector<HTMLElement>(`[data-log="${CSS.escape(path)}"]`))?.focus();
  }
</script>

{#snippet open(r: CrmRecord)}<button type="button" class="t" onclick={() => onopen(`crm:${r.path}`)}>{r.title}</button>{/snippet}
{#snippet setupCard(small: boolean)}
  <section class="set" class:small aria-label="Set up the CRM">
    <Icon name="briefcase" size={small ? 18 : 30} stroke={small ? 2 : 1.5} />
    <div><strong>Set up the CRM</strong><p>Adds folders for people, companies, deals, projects and follow-ups, each with a table that opens in Obsidian too. Your own files stay as they are.</p></div>
    <button type="button" class="btn sm primary press" onclick={setup} disabled={busy}>{#if busy}<span class="spin"></span>{/if}Set up the CRM</button>
  </section>
{/snippet}

<div class="crm touch nview" bind:this={el} tabindex="-1">
  <div class="bar">
    <h1><Icon name="briefcase" size={20} /><span>CRM</span></h1>
    <div class="mw">
      <button type="button" class="btn sm primary press" onclick={() => (menu = !menu)} aria-haspopup="menu" aria-expanded={menu} disabled={!data.loaded || !!data.err}><Icon name="plus" size={14} />New</button>
      {#if menu}<Menu label="New" {items} onpick={pick} onclose={() => (menu = false)} />{/if}
    </div>
  </div>
  {#if data.err}<p class="err" role="alert">{data.err} <button type="button" class="btn sm press" onclick={() => data.load()}>Try again</button></p>{/if}
  {#if !data.loaded || !ready}
    <div class="sk" aria-busy="true" aria-label="Loading"><span class="nsk w6"></span><span class="nsk card"></span><span class="nsk card"></span><span class="nsk card"></span></div>
  {:else if !set && !records.length && !data.err}
    {@render setupCard(false)}
  {:else if records.length || set}
    {#if !set}{@render setupCard(true)}{/if}
    {#if data.more}<p class="hint">Showing the first 5000 records.</p>{/if}
    <div class="tabs" role="tablist" aria-label="CRM">
      {#each TABS as t, i (t.id)}
        <button type="button" class="tab press" role="tab" id={`crm-tab-${t.id}`} data-tab={t.id} aria-selected={data.tab === t.id} aria-controls="crm-panel" tabindex={data.tab === t.id ? 0 : -1} onclick={() => show(t.id)} onkeydown={(e) => tabKey(e, i)}>{t.label}</button>
      {/each}
    </div>
    <div id="crm-panel" role="tabpanel" aria-labelledby={`crm-tab-${data.tab}`}>
      {#if data.tab === 'today'}
        <div class="day">
          <section aria-label="Follow-ups">
            {#if none}<div class="nempty"><Icon name="check_circle" size={30} stroke={1.5} /><strong>No open follow-ups</strong><p>Add one with New, or from a person’s page.</p></div>{/if}
            {#each GROUPS as g (g.label)}
              {#if g.rows.length}
                {#snippet rows()}<ul>{#each g.rows as r (r.path)}<CrmFollow {r} {today} {onopen} />{/each}</ul>{/snippet}
                {#if g.fold}<details><summary><h2 class="label">{g.label} <small>{g.rows.length}</small></h2></summary>{@render rows()}</details>
                {:else}<h2 class="label" class:late={g.label === 'Overdue'}>{g.label} <small>{g.rows.length}</small></h2>{@render rows()}{/if}
              {/if}
            {/each}
          </section>
          <section aria-labelledby="crm-lately">
            <h2 class="label" id="crm-lately" tabindex="-1">Not contacted lately <small>{lately.length}</small></h2>
            {#if !lately.length}<p class="hint">You were in touch with everyone in the last 30 days.</p>{/if}
            <ul>
              {#each allStale ? lately : lately.slice(0, 8) as r (r.path)}
                <li class="r">
                  <div class="m">{@render open(r)}<span class="s">{contact(r)}{#if linksIn(prop(r, 'company')).length}<LinkText value={prop(r, 'company')} from={r.path} />{/if}</span></div>
                  {#if logAt === r.path}<CrmLog record={r} {today} onclose={(n) => logged(r.path, !!n)} />
                  {:else}<button type="button" class="btn sm ghost press" data-log={r.path} onclick={() => (logAt = r.path)} aria-label={`Log a contact with ${r.title}`}><Icon name="message" size={14} />Log a contact</button>{/if}
                </li>
              {/each}
            </ul>
            {#if lately.length > 8}<button type="button" class="btn sm ghost press" onclick={() => (allStale = !allStale)} aria-expanded={allStale}>{allStale ? 'Fewer' : `All ${lately.length}`}</button>{/if}
          </section>
        </div>
      {:else if data.tab === 'deals'}
        <p class="sum" aria-live="polite">Open: {totalText(pipe.open)}</p>
        <BaseBoard {groups} groupCol={stageCol} shown={CARD} {totals} onset={stage} onopen={(r) => onopen(`crm:${r.path}`)} onadd={newDeal} />
      {:else if kind}
        {@const info = kindInfo(kind)}
        <div class="tools"><input class="input" type="text" role="searchbox" bind:value={q} placeholder={`Filter ${info.many.toLowerCase()}`} aria-label={`Filter ${info.many.toLowerCase()}`} autocomplete="off" /><span class="hint" aria-live="polite">{list.length}</span></div>
        <ul aria-label={info.many}>
          {#each list as r (r.path)}
            {@const status = text(prop(r, 'status'))}
            <li class="r">
              <div class="m">{@render open(r)}
                <span class="s">{#if kind === 'person' && text(prop(r, 'role'))}<span>{text(prop(r, 'role'))}</span>{/if}
                  {#if kind !== 'company' && linksIn(prop(r, 'company')).length}<LinkText value={prop(r, 'company')} from={r.path} />{/if}
                  {#if kind === 'company'}{#each ['email', 'phone'] as k (k)}{#if text(prop(r, k))}<span>{text(prop(r, k))}</span>{/if}{/each}{/if}
                </span></div>
              {#if kind === 'project'}
                {#if status}{@const h = chipHue(status, optionsOf(data.dbs, 'project', 'status'))}<span class="nchip" class:n={h < 0} style:--h={h}>{status}</span>{/if}
                {#if day(prop(r, 'due'))}<span class="hint">Due {fmtDate(day(prop(r, 'due')))}</span>{/if}
              {:else}<span class="hint">{contact(r)}</span>{/if}
            </li>
          {:else}<li class="hint none">{q.trim() ? 'Nothing matches that filter.' : `No ${info.many.toLowerCase()} yet.`}</li>{/each}
        </ul>
      {/if}
    </div>
  {/if}
</div>

{#if form}<CrmForm kind={form.kind} set={form.set} onclose={made} />{/if}
{#if adding}<CrmAdd onclose={() => { adding = false; onchange(); }} />{/if}

<style>
  .crm { display: grid; gap: 12px; min-width: 0; outline: none; align-content: start; }
  .bar { display: flex; align-items: center; gap: 6px; }
  h1 { flex: 1; display: flex; align-items: center; gap: 10px; font-size: 22px; font-weight: 660; letter-spacing: -.015em; }
  h1 :global(svg) { color: var(--live); }
  .mw { position: relative; }
  .sk { display: grid; gap: 10px; }
  .tabs { display: flex; gap: 2px; border-bottom: 1px solid var(--line); overflow-x: auto; scrollbar-width: none; }
  .tab { position: relative; flex: none; height: 34px; padding: 0 11px; border-radius: 8px 8px 0 0; color: var(--muted); font-size: 13px; font-weight: 500; }
  .tab:hover { color: var(--text); background: var(--raised); }
  .tab[aria-selected='true'] { color: var(--text); }
  .tab[aria-selected='true']::after { content: ''; position: absolute; left: 8px; right: 8px; bottom: 0; height: 2px; border-radius: 2px; background: var(--live); }
  .tab:focus-visible { outline-offset: -2px; }
  #crm-panel { min-width: 0; }
  .day { display: grid; gap: 20px 24px; container-type: normal; }
  @media (min-width: 1100px) { .day { grid-template-columns: minmax(0, 3fr) minmax(0, 2fr); align-items: start; } }
  section { min-width: 0; }
  h2.label { display: inline-block; margin: 10px 0 6px; outline: none; }
  section > h2.label { display: block; }
  h2 small { color: var(--faint); font-weight: 400; }
  h2.late { color: var(--danger); }
  details { margin-top: 2px; }
  summary { cursor: pointer; border-radius: 8px; color: var(--muted); }
  ul { list-style: none; margin: 0; padding: 0; display: grid; gap: 6px; }
  .r { display: flex; flex-wrap: wrap; align-items: center; gap: 4px 10px; padding: 8px 12px; border-radius: 12px; background: var(--surface); border: 1px solid var(--line); }
  .m { flex: 1 1 180px; min-width: 0; display: grid; gap: 2px; }
  .t { justify-self: start; max-width: 100%; text-align: left; font-weight: 550; color: var(--text); overflow-wrap: anywhere; border-radius: 5px; }
  .t:hover { text-decoration: underline; text-decoration-color: var(--faint); text-underline-offset: 3px; }
  .s { display: flex; flex-wrap: wrap; gap: 2px 8px; min-width: 0; color: var(--muted); font-size: 12.5px; }
  .s:empty { display: none; }
  .s > span { min-width: 0; overflow-wrap: anywhere; }
  .none { padding: 22px 12px; text-align: center; }
  .sum { margin: 0 0 10px; font-size: 13.5px; font-weight: 500; }
  .tools { display: flex; align-items: center; gap: 10px; margin-bottom: 10px; }
  .tools .input { max-width: 320px; min-height: 32px; height: 32px; font-size: 13px; border-radius: 10px; background: var(--surface); }
  .set { display: grid; justify-items: center; gap: 12px; padding: 40px 20px; border-radius: 16px; background: var(--surface); border: 1px solid var(--line); text-align: center; }
  .set > :global(svg) { color: var(--live); }
  .set strong { font-weight: 600; font-size: 15px; }
  .set p { max-width: 460px; margin-top: 4px; color: var(--muted); font-size: 13px; line-height: 1.5; }
  .set.small { display: flex; flex-wrap: wrap; gap: 8px 12px; padding: 12px 14px; text-align: left; }
  .set.small > div { flex: 1 1 240px; }
  .set.small > .btn { align-self: center; }
  .set.small strong { font-size: 13.5px; }
  .set.small p { max-width: none; margin-top: 1px; font-size: 12.5px; }
  @media (pointer: coarse) {
    .tab { height: 44px; padding: 0 14px; font-size: 14px; }
    .r { padding-block: 4px; }
    .t { justify-self: stretch; min-height: 44px; }
    .s { align-items: center; padding-bottom: 6px; }
    summary { display: flex; align-items: center; min-height: 44px; }
    summary::before { content: '›'; width: 18px; text-align: center; transition: rotate 120ms ease-out; }
    details[open] > summary::before { rotate: 90deg; }
    .tools .input { max-width: none; }
  }
  @media (pointer: coarse) and (prefers-reduced-motion: reduce) { summary::before { transition: none; } }
</style>
