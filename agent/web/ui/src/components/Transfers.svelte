<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // The board’s transfers card (PROTOCOL 43): files on their way — the dashboard's own uploads, files this PC is
  // receiving (paused ones go on by themselves), sends waiting for an offline device and files another device is
  // fetching from here. Each row has Cancel. Nothing moving and nothing waiting: no card.
  import { priv } from '../lib/privacy.svelte';
  const hide = $derived(priv.v?.on !== false);
  let { active = true }: { active?: boolean } = $props();
  import { slide } from 'svelte/transition';
  import Icon from './Icon.svelte';
  import { fmtSize } from '../lib/notes.svelte';
  import { cancelTransfer, cancelUpload, pct, refreshTransfers, watchTransfers, xfer } from '../lib/transfers.svelte';
  import { reduced } from '../lib/ui.svelte';

  $effect(() => { if (active) return watchTransfers(); });
  const outs = $derived(xfer.outgoing.filter((o) => o.active));
  const any = $derived(xfer.uploads.length + xfer.incoming.length + xfer.queue.length + outs.length > 0);
  const size = (done: number, total: number) => (total > 0 ? `${fmtSize(done)} of ${fmtSize(total)}` : fmtSize(done));
</script>

{#if any || xfer.error}
  <section class="tr" transition:slide={{ duration: reduced() ? 0 : 180 }} aria-labelledby="tr-h">
    <h2 id="tr-h" class="label">Transfers</h2>
    {#if xfer.error}
      <p class="hint" role="alert">Couldn’t refresh transfers. {xfer.error} <button type="button" class="btn sm press" onclick={refreshTransfers}>Try again</button></p>
    {/if}
    <ul>
      {#each xfer.uploads as u (u.key)}
        <li>
          <Icon name="upload" size={15} />
          <div class="tx">
            <span class="t">Sending {hide ? 'files' : u.label} to {u.toName}</span>
            <span class="m">{u.files > 1 ? `${u.cur} of ${u.files} files · ` : ''}{size(u.done, u.total)}</span>
            <progress max="100" value={pct(u.done, u.total)} aria-label={`Sending ${hide ? 'files' : u.label}`}></progress>
          </div>
          <button type="button" class="btn sm press" onclick={() => cancelUpload(u.key)}>Cancel</button>
        </li>
      {/each}
      {#each xfer.incoming as t (t.id)}
        <li>
          <Icon name="download" size={15} />
          <div class="tx">
            <span class="t">{hide ? 'File' : (t.folder ? t.folder+' / ' : '')+t.name} from {t.from}</span>
            <span class="m" class:warn={t.state === 'paused'}>{t.state === 'paused' ? `Paused · goes on when ${t.from} is reachable` : 'Receiving'} · {size(t.done, t.size)}</span>
            <progress max="100" value={pct(t.done, t.size)} aria-label={`Receiving ${hide ? 'file' : t.name}`}></progress>
          </div>
          <button type="button" class="btn sm press" onclick={() => cancelTransfer(t.id)}>Cancel</button>
        </li>
      {/each}
      {#each xfer.queue as q (q.id)}
        <li>
          <Icon name="clock" size={15} />
          <div class="tx">
            <span class="t">Waiting for {q.toName}</span>
            <span class="m">{hide ? 'Files' : q.name}{q.count > 1 ? ` · ${q.count} items` : ''}{q.size ? ` · ${fmtSize(q.size)}` : ''}{q.sending ? ' · sending…' : ''}</span>
          </div>
          <button type="button" class="btn sm press" onclick={() => cancelTransfer(q.id)}>Cancel</button>
        </li>
      {/each}
      {#each outs as o (o.id + o.to)}
        <li>
          <Icon name="send" size={15} />
          <div class="tx">
            <span class="t">{o.to} is fetching {hide ? 'files' : o.name}</span>
            <span class="m">{size(o.done, o.size)}</span>
            <progress max="100" value={pct(o.done, o.size)} aria-label={`${o.to} fetching ${hide ? 'files' : o.name}`}></progress>
          </div>
          <button type="button" class="btn sm press" onclick={() => cancelTransfer(o.id)} title="Stop sharing this file">Cancel</button>
        </li>
      {/each}
    </ul>
  </section>
{/if}

<style>
  .tr { margin-bottom: 12px; padding: 12px 14px; border-radius: 14px; background: var(--surface); border: 1px solid var(--line); }
  h2 { margin: 0 0 6px; }
  ul { list-style: none; margin: 0; padding: 0; display: grid; gap: 8px; }
  li { display: flex; align-items: center; gap: 10px; color: var(--muted); min-width: 0; }
  .tx { display: grid; gap: 3px; flex: 1; min-width: 0; }
  .t { font-size: 13px; color: var(--text); overflow: hidden; white-space: nowrap; text-overflow: ellipsis; }
  .m { font-size: var(--fs-meta); color: var(--muted); overflow: hidden; white-space: nowrap; text-overflow: ellipsis; }
  .m.warn { color: var(--warn, var(--muted)); }
  progress { width: 100%; height: 4px; appearance: none; border: 0; border-radius: 2px; background: var(--raised); overflow: hidden; accent-color: var(--live); }
  progress::-webkit-progress-bar { background: var(--raised); }
  progress::-webkit-progress-value { background: var(--live); }
  progress::-moz-progress-bar { background: var(--live); }
  .btn { flex: none; }
</style>
