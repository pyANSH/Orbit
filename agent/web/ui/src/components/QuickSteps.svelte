<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Quick start, the slideshow's last step: seven things worth doing, each ticked from real data (a paired phone,
  // modules, shortcuts) or from having tried it (permissions seen, palette opened, phone rung, a screen opened —
  // guide.marks), each with a one-click button that opens the setting or flow.
  import { onMount } from 'svelte';
  import Icon from './Icon.svelte';
  import OrbitRing from './OrbitRing.svelte';
  import { quickSteps, type StepId, type StepState } from '../lib/guide';
  import { host } from '../lib/session.svelte';
  import { devices, extra, findPhone, loadScenes, mods, selfId } from '../lib/store.svelte';
  import { guide, markDone, openPalette, openSheet } from '../lib/ui.svelte';
  import type { RingModel } from '../lib/ring';

  const steps = $derived(quickSteps({ devices: devices(), selfId: selfId(), mods: mods(), scenes: extra.scenes?.length ?? 0, marks: guide.marks }));
  const done = $derived(steps.filter((s) => s.done).length);
  const all = $derived(done === steps.length);
  const ring = $derived<RingModel>({ fill: done / steps.length, tone: 'live', thin: false, charging: false, online: true, level: (done / steps.length) * 100, label: '' });

  const TEXT: Record<StepId, { icon: string; title: string; hint: string; go: string }> = $derived({
    phone: { icon: 'phone', title: 'Pair your phone', hint: 'Calls, texts, notifications and Find my phone.', go: 'Pair' },
    perms: { icon: 'shield', title: 'Set all permissions at once', hint: `What each phone and PC may do on ${host.here}: allow, ask or deny.`, go: 'Open' },
    ring: { icon: 'bell', title: 'Ring your phone', hint: 'For when it’s under a cushion somewhere.', go: 'Ring' },
    palette: { icon: 'search', title: `Press ${host.mod} K`, hint: 'Type “lock laptop” or “sleep desk in 30”.', go: 'Try it' },
    modules: { icon: 'call', title: 'Turn on calls & notifications', hint: 'They stay off until you want them.', go: 'Open' },
    shortcut: { icon: 'sleep', title: 'Make a shortcut', hint: 'One tap for “Goodnight”: lock, mute, sleep.', go: 'Create' },
    remote: { icon: 'monitor', title: 'Use another PC from here', hint: 'Its whole screen, or one window.', go: 'Open' },
  });
  const NEED: Record<string, string> = { phone: 'Pair your phone first.', pc: 'Pair another PC that runs Orbithread first.', labs: 'Turn on Screen view in Settings → Screen sharing.' };
  const NEED_GO: Record<string, string> = { pc: 'Pair', labs: 'Turn on' };

  function act(s: StepState) {
    if (s.need === 'pc') return openSheet('settings', 'pair');
    if (s.need === 'labs') return openSheet('settings', 'screen-view');
    switch (s.id) {
      case 'phone': return openSheet('settings', 'pair');
      case 'perms': markDone('perms'); return openSheet('settings', 'perms');
      case 'ring': findPhone(); markDone('ring'); return;
      case 'palette': return openPalette('');
      case 'modules': return openSheet('settings', 'modules');
      case 'shortcut': return openSheet('shortcuts');
      case 'remote': return openPalette('remote ');
    }
  }

  onMount(() => { if (extra.scenes === null) loadScenes(); });
</script>

<div class="qs">
  <section class="hero">
    <div class="ringwrap" class:all>
      <OrbitRing {ring} icon={all ? 'check' : 'orbit'} size={64} state={all ? 'done' : ''} />
    </div>
    <div class="ht">
      <p class="count"><b>{done}</b> of {steps.length} done</p>
      <p class="muted">{all ? 'You’re all set. Everything’s in orbit.' : 'Each one opens the right place. Come back any time: Settings → About.'}</p>
    </div>
  </section>

  <ol class="steps">
    {#each steps as s, k (s.id)}
      {@const tx = TEXT[s.id]}
      <li class="step" class:done={s.done} class:wait={!!s.need}>
        <span class="mark" aria-hidden="true">
          {#if s.done}<Icon name="check" size={15} stroke={3} />{:else}<Icon name={tx.icon} size={16} />{/if}
        </span>
        <span class="grow">
          <b>{tx.title}</b>
          <small>{s.done ? 'Done' : s.need ? NEED[s.need] : tx.hint}</small>
        </span>
        {#if s.done}
          <span class="sr">done</span>
          {#if s.id === 'ring' || s.id === 'palette' || s.id === 'remote' || s.id === 'perms'}
            <button type="button" class="btn ghost sm press" onclick={() => act(s)} aria-label={`${tx.title} again`}>{s.id === 'perms' ? 'Open' : 'Again'}</button>
          {/if}
        {:else if s.need === 'phone'}
          <button type="button" class="btn sm press" disabled aria-label={`${tx.go}: pair your phone first`}>{tx.go}</button>
        {:else}
          <button type="button" class="btn sm press" class:primary={k === steps.findIndex((x) => !x.done && !x.need)} onclick={() => act(s)} aria-label={`${s.need ? NEED_GO[s.need] : tx.go}: ${tx.title}`}>
            {s.need ? NEED_GO[s.need] : tx.go}<Icon name="arrow_right" size={14} />
          </button>
        {/if}
      </li>
    {/each}
  </ol>
</div>

<style>
  .qs { display: grid; gap: 10px; text-align: left; }
  .hero { display: flex; align-items: center; gap: 14px; padding: 2px 4px; }
  .ringwrap { flex: none; display: grid; }
  .ringwrap.all { animation: bump var(--dur-bouncy) var(--ease-bouncy); }
  @keyframes bump { from { transform: scale(.85); } }
  .ht { min-width: 0; display: grid; gap: 2px; }
  .count { font-size: var(--fs-meta); color: var(--live); font-weight: 500; letter-spacing: .02em; }
  .count b { font-weight: 700; }
  .ht .muted { font-size: 13px; line-height: 1.4; }

  .steps { list-style: none; padding: 0; display: grid; gap: 0; background: var(--surface); border: 1px solid var(--line); border-radius: var(--r-card); overflow: hidden; }
  .step {
    display: flex; align-items: center; gap: 12px; padding: 10px 14px; min-height: 56px;
    animation: rise var(--dur-smooth) var(--ease-smooth) both;
  }
  .step + .step { border-top: 1px solid var(--line); }
  .step:nth-child(2) { animation-delay: 40ms; } .step:nth-child(3) { animation-delay: 80ms; } .step:nth-child(4) { animation-delay: 120ms; }
  .step:nth-child(5) { animation-delay: 160ms; } .step:nth-child(6) { animation-delay: 200ms; } .step:nth-child(7) { animation-delay: 240ms; }
  @keyframes rise { from { opacity: 0; transform: translateY(8px); } }
  .mark {
    flex: none; display: grid; place-items: center; width: 32px; height: 32px; border-radius: 50%;
    background: var(--raised); color: var(--muted); transition: background-color var(--dur-smooth), color var(--dur-smooth);
  }
  .done .mark { background: var(--live); color: var(--accent-text); animation: pop var(--dur-bouncy) var(--ease-bouncy); }
  @keyframes pop { from { transform: scale(.4); } }
  .grow { flex: 1; min-width: 0; }
  .grow b { display: block; font-weight: 500; }
  .grow small { display: block; color: var(--muted); font-size: var(--fs-meta); line-height: 1.4; }
  .done .grow b { color: var(--muted); }
  .done .grow small { color: var(--live); }
  .wait .grow small { color: var(--faint); }
  @media (prefers-reduced-motion: reduce) { .step, .ringwrap.all, .done .mark { animation: none; } }
</style>
