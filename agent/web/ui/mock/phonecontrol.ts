// SPDX-License-Identifier: GPL-3.0-or-later
// Mock of GET|PUT /api/phonecontrol (CTRL-CONTRACT 3) for `npm run dev`: how this PC controls each Android phone.
// Scenes, by ORBIT_MOCK_CTRL=<scene> at start or POST /api/mock/phonecontrol {"scene": "<scene>"} at run time (it
// sends the "phonecontrol" and "sharemouse" events):
//   mix     Pixel 8 on the Orbit app, ready; Galaxy A55 on the Orbit app, off on the phone; Pixel on Wireless
//           debugging, not set up (the default)
//   ready   every phone ready both ways, Pixel 8 on Wireless debugging
//   update  Pixel 8's Orbit is too old for the Orbit app way; Pixel offline
//   many    the nine phones of the Shared mouse mock's "many" scene, on both ways
//   none    no Android phone
//   old     an older agent: 404
// POST {"id": "…", "app": "ready"|"off"|"update"|"offline", "adb": "ready"|"setup"|"offline"} changes one phone's
// states. A PUT stores the way; the Shared mouse mock reads it (via, why).
// Phone screen's viewer for these phones: GET /api/devices/<id>/adb says adb is here and the phone not connected (its
// setup steps); GET /api/devices/<id>/mirror/stream on the Orbit app way refuses with the agent's sentence (409: the
// phone off, or it said no). Never built.
import type { ServerResponse } from 'node:http';

export interface MockPhone { id: string; name: string; via: 'app' | 'adb'; stored: boolean; app: string; adb: string }
export const PIXEL8 = 'android-3f2a9c71d0e4b5a6', PIXEL = 'android-9b1c4e7f20a35d68', A55 = 'android-5d8e2b4a6c1f7093';
// the other phones of the "many" scenes (here and mock/sharemouse.ts)
export const MANY_PHONES = [
  { id: 'android-11aa22bb33cc44dd', name: 'Pixel 7a' }, { id: 'android-22bb33cc44dd55ee', name: 'Galaxy S23' },
  { id: 'android-33cc44dd55ee66ff', name: 'OnePlus 12' }, { id: 'android-44dd55ee66ff7788', name: 'moto g84' },
  { id: 'android-55ee66ff77889900', name: 'Nothing Phone (2)' }, { id: 'android-66ff778899001122', name: 'Galaxy Tab S9' },
];

function sceneOf(name: string): MockPhone[] | null {
  const p8 = { id: PIXEL8, name: 'Pixel 8' }, a55 = { id: A55, name: 'Galaxy A55' }, px = { id: PIXEL, name: 'Pixel' };
  switch (name) {
    case 'old': return null;
    case 'none': return [];
    case 'many': return [
      { ...p8, via: 'app', stored: false, app: 'ready', adb: 'setup' },
      { ...a55, via: 'app', stored: true, app: 'off', adb: 'setup' },
      { ...px, via: 'adb', stored: true, app: 'ready', adb: 'ready' },
      ...MANY_PHONES.map((x, i) => ({ ...x, via: (i % 3 === 1 ? 'adb' : 'app') as 'app' | 'adb', stored: i % 2 === 0,
        app: i === 3 ? 'update' : i === 0 ? 'offline' : 'ready', adb: i === 0 ? 'offline' : i % 3 === 1 ? 'setup' : 'ready' }))];
    case 'ready': return [
      { ...p8, via: 'adb', stored: true, app: 'ready', adb: 'ready' },
      { ...a55, via: 'app', stored: false, app: 'ready', adb: 'ready' },
      { ...px, via: 'app', stored: true, app: 'ready', adb: 'ready' }];
    case 'update': return [
      { ...p8, via: 'app', stored: true, app: 'update', adb: 'setup' },
      { ...a55, via: 'adb', stored: false, app: 'ready', adb: 'ready' },
      { ...px, via: 'app', stored: false, app: 'offline', adb: 'offline' }];
    default: return [
      { ...p8, via: 'app', stored: false, app: 'ready', adb: 'setup' },
      { ...a55, via: 'app', stored: true, app: 'off', adb: 'setup' },
      { ...px, via: 'adb', stored: true, app: 'ready', adb: 'setup' }];
  }
}

const APP = ['ready', 'off', 'update', 'offline'], ADB = ['ready', 'setup', 'offline'];

export function phoneControlMock(publish: (type: string, data: unknown) => void) {
  let phones = sceneOf(process.env.ORBIT_MOCK_CTRL || 'mix');
  const out = () => ({ phones: (phones || []).map((p) => ({ id: p.id, name: p.name, via: p.via, default: !p.stored, app: p.app, adb: p.adb })) });
  const json = (res: ServerResponse, code: number, v: unknown) => { res.statusCode = code; res.setHeader('Content-Type', 'application/json'); res.end(JSON.stringify(v)); };
  const changed = () => { publish('phonecontrol', {}); publish('sharemouse', {}); };
  const handle = (p: string, m: string, b: any, res: ServerResponse): boolean => {
    if (p === '/api/mock/phonecontrol' && m === 'POST') {
      if (typeof b.scene === 'string') phones = sceneOf(b.scene);
      const ph = phones?.find((x) => x.id === b.id);
      if (ph && APP.includes(b.app)) ph.app = b.app;
      if (ph && ADB.includes(b.adb)) ph.adb = b.adb;
      changed();
      json(res, 200, out());
      return true;
    }
    const dm = /^\/api\/devices\/([^/]+)\/(adb|mirror\/stream)$/.exec(p);
    const dph = dm && phones?.find((x) => x.id === decodeURIComponent(dm[1]));
    if (dm && dph && m === 'GET') {
      if (dm[2] === 'adb') { json(res, 200, { adb: '/usr/bin/adb', version: '35.0.2', connected: dph.adb === 'ready', serial: dph.adb === 'ready' ? '100.64.100.5:41235' : '', host: '100.64.100.5' }); return true; }
      if (dph.via === 'app') {
        const say = dph.app === 'off' ? `${dph.name} hasn’t turned on Control from your PC yet. It shows a notification that opens it.`
          : dph.app === 'ready' ? 'The phone didn’t allow it: tap Start on the phone' : `${dph.name} can’t be reached`;
        setTimeout(() => json(res, 409, { error: say }), 900);
        return true;
      }
      json(res, 409, { error: 'Not connected' });
      return true;
    }
    if (p !== '/api/phonecontrol') return false;
    if (!phones) { json(res, 404, { error: 'not found' }); return true; }
    if (m === 'GET') { json(res, 200, out()); return true; }
    if (m !== 'PUT') { json(res, 405, { error: 'method' }); return true; }
    const ph = phones.find((x) => x.id === b.id);
    if (!ph) { json(res, 400, { error: 'That phone isn’t one of yours any more.' }); return true; }
    if (b.via !== 'app' && b.via !== 'adb') { json(res, 400, { error: 'Orbithread couldn’t read that.' }); return true; }
    ph.via = b.via; ph.stored = true;
    setTimeout(changed, 50);
    json(res, 200, out());
    return true;
  };
  // the Shared mouse mock's view of a phone: its way, and its state by that way's (CTRL-CONTRACT 3)
  const phoneShare = (id: string): { via?: 'app' | 'adb'; state?: string; why?: 'app' | 'adb' } => {
    const ph = phones?.find((x) => x.id === id);
    if (!ph) return {};
    const s = ph.via === 'app' ? ph.app : ph.adb;
    if (s === 'ready' || s === 'offline' || s === 'update') return { via: ph.via, state: s };
    return { via: ph.via, state: 'setup', why: ph.via };
  };
  return { handle, phoneShare };
}
