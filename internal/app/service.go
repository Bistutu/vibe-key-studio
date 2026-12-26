package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"keymote/internal/au05"
	"keymote/internal/config"
	"keymote/internal/engine"
	"keymote/internal/macos"
	"keymote/internal/stats"
	"keymote/internal/targets"
)

// StudioService 聚合配置存储、统计存储、macOS 自动化、目标路由、Hook 服务、动作引擎与 AU05 驱动，
// 为 MyGo 绑定与本地回环 HTTP/SSE 桥接提供并发安全的统一 RPC 入口。
type StudioService struct {
	lifecycleMu sync.Mutex
	mu          sync.RWMutex
	broadcastMu sync.Mutex

	version        string
	emitMyGoEvents bool
	disablePolling bool

	store         *config.Store
	usageStats    *stats.Store
	cfg           *config.AppConfig
	exec          macos.Executor
	targetMgr     *targets.TargetManager
	hookSrv       *targets.HookServer
	hookInstaller *targets.HookInstaller
	actionEngine  *engine.ActionEngine
	au05Mgr       *au05.Manager

	hookRunning       bool
	started           bool
	closed            bool
	lastHookEventAt   map[string]time.Time
	activitiesCleared time.Time
	lastHWFailHUDAt   time.Time
	lastHWFailAt      time.Time
	hwFailStreak      int
	hwFailNowFn       func() time.Time

	cachedHooks         []targets.HookTargetStatus
	cachedHooksAt       time.Time
	cachedCustomPresets []config.KeymapPreset
	customPresetsLoaded bool

	unsubs            []func()
	nextSubID         int
	stateSubs         map[int]func(StudioState)
	rawSubs           map[int]func([]byte)
	onTraySync        func(StudioState)
	onTraySummary     func(TraySummary)
	onThemeSync       func(string)
	onWindowStyleSync func(string)
	onHideDockSync    func(bool)
	onHUDFeedback     func(title, body string)
	revision          uint64
	stateRev          atomic.Uint64
	windowVisible     atomic.Bool
	lastPermAX        atomic.Bool
	lastPermIM        atomic.Bool
	lastBroadcastRev  uint64
	lastTrayRev       uint64
	hasBroadcast      bool
	hasDevKey         bool
	lastDevKey        deviceVisibleKey

	workerCancel   context.CancelFunc
	workerWG       sync.WaitGroup
	broadcastSigCh chan struct{}
	inputCh        chan au05.InputEvent
	ledMu          sync.Mutex
	pendingLED     au05.LEDMode
	hasPendingLED  bool
	ledSigCh       chan struct{}
}

// NewStudioService 构造并装配完整的 StudioService 实例（需调用 StartService 启动后台服务与硬件连接）。
func NewStudioService(opts ServiceOptions) (*StudioService, error) {
	// Step 1: 解析配置目录、加载并规范化配置及持久化统计存储。
	store, cfg, err := initConfigStore(opts)
	if err != nil {
		return nil, err
	}
	usageStore := stats.NewStore(filepath.Join(store.BaseDir(), "usage_stats.json"))

	// Step 2: 初始化 macOS 执行器、目标管理器、动作引擎与 AU05 设备管理器。
	exec := resolveMacOSExecutor(opts)
	targetMgr, err := initTargetManager(store, exec, cfg, opts)
	if err != nil {
		return nil, err
	}
	actionEngine := engine.NewActionEngine(cfg, store, targetMgr, exec)
	au05Mgr := initAU05Manager(cfg, opts)

	// Step 3: 组装服务实例、Hook 服务与唯一配置持久化器，并绑定初始订阅。
	svc := buildStudioServiceInstance(opts, store, usageStore, cfg, exec, targetMgr, actionEngine, au05Mgr)
	if err := initHookInfrastructure(svc, cfg, opts); err != nil {
		return nil, err
	}
	svc.bindConfigPersister()
	svc.registerSubscriptions()
	return svc, nil
}

// initConfigStore 解析配置目录并加载规范化后的 AppConfig。
func initConfigStore(opts ServiceOptions) (*config.Store, *config.AppConfig, error) {
	// Step 1: 优先使用参数目录，否则回退读取 VIBE_KEY_CONFIG_DIR 环境变量。
	configDir := opts.ConfigDir
	if configDir == "" {
		configDir = strings.TrimSpace(os.Getenv("VIBE_KEY_CONFIG_DIR"))
	}
	store, err := config.NewStore(configDir)
	if err != nil {
		return nil, nil, fmt.Errorf("init config store: %w", err)
	}

	// Step 2: 从磁盘加载配置并执行字段默认值与范围规范化。
	cfg, err := store.Load()
	if err != nil {
		return nil, nil, fmt.Errorf("load config: %w", err)
	}
	cfg.Normalize()
	return store, cfg, nil
}

// resolveMacOSExecutor 根据选项或 VIBE_KEY_MOCK_MACOS 环境变量选择真实或模拟 macOS 执行器。
func resolveMacOSExecutor(opts ServiceOptions) macos.Executor {
	// Step 1: 返回显式注入执行器，或按环境变量创建 Mock/真实执行器。
	if opts.Executor != nil {
		return opts.Executor
	}
	if os.Getenv("VIBE_KEY_MOCK_MACOS") == "1" {
		return macos.NewMockExecutor()
	}
	return macos.NewExecutor()
}

// initTargetManager 注册全部内置 AI 适配器、加载用户自定义 Profile 并应用路由配置。
func initTargetManager(store *config.Store, exec macos.Executor, cfg *config.AppConfig, opts ServiceOptions) (*targets.TargetManager, error) {
	// Step 1: 创建 TargetManager 并注册 Antigravity、Codex 与其他内置预设。
	targetMgr := targets.NewTargetManager(store, exec)
	targetMgr.Register(engine.NewAntigravityAdapter(exec, opts.AntigravityOpts))
	targetMgr.Register(engine.NewCodexAdapter(exec, opts.CodexOpts))
	targetMgr.RegisterBuiltinPresets()

	// Step 2: 加载持久化自定义 Profile 并应用当前配置中的禁用与锁定规则。
	if err := targetMgr.LoadCustomProfiles(); err != nil {
		return nil, fmt.Errorf("load custom profiles: %w", err)
	}
	targetMgr.ApplyConfig(cfg)
	return targetMgr, nil
}

// initAU05Manager 解析初始传输模式并构造已同步手势阈值的 AU05 Manager。
func initAU05Manager(cfg *config.AppConfig, opts ServiceOptions) *au05.Manager {
	// Step 1: 按选项 -> 环境变量 -> 配置文件 -> auto 优先级确定传输模式。
	initialTransport := opts.InitialTransport
	if initialTransport == "" {
		if envMode := strings.TrimSpace(os.Getenv("VIBE_KEY_TRANSPORT")); envMode != "" {
			initialTransport = au05.TransportMode(envMode)
		} else {
			initialTransport = au05.TransportMode(cfg.Device.TransportMode)
		}
	}
	if initialTransport == "" {
		initialTransport = au05.ModeAuto
	}

	// Step 2: 创建 Manager 并立即应用长按与双击时间窗口阈值。
	mgr := au05.NewManager(au05.ManagerOptions{
		InitialMode:        initialTransport,
		LongPressThreshold: time.Duration(cfg.Device.LongPressMs) * time.Millisecond,
	})
	mgr.SetLongPressThreshold(time.Duration(cfg.Device.LongPressMs) * time.Millisecond)
	mgr.SetDoublePressWindow(time.Duration(cfg.Device.DoublePressMs) * time.Millisecond)
	return mgr
}

// buildStudioServiceInstance 构造 StudioService 结构体并初始化队列、可见态及权限基线。
func buildStudioServiceInstance(
	opts ServiceOptions,
	store *config.Store,
	usageStore *stats.Store,
	cfg *config.AppConfig,
	exec macos.Executor,
	targetMgr *targets.TargetManager,
	actionEngine *engine.ActionEngine,
	au05Mgr *au05.Manager,
) *StudioService {
	// Step 1: 解析展示版本号并分配并发通道与订阅映射。
	ver := opts.Version
	if ver == "" {
		ver = Version
	}
	svc := &StudioService{
		version:         strings.TrimPrefix(ver, "v"),
		emitMyGoEvents:  opts.EmitMyGoEvents,
		disablePolling:  opts.DisablePolling,
		store:           store,
		usageStats:      usageStore,
		cfg:             cfg,
		exec:            exec,
		targetMgr:       targetMgr,
		actionEngine:    actionEngine,
		au05Mgr:         au05Mgr,
		lastHookEventAt: make(map[string]time.Time),
		stateSubs:       make(map[int]func(StudioState)),
		rawSubs:         make(map[int]func([]byte)),
		broadcastSigCh:  make(chan struct{}, 1),
		inputCh:         make(chan au05.InputEvent, inputQueueDepth),
		ledSigCh:        make(chan struct{}, 1),
	}

	// Step 2: 记录初始窗口可见态、版本号与当前系统权限基线。
	svc.windowVisible.Store(true)
	svc.stateRev.Store(1)
	perms := exec.CheckPermissions()
	svc.lastPermAX.Store(perms.Accessibility)
	svc.lastPermIM.Store(perms.InputMonitoring || au05Mgr.State().InputMonitoringGranted)
	return svc
}

// initHookInfrastructure 初始化本地回环 HookServer 与一键 HookInstaller。
func initHookInfrastructure(svc *StudioService, cfg *config.AppConfig, opts ServiceOptions) error {
	// Step 1: 解析监听端口并构造带目标校验的回环 HookServer。
	hookPort := cfg.HookPort
	if opts.HookPort != 0 {
		hookPort = opts.HookPort
	} else if envPort := os.Getenv("VIBE_KEY_HOOK_PORT"); envPort != "" {
		var p int
		if _, err := fmt.Sscanf(envPort, "%d", &p); err == nil && p >= 0 {
			hookPort = p
		}
	}
	svc.hookSrv = targets.NewHookServer(hookPort, func(snap targets.StatusSnapshot) {
		svc.mu.Lock()
		if svc.closed {
			svc.mu.Unlock()
			return
		}
		svc.lastHookEventAt[snap.TargetID] = time.Now().UTC()
		svc.mu.Unlock()
		svc.targetMgr.UpdateStatus(snap)
		svc.actionEngine.RecordHookActivity(snap)
		svc.requestBroadcast()
	}).WithTargetValidator(svc.targetMgr.HasTarget)

	// Step 2: 初始化 HookInstaller 并关联回环接收地址。
	hookHome := opts.HookHomeDir
	if hookHome == "" {
		hookHome = strings.TrimSpace(os.Getenv("VIBE_KEY_HOOK_HOME"))
	}
	installer, err := targets.NewHookInstaller(hookHome, svc.hookSrv.BaseURL)
	if err != nil {
		return fmt.Errorf("init hook installer: %w", err)
	}
	svc.hookInstaller = installer
	return nil
}

// bindConfigPersister 将 ActionEngine 的所有配置变更统一收口到 StudioService 持锁落盘。
func (s *StudioService) bindConfigPersister() {
	// Step 1: 注册受 mu 保护的配置写入回调，确保 StudioService 为 config.json 唯一写入者。
	s.actionEngine.SetConfigPersister(func(mutate func(*config.AppConfig)) error {
		s.mu.Lock()
		defer s.mu.Unlock()
		if mutate != nil {
			mutate(s.cfg)
			s.cfg.Normalize()
		}
		return s.saveConfigLocked()
	})
}

// Ping 验证前端与 Go 后端的 RPC 连通性。
func (s *StudioService) Ping(message string) string {
	if message == "" {
		return "pong"
	}
	return "pong: " + message
}

// GetState 返回完整的 StudioState 状态快照（GetSnapshot 的别名）。
func (s *StudioService) GetState() StudioState {
	return s.GetSnapshot()
}

// GetSnapshot 返回包含实时硬件、目标、权限、活动与统计的完整 StudioState 快照。
func (s *StudioService) GetSnapshot() StudioState {
	s.mu.RLock()
	rev := s.revision
	s.mu.RUnlock()
	return s.buildSnapshot(rev, time.Now().UTC())
}

// notifyHUD 在启用切层/锁定浮层提示且服务未关闭时触发系统静默通知回调。
func (s *StudioService) notifyHUD(title, body string) {
	s.mu.RLock()
	show := s.cfg.ShowHUD && !s.closed
	fn := s.onHUDFeedback
	s.mu.RUnlock()
	if show && fn != nil {
		fn(title, body)
	}
}

// invalidateHookCache 清空 Hook 安装状态内存缓存，促使下次快照重新探测磁盘。
func (s *StudioService) invalidateHookCache() {
	s.mu.Lock()
	s.cachedHooks = nil
	s.cachedHooksAt = time.Time{}
	s.mu.Unlock()
}

// getHookStatuses 返回带 30 秒 TTL 缓存的各 AI 应用 Hook 安装状态列表。
func (s *StudioService) getHookStatuses() []targets.HookTargetStatus {
	// Step 1: 缓存未过期时直接返回浅拷贝副本，避免高频磁盘扫描。
	s.mu.RLock()
	if len(s.cachedHooks) > 0 && time.Since(s.cachedHooksAt) < hookStatusCacheTTL {
		out := make([]targets.HookTargetStatus, len(s.cachedHooks))
		copy(out, s.cachedHooks)
		s.mu.RUnlock()
		return out
	}
	s.mu.RUnlock()

	// Step 2: 重新扫描各应用 Hook 配置文件并刷新内存缓存。
	fresh := s.hookInstaller.CheckHooks()
	s.mu.Lock()
	s.cachedHooks = make([]targets.HookTargetStatus, len(fresh))
	copy(s.cachedHooks, fresh)
	s.cachedHooksAt = time.Now()
	s.mu.Unlock()
	return fresh
}

// saveConfigLocked 在持有 s.mu 写锁的前提下将当前配置克隆并原子写入磁盘。
func (s *StudioService) saveConfigLocked() error {
	cp := s.cfg.Clone()
	return s.store.Save(cp)
}

// ledModeCodeToString 将持久化数字 LED 模式码转换为协议枚举字符串。
func ledModeCodeToString(code uint8) string {
	// Step 1: 按 0=working、1=always_on、2=always_off 规则映射。
	switch code {
	case 1:
		return string(au05.LEDModeAlwaysOn)
	case 2:
		return string(au05.LEDModeAlwaysOff)
	default:
		return string(au05.LEDModeWorking)
	}
}

// ledModeStringToCode 将前端 LED 模式字符串规范化并转换为持久化数字码。
func ledModeStringToCode(mode string) uint8 {
	// Step 1: 规范化大小写并映射为 0/1/2 硬件枚举码。
	switch au05.LEDMode(strings.ToLower(strings.TrimSpace(mode))) {
	case au05.LEDModeAlwaysOn:
		return 1
	case au05.LEDModeAlwaysOff:
		return 2
	default:
		return 0
	}
}
