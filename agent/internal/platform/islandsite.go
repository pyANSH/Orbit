// SPDX-License-Identifier: GPL-3.0-or-later

package platform

// IslandSiteSpec is the data the user approves at import. Only the host can
// add controls, select a profile and decide when to present the website.
type IslandSiteSpec struct {
	Version    int               `json:"version"`
	ID         string            `json:"id"`
	Name       string            `json:"name"`
	Title      string            `json:"title"`
	URL        string            `json:"url"`
	LoginHosts []string          `json:"loginHosts,omitempty"`
	Window     *IslandSiteWindow `json:"window,omitempty"`
}

// IslandSiteWindow gives the compact page size, in points, excluding host controls.
type IslandSiteWindow struct {
	Width  int `json:"width"`
	Height int `json:"height"`
}
