<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // The full changelog: the release notes (lib/guide.ts RELEASES), newest first, one line per item. A link from the
  // slideshow (Tour), which is what opens by itself after an update; opening it marks this version seen too.
  import { onMount } from 'svelte';
  import Icon from './Icon.svelte';
  import Sheet from './Sheet.svelte';
  import { RELEASES, cmpVersion, parseVersion, unseen } from '../lib/guide';
  import { KG, load, save } from '../lib/prefs';
  import { session } from '../lib/session.svelte';
  import { openGuide, ui } from '../lib/ui.svelte';

  const cur = session.boot?.version || '';
  const prev = ui.sheetArg || String(load(KG.seenVersion, '') || '');
  // the notes for this version and older (a dev build without a version shows them all)
  const list = parseVersion(cur) ? RELEASES.filter((r) => cmpVersion(r.v, cur) <= 0) : RELEASES;
  const fresh = new Set(parseVersion(prev) ? unseen(prev, cur).map((r) => r.v) : []);
  const [top, ...rest] = list.length ? list : RELEASES;

  onMount(() => { if (parseVersion(cur) && cmpVersion(cur, prev) > 0) save(KG.seenVersion, cur); });
</script>

{#snippet items(r: (typeof RELEASES)[number])}
  <ul class="items">
    {#each r.items as it, k (k)}
      <li><span class="ic"><Icon name={it.icon} size={15} /></span><span>{it.text}</span></li>
    {/each}
  </ul>
{/snippet}

<Sheet title="Changelog">
  <div class="wn">
    <section class="hero" aria-labelledby="wn-top">
      <div class="art" aria-hidden="true">
        <span class="dev a"><Icon name="pc" size={22} /></span>
        <span class="flow"><i></i><i></i><i></i></span>
        <span class="dev b"><Icon name="laptop" size={22} /></span>
        <span class="win"><Icon name="app_window" size={14} /></span>
      </div>
      <p class="ver"><span class="pill">Orbithread {top.v}</span>{#if fresh.has(top.v)}<span class="pill new">New</span>{:else}<span class="pill soft">Latest</span>{/if}</p>
      <h3 id="wn-top">{top.title}</h3>
      {@render items(top)}
      <button type="button" class="btn primary press see" onclick={() => openGuide('new')}><Icon name="play" size={15} />See it in action</button>
    </section>

    {#each rest as r (r.v)}
      <section class="rel" aria-labelledby={`wn-${r.v}`}>
        <h3 class="rh" id={`wn-${r.v}`}><span class="pill">{r.v}</span>{r.title}{#if fresh.has(r.v)}<span class="pill new">New</span>{/if}</h3>
        {@render items(r)}
      </section>
    {/each}

    <p class="foot muted">
      {cur ? `You’re on Orbithread ${cur}. ` : ''}Updates spread across your devices by themselves, signed.
      <button type="button" class="link" onclick={() => openGuide('start')}>Quick start</button>
    </p>
  </div>
</Sheet>

<style>
  .wn { display: grid; gap: 14px; padding-top: 4px; }
  .hero {
    position: relative; overflow: hidden; display: grid; gap: 10px; padding: 18px; border-radius: var(--r-card); border: 1px solid var(--line);
    background: radial-gradient(110% 120% at 100% 0%, color-mix(in srgb, var(--live) 16%, var(--surface)), var(--surface) 62%);
  }
  .art { display: flex; align-items: center; gap: 10px; margin-bottom: 2px; position: relative; width: max-content; }
  .dev { display: grid; place-items: center; width: 44px; height: 44px; border-radius: 14px; background: var(--raised); border: 1px solid var(--line); color: var(--text); }
  .dev.b { color: var(--live); }
  .flow { display: flex; gap: 5px; }
  .flow i { width: 5px; height: 5px; border-radius: 50%; background: var(--live); opacity: .25; animation: flow 1.4s var(--ease-smooth) infinite; }
  .flow i:nth-child(2) { animation-delay: .18s; } .flow i:nth-child(3) { animation-delay: .36s; }
  @keyframes flow { 30% { opacity: 1; transform: translateY(-2px); } 60%, 100% { opacity: .25; transform: none; } }
  .win {
    position: absolute; left: 13px; top: 13px; display: grid; place-items: center; width: 22px; height: 18px; border-radius: 5px;
    background: var(--live); color: var(--accent-text); animation: hop 2.8s var(--ease-smooth) infinite;
  }
  @keyframes hop {
    0%, 15% { transform: none; opacity: 0; } 22% { opacity: 1; transform: translateY(-4px); }
    55% { transform: translate(87px, -4px); opacity: 1; } 65%, 85% { transform: translate(87px, 0); opacity: 1; } 100% { transform: translate(87px, 0); opacity: 0; }
  }
  .ver { display: flex; gap: 6px; }
  .pill { display: inline-flex; align-items: center; height: 20px; padding: 0 8px; border-radius: 999px; font-size: 11px; font-weight: 600; background: var(--raised); color: var(--muted); }
  .pill.new { background: var(--live); color: var(--accent-text); }
  .pill.soft { background: color-mix(in srgb, var(--live) 16%, transparent); color: var(--live); }
  h3 { font-size: 19px; font-weight: 650; letter-spacing: -.015em; }
  .see { justify-self: start; margin-top: 4px; }

  .items { list-style: none; padding: 0; display: grid; gap: 2px; }
  .items li { display: flex; align-items: center; gap: 10px; min-height: 34px; font-size: 13.5px; line-height: 1.35; }
  .ic { flex: none; display: grid; place-items: center; width: 28px; height: 28px; border-radius: 9px; background: color-mix(in srgb, var(--live) 12%, var(--raised)); color: var(--live); }

  .rel { display: grid; gap: 8px; padding: 14px 16px; border-radius: var(--r-card); background: var(--surface); }
  .rh { display: flex; align-items: center; gap: 8px; font-size: 15px; font-weight: 600; }
  .rel .ic { background: var(--raised); color: var(--muted); }

  .foot { font-size: 12.5px; text-align: center; padding: 2px 8px 10px; line-height: 1.5; }
  .link { color: var(--live); font-weight: 500; margin-left: 4px; }
  .link:hover { text-decoration: underline; }
  @media (prefers-reduced-motion: reduce) { .win { animation: none; transform: translate(87px, 0); } .flow i { animation: none; opacity: .6; } }
</style>
