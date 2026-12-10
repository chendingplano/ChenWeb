//go:build cgo

package ui

import (
	"strings"
	"time"

	"fyne.io/systray"
	webview "github.com/webview/webview_go"
)

// TrayAvailable reports whether the icon can be shown.
func TrayAvailable() bool { return DesktopSession() }

// RunTray shows the icon and its menu until Quit is chosen or StopTray is called. It must run on
// the main thread.
func RunTray(h TrayHooks) {
	systray.Run(func() {
		state := systray.AddMenuItem("", "")
		state.Disable()
		systray.AddSeparator()
		openWin := systray.AddMenuItem(T(h.Lang, "tray_open"), "")
		openDir := systray.AddMenuItem(T(h.Lang, "tray_folder"), "")
		pause := systray.AddMenuItem(T(h.Lang, "tray_pause"), "")
		systray.AddSeparator()
		quit := systray.AddMenuItem(T(h.Lang, "tray_quit"), "")
		systray.SetOnTapped(h.OpenWindow) // left click on Windows and Linux; macOS shows the menu
		last := ""
		refresh := func() {
			s := h.Status()
			v := viewState(s)
			label := T(h.Lang, "status_state_"+strings.ReplaceAll(v, "-", "_"))
			state.SetTitle(label)
			systray.SetTooltip(T(h.Lang, "page_title") + " — " + label)
			if v == "paused" {
				pause.SetTitle(T(h.Lang, "tray_resume"))
			} else {
				pause.SetTitle(T(h.Lang, "tray_pause"))
			}
			if v != last {
				icon := trayIcon(v)
				systray.SetTemplateIcon(icon, icon)
				last = v
			}
		}
		refresh()
		go func() {
			tick := time.NewTicker(2 * time.Second)
			defer tick.Stop()
			for {
				select {
				case <-tick.C:
					refresh()
				case <-openWin.ClickedCh:
					h.OpenWindow()
				case <-openDir.ClickedCh:
					h.OpenFolder()
				case <-pause.ClickedCh:
					if viewState(h.Status()) == "paused" {
						h.Resume()
					} else {
						h.Pause()
					}
					refresh()
				case <-quit.ClickedCh:
					h.Quit()
					return
				}
			}
		}()
	}, func() {})
}

// StopTray removes the icon and makes RunTray return.
func StopTray() { systray.Quit() }

// RunWindow shows a web-view window on url until it is closed or done is closed. It must run on
// the main thread.
func RunWindow(title, url string, width, height int, done <-chan struct{}) error {
	w := webview.New(false)
	if w == nil {
		return ErrNoWindow
	}
	defer w.Destroy()
	w.SetTitle(title)
	w.SetSize(width, height, webview.Hint(0)) // 0 is WEBVIEW_HINT_NONE; avoids a cgo constant
	w.Navigate(url)
	w.Dispatch(addEditMenu) // Command-V and the other editing keys (macOS)
	if done != nil {
		go func() {
			<-done
			w.Dispatch(w.Terminate)
		}()
	}
	w.Run()
	return nil
}
