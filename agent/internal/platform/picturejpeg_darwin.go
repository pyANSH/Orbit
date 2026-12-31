// SPDX-License-Identifier: GPL-3.0-or-later

package platform

import (
	"context"
	"os"
	"os/exec"
)

// PictureJPEG is a picture file (HEIC, DNG…) as a JPEG of at most 3000 pixels a side; nil when it can't be read.
func PictureJPEG(ctx context.Context, file string) []byte {
	out := file + ".jpg"
	defer os.Remove(out)
	if exec.CommandContext(ctx, "/usr/bin/sips", "-s", "format", "jpeg", "-s", "formatOptions", "85", "-Z", "3000", file, "--out", out).Run() != nil {
		return nil
	}
	b, _ := os.ReadFile(out)
	return b
}
