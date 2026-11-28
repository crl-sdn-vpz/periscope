package viewer

import (
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"

	"github.com/crl-sdn-vpz/periscope/internal/desk"
	"github.com/crl-sdn-vpz/periscope/internal/mpv"
)

// regionToSource maps a rectangle on screen to the stream's pixels: through the feed window's
// position, mpv's black bars (osd-dimensions) and the video size.
func (v *viewer) regionToSource(sel desk.Rect) (image.Rectangle, error) {
	ws, err := desk.Windows()
	if err != nil {
		return image.Rectangle{}, err
	}
	var win *desk.Rect
	for _, w := range ws {
		if w.Title == mpv.Title {
			r := w.Rect
			win = &r
		}
	}
	if win == nil {
		return image.Rectangle{}, errors.New("the feed window isn't on screen")
	}
	var osd osdDimensions
	var vw, vh int
	if err := errors.Join(v.mpv.Get("osd-dimensions", &osd), v.mpv.Get("width", &vw), v.mpv.Get("height", &vh)); err != nil {
		return image.Rectangle{}, fmt.Errorf("read the feed's geometry: %w", err)
	}
	return sourceRegion(sel, *win, osd, vw, vh)
}

// cropPNG replaces the PNG at path with its r part.
func cropPNG(path string, r image.Rectangle) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	img, err := png.Decode(f)
	_ = f.Close()
	if err != nil {
		return fmt.Errorf("read screenshot: %w", err)
	}
	sub, ok := img.(interface {
		SubImage(image.Rectangle) image.Image
	})
	if !ok {
		return fmt.Errorf("screenshot format %T can't be cropped", img)
	}
	out, err := os.OpenFile(path+".tmp", os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if err := png.Encode(out, sub.SubImage(r.Intersect(img.Bounds()))); err != nil {
		_ = out.Close()
		_ = os.Remove(path + ".tmp")
		return fmt.Errorf("write region: %w", err)
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}
