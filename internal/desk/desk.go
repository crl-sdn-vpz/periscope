// Package desk controls other windows on this computer's desktop: X11 through package x11 on Linux,
// user32 on Windows. The viewer's layouts and overlay opacity go through it.
package desk

import (
	"fmt"

	"github.com/crl-sdn-vpz/periscope/internal/x11"
)

// The geometry and window types are the X11 package's, shared by both implementations.
type (
	Rect    = x11.Rect
	Monitor = x11.Monitor
	Window  = x11.Window
	Info    = x11.Info
	Extents = x11.Extents
)

// MonitorAt returns monitor n.
func MonitorAt(n int) (Monitor, error) {
	ms, err := Monitors()
	if err != nil {
		return Monitor{}, err
	}
	for _, m := range ms {
		if m.Index == n {
			return m, nil
		}
	}
	return Monitor{}, errNoMonitor(n, len(ms))
}

func errNoMonitor(n, count int) error {
	return fmt.Errorf("no monitor %d (there are %d: periscope screens)", n, count)
}
