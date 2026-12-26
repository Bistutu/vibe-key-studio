//go:build !darwin

package au05

import "errors"

// HIDDeviceInfo 描述发现的 HID 接口信息（非 macOS 平台桩定义）。
type HIDDeviceInfo struct {
	VendorID         uint16 `json:"vendorId"`
	ProductID        uint16 `json:"productId"`
	PrimaryUsagePage uint16 `json:"primaryUsagePage"`
	PrimaryUsage     uint16 `json:"primaryUsage"`
	Product          string `json:"product"`
	Manufacturer     string `json:"manufacturer"`
	MaxInputReport   int32  `json:"maxInputReport"`
	MaxOutputReport  int32  `json:"maxOutputReport"`
}

// ListMatchingHIDDevices 在非 macOS 平台上返回不支持错误。
func ListMatchingHIDDevices(filterVID uint16) ([]HIDDeviceInfo, error) {
	return nil, errors.New("IOKit HID enumeration is only supported on macOS")
}

// CheckHIDAccess 在非 macOS 平台上返回 unsupported 状态。
func CheckHIDAccess() AccessStatus {
	return AccessStatus{Granted: false, Status: "unsupported"}
}

// RequestHIDAccess 在非 macOS 平台上直接返回 false。
func RequestHIDAccess() bool {
	return false
}

// IOKitTransport 为非 macOS 平台的交叉编译桩实现。
type IOKitTransport struct {
	SkipInterface2Seize bool
}

// NewIOKitTransport 创建非 macOS 平台的 IOKitTransport 桩实例。
func NewIOKitTransport() *IOKitTransport { return &IOKitTransport{} }

// Name 返回传输层标识符。
func (t *IOKitTransport) Name() string { return "iokit" }

// Start 在非 macOS 平台上返回不支持错误。
func (t *IOKitTransport) Start(func([]byte), func(bool, error)) error {
	return errors.New("IOKit HID transport is only supported on macOS")
}

// SendReport 在非 macOS 平台上返回不支持错误。
func (t *IOKitTransport) SendReport([ReportSize]byte) error {
	return errors.New("IOKit HID transport is only supported on macOS")
}

// IsConnected 在非 macOS 平台上恒返回 false。
func (t *IOKitTransport) IsConnected() bool { return false }

// Interface2Seized 在非 macOS 平台上恒返回 false。
func (t *IOKitTransport) Interface2Seized() bool { return false }

// RetryInterface2Seize 在非 macOS 平台上恒返回 false。
func (t *IOKitTransport) RetryInterface2Seize() bool { return false }

// Close 在非 macOS 平台上为空操作。
func (t *IOKitTransport) Close() error { return nil }
