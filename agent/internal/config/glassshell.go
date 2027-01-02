// SPDX-License-Identifier: GPL-3.0-or-later

package config

import "orbit/internal/glass/core"

// GlassShell is the Windows glass shell (PROTOCOL 70, docs/SHELL.md). Style is one of core.Styles: "off" (the
// default), "float", "bar", "rail" or "hub". Rest is one of core.Rests: what a style shows at rest, "clear" (the default:
// all of it while no window is there, else the notch), "notch", "small", "always" or "none".
type GlassShell struct {
	Style       string `json:"style"`
	Rest        string `json:"rest"`
	HideTaskbar bool   `json:"hideTaskbar"` // while it is on, Windows' own taskbar is hidden (default true)
	Light       bool   `json:"light"`       // no blur and no sheen under the pointer: faster on a weak PC (default false)
	TakeKeys    bool   `json:"takeKeys"`    // it reads the keyboard for a lone Win, Win+A, N, Tab and 1 to 0 and, in style hub, Alt+Tab (default true: it does so as soon as a style is chosen)
}

// defaultGlassShell is for a config in which nobody chose. Every release with the shell saves all its settings, so a saved
// rest stays as it is and only a missing one becomes this.
var defaultGlassShell = GlassShell{Style: string(core.Off), Rest: string(core.RestClear), HideTaskbar: true, TakeKeys: true}

// GlassStyles are the values of GlassShell.Style.
func GlassStyles() []string {
	var out []string
	for _, s := range core.Styles() {
		out = append(out, string(s))
	}
	return out
}

// GlassRests are the values of GlassShell.Rest.
func GlassRests() []string {
	var out []string
	for _, r := range core.Rests() {
		out = append(out, string(r))
	}
	return out
}

// TurnOn turns the shell on without naming a style: one that is on keeps its own, else it is the first of them, Float.
func (g *GlassShell) TurnOn() {
	if g.Style == string(core.Off) || !core.ValidStyle(g.Style) {
		g.Style = string(core.Float)
	}
}

// fix gives a config without the shell's settings its defaults, turns a style this version doesn't know off and reads
// such a rest as the notch: that covers the least, whatever a later version meant by it.
func (g *GlassShell) fix() (changed bool) {
	was := *g
	if was == (GlassShell{}) {
		*g = defaultGlassShell
	}
	if !core.ValidStyle(g.Style) {
		g.Style = string(core.Off)
	}
	if !core.ValidRest(g.Rest) {
		g.Rest = string(core.RestNotch)
	}
	return *g != was
}
