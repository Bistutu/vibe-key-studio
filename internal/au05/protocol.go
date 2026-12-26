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

	controlCount = 6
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
	GestureDown        GestureType = "down"
	GestureUp          GestureType = "up"
	GestureShortPress  GestureType = "short_press"
	GestureDoublePress GestureType = "double_press"
	GestureLongPress   GestureType = "long_press"
	GestureRotateCW    GestureType = "rotate_cw"
	GestureRotateCCW   GestureType = "rotate_ccw"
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

// ParseInputNotice decodes a 0x0B / 0x10 key/knob notice directly from a plaintext frame
// with zero heap allocations. Returns ok=false if pt is not a key/knob notice.
func ParseInputNotice(pt *[PlaintextSize]byte) (RawKeyEvent, bool) {
	if (pt[0]&0x1F) != CmdNotice || pt[1] != NoticeKeyEvent {
		return RawKeyEvent{}, false
	}
	return RawKeyEvent{
		LogicalAction: pt[2],
		Pressed:       (pt[3] & 0x01) != 0,
		Control:       ControlID(pt[4]),
	}, true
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
				Pressed:       (pt[3] & 0x01) != 0,
				Control:       ControlID(pt[4]),
			}
		case NoticeHeartbeat:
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

// BatteryReading holds the decoded AU05 (0x01, 0x02) battery reply.
// Real hardware returns: pt[4:6]=u16le millivolts (e.g. 0x1015 = 4117 mV),
// pt[6]=percentage (0..100, e.g. 0x64 = 100%), pt[7]=status/charging flag.
type BatteryReading struct {
	Percent   int
	VoltageMV int
	Charging  bool
	HasCharge bool
}

// ParseBatteryReading decodes an AU05 (0x01, 0x02) battery reply, supporting both
// real hardware [mv_lo, mv_hi, pct, chg] frames and legacy single-byte [pct] frames.
func ParseBatteryReading(pt [PlaintextSize]byte) (BatteryReading, bool) {
	f := ParseFrame(pt)
	if !f.MatchesReply(OpBattery) {
		return BatteryReading{Percent: -1}, false
	}

	mv := int(binary.LittleEndian.Uint16(pt[4:6]))
	if mv >= 2800 && mv <= 4600 {
		pct := int(pt[6])
		if pct > 100 {
			// Voltage-curve fallback (1S Li-ion 3300mV..4150mV -> 0..100%).
			pct = (mv - 3300) * 100 / (4150 - 3300)
			if pct < 0 {
				pct = 0
			} else if pct > 100 {
				pct = 100
			}
		}
		return BatteryReading{
			Percent:   pct,
			VoltageMV: mv,
			Charging:  (pt[7] & 0x01) != 0,
			HasCharge: true,
		}, true
	}

	// Legacy single-byte test/fallback frame: pt[4]=percent (0..100), pt[5]==0, pt[6]==0.
	if pt[4] <= 100 && pt[5] == 0 && pt[6] == 0 {
		return BatteryReading{
			Percent: int(pt[4]),
		}, true
	}
	return BatteryReading{Percent: -1}, false
}

// ParseBatteryReply parses a (0x01, 0x02) battery reply and returns battery percentage (0..100).
func ParseBatteryReply(pt [PlaintextSize]byte) (percent int, ok bool) {
	r, ok := ParseBatteryReading(pt)
	if !ok {
		return -1, false
	}
	return r.Percent, true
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

// ParseVersionReply parses a firmware/hardware version reply, handling ASCII strings
// (e.g. "1.0.5-sim"), real AU05 04/04 binary headers ('A' 0x00 0x00 .. major minor patch at pt[9:12]),
// and compact packed major.minor.patch bytes.
func ParseVersionReply(pt [PlaintextSize]byte) string {
	// Real AU05 OpFirmwareVersion (04/04) binary layout:
	// pt[4]='A'(0x41), pt[5]=0x00, pt[6]=0x00, pt[7:9]=0x28 0x28, pt[9:12]=major.minor.patch (e.g. 1.4.6).
	if pt[4] == 0x41 && pt[5] == 0x00 && pt[6] == 0x00 && (pt[9] != 0 || pt[10] != 0 || pt[11] != 0) {
		return fmt.Sprintf("%d.%d.%d", pt[9], pt[10], pt[11])
	}
	if s := ParseASCIIPayload(pt); len(s) >= 3 && strings.ContainsAny(s, ".0123456789") {
		return s
	}
	if pt[4] < 32 && (pt[4] != 0 || pt[5] != 0 || pt[6] != 0) {
		return fmt.Sprintf("%d.%d.%d", pt[4], pt[5], pt[6])
	}
	return ""
}

const (
	// DefaultLongPressThreshold is the default hold duration to trigger a LongPress gesture.
	DefaultLongPressThreshold = 450 * time.Millisecond
	// MinLongPressThreshold is the minimum allowed runtime LongPress threshold.
	MinLongPressThreshold = 150 * time.Millisecond
	// MaxLongPressThreshold is the maximum allowed runtime LongPress threshold.
	MaxLongPressThreshold = 1500 * time.Millisecond
	// DefaultDoublePressWindow is the default max interval between tap 1 release and tap 2 down
	// to classify a DoublePress on controls where double-press is enabled.
	DefaultDoublePressWindow = 260 * time.Millisecond
	// MinDoublePressWindow is the minimum allowed runtime DoublePress window.
	MinDoublePressWindow = 150 * time.Millisecond
	// MaxDoublePressWindow is the maximum allowed runtime DoublePress window.
	MaxDoublePressWindow = 600 * time.Millisecond
	// DefaultDebounceWindow is the default mechanical switch anti-chatter window applied
	// strictly to rapid up->down bounce glitches (0ms latency on initial Key Down for PTT).
	DefaultDebounceWindow = 20 * time.Millisecond
	// DefaultStaleHoldTimeout recovers a slot if a 2.4GHz wireless Up packet is ever lost over RF.
	DefaultStaleHoldTimeout = 60 * time.Second
)

// GestureRecognizer converts raw AU05 key/knob edges into raw down/up events plus
// high-level gestures (ShortPress, optional DoublePress, LongPress >= threshold, RotateCW, RotateCCW).
//
// Mechanical switch debounce suppresses rapid up->down contact chatter within
// debounceWindow while preserving 0ms latency on initial Key Down (essential for PTT).
// DoublePress disambiguation is opt-in per control so non-double-press controls retain 0ms ShortPress latency.
//
// Rotary controls (ControlKnobCW=4, ControlKnobCCW=5) only emit down pulses from hardware;
// the recognizer turns each down pulse directly into RotateCW / RotateCCW with 0 allocs/op.
type GestureRecognizer struct {
	emitMu             sync.Mutex // serializes dispatch order (Down -> LongPress -> Up / DoublePress)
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

// NewGestureRecognizer creates a GestureRecognizer emitting recognized events to emit.
func NewGestureRecognizer(threshold time.Duration, emit func(InputEvent)) *GestureRecognizer {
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

// SetDoublePressEnabled enables or disables software DoublePress detection on ctrl.
// Controls with double-press disabled fire ShortPress immediately on release (0ms latency).
func (g *GestureRecognizer) SetDoublePressEnabled(ctrl ControlID, enabled bool) {
	if !ctrl.IsValid() || ctrl.IsRotary() {
		return
	}
	g.emitMu.Lock()
	defer g.emitMu.Unlock()
	g.mu.Lock()
	st := &g.slots[int(ctrl)]
	st.doublePressEnabled = enabled
	if !enabled && st.pendingSingle {
		st.pendingSingle = false
		st.pendingSingleGen++
		if st.doubleTimer != nil {
			st.doubleTimer.Stop()
		}
	}
	g.mu.Unlock()
}

// SetLongPressThreshold updates the live LongPress threshold (clamped to 150ms..1500ms).
func (g *GestureRecognizer) SetLongPressThreshold(d time.Duration) {
	if d <= 0 {
		d = DefaultLongPressThreshold
	} else if d < MinLongPressThreshold {
		d = MinLongPressThreshold
	} else if d > MaxLongPressThreshold {
		d = MaxLongPressThreshold
	}
	g.mu.Lock()
	g.longPressThreshold = d
	g.mu.Unlock()
}

// LongPressThreshold returns the active LongPress hold threshold.
func (g *GestureRecognizer) LongPressThreshold() time.Duration {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.longPressThreshold
}

// SetDoublePressWindow configures the double-press disambiguation window (clamped to 150ms..600ms).
func (g *GestureRecognizer) SetDoublePressWindow(d time.Duration) {
	if d <= 0 {
		d = DefaultDoublePressWindow
	} else if d < MinDoublePressWindow {
		d = MinDoublePressWindow
	} else if d > MaxDoublePressWindow {
		d = MaxDoublePressWindow
	}
	g.mu.Lock()
	g.doublePressWindow = d
	g.mu.Unlock()
}

// DoublePressWindow returns the active double-press disambiguation window.
func (g *GestureRecognizer) DoublePressWindow() time.Duration {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.doublePressWindow
}

// SetStaleHoldTimeout configures recovery timeout if a wireless Up packet is dropped over RF.
func (g *GestureRecognizer) SetStaleHoldTimeout(d time.Duration) {
	g.mu.Lock()
	if d < 0 {
		d = 0
	}
	g.staleHoldTimeout = d
	g.mu.Unlock()
}

// SetDebounceWindow configures the anti-chatter window for rapid up->down bounces.
// Pass <= 0 to disable debouncing.
func (g *GestureRecognizer) SetDebounceWindow(d time.Duration) {
	g.mu.Lock()
	if d < 0 {
		d = 0
	}
	g.debounceWindow = d
	g.mu.Unlock()
}

// SuppressedBounces returns the number of rapid up->down mechanical switch bounces filtered.
func (g *GestureRecognizer) SuppressedBounces() uint64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.suppressedBounces
}

// HandleRaw processes a single raw physical edge (pressed=true for down, false for up).
func (g *GestureRecognizer) HandleRaw(ctrl ControlID, pressed bool, logicalAction uint8, simulated bool) {
	if !ctrl.IsValid() {
		return
	}
	now := g.nowFn()

	// Rotary controls (4=CW, 5=CCW) only send down pulses on AU05 hardware (0 allocs/op).
	if ctrl.IsRotary() {
		if !pressed {
			return
		}
		gesture := GestureRotateCW
		if ctrl == ControlKnobCCW {
			gesture = GestureRotateCCW
		}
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
		return
	}

	idx := int(ctrl)
	g.emitMu.Lock()
	defer g.emitMu.Unlock()

	if pressed {
		g.mu.Lock()
		st := &g.slots[idx]
		if st.active {
			// Recover cleanly if an earlier wireless Up notice was dropped over 2.4GHz RF.
			if g.staleHoldTimeout > 0 && now.Sub(st.downAt) >= g.staleHoldTimeout {
				st.active = false
				st.longFired = false
				st.inSecondTap = false
				if st.timer != nil {
					st.timer.Stop()
				}
			} else {
				// Already pressed; ignore duplicate down.
				g.mu.Unlock()
				return
			}
		}
		// Anti-chatter: suppress rapid up->down bounce glitches after a settled release
		// while preserving 0ms latency on initial Key Down for PTT.
		if g.debounceWindow > 0 && !g.lastUpAt[idx].IsZero() && now.Sub(g.lastUpAt[idx]) < g.debounceWindow {
			g.suppressedBounces++
			g.mu.Unlock()
			return
		}

		// If a 2nd tap arrives while a single-press timer is pending, promote to DoublePress.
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
		if g.afterFunc != nil {
			if st.timer != nil {
				st.timer.Stop()
			}
			c := ctrl
			gen := st.gen
			st.timer = g.afterFunc(g.longPressThreshold, func() {
				g.fireLongPress(c, gen)
			})
		} else if st.timer == nil {
			c := ctrl
			st.timer = time.AfterFunc(g.longPressThreshold, func() {
				g.fireLongPress(c, 0)
			})
		} else {
			// Reuse pre-allocated timer with 0 heap allocations.
			st.timer.Reset(g.longPressThreshold)
		}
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
	st := &g.slots[idx]
	if !st.active {
		// Unmatched up (e.g. paired with a suppressed mechanical bounce-down); ignore cleanly.
		g.mu.Unlock()
		return
	}
	st.active = false
	downAt := st.downAt
	longFired := st.longFired
	inSecondTap := st.inSecondTap
	st.inSecondTap = false
	doubleEnabled := st.doublePressEnabled
	downLogical := st.logicalAction
	downSim := st.simulated
	if st.timer != nil {
		st.timer.Stop()
	}
	held := now.Sub(downAt)
	// Only arm release-debounce after a settled press (>= debounceWindow) so brief
	// press-chatter on initial contact never causes the settled PTT down edge to be dropped.
	if g.debounceWindow == 0 || held >= g.debounceWindow {
		g.lastUpAt[idx] = now
	}

	durMs := held.Milliseconds()
	if durMs < 0 {
		durMs = 0
	}

	deferSingle := false
	if !longFired && held < g.longPressThreshold && !inSecondTap && doubleEnabled && g.doublePressWindow > 0 {
		deferSingle = true
		st.pendingSingle = true
		st.pendingSingleGen++
		st.pendingSingleDurMs = durMs
		st.pendingSingleLog = downLogical
		st.pendingSingleSim = downSim
		c := ctrl
		gen := st.pendingSingleGen
		if g.afterFunc != nil {
			if st.doubleTimer != nil {
				st.doubleTimer.Stop()
			}
			st.doubleTimer = g.afterFunc(g.doublePressWindow, func() {
				g.firePendingSingle(c, gen)
			})
		} else if st.doubleTimer == nil {
			st.doubleTimer = time.AfterFunc(g.doublePressWindow, func() {
				g.firePendingSingle(c, 0)
			})
		} else {
			st.doubleTimer.Reset(g.doublePressWindow)
		}
	}
	g.mu.Unlock()

	// Preserve strict ordering: if held >= threshold before the timer fired, emit
	// GestureLongPress BEFORE GestureUp (matching timer-driven Down -> LongPress -> Up).
	if !longFired && held >= g.longPressThreshold {
		g.dispatch(InputEvent{
			Control:       ctrl,
			ControlName:   ctrl.String(),
			Gesture:       GestureLongPress,
			LogicalAction: downLogical,
			DurationMs:    durMs,
			Simulated:     downSim,
			Timestamp:     now,
		})
		g.dispatch(InputEvent{
			Control:       ctrl,
			ControlName:   ctrl.String(),
			Gesture:       GestureUp,
			LogicalAction: logicalAction,
			DurationMs:    durMs,
			Simulated:     simulated,
			Timestamp:     now,
		})
		return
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

	if !longFired {
		if inSecondTap {
			g.dispatch(InputEvent{
				Control:       ctrl,
				ControlName:   ctrl.String(),
				Gesture:       GestureDoublePress,
				LogicalAction: downLogical,
				DurationMs:    durMs,
				Simulated:     downSim,
				Timestamp:     now,
			})
		} else if !deferSingle {
			g.dispatch(InputEvent{
				Control:       ctrl,
				ControlName:   ctrl.String(),
				Gesture:       GestureShortPress,
				LogicalAction: downLogical,
				DurationMs:    durMs,
				Simulated:     downSim,
				Timestamp:     now,
			})
		}
	}
}

func (g *GestureRecognizer) firePendingSingle(ctrl ControlID, expectedGen uint64) {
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
	durMs := st.pendingSingleDurMs
	logical := st.pendingSingleLog
	sim := st.pendingSingleSim
	g.mu.Unlock()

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

func (g *GestureRecognizer) fireLongPress(ctrl ControlID, expectedGen uint64) {
	idx := int(ctrl)
	g.emitMu.Lock()
	defer g.emitMu.Unlock()

	g.mu.Lock()
	st := &g.slots[idx]
	now := g.nowFn()
	// Guard against stale reused-timer callbacks: check per-press generation when provided,
	// and require monotonic elapsed duration >= full longPressThreshold.
	if !st.active || st.longFired || (expectedGen != 0 && st.gen != expectedGen) || now.Sub(st.downAt) < g.longPressThreshold {
		g.mu.Unlock()
		return
	}
	st.longFired = true
	durMs := now.Sub(st.downAt).Milliseconds()
	if durMs < g.longPressThreshold.Milliseconds() {
		durMs = g.longPressThreshold.Milliseconds()
	}
	logical := st.logicalAction
	sim := st.simulated
	g.mu.Unlock()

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

// PressedControls returns the sorted list of currently held non-rotary controls.
func (g *GestureRecognizer) PressedControls() []ControlID {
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

// Reset cancels all active press timers and clears held & debounce state.
// Acquires emitMu before mu so any in-flight fireLongPress completes before Reset returns.
func (g *GestureRecognizer) Reset() {
	g.emitMu.Lock()
	defer g.emitMu.Unlock()
	g.mu.Lock()
	defer g.mu.Unlock()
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

func (g *GestureRecognizer) dispatch(ev InputEvent) {
	if g.emit != nil {
		g.emit(ev)
	}
}
