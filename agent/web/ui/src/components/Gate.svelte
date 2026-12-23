<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // "Reopen Orbit from the tray" (menu bar on a Mac): the session is gone (or the page wasn't opened by the Orbit window).
  import Icon from './Icon.svelte';
  import { dead, host, resume, session } from '../lib/session.svelte';
  let busy = $state(false);
  async function retry() {
    busy = true;
    if (!(await resume())) dead(session.deadMsg);
    busy = false;
  }
</script>

<main class="gate">
  <div class="card">
    <span class="logo"><Icon name="orbit" size={24} /></span>
    <h1>Reopen Orbithread from the {host.tray}</h1>
    <p class="muted">{session.deadMsg}</p>
    <button type="button" class="btn wide press" onclick={retry} disabled={busy}><Icon name="refresh" size={16} />Try again</button>
  </div>
</main>

<style>
  .gate { min-height: 100vh; display: grid; place-items: center; padding: 24px 16px; }
  .card { width: min(340px, 100%); display: grid; justify-items: center; gap: 12px; text-align: center; }
  .logo { display: grid; place-items: center; width: 56px; height: 56px; border-radius: 18px; background: var(--surface); color: var(--text); }
  .logo :global(.pill) { fill: var(--live); } /* Orbit's logo in its colours: the ring in text colour, the pill green */
  h1 { font-size: 20px; font-weight: 600; }
  .muted { font-size: 13px; }
</style>
