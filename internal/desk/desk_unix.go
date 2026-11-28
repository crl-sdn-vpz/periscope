//go:build !windows

package desk

import (
	"context"

	"github.com/crl-sdn-vpz/periscope/internal/x11"
)

// Available reports why window control can't work in this session, or nil if it can.
func Available() error { return x11.Available() }

// Monitors lists the active monitors.
func Monitors() ([]Monitor, error) { return x11.Monitors() }

// Windows lists the managed top-level windows with their geometry.
func Windows() ([]Window, error) { return x11.Windows() }

// WindowInfo reads what decides whether a window may be faded.
func WindowInfo(id uint32) Info { return x11.WindowInfo(id) }

// SetOpacity sets a window's opacity (1 makes it solid again).
func SetOpacity(id uint32, o float64) error { return x11.SetOpacity(id, o) }

// HasOpacity reports whether a window carries an opacity periscope may have set.
func HasOpacity(id uint32) bool { return x11.HasOpacity(id) }

// FrameExtents returns a window's decorations.
func FrameExtents(id uint32) Extents { return x11.FrameExtents(id) }

// SetState adds or removes window states: below, above, skip_taskbar, fullscreen, maximized_*.
func SetState(id uint32, action string, flags ...string) error {
	return x11.SetState(id, action, flags...)
}

// MoveResize places a window's frame at x, y and sizes the window itself to w x h.
func MoveResize(id uint32, x, y, w, h int) error { return x11.MoveResize(id, x, y, w, h) }

// FindByName returns the first window whose title matches the regex.
func FindByName(pattern string) (uint32, error) { return x11.FindByName(pattern) }

// WatchClientList calls fn whenever the window list changes, until ctx is done.
func WatchClientList(ctx context.Context, fn func()) error { return x11.WatchClientList(ctx, fn) }

// KeepBelow re-asserts the "below" state where the desktop doesn't keep it by itself (not on X11).
func KeepBelow(uint32) error { return nil }
