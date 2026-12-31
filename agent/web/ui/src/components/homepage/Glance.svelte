<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  const heading = $props.id();
  // The “Right now” widget: one sentence chosen from the state (lib/glance.ts: what needs you first, else what is
  // worth knowing, else who is online), its buttons, and the other things worth knowing as small lines. Three
  // styles: a panel (title), a large greeting (greeting), one line (compact).
  import { fly } from 'svelte/transition';
  import Icon from '../Icon.svelte';
  import { greeting, type Glance } from '../../lib/glance';
  import { runGlanceAct } from '../../lib/glanceact.svelte';
  import { reduced } from '../../lib/ui.svelte';

  let { g, style = 'title', hour, needsShown = true }: { g: Glance; style?: string; hour: number; needsShown?: boolean } = $props(); // needsShown: Needs you is on the page (else the count is only a line)

  const head = $derived(g.head);
  const more = $derived(g.needs.length);
  const ms = (n: number) => (reduced() ? 0 : n);
  const toNeeds = () => document.querySelector('[data-type=ask]')?.scrollIntoView({ behavior: reduced() ? 'auto' : 'smooth', block: 'center' });
</script>

<section class="gl" aria-labelledby={heading}>
 <div class="s-{style}">
  <div class="say">
    {#key head.key}
      <div class="swap" in:fly={{ y: 6, duration: ms(260) }}>
        {#if style === 'compact'}
          <h2 id={heading}><span class="lead">{head.lead}</span>{#if head.rest}{' '}<span class="rest">{head.rest}</span>{/if}{#if head.detail}<span class="dt">{head.detail}</span>{/if}</h2>
        {:else}
          {#if style === 'greeting' || head.label}<p class="eye">
            {#if style === 'greeting'}<span class="hi">{greeting(hour)}</span>{/if}
            {#if head.label}<span class="kind">{head.label}</span>{/if}
          </p>{/if}
            <h2 id={heading}><span class="lead">{head.lead}</span>{#if head.rest}{' '}<span class="rest">{head.rest}</span>{/if}</h2>
            {#if head.detail}<p class="detail">{head.detail}</p>{/if}
        {/if}
        {#if head.acts.length}
          <div class="acts">
            {#each head.acts as a, i (a.id)}
              <button type="button" class="btn press" class:sm={style === 'compact'} class:primary={i === 0 && style !== 'compact'} onclick={() => runGlanceAct(a)}><Icon name={a.icon} size={15} />{a.label}</button>
            {/each}
          </div>
        {/if}
      </div>
    {/key}
    {#if style !== 'compact' && (g.notes.length || more)}
      <ul class="notes" aria-label="Also">
        {#if more}
          <li><button type="button" class="note warn press" onclick={toNeeds} disabled={!needsShown}><Icon name="alert" size={14} /><span>{more === 1 ? '1 more thing needs you' : `${more} more things need you`}</span></button></li>
        {/if}
        {#each g.notes as n (n.key)}
          <li><button type="button" class="note press" class:warn={n.tone === 'warn'} onclick={() => n.acts[0] && runGlanceAct(n.acts[0])} disabled={!n.acts.length} title={n.detail || undefined}>
            <Icon name={n.icon} size={14} /><span><b>{n.lead}</b>{#if n.rest}{' '}{n.rest}{/if}</span>
          </button></li>
        {/each}
      </ul>
    {/if}
  </div>
 </div>
</section>

<style>
  .gl { container-type: inline-size; min-width: 0; scroll-margin-top: 16px; }
  .say { min-width: 0; display: grid; gap: 14px; }
  .swap { display: grid; gap: 8px; min-width: 0; }
  .eye { display: flex; flex-wrap: wrap; align-items: center; gap: 4px 12px; font-size: var(--fs-meta); font-weight: 600; letter-spacing: .01em; color: var(--muted); min-height: 18px; }
  h2 { font-size: clamp(22px, 4.4cqi, 34px); font-weight: 600; line-height: 1.12; letter-spacing: -.022em; text-wrap: balance; overflow-wrap: anywhere; max-width: 22em; }
  .lead { color: var(--text); }
  .rest { color: var(--muted); }
  .detail { color: var(--muted); font-size: var(--fs-body); max-width: 60ch; overflow-wrap: anywhere; }
  .acts { display: flex; flex-wrap: wrap; gap: 8px; margin-top: 6px; }
  .acts .btn:not(.primary) { background: color-mix(in srgb, var(--text) 7%, transparent); }
  .acts .btn:not(.primary):hover { background: color-mix(in srgb, var(--text) 12%, transparent); }
  .notes { list-style: none; padding: 0; display: flex; flex-wrap: wrap; gap: 6px 8px; }
  .note {
    display: inline-flex; align-items: flex-start; gap: 7px; max-width: 100%; padding: 6px 11px 6px 9px; border-radius: 12px; text-align: left;
    font-size: 13px; line-height: 1.3; color: var(--muted); background: color-mix(in srgb, var(--text) 5%, transparent); border: 1px solid color-mix(in srgb, var(--text) 6%, transparent);
  }
  .note :global(.icon) { margin-top: 2px; flex: none; }
  .note span { min-width: 0; overflow-wrap: anywhere; }
  .note b { font-weight: 500; color: var(--text); }
  .note:hover:not(:disabled) { background: color-mix(in srgb, var(--text) 9%, transparent); color: var(--text); }
  .note.warn :global(.icon) { color: var(--warn); }
  /* Large: the greeting and a sentence with room around it */
  .s-greeting h2 { font-size: clamp(26px, 5.6cqi, 52px); line-height: 1.06; letter-spacing: -.03em; max-width: 18em; }
  .s-greeting .hi { font-size: var(--fs-body); font-weight: 500; color: var(--muted); }
  .s-greeting .detail { font-size: var(--fs-label); }
  @container (min-width: 720px) { .s-greeting .swap { gap: 12px; } }

  /* One line: the sentence, its detail and its buttons in a row */
  .s-compact .say { gap: 0; }
  .s-compact .swap { display: flex; flex-wrap: wrap; align-items: center; gap: 6px 14px; }
  .s-compact h2 { display: flex; flex-wrap: wrap; align-items: baseline; gap: 0 6px; font-size: var(--fs-label); letter-spacing: -.005em; line-height: 1.35; max-width: none; flex: 1 1 16em; }
  .s-compact .dt { font-weight: 400; font-size: 13px; color: var(--faint); margin-left: 6px; }
  .s-compact .acts { margin: 0; }
</style>
