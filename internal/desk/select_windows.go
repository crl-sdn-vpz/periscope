package desk

import (
	"errors"
	"fmt"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procRegisterClassExW = user32.NewProc("RegisterClassExW")
	procCreateWindowExW  = user32.NewProc("CreateWindowExW")
	procDestroyWindow    = user32.NewProc("DestroyWindow")
	procDefWindowProcW   = user32.NewProc("DefWindowProcW")
	procGetMessageW      = user32.NewProc("GetMessageW")
	procTranslateMessage = user32.NewProc("TranslateMessage")
	procDispatchMessageW = user32.NewProc("DispatchMessageW")
	procPostQuitMessage  = user32.NewProc("PostQuitMessage")
	procLoadCursorW      = user32.NewProc("LoadCursorW")
	procGetSystemMetrics = user32.NewProc("GetSystemMetrics")
	procSetCapture       = user32.NewProc("SetCapture")
	procReleaseCapture   = user32.NewProc("ReleaseCapture")
	procInvalidateRect   = user32.NewProc("InvalidateRect")
	procBeginPaint       = user32.NewProc("BeginPaint")
	procEndPaint         = user32.NewProc("EndPaint")
	procFillRect         = user32.NewProc("FillRect")
	procSetForeground    = user32.NewProc("SetForegroundWindow")
	gdi32                = windows.NewLazySystemDLL("gdi32.dll")
	procCreateSolidBrush = gdi32.NewProc("CreateSolidBrush")
	procDeleteObject     = gdi32.NewProc("DeleteObject")
)

const (
	wmDestroy     = 0x0002
	wmPaint       = 0x000F
	wmEraseBkgnd  = 0x0014
	wmKeyDown     = 0x0100
	wmMouseMove   = 0x0200
	wmLButtonDown = 0x0201
	wmLButtonUp   = 0x0202
	wmRButtonDown = 0x0204
	vkEscape      = 0x1B
	wsPopup       = 0x80000000
	wsVisible     = 0x10000000
	wsExTool      = 0x00000080
	idcCross      = 32515
	smXVirtual    = 76
	smYVirtual    = 77
	smCXVirtual   = 78
	smCYVirtual   = 79
)

type wndClassEx struct {
	size, style                   uint32
	wndProc                       uintptr
	clsExtra, wndExtra            int32
	instance, icon, cursor, brush uintptr
	menuName, className           *uint16
	iconSm                        uintptr
}

type msg struct {
	hwnd           uintptr
	message        uint32
	wParam, lParam uintptr
	time           uint32
	pt             struct{ x, y int32 }
	private        uint32
}

type paintStruct struct {
	hdc       uintptr
	erase     int32
	paint     windows.Rect
	restore   int32
	incUpdate int32
	reserved  [32]byte
}

// The selection in progress. One selector runs at a time (selectMu), on one locked thread.
var sel struct {
	origin         struct{ x, y int } // the virtual screen's top-left, in screen coordinates
	x0, y0, x1, y1 int                // drag start and current point, in window coordinates
	dragging, done bool
	dim, mark      uintptr // brushes
}

var selectMu = make(chan struct{}, 1)

var selectProc = windows.NewCallback(func(hwnd, m, wp, lp uintptr) uintptr {
	x, y := int(int16(lp&0xffff)), int(int16((lp>>16)&0xffff))
	switch m {
	case wmLButtonDown:
		sel.x0, sel.y0, sel.x1, sel.y1, sel.dragging = x, y, x, y, true
		_, _, _ = procSetCapture.Call(hwnd)
		return 0
	case wmMouseMove:
		if sel.dragging {
			sel.x1, sel.y1 = x, y
			_, _, _ = procInvalidateRect.Call(hwnd, 0, 0)
		}
		return 0
	case wmLButtonUp:
		if sel.dragging {
			sel.x1, sel.y1, sel.dragging, sel.done = x, y, false, true
			_, _, _ = procReleaseCapture.Call()
			_, _, _ = procDestroyWindow.Call(hwnd)
		}
		return 0
	case wmRButtonDown:
		_, _, _ = procDestroyWindow.Call(hwnd)
		return 0
	case wmKeyDown:
		if wp == vkEscape {
			_, _, _ = procDestroyWindow.Call(hwnd)
		}
		return 0
	case wmEraseBkgnd:
		return 1
	case wmPaint:
		var ps paintStruct
		hdc, _, _ := procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		_, _, _ = procFillRect.Call(hdc, uintptr(unsafe.Pointer(&ps.paint)), sel.dim)
		if sel.dragging {
			r := windows.Rect{Left: int32(min(sel.x0, sel.x1)), Top: int32(min(sel.y0, sel.y1)),
				Right: int32(max(sel.x0, sel.x1)), Bottom: int32(max(sel.y0, sel.y1))}
			_, _, _ = procFillRect.Call(hdc, uintptr(unsafe.Pointer(&r)), sel.mark)
		}
		_, _, _ = procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		return 0
	case wmDestroy:
		_, _, _ = procPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, m, wp, lp)
	return r
})

var classOnce struct {
	registered bool
	name       *uint16
}

// SelectRegion dims every monitor and lets the user drag a rectangle (Esc or a right click
// cancels). It returns the rectangle in screen coordinates as "x,y,w,h".
func SelectRegion() (string, error) {
	selectMu <- struct{}{}
	defer func() { <-selectMu }()
	runtime.LockOSThread() // the window and its messages belong to this thread
	defer runtime.UnlockOSThread()

	if !classOnce.registered {
		classOnce.name, _ = windows.UTF16PtrFromString("PeriscopeRegion")
		cursor, _, _ := procLoadCursorW.Call(0, idcCross)
		wc := wndClassEx{wndProc: selectProc, cursor: cursor, className: classOnce.name}
		wc.size = uint32(unsafe.Sizeof(wc))
		if _, err := call(procRegisterClassExW, uintptr(unsafe.Pointer(&wc))); err != nil {
			return "", err
		}
		classOnce.registered = true
	}
	metric := func(i uintptr) int { r, _, _ := procGetSystemMetrics.Call(i); return int(int32(r)) }
	sel.origin.x, sel.origin.y = metric(smXVirtual), metric(smYVirtual)
	sel.dragging, sel.done = false, false
	sel.dim, _, _ = procCreateSolidBrush.Call(0x000000)
	sel.mark, _, _ = procCreateSolidBrush.Call(0xD1E345) // COLORREF is 0x00BBGGRR: periscope teal
	defer procDeleteObject.Call(sel.dim)
	defer procDeleteObject.Call(sel.mark)

	hwnd, err := call(procCreateWindowExW, wsExTopmost|wsExTool|wsExLayered, uintptr(unsafe.Pointer(classOnce.name)), 0,
		wsPopup|wsVisible, uintptr(int32(sel.origin.x)), uintptr(int32(sel.origin.y)),
		uintptr(metric(smCXVirtual)), uintptr(metric(smCYVirtual)), 0, 0, 0, 0)
	if err != nil {
		return "", fmt.Errorf("open the selection overlay: %w", err)
	}
	_, _, _ = procSetLayeredWindowAttributes.Call(hwnd, 0, 110, lwaAlpha) // the screen stays visible
	_, _, _ = procSetForeground.Call(hwnd)
	var m msg
	for {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		_, _, _ = procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		_, _, _ = procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}
	w, h := abs(sel.x1-sel.x0), abs(sel.y1-sel.y0)
	if !sel.done || w < 2 || h < 2 {
		return "", errors.New("no region selected")
	}
	return fmt.Sprintf("%d,%d,%d,%d", sel.origin.x+min(sel.x0, sel.x1), sel.origin.y+min(sel.y0, sel.y1), w, h), nil
}

func abs(n int) int { return max(n, -n) }
