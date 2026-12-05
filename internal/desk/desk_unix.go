//go:build !windows

package desk

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"sync"

	"github.com/crl-sdn-vpz/periscope/internal/gnome"
	"github.com/crl-sdn-vpz/periscope/internal/x11"
)

// gnomeSession: GNOME on Wayland, where periscope's GNOME Shell extension does the window control
// (X11 tools only see XWayland windows there). Anywhere else, X11 tools.
var gnomeSession = sync.OnceValue(func() bool { return x11.Wayland() && gnome.Desktop() })

// Backend names what controls windows in this session: "x11" or "gnome".
func Backend() string {
	if gnomeSession() {
		return "gnome"
	}
	return "x11"
}

// Available reports why window control can't work in this session, or nil if it can.
func Available() error {
	if gnomeSession() {
		return gnome.Available()
	}
	if x11.Wayland() {
		d := os.Getenv("XDG_CURRENT_DESKTOP")
		if d == "" {
			d = "this desktop"
		}
		return fmt.Errorf("window opacity and placement on Wayland work on GNOME (with periscope's extension); %s is not supported yet (see README > Wayland)", d)
	}
	return x11.Available()
}

// Monitors lists the active monitors.
func Monitors() ([]Monitor, error) {
	if !gnomeSession() {
		return x11.Monitors()
	}
	gms, err := gnome.Monitors()
	if err != nil {
		return nil, err
	}
	ms := make([]Monitor, 0, len(gms))
	for _, m := range gms {
		ms = append(ms, Monitor{Index: m.Index, Name: m.Name, Primary: m.Primary, Rect: Rect{X: m.X, Y: m.Y, W: m.W, H: m.H}})
	}
	return ms, nil
}

// On GNOME the window list carries class, type and opacity; the latest one answers WindowInfo,
// HasOpacity and KeepBelow without another call (the viewer lists windows every second anyway).
var (
	listMu sync.Mutex
	listed map[uint32]gnome.Window
)

func gnomeList() (map[uint32]gnome.Window, []gnome.Window, error) {
	gws, err := gnome.Windows()
	if err != nil {
		return nil, nil, err
	}
	m := make(map[uint32]gnome.Window, len(gws))
	for _, w := range gws {
		m[w.ID] = w
	}
	listMu.Lock()
	listed = m
	listMu.Unlock()
	return m, gws, nil
}

// gnomeWindow returns window id from the latest list, listing again if it isn't there.
func gnomeWindow(id uint32) (gnome.Window, bool) {
	listMu.Lock()
	w, ok := listed[id]
	listMu.Unlock()
	if ok {
		return w, true
	}
	m, _, err := gnomeList()
	if err != nil {
		return gnome.Window{}, false
	}
	w, ok = m[id]
	return w, ok
}

// Windows lists the managed top-level windows with their geometry.
func Windows() ([]Window, error) {
	if !gnomeSession() {
		return x11.Windows()
	}
	_, gws, err := gnomeList()
	if err != nil {
		return nil, err
	}
	ws := make([]Window, 0, len(gws))
	for _, w := range gws {
		ws = append(ws, Window{ID: w.ID, Desktop: w.Workspace, Rect: Rect{X: w.X, Y: w.Y, W: w.W, H: w.H},
			Title: w.Title, Opacity: w.Opacity})
	}
	return ws, nil
}

// WindowInfo reads what decides whether a window may be faded.
func WindowInfo(id uint32) Info {
	if !gnomeSession() {
		return x11.WindowInfo(id)
	}
	w, _ := gnomeWindow(id)
	return Info{Class: w.Class, Types: w.Types}
}

// SetOpacity sets a window's opacity (1 makes it solid again).
func SetOpacity(id uint32, o float64) error {
	if gnomeSession() {
		return gnome.SetOpacity(id, o)
	}
	return x11.SetOpacity(id, o)
}

// HasOpacity reports whether a window carries an opacity periscope may have set.
func HasOpacity(id uint32) bool {
	if !gnomeSession() {
		return x11.HasOpacity(id)
	}
	w, ok := gnomeWindow(id)
	return ok && w.Opacity < 0.999
}

// FrameExtents returns a window's decorations (none on GNOME Wayland: mutter's frame rectangle,
// which the extension uses for placement, already excludes client-side shadows).
func FrameExtents(id uint32) Extents {
	if gnomeSession() {
		return Extents{}
	}
	return x11.FrameExtents(id)
}

// SetState adds or removes window states: below, above, skip_taskbar, fullscreen, maximized_*.
func SetState(id uint32, action string, flags ...string) error {
	if gnomeSession() {
		return gnome.SetState(id, action, flags...)
	}
	return x11.SetState(id, action, flags...)
}

// MoveResize places a window's frame at x, y and sizes the window itself to w x h.
func MoveResize(id uint32, x, y, w, h int) error {
	if gnomeSession() {
		return gnome.MoveResize(id, x, y, w, h)
	}
	return x11.MoveResize(id, x, y, w, h)
}

// FindByName returns the first window whose title matches the regex.
func FindByName(pattern string) (uint32, error) {
	if !gnomeSession() {
		return x11.FindByName(pattern)
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return 0, err
	}
	_, gws, err := gnomeList()
	if err != nil {
		return 0, err
	}
	for _, w := range gws {
		if re.MatchString(w.Title) {
			return w.ID, nil
		}
	}
	return 0, fmt.Errorf("no window named %s", pattern)
}

// WatchClientList calls fn whenever the window list changes, until ctx is done.
func WatchClientList(ctx context.Context, fn func()) error {
	if gnomeSession() {
		return gnome.Watch(ctx, fn)
	}
	return x11.WatchClientList(ctx, fn)
}

// KeepBelow re-asserts the "below" state where the desktop doesn't keep it by itself. X11 keeps it;
// on GNOME the extension keeps it too, but a restarted mpv is a new window: put that one below again.
func KeepBelow(id uint32) error {
	if !gnomeSession() {
		return nil
	}
	listMu.Lock()
	w, ok := listed[id]
	listMu.Unlock()
	if !ok || w.Below {
		return nil
	}
	return gnome.SetState(id, "add", "below")
}
