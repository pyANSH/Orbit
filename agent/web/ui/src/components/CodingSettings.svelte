<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Settings → Coding mode (feature "coding", PROTOCOL 53): every setting of codingMode in config.json, saved one
  // change at a time (PUT /api/coding with the changed fields; the agent checks them and names what it set back,
  // problems). Test for 5 minutes, Preview changes, Recent activity and Reset to defaults. This PC's dashboard only.
  // On a Mac CPU boost, the highest CPU speed, elevation and the GPU limit show "Windows only" (macOS has no such
  // settings, and no GPU use per program without root); the rest works (power saver is Low Power Mode).
  import { onDestroy, onMount } from 'svelte';
  import Icon from './Icon.svelte';
  import MeterSavings from './MeterSavings.svelte';
  import {
    AUTO_ON, BOOSTS, DAY_IDS, METER_SOURCES, MODES, TUYA_VERSIONS, meterLine, testMeter, STEP_LABEL, cleanWindow, codingLog, countdown, dayName, dryRunCoding, getCoding, hm, limitText,
    newWindow, numberIn, patternProblem, problemText, putCoding, resetCoding, stepIcon, testCoding, toggleDay, windowProblem, windowText, presenceText, autoText, backToAuto,
    type CodingConfig, type CodingLogEntry, type CodingStep, type CodingView, type CodingWindow, type LimitKey,
  } from '../lib/coding';
  import { toast } from '../lib/ui.svelte';
  import { PRESET_LIST, presetOf, presetPatch, type PresetName } from '../lib/codingpreset';

  let view = $state<CodingView | null>(null), cfg = $state<CodingConfig | null>(null), busy = $state(false), failed = $state('');
  let problems = $state<string[]>([]);
  const load = () => getCoding().then((v) => { view = v; cfg = v.config; failed = ''; }).catch((e) => (failed = (e as Error).message));
  onMount(load);
  const mac = $derived(view?.os === 'darwin');

  // save: one change, as the nested fields it touches ({ schedule: { mode: 'auto' } }); shown at once, put back if it fails
  async function save(patch: Record<string, unknown>, msg: string) {
    if (busy || !cfg) return;
    busy = true;
    try {
      const v = await putCoding(patch);
      view = v; cfg = v.config; problems = v.problems || [];
      if (problems.length) toast('Some values were set back to their defaults', { error: true }); else toast(msg);
    } catch (e) { toast((e as Error).message, { error: true }); await load(); }
    finally { busy = false; }
  }
  const nest = (path: string, v: unknown): Record<string, unknown> => path.split('.').reduceRight<unknown>((acc, k) => ({ [k]: acc }), v) as Record<string, unknown>;
  const set = (path: string, v: unknown, msg: string) => save(nest(path, v), msg);
  const flip = (path: string, on: boolean, name: string) => set(path, !on, `${name} ${on ? 'off' : 'on'}`);

  // a number field: saved when it's a number in its limits, else put back with why
  function num(path: string, key: LimitKey, e: Event, name: string, int = true) {
    const el = e.currentTarget as HTMLInputElement, v = numberIn(el.value, key, int);
    const cur = path.split('.').reduce<any>((o, k) => o?.[k], cfg);
    if (v === null) { toast(`${name}: use a number from ${limitText(key)}`, { error: true }); el.value = String(cur ?? ''); return; }
    if (v !== cur) set(path, v, `${name}: ${v}`);
  }

  // ---- program lists (chips) ----
  let typed = $state<Record<string, string>>({});
  function addTo(path: string, list: string[], name: string) {
    const s = (typed[path] || '').trim(), why = patternProblem(s, list);
    if (why) { toast(why, { error: true }); return; }
    typed[path] = '';
    set(path, [...list, s], `${s} added to ${name}`);
  }
  const dropFrom = (path: string, list: string[], x: string, name: string) => set(path, list.filter((y) => y !== x), `${x} removed from ${name}`);

  // ---- cheap power hours ----
  let editing = $state(-1), draft = $state<CodingWindow | null>(null);
  const editWin = (i: number, w?: CodingWindow) => { editing = i; draft = w ? { ...w, days: [...w.days] } : newWindow(); };
  const draftProblem = $derived(draft ? windowProblem(draft) : '');
  function saveWin() {
    if (!cfg || !draft || draftProblem) return;
    const ws = cfg.schedule.cheapWindows.map(cleanWindow), w = cleanWindow(draft);
    if (editing >= ws.length) ws.push(w); else ws[editing] = w;
    set('schedule.cheapWindows', ws, 'Cheap hours saved');
    editing = -1; draft = null;
  }
  const dropWin = (i: number) => cfg && set('schedule.cheapWindows', cfg.schedule.cheapWindows.filter((_, j) => j !== i).map(cleanWindow), 'Cheap hours removed');

  // ---- test for 5 minutes, preview, activity, reset ----
  let tnow = $state(Date.now()), timer = 0;
  onMount(() => { timer = window.setInterval(() => (tnow = Date.now()), 1000); });
  onDestroy(() => clearInterval(timer));
  // the Now row: idle, away and auto's countdown come from the status; refreshed every 20 s
  onMount(() => { const id = window.setInterval(() => { if (!busy) getCoding().then((v) => { if (view) { view.status = v.status; view.reason = v.reason; } }).catch(() => {}); }, 20000); return () => clearInterval(id); });
  async function goAuto() {
    try { const r = await backToAuto(); if (view) view.status = r.status; toast('Coding mode follows its schedule again'); load(); }
    catch (e) { toast((e as Error).message, { error: true }); }
  }
  let test = $state<{ steps: CodingStep[]; until: string } | null>(null), preview = $state<CodingStep[] | null>(null), testBusy = $state(false);
  const left = $derived(test ? countdown(test.until, tnow) : '');
  async function runTest() {
    testBusy = true;
    try { const r = await testCoding(); test = { steps: r.steps, until: r.until }; preview = null; toast('Coding mode on for 5 minutes'); load(); }
    catch (e) { toast((e as Error).message, { error: true }); } finally { testBusy = false; }
  }
  async function runPreview() {
    testBusy = true;
    try { preview = (await dryRunCoding()).steps; test = null; } catch (e) { toast((e as Error).message, { error: true }); } finally { testBusy = false; }
  }
  let log = $state<CodingLogEntry[] | null>(null), allLog = $state(false);
  onMount(() => { codingLog(30).then((r) => (log = r.entries || [])).catch(() => (log = [])); });
  let resetAsk = $state(false);
  async function reset() {
    resetAsk = false;
    busy = true;
    try { const v = await resetCoding(); view = v; cfg = v.config; problems = []; toast('Coding mode settings reset'); }
    catch (e) { toast((e as Error).message, { error: true }); } finally { busy = false; }
  }
  const meterOpen = $state({ v: false });

  // ---- the power meter: the local key is never sent back, so its field starts empty ("Saved" when there is one) ----
  function saveKey(e: Event) {
    const el = e.currentTarget as HTMLInputElement, k = el.value.trim();
    el.value = '';
    if (!k) return;
    if (k.length !== 16) { toast('The local key is 16 characters', { error: true }); return; }
    set('meter.tuya.localKey', k, 'Local key saved');
  }
  let meterTest = $state<{ ok: boolean; text: string } | null>(null), meterBusy = $state(false);
  async function runMeterTest() {
    if (!cfg) return;
    const m = cfg.meter;
    meterBusy = true; meterTest = null;
    try {
      const r = await testMeter({ source: m.source, manualWatts: m.manualWatts, tuya: { ...m.tuya, localKey: '' } });
      meterTest = { ok: true, text: [`${Math.round(r.watts * 10) / 10} W`, r.volts ? `${Math.round(r.volts)} V` : ''].filter(Boolean).join(' · ') };
    } catch (e) { meterTest = { ok: false, text: (e as Error).message }; }
    finally { meterBusy = false; }
  }
  // today's numbers while the meter is on: GET /api/coding again every 30 s
  onMount(() => { const id = window.setInterval(() => { if (cfg?.meter.enabled && !busy) getCoding().then((v) => { if (view) view.meter = v.meter; }).catch(() => {}); }, 30000); return () => clearInterval(id); });
  const stepsShown = $derived(test?.steps || preview);
  // the strength preset: every tuning number at once (lib/codingpreset.ts); numbers that match none show Custom
  const preset = $derived(presetOf(cfg));
  const pickPreset = (id: PresetName, label: string) => preset !== id && save(presetPatch(id), `Coding mode: ${label.toLowerCase()}`);
</script>

{#snippet winOnly()}{#if mac}<small class="wo">Windows only</small>{/if}{/snippet}

{#snippet chips(path: string, list: string[], name: string, hint: string, off = false)}
  <div class="chips" role="list" aria-label={name}>
    {#each list as x (x)}<span class="pc" role="listitem">{x}<button type="button" class="x" aria-label={`Remove ${x}`} disabled={busy || off} onclick={() => dropFrom(path, list, x, name)}><Icon name="close" size={12} /></button></span>{/each}
    {#if !list.length}<small class="none">Nothing yet.</small>{/if}
  </div>
  <form class="add" onsubmit={(e) => { e.preventDefault(); addTo(path, list, name); }}>
    <input class="input sm" placeholder={hint} aria-label={`Add to ${name}`} autocomplete="off" spellcheck="false" disabled={busy || off} bind:value={typed[path]} />
    <button class="btn sm press" disabled={busy || off || !(typed[path] || '').trim()}><Icon name="plus" size={14} />Add</button>
  </form>
{/snippet}

{#snippet steps(list: CodingStep[])}
  <ul class="steps" aria-label="Changes">
    {#each list as s (s.id)}
      <li class={s.status}><Icon name={stepIcon(s)} size={14} /><span class="grow">{s.name}{#if s.detail}<small>{s.detail}</small>{/if}{#if s.message}<small>{s.message}</small>{/if}
        {#if s.code === 'needs-admin'}<small class="warn">Needs admin rights. Orbit asks once when Coding mode turns on.</small>{:else if s.code === 'unsupported'}<small>Not on this computer.</small>{/if}</span>
        <small class="st">{STEP_LABEL[s.status] || s.status}</small></li>
    {:else}<li><small>No changes.</small></li>{/each}
  </ul>
{/snippet}

{#if failed && !cfg}
  <p class="hint lead">Coding mode settings can’t be read: {failed}</p>
{:else if cfg && view}
  {@const c = cfg}
  {#if problems.length}
    <div class="probs" role="alert">{#each problems as p (p)}<p>{problemText(p)}</p>{/each}</div>
  {/if}

  <h3 class="label first">Now</h3>
  <div class="group">
    <div class="row col" id="s-cm-now"><Icon name="leaf" /><span class="grow">{view.status?.on ? 'Coding mode is on' : 'Coding mode is off'}
      {#if view.reason}<small>{view.reason}</small>{/if}
      {#if presenceText(view.status, tnow)}<small>{presenceText(view.status, tnow)}</small>{/if}
      {#if autoText(view.status, tnow)}<small class="live">{autoText(view.status, tnow)}</small>{/if}
      {#if view.status?.needsAdmin}<small class="warn">Two CPU settings need admin rights. Orbit skips them until you allow it.</small>{/if}
      <small>Try it: Orbit makes every change for 5 minutes, then puts everything back.</small></span>
      <div class="btns">
        <button type="button" class="btn sm press" disabled={testBusy || !!left} onclick={runTest}><Icon name="timer" size={14} />{left ? `Testing · ${left}` : 'Test for 5 minutes'}</button>
        <button type="button" class="btn sm press" disabled={testBusy} onclick={runPreview}><Icon name="list" size={14} />Preview changes</button>
        {#if view.status?.hand && c.schedule.mode === 'auto'}<button type="button" class="btn sm press" disabled={testBusy} onclick={goAuto}><Icon name="leaf" size={14} />Back to auto</button>{/if}
      </div>
      {#if stepsShown}
        <div class="full">
          <small class="cap">{test ? (left ? `On for ${left} more. Every change:` : 'The test is over. Everything was put back.') : 'Turning it on would change:'}</small>
          {@render steps(stepsShown)}
        </div>
      {/if}
    </div>
  </div>

  <h3 class="label">Strength</h3>
  <div class="group">
    <div class="row" id="s-cm-preset"><Icon name="gauge" /><span class="grow">How hard it saves<small>{preset === 'custom' ? 'Custom: your own numbers. A choice here sets them all.' : PRESET_LIST.find((p) => p[0] === preset)?.[2]}</small></span>
      <div class="seg" role="radiogroup" aria-label="How hard it saves">
        {#each PRESET_LIST as [id, label] (id)}<button type="button" role="radio" aria-checked={preset === id} disabled={busy} onclick={() => pickPreset(id, label)}>{label}</button>{/each}
        {#if preset === 'custom'}<button type="button" role="radio" aria-checked="true" disabled>Custom</button>{/if}
      </div></div>
  </div>

  <h3 class="label">Schedule</h3>
  <div class="group">
    <div class="row" id="s-cm-schedule"><Icon name="clock" /><span class="grow">When it turns on<small>{MODES.find((m) => m[0] === c.schedule.mode)?.[2]}</small></span>
      <div class="seg" role="radiogroup" aria-label="When it turns on">
        {#each MODES as [id, label] (id)}<button type="button" role="radio" aria-checked={c.schedule.mode === id} disabled={busy} onclick={() => c.schedule.mode !== id && set('schedule.mode', id, `Schedule: ${label.toLowerCase()}`)}>{label}</button>{/each}
      </div></div>
    <div class="row col" id="s-cm-windows" class:off={c.schedule.mode !== 'auto'}><Icon name="calendar" /><span class="grow">Cheap power hours<small>When power costs less. Automatic mode stays off in these hours.</small></span>
      <ul class="wins">
        {#each c.schedule.cheapWindows as w, i (i)}
          {#if editing === i}{@render winForm()}{:else}
            <li><span class="grow"><b>{w.name || 'Cheap hours'}</b><small>{windowText(w)}</small></span>
              <button type="button" class="btn sm ghost press" disabled={busy || editing >= 0} onclick={() => editWin(i, w)}>Edit</button>
              <button type="button" class="ib sm press" aria-label={`Remove ${w.name || 'these hours'}`} disabled={busy || editing >= 0} onclick={() => dropWin(i)}><Icon name="trash" size={15} /></button></li>
          {/if}
        {:else}<li><small class="none">No cheap hours. Automatic mode goes by idle time only.</small></li>{/each}
        {#if editing >= c.schedule.cheapWindows.length}{@render winForm()}{/if}
      </ul>
      {#if editing < 0}<button type="button" class="btn sm press add1" disabled={busy || c.schedule.cheapWindows.length >= 12} onclick={() => editWin(c.schedule.cheapWindows.length)}><Icon name="plus" size={14} />Add hours</button>{/if}
    </div>
    <div class="row" id="s-cm-autoon" class:off={c.schedule.mode !== 'auto'}><Icon name="pointer" /><span class="grow">Turn on when</span>
      <select class="input sel" aria-label="Turn on when" value={c.schedule.autoOnWhen} disabled={busy} onchange={(e) => set('schedule.autoOnWhen', e.currentTarget.value, 'Saved')}>
        {#each AUTO_ON as [id, label] (id)}<option value={id}>{label}</option>{/each}
      </select></div>
    <div class="row" id="s-cm-idle" class:off={c.schedule.mode !== 'auto' || c.schedule.autoOnWhen === 'outsideCheapWindows'}><Icon name="timer" /><span class="grow">Idle time before it turns on<small>No mouse or keyboard for this long. {limitText('idleMinutes')} min.</small></span>
      <input class="input n" type="number" min="1" max="240" value={c.schedule.idleMinutes} disabled={busy} aria-label="Idle minutes" onchange={(e) => num('schedule.idleMinutes', 'idleMinutes', e, 'Idle time')} /><small class="u">min</small></div>
    <div class="row" id="s-cm-exit" class:off={c.schedule.mode !== 'auto'}><Icon name="pointer" /><span class="grow">Turn off when I’m back<small>Automatic mode only. Turning it on by hand keeps it on.</small></span>
      <button type="button" class="switch" role="switch" aria-checked={c.schedule.exitWhenUserActive} aria-label="Turn off when I’m back" disabled={busy} onclick={() => flip('schedule.exitWhenUserActive', c.schedule.exitWhenUserActive, 'Turn off when you’re back')}></button></div>
  </div>

  <h3 class="label">What it changes</h3>
  <div class="group">
    <div class="row" id="s-cm-saver"><Icon name="battery" /><span class="grow">System power saver<small>{mac ? 'Low Power Mode. ' : 'The power plan and energy saver. '}Back as it was when Coding mode ends.</small></span>
      <button type="button" class="switch" role="switch" aria-checked={c.profile.powerSaver} aria-label="System power saver" disabled={busy} onclick={() => flip('profile.powerSaver', c.profile.powerSaver, 'Power saver')}></button></div>
    <div class="row" id="s-cm-awake"><Icon name="coffee" /><span class="grow">Keep the PC awake<small>So agents keep running. The screen can still turn off.</small></span>
      <button type="button" class="switch" role="switch" aria-checked={c.profile.keepAwake} aria-label="Keep the PC awake" disabled={busy} onclick={() => flip('profile.keepAwake', c.profile.keepAwake, 'Keep awake')}></button></div>
    <div class="row" id="s-cm-screen"><Icon name="screen_off" /><span class="grow">Screen off after<small>0 leaves the screen as it is. {limitText('screenOffAfterMinutes')} min.</small></span>
      <input class="input n" type="number" min="0" max="240" value={c.profile.screenOffAfterMinutes} disabled={busy} aria-label="Screen off after, minutes" onchange={(e) => num('profile.screenOffAfterMinutes', 'screenOffAfterMinutes', e, 'Screen off after')} /><small class="u">min</small></div>
    <div class="row" id="s-cm-boost" class:off={mac}><Icon name="gauge" /><span class="grow">CPU boost{@render winOnly()}<small>Off saves the most. Efficient boosts a little.</small></span>
      <div class="seg" role="radiogroup" aria-label="CPU boost">
        {#each BOOSTS as [id, label] (id)}<button type="button" role="radio" aria-checked={c.profile.cpuBoost === id} disabled={busy || mac} onclick={() => c.profile.cpuBoost !== id && set('profile.cpuBoost', id, `CPU boost: ${label.toLowerCase()}`)}>{label}</button>{/each}
      </div></div>
    <div class="row" id="s-cm-cpumax" class:off={mac}><Icon name="gauge" /><span class="grow">Highest CPU speed{@render winOnly()}<small>A share of full speed. {limitText('cpuMaxPercent')}%.</small></span>
      <input class="input n" type="number" min="30" max="100" value={c.profile.cpuMaxPercent} disabled={busy || mac} aria-label="Highest CPU speed, percent" onchange={(e) => num('profile.cpuMaxPercent', 'cpuMaxPercent', e, 'Highest CPU speed')} /><small class="u">%</small></div>
    <div class="row" id="s-cm-elevate" class:off={mac}><Icon name="shield" /><span class="grow">Ask for elevation when needed{@render winOnly()}<small>Some PCs only allow CPU limits with admin rights. Orbit asks once each time.</small></span>
      <button type="button" class="switch" role="switch" aria-checked={(c.profile.elevate || 'ask') === 'ask'} aria-label="Ask for elevation when needed" disabled={busy || mac} onclick={() => set('profile.elevate', (c.profile.elevate || 'ask') === 'ask' ? 'never' : 'ask', 'Admin rights')}></button></div>
    <div class="row" id="s-cm-eff"><Icon name="leaf" /><span class="grow">Efficiency mode for busy apps<small>Slows down the apps below while Coding mode is on.</small></span>
      <button type="button" class="switch" role="switch" aria-checked={c.profile.efficiencyMode.enabled} aria-label="Efficiency mode for busy apps" disabled={busy} onclick={() => flip('profile.efficiencyMode.enabled', c.profile.efficiencyMode.enabled, 'Efficiency mode')}></button></div>
    <div class="row col" id="s-cm-eff-apps" class:off={!c.profile.efficiencyMode.enabled}><Icon name="app_window" /><span class="grow">Apps to slow down<small>Program names. * matches anything.</small></span>
      {@render chips('profile.efficiencyMode.apps', c.profile.efficiencyMode.apps, 'Apps to slow down', 'chrome.exe')}</div>
    <div class="row col" id="s-cm-protect"><Icon name="shield" /><span class="grow">Never slow down<small>Never slowed down or closed, even if on the list above. Closed only when left behind.</small></span>
      {@render chips('profile.efficiencyMode.protect', c.profile.efficiencyMode.protect, 'Never slow down', 'node.exe')}</div>
  </div>

  <h3 class="label">Agents</h3>
  <div class="group">
    <div class="row col" id="s-cm-agents"><Icon name="sparkles" /><span class="grow">Agent programs<small>While one of these runs, an agent is working.</small></span>
      {@render chips('agents.processNames', c.agents.processNames, 'Agent programs', 'claude*')}</div>
    <div class="row" id="s-cm-heavy"><Icon name="terminal" /><span class="grow">Agents can turn it off for builds<small>An agent can turn Coding mode off for up to 60 minutes for a build or tests.</small></span>
      <button type="button" class="switch" role="switch" aria-checked={c.agents.heavyRunPrompt} aria-label="Agents can turn it off for builds" disabled={busy} onclick={() => flip('agents.heavyRunPrompt', c.agents.heavyRunPrompt, 'Agent pauses')}></button></div>
  </div>

  <h3 class="label">Power hogs</h3>
  <div class="group">
    <div class="row" id="s-cm-watchdog"><Icon name="radar" /><span class="grow">Power hog watchdog<small>Tells you when a program keeps the CPU or GPU busy. Runs even when Coding mode is off.</small></span>
      <button type="button" class="switch" role="switch" aria-checked={c.watchdog.enabled} aria-label="Power hog watchdog" disabled={busy} onclick={() => flip('watchdog.enabled', c.watchdog.enabled, 'Watchdog')}></button></div>
    {#if c.watchdog.enabled}
      <div class="row col" id="s-cm-limits"><Icon name="gauge" /><span class="grow">When a program is a hog<small>Over the CPU or GPU limit for this long.</small></span>
        <div class="nums">
          <label>CPU<input class="input n" type="number" min="1" max="100" value={c.watchdog.cpuPercent} disabled={busy} onchange={(e) => num('watchdog.cpuPercent', 'cpuPercent', e, 'CPU limit')} />%</label>
          <label>GPU<input class="input n" type="number" min="1" max="100" value={c.watchdog.gpuPercent} disabled={busy || mac} onchange={(e) => num('watchdog.gpuPercent', 'gpuPercent', e, 'GPU limit')} />%</label>
          <label>for<input class="input n" type="number" min="1" max="240" value={c.watchdog.sustainedMinutes} disabled={busy} onchange={(e) => num('watchdog.sustainedMinutes', 'sustainedMinutes', e, 'Minutes over the limit')} />min</label>
        </div></div>
      <div class="row" id="s-cm-wd-away"><Icon name="home" /><span class="grow">Watch only when I’m away<small>Uses At my PC or away from Settings → AI agents.</small></span>
        <button type="button" class="switch" role="switch" aria-checked={c.watchdog.onlyWhenAway} aria-label="Watch only when I’m away" disabled={busy} onclick={() => flip('watchdog.onlyWhenAway', c.watchdog.onlyWhenAway, 'Only when away')}></button></div>
      <div class="row" id="s-cm-notify"><Icon name="bell" /><span class="grow">Tell me on</span>
        <div class="seg" role="group" aria-label="Tell me on">
          {#each [['island', 'Island'], ['phones', 'Phones']] as [id, label] (id)}
            {@const on = c.watchdog.notify.includes(id)}
            <button type="button" aria-pressed={on} disabled={busy} onclick={() => set('watchdog.notify', on ? c.watchdog.notify.filter((x) => x !== id) : [...c.watchdog.notify, id], `${label} ${on ? 'off' : 'on'}`)}>{label}</button>
          {/each}
        </div></div>
      <div class="row" id="s-cm-watts"><Icon name="plug" /><span class="grow">Watts at full CPU load<small>To guess what each program uses. {limitText('cpuFullLoadWatts')} W.</small></span>
        <input class="input n" type="number" min="1" max="2000" value={c.watchdog.cpuFullLoadWatts} disabled={busy} aria-label="Watts at full CPU load" onchange={(e) => num('watchdog.cpuFullLoadWatts', 'cpuFullLoadWatts', e, 'Watts at full CPU load', false)} /><small class="u">W</small></div>
      <div class="row col" id="s-cm-ignore"><Icon name="hide" /><span class="grow">Programs the watchdog ignores</span>
        {@render chips('watchdog.ignoreList', c.watchdog.ignoreList, 'Programs the watchdog ignores', 'ffmpeg.exe')}</div>
    {/if}
  </div>

  {#if c.watchdog.enabled}
    <h3 class="label">Auto-kill</h3>
    <div class="group">
      <div class="row" id="s-cm-autokill"><Icon name="alert" /><span class="grow"><b>Auto-kill</b><small>In automatic mode, a hog is slowed down, then closed after a warning you can stop.</small></span>
        <button type="button" class="switch" role="switch" aria-checked={c.watchdog.autoKill.enabled} aria-label="Auto-kill" disabled={busy} onclick={() => flip('watchdog.autoKill.enabled', c.watchdog.autoKill.enabled, 'Auto-kill')}></button></div>
      {#if c.watchdog.autoKill.enabled}
        {@const k = c.watchdog.autoKill}
        <div class="row col" id="s-cm-ak-when"><Icon name="clock" /><span class="grow">When auto-kill runs</span>
          <div class="checks">
            <label><button type="button" class="switch" role="switch" aria-checked={k.onlyInAutoMode} aria-label="Only in automatic mode" disabled={busy} onclick={() => flip('watchdog.autoKill.onlyInAutoMode', k.onlyInAutoMode, 'Only in automatic mode')}></button>Only in automatic mode</label>
            <label><button type="button" class="switch" role="switch" aria-checked={k.onlyWhenAway} aria-label="Only when I’m away" disabled={busy} onclick={() => flip('watchdog.autoKill.onlyWhenAway', k.onlyWhenAway, 'Only when away')}></button>Only when I’m away</label>
          </div></div>
        <div class="row col" id="s-cm-ak-times"><Icon name="timer" /><span class="grow">Auto-kill timing<small>Slow it down first, then warn, then give it time to close.</small></span>
          <div class="nums">
            <label>Slow down for<input class="input n" type="number" min="1" max="60" value={k.throttleFirstMinutes} disabled={busy} onchange={(e) => num('watchdog.autoKill.throttleFirstMinutes', 'throttleFirstMinutes', e, 'Slow down first for')} />min</label>
            <label>Warn for<input class="input n" type="number" min="10" max="600" value={k.warningSeconds} disabled={busy} onchange={(e) => num('watchdog.autoKill.warningSeconds', 'warningSeconds', e, 'Warning time')} />s</label>
            <label>Time to close<input class="input n" type="number" min="1" max="120" value={k.graceSeconds} disabled={busy} onchange={(e) => num('watchdog.autoKill.graceSeconds', 'graceSeconds', e, 'Time to close')} />s</label>
          </div></div>
        <div class="row" id="s-cm-ak-max"><Icon name="gauge" /><span class="grow">Closes per hour<small>After that, Orbit only asks. {limitText('maxKillsPerHour')}.</small></span>
          <input class="input n" type="number" min="0" max="20" value={k.maxKillsPerHour} disabled={busy} aria-label="Closes per hour" onchange={(e) => num('watchdog.autoKill.maxKillsPerHour', 'maxKillsPerHour', e, 'Closes per hour')} /></div>
        <div class="row" id="s-cm-ak-orphans"><Icon name="terminal" /><span class="grow">Close programs left behind<small>A protected program, like node.exe, whose terminal or agent is gone.</small></span>
          <button type="button" class="switch" role="switch" aria-checked={k.killOrphansOfProtected} aria-label="Close programs left behind" disabled={busy} onclick={() => flip('watchdog.autoKill.killOrphansOfProtected', k.killOrphansOfProtected, 'Closing programs left behind')}></button></div>
        <div class="row col" id="s-cm-neverkill"><Icon name="shield" /><span class="grow">Never close<small>Orbit, system programs and the app in front are never closed anyway.</small></span>
          {@render chips('watchdog.autoKill.neverKill', k.neverKill, 'Never close', 'blender.exe')}</div>
      {/if}
    </div>
  {/if}

  <h3 class="label">More</h3>
  <div class="group">
    <div class="row col" id="s-cm-sleep"><Icon name="sleep" /><span class="grow">Sleep at night<small>Puts the PC to sleep after a long idle time.</small></span>
      <button type="button" class="switch" role="switch" aria-checked={c.nightSleep.enabled} aria-label="Sleep at night" disabled={busy} onclick={() => flip('nightSleep.enabled', c.nightSleep.enabled, 'Sleep at night')}></button>
      {#if c.nightSleep.enabled}
        <div class="nums">
          <label>After<input class="input n" type="number" min="1" max="720" value={c.nightSleep.afterIdleMinutes} disabled={busy} onchange={(e) => num('nightSleep.afterIdleMinutes', 'afterIdleMinutes', e, 'Sleep after')} />min idle</label>
          <label><button type="button" class="switch" role="switch" aria-checked={c.nightSleep.onlyWhenNoAgentRunning} aria-label="Only when no agent is running" disabled={busy} onclick={() => flip('nightSleep.onlyWhenNoAgentRunning', c.nightSleep.onlyWhenNoAgentRunning, 'Only when no agent runs')}></button>Only when no agent is running</label>
        </div>
      {/if}</div>
    <div class="row col" id="s-cm-meter"><Icon name="plug" /><span class="grow">Power meter<small>{c.meter.enabled ? 'Reads the plug every 30 s and counts today’s units and cost.' : 'Not set up. With a smart plug, Orbit shows watts and today’s cost.'}</small>
      {#if c.meter.enabled && c.meter.source !== 'none' && view.meter}<small class="today">Now: {meterLine(view.meter)}</small>
        {#if view.meter.error}<small class="warn">Last read failed: {view.meter.error}</small>{/if}{/if}</span>
      {#if !c.meter.enabled && !meterOpen.v}
        <button type="button" class="btn sm press" disabled={busy} onclick={() => (meterOpen.v = true)}>Set up</button>
      {:else}
        <button type="button" class="switch" role="switch" aria-checked={c.meter.enabled} aria-label="Use the power meter" disabled={busy} onclick={() => flip('meter.enabled', c.meter.enabled, 'Power meter')}></button>
        <div class="form">
          <label>Source<select class="input sel" value={c.meter.source} disabled={busy} onchange={(e) => set('meter.source', e.currentTarget.value, 'Saved')}>
            {#each METER_SOURCES as [id, label] (id)}<option value={id}>{label}</option>{/each}</select></label>
          {#if c.meter.source === 'manual-watts'}
            <label>Watts<input class="input n" type="number" min="0" max="5000" value={c.meter.manualWatts} disabled={busy} onchange={(e) => num('meter.manualWatts', 'manualWatts', e, 'Watts', false)} /></label>
          {:else if c.meter.source === 'tuya-local'}
            <label>Device ID<input class="input" value={c.meter.tuya.deviceId} disabled={busy} autocomplete="off" spellcheck="false" onchange={(e) => set('meter.tuya.deviceId', e.currentTarget.value.trim(), 'Saved')} /></label>
            <label>Local key<input class="input" type="password" value="" placeholder={view.meter?.hasKey ? 'Saved' : '16 characters'} disabled={busy} autocomplete="new-password" spellcheck="false" onchange={saveKey} /></label>
            <label>IP address<input class="input" value={c.meter.tuya.ip} disabled={busy} autocomplete="off" spellcheck="false" placeholder="192.168.1.40" onchange={(e) => set('meter.tuya.ip', e.currentTarget.value.trim(), 'Saved')} /></label>
            <label>Version<select class="input sel" value={c.meter.tuya.version} disabled={busy} onchange={(e) => set('meter.tuya.version', e.currentTarget.value, 'Saved')}>
              {#each TUYA_VERSIONS.includes(c.meter.tuya.version) ? TUYA_VERSIONS : [...TUYA_VERSIONS, c.meter.tuya.version] as v (v)}<option value={v}>{v}</option>{/each}</select></label>
          {/if}
          {#if c.meter.source !== 'none'}
            <div class="mtest">
              <button type="button" class="btn sm press" disabled={busy || meterBusy} onclick={runMeterTest}><Icon name="plug" size={14} />{meterBusy ? 'Testing…' : 'Test connection'}</button>
              {#if meterTest}<small class={meterTest.ok ? 'ok' : 'warn'} role="status">{meterTest.text}</small>{/if}
            </div>
          {/if}
          <label>Price per unit<input class="input n" type="number" min="0" max="1000" step="0.01" value={c.meter.ratePerUnit} disabled={busy} onchange={(e) => num('meter.ratePerUnit', 'ratePerUnit', e, 'Price per unit', false)} /></label>
          <label>In cheap hours<input class="input n" type="number" min="0" max="1000" step="0.01" value={c.meter.cheapRatePerUnit} disabled={busy} onchange={(e) => num('meter.cheapRatePerUnit', 'cheapRatePerUnit', e, 'Cheap price per unit', false)} /></label>
          <label>Currency<input class="input n" maxlength="3" value={c.meter.currency} disabled={busy} autocomplete="off" spellcheck="false" onchange={(e) => set('meter.currency', e.currentTarget.value.trim().toUpperCase(), 'Saved')} /></label>
          <label title="What this PC draws when left alone without Coding mode, for the savings. 0 measures it.">Without Coding mode<input class="input n" type="number" min="0" max="5000" value={c.meter.baselineWatts} disabled={busy} onchange={(e) => num('meter.baselineWatts', 'baselineWatts', e, 'Without Coding mode', false)} />W (0 = measure)</label>
        </div>
        {#if c.meter.enabled && c.meter.source !== 'none'}<MeterSavings refresh={c.meter.baselineWatts + 1} />{/if}
      {/if}</div>
    <div class="row col" id="s-cm-log"><Icon name="list" /><span class="grow">Recent activity</span>
      {#if log === null}<small class="none">Loading…</small>
      {:else if !log.length}<small class="none">Nothing yet.</small>
      {:else}
        <ul class="log">
          {#each allLog ? log : log.slice(0, 6) as e, i (i)}<li><small class="t">{hm(e.time, tnow)}</small><span class="grow">{e.text}</span></li>{/each}
        </ul>
        {#if log.length > 6}<button type="button" class="btn sm ghost press add1" onclick={() => (allLog = !allLog)}>{allLog ? 'Show less' : `Show all ${log.length}`}</button>{/if}
      {/if}</div>
    <div class="row" id="s-cm-reset"><Icon name="restart" /><span class="grow">Reset to defaults<small>{resetAsk ? 'Every Coding mode setting goes back to how it came. Your lists are cleared.' : 'Puts every Coding mode setting back.'}</small></span>
      {#if resetAsk}
        <button type="button" class="btn sm press" onclick={() => (resetAsk = false)}>Cancel</button>
        <button type="button" class="btn sm danger press" disabled={busy} onclick={reset}>Reset</button>
      {:else}
        <button type="button" class="btn sm press" disabled={busy} onclick={() => (resetAsk = true)}>Reset…</button>
      {/if}</div>
  </div>
{:else}
  <p class="hint lead">Loading…</p>
{/if}

{#snippet winForm()}
  {#if draft}
    {@const d = draft}
    <li class="wf">
      <form onsubmit={(e) => { e.preventDefault(); saveWin(); }}>
        <input class="input" bind:value={d.name} maxlength="60" placeholder="Name, like Night rate" aria-label="Name" />
        <div class="times">
          <label>From<input class="input" type="time" bind:value={d.start} aria-label="Start" /></label>
          <label>To<input class="input" type="time" bind:value={d.end} aria-label="End" /></label>
        </div>
        <div class="seg days" role="group" aria-label="Days">
          {#each DAY_IDS as day (day)}<button type="button" aria-pressed={d.days.includes(day)} onclick={() => (d.days = toggleDay(d.days, day))}>{dayName(day)}</button>{/each}
        </div>
        {#if draftProblem}<small class="err">{draftProblem}</small>{:else if d.end < d.start}<small>Ends the next day.</small>{/if}
        <div class="fb">
          <button type="button" class="btn sm press" onclick={() => { editing = -1; draft = null; }}>Cancel</button>
          <button class="btn sm primary press" disabled={busy || !!draftProblem}>Save</button>
        </div>
      </form>
    </li>
  {/if}
{/snippet}

<style>
  .label { padding: 14px 4px 2px; scroll-margin-top: 8px; }
  .label.first { padding-top: 2px; }
  .lead { padding: 8px 4px; }
  .sel { width: auto; min-height: 32px; padding: 4px 8px; font-size: 13px; }
  .row.col { flex-wrap: wrap; }
  .row.off > .grow, .row.off > :global(svg) { opacity: .55; }
  .switch:disabled { opacity: .5; cursor: default; }
  .wo { display: inline; margin-left: 6px; color: var(--warn); }
  .warn { color: var(--warn); }
  .n { width: 76px; min-height: 32px; padding: 4px 8px; font-size: 13px; }
  .u { color: var(--muted); font-size: 13px; }
  .btns { display: flex; gap: 6px; flex-wrap: wrap; }
  .full, .chips, .add, .wins, .nums, .checks, .form, .log { flex: 1 1 100%; padding-left: 32px; }
  .cap { display: block; color: var(--muted); font-size: var(--fs-meta); padding: 4px 0; }
  .steps, .wins, .log { list-style: none; margin: 0; display: grid; gap: 2px; }
  .steps { padding: 0; }
  .steps li { display: flex; align-items: flex-start; gap: 8px; padding: 4px 0; font-size: 13px; }
  .steps li.ok :global(.icon) { color: var(--live); }
  .steps li.failed :global(.icon) { color: var(--bad); }
  .steps .st { color: var(--muted); white-space: nowrap; }
  .chips { display: flex; flex-wrap: wrap; gap: 6px; }
  .pc { display: inline-flex; align-items: center; gap: 2px; padding: 2px 4px 2px 10px; border-radius: 999px; background: var(--bg); border: 1px solid var(--line); font-size: 12px; }
  .pc .x { display: grid; place-items: center; width: 20px; height: 20px; border-radius: 50%; color: var(--muted); }
  .pc .x:hover:not(:disabled) { background: var(--raised); color: var(--text); }
  .add { display: flex; gap: 6px; }
  .add .input { max-width: 240px; min-height: 32px; padding: 4px 10px; font-size: 13px; }
  .none { color: var(--muted); }
  .wins li { display: flex; align-items: center; gap: 8px; padding: 4px 0; font-size: 13px; }
  .wins b { font-weight: 500; }
  .wf form { display: grid; gap: 8px; width: 100%; padding: 6px 0; }
  .times, .nums, .checks { display: flex; flex-wrap: wrap; gap: 8px 16px; }
  .times label, .nums label, .checks label, .form label { display: inline-flex; align-items: center; gap: 6px; font-size: 13px; color: var(--muted); }
  .times .input { width: auto; min-height: 32px; padding: 4px 8px; }
  .days > button { min-width: 40px; justify-content: center; }
  .fb { display: flex; gap: 6px; justify-content: flex-end; }
  .add1 { margin-left: 32px; }
  .form { display: grid; gap: 8px; }
  .form label { justify-content: space-between; max-width: 360px; }
  .mtest { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
  .mtest .ok { color: var(--muted); }
  .form .input:not(.n):not(.sel) { max-width: 220px; min-height: 32px; padding: 4px 8px; font-size: 13px; }
  .log li { display: flex; gap: 10px; padding: 3px 0; font-size: 13px; }
  .log .t { color: var(--muted); font-variant-numeric: tabular-nums; min-width: 42px; }
  .probs { margin: 0 0 8px; padding: 8px 12px; border-radius: 12px; font-size: 13px; color: var(--warn); background: color-mix(in srgb, var(--warn) 10%, var(--surface)); }
  @media (max-width: 520px) { .full, .chips, .add, .wins, .nums, .checks, .form, .log { padding-left: 0; } .add1 { margin-left: 0; } }
</style>
