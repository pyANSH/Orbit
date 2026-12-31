<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  const heading = $props.id();
  // Home's "Needs you": what the glance didn't make its headline but still needs you (lib/glance.ts), each with
  // its buttons. Nothing does: no section.
  import Icon from '../Icon.svelte';
  import type { GlanceItem } from '../../lib/glance';
  import { runGlanceAct } from '../../lib/glanceact.svelte';

  let { items }: { items: GlanceItem[] } = $props();
</script>

{#if items.length}
  <section class="nd" aria-labelledby={heading}>
    <h2 id={heading} class="label">Needs you</h2>
    <ul>
      {#each items as n (n.key)}
        <li class="t-{n.tone}">
          <span class="ic" aria-hidden="true"><Icon name={n.icon} size={16} /></span>
          <div class="tx">
            <p class="s"><b>{n.lead}</b>{#if n.rest}{' '}{n.rest}{/if}</p>
            {#if n.detail}<p class="d">{n.detail}</p>{/if}
            {#if n.acts.length}
              <div class="acts">{#each n.acts as a (a.id)}<button type="button" class="btn sm press" onclick={() => runGlanceAct(a)}><Icon name={a.icon} size={14} />{a.label}</button>{/each}</div>
            {/if}
          </div>
        </li>
      {/each}
    </ul>
  </section>
{/if}

<style>
  .nd { min-width: 0; container-type: inline-size; scroll-margin-top: 16px; }
  h2 { margin-bottom: 8px; }
  ul { list-style: none; padding: 0; }
  li { --tone: var(--warn); display: flex; gap: 12px; padding: 10px 0; min-width: 0; border-top: 1px solid var(--line); }
  .t-urgent { --tone: var(--tint, var(--live)); }
  .t-bad { --tone: var(--bad); }
  .t-quiet, .t-info, .t-good { --tone: var(--muted); }
  .ic { display: grid; place-items: center; width: 26px; height: 26px; border-radius: 8px; flex: none; color: var(--tone); background: color-mix(in srgb, var(--tone) 14%, transparent); }
  .tx { display: flex; flex-wrap: wrap; align-items: center; gap: 2px 12px; min-width: 0; flex: 1; }
  .s { flex: 1 1 16em; font-size: var(--fs-body); color: var(--muted); line-height: 1.35; overflow-wrap: anywhere; }
  .s b { font-weight: 600; color: var(--text); }
  .d { font-size: var(--fs-meta); color: var(--muted); overflow-wrap: anywhere; }
  .acts { display: flex; flex-wrap: wrap; gap: 6px; }
  .acts .btn { background: color-mix(in srgb, var(--text) 8%, transparent); }
  .acts .btn:hover { background: color-mix(in srgb, var(--text) 13%, transparent); }
</style>
