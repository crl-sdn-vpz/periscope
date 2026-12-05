// Package gnome controls windows on GNOME Wayland through periscope's GNOME Shell extension
// (extension/, embedded): on Wayland only the compositor may move another client's window or change
// its opacity, so the extension does it and exposes a small D-Bus interface, mirroring the
// internal/desk primitives, that this package calls with busctl (systemd): no D-Bus library.
package gnome

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// The extension's identity and interface; extension/extension.js must agree.
const (
	UUID  = "periscope@crl-sdn-vpz.github.com"
	API   = 2 // the interface version this periscope speaks (1 was a pre-release Place-based one)
	dest  = "org.gnome.Shell"
	path  = "/com/github/crl_sdn_vpz/Periscope"
	iface = "com.github.crl_sdn_vpz.Periscope"
)

// callTimeout bounds one call: gnome-shell answers in milliseconds unless it is stuck.
const callTimeout = 3 * time.Second

// Desktop reports whether this session runs GNOME Shell (Ubuntu says "ubuntu:GNOME").
func Desktop() bool {
	for _, d := range strings.Split(os.Getenv("XDG_CURRENT_DESKTOP"), ":") {
		if strings.EqualFold(d, "GNOME") {
			return true
		}
	}
	return false
}

// call runs one method and returns the reply's values (busctl --json: {"type":"s","data":[...]}).
func call(method, sig string, args ...string) ([]json.RawMessage, error) {
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	argv := []string{"--user", "--json=short", "--timeout=" + strconv.Itoa(int(callTimeout/time.Second)),
		"call", dest, path, iface, method}
	if sig != "" {
		argv = append(argv, sig)
		argv = append(argv, args...)
	}
	cmd := exec.CommandContext(ctx, "busctl", argv...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, fmt.Errorf("%s: %s", method, msg)
	}
	if len(bytes.TrimSpace(out)) == 0 {
		return nil, nil // a method without a reply value
	}
	var reply struct {
		Data []json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(out, &reply); err != nil {
		return nil, fmt.Errorf("%s: parse reply %q: %w", method, out, err)
	}
	return reply.Data, nil
}

// callJSON calls a method whose single string value is a JSON document and decodes it into v.
func callJSON(method string, v any) error {
	data, err := call(method, "")
	if err != nil {
		return err
	}
	if len(data) != 1 {
		return fmt.Errorf("%s: unexpected reply", method)
	}
	var doc string
	if err := json.Unmarshal(data[0], &doc); err != nil {
		return fmt.Errorf("%s: %w", method, err)
	}
	return json.Unmarshal([]byte(doc), v)
}

// version asks the running extension for its interface version.
func version() (int, error) {
	data, err := call("Version", "")
	if err != nil {
		return 0, err
	}
	var v int
	if len(data) != 1 || json.Unmarshal(data[0], &v) != nil {
		return 0, errors.New("Version: unexpected reply")
	}
	return v, nil
}

// Available reports why window control through the extension can't work now, or nil if it can,
// with what to do about it.
func Available() error {
	if _, err := exec.LookPath("busctl"); err != nil {
		return errors.New("busctl (systemd) is not installed; periscope talks to its GNOME extension with it")
	}
	v, err := version()
	switch {
	case err == nil && v == API:
		return nil
	case err == nil:
		return fmt.Errorf("GNOME Shell runs version %d of periscope's extension, this periscope needs %d: run `periscope extension install`, then log out and back in", v, API)
	}
	st := Status()
	switch {
	case !st.Installed:
		return errors.New("on GNOME Wayland periscope needs its GNOME Shell extension: run `periscope extension install`, then log out and back in once")
	case st.UserExtensionsOff:
		return errors.New("GNOME has user extensions turned off (Extensions app); turn them on for periscope's extension")
	case !st.Enabled:
		return errors.New("periscope's GNOME extension is installed but disabled: run `periscope extension install` (it enables it)")
	}
	return errors.New("periscope's GNOME extension is installed and enabled but not running yet: log out and back in once (GNOME Shell loads new extensions at login), then restart the viewer")
}

// Window is a managed window as the extension lists it.
type Window struct {
	ID        uint32   `json:"id"`
	Title     string   `json:"title"`
	Class     string   `json:"class"` // `"instance", "class"`, like xprop's WM_CLASS
	Types     []string `json:"types"` // NORMAL, DIALOG, DOCK, DESKTOP... (the real type of a below window)
	Below     bool     `json:"below"` // kept below every other window by SetState("below")
	X         int      `json:"x"`
	Y         int      `json:"y"`
	W         int      `json:"w"`
	H         int      `json:"h"`
	Workspace int      `json:"workspace"` // -1 = on all workspaces
	Opacity   float64  `json:"opacity"`
}

// Windows lists the managed windows with their class, type and opacity.
func Windows() ([]Window, error) {
	var ws []Window
	if err := callJSON("Windows", &ws); err != nil {
		return nil, err
	}
	for i := range ws {
		ws[i].Title = strings.Join(strings.Fields(ws[i].Title), " ")
	}
	return ws, nil
}

// Monitor is one of mutter's monitors (logical pixels, like the window geometry).
type Monitor struct {
	Index   int    `json:"index"`
	Name    string `json:"name"`
	Primary bool   `json:"primary"`
	X       int    `json:"x"`
	Y       int    `json:"y"`
	W       int    `json:"w"`
	H       int    `json:"h"`
}

// Monitors lists the monitors in mutter's numbering.
func Monitors() ([]Monitor, error) {
	var ms []Monitor
	err := callJSON("Monitors", &ms)
	return ms, err
}

func id32(id uint32) string { return strconv.FormatUint(uint64(id), 10) }

// SetOpacity fades a window; 1 makes it solid again.
func SetOpacity(id uint32, o float64) error {
	data, err := call("SetOpacity", "ud", id32(id), strconv.FormatFloat(o, 'f', 4, 64))
	if err != nil {
		return err
	}
	if len(data) == 1 && string(data[0]) == "false" {
		return fmt.Errorf("SetOpacity: no window %d", id)
	}
	return nil
}

// SetState adds ("add") or removes ("remove") window states: below, above, fullscreen,
// maximized_vert, maximized_horz, skip_taskbar (ignored: a below window leaves the window list).
func SetState(id uint32, action string, states ...string) error {
	add := "false"
	if action == "add" {
		add = "true"
	}
	args := append([]string{id32(id), add, strconv.Itoa(len(states))}, states...)
	_, err := call("SetState", "ubas", args...)
	return err
}

// MoveResize places a window's frame, inside the monitor's work area.
func MoveResize(id uint32, x, y, w, h int) error {
	_, err := call("MoveResize", "uiiii", id32(id), strconv.Itoa(x), strconv.Itoa(y), strconv.Itoa(w), strconv.Itoa(h))
	return err
}

// Watch calls fn on the extension's WindowsChanged signal (a window opened or closed) until ctx is done.
func Watch(ctx context.Context, fn func()) error {
	cmd := exec.CommandContext(ctx, "gdbus", "monitor", "--session", "--dest", dest, "--object-path", path)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start gdbus monitor: %w", err)
	}
	sc := bufio.NewScanner(out)
	for sc.Scan() {
		if strings.Contains(sc.Text(), iface+".WindowsChanged") {
			fn()
		}
	}
	return cmd.Wait()
}
