// SPDX-License-Identifier: GPL-3.0-or-later
// The Go agent's --demo data (agent/internal/registry/demo.go, server/demo.go) as the mock serves it.
export type Dev = Record<string, any> & { id: string; name: string };

const ago = (ms: number) => new Date(Date.now() - ms).toISOString();
const min = 60000;
// Mock artwork in the same PNG format as media reports.
const ART1 = 'data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mMQ2MjwHwAEYQIKHGiI9gAAAABJRU5ErkJggg==';
const ART2 = 'data:image/png;base64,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';
const PC_ACTS = ['shutdown', 'restart', 'sleep', 'hibernate', 'lock', 'logoff', 'screen_off', 'cancel', 'mute', 'volume_down', 'volume_up', 'play_pause',
  'next', 'previous', 'pause_media', 'ring', 'ring_stop', 'keep_awake_on', 'keep_awake_off', 'volume_set', 'mute_on', 'mute_off', 'screen', 'gaming_on', 'gaming_off'];

export function demo() {
  const selfId = 'a1b2c3d4e5f60718';
  const devices: Dev[] = [
    { id: selfId, name: 'Desk PC', kind: 'pc', os: 'windows', source: 'self', agent: true, online: true, host: '100.64.100.16', dns: 'desk.tail0000aa.ts.net',
      network: { type: 'ethernet', lanIp: '192.168.1.20', tailscaleIp: '100.64.100.16' }, wake: { mac: '20:00:00:00:2B:4C', broadcast: '192.168.1.255' },
      actions: PC_ACTS.filter((a) => a !== 'ring' && a !== 'ring_stop' && a !== 'screen'), volume: { level: 40, muted: false }, keepAwake: false,
      caps: ['power', 'media', 'volume'], primary: 'lock' },
    // this PC's Bluetooth devices: every paired one; ring only where it has an audio output here
    { id: 'acc:bt:F8DF15A1B2C3', name: 'WH-1000XM5', kind: 'headphones', source: 'accessory', parentId: selfId, online: true, connected: true, battery: { level: 70 },
      lastConnected: ago(0), actions: ['ring', 'ring_stop'], caps: ['ring'], primary: 'ring' },
    { id: 'acc:bt:D4F2A07B3C11', name: 'MX Master 3S', kind: 'mouse', source: 'accessory', parentId: selfId, online: true, connected: true, battery: { level: 85 },
      lastConnected: ago(0), actions: [], caps: [] },
    { id: 'acc:bt:3C000000A1F2', name: 'Xbox Wireless Controller', kind: 'controller', source: 'accessory', parentId: selfId, online: false, connected: false,
      lastConnected: ago(26 * 60 * min), actions: [], caps: [] },
    { id: '5e6f7a8b9c0d1e2f', name: 'Laptop', kind: 'laptop', os: 'windows', source: 'agent', look: {form:'gamingLaptop',finish:'black',wallpaper:'w2'}, agent: true, online: true, host: '100.64.100.42',
      battery: { level: 64, charging: true, plugged: true }, network: { type: 'wifi', ssid: 'Home', signal: 82, latencyMs: 18 },
      wake: { mac: 'F4:6B:8C:12:34:56', broadcast: '192.168.1.255' }, actions: [...PC_ACTS, 'wake'], volume: { level: 25, muted: true }, keepAwake: true,
      // its feature switches (GET /api/status "features", PROTOCOL 48.5): Home says "… of … features on" on its tile
      features: { on: ['calls', 'notifications', 'remote', 'phone-screen', 'clipboard', 'clip-history', 'screenshots', 'files', 'find', 'island', 'alerts', 'sync', 'automation', 'calendar', 'notes', 'meetings', 'agents', 'quick-search'],
        off: ['screen', 'sharemouse', 'pc-shots', 'voice', 'dictation', 'claude', 'downloads', 'coding', 'home', 'commands'] },
      media: { app: 'Microsoft Edge', title: 'Lo-fi beats to code to', artist: 'Chillhop Music', state: 'paused', positionMs: 1312000, durationMs: 3600000,
        at: ago(4000), canPrev: true, canNext: true, canSeek: true, art: ART1, output: 'Speakers (Realtek(R) Audio)' } },
    { id: 'acc:bt:B8F6531A2B3C', name: 'JBL Flip 6', kind: 'speaker', source: 'accessory', parentId: '5e6f7a8b9c0d1e2f', online: false, connected: false,
      lastConnected: ago(47 * min), location: { lat: 12.9719, lon: 77.6412, accuracyM: 40, time: ago(47 * min), source: 'disconnect' }, actions: [], caps: [] },
    { id: 'ts:nNAS1CNTRL', name: 'nas', kind: 'server', os: 'linux', source: 'tailscale', online: true, host: '100.64.100.70', dns: 'nas.tail0000aa.ts.net' },
    { id: 'android-3f2a9c71d0e4b5a6', name: 'Pixel 8', kind: 'phone', os: 'android', source: 'report', look: {wallpaper:'w3'}, online: true, host: '100.64.100.5',
      battery: { level: 81 }, network: { type: 'wifi', ssid: 'Home', signal: 90, latencyMs: 34 }, actions: ['ring', 'ring_stop', 'call', 'sms'], updatedAt: ago(40000),
      media: { app: 'YouTube Music', title: 'Hey Jude', artist: 'The Beatles', album: '1', state: 'playing', positionMs: 95000, durationMs: 431000, at: ago(40000),
        canPrev: true, canNext: true, canSeek: true, art: ART2, output: 'Galaxy Buds2 Pro' } },
    { id: 'acc:bt:A0B1C2D3E4F5', name: 'Galaxy Buds2 Pro', kind: 'earbuds', source: 'accessory', parentId: 'android-3f2a9c71d0e4b5a6', online: true, connected: true, battery: { level: 70 }, actions: ['ring', 'ring_stop'] },
    { id: 'acc:bt:E4C1F84A7C9E', name: 'Galaxy Watch6', kind: 'watch', source: 'accessory', parentId: 'android-3f2a9c71d0e4b5a6', online: true, connected: true, battery: { level: 55, charging: true }, actions: [], caps: [] },
    { id: 'acc:bt:5C6D7E8F9A0B', name: 'realme Buds Air', kind: 'earbuds', source: 'accessory', parentId: 'android-3f2a9c71d0e4b5a6', online: false, connected: false,
      lastConnected: ago(138 * min), location: { lat: 12.9352, lon: 77.6245, accuracyM: 18, time: ago(138 * min), source: 'disconnect' } },
    { id: 'android-5d8e2b4a6c1f7093', name: 'Galaxy A55', kind: 'phone', os: 'android', source: 'report', online: true, host: '100.64.100.11', battery: { level: 63 },
      network: { type: 'wifi', ssid: 'Home' }, actions: ['ring', 'ring_stop'], updatedAt: ago(90000) },
    { id: 'android-9b1c4e7f20a35d68', name: 'Pixel', kind: 'phone', os: 'android', source: 'report', online: false, lastSeen: ago(180 * min), battery: { level: 40 },
      network: { type: 'cellular' }, actions: ['ring', 'ring_stop'] },
    { id: 'm:0a1b2c3d', name: 'Old PC', kind: 'pc', source: 'manual', online: false, host: '192.168.1.50', wake: { mac: '1C:00:00:00:22:9F', broadcast: '192.168.1.255' }, actions: ['wake'], lastSeen: ago(26 * 60 * min) },
  ];
  const t = (m: number) => ago(m * min);
  const notifs = [
    { id: 'n1', from: 'android-3f2a9c71d0e4b5a6', fromName: 'Pixel 8', time: t(2), pkg: 'com.whatsapp', app: 'WhatsApp', title: 'Mom', text: 'Dinner at 8?' },
    { id: 'n2', from: 'android-3f2a9c71d0e4b5a6', fromName: 'Pixel 8', time: t(5), pkg: 'com.google.android.calendar', app: 'Calendar', title: 'Standup in 10 min', text: '10:30 – 10:45 · Google Meet' },
    { id: 'n3', from: 'android-3f2a9c71d0e4b5a6', fromName: 'Pixel 8', time: t(9), pkg: 'in.swiggy.android', app: 'Swiggy', title: 'Your order is on the way', text: 'Ravi is 6 mins away with your order from Meghana Foods.' },
    { id: 'n4', from: 'android-3f2a9c71d0e4b5a6', fromName: 'Pixel 8', time: t(12), pkg: 'com.google.android.apps.messaging', app: 'Messages', title: 'Rahul', text: 'Cool, ₹200 each. UPI me later' },
    { id: 'n5', from: 'android-3f2a9c71d0e4b5a6', fromName: 'Pixel 8', time: t(14), pkg: 'com.google.android.apps.messaging', app: 'Messages', title: 'HDFC Bank', text: '482913 is the OTP for your txn of INR 1,249.00 at SWIGGY. Valid for 5 mins.' },
    { id: 'n6', from: 'android-3f2a9c71d0e4b5a6', fromName: 'Pixel 8', time: t(26), pkg: 'com.google.android.gm', app: 'Gmail', title: 'Priya Sharma', text: 'Q4 roadmap review · Attached the deck for tomorrow, have a look before standup?' },
    // from an AI agent through Orbit's MCP server (docs/PROTOCOL.md 40): `from` "x:orbit-mcp", the agent's name as the app
    { id: 'x1', from: 'x:orbit-mcp', fromName: 'Claude Code', time: t(3), app: 'Claude Code', title: 'Tests passed', text: '312 tests green on notes-vault' },
  ];
  const sms = [
    { threadId: '31', address: '+91 99000 54321', name: 'Rahul', messages: [
      { body: 'Cool, ₹200 each. UPI me later', time: t(12), inbound: true }, { body: 'I’m in. Bringing Arjun too', time: t(35), inbound: false },
      { body: 'Bro, football tonight at 9? Booking the turf', time: t(41), inbound: true }] },
    { threadId: '12', address: '+91 98450 12345', name: 'Mom', messages: [{ body: 'Dinner at 8? Making your favourite paneer', time: t(2), inbound: true }] },
  ];
  const contacts = [
    { id: '1', name: 'Mom', starred: true, numbers: [{ number: '+91 98450 12345', label: 'mobile' }] },
    { id: '2', name: 'Dad', starred: true, numbers: [{ number: '+91 98450 67890', label: 'mobile' }] },
    { id: '3', name: 'Rahul Verma', starred: true, numbers: [{ number: '+91 99000 54321', label: 'mobile' }] },
    { id: '4', name: 'Priya Sharma', numbers: [{ number: '+91 98860 11223', label: 'mobile' }, { number: '+91 80 4718 2200', label: 'work' }] },
  ];
  const permNames = ['power', 'media', 'ring', 'wake', 'notify', 'clipboard', 'files', 'telephony', 'location', 'scenes', 'relay', 'screen_view', 'screen_control', 'commands', 'mic', 'listen', 'approve', 'home', 'run_saved', 'heavy_work', 'agent_jobs', 'agent_prompt'];
  const all = (v: string) => Object.fromEntries(permNames.map((p) => [p, ['screen_view', 'screen_control', 'commands', 'mic', 'listen'].includes(p) ? 'ask' : p === 'agent_prompt' ? 'deny' : (p === 'run_saved' || p === 'heavy_work' || p === 'agent_jobs') && v !== 'ask' ? 'deny' : v]));
  const paired = [
    { id: 'android-3f2a9c71d0e4b5a6', name: 'Pixel 8', kind: 'phone', os: 'android', agent: false, perms: { ...all('allow'), relay: 'deny', run_saved: 'allow' }, pairedAt: ago(47 * 864e5), lastSeen: ago(40000) },
    { id: '5e6f7a8b9c0d1e2f', name: 'Laptop', kind: 'laptop', os: 'windows', agent: true, mutual: true, perms: all('allow'), pairedAt: ago(112 * 864e5), lastSeen: ago(4000) },
    { id: 'android-9b1c4e7f20a35d68', name: 'Pixel', kind: 'phone', os: 'android', agent: false, perms: { ...all('allow'), telephony: 'ask', files: 'ask', location: 'deny', relay: 'deny' }, pairedAt: ago(9 * 864e5), lastSeen: ago(3 * 3600e3) },
  ];
  return {
    selfId, devices, notifs, sms, contacts, paired, permNames, there: { ...all('allow'), approve: 'ask', home: 'ask' } as Record<string, string>,
    scenes: [
      { id: 's:9c1d', name: 'Goodnight', icon: 'moon', steps: [{ deviceId: '5e6f7a8b9c0d1e2f', action: 'shutdown', delaySec: 60 }, { deviceId: selfId, action: 'sleep' }] },
      { id: 's:4e2a', name: 'Movie', icon: 'film', steps: [{ deviceId: selfId, action: 'volume_set', value: 60 }, { deviceId: selfId, action: 'keep_awake_on' }] },
    ],
    config: { id: selfId, name: 'Desk PC', kind: 'pc', autostart: true, lanAuto: true, leftHomeNotice: true, bluetooth: { enabled: true }, lan: { enabled: false, port: 17801, networks: [], anyNetwork: false, full: false }, lanPrompt: !!process.env.ORBIT_LAN_PROMPT, labs: { screen: false }, modules: { calls: true, notifications: true, remote: true }, lock: { mode: 'off' },
      island: { media: true, thisPc: true, snoozeUntil: null, snoozedDevices: [], pos: null, hideAfter: 10, callHideAfter: 0, bar: true, reveal: true, popUp: true }, sync: { media: false, dnd: false } } as Record<string, any>,
    // phone ↔ PC media (PROTOCOL 29.3): this PC has VB-CABLE (ORBIT_NO_CABLE=1 shows the install hint) and loopback,
    // and OBS Studio's virtual camera (29.8; ORBIT_NO_OBS=1 shows its hint)
    link: { cable: process.env.ORBIT_NO_CABLE ? '' : 'CABLE Input', loopback: true, webcam: { supported: true, ready: !process.env.ORBIT_NO_OBS, name: 'OBS Virtual Camera',
      ...(process.env.ORBIT_NO_OBS ? { hint: 'Install OBS Studio on Desk PC (free, obsproject.com), then pick “OBS Virtual Camera” as the camera in your call app. OBS doesn’t have to run' } : {}) } },
    // this PC's camera on another PC (29.8): one at a time
    pcCam: { to: '', camera: '' },
    pcCams: [{ id: 'cam-1', name: 'Integrated Webcam' }, { id: 'cam-2', name: 'Logitech BRIO' }],
    links: {} as Record<string, Record<string, { on: boolean; waiting: boolean; since?: string; error?: string; low?: boolean; webcam?: boolean }>>,
    photos: undefined as any[] | undefined, // PROTOCOL 45 (plugin.ts makes them on first use)
    // the mock's camera: config records only (no H.264), so the viewer shows its controls and "Waiting for the picture"
    camera: { codec: 'avc1.42e01f', w: 1280, h: 720, fps: 30, kbps: 2500, encoder: 'c2.android.avc.encoder', hw: true, facing: 'back', torch: false, rotation: 90, torchAvailable: true } as Record<string, any>,
    shots: { on: true, clipboard: true, save: true, folder: 'C:\\Users\\you\\Pictures\\Orbit Screenshots', defaultFolder: 'C:\\Users\\you\\Pictures\\Orbit Screenshots' },
    // PROTOCOL 31: this PC's screenshots → your phones and PCs (status / error per target id), and the latest one received here
    pcShots: { on: false, targets: [] as string[], clipboard: true, folders: ['C:\\Users\\you\\Pictures\\Screenshots'],
      status: {} as Record<string, string>, error: {} as Record<string, string> },
    latestShot: { name: 'Screenshot_20261105-013210.png', path: 'C:\\Users\\you\\Pictures\\Orbit Screenshots\\Screenshot_20261105-013210.png', from: 'Pixel 8', at: new Date(Date.now() - 5 * 60000).toISOString() },
    call: null as any,
    timers: {} as Record<string, ReturnType<typeof setTimeout>>,
  };
}

// First-run setup (docs/ONBOARDING.md 2): GET /api/setup, POST /api/setup/fix/{fix}, POST /api/setup/test.
// Windows by default (ORBIT_MOCK_MAC=1: macOS, ORBIT_MOCK_SETUP=linux: the old welcome, ORBIT_MOCK_SETUP=404: an
// agent without the setup API). The firewall row's fix flips it to ok after a "UAC" second; a pairing code shown
// (POST /api/pair/code, answered by plugin.ts) is "scanned" by the Galaxy S24 4 s later. changed() republishes the
// devices.
type St = ReturnType<typeof demo>;
// Home first (5.1) scenes for screenshots: ORBIT_MOCK_TS=0 (no Tailscale), ORBIT_MOCK_HOME=ask|yes|no, ORBIT_MOCK_PERM=1
// (a missing permission on Windows), or at run time POST /api/mock/scene {ts, home, perm} (plugin.ts).
export const scene = {
  ts: process.env.ORBIT_MOCK_TS !== '0', home: (process.env.ORBIT_MOCK_HOME || 'yes') as 'ask' | 'yes' | 'no', perm: !!process.env.ORBIT_MOCK_PERM,
};
const TAG = '1a2b3c4d5e6f';
export function connections() {
  return {
    tailscale: scene.ts ? { active: true, ip: '100.64.100.16' } : { active: false },
    lan: { active: scene.home === 'yes', on: true, ips: scene.home === 'yes' ? ['192.168.1.20'] : [], port: 17801, network: 'Home', trusted: scene.home === 'yes',
      ...(scene.home === 'ask' ? { ask: true, askTag: TAG } : {}), networks: scene.home === 'yes' ? [{ name: 'Home', current: true }] : [] },
    bt: { active: true, addr: 'AA:BB:CC:DD:EE:00' },
  };
}
export function setupMock(st: St, changed: () => void) {
  const mac = !!process.env.ORBIT_MOCK_MAC, mode = process.env.ORBIT_MOCK_SETUP || '';
  const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));
  const on = { firewall: true, lan: false, autostart: true, screen: false };
  const S24 = { id: 'android-77a0c4e19b2d3f58', name: 'Galaxy S24', ip: '100.64.100.9' };
  const checks = () => [
    ...(scene.ts ? [
      { id: 'tailscale.installed', group: 'tailscale', title: 'Tailscale installed', detail: 'Version 1.88.3', state: 'ok', optional: true },
      { id: 'tailscale.running', group: 'tailscale', title: 'Tailscale running', detail: 'Connected', state: 'ok', optional: true },
      { id: 'tailscale.login', group: 'tailscale', title: 'Signed in to Tailscale', detail: 'alex@example.com · tail0000aa.ts.net', state: 'ok', optional: true },
      { id: 'tailscale.address', group: 'tailscale', title: 'Tailscale address', detail: '100.64.100.16 · desk.tail0000aa.ts.net', state: 'ok', optional: true },
    ] : [
      { id: 'tailscale.installed', group: 'tailscale', title: 'Tailscale installed', detail: 'Optional: lets Orbithread reach your devices away from home', state: 'unknown', optional: true, fix: { id: 'tailscale.install', label: 'Get Tailscale' } },
      { id: 'tailscale.running', group: 'tailscale', title: 'Tailscale running', detail: 'Install Tailscale first', state: 'unknown', optional: true },
      { id: 'tailscale.login', group: 'tailscale', title: 'Signed in to Tailscale', detail: 'Start Tailscale first', state: 'unknown', optional: true },
      { id: 'tailscale.address', group: 'tailscale', title: 'Tailscale address', detail: 'Appears once Tailscale is connected', state: 'unknown', optional: true },
    ]),
    mac
      ? { id: 'firewall', group: 'network', title: 'Firewall lets Orbithread in', detail: on.firewall ? 'Orbithread is allowed' : 'The firewall blocks incoming connections to Orbithread', state: on.firewall ? 'ok' : 'bad',
        fix: { id: on.firewall ? '' : 'firewall.open', label: 'Open Firewall settings' } }
      : { id: 'firewall', group: 'network', title: 'Firewall lets Orbithread in', detail: on.firewall ? 'Inbound rule for TCP 17800 · Private, Tailscale' : 'No inbound rule for Orbithread on TCP 17800', state: on.firewall ? 'ok' : 'bad',
        ...(on.firewall ? {} : { fix: { id: 'firewall.allow', label: 'Allow' } }) },
    { id: 'listen.tailscale', group: 'network', title: 'Orbithread reachable over Tailscale', optional: true, detail: on.firewall ? 'http://100.64.100.16:17800 answers' : 'Answers here, but the firewall may block other devices', state: on.firewall ? 'ok' : 'warn',
      ...(on.firewall ? {} : { fix: { id: 'listen.restart', label: 'Restart listener' } }) },
    scene.home === 'ask'
      ? { id: 'lan', group: 'network', title: 'Home network', detail: 'Is “Home” your home network? Orbithread will work here without Tailscale. Say yes only for your own network.', state: 'warn',
        network: 'Home', fix: { id: `lan.trust.${TAG}`, label: 'Yes' }, no: { id: `lan.nothome.${TAG}`, label: 'Not here' }, optional: scene.ts }
      : scene.home === 'yes'
        ? { id: 'lan', group: 'network', title: 'Home network', network: 'Home', detail: 'Listening on 192.168.1.20:17801', state: 'ok', optional: scene.ts }
        : { id: 'lan', group: 'network', title: 'Home network', detail: 'Not on your home network now. Orbithread works when this PC is on it', state: 'unknown', optional: scene.ts },
    ...(mac ? [
      { id: 'os.accessibility', group: 'permissions', title: 'Accessibility', detail: 'Lock this Mac exactly and control it from your other devices', state: 'ok' },
      { id: 'os.screen', group: 'permissions', title: 'Screen & System Audio Recording', detail: 'View this Mac’s screen and take screenshots', state: on.screen ? 'ok' : 'bad',
        ...(on.screen ? {} : { fix: { id: 'os.screen', label: 'Open Settings' } }) },
    ] : []),
    { id: 'autostart', group: 'permissions', title: mac ? 'Open at Login' : 'Start with Windows', detail: on.autostart ? 'Orbithread starts with the computer' : 'Orbithread only runs once you open it', state: on.autostart ? 'ok' : 'bad',
      ...(on.autostart ? {} : { fix: { id: 'autostart.on', label: 'Turn on' } }) },
    { id: 'phone.paired', group: 'phone', title: 'A phone is paired', detail: st.paired.filter((p) => p.kind === 'phone').map((p) => p.name).join(', ') || 'No phone yet',
      state: st.paired.some((p) => p.kind === 'phone') ? 'ok' : 'bad' },
  ];
  return async (p: string, m: string, _b: unknown): Promise<[number, unknown] | null> => {
    if (p === '/api/pair/code' && m === 'POST' && mode !== '404' && !st.paired.some((x) => x.id === S24.id)) setTimeout(() => {
      if (st.paired.some((x) => x.id === S24.id)) return;
      st.paired.push({ id: S24.id, name: S24.name, kind: 'phone', os: 'android', agent: false, perms: { ...st.paired[0].perms }, pairedAt: new Date().toISOString(), lastSeen: new Date().toISOString() } as St['paired'][number]);
      st.devices.push({ id: S24.id, name: S24.name, kind: 'phone', os: 'android', source: 'report', online: true, host: S24.ip, battery: { level: 66 }, network: { type: 'wifi', ssid: 'Home' }, actions: ['ring', 'ring_stop'], updatedAt: new Date().toISOString() });
      changed();
    }, 4000);
    if (!p.startsWith('/api/setup')) return null;
    if (mode === '404') return [404, { error: 'not found' }];
    if (p === '/api/setup' && m === 'GET') { await sleep(300); return [200, { platform: mode || (mac ? 'darwin' : 'windows'), checks: checks(), away: scene.ts }]; }
    const fx = /^\/api\/setup\/fix\/([^/]+)$/.exec(p);
    if (fx && m === 'POST') {
      const f = decodeURIComponent(fx[1]);
      await sleep(f === 'firewall.allow' ? 1200 : 400);
      if (f === 'firewall.allow' || f === 'listen.restart') on.firewall = true;
      else if (f === 'firewall.open') setTimeout(() => (on.firewall = true), 5000); // the user flips it in System Settings
      else if (f === 'os.screen') setTimeout(() => (on.screen = true), 5000);
      else if (f === 'lan.on') on.lan = true;
      else if (f.startsWith('lan.trust.')) scene.home = 'yes';
      else if (f.startsWith('lan.nothome.')) scene.home = 'no';
      else if (f === 'autostart.on') on.autostart = true;
      else if (!['tailscale.install', 'tailscale.open', 'tailscale.login'].includes(f)) return [200, { ok: false, error: `Unknown fix “${f}”` }];
      return [200, { ok: true, checks: checks() }];
    }
    if (p === '/api/setup/test' && m === 'POST') {
      await sleep(1600);
      const s24 = st.paired.some((x) => x.id === S24.id);
      return [200, { results: [
        { id: 'android-3f2a9c71d0e4b5a6', name: 'Pixel 8', ip: '100.64.100.5', kind: 'phone', paired: true, ok: true, ms: 12, via: 'direct' },
        { id: '5e6f7a8b9c0d1e2f', name: 'Laptop', ip: '100.64.100.42', kind: 'pc', paired: true, ok: true, ms: 84, via: 'relay' },
        { id: 'android-9b1c4e7f20a35d68', name: 'Pixel', ip: '100.64.100.31', kind: 'phone', paired: true, ok: false, error: 'no answer in 3 s' },
        s24 ? { id: S24.id, name: S24.name, ip: S24.ip, kind: 'phone', paired: true, ok: true, ms: 23, via: 'direct' }
          : { name: S24.name, ip: S24.ip, kind: 'phone', paired: false, ok: false, error: 'not reachable' },
      ] }];
    }
    return [405, { error: 'method not allowed' }];
  };
}

// a real QR for screenshots (an example pairing link, no secrets)
export const MOCK_QR = 'data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAUAAAAFAAQMAAAD3XjfpAAAABlBMVEX///8AAABVwtN+AAADDklEQVR42uyazW3sMAyER9BBR5XgUtSZ7O1MpagEH3UQPA8k5Y2TlwqYFYwgwH6+EPwZjozP+ZzP+dtnJ8keBvYBYHsNAJnxLBMlym/0CFYAqYchSE3kQOGJmdvMLZ4Aiksw8Uq9Jh7yDzlyAyQ2ChaenkFsFxAob0hgyGap4RrcqeHBRpLILbJFegYBpG7Vz4EKlAkgtwn8UjNOQGt7Nb2fs8T3839/dALeuETICkISIZIT5ddB5wKsSUcceQH70GhJAzgxAQnP6RJEImW+bRc2a/YCRjagILdHUngC97GRPLAdiSRfkhEy2EnpeSCbR7ACQdge2HdRc5mUKUdkAuWbiHME6nx7jY0DEFGjopUneCLaGw7BINRqe7uyDZIRsFKAT3Af22WCXeqAVgFW+o3kBDyCFRsHgs63Q5MCspmtOrBNxR+o1U/t9KsBtDs2bQIzN4/gPrZDIrQdMDmjv0QS2vm+ZY8jkB0qWoOZEKrgpNtZhB6z0BP43lGOFSqVrvKwAfKSV5B6TLeSjCeszauMpUdQFnFgHxA5M2xNISksAVnRXILW8GTQmeek8019F7EfkNsfB+UR3UO+2CtQ5uqMBSiPdc8VqDVzPf4SAE9YGj3C4wkMtsLp4mpqD+pGmcAV49UjqM6jKJ6abnEftS1SkYfucQXq/maL3AXI7qq/0xa5r1JwBSKRWgRVyyKYOyOPjYRMj6CkAzay6xt9J2+NKyBIl6COONpK89L7s7W8GTJz8wmi3rqn2s2Zec3xNNe1eASt4QHiUxyJrwG1ooCfg90baAqOCvJ9UwgUvUKjRxBATSrfxJrpYQCWCLyNSI9gWKW/1rkLKLbGyHjXBPEI1lu+SUasOyT9XZd2zuwSvHHbVHqF1f3y1ks8n5gb0O6G3+7MZfcKyIw/VlJXYAWQuoUnWClMbXvksptdgmnp1sAl4jjx5Ukh0zFovguwq2Cndbs16PyCqltJHu+i1zuV9uiPrkAAqWN5D/e3XBoh3p/4+APv73vWt1yv932hhednf3QCfs7nfI6v828A5XiBdPGrrXkAAAAASUVORK5CYII=';
