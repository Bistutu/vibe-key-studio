package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// DefaultBaseDir 返回默认配置根目录 ~/.config/keymote。
func DefaultBaseDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve user home dir: %w", err)
	}
	return filepath.Join(home, ".config", "keymote"), nil
}

// legacyBaseDir 返回旧版 Vibe Key Studio 默认配置目录 ~/.config/vibe-key-studio，用于无损平滑迁移。
func legacyBaseDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "vibe-key-studio"), nil
}

// Store 负责将 AppConfig 与自定义 ProfileSpec 文件原子持久化到磁盘。
type Store struct {
	mu      sync.Mutex
	baseDir string
}

// NewStore 创建基于 baseDir 的配置存储实例；若为空则使用默认配置目录并在首次启动时无损迁移旧配置。
func NewStore(baseDir string) (*Store, error) {
	// Step 1: 解析默认或自定义存储根目录。
	useDefault := strings.TrimSpace(baseDir) == ""
	if useDefault {
		var err error
		baseDir, err = DefaultBaseDir()
		if err != nil {
			return nil, err
		}
		// Step 2: 若首次切换到 ~/.config/keymote，无损复制旧目录中的配置、统计与自定义档案。
		if legacyDir, lerr := legacyBaseDir(); lerr == nil {
			migrateLegacyConfigIfNeeded(baseDir, legacyDir)
		}
	}
	return &Store{baseDir: baseDir}, nil
}

// migrateLegacyConfigIfNeeded 在目标尚无 config.json 时无损拷贝旧版配置、统计及自定义档案。
func migrateLegacyConfigIfNeeded(dstDir, legacyDir string) {
	// Step 1: 若新目录已初始化或旧目录不存在则跳过，避免覆盖新配置。
	if _, err := os.Stat(filepath.Join(dstDir, "config.json")); err == nil {
		return
	}
	info, err := os.Stat(legacyDir)
	if err != nil || !info.IsDir() {
		return
	}

	// Step 2: 创建新目录并无损复制 config.json、usage_stats.json 与 profiles/*.json。
	if err := os.MkdirAll(dstDir, 0o700); err != nil {
		log.Printf("config: create migrated keymote dir %s: %v", dstDir, err)
		return
	}
	copyLegacyFileIfMissing(filepath.Join(legacyDir, "config.json"), filepath.Join(dstDir, "config.json"))
	copyLegacyFileIfMissing(filepath.Join(legacyDir, "usage_stats.json"), filepath.Join(dstDir, "usage_stats.json"))
	copyLegacyProfilesDir(filepath.Join(legacyDir, "profiles"), filepath.Join(dstDir, "profiles"))
}

// copyLegacyFileIfMissing 当目标文件不存在时以 0600 权限原子复制单个旧配置文件。
func copyLegacyFileIfMissing(srcPath, dstPath string) {
	// Step 1: 目标已存在或源文件不存在时跳过。
	if _, err := os.Stat(dstPath); err == nil {
		return
	}
	data, err := os.ReadFile(srcPath)
	if err != nil {
		return
	}
	// Step 2: 原子落盘到目标路径，保留源文件完整不变。
	if err := writeFileAtomic(dstPath, data, 0o600); err != nil {
		log.Printf("config: migrate file %s -> %s: %v", srcPath, dstPath, err)
	}
}

// copyLegacyProfilesDir 无损复制旧版 profiles/*.json 自定义应用档案到新目录。
func copyLegacyProfilesDir(srcDir, dstDir string) {
	// Step 1: 读取旧 profiles 目录，不存在则直接返回。
	entries, err := os.ReadDir(srcDir)
	if err != nil {
		return
	}
	if err := os.MkdirAll(dstDir, 0o700); err != nil {
		log.Printf("config: create migrated profiles dir %s: %v", dstDir, err)
		return
	}
	// Step 2: 逐个复制 *.json 档案（不覆盖已存在的同名文件）。
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		copyLegacyFileIfMissing(filepath.Join(srcDir, entry.Name()), filepath.Join(dstDir, entry.Name()))
	}
}

// BaseDir 返回配置存储根目录路径。
func (s *Store) BaseDir() string {
	return s.baseDir
}

// ConfigPath 返回主配置文件 config.json 的完整路径。
func (s *Store) ConfigPath() string {
	return filepath.Join(s.baseDir, "config.json")
}

// ProfilesDir 返回自定义应用配置目录 profiles 的完整路径。
func (s *Store) ProfilesDir() string {
	return filepath.Join(s.baseDir, "profiles")
}

// Load 读取并规范化 config.json；若文件尚未创建则返回默认配置。
func (s *Store) Load() (*AppConfig, error) {
	// Step 1: 锁内读取配置文件，不存在时回退至默认配置。
	s.mu.Lock()
	defer s.mu.Unlock()

	data, err := os.ReadFile(s.ConfigPath())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return DefaultConfig(), nil
		}
		return nil, fmt.Errorf("read config: %w", err)
	}

	// Step 2: 在默认值基底上反序列化（清空预置 Layers 防止 json.Unmarshal 复用旧元素泄漏默认字段），再执行规范化。
	cfg := DefaultConfig()
	cfg.Layers = nil
	if err := json.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("parse config %s: %w", s.ConfigPath(), err)
	}
	cfg.Normalize()
	return cfg, nil
}

// Save 以 0700 目录与 0600 文件权限将 cfg 原子写入 config.json。
func (s *Store) Save(cfg *AppConfig) error {
	// Step 1: 校验非空并在锁内深拷贝与规范化配置。
	if cfg == nil {
		return errors.New("config is nil")
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	copyCfg := cfg.Clone()
	copyCfg.Normalize()

	// Step 2: 确保目录存在并将格式化 JSON 原子落盘。
	if err := os.MkdirAll(s.baseDir, 0o700); err != nil {
		return fmt.Errorf("create config dir: %w", err)
	}
	data, err := json.MarshalIndent(copyCfg, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}
	data = append(data, '\n')
	return writeFileAtomic(s.ConfigPath(), data, 0o600)
}

// ListProfiles 加载 profiles/*.json 下全部合法自定义配置并按 ID 排序，损坏文件自动隔离跳过。
func (s *Store) ListProfiles() ([]ProfileSpec, error) {
	// Step 1: 读取自定义配置目录，目录不存在时返回空切片。
	s.mu.Lock()
	defer s.mu.Unlock()

	entries, err := os.ReadDir(s.ProfilesDir())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []ProfileSpec{}, nil
		}
		return nil, fmt.Errorf("read profiles dir: %w", err)
	}

	// Step 2: 逐一解析与校验 JSON 文件并按 ID 升序排列返回。
	profiles := make([]ProfileSpec, 0, len(entries))
	for _, entry := range entries {
		if p, ok := s.loadProfileEntry(entry); ok {
			profiles = append(profiles, p)
		}
	}
	sort.Slice(profiles, func(i, j int) bool {
		return profiles[i].ID < profiles[j].ID
	})
	return profiles, nil
}

// loadProfileEntry 读取并校验单个自定义配置目录项，异常时记录日志并跳过。
func (s *Store) loadProfileEntry(entry os.DirEntry) (ProfileSpec, bool) {
	// Step 1: 过滤目录与非 JSON 文件并读取内容。
	if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
		return ProfileSpec{}, false
	}
	fullPath := filepath.Join(s.ProfilesDir(), entry.Name())
	data, err := os.ReadFile(fullPath)
	if err != nil {
		log.Printf("config: skipping unreadable profile %s: %v", entry.Name(), err)
		return ProfileSpec{}, false
	}

	// Step 2: 反序列化、执行安全校验并核对文件名与 ID 一致性。
	var p ProfileSpec
	if err := json.Unmarshal(data, &p); err != nil {
		log.Printf("config: skipping corrupt profile %s: %v", entry.Name(), err)
		return ProfileSpec{}, false
	}
	if err := ValidateProfile(&p); err != nil {
		log.Printf("config: skipping invalid profile %s: %v", entry.Name(), err)
		return ProfileSpec{}, false
	}
	if entry.Name() != p.ID+".json" {
		log.Printf("config: skipping profile %s: filename does not match profile id %q", entry.Name(), p.ID)
		return ProfileSpec{}, false
	}
	return p, true
}

// GetProfile 按 ID 读取并校验单个自定义应用配置。
func (s *Store) GetProfile(id string) (*ProfileSpec, error) {
	// Step 1: 校验 ID 语法并在锁内读取对应 JSON 文件。
	id = strings.TrimSpace(strings.ToLower(id))
	if !validProfileIDRe.MatchString(id) {
		return nil, fmt.Errorf("invalid profile id %q", id)
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	data, err := os.ReadFile(filepath.Join(s.ProfilesDir(), id+".json"))
	if err != nil {
		return nil, err
	}

	// Step 2: 解析配置、执行校验并核验内部 ID 与文件名匹配。
	var p ProfileSpec
	if err := json.Unmarshal(data, &p); err != nil {
		return nil, fmt.Errorf("parse profile %s: %w", id, err)
	}
	if err := ValidateProfile(&p); err != nil {
		return nil, err
	}
	if p.ID != id {
		return nil, fmt.Errorf("profile file %s.json contains mismatched id %q", id, p.ID)
	}
	return &p, nil
}

// SaveProfile 校验并以仅属主可读写权限原子保存单个自定义应用配置。
func (s *Store) SaveProfile(p ProfileSpec) (ProfileSpec, error) {
	// Step 1: 先行校验与规范化配置结构。
	if err := ValidateProfile(&p); err != nil {
		return ProfileSpec{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	// Step 2: 创建目录并原子写入序列化后的配置文件。
	if err := os.MkdirAll(s.ProfilesDir(), 0o700); err != nil {
		return ProfileSpec{}, fmt.Errorf("create profiles dir: %w", err)
	}
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return ProfileSpec{}, fmt.Errorf("marshal profile %s: %w", p.ID, err)
	}
	data = append(data, '\n')
	fullPath := filepath.Join(s.ProfilesDir(), p.ID+".json")
	if err := writeFileAtomic(fullPath, data, 0o600); err != nil {
		return ProfileSpec{}, err
	}
	return p, nil
}

// DeleteProfile 按 ID 删除对应的自定义应用配置文件。
func (s *Store) DeleteProfile(id string) error {
	// Step 1: 校验配置 ID 格式并在锁内删除目标文件。
	id = strings.TrimSpace(strings.ToLower(id))
	if !validProfileIDRe.MatchString(id) {
		return fmt.Errorf("invalid profile id %q", id)
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	fullPath := filepath.Join(s.ProfilesDir(), id+".json")
	err := os.Remove(fullPath)
	if errors.Is(err, os.ErrNotExist) {
		return os.ErrNotExist
	}
	return err
}

// ExportBundle 将完整 AppConfig 与全部自定义 ProfileSpec 导出为可移植 JSON 字节流。
func (s *Store) ExportBundle() ([]byte, error) {
	// Step 1: 读取当前主配置与全部有效自定义应用列表。
	cfg, err := s.Load()
	if err != nil {
		return nil, fmt.Errorf("load config for export: %w", err)
	}
	profiles, err := s.ListProfiles()
	if err != nil {
		return nil, fmt.Errorf("list profiles for export: %w", err)
	}
	if profiles == nil {
		profiles = []ProfileSpec{}
	}

	// Step 2: 打包导出结构体并序列化为格式化 JSON。
	bundle := ConfigBundle{
		Version:    CurrentConfigVersion,
		ExportedAt: time.Now().UTC().Format(time.RFC3339),
		Config:     *cfg,
		Profiles:   profiles,
	}
	data, err := json.MarshalIndent(bundle, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("marshal config bundle: %w", err)
	}
	return append(data, '\n'), nil
}

// ImportBundle 以默认严格安全策略（禁止不安全脚本动作与非回环 HTTP）导入配置包。
func (s *Store) ImportBundle(data []byte) (AppConfig, error) {
	return s.ImportBundleWithOptions(data, ImportBundleOptions{
		AllowUnsafeActions: false,
		AllowExternalHTTP:  false,
	})
}

// ImportBundleWithOptions 在完整校验配置包后原子持久化主配置与自定义应用（校验失败不改磁盘）。
func (s *Store) ImportBundleWithOptions(data []byte, opts ImportBundleOptions) (AppConfig, error) {
	// Step 1: 解析并严格校验配置包及全部内含自定义应用，失败前绝不触碰磁盘。
	bundle, validated, seenIDs, err := parseAndValidateBundle(data, opts)
	if err != nil {
		return AppConfig{}, err
	}

	// Step 2: 锁内原子落盘主配置与自定义应用，并清理旧快照残留文件。
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.persistImportedBundleLocked(&bundle, validated, seenIDs); err != nil {
		return AppConfig{}, err
	}
	return bundle.Config, nil
}

// parseAndValidateBundle 反序列化并校验导入配置包的版本、PTT 触发键及所有自定义应用。
func parseAndValidateBundle(data []byte, opts ImportBundleOptions) (ConfigBundle, []ProfileSpec, map[string]struct{}, error) {
	// Step 1: 在默认配置基底上反序列化配置包并校验版本与 PTT 键位。
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" {
		return ConfigBundle{}, nil, nil, errors.New("import bundle is empty")
	}
	bundle := ConfigBundle{Config: *DefaultConfig()}
	bundle.Config.Layers = nil
	if err := json.Unmarshal([]byte(trimmed), &bundle); err != nil {
		return ConfigBundle{}, nil, nil, fmt.Errorf("parse config bundle: %w", err)
	}
	if bundle.Version < 1 || bundle.Version > CurrentConfigVersion {
		return ConfigBundle{}, nil, nil, fmt.Errorf("unsupported bundle version %d", bundle.Version)
	}
	if err := ValidateTriggerKeys(bundle.Config.PTT.TriggerKeys); err != nil {
		return ConfigBundle{}, nil, nil, fmt.Errorf("invalid ptt config: %w", err)
	}
	bundle.Config.Normalize()

	// Step 2: 逐一校验自定义应用安全规则并拦截重复 ID。
	profOpts := ProfileValidationOptions{
		AllowUnsafeActions: opts.AllowUnsafeActions,
		AllowExternalHTTP:  opts.AllowExternalHTTP,
	}
	seenIDs := make(map[string]struct{}, len(bundle.Profiles))
	validated := make([]ProfileSpec, 0, len(bundle.Profiles))
	for i := range bundle.Profiles {
		p := bundle.Profiles[i]
		if err := ValidateProfileWithOptions(&p, profOpts); err != nil {
			return ConfigBundle{}, nil, nil, fmt.Errorf("invalid profile[%d]: %w", i, err)
		}
		if _, dup := seenIDs[p.ID]; dup {
			return ConfigBundle{}, nil, nil, fmt.Errorf("duplicate profile id %q in bundle", p.ID)
		}
		seenIDs[p.ID] = struct{}{}
		validated = append(validated, p)
	}
	return bundle, validated, seenIDs, nil
}

// persistImportedBundleLocked 在持有 s.mu 时将校验通过的配置与自定义应用原子落盘。
func (s *Store) persistImportedBundleLocked(bundle *ConfigBundle, validated []ProfileSpec, seenIDs map[string]struct{}) error {
	// Step 1: 写入主配置文件 config.json。
	if err := os.MkdirAll(s.baseDir, 0o700); err != nil {
		return fmt.Errorf("create config dir: %w", err)
	}
	cfgBytes, err := json.MarshalIndent(&bundle.Config, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal imported config: %w", err)
	}
	if err := writeFileAtomic(s.ConfigPath(), append(cfgBytes, '\n'), 0o600); err != nil {
		return err
	}

	// Step 2: 若导入包包含 profiles 字段则同步写入新配置并移除旧残留文件。
	if bundle.Profiles == nil {
		return nil
	}
	if err := os.MkdirAll(s.ProfilesDir(), 0o700); err != nil {
		return fmt.Errorf("create profiles dir: %w", err)
	}
	for _, p := range validated {
		pBytes, err := json.MarshalIndent(p, "", "  ")
		if err != nil {
			return fmt.Errorf("marshal imported profile %s: %w", p.ID, err)
		}
		if err := writeFileAtomic(filepath.Join(s.ProfilesDir(), p.ID+".json"), append(pBytes, '\n'), 0o600); err != nil {
			return err
		}
	}
	s.pruneStaleProfilesLocked(seenIDs)
	return nil
}

// pruneStaleProfilesLocked 清理不在本次导入集合中的旧自定义应用配置文件。
func (s *Store) pruneStaleProfilesLocked(keepIDs map[string]struct{}) {
	// Step 1: 扫描 profiles 目录并删除未出现在保留集合中的 JSON 文件。
	entries, err := os.ReadDir(s.ProfilesDir())
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		existingID := strings.TrimSuffix(entry.Name(), ".json")
		if _, keep := keepIDs[existingID]; !keep {
			_ = os.Remove(filepath.Join(s.ProfilesDir(), entry.Name()))
		}
	}
}

// writeFileAtomic 通过同目录临时文件写入、fsync 并原子重命名防止配置文件损坏。
func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	// Step 1: 创建临时文件并注册失败自动清理。
	tmp, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	// Step 2: 写入完整内容、收紧文件权限并同步至磁盘。
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp file: %w", err)
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod temp file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp file: %w", err)
	}

	// Step 3: 原子替换目标路径并取消清理标记。
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("rename temp file: %w", err)
	}
	cleanup = false
	return nil
}
