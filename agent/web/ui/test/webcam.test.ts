// SPDX-License-Identifier: GPL-3.0-or-later
// This PC's camera as another PC's webcam (PROTOCOL 29.8): the server's answer, the states, who gets the switch, wording.
import { expect, test } from 'vitest';
import {
  PC_CAM_OFF, chosenCam, pcCamBusy, pcCamFor, pcCamInfoOf, pcCamPoll, pcCamSaid, pcCamShown, pcCamStep, pcCamText, webcamPick,
  type PcCam, type PcCamEv, type PcCamInfo,
} from '../src/lib/webcam';
import type { Device } from '../src/lib/types';

const NONE: PcCamInfo = { on: false, camera: '', error: '', supported: true, cameras: null };
const run = (evs: PcCamEv[], from: PcCam = { ...PC_CAM_OFF, supported: true }) => evs.reduce(pcCamStep, from);
const srv = (info: Partial<PcCamInfo> = {}): PcCamEv => ({ t: 'server', info: { ...NONE, ...info } });

test('pcCamInfoOf: checks the reply', () => {
  const none = { on: false, camera: '', error: '', supported: false, cameras: null };
  expect(pcCamInfoOf(null)).toEqual(none);
  expect(pcCamInfoOf({ on: 'yes', camera: 5, error: 5, supported: 1, cameras: {} })).toEqual(none);
  expect(pcCamInfoOf({ on: true, camera: 'c'.repeat(300), error: 'old', supported: true })).toEqual({ on: true, camera: 'c'.repeat(200), error: '', supported: true, cameras: null });
  expect(pcCamInfoOf({ on: false, camera: 'old', error: 'e'.repeat(400), supported: true })).toEqual({ ...NONE, error: 'e'.repeat(300) });
  expect(pcCamInfoOf({ cameras: [{ id: 'a', name: 'Webcam' }, { id: 'b' }, { name: 'no id' }, null, 'x'] }).cameras).toEqual([{ id: 'a', name: 'Webcam' }, { id: 'b', name: 'Camera' }]);
});

test('pcCamStep: starting waits for the other PC, polls can’t override it', () => {
  let s = run([{ t: 'start' }]);
  expect(s.phase).toBe('starting');
  expect(pcCamBusy(s)).toBe(true);
  s = run([srv({ cameras: [{ id: 'a', name: 'Webcam' }] }), srv({ error: 'old' })], s);
  expect(s).toMatchObject({ phase: 'starting', error: '', cameras: [{ id: 'a', name: 'Webcam' }] });
  s = run([{ t: 'started', camera: 'Webcam' }], s);
  expect(s).toMatchObject({ phase: 'on', camera: 'Webcam' });
  expect(run([srv({ on: true, camera: 'Webcam' })], s)).toEqual(s); // the cameras stay known
  s = run([{ t: 'stop' }, srv({ on: true })], s);
  expect(s.phase).toBe('stopping');
  expect(run([{ t: 'stopped' }], s)).toMatchObject({ phase: 'off', camera: '' });
});

test('pcCamStep: errors stay until the next try; what ended elsewhere shows', () => {
  const e = run([{ t: 'start' }, { t: 'failed', error: 'Laptop said no' }]);
  expect(e).toMatchObject({ phase: 'error', error: 'Laptop said no' });
  expect(run([srv()], e)).toEqual(e);
  expect(run([{ t: 'start' }], e)).toMatchObject({ phase: 'starting', error: '' });
  expect(run([srv({ on: true, camera: 'Webcam' })], e)).toMatchObject({ phase: 'on', error: '' });
  expect(run([{ t: 'failed', error: '' }]).error).toBe('Something went wrong');
  const on = run([srv({ on: true, camera: 'Webcam' })]);
  expect(run([srv()], on)).toMatchObject({ phase: 'off', camera: '' });
  expect(run([srv({ error: 'The camera was unplugged' })], on)).toMatchObject({ phase: 'error', error: 'The camera was unplugged' });
  expect(pcCamPoll(on)).toBeLessThan(pcCamPoll(e));
});

test('pcCamFor: another paired PC running Orbithread', () => {
  const d = (o: Partial<Device>) => ({ id: 'b', name: 'Laptop', kind: 'laptop', source: 'report', agent: true, ...o }) as Device;
  expect(pcCamFor(d({}), 'a')).toBe(true);
  expect(pcCamFor(d({ id: 'a' }), 'a')).toBe(false); // this PC
  expect(pcCamFor(d({ source: 'self' }), 'a')).toBe(false);
  expect(pcCamFor(d({ agent: false }), 'a')).toBe(false);
  expect(pcCamFor(d({ note: 'not paired' }), 'a')).toBe(false);
  expect(pcCamFor(null, 'a')).toBe(false);
});

test('pcCamShown, chosenCam: a PC with a camera, the one picked last if it is still here', () => {
  const cams = [{ id: 'a', name: 'Webcam' }, { id: 'b', name: 'BRIO' }];
  expect(pcCamShown(PC_CAM_OFF)).toBe(false);
  expect(pcCamShown(run([srv()]))).toBe(false); // not listed yet
  expect(pcCamShown(run([srv({ cameras: [] })]))).toBe(false);
  expect(pcCamShown(run([srv({ cameras: cams })]))).toBe(true);
  expect(pcCamShown(run([srv({ on: true })]))).toBe(true);
  expect(pcCamShown(run([srv({ supported: false, cameras: cams })]))).toBe(false);
  expect(chosenCam('b', cams)).toBe('b');
  expect(chosenCam('gone', cams)).toBe('');
  expect(chosenCam('b', null)).toBe('');
  expect(chosenCam(5, cams)).toBe('');
});

test('wording: what to pick where, and what the screen viewer says', () => {
  const off = run([]), starting = run([{ t: 'start' }]), on = run([{ t: 'started', camera: 'Webcam' }]), err = run([{ t: 'failed', error: 'Laptop said no' }]);
  expect(webcamPick()).toBe('Pick “OBS Virtual Camera” as the camera in your call app');
  expect(pcCamText(starting, 'Laptop', 'this PC')).toBe('Allow it on Laptop if it asks');
  expect(pcCamText(on, 'Laptop', 'this PC')).toBe('In your call app on Laptop, pick “OBS Virtual Camera”. Your microphone goes there while “Play Laptop’s sound on this PC” is on.');
  expect(pcCamText(err, 'Laptop', 'this PC')).toBe('Laptop said no');
  expect(pcCamSaid('off', off, 'Laptop')).toBe('');
  expect(pcCamSaid('off', starting, 'Laptop')).toBe('Allow it on Laptop if it asks');
  expect(pcCamSaid('starting', on, 'Laptop')).toBe('In your call app on Laptop, pick “OBS Virtual Camera”');
  expect(pcCamSaid('off', on, 'Laptop')).toBe(''); // it was on before this window opened
  expect(pcCamSaid('on', err, 'Laptop')).toBe('Laptop said no');
  expect(pcCamSaid('off', err, 'Laptop')).toBe('');
});
