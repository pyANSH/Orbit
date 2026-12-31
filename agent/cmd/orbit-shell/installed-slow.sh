#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-3.0-or-later
# From WSL: installed.sh for TestInstalledSlow (slow_windows_test.go): the installed Orbithread slowed down to a weak laptop on battery,
# with the user's own content, judged by its own record. About 4 minutes for each style, 7 when it has to be measured three times at rest: so
# two runs with two styles each, and each run ends by itself after 18 minutes at most. It restarts the user's Orbithread, shows the shell's
# panels, and leaves it as it was. Usage: installed-slow.sh <folder on a Windows drive> [style or ""] [plain]
# plain: not slowed down, as fast as this PC is.
here="$(dirname "$0")"
if [ -n "${2:-}" ]; then
  runs=("$2")
else
  runs=("float bar" "rail hub")
fi
failed=0
for styles in "${runs[@]}"; do
  ORBIT_SLOW_STYLE="$styles" ORBIT_SLOW_PLAIN="${3:-}" "$here/installed.sh" "$1" TestInstalledSlow || failed=1
done
exit $failed
