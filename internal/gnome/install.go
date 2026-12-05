package gnome

import (
	"bytes"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

//go:embed extension/metadata.json extension/extension.js
var files embed.FS

// Dir is where the extension lives for this user ($XDG_DATA_HOME/gnome-shell/extensions/<uuid>).
func Dir() (string, error) {
	data := os.Getenv("XDG_DATA_HOME")
	if data == "" || !filepath.IsAbs(data) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		data = filepath.Join(home, ".local", "share")
	}
	dir := filepath.Join(data, "gnome-shell", "extensions", UUID)
	if !filepath.IsAbs(dir) {
		return "", fmt.Errorf("extension dir %q is not absolute", dir)
	}
	return dir, nil
}

// State is what `periscope extension status` reports.
type State struct {
	Dir               string
	Installed         bool // the files are there
	Current           bool // and match this periscope's copy
	Enabled           bool // in org.gnome.shell enabled-extensions
	UserExtensionsOff bool // org.gnome.shell disable-user-extensions
	Running           bool // GNOME Shell answers on the interface
	API               int  // the running extension's interface version
}

// Status inspects the extension without changing anything.
func Status() State {
	var st State
	st.Dir, _ = Dir()
	if st.Dir != "" {
		if _, err := os.Stat(filepath.Join(st.Dir, "metadata.json")); err == nil {
			st.Installed = true
			st.Current = sameFiles(st.Dir)
		}
	}
	if list, err := gsettingsList("enabled-extensions"); err == nil {
		st.Enabled = contains(list, UUID)
	}
	if out, err := exec.Command("gsettings", "get", "org.gnome.shell", "disable-user-extensions").Output(); err == nil {
		st.UserExtensionsOff = strings.TrimSpace(string(out)) == "true"
	}
	if v, err := version(); err == nil {
		st.Running, st.API = true, v
	}
	return st
}

func (s State) String() string {
	yes := func(b bool) string {
		if b {
			return "yes"
		}
		return "no"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "extension : %s\n", UUID)
	fmt.Fprintf(&b, "installed : %s (%s)", yes(s.Installed), s.Dir)
	if s.Installed && !s.Current {
		b.WriteString(", from another periscope version: run periscope extension install")
	}
	fmt.Fprintf(&b, "\nenabled   : %s", yes(s.Enabled))
	if s.UserExtensionsOff {
		b.WriteString(" (but GNOME has user extensions turned off)")
	}
	fmt.Fprintf(&b, "\nrunning   : %s", yes(s.Running))
	switch {
	case s.Running && s.API != API:
		fmt.Fprintf(&b, " (interface %d, this periscope needs %d: log out and back in)", s.API, API)
	case !s.Running && s.Installed && s.Enabled:
		b.WriteString(" (log out and back in once: GNOME Shell loads new extensions at login)")
	}
	return b.String()
}

func sameFiles(dir string) bool {
	same := true
	_ = fs.WalkDir(files, "extension", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		want, _ := files.ReadFile(p)
		got, rerr := os.ReadFile(filepath.Join(dir, filepath.Base(p)))
		if rerr != nil || !bytes.Equal(got, want) {
			same = false
		}
		return nil
	})
	return same
}

// Install writes the extension for this user and enables it. GNOME Shell on Wayland loads new or
// changed extension code only at login, so the message says when that is still needed.
func Install() (string, error) {
	dir, err := Dir()
	if err != nil {
		return "", err
	}
	before := Status()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("create %s: %w", dir, err)
	}
	err = fs.WalkDir(files, "extension", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := files.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dir, filepath.Base(p)), b, 0o644)
	})
	if err != nil {
		return "", fmt.Errorf("write the extension: %w", err)
	}
	if err := enable(); err != nil {
		return "", err
	}
	after := Status()
	switch {
	case after.UserExtensionsOff:
		return "installed and enabled in " + dir + ", but GNOME has user extensions turned off: turn them on in the Extensions app", nil
	case after.Running && after.API == API && before.Current:
		return "GNOME extension installed and running", nil
	case after.Running && after.API == API:
		return "GNOME extension updated; the new version loads at your next login (this one works meanwhile)", nil
	}
	return "GNOME extension installed and enabled in " + dir + "\nLog out and back in once: GNOME Shell loads new extensions at login.", nil
}

// enable turns the extension on: through gnome-shell when it already knows the extension, else by
// adding it to org.gnome.shell enabled-extensions, which gnome-shell reads at login.
func enable() error {
	if exec.Command("gnome-extensions", "enable", UUID).Run() == nil {
		return nil
	}
	if _, err := exec.LookPath("gsettings"); err != nil {
		return errors.New("can't enable the extension: neither gnome-extensions nor gsettings works")
	}
	if list, err := gsettingsList("disabled-extensions"); err == nil && contains(list, UUID) {
		if err := gsettingsSet("disabled-extensions", without(list, UUID)); err != nil {
			return err
		}
	}
	list, err := gsettingsList("enabled-extensions")
	if err != nil {
		return err
	}
	if contains(list, UUID) {
		return nil
	}
	return gsettingsSet("enabled-extensions", append(list, UUID))
}

// Remove disables the extension and deletes its files. It is not an error if it was not installed.
func Remove() (string, error) {
	dir, err := Dir()
	if err != nil {
		return "", err
	}
	_ = exec.Command("gnome-extensions", "disable", UUID).Run()
	if list, err := gsettingsList("enabled-extensions"); err == nil && contains(list, UUID) {
		if err := gsettingsSet("enabled-extensions", without(list, UUID)); err != nil {
			return "", err
		}
	}
	if filepath.Base(dir) != UUID || !filepath.IsAbs(dir) { // never anything but our own directory
		return "", fmt.Errorf("refusing to remove %q", dir)
	}
	if _, err := os.Stat(dir); errors.Is(err, os.ErrNotExist) {
		return "GNOME extension was not installed", nil
	}
	if err := os.RemoveAll(dir); err != nil {
		return "", err
	}
	return "GNOME extension removed (" + dir + ")", nil
}

var quoted = regexp.MustCompile(`'((?:[^'\\]|\\.)*)'`)

func gsettingsList(key string) ([]string, error) {
	out, err := exec.Command("gsettings", "get", "org.gnome.shell", key).Output()
	if err != nil {
		return nil, fmt.Errorf("gsettings get org.gnome.shell %s: %w", key, err)
	}
	return parseList(string(out)), nil
}

// parseList reads a GVariant string array as gsettings prints it: ['a', 'b'] or @as [].
func parseList(s string) []string {
	var list []string
	for _, m := range quoted.FindAllStringSubmatch(s, -1) {
		list = append(list, m[1])
	}
	return list
}

func formatList(list []string) string {
	q := make([]string, len(list))
	for i, s := range list {
		q[i] = "'" + s + "'"
	}
	return "[" + strings.Join(q, ", ") + "]"
}

func gsettingsSet(key string, list []string) error {
	if out, err := exec.Command("gsettings", "set", "org.gnome.shell", key, formatList(list)).CombinedOutput(); err != nil {
		return fmt.Errorf("gsettings set org.gnome.shell %s: %v: %s", key, err, strings.TrimSpace(string(out)))
	}
	return nil
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func without(list []string, s string) []string {
	var out []string
	for _, x := range list {
		if x != s {
			out = append(out, x)
		}
	}
	return out
}
