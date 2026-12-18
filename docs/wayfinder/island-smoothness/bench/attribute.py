"""Attribute the island's missed frames to main-thread work (wayfinder: Which main-thread work drops the Island's
frames?; rerun for SPEC.md section 9).

Usage: python3 -I attribute.py TRACE_FILE FRAMES_FILE [GCTRACE_STDERR]

Core Animation runs the motion in the render server, so main-thread work should no longer drop its frames. This
checks that: each gap of 1.5 frames or more between the frames the recorder saw (bench/frames.swift) during an open
or close is listed with the main-thread work that overlapped it. "main" events come from the cocoa.MainTrace hook
(callbacks of 0.5 ms or more); GC pauses need the stderr of a run with GODEBUG=gctrace=1. It also lists the
main-thread callbacks that overlapped a rest (first contact to the open), which delay the open without dropping
frames.
"""
import re, sys
from collections import Counter


def load(path):
    out = []
    for line in open(path):
        f = line.split()
        if len(f) > 1 and f[0].isdigit():
            out.append((int(f[0]), f[1], f[2:]))
    return sorted(out, key=lambda e: e[0])


ev = load(sys.argv[1])
fr = load(sys.argv[2])
start = next((t for t, n, a in ev if n == "start"), ev[0][0])
gcs = []
if len(sys.argv) > 3:
    for line in open(sys.argv[3]):
        m = re.match(r"gc \d+ @([\d.]+)s \d+%: ([\d.]+)\+([\d.]+)\+([\d.]+) ms clock", line)
        if m:
            t = start + int(float(m.group(1)) * 1e9)
            gcs.append((t, t + int(sum(float(m.group(i)) for i in (2, 3, 4)) * 1e6)))

hz = {a[0]: int(a[5]) for t, n, a in fr if n == "display"}
frames = [(t, a[0]) for t, n, a in fr if n == "frame"]
spans = [(t, t + int(a[0]) * 1000, a[1]) for t, n, a in ev if n == "main"]


def short(name):
    return name.rsplit(".", 2)[-2] if name.endswith("func1") else name.rsplit(".", 1)[-1]


motions = []
for t, n, a in ev:
    if n == "morph.start":
        done = next((u for u, m, b in ev if u > t and m == "morph.done" and b[0] == a[0]), t + 500_000_000)
        motions.append((t, min(done, t + (400 if a[0] == "true" else 500) * 1_000_000)))  # as analyze.py

c, total = Counter(), 0
for s, e in motions:
    by = {}
    for t, d in frames:
        if s <= t <= e:
            by.setdefault(d, []).append(t)
    for d, ts in by.items():
        per = 1e9 / (hz.get(d) or 60)
        for a, b in zip(ts, ts[1:]):
            if b - a < 1.5 * per:
                continue
            total += 1
            why = {short(name) for x, y, name in spans if x < b and y > a}
            why |= {n for t, n, x in ev if a < t < b and n in ("build", "quiet.check", "art")}
            if any(x < b and y > a for x, y in gcs):
                why.add("GC")
            c[tuple(sorted(why)) or ("nothing traced",)] += 1
print(f"motions: {len(motions)}; frame gaps of 1.5 frames or more during one: {total}")
for k, v in c.most_common():
    print(f"  {v:3d}  {' + '.join(k)}")

rests = []
for t, n, a in ev:
    if n == "edge.in" and a[0] == "true":
        o = next((u for u, m, b in ev if u > t and m == "morph.start" and b[0] == "true"), None)
        if o and o - t < 1_000_000_000:
            rests.append((t, o))
r = Counter()
for x, y, name in spans:
    if any(x < b and y > a for a, b in rests):
        r[short(name)] += 1
print(f"rests: {len(rests)}; main-thread callbacks of 0.5 ms or more during one:")
for k, v in r.most_common(8):
    print(f"  {v:3d}  {k}")
