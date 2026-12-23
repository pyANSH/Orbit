// SPDX-License-Identifier: GPL-3.0-or-later
// Meeting routines (src/lib/meetroutines.ts, PROTOCOL 66): routines and hand-offs made safe, a row's kind and hand-off,
// the templates and checks, recordings' names.
import { describe, expect, it } from 'vitest';
import { cancellable, isWebLink, jobChip, jobOne, kindBadges, linkLabel, meetingRoutineOf, newRoutine, recordingOk, routineChip, routineChoices, routineFor, routineOne, routineProblem,
  routinesOf, settleActs, TEMPLATES, testWindowLabel, testWindowsOf, tidy, titleFromFile, whenWords, type Routine } from '../src/lib/meetroutines';
import { matches, meetingOne } from '../src/lib/meetings';

describe('routines and hand-offs made safe', () => {
  it('keeps well-formed routines with defaults', () => {
    const r = routinesOf({ routines: [null, { id: '' }, { id: 'r1', name: 'Fix', when: 'nonsense', project: '/home/u/shop' }, { id: 'r2', on: false, autoHand: false, when: 'test' }],
      jobs: [{ id: 'm:r1', meeting: 'm', state: 'taken', issues: [1, 2] }, { id: 'm2:r1', title: 'Shop test', state: '??', issues: 4 }, { state: 'done' }],
      agentPrompt: 'Call meeting_job_take.' });
    expect(r.routines.map((x) => [x.id, x.on, x.when, x.autoHand])).toEqual([['r1', true, 'all', true], ['r2', false, 'test', false]]);
    expect(r.jobs.map((j) => [j.id, j.title, j.state, j.issues])).toEqual([['m:r1', 'm', 'taken', 2], ['m2:r1', 'Shop test', 'waiting', 4]]);
    expect(r.agentPrompt).toBe('Call meeting_job_take.');
    expect(routinesOf(null)).toEqual({ routines: [], jobs: [], agentPrompt: '' });
    expect(routineOne([])).toBeNull();
    expect(jobOne({ id: 7 })).toBeNull();
  });

  it('a row’s hand-off keeps only web links', () => {
    const r = meetingRoutineOf({ id: 'm:r1', routineName: 'Fix', state: 'partial', links: ['https://github.com/a/b/pull/12', 'javascript:alert(1)', 'file:///c', 3], fixed: 4, total: 5 })!;
    expect(r.links).toEqual(['https://github.com/a/b/pull/12']);
    expect(meetingRoutineOf(null)).toBeNull();
    expect(isWebLink('http://x/y')).toBe(true);
    expect(isWebLink('https://x/ y')).toBe(false);
    expect(linkLabel('https://github.com/a/b/pull/12')).toBe('PR #12');
    expect(linkLabel('https://gitlab.com/a/b/-/merge_requests/3')).toBe('PR #3');
    expect(linkLabel('https://example.com/run/9/')).toBe('example.com/run/9');
  });

  it('the meetings list reads kind, imported and routine, absent or not', () => {
    const plain = meetingOne({ id: 'a' })!;
    expect([plain.kind, plain.imported, plain.routine]).toEqual(['meeting', false, null]);
    const t = meetingOne({ id: 'b', title: 'Checkout', kind: 'test', imported: true, routine: { id: 'b:r1', routineName: 'Fix what testing found', state: 'waiting' } })!;
    expect(t.kind).toBe('test');
    expect(kindBadges(t)).toEqual(['Test', 'Imported']);
    expect(kindBadges(plain)).toEqual([]);
    expect(matches(t, 'test session fix')).toBe(true);
    expect(matches(plain, 'test')).toBe(false);
  });
});

describe('words', () => {
  it('a hand-off’s chip', () => {
    expect(routineChip({ state: 'waiting', fixed: 0, total: 0 })).toEqual({ text: 'Waiting', tone: '' });
    expect(routineChip({ state: 'taken', fixed: 0, total: 5 }).text).toBe('With agent');
    expect(routineChip({ state: 'working', fixed: 0, total: 5 }).tone).toBe('busy');
    expect(routineChip({ state: 'done', fixed: 4, total: 5 })).toEqual({ text: 'Done 4 of 5', tone: 'ok' });
    expect(routineChip({ state: 'done', fixed: 0, total: 0 }).text).toBe('Done');
    expect(routineChip({ state: 'partial', fixed: 3, total: 5 })).toEqual({ text: 'Done 3 of 5 · needs you', tone: 'warn' });
    expect(routineChip({ state: 'failed', fixed: 0, total: 5 })).toEqual({ text: 'Needs you', tone: 'warn' });
    expect(cancellable('waiting') && cancellable('taken') && !cancellable('done') && !cancellable('cancelled')).toBe(true);
  });

  it('a routine’s line', () => {
    const r = { ...newRoutine('fix-tests', 'r1'), project: '/home/u/shop', titleHas: ' shop ' };
    expect(whenWords(r)).toBe('Test sessions · title has “shop” · /home/u/shop');
    expect(whenWords({ ...newRoutine('', 'r2'), autoHand: false })).toBe('All · no project folder yet · only when you hand it');
  });
});

describe('templates and checks', () => {
  it('templates fill name, when and instructions', () => {
    const fix = newRoutine('fix-tests', 'a'), agreed = newRoutine('do-agreed', 'b'), blank = newRoutine();
    expect([fix.name, fix.when, fix.on, fix.autoHand]).toEqual(['Fix what testing found', 'test', true, true]);
    expect([agreed.name, agreed.when]).toEqual(['Do what the meeting agreed', 'meetings']);
    expect(agreed.instructions).toMatch(/nothing to do/);
    expect(blank.name).toBe('');
    expect(blank.id).toMatch(/^r[a-z0-9]+$/);
    expect(TEMPLATES).toHaveLength(2);
  });

  it('a routine needs a name, a unique one and a full project path', () => {
    const r = { ...newRoutine('fix-tests', 'a'), project: 'C:\\code\\shop' };
    expect(routineProblem(r)).toBe('');
    expect(routineProblem({ ...r, project: '/home/u/shop' })).toBe('');
    expect(routineProblem({ ...r, project: '\\\\nas\\shop' })).toBe('');
    expect(routineProblem({ ...r, name: ' ' })).toMatch(/name/);
    expect(routineProblem(r, [{ ...r, id: 'b', name: 'fix what testing found ' }])).toMatch(/Another/);
    expect(routineProblem(r, [r])).toBe('');
    expect(routineProblem({ ...r, project: '' })).toMatch(/project folder/);
    expect(routineProblem({ ...r, project: 'shop' })).toMatch(/full path/);
    expect(tidy({ ...r, name: ' Fix ', project: ' /x ' })).toMatchObject({ name: 'Fix', project: '/x' });
  });

  it('recordings by name', () => {
    expect(['a.WAV', 'b.mp4', 'c.mkv', 'd.opus'].every(recordingOk)).toBe(true);
    expect(['a.txt', 'b', 'c.wav.exe'].some(recordingOk)).toBe(false);
    expect(titleFromFile('Shop_test  run.mov')).toBe('Shop test run');
    expect(titleFromFile('.mp3')).toBe('Recording');
  });
});

describe('the app to test', () => {
  it('lists the apps likely under test first, then minimised ones, then the tools', () => {
    const l = testWindowsOf({ windows: [
      { id: '1', title: 'orbit', app: 'T3 Code', tool: true },
      { id: '2', title: 'Old', app: 'Notepad', min: true },
      { id: '3', title: 'Orbithread', app: 'Orbithread' },
      { id: '', title: 'bad' }, 'junk',
      { id: '4', title: 'Shop', app: 'Microsoft Edge' },
    ] });
    expect(l.map((w) => w.id)).toEqual(['3', '4', '2', '1']);
    expect(testWindowsOf(null)).toEqual([]);
    expect(testWindowLabel(l[0])).toBe('Orbithread');
    expect(testWindowLabel(l[1])).toBe('Microsoft Edge: Shop');
    expect(testWindowLabel(l[2])).toBe('Notepad: Old (minimised)');
  });
});

describe('a hand-off that ended partial or failed', () => {
  it('says the same on the list, the meeting and the Routines dialog', () => {
    const row = meetingRoutineOf({ id: 'm:r1', state: 'partial', fixed: 4, total: 20 })!;
    const job = jobOne({ id: 'm:r1', state: 'partial', fixed: 4, issues: 20 })!;
    expect(routineChip(row)).toEqual({ text: 'Done 4 of 20 · needs you', tone: 'warn' });
    expect(jobChip(job)).toEqual(routineChip(row));
    expect(jobChip(jobOne({ id: 'm:r1', state: 'done', fixed: 5, issues: [1, 2, 3, 4, 5] })!).text).toBe('Done 5 of 5');
  });

  it('once dismissed, no longer needs you', () => {
    const row = meetingRoutineOf({ id: 'm:r1', state: 'partial', fixed: 4, total: 20, dismissed: true })!;
    expect(row.dismissed).toBe(true);
    expect(routineChip(row)).toEqual({ text: 'Partly done 4 of 20', tone: '' });
    expect(routineChip({ state: 'failed', fixed: 0, total: 0, dismissed: true })).toEqual({ text: 'Failed', tone: '' });
    expect(meetingRoutineOf({ id: 'x', dismissed: 'yes' })!.dismissed).toBe(false);
    expect(jobOne({ id: 'x', state: 'failed', dismissed: true })!.dismissed).toBe(true);
  });

  it('offers Mark done, Send back and Dismiss only then', () => {
    expect(settleActs({ state: 'partial' }).map((a) => a.do)).toEqual(['done', 'again', 'dismiss']);
    expect(settleActs({ state: 'failed', dismissed: true }).map((a) => a.do)).toEqual(['done', 'again']);
    expect(settleActs({ state: 'partial' })[1].label).toBe('Send back to the agent');
    for (const s of ['waiting', 'taken', 'working', 'done', 'cancelled'] as const) expect(settleActs({ state: s })).toEqual([]);
  });
});

describe('Hand to, when adding a recording or starting a test session', () => {
  const r = (id: string, on: boolean, when: Routine['when']) => ({ ...newRoutine('', id), name: id.toUpperCase(), on, when });
  it('offers every routine, the ones off too, on ones first', () => {
    expect(routineChoices([r('a', false, 'test'), r('b', true, 'all'), { ...r('c', true, 'meetings'), name: '' }])).toEqual([
      { id: 'b', label: 'B' }, { id: 'c', label: 'Untitled routine' }, { id: 'a', label: 'A (off)' }]);
    expect(routineChoices([])).toEqual([]);
  });

  it('a routine whose earlier hand-off needs you is still offered and picked', () => {
    // the hand-offs are not part of the choice at all: only the routines are
    const got = routinesOf({ routines: [{ id: 'fix', name: 'Fix', on: true, when: 'test', project: '/p' }], jobs: [{ id: 'm:fix', state: 'partial', fixed: 4, issues: 20 }] });
    expect(routineChoices(got.routines).map((c) => c.id)).toEqual(['fix']);
    expect(routineFor(got.routines, 'test')).toBe('fix');
  });

  it('picks the first routine on for test sessions, else for everything; none for a meeting', () => {
    expect(routineFor([r('a', false, 'test'), r('b', true, 'all'), r('c', true, 'test')], 'test')).toBe('c');
    expect(routineFor([r('a', false, 'test'), r('b', true, 'all')], 'test')).toBe('b');
    expect(routineFor([r('a', true, 'meetings')], 'test')).toBe('');
    expect(routineFor([r('c', true, 'test')], 'meeting')).toBe('');
  });
});
