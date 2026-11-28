// Command periscope streams a screen from one device to another: `periscope send` on the device being
// shown, `periscope view` on the device watching it. See README.md.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/term"

	"github.com/crl-sdn-vpz/periscope/internal/clipboard"
	"github.com/crl-sdn-vpz/periscope/internal/config"
	"github.com/crl-sdn-vpz/periscope/internal/control"
	"github.com/crl-sdn-vpz/periscope/internal/menu"
	"github.com/crl-sdn-vpz/periscope/internal/paths"
	"github.com/crl-sdn-vpz/periscope/internal/proc"
	"github.com/crl-sdn-vpz/periscope/internal/sender"
	"github.com/crl-sdn-vpz/periscope/internal/ui"
	"github.com/crl-sdn-vpz/periscope/internal/viewer"
	"github.com/crl-sdn-vpz/periscope/internal/x11"
)

// version is set at build time: -ldflags "-X main.version=v0.3.0".
var version = "dev"

const repo = "crl-sdn-vpz/periscope"

const usage = `periscope %s - stream a screen between devices

On the device being shown:
  periscope send                  run the sender (foreground; Ctrl+C stops it)
  periscope send --detach         run it in the background
  periscope send start|stop|toggle|status

On the device watching:
  periscope view [mode]           start the viewer in the background (modes: overlay, split-left, split-right, full, pip)
  periscope menu                  interactive control: arrows + Enter, or one key per action
  periscope mode <mode|cycle>     change layout
  periscope screens               list monitors (the feed's is marked)
  periscope windows               each window and whether overlay fades it (and why not)
  periscope screen [n|next] [--default]   move the feed to monitor n; --default also saves it
  periscope peek                  toggle: fade your windows so the stream is readable
  periscope opacity [v|cycle|reset]
  periscope shot [--region] [--text] [--path|--no-clip]   full-res PNG -> clipboard; --region: drag a
                                  rectangle (or --region=WxH+X+Y); --text: its text instead (tesseract)
  periscope status                viewer and local sender state
  periscope stop                  stop the viewer and make faded windows solid again (also after a crash)
  periscope toggle                start the viewer if it is stopped, stop it if it runs (for hotkeys/launchers)
  periscope test                  start the viewer and play a local test pattern into it
  periscope pair                  print the one-line install command for the sending device
  periscope logs [view|mpv|send|ffmpeg] [-n N] [-f]   show (or follow) a log
  periscope bind-gnome [--send]   register GNOME hotkeys: viewer Super+Shift+V/S/A/R/T/P/M/O/N; --send: Super+Shift+B

Setup:
  periscope config init [--target-host H] [--port N] [--passphrase P]
  periscope config get <key> | set <key> <value>   e.g. set send.encoder nvenc
  periscope config show [--reveal] | path
  periscope uninstall [--yes] [--keep-config]   remove periscope from this computer
  periscope version

Config: $PERISCOPE_CONFIG or %s
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	args := os.Args[1:]
	// --pause (last): wait for Enter before exiting, for shortcuts that open a console window.
	pause := len(args) > 0 && args[len(args)-1] == "--pause"
	if pause {
		args = args[:len(args)-1]
		defer waitForEnter()
	}
	out, err := run(ctx, args)
	if out != "" {
		cmd, rest := "help", []string(nil)
		if len(args) > 0 {
			cmd, rest = args[0], args[1:]
		}
		fmt.Println(style(cmd, rest, out))
	}
	if err != nil {
		msg := "periscope: " + err.Error()
		if ui.Err {
			msg = ui.Fail(true, ui.Style(true, ui.Red, msg))
		}
		fmt.Fprintln(os.Stderr, msg)
		if pause {
			waitForEnter()
		}
		os.Exit(1)
	}
}

func waitForEnter() {
	if term.IsTerminal(int(os.Stdin.Fd())) {
		fmt.Print("\nPress Enter to close ")
		_, _ = bufio.NewReader(os.Stdin).ReadString('\n')
	}
}

func run(ctx context.Context, args []string) (string, error) {
	if len(args) == 0 {
		args = []string{"help"}
	}
	cmd, rest := args[0], args[1:]
	switch cmd {
	case "send":
		return cmdSend(ctx, rest)
	case "view", "start":
		return cmdView(ctx, rest)
	case "mode", "peek", "opacity":
		return callViewer(cmd, rest...)
	case "screens":
		return cmdScreens()
	case "windows":
		return callViewer("windows")
	case "screen":
		return cmdScreen(rest)
	case "shot", "snap":
		return cmdShot(rest)
	case "status":
		return cmdStatus(), nil
	case "stop":
		return cmdStop()
	case "toggle":
		return cmdToggle(ctx)
	case "test":
		return cmdTest(ctx)
	case "pair":
		return cmdPair()
	case "menu":
		return "", cmdMenu()
	case "config":
		return cmdConfig(rest)
	case "bind-gnome":
		return cmdBindGnome(rest)
	case "logs":
		return cmdLogs(ctx, rest)
	case "uninstall":
		return cmdUninstall(rest)
	case "version", "-v", "--version":
		return version, nil
	case "help", "-h", "--help":
		p, _ := configPath()
		return fmt.Sprintf(usage, version, p), nil
	}
	return "", fmt.Errorf("unknown command %q (periscope help)", cmd)
}

// ---- config -----------------------------------------------------------------------

func configPath() (string, error) {
	if p := os.Getenv("PERISCOPE_CONFIG"); p != "" {
		return p, nil
	}
	return config.Path()
}

func loadConfig() (config.Config, error) {
	p, err := configPath()
	if err != nil {
		return config.Config{}, err
	}
	return config.Load(p)
}

func cmdConfig(args []string) (string, error) {
	if len(args) == 0 {
		return "", errors.New("usage: periscope config init|get|set|show|path")
	}
	path, err := configPath()
	if err != nil {
		return "", err
	}
	switch args[0] {
	case "path":
		return path, nil
	case "init":
		fs := flag.NewFlagSet("config init", flag.ContinueOnError)
		host := fs.String("target-host", "", "LAN IP of the viewing device (sender side)")
		port := fs.Int("port", 0, "UDP port")
		pass := fs.String("passphrase", "", "shared passphrase (10-79 chars); generated if absent")
		if err := fs.Parse(args[1:]); err != nil {
			return "", err
		}
		c, err := config.Load(path)
		created := errors.Is(err, config.ErrNotFound)
		if err != nil && !created {
			return "", err
		}
		if created {
			if c.Passphrase, err = config.NewPassphrase(); err != nil {
				return "", err
			}
		}
		if *host != "" {
			c.Send.TargetHost = *host
		}
		if *port != 0 {
			c.Port = *port
		}
		if *pass != "" {
			c.Passphrase = *pass
		}
		if err := c.Validate(); err != nil {
			return "", err
		}
		if err := config.Save(path, c); err != nil {
			return "", err
		}
		if created {
			return "created " + path, nil
		}
		return "updated " + path, nil
	case "get":
		if len(args) != 2 {
			return "", errors.New("usage: periscope config get <key>")
		}
		c, err := config.Load(path)
		if err != nil {
			return "", err
		}
		return config.Get(c, args[1])
	case "set":
		if len(args) != 3 {
			return "", errors.New("usage: periscope config set <key> <value>")
		}
		c, err := config.Load(path)
		if err != nil {
			return "", err
		}
		if c, err = config.Set(c, args[1], args[2]); err != nil {
			return "", err
		}
		if err := config.Save(path, c); err != nil {
			return "", err
		}
		return fmt.Sprintf("%s = %s", args[1], args[2]), nil
	case "show":
		c, err := config.Load(path)
		if err != nil {
			return "", err
		}
		if len(args) < 2 || args[1] != "--reveal" {
			c.Passphrase = strings.Repeat("*", len(c.Passphrase))
		}
		return config.Format(c)
	}
	return "", fmt.Errorf("unknown config command %q", args[0])
}

// ---- viewer -----------------------------------------------------------------------

func socket(name string) (string, error) {
	dir, err := paths.StateDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, name), nil
}

func callViewer(cmd string, args ...string) (string, error) {
	sock, err := socket(viewer.SocketName)
	if err != nil {
		return "", err
	}
	out, err := control.Call(sock, control.Request{Cmd: cmd, Args: args}, 15*time.Second)
	if errors.Is(err, control.ErrNotRunning) {
		return "", errors.New("the viewer is not running (run: periscope view)")
	}
	return out, err
}

func cmdView(ctx context.Context, args []string) (string, error) {
	fs := flag.NewFlagSet("view", flag.ContinueOnError)
	foreground := fs.Bool("foreground", false, "run in this terminal instead of the background")
	if err := fs.Parse(args); err != nil {
		return "", err
	}
	mode := fs.Arg(0)
	if runtime.GOOS != "linux" {
		return "", fmt.Errorf("viewing on %s arrives in milestone 3; use a Linux viewer for now", runtime.GOOS)
	}
	c, err := loadConfig()
	if err != nil {
		return "", err
	}
	if err := c.ValidateView(); err != nil {
		return "", err
	}
	dir, err := paths.StateDir()
	if err != nil {
		return "", err
	}
	if *foreground {
		return "", viewer.Run(ctx, c, dir, mode)
	}
	if _, err := callViewer("status"); err == nil {
		if mode == "" {
			return "the viewer is already running", nil
		}
		return callViewer("mode", mode)
	}
	if mpvPath := c.View.Mpv; mpvPath != "" {
		if _, err := exec.LookPath(mpvPath); err != nil {
			return "", fmt.Errorf("%s not found: install mpv (with SRT support)", mpvPath)
		}
	}
	daemonArgs := []string{"view", "--foreground"}
	if mode != "" {
		daemonArgs = append(daemonArgs, mode)
	}
	if err := spawn(dir, "viewer", viewer.SocketName, daemonArgs); err != nil {
		return "", err
	}
	return fmt.Sprintf("listening on srt://0.0.0.0:%d (waiting for the sender)", c.Port), nil
}

// spawn starts this binary detached with args and waits until it answers on its control socket.
// The daemon's early output goes to <name>.start.log, which is shown if it fails to come up.
func spawn(dir, name, sockName string, args []string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	startLog := filepath.Join(dir, name+".start.log")
	f, err := os.OpenFile(startLog, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	cmd := exec.Command(exe, args...)
	cmd.Stdout, cmd.Stderr = f, f
	proc.Detach(cmd)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start %s: %w", name, err)
	}
	exited := make(chan struct{})
	go func() { _ = cmd.Wait(); close(exited) }()
	sock := filepath.Join(dir, sockName)
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); {
		if _, err := control.Call(sock, control.Request{Cmd: "status"}, 5*time.Second); err == nil {
			return nil
		}
		select {
		case <-exited:
			b, _ := os.ReadFile(startLog)
			return fmt.Errorf("the %s exited: %s", name, strings.TrimSpace(string(b)))
		case <-time.After(100 * time.Millisecond):
		}
	}
	return fmt.Errorf("the %s did not come up within 30 s (the first start after installing can be slow; see %s)", name, startLog)
}

func cmdLogs(ctx context.Context, args []string) (string, error) {
	fs := flag.NewFlagSet("logs", flag.ContinueOnError)
	n := fs.Int("n", 40, "lines to show")
	follow := fs.Bool("f", false, "keep printing new lines (Ctrl+C stops)")
	which := "view"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		which, args = args[0], args[1:]
	}
	if err := fs.Parse(args); err != nil {
		return "", err
	}
	files := map[string]string{"view": "viewer.log", "mpv": "mpv.log", "send": "sender.log", "ffmpeg": "ffmpeg.log"}
	name, ok := files[which]
	if !ok {
		return "", fmt.Errorf("unknown log %q (view, mpv, send, ffmpeg)", which)
	}
	dir, err := paths.StateDir()
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, name)
	b, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("no %s log yet (%s)", which, path)
	}
	lines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	lines = lines[max(0, len(lines)-*n):]
	fmt.Println(ui.Style(ui.Out, ui.Dim, "── "+path+" ──"))
	for _, l := range lines {
		fmt.Println(colorLogLine(l))
	}
	if !*follow {
		return "", nil
	}
	offset := int64(len(b))
	for {
		select {
		case <-ctx.Done():
			return "", nil
		case <-time.After(500 * time.Millisecond):
		}
		f, err := os.Open(path)
		if err != nil {
			continue
		}
		st, _ := f.Stat()
		if st.Size() < offset { // rotated
			offset = 0
		}
		buf := make([]byte, st.Size()-offset)
		_, _ = f.ReadAt(buf, offset)
		_ = f.Close()
		offset = st.Size()
		for _, l := range strings.Split(strings.TrimRight(string(buf), "\n"), "\n") {
			if l != "" {
				fmt.Println(colorLogLine(l))
			}
		}
	}
}

func cmdStop() (string, error) {
	out, err := callViewer("stop")
	if err == nil {
		// Return only once the viewer has exited, so a start right after (toggle, menu) can't race it.
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
			if _, serr := callViewer("status"); serr != nil {
				// A last sweep from here, after the viewer is gone: nothing can fade a window anymore,
				// so stop always ends with every window solid (the viewer already restored them).
				c, cerr := loadConfig()
				if x11.Available() == nil && (cerr == nil || errors.Is(cerr, config.ErrNotFound)) {
					if _, rerr := viewer.RestoreWindows(c.View); rerr != nil {
						return out, fmt.Errorf("viewer stopped, but restoring windows failed: %w", rerr)
					}
				}
				return out, nil
			}
		}
		return out, errors.New("the viewer did not exit within 5 s")
	}
	if !strings.Contains(err.Error(), "not running") {
		return out, err
	}
	// No viewer: still clean up windows a crashed or killed viewer may have left translucent
	// (only where periscope can control windows: not on Windows, Wayland or without a display).
	if x11.Available() != nil {
		return "the viewer is not running", nil
	}
	c, cerr := loadConfig()
	if cerr != nil && !errors.Is(cerr, config.ErrNotFound) {
		return "", cerr
	}
	n, rerr := viewer.RestoreWindows(c.View)
	switch {
	case rerr != nil:
		return "", fmt.Errorf("the viewer is not running; restoring windows failed: %w", rerr)
	case n > 0:
		return fmt.Sprintf("the viewer was not running; %d window(s) back to solid", n), nil
	}
	return "the viewer is not running", nil
}

func cmdToggle(ctx context.Context) (string, error) {
	var out, title string
	var err error
	if _, serr := callViewer("status"); serr == nil {
		out, err = cmdStop()
		title = "periscope viewer stopped"
	} else {
		out, err = cmdView(ctx, nil)
		title = "periscope viewer started"
	}
	if err != nil {
		notify("periscope", err.Error())
		return out, err
	}
	notify(title, out)
	return out, nil
}

func cmdScreens() (string, error) {
	ms, err := x11.Monitors()
	if err != nil {
		return "", fmt.Errorf("list monitors (needs X11 and xrandr): %w", err)
	}
	feed := -1
	if out, err := callViewer("screen", "index"); err == nil {
		feed, _ = strconv.Atoi(out)
	}
	var b strings.Builder
	for _, m := range ms {
		b.WriteString("  " + m.String())
		if m.Index == feed {
			b.WriteString("   <- feed")
		}
		b.WriteString("\n")
	}
	b.WriteString("Move the feed: periscope screen <n|next>   (add --default to keep it there next time)")
	return b.String(), nil
}

func cmdScreen(args []string) (string, error) {
	target, save := "", false
	for _, a := range args {
		switch {
		case a == "--default":
			save = true
		case target == "":
			target = a
		default:
			return "", errors.New("usage: periscope screen [n|next] [--default]")
		}
	}
	out, err := callViewer("screen", target)
	running := err == nil
	if err != nil && !(save && strings.Contains(err.Error(), "not running")) {
		return "", err
	}
	if !save {
		return out, nil
	}
	n := target
	if running {
		if n, err = callViewer("screen", "index"); err != nil {
			return out, err
		}
	} else if _, err := strconv.Atoi(n); err != nil {
		return "", errors.New("the viewer is not running: give a monitor number to save (periscope screens)")
	}
	if _, err := cmdConfig([]string{"set", "view.screen", n}); err != nil {
		return out, err
	}
	return strings.TrimSpace(out + "\nmonitor " + n + " saved as the default"), nil
}

const shotUsage = "usage: periscope shot [--region | --region=WxH+X+Y] [--text] [--path | --no-clip]"

func cmdShot(args []string) (string, error) {
	copyWhat, region, text := "image", "", false
	for _, a := range args {
		switch {
		case a == "--path":
			copyWhat = "path"
		case a == "--no-clip":
			copyWhat = "none"
		case a == "--text":
			text = true
		case a == "--region":
			sel, err := selectRegion()
			if err != nil {
				return "", err
			}
			region = sel
		case strings.HasPrefix(a, "--region="):
			var w, h, x, y int
			if _, err := fmt.Sscanf(strings.TrimPrefix(a, "--region="), "%dx%d+%d+%d", &w, &h, &x, &y); err != nil {
				return "", errors.New(shotUsage)
			}
			region = fmt.Sprintf("%d,%d,%d,%d", x, y, w, h)
		default:
			return "", errors.New(shotUsage)
		}
	}
	path, err := callViewer("shot", region)
	if err != nil {
		return "", err
	}
	if text {
		return shotText(path, copyWhat != "none")
	}
	switch copyWhat {
	case "image":
		err = clipboard.CopyPNG(path)
	case "path":
		err = clipboard.CopyText(path)
	}
	if err != nil {
		return path, fmt.Errorf("saved, but not copied: %w", err)
	}
	notify("periscope screenshot", filepath.Base(path)+" ("+copyWhat+" copied)")
	return path, nil
}

// selectRegion lets the user drag a rectangle on screen (slop, X11) and returns it as "x,y,w,h".
func selectRegion() (string, error) {
	if os.Getenv("XDG_SESSION_TYPE") == "wayland" {
		return "", errors.New("region screenshots need an X11 session for now")
	}
	if _, err := exec.LookPath("slop"); err != nil {
		return "", errors.New("selecting a region needs slop: sudo apt install slop (or your distro's package)")
	}
	out, err := exec.Command("slop", "--format=%x,%y,%w,%h", "--highlight", "--color=0.27,0.89,0.82,0.25").Output()
	if err != nil {
		return "", errors.New("no region selected")
	}
	return strings.TrimSpace(string(out)), nil
}

// shotText reads the text in a screenshot with tesseract and (unless copy is false) puts it on the
// clipboard. It returns the text itself.
func shotText(path string, copy bool) (string, error) {
	if _, err := exec.LookPath("tesseract"); err != nil {
		return "", errors.New("reading text needs tesseract: sudo apt install tesseract-ocr (or your distro's package)")
	}
	c, err := loadConfig()
	if err != nil && !errors.Is(err, config.ErrNotFound) {
		return "", err
	}
	out, err := exec.Command("tesseract", path, "-", "-l", c.View.OcrLang).Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return "", fmt.Errorf("tesseract (%s): %s", c.View.OcrLang, strings.TrimSpace(string(ee.Stderr)))
		}
		return "", fmt.Errorf("tesseract: %w", err)
	}
	text := strings.TrimSpace(string(out))
	if text == "" {
		return "", errors.New("no text found (try a region around the text: periscope shot --region --text)")
	}
	if copy {
		if err := clipboard.CopyText(text); err != nil {
			return text, fmt.Errorf("read, but not copied: %w", err)
		}
		notify("periscope text", fmt.Sprintf("%d characters copied", len([]rune(text))))
	}
	return text, nil
}

// notify shows a desktop notification when notify-send exists (best effort: the result is also printed).
func notify(title, body string) {
	if _, err := exec.LookPath("notify-send"); err == nil {
		_ = exec.Command("notify-send", "-a", "periscope", "-i", "periscope", "-t", "1500", title, body).Run()
	}
}

func cmdStatus() string {
	var parts []string
	if out, err := callViewer("status"); err == nil {
		parts = append(parts, out)
	} else if errors.Is(err, control.ErrNotRunning) || strings.Contains(err.Error(), "not running") {
		parts = append(parts, "viewer : stopped")
	} else {
		parts = append(parts, "viewer : "+err.Error())
	}
	if out, err := callSender("status"); err == nil {
		parts = append(parts, out)
	}
	return strings.Join(parts, "\n")
}

// ---- sender -----------------------------------------------------------------------

func callSender(cmd string) (string, error) {
	sock, err := socket(sender.SocketName)
	if err != nil {
		return "", err
	}
	out, err := control.Call(sock, control.Request{Cmd: cmd}, 5*time.Second)
	if errors.Is(err, control.ErrNotRunning) {
		return "", errors.New("the sender is not running")
	}
	return out, err
}

func cmdSend(ctx context.Context, args []string) (string, error) {
	if len(args) > 0 {
		switch args[0] {
		case "status":
			return callSender(args[0])
		case "stop":
			return stopSender()
		case "start":
			args = append([]string{"--detach"}, args[1:]...)
		case "toggle": // one launcher/hotkey for both directions; they have no terminal: notify
			if _, err := callSender("status"); err == nil {
				out, err := stopSender()
				notifyResult("periscope sender stopped", out, err)
				return out, err
			}
			out, err := cmdSend(ctx, append([]string{"--detach"}, args[1:]...))
			notifyResult("periscope sender started", out, err)
			return out, err
		}
	}
	fs := flag.NewFlagSet("send", flag.ContinueOnError)
	detach := fs.Bool("detach", false, "run in the background")
	if err := fs.Parse(args); err != nil {
		return "", err
	}
	c, err := loadConfig()
	if err != nil {
		return "", err
	}
	if err := c.ValidateSend(); err != nil {
		return "", err
	}
	dir, err := paths.StateDir()
	if err != nil {
		return "", err
	}
	if *detach {
		if err := spawn(dir, "sender", sender.SocketName, []string{"send"}); err != nil {
			return "", err
		}
		return fmt.Sprintf("sender running in the background, streaming to %s:%d (periscope send status)", c.Send.TargetHost, c.Port), nil
	}
	return "", sender.Run(ctx, c, dir, os.Stderr)
}

// stopSender asks the sender to stop and returns once its process has exited, so its log files
// are closed (Windows can't delete or replace open files: uninstall and updates rely on this).
func stopSender() (string, error) {
	pidOut, _ := callSender("pid")
	out, err := callSender("stop")
	if err != nil {
		return out, err
	}
	if pid, perr := strconv.Atoi(strings.TrimSpace(pidOut)); perr == nil && !proc.WaitExit(pid, 10*time.Second) {
		return out, errors.New("the sender did not exit within 10 s")
	}
	return "sender stopped", nil
}

func cmdTest(ctx context.Context) (string, error) {
	if _, err := callViewer("status"); err != nil {
		out, err := cmdView(ctx, nil)
		if err != nil {
			return "", err
		}
		fmt.Println(out)
	}
	c, err := loadConfig()
	if err != nil {
		return "", err
	}
	c.Send.TargetHost, c.Send.Capture = "127.0.0.1", "test"
	dir, err := paths.StateDir()
	if err != nil {
		return "", err
	}
	fmt.Println("sending a 2560x1440 test pattern to the local viewer (Ctrl+C stops it)")
	return "", sender.Run(ctx, c, dir, io.Discard)
}

// ---- pairing ----------------------------------------------------------------------

var pairSafe = regexp.MustCompile(`^[A-Za-z0-9._~@+=:,-]+$`)

// lanIP returns the address this machine uses to reach the network (no packet is sent).
func lanIP() string {
	c, err := net.Dial("udp", "192.0.2.1:9")
	if err != nil {
		return "<this-machine-LAN-IP>"
	}
	defer c.Close()
	return c.LocalAddr().(*net.UDPAddr).IP.String()
}

func cmdPair() (string, error) {
	c, err := loadConfig()
	if err != nil {
		return "", err
	}
	if err := c.Validate(); err != nil {
		return "", err
	}
	// The commands are pasted into PowerShell, cmd or bash: only characters no shell interprets.
	if !pairSafe.MatchString(c.Passphrase) {
		return "", errors.New("the passphrase has characters a shell could interpret ($ ` ' \" % spaces...): " +
			"set one with letters and digits on both computers: periscope config set passphrase <new>")
	}
	ip := lanIP()
	base := "https://raw.githubusercontent.com/" + repo + "/main/install"
	return fmt.Sprintf(`To stream another device to this one, run one command on that device. It installs periscope
and ffmpeg, writes the config and starts sending here (%s:%d).

Windows (PowerShell or a command prompt):
  powershell -NoProfile -ExecutionPolicy Bypass -Command "& ([scriptblock]::Create((irm %s/install.ps1))) -Role send -TargetHost %s -Port %d -Passphrase '%s'"

Linux, X11 session (terminal):
  curl -fsSL %s/install.sh | bash -s -- --role send --target-host %s --port %d --passphrase '%s'

Show this again with:  periscope pair`, ip, c.Port, base, ip, c.Port, c.Passphrase, base, ip, c.Port, c.Passphrase), nil
}

// ---- menu -------------------------------------------------------------------------

func cmdMenu() error {
	act := func(cmd string, args ...string) func() (string, error) {
		return func() (string, error) { return callViewer(cmd, args...) }
	}
	shot := func(args ...string) func() (string, error) { return func() (string, error) { return cmdShot(args) } }
	items := []menu.Item{
		{Key: 'v', Section: "viewer", Label: "Start viewer", Run: func() (string, error) { return cmdView(context.Background(), nil) }},
		{Key: 'x', Section: "viewer", Label: "Stop viewer", Run: cmdStop},
		{Key: 'w', Section: "viewer", Label: "Pair a sending device", Run: cmdPair},
		{Key: 'o', Section: "layout", Label: "Overlay", Run: act("mode", "overlay")},
		{Key: 'l', Section: "layout", Label: "Split left", Run: act("mode", "split-left")},
		{Key: 'r', Section: "layout", Label: "Split right", Run: act("mode", "split-right")},
		{Key: 'f', Section: "layout", Label: "Full screen", Run: act("mode", "full")},
		{Key: 'i', Section: "layout", Label: "Picture-in-picture", Run: act("mode", "pip")},
		{Key: 'n', Section: "monitor", Label: "Feed to next monitor", Run: act("screen", "next")},
		{Key: 'd', Section: "monitor", Label: "Keep it there by default", Run: func() (string, error) { return cmdScreen([]string{"--default"}) }},
		{Key: 'p', Section: "overlay", Label: "Peek (fade / restore)", Run: act("peek")},
		{Key: 'c', Section: "overlay", Label: "Next opacity step", Run: act("opacity", "cycle")},
		{Key: '0', Section: "overlay", Label: "Opacity back to 1", Run: act("opacity", "reset")},
		{Key: 's', Section: "capture", Label: "Screenshot → clipboard", Run: shot()},
		{Key: 'a', Section: "capture", Label: "Screenshot → copy path", Run: shot("--path")},
		{Key: 'g', Section: "capture", Label: "Region → clipboard", Run: shot("--region")},
		{Key: 't', Section: "capture", Label: "Text of a region → clipboard", Run: shot("--region", "--text")},
	}
	// A computer configured to send (Linux → Linux, or both roles) also gets its sender here.
	if c, err := loadConfig(); err == nil && c.Send.TargetHost != "" {
		items = append(items, menu.Item{Key: 'b', Section: "sender", Label: "Start or stop sending",
			Run: func() (string, error) { return cmdSend(context.Background(), []string{"toggle"}) }})
	}
	status := func() string { return ui.Status(ui.Out, cmdStatus()) }
	return menu.Run("periscope "+version, "viewer · see another screen through your windows", items, status, 2*time.Second)
}

// ---- GNOME hotkeys ----------------------------------------------------------------

// notifyResult shows a desktop notification for an action started without a terminal.
func notifyResult(title, out string, err error) {
	if err != nil {
		notify("periscope", err.Error())
		return
	}
	notify(title, out)
}

func cmdBindGnome(args []string) (string, error) {
	if _, err := exec.LookPath("gsettings"); err != nil {
		return "", errors.New("gsettings not found (not GNOME?)")
	}
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	const schema = "org.gnome.settings-daemon.plugins.media-keys"
	const base = "/org/gnome/settings-daemon/plugins/media-keys/custom-keybindings"
	binds := []struct{ id, name, args, key string }{
		{"periscope-toggle", "periscope: start or stop the viewer", "toggle", "<Super><Shift>v"},
		{"periscope-shot", "periscope: screenshot to clipboard", "shot", "<Super><Shift>s"},
		{"periscope-shotpath", "periscope: screenshot, copy path", "shot --path", "<Super><Shift>a"},
		{"periscope-peek", "periscope: peek (fade my windows)", "peek", "<Super><Shift>p"},
		{"periscope-mode", "periscope: cycle layout", "mode cycle", "<Super><Shift>m"},
		{"periscope-opacity", "periscope: cycle overlay opacity", "opacity cycle", "<Super><Shift>o"},
		{"periscope-screen", "periscope: feed to next monitor", "screen next", "<Super><Shift>n"},
		{"periscope-region", "periscope: screenshot of a region", "shot --region", "<Super><Shift>r"},
		{"periscope-text", "periscope: text of a region to clipboard", "shot --region --text", "<Super><Shift>t"},
	}
	if len(args) > 0 && args[0] == "--send" { // a sending computer: just start/stop
		binds = binds[:0]
		binds = append(binds, struct{ id, name, args, key string }{
			"periscope-send-toggle", "periscope: start or stop the sender", "send toggle", "<Super><Shift>b"})
	}
	cur, err := exec.Command("gsettings", "get", schema, "custom-keybindings").Output()
	if err != nil {
		return "", fmt.Errorf("read GNOME keybindings: %w", err)
	}
	list := strings.TrimSpace(string(cur))
	if list == "@as []" {
		list = "[]"
	}
	var out strings.Builder
	for _, b := range binds {
		path := base + "/" + b.id + "/"
		if !strings.Contains(list, "'"+path+"'") {
			if list == "[]" {
				list = "['" + path + "']"
			} else {
				list = strings.TrimSuffix(list, "]") + ", '" + path + "']"
			}
		}
		for _, kv := range [][2]string{{"name", b.name}, {"command", exe + " " + b.args}, {"binding", b.key}} {
			if err := exec.Command("gsettings", "set", schema+".custom-keybinding:"+path, kv[0], kv[1]).Run(); err != nil {
				return out.String(), fmt.Errorf("set %s %s: %w", b.id, kv[0], err)
			}
		}
		fmt.Fprintf(&out, "  %-22s %s\n", b.key, b.name)
	}
	if err := exec.Command("gsettings", "set", schema, "custom-keybindings", list).Run(); err != nil {
		return out.String(), fmt.Errorf("save GNOME keybindings: %w", err)
	}
	return out.String() + "GNOME shortcuts registered", nil
}
