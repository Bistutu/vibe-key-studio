//go:build darwin

package macos

import (
	"fmt"
	"os/exec"
	"strings"
)

// DarwinExecutor 使用 purego（CGO_ENABLED=0）在 macOS 上实现 Executor 接口。
type DarwinExecutor struct{}

// NewExecutor 返回当前 macOS 平台的原生执行器实例。
func NewExecutor() Executor {
	return &DarwinExecutor{}
}

// CheckPermissions 检查当前进程的 macOS 辅助功能与输入监控授权状态。
func (e *DarwinExecutor) CheckPermissions() PermissionStatus {
	// Step 1: 加载所需的 macOS 系统框架符号。
	if err := darwinLib.load(); err != nil {
		return PermissionStatus{
			Details: fmt.Sprintf("failed to load macOS frameworks: %v", err),
		}
	}

	// Step 2: 查询辅助功能与 IOKit 输入监控权限并汇总提示信息。
	ax := darwinLib.axIsProcessTrusted() != 0
	inputMon := false
	var notes []string

	if !ax {
		notes = append(notes, "Accessibility not granted (required for keyboard shortcuts, PTT & knob scroll)")
	}
	if darwinLib.iohidCheckAccess != nil {
		access := darwinLib.iohidCheckAccess(kIOHIDRequestTypeListen)
		inputMon = access == kIOHIDAccessTypeGranted
		if !inputMon {
			notes = append(notes, "Input Monitoring not granted (may be required for USB HID input reports)")
		}
	}

	return PermissionStatus{
		Accessibility:   ax,
		InputMonitoring: inputMon,
		Details:         strings.Join(notes, "; "),
	}
}

// RequestAccessibility 触发系统辅助功能授权弹窗，若选项不可用则直接打开系统设置。
func (e *DarwinExecutor) RequestAccessibility() error {
	// Step 1: 确认底层框架与 kAXTrustedCheckOptionPrompt 常量已就绪。
	if err := darwinLib.load(); err != nil {
		return err
	}
	if darwinLib.kAXTrustedCheckOptionPrompt == 0 || darwinLib.kCFBooleanTrue == 0 {
		return e.OpenSystemSettings("accessibility")
	}

	// Step 2: 构造单键值 CFDictionary 并调用 AXIsProcessTrustedWithOptions 唤起系统授权提示。
	key := darwinLib.kAXTrustedCheckOptionPrompt
	val := darwinLib.kCFBooleanTrue
	dict := darwinLib.cfDictionaryCreate(
		kCFAllocatorDefault,
		&key,
		&val,
		1,
		darwinLib.kCFTypeDictionaryKeyCallbacks,
		darwinLib.kCFTypeDictionaryValCallbacks,
	)
	if dict == 0 {
		return e.OpenSystemSettings("accessibility")
	}
	defer darwinLib.cfRelease(dict)
	_ = darwinLib.axIsProcessTrustedWithOptions(dict)
	return nil
}

// OpenSystemSettings 打开指定的 macOS 隐私与安全性设置面板。
func (e *DarwinExecutor) OpenSystemSettings(pane string) error {
	// Step 1: 将面板标识映射为系统偏好设置深链并调用 open 打开。
	var target string
	switch strings.ToLower(strings.TrimSpace(pane)) {
	case "accessibility", "":
		target = "x-apple.systempreferences:com.apple.preference.security?Privacy_Accessibility"
	case "input_monitoring", "input-monitoring", "listen_event":
		target = "x-apple.systempreferences:com.apple.preference.security?Privacy_ListenEvent"
	default:
		return fmt.Errorf("unknown system settings pane %q", pane)
	}
	return exec.Command("/usr/bin/open", target).Run()
}
