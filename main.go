package main

import (
	"context"
	"embed"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/egoist/mygo"
	"vibe-key-studio/internal/app"
	"vibe-key-studio/internal/macos"
)

//go:embed all:frontend/dist
var embeddedFrontend embed.FS

// main 是 Vibe Key Studio 进程入口，负责解析启动参数并分派至代码生成、无头桥接或桌面 GUI 模式。
func main() {
	// Step 1: 解析命令行参数并处理 --version 快速退出路径。
	headlessBridge := flag.String("headless-bridge", "", "Run headless StudioService + HTTP/SSE bridge on addr (e.g. 127.0.0.1:17866) without AppKit GUI")
	showVersion := flag.Bool("version", false, "Print version information and exit")
	flag.Parse()

	displayVer := strings.TrimPrefix(app.Version, "v")
	if *showVersion {
		fmt.Printf("Vibe Key Studio %s (%s)\n", displayVer, app.Commit)
		return
	}

	// Step 2: 处理 mygo generate 纯反射代码生成模式，不触碰本地配置或硬件。
	if os.Getenv("MYGO_GENERATE") != "" {
		mygo.Bind(&app.StudioService{})
		if err := mygo.App.Run(); err != nil {
			log.Fatal(err)
		}
		return
	}

	// Step 3: 桌面模式下先获取单实例锁，再初始化 StudioService 避免重复占用硬件与端口。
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

	// Step 4: 根据参数进入无头 HTTP/SSE 桥接服务或 macOS 桌面应用主循环。
	if *headlessBridge != "" {
		runHeadlessBridge(svc, *headlessBridge)
		return
	}
	runDesktopApp(svc, displayVer)
}

// runHeadlessBridge 以无界面守护模式运行 StudioService 与本地回环 HTTP/SSE 桥接服务。
func runHeadlessBridge(svc *app.StudioService, addr string) {
	// Step 1: 开启无头模式并监听系统中断信号以保证优雅退出。
	macos.SetHeadlessMode(true)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// Step 2: 启动核心服务并确保进程退出时同步归还 AU05 离线模式。
	if err := app.StartService(svc, ctx); err != nil {
		log.Fatalf("start studio service: %v", err)
	}
	defer func() {
		_ = app.CloseService(svc)
	}()

	// Step 3: 在回环地址上提供 HTTP JSON + SSE 接口直到上下文取消。
	if err := app.ServeHTTPBridge(ctx, addr, svc); err != nil {
		log.Fatalf("serve headless bridge: %v", err)
	}
}
