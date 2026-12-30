// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !windows && !darwin && !linux

package platform

import "time"

// UserIdle is unknown outside Windows: 0 (present).
func UserIdle() time.Duration { return 0 }

// IdleKnown: UserIdle can't tell here.
func IdleKnown() bool { return false }
