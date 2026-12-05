package desk

import (
	"context"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32                         = windows.NewLazySystemDLL("user32.dll")
	procEnumDisplayMonitors        = user32.NewProc("EnumDisplayMonitors")
	procGetMonitorInfoW            = user32.NewProc("GetMonitorInfoW")
	procGetWindowTextW             = user32.NewProc("GetWindowTextW")
	procGetWindowLongPtrW          = user32.NewProc("GetWindowLongPtrW")
	procSetWindowLongPtrW          = user32.NewProc("SetWindowLongPtrW")
	procGetLayeredWindowAttributes = user32.NewProc("GetLayeredWindowAttributes")
	procSetLayeredWindowAttributes = user32.NewProc("SetLayeredWindowAttributes")
	procGetPropW                   = user32.NewProc("GetPropW")
	procSetPropW                   = user32.NewProc("SetPropW")
	procRemovePropW                = user32.NewProc("RemovePropW")
	procSetWindowPos               = user32.NewProc("SetWindowPos")
	procGetWindow                  = user32.NewProc("GetWindow")
	procGetWindowRect              = user32.NewProc("GetWindowRect")
	procGetTopWindow               = user32.NewProc("GetTopWindow")
	procIsZoomed                   = user32.NewProc("IsZoomed")
	procShowWindow                 = user32.NewProc("ShowWindow")
	procRedrawWindow               = user32.NewProc("RedrawWindow")
	procSetDpiAwarenessContext     = user32.NewProc("SetProcessDpiAwarenessContext")
	procSetLastError               = windows.NewLazySystemDLL("kernel32.dll").NewProc("SetLastError")
)

const (
	gwlExStyle      = -20
	wsExTopmost     = 0x00000008
	wsExLayered     = 0x00080000
	wsExNoActivate  = 0x08000000
	lwaColorKey     = 0x1
	lwaAlpha        = 0x2
	swpNoSize       = 0x0001
	swpNoMove       = 0x0002
	swpNoZOrder     = 0x0004
	swpNoActivate   = 0x0010
	swpNoOwnerOrder = 0x0200
	gwHwndNext      = 2
	gwHwndPrev      = 3
	swRestore       = 9
	dwmwaFrame      = 9                                 // DWMWA_EXTENDED_FRAME_BOUNDS: the visible frame, without invisible resize borders
	dwmwaCloaked    = 14                                // hidden by the shell: another virtual desktop, a suspended Store app
	rdwRedraw       = 0x0001 | 0x0004 | 0x0080 | 0x0400 // INVALIDATE | ERASE | ALLCHILDREN | FRAME
	monitorPrimary  = 1
)

// hwndTop etc. are SetWindowPos's special insert-after values.
var (
	hwndTop       = uintptr(0)
	hwndBottom    = uintptr(1)
	hwndTopmost   = ^uintptr(0)     // -1
	hwndNoTopmost = ^uintptr(0) - 1 // -2
)

// prop is the window property that marks a window periscope faded and holds what to restore
// (see fadeMark). Properties live with the window, so `periscope stop` restores windows even after
// the viewer crashed.
var propName, _ = windows.UTF16PtrFromString("periscope.faded")

func init() {
	// Physical pixels everywhere, like mpv and the stream: on a scaled display a DPI-unaware process
	// would see (and place windows in) virtualized coordinates.
	if procSetDpiAwarenessContext.Find() == nil {
		const perMonitorAwareV2 = ^uintptr(3) // DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 = -4
		_, _, _ = procSetDpiAwarenessContext.Call(perMonitorAwareV2)
	}
}

// Available reports why window control can't work, or nil if it can (always, on a desktop session).
func Available() error { return nil }

// Backend names what controls windows: user32 here.
func Backend() string { return "windows" }

// ---- monitors ---------------------------------------------------------------------

type monitorInfoEx struct {
	size    uint32
	monitor windows.Rect
	work    windows.Rect
	flags   uint32
	device  [32]uint16
}

var (
	enumMu       sync.Mutex // the callbacks below fill these; one enumeration at a time
	enumMonitors []Monitor
	enumWindows  []windows.HWND
)

var monitorCallback = windows.NewCallback(func(h, _, _, _ uintptr) uintptr {
	mi := monitorInfoEx{size: uint32(unsafe.Sizeof(monitorInfoEx{}))}
	if r, _, _ := procGetMonitorInfoW.Call(h, uintptr(unsafe.Pointer(&mi))); r != 0 {
		m := mi.monitor
		enumMonitors = append(enumMonitors, Monitor{
			Name:    strings.TrimPrefix(windows.UTF16ToString(mi.device[:]), `\\.\`),
			Primary: mi.flags&monitorPrimary != 0,
			Rect:    Rect{X: int(m.Left), Y: int(m.Top), W: int(m.Right - m.Left), H: int(m.Bottom - m.Top)},
		})
	}
	return 1
})

// Monitors lists the active monitors, numbered in the order of their Windows names (DISPLAY1, ...).
func Monitors() ([]Monitor, error) {
	enumMu.Lock()
	defer enumMu.Unlock()
	enumMonitors = nil
	if r, _, err := procEnumDisplayMonitors.Call(0, 0, monitorCallback, 0); r == 0 {
		return nil, fmt.Errorf("list monitors: %w", err)
	}
	ms := enumMonitors
	sort.SliceStable(ms, func(i, j int) bool { return displayNumber(ms[i].Name) < displayNumber(ms[j].Name) })
	for i := range ms {
		ms[i].Index = i
	}
	if len(ms) == 0 {
		return nil, errors.New("no monitors found")
	}
	return ms, nil
}

// displayNumber is n in "DISPLAYn" (large for other names, which then keep their order).
func displayNumber(name string) int {
	n, err := strconv.Atoi(strings.TrimPrefix(name, "DISPLAY"))
	if err != nil {
		return math.MaxInt
	}
	return n
}

// ---- windows ----------------------------------------------------------------------

var windowCallback = windows.NewCallback(func(h, _ uintptr) uintptr {
	enumWindows = append(enumWindows, windows.HWND(h))
	return 1
})

func topLevel() ([]windows.HWND, error) {
	enumMu.Lock()
	defer enumMu.Unlock()
	enumWindows = nil
	if err := windows.EnumWindows(windowCallback, nil); err != nil {
		return nil, fmt.Errorf("list windows: %w", err)
	}
	return enumWindows, nil
}

func title(h windows.HWND) string {
	buf := make([]uint16, 256)
	n, _, _ := procGetWindowTextW.Call(uintptr(h), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return strings.Join(strings.Fields(windows.UTF16ToString(buf[:n])), " ")
}

func className(h windows.HWND) string {
	buf := make([]uint16, 256)
	n, err := windows.GetClassName(h, &buf[0], int32(len(buf)))
	if err != nil {
		return ""
	}
	return windows.UTF16ToString(buf[:n])
}

func cloaked(h windows.HWND) bool {
	var c uint32
	return windows.DwmGetWindowAttribute(h, dwmwaCloaked, unsafe.Pointer(&c), 4) == nil && c != 0
}

// frame is the window's visible rectangle (GetWindowRect would add invisible resize borders).
func frame(h windows.HWND) (Rect, bool) {
	var r windows.Rect
	if windows.DwmGetWindowAttribute(h, dwmwaFrame, unsafe.Pointer(&r), uint32(unsafe.Sizeof(r))) != nil {
		if ok, _, _ := procGetWindowRect.Call(uintptr(h), uintptr(unsafe.Pointer(&r))); ok == 0 {
			return Rect{}, false
		}
	}
	return Rect{X: int(r.Left), Y: int(r.Top), W: int(r.Right - r.Left), H: int(r.Bottom - r.Top)}, true
}

// background classes: the desktop (wallpaper and icons) and the taskbars.
var background = map[string]string{
	"Progman": "DESKTOP", "WorkerW": "DESKTOP", "Shell_TrayWnd": "DOCK", "Shell_SecondaryTrayWnd": "DOCK",
}

// Windows lists the visible top-level windows on the current virtual desktop: those with a title,
// plus the desktop and taskbars (which the viewer recognizes and never fades).
func Windows() ([]Window, error) {
	hs, err := topLevel()
	if err != nil {
		return nil, err
	}
	var ws []Window
	for _, h := range hs {
		if !windows.IsWindowVisible(h) || cloaked(h) {
			continue
		}
		t := title(h)
		if t == "" && background[className(h)] == "" {
			continue
		}
		r, ok := frame(h)
		if !ok || r.W <= 0 || r.H <= 0 {
			continue
		}
		ws = append(ws, Window{ID: uint32(h), Rect: r, Title: t})
	}
	return ws, nil
}

// FindByName returns the first visible window whose title matches the regex.
func FindByName(pattern string) (uint32, error) {
	re, err := regexp.Compile(pattern)
	if err != nil {
		return 0, err
	}
	ws, err := Windows()
	if err != nil {
		return 0, err
	}
	for _, w := range ws {
		if re.MatchString(w.Title) {
			return w.ID, nil
		}
	}
	return 0, fmt.Errorf("no window named %s", pattern)
}

// WindowInfo returns the window's class as `"program.exe", "WindowClass"` (so view.overlay_include
// and overlay_exclude can match either), its kind, and whether Windows lets periscope fade it.
func WindowInfo(id uint32) Info {
	h := windows.HWND(id)
	class := className(h)
	var pid uint32
	_, _ = windows.GetWindowThreadProcessId(h, &pid)
	exe, elevated := process(pid)
	info := Info{Class: fmt.Sprintf("%q, %q", exe, class)}
	if t := background[class]; t != "" {
		info.Types = []string{t}
	}
	switch {
	case class == "ApplicationFrameWindow" || class == "Windows.UI.Core.CoreWindow":
		info.Locked = "a Store app (Windows doesn't let other apps fade those)"
	case elevated && !windows.GetCurrentProcessToken().IsElevated():
		info.Locked = "runs as administrator (Windows doesn't let other apps change it)"
	}
	return info
}

// process returns a process's executable name and whether it runs elevated. A process whose token
// can't be read is treated as elevated: that is the usual reason (or it is a protected one).
func process(pid uint32) (exe string, elevated bool) {
	p, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return "", true
	}
	defer windows.CloseHandle(p)
	buf := make([]uint16, windows.MAX_PATH)
	n := uint32(len(buf))
	if windows.QueryFullProcessImageName(p, 0, &buf[0], &n) == nil {
		exe = strings.ToLower(filepath.Base(windows.UTF16ToString(buf[:n])))
	}
	var tok windows.Token
	if windows.OpenProcessToken(p, windows.TOKEN_QUERY, &tok) != nil {
		return exe, true
	}
	defer tok.Close()
	return exe, tok.IsElevated()
}

// ---- opacity ----------------------------------------------------------------------

// A fade mark records what to restore: whether the window was layered already (some apps make
// themselves translucent) and, if so, its own alpha and flags.
const (
	markFaded      = 1 << 24
	markWasLayered = 1 << 25
)

func call(p *windows.LazyProc, args ...uintptr) (uintptr, error) {
	r, _, err := p.Call(args...)
	if r == 0 && err != windows.ERROR_SUCCESS {
		return 0, fmt.Errorf("%s: %w", p.Name, err)
	}
	return r, nil
}

func exStyle(h windows.HWND) uintptr {
	r, _, _ := procGetWindowLongPtrW.Call(uintptr(h), gwlIndex())
	return r
}

func setExStyle(h windows.HWND, style uintptr) error {
	_, _, _ = procSetLastError.Call(0) // the previous style may be 0: only an error code tells failure
	_, err := call(procSetWindowLongPtrW, uintptr(h), gwlIndex(), style)
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return fmt.Errorf("Windows refused to change window 0x%x (runs as administrator?): %w", uint32(h), err)
	}
	return err
}

// gwlIndex is GWL_EXSTYLE as the call takes it: a negative index, sign-extended.
func gwlIndex() uintptr { i := int32(gwlExStyle); return uintptr(i) }

// layered reads a layered window's own color key, alpha and flags.
func layered(h windows.HWND) (key uint32, alpha byte, flags uint32, err error) {
	_, err = call(procGetLayeredWindowAttributes, uintptr(h),
		uintptr(unsafe.Pointer(&key)), uintptr(unsafe.Pointer(&alpha)), uintptr(unsafe.Pointer(&flags)))
	return key, alpha, flags, err
}

// SetOpacity fades a window to o, or restores it for o = 1 (only windows periscope faded).
func SetOpacity(id uint32, o float64) error {
	h := windows.HWND(id)
	mark, _, _ := procGetPropW.Call(uintptr(h), uintptr(unsafe.Pointer(propName)))
	if o >= 0.999 {
		return restore(h, mark)
	}
	style := exStyle(h)
	if mark == 0 {
		mark = markFaded
		if style&wsExLayered != 0 {
			_, alpha, flags, err := layered(h)
			if err != nil { // drawn with UpdateLayeredWindow: its transparency is its own
				return fmt.Errorf("window 0x%x draws its own transparency: %w", id, err)
			}
			if flags&lwaAlpha == 0 {
				alpha = 255
			}
			mark |= markWasLayered | uintptr(flags&0xff)<<8 | uintptr(alpha)
		}
		// Mark first: a viewer that dies right after still leaves a window `stop` can restore.
		if _, err := call(procSetPropW, uintptr(h), uintptr(unsafe.Pointer(propName)), mark); err != nil {
			return fmt.Errorf("mark window 0x%x: %w", id, err)
		}
		if style&wsExLayered == 0 {
			if err := setExStyle(h, style|wsExLayered); err != nil {
				_, _, _ = procRemovePropW.Call(uintptr(h), uintptr(unsafe.Pointer(propName)))
				return err
			}
		}
	}
	var key uint32
	flags := uint32(lwaAlpha)
	if mark&markWasLayered != 0 { // keep the app's own color key
		key, _, _, _ = layered(h)
		flags |= uint32(mark>>8) & lwaColorKey
	}
	_, err := call(procSetLayeredWindowAttributes, uintptr(h), uintptr(key), uintptr(byte(math.Round(o*255))), uintptr(flags))
	return err
}

func restore(h windows.HWND, mark uintptr) error {
	if mark == 0 {
		return nil
	}
	var err error
	if mark&markWasLayered != 0 {
		key, _, _, _ := layered(h)
		_, err = call(procSetLayeredWindowAttributes, uintptr(h), uintptr(key), mark&0xff, (mark>>8)&0xff)
	} else {
		_, _ = call(procSetLayeredWindowAttributes, uintptr(h), 0, 255, lwaAlpha)
		if err = setExStyle(h, exStyle(h)&^wsExLayered); err == nil {
			_, _, _ = procRedrawWindow.Call(uintptr(h), 0, 0, rdwRedraw)
		}
	}
	if err != nil {
		return err
	}
	_, _, _ = procRemovePropW.Call(uintptr(h), uintptr(unsafe.Pointer(propName)))
	return nil
}

// HasOpacity reports whether periscope faded the window (and hasn't restored it).
func HasOpacity(id uint32) bool {
	mark, _, _ := procGetPropW.Call(uintptr(id), uintptr(unsafe.Pointer(propName)))
	return mark != 0
}

// ---- placement --------------------------------------------------------------------

// FrameExtents is zero: the viewer only places mpv's window, which is borderless.
func FrameExtents(uint32) Extents { return Extents{} }

// MoveResize places and sizes a window.
func MoveResize(id uint32, x, y, w, h int) error {
	_, err := call(procSetWindowPos, uintptr(id), 0, uintptr(int32(x)), uintptr(int32(y)), uintptr(int32(w)), uintptr(int32(h)),
		swpNoZOrder|swpNoActivate|swpNoOwnerOrder)
	return err
}

func zorder(id uint32, after uintptr) error {
	_, err := call(procSetWindowPos, uintptr(id), after, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate|swpNoOwnerOrder)
	return err
}

// SetState maps the X11 window states the viewer uses: below (behind every app window, just above
// the desktop, and not raised by a click), above (always on top), and leaving fullscreen or
// maximized. skip_taskbar has no counterpart and is ignored.
func SetState(id uint32, action string, flags ...string) error {
	add := action == "add"
	var errs []error
	for _, f := range flags {
		switch f {
		case "below":
			style := exStyle(windows.HWND(id)) &^ wsExNoActivate
			if add {
				style |= wsExNoActivate
			}
			errs = append(errs, setExStyle(windows.HWND(id), style))
			if add {
				errs = append(errs, KeepBelow(id))
			}
		case "above":
			after := hwndNoTopmost
			if add {
				after = hwndTopmost
			}
			errs = append(errs, zorder(id, after))
		case "fullscreen", "maximized_vert", "maximized_horz":
			if r, _, _ := procIsZoomed.Call(uintptr(id)); !add && r != 0 {
				_, _, _ = procShowWindow.Call(uintptr(id), swRestore)
			}
		case "skip_taskbar":
		default:
			errs = append(errs, fmt.Errorf("unknown window state %q", f))
		}
	}
	return errors.Join(errs...)
}

// KeepBelow puts the window right above the desktop, behind every app window. Windows has no
// lasting "below" state, so the viewer calls it again every second; it does nothing when the
// window is already there.
func KeepBelow(id uint32) error {
	self := uintptr(id)
	after := hwndBottom
	var prev uintptr
	for h, _, _ := procGetTopWindow.Call(0); h != 0; h, _, _ = procGetWindow.Call(h, gwHwndNext) {
		if h == self {
			continue
		}
		if background[className(windows.HWND(h))] == "DESKTOP" && windows.IsWindowVisible(windows.HWND(h)) {
			after = prev
			if prev == 0 || exStyle(windows.HWND(prev))&wsExTopmost != 0 {
				after = hwndTop // nothing but always-on-top windows above the desktop
			}
			break
		}
		prev = h
	}
	switch p, _, _ := procGetWindow.Call(self, gwHwndPrev); {
	case after == hwndBottom:
		if next, _, _ := procGetWindow.Call(self, gwHwndNext); next == 0 {
			return nil
		}
	case after != hwndTop && p == after:
		return nil
	}
	return zorder(id, after)
}

// WatchClientList returns when ctx is done: on Windows the viewer's once-a-second pass alone
// catches new windows.
func WatchClientList(ctx context.Context, _ func()) error {
	<-ctx.Done()
	return nil
}
