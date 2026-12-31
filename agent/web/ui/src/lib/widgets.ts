// SPDX-License-Identifier: GPL-3.0-or-later
// Definitions contain no live state. The gallery can inspect them without starting the widgets.
import type { Component } from 'svelte';
import type { BoardItem } from './board';

export type Size = [number, number];
export interface WidgetProps { item: BoardItem; active: boolean; w: number; h: number; pw:number; ph:number; mask?:boolean }
export interface Widget {
  id: string; name: string; group: string; icon: string; words: string;
  // [cells across, rows]: a column is four cells (lib/board.ts), a row holds a heading and two lines.
  sizes: { normal: Size; min: Size; max: Size; tray?: Size };
  // Hide content-only widgets, or mask personal fields while retaining controls.
  privacy: 'public' | 'mask' | 'hide'; pause?: boolean;
  opens?: 'device' | 'inbox' | 'player' | 'rules';
  styles: string[]; feature?: string; os?: string[];
  component: () => Promise<{ default: Component<WidgetProps> }>;
}
const devices = () => import('../components/board/Devices.svelte');
const status = () => import('../components/board/Status.svelte');
const actions = () => import('../components/board/Actions.svelte');
const gear = () => import('../components/board/Gear.svelte');
const smart = () => import('../components/board/Smart.svelte');
const everyday = () => import('../components/board/Everyday.svelte');
const work = () => import('../components/board/Work.svelte');
const power = () => import('../components/board/Power.svelte');
export const widgets: Widget[] = [
  { id: 'device', privacy: 'mask', opens: 'device', name: 'Device', group: 'Devices', icon: 'pc', words: 'computer phone tablet',
    sizes: { normal: [4,2], min: [2,1], max: [8,4] }, styles: ['cards','rings','line'], component: devices },
  { id: 'devices', privacy: 'mask', name: 'All devices', group: 'Devices', icon: 'dashboard', words: 'groups table list',
    sizes: { normal: [8,2], min: [4,1], max: [20,4], tray: [4,3] }, styles: ['groups','cards','rings'], component: devices },
  { id: 'battery', privacy: 'public', name: 'Batteries', group: 'Devices', icon: 'battery_medium', words: 'charge level percent',
    sizes: { normal: [4,1], min: [2,1], max: [8,3] }, styles: ['rings','bars'], component: devices },
  { id: 'glance', privacy: 'mask', name: 'At a glance', group: 'Devices', icon: 'info', words: 'status summary online lowest next',
    sizes: { normal: [4,1], min: [4,1], max: [20,2] }, styles: ['tiles'], component: status },
  { id: 'now', privacy: 'mask', name: 'Right now', group: 'Now', icon: 'sparkles', words: 'greeting headline',
    sizes: { normal: [8,1], min: [4,1], max: [20,3] }, styles: ['title','greeting','compact'], component: status },
  { id: 'ask', privacy: 'mask', opens: 'inbox', name: 'Needs you', group: 'Now', icon: 'help', words: 'question agent answer waiting',
    sizes: { normal: [4,2], min: [4,1], max: [12,4] }, styles: ['cards'], component: status },
  { id: 'quick', privacy: 'public', name: 'Shortcuts', group: 'Now', icon: 'pin', words: 'pinned actions quick',
    sizes: { normal: [4,2], min: [2,1], max: [12,4] }, styles: ['grid','chips'], component: actions },
  { id: 'routines', privacy: 'public', opens: 'rules', name: 'Automations', group: 'Now', icon: 'list_checks', words: 'automations ran next', feature: 'automation',
    sizes: { normal: [4,1], min: [4,1], max: [8,4] }, styles: ['card'], component: actions },
  // On desktop 'sync' means pausing other devices. Playback itself has no feature switch.
  { id: 'player', privacy: 'mask', opens: 'player', name: 'Now playing', group: 'Media', icon: 'music', words: 'music song album',
    sizes: { normal: [4,1], min: [4,1], max: [8,4] }, styles: ['cover','panel'], component: actions },
  { id: 'acc', privacy: 'mask', name: 'Accessories', group: 'Devices', icon: 'headphones', words: 'earbuds headphones watch mouse tag ring find',
    sizes: { normal: [4,2], min: [4,1], max: [8,4] }, styles: ['default'], component: gear },
  { id: 'find', privacy: 'public', name: 'Find', group: 'Devices', icon: 'bell', words: 'ring lost phone earbuds keys',
    sizes: { normal: [4,1], min: [2,1], max: [8,3] }, styles: ['default'], feature: 'find', component: gear },
  { id: 'power', privacy: 'public', name: 'Power pad', group: 'Devices', icon: 'power', words: 'lock sleep shut down restart',
    sizes: { normal: [4,1], min: [4,1], max: [8,2] }, styles: ['default'], component: gear },
  { id: 'view', privacy: 'mask', name: 'Live screen', group: 'Devices', icon: 'monitor', words: 'remote control preview',
    sizes: { normal: [8,3], min: [4,2], max: [16,6] }, styles: ['default'], feature: 'screen', component: gear },
  { id: 'mouse', privacy: 'public', pause: true, name: 'Shared mouse', group: 'Devices', icon: 'mouse', words: 'keyboard across computers',
    sizes: { normal: [4,2], min: [4,1], max: [8,4] }, styles: ['default'], feature: 'sharemouse', component: gear },
  { id: 'apps', privacy: 'public', pause: true, name: 'Phone apps', group: 'Devices', icon: 'grid', words: 'android whatsapp mirror',
    sizes: { normal: [4,2], min: [4,1], max: [12,4] }, styles: ['default'], feature: 'phone-screen', component: gear },
  { id: 'where', privacy: 'mask', name: 'Map', group: 'Devices', icon: 'map_pin', words: 'location left behind place',
    sizes: { normal: [4,2], min: [4,1], max: [8,4] }, styles: ['default'], feature: 'find', component: gear },
  { id: 'clock', privacy: 'public', name: 'Clock and devices', group: 'Now', icon: 'clock', words: 'time date',
    sizes: { normal: [2,1], min: [2,1], max: [8,2] }, styles: ['default'], component: gear },
  { id: 'notif', privacy: 'mask', name: 'Notifications', group: 'Now', icon: 'bell', words: 'phone messages alerts',
    sizes: { normal: [4,2], min: [4,1], max: [8,6] }, styles: ['default'], feature: 'notifications', component: everyday },
  { id: 'volume', privacy: 'public', name: 'Volume', group: 'Media', icon: 'volume_up', words: 'sound speaker loud',
    sizes: { normal: [4,1], min: [2,1], max: [8,1] }, styles: ['default'], component: gear },
  { id: 'mixer', privacy: 'mask', name: 'Sound mixer', group: 'Media', icon: 'speaker', words: 'app volume output',
    sizes: { normal: [4,2], min: [4,1], max: [8,4] }, styles: ['default'], component: gear },
  { id: 'lights', privacy: 'public', name: 'Lights', group: 'Home', icon: 'sun', words: 'lamp smart home',
    sizes: { normal: [4,1], min: [2,1], max: [12,4] }, styles: ['default'], feature: 'home', component: smart },
  { id: 'light', privacy: 'public', name: 'One light', group: 'Home', icon: 'sun', words: '',
    sizes: { normal: [2,1], min: [2,1], max: [4,2] }, styles: ['default'], feature: 'home', component: smart },
  { id: 'smart', privacy: 'public', name: 'Home devices', group: 'Home', icon: 'plug', words: 'plug lock climate blinds vacuum switch',
    sizes: { normal: [4,2], min: [4,1], max: [8,4] }, styles: ['default'], feature: 'home', component: smart },
  { id: 'camera', privacy: 'mask', name: 'Camera', group: 'Home', icon: 'webcam', words: 'door video',
    sizes: { normal: [4,2], min: [4,1], max: [12,4] }, styles: ['default'], feature: 'home', component: smart },
  { id: 'scenes', privacy: 'public', name: 'Scenes', group: 'Home', icon: 'moon', words: 'goodnight movie',
    sizes: { normal: [4,1], min: [2,1], max: [8,2] }, styles: ['default'], feature: 'home', component: smart },
  { id: 'clips', privacy: 'hide', pause: true, name: 'Clipboard', group: 'Everyday', icon: 'clipboard', words: 'copy paste history',
    sizes: { normal: [4,2], min: [4,1], max: [8,4] }, styles: ['default'], feature: 'clip-history', component: everyday },
  { id: 'photos', privacy: 'hide', pause: true, name: 'Photos', group: 'Everyday', icon: 'image', words: 'pictures phone',
    sizes: { normal: [4,2], min: [2,1], max: [12,4] }, styles: ['default'], feature: 'files', component: everyday },
  { id: 'drop', privacy: 'public', name: 'Send files', group: 'Everyday', icon: 'upload', words: 'transfers drop share',
    sizes: { normal: [4,1], min: [2,1], max: [8,3] }, styles: ['default'], feature: 'files', component: everyday },
  { id: 'calls', privacy: 'mask', name: 'Calls and texts', group: 'Everyday', icon: 'call', words: 'sms phone contacts dial message',
    sizes: { normal: [4,2], min: [4,1], max: [8,4] }, styles: ['default'], feature: 'calls', component: everyday },
  { id: 'meeting', privacy: 'mask', name: 'Meeting', group: 'Work', icon: 'users', words: 'record transcript call notes',
    sizes: { normal: [4,1], min: [4,1], max: [8,4] }, styles: ['default'], feature: 'meetings', os: ['windows','darwin'], component: work },
  { id: 'calendar', privacy: 'mask', name: 'Calendar', group: 'Work', icon: 'calendar', words: 'events today next',
    sizes: { normal: [4,2], min: [4,1], max: [8,4] }, styles: ['default'], feature: 'calendar', component: work },
  { id: 'note', privacy: 'hide', name: 'Write a note', group: 'Work', icon: 'pen', words: 'quick jot capture',
    sizes: { normal: [4,1], min: [4,1], max: [8,4] }, styles: ['default'], feature: 'notes', component: work },
  { id: 'list', privacy: 'hide', name: 'Checklist', group: 'Work', icon: 'check_square', words: 'todo tasks',
    sizes: { normal: [4,2], min: [4,1], max: [8,4] }, styles: ['default'], feature: 'notes', component: work },
  { id: 'pinned', privacy: 'hide', name: 'Note', group: 'Work', icon: 'note', words: 'pinned page',
    sizes: { normal: [4,2], min: [4,1], max: [12,6] }, styles: ['default'], feature: 'notes', component: work },
  { id: 'agents', privacy: 'mask', name: 'Agents', group: 'Work', icon: 'terminal', words: 'claude codex sessions',
    sizes: { normal: [4,2], min: [4,1], max: [8,4] }, styles: ['default'], feature: 'agents', component: work },
  { id: 'claude', privacy: 'hide', name: 'Ask Claude', group: 'Work', icon: 'sparkles', words: 'question ai answer',
    sizes: { normal: [4,1], min: [4,1], max: [12,4] }, styles: ['default'], feature: 'claude', component: work },
  { id: 'usage', privacy: 'public', pause: true, name: 'Agent usage', group: 'Work', icon: 'gauge', words: 'limits claude codex tokens',
    sizes: { normal: [4,2], min: [4,1], max: [8,3] }, styles: ['default'], feature: 'agents', component: work },
  { id: 'commands', privacy: 'mask', name: 'Commands', group: 'Work', icon: 'terminal', words: 'script run terminal shell',
    sizes: { normal: [4,2], min: [4,1], max: [8,4] }, styles: ['default'], feature: 'commands', component: work },
  { id: 'coding', privacy: 'public', name: 'Coding mode', group: 'Power', icon: 'eco', words: 'power saver watts',
    sizes: { normal: [4,1], min: [2,1], max: [8,2] }, styles: ['default'], feature: 'coding', os: ['windows','darwin'], component: power },
  { id: 'hogs', privacy: 'mask', pause: true, name: 'Power hogs', group: 'Power', icon: 'gauge', words: 'busy programs cpu kill',
    sizes: { normal: [4,2], min: [4,1], max: [8,4] }, styles: ['default'], feature: 'coding', os: ['windows','darwin'], component: power },
  { id: 'meter', privacy: 'public', pause: true, name: 'Power meter', group: 'Power', icon: 'gauge', words: 'electricity savings cost',
    sizes: { normal: [4,1], min: [2,1], max: [8,3] }, styles: ['default'], feature: 'coding', os: ['windows','darwin'], component: power },
  { id: 'modes', privacy: 'public', name: 'Modes', group: 'Power', icon: 'toggle', words: 'do not disturb privacy gaming power saver pause',
    sizes: { normal: [4,2], min: [4,1], max: [8,2] }, styles: ['default'], component: power },
];
export const widget = (id: string) => widgets.find(w => w.id === id)!;
// Keep a newly added tile on the choice it made, even if devices reorder later.
export function firstUnusedDevice(ids:string[], shown:(string|undefined)[]) {
  const used = new Set(shown);
  return ids.find(id=>!used.has(id)) || ids[0] || '@self';
}

// Do not mount personal widgets until the agent has explicitly cleared privacy mode.
export const concealed = (def: Widget, privacy?: boolean) => def.privacy === 'hide' && privacy !== false;

export const masked = (def: Widget, privacy?: boolean) => def.privacy === 'mask' && privacy !== false;

export function widgetState(def: Widget, privacy: boolean | undefined, saving: boolean) {
  if (concealed(def,privacy)) return 'private';
  return saving && def.pause ? 'paused' : 'ready';
}

// Keep the same question under the pointer across arrivals and reordering.
export function firstQuestion<T extends {id:string}>(pending:T[], shown:string) {
  // If the old question closed, the board first shows a short, non-interactive acknowledgement.
  const first = shown ? pending.find(m=>m.id===shown) : pending[0];
  return first ? [first] : [];
}

export function upcoming<T extends {start:string;end:string}>(events: T[], now: number): T[] {
  return events.filter(e => Date.parse(e.end || e.start) > now).sort((a,b) => Date.parse(a.start)-Date.parse(b.start));
}

// Matches the implicit target used by the widget when there is no saved choice.
export function defaultOption(type: string) {
  switch (type) {
    case 'view': return '@computer';
    case 'power': case 'volume': return '@self';
    case 'photos': case 'drop': case 'apps': return '@phone';
    default: return undefined;
  }
}

export const styleNames: Record<string,string> = { title: 'Panel', greeting: 'Large', compact: 'One line', grid: 'Tiles', line: 'One line' };
