package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/windows"
)

// toastScript shows a Windows notification under PowerShell's app identity (registered on every
// Windows 10/11, so periscope needs none of its own). Title and body come in through the
// environment, never through the script text.
const toastScript = `$m=[Windows.UI.Notifications.ToastNotificationManager,Windows.UI.Notifications,ContentType=WindowsRuntime]
$x=$m::GetTemplateContent([Windows.UI.Notifications.ToastTemplateType]::ToastText02)
$t=$x.GetElementsByTagName('text')
[void]$t.Item(0).AppendChild($x.CreateTextNode($env:PERISCOPE_TITLE))
[void]$t.Item(1).AppendChild($x.CreateTextNode($env:PERISCOPE_BODY))
$n=[Windows.UI.Notifications.ToastNotification,Windows.UI.Notifications,ContentType=WindowsRuntime]::new($x)
$n.ExpirationTime=[DateTimeOffset]::Now.AddSeconds(6)
$m::CreateToastNotifier('{1AC14E77-02E7-4E5D-B744-2EB1AE5198B7}\WindowsPowerShell\v1.0\powershell.exe').Show($n)`

// notify shows a Windows notification (best effort, in the background: the result is also printed).
func notify(title, body string) {
	ps := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	cmd := exec.Command(ps, "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", toastScript)
	cmd.Env = append(os.Environ(), "PERISCOPE_TITLE="+title, "PERISCOPE_BODY="+body)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	if cmd.Start() == nil {
		_ = cmd.Process.Release()
	}
}

// findTesseract looks on PATH, then where the Tesseract installer puts it (it doesn't touch PATH).
func findTesseract() (string, error) {
	if p, err := exec.LookPath("tesseract"); err == nil {
		return p, nil
	}
	for _, dir := range []string{os.Getenv("ProgramFiles"), os.Getenv("LOCALAPPDATA") + `\Programs`} {
		p := filepath.Join(dir, "Tesseract-OCR", "tesseract.exe")
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p, nil
		}
	}
	return "", errors.New("reading text needs Tesseract OCR: winget install UB-Mannheim.TesseractOCR")
}
