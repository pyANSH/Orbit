// SPDX-License-Identifier: GPL-3.0-or-later
// Settings categories, deep links and search (lib/settings.ts).
import { describe, expect, test } from 'vitest';
import { readFileSync } from 'node:fs';
import * as settings from '../src/lib/settings';
import { CATS, DEFAULT_CAT, GROUPS, MAC_ONLY, RENAMED, WIN_ONLY, catOf, catOff, featurePage, groupLabel, hereOf, homeOf, labelled, lanPCCode, pageMarks, placeOf, reflowText, searchPages, searchSettings, sectionGone,
  settingsItems, trustedWith, withoutNetwork, type SettingsHost, type SettingsItem } from '../src/lib/settings';
import { featuresPage, sidebar } from '../src/lib/featuregroups';

const win = settingsItems({ mac: false, Here: 'This PC', login: 'Start with Windows', hello: 'Windows Hello' });
const mac = settingsItems({ mac: true, Here: 'This Mac', login: 'Open at Login', hello: 'Touch ID' });
const found = (q: string, items = win) => searchSettings(q, items).map((h) => [h.cat.id, h.items.map((i) => i.label)]);

describe('categories', () => {
  test('every category sits in a known group, every item in a known category', () => {
    const groups = new Set(GROUPS.map((g) => g.id)), cats = new Set(CATS.map((c) => c.id));
    expect(CATS.every((c) => groups.has(c.group))).toBe(true);
    expect(win.every((i) => cats.has(i.cat))).toBe(true);
    expect(cats.size).toBe(CATS.length);
  });
});

// The sidebar: Features, Devices, This PC (This Mac), More for a section that still has rows of its own, About.
describe('the sidebar', () => {
  const H = { mac: false, Here: 'This PC', login: 'Start with Windows', hello: 'Windows Hello', os: 'windows' };
  const M = { mac: true, Here: 'This Mac', login: 'Open at Login', hello: 'Touch ID', os: 'darwin' };
  const L = { mac: false, Here: 'This PC', login: 'Start at login', hello: '', os: 'linux' };
  // what each group lists on a computer, in order (a section whose rows all moved to feature pages isn't listed)
  const sidebar = (h: typeof H) => {
    const items = settingsItems(h), here = hereOf(h);
    return GROUPS.map((g) => [groupLabel(g.id, h), CATS.filter((c) => c.group === g.id && !sectionGone(c.id, items, here)).map((c) => c.label)])
      .filter(([, cs]) => cs.length);
  };
  test('Windows: four groups and About, no More', () => {
    expect(sidebar(H)).toEqual([
      ['', ['Features']],
      ['Devices', ['Add a phone or PC', 'Paired devices', 'Connections', 'Processing device']],
      ['This PC', ['General', 'Appearance', 'Glass shell', 'Privacy mode', 'Permissions', 'Miscellaneous', 'Keyboard shortcuts', 'Settings file']],
      ['', ['About']],
    ]);
  });
  test('a Mac says This Mac', () => {
    expect(sidebar(M)[2]).toEqual(['This Mac', ['General', 'Appearance', 'Privacy mode', 'Permissions', 'Miscellaneous', 'Keyboard shortcuts', 'Settings file']]);
    expect(sidebar(M).map(([g]) => g)).not.toContain('More');
  });
  test('Linux: the island’s section still has rows there, so More holds it', () => {
    const more = sidebar(L).find(([g]) => g === 'More');
    expect(more?.[1]).toContain('Island');
  });
  test('Settings opens on Features', () => {
    expect(DEFAULT_CAT).toBe('features');
  });
  test('old deep links still open the right page', () => {
    const items = settingsItems(H), here = hereOf(H);
    expect(placeOf('modules', items, here)).toEqual({ page: 'features', anchor: '' });
    expect(placeOf('island', items, here)).toEqual({ page: 'feature:island', anchor: '' });
    expect(placeOf('i-hide', items, here)).toEqual({ page: 'feature:island', anchor: '' }); // its row went: the feature's page
    expect(placeOf('i-rest', items, here)).toEqual({ page: 'feature:island', anchor: 'i-rest' });
    expect(placeOf('features', items, here)).toEqual({ page: 'features', anchor: '' });
    expect(placeOf('feature-notes', items, here)).toEqual({ page: 'features', anchor: 'feature-notes' });
    expect(placeOf('perms', items, here)).toEqual({ page: 'perms', anchor: '' });
    expect(placeOf('c-lan', items, here)).toEqual({ page: 'conn', anchor: 'c-lan' });
  });
});

describe('deep links', () => {
  test('the links other screens use still open the right category', () => {
    // QuickSteps, Home, the palette, the island menu ("settings:island"), the launcher ("settings:pair")
    const at = (to: string) => { const p = placeOf(to, win, hereOf(HOSTS[0][1])); return p.anchor ? `${p.page}#${p.anchor}` : p.page; };
    for (const [to, want] of [['pair', 'pair'], ['paired', 'paired'], ['perms', 'perms'], ['modules', 'features'], ['lock', 'perms#lock'], ['lock-orbit', ''],
      ['labs', 'feature:agents'], ['island', 'feature:island'], ['dev', 'features'], ['pc', 'general#pc'], ['quick', 'feature:quick-search#quick'], ['look', 'look'],
      ['dnd', 'misc#dnd'], ['dnd-apps', 'misc#dnd'], ['y-dnd', 'misc#dnd'], ['clips', 'feature:files'], ['shots', 'feature:files'], ['pcshots', 'feature:files'], ['conn', 'conn'], ['about', 'about'],
      ['notes', 'feature:notes'], ['popups', 'features#feature-notifications'], ['popups-inorbit', 'features#feature-notifications'], ['popups-quiet', 'misc#popups-quiet'],
      ['i-media', 'feature:island#i-media'], ['i-meet', 'feature:automation#i-meet'], ['labs-iospush', 'feature:agents'], ['m-calls', 'features#feature-calls']]) expect(at(to), to).toBe(want);
  });
  test('rows that moved still open where they live now', () => {
    const at = (to: string) => { const p = placeOf(to, win, hereOf(HOSTS[0][1])); return p.anchor ? `${p.page}#${p.anchor}` : p.page; };
    for (const [to, want] of [['i-share', 'privacy#i-share'], ['i-answers', 'feature:agents#i-answers'], ['n-ai', 'feature:agents#n-ai'], ['n-gaming', 'feature:agents#n-gaming'],
      ['n-quiet', 'misc#popups-quiet'], ['n-pause', 'misc#popups-pause'], ['screen-view', 'feature:screen'], ['m-remote', 'feature:screen'], ['share-clip', 'feature:screen'],
      ['phone-control', 'feature:screen#share-arrange'], ['saver', 'feature:coding'], ['advanced', 'file'], ['c-full', 'conn#c-lan']]) expect(at(to), to).toBe(want);
    // each alias leads somewhere, and none shadows a row that is still there
    for (const a of Object.keys(RENAMED)) { expect(at(a), a).not.toBe(''); expect(win.some((i) => i.anchor === a), a).toBe(false); }
  });
  test('the new rows', () => {
    for (const [to, cat] of [['privacy', 'privacy'], ['privacy-mode', 'privacy'], ['privacy-auto', 'privacy'], ['pause', 'features'],
      ['screen', 'screen'], ['screen-admin', 'screen'], ['ai', 'ai']]) expect(catOf(to, win), to).toBe(cat);
  });
  test('every row anchor is unique to one category', () => {
    const by = new Map<string, string>();
    for (const i of win) if (i.anchor) { expect(by.get(i.anchor) ?? i.cat, i.anchor).toBe(i.cat); by.set(i.anchor, i.cat); }
  });
  test('nothing for an unknown or empty link', () => {
    expect(catOf('', win)).toBe('');
    expect(catOf('nope', win)).toBe('');
  });
});

describe('search', () => {
  test('finds a setting by its keywords and names its category', () => {
    expect(found('dark')).toEqual([['look', ['Theme']]]);
    expect(found('pin')).toEqual([['perms', ['Lock Orbithread']]]);
    expect(found('localhost')).toEqual([]);
    expect(found('downloads')).toEqual([['clips', ['Save files to']]]); // the watcher is always on
    expect(found('zoom')).toEqual([['privacy', ['Turn on while I share my screen']]]);
    expect(found('admin')).toEqual([['screen', ['Admin mode']]]);
  });
  test('Privacy mode, Pause Orbithread and the island in screen shares', () => {
    const anchors = (q: string) => searchSettings(q, win).flatMap((h) => h.items.map((i) => i.anchor));
    expect(anchors('privacy mode')).toEqual(expect.arrayContaining(['privacy-mode']));
    expect(anchors('pause orbithread')).toEqual(['pause']);
    expect(anchors('island screen share')).toEqual(['i-share']);
  });
  test('every word has to match the start of a word', () => {
    expect(found('scr rec')).toEqual([['perms', ['Permissions']], ['clips', ['Save files to']], ['integrations', ['Meeting screenshots']]]);
    expect(found('ark')).toEqual([]);
  });
  test('a category name lists what is in it', () => {
    expect(found('appearance')).toEqual([['look', ['Theme', 'Colour', 'Customise board']]]);
  });
  test('words follow the host', () => {
    expect(found('touch')).toEqual([]);
    expect(found('touch', mac)).toEqual([['perms', ['Lock Orbithread']]]);
    expect(found('open at login', mac)).toEqual([['general', ['Open at Login']]]);
  });
  test('case, apostrophes and blanks', () => {
    expect(found('  ')).toEqual([]);
    expect(found('WHAT LEAVES')).toEqual([['about', ['Privacy']]]);
  });
});

describe('notifications from other devices (PROTOCOL 33)', () => {
  const anchors = (q: string) => searchSettings(q, win).flatMap((h) => h.items.map((i) => i.anchor));
  test('its one switch is found by the words people use; sync codes have no row (no PC setting: the phone decides)', () => {
    expect(anchors('notifications')).toContain('feature-notifications');
    expect(anchors('one-time code')).not.toContain('clip-codes');
    expect(anchors('in orbit only')).toEqual([]); // only in the settings file now
  });
});

describe('trusted home networks', () => {
  test('"Trust this network" adds it once and drops pre-4.9 adapter names', () => {
    const home = 'Home · gw 3c:84:6a:12:34:56 · 192.168.1.0/24';
    expect(trustedWith(['en0', 'Office', 'wlan0'], home, ['en0', 'wlan0'])).toEqual(['Office', home]);
    expect(trustedWith([home], home, undefined)).toEqual([home]);
    expect(trustedWith(undefined, 'Home', [])).toEqual(['Home']);
  });
});

describe('licence text', () => {
  test('hard-wrapped lines become paragraphs; headings, list items and paragraphs stay apart', () => {
    const notices = '# Third-party notices\n\nOrbit is licensed under GPL-3.0-or-later. The ones that need a\nnotice of their own are at the end.\n\n## Go\n\nLicense: BSD-3-Clause\n\n```\nCopyright 2009 The Go Authors.\n\n   * Redistributions of source code must retain the above copyright\nnotice, this list of conditions.\n   * Neither the name\n```\n';
    expect(reflowText(notices)).toBe('# Third-party notices\n\nOrbit is licensed under GPL-3.0-or-later. The ones that need a notice of their own are at the end.\n\n## Go\n\nLicense: BSD-3-Clause\n\nCopyright 2009 The Go Authors.\n\n   * Redistributions of source code must retain the above copyright notice, this list of conditions.\n   * Neither the name');
    const gpl = '                    GNU GENERAL PUBLIC LICENSE\n                       Version 3, 29 June 2007\n\n  0. Definitions.\n\n    a) The work must carry prominent notices stating that you modified\n    it, and giving a relevant date.\n    b) The work must';
    expect(reflowText(gpl)).toBe('GNU GENERAL PUBLIC LICENSE Version 3, 29 June 2007\n\n  0. Definitions.\n\n    a) The work must carry prominent notices stating that you modified it, and giving a relevant date.\n    b) The work must');
  });
  test('the real notices keep every word', () => {
    const words = (t: string) => t.replace(/```/g, '').split(/\s+/).filter(Boolean);
    for (const f of ['../../../internal/notices/THIRD_PARTY_NOTICES.md', '../../../internal/notices/LICENSE']) {
      const t = readFileSync(new URL(f, import.meta.url), 'utf8');
      expect(words(reflowText(t))).toEqual(words(t));
    }
  });
});

describe('several home networks', () => {
  const home = 'gw 3c:84:6a:12:34:56 · 192.168.1.0/24', flat = 'gw 02:00:5e:00:00:01 · 10.0.0.0/24';
  test('remove takes the network and its label, and leaves no empty label map', () => {
    expect(withoutNetwork([home, flat], { [home]: 'Home', [flat]: 'Flat' }, flat)).toEqual({ networks: [home], labels: { [home]: 'Home' } });
    expect(withoutNetwork([home], { [home]: 'Home' }, home)).toEqual({ networks: [], labels: undefined });
    expect(withoutNetwork(undefined, undefined, home)).toEqual({ networks: [], labels: undefined });
  });
  test('rename sets, trims, caps and clears a label', () => {
    expect(labelled(undefined, home, '  Home  ')).toEqual({ [home]: 'Home' });
    expect(labelled({ [home]: 'Home' }, home, '')).toBeUndefined();
    expect(labelled({ [home]: 'Home' }, flat, 'x'.repeat(60))).toEqual({ [home]: 'Home', [flat]: 'x'.repeat(40) });
  });
});

describe('PC pairing code for the home network', () => {
  test('16 Crockford characters, typed loosely', () => {
    expect(lanPCCode('abcd-efgh-jkmn-pqrs')).toBe('ABCDEFGHJKMNPQRS');
    expect(lanPCCode('ABCD EFGH OOII LLLL')).toBe('ABCDEFGH00111111');
    expect(lanPCCode('ABCD-EFGH')).toBe('');
    expect(lanPCCode('ABCD-EFGH-JKMN-PQRU')).toBe('');
  });
});

// ---- nothing out of reach (the island's look was hidden in 5.1 by a list of rows "left out"; this guards it) ----
// On each computer, with every feature on: every setting of the index is on exactly one page, a page the sidebar or
// the Features list opens; that page doesn't hide it (pageMarks: the only thing Settings hides rows with); search
// finds it by its own name, on that page; and a link to it opens that page at the row. Nothing here names a category,
// so a setting moving to another page keeps these true.
const HOSTS: [string, SettingsHost & { os: string }][] = [
  ['Windows', { mac: false, Here: 'This PC', login: 'Start with Windows', hello: 'Windows Hello', os: 'windows' }],
  ['Mac', { mac: true, Here: 'This Mac', login: 'Open at Login', hello: 'Touch ID', os: 'darwin' }],
  ['Linux', { mac: false, Here: 'This PC', login: 'Start at login', hello: '', os: 'linux' }],
];
describe.each(HOSTS)('every setting can be reached on %s, with every feature on', (_, host) => {
  const items = settingsItems(host), here = hereOf(host), none = new Set<string>();
  const rows = items.filter((i) => i.anchor);
  const name = (i: SettingsItem) => `${i.anchor} (${i.label})`;
  // the pages one click away: the sidebar's sections and features, and the Features list's cards
  const sidebarPages = new Set([...CATS.filter((c) => !sectionGone(c.id, items, here) && !catOff(c.id, items, none)).map((c) => c.id),
    ...sidebar(host.os, none).flatMap((g) => g.features.map((f) => featurePage(f.id)))]);
  const featureList = new Set(featuresPage(host.os, none).on.flatMap((g) => g.features.map((f) => featurePage(f.id))));
  test('each is on one page, which the sidebar or the Features list opens', () => {
    expect(rows.length).toBeGreaterThan(125);
    expect(rows.filter((i) => !sidebarPages.has(homeOf(i, here)) && !featureList.has(homeOf(i, here))).map(name)).toEqual([]);
    for (const a of new Set(rows.map((i) => i.anchor))) expect(new Set(rows.filter((i) => i.anchor === a).map((i) => homeOf(i, here))).size, a).toBe(1);
  });
  test('its page doesn’t hide it', () => {
    const hidden = rows.filter((i) => {
      const m = pageMarks(homeOf(i, here), items, here, none, host.os);
      return m.off.has(i.anchor!) || (m.keep !== null && !m.keep.has(i.anchor!));
    });
    expect(hidden.map(name)).toEqual([]);
  });
  test('search finds it by its own name, on its page', () => {
    const missed = items.filter((i) => !searchSettings(i.label, items).some((h) => h.items.includes(i))
      || !searchPages(i.label, items, here).some((h) => h.page === homeOf(i, here) && h.items.includes(i)));
    expect(missed.map((i) => i.anchor || i.label)).toEqual([]);
  });
  test('a link to it opens its page, at the row', () => {
    for (const i of rows) {
      const a = i.anchor!;
      // a row whose anchor is also its section's id (lock, pair, paired) opens the section at its top
      expect(placeOf(a, items, here), a).toEqual({ page: homeOf(i, here), anchor: CATS.some((c) => c.id === a) ? '' : a });
    }
  });
});

// The island's own settings, by the words people use: on its page, shown there and found by search.
describe('the island’s look and behaviour', () => {
  test.each(HOSTS)('extension links and search on %s', (_, host) => {
    const items = settingsItems(host), here = hereOf(host);
    const link = placeOf('i-extensions', items, here);
    const hits = searchPages('import manifest', items, here).flatMap((h) => h.items.map((i) => i.anchor));
    if (host.mac) {
      expect(link).toEqual({ page: 'feature:island', anchor: 'i-extensions' });
      expect(hits).toEqual(['i-extensions']);
    } else {
      expect(link.page).toBe('');
      expect(hits).toEqual([]);
    }
  });
  test('Mac users who hid the island can find the edge switch by its old name', () => {
    for (const q of ['hide at rest', 'screen edge', 'invisible handle']) {
      expect(searchSettings(q, mac).flatMap((h) => h.items).find((i) => i.anchor === 'i-rest')?.label).toBe('Open from the screen edge');
    }
    expect(win.find((i) => i.anchor === 'i-rest')?.label).toBe('Hide it at rest');
  });
  const WANT: [string, string][] = [['show the island', 'i-media'], ['at rest', 'i-rest'], ['status', 'i-status'], ['listen and record', 'i-status']];
  test.each(HOSTS.filter(([, h]) => h.os !== 'linux'))('on %s', (_, host) => {
    const items = settingsItems(host), here = hereOf(host), m = pageMarks('feature:island', items, here, new Set(), host.os);
    for (const [q, a] of WANT) {
      const found = searchPages(q, items, here).find((h) => h.page === 'feature:island')?.items.map((i) => i.anchor) || [];
      if (host.os === 'darwin' && WIN_ONLY.has(a)) { expect(found, `${q} on a Mac`).not.toContain(a); continue; } // the Mac island has no such row
      expect(found, q).toContain(a);
      expect(m.off.has(a) || !m.keep!.has(a), `${a} hidden`).toBe(false);
      expect(placeOf(a, items, here), a).toEqual({ page: 'feature:island', anchor: a });
    }
  });
});

// Nothing is left out on purpose: the only rows a computer's index leaves out are the ones it can't have (Windows-only
// rows on a Mac and on Linux: their markup draws them only on Windows). A change to this list is a deliberate one.
describe('no hidden rows', () => {
  test('there is no list of rows left out', () => {
    expect(Object.keys(settings).filter((k) => /TRIM|LEFT_?OUT|HIDDEN|OMIT/i.test(k))).toEqual([]);
  });
  test('the Windows-only rows, exactly', () => {
    expect([...WIN_ONLY].sort()).toEqual(['glass-hotkey', 'glass-keys', 'glass-light', 'glass-notices', 'glass-rest', 'glass-style', 'glass-taskbar', 'i-status',
      'n-gaming-auto', 'screen-admin', 'voice-claude-distro', 'voice-claude-where', 'voice-claude-wsldir',
      'voice-record-shots']);
  });
  test('a Mac and Linux list every row but those (the Features page lists each computer’s own features)', () => {
    const own = (a?: string) => !!a && !a.startsWith('feature-') && !a.startsWith('part-');
    const win = settingsItems(HOSTS[0][1]).map((i) => i.anchor).filter(own);
    for (const [n, h] of HOSTS.slice(1)) {
      const anchors = settingsItems(h).map((i) => i.anchor).filter(own);
      expect(win.filter((a) => !anchors.includes(a)).sort(), n).toEqual([...WIN_ONLY, ...(n === 'Linux' ? ['i-answers', 'i-share'] : [])].sort()); // no island on Linux, so none of these two on other pages
      expect(anchors.filter((a) => !win.includes(a)), n).toEqual(n === 'Linux' ? [] : [...MAC_ONLY]);
    }
  });
});
