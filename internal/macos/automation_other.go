//go:build !darwin

package macos

import "context"

type unsupportedExecutor struct{}

// NewExecutor returns an unsupported stub on non-macOS platforms.
func NewExecutor() Executor {
	return &unsupportedExecutor{}
}

func (u *unsupportedExecutor) CheckPermissions() PermissionStatus {
	return PermissionStatus{Details: ErrUnsupportedPlatform.Error()}
}

func (u *unsupportedExecutor) RequestAccessibility() error       { return ErrUnsupportedPlatform }
func (u *unsupportedExecutor) OpenSystemSettings(_ string) error { return ErrUnsupportedPlatform }
func (u *unsupportedExecutor) FrontmostApp(_ context.Context) (FrontmostApp, error) {
	return FrontmostApp{}, ErrUnsupportedPlatform
}
func (u *unsupportedExecutor) RunningApps(_ context.Context) (RunningSnapshot, error) {
	return RunningSnapshot{}, ErrUnsupportedPlatform
}
func (u *unsupportedExecutor) IsAppRunning(_ context.Context, _ []string, _ []string) (bool, error) {
	return false, ErrUnsupportedPlatform
}
func (u *unsupportedExecutor) ActivateApp(_ context.Context, _ string, _ string) error {
	return ErrUnsupportedPlatform
}
func (u *unsupportedExecutor) HideApp(_ context.Context, _ string, _ string) error {
	return ErrUnsupportedPlatform
}
func (u *unsupportedExecutor) SendShortcut(_ context.Context, _ []string) error {
	return ErrUnsupportedPlatform
}
func (u *unsupportedExecutor) SendScroll(_ context.Context, _ int) error {
	return ErrUnsupportedPlatform
}
func (u *unsupportedExecutor) RunAppleScript(_ context.Context, _ string) (string, error) {
	return "", ErrUnsupportedPlatform
}
func (u *unsupportedExecutor) TriggerDictation(_ context.Context) error {
	return ErrUnsupportedPlatform
}
func (u *unsupportedExecutor) OpenURL(_ context.Context, _ string) error {
	return ErrUnsupportedPlatform
}
func (u *unsupportedExecutor) HoldKeyDown(_ context.Context, _ []string) error {
	return ErrUnsupportedPlatform
}
func (u *unsupportedExecutor) HoldKeyUp(_ context.Context, _ []string) error {
	return ErrUnsupportedPlatform
}
func (u *unsupportedExecutor) FocusInputBox(_ context.Context, _ string, _ []string) (FocusInputResult, error) {
	return FocusInputResult{Focused: false, Method: "fallback", Detail: ErrUnsupportedPlatform.Error()}, nil
}
func (u *unsupportedExecutor) SelectInputSource(_ context.Context, _ string) error {
	return ErrUnsupportedPlatform
}
func (u *unsupportedExecutor) ListInputSourceIDs() []string {
	return nil
}

// ListInputSourceIDs returns ErrUnsupportedPlatform on non-darwin platforms.
func ListInputSourceIDs() ([]string, error) {
	return nil, ErrUnsupportedPlatform
}

// StartWorkspaceObserver is a no-op on non-darwin platforms.
func StartWorkspaceObserver() bool { return false }

// HasWorkspaceObserver reports whether an event-driven NSWorkspace observer is active.
func HasWorkspaceObserver() bool { return false }

// SetWorkspaceChangeCallback is a no-op on non-darwin platforms.
func SetWorkspaceChangeCallback(_ func()) {}

// ClearWorkspaceChangeCallback is a no-op on non-darwin platforms.
func ClearWorkspaceChangeCallback() {}
