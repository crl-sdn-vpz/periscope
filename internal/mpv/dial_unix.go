//go:build !windows

package mpv

import (
	"net"
	"path/filepath"
	"time"
)

// IPCPath returns where mpv's IPC server listens: a socket in the (private) state dir.
func IPCPath(stateDir string) (string, error) { return filepath.Join(stateDir, "mpv.sock"), nil }

// Dial connects to mpv's IPC server.
func Dial(path string, timeout time.Duration) (net.Conn, error) {
	return net.DialTimeout("unix", path, timeout)
}
