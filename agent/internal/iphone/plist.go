// SPDX-License-Identifier: GPL-3.0-or-later

package iphone

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
)

// The little of Apple's property lists these services speak: requests go out as XML, answers come as XML or binary.
// Values are map[string]any, []any, string, []byte, uint64 and bool; dates and real numbers are left out (nil).

var errPlist = errors.New("a property list that can't be read")

func writePlist(v map[string]any) []byte {
	var b bytes.Buffer
	b.WriteString(xml.Header + `<plist version="1.0"><dict>`)
	keys := make([]string, 0, len(v))
	for k := range v {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		b.WriteString("<key>" + k + "</key>")
		switch x := v[k].(type) {
		case string:
			b.WriteString("<string>")
			xml.EscapeText(&b, []byte(x))
			b.WriteString("</string>")
		case int:
			fmt.Fprintf(&b, "<integer>%d</integer>", x)
		}
	}
	b.WriteString("</dict></plist>")
	return b.Bytes()
}

func readPlist(data []byte) (map[string]any, error) {
	var v any
	var err error
	if bytes.HasPrefix(data, []byte("bplist00")) {
		v, err = readBinary(data)
	} else {
		v, err = readXML(xml.NewDecoder(bytes.NewReader(data)))
	}
	m, ok := v.(map[string]any)
	if err != nil || !ok {
		return nil, errPlist
	}
	return m, nil
}

const plistDepth = 32

func readXML(d *xml.Decoder) (any, error) {
	for {
		t, err := d.Token()
		if err != nil {
			return nil, err
		}
		if e, ok := t.(xml.StartElement); ok && e.Name.Local != "plist" {
			return xmlValue(d, e, 0)
		}
	}
}

func xmlValue(d *xml.Decoder, e xml.StartElement, depth int) (any, error) {
	if depth > plistDepth {
		return nil, errPlist
	}
	switch e.Name.Local {
	case "dict", "array":
		m, list, key := map[string]any{}, []any{}, ""
		for {
			t, err := d.Token()
			if err != nil {
				return nil, err
			}
			switch t := t.(type) {
			case xml.EndElement:
				if e.Name.Local == "dict" {
					return m, nil
				}
				return list, nil
			case xml.StartElement:
				if t.Name.Local == "key" {
					if err := d.DecodeElement(&key, &t); err != nil {
						return nil, err
					}
					continue
				}
				v, err := xmlValue(d, t, depth+1)
				if err != nil {
					return nil, err
				}
				m[key], list = v, append(list, v)
			}
		}
	}
	var s string
	if err := d.DecodeElement(&s, &e); err != nil {
		return nil, err
	}
	switch e.Name.Local {
	case "string":
		return s, nil
	case "true", "false":
		return e.Name.Local == "true", nil
	case "integer":
		n, _ := strconv.ParseUint(strings.TrimSpace(s), 10, 64)
		return n, nil
	case "data":
		return base64.StdEncoding.DecodeString(strings.Join(strings.Fields(s), ""))
	}
	return nil, nil
}

type binaryPlist struct {
	data    []byte
	offsets []uint64
	ref     int
	left    int // objects still to be read: one may be named more than once
}

func readBinary(data []byte) (any, error) {
	if len(data) < 40 {
		return nil, errPlist
	}
	t := data[len(data)-32:]
	size, ref := int(t[6]), int(t[7])
	count, top, table := binary.BigEndian.Uint64(t[8:]), binary.BigEndian.Uint64(t[16:]), binary.BigEndian.Uint64(t[24:])
	end := uint64(len(data) - 32)
	if size < 1 || size > 8 || ref < 1 || ref > 8 || count > end || table > end || count*uint64(size) > end-table {
		return nil, errPlist
	}
	p := binaryPlist{data: data[:end], ref: ref, left: 1 << 16}
	for i := range count {
		p.offsets = append(p.offsets, bigEndian(data[table+i*uint64(size):][:size]))
	}
	return p.value(top, 0)
}

func bigEndian(b []byte) (n uint64) {
	for _, c := range b {
		n = n<<8 | uint64(c)
	}
	return n
}

func (p *binaryPlist) take(at *uint64, n uint64) ([]byte, error) {
	if *at > uint64(len(p.data)) || n > uint64(len(p.data))-*at {
		return nil, errPlist
	}
	b := p.data[*at:][:n]
	*at += n
	return b, nil
}

func (p *binaryPlist) value(i uint64, depth int) (any, error) {
	if p.left--; i >= uint64(len(p.offsets)) || depth > plistDepth || p.left < 0 {
		return nil, errPlist
	}
	at := p.offsets[i]
	b, err := p.take(&at, 1)
	if err != nil {
		return nil, err
	}
	kind, n := b[0]>>4, uint64(b[0]&15)
	if n == 15 && kind >= 4 { // the length follows, as a number of its own
		b, err := p.take(&at, 1)
		if err != nil || b[0]>>4 != 1 || b[0]&15 > 3 {
			return nil, errPlist
		}
		if b, err = p.take(&at, 1<<(b[0]&15)); err != nil {
			return nil, err
		}
		n = bigEndian(b)
	}
	switch kind {
	case 0:
		if n == 8 || n == 9 {
			return n == 9, nil
		}
	case 1:
		if n > 4 {
			return nil, errPlist
		}
		b, err := p.take(&at, 1<<n)
		return bigEndian(b), err
	case 4:
		return p.take(&at, n)
	case 5:
		b, err := p.take(&at, n)
		return string(b), err
	case 6:
		if n > uint64(len(p.data)) {
			return nil, errPlist
		}
		b, err := p.take(&at, 2*n)
		if err != nil {
			return nil, err
		}
		return utf16BE(b), nil
	case 10, 13:
		all := n
		if kind == 13 {
			all *= 2
		}
		if n > uint64(len(p.data)) {
			return nil, errPlist
		}
		refs, err := p.take(&at, all*uint64(p.ref))
		if err != nil {
			return nil, err
		}
		list := make([]any, 0, min(all, 64))
		for j := range all {
			v, err := p.value(bigEndian(refs[j*uint64(p.ref):][:p.ref]), depth+1)
			if err != nil {
				return nil, err
			}
			list = append(list, v)
		}
		if kind == 10 {
			return list, nil
		}
		m := map[string]any{}
		for j := range n {
			if k, ok := list[j].(string); ok {
				m[k] = list[n+j]
			}
		}
		return m, nil
	}
	return nil, nil
}

// readFrame reads one answer: its length in the byte order of the protocol, then the property list.
func readFrame(r io.Reader, n uint32, max uint32) (map[string]any, error) {
	if n > max {
		return nil, errPlist
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(r, b); err != nil {
		return nil, err
	}
	return readPlist(b)
}
