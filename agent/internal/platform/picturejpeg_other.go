// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !darwin

package platform

import "context"

// PictureJPEG: only macOS converts pictures itself.
func PictureJPEG(context.Context, string) []byte { return nil }
