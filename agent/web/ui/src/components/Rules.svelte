<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // Smart triggers (PROTOCOL 26) as a sheet of their own (Home's Routines, the palette): the same list as on
  // Automations' page in Settings (Triggers.svelte).
  import Sheet from './Sheet.svelte';
  import Triggers from './Triggers.svelte';
</script>

<Sheet title="Smart triggers">
  <div class="ru"><Triggers /></div>
</Sheet>

<style>
  .ru { display: grid; gap: 12px; padding-top: 4px !important; }
</style>
