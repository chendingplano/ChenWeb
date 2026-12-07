package ui

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"os/exec"
	"runtime"
)

// ErrNoWindow means this build or this computer cannot show the driver's own windows; the default
// browser is used instead.
var ErrNoWindow = errors.New("the sync program's own windows are not available here (MID-20261207-17)")

// DesktopSession reports whether a desktop session is present: macOS outside SSH, Windows, or a
// display on Linux and the BSDs.
func DesktopSession() bool {
	switch runtime.GOOS {
	case "darwin":
		return os.Getenv("SSH_CONNECTION") == "" && os.Getenv("SSH_TTY") == ""
	case "windows":
		return true
	default:
		return os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != ""
	}
}

// OpenBrowser opens a link in the default browser.
func OpenBrowser(url string) error { return open(url) }

// OpenPath opens a folder in the file manager.
func OpenPath(p string) error { return open(p) }

func open(target string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", target)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", target)
	default:
		cmd = exec.Command("xdg-open", target)
	}
	return cmd.Start()
}

// TrayHooks connect the icon to the running driver.
type TrayHooks struct {
	Lang       string
	Status     func() StatusView
	OpenWindow func()
	OpenFolder func()
	Pause      func()
	Resume     func()
	Quit       func()
}

// trayIcon draws the icon for a state: a ring when up to date, an open ring while syncing, a ring
// with two bars when paused and a ring with a slash when offline, in error or signed out. The
// image is black on transparent, so macOS can tint it for the menu bar.
func trayIcon(state string) []byte {
	const n = 22
	img := image.NewNRGBA(image.Rect(0, 0, n, n))
	c := float64(n-1) / 2
	ink := color.NRGBA{A: 255}
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			dx, dy := float64(x)-c, float64(y)-c
			r := math.Hypot(dx, dy)
			on := r >= 7 && r <= 9.5
			if state == "syncing" && dx > 0 && dy < 0 {
				on = false
			}
			switch state {
			case "paused":
				on = on || (math.Abs(dx+2.5) <= 1 || math.Abs(dx-2.5) <= 1) && math.Abs(dy) <= 3.5
			case "offline", "error", "signed-out":
				on = on || math.Abs(dx-dy) <= 1.2 && r <= 9.5
			}
			if on {
				img.SetNRGBA(x, y, ink)
			}
		}
	}
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return b.Bytes()
}

func viewState(s StatusView) string {
	if s.SignedOut {
		return "signed-out"
	}
	return s.State
}
