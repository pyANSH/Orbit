// SPDX-License-Identifier: GPL-3.0-or-later
import { describe, expect, it } from 'vitest';
import {
  addDays, buildFilters, cardImage, condText, dayOf, filterChips, filterText, groupKey, groupRows, monthGrid, moveDay, parseCond, parseLit,
  propKey, propLabel, valueForKey, valueOf, withValue, type BaseRow,
} from '../src/lib/bases';
import { viewKind } from '../src/lib/bases';
import { splitEmbeds, renderMarkdown } from '../src/lib/markdown';

describe('filter chips', () => {
  it('reads simple conditions', () => {
    expect(parseCond('status == "done"')).toEqual({ prop: 'status', op: '==', value: 'done' });
    expect(parseCond("note.status != 'to do'")).toEqual({ prop: 'note.status', op: '!=', value: 'to do' });
    expect(parseCond('priority >= 2')).toEqual({ prop: 'priority', op: '>=', value: 2 });
    expect(parseCond('urgent == true')).toEqual({ prop: 'urgent', op: '==', value: true });
    expect(parseCond('due < -1.5')).toEqual({ prop: 'due', op: '<', value: -1.5 });
    expect(parseCond('labels.contains("orbit")')).toEqual({ prop: 'labels', op: 'contains', value: 'orbit' });
    expect(parseCond('cover == null')).toEqual({ prop: 'cover', op: '==', value: null });
  });
  it('leaves anything else alone', () => {
    for (const s of ['file.inFolder("Tasks")', 'due < today()', 'a == b', 'status == "x" && b == 1', 'x.isEmpty()', '!done', 'status == "unterminated'])
      expect(parseCond(s)).toBeNull();
  });
  it('writes back what it reads', () => {
    for (const s of ['status == "done"', 'priority > 3', 'urgent != false', 'labels.contains("a \\"b\\"")', 'x <= null'])
      expect(condText(parseCond(s)!)).toBe(s);
    expect(condText({ prop: 'title', op: '==', value: 'say "hi"' })).toBe('title == "say \\"hi\\""');
    expect(parseCond(condText({ prop: 'title', op: '==', value: 'say "hi"' }))?.value).toBe('say "hi"');
  });
  it('parses literals', () => {
    expect(parseLit('"a\\nb"')).toBe('a\nb');
    expect(parseLit("'it\\'s'")).toBe("it's");
    expect(parseLit('12')).toBe(12);
    expect(parseLit('nope')).toBeUndefined();
  });
  it('makes chips from a string, an and list, and shows or / not read-only', () => {
    expect(filterChips(undefined)).toEqual({ chips: [], editable: true });
    const one = filterChips('status == "done"');
    expect(one.editable).toBe(true);
    expect(one.chips[0].cond).toEqual({ prop: 'status', op: '==', value: 'done' });
    const and = filterChips({ and: ['file.inFolder("T")', 'x > 1', { or: ['a == 1', 'b == 2'] }] });
    expect(and.editable).toBe(true);
    expect(and.chips.map((c) => !!c.cond)).toEqual([false, true, false]);
    expect(and.chips[2].text).toBe('a == 1 || b == 2');
    const or = filterChips({ or: ['a == 1', { and: ['b == 2', 'c == 3'] }] });
    expect(or.editable).toBe(false);
    expect(or.chips).toHaveLength(1);
    expect(or.chips[0].text).toBe('a == 1 || (b == 2 && c == 3)');
    expect(filterText({ not: ['a == 1'] })).toBe('!(a == 1)');
  });
  it('builds filters from chip items, keeping complex ones', () => {
    expect(buildFilters([])).toBeUndefined();
    expect(buildFilters(['', null])).toBeUndefined();
    const keep = { or: ['a == 1'] };
    expect(buildFilters(['x == 1', keep])).toEqual({ and: ['x == 1', keep] });
  });
});

describe('properties', () => {
  it('maps ids to front matter keys', () => {
    expect(propKey('status')).toBe('status');
    expect(propKey('note.status')).toBe('status');
    expect(propKey('file.name')).toBeNull();
    expect(propKey('formula.overdue')).toBeNull();
  });
  it('labels by displayName, then the column, then the id', () => {
    const base = { properties: { status: { displayName: 'State' } } };
    expect(propLabel('note.status', base)).toBe('State');
    expect(propLabel('due', base, [{ id: 'due', name: 'Due date', type: 'date' }])).toBe('Due date');
    expect(propLabel('note.x')).toBe('x');
    expect(propLabel('file.name')).toBe('Name');
  });
  it('reads and changes row values', () => {
    const r: BaseRow = { path: 'a.md', title: 'A', props: { status: 'todo' }, values: { 'note.status': 'todo', 'file.name': 'a' }, mtime: 0, hash: '' };
    expect(valueOf(r, 'note.status')).toBe('todo');
    expect(valueOf({ ...r, values: {} }, 'status')).toBe('todo');
    const n = withValue(r, 'status', 'done');
    expect(n.props.status).toBe('done');
    expect(n.values['note.status']).toBe('done');
    expect(n.values.status).toBe('done');
    expect(r.props.status).toBe('todo'); // not changed in place
    expect(withValue(r, 'status', null).props.status).toBeUndefined();
  });
});

describe('groups', () => {
  type R = { id: number; v: unknown };
  const rows: R[] = [{ id: 1, v: 'doing' }, { id: 2, v: null }, { id: 3, v: 'todo' }, { id: 4, v: 'zeta' }, { id: 5, v: 'alpha' }, { id: 6, v: 'todo' }];
  it('keys values', () => {
    expect(groupKey(null)).toBe('');
    expect(groupKey('')).toBe('');
    expect(groupKey(['a', 'b'])).toBe('a, b');
    expect(groupKey(3)).toBe('3');
    expect(groupKey(true)).toBe('true');
  });
  it('orders known keys first, then the rest sorted, no value last; keeps empty columns', () => {
    const g = groupRows(rows, (r) => r.v, ['todo', 'doing', 'done']);
    expect(g.map((x) => x.key)).toEqual(['todo', 'doing', 'done', 'alpha', 'zeta', '']);
    expect(g[0].rows.map((r) => r.id)).toEqual([3, 6]);
    expect(g[2].rows).toEqual([]);
    expect(g.at(-1)!.rows.map((r) => r.id)).toEqual([2]);
  });
  it('drops empty groups for tables, and reverses the rest when descending', () => {
    expect(groupRows(rows, (r) => r.v, ['todo', 'done'], false).map((x) => x.key)).toEqual(['todo', 'alpha', 'doing', 'zeta', '']);
    expect(groupRows(rows, (r) => r.v, [], false, true).map((x) => x.key)).toEqual(['zeta', 'todo', 'doing', 'alpha', '']);
  });
  it('keeps the order the agent answers (a view’s groupOrder), then what the board adds', () => {
    const agent = ['zeta', 'todo', 'doing', 'alpha', ''], options = ['todo', 'doing', 'done'];
    expect(groupRows(rows, (r) => r.v, [...agent, ...options]).map((x) => x.key)).toEqual(['zeta', 'todo', 'doing', 'alpha', 'done', '']);
  });
  it('gives the value that puts a row in a group', () => {
    expect(valueForKey('', 'select')).toBeNull();
    expect(valueForKey('done', 'select')).toBe('done');
    expect(valueForKey('3', 'number')).toBe(3);
    expect(valueForKey('true', 'checkbox')).toBe(true);
    expect(valueForKey('a, b', 'multi')).toEqual(['a', 'b']);
  });
});

describe('view types', () => {
  it('shows Obsidian’s kanban as the board, and leaves the other names alone', () => {
    expect(viewKind('kanban')).toBe('board');
    for (const t of ['board', 'table', 'cards', 'calendar', 'map']) expect(viewKind(t)).toBe(t);
  });
});

describe('calendar', () => {
  it('lays out whole weeks from Monday', () => {
    const g = monthGrid(2026, 11, 1, new Date(2026, 11, 19)); // December 2026: starts on a Tuesday
    expect(g).toHaveLength(5);
    expect(g[0][0]).toMatchObject({ date: '2026-11-30', inMonth: false, day: 30 });
    expect(g[0][1]).toMatchObject({ date: '2026-12-01', inMonth: true });
    expect(g.flat().filter((d) => d.inMonth)).toHaveLength(31);
    expect(g.flat().find((d) => d.today)?.date).toBe('2026-12-19');
    expect(g[0][5].weekend && g[0][6].weekend && !g[0][0].weekend).toBe(true);
    expect(g.at(-1)!.at(-1)!.date).toBe('2027-01-03');
  });
  it('starts on Sunday when asked, and handles six-week months', () => {
    const g = monthGrid(2026, 7, 0, new Date(2020, 0, 1)); // August 2026 starts on a Saturday
    expect(g).toHaveLength(6);
    expect(g[0][6].date).toBe('2026-08-01');
    expect(g.flat().some((d) => d.today)).toBe(false);
    expect(monthGrid(2027, 1, 1)).toHaveLength(4); // February 2027 starts on a Monday, 28 days
  });
  it('reads and moves dates, keeping the time', () => {
    expect(dayOf('2026-12-03')).toBe('2026-12-03');
    expect(dayOf('2026-12-03T09:30')).toBe('2026-12-03');
    expect(dayOf(['2026-01-02'])).toBe('2026-01-02');
    expect(dayOf('soon')).toBeNull();
    expect(dayOf(null)).toBeNull();
    expect(moveDay('2026-12-03T09:30', '2026-12-05')).toBe('2026-12-05T09:30');
    expect(moveDay(null, '2026-12-05')).toBe('2026-12-05');
    expect(addDays('2026-12-31', 1)).toBe('2027-01-01');
    expect(addDays('2026-03-01', -1)).toBe('2026-02-28');
  });
});

describe('card pictures', () => {
  it('finds a picture as a note does', () => {
    expect(cardImage('[[cover.png]]', 'Books/Dune.md')).toBe('Books/cover.png');
    expect(cardImage('![[cover.jpg|300]]', 'Books/Dune.md')).toBe('Books/cover.jpg');
    expect(cardImage('Files/pics/a.webp', 'Books/Dune.md')).toBe('Files/pics/a.webp');
    expect(cardImage('../Files/a%20b.png', 'Books/Dune.md')).toBe('Files/a b.png');
    expect(cardImage('![x](./c.png)', 'Books/Dune.md')).toBe('Books/c.png');
    expect(cardImage(['cover.png'], 'Dune.md')).toBe('cover.png');
  });
  it('never loads web pictures or other files', () => {
    expect(cardImage('https://example.com/a.png', 'a.md')).toBeNull();
    expect(cardImage('notes.pdf', 'a.md')).toBeNull();
    expect(cardImage('x.svg', 'a.md')).toBeNull();
    expect(cardImage('../../a.png', 'a.md')).toBeNull();
    expect(cardImage(3, 'a.md')).toBeNull();
  });
});

describe('```base blocks in notes', () => {
  it('becomes a placeholder at the top level, split out with its source', () => {
    const src = '# T\n\nBefore\n\n```base\nfilters: \'status == "x" && a < b\'\nviews:\n  - type: table\n```\n\nAfter';
    const parts = splitEmbeds(renderMarkdown(src));
    expect(parts).toHaveLength(3);
    expect(parts[0].html).toContain('Before');
    expect(parts[1].base).toBe('filters: \'status == "x" && a < b\'\nviews:\n  - type: table');
    expect(parts[2].html).toContain('After');
  });
  it('stays code inside a quote and on paper; text that looks like the marker is escaped', () => {
    expect(splitEmbeds(renderMarkdown('> ```base\n> views: []\n> ```'))).toHaveLength(1);
    expect(renderMarkdown('```base\nviews: []\n```', { print: true })).toContain('<pre');
    const fake = splitEmbeds(renderMarkdown('<div class="base-embed" data-base="x"></div>'));
    expect(fake).toHaveLength(1);
    expect(splitEmbeds('')).toEqual([{ html: '' }]);
  });
});
