// SPDX-License-Identifier: GPL-3.0-or-later

package server

import "orbit/internal/audio"

// A phone holds the Windows default at the time of its request. PC sound
// supplies the exact endpoint that its loopback thread has opened.
func (audioVolume) listenOutput(id string) (string, muteVolume, error) {
	if id == "" {
		var err error
		if id, err = audio.DefaultListenOutput(); err != nil {
			return "", nil, err
		}
	}
	return id, audio.ListenOutput(id), nil
}

func (audioVolume) listenOutputIDs() ([]string, error) { return audio.ListenOutputIDs() }
