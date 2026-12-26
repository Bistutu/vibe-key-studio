package stats

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	currentStatsVersion = 1
	defaultSaveDebounce = 1500 * time.Millisecond
)

// Snapshot 表示某一时刻的使用统计只读快照（支持无上限累计与本地日期自动跨天清零）。
type Snapshot struct {
	TodayDate      string  `json:"todayDate"`
	TodayTaps      int     `json:"todayTaps"`
	TodayVoice     int     `json:"todayVoice"`
	TotalActions   int     `json:"totalActions"`
	HourlyActivity [24]int `json:"hourlyActivity"`
}

type persistedStats struct {
	Version        int     `json:"version"`
	TodayDate      string  `json:"todayDate"`
	TodayTaps      int     `json:"todayTaps"`
	TodayVoice     int     `json:"todayVoice"`
	TotalActions   int     `json:"totalActions"`
	HourlyActivity [24]int `json:"hourlyActivity"`
}

// Store 负责维护无上限的使用统计计数器，并通过防抖与原子写入持久化到磁盘。
type Store struct {
	mu          sync.Mutex
	persistMu   sync.Mutex
	path        string
	debounce    time.Duration
	todayDate   string
	todayTaps   int
	todayVoice  int
	totalAction int
	hourly      [24]int
	dirty       bool
	writeGen    uint64
	saveTimer   *time.Timer
}

// NewStore 创建统计存储实例；若指定路径已存在合法统计文件则自动恢复历史累计数据。
func NewStore(path string) *Store {
	// Step 1: 初始化存储结构体与默认防抖间隔。
	s := &Store{
		path:     strings.TrimSpace(path),
		debounce: defaultSaveDebounce,
	}
	// Step 2: 若存在持久化路径则尝试加载已有统计数据（损坏或缺失时优雅降级为空统计）。
	if s.path != "" {
		s.loadFromDisk()
	}
	return s
}

// RecordAction 记录一次已完成的用户触发动作，自动处理跨天重置并触发防抖落盘。
func (s *Store) RecordAction(isVoice bool, now time.Time) {
	// Step 1: 规范化本地时间戳并加锁检查跨天翻转。
	localNow := normalizeTime(now)
	s.mu.Lock()
	s.rolloverLocked(localNow)

	// Step 2: 递增无上限的今日与历史总计数器及小时分布桶。
	s.totalAction++
	s.todayTaps++
	if isVoice {
		s.todayVoice++
	}
	hour := localNow.Hour()
	if hour >= 0 && hour < 24 {
		s.hourly[hour]++
	}

	// Step 3: 标记脏状态并预约防抖异步写入。
	s.dirty = true
	s.writeGen++
	s.scheduleSaveLocked()
	s.mu.Unlock()
}

// Snapshot 返回当前时刻的统计只读快照；若已跨过本地午夜会自动清零今日统计。
func (s *Store) Snapshot(now time.Time) Snapshot {
	// Step 1: 规范化本地时间并在锁内检测跨天重置。
	localNow := normalizeTime(now)
	s.mu.Lock()
	if s.rolloverLocked(localNow) {
		s.dirty = true
		s.writeGen++
		s.scheduleSaveLocked()
	}

	// Step 2: 构造按值拷贝的不可变快照返回。
	snap := s.snapshotLocked()
	s.mu.Unlock()
	return snap
}

// RolloverIfNeeded 检查本地日期是否已切换；若发生跨天清零则返回 true 并预约落盘。
func (s *Store) RolloverIfNeeded(now time.Time) bool {
	// Step 1: 规范化本地时间并检查当前统计日期是否滞后。
	localNow := normalizeTime(now)
	s.mu.Lock()
	rolled := s.rolloverLocked(localNow)
	// Step 2: 仅在发生跨天重置时标记脏状态并触发异步保存。
	if rolled {
		s.dirty = true
		s.writeGen++
		s.scheduleSaveLocked()
	}
	s.mu.Unlock()
	return rolled
}

// Reset 清零今日与历史全部统计计数，并立即同步原子写入磁盘。
func (s *Store) Reset(now time.Time) error {
	// Step 1: 锁内取消挂起的防抖定时器并将全部统计字段重置为当日零值。
	localNow := normalizeTime(now)
	s.mu.Lock()
	s.stopTimerLocked()
	s.todayDate = formatLocalDate(localNow)
	s.todayTaps = 0
	s.todayVoice = 0
	s.totalAction = 0
	s.hourly = [24]int{}
	s.dirty = true
	s.writeGen++
	s.mu.Unlock()

	// Step 2: 立即同步刷新至磁盘确保重置结果持久化。
	return s.Flush()
}

// Flush 取消待触发的防抖定时器，并将未落盘的最新统计数据同步原子写入磁盘。
func (s *Store) Flush() error {
	// Step 1: 在持久化互斥锁下捕获待写入快照与版本号，防止并发写覆盖。
	s.persistMu.Lock()
	defer s.persistMu.Unlock()

	s.mu.Lock()
	s.stopTimerLocked()
	if !s.dirty || s.path == "" {
		s.dirty = false
		s.mu.Unlock()
		return nil
	}
	snap := s.snapshotLocked()
	gen := s.writeGen
	targetPath := s.path
	s.mu.Unlock()

	// Step 2: 序列化并原子写入统计文件。
	if err := writeSnapshotAtomic(targetPath, snap); err != nil {
		return err
	}

	// Step 3: 仅当写入期间无新变更时清除脏标记。
	s.mu.Lock()
	if s.writeGen == gen {
		s.dirty = false
	}
	s.mu.Unlock()
	return nil
}

// loadFromDisk 从磁盘读取既有统计 JSON 并恢复合法非负计数值。
func (s *Store) loadFromDisk() {
	// Step 1: 读取并解析统计文件，不存在或损坏时直接忽略。
	raw, err := os.ReadFile(s.path)
	if err != nil {
		return
	}
	var disk persistedStats
	if err := json.Unmarshal(raw, &disk); err != nil {
		return
	}

	// Step 2: 校验并回填非负统计字段与小时分布数组。
	s.todayDate = strings.TrimSpace(disk.TodayDate)
	s.todayTaps = clampNonNegative(disk.TodayTaps)
	s.todayVoice = clampNonNegative(disk.TodayVoice)
	s.totalAction = clampNonNegative(disk.TotalActions)
	for i := 0; i < 24; i++ {
		s.hourly[i] = clampNonNegative(disk.HourlyActivity[i])
	}
}

// rolloverLocked 在持有 s.mu 时检查是否跨过本地日期，若跨天则清空今日数据但保留累计总数。
func (s *Store) rolloverLocked(localNow time.Time) bool {
	// Step 1: 计算当前本地日期键并比对已记录日期。
	today := formatLocalDate(localNow)
	if s.todayDate == today {
		return false
	}
	prev := s.todayDate
	s.todayDate = today

	// Step 2: 首次初始化空日期不算跨天翻转；历史日期变化时清空今日计数器。
	if prev == "" {
		return false
	}
	s.todayTaps = 0
	s.todayVoice = 0
	s.hourly = [24]int{}
	return true
}

// snapshotLocked 在持有 s.mu 时生成当前统计快照副本。
func (s *Store) snapshotLocked() Snapshot {
	return Snapshot{
		TodayDate:      s.todayDate,
		TodayTaps:      s.todayTaps,
		TodayVoice:     s.todayVoice,
		TotalActions:   s.totalAction,
		HourlyActivity: s.hourly,
	}
}

// scheduleSaveLocked 在持有 s.mu 时预约一次防抖落盘定时器。
func (s *Store) scheduleSaveLocked() {
	// Step 1: 无磁盘路径时跳过持久化调度。
	if s.path == "" {
		return
	}
	// Step 2: 复用已有定时器或创建新的防抖回调。
	if s.saveTimer != nil {
		s.saveTimer.Reset(s.debounce)
		return
	}
	s.saveTimer = time.AfterFunc(s.debounce, func() {
		_ = s.Flush()
	})
}

// stopTimerLocked 在持有 s.mu 时停止并清空防抖定时器。
func (s *Store) stopTimerLocked() {
	if s.saveTimer != nil {
		s.saveTimer.Stop()
		s.saveTimer = nil
	}
}

// normalizeTime 将输入时间转换为本地时区，零值时回退到当前系统时间。
func normalizeTime(now time.Time) time.Time {
	if now.IsZero() {
		return time.Now().Local()
	}
	return now.Local()
}

// formatLocalDate 将本地时间格式化为 YYYY-MM-DD 日期键。
func formatLocalDate(localNow time.Time) string {
	return localNow.Format("2006-01-02")
}

// clampNonNegative 将负值计数字段截断为 0。
func clampNonNegative(v int) int {
	if v < 0 {
		return 0
	}
	return v
}

// writeSnapshotAtomic 将统计快照序列化后以 0700 目录与 0600 权限原子落盘。
func writeSnapshotAtomic(path string, snap Snapshot) error {
	// Step 1: 确保目标目录存在并序列化统计结构。
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create stats dir: %w", err)
	}
	payload := persistedStats{
		Version:        currentStatsVersion,
		TodayDate:      snap.TodayDate,
		TodayTaps:      snap.TodayTaps,
		TodayVoice:     snap.TodayVoice,
		TotalActions:   snap.TotalActions,
		HourlyActivity: snap.HourlyActivity,
	}
	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal stats: %w", err)
	}
	data = append(data, '\n')

	// Step 2: 写入同目录临时文件、设置 0600 权限并 fsync 后原子重命名。
	return writeFileAtomic(path, data, 0o600)
}

// writeFileAtomic 通过临时文件写入、同步并原子重命名确保文件不会出现半写入损坏。
func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	// Step 1: 在目标同目录下创建临时文件并注册失败自动清理。
	tmp, err := os.CreateTemp(filepath.Dir(path), ".stats-tmp-*")
	if err != nil {
		return fmt.Errorf("create temp stats file: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	// Step 2: 写入完整内容、收紧文件权限并落盘同步。
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp stats file: %w", err)
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod temp stats file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp stats file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp stats file: %w", err)
	}

	// Step 3: 原子替换目标文件并取消清理标记。
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("rename temp stats file: %w", err)
	}
	cleanup = false
	return nil
}
