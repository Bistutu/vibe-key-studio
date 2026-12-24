package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"vibe-key-studio/internal/au05"
	"vibe-key-studio/internal/config"
	"vibe-key-studio/internal/macos"
	"vibe-key-studio/internal/targets"
)

const maxActivityEntries = 100

// ActivityEntry records a single dispatched hardware/UI/hook event for the studio activity feed.
type ActivityEntry struct {
	ID          string           `json:"id"`
	Timestamp   time.Time        `json:"timestamp"`
	Source      string           `json:"source"` // hardware | simulator | ui | hook
	Control     string           `json:"control"`
	Gesture     string           `json:"gesture"`
	LayerIndex  int              `json:"layerIndex"`
	TargetID    string           `json:"targetId"`
	TargetName  string           `json:"targetName"`
	ActionID    targets.ActionID `json:"actionId"`
	ActionLabel string           `json:"actionLabel"`
	OK          bool             `json:"ok"`
	Message     string           `json:"message"`
}

// ActionEngine translates AU05 InputEvents (and manual UI triggers) through the active Layer
// and context-smart rules into TargetManager actions, recording an ActivityEntry ring buffer.
type ActionEngine struct {
	mu sync.RWMutex

	store     *config.Store
	cfg       *config.AppConfig
	targetMgr *targets.TargetManager
	exec      macos.Executor

	activeLayer int
	activities  []ActivityEntry
	seq         atomic.Uint64
	nowFn       func() time.Time

	nextSubID int
	subs      map[int]func(ActivityEntry)
	ledHook   func(au05.LEDMode)
}

// NewActionEngine constructs an ActionEngine.
func NewActionEngine(cfg *config.AppConfig, store *config.Store, targetMgr *targets.TargetManager, executor macos.Executor) *ActionEngine {
	if cfg == nil {
		cfg = config.DefaultConfig()
	}
	cp := cfg.Clone()
	cp.Normalize()

	return &ActionEngine{
		store:       store,
		cfg:         cp,
		targetMgr:   targetMgr,
		exec:        executor,
		activeLayer: cp.ActiveLayer,
		activities:  make([]ActivityEntry, 0, maxActivityEntries),
		nowFn:       time.Now,
		subs:        make(map[int]func(ActivityEntry)),
	}
}

// SetLEDHintCallback registers an optional callback notified with recommended AU05 LEDMode
// when status-driven updates occur.
func (e *ActionEngine) SetLEDHintCallback(fn func(au05.LEDMode)) {
	e.mu.Lock()
	e.ledHook = fn
	e.mu.Unlock()
}

// Subscribe registers a callback invoked on every new ActivityEntry.
func (e *ActionEngine) Subscribe(fn func(ActivityEntry)) func() {
	if fn == nil {
		return func() {}
	}
	e.mu.Lock()
	e.nextSubID++
	id := e.nextSubID
	e.subs[id] = fn
	e.mu.Unlock()
	return func() {
		e.mu.Lock()
		delete(e.subs, id)
		e.mu.Unlock()
	}
}

// ActiveLayer returns the current 0-based layer index.
func (e *ActionEngine) ActiveLayer() int {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.activeLayer
}

// SetActiveLayer switches to a specific layer index and persists config if Store is attached.
func (e *ActionEngine) SetActiveLayer(idx int) error {
	e.mu.Lock()
	if idx < 0 || idx >= len(e.cfg.Layers) {
		e.mu.Unlock()
		return fmt.Errorf("layer index %d out of range [0, %d)", idx, len(e.cfg.Layers))
	}
	e.activeLayer = idx
	e.cfg.ActiveLayer = idx
	cfgCopy := e.cfg.Clone()
	store := e.store
	e.mu.Unlock()

	if store != nil {
		_ = store.Save(cfgCopy)
	}
	return nil
}

// Layers returns a copy of the configured keymap layers.
func (e *ActionEngine) Layers() []config.LayerConfig {
	e.mu.RLock()
	defer e.mu.RUnlock()
	cp := e.cfg.Clone()
	return cp.Layers
}

// UpdateLayers replaces the layer keymap configuration and persists it.
func (e *ActionEngine) UpdateLayers(layers []config.LayerConfig) error {
	if len(layers) == 0 {
		return errors.New("at least one layer is required")
	}
	e.mu.Lock()
	e.cfg.Layers = layers
	e.cfg.Normalize()
	if e.activeLayer >= len(e.cfg.Layers) {
		e.activeLayer = 0
		e.cfg.ActiveLayer = 0
	}
	cfgCopy := e.cfg.Clone()
	store := e.store
	e.mu.Unlock()

	if store != nil {
		return store.Save(cfgCopy)
	}
	return nil
}

// Activities returns a newest-first snapshot of up to 100 recent ActivityEntries.
func (e *ActionEngine) Activities() []ActivityEntry {
	e.mu.RLock()
	defer e.mu.RUnlock()
	out := make([]ActivityEntry, len(e.activities))
	copy(out, e.activities)
	return out
}

// RecordHookActivity appends a status-change event from hooks/watchers and updates LED hint.
func (e *ActionEngine) RecordHookActivity(snap targets.StatusSnapshot) {
	targetName := snap.TargetID
	if e.targetMgr != nil {
		if adapter, ok := e.targetMgr.Get(snap.TargetID); ok {
			targetName = adapter.Name()
		}
	}
	msg := string(snap.Status)
	if snap.Detail != "" {
		msg = fmt.Sprintf("%s · %s", snap.Status, snap.Detail)
	}

	e.mu.RLock()
	layerIdx := e.activeLayer
	ledHook := e.ledHook
	e.mu.RUnlock()

	e.appendActivity(ActivityEntry{
		ID:          e.nextID(),
		Timestamp:   e.nowFn(),
		Source:      "hook",
		Control:     snap.Source,
		Gesture:     string(snap.Status),
		LayerIndex:  layerIdx,
		TargetID:    snap.TargetID,
		TargetName:  targetName,
		ActionID:    targets.ActionCustom,
		ActionLabel: "状态同步",
		OK:          snap.Status != targets.StatusError,
		Message:     msg,
	})

	if ledHook != nil {
		ledHook(LEDModeForStatus(snap.Status))
	}
}

// LEDModeForStatus returns the recommended AU05 indicator LED mode for an AgentStatus.
func LEDModeForStatus(status targets.AgentStatus) au05.LEDMode {
	switch status {
	case targets.StatusWaitingApproval, targets.StatusRunning, targets.StatusError:
		return au05.LEDModeAlwaysOn
	default:
		return au05.LEDModeWorking
	}
}

// ResolveSmartAction maps context-smart actions (`smart_confirm`, `smart_cancel`) to concrete
// ActionIDs given the target's live AgentStatus.
func ResolveSmartAction(action targets.ActionID, status targets.AgentStatus) targets.ActionID {
	switch action {
	case targets.ActionSmartConfirm:
		if status == targets.StatusWaitingApproval {
			return targets.ActionApprove
		}
		return targets.ActionSend
	case targets.ActionSmartCancel:
		switch status {
		case targets.StatusWaitingApproval:
			return targets.ActionReject
		case targets.StatusRunning:
			return targets.ActionStop
		default:
			return targets.ActionNewChat
		}
	default:
		return action
	}
}

// HandleInputEvent processes a hardware or simulator au05.InputEvent.
// Raw GestureDown / GestureUp edges are ignored (returns nil) so only recognized gestures fire.
func (e *ActionEngine) HandleInputEvent(ctx context.Context, ev au05.InputEvent) *ActivityEntry {
	if ev.Gesture == au05.GestureDown || ev.Gesture == au05.GestureUp {
		return nil
	}

	e.mu.RLock()
	layerIdx := e.activeLayer
	if layerIdx < 0 || layerIdx >= len(e.cfg.Layers) {
		layerIdx = 0
	}
	layer := e.cfg.Layers[layerIdx]
	e.mu.RUnlock()

	actionStr, targetOverride := resolveLayerBinding(layer, ev.Control, ev.Gesture)
	if actionStr == "" {
		return nil
	}

	source := "hardware"
	if ev.Simulated {
		source = "simulator"
	}

	entry := e.ExecuteAction(
		ctx,
		source,
		ev.Control.String(),
		string(ev.Gesture),
		targets.ActionID(actionStr),
		targetOverride,
		nil,
	)
	return &entry
}

func resolveLayerBinding(layer config.LayerConfig, control au05.ControlID, gesture au05.GestureType) (string, string) {
	switch control {
	case au05.ControlKey1, au05.ControlKey2, au05.ControlKey3:
		idx := int(control)
		if idx >= len(layer.Keys) {
			return "", ""
		}
		slot := layer.Keys[idx]
		switch gesture {
		case au05.GestureShortPress:
			return strings.TrimSpace(slot.Short), strings.TrimSpace(slot.ShortTarget)
		case au05.GestureLongPress:
			if strings.TrimSpace(slot.Long) != "" {
				return strings.TrimSpace(slot.Long), strings.TrimSpace(slot.LongTarget)
			}
			return strings.TrimSpace(slot.Short), strings.TrimSpace(slot.ShortTarget)
		}
	case au05.ControlKnobPress:
		switch gesture {
		case au05.GestureShortPress:
			return strings.TrimSpace(layer.Knob.Press), ""
		case au05.GestureLongPress:
			return strings.TrimSpace(layer.Knob.LongPress), ""
		}
	case au05.ControlKnobCW:
		if gesture == au05.GestureRotateCW {
			return strings.TrimSpace(layer.Knob.CW), ""
		}
	case au05.ControlKnobCCW:
		if gesture == au05.GestureRotateCCW {
			return strings.TrimSpace(layer.Knob.CCW), ""
		}
	}
	return "", ""
}

// ExecuteAction resolves system/smart actions, executes against the active or overridden target,
// records an ActivityEntry, and notifies subscribers.
func (e *ActionEngine) ExecuteAction(
	ctx context.Context,
	source string,
	control string,
	gesture string,
	action targets.ActionID,
	targetOverride string,
	params map[string]any,
) ActivityEntry {
	if source == "" {
		source = "ui"
	}

	e.mu.RLock()
	layerIdx := e.activeLayer
	layerCount := len(e.cfg.Layers)
	e.mu.RUnlock()

	entry := ActivityEntry{
		ID:          e.nextID(),
		Timestamp:   e.nowFn(),
		Source:      source,
		Control:     control,
		Gesture:     gesture,
		LayerIndex:  layerIdx,
		ActionID:    action,
		ActionLabel: actionLabel(action),
		OK:          true,
	}

	// 1. Handle engine / device-level actions first.
	switch action {
	case targets.ActionNextLayer:
		next := 0
		if layerCount > 0 {
			next = (layerIdx + 1) % layerCount
		}
		_ = e.SetActiveLayer(next)
		entry.LayerIndex = next
		entry.TargetID = "system"
		entry.TargetName = "Vibe Key"
		entry.Message = fmt.Sprintf("切换到 Layer %d (%s)", next+1, e.layerName(next))
		e.appendActivity(entry)
		return entry

	case targets.ActionPrevLayer:
		prev := 0
		if layerCount > 0 {
			prev = (layerIdx - 1 + layerCount) % layerCount
		}
		_ = e.SetActiveLayer(prev)
		entry.LayerIndex = prev
		entry.TargetID = "system"
		entry.TargetName = "Vibe Key"
		entry.Message = fmt.Sprintf("切换到 Layer %d (%s)", prev+1, e.layerName(prev))
		e.appendActivity(entry)
		return entry

	case targets.ActionCycleTarget, targets.ActionPrevTarget:
		if e.targetMgr == nil {
			entry.OK = false
			entry.Message = "TargetManager 未初始化"
			e.appendActivity(entry)
			return entry
		}
		delta := 1
		if action == targets.ActionPrevTarget {
			delta = -1
		}
		nextID, err := e.targetMgr.CycleTarget(delta)
		if err != nil {
			entry.OK = false
			entry.Message = err.Error()
		} else {
			entry.TargetID = nextID
			entry.TargetName = e.targetName(nextID)
			entry.Message = fmt.Sprintf("已锁定目标: %s", entry.TargetName)
		}
		e.appendActivity(entry)
		return entry

	case targets.ActionToggleFollowMode:
		if e.targetMgr == nil {
			entry.OK = false
			entry.Message = "TargetManager 未初始化"
			e.appendActivity(entry)
			return entry
		}
		mode := e.targetMgr.ToggleRoutingMode()
		entry.TargetID = e.targetMgr.ActiveTargetID()
		entry.TargetName = e.targetName(entry.TargetID)
		if mode == config.RoutingAutoFollow {
			entry.Message = "路由模式: 自动跟随前景应用"
		} else {
			entry.Message = fmt.Sprintf("路由模式: 已锁定 %s", entry.TargetName)
		}
		e.appendActivity(entry)
		return entry

	case targets.ActionLockTarget:
		if e.targetMgr == nil {
			entry.OK = false
			entry.Message = "TargetManager 未初始化"
			e.appendActivity(entry)
			return entry
		}
		id := targetOverride
		if id == "" {
			id = e.targetMgr.ActiveTargetID()
		}
		if err := e.targetMgr.SetLockedTarget(id); err != nil {
			entry.OK = false
			entry.Message = err.Error()
		} else {
			entry.TargetID = id
			entry.TargetName = e.targetName(id)
			entry.Message = fmt.Sprintf("已锁定目标: %s", entry.TargetName)
		}
		e.appendActivity(entry)
		return entry
	}

	// 2. Resolve target adapter.
	if e.targetMgr == nil {
		entry.OK = false
		entry.Message = "TargetManager 未初始化"
		e.appendActivity(entry)
		return entry
	}

	var adapter targets.TargetAdapter
	if targetOverride != "" {
		a, ok := e.targetMgr.Get(targetOverride)
		if !ok {
			entry.OK = false
			entry.TargetID = targetOverride
			entry.Message = fmt.Sprintf("未找到目标应用 %q", targetOverride)
			e.appendActivity(entry)
			return entry
		}
		adapter = a
	} else {
		adapter = e.targetMgr.ActiveTarget()
	}

	if adapter == nil {
		entry.OK = false
		entry.Message = "当前没有可用的 AI 目标应用"
		e.appendActivity(entry)
		return entry
	}

	entry.TargetID = adapter.ID()
	entry.TargetName = adapter.Name()

	// 3. Resolve context-smart action based on live target status.
	liveStatus := e.targetMgr.GetStatus(adapter.ID()).Status
	effectiveAction := ResolveSmartAction(action, liveStatus)
	if effectiveAction != action {
		entry.ActionID = effectiveAction
		entry.ActionLabel = fmt.Sprintf("%s (%s)", actionLabel(effectiveAction), actionLabel(action))
	}

	// 4. Execute against adapter and handle graceful permission degradation.
	err := adapter.ExecuteAction(ctx, effectiveAction, params)
	if err != nil {
		entry.OK = false
		if errors.Is(err, macos.ErrAccessibilityRequired) {
			entry.Message = "需要授予 macOS 辅助功能 (Accessibility) 权限以发送快捷键/滚动，请前往「Hooks 与系统权限」开启"
		} else {
			entry.Message = err.Error()
		}
	} else {
		entry.Message = fmt.Sprintf("%s -> %s", adapter.Name(), actionLabel(effectiveAction))
	}

	e.appendActivity(entry)
	return entry
}

func (e *ActionEngine) nextID() string {
	n := e.seq.Add(1)
	return fmt.Sprintf("act-%d-%d", e.nowFn().UnixMilli(), n)
}

func (e *ActionEngine) layerName(idx int) string {
	e.mu.RLock()
	defer e.mu.RUnlock()
	if idx >= 0 && idx < len(e.cfg.Layers) {
		return e.cfg.Layers[idx].Name
	}
	return fmt.Sprintf("Layer %d", idx+1)
}

func (e *ActionEngine) targetName(id string) string {
	if e.targetMgr != nil {
		if a, ok := e.targetMgr.Get(id); ok {
			return a.Name()
		}
	}
	return id
}

func (e *ActionEngine) appendActivity(entry ActivityEntry) {
	e.mu.Lock()
	// Prepend newest-first and cap at maxActivityEntries.
	if len(e.activities) >= maxActivityEntries {
		e.activities = e.activities[:maxActivityEntries-1]
	}
	e.activities = append([]ActivityEntry{entry}, e.activities...)
	subs := make([]func(ActivityEntry), 0, len(e.subs))
	for _, fn := range e.subs {
		subs = append(subs, fn)
	}
	e.mu.Unlock()

	for _, fn := range subs {
		fn(entry)
	}
}

func actionLabel(id targets.ActionID) string {
	for _, meta := range targets.CanonicalActionCatalog() {
		if meta.ID == id {
			return meta.Label
		}
	}
	switch id {
	case targets.ActionLockTarget:
		return "锁定目标"
	case targets.ActionCustom:
		return "自定义动作"
	default:
		return string(id)
	}
}
