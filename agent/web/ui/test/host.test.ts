// SPDX-License-Identifier: GPL-3.0-or-later
// Host wording (src/lib/host.ts): Windows, macOS or Linux from the boot JSON's os, else the user agent.
import { expect, test } from 'vitest';
import { hostOS, hostWords, hotkeyKeys } from '../src/lib/host';

const MAC_UA = 'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15 (KHTML, like Gecko)';
const WIN_UA = 'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0 Edg/130.0';

test('hostOS: the boot JSON wins, the user agent is the fallback', () => {
  expect(hostOS('darwin', WIN_UA)).toBe('darwin');
  expect(hostOS('windows', MAC_UA)).toBe('windows'); // demo mode on a Mac reports windows
  expect(hostOS('linux', MAC_UA)).toBe('linux'); // Linux words itself as Linux
  expect(hostOS('freebsd', MAC_UA)).toBe('windows'); // anything else words itself like Windows
  expect(hostOS('', MAC_UA)).toBe('darwin'); // an older agent or no boot JSON
  expect(hostOS(undefined, WIN_UA)).toBe('windows');
  expect(hostOS(42, '')).toBe('windows');
});

test('hostWords: Mac and Windows wording', () => {
  const m = hostWords('darwin'), w = hostWords('windows');
  expect(m).toMatchObject({ mac: true, osName: 'macOS', here: 'this Mac', Here: 'This Mac', tray: 'menu bar', hello: 'Touch ID', helloShort: 'Touch ID', login: 'Open at Login', mod: '⌘' });
  expect(m.trayIcon).toBe('the Orbithread icon in the menu bar');
  expect(m.lanAsk).toBe('macOS may ask to allow incoming connections');
  expect(m.log).toMatch(/^~\/Library\/Application Support\/Orbit\//);
  expect(w).toMatchObject({ mac: false, osName: 'Windows', here: 'this PC', Here: 'This PC', tray: 'tray', hello: 'Windows Hello', helloShort: 'Hello', login: 'Start with Windows', mod: 'Ctrl' });
  expect(w.trayIcon).toBe('the Orbithread icon in the taskbar tray');
  expect(w.log).toBe('%LOCALAPPDATA%\\Orbit\\orbit.log');
  expect(hostWords('')).toEqual(w);
  // the home-network note on network profiles: Windows only
  expect(w.lanHint).toBe('Works on networks Windows marks Private. If phones on your Wi-Fi can’t connect, set this network to Private in Windows Settings → Network.');
  expect(m.lanHint).toBe('');
  expect([m.win, w.win]).toEqual([false, true]);
});

test('hostWords: Linux names itself, its log and nothing it lacks', () => {
  const l = hostWords('linux');
  expect(l).toMatchObject({ os: 'linux', mac: false, win: false, osName: 'Linux', here: 'this PC', Here: 'This PC', login: 'Start at login', mod: 'Ctrl' });
  expect(l.log).toBe('~/.local/share/orbit/orbit.log');
  expect([l.hello, l.helloShort, l.lanAsk, l.lanHint]).toEqual(['', '', '', '']); // no Hello, no firewall prompt, no network profiles
  expect(JSON.stringify(l)).not.toMatch(/Windows|LOCALAPPDATA|taskbar/);
});

test('hotkeyKeys: the server-named hotkey as keycaps', () => {
  expect(hotkeyKeys('Win+Alt+O')).toEqual(['Win', 'Alt', 'O']);
  expect(hotkeyKeys('⌃⌥O')).toEqual(['⌃', '⌥', 'O']);
  // the quick launcher's presets (PROTOCOL 23.4): a named key stays one keycap
  expect(hotkeyKeys('Alt+Space')).toEqual(['Alt', 'Space']);
  expect(hotkeyKeys('Ctrl+Alt+Space')).toEqual(['Ctrl', 'Alt', 'Space']);
  expect(hotkeyKeys('Win+Shift+K')).toEqual(['Win', 'Shift', 'K']);
  expect(hotkeyKeys('⌥Space')).toEqual(['⌥', 'Space']);
  expect(hotkeyKeys('⇧⌘Space')).toEqual(['⇧', '⌘', 'Space']);
  expect(hotkeyKeys('⌃⌥K')).toEqual(['⌃', '⌥', 'K']);
  expect(hotkeyKeys('⌘ Space')).toEqual(['⌘', 'Space']);
  expect(hotkeyKeys('⌥')).toEqual(['⌥']);
  expect(hotkeyKeys('')).toEqual([]);
  expect(hotkeyKeys(undefined)).toEqual([]);
});
