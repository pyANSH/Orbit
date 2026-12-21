<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Settings → Miscellaneous: Do Not Disturb, the one place for it. One switch keeps it the same on every device (the
  // "dnd" half of the agent's sync, lib/features.svelte.ts setDndSync) and wins over a device's own setting. Quiet
  // hours and the pause cover phone notifications and AI agents together: both agent values (popups.quiet, the agents'
  // quiet) are saved as one.
  import { onMount } from 'svelte';
  import Icon from './Icon.svelte';
  import QuietRows from './QuietRows.svelte';
  import { agentSettings, putAgentSettings } from '../lib/agentmsg.svelte';
  import { api } from '../lib/api';
  import { dndSync, setDndSync } from '../lib/features.svelte';
  import { popupsOf } from '../lib/popups';
  import { normQuiet } from '../lib/quiet';
  import { applyConfig, live } from '../lib/store.svelte';
  import { toast } from '../lib/ui.svelte';
  import type { Quiet } from '../lib/types';

  const pop = $derived(popupsOf(live.config?.popups));
  let agents = $state<Quiet | null>(null), busy = $state(false); // null: an older Orbit, no quiet for agents
  onMount(() => { agentSettings().then((a) => (agents = a.quiet)).catch(() => {}); });
  // set apart by an older Orbit: shown until the next change here makes them one
  const apart = $derived.by(() => {
    if (!agents) return false;
    const k = (q?: Quiet) => { const n = normQuiet(q); return JSON.stringify([n.hours, n.hours && n.from, n.hours && n.to]); };
    return k(agents) !== k(pop.quiet);
  });

  async function save(quiet: Quiet, msg: string) {
    busy = true;
    try {
      await api('/api/config', { method: 'PUT', body: { popups: { ...pop, quiet } } });
      applyConfig({ popups: { ...pop, quiet } });
      if (agents) agents = (await putAgentSettings({ quiet })).quiet;
      toast(msg);
    } catch (e) { toast((e as Error).message, { error: true }); } finally { busy = false; }
  }
  async function flip() {
    busy = true;
    await setDndSync(!dndSync());
    busy = false;
  }
</script>

<h3 class="label first" id="s-dnd">Do Not Disturb</h3>
<div class="group">
  <div class="row"><Icon name="moon" /><span class="grow">Same on every device<small>Turn Do Not Disturb on or off anywhere, by hand or by an automation, and all your devices follow, whatever each is set to.</small><small>It quiets phone notifications and AI agents.</small></span>
    <button type="button" class="switch" role="switch" aria-checked={dndSync()} aria-label="Do Not Disturb on every device" disabled={busy} onclick={flip}></button></div>
  <QuietRows quiet={pop.quiet} {save} what="Orbithread" hoursId="s-popups-quiet" pauseId="s-popups-pause" disabled={busy}
    hoursText="Every day in these hours, phone notifications and AI agents stay quiet."
    pauseText="The same, once: for an hour or until morning." />
  {#if apart}<div class="row"><small class="grow">AI agents have other quiet hours now, set in an older Orbithread. Change these hours and both use them.</small></div>{/if}
</div>
