package au05

import (
	"encoding/binary"
	"fmt"
	"strings"
	"sync"
	"time"
)

// ControlID identifies one of the 6 physical controls on the Ulanzi AU05 Vibe Key.
type ControlID uint8

const (
	ControlKey1      ControlID = 0 // Top / Voice key
	ControlKey2      ControlID = 1 // Middle / Confirm key
	ControlKey3      ControlID = 2 // Bottom / Cancel key
	ControlKnobPress ControlID = 3 // Rotary encoder click
	ControlKnobCW    ControlID = 4 // Rotary encoder clockwise (right)
	ControlKnobCCW   ControlID = 5 // Rotary encoder counter-clockwise (left)
)

// String returns the canonical snake_case identifier for the control.
func (c ControlID) String() string {
	switch c {
	case ControlKey1:
		return "key1"
	case ControlKey2:
		return "key2"
	case ControlKey3:
		return "key3"
	case ControlKnobPress:
		return "knob_press"
	case ControlKnobCW:
		return "knob_cw"
	case ControlKnobCCW:
		return "knob_ccw"
	default:
		return fmt.Sprintf("unknown_%d", uint8(c))
	}
}

// IsValid reports whether c is one of the 6 known AU05 physical controls.
func (c ControlID) IsValid() bool {
	return c <= ControlKnobCCW
}

// IsRotary reports whether c is a rotational detent (4 or 5), which only emits press pulses.
func (c ControlID) IsRotary() bool {
	return c == ControlKnobCW || c == ControlKnobCCW
}

// ParseControlID parses a canonical control name into a ControlID.
func ParseControlID(s string) (ControlID, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "key1", "key_1", "top", "voice":
		return ControlKey1, true
	case "key2", "key_2", "mid", "middle", "confirm":
		return ControlKey2, true
	case "key3", "key_3", "bottom", "cancel":
		return ControlKey3, true
	case "knob_press", "knob", "press", "click":
		return ControlKnobPress, true
	case "knob_cw", "cw", "right", "rotate_cw":
		return ControlKnobCW, true
	case "knob_ccw", "ccw", "left", "rotate_ccw":
		return ControlKnobCCW, true
	default:
		return 0, false
	}
}

// GestureType represents both raw edges (for live UI highlight & push-to-talk) and
// high-level gestures (for ActionEngine dispatch).
type GestureType string

const (
	GestureDown       GestureType = "down"
	GestureUp         GestureType = "up"
	GestureShortPress GestureType = "short_press"
	GestureLongPress  GestureType = "long_press"
	GestureRotateCW   GestureType = "rotate_cw"
	GestureRotateCCW  GestureType = "rotate_ccw"
)

// InputEvent is emitted by the GestureRecognizer / Manager for every raw edge or recognized gesture.
type InputEvent struct {
	Control       ControlID   `json:"control"`
	ControlName   string      `json:"controlName"`
	Gesture       GestureType `json:"gesture"`
	LogicalAction uint8       `json:"logicalAction,omitempty"`
	DurationMs    int64       `json:"durationMs,omitempty"`
	Simulated     bool        `json:"simulated,omitempty"`
	Timestamp     time.Time   `json:"timestamp"`
}

// Protocol command header types (pt[0] & 0x1F).
const (
	CmdDevice    uint8 = 0x01
	CmdUSB       uint8 = 0x06
	CmdNotice    uint8 = 0x0B
	CmdDongleFWU uint8 = 0x1E
	CmdDeviceFWU uint8 = 0x1F
)

// Notice subtypes (pt[1] when cmd == CmdNotice).
const (
	NoticeKeyEvent  uint8 = 0x10
	NoticeHeartbeat uint8 = 0x7B
)

// Config access codes (pt[3] low nibble on request; +0x10 on reply).
const (
	AccessRead        uint8 = 0x01
	AccessWrite       uint8 = 0x02
	AccessWriteConfig uint8 = 0x04
)

// OpKey identifies a (group, opcode) pair from the AU05 vendor protocol table.
type OpKey struct {
	Group uint8
	Op    uint8
}

// Known AU05 vendor operations verified from MrCroxx/olanzi and elliclee/ulanzi-au05-keys.
var (
	OpBattery           = OpKey{0x01, 0x02}
	OpDeviceUUID        = OpKey{0x01, 0x0A}
	OpDeviceSN          = OpKey{0x01, 0x0B}
	OpDeviceReboot      = OpKey{0x01, 0x0C}
	OpStandbyState      = OpKey{0x01, 0x0D}
	OpSoftwareState     = OpKey{0x01, 0x10}
	OpMicSwitch         = OpKey{0x01, 0x2A}
	OpStandbyTime       = OpKey{0x01, 0x2C}
	OpKnobSwitch        = OpKey{0x01, 0x34}
	OpHardwareVersion   = OpKey{0x01, 0x41}
	OpSleepTime         = OpKey{0x01, 0x42}
	OpMicNoiseReduction = OpKey{0x01, 0x90}

	OpDongleVersion = OpKey{0x02, 0x03}
	OpDongleSN      = OpKey{0x02, 0x81}

	OpDeviceOnline = OpKey{0x03, 0x0A}

	OpFirmwareVersion = OpKey{0x04, 0x04}

	OpBrightness    = OpKey{0x06, 0x20}
	OpButtonMapping = OpKey{0x06, 0x50}

	OpCharging = OpKey{0x08, 0x02}

	OpIndicatorLED = OpKey{0x0B, 0x88}
	OpHooksMode    = OpKey{0x0B, 0x89}
)

// LEDMode represents the AU05 indicator LED operating mode.
type LEDMode string

const (
	LEDModeWorking   LEDMode = "working"
	LEDModeAlwaysOn  LEDMode = "always_on"
	LEDModeAlwaysOff LEDMode = "always_off"
	LEDModeUnknown   LEDMode = "unknown"
)

// RawKeyEvent represents a decoded 0x0B / 0x10 asynchronous key or knob notice.
type RawKeyEvent struct {
	LogicalAction uint8
	Pressed       bool
	Control       ControlID
}

// ParsedFrame holds the structured decode of a 64-byte decrypted AU05 frame.
type ParsedFrame struct {
	Cmd              uint8
	IsReply          bool
	Group            uint8
	SubGroup         uint8
	Op               uint8
	Access           uint8
	NoticeSub        uint8
	KeyEvent         *RawKeyEvent
	HeartbeatCounter uint64
	Payload          []byte
	Raw              [PlaintextSize]byte
}

// MatchesReply reports whether f is a reply to a query/write for key.
func (f ParsedFrame) MatchesReply(key OpKey) bool {
	return f.IsReply && f.Group == key.Group && f.Op == key.Op
}

// BuildSoftwareOnline builds the host-online handoff frame (01 01 10 00 03).
func BuildSoftwareOnline() [PlaintextSize]byte {
	var pt [PlaintextSize]byte
	pt[0] = CmdDevice
	pt[1] = 0x01
	pt[2] = 0x10
	pt[3] = 0x00
	pt[4] = 0x03
	return pt
}

// BuildSoftwareOffline builds the host-offline handoff frame (01 01 10 00 00).
func BuildSoftwareOffline() [PlaintextSize]byte {
	var pt [PlaintextSize]byte
	pt[0] = CmdDevice
	pt[1] = 0x01
	pt[2] = 0x10
	pt[3] = 0x00
	pt[4] = 0x00
	return pt
}

// BuildHeartbeat builds Ulanzi Studio's ~1 Hz heartbeat frame (06 01 23 00 01).
func BuildHeartbeat() [PlaintextSize]byte {
	var pt [PlaintextSize]byte
	pt[0] = CmdUSB
	pt[1] = 0x01
	pt[2] = 0x23
	pt[3] = 0x00
	pt[4] = 0x01
	return pt
}

// BuildHooksPoll builds the hooks-mode read frame (01 0b 89 01).
func BuildHooksPoll() [PlaintextSize]byte {
	return BuildReadOp(OpHooksMode)
}

// BuildReadOp builds a read-only config/status query frame (01 <grp> <op> 01).
func BuildReadOp(key OpKey) [PlaintextSize]byte {
	var pt [PlaintextSize]byte
	pt[0] = CmdDevice
	pt[1] = key.Group
	pt[2] = key.Op
	pt[3] = AccessRead
	return pt
}

// BuildSetStandbyTime builds the standby timeout write frame (01 01 2c 02 <u32le>).
func BuildSetStandbyTime(seconds uint32) [PlaintextSize]byte {
	var pt [PlaintextSize]byte
	pt[0] = CmdDevice
	pt[1] = OpStandbyTime.Group
	pt[2] = OpStandbyTime.Op
	pt[3] = AccessWrite
	binary.LittleEndian.PutUint32(pt[4:8], seconds)
	return pt
}

// BuildSetSleepTime builds the sleep timeout write frame (01 01 42 02 <u32le>).
func BuildSetSleepTime(seconds uint32) [PlaintextSize]byte {
	var pt [PlaintextSize]byte
	pt[0] = CmdDevice
	pt[1] = OpSleepTime.Group
	pt[2] = OpSleepTime.Op
	pt[3] = AccessWrite
	binary.LittleEndian.PutUint32(pt[4:8], seconds)
	return pt
}

// BuildWriteOpRaw builds a write frame with arbitrary payload bytes starting at offset 4.
func BuildWriteOpRaw(key OpKey, access uint8, payload []byte) [PlaintextSize]byte {
	var pt [PlaintextSize]byte
	pt[0] = CmdDevice
	pt[1] = key.Group
	pt[2] = key.Op
	pt[3] = access
	copy(pt[4:DecryptedValidSize], payload)
	return pt
}

// BuildReadButtonMapping builds a button mapping read frame: 01 06 50 01 <idx> 00*10 <type>.
func BuildReadButtonMapping(idx ControlID, mapType uint8) [PlaintextSize]byte {
	var pt [PlaintextSize]byte
	pt[0] = CmdDevice
	pt[1] = OpButtonMapping.Group
	pt[2] = OpButtonMapping.Op
	pt[3] = AccessRead
	pt[4] = uint8(idx)
	pt[15] = mapType
	return pt
}

// BuildKeyNotice builds a synthetic 0x0B / 0x10 key notice frame (used by VirtualTransport & tests).
func BuildKeyNotice(ctrl ControlID, pressed bool, logicalAction uint8) [PlaintextSize]byte {
	var pt [PlaintextSize]byte
	pt[0] = CmdNotice
	pt[1] = NoticeKeyEvent
	pt[2] = logicalAction
	if pressed {
		pt[3] = 0x01
	} else {
		pt[3] = 0x00
	}
	pt[4] = uint8(ctrl)
	return pt
}

// ParseFrame decodes a decrypted 64-byte plaintext frame.
func ParseFrame(pt [PlaintextSize]byte) ParsedFrame {
	f := ParsedFrame{
		Cmd:     pt[0] & 0x1F,
		IsReply: (pt[0] & 0x80) != 0,
		Raw:     pt,
	}

	if f.Cmd == CmdNotice {
		f.NoticeSub = pt[1]
		switch pt[1] {
		case NoticeKeyEvent:
			f.KeyEvent = &RawKeyEvent{
				LogicalAction: pt[2],
				Pressed:       pt[3] == 0x01,
				Control:       ControlID(pt[4]),
			}
		case NoticeHeartbeat:
			// 6-byte counter in pt[2:8]
			var buf [8]byte
			copy(buf[:6], pt[2:8])
			f.HeartbeatCounter = binary.LittleEndian.Uint64(buf[:])
		}
		f.Payload = pt[2:DecryptedValidSize]
		return f
	}

	f.Group = pt[1] & 0x0F
	f.SubGroup = pt[1] >> 4
	f.Op = pt[2]
	f.Access = pt[3]
	f.Payload = pt[4:DecryptedValidSize]
	return f
}

// ParseDeviceOnline parses a (0x03, 0x0A) reply.
func ParseDeviceOnline(pt [PlaintextSize]byte) (online bool, ok bool) {
	f := ParseFrame(pt)
	if !f.MatchesReply(OpDeviceOnline) {
		return false, false
	}
	return (pt[4] & 0x01) != 0, true
}

// ParseBatteryReply parses a (0x01, 0x02) battery reply.
// Standard AU05 firmware reports battery percentage (0..100) in pt[4].
func ParseBatteryReply(pt [PlaintextSize]byte) (percent int, ok bool) {
	f := ParseFrame(pt)
	if !f.MatchesReply(OpBattery) {
		return -1, false
	}
	val := int(pt[4])
	if val > 100 {
		return -1, false
	}
	return val, true
}

// ParseChargingReply parses a (0x08, 0x02) charging status reply.
func ParseChargingReply(pt [PlaintextSize]byte) (charging bool, ok bool) {
	f := ParseFrame(pt)
	if !f.MatchesReply(OpCharging) {
		return false, false
	}
	return pt[4] != 0, true
}

// ParseU32LEPayload reads a little-endian uint32 from pt[4:8].
func ParseU32LEPayload(pt [PlaintextSize]byte) uint32 {
	return binary.LittleEndian.Uint32(pt[4:8])
}

// ParseASCIIPayload extracts a clean printable ASCII string from pt[4:56].
func ParseASCIIPayload(pt [PlaintextSize]byte) string {
	var b strings.Builder
	for _, c := range pt[4:DecryptedValidSize] {
		if c == 0 {
			break
		}
		if c >= 0x20 && c <= 0x7E {
			b.WriteByte(c)
		}
	}
	return strings.TrimSpace(b.String())
}

// ParseVersionReply parses a firmware/hardware version reply, handling both ASCII strings
// (e.g. "1.0.3") and packed major.minor.patch bytes.
func ParseVersionReply(pt [PlaintextSize]byte) string {
	if s := ParseASCIIPayload(pt); len(s) >= 3 && strings.ContainsAny(s, ".0123456789") {
		return s
	}
	// Fallback: packed version bytes pt[4..7]
	if pt[4] != 0 || pt[5] != 0 || pt[6] != 0 {
		return fmt.Sprintf("%d.%d.%d", pt[4], pt[5], pt[6])
	}
	return ""
}

// GestureRecognizer converts raw AU05 key/knob edges into raw down/up events plus
// high-level gestures (ShortPress, LongPress >= threshold, RotateCW, RotateCCW).
//
// Rotary controls (ControlKnobCW=4, ControlKnobCCW=5) only emit down pulses from hardware;
// the recognizer turns each down pulse directly into RotateCW / RotateCCW without waiting
// for an up event.
type GestureRecognizer struct {
	mu                 sync.Mutex
	longPressThreshold time.Duration
	emit               func(InputEvent)
	nowFn              func() time.Time
	afterFunc          func(time.Duration, func()) *time.Timer
	pressed            map[ControlID]*pressState
}

type pressState struct {
	downAt        time.Time
	logicalAction uint8
	simulated     bool
	longFired     bool
	timer         *time.Timer
}

// DefaultLongPressThreshold is the default hold duration to trigger a LongPress gesture.
const DefaultLongPressThreshold = 450 * time.Millisecond

// NewGestureRecognizer creates a GestureRecognizer emitting recognized events to emit.
func NewGestureRecognizer(threshold time.Duration, emit func(InputEvent)) *GestureRecognizer {
	if threshold <= 0 {
		threshold = DefaultLongPressThreshold
	}
	return &GestureRecognizer{
		longPressThreshold: threshold,
		emit:               emit,
		nowFn:              time.Now,
		afterFunc:          time.AfterFunc,
		pressed:            make(map[ControlID]*pressState),
	}
}

// HandleRaw processes a single raw physical edge (pressed=true for down, false for up).
func (g *GestureRecognizer) HandleRaw(ctrl ControlID, pressed bool, logicalAction uint8, simulated bool) {
	if !ctrl.IsValid() {
		return
	}
	now := g.nowFn()

	// Rotary controls (4=CW, 5=CCW) only send down pulses on AU05 hardware.
	if ctrl.IsRotary() {
		if !pressed {
			return
		}
		gesture := GestureRotateCW
		if ctrl == ControlKnobCCW {
			gesture = GestureRotateCCW
		}
		g.dispatch(InputEvent{
			Control:       ctrl,
			ControlName:   ctrl.String(),
			Gesture:       gesture,
			LogicalAction: logicalAction,
			Simulated:     simulated,
			Timestamp:     now,
		})
		return
	}

	if pressed {
		g.mu.Lock()
		if existing, ok := g.pressed[ctrl]; ok {
			// Already pressed; ignore duplicate down.
			g.mu.Unlock()
			_ = existing
			return
		}
		st := &pressState{
			downAt:        now,
			logicalAction: logicalAction,
			simulated:     simulated,
		}
		st.timer = g.afterFunc(g.longPressThreshold, func() {
			g.fireLongPress(ctrl, st)
		})
		g.pressed[ctrl] = st
		g.mu.Unlock()

		g.dispatch(InputEvent{
			Control:       ctrl,
			ControlName:   ctrl.String(),
			Gesture:       GestureDown,
			LogicalAction: logicalAction,
			Simulated:     simulated,
			Timestamp:     now,
		})
		return
	}

	// Key/knob release (up)
	g.mu.Lock()
	st, ok := g.pressed[ctrl]
	if ok {
		delete(g.pressed, ctrl)
		if st.timer != nil {
			st.timer.Stop()
		}
	}
	g.mu.Unlock()

	var durMs int64
	if ok {
		durMs = now.Sub(st.downAt).Milliseconds()
		if durMs < 0 {
			durMs = 0
		}
	}

	g.dispatch(InputEvent{
		Control:       ctrl,
		ControlName:   ctrl.String(),
		Gesture:       GestureUp,
		LogicalAction: logicalAction,
		DurationMs:    durMs,
		Simulated:     simulated,
		Timestamp:     now,
	})

	if ok && !st.longFired {
		gesture := GestureShortPress
		if now.Sub(st.downAt) >= g.longPressThreshold {
			gesture = GestureLongPress
		}
		g.dispatch(InputEvent{
			Control:       ctrl,
			ControlName:   ctrl.String(),
			Gesture:       gesture,
			LogicalAction: st.logicalAction,
			DurationMs:    durMs,
			Simulated:     st.simulated,
			Timestamp:     now,
		})
	}
}

func (g *GestureRecognizer) fireLongPress(ctrl ControlID, st *pressState) {
	g.mu.Lock()
	cur, ok := g.pressed[ctrl]
	if !ok || cur != st || st.longFired {
		g.mu.Unlock()
		return
	}
	st.longFired = true
	now := g.nowFn()
	durMs := now.Sub(st.downAt).Milliseconds()
	if durMs < g.longPressThreshold.Milliseconds() {
		durMs = g.longPressThreshold.Milliseconds()
	}
	g.mu.Unlock()

	g.dispatch(InputEvent{
		Control:       ctrl,
		ControlName:   ctrl.String(),
		Gesture:       GestureLongPress,
		LogicalAction: st.logicalAction,
		DurationMs:    durMs,
		Simulated:     st.simulated,
		Timestamp:     now,
	})
}

// PressedControls returns the sorted list of currently held non-rotary controls.
func (g *GestureRecognizer) PressedControls() []ControlID {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := make([]ControlID, 0, len(g.pressed))
	for _, c := range []ControlID{ControlKey1, ControlKey2, ControlKey3, ControlKnobPress} {
		if _, ok := g.pressed[c]; ok {
			out = append(out, c)
		}
	}
	return out
}

// Reset cancels all active press timers and clears held state.
func (g *GestureRecognizer) Reset() {
	g.mu.Lock()
	defer g.mu.Unlock()
	for k, st := range g.pressed {
		if st.timer != nil {
			st.timer.Stop()
		}
		delete(g.pressed, k)
	}
}

func (g *GestureRecognizer) dispatch(ev InputEvent) {
	if g.emit != nil {
		g.emit(ev)
	}
}
