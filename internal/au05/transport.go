package au05

import (
	"encoding/binary"
	"errors"
	"sync"
	"time"
)

// AccessStatus 描述 macOS 输入监控（IOHIDRequestTypeListenEvent）权限状态。
type AccessStatus struct {
	Granted bool   `json:"granted"`
	Status  string `json:"status"` // "granted" | "denied" | "unknown" | "unsupported"
}

// DeviceTransport 抽象 AU05 64 字节 HID 报文传输层（支持实机 IOKit 与内存模拟器）。
type DeviceTransport interface {
	Name() string
	Start(onReport func(report []byte), onConn func(connected bool, err error)) error
	SendReport(report [ReportSize]byte) error
	IsConnected() bool
	Close() error
}

// Interface2Seizer 由支持独占抓取接口 2（0x0C）以拦截离线快捷键的传输层实现。
type Interface2Seizer interface {
	Interface2Seized() bool
}

// Interface2SeizeRetrier 由支持在获得输入监控权限后重试抓取接口 2 的传输层实现。
type Interface2SeizeRetrier interface {
	RetryInterface2Seize() bool
}

// VirtualTransport 为完整的内存 AU05 硬件模拟器，严格走 TEA 加密与 0x55 报文协议。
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

// NewVirtualTransport 创建带有逼真 AU05 默认参数的硬件模拟器实例。
func NewVirtualTransport() *VirtualTransport {
	// Step 1: 初始化虚拟 AU05 电量、固件版本与休眠/指示灯默认状态。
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
		ledParams:       [4]byte{0, 1, 0, 0},
		brightness:      80,
	}
}

// Name 返回虚拟传输层名称。
func (v *VirtualTransport) Name() string { return "virtual" }

// Start 启动虚拟传输层并立即触发已连接回调。
func (v *VirtualTransport) Start(onReport func(report []byte), onConn func(connected bool, err error)) error {
	// Step 1: 绑定报文与连接回调并将模拟器标记为在线。
	v.mu.Lock()
	v.onReport = onReport
	v.onConn = onConn
	v.started = true
	v.connected = true
	cb := v.onConn
	v.mu.Unlock()

	// Step 2: 在锁外通知上层连接已建立。
	if cb != nil {
		cb(true, nil)
	}
	return nil
}

// IsConnected 返回模拟器当前是否处于连接状态。
func (v *VirtualTransport) IsConnected() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.connected
}

// Close 关闭虚拟传输层并在状态变化时触发断开回调。
func (v *VirtualTransport) Close() error {
	// Step 1: 重置连接标志并保存回调引用。
	v.mu.Lock()
	wasConnected := v.connected
	v.connected = false
	v.started = false
	cb := v.onConn
	v.mu.Unlock()

	// Step 2: 若此前在线则在锁外派发断开通知。
	if wasConnected && cb != nil {
		cb(false, nil)
	}
	return nil
}

// SendReport 解密主机下发的加密报文，更新模拟硬件状态并回传加密回复帧。
func (v *VirtualTransport) SendReport(report [ReportSize]byte) error {
	// Step 1: 校验连接状态并解密入站 0x55 报文。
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

	// Step 2: 按命令类型分发到上线握手、心跳、读请求或写请求处理器。
	frame := ParseFrame(pt)
	var reply [PlaintextSize]byte
	hasReply := false
	switch {
	case frame.Cmd == CmdDevice && frame.Group == 0x01 && frame.Op == 0x10 && frame.Access == 0x00:
		v.softwareOnline = pt[4] == 0x03
		reply = pt
		reply[0] |= 0x80
		reply[3] += 0x10
		hasReply = true
	case frame.Cmd == CmdUSB && frame.Group == 0x01 && frame.Op == 0x23:
		v.heartbeatCount++
	case frame.Cmd == CmdDevice && frame.Access == AccessRead:
		reply, hasReply = v.handleReadLocked(frame, pt)
	case frame.Cmd == CmdDevice && (frame.Access == AccessWrite || frame.Access == AccessWriteConfig):
		reply, hasReply = v.handleWriteLocked(frame, pt)
	}
	cb := v.onReport
	v.mu.Unlock()

	// Step 3: 若需回复，重新加密为 0x55 报文并通知接收回调。
	if hasReply && cb != nil {
		var enc [ReportSize]byte
		EncodeReportInto(&enc, &reply)
		cb(enc[:])
	}
	return nil
}

// handleReadLocked 在持有 v.mu 时构造模拟器的只读查询回复帧。
func (v *VirtualTransport) handleReadLocked(frame ParsedFrame, pt [PlaintextSize]byte) ([PlaintextSize]byte, bool) {
	// Step 1: 填充通用读回复帧头（0x81 <grp> <op> 0x11）。
	var reply [PlaintextSize]byte
	reply[0] = CmdDevice | 0x80
	reply[1] = pt[1]
	reply[2] = pt[2]
	reply[3] = AccessRead + 0x10

	// Step 2: 按操作码填充模拟设备状态与遥测字段。
	switch (OpKey{frame.Group, frame.Op}) {
	case OpDeviceOnline:
		if v.deviceOnline {
			reply[4] = 0x01
		}
	case OpBattery:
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
	return reply, true
}

// handleWriteLocked 在持有 v.mu 时应用配置写入并构造写确认回复帧。
func (v *VirtualTransport) handleWriteLocked(frame ParsedFrame, pt [PlaintextSize]byte) ([PlaintextSize]byte, bool) {
	// Step 1: 填充通用写确认帧头（0x81 <grp> <op> <acc+0x10>）。
	var reply [PlaintextSize]byte
	reply[0] = CmdDevice | 0x80
	reply[1] = pt[1]
	reply[2] = pt[2]
	reply[3] = frame.Access + 0x10

	// Step 2: 更新对应模拟配置项并回写载荷。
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
	return reply, true
}

// SimulateKeyDown 向模拟器发送指定控件的加密按下通知报文。
func (v *VirtualTransport) SimulateKeyDown(ctrl ControlID) {
	v.emitKeyNotice(ctrl, true)
}

// SimulateKeyUp 向模拟器发送指定控件的加密抬起通知报文。
func (v *VirtualTransport) SimulateKeyUp(ctrl ControlID) {
	v.emitKeyNotice(ctrl, false)
}

// SimulateRotate 发送单次旋钮刻度旋转脉冲（与实机一致仅发送按下边沿）。
func (v *VirtualTransport) SimulateRotate(cw bool) {
	if cw {
		v.emitKeyNotice(ControlKnobCW, true)
	} else {
		v.emitKeyNotice(ControlKnobCCW, true)
	}
}

// SimulateClick 发送一次完整的模拟按下并延时抬起事件。
func (v *VirtualTransport) SimulateClick(ctrl ControlID, hold time.Duration) {
	// Step 1: 旋钮旋转仅发送脉冲，普通按键先发按下再等待 hold 后发抬起。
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

// SetBattery 更新模拟器电池百分比、估算毫伏电压及充电标志。
func (v *VirtualTransport) SetBattery(percent int, charging bool) {
	// Step 1: 钳位百分比到 0..100 并按锂电曲线计算模拟电压。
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

// SetDeviceOnline 设置模拟器机身无线唤醒在线状态。
func (v *VirtualTransport) SetDeviceOnline(online bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.deviceOnline = online
}

// SoftwareOnline 返回主机是否已向模拟器发送软件上线握手。
func (v *VirtualTransport) SoftwareOnline() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.softwareOnline
}

// emitKeyNotice 构造并加密一条 0x0B / 0x10 通知帧投递给上层回调。
func (v *VirtualTransport) emitKeyNotice(ctrl ControlID, pressed bool) {
	// Step 1: 在锁内检查连接与回调有效性。
	v.mu.Lock()
	if !v.connected || v.onReport == nil {
		v.mu.Unlock()
		return
	}
	cb := v.onReport
	v.mu.Unlock()

	// Step 2: 加密通知报文并回调投递。
	pt := BuildKeyNotice(ctrl, pressed, 0x70+uint8(ctrl))
	var enc [ReportSize]byte
	EncodeReportInto(&enc, &pt)
	cb(enc[:])
}
