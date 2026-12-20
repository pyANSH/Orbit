<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Sync codes (Settings → Notifications, docs/PROTOCOL.md 27): one-time codes your phones forward show on the island,
  // ready to copy (GET|PUT /api/clipboard/settings).
  import { onMount } from 'svelte';
  import Icon from './Icon.svelte';
  import { fetchClips, setClipSettings } from '../lib/clips';
  import { toast } from '../lib/ui.svelte';

  let on = $state<boolean | null>(null); // null until it is read
  onMount(() => { fetchClips('').then((r) => (on = r.otpIsland)).catch(() => {}); });

  async function flip() {
    const before = on;
    on = !on;
    try { await setClipSettings({ otpIsland: on }); toast(on ? 'Codes show here' : 'Codes don’t show here'); }
    catch (e) { on = before; toast((e as Error).message, { error: true }); }
  }
</script>

<div class="row" id="s-clip-codes"><Icon name="key" /><span class="grow">Sync codes<small>One-time codes from your phone show here, ready to copy. The clipboard clears 60 seconds later.</small><small>On the phone, turn on “Forward one-time codes” first.</small></span>
  <button type="button" class="switch" role="switch" aria-checked={!!on} aria-label="Sync codes" disabled={on === null} onclick={flip}></button></div>
