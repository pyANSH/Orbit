// SPDX-License-Identifier: GPL-3.0-or-later
// Command palette items: device actions with synonyms and delays, shortcuts, contacts, settings.
import { describe, expect, test, vi } from 'vitest';
import { contactQuery, delayHint, devActions, palItems, type PalCtx } from '../src/lib/palette';
import type { Device } from '../src/lib/types';

const SELF = 'self';
const desk: Device = { id: SELF, name: 'Desk PC', kind: 'pc', source: 'self', agent: true, online: true, actions: ['lock', 'sleep', 'shutdown', 'restart', 'logoff', 'screen_off', 'keep_awake_on', 'keep_awake_off'] };
const lap: Device = { id: 'lap', name: 'Laptop', kind: 'laptop', source: 'agent', agent: true, online: true, actions: ['lock', 'sleep', 'shutdown', 'ring', 'screen', 'custom:steam'], customActions: [{ id: 'steam', label: 'Open Steam' }] };
const phone: Device = { id: 'px', name: 'Pixel 8', kind: 'phone', source: 'report', online: true, actions: ['ring', 'sms', 'call'] };

function ctx(over: Partial<PalCtx> = {}): PalCtx {
  return {
    devices: [desk, lap, phone], selfId: SELF, scenes: [{ id: 's1', name: 'Goodnight', steps: [{ deviceId: 'lap', action: 'shutdown' }] }], ringing: {},
    phone: null, contacts: null, settings: [{ label: 'Lock Orbithread', icon: 'lock', words: 'pin hello', run: vi.fn() }],
    act: vi.fn(), openDevice: vi.fn(), runScene: vi.fn(), dial: vi.fn(), ...over,
  };
}

describe('palette', () => {
  test('"lock laptop" ranks the action first and runs it', () => {
    const c = ctx(), items = palItems('lock laptop', c);
    expect(items[0]).toMatchObject({ k: 'Action', label: 'Lock Laptop' });
    items[0].run();
    expect(c.act).toHaveBeenCalledWith(lap, 'lock', {});
  });
  test('this computer is "This PC" or "This Mac" (host.Here), and findable by it', () => {
    expect(palItems('lock desk', ctx())[0].sub).toMatch(/^This PC · /);
    const mac = palItems('lock this mac', ctx({ here: 'This Mac' }));
    expect(mac[0]).toMatchObject({ label: 'Lock Desk PC' });
    expect(mac[0].sub).toMatch(/^This Mac · /);
  });
  test('synonyms: "reboot", "find phone", "turn off desk"', () => {
    expect(palItems('find pixel', ctx())[0].label).toBe('Ring Pixel 8');
    expect(palItems('turn off desk', ctx())[0].label).toBe('Shut down Desk PC');
    expect(palItems('caffeine', ctx())[0].label).toBe('Keep awake Desk PC');
  });
  test('a delay keeps only delayable power actions and passes delaySec', () => {
    const c = ctx(), items = palItems('sleep desk in 30', c);
    expect(items.every((i) => i.k === 'Action')).toBe(true);
    expect(items[0].label).toBe('Sleep Desk PC in 30 min');
    items[0].run();
    expect(c.act).toHaveBeenCalledWith(desk, 'sleep', { delaySec: 1800 });
    expect(palItems('ring pixel in 5', ctx())).toEqual([]);
    expect(delayHint('sleep in 45')).toBe('Runs in 45 min');
    expect(delayHint('sleep in 90')).toBe('Runs in 1 h (the most)');
  });
  test('irreversible actions ask twice (hold)', () => {
    expect(palItems('sign out desk', ctx())[0]).toMatchObject({ label: 'Sign out Desk PC', hold: true });
  });
  test('ring shows as stop while ringing; custom actions by label', () => {
    expect(palItems('stop ringing', ctx({ ringing: { px: Date.now() + 9e9 } }))[0].label).toBe('Stop ringing Pixel 8');
    expect(palItems('steam', ctx())[0].label).toBe('Open Steam Laptop');
  });
  test('remote only with labs.screen', () => {
    expect(devActions(lap, SELF, {}, false)).not.toContain('screen');
    expect(devActions(lap, SELF, {}, true)).toContain('screen');
  });
  test('shortcuts and settings match; nothing typed shows shortcuts', () => {
    const c = ctx();
    expect(palItems('goodnight', c)[0]).toMatchObject({ k: 'Shortcut' });
    expect(palItems('pin', c)[0]).toMatchObject({ k: 'Settings', label: 'Lock Orbithread' });
    expect(palItems('', c).map((i) => i.k)).toEqual(['Shortcut']);
  });
  test('calls: numbers and contacts only when a phone is given (calls module on)', () => {
    expect(palItems('call +91 98450 12345', ctx()).some((i) => i.k === 'Call')).toBe(false);
    const c = ctx({ phone, contacts: { q: 'mom', items: [{ name: 'Mom', starred: true, numbers: [{ number: '+91 1', label: 'mobile' }] }] } });
    const n = palItems('call +91 98450 12345', c)[0];
    expect(n).toMatchObject({ k: 'Call', label: 'Call +91 98450 12345' });
    const m = palItems('call mom', c)[0];
    expect(m).toMatchObject({ k: 'Contact', label: 'Call Mom' });
    m.run();
    expect(c.dial).toHaveBeenCalledWith(phone, '+91 1');
    expect(contactQuery('call mom')).toBe('mom');
    expect(contactQuery('text Priya Sharma')).toBe('Priya Sharma');
  });
  test('unpaired devices offer nothing', () => {
    expect(palItems('lock', ctx({ devices: [{ ...lap, note: 'not paired' }] })).filter((i) => i.k !== 'Settings')).toEqual([]);
  });
});

describe('PC screenshots (PROTOCOL 31)', () => {
  test('"screenshot laptop" grabs another PC with the screen module, never this one', () => {
    const c = ctx(), items = palItems('screenshot laptop', c, true);
    expect(items[0]).toMatchObject({ k: 'Action', label: 'Screenshot Laptop', icon: 'camera' });
    items[0].run();
    expect(c.act).toHaveBeenCalledWith(lap, 'screenshot', {});
    expect(devActions(desk, SELF, {}, true)).not.toContain('screenshot');
    expect(devActions(lap, SELF, {}, false)).not.toContain('screenshot');
    // the screen module alone is enough (no remote module), like the device page's button
    expect(devActions(lap, SELF, {}, false, true)).toContain('screenshot');
    expect(devActions(lap, SELF, {}, false, true)).not.toContain('screen');
    expect(devActions({ ...lap, agent: false, source: 'tailscale' }, SELF, {}, false, true)).not.toContain('screenshot');
    expect(devActions({ ...lap, online: false }, SELF, {}, true)).not.toContain('screenshot');
    expect(devActions(phone, SELF, {}, true)).not.toContain('screenshot');
    expect(palItems('print screen laptop', ctx(), true)[0].label).toBe('Screenshot Laptop');
  });
  test('"latest screenshot" opens the newest one when the agent has it', () => {
    const latestShot = vi.fn(), items = palItems('latest screenshot', ctx({ latestShot }));
    expect(items[0]).toMatchObject({ label: 'Open the latest screenshot', icon: 'image' });
    items[0].run();
    expect(latestShot).toHaveBeenCalled();
    expect(palItems('latest screenshot', ctx()).some((i) => i.id === 'x|latest-shot')).toBe(false);
  });
});

describe('a phone’s recent apps', () => {
  test('typing an app’s name offers “<App> on <Phone>”; nothing typed, no rows', () => {
    const run = vi.fn();
    const c = ctx({ phoneApps: [{ dev: phone, pkg: 'com.google.android.youtube', label: 'YouTube', sub: 'Phone app · in its own window', run }] });
    const it = palItems('youtube', c)[0];
    expect(it).toMatchObject({ k: 'Action', label: 'YouTube on Pixel 8', sub: 'Phone app · in its own window', icon: 'app_window' });
    it.run();
    expect(run).toHaveBeenCalled();
    expect(palItems('', c).some((i) => i.id.startsWith('p|'))).toBe(false);
    expect(palItems('lock laptop', c)[0].label).toBe('Lock Laptop');
  });
});
