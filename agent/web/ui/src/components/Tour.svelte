<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // The slideshow, story style, in three parts (lib/guide.ts guideSlides): "New in X" slides for every version not
  // seen yet (newest first, a New badge; from shared/releases.json `slides`), then what Orbit does day to day
  // (shared/tour.json, art: TourArt) ending on a wall of everything else, then Quick start (QuickSteps: the
  // checklist, permissions included, each step a button to the right setting). Opens by itself once after an
  // update (App), on its "tour" part from the pill, on any part from the header / Settings → About (ui.sheetArg:
  // lib/guide.ts parseGuideArg). The full changelog (WhatsNew) is a link away. Opening it marks this version seen.
  // Auto-advances (TOUR_MS) with a thin progress segment per slide — the running segment's own CSS animation is the
  // timer, so pausing it (hover, keyboard focus, the pause button, a hidden window) pauses the slideshow; it stops
  // before Quick start. Segments jump to a slide, the part chips to a part; arrows / swipe / Home / End move; Esc
  // closes (App). Reduced motion: still frames, no auto-advance.
  import { onMount } from 'svelte';
  import { fade, fly } from 'svelte/transition';
  import Icon from './Icon.svelte';
  import QuickSteps from './QuickSteps.svelte';
  import TourArt from './TourArt.svelte';
  import { cmpVersion, guideSlides, newReleases, parseGuideArg, parseVersion, startIndex, stepScene, swipeDir, tourCounter, tourTiming, unseen, type SlideKind } from '../lib/guide';
  import { KG, load, save } from '../lib/prefs';
  import { host, session } from '../lib/session.svelte';
  import { closeSheet, openSheet, reduced, ui } from '../lib/ui.svelte';

  const arg = parseGuideArg(ui.sheetArg);
  const cur = session.boot?.version || '';
  const prev = arg.prev ?? String(load(KG.seenVersion, '') || '');
  const rels = newReleases(arg.at, prev, cur);
  const fresh = unseen(prev, cur).map((r) => r.v);
  const SLIDES = $derived(guideSlides({ mod: host.mod, releases: rels, fresh }));
  const n = $derived(SLIDES.length);
  const t = tourTiming(reduced());
  const first = startIndex(guideSlides({ mod: host.mod, releases: rels, fresh }), arg.at);
  let i = $state(first), dir = $state(1), hover = $state(false), kbd = $state(false), held = $state(false);
  const s = $derived(SLIDES[i]);
  const paused = $derived(held || hover || kbd);
  const atStart = $derived(s.kind === 'start');
  // auto-advance runs up to the last scene (the wall); Quick start waits for a tap
  const autoHere = $derived(t.auto && !atStart && SLIDES[i + 1]?.kind !== 'start');
  const ms = (x: number) => (t.still ? 0 : x);

  // the parts, for the chips under the slides
  const PARTS: { kind: SlideKind; label: string }[] = [
    { kind: 'new', label: 'What’s new' }, { kind: 'scene', label: 'What Orbithread does' }, { kind: 'start', label: 'Quick start' },
  ];
  const parts = $derived(PARTS.filter((p) => SLIDES.some((x) => x.kind === p.kind)));
  const firstOf = (k: SlideKind) => SLIDES.findIndex((x) => x.kind === k);

  function go(j: number) {
    const k = stepScene(j, 0, n);
    if (k === i) return;
    dir = k > i ? 1 : -1;
    i = k;
  }
  const next = () => go(i + 1);
  const back = () => go(i - 1);
  function ended(j: number) { if (j === i && autoHere) next(); }

  function onKey(e: KeyboardEvent) {
    if (e.defaultPrevented || e.ctrlKey || e.metaKey || e.altKey) return;
    if ((e.target as HTMLElement)?.closest?.('.qsw') && e.key !== 'PageDown' && e.key !== 'PageUp') return; // the checklist's own buttons
    if (e.key === 'ArrowRight' || e.key === 'PageDown') { e.preventDefault(); next(); }
    else if (e.key === 'ArrowLeft' || e.key === 'PageUp') { e.preventDefault(); back(); }
    else if (e.key === 'Home') { e.preventDefault(); go(0); }
    else if (e.key === 'End') { e.preventDefault(); go(n - 1); }
  }

  // swipe on the illustration
  let sx = 0, sy = 0, sid = -1;
  const down = (e: PointerEvent) => { sx = e.clientX; sy = e.clientY; sid = e.pointerId; };
  const up = (e: PointerEvent) => {
    if (e.pointerId !== sid) return;
    sid = -1;
    const d = swipeDir(e.clientX - sx, e.clientY - sy);
    if (d) go(i + d);
  };
  // keyboard focus on a control pauses (mouse clicks don't)
  const focusIn = (e: FocusEvent) => { const el = e.target as HTMLElement; kbd = el !== root && !!el.matches?.(':focus-visible'); };

  let root: HTMLElement;
  onMount(() => {
    // this version's notes count as seen (a dev build without a version never records one)
    if (parseVersion(cur) && cmpVersion(cur, load(KG.seenVersion, '')) > 0) save(KG.seenVersion, cur);
    const from = document.activeElement as HTMLElement | null;
    root.focus({ preventScroll: true });
    return () => { if (from?.isConnected) from.focus({ preventScroll: true }); };
  });
</script>

<div class="tour" class:still={t.still} role="dialog" aria-modal="true" aria-labelledby="tour-h" aria-roledescription="carousel" tabindex="-1"
  bind:this={root} onkeydown={onKey} onfocusin={focusIn} onfocusout={() => (kbd = false)}>
  <div class="glow" aria-hidden="true"></div>

  <header>
    <div class="bars" role="group" aria-label="Slides">
      {#each SLIDES as x, j (x.key)}
        <button type="button" tabindex="-1" class="seg" class:nw={x.kind === 'new'} aria-current={j === i ? 'step' : undefined} aria-label={`${j + 1} of ${n}: ${x.h}`} onclick={() => go(j)}>
          <i class:done={j < i || (j === i && !autoHere)} class:run={j === i && autoHere} class:hold={paused} onanimationend={(e) => { if (!e.pseudoElement) ended(j); }}></i>
        </button>
      {/each}
    </div>
    <div class="top">
      <span class="brand"><Icon name="orbit" size={16} />{s.kind === 'new' ? `New in Orbithread ${s.v}` : s.kind === 'start' ? 'Quick start' : 'What Orbithread does'}</span>
      <span class="count" aria-hidden="true">{tourCounter(i, n)}</span>
      {#if autoHere}
        <button type="button" class="ib sm press" onclick={() => (held = !held)} aria-pressed={held} aria-label={held ? 'Play the slideshow' : 'Pause the slideshow'} title={held ? 'Play' : 'Pause'}>
          <Icon name={held ? 'play' : 'pause'} size={15} />
        </button>
      {/if}
      {#if atStart}
        <button type="button" class="btn ghost sm press" onclick={() => closeSheet()}>Done</button>
      {:else}
        <button type="button" class="btn ghost sm press" onclick={() => go(n - 1)}>Skip to Quick start</button>
        <button type="button" class="ib sm press" onclick={() => closeSheet()} aria-label="Close" title="Close"><Icon name="close" size={15} /></button>
      {/if}
    </div>
  </header>

  <div class="main" class:qsm={atStart}>
    {#if atStart}
      {#key 'start'}
        <div class="qsw" in:fly={{ x: 40 * dir, duration: ms(380), delay: ms(80) }}>
          <h1 id="tour-h">{s.h}</h1>
          <QuickSteps />
          <div class="more">
            <button type="button" class="link press" onclick={() => go(Math.max(0, firstOf('scene')))}><Icon name="play" size={14} />Replay what Orbithread does</button>
            <button type="button" class="link press" onclick={() => openSheet('whatsnew')}><Icon name="list_checks" size={14} />Full changelog</button>
          </div>
        </div>
      {/key}
    {:else}
      <div class="stage" role="presentation" onpointerenter={() => (hover = true)} onpointerleave={() => (hover = false)} onpointerdown={down} onpointerup={up}>
        {#key i}
          <div class="slot" in:fly={{ x: 40 * dir, duration: ms(420), delay: ms(80) }} out:fade={{ duration: ms(140) }}>
            {#if s.art >= 0}
              <TourArt scene={s.art} still={t.still} mod={host.mod} />
            {:else if s.items}
              <ul class="notes">
                {#each s.items as it, k (k)}<li><span class="ic"><Icon name={it.icon} size={15} /></span><span>{it.text}</span></li>{/each}
              </ul>
            {:else}
              <div class="newart" aria-hidden="true">
                <span class="orb"><i></i><i></i></span>
                <span class="big"><Icon name={s.icon} size={44} stroke={1.6} /></span>
              </div>
            {/if}
          </div>
        {/key}
      </div>

      <div class="copy" aria-live={paused || !t.auto ? 'polite' : 'off'}>
        {#key i}
          <div class="slot" in:fly={{ y: 10, duration: ms(380), delay: ms(140) }} out:fade={{ duration: ms(120) }}>
            {#if s.kind === 'new'}
              <p class="ver"><span class="pill">Orbithread {s.v}</span>{#if s.fresh}<span class="pill new">New</span>{/if}</p>
            {/if}
            <h1 id="tour-h">{s.h}</h1>
            {#if s.p}<p>{s.p}</p>{/if}
          </div>
        {/key}
      </div>
    {/if}
  </div>

  <footer>
    <button type="button" class="ib press nav" onclick={back} disabled={i === 0} aria-label="Previous slide"><Icon name="chevron_left" size={20} /></button>
    {#if SLIDES[i + 1]?.kind === 'start'}
      <div class="cta" in:fly={{ y: 8, duration: ms(300) }}>
        <button type="button" class="btn primary press" onclick={next}><Icon name="list_checks" size={16} />Quick start</button>
        <small><Icon name="shield" size={12} />No cloud, no account — only your devices.</small>
      </div>
    {:else}
      <div class="parts" role="group" aria-label="Parts">
        {#each parts as p (p.kind)}
          <button type="button" class="chip press" aria-current={s.kind === p.kind ? 'true' : undefined} onclick={() => go(firstOf(p.kind))}>{p.label}</button>
        {/each}
      </div>
    {/if}
    <button type="button" class="ib press nav" onclick={next} disabled={i === n - 1} aria-label="Next slide"><Icon name="chevron_right" size={20} /></button>
  </footer>
</div>

<style>
  .tour {
    position: fixed; inset: 0; z-index: 50; display: flex; flex-direction: column; background: var(--bg); outline: none;
    view-transition-name: vt-sheet; overflow: hidden auto; --tour-ms: 4500ms;
  }
  .glow {
    position: absolute; inset: -20% -10% auto; height: 70%; z-index: 0; pointer-events: none;
    background: radial-gradient(60% 55% at 50% 40%, color-mix(in srgb, var(--live) 16%, transparent), transparent 70%);
    animation: breathe 6s ease-in-out infinite alternate;
  }
  @keyframes breathe { from { opacity: .55; transform: scale(.96); } to { opacity: 1; transform: scale(1.04); } }
  header, .main, footer { position: relative; z-index: 1; width: min(560px, 100%); margin: 0 auto; padding: 0 var(--pad); }
  header { padding-top: 12px; display: grid; gap: 8px; }

  /* one thin segment per slide: 30-odd fit a 400 px flyout; the whole 16 px row stays clickable */
  .bars { display: flex; gap: 2px; }
  .seg { flex: 1; min-width: 0; height: 16px; display: grid; align-items: center; border-radius: 4px; }
  .seg i { display: block; height: 3px; border-radius: 2px; background: var(--line); overflow: hidden; position: relative; }
  .seg.nw i { background: color-mix(in srgb, var(--live) 30%, var(--line)); }
  .seg i::after { content: ''; position: absolute; inset: 0; background: var(--live); border-radius: inherit; transform: scaleX(0); transform-origin: 0 50%; }
  .seg i.done::after { transform: none; }
  .seg i.run::after { animation: fill var(--tour-ms) linear forwards; }
  .seg i.run { animation: tick var(--tour-ms) linear forwards; } /* the timer: animationend advances */
  .seg i.hold, .seg i.hold::after { animation-play-state: paused; }
  @keyframes fill { to { transform: none; } }
  @keyframes tick { to { opacity: 1; } }
  .seg:hover i { background: color-mix(in srgb, var(--text) 18%, var(--line)); }

  .top { display: flex; align-items: center; gap: 4px; }
  .brand { flex: 1; min-width: 0; display: inline-flex; align-items: center; gap: 7px; font-size: var(--fs-meta); font-weight: 500; color: var(--muted); letter-spacing: .02em; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
  .brand :global(.icon) { color: var(--live); flex: none; }
  .count { margin-right: 6px; color: var(--muted); font-size: var(--fs-meta); font-variant-numeric: tabular-nums; letter-spacing: .02em; }

  .main { flex: 1; display: grid; align-content: center; gap: 14px; padding-top: 6px; padding-bottom: 6px; min-height: 0; }
  .main.qsm { align-content: start; padding-top: 10px; }
  .stage {
    display: grid; border-radius: 24px; padding: 6px; touch-action: pan-y; user-select: none;
    background: radial-gradient(120% 90% at 50% 0%, color-mix(in srgb, var(--live) 9%, var(--surface)), var(--surface) 70%);
    border: 1px solid var(--line); box-shadow: 0 24px 60px -30px rgb(0 0 0 / .6), inset 0 1px 0 color-mix(in srgb, var(--text) 6%, transparent);
  }
  .slot { grid-area: 1 / 1; min-width: 0; }
  .copy { display: grid; text-align: center; min-height: 88px; }
  h1 { font-size: clamp(21px, 5.6vw, 28px); font-weight: 650; letter-spacing: -.02em; line-height: 1.15; text-wrap: balance; }
  p { margin-top: 8px; color: var(--muted); font-size: 14.5px; line-height: 1.45; text-wrap: balance; }
  .ver { display: flex; justify-content: center; gap: 6px; margin: 0 0 8px; }
  .pill { display: inline-flex; align-items: center; height: 20px; padding: 0 8px; border-radius: 999px; font-size: 11px; font-weight: 600; background: var(--raised); color: var(--muted); }
  .pill.new { background: var(--live); color: var(--accent-text); }

  /* a "New in" slide without TourArt: its icon, large, in a glowing tile with two orbiting dots */
  .newart { position: relative; display: grid; place-items: center; width: 100%; aspect-ratio: 360 / 220; }
  .big {
    position: relative; display: grid; place-items: center; width: 96px; height: 96px; border-radius: 28px; color: var(--live);
    background: color-mix(in srgb, var(--live) 14%, var(--raised)); border: 1px solid color-mix(in srgb, var(--live) 30%, var(--line));
    box-shadow: 0 18px 40px -18px color-mix(in srgb, var(--live) 60%, transparent); animation: float 4.5s ease-in-out infinite;
  }
  @keyframes float { 50% { transform: translateY(-5px); } }
  .orb { position: absolute; width: 170px; height: 170px; border-radius: 50%; border: 1px dashed color-mix(in srgb, var(--live) 35%, transparent); }
  .orb i { position: absolute; inset: 0; animation: spin 6s linear infinite; }
  .orb i + i { animation-duration: 9s; animation-direction: reverse; }
  .orb i::before { content: ''; position: absolute; left: 50%; top: -4px; width: 8px; height: 8px; margin-left: -4px; border-radius: 50%; background: var(--live); box-shadow: 0 0 10px var(--live); }
  .orb i + i::before { width: 6px; height: 6px; background: var(--text); box-shadow: none; }
  @keyframes spin { to { transform: rotate(360deg); } }
  .notes { list-style: none; padding: 14px; margin: 0; display: grid; gap: 4px; align-content: center; aspect-ratio: 360 / 220; }
  .notes li { display: flex; align-items: center; gap: 10px; font-size: 13.5px; line-height: 1.35; text-align: left; }
  .ic { flex: none; display: grid; place-items: center; width: 28px; height: 28px; border-radius: 9px; background: color-mix(in srgb, var(--live) 12%, var(--raised)); color: var(--live); }

  .qsw { display: grid; gap: 12px; }
  .qsw h1 { text-align: center; }
  .more { display: flex; flex-wrap: wrap; gap: 6px 18px; justify-content: center; }
  .link { display: inline-flex; align-items: center; gap: 6px; color: var(--muted); font-size: 13px; font-weight: 500; padding: 6px 4px; border-radius: 8px; }
  .link:hover { color: var(--text); }
  .link :global(.icon) { color: var(--live); }

  footer { display: flex; align-items: center; gap: 8px; padding-top: 4px; padding-bottom: 18px; min-height: 76px; }
  .nav { flex: none; background: var(--surface); border: 1px solid var(--line); width: 40px; height: 40px; border-radius: 50%; }
  .parts { flex: 1; min-width: 0; display: flex; justify-content: center; flex-wrap: wrap; gap: 4px; }
  .chip { height: 26px; padding: 0 10px; border-radius: 999px; font-size: 12px; font-weight: 500; color: var(--muted); background: transparent; border: 1px solid var(--line); }
  .chip:hover { color: var(--text); }
  .chip[aria-current] { background: color-mix(in srgb, var(--live) 16%, transparent); border-color: transparent; color: var(--live); }
  .cta { flex: 1; display: grid; justify-items: center; gap: 6px; }
  .cta .btn { min-width: 160px; }
  .cta small { display: inline-flex; align-items: center; gap: 5px; color: var(--muted); font-size: 11.5px; }

  .still .glow, .still .big, .still .orb i { animation: none; }
  @media (max-height: 520px) { .copy { min-height: 0; } p { margin-top: 4px; } footer { min-height: 60px; padding-bottom: 10px; } }
</style>
