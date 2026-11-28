//go:build !windows

package desk

import (
	"errors"
	"os"
	"os/exec"
	"strings"
)

// SelectRegion lets the user drag a rectangle on screen (slop, X11) and returns it as "x,y,w,h".
func SelectRegion() (string, error) {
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
