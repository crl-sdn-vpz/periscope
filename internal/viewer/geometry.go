package viewer

import (
	"errors"
	"image"

	"github.com/crl-sdn-vpz/periscope/internal/desk"
)

// pipMargin keeps the picture-in-picture window off the monitor's edges (and panels).
const pipMargin = 32

// pipRect places a picture-in-picture window in a corner of mon: size is its width as a share of the
// monitor's width, aspect the video's width/height, so the window has no black bars. W and H are the
// window's own (client) size; X and Y place its frame, so decorations (ext) stay on the monitor too.
func pipRect(mon desk.Rect, size, aspect float64, corner string, ext desk.Extents) desk.Rect {
	if aspect <= 0 {
		aspect = 16.0 / 9
	}
	w := int(float64(mon.W) * size)
	h := int(float64(w) / aspect)
	if maxH := mon.H - 2*pipMargin - ext.Top - ext.Bottom; h > maxH { // a very tall source: limit by height
		h = maxH
		w = int(float64(h) * aspect)
	}
	fw, fh := w+ext.Left+ext.Right, h+ext.Top+ext.Bottom       // the frame, decorations included
	x, y := mon.X+mon.W-fw-pipMargin, mon.Y+mon.H-fh-pipMargin // bottom-right
	switch corner {
	case "bottom-left":
		x = mon.X + pipMargin
	case "top-left":
		x, y = mon.X+pipMargin, mon.Y+pipMargin
	case "top-right":
		y = mon.Y + pipMargin
	}
	return desk.Rect{X: x, Y: y, W: w, H: h}
}

// osdDimensions is mpv's osd-dimensions: the window's size and the black bars around the video.
type osdDimensions struct {
	W  int `json:"w"`
	H  int `json:"h"`
	Mt int `json:"mt"`
	Mb int `json:"mb"`
	Ml int `json:"ml"`
	Mr int `json:"mr"`
}

// sourceRegion maps a rectangle selected on screen to the video's own pixels: win is the feed
// window on screen, osd where the video sits inside it (bars excluded), vw x vh the video size.
// The selection is clipped to the video; one outside it is an error.
func sourceRegion(sel, win desk.Rect, osd osdDimensions, vw, vh int) (image.Rectangle, error) {
	areaW, areaH := osd.W-osd.Ml-osd.Mr, osd.H-osd.Mt-osd.Mb
	if areaW <= 0 || areaH <= 0 || vw <= 0 || vh <= 0 {
		return image.Rectangle{}, errors.New("the feed isn't showing any video")
	}
	// The video's area on screen, then the selection clipped to it.
	area := image.Rect(win.X+osd.Ml, win.Y+osd.Mt, win.X+osd.Ml+areaW, win.Y+osd.Mt+areaH)
	s := image.Rect(sel.X, sel.Y, sel.X+sel.W, sel.Y+sel.H).Intersect(area)
	if s.Empty() {
		return image.Rectangle{}, errors.New("the selection is outside the feed")
	}
	sx, sy := float64(vw)/float64(areaW), float64(vh)/float64(areaH)
	r := image.Rect(
		int(float64(s.Min.X-area.Min.X)*sx), int(float64(s.Min.Y-area.Min.Y)*sy),
		int(float64(s.Max.X-area.Min.X)*sx+0.5), int(float64(s.Max.Y-area.Min.Y)*sy+0.5),
	).Intersect(image.Rect(0, 0, vw, vh))
	if r.Dx() < 2 || r.Dy() < 2 {
		return image.Rectangle{}, errors.New("the selection is too small")
	}
	return r, nil
}
