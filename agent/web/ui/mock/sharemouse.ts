// SPDX-License-Identifier: GPL-3.0-or-later
// Mock of GET|PUT /api/sharemouse (SHARE-CONTRACT 2) for `npm run dev`, with the agent's rules (clamp, "inner",
// "overlap", "unknown", "bad": lib/sharemouse.ts judge). Scenes, by ORBIT_MOCK_SHARE=<scene> at start or
// POST /api/mock/sharemouse {"scene": "<scene>"} at run time (it sends the "sharemouse" event):
//   one     one screen, a phone placed on its right, a Mac not placed (the default)
//   two     two screens of different heights, both devices placed
//   none    nothing to place: no other PC, no Android phone
//   cant    this PC can't share its own mouse at all (a system other than Windows, macOS, Linux)
//   mac-needs   a Mac with Accessibility and Input Monitoring not allowed yet (start with ORBIT_MOCK_OS=darwin)
//   mac         a Mac with everything allowed (ORBIT_MOCK_OS=darwin)
//   linux-x11   Linux on X11 that needs the udev rule (a command to copy) (ORBIT_MOCK_OS=linux)
//   linux-wayland  Linux on Wayland without input capture: Ctrl+Alt and an arrow key ("how": "keys") (ORBIT_MOCK_OS=linux)
//   win     Windows as before (the same as "one")
// POST /api/sharemouse/fix {"id"} (SHAREX-CONTRACT 3) takes an "open" need away, as if it was allowed in the settings
// the agent opened; a "copy" one or an id that isn't there is a 400.
//   states  one device in each state that isn't ready
//   now     the mouse is on the phone
//   ways    phones on both ways of control (CTRL-CONTRACT 3): Pixel 8 on the Orbit app, Galaxy A55 on the Orbit app
//           but off on the phone, Pixel on Wireless debugging not set up; a Mac
//   around  Windows beside a Windows laptop with two screens, phones round both: they can sit at the laptop's screens and
//           those can be laid out (PUT "spots" with "displays", as the agent stores it)
//   many    twelve PCs and phones placed around two screens (there is no limit on how many)
// A phone's "via", and in every scene but "states" its state ("setup" with its "why"), come from the phone control
// mock (mock/phonecontrol.ts), so changing its way on the page changes its row.
// POST {"now": "<id>"|""} moves the mouse there; "quiet": true sends no event (an open page then sends a place the
// changed screens refuse: the page's 400). Never built.
import type { ServerResponse } from 'node:http';
import { judge, spotsOf, tidy, type Share, type ShareNeed } from '../src/lib/sharemouse.ts';
import { A55, MANY_PHONES, PIXEL } from './phonecontrol.ts';

const PHONE = { w: 432, h: 960 }, MAC = { w: 1920, h: 1080 }, LAPTOP = { w: 1536, h: 960 };
const S0 = { index: 0, x: 0, y: 0, w: 2560, h: 1440, primary: true };
const S1 = { index: 1, x: 2560, y: 180, w: 1920, h: 1080, primary: false };

// what the Mac and Linux agents say (agent/internal/platform/sharemouse_darwin.go / _linux.go); words of the mock
const NEED_AX: ShareNeed = { id: 'mac-accessibility', action: 'open', text: 'Allow Orbithread to control this Mac: System Settings → Privacy & Security → Accessibility, turn on Orbithread.' };
const NEED_IM: ShareNeed = { id: 'mac-input-monitoring', action: 'open', text: 'Allow Orbithread to read the keyboard and mouse: System Settings → Privacy & Security → Input Monitoring, turn on Orbithread.' };
const NEED_INPUT: ShareNeed = { id: 'linux-input', action: 'copy',
  text: "Orbithread needs to read and hold this PC's keyboard and mouse while they're used on another device. Run this command once in a terminal (it asks for your password). It lets the programs you run read the keyboard and mouse while you're signed in at this PC.",
  command: "printf '%s\\n' 'SUBSYSTEM==\"input\", KERNEL==\"event*\", ENV{ID_INPUT_KEYBOARD}==\"1\", TAG+=\"uaccess\"' 'SUBSYSTEM==\"input\", KERNEL==\"event*\", ENV{ID_INPUT_MOUSE}==\"1\", TAG+=\"uaccess\"' 'SUBSYSTEM==\"input\", KERNEL==\"event*\", ENV{ID_INPUT_TOUCHPAD}==\"1\", TAG+=\"uaccess\"' | sudo tee /etc/udev/rules.d/70-orbit-input.rules >/dev/null && sudo udevadm control --reload && sudo udevadm trigger --subsystem-match=input --action=change" };

function sceneOf(name: string): Share {
  const base = { can: true, on: true, clipboard: true, accept: true, bright: true, pointer: 0, scroll: 100, back: 'Ctrl+Alt+Esc', how: 'edge' as const, needs: [] as ShareNeed[], now: '' };
  const onMac = { ...base, back: 'Control+Option+Esc', wifi: 'off' as const };
  const pixel = { id: 'android-3f2a9c71d0e4b5a6', name: 'Pixel 8', kind: 'phone' as const, os: 'android', tile: PHONE };
  const mac = { id: 'mac-studio-7c41', name: 'Studio Mac', kind: 'pc' as const, os: 'mac', tile: MAC };
  switch (name) {
    case 'two': return { ...base, screens: [S0, S1], devices: [
      { ...pixel, state: 'ready', place: { screen: 1, edge: 'right', at: 60 } },
      { ...mac, state: 'ready', place: { screen: 0, edge: 'top', at: 320 } }] };
    case 'around': {
      const s = [{ index: 0, x: 0, y: 0, w: 1920, h: 1080, primary: true }, { index: 1, x: 0, y: -1080, w: 1920, h: 1080, primary: false }];
      const sh: Share = { ...base, screens: s, devices: [
        { id: 'laptop-z', name: 'Laptop', kind: 'pc', os: 'windows', tile: { w: 3840, h: 1080 }, state: 'ask', free: true, around: true, spot: { x: 1920, y: 108 }, displays: [{ x: 0, y: 0, w: 1920, h: 1080 }, { x: 1920, y: 0, w: 1920, h: 1080 }] },
        { ...pixel, state: 'ready', place: { screen: 1, edge: 'left', at: 120 } },
        { id: A55, name: 'Galaxy A55', kind: 'phone', os: 'android', tile: PHONE, state: 'ready', place: { screen: 0, edge: 'right', at: 120 } }] };
      return { ...sh, devices: tidy(sh) };
    }
    case 'none': return { ...base, screens: [S0], devices: [] };
    case 'cant': return { ...base, can: false, screens: [], devices: [] };
    case 'mac-needs': return { ...onMac, needs: [NEED_AX, NEED_IM], screens: [{ ...S0, w: 3024, h: 1964 }], devices: [
      { ...pixel, state: 'ready', place: { screen: 0, edge: 'right', at: 400 } },
      { id: 'desk-pc-1a2b', name: 'Desk PC', kind: 'pc', os: 'windows', tile: { w: 2560, h: 1440 }, state: 'ready' }] };
    case 'mac': return { ...onMac, screens: [{ ...S0, w: 3024, h: 1964 }], devices: [
      { ...pixel, state: 'ready', place: { screen: 0, edge: 'right', at: 400 } },
      { id: 'desk-pc-1a2b', name: 'Desk PC', kind: 'pc', os: 'windows', tile: { w: 2560, h: 1440 }, state: 'ready', place: { screen: 0, edge: 'left', at: 0 } }] };
    case 'linux-x11': return { ...base, needs: [NEED_INPUT], screens: [S0, S1], devices: [
      { ...pixel, state: 'ready', place: { screen: 1, edge: 'right', at: 60 } },
      { ...mac, state: 'ready' }] };
    case 'linux-wayland': return { ...base, how: 'keys', screens: [S0], devices: [
      { ...pixel, state: 'ready', place: { screen: 0, edge: 'right', at: 240 } },
      { ...mac, state: 'ready', place: { screen: 0, edge: 'left', at: 180 } }] };
    case 'states': return { ...base, screens: [S0], devices: [
      { ...pixel, state: 'setup', place: { screen: 0, edge: 'right', at: 240 } },
      { id: 'android-9b1c4e7f20a35d68', name: 'Pixel', kind: 'phone', os: 'android', tile: PHONE, state: 'offline', place: { screen: 0, edge: 'left', at: 240 } },
      { ...mac, state: 'ask', place: { screen: 0, edge: 'top', at: 320 } },
      { id: '5e6f7a8b9c0d1e2f', name: 'Laptop', kind: 'pc', os: 'windows', tile: LAPTOP, state: 'update', place: { screen: 0, edge: 'bottom', at: 512 } },
      { id: 'm-old-pc', name: 'Old PC', kind: 'pc', os: 'windows', tile: MAC, state: 'refused' }] };
    case 'ways': return { ...base, screens: [S0], devices: [
      { ...pixel, state: 'ready', place: { screen: 0, edge: 'right', at: 240 } },
      { id: A55, name: 'Galaxy A55', kind: 'phone', os: 'android', tile: PHONE, state: 'ready', place: { screen: 0, edge: 'left', at: 240 } },
      { id: PIXEL, name: 'Pixel', kind: 'phone', os: 'android', tile: PHONE, state: 'ready', place: { screen: 0, edge: 'bottom', at: 1064 } },
      { ...mac, state: 'ready', place: { screen: 0, edge: 'top', at: 320 } }] };
    case 'many': {
      const ph = (id: string, name: string, screen: number, edge: 'left' | 'right' | 'top' | 'bottom', at: number) =>
        ({ id, name, kind: 'phone' as const, os: 'android', tile: PHONE, state: 'ready' as const, place: { screen, edge, at } });
      const [p7, s23, op, moto, nth, tab] = MANY_PHONES;
      return { ...base, screens: [S0, S1], devices: [
        { ...mac, state: 'ready', place: { screen: 0, edge: 'left', at: 180 } },
        { id: '5e6f7a8b9c0d1e2f', name: 'Laptop', kind: 'pc', os: 'windows', tile: LAPTOP, state: 'ready', place: { screen: 0, edge: 'top', at: 0 } },
        { ...pixel, state: 'ready', place: { screen: 0, edge: 'top', at: 1600 } },
        ph(A55, 'Galaxy A55', 0, 'top', 2080),
        { id: 'office-pc-0a0b', name: 'Office PC', kind: 'pc', os: 'windows', tile: MAC, state: 'ask', place: { screen: 0, edge: 'bottom', at: 0 } },
        ph(p7.id, p7.name, 0, 'bottom', 2048),
        ph(PIXEL, 'Pixel', 1, 'top', 0), ph(s23.id, s23.name, 1, 'top', 480), ph(op.id, op.name, 1, 'top', 960), ph(moto.id, moto.name, 1, 'top', 1440),
        { id: 'work-laptop-1c2d', name: 'Work laptop', kind: 'pc', os: 'windows', tile: LAPTOP, state: 'ready', place: { screen: 1, edge: 'right', at: 60 } },
        ph(nth.id, nth.name, 1, 'bottom', 240),
        ph(tab.id, tab.name, 1, 'bottom', 960)] };
    }
    case 'now': return { ...base, now: pixel.id, screens: [S0], devices: [
      { ...pixel, state: 'ready', place: { screen: 0, edge: 'right', at: 240 } },
      { ...mac, state: 'ready', place: { screen: 0, edge: 'left', at: 180 } }] };
    default: return { ...base, screens: [S0], devices: [
      { ...pixel, state: 'ready', place: { screen: 0, edge: 'right', at: 240 } },
      { ...mac, state: 'ask' }] };
  }
}

const SAY: Record<string, string> = {
  inner: 'Another screen is on that side there. Put the device somewhere else.',
  overlap: 'Two devices can’t share the same part of a side.',
  apart: 'Every screen must lie against another screen, or the mouse can’t get there.',
  unknown: 'That device isn’t one of yours any more.',
  bad: 'Orbithread couldn’t read that.',
};

type PhoneShare = (id: string) => { via?: 'app' | 'adb'; state?: string; why?: 'app' | 'adb' };
export function shareMock(publish: (type: string, data: unknown) => void, on: () => boolean, phone: PhoneShare = () => ({})) {
  let scene = process.env.ORBIT_MOCK_SHARE || 'one';
  let st = sceneOf(scene);
  // a phone's way (CTRL-CONTRACT 3) and, but in "states", its state by that way
  const withWays = (devs: Share['devices']) => devs.map((d) => {
    if (d.kind !== 'phone') return d;
    const w = phone(d.id);
    if (!w.via) return d;
    if (scene === 'states') return { ...d, via: w.via, ...(d.state === 'setup' ? { why: w.via } : {}) };
    return { ...d, via: w.via, state: (w.state || d.state) as typeof d.state, ...(w.why ? { why: w.why } : {}) };
  });
  const out = () => ({ ...st, devices: withWays(st.devices), on: on() });
  const json = (res: ServerResponse, code: number, v: unknown) => { res.statusCode = code; res.setHeader('Content-Type', 'application/json'); res.end(JSON.stringify(v)); };
  return (p: string, m: string, b: any, res: ServerResponse): boolean => {
    if (p === '/api/mock/sharemouse' && m === 'POST') {
      if (typeof b.scene === 'string') { scene = b.scene; st = sceneOf(b.scene); }
      if (typeof b.now === 'string') st.now = b.now;
      if (!b.quiet) publish('sharemouse', {}); // quiet: no event, so an open page keeps what it had (to see a 400)
      json(res, 200, out());
      return true;
    }
    if (p === '/api/sharemouse/wifi' && m === 'POST') {
      if (!st.wifi || typeof b.on !== 'boolean') { json(res, 400, { error: 'this PC has no such setting' }); return true; }
      st = { ...st, wifi: b.on ? 'on' : 'off' };
      json(res, 200, out());
      return true;
    }
    if (p === '/api/sharemouse/fix' && m === 'POST') {
      const n = st.needs.find((x) => x.id === b.id);
      if (!st.can || !n) { json(res, 400, { error: 'That’s already allowed, or isn’t something this PC needs.' }); return true; }
      if (n.action !== 'open') { json(res, 400, { error: 'That one is a command to run in a terminal: copy it from the page.' }); return true; }
      st = { ...st, needs: st.needs.filter((x) => x !== n) }; // as if it was allowed in the settings page the agent opened
      publish('sharemouse', {});
      json(res, 200, out());
      return true;
    }
    if (p !== '/api/sharemouse') return false;
    if (m === 'GET') { json(res, 200, out()); return true; }
    if (m !== 'PUT') { json(res, 405, { error: 'method' }); return true; }
    const next = { ...st };
    if ('clipboard' in b) { if (typeof b.clipboard !== 'boolean') { json(res, 400, { error: SAY.bad, code: 'bad' }); return true; } next.clipboard = b.clipboard; }
    if ('pointer' in b) { if (!Number.isInteger(b.pointer) || b.pointer < 0 || b.pointer > 15) { json(res, 400, { error: SAY.bad, code: 'bad' }); return true; } next.pointer = b.pointer; }
    if ('scroll' in b) { if (!Number.isInteger(b.scroll) || b.scroll < 25 || b.scroll > 400) { json(res, 400, { error: SAY.bad, code: 'bad' }); return true; } next.scroll = b.scroll; }
    if ('accept' in b) { if (typeof b.accept !== 'boolean') { json(res, 400, { error: SAY.bad, code: 'bad' }); return true; } next.accept = b.accept; }
    if (Array.isArray(b.spots) && st.devices.some((d) => d.around)) {
      next.devices = st.devices.map((d) => {
        if (!d.free) return d;
        const p = (b.spots as ReturnType<typeof spotsOf>).find((x) => x.id === d.id);
        const { spot: _, ...rest } = d;
        if (!p) return rest;
        const rs = !p.displays ? d.displays! : p.displays.length ? d.displays!.map((r, i) => ({ ...r, ...p.displays![i] })) : (d.own ?? d.displays!);
        const own = !p.displays ? d.own : p.displays.length ? (d.own ?? d.displays) : undefined;
        const { own: _o, ...plain } = rest;
        return { ...plain, displays: rs, tile: { w: Math.max(...rs.map((r) => r.x + r.w)), h: Math.max(...rs.map((r) => r.y + r.h)) }, spot: { x: p.x, y: p.y }, ...(own ? { own } : {}) };
      });
    }
    if ('places' in b) {
      if (!st.can) { json(res, 400, { error: SAY.bad, code: 'bad' }); return true; }
      const j = judge(next, b.places);
      if ('code' in j) { json(res, 400, { error: SAY[j.code], code: j.code }); return true; }
      next.devices = next.devices.map((d) => {
        const p = j.places.find((x) => x.id === d.id);
        const { place: _, ...rest } = d;
        return p ? { ...rest, place: { screen: p.screen, edge: p.edge, at: p.at, ...(p.on ? { on: p.on } : {}) } } : rest;
      });
    }
    st = next;
    json(res, 200, out());
    return true;
  };
}
