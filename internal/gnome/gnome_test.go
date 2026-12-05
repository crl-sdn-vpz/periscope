package gnome

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

func TestParseList(t *testing.T) {
	cases := map[string][]string{
		"@as []\n":                         nil,
		"['ding@rastersoft.com', 'x@y']\n": {"ding@rastersoft.com", "x@y"},
	}
	for in, want := range cases {
		if got := parseList(in); !reflect.DeepEqual(got, want) {
			t.Errorf("parseList(%q) = %q, want %q", in, got, want)
		}
	}
	if got := formatList([]string{"a@b", UUID}); got != "['a@b', '"+UUID+"']" {
		t.Errorf("formatList = %s", got)
	}
	if got := without([]string{"a", UUID, "b"}, UUID); !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Errorf("without = %q", got)
	}
}

// The extension's metadata and D-Bus names must match what this package calls.
func TestExtensionMatchesClient(t *testing.T) {
	var meta struct {
		UUID          string   `json:"uuid"`
		ShellVersions []string `json:"shell-version"`
	}
	b, err := files.ReadFile("extension/metadata.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &meta); err != nil {
		t.Fatal(err)
	}
	if meta.UUID != UUID || len(meta.ShellVersions) == 0 {
		t.Fatalf("metadata: %+v", meta)
	}
	js, err := files.ReadFile("extension/extension.js")
	if err != nil {
		t.Fatal(err)
	}
	src := string(js)
	for _, want := range []string{"'" + path + "'", `interface name="` + iface + `"`, "const API = " + itoa(API) + ";"} {
		if !strings.Contains(src, want) {
			t.Errorf("extension.js lacks %s", want)
		}
	}
	// Every method the client calls exists in the interface.
	for _, m := range []string{"Version", "Windows", "Monitors", "SetOpacity", "SetState", "MoveResize"} {
		if !regexp.MustCompile(`<method name="` + m + `"`).MatchString(src) {
			t.Errorf("extension.js lacks method %s", m)
		}
	}
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

func TestDesktop(t *testing.T) {
	for v, want := range map[string]bool{"ubuntu:GNOME": true, "GNOME": true, "KDE": false, "": false, "GNOME-Flashback:GNOME": true} {
		t.Setenv("XDG_CURRENT_DESKTOP", v)
		if Desktop() != want {
			t.Errorf("Desktop() with %q = %v", v, !want)
		}
	}
}

func TestDirStaysOurs(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", "relative/path") // ignored: not absolute
	t.Setenv("HOME", t.TempDir())
	dir, err := Dir()
	if err != nil || !strings.HasSuffix(filepath.ToSlash(dir), "/.local/share/gnome-shell/extensions/"+UUID) || !filepath.IsAbs(dir) {
		t.Fatalf("Dir() = %q, %v", dir, err)
	}
	_ = os.Remove(dir)
}
