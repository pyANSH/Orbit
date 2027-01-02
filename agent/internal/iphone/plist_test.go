// SPDX-License-Identifier: GPL-3.0-or-later

package iphone

import (
	"encoding/binary"
	"testing"
)

// binaryList is {"a": 5} as a binary property list, its table's trailer with the given sizes.
func binaryList(size, ref byte) []byte {
	b := []byte("bplist00")
	b = append(b, 0xd1, 1, 2, 0x51, 'a', 0x10, 5) // the dictionary at 8, "a" at 11, 5 at 13
	table := len(b)
	b = append(b, 8, 11, 13)
	t := make([]byte, 32)
	t[6], t[7] = size, ref
	binary.BigEndian.PutUint64(t[8:], 3)
	binary.BigEndian.PutUint64(t[24:], uint64(table))
	return append(b, t...)
}

func TestReadPlist(t *testing.T) {
	m, err := readPlist(binaryList(1, 1))
	if err != nil || m["a"] != uint64(5) {
		t.Fatalf("binary: %v %v", m, err)
	}
	m, err = readPlist(writePlist(map[string]any{"DeviceID": 7, "Name": "a<b"}))
	if err != nil || m["DeviceID"] != uint64(7) || m["Name"] != "a<b" {
		t.Fatalf("XML: %v %v", m, err)
	}
	for _, s := range [][2]byte{{0, 1}, {1, 0}, {9, 1}, {1, 9}, {8, 1}, {255, 255}} {
		if m, err := readPlist(binaryList(s[0], s[1])); err == nil {
			t.Errorf("sizes %v: read as %v, want an error", s, m)
		}
	}
}
