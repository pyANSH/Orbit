"""Drive the Mac media island for timing (wayfinder: Measure the Island baseline; rerun for SPEC.md section 9).

Usage: python3 -I drive.py TRACE_FILE MARKS_FILE [on=N] [scenarios...]
  scenarios: open controls external switch (default: open controls external), nonext (no next-track presses)
  on=N: the display to drive, an index into the hover areas listed at setup (default: the main display's)

Moves the real mouse with CGEventPost (mouse-moved and clicks), sends play/pause / next to Music with osascript, and
writes "<unix ns> <mark> ..." lines to MARKS_FILE. The island's own events come from ORBIT_ISLAND_TRACE.
"""
import ctypes, subprocess, sys, time

cg = ctypes.cdll.LoadLibrary("/System/Library/Frameworks/CoreGraphics.framework/CoreGraphics")


class CGPoint(ctypes.Structure):
    _fields_ = [("x", ctypes.c_double), ("y", ctypes.c_double)]


class CGSize(ctypes.Structure):
    _fields_ = [("w", ctypes.c_double), ("h", ctypes.c_double)]


class CGRect(ctypes.Structure):
    _fields_ = [("origin", CGPoint), ("size", CGSize)]


cg.CGEventCreateMouseEvent.restype = ctypes.c_void_p
cg.CGEventCreateMouseEvent.argtypes = [ctypes.c_void_p, ctypes.c_uint32, CGPoint, ctypes.c_uint32]
cg.CGEventPost.argtypes = [ctypes.c_uint32, ctypes.c_void_p]
cg.CFRelease = ctypes.cdll.LoadLibrary("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation").CFRelease
cg.CFRelease.argtypes = [ctypes.c_void_p]
cg.CGGetActiveDisplayList.argtypes = [ctypes.c_uint32, ctypes.POINTER(ctypes.c_uint32), ctypes.POINTER(ctypes.c_uint32)]
cg.CGDisplayBounds.restype = CGRect
cg.CGDisplayBounds.argtypes = [ctypes.c_uint32]
cg.CGMainDisplayID.restype = ctypes.c_uint32

MOVED, LDOWN, LUP = 5, 1, 2

trace_path, marks_path = sys.argv[1], sys.argv[2]
args = sys.argv[3:]
on = next((int(a[3:]) for a in args if a.startswith("on=")), None)
scenarios = [a for a in args if not a.startswith("on=")]
if not [s for s in scenarios if s != "nonext"]:
    scenarios += ["open", "controls", "external"]
marks = open(marks_path, "a")


def mark(*fields):
    marks.write(" ".join([str(time.time_ns())] + [str(f) for f in fields]) + "\n")
    marks.flush()


def post(kind, x, y):
    e = cg.CGEventCreateMouseEvent(None, kind, CGPoint(x, y), 0)
    cg.CGEventPost(0, e)
    cg.CFRelease(e)


def move(x, y):
    post(MOVED, x, y)


def click(x, y):
    """A click: the island's buttons act on the release, so "click.up" is where analyze.py starts the clock."""
    move(x, y)
    time.sleep(0.15)
    mark("click", x, y)
    post(LDOWN, x, y)
    time.sleep(0.05)
    post(LUP, x, y)
    mark("click.up", x, y)


def displays():
    n = ctypes.c_uint32()
    ids = (ctypes.c_uint32 * 8)()
    cg.CGGetActiveDisplayList(8, ids, ctypes.byref(n))
    out = {}
    for i in range(n.value):
        b = cg.CGDisplayBounds(ids[i])
        out[ids[i]] = (b.origin.x, b.origin.y, b.origin.x + b.size.w, b.origin.y + b.size.h)
    return out


def trace():
    for line in open(trace_path):
        f = line.split()
        if len(f) > 1 and f[0].isdigit():
            yield int(f[0]), f[1], f[2:]


def last(ev, pred=lambda a: True, since=0):
    found = None
    for t, name, a in trace():
        if name == ev and t >= since and pred(a):
            found = a
    return found


def hover_areas():
    """The hover areas shown now (one window per display): {window: (L, T, R, B)}, from the "hover" events."""
    areas = {}
    for _, name, a in trace():
        if name == "hover":
            r = tuple(int(v) for v in a[1:5])
            if r == (0, 0, 0, 0):
                areas.pop(a[0], None)
            else:
                areas[a[0]] = r
    return areas


def music(cmd):
    t = time.time_ns()
    subprocess.run(["osascript", "-e", f'tell application "Music" to {cmd}'], capture_output=True)
    return t


def music_state():
    r = subprocess.run(["osascript", "-e", 'tell application "Music" to return player state as text'],
                       capture_output=True, text=True)
    return r.stdout.strip()


# The display to drive: its hover area (the notch, or the invisible pill's area) is where the pointer goes.
areas = sorted(hover_areas().values())
if not areas:
    sys.exit("no hover area in the trace yet: is Orbit running with ORBIT_ISLAND_TRACE, and Reveal on?")
disps = displays()
for i, r in enumerate(areas):
    print(f"hover area {i}: L T R B = {r}")


def display_of(r):
    cx = (r[0] + r[2]) / 2
    return next(d for d in disps.values() if d[0] <= cx < d[2] and d[1] <= r[1] < d[3])


if on is None:
    main = disps[cg.CGMainDisplayID()]
    on = next((i for i, r in enumerate(areas) if display_of(r) == main), 0)
area = areas[on]
disp = display_of(area)
zone = ((area[0] + area[2]) / 2, (area[1] + area[3]) / 2)
away = (zone[0], (disp[1] + disp[3]) / 2)
mark("setup", "hover", *area, "display", *[int(v) for v in disp])


def tuck():
    move(*away)
    time.sleep(2.5)


if "open" in scenarios:
    tuck()
    for i in range(8):
        mark("open.move_in", i)
        move(*zone)
        time.sleep(1.6)
        mark("open.move_out", i)
        move(*away)
        time.sleep(2.5)

if "controls" in scenarios:
    if music_state() != "playing":
        music("play")
        time.sleep(3)
    for act, n in (("play_pause", 4), ("next", 2 if "nonext" not in scenarios else 0)):
        for i in range(n):
            tuck()
            t = time.time_ns()
            move(*zone)
            time.sleep(1.4)  # open
            btn = last("btn", lambda a: a[0] == act, since=t)
            if not btn:
                mark("controls.no_button", act)
                continue
            bx, by = int(btn[1]), int(btn[2])
            move(bx, by)  # onto the card: it stays open while the pointer is on it
            time.sleep(0.6)
            mark("controls.press", act, i)
            click(bx, by)
            time.sleep(2.5)

if "external" in scenarios:
    tuck()
    for cmd, n in (("playpause", 4), ("next track", 2)):
        for i in range(n):
            t = music(cmd)
            mark("external.cmd", cmd.replace(" ", "_"), i, "sent_ns", t)
            time.sleep(3)

if "switch" in scenarios:
    # One card at a time (SPEC 4): open on this display, then point at another display's hover area.
    others = [r for i, r in enumerate(areas) if i != on]
    if not others:
        mark("switch.no_other_display")
    for i, r in enumerate(others * 3):
        tuck()
        move(*zone)
        time.sleep(1.4)
        mark("switch.move", i)
        move((r[0] + r[2]) / 2, (r[1] + r[3]) / 2)
        time.sleep(1.6)
        d = display_of(r)
        move((d[0] + d[2]) / 2, (d[1] + d[3]) / 2)  # off that card too, before the next round
        time.sleep(2.5)

move(*away)
mark("done")
