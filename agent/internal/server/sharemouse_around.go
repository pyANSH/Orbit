// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"fmt"
	"slices"

	"orbit/internal/config"
	"orbit/internal/sharemouse"
)

// Two Windows PCs and the phones round them (internal/sharemouse/around.go, PROTOCOL 51.1a): the other PC's displays
// lie as the person drew them, a phone may sit at any of them, and nothing lies on anything else. The other PC is not
// asked for anything new: it gets positions in its own desktop's pixels as before, so any Orbithread works there.
// Only a pair whose profile says so (compat.ShareMouse.Around); every other PC keeps its older rules.

// shareAroundPeer reports whether that holds between this PC and a device of that kind and system.
func shareAroundPeer(kind, os string) bool { return peerProfile(kind, os).ShareMouse.Around }

// shareAroundID is the same for a paired device by its id (one paired by an older Orbithread has no system stored).
func (s *Server) shareAroundID(id string) bool {
	dv, ok := s.cfg.Get().Device(id)
	if ok && dv.OS == "" {
		if d, known := s.shareDevice(id); known {
			dv.OS = d.OS
		}
	}
	return ok && shareAroundPeer(dv.Kind, dv.OS)
}

func (d shareDevice) around() bool { return !d.phone && shareAroundPeer(d.dev.Kind, d.dev.OS) }

// shareAround reports whether there is such a PC: the phones' places then follow the new rules.
func shareAround(devs []shareDevice) bool { return slices.ContainsFunc(devs, shareDevice.around) }

func layoutOf(ls []config.ShareLayout, id string) config.ShareLayout {
	if i := slices.IndexFunc(ls, func(l config.ShareLayout) bool { return l.ID == id }); i >= 0 {
		return ls[i]
	}
	return config.ShareLayout{ID: id}
}

func setLayout(ls []config.ShareLayout, l config.ShareLayout) []config.ShareLayout {
	ls = slices.Clone(ls)
	if i := slices.IndexFunc(ls, func(o config.ShareLayout) bool { return o.ID == l.ID }); i >= 0 {
		ls[i] = l
		return ls
	}
	return append(ls, l)
}

func cfgRects(rs []sharemouse.Rect) []config.ShareRect {
	out := make([]config.ShareRect, 0, len(rs))
	for _, r := range rs {
		out = append(out, config.ShareRect{X: r.X, Y: r.Y, W: r.W, H: r.H})
	}
	return out
}

func smRects(rs []config.ShareRect) []sharemouse.Rect {
	out := make([]sharemouse.Rect, 0, len(rs))
	for _, r := range rs {
		out = append(out, sharemouse.Rect{X: r.X, Y: r.Y, W: r.W, H: r.H})
	}
	return out
}

// deskAround is d's own desktop as it last said it (before a restart too), and as the person laid it out (nil: as it
// is; also while the PC has other displays than the ones laid out).
func (s *Server) deskAround(cfg config.Config, d shareDevice) (own sharemouse.Desk, at []sharemouse.Point) {
	st := s.smState()
	lay := layoutOf(cfg.ShareMouse.Layouts, d.dev.ID)
	st.mu.Lock()
	said := st.desks[d.dev.ID].Known() || st.sizes[d.dev.ID].W > 0
	st.mu.Unlock()
	own = st.deskOf(d.dev.ID)
	if !said && len(lay.Own) > 0 {
		own = sharemouse.Desk{Scale: lay.Scale, Rects: smRects(lay.Own)}
	}
	if len(lay.At) < 2 || len(lay.At) != len(lay.For) || len(lay.At) != len(own.Rects) {
		return own, nil
	}
	for _, r := range own.Rects { // its displays may come in another order than then
		i := slices.Index(lay.For, config.ShareRect{X: r.X, Y: r.Y, W: r.W, H: r.H})
		if i < 0 {
			return own, nil
		}
		at = append(at, sharemouse.Point{X: lay.At[i].X, Y: lay.At[i].Y})
	}
	return own, at
}

// shareKeepDesk notes the displays a PC said, for while it is off.
func (s *Server) shareKeepDesk(id string, d sharemouse.Desk) {
	cfg := s.cfg.Get()
	if !s.shareAroundID(id) {
		return
	}
	lay := layoutOf(cfg.ShareMouse.Layouts, id)
	if lay.Scale == d.Scale && slices.Equal(lay.Own, cfgRects(d.Rects)) {
		return
	}
	if _, err := s.cfg.Update(func(c *config.Config) error {
		l := layoutOf(c.ShareMouse.Layouts, id)
		l.Scale, l.Own = d.Scale, cfgRects(d.Rects)
		c.ShareMouse.Layouts = setLayout(c.ShareMouse.Layouts, l)
		return nil
	}); err != nil {
		logf("sharemouse: couldn't keep %s's screens: %v", id, err)
	}
}

// placeAround is where d lies with its desktop at spot: as the person laid its displays out if that works with this
// PC's screens now, else as its Windows has them, moved off anything it would lie on (solid: the PCs placed before).
func (s *Server) placeAround(cfg config.Config, d shareDevice, screens []sharemouse.Screen, spot sharemouse.Spot, solid []sharemouse.Rect) planePC {
	scale := s.shareScale()
	own, at := s.deskAround(cfg, d)
	free := func(rs []sharemouse.Rect) bool {
		return !sharemouse.OnScreens(screens, rs) && !slices.ContainsFunc(rs, func(r sharemouse.Rect) bool {
			return slices.ContainsFunc(solid, func(o sharemouse.Rect) bool { return sharemouse.Overlap(r, o, sharemouse.Touch) })
		})
	}
	if at != nil {
		if rs := own.Arranged(at).On(spot, scale); free(rs) && sharemouse.Joined(screens, rs) {
			return planePC{spot: spot, rects: rs, own: own, at: at}
		}
	}
	rs := own.On(spot, scale)
	if !free(rs) || len(sharemouse.WorldLinks(d.dev.ID, screens, rs, nil)) == 0 {
		if by, ok := sharemouse.Settle(screens, rs, solid); ok {
			for i := range rs {
				rs[i].X, rs[i].Y = rs[i].X+by.X, rs[i].Y+by.Y
			}
		}
	}
	return planePC{spot: spot, rects: rs, own: own}
}

// planeSolids is the PCs on the plane a phone may sit at, and the displays of the others.
func planeSolids(devs []shareDevice, plane map[string]planePC) (pcs []sharemouse.PCRects, others []sharemouse.Rect) {
	for _, d := range devs {
		pc, ok := plane[d.dev.ID]
		switch {
		case !ok:
		case d.around():
			pcs = append(pcs, sharemouse.PCRects{ID: d.dev.ID, Rects: pc.rects})
		default:
			others = append(others, pc.rects...)
		}
	}
	return pcs, others
}

// shareResolve is where the devices with a side sit now.
func shareResolve(screens []sharemouse.Screen, devs []shareDevice, plane map[string]planePC, places []sharemouse.Place, tiles map[string]sharemouse.Size) []sharemouse.Place {
	if !shareAround(devs) {
		return sharemouse.Resolve(screens, atHome(screens, places), tiles)
	}
	pcs, others := planeSolids(devs, plane)
	return sharemouse.ResolveAround(screens, pcs, places, tiles, others)
}

// atHome is places without the other PCs (there is none that may have a phone): one at such a PC is at this PC's
// main screen, on the same side.
func atHome(screens []sharemouse.Screen, places []sharemouse.Place) []sharemouse.Place {
	prim, _ := sharemouse.Primary(screens)
	out := slices.Clone(places)
	for i := range out {
		if out[i].On != "" {
			out[i].On, out[i].Screen = "", prim.Index
		}
	}
	return out
}

// sharePhoneLinks is the phones' stretches.
func sharePhoneLinks(screens []sharemouse.Screen, devs []shareDevice, plane map[string]planePC, phones []sharemouse.Place, tiles map[string]sharemouse.Size) []sharemouse.Link {
	if !shareAround(devs) {
		return sharemouse.Links(screens, atHome(screens, phones), tiles)
	}
	pcs, _ := planeSolids(devs, plane)
	return sharemouse.LinksAround(screens, pcs, shareResolve(screens, devs, plane, phones, tiles), tiles)
}

// shareCheckPlaces judges the phones' places of a PUT; spots and layouts are the ones that will hold with them.
func (s *Server) shareCheckPlaces(cfg config.Config, devs []shareDevice, list []sharemouse.Place, tiles map[string]sharemouse.Size, names map[string]string) ([]sharemouse.Place, error) {
	screens := s.shareScreens()
	if !shareAround(devs) {
		for i := range list {
			list[i].On = ""
		}
		return sharemouse.Check(screens, list, tiles, names)
	}
	pcs, _ := planeSolids(devs, s.sharePlane(cfg, devs, screens))
	return sharemouse.CheckAround(screens, pcs, list, tiles, names)
}

// shareCheckLayout is the desktop of a PC in a PUT as it is to be drawn at at: its displays at in.Displays, as they
// lie now (nil), or as its Windows has them (none). lay is the layout to store.
func (s *Server) shareCheckLayout(cfg config.Config, d shareDevice, in shareSpotJSON, at sharemouse.Point, was *planePC) (drawn sharemouse.Desk, spot sharemouse.Spot, lay config.ShareLayout, err error) {
	scale := s.shareScale()
	own, cur := s.deskAround(cfg, d)
	lay = layoutOf(cfg.ShareMouse.Layouts, d.dev.ID)
	if in.Displays == nil {
		if was != nil && was.at == nil { // laid out, but drawn as its own now (it doesn't work with the screens as they are)
			cur = nil
		}
		drawn = own.Arranged(cur)
		return drawn, drawn.SpotAt(at, scale), lay, nil
	}
	if len(*in.Displays) == 0 {
		lay.For, lay.At = nil, nil
		return own, own.SpotAt(at, scale), lay, nil
	}
	if len(*in.Displays) != len(own.Rects) {
		return drawn, spot, lay, &sharemouse.PlaceError{Code: sharemouse.CodeBad, Msg: fmt.Sprintf("%s's screens changed. Try again.", d.dev.Name)}
	}
	drawnAt := make([]sharemouse.Point, 0, len(own.Rects))
	for _, p := range *in.Displays {
		if p.X < -1<<20 || p.X > 1<<20 || p.Y < -1<<20 || p.Y > 1<<20 {
			return drawn, spot, lay, &sharemouse.PlaceError{Code: sharemouse.CodeBad, Msg: "That arrangement couldn't be read."}
		}
		drawnAt = append(drawnAt, sharemouse.Point{X: at.X + p.X, Y: at.Y + p.Y})
	}
	pts, spot := own.Arrange(drawnAt, scale)
	drawn = own.Arranged(pts)
	lay.For, lay.At = nil, nil
	if !slices.Equal(drawn.Rects, own.Rects) { // (drawn as its Windows has them: nothing to keep)
		lay.For = cfgRects(own.Rects)
		for _, p := range pts {
			lay.At = append(lay.At, config.SharePoint{X: p.X, Y: p.Y})
		}
	}
	return drawn, spot, lay, nil
}

// spotTold is sp as PC id hears it. That PC's own mouse follows its Windows, not the layout drawn here, so with one
// it is told a spot at which its displays, as its Windows has them, lie beside this PC's screens.
func (s *Server) spotTold(cfg config.Config, id string, sp config.ShareSpot) config.ShareSpot {
	if sp.Off || !s.shareAroundID(id) || len(layoutOf(cfg.ShareMouse.Layouts, id).At) == 0 {
		return sp
	}
	for _, d := range s.shareDevices() {
		if d.dev.ID != id {
			continue
		}
		scale := s.shareScale()
		own, _ := s.deskAround(cfg, d)
		if by, ok := sharemouse.Settle(s.shareScreens(), own.On(sharemouse.Spot{X: sp.X, Y: sp.Y}, scale), nil); ok {
			sp.X, sp.Y = sp.X+float64(by.X)/scale, sp.Y+float64(by.Y)/scale
		}
	}
	return sp
}
