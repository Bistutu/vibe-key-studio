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
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/egoist/mygo"
	"vibe-key-studio/internal/app"
	"vibe-key-studio/internal/config"
	"vibe-key-studio/internal/macos"
)

//go:embed all:frontend/dist
var embeddedFrontend embed.FS

func main() {
	headlessBridge := flag.String("headless-bridge", "", "Run headless StudioService + HTTP/SSE bridge on addr (e.g. 127.0.0.1:17866) without AppKit GUI")
	showVersion := flag.Bool("version", false, "Print version information and exit")
	flag.Parse()

	displayVer := strings.TrimPrefix(app.Version, "v")
	if *showVersion {
		fmt.Printf("Vibe Key Studio %s (%s)\n", displayVer, app.Commit)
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

	// Acquire single-instance lock BEFORE allocating config/ports/HID handles in GUI mode
	// so secondary launches exit cleanly without touching active resources.
	if *headlessBridge == "" && !mygo.App.RequestSingleInstanceLock() {
		return
	}

	svc, err := app.NewStudioService(app.ServiceOptions{
		Version:        displayVer,
		EmitMyGoEvents: *headlessBridge == "",
	})
	if err != nil {
		log.Fatalf("init studio service: %v", err)
	}

	// Headless HTTP+SSE Bridge mode (used for live full-stack E2E tests or CLI daemon mode).
	if *headlessBridge != "" {
		macos.SetHeadlessMode(true)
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
	mygo.App.SetActivationPolicy(mygo.ActivationPolicyRegular)
	mygo.App.OnWindowAllClosed(func() {})

	var (
		mainWin            *mygo.Window
		trayIcon           *mygo.Tray
		quitting           atomic.Bool
		hideDockOnClose    atomic.Bool
		appCtx             context.Context
		appCancel          context.CancelFunc
		releaseKeepRunning func()
		trayStopOnce       sync.Once
		trayStopCh         = make(chan struct{})
		trayCh             = make(chan app.TraySummary, 1)
	)

	vibrancyForWindowStyle := func(style string) mygo.Vibrancy {
		switch config.NormalizeWindowStyle(style) {
		case config.WindowStyleGlass:
			return mygo.VibrancyGlass
		case config.WindowStyleTranslucent:
			return mygo.VibrancyHUD
		default:
			return mygo.VibrancyNone
		}
	}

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
	bootSnap := svc.GetSnapshot()
	hideDockOnClose.Store(bootSnap.HideDockOnClose)
	applyMyGoTheme(bootSnap.Theme)
	app.SetThemeSyncCallback(svc, applyMyGoTheme)

	showMainWindow := func() {
		if mainWin == nil {
			return
		}
		if hideDockOnClose.Load() {
			mygo.App.SetActivationPolicy(mygo.ActivationPolicyRegular)
		}
		if mainWin.IsMinimized() {
			mainWin.Restore()
		}
		app.SetWindowVisible(svc, true)
		mainWin.Show()
		mainWin.Focus()
	}

	traySignature := func(st app.TraySummary) string {
		var b strings.Builder
		b.WriteString(st.ActiveTargetID)
		b.WriteByte('|')
		b.WriteString(st.ActiveTargetName)
		b.WriteByte('|')
		b.WriteString(string(st.ActiveStatus))
		b.WriteByte('|')
		b.WriteString(string(st.RoutingMode))
		fmt.Fprintf(&b, "|%v|%d", st.AutoJumpOnKey, st.ActiveLayer)
		for _, name := range st.LayerNames {
			b.WriteByte('|')
			b.WriteString(name)
		}
		return b.String()
	}

	buildTrayMenu := func(st app.TraySummary) *mygo.Menu {
		targetLabel := st.ActiveTargetName
		if targetLabel == "" {
			targetLabel = st.ActiveTargetID
		}
		header := fmt.Sprintf("目标: %s (%s) · L%d", targetLabel, string(st.ActiveStatus), st.ActiveLayer+1)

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

		for idx, name := range st.LayerNames {
			layerIdx := idx
			items = append(items, &mygo.MenuItem{
				ID:      fmt.Sprintf("layer-%d", layerIdx),
				Label:   name,
				Type:    mygo.MenuItemRadio,
				Checked: st.ActiveLayer == layerIdx,
				Click: func(*mygo.MenuItem, *mygo.Window) {
					go func() { _, _ = svc.SetLayer(layerIdx) }()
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
					go func() { _, _ = svc.SetRoutingMode(next) }()
				},
			},
			&mygo.MenuItem{
				ID:    "safe-disconnect",
				Label: "安全断开 AU05（归还离线预设）",
				Click: func(*mygo.MenuItem, *mygo.Window) {
					go func() { _, _ = svc.SafeDisconnectDevice() }()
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
		// Unregister main-thread dispatchers & tray/theme/HUD callbacks FIRST so worker goroutines
		// can never deadlock waiting on mygo.onMain while OnBeforeQuit runs on the AppKit main thread.
		quitting.Store(true)
		macos.ClearWorkspaceChangeCallback()
		macos.SetMainThreadDispatcher(nil)
		app.SetTraySyncCallback(svc, nil)
		app.SetTraySummaryCallback(svc, nil)
		app.SetThemeSyncCallback(svc, nil)
		app.SetWindowStyleSyncCallback(svc, nil)
		app.SetHideDockSyncCallback(svc, nil)
		app.SetHUDFeedbackCallback(svc, nil)
		trayStopOnce.Do(func() { close(trayStopCh) })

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

	// Run HandleSystemSleep synchronously on suspend (pure CGEvent/IOKit, zero mygo.onMain)
	// so Software Offline (01 01 10 00 00) reaches AU05 before macOS powers down USB.
	mygo.Power.OnSuspend(func() {
		app.HandleSystemSleep(svc)
	})
	mygo.Power.OnResume(func() {
		go app.HandleSystemWake(svc)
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
		macos.SetMainThreadDispatcher(mygo.RunOnMain)
		releaseKeepRunning = mygo.Power.KeepRunning("Vibe Key Studio AU05 HID & Hook Server")

		initialSnap := svc.GetSnapshot()
		hideDockOnClose.Store(initialSnap.HideDockOnClose)

		mainWin = mygo.NewWindow(mygo.WindowOptions{
			Title:                "Vibe Key Studio",
			Width:                880,
			Height:               620,
			MinWidth:             780,
			MinHeight:            550,
			MaxWidth:             1080,
			MaxHeight:            760,
			DisableMaximize:      true,
			DisableFullScreen:    true,
			TitleBarStyle:        mygo.TitleBarHidden,
			TrafficLightPosition: &mygo.Point{X: 16, Y: 16},
			BackgroundColor:      "light-dark(#f4f4f3, #252627)",
			Vibrancy:             vibrancyForWindowStyle(initialSnap.WindowStyle),
			StateKey:             "main-v3-meso-prop",
			URL:                  "/",
		})
		mainWin.SetAspectRatio(880.0 / 620.0)

		app.SetWindowStyleSyncCallback(svc, func(style string) {
			if quitting.Load() || mainWin == nil {
				return
			}
			mainWin.SetVibrancy(vibrancyForWindowStyle(style))
		})

		app.SetHideDockSyncCallback(svc, func(hide bool) {
			hideDockOnClose.Store(hide)
			if quitting.Load() || mainWin == nil {
				return
			}
			if !hide {
				mygo.App.SetActivationPolicy(mygo.ActivationPolicyRegular)
			} else if !mainWin.IsVisible() {
				mygo.App.SetActivationPolicy(mygo.ActivationPolicyAccessory)
			}
		})

		mainWin.OnShow(func() { app.SetWindowVisible(svc, true) })
		mainWin.OnRestore(func() { app.SetWindowVisible(svc, true) })
		mainWin.OnHide(func() { app.SetWindowVisible(svc, false) })
		mainWin.OnMinimize(func() { app.SetWindowVisible(svc, false) })

		mainWin.OnClose(func(e *mygo.CloseEvent) {
			if !quitting.Load() {
				e.PreventDefault()
				app.SetWindowVisible(svc, false)
				mainWin.Hide()
				if hideDockOnClose.Load() {
					mygo.App.SetActivationPolicy(mygo.ActivationPolicyAccessory)
				}
			}
		})

		initialTray := app.BuildTraySummary(svc)
		lastSig := traySignature(initialTray)

		var err error
		trayIcon, err = mygo.NewTray(mygo.TrayOptions{
			ID:             "vibe-key-studio-tray",
			Icon:           makeTemplateTrayIcon(),
			IconIsTemplate: true,
			ToolTip:        fmt.Sprintf("Vibe Key Studio v%s · AU05", displayVer),
			Menu:           buildTrayMenu(initialTray),
		})
		if err != nil {
			log.Printf("tray init warning: %v", err)
		}

		// Dedicated serialized tray menu coalescer: diffs ONLY scalar TraySummary fields and
		// never blocks broadcastState() on the AppKit main thread (0 buildSnapshot when hidden!).
		go func() {
			for {
				select {
				case <-trayStopCh:
					return
				case st := <-trayCh:
					if quitting.Load() || trayIcon == nil {
						return
					}
					sig := traySignature(st)
					if sig == lastSig {
						continue
					}
					lastSig = sig
					trayIcon.SetMenu(buildTrayMenu(st))
				}
			}
		}()

		app.SetTraySummaryCallback(svc, func(st app.TraySummary) {
			if quitting.Load() {
				return
			}
			select {
			case trayCh <- st:
			default:
				select {
				case <-trayCh:
				default:
				}
				select {
				case trayCh <- st:
				default:
				}
			}
		})

		app.SetHUDFeedbackCallback(svc, func(title, body string) {
			if quitting.Load() || mainWin == nil || !mygo.NotificationsSupported() {
				return
			}
			go func() {
				if quitting.Load() || (mainWin.IsVisible() && !mainWin.IsMinimized()) {
					return
				}
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				_ = mygo.NewNotification(mygo.NotificationOptions{
					ID:     "vibe-key-hud",
					Title:  title,
					Body:   body,
					Silent: true,
				}).ShowContext(ctx)
			}()
		})

		// Start service off the AppKit main thread so window paints immediately.
		go func() {
			if err := app.StartService(svc, appCtx); err != nil {
				log.Printf("studio service start warning: %v", err)
			}
		}()
	})

	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

// makeTemplateTrayIcon renders a crisp 36x36 (2x Retina) monochrome template PNG
// representing the slim vertical CNC-aluminum Ulanzi AU05 Vibe Key (top mic grille,
// upper circular rotary knob, and 3 vertically stacked square keycaps).
func makeTemplateTrayIcon() []byte {
	const size = 36
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	ink := color.NRGBA{R: 0, G: 0, B: 0, A: 255}

	fillRect := func(x0, y0, x1, y1 int) {
		for y := y0; y <= y1; y++ {
			for x := x0; x <= x1; x++ {
				if x >= 0 && x < size && y >= 0 && y < size {
					img.SetNRGBA(x, y, ink)
				}
			}
		}
	}

	// Outer vertical chassis outline (x: 10..25, y: 2..33, 2px stroke with rounded corners).
	fillRect(12, 2, 23, 3)
	fillRect(12, 32, 23, 33)
	fillRect(10, 4, 11, 31)
	fillRect(24, 4, 25, 31)
	// Corner pixels.
	fillRect(11, 3, 11, 3)
	fillRect(24, 3, 24, 3)
	fillRect(11, 32, 11, 32)
	fillRect(24, 32, 24, 32)

	// Top mic grille ticks (3 crisp vertical slots at y: 6..8).
	fillRect(14, 6, 14, 7)
	fillRect(17, 6, 18, 7)
	fillRect(21, 6, 21, 7)

	// Upper-middle circular rotary knob (center 17.5, 13.5, radius ~4.2).
	for y := 9; y <= 18; y++ {
		for x := 13; x <= 22; x++ {
			dx := float64(x) - 17.5
			dy := float64(y) - 13.5
			distSq := dx*dx + dy*dy
			if distSq >= 6.0 && distSq <= 19.0 {
				img.SetNRGBA(x, y, ink)
			}
		}
	}

	// 3 vertically stacked square low-profile keycaps (y: 20..22, 24..26, 28..30).
	fillRect(14, 20, 21, 22)
	fillRect(14, 24, 21, 26)
	fillRect(14, 28, 21, 30)

	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}
