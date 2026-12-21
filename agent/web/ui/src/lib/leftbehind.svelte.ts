// SPDX-License-Identifier: GPL-3.0-or-later
// Left-behind alerts on every device (docs/PROTOCOL.md 32), fed by the event stream (`hello.leftBehind` and the
// `left_behind` event). While one is open the dashboard window goes full screen (LeftBehind.svelte). Must not import
// store.svelte.ts (it imports this).
import { post } from './api';
import { toast } from './ui.svelte';

export type LBAlert = { id: string; item: string; kind?: string; ownerName?: string; place?: string; why?: string; lat?: number; lon?: number; at: string };

export const lb = $state({ alerts: [] as LBAlert[], snoozeUntil: '' as string, busy: false });

const isObj = (v: unknown): v is Record<string, any> => !!v && typeof v === 'object' && !Array.isArray(v);

function apply(v: unknown) {
  if (!isObj(v)) return;
  lb.alerts = Array.isArray(v.alerts) ? v.alerts.filter((a: any) => isObj(a) && typeof a.id === 'string' && typeof a.item === 'string') : [];
  lb.snoozeUntil = typeof v.snoozeUntil === 'string' ? v.snoozeUntil : '';
}

export function onLeftBehindEvent(type: string, data: unknown) {
  if (type === 'hello' && isObj(data) && isObj(data.leftBehind)) apply(data.leftBehind);
  else if (type === 'left_behind') apply(data);
}

// dismiss: "It's with me / I know where" (one alert, or "*") or the global snooze — on every device.
export async function dismissLeftBehind(id: string, snooze = false) {
  if (lb.busy) return;
  lb.busy = true;
  try {
    apply(await post('/api/left-behind', { id, snooze }));
    if (snooze) toast('Left-behind alerts snoozed for 1 hour on every device');
  } catch {
    toast('Couldn’t reach Orbithread', { error: true });
  } finally {
    lb.busy = false;
  }
}
