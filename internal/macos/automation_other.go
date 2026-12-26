//go:build !darwin

package macos

import "context"

type unsupportedExecutor struct{}

// NewExecutor 在非 macOS 平台上返回不支持该平台的占位执行器。
func NewExecutor() Executor {
	return &unsupportedExecutor{}
}

// CheckPermissions 返回不支持当前平台的权限诊断结果。
func (u *unsupportedExecutor) CheckPermissions() PermissionStatus {
	return PermissionStatus{Details: ErrUnsupportedPlatform.Error()}
}

// RequestAccessibility 在非 macOS 平台上返回平台不支持错误。
func (u *unsupportedExecutor) RequestAccessibility() error { return ErrUnsupportedPlatform }

// OpenSystemSettings 在非 macOS 平台上返回平台不支持错误。
func (u *unsupportedExecutor) OpenSystemSettings(_ string) error { return ErrUnsupportedPlatform }

// FrontmostApp 在非 macOS 平台上返回平台不支持错误。
func (u *unsupportedExecutor) FrontmostApp(_ context.Context) (FrontmostApp, error) {
	return FrontmostApp{}, ErrUnsupportedPlatform
}

// RunningApps 在非 macOS 平台上返回平台不支持错误。
func (u *unsupportedExecutor) RunningApps(_ context.Context) (RunningSnapshot, error) {
	return RunningSnapshot{}, ErrUnsupportedPlatform
}

// IsAppRunning 在非 macOS 平台上返回平台不支持错误。
func (u *unsupportedExecutor) IsAppRunning(_ context.Context, _ []string, _ []string) (bool, error) {
	return false, ErrUnsupportedPlatform
}

// ActivateApp 在非 macOS 平台上返回平台不支持错误。
func (u *unsupportedExecutor) ActivateApp(_ context.Context, _ string, _ string) error {
	return ErrUnsupportedPlatform
}

// HideApp 在非 macOS 平台上返回平台不支持错误。
func (u *unsupportedExecutor) HideApp(_ context.Context, _ string, _ string) error {
	return ErrUnsupportedPlatform
}

// SendShortcut 在非 macOS 平台上返回平台不支持错误。
func (u *unsupportedExecutor) SendShortcut(_ context.Context, _ []string) error {
	return ErrUnsupportedPlatform
}

// SendScroll 在非 macOS 平台上返回平台不支持错误。
func (u *unsupportedExecutor) SendScroll(_ context.Context, _ int) error {
	return ErrUnsupportedPlatform
}

// RunAppleScript 在非 macOS 平台上返回平台不支持错误。
func (u *unsupportedExecutor) RunAppleScript(_ context.Context, _ string) (string, error) {
	return "", ErrUnsupportedPlatform
}

// TriggerDictation 在非 macOS 平台上返回平台不支持错误。
func (u *unsupportedExecutor) TriggerDictation(_ context.Context) error {
	return ErrUnsupportedPlatform
}

// OpenURL 在非 macOS 平台上返回平台不支持错误。
func (u *unsupportedExecutor) OpenURL(_ context.Context, _ string) error {
	return ErrUnsupportedPlatform
}

// HoldKeyDown 在非 macOS 平台上返回平台不支持错误。
func (u *unsupportedExecutor) HoldKeyDown(_ context.Context, _ []string) error {
	return ErrUnsupportedPlatform
}

// HoldKeyUp 在非 macOS 平台上返回平台不支持错误。
func (u *unsupportedExecutor) HoldKeyUp(_ context.Context, _ []string) error {
	return ErrUnsupportedPlatform
}

// FocusInputBox 在非 macOS 平台上优雅降级并返回 fallback 结果。
func (u *unsupportedExecutor) FocusInputBox(_ context.Context, _ string, _ []string) (FocusInputResult, error) {
	return FocusInputResult{Focused: false, Method: "fallback", Detail: ErrUnsupportedPlatform.Error()}, nil
}

// SelectInputSource 在非 macOS 平台上返回平台不支持错误。
func (u *unsupportedExecutor) SelectInputSource(_ context.Context, _ string) error {
	return ErrUnsupportedPlatform
}

// ListInputSourceIDs 在非 macOS 平台上返回空输入源列表。
func (u *unsupportedExecutor) ListInputSourceIDs() []string {
	return nil
}

// ListInputSourceIDs 在非 macOS 平台上返回平台不支持错误。
func ListInputSourceIDs() ([]string, error) {
	return nil, ErrUnsupportedPlatform
}

// StartWorkspaceObserver 在非 macOS 平台上为空操作并返回 false。
func StartWorkspaceObserver() bool { return false }

// HasWorkspaceObserver 在非 macOS 平台上始终返回 false。
func HasWorkspaceObserver() bool { return false }

// SetWorkspaceChangeCallback 在非 macOS 平台上为空操作。
func SetWorkspaceChangeCallback(_ func()) {}

// ClearWorkspaceChangeCallback 在非 macOS 平台上为空操作。
func ClearWorkspaceChangeCallback() {}
