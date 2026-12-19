// SPDX-License-Identifier: GPL-3.0-or-later
// Which rows a Settings page shows (lib/pagerows.ts) and where each setting lives (lib/settings.ts): every row on the
// page has an index entry and every entry a row; a feature that is off hides its rows; each setting is on one page;
// deep links land.
import { describe, expect, test } from 'vitest';
import { readFileSync, readdirSync } from 'node:fs';
import { dirname, join } from 'node:path';
import { ANCHOR_CAT, ANCHOR_FEAT, CATS, PARTS, WIN_ONLY, catOff, featureAnchors, featurePage, heirs, hereOf, homeOf, itemOff, keyShown, movedAnchors, offAnchors, offPlace, pageFeature, pageMarks, pagePlan, pageParts,
  partSwitches, placeOf, searchPages, searchSettings, sectionGone, sectionPage, settingsItems, switchAnchors, type SettingsHost, type SettingsItem } from '../src/lib/settings';
import { partsOf, shownHere, shownOf } from '../src/lib/featuregroups';
import { FEATURES, FEATURE_ICON, FEATURE_UI, featuresHere } from '../src/lib/features';
import { FIRST, HIDE, markRows, type RowEl } from '../src/lib/pagerows';
import { CLAUDE_KEY_ACTIONS } from '../src/lib/claudekeys';
import { DICT_ROLES } from '../src/lib/dictate';
import { createRawSnippet } from 'svelte';
import { render } from 'svelte/server';
import IslandLook from '../src/components/IslandLook.svelte';
import { choicesOf, lookCache } from '../src/lib/islandlook';
import { islandOf } from '../src/lib/sync';
import served from './islandlook.fixture.json';

const WIN: SettingsHost = { mac: false, Here: 'This PC', login: 'Start with Windows', hello: 'Windows Hello' };
const MAC: SettingsHost = { mac: true, Here: 'This Mac', login: 'Open at Login', hello: 'Touch ID' };
const LINUX: SettingsHost = { mac: false, Here: 'This PC', login: 'Start at login', hello: '', os: 'linux' };
const win = settingsItems(WIN), mac = settingsItems(MAC), linux = settingsItems(LINUX);
const here = hereOf(WIN);
const src = new URL('../src/', import.meta.url).pathname;

// Settings.svelte and every component it renders, by their imports
function renderTree(): string[] {
  const seen = new Set<string>();
  const walk = (f: string) => {
    if (seen.has(f)) return;
    seen.add(f);
    for (const m of readFileSync(f, 'utf8').matchAll(/from '(\.[^']*\/[A-Z][^'\/]*\.svelte)'/g)) walk(join(dirname(f), m[1]));
  };
  walk(join(src, 'components/Settings.svelte'));
  return [...seen];
}
// the "s-<anchor>" element ids those files render; {r} / {a} in an id are the values its {#each} runs over
const EACH: Record<string, string[]> = {
  's-voice-dictate-{r}': DICT_ROLES, 's-voice-claude-key-{a}': CLAUDE_KEY_ACTIONS, 's-voice-meeting-key-{a}': ['meeting', 'record'],
  's-feature-{f.id}': shownHere('windows').map((f) => f.id), // Settings → Features, a row per shown feature here
  's-part-{p}': partSwitches('windows').map((p) => p.id), // a part's own switch on the page of a feature of several
};
function pageIds(): Map<string, string> {
  const ids = new Map<string, string>();
  for (const f of renderTree()) {
    for (const m of readFileSync(f, 'utf8').matchAll(/(?:id|hoursId|pauseId)=["']s-([a-z][a-z0-9-]*(?:\{[\w.]+\})?)["']|'s-([a-z][a-z0-9-]*)'\)\}|\? undefined : 's-([a-z][a-z0-9-]*)'\}/g)) {
      const id = m[1] || m[2] || m[3];
      const each = EACH[`s-${id}`];
      if (id.includes('{') && !each) throw new Error(`${f}: no values for s-${id}`);
      for (const x of each ? each.map((v) => id.replace(/\{[\w.]+\}/, v)) : [id]) ids.set(x, f.split('/src/')[1]);
    }
  }
  return ids;
}

describe('one index, no second list', () => {
  const ids = pageIds();
  const anchors = new Set(win.map((i) => i.anchor).filter(Boolean));
  test('the page tree is found', () => {
    expect(renderTree().length).toBeGreaterThan(15);
    expect(ids.size).toBeGreaterThan(120);
  });
  test('every row id on the page has an index entry (or names a category, or is an old alias)', () => {
    const bad = [...ids].filter(([id]) => !anchors.has(id) && !CATS.some((c) => c.id === id) && !(id in ANCHOR_CAT)).map(([id, f]) => `${f}: s-${id}`);
    expect(bad).toEqual([]);
  });
  test('every anchor in the index is rendered', () => {
    expect([...anchors].filter((a) => !ids.has(a!))).toEqual([]);
  });
  test('a Mac’s index is Windows’ less what a Mac doesn’t have', () => {
    // the Features page lists each computer's own features: a Mac has no Music screen (Windows only)
    const macHas = (a?: string) => !a?.startsWith('feature-') || shownHere('darwin').some((f) => `feature-${f.id}` === a);
    expect(mac.map((i) => i.anchor)).toEqual(win.filter((i) => (!i.anchor || !WIN_ONLY.has(i.anchor)) && macHas(i.anchor)).map((i) => i.anchor));
    expect(mac.filter((i) => i.anchor && WIN_ONLY.has(i.anchor))).toEqual([]);
    expect([...WIN_ONLY].filter((a) => !win.some((i) => i.anchor === a))).toEqual([]);
  });
});

describe('search', () => {
  const marks = (q: string) => searchSettings(q, win).flatMap((h) => h.items.map((i) => i.anchor || i.cat));
  test('searches every setting', () => {
    expect(marks('tailscale')).toEqual(['agents', 'n-remote', 'c-ts']);
    expect(marks('dark')).toEqual(['theme']);
    expect(marks('dictation')).toEqual(expect.arrayContaining(['voice-dictate', 'voice-dictate-hold', 'voice-dictate-toggle', 'voice-dictate-clean']));
  });
  // Shared mouse and keyboard: what to allow first, found by this system's words (SHAREX-CONTRACT 3)
  test('finds what a Mac or Linux must allow for the shared mouse', () => {
    const on = (q: string, items: SettingsItem[]) => searchSettings(q, items).flatMap((h) => h.items.map((i) => i.anchor || i.cat));
    for (const q of ['permission', 'accessibility', 'input monitoring']) expect(on(q, mac), q).toContain('share-needs');
    for (const q of ['permission', 'udev']) expect(on(q, linux), q).toContain('share-needs');
    expect(on('accessibility', win)).not.toContain('share-needs');
  });
});

// Every place that opens Settings at a section or row, read from the sources, so a new caller is checked too.
describe('deep links land', () => {
  const read = (dir: string, ext: RegExp): string[] => readdirSync(dir, { withFileTypes: true })
    .flatMap((e) => (e.isDirectory() ? read(`${dir}/${e.name}`, ext) : ext.test(e.name) ? [`${dir}/${e.name}`] : []));
  const callers = () => {
    const out = new Set<string>();
    for (const f of read(src.replace(/\/$/, ''), /\.(svelte|ts)$/)) {
      for (const m of readFileSync(f, 'utf8').matchAll(/(?:openSheet|open)\('settings', '([a-z-]+)'\)/g)) out.add(m[1]);
    }
    for (const f of read(new URL('../../../internal', import.meta.url).pathname, /\.go$/)) {
      const s = readFileSync(f, 'utf8');
      for (const m of s.matchAll(/"settings:([a-z-]+)"/g)) out.add(m[1]);
      for (const m of s.matchAll(/SheetIntent\("settings", "([a-z-]+)"\)/g)) out.add(m[1]);
    }
    return [...out].sort();
  };
  test('the callers are the ones checked here', () => {
    expect(callers()).toEqual(['conn', 'features', 'hm-devices', 'island', 'lock', 'modules', 'n-gaming-auto', 'pair', 'paired', 'pause', 'perms', 'privacy', 'saver', 'screen-view', 'voice-claude', 'voice-meeting']);
  });
  // Where each lands now that a feature's settings are on its page (lib/settings.ts placeOf): an old section that's
  // gone opens the feature page that took its rows, or the Features list when they went to several.
  test('each opens where its setting is now', () => {
    const lands = Object.fromEntries(callers().map((to) => [to, placeOf(to, win, here).page]));
    expect(lands).toEqual({
      conn: 'conn', features: 'features', 'hm-devices': 'feature:home', island: 'feature:island', lock: 'lock', modules: 'features', 'n-gaming-auto': 'feature:agents', pair: 'pair',
      paired: 'paired', pause: 'privacy', perms: 'perms', privacy: 'privacy', saver: 'saver', 'screen-view': 'feature:screen', 'voice-claude': 'feature:voice', 'voice-meeting': 'feature:meetings',
    });
  });
  // The links no literal names: the rows a feature's setup opens
  test('the setups land on their feature’s page, at the row', () => {
    const at = (to: string) => { const p = placeOf(to, win, here); return `${p.page}#${p.anchor}`; };
    for (const [f, u] of Object.entries(FEATURE_UI)) if (u.setup) expect(at(u.setup), f).toBe(`feature:${shownOf(f)}#${u.setup}`);
  });
  test('the other links and old aliases', () => {
    const at = (to: string) => { const p = placeOf(to, win, here); return `${p.page}#${p.anchor}`; };
    expect(['pc', 'dev', 'conn', 'c-full', 'popups', '', 'nope'].map(at)).toEqual([
      'general#pc', 'feature:downloads#dev-downloads', 'conn#', 'conn#c-full', 'feature:notifications#popups', '#', '#',
    ]);
    // Focus went in 5.1: its links open Do Not Disturb's block, which took its exceptions
    expect(['focus', 'f-calls', 'f-apps', 'leave', 'extensions'].map(at)).toEqual([
      'feature:notifications#dnd', 'feature:notifications#dnd-calls', 'feature:notifications#dnd-apps', '#', '#',
    ]);
  });
});

// Simple and Advanced are gone: the choice an earlier build stored on this device is dropped, and gone at the next save.
describe('an earlier build’s view choice', () => {
  test('is not kept', async () => {
    const store = new Map<string, string>([['orbit.prefs', JSON.stringify({ settingsView: 'advanced', other: 1 })]]);
    (globalThis as any).localStorage = { getItem: (k: string) => store.get(k) ?? null, setItem: (k: string, v: string) => store.set(k, v), removeItem: (k: string) => store.delete(k) };
    const prefs = await import('../src/lib/prefs');
    expect(prefs.pref('settingsView', 'none')).toBe('none');
    prefs.setPref('other', 2);
    expect(JSON.parse(store.get(prefs.K.prefs)!)).toEqual({ other: 2 });
    delete (globalThis as any).localStorage;
  });
});

// A small stand-in for the DOM: enough for markRows.
class El implements RowEl {
  attrs = new Map<string, string>();
  textContent?: string | null;
  children: El[];
  classList: { contains(c: string): boolean };
  constructor(public tagName: string, public id: string, cls: string, kids: El[] = [], attrs: Record<string, string> = {}) {
    const set = new Set(cls.split(' ').filter(Boolean));
    this.classList = { contains: (c) => set.has(c) };
    this.children = kids;
    for (const [k, v] of Object.entries(attrs)) this.attrs.set(k, v);
  }
  getAttribute(n: string) { return this.attrs.get(n) ?? null; }
  hasAttribute(n: string) { return this.attrs.has(n); }
  toggleAttribute(n: string, on: boolean) { if (on) this.attrs.set(n, ''); else this.attrs.delete(n); return on; }
  get hidden() { return this.hasAttribute(HIDE); }
}
const row = (id = '', kids: El[] = [], attrs: Record<string, string> = {}) => new El('DIV', id ? `s-${id}` : '', 'row', kids, attrs);
const h3 = (id = '') => new El('H3', id ? `s-${id}` : '', 'label');
const group = (kids: El[], id = '') => new El('DIV', id ? `s-${id}` : '', 'group', kids);
const page = (kids: El[]) => new El('DIV', '', 'pb', kids);

describe('the page marks its rows', () => {
  test('rows hide by their anchor; rows without one go with the row or heading before them', () => {
    const detail = row(), intro = row(), sub = row();
    const p = page([
      group([row('on'), detail, row('off'), sub]),
      h3('head'), group([intro, row('on2')]),
    ]);
    markRows(p, new Set(['off', 'head']));
    expect([detail.hidden, sub.hidden, intro.hidden]).toEqual([false, true, true]);
  });
  test('a group with nothing showing hides, and its heading with it; a heading without an id starts afresh', () => {
    const g = group([row('a'), row('b')]), head = h3('sec'), plain = h3(), g2 = group([row()]);
    const p = page([group([row('keep')]), head, g, plain, g2]);
    markRows(p, new Set(['a', 'b', 'sec']));
    expect([g.hidden, head.hidden]).toEqual([true, true]);
    expect([plain.hidden, g2.hidden]).toEqual([false, false]); // a row of no anchor shows
  });
  test('a group with an id owns its rows', () => {
    const inner = row(), g = group([inner], 'drive');
    markRows(page([group([row('dir')]), h3(), g]), new Set(['drive']));
    expect([inner.hidden, g.hidden]).toEqual([true, true]);
    markRows(page([group([row('dir')]), h3(), g]), new Set(['dir']));
    expect([inner.hidden, g.hidden]).toEqual([false, false]);
  });
  test('nothing to hide leaves no marks, also after a page that hid some', () => {
    const a = row('a'), b = row('b'), p = page([group([a, b])]);
    markRows(p, new Set(['b']));
    expect(b.hidden).toBe(true);
    markRows(p);
    expect([a.hidden, b.hidden, a.hasAttribute(FIRST)]).toEqual([false, false, false]);
  });
  test('the first row showing in a group is marked, so it draws no line above it', () => {
    const a = row('a'), b = row('b'), c = row('c');
    markRows(page([group([a, b, c])]), new Set(['a']));
    expect([a.hasAttribute(FIRST), b.hasAttribute(FIRST), c.hasAttribute(FIRST)]).toEqual([false, true, false]);
  });
  test('a section’s intro line shows even when every row hides', () => {
    const intro = new El('P', '', 'hint lead');
    markRows(page([intro, group([row('x'), row('y')]), h3('z'), group([row()])]), new Set(['x', 'y', 'z']));
    expect(intro.hidden).toBe(false);
  });
});

// Settings → Features (lib/features.ts): a feature that is off hides its rows, by the index's feat.
describe('features turned off', () => {
  const ids = new Set(FEATURES.map((f) => f.id));
  test('every feat in the index is a feature, and the Features page rows have none (a part’s own switch names its part)', () => {
    expect(win.filter((i) => i.feat && !ids.has(i.feat)).map((i) => i.anchor)).toEqual([]);
    expect(win.filter((i) => i.cat === 'features' && i.feat && !i.anchor?.startsWith('part-'))).toEqual([]);
    expect(win.filter((i) => i.anchor?.startsWith('part-')).every((i) => i.anchor === `part-${i.feat}`)).toBe(true);
  });
  test('one anchor, one feature', () => {
    for (const a of new Set(win.map((i) => i.anchor).filter(Boolean)))
      expect(new Set(win.filter((i) => i.anchor === a).map((i) => i.feat || '')).size, a).toBe(1);
  });
  test('each feature with a setup row names a row of its own', () => {
    for (const f of FEATURES) {
      const rows = win.filter((i) => i.feat === f.id);
      expect(rows.every((i) => !!i.anchor), f.id).toBe(true);
    }
  });
  test('the rows of a feature that is off hide', () => {
    const a = row('voice'), b = row('voice-mic'), c = row('theme'), d = row('extra');
    const p = page([group([a, b, c, d])]);
    markRows(p, new Set(['voice', 'voice-mic']));
    expect([a.hidden, b.hidden, c.hidden, d.hidden]).toEqual([true, true, false, false]);
    expect(c.hasAttribute(FIRST)).toBe(true);
  });
  test('a row of a feature that is off hides, also with an alert in it', () => {
    const a = row('voice', [new El('SMALL', '', 'err', [], { role: 'alert' })]);
    markRows(page([group([a])]), new Set(['voice']));
    expect(a.hidden).toBe(true);
  });
  test('nothing off, nothing changes', () => {
    const a = row('voice'), b = row('theme');
    markRows(page([group([a, b])]));
    expect([a.hidden, b.hidden, a.hasAttribute(FIRST)]).toEqual([false, false, false]);
  });
  test('offAnchors, itemOff and catOff read the index', () => {
    const off = new Set(['voice', 'dictation', 'meetings', 'claude', 'downloads', 'coding', 'home', 'commands']);
    const anchors = offAnchors(win, off);
    expect(anchors.has('voice')).toBe(true);
    expect(anchors.has('voice-dictate')).toBe(true);
    expect(anchors.has('theme')).toBe(false);
    expect(itemOff(win.find((i) => i.anchor === 'voice')!, off)).toBe(true);
    expect(itemOff(win.find((i) => i.anchor === 'theme')!, off)).toBe(false);
    expect(catOff('integrations', win, off)).toBe(true); // voice, dictation, meetings, Ask Claude, Downloads, Coding mode, Home, Commands
    expect(catOff('integrations', win, new Set(['voice']))).toBe(false);
    expect(catOff('general', win, new Set(FEATURES.map((f) => f.id)))).toBe(false); // has rows of no feature
    expect(catOff('features', win, new Set(FEATURES.map((f) => f.id)))).toBe(false); // the page never hides
  });
  test('search still finds a row that is off, to say it’s turned off in Features', () => {
    const off = new Set(['island']);
    const hits = searchSettings('island screen share', win).flatMap((h) => h.items);
    expect(hits.map((i) => i.anchor)).toEqual(['i-share']);
    expect(hits.map((i) => itemOff(i, off))).toEqual([true]);
  });
  test('search finds the Features page', () => {
    for (const q of ['features', 'turn off features', 'enable', 'disable']) {
      const hit = searchSettings(q, win)[0];
      expect(hit?.cat.id, q).toBe('features');
      expect(hit.items.some((i) => i.label === 'Turn features on or off'), q).toBe(true);
    }
    expect(searchSettings('downloads watcher', win)[0].items.map((i) => i.anchor)).toContain('feature-downloads');
  });
  test('the Features page lists this computer’s features, by the shared list', () => {
    const rows = (items: SettingsItem[]) => items.filter((i) => i.cat === 'features' && i.anchor?.startsWith('feature-')).map((i) => i.anchor);
    expect(rows(win)).toEqual(shownHere('windows').map((f) => `feature-${f.id}`));
    expect(rows(mac)).toEqual(shownHere('darwin').map((f) => `feature-${f.id}`));
  });
});

// ---- feature pages (Settings → Features → a feature): every setting whose index item names a feature is on that
// feature's page and nowhere else (lib/settings.ts homeOf, PARTS, pageParts, placeOf; Settings.svelte renders them;
// lib/pagerows.ts markRows keep hides the other rows of the parts a page shares).

// The ids each part renders, read from the sources: a snippet of Settings.svelte (with the snippets it renders and the
// components in it), or a component with the components it imports.
const settingsSrc = readFileSync(join(src, 'components/Settings.svelte'), 'utf8');
function idsIn(text: string, f: string): Set<string> {
  const ids = new Set<string>();
  for (const m of text.matchAll(/(?:id|hoursId|pauseId)=["']s-([a-z][a-z0-9-]*(?:\{[\w.]+\})?)["']|'s-([a-z][a-z0-9-]*)'\)\}|\? undefined : 's-([a-z][a-z0-9-]*)'\}/g)) {
    const id = m[1] || m[2] || m[3];
    const each = EACH[`s-${id}`];
    if (id.includes('{') && !each) throw new Error(`${f}: no values for s-${id}`);
    for (const x of each ? each.map((v) => id.replace(/\{[\w.]+\}/, v)) : [id]) ids.add(x);
  }
  return ids;
}
function componentIds(f: string, seen = new Set<string>()): Set<string> {
  if (seen.has(f)) return new Set();
  seen.add(f);
  const s = readFileSync(f, 'utf8'), ids = idsIn(s, f);
  for (const m of s.matchAll(/from '(\.[^']*\/[A-Z][^'\/]*\.svelte)'/g)) for (const x of componentIds(join(dirname(f), m[1]), seen)) ids.add(x);
  return ids;
}
function snippetBody(name: string): string {
  const start = settingsSrc.indexOf(`{#snippet ${name}(`);
  if (start < 0) throw new Error(`no snippet ${name}`);
  let depth = 0;
  for (const m of settingsSrc.slice(start).matchAll(/\{#snippet |\{\/snippet\}/g)) {
    depth += m[0] === '{/snippet}' ? -1 : 1;
    if (!depth) return settingsSrc.slice(start, start + m.index!);
  }
  throw new Error(`snippet ${name} never ends`);
}
const compFile = (name: string) => join(src, 'components', `${name}.svelte`);
function partIds(key: string, seen = new Set<string>()): Set<string> {
  if (/^[A-Z]/.test(key)) return componentIds(compFile(key));
  if (seen.has(key)) return new Set();
  seen.add(key);
  const body = snippetBody(key), ids = idsIn(body, `Settings.svelte {#snippet ${key}}`);
  for (const m of body.matchAll(/<([A-Z]\w+)[\s/>]/g)) if (m[1] !== 'Icon' && settingsSrc.includes(`import ${m[1]} from`)) for (const x of componentIds(compFile(m[1]))) ids.add(x);
  for (const m of body.matchAll(/\{@render (\w+)\(/g)) if (settingsSrc.includes(`{#snippet ${m[1]}(`) && !body.includes(`{#snippet ${m[1]}(`)) for (const x of partIds(m[1], seen)) ids.add(x);
  return ids;
}
const anchorsOf = (items: SettingsItem[]) => [...new Set(items.filter((i) => i.anchor).map((i) => i.anchor!))];
const featOf = (a: string) => win.find((i) => i.anchor === a)?.feat || '';

describe('feature pages: the parts', () => {
  test('each part holds the features the table says, read from its source', () => {
    for (const p of PARTS) {
      const ids = [...partIds(p.key)].filter((a) => win.some((i) => i.anchor === a));
      expect(ids.length, p.key).toBeGreaterThan(0);
      expect([...new Set(ids.map(featOf))].sort(), p.key).toEqual([...p.feats].sort());
    }
  });
  test('Settings renders every part, and nothing else of a section', () => {
    const dispatch = snippetBody('part');
    for (const p of PARTS) expect(dispatch, p.key).toContain(`k === '${p.key}'`);
    expect([...dispatch.matchAll(/k === '(\w+)'/g)].map((m) => m[1]).sort()).toEqual(PARTS.map((p) => p.key).sort());
    expect(new Set(PARTS.map((p) => p.key)).size).toBe(PARTS.length);
    for (const p of PARTS) expect(CATS.some((c) => c.id === p.cat), p.key).toBe(true);
  });
  test('every row on the page is in exactly one part (the Features rows apart)', () => {
    const all = new Map<string, string[]>();
    for (const p of PARTS) for (const a of partIds(p.key)) all.set(a, [...(all.get(a) || []), p.key]);
    expect([...all].filter(([, ps]) => ps.length > 1)).toEqual([]);
    const pageIdsNow = [...pageIds().keys()].filter((a) => !a.startsWith('feature-') && !a.startsWith('part-'));
    expect(pageIdsNow.filter((a) => !all.has(a))).toEqual([]);
  });
});

// The rule, on every computer: Windows, the Mac (no dictation) and Linux (no island, voice, dictation, meetings,
// Ask Claude or Quick search: their rows stay in their sections, as before).
describe.each([['Windows', WIN, win], ['Mac', MAC, mac], ['Linux', LINUX, linux]] as const)('feature pages on %s', (_, host, items) => {
  const here = hereOf(host);
  const rendered = (page: string) => new Set(pageParts(page, items, here).flatMap((k) => [...partIds(k)]));
  // what a page shows: its parts' rows, less the rows that moved (a section) or of another feature (a feature's page)
  const shows = (page: string) => {
    const f = pageFeature(page), keep = f ? featureAnchors(items, f) : null, moved = movedAnchors(items, here);
    return [...rendered(page)].filter((a) => items.some((i) => i.anchor === a) && (keep ? keep.has(a) : !moved.has(a)));
  };
  const shownIds = shownHere(host.os || (host.mac ? 'darwin' : 'windows')).map((f) => f.id);
  const pages = [...CATS.map((c) => c.id).filter((c) => !sectionGone(c, items, here)), ...shownIds.map(featurePage)];
  test('a setting with a feature is shown on that feature’s page and nowhere else; every setting is shown once', () => {
    const where = new Map<string, string[]>();
    for (const pg of pages) for (const a of shows(pg)) where.set(a, [...(where.get(a) || []), pg]);
    const wrong: string[] = [];
    for (const a of anchorsOf(items.filter((i) => i.cat !== 'features'))) {
      const it = items.find((i) => i.anchor === a)!;
      const want = homeOf(it, here);
      if (JSON.stringify(where.get(a) || []) !== JSON.stringify([want])) wrong.push(`${a}: on ${(where.get(a) || ['nothing']).join(', ')}, belongs on ${want}`);
    }
    expect(wrong).toEqual([]);
  });
  test('a feature’s page renders only parts with its rows, and shows no setting of another feature', () => {
    for (const f of shownIds) {
      const ps = partsOf(f);
      for (const k of pageParts(featurePage(f), items, here)) expect(PARTS.find((p) => p.key === k)!.feats.some((x) => ps.includes(x)), `${f}: ${k}`).toBe(true);
      expect(shows(featurePage(f)).filter((a) => !ps.includes(featOf(a))), f).toEqual([]);
    }
  });
  test('a section renders no part whose rows all moved', () => {
    for (const c of CATS) for (const k of pageParts(c.id, items, here)) expect(PARTS.find((p) => p.key === k)!.feats.some((x) => !x || !here.has(x)), `${c.id}: ${k}`).toBe(true);
  });
  // The real hiding code (lib/settings.ts pageMarks, as Settings.svelte runs it, then markRows) over each page's rows as
  // its parts render them (a group per part, a part's own switch above it), with every feature on: every setting whose
  // page it is shows, and the other features' rows of a part the page shares hide.
  test('with every feature on, each page shows its own settings and hides only other pages’ rows', () => {
    const os = host.os || (host.mac ? 'darwin' : 'windows'), none = new Set<string>();
    const wrong: string[] = [];
    for (const pg of pages) {
      const groups = pagePlan(pg, items, here).flatMap((k) => k.startsWith('sw:')
        ? (FEATURE_UI[k.slice(3)]?.master ? [] : [group([row(`part-${k.slice(3)}`)])]) // a part with a master row draws that row instead
        : [group([...partIds(k)].filter((a) => items.some((i) => i.anchor === a)).map((a) => row(a)))]);
      const m = pageMarks(pg, items, here, none, os);
      markRows(page(groups), m.off, m.keep, m.title);
      for (const g of groups) for (const r of g.children) {
        const a = r.id.slice(2), mine = items.some((i) => i.anchor === a && homeOf(i, here) === pg);
        if (r.hidden === mine) wrong.push(`${pg}: ${a} ${mine ? 'hidden on its own page' : 'shown, but it belongs on another page'}`);
      }
    }
    expect(wrong).toEqual([]);
  });
  test('every old section id, alias and row anchor still opens, on a page that exists here', () => {
    const exists = (pg: string) => pg === 'features' || pages.includes(pg);
    for (const c of CATS) expect(exists(placeOf(c.id, items, here).page), c.id).toBe(true);
    for (const a of Object.keys(ANCHOR_CAT)) expect(exists(placeOf(a, items, here).page), a).toBe(true); // old one-page anchors: their section
    for (const a of Object.keys(ANCHOR_FEAT)) { // an alias on a feature's page lands on that page, at what's there of it
      const p = placeOf(a, items, here);
      expect(exists(p.page) && rendered(p.page).has(p.anchor), `${a} on ${p.page} at ${p.anchor}`).toBe(true);
    }
    for (const a of anchorsOf(items)) {
      const p = placeOf(a, items, here);
      expect(exists(p.page) && (p.anchor === a || CATS.some((c) => c.id === a)), a).toBe(true); // lock, pair: also a section's id, which opens it
      expect(a.startsWith('feature-') || a.startsWith('part-') || shows(p.page).includes(a), `${a} on ${p.page}`).toBe(true);
    }
    // an old part's page and its old Features row: its feature's page, at the part's switch when there are several
    for (const f of FEATURES) {
      const p = placeOf(featurePage(f.id), items, here);
      const has = partsOf(shownOf(f.id)).some((x) => here.has(x)); // Media on a PC: its sync part is here
      expect(p.page, f.id).toBe(has ? featurePage(shownOf(f.id)) : 'features');
      if (has) expect(placeOf(`feature-${f.id}`, items, here).page, f.id).toBe(f.id === shownOf(f.id) ? 'features' : p.page);
    }
  });
});

// One switch per page: a feature whose switch is an existing setting (server/features.go get/set, or the shell's quick
// launcher) names that setting's row (FEATURE_UI.master). On the feature's page the row is drawn once, as the page's
// top switch (FeaturePage gives it the row's anchor), and the row's component leaves it out there (onPage).
const goFeatures = readFileSync(join(src, '../../../internal/server/features.go'), 'utf8');
const NO_ROW = ['clipboard', 'sharemouse', 'coding', 'home']; // their switch has no row of its own on the dashboard: the page's switch is all of it
const MASTER = Object.entries(FEATURE_UI).filter(([, u]) => u.master).map(([f, u]) => [f, u.master!] as const);
// the {#if}s around a point of a Svelte file: their conditions, and whether the point is in their {:else}
function ifsAt(text: string, at: number): { c: string; inElse: boolean }[] {
  const stack: { c: string; inElse: boolean }[] = [];
  for (const m of text.slice(0, at).matchAll(/\{#if ([^}]*)\}|\{:else[^}]*\}|\{\/if\}/g)) {
    if (m[0].startsWith('{#if')) stack.push({ c: m[1], inElse: false });
    else if (m[0] === '{/if}') stack.pop();
    else if (stack.length) stack[stack.length - 1].inElse = true;
  }
  return stack;
}
describe('one switch per page', () => {
  test('every feature whose switch is a setting names that setting’s row, and no other feature does', () => {
    const goMasters = [...goFeatures.matchAll(/\{id: "([a-z-]+)", (?:get:|shell: true)/g)].map((m) => m[1]);
    expect(goMasters.length).toBeGreaterThan(10);
    expect(MASTER.map(([f]) => f).sort()).toEqual(goMasters.filter((f) => !NO_ROW.includes(f)).sort());
    for (const [f, a] of MASTER) expect(win.find((i) => i.anchor === a)?.feat, `${f}: ${a}`).toBe(f);
    // turning on a feature that sets up first lands on its page's switch, which is that setup
    for (const [f, u] of Object.entries(FEATURE_UI)) if (u.setup && u.master) expect(u.setup, f).toBe(u.master);
  });
  test('the page’s top switch carries the row’s anchor and the row’s own switch', () => {
    const page = readFileSync(join(src, 'components/FeaturePage.svelte'), 'utf8');
    expect(page).toContain('id={anchor ? `s-${anchor}` : undefined}');
    expect(page).toContain('onclick={() => (on && sw ? sw.flip() : onflip(!on))}');
    expect(settingsSrc).toContain('anchor={FEATURE_UI[one]?.master} sw={masters[one]}');
  });
  test('a feature’s master row is rendered exactly once on its page: as the page switch, never by its own component', () => {
    const bad: string[] = [];
    for (const [f, a] of MASTER) {
      let found = 0;
      for (const file of renderTree()) {
        const text = readFileSync(file, 'utf8'), name = file.split('/src/')[1];
        for (const m of text.matchAll(new RegExp(`(\\? undefined : )?["']s-${a}["']`, 'g'))) {
          found++;
          const guarded = (!!m[1] && text.slice(m.index! - 40, m.index! + m[0].length).includes(`onPage('${f}') ? undefined`))
            || ifsAt(text, m.index!).some((x) => (!x.inElse && x.c.includes(`!onPage('${f}')`)) || (x.inElse && x.c.includes(`onPage('${f}')`) && !x.c.includes(`!onPage('${f}')`)));
          if (!guarded) bad.push(`${name}: s-${a} is drawn on its own page too`);
          if (!text.includes(`master('${f}', `)) bad.push(`${name}: s-${a} doesn’t hand its switch to the page (master('${f}', …))`);
        }
      }
      if (!found) bad.push(`s-${a}: no row anywhere (Linux and the other pages still need it)`);
    }
    expect(bad).toEqual([]);
  });
});

// Before the features were grouped and rows left out (5.0): Features 28 rows; Clipboard 2 (clipboard 1, history 1),
// Files and photos 2, Find my devices 1, Media 2, Mouse and keyboard 7, Screens 4, Voice 39, Automations 3, Island 17,
// AI agents 16, Meetings 18; the rest as now. 5.1 took out Focus (2), Leaving (3), Extensions (1) and the island's order
// and timer rows; Notifications gained Do Not Disturb's block (4 rows); AI agents gained reading phone notifications
// and Usage (2 rows); Notes gained "Keep checklists for" (1 row). 5.2 added Coding mode (32 rows) and Home (10 rows);
// the control screen gained its theme, idle clock and layout file (General, 3 rows). 5.1 had left out 18 rows (the
// island's look and timing, one agents row, five voice and three meeting rows); they are back (Island 9, AI agents 1,
// Voice 5, Meetings 3). The control screen then moved to a page of its own in This PC with its look,
// alerts, blocks and takeover (18 rows), and gained the desk clock, its night and "in this window" (3 rows). The music
// screen's captions left it (4 rows: the source, Live Captions' status and its auto start, the speech model backup).
const COUNTS = {
  features: 20, general: 3, control: 26, look: 2, privacy: 3, saver: 4, lock: 1, perms: 2, pair: 3, paired: 2, conn: 5, about: 8,
  'feature:clipboard': 3, 'feature:files': 3, 'feature:notifications': 11, 'feature:find': 3, 'feature:media': 2, 'feature:remote': 9,
  'feature:screen': 5, 'feature:voice': 42, 'feature:automation': 5, 'feature:calls': 1, 'feature:island': 16, 'feature:quick-search': 2,
  'feature:notes': 4, 'feature:meetings': 18, 'feature:agents': 22,
  'feature:downloads': 1, 'feature:music': 4, 'feature:coding': 34, 'feature:home': 13, 'feature:commands': 4,
};
describe('feature pages: what moved (Windows)', () => {
  test('the sections that are gone, and where their ids open', () => {
    const gone = CATS.filter((c) => sectionGone(c.id, win, here)).map((c) => `${c.id} → ${sectionPage(c.id, win, here)}`);
    expect(gone).toEqual([
      'screen → feature:screen', 'modules → features', 'island → feature:island', 'sync → feature:media',
      'clips → features', 'notes → feature:notes', 'ai → feature:agents', 'integrations → features', 'labs → feature:agents',
    ]);
    expect(heirs('modules', win, here)).toEqual(['calls', 'notifications', 'remote']);
    expect(heirs('integrations', win, here)).toEqual(['voice', 'meetings', 'downloads', 'coding', 'home', 'commands']); // shown features: Voice took voice, dictation and Ask Claude
  });
  test('the sections that stay keep only rows of no feature', () => {
    const stay = win.filter((i) => homeOf(i, here) === i.cat);
    const left = Object.fromEntries(CATS.filter((c) => c.id !== 'features' && !sectionGone(c.id, win, here)).map((c) => [c.id, stay.filter((i) => i.cat === c.id && i.anchor).map((i) => i.anchor).join(' ')]));
    expect(left).toEqual({
      general: 'name type login', look: 'theme colour', privacy: 'privacy-mode privacy-auto pause', saver: 'saver saver-auto saver-list saver-waiting', lock: 'lock', perms: 'perms-os perms-devices',
      pair: 'pair agents agents-lan', paired: 'paired paired hidden', conn: 'c-lan c-ts c-bt c-full c-trust',
      control: 'control control-display control-open control-startup control-here control-preview control-desk control-night deskclock deskclock-on deskclock-place deskclock-size deskclock-display control-theme control-accent control-clock control-density control-blocks control-portrait control-idle control-takeover control-alerts control-sound control-edge control-film control-layout',
      about: 'version advanced guide setup keys log licences privacy-page',
    });
  });
  // How many settings each page shows (Windows); a part's own switch row counts on its feature's page. A change here is
  // a product decision: update docs/FEATURES.md with it.
  test('settings per page: the same total as per section, regrouped', () => {
    const shown = (i: SettingsItem) => !!i.anchor;
    const per = (pg: string) => {
      const f = pageFeature(pg);
      if (f) return anchorsOf(win.filter((i) => shown(i) && !!i.feat && partsOf(f).includes(i.feat))).length;
      return anchorsOf(win.filter((i) => shown(i) && !i.anchor!.startsWith('part-') && homeOf(i, here) === pg)).length;
    };
    const pages = [...CATS.map((c) => c.id).filter((c) => !sectionGone(c, win, here)), ...shownHere('windows').map((f) => featurePage(f.id))];
    const counts = Object.fromEntries(pages.map((pg) => [pg, per(pg)]));
    expect(counts).toEqual(COUNTS);
    const sum = (xs: number[]) => xs.reduce((n, x) => n + x, 0);
    expect(sum(Object.values(counts))).toBe(anchorsOf(win.filter(shown)).length);
  });
  test('a feature’s page puts the section with most of its rows first', () => {
    expect(pageParts('feature:island', win, here)).toEqual(['island', 'islandShare']);
    expect(pageParts('feature:notifications', win, here)).toEqual(['modules', 'clipboard']);
    expect(pageParts('feature:agents', win, here)).toEqual(['AgentSettings', 'labs']);
    expect(pageParts('feature:files', win, here)).toEqual(['ScreenshotSettings']);
    expect(pageParts('feature:find', win, here)).toEqual(['leftHome']); // a phone that left home: the left-behind alerts
    expect(pageParts('conn', win, here)).toEqual(['connections']);
    expect(pageParts('general', win, here)).toEqual(['general']);
    expect(pageParts('control', win, here)).toEqual(['ControlScreenSettings']);
  });
  test('every feature here has a page with a name and an icon', () => {
    for (const f of shownHere('windows')) expect(f.icon, f.id).not.toBe('other');
    for (const f of featuresHere('windows')) expect(FEATURE_ICON[f.id], f.id).toBeTruthy(); // a part's own switch row
  });
  test('Linux keeps the rows of features it doesn’t have where they were', () => {
    const lh = hereOf(LINUX);
    expect(lh.has('island') || lh.has('coding')).toBe(false);
    expect(['voice', 'dictation', 'meetings', 'claude', 'quick-search'].filter((id) => !lh.has(id))).toEqual([]); // and has what it has
    expect(linux.map((i) => i.anchor)).toContain('voice-dictate'); // Dictation's rows are in Linux's search too
    expect(sectionGone('island', linux, lh)).toBe(false);
    expect(sectionGone('integrations', linux, lh)).toBe(false);
    expect(placeOf('island', linux, lh).page).toBe('island');
    expect(placeOf('i-share', linux, lh).page).toBe('privacy');
    expect(placeOf('dev-downloads', linux, lh).page).toBe('feature:downloads');
    expect(placeOf('feature:island', linux, lh)).toEqual({ page: 'features', anchor: 'feature-island' });
  });
  test('search finds every setting, on the page it is on now', () => {
    const at = (q: string) => searchPages(q, win, here).map((h) => `${h.page}: ${h.items.map((i) => i.anchor || i.cat).join(' ')}`);
    expect(at('quiet hours')).toEqual(['feature:notifications: popups-quiet', 'feature:agents: n-quiet']);
    expect(at('tailscale')).toEqual(['pair: agents', 'feature:agents: n-remote', 'conn: c-ts']);
    expect(at('island')[2]).toMatch(/^feature:island: i-share i-media /); // the old section's name still finds its rows
    expect(at('meeting reminders')).toEqual(['feature:automation: i-meet']);
    expect(at('modules')).toEqual(['features: ']); // an old section's own words open where its rows went (several features: the list)
    expect(at('rules triggers')).toEqual(['feature:automation: triggers']);
    const all = new Set(searchPages('', win, here));
    expect(all.size).toBe(0);
    for (const i of win) expect(searchPages(i.label, win, here).some((h) => h.page === homeOf(i, here) && h.items.includes(i)), i.label).toBe(true);
  });
});

describe('feature pages: the page keeps its own rows', () => {
  test('rows of other anchors hide', () => {
    const a = row('mine'), b = row('theirs'), c = row('mine2');
    markRows(page([group([a, b, c])]), new Set(), new Set(['mine', 'mine2']));
    expect([a.hidden, b.hidden, c.hidden]).toEqual([false, true, false]);
  });
  test('a line of no anchor goes with the next anchor (an intro), else the last one', () => {
    const intro = new El('P', '', 'hint lead'), g = group([row('screen-view'), row('screen-admin')]);
    markRows(page([intro, g]), new Set(), new Set(['screen-view']));
    expect(intro.hidden).toBe(false);
    markRows(page([intro, g]), new Set(), new Set(['phone-apps']));
    expect([intro.hidden, g.hidden]).toEqual([true, true]);
    const loading = new El('P', '', 'hint'); // nothing of any anchor yet: a page's own loading line shows
    markRows(page([loading]), new Set(), new Set(['leave-try']));
    expect(loading.hidden).toBe(false);
  });
  test('the heading of another feature’s rows hides with them, even over a row of this one', () => {
    const head = h3('voice'), lang = row('voice-language'), mic = row('voice-mic');
    markRows(page([head, group([mic, lang])]), new Set(['voice', 'voice-mic']), new Set(['voice-language']));
    expect([head.hidden, mic.hidden, lang.hidden]).toEqual([true, true, false]);
  });
  test('a section hides the rows that moved, and a heading left with nothing', () => {
    const head = h3(), share = row('i-share'), mode = row('privacy-mode');
    markRows(page([group([mode]), head, group([share])]), new Set(['i-share']));
    expect([mode.hidden, head.hidden, share.hidden]).toEqual([false, true, true]);
  });
  test('a heading that only repeats the page’s name hides; what it heads still belongs to it', () => {
    const named = (t: string, id = '', attrs: Record<string, string> = {}) => Object.assign(new El('H3', id ? `s-${id}` : '', 'label', [], attrs), { textContent: t });
    const head = named(' Meetings '), r1 = row('voice-meeting'), other = named('Recording'), r2 = row('voice-record');
    markRows(page([head, group([r1]), other, group([r2])]), new Set(), new Set(['voice-meeting', 'voice-record']), 'Meetings');
    expect([head.hidden, r1.hidden, other.hidden, r2.hidden]).toEqual([true, false, false, false]);
    markRows(page([head, group([r1])]), new Set(), null, ''); // no title (a section): it shows
    expect(head.hidden).toBe(false);
  });
  test('data-anchor: what follows a row that moved to the page’s top switch stays that row’s', () => {
    const head = new El('H3', '', 'label', [], { 'data-anchor': 'shots' }), copy = row(), save = row(), pc = row('pcshots');
    markRows(page([group([pc]), head, group([copy, save])]), new Set(), new Set(['shots']));
    expect([pc.hidden, copy.hidden, save.hidden]).toEqual([true, false, false]);
  });
});

// ---- shown features of several parts (lib/featuregroups.ts): one page for all of a feature's parts ----
describe('a feature of several parts', () => {
  test('its page: each part’s own switch above that part’s rows (Settings draws one of a part with a settings row only while it’s off)', () => {
    expect(pagePlan('feature:clipboard', win, here)).toEqual(['sw:clipboard', 'clipboard', 'sw:clip-history']);
    expect(pagePlan('feature:files', win, here)).toEqual(['sw:files', 'sw:screenshots', 'ScreenshotSettings', 'sw:pc-shots']);
    expect(pagePlan('feature:find', win, here)).toEqual(['sw:find', 'sw:alerts', 'leftHome']);
    expect(pagePlan('feature:remote', win, here)).toEqual(['sw:remote', 'modules', 'sw:sharemouse', 'ShareMouse']);
    expect(pagePlan('feature:screen', win, here)).toEqual(['sw:phone-screen', 'PhoneControlSettings', 'PhoneAppSettings', 'sw:screen', 'screenSharing']);
    expect(pagePlan('feature:voice', win, here)).toEqual(['sw:voice', 'VoiceSettings', 'sw:dictation', 'sw:claude']);
    expect(pagePlan('feature:automation', win, here)).toEqual(['sw:automation', 'triggers', 'sw:calendar', 'meetings']);
    expect(pagePlan('feature:media', win, here)).toEqual(['syncing']); // a PC has only its sync part: a page of one
    expect(pagePlan('feature:island', win, here)).toEqual(['island', 'islandShare']);
  });
  test('the part switches of parts with no settings row of their own are the index’s part-<id> rows, and Settings draws them', () => {
    expect(partSwitches('windows').map((p) => p.id)).toEqual(['clipboard', 'files', 'find', 'alerts', 'sharemouse', 'phone-screen', 'automation', 'calendar']);
    expect(partSwitches('darwin').map((p) => p.id)).not.toContain('voice');
    for (const p of partSwitches('windows')) expect(win.find((i) => i.anchor === `part-${p.id}`)?.feat, p.id).toBe(p.id);
    expect(snippetBody('partSwitch')).toContain('id="s-part-{p}"');
    // one of a part with a master row only while it's off: the master row's switch is a setting of the part, not the part
    expect(settingsSrc).toContain("{#if k.startsWith('sw:')}{#if !FEATURE_UI[k.slice(3)]?.master || off.has(k.slice(3))}{@render partSwitch(k.slice(3))}");
  });
  test('each part’s switch shows while that part is off; a page of one part has none', () => {
    expect(switchAnchors('voice', here)).toEqual(['part-voice', 'part-dictation', 'part-claude']);
    expect(switchAnchors('remote', here)).toEqual(['part-remote', 'part-sharemouse']);
    expect(switchAnchors('files', here)).toEqual(['part-files', 'part-screenshots', 'part-pc-shots']);
    expect(switchAnchors('island', here)).toEqual([]);
    expect(switchAnchors('media', here)).toEqual([]);
  });
  test('a component of parts that are all off here isn’t rendered (their switches are drawn apart)', () => {
    expect(keyShown('ShareMouse', 'feature:remote', here, new Set(['sharemouse']))).toBe(false);
    expect(keyShown('modules', 'feature:remote', here, new Set(['remote']))).toBe(false); // its calls and notifications rows are other pages’
    expect(keyShown('modules', 'feature:remote', here, new Set(['sharemouse']))).toBe(true);
    expect(keyShown('ScreenshotSettings', 'feature:files', here, new Set(['screenshots', 'pc-shots']))).toBe(false);
    expect(keyShown('ScreenshotSettings', 'feature:files', here, new Set(['screenshots']))).toBe(true);
    expect(keyShown('general', 'general', here, new Set(['quick-search']))).toBe(true);
  });
  test('old part pages, old Features rows and row anchors land on the feature’s page, at the part', () => {
    const at = (to: string) => { const p = placeOf(to, win, here); return `${p.page}#${p.anchor}`; };
    expect(['feature:clip-history', 'feature-clip-history', 'feature:dictation', 'feature-dictation', 'feature:sharemouse', 'feature:phone-screen',
      'feature:alerts', 'feature:calendar', 'feature:sync', 'feature:screenshots', 'feature:pc-shots', 'feature:clipboard', 'feature-clipboard'].map(at)).toEqual([
      'feature:clipboard#clip-history', 'feature:clipboard#clip-history', 'feature:voice#voice-dictate', 'feature:voice#voice-dictate',
      'feature:remote#part-sharemouse', 'feature:screen#part-phone-screen', 'feature:find#part-alerts', 'feature:automation#part-calendar',
      'feature:media#', 'feature:files#shots', 'feature:files#pcshots', 'feature:clipboard#', 'features#feature-clipboard',
    ]);
    expect(['share-how', 'phone-apps', 'c-left', 'i-meet', 'voice-dictate-hold', 'clip-images', 'y-dnd', 'sync', 'clips', 'screen'].map(at)).toEqual([
      'feature:remote#share-how', 'feature:screen#phone-apps', 'feature:find#c-left', 'feature:automation#i-meet', 'feature:voice#voice-dictate-hold',
      'feature:clipboard#clip-images', 'feature:media#y-dnd', 'feature:media#', 'features#', 'feature:screen#',
    ]);
  });
  test('a row of a part that is off opens its feature’s page at that part’s switch', () => {
    expect(offPlace('sharemouse', here)).toEqual({ page: 'feature:remote', anchor: 'part-sharemouse' });
    expect(offPlace('dictation', here)).toEqual({ page: 'feature:voice', anchor: 'part-dictation' }); // its settings row hides with it
    expect(offPlace('island', here)).toEqual({ page: 'feature:island', anchor: '' });
    expect(offPlace('island', hereOf(LINUX))).toEqual({ page: 'features', anchor: 'feature-island' });
  });
  test('search by an old name finds the feature and the part’s own row', () => {
    const at = (q: string) => searchPages(q, win, here).map((h) => `${h.page}: ${h.items.map((i) => i.anchor || i.cat).join(' ')}`);
    const has = (q: string, page: string, anchors: string[]) => {
      const hits = searchPages(q, win, here);
      expect(hits.find((h) => h.page === 'features')?.items.map((i) => i.anchor), q).toContain(`feature-${pageFeature(page)}`);
      for (const a of anchors) expect(hits.find((h) => h.page === page)?.items.map((i) => i.anchor), `${q}: ${a}`).toContain(a);
    };
    has('clipboard history', 'feature:clipboard', ['clip-history']);
    has('dictation', 'feature:voice', ['voice-dictate']);
    has('shared mouse', 'feature:remote', ['part-sharemouse']);
    has('phone screen', 'feature:screen', ['part-phone-screen']);
    has('battery alerts', 'feature:find', ['part-alerts']);
    has('calendar', 'feature:automation', ['part-calendar', 'i-meet']);
    expect(at('smart triggers')).toContain('feature:automation: part-automation triggers');
  });
});

// ---- nothing hides a row but pageMarks: the page's own rows show (5.1 hid the island's look with a list of rows
// "left out"; these run the page's real hiding code over its rows, so a row hidden by mistake fails here) ----
describe('rows that follow another row', () => {
  test('a row after one that has no anchor of its own isn’t hidden with it', () => {
    const voice = readFileSync(join(src, 'components/VoiceSettings.svelte'), 'utf8');
    expect(voice).toMatch(/data-anchor="voice-claude-engine"><span class="grow"><small>Natural voice downloaded/);
    expect(voice).toMatch(/<div class="row" data-anchor="voice-claude"><Icon name="shield" \/>/);
  });
});

// The Island page as it renders, with the island on: IslandLook's real markup (server-rendered with the agent's look
// choices, test/islandlook.fixture.json), between the island part's own rows and its screen-share row, as
// Settings.svelte lays them out (checked against its source below). The page's real hiding code runs over it.
const VOID = new Set(['area', 'base', 'br', 'col', 'embed', 'hr', 'img', 'input', 'link', 'meta', 'source', 'track', 'wbr']);
// html: what svelte/server renders, as the little DOM markRows needs (tags, id, class, data-anchor, text)
function parseHTML(html: string): El[] {
  const top = new El('ROOT', '', ''), stack: { el: El; text: string[] }[] = [{ el: top, text: [] }];
  const attr = (a: string, n: string) => new RegExp(`\\s${n}="([^"]*)"`).exec(a)?.[1] ?? '';
  let h = html;
  for (let was = ''; was !== h;) { was = h; h = h.replace(/<!--[\s\S]*?-->/g, ''); } // till none is left
  for (const m of h.matchAll(/<(\/?)([a-zA-Z][\w:-]*)((?:\s+[^\s=>\/]+(?:="[^"]*")?)*)\s*(\/?)>|([^<]+)/g)) {
    if (m[5] !== undefined) { for (const s of stack) s.text.push(m[5]); continue; }
    const [, close, tag, attrs, self] = m;
    if (close) {
      const done = stack.pop()!;
      Object.assign(done.el, { textContent: done.text.join('') });
      if (done.el.tagName !== tag.toUpperCase()) throw new Error(`</${tag}> closes <${done.el.tagName}>`);
      continue;
    }
    const anchor = attr(attrs, 'data-anchor');
    const el = new El(tag.toUpperCase(), attr(attrs, 'id'), attr(attrs, 'class'), [], anchor ? { 'data-anchor': anchor } : {});
    stack[stack.length - 1].el.children.push(el);
    if (!self && !VOID.has(tag.toLowerCase())) stack.push({ el, text: [] });
  }
  if (stack.length !== 1) throw new Error('unclosed tags');
  return top.children;
}
const ringRow = createRawSnippet(() => ({ render: () => '<div class="row" id="s-i-batt"><span class="grow">Battery ring</span></div>' })); // Settings.svelte ringRow
function islandLook(mac: boolean): El[] {
  lookCache.choices = choicesOf(served);
  try {
    const isl = islandOf({ island: { media: true } } as any);
    return parseHTML(render(IslandLook, { props: { isl, mac, win: !mac, set: () => {}, ring: mac ? undefined : ringRow } }).body);
  } finally { lookCache.choices = null; }
}
function islandPage(mac: boolean) {
  const own = (n: number) => Array.from({ length: n }, () => row('', [], { 'data-anchor': 'i-media' }));
  return page([
    group([...own(2), row('i-hide'), row('i-snooze')]), // the island: Include this PC and Pop up on new songs (i-media is the page's switch), Hide after, Snooze
    ...islandLook(mac),
    h3('i-place'), group([row(), row()]), // Placement
    h3(), group([row('i-calls')]), // Cards
    h3(), group([row('i-share')]), // Screen shares (Privacy's row, on the island's page)
  ]);
}
const all = (e: El): El[] => [e, ...e.children.flatMap(all)];
const rowsOf = (p: El) => all(p).filter((e) => e.classList.contains('row') || e.tagName === 'H3');
describe('the Island page, rendered', () => {
  test('Settings lays out the island’s part and its screen-share row as this test does', () => {
    expect([...idsIn(snippetBody('island'), 'island')]).toEqual(['i-media', 'i-hide', 'i-snooze', 'i-batt', 'i-place', 'i-calls']);
    expect(snippetBody('island')).toContain('<IslandLook {isl} mac={host.mac} win={host.win} set={setIsland} ring={host.win ? ringRow : undefined} />');
    expect([...idsIn(snippetBody('islandShare'), 'islandShare')]).toEqual(['i-share']);
    expect(pagePlan('feature:island', win, here)).toEqual(['island', 'islandShare']);
  });
  test.each([['Windows', WIN, win], ['Mac', MAC, mac]] as const)('on %s, with the island on, every row of it shows', (_, host, items) => {
    const p = islandPage(host.mac), ids = all(p).map((e) => e.id).filter(Boolean).map((x) => x.slice(2));
    // what IslandLook rendered: its look rows (a Mac has no status, listen or battery rows)
    expect(ids).toEqual(expect.arrayContaining(['i-look', 'i-rest', 'i-player', 'i-shortcuts', 'i-answers', 'i-width', 'i-colour']));
    expect(['i-status', 'i-listen', 'i-batt'].filter((a) => ids.includes(a))).toEqual(host.mac ? [] : ['i-status', 'i-listen', 'i-batt']);
    const m = pageMarks('feature:island', items, here, new Set(), host.mac ? 'darwin' : 'windows');
    markRows(p, m.off, m.keep, m.title);
    const hidden = rowsOf(p).filter((e) => e.hidden).map((e) => e.id || (e.textContent || '').trim().slice(0, 40));
    expect(hidden).toEqual([]);
    for (const a of anchorsOf(items.filter((i) => i.feat === 'island'))) if (a !== 'i-media') expect(ids, a).toContain(a); // every island row of the index is on it
    expect(rowsOf(p).map((e) => (e.textContent || '').trim())).toEqual(expect.arrayContaining([expect.stringMatching(/^Show the time/), expect.stringMatching(/^How it opens/),
      expect.stringMatching(/^Accent/), expect.stringMatching(/^Corners/)])); // rows of no anchor of their own, under the look's headings
  });
  test('the island turned off hides all of it (the check above can fail)', () => {
    const p = islandPage(false), m = pageMarks('feature:island', win, here, new Set(['island']), 'windows');
    markRows(p, m.off, m.keep, m.title);
    expect(rowsOf(p).filter((e) => !e.hidden).map((e) => e.id || (e.textContent || '').trim().slice(0, 30))).toEqual([]);
  });
  test('How it opens stays with At rest, not with the battery ring drawn above it', () => {
    const p = islandPage(false);
    markRows(p, new Set(['i-batt']));
    const opens = rowsOf(p).find((e) => (e.textContent || '').trim().startsWith('How it opens'))!;
    expect([opens.hidden, rowsOf(p).find((e) => e.id === 's-i-batt')!.hidden]).toEqual([false, true]);
  });
});

// Settings hides rows only through pageMarks: no second list of rows to hide in the page.
describe('one place hides rows', () => {
  test('Settings hands markRows what pageMarks says, and nothing else', () => {
    expect([...settingsSrc.matchAll(/markRows\(([^)]*)\)/g)].map((m) => m[1])).toEqual(['pb, m.off, m.keep, m.title']);
    expect(settingsSrc).toContain('const m = pageMarks(shown, allItems, here, offNow(), host.os, adv.on);');
    for (const f of renderTree()) if (!f.endsWith('Settings.svelte')) expect(readFileSync(f, 'utf8'), f).not.toMatch(/from '[./]*lib\/pagerows'|data-hide/);
  });
  // A row drawn only on Windows is in WIN_ONLY, so a Mac's and Linux's search don't offer it; its markup says "win",
  // not "not a Mac" (Linux isn't Windows either).
  test('a row drawn only on Windows is one of WIN_ONLY, and only Windows draws it', () => {
    const bad: string[] = [];
    for (const f of renderTree()) {
      const text = readFileSync(f, 'utf8'), name = f.split('/src/')[1];
      for (const m of text.matchAll(/s-([a-z][a-z0-9-]*)["']/g)) {
        const conds = ifsAt(text, m.index!).filter((x) => !x.inElse).map((x) => x.c.trim());
        const winOnly = conds.some((c) => /^(host\.)?win$/.test(c)), notMac = conds.some((c) => /^!(host\.)?mac$/.test(c));
        if (winOnly && !WIN_ONLY.has(m[1])) bad.push(`${name}: s-${m[1]} is drawn on Windows only but isn’t in WIN_ONLY`);
        if (notMac && WIN_ONLY.has(m[1])) bad.push(`${name}: s-${m[1]} is in WIN_ONLY but drawn on Linux too ({#if !mac})`);
      }
    }
    expect(bad).toEqual([]);
  });
});
