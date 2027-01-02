// SPDX-License-Identifier: GPL-3.0-or-later
// Do Not Disturb from a shortcut or the palette (the `focus` shortcut id, kept from Focus): turns it on for an hour,
// or ends that pause. Quiet hours and a phone's own Do Not Disturb keep it on regardless (the agent's dnd.go).
import { api } from './api';
import { dndToggled } from './dnd';
import { popupsOf } from './popups';
import { paused, normQuiet } from './quiet';
import { applyConfig, live } from './store.svelte';
import { toast } from './ui.svelte';

let busy = false;

// dndPaused: Do Not Disturb was turned on for a while from here, a shortcut or a phone.
export const dndPaused = () => paused(normQuiet(popupsOf(live.config?.popups).quiet), Date.now());

export async function toggleDND() {
  if (busy) return false;
  busy = true;
  try {
    const p = popupsOf(live.config?.popups), t = dndToggled(p.quiet, Date.now());
    const popups = { ...p, quiet: t.quiet };
    await api('/api/config', { method: 'PUT', body: { popups: { quiet: t.quiet } } });
    applyConfig({ popups });
    toast(t.on ? 'Alerts paused for an hour' : 'Manual pause ended');
    return true;
  } catch (e) { toast((e as Error).message, { error: true }); return false; }
  finally { busy = false; }
}
