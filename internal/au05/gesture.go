package au05

import (
	"sync"
	"time"
)

const (
	// DefaultLongPressThreshold 为默认长按判定时长。
	DefaultLongPressThreshold = 450 * time.Millisecond
	// MinLongPressThreshold 为允许的最小运行时长按判定时长。
	MinLongPressThreshold = 150 * time.Millisecond
	// MaxLongPressThreshold 为允许的最大运行时长按判定时长。
	MaxLongPressThreshold = 1500 * time.Millisecond
	// DefaultDoublePressWindow 为默认双击判定时间窗口。
	DefaultDoublePressWindow = 260 * time.Millisecond
	// MinDoublePressWindow 为允许的最小双击判定窗口。
	MinDoublePressWindow = 150 * time.Millisecond
	// MaxDoublePressWindow 为允许的最大双击判定窗口（与 config.DevicePrefs 对齐为 500ms）。
	MaxDoublePressWindow = 500 * time.Millisecond
	// DefaultDebounceWindow 为机械轴释放回弹抗抖窗口（仅拦截快速 up->down 抖动，保持 PTT 首按 0ms 延迟）。
	DefaultDebounceWindow = 20 * time.Millisecond
	// DefaultStaleHoldTimeout 用于在 2.4GHz 丢弃 Up 包后自动恢复卡住的按键槽位。
	DefaultStaleHoldTimeout = 60 * time.Second
)

// GestureRecognizer 将 AU05 原始按压边沿识别为原始 Down/Up 以及短按、双击、长按与旋钮旋转手势。
type GestureRecognizer struct {
	emitMu             sync.Mutex // 串行化事件分发顺序（保证 Down -> LongPress -> Up / DoublePress）
	mu                 sync.Mutex
	longPressThreshold time.Duration
	doublePressWindow  time.Duration
	debounceWindow     time.Duration
	staleHoldTimeout   time.Duration
	emit               func(InputEvent)
	nowFn              func() time.Time
	afterFunc          func(time.Duration, func()) *time.Timer
	slots              [controlCount]pressState
	lastUpAt           [controlCount]time.Time
	suppressedBounces  uint64
}

type pressState struct {
	active             bool
	gen                uint64
	downAt             time.Time
	logicalAction      uint8
	simulated          bool
	longFired          bool
	timer              *time.Timer
	doublePressEnabled bool
	pendingSingle      bool
	pendingSingleGen   uint64
	pendingSingleDurMs int64
	pendingSingleLog   uint8
	pendingSingleSim   bool
	doubleTimer        *time.Timer
	inSecondTap        bool
}

// NewGestureRecognizer 创建新的 AU05 手势识别器并绑定输出回调。
func NewGestureRecognizer(threshold time.Duration, emit func(InputEvent)) *GestureRecognizer {
	// Step 1: 兜底默认长按阈值并初始化识别器状态。
	if threshold <= 0 {
		threshold = DefaultLongPressThreshold
	}
	return &GestureRecognizer{
		longPressThreshold: threshold,
		doublePressWindow:  DefaultDoublePressWindow,
		debounceWindow:     DefaultDebounceWindow,
		staleHoldTimeout:   DefaultStaleHoldTimeout,
		emit:               emit,
		nowFn:              time.Now,
	}
}

// SetDoublePressEnabled 按控件启用或禁用软件双击识别（禁用时保持 0ms 短按延迟）。
func (g *GestureRecognizer) SetDoublePressEnabled(ctrl ControlID, enabled bool) {
	// Step 1: 过滤非法或旋钮控件并在串行锁内更新双击开关。
	if !ctrl.IsValid() || ctrl.IsRotary() {
		return
	}
	g.emitMu.Lock()
	defer g.emitMu.Unlock()
	g.mu.Lock()
	st := &g.slots[int(ctrl)]
	st.doublePressEnabled = enabled

	// Step 2: 若关闭双击且存在挂起的单击定时器，立即取消以避免延迟误触。
	if !enabled && st.pendingSingle {
		st.pendingSingle = false
		st.pendingSingleGen++
		if st.doubleTimer != nil {
			st.doubleTimer.Stop()
		}
	}
	g.mu.Unlock()
}

// SetLongPressThreshold 动态更新长按判定阈值（自动钳位到 150ms..1500ms）。
func (g *GestureRecognizer) SetLongPressThreshold(d time.Duration) {
	// Step 1: 将目标阈值钳位到安全范围。
	if d <= 0 {
		d = DefaultLongPressThreshold
	} else if d < MinLongPressThreshold {
		d = MinLongPressThreshold
	} else if d > MaxLongPressThreshold {
		d = MaxLongPressThreshold
	}

	// Step 2: 在互斥锁保护下写入最新长按阈值。
	g.mu.Lock()
	g.longPressThreshold = d
	g.mu.Unlock()
}

// LongPressThreshold 返回当前生效的长按判定阈值。
func (g *GestureRecognizer) LongPressThreshold() time.Duration {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.longPressThreshold
}

// SetDoublePressWindow 动态更新双击判定窗口（自动钳位到 150ms..500ms）。
func (g *GestureRecognizer) SetDoublePressWindow(d time.Duration) {
	// Step 1: 将目标窗口钳位到安全范围（150ms..500ms）。
	if d <= 0 {
		d = DefaultDoublePressWindow
	} else if d < MinDoublePressWindow {
		d = MinDoublePressWindow
	} else if d > MaxDoublePressWindow {
		d = MaxDoublePressWindow
	}

	// Step 2: 在互斥锁保护下更新双击判定窗口。
	g.mu.Lock()
	g.doublePressWindow = d
	g.mu.Unlock()
}

// DoublePressWindow 返回当前生效的双击判定窗口。
func (g *GestureRecognizer) DoublePressWindow() time.Duration {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.doublePressWindow
}

// SetStaleHoldTimeout 配置无线丢弃 Up 报文后的超时自恢复时长。
func (g *GestureRecognizer) SetStaleHoldTimeout(d time.Duration) {
	g.mu.Lock()
	if d < 0 {
		d = 0
	}
	g.staleHoldTimeout = d
	g.mu.Unlock()
}

// SetDebounceWindow 配置机械轴快速 up->down 抖动抑制窗口（<=0 表示禁用）。
func (g *GestureRecognizer) SetDebounceWindow(d time.Duration) {
	g.mu.Lock()
	if d < 0 {
		d = 0
	}
	g.debounceWindow = d
	g.mu.Unlock()
}

// SuppressedBounces 返回已被过滤的机械轴回弹抖动次数。
func (g *GestureRecognizer) SuppressedBounces() uint64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.suppressedBounces
}

// HandleRaw 处理单次物理按键或旋钮边沿并路由至对应状态机分支。
func (g *GestureRecognizer) HandleRaw(ctrl ControlID, pressed bool, logicalAction uint8, simulated bool) {
	// Step 1: 过滤非法控件并优先走零分配旋钮快速路径。
	if !ctrl.IsValid() {
		return
	}
	now := g.nowFn()
	if ctrl.IsRotary() {
		g.handleRotary(ctrl, pressed, logicalAction, simulated, now)
		return
	}

	// Step 2: 在 emitMu 串行保护下分发按下或抬起状态转换。
	g.emitMu.Lock()
	defer g.emitMu.Unlock()
	if pressed {
		g.handlePressDownLocked(ctrl, logicalAction, simulated, now)
		return
	}
	g.handlePressUpLocked(ctrl, logicalAction, simulated, now)
}

// handleRotary 处理仅发送按下脉冲的旋钮顺/逆时针旋转事件（0 allocs/op）。
func (g *GestureRecognizer) handleRotary(ctrl ControlID, pressed bool, logicalAction uint8, simulated bool, now time.Time) {
	// Step 1: 忽略旋钮上的伪抬起边沿并确定旋转方向手势。
	if !pressed {
		return
	}
	gesture := GestureRotateCW
	if ctrl == ControlKnobCCW {
		gesture = GestureRotateCCW
	}

	// Step 2: 串行派发旋转事件。
	g.emitMu.Lock()
	g.dispatch(InputEvent{
		Control:       ctrl,
		ControlName:   ctrl.String(),
		Gesture:       gesture,
		LogicalAction: logicalAction,
		Simulated:     simulated,
		Timestamp:     now,
	})
	g.emitMu.Unlock()
}

// handlePressDownLocked 在持有 emitMu 时处理普通按键或旋钮按压的按下边沿。
func (g *GestureRecognizer) handlePressDownLocked(ctrl ControlID, logicalAction uint8, simulated bool, now time.Time) {
	// Step 1: 检查重复按下与无线丢包卡死自恢复，并执行释放回弹抗抖。
	idx := int(ctrl)
	g.mu.Lock()
	st := &g.slots[idx]
	if st.active {
		if g.staleHoldTimeout > 0 && now.Sub(st.downAt) >= g.staleHoldTimeout {
			st.active = false
			st.longFired = false
			st.inSecondTap = false
			if st.timer != nil {
				st.timer.Stop()
			}
		} else {
			g.mu.Unlock()
			return
		}
	}
	if g.debounceWindow > 0 && !g.lastUpAt[idx].IsZero() && now.Sub(g.lastUpAt[idx]) < g.debounceWindow {
		g.suppressedBounces++
		g.mu.Unlock()
		return
	}

	// Step 2: 若存在挂起的单击窗口则晋升为第二次点击，并启动长按定时器。
	st.inSecondTap = false
	if st.pendingSingle {
		st.pendingSingle = false
		st.pendingSingleGen++
		if st.doubleTimer != nil {
			st.doubleTimer.Stop()
		}
		st.inSecondTap = true
	}
	st.active = true
	st.gen++
	st.downAt = now
	st.logicalAction = logicalAction
	st.simulated = simulated
	st.longFired = false
	g.armLongPressTimerLocked(st, ctrl)
	g.mu.Unlock()

	// Step 3: 立即派发 GestureDown（确保 PTT 首按 0ms 延迟）。
	g.dispatch(InputEvent{
		Control:       ctrl,
		ControlName:   ctrl.String(),
		Gesture:       GestureDown,
		LogicalAction: logicalAction,
		Simulated:     simulated,
		Timestamp:     now,
	})
}

// armLongPressTimerLocked 在持有 g.mu 时复用或创建单控件长按定时器。
func (g *GestureRecognizer) armLongPressTimerLocked(st *pressState, ctrl ControlID) {
	// Step 1: 测试钩子优先使用外部注入的 afterFunc，生产路径复用已有定时器实现零分配。
	if g.afterFunc != nil {
		if st.timer != nil {
			st.timer.Stop()
		}
		gen := st.gen
		st.timer = g.afterFunc(g.longPressThreshold, func() {
			g.fireLongPress(ctrl, gen)
		})
		return
	}
	if st.timer == nil {
		st.timer = time.AfterFunc(g.longPressThreshold, func() {
			g.fireLongPress(ctrl, 0)
		})
		return
	}
	st.timer.Reset(g.longPressThreshold)
}

// handlePressUpLocked 在持有 emitMu 时处理按键或旋钮按压的抬起边沿并派发最终手势。
func (g *GestureRecognizer) handlePressUpLocked(ctrl ControlID, logicalAction uint8, simulated bool, now time.Time) {
	// Step 1: 校验活跃状态并结算按压时长与防抖时间戳。
	idx := int(ctrl)
	g.mu.Lock()
	st := &g.slots[idx]
	if !st.active {
		g.mu.Unlock()
		return
	}
	st.active = false
	downAt := st.downAt
	longFired := st.longFired
	inSecondTap := st.inSecondTap
	st.inSecondTap = false
	downLogical, downSim := st.logicalAction, st.simulated
	if st.timer != nil {
		st.timer.Stop()
	}
	held := now.Sub(downAt)
	if g.debounceWindow == 0 || held >= g.debounceWindow {
		g.lastUpAt[idx] = now
	}
	durMs := max(held.Milliseconds(), 0)
	deferSingle := !longFired && held < g.longPressThreshold && !inSecondTap && st.doublePressEnabled && g.doublePressWindow > 0
	if deferSingle {
		g.armDoublePressTimerLocked(st, ctrl, durMs, downLogical, downSim)
	}
	g.mu.Unlock()

	// Step 2: 若抬起时已达到长按阈值且尚未触发，严格先派发 LongPress 再派发 Up。
	if !longFired && held >= g.longPressThreshold {
		g.dispatch(InputEvent{Control: ctrl, ControlName: ctrl.String(), Gesture: GestureLongPress, LogicalAction: downLogical, DurationMs: durMs, Simulated: downSim, Timestamp: now})
		g.dispatch(InputEvent{Control: ctrl, ControlName: ctrl.String(), Gesture: GestureUp, LogicalAction: logicalAction, DurationMs: durMs, Simulated: simulated, Timestamp: now})
		return
	}

	// Step 3: 派发 GestureUp，并根据是否二次点击或延迟单击派发 DoublePress / ShortPress。
	g.dispatch(InputEvent{Control: ctrl, ControlName: ctrl.String(), Gesture: GestureUp, LogicalAction: logicalAction, DurationMs: durMs, Simulated: simulated, Timestamp: now})
	if longFired || deferSingle {
		return
	}
	gesture := GestureShortPress
	if inSecondTap {
		gesture = GestureDoublePress
	}
	g.dispatch(InputEvent{Control: ctrl, ControlName: ctrl.String(), Gesture: gesture, LogicalAction: downLogical, DurationMs: durMs, Simulated: downSim, Timestamp: now})
}

// armDoublePressTimerLocked 在持有 g.mu 时记录待定单击并启动双击等待定时器。
func (g *GestureRecognizer) armDoublePressTimerLocked(st *pressState, ctrl ControlID, durMs int64, logical uint8, sim bool) {
	// Step 1: 写入待定单击元数据并递增代次防重入。
	st.pendingSingle = true
	st.pendingSingleGen++
	st.pendingSingleDurMs = durMs
	st.pendingSingleLog = logical
	st.pendingSingleSim = sim
	gen := st.pendingSingleGen

	// Step 2: 按测试钩子或复用定时器策略调度双击超时回调。
	if g.afterFunc != nil {
		if st.doubleTimer != nil {
			st.doubleTimer.Stop()
		}
		st.doubleTimer = g.afterFunc(g.doublePressWindow, func() {
			g.firePendingSingle(ctrl, gen)
		})
		return
	}
	if st.doubleTimer == nil {
		st.doubleTimer = time.AfterFunc(g.doublePressWindow, func() {
			g.firePendingSingle(ctrl, 0)
		})
		return
	}
	st.doubleTimer.Reset(g.doublePressWindow)
}

// firePendingSingle 在双击窗口到期且无二次按下时补发延迟的 GestureShortPress。
func (g *GestureRecognizer) firePendingSingle(ctrl ControlID, expectedGen uint64) {
	// Step 1: 串行检查挂起状态、代次与单调时间窗口，防止过期定时器误发。
	idx := int(ctrl)
	g.emitMu.Lock()
	defer g.emitMu.Unlock()

	g.mu.Lock()
	st := &g.slots[idx]
	now := g.nowFn()
	if !st.pendingSingle || st.active || (expectedGen != 0 && st.pendingSingleGen != expectedGen) {
		g.mu.Unlock()
		return
	}
	if !g.lastUpAt[idx].IsZero() && now.Sub(g.lastUpAt[idx]) < g.doublePressWindow {
		g.mu.Unlock()
		return
	}
	st.pendingSingle = false
	durMs, logical, sim := st.pendingSingleDurMs, st.pendingSingleLog, st.pendingSingleSim
	g.mu.Unlock()

	// Step 2: 派发单次短按手势事件。
	g.dispatch(InputEvent{
		Control:       ctrl,
		ControlName:   ctrl.String(),
		Gesture:       GestureShortPress,
		LogicalAction: logical,
		DurationMs:    durMs,
		Simulated:     sim,
		Timestamp:     now,
	})
}

// fireLongPress 在长按定时器到期时验证代次与时长并派发 GestureLongPress。
func (g *GestureRecognizer) fireLongPress(ctrl ControlID, expectedGen uint64) {
	// Step 1: 校验按压仍活跃、未触发过长按且单调持续时间达到完整长按阈值。
	idx := int(ctrl)
	g.emitMu.Lock()
	defer g.emitMu.Unlock()

	g.mu.Lock()
	st := &g.slots[idx]
	now := g.nowFn()
	if !st.active || st.longFired || (expectedGen != 0 && st.gen != expectedGen) || now.Sub(st.downAt) < g.longPressThreshold {
		g.mu.Unlock()
		return
	}
	st.longFired = true
	durMs := max(now.Sub(st.downAt).Milliseconds(), g.longPressThreshold.Milliseconds())
	logical, sim := st.logicalAction, st.simulated
	g.mu.Unlock()

	// Step 2: 派发长按手势事件。
	g.dispatch(InputEvent{
		Control:       ctrl,
		ControlName:   ctrl.String(),
		Gesture:       GestureLongPress,
		LogicalAction: logical,
		DurationMs:    durMs,
		Simulated:     sim,
		Timestamp:     now,
	})
}

// PressedControls 返回当前按住的非旋钮控件有序列表。
func (g *GestureRecognizer) PressedControls() []ControlID {
	// Step 1: 按固定顺序扫描 0..3 按压槽位。
	g.mu.Lock()
	defer g.mu.Unlock()
	out := make([]ControlID, 0, 4)
	for i := 0; i < 4; i++ {
		if g.slots[i].active {
			out = append(out, ControlID(i))
		}
	}
	return out
}

// Reset 停止所有活跃定时器并清空按压、双击挂起及防抖状态（串行等待在途回调完成）。
func (g *GestureRecognizer) Reset() {
	// Step 1: 先获取 emitMu 再获取 mu，保证已触发的回调在 Reset 返回前完成。
	g.emitMu.Lock()
	defer g.emitMu.Unlock()
	g.mu.Lock()
	defer g.mu.Unlock()

	// Step 2: 停止所有长按与双击定时器并清零槽位状态。
	for i := 0; i < controlCount; i++ {
		if g.slots[i].timer != nil {
			g.slots[i].timer.Stop()
		}
		if g.slots[i].doubleTimer != nil {
			g.slots[i].doubleTimer.Stop()
		}
		g.slots[i].active = false
		g.slots[i].longFired = false
		g.slots[i].pendingSingle = false
		g.slots[i].pendingSingleGen++
		g.slots[i].inSecondTap = false
		g.lastUpAt[i] = time.Time{}
	}
}

// dispatch 将识别出的输入事件投递给外部订阅回调。
func (g *GestureRecognizer) dispatch(ev InputEvent) {
	if g.emit != nil {
		g.emit(ev)
	}
}
