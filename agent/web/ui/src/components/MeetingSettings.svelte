<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Settings → Meetings (PROTOCOL 49.8, 49.9): what a call does, and, for recorded meetings, the consent note, the
  // screenshots and how long the sound stays. The page's switch is the feature's. Which model reads a meeting and
  // whether it's recorded are in the Voice table; the shortcuts on the Keyboard shortcuts page. A meeting is started by
  // its call, by voice, by a shortcut or from Quick search.
  import { onMount } from 'svelte';
  import Icon from './Icon.svelte';
  import WorkWhere from './WorkWhere.svelte';
  import MeetingNotes from './MeetingNotes.svelte';
  import { MEET_AUTO, meetAuto, meetAutoHint, type MeetAuto } from '../lib/meetauto';
  import { host } from '../lib/session.svelte';
  import { openSheet, toast } from '../lib/ui.svelte';
  import { CONSENT_MAX, getVoice, KEEP_DAYS, putVoice, SHOTS, shotsHint, SYNC_WARNING, type MeetShots, type VoicePatch, type VoiceSettings } from '../lib/voice';

  let v = $state<VoiceSettings | null>(null), busy = $state(false);
  onMount(() => { getVoice().then((x) => (v = x)).catch(() => {}); });
  async function save(meeting: NonNullable<VoicePatch['meeting']>, msg?: string) {
    busy = true;
    try { v = await putVoice({ meeting }); if (msg) toast(msg); } catch (e) { toast((e as Error).message, { error: true }); } finally { busy = false; }
  }
</script>

{#if v?.status.supported}
  {@const m = v.meeting}
  <div class="group">
    <div class="row auto" id="s-voice-meeting"><Icon name="call" /><span class="grow"><span id="s-voice-meeting-auto">When a call starts</span><small>{meetAutoHint(m)}</small></span>
      <span class="seg" role="group" aria-label="When a call starts">
        {#each MEET_AUTO as a (a.mode)}<button type="button" aria-pressed={meetAuto(m) === a.mode} disabled={busy} onclick={() => save({ autoMode: a.mode as MeetAuto })}>{a.label}</button>{/each}
      </span></div>
    <div class="row" id="s-voice-record"><Icon name="film" /><span class="grow">Recording<small>{m.record ? 'On. The sound, transcript and notes are kept in Orbithread Notes.' : 'Off. Orbithread follows the meeting and keeps nothing.'}</small></span>
      <button type="button" class="btn sm press" onclick={() => openSheet('settings', 'voice-record-on')}>Change in Voice</button></div>
    <WorkWhere kinds={['meetings']} />
  </div>

  {#if m.record}
    <h3 class="label">Recorded meetings</h3>
    <div class="group">
      <div class="row" id="s-voice-record-ask"><Icon name="shield" /><span class="grow">Ask before recording<small>{m.ask ? 'Nothing is recorded until you press Start recording on the island.' : 'Recording starts with the meeting; the island offers Skip for 20 seconds.'}</small></span>
        <button type="button" class="switch" role="switch" aria-checked={m.ask} aria-label="Ask before recording" disabled={busy} onclick={() => save({ ask: !m.ask })}></button></div>
      <div class="row" id="s-voice-record-consent"><Icon name="message" /><span class="grow">Consent note<small>The island copies it for the meeting’s chat. Recording other people usually needs their consent.</small>
        <textarea class="input field" rows="2" maxlength={CONSENT_MAX} value={m.consent || m.consentDefault} disabled={busy} aria-label="Consent note"
          onchange={(e) => save({ consent: (e.currentTarget as HTMLTextAreaElement).value }, 'Consent note saved')}></textarea></span></div>
      {#if host.win}<!-- meeting screenshots: Windows only (lib/settings.ts WIN_ONLY) -->
        <div class="row" id="s-voice-record-shots"><Icon name="image" /><span class="grow">Screenshots<small>{shotsHint(m.shots)}</small></span>
          <select class="input" aria-label="Screenshots" value={m.shots ?? 'window'} disabled={busy} onchange={(e) => save({ shots: (e.currentTarget as HTMLSelectElement).value as MeetShots })}>
            {#each SHOTS as o (o.id)}<option value={o.id}>{o.label}</option>{/each}
          </select></div>
      {/if}
      <div class="row" id="s-voice-record-keep"><Icon name="trash" /><span class="grow">Delete recordings after<small>The notes and transcript stay.</small></span>
        <select class="input" aria-label="Delete recordings after" value={m.keepDays} disabled={busy} onchange={(e) => save({ keepDays: Number((e.currentTarget as HTMLSelectElement).value) })}>
          {#each KEEP_DAYS as k (k.days)}<option value={k.days}>{k.label}</option>{/each}
        </select></div>
      <div class="row"><Icon name="folder" /><span class="grow">Saved in<small class="path">{m.folder}</small><small>{SYNC_WARNING}</small></span></div>
    </div>
  {/if}
  <div class="group end">
    <MeetingNotes />
    <div class="row"><Icon name="keyboard" /><span class="grow">Meeting shortcuts</span><button type="button" class="btn sm press" onclick={() => openSheet('settings', 'keys')}>Keyboard shortcuts</button></div>
  </div>
{/if}

<style>
  .label { padding: 14px 4px 2px; }
  .row > select.input { flex: 0 1 230px; width: auto; min-width: 0; }
  .end { margin-top: 12px; }
  .input.field { display: block; width: 100%; margin-top: 8px; }
  textarea.field { resize: vertical; font: inherit; line-height: 1.4; }
  .path { overflow-wrap: anywhere; }
  @media (max-width: 640px) { .auto { flex-wrap: wrap; } .auto .grow { flex: 1 1 calc(100% - 40px); } .auto .seg { width: 100%; } }
</style>
