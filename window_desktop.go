package main

import (
	"context"
	"io/fs"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"vibe-key-studio/internal/app"
	"vibe-key-studio/internal/config"
	"vibe-key-studio/internal/macos"
)

// desktopRuntime 持有 macOS 桌面窗口、菜单栏托盘及生命周期状态。
type desktopRuntime struct {
	svc                *app.StudioService
	displayVer         string
	mainWin            *mygo.Window
	trayIcon           *mygo.Tray
	quitting           atomic.Bool
	hideDockOnClose    atomic.Bool
	appCtx             context.Context
	appCancel          context.CancelFunc
	releaseKeepRunning func()
	trayStopOnce       sync.Once
	trayStopCh         chan struct{}
	trayCh             chan app.TraySummary
}

// runDesktopApp 组装嵌入前端、窗口回调、系统电源与托盘，并启动 MyGo 主事件循环。
func runDesktopApp(svc *app.StudioService, displayVer string) {
	// Step 1: 注入编译期嵌入的静态前端资源并绑定 RPC 服务。
	if web, err := fs.Sub(embeddedFrontend, "frontend/dist"); err == nil {
		mygo.SetFrontend(web)
	}
	mygo.Bind(svc)
	mygo.App.SetActivationPolicy(mygo.ActivationPolicyRegular)
	mygo.App.OnWindowAllClosed(func() {})

	// Step 2: 初始化桌面运行时并同步启动时的主题与隐藏程序坞配置。
	rt := &desktopRuntime{
		svc:        svc,
		displayVer: displayVer,
		trayStopCh: make(chan struct{}),
		trayCh:     make(chan app.TraySummary, 1),
	}
	bootSnap := svc.GetSnapshot()
	rt.hideDockOnClose.Store(bootSnap.HideDockOnClose)
	applyMyGoTheme(bootSnap.Theme)
	app.SetThemeSyncCallback(svc, applyMyGoTheme)

	// Step 3: 注册应用退出、系统休眠恢复、激活及就绪生命周期钩子并启动主循环。
	rt.registerAppLifecycleHooks()
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

// registerAppLifecycleHooks 注册退出清理、电源休眠/唤醒、Dock 激活、单实例唤起及就绪启动钩子。
func (rt *desktopRuntime) registerAppLifecycleHooks() {
	// Step 1: 注册退出清理与电源事件回调（休眠同步归还 AU05 离线预设）。
	mygo.App.OnBeforeQuit(rt.onBeforeQuit)
	mygo.Power.OnSuspend(func() {
		app.HandleSystemSleep(rt.svc)
	})
	mygo.Power.OnResume(func() {
		go app.HandleSystemWake(rt.svc)
	})

	// Step 2: 注册 Dock 图标激活与二次启动唤起回调，同步触发权限刷新。
	mygo.App.OnActivate(func(hasVisibleWindows bool) {
		go app.RefreshPermissions(rt.svc)
		if !hasVisibleWindows {
			rt.showMainWindow()
		}
	})
	mygo.App.OnSecondInstance(func([]string, string) {
		rt.showMainWindow()
	})

	// Step 3: 注册应用就绪回调，创建主窗口、托盘并异步启动后台服务。
	mygo.App.WhenReady(rt.onAppReady)
}

// onAppReady 在 AppKit 就绪后创建等比例主窗口、菜单栏托盘并异步启动 StudioService。
func (rt *desktopRuntime) onAppReady() {
	// Step 1: 准备应用上下文、主线程派发器与防 App Nap 锁。
	rt.appCtx, rt.appCancel = context.WithCancel(context.Background())
	macos.SetMainThreadDispatcher(mygo.RunOnMain)
	rt.releaseKeepRunning = mygo.Power.KeepRunning("Vibe Key Studio AU05 HID & Hook Server")

	// Step 2: 初始化等比例锁定主窗口、托盘图标与 HUD 通知回调。
	rt.initWindow()
	rt.initTray()
	rt.registerHUDCallback()

	// Step 3: 在后台协程启动 StudioService，确保主窗口首帧零阻塞渲染。
	go func() {
		if err := app.StartService(rt.svc, rt.appCtx); err != nil {
			log.Printf("studio service start warning: %v", err)
		}
	}()
}

// initWindow 创建 Meso 等比例锁定主窗口并绑定窗口样式、隐藏程序坞与可见性回调。
func (rt *desktopRuntime) initWindow() {
	// Step 1: 读取初始配置并创建 880x620（780x550..1080x760）等比例锁定窗口。
	initialSnap := rt.svc.GetSnapshot()
	rt.hideDockOnClose.Store(initialSnap.HideDockOnClose)
	rt.mainWin = mygo.NewWindow(mygo.WindowOptions{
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
	rt.mainWin.SetAspectRatio(880.0 / 620.0)

	// Step 2: 绑定窗口材质动态切换与隐藏程序坞图标同步回调。
	rt.bindWindowPreferenceCallbacks()

	// Step 3: 绑定窗口显示/聚焦/隐藏/最小化/关闭事件，兼顾托盘零开销与权限即时刷新。
	rt.bindWindowVisibilityCallbacks()
}

// bindWindowPreferenceCallbacks 注册窗口背景材质与关闭隐藏 Dock 偏好的实时同步回调。
func (rt *desktopRuntime) bindWindowPreferenceCallbacks() {
	// Step 1: 响应用户切换素白/玻璃/通透窗口材质并动态更新原生 Vibrancy。
	app.SetWindowStyleSyncCallback(rt.svc, func(style string) {
		if rt.quitting.Load() || rt.mainWin == nil {
			return
		}
		rt.mainWin.SetVibrancy(vibrancyForWindowStyle(style))
	})

	// Step 2: 响应隐藏程序坞图标开关，窗口处于隐藏态时实时调整 ActivationPolicy。
	app.SetHideDockSyncCallback(rt.svc, func(hide bool) {
		rt.hideDockOnClose.Store(hide)
		if rt.quitting.Load() || rt.mainWin == nil {
			return
		}
		if !hide {
			mygo.App.SetActivationPolicy(mygo.ActivationPolicyRegular)
		} else if !rt.mainWin.IsVisible() {
			mygo.App.SetActivationPolicy(mygo.ActivationPolicyAccessory)
		}
	})
}

// bindWindowVisibilityCallbacks 绑定窗口可见性与关闭拦截事件，并在回到前台时刷新系统权限。
func (rt *desktopRuntime) bindWindowVisibilityCallbacks() {
	// Step 1: 显示、恢复或获得焦点时标记窗口可见，并异步探测权限授权变化。
	onBecomeVisible := func() {
		app.SetWindowVisible(rt.svc, true)
		go app.RefreshPermissions(rt.svc)
	}
	rt.mainWin.OnShow(onBecomeVisible)
	rt.mainWin.OnRestore(onBecomeVisible)
	rt.mainWin.OnFocus(func() { go app.RefreshPermissions(rt.svc) })

	// Step 2: 隐藏或最小化时通知服务端跳过全量快照构建，保持后台 0 分配。
	rt.mainWin.OnHide(func() { app.SetWindowVisible(rt.svc, false) })
	rt.mainWin.OnMinimize(func() { app.SetWindowVisible(rt.svc, false) })

	// Step 3: 拦截主窗口关闭按钮为隐藏到托盘，按配置决定是否隐藏 Dock 图标。
	rt.mainWin.OnClose(func(e *mygo.CloseEvent) {
		if rt.quitting.Load() {
			return
		}
		e.PreventDefault()
		app.SetWindowVisible(rt.svc, false)
		rt.mainWin.Hide()
		if rt.hideDockOnClose.Load() {
			mygo.App.SetActivationPolicy(mygo.ActivationPolicyAccessory)
		}
	})
}

// showMainWindow 恢复 Dock 图标（如需要）、取消最小化并将主窗口置前聚焦。
func (rt *desktopRuntime) showMainWindow() {
	// Step 1: 窗口未就绪时直接返回，否则先恢复常规 Dock 激活策略。
	if rt.mainWin == nil {
		return
	}
	if rt.hideDockOnClose.Load() {
		mygo.App.SetActivationPolicy(mygo.ActivationPolicyRegular)
	}

	// Step 2: 取消最小化、标记可见、置前聚焦并异步检查权限状态。
	if rt.mainWin.IsMinimized() {
		rt.mainWin.Restore()
	}
	app.SetWindowVisible(rt.svc, true)
	rt.mainWin.Show()
	rt.mainWin.Focus()
	go app.RefreshPermissions(rt.svc)
}

// onBeforeQuit 在退出前按安全顺序注销主线程回调、停止托盘协程并同步关闭 AU05 服务。
func (rt *desktopRuntime) onBeforeQuit(*mygo.QuitEvent) {
	// Step 1: 优先注销所有主线程与 UI 回调，防止后台协程在退出期阻塞主线程死锁。
	rt.quitting.Store(true)
	macos.ClearWorkspaceChangeCallback()
	macos.SetMainThreadDispatcher(nil)
	app.SetTraySyncCallback(rt.svc, nil)
	app.SetTraySummaryCallback(rt.svc, nil)
	app.SetThemeSyncCallback(rt.svc, nil)
	app.SetWindowStyleSyncCallback(rt.svc, nil)
	app.SetHideDockSyncCallback(rt.svc, nil)
	app.SetHUDFeedbackCallback(rt.svc, nil)
	rt.trayStopOnce.Do(func() { close(rt.trayStopCh) })

	// Step 2: 释放防休眠锁并取消应用上下文。
	if rt.releaseKeepRunning != nil {
		rt.releaseKeepRunning()
		rt.releaseKeepRunning = nil
	}
	if rt.appCancel != nil {
		rt.appCancel()
	}

	// Step 3: 同步关闭服务、落盘统计数据并向 AU05 发送 Software Offline 归还离线预设。
	_ = app.CloseService(rt.svc)
}

// registerHUDCallback 注册后台静默系统通知回调，仅在主窗口隐藏或最小化时轻提示。
func (rt *desktopRuntime) registerHUDCallback() {
	// Step 1: 注册 HUD 回调并过滤退出态或不支持系统通知的环境。
	app.SetHUDFeedbackCallback(rt.svc, func(title, body string) {
		if rt.quitting.Load() || rt.mainWin == nil || !mygo.NotificationsSupported() {
			return
		}
		// Step 2: 在独立协程中检查窗口可见态并发送带超时的静默系统通知。
		go func() {
			if rt.quitting.Load() || (rt.mainWin.IsVisible() && !rt.mainWin.IsMinimized()) {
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
}

// vibrancyForWindowStyle 将 Meso 窗口材质偏好映射为 MyGo 原生 macOS Vibrancy 枚举。
func vibrancyForWindowStyle(style string) mygo.Vibrancy {
	// Step 1: 规范化窗口材质并映射至原生玻璃、通透 HUD 或无特效模式。
	switch config.NormalizeWindowStyle(style) {
	case config.WindowStyleGlass:
		return mygo.VibrancyGlass
	case config.WindowStyleTranslucent:
		return mygo.VibrancyHUD
	default:
		return mygo.VibrancyNone
	}
}

// applyMyGoTheme 将应用主题偏好同步至 MyGo 原生窗口与系统外观源。
func applyMyGoTheme(theme string) {
	// Step 1: 规范化主题字符串并应用到 MyGo 全局主题控制器。
	switch config.NormalizeTheme(theme) {
	case config.ThemeLight:
		mygo.Theme.SetSource(mygo.ThemeLight)
	case config.ThemeDark:
		mygo.Theme.SetSource(mygo.ThemeDark)
	default:
		mygo.Theme.SetSource(mygo.ThemeSystem)
	}
}
