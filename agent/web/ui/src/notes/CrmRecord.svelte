<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // One record of the CRM: its fields (Edit changes them, one save), ways to reach it, the contact log, the records that
  // link to it, and the other notes that do or name it (meetings). The note itself is one click away.
  import { tick, untrack } from 'svelte';
  import Icon from '../components/Icon.svelte';
  import CrmFields from './CrmFields.svelte';
  import CrmFollow from './CrmFollow.svelte';
  import CrmForm from './CrmForm.svelte';
  import CrmLog from './CrmLog.svelte';
  import LinkText from './LinkText.svelte';
  import { ApiError } from '../lib/api';
  import { LOGGED, choices, contactLog, crm, day, fmtValue, isDone, kindInfo, linked, linksIn, prop, text, type CrmRecord, type Kind, type OtherNote } from '../lib/crm';
  import { safeHref } from '../lib/markdown';
  import { baseName, cellText, chipHue, fmtDate, fmtWhen, stem, vault, vaultLive, type Note } from '../lib/notes.svelte';
  import { toast } from '../lib/ui.svelte';
  import { data, useCrm, whyNot } from './crmdata.svelte';

  let { path, today, ready, onopen, onchange }: { path: string; today: string; ready: boolean; onopen: (p: string) => void; onchange: () => Promise<unknown> } = $props();
  useCrm((p) => onopen(p));

  const r = $derived(data.byPath.get(path)), info = $derived(r && kindInfo(r.kind));
  let note = $state.raw<Note | null>(null), notes = $state.raw<OtherNote[]>([]), logging = $state(false), form = $state<Kind | null>(null), el = $state<HTMLElement>();
  let edit = $state(false), values = $state<Record<string, string>>({}), start: Record<string, string> = {}, was: CrmRecord | undefined, now = $state<Record<string, string>>({}), busy = $state(false), err = $state('');
  const log = $derived(note ? contactLog(note.content) : []);
  const links = $derived(r ? linked(r, data.records, data.resolve) : null);
  const SECTIONS = $derived(links ? [{ label: 'People', rows: links.people }, { label: 'Companies', rows: links.companies }, { label: 'Deals', rows: links.deals }, { label: 'Projects', rows: links.projects }].filter((s) => s.rows.length) : []);

  // the note's text (its log) and the other notes: again when the record or the vault changes
  let seq = 0;
  async function more(rec: CrmRecord) {
    const n = ++seq;
    const [a, b] = await Promise.all([vault.note(rec.path).catch(() => null), crm.notes(rec, data.resolve).catch(() => null)]);
    if (n !== seq) return;
    if (a) note = a;
    if (b) notes = b;
  }
  $effect(() => { void vaultLive.tick; void r?.hash; void data.files; untrack(() => { if (r) more(r); }); });

  const web = (v: string) => safeHref(v) ?? (/^[\w-]+(\.[\w-]+)+([/?#].*)?$/.test(v) ? `https://${v}` : null);
  const reach = $derived.by(() => {
    if (!r) return [];
    const tel = text(prop(r, 'phone')).replace(/[^\d+*#]/g, ''), mail = text(prop(r, 'email')), site = web(text(prop(r, 'website')));
    return [...(tel ? [{ href: `tel:${tel}`, label: 'Call', icon: 'call' }, { href: `sms:${tel}`, label: 'Message', icon: 'message' }] : []),
      ...(/^[^\s@]+@[^\s@]+$/.test(mail) ? [{ href: `mailto:${mail}`, label: 'Email', icon: 'send' }] : []), ...(site ? [{ href: site, label: 'Website', icon: 'external', out: true }] : [])];
  });

  function startEdit() { if (!r) return; was = r; values = data.valuesOf(r); start = { ...values }; now = {}; err = ''; edit = true; tick().then(() => el?.querySelector<HTMLElement>('.ed input, .ed select')?.focus()); }
  async function endEdit() { edit = false; await tick(); el?.querySelector<HTMLElement>('#crm-edit')?.focus(); }
  async function saveEdit(e: Event) {
    e.preventDefault();
    if (!r || !was || busy) return;
    busy = true; err = '';
    const rec = r;
    try {
      const saved = await data.saveForm(was, values, start);
      await endEdit();
      if (saved) toast('Saved');
      onchange();
    } catch (er) {
      if ((er as ApiError).status === 409) { // what was typed stays; what changed elsewhere shows beside it
        await data.load();
        const cur = data.byPath.get(rec.path), next = cur ? data.valuesOf(cur) : start;
        was = cur ?? was; // what is shown now is what the next save goes by
        now = Object.fromEntries(Object.entries(next).filter(([k, v]) => v !== start[k]));
        for (const k of Object.keys(now)) if (values[k] === start[k]) { values[k] = now[k]; start[k] = now[k]; delete now[k]; }
        err = `${whyNot(er, rec.title)} Check it and save again.`;
      } else err = (er as ApiError).status ? whyNot(er, rec.title) : (er as Error).message;
    } finally { busy = false; }
  }
  const finish = async () => { const rec = r!, to = isDone(rec) ? 'open' : 'done', before = text(prop(rec, 'status')) || null; if (await data.set(rec, { status: to })) toast(to === 'done' ? `Finished “${rec.title}”` : `“${rec.title}” is open again`, { undo: { until: Date.now() + 8000, run: () => data.save(rec.path, { status: before }) } }); };
  async function logged(n?: Note) { logging = false; if (n) note = n; await tick(); el?.querySelector<HTMLElement>('#crm-log')?.focus(); }
  const meta = (x: CrmRecord) => x.kind === 'deal' ? text(prop(x, 'stage')) : x.kind === 'project' ? text(prop(x, 'status')) : x.kind === 'person' ? text(prop(x, 'role')) : '';
  const about = $derived(r ? choices(data.records.filter((x) => x.kind !== 'follow-up')).find((c) => c.record.path === r.path)?.label ?? '' : '');
</script>

{#if !r || !info}
  {#if !data.loaded || !ready}<div class="sk" aria-busy="true" aria-label="Loading"><span class="nsk t"></span><span class="nsk card"></span><span class="nsk card"></span></div>
  {:else}<div class="nempty"><Icon name="briefcase" size={34} stroke={1.5} /><strong>{data.err ? 'Can’t open this record' : 'Not in the CRM'}</strong><p>{data.err || `${stem(baseName(path))} was moved or deleted, or has no CRM type anymore.`}</p>
    <div class="acts"><button type="button" class="btn sm press" onclick={() => onopen('crm:')}>To the CRM</button></div></div>{/if}
{:else}
  <article class="crm rec touch nview" bind:this={el} tabindex="-1" aria-label={r.title}>
    <button type="button" class="up" onclick={() => onopen('crm:')}><Icon name="chevron_left" size={14} />CRM</button>
    <div class="bar">
      <div class="h"><h1>{r.title}</h1><span class="hint">{info.label}</span></div>
      {#if r.kind === 'follow-up'}<button type="button" class="btn sm primary press" onclick={finish}><Icon name={isDone(r) ? 'undo' : 'check'} size={14} />{isDone(r) ? 'Reopen' : 'Finish'}</button>{/if}
      <button type="button" class="btn sm press" onclick={() => onopen(r.path)}><Icon name="note" size={14} />Open note</button>
    </div>
    {#if reach.length}<div class="reach">{#each reach as a (a.label)}<a class="btn sm press" href={a.href} target={a.out ? '_blank' : undefined} rel="noopener noreferrer"><Icon name={a.icon} size={14} />{a.label}</a>{/each}</div>{/if}

    <section class="box" aria-label="Fields">
      {#if edit}
        <form class="ed" onsubmit={saveEdit}>
          <CrmFields kind={r.kind} bind:values record={r} {now} />
          {#if err}<p class="err" role="alert">{err}</p>{/if}
          <div class="acts"><button type="button" class="btn sm ghost press" onclick={endEdit}>Cancel</button><button type="submit" class="btn sm primary press" disabled={busy}>Save</button></div>
        </form>
      {:else}
        <dl>
          {#each info.fields as f (f.name)}
            {@const v = prop(r, f.name)}
            <dt>{f.label}</dt>
            <dd>{#if linksIn(v).length}<LinkText value={v} from={r.path} />
              {:else if !cellText(v)}<span class="no">Not set</span>
              {:else if f.type === 'select' && text(v)}{@const h = chipHue(text(v), f.options)}<span class="nchip" class:n={h < 0} style:--h={h}>{text(v)}</span>
              {:else if f.type === 'date'}{fmtDate(typeof v === 'string' ? v.trim() : v)}
              {:else if f.type === 'number' && typeof v === 'number'}{fmtValue(v)}
              {:else}{cellText(v)}{/if}</dd>
          {/each}
        </dl>
        <button type="button" class="btn sm ghost press" id="crm-edit" onclick={startEdit}><Icon name="edit" size={14} />Edit</button>
      {/if}
    </section>

    {#if r.kind !== 'follow-up' || links?.followUps.length}
      <section aria-label="Follow-ups">
        <div class="sh"><h2 class="label">Follow-ups</h2>{#if r.kind !== 'follow-up'}<button type="button" class="btn sm ghost press" onclick={() => (form = 'follow-up')}><Icon name="plus" size={14} />Add a follow-up</button>{/if}</div>
        {#if links?.followUps.length}<ul>{#each links.followUps as x (x.path)}<CrmFollow r={x} {today} {onopen} about={false} />{/each}</ul>{:else}<p class="hint">None.</p>{/if}
      </section>
    {/if}

    {#if LOGGED.includes(r.kind)}
      <section aria-label="Contact log">
        <div class="sh"><h2 class="label">Contact log</h2>{#if !logging}<button type="button" class="btn sm ghost press" id="crm-log" onclick={() => (logging = true)}><Icon name="message" size={14} />Log a contact</button>{/if}</div>
        {#if logging}<CrmLog record={r} {today} onclose={logged} />{/if}
        {#if log.length}<ol>{#each log as c, i (i)}<li><time datetime={c.date}>{fmtDate(c.date)}</time><span>{c.text}</span></li>{/each}</ol>
        {:else if note}<p class="hint">Nothing logged yet.</p>{/if}
      </section>
    {/if}

    {#each SECTIONS as s (s.label)}
      <section aria-label={s.label}>
        <div class="sh"><h2 class="label">{s.label}</h2></div>
        <ul>{#each s.rows as x (x.path)}<li><button type="button" class="rl press" onclick={() => onopen(`crm:${x.path}`)}><Icon name={kindInfo(x.kind).icon} size={14} /><span>{x.title}</span><small>{meta(x)}</small></button></li>{/each}</ul>
      </section>
    {/each}

    {#if notes.length}
      <section aria-label="Notes">
        <div class="sh"><h2 class="label">Notes</h2></div>
        <ul>{#each notes as n (n.path)}<li><button type="button" class="rl press" onclick={() => onopen(n.path)}><Icon name="note" size={14} /><span>{n.title}</span><small>{day(prop(n, 'date')) ? fmtDate(day(prop(n, 'date'))) : fmtWhen(n.mtime)}</small></button></li>{/each}</ul>
      </section>
    {/if}
  </article>
  {#if form}<CrmForm kind={form} set={{ about, due: today }} onclose={(p) => { form = null; if (p) onchange(); }} />{/if}
{/if}

<style>
  .rec { display: grid; gap: 14px; min-width: 0; outline: none; align-content: start; }
  .up { justify-self: start; display: inline-flex; align-items: center; gap: 2px; margin-left: -4px; padding: 2px 6px 2px 2px; border-radius: 6px; color: var(--muted); font-size: 12.5px; }
  .up:hover { background: var(--raised); color: var(--text); }
  .bar { display: flex; flex-wrap: wrap; align-items: center; gap: 6px; margin-top: -8px; }
  .h { flex: 1 1 200px; min-width: 0; }
  h1 { font-size: 22px; font-weight: 660; letter-spacing: -.015em; overflow-wrap: anywhere; }
  .reach { display: flex; flex-wrap: wrap; gap: 6px; }
  .reach a { text-decoration: none; color: var(--text); }
  .box { display: flex; flex-wrap: wrap; align-items: flex-start; gap: 8px; padding: 12px 14px; border-radius: 14px; background: var(--surface); border: 1px solid var(--line); }
  dl { flex: 1 1 240px; min-width: 0; display: grid; grid-template-columns: minmax(90px, max-content) minmax(0, 1fr); gap: 7px 16px; margin: 0; font-size: 13.5px; }
  dt { color: var(--muted); }
  dd { display: flex; flex-wrap: wrap; gap: 4px; min-width: 0; margin: 0; overflow-wrap: anywhere; }
  .no { color: var(--faint); }
  .ed { flex: 1; min-width: 0; display: grid; gap: 9px; }
  .acts { display: flex; justify-content: flex-end; gap: 8px; }
  section { min-width: 0; }
  .sh { display: flex; align-items: center; justify-content: space-between; gap: 8px; min-height: 32px; margin-bottom: 4px; }
  ul, ol { list-style: none; margin: 0; padding: 0; display: grid; gap: 6px; }
  ul:has(.rl) { gap: 2px; }
  ol { margin-top: 6px; gap: 5px; font-size: 13.5px; }
  ol li { display: grid; grid-template-columns: 92px minmax(0, 1fr); gap: 10px; }
  ol time { color: var(--muted); }
  ol span { overflow-wrap: anywhere; }
  .rl { display: flex; align-items: center; gap: 8px; width: 100%; padding: 7px 8px; border-radius: 9px; color: var(--text); font-size: 13.5px; text-align: left; }
  .rl:hover { background: var(--surface); }
  .rl :global(svg) { color: var(--muted); flex: none; }
  .rl span { min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .rl small { margin-left: auto; color: var(--faint); white-space: nowrap; }
  .sk { display: grid; gap: 12px; }
  @media (pointer: coarse) {
    .up { min-height: 44px; padding-right: 12px; font-size: 14px; }
    .rl { min-height: 44px; font-size: 14.5px; }
    .sh { min-height: 44px; }
    dl { align-items: center; }
  }
</style>
