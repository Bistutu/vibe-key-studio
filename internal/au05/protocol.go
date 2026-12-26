package au05

import (
	"encoding/binary"
	"fmt"
	"strings"
	"time"
)

// ControlID 标识 Ulanzi AU05 Vibe Key 上的 6 个物理输入控件。
type ControlID uint8

const (
	ControlKey1      ControlID = 0 // 顶部 / 语音键
	ControlKey2      ControlID = 1 // 中间 / 确认键
	ControlKey3      ControlID = 2 // 底部 / 取消键
	ControlKnobPress ControlID = 3 // 旋钮按压
	ControlKnobCW    ControlID = 4 // 旋钮顺时针（右旋）
	ControlKnobCCW   ControlID = 5 // 旋钮逆时针（左旋）

	controlCount = 6
)

// String 返回控件的规范 snake_case 名称。
func (c ControlID) String() string {
	// Step 1: 按物理控件编号映射为可读标识符。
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

// IsValid 判断 c 是否为 6 个合法 AU05 物理控件之一。
func (c ControlID) IsValid() bool {
	return c <= ControlKnobCCW
}

// IsRotary 判断 c 是否为仅上报按下脉冲的旋钮旋转事件（4 或 5）。
func (c ControlID) IsRotary() bool {
	return c == ControlKnobCW || c == ControlKnobCCW
}

// ParseControlID 将规范或常用别名字符串解析为 ControlID。
func ParseControlID(s string) (ControlID, bool) {
	// Step 1: 规范化输入字符串并匹配已知控件别名。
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

// GestureType 表示原始按压边沿（用于 UI 高亮与 PTT）及识别后的高级手势。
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

// InputEvent 为手势识别器或 Manager 向外分发的单次硬件输入事件。
type InputEvent struct {
	Control       ControlID   `json:"control"`
	ControlName   string      `json:"controlName"`
	Gesture       GestureType `json:"gesture"`
	LogicalAction uint8       `json:"logicalAction,omitempty"`
	DurationMs    int64       `json:"durationMs,omitempty"`
	Simulated     bool        `json:"simulated,omitempty"`
	Timestamp     time.Time   `json:"timestamp"`
}

// 协议帧头命令类型（pt[0] & 0x1F）。
const (
	CmdDevice    uint8 = 0x01
	CmdUSB       uint8 = 0x06
	CmdNotice    uint8 = 0x0B
	CmdDongleFWU uint8 = 0x1E
	CmdDeviceFWU uint8 = 0x1F
)

// 异步通知子类型（当 cmd == CmdNotice 时的 pt[1]）。
const (
	NoticeKeyEvent  uint8 = 0x10
	NoticeHeartbeat uint8 = 0x7B
)

// 配置读写访问码（请求位于 pt[3] 低半字节，回复为请求值 + 0x10）。
const (
	AccessRead        uint8 = 0x01
	AccessWrite       uint8 = 0x02
	AccessWriteConfig uint8 = 0x04
)

// OpKey 标识 AU05 厂商协议命令表中的一组（分组, 操作码）。
type OpKey struct {
	Group uint8
	Op    uint8
}

// 经实机与逆向资料核验的 AU05 厂商通道操作码表。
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

// LEDMode 表示 AU05 状态指示灯的工作模式。
type LEDMode string

const (
	LEDModeWorking   LEDMode = "working"
	LEDModeAlwaysOn  LEDMode = "always_on"
	LEDModeAlwaysOff LEDMode = "always_off"
	LEDModeUnknown   LEDMode = "unknown"
)

// RawKeyEvent 表示解密后的 0x0B / 0x10 按键或旋钮异步通知。
type RawKeyEvent struct {
	LogicalAction uint8
	Pressed       bool
	Control       ControlID
}

// ParsedFrame 保存解密后 64 字节明文帧的结构化解析结果。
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

// MatchesReply 判断当前帧是否为指定操作码的回复报文。
func (f ParsedFrame) MatchesReply(key OpKey) bool {
	return f.IsReply && f.Group == key.Group && f.Op == key.Op
}

// BuildSoftwareOnline 构造软件上线握手帧（01 01 10 00 03）。
func BuildSoftwareOnline() [PlaintextSize]byte {
	var pt [PlaintextSize]byte
	pt[0] = CmdDevice
	pt[1] = 0x01
	pt[2] = 0x10
	pt[3] = 0x00
	pt[4] = 0x03
	return pt
}

// BuildSoftwareOffline 构造软件下线归还控制权帧（01 01 10 00 00）。
func BuildSoftwareOffline() [PlaintextSize]byte {
	var pt [PlaintextSize]byte
	pt[0] = CmdDevice
	pt[1] = 0x01
	pt[2] = 0x10
	pt[3] = 0x00
	pt[4] = 0x00
	return pt
}

// BuildHeartbeat 构造 Ulanzi Studio 1Hz 设备心跳帧（06 01 23 00 01）。
func BuildHeartbeat() [PlaintextSize]byte {
	var pt [PlaintextSize]byte
	pt[0] = CmdUSB
	pt[1] = 0x01
	pt[2] = 0x23
	pt[3] = 0x00
	pt[4] = 0x01
	return pt
}

// BuildHooksPoll 构造 Hooks 模式轮询帧（01 0b 89 01）。
func BuildHooksPoll() [PlaintextSize]byte {
	return BuildReadOp(OpHooksMode)
}

// BuildReadOp 构造只读配置与状态查询帧（01 <grp> <op> 01）。
func BuildReadOp(key OpKey) [PlaintextSize]byte {
	var pt [PlaintextSize]byte
	pt[0] = CmdDevice
	pt[1] = key.Group
	pt[2] = key.Op
	pt[3] = AccessRead
	return pt
}

// BuildSetStandbyTime 构造待机时间写入帧（01 01 2c 02 <u32le>）。
func BuildSetStandbyTime(seconds uint32) [PlaintextSize]byte {
	var pt [PlaintextSize]byte
	pt[0] = CmdDevice
	pt[1] = OpStandbyTime.Group
	pt[2] = OpStandbyTime.Op
	pt[3] = AccessWrite
	binary.LittleEndian.PutUint32(pt[4:8], seconds)
	return pt
}

// BuildSetSleepTime 构造休眠时间写入帧（01 01 42 02 <u32le>）。
func BuildSetSleepTime(seconds uint32) [PlaintextSize]byte {
	var pt [PlaintextSize]byte
	pt[0] = CmdDevice
	pt[1] = OpSleepTime.Group
	pt[2] = OpSleepTime.Op
	pt[3] = AccessWrite
	binary.LittleEndian.PutUint32(pt[4:8], seconds)
	return pt
}

// BuildWriteOpRaw 构造自定义载荷写入帧（载荷从偏移 4 开始拷贝）。
func BuildWriteOpRaw(key OpKey, access uint8, payload []byte) [PlaintextSize]byte {
	var pt [PlaintextSize]byte
	pt[0] = CmdDevice
	pt[1] = key.Group
	pt[2] = key.Op
	pt[3] = access
	copy(pt[4:DecryptedValidSize], payload)
	return pt
}

// BuildReadButtonMapping 构造板载按键映射读取帧（01 06 50 01 <idx> 00*10 <type>）。
func BuildReadButtonMapping(idx ControlID, mapType uint8) [PlaintextSize]byte {
	// Step 1: 写入设备命令头与板载映射查询操作码。
	var pt [PlaintextSize]byte
	pt[0] = CmdDevice
	pt[1] = OpButtonMapping.Group
	pt[2] = OpButtonMapping.Op
	pt[3] = AccessRead
	// Step 2: 填入物理控件索引与映射类型偏移字节。
	pt[4] = uint8(idx)
	pt[15] = mapType
	return pt
}

// BuildKeyNotice 构造合成的 0x0B / 0x10 按键通知帧（供模拟器与单测使用）。
func BuildKeyNotice(ctrl ControlID, pressed bool, logicalAction uint8) [PlaintextSize]byte {
	// Step 1: 写入通知命令字、按键子类型与逻辑动作编号。
	var pt [PlaintextSize]byte
	pt[0] = CmdNotice
	pt[1] = NoticeKeyEvent
	pt[2] = logicalAction

	// Step 2: 写入按压边沿标志与物理控件索引。
	if pressed {
		pt[3] = 0x01
	} else {
		pt[3] = 0x00
	}
	pt[4] = uint8(ctrl)
	return pt
}

// ParseInputNotice 零分配解析 0x0B / 0x10 按键与旋钮异步通知帧。
func ParseInputNotice(pt *[PlaintextSize]byte) (RawKeyEvent, bool) {
	// Step 1: 校验命令字与按键通知子类型标志。
	if (pt[0]&0x1F) != CmdNotice || pt[1] != NoticeKeyEvent {
		return RawKeyEvent{}, false
	}
	// Step 2: 提取逻辑动作、按下边沿标志与物理控件编号。
	return RawKeyEvent{
		LogicalAction: pt[2],
		Pressed:       (pt[3] & 0x01) != 0,
		Control:       ControlID(pt[4]),
	}, true
}

// ParseFrame 解析解密后的 64 字节明文协议帧。
func ParseFrame(pt [PlaintextSize]byte) ParsedFrame {
	// Step 1: 提取公共命令字与回复标志。
	f := ParsedFrame{
		Cmd:     pt[0] & 0x1F,
		IsReply: (pt[0] & 0x80) != 0,
		Raw:     pt,
	}

	// Step 2: 若为异步通知帧，按子类型解析按键事件或心跳计数。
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

	// Step 3: 若为读写请求/回复帧，提取分组、操作码、访问码与有效载荷。
	f.Group = pt[1] & 0x0F
	f.SubGroup = pt[1] >> 4
	f.Op = pt[2]
	f.Access = pt[3]
	f.Payload = pt[4:DecryptedValidSize]
	return f
}

// ParseDeviceOnline 解析 (0x03, 0x0A) 设备机身在线状态回复。
func ParseDeviceOnline(pt [PlaintextSize]byte) (online bool, ok bool) {
	f := ParseFrame(pt)
	if !f.MatchesReply(OpDeviceOnline) {
		return false, false
	}
	return (pt[4] & 0x01) != 0, true
}

// BatteryReading 保存解码后的 AU05 (0x01, 0x02) 电量与电压信息。
type BatteryReading struct {
	Percent   int
	VoltageMV int
	Charging  bool
	HasCharge bool
}

// ParseBatteryReading 解析 AU05 (0x01, 0x02) 电量回复（兼容实机 [mV_lo, mV_hi, pct, chg] 与单字节格式）。
func ParseBatteryReading(pt [PlaintextSize]byte) (BatteryReading, bool) {
	// Step 1: 校验回复帧是否匹配 OpBattery。
	f := ParseFrame(pt)
	if !f.MatchesReply(OpBattery) {
		return BatteryReading{Percent: -1}, false
	}

	// Step 2: 优先识别实机毫伏+百分比格式（2800..4600 mV）。
	mv := int(binary.LittleEndian.Uint16(pt[4:6]))
	if mv >= 2800 && mv <= 4600 {
		pct := int(pt[6])
		if pct > 100 {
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

	// Step 3: 兼容单字节百分比回退格式（pt[4]=0..100 且 pt[5]==0, pt[6]==0）。
	if pt[4] <= 100 && pt[5] == 0 && pt[6] == 0 {
		return BatteryReading{Percent: int(pt[4])}, true
	}
	return BatteryReading{Percent: -1}, false
}

// ParseBatteryReply 解析 (0x01, 0x02) 电量回复并返回百分比（0..100）。
func ParseBatteryReply(pt [PlaintextSize]byte) (percent int, ok bool) {
	r, ok := ParseBatteryReading(pt)
	if !ok {
		return -1, false
	}
	return r.Percent, true
}

// ParseChargingReply 解析 (0x08, 0x02) 充电状态回复。
func ParseChargingReply(pt [PlaintextSize]byte) (charging bool, ok bool) {
	f := ParseFrame(pt)
	if !f.MatchesReply(OpCharging) {
		return false, false
	}
	return pt[4] != 0, true
}

// ParseU32LEPayload 从明文偏移 4..8 读取小端 uint32 数值。
func ParseU32LEPayload(pt [PlaintextSize]byte) uint32 {
	return binary.LittleEndian.Uint32(pt[4:8])
}

// ParseASCIIPayload 从明文偏移 4..56 提取可打印 ASCII 字符串。
func ParseASCIIPayload(pt [PlaintextSize]byte) string {
	// Step 1: 逐字节扫描直至 NUL 终止符，仅保留可打印 ASCII 字符。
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

// ParseVersionReply 解析固件或硬件版本号（兼容 AU05 04/04 二进制头、ASCII 及紧凑三字节格式）。
func ParseVersionReply(pt [PlaintextSize]byte) string {
	// Step 1: 优先识别实机 OpFirmwareVersion (04/04) 二进制头（pt[9:12] 为 major.minor.patch）。
	if pt[4] == 0x41 && pt[5] == 0x00 && pt[6] == 0x00 && (pt[9] != 0 || pt[10] != 0 || pt[11] != 0) {
		return fmt.Sprintf("%d.%d.%d", pt[9], pt[10], pt[11])
	}

	// Step 2: 尝试提取 ASCII 版本字符串，其次兼容紧凑三字节版本号。
	if s := ParseASCIIPayload(pt); len(s) >= 3 && strings.ContainsAny(s, ".0123456789") {
		return s
	}
	if pt[4] < 32 && (pt[4] != 0 || pt[5] != 0 || pt[6] != 0) {
		return fmt.Sprintf("%d.%d.%d", pt[4], pt[5], pt[6])
	}
	return ""
}
