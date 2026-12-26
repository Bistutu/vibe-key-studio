//go:build !darwin

package au05

import "errors"

// HIDDeviceInfo describes a discovered HID interface (stub on non-macOS).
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

// ListMatchingHIDDevices is only supported on macOS.
func ListMatchingHIDDevices(filterVID uint16) ([]HIDDeviceInfo, error) {
	return nil, errors.New("IOKit HID enumeration is only supported on macOS")
}

// CheckHIDAccess returns unsupported on non-macOS platforms.
func CheckHIDAccess() AccessStatus {
	return AccessStatus{Granted: false, Status: "unsupported"}
}

// RequestHIDAccess returns false on non-macOS platforms.
func RequestHIDAccess() bool {
	return false
}

// IOKitTransport stub for non-macOS builds.
type IOKitTransport struct {
	SkipInterface2Seize bool
}

func NewIOKitTransport() *IOKitTransport { return &IOKitTransport{} }
func (t *IOKitTransport) Name() string   { return "iokit" }
func (t *IOKitTransport) Start(func([]byte), func(bool, error)) error {
	return errors.New("IOKit HID transport is only supported on macOS")
}
func (t *IOKitTransport) SendReport([ReportSize]byte) error {
	return errors.New("IOKit HID transport is only supported on macOS")
}
func (t *IOKitTransport) IsConnected() bool      { return false }
func (t *IOKitTransport) Interface2Seized() bool { return false }
func (t *IOKitTransport) Close() error           { return nil }
