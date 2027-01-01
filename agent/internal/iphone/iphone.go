// SPDX-License-Identifier: GPL-3.0-or-later

// Package iphone reads the Home Screen's picture of an iPhone or iPad that already trusts this computer. An app on the
// phone can't read its wallpaper (iOS has no call for it). The computer can: Apple's own usbmuxd (part of macOS; on
// Windows the Apple Devices app) reaches a trusted phone by cable, or by Wi-Fi with "Show this iPhone when on Wi-Fi" on
// in Finder, and the phone's springboardservices gives the picture. Read only: nothing is changed or installed on the
// phone, nothing is paired, and no "Trust this computer?" question is ever caused.
package iphone

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"encoding/pem"
	"errors"
	"math"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode/utf16"
)

const (
	lockdownPort = 62078
	frameMax     = 1 << 20  // an answer about the phone
	imageMax     = 48 << 20 // a Home Screen as PNG is some 6 MB, an iPad's more
	callLimit    = 40 * time.Second
	label        = "Orbithread"
)

// Phone is one the computer can reach now and that trusts it.
type Phone struct {
	Tablet bool
	id     int
	serial string
	pair   map[string]any
}

func utf16BE(b []byte) string {
	u := make([]uint16, len(b)/2)
	for i := range u {
		u[i] = binary.BigEndian.Uint16(b[2*i:])
	}
	return string(utf16.Decode(u))
}

func dialMux(ctx context.Context) (net.Conn, error) {
	network, addr := "unix", "/var/run/usbmuxd"
	if runtime.GOOS == "windows" {
		network, addr = "tcp", "127.0.0.1:27015"
	}
	var d net.Dialer
	c, err := d.DialContext(ctx, network, addr)
	if err == nil {
		t, _ := ctx.Deadline()
		c.SetDeadline(t)
	}
	return c, err
}

// mux asks usbmuxd one thing: a 16-byte little-endian head (length, version 1, 8 = property list, tag), then the list.
func mux(c net.Conn, ask map[string]any) (map[string]any, error) {
	ask["ClientVersionString"], ask["ProgName"], ask["kLibUSBMuxVersion"] = label, label, 3
	body := writePlist(ask)
	head := make([]byte, 16, 16+len(body))
	for i, v := range []uint32{uint32(16 + len(body)), 1, 8, 1} {
		binary.LittleEndian.PutUint32(head[4*i:], v)
	}
	if _, err := c.Write(append(head, body...)); err != nil {
		return nil, err
	}
	var in [4]uint32
	if err := binary.Read(c, binary.LittleEndian, &in); err != nil {
		return nil, err
	}
	if in[0] < 16 {
		return nil, errPlist
	}
	return readFrame(c, in[0]-16, frameMax)
}

func muxOnce(ctx context.Context, ask map[string]any) (map[string]any, error) {
	c, err := dialMux(ctx)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	return mux(c, ask)
}

// connect is a connection to a port of the phone, through usbmuxd.
func (p Phone) connect(ctx context.Context, port int) (net.Conn, error) {
	c, err := dialMux(ctx)
	if err != nil {
		return nil, err
	}
	swapped := port>>8 | port&0xff<<8 // the port goes in network byte order
	r, err := mux(c, map[string]any{"MessageType": "Connect", "DeviceID": p.id, "PortNumber": swapped})
	if n, _ := r["Number"].(uint64); err != nil || n != 0 {
		c.Close()
		return nil, errors.New("the phone can't be reached")
	}
	return c, nil
}

// call sends one request to a service of the phone and reads the answer: a 4-byte big-endian length, then the list.
func call(c net.Conn, ask map[string]any, max uint32) (map[string]any, error) {
	body := writePlist(ask)
	if _, err := c.Write(append(binary.BigEndian.AppendUint32(nil, uint32(len(body))), body...)); err != nil {
		return nil, err
	}
	var n uint32
	if err := binary.Read(c, binary.BigEndian, &n); err != nil {
		return nil, err
	}
	r, err := readFrame(c, n, max)
	if err != nil {
		return nil, err
	}
	if e, ok := r["Error"].(string); ok {
		return nil, errors.New("the phone said " + e)
	}
	return r, nil
}

// secure turns c into TLS with the keys of the pairing, and only with the very phone that was paired.
func (p Phone) secure(ctx context.Context, c net.Conn) (net.Conn, error) {
	field := func(k string) []byte { b, _ := p.pair[k].([]byte); return b }
	cert, err := tls.X509KeyPair(field("HostCertificate"), field("HostPrivateKey"))
	if err != nil {
		return nil, errors.New("the pairing's keys can't be read")
	}
	phone, _ := pem.Decode(field("DeviceCertificate"))
	if phone == nil {
		return nil, errors.New("the pairing's keys can't be read")
	}
	t := tls.Client(c, &tls.Config{
		Certificates:       []tls.Certificate{cert},
		InsecureSkipVerify: true, // self-signed by the pairing; the check below is stricter than a chain
		VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
			if len(raw) == 0 || !bytes.Equal(raw[0], phone.Bytes) {
				return errors.New("not the phone that was paired")
			}
			return nil
		},
	})
	return t, t.HandshakeContext(ctx)
}

// session opens the phone's lockdown service as the paired computer.
func (p Phone) session(ctx context.Context) (net.Conn, error) {
	c, err := p.connect(ctx, lockdownPort)
	if err != nil {
		return nil, err
	}
	host, _ := p.pair["HostID"].(string)
	bus, _ := p.pair["SystemBUID"].(string)
	r, err := call(c, map[string]any{"Label": label, "Request": "StartSession", "HostID": host, "SystemBUID": bus}, frameMax)
	if err != nil {
		c.Close()
		return nil, err
	}
	if on, _ := r["EnableSessionSSL"].(bool); !on {
		return c, nil
	}
	t, err := p.secure(ctx, c)
	if err != nil {
		c.Close()
		return nil, err
	}
	return t, nil
}

// pairRecord is the pairing the computer keeps for the phone; nil = the phone doesn't trust it.
func pairRecord(ctx context.Context, serial string) []byte {
	r, err := muxOnce(ctx, map[string]any{"MessageType": "ReadPairRecord", "PairRecordID": serial})
	if data, _ := r["PairRecordData"].([]byte); err == nil && data != nil {
		return data
	}
	// Apple's service on Windows may not hand it out. It keeps it in a file every user of the PC can read.
	if runtime.GOOS != "windows" || strings.ContainsAny(serial, `/\:.`) {
		return nil
	}
	data, _ := os.ReadFile(filepath.Join(os.Getenv("ProgramData"), "Apple", "Lockdown", serial+".plist"))
	return data
}

// Phones lists the iPhones and iPads that trust this computer and can be reached now. None is not an error.
func Phones(ctx context.Context) []Phone {
	ctx, cancel := context.WithTimeout(ctx, callLimit)
	defer cancel()
	r, err := muxOnce(ctx, map[string]any{"MessageType": "ListDevices"})
	if err != nil {
		return nil
	}
	list, _ := r["DeviceList"].([]any)
	var out []Phone
	seen := map[string]bool{}
	for _, v := range list {
		d, _ := v.(map[string]any)
		props, _ := d["Properties"].(map[string]any)
		id, _ := d["DeviceID"].(uint64)
		serial, _ := props["SerialNumber"].(string)
		if serial == "" || seen[serial] || id > math.MaxInt32 { // by cable and by Wi-Fi at once
			continue
		}
		data := pairRecord(ctx, serial)
		if data == nil {
			continue
		}
		p := Phone{id: int(id), serial: serial}
		if p.pair, err = readPlist(data); err != nil {
			continue
		}
		c, err := p.session(ctx)
		if err != nil {
			continue
		}
		r, err = call(c, map[string]any{"Label": label, "Request": "GetValue", "Key": "DeviceClass"}, frameMax)
		c.Close()
		class, _ := r["Value"].(string)
		if err != nil || class != "iPhone" && class != "iPad" {
			continue
		}
		p.Tablet = class == "iPad"
		seen[serial] = true
		out = append(out, p)
	}
	return out
}

// HomeScreen is the phone's Home Screen as it is now, a PNG. A wallpaper of the old kind comes without the icons; for
// those iOS makes now (posters) the phone has no picture of its own and draws the Home Screen, icons included.
func (p Phone) HomeScreen(ctx context.Context) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, callLimit)
	defer cancel()
	png, err := p.springboard(ctx, map[string]any{"command": "getHomeScreenWallpaperPNGData"})
	if err != nil { // it just hangs up for a poster
		png, err = p.springboard(ctx, map[string]any{"command": "getWallpaperPreviewImage", "wallpaperName": "homescreen"})
	}
	return png, err
}

// service opens one of the phone's services. close ends it.
func (p Phone) service(ctx context.Context, name string) (net.Conn, func(), error) {
	l, err := p.session(ctx)
	if err != nil {
		return nil, nil, err
	}
	r, err := call(l, map[string]any{"Label": label, "Request": "StartService", "Service": name}, frameMax)
	if err != nil {
		l.Close()
		return nil, nil, err
	}
	port, _ := r["Port"].(uint64)
	if port == 0 || port > 65535 {
		l.Close()
		return nil, nil, errPlist
	}
	raw, err := p.connect(ctx, int(port))
	if err != nil {
		l.Close()
		return nil, nil, err
	}
	c := raw
	if on, _ := r["EnableServiceSSL"].(bool); on {
		if c, err = p.secure(ctx, raw); err != nil {
			raw.Close()
			l.Close()
			return nil, nil, err
		}
	}
	return c, func() { c.Close(); l.Close() }, nil
}

func (p Phone) springboard(ctx context.Context, ask map[string]any) ([]byte, error) {
	c, end, err := p.service(ctx, "com.apple.springboardservices")
	if err != nil {
		return nil, err
	}
	defer end()
	r, err := call(c, ask, imageMax)
	if err != nil {
		return nil, err
	}
	png, _ := r["pngData"].([]byte)
	if len(png) == 0 {
		return nil, errors.New("the phone sent no picture")
	}
	return png, nil
}
