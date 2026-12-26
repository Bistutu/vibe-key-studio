package main

import (
	"fmt"
	"log"
	"strings"

	"github.com/egoist/mygo"
	"vibe-key-studio/internal/app"
	"vibe-key-studio/internal/config"
)

// initTray 创建顶部菜单栏托盘图标、启动标量摘要合流协程并注册托盘刷新回调。
func (rt *desktopRuntime) initTray() {
	// Step 1: 构建初始轻量标量摘要并创建 2x Retina 模板托盘图标。
	initialTray := app.BuildTraySummary(rt.svc)
	initialSig := traySignature(initialTray)
	tray, err := mygo.NewTray(mygo.TrayOptions{
		ID:             "vibe-key-studio-tray",
		Icon:           makeTemplateTrayIcon(),
		IconIsTemplate: true,
		ToolTip:        fmt.Sprintf("Vibe Key Studio v%s · AU05", rt.displayVer),
		Menu:           rt.buildTrayMenu(initialTray),
	})
	if err != nil {
		log.Printf("tray init warning: %v", err)
	}
	rt.trayIcon = tray

	// Step 2: 启动串行合流协程并注册非阻塞摘要推送回调。
	go rt.runTrayWorker(initialSig)
	app.SetTraySummaryCallback(rt.svc, rt.enqueueTraySummary)
}

// runTrayWorker 串行消费托盘摘要，仅在菜单可见字段签名变化时重建原生菜单。
func (rt *desktopRuntime) runTrayWorker(lastSig string) {
	// Step 1: 循环监听退出信号或最新托盘摘要事件。
	for {
		select {
		case <-rt.trayStopCh:
			return
		case st := <-rt.trayCh:
			if rt.quitting.Load() || rt.trayIcon == nil {
				return
			}
			// Step 2: 对比标量签名，无实质变化时跳过原生 NSMenu 重建。
			sig := traySignature(st)
			if sig == lastSig {
				continue
			}
			lastSig = sig
			rt.trayIcon.SetMenu(rt.buildTrayMenu(st))
		}
	}
}

// enqueueTraySummary 以覆盖最新策略将托盘摘要投入长度 1 通道，绝不阻塞广播热路径。
func (rt *desktopRuntime) enqueueTraySummary(st app.TraySummary) {
	// Step 1: 退出中直接丢弃，否则尝试非阻塞入队。
	if rt.quitting.Load() {
		return
	}
	select {
	case rt.trayCh <- st:
		return
	default:
	}

	// Step 2: 队列已满时弹出旧摘要并写入最新摘要实现零阻塞合流。
	select {
	case <-rt.trayCh:
	default:
	}
	select {
	case rt.trayCh <- st:
	default:
	}
}

// buildTrayMenu 根据轻量 TraySummary 构建 macOS 顶部菜单栏原生下拉菜单。
func (rt *desktopRuntime) buildTrayMenu(st app.TraySummary) *mygo.Menu {
	// Step 1: 构建顶部当前目标状态标题与打开主窗口入口。
	targetLabel := st.ActiveTargetName
	if targetLabel == "" {
		targetLabel = st.ActiveTargetID
	}
	header := fmt.Sprintf("目标: %s (%s) · L%d", targetLabel, string(st.ActiveStatus), st.ActiveLayer+1)
	items := []*mygo.MenuItem{
		{ID: "status-header", Label: header, Disabled: true},
		mygo.Separator(),
		{ID: "open", Label: "打开 Vibe Key Studio", Click: func(*mygo.MenuItem, *mygo.Window) { rt.showMainWindow() }},
		mygo.Separator(),
	}

	// Step 2: 追加各功能层单选项，点击后异步切换活动层。
	for idx, name := range st.LayerNames {
		layerIdx := idx
		items = append(items, &mygo.MenuItem{
			ID:      fmt.Sprintf("layer-%d", layerIdx),
			Label:   name,
			Type:    mygo.MenuItemRadio,
			Checked: st.ActiveLayer == layerIdx,
			Click:   func(*mygo.MenuItem, *mygo.Window) { go func() { _, _ = rt.svc.SetLayer(layerIdx) }() },
		})
	}

	// Step 3: 追加自动跟随开关、安全断开 AU05 与退出应用菜单项。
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
				go func() { _, _ = rt.svc.SetRoutingMode(next) }()
			},
		},
		&mygo.MenuItem{
			ID:    "safe-disconnect",
			Label: "安全断开 AU05（归还离线预设）",
			Click: func(*mygo.MenuItem, *mygo.Window) { go func() { _, _ = rt.svc.SafeDisconnectDevice() }() },
		},
		mygo.Separator(),
		&mygo.MenuItem{
			ID:    "quit",
			Label: "退出 Vibe Key Studio",
			Click: func(*mygo.MenuItem, *mygo.Window) { mygo.App.Quit() },
		},
	)
	return mygo.NewMenu(items)
}

// traySignature 计算托盘菜单可见字段的紧凑签名，用于跳过重复的 NSMenu 重建。
func traySignature(st app.TraySummary) string {
	// Step 1: 拼接目标、状态、路由模式、活动层及层名称生成稳定签名。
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
