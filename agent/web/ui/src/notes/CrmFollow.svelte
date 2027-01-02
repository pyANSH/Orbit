<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // One follow-up in a list: what to do, when, what it is about; Finish (or Reopen) and Move to another day. Afterwards
  // the focus is on the moved row, or on the one that took the place of a finished row.
  import { tick } from 'svelte';
  import Icon from '../components/Icon.svelte';
  import LinkText from './LinkText.svelte';
  import Menu, { type MenuItem } from './Menu.svelte';
  import { addDays } from '../lib/bases';
  import { day, isDone, linksIn, movedDue, prop, text, type CrmRecord } from '../lib/crm';
  import { fmtDate } from '../lib/notes.svelte';
  import { toast } from '../lib/ui.svelte';
  import { data } from './crmdata.svelte';

  let { r, today, about = true, onopen }: { r: CrmRecord; today: string; about?: boolean; onopen: (p: string) => void } = $props();
  let menu = $state(false), pick = $state<string | null>(null), el = $state<HTMLElement>();
  const due = $derived(day(prop(r, 'due'))), done = $derived(isDone(r)), late = $derived(!done && !!due && due < today);
  const MOVES: MenuItem[] = [{ id: '0', label: 'Today', icon: 'calendar' }, { id: '1', label: 'Tomorrow', icon: 'calendar' }, { id: '7', label: 'Next week', icon: 'calendar' }, { id: 'pick', label: 'Pick a date…', icon: 'edit', sep: true }];
  const undo = (path: string, props: Record<string, string | null>) => ({ until: Date.now() + 8000, run: () => data.save(path, props) });
  const row = (p: string | undefined) => (p ? document.querySelector<HTMLElement>(`[data-fu="${CSS.escape(p)}"] .t`) : null);

  async function finish() {
    const rec = r, before = text(prop(rec, 'status')) || null, rows = [...document.querySelectorAll<HTMLElement>('[data-fu]')], i = rows.indexOf(el!);
    const next = (rows[i + 1] ?? rows[i - 1])?.dataset.fu, page = el?.closest<HTMLElement>('.crm'), to = done ? 'open' : 'done';
    const saved = data.set(rec, { status: to });
    await tick();
    if (!el?.isConnected) (row(next) ?? page)?.focus({ preventScroll: true });
    if (await saved) toast(to === 'done' ? `Finished “${rec.title}”` : `“${rec.title}” is open again`, { undo: undo(rec.path, { status: before }) });
  }
  async function move(to: string) {
    const before = text(prop(r, 'due')) || null, next = movedDue(prop(r, 'due'), to), rec = r;
    pick = null;
    if (next === before) return;
    const saved = data.set(rec, { due: next });
    await tick();
    row(rec.path)?.focus();
    if (await saved) toast(`Moved “${rec.title}” to ${fmtDate(next)}`, { undo: undo(rec.path, { due: before }) });
  }
  const moveTo = (id: string) => { if (id === 'pick') pick = due || today; else move(addDays(today, Number(id))); };
  const focus = (x: HTMLInputElement) => x.focus();
</script>

<li class="fu" class:done data-fu={r.path} bind:this={el}>
  <div class="m">
    <button type="button" class="t" onclick={() => onopen(`crm:${r.path}`)}>{r.title}</button>
    <span class="s"><span class:late>{due ? fmtDate(text(prop(r, 'due')).replace(' ', 'T')) : 'No date'}</span>{#if about && linksIn(prop(r, 'about')).length}<LinkText value={prop(r, 'about')} from={r.path} />{/if}</span>
  </div>
  <button type="button" class="btn sm press" onclick={finish} aria-label={`${done ? 'Reopen' : 'Finish'} ${r.title}`}><Icon name={done ? 'undo' : 'check'} size={14} />{done ? 'Reopen' : 'Finish'}</button>
  {#if !done}
    <div class="mw">
      <button type="button" class="btn sm ghost press" onclick={() => (menu = !menu)} aria-label={`Move ${r.title}`} aria-haspopup="menu" aria-expanded={menu}><Icon name="clock" size={14} />Move</button>
      {#if menu}<Menu label={`Move ${r.title} to`} items={MOVES} onpick={moveTo} onclose={() => (menu = false)} />{/if}
    </div>
  {/if}
  {#if pick !== null}
    <form class="pk" onsubmit={(e) => { e.preventDefault(); if (pick) move(pick); }}>
      <input class="input" type="date" use:focus bind:value={pick} aria-label={`New day for ${r.title}`} onkeydown={(e) => { if (e.key === 'Escape') { e.preventDefault(); e.stopPropagation(); pick = null; row(r.path)?.focus(); } }} />
      <button type="submit" class="btn sm primary press" disabled={!pick}>Move</button><button type="button" class="btn sm ghost press" onclick={() => (pick = null)}>Cancel</button>
    </form>
  {/if}
</li>

<style>
  .fu { display: flex; flex-wrap: wrap; align-items: center; gap: 4px 6px; padding: 8px 8px 8px 12px; border-radius: 12px; background: var(--surface); border: 1px solid var(--line); }
  .m { flex: 1 1 130px; min-width: 0; display: grid; gap: 2px; }
  .t { justify-self: start; max-width: 100%; text-align: left; font-weight: 550; color: var(--text); overflow-wrap: anywhere; border-radius: 5px; }
  .t:hover { text-decoration: underline; text-decoration-color: var(--faint); text-underline-offset: 3px; }
  .s { display: flex; flex-wrap: wrap; gap: 2px 8px; min-width: 0; color: var(--muted); font-size: 12.5px; }
  .late { color: var(--danger); }
  .done .t { color: var(--muted); font-weight: 450; }
  .mw { position: relative; }
  .pk { flex-basis: 100%; display: flex; flex-wrap: wrap; gap: 6px; }
  .pk .input { width: 150px; min-height: 32px; height: 32px; padding: 0 9px; font-size: 13px; border-radius: 9px; }
  @media (pointer: coarse) {
    .fu { padding-block: 4px; }
    .t { justify-self: stretch; min-height: 44px; }
    .s { align-items: center; padding-bottom: 6px; }
    .pk { padding-bottom: 6px; }
    .pk .input { flex: 1 1 150px; }
  }
  @media (pointer: coarse) and (max-width: 480px) { .m { flex-basis: 100%; } .fu { padding-bottom: 8px; } .fu > .btn, .mw, .mw > .btn { flex: 1; } .mw { display: flex; } }
</style>
