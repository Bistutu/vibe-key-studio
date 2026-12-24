//go:build !darwin

package au05

import "errors"

// CheckHIDAccess returns unsupported on non-macOS platforms.
func CheckHIDAccess() AccessStatus {
	return AccessStatus{Granted: false, Status: "unsupported"}
}

// RequestHIDAccess returns false on non-macOS platforms.
func RequestHIDAccess() bool {
	return false
}

// IOKitTransport stub for non-macOS builds.
type IOKitTransport struct{}

func NewIOKitTransport() *IOKitTransport { return &IOKitTransport{} }
func (t *IOKitTransport) Name() string   { return "iokit" }
func (t *IOKitTransport) Start(func([]byte), func(bool, error)) error {
	return errors.New("IOKit HID transport is only supported on macOS")
}
func (t *IOKitTransport) SendReport([ReportSize]byte) error {
	return errors.New("IOKit HID transport is only supported on macOS")
}
func (t *IOKitTransport) IsConnected() bool { return false }
func (t *IOKitTransport) Close() error      { return nil }
