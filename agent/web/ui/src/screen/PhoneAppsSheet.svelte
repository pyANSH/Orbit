<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // A phone's apps from its device page (sheet "phoneapps", arg = device id): the Apps grid without the phone's screen
  // open (GET …/mirror/apps answers while the phone is connected over adb); a tile opens that app in a window of its
  // own (phoneapps.svelte.ts openPhoneAppWin). Not set up for Phone screen yet: the agent's answer says so, and the
  // whole-phone viewer's setup is a click away.
  import Sheet from '../components/Sheet.svelte';
  import { nameOf } from '../lib/devices';
  import { byId } from '../lib/store.svelte';
  import { backPage, openSheet } from '../lib/ui.svelte';
  import { openPhoneAppWin } from './phoneapps.svelte';
  import PhoneAppsGrid from './PhoneAppsGrid.svelte';
  import type { PhoneApp } from './mirror';

  let { id }: { id: string } = $props();
  const name = $derived(nameOf(byId(id)) || 'the phone');
  async function open(a: PhoneApp) {
    await backPage();
    openPhoneAppWin(id, a, 'window');
  }
</script>

<Sheet title={`${name}’s apps`}>
  <div class="pa">
    <p class="muted small">Each app opens in a window of its own on this PC. It runs on {name}, which stays free for other things.</p>
    <PhoneAppsGrid {id} {name} {open} />
    <button type="button" class="link" onclick={() => openSheet('mirror', id)}>Not loading? Set up Phone screen</button>
  </div>
</Sheet>

<style>
  .pa { display: flex; flex-direction: column; gap: 10px; }
  .small { font-size: 12.5px; }
  .link { align-self: flex-start; padding: 0; font-size: 12px; color: var(--muted); text-decoration: underline; background: none; }
</style>
