<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script module lang="ts">
  // A trackpad gesture may keep sending momentum events to the next page.
  let lastStep = 0;
</script>

<script lang="ts">
  import { onMount } from 'svelte';
  import { nameOf } from '../lib/devices';
  import { stepDevice } from '../lib/ui.svelte';
  import type { Device } from '../lib/types';
  import BoardRing from './BoardRing.svelte';

  let { list, id }: { list: Device[]; id: string } = $props();
  let strip: HTMLElement;

  function step(n: number) {
    const at = list.findIndex(x => x.id === id);
    if (list.length > 1 && at >= 0) stepDevice(list[(at+n+list.length) % list.length].id);
  }

  onMount(() => {
    strip.querySelector('[aria-current]')?.scrollIntoView({ inline: 'nearest', block: 'nearest' });
    const page = strip.closest<HTMLElement>('.board-page')!;
    const local = (e: Event) => e.defaultPrevented || (e.target as Element).closest('input,textarea,select,[contenteditable],[role=slider],[role=menu],[role=radiogroup],pre');
    const key = (e: KeyboardEvent) => {
      if (local(e) || e.ctrlKey || e.altKey || e.metaKey || e.shiftKey || !['ArrowLeft','ArrowRight'].includes(e.key)) return;
      e.preventDefault();
      step(e.key === 'ArrowRight' ? 1 : -1);
    };
    let start: Touch | undefined, total = 0, lastWheel = 0;
    const down = (e: TouchEvent) => {
      start = !local(e) && !strip.contains(e.target as Node) && e.touches.length === 1 ? e.touches[0] : undefined;
    };
    const up = (e: TouchEvent) => {
      if (!start) return;
      const dx = start.clientX-e.changedTouches[0].clientX, dy = start.clientY-e.changedTouches[0].clientY;
      start = undefined;
      if (Math.abs(dx) > Math.max(70, 2*Math.abs(dy))) step(Math.sign(dx));
    };
    const wheel = (e: WheelEvent) => {
      if (local(e) || strip.contains(e.target as Node) || e.ctrlKey || Math.abs(e.deltaX) < 2*Math.abs(e.deltaY)) return;
      if (e.timeStamp - lastWheel > 140) total = 0;
      lastWheel = e.timeStamp;
      if (lastStep && lastWheel - lastStep < 500) return;
      total += e.deltaX;
      if (Math.abs(total) > 90) { lastStep = lastWheel; step(Math.sign(total)); }
    };
    const ctl = new AbortController(), options = { signal: ctl.signal, passive: true };
    page.addEventListener('keydown', key, { signal: ctl.signal });
    page.addEventListener('touchstart', down, options);
    page.addEventListener('touchend', up, options);
    page.addEventListener('wheel', wheel, options);
    return () => ctl.abort();
  });
</script>

<footer>
  <nav class="strip" aria-label="Devices" bind:this={strip}>
    {#each list as x (x.id)}
      <button type="button" title={nameOf(x)} aria-current={x.id === id ? 'page' : undefined} onclick={() => stepDevice(x.id)}>
        <BoardRing d={x} size={28}/><span dir="auto">{nameOf(x)}</span>
      </button>
    {/each}
  </nav>
</footer>

<style>
  footer { display:flex; align-items:center; gap:8px; padding:7px var(--gutter); border-top:1px solid var(--line); }
  .strip { flex:1; display:flex; gap:4px; overflow:auto; scrollbar-width:thin; padding:3px; }
  .strip button { display:flex; min-width:min-content; align-items:center; gap:8px; padding:8px 11px; color:var(--muted); font-size:13px; font-weight:500; border-radius:14px; }
  .strip button :global([data-ring]) { flex:none; }
  .strip span { white-space:nowrap; max-width:16em; overflow:hidden; text-overflow:ellipsis; }
  .strip button:hover, .strip [aria-current] { background:var(--raised); color:var(--text); }
  @media (width < 1040px) {
    footer { padding:3px 10px; }
    .strip { gap:2px; }
    .strip button { padding:7px 5px; min-width:38px; }
    .strip button:not([aria-current]) span { position:absolute; clip-path:inset(50%); }
  }
  @media (width < 500px) {
    .strip button { padding:7px 3px; gap:4px; min-width:34px; }
    .strip span { max-width:6em; }
  }
</style>
