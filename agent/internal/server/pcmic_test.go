// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"os"
	"slices"
	"testing"

	"orbit/internal/audio"
)

// The other PC's microphone is asked for when a program records: a call, a dictation tool, the Windows Audio service
// (a Phone Link call), a program whose name can't be read. Never for Orbit itself.
func TestPCMicWant(t *testing.T) {
	got := pcMicWant([]audio.MicUser{
		{PID: 10, Exe: "Wispr Flow.exe"}, {PID: 11, Exe: "PhoneExperienceHost.exe"}, {PID: 12, Exe: ""},
		{PID: uint32(os.Getpid()), Exe: "Whatever.exe"}, {PID: 13, Exe: "PhoneExperienceHost.exe"}, {PID: 14, Exe: "chrome.exe"},
		{PID: 15, Exe: "Orbit.exe"}, {PID: 16, Exe: "audiodg.exe"}, {PID: 17, Exe: "svchost.exe"}, {PID: 18, Exe: ""},
	})
	if want := []string{"Wispr Flow.exe", "PhoneExperienceHost.exe", pcMicUnnamed, "chrome.exe", "svchost.exe"}; !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	if got := pcMicWant(nil); len(got) != 0 {
		t.Fatalf("nothing records: %v", got)
	}
}
