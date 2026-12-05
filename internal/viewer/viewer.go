// Package viewer runs `periscope view`: mpv as an SRT listener, layout modes, overlay opacity for the
// user's own windows (X11 or Windows), full-resolution frame capture, and a control socket for all of it.
package viewer

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/crl-sdn-vpz/periscope/internal/config"
	"github.com/crl-sdn-vpz/periscope/internal/control"
	"github.com/crl-sdn-vpz/periscope/internal/desk"
	"github.com/crl-sdn-vpz/periscope/internal/logfile"
	"github.com/crl-sdn-vpz/periscope/internal/mpv"
	"github.com/crl-sdn-vpz/periscope/internal/redact"
	"github.com/crl-sdn-vpz/periscope/internal/srt"
	"github.com/crl-sdn-vpz/periscope/internal/supervise"
	"image"
)

// SocketName is the viewer's control socket inside the state dir.
const SocketName = "view.sock"

type viewer struct {
	cfg     config.View
	port    int
	mpv     *mpv.Client
	log     *log.Logger
	deskErr error // why window control is unavailable (desk.Available); nil when it works

	include, exclude *regexp.Regexp

	mu        sync.Mutex // guards the fields below and serializes window changes
	mode      string
	pipCorner string  // where picture-in-picture sits; `mode pip` again moves it
	screen    int     // feed monitor, as numbered by `periscope screens`
	opacity   float64 // overlay opacity for windows on the feed's monitor (1 = not faded)
	peekFrom  float64 // opacity to restore when peek ends; negative when not peeking
	faded     map[uint32]float64
	infos     map[uint32]desk.Info
	mpvID     uint32
	cancel    context.CancelFunc

	monMu    sync.Mutex // the monitor layout, cached: xrandr is a process per call
	monitors []desk.Monitor
	monAt    time.Time
}

// Run listens for the sender and serves control requests until ctx is done or "stop" arrives.
func Run(ctx context.Context, c config.Config, stateDir, mode string) error {
	if err := c.ValidateView(); err != nil {
		return err
	}
	if mode == "" {
		mode = c.View.DefaultMode
	}
	if !slices.Contains(config.Modes, mode) {
		return fmt.Errorf("unknown mode %q (%s)", mode, strings.Join(config.Modes, " | "))
	}
	ln, err := control.Listen(filepath.Join(stateDir, SocketName))
	if errors.Is(err, control.ErrRunning) {
		return errors.New("the viewer is already running")
	}
	if err != nil {
		return err
	}
	lf, err := logfile.Open(filepath.Join(stateDir, "viewer.log"), 1<<20)
	if err != nil {
		return err
	}
	defer lf.Close()

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	mpvPath, err := ResolveMpv(c.View.Mpv)
	if err != nil {
		return err
	}
	secrets := redact.New(c.Passphrase, srt.Escape(c.Passphrase))
	ipc, err := mpv.IPCPath(stateDir)
	if err != nil {
		return err
	}
	v := &viewer{
		cfg:       c.View,
		port:      c.Port,
		mpv:       &mpv.Client{Socket: ipc},
		log:       log.New(secrets.Writer(lf), "", log.LstdFlags), // it quotes mpv's output
		deskErr:   desk.Available(),
		include:   regexp.MustCompile(c.View.OverlayInclude), // validated by ValidateView
		exclude:   regexp.MustCompile(c.View.OverlayExclude),
		mode:      mode,
		screen:    c.View.Screen,
		pipCorner: c.View.PipCorner,
		opacity:   1,
		faded:     map[uint32]float64{},
		infos:     map[uint32]desk.Info{},
		peekFrom:  -1,
		cancel:    cancel,
	}
	if v.deskErr != nil {
		v.log.Printf("window control off: %v", v.deskErr)
	} else {
		v.log.Printf("window control: %s", desk.Backend())
	}

	inputConf := filepath.Join(stateDir, "input.conf")
	if err := os.WriteFile(inputConf, []byte(mpv.InputConf), 0o600); err != nil {
		return fmt.Errorf("write mpv input.conf: %w", err)
	}
	_ = os.Remove(v.mpv.Socket)
	secretConf := filepath.Join(stateDir, "mpv-secret.conf")
	if err := os.WriteFile(secretConf, []byte(mpv.SecretConf(c.Passphrase)), 0o600); err != nil {
		return fmt.Errorf("write mpv options: %w", err)
	}
	defer os.Remove(secretConf)
	mpvLog, err := logfile.Open(filepath.Join(stateDir, "mpv.log"), 1<<20)
	if err != nil {
		return err
	}
	defer mpvLog.Close()
	url := srt.Base("listener", "0.0.0.0", c.Port, c.LatencyMs)
	args := mpv.Args(url, v.mpv.Socket, inputConf, secretConf, c.View.Screen)
	if v.deskErr == nil && desk.Backend() == "gnome" {
		// A Wayland client picks its own size when the compositor proposes one; with this on, mpv
		// shrinks a split or pip window to the video's aspect. The video stays letterboxed inside.
		args = append(args, "--keepaspect-window=no")
	}
	supErr := make(chan error, 1)
	go func() {
		supErr <- supervise.Run(ctx, supervise.Options{
			Name: "mpv",
			Command: func(ctx context.Context) *exec.Cmd {
				cmd := exec.CommandContext(ctx, mpvPath, args...)
				if v.deskErr == nil && desk.Backend() == "x11" {
					// Window control is X11: mpv's window must be an X11 one. With both displays around
					// (WSLg, nested sessions) mpv would pick Wayland and escape our control. Unsetting
					// isn't enough (libwayland then tries "wayland-0"): a name that doesn't exist makes
					// mpv's Wayland attempt fail, and it falls back to its own choice of X11 output.
					cmd.Env = append(withoutEnv(os.Environ(), "WAYLAND_DISPLAY"), "WAYLAND_DISPLAY="+noWayland)
				}
				return cmd
			},
			Stderr:     secrets.Writer(mpvLog),
			Log:        v.log,
			MinBackoff: time.Second, MaxBackoff: time.Second,
		})
		cancel()
	}()
	// 30 s: mpv's first start after installing packages can rebuild its font cache.
	if err := waitForSocket(ctx, v.mpv.Socket, 30*time.Second); err != nil {
		cancel()
		if serr := <-supErr; serr != nil {
			return fmt.Errorf("start mpv: %w", serr)
		}
		return err
	}
	v.log.Printf("listening on srt://0.0.0.0:%d", c.Port)

	if v.deskErr == nil {
		// New windows show up through the client list; windows dragged between monitors only
		// through the periodic pass. Client-list events only wake the loop (a burst, like an app
		// opening several windows, collapses into one pass).
		wake := make(chan struct{}, 1)
		go func() {
			notify := func() {
				select {
				case wake <- struct{}{}:
				default:
				}
			}
			if err := desk.WatchClientList(ctx, notify); err != nil && ctx.Err() == nil {
				v.log.Printf("window watcher stopped: %v", err)
			}
		}()
		go func() {
			t := time.NewTicker(time.Second)
			defer t.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-t.C:
				case <-wake:
				}
				v.reconcile()
			}
		}()
	}
	if _, err := v.setMode(mode); err != nil {
		v.log.Printf("initial mode %s: %v", mode, err)
	}

	control.Serve(ctx, ln, v.handle)
	if v.deskErr == nil {
		v.mu.Lock()
		if _, err := v.applyOpacity(1); err != nil {
			v.log.Printf("restore opacity: %v", err)
		}
		v.mu.Unlock()
	}
	_ = os.Remove(v.mpv.Socket)
	v.log.Print("viewer stopped")
	if err := <-supErr; err != nil {
		return fmt.Errorf("mpv: %w", err)
	}
	return nil
}

// ResolveMpv finds mpv: the configured name or path, then (Windows) where winget and scoop put it.
func ResolveMpv(configured string) (string, error) {
	if p, err := exec.LookPath(configured); err == nil {
		return p, nil
	}
	if runtime.GOOS == "windows" {
		local := os.Getenv("LOCALAPPDATA")
		candidates := []string{
			filepath.Join(local, "Microsoft", "WinGet", "Links", "mpv.exe"),
			filepath.Join(os.Getenv("USERPROFILE"), "scoop", "shims", "mpv.exe"),
			filepath.Join(os.Getenv("ProgramFiles"), "mpv", "mpv.exe"),
			filepath.Join(local, "Programs", "mpv", "mpv.exe"),
		}
		// winget can install without a Links shim; then mpv.exe sits in its package dir.
		matches, _ := filepath.Glob(filepath.Join(local, "Microsoft", "WinGet", "Packages", "shinchiro.mpv*", "mpv.exe"))
		for _, c := range append(candidates, matches...) {
			if st, err := os.Stat(c); err == nil && !st.IsDir() {
				return c, nil
			}
		}
		return "", fmt.Errorf("mpv not found (%q): install it with: winget install shinchiro.mpv, or set view.mpv in the config", configured)
	}
	return "", fmt.Errorf("mpv not found (%q): install mpv with SRT support, or set view.mpv in the config", configured)
}

// noWayland is a Wayland display name that never exists (see where mpv is started).
const noWayland = "periscope-x11-only"

// withoutEnv returns env minus the variable name.
func withoutEnv(env []string, name string) []string {
	out := env[:0:0]
	for _, kv := range env {
		if !strings.HasPrefix(kv, name+"=") {
			out = append(out, kv)
		}
	}
	return out
}

func waitForSocket(ctx context.Context, path string, limit time.Duration) error {
	deadline := time.Now().Add(limit)
	for time.Now().Before(deadline) {
		if c, err := mpv.Dial(path, time.Second); err == nil {
			_ = c.Close()
			return nil
		}
		select {
		case <-ctx.Done():
			return errors.New("viewer stopped while waiting for mpv")
		case <-time.After(100 * time.Millisecond):
		}
	}
	return fmt.Errorf("mpv did not open its IPC server within %s", limit)
}

func (v *viewer) handle(_ context.Context, r control.Request) (string, error) {
	arg := ""
	if len(r.Args) > 0 {
		arg = r.Args[0]
	}
	switch r.Cmd {
	case "status":
		return v.status(), nil
	case "mode":
		if arg == "cycle" {
			return v.cycleMode()
		}
		return v.setMode(arg)
	case "peek":
		return v.peek()
	case "windows":
		return v.windowsReport()
	case "screen":
		if arg == "index" { // the monitor number, for `periscope screen --default`
			v.mu.Lock()
			defer v.mu.Unlock()
			return fmt.Sprint(v.screen), nil
		}
		return v.setScreen(arg)
	case "opacity":
		return v.setOpacityCmd(arg)
	case "shot": // optional arg: a screen rectangle "x,y,w,h" to crop to (region screenshot)
		return v.shot(arg)
	case "stop":
		// Restore the windows before answering, so `periscope stop` returns with everything solid.
		msg := "viewer stopped"
		if v.deskErr == nil {
			v.mu.Lock()
			n := len(v.faded)
			if _, err := v.applyOpacity(1); err != nil {
				msg += fmt.Sprintf(" (restoring windows failed: %v; run periscope stop again)", err)
			} else if n > 0 {
				msg += fmt.Sprintf(", %d window(s) back to solid", n)
			}
			v.mu.Unlock()
		}
		go func() { time.Sleep(50 * time.Millisecond); v.cancel() }()
		return msg, nil
	}
	return "", fmt.Errorf("unknown viewer command %q", r.Cmd)
}

func (v *viewer) status() string {
	v.mu.Lock()
	mode, opacity, peeking := v.mode, v.opacity, v.peekFrom >= 0
	v.mu.Unlock()
	var b strings.Builder
	fmt.Fprintf(&b, "viewer : running (mode: %s)\n", mode)
	fmt.Fprintf(&b, "screen : %s\n", v.screenLabel())
	var w, h int
	var fps float64
	// Ask for the rest only after width answers, so a hung mpv costs one timeout, not three.
	switch err := v.mpv.Get("width", &w); {
	case errors.Is(err, mpv.ErrUnavailable):
		fmt.Fprintf(&b, "stream : waiting for the sender on port %d\n", v.port)
	case err != nil:
		fmt.Fprintf(&b, "stream : mpv not answering (%v)\n", err)
	default:
		_ = v.mpv.Get("height", &h)
		// MPEG-TS often has no container rate; mpv's measured decode rate fills in.
		if v.mpv.Get("container-fps", &fps) != nil || fps == 0 {
			_ = v.mpv.Get("estimated-vf-fps", &fps)
		}
		fmt.Fprintf(&b, "stream : receiving %dx%d", w, h)
		if fps > 0 {
			fmt.Fprintf(&b, " @ %.0f fps", fps)
		}
		b.WriteString("\n")
	}
	fmt.Fprintf(&b, "opacity: %.2f", opacity)
	if peeking {
		b.WriteString(" (peeking)")
	}
	if v.deskErr != nil {
		fmt.Fprintf(&b, " (window control off: %v)", v.deskErr)
	}
	fmt.Fprintf(&b, "\nshots  : %s", v.cfg.ShotDir)
	return b.String()
}

// ---- screenshots ------------------------------------------------------------------

// shot saves the current decoded frame at source resolution and returns its path. With region (a
// rectangle on screen, "x,y,w,h"), it keeps only the part of the frame shown under that rectangle.
func (v *viewer) shot(region string) (string, error) {
	var sel desk.Rect
	if region != "" {
		if _, err := fmt.Sscanf(region, "%d,%d,%d,%d", &sel.X, &sel.Y, &sel.W, &sel.H); err != nil || sel.W <= 0 || sel.H <= 0 {
			return "", fmt.Errorf("region %q must be x,y,w,h", region)
		}
		if v.deskErr != nil {
			return "", fmt.Errorf("region screenshots need window control: %w", v.deskErr)
		}
	}
	var w int
	if err := v.mpv.Get("width", &w); err != nil {
		return "", errors.New("no video from the sender yet")
	}
	if err := os.MkdirAll(v.cfg.ShotDir, 0o700); err != nil { // new dirs are private; existing ones are left as they are
		return "", fmt.Errorf("create shot dir: %w", err)
	}
	path := filepath.Join(v.cfg.ShotDir, "periscope-"+time.Now().Format("20060102-150405.000")+".png")
	var crop image.Rectangle
	if region != "" { // map the selection now, while the window shows the frame being captured
		var err error
		if crop, err = v.regionToSource(sel); err != nil {
			return "", err
		}
	}
	if _, err := v.mpv.Command("screenshot-to-file", path, "video"); err != nil {
		return "", fmt.Errorf("screenshot: %w", err)
	}
	for i := 0; i < 40; i++ {
		if st, err := os.Stat(path); err == nil && st.Size() > 0 {
			_ = os.Chmod(path, 0o600) // a picture of someone's screen: for this user only
			if region != "" {
				if err := cropPNG(path, crop); err != nil {
					return "", err
				}
			}
			latest := filepath.Join(v.cfg.ShotDir, "latest.png")
			_ = os.Remove(latest)
			// A symlink needs a privilege on Windows: a hard link names the same file there.
			if err := os.Symlink(path, latest); err != nil {
				if lerr := os.Link(path, latest); lerr != nil {
					v.log.Printf("latest.png: %v", errors.Join(err, lerr))
				}
			}
			return path, nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return "", errors.New("screenshot was not written (see mpv.log)")
}
