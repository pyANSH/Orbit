// SPDX-License-Identifier: GPL-3.0-or-later
// Advanced settings' live switch (lib/advanced.ts): read from the config event ("advancedSettings", live.config), so
// every window on this PC follows a change; set with PUT /api/config. Components read adv.on to hide the parts of a
// row that only Advanced shows (a row with an anchor hides by lib/advanced.ts ADVANCED).
import { api } from './api';
import { advancedOf } from './advanced';
import { applyConfig, live } from './store.svelte';
import { toast } from './ui.svelte';

export const adv = {
  get on() { return advancedOf(live.config); },
};

// setAdvanced turns Advanced settings on or off; the switch shows it at once and goes back on an error.
export async function setAdvanced(on: boolean) {
  const before = advancedOf(live.config);
  applyConfig({ advancedSettings: on });
  try {
    await api('/api/config', { method: 'PUT', body: { advancedSettings: on } });
    toast(on ? 'Advanced settings shown' : 'Advanced settings hidden');
  } catch (e) {
    applyConfig({ advancedSettings: before });
    toast((e as Error).message, { error: true });
  }
}
