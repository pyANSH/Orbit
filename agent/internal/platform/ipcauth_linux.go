// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package platform

// The control socket (show / quit / task / send / dial from a second launch and the CLI) and the dashboard's
// loopback peer check on Linux.
//
// The control socket is <DataDir>/orbit.sock in the 0700 data folder, and every connection's peer uid is checked
// (SO_PEERCRED). The loopback peer check reads /proc/net/tcp and tcp6, which list each socket's owner uid: the
// client end of the connection must belong to this user (another user's browser on the same machine is refused,
// like the owner-process check of the Windows build).

import (
	"bufio"
	"errors"
	"fmt"
	"log"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// ErrNotRunning: no running instance answered on the control socket.
var ErrNotRunning = errors.New("Orbithread is not running")

// ExclusiveListenControl: listeners are exclusive by default on Linux (no SO_REUSEPORT unless asked for).
func ExclusiveListenControl(network, address string, c syscall.RawConn) error { return nil }

// ---- the dashboard's loopback peer ----------------------------------------------------------------------------

var errPeerOtherUser = errors.New("the connection belongs to another user's process (or it closed)")

// LoopbackPeerIsCurrentUser reports whether the process owning the client end of a loopback TCP connection
// (client → server) runs as this user. ErrUnsupported (the launch token still guards the dashboard) when /proc
// can't be read or the server end of the same connection isn't listed (a layout problem).
func LoopbackPeerIsCurrentUser(client, server netip.AddrPort) (bool, error) {
	client = netip.AddrPortFrom(client.Addr().Unmap(), client.Port())
	server = netip.AddrPortFrom(server.Addr().Unmap(), server.Port())
	if !client.IsValid() || !client.Addr().IsLoopback() {
		return false, errors.New("not a loopback connection")
	}
	if !server.IsValid() {
		return false, ErrUnsupported
	}
	uid := uint32(os.Getuid())
	sawServer := false
	for _, f := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		data, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		if owner, found := procTCPOwner(string(data), server, client); found && owner == uid {
			sawServer = true // this process's own end of the connection: the table is read right
		}
		if owner, found := procTCPOwner(string(data), client, server); found {
			if owner == uid {
				return true, nil
			}
			return false, errPeerOtherUser
		}
	}
	if !sawServer {
		return false, ErrUnsupported
	}
	return false, errPeerOtherUser
}

// ---- control socket --------------------------------------------------------------------------------------------

// PipeName is the per-user control socket: inside the 0700 data folder.
func PipeName() (string, error) {
	p := filepath.Join(DataDir(), "orbit.sock")
	if len(p) >= 108 { // sun_path
		p = filepath.Join(os.Getenv("XDG_RUNTIME_DIR"), "orbit.sock")
		if os.Getenv("XDG_RUNTIME_DIR") == "" || len(p) >= 108 {
			return "", errors.New("control socket path too long")
		}
	}
	return p, nil
}

// PipeServe answers one-line commands on the control socket until stop is called. Only this user's processes
// get an answer (the folder is 0700 and the peer's uid is checked).
func PipeServe(handle func(cmd string) string) (stop func(), err error) {
	name, err := PipeName()
	if err != nil {
		return nil, err
	}
	if _, err := PipeCall("", 300*time.Millisecond); err == nil {
		return nil, errors.New("control socket: another Orbithread answers")
	}
	os.Remove(name) // stale, from a crash
	ln, err := net.Listen("unix", name)
	if err != nil {
		return nil, fmt.Errorf("control socket: %w", err)
	}
	os.Chmod(name, 0o600)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go serveControl(c, handle)
		}
	}()
	var once sync.Once
	return func() {
		once.Do(func() {
			ln.Close()
			os.Remove(name)
		})
	}, nil
}

func serveControl(c net.Conn, handle func(string) string) {
	defer c.Close()
	if !peerIsMe(c) {
		log.Printf("control socket: refused a connection from another user")
		return
	}
	c.SetDeadline(time.Now().Add(5 * time.Second))
	line, err := bufio.NewReader(&io128{c}).ReadString('\n')
	cmd := strings.TrimSpace(line)
	if cmd == "" || err != nil && line == "" {
		return
	}
	c.SetDeadline(time.Now().Add(30 * time.Second))
	c.Write([]byte(handle(cmd) + "\n"))
}

// io128 caps a command at 128 bytes.
type io128 struct{ c net.Conn }

func (r *io128) Read(p []byte) (int, error) { return r.c.Read(p[:min(len(p), 128)]) }

func peerIsMe(c net.Conn) bool {
	uc, ok := c.(*net.UnixConn)
	if !ok {
		return false
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return false
	}
	me := false
	raw.Control(func(fd uintptr) {
		cred, err := unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
		me = err == nil && int(cred.Uid) == os.Getuid()
	})
	return me
}

// PipeCall sends cmd to the running Orbit of this user and returns its answer (ErrNotRunning if none).
func PipeCall(cmd string, timeout time.Duration) (string, error) {
	name, err := PipeName()
	if err != nil {
		return "", err
	}
	c, err := net.DialTimeout("unix", name, timeout)
	if err != nil {
		if errors.Is(err, unix.ENOENT) || errors.Is(err, unix.ECONNREFUSED) {
			return "", ErrNotRunning
		}
		return "", err
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(timeout + time.Second))
	if _, err := c.Write([]byte(cmd + "\n")); err != nil {
		return "", err
	}
	line, err := bufio.NewReader(c).ReadString('\n')
	if err != nil && line == "" {
		return "", err
	}
	return strings.TrimSpace(line), nil
}
