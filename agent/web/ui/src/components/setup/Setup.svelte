<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // First-run setup (docs/ONBOARDING.md 1): two pages. "What do you want to use Orbit for?": the feature groups as
  // cards to pick (lib/featuregroups.ts; Everyday picked on the first run, what's on now when run again) with three
  // quick picks, then this PC: "Is this your home network?", only the permissions this OS is missing and only what
  // failed (with its Fix) that the picked features need, and "Away from home (optional)" folded. Continue and Later
  // apply the pick with the Features page's switch call (the first run: picked on, the rest off; run again: only what
  // the person changed); when that fails it says so and keeps the pick.
  // "Add your phone": the QR; once a phone pairs, "✓ <phone> is connected", the connection check runs by itself and
  // speaks only about a failure; then Open Orbit. Nothing blocks: Continue is always on,
  // Later closes setup at any time. Checks run again every 3 s while page 1 waits on something, and when the window
  // comes back (from System Settings).
  import { onMount, untrack } from 'svelte';
  import { fade, fly } from 'svelte/transition';
  import Icon from '../Icon.svelte';
  import PairCode from '../PairCode.svelte';
  import CheckRow from './CheckRow.svelte';
  import FirstPerms from './FirstPerms.svelte';
  import SetupAgents from './SetupAgents.svelte';
  import { isPhone } from '../../lib/devices';
  import { featuresHere, offOf } from '../../lib/features';
  import { loadFeatures, setFeatures } from '../../lib/features.svelte';
  import {
    EVERYDAY, QUICK_PICKS, chosenOf, groupState, groupsHere, pickOf, rowNeeded, sameSet, setupChanges, startChoice, toggleGroup,
  } from '../../lib/featuregroups';
  import { ASK_WHY, AWAY_HOW, askLine } from '../../lib/homefirst';
  import { loadAway } from '../../lib/away.svelte';
  import { loadPaired } from '../../lib/paired.svelte';
  import { KG, save } from '../../lib/prefs';
  import { host, session } from '../../lib/session.svelte';
  import { devices, live, loadDevices, openUrl } from '../../lib/store.svelte';
  import { closeSheet, guide, reduced, setOnboarded, ui } from '../../lib/ui.svelte';
  import {
    PAGES, PAGE_TITLE, awayRows, getSetup, homeLine, homeQuestion, mergeChecks, newPhone, pageOnePoll, pageOneRows, runFix, runTest,
    testFailures, testRow, type Check, type SetupInfo, type TestResult,
  } from '../../lib/setup';

  let { info = null }: { info?: SetupInfo | null } = $props();

  // openSheet('onboarding', 'phone') starts on "Add your phone" (Shared mouse and keyboard's "Add a phone")
  let i = $state(ui.sheetArg === 'phone' ? 1 : 0), dir = $state(1);
  let checks = $state<Check[] | null>(null), loadErr = $state(''), awayOnHere = $state<boolean | null>(null);
  let fixing = $state<Record<string, boolean>>({}), fixErr = $state<Record<string, string>>({});
  let results = $state<TestResult[] | null>(null), testing = $state(false), testErr = $state('');
  let paired = $state(''), awayOpen = $state(false), missing = $state(0);
  const page = $derived(PAGES[i]);
  const q = $derived(homeQuestion(checks));
  const home = $derived(homeLine(checks));
  const lan = $derived(checks?.find((c) => c.id === 'lan') || null);
  const rows = $derived(pageOneRows(checks, (id) => rowNeeded(id, choice)));
  const ts = $derived(awayRows(checks));
  const fails = $derived(testFailures(results).filter((r) => r.name === paired)); // about the phone just paired only
  const ms = (n: number) => (reduced() ? 0 : n);

  // ---- what to use Orbit for: the pick (a set of feature ids) ----
  const firstRun = untrack(() => !guide.onboarded); // About → Run setup again starts from what's on now
  const groups = $derived(groupsHere(host.os));
  // what's on comes with the config event; GET /api/features (loadFeatures) makes sure before the pick starts from it
  let start = untrack(() => startChoice(host.os, offOf(live.config), firstRun));
  let choice = $state<Set<string>>(new Set(start)), picked = $state(untrack(() => i === 0)), touched = false; // picked: page 1 was shown, so its pick applies
  let applying = $state(false), applyErr = $state(''), later = $state<string[]>([]);
  // the choice is the agent's switches (parts); what failed or waits for its setup is named by its own name
  const nameOf = (id: string) => featuresHere(host.os).find((f) => f.id === id)?.name || id;
  const list = (ids: string[]) => (ids.length < 2 ? ids.map(nameOf).join('') : `${ids.slice(0, -1).map(nameOf).join(', ')} and ${nameOf(ids[ids.length - 1])}`);
  onMount(() => {
    loadFeatures().finally(() => {
      start = startChoice(host.os, offOf(live.config), firstRun);
      if (!touched) choice = new Set(start);
    });
  });
  function pick(next: Set<string>) { touched = true; choice = next; applyErr = ''; }
  // apply: the pick, by the Features page's switch call (lib/features.svelte.ts setFeatures). false: something
  // failed; the error says what, and the pick stays for another try.
  async function apply(): Promise<boolean> {
    if (!picked || applying) return !applying;
    const r = setupChanges(host.os, offOf(live.config), start, choice, firstRun);
    later = r.later;
    if (!r.changes.length) return true;
    applying = true;
    applyErr = '';
    const failed = await setFeatures(r.changes);
    applying = false;
    if (!failed.length) return true;
    applyErr = `Orbithread couldn’t change ${list(failed)}. Your choice is kept: try again, or skip this and change them later in Settings → Features.`;
    return false;
  }
  async function next() { if (await apply()) go(1); }
  async function close() { if (await apply()) finish(); }
  // what this PC still asks for below the cards (the home network question, fixes, permissions): the bar points to it,
  // since a long page may hide it
  const todo = $derived((q ? 1 : 0) + rows.length + missing);
  const toPC = () => document.getElementById('setup-pc')?.scrollIntoView({ behavior: reduced() ? 'auto' : 'smooth', block: 'start' });
  function skip() { picked = false; applyErr = ''; if (page === 'pc') go(1); else finish(); }

  // the agent's first answer (Onboarding fetched it)
  $effect(() => { if (info && !checks) { checks = info.checks; awayOnHere = info.away ?? null; } });

  let inflight: Promise<void> | null = null;
  function refresh(): Promise<void> {
    if (inflight) return inflight;
    inflight = (async () => {
      try {
        const r = await getSetup();
        if (r) { checks = r.checks; awayOnHere = r.away ?? null; loadErr = ''; }
      } catch (e) { loadErr = (e as Error).message; }
      inflight = null;
    })();
    return inflight;
  }

  async function fix(c: Check, f = c.fix) {
    if (!f || fixing[c.id]) return;
    fixing[c.id] = true;
    delete fixErr[c.id];
    const r = await runFix(f.id);
    if (r.ok) { if (r.checks?.length) checks = mergeChecks(checks, r.checks); if (c.id === 'lan') loadAway(); }
    else fixErr[c.id] = r.error || 'That didn’t work';
    fixing[c.id] = false;
  }

  async function test() {
    if (testing) return;
    testing = true;
    testErr = '';
    try { results = await runTest(); } catch (e) { testErr = (e as Error).message; }
    testing = false;
  }

  function go(to: number) {
    if (to < 0 || to >= PAGES.length || to === i) return;
    dir = to > i ? 1 : -1;
    i = to;
    if (to === 0) picked = true;
  }

  // page 1 checks again on entering and every 3 s while something on it waits
  $effect(() => { if (page === 'pc') untrack(() => refresh()); });
  $effect(() => {
    if (page !== 'pc' || !pageOnePoll(checks, (id) => rowNeeded(id, choice))) return;
    const t = setInterval(() => { if (document.visibilityState === 'visible') refresh(); }, 3000);
    return () => clearInterval(t);
  });

  // page 2: a newly paired phone (PairCode, the paired list, the devices store) → "✓ <name> is connected" and the
  // connection check, by itself
  let before: Set<string> | null = null, beforeDev: Set<string> | null = null;
  const phoneIds = () => new Set(devices().filter((d) => isPhone(d) && d.source === 'report').map((d) => d.id));
  function gotPhone(name: string) {
    if (paired) return;
    paired = name;
    loadDevices(true);
    setTimeout(test, ms(1500) || 300); // give the phone a moment to report in
  }
  $effect(() => {
    if (page !== 'phone') return;
    let stop = false;
    untrack(() => {
      beforeDev = phoneIds();
      loadPaired().then((l) => { if (!stop) before = new Set(l.map((p) => p.id)); });
    });
    const t = setInterval(async () => {
      if (!before || paired) return;
      const p = newPhone(before, await loadPaired());
      if (p && !stop) gotPhone(p.name);
    }, 3000);
    return () => { stop = true; clearInterval(t); };
  });
  $effect(() => {
    if (page !== 'phone' || !beforeDev || paired) return;
    const d = devices().find((x) => isPhone(x) && x.source === 'report' && !beforeDev!.has(x.id));
    if (d) gotPhone(d.name || 'Your phone');
  });

  onMount(() => {
    const back = () => { if (document.visibilityState === 'visible' && page === 'pc') refresh(); };
    addEventListener('focus', back);
    document.addEventListener('visibilitychange', back);
    return () => { removeEventListener('focus', back); document.removeEventListener('visibilitychange', back); };
  });

  // this version's notes count as seen: What's new is for updates, not the first run
  function done() { setOnboarded(); save(KG.seenVersion, session.boot?.version || ''); }
  function finish() { done(); closeSheet(); }
  const DETAILS = 'https://github.com/pyANSH/Orbit/blob/main/docs/TRANSPARENCY.md';
  const failHint = (r: TestResult) => (r.via === 'lan' || !r.ip.startsWith('100.') ? 'Check that the phone is on the same Wi-Fi with Orbithread open.' : 'Check that Orbithread is open on the phone.');
</script>

<div class="ob" role="dialog" aria-modal="true" aria-label="Set up Orbithread">
  <div class="dots" aria-label={`Page ${i + 1} of ${PAGES.length}: ${PAGE_TITLE[page]}`}>
    {#each PAGES as p, k (p)}<i class:on={k <= i} class:cur={k === i}></i>{/each}
  </div>
  {#key i}
    <div class="pane" class:pick={page === 'pc'} in:fly={{ x: 30 * dir, duration: ms(300), delay: ms(120) }} out:fade={{ duration: ms(100) }}>
      {#if page === 'pc'}
        <h1>{PAGE_TITLE.pc}</h1>
        <p class="muted">Pick what you’d like. You can change it any time in Settings.</p>
        <div class="picks" role="group" aria-label="Quick picks">
          {#each QUICK_PICKS as p (p.id)}
            {@const s = pickOf(p, host.os)}
            <button type="button" class="chip press" aria-pressed={sameSet(choice, s)} onclick={() => pick(s)}>{p.label}</button>
          {/each}
        </div>
        <ul class="gcards" aria-label="What to use Orbithread for">
          {#each groups as g (g.id)}
            {@const st = groupState(g, choice)}
            {@const n = chosenOf(g, choice)}
            <li>
              <button type="button" class="gc press" data-state={st} aria-pressed={st === 'all' ? 'true' : st === 'some' ? 'mixed' : 'false'}
                onclick={() => pick(toggleGroup(g, choice))}>
                <span class="gi" aria-hidden="true"><Icon name={g.icon} size={20} /></span>
                <span class="gx">
                  <b>{g.name}{#if g.id === EVERYDAY}<span class="tag">Always useful</span>{/if}</b>
                  <small>{g.line}</small>
                  <small class="has">{st === 'some' ? `${n.length} of ${g.features.length}: ${n.map((f) => f.name).join(', ')}` : g.features.map((f) => f.name).join(' · ')}</small>
                </span>
                <span class="tick" aria-hidden="true">{#if st === 'all'}<Icon name="check" size={14} stroke={3} />{:else if st === 'some'}<i class="part"></i>{/if}</span>
              </button>
            </li>
          {/each}
        </ul>
        {#if applyErr}
          <div class="apply" role="alert"><p>{applyErr}</p><button type="button" class="btn sm ghost press" onclick={skip}>Skip for now</button></div>
        {/if}
        <h2 class="sub" id="setup-pc">{host.Here}</h2>
        <div class="card list" aria-live="polite">
          {#if checks === null}
            <CheckRow state={loadErr ? 'unknown' : 'checking'} title={loadErr ? 'Couldn’t check' : 'Checking…'} detail={loadErr} />
          {:else if q}
            <div class="ask" id="setup-home">
              <span class="ai"><Icon name="wifi" size={18} /></span>
              <span class="grow"><b>{askLine({ name: q.network || '', wired: !!q.wired })}</b><small>{ASK_WHY}</small>
                {#if fixErr.lan}<small class="err" role="alert">{fixErr.lan}</small>{/if}</span>
              <span class="yn">
                <button type="button" class="btn sm primary press" disabled={fixing.lan} onclick={() => fix(q, q.fix)}>{#if fixing.lan}<span class="spin"></span>{/if}Yes</button>
                <button type="button" class="btn sm press" disabled={fixing.lan} onclick={() => fix(q, q.no)}>Not here</button>
              </span>
            </div>
          {:else if home}
            <CheckRow state="ok" title="Home network" detail={home.network ? `${home.network} · your phone and other PCs connect here` : 'Your phone and other PCs connect here'} />
          {:else if lan && !lan.optional && !lan.fix}
            <CheckRow state="unknown" title="Home network" detail={lan.detail} />
          {/if}
          {#each rows as c (c.id)}
            <CheckRow state={c.state} title={c.title} detail={c.detail} fix={c.fix?.label} busy={fixing[c.id]} error={fixErr[c.id]} onfix={() => fix(c)} />
          {/each}
          {#if checks && !q && !home && !(lan && !lan.optional && !lan.fix) && !rows.length && !missing}
            <CheckRow state="ok" title={`${host.Here} is ready`} />
          {/if}
        </div>
        <FirstPerms missingOnly bind:missing need={(id) => rowNeeded(id, choice)} />
        <SetupAgents />
        <div class="away card">
          {#if awayOnHere}
            <div class="arow" id="setup-away"><Icon name="globe" size={16} /><span class="at">Away from home: on</span></div>
          {:else}
            <button type="button" class="arow press" id="setup-away" aria-expanded={awayOpen} onclick={() => (awayOpen = !awayOpen)}>
              <Icon name="globe" size={16} /><span class="at">Away from home<span class="opt">optional</span></span>
              <Icon name={awayOpen ? 'chevron_up' : 'chevron_down'} size={15} />
            </button>
            {#if awayOpen}
              <div class="ahow">
                <p>Orbithread works on your home network as it is. To reach your devices from anywhere, and to get left-behind alerts and agent machines, add Tailscale (free).</p>
                <p>{AWAY_HOW}</p>
              </div>
              {#each ts.filter((c) => c.state !== 'ok' && c.fix) as c (c.id)}
                <CheckRow state="unknown" title={c.title} detail={c.detail} fix={c.fix?.label} busy={fixing[c.id]} error={fixErr[c.id]} onfix={() => fix(c)} />
              {/each}
            {/if}
          {/if}
        </div>
        <p class="privacy">Your data stays on your own devices. Nothing is sent to us. <button type="button" class="link" onclick={() => openUrl(DETAILS)}>Details</button></p>
      {:else}
        <h1>{PAGE_TITLE.phone}</h1>
        {#if paired}
          <div class="paired" id="setup-paired">
            <span class="done"><Icon name="check" size={30} stroke={3} /></span>
            <p><b>{paired}</b> is connected</p>
            {#if fails.length}
              <div class="card list" aria-live="polite">
                {#each fails as r ((r.id || r.ip) + r.name)}
                  {@const t = testRow(r)}
                  <CheckRow state="bad" title={t.title} detail={`${t.detail}. ${failHint(r)}`} fix="Try again" busy={testing} onfix={test} />
                {/each}
              </div>
            {:else if testErr}<p class="err">{testErr}</p>{/if}
          </div>
        {:else}
          <p class="muted">No Orbithread on your phone yet? Android: Google Play. iPhone: TestFlight or the Releases page.</p>
          <div class="card"><PairCode auto onpaired={gotPhone} /></div>
        {/if}
        {#if applyErr}
          <div class="apply" role="alert"><p>{applyErr}</p><button type="button" class="btn sm ghost press" onclick={skip}>Skip for now</button></div>
        {/if}
        {#if later.length}<p class="muted note">{list(later)} {later.length === 1 ? 'needs' : 'need'} a short setup first. Turn {later.length === 1 ? 'it' : 'them'} on in Settings → Features.</p>{/if}
        <div class="end">
          <button type="button" class="btn primary wide press" onclick={finish}>Open Orbithread</button>
        </div>
      {/if}
    </div>
  {/key}
  <nav class="bar" class:pick={page === 'pc'}>
    {#if page === 'phone'}
      <button type="button" class="btn ghost press" onclick={() => go(0)}><Icon name="chevron_left" size={16} />Back</button>
    {:else if todo}
      <button type="button" class="btn ghost sm press todo" onclick={toPC}><Icon name="chevron_down" size={14} />{host.Here}: {todo} to check</button>
    {/if}
    <span class="sp"></span>
    <button type="button" class="btn ghost press" disabled={applying} onclick={close}>Later</button>
    {#if page === 'pc'}
      <button type="button" class="btn primary press" id="setup-continue" disabled={applying} onclick={next}>{#if applying}<span class="spin"></span>{/if}Continue<Icon name="arrow_right" size={16} /></button>
    {/if}
  </nav>
</div>

<style>
  .ob {
    position: fixed; inset: 0; z-index: 50; background: var(--bg); display: grid; grid-template-rows: 1fr auto; justify-items: center;
    padding: 40px 16px 14px; overflow-y: auto; view-transition-name: vt-sheet;
  }
  .dots { position: absolute; top: 18px; left: 0; right: 0; display: flex; justify-content: center; gap: 6px; }
  .dots i { width: 6px; height: 6px; border-radius: 3px; background: var(--line); transition: width var(--dur-smooth) var(--ease-smooth), background-color var(--dur-smooth); }
  .dots i.on { background: color-mix(in srgb, var(--live) 45%, var(--line)); }
  .dots i.cur { background: var(--live); width: 18px; }
  .pane { grid-row: 1; grid-column: 1; align-self: center; width: min(460px, 100%); display: grid; justify-items: center; gap: 12px; text-align: center; padding: 4px 0 12px; }
  .pane.pick { width: min(680px, 100%); }
  .pane.pick > :global(:not(h1, .muted, .picks, .gcards, .apply)) { max-width: 460px; }
  h1 { font-size: 22px; font-weight: 600; letter-spacing: -.01em; }
  .muted { font-size: 14px; line-height: 1.5; max-width: 46ch; color: var(--muted); }
  .card { width: 100%; border-radius: var(--r-card); background: var(--surface); }
  .list { overflow: hidden; }
  .ask { display: flex; align-items: center; gap: 12px; padding: 12px 14px; text-align: left; flex-wrap: wrap; }
  .ask + :global(.cr) { border-top: 1px solid var(--line); }
  .ai { display: grid; place-items: center; width: 32px; height: 32px; border-radius: 10px; background: color-mix(in srgb, var(--live) 16%, var(--raised)); color: var(--live); flex: none; }
  .grow { flex: 1; min-width: 0; display: grid; gap: 2px; }
  .grow small { color: var(--muted); font-size: var(--fs-meta); line-height: 1.4; }
  .grow small.err { color: var(--bad); }
  .yn { display: flex; gap: 6px; margin-left: auto; }
  .away { text-align: left; overflow: hidden; }
  .arow { all: unset; box-sizing: border-box; width: 100%; display: flex; align-items: center; gap: 10px; padding: 11px 14px; cursor: default; color: var(--text); }
  button.arow { cursor: pointer; }
  button.arow:hover { background: var(--raised-hover); }
  button.arow:focus-visible { outline: 2px solid var(--live); outline-offset: -2px; }
  .arow > :global(.icon) { color: var(--muted); flex: none; }
  .at { flex: 1; display: flex; align-items: center; gap: 8px; }
  .opt { font-size: 11px; font-weight: 500; padding: 1px 7px; border-radius: 999px; background: var(--raised); color: var(--muted); }
  .ahow { padding: 0 14px 10px 40px; display: grid; gap: 6px; font-size: var(--fs-meta); color: var(--muted); line-height: 1.45; }
  .away :global(.cr) { border-top: 1px solid var(--line); }
  .privacy { font-size: 12.5px; line-height: 1.5; color: var(--muted); }
  .link { all: unset; cursor: pointer; color: var(--live); text-decoration: underline; }
  .link:focus-visible { outline: 2px solid var(--live); outline-offset: 2px; border-radius: 2px; }
  .paired { display: grid; justify-items: center; gap: 10px; width: 100%; }
  .done { display: grid; place-items: center; width: 64px; height: 64px; border-radius: 50%; background: var(--live); color: var(--accent-text); animation: pop var(--dur-bouncy) var(--ease-bouncy); }
  .end { width: 100%; display: grid; gap: 8px; margin-top: 4px; }
  .err { color: var(--bad); font-size: var(--fs-meta); }
  .bar { grid-row: 2; width: min(460px, 100%); display: flex; align-items: center; gap: 6px; padding-top: 8px; }
  /* page 1 is long: its buttons stay in view at the bottom */
  .bar.pick { width: min(680px, 100%); position: sticky; bottom: -14px; padding: 10px 0 14px; margin-bottom: -14px; background: var(--bg); border-top: 1px solid var(--line); }
  /* page 1: quick picks, then a card per group (a toggle button: pressed, mixed or not) */
  .picks { display: flex; flex-wrap: wrap; justify-content: center; gap: 8px; }
  .picks .chip { padding: 0 14px; }
  .picks .chip[aria-pressed='true'] { background: var(--accent); color: var(--accent-text); border-color: var(--accent); }
  .gcards { list-style: none; margin: 4px 0 8px; padding: 0; width: 100%; display: grid; gap: 10px; grid-template-columns: repeat(auto-fill, minmax(280px, 1fr)); }
  .gc {
    all: unset; box-sizing: border-box; width: 100%; height: 100%; display: flex; align-items: flex-start; gap: 12px; padding: 14px; cursor: pointer;
    text-align: left; border-radius: var(--r-card); background: var(--surface); border: 1px solid var(--line);
    transition: border-color var(--dur-snappy) ease-out, background-color var(--dur-snappy) ease-out, transform var(--dur-snappy) var(--ease-snappy);
  }
  .gc:hover { background: var(--raised); }
  .gc:focus-visible { outline: 2px solid var(--live); outline-offset: 2px; }
  .gc:not([data-state='none']) { border-color: var(--live); background: color-mix(in srgb, var(--live) 7%, var(--surface)); }
  .gi { display: grid; place-items: center; width: 40px; height: 40px; border-radius: 12px; flex: none; background: color-mix(in srgb, var(--text) 7%, transparent); color: var(--muted); transition: color var(--dur-snappy), background-color var(--dur-snappy); }
  .gc:not([data-state='none']) .gi { background: color-mix(in srgb, var(--live) 18%, var(--raised)); color: var(--live); }
  .gx { flex: 1; min-width: 0; display: grid; gap: 3px; }
  .gx b { font-weight: 600; display: flex; align-items: center; flex-wrap: wrap; gap: 8px; }
  .gx small { color: var(--muted); font-size: var(--fs-meta); line-height: 1.4; }
  .gx small.has { color: var(--faint); font-size: 11.5px; }
  .tag { font-size: 11px; font-weight: 500; padding: 1px 7px; border-radius: 999px; background: color-mix(in srgb, var(--live) 16%, var(--raised)); color: var(--live); }
  .tick { display: grid; place-items: center; width: 22px; height: 22px; border-radius: 50%; flex: none; border: 1.5px solid var(--line); color: var(--accent-text); }
  .gc:not([data-state='none']) .tick { background: var(--live); border-color: var(--live); }
  .part { width: 10px; height: 2.5px; border-radius: 2px; background: var(--accent-text); }
  .apply { width: 100%; display: flex; align-items: center; gap: 10px; flex-wrap: wrap; padding: 10px 14px; border-radius: var(--r-card); text-align: left;
    background: color-mix(in srgb, var(--bad) 10%, var(--surface)); color: var(--text); font-size: var(--fs-meta); line-height: 1.45; }
  .apply p { flex: 1; min-width: 200px; }
  .sub { width: 100%; max-width: 460px; margin-top: 10px; text-align: left; font-size: var(--fs-label); font-weight: 600; }
  .note { font-size: var(--fs-meta); }
  .todo { color: var(--warn); padding: 0 8px; }
  .sp { flex: 1; }
  @keyframes pop { from { transform: scale(.3); opacity: 0; } }
</style>
