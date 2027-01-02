// SPDX-License-Identifier: GPL-3.0-or-later
import { defaultOption, widget } from './widgets';
import { change, forStorage, readBoard, starter, undo, type Board, type History } from './board';
import { K, load, save } from './prefs';
import { canMirror, canSend, isAcc, isPC, isPhone, isSelf, nameOf } from './devices';
import { featureOn } from './features.svelte';
import { routineLog } from './routinelog.svelte';
import { host } from './session.svelte';
import { conn, devices, live, selfId } from './store.svelte';
import { ui } from './ui.svelte';

// Kept immutable so a drag can preview a whole layout without saving it or rewriting the undo stack.
const raw = load(K.board, null);
let history = $state.raw<History>({ current: readBoard(raw), past: [] });

// What Hub shows here before anybody arranges it: a card only where it has a use.
function use(id: string): boolean {
  if (!conn.loaded) return id === 'pc' || id === 'lap' || id === 'phone';
  const i = history.current.items.find(i => i.id === id)!, def = widget(i.type);
  if (def.os && !def.os.includes(host.os) || def.feature && !featureOn(def.feature)) return false;
  const list = boardDevices(), hosts = list.filter(d => !isAcc(d) && d.source !== 'tailscale');
  switch (id) {
    case 'lap': case 'phone': return !!deviceFor(i.option);
    case 'all': return hosts.length > ['@self','@computer','@phone'].filter(o => deviceFor(o)).length;
    case 'acc': return list.some(isAcc);
    case 'ntf': return !!live.notifs?.length;
    case 'pho': return list.some(d => isPhone(d) && d.source === 'report');
    case 'rou': return !!routineLog.rules?.length;
    // Read once the card has loaded them
    case 'lts': return !!choices.light?.length;
    case 'cam': return !!choices.camera?.length;
    case 'chk': return !!choices.list?.length;
    default: return true;
  }
}
// A string, so a tick or a device update that changes no card hands the board the same layout. While the board is
// being arranged its cards stay put.
let fixed: { board: Board; uses: string } | undefined;
const uses = $derived.by(() => {
  const b = history.current;
  if (!b.auto) return '';
  if (ui.edit && fixed?.board === b) return fixed.uses;
  const now = b.items.filter(i => use(i.id)).map(i => i.id).join();
  fixed = { board: b, uses: now };
  return now;
});
const shown = $derived.by(() => {
  if (!history.current.auto) return history.current;
  const set = new Set(uses.split(','));
  return starter(history.current,id => set.has(id));
});
export const board = {
  get current() { return shown; },
  get canUndo() { return !!history.past.length; },
  apply(next: Board) {
    if (next === shown) return;
    history = change(history,next);
    save(K.board,forStorage(next,raw));
  },
  undo() {
    if (!history.past.length) return;
    history = undo(history);
    save(K.board,forStorage(history.current,raw));
  },
};

export function boardDevices() { return devices().filter(d => !d.hidden); }
export function deviceFor(option?: string) {
  const list = boardDevices(), self = selfId();
  if (!option) return list[0];
  if (option === '@self') return list.find(d => isSelf(d,self));
  if (option === '@computer') return list.find(d => isPC(d,self) && !isSelf(d,self) && !isPhone(d));
  if (option === '@phone') return list.find(isPhone);
  return list.find(d => d.id === option);
}

export function target(type:string, option?:string) {
  if (option) return deviceFor(option);
  const key = defaultOption(type);
  if (!key) return deviceFor();
  const preferred = deviceFor(key);
  if (key === '@self') return preferred;
  const options = optionsFor(type);
  if (options.some(o => o.id === preferred?.id)) return preferred;
  return options.length ? deviceFor(options[0].id) : undefined;
}
export function selectedOption(type:string, option?:string) {
  if (choices[type]) return option || choices[type][0]?.id;
  return target(type,option)?.id;
}

export type Choice = { id:string; name:string };
export const choices = $state<Record<string,Choice[]>>({});
export function optionsFor(type:string): Choice[] {
  const list = boardDevices(), sid = selfId();
  const targets = list.filter(d => {
    switch (type) {
      case 'device': return true;
      case 'power': return isPC(d,sid);
      case 'view': return !isSelf(d,sid) && (isPC(d,sid) || canMirror(d));
      case 'photos': return isPhone(d) && d.source==='report';
      case 'apps': return canMirror(d);
      case 'drop': return canSend(d,sid);
      case 'volume': return !isAcc(d) && !!d.volume;
      default: return false;
    }
  });
  return choices[type] || targets.map(d=>({id:d.id,name:nameOf(d)}));
}
