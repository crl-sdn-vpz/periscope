package clipboard

import (
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32               = windows.NewLazySystemDLL("user32.dll")
	kernel32             = windows.NewLazySystemDLL("kernel32.dll")
	procOpenClipboard    = user32.NewProc("OpenClipboard")
	procCloseClipboard   = user32.NewProc("CloseClipboard")
	procEmptyClipboard   = user32.NewProc("EmptyClipboard")
	procSetClipboardData = user32.NewProc("SetClipboardData")
	procRegisterFormat   = user32.NewProc("RegisterClipboardFormatW")
	procGlobalAlloc      = kernel32.NewProc("GlobalAlloc")
	procGlobalFree       = kernel32.NewProc("GlobalFree")
	procGlobalLock       = kernel32.NewProc("GlobalLock")
	procGlobalUnlock     = kernel32.NewProc("GlobalUnlock")
	procMoveMemory       = kernel32.NewProc("RtlMoveMemory")
)

const (
	cfDIB         = 8
	cfUnicodeText = 13
	gmemMoveable  = 0x0002
)

// item is one representation of the clipboard's content.
type item struct {
	format uintptr
	data   []byte
}

// set replaces the clipboard's content with items (every format at once, so apps pick theirs).
func set(items ...item) error {
	var opened bool
	for i := 0; i < 20 && !opened; i++ { // another app may hold the clipboard for a moment
		r, _, _ := procOpenClipboard.Call(0)
		if opened = r != 0; !opened {
			time.Sleep(25 * time.Millisecond)
		}
	}
	if !opened {
		return errors.New("the clipboard is busy (another app has it open)")
	}
	defer procCloseClipboard.Call()
	if r, _, err := procEmptyClipboard.Call(); r == 0 {
		return fmt.Errorf("empty the clipboard: %w", err)
	}
	for _, it := range items {
		h, _, err := procGlobalAlloc.Call(gmemMoveable, uintptr(len(it.data)))
		if h == 0 {
			return fmt.Errorf("clipboard memory: %w", err)
		}
		p, _, err := procGlobalLock.Call(h)
		if p == 0 {
			_, _, _ = procGlobalFree.Call(h)
			return fmt.Errorf("clipboard memory: %w", err)
		}
		if len(it.data) > 0 {
			_, _, _ = procMoveMemory.Call(p, uintptr(unsafe.Pointer(&it.data[0])), uintptr(len(it.data)))
		}
		_, _, _ = procGlobalUnlock.Call(h)
		if r, _, err := procSetClipboardData.Call(it.format, h); r == 0 {
			_, _, _ = procGlobalFree.Call(h) // the clipboard owns h only once this succeeds
			return fmt.Errorf("set clipboard data: %w", err)
		}
	}
	return nil
}

// CopyPNG puts the image at path on the clipboard twice: as PNG (browsers, chat and office apps
// paste it losslessly) and as a bitmap (CF_DIB) for everything else.
func CopyPNG(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	img, err := png.Decode(f)
	_ = f.Close()
	if err != nil {
		return fmt.Errorf("read %s: %w", path, err)
	}
	name, _ := windows.UTF16PtrFromString("PNG")
	pngFormat, _, err := procRegisterFormat.Call(uintptr(unsafe.Pointer(name)))
	if pngFormat == 0 {
		return fmt.Errorf("register the PNG clipboard format: %w", err)
	}
	return set(item{cfDIB, dib(img)}, item{pngFormat, data})
}

// dib encodes img as a 32-bit bottom-up device-independent bitmap: a BITMAPINFOHEADER and BGRA rows.
func dib(img image.Image) []byte {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	out := make([]byte, 40+w*h*4)
	le := binary.LittleEndian
	le.PutUint32(out[0:], 40)        // biSize
	le.PutUint32(out[4:], uint32(w)) // biWidth
	le.PutUint32(out[8:], uint32(h)) // biHeight > 0: bottom-up rows
	le.PutUint16(out[12:], 1)        // biPlanes
	le.PutUint16(out[14:], 32)       // biBitCount
	le.PutUint32(out[20:], uint32(w*h*4))
	px := out[40:]
	if rgba, ok := img.(*image.RGBA); ok { // what mpv's PNGs decode to: no per-pixel interface calls
		for y := 0; y < h; y++ {
			src, row := rgba.Pix[y*rgba.Stride:], px[(h-1-y)*w*4:]
			for x := 0; x < w; x++ {
				row[x*4], row[x*4+1], row[x*4+2], row[x*4+3] = src[x*4+2], src[x*4+1], src[x*4], 255
			}
		}
		return out
	}
	for y := 0; y < h; y++ {
		row := px[(h-1-y)*w*4:]
		for x := 0; x < w; x++ {
			r, g, bl, _ := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
			row[x*4], row[x*4+1], row[x*4+2], row[x*4+3] = byte(bl>>8), byte(g>>8), byte(r>>8), 255
		}
	}
	return out
}

// CopyText puts s on the clipboard.
func CopyText(s string) error {
	u, err := windows.UTF16FromString(s)
	if err != nil {
		return err
	}
	return set(item{cfUnicodeText, unsafe.Slice((*byte)(unsafe.Pointer(&u[0])), len(u)*2)})
}
