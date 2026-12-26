package au05

import (
	"encoding/binary"
	"errors"
	"sync"
	"time"
)

// AccessStatus describes macOS Input Monitoring (IOHIDRequestTypeListenEvent) permission state.
type AccessStatus struct {
	Granted bool   `json:"granted"`
	Status  string `json:"status"` // "granted" | "denied" | "unknown" | "unsupported"
}

// DeviceTransport abstracts raw 64-byte HID report I/O for both real macOS IOKit hardware
// and the in-memory VirtualTransport simulator.
type DeviceTransport interface {
	Name() string
	Start(onReport func(report []byte), onConn func(connected bool, err error)) error
	SendReport(report [ReportSize]byte) error
	IsConnected() bool
	Close() error
}

// Interface2Seizer is optionally implemented by hardware transports that can
// seize AU05 Interface 2 (0x0C) to suppress offline WorkBuddy/keyboard macros.
type Interface2Seizer interface {
	Interface2Seized() bool
}

// VirtualTransport is a faithful in-memory AU05 Vibe Key hardware simulator.
// It speaks the exact TEA-encrypted Report 0x55 protocol so unit tests and UI simulation
// exercise the full encode/decode/protocol/gesture pipeline.
type VirtualTransport struct {
	mu              sync.Mutex
	started         bool
	connected       bool
	deviceOnline    bool
	softwareOnline  bool
	batteryPercent  int
	batteryMV       int
	charging        bool
	firmwareVersion string
	hardwareVersion string
	deviceSN        string
	dongleSN        string
	standbySeconds  uint32
	sleepSeconds    uint32
	noiseReduction  [4]byte
	ledParams       [4]byte
	brightness      uint8
	heartbeatCount  uint64

	onReport func([]byte)
	onConn   func(bool, error)
}

// NewVirtualTransport creates a VirtualTransport initialized with realistic AU05 defaults.
func NewVirtualTransport() *VirtualTransport {
	return &VirtualTransport{
		deviceOnline:    true,
		batteryPercent:  87,
		batteryMV:       4117,
		charging:        false,
		firmwareVersion: "1.0.5-sim",
		hardwareVersion: "AU05-HW1",
		deviceSN:        "AU05SIM0001",
		dongleSN:        "AU10SIM0001",
		standbySeconds:  300,
		sleepSeconds:    3600,
		noiseReduction:  [4]byte{1, 1, 0, 0},
		ledParams:       [4]byte{0, 1, 0, 0}, // working mode
		brightness:      80,
	}
}

func (v *VirtualTransport) Name() string { return "virtual" }

func (v *VirtualTransport) Start(onReport func(report []byte), onConn func(connected bool, err error)) error {
	v.mu.Lock()
	v.onReport = onReport
	v.onConn = onConn
	v.started = true
	v.connected = true
	cb := v.onConn
	v.mu.Unlock()

	if cb != nil {
		cb(true, nil)
	}
	return nil
}

func (v *VirtualTransport) IsConnected() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.connected
}

func (v *VirtualTransport) Close() error {
	v.mu.Lock()
	wasConnected := v.connected
	v.connected = false
	v.started = false
	cb := v.onConn
	v.mu.Unlock()

	if wasConnected && cb != nil {
		cb(false, nil)
	}
	return nil
}

// SendReport decrypts an outbound host command, updates simulated hardware state, and
// emits a properly encrypted AU05 reply frame asynchronously via onReport.
func (v *VirtualTransport) SendReport(report [ReportSize]byte) error {
	v.mu.Lock()
	if !v.connected {
		v.mu.Unlock()
		return errors.New("au05 virtual transport not connected")
	}
	var pt [PlaintextSize]byte
	if err := DecodeReportInto(&pt, report[:]); err != nil {
		v.mu.Unlock()
		return err
	}

	frame := ParseFrame(pt)
	var reply [PlaintextSize]byte
	hasReply := false

	switch {
	case frame.Cmd == CmdDevice && frame.Group == 0x01 && frame.Op == 0x10 && frame.Access == 0x00:
		// Software Online (0x03) / Offline (0x00)
		v.softwareOnline = pt[4] == 0x03
		reply = pt
		reply[0] |= 0x80
		reply[3] += 0x10
		hasReply = true

	case frame.Cmd == CmdUSB && frame.Group == 0x01 && frame.Op == 0x23:
		// Studio 1Hz heartbeat — optionally reply with heartbeat notice
		v.heartbeatCount++

	case frame.Cmd == CmdDevice && frame.Access == AccessRead:
		reply[0] = CmdDevice | 0x80
		reply[1] = pt[1]
		reply[2] = pt[2]
		reply[3] = AccessRead + 0x10
		hasReply = true

		switch (OpKey{frame.Group, frame.Op}) {
		case OpDeviceOnline:
			if v.deviceOnline {
				reply[4] = 0x01
			}
		case OpBattery:
			// Emit real AU05 hardware format: pt[4:6]=u16le mV, pt[6]=percent (0..100), pt[7]=charging.
			if v.batteryMV > 0 {
				binary.LittleEndian.PutUint16(reply[4:6], uint16(v.batteryMV))
				reply[6] = uint8(v.batteryPercent)
				if v.charging {
					reply[7] = 0x01
				}
			} else {
				reply[4] = uint8(v.batteryPercent)
			}
		case OpCharging:
			if v.charging {
				reply[4] = 0x01
			}
		case OpFirmwareVersion:
			copy(reply[4:DecryptedValidSize], v.firmwareVersion)
		case OpHardwareVersion:
			copy(reply[4:DecryptedValidSize], v.hardwareVersion)
		case OpDeviceSN:
			copy(reply[4:DecryptedValidSize], v.deviceSN)
		case OpDongleSN:
			copy(reply[4:DecryptedValidSize], v.dongleSN)
		case OpStandbyTime:
			binary.LittleEndian.PutUint32(reply[4:8], v.standbySeconds)
		case OpSleepTime:
			binary.LittleEndian.PutUint32(reply[4:8], v.sleepSeconds)
		case OpMicNoiseReduction:
			copy(reply[4:8], v.noiseReduction[:])
		case OpIndicatorLED:
			copy(reply[4:8], v.ledParams[:])
		case OpBrightness:
			reply[4] = v.brightness
		case OpHooksMode:
			if v.softwareOnline {
				reply[4] = 0x01
			}
		}

	case frame.Cmd == CmdDevice && (frame.Access == AccessWrite || frame.Access == AccessWriteConfig):
		reply[0] = CmdDevice | 0x80
		reply[1] = pt[1]
		reply[2] = pt[2]
		reply[3] = frame.Access + 0x10
		hasReply = true

		switch (OpKey{frame.Group, frame.Op}) {
		case OpStandbyTime:
			v.standbySeconds = binary.LittleEndian.Uint32(pt[4:8])
			binary.LittleEndian.PutUint32(reply[4:8], v.standbySeconds)
		case OpSleepTime:
			v.sleepSeconds = binary.LittleEndian.Uint32(pt[4:8])
			binary.LittleEndian.PutUint32(reply[4:8], v.sleepSeconds)
		case OpMicNoiseReduction:
			copy(v.noiseReduction[:], pt[4:8])
			copy(reply[4:8], v.noiseReduction[:])
		case OpIndicatorLED:
			copy(v.ledParams[:], pt[4:8])
			copy(reply[4:8], v.ledParams[:])
		case OpBrightness:
			v.brightness = pt[4]
			reply[4] = v.brightness
		}
	}

	cb := v.onReport
	v.mu.Unlock()

	if hasReply && cb != nil {
		var enc [ReportSize]byte
		EncodeReportInto(&enc, &reply)
		cb(enc[:])
	}
	return nil
}

// SimulateKeyDown emits an encrypted 0x0B/0x10 down notice for ctrl.
func (v *VirtualTransport) SimulateKeyDown(ctrl ControlID) {
	v.emitKeyNotice(ctrl, true)
}

// SimulateKeyUp emits an encrypted 0x0B/0x10 up notice for ctrl.
func (v *VirtualTransport) SimulateKeyUp(ctrl ControlID) {
	v.emitKeyNotice(ctrl, false)
}

// SimulateRotate emits a single rotary detent pulse (down-only, matching physical AU05 quirk).
func (v *VirtualTransport) SimulateRotate(cw bool) {
	if cw {
		v.emitKeyNotice(ControlKnobCW, true)
	} else {
		v.emitKeyNotice(ControlKnobCCW, true)
	}
}

// SimulateClick emits a down notice followed by an up notice after hold.
func (v *VirtualTransport) SimulateClick(ctrl ControlID, hold time.Duration) {
	if ctrl.IsRotary() {
		v.emitKeyNotice(ctrl, true)
		return
	}
	v.emitKeyNotice(ctrl, true)
	if hold > 0 {
		time.Sleep(hold)
	}
	v.emitKeyNotice(ctrl, false)
}

// SetBattery updates the simulated battery percentage and charging flag.
func (v *VirtualTransport) SetBattery(percent int, charging bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if percent < 0 {
		percent = 0
	}
	if percent > 100 {
		percent = 100
	}
	v.batteryPercent = percent
	if percent == 0 && !v.deviceOnline {
		v.batteryMV = 0
	} else {
		v.batteryMV = 3300 + (percent*850)/100
	}
	v.charging = charging
}

// SetDeviceOnline updates the simulated wireless body awake state.
func (v *VirtualTransport) SetDeviceOnline(online bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.deviceOnline = online
}

// SoftwareOnline reports whether the host has sent Software Online (01 01 10 00 03).
func (v *VirtualTransport) SoftwareOnline() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.softwareOnline
}

func (v *VirtualTransport) emitKeyNotice(ctrl ControlID, pressed bool) {
	v.mu.Lock()
	if !v.connected || v.onReport == nil {
		v.mu.Unlock()
		return
	}
	cb := v.onReport
	v.mu.Unlock()

	pt := BuildKeyNotice(ctrl, pressed, 0x70+uint8(ctrl))
	var enc [ReportSize]byte
	EncodeReportInto(&enc, &pt)
	cb(enc[:])
}
