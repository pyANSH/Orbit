// SPDX-License-Identifier: GPL-3.0-or-later
import { expect, test } from 'vitest';
import { ACC_FORMS, drawing, formOf, lookImage, picOf, type AccForm } from '../src/lib/devicelook';

// The cases of ios/CoreTests/AccessoryFormTests.swift: both apps show the same drawing.
test('the name tells which one it is', () => {
  for (const [kind, name, want] of [
    ['earbuds', 'Alex’s AirPods Max', 'airPodsMax'], ['earbuds', 'Alex’s AirPods Pro', 'airPodsPro'],
    ['earbuds', 'AirPods', 'airPods'], ['earbuds', 'Galaxy Buds3', 'earbuds'], ['headphones', 'WH-1000XM5', 'headphones'],
    ['mouse', 'MX Master 3S', 'ergonomicMouse'], ['mouse', 'Magic Mouse', 'flatMouse'], ['mouse', 'M720', 'mouse'],
    ['other', 'Magic Trackpad', 'trackpad'], ['other', 'Play 75 BT1', 'keyboard'], ['controller', 'Xbox Wireless Controller', 'controller'],
    ['other', 'Thermometer', ''],
  ]) expect(formOf(kind, name), name).toBe(want);
});

test('a picture before the drawing, and the local relay for a computer', () => {
  for (const f of Object.keys(ACC_FORMS)) expect(drawing(f as AccForm), f).toContain(f);
  const mouse = { id: 'acc:bt:1/2', name: 'M720', kind: 'mouse', source: 'accessory' };
  expect(picOf(mouse)).toBe(drawing('mouse'));
  expect(picOf({ ...mouse, look: { form: 'tag' } })).toBe(drawing('tag'));
  expect(picOf({ ...mouse, look: { form: 'from a newer app' } })).toBe(drawing('mouse'));
  expect(picOf({ ...mouse, look: { form: 'tag', picture: 'p1' } })).toBe('/api/look/device/acc%3Abt%3A1%2F2/picture?v=p1');
  expect(picOf({ id: 'ph', kind: 'phone', source: 'report' })).toBe('');
  expect(picOf({ id: 'ph', kind: 'phone', source: 'report', look: { picture: 'p2' } })).toContain('/ph/picture?v=p2');
  expect(picOf({ id: 'pc', kind: 'pc', agent: true, look: { form: 'tower', picture: 'p3' } })).toBe('/api/look/pc/pc/picture?v=p3');
  expect(lookImage({id:'pc',source:'self',look:{wallpaper:'a/b'}},'wallpaper')).toBe('/api/look/wallpaper?v=a%2Fb');
  expect(lookImage({id:'ph',kind:'phone',look:{wallpaper:'w'}},'wallpaper')).toBe('/api/look/device/ph/wallpaper?v=w');
  expect(picOf({id:'other',agent:true,note:'not paired',look:{picture:'p'}})).toBe('');
});
