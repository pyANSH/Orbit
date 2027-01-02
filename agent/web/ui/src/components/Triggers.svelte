<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Your triggers (PROTOCOL 26), on Automations' page (Settings) and in the Smart triggers sheet (Rules.svelte): rules this PC runs by itself — when a phone leaves or comes home, when you sit
  // down here, when a battery crosses a level, when an accessory connects, at a time. Saved with PUT /api/rules on
  // this PC only; each PC has its own. Ready-made templates add one in a tap, then they are editable.
  // While Home is on (PROTOCOL 54), its cameras, sensors, devices and scenes (GET /api/home) feed the Home triggers,
  // conditions and steps.
  import { away, watchAway } from '../lib/away.svelte'; // 5.1: "I leave home" needs Tailscale
  import { NEEDS_TS, awayTrigger } from '../lib/homefirst';
  import { onMount, tick, type Snippet } from 'svelte';
  import { slide } from 'svelte/transition';
  import Icon from './Icon.svelte';
  import { api } from '../lib/api';
  import { DELAYABLE, actLabel, isAcc, isPhone, nameOf } from '../lib/devices';
  import { CODING_STEP_FOR, DELAYS } from '../lib/scenes';
  import { ACC_KINDS, ACTIONS, ALL_PCS, CONDITIONS, comingUp, DAYS, HOME_ACTIONS, HOME_TRIGGERS, INVERTER_KINDS, MAX_RULES, MAX_WAIT, SENSOR_KINDS, TRIGGERS, cleanRule, describeTrigger, newRule, ruleActs, ruleDevices,
    ruleProblem, summary, templates, trigIcon, type ConditionType, type HomeNames, type Rule, type RuleAction, type RuleRun, type TriggerType } from '../lib/rules';
  import { featureOn } from '../lib/features.svelte';
  import { getHome } from '../lib/home';
  import { host } from '../lib/session.svelte';
  import { devices, extra, now, selfId } from '../lib/store.svelte';
  import type { Scene } from '../lib/types';
  import { reduced, toast, ui } from '../lib/ui.svelte';

  // children: what comes between the triggers and their last runs (the page's built-in ones)
  let { children }: { children?: Snippet } = $props();
  let adding = $state(false); // the ready-made ones show on Add
  let list = $state<Rule[] | null>(null), runs = $state<RuleRun[]>([]), draft = $state<Rule | null>(null), busy = $state(false), err = $state('');
  const ms = (n: number) => (reduced() ? 0 : n);
  const devs = $derived(devices());
  // A rule runs this PC's own multi-step shortcuts only: one made on another PC can't be started from a rule here.
  let scenes = $state<Scene[]>([]);
  const targets = $derived(ruleDevices(devs, selfId()));
  const phones = $derived(devs.filter((d) => isPhone(d) && d.source === 'report'));
  const accs = $derived(devs.filter((d) => isAcc(d)));
  const batt = $derived(devs.filter((d) => !!d.battery));
  // Home's things, while the feature is on: their names for the words and the pickers.
  const homeOn = $derived(featureOn('home'));
  let home = $state<HomeNames | null>(null);
  $effect(() => { if (homeOn && !home) getHome().then((v) => (home = { devices: v.devices || [], cameras: v.cameras || [], scenes: v.scenes || [] })).catch(() => {}); });
  const names = $derived(home || { devices: [], cameras: [], scenes: [] });
  const sensors = $derived(names.devices.filter((d) => d.kind === 'sensor'));
  const switchable = $derived(names.devices.filter((d) => !['sensor', 'reading', 'inverter', 'lock', 'other'].includes(d.kind || '')));
  const inverters = $derived(names.devices.filter((d) => d.kind === 'inverter'));
  const tpls = $derived(templates(devs, selfId(), scenes, homeOn && home ? home : undefined));
  const tsOff = $derived(away.on === false);
  $effect(() => { watchAway(); });
  const full = $derived(!!list && list.length >= MAX_RULES);
  // Coming up (PROTOCOL 26.6): this PC's routines about to run, counting down with the store's 1 s clock.
  const soon = $derived(extra.tick >= 0 ? comingUp(devs.find((d) => d.id === selfId())?.upcoming, now()) : []);

  async function loadRuns() { try { runs = (await api('/api/rules/log')).runs || []; } catch { /* keep the last list */ } }
  function rulesOf(r: { rules: Rule[] | null }) {
    if (r.rules !== null && !Array.isArray(r.rules)) throw new Error('Couldn’t read the triggers.');
    return r.rules || [];
  }
  async function loadRules() {
    err = '';
    try { list = rulesOf(await api('/api/rules')); openArg(); }
    catch (e) { err = (e as Error).message; }
  }
  onMount(() => {
    loadRules();
    api('/api/scenes?local=1').then((r) => (scenes = r.scenes || [])).catch(() => { /* none to offer */ });
    loadRuns();
    const t = setInterval(loadRuns, 15000);
    return () => clearInterval(t);
  });

  // Opened on one rule (the Automations widget: ui.sheetArg = its id): edit it, in view.
  let edForm = $state<HTMLFormElement | null>(null);
  async function openArg() {
    const r = ui.sheetArg && list?.find((x) => x.id === ui.sheetArg);
    if (!r) return;
    edit(r);
    await tick();
    edForm?.scrollIntoView({ block: 'nearest', behavior: reduced() ? 'auto' : 'smooth' });
  }

  async function saveAll(next: Rule[], msg: string): Promise<Rule[] | null> {
    busy = true;
    try {
      const r = await api('/api/rules', { method: 'PUT', body: { rules: next.map(cleanRule) } });
      list = rulesOf(r);
      toast(msg);
      return list;
    } catch (e) { toast((e as Error).message, { error: true }); return null; }
    finally { busy = false; }
  }
  const toggle = (r: Rule) => list && saveAll(list.map((x) => (x.id === r.id ? { ...x, enabled: !x.enabled } : x)), r.enabled ? `${r.name} off` : `${r.name} on`);
  async function addTemplate(make: () => Rule[]) {
    if (!list) return;
    const add = make();
    if (list.length + add.length > MAX_RULES) return toast(`At most ${MAX_RULES} triggers`, { error: true });
    const saved = await saveAll([...list, ...add], add.length > 1 ? `${add.length} triggers added` : `${add[0].name} added`);
    if (saved) edit(saved[saved.length - add.length]);
  }
  function edit(r: Rule | null) { adding = false; draft = JSON.parse(JSON.stringify(r || newRule())); }
  async function save(remove = false) {
    if (!draft || !list) return;
    const p = remove ? '' : ruleProblem(draft);
    if (p) return toast(p, { error: true });
    const d = draft;
    const next = remove ? list.filter((x) => x.id !== d.id) : d.id ? list.map((x) => (x.id === d.id ? d : x)) : [...list, d];
    if (await saveAll(next, remove ? 'Trigger deleted' : 'Trigger saved')) draft = null;
  }

  function setTrigger(type: TriggerType) {
    if (!draft) return;
    const t = draft.trigger;
    draft.trigger = { type, ...(type === 'battery_below' ? { percent: 20 } : type === 'battery_full' ? { percent: 100 } : type === 'active_on' ? { idleMin: 5 }
      : type === 'time' ? { at: t.at || '23:30', days: [], windowMin: 0 } : type === 'inverter' ? { kind: 'on_battery' } : {}) };
  }
  function addCondition(type: ConditionType) {
    if (!draft) return;
    draft.conditions.push(type === 'pc_idle' ? { type, min: 15 } : type === 'between' ? { type, from: '22:00', to: '07:00' } : { type });
  }
  function addAction(type: RuleAction['type']) {
    if (!draft) return;
    const a: RuleAction = { type };
    if (type === 'device') { a.deviceId = ALL_PCS; a.action = 'lock'; }
    if (type === 'scene') a.sceneId = scenes[0]?.id || '';
    if (type === 'island_alert') a.text = '';
    if (type === 'pause_media') a.target = 'this';
    if (type === 'left_behind_alerts') a.on = true;
    if (type === 'home_device') { a.deviceId = switchable[0]?.id || ''; a.set = { on: true }; }
    if (type === 'home_scene') a.sceneId = names.scenes[0]?.id || '';
    if (type === 'camera_arm' || type === 'sensor_arm') { a.deviceId = ''; a.on = true; }
    if (type === 'wait') a.delaySec = 60;
    if (type === 'notify_phone') a.text = '';
    draft.actions.push(a);
  }
  function setDev(a: RuleAction, id: string) {
    a.deviceId = id;
    const al = ruleActs(id, devs);
    if (!al.includes(a.action || '')) a.action = al[0] || '';
  }
  const toggleDay = (d: number) => { if (!draft) return; const s = new Set(draft.trigger.days || []); if (s.has(d)) s.delete(d); else s.add(d); draft.trigger.days = [...s].sort(); };
  const when = (iso: string) => { const t = new Date(iso); return isNaN(+t) ? '' : t.toLocaleString([], { weekday: 'short', hour: '2-digit', minute: '2-digit' }); };
</script>

{#snippet editor()}
  {#if draft}
    <form class="tged" bind:this={edForm} onsubmit={(e) => { e.preventDefault(); save(); }} transition:slide={{ duration: ms(220) }}>
      <div class="row"><input class="input" bind:value={draft.name} maxlength="64" placeholder="Name, e.g. When I leave home" aria-label="Trigger name" /></div>
      <div class="row">
        <span class="lbl">When</span>
        <select class="input" value={draft.trigger.type} onchange={(e) => setTrigger(e.currentTarget.value as TriggerType)} aria-label="Trigger">
          {#each TRIGGERS.filter(([k]) => homeOn || !HOME_TRIGGERS.has(k) || draft?.trigger.type === k) as [k, l] (k)}<option value={k} disabled={tsOff && awayTrigger(k) && draft.trigger.type !== k}>{l}{tsOff && awayTrigger(k) ? ` (${NEEDS_TS})` : ''}</option>{/each}
        </select>
        {#if draft.trigger.type === 'leave_home' || draft.trigger.type === 'arrive_home'}
          <select class="input" bind:value={draft.trigger.device} aria-label="Phone">
            <option value={undefined}>Any of my phones</option>
            {#each phones as d (d.id)}<option value={d.id}>{nameOf(d)}</option>{/each}
          </select>
        {:else if draft.trigger.type === 'active_on'}
          <label class="inl">after <input class="input num" type="number" min="1" max="240" bind:value={draft.trigger.idleMin} aria-label="Minutes away" /> min away</label>
        {:else if draft.trigger.type === 'battery_below' || draft.trigger.type === 'battery_full'}
          <select class="input" bind:value={draft.trigger.device} aria-label="Device">
            <option value={undefined}>Any device or accessory</option>
            {#each batt as d (d.id)}<option value={d.id}>{nameOf(d)}</option>{/each}
          </select>
          <label class="inl">{draft.trigger.type === 'battery_below' ? 'below' : 'at'} <input class="input num" type="number" min={draft.trigger.type === 'battery_below' ? 5 : 50} max={draft.trigger.type === 'battery_below' ? 95 : 100} bind:value={draft.trigger.percent} aria-label="Percent" /> %</label>
        {:else if draft.trigger.type === 'accessory_connected' || draft.trigger.type === 'accessory_disconnected'}
          <select class="input" bind:value={draft.trigger.kind} aria-label="Kind">
            {#each ACC_KINDS as [k, l] (k)}<option value={k || undefined}>{l}</option>{/each}
          </select>
          {#if accs.length}
            <select class="input" bind:value={draft.trigger.device} aria-label="Accessory">
              <option value={undefined}>Any one</option>
              {#each accs as d (d.id)}<option value={d.id}>{nameOf(d)}</option>{/each}
            </select>
          {/if}
        {:else if draft.trigger.type === 'time'}
          <input class="input time" type="time" bind:value={draft.trigger.at} aria-label="Time" />
        {:else if draft.trigger.type === 'camera_motion'}
          <select class="input" bind:value={draft.trigger.device} aria-label="Camera">
            <option value={undefined}>Any camera</option>
            {#each names.cameras as c (c.id)}<option value={c.id}>{c.name}</option>{/each}
          </select>
        {:else if draft.trigger.type === 'sensor'}
          <select class="input" bind:value={draft.trigger.device} aria-label="Sensor">
            <option value={undefined}>Any sensor</option>
            {#each sensors as d (d.id)}<option value={d.id}>{d.name}</option>{/each}
          </select>
          <select class="input" bind:value={draft.trigger.kind} aria-label="What happens">
            {#each SENSOR_KINDS as [k, l] (k)}<option value={k || undefined}>{l}</option>{/each}
          </select>
        {:else if draft.trigger.type === 'device_state'}
          <select class="input" bind:value={draft.trigger.device} aria-label="Home device">
            <option value={undefined}>Any Home device</option>
            {#each switchable as d (d.id)}<option value={d.id}>{d.name}</option>{/each}
          </select>
          <select class="input" bind:value={draft.trigger.kind} aria-label="On or off">
            <option value={undefined}>Turns on or off</option><option value="on">Turns on</option><option value="off">Turns off</option>
          </select>
        {:else if draft.trigger.type === 'inverter'}
          <select class="input" bind:value={draft.trigger.device} aria-label="Inverter">
            <option value={undefined}>Any inverter</option>
            {#each inverters as d (d.id)}<option value={d.id}>{d.name}</option>{/each}
          </select>
          <select class="input" bind:value={draft.trigger.kind} aria-label="What happens">
            {#each INVERTER_KINDS as [k, l] (k)}<option value={k}>{l}</option>{/each}
          </select>
          {#if draft.trigger.kind === 'battery_below'}
            <label class="inl"><input class="input num" type="number" min="5" max="95" bind:value={draft.trigger.percent} aria-label="Percent" /> %</label>
          {/if}
        {/if}
      </div>
      {#if draft.trigger.type === 'time'}
        <div class="row days" role="group" aria-label="Days">
          {#each DAYS as l, d (d)}
            <button type="button" class="chip press" aria-pressed={!!draft.trigger.days?.includes(d)} onclick={() => toggleDay(d)}>{l}</button>
          {/each}
          <small>{draft.trigger.days?.length ? '' : 'Every day'}</small>
        </div>
        <div class="row"><label class="inl">Keep waiting for the conditions <input class="input num" type="number" min="0" max="720" bind:value={draft.trigger.windowMin} aria-label="Window in minutes" /> min</label></div>
      {/if}
      <p class="hint sub">{describeTrigger(draft.trigger, devs, names)}</p>

      <span class="lbl">Only if</span>
      {#each draft.conditions as c, j (j)}
        <div class="row step">
          {#if c.type === 'pc_idle'}
            <label class="inl grow">{host.Here} has been idle for <input class="input num" type="number" min="1" max="1440" bind:value={c.min} aria-label="Idle minutes" /> min</label>
          {:else if c.type === 'after_dark'}
            <label class="inl grow">After dark, from <input class="input time" type="time" value={c.from || '18:30'} onchange={(e) => (c.from = e.currentTarget.value)} aria-label="From" /> to <input class="input time" type="time" value={c.to || '06:30'} onchange={(e) => (c.to = e.currentTarget.value)} aria-label="To" /></label>
          {:else if c.type !== 'between'}
            <span class="grow">{CONDITIONS.find(([k]) => k === c.type)?.[1]}</span>
          {:else}
            <label class="inl grow">Between <input class="input time" type="time" bind:value={c.from} aria-label="From" /> and <input class="input time" type="time" bind:value={c.to} aria-label="To" /></label>
          {/if}
          <button type="button" class="ib sm press" onclick={() => draft!.conditions.splice(j, 1)} aria-label="Remove condition"><Icon name="close" size={14} /></button>
        </div>
      {/each}
      <div class="row foot">
        <button type="button" class="btn sm press" onclick={() => draft!.conditions.push({ type: 'pc_idle', min: 15 })}><Icon name="plus" size={14} />{host.Here} is idle</button>
        <button type="button" class="btn sm press" onclick={() => draft!.conditions.push({ type: 'between', from: '22:00', to: '07:00' })}><Icon name="plus" size={14} />Time of day</button>
        <select class="input" value="" onchange={(e) => { if (e.currentTarget.value) addCondition(e.currentTarget.value as ConditionType); e.currentTarget.value = ''; }} aria-label="Add a condition">
          <option value="">More conditions…</option>
          {#each CONDITIONS.filter(([k]) => k !== 'pc_idle' && k !== 'between') as [k, l] (k)}<option value={k}>{l}</option>{/each}
        </select>
      </div>

      <span class="lbl">Then</span>
      {#each draft.actions as a, j (j)}
        <div class="row step">
          <span class="n">{j + 1}</span>
          {#if a.type === 'device'}
            <select class="input" value={a.deviceId} onchange={(e) => setDev(a, e.currentTarget.value)} aria-label="Device">
              <option value={ALL_PCS}>Every PC</option>
              {#if a.deviceId && a.deviceId !== ALL_PCS && !targets.some((d) => d.id === a.deviceId)}<option value={a.deviceId}>Unknown device</option>{/if}
              {#each targets as d (d.id)}<option value={d.id}>{nameOf(d)}</option>{/each}
            </select>
            <select class="input" bind:value={a.action} aria-label="Action">
              {#each ruleActs(a.deviceId || '', devs) as x (x)}<option value={x}>{actLabel(devs.find((d) => d.id === a.deviceId) || { id: '' }, x)}</option>{/each}
            </select>
            {#if a.action === 'volume_set'}
              <input class="input num" type="number" min="0" max="100" bind:value={a.value} aria-label="Volume (0–100)" />
            {:else if a.action === 'coding_on'}<!-- Coding mode (PROTOCOL 53): how long -->
              <select class="input" value={a.value || 0} onchange={(e) => (a.value = Number(e.currentTarget.value) || undefined)} aria-label="How long">
                {#each CODING_STEP_FOR as [v, l] (v)}<option value={v}>{l}</option>{/each}
              </select>
            {:else if DELAYABLE.has(a.action || '')}
              <select class="input" value={a.delaySec || 0} onchange={(e) => (a.delaySec = Number(e.currentTarget.value))} aria-label="When">
                {#each [...DELAYS.slice(0, 3), [600, 'in 10 min'] as [number, string], ...DELAYS.slice(3)] as [v, l] (v)}<option value={v}>{l}</option>{/each}
              </select>
            {/if}
          {:else if a.type === 'scene'}
            <select class="input" bind:value={a.sceneId} aria-label="Shortcut">
              {#if !scenes.length}<option value="">No multi-step shortcuts yet</option>{/if}
              {#each scenes as s (s.id)}<option value={s.id}>{s.name}</option>{/each}
            </select>
          {:else if a.type === 'island_alert'}
            <input class="input grow" bind:value={a.text} maxlength="200" placeholder={'Alert text — {device} and {level} fill in'} aria-label="Alert text" />
          {:else if a.type === 'pause_media'}
            <select class="input" bind:value={a.target} aria-label="Where"><option value="this">Pause media on {host.here}</option><option value="all">Pause media on every PC</option></select>
          {:else if a.type === 'home_device'}
            <select class="input" bind:value={a.deviceId} aria-label="Home device">
              {#if !a.deviceId}<option value="">Pick a device</option>{/if}
              {#if a.deviceId && !switchable.some((d) => d.id === a.deviceId)}<option value={a.deviceId}>Unknown device</option>{/if}
              {#each switchable as d (d.id)}<option value={d.id}>{d.name}</option>{/each}
            </select>
            <select class="input" value={a.set?.on === false ? 'off' : 'on'} onchange={(e) => (a.set = e.currentTarget.value === 'off' ? { on: false } : { on: true })} aria-label="On or off"><option value="on">On</option><option value="off">Off</option></select>
            {#if a.set?.on !== false && switchable.find((d) => d.id === a.deviceId)?.kind === 'light'}
              <label class="inl">at <input class="input num" type="number" min="1" max="100" placeholder="—" value={a.set?.brightness ?? ''} onchange={(e) => { const n = Number(e.currentTarget.value); a.set = { on: true, ...(e.currentTarget.value && n >= 1 && n <= 100 ? { brightness: Math.round(n) } : {}) }; }} aria-label="Brightness" /> %</label>
            {/if}
          {:else if a.type === 'home_scene'}
            <select class="input" bind:value={a.sceneId} aria-label="Home scene">
              {#if !names.scenes.length}<option value="">No Home scenes yet</option>{/if}
              {#each names.scenes as s (s.id)}<option value={s.id}>{s.name}</option>{/each}
            </select>
          {:else if a.type === 'camera_arm' || a.type === 'sensor_arm'}
            <select class="input" value={a.on ? '1' : ''} onchange={(e) => (a.on = !!e.currentTarget.value)} aria-label="Arm or disarm"><option value="1">Arm</option><option value="">Disarm</option></select>
            <select class="input" bind:value={a.deviceId} aria-label={a.type === 'camera_arm' ? 'Camera' : 'Sensor'}>
              <option value="">{a.type === 'camera_arm' ? 'every camera' : 'every sensor'}</option>
              {#each a.type === 'camera_arm' ? names.cameras : sensors as d (d.id)}<option value={d.id}>{d.name}</option>{/each}
            </select>
          {:else if a.type === 'wait'}
            <label class="inl grow">Wait <input class="input num" type="number" min="1" max={MAX_WAIT} bind:value={a.delaySec} aria-label="Seconds" /> s, then go on</label>
          {:else if a.type === 'notify_phone'}
            <input class="input grow" bind:value={a.text} maxlength="200" placeholder={'What to tell your phones — {device} fills in'} aria-label="Message" />
            {#if names.cameras.length}
              <select class="input" bind:value={a.deviceId} aria-label="Camera to open">
                <option value={undefined}>No camera</option>
                {#each names.cameras as c (c.id)}<option value={c.id}>Opens {c.name}</option>{/each}
              </select>
            {/if}
          {:else if a.type === 'left_behind_alerts'}
            <select class="input" value={a.on ? '1' : ''} onchange={(e) => (a.on = !!e.currentTarget.value)} aria-label="On or off"><option value="1">Turn on left-behind alerts</option><option value="">Turn off left-behind alerts</option></select>
            <select class="input" bind:value={a.deviceId} aria-label="Phone">
              <option value={undefined}>on every phone</option>
              {#each phones as d (d.id)}<option value={d.id}>on {nameOf(d)}</option>{/each}
            </select>
          {:else}
            <span class="grow">{ACTIONS.find(([k]) => k === a.type)?.[1]}</span>
          {/if}
          <button type="button" class="ib sm press" onclick={() => draft!.actions.splice(j, 1)} aria-label="Remove action"><Icon name="close" size={14} /></button>
        </div>
      {/each}
      <div class="row foot">
        <select class="input" value="" onchange={(e) => { if (e.currentTarget.value) addAction(e.currentTarget.value as RuleAction['type']); e.currentTarget.value = ''; }} aria-label="Add an action">
          <option value="">Add an action…</option>
          {#each ACTIONS.filter(([k]) => homeOn || !HOME_ACTIONS.has(k)) as [k, l] (k)}<option value={k}>{l}</option>{/each}
        </select>
      </div>
      <div class="row foot">
        <label class="inl grow"><button type="button" class="switch" role="switch" aria-checked={draft.enabled} aria-label="Enabled" onclick={() => (draft!.enabled = !draft!.enabled)}></button> On</label>
        {#if draft.id}<button type="button" class="btn sm danger press" onclick={() => save(true)} disabled={busy}><Icon name="trash" size={14} />Delete</button>{/if}
        <button type="button" class="btn sm press" onclick={() => (draft = null)}>Cancel</button>
        <button class="btn sm primary press" disabled={busy}>Save</button>
      </div>
    </form>
  {/if}
{/snippet}

<h3 class="label first" id="s-triggers">Your triggers</h3>
{#if err}<p class="err" role="alert">{err} <button type="button" class="btn sm press" onclick={loadRules}>Try again</button></p>{/if}
<ul class="group lst">
  {#if !list && !err}<li class="row"><span class="spin"></span></li>
  {:else if list && !list.length && !draft}<li class="row"><small>None yet. Add one, and {host.here} runs it by itself.</small></li>{/if}
  {#each list || [] as r (r.id)}
    {@const open = draft?.id === r.id}
    <li class="row">
      <Icon name={trigIcon(r.trigger.type)} />
      <span class="grow">{r.name}<small>{summary(r, devs, scenes, names)}{#if tsOff && awayTrigger(r.trigger.type)}{' · '}{NEEDS_TS}{/if}</small></span>
      <button type="button" class="ib sm press" aria-expanded={open} onclick={() => (open ? (draft = null) : edit(r))} aria-label={`Edit ${r.name}`}><Icon name="edit" size={15} /></button>
      <button type="button" class="switch" role="switch" aria-checked={r.enabled} aria-label={r.name} disabled={busy} onclick={() => toggle(r)}></button>
    </li>
    {#if open}<li class="edl">{@render editor()}</li>{/if}
  {/each}
  {#if draft && !draft.id}<li class="edl">{@render editor()}</li>{/if}
  <li class="row">
    <button type="button" class="btn sm press" aria-expanded={adding} disabled={!list || full} onclick={() => (adding = !adding)}><Icon name="plus" size={14} />Add a trigger</button>
    {#if full}<small>{MAX_RULES} is the most. Delete one first.</small>{/if}
  </li>
  {#if adding}
    <li class="add" transition:slide={{ duration: ms(200) }}>
      <button type="button" class="tg press" disabled={busy} onclick={() => edit(null)}><Icon name="edit" size={16} /><span>Your own<small>Pick when it runs and what it does</small></span><Icon name="plus" size={14} /></button>
      {#each tpls as t (t.id)}
        {@const off = tsOff && t.id === 'leave'}
        <button type="button" class="tg press" title={off ? NEEDS_TS : t.hint} disabled={busy || off} onclick={() => addTemplate(t.make)}>
          <Icon name={t.icon} size={16} /><span>{t.label}<small>{off ? NEEDS_TS : t.hint}</small></span><Icon name="plus" size={14} />
        </button>
      {/each}
    </li>
  {/if}
</ul>

{@render children?.()}

{#if soon.length}
  <h3 class="label">Coming up</h3>
  <div class="group">
    {#each soon as u (u.rule + u.what)}
      <div class="row"><Icon name="timer" /><span class="grow">{u.what} in {u.left}<small>{u.name}{u.note ? ` · ${u.note}` : ''}</small></span></div>
    {/each}
  </div>
{/if}

<h3 class="label">Last runs</h3>
<div class="group">
  {#if !runs.length}<div class="row"><small>Nothing has run yet.</small></div>{/if}
  {#each runs as r, i (i)}
    <div class="row"><Icon name={r.ok ? 'check' : 'close'} /><span class="grow">{r.name}<small>{when(r.time)} · {r.trigger} · {r.message}</small></span></div>
  {/each}
</div>

<style>
  .label { padding: 14px 4px 2px; scroll-margin-top: 8px; }
  .label.first { padding-top: 2px; }
  .lst { list-style: none; padding: 0; }
  .lst :global(.icon) { color: var(--muted); }
  .add { padding: 4px 14px 14px; display: grid; grid-template-columns: repeat(auto-fill, minmax(220px, 1fr)); gap: 8px; }
  .tg { display: flex; align-items: center; gap: 10px; min-height: 52px; padding: 8px 12px; border-radius: var(--r-button); border: 1px solid var(--line); background: var(--bg); font-size: 13px; font-weight: 500; color: var(--text); text-align: left; }
  .tg:hover:not(:disabled) { background: var(--raised); }
  .tg:disabled { opacity: .5; }
  .tg span { flex: 1; display: grid; gap: 2px; }
  .tg small { color: var(--muted); font-weight: 400; font-size: 12px; }
  .tg :global(.icon) { color: var(--muted); flex: none; }
  .edl { display: block; }
  /* the editor's look, shared with the built-in ones (BuiltIns.svelte) */
  :global(.tged) { display: grid; gap: 2px; margin: 0 12px 12px; padding: 6px 0; border: 1px solid var(--line); border-radius: var(--r-button); background: var(--bg); }
  :global(.tged .row) { flex-wrap: wrap; gap: 8px; border: 0; }
  :global(.tged .input) { flex: 1 1 140px; width: auto; }
  :global(.tged .num) { flex: 0 0 72px; }
  :global(.tged .time) { flex: 0 0 120px; }
  :global(.tged .lbl) { padding: 6px 14px 0; font-size: 12px; font-weight: 600; color: var(--muted); }
  :global(.tged .row .lbl) { padding: 0; }
  :global(.tged .inl) { display: inline-flex; align-items: center; gap: 6px; flex-wrap: wrap; }
  :global(.tged .sub) { padding: 0 14px; }
  :global(.tged .foot) { gap: 8px; }
  .days { gap: 4px !important; }
  .days .chip[aria-pressed='true'] { background: color-mix(in srgb, var(--live) 16%, var(--raised)); color: var(--text); }
  .n { width: 20px; height: 20px; border-radius: 50%; display: grid; place-items: center; background: var(--raised); font-size: 11px; color: var(--muted); }
  .err { color: var(--danger); }
</style>
