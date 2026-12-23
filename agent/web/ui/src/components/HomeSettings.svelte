<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Settings → Home (feature "home", PROTOCOL 54): smart devices (Tuya, through the cloud account or added by hand;
  // Philips Hue bridges; Home Assistant; inverters), scenes, IP cameras with a live view, recorded clips, recording limits, Google Drive backup, and turning the screen
  // off while coding when nobody is in front of a camera. Everything comes from GET /api/home, fetched again on the
  // agent's "home" event (lib/home.svelte.ts) and every 5 s while the event stream is down. This PC's dashboard only.
  // Secrets (the Tuya Access Secret, camera passwords, local keys, the Drive client secret) are never shown back: their
  // fields start empty and are only sent when something was typed.
  import { onMount } from 'svelte';
  import Icon from './Icon.svelte';
  import HomeCameraView from './HomeCameraView.svelte';
  import HomeDeviceControl from './HomeDeviceControl.svelte';
  import HomeLight from './HomeLight.svelte';
  import {
    CATEGORIES, DRIVE_DAYS, REC_KEYS, REC_LIMITS, SCREEN_MIN, addCamera, addDevice, armCamera, bytesText, cleanCommand, clipUrl, clipWhen, commandText,
    controlDevice, deleteCamera, deleteClip, deleteDevice, deviceLine, discoverCameras, driveLine, driveSignin, driveSignout, getClips, getHome, groupDevices,
    isHevc, kindIcon, protectedRefusal, motionText, numIn, putCamera, putDevice, putHomeSettings, putScenes, putTuya, regionLabel, runScene, sceneProblem,
    secsText, sortClips, stepText, streamText, syncTuya, validLocalKey, switchable, inverterLines, haWords,
    discoverHue, linkHue, syncHue, forgetHue, putHA, syncHA,
    type Clip, type Command, type FoundBridge, type FoundCamera, type HomeDevice, type HomeScene, type HomeView, type Recording,
  } from '../lib/home';
  import { homeLive } from '../lib/home.svelte';
  import { conn } from '../lib/store.svelte';
  import { toast } from '../lib/ui.svelte';

  let view = $state<HomeView | null>(null), failed = $state(''), busy = $state(false);
  let seq = 0;
  async function load() {
    const n = ++seq;
    try { const v = await getHome(); if (n === seq) { view = v; failed = ''; } }
    catch (e) { if (n === seq) failed = (e as Error).message; }
  }
  const take = (v: HomeView) => { seq++; view = v; failed = ''; };

  // The "home" event: fetch again (a burst of events gives one fetch). The clips list follows when the count changes.
  let evT = 0;
  $effect(() => { if (homeLive.tick) { clearTimeout(evT); evT = window.setTimeout(load, 150); } });
  onMount(() => {
    load();
    const id = window.setInterval(() => { if (document.visibilityState === 'visible' && conn.mode !== 'stream') load(); }, 5000);
    return () => { clearInterval(id); clearTimeout(evT); };
  });

  // run: one change with the busy flag; the agent's answer (a HomeView) replaces the page, a failure says why.
  async function run(fn: () => Promise<HomeView | unknown>, msg = '') {
    if (busy) return false;
    busy = true;
    try {
      const v = await fn();
      if (v && typeof v === 'object' && 'devices' in (v as object)) take(v as HomeView);
      if (msg) toast(msg);
      return true;
    } catch (e) { toast((e as Error).message, { error: true }); return false; }
    finally { busy = false; }
  }

  // ---- devices ----
  const groups = $derived(view ? groupDevices(view.devices) : []);
  const controllable = $derived((view?.devices || []).filter(switchable));
  async function control(d: HomeDevice, c: Command) {
    try {
      const s = await controlDevice(d.id, c);
      if (view) { const x = view.devices.find((y) => y.id === d.id); if (x) x.state = s; }
    } catch (e) { toast(protectedRefusal(e) ? `${d.name} is protected now: turn it off again to confirm` : (e as Error).message, { error: true }); load(); }
  }
  let editDev = $state<{ id: string; name: string; ip: string; version: string; localKey: string; hidden: boolean; protected: boolean } | null>(null);
  const openDev = (d: HomeDevice) => { editDev = { id: d.id, name: d.name, ip: d.ip || '', version: d.version || '', localKey: '', hidden: !!d.hidden, protected: !!d.protected }; delDev = ''; };
  async function saveDev() {
    const e = editDev;
    if (!e) return;
    const key = e.localKey.trim();
    if (key && !validLocalKey(key)) { toast('The local key is 16 characters', { error: true }); return; }
    const d = view?.devices.find((x) => x.id === e.id);
    const body: Record<string, unknown> = d?.source ? { name: e.name.trim(), hidden: e.hidden } : { name: e.name.trim(), ip: e.ip.trim(), version: e.version.trim(), hidden: e.hidden };
    body.protected = e.protected; // PROTOCOL 54.13
    if (key) body.localKey = key;
    if (await run(() => putDevice(e.id, body), 'Device saved')) editDev = null;
  }
  let delDev = $state('');
  async function dropDev(id: string) { if (await run(() => deleteDevice(id), 'Device removed')) { editDev = null; delDev = ''; } }
  const versions = $derived(view?.versions?.length ? view.versions : ['3.3', '3.4', '3.5']);
  let addOpen = $state(false), add = $state({ id: '', name: '', ip: '', version: '3.3', localKey: '', category: 'dj' });
  async function addByHand() {
    const a = add;
    if (!a.id.trim() || !a.name.trim()) { toast('Give the device ID and a name', { error: true }); return; }
    if (!validLocalKey(a.localKey.trim())) { toast('The local key is 16 characters', { error: true }); return; }
    const ok = await run(() => addDevice({ id: a.id.trim(), name: a.name.trim(), ip: a.ip.trim(), version: a.version, localKey: a.localKey.trim(), category: a.category }), `${a.name.trim()} added`);
    if (ok) { addOpen = false; add = { id: '', name: '', ip: '', version: '3.3', localKey: '', category: 'dj' }; }
  }

  // ---- the Tuya cloud account ----
  let tuya = $state({ region: '', accessId: '', secret: '' }), tuyaFor = '';
  $effect(() => {
    const t = view?.tuya, k = `${t?.region}|${t?.accessId}`;
    if (view && k !== tuyaFor) { tuyaFor = k; tuya = { region: t?.region || 'in', accessId: t?.accessId || '', secret: '' }; }
  });
  async function saveTuya() {
    const t = tuya;
    if (await run(() => putTuya({ region: t.region, accessId: t.accessId.trim(), accessSecret: t.secret.trim() }), t.accessId.trim() ? 'Tuya account saved' : 'Tuya account removed')) tuya.secret = '';
  }
  let syncing = $state(false);
  async function sync() {
    syncing = true;
    try { const v = await syncTuya(); take(v); toast(`${v.devices.length} device${v.devices.length === 1 ? '' : 's'}`); }
    catch (e) { toast((e as Error).message, { error: true }); }
    finally { syncing = false; }
  }

  // ---- Philips Hue (PROTOCOL 54.8) ----
  let hueFound = $state<FoundBridge[] | null>(null), hueAsk = $state(false), hueHost = $state(''), hueBusy = $state(''), delHue = $state('');
  async function findHue() {
    hueBusy = 'find';
    try { hueFound = (await discoverHue(hueAsk)).bridges; if (hueFound.length && !hueHost) hueHost = hueFound[0].host; }
    catch (e) { toast((e as Error).message, { error: true }); }
    finally { hueBusy = ''; }
  }
  async function linkBridge() {
    const h = hueHost.trim();
    if (!h) { toast('Type the bridge’s address or find it first', { error: true }); return; }
    hueBusy = 'link';
    try { take(await linkHue(h)); toast('Hue bridge linked'); hueFound = null; hueHost = ''; }
    catch (e) { toast((e as Error).message, { error: true }); }
    finally { hueBusy = ''; }
  }

  // ---- Home Assistant (PROTOCOL 54.9) ----
  let haForm = $state({ url: '', token: '' }), haFor = '', haBusy = $state(false);
  $effect(() => { const u = view?.homeAssistant?.url || ''; if (view && u !== haFor) { haFor = u; haForm = { url: u, token: '' }; } });
  async function saveHA(forget = false) {
    haBusy = true;
    try {
      take(await putHA(forget ? { url: '', token: '' } : { url: haForm.url.trim(), token: haForm.token.trim() }));
      toast(forget ? 'Home Assistant removed' : 'Home Assistant connected');
      haForm.token = '';
    } catch (e) { toast((e as Error).message, { error: true }); }
    finally { haBusy = false; }
  }
  const haLine = (h?: HomeView['homeAssistant']) => !h?.url ? 'Not set up' : h.connected ? `Connected · ${h.url}` : h.error ? `Not connected · ${h.error}` : `Connecting to ${h.url}…`;

  // ---- scenes ----
  let scene = $state<HomeScene | null>(null), sceneAt = $state(-1), running = $state('');
  const editScene = (i: number, s?: HomeScene) => { sceneAt = i; scene = s ? JSON.parse(JSON.stringify(s)) : { name: '', steps: [] }; };
  const scenesWith = (next: HomeScene | null, at: number) => {
    const list = (view?.scenes || []).map((s) => ({ ...s, steps: s.steps.map((x) => ({ device: x.device, set: cleanCommand(x.set) })) }));
    if (next) { const s = { ...next, name: next.name.trim(), steps: next.steps.map((x) => ({ device: x.device, set: cleanCommand(x.set) })) }; if (at >= list.length) list.push(s); else list[at] = s; }
    else list.splice(at, 1);
    return list;
  };
  async function saveScene() {
    if (!scene) return;
    const p = sceneProblem(scene);
    if (p) { toast(p, { error: true }); return; }
    if (await run(() => putScenes(scenesWith(scene, sceneAt)), 'Scene saved')) { scene = null; sceneAt = -1; }
  }
  async function dropScene(i: number) { if (await run(() => putScenes(scenesWith(null, i)), 'Scene removed')) { scene = null; sceneAt = -1; } }
  async function play(s: HomeScene) {
    if (!s.id) return;
    running = s.id;
    try { const r = await runScene(s.id); toast(r.message || (r.ok ? `${s.name}: done` : `${s.name}: ${r.done} of ${r.total} done`), { error: !r.ok }); }
    catch (e) { toast((e as Error).message, { error: true }); }
    finally { running = ''; }
  }
  const isLight = (id: string) => view?.devices.find((d) => d.id === id)?.kind === 'light';

  // ---- cameras ----
  let liveOn = $state<Record<string, boolean>>({}), rename = $state<Record<string, string>>({}), delCam = $state('');
  async function arm(id: string, on: boolean) {
    try { await armCamera(id, on); const c = view?.cameras.find((x) => x.id === id); if (c) c.armed = on; toast(on ? 'Armed' : 'Not armed'); }
    catch (e) { toast((e as Error).message, { error: true }); }
  }
  async function saveName(id: string) {
    const n = (rename[id] || '').trim();
    delete rename[id];
    if (n && n !== view?.cameras.find((c) => c.id === id)?.name) await run(() => putCamera(id, { name: n }), 'Camera renamed');
  }
  let cam = $state({ host: '', user: 'admin', password: '', name: '' }), camOpen = $state(false), camBusy = $state(false), camErr = $state(''), camSec = $state(0);
  let found = $state<FoundCamera[] | null>(null), finding = $state(false);
  async function find() {
    finding = true;
    try { found = (await discoverCameras()).cameras || []; if (found.length === 1) { cam.host = found[0].host; if (!cam.name && found[0].name) cam.name = found[0].name; } }
    catch (e) { toast((e as Error).message, { error: true }); }
    finally { finding = false; }
  }
  async function addCam() {
    if (!cam.host.trim()) { camErr = 'Type the camera’s address or find it'; return; }
    camBusy = true; camErr = ''; camSec = 0;
    const t = window.setInterval(() => camSec++, 1000);
    try {
      take(await addCamera({ host: cam.host.trim(), user: cam.user.trim(), password: cam.password, ...(cam.name.trim() ? { name: cam.name.trim() } : {}) }));
      toast('Camera added');
      cam = { host: '', user: 'admin', password: '', name: '' }; camOpen = false; found = null;
    } catch (e) { camErr = (e as Error).message; }
    finally { clearInterval(t); camBusy = false; }
  }

  // ---- clips ----
  let clips = $state<Clip[] | null>(null), clipCam = $state(''), playing = $state(''), playErr = $state(''), delClip = $state(''), allClips = $state(false);
  let clipsFor = -1;
  const loadClips = () => getClips(clipCam).then((r) => (clips = sortClips(r.clips || []))).catch(() => (clips = clips || []));
  $effect(() => { const n = view?.clips ?? -1; void clipCam; if (view && n !== clipsFor) { clipsFor = n; loadClips(); } });
  const camName = (id: string) => view?.cameras.find((c) => c.id === id)?.name || 'Removed camera';
  async function dropClip(id: string) {
    delClip = '';
    try { await deleteClip(id); clips = (clips || []).filter((c) => c.id !== id); if (playing === id) playing = ''; toast('Clip deleted'); }
    catch (e) { toast((e as Error).message, { error: true }); }
  }
  const shownClips = $derived(clips ? (allClips ? clips : clips.slice(0, 20)) : []);

  // ---- recording, Drive, screen off ----
  function setRec(k: (typeof REC_KEYS)[number], e: Event) {
    const el = e.currentTarget as HTMLInputElement, lim = REC_LIMITS[k], v = numIn(el.value, lim);
    if (v === null) { toast(`${lim[2]}: use a number from ${lim[0]} to ${lim[1]}`, { error: true }); el.value = String(view?.recording?.[k] ?? ''); return; }
    if (v !== view?.recording?.[k]) run(() => putHomeSettings({ recording: { [k]: v } }), 'Saved');
  }
  const setDrive = (patch: Record<string, unknown>, msg = 'Saved') => run(() => putHomeSettings({ drive: patch }), msg);
  function driveSecret(e: Event) {
    const el = e.currentTarget as HTMLInputElement, v = el.value.trim();
    el.value = '';
    if (v) setDrive({ clientSecret: v }, 'Client secret saved');
  }
  function driveDays(e: Event) {
    const el = e.currentTarget as HTMLInputElement, v = numIn(el.value, DRIVE_DAYS);
    if (v === null) { toast(`Keep on Drive: use a number from ${DRIVE_DAYS[0]} to ${DRIVE_DAYS[1]}`, { error: true }); el.value = String(view?.drive?.keepDays ?? 0); return; }
    setDrive({ keepDays: v });
  }
  let signing = $state(false);
  async function signIn() {
    signing = true;
    try {
      const r = await driveSignin();
      if (!r.opened && r.url) window.open(r.url, '_blank', 'noopener');
      toast('Finish signing in in your browser');
      const until = Date.now() + 5 * 60e3;
      while (Date.now() < until) {
        await new Promise((ok) => setTimeout(ok, 2000));
        await load();
        if (view?.drive?.signedIn || (view?.drive && !view.drive.waiting)) break;
      }
      if (view?.drive?.signedIn) toast('Signed in to Google Drive');
    } catch (e) { toast((e as Error).message, { error: true }); }
    finally { signing = false; }
  }
  function screenMin(e: Event) {
    const el = e.currentTarget as HTMLInputElement, v = numIn(el.value, SCREEN_MIN);
    if (v === null) { toast(`Minutes: use a number from ${SCREEN_MIN[0]} to ${SCREEN_MIN[1]}`, { error: true }); el.value = String(view?.screenOff?.minutes ?? 10); return; }
    run(() => putHomeSettings({ screenOff: { ...view?.screenOff, minutes: v } }), 'Saved');
  }
  const screenSet = (patch: Record<string, unknown>, msg: string) => run(() => putHomeSettings({ screenOff: { minutes: 10, ...view?.screenOff, ...patch } }), msg);

  let tnow = $state(Date.now());
  onMount(() => { const id = window.setInterval(() => (tnow = Date.now()), 30000); return () => clearInterval(id); });
</script>

{#if failed && !view}
  <p class="hint lead">Home can’t be read: {failed}</p>
{:else if view}
  {@const v = view}
  {#if !v.running || v.error}
    <div class="probs" role="alert"><p>{v.error || 'Home isn’t running yet.'}</p></div>
  {/if}

  <!-- ===== devices ===== -->
  <h3 class="label first" id="s-hm-devices">Devices</h3>
  <div class="group">
    {#each groups as g (g.kind)}
      <div class="row sub"><small class="cap">{g.label}</small></div>
      {#each g.devices as d (d.id)}
        {@const s = d.state}
        <div class="row col" class:off={!!d.hidden || (s && !s.online)}>
          <Icon name={kindIcon(d.kind)} /><span class="grow">{d.name}{#if d.hidden}<small class="badge">Hidden</small>{/if}{#if d.protected}<small class="badge">Protected</small>{/if}<small>{deviceLine(d)}</small></span>
          {#if d.kind === 'sensor' && !d.readOnly}
            <label class="inl"><small>Armed</small><button type="button" class="switch" role="switch" aria-checked={d.armed !== false} aria-label={`${d.name} armed`} disabled={busy}
              onclick={() => run(() => putDevice(d.id, { armed: d.armed === false }), d.armed === false ? `${d.name} armed` : `${d.name} not armed`)}></button></label>
          {:else}
            <HomeDeviceControl {d} oncontrol={control} />
          {/if}
          <button type="button" class="ib sm press" aria-label={`Edit ${d.name}`} onclick={() => (editDev?.id === d.id ? (editDev = null) : openDev(d))}><Icon name="edit" size={15} /></button>
          {#if d.kind === 'inverter' && s?.inverter}
            <dl class="full inv">{#each inverterLines(s.inverter) as [k, val] (k)}<dt>{k}</dt><dd class:warn={k === 'Power' && s.inverter.onBattery}>{val}</dd>{/each}</dl>
          {/if}
          {#if s?.online && !d.readOnly && d.kind === 'cover' && typeof s.position === 'number'}
            <div class="full ctl"><label><small>Closed</small><input type="range" min="0" max="100" value={s.position} aria-label={`${d.name} position`} onchange={(e) => control(d, { position: Number(e.currentTarget.value) })} /><small>Open</small></label></div>
          {/if}
          {#if s?.online && !d.readOnly && d.kind === 'ac' && typeof s.target === 'number' && s.on}
            {@const t = s.target}
            <div class="full ctl"><label><small>Set to</small>
              <button type="button" class="ib sm press" aria-label={`${d.name} colder`} onclick={() => control(d, { target: Math.round((t - 0.5) * 2) / 2 })}>−</button>
              <small class="u">{t}°</small>
              <button type="button" class="ib sm press" aria-label={`${d.name} warmer`} onclick={() => control(d, { target: Math.round((t + 0.5) * 2) / 2 })}>+</button>
              {#if s.mode}<small>{haWords(s.mode)}</small>{/if}</label></div>
          {/if}
          {#if s?.online && s.on && !d.readOnly && d.kind !== 'scene' && d.kind !== 'cover' && (d.kind === 'light' || typeof s.brightness === 'number' || typeof s.temp === 'number' || s.color)}
            <HomeLight {d} oncontrol={control} />
          {/if}
          {#if editDev?.id === d.id}
            {@const e = editDev}
            <form class="full form" onsubmit={(ev) => { ev.preventDefault(); saveDev(); }}>
              <label>Name<input class="input" bind:value={e.name} maxlength="64" autocomplete="off" /></label>
              {#if !d.source}
              <label>IP address<input class="input" bind:value={e.ip} placeholder="192.168.1.40" autocomplete="off" spellcheck="false" /></label>
              <label>Version<select class="input sel" bind:value={e.version}>
                {#each versions.includes(e.version) || !e.version ? versions : [...versions, e.version] as x (x)}<option value={x}>{x}</option>{/each}</select></label>
              <label>Local key<input class="input" type="password" bind:value={e.localKey} placeholder={d.hasKey ? 'Saved' : '16 characters'} autocomplete="new-password" spellcheck="false" /></label>
              {:else}
              <small>{d.source === 'hue' ? 'From your Hue bridge' : `From Home Assistant: ${d.ref}`}. Removing it here only lasts until the next sync: hide it instead.</small>
              {/if}
              <label>Hide from the phones<button type="button" class="switch" role="switch" aria-checked={e.hidden} aria-label="Hidden" onclick={() => (e.hidden = !e.hidden)}></button></label>
              {#if !d.readOnly && d.kind !== 'sensor' && d.kind !== 'scene'}
              <label title="Turning it off here, on a phone or by an agent asks first">Protected: ask before turning it off<button type="button" class="switch" role="switch" aria-checked={e.protected} aria-label="Protected" onclick={() => (e.protected = !e.protected)}></button></label>
              {/if}
              <div class="fb">
                {#if delDev === d.id}
                  <button type="button" class="btn sm press" onclick={() => (delDev = '')}>Keep</button>
                  <button type="button" class="btn sm danger press" disabled={busy} onclick={() => dropDev(d.id)}>Remove {d.name}</button>
                {:else}
                  <button type="button" class="btn sm danger press" onclick={() => (delDev = d.id)}><Icon name="trash" size={14} />Remove…</button>
                  <span class="grow"></span>
                  <button type="button" class="btn sm press" onclick={() => (editDev = null)}>Cancel</button>
                  <button class="btn sm primary press" disabled={busy}>Save</button>
                {/if}
              </div>
            </form>
          {/if}
        </div>
      {/each}
    {:else}
      <div class="row"><Icon name="home" /><span class="grow">No devices yet<small>Link your Tuya cloud account, a Hue bridge or Home Assistant below, or add a device by hand.</small></span></div>
    {/each}
  </div>

  <h3 class="label" id="s-hm-tuya">Tuya cloud account</h3>
  <div class="group">
    <div class="row col"><Icon name="globe" /><span class="grow">Smart Life and Tuya devices
      <small>{v.tuya?.accessId ? `Linked · ${regionLabel(v.tuya.region)}${v.tuya.hasSecret ? '' : ' · no secret saved'}` : 'Not linked. Orbithread uses the cloud only to learn your devices’ keys and to reach ones that are away from this network.'}</small></span>
      <button type="button" class="btn sm press" disabled={syncing || busy || !v.tuya?.accessId} onclick={sync}>{#if syncing}<span class="spin"></span>Syncing…{:else}<Icon name="refresh" size={14} />Sync devices{/if}</button>
      {#if syncing}<small class="full">Getting your devices from the cloud and looking for them on this network. This can take a minute.</small>{/if}
      <ol class="full how">
        <li>Create a Cloud project at iot.tuya.com. Pick the data center where your Smart Life account is (Data Center India for India).</li>
        <li>In the project, open Devices → Link App Account and scan the code with the Smart Life app.</li>
        <li>Copy the project’s Access ID and Access Secret here.</li>
      </ol>
      <form class="full form" onsubmit={(e) => { e.preventDefault(); saveTuya(); }}>
        <label>Region<select class="input sel" bind:value={tuya.region}>
          {#each v.regions?.length ? v.regions : ['in', 'cn', 'us', 'us-e', 'eu', 'eu-w', 'sg'] as r (r)}<option value={r}>{regionLabel(r)}</option>{/each}</select></label>
        <label>Access ID<input class="input" bind:value={tuya.accessId} autocomplete="off" spellcheck="false" /></label>
        <label>Access Secret<input class="input" type="password" bind:value={tuya.secret} placeholder={v.tuya?.hasSecret ? 'Saved' : ''} autocomplete="new-password" spellcheck="false" /></label>
        <div class="fb"><button class="btn sm primary press" disabled={busy}>Save</button></div>
      </form>
    </div>
  </div>

  <h3 class="label" id="s-hm-hue">Philips Hue</h3>
  <div class="group">
    {#each v.hue || [] as b (b.id)}
      <div class="row col"><Icon name="sun" /><span class="grow">{b.name}<small>{b.host} · {b.linked ? 'Linked' : 'Not linked: link it again'}{b.model ? ` · ${b.model}` : ''}</small></span>
        <button type="button" class="btn sm press" disabled={busy} onclick={() => run(() => syncHue(b.id), 'Hue devices read again')}><Icon name="refresh" size={14} />Sync</button>
        {#if delHue === b.id}
          <button type="button" class="btn sm press" onclick={() => (delHue = '')}>Keep</button>
          <button type="button" class="btn sm danger press" disabled={busy} onclick={() => run(() => forgetHue(b.id), 'Hue bridge removed').then(() => (delHue = ''))}>Remove {b.name}</button>
        {:else}
          <button type="button" class="ib sm press" aria-label={`Remove ${b.name}`} onclick={() => (delHue = b.id)}><Icon name="trash" size={15} /></button>
        {/if}
      </div>
    {/each}
    <div class="row col"><Icon name="plus" /><span class="grow">Link a Hue bridge<small>Orbithread talks to the bridge on this network. Its lights, rooms and scenes join your devices.</small></span>
      <button type="button" class="btn sm press" disabled={!!hueBusy} onclick={findHue}>{#if hueBusy === 'find'}<span class="spin"></span>Looking…{:else}<Icon name="search" size={14} />Find bridges{/if}</button>
      <label class="full inl"><input type="checkbox" bind:checked={hueAsk} /><small>Also ask Signify’s discovery service (discovery.meethue.com) when the bridge isn’t found on the network</small></label>
      {#if hueFound}
        <div class="full chips">
          {#each hueFound as f (f.host)}<button type="button" class="btn sm ghost press" aria-pressed={hueHost === f.host} onclick={() => (hueHost = f.host)}>{f.name || 'Hue bridge'}<small>{f.host}</small></button>{/each}
          {#if !hueFound.length}<small>No bridge answered. Type its address (the Hue app shows it under Settings → Bridges).</small>{/if}
        </div>
      {/if}
      <form class="full form" onsubmit={(e) => { e.preventDefault(); linkBridge(); }}>
        <label>Bridge address<input class="input" bind:value={hueHost} placeholder="192.168.1.20" autocomplete="off" spellcheck="false" /></label>
        <small>Press the round button on top of the bridge, then Link within 30 seconds.</small>
        <div class="fb"><button class="btn sm primary press" disabled={!!hueBusy}>{#if hueBusy === 'link'}<span class="spin"></span>Linking…{:else}Link{/if}</button></div>
      </form>
    </div>
  </div>

  <h3 class="label" id="s-hm-ha">Home Assistant</h3>
  <div class="group">
    <div class="row col"><Icon name="home" /><span class="grow">Your Home Assistant<small>{haLine(v.homeAssistant)}</small></span>
      {#if v.homeAssistant?.url}<button type="button" class="btn sm press" disabled={busy} onclick={() => run(syncHA, 'Home Assistant read again')}><Icon name="refresh" size={14} />Sync</button>{/if}
      <small class="full">Lights, switches, fans, air conditioners, blinds, locks and scenes from Home Assistant work here and on your phones; its motion and door sensors can start routines. Matter, Zigbee and Z-Wave devices come this way: add them to Home Assistant.</small>
      <ol class="full how">
        <li>In Home Assistant, open your profile → Security → Long-lived access tokens → Create token.</li>
        <li>Paste the token and Home Assistant’s address here. Use https:// for an address outside your home network.</li>
      </ol>
      <form class="full form" onsubmit={(e) => { e.preventDefault(); saveHA(); }}>
        <label>Address<input class="input" bind:value={haForm.url} placeholder="http://homeassistant.local:8123" autocomplete="off" spellcheck="false" /></label>
        <label>Access token<input class="input" type="password" bind:value={haForm.token} placeholder={v.homeAssistant?.hasToken ? 'Saved' : ''} autocomplete="new-password" spellcheck="false" /></label>
        <div class="fb">
          {#if v.homeAssistant?.url}<button type="button" class="btn sm danger press" disabled={haBusy} onclick={() => saveHA(true)}>Remove</button>{/if}
          <span class="grow"></span>
          <button class="btn sm primary press" disabled={haBusy}>{#if haBusy}<span class="spin"></span>Connecting…{:else}Connect{/if}</button>
        </div>
      </form>
    </div>
  </div>

  <h3 class="label" id="s-hm-add-device">Add a device by hand</h3>
  <div class="group">
    <div class="row col"><Icon name="key" /><span class="grow">A device on this network<small>With its device ID and local key, Orbithread talks to it directly, without the cloud.</small></span>
      {#if !addOpen}<button type="button" class="btn sm press" onclick={() => (addOpen = true)}><Icon name="plus" size={14} />Add by hand</button>{/if}
      {#if addOpen}
        <form class="full form" onsubmit={(e) => { e.preventDefault(); addByHand(); }}>
          <label>Device ID<input class="input" bind:value={add.id} autocomplete="off" spellcheck="false" /></label>
          <label>Name<input class="input" bind:value={add.name} maxlength="64" autocomplete="off" /></label>
          <label>Kind<select class="input sel" bind:value={add.category}>{#each CATEGORIES as [c, l] (c)}<option value={c}>{l}</option>{/each}</select></label>
          <label>IP address<input class="input" bind:value={add.ip} placeholder="192.168.1.40" autocomplete="off" spellcheck="false" /></label>
          <label>Version<select class="input sel" bind:value={add.version}>{#each versions as x (x)}<option value={x}>{x}</option>{/each}</select></label>
          <label>Local key<input class="input" type="password" bind:value={add.localKey} placeholder="16 characters" autocomplete="new-password" spellcheck="false" /></label>
          <div class="fb">
            <button type="button" class="btn sm press" onclick={() => (addOpen = false)}>Cancel</button>
            <button class="btn sm primary press" disabled={busy}>Add</button>
          </div>
        </form>
      {/if}
    </div>
  </div>

  <!-- ===== scenes ===== -->
  <h3 class="label" id="s-hm-scenes">Scenes</h3>
  <div class="group">
    {#each v.scenes as s, i (s.id || i)}
      {#if sceneAt === i}{@render sceneForm()}{:else}
        <div class="row"><Icon name="sparkles" /><span class="grow">{s.name}<small>{s.steps.map((x) => stepText(x, v.devices)).join(', ') || 'Nothing'}</small></span>
          <button type="button" class="btn sm press" disabled={!s.id || running === s.id} onclick={() => play(s)}>{#if running === s.id}<span class="spin"></span>{:else}<Icon name="play" size={14} />{/if}Run</button>
          <button type="button" class="ib sm press" aria-label={`Edit ${s.name}`} disabled={sceneAt >= 0} onclick={() => editScene(i, s)}><Icon name="edit" size={15} /></button></div>
      {/if}
    {:else}
      {#if sceneAt < 0}<div class="row"><small class="none">No scenes yet. A scene sets several devices at once, like “Movie night”.</small></div>{/if}
    {/each}
    {#if sceneAt >= v.scenes.length}{@render sceneForm()}{/if}
    {#if sceneAt < 0}<div class="row"><button type="button" class="btn sm press" disabled={!controllable.length} onclick={() => editScene(v.scenes.length)}><Icon name="plus" size={14} />New scene</button></div>{/if}
  </div>

  <!-- ===== cameras ===== -->
  <h3 class="label" id="s-hm-cameras">Cameras</h3>
  <div class="group">
    {#each v.cameras as c (c.id)}
      <div class="row col" class:off={!!c.hidden}>
        <Icon name="camera" />
        <span class="grow">
          {#if c.id in rename}
            <input class="input nm" bind:value={rename[c.id]} maxlength="64" aria-label="Camera name" onkeydown={(e) => { if (e.key === 'Enter') saveName(c.id); if (e.key === 'Escape') delete rename[c.id]; }} onblur={() => saveName(c.id)} />
          {:else}{c.name}{/if}
          {#if c.motion?.motion}<small class="badge mo">Motion</small>{/if}
          <small>{[c.model, streamText(c.live), motionText(c.motion, tnow)].filter(Boolean).join(' · ')}</small>
        </span>
        <label class="inl"><small>Armed</small><button type="button" class="switch" role="switch" aria-checked={c.armed} aria-label={`${c.name} armed`} onclick={() => arm(c.id, !c.armed)}></button></label>
        <button type="button" class="btn sm press" aria-pressed={!!liveOn[c.id]} onclick={() => (liveOn[c.id] = !liveOn[c.id])}><Icon name={liveOn[c.id] ? 'stop' : 'play'} size={14} />{liveOn[c.id] ? 'Close' : 'Live'}</button>
        {#if liveOn[c.id]}<div class="full"><HomeCameraView camera={c} /></div>{/if}
        <div class="full opts">
          <label>Record<select class="input sel" value={c.record} disabled={busy} onchange={(e) => run(() => putCamera(c.id, { record: e.currentTarget.value }), 'Saved')}>
            <option value="main">Main stream{c.main?.width ? ` (${streamText(c.main)})` : ''}</option>
            <option value="sub">Sub stream{c.live?.width ? ` (${streamText(c.live)})` : ''}</option></select></label>
          <button type="button" class="btn sm ghost press" onclick={() => (rename[c.id] = c.name)}><Icon name="edit" size={14} />Rename</button>
          {#if delCam === c.id}
            <button type="button" class="btn sm press" onclick={() => (delCam = '')}>Keep</button>
            <button type="button" class="btn sm danger press" disabled={busy} onclick={() => run(() => deleteCamera(c.id), 'Camera removed').then(() => (delCam = ''))}>Remove {c.name}</button>
          {:else}
            <button type="button" class="btn sm ghost press" onclick={() => (delCam = c.id)}><Icon name="trash" size={14} />Remove…</button>
          {/if}
        </div>
        {#if c.record === 'main' && isHevc(c.main?.codec)}<small class="full">Main-stream clips are H.265. They play here only if this PC can decode HEVC.</small>{/if}
        {#if c.motion?.error}<small class="full warn">{c.motion.error}</small>{/if}
      </div>
    {:else}
      <div class="row"><small class="none">No cameras yet.</small></div>
    {/each}
  </div>

  <h3 class="label" id="s-hm-add-camera">Add a camera</h3>
  <div class="group">
    <div class="row col"><Icon name="plus" /><span class="grow">An IP camera on this network<small>Most cameras that work with ONVIF. Orbithread finds its streams, motion events and pan and tilt.</small></span>
      {#if !camOpen}<button type="button" class="btn sm press" onclick={() => (camOpen = true)}><Icon name="plus" size={14} />Add camera</button>{/if}
      {#if camOpen}
        <form class="full form" onsubmit={(e) => { e.preventDefault(); addCam(); }}>
          <div class="mtest">
            <button type="button" class="btn sm press" disabled={finding || camBusy} onclick={find}>{#if finding}<span class="spin"></span>Looking…{:else}<Icon name="radar" size={14} />Find cameras{/if}</button>
            {#if found && !found.length}<small>None found. Type its address.</small>{/if}
          </div>
          {#if found && found.length > 1}
            <div class="chips">{#each found as f (f.host)}<button type="button" class="btn sm ghost press" aria-pressed={cam.host === f.host} onclick={() => { cam.host = f.host; if (!cam.name && f.name) cam.name = f.name; }}>{f.name || f.host}<small>{f.host}</small></button>{/each}</div>
          {/if}
          <label>Address<input class="input" bind:value={cam.host} placeholder="192.168.1.43:8000" autocomplete="off" spellcheck="false" disabled={camBusy} /></label>
          <label>User<input class="input" bind:value={cam.user} autocomplete="off" spellcheck="false" disabled={camBusy} /></label>
          <label>Password<input class="input" type="password" bind:value={cam.password} autocomplete="new-password" disabled={camBusy} /></label>
          <label>Name<input class="input" bind:value={cam.name} maxlength="64" placeholder="Front door" autocomplete="off" disabled={camBusy} /></label>
          {#if camBusy}<small role="status"><span class="spin"></span> Talking to the camera… {camSec} s. This can take up to 45 s.</small>{/if}
          {#if camErr}<small class="err" role="alert">{camErr}</small>{/if}
          <div class="fb">
            <button type="button" class="btn sm press" disabled={camBusy} onclick={() => { camOpen = false; camErr = ''; }}>Cancel</button>
            <button class="btn sm primary press" disabled={camBusy}>Add</button>
          </div>
        </form>
      {/if}
    </div>
  </div>

  <!-- ===== clips ===== -->
  <h3 class="label" id="s-hm-clips">Clips</h3>
  <div class="group">
    {#if v.cameras.length > 1}
      <div class="row"><Icon name="film" /><span class="grow">Show</span>
        <select class="input sel" bind:value={clipCam} onchange={() => loadClips()} aria-label="Camera">
          <option value="">All cameras</option>{#each v.cameras as c (c.id)}<option value={c.id}>{c.name}</option>{/each}</select></div>
    {/if}
    {#if clips === null}<div class="row"><small class="none">Loading…</small></div>
    {:else if !clips.length}<div class="row"><small class="none">No clips yet. Armed cameras record when something moves.</small></div>
    {:else}
      {#each shownClips as k (k.id)}
        <div class="row col">
          <Icon name="film" /><span class="grow">{camName(k.camera)}{#if k.live}<small class="badge mo">Recording</small>{/if}{#if k.uploaded}<small class="badge">On Drive</small>{/if}
            <small>{[clipWhen(k.start, tnow), secsText(k.seconds), bytesText(k.bytes), isHevc(k.codec) ? 'H.265' : ''].filter(Boolean).join(' · ')}</small></span>
          <button type="button" class="ib sm press" aria-label={playing === k.id ? 'Close the clip' : 'Play'} onclick={() => { playErr = ''; playing = playing === k.id ? '' : k.id; }}><Icon name={playing === k.id ? 'stop' : 'play'} size={15} /></button>
          <a class="ib sm press" href={clipUrl(k.id, true)} download aria-label="Download"><Icon name="download" size={15} /></a>
          {#if delClip === k.id}
            <button type="button" class="btn sm press" onclick={() => (delClip = '')}>Keep</button>
            <button type="button" class="btn sm danger press" onclick={() => dropClip(k.id)}>Delete</button>
          {:else}
            <button type="button" class="ib sm press" aria-label="Delete the clip" onclick={() => (delClip = k.id)}><Icon name="trash" size={15} /></button>
          {/if}
          {#if playing === k.id}
            <div class="full">
              <!-- svelte-ignore a11y_media_has_caption -->
              <video class="clip" controls autoplay src={clipUrl(k.id)} onerror={() => (playErr = isHevc(k.codec) ? 'This clip is H.265, and this PC can’t play HEVC here. Download it and play it in VLC, or record the sub stream instead.' : 'This clip can’t play here. Download it instead.')}></video>
              {#if playErr}<small class="warn">{playErr}</small>{/if}
            </div>
          {/if}
        </div>
      {/each}
      {#if clips.length > 20}<div class="row"><button type="button" class="btn sm ghost press" onclick={() => (allClips = !allClips)}>{allClips ? 'Show less' : `Show all ${clips.length}`}</button></div>{/if}
    {/if}
  </div>

  <!-- ===== recording ===== -->
  <h3 class="label" id="s-hm-recording">Recording</h3>
  <div class="group">
    {#if v.recording}
      {@const r = v.recording}
      <div class="row col"><Icon name="timer" /><span class="grow">When something moves<small>0 days or 0 GB means no limit.</small></span>
        <div class="nums">
          {#each REC_KEYS as k (k)}
            {@const lim = REC_LIMITS[k]}
            <label title={`${lim[0]}–${lim[1]} ${lim[3]}`}>{lim[2]}<input class="input n" type="number" min={lim[0]} max={lim[1]} value={r[k]} disabled={busy} onchange={(e) => setRec(k, e)} />{lim[3]}</label>
          {/each}
        </div></div>
      <div class="row col" id="s-hm-folder"><Icon name="folder" /><span class="grow">Clips folder<small>{v.clipsAt ?? ''}</small>
        {#if v.driveFolder && r.folder !== v.driveFolder}<small>Your notes are in Google Drive: save clips beside them and Drive for desktop uploads them, no sign-in. Clips deleted here go to Drive’s bin.</small>{/if}</span>
        <div class="full ctl">
          <input class="input" type="text" placeholder="Orbithread’s own folder" value={r.folder ?? ''} disabled={busy} aria-label="Clips folder"
            onchange={(e) => { const f = (e.currentTarget as HTMLInputElement).value.trim(); if (f !== (r.folder ?? '')) run(() => putHomeSettings({ recording: { folder: f } }), f ? 'Clips go to that folder' : 'Clips stay in Orbithread’s folder'); }} />
          {#if v.driveFolder && r.folder !== v.driveFolder}<button type="button" class="btn" disabled={busy} onclick={() => run(() => putHomeSettings({ recording: { folder: v.driveFolder } }), 'Clips go to Google Drive')}>Use Google Drive</button>{/if}
          {#if r.folder}<button type="button" class="btn" disabled={busy} onclick={() => run(() => putHomeSettings({ recording: { folder: '' } }), 'Clips stay in Orbithread’s folder')}>Use Orbithread’s folder</button>{/if}
        </div>
        <small class="full">Clips already saved stay where they are.</small></div>
    {/if}
  </div>

  <!-- ===== Google Drive ===== -->
  <h3 class="label" id="s-hm-drive">Google Drive backup</h3>
  <div class="group">
    {#if v.drive}
      {@const d = v.drive}
      <div class="row col"><Icon name="upload" /><span class="grow">Copy clips to Google Drive<small>{driveLine(d)}</small>{#if d.error}<small class="warn">{d.error}</small>{/if}</span>
        <button type="button" class="switch" role="switch" aria-checked={!!d.on} aria-label="Copy clips to Google Drive" disabled={busy || !d.signedIn} onclick={() => setDrive({ on: !d.on }, d.on ? 'Drive backup off' : 'Drive backup on')}></button>
        <ol class="full how">
          <li>In the Google Cloud console, open APIs & Services and enable the Google Drive API.</li>
          <li>Set up the OAuth consent screen: External, and add yourself as a test user.</li>
          <li>Credentials → Create credentials → OAuth client ID → Desktop app. Copy its client ID and secret here.</li>
        </ol>
        <div class="full form">
          <label>Client ID<input class="input" value={d.clientId || ''} autocomplete="off" spellcheck="false" disabled={busy} onchange={(e) => setDrive({ clientId: e.currentTarget.value.trim() })} /></label>
          <label>Client secret<input class="input" type="password" value="" placeholder={d.hasSecret ? 'Saved' : ''} autocomplete="new-password" spellcheck="false" disabled={busy} onchange={driveSecret} /></label>
          <label title="0 keeps them">Keep on Drive<input class="input n" type="number" min={DRIVE_DAYS[0]} max={DRIVE_DAYS[1]} value={d.keepDays ?? 0} disabled={busy} onchange={driveDays} />days</label>
          <div class="fb">
            {#if d.signedIn}
              <button type="button" class="btn sm press" disabled={busy} onclick={() => run(() => driveSignout(), 'Signed out of Google Drive')}>Sign out</button>
            {:else}
              <button type="button" class="btn sm primary press" disabled={signing || !d.clientId || !d.hasSecret} onclick={signIn}>{#if signing || d.waiting}<span class="spin"></span>Finish signing in in your browser{:else}Sign in{/if}</button>
            {/if}
          </div>
        </div></div>
    {/if}
  </div>

{:else}
  <p class="hint lead">Loading…</p>
{/if}

{#snippet sceneForm()}
  {#if scene}
    {@const sc = scene}
    <div class="row col">
      <form class="full form sf" onsubmit={(e) => { e.preventDefault(); saveScene(); }}>
        <input class="input" bind:value={sc.name} maxlength="64" placeholder="Name, like Movie night" aria-label="Scene name" />
        {#each sc.steps as st, j (j)}
          <div class="step">
            <select class="input sel" bind:value={st.device} aria-label="Device">
              {#if !st.device}<option value="">Pick a device</option>{/if}
              {#each controllable as d (d.id)}<option value={d.id}>{d.name}</option>{/each}</select>
            <select class="input sel" value={st.set.on === false ? 'off' : 'on'} aria-label="On or off" onchange={(e) => (st.set = e.currentTarget.value === 'off' ? { on: false } : { on: true })}>
              <option value="on">On</option><option value="off">Off</option></select>
            {#if st.set.on !== false && isLight(st.device)}
              <label>at<input class="input n" type="number" min="1" max="100" placeholder="—" value={st.set.brightness ?? ''} aria-label="Brightness"
                onchange={(e) => { const n = Number(e.currentTarget.value); st.set = { ...st.set, brightness: e.currentTarget.value && n >= 1 && n <= 100 ? Math.round(n) : undefined }; }} />%</label>
            {/if}
            <small class="grow">{commandText(cleanCommand(st.set))}</small>
            <button type="button" class="ib sm press" aria-label="Remove step" onclick={() => sc.steps.splice(j, 1)}><Icon name="close" size={14} /></button>
          </div>
        {/each}
        <div><button type="button" class="btn sm press" onclick={() => sc.steps.push({ device: controllable[0]?.id || '', set: { on: true } })}><Icon name="plus" size={14} />Add a device</button></div>
        <div class="fb">
          {#if sceneAt < (view?.scenes.length || 0)}<button type="button" class="btn sm danger press" disabled={busy} onclick={() => dropScene(sceneAt)}><Icon name="trash" size={14} />Delete</button>{/if}
          <span class="grow"></span>
          <button type="button" class="btn sm press" onclick={() => { scene = null; sceneAt = -1; }}>Cancel</button>
          <button class="btn sm primary press" disabled={busy}>Save</button>
        </div>
      </form>
    </div>
  {/if}
{/snippet}

<style>
  .label { padding: 14px 4px 2px; scroll-margin-top: 8px; }
  .label.first { padding-top: 2px; }
  .lead { padding: 8px 4px; }
  .sel { width: auto; min-height: 32px; padding: 4px 8px; font-size: 13px; }
  .row.col { flex-wrap: wrap; }
  .row.sub { min-height: 0; padding-top: 8px; padding-bottom: 0; }
  .row.off > .grow, .row.off > :global(svg) { opacity: .55; }
  .switch:disabled { opacity: .5; cursor: default; }
  .warn { color: var(--warn); }
  .err { color: var(--bad); }
  .n { width: 76px; min-height: 32px; padding: 4px 8px; font-size: 13px; }
  .u { color: var(--muted); font-size: 13px; min-width: 36px; }
  .cap { color: var(--muted); font-size: var(--fs-meta); text-transform: uppercase; letter-spacing: .04em; }
  .none { color: var(--muted); }
  .badge { display: inline-block !important; margin-left: 6px; padding: 0 6px; border-radius: 999px; border: 1px solid var(--line); font-size: 11px; color: var(--muted); }
  .badge.mo { color: var(--bad); border-color: color-mix(in srgb, var(--bad) 40%, var(--line)); }
  .inl { display: inline-flex; align-items: center; gap: 6px; }
  .inl small { color: var(--muted); }
  .full, .nums, .form, .how, .opts { flex: 1 1 100%; padding-left: 32px; }
  .ctl { display: grid; gap: 4px; }
  .ctl label { display: flex; align-items: center; gap: 8px; font-size: 13px; color: var(--muted); }
  .ctl input[type='range'] { flex: 1; max-width: 280px; }
  .inv { display: grid; grid-template-columns: max-content 1fr; gap: 2px 12px; margin: 4px 0; padding-inline-start: 50px; font-size: 13px; }
  .inv dt { color: var(--muted); }
  .inv dd { margin: 0; }
  .inv dd.warn { color: var(--bad, #d33); font-weight: 600; }
  .form { display: grid; gap: 8px; }
  .form label { display: inline-flex; align-items: center; justify-content: space-between; gap: 6px; max-width: 360px; font-size: 13px; color: var(--muted); }
  .form .input:not(.n):not(.sel) { max-width: 220px; min-height: 32px; padding: 4px 8px; font-size: 13px; }
  .sf > .input { max-width: 360px !important; }
  .fb { display: flex; gap: 6px; justify-content: flex-end; align-items: center; max-width: 360px; }
  .sf .fb { max-width: none; }
  .nums, .opts { display: flex; flex-wrap: wrap; gap: 8px 16px; align-items: center; }
  .nums label, .opts label { display: inline-flex; align-items: center; gap: 6px; font-size: 13px; color: var(--muted); }
  .how { margin: 4px 0; padding-right: 8px; font-size: 13px; color: var(--muted); display: grid; gap: 2px; padding-inline-start: 50px; }
  .mtest, .chips { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
  .chips small { margin-left: 6px; color: var(--muted); }
  .step { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
  .step label { display: inline-flex; align-items: center; gap: 6px; font-size: 13px; color: var(--muted); }
  .step small { color: var(--muted); }
  .nm { max-width: 240px; min-height: 30px; padding: 2px 8px; font-size: 13px; }
  .clip { width: 100%; max-height: 420px; border-radius: 12px; background: #000; }
  .probs { margin: 0 0 8px; padding: 8px 12px; border-radius: 12px; font-size: 13px; color: var(--warn); background: color-mix(in srgb, var(--warn) 10%, var(--surface)); }
  @media (max-width: 520px) { .full, .nums, .form, .how, .opts { padding-left: 0; } .how { padding-inline-start: 18px; } }
</style>
