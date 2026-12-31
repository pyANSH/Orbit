// SPDX-License-Identifier: GPL-3.0-or-later
// Dev mock of Home (PROTOCOL 54): GET /api/home and every change the Home page makes, with a few lights, plugs, a
// sensor, two cameras, scenes and clips, so the page can be designed without Orbit.exe. The cameras have no picture
// (the live view says why) and the clips no video. Changes publish the "home" event like the agent.
// ORBIT_MOCK_HOME_EMPTY=1 starts with nothing set up. ORBIT_MOCK_LIGHTS=0|40 changes just the lights.
import type { ServerResponse } from 'node:http';

export function homeMock(changed: () => void) {
  const empty = process.env.ORBIT_MOCK_HOME_EMPTY === '1';
  const now = Date.now(), iso = (msAgo: number) => new Date(now - msAgo).toISOString();
  let tuya: { region: string; accessId: string; hasSecret: boolean } | undefined = empty ? undefined : { region: 'in', accessId: 'k8f2mockaccessid', hasSecret: true };
  const devices: any[] = empty ? [] : [
    { id: 'bf01lamp', name: 'Desk lamp', category: 'dj', kind: 'light', ip: '192.168.1.40', version: '3.5', cloud: true, hasKey: true,
      state: { id: 'bf01lamp', online: true, on: true, brightness: 70, temp: 22, mode: 'white', light: { dim: true, white: true, temp: true, colour: true }, color: { h: 200, s: 80, v: 70 }, via: 'local', at: iso(5e3) } },
    { id: 'bf02strip', name: 'TV strip', category: 'dj', kind: 'light', ip: '192.168.1.41', version: '3.3', cloud: true, hasKey: true,
      state: { id: 'bf02strip', online: true, on: true, brightness: 60, color: { h: 280, s: 80, v: 60 }, mode: 'colour', light: { dim: true, colour: true }, via: 'local', at: iso(5e3) } },
    { id: 'bf07bulb', name: 'Living room bulb', category: 'dj', kind: 'light', ip: '192.168.1.44', version: '3.5', cloud: true, hasKey: true,
      state: { id: 'bf07bulb', online: true, on: true, brightness: 45, temp: 50, color: { h: 330, s: 70, v: 45 }, mode: 'colour', light: { dim: true, white: true, temp: true, colour: true }, via: 'local', at: iso(5e3) } },
    { id: 'bf08hall', name: 'Hall light', category: 'dj', kind: 'light', ip: '192.168.1.45', version: '3.4', cloud: true, hasKey: true,
      state: { id: 'bf08hall', online: true, on: true, brightness: 80, temp: 85, mode: 'white', light: { dim: true, white: true, temp: true }, via: 'local', at: iso(5e3) } },
    { id: 'bf03plug', name: 'Kettle', category: 'cz', kind: 'plug', ip: '192.168.1.42', version: '3.4', cloud: true, hasKey: true,
      state: { id: 'bf03plug', online: true, on: false, power: 0, via: 'local', at: iso(5e3) } },
    { id: 'bf04door', name: 'Front door', category: 'mcs', kind: 'sensor', cloud: true, hasKey: true, armed: true,
      state: { id: 'bf04door', online: true, sensor: 'closed', battery: 80, via: 'cloud', at: iso(60e3) } },
    { id: 'bf05fan', name: 'Ceiling fan', category: 'fs', kind: 'fan', cloud: true, hasKey: false,
      state: { id: 'bf05fan', online: false, error: 'not on this network', at: iso(600e3) } },
    { id: 'bf06inv', name: 'Microtek inverter', category: 'nbq', kind: 'inverter', cloud: true, hasKey: false,
      state: { id: 'bf06inv', online: true, battery: 86, power: 412, via: 'cloud', at: iso(30e3),
        inverter: { mode: 'mains', onBattery: false, battery: 86, loadW: 412, loadPct: 34, inputV: 231.8, outputV: 230, charging: true, charge: 'float' } } },
    { id: 'hue-abcdef-l1', name: 'Hue bedside', category: 'hue_light', kind: 'light', source: 'hue', bridge: '001788FFFEABCDEF', ref: 'l1',
      state: { id: 'hue-abcdef-l1', online: true, on: true, brightness: 45, temp: 20, color: { h: 30, s: 40, v: 45 }, mode: 'white', light: { dim: true, white: true, temp: true, colour: true, kelvinMin: 2000, kelvinMax: 6536 }, via: 'local', at: iso(3e3) } },
    { id: 'hue-abcdef-s1-relax', name: 'Bedroom: Relax', category: 'hue_scene', kind: 'scene', source: 'hue', bridge: '001788FFFEABCDEF', ref: 's1/relax',
      state: { id: 'hue-abcdef-s1-relax', online: true, via: 'local', at: iso(3e3) } },
    { id: 'ha-climate.bedroom', name: 'Bedroom AC', category: 'climate', kind: 'ac', source: 'ha', ref: 'climate.bedroom',
      state: { id: 'ha-climate.bedroom', online: true, on: true, mode: 'cool', target: 24, current: 27.5, text: 'Cooling', via: 'ha', at: iso(2e3) } },
    { id: 'ha-cover.blinds', name: 'Living room blinds', category: 'cover', kind: 'cover', source: 'ha', ref: 'cover.blinds',
      state: { id: 'ha-cover.blinds', online: true, on: true, position: 70, text: 'Open', via: 'ha', at: iso(2e3) } },
    { id: 'ha-lock.front', name: 'Front door lock', category: 'lock', kind: 'lock', source: 'ha', ref: 'lock.front',
      state: { id: 'ha-lock.front', online: true, locked: true, text: 'Locked', via: 'ha', at: iso(2e3) } },
    { id: 'ha-sensor.outside', name: 'Outside', category: 'sensor', product: 'temperature', kind: 'reading', source: 'ha', ref: 'sensor.outside', readOnly: true,
      state: { id: 'ha-sensor.outside', online: true, text: '12.5 °C', via: 'ha', at: iso(2e3) } },
  ];
  const hue: any[] = empty ? [] : [{ id: '001788FFFEABCDEF', name: 'Hue Bridge', host: '192.168.1.20', model: 'BSB002', linked: true }];
  const homeAssistant: any = empty ? { url: '', hasToken: false, connected: false } : { url: 'http://homeassistant.local:8123', hasToken: true, connected: true };
  const cameras: any[] = empty ? [] : [
    { id: 'c1a2b3c4d', name: 'Porch', model: 'CP Plus CP-E35A', host: '192.168.1.43:8000', user: 'admin', hasPassword: true, armed: true, ptz: true, snapshot: true, record: 'main',
      live: { codec: 'avc1.640033', width: 640, height: 360 }, main: { codec: 'hvc1.1.6.L150.90', width: 2560, height: 1440 },
      motion: { watching: true, motion: false, last: iso(20 * 60e3) } },
    { id: 'c9e8f7a6b', name: 'Garage', model: 'Generic ONVIF', host: '192.168.1.44', user: 'admin', hasPassword: true, armed: false, ptz: false, snapshot: true, record: 'sub',
      live: { codec: 'avc1.4d401f', width: 640, height: 480 }, main: { codec: 'avc1.640028', width: 1920, height: 1080 },
      motion: { watching: true, motion: true, last: iso(4e3), since: iso(4e3) } },
  ];
  let scenes: any[] = empty ? [] : [
    { id: 'hs1', name: 'Movie night', steps: [{ device: 'bf01lamp', set: { on: false } }, { device: 'bf02strip', set: { on: true, brightness: 30 } }] },
  ];
  let clips: any[] = empty ? [] : [0, 1, 2, 3, 4, 5].map((i) => {
    const cam = i % 3 === 2 ? cameras[1] : cameras[0], t = new Date(now - (i * 5 + 1) * 3600e3);
    const name = `${t.getFullYear()}${String(t.getMonth() + 1).padStart(2, '0')}${String(t.getDate()).padStart(2, '0')}-${String(t.getHours()).padStart(2, '0')}${String(t.getMinutes()).padStart(2, '0')}00`;
    return { id: `${cam.id}/${name}`, camera: cam.id, name, start: t.toISOString(), seconds: 25 + i * 17, bytes: (8 + i * 6) * 1024 * 1024,
      codec: cam.record === 'main' ? cam.main.codec : cam.live.codec, width: 1920, height: 1080, uploaded: i > 1 };
  });
  const recording = { preSec: 5, postSec: 20, maxSec: 300, keepDays: 30, maxGB: 50 };
  const drive: any = { on: false, clientId: '', keepDays: 0, hasSecret: false, signedIn: false, waiting: false, pending: 0 };
  const screenOff: any = { on: false, camera: '', minutes: 10 };
  const REGIONS = ['in', 'cn', 'us', 'us-e', 'eu', 'eu-w', 'sg'];

  const view = () => ({ on: true, running: true, pc: 'Desk PC', ...(tuya ? { tuya } : {}), devices, cameras, scenes, recording, drive, screenOff,
    clips: clips.length, regions: REGIONS, versions: ['3.3', '3.4', '3.5'], sensors: { everySec: 30, active: devices.some((d) => d.kind === 'sensor') },
    hue, homeAssistant });
  const json = (res: ServerResponse, code: number, v: unknown) => { res.statusCode = code; res.setHeader('Content-Type', 'application/json'); res.end(JSON.stringify(v)); return true; };
  const ok = (res: ServerResponse) => { changed(); return json(res, 200, view()); };
  if (!empty && ['0','40'].includes(process.env.ORBIT_MOCK_LIGHTS || '')) {
    const sample = devices[0];
    const others = devices.filter(d => d.kind !== 'light');
    const lights = Array.from({length:Number(process.env.ORBIT_MOCK_LIGHTS)},(_,i)=>{
      const id='lamp-'+i;
      return {...sample,id,name:'Desk lamp '+(i+1),state:{...sample.state,id}};
    });
    devices.splice(0,devices.length,...lights,...others);
  }
  const later = (ms: number) => new Promise((r) => setTimeout(r, ms));
  let n = 100;

  return async function handle(p: string, m: string, b: any, res: ServerResponse): Promise<boolean> {
    if (!p.startsWith('/api/home')) return false;
    if ((p === '/api/home' || p === '/api/home/state') && m === 'GET') return json(res, 200, view());
    if (p === '/api/home/settings' && m === 'PUT') {
      if (b.recording) Object.assign(recording, b.recording);
      if (b.screenOff) Object.assign(screenOff, b.screenOff);
      if (b.drive) {
        const { clientSecret, ...rest } = b.drive;
        Object.assign(drive, rest);
        if (clientSecret === '-') drive.hasSecret = false; else if (clientSecret) drive.hasSecret = true;
      }
      return ok(res);
    }
    if (p === '/api/home/tuya' && m === 'PUT') {
      if (!b.accessId && !b.accessSecret) { tuya = undefined; return ok(res); }
      await later(800);
      if (b.accessId === 'bad') return json(res, 502, { error: 'Tuya said: sign invalid. Check the Access ID, the secret and the region.' });
      tuya = { region: b.region || 'in', accessId: b.accessId, hasSecret: !!b.accessSecret || !!tuya?.hasSecret };
      return ok(res);
    }
    if (p === '/api/home/tuya/sync' && m === 'POST') { await later(4000); return ok(res); }
    if (p.startsWith('/api/home/hue/discover')) { await later(1500); return json(res, 200, { bridges: [{ id: '001788FFFE123456', host: '192.168.1.21', name: 'Hue Bridge - 123456', via: 'mdns' }] }); }
    if (p === '/api/home/hue' && m === 'POST') {
      await later(800);
      if (!String(b.host || '').startsWith('192.168.')) return json(res, 400, { error: 'Home only connects to addresses on your home network' });
      if (!hue.some((x) => x.host === b.host)) return json(res, 409, { error: 'press the round button on the Hue bridge, then try again within 30 seconds' });
      return ok(res);
    }
    if (/^\/api\/home\/hue\/[^/]+\/sync$/.test(p) && m === 'POST') { await later(600); return ok(res); }
    if (p.startsWith('/api/home/hue/') && m === 'DELETE') {
      const id = decodeURIComponent(p.slice('/api/home/hue/'.length));
      hue.splice(0, hue.length, ...hue.filter((x) => x.id !== id));
      devices.splice(0, devices.length, ...devices.filter((d) => d.bridge !== id));
      return ok(res);
    }
    if (p === '/api/home/ha' && m === 'PUT') {
      await later(800);
      if (!b.url) { Object.assign(homeAssistant, { url: '', hasToken: false, connected: false }); devices.splice(0, devices.length, ...devices.filter((d) => d.source !== 'ha')); return ok(res); }
      if (!b.token && !homeAssistant.hasToken) return json(res, 502, { error: 'Home Assistant refused the access token: make a new long-lived token in your profile' });
      Object.assign(homeAssistant, { url: b.url, hasToken: true, connected: true });
      return ok(res);
    }
    if (p === '/api/home/ha/sync' && m === 'POST') { await later(600); return ok(res); }
    if (p === '/api/home/devices' && m === 'POST') {
      if (devices.some((d) => d.id === b.id)) return json(res, 400, { error: 'That device is already there' });
      const kind = ({ dj: 'light', cz: 'plug', kg: 'switch', fs: 'fan', kt: 'ac', pir: 'sensor', mcs: 'sensor' } as Record<string, string>)[b.category] || 'other';
      devices.push({ id: b.id, name: b.name, category: b.category, kind, ip: b.ip, version: b.version, hasKey: true, state: { id: b.id, online: true, on: false, at: new Date().toISOString() } });
      return ok(res);
    }
    let r = /^\/api\/home\/devices\/([^/]+)(\/control)?$/.exec(p);
    if (r) {
      const d = devices.find((x) => x.id === decodeURIComponent(r![1]));
      if (!d) return json(res, 404, { error: 'no such device' });
      if (r[2] && m === 'POST') {
        if (!d.state?.online) return json(res, 502, { error: `${d.name} didn’t answer` });
        const s = d.state;
        if (b.toggle) s.on = !s.on; if (typeof b.on === 'boolean') s.on = b.on;
        // a light: a warmth puts it in white mode, a colour in colour mode; brightness is the colour's V in colour mode
        if (b.mode === 'white' || b.mode === 'colour') { s.mode = b.mode; if (b.mode === 'colour' && s.color) s.brightness = s.color.v; }
        if (typeof b.temp === 'number') { s.temp = b.temp; if (s.light) s.mode = 'white'; }
        if (b.color) { s.color = b.color; if (s.light) s.mode = 'colour'; if (typeof b.brightness !== 'number') s.brightness = b.color.v; }
        if (typeof b.brightness === 'number') { s.brightness = b.brightness; s.on = true; if (s.mode === 'colour' && s.color) s.color = { ...s.color, v: b.brightness }; }
        if (d.readOnly) return json(res, 400, { error: `${d.name} can only be watched, not switched` });
        if (typeof b.position === 'number') { s.position = b.position; s.text = b.position ? 'Open' : 'Closed'; }
        if (typeof b.locked === 'boolean') { s.locked = b.locked; s.text = b.locked ? 'Locked' : 'Unlocked'; }
        if (typeof b.target === 'number') s.target = b.target;
        if (d.kind === 'scene') { delete s.on; s.text = `Last used ${new Date().toTimeString().slice(0, 5)}`; }
        if (d.kind === 'plug') s.power = s.on ? 1480 : 0;
        s.at = new Date().toISOString();
        changed();
        return json(res, 200, s);
      }
      if (m === 'PUT') {
        const { localKey, ...rest } = b;
        Object.assign(d, rest);
        if (localKey) d.hasKey = true;
        return ok(res);
      }
      if (m === 'DELETE') { devices.splice(devices.indexOf(d), 1); return ok(res); }
    }
    if (p === '/api/home/cameras/discover') { await later(1500); return json(res, 200, { cameras: [{ host: '192.168.1.45:8000', device: 'http://192.168.1.45:8000/onvif/device_service', name: 'IPC' }] }); }
    if (p === '/api/home/cameras' && m === 'POST') {
      await later(3000);
      if (!b.password) return json(res, 502, { error: 'The camera said the user name or password is wrong' });
      const id = `c${(n++).toString(16)}mock`;
      cameras.push({ id, name: b.name || 'Camera', model: 'IPC', host: b.host, user: b.user, hasPassword: true, armed: true, ptz: false, snapshot: false, record: 'main',
        live: { codec: 'avc1.640033', width: 640, height: 360 }, main: { codec: 'hvc1.1.6.L150.90', width: 2560, height: 1440 }, motion: { watching: true, motion: false } });
      return ok(res);
    }
    r = /^\/api\/home\/cameras\/([^/]+)(?:\/(arm|ptz|live|snapshot))?$/.exec(p);
    if (r) {
      const c = cameras.find((x) => x.id === decodeURIComponent(r![1]));
      if (!c) return json(res, 404, { error: 'no such camera' });
      if (r[2] === 'arm') { c.armed = !!b.on; changed(); return json(res, 200, { ok: true, armed: c.armed }); }
      if (r[2] === 'ptz') return json(res, 200, { ok: true });
      if (r[2] === 'live' || r[2] === 'snapshot') return json(res, 502, { error: 'The dev mock has no camera picture' });
      if (m === 'PUT') { const { password, ...rest } = b; Object.assign(c, rest); if (password) c.hasPassword = true; return ok(res); }
      if (m === 'DELETE') { cameras.splice(cameras.indexOf(c), 1); clips = clips.filter((k) => k.camera !== c.id); return ok(res); }
    }
    if (p === '/api/home/scenes' && m === 'PUT') { scenes = (b.scenes || []).map((s: any) => ({ ...s, id: s.id || `hs${n++}` })); return ok(res); }
    r = /^\/api\/home\/scenes\/([^/]+)\/run$/.exec(p);
    if (r && m === 'POST') {
      const s = scenes.find((x) => x.id === decodeURIComponent(r![1]));
      if (!s) return json(res, 404, { error: 'no such scene' });
      for (const st of s.steps) { const d = devices.find((x) => x.id === st.device); if (d?.state?.online) Object.assign(d.state, st.set); }
      changed();
      const done = s.steps.filter((st: any) => devices.find((x) => x.id === st.device)?.state?.online).length;
      return json(res, 200, { ok: done === s.steps.length, done, total: s.steps.length, message: done === s.steps.length ? `${s.name}: done` : `${s.name}: ${done} of ${s.steps.length} done` });
    }
    if (p === '/api/home/drive/signin' && m === 'POST') {
      drive.waiting = true; changed();
      setTimeout(() => { drive.waiting = false; drive.signedIn = true; drive.account = 'you@example.com'; drive.on = true; changed(); }, 4000);
      return json(res, 200, { url: 'https://accounts.google.com/o/oauth2/v2/auth?mock=1', opened: true });
    }
    if (p === '/api/home/drive/signout' && m === 'POST') { Object.assign(drive, { signedIn: false, account: '', on: false }); return ok(res); }
    if (p === '/api/home/clips' && m === 'GET') {
      return json(res, 200, { clips: clips.filter((k) => !b.camera || k.camera === b.camera).sort((a, z) => Date.parse(z.start) - Date.parse(a.start)) });
    }
    r = /^\/api\/home\/clips\/([^/]+)\/([^/.]+)(\.mp4)?$/.exec(p);
    if (r) {
      const id = `${decodeURIComponent(r[1])}/${decodeURIComponent(r[2])}`;
      if (m === 'DELETE') { clips = clips.filter((k) => k.id !== id); changed(); return json(res, 200, { ok: true }); }
      return json(res, 404, { error: 'The dev mock has no clip video' });
    }
    return json(res, 404, { error: 'not found' });
  };
}
