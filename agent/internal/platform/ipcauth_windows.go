// SPDX-License-Identifier: GPL-3.0-or-later

package platform

// Security v2 plumbing (PROTOCOL 19): exclusive listening sockets, the same-user check of a loopback peer,
// the per-user named pipe for "show"/"quit", and DPAPI for stored outgoing tokens.

import (
	"encoding/binary"
	"errors"
	"fmt"
	"log"
	"net/netip"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ErrNotRunning: no running instance answered on the named pipe.
var ErrNotRunning = errors.New("Orbithread is not running")

// soExclusiveAddrUse is SO_EXCLUSIVEADDRUSE (~SO_REUSEADDR): no other socket may bind the same address and port.
const soExclusiveAddrUse = ^4

// ExclusiveListenControl is a net.ListenConfig.Control that sets SO_EXCLUSIVEADDRUSE before bind.
func ExclusiveListenControl(network, address string, c syscall.RawConn) error {
	var serr error
	err := c.Control(func(fd uintptr) {
		serr = windows.SetsockoptInt(windows.Handle(fd), windows.SOL_SOCKET, soExclusiveAddrUse, 1)
	})
	if err != nil {
		return err
	}
	return serr
}

var (
	ipcIphlpapi            = windows.NewLazySystemDLL("iphlpapi.dll")
	ipcGetExtendedTcpTable = ipcIphlpapi.NewProc("GetExtendedTcpTable")
)

const tcpTableOwnerPIDAll = 5

// LoopbackPeerIsCurrentUser reports whether the process owning the client end of a loopback TCP connection
// (client → server, both IPv4 loopback) runs as the same Windows user as this process
// (GetExtendedTcpTable → PID → token SID).
func LoopbackPeerIsCurrentUser(client, server netip.AddrPort) (bool, error) {
	if !client.Addr().Unmap().Is4() || !server.Addr().Unmap().Is4() {
		return false, errors.New("only IPv4 loopback is supported")
	}
	pid, err := tcpOwnerPID(client, server)
	if err != nil {
		return false, err
	}
	return processIsCurrentUser(pid)
}

// processIsCurrentUser reports whether process pid runs as the same Windows user as this process (false with an
// error when its token can't be read, e.g. another user's process).
func processIsCurrentUser(pid uint32) (bool, error) {
	if pid == windows.GetCurrentProcessId() {
		return true, nil
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return false, fmt.Errorf("open process %d: %w", pid, err)
	}
	defer windows.CloseHandle(h)
	var tok windows.Token
	if err := windows.OpenProcessToken(h, windows.TOKEN_QUERY, &tok); err != nil {
		return false, fmt.Errorf("process token: %w", err)
	}
	defer tok.Close()
	theirs, err := tok.GetTokenUser()
	if err != nil {
		return false, err
	}
	mine, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return false, err
	}
	return theirs.User.Sid.Equals(mine.User.Sid), nil
}

// tcpOwnerPID finds the PID owning the TCP connection whose local end is client and remote end is server.
func tcpOwnerPID(client, server netip.AddrPort) (uint32, error) {
	var size uint32
	var buf []byte
	for range 5 {
		var p unsafe.Pointer
		if len(buf) > 0 {
			p = unsafe.Pointer(&buf[0])
		}
		r, _, _ := ipcGetExtendedTcpTable.Call(uintptr(p), uintptr(unsafe.Pointer(&size)), 0, windows.AF_INET,
			tcpTableOwnerPIDAll, 0)
		switch syscall.Errno(r) {
		case 0:
			return findOwner(buf, client, server)
		case windows.ERROR_INSUFFICIENT_BUFFER:
			buf = make([]byte, size+4096)
			size = uint32(len(buf))
			continue
		default:
			return 0, fmt.Errorf("GetExtendedTcpTable: %w", syscall.Errno(r))
		}
	}
	return 0, errors.New("GetExtendedTcpTable: table keeps growing")
}

// findOwner scans a MIB_TCPTABLE_OWNER_PID: dwNumEntries, then rows of
// {state, localAddr, localPort, remoteAddr, remotePort, pid} (addresses and ports in network byte order).
func findOwner(buf []byte, client, server netip.AddrPort) (uint32, error) {
	if len(buf) < 4 {
		return 0, errors.New("short TCP table")
	}
	n := int(binary.LittleEndian.Uint32(buf))
	const row = 24
	addr := func(b []byte) netip.Addr { return netip.AddrFrom4([4]byte(b[:4])) }
	port := func(b []byte) uint16 { return binary.BigEndian.Uint16(b[:2]) }
	ca, sa := client.Addr().Unmap(), server.Addr().Unmap()
	for i := 0; i < n && 4+(i+1)*row <= len(buf); i++ {
		r := buf[4+i*row:]
		if addr(r[4:]) == ca && port(r[8:]) == client.Port() && addr(r[12:]) == sa && port(r[16:]) == server.Port() {
			return binary.LittleEndian.Uint32(r[20:]), nil
		}
	}
	return 0, errors.New("connection not found in the TCP table")
}

// currentUserSID is this process's user SID as a string ("S-1-5-21-…").
func currentUserSID() (string, error) {
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return "", err
	}
	return u.User.Sid.String(), nil
}

// PipeName is \\.\pipe\orbit-<user SID>.
func PipeName() (string, error) {
	sid, err := currentUserSID()
	if err != nil {
		return "", err
	}
	return `\\.\pipe\orbit-` + sid, nil
}

// PipeServe answers one-line commands ("show", "quit") on the per-user pipe until stop is called. The pipe's
// DACL grants only the current user; remote clients are rejected. handle's answer is written back.
func PipeServe(handle func(cmd string) string) (stop func(), err error) {
	name, err := PipeName()
	if err != nil {
		return nil, err
	}
	return pipeServe(name, handle)
}

func pipeServe(name string, handle func(cmd string) string) (stop func(), err error) {
	sid, _ := currentUserSID()
	sd, err := windows.SecurityDescriptorFromString("D:P(A;;GA;;;" + sid + ")")
	if err != nil {
		return nil, err
	}
	sa := &windows.SecurityAttributes{Length: uint32(unsafe.Sizeof(windows.SecurityAttributes{})), SecurityDescriptor: sd}
	name16, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, err
	}
	create := func(first bool) (windows.Handle, error) {
		flags := uint32(windows.PIPE_ACCESS_DUPLEX)
		if first {
			flags |= windows.FILE_FLAG_FIRST_PIPE_INSTANCE
		}
		return windows.CreateNamedPipe(name16, flags,
			windows.PIPE_TYPE_BYTE|windows.PIPE_READMODE_BYTE|windows.PIPE_WAIT|windows.PIPE_REJECT_REMOTE_CLIENTS,
			windows.PIPE_UNLIMITED_INSTANCES, 512, 512, 0, sa)
	}
	h, err := create(true) // fails if anyone (a squatter) already owns the name
	if err != nil {
		err = fmt.Errorf("named pipe %s is already taken%s: %w", name, pipeServerDesc(name16), err)
		log.Printf("%v (tel: links, Send to and Jump List tasks won't reach this Orbithread)", err)
		return nil, err
	}
	var mu sync.Mutex
	stopped := false
	go func() {
		for {
			err := windows.ConnectNamedPipe(h, nil)
			mu.Lock()
			done := stopped
			mu.Unlock()
			if done {
				windows.CloseHandle(h)
				return
			}
			if err == nil || errors.Is(err, windows.ERROR_PIPE_CONNECTED) {
				go servePipeConn(h, handle)
			} else {
				windows.CloseHandle(h)
			}
			for {
				if h, err = create(false); err == nil {
					break
				}
				time.Sleep(time.Second)
			}
		}
	}()
	return func() {
		mu.Lock()
		if stopped {
			mu.Unlock()
			return
		}
		stopped = true
		mu.Unlock()
		pipeCall(name, "", 500*time.Millisecond) // unblocks ConnectNamedPipe
	}, nil
}

func servePipeConn(h windows.Handle, handle func(string) string) {
	defer windows.CloseHandle(h)
	defer windows.DisconnectNamedPipe(h)
	buf := make([]byte, 128)
	var n uint32
	if err := windows.ReadFile(h, buf, &n, nil); err != nil && n == 0 {
		return
	}
	cmd := strings.TrimSpace(string(buf[:n]))
	if cmd == "" {
		return
	}
	resp := []byte(handle(cmd) + "\n")
	var w uint32
	windows.WriteFile(h, resp, &w, nil)
	windows.FlushFileBuffers(h)
}

// ErrPipeImpostor: the pipe's server isn't a process of this user (someone else took the name first).
var ErrPipeImpostor = errors.New("named pipe: answered by a process of another user")

// pipeServerCheck confirms the process at the server end of pipe h runs as this user, before anything is sent.
func pipeServerCheck(h windows.Handle) error {
	var pid uint32
	if err := windows.GetNamedPipeServerProcessId(h, &pid); err != nil {
		return fmt.Errorf("named pipe server: %w", err)
	}
	if ok, err := processIsCurrentUser(pid); !ok {
		if err != nil {
			return fmt.Errorf("%w (process %d: %v)", ErrPipeImpostor, pid, err)
		}
		return fmt.Errorf("%w (process %d)", ErrPipeImpostor, pid)
	}
	return nil
}

// pipeServerDesc names the process holding pipe name ("" when it can't be reached), for the log.
func pipeServerDesc(name16 *uint16) string {
	h, err := windows.CreateFile(name16, windows.GENERIC_READ, 0, nil, windows.OPEN_EXISTING,
		windows.SECURITY_SQOS_PRESENT|windows.SECURITY_IDENTIFICATION, 0)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(h)
	var pid uint32
	if windows.GetNamedPipeServerProcessId(h, &pid) != nil {
		return ""
	}
	if ok, _ := processIsCurrentUser(pid); ok {
		return fmt.Sprintf(" by process %d of this user", pid)
	}
	return fmt.Sprintf(" by process %d of another user", pid)
}

// PipeCall sends cmd to the running instance of this user and returns its answer (ErrNotRunning if none).
func PipeCall(cmd string, timeout time.Duration) (string, error) {
	name, err := PipeName()
	if err != nil {
		return "", err
	}
	return pipeCall(name, cmd, timeout)
}

func pipeCall(name, cmd string, timeout time.Duration) (string, error) {
	name16, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return "", err
	}
	var h windows.Handle
	deadline := time.Now().Add(timeout)
	for {
		h, err = windows.CreateFile(name16, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING,
			windows.SECURITY_SQOS_PRESENT|windows.SECURITY_IDENTIFICATION, 0)
		if err == nil {
			if err = pipeServerCheck(h); err != nil {
				windows.CloseHandle(h)
				return "", err
			}
			break
		}
		if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) {
			return "", ErrNotRunning
		}
		if !errors.Is(err, windows.ERROR_PIPE_BUSY) || time.Now().After(deadline) {
			return "", err
		}
		time.Sleep(50 * time.Millisecond)
	}
	type result struct {
		s   string
		err error
	}
	ch := make(chan result, 1)
	go func() {
		var n uint32
		if err := windows.WriteFile(h, []byte(cmd+"\n"), &n, nil); err != nil {
			ch <- result{err: err}
			return
		}
		buf := make([]byte, 256)
		err := windows.ReadFile(h, buf, &n, nil)
		if err != nil && n == 0 {
			ch <- result{err: err}
			return
		}
		ch <- result{s: strings.TrimSpace(string(buf[:n]))}
	}()
	select {
	case r := <-ch:
		windows.CloseHandle(h)
		return r.s, r.err
	case <-time.After(time.Until(deadline) + time.Second):
		windows.CancelIoEx(h, nil)
		windows.CloseHandle(h)
		return "", errors.New("named pipe: no answer")
	}
}

// ProtectSecret encrypts data for the current Windows user (DPAPI, user scope).
func ProtectSecret(data []byte) ([]byte, error) {
	if len(data) == 0 {
		return nil, errors.New("nothing to protect")
	}
	in := windows.DataBlob{Size: uint32(len(data)), Data: &data[0]}
	var out windows.DataBlob
	if err := windows.CryptProtectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	return append([]byte(nil), unsafe.Slice(out.Data, out.Size)...), nil
}

// UnprotectSecret decrypts what ProtectSecret returned (same user only).
func UnprotectSecret(data []byte) ([]byte, error) {
	if len(data) == 0 {
		return nil, errors.New("nothing to unprotect")
	}
	in := windows.DataBlob{Size: uint32(len(data)), Data: &data[0]}
	var out windows.DataBlob
	if err := windows.CryptUnprotectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	return append([]byte(nil), unsafe.Slice(out.Data, out.Size)...), nil
}
