<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // "Change its picture" on a device's page (PROTOCOL 69.1): a drawing (accessories) or a picture file, for this and
  // every other device of the user. PUT /api/look/device/{id}, PUT|DELETE …/picture. A computer's own is PcLook.svelte.
  import { api } from '../lib/api';
  import { ACC_FORMS, drawing, lookPath, mobileLook, shownForm, type AccForm } from '../lib/devicelook';
  import { isAcc, nameOf } from '../lib/devices';
  import { pictureError } from '../lib/pclook';
  import { toast } from '../lib/ui.svelte';
  import type { Device, Look } from '../lib/types';

  let { d, onclose }: { d: Device; onclose: () => void } = $props();

  let busy = $state(false), picker = $state<HTMLInputElement>(), choose = $state<HTMLElement>();
  let last = $state<{ id: string; look: Look } | null>(null); // as just answered, until the device list has it too
  const look = $derived(last?.id === d.id && (last.look.at || '') > (d.look?.at || '') ? last.look : d.look);
  const acc = $derived(isAcc(d));
  const shown = $derived(look?.picture ? '' : shownForm({ ...d, look }));

  async function change(msg: string, ...calls: [method: string, path: string, body?: unknown][]) {
    if (busy) return; // the buttons aren't disabled meanwhile: that would take the keyboard's focus away
    const id = d.id, base = lookPath(d);
    busy = true;
    try {
      for (const [method, path, body] of calls) last = { id, look: await api<Look>(base + path, { method, body, timeout: 60000 }) };
      toast(msg);
    } catch (e) { toast((e as Error).message, { error: true }); }
    finally { busy = false; }
  }
  let image: 'picture' | 'wallpaper' = 'picture';
  function select(which: typeof image) {
    image = which;
    picker?.click();
  }
  function pick() {
    const f = picker?.files?.[0];
    if (picker) picker.value = '';
    if (!f) return;
    const no = pictureError(f);
    if (no) toast(no, { error: true });
    else change(image === 'picture' ? 'Picture saved' : 'Wallpaper saved', ['PUT', '/' + image, f]);
  }
  // the picture goes last: until then it hides the drawing
  const noPicture = (): [string, string][] => (look?.picture ? [['DELETE', '/picture']] : []);
  const draw = (f: AccForm) => change('Drawing saved', ['PUT', '', { form: f }], ...noPicture());
  function reset() {
    choose?.focus(); // its own button goes away
    change('Default restored', ...(look?.form ? [['PUT', '', { form: '' }] as [string, string, unknown]] : []), ...noPicture());
  }
</script>

<div class="look" role="group" aria-label={`Picture of ${nameOf(d)}`} aria-busy={busy}>
  {#if acc}
    <div class="forms">
      {#each Object.entries(ACC_FORMS) as [f, label] (f)}
        <button type="button" class="f press" aria-pressed={shown === f} onclick={() => draw(f as AccForm)}>
          <img src={drawing(f as AccForm)} alt="" width="56" height="56" draggable="false" /><span>{label}</span>
        </button>
      {/each}
    </div>
  {/if}
  {#if mobileLook(d)}
    <p class="hint">A picture replaces the drawing. A wallpaper fills its screen.</p>
  {:else}
    <p class="hint">A picture from the front or the top on a transparent background fits best.</p>
  {/if}
  <div class="do">
    <button type="button" class="btn sm press" bind:this={choose} onclick={() => select('picture')}>Choose picture</button>
    {#if mobileLook(d)}
      <button type="button" class="btn sm press" onclick={() => select('wallpaper')}>Choose wallpaper</button>
      {#if look?.wallpaper}<button type="button" class="btn sm ghost press" onclick={() => change('Wallpaper removed', ['DELETE','/wallpaper'])}>Remove wallpaper</button>{/if}
    {/if}
    {#if look?.picture || look?.form}<button type="button" class="btn sm ghost press" onclick={reset}>{acc ? 'Use the default' : 'Remove picture'}</button>{/if}
    <button type="button" class="btn sm ghost press done" onclick={onclose}>Done</button>
  </div>
  <input type="file" accept="image/png,image/jpeg" hidden bind:this={picker} onchange={pick} />
</div>

<style>
  .look { display: grid; gap: 12px; }
  .forms { display: grid; grid-template-columns: repeat(auto-fill, minmax(92px, 1fr)); gap: 8px; }
  .f {
    display: grid; justify-items: center; align-content: start; gap: 4px; padding: 8px 4px; border-radius: 12px; border: 1px solid var(--line);
    background: var(--bg); font-size: var(--fs-meta); line-height: 1.25; text-align: center;
  }
  .f:hover { background: var(--raised); }
  .f[aria-pressed='true'] { border-color: var(--live); background: color-mix(in srgb, var(--live) 10%, var(--bg)); }
  .f img { object-fit: contain; }
  .do { display: flex; flex-wrap: wrap; gap: 8px; }
  .done { margin-left: auto; }
</style>
