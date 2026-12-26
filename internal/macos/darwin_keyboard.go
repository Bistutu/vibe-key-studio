//go:build darwin

package macos

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// postKeyEvent 使用独立的 HID 事件源发送单次键盘按下或抬起 CGEvent，并显式写入修饰位。
func (e *DarwinExecutor) postKeyEvent(keyCode uint16, flags uint64, down bool) error {
	// Step 1: 创建键盘事件并写入虚拟键码与修饰标志。
	var downVal uint8
	if down {
		downVal = 1
	}
	ev := darwinLib.cgEventCreateKeyboardEvent(darwinLib.cgKeySource, keyCode, downVal)
	if ev == 0 {
		return errors.New("CGEventCreateKeyboardEvent returned NULL")
	}
	defer darwinLib.cfRelease(ev)
	if darwinLib.cgEventSetIntegerValueField != nil {
		darwinLib.cgEventSetIntegerValueField(ev, kCGKeyboardEventKeycode, int64(keyCode))
	}

	// Step 2: 始终显式设置 flags（包含 FlagNonCoalesced），防止混入用户物理按下的修饰键。
	darwinLib.cgEventSetFlags(ev, flags|FlagNonCoalesced)
	darwinLib.cgEventPost(kCGHIDEventTap, ev)
	return nil
}

// postFlagsChanged 发送单独修饰键（如右 Option / Fn）的 kCGEventFlagsChanged 事件。
func (e *DarwinExecutor) postFlagsChanged(keyCode uint16, flags uint64, down bool) error {
	// Step 1: 构造键盘事件并将其类型转换为 kCGEventFlagsChanged。
	var downVal uint8
	if down {
		downVal = 1
	}
	ev := darwinLib.cgEventCreateKeyboardEvent(darwinLib.cgKeySource, keyCode, downVal)
	if ev == 0 {
		return errors.New("CGEventCreateKeyboardEvent(flagsChanged) returned NULL")
	}
	defer darwinLib.cfRelease(ev)
	darwinLib.cgEventSetType(ev, kCGEventFlagsChanged)
	if darwinLib.cgEventSetIntegerValueField != nil {
		darwinLib.cgEventSetIntegerValueField(ev, kCGKeyboardEventKeycode, int64(keyCode))
	}

	// Step 2: 按下时附带目标设备修饰位，抬起时清空修饰位并投递到 HID 事件流。
	if down {
		darwinLib.cgEventSetFlags(ev, flags|FlagNonCoalesced)
	} else {
		darwinLib.cgEventSetFlags(ev, FlagNonCoalesced)
	}
	darwinLib.cgEventPost(kCGHIDEventTap, ev)
	return nil
}

// postKeyTap 发送带 8ms 保持间隔的完整按键按下与抬起周期，避免 Electron/AppKit 丢弃零时长脉冲。
func (e *DarwinExecutor) postKeyTap(keyCode uint16, flags uint64, soloModifier bool) error {
	// Step 1: 若为独立修饰键，则发送成对的 FlagsChanged 按下与抬起事件。
	if soloModifier {
		if err := e.postFlagsChanged(keyCode, flags, true); err != nil {
			return err
		}
		time.Sleep(keyTapHoldDelay)
		return e.postFlagsChanged(keyCode, flags, false)
	}

	// Step 2: 发送常规按键 Down -> 8ms -> Up，确保抬起事件始终配对发出。
	if err := e.postKeyEvent(keyCode, flags, true); err != nil {
		return err
	}
	time.Sleep(keyTapHoldDelay)
	return e.postKeyEvent(keyCode, flags, false)
}

// HoldKeyDown 按下并保持 Push-to-Talk 触发键（例如右 Option），直到调用 HoldKeyUp 释放。
func (e *DarwinExecutor) HoldKeyDown(ctx context.Context, keys []string) error {
	// Step 1: 解析触发键规格并校验辅助功能权限与上下文状态。
	spec, err := ParseHoldKey(keys)
	if err != nil {
		return err
	}
	if err := darwinLib.load(); err != nil {
		return err
	}
	if darwinLib.axIsProcessTrusted() == 0 {
		return ErrAccessibilityRequired
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	// Step 2: 按独立修饰键或常规组合键路径投递按下事件。
	if spec.IsSoloModifier {
		return e.postFlagsChanged(spec.KeyCode, spec.Flags, true)
	}
	return e.postKeyEvent(spec.KeyCode, spec.Flags, true)
}

// HoldKeyUp 释放 Push-to-Talk 触发键；刻意不因 ctx 取消而中止，防止修饰键卡死在按下状态。
func (e *DarwinExecutor) HoldKeyUp(_ context.Context, keys []string) error {
	// Step 1: 解析触发键规格并检查框架与辅助功能状态。
	spec, err := ParseHoldKey(keys)
	if err != nil {
		return err
	}
	if err := darwinLib.load(); err != nil {
		return err
	}
	if darwinLib.axIsProcessTrusted() == 0 {
		return ErrAccessibilityRequired
	}

	// Step 2: 投递对应的抬起事件释放按键。
	if spec.IsSoloModifier {
		return e.postFlagsChanged(spec.KeyCode, spec.Flags, false)
	}
	return e.postKeyEvent(spec.KeyCode, spec.Flags, false)
}

// SendShortcut 解析快捷键配置并向当前 macOS 窗口发送单次或双击快捷键。
func (e *DarwinExecutor) SendShortcut(ctx context.Context, keys []string) error {
	// Step 1: 解析快捷键并校验辅助功能权限与调用上下文。
	sc, err := ParseShortcut(keys)
	if err != nil {
		return err
	}
	if err := darwinLib.load(); err != nil {
		return err
	}
	if darwinLib.axIsProcessTrusted() == 0 {
		return ErrAccessibilityRequired
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	// Step 2: 发送首次按键脉冲；若为双击快捷键则等待 65ms 后发送第二次。
	if err := e.postKeyTap(sc.KeyCode, sc.Flags, sc.IsSoloModifier); err != nil {
		return err
	}
	if sc.IsDoubleTap {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(65 * time.Millisecond):
		}
		if err := e.postKeyTap(sc.KeyCode, sc.Flags, sc.IsSoloModifier); err != nil {
			return err
		}
	}
	return nil
}

// RunAppleScript 通过 /usr/bin/osascript 执行给定的 AppleScript 脚本并返回输出文本。
func (e *DarwinExecutor) RunAppleScript(ctx context.Context, script string) (string, error) {
	// Step 1: 拒绝空脚本并调用 osascript 收集标准输出与错误输出。
	if strings.TrimSpace(script) == "" {
		return "", errors.New("empty AppleScript")
	}
	out, err := exec.CommandContext(ctx, "/usr/bin/osascript", "-e", script).CombinedOutput()
	trimmed := strings.TrimSpace(string(out))
	if err != nil {
		return trimmed, fmt.Errorf("osascript: %w (%s)", err, trimmed)
	}
	return trimmed, nil
}

// readDictationSymbolicHotkey 读取并缓存 macOS 听写符号热键（条目 164），避免每次触发都拉起 plutil。
func readDictationSymbolicHotkey(ctx context.Context) (SymbolicHotkeyDictation, bool) {
	// Step 1: 优先命中 30 秒内存缓存。
	dictationCacheMu.Lock()
	if !dictationCacheAt.IsZero() && time.Since(dictationCacheAt) < dictationCacheTTL {
		val, ok := dictationCacheVal, dictationCacheOK
		dictationCacheMu.Unlock()
		return val, ok
	}
	dictationCacheMu.Unlock()

	// Step 2: 缓存未命中时读取系统 plist，仅在上下文未取消时写回缓存以防污染。
	val, ok := loadDictationSymbolicHotkeyUncached(ctx)
	if ctx.Err() != nil {
		return val, ok
	}
	dictationCacheMu.Lock()
	dictationCacheVal = val
	dictationCacheOK = ok
	dictationCacheAt = time.Now()
	dictationCacheMu.Unlock()
	return val, ok
}

// loadDictationSymbolicHotkeyUncached 通过 plutil 解析用户符号热键 plist 中的听写快捷键条目。
func loadDictationSymbolicHotkeyUncached(ctx context.Context) (SymbolicHotkeyDictation, bool) {
	// Step 1: 定位符号热键 plist 并借助 plutil 转换为 JSON。
	home, err := os.UserHomeDir()
	if err != nil {
		return SymbolicHotkeyDictation{}, false
	}
	plistPath := filepath.Join(home, "Library", "Preferences", "com.apple.symbolichotkeys.plist")
	out, err := exec.CommandContext(ctx, "/usr/bin/plutil", "-convert", "json", "-o", "-", plistPath).Output()
	if err != nil {
		return SymbolicHotkeyDictation{}, false
	}

	// Step 2: 解析 JSON 并校验条目 164 是否启用且键码有效。
	var parsed struct {
		AppleSymbolicHotKeys map[string]struct {
			Enabled bool `json:"enabled"`
			Value   struct {
				Parameters []int64 `json:"parameters"`
			} `json:"value"`
		} `json:"AppleSymbolicHotKeys"`
	}
	if err := json.Unmarshal(out, &parsed); err != nil {
		return SymbolicHotkeyDictation{}, false
	}
	entry, ok := parsed.AppleSymbolicHotKeys[dictationSymbolicHotkeyKey]
	if !ok || !entry.Enabled || len(entry.Value.Parameters) < 3 {
		return SymbolicHotkeyDictation{}, false
	}
	keyCode := entry.Value.Parameters[1]
	modFlags := entry.Value.Parameters[2]
	if keyCode < 0 || keyCode >= 0xFFFF {
		return SymbolicHotkeyDictation{}, false
	}
	return SymbolicHotkeyDictation{
		Enabled:   true,
		KeyCode:   uint16(keyCode),
		Modifiers: uint64(modFlags),
	}, true
}

// TriggerDictation 触发 macOS 原生听写，优先使用系统自定义热键，否则回退至双击 Fn/Globe。
func (e *DarwinExecutor) TriggerDictation(ctx context.Context) error {
	// Step 1: 确认底层框架与辅助功能权限已就绪。
	if err := darwinLib.load(); err != nil {
		return err
	}
	if darwinLib.axIsProcessTrusted() == 0 {
		return ErrAccessibilityRequired
	}

	// Step 2: 优先触发系统配置的听写热键，否则发送默认双击 Fn。
	if hk, ok := readDictationSymbolicHotkey(ctx); ok && hk.Enabled {
		return e.postKeyTap(hk.KeyCode, hk.Modifiers, false)
	}
	return e.SendShortcut(ctx, []string{"fn", "fn"})
}

// OpenURL 校验 URL 协议安全性并通过 /usr/bin/open -- 打开指定链接。
func (e *DarwinExecutor) OpenURL(ctx context.Context, rawURL string) error {
	// Step 1: 过滤危险协议并解析验证 URL 结构合法性。
	trimmed, err := ValidateOpenURL(rawURL)
	if err != nil {
		return err
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Scheme == "" {
		return fmt.Errorf("invalid URL %q", rawURL)
	}

	// Step 2: 使用 -- 分隔参数避免将 URL 误解析为命令行标志。
	return exec.CommandContext(ctx, "/usr/bin/open", "--", trimmed).Run()
}
