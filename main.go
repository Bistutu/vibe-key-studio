package main

import (
	"bytes"
	"context"
	"embed"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io/fs"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/egoist/mygo"
	"vibe-key-studio/internal/app"
	"vibe-key-studio/internal/config"
)

//go:embed all:frontend/dist
var embeddedFrontend embed.FS

func main() {
	headlessBridge := flag.String("headless-bridge", "", "Run headless StudioService + HTTP/SSE bridge on addr (e.g. 127.0.0.1:17866) without AppKit GUI")
	showVersion := flag.Bool("version", false, "Print version information and exit")
	flag.Parse()

	if *showVersion {
		fmt.Printf("Vibe Key Studio %s (%s)\n", app.Version, app.Commit)
		return
	}

	isCodegen := os.Getenv("MYGO_GENERATE") != ""
	if isCodegen {
		// Pure reflection-only bind for `mygo generate`: never touch ~/.config or hardware.
		mygo.Bind(&app.StudioService{})
		if err := mygo.App.Run(); err != nil {
			log.Fatal(err)
		}
		return
	}

	svc, err := app.NewStudioService(app.ServiceOptions{
		Version:        app.Version,
		EmitMyGoEvents: *headlessBridge == "",
	})
	if err != nil {
		log.Fatalf("init studio service: %v", err)
	}

	// Headless HTTP+SSE Bridge mode (used for live full-stack Playwright E2E tests or CLI daemon mode).
	if *headlessBridge != "" {
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
		defer stop()

		if err := app.StartService(svc, ctx); err != nil {
			log.Fatalf("start studio service: %v", err)
		}
		defer func() {
			_ = app.CloseService(svc)
		}()

		if err := app.ServeHTTPBridge(ctx, *headlessBridge, svc); err != nil {
			log.Fatalf("serve headless bridge: %v", err)
		}
		return
	}

	// Embed built frontend assets so both `go build` and `go tool mygo build` are self-contained.
	if web, err := fs.Sub(embeddedFrontend, "frontend/dist"); err == nil {
		mygo.SetFrontend(web)
	}

	mygo.Bind(svc)

	// Skip single-instance lock during `mygo generate` codegen runs so an
	// already-running instance does not block TypeScript client generation.
	if !isCodegen && !mygo.App.RequestSingleInstanceLock() {
		return
	}

	mygo.App.SetActivationPolicy(mygo.ActivationPolicyAccessory)
	mygo.App.OnWindowAllClosed(func() {})

	var (
		mainWin            *mygo.Window
		trayIcon           *mygo.Tray
		quitting           bool
		appCtx             context.Context
		appCancel          context.CancelFunc
		releaseKeepRunning func()
	)

	applyMyGoTheme := func(theme string) {
		switch config.NormalizeTheme(theme) {
		case config.ThemeLight:
			mygo.Theme.SetSource(mygo.ThemeLight)
		case config.ThemeDark:
			mygo.Theme.SetSource(mygo.ThemeDark)
		default:
			mygo.Theme.SetSource(mygo.ThemeSystem)
		}
	}
	applyMyGoTheme(svc.GetSnapshot().Theme)
	app.SetThemeSyncCallback(svc, applyMyGoTheme)

	showMainWindow := func() {
		if mainWin == nil {
			return
		}
		mainWin.Show()
		mainWin.Focus()
	}

	buildTrayMenu := func(st app.StudioState) *mygo.Menu {
		targetLabel := st.ActiveTargetID
		statusLabel := ""
		for _, t := range st.Targets {
			if t.ID == st.ActiveTargetID {
				targetLabel = t.Name
				statusLabel = string(t.Status)
				break
			}
		}
		header := fmt.Sprintf("目标: %s (%s) · L%d", targetLabel, statusLabel, st.ActiveLayer+1)

		items := []*mygo.MenuItem{
			{
				ID:       "status-header",
				Label:    header,
				Disabled: true,
			},
			mygo.Separator(),
			{
				ID:    "open",
				Label: "打开 Vibe Key Studio",
				Click: func(*mygo.MenuItem, *mygo.Window) {
					showMainWindow()
				},
			},
			mygo.Separator(),
		}

		for _, layer := range st.Layers {
			idx := layer.Index
			items = append(items, &mygo.MenuItem{
				ID:      fmt.Sprintf("layer-%d", idx),
				Label:   layer.Name,
				Type:    mygo.MenuItemRadio,
				Checked: st.ActiveLayer == idx,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					_, _ = svc.SetLayer(idx)
				},
			})
		}

		autoFollow := st.RoutingMode == config.RoutingAutoFollow
		items = append(items,
			mygo.Separator(),
			&mygo.MenuItem{
				ID:      "auto-follow",
				Label:   "自动跟随前景 AI 应用",
				Type:    mygo.MenuItemCheckbox,
				Checked: autoFollow,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					next := string(config.RoutingLocked)
					if !autoFollow {
						next = string(config.RoutingAutoFollow)
					}
					_, _ = svc.SetRoutingMode(next)
				},
			},
			&mygo.MenuItem{
				ID:    "safe-disconnect",
				Label: "安全断开 AU05（归还离线预设）",
				Click: func(*mygo.MenuItem, *mygo.Window) {
					_, _ = svc.SafeDisconnectDevice()
				},
			},
			mygo.Separator(),
			&mygo.MenuItem{
				ID:    "quit",
				Label: "退出 Vibe Key Studio",
				Click: func(*mygo.MenuItem, *mygo.Window) {
					mygo.App.Quit()
				},
			},
		)

		return mygo.NewMenu(items)
	}

	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) {
		quitting = true
		if releaseKeepRunning != nil {
			releaseKeepRunning()
			releaseKeepRunning = nil
		}
		if appCancel != nil {
			appCancel()
		}
		// Synchronously sends Software Offline (01 01 10 00 00) to AU05 before exit.
		_ = app.CloseService(svc)
	})

	mygo.Power.OnSuspend(func() {
		app.HandleSystemSleep(svc)
	})
	mygo.Power.OnResume(func() {
		app.HandleSystemWake(svc)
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
		appCtx, appCancel = context.WithCancel(context.Background())
		releaseKeepRunning = mygo.Power.KeepRunning("Vibe Key Studio AU05 HID & Hook Server")
		if err := app.StartService(svc, appCtx); err != nil {
			log.Printf("studio service start warning: %v", err)
		}

		mainWin = mygo.NewWindow(mygo.WindowOptions{
			Title:           "Vibe Key Studio",
			Width:           1120,
			Height:          740,
			MinWidth:        940,
			MinHeight:       640,
			TitleBarStyle:   mygo.TitleBarHiddenInset,
			BackgroundColor: "light-dark(#f5f6f8, #0a0c12)",
			StateKey:        "main",
			URL:             "/",
		})

		mainWin.OnClose(func(e *mygo.CloseEvent) {
			if !quitting {
				e.PreventDefault()
				mainWin.Hide()
			}
		})

		var err error
		trayIcon, err = mygo.NewTray(mygo.TrayOptions{
			ID:             "vibe-key-studio-tray",
			Icon:           makeTemplateTrayIcon(),
			IconIsTemplate: true,
			ToolTip:        fmt.Sprintf("Vibe Key Studio v%s · AU05", app.Version),
			Menu:           buildTrayMenu(svc.GetSnapshot()),
		})
		if err != nil {
			log.Printf("tray init warning: %v", err)
		}

		app.SetTraySyncCallback(svc, func(st app.StudioState) {
			if trayIcon != nil {
				trayIcon.SetMenu(buildTrayMenu(st))
			}
		})

		app.SetHUDFeedbackCallback(svc, func(title, body string) {
			if mainWin != nil && !mainWin.IsVisible() && mygo.NotificationsSupported() {
				go func() {
					_ = mygo.NewNotification(mygo.NotificationOptions{
						ID:     "vibe-key-hud",
						Title:  title,
						Body:   body,
						Silent: true,
					}).Show()
				}()
			}
		})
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
	for x := 2; x <= 15; x++ {
		img.SetNRGBA(x, 3, ink)
		img.SetNRGBA(x, 14, ink)
	}
	for y := 4; y <= 13; y++ {
		img.SetNRGBA(1, y, ink)
		img.SetNRGBA(16, y, ink)
	}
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
