// SPDX-License-Identifier: GPL-3.0-or-later
// Phone ↔ PC media (PROTOCOL 29): link state from the server, the per-kind state machine, polling, request bodies,
// the camera stream (20.6 records through the screen viewer's parser), rotation and screenshot settings.
import { expect, test } from 'vitest';
import {
  LINK_OFF, absPath, cableHint, camConfig, isDefaultFolder, linkBody, linkStateOf, linkStep, linkText, normRotation, otherFacing, pollEvery,
  folderPrefsOf, keepsCamera, rotatedSize, rotationTransform, snapshotName, unavailable, webcamText, webcamUi, type LinkEv, type LinkInfo, type LinkUi,
} from '../src/lib/medialink';
import { videoParser, type VRec } from '../src/screen/stream';

const NO_WEBCAM = { supported: false, ready: false, name: 'OBS Virtual Camera', hint: '' };
test('linkStateOf: checks the reply, drops unknown kinds', () => {
  expect(linkStateOf(null)).toEqual({ cable: '', loopback: false, webcam: NO_WEBCAM, links: {} });
  const s = linkStateOf({
    cable: 'CABLE Input', loopback: true,
    links: { mic: { on: true, waiting: true, since: '2026-11-05T10:00:00Z' }, listen: { on: false, waiting: true, low: true }, camera: { on: false, waiting: false, error: 'Denied on Pixel 8' },
      webcam: { on: true }, speakers: 'yes' },
  });
  expect(s.cable).toBe('CABLE Input');
  expect(s.loopback).toBe(true);
  expect(s.links).toEqual({
    mic: { on: true, waiting: false, since: '2026-11-05T10:00:00Z' }, // on wins over waiting
    listen: { on: false, waiting: true, low: true },
    camera: { on: false, waiting: false, error: 'Denied on Pixel 8' },
  });
  expect(linkStateOf({ cable: 5, links: [] })).toEqual({ cable: '', loopback: false, webcam: NO_WEBCAM, links: {} });
});

test('linkStateOf: the camera as this PC’s webcam, checked and clipped', () => {
  const s = linkStateOf({
    webcam: { supported: true, ready: false, name: 'n'.repeat(200), hint: 'h'.repeat(999) },
    links: { camera: { on: true, webcam: true }, mic: { on: true, webcam: true } },
  });
  expect(s.webcam).toEqual({ supported: true, ready: false, name: 'n'.repeat(100), hint: 'h'.repeat(300) });
  expect(s.links).toEqual({ camera: { on: true, waiting: false, webcam: true }, mic: { on: true, waiting: false } }); // only a camera
  expect(linkStateOf({ webcam: { ready: true } }).webcam).toEqual(NO_WEBCAM); // ready means nothing where it isn't supported
  expect(linkStateOf({ webcam: { supported: true, ready: 'yes', name: 5 } }).webcam).toEqual({ ...NO_WEBCAM, supported: true });
  expect(linkStateOf({ links: { camera: { on: true, webcam: 1 } } }).links.camera).toEqual({ on: true, waiting: false });
});

const run = (evs: LinkEv[], from: LinkUi = LINK_OFF) => evs.reduce(linkStep, from);
const srv = (info: LinkInfo | undefined): LinkEv => ({ t: 'server', info, phone: 'Pixel 8' });

test('linkStep: start → waiting → on → stop', () => {
  let s = run([{ t: 'start' }]);
  expect(s.phase).toBe('starting');
  expect(run([srv(undefined)], s).phase).toBe('starting'); // a poll can't override a request in flight
  s = run([{ t: 'started' }], s);
  expect(s.phase).toBe('waiting');
  expect(run([srv({ on: false, waiting: true })], s).phase).toBe('waiting');
  s = run([srv({ on: true, waiting: false, since: 'T' })], s);
  expect(s).toEqual({ phase: 'on', since: 'T', low: undefined });
  s = run([{ t: 'stop' }], s);
  expect(s.phase).toBe('stopping');
  expect(run([srv({ on: true, waiting: false })], s).phase).toBe('stopping');
  expect(run([{ t: 'stopped' }], s).phase).toBe('off');
});

test('linkStep: errors, timeouts, phone-side stops, links started elsewhere', () => {
  // POST failed (409 no cable)
  const e = run([{ t: 'start' }, { t: 'failed', error: cableHint('Desk PC') }]);
  expect(e).toMatchObject({ phase: 'error', error: expect.stringContaining('VB-CABLE on Desk PC') });
  expect(run([srv(undefined)], e)).toBe(e); // stays until retried or dismissed
  expect(run([{ t: 'dismiss' }], e).phase).toBe('off');
  // the ticket ran out / the phone refused without an error
  expect(run([{ t: 'start' }, { t: 'started' }, srv({ on: false, waiting: false })])).toMatchObject({ phase: 'error', error: 'Pixel 8 didn’t start it' });
  // …but not the camera: its viewer says why (and closing it while waiting stops it)
  expect(run([{ t: 'started' }, { t: 'server', info: undefined, phone: 'Pixel 8', kind: 'camera' }], { phase: 'starting' }).phase).toBe('off');
  // the phone's own Stop (DELETE /api/phone/link/{kind}) with a reason
  expect(run([srv({ on: true, waiting: false }), srv({ on: false, waiting: false, error: 'Android 9 can’t share its audio' })])).toMatchObject({ phase: 'error', error: 'Android 9 can’t share its audio' });
  // a running link that just ends goes off quietly
  expect(run([srv({ on: true, waiting: false }), srv(undefined)]).phase).toBe('off');
  // started by the phone or the island: shows as on
  expect(run([srv({ on: true, waiting: false, low: true })])).toMatchObject({ phase: 'on', low: true });
  // "started" after a stop raced it is ignored
  expect(run([{ t: 'stop' }, { t: 'started' }]).phase).toBe('stopping');
  // dismiss only clears errors; Low data survives the round trip
  expect(run([{ t: 'dismiss' }], { phase: 'on' }).phase).toBe('on');
  expect(run([{ t: 'start' }, { t: 'started' }, { t: 'stop' }, { t: 'stopped' }], { phase: 'off', low: true }).low).toBe(true);
});

test('webcamUi: off, waiting, on, and which row says what went wrong', () => {
  const on: LinkInfo = { on: true, waiting: false }, cam: LinkUi = { phase: 'on' };
  expect(webcamUi(LINK_OFF, undefined, '')).toEqual({ camera: LINK_OFF, webcam: { phase: 'off' } });
  // started to be the webcam: waiting → on
  expect(webcamUi({ phase: 'starting' }, undefined, 'asked').webcam.phase).toBe('waiting');
  expect(webcamUi({ phase: 'waiting' }, { on: false, waiting: true }, 'asked').webcam.phase).toBe('waiting');
  expect(webcamUi(cam, on, 'asked').webcam.phase).toBe('waiting');
  expect(webcamUi(cam, { ...on, webcam: true }, 'asked').webcam.phase).toBe('on');
  expect(webcamUi(cam, { ...on, webcam: true }, '').webcam.phase).toBe('on'); // made that elsewhere
  // started only to be seen
  expect(webcamUi({ phase: 'waiting' }, { on: false, waiting: true }, '').webcam.phase).toBe('off');
  expect(webcamUi(cam, on, '').webcam.phase).toBe('off');
  // the camera goes on without being the webcam: the webcam's row says why
  expect(webcamUi(cam, { ...on, error: 'It ended' }, 'on')).toEqual({ camera: cam, webcam: { phase: 'error', error: 'It ended' } });
  // it never ran, or ended: one row says why
  const err: LinkUi = { phase: 'error', error: 'Denied on Pixel 8' };
  expect(webcamUi(err, undefined, 'asked')).toEqual({ camera: { phase: 'off', low: undefined }, webcam: { phase: 'error', error: 'Denied on Pixel 8' } });
  expect(webcamUi(err, undefined, 'on').webcam.phase).toBe('error');
  expect(webcamUi(err, undefined, '')).toEqual({ camera: err, webcam: { phase: 'off' } });
});

test('keepsCamera: closing its window leaves the webcam on', () => {
  expect(keepsCamera({ on: true, waiting: false, webcam: true }, '')).toBe(true);
  expect(keepsCamera({ on: false, waiting: true }, 'asked')).toBe(true);
  expect(keepsCamera({ on: false, waiting: true }, '')).toBe(false);
  expect(keepsCamera({ on: true, waiting: false }, 'on')).toBe(false); // no longer the webcam
  expect(keepsCamera(undefined, 'asked')).toBe(false);
});

test('webcamText: plain words for every state', () => {
  const w = { supported: true, ready: true, name: 'OBS Virtual Camera', hint: '' };
  expect(webcamText({ phase: 'off' }, w, 'Pixel 8', 'this PC').label).toBe('Use Pixel 8 as this PC’s webcam');
  expect(webcamText({ phase: 'on' }, w, 'Pixel 8', 'this PC').sub).toBe('Pick “OBS Virtual Camera” as the camera in your call app');
  expect(webcamText({ phase: 'error', error: 'It ended' }, w, 'Pixel 8', 'this PC').sub).toBe('It ended');
  expect(webcamText({ phase: 'off' }, { ...w, ready: false, hint: 'Install OBS Studio' }, 'Pixel 8', 'this PC').sub).toBe('Install OBS Studio');
  expect(webcamText({ phase: 'off' }, { ...w, ready: false }, '', '').sub).toBe('Needs OBS Studio on this PC');
  expect(linkText('camera', 'Pixel 8', 'this PC').sub).not.toMatch(/webcam/);
});

test('pollEvery: fast while asking, slower while running', () => {
  expect(pollEvery([{ phase: 'off' }, { phase: 'waiting' }])).toBe(1500);
  expect(pollEvery([{ phase: 'starting' }])).toBe(1500);
  expect(pollEvery([{ phase: 'on' }, { phase: 'error' }])).toBe(4000);
  expect(pollEvery([{ phase: 'off' }, { phase: 'error' }])).toBe(15000);
  expect(pollEvery([])).toBe(15000);
});

test('linkBody and wording', () => {
  expect(linkBody('listen', 'start', { low: true })).toEqual({ kind: 'listen', op: 'start', low: true });
  expect(linkBody('mic', 'start', { low: true })).toEqual({ kind: 'mic', op: 'start' });
  expect(linkBody('camera', 'switch', { facing: 'front' })).toEqual({ kind: 'camera', op: 'switch', facing: 'front' });
  expect(linkBody('camera', 'torch', { on: true })).toEqual({ kind: 'camera', op: 'torch', on: true });
  expect(linkBody('camera', 'torch')).toEqual({ kind: 'camera', op: 'torch', on: false });
  expect(linkBody('camera', 'start', { webcam: true, facing: 'back' })).toEqual({ kind: 'camera', op: 'start', webcam: true, facing: 'back' });
  expect(linkBody('camera', 'start')).toEqual({ kind: 'camera', op: 'start' });
  expect(linkBody('mic', 'start', { webcam: true, facing: 'back' })).toEqual({ kind: 'mic', op: 'start' });
  expect(linkBody('camera', 'webcam', { on: true })).toEqual({ kind: 'camera', op: 'webcam', on: true });
  expect(linkBody('camera', 'webcam')).toEqual({ kind: 'camera', op: 'webcam', on: false });
  expect(cableHint('Desk PC')).toBe('Install VB-CABLE on Desk PC (free, vb-audio.com/Cable), then pick “CABLE Output” as the microphone in your call app');
  expect(linkText('mic', 'Pixel 8', 'Desk PC').label).toBe('Use Pixel 8 as Desk PC’s mic');
  expect(linkText('listen', 'Pixel 8', 'Desk PC').label).toBe('Play Desk PC’s audio on Pixel 8');
  expect(linkText('speakers', 'Pixel 8', 'Desk PC').label).toBe('Play Pixel 8’s audio here');
  expect(linkText('camera', 'Pixel 8', 'Desk PC').label).toBe('Open Pixel 8’s camera');
  expect(unavailable('mic', { cable: '', loopback: true }, 'Desk PC')).toContain('VB-CABLE');
  expect(unavailable('mic', { cable: 'CABLE Input', loopback: false }, 'Desk PC')).toBe('');
  expect(unavailable('listen', { cable: '', loopback: false }, 'Desk PC')).toBe('Desk PC can’t capture what it plays');
  expect(unavailable('camera', { cable: '', loopback: false }, 'Desk PC')).toBe('');
  expect(unavailable('mic', null, 'Desk PC')).toBe('');
});

// ---- camera stream: the screen viewer's 20.6 parser, camera config fields ----
const be32 = (n: number) => [(n >>> 24) & 255, (n >>> 16) & 255, (n >>> 8) & 255, n & 255];
const rec = (type: number, flags: number, p: number[]) => [79, 86, type, flags, ...be32(p.length), ...p];
const js = (o: unknown) => [...new TextEncoder().encode(JSON.stringify(o))];

test('camera records parse with the screen viewer’s videoParser', () => {
  const cfg = { codec: 'avc1.42e01f', w: 1280, h: 720, fps: 30, kbps: 2500, encoder: 'c2.android.avc.encoder', hw: true, facing: 'back', torch: false, rotation: 90, torchAvailable: true };
  const all = new Uint8Array([...rec(1, 0, js(cfg)), ...rec(2, 1, [...be32(1234), 0, 0, 0, 1, 0x67, 0x42]), ...rec(0, 0, []), ...rec(2, 0, [...be32(1267), 0, 0, 1, 0x41])]);
  for (const step of [1, 3, 7, all.length]) {
    const got: VRec[] = [];
    const feed = videoParser((r) => got.push(r));
    for (let i = 0; i < all.length; i += step) feed(all.subarray(i, i + step));
    expect(got.map((r) => r.type)).toEqual([1, 2, 0, 2]);
    const c = camConfig((got[0] as Extract<VRec, { type: 1 }>).config);
    expect(c).toMatchObject({ codec: 'avc1.42e01f', w: 1280, h: 720, facing: 'back', torch: false, torchAvailable: true, rotation: 90 });
    const k = got[1] as Extract<VRec, { type: 2 }>;
    expect([k.key, k.ms, [...k.data]]).toEqual([true, 1234, [0, 0, 0, 1, 0x67, 0x42]]);
  }
  expect(() => videoParser(() => {})(new Uint8Array([79, 84, 1, 0, 0, 0, 0, 0]))).toThrow(); // not "OV"
});

test('camConfig: missing or odd fields', () => {
  expect(camConfig({ codec: 'avc1.42e01f', w: 640, h: 480 })).toMatchObject({ facing: 'back', torch: false, torchAvailable: false, rotation: 0 });
  expect(camConfig({ codec: 'x', w: 1, h: 1, facing: 'front', torch: true, rotation: '270' } as never)).toMatchObject({ facing: 'front', torch: true, rotation: 270 });
  expect(otherFacing('front')).toBe('back');
  expect(otherFacing('back')).toBe('front');
});

test('rotation: normRotation, rotatedSize, rotationTransform', () => {
  expect([0, 90, 180, 270, 360, -90, 450, 89, 'x', null].map(normRotation)).toEqual([0, 90, 180, 270, 0, 270, 90, 90, 0, 0]);
  expect(rotatedSize(1280, 720, 0)).toEqual({ w: 1280, h: 720 });
  expect(rotatedSize(1280, 720, 90)).toEqual({ w: 720, h: 1280 });
  expect(rotatedSize(1280, 720, 180)).toEqual({ w: 1280, h: 720 });
  expect(rotatedSize(1280, 720, 270)).toEqual({ w: 720, h: 1280 });
  // the frame's corners land on the rotated canvas's corners, turned clockwise
  const map = (m: number[], x: number, y: number) => [m[0] * x + m[2] * y + m[4], m[1] * x + m[3] * y + m[5]];
  const w = 1280, h = 720;
  const corners = (rot: 0 | 90 | 180 | 270) => { const m = rotationTransform(rot, w, h); return [map(m, 0, 0), map(m, w, 0), map(m, w, h), map(m, 0, h)]; };
  expect(corners(0)).toEqual([[0, 0], [w, 0], [w, h], [0, h]]);
  // 90° cw: top-left → top-right of a h×w canvas, top-right → bottom-right
  expect(corners(90)).toEqual([[h, 0], [h, w], [0, w], [0, 0]]);
  expect(corners(180)).toEqual([[w, h], [0, h], [0, 0], [w, 0]]);
  expect(corners(270)).toEqual([[0, w], [0, 0], [h, 0], [h, w]]);
});

test('snapshotName: safe file names', () => {
  const at = new Date(2026, 10, 5, 9, 4, 3);
  expect(snapshotName('Pixel 8', at)).toBe('Pixel 8 camera 2026-11-05 09-04-03.png');
  expect(snapshotName('a/b:c*?"<>|', at)).toBe('a b c camera 2026-11-05 09-04-03.png');
  expect(snapshotName('', at)).toBe('Phone camera 2026-11-05 09-04-03.png');
  expect(snapshotName('Phone. ', at)).toBe('Phone camera 2026-11-05 09-04-03.png');
  expect(snapshotName('Pixel\u202egnp.exe', at)).toBe('Pixel gnp.exe camera 2026-11-05 09-04-03.png');
});

test('where files are saved', () => {
  expect(folderPrefsOf(null)).toEqual({ folder: '', defaultFolder: '' });
  const p = folderPrefsOf({ folder: 'C:\\Users\\a\\Downloads\\Orbit', defaultFolder: 'C:\\Users\\a\\Downloads\\Orbit', on: true });
  expect(p).toEqual({ folder: 'C:\\Users\\a\\Downloads\\Orbit', defaultFolder: 'C:\\Users\\a\\Downloads\\Orbit' });
  expect(isDefaultFolder(p)).toBe(true);
  expect(isDefaultFolder({ ...p, folder: 'D:\\Shots' })).toBe(false);
  expect(isDefaultFolder({ ...p, folder: '' })).toBe(true);
  expect(['C:\\Shots', 'd:/x', '\\\\nas\\share\\x', '/home/a', 'Shots', '..\\x', ''].map(absPath)).toEqual([true, true, true, true, false, false, false]);
});

