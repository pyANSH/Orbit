// SPDX-License-Identifier: GPL-3.0-or-later
// Dev-only: what the Orbit board (Board.svelte) needs from the mock agent to be designed in every
// state. Smart triggers (GET/PUT /api/rules, GET /api/rules/log) with a few runs and one coming up on this PC, and
// device scenes for screenshots: ORBIT_MOCK_DEVICES=solo|many|30|offline|long|rtl|low|home at start (home with ORBIT_MOCK_QUIET=1: nothing waiting, no notifications), or at run time
// POST /api/mock/devices {scene} ("default" puts the demo's own devices back). Never built.
import type { Dev } from './demo.ts';

type St = { selfId: string; devices: Dev[] };
const min = 60e3;
const iso = (msAgo: number) => new Date(Date.now() - msAgo).toISOString();

const phone = (id: string, name: string, level: number, extra: Record<string, unknown> = {}): Dev => ({
  id, name, kind: 'phone', os: 'android', source: 'report', online: true, host: '100.64.100.5', battery: { level },
  network: { type: 'wifi', ssid: 'Home', signal: 80 }, actions: ['ring', 'ring_stop'], updatedAt: iso(40000), ...extra,
});
const pc = (id: string, name: string, kind = 'pc', extra: Record<string, unknown> = {}): Dev => ({
  id, name, kind, os: 'windows', source: 'agent', agent: true, online: true, host: '100.64.100.42', network: { type: 'wifi', ssid: 'Home', signal: 82 },
  actions: ['lock', 'sleep', 'shutdown', 'restart', 'cancel'], caps: ['power', 'media', 'volume', 'send'], primary: 'lock', ...extra,
});
const acc = (id: string, name: string, kind: string, parentId: string, level?: number, extra: Record<string, unknown> = {}): Dev => ({
  id, name, kind, source: 'accessory', parentId, online: true, connected: true, ...(level == null ? {} : { battery: { level } }), actions: [], ...extra,
});

/** The device lists of each scene, made from the demo's own (so this PC stays what the rest of the mock expects). */
export function deviceScene(name: string, base: Dev[], selfId: string): Dev[] | null {
  const self = base.find((d) => d.id === selfId)!;
  if (name === 'default') return base;
  if (name === 'solo') return [self];
  if (name === 'one') return [self, base.find((d) => d.name === 'Pixel 8')!];
  if (name === 'offline') {
    return base.map((d) => (d.id === selfId || d.source === 'tailscale' ? d
      : { ...d, online: false, connected: false, media: undefined, lastSeen: d.lastSeen || iso((d.parentId ? 50 : 35) * min), location: undefined }));
  }
  if (name === 'low') {
    return base.map((d) => (d.name === 'Galaxy A55' ? { ...d, battery: { level: 9 } } : d.name === 'Galaxy Buds2 Pro' ? { ...d, battery: { level: 14 } } : d));
  }
  if (name === 'rtl') return base.map(d => d.name==='Laptop' ? {...d,name:'حاسوب العمل 42 – أحمد'} : d);
  if (name === 'home') { // a Mac laptop with a phone in reach, a laptop that is off, and accessories with no battery level
    const kinds = [['Mouse','mouse'],['Keyboard','keyboard'],['Travel keyboard','keyboard'],['Headphones','headphones'],['Earbuds','earbuds']];
    return [
      { ...self, name: 'MacBook Air', kind: 'laptop', os: 'darwin', battery: { level: 53, charging: true, plugged: true }, look: { wallpaper: 'w1' }, media: { app: 'Music', title: 'World Map', artist: 'Lorien Testard', state: 'paused', positionMs: 40000, durationMs: 180000, canPrev: true, canNext: true } },
      phone('ios-0000000000000001', 'iPhone', 80, { os: 'ios', caps: ['ring', 'send'], primary: 'ring',
        battery: { level: 80, charging: true, plugged: true }, look: { wallpaper: 'w1' }, ios: { foreground: true, find: true, cameraEnabled: true, camera: 'ask', microphone: 'allowed', notifications: 'allowed', push: 'unavailable' } }),
      { ...pc('c'.repeat(16), 'Travel laptop', 'laptop'), battery: { level: 75 }, look: { wallpaper: 'w1' }, actions: ['lock','sleep','screen_off','keep_awake_on','shutdown','restart'] },
      ...kinds.map(([n, k], i) => acc('acc:bt:BB000000000' + i, n, k, selfId, undefined, i < 2 ? {} : { online: false, connected: false, lastConnected: iso(12 * min) })),
    ];
  }
  if (name === '30') return [self,...Array.from({length:29},(_,i)=>pc((i+1).toString(16).padStart(16,'c'),'Computer '+(i+1)))];
  if (name === 'long') {
    const names: Record<string, string> = {
      'Desk PC': 'DESKTOP-7QK2M4L-ALEXANDER-WORKSTATION', 'Pixel 8': 'Alexander’s Pixel 8 Pro (work profile, do not reset)', Laptop: 'Lenovo ThinkPad X1 Carbon Gen 12 of the Design Team',
      'Galaxy Buds2 Pro': 'Samsung Galaxy Buds2 Pro Bora Purple Special Edition', 'WH-1000XM5': 'Sony WH-1000XM5 Wireless Noise Cancelling', 'Galaxy A55': 'Großmutters-Telefon-Wohnzimmer-Ladestation',
      'Old PC': 'Supercalifragilisticexpialidocious-Mediaserver-Basement', 'MX Master 3S': 'Logitech MX Master 3S for Business Graphite',
    };
    return base.map((d) => (names[d.name] ? { ...d, name: names[d.name] } : d));
  }
  if (name === 'many') {
    const p = (n: number) => `android-${String(n).padStart(16, '0')}`, c = (n: number) => `${String(n).padStart(16, 'c')}`;
    return [
      ...base,
      phone(p(1), 'iPad Air', 92, { kind: 'tablet', os: 'ios' }), phone(p(2), 'Pixel 9 Pro', 47), phone(p(3), 'Nothing Phone', 28), phone(p(4), 'Work iPhone', 73, { os: 'ios', online: false,
        ios: { foreground: false, find: true, cameraEnabled: false, camera: 'denied', microphone: 'ask', notifications: 'denied', push: 'off' } }),
      acc('acc:bt:AA0000000001', 'AirPods Pro', 'earbuds', p(4), 60), acc('acc:bt:AA0000000002', 'Pixel Watch 3', 'watch', p(2), 38), acc('acc:bt:AA0000000003', 'Ear (a)', 'earbuds', p(3), 82),
      pc(c(1), 'Studio Mac', 'pc', { os: 'darwin' }), pc(c(2), 'Media Server', 'server', { os: 'linux' }), pc(c(3), 'Work Laptop', 'laptop', { battery: { level: 34 } }), pc(c(4), 'Living Room PC'),
      acc('acc:bt:AA0000000004', 'Keychron K3', 'keyboard', c(1)), acc('acc:bt:AA0000000005', 'Magic Trackpad', 'mouse', c(1), 45),
      { ...pc(c(5), 'Garage PC'), online: false, lastSeen: iso(3 * 24 * 60 * min), wake: { mac: '1C:00:00:00:22:AA', broadcast: '192.168.1.255' }, actions: ['wake'] },
      { ...phone(p(5), 'Old Moto', 12), online: false, lastSeen: iso(9 * 60 * min) },
    ];
  }
  return null;
}

export function homePageMock(st: St, changed: () => void) {
  const base = st.devices;
  const start = process.env.ORBIT_MOCK_DEVICES ? deviceScene(process.env.ORBIT_MOCK_DEVICES, base, st.selfId) : null;
  if (start) st.devices = start;
  const lap = '5e6f7a8b9c0d1e2f', pixel = 'android-3f2a9c71d0e4b5a6';
  let rules: any[] = [
    { id: 'r:night', name: 'Goodnight', enabled: true, trigger: { type: 'time', at: '23:30' }, conditions: [], actions: [{ type: 'device', deviceId: lap, action: 'shutdown', delaySec: 60 }, { type: 'pause_media' }] },
    { id: 'r:leave', name: 'Lock when I leave', enabled: true, trigger: { type: 'leave_home', device: pixel }, conditions: [], actions: [{ type: 'device', deviceId: st.selfId, action: 'lock' }] },
    { id: 'r:buds', name: 'Buds on, music on', enabled: true, trigger: { type: 'accessory_connected', device: 'acc:bt:A0B1C2D3E4F5' }, conditions: [], actions: [{ type: 'island_alert', text: 'Buds connected' }] },
  ];
  // ORBIT_MOCK_RULES=none: no smart trigger yet; =failed: the last run didn't finish
  let none = process.env.ORBIT_MOCK_RULES === 'none' || process.env.ORBIT_MOCK_DEVICES === 'solo';
  const failed = process.env.ORBIT_MOCK_RULES === 'failed';
  const t0 = Date.now(), nextAt = new Date(t0 + 42 * min).toISOString();
  const runs = () => (none ? [] : [
    { time: new Date(t0 - 6 * min).toISOString(), ruleId: 'r:buds', name: 'Buds on, music on', trigger: 'Galaxy Buds2 Pro connected', ok: !failed, message: failed ? "Laptop didn't answer" : '' },
    { time: new Date(t0 - 95 * min).toISOString(), ruleId: 'r:leave', name: 'Lock when I leave', trigger: 'Pixel 8 left home', ok: true, message: '' },
    { time: new Date(t0 - 11 * 60 * min).toISOString(), ruleId: 'r:night', name: 'Goodnight', trigger: "It's 23:30", ok: true, message: '' },
  ]);
  return {
    /** What this PC's own row adds: the routine coming up (PROTOCOL 26.6). */
    self: () => (none ? {} : { upcoming: [{ rule: 'r:night', name: 'Goodnight', what: 'Laptop shuts down', at: nextAt }] }),
    route(p: string, m: string, b: any): unknown {
      if (p === '/api/rules' && m === 'GET') return { rules: none ? [] : rules };
      if (p === '/api/rules' && m === 'PUT') { rules = Array.isArray(b?.rules) ? b.rules.map((r: any, i: number) => ({ ...r, id: r.id || `r:${Date.now().toString(16)}${i}` })) : rules; return { rules }; }
      if (p === '/api/rules/log') return { runs: runs() };
      if (p === '/api/mock/devices' && m === 'POST') {
        const next = deviceScene(String(b?.scene || 'default'), base, st.selfId);
        if (!next) return { error: 'unknown scene' };
        st.devices = next;
        none = b.scene === 'solo'; // a first run has no routine yet
        changed();
        return { ok: true, devices: next.length };
      }
      return undefined;
    },
  };
}
