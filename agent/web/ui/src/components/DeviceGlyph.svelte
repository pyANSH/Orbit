<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // What stands for a device, in its ring (OrbitRing.svelte) or a table line: its picture or drawing (`pic`, on a disc
  // `px` wide; lib/devicelook.ts), else, or when that doesn't load, the icon of its kind. Its name is always beside it.
  import type { Device } from '../lib/types';
  import Picture from './board/Picture.svelte';
  import Icon from './Icon.svelte';

  let { d, pic, px, icon, size, stroke }: { d?: Device; pic: string; px: number; icon: string; size: number; stroke?: number } = $props();
  let broken = $state('');
</script>

{#if pic && pic !== broken}<span class="pic" style:width={`${px}px`} style:height={`${px}px`}><img src={pic} alt="" draggable="false" onerror={() => (broken = pic)} /></span>
{:else if d?.look?.form || d?.look?.wallpaper}
  <span style:width={px+'px'} style:height={px+'px'}><Picture {d} /></span>
{:else}<Icon name={icon} {size} {stroke} />{/if}

<style>
  /* a light disc in both themes: most of these things are black or white */
  .pic { flex: none; display: grid; place-items: center; border-radius: 50%; overflow: hidden; background: #dcdfe4; }
  img { width: 80%; height: 80%; object-fit: contain; }
  @media (prefers-color-scheme: dark) { .pic { background: #a9adb6; } }
</style>
