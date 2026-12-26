package app

import (
	"context"
	"strings"
	"time"

	"vibe-key-studio/internal/au05"
	"vibe-key-studio/internal/config"
)

// SetTransportMode 在自动识别（auto）、仅实体硬件（hardware）与虚拟模拟器（virtual）间切换。
func (s *StudioService) SetTransportMode(mode string) (StudioState, error) {
	// Step 1: 先释放活跃 PTT 防卡键，再切换底层传输驱动模式。
	s.actionEngine.ReleaseActivePTT(context.Background())
	tm := au05.TransportMode(strings.ToLower(strings.TrimSpace(mode)))
	if err := s.au05Mgr.SetMode(tm); err != nil {
		return s.GetSnapshot(), err
	}

	// Step 2: 持久化传输模式，补同步虚拟设备参数并广播状态。
	s.mu.Lock()
	s.cfg.Device.TransportMode = string(tm)
	err := s.saveConfigLocked()
	s.mu.Unlock()
	s.syncPersistedPrefsToVirtualDevice()
	s.markDirtyAndBroadcast()
	return s.GetSnapshot(), err
}

// ReconnectDevice 重新连接当前 AU05 传输并刷新设备遥测与虚拟参数。
func (s *StudioService) ReconnectDevice() (StudioState, error) {
	// Step 1: 执行底层重连，成功后同步虚拟设备偏好并广播最新状态。
	err := s.au05Mgr.Reconnect()
	if err == nil {
		s.syncPersistedPrefsToVirtualDevice()
	}
	s.markDirtyAndBroadcast()
	return s.GetSnapshot(), err
}

// syncPersistedPrefsToVirtualDevice 在虚拟模拟器重连或启动后恢复已保存的硬件参数。
func (s *StudioService) syncPersistedPrefsToVirtualDevice() {
	// Step 1: 仅当当前为已连接的虚拟模拟器时才补写持久化参数。
	if s.au05Mgr.Virtual() == nil || !s.au05Mgr.State().Connected {
		return
	}
	s.mu.RLock()
	prefs := s.cfg.Device
	s.mu.RUnlock()

	// Step 2: 在 2 秒超时内恢复待机/休眠时间、亮度、LED 模式与降噪档位。
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = s.au05Mgr.SetStandbySeconds(ctx, prefs.StandbySec)
	_ = s.au05Mgr.SetSleepSeconds(ctx, prefs.SleepSec)
	_ = s.au05Mgr.SetBrightness(ctx, prefs.LEDBrightness)
	_ = s.au05Mgr.SetLEDMode(ctx, au05.LEDMode(ledModeCodeToString(prefs.LEDMode)))
	_ = s.au05Mgr.SetNoiseReduction(ctx, min(prefs.MicNRLevel, 2))
}

// SafeDisconnectDevice 同步释放 PTT、发送 Software Offline 归还离线预设并断开 AU05 句柄。
func (s *StudioService) SafeDisconnectDevice() (StudioState, error) {
	s.actionEngine.ReleaseActivePTT(context.Background())
	err := s.au05Mgr.SafeDisconnect()
	s.markDirtyAndBroadcast()
	return s.GetSnapshot(), err
}

// UpdateDeviceSettings 持久化设备与手势手感参数，并仅对实际发生变化的硬件寄存器下发 HID 写入。
func (s *StudioService) UpdateDeviceSettings(settings HardwareSettings) (StudioState, error) {
	// Step 1: 钳制并更新持久化配置，记录变更前的设备偏好用于差异比对。
	prevDev, nextDev, saveErr := s.applyDevicePrefsLocked(settings)

	// Step 2: 立即将手势判定阈值与滚轮步长实时同步至 AU05 Manager 与 ActionEngine。
	s.au05Mgr.SetLongPressThreshold(time.Duration(nextDev.LongPressMs) * time.Millisecond)
	s.au05Mgr.SetDoublePressWindow(time.Duration(nextDev.DoublePressMs) * time.Millisecond)
	s.actionEngine.SyncDevicePrefs(nextDev)

	// Step 3: 仅针对实际修改过的硬件 EEPROM 寄存器发送 HID 写指令，避免修改手势手感时误刷硬件。
	applyErr := s.applyChangedHardwareRegisters(prevDev, nextDev)
	s.markDirtyAndBroadcast()
	if saveErr != nil {
		return s.GetSnapshot(), saveErr
	}
	return s.GetSnapshot(), applyErr
}

// applyDevicePrefsLocked 钳制入参范围、更新内存配置并原子落盘，返回前后 DevicePrefs 快照。
func (s *StudioService) applyDevicePrefsLocked(settings HardwareSettings) (config.DevicePrefs, config.DevicePrefs, error) {
	// Step 1: 规范化降噪档位与 LED 亮度边界。
	nr := clampInt(settings.MicNoiseReduction, 0, 2)
	brightness := clampInt(settings.LEDBrightness, 0, 100)

	// Step 2: 持锁记录旧配置、应用新字段并执行配置规范化与落盘。
	s.mu.Lock()
	defer s.mu.Unlock()
	prevDev := s.cfg.Device
	s.cfg.Device.StandbySec = settings.StandbySec
	s.cfg.Device.SleepSec = settings.SleepSec
	s.cfg.Device.MicNRLevel = uint8(nr)
	s.cfg.Device.LEDBrightness = uint8(brightness)
	s.cfg.Device.LEDMode = ledModeStringToCode(settings.LEDMode)
	if settings.LongPressMs > 0 {
		s.cfg.Device.LongPressMs = clampInt(settings.LongPressMs, 150, 1500)
	}
	if settings.DoublePressMs > 0 {
		s.cfg.Device.DoublePressMs = clampInt(settings.DoublePressMs, 150, 500)
	}
	if settings.ScrollStep > 0 {
		s.cfg.Device.ScrollStep = clampInt(settings.ScrollStep, 1, 12)
	}
	s.cfg.Device.NaturalScroll = settings.NaturalScroll
	s.cfg.Normalize()
	return prevDev, s.cfg.Device, s.saveConfigLocked()
}

// applyChangedHardwareRegisters 仅向已连接的 AU05 下发发生实际变化的硬件寄存器写入命令。
func (s *StudioService) applyChangedHardwareRegisters(prev, next config.DevicePrefs) error {
	// Step 1: 设备未连接或 5 项硬件寄存器均未变化时直接零写入返回。
	if !s.au05Mgr.State().Connected {
		return nil
	}
	if prev.StandbySec == next.StandbySec &&
		prev.SleepSec == next.SleepSec &&
		prev.LEDBrightness == next.LEDBrightness &&
		prev.LEDMode == next.LEDMode &&
		prev.MicNRLevel == next.MicNRLevel {
		return nil
	}

	// Step 2: 在 3 秒超时内逐项下发已变更的寄存器，记录首个错误。
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var applyErr error
	if prev.StandbySec != next.StandbySec {
		if err := s.au05Mgr.SetStandbySeconds(ctx, next.StandbySec); err != nil && applyErr == nil {
			applyErr = err
		}
	}
	if prev.SleepSec != next.SleepSec {
		if err := s.au05Mgr.SetSleepSeconds(ctx, next.SleepSec); err != nil && applyErr == nil {
			applyErr = err
		}
	}
	if prev.LEDBrightness != next.LEDBrightness {
		if err := s.au05Mgr.SetBrightness(ctx, next.LEDBrightness); err != nil && applyErr == nil {
			applyErr = err
		}
	}
	if prev.LEDMode != next.LEDMode {
		if err := s.au05Mgr.SetLEDMode(ctx, au05.LEDMode(ledModeCodeToString(next.LEDMode))); err != nil && applyErr == nil {
			applyErr = err
		}
	}
	if prev.MicNRLevel != next.MicNRLevel {
		if err := s.au05Mgr.SetNoiseReduction(ctx, next.MicNRLevel); err != nil && applyErr == nil {
			applyErr = err
		}
	}
	return applyErr
}

// clampInt 将整数值限制在 [lo, hi] 闭区间内。
func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
