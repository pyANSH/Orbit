// SPDX-License-Identifier: GPL-3.0-or-later
// Shown features in groups (lib/featuregroups.ts): the shared table (lib/shared/features.json "shownFeatures" and
// "featureGroups") against the agent's switches, a shown feature's state and switch, the Features page's two parts, a
// group's "Turn all", the sidebar, and first-run setup's pick and the switch calls it makes.
import { describe, expect, test } from 'vitest';
import data from '../src/lib/shared/features.json';
import { FEATURES, FEATURE_UI, featuresHere } from '../src/lib/features';
import {
  ALWAYS_ON, EVERYDAY, FEATURE_GROUPS, NOTES, QUICK_PICKS, ROW_FEATURES, SHOWN, chosenOf, featuresPage, missingOf, groupOf, groupState, groupsHere, isOn, notesOf,
  partWords, partsOf, pickOf, rowNeeded, sameSet, setsUp, setupChanges, shownById, shownChanges, shownHere, shownNotes, shownOf, sidebar,
  startChoice, toggleGroup, turnAll, WHOLE, NO_PAGE, hasPage,
} from '../src/lib/featuregroups';

const ids = (gs: { id: string; features: { id: string }[] }[]) => Object.fromEntries(gs.map((g) => [g.id, g.features.map((f) => f.id)]));
const set = (...x: string[]) => new Set(x);
const winIds = featuresHere('windows').map((f) => f.id);
const qp = (id: string) => QUICK_PICKS.find((p) => p.id === id)!;
const sorted = (s: Set<string>) => [...s].sort();
const win = (id: string) => shownById('windows', id)!;
// a fresh install (server/features.go and config defaults): most parts on; voice, Ask Claude, dictation, the downloads
// watcher, other computers' screens, the shared mouse, Screenshots to devices, calls and phone notifications off
const fresh = set('voice', 'dictation', 'claude', 'downloads', 'screen', 'sharemouse', 'pc-shots', 'calls', 'notifications', 'home', 'commands'); // Home and Commands are off until turned on, like the agent's default

describe('the shared table', () => {
  test('every part is in exactly one shown feature (or always on, with no row), and every shown feature is in exactly one group', () => {
    const parts = SHOWN.flatMap((s) => s.parts);
    expect([...parts, ...ALWAYS_ON].sort()).toEqual(FEATURES.map((f) => f.id).sort());
    expect(new Set(parts).size).toBe(parts.length);
    const inGroups = FEATURE_GROUPS.flatMap((g) => g.features);
    expect([...inGroups].sort()).toEqual(SHOWN.map((s) => s.id).sort());
    expect(new Set(inGroups).size).toBe(inGroups.length);
    for (const f of FEATURES) if (!ALWAYS_ON.includes(f.id)) expect(groupOf(f.id), f.id).not.toBe('');
    expect([...ALWAYS_ON]).toEqual(['downloads']);
  });
  test('a shown feature’s id is one of its parts (old links keep working), its main parts are parts, and none sets up first', () => {
    for (const s of SHOWN) {
      expect(s.parts, s.id).toContain(s.id);
      for (const m of s.main) expect(s.parts, `${s.id}: ${m}`).toContain(m);
      for (const m of s.main) expect(FEATURE_UI[m]?.setup, `${s.id}: ${m} sets up first, so its switch couldn’t turn it on`).toBeFalsy();
      if (s.parts.length > 1) { expect(s.name, s.id).toBeTruthy(); expect(s.line, s.id).toBeTruthy(); }
    }
  });
  test('names and groups as planned', () => {
    const names = Object.fromEntries(shownHere('windows').map((f) => [f.id, f.name]));
    expect(names).toMatchObject({ clipboard: 'Clipboard', files: 'Files and photos', notifications: 'Notifications', find: 'Find my devices', media: 'Media',
      screen: 'Screens and control', coding: 'Coding and power', voice: 'Voice', automation: 'Automations', agents: 'AI agents', calls: 'Calls and texts', island: 'Island' });
    expect(Object.fromEntries(FEATURE_GROUPS.map((g) => [g.id, g.features]))).toEqual({
      everyday: ['clipboard', 'files', 'find', 'media'], phone: ['notifications', 'calls', 'phone-mic'], screens: ['screen'],
      desk: ['island', 'quick-search', 'automation'], notes: ['notes'], voice: ['voice', 'meetings'], dev: ['agents', 'coding', 'commands'], home: ['home'],
    });
  });
  test('groups: unique ids, in the dashboard’s order, plain words', () => {
    expect(FEATURE_GROUPS.map((g) => g.id)).toEqual(['everyday', 'phone', 'screens', 'desk', 'notes', 'voice', 'dev', 'home']);
    expect(FEATURE_GROUPS.map((g) => g.name)).toEqual(['Everyday', 'Your phone on your PC', 'Screens', 'Desk tools', 'Notes', 'Voice and meetings', 'For developers', 'Home']);
    for (const g of FEATURE_GROUPS) {
      expect(g.line, g.id).toMatch(/^[A-Z].*\.$/);
      expect(`${g.name} ${g.line}`, g.id).not.toMatch(/!|\bpack\b|\bmodule|\bconfig|\bpart\b|\bmerged\b/i);
      expect(g.icon, g.id).not.toBe('other');
    }
    for (const s of SHOWN) expect(`${s.name || ''} ${s.line || ''}`, s.id).not.toMatch(/!|\bpack\b|\bmodule|\bpart\b|\bmerged\b/i);
  });
  test('For developers says what it gives', () => {
    const dev = FEATURE_GROUPS.find((g) => g.id === 'dev')!;
    expect(dev.line).toMatch(/AI agents/);
    expect(dev.line).toMatch(/calls on your phone/);
    expect(dev.line).toMatch(/MCP/);
    expect(dev.line).not.toMatch(/extensions/); // removed in 5.1
  });
  test('the file keeps "features" as it was, with the new keys beside it', () => {
    expect(Object.keys(data)).toEqual(['features', 'alwaysOn', 'shownFeatures', 'featureGroups']);
  });
});

describe('the shown features a computer has', () => {
  test('Windows: parts here, main parts here; Media is its sync part, so that is what its switch turns on', () => {
    const w = Object.fromEntries(shownHere('windows').map((f) => [f.id, [f.parts.join(' '), f.main.join(' ')]]));
    expect(w).toMatchObject({
      clipboard: ['clipboard clip-history', 'clipboard clip-history'], files: ['files screenshots pc-shots', 'files screenshots pc-shots'],
      notifications: ['notifications', 'notifications'], find: ['find alerts', 'find alerts'], media: ['sync', 'sync'],
      screen: ['phone-screen screen remote sharemouse', 'phone-screen screen remote sharemouse'], voice: ['voice dictation claude', ''],
      automation: ['automation calendar', 'automation calendar'],
    });
    expect(shownHere('windows').flatMap((f) => f.parts).sort()).toEqual(winIds.filter((id) => !ALWAYS_ON.includes(id)).sort());
  });
  test('a Mac and Linux have voice, dictation and Ask Claude, as Windows does', () => {
    expect(shownById('darwin', 'voice')!.parts).toEqual(['voice', 'dictation', 'claude']);
    expect(shownById('linux', 'voice')!.parts).toEqual(['voice', 'dictation', 'claude']);
  });
  test('words: the feature’s own, a computer’s where it has them, a single part’s when it has none', () => {
    expect(win('media').line).toMatch(/others pause/);
    expect(win('calls').name).toBe('Calls and texts');
    expect(win('island').line).toBe(featuresHere('windows').find((f) => f.id === 'island')!.line);
    expect(shownById('darwin', 'screen')!.icon).toBe('monitor');
    expect(partWords('find', 'windows').name).not.toBe(win('find').name); // the page doesn’t say the same thing twice
    expect(partWords('sharemouse', 'darwin').line).toMatch(/Mac/);
  });
  test('shownOf and partsOf', () => {
    expect(shownOf('clip-history')).toBe('clipboard');
    expect(shownOf('sharemouse')).toBe('screen');
    expect(shownOf('sync')).toBe('media');
    expect(shownOf('voice')).toBe('voice');
    expect(shownOf('nope')).toBe('nope');
    expect(partsOf('media')).toEqual(['media', 'sync']);
    expect(partsOf('clip-history')).toEqual(['clip-history']);
  });
});

describe('a shown feature’s state and switch', () => {
  test('on while any of its parts is on', () => {
    expect(isOn(win('clipboard'), set('clipboard'))).toBe(true);
    expect(isOn(win('clipboard'), set('clipboard', 'clip-history'))).toBe(false);
    expect(isOn(win('screen'), fresh)).toBe(true); // phone screens and the remote are on, the shared mouse off
    expect(isOn(win('voice'), fresh)).toBe(false);
  });
  test('on: its main parts that are off; off: every part that is on', () => {
    expect(shownChanges(win('clipboard'), set('clipboard', 'clip-history'), true)).toEqual([{ id: 'clipboard', on: true }, { id: 'clip-history', on: true }]);
    expect(shownChanges(win('files'), set('files', 'screenshots', 'pc-shots'), true)).toEqual([{ id: 'files', on: true }, { id: 'screenshots', on: true }, { id: 'pc-shots', on: true }]);
    expect(shownChanges(win('screen'), set('remote', 'sharemouse'), true)).toEqual([{ id: 'remote', on: true }, { id: 'sharemouse', on: true }]); // one switch for all of it
    expect(shownChanges(win('screen'), set('remote', 'screen'), false)).toEqual([{ id: 'phone-screen', on: false }, { id: 'sharemouse', on: false }]);
    expect(shownChanges(win('files'), set('pc-shots'), false)).toEqual([{ id: 'files', on: false }, { id: 'screenshots', on: false }]);
    // Undo is the same list the other way: exactly what was on comes back
    const before = set('pc-shots', 'clip-history');
    const off = shownChanges(win('files'), before, false);
    const after = new Set([...before, ...off.map((c) => c.id)]);
    expect(sorted(new Set([...after].filter((x) => !off.some((c) => c.id === x))))).toEqual(sorted(before));
  });
  test('a page with one switch says which part is off alone, by the parts this computer has', () => {
    expect([...WHOLE].every((id) => SHOWN.some((s) => s.id === id))).toBe(true);
    expect(missingOf(win('screen'), set('sharemouse'))).toEqual(['sharemouse']);
    expect(missingOf(win('screen'), set())).toEqual([]);
    expect(missingOf(win('screen'), set(...win('screen').parts))).toEqual([]); // all off is off, not partly on
  });
  test('Voice sets up part by part; the others switch at once', () => {
    expect(setsUp(win('voice'))).toBe(true);
    expect(shownChanges(win('voice'), fresh, true)).toEqual([]);
    for (const f of shownHere('windows').filter((x) => x.id !== 'voice' && x.id !== 'commands')) expect(setsUp(f), f.id).toBe(false);
    expect(setsUp(win('commands'))).toBe(true); // Commands asks first: its page says what turning it on means
    expect(shownChanges(win('voice'), set(), false)).toEqual([{ id: 'voice', on: false }, { id: 'dictation', on: false }, { id: 'claude', on: false }]);
  });
  test('notes carry over from the main parts, once each', () => {
    for (const [id, ns] of Object.entries(NOTES)) {
      expect(FEATURES.map((f) => f.id), id).toContain(id);
      for (const n of ns) expect(n.text, id).toMatch(/^[A-Z][^.!]*$/);
    }
    expect(notesOf('sharemouse', 'darwin')).toEqual(['Asks for Accessibility and Input Monitoring']);
    expect(shownNotes(shownById('darwin', 'screen')!, 'darwin')).toContain('Asks for Accessibility and Input Monitoring'); // the shared mouse comes with it
    expect(shownNotes(win('files'), 'windows')).toEqual(['Needs a permission on your phone']);
    expect(shownNotes(win('screen'), 'windows')).toContain('Phone screens need an Android phone');
    expect(shownNotes(win('automation'), 'windows')).toEqual(['Needs a permission on your phone']);
    expect(shownNotes(win('voice'), 'windows')).toEqual(['Downloads a speech model once', 'Uses about 300 MB of memory while on', 'Sets itself up when you turn it on',
      'Needs Claude Code on this computer', 'Questions go to your own Claude account']);
  });
});

describe('the groups a computer shows', () => {
  test('Windows: its shown features only, in each group’s order, no group empty', () => {
    expect(ids(groupsHere('windows'))).toEqual({
      everyday: ['clipboard', 'files', 'find', 'media'], phone: ['notifications', 'calls'], screens: ['screen'],
      desk: ['island', 'quick-search', 'automation'], notes: ['notes'], voice: ['voice', 'meetings'], dev: ['agents', 'coding', 'commands'], home: ['home'],
    });
  });
  test('Linux drops what it doesn’t have', () => {
    const l = ids(groupsHere('linux'));
    expect(Object.keys(l)).toEqual(['everyday', 'phone', 'screens', 'desk', 'notes', 'voice', 'dev', 'home']);
    expect(l.desk).toEqual(['quick-search', 'automation']); // no island on Linux
    expect(l.voice).toEqual(['voice', 'meetings']);
    expect(l.dev).toEqual(['agents', 'commands']); // no Coding mode on Linux
  });
  test('no group is shown empty', () => {
    for (const os of ['windows', 'darwin', 'linux']) for (const g of groupsHere(os)) expect(g.features.length, `${os} ${g.id}`).toBeGreaterThan(0);
  });
});

describe('the Features page', () => {
  test('fresh install after setup’s basics: Everyday on, the rest to add', () => {
    const off = new Set(winIds.filter((id) => !pickOf(qp('basics'), 'windows').has(id)));
    const p = featuresPage('windows', off);
    expect(ids(p.on)).toEqual({ everyday: ['clipboard', 'files', 'find', 'media'] });
    expect(p.add.map((g) => g.id)).toEqual(['phone', 'screens', 'desk', 'notes', 'voice', 'dev', 'home']);
  });
  test('a fresh install, nothing picked: many on', () => {
    const p = featuresPage('windows', fresh);
    expect(ids(p.add)).toEqual({ phone: ['notifications', 'calls'], voice: ['voice'], dev: ['commands'], home: ['home'] });
    expect(ids(p.on).screens).toEqual(['screen']);
  });
  test('a shown feature partly on is on; everything on: nothing to add', () => {
    expect(ids(featuresPage('windows', set('clip-history')).on).everyday).toContain('clipboard');
    expect(featuresPage('windows', set('push', 'media')).add).toEqual([]);
    expect(featuresPage('windows', new Set()).on.flatMap((g) => g.features).length).toBe(shownHere('windows').length);
  });
  test('Turn all on leaves out what sets up first; Turn all off takes what is on', () => {
    const voice = groupsHere('windows').find((g) => g.id === 'voice')!;
    const off = set('voice', 'dictation', 'meetings', 'claude');
    expect(turnAll(voice, off, true)).toEqual({ features: ['meetings'], changes: [{ id: 'meetings', on: true }] });
    expect(turnAll(voice, off, false)).toEqual({ features: [], changes: [] });
    const every = groupsHere('windows').find((g) => g.id === 'everyday')!;
    expect(turnAll(every, set('clip-history', 'sync'), false).changes.map((c) => c.id)).toEqual(['clipboard', 'files', 'screenshots', 'pc-shots', 'find', 'alerts']);
    expect(turnAll(every, set('clipboard', 'clip-history', 'sync'), true)).toEqual({ features: ['clipboard', 'media'],
      changes: [{ id: 'clipboard', on: true }, { id: 'clip-history', on: true }, { id: 'sync', on: true }] });
  });
});

describe('the sidebar', () => {
  test('the shown features that are on, under their groups, in order; a group with nothing on isn’t listed', () => {
    const s = sidebar('windows', fresh);
    expect(s.map((g) => g.id)).toEqual(['everyday', 'screens', 'desk', 'notes', 'voice', 'dev']);
    expect(s.find((g) => g.id === 'voice')!.features.map((f) => f.name)).toEqual(['Meetings']);
    expect(s[0]).toEqual({ id: 'everyday', name: 'Everyday', features: [
      { id: 'files', name: 'Files and photos', icon: 'folder' }] });
  });
  test('a feature that is only a switch isn’t listed: it stays in Features, on', () => {
    for (const id of NO_PAGE) {
      expect(hasPage(id)).toBe(false);
      expect(sidebar('windows', new Set()).flatMap((g) => g.features.map((f) => f.id))).not.toContain(id);
      expect(featuresPage('windows', new Set()).on.flatMap((g) => g.features.map((f) => f.id))).toContain(id);
    }
    expect(hasPage('clip-history')).toBe(false);
    expect(hasPage('files')).toBe(true);
    // Calls and Notifications held only their switch: a plain toggle in Features on every computer
    for (const os of ['windows', 'darwin']) for (const id of ['calls', 'notifications']) {
      expect(hasPage(id), id).toBe(false);
      expect(sidebar(os, new Set()).flatMap((g) => g.features.map((f) => f.id)), `${os} ${id}`).not.toContain(id);
    }
  });
  test('a feature turned off goes; one partly on stays', () => {
    const before = sidebar('windows', new Set());
    const after = sidebar('windows', set('files', 'screenshots', 'pc-shots'));
    expect(before[0].features.map((f) => f.id)).toContain('files');
    expect(after[0].features.map((f) => f.id)).not.toContain('files');
    expect(sidebar('windows', set('files'))[0].features.map((f) => f.id)).toContain('files');
    expect(sidebar('windows', new Set(winIds))).toEqual([]);
  });
  test('a Mac and Linux list only what they have', () => {
    expect(sidebar('linux', new Set()).flatMap((g) => g.features.map((f) => f.id))).not.toContain('island');
    expect(sidebar('darwin', new Set()).flatMap((g) => g.features.map((f) => f.id))).toContain('voice');
  });
});

describe('setup: what to use Orbithread for', () => {
  const groups = groupsHere('windows');
  const g = (id: string) => groups.find((x) => x.id === id)!;
  test('quick picks, as sets of the agent’s switches', () => {
    expect(QUICK_PICKS.map((p) => p.label)).toEqual(['Just the basics', 'Everything', 'I’m a developer']);
    expect(sorted(pickOf(qp('basics'), 'windows'))).toEqual(['alerts', 'clip-history', 'clipboard', 'files', 'find', 'pc-shots', 'screenshots', 'sync']);
    expect(pickOf(qp('all'), 'windows').size).toBe(winIds.length - ALWAYS_ON.length);
    expect(sorted(pickOf(qp('dev'), 'windows'))).toEqual(['agents', 'alerts', 'clip-history', 'clipboard', 'coding', 'commands', 'files', 'find', 'pc-shots', 'quick-search', 'screenshots', 'sync']);
    expect(pickOf(qp('dev'), 'linux').has('quick-search')).toBe(true); // Linux has Quick search (the Orbit window's search)
    expect(pickOf(qp('dev'), 'linux').has('coding')).toBe(false); // Linux has no Coding mode
  });
  test('the first run starts on Everyday; run again starts from what’s on now', () => {
    expect(sorted(startChoice('windows', new Set(), true))).toEqual(sorted(pickOf(qp('basics'), 'windows')));
    const off = new Set(winIds.filter((id) => !['clipboard', 'island', 'notes'].includes(id)));
    expect(sorted(startChoice('windows', off, false))).toEqual(['clipboard', 'island', 'notes']);
  });
  test('group cards: all, some or none by shown feature; a click drops a picked group, takes an unpicked one', () => {
    const c = set('island', 'clip-history');
    expect(groupState(g('desk'), c)).toBe('some');
    expect(groupState(g('everyday'), c)).toBe('some'); // Clipboard is chosen by its history
    expect(chosenOf(g('everyday'), c).map((f) => f.name)).toEqual(['Clipboard']);
    expect(groupState(g('notes'), c)).toBe('none');
    expect(groupState(g('notes'), set('notes'))).toBe('all');
    expect(sorted(toggleGroup(g('desk'), c))).toEqual(['clip-history']);
    expect(sorted(toggleGroup(g('screens'), new Set()))).toEqual(['phone-screen', 'remote', 'screen', 'sharemouse']);
    expect(sorted(toggleGroup(g('voice'), new Set()))).toEqual(['claude', 'dictation', 'meetings', 'voice']); // Voice: each sets up later
    expect(sorted(toggleGroup(g('screens'), set('screen', 'sharemouse')))).toEqual([]); // dropping takes every part
    expect(sameSet(set('a', 'b'), set('b', 'a'))).toBe(true);
    expect(sameSet(set('a'), set('a', 'b'))).toBe(false);
  });
  test('first run, nothing touched: Everyday on, every other part off, what is always on left alone', () => {
    const start = startChoice('windows', fresh, true);
    const r = setupChanges('windows', fresh, start, start, true);
    expect(r.changes.filter((c) => c.on).map((c) => c.id)).toEqual(['pc-shots']); // the one part of Everyday a fresh install has off
    expect(r.changes.map((c) => c.id)).not.toContain('downloads');
    expect(r.changes.filter((c) => !c.on).map((c) => c.id).sort()).toEqual(winIds.filter((id) => !fresh.has(id) && !start.has(id)).sort());
    expect(r.later).toEqual([]);
  });
  test('first run, "I’m a developer": its parts on, the others off', () => {
    const start = startChoice('windows', fresh, true);
    const r = setupChanges('windows', fresh, start, pickOf(qp('dev'), 'windows'), true);
    expect(r.changes.filter((c) => c.on).map((c) => c.id)).toEqual(['pc-shots']);
    expect(r.changes.filter((c) => !c.on).map((c) => c.id)).toContain('island');
    expect(r.changes.map((c) => c.id)).not.toContain('quick-search');
    expect(r.changes.map((c) => c.id)).not.toContain('agents');
  });
  test('first run, "Everything": all on, except what sets up first, which waits for Settings', () => {
    const start = startChoice('windows', fresh, true);
    const r = setupChanges('windows', fresh, start, pickOf(qp('all'), 'windows'), true);
    expect(r.changes.every((c) => c.on)).toBe(true);
    expect(r.changes.map((c) => c.id)).toEqual(['pc-shots', 'notifications', 'screen', 'sharemouse', 'calls', 'home']);
    expect(r.later).toEqual(['voice', 'dictation', 'claude', 'commands']);
    for (const id of r.later) expect(FEATURE_UI[id].setup, id).toBeTruthy();
  });
  test('run again, nothing touched: nothing changes, even what the pick doesn’t cover', () => {
    const off = set('island', 'voice', 'dictation', 'claude', 'meetings');
    const start = startChoice('windows', off, false);
    expect(setupChanges('windows', off, start, new Set(start), false)).toEqual({ changes: [], later: [] });
  });
  test('run again: only the groups the person changed move', () => {
    const off = set('island', 'voice', 'dictation', 'claude', 'meetings', 'notes');
    const start = startChoice('windows', off, false);
    // drop Desk tools (partly on), take Notes
    const choice = toggleGroup(g('notes'), toggleGroup(g('desk'), start));
    const r = setupChanges('windows', off, start, choice, false);
    expect(r.changes).toEqual([
      { id: 'automation', on: false }, { id: 'calendar', on: false }, { id: 'quick-search', on: false }, { id: 'notes', on: true },
    ]);
    // a group picked again after dropping it takes its main parts: the one that was off comes on, the rest stay
    const again = toggleGroup(g('desk'), toggleGroup(g('desk'), start));
    expect(setupChanges('windows', off, start, again, false).changes).toEqual([{ id: 'island', on: true }]);
  });
  test('run again, applied twice: the second time has nothing to do', () => {
    const off = set('notes');
    const start = startChoice('windows', off, false);
    const choice = toggleGroup(g('notes'), start);
    const r = setupChanges('windows', off, start, choice, false);
    expect(r.changes).toEqual([{ id: 'notes', on: true }]);
    expect(setupChanges('windows', new Set(), start, choice, false).changes).toEqual([]);
  });
});

describe('setup page 1: the rows the picked parts need', () => {
  test('a row Orbithread itself needs, or one not listed, always shows', () => {
    for (const id of ['firewall', 'autostart', 'os.mic', 'os.screen', 'mic', 'notifications', 'accessibility', 'something-new']) expect(rowNeeded(id, new Set()), id).toBe(true);
    for (const [id, owners] of Object.entries(ROW_FEATURES)) for (const f of owners) if (f) expect(FEATURES.map((x) => x.id), `${id}: ${f}`).toContain(f);
  });
  test('a row only some parts need shows while one of them is picked', () => {
    const table = { 'mic': ['voice', 'meetings'], screen: ['', 'screen'] };
    expect(rowNeeded('os.mic', set('clipboard'), table)).toBe(false);
    expect(rowNeeded('mic', set('meetings'), table)).toBe(true);
    expect(rowNeeded('os.screen', new Set(), table)).toBe(true);
    expect(rowNeeded('firewall', new Set(), table)).toBe(true);
  });
  test('Everyday is the always-useful group', () => {
    expect(EVERYDAY).toBe(FEATURE_GROUPS[0].id);
  });
});
