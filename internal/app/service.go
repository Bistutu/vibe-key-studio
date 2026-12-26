package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"vibe-key-studio/internal/au05"
	"vibe-key-studio/internal/config"
	"vibe-key-studio/internal/engine"
	"vibe-key-studio/internal/macos"
	"vibe-key-studio/internal/targets"
)

const (
	hookStatusCacheTTL      = 30 * time.Second
	inputQueueDepth         = 64
	maxCoalescedRotarySteps = 6
)

// HardwareSettings mirrors the safe device and gesture-feel parameters edited from the UI.
type HardwareSettings struct {
	StandbySec        uint32 `json:"standbySec"`
	SleepSec          uint32 `json:"sleepSec"`
	MicNoiseReduction int    `json:"micNoiseReduction"`
	LEDMode           string `json:"ledMode"`       // working | always_on | always_off
	LEDBrightness     int    `json:"ledBrightness"` // 0..100
	LongPressMs       int    `json:"longPressMs,omitempty"`
	DoublePressMs     int    `json:"doublePressMs,omitempty"`
	ScrollStep        int    `json:"scrollStep,omitempty"`
	NaturalScroll     bool   `json:"naturalScroll,omitempty"`
}

// DeviceSnapshot is the UI-ready view of AU05 hardware / simulator state.
type DeviceSnapshot struct {
	TransportMode    string           `json:"transportMode"` // auto | hardware | virtual
	Connected        bool             `json:"connected"`
	BodyOnline       bool             `json:"bodyOnline"`
	VID              string           `json:"vid"`
	PID              string           `json:"pid"`
	Product          string           `json:"product"`
	FirmwareVersion  string           `json:"firmwareVersion"`
	HardwareVersion  string           `json:"hardwareVersion"`
	SerialNumber     string           `json:"serialNumber"`
	BatteryLevel     int              `json:"batteryLevel"`
	BatteryVoltageMV int              `json:"batteryVoltageMv,omitempty"`
	Charging         bool             `json:"charging"`
	Interface2Seized bool             `json:"interface2Seized,omitempty"`
	ConnectionHint   string           `json:"connectionHint,omitempty"`
	Settings         HardwareSettings `json:"settings"`
	PressedControls  []int            `json:"pressedControls"`
}

// TraySummary is the tiny scalar projection used to refresh the macOS menu bar tray
// when the main window is hidden in tray (zero buildSnapshot, zero JSON reflection).
type TraySummary struct {
	ActiveTargetID   string
	ActiveTargetName string
	ActiveStatus     targets.AgentStatus
	RoutingMode      config.RoutingMode
	AutoJumpOnKey    bool
	ActiveLayer      int
	LayerNames       []string
}

// KeySlotView is the UI representation of a single AU05 key binding.
type KeySlotView struct {
	Label          string `json:"label"`
	Mode           string `json:"mode,omitempty"` // tap_hold | push_to_talk
	Short          string `json:"short"`
	Double         string `json:"double,omitempty"`
	Long           string `json:"long"`
	TargetOverride string `json:"targetOverride,omitempty"`
	DoubleTarget   string `json:"doubleTarget,omitempty"`
}

// KnobView is the UI representation of the AU05 rotary encoder binding.
type KnobView struct {
	CW          string `json:"cw"`
	CCW         string `json:"ccw"`
	Press       string `json:"press"`
	DoublePress string `json:"doublePress,omitempty"`
	LongPress   string `json:"longPress"`
}

// LayerView is the UI representation of one Vibe Key layer.
type LayerView struct {
	Index    int           `json:"index"`
	Name     string        `json:"name"`
	Subtitle string        `json:"subtitle"`
	Keys     []KeySlotView `json:"keys"`
	Knob     KnobView      `json:"knob"`
}

// TargetView is the UI-ready snapshot of a built-in or custom AI target.
type TargetView struct {
	ID           string                       `json:"id"`
	Name         string                       `json:"name"`
	Kind         string                       `json:"kind"` // builtin | custom
	AccentColor  string                       `json:"accentColor"`
	BundleIDs    []string                     `json:"bundleIds"`
	ProcessNames []string                     `json:"processNames"`
	Running      bool                         `json:"running"`
	Enabled      bool                         `json:"enabled"`
	Status       targets.AgentStatus          `json:"status"`
	StatusDetail string                       `json:"statusDetail"`
	StatusSource string                       `json:"statusSource"`
	UpdatedAt    time.Time                    `json:"updatedAt"`
	Capabilities      targets.AdapterCaps          `json:"capabilities"`
	Actions           map[string]config.ActionSpec `json:"actions"`
	OverriddenActions []string                     `json:"overriddenActions,omitempty"`
}

// CustomProfileInput is sent from the UI modal when creating or updating a custom app profile.
type CustomProfileInput struct {
	ID           string                       `json:"id,omitempty"`
	Name         string                       `json:"name"`
	AccentColor  string                       `json:"accentColor"`
	BundleIDs    []string                     `json:"bundleIds"`
	ProcessNames []string                     `json:"processNames"`
	Actions      map[string]config.ActionSpec `json:"actions"`
}

// HookView describes one 1-click hook integration card in the UI.
type HookView struct {
	TargetID    string `json:"targetId"`
	Name        string `json:"name"`
	ConfigPath  string `json:"configPath"`
	Installed   bool   `json:"installed"`
	Supported   bool   `json:"supported"`
	Note        string `json:"note"`
	LastEventAt string `json:"lastEventAt,omitempty"`
}

// SelfCheckItem describes a single diagnostic probe result in the 1-click self-check panel.
type SelfCheckItem struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Status string `json:"status"` // "pass" | "warn" | "fail"
	Detail string `json:"detail"`
}

// SelfCheckReport aggregates live system readiness checks and measured latency.
type SelfCheckReport struct {
	CheckedAt          time.Time       `json:"checkedAt"`
	FrontmostLatencyUs int64           `json:"frontmostLatencyUs"`
	RunningLatencyUs   int64           `json:"runningLatencyUs"`
	Items              []SelfCheckItem `json:"items"`
}

// UsageStats summarizes today's key taps, voice PTT sessions, and 24-hour activity histogram.
type UsageStats struct {
	TodayTaps      int   `json:"todayTaps"`
	TodayVoice     int   `json:"todayVoice"`
	TotalActions   int   `json:"totalActions"`
	HourlyActivity []int `json:"hourlyActivity"`
}

// StudioState is the complete top-level state snapshot synced to the Vibe Key Studio frontend.
type StudioState struct {
	Revision            uint64                 `json:"revision"`
	AppName             string                 `json:"appName"`
	AppVersion          string                 `json:"appVersion"`
	GoVersion           string                 `json:"goVersion"`
	Platform            string                 `json:"platform"`
	Arch                string                 `json:"arch"`
	Theme               string                 `json:"theme"`
	WindowStyle         string                 `json:"windowStyle"`
	HideDockOnClose     bool                   `json:"hideDockOnClose"`
	ReducedMotion       bool                   `json:"reducedMotion"`
	ShowHUD             bool                   `json:"showHud"`
	OnboardingDismissed bool                   `json:"onboardingDismissed"`
	RoutingMode         config.RoutingMode     `json:"routingMode"`
	AutoJumpOnKey       bool                   `json:"autoJumpOnKey"`
	ActiveTargetID      string                 `json:"activeTargetId"`
	FrontmostBundleID   string                 `json:"frontmostBundleId"`
	FrontmostAppName    string                 `json:"frontmostAppName"`
	ActiveLayer         int                    `json:"activeLayer"`
	HookServerURL       string                 `json:"hookServerUrl"`
	HookServerRunning   bool                   `json:"hookServerRunning"`
	PTT                 config.PTTConfig       `json:"ptt"`
	PTTActive           bool                   `json:"pttActive"`
	Permissions         macos.PermissionStatus `json:"permissions"`
	Device              DeviceSnapshot         `json:"device"`
	Layers              []LayerView            `json:"layers"`
	KeyPreviews         []engine.KeyPreview    `json:"keyPreviews"`
	Targets             []TargetView           `json:"targets"`
	Hooks               []HookView             `json:"hooks"`
	Activities          []engine.ActivityEntry `json:"activities"`
	UsageStats          UsageStats             `json:"usageStats"`
	UpdatedAt           time.Time              `json:"updatedAt"`
}

// StateUpdated broadcasts StudioState updates from Go to the frontend.
var StateUpdated = mygo.NewEvent[StudioState]("stateUpdated")

// DevicePressUpdated streams raw AU05 key/knob edge events for immediate UI highlight.
var DevicePressUpdated = mygo.NewEvent[au05.InputEvent]("devicePressUpdated")

// ServiceOptions configures StudioService construction (primarily for tests & headless mode).
type ServiceOptions struct {
	Version          string
	ConfigDir        string
	HookHomeDir      string
	HookPort         int
	Executor         macos.Executor
	InitialTransport au05.TransportMode
	DisablePolling   bool
	EmitMyGoEvents   bool
	AntigravityOpts  *engine.AntigravityOptions
	CodexOpts        *engine.CodexOptions
}

// StudioService wires config, macOS automation, TargetManager, HookServer, ActionEngine,
// and AU05 Manager into a single thread-safe RPC service bound to MyGo and HTTP Bridge.
type StudioService struct {
	lifecycleMu sync.Mutex
	mu          sync.RWMutex
	broadcastMu sync.Mutex

	version        string
	emitMyGoEvents bool
	disablePolling bool

	store         *config.Store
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

	cachedHooks   []targets.HookTargetStatus
	cachedHooksAt time.Time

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
	lastBroadcastRev  uint64
	lastTrayRev       uint64
	hasBroadcast      bool
	hasDevKey         bool
	lastDevKey        deviceVisibleKey

	// Serialized background workers (prevent HID thread blocking, LED goroutine pileup, and broadcast revision races).
	workerCancel   context.CancelFunc
	workerWG       sync.WaitGroup
	broadcastSigCh chan struct{}
	inputCh        chan au05.InputEvent
	ledMu          sync.Mutex
	pendingLED     au05.LEDMode
	hasPendingLED  bool
	ledSigCh       chan struct{}
}

// NewStudioService constructs a fully wired StudioService (call StartService to activate servers/HID/polling).
func NewStudioService(opts ServiceOptions) (*StudioService, error) {
	if opts.Version == "" {
		opts.Version = Version
	}

	configDir := opts.ConfigDir
	if configDir == "" {
		configDir = strings.TrimSpace(os.Getenv("VIBE_KEY_CONFIG_DIR"))
	}
	store, err := config.NewStore(configDir)
	if err != nil {
		return nil, fmt.Errorf("init config store: %w", err)
	}
	cfg, err := store.Load()
	if err != nil {
		return nil, fmt.Errorf("load config: %w", err)
	}
	cfg.Normalize()

	exec := opts.Executor
	if exec == nil {
		if os.Getenv("VIBE_KEY_MOCK_MACOS") == "1" {
			exec = macos.NewMockExecutor()
		} else {
			exec = macos.NewExecutor()
		}
	}

	targetMgr := targets.NewTargetManager(store, exec)
	targetMgr.Register(engine.NewAntigravityAdapter(exec, opts.AntigravityOpts))
	targetMgr.Register(engine.NewCodexAdapter(exec, opts.CodexOpts))
	targetMgr.RegisterBuiltinPresets()
	if err := targetMgr.LoadCustomProfiles(); err != nil {
		return nil, fmt.Errorf("load custom profiles: %w", err)
	}
	targetMgr.ApplyConfig(cfg)

	actionEngine := engine.NewActionEngine(cfg, store, targetMgr, exec)

	hookPort := cfg.HookPort
	if opts.HookPort != 0 {
		hookPort = opts.HookPort
	} else if os.Getenv("VIBE_KEY_HOOK_PORT") != "" {
		var p int
		if _, err := fmt.Sscanf(os.Getenv("VIBE_KEY_HOOK_PORT"), "%d", &p); err == nil && p >= 0 {
			hookPort = p
		}
	}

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

	au05Mgr := au05.NewManager(au05.ManagerOptions{
		InitialMode:        initialTransport,
		LongPressThreshold: time.Duration(cfg.Device.LongPressMs) * time.Millisecond,
	})
	au05Mgr.SetLongPressThreshold(time.Duration(cfg.Device.LongPressMs) * time.Millisecond)
	au05Mgr.SetDoublePressWindow(time.Duration(cfg.Device.DoublePressMs) * time.Millisecond)

	svc := &StudioService{
		version:         strings.TrimPrefix(opts.Version, "v"),
		emitMyGoEvents:  opts.EmitMyGoEvents,
		disablePolling:  opts.DisablePolling,
		store:           store,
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
	svc.windowVisible.Store(true)
	svc.stateRev.Store(1)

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

	hookHome := opts.HookHomeDir
	if hookHome == "" {
		hookHome = strings.TrimSpace(os.Getenv("VIBE_KEY_HOOK_HOME"))
	}
	installer, err := targets.NewHookInstaller(hookHome, svc.hookSrv.BaseURL)
	if err != nil {
		return nil, fmt.Errorf("init hook installer: %w", err)
	}
	svc.hookInstaller = installer

	// Sole config.json owner: all ActionEngine layer/PTT/routing mutations persist strictly through StudioService.
	svc.actionEngine.SetConfigPersister(func(mutate func(*config.AppConfig)) error {
		svc.mu.Lock()
		defer svc.mu.Unlock()
		if mutate != nil {
			mutate(svc.cfg)
			svc.cfg.Normalize()
		}
		return svc.saveConfigLocked()
	})

	svc.registerSubscriptions()
	return svc, nil
}

// deviceVisibleKey captures only UI-visible fields of au05.DeviceState so silent
// 1Hz heartbeat LastSeen updates never trigger spurious stateRev bumps or IPC broadcasts.
type deviceVisibleKey struct {
	mode             au05.TransportMode
	connected        bool
	deviceOnline     bool
	batteryPercent   int
	batteryVoltageMV int
	charging         bool
	interface2Seized bool
	inputMonitoring  bool
	fw               string
	hw               string
	sn               string
	hint             string
	standbySec       uint32
	sleepSec         uint32
	nrLevel          int
	ledMode          au05.LEDMode
	brightness       int
	pressedMask      uint8
}

func makeDeviceVisibleKey(dev au05.DeviceState) deviceVisibleKey {
	var mask uint8
	for _, c := range dev.PressedControls {
		if c >= 0 && c < 8 {
			mask |= 1 << uint(c)
		}
	}
	return deviceVisibleKey{
		mode:             dev.Mode,
		connected:        dev.Connected,
		deviceOnline:     dev.DeviceOnline,
		batteryPercent:   dev.BatteryPercent,
		batteryVoltageMV: dev.BatteryVoltageMV,
		charging:         dev.Charging,
		interface2Seized: dev.Interface2Seized,
		inputMonitoring:  dev.InputMonitoringGranted,
		fw:               dev.FirmwareVersion,
		hw:               dev.HardwareVersion,
		sn:               dev.DeviceSN,
		hint:             dev.ConnectionHint,
		standbySec:       dev.StandbySeconds,
		sleepSec:         dev.SleepSeconds,
		nrLevel:          dev.NoiseReductionLevel,
		ledMode:          dev.LEDMode,
		brightness:       dev.Brightness,
		pressedMask:      mask,
	}
}

func (s *StudioService) registerSubscriptions() {
	// Coalesced LED hint callback: never spawns unbounded goroutines or collides on pending[OpIndicatorLED].
	s.actionEngine.SetLEDHintCallback(func(mode au05.LEDMode) {
		s.mu.RLock()
		prefLED := s.cfg.Device.LEDMode
		closed := s.closed
		s.mu.RUnlock()
		if closed || prefLED != 0 {
			return
		}
		s.ledMu.Lock()
		s.pendingLED = mode
		s.hasPendingLED = true
		s.ledMu.Unlock()
		select {
		case s.ledSigCh <- struct{}{}:
		default:
		}
	})

	// PTT state changes -> coalesced UI state update.
	s.actionEngine.SetPTTStateCallback(func(bool) {
		s.requestBroadcast()
	})

	// Keep AU05 hardware GestureRecognizer double-press window synced with active layer's Knob.DoublePress.
	s.actionEngine.SetDoublePressSyncCallback(func(ctrl au05.ControlID, enabled bool) {
		s.au05Mgr.SetDoublePressEnabled(ctrl, enabled)
	})

	var unsubs []func()

	// Non-blocking HID input queue: IOKit callback pushes into bounded FIFO and returns immediately.
	unsubs = append(unsubs, s.au05Mgr.SubscribeInput(func(ev au05.InputEvent) {
		if s.emitMyGoEvents {
			DevicePressUpdated.Broadcast(ev)
		}
		select {
		case s.inputCh <- ev:
		default:
			// Always preserve key-up / PTT-release events under extreme burst load by dropping oldest non-up event.
			if ev.Gesture == au05.GestureUp {
				select {
				case <-s.inputCh:
				default:
				}
				select {
				case s.inputCh <- ev:
				default:
				}
			}
		}
	}))

	// Disconnect safety: release any active PTT modifier immediately if AU05 disconnects or sleeps.
	unsubs = append(unsubs, s.au05Mgr.SubscribeState(func(dev au05.DeviceState) {
		if !dev.Connected || !dev.DeviceOnline {
			s.actionEngine.ReleaseActivePTT(context.Background())
		}
		key := makeDeviceVisibleKey(dev)
		s.mu.Lock()
		changed := !s.hasDevKey || s.lastDevKey != key
		s.hasDevKey = true
		s.lastDevKey = key
		s.mu.Unlock()
		if changed {
			s.requestBroadcast()
		}
	}))

	unsubs = append(unsubs, s.targetMgr.Subscribe(func() {
		s.requestBroadcast()
	}))

	unsubs = append(unsubs, s.actionEngine.Subscribe(func(engine.ActivityEntry) {
		s.requestBroadcast()
	}))

	s.mu.Lock()
	s.unsubs = unsubs
	s.mu.Unlock()
}

// SetTraySyncCallback registers a hook invoked whenever top-level state changes so the macOS menu bar stays fresh.
func SetTraySyncCallback(s *StudioService, fn func(StudioState)) {
	s.mu.Lock()
	s.onTraySync = fn
	s.mu.Unlock()
}

// SetTraySummaryCallback registers a lightweight scalar hook for updating the macOS menu bar tray
// without building or marshaling full StudioState snapshots when the main window is hidden.
func SetTraySummaryCallback(s *StudioService, fn func(TraySummary)) {
	s.mu.Lock()
	s.onTraySummary = fn
	s.mu.Unlock()
}

// SetWindowVisible tracks whether the main GUI window is currently visible & unminimized.
// When hidden with zero SSE clients, broadcastState skips buildSnapshot & JSON completely (0 B/op).
func SetWindowVisible(s *StudioService, visible bool) {
	prev := s.windowVisible.Swap(visible)
	if visible && !prev {
		s.requestBroadcast()
	}
}

// BuildTraySummary returns a lightweight scalar TraySummary without building a full StudioState snapshot.
func BuildTraySummary(s *StudioService) TraySummary {
	return s.buildTraySummary()
}

func (s *StudioService) buildTraySummary() TraySummary {
	activeID := s.targetMgr.ActiveTargetID()
	activeName := activeID
	if a, ok := s.targetMgr.Get(activeID); ok {
		activeName = a.Name()
	}
	status := s.targetMgr.GetStatus(activeID).Status
	routingMode := s.targetMgr.RoutingMode()
	activeLayer := s.actionEngine.ActiveLayer()

	s.mu.RLock()
	autoJump := s.cfg.AutoJumpOnKey
	layerNames := make([]string, len(s.cfg.Layers))
	for idx, l := range s.cfg.Layers {
		layerNames[idx] = fmt.Sprintf("Layer %d: %s", idx+1, strings.TrimPrefix(l.Name, fmt.Sprintf("Layer %d: ", idx+1)))
	}
	s.mu.RUnlock()

	return TraySummary{
		ActiveTargetID:   activeID,
		ActiveTargetName: activeName,
		ActiveStatus:     status,
		RoutingMode:      routingMode,
		AutoJumpOnKey:    autoJump,
		ActiveLayer:      activeLayer,
		LayerNames:       layerNames,
	}
}

// SetThemeSyncCallback registers a hook invoked whenever the user changes the app theme so native macOS chrome stays in sync.
func SetThemeSyncCallback(s *StudioService, fn func(string)) {
	s.mu.Lock()
	s.onThemeSync = fn
	s.mu.Unlock()
}

// SetWindowStyleSyncCallback registers a hook invoked whenever the user changes the Meso window material style.
func SetWindowStyleSyncCallback(s *StudioService, fn func(string)) {
	s.mu.Lock()
	s.onWindowStyleSync = fn
	s.mu.Unlock()
}

// SetHideDockSyncCallback registers a hook invoked whenever the user toggles Hide Dock Icon on Close.
func SetHideDockSyncCallback(s *StudioService, fn func(bool)) {
	s.mu.Lock()
	s.onHideDockSync = fn
	s.mu.Unlock()
}

// SetHUDFeedbackCallback registers an optional callback for brief native HUD/notification feedback when the window is hidden.
func SetHUDFeedbackCallback(s *StudioService, fn func(title, body string)) {
	s.mu.Lock()
	s.onHUDFeedback = fn
	s.mu.Unlock()
}

// HandleSystemSleep releases any held PTT modifier and puts AU05 cleanly into offline preset mode before macOS sleeps.
func HandleSystemSleep(s *StudioService) {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()

	s.mu.RLock()
	active := s.started && !s.closed
	s.mu.RUnlock()
	if !active {
		return
	}

	s.actionEngine.ReleaseActivePTT(context.Background())
	s.au05Mgr.HandleSystemSleep()
	s.requestBroadcast()
}

// HandleSystemWake resumes AU05 after macOS wakes from sleep and refreshes telemetry/state.
func HandleSystemWake(s *StudioService) {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()

	s.mu.RLock()
	active := s.started && !s.closed
	s.mu.RUnlock()
	if !active {
		return
	}

	s.au05Mgr.HandleSystemWake()
	s.syncPersistedPrefsToVirtualDevice()
	s.requestBroadcast()
}

// SubscribeState registers an in-process listener (used by tests & callers needing typed StudioState).
func SubscribeState(s *StudioService, fn func(StudioState)) func() {
	if fn == nil {
		return func() {}
	}
	s.mu.Lock()
	s.nextSubID++
	id := s.nextSubID
	s.stateSubs[id] = fn
	s.mu.Unlock()

	return func() {
		s.mu.Lock()
		delete(s.stateSubs, id)
		s.mu.Unlock()
	}
}

// SubscribeRawState registers an in-process listener receiving a single pre-marshaled SSE frame
// (`event: stateUpdated\ndata: {...}\n\n`) so N SSE clients share 1 JSON marshal per broadcast.
func SubscribeRawState(s *StudioService, fn func([]byte)) func() {
	if fn == nil {
		return func() {}
	}
	s.mu.Lock()
	s.nextSubID++
	id := s.nextSubID
	s.rawSubs[id] = fn
	s.mu.Unlock()

	return func() {
		s.mu.Lock()
		delete(s.rawSubs, id)
		s.mu.Unlock()
	}
}

// HookServerURL returns the active loopback HookServer base URL.
func HookServerURL(s *StudioService) string {
	return s.hookSrv.BaseURL()
}

// HookHandler returns the HookServer instance (useful for in-process tests).
func HookHandler(s *StudioService) *targets.HookServer {
	return s.hookSrv
}

// StartService activates the loopback HookServer, background workers, AU05 Manager, and TargetManager polling.
func StartService(s *StudioService, ctx context.Context) error {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()

	s.mu.Lock()
	if s.started {
		s.mu.Unlock()
		return nil
	}
	needResub := len(s.unsubs) == 0
	s.started = true
	s.closed = false
	workerCtx, workerCancel := context.WithCancel(context.Background())
	s.workerCancel = workerCancel
	s.mu.Unlock()

	if needResub {
		s.registerSubscriptions()
	}

	s.startWorkers(workerCtx)

	if err := s.hookSrv.Start(); err == nil {
		s.mu.Lock()
		s.hookRunning = true
		s.mu.Unlock()
	}

	// Best-effort start of AU05 transport; failures (e.g., no hardware plugged in)
	// are captured in DeviceState.LastError rather than crashing the studio app.
	_ = s.au05Mgr.Start()
	s.syncPersistedPrefsToVirtualDevice()

	if !s.disablePolling {
		s.targetMgr.Start(ctx, 15*time.Second)
	}

	s.markDirtyAndBroadcast()
	return nil
}

func (s *StudioService) startWorkers(workerCtx context.Context) {
	// 1. Coalesced serialized state broadcast worker.
	s.workerWG.Add(1)
	go func() {
		defer s.workerWG.Done()
		for {
			select {
			case <-workerCtx.Done():
				return
			case <-s.broadcastSigCh:
				s.broadcastState()
			}
		}
	}()

	// 2. Ordered non-blocking HID input dispatch worker with rotary coalescing (up to 6 ticks).
	s.workerWG.Add(1)
	go func() {
		defer s.workerWG.Done()
		var pending *au05.InputEvent
		for {
			var ev au05.InputEvent
			if pending != nil {
				ev = *pending
				pending = nil
			} else {
				select {
				case <-workerCtx.Done():
					return
				case ev = <-s.inputCh:
				}
			}

			steps := 1
			if ev.Gesture == au05.GestureRotateCW || ev.Gesture == au05.GestureRotateCCW {
				for steps < maxCoalescedRotarySteps {
					select {
					case nextEv := <-s.inputCh:
						if nextEv.Gesture == ev.Gesture && nextEv.Control == ev.Control {
							steps++
							continue
						}
						cp := nextEv
						pending = &cp
					default:
					}
					break
				}
			}

			ctx, cancel := context.WithTimeout(workerCtx, 5*time.Second)
			if steps > 1 {
				s.actionEngine.HandleInputEventWithParams(ctx, ev, map[string]any{"steps": steps})
			} else {
				s.actionEngine.HandleInputEvent(ctx, ev)
			}
			cancel()
			s.requestBroadcast()
		}
	}()

	// 3. Coalesced latest-wins LED hint worker.
	s.workerWG.Add(1)
	go func() {
		defer s.workerWG.Done()
		for {
			select {
			case <-workerCtx.Done():
				return
			case <-s.ledSigCh:
				s.ledMu.Lock()
				has := s.hasPendingLED
				mode := s.pendingLED
				s.hasPendingLED = false
				s.ledMu.Unlock()
				if !has || !s.au05Mgr.State().Connected {
					continue
				}
				ctx, cancel := context.WithTimeout(workerCtx, 400*time.Millisecond)
				_ = s.au05Mgr.SetLEDMode(ctx, mode)
				cancel()
			}
		}
	}()
}

// CloseService gracefully stops HookServer, TargetManager, internal workers, PTT, and AU05
// (sending Software Offline synchronously) without risking main-thread deadlocks or stuck keys.
func CloseService(s *StudioService) error {
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	s.started = false
	s.onTraySync = nil
	s.onTraySummary = nil
	s.onThemeSync = nil
	s.onHUDFeedback = nil
	unsubs := s.unsubs
	s.unsubs = nil
	workerCancel := s.workerCancel
	s.workerCancel = nil
	s.mu.Unlock()

	s.actionEngine.SetLEDHintCallback(nil)
	s.actionEngine.SetPTTStateCallback(nil)
	s.actionEngine.SetDoublePressSyncCallback(nil)
	for _, u := range unsubs {
		u()
	}

	// 1. Stop external ingress first so no new hooks or polls arrive during teardown.
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = s.hookSrv.Stop(ctx)

	s.mu.Lock()
	s.hookRunning = false
	s.mu.Unlock()

	s.targetMgr.Stop()

	// 2. Stop internal workers and drain queued HID input BEFORE releasing PTT so no in-flight
	// inputWorker can call HoldKeyDown after final cleanup.
	if workerCancel != nil {
		workerCancel()
	}
	s.workerWG.Wait()
	for {
		select {
		case <-s.inputCh:
		default:
			goto drained
		}
	}
drained:

	// 3. Release any held Push-to-Talk modifier (e.g. Right Option) before closing AU05.
	s.actionEngine.ReleaseActivePTT(context.Background())

	// 4. Synchronously send Software Offline (01 01 10 00 00) and close AU05.
	_ = s.au05Mgr.Close()
	return nil
}

// requestBroadcast marks state dirty and schedules an asynchronous coalesced state broadcast.
func (s *StudioService) requestBroadcast() {
	s.stateRev.Add(1)
	s.mu.RLock()
	closed := s.closed
	s.mu.RUnlock()
	if closed {
		return
	}
	select {
	case s.broadcastSigCh <- struct{}{}:
	default:
	}
}

func (s *StudioService) markDirtyAndBroadcast() bool {
	s.stateRev.Add(1)
	return s.broadcastState()
}

// broadcastState performs an O(1) revision dirty-check strictly serialized under broadcastMu.
// When hidden in tray with zero SSE clients, skips buildSnapshot & JSON completely (0 B/op)
// and updates only the scalar TraySummary. When visible and unchanged, skips in <100 ns (0 B/op).
func (s *StudioService) broadcastState() bool {
	s.broadcastMu.Lock()
	defer s.broadcastMu.Unlock()

	curRev := s.stateRev.Load()

	s.mu.RLock()
	if s.closed {
		s.mu.RUnlock()
		return false
	}
	hasStateSubs := len(s.stateSubs) > 0
	hasRawSubs := len(s.rawSubs) > 0
	hasLegacyTray := s.onTraySync != nil
	traySummaryFn := s.onTraySummary
	hasBroadcast := s.hasBroadcast
	lastBroadcastRev := s.lastBroadcastRev
	lastTrayRev := s.lastTrayRev
	s.mu.RUnlock()

	// Fast path 1: Main window hidden in tray and zero external subscribers -> 0 buildSnapshot, 0 JSON!
	if !s.windowVisible.Load() && !hasStateSubs && !hasRawSubs && !hasLegacyTray {
		if curRev == lastTrayRev {
			return false
		}
		s.mu.Lock()
		s.lastTrayRev = curRev
		s.mu.Unlock()
		if traySummaryFn != nil {
			traySummaryFn(s.buildTraySummary())
		}
		return false
	}

	// Fast path 2: No state mutation since last broadcast -> 0 buildSnapshot, 0 JSON, 0 allocs!
	if hasBroadcast && curRev == lastBroadcastRev {
		return false
	}

	snap := s.buildSnapshot(0, time.Time{})

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return false
	}
	s.revision++
	rev := s.revision
	s.lastBroadcastRev = curRev
	s.lastTrayRev = curRev
	s.hasBroadcast = true

	var subs []func(StudioState)
	if len(s.stateSubs) > 0 {
		subs = make([]func(StudioState), 0, len(s.stateSubs))
		for _, fn := range s.stateSubs {
			subs = append(subs, fn)
		}
	}
	var rawSubs []func([]byte)
	if len(s.rawSubs) > 0 {
		rawSubs = make([]func([]byte), 0, len(s.rawSubs))
		for _, fn := range s.rawSubs {
			rawSubs = append(rawSubs, fn)
		}
	}
	trayFn := s.onTraySync
	traySumFn := s.onTraySummary
	s.mu.Unlock()

	snap.Revision = rev
	snap.UpdatedAt = time.Now().UTC()

	if s.emitMyGoEvents && s.windowVisible.Load() {
		StateUpdated.Broadcast(snap)
	}
	for _, fn := range subs {
		fn(snap)
	}
	if len(rawSubs) > 0 {
		if data, err := json.Marshal(snap); err == nil {
			frame := make([]byte, 0, len(data)+28)
			frame = append(frame, "event: stateUpdated\ndata: "...)
			frame = append(frame, data...)
			frame = append(frame, '\n', '\n')
			for _, fn := range rawSubs {
				fn(frame)
			}
		}
	}
	if trayFn != nil {
		trayFn(snap)
	}
	if traySumFn != nil {
		traySumFn(s.buildTraySummary())
	}
	return true
}

func (s *StudioService) notifyHUD(title, body string) {
	s.mu.RLock()
	show := s.cfg.ShowHUD && !s.closed
	fn := s.onHUDFeedback
	s.mu.RUnlock()
	if show && fn != nil {
		fn(title, body)
	}
}

func (s *StudioService) invalidateHookCache() {
	s.mu.Lock()
	s.cachedHooks = nil
	s.cachedHooksAt = time.Time{}
	s.mu.Unlock()
}

func (s *StudioService) getHookStatuses() []targets.HookTargetStatus {
	s.mu.RLock()
	if len(s.cachedHooks) > 0 && time.Since(s.cachedHooksAt) < hookStatusCacheTTL {
		out := make([]targets.HookTargetStatus, len(s.cachedHooks))
		copy(out, s.cachedHooks)
		s.mu.RUnlock()
		return out
	}
	s.mu.RUnlock()

	fresh := s.hookInstaller.CheckHooks()
	s.mu.Lock()
	s.cachedHooks = make([]targets.HookTargetStatus, len(fresh))
	copy(s.cachedHooks, fresh)
	s.cachedHooksAt = time.Now()
	s.mu.Unlock()
	return fresh
}

func (s *StudioService) saveConfigLocked() error {
	cp := s.cfg.Clone()
	return s.store.Save(cp)
}

// ---- Bound RPC Methods (exposed via `mygo generate` & HTTP Bridge) ----

// Ping verifies Go <-> Frontend RPC connectivity.
func (s *StudioService) Ping(message string) string {
	if message == "" {
		return "pong"
	}
	return "pong: " + message
}

// GetState returns the full StudioState snapshot.
func (s *StudioService) GetState() StudioState {
	return s.GetSnapshot()
}

// GetSnapshot returns the complete real-time StudioState snapshot.
func (s *StudioService) GetSnapshot() StudioState {
	s.mu.RLock()
	rev := s.revision
	s.mu.RUnlock()
	return s.buildSnapshot(rev, time.Now().UTC())
}

func (s *StudioService) buildSnapshot(revision uint64, updatedAt time.Time) StudioState {
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()

	perms := s.exec.CheckPermissions()
	dev := s.au05Mgr.State()
	if dev.InputMonitoringGranted {
		perms.InputMonitoring = true
	}

	front, _ := s.exec.FrontmostApp(ctx)

	s.mu.RLock()
	cfgCopy := s.cfg.Clone()
	hookRunning := s.hookRunning
	clearedAt := s.activitiesCleared
	lastHooks := make(map[string]time.Time, len(s.lastHookEventAt))
	for k, v := range s.lastHookEventAt {
		lastHooks[k] = v
	}
	s.mu.RUnlock()

	targetInfos, targetActions := s.targetMgr.ListTargetsShallow(ctx)
	targetViews := make([]TargetView, 0, len(targetInfos))
	for i, info := range targetInfos {
		baseActions := targetActions[i]
		overridden := cfgCopy.OverriddenActionIDs(info.ID)
		var actions map[string]config.ActionSpec
		if len(overridden) > 0 {
			actions = make(map[string]config.ActionSpec, len(baseActions)+len(overridden))
			for k, v := range baseActions {
				actions[k] = v
			}
			for _, actID := range overridden {
				if keys := cfgCopy.GetShortcutOverride(info.ID, actID); len(keys) > 0 {
					actions[actID] = config.ActionSpec{
						Type: "shortcut",
						Keys: keys,
					}
				}
			}
		} else if baseActions != nil {
			actions = baseActions
		} else {
			actions = map[string]config.ActionSpec{}
		}
		bundleIDs := info.BundleIDs
		if bundleIDs == nil {
			bundleIDs = []string{}
		}
		procNames := info.ProcessNames
		if procNames == nil {
			procNames = []string{}
		}
		accent := info.AccentColor
		if accent == "" {
			accent = "#324e78"
		}
		targetViews = append(targetViews, TargetView{
			ID:                info.ID,
			Name:              info.Name,
			Kind:              info.Kind,
			AccentColor:       accent,
			BundleIDs:         bundleIDs,
			ProcessNames:      procNames,
			Running:           info.Running,
			Enabled:           info.Enabled,
			Status:            info.Status.Status,
			StatusDetail:      info.Status.Detail,
			StatusSource:      info.Status.Source,
			UpdatedAt:         info.Status.UpdatedAt,
			Capabilities:      info.Capabilities,
			Actions:           actions,
			OverriddenActions: overridden,
		})
	}

	engineLayers := s.actionEngine.Layers()
	layerViews := make([]LayerView, 0, len(engineLayers))
	for idx, l := range engineLayers {
		keys := make([]KeySlotView, 0, 3)
		for k := 0; k < 3; k++ {
			if k < len(l.Keys) {
				slot := l.Keys[k]
				override := slot.ShortTarget
				if override == "" {
					override = slot.LongTarget
				}
				mode := slot.Mode
				if mode == "" {
					mode = config.KeyModeTapHold
				}
				dbl := strings.TrimSpace(slot.Double)
				if dbl == "" {
					dbl = "none"
				}
				keys = append(keys, KeySlotView{
					Label:          slot.Label,
					Mode:           mode,
					Short:          slot.Short,
					Double:         dbl,
					Long:           slot.Long,
					TargetOverride: override,
					DoubleTarget:   slot.DoubleTarget,
				})
			} else {
				keys = append(keys, KeySlotView{
					Label:  fmt.Sprintf("Key %d", k+1),
					Mode:   config.KeyModeTapHold,
					Short:  string(targets.ActionFocus),
					Double: "none",
					Long:   string(targets.ActionFocus),
				})
			}
		}
		layerViews = append(layerViews, LayerView{
			Index:    idx,
			Name:     fmt.Sprintf("Layer %d: %s", idx+1, strings.TrimPrefix(l.Name, fmt.Sprintf("Layer %d: ", idx+1))),
			Subtitle: l.Description,
			Keys:     keys,
			Knob: KnobView{
				CW:          l.Knob.CW,
				CCW:         l.Knob.CCW,
				Press:       l.Knob.Press,
				DoublePress: l.Knob.DoublePress,
				LongPress:   l.Knob.LongPress,
			},
		})
	}

	hookStatuses := s.getHookStatuses()
	hookViews := make([]HookView, 0, len(hookStatuses))
	for _, hs := range hookStatuses {
		hv := HookView{
			TargetID:   hs.TargetID,
			Name:       hs.Name,
			ConfigPath: hs.ConfigPath,
			Installed:  hs.Installed,
			Supported:  true,
			Note:       hs.Notes,
		}
		if t, ok := lastHooks[hs.TargetID]; ok && !t.IsZero() {
			hv.LastEventAt = t.Format(time.RFC3339)
		}
		hookViews = append(hookViews, hv)
	}

	rawActivities := s.actionEngine.Activities()
	activities := make([]engine.ActivityEntry, 0, len(rawActivities))
	for _, a := range rawActivities {
		if !clearedAt.IsZero() && a.Timestamp.Before(clearedAt) {
			continue
		}
		activities = append(activities, a)
	}

	pressed := make([]int, 0, len(dev.PressedControls))
	for _, c := range dev.PressedControls {
		pressed = append(pressed, int(c))
	}

	micNR := int(cfgCopy.Device.MicNRLevel)
	if micNR > 2 {
		micNR = 2
	}
	hwSettings := HardwareSettings{
		StandbySec:        cfgCopy.Device.StandbySec,
		SleepSec:          cfgCopy.Device.SleepSec,
		MicNoiseReduction: micNR,
		LEDMode:           ledModeCodeToString(cfgCopy.Device.LEDMode),
		LEDBrightness:     int(cfgCopy.Device.LEDBrightness),
		LongPressMs:       cfgCopy.Device.LongPressMs,
		DoublePressMs:     cfgCopy.Device.DoublePressMs,
		ScrollStep:        cfgCopy.Device.ScrollStep,
		NaturalScroll:     cfgCopy.Device.NaturalScroll,
	}
	if dev.Connected {
		if dev.StandbySeconds > 0 {
			hwSettings.StandbySec = dev.StandbySeconds
		}
		if dev.SleepSeconds > 0 {
			hwSettings.SleepSec = dev.SleepSeconds
		}
		if dev.NoiseReductionLevel >= 0 {
			nr := dev.NoiseReductionLevel
			if nr > 2 {
				nr = 2
			}
			hwSettings.MicNoiseReduction = nr
		}
		if dev.LEDMode != "" && dev.LEDMode != au05.LEDModeUnknown {
			hwSettings.LEDMode = string(dev.LEDMode)
		}
		if dev.Brightness >= 0 {
			hwSettings.LEDBrightness = dev.Brightness
		}
	}

	battery := dev.BatteryPercent
	if !dev.Connected {
		battery = -1
	}
	fw := dev.FirmwareVersion
	if fw == "" {
		fw = "—"
	}
	hw := dev.HardwareVersion
	if hw == "" {
		hw = "—"
	}
	sn := dev.DeviceSN
	if sn == "" {
		sn = "未连接"
	}

	return StudioState{
		Revision:            revision,
		AppName:             "Vibe Key Studio",
		AppVersion:          s.version,
		GoVersion:           runtime.Version(),
		Platform:            runtime.GOOS,
		Arch:                runtime.GOARCH,
		Theme:               config.NormalizeTheme(cfgCopy.Theme),
		WindowStyle:         config.NormalizeWindowStyle(cfgCopy.WindowStyle),
		HideDockOnClose:     cfgCopy.HideDockOnClose,
		ReducedMotion:       cfgCopy.ReducedMotion,
		ShowHUD:             cfgCopy.ShowHUD,
		OnboardingDismissed: cfgCopy.OnboardingDismissed,
		RoutingMode:         s.targetMgr.RoutingMode(),
		AutoJumpOnKey:       cfgCopy.AutoJumpOnKey,
		ActiveTargetID:      s.targetMgr.ActiveTargetID(),
		FrontmostBundleID:   front.BundleID,
		FrontmostAppName:    front.Name,
		ActiveLayer:         s.actionEngine.ActiveLayer(),
		HookServerURL:       s.hookSrv.BaseURL(),
		HookServerRunning:   hookRunning,
		PTT:                 s.actionEngine.PTTConfig(),
		PTTActive:           s.actionEngine.PTTActive(),
		Permissions:         perms,
		Device: DeviceSnapshot{
			TransportMode:   string(dev.Mode),
			Connected:       dev.Connected,
			BodyOnline:      dev.DeviceOnline,
			VID:             dev.VendorID,
			PID:             dev.ProductID,
			Product:         "Ulanzi AU05 Vibe Key",
			FirmwareVersion: fw,
			HardwareVersion: hw,
			SerialNumber:     sn,
			BatteryLevel:     battery,
			BatteryVoltageMV: dev.BatteryVoltageMV,
			Charging:         dev.Charging,
			Interface2Seized: dev.Interface2Seized,
			ConnectionHint:   dev.ConnectionHint,
			Settings:        hwSettings,
			PressedControls: pressed,
		},
		Layers:      layerViews,
		KeyPreviews: s.actionEngine.ResolveLayerKeyPreviews(-1),
		Targets:     targetViews,
		Hooks:       hookViews,
		Activities:  activities,
		UsageStats:  computeUsageStats(activities, time.Now()),
		UpdatedAt:   updatedAt,
	}
}

func computeUsageStats(activities []engine.ActivityEntry, now time.Time) UsageStats {
	hourly := make([]int, 24)
	ny, nm, nd := now.Local().Date()
	stats := UsageStats{
		HourlyActivity: hourly,
	}
	for _, a := range activities {
		if strings.EqualFold(a.Source, "hook") {
			continue
		}
		stats.TotalActions++
		lt := a.Timestamp.Local()
		ay, am, ad := lt.Date()
		if ay != ny || am != nm || ad != nd {
			continue
		}
		stats.TodayTaps++
		if h := lt.Hour(); h >= 0 && h < 24 {
			hourly[h]++
		}
		if a.ActionID == targets.ActionPushToTalk ||
			a.ActionID == targets.ActionVoiceToggle ||
			a.ActionID == targets.ActionDictation ||
			strings.Contains(strings.ToLower(a.Gesture), "ptt") ||
			strings.Contains(a.ActionLabel, "语音") {
			stats.TodayVoice++
		}
	}
	return stats
}

// SimulateInput dispatches a simulated AU05 physical key/knob gesture through ActionEngine.
func (s *StudioService) SimulateInput(control int, gesture string) (StudioState, error) {
	ctrl := au05.ControlID(control)
	if !ctrl.IsValid() {
		return s.GetSnapshot(), fmt.Errorf("invalid AU05 control index %d", control)
	}
	var g au05.GestureType
	switch strings.ToLower(strings.TrimSpace(gesture)) {
	case "down":
		g = au05.GestureDown
	case "up":
		g = au05.GestureUp
	case "short_press", "press", "short":
		g = au05.GestureShortPress
	case "double_press", "double", "dbl":
		g = au05.GestureDoublePress
	case "long_press", "long":
		g = au05.GestureLongPress
	case "rotate_cw", "cw":
		g = au05.GestureRotateCW
		ctrl = au05.ControlKnobCW
	case "rotate_ccw", "ccw":
		g = au05.GestureRotateCCW
		ctrl = au05.ControlKnobCCW
	default:
		return s.GetSnapshot(), fmt.Errorf("unsupported gesture %q", gesture)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	ev := au05.InputEvent{
		Control:     ctrl,
		ControlName: ctrl.String(),
		Gesture:     g,
		Simulated:   true,
		Timestamp:   time.Now().UTC(),
	}
	s.actionEngine.HandleInputEvent(ctx, ev)
	s.markDirtyAndBroadcast()
	return s.GetSnapshot(), nil
}

// SimulateKeyHold dispatches a raw key-down or key-up event (used for Push-to-Talk hold buttons in the UI).
func (s *StudioService) SimulateKeyHold(control int, down bool) (StudioState, error) {
	gesture := "up"
	if down {
		gesture = "down"
	}
	return s.SimulateInput(control, gesture)
}

// UpdatePTTConfig updates and persists Push-to-Talk (Doubao Voice Input) settings.
func (s *StudioService) UpdatePTTConfig(ptt config.PTTConfig) (StudioState, error) {
	if err := s.actionEngine.UpdatePTTConfig(ptt); err != nil {
		return s.GetSnapshot(), err
	}
	s.markDirtyAndBroadcast()
	return s.GetSnapshot(), nil
}

// TriggerAction executes a specific canonical ActionID on a target directly from the UI.
func (s *StudioService) TriggerAction(targetID string, actionID string) (StudioState, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	s.actionEngine.ExecuteAction(
		ctx,
		"ui",
		"快捷测试",
		"点击",
		targets.ActionID(actionID),
		targetID,
		nil,
	)
	s.markDirtyAndBroadcast()
	return s.GetSnapshot(), nil
}

// SetLayer activates a specific keymap layer (0..N-1).
func (s *StudioService) SetLayer(layerIndex int) (StudioState, error) {
	if err := s.actionEngine.SetActiveLayer(layerIndex); err != nil {
		return s.GetSnapshot(), err
	}
	s.markDirtyAndBroadcast()
	layers := s.actionEngine.Layers()
	if layerIndex >= 0 && layerIndex < len(layers) {
		s.notifyHUD("Vibe Key Studio", fmt.Sprintf("已切换到 Layer %d · %s", layerIndex+1, layers[layerIndex].Name))
	}
	return s.GetSnapshot(), nil
}

// ResetLayer restores a single layer back to its factory default keymap and persists.
func (s *StudioService) ResetLayer(layerIndex int) (StudioState, error) {
	if err := s.actionEngine.ResetLayer(layerIndex); err != nil {
		return s.GetSnapshot(), err
	}
	s.markDirtyAndBroadcast()
	return s.GetSnapshot(), nil
}

// UpdateLayerKeymap updates a single layer's keys and knob bindings and persists config.
func (s *StudioService) UpdateLayerKeymap(layer LayerView) (StudioState, error) {
	layers := s.actionEngine.Layers()
	if layer.Index < 0 || layer.Index >= len(layers) {
		return s.GetSnapshot(), fmt.Errorf("layer index %d out of range", layer.Index)
	}
	target := &layers[layer.Index]
	if trimmed := strings.TrimSpace(layer.Name); trimmed != "" {
		target.Name = strings.TrimPrefix(trimmed, fmt.Sprintf("Layer %d: ", layer.Index+1))
	}
	if layer.Subtitle != "" {
		target.Description = layer.Subtitle
	}
	newKeys := make([]config.KeySlotConfig, 0, len(layer.Keys))
	for _, k := range layer.Keys {
		mode := strings.TrimSpace(k.Mode)
		if mode != config.KeyModePushToTalk {
			mode = config.KeyModeTapHold
		}
		kd := strings.TrimSpace(k.Double)
		if kd == "" || strings.EqualFold(kd, "none") {
			kd = "none"
		}
		dblTarget := strings.TrimSpace(k.DoubleTarget)
		if dblTarget == "" {
			dblTarget = k.TargetOverride
		}
		newKeys = append(newKeys, config.KeySlotConfig{
			Label:        k.Label,
			Mode:         mode,
			Short:        k.Short,
			Double:       kd,
			Long:         k.Long,
			ShortTarget:  k.TargetOverride,
			DoubleTarget: dblTarget,
			LongTarget:   k.TargetOverride,
		})
	}
	target.Keys = newKeys
	dp := strings.TrimSpace(layer.Knob.DoublePress)
	if dp == "" || strings.EqualFold(dp, "none") {
		dp = "none"
	}
	target.Knob = config.KnobConfig{
		CW:          layer.Knob.CW,
		CCW:         layer.Knob.CCW,
		Press:       layer.Knob.Press,
		DoublePress: dp,
		LongPress:   layer.Knob.LongPress,
	}

	if err := s.actionEngine.UpdateLayers(layers); err != nil {
		return s.GetSnapshot(), err
	}
	s.markDirtyAndBroadcast()
	return s.GetSnapshot(), nil
}

// SetTheme updates and persists the studio theme ("system" | "light" | "dark").
func (s *StudioService) SetTheme(theme string) (StudioState, error) {
	normalized := config.NormalizeTheme(theme)
	s.mu.Lock()
	s.cfg.Theme = normalized
	err := s.saveConfigLocked()
	themeFn := s.onThemeSync
	s.mu.Unlock()
	if themeFn != nil {
		themeFn(normalized)
	}
	s.markDirtyAndBroadcast()
	return s.GetSnapshot(), err
}

// SetWindowStyle updates and persists the Meso window material style ("solid" | "glass" | "translucent").
func (s *StudioService) SetWindowStyle(style string) (StudioState, error) {
	normalized := config.NormalizeWindowStyle(style)
	s.mu.Lock()
	s.cfg.WindowStyle = normalized
	err := s.saveConfigLocked()
	styleFn := s.onWindowStyleSync
	s.mu.Unlock()
	if styleFn != nil {
		styleFn(normalized)
	}
	s.markDirtyAndBroadcast()
	return s.GetSnapshot(), err
}

// SetHideDockOnClose updates and persists whether closing the main window hides the Dock icon.
func (s *StudioService) SetHideDockOnClose(hide bool) (StudioState, error) {
	s.mu.Lock()
	s.cfg.HideDockOnClose = hide
	err := s.saveConfigLocked()
	hideFn := s.onHideDockSync
	s.mu.Unlock()
	if hideFn != nil {
		hideFn(hide)
	}
	s.markDirtyAndBroadcast()
	return s.GetSnapshot(), err
}

// SetReducedMotion updates and persists the user's reduced-motion preference.
func (s *StudioService) SetReducedMotion(enabled bool) (StudioState, error) {
	s.mu.Lock()
	s.cfg.ReducedMotion = enabled
	err := s.saveConfigLocked()
	s.mu.Unlock()
	s.markDirtyAndBroadcast()
	return s.GetSnapshot(), err
}

// SetShowHUD updates and persists whether transient layer/target feedback notifications are shown.
func (s *StudioService) SetShowHUD(enabled bool) (StudioState, error) {
	s.mu.Lock()
	s.cfg.ShowHUD = enabled
	err := s.saveConfigLocked()
	s.mu.Unlock()
	s.markDirtyAndBroadcast()
	return s.GetSnapshot(), err
}

// DismissOnboarding permanently dismisses the first-run readiness checklist card.
func (s *StudioService) DismissOnboarding() (StudioState, error) {
	s.mu.Lock()
	s.cfg.OnboardingDismissed = true
	err := s.saveConfigLocked()
	s.mu.Unlock()
	s.markDirtyAndBroadcast()
	return s.GetSnapshot(), err
}

// RunSelfCheck executes live readiness diagnostics and latency measurements.
func (s *StudioService) RunSelfCheck() SelfCheckReport {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	tFront := time.Now()
	front, _ := s.exec.FrontmostApp(ctx)
	frontUs := time.Since(tFront).Microseconds()

	tRun := time.Now()
	_, _ = s.exec.RunningApps(ctx)
	runUs := time.Since(tRun).Microseconds()

	perms := s.exec.CheckPermissions()
	dev := s.au05Mgr.State()
	if dev.InputMonitoringGranted {
		perms.InputMonitoring = true
	}

	sources := s.exec.ListInputSourceIDs()
	s.mu.RLock()
	wantIME := strings.ToLower(strings.TrimSpace(s.cfg.PTT.InputSourceID))
	hookRunning := s.hookRunning
	s.mu.RUnlock()

	foundIME := ""
	for _, id := range sources {
		low := strings.ToLower(id)
		if (wantIME != "" && strings.Contains(low, wantIME)) || strings.Contains(low, "doubao") {
			foundIME = id
			break
		}
	}

	targetInfos := s.targetMgr.ListTargets(ctx)
	runningNames := make([]string, 0, 4)
	for _, info := range targetInfos {
		if info.Running {
			runningNames = append(runningNames, info.Name)
		}
	}

	items := make([]SelfCheckItem, 0, 6)

	if perms.Accessibility {
		items = append(items, SelfCheckItem{
			ID:     "accessibility",
			Label:  "辅助功能权限",
			Status: "pass",
			Detail: "已授权，快捷键、豆包右 Option 与输入框定位可用",
		})
	} else {
		items = append(items, SelfCheckItem{
			ID:     "accessibility",
			Label:  "辅助功能权限",
			Status: "warn",
			Detail: "尚未授权，请在系统设置中勾选 Vibe Key Studio",
		})
	}

	if perms.InputMonitoring {
		items = append(items, SelfCheckItem{
			ID:     "input_monitoring",
			Label:  "输入监控权限",
			Status: "pass",
			Detail: "已就绪，可直连 AU05 硬件按键信号",
		})
	} else {
		items = append(items, SelfCheckItem{
			ID:     "input_monitoring",
			Label:  "输入监控权限",
			Status: "warn",
			Detail: "尚未授权（虚拟模拟器模式不受影响）",
		})
	}

	if foundIME != "" {
		items = append(items, SelfCheckItem{
			ID:     "doubao_ime",
			Label:  "豆包语音输入法",
			Status: "pass",
			Detail: fmt.Sprintf("已检测到输入源：%s", foundIME),
		})
	} else {
		items = append(items, SelfCheckItem{
			ID:     "doubao_ime",
			Label:  "豆包语音输入法",
			Status: "warn",
			Detail: "未检测到豆包输入法，仍可通过右 Option 或自定义热键触发语音",
		})
	}

	if len(runningNames) > 0 {
		detail := fmt.Sprintf("检测到 %d 个运行中的 AI 工具：%s", len(runningNames), strings.Join(runningNames, "、"))
		if front.Name != "" {
			detail += fmt.Sprintf("（当前前景：%s）", front.Name)
		}
		items = append(items, SelfCheckItem{
			ID:     "ai_targets",
			Label:  "AI 工具探测",
			Status: "pass",
			Detail: detail,
		})
	} else {
		items = append(items, SelfCheckItem{
			ID:     "ai_targets",
			Label:  "AI 工具探测",
			Status: "warn",
			Detail: "当前未检测到运行中的受支持 AI 应用",
		})
	}

	if hookRunning {
		items = append(items, SelfCheckItem{
			ID:     "hook_server",
			Label:  "状态同步服务",
			Status: "pass",
			Detail: fmt.Sprintf("本地监听中 (%s)", s.hookSrv.BaseURL()),
		})
	} else {
		items = append(items, SelfCheckItem{
			ID:     "hook_server",
			Label:  "状态同步服务",
			Status: "warn",
			Detail: "本地监听未启动",
		})
	}

	if dev.Connected {
		devDetail := "AU05 实机在线"
		if dev.Mode == au05.ModeVirtual {
			devDetail = "虚拟模拟器运行中"
		} else if !dev.DeviceOnline {
			devDetail = "接收器在线，设备本体休眠中"
		}
		items = append(items, SelfCheckItem{
			ID:     "au05_device",
			Label:  "AU05 硬件连接",
			Status: "pass",
			Detail: devDetail,
		})
	} else {
		hint := dev.ConnectionHint
		if hint == "" {
			hint = "未检测到 AU05，可插上接收器或切换虚拟模拟器"
		}
		items = append(items, SelfCheckItem{
			ID:     "au05_device",
			Label:  "AU05 硬件连接",
			Status: "warn",
			Detail: hint,
		})
	}

	return SelfCheckReport{
		CheckedAt:          time.Now().UTC(),
		FrontmostLatencyUs: frontUs,
		RunningLatencyUs:   runUs,
		Items:              items,
	}
}

// ExportConfig exports the complete persisted AppConfig and custom profiles as formatted JSON.
func (s *StudioService) ExportConfig() (string, error) {
	s.mu.Lock()
	err := s.saveConfigLocked()
	s.mu.Unlock()
	if err != nil {
		return "", err
	}

	data, err := s.store.ExportBundle()
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// ImportConfig validates and applies a portable JSON ConfigBundle to live studio state.
func (s *StudioService) ImportConfig(rawJSON string) (StudioState, error) {
	imported, err := s.store.ImportBundle([]byte(rawJSON))
	if err != nil {
		return s.GetSnapshot(), err
	}
	imported.Normalize()

	if err := s.targetMgr.SyncCustomProfiles(); err != nil {
		return s.GetSnapshot(), fmt.Errorf("reload custom profiles: %w", err)
	}
	s.targetMgr.ApplyConfig(&imported)
	s.actionEngine.SyncConfig(imported)

	s.mu.Lock()
	s.cfg = imported.Clone()
	themeFn := s.onThemeSync
	s.mu.Unlock()

	if themeFn != nil {
		themeFn(imported.Theme)
	}
	s.au05Mgr.SetLongPressThreshold(time.Duration(imported.Device.LongPressMs) * time.Millisecond)
	s.au05Mgr.SetDoublePressWindow(time.Duration(imported.Device.DoublePressMs) * time.Millisecond)
	s.invalidateHookCache()
	s.syncPersistedPrefsToVirtualDevice()
	s.markDirtyAndBroadcast()
	return s.GetSnapshot(), nil
}

// SetRoutingMode switches between "auto_follow" and "locked".
func (s *StudioService) SetRoutingMode(mode string) (StudioState, error) {
	rm := config.RoutingMode(mode)
	if rm != config.RoutingAutoFollow && rm != config.RoutingLocked {
		return s.GetSnapshot(), fmt.Errorf("invalid routing mode %q", mode)
	}
	s.targetMgr.SetRoutingMode(rm)
	s.mu.Lock()
	s.cfg.RoutingMode = rm
	s.cfg.LockedTarget = s.targetMgr.LockedTargetID()
	err := s.saveConfigLocked()
	s.mu.Unlock()
	s.markDirtyAndBroadcast()
	return s.GetSnapshot(), err
}

// SetAutoJumpOnKey toggles whether pressing keys automatically jumps to the active AI target
// (false = default Global Foreground Mode: keys act in-place on whichever app is frontmost).
func (s *StudioService) SetAutoJumpOnKey(enabled bool) (StudioState, error) {
	s.mu.Lock()
	s.cfg.AutoJumpOnKey = enabled
	err := s.saveConfigLocked()
	s.mu.Unlock()
	s.actionEngine.SyncAutoJumpOnKey(enabled)
	s.markDirtyAndBroadcast()
	return s.GetSnapshot(), err
}

// SetLockedTarget pins the active target and switches routing mode to locked.
func (s *StudioService) SetLockedTarget(targetID string) (StudioState, error) {
	if err := s.targetMgr.SetLockedTarget(targetID); err != nil {
		return s.GetSnapshot(), err
	}
	s.mu.Lock()
	s.cfg.RoutingMode = config.RoutingLocked
	s.cfg.LockedTarget = targetID
	err := s.saveConfigLocked()
	s.mu.Unlock()
	s.markDirtyAndBroadcast()
	if adapter, ok := s.targetMgr.Get(targetID); ok {
		s.notifyHUD("Vibe Key Studio", fmt.Sprintf("已锁定控制目标：%s", adapter.Name()))
	}
	return s.GetSnapshot(), err
}

// SetTargetEnabled enables or disables a target app for AU05 auto-follow and actions,
// persisting DisabledTargets and falling back cleanly if disabling the active/locked target.
func (s *StudioService) SetTargetEnabled(targetID string, enabled bool) (StudioState, error) {
	targetID = strings.TrimSpace(targetID)
	if err := s.targetMgr.SetTargetEnabled(targetID, enabled); err != nil {
		return s.GetSnapshot(), err
	}
	s.mu.Lock()
	s.cfg.SetTargetEnabled(targetID, enabled)
	s.cfg.LockedTarget = s.targetMgr.LockedTargetID()
	disabledCopy := append([]string(nil), s.cfg.DisabledTargets...)
	saveErr := s.saveConfigLocked()
	s.mu.Unlock()

	s.actionEngine.SyncDisabledTargets(disabledCopy)
	s.markDirtyAndBroadcast()
	return s.GetSnapshot(), saveErr
}

// SetTargetActionShortcut records a per-app shortcut override (or resets that action when keys is empty).
func (s *StudioService) SetTargetActionShortcut(targetID string, actionID string, keys []string) (StudioState, error) {
	targetID = strings.ToLower(strings.TrimSpace(targetID))
	actionID = strings.ToLower(strings.TrimSpace(actionID))
	if !s.targetMgr.HasTarget(targetID) {
		return s.GetSnapshot(), fmt.Errorf("unknown target %q", targetID)
	}
	if actionID == "" {
		return s.GetSnapshot(), fmt.Errorf("actionId is required")
	}
	s.mu.Lock()
	if err := s.cfg.SetShortcutOverride(targetID, actionID, keys); err != nil {
		s.mu.Unlock()
		return s.GetSnapshot(), err
	}
	overridesCopy := s.cfg.Clone().ShortcutOverrides
	saveErr := s.saveConfigLocked()
	s.mu.Unlock()

	s.actionEngine.SyncShortcutOverrides(overridesCopy)
	s.markDirtyAndBroadcast()
	return s.GetSnapshot(), saveErr
}

// ResetTargetShortcuts clears all per-app shortcut overrides for targetID, restoring built-in defaults.
func (s *StudioService) ResetTargetShortcuts(targetID string) (StudioState, error) {
	targetID = strings.ToLower(strings.TrimSpace(targetID))
	if !s.targetMgr.HasTarget(targetID) {
		return s.GetSnapshot(), fmt.Errorf("unknown target %q", targetID)
	}
	s.mu.Lock()
	s.cfg.ResetShortcutOverrides(targetID)
	overridesCopy := s.cfg.Clone().ShortcutOverrides
	saveErr := s.saveConfigLocked()
	s.mu.Unlock()

	s.actionEngine.SyncShortcutOverrides(overridesCopy)
	s.markDirtyAndBroadcast()
	return s.GetSnapshot(), saveErr
}

// CycleTarget cycles forward/backward across registered AI targets.
func (s *StudioService) CycleTarget(delta int) (StudioState, error) {
	nextID, err := s.targetMgr.CycleTarget(delta)
	if err != nil {
		return s.GetSnapshot(), err
	}
	s.mu.Lock()
	s.cfg.RoutingMode = config.RoutingLocked
	s.cfg.LockedTarget = nextID
	saveErr := s.saveConfigLocked()
	s.mu.Unlock()
	s.markDirtyAndBroadcast()
	return s.GetSnapshot(), saveErr
}

// FocusTarget activates a target window (and optionally locks routing onto it).
func (s *StudioService) FocusTarget(targetID string, lock bool) (StudioState, error) {
	if lock {
		if _, err := s.SetLockedTarget(targetID); err != nil {
			return s.GetSnapshot(), err
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	s.actionEngine.ExecuteAction(ctx, "ui", "目标选择", "聚焦", targets.ActionFocus, targetID, nil)
	s.markDirtyAndBroadcast()
	return s.GetSnapshot(), nil
}

// SaveCustomProfile creates or updates a user-defined JSON app profile.
// When input.ID is empty, spec.ID and HookEndpoint are left blank so config.ValidateProfile
// runs deriveProfileID (bundleId slug for Chinese names + "custom-" prefix for reserved built-in IDs).
func (s *StudioService) SaveCustomProfile(input CustomProfileInput) (StudioState, error) {
	id := strings.TrimSpace(input.ID)
	actions := input.Actions
	if actions == nil {
		actions = map[string]config.ActionSpec{}
	}
	if _, ok := actions[string(targets.ActionFocus)]; !ok {
		actions[string(targets.ActionFocus)] = config.ActionSpec{Type: "activate"}
	}
	spec := config.ProfileSpec{
		Version:     config.CurrentProfileVersion,
		ID:          id,
		Name:        strings.TrimSpace(input.Name),
		AccentColor: strings.TrimSpace(input.AccentColor),
		Match: config.MatchRule{
			BundleIDs:    input.BundleIDs,
			ProcessNames: input.ProcessNames,
		},
		Activation: config.ActivationConfig{
			ActivateBeforeAction: true,
			DelayMs:              60,
		},
		Actions: actions,
		Status: config.StatusConfig{
			Source:         "http_hook",
			IdleTimeoutSec: 300,
		},
	}
	if _, err := s.targetMgr.SaveCustomProfile(spec); err != nil {
		return s.GetSnapshot(), err
	}
	s.markDirtyAndBroadcast()
	return s.GetSnapshot(), nil
}

// DeleteCustomProfile removes a user-defined app profile.
func (s *StudioService) DeleteCustomProfile(targetID string) (StudioState, error) {
	if err := s.targetMgr.DeleteCustomProfile(targetID); err != nil {
		return s.GetSnapshot(), err
	}
	s.markDirtyAndBroadcast()
	return s.GetSnapshot(), nil
}

// InstallHook installs Vibe Key status hooks for antigravity / codex / claude-code / cursor.
func (s *StudioService) InstallHook(targetID string) (StudioState, error) {
	if _, err := s.hookInstaller.InstallHook(targetID); err != nil {
		return s.GetSnapshot(), err
	}
	s.invalidateHookCache()
	s.markDirtyAndBroadcast()
	return s.GetSnapshot(), nil
}

// UninstallHook removes Vibe Key status hooks for a target.
func (s *StudioService) UninstallHook(targetID string) (StudioState, error) {
	if _, err := s.hookInstaller.UninstallHook(targetID); err != nil {
		return s.GetSnapshot(), err
	}
	s.invalidateHookCache()
	s.markDirtyAndBroadcast()
	return s.GetSnapshot(), nil
}

// SimulateStatus injects a simulated live AgentStatus update for testing UI & context-smart keys.
func (s *StudioService) SimulateStatus(targetID string, status string, detail string) (StudioState, error) {
	targetID = strings.TrimSpace(targetID)
	if _, ok := s.targetMgr.Get(targetID); !ok {
		return s.GetSnapshot(), fmt.Errorf("unknown target %q", targetID)
	}
	st := targets.AgentStatus(strings.ToLower(strings.TrimSpace(status)))
	switch st {
	case targets.StatusOffline, targets.StatusIdle, targets.StatusRunning,
		targets.StatusWaitingApproval, targets.StatusDone, targets.StatusError:
	default:
		return s.GetSnapshot(), fmt.Errorf("invalid agent status %q", status)
	}
	snap := targets.StatusSnapshot{
		TargetID:  targetID,
		Status:    st,
		Detail:    detail,
		Source:    "manual",
		UpdatedAt: time.Now().UTC(),
	}
	s.mu.Lock()
	s.lastHookEventAt[targetID] = snap.UpdatedAt
	s.mu.Unlock()
	s.targetMgr.UpdateStatus(snap)
	s.actionEngine.RecordHookActivity(snap)
	s.markDirtyAndBroadcast()
	return s.GetSnapshot(), nil
}

// RequestAccessibility triggers the macOS Accessibility permission prompt.
func (s *StudioService) RequestAccessibility() (StudioState, error) {
	err := s.exec.RequestAccessibility()
	s.markDirtyAndBroadcast()
	return s.GetSnapshot(), err
}

// OpenSystemSettings opens macOS Privacy & Security settings for accessibility or input_monitoring.
func (s *StudioService) OpenSystemSettings(pane string) error {
	return s.exec.OpenSystemSettings(pane)
}

// SetTransportMode switches AU05 between "auto", "hardware", and "virtual".
func (s *StudioService) SetTransportMode(mode string) (StudioState, error) {
	s.actionEngine.ReleaseActivePTT(context.Background())
	tm := au05.TransportMode(strings.ToLower(strings.TrimSpace(mode)))
	if err := s.au05Mgr.SetMode(tm); err != nil {
		return s.GetSnapshot(), err
	}
	s.mu.Lock()
	s.cfg.Device.TransportMode = string(tm)
	err := s.saveConfigLocked()
	s.mu.Unlock()
	s.syncPersistedPrefsToVirtualDevice()
	s.markDirtyAndBroadcast()
	return s.GetSnapshot(), err
}

// ReconnectDevice reconnects the active AU05 transport and refreshes telemetry.
func (s *StudioService) ReconnectDevice() (StudioState, error) {
	err := s.au05Mgr.Reconnect()
	if err == nil {
		s.syncPersistedPrefsToVirtualDevice()
	}
	s.markDirtyAndBroadcast()
	return s.GetSnapshot(), err
}

// syncPersistedPrefsToVirtualDevice reapplies saved DevicePrefs whenever a fresh
// VirtualTransport instance connects (e.g. startup, mode switch, or reconnect)
// so user-configured standby/sleep/LED/brightness/NR settings do not revert.
func (s *StudioService) syncPersistedPrefsToVirtualDevice() {
	if s.au05Mgr.Virtual() == nil || !s.au05Mgr.State().Connected {
		return
	}
	s.mu.RLock()
	prefs := s.cfg.Device
	s.mu.RUnlock()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	_ = s.au05Mgr.SetStandbySeconds(ctx, prefs.StandbySec)
	_ = s.au05Mgr.SetSleepSeconds(ctx, prefs.SleepSec)
	_ = s.au05Mgr.SetBrightness(ctx, prefs.LEDBrightness)
	_ = s.au05Mgr.SetLEDMode(ctx, au05.LEDMode(ledModeCodeToString(prefs.LEDMode)))
	nr := prefs.MicNRLevel
	if nr > 2 {
		nr = 2
	}
	_ = s.au05Mgr.SetNoiseReduction(ctx, nr)
}

// SafeDisconnectDevice sends Software Offline synchronously and closes the AU05 handle.
func (s *StudioService) SafeDisconnectDevice() (StudioState, error) {
	s.actionEngine.ReleaseActivePTT(context.Background())
	err := s.au05Mgr.SafeDisconnect()
	s.markDirtyAndBroadcast()
	return s.GetSnapshot(), err
}

// UpdateDeviceSettings persists device preferences and applies them safely to connected AU05 hardware/virtual device.
func (s *StudioService) UpdateDeviceSettings(settings HardwareSettings) (StudioState, error) {
	if settings.MicNoiseReduction < 0 {
		settings.MicNoiseReduction = 0
	}
	if settings.MicNoiseReduction > 2 {
		settings.MicNoiseReduction = 2
	}
	if settings.LEDBrightness < 0 {
		settings.LEDBrightness = 0
	}
	if settings.LEDBrightness > 100 {
		settings.LEDBrightness = 100
	}

	s.mu.Lock()
	s.cfg.Device.StandbySec = settings.StandbySec
	s.cfg.Device.SleepSec = settings.SleepSec
	s.cfg.Device.MicNRLevel = uint8(settings.MicNoiseReduction)
	s.cfg.Device.LEDBrightness = uint8(settings.LEDBrightness)
	s.cfg.Device.LEDMode = ledModeStringToCode(settings.LEDMode)
	if settings.LongPressMs > 0 {
		lp := settings.LongPressMs
		if lp < 150 {
			lp = 150
		} else if lp > 1500 {
			lp = 1500
		}
		s.cfg.Device.LongPressMs = lp
	}
	if settings.DoublePressMs > 0 {
		dp := settings.DoublePressMs
		if dp < 150 {
			dp = 150
		} else if dp > 500 {
			dp = 500
		}
		s.cfg.Device.DoublePressMs = dp
	}
	if settings.ScrollStep > 0 {
		step := settings.ScrollStep
		if step > 12 {
			step = 12
		}
		s.cfg.Device.ScrollStep = step
	}
	s.cfg.Device.NaturalScroll = settings.NaturalScroll
	s.cfg.Normalize()
	devCopy := s.cfg.Device
	saveErr := s.saveConfigLocked()
	s.mu.Unlock()

	s.au05Mgr.SetLongPressThreshold(time.Duration(devCopy.LongPressMs) * time.Millisecond)
	s.au05Mgr.SetDoublePressWindow(time.Duration(devCopy.DoublePressMs) * time.Millisecond)
	s.actionEngine.SyncDevicePrefs(devCopy)

	var applyErr error
	if s.au05Mgr.State().Connected {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := s.au05Mgr.SetStandbySeconds(ctx, settings.StandbySec); err != nil && applyErr == nil {
			applyErr = err
		}
		if err := s.au05Mgr.SetSleepSeconds(ctx, settings.SleepSec); err != nil && applyErr == nil {
			applyErr = err
		}
		if err := s.au05Mgr.SetBrightness(ctx, uint8(settings.LEDBrightness)); err != nil && applyErr == nil {
			applyErr = err
		}
		if err := s.au05Mgr.SetLEDMode(ctx, au05.LEDMode(settings.LEDMode)); err != nil && applyErr == nil {
			applyErr = err
		}
		if err := s.au05Mgr.SetNoiseReduction(ctx, uint8(settings.MicNoiseReduction)); err != nil && applyErr == nil {
			applyErr = err
		}
	}

	s.markDirtyAndBroadcast()
	if saveErr != nil {
		return s.GetSnapshot(), saveErr
	}
	return s.GetSnapshot(), applyErr
}

// ClearActivities clears all activity entries from ActionEngine and UI feed.
func (s *StudioService) ClearActivities() StudioState {
	s.actionEngine.ClearActivities()
	s.mu.Lock()
	s.activitiesCleared = time.Now().UTC()
	s.mu.Unlock()
	s.markDirtyAndBroadcast()
	return s.GetSnapshot()
}

func ledModeCodeToString(code uint8) string {
	switch code {
	case 1:
		return string(au05.LEDModeAlwaysOn)
	case 2:
		return string(au05.LEDModeAlwaysOff)
	default:
		return string(au05.LEDModeWorking)
	}
}

func ledModeStringToCode(mode string) uint8 {
	switch au05.LEDMode(strings.ToLower(strings.TrimSpace(mode))) {
	case au05.LEDModeAlwaysOn:
		return 1
	case au05.LEDModeAlwaysOff:
		return 2
	default:
		return 0
	}
}
