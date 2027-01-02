// SPDX-License-Identifier: GPL-3.0-or-later
// Runs a button of The board’s glance (lib/glance.ts names what each does; this does it with the window's own actions).
import { showMsg } from './agentmsg.svelte';
import type { GlanceAct } from './glance';
import { byId, callAct, cancelOn, media, openUrl, run } from './store.svelte';
import { openDevice, openSheet, toast } from './ui.svelte';

export async function runGlanceAct(a: GlanceAct) {
  const d = a.arg ? byId(a.arg) : undefined;
  switch (a.id) {
    case 'answer': case 'decline': case 'hangup': return callAct(a.arg, a.id);
    case 'ask': if (!a.arg || !(await showMsg(a.arg))) openSheet('inbox'); return; // the question itself, else the inbox
    case 'cancel':
      try { toast(await cancelOn(a.arg)); } catch (e) { toast((e as Error).message, { error: true }); }
      return;
    case 'map': return void openUrl(a.arg);
    case 'open': if (d) openDevice(d.id); return;
    case 'rule': return void openSheet('rules', a.arg);
    case 'media': if (d) media(d, 'play_pause'); return;
    case 'player': return void openSheet('player', a.arg);
    case 'pair': return void openSheet('settings', 'pair');
    case 'wake': if (d) run(d, 'wake'); return;
  }
}
