package x11

import "testing"

func TestParseWmctrl(t *testing.T) {
	out := "0x01e00003  0 10 20 300 200 host Terminal  window\n0x00a00002 -1 0 0 2560 1440 host Desktop\ngarbage\n"
	ws := parseWmctrl(out)
	want := []Window{{ID: 0x01e00003, Rect: Rect{10, 20, 300, 200}, Title: "Terminal window"}, {ID: 0x00a00002, Desktop: -1, Rect: Rect{0, 0, 2560, 1440}, Title: "Desktop"}}
	if len(ws) != 2 || ws[0] != want[0] || ws[1] != want[1] {
		t.Fatalf("got %+v", ws)
	}
}

func TestParseMonitors(t *testing.T) {
	out := "Monitors: 2\n 0: +*DP-1 2560/597x1440/336+0+0  DP-1\n 1: +HDMI-1 1920/527x1080/296+2560+180  HDMI-1\n"
	ms := parseMonitors(out)
	want := []Monitor{{0, "DP-1", true, Rect{0, 0, 2560, 1440}}, {1, "HDMI-1", false, Rect{2560, 180, 1920, 1080}}}
	if len(ms) != 2 || ms[0] != want[0] || ms[1] != want[1] {
		t.Fatalf("got %+v", ms)
	}
	// Virtual monitors made with `xrandr --setmonitor` have no '+' and no output name suffix.
	ms = parseMonitors("Monitors: 1\n 0: left 1280/0x1440/0+0+0  none\n")
	if len(ms) != 1 || ms[0].Name != "left" || ms[0].Rect != (Rect{0, 0, 1280, 1440}) {
		t.Fatalf("virtual monitor: %+v", ms)
	}
	if !(Rect{2560, 180, 1920, 1080}).Contains(3000, 500) || (Rect{0, 0, 10, 10}).Contains(10, 5) {
		t.Fatal("Contains")
	}
}

func TestParseInfo(t *testing.T) {
	info := parseInfo("WM_CLASS(STRING) = \"kitty\", \"kitty\"\n_NET_WM_WINDOW_TYPE(ATOM) = _NET_WM_WINDOW_TYPE_DOCK, _NET_WM_WINDOW_TYPE_NORMAL\n")
	if info.Class != `"kitty", "kitty"` || len(info.Types) != 2 || info.Types[0] != "DOCK" || !info.Background() {
		t.Fatalf("got %+v", info)
	}
	info = parseInfo("WM_CLASS(STRING) = \"xmessage\", \"Xmessage\"\n_NET_WM_WINDOW_TYPE:  not found.\n")
	if info.Class == "" || len(info.Types) != 0 || info.Background() {
		t.Fatalf("no type: %+v", info)
	}
}

func TestParseExtents(t *testing.T) {
	if e := parseExtents("_NET_FRAME_EXTENTS(CARDINAL) = 2, 2, 38, 2\n"); e != (Extents{2, 2, 38, 2}) {
		t.Fatalf("got %+v", e)
	}
	if e := parseExtents("_NET_FRAME_EXTENTS:  not found.\n"); e != (Extents{}) {
		t.Fatalf("missing: %+v", e)
	}
}

func TestCardinalMatchesBashViewer(t *testing.T) {
	// e2e-xvfb.sh expects 3435973836 for 0.80 (the bash viewer's awk output).
	if got := Cardinal(0.80); got != 3435973836 {
		t.Fatalf("Cardinal(0.8) = %d", got)
	}
	if Cardinal(2) != 0xffffffff || Cardinal(-1) != 0 {
		t.Fatal("Cardinal must clamp to [0,1]")
	}
}
