package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	CurrentConfigVersion  = 1
	CurrentProfileVersion = 1
	DefaultHookPort       = 17865
	DefaultLongPressMs    = 450
	DefaultPTTDelayMs     = 260
	DefaultPTTMaxHoldSec  = 60
	DefaultDoubaoSourceID = "com.bytedance.inputmethod.doubaoime"
)

// KeySlotMode constants define how a physical key triggers actions.
const (
	KeyModeTapHold    = "tap_hold"
	KeyModePushToTalk = "push_to_talk"
)

// Theme constants define supported UI color themes.
const (
	ThemeSystem = "system"
	ThemeLight  = "light"
	ThemeDark   = "dark"
)

// RoutingMode controls how Vibe Key selects which AI app receives hardware events.
type RoutingMode string

const (
	RoutingAutoFollow RoutingMode = "auto_follow"
	RoutingLocked     RoutingMode = "locked"
)

// ActionSpec describes how a declarative action (in built-in or user-created profiles) executes.
type ActionSpec struct {
	Type     string            `json:"type"` // activate | shortcut | scroll | applescript | cli | http | url | dictation | sequence | smart_confirm | smart_cancel
	Keys     []string          `json:"keys,omitempty"`
	DeltaY   int               `json:"deltaY,omitempty"`
	Script   string            `json:"script,omitempty"`
	Command  string            `json:"command,omitempty"`
	Args     []string          `json:"args,omitempty"`
	Method   string            `json:"method,omitempty"`
	URL      string            `json:"url,omitempty"`
	Headers  map[string]string `json:"headers,omitempty"`
	Body     string            `json:"body,omitempty"`
	TargetID string            `json:"targetId,omitempty"`
	DelayMs  int               `json:"delayMs,omitempty"`
	Steps    []ActionSpec      `json:"steps,omitempty"`
}

// KeySlotConfig binds one physical AU05 key (short press & long press, or push-to-talk) on a layer.
type KeySlotConfig struct {
	Label       string `json:"label"`
	Mode        string `json:"mode,omitempty"` // "tap_hold" | "push_to_talk"
	Short       string `json:"short"`
	Long        string `json:"long,omitempty"`
	ShortTarget string `json:"shortTarget,omitempty"`
	LongTarget  string `json:"longTarget,omitempty"`
}

// KnobConfig binds the AU05 rotary encoder (CW, CCW, Press, LongPress) on a layer.
type KnobConfig struct {
	CW        string `json:"cw"`
	CCW       string `json:"ccw"`
	Press     string `json:"press"`
	LongPress string `json:"longPress"`
}

// LayerConfig defines a complete 3-key + 1-knob mapping layer.
type LayerConfig struct {
	ID          string          `json:"id"`
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Keys        []KeySlotConfig `json:"keys"`
	Knob        KnobConfig      `json:"knob"`
}

// MatchRule identifies a macOS desktop or terminal application for target matching & auto-follow.
type MatchRule struct {
	BundleIDs        []string `json:"bundleIds,omitempty"`
	ProcessNames     []string `json:"processNames,omitempty"`
	RequireProcess   string   `json:"requireProcess,omitempty"`
	WindowTitleRegex string   `json:"windowTitleRegex,omitempty"`
}

// ActivationConfig specifies whether to focus the app before dispatching keystrokes.
type ActivationConfig struct {
	ActivateBeforeAction bool `json:"activateBeforeAction"`
	DelayMs              int  `json:"delayMs,omitempty"`
}

// StatusConfig specifies how a profile detects live agent state.
type StatusConfig struct {
	Source         string            `json:"source,omitempty"` // process | http_hook | http_poll | sqlite
	HookEndpoint   string            `json:"hookEndpoint,omitempty"`
	PollURL        string            `json:"pollUrl,omitempty"`
	SQLitePath     string            `json:"sqlitePath,omitempty"`
	IdleTimeoutSec int               `json:"idleTimeoutSec,omitempty"`
	StatusMap      map[string]string `json:"statusMap,omitempty"`
}

// ProfileSpec is the user-editable JSON profile schema stored under ~/.config/vibe-key-studio/profiles/*.json.
type ProfileSpec struct {
	Version     int                   `json:"version"`
	ID          string                `json:"id"`
	Name        string                `json:"name"`
	Description string                `json:"description,omitempty"`
	Icon        string                `json:"icon,omitempty"`
	AccentColor string                `json:"accentColor,omitempty"`
	Match       MatchRule             `json:"match"`
	Activation  ActivationConfig      `json:"activation"`
	Actions     map[string]ActionSpec `json:"actions"`
	Status      StatusConfig          `json:"status,omitempty"`
	Layers      []LayerConfig         `json:"layers,omitempty"`
}

// DevicePrefs stores AU05 hardware/simulator preferences.
type DevicePrefs struct {
	TransportMode string `json:"transportMode"` // auto | hardware | virtual
	LongPressMs   int    `json:"longPressMs"`
	StandbySec    uint32 `json:"standbySec"`
	SleepSec      uint32 `json:"sleepSec"`
	LEDMode       uint8  `json:"ledMode"`       // 0=working, 1=always_on, 2=always_off
	LEDBrightness uint8  `json:"ledBrightness"` // 0..100
	MicNRLevel    uint8  `json:"micNrLevel"`    // 0..3
}

// PTTConfig configures Push-to-Talk (按住说话) voice input (e.g. Doubao Voice Input via Right Option).
type PTTConfig struct {
	Enabled           bool     `json:"enabled"`
	TriggerKeys       []string `json:"triggerKeys"`       // default: ["right_opt"]
	AutoFocusInput    bool     `json:"autoFocusInput"`    // default: true
	AutoSendOnRelease bool     `json:"autoSendOnRelease"` // default: false
	AutoSendDelayMs   int      `json:"autoSendDelayMs"`   // default: 260
	SwitchInputSource bool     `json:"switchInputSource"` // default: false
	InputSourceID     string   `json:"inputSourceId"`     // default: "com.bytedance.inputmethod.doubaoime"
	MaxHoldSec        int      `json:"maxHoldSec"`        // default: 60
}

// DefaultPTTConfig returns safe defaults tuned for Doubao Voice Input on macOS (Right Option).
func DefaultPTTConfig() PTTConfig {
	return PTTConfig{
		Enabled:           true,
		TriggerKeys:       []string{"right_opt"},
		AutoFocusInput:    true,
		AutoSendOnRelease: false,
		AutoSendDelayMs:   DefaultPTTDelayMs,
		SwitchInputSource: false,
		InputSourceID:     DefaultDoubaoSourceID,
		MaxHoldSec:        DefaultPTTMaxHoldSec,
	}
}

// Normalize fills in missing or out-of-range PTT fields.
func (p *PTTConfig) Normalize() {
	cleanKeys := make([]string, 0, len(p.TriggerKeys))
	for _, k := range p.TriggerKeys {
		if trimmed := strings.TrimSpace(k); trimmed != "" {
			cleanKeys = append(cleanKeys, trimmed)
		}
	}
	if len(cleanKeys) == 0 {
		cleanKeys = []string{"right_opt"}
	}
	p.TriggerKeys = cleanKeys

	if p.AutoSendDelayMs <= 0 {
		p.AutoSendDelayMs = DefaultPTTDelayMs
	} else if p.AutoSendDelayMs > 5000 {
		p.AutoSendDelayMs = 5000
	}

	p.InputSourceID = strings.TrimSpace(p.InputSourceID)
	if p.InputSourceID == "" {
		p.InputSourceID = DefaultDoubaoSourceID
	}

	if p.MaxHoldSec < 5 {
		p.MaxHoldSec = DefaultPTTMaxHoldSec
	} else if p.MaxHoldSec > 300 {
		p.MaxHoldSec = 300
	}
}

// AppConfig is the top-level persisted configuration in config.json.
type AppConfig struct {
	Version             int           `json:"version"`
	Theme               string        `json:"theme"` // "system" | "light" | "dark"
	ReducedMotion       bool          `json:"reducedMotion"`
	ShowHUD             bool          `json:"showHud"`
	OnboardingDismissed bool          `json:"onboardingDismissed"`
	RoutingMode         RoutingMode   `json:"routingMode"`
	LockedTarget        string        `json:"lockedTarget,omitempty"`
	ActiveLayer         int           `json:"activeLayer"`
	HookPort            int           `json:"hookPort"`
	LaunchAtLogin       bool          `json:"launchAtLogin"`
	Device              DevicePrefs   `json:"device"`
	PTT                 PTTConfig     `json:"ptt"`
	Layers              []LayerConfig `json:"layers"`
}

// ConfigBundle is the portable JSON export/import format containing AppConfig and all custom profiles.
type ConfigBundle struct {
	Version    int           `json:"version"`
	ExportedAt string        `json:"exportedAt,omitempty"`
	Config     AppConfig     `json:"config"`
	Profiles   []ProfileSpec `json:"profiles"`
}

// DefaultLayers returns the 3 canonical Vibe Key layers from the architecture spec.
func DefaultLayers() []LayerConfig {
	return []LayerConfig{
		{
			ID:          "active-agent",
			Name:        "活跃 Agent",
			Description: "自动跟随当前或锁定的 AI 编程助手，一键语音、审批确认、打断与滚动",
			Keys: []KeySlotConfig{
				{Label: "按住说话 (豆包)", Mode: KeyModePushToTalk, Short: "voice_toggle", Long: "dictation"},
				{Label: "确认 / 发送", Short: "smart_confirm", Long: "focus"},
				{Label: "取消 / 新建", Short: "smart_cancel", Long: "new_chat"},
			},
			Knob: KnobConfig{
				CW:        "scroll_down",
				CCW:       "scroll_up",
				Press:     "focus",
				LongPress: "next_layer",
			},
		},
		{
			ID:          "app-switcher",
			Name:        "应用与会话切换",
			Description: "快速切换或锁定 Antigravity / Codex 等 AI 目标，旋转切换目标或会话",
			Keys: []KeySlotConfig{
				{Label: "Antigravity", Short: "focus", ShortTarget: "antigravity", Long: "lock_target", LongTarget: "antigravity"},
				{Label: "Codex", Short: "focus", ShortTarget: "codex", Long: "lock_target", LongTarget: "codex"},
				{Label: "快捷切换", Short: "quick_switcher", Long: "toggle_follow_mode"},
			},
			Knob: KnobConfig{
				CW:        "cycle_target",
				CCW:       "prev_target",
				Press:     "smart_confirm",
				LongPress: "next_layer",
			},
		},
		{
			ID:          "workspace",
			Name:        "工作区效率",
			Description: "控制侧边栏、终端、命令面板与 Diff 视图",
			Keys: []KeySlotConfig{
				{Label: "侧边栏", Short: "toggle_sidebar", Long: "toggle_diff"},
				{Label: "终端", Short: "toggle_terminal", Long: "toggle_mode"},
				{Label: "命令面板", Short: "command_palette", Long: "new_chat"},
			},
			Knob: KnobConfig{
				CW:        "scroll_down",
				CCW:       "scroll_up",
				Press:     "focus",
				LongPress: "next_layer",
			},
		},
	}
}

// DefaultConfig returns a complete AppConfig populated with safe defaults.
func DefaultConfig() *AppConfig {
	return &AppConfig{
		Version:             CurrentConfigVersion,
		Theme:               ThemeSystem,
		ReducedMotion:       false,
		ShowHUD:             true,
		OnboardingDismissed: false,
		RoutingMode:         RoutingAutoFollow,
		LockedTarget:  "antigravity",
		ActiveLayer:   0,
		HookPort:      DefaultHookPort,
		LaunchAtLogin: false,
		Device: DevicePrefs{
			TransportMode: "auto",
			LongPressMs:   DefaultLongPressMs,
			StandbySec:    300,
			SleepSec:      3600,
			LEDMode:       0,
			LEDBrightness: 80,
			MicNRLevel:    1,
		},
		PTT:    DefaultPTTConfig(),
		Layers: DefaultLayers(),
	}
}

// Normalize fills in missing defaults and clamps invalid values in place.
func (c *AppConfig) Normalize() {
	if c.Version <= 0 {
		c.Version = CurrentConfigVersion
	}
	c.Theme = NormalizeTheme(c.Theme)
	if c.RoutingMode != RoutingAutoFollow && c.RoutingMode != RoutingLocked {
		c.RoutingMode = RoutingAutoFollow
	}
	if c.HookPort <= 0 || c.HookPort > 65535 {
		c.HookPort = DefaultHookPort
	}
	if c.Device.TransportMode != "auto" && c.Device.TransportMode != "hardware" && c.Device.TransportMode != "virtual" {
		c.Device.TransportMode = "auto"
	}
	if c.Device.LongPressMs < 150 || c.Device.LongPressMs > 3000 {
		c.Device.LongPressMs = DefaultLongPressMs
	}
	if c.Device.LEDBrightness > 100 {
		c.Device.LEDBrightness = 100
	}
	c.PTT.Normalize()
	if len(c.Layers) == 0 {
		c.Layers = DefaultLayers()
	}
	for i := range c.Layers {
		for len(c.Layers[i].Keys) < 3 {
			c.Layers[i].Keys = append(c.Layers[i].Keys, KeySlotConfig{
				Label: fmt.Sprintf("Key %d", len(c.Layers[i].Keys)+1),
				Short: "focus",
			})
		}
		for k := range c.Layers[i].Keys {
			mode := strings.TrimSpace(c.Layers[i].Keys[k].Mode)
			if mode != "" && mode != KeyModeTapHold && mode != KeyModePushToTalk {
				c.Layers[i].Keys[k].Mode = KeyModeTapHold
			}
		}
	}
	if c.ActiveLayer < 0 || c.ActiveLayer >= len(c.Layers) {
		c.ActiveLayer = 0
	}
}

// NormalizeTheme clamps unknown or empty theme values to "system".
func NormalizeTheme(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case ThemeLight:
		return ThemeLight
	case ThemeDark:
		return ThemeDark
	default:
		return ThemeSystem
	}
}

// Clone returns a deep copy of AppConfig.
func (c *AppConfig) Clone() *AppConfig {
	if c == nil {
		return DefaultConfig()
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return DefaultConfig()
	}
	var out AppConfig
	if err := json.Unmarshal(raw, &out); err != nil {
		return DefaultConfig()
	}
	return &out
}

var validProfileIDRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// NormalizeProfileID turns an arbitrary label or ID into a filesystem-safe slug.
func NormalizeProfileID(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	var b strings.Builder
	prevDash := false
	for _, r := range s {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_':
			b.WriteRune(r)
			prevDash = false
		case r == '-' || r == ' ' || r == '.' || r == '/':
			if b.Len() > 0 && !prevDash {
				b.WriteByte('-')
				prevDash = true
			}
		}
	}
	out := strings.Trim(b.String(), "-")
	if len(out) > 64 {
		out = out[:64]
	}
	return out
}

// ValidateProfile validates and normalizes a custom ProfileSpec.
func ValidateProfile(p *ProfileSpec) error {
	if p == nil {
		return errors.New("profile is nil")
	}
	p.Name = strings.TrimSpace(p.Name)
	if p.Name == "" {
		return errors.New("profile name is required")
	}
	p.ID = strings.TrimSpace(strings.ToLower(p.ID))
	if p.ID == "" {
		p.ID = NormalizeProfileID(p.Name)
	}
	if !validProfileIDRe.MatchString(p.ID) {
		return fmt.Errorf("invalid profile id %q: must match %s", p.ID, validProfileIDRe.String())
	}
	if p.Version <= 0 {
		p.Version = CurrentProfileVersion
	}
	if p.Icon == "" {
		p.Icon = "sparkles"
	}
	if p.AccentColor == "" {
		p.AccentColor = "#6366F1"
	}
	if p.Actions == nil {
		p.Actions = map[string]ActionSpec{}
	}
	if _, hasFocus := p.Actions["focus"]; !hasFocus {
		p.Actions["focus"] = ActionSpec{Type: "activate"}
	}
	if p.Activation.DelayMs < 0 {
		p.Activation.DelayMs = 0
	}
	if p.Status.Source == "" {
		p.Status.Source = "process"
	}
	if p.Status.HookEndpoint == "" {
		p.Status.HookEndpoint = "/v1/hook/" + p.ID
	}
	if p.Status.IdleTimeoutSec <= 0 {
		p.Status.IdleTimeoutSec = 300
	}
	return nil
}

// DefaultBaseDir returns ~/.config/vibe-key-studio.
func DefaultBaseDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve user home dir: %w", err)
	}
	return filepath.Join(home, ".config", "vibe-key-studio"), nil
}

// Store persists AppConfig and custom ProfileSpec files on disk.
type Store struct {
	mu      sync.Mutex
	baseDir string
}

// NewStore creates a Store rooted at baseDir (or DefaultBaseDir if empty).
func NewStore(baseDir string) (*Store, error) {
	if strings.TrimSpace(baseDir) == "" {
		var err error
		baseDir, err = DefaultBaseDir()
		if err != nil {
			return nil, err
		}
	}
	return &Store{baseDir: baseDir}, nil
}

// BaseDir returns the root directory of the store.
func (s *Store) BaseDir() string {
	return s.baseDir
}

// ConfigPath returns the path to config.json.
func (s *Store) ConfigPath() string {
	return filepath.Join(s.baseDir, "config.json")
}

// ProfilesDir returns the path to the custom profiles directory.
func (s *Store) ProfilesDir() string {
	return filepath.Join(s.baseDir, "profiles")
}

// Load reads config.json, returning DefaultConfig if the file does not exist yet.
func (s *Store) Load() (*AppConfig, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	data, err := os.ReadFile(s.ConfigPath())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return DefaultConfig(), nil
		}
		return nil, fmt.Errorf("read config: %w", err)
	}
	cfg := DefaultConfig()
	if err := json.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("parse config %s: %w", s.ConfigPath(), err)
	}
	// Backfill DefaultPTTConfig when loading legacy config files with empty triggerKeys.
	if len(cfg.PTT.TriggerKeys) == 0 {
		cfg.PTT = DefaultPTTConfig()
	}
	cfg.Normalize()
	return cfg, nil
}

// Save atomically persists cfg to config.json.
func (s *Store) Save(cfg *AppConfig) error {
	if cfg == nil {
		return errors.New("config is nil")
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	copyCfg := cfg.Clone()
	copyCfg.Normalize()

	if err := os.MkdirAll(s.baseDir, 0o755); err != nil {
		return fmt.Errorf("create config dir: %w", err)
	}
	data, err := json.MarshalIndent(copyCfg, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal config: %w", err)
	}
	data = append(data, '\n')
	return writeFileAtomic(s.ConfigPath(), data, 0o644)
}

// ListProfiles loads all valid custom profiles from profiles/*.json sorted by ID.
func (s *Store) ListProfiles() ([]ProfileSpec, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	entries, err := os.ReadDir(s.ProfilesDir())
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return []ProfileSpec{}, nil
		}
		return nil, fmt.Errorf("read profiles dir: %w", err)
	}

	profiles := make([]ProfileSpec, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		fullPath := filepath.Join(s.ProfilesDir(), entry.Name())
		data, err := os.ReadFile(fullPath)
		if err != nil {
			return nil, fmt.Errorf("read profile %s: %w", entry.Name(), err)
		}
		var p ProfileSpec
		if err := json.Unmarshal(data, &p); err != nil {
			return nil, fmt.Errorf("parse profile %s: %w", entry.Name(), err)
		}
		if err := ValidateProfile(&p); err != nil {
			return nil, fmt.Errorf("invalid profile %s: %w", entry.Name(), err)
		}
		profiles = append(profiles, p)
	}
	sort.Slice(profiles, func(i, j int) bool {
		return profiles[i].ID < profiles[j].ID
	})
	return profiles, nil
}

// GetProfile loads a single custom profile by ID.
func (s *Store) GetProfile(id string) (*ProfileSpec, error) {
	id = strings.TrimSpace(strings.ToLower(id))
	if !validProfileIDRe.MatchString(id) {
		return nil, fmt.Errorf("invalid profile id %q", id)
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	fullPath := filepath.Join(s.ProfilesDir(), id+".json")
	data, err := os.ReadFile(fullPath)
	if err != nil {
		return nil, err
	}
	var p ProfileSpec
	if err := json.Unmarshal(data, &p); err != nil {
		return nil, fmt.Errorf("parse profile %s: %w", id, err)
	}
	if err := ValidateProfile(&p); err != nil {
		return nil, err
	}
	return &p, nil
}

// SaveProfile validates and atomically persists a custom profile.
func (s *Store) SaveProfile(p ProfileSpec) (ProfileSpec, error) {
	if err := ValidateProfile(&p); err != nil {
		return ProfileSpec{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := os.MkdirAll(s.ProfilesDir(), 0o755); err != nil {
		return ProfileSpec{}, fmt.Errorf("create profiles dir: %w", err)
	}
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return ProfileSpec{}, fmt.Errorf("marshal profile %s: %w", p.ID, err)
	}
	data = append(data, '\n')
	fullPath := filepath.Join(s.ProfilesDir(), p.ID+".json")
	if err := writeFileAtomic(fullPath, data, 0o644); err != nil {
		return ProfileSpec{}, err
	}
	return p, nil
}

// DeleteProfile removes a custom profile JSON file by ID.
func (s *Store) DeleteProfile(id string) error {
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

// ExportBundle serializes the full AppConfig and all custom ProfileSpecs into portable JSON.
func (s *Store) ExportBundle() ([]byte, error) {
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

// ImportBundle validates a portable JSON ConfigBundle before atomically persisting AppConfig
// and custom ProfileSpecs. On any validation error, existing on-disk files remain untouched.
func (s *Store) ImportBundle(data []byte) (AppConfig, error) {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" {
		return AppConfig{}, errors.New("import bundle is empty")
	}

	// Pre-populate defaults so omitted optional fields (like showHud or ptt) backfill cleanly.
	bundle := ConfigBundle{
		Config: *DefaultConfig(),
	}
	if err := json.Unmarshal([]byte(trimmed), &bundle); err != nil {
		return AppConfig{}, fmt.Errorf("parse config bundle: %w", err)
	}
	if bundle.Version < 1 || bundle.Version > CurrentConfigVersion {
		return AppConfig{}, fmt.Errorf("unsupported bundle version %d", bundle.Version)
	}
	if len(bundle.Config.PTT.TriggerKeys) == 0 {
		bundle.Config.PTT = DefaultPTTConfig()
	}
	bundle.Config.Normalize()

	// Validate every custom profile strictly before writing anything to disk.
	seenIDs := make(map[string]struct{}, len(bundle.Profiles))
	validated := make([]ProfileSpec, 0, len(bundle.Profiles))
	for i := range bundle.Profiles {
		p := bundle.Profiles[i]
		if err := ValidateProfile(&p); err != nil {
			return AppConfig{}, fmt.Errorf("invalid profile[%d]: %w", i, err)
		}
		if _, dup := seenIDs[p.ID]; dup {
			return AppConfig{}, fmt.Errorf("duplicate profile id %q in bundle", p.ID)
		}
		seenIDs[p.ID] = struct{}{}
		validated = append(validated, p)
	}

	// All validation passed — persist config and profiles atomically under lock.
	s.mu.Lock()
	defer s.mu.Unlock()

	if err := os.MkdirAll(s.baseDir, 0o755); err != nil {
		return AppConfig{}, fmt.Errorf("create config dir: %w", err)
	}
	cfgBytes, err := json.MarshalIndent(&bundle.Config, "", "  ")
	if err != nil {
		return AppConfig{}, fmt.Errorf("marshal imported config: %w", err)
	}
	cfgBytes = append(cfgBytes, '\n')
	if err := writeFileAtomic(s.ConfigPath(), cfgBytes, 0o644); err != nil {
		return AppConfig{}, err
	}

	if bundle.Profiles != nil {
		if err := os.MkdirAll(s.ProfilesDir(), 0o755); err != nil {
			return AppConfig{}, fmt.Errorf("create profiles dir: %w", err)
		}
		for _, p := range validated {
			pBytes, err := json.MarshalIndent(p, "", "  ")
			if err != nil {
				return AppConfig{}, fmt.Errorf("marshal imported profile %s: %w", p.ID, err)
			}
			pBytes = append(pBytes, '\n')
			if err := writeFileAtomic(filepath.Join(s.ProfilesDir(), p.ID+".json"), pBytes, 0o644); err != nil {
				return AppConfig{}, err
			}
		}
		// Remove stale custom profiles not present in the imported snapshot.
		if entries, err := os.ReadDir(s.ProfilesDir()); err == nil {
			for _, entry := range entries {
				if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
					continue
				}
				existingID := strings.TrimSuffix(entry.Name(), ".json")
				if _, keep := seenIDs[existingID]; !keep {
					_ = os.Remove(filepath.Join(s.ProfilesDir(), entry.Name()))
				}
			}
		}
	}

	return bundle.Config, nil
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".tmp-*")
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
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp file: %w", err)
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp file: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("rename temp file: %w", err)
	}
	cleanup = false
	return nil
}
