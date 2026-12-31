// SPDX-License-Identifier: GPL-3.0-or-later

//go:build windows && amd64

package main

import (
	"flag"
	"fmt"
	"image"
	"image/jpeg"
	"os"
	"path/filepath"
	"sync"
	"time"

	"orbit/internal/glass/core"
)

// -tour records a short film of every style for a demo: the style comes in over the mockup's wallpaper, each of its
// panels, also those behind the keys, opens and closes, and the screen is saved as JPEG frames named <style>-<milliseconds>.jpg. A video encoder
// outside joins them (the milliseconds give each frame's time). Grabbing the screen costs CPU in this process, so a
// tour says nothing about performance: -check frames does.
var tour = flag.String("tour", "", "save frames of a tour through every style in this folder")

const (
	tourEvery = time.Second / 15
	tourRest  = 2500 * time.Millisecond
	tourOpen  = 3 * time.Second
	tourGap   = 900 * time.Millisecond
)

func (w *worker) tour(s core.Style) error {
	if !visible() {
		return errScreen
	}
	if err := os.MkdirAll(*tour, 0o755); err != nil {
		return err
	}
	mon, _ := primary()
	_, end := backdrop(wallpaper(int(mon.r-mon.l), int(mon.b-mon.t)), false) // nothing of the user's is in the film
	defer end()
	time.Sleep(300 * time.Millisecond)

	type frame struct {
		at  time.Duration
		img *image.RGBA
	}
	frames, stop := make(chan frame, 8), make(chan struct{})
	var grabbing, writing sync.WaitGroup
	var failed error
	var failMu sync.Mutex
	for i := 0; i < 4; i++ {
		writing.Add(1)
		go func() {
			defer writing.Done()
			for f := range frames {
				name := filepath.Join(*tour, fmt.Sprintf("%s-%06d.jpg", s, f.at.Milliseconds()))
				if err := writeJPEG(name, f.img); err != nil {
					failMu.Lock()
					failed = err
					failMu.Unlock()
				}
			}
		}()
	}
	grabbing.Add(1)
	go func() {
		defer grabbing.Done()
		start := time.Now()
		t := time.NewTicker(tourEvery)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				select {
				case frames <- frame{time.Since(start), grab()}:
				default: // the writers are behind: this frame is left out, the one before shows longer
				}
			}
		}
	}()
	finish := func() error {
		close(stop)
		grabbing.Wait()
		close(frames)
		writing.Wait()
		return failed
	}

	if err := w.open(s, true); err != nil {
		finish()
		return err
	}
	rest := tourRest
	if s == core.Hub { // its toast rises from the bead and sinks back first
		rest = settleFor
	}
	time.Sleep(rest)
	for _, p := range openWith[s] {
		w.shell().Toggle(p)
		time.Sleep(tourOpen)
		if _, ui, _ := w.seen.now(); ui.IsOpen(p) { // the dock goes by itself
			w.shell().Toggle(p)
		}
		time.Sleep(tourGap)
	}
	names, bring, back := w.scenes(s)
	for _, name := range names {
		bring[name]()
		time.Sleep(tourOpen)
		back()
		time.Sleep(tourGap)
	}
	w.Stop() // the style sinks away in the film too
	time.Sleep(600 * time.Millisecond)
	return finish()
}

func writeJPEG(name string, img image.Image) error {
	f, err := os.Create(name)
	if err != nil {
		return err
	}
	if err := jpeg.Encode(f, img, &jpeg.Options{Quality: 90}); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
