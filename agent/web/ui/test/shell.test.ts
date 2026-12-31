// SPDX-License-Identifier: GPL-3.0-or-later
import { describe, expect, it } from 'vitest';
import { barKey, fitBar, fullWindow, inboxContents, toggleTarget } from '../src/lib/shell';
import { parseSheetIntent, sheetIntent } from '../src/lib/launcher';

describe('the board bar', () => {
  it('closes the current area, switches to another, and preserves device ids containing colons', () => {
    const settings = barKey('settings', 'feature:coding');
    expect(toggleTarget(settings, 'settings')).toBe('');
    expect(toggleTarget(settings, 'inbox')).toBe('inbox');
    expect(barKey('settings', 'look')).toBe('customise');
    expect(barKey('inbox', 'phone')).toBe('inbox');
    expect(barKey('photos', 'a')).toBe('tools');
    expect(barKey('', '', 'acc:bt:a')).toBe('device:acc:bt:a');
  });

  it('six presses of the same device end on the board', () => {
    let current = '';
    for (let i = 0; i < 6; i++) {
      current = toggleTarget(current, 'device:desk');
      expect(current).toBe(i % 2 ? '' : 'device:desk');
    }
  });

  it('reserves the full window for setup and viewers', () => {
    for (const s of ['onboarding', 'screen', 'mirror', 'appwin', 'camera'] as const) expect(fullWindow(s)).toBe(true);
    for (const s of ['photos', 'notes', 'tour', 'home', 'settings', 'phoneapps'] as const) expect(fullWindow(s)).toBe(false);
  });

  it('sheds chip words, area words, spacing, search words, offline devices and finally all devices', () => {
    const order = ['icons', 'areas', 'compact', 'search', 'online', 'none'];
    for (let i = 0; i <= order.length; i++) {
      expect(fitBar(steps => steps.length === i)).toEqual(order.slice(0, i));
    }
    expect(fitBar(() => false)).toEqual(order);
  });
});

describe('Inbox', () => {
  it('combines both sources on All, leaving sessions out of filtered views', () => {
    expect(inboxContents('all', true, true)).toEqual({ selected: 'all', sessions: true, messages: true, notifications: true });
    for (const selected of ['question', 'report', 'alert'] as const) {
      expect(inboxContents(selected, true, true)).toEqual({ selected, sessions: false, messages: true, notifications: false });
    }
    expect(inboxContents('phone', true, true)).toEqual({ selected: 'phone', sessions: false, messages: false, notifications: true });
  });

  it('falls back to the remaining source when a switch changes', () => {
    expect(inboxContents('phone', true, false)).toEqual({ selected: 'all', sessions: true, messages: true, notifications: false });
    expect(inboxContents('report', false, true)).toEqual({ selected: 'all', sessions: false, messages: false, notifications: true });
  });

  it('passes the launcher’s Inbox request to the main window', () => {
    expect(parseSheetIntent(sheetIntent('inbox'))).toEqual({ sheet: 'inbox', arg: '' });
  });
});
