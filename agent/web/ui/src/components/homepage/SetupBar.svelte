<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // "Set up Orbit", a bar at the top of Home after first-run setup (docs/ONBOARDING.md 5; lib/setupbar.ts): every
  // shown feature this computer has, one at a time, with its icon, name, line and "3 of 14". Off: Turn on (the
  // Features page's switch, lib/features.svelte.ts switchShown; one that sets up first says Set up and opens its
  // page) or I don't want it. On: Keep it or I don't want it (turns it off). Back goes one step back, Later puts the
  // bar away (Home's count chip brings it back where it left off). After the last feature, "Finishing up Orbit" fills
  // its line, then Done closes the bar for good. In the page, not over it: Home stays usable around it.
  import { tick } from 'svelte';
  import { fade } from 'svelte/transition';
  import Icon from '../Icon.svelte';
  import { offNow, switchShown } from '../../lib/features.svelte';
  import type { ShownHere } from '../../lib/featuregroups';
  import { countHere, countLine, stepKind } from '../../lib/setupbar';
  import { backBar, bar, decided, doneBar, laterBar } from '../../lib/setupbar.svelte';
  import { host } from '../../lib/session.svelte';
  import { openSheet, reduced } from '../../lib/ui.svelte';

  let { steps }: { steps: ShownHere[] } = $props();

  const FINISH_MS = 1400;
  const at = $derived(Math.min(bar.at, steps.length));
  const step = $derived(at < steps.length ? steps[at] : null);
  const off = $derived(offNow());
  const kind = $derived(step ? stepKind(step, off) : 'off');
  const ms = (n: number) => (reduced() ? 0 : n);
  let busy = $state(false), finishing = $state(false), box = $state<HTMLElement>();

  // the last step: a short moment that fills the line, then Done (at once with reduced motion)
  $effect(() => {
    if (step) return;
    finishing = true;
    const t = setTimeout(() => { finishing = false; }, ms(FINISH_MS));
    return () => clearTimeout(t);
  });

  const open = (to: string) => openSheet('settings', to);
  // after a step the keyboard stays in the bar: on the next step's first button
  async function moved() {
    if (!box?.contains(document.activeElement)) return;
    await tick();
    box?.querySelector<HTMLElement>('[data-first]')?.focus();
  }
  async function act(fn: () => Promise<boolean> | boolean) {
    if (!step || busy) return;
    const id = step.id;
    busy = true;
    try { if (await fn()) { decided(id, steps); moved(); } } finally { busy = false; }
  }
  const turnOn = () => act(() => switchShown(step!, true, open));
  // Set up: its page opens (the same switch does that), and the step counts as handled
  const setUp = () => act(async () => { await switchShown(step!, true, open); return true; });
  const keep = () => act(() => true);
  const notWanted = () => act(() => (kind === 'on' ? switchShown(step!, false, open) : true));
  const back = () => { backBar(); moved(); };
</script>

<section class="sb" bind:this={box} aria-labelledby="sb-h" transition:fade={{ duration: ms(200) }}>
  <div class="hd">
    <h2 id="sb-h">Set up Orbithread</h2>
    {#if step}<span class="n" aria-label={`Feature ${at + 1} of ${steps.length}`}>{at + 1} of {steps.length}</span>{/if}
    <span class="grow"></span>
    <button type="button" class="ib sm press" onclick={back} disabled={at === 0 || busy} aria-label="Back" title="Back"><Icon name="chevron_left" size={16} /></button>
    <button type="button" class="btn sm ghost press" onclick={laterBar}>Later</button>
  </div>
  <div class="bar" aria-hidden="true"><i class:fill={!step} style:width={step ? `${(at / steps.length) * 100}%` : undefined} style:--fin={`${ms(FINISH_MS)}ms`}></i></div>

  <div aria-live="polite">
  {#key step?.id ?? '-finish'}
    <div class="st" in:fade={{ duration: ms(160) }}>
      {#if step}
        <span class="ic"><Icon name={step.icon} size={18} /></span>
        <div class="tx">
          <h3>{step.name}{#if kind === 'on'}<span class="on"><Icon name="check" size={12} stroke={2.4} />On</span>{/if}</h3>
          <p>{step.line}</p>
        </div>
        <div class="acts">
          {#if kind === 'on'}
            <button type="button" class="btn sm primary press" data-first disabled={busy} onclick={keep}>Keep it</button>
          {:else if kind === 'setup'}
            <button type="button" class="btn sm primary press" data-first disabled={busy} onclick={setUp}>Set up</button>
          {:else}
            <button type="button" class="btn sm primary press" data-first disabled={busy} onclick={turnOn}>Turn on</button>
          {/if}
          <button type="button" class="btn sm press" disabled={busy} onclick={notWanted}>I don’t want it</button>
        </div>
      {:else}
        <span class="ic"><Icon name={finishing ? 'sparkles' : 'check_circle'} size={18} /></span>
        <div class="tx">
          <h3>Finishing up Orbithread</h3>
          <p>{finishing ? 'Putting your choices in place…' : `${countLine(countHere(host.os, off))}. Change them any time in Settings → Features.`}</p>
        </div>
        <div class="acts">
          <button type="button" class="btn sm primary press" data-first disabled={finishing} onclick={doneBar}>Done</button>
        </div>
      {/if}
    </div>
  {/key}
  </div>

  <p class="priv">Orbithread has no cloud. Your information stays on your devices and travels only between them — Orbithread doesn’t send it anywhere or store it anywhere else.</p>
</section>

<style>
  .sb { container-type: inline-size; display: grid; gap: 10px; padding: 12px 14px; border-radius: var(--r-card); background: var(--surface); border: 1px solid color-mix(in srgb, var(--live) 30%, var(--line)); min-width: 0; }
  .hd { display: flex; align-items: center; gap: 8px; min-width: 0; }
  .hd h2 { font-size: 14px; font-weight: 600; }
  .n { font-size: var(--fs-meta); color: var(--muted); font-variant-numeric: tabular-nums; }
  .grow { flex: 1; }
  .bar { height: 3px; border-radius: 999px; background: var(--raised); overflow: hidden; }
  .bar i { display: block; height: 100%; background: var(--live); border-radius: inherit; transition: width var(--dur-snappy) ease-out; }
  .bar i.fill { width: 100%; animation: fill var(--fin) ease-out; }
  @keyframes fill { from { width: 0; } }
  .st { display: flex; align-items: center; gap: 10px 12px; flex-wrap: wrap; min-width: 0; }
  .ic { display: grid; place-items: center; width: 34px; height: 34px; border-radius: 11px; background: var(--raised); color: var(--live); flex: none; }
  .tx { flex: 1 1 220px; min-width: 0; }
  h3 { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; font-size: var(--fs-body); font-weight: 600; }
  .on { display: inline-flex; align-items: center; gap: 3px; padding: 1px 7px; border-radius: 999px; font-size: 11px; font-weight: 600; color: var(--live); background: color-mix(in srgb, var(--live) 14%, transparent); }
  .tx p { font-size: var(--fs-meta); color: var(--muted); margin-top: 2px; }
  .acts { display: flex; gap: 8px; flex-wrap: wrap; }
  .priv { font-size: 11.5px; line-height: 1.45; color: var(--faint); border-top: 1px solid var(--line); padding-top: 8px; }
  /* a narrow window: the buttons under the words, side by side across */
  @container (max-width: 420px) {
    .acts { width: 100%; }
    .acts .btn { flex: 1; }
  }
  @media (prefers-reduced-motion: reduce) {
    .bar i { transition: none; }
    .bar i.fill { animation: none; }
  }
</style>
