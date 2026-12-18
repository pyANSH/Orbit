"""Summarise an island trace, the driver's marks and the frame recorder's log against SPEC.md sections 1 and 9.

Usage: python3 -I analyze.py TRACE_FILE MARKS_FILE [FRAMES_FILE]

Without FRAMES_FILE (bench/frames.swift) the figures that need the screen (frames, the swell's first frame, the
icon's frame, the progress bar's frames) read "no samples". Each figure names its target from SPEC.md section 9.
"""
import shlex, statistics as st, sys


def fields(rest):
    try:
        return shlex.split(rest)  # the trace quotes titles and names with %q
    except ValueError:
        return rest.split()


def load(path):
    out = []
    for line in open(path):
        f = line.split(None, 2)
        if len(f) >= 2 and f[0].isdigit():
            out.append((int(f[0]), f[1], fields(f[2]) if len(f) > 2 else []))
    return sorted(out, key=lambda e: e[0])


ev, mk = load(sys.argv[1]), load(sys.argv[2])
fr = load(sys.argv[3]) if len(sys.argv) > 3 else []
ms = lambda ns: ns / 1e6
NS = 1_000_000


def after(t, name, pred=lambda a: True, until=None):
    for e in ev:
        if e[0] >= t and e[1] == name and pred(e[2]) and (until is None or e[0] < until):
            return e
    return None


def before(t, name, pred=lambda a: True):
    found = None
    for e in ev:
        if e[0] >= t:
            break
        if e[1] == name and pred(e[2]):
            found = e
    return found


def mark_after(t, name):
    return next((m for m in mk if m[0] >= t and m[1] == name), None)


def pct(xs, p):
    xs = sorted(xs)
    return xs[min(len(xs) - 1, int(round(p / 100 * (len(xs) - 1))))] if xs else float("nan")


def summ(label, xs, target="", unit="ms"):
    tgt = f"   [target: {target}]" if target else ""
    if not xs:
        print(f"  {label}: no samples{tgt}")
        return
    print(f"  {label}: n={len(xs)} median={st.median(xs):.1f}{unit} p90={pct(xs, 90):.1f}{unit} "
          f"min={min(xs):.1f} max={max(xs):.1f}{tgt}")


# ---- the frame recorder ---------------------------------------------------------------------------------------

screens = {}  # display id -> (L, T, R, B, hz)
frames = []  # (t, display id, [rects])
for t, name, a in fr:
    if name == "display":
        screens[a[0]] = tuple(int(v) for v in a[1:6])
    elif name == "frame":
        v = [int(x) for x in a[1:]]
        frames.append((t, a[0], [tuple(v[i:i + 4]) for i in range(0, len(v) - 3, 4)]))


def hits(r, s):
    return r[0] < s[2] and s[0] < r[2] and r[1] < s[3] and s[1] < r[3]


def frames_in(region, t0, t1):
    """The times of the frames, in [t0, t1), that changed something inside region (L, T, R, B)."""
    return [t for t, _, rs in frames if t0 <= t < t1 and any(hits(region, r) for r in rs)]


def period(region):
    """One frame of the display under region's top centre, in ms (60 Hz when the recorder couldn't tell)."""
    x, y = (region[0] + region[2]) / 2, region[1]
    for L, T, R, B, hz in screens.values():
        if L <= x < R and T <= y < B and hz > 0:
            return 1000 / hz
    return 1000 / 60


def gaps(ts):
    return [ms(b - a) for a, b in zip(ts, ts[1:])]


def missed(gs, per):
    """Frames the display would have shown between the frames seen: a gap of n frames misses n - 1."""
    return sum(max(0, round(g / per) - 1) for g in gs)


def grow(r, dx, dy):
    return (r[0] - dx, r[1], r[2] + dx, r[3] + dy)


# ---- the island's shape --------------------------------------------------------------------------------------

def hover_at(t):
    """The hover area the pointer entered last before t (from edge.in's L T R B)."""
    e = before(t + 1, "edge.in", lambda a: a[0] == "true")
    return tuple(int(v) for v in e[2][1:5]) if e else None


def card_region(start):
    """Where a motion (its morph.start event) draws: its bigger end, centred on the hover area, plus the shadow."""
    h = hover_at(start[0])
    if not h:
        return None
    w, ht = max(float(start[2][1]), float(start[2][3])), max(float(start[2][2]), float(start[2][4]))
    cx = (h[0] + h[2]) / 2
    return (int(cx - w / 2 - 30), h[1], int(cx + w / 2 + 30), int(h[1] + ht + 40))


def motion(t0, opening, until=None):
    """The morph starting after t0: (start, done)."""
    s = after(t0, "morph.start", lambda a: a[0] == opening, until)
    if not s:
        return None, None
    return s, after(s[0], "morph.done", lambda a: a[0] == opening, s[0] + 2000 * NS)


def motion_frames(s, d, label, store):
    """Frames of a motion: first-frame latency, then gaps and missed frames up to its end (an open: its first
    400 ms, the spring's visible part; the tail moves under half a point)."""
    region = card_region(s)
    if not region or not frames:
        return
    end = d[0] if d else s[0] + 500 * NS
    if label == "open":
        end = min(end, s[0] + 400 * NS)
    ts = frames_in(region, s[0], end)
    if not ts:
        return
    per = period(region)
    store["first"].append(ms(ts[0] - s[0]))
    gs = gaps(ts)
    store["gaps"] += gs
    store["missed"] += missed(gs, per)
    store["shown"] += len(ts)
    store["per"] = per


def frame_report(label, store):
    summ(f"{label}: motion start -> first frame on screen", store["first"])
    summ(f"{label}: frame gap", store["gaps"], f"{store.get('per', 16.7):.1f}ms, the display's rate")
    if store["shown"]:
        print(f"  {label}: frames missed {store['missed']} of {store['shown'] + store['missed']}   [target: 0]")


def new_store():
    return {"first": [], "gaps": [], "missed": 0, "shown": 0}


motions = []  # (start ns, done ns) of every open and close, for the main-thread section
for e in ev:
    if e[1] == "morph.start":
        d = after(e[0], "morph.done", lambda a, o=e[2][0]: a[0] == o, e[0] + 2000 * NS)
        motions.append((e[0], d[0] if d else e[0] + 500 * NS))

# ---- reaching the island -------------------------------------------------------------------------------------

print("== Reaching the Island (SPEC 3.1, 3.2)")
handler, swell_main, swell_frame, rest, start_lat, settled, dur_open = [], [], [], [], [], [], []
fo = new_store()
for t, name, a in mk:
    if name != "open.move_in":
        continue
    ein = after(t, "edge.in", lambda a: a[0] == "true", t + 1000 * NS)
    if not ein:
        print(f"  open {a[0]}: no edge.in (the pointer never reached the hover area?)")
        continue
    handler.append(ms(ein[0] - t))
    s, d = motion(ein[0], "true", ein[0] + 1000 * NS)
    sw = after(ein[0], "swell.start", lambda a: a[0] == "true", s[0] if s else None)
    if sw:  # a notch display: the swell is the first reaction
        swell_main.append(ms(sw[0] - ein[0]))
        ts = frames_in(grow(hover_at(ein[0]), 12, 8), t, s[0] if s else t + 200 * NS)
        if ts:
            swell_frame.append(ms(ts[0] - t))
    eo = after(ein[0], "edge.open", until=ein[0] + 1000 * NS)
    if eo:
        rest.append(ms(eo[0] - ein[0]))
    if s:
        start_lat.append(ms(s[0] - ein[0]))
        if d:
            settled.append(ms(d[0] - ein[0]))
            dur_open.append(ms(d[0] - s[0]))
        motion_frames(s, d, "open", fo)
summ("pointer reaches the hover area -> mouseEntered: handled (edge.in)", handler, "16.7ms")
summ("mouseEntered: -> swell starts (notch display)", swell_main)
summ("pointer reaches the hover area -> swell's first frame (notch display)", swell_frame, "16.7ms")
summ("first contact -> rest ends (edge.open)", rest, "100ms")
summ("first contact -> open starts", start_lat, "100ms")
summ("first contact -> card settled (morph.done)", settled, "about 430ms")
summ("open motion wall time (to the spring's settling time)", dur_open)
frame_report("open", fo)

print("== Leaving (SPEC 3.2)")
leave, dur_close = [], []
fc = new_store()
for t, name, a in mk:
    if name != "open.move_out":
        continue
    s, d = motion(t, "false", t + 2000 * NS)
    if not s:
        print(f"  close {a[0]}: no close")
        continue
    leave.append(ms(s[0] - t))
    if d:
        dur_close.append(ms(d[0] - s[0]))
    motion_frames(s, d, "close", fc)
summ("pointer leaves -> close starts", leave, "550ms")
summ("close motion wall time", dur_close, "230ms")
frame_report("close", fc)

print("== Main-thread work during a motion (SPEC 3.2)")
inside = lambda t: any(a <= t <= b for a, b in motions)
builds = [e for e in ev if e[1] == "build" and inside(e[0])]
checks = [e[0] for e in ev if e[1] == "quiet.check"]
print(f"  motions: {len(motions)}; builds during one: {len(builds)}   [target: 0]")
print(f"  full-screen checks: {len(checks)}, during a motion: {sum(inside(t) for t in checks)}")
cgaps = gaps(checks)
timed = sum(450 <= g <= 550 for g in cgaps)
print(f"  full-screen checks 450 to 550 ms apart (the old 500 ms timer): {timed} of {len(cgaps)}   [target: none timed]")
spans = {}
for t, name, a in ev:
    if name == "main" and any(t < b and t + int(a[0]) * 1000 > s for s, b in motions):
        spans.setdefault(a[1], []).append(int(a[0]) / 1000)
for caller, xs in sorted(spans.items(), key=lambda kv: -sum(kv[1]))[:8]:
    print(f"  main-thread callback over 0.5 ms during a motion: {caller}: n={len(xs)} max={max(xs):.1f}ms")

# ---- controls ------------------------------------------------------------------------------------------------

print("== Island controls (SPEC 3.3)")
for act in ("play_pause", "next"):
    a_press, a_icon, a_frame, a_done, a_item, a_title = [], [], [], [], [], []
    for t, name, a in mk:
        if name != "controls.press" or a[0] != act:
            continue
        up = mark_after(t, "click.up") or mark_after(t, "click")
        p = after(up[0] - 100 * NS, "press", lambda x: x[0] == act, up[0] + 1000 * NS)
        if not p:
            print(f"  {act} {a[1]}: no press event")
            continue
        a_press.append(ms(p[0] - up[0]))
        was = before(p[0], "build")  # build: us phase playing "title" "skip"
        if act == "play_pause":
            shown = after(p[0], "build", lambda x: was and x[2] != was[2][2], p[0] + 1000 * NS)
        else:
            shown = after(p[0], "build", lambda x: x[4] == "skip", p[0] + 1000 * NS)
        if shown:
            a_icon.append(ms(shown[0] - up[0]))
            b = before(p[0], "btn", lambda x: x[0] == act)
            if b:
                bx, by = int(b[2][1]), int(b[2][2])
                ts = frames_in((bx - 16, by - 16, bx + 16, by + 16), shown[0], up[0] + 1000 * NS)  # after the build
                if ts:
                    a_frame.append(ms(ts[0] - up[0]))
        done = after(p[0], "control.done", until=p[0] + 10_000 * NS)
        if done:
            a_done.append(ms(done[0] - up[0]))
        it = after(p[0], "item", until=p[0] + 10_000 * NS)
        if it:
            a_item.append(ms(it[0] - up[0]))
        if act == "next" and was:
            nt = after(p[0], "build", lambda x: x[3] != was[2][3] and x[4] == "", p[0] + 10_000 * NS)
            if nt:
                a_title.append(ms(nt[0] - up[0]))
        print(f"  {act} {a[1]}: press {a_press[-1]:.0f}ms, shown {a_icon[-1] if shown else -1:.0f}ms, "
              f"command returned {ms(done[0] - up[0]) if done else -1:.0f}ms, "
              f"player confirmed {ms(it[0] - up[0]) if it else -1:.0f}ms")
    what = "icon flipped" if act == "play_pause" else "title dimmed"
    summ(f"{act}: release -> press handled", a_press)
    summ(f"{act}: release -> {what} (build)", a_icon, "within 1 frame" if act == "play_pause" else "")
    summ(f"{act}: release -> {what} on screen (the button's first frame after the build)", a_frame,
         "16.7ms" if act == "play_pause" else "")
    summ(f"{act}: release -> command returned", a_done)
    summ(f"{act}: release -> player's new state reaches the island", a_item)
    if act == "next":
        summ("next: release -> new title shown", a_title)

# ---- changes made outside the island -------------------------------------------------------------------------

print("== Changes made in Music (SPEC 3.4)")
for cmd in ("playpause", "next_track"):
    lat_note, lat_item = [], []
    for t, name, a in mk:
        if name != "external.cmd" or a[0] != cmd:
            continue
        sent = int(a[3])
        n = after(sent, "media.note", until=sent + 4000 * NS)
        if n:
            lat_note.append(ms(n[0] - sent))
        it = after(sent, "item", until=sent + 4000 * NS)
        if it:
            lat_item.append(ms(it[0] - sent))
    summ(f"{cmd}: command sent -> Music's notification (Music's own delay, outside the target)", lat_note)
    summ(f"{cmd}: command sent -> item reaches the island", lat_item)
# The player's own notification (media.note) to the new state reaching the island and being drawn. An echo that
# changes nothing produces no item and is skipped.
note_item, note_drawn = [], []
for t, name, a in ev:
    if name == "media.note":
        it = after(t, "item", until=t + 1000 * NS)
        if it:
            note_item.append(ms(it[0] - t))
            r = after(it[0], "refresh", until=it[0] + 1000 * NS)
            if r:
                note_drawn.append(ms(r[0] - t))
summ("player notification -> item reaches the island", note_item, "100ms")
summ("player notification -> island refreshed with it", note_drawn, "100ms")
summ("notification -> Orbit's reading updated (media.noted)", [int(e[2][1]) / 1000 for e in ev if e[1] == "media.noted"])
for name, label in (("media.pos", "position"), ("media.now", "now-playing script"), ("media.art", "artwork")):
    summ(f"in-process read: {label}", [int(e[2][1]) / 1000 for e in ev if e[1] == name])

# ---- progress bar --------------------------------------------------------------------------------------------

print("== Progress bar (SPEC 3.5)")
replans = [e for e in ev if e[1] == "progress" and len(e[2]) >= 4]  # progress <from> <to> <ms to the last key> <glide>
print(f"  re-plans: {len(replans)} ({sum(e[2][3] == 'true' for e in replans)} glides); one animation runs between them")
bar_shown, bar_gaps, bar_missed = 0, [], 0
for t, name, a in mk:
    if name != "open.move_in":
        continue
    o = after(t, "morph.done", lambda a: a[0] == "true", t + 1500 * NS)
    out = mark_after(t, "open.move_out")
    b = before(out[0], "bar") if o and out else None
    if not b or not frames:
        continue
    region = tuple(int(v) for v in b[2][:4])
    ts = frames_in(region, o[0], out[0])
    bar_shown += len(ts)
    bar_gaps += gaps(ts)
    bar_missed += missed(gaps(ts), period(region))
summ("frame gap on the bar while the card is open", bar_gaps, "one frame")
if bar_shown:
    print(f"  bar frames missed {bar_missed} of {bar_shown + bar_missed}   [target: 0; needs Music playing]")

# ---- displays ------------------------------------------------------------------------------------------------

print("== Displays (SPEC 4)")
switches = [e for e in ev if e[1] == "display"]
print(f"  card display switches: {len(switches)} ({', '.join(sorted({e[2][0] for e in switches})) or 'none'})")
gap_close, gap_open = [], []
for t, name, a in mk:
    if name != "switch.move":
        continue
    sw = after(t, "display", until=t + 2000 * NS)
    if not sw:
        print(f"  switch {a[0]}: no display switch")
        continue
    c, _ = motion(t, "false", sw[0] + 200 * NS)
    o, _ = motion(sw[0], "true", sw[0] + 1000 * NS)
    if c and o:
        gap_close.append(ms(o[0] - c[0]))
    if o:
        gap_open.append(ms(o[0] - sw[0]))
summ("old card's close starts -> new card's open starts", gap_close, "0ms, the same turn")
summ("display switch -> new card's open starts", gap_open)

# ---- main-thread costs ---------------------------------------------------------------------------------------

print("== Main-thread costs")
summ("refresh", [int(e[2][0]) / 1000 for e in ev if e[1] == "refresh"])
summ("build (layout rebuild)", [int(e[2][0]) / 1000 for e in ev if e[1] == "build"])
summ("full-screen check (window list, off the main thread)", [int(e[2][0]) / 1000 for e in ev if e[1] == "quiet.check"])
summ("artwork", [int(e[2][0]) / 1000 for e in ev if e[1] == "art"])
