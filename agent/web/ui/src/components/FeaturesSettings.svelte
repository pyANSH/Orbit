<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Settings → Features (PROTOCOL 48.5): what Orbit does on this computer, from the list the phones share
  // (lib/shared/features.json), as its shown features (several of the agent's switches each) in a few friendly groups
  // (lib/featuregroups.ts). Two parts:
  //   Turned on: the features that are on, under their group's name, one row each (icon, name, line, switch, and the
  //     arrow to its page; the arrow's button covers the row). A feature that is only a switch (lib/featuregroups.ts
  //     NO_PAGE) has no arrow. A group of several has a quiet "Turn all off".
  //   Add a feature: the features that are off, as cards by group (icon, name, line, what turning it on involves) with
  //     "Turn on", and "Turn all on" for a group. A feature turned on from a card moves up with "Open its settings".
  // Off hides the feature everywhere here (its Settings rows, Home cards, Quick search commands, Home shortcuts,
  // tour scenes) and the agent stops it and refuses its requests; its settings are kept for when it comes back.
  // A feature that needs setting up first (a download, a microphone, Claude Code) opens its page or setup row instead
  // of only flipping the switch. Each switch is the same call (lib/features.svelte.ts switchShown), with an Undo.
  // Every feature keeps the element id "s-feature-<id>" (its row or its card), so search and deep links land on it.
  import { onMount, tick } from 'svelte';
  import { fade } from 'svelte/transition';
  import Icon from './Icon.svelte';
  import { featuresPage, hasPage, setsUp, shownNotes, turnAll, type GroupFeature } from '../lib/featuregroups';
  import { feats, loadFeatures, offNow, switchGroup, switchShown } from '../lib/features.svelte';
  import { featurePage } from '../lib/settings';
  import { host } from '../lib/session.svelte';
  import { reduced } from '../lib/ui.svelte';

  let { open }: { open: (to: string) => void } = $props();

  const off = $derived(offNow());
  const page = $derived(featuresPage(host.os, off));
  const onCount = $derived(page.on.reduce((n, g) => n + g.features.length, 0));
  const ms = (n: number) => (reduced() ? 0 : n);
  let fresh = $state(''), groupBusy = $state('');
  onMount(loadFeatures);

  // a card's "Turn on": the feature moves up to Turned on and offers its settings there. From the keyboard (a click
  // without a pointer) focus follows it, so it isn't lost with the card.
  async function add(f: GroupFeature, e: MouseEvent) {
    const keys = e.detail === 0;
    if (!(await switchShown(f, true, open))) return;
    fresh = f.id;
    await tick();
    const row = document.getElementById(`s-feature-${f.id}`);
    if (keys) row?.querySelector<HTMLElement>('.open, .switch')?.focus();
  }
  // a group's "Turn all on / off": from the keyboard, focus goes to the first feature where it is now
  async function all(name: string, t: { features: string[]; changes: { id: string }[] }, on: boolean, e: MouseEvent) {
    if (groupBusy) return;
    const keys = e.detail === 0;
    groupBusy = name;
    try { await switchGroup(name, t.changes.map((c) => c.id), on, t.features.length); } finally { groupBusy = ''; }
    await tick();
    if (keys) document.querySelector<HTMLElement>(`#s-feature-${t.features[0]} ${on ? '.switch' : '.add'}`)?.focus();
  }
  const busy = (f: GroupFeature) => !!feats.busy && f.parts.includes(feats.busy);
</script>

<p class="hint intro">Pick what Orbithread does on {host.here}. What you turn off is hidden and stops running, and its settings are kept for when you turn it back on.</p>

<section class="part" aria-labelledby="f-on">
  <h3 class="sh" id="f-on">Turned on{#if onCount}<span class="n">{onCount}</span>{/if}</h3>
  {#if !page.on.length}<p class="hint empty">Nothing is on yet. Add a feature below.</p>{/if}
  {#each page.on as g (g.id)}
    {@const t = turnAll(g, off, false)}
    <div class="gh">
      <h4 class="gn"><Icon name={g.icon} size={14} />{g.name}</h4>
      {#if t.features.length > 1}<button type="button" class="btn ghost sm quiet press" disabled={!!groupBusy} onclick={(e) => all(g.name, t, false, e)}>Turn all off</button>{/if}
    </div>
    <div class="group">
      {#each g.features as f (f.id)}
        {@const page = hasPage(f.id)}
        <div class="row fr" class:plain={!page} id="s-feature-{f.id}" in:fade={{ duration: ms(180) }}><Icon name={f.icon} /><span class="grow">{f.name}<small>{f.line}</small>
            {#if fresh === f.id && page}<button type="button" class="open" onclick={() => open(featurePage(f.id))}>Open its settings<Icon name="arrow_right" size={13} /></button>{/if}</span>
          <button type="button" class="switch" role="switch" aria-checked="true" aria-label={f.name} disabled={busy(f)} onclick={() => switchShown(f, false, open)}></button>
          {#if page}<button type="button" class="go" aria-label={`${f.name} settings`} title={`${f.name} settings`} onclick={() => open(featurePage(f.id))}><Icon name="chevron_right" size={16} /></button>{/if}</div>
      {/each}
    </div>
  {/each}
</section>

<section class="part" aria-labelledby="f-add">
  <h3 class="sh" id="f-add">Add a feature</h3>
  {#if !page.add.length}<p class="hint empty">Everything is on.</p>{/if}
  {#each page.add as g (g.id)}
    {@const t = turnAll(g, off, true)}
    <div class="ag">
      <div class="agh">
        <span class="gt" aria-hidden="true"><Icon name={g.icon} size={18} /></span>
        <div class="grow"><h4>{g.name}</h4><small>{g.line}</small></div>
        {#if t.features.length > 1}<button type="button" class="btn ghost sm quiet press" disabled={!!groupBusy} onclick={(e) => all(g.name, t, true, e)}>Turn all on</button>{/if}
      </div>
      <ul class="cards" aria-label={g.name}>
        {#each g.features as f (f.id)}
          {@const notes = shownNotes(f, host.os)}
          {@const verb = setsUp(f) ? 'Set up' : 'Turn on'}
          <li class="card" id="s-feature-{f.id}" in:fade={{ duration: ms(180) }}>
            <span class="ft" aria-hidden="true"><Icon name={f.icon} size={18} /></span>
            <b class="cn">{f.name}</b><small class="cl">{f.line}</small>
            {#if notes.length}<ul class="notes" aria-label="Good to know">{#each notes as n (n)}<li>{n}</li>{/each}</ul>{/if}
            <button type="button" class="btn sm live press add" aria-label={`${verb} ${f.name}`} disabled={busy(f)}
              onclick={(e) => add(f, e)}><Icon name={setsUp(f) ? 'arrow_right' : 'plus'} size={14} />{verb}</button>
          </li>
        {/each}
      </ul>
    </div>
  {/each}
</section>

<style>
  .intro { margin: 0 0 16px; }
  .part + .part { margin-top: 28px; }
  .sh { display: flex; align-items: center; gap: 8px; font-size: var(--fs-label); font-weight: 600; margin: 0 0 10px; }
  .n { font-size: 11px; font-weight: 600; min-width: 20px; padding: 1px 7px; border-radius: var(--r-chip); background: var(--raised); color: var(--muted); text-align: center; }
  .empty { margin: 0 0 4px; }
  /* Turned on: a group's name over its rows */
  .gh { display: flex; align-items: center; gap: 8px; min-height: 32px; margin: 14px 2px 6px; }
  .sh + .gh { margin-top: 0; }
  .gn { flex: 1; display: flex; align-items: center; gap: 6px; font-size: var(--fs-meta); font-weight: 500; color: var(--muted); letter-spacing: .02em; }
  .quiet { color: var(--muted); font-weight: 500; }
  .quiet:hover:not(:disabled) { color: var(--text); }
  /* the whole row opens the page: the arrow's button reaches over it, the switch sits on top */
  .fr { position: relative; }
  .fr:not(.plain):hover { background: var(--raised); }
  .fr .switch, .open { position: relative; z-index: 1; }
  .fr > :global(.icon) { color: var(--live); flex: none; }
  .go { display: grid; place-items: center; width: 24px; height: 32px; margin-right: -6px; color: var(--muted); flex: none; border-radius: 8px; }
  .go::after { content: ''; position: absolute; inset: 0; }
  .fr:hover .go { color: var(--text); }
  .go:focus-visible { outline: none; }
  .fr:has(.go:focus-visible) { outline: 2px solid var(--live); outline-offset: -2px; border-radius: var(--r-card); }
  .open { display: inline-flex; align-items: center; gap: 4px; margin-top: 4px; padding: 2px 0; font-size: var(--fs-meta); font-weight: 500; color: var(--live); }
  .open:hover { text-decoration: underline; }
  /* Add a feature: a group's heading, then its cards */
  .ag + .ag { margin-top: 20px; }
  .agh { display: flex; align-items: center; gap: 12px; margin: 0 0 10px; }
  .agh .grow { flex: 1; min-width: 0; }
  .agh h4 { font-size: var(--fs-body); font-weight: 600; }
  .agh small { display: block; color: var(--muted); font-size: var(--fs-meta); line-height: 1.4; }
  .gt { display: grid; place-items: center; width: 36px; height: 36px; border-radius: 10px; flex: none;
    background: color-mix(in srgb, var(--live) 14%, var(--raised)); color: var(--live); }
  .cards { list-style: none; margin: 0; padding: 0; display: grid; gap: 10px; grid-template-columns: repeat(auto-fill, minmax(232px, 1fr)); }
  /* a card: icon and name, the line under both, what it involves, Turn on at the bottom; in a narrow list it's a row
     (icon, words, Turn on beside them) so the list stays short */
  .ag { container-type: inline-size; }
  .card {
    display: grid; grid-template-columns: 36px 1fr; grid-template-rows: auto auto 1fr auto; align-items: center; column-gap: 12px; row-gap: 8px;
    grid-template-areas: 'icon name' 'line line' 'notes notes' 'add add';
    padding: 14px; border-radius: var(--r-card); background: var(--surface); border: 1px solid var(--line);
    transition: border-color var(--dur-snappy) ease-out;
  }
  .card:hover, .card:focus-within { border-color: color-mix(in srgb, var(--live) 40%, var(--line)); }
  .ft { grid-area: icon; display: grid; place-items: center; width: 36px; height: 36px; border-radius: 10px; background: color-mix(in srgb, var(--text) 7%, transparent); color: var(--text); }
  .cn { grid-area: name; font-weight: 600; min-width: 0; }
  .cl { grid-area: line; align-self: start; color: var(--muted); font-size: var(--fs-meta); line-height: 1.4; }
  .notes { grid-area: notes; align-self: start; list-style: none; margin: 0; padding: 0; display: flex; flex-wrap: wrap; gap: 6px; }
  .notes li { font-size: 11.5px; line-height: 1.3; padding: 3px 8px; border-radius: var(--r-chip); background: var(--raised); color: var(--muted); }
  .add { grid-area: add; justify-self: start; align-self: end; }
  .add:hover:not(:disabled) { background: color-mix(in srgb, var(--live) 26%, var(--raised)); }
  @container (max-width: 520px) {
    .cards { grid-template-columns: 1fr; gap: 8px; }
    .card { grid-template-columns: 36px 1fr auto; grid-template-rows: auto auto auto; row-gap: 3px; padding: 12px 12px 12px 14px;
      grid-template-areas: 'icon name add' 'icon line add' 'icon notes add'; }
    .ft { align-self: start; margin-top: 2px; }
    .notes { margin-top: 5px; }
    .add { align-self: center; justify-self: end; }
  }
</style>
