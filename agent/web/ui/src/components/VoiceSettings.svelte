<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Settings → Voice (docs/PROTOCOL.md 49): one table of what the microphone is used for (voice commands, listening to
  // a meeting, recording it, dictation), each with its check box and the speech model that reads it; one microphone and
  // the languages spoken for all of them; dictation's own rows; and the Claude Code that voice, Quick search and
  // meetings ask (ClaudeCodeSettings). Shortcuts are on the Keyboard shortcuts page, what a call starts is on Meetings.
  // Everything else voice can do stays as it was set (Settings file). Windows and macOS only: hidden elsewhere.
  import { onDestroy, onMount } from 'svelte';
  import Icon from './Icon.svelte';
  import HoldButton from './HoldButton.svelte';
  import VoiceSetup from './VoiceSetup.svelte';
  import ClaudeCodeSettings from './ClaudeCodeSettings.svelte';
  import WorkSettings from './WorkSettings.svelte'; // where heavy work runs (PROTOCOL 61)
  import DictationSettings from './DictationSettings.svelte'; // Dictation (PROTOCOL 49.18)
  import { api } from '../lib/api';
  import { claudeKeysOf } from '../lib/claudekeys';
  import { dictLine, dictOf, getDictation, putDictation, type Dictation, type DictPatch } from '../lib/dictate';
  import { featureIds } from '../lib/features';
  import { featureOn, setFeature } from '../lib/features.svelte';
  import { host } from '../lib/session.svelte';
  import { openSheet, toast } from '../lib/ui.svelte';
  import { COST, getMics, getVoice, installModel, installVoice, LANGUAGES_MAX, LISTEN, listenHint, listenOf, mainMic, mb, modelCost, modelState, putVoice, quoted,
    statusLine, uninstallModel, uninstallVoice, type Mic, type SpeechModelView, type VoiceListen, type VoicePatch, type VoiceSettings } from '../lib/voice';
  import { getVoiceKey, putVoiceKey, type VoiceKey } from '../lib/voicekey';
  import { langsLine, langsOf, langsToggled } from '../lib/voicelang';
  import { removeVoice } from '../lib/voicesetup';

  type Use = 'voice' | 'meet' | 'record' | 'dictate';
  let v = $state<VoiceSettings | null>(null), d = $state<Dictation | null>(null), k = $state<VoiceKey | null>(null), shell = $state<any>(null);
  let mics = $state<Mic[]>([]), busy = $state(false), warn = $state(false), wantOn = $state(false);
  let open = $state<Use | ''>(''); // whose speech models are shown
  let want = $state<{ use: Use; id: string } | null>(null); // a model being downloaded for a use: used once it's here
  let langs = $state(false), cmds = $state(false);
  let timer: ReturnType<typeof setInterval> | undefined;

  const load = () => getVoice().then((x) => { v = x; maybeOn(); maybeUse(); }).catch(() => {});
  const loadDict = () => getDictation().then((x) => (d = dictOf(x))).catch(() => {});
  const loadMics = () => getMics().then((m) => (mics = m)).catch(() => {});
  onMount(() => {
    load(); loadDict(); loadMics();
    getVoiceKey().then((x) => (k = x)).catch(() => {});
    api('/api/app/shell').then((r) => (shell = r)).catch(() => {}); // is there a shortcut that listens (On demand)
    timer = setInterval(() => {
      if (document.hidden) return;
      if (v && (v.enabled || v.status.installing || v.models.some((m) => m.installing))) load();
      if (d?.installing) loadDict();
    }, 1500);
  });
  onDestroy(() => clearInterval(timer));

  const meetHere = $derived(featureIds(host.os).has('meetings')), meetOn = $derived(meetHere && featureOn('meetings'));
  const here = $derived(mainMic(mics)), micKnown = $derived(!!v?.mic && mics.some((m) => m.id === v!.mic));
  const line = $derived(statusLine(v)), listen = $derived(listenOf(v));
  const listenLine = $derived(v && listen === 'demand' ? listenHint(v, !!claudeKeysOf(shell).claude?.key) : null);

  async function act(f: () => Promise<unknown>, msg = '') {
    busy = true;
    try { await f(); if (msg) toast(msg); return true; } catch (e) { toast((e as Error).message, { error: true }); return false; } finally { busy = false; }
  }
  const save = (p: VoicePatch, msg?: string) => act(async () => { v = await putVoice(p); }, msg);
  const saveDict = (p: DictPatch, msg?: string) => act(async () => { d = dictOf(await putDictation(p)); }, msg);

  // Automatic: this computer's main microphone, taken when a use that needs one is turned on.
  async function needMic(): Promise<boolean> {
    if (v?.mic) return true;
    const m = mainMic(mics);
    if (m) return save({ mic: m.id, micName: m.name });
    toast('Choose a microphone first', { error: true });
    return false;
  }
  function pickMic(id: string) {
    const m = id ? mics.find((x) => x.id === id) : here;
    if (m) save({ mic: m.id, micName: m.name }, `Listening only to ${m.name}`).then(loadDict);
    else toast(`Orbithread can’t tell which microphone is the main one. Pick one.`, { error: true });
  }

  // Voice commands: Live, On demand or Off. Turning on asks first: the model keeps memory and some CPU busy for as long
  // as voice is on. maybeOn turns it on once the download it asked for is done.
  let wantListen = $state<VoiceListen>('live');
  function maybeOn() {
    if (!wantOn || !v || !v.status.installed || v.status.installing) return;
    wantOn = false;
    if (!v.status.error) save({ enabled: true, listen: wantListen }, 'Voice commands on. Say “Orbit, pause”.');
  }
  async function mode(m: VoiceListen | 'off') {
    if (!v) return;
    if (m === 'off') { warn = false; wantOn = false; return save({ enabled: false }, 'Voice commands off'); }
    wantListen = m;
    if (v.enabled) return save({ listen: m }, m === 'demand' ? 'Voice listens only when you press a shortcut' : 'Voice listens for “Orbit, …”');
    if (await needMic()) warn = true;
  }
  function turnOn() {
    warn = false;
    if (v?.status.installed) return save({ enabled: true, listen: wantListen }, 'Voice commands on. Say “Orbit, pause”.');
    act(async () => { v = await installVoice(); wantOn = true; });
  }
  async function flipDict() {
    if (!d || (!d.on && !(await needMic()))) return;
    await saveDict({ on: !d.on }, d.on ? 'Dictation off' : 'Dictation on');
  }

  // The speech model each use reads with. '' = the one voice commands use.
  const modelOf = (u: Use) => (u === 'voice' ? v?.model : u === 'dictate' ? d?.speech : k?.meetSpeech) ?? '';
  const nameOf = (id: string) => v?.models.find((m) => m.id === id)?.name ?? id;
  const modelName = (u: Use) => (modelOf(u) ? nameOf(modelOf(u)) : 'Same as voice commands');
  const downloading = $derived(!!v && (v.status.installing || v.models.some((m) => m.installing)));
  const USE: Record<Use, string> = { voice: 'Voice commands', meet: 'Meetings', record: 'Meetings', dictate: 'Dictation' };
  function use(u: Use, id: string) {
    const msg = `${USE[u]}: ${id ? nameOf(id) : 'the same speech model as voice commands'}`;
    if (u === 'voice') return save({ model: id }, msg);
    if (u === 'dictate') return saveDict({ speech: id }, msg);
    return act(async () => { k = await putVoiceKey({ meetSpeech: id }); }, msg);
  }
  const download = (u: Use, m: SpeechModelView) => act(async () => { v = m.id === 'light' ? await installVoice() : await installModel(m.id); want = { use: u, id: m.id }; });
  function maybeUse() {
    const m = want && v?.models.find((x) => x.id === want!.id);
    if (!want || !m || m.installing) return;
    const u = want.use;
    want = null;
    if (m.installed && modelOf(u) !== m.id) use(u, m.id);
  }
  function remove(m: SpeechModelView) {
    if (m.id !== 'light') return act(async () => { v = await uninstallModel(m.id); }, `${m.name} deleted`).then(loadDict);
    act(async () => { v = await uninstallVoice(); }, 'Speech model deleted').then(loadDict);
  }
  // Remove voice on a Mac (PROTOCOL 49.1): the speech runtime and every model and voice go, and voice turns off.
  function removeAll() {
    if (!confirm('Remove voice? Voice commands turn off, and the speech runtime and every speech model and voice are deleted from this Mac. Set up voice downloads them again.')) return;
    act(async () => { v = await removeVoice(); }, 'Voice removed').then(loadDict);
  }

  // Languages: any of them, one to LANGUAGES_MAX, for everything voice reads. Dictation follows ('' = as set for voice).
  async function tickLang(id: string) {
    if (!v) return;
    const next = langsToggled(langsOf(v), id);
    if (!next.length) return toast('Orbithread needs at least one language', { error: true });
    if (next.length > LANGUAGES_MAX) return toast(`At most ${LANGUAGES_MAX} languages`, { error: true });
    if (await save({ languages: next }) && d?.language) saveDict({ language: '' });
  }

  const commandOn = (intent: string) => !!v && !v.off.includes(intent) && (intent !== 'sleep' || !!v.allowSleep);
  function setCommand(intent: string, on: boolean) {
    if (!v) return;
    const off = on ? v.off.filter((x) => x !== intent) : [...v.off, intent];
    save(intent === 'sleep' ? { off, allowSleep: on } : { off });
  }
  const dictStatus = $derived(d ? dictLine(d) : null);
</script>

{#snippet models(u: Use)}
  <button type="button" class="btn sm ghost press mdl" aria-expanded={open === u} aria-label="Speech model for {USE[u].toLowerCase()}: {modelName(u)}" onclick={() => (open = open === u ? '' : u)}>
    <span>{modelName(u)}</span><Icon name="chevron_down" size={14} /></button>
{/snippet}
<!-- the models under a use's row: download, use, delete, in place -->
{#snippet panel(u: Use)}
  {#if open === u && v}
    <div class="models" role="group" aria-label="Speech models for {USE[u].toLowerCase()}">
      {#if u !== 'voice'}
        <div class="m"><span class="grow"><b>Same as voice commands</b><small>{nameOf(v.model)}. Takes no extra memory.</small></span>
          {#if modelOf(u)}<button type="button" class="btn sm press" disabled={busy} onclick={() => use(u, '')}>Use</button>{:else}<small class="ok">In use</small>{/if}</div>
      {/if}
      {#each v.models as m (m.id)}
        {@const mine = modelOf(u) === m.id}
        {@const st = mine || !m.chosen ? modelState(m) : { text: 'Downloaded', tone: '' as const }}
        <div class="m"><span class="grow"><b>{m.name}</b><small>{m.line}</small><small>{modelCost(m)}</small>
            {#if !mine || !m.installed || st.tone === 'err'}<small class:err={st.tone === 'err'}>{st.text}</small>{/if}
            {#if m.installing}<span class="bar"><span style:width="{Math.round((m.progress ?? 0) * 100)}%"></span></span>{/if}</span>
          {#if mine && m.installed}<small class="ok">In use</small>
          {:else if m.installed}<button type="button" class="btn sm press" disabled={busy} aria-label="Use {m.name}" onclick={() => use(u, m.id)}>Use</button>{/if}
          {#if !m.installed && !m.installing}
            <button type="button" class="btn sm press" disabled={busy || downloading} title={downloading ? 'One download at a time' : undefined} aria-label="Download {m.name}" onclick={() => download(u, m)}>Download</button>
          {:else if m.installed && !(host.mac && m.id === 'light')}
            <HoldButton cls="btn sm ghost press" label={`Delete ${m.name}`} disabled={busy || v.meeting.reading === m.id} onconfirm={() => remove(m)}>Delete</HoldButton>
          {/if}</div>
      {/each}
    </div>
  {/if}
{/snippet}
{#snippet row(id: string, u: Use, name: string, on: boolean, flip: () => void, text: string, tone: string, off: boolean)}
  <div class="row use" {id}><input type="checkbox" checked={on} disabled={busy || off} aria-label={name} onclick={(e) => { e.preventDefault(); flip(); }} />
    <span class="grow">{name}<small class:ok={tone === 'ok'} class:err={tone === 'err'}>{text}</small></span>
    {#if u === 'voice' && v}
      <select class="input" aria-label="How voice commands listen" value={v.enabled || wantOn ? listen : 'off'} disabled={busy || v.status.installing}
        onchange={(e) => { const el = e.currentTarget as HTMLSelectElement, m = el.value as VoiceListen | 'off'; mode(m); if (v && !v.enabled) el.value = 'off'; }}>
        {#each LISTEN as l (l.id)}<option value={l.id}>{l.label}</option>{/each}<option value="off">Off</option>
      </select>
    {/if}
    {#if u !== 'record'}{@render models(u)}{/if}</div>
{/snippet}

{#if v?.status.supported}
  <h3 class="label first">What Orbithread listens for</h3>
  <div class="group uses">
    <VoiceSetup onchange={() => { load(); loadDict(); }} />
    {@render row('s-voice', 'voice', 'Voice commands', v.enabled || wantOn, () => mode(v?.enabled ? 'off' : 'live'), line.text, line.tone, v.status.installing)}
    {#if listenLine?.tone === 'err' && v.enabled}<div class="row sub" data-anchor="voice"><small class="err">{listenLine.text}</small>
      <button type="button" class="btn sm press" onclick={() => openSheet('settings', 'keys')}>Open</button></div>{/if}
    {#if warn}
      <div class="warn" role="alertdialog" aria-labelledby="vw-t" aria-describedby="vw-d" data-anchor="voice">
        <Icon name="alert" />
        <div class="grow">
          <b id="vw-t">Voice commands use memory and CPU all the time</b>
          <ul id="vw-d">
            <li>About <b>{COST.ram}</b> of RAM while they’re on, for the speech model.</li>
            <li>{wantListen === 'live' ? `${COST.cpu}, because Orbithread is always listening to the microphone.` : 'On demand, the microphone is used only when you press a shortcut.'}</li>
            {#if !v.status.installed}<li>A one-time <b>{mb(v.downloadBytes)}</b> download.</li>{/if}
          </ul>
          <small>Nothing you say is saved or sent anywhere. Turning them off frees the memory right away.</small>
          <div class="bt">
            <button type="button" class="btn sm ghost press" onclick={() => (warn = false)}>Cancel</button>
            <button type="button" class="btn sm primary press" disabled={busy} onclick={turnOn}>{v.status.installed ? 'Turn on' : 'Download and turn on'}</button>
          </div>
        </div>
      </div>
    {/if}
    {#if v.status.installing}<div class="sub" data-anchor="voice"><span class="bar"><span style:width="{Math.round((v.status.progress ?? 0) * 100)}%"></span></span></div>{/if}
    <div class="pn" data-anchor="voice">{@render panel('voice')}</div>
    {#if meetHere}
      {@render row('s-voice-use-meet', 'meet', 'Meeting: listen', meetOn, () => setFeature('meetings', !meetOn, 'Meetings'), 'Follows a meeting and suggests what to say. Nothing is kept.', '', false)}
      <div class="pn" data-anchor="voice-use-meet">{@render panel('meet')}</div>
      {@render row('s-voice-record-on', 'record', 'Meeting: listen and record', v.meeting.record && meetOn, () => v && save({ meeting: { record: !v.meeting.record } }, v.meeting.record ? 'Meetings aren’t recorded' : 'Meetings Orbithread listens to are recorded'),
        meetOn ? 'Also keeps the sound, the transcript and notes in Orbithread Notes. Reads with the model above.' : 'Turn on listening first.', '', !meetOn)}
    {/if}
    {#if d}
      {@render row('s-voice-dictate', 'dictate', 'Dictation', d.on, flipDict, dictStatus?.text ?? '', dictStatus?.tone ?? '', false)}
      {#if d.installing}<div class="sub" data-anchor="voice-dictate"><span class="bar"><span style:width="{Math.round(d.progress * 100)}%"></span></span></div>{/if}
      <div class="pn" data-anchor="voice-dictate">{@render panel('dictate')}</div>
    {/if}
  </div>

  <div class="group">
    <div class="row" id="s-voice-mic"><Icon name="mic" /><span class="grow">Microphone<small>{v.mic ? 'Orbithread listens to this one only, whatever connects later.' : `Automatic takes ${host.here}’s main microphone${here ? `, ${here.name}` : ''}.`}</small></span>
      <select class="input" aria-label="Microphone" value={v.mic ?? ''} disabled={busy} onfocus={loadMics} onchange={(e) => pickMic((e.currentTarget as HTMLSelectElement).value)}>
        <option value="">Automatic{here ? ` (${here.name})` : ''}</option>
        {#if v.mic && !micKnown}<option value={v.mic}>{v.micName || 'Microphone'} (not connected)</option>{/if}
        {#each mics as m (m.id)}<option value={m.id}>{m.name}</option>{/each}
      </select></div>
    {#if v.languageChoices?.length}
      {@const on = langsOf(v)}
      {@const ll = langsLine(v)}
      <div class="row" id="s-voice-language"><Icon name="globe" /><span class="grow">Languages<small>{on.map((id) => v!.languageChoices!.find((l) => l.id === id)?.name ?? id).join(', ')}</small>
          {#if ll}<small class="err">{ll}</small>{/if}</span>
        <button type="button" class="btn sm press" aria-expanded={langs} onclick={() => (langs = !langs)}>{langs ? 'Done' : 'Change'}</button></div>
      {#if langs}
        <div class="langs" role="group" aria-label="Languages you speak" data-anchor="voice-language">
          {#each v.languageChoices as l (l.id)}<button type="button" class="chip" aria-pressed={on.includes(l.id)} disabled={busy} onclick={() => tickLang(l.id)}>{l.name}</button>{/each}
          <small>Pick what you speak, up to {LANGUAGES_MAX}. Fewer is more accurate. Orbithread’s own commands stay in English.</small>
        </div>
      {/if}
    {/if}
  </div>

  {#if d?.on}<DictationSettings bind:d />{/if}

  <WorkSettings />

  <ClaudeCodeSettings bind:v {k} onkey={(x) => (k = x)} />

  <h3 class="label">Commands</h3>
  <div class="group">
    <div class="row" id="s-voice-cmds"><Icon name="message" /><span class="grow">What you can say<small>Say “Orbit” and a command, like “Orbit, mute and lock the PC”.</small></span>
      <button type="button" class="btn sm ghost press" aria-expanded={cmds} onclick={() => (cmds = !cmds)}>{cmds ? 'Hide' : 'Show'}</button></div>
    {#if cmds}
      {#each v.commands as c (c.intent)}
        <div class="row"><span class="grow">{c.label}<small>{quoted(c)}{#if c.phrases.length > 1}{' '}· also {c.phrases.slice(1, 3).map((p) => `“${p}”`).join(', ')}{/if}</small></span>
          <button type="button" class="switch" role="switch" aria-checked={commandOn(c.intent)} aria-label={c.label} disabled={busy} onclick={() => setCommand(c.intent, !commandOn(c.intent))}></button></div>
      {/each}
    {/if}
    {#if host.mac && v.status.installed}<div class="row"><span class="grow"><small>Voice’s own files are on this Mac.</small></span>
      <button type="button" class="btn sm ghost press" disabled={busy} onclick={removeAll}>Remove voice</button></div>{/if}
  </div>
{/if}

<style>
  .label { padding: 14px 4px 2px; scroll-margin-top: 8px; }
  .label.first { padding-top: 2px; }
  .use input[type='checkbox'] { width: 18px; height: 18px; margin: 0; accent-color: var(--accent); flex: none; cursor: pointer; }
  .use input[type='checkbox']:disabled { cursor: default; }
  .row > select.input { flex: 0 1 auto; width: auto; min-width: 0; max-width: 260px; }
  .mdl { max-width: 210px; gap: 6px; }
  .mdl span { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .mdl :global(.icon) { flex: none; transition: transform .15s; }
  .mdl[aria-expanded='true'] :global(.icon) { transform: rotate(180deg); }
  .pn:empty { display: none; }
  .models { display: grid; gap: 2px; margin: 0 14px 10px 44px; padding: 4px 12px; border: 1px solid var(--line); border-radius: 12px; }
  .m { display: flex; align-items: center; gap: 8px; padding: 8px 0; }
  .m + .m { border-top: 1px solid var(--line); }
  .m .grow { flex: 1; min-width: 0; display: grid; }
  .m b { font-weight: 500; }
  small { color: var(--muted); font-size: var(--fs-meta); }
  .sub { display: flex; align-items: center; gap: 8px; padding: 2px 14px 10px 44px; }
  .sub small { flex: 1; }
  .sub .bar { flex: 1; }
  .langs { display: flex; flex-wrap: wrap; gap: 6px; padding: 2px 14px 12px 44px; }
  .langs small { flex-basis: 100%; }
  .chip { padding: 5px 11px; border-radius: 999px; border: 1px solid var(--line); background: transparent; color: var(--text); font-size: var(--fs-meta); cursor: pointer; }
  .chip:hover { border-color: var(--muted); }
  .chip[aria-pressed='true'] { background: var(--accent); border-color: var(--accent); color: var(--accent-text); }
  .warn { display: flex; gap: 12px; margin: 4px 14px 10px; padding: 12px 14px; border-radius: 12px;
    border: 1px solid color-mix(in srgb, var(--warn) 45%, transparent); background: color-mix(in srgb, var(--warn) 10%, transparent); }
  .warn > :global(svg) { color: var(--warn); flex: none; margin-top: 2px; }
  .warn ul { margin: 6px 0; padding-left: 18px; display: grid; gap: 2px; }
  .warn .bt { display: flex; gap: 6px; justify-content: flex-end; margin-top: 10px; }
  small.ok { color: var(--ok); }
  small.err { color: var(--bad, var(--err)); }
  .bar { display: block; height: 4px; border-radius: 2px; background: var(--line); overflow: hidden; }
  .bar > span { display: block; height: 100%; background: var(--accent); transition: width .4s ease; }
  @media (max-width: 560px) {
    .use { flex-wrap: wrap; }
    .use .grow { flex: 1 1 calc(100% - 40px); }
    .use > select.input { margin-left: 30px; max-width: calc(50% - 15px); }
    .row:not(.use) > select.input { max-width: 100%; }
    .use .mdl { margin-left: 30px; max-width: calc(100% - 30px); }
    .use > .input + .mdl { margin-left: 0; max-width: 160px; }
    .models { margin-left: 14px; }
  }
</style>
