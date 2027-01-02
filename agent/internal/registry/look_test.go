// SPDX-License-Identifier: GPL-3.0-or-later

package registry

import (
	"testing"

	"orbit/internal/config"
	"orbit/internal/model"
)

func TestOfflinePCLook(t *testing.T) {
	c := config.Config{ID: "here", Devices: []config.Device{{ID: "pc", Name: "Desk", Kind: "pc", OutToken: "paired", LastLook: model.Look{Form: "mini", Picture: "a1"}}}}
	for _, d := range build(input{cfg: c}) {
		if d.ID == "pc" {
			if d.Online || d.Look == nil || d.Look.Picture != "a1" || d.Look.Form != "mini" {
				t.Fatalf("lost the offline PC's look: %+v", d.Look)
			}
			return
		}
	}
	t.Fatal("no offline PC")
}
