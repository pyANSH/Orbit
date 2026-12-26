// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !darwin

package platform

func OpenIslandSite(instance string, spec IslandSiteSpec) error { return ErrUnsupported }
func HideIslandSite(id string)                                  {}
func RemoveIslandSite(id string) error                          { return ErrUnsupported }
func IslandSiteBusy() bool                                      { return true }
