<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // The fields of a kind of record, in the New form and when a record is edited. Links are picked by name from a list; a
  // company or person that isn't in it is added when the form is saved. A list is shown, not edited here. now: values
  // that changed elsewhere while this was being edited.
  import { untrack } from 'svelte';
  import LinkText from './LinkText.svelte';
  import { choices, findRecord, kindInfo, optionsOf, prop, type CrmRecord, type Kind } from '../lib/crm';
  import { cellText } from '../lib/notes.svelte';
  import { data } from './crmdata.svelte';

  let { kind, values = $bindable(), record, skip = [], now = {} }: { kind: Kind; values: Record<string, string>; record?: CrmRecord; skip?: string[]; now?: Record<string, string> } = $props();
  const uid = $props.id();
  const start: Record<string, string> = untrack(() => ({ ...values })); // as the form opened
  const fields = $derived(kindInfo(kind).fields.filter((f) => !skip.includes(f.name)));
  const list = (name: string) => { const v = record && prop(record, name); return Array.isArray(v) ? v : null; };
  const offered = (k: Kind | '') => choices(data.records.filter((r) => (k ? r.kind === k : r.kind !== 'follow-up') && r.path !== record?.path));
  const options = (name: string, v: string) => { const o = optionsOf(data.dbs, kind, name); return !v || o.some((x) => x === v) ? o : [v, ...o]; };
  const isNew = (k: Kind | '' | undefined, v: string) => (k === 'company' || k === 'person') && !!v.trim() && v !== start[k] && !findRecord(data.records, k, v);
</script>

{#each fields as f (f.name)}
  {@const l = list(f.name)}
  {#if l}
    <div class="f"><span>{f.label}</span><span class="ro"><LinkText value={l} from={record!.path} /></span></div>
  {:else}
    <label class="f"><span>{f.label}</span>
      {#if f.type === 'select'}
        <select class="input" bind:value={values[f.name]}>{#if !values[f.name]}<option value="">Not set</option>{/if}{#each options(f.name, values[f.name]) as o (o)}<option value={o}>{o}</option>{/each}</select>
      {:else}
        <input class="input" bind:value={values[f.name]} autocomplete="off" spellcheck={f.type === 'text' && f.link === undefined} list={f.link !== undefined ? `${uid}-${f.name}` : undefined}
          type={f.type === 'date' ? (start[f.name]?.includes('T') ? 'datetime-local' : 'date') : f.type === 'phone' ? 'tel' : f.type === 'email' ? 'email' : 'text'} inputmode={f.type === 'number' ? 'decimal' : f.type === 'url' ? 'url' : undefined} />
      {/if}
      {#if f.link !== undefined}<datalist id={`${uid}-${f.name}`}>{#each offered(f.link) as c (c.record.path)}<option value={c.label}>{f.link ? '' : kindInfo(c.record.kind).label}</option>{/each}</datalist>{/if}
      {#if isNew(f.link, values[f.name] ?? '')}<small>New {f.link}: it is added too.</small>{/if}
      {#if f.name in now}<small class="now">Changed elsewhere to: {cellText(now[f.name]) || 'nothing'}</small>{/if}
    </label>
  {/if}
{/each}

<style>
  .f { display: grid; grid-template-columns: 112px minmax(0, 1fr); gap: 4px 10px; align-items: center; font-size: 13px; color: var(--muted); }
  .f small { grid-column: 2; font-size: 12px; color: var(--muted); }
  .f small.now { color: var(--warn); }
  .ro { display: flex; flex-wrap: wrap; gap: 4px; min-width: 0; color: var(--text); }
  @media (max-width: 420px) { .f { grid-template-columns: minmax(0, 1fr); } .f small { grid-column: 1; } }
</style>
