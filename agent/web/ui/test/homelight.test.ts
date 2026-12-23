// SPDX-License-Identifier: GPL-3.0-or-later
// Home lights with white LEDs, colour LEDs or both (PROTOCOL 54.11): which controls show, what each sends, the line.
import { describe, expect, test } from 'vitest';
import { brightnessCommand, colourCommand, deviceLine, lightApply, lightCaps, lightView, modeCommand, swatchHex, warmthCommand, warmthWord, type HomeDevice, type LightCaps } from '../src/lib/home';

const both: LightCaps = { dim: true, white: true, temp: true, colour: true };
const light = (state: Partial<NonNullable<HomeDevice['state']>>, kind = 'light'): HomeDevice =>
  ({ id: 'l', name: 'Lamp', kind, state: { id: 'l', online: true, on: true, ...state } });

describe('which controls a light shows', () => {
  test('white and colour, in white mode: the switch, brightness and warmth', () => {
    expect(lightView(light({ light: both, mode: 'white', brightness: 70, temp: 20 }))).toEqual({ modes: true, mode: 'white', brightness: true, warmth: true, colour: false });
  });
  test('white and colour, in colour mode: the switch, colour and brightness', () => {
    expect(lightView(light({ light: both, mode: 'colour', brightness: 45, color: { h: 200, s: 80, v: 45 } }))).toEqual({ modes: true, mode: 'colour', brightness: true, warmth: false, colour: true });
  });
  test('white and colour, in a scene: only the switch, neither pressed', () => {
    expect(lightView(light({ light: both, mode: 'scene' }))).toEqual({ modes: true, mode: '', brightness: false, warmth: false, colour: false });
  });
  test('white only never shows colour or the switch', () => {
    const v = lightView(light({ light: { dim: true, white: true, temp: true }, mode: 'white', brightness: 50, temp: 50, color: { h: 1, s: 1, v: 1 } }));
    expect(v).toEqual({ modes: false, mode: 'white', brightness: true, warmth: true, colour: false });
  });
  test('a dimmable white with no warmth: brightness only', () => {
    expect(lightView(light({ light: { dim: true, white: true }, mode: 'white', brightness: 50 }))).toEqual({ modes: false, mode: 'white', brightness: true, warmth: false, colour: false });
  });
  test('colour only never shows warmth, whatever mode it reports', () => {
    expect(lightView(light({ light: { dim: true, colour: true }, mode: 'white', temp: 30, color: { h: 1, s: 1, v: 1 } }))).toEqual({ modes: false, mode: 'colour', brightness: true, warmth: false, colour: true });
  });
  test('an older agent with no light field: guessed from the state', () => {
    expect(lightCaps(light({ brightness: 50, temp: 40 }))).toEqual({ dim: true, white: true, temp: true, colour: false });
    expect(lightCaps(light({ brightness: 50, color: { h: 1, s: 1, v: 1 } }))).toEqual({ dim: true, white: false, temp: false, colour: true });
    expect(lightView(light({ brightness: 50, temp: 40, color: { h: 1, s: 1, v: 1 }, mode: 'colour' }))?.mode).toBe('colour');
    expect(lightCaps(light({}, 'plug'))).toBeNull();
    expect(lightView(light({ on: false }, 'plug'))).toBeNull();
  });
});

describe('what each control sends', () => {
  test('the switch sends the mode', () => {
    expect(modeCommand('white')).toEqual({ mode: 'white' });
    expect(modeCommand('colour')).toEqual({ mode: 'colour' });
  });
  test('brightness, clamped to 1–100 (the agent puts it on the LEDs of the mode the light is in)', () => {
    expect(brightnessCommand(55.4)).toEqual({ brightness: 55 });
    expect(brightnessCommand(0)).toEqual({ brightness: 1 });
    expect(brightnessCommand(140)).toEqual({ brightness: 100 });
  });
  test('warmth, clamped to 0–100', () => {
    expect(warmthCommand(-3)).toEqual({ temp: 0 });
    expect(warmthCommand(66.6)).toEqual({ temp: 67 });
  });
  test('a colour keeps the brightness it is at', () => {
    expect(colourCommand('#ff0000', light({ brightness: 40 }))).toEqual({ color: { h: 0, s: 100, v: 40 } });
    expect(colourCommand('#0000ff', light({}))).toEqual({ color: { h: 240, s: 100, v: 100 } });
    expect(colourCommand('nope', light({}))).toBeNull();
  });
  test('the swatch shows the hue at full value, so a dim colour still reads', () => {
    expect(swatchHex({ h: 0, s: 100, v: 20 })).toBe('#ff0000');
    expect(swatchHex(undefined)).toBe('#ffffff');
  });
});

describe('the line under a light', () => {
  test('says the mode', () => {
    expect(deviceLine(light({ light: both, mode: 'white', brightness: 70, temp: 10 }))).toBe('On · 70% · warm white');
    expect(deviceLine(light({ light: both, mode: 'white', brightness: 70, temp: 50 }))).toBe('On · 70% · neutral white');
    expect(deviceLine(light({ light: both, mode: 'white', brightness: 70, temp: 90 }))).toBe('On · 70% · cool white');
    expect(deviceLine(light({ light: both, mode: 'colour', brightness: 45 }))).toBe('On · 45% · colour');
    expect(deviceLine(light({ light: both, mode: 'scene' }))).toBe('On · scene');
  });
  test('says nothing more for a light with one mode and no warmth', () => {
    expect(deviceLine(light({ light: { dim: true, white: true }, mode: 'white', brightness: 30 }))).toBe('On · 30%');
    expect(deviceLine(light({ light: { dim: true, colour: true }, mode: 'colour', brightness: 30 }))).toBe('On · 30%');
    expect(deviceLine(light({ light: { dim: true, white: true, temp: true }, mode: 'white', brightness: 30, temp: 0 }))).toBe('On · 30% · warm white');
  });
  test('nothing about the mode while off', () => {
    expect(deviceLine(light({ on: false, light: both, mode: 'colour', brightness: 45 }))).toBe('Off');
  });
  test('warmth words', () => {
    expect([warmthWord(0), warmthWord(33), warmthWord(34), warmthWord(66), warmthWord(67)]).toEqual(['warm', 'warm', 'neutral', 'neutral', 'cool']);
  });
});

describe('Apply sends the draft as one command', () => {
  const white = light({ light: both, mode: 'white', brightness: 70, temp: 20 });
  const colour = light({ light: both, mode: 'colour', brightness: 45, color: { h: 200, s: 80, v: 45 } });
  test('nothing drafted, nothing sent', () => {
    expect(lightApply(white, {})).toBeNull();
    expect(lightApply(white, { mode: 'white' })).toBeNull();
  });
  test('white: warmth and brightness together', () => {
    expect(lightApply(white, { temp: 80, brightness: 40.4 })).toEqual({ temp: 80, brightness: 40 });
  });
  test('to colour with a colour: the mode and the colour at the drafted brightness', () => {
    expect(lightApply(white, { mode: 'colour', colour: '#ff0000', brightness: 30 })).toEqual({ mode: 'colour', color: { h: 0, s: 100, v: 30 } });
  });
  test('to colour alone, or brightness alone in colour', () => {
    expect(lightApply(white, { mode: 'colour' })).toEqual({ mode: 'colour' });
    expect(lightApply(colour, { brightness: 60 })).toEqual({ brightness: 60 });
  });
  test('to white drops a drafted colour and sends the warmth', () => {
    expect(lightApply(colour, { mode: 'white', colour: '#00ff00', temp: 10 })).toEqual({ mode: 'white', temp: 10 });
  });
});
