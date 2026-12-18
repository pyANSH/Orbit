#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-3.0-or-later
"""Makes Orbit's call tone for an AI agent's call (android/app/src/main/res/raw/agent_call.ogg).

Two soft notes (C5, then G5), each a sine with a little of its second and third harmonic that die away fast, a slow
enough start not to click, and a long fade. Then quiet, so the tone loops every three seconds: a ring that asks
rather than shouts. Synthesised here from nothing, so it has no licence of its own to carry.

    python3 design/sounds/agent-call.py   # needs ffmpeg (libvorbis) on PATH
"""
import math
import os
import struct
import subprocess
import tempfile
import wave

RATE = 44100
LENGTH = 3.0  # seconds, the loop
NOTES = [(0.00, 523.25), (0.26, 783.99)]  # start (s), pitch (Hz)
LEVEL = 0.28  # each note's peak; the two overlap, so the tone peaks near -9 dBFS


def note(t: float, f: float) -> float:
    if t < 0:
        return 0.0
    attack = 1 - math.exp(-t / 0.006)
    body = math.sin(2 * math.pi * f * t) * math.exp(-t / 0.38)
    second = 0.18 * math.sin(2 * math.pi * 2 * f * t) * math.exp(-t / 0.15)
    third = 0.06 * math.sin(2 * math.pi * 3 * f * t) * math.exp(-t / 0.08)
    return LEVEL * attack * (body + second + third)


def samples() -> list[float]:
    n = int(RATE * LENGTH)
    out = [sum(note(i / RATE - at, f) for at, f in NOTES) for i in range(n)]
    tail = int(RATE * 0.05)  # down to exactly nothing, so the loop has no step
    for i in range(tail):
        out[n - tail + i] *= 1 - (i + 1) / tail
    return out


def main() -> None:
    here = os.path.dirname(os.path.abspath(__file__))
    dest = os.path.normpath(os.path.join(here, "..", "..", "android", "app", "src", "main", "res", "raw", "agent_call.ogg"))
    os.makedirs(os.path.dirname(dest), exist_ok=True)
    data = samples()
    with tempfile.TemporaryDirectory() as tmp:
        wav = os.path.join(tmp, "agent_call.wav")
        with wave.open(wav, "wb") as w:
            w.setnchannels(1)
            w.setsampwidth(2)
            w.setframerate(RATE)
            w.writeframes(b"".join(struct.pack("<h", int(max(-1.0, min(1.0, s)) * 32767)) for s in data))
        subprocess.run(["ffmpeg", "-y", "-loglevel", "error", "-i", wav, "-c:a", "libvorbis", "-q:a", "4",
                        "-map_metadata", "-1", "-fflags", "+bitexact", "-flags:a", "+bitexact", dest], check=True)
    print(f"{dest}: {os.path.getsize(dest)} bytes, peak {max(abs(s) for s in data):.3f}, {LENGTH:.1f} s")


if __name__ == "__main__":
    main()
