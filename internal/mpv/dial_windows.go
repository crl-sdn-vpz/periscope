package mpv

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

// IPCPath returns a named pipe for mpv's IPC server (mpv on Windows has no Unix sockets). Pipe
// names are global to the machine, so the name is random: another user can't create it first and
// receive periscope's commands.
func IPCPath(string) (string, error) {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return `\\.\pipe\periscope-mpv-` + hex.EncodeToString(b), nil
}

// Dial connects to mpv's pipe (a Unix socket path also works: the tests' fake mpv uses one). The handle is opened for overlapped I/O, so the connection's
// deadlines work (os.NewFile supports that since Go 1.25).
func Dial(path string, timeout time.Duration) (net.Conn, error) {
	if !strings.HasPrefix(path, `\\.\pipe\`) {
		return net.DialTimeout("unix", path, timeout)
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(timeout)
	for {
		h, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil,
			windows.OPEN_EXISTING, windows.FILE_FLAG_OVERLAPPED|windows.SECURITY_SQOS_PRESENT|windows.SECURITY_IDENTIFICATION, 0)
		if err == nil {
			return &pipeConn{File: os.NewFile(uintptr(h), path)}, nil
		}
		// Busy: mpv is between accepting one client and offering the next pipe instance.
		if !errors.Is(err, windows.ERROR_PIPE_BUSY) || time.Now().After(deadline) {
			return nil, fmt.Errorf("open %s: %w", path, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// pipeConn is an *os.File with the net.Conn methods the client uses.
type pipeConn struct{ *os.File }

func (pipeConn) LocalAddr() net.Addr  { return pipeAddr{} }
func (pipeConn) RemoteAddr() net.Addr { return pipeAddr{} }

type pipeAddr struct{}

func (pipeAddr) Network() string { return "pipe" }
func (pipeAddr) String() string  { return "mpv" }
