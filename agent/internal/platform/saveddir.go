// SPDX-License-Identifier: GPL-3.0-or-later

package platform

// SavedDir is the folder received files are saved to now (set by cmd/orbit: the server's, PROTOCOL 60.4); nil: only
// DownloadsDir. What a file toast may open is limited to these two.
var SavedDir func() string
