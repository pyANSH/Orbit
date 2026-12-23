<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Settings → Voice → Claude Code (PROTOCOL 49.7, 49.13): the one Claude Code that Quick search, voice and meetings
  // ask: the switch, where it runs, its folder, the agent and the model. The conversation itself is in Quick search's
  // answer and in a terminal (claude --resume), not here.
  import Icon from './Icon.svelte';
  import { CLAUDE_MODELS, MODEL_OTHER, modelChoice, modelToSave } from '../lib/claudeagent';
  import { distroBody, distroChoice, whereBody, whereRows, whereSaved, wslDirBody, type ClaudeWhere } from '../lib/claudewhere';
  import { host } from '../lib/session.svelte';
  import { toast } from '../lib/ui.svelte';
  import { claudeLine, putVoice, type VoicePatch, type VoiceSettings } from '../lib/voice';
  import { modelLabel, putVoiceKey, type VoiceKey } from '../lib/voicekey';

  let { v = $bindable(), k, onkey }: { v: VoiceSettings | null; k: VoiceKey | null; onkey: (k: VoiceKey | null) => void } = $props();
  let busy = $state(false), errs = $state<{ where?: string; dir?: string; model?: string }>({});

  // put saves one thing; what the agent refuses shows under its field, and the field goes back.
  async function put(p: VoicePatch, field: 'where' | 'dir' | 'model', msg: (v: VoiceSettings) => string, back: () => void): Promise<boolean> {
    busy = true; errs = { ...errs, [field]: '' };
    try { v = await putVoice(p); toast(msg(v)); return true; }
    catch (e) { back(); errs = { ...errs, [field]: (e as Error).message }; return false; } finally { busy = false; }
  }
  const status = $derived(v ? claudeLine(v.claude) : { text: '', tone: '' as const });
  const place = $derived(v ? whereRows(v.claude) : null);
  const wsl = $derived(v?.claude.where === 'wsl');
  function flip() {
    if (!v) return;
    const on = !v.claude.enabled;
    busy = true;
    putVoice({ claude: { enabled: on } }).then((x) => { v = x; toast(on ? 'Ask Claude on' : 'Ask Claude off'); }, (e) => toast((e as Error).message, { error: true })).finally(() => (busy = false));
  }
  const pickWhere = (e: Event) => { const el = e.currentTarget as HTMLSelectElement; put(whereBody(el.value as ClaudeWhere), 'where', (x) => whereSaved(x.claude, host.here), () => (el.value = v?.claude.where ?? '')); };
  const pickDistro = (e: Event) => { const el = e.currentTarget as HTMLSelectElement; put(distroBody(el.value), 'where', (x) => whereSaved(x.claude, host.here), () => (el.value = v ? distroChoice(v.claude) : '')); };
  function saveDir(e: Event) {
    if (!v) return;
    const el = e.currentTarget as HTMLInputElement, dir = el.value.trim(), old = wsl ? v.claude.wslDir ?? '' : v.claude.dir;
    if (dir !== old) put(wsl ? wslDirBody(dir) : { claude: { dir } }, 'dir', () => (dir ? `Claude works in ${dir}` : 'Claude works in your home folder'), () => (el.value = old));
  }

  // One model for questions, meeting answers and notes: an alias, or a name typed in (the agent refuses what isn't a
  // model name). Opus is saved as '' (the default). Meetings have a setting of their own, kept the same from here on.
  let other = $state(false);
  const sel = $derived(other ? MODEL_OTHER : modelChoice(v?.claude.model ?? ''));
  const meet = $derived(k && v && k.claude && (k.meetModel || 'opus') !== (v.claude.model || 'opus') ? k.meetModel || 'opus' : '');
  async function model(m: string, back: () => void) {
    if (!(await put({ claude: { model: m } }, 'model', () => `Claude answers with ${modelLabel(m || 'opus')}`, back))) return;
    other = false;
    if (k?.claude && k.meetModel !== m) putVoiceKey({ meetModel: m }).then(onkey, (e) => toast((e as Error).message, { error: true }));
  }
  function pickModel(e: Event) {
    const el = e.currentTarget as HTMLSelectElement, c = el.value;
    other = c === MODEL_OTHER;
    if (!other) model(modelToSave(c), () => (el.value = modelChoice(v?.claude.model ?? '')));
  }
  function typed(e: Event) {
    const el = e.currentTarget as HTMLInputElement, m = el.value.trim();
    if (m && m !== v?.claude.model) model(m, () => (el.value = modelChoice(v?.claude.model ?? '') === MODEL_OTHER ? v?.claude.model ?? '' : ''));
  }
</script>

{#if v}
  <h3 class="label">Claude Code</h3>
  <div class="group">
    <div class="row" id="s-voice-claude"><Icon name="message" /><span class="grow">Ask Claude<small class:ok={status.tone === 'ok'} class:err={status.tone === 'err'}>{status.text}</small>
        <small>Anything in Quick search that isn’t an Orbithread command, or “Orbit, ask Claude …”. It reads its folder, your notes and the web, and can’t change or run anything.</small></span>
      <button type="button" class="switch" role="switch" aria-checked={v.claude.enabled} aria-label="Ask Claude" disabled={busy || (!v.claude.found && !v.claude.enabled)} onclick={flip}></button></div>
    {#if place?.where}
      <div class="row" id="s-voice-claude-where"><Icon name="terminal" /><span class="grow">Claude Code runs{#if errs.where}<small class="err" role="alert">{errs.where}</small>{/if}</span>
        <select class="input" aria-label="Where Claude Code runs" value={v.claude.where ?? ''} disabled={busy} onchange={pickWhere}>
          <option value="">On {host.here}</option><option value="wsl">In WSL</option>
        </select></div>
      {#if place.distro}
        <div class="row" id="s-voice-claude-distro"><Icon name="server" /><span class="grow">Distribution</span>
          {#if place.distro === 'text'}<small>{v.claude.wsl?.distros[0]}</small>{:else}
            {@const w = v.claude.wsl}
            <select class="input" aria-label="WSL distribution Claude Code runs in" value={distroChoice(v.claude)} disabled={busy} onchange={pickDistro}>
              {#each w?.distros ?? [] as d (d)}<option value={d === w?.default ? '' : d}>{d}{d === w?.default ? ' (default)' : ''}</option>{/each}
              {#if v.claude.distro && !w?.distros.includes(v.claude.distro)}<option value={v.claude.distro}>{v.claude.distro} (not installed any more)</option>{/if}
            </select>{/if}</div>
      {/if}
    {/if}
    <div class="row fld" id={wsl ? 's-voice-claude-wsldir' : 's-voice-claude-dir'}><Icon name="folder" /><span class="grow">Folder<small>{wsl ? 'A Linux path. Empty: your WSL home folder.' : 'Empty: your home folder.'}</small>{#if errs.dir}<small class="err" role="alert">{errs.dir}</small>{/if}</span>
      {#key wsl}<input class="input" value={(wsl ? v.claude.wslDir : v.claude.dir) ?? ''} placeholder={(wsl ? v.claude.wslHome : v.claude.home) || 'Home folder'} maxlength="1024" spellcheck="false"
        aria-label="Folder Claude works in" disabled={busy} onchange={saveDir} />{/key}</div>
    <div class="row" id="s-voice-claude-agent"><Icon name="sparkles" /><span class="grow">Agent</span>
      <select class="input" aria-label="Agent that answers" value="claude" disabled={busy}>
        <option value="claude">Claude Code</option><option value="codex" disabled>Codex (not supported yet)</option>
      </select></div>
    <div class="row fld" id="s-voice-claude-model"><Icon name="gauge" /><span class="grow">Model<small>{meet ? `Meetings use ${modelLabel(meet)} until you pick one here.` : 'For questions, voice and meetings.'}</small>{#if errs.model}<small class="err" role="alert">{errs.model}</small>{/if}</span>
      <span class="pick"><select class="input" aria-label="Model Claude answers with" value={sel} disabled={busy} onchange={pickModel}>
        {#each CLAUDE_MODELS as m (m.id)}<option value={m.id}>{m.label}{m.id === 'opus' ? ' (default)' : ''}</option>{/each}
        <option value={MODEL_OTHER}>Another model…</option>
      </select>
      {#if sel === MODEL_OTHER}<input class="input" value={modelChoice(v.claude.model) === MODEL_OTHER ? v.claude.model : ''} placeholder="claude-sonnet-4-5" maxlength="64" spellcheck="false"
        aria-label="Model name" disabled={busy} onchange={typed} />{/if}</span></div>
  </div>
{/if}

<style>
  .label { padding: 14px 4px 2px; }
  small.ok { color: var(--ok); }
  small.err { color: var(--bad, var(--err)); }
  .row > .input { flex: 0 1 260px; width: auto; min-width: 0; }
  .pick { flex: 0 1 260px; display: flex; flex-direction: column; gap: 6px; }
  @media (max-width: 560px) { .fld { flex-wrap: wrap; } .fld .grow { flex: 1 1 70%; } .fld > .input, .fld .pick { flex: 1 1 100%; } }
</style>
