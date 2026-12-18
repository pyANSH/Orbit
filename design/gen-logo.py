#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-3.0-or-later
"""Orbit's logo: a ring with Orbit's island, the pill, riding it at the upper right. The single source of every
logo and app icon file. Run: python3 design/gen-logo.py (needs Pillow; ImageMagick and go-winres are not needed
here). Afterwards run packaging/windows/msix/gen-assets.sh (Store tiles) and agent/winres.sh (Orbit.exe's icon).

The drawing (64 × 64 box): ring centre (31, 33), radius 20.5, stroke 8.5; pill 24 × 12, fully rounded, centred on
the ring at −45° and turned along it; the ring is cut away around the pill, grown by 3.25 on every side. Everything
is written as plain filled paths (the ring minus the grown pill as real arcs), so Android vector drawables and
any rasteriser draw it the same. Sizes of 16 to 24 px get their own drawings, snapped to the pixel grid, with a
heavier ring and a wider gap, so the gap and the pill still read in the tray and the taskbar.

Writes:
  design/logo.svg, logo-mark.svg, logo-mono.svg, logo.png
  agent/assets/icon.png, icon.ico, macicon.png, menubar.png
  android/shared/src/main/res/drawable/ic_launcher_foreground.xml, ic_launcher_monochrome.xml, ic_orbit.xml
  ios/Orbit/Assets.xcassets/AppIcon.appiconset/icon-1024.png
  the favicon line in agent/web/ui/index.html and the "orbit" glyph in agent/web/ui/src/lib/icons.ts
"""
import io
import math
import os
import re
import struct
import sys

from PIL import Image, ImageChops, ImageFilter

ROOT = os.path.normpath(os.path.join(os.path.dirname(os.path.abspath(__file__)), '..'))

# Colours (design/tokens.json): ink and paper; the pill is the "live" green.
INK, PAPER = '#09090b', '#fafafa'
LIVE_LIGHT, LIVE_DARK = '#059669', '#34d399'

# The drawing, in a 64 × 64 box.
MASTER = dict(cx=31.0, cy=33.0, r=20.5, sw=8.5, length=24.0, thick=12.0, gap=3.25, angle=-45.0)
TILE_RADIUS = 14.5 / 64  # the rounded square's corner, as a share of its side
TILE_PAD = 0.1  # the mark sits at 80 % of the tile (the tile's 64 box scaled by 0.8 around its centre)


# ---- geometry: contours of arcs and lines ----

def polar(cx, cy, r, a):
    return cx + r * math.cos(a), cy + r * math.sin(a)


def circle_hits(o, R, c, rho):
    """The two points where circle (o, R) meets circle (c, rho)."""
    dx, dy = c[0] - o[0], c[1] - o[1]
    d = math.hypot(dx, dy)
    if not abs(R - rho) < d < R + rho:
        raise ValueError('the gap does not cross the ring')
    a = (R * R - rho * rho + d * d) / (2 * d)
    h = math.sqrt(R * R - a * a)
    mx, my = o[0] + a * dx / d, o[1] + a * dy / d
    return [(mx + h * dy / d, my - h * dx / d), (mx - h * dy / d, my + h * dx / d)]


def ang(c, p):
    return math.atan2(p[1] - c[1], p[0] - c[0])


def wrap(a):
    """An angle in (−π, π]."""
    while a <= -math.pi:
        a += 2 * math.pi
    while a > math.pi:
        a -= 2 * math.pi
    return a


def cap_arc(c, rho, p0, p1, o, rin, rout):
    """The arc of circle (c, rho) from p0 to p1 that runs inside the ring band (between radii rin and rout of o)."""
    a0 = ang(c, p0)
    span = wrap(ang(c, p1) - a0)
    mx, my = polar(c[0], c[1], rho, a0 + span / 2)
    if not rin < math.hypot(mx - o[0], my - o[1]) < rout:
        span = span - 2 * math.pi if span > 0 else span + 2 * math.pi
    return ('arc', c[0], c[1], rho, a0, a0 + span)


def mark(cx, cy, r, sw, length, thick, gap, angle, **_):
    """The ring (cut around the pill) and the pill, each a list of contours. A contour is a start point and a list
    of segments: ('arc', cx, cy, radius, a0, a1) clockwise on screen when a1 > a0, or ('line', x, y)."""
    o = (cx, cy)
    th = math.radians(angle)
    ro, ri = r + sw / 2, r - sw / 2
    pc = polar(cx, cy, r, th)
    tx, ty = -math.sin(th), math.cos(th)  # along the ring, towards larger angles
    s = (length - thick) / 2
    rho = thick / 2 + gap
    ca, cb = (pc[0] + s * tx, pc[1] + s * ty), (pc[0] - s * tx, pc[1] - s * ty)
    # The grown pill's straight sides must stay clear of the ring band, so only its round ends cut the ring.
    assert r + (thick / 2 + gap) > ro and r - (thick / 2 + gap) < ri, 'the gap is narrower than the ring'

    def pick(c, R, ahead):
        pts = circle_hits(o, R, c, rho)
        key = lambda p: wrap(ang(o, p) - th)
        return max(pts, key=key) if ahead else min(pts, key=key)
    oa, ia = pick(ca, ro, True), pick(ca, ri, True)
    ob, ib = pick(cb, ro, False), pick(cb, ri, False)
    a_oa, a_ob = ang(o, oa), ang(o, ob)
    a_ia, a_ib = ang(o, ia), ang(o, ib)
    span_o = (a_ob - a_oa) % (2 * math.pi)
    span_i = (a_ib - a_ia) % (2 * math.pi)
    ring = [(oa, [('arc', cx, cy, ro, a_oa, a_oa + span_o),
                  cap_arc(cb, rho, ob, ib, o, ri, ro),
                  ('arc', cx, cy, ri, a_ia + span_i, a_ia),
                  cap_arc(ca, rho, ia, oa, o, ri, ro)])]
    h = thick / 2
    e1, e2 = (pc[0] + s * tx, pc[1] + s * ty), (pc[0] - s * tx, pc[1] - s * ty)
    p0 = polar(e1[0], e1[1], h, th)
    pill = [(p0, [('arc', e1[0], e1[1], h, th, th + math.pi),
                  ('line',) + polar(e2[0], e2[1], h, th + math.pi),
                  ('arc', e2[0], e2[1], h, th + math.pi, th + 2 * math.pi),
                  ('line',) + p0])]
    return ring, pill


def rounded_square(x, y, w, rad):
    """A rounded square as one contour."""
    q = math.pi / 2
    return [((x + rad, y), [('line', x + w - rad, y), ('arc', x + w - rad, y + rad, rad, -q, 0),
                            ('line', x + w, y + w - rad), ('arc', x + w - rad, y + w - rad, rad, 0, q),
                            ('line', x + rad, y + w), ('arc', x + rad, y + w - rad, rad, q, 2 * q),
                            ('line', x, y + rad), ('arc', x + rad, y + rad, rad, 2 * q, 3 * q)])]


# ---- output: SVG / Android path data, and polygons for rasterising ----

def fmt(v, nd):
    s = f'{v:.{nd}f}'.rstrip('0').rstrip('.')
    return '0' if s in ('-0', '') else s


def path_d(contours, nd=3, sep=' '):
    out = []
    for p0, segs in contours:
        out.append(f'M{fmt(p0[0], nd)}{sep}{fmt(p0[1], nd)}')
        for sg in segs:
            if sg[0] == 'line':
                out.append(f'L{fmt(sg[1], nd)}{sep}{fmt(sg[2], nd)}')
                continue
            _, cx, cy, rad, a0, a1 = sg
            ex, ey = polar(cx, cy, rad, a1)
            large = 1 if abs(a1 - a0) > math.pi else 0
            sweep = 1 if a1 > a0 else 0
            rr = fmt(rad, nd)
            out.append(f'A{rr} {rr} 0 {large} {sweep} {fmt(ex, nd)}{sep}{fmt(ey, nd)}')
        out.append('Z')
    return ''.join(out)


def polygons(contours, step=0.02):
    """Each contour flattened to points (arcs every `step` units of length, at most 2°)."""
    out = []
    for p0, segs in contours:
        pts = [p0]
        for sg in segs:
            if sg[0] == 'line':
                pts.append((sg[1], sg[2]))
                continue
            _, cx, cy, rad, a0, a1 = sg
            n = max(2, int(abs(a1 - a0) / min(step / max(rad, 1e-6), math.radians(2))) + 1)
            pts += [polar(cx, cy, rad, a0 + (a1 - a0) * i / n) for i in range(1, n + 1)]
        out.append(pts)
    return out


SS = 16  # sub-rows per pixel when rasterising


def coverage(contours, size, step=None):
    """An 8-bit coverage mask of the contours at size × size px (units = px; even-odd). Exact horizontally, SS
    sub-rows vertically: each sub-row adds the length of every span it crosses to the pixels under it."""
    edges = []
    for pts in polygons(contours, step or 0.25):
        for (x0, y0), (x1, y1) in zip(pts, pts[1:] + pts[:1]):
            if y0 == y1:
                continue
            if y0 > y1:
                x0, y0, x1, y1 = x1, y1, x0, y0
            edges.append((y0, y1, x0, (x1 - x0) / (y1 - y0)))
    edges.sort()
    part = [[0.0] * (size + 1) for _ in range(size)]  # partly covered pixels
    full = [[0.0] * (size + 1) for _ in range(size)]  # fully covered runs, as differences (a running sum)
    active, nxt, w = [], 0, 1 / SS
    for k in range(size * SS):
        y = (k + 0.5) / SS
        while nxt < len(edges) and edges[nxt][0] <= y:
            active.append(edges[nxt])
            nxt += 1
        active = [e for e in active if e[1] > y]
        xs = sorted(e[2] + (y - e[0]) * e[3] for e in active)
        pr, fr = part[k // SS], full[k // SS]
        for xa, xb in zip(xs[0::2], xs[1::2]):
            xa, xb = max(xa, 0.0), min(xb, float(size))
            if xb <= xa:
                continue
            ia, ib = int(xa), int(xb)
            if ia == ib:
                pr[ia] += (xb - xa) * w
                continue
            pr[ia] += (ia + 1 - xa) * w
            fr[ia + 1] += w
            fr[ib] -= w
            pr[ib] += (xb - ib) * w
    out = bytearray(size * size)
    for j in range(size):
        run, pr, fr = 0.0, part[j], full[j]
        for i in range(size):
            run += fr[i]
            out[j * size + i] = max(0, min(255, round((run + pr[i]) * 255)))
    return Image.frombytes('L', (size, size), bytes(out))


def rgba(hexcol, alpha=255):
    h = hexcol.lstrip('#')
    return tuple(int(h[i:i + 2], 16) for i in (0, 2, 4)) + (alpha,)


def paint(im, mask, colour):
    """Paints colour over im through mask (both size × size)."""
    layer = Image.new('RGBA', im.size, rgba(colour))
    layer.putalpha(ImageChops.multiply(mask, Image.new('L', im.size, rgba(colour)[3])))
    return Image.alpha_composite(im, layer)


# ---- drawings at a size ----

def scaled(size, box=64.0, pad=TILE_PAD):
    """The master drawing for a size × size px tile: the 64 box scaled to the tile and shrunk by pad on each side."""
    k = size / box * (1 - 2 * pad)
    g = dict(MASTER)
    for key in ('cx', 'cy'):
        g[key] = g[key] * k + size * pad
    for key in ('r', 'sw', 'length', 'thick', 'gap'):
        g[key] *= k
    return g


def draw(size, geom, ring_col, pill_col, tile=None, radius=TILE_RADIUS):
    """An RGBA image: an optional rounded-square tile, the ring, the pill (geom in px)."""
    im = Image.new('RGBA', (size, size), (0, 0, 0, 0))
    if tile:
        im = paint(im, coverage(rounded_square(0, 0, size, size * radius), size), tile)
    ring, pill = mark(**geom)
    im = paint(im, coverage(ring, size), ring_col)
    return paint(im, coverage(pill, size), pill_col)


def px(cx, cy, ro, sw, thick, length, gap):
    """A drawing in px: ring centre, outer radius and stroke; pill thickness and length; gap."""
    return dict(cx=cx, cy=cy, r=ro - sw / 2, sw=sw, length=length, thick=thick, gap=gap, angle=-45.0)


# Small sizes, drawn for their pixel grid: the ring's outer edge lands on whole pixels, the ring is heavier, the
# gap at least a pixel and the mark fills more of the tile (75 % at 16 px, the master's 62 % from 40 px).
SMALL = {
    16: px(8, 8, 6, 2, 3.4, 7, 1.2),  # tray and title bar at 100 %
    20: px(9.5, 10.5, 7.5, 2.5, 4, 8, 1.3),  # 125 %
    24: px(11.5, 12.5, 8.5, 3, 4.6, 9.2, 1.5),  # 150 %, taskbar at 100 %
    32: px(15.5, 16.5, 10.5, 3.5, 5, 10, 1.6),  # 200 %
}
GLYPH24 = px(12, 12, 10, 3, 5, 10, 1.6)  # one colour on a 24 grid: Android's notification icon, the dashboard
MENUBAR36 = px(17.5, 18.5, 15.5, 5, 8, 16, 2.5)  # one colour, 18 pt @2x: the Mac menu bar (template image)


def times(geom, k):
    """A drawing scaled by k (an exact 2× stays on the 2× grid)."""
    g = dict(geom)
    for key in ('cx', 'cy', 'r', 'sw', 'length', 'thick', 'gap'):
        g[key] *= k
    return g


def tile_drawing(size):
    """The app icon's drawing at size px. The tray loads the .ico's SM_CXICON image (32 / 40 / 48 / 64 px) and
    the shell halves it, so those are exact doubles of the 16 / 20 / 24 / 32 px drawings."""
    if size in SMALL:
        return SMALL[size]
    if size % 2 == 0 and size // 2 in SMALL:
        return times(SMALL[size // 2], 2)
    return scaled(size)


def app_icon(size):
    return draw(size, tile_drawing(size), INK, LIVE_LIGHT, PAPER)


# ---- files ----

def png_bytes(im):
    b = io.BytesIO()
    im.save(b, 'PNG', optimize=True)
    return b.getvalue()


def write(rel, data):
    path = os.path.join(ROOT, rel)
    os.makedirs(os.path.dirname(path), exist_ok=True)
    if isinstance(data, str):
        data = data.encode('utf-8')
    with open(path, 'wb') as f:
        f.write(data)
    print('wrote', rel)


def ico(images):
    """A .ico of PNG entries (Windows Vista and later), smallest first."""
    pngs = [png_bytes(im) for im in images]
    out = struct.pack('<HHH', 0, 1, len(images))
    off = 6 + 16 * len(images)
    for im, p in zip(images, pngs):
        w = im.size[0] % 256  # 0 means 256
        out += struct.pack('<BBBBHHII', w, w, 0, 0, 1, 32, len(p), off)
        off += len(p)
    return out + b''.join(pngs)


def svg(size, body, box=64):
    return (f'<svg xmlns="http://www.w3.org/2000/svg" width="{size}" height="{size}" viewBox="0 0 {box} {box}">'
            f'{body}</svg>\n')


def svg_mark(geom, ring_fill, pill_fill, nd=3):
    ring, pill = mark(**geom)
    return f'<path fill="{ring_fill}" d="{path_d(ring, nd)}"/><path fill="{pill_fill}" d="{path_d(pill, nd)}"/>'


def svg_tile(size, box, geom, nd=3):
    tile = path_d(rounded_square(0, 0, box, box * TILE_RADIUS), nd)
    return svg(size, f'<path fill="{PAPER}" d="{tile}"/>' + svg_mark(geom, INK, LIVE_LIGHT, nd), box)


def android_vector(paths, box, comment, size_dp):
    """An Android vector drawable: paths = [(fill ARGB, path data)]."""
    body = ''.join(f'\n    <path android:fillColor="{f}" android:pathData="{d}"/>' for f, d in paths)
    return (f'<?xml version="1.0" encoding="utf-8"?>\n<!-- {comment} Generated by design/gen-logo.py. -->\n'
            f'<vector xmlns:android="http://schemas.android.com/apk/res/android" android:width="{size_dp}dp" '
            f'android:height="{size_dp}dp" android:viewportWidth="{box}" android:viewportHeight="{box}">{body}\n</vector>\n')


def mac_icon():
    """macOS app icon, 1024 px on the Big Sur grid: an 824 px plate (white to #ececef, as before) with a soft
    shadow, the mark at the app icon's proportion."""
    n, x0, w, rad = 1024, 100, 824, 185
    plate = coverage(rounded_square(x0, x0, w, rad), n)
    shadow = Image.new('L', (n, n), 0)
    shadow.paste(plate, (0, 10))
    shadow = shadow.filter(ImageFilter.GaussianBlur(12)).point(lambda v: round(v * 0.3))
    im = Image.new('RGBA', (n, n), (0, 0, 0, 0))
    im.putalpha(shadow)
    grad = Image.new('RGBA', (n, n))
    top, bottom = rgba('#ffffff'), rgba('#ececef')
    for y in range(n):
        f = min(max((y - x0) / w, 0), 1)
        grad.paste(tuple(round(a + (b - a) * f) for a, b in zip(top, bottom)), (0, y, n, y + 1))
    grad.putalpha(plate)
    im = Image.alpha_composite(im, grad)
    geom = scaled(w)
    for key in ('cx', 'cy'):
        geom[key] += x0
    ring, pill = mark(**geom)
    im = paint(im, coverage(ring, n), INK)
    return paint(im, coverage(pill, n), LIVE_LIGHT)


def sync_line(rel, pattern, line):
    """Replaces the one line matching pattern in a hand-written file."""
    path = os.path.join(ROOT, rel)
    text = open(path, encoding='utf-8').read()
    new, count = re.subn(pattern, lambda _: line, text, flags=re.M)
    if count != 1:
        sys.exit(f'{rel}: expected one line matching {pattern!r}, found {count}')
    if new != text:
        write(rel, new)


def main():
    m = MASTER
    tile_geom = scaled(64)
    # Design masters.
    write('design/logo.svg', svg_tile(256, 64, tile_geom))
    write('design/logo-mark.svg', svg(256, svg_mark(m, 'currentColor', LIVE_LIGHT)))
    write('design/logo-mono.svg', svg(256, svg_mark(m, 'currentColor', 'currentColor')))
    icon256 = png_bytes(app_icon(256))
    write('design/logo.png', icon256)

    # Windows, Linux, notifications: the app icon. macOS: its own icon and the menu bar glyph.
    write('agent/assets/icon.png', icon256)
    write('agent/assets/icon.ico', ico([app_icon(s) for s in (16, 20, 24, 32, 40, 48, 64, 256)]))
    write('agent/assets/macicon.png', png_bytes(mac_icon()))
    write('agent/assets/menubar.png', png_bytes(draw(36, MENUBAR36, '#000000', '#000000')))

    # Android: adaptive launcher icon (108 dp canvas, 72 dp visible; the mark at the app icon's proportion), its
    # one-colour layer for themed icons, and the notification / brand glyph.
    k = 0.8 * 72 / 64
    launcher = times(m, k)
    launcher['cx'] += 54 - 32 * k
    launcher['cy'] += 54 - 32 * k
    ring, pill = mark(**launcher)
    res = 'android/shared/src/main/res/drawable/'
    write(res + 'ic_launcher_foreground.xml', android_vector(
        [('#FF09090B', path_d(ring, 3, ',')), ('#FF059669', path_d(pill, 3, ','))], 108,
        'Orbit logo on the 108dp adaptive canvas (72dp visible).', 108))
    write(res + 'ic_launcher_monochrome.xml', android_vector(
        [('#FF000000', path_d(ring + pill, 3, ','))], 108,
        'Orbit logo in one colour for themed icons (the system tints it); same place as the foreground.', 108))
    ring, pill = mark(**GLYPH24)
    write(res + 'ic_orbit.xml', android_vector(
        [('#FFFFFFFF', path_d(ring + pill, 3, ','))], 24,
        'Orbit logo in one colour on a 24 grid (notification icon, brand glyph; tinted where it is drawn).', 24))

    # iPhone: 1024 px, square, opaque, no rounding (iOS masks it).
    write('ios/Orbit/Assets.xcassets/AppIcon.appiconset/icon-1024.png',
          png_bytes(draw(1024, scaled(1024), INK, LIVE_LIGHT, PAPER, radius=0).convert('RGB')))

    # Dashboard: the "orbit" glyph (one colour, the pill tagged so a brand tile can colour it) and the favicon
    # (the 16 px app icon, as an inline SVG).
    ring, pill = mark(**GLYPH24)
    glyph = (f'<path fill="currentColor" stroke="none" d="{path_d(ring, 2)}"/>'
             f'<path class="pill" fill="currentColor" stroke="none" d="{path_d(pill, 2)}"/>')
    sync_line('agent/web/ui/src/lib/icons.ts', r"^  orbit: '.*',$", f"  orbit: '{glyph}',")
    fav = svg_tile(16, 16, SMALL[16], 2).strip().replace('"', "'").replace('#', '%23').replace('<', '%3C').replace('>', '%3E')
    sync_line('agent/web/ui/index.html', r'^<link rel="icon" .*>$', f'<link rel="icon" type="image/svg+xml" href="data:image/svg+xml,{fav}">')


if __name__ == '__main__':
    main()
