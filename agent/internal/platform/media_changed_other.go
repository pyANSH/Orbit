// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !darwin

package platform

import (
	"context"
	"time"
)

// SetMediaChanged is the Mac's hook for a player's playback notification (media_darwin.go); elsewhere nothing
// reports a change by itself, so f never runs.
func SetMediaChanged(f func()) {}

// Cider is asked directly only on a Mac (media_cider_darwin.go); Windows and Linux see it like any other player.

func Cider() CiderStatus                     { return CiderStatus{} }
func ConnectCider(ctx context.Context) error { return ErrUnsupported }
func DisconnectCider() error                 { return ErrUnsupported }

func ReadIslandModes(*MediaIslandItem)                                {}
func ControlIslandMedia(MediaIslandItem, string, time.Duration) error { return ErrUnsupported }
