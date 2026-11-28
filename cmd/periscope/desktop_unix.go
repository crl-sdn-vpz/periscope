//go:build !windows

package main

import (
	"errors"
	"os/exec"
)

// notify shows a desktop notification when notify-send exists (best effort: the result is also printed).
func notify(title, body string) {
	if _, err := exec.LookPath("notify-send"); err == nil {
		_ = exec.Command("notify-send", "-a", "periscope", "-i", "periscope", "-t", "1500", title, body).Run()
	}
}

func findTesseract() (string, error) {
	if p, err := exec.LookPath("tesseract"); err == nil {
		return p, nil
	}
	return "", errors.New("reading text needs tesseract: sudo apt install tesseract-ocr (or your distro's package)")
}
