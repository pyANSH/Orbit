<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Today's Morning card on top of the Inbox (docs/PROTOCOL.md 63): what agents finished in the quiet hours, what
  // failed and what waits. Each line opens its message, or the chat of a session that left none. Showing it counts as
  // seen, so it leaves the island and the phones; the X puts it away.
  import { onMount } from 'svelte';
  import { slide } from 'svelte/transition';
  import Icon from './Icon.svelte';
  import { MORNING_KINDS, agents, closeMorning, loadMorning, morning, openMorningLine, when } from '../lib/agentmsg.svelte';
  let { compact = false }: {compact?: boolean} = $props();
  import { openSheet, reduced, toast } from '../lib/ui.svelte';

  onMount(() => { loadMorning(); });
  const run = (p: Promise<unknown>) => p.catch((e) => toast((e as Error).message, { error: true }));
</script>

{#if morning.v && compact}
  <div class="brief">
    <button type="button" class="summary" onclick={() => openSheet('inbox')}>{morning.v.title}</button>
    <button type="button" class="ib sm" onclick={() => run(closeMorning())} aria-label="Put the Morning card away"><Icon name="close" size={14}/></button>
  </div>
{:else if morning.v}
  <section class="mc" aria-labelledby="mc-h" transition:slide={{ duration: reduced() ? 0 : 200 }}>
    <header><h3 id="mc-h">{morning.v.title}</h3>
      <button type="button" class="ib sm press" onclick={() => run(closeMorning())} aria-label="Put the Morning card away" title="Put away"><Icon name="close" size={14} /></button></header>
    <ul>
      {#each morning.v.lines as l (l.id || l.session)}
        {@const k = MORNING_KINDS[l.kind]}
        <li>
          {#snippet text()}
            <span class="ic {k.tone}"><Icon name={k.icon} size={15} /></span>
            <span class="tx"><b>{l.title}</b><small>{k.label} · {l.agent}{l.project ? ` · ${l.project}` : ''} · {when(l.at, agents.now)}</small></span>
          {/snippet}
          {#if l.id || l.open}<button type="button" class="ln press" onclick={() => run(openMorningLine(l).then((t) => t && toast(t)))}>{@render text()}</button>
          {:else}<div class="ln">{@render text()}</div>{/if}
        </li>
      {/each}
    </ul>
  </section>
{/if}

<style>
  .brief { display: flex; align-items: center; min-width: 0; flex: 1 1 235px; gap: 8px; }
  .summary { font-size: 13px; white-space: nowrap; text-overflow: ellipsis; overflow: hidden; }
  .summary:hover { text-decoration: underline; }
  .mc { flex: none; margin: 0 12px 10px; padding: 8px 6px 6px; border-radius: 14px; background: var(--raised); max-height: 45%; overflow: auto; scrollbar-width: thin; }
  header { display: flex; align-items: center; gap: 6px; padding: 0 0 4px 8px; }
  h3 { flex: 1; min-width: 0; font-size: 13.5px; font-weight: 600; overflow-wrap: anywhere; }
  ul { list-style: none; padding: 0; margin: 0; display: grid; }
  .ln { display: flex; align-items: center; gap: 10px; width: 100%; padding: 7px 8px; border-radius: 10px; color: var(--text); text-align: left; }
  button.ln:hover { background: var(--raised-hover); }
  .ic { flex: none; display: grid; color: var(--muted); }
  .ic.wait { color: var(--warn); } .ic.error { color: var(--danger); } .ic.ok { color: var(--ok); }
  .tx { flex: 1; min-width: 0; display: grid; gap: 1px; }
  .tx b, .tx small { overflow: hidden; white-space: nowrap; text-overflow: ellipsis; }
  .tx b { font-size: 13px; font-weight: 500; }
  .tx small { font-size: 11.5px; color: var(--muted); }
</style>
