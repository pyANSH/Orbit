<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // One device's permissions, a row each: with onset they're set here (Settings → Permissions, a PC's page); with onask
  // the other PC decides, and this one can only ask it (lib/access.ts).
  import Icon from './Icon.svelte';
  import { canAsk } from '../lib/access';
  import { DECISIONS, DECISION_TEXT, type Decision, type PermRow } from '../lib/perms';

  let { rows, name, pc, onset, onask, asking = '', mark = '' }: { rows: PermRow[]; name: string; pc: boolean; onset?: (perm: string, d: Decision) => void; onask?: (perm: string) => void; asking?: string; mark?: string } = $props();
  const SAYS: Record<string, string> = { allow: 'Allowed', ask: 'Asks', deny: 'Not allowed' };
</script>

<ul class="perms">
  {#each rows as r, k (r.name)}
    {#if r.other && !rows[k - 1]?.other}<li class="sep">Rarely needed for {pc ? 'a PC' : 'a phone'}</li>{/if}
    <li class="pm" class:other={r.other} class:mark={mark === r.name} data-perm={r.name}>
      <span class="ic"><Icon name={r.text.icon} size={15} /></span>
      <span class="grow"><b>{r.text.label}</b>{#if r.text.hint}<small>{r.text.hint}</small>{/if}{#if asking === r.name}<small class="wait" role="status">Answer it on {name} now.</small>{/if}</span>
      {#if onset}
        <div class="seg sm" role="group" aria-label={`${r.text.label} for ${name}`}>
          {#each DECISIONS as d (d)}
            <button type="button" class={d} aria-pressed={r.value === d} onclick={() => { if (r.value !== d) onset(r.name, d); }}>{DECISION_TEXT[d]}</button>
          {/each}
        </div>
      {:else}
        <span class="says {r.value}">{SAYS[r.value] ?? 'Not set'}</span>
        {#if onask && canAsk(r)}
          <button type="button" class="btn sm press" disabled={!!asking} aria-busy={asking === r.name} aria-label={`Ask ${name} to allow: ${r.text.label}`} onclick={() => onask(r.name)}>{#if asking === r.name}<span class="spin"></span>{/if}Ask {name} to allow</button>
        {/if}
      {/if}
    </li>
  {/each}
</ul>

<style>
  .perms { list-style: none; padding: 0; margin: 0; display: grid; }
  .pm b { font-weight: 500; display: block; }
  .pm { display: flex; align-items: center; flex-wrap: wrap; gap: 6px 10px; padding: 8px 0; }
  .pm + .pm { border-top: 1px solid var(--line); }
  .pm .grow { flex: 1 1 160px; min-width: 0; }
  .pm small { display: block; color: var(--muted); font-size: var(--fs-meta); line-height: 1.35; }
  .pm small.wait { color: var(--warn); }
  .pm.other { opacity: .7; }
  .pm.mark { scroll-margin: 80px; border-radius: 10px; box-shadow: 0 0 0 2px var(--live); padding-inline: 8px; }
  .sep { padding: 10px 0 2px; font-size: 11.5px; font-weight: 600; color: var(--faint); letter-spacing: .02em; }
  .ic { flex: none; display: grid; place-items: center; width: 28px; height: 28px; border-radius: 9px; background: var(--raised); color: var(--muted); }
  .says { font-size: 12px; font-weight: 600; color: var(--muted); }
  .says.allow { color: var(--live); }
  .says.deny { color: var(--danger); }
  .seg.sm > button { min-height: 26px; padding: 0 9px; font-size: 12px; }
  .seg > button.allow[aria-pressed='true'] { color: var(--live); }
  .seg > button.deny[aria-pressed='true'] { color: var(--danger); }
</style>
