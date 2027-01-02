// SPDX-License-Identifier: GPL-3.0-or-later
import type { Sheet } from './ui.svelte';
import type { AgentFilter } from './agentmsg.svelte';

export const fullWindow = (s: Sheet) => ['onboarding', 'screen', 'mirror', 'appwin', 'camera'].includes(s);

// Switching from a phone app to the whole screen replaces the viewer. Keep its existing parent.
export const replacesViewer = (current: Sheet, next: Sheet) =>
  current !== 'onboarding' && next !== 'onboarding' && fullWindow(current) && fullWindow(next);

// A viewer opened from a page owns the same return path as an inset page.
// Setup and independent windows have no parent in the dashboard.
export function keepParent(current: Sheet, next: Sheet, device: string, fromPage: boolean) {
  if (fullWindow(current) || next === 'onboarding') return false;
  if (fullWindow(next)) return fromPage || !!device || current === 'phoneapps';
  return fromPage || (!!device && next === 'phoneapps');
}

// A nested page keeps its area's button. The argument of a settings link may contain more colons.
export function barKey(sheet: Sheet, arg = '', device = ''): string {
  if (!sheet) return device ? 'device:' + device : '';
  if (sheet === 'settings' && arg === 'look') return 'customise';
  if (['settings', 'inbox', 'notes', 'meetings', 'home', 'rules'].includes(sheet)) return sheet;
  return 'tools';
}

export const toggleTarget = (current: string, pressed: string) => current === pressed ? '' : pressed;

// Try progressively smaller layouts. Only measure on a resize or when the contents change.
const steps = ['icons', 'areas', 'compact', 'search', 'online', 'none'] as const;
export function fitBar(fits: (hidden: readonly string[]) => boolean) {
  const hidden: string[] = [];
  for (const step of steps) {
    if (fits(hidden)) break;
    hidden.push(step);
  }
  return hidden;
}

export type InboxTab = AgentFilter | 'phone';
export function inboxContents(tab: InboxTab, agents: boolean, phone: boolean) {
  const selected = tab === 'phone' && !phone || tab !== 'phone' && !agents ? 'all' : tab;
  return {
    selected,
    sessions: agents && selected === 'all',
    messages: agents && selected !== 'phone',
    notifications: phone && (selected === 'phone' || selected === 'all'),
  };
}
