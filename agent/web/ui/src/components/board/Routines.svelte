<!-- SPDX-License-Identifier: GPL-3.0-or-later -->
<script lang="ts">
  // What runs next, then what ran in the past day (PROTOCOL 26). A line opens its automation.
  import Card from '../kit/Card.svelte';
  import Empty from '../kit/Empty.svelte';
  import Row from '../kit/Row.svelte';
  import Rows from '../kit/Rows.svelte';
  import { comingUp } from '../../lib/rules';
  import { SOON_MAX, awayLine, recentRuns } from '../../lib/routines';
  import { loadRoutines, routineLog, watchRoutines } from '../../lib/routinelog.svelte';
  import { devices, extra, now, selfId } from '../../lib/store.svelte';
  import { openSheet, ui } from '../../lib/ui.svelte';
  let { active, ph }: { active: boolean; ph: number } = $props();
  $effect(() => { if (active) return watchRoutines(); });
  // Automations was closed: its rules may have changed
  let was = false;
  $effect(() => { const open = ui.sheet === 'rules'; if (was && !open && active) loadRoutines(); was = open; });
  const t = $derived(extra.tick >= 0 ? now() : 0);
  const soon = $derived(comingUp(devices().find(d => d.id === selfId())?.upcoming,t).slice(0,SOON_MAX));
  const ran = $derived(recentRuns(routineLog.runs,routineLog.rules,t));
  const items = $derived([
    ...soon.map(u => ({ id:'s'+u.rule+u.what, rule:u.rule, icon:'timer', title:u.name, value:'in '+u.left, sub:[u.what,u.note].filter(Boolean).join(' · '), bad:false })),
    ...ran.map(r => ({ id:'r'+r.key, rule:r.rule, icon:r.failed ? 'alert' : r.icon, title:r.name, value:r.when, sub:r.failed || r.what, bad:!!r.failed })),
  ]);
</script>
<Card title="Automations" sub={awayLine(routineLog.awaySince,t)} open={() => openSheet('rules')} inset={false}>
  {#if routineLog.error}<Empty icon="list_checks" text="Automations can’t be read right now" action="Try again" onclick={loadRoutines}/>
  {:else if !routineLog.rules}<Empty busy text="Loading…"/>
  {:else if !routineLog.rules.length}<Empty icon="list_checks" text="Lock when you leave, or start a scene at night" action="Make an automation" onclick={() => openSheet('rules')}/>
  {:else if !items.length}<Empty icon="list_checks" text={routineLog.rules.length+(routineLog.rules.length === 1 ? ' automation is' : ' automations are')+' on. None ran today.'}/>
  {:else}<Rows {items} {ph}>{#snippet row(r)}<Row icon={r.icon} title={r.title} value={r.value} sub={r.sub} warn={r.bad} onclick={() => openSheet('rules',r.rule)}/>{/snippet}</Rows>{/if}
</Card>
