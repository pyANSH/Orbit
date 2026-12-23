// SPDX-License-Identifier: GPL-3.0-or-later
// The computer the dashboard runs on: Windows (WebView2 window from the tray), macOS (WKWebView window / menu-bar
// popover) or Linux (a browser window). The agent puts its OS in the boot JSON ("os" = Go's GOOS, "windows" in demo
// mode, PROTOCOL 19.4); a page without one (an older agent, or no boot JSON at all) guesses from the user agent.
// Only self references and OS-specific mentions change — other computers stay "PCs". Pure; the live value is `host`
// in session.svelte.ts.

export interface Host {
  os: 'darwin' | 'windows' | 'linux';
  mac: boolean;
  win: boolean; // Windows: its own features (the island, pop-out windows, key capture) are Windows-only off the Mac
  osName: string; // "macOS" / "Windows" / "Linux"
  here: string; // "this Mac" / "this PC"
  Here: string; // "This Mac" / "This PC"
  tray: string; // where Orbit's icon lives: "menu bar" / "tray"
  trayIcon: string; // "the Orbit icon in the menu bar" / "the Orbit icon in the taskbar tray"
  hello: string; // the biometric unlock: "Touch ID" / "Windows Hello" ("" on Linux: none, the PIN only)
  helloShort: string; // "Touch ID" / "Hello"
  mod: string; // the shortcut modifier shown for ⌘K / Ctrl+K (App accepts both)
  login: string; // the autostart switch: "Open at Login" / "Start with Windows" / "Start at login"
  lanAsk: string; // what the OS does when the home-network listener starts (V3-API 5, lanPrompt; "" = nothing asks)
  lanHint: string; // the home-network row's note on network profiles ("" on a Mac and Linux: no profiles to set)
  log: string; // where orbit.log lives (platform DataDir)
}

// hostOS: the boot JSON's os when present, else a user-agent guess (WKWebView says "Macintosh").
export function hostOS(bootOs: unknown, ua = ''): Host['os'] {
  if (bootOs === 'darwin' || bootOs === 'linux') return bootOs;
  if (typeof bootOs === 'string' && bootOs) return 'windows';
  return /Macintosh|Mac OS X/.test(ua) ? 'darwin' : 'windows';
}

export function hostWords(os: string): Host {
  if (os === 'linux') {
    return {
      os: 'linux', mac: false, win: false, osName: 'Linux', here: 'this PC', Here: 'This PC', tray: 'tray',
      trayIcon: 'the Orbithread icon in the tray', hello: '', helloShort: '', mod: 'Ctrl',
      login: 'Start at login', lanAsk: '', lanHint: '',
      log: '~/.local/share/orbit/orbit.log', // $XDG_DATA_HOME/orbit when that is set
    };
  }
  return os === 'darwin'
    ? {
        os: 'darwin', mac: true, win: false, osName: 'macOS', here: 'this Mac', Here: 'This Mac', tray: 'menu bar',
        trayIcon: 'the Orbithread icon in the menu bar', hello: 'Touch ID', helloShort: 'Touch ID', mod: '⌘',
        login: 'Open at Login', lanAsk: 'macOS may ask to allow incoming connections', lanHint: '',
        log: '~/Library/Application Support/Orbit/data/orbit.log',
      }
    : {
        os: 'windows', mac: false, win: true, osName: 'Windows', here: 'this PC', Here: 'This PC', tray: 'tray',
        trayIcon: 'the Orbithread icon in the taskbar tray', hello: 'Windows Hello', helloShort: 'Hello', mod: 'Ctrl',
        login: 'Start with Windows', lanAsk: 'Windows will ask for permission once',
        // the firewall rule is private + domain only (PROTOCOL 20.1)
        lanHint: 'Works on networks Windows marks Private. If phones on your Wi-Fi can’t connect, set this network to Private in Windows Settings → Network.',
        log: '%LOCALAPPDATA%\\Orbit\\orbit.log',
      };
}

// hotkeyKeys: a global hotkey from GET /api/app/shell as keycaps — Windows names join with "+" ("Win+Alt+O",
// "Ctrl+Alt+Space"); macOS names are the modifier symbols then the key ("⌃⌥O", "⌥Space", "⇧⌘Space").
const MAC_MODS = '⌃⌥⇧⌘';
export function hotkeyKeys(s: unknown): string[] {
  if (typeof s !== 'string' || !s.trim()) return [];
  if (s.includes('+')) return s.split('+').map((k) => k.trim()).filter(Boolean);
  const chars = Array.from(s.replace(/\s/g, ''));
  let i = 0;
  while (i < chars.length && MAC_MODS.includes(chars[i])) i++;
  const key = chars.slice(i).join('');
  return [...chars.slice(0, i), ...(key ? [key] : [])];
}
