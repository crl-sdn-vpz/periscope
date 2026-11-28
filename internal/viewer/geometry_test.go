package viewer

import (
	"image"
	"testing"

	"github.com/crl-sdn-vpz/periscope/internal/desk"
)

func TestPipRect(t *testing.T) {
	mon := desk.Rect{X: 1920, Y: 0, W: 2560, H: 1440}
	cases := map[string]desk.Rect{
		"bottom-right": {X: 1920 + 2560 - 640 - 32, Y: 1440 - 360 - 32, W: 640, H: 360},
		"bottom-left":  {X: 1920 + 32, Y: 1440 - 360 - 32, W: 640, H: 360},
		"top-left":     {X: 1920 + 32, Y: 32, W: 640, H: 360},
		"top-right":    {X: 1920 + 2560 - 640 - 32, Y: 32, W: 640, H: 360},
	}
	for corner, want := range cases {
		if got := pipRect(mon, 0.25, 16.0/9, corner, desk.Extents{}); got != want {
			t.Errorf("%s: %+v, want %+v", corner, got, want)
		}
	}
	// A portrait source wider than the monitor allows is limited by height.
	if got := pipRect(desk.Rect{W: 1000, H: 400}, 0.6, 0.5, "top-left", desk.Extents{}); got.H != 400-64 || got.W != 168 {
		t.Errorf("tall source: %+v", got)
	}
}

func TestPipRectKeepsDecorationsOnScreen(t *testing.T) {
	mon := desk.Rect{W: 1280, H: 1440}
	got := pipRect(mon, 0.25, 16.0/9, "bottom-right", desk.Extents{Left: 2, Right: 2, Top: 38, Bottom: 2})
	// The client stays 320x180; the frame (324x220) ends pipMargin from the monitor's edges.
	if got != (desk.Rect{X: 1280 - 324 - 32, Y: 1440 - 220 - 32, W: 320, H: 180}) {
		t.Fatalf("got %+v", got)
	}
}

func TestSourceRegion(t *testing.T) {
	// A 1920x1080 video in a fullscreen 2560x1440 window at +100+0: scale 1.333, no bars.
	win := desk.Rect{X: 100, Y: 0, W: 2560, H: 1440}
	osd := osdDimensions{W: 2560, H: 1440}
	got, err := sourceRegion(desk.Rect{X: 100 + 640, Y: 360, W: 640, H: 360}, win, osd, 1920, 1080)
	if err != nil || got != image.Rect(480, 270, 960, 540) {
		t.Fatalf("got %v, %v", got, err)
	}
	// An 800x900 video letterboxed in that window: bars of 320 px left and right (scale 1.6).
	osd = osdDimensions{W: 2560, H: 1440, Ml: 640, Mr: 640}
	got, err = sourceRegion(desk.Rect{X: 0, Y: 0, W: 2560, H: 1440}, win, osd, 800, 900)
	if err != nil || got != image.Rect(0, 0, 800, 900) {
		t.Fatalf("selection over bars must clip to the video: %v, %v", got, err)
	}
	if _, err := sourceRegion(desk.Rect{X: 0, Y: 0, W: 300, H: 300}, win, osd, 800, 900); err == nil {
		t.Fatal("a selection only over a bar must fail")
	}
}
