<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Settings → Screen sharing → Phone screen: where a phone app opens from a Home shortcut or Quick search (PROTOCOL
  // 24, screen/appwin.ts): in a PC window of its own (the default), or on the phone's screen in the phone's viewer.
  // Kept on this PC (storage the Orbit window, the quick launcher and app windows share).
  import Icon from './Icon.svelte';
  import { phoneAppsOpen, setPhoneAppsOpen } from '../screen/phoneapps.svelte';
  import { toast } from '../lib/ui.svelte';
  import type { OpenWhere } from '../screen/appwin';

  let where = $state<OpenWhere>(phoneAppsOpen());
  function set(v: OpenWhere) {
    where = v; setPhoneAppsOpen(v);
    toast(v === 'window' ? 'Phone apps open in their own window' : 'Phone apps open on the phone’s screen');
  }
</script>

<h3 class="label">Phone screen</h3>
<div class="group">
  <div class="row" id="s-phone-apps"><Icon name="app_window" /><span class="grow">Phone apps open
    <small>{where === 'window' ? 'A phone app you open from the board or Quick search gets a window of its own. It runs on the phone, which stays free.' : 'A phone app you open from the board or Quick search shows on the phone’s screen, in Phone screen.'}</small>
    <small>The phone’s Apps list can do either, whatever this says.</small></span>
    <div class="seg" role="radiogroup" aria-label="Phone apps open">
      {#each [['window', 'In their own window'], ['screen', 'On the phone’s screen']] as const as [k, l] (k)}
        <button type="button" role="radio" aria-checked={where === k} onclick={() => set(k)}>{l}</button>
      {/each}
    </div>
  </div>
</div>

<style>
  .label { padding: 14px 4px 2px; scroll-margin-top: 8px; }
  .row :global(.icon) { color: var(--muted); }
  .row { flex-wrap: wrap; }
</style>
