//go:build darwin

package macos

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync/atomic"
)

// isMainThread 判断当前 goroutine 是否正运行在 AppKit 主线程上（支持单元测试模式覆写）。
func isMainThread() bool {
	// Step 1: 优先检查测试覆写模式，否则通过 NSThread.isMainThread 查询真实线程状态。
	switch testIsMainThreadMode.Load() {
	case 1:
		return false
	case 2:
		return true
	}
	if !darwinLib.objcReady || darwinLib.clsNSThread == 0 || darwinLib.selIsMainThread == 0 {
		return false
	}
	return darwinLib.objcMsgSendBool0(darwinLib.clsNSThread, darwinLib.selIsMainThread) != 0
}

// runOnMainThreadIfAvailable 在已注册主线程调度器且当前不在主线程时，以有界超时将回调安全派发到主线程。
func runOnMainThreadIfAvailable(ctx context.Context, fn func()) error {
	// Step 1: 规范化上下文并检查是否已提前取消。
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	// Step 2: 若无主线程调度器或已在主线程上，则直接内联执行。
	dispatch := getMainThreadDispatcher()
	if dispatch == nil || isMainThread() {
		fn()
		return nil
	}

	// Step 3: 异步投递至主线程调度器，防止回调被丢弃或退出时发生永久阻塞。
	done := make(chan struct{})
	var ran atomic.Bool
	go func() {
		defer close(done)
		dispatch(func() {
			if ctx.Err() != nil {
				return
			}
			ran.Store(true)
			fn()
		})
	}()
	select {
	case <-done:
		if !ran.Load() {
			if err := ctx.Err(); err != nil {
				return err
			}
			return context.Canceled
		}
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// runWithTISLock 在 tisMu 串行锁与自动释放池保护下执行 Carbon TIS 调用，并在 GUI 模式下安全切回主线程。
func runWithTISLock(ctx context.Context, fn func()) error {
	// Step 1: 构造带锁、OS 线程绑定和自动释放池的执行闭包，避免在主线程等待期间持有 tisMu。
	execUnderTISLock := func() {
		tisMu.Lock()
		defer tisMu.Unlock()
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		if darwinLib.objcReady && darwinLib.objcAutoreleasePoolPush != nil && darwinLib.objcAutoreleasePoolPop != nil {
			pool := darwinLib.objcAutoreleasePoolPush()
			defer darwinLib.objcAutoreleasePoolPop(pool)
		}
		fn()
	}

	// Step 2: 通过主线程安全派发器执行 Carbon HIToolbox TIS 逻辑。
	return runOnMainThreadIfAvailable(ctx, execUnderTISLock)
}

// ListInputSourceIDs 返回当前已启用的所有 macOS Carbon TIS 输入源 ID。
func ListInputSourceIDs() ([]string, error) {
	// Step 1: 加载系统框架并校验 Carbon TIS 符号可用性。
	if err := darwinLib.load(); err != nil {
		return nil, err
	}
	if darwinLib.tisCreateInputSourceList == nil || darwinLib.kTISPropertyInputSourceID == 0 {
		return nil, errors.New("Carbon TIS APIs unavailable")
	}

	// Step 2: 在有界超时内枚举已启用输入源列表并提取输入源 ID 字符串。
	ctx, cancel := context.WithTimeout(context.Background(), tisDispatchTimeout)
	defer cancel()

	var out []string
	if err := runWithTISLock(ctx, func() {
		list := darwinLib.tisCreateInputSourceList(0, 0)
		if list == 0 {
			return
		}
		defer darwinLib.cfRelease(list)

		count := darwinLib.cfArrayGetCount(list)
		out = make([]string, 0, count)
		for i := int64(0); i < count; i++ {
			src := darwinLib.cfArrayGetValueAtIndex(list, i)
			if src == 0 {
				continue
			}
			idRef := darwinLib.tisGetInputSourceProperty(src, darwinLib.kTISPropertyInputSourceID)
			if idStr, ok := darwinLib.goStr(idRef); ok && idStr != "" {
				out = append(out, idStr)
			}
		}
	}); err != nil {
		return nil, err
	}
	return out, nil
}

// ListInputSourceIDs 实现 Executor.ListInputSourceIDs，返回已启用的输入源 ID 列表。
func (e *DarwinExecutor) ListInputSourceIDs() []string {
	ids, err := ListInputSourceIDs()
	if err != nil {
		return nil
	}
	return ids
}

// isTISSourceSelectCapable 判断指定的 TISInputSourceRef 是否允许被程序选中。
func isTISSourceSelectCapable(src uintptr) bool {
	// Step 1: 查询 kTISPropertyInputSourceIsSelectCapable 布尔属性以过滤不可选父源。
	if darwinLib.kTISPropertyInputSourceSelectCap == 0 {
		return true
	}
	val := darwinLib.tisGetInputSourceProperty(src, darwinLib.kTISPropertyInputSourceSelectCap)
	if val == 0 || darwinLib.cfGetTypeID(val) != darwinLib.cfBooleanGetTypeID() {
		return true
	}
	return darwinLib.cfBooleanGetValue(val) != 0
}

type tisCandidate struct {
	src uintptr
	id  string
}

// collectTISMatches 在已启用输入源列表中收集与目标 ID 精确匹配或子模式前缀匹配的可选候选源。
func collectTISMatches(list uintptr, wantLower string) []tisCandidate {
	// Step 1: 遍历 TIS 数组，分别收集精确匹配项与子输入模式（如 .pinyin）。
	prefixLower := wantLower + "."
	var exact []tisCandidate
	var children []tisCandidate

	count := darwinLib.cfArrayGetCount(list)
	for i := int64(0); i < count; i++ {
		src := darwinLib.cfArrayGetValueAtIndex(list, i)
		if src == 0 || !isTISSourceSelectCapable(src) {
			continue
		}
		idRef := darwinLib.tisGetInputSourceProperty(src, darwinLib.kTISPropertyInputSourceID)
		idStr, ok := darwinLib.goStr(idRef)
		if !ok || idStr == "" {
			continue
		}
		lower := strings.ToLower(idStr)
		if lower == wantLower {
			exact = append(exact, tisCandidate{src: src, id: idStr})
		} else if strings.HasPrefix(lower, prefixLower) {
			children = append(children, tisCandidate{src: src, id: idStr})
		}
	}
	return append(exact, children...)
}

// SelectInputSource 切换 macOS 当前激活输入源，支持精确匹配及其所有可选子模式（如豆包 .pinyin）。
func (e *DarwinExecutor) SelectInputSource(ctx context.Context, sourceID string) error {
	// Step 1: 校验参数、上下文状态以及 Carbon TIS API 可用性。
	want := strings.TrimSpace(sourceID)
	if want == "" {
		return ErrInputSourceNotFound
	}
	if err := darwinLib.load(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if darwinLib.tisCreateInputSourceList == nil || darwinLib.kTISPropertyInputSourceID == 0 {
		return errors.New("Carbon TIS APIs unavailable")
	}

	// Step 2: 在 TIS 主线程保护下查找候选输入源并依次尝试切换。
	subCtx, cancel := context.WithTimeout(ctx, tisDispatchTimeout)
	defer cancel()

	var selectErr error
	if err := runWithTISLock(subCtx, func() {
		list := darwinLib.tisCreateInputSourceList(0, 0)
		if list == 0 {
			selectErr = fmt.Errorf("%w: %s", ErrInputSourceNotFound, want)
			return
		}
		defer darwinLib.cfRelease(list)

		candidates := collectTISMatches(list, strings.ToLower(want))
		if len(candidates) == 0 {
			selectErr = fmt.Errorf("%w: %s", ErrInputSourceNotFound, want)
			return
		}
		var lastStatus int32
		var lastID string
		for _, c := range candidates {
			status := darwinLib.tisSelectInputSource(c.src)
			if status == 0 {
				return
			}
			lastStatus = status
			lastID = c.id
		}
		selectErr = fmt.Errorf("TISSelectInputSource(%q) failed with OSStatus %d", lastID, lastStatus)
	}); err != nil {
		return err
	}
	return selectErr
}
