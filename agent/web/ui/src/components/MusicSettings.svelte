<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Settings → Control screen: the music screen and the desktop clock (PROTOCOL 58, Windows, both off by default).
  // The music screen: while music plays, an equalizer, what's playing and a theme for the mood (guessed, or the
  // user's). The desktop clock: the control screen's page on the desktop behind the windows, for a PC without a
  // spare screen.
  import { onMount } from 'svelte';
  import Icon from './Icon.svelte';
  import { MOODS, MOOD_HELP, MOOD_NAMES, MOOD_THEMES, PLACES, PLACE_NAMES, SIZES, SIZE_NAMES, getDesk, getMusic, putDesk, putMusic, type DeskView, type MusicView } from '../lib/music';
  import { toast } from '../lib/ui.svelte';
  import { master, onPage } from '../lib/features.svelte'; // on its feature's page, the page's top switch is this row's

  let mv = $state<MusicView | null>(null), dv = $state<DeskView | null>(null), busy = $state(false);
  async function load() {
    try { [mv, dv] = await Promise.all([getMusic(), getDesk()]); } catch { /* an older agent: no rows */ }
  }
  onMount(() => {
    load();
    const i = setInterval(() => { if (document.visibilityState === 'visible') load(); }, 5000);
    return () => clearInterval(i);
  });
  async function step(f: () => Promise<unknown>, msg = '') {
    busy = true;
    try { await f(); if (msg) toast(msg); } catch (e) { toast((e as Error).message, { error: true }); } finally { busy = false; load(); }
  }
  const setMusic = (p: Parameters<typeof putMusic>[0], msg = '') => step(() => putMusic(p), msg);
  const setDesk = (p: Parameters<typeof putDesk>[0], msg = '') => step(() => putDesk(p), msg);
  const flipMusic = () => mv && setMusic({ enabled: !mv.enabled }, mv.enabled ? 'Music screen off' : 'Music screen on');
  master('music', () => mv && { on: mv.enabled, disabled: busy || !mv.supported, flip: flipMusic });
  // the music screen's live status: what plays now
  const playing = $derived(!!mv?.state.playing);
  const guess = $derived(mv?.state.guess ? MOOD_NAMES[mv.state.guess as keyof typeof MOOD_NAMES] || mv.state.guess : '');
  const nowTitle = $derived(playing ? `Now playing${mv?.state.app ? ` in ${mv.state.app}` : ''}` : 'Waiting for music');
  const nowSub = $derived(playing && mv?.state.title ? [mv.state.title, mv.state.artist].filter(Boolean).join(' · ') : 'Play something to see it here.');
  const deskState = $derived.by(() => {
    const s = dv?.status;
    if (!s?.shown) return 'Off';
    if (s.error) return s.error;
    const where = s.windows === 1 ? 'On the desktop' : `On ${s.windows} displays`;
    const why: Record<string, string> = { covered: 'resting: windows cover it', fullscreen: 'resting: something is full screen' };
    return `${where}, behind your windows${s.paused ? ` · ${why[s.paused] || s.paused}` : ''}`;
  });
  const displayLabel = (d: DeskView['displays'][number], i: number) => `${d.primary ? 'Main display' : `Display ${i + 1}`} · ${d.w} × ${d.h}`;
</script>

{#if mv}
  <h3 class="label" id="s-music">Music screen</h3>
  <div class="group">
    {#if !onPage('music')}<div class="row" id="s-music-on"><Icon name="music" /><span class="grow">Music screen<small>{mv.supported
      ? 'An equalizer, the cover and the mood’s colours while music plays.' : 'Needs Windows.'}</small></span>
      <button type="button" class="switch" role="switch" aria-checked={mv.enabled} aria-label="Music screen" disabled={busy || !mv.supported}
        onclick={flipMusic}></button></div>{/if}
    {#if mv.enabled}
      <div class="row now" class:live={playing}>
        <span class="dot" aria-hidden="true"></span>
        <span class="grow">{nowTitle}<small>{nowSub}</small></span>
      </div>
      <div class="row col" id="s-music-mood"><span class="grow">Mood<small>{mv.mood === 'auto'
        ? `Guessed from the music${guess ? `: ${guess} now` : ''}` : MOOD_HELP[mv.mood]}.</small></span>
        <div class="moods" role="radiogroup" aria-label="Mood">
          <button type="button" class="md press" role="radio" aria-checked={mv.mood === 'auto'} disabled={busy} onclick={() => setMusic({ mood: 'auto' })}>
            <span class="sw auto" aria-hidden="true"><i></i></span><span class="mn">Auto</span></button>
          {#each MOODS as m (m)}
            <button type="button" class="md press" role="radio" aria-checked={mv.mood === m} disabled={busy} title={MOOD_HELP[m]} onclick={() => setMusic({ mood: m })}>
              <span class="sw" aria-hidden="true" style:--mb={MOOD_THEMES[m].bg} style:--ma={MOOD_THEMES[m].a} style:--mc={MOOD_THEMES[m].b}><i></i></span><span class="mn">{MOOD_NAMES[m]}</span></button>
          {/each}
        </div></div>
      <div class="row" id="s-music-control"><span class="grow">Music takes over the control screen<small>While music plays and nobody taps it.</small></span>
        <button type="button" class="switch" role="switch" aria-checked={mv.control === 'on'} aria-label="Music takes over the control screen" disabled={busy}
          onclick={() => setMusic({ control: mv!.control === 'on' ? 'off' : 'on' })}></button></div>
    {/if}
  </div>
{/if}

{#if dv}
  <h3 class="label" id="s-deskclock">Desktop clock</h3>
  <div class="group">
    <div class="row" id="s-deskclock-on"><Icon name="clock" /><span class="grow">Show on the desktop<small>{dv.supported
      ? `For one screen: the control screen on your desktop, behind every window, above the wallpaper. Its clock, desk clock and music are the control screen’s settings; it rests while windows cover it. ${deskState}.`
      : 'Needs Windows with Microsoft Edge WebView2.'}</small></span>
      <button type="button" class="switch" role="switch" aria-checked={dv.enabled} aria-label="Show the clock on the desktop" disabled={busy || !dv.supported}
        onclick={() => setDesk({ enabled: !dv!.enabled }, dv!.enabled ? 'Desktop clock off' : 'Desktop clock on')}></button></div>
    {#if dv.enabled}
      <div class="row" id="s-deskclock-place"><label class="grow" for="dk-place">Where<small>A corner, or the whole desktop instead of the wallpaper.</small></label>
        <select id="dk-place" class="input" value={dv.place} disabled={busy} onchange={(e) => setDesk({ place: e.currentTarget.value })}>
          {#each PLACES as p (p)}<option value={p}>{PLACE_NAMES[p]}</option>{/each}
        </select></div>
      {#if dv.place !== 'full'}
        <div class="row" id="s-deskclock-size"><label class="grow" for="dk-size">Size</label>
          <select id="dk-size" class="input" value={dv.size} disabled={busy} onchange={(e) => setDesk({ size: e.currentTarget.value })}>
            {#each SIZES as z (z)}<option value={z}>{SIZE_NAMES[z]}</option>{/each}
          </select></div>
      {/if}
      <div class="row" id="s-deskclock-display"><label class="grow" for="dk-mon">Display</label>
        <select id="dk-mon" class="input" value={dv.monitor} disabled={busy} onchange={(e) => setDesk({ monitor: e.currentTarget.value })}>
          <option value="">Main display</option>
          {#if dv.displays.length > 1}<option value="all">Every display</option>{/if}
          {#each dv.displays as d, i (d.id)}{#if !d.primary}<option value={d.id}>{displayLabel(d, i)}</option>{/if}{/each}
        </select></div>
    {/if}
  </div>
{/if}

<style>
  .row.col { display: grid; gap: 10px; } /* a column flex row that wraps (.st .row) grows its lines very tall */
  .now { align-items: flex-start; }
  .now .dot { margin: 6px 0 0 1px; width: 8px; height: 8px; border-radius: 50%; flex: none; background: var(--faint); box-shadow: 0 0 0 4px color-mix(in srgb, var(--faint) 18%, transparent); }
  .now.live .dot { background: var(--live); box-shadow: 0 0 0 4px color-mix(in srgb, var(--live) 22%, transparent); }
  .now { background: color-mix(in srgb, var(--raised) 45%, transparent); }
  .now.live { background: color-mix(in srgb, var(--live) 7%, transparent); }
  /* mood: a swatch per mood, as the control screen's theme picker */
  .moods { display: grid; grid-template-columns: repeat(5, minmax(0, 1fr)); gap: 8px; }
  .md { display: grid; gap: 5px; padding: 4px; border-radius: 12px; text-align: left; min-width: 0; }
  .md[aria-checked='true'] { box-shadow: 0 0 0 2px var(--live); }
  .md .sw {
    position: relative; display: block; height: 38px; border-radius: 9px; overflow: hidden;
    background: radial-gradient(120% 140% at 0% 100%, color-mix(in srgb, var(--ma) 55%, transparent), transparent 60%), var(--mb);
    box-shadow: inset 0 0 0 1px color-mix(in srgb, #fff 10%, transparent);
  }
  .md .sw i { position: absolute; right: 7px; top: 7px; width: 9px; height: 9px; border-radius: 50%; background: var(--mc); }
  .md .sw.auto { background: linear-gradient(110deg, #12262a, #161a30 35%, #2a1420 65%, #150c22); }
  .md .sw.auto i { background: conic-gradient(#7fd6c2, #8c9bff, #ff2e88, #ff8a5b, #7fd6c2); }
  .mn { font-size: 12px; color: var(--muted); padding: 0 2px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .md[aria-checked='true'] .mn { color: var(--text); }
</style>
