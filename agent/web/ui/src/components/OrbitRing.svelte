<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // The orbit ring (docs/REDESIGN.md 4.1): a device glyph, its picture
  // or drawing (pic, lib/devicelook.ts), inside a ring whose arc is the battery level, lit while
  // online. Charging = a dot orbits (4 s); busy = a sweep; done = flash; failed = shake + red tick; coming online =
  // ignite from the bottom; going offline = drain. Loops live on their own composited layers and pause while the
  // window is hidden (app.css); reduced motion = static states (bolt instead of the orbit, no overshoot).
  import DeviceGlyph from './DeviceGlyph.svelte';
  import Icon from './Icon.svelte';
  import { dash, ringEvent, type RingModel } from '../lib/ring';
  import { easing, reduced } from '../lib/ui.svelte';

  let { ring, icon, pic = '', size = 56, hero = false, state = '', key = '' }: {
    ring: RingModel; icon: string; pic?: string; size?: number; hero?: boolean; state?: '' | 'busy' | 'done' | 'failed'; key?: string;
  } = $props();

  let root: HTMLElement;
  let fx: SVGCircleElement;
  const px = $derived(hero ? 5 : size < 40 ? 2.5 : 3); // design/tokens.json ring.stroke / strokeHero (CSS px)
  const sw = $derived((px * 100) / size); // in viewBox units
  const r = $derived(50 - sw / 2 - 1);
  const arcW = $derived(ring.thin ? sw * 0.6 : sw);

  let prevOnline: boolean | undefined;
  $effect(() => {
    const ev = ringEvent(prevOnline, ring.online);
    prevOnline = ring.online;
    if (ev && !reduced()) play(ev);
  });
  let prevState = '';
  $effect(() => {
    const s = state;
    if (s !== prevState && !reduced()) {
      if (s === 'done') play('flash');
      if (s === 'failed') play('shake');
    }
    prevState = s;
  });

  function play(kind: 'ignite' | 'drain' | 'flash' | 'shake') {
    if (!fx || !root?.isConnected || root.closest('[data-sleep]')) return;
    const o = { duration: 0, easing: 'ease-out', fill: 'none' as FillMode };
    if (kind === 'ignite') {
      // a bright stroke climbs both sides from the bottom, then the battery arc settles in
      fx.animate([
        { strokeDasharray: '0 100', strokeDashoffset: '0', opacity: 1 },
        { strokeDasharray: '100 0', strokeDashoffset: '50', opacity: 1, offset: .7 },
        { strokeDasharray: '100 0', strokeDashoffset: '50', opacity: 0 },
      ], { ...o, duration: 900, easing: 'cubic-bezier(.2,.7,.2,1)' });
      root.animate([{ transform: 'scale(.92)' }, { transform: 'scale(1)' }], { ...o, duration: 450, easing: easing('bouncy') });
    } else if (kind === 'drain') {
      fx.animate([
        { strokeDasharray: '100 0', strokeDashoffset: '0', opacity: .9 },
        { strokeDasharray: '0 100', strokeDashoffset: '-50', opacity: .3 },
      ], { ...o, duration: 1000, easing: 'cubic-bezier(.4,0,.6,1)' });
    } else if (kind === 'flash') {
      fx.animate([{ strokeDasharray: '100 0', opacity: 0 }, { strokeDasharray: '100 0', opacity: 1, offset: .25 }, { strokeDasharray: '100 0', opacity: 0 }], { ...o, duration: 700 });
      root.animate([{ transform: 'scale(1)' }, { transform: 'scale(1.07)', offset: .3 }, { transform: 'scale(1)' }], { ...o, duration: 450, easing: 'ease-out' });
    } else {
      root.animate([0, -5, 5, -4, 3, -1, 0].map((x) => ({ transform: `translateX(${x}px)` })), { ...o, duration: 420 });
    }
  }
</script>

<span class="ring tone-{ring.tone}" class:on={ring.online} class:hero class:chg={ring.charging} bind:this={root}
  style:--size={`${size}px`} data-ring={key || undefined} aria-hidden="true">
  <svg class="arc" viewBox="0 0 100 100">
    <circle class="track" cx="50" cy="50" {r} stroke-width={sw} />
    <circle class="fill" cx="50" cy="50" {r} pathLength="100" stroke-width={arcW} style:stroke-dasharray={dash(ring.fill)} />
    <circle class="fx" cx="50" cy="50" {r} pathLength="100" stroke-width={sw * 1.15} bind:this={fx} />
  </svg>
  {#if ring.charging}
    <svg class="orbit" viewBox="0 0 100 100"><circle cx="50" cy={50 - r} r={Math.max(3.2, sw * 1.05)} /></svg>
    <span class="bolt"><Icon name="wake" size={Math.max(10, Math.round(size * 0.2))} stroke={2.4} /></span>
  {/if}
  {#if state === 'busy'}
    <svg class="sweep" viewBox="0 0 100 100"><circle cx="50" cy="50" {r} pathLength="100" stroke-width={sw} /></svg>
  {/if}
  <span class="glyph"><DeviceGlyph {pic} px={Math.round(size - 2 * px - Math.max(4, size * 0.08))} {icon} size={Math.round(size * (hero ? 0.34 : 0.4))} stroke={hero ? 1.6 : 1.8} /></span>
  {#if state === 'failed'}<span class="tick"><Icon name="close" size={Math.max(9, Math.round(size * 0.18))} stroke={3} /></span>{/if}
</span>

<style>
  .ring {
    --c: var(--offline);
    position: relative; display: inline-grid; place-items: center; width: var(--size); height: var(--size); flex: none;
    border-radius: 50%; isolation: isolate;
  }
  .ring::before {
    /* "lit": a soft glow behind the glyph while online (opacity only) */
    content: ''; position: absolute; inset: 8%; border-radius: 50%; z-index: -1;
    background: radial-gradient(circle, color-mix(in srgb, var(--live) 16%, transparent) 0%, transparent 70%);
    opacity: 0; transition: opacity var(--dur-smooth) ease-out;
  }
  .ring.on::before { opacity: 1; }
  .tone-live { --c: var(--live); }
  .tone-warn { --c: var(--warn); }
  .tone-bad { --c: var(--bad); }
  .tone-off { --c: var(--offline); }
  svg { position: absolute; inset: 0; width: 100%; height: 100%; overflow: visible; }
  circle { fill: none; }
  .arc { transform: rotate(-90deg); }
  .track { stroke: var(--line); }
  .fill {
    stroke: var(--c); stroke-linecap: round;
    transition: stroke-dasharray var(--dur-smooth) var(--ease-smooth), stroke var(--dur-smooth) ease-out, opacity var(--dur-smooth) ease-out;
  }
  .ring:not(.on) .fill { opacity: .55; }
  .fx { stroke: var(--live); opacity: 0; stroke-linecap: round; transform: rotate(180deg); transform-origin: 50% 50%; }
  .glyph { display: grid; place-items: center; color: var(--faint); transition: color var(--dur-smooth) ease-out; }
  .on .glyph { color: var(--text); }
  .glyph :global(.pic) { opacity: .5; transition: opacity var(--dur-smooth) ease-out; }
  .on .glyph :global(.pic) { opacity: 1; }

  /* charging: a dot orbits the ring (own layer, transform only) */
  .orbit { will-change: transform; animation: orbit var(--orbit-period) linear infinite; }
  .orbit circle { fill: var(--live); filter: drop-shadow(0 0 3px var(--live)); }
  .bolt { display: none; position: absolute; right: -2px; bottom: -2px; color: var(--live); background: var(--bg); border-radius: 50%; padding: 2px; }
  @keyframes orbit { to { transform: rotate(360deg); } }

  /* busy: a short bright segment sweeps around */
  .sweep { will-change: transform; animation: orbit 900ms linear infinite; }
  .sweep circle { stroke: var(--text); stroke-dasharray: 16 84; stroke-linecap: round; opacity: .9; }

  .tick {
    position: absolute; right: -3px; bottom: -3px; display: grid; place-items: center; padding: 2px; border-radius: 50%;
    background: var(--danger); color: #fff; animation: pop var(--dur-bouncy) var(--ease-bouncy);
  }
  @keyframes pop { from { transform: scale(0); } }

  @media (prefers-reduced-motion: reduce) {
    .orbit { display: none; }
    .bolt { display: grid; }
    .sweep { animation: none; }
    .sweep circle { stroke-dasharray: 30 70; opacity: .6; }
  }
</style>
