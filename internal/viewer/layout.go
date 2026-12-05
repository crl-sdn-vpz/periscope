package viewer

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/crl-sdn-vpz/periscope/internal/config"
	"github.com/crl-sdn-vpz/periscope/internal/desk"
	"github.com/crl-sdn-vpz/periscope/internal/mpv"
)

// ---- monitors ---------------------------------------------------------------------

// monitorTTL bounds how stale the cached monitor layout can be (e.g. after plugging a monitor).
const monitorTTL = 10 * time.Second

// monitorList returns the monitor layout, from cache when it is fresh (fresh forces a reload).
func (v *viewer) monitorList(fresh bool) ([]desk.Monitor, error) {
	v.monMu.Lock()
	defer v.monMu.Unlock()
	if fresh || v.monitors == nil || time.Since(v.monAt) > monitorTTL {
		ms, err := desk.Monitors()
		if err != nil {
			return nil, err
		}
		v.monitors, v.monAt = ms, time.Now()
	}
	return v.monitors, nil
}

// monitorAt returns monitor n from the cached layout.
func (v *viewer) monitorAt(n int) (desk.Monitor, error) {
	ms, err := v.monitorList(false)
	if err != nil {
		return desk.Monitor{}, err
	}
	for _, m := range ms {
		if m.Index == n {
			return m, nil
		}
	}
	return desk.Monitor{}, fmt.Errorf("no monitor %d (there are %d: periscope screens)", n, len(ms))
}

// screenLabel describes the feed's monitor for status lines.
func (v *viewer) screenLabel() string {
	v.mu.Lock()
	n := v.screen
	v.mu.Unlock()
	if v.deskErr != nil {
		return fmt.Sprintf("monitor %d", n)
	}
	ms, err := v.monitorList(false)
	if err != nil {
		return fmt.Sprintf("monitor %d (%v)", n, err)
	}
	for _, m := range ms {
		if m.Index == n {
			return fmt.Sprintf("%s, %d of %d", m, n+1, len(ms))
		}
	}
	return fmt.Sprintf("monitor %d (not connected; periscope screens)", n)
}

// setScreen moves the feed to monitor arg ("next" cycles); an empty arg reports the current one.
func (v *viewer) setScreen(arg string) (string, error) {
	if arg == "" {
		return "feed on " + v.screenLabel(), nil
	}
	count := 1
	if v.deskErr == nil {
		ms, err := v.monitorList(true) // the user is picking one: read the current layout
		if err != nil {
			return "", err
		}
		count = len(ms)
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	n := v.screen
	if arg == "next" {
		n = (v.screen + 1) % count
	} else {
		var err error
		if n, err = strconv.Atoi(arg); err != nil || n < 0 || (v.deskErr == nil && n >= count) {
			return "", fmt.Errorf("monitor must be next or 0-%d (periscope screens), got %q", count-1, arg)
		}
	}
	if v.deskErr != nil {
		// No window control: let mpv pick the output, then re-enter fullscreen there.
		if err := errors.Join(v.mpv.Set("fs-screen", n), v.mpv.Set("screen", n),
			v.mpv.Set("fullscreen", false), v.mpv.Set("fullscreen", v.mode != "split-left" && v.mode != "split-right")); err != nil {
			return "", err
		}
		v.screen = n
		return fmt.Sprintf("feed on monitor %d", n), nil
	}
	prev := v.screen
	v.screen = n
	msg, err := v.applyMode(v.mode)
	if err != nil {
		v.screen = prev
		return "", err
	}
	return msg, nil
}

// ---- layout -----------------------------------------------------------------------

// mpvWindow finds mpv's window, waiting up to 5 s for it to map. Callers hold v.mu.
func (v *viewer) mpvWindow() (uint32, error) {
	pattern := "^" + mpv.Title + "$"
	for i := 0; i < 50; i++ {
		if id, err := desk.FindByName(pattern); err == nil {
			v.mpvID = id
			return id, nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return 0, errors.New("viewer window not found")
}

func (v *viewer) setMode(mode string) (string, error) {
	if !slices.Contains(config.Modes, mode) {
		return "", fmt.Errorf("unknown mode %q (%s)", mode, strings.Join(config.Modes, " | "))
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if mode == "pip" && v.mode == "pip" { // pip again: the next corner
		i := slices.Index(config.Corners, v.pipCorner)
		v.pipCorner = config.Corners[(i+1)%len(config.Corners)]
	}
	if v.deskErr != nil {
		var err error
		note := ""
		switch mode {
		case "pip":
			err = errors.Join(v.mpv.Set("fullscreen", false), v.mpv.Set("ontop", true))
			note = " (size and place it with your desktop: " + v.deskErr.Error() + ")"
		case "full":
			err = errors.Join(v.mpv.Set("fullscreen", true), v.mpv.Set("ontop", true))
		case "overlay":
			err = errors.Join(v.mpv.Set("ontop", false), v.mpv.Set("fullscreen", true))
		default:
			err = errors.Join(v.mpv.Set("ontop", false), v.mpv.Set("fullscreen", false))
			note = " (place the window with your desktop's tiling keys: " + v.deskErr.Error() + ")"
		}
		if err != nil {
			return "", err
		}
		v.mode, v.peekFrom = mode, -1
		return "mode: " + mode + note, nil
	}
	msg, err := v.applyMode(mode)
	if err != nil {
		return "", err
	}
	v.mode, v.peekFrom = mode, -1
	return msg, nil
}

// applyMode places mpv's window for mode on the feed monitor and fades windows to match.
// Callers hold v.mu.
func (v *viewer) applyMode(mode string) (string, error) {
	id, err := v.mpvWindow()
	if err != nil {
		return "", err
	}
	mon, err := v.monitorAt(v.screen)
	if err != nil {
		return "", err
	}
	where := fmt.Sprintf(" on monitor %d (%s)", mon.Index, mon.Name)
	switch mode {
	case "overlay", "full":
		if err := v.moveToMonitor(id, mon); err != nil {
			return "", err
		}
		if mode == "overlay" {
			if err := errors.Join(v.mpv.Set("ontop", false), v.mpv.Set("fullscreen", true),
				desk.SetState(id, "add", "below", "skip_taskbar")); err != nil {
				return "", err
			}
			n, err := v.applyOpacity(v.cfg.OverlayOpacity)
			if err != nil {
				return "", err
			}
			return "mode: overlay" + where + fadedNote(n, v.cfg.OverlayOpacity, mon), nil
		}
		// "above" on the window too: mpv's ontop does it on X11 and Windows, but Wayland has no such
		// request, so on GNOME only the window state keeps the feed over everything.
		if err := errors.Join(desk.SetState(id, "remove", "below"), v.mpv.Set("fullscreen", true),
			v.mpv.Set("ontop", true), desk.SetState(id, "add", "above")); err != nil {
			return "", err
		}
		if _, err := v.applyOpacity(1); err != nil {
			return "", err
		}
		return "mode: full" + where, nil
	case "pip":
		// border=false again: leaving fullscreen, mpv's window can come back decorated (seen with
		// openbox), which would put a title bar on the small window.
		if err := errors.Join(v.mpv.Set("fullscreen", false), v.mpv.Set("ontop", true), v.mpv.Set("border", false)); err != nil {
			return "", err
		}
		if err := errors.Join(desk.SetState(id, "remove", "below", "fullscreen"),
			desk.SetState(id, "remove", "maximized_vert", "maximized_horz")); err != nil {
			return "", err
		}
		aspect := v.videoAspect()
		time.Sleep(150 * time.Millisecond) // let the WM finish leaving fullscreen
		if err := placeWindow(id, func(ext desk.Extents) desk.Rect {
			return pipRect(mon.Rect, v.cfg.PipSize, aspect, v.pipCorner, ext)
		}); err != nil {
			return "", err
		}
		// mpv's ontop can be undone while it leaves fullscreen: set it on the window too, last.
		if err := desk.SetState(id, "add", "above"); err != nil {
			return "", err
		}
		if _, err := v.applyOpacity(1); err != nil {
			return "", err
		}
		return "mode: pip (" + v.pipCorner + ")" + where + "; pip again for the next corner", nil
	default: // split-left, split-right
		if err := errors.Join(v.mpv.Set("ontop", false), v.mpv.Set("fullscreen", false), v.mpv.Set("border", false)); err != nil {
			return "", err
		}
		// wmctrl changes at most two state flags per call. "above" too, after pip or full: mpv's
		// ontop clears it everywhere but on Wayland.
		if err := errors.Join(desk.SetState(id, "remove", "below", "fullscreen"),
			desk.SetState(id, "remove", "maximized_vert", "maximized_horz"), desk.SetState(id, "remove", "above")); err != nil {
			return "", err
		}
		r := mon.Rect
		w := int(float64(r.W) * v.cfg.SplitRatio)
		x := r.X
		if mode == "split-right" {
			x = r.X + r.W - w
		}
		time.Sleep(150 * time.Millisecond) // let the WM finish leaving fullscreen
		if err := placeWindow(id, func(ext desk.Extents) desk.Rect {
			// Decorations, if the WM adds any, must fit in the share too.
			return desk.Rect{X: x, Y: r.Y, W: w - ext.Left - ext.Right, H: r.H - ext.Top - ext.Bottom}
		}); err != nil {
			return "", err
		}
		if _, err := v.applyOpacity(1); err != nil {
			return "", err
		}
		return "mode: " + mode + where, nil
	}
}

// placeWindow moves and sizes a window to target(its decorations): X/Y place the frame, W/H size
// the window itself. It then checks the window stayed there and tries again: leaving fullscreen,
// mpv restores its earlier geometry and the WM may (re)decorate it, both asynchronously, which on
// a slow machine lands after our move. Decorations are re-read on every try for that reason.
func placeWindow(id uint32, target func(desk.Extents) desk.Rect) error {
	for try := 0; try < 4; try++ {
		ext := desk.FrameExtents(id)
		r := target(ext)
		if err := desk.MoveResize(id, r.X, r.Y, r.W, r.H); err != nil {
			return err
		}
		time.Sleep(250 * time.Millisecond)
		ws, err := desk.Windows()
		if err != nil {
			return err
		}
		// Where the window itself should be. wmctrl reports a decorated window shifted by its
		// decorations once more (seen with openbox), so that reading counts too.
		inner := desk.Rect{X: r.X + ext.Left, Y: r.Y + ext.Top, W: r.W, H: r.H}
		shifted := desk.Rect{X: inner.X + ext.Left, Y: inner.Y + ext.Top, W: r.W, H: r.H}
		for _, w := range ws {
			if w.ID == id && desk.FrameExtents(id) == ext && (near(w.Rect, inner) || near(w.Rect, shifted)) {
				return nil
			}
		}
	}
	return nil // close enough is better than an error: the window is on the right monitor
}

// near reports whether two rectangles match within a few pixels (window managers round).
func near(a, b desk.Rect) bool {
	d := func(x, y int) bool { return x-y <= 4 && y-x <= 4 }
	return d(a.X, b.X) && d(a.Y, b.Y) && d(a.W, b.W) && d(a.H, b.H)
}

// moveToMonitor puts a (possibly fullscreen) window on mon unless it is already there. The WM
// fullscreens a window on the monitor that holds it, so it leaves fullscreen, moves, and the caller
// re-enters fullscreen.
func (v *viewer) moveToMonitor(id uint32, mon desk.Monitor) error {
	ws, err := desk.Windows()
	if err != nil {
		return err
	}
	for _, w := range ws {
		if w.ID == id && mon.Rect.Contains(w.Rect.Center()) {
			return nil
		}
	}
	if err := v.mpv.Set("fullscreen", false); err != nil {
		return err
	}
	time.Sleep(150 * time.Millisecond)
	r := mon.Rect
	if err := desk.MoveResize(id, r.X+r.W/4, r.Y+r.H/4, r.W/2, r.H/2); err != nil {
		return err
	}
	time.Sleep(150 * time.Millisecond)
	return nil
}

func (v *viewer) cycleMode() (string, error) {
	v.mu.Lock()
	cur := v.mode
	v.mu.Unlock()
	next := map[string]string{"overlay": "split-left", "split-left": "full", "full": "pip"}[cur]
	if next == "" {
		next = "overlay"
	}
	return v.setMode(next)
}

// videoAspect is the stream's width/height (16:9 before any video arrives).
func (v *viewer) videoAspect() float64 {
	var w, h int
	if v.mpv.Get("width", &w) != nil || v.mpv.Get("height", &h) != nil || h == 0 {
		return 16.0 / 9
	}
	return float64(w) / float64(h)
}

// ---- opacity ----------------------------------------------------------------------

// skipReason says why a window is never faded ("" if it may be): the feed itself, the desktop or a
// panel/dock (by window type: the desktop number can't tell, since GNOME puts every window on a
// non-primary monitor on all desktops), or the class filters. Callers hold v.mu.
func (v *viewer) skipReason(w desk.Window) string {
	if w.ID == v.mpvID {
		return "the feed"
	}
	info, ok := v.infos[w.ID]
	if !ok {
		info = desk.WindowInfo(w.ID)
		v.infos[w.ID] = info
	}
	switch {
	case info.Background():
		return "desktop/panel (" + strings.Join(info.Types, ",") + ")"
	case info.Locked != "":
		return info.Locked
	case v.cfg.OverlayInclude != "" && !v.include.MatchString(info.Class):
		return "not in view.overlay_include"
	case v.cfg.OverlayExclude != "" && v.exclude.MatchString(info.Class):
		return "in view.overlay_exclude"
	}
	return ""
}

func (v *viewer) eligible(w desk.Window) bool { return v.skipReason(w) == "" }

// windowsReport lists every managed window and what fading does with it, for `periscope windows`.
func (v *viewer) windowsReport() (string, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.deskErr != nil {
		return "", v.deskErr
	}
	ws, err := desk.Windows()
	if err != nil {
		return "", err
	}
	mon, err := v.monitorAt(v.screen)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	fmt.Fprintf(&b, "feed on monitor %s, mode %s, overlay opacity %.2f\n", mon, v.mode, v.opacity)
	fmt.Fprintf(&b, "%-10s %4s %-22s %-28s %s\n", "window", "desk", "geometry", "class", "fading")
	for _, w := range ws {
		verdict := v.skipReason(w)
		switch {
		case verdict != "":
			verdict = "skipped: " + verdict
		case !mon.Rect.Contains(w.Rect.Center()):
			verdict = "solid: centered on another monitor"
		case v.opacity >= 0.999:
			verdict = "solid: not in overlay mode"
		default:
			verdict = fmt.Sprintf("faded to %.2f", v.opacity)
		}
		class := v.infos[w.ID].Class
		if len(class) > 28 {
			class = class[:27] + "~"
		}
		fmt.Fprintf(&b, "0x%08x %4d %-22s %-28s %s\n", w.ID, w.Desktop,
			fmt.Sprintf("%dx%d+%d+%d", w.Rect.W, w.Rect.H, w.Rect.X, w.Rect.Y), class, verdict)
	}
	return strings.TrimRight(b.String(), "\n"), nil
}

// applyOpacity fades the eligible windows centered on the feed's monitor to o and un-fades the
// rest (fading a window on another monitor only dims it). It returns how many windows are at o.
// With o = 1 it clears the property on every eligible window, also ones a crashed run left faded.
// Callers hold v.mu.
func (v *viewer) applyOpacity(o float64) (int, error) {
	if v.deskErr != nil {
		return 0, v.deskErr
	}
	ws, err := desk.Windows()
	if err != nil {
		return 0, err
	}
	var mon desk.Monitor
	if o < 0.999 { // restoring needs no monitor, so it works even if the monitor setup changed
		if mon, err = v.monitorAt(v.screen); err != nil {
			return 0, err
		}
	}
	for _, w := range ws { // the feed's window, from the list in hand (no xdotool per pass)
		if w.Title == mpv.Title {
			v.mpvID = w.ID
		}
	}
	seen := map[uint32]bool{}
	n := 0
	var errs []error
	for _, w := range ws {
		if !v.eligible(w) {
			continue
		}
		seen[w.ID] = true
		want := 1.0
		if o < 0.999 && mon.Rect.Contains(w.Rect.Center()) {
			want = o
		}
		if want >= 0.999 {
			if _, faded := v.faded[w.ID]; faded || o >= 0.999 {
				if err := desk.SetOpacity(w.ID, 1); err != nil {
					errs = append(errs, err)
				}
				delete(v.faded, w.ID)
			}
			continue
		}
		n++
		// Where the desktop reports opacity (GNOME), a drift counts too: the shell resets a window's
		// opacity at the end of its own animations (unminimize, for one).
		cur, ok := v.faded[w.ID]
		if !ok || math.Abs(cur-want) > 0.001 || (w.Opacity > 0 && math.Abs(w.Opacity-want) > 0.01) {
			if err := desk.SetOpacity(w.ID, want); err != nil {
				errs = append(errs, err)
				continue
			}
			v.faded[w.ID] = want
		}
	}
	for id := range v.faded {
		if !seen[id] {
			delete(v.faded, id)
		}
	}
	for id := range v.infos {
		if !seen[id] {
			delete(v.infos, id)
		}
	}
	v.opacity = o
	if len(errs) > 0 {
		v.log.Printf("set opacity on %d window(s) failed: %v", len(errs), errors.Join(errs...))
	}
	return n, nil
}

// RestoreWindows makes every window that overlay may fade solid again, without a running viewer:
// `periscope stop` uses it to clean up after a viewer that crashed or was killed.
func RestoreWindows(c config.View) (int, error) {
	if err := desk.Available(); err != nil {
		return 0, err
	}
	include, err := regexp.Compile(c.OverlayInclude)
	if err != nil {
		return 0, err
	}
	exclude, err := regexp.Compile(c.OverlayExclude)
	if err != nil {
		return 0, err
	}
	v := &viewer{cfg: c, include: include, exclude: exclude, infos: map[uint32]desk.Info{}}
	if id, err := desk.FindByName("^" + mpv.Title + "$"); err == nil {
		v.mpvID = id
	}
	ws, err := desk.Windows()
	if err != nil {
		return 0, err
	}
	n := 0
	var errs []error
	for _, w := range ws {
		if v.eligible(w) && desk.HasOpacity(w.ID) {
			if err := desk.SetOpacity(w.ID, 1); err != nil {
				errs = append(errs, err)
				continue
			}
			n++
		}
	}
	return n, errors.Join(errs...)
}

// reconcile keeps fading in step with windows that opened, closed or moved between monitors.
func (v *viewer) reconcile() {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.mode == "overlay" && v.mpvID != 0 {
		if err := desk.KeepBelow(v.mpvID); err != nil { // Windows: a feed raised by the shell goes back
			v.log.Printf("keep the feed below: %v", err)
		}
	}
	if v.opacity >= 0.999 && len(v.faded) == 0 {
		return
	}
	if _, err := v.applyOpacity(v.opacity); err != nil {
		v.log.Printf("reconcile windows: %v", err)
	}
}

// fadedNote tells the user what an opacity change touched, including when it touched nothing.
func fadedNote(n int, o float64, mon desk.Monitor) string {
	if n == 0 && o < 0.999 {
		return fmt.Sprintf(" (none of your windows are on monitor %d (%s) yet: move one there, or put the feed where you work: periscope screen next)", mon.Index, mon.Name)
	}
	if o < 0.999 {
		return fmt.Sprintf(", %d window(s) at %.2f", n, o)
	}
	return ""
}

func (v *viewer) setOpacityCmd(arg string) (string, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	var o float64
	switch arg {
	case "":
		return fmt.Sprintf("%.2f", v.opacity), nil
	case "reset":
		o = 1
	case "cycle":
		o = nextStep(v.cfg.OpacitySteps, v.opacity)
	default:
		var err error
		o, err = strconv.ParseFloat(arg, 64)
		if err != nil || o < 0 || o > 1 {
			return "", fmt.Errorf("opacity must be between 0 and 1, cycle or reset (got %q)", arg)
		}
	}
	if err := v.overlayOnly(); err != nil {
		return "", err
	}
	n, err := v.applyOpacity(o)
	if err != nil {
		return "", err
	}
	v.peekFrom = -1
	mon, _ := v.monitorAt(v.screen)
	return fmt.Sprintf("opacity: %.2f", o) + fadedNote(n, o, mon), nil
}

// overlayOnly refuses opacity changes outside overlay mode, where the feed is not behind the
// windows and fading them would only dim them. Callers hold v.mu.
func (v *viewer) overlayOnly() error {
	if v.mode != "overlay" {
		return fmt.Errorf("opacity and peek work in overlay mode (now: %s); switch with: periscope mode overlay", v.mode)
	}
	return nil
}

// nextStep returns the step after cur, or the first step when cur isn't one of them.
func nextStep(steps []float64, cur float64) float64 {
	for i, s := range steps {
		if math.Abs(s-cur) < 0.005 && i+1 < len(steps) {
			return steps[i+1]
		}
	}
	return steps[0]
}

func (v *viewer) peek() (string, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if err := v.overlayOnly(); err != nil {
		return "", err
	}
	mon, _ := v.monitorAt(v.screen)
	if v.peekFrom >= 0 {
		restore := v.peekFrom
		n, err := v.applyOpacity(restore)
		if err != nil {
			return "", err
		}
		v.peekFrom = -1
		return fmt.Sprintf("peek off: opacity %.2f", restore) + fadedNote(n, restore, mon), nil
	}
	from := v.opacity
	n, err := v.applyOpacity(v.cfg.PeekOpacity)
	if err != nil {
		return "", err
	}
	v.peekFrom = from
	return fmt.Sprintf("peek on: opacity %.2f", v.cfg.PeekOpacity) + fadedNote(n, v.cfg.PeekOpacity, mon), nil
}
