// SPDX-License-Identifier: GPL-3.0-or-later
import { describe, expect, it } from 'vitest';
import { stateWords, throughWords } from '../src/lib/sharemouse';

describe('a PC that is online but not linked yet', () => {
  it('says Connecting, not Offline', () => {
    expect(stateWords({ state: 'linking', kind: 'pc', name: 'Z', around: true }).short).toBe('Connecting…');
  });
  it('is not called offline for a phone beside it', () => {
    const phone: any = { id: 'm', name: 'M', kind: 'phone', state: 'ready', place: { on: 'z', screen: 0, edge: 'right', at: 0 } };
    const sh: any = { screens: [{}], devices: [{ id: 'z', name: 'Z', kind: 'pc', state: 'linking' }, phone] };
    expect(throughWords(sh, phone)).toContain('can’t be used yet');
  });
});
