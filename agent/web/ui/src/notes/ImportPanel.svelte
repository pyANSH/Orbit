<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // The one progress panel for bulk imports (docs/NOTES.md 3): files and folders going up one by one, or a .zip
  // being sent and unpacked. Count, bytes, the file on its way, Cancel; at the end where it landed and what was
  // left out, with the reasons.
  import { fly } from 'svelte/transition';
  import Icon from '../components/Icon.svelte';
  import { fmtSize } from '../lib/notes.svelte';
  import { cancelImport, dismissImport, fraction, importer, sentBytes, summary } from '../lib/vaultImport.svelte';
  import { reduced } from '../lib/ui.svelte';

  let { onopen }: { onopen: (folder: string) => void } = $props();
  const job = $derived(importer.job);
  const busy = $derived(job?.phase === 'running' || job?.phase === 'unpacking');
  const pct = $derived(job ? Math.round(fraction(job) * 100) : 0);
  const issues = $derived(job ? [...job.failed.map((f) => ({ ...f, failed: true })), ...job.skipped.map((s) => ({ ...s, failed: false }))] : []);
  const title = $derived(!job ? '' : job.phase === 'unpacking' ? `Unpacking ${job.label}` : job.phase === 'running' ? `Importing ${job.label}`
    : job.phase === 'cancelled' ? 'Import cancelled' : job.phase === 'failed' ? `Couldn’t import ${job.label}` : job.failed.length ? `Imported ${job.label}, with errors` : `Imported ${job.label}`);
</script>

{#if job}
  <section class="ip" aria-label="Import" transition:fly={{ y: 16, duration: reduced() ? 0 : 220, opacity: 0 }}>
    <div class="hd">
      {#if busy}<span class="spin"></span>
      {:else if job.phase === 'failed' || job.failed.length}<span class="ic bad"><Icon name="alert" size={17} /></span>
      {:else if job.phase === 'cancelled'}<span class="ic"><Icon name="close" size={17} /></span>
      {:else}<span class="ic ok"><Icon name="check_circle" size={17} /></span>{/if}
      <strong class="grow" title={job.label}>{title}</strong>
      {#if busy}<button type="button" class="btn sm ghost press" onclick={cancelImport}>Cancel</button>
      {:else}<button type="button" class="ib sm press" onclick={dismissImport} aria-label="Close"><Icon name="close" size={15} /></button>{/if}
    </div>

    {#if busy}
      <div class="bar" class:ind={job.phase === 'unpacking'} role="progressbar" aria-label="Import progress" aria-valuemin={0} aria-valuemax={100} aria-valuenow={job.phase === 'unpacking' ? undefined : pct}><i style:--p={`${pct}%`}></i></div>
      <p class="ln" aria-live="polite">
        {#if job.phase === 'unpacking'}Orbithread is unpacking it into the vault…
        {:else if job.kind === 'zip'}{fmtSize(sentBytes(job))} of {fmtSize(job.totalBytes)} · {pct}%
        {:else}{job.done} of {job.total} file{job.total === 1 ? '' : 's'} · {fmtSize(sentBytes(job))} of {fmtSize(job.totalBytes)}{job.failed.length ? ` · ${job.failed.length} failed` : ''}{/if}
      </p>
      {#if job.current && job.kind === 'files'}<p class="cur" title={job.current}><bdi>{job.current}</bdi></p>{/if}
    {:else}
      <p class="ln" class:bad={job.phase === 'failed'} role="status">{summary(job)}</p>
      {#if job.imported > 0}
        <div class="where">
          <Icon name="folder" size={14} /><span class="grow" title={job.folder || 'Vault'}>{job.folder || 'Vault'}</span>
          <button type="button" class="btn sm press" onclick={() => { const f = job.folder; dismissImport(); onopen(f); }}>Open</button>
        </div>
      {/if}
      {#if issues.length}
        <details class="iss" open={issues.length <= 4}>
          <summary>{job.failed.length ? `${job.failed.length} failed` : ''}{job.failed.length && job.skipped.length ? ' · ' : ''}{job.skipped.length ? `${job.skipped.length} skipped` : ''}</summary>
          <ul>
            {#each issues.slice(0, 200) as s, i (i)}<li class:failed={s.failed}><span class="p" title={s.path}><bdi>{s.path}</bdi></span><span class="r" title={s.reason}>{s.reason}</span></li>{/each}
            {#if issues.length > 200}<li><span class="r">…and {issues.length - 200} more</span></li>{/if}
          </ul>
        </details>
      {/if}
    {/if}
  </section>
{/if}

<style>
  .ip { position: fixed; z-index: 60; right: 16px; bottom: 16px; width: min(380px, calc(100vw - 24px)); display: grid; gap: 8px; padding: 12px 14px 14px; border-radius: 16px; background: var(--surface); border: 1px solid var(--line); box-shadow: 0 24px 60px -20px #000c, 0 2px 10px -4px #0007; }
  @media (max-width: 480px) { .ip { right: 12px; left: 12px; bottom: 12px; width: auto; } }
  .hd { display: flex; align-items: center; gap: 10px; min-height: 32px; }
  .hd strong { font-weight: 600; font-size: 13.5px; min-width: 0; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .grow { flex: 1; min-width: 0; }
  .ic { color: var(--muted); } .ic.ok { color: var(--live); } .ic.bad { color: var(--bad); }
  .hd .spin { color: var(--live); margin: 0 1px; }
  .bar { height: 6px; border-radius: 999px; background: var(--raised-hover); overflow: hidden; }
  .bar i { display: block; height: 100%; width: var(--p); border-radius: inherit; background: var(--live); transition: width 160ms linear; }
  .bar.ind i { width: 40%; animation: ind 1.2s ease-in-out infinite; }
  @keyframes ind { from { transform: translateX(-100%); } to { transform: translateX(250%); } }
  .ln { font-size: 12.5px; color: var(--muted); }
  .ln.bad { color: var(--bad); }
  .cur { font-size: 12px; color: var(--faint); white-space: nowrap; overflow: hidden; text-overflow: ellipsis; direction: rtl; text-align: left; }
  .where { display: flex; align-items: center; gap: 8px; padding: 6px 6px 6px 10px; border-radius: 10px; background: var(--raised); font-size: 13px; }
  .where :global(svg) { color: var(--muted); }
  .where .grow { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .iss summary { cursor: pointer; font-size: 12.5px; color: var(--muted); padding: 2px 0; border-radius: 6px; }
  .iss ul { list-style: none; padding: 0; margin-top: 6px; max-height: 168px; overflow-y: auto; display: grid; gap: 1px; scrollbar-width: thin; }
  .iss li { display: flex; gap: 10px; align-items: baseline; padding: 4px 0; font-size: 12px; border-top: 1px solid var(--line); }
  .iss .p { flex: 1; min-width: 0; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; direction: rtl; text-align: left; }
  .iss .r { color: var(--faint); white-space: nowrap; max-width: 58%; overflow: hidden; text-overflow: ellipsis; }
  .iss li.failed .r { color: var(--bad); }
</style>
