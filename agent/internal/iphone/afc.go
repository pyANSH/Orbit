// SPDX-License-Identifier: GPL-3.0-or-later

package iphone

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"time"
)

// Files is the phone's media folder (photos and videos), what Finder and Image Capture read too. Only the calls that
// list and read are here. One request at a time.
type Files struct {
	c   net.Conn
	end func()
	n   uint64
}

const (
	afcStatus  = 1
	afcData    = 2
	afcReadDir = 3
	afcInfo    = 10
	afcOpen    = 13
	afcOpened  = 14
	afcRead    = 15
	afcClose   = 20
	afcMagic   = "CFA6LPAA"
	afcChunk   = 1 << 20
)

// ErrNoFile: the phone doesn't have it (any more).
var ErrNoFile = errors.New("not on the phone")

// OpenFiles opens the media folder; ctx's deadline holds for everything read from it.
func (p Phone) OpenFiles(ctx context.Context) (*Files, error) {
	c, end, err := p.service(ctx, "com.apple.afc")
	if err != nil {
		return nil, err
	}
	return &Files{c: c, end: end}, nil
}

func (f *Files) Close() { f.end() }

func (f *Files) packet(op uint64, args []byte) []byte {
	f.n++
	b := append(make([]byte, 0, 40+len(args)), afcMagic...)
	for _, v := range []uint64{uint64(40 + len(args)), uint64(40 + len(args)), f.n, op} {
		b = binary.LittleEndian.AppendUint64(b, v)
	}
	return append(b, args...)
}

func (f *Files) ask(op uint64, args []byte) (uint64, []byte, error) {
	if _, err := f.c.Write(f.packet(op, args)); err != nil {
		return 0, nil, err
	}
	return f.answer()
}

var errRefused = errors.New("the phone refused")

func (f *Files) answer() (uint64, []byte, error) {
	head := make([]byte, 40)
	if _, err := io.ReadFull(f.c, head); err != nil {
		return 0, nil, err
	}
	size := binary.LittleEndian.Uint64(head[8:])
	if string(head[:8]) != afcMagic || size < 40 || size > 64<<20 {
		return 0, nil, errors.New("the phone's answer can't be read")
	}
	data := make([]byte, size-40)
	if _, err := io.ReadFull(f.c, data); err != nil {
		return 0, nil, err
	}
	got := binary.LittleEndian.Uint64(head[32:])
	if got == afcStatus && len(data) >= 8 {
		switch code := binary.LittleEndian.Uint64(data); code {
		case 0:
		case 8:
			return got, nil, ErrNoFile
		default:
			return got, nil, fmt.Errorf("%w (%d)", errRefused, code)
		}
	}
	return got, data, nil
}

func (f *Files) words(op uint64, path string) ([]string, error) {
	_, data, err := f.ask(op, append([]byte(path), 0))
	if err != nil {
		return nil, err
	}
	return strings.Split(strings.TrimRight(string(data), "\x00"), "\x00"), nil
}

// List is the names in a folder.
func (f *Files) List(path string) ([]string, error) {
	all, err := f.words(afcReadDir, path)
	out := all[:0]
	for _, n := range all {
		if n != "" && n != "." && n != ".." {
			out = append(out, n)
		}
	}
	return out, err
}

// FileInfo is a file's size and when it was made. Size 0: it couldn't be read.
type FileInfo struct {
	Size int64
	Made time.Time
}

// Infos reads many at once: the requests go out in groups, because each answer is a trip over Wi-Fi.
func (f *Files) Infos(paths []string) ([]FileInfo, error) {
	out := make([]FileInfo, len(paths))
	const group = 64
	for from := 0; from < len(paths); from += group {
		to := min(from+group, len(paths))
		var b []byte
		for _, p := range paths[from:to] {
			b = append(b, f.packet(afcInfo, append([]byte(p), 0))...)
		}
		if _, err := f.c.Write(b); err != nil {
			return nil, err
		}
		for i := from; i < to; i++ {
			_, data, err := f.answer()
			if errors.Is(err, errRefused) || errors.Is(err, ErrNoFile) {
				continue
			}
			if err != nil {
				return nil, err
			}
			w := strings.Split(string(data), "\x00")
			for k := 0; k+1 < len(w); k += 2 {
				n, _ := strconv.ParseInt(w[k+1], 10, 64)
				switch w[k] {
				case "st_size":
					out[i].Size = n
				case "st_birthtime":
					out[i].Made = time.Unix(0, n)
				}
			}
		}
	}
	return out, nil
}

// Copy writes a file of at most max bytes to w.
func (f *Files) Copy(w io.Writer, path string, max int64) error {
	op, data, err := f.ask(afcOpen, append(binary.LittleEndian.AppendUint64(nil, 1), append([]byte(path), 0)...)) // 1 = read only
	if err != nil {
		return err
	}
	if op != afcOpened || len(data) < 8 {
		return errors.New("the phone's answer can't be read")
	}
	handle := bytes.Clone(data[:8])
	defer f.ask(afcClose, handle)
	for total := int64(0); ; {
		op, data, err := f.ask(afcRead, binary.LittleEndian.AppendUint64(bytes.Clone(handle), afcChunk))
		if err != nil {
			return err
		}
		if op != afcData || len(data) == 0 {
			return nil
		}
		if total += int64(len(data)); total > max {
			return errors.New("the file is too large")
		}
		if _, err := w.Write(data); err != nil {
			return err
		}
	}
}
