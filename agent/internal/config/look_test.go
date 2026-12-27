// SPDX-License-Identifier: GPL-3.0-or-later

package config

import "testing"

// A new or older config shares the wallpaper and leaves the form to the PC; values it doesn't know go, above all a
// picture id that could be a path.
func TestLook(t *testing.T) {
	c := Memory(Config{ID: "a", Name: "Desk"}).Get()
	if c.Look != (Look{}) || c.Look.NoWallpaper {
		t.Errorf("default: %+v", c.Look)
	}
	c = Memory(Config{ID: "a", Name: "Desk", Look: Look{Form: "phone", Finish: "gold", Picture: "../../config.json"}}).Get()
	if c.Look != (Look{}) {
		t.Errorf("bad values kept: %+v", c.Look)
	}
	good := Look{Form: "mini", Finish: "black", NoWallpaper: true, Picture: "0123abcd"}
	if c = Memory(Config{ID: "a", Name: "Desk", Look: good}).Get(); c.Look != good {
		t.Errorf("good values: %+v", c.Look)
	}
}
