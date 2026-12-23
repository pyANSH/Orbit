// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"path/filepath"
	"sync"
	"time"
)

// What the Meetings page reads of each meeting's folder for PROTOCOL 66 (its marker, its hand-offs), remembered for a
// while. A vault on a synced drive (Google Drive, OneDrive streaming) can take tens of milliseconds a file, and the
// page lists every meeting: without this, each load read every folder's marker twice and listed every folder again.
// Orbit's own writes (markWrite, jobSave) refresh the entry at once; a change synced from another PC shows within
// meetCacheFor. Taking and updating a job read the folder itself, never this.

const meetCacheFor = 2 * time.Minute

type meetCacheEntry[T any] struct {
	at  time.Time
	val T
	ok  bool
}

type meetCacheMap[T any] struct {
	mu sync.Mutex
	m  map[string]meetCacheEntry[T]
}

func (c *meetCacheMap[T]) get(key string, load func() (T, bool)) (T, bool) {
	key = filepath.Clean(key)
	c.mu.Lock()
	e, hit := c.m[key]
	c.mu.Unlock()
	if hit && time.Since(e.at) < meetCacheFor {
		return e.val, e.ok
	}
	v, ok := load()
	c.mu.Lock()
	if c.m == nil {
		c.m = map[string]meetCacheEntry[T]{}
	}
	if len(c.m) > 4096 { // never grows without bound (folders renamed, meetings deleted)
		clear(c.m)
	}
	c.m[key] = meetCacheEntry[T]{at: time.Now(), val: v, ok: ok}
	c.mu.Unlock()
	return v, ok
}

func (c *meetCacheMap[T]) forget(key string) {
	c.mu.Lock()
	delete(c.m, filepath.Clean(key))
	c.mu.Unlock()
}

var (
	markCache meetCacheMap[catchMark]
	jobsCache meetCacheMap[[]jobAt]
	dirsCache meetCacheMap[[]string] // a Meetings folder's meeting folders (jobsAllCached)
)

// catchMarkCached is catchMarkOf, remembered.
func catchMarkCached(dir string) (catchMark, bool) {
	return markCache.get(dir, func() (catchMark, bool) { return catchMarkOf(dir) })
}

// jobsInCached is jobsIn, remembered.
func jobsInCached(dir string) []jobAt {
	j, _ := jobsCache.get(dir, func() ([]jobAt, bool) { return jobsIn(dir), true })
	return j
}

// meetCacheForget drops what is remembered of dir (after Orbit wrote in it).
func meetCacheForget(dir string) {
	markCache.forget(dir)
	jobsCache.forget(dir)
	dirsCache.forget(filepath.Dir(dir)) // a new meeting's folder
}
