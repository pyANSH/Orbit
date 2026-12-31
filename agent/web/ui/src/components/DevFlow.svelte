<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Developer flow on a device view (docs/PROTOCOL.md 28): another PC's saved commands (Run → its output here,
  // like a terminal).
  import GatedButton from './GatedButton.svelte';
  import { actionAnswer, actionNeed } from '../lib/gate.svelte';
  import { tick } from 'svelte';
  import { slide } from 'svelte/transition';
  import Icon from './Icon.svelte';
  import { isSelf, nameOf } from '../lib/devices';
  import { MAX_OUT, ansiSegments, keepTail, runCommand, splitFinal, stopCommand } from '../lib/devflow.svelte';
  import { selfId } from '../lib/store.svelte';
  import { reduced, toast } from '../lib/ui.svelte';
  import type { Device } from '../lib/types';

  let { d }: { d: Device } = $props();
  const self = $derived(isSelf(d, selfId()));
  const other = $derived(!self && !!d.agent);
  const cmds = $derived(other ? d.customActions || [] : []);
  const ms = (n: number) => (reduced() ? 0 : n);

  // ---- commands: one run at a time, its output in a terminal panel ----
  let term = $state<{ label: string; name: string; text: string; end: string; running: boolean; job: string } | null>(null);
  let ctl: AbortController | null = null, pre = $state<HTMLElement>(), stick = true;
  const out = $derived(term ? splitFinal(term.text) : null);
  const segs = $derived(out ? ansiSegments(out.out) : []);

  async function start(c: { id: string; label: string }) {
    const id = d.id;
    ctl?.abort();
    const mine = new AbortController();
    ctl = mine;
    term = { label: c.label || c.id, name: c.id, text: '', end: '', running: true, job: '' };
    stick = true;
    let buf = '', timer = 0;
    const flushOut = () => { timer = 0; if (term && ctl === mine) term.text = keepTail(term.text + buf, MAX_OUT + 256); buf = ''; };
    try {
      await runCommand(d.id, c.id, (s) => { buf += s; if (!timer) timer = window.setTimeout(flushOut, 80); }, mine.signal, (j) => { if (term && ctl === mine) term.job = j; });
      actionAnswer(id, `custom:${c.id}`);
      clearTimeout(timer);
      flushOut();
      if (term && ctl === mine) {
        const e = splitFinal(term.text).end;
        term.end = !e ? 'Ended' : e.started ? `Started on ${nameOf(d)}` : e.stopped ? `Stopped · exit ${e.exit}` : `Exited with ${e.exit}`;
      }
    } catch (e) {
      if (!mine.signal.aborted) actionAnswer(id, `custom:${c.id}`, (e as Error).message);
      clearTimeout(timer);
      flushOut();
      if (term && ctl === mine) term.end = mine.signal.aborted ? 'Closed' : (e as Error).message;
    } finally {
      if (term && ctl === mine) term.running = false;
    }
  }
  async function stop() {
    if (!term) return;
    if (term.job) { try { await stopCommand(d.id, term.job); } catch (e) { toast((e as Error).message, { error: true }); } }
    else ctl?.abort();
  }
  function close() { ctl?.abort(); ctl = null; term = null; }
  $effect(() => () => ctl?.abort()); // leaving the device view stops watching
  $effect(() => {
    void segs.length; void term?.text;
    const el = pre;
    if (el && stick) tick().then(() => (el.scrollTop = el.scrollHeight));
  });
  const onScroll = () => { if (pre) stick = pre.scrollHeight - pre.scrollTop - pre.clientHeight < 24; };
</script>

{#if cmds.length}
  <div class="df" aria-labelledby={`df-c-${d.id}`}>
    <h3 class="label" id={`df-c-${d.id}`}>Commands</h3>
    <ul class="group">
      {#each cmds as c (c.id)}
        <li class="row"><Icon name="terminal" /><span class="grow">{c.label || c.id}<small>{c.output ? 'Shows its output here' : `Starts on ${nameOf(d)}`}</small></span>
          <GatedButton gate={actionNeed(d, `custom:${c.id}`)} class="btn sm press" disabled={!d.online || (term?.running && term.name === c.id)} onclick={() => start(c)}
            title={d.online ? '' : `${nameOf(d)} is offline`}><Icon name="play" size={14} />Run</GatedButton></li>
      {/each}
    </ul>
    {#if term}
      <div class="term" role="region" aria-label={`Output of ${term.label}`} transition:slide={{ duration: ms(200) }}>
        <div class="th"><b>{term.label}</b><span class="grow" aria-live="polite">{#if term.running}<span class="spin"></span>Running on {nameOf(d)}{:else}{term.end}{/if}</span>
          {#if term.running && term.job}<button type="button" class="btn sm press" onclick={stop}><Icon name="stop" size={14} />Stop</button>{/if}
          <button type="button" class="ib press" aria-label="Close the output" onclick={close}><Icon name="close" size={16} /></button></div>
        <pre class="mono" bind:this={pre} onscroll={onScroll}>{#each segs as s, i (i)}<span class={s.c ? `c-${s.c}` : undefined} class:b={s.b}>{s.t}</span>{/each}</pre>
      </div>
    {/if}
  </div>
{/if}

<style>
  .df { display: grid; gap: 6px; }
  .df > .label { padding: 4px 4px 0; }
  ul.group { list-style: none; margin: 0; padding: 0; }
  .term { display: grid; border-radius: var(--r-card); background: #0d1117; color: #d6deeb; overflow: hidden; }
  .th { display: flex; align-items: center; gap: 8px; padding: 6px 6px 6px 12px; font-size: 13px; background: #161b22; }
  .th .grow { flex: 1; min-width: 0; display: flex; align-items: center; gap: 6px; color: #9aa4b2; overflow: hidden; white-space: nowrap; text-overflow: ellipsis; }
  .th .ib { color: #9aa4b2; }
  pre { margin: 0; padding: 10px 12px; max-height: 340px; min-height: 120px; overflow: auto; white-space: pre-wrap; overflow-wrap: anywhere; font-size: 12px; line-height: 1.45; }
  .b { font-weight: 700; }
  .c-black { color: #6e7681; } .c-red { color: #ff7b72; } .c-green { color: #7ee787; } .c-yellow { color: #e3b341; }
  .c-blue { color: #79c0ff; } .c-magenta { color: #d2a8ff; } .c-cyan { color: #56d4dd; } .c-white { color: #e6edf3; }
  .c-bright-black { color: #8b949e; } .c-bright-red { color: #ffa198; } .c-bright-green { color: #aff5b4; } .c-bright-yellow { color: #f8e3a1; }
  .c-bright-blue { color: #a5d6ff; } .c-bright-magenta { color: #e2c5ff; } .c-bright-cyan { color: #b3f0ff; } .c-bright-white { color: #ffffff; }
</style>
