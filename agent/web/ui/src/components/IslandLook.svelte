<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<!-- The island's look (docs/SYNC.md 2f): a live preview, then its choices in three groups (At rest, Open, Colour),
     each a row of small previews drawn from the agent's own geometry and colours (GET /api/island/look), and
     "Try it", which puts a sample card on this PC's island. Lives in Settings → Island. -->
<script lang="ts">
  import { onMount, type Snippet } from 'svelte';
  import { api } from '../lib/api';
  import { ACCENT_RE, choicesOf, lookCache, lookOf, lookPatch, openScene, restScene, shapePath, withChoice, type Look, type LookChoices, type LookKey, type Scene } from '../lib/islandlook';
  import { ISLAND_STYLES, stylePatch, styleOf } from '../lib/islandstyles';
  import { OPENINGS, WIDTHS } from '../lib/sync';
  import { PALETTES } from '../lib/theme.svelte';
  import { toast } from '../lib/ui.svelte';
  import type { Island } from '../lib/types';

  let { isl, mac, win, set, ring }: { isl: Island; mac: boolean; win: boolean; set: (patch: Record<string, unknown>, msg?: string) => void; ring?: Snippet } = $props();

  let choices = $state<LookChoices | null>(lookCache.choices); // the last served, at once (lib/islandlook.ts)
  let failed = $state(false);
  let trying = $state(false);
  let dark = $state(true);
  const uid = Math.random().toString(36).slice(2, 8); // this instance's gradient ids

  onMount(() => {
    const mq = window.matchMedia('(prefers-color-scheme: dark)');
    const sync = () => (dark = document.documentElement.dataset.theme ? document.documentElement.dataset.theme === 'dark' : mq.matches);
    sync();
    mq.addEventListener('change', sync);
    api('/api/island/look').then((r) => ((choices = lookCache.choices = choicesOf(r)), (failed = !choices)), () => (failed = !choices));
    return () => mq.removeEventListener('change', sync);
  });

  const look = $derived(lookOf(isl));
  const style = $derived(styleOf(look)); // '' = Custom (lib/islandstyles.ts)

  function pickStyle(i: number) {
    const s = ISLAND_STYLES[i];
    if (style !== s.id) set(stylePatch(s), `Island style: ${s.name}`);
  }
  function styleKey(e: KeyboardEvent, i: number) {
    const n = ISLAND_STYLES.length;
    const j = e.key === 'ArrowRight' || e.key === 'ArrowDown' ? (i + 1) % n : e.key === 'ArrowLeft' || e.key === 'ArrowUp' ? (i - 1 + n) % n
      : e.key === 'Home' ? 0 : e.key === 'End' ? n - 1 : -1;
    if (j < 0) return;
    e.preventDefault();
    pickStyle(j);
    ((e.currentTarget as HTMLElement).parentElement?.children[j] as HTMLElement | undefined)?.focus();
  }
  const nameOf = (k: LookKey, id: string) => {
    const list = !choices ? [] : k === 'tiles' ? choices.shortcutStyle : (choices[k as keyof LookChoices] as { id: string; name: string }[]);
    return list.find((o) => o.id === id)?.name ?? id;
  };

  function pick(k: LookKey, v: string | boolean, name: string) {
    if (look[k] === v) return;
    set(lookPatch(k, v), `Island ${label[k]}: ${name}`);
  }
  const label: Record<LookKey, string> = { rest: 'shape', player: 'layout', shortcutsAt: 'shortcuts', tiles: 'shortcuts', background: 'background',
    outline: 'outline', corners: 'corners', accent: 'accent' };

  function onkey(e: KeyboardEvent, k: LookKey, ids: (string | boolean)[], i: number, names: string[]) {
    const n = ids.length;
    const j = e.key === 'ArrowRight' || e.key === 'ArrowDown' ? (i + 1) % n : e.key === 'ArrowLeft' || e.key === 'ArrowUp' ? (i - 1 + n) % n
      : e.key === 'Home' ? 0 : e.key === 'End' ? n - 1 : -1;
    if (j < 0) return;
    e.preventDefault();
    pick(k, ids[j], names[j]);
    ((e.currentTarget as HTMLElement).parentElement?.children[j] as HTMLElement | undefined)?.focus();
  }

  let custom = $state('');
  $effect(() => { custom = isl.accent || '#7c3aed'; });
  const swatches = PALETTES.filter((p) => p.color);
  const ANSWER_STAYS: [Island['answerStay'], string][] = [['read', 'As long as they take to read'], ['closed', 'Until I close them']];

  async function tryIt() {
    trying = true;
    try {
      await api('/api/island/try', { method: 'POST' });
      toast('A sample card is on your island');
    } catch (e) {
      toast((e as Error).message === 'the island is off' ? 'Turn on the island to try its look.' : (e as Error).message, { error: true });
    } finally {
      trying = false;
    }
  }
</script>

{#snippet svg(s: Scene, id: string, cls = '')}
  <svg viewBox="0 0 {s.w} {s.h}" class={cls} class:light={!dark} aria-hidden="true" preserveAspectRatio="xMidYMin meet">
    <defs>
      {#each s.shapes as sh, i (i)}
        {#if sh.t === 'rect' && sh.fill2}<linearGradient id="g{uid}{id}{i}" x1="0" y1="0" x2="1" y2="0.3"><stop offset="0" stop-color={sh.fill} /><stop offset="1" stop-color={sh.fill2} /></linearGradient>{/if}
      {/each}
      {#if s.clip}<clipPath id="c{uid}{id}"><path d={shapePath(s.clip)} /></clipPath>{/if}
    </defs>
    <rect x="0" y="0" width={s.w} height={s.h} class="desk" />
    {#each s.shapes as sh, i (i)}
      {#if sh.t === 'rect'}
        {#if sh.glow}<path d={shapePath(sh)} fill="none" stroke={sh.glow} stroke-width="6" opacity="0.35" filter="blur(3px)" />{/if}
        <path d={shapePath(sh)} fill={sh.fill2 ? `url(#g${uid}${id}${i})` : sh.fill} fill-opacity={sh.opacity ?? 1}
          stroke={sh.stroke || 'none'} stroke-width={sh.sw ?? 0} clip-path={sh.clip && s.clip ? `url(#c${uid}${id})` : undefined} />
      {:else}
        <circle cx={sh.cx} cy={sh.cy} r={sh.r} fill={sh.fill} stroke={sh.stroke || 'none'} stroke-width={sh.sw ?? 0} />
      {/if}
    {/each}
  </svg>
{/snippet}

{#snippet choiceRow(k: LookKey, title: string, note: string, opts: { id: string | boolean; name: string; desc: string; scene: Scene }[], anchor = '')}
  <div class="row col" id={anchor || undefined}>
    <span class="grow">{title}<small>{opts.find((o) => o.id === look[k])?.desc ?? ''}</small>{#if note}<small>{note}</small>{/if}</span>
    <div class="tiles" role="radiogroup" aria-label={title}>
      {#each opts as o, i (String(o.id))}
        {@const on = o.id === look[k]}
        <button type="button" role="radio" class="tile" aria-checked={on} tabindex={on ? 0 : -1} aria-label={`${o.name}: ${o.desc}`} title={o.desc}
          onclick={() => pick(k, o.id, o.name)} onkeydown={(e) => onkey(e, k, opts.map((x) => x.id), i, opts.map((x) => x.name))}>
          {@render svg(o.scene, `${k}${i}`)}
          <span class="name">{o.name}</span>
        </button>
      {/each}
    </div>
  </div>
{/snippet}

{#if failed}
  <div class="group"><div class="row"><small class="note">Update Orbit on this PC to choose the island’s look.</small></div></div>
{:else if !choices}
  <div class="group"><div class="row"><small class="note">Loading the island’s look…</small></div></div>
{:else}
  {@const c = choices}
  {@const opt = (k: LookKey, list: { id: string; name: string; desc: string }[], scene: (l: Look) => Scene) =>
    list.map((o) => ({ id: o.id, name: o.name, desc: o.desc, scene: scene(withChoice(k === 'shortcutsAt' ? look : { ...look, shortcutsAt: 'off' }, k, o.id)) }))}
  {@const open = (l: Look) => openScene(c, l, dark, isl.width)}
  <h3 class="label" id="s-i-look">Look</h3>
  <div class="group">
    <div class="row col live">
      <span class="grow">Your island<small>{nameOf('rest', look.rest)} at rest, {nameOf('player', look.player)} open, {nameOf('background', look.background).toLowerCase()}.</small>
        {#if mac}<small>On a display with a notch, the notch itself is the island at rest.</small>{/if}</span>
      <div class="stage">
        {@render svg(restScene(c, look, dark, isl.showTime), 'live-rest', 'rest')}
        {@render svg(open(look), 'live-open', 'open')}
      </div>
    </div>
    <div class="row col">
      <span class="grow">Style<small>{ISLAND_STYLES.find((s) => s.id === style)?.desc ?? 'Custom: your own mix of the choices below (Advanced settings).'}</small></span>
      <div class="tiles" role="radiogroup" aria-label="Style">
        {#each ISLAND_STYLES as s, i (s.id)}
          {@const on = s.id === style}
          <button type="button" role="radio" class="tile" aria-checked={on} tabindex={on || (!style && i === 0) ? 0 : -1} aria-label={`${s.name}: ${s.desc}`} title={s.desc}
            onclick={() => pickStyle(i)} onkeydown={(e) => styleKey(e, i)}>
            {@render svg(open({ ...s.look, accent: look.accent }), `style${i}`)}
            <span class="name">{s.name}</span>
          </button>
        {/each}
      </div>
    </div>
    <div class="row"><span class="grow">Try it<small>Shows a sample card on this PC’s island for a few seconds.</small></span>
      <button type="button" class="btn sm press" disabled={trying || !isl.media} onclick={tryIt}>Try it</button></div>
  </div>

  <h3 class="label" id="s-i-rest">At rest</h3>
  <div class="group">
    {@render choiceRow('rest', 'Shape', '', opt('rest', c.rest, (l) => restScene(c, l, dark)))}
    <div class="row"><span class="grow">Show the time<small>{#if mac}The clock shows beside the notch (a small pill on other displays).{:else}The island at rest shows the clock.{/if}</small></span>
      <button type="button" class="switch" role="switch" aria-checked={isl.showTime} aria-label="Show the time" onclick={() => set({ showTime: !isl.showTime }, isl.showTime ? 'Time off the island' : 'Time on the island')}></button></div>
    <div class="row"><span class="grow">Show the date<small>{#if !isl.showTime}Turn on “Show the time” first.{:else if mac}The date shows on the other side of the notch (before the time on other displays).{:else}The date shows before the time, as your PC writes it.{/if}</small></span>
      <button type="button" class="switch" role="switch" aria-checked={isl.showDate} aria-label="Show the date" disabled={!isl.showTime} onclick={() => set({ showDate: !isl.showDate }, isl.showDate ? 'Date off the island' : 'Date on the island')}></button></div>
    {@render ring?.()}
    <div class="row" data-anchor="i-rest"><span class="grow">How it opens<small>How the island grows open and folds closed. Swell is the default.</small></span>
      <div class="seg" role="radiogroup" aria-label="How it opens">
        {#each OPENINGS as k (k)}
          {@const l = k[0].toUpperCase() + k.slice(1)}
          <button type="button" role="radio" aria-checked={isl.opening === k} onclick={() => set({ opening: k }, `Opening style: ${l}`)}>{l}</button>
        {/each}
      </div>
    </div>
  </div>

  <h3 class="label">Open</h3>
  <div class="group">
    {@render choiceRow('player', 'Player', '', opt('player', c.player, open), 's-i-player')}
    {@render choiceRow('shortcutsAt', 'Shortcuts', mac ? 'Beside it is on Windows only; on a Mac they stay in the island.' : '',
      opt('shortcutsAt', c.shortcutsAt, open), 's-i-shortcuts')}
    {#if !mac && look.shortcutsAt !== 'off'}<!-- tiles: Windows only (platform/mediaisland_player_windows.go) -->
      {@render choiceRow('tiles', 'Shortcut style', mac ? 'Tiles are on Windows only for now.' : '',
        c.shortcutStyle.map((o) => ({ id: o.id === 'tiles', name: o.name, desc: o.desc, scene: open(withChoice({ ...look, shortcutsAt: 'in' }, 'tiles', o.id === 'tiles')) })))}
    {/if}
    {#if win}<!-- the status pill: Windows only (platform.IslandStatusSupported; lib/settings.ts WIN_ONLY) -->
    <div class="row" id="s-i-status"><span class="grow">Status on the right<small>Closed, dots in the bar show what Orbit is doing; open, icons beside it hold their controls. Off, they show in the island.</small></span>
      <button type="button" class="switch" role="switch" aria-checked={isl.floatStatus} aria-label="Status on the right" onclick={() => set({ floatStatus: !isl.floatStatus }, isl.floatStatus ? 'Status in the island' : 'Status on the right')}></button></div>
    {/if}
    {#if win}<!-- Listen / Record: Windows only (platform/mediaisland_listen_windows.go; lib/settings.ts WIN_ONLY) -->
    <div class="row" id="s-i-listen"><span class="grow">Listen and record<small>Right of the shortcuts: one click dictates, a double click records the meeting. During a meeting, Pause and Stop show there.</small></span>
      <button type="button" class="switch" role="switch" aria-checked={isl.listenButtons} aria-label="Listen and record" onclick={() => set({ listenButtons: !isl.listenButtons }, isl.listenButtons ? 'Listen and record hidden' : 'Listen and record on the island')}></button></div>
    {/if}
    <div class="row" id="s-i-answers"><span class="grow">Answers stay<small>How long Claude’s answers stay on the island. Pointing at one holds it; clicking it keeps it.</small></span>
      <div class="seg" role="radiogroup" aria-label="Answers stay">
        {#each ANSWER_STAYS as [k, l] (k)}
          <button type="button" role="radio" aria-checked={isl.answerStay === k} onclick={() => set({ answerStay: k }, `Answers stay: ${l.toLowerCase()}`)}>{l}</button>
        {/each}
      </div>
    </div>
    <div class="row" id="s-i-width"><span class="grow">Width<small>How wide the island opens. Wider fits long titles and answers.</small></span>
      <div class="seg" role="radiogroup" aria-label="Island width">
        {#each WIDTHS as k (k)}
          {@const l = k[0].toUpperCase() + k.slice(1)}
          <button type="button" role="radio" aria-checked={isl.width === k} onclick={() => set({ width: k }, `Island width: ${l}`)}>{l}</button>
        {/each}
      </div>
    </div>
  </div>

  <h3 class="label" id="s-i-colour">Colour</h3>
  <div class="group">
    <div class="row col">
      <span class="grow">Accent<small>{look.accent ? 'Your own colour, made readable on the island.' : 'Same as Orbit: Settings → Appearance’s colour, else the album art’s.'}</small></span>
      <div class="swatches" role="radiogroup" aria-label="Accent">
        <button type="button" role="radio" class="sw same" aria-checked={!look.accent} aria-label="Same as Orbit" title="Same as Orbit"
          onclick={() => pick('accent', '', 'Same as Orbit')}><span>Same as Orbit</span></button>
        {#each swatches as p (p.id)}
          <button type="button" role="radio" class="sw" aria-checked={look.accent === p.color} aria-label={p.label} title={p.label}
            style="--c:{p.color}" onclick={() => pick('accent', p.color, p.label)}></button>
        {/each}
        <label class="sw custom" title="Your own colour" class:on={!!look.accent && !swatches.some((p) => p.color === look.accent)}>
          <input type="color" bind:value={custom} aria-label="Your own accent colour"
            onchange={() => ACCENT_RE.test(custom) && pick('accent', custom.toLowerCase(), custom.toLowerCase())} />
        </label>
      </div>
    </div>
    {@render choiceRow('background', 'Background', '', opt('background', c.background, open))}
    {#if !mac}<!-- outlines: Windows only (the Mac island draws no edge) -->
    {@render choiceRow('outline', 'Outline', mac ? 'Outlines are on Windows only for now.' : '', opt('outline', c.outline, open))}
    {/if}
    {@render choiceRow('corners', 'Corners', '', opt('corners', c.corners, open))}
  </div>
{/if}

<style>
  .col { flex-wrap: wrap; }
  .switch:disabled { opacity: .5; cursor: default; }
  .note { color: var(--muted); }
  .live .stage { width: 100%; display: flex; gap: 12px; align-items: flex-start; margin-top: 8px; }
  .stage :global(svg.rest) { flex: 0 0 26%; max-width: 160px; border-radius: 10px; }
  .stage :global(svg.open) { flex: 1 1 auto; min-width: 0; max-width: 560px; border-radius: 10px; }
  .tiles { width: 100%; display: grid; grid-template-columns: repeat(auto-fill, minmax(168px, 1fr)); gap: 8px; margin-top: 8px; }
  .tile { display: flex; flex-direction: column; align-items: stretch; gap: 4px; padding: 6px; border-radius: 12px; border: 1px solid var(--line); background: var(--bg); min-width: 0; }
  .tile:hover { background: var(--raised-hover); }
  .tile[aria-checked='true'] { border-color: var(--accent); box-shadow: 0 0 0 1px var(--accent); }
  .tile:focus-visible { outline: 2px solid var(--accent); outline-offset: 2px; }
  .tile :global(svg) { width: 100%; height: auto; display: block; border-radius: 8px; }
  svg { display: block; width: 100%; height: auto; }
  .desk { fill: #1e293b; }
  .light .desk { fill: #cbd5e1; }
  .name { font-size: 12px; font-weight: 500; color: var(--text); text-align: center; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .swatches { width: 100%; display: flex; flex-wrap: wrap; gap: 8px; margin-top: 8px; align-items: center; }
  .sw { width: 28px; height: 28px; border-radius: 50%; border: 1px solid var(--line); background: var(--c); padding: 0; cursor: pointer; position: relative; }
  .sw[aria-checked='true'], .sw.on { box-shadow: 0 0 0 2px var(--bg), 0 0 0 4px var(--accent); }
  .sw.same { width: auto; border-radius: 14px; padding: 0 10px; background: var(--bg); font-size: 12px; color: var(--text); }
  .sw.custom { overflow: hidden; background: conic-gradient(#ef4444, #f59e0b, #22c55e, #3b82f6, #8b5cf6, #ef4444); }
  .sw.custom input { opacity: 0; width: 100%; height: 100%; cursor: pointer; }
</style>
