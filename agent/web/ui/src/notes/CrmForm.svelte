<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // New person, company, deal, project or follow-up: a name, the kind's fields and a note. It becomes a note in the
  // kind's folder, under a free name. set: values to start with.
  import { untrack } from 'svelte';
  import CrmDialog from './CrmDialog.svelte';
  import CrmFields from './CrmFields.svelte';
  import { kindInfo, type Kind } from '../lib/crm';
  import { toast } from '../lib/ui.svelte';
  import { data } from './crmdata.svelte';

  let { kind, set = {}, onclose }: { kind: Kind; set?: Record<string, string>; onclose: (path?: string) => void } = $props();
  const info = $derived(kindInfo(kind));
  let title = $state(''), body = $state(''), busy = $state(false), err = $state('');
  let values = $state<Record<string, string>>(untrack(() => Object.fromEntries(kindInfo(kind).fields.map((f) => [f.name, set[f.name] ?? f.default ?? '']))));

  async function save(e: Event) {
    e.preventDefault();
    if (busy) return;
    if (!title.trim()) { err = kind === 'follow-up' ? 'Say what to do' : 'Give it a name'; return; }
    busy = true; err = '';
    try {
      const n = await data.create(kind, title, await data.propsOf(kind, values), body);
      toast(`Added “${n.title}”`);
      onclose(n.path);
    } catch (er) { err = (er as Error).message; } finally { busy = false; }
  }
</script>

<CrmDialog title={`New ${info.label.toLowerCase()}`} {onclose}>
  <form onsubmit={save}>
    <label class="t"><span>{kind === 'follow-up' ? 'What to do' : 'Name'}</span><input class="input" data-first bind:value={title} autocomplete="off" /></label>
    <CrmFields {kind} bind:values skip={['last_contact']} />
    <label class="t"><span>Note</span><textarea class="input" rows="2" bind:value={body}></textarea></label>
    {#if err}<p class="err" role="alert">{err}</p>{/if}
    <div class="acts"><button type="button" class="btn sm ghost press" onclick={() => onclose()}>Cancel</button><button type="submit" class="btn sm primary press" disabled={busy}>Add</button></div>
  </form>
</CrmDialog>

<style>
  form { display: grid; gap: 9px; }
  .t { display: grid; grid-template-columns: 112px minmax(0, 1fr); gap: 4px 10px; align-items: center; font-size: 13px; color: var(--muted); }
  @media (max-width: 420px) { .t { grid-template-columns: minmax(0, 1fr); } }
  .acts { display: flex; justify-content: flex-end; gap: 8px; margin-top: 4px; }
  @media (pointer: coarse) { .acts { position: sticky; bottom: -18px; margin-bottom: -18px; padding: 8px 0 18px; background: var(--surface); } }
</style>
