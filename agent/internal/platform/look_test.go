// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"strings"
	"testing"
)

func TestBoardMachine(t *testing.T) {
	for _, c := range []struct {
		name string
		in   boardNames
		want Machine
	}{
		{"a ThinkPad: the product name is an order code", boardNames{"LENOVO", "21CBCTO1WW", "ThinkPad X1 Carbon Gen 10", "ThinkPad X1 Carbon Gen 10", 10},
			Machine{"laptop", "graphite", "ThinkPad X1 Carbon Gen 10", "LENOVO"}},
		{"a Lenovo without a version", boardNames{"LENOVO", "82JU", "Not Specified", "Legion 5 15ACH6H", 10}, Machine{"gamingLaptop", "graphite", "Legion 5 15ACH6H", "LENOVO"}},
		{"a gaming laptop named by its version", boardNames{"LENOVO", "83DV", "LOQ 15IRX9", "LOQ 15IRX9", 10}, Machine{"gamingLaptop", "graphite", "LOQ 15IRX9", "LENOVO"}},
		{"a Dell", boardNames{"Dell Inc.", "XPS 13 9310", "", "XPS", 10}, Machine{"laptop", "graphite", "XPS 13 9310", "Dell Inc."}},
		{"a 2-in-1", boardNames{"HP", "HP ENVY x360 Convertible 15-eu0xxx", "Type1ProductConfigId", "103C_5335KV HP Envy", 31},
			Machine{"laptop", "graphite", "HP ENVY x360 Convertible 15-eu0xxx", "HP"}},
		{"a home-built PC", boardNames{"System manufacturer", "System Product Name", "System Version", "To be filled by O.E.M.", 3}, Machine{"tower", "graphite", "", ""}},
		{"another one", boardNames{"To Be Filled By O.E.M.", "To Be Filled By O.E.M.", "To Be Filled By O.E.M.", "Default string", 3}, Machine{"tower", "graphite", "", ""}},
		{"only the family says something", boardNames{"ASUS", "Default string", "1.0", "ROG Strix", 3}, Machine{"tower", "graphite", "ROG Strix", "ASUS"}},
		{"an all-in-one", boardNames{"HP", "HP All-in-One 24-df1xxx", "", "", 13}, Machine{"allInOne", "graphite", "HP All-in-One 24-df1xxx", "HP"}},
		{"a mini PC", boardNames{"Intel(R) Client Systems", "NUC11PAHi5", "M15513-302", "PA", 35}, Machine{"mini", "graphite", "NUC11PAHi5", "Intel(R) Client Systems"}},
		{"a rack server", boardNames{"Dell Inc.", "PowerEdge R640", "Not Specified", "PowerEdge", 23}, Machine{"server", "graphite", "PowerEdge R640", "Dell Inc."}},
		{"a virtual machine: the chassis says nothing", boardNames{"QEMU", "Standard PC (Q35 + ICH9, 2009)", "pc-q35-8.2", "", 1},
			Machine{"", "graphite", "Standard PC (Q35 + ICH9, 2009)", "QEMU"}},
		{"nothing at all", boardNames{}, Machine{"", "graphite", "", ""}},
		{"Linux on a Mac", boardNames{"Apple Inc.", "MacBookPro16,1", "1.0", "MacBook Pro", 9}, Machine{"laptop", "silver", "MacBook Pro", "Apple Inc."}},
	} {
		if got := c.in.machine(); got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
	if got := (boardNames{product: strings.Repeat("x", 200)}).machine().Model; len([]rune(got)) != 80 {
		t.Errorf("a long name: %d characters", len([]rune(got)))
	}
}

func TestMacMachine(t *testing.T) {
	for _, c := range []struct{ id, name, form, model string }{
		{"Mac16,1", "MacBook Pro (14-inch, Nov 2024)", "laptop", "MacBook Pro (14-inch, Nov 2024)"},
		{"Mac14,3", "Mac mini (2023)", "mini", "Mac mini (2023)"},
		{"Mac13,1", "Mac Studio (2022)", "mini", "Mac Studio (2022)"},
		{"Mac14,8", "Mac Pro (2023)", "tower", "Mac Pro (2023)"},
		{"Mac15,4", "iMac (24-inch, 2023)", "allInOne", "iMac (24-inch, 2023)"},
		{"MacBookAir9,1", "", "laptop", "MacBook Air"},
		{"iMacPro1,1", "", "allInOne", "iMac Pro"},
		{"Macmini8,1", "", "mini", "Mac mini"},
		{"MacPro7,1", "", "tower", "Mac Pro"},
		{"VirtualMac2,1", "", "", ""},
	} {
		if got := macMachine(c.id, c.name); got != (Machine{c.form, "silver", c.model, "Apple"}) {
			t.Errorf("%s %q: %+v", c.id, c.name, got)
		}
	}
}

// A wallpaper in a folder macOS guards is only read when Orbit already has the permission: looking never asks.
func TestMacMayRead(t *testing.T) {
	const home = "/Users/alex"
	for _, c := range []struct {
		path, granted string
		want          bool
	}{
		{"/System/Library/CoreServices/DefaultDesktop.heic", "", true},
		{home + "/Pictures/hills.jpg", "", true},
		{home + "/Documents/hills.jpg", "", false},
		{home + "/documents/hills.jpg", "SystemPolicyDesktopFolder", false},
		{home + "/Documents/hills.jpg", "SystemPolicyDocumentsFolder", true},
		{home + "/Desktop/hills.jpg", "SystemPolicyDesktopFolder", true},
		{home + "/Downloads/hills.jpg", "", false},
		{"/Volumes/Disk/hills.jpg", "SystemPolicyRemovableVolumes", false},
		{home + "/Pictures/Photos Library.photoslibrary/originals/1/a.heic", "", false},
		{home + "/Library/Mobile Documents/com~apple~CloudDocs/hills.jpg", "", false},
		{home + "/Library/Mobile Documents/com~apple~CloudDocs/hills.jpg", "SystemPolicyAllFiles", true},
	} {
		if got := macMayRead(c.path, home, func(s string) bool { return s == c.granted }); got != c.want {
			t.Errorf("%s with %q: %v", c.path, c.granted, got)
		}
	}
}

func TestLinuxWallpaper(t *testing.T) {
	const conf = `[Containments][1]
lastScreen[$i]=1
wallpaperplugin=org.kde.image

[Containments][1][Wallpaper][org.kde.image][General]
Image=file:///home/alex/other.png

[Containments][7]
lastScreen=0
wallpaperplugin=org.kde.image

[Containments][7][Wallpaper][org.kde.image][General]
Image=file:///home/alex/My%20hills.jpg
`
	if got := kdeWallpaper(conf, ""); got != "/home/alex/My hills.jpg" {
		t.Errorf("kde: %q", got)
	}
	if got := kdeWallpaper(strings.ReplaceAll(conf, "wallpaperplugin=org.kde.image", "wallpaperplugin=org.kde.color"), ""); got != "" {
		t.Errorf("a colour on kde: %q", got)
	}
	more := conf + `
[Containments][12]
activityId=work
lastScreen=0
wallpaperplugin=org.kde.image

[Containments][12][Wallpaper][org.kde.image][General]
Image=/home/alex/work.jpg
`
	for activity, want := range map[string]string{kdeActivity("[main]\ncurrentActivity=work\n"): "/home/alex/work.jpg", "gone": "/home/alex/My hills.jpg"} {
		for range 20 { // the same each time
			if got := kdeWallpaper(more, activity); got != want {
				t.Fatalf("activity %q: %q", activity, got)
			}
		}
	}
	for in, want := range map[string]string{"'file:///usr/share/backgrounds/a%20b.png'\n": "/usr/share/backgrounds/a b.png", "''\n": "", "'https://example.com/a.png'": ""} {
		if got := wallpaperURI(gsettingsText(in)); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}
