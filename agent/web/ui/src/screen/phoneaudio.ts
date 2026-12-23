// SPDX-License-Identifier: GPL-3.0-or-later
// The phone's sound on this PC (PROTOCOL 24, GET …/mirror/audio): raw PCM, 48 kHz, stereo, s16le, played through
// Web Audio a little ahead of now. A stream that falls behind or runs too far ahead starts over at a short lead,
// so the sound never drifts away from the picture.

export const AUDIO_RATE = 48000;
const LEAD = 0.06; // seconds of sound queued ahead when (re)starting
const MAX_AHEAD = 0.3; // more queued than this: drop back to LEAD

export interface PcmPlayer { push(b: Uint8Array): void; close(): void }

// pcmPlayer must be made in a click (browsers start audio only after one).
export function pcmPlayer(rate = AUDIO_RATE): PcmPlayer {
  const ac = new AudioContext({ sampleRate: rate, latencyHint: 'interactive' });
  let next = 0, carry: Uint8Array | null = null;
  return {
    push(b) {
      let data = b;
      if (carry) { data = new Uint8Array(carry.length + b.length); data.set(carry); data.set(b, carry.length); carry = null; }
      const whole = data.length - (data.length % 4); // whole stereo frames; the rest waits for the next chunk
      if (whole < data.length) carry = data.slice(whole);
      if (!whole) return;
      const n = whole / 4, buf = ac.createBuffer(2, n, rate), l = buf.getChannelData(0), r = buf.getChannelData(1);
      const dv = new DataView(data.buffer, data.byteOffset, whole);
      for (let i = 0; i < n; i++) { l[i] = dv.getInt16(i * 4, true) / 32768; r[i] = dv.getInt16(i * 4 + 2, true) / 32768; }
      const now = ac.currentTime;
      if (next < now + 0.005 || next > now + MAX_AHEAD) next = now + LEAD;
      const src = ac.createBufferSource();
      src.buffer = buf;
      src.connect(ac.destination);
      src.start(next);
      next += buf.duration;
    },
    close() { ac.close().catch(() => {}); },
  };
}

// playPhoneSound: GET url (…/mirror/audio) played here until it ends (resolves) or signal aborts; a refusal or a lost
// link throws (a TypeError when Orbit can't be reached). Call it in a click: the player starts before the first await.
export async function playPhoneSound(url: string, signal: AbortSignal): Promise<void> {
  const player = pcmPlayer();
  try {
    const res = await fetch(url, { cache: 'no-store', credentials: 'same-origin', signal });
    if (!res.ok) { const j = await res.json().catch(() => null); throw new Error(j?.error || `Orbithread couldn’t do that (${res.status}). Try again.`); }
    const reader = res.body!.getReader();
    for (;;) {
      const { done, value } = await reader.read();
      if (done) return;
      player.push(value);
    }
  } finally { player.close(); }
}
