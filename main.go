package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"log"
	"os"

	"github.com/egoist/mygo"
	"vibe-key-studio/internal/app"
)

const appVersion = "0.1.0"

func main() {
	svc := app.NewStudioService(appVersion)
	mygo.Bind(svc)

	// Skip single-instance lock during `mygo generate` codegen runs so an
	// already-running instance does not block TypeScript client generation.
	if os.Getenv("MYGO_GENERATE") == "" && !mygo.App.RequestSingleInstanceLock() {
		return
	}

	mygo.App.SetActivationPolicy(mygo.ActivationPolicyAccessory)
	mygo.App.OnWindowAllClosed(func() {})

	var (
		mainWin  *mygo.Window
		quitting bool
	)

	showMainWindow := func() {
		if mainWin == nil {
			return
		}
		mainWin.Show()
		mainWin.Focus()
	}

	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) {
		quitting = true
	})

	mygo.App.OnActivate(func(hasVisibleWindows bool) {
		if !hasVisibleWindows {
			showMainWindow()
		}
	})

	mygo.App.OnSecondInstance(func([]string, string) {
		showMainWindow()
	})

	mygo.App.WhenReady(func() {
		mainWin = mygo.NewWindow(mygo.WindowOptions{
			Title:           "Vibe Key Studio",
			Width:           1120,
			Height:          740,
			MinWidth:        920,
			MinHeight:       620,
			TitleBarStyle:   mygo.TitleBarHiddenInset,
			BackgroundColor: "light-dark(#f6f7f9, #0c0e14)",
			StateKey:        "main",
			URL:             "/",
		})

		mainWin.OnClose(func(e *mygo.CloseEvent) {
			if !quitting {
				e.PreventDefault()
				mainWin.Hide()
			}
		})

		menu := mygo.NewMenu([]*mygo.MenuItem{
			{
				ID:    "open",
				Label: "Open Vibe Key Studio",
				Click: func(*mygo.MenuItem, *mygo.Window) {
					showMainWindow()
				},
			},
			mygo.Separator(),
			{
				ID:    "quit",
				Label: "Quit Vibe Key Studio",
				Click: func(*mygo.MenuItem, *mygo.Window) {
					mygo.App.Quit()
				},
			},
		})

		if _, err := mygo.NewTray(mygo.TrayOptions{
			ID:             "vibe-key-studio-tray",
			Icon:           makeTemplateTrayIcon(),
			IconIsTemplate: true,
			ToolTip:        "Vibe Key Studio",
			Menu:           menu,
		}); err != nil {
			log.Printf("tray init warning: %v", err)
		}
	})

	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

// makeTemplateTrayIcon renders a crisp 18x18 monochrome template PNG representing
// the 3-key + knob Vibe Key silhouette for the macOS menu bar.
func makeTemplateTrayIcon() []byte {
	img := image.NewNRGBA(image.Rect(0, 0, 18, 18))
	ink := color.NRGBA{R: 0, G: 0, B: 0, A: 255}
	// Outer rounded-ish frame
	for x := 2; x <= 15; x++ {
		img.SetNRGBA(x, 3, ink)
		img.SetNRGBA(x, 14, ink)
	}
	for y := 4; y <= 13; y++ {
		img.SetNRGBA(1, y, ink)
		img.SetNRGBA(16, y, ink)
	}
	// 3 tactile key dots + 1 knob dot
	for _, cx := range []int{4, 7, 10} {
		img.SetNRGBA(cx, 8, ink)
		img.SetNRGBA(cx+1, 8, ink)
		img.SetNRGBA(cx, 9, ink)
		img.SetNRGBA(cx+1, 9, ink)
	}
	for y := 7; y <= 10; y++ {
		for x := 13; x <= 14; x++ {
			img.SetNRGBA(x, y, ink)
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}
