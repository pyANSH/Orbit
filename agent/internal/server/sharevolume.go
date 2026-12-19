// SPDX-License-Identifier: GPL-3.0-or-later

package server

import (
	"encoding/binary"
	"math"
	"sync"
	"time"

	"orbit/internal/config"
	"orbit/internal/platform"
	"orbit/internal/sharemouse"
)

// The volume keys for another PC's sound (beside pcsound.go). While the mouse is on a PC whose sound plays here, this
// PC's volume keys (a Mac's: platform.SetVolumeKeys) change how loud that sound plays here, and nothing else: a film
// playing on this PC keeps its volume while a meeting on the other PC gets quieter. The level is kept per PC
// (ShareMouse.SoundVol). The PC the mouse is on shows a bar with it ("vol"), where the person is looking. Anywhere
// else (the mouse here, or that PC's sound not playing here) the keys change this PC's volume as always.
//
//	vol {n: percent, off: muted}   sharing PC → the PC the mouse is on: show the volume bar

// shareHelloVol: "hello" v from this version on: "vol" is understood.
const shareHelloVol = 7

const volSteps = 16 // a press moves the level by one of these, as macOS's own keys do

// The operating system's part; tests replace it.
var (
	volumeKeys     = platform.SetVolumeKeys
	volumeShow     = platform.ShowVolume
	volumeSaveWait = 1500 * time.Millisecond
)

type pcVol struct {
	level float64
	muted bool
}

type volState struct {
	mu   sync.Mutex
	pcs  map[string]*pcVol
	save *time.Timer
}

var volStates sync.Map // *Server → *volState

func (s *Server) volSt() *volState {
	v, _ := volStates.LoadOrStore(s, &volState{pcs: map[string]*pcVol{}})
	return v.(*volState)
}

// pcVolOf is PC id's level here (under st.mu).
func (s *Server) pcVolOf(st *volState, id string) *pcVol {
	v := st.pcs[id]
	if v == nil {
		v = &pcVol{level: 1}
		if l, ok := s.cfg.Get().ShareMouse.SoundVol[id]; ok && l >= 0 && l <= 1 {
			v.level = l
		}
		st.pcs[id] = v
	}
	return v
}

// pcVolGain is what PC id's samples are multiplied by: the level on a curve that sounds even (half way is about
// 12 dB down), 0 when muted.
func (s *Server) pcVolGain(id string) float64 {
	st := s.volSt()
	st.mu.Lock()
	defer st.mu.Unlock()
	v := s.pcVolOf(st, id)
	if v.muted {
		return 0
	}
	return v.level * v.level
}

// volumeKey is asked at every press of a volume key (on the tap's thread: it never blocks): step +1, -1, or 0 for
// mute. true takes the press from the system.
func (s *Server) volumeKey(step int) bool {
	if s.paused() {
		return false
	}
	ph, id := s.smState().m.Where()
	if ph != sharemouse.Away || s.pcSoundState(id) != soundPlaying {
		return false
	}
	st := s.volSt()
	st.mu.Lock()
	v := s.pcVolOf(st, id)
	if step == 0 {
		v.muted = !v.muted
	} else {
		v.muted = false
		v.level = min(max(math.Round(v.level*volSteps)+float64(step), 0), volSteps) / volSteps
	}
	level, muted := v.level, v.muted
	if st.save == nil {
		st.save = time.AfterFunc(volumeSaveWait, func() { s.volSave(st) })
	} else {
		st.save.Reset(volumeSaveWait)
	}
	st.mu.Unlock()
	s.volSay(id, level, muted) // in order, and never blocking: the link's send only queues
	return true
}

// volSay shows the level on the PC the mouse is on, and logs it.
func (s *Server) volSay(id string, level float64, muted bool) {
	st := s.smState()
	st.mu.Lock()
	l, _ := st.links[id].(*pcLink)
	st.mu.Unlock()
	if l != nil && l.peerV.Load() >= shareHelloVol {
		l.send(shareLine{T: "vol", N: int(math.Round(level * 100)), Off: muted})
	}
	name := s.pcSoundName(id)
	if muted {
		go logf("pc sound: %s's sound muted here (volume key)", name)
	} else {
		go logf("pc sound: %s's sound plays here at %d%% (volume key)", name, int(math.Round(level*100)))
	}
}

// volSave writes the levels to the config (a held key writes once).
func (s *Server) volSave(st *volState) {
	st.mu.Lock()
	levels := map[string]float64{}
	for id, v := range st.pcs {
		levels[id] = v.level
	}
	st.mu.Unlock()
	s.cfg.Update(func(c *config.Config) error {
		for id, l := range levels {
			if l == 1 {
				delete(c.ShareMouse.SoundVol, id)
				continue
			}
			if c.ShareMouse.SoundVol == nil {
				c.ShareMouse.SoundVol = map[string]float64{}
			}
			c.ShareMouse.SoundVol[id] = l
		}
		if len(c.ShareMouse.SoundVol) == 0 {
			c.ShareMouse.SoundVol = nil
		}
		return nil
	})
}

// volApply multiplies the PCM16 frames in b by gain, moving from *last to gain over the block so a change never
// clicks. *last becomes gain.
func volApply(b []byte, last *float64, gain float64) {
	from := *last
	*last = gain
	if from == 1 && gain == 1 {
		return
	}
	n := len(b) / 2
	for i := range n {
		g := gain
		if from != gain {
			g = from + (gain-from)*float64(i+1)/float64(n)
		}
		v := float64(int16(binary.LittleEndian.Uint16(b[2*i:]))) * g
		binary.LittleEndian.PutUint16(b[2*i:], uint16(int16(min(max(math.Round(v), -32768), 32767))))
	}
}
