// SPDX-License-Identifier: GPL-3.0-or-later

// Package music turns what the PC plays into the bars the phone's deck draws (GET /api/deck/bands): a few spectrum
// bands about 30 times a second, the beat and a tempo estimate. Nothing here keeps audio beyond the few seconds it
// looks at.
package music

import (
	"math"
	"math/cmplx"
)

// fft is an in-place radix-2 FFT; len(x) must be a power of two.
func fft(x []complex128) {
	n := len(x)
	for i, j := 1, 0; i < n; i++ {
		bit := n >> 1
		for ; j&bit != 0; bit >>= 1 {
			j ^= bit
		}
		j ^= bit
		if i < j {
			x[i], x[j] = x[j], x[i]
		}
	}
	for size := 2; size <= n; size <<= 1 {
		w := cmplx.Exp(complex(0, -2*math.Pi/float64(size)))
		for start := 0; start < n; start += size {
			wk := complex(1, 0)
			for k := 0; k < size/2; k++ {
				a, b := x[start+k], x[start+k+size/2]*wk
				x[start+k], x[start+k+size/2] = a+b, a-b
				wk *= w
			}
		}
	}
}

// spectrum is the magnitude spectrum (n/2 bins) of a Hann-windowed frame; win and buf are reused scratch.
type spectrum struct {
	win []float64
	buf []complex128
	mag []float64
}

func newSpectrum(n int) *spectrum {
	s := &spectrum{win: make([]float64, n), buf: make([]complex128, n), mag: make([]float64, n/2)}
	for i := range s.win {
		s.win[i] = 0.5 - 0.5*math.Cos(2*math.Pi*float64(i)/float64(n-1))
	}
	return s
}

// of fills and returns s.mag for frame (len n), magnitudes scaled so a full-scale sine peaks near 1.
func (s *spectrum) of(frame []float32) []float64 {
	for i, v := range frame {
		s.buf[i] = complex(float64(v)*s.win[i], 0)
	}
	fft(s.buf)
	scale := 4 / float64(len(frame)) // Hann's coherent gain is 0.5, one-sided spectrum ×2
	for i := range s.mag {
		s.mag[i] = cmplx.Abs(s.buf[i]) * scale
	}
	return s.mag
}

// bandEdges splits lo..hi Hz into n log-spaced bands over bins of an FFT of size size at rate; each band holds at
// least one bin. It returns n+1 bin indices.
func bandEdges(n int, lo, hi float64, rate, size int) []int {
	edges := make([]int, n+1)
	binHz := float64(rate) / float64(size)
	prev := -1
	for i := 0; i <= n; i++ {
		f := lo * math.Pow(hi/lo, float64(i)/float64(n))
		b := int(math.Round(f / binHz))
		if b <= prev {
			b = prev + 1
		}
		b = min(b, size/2)
		edges[i] = b
		prev = b
	}
	return edges
}

// bandLevels is each band's level in dBFS (the loudest bin's magnitude in it), floor -90.
func bandLevels(mag []float64, edges []int, out []float64) {
	for i := 0; i+1 < len(edges); i++ {
		peak := 0.0
		for b := edges[i]; b < edges[i+1] && b < len(mag); b++ {
			peak = max(peak, mag[b])
		}
		out[i] = max(20*math.Log10(peak+1e-12), -90)
	}
}
