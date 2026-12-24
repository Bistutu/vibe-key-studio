package targets

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const vibeKeyHookMarker = "/v1/hook/"

// HookServer runs a lightweight loopback HTTP server receiving real-time status webhooks
// from Antigravity, Codex, Claude Code, Cursor, Windsurf, and custom apps.
type HookServer struct {
	mu       sync.RWMutex
	port     int
	listener net.Listener
	srv      *http.Server
	onStatus func(StatusSnapshot)
}

// NewHookServer creates a HookServer bound to preferredPort (0 -> ephemeral).
func NewHookServer(preferredPort int, onStatus func(StatusSnapshot)) *HookServer {
	return &HookServer{
		port:     preferredPort,
		onStatus: onStatus,
	}
}

// Handler returns the HTTP handler serving /health, /v1/hook/{targetId}, and /hooks/{targetId}.
func (h *HookServer) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/health", h.handleHealth)
	mux.HandleFunc("/v1/hook/", h.handleHook)
	mux.HandleFunc("/hooks/", h.handleHook)
	return mux
}

// Start binds 127.0.0.1:<port> with graceful fallback (preferred..preferred+10, then :0)
// and begins serving /health, /v1/hook/{targetId}, and /hooks/{targetId}.
func (h *HookServer) Start() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.srv != nil {
		return nil
	}

	ln, actualPort, err := listenLoopbackWithFallback(h.port)
	if err != nil {
		return err
	}

	h.listener = ln
	h.port = actualPort
	h.srv = &http.Server{
		Handler:           h.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}

	go func() {
		_ = h.srv.Serve(ln)
	}()
	return nil
}

// Stop shuts down the loopback HTTP hook server gracefully.
func (h *HookServer) Stop(ctx context.Context) error {
	h.mu.Lock()
	srv := h.srv
	h.srv = nil
	h.listener = nil
	h.mu.Unlock()
	if srv == nil {
		return nil
	}
	return srv.Shutdown(ctx)
}

// Port returns the active listening TCP port.
func (h *HookServer) Port() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.port
}

// BaseURL returns "http://127.0.0.1:<port>".
func (h *HookServer) BaseURL() string {
	return fmt.Sprintf("http://127.0.0.1:%d", h.Port())
}

// EndpointFor returns the full webhook URL for a given target ID.
func (h *HookServer) EndpointFor(targetID string) string {
	return fmt.Sprintf("%s/v1/hook/%s", h.BaseURL(), targetID)
}

func listenLoopbackWithFallback(preferred int) (net.Listener, int, error) {
	if preferred > 0 {
		for offset := 0; offset <= 10; offset++ {
			p := preferred + offset
			if p > 65535 {
				break
			}
			ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", p))
			if err == nil {
				return ln, p, nil
			}
		}
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, 0, fmt.Errorf("listen loopback hook server: %w", err)
	}
	tcpAddr, ok := ln.Addr().(*net.TCPAddr)
	if !ok {
		_ = ln.Close()
		return nil, 0, errors.New("unexpected non-TCP listener address")
	}
	return ln, tcpAddr.Port, nil
}

func (h *HookServer) handleHealth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"ok":      true,
		"service": "vibe-key-studio",
		"port":    h.Port(),
	})
}

func (h *HookServer) handleHook(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost && r.Method != http.MethodPut {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	targetID := ""
	switch {
	case strings.HasPrefix(r.URL.Path, "/v1/hook/"):
		targetID = strings.TrimPrefix(r.URL.Path, "/v1/hook/")
	case strings.HasPrefix(r.URL.Path, "/hooks/"):
		targetID = strings.TrimPrefix(r.URL.Path, "/hooks/")
	}
	targetID = strings.Trim(strings.Split(targetID, "/")[0], " ")
	if targetID == "" {
		http.Error(w, "missing target id", http.StatusBadRequest)
		return
	}

	body, err := io.ReadAll(io.LimitReader(r.Body, 256*1024))
	if err != nil {
		http.Error(w, "read body failed", http.StatusBadRequest)
		return
	}

	snap := ParseHookPayload(targetID, body)
	if h.onStatus != nil {
		h.onStatus(snap)
	}

	// Always return fail-open 200 {} so agent hooks never block or stall.
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("{}"))
}

// ParseHookPayload normalizes payloads from Claude Code, Antigravity, Codex,
// Cursor, Windsurf, and generic custom webhooks into a unified StatusSnapshot.
func ParseHookPayload(targetID string, body []byte) StatusSnapshot {
	now := time.Now()
	snap := StatusSnapshot{
		TargetID:  targetID,
		Status:    StatusRunning,
		Source:    "hook",
		UpdatedAt: now,
	}

	trimmed := bytesTrimSpace(body)
	if len(trimmed) == 0 {
		return snap
	}

	var payload map[string]any
	if err := json.Unmarshal(trimmed, &payload); err != nil {
		snap.Detail = truncate(string(trimmed), 120)
		return snap
	}

	// 1. Direct normalized status field (custom webhooks / UI simulator / manual triggers).
	if rawStatus := firstString(payload, "status", "state"); rawStatus != "" {
		if st := normalizeAgentStatus(rawStatus); st != "" {
			snap.Status = st
			snap.Detail = firstString(payload, "detail", "message", "tool_name", "toolName")
			if src := firstString(payload, "source"); src != "" {
				snap.Source = src
			}
			return snap
		}
	}

	// 2. Lifecycle event names across Claude Code, Antigravity, Codex, Cursor, Windsurf.
	event := firstString(payload, "hook_event_name", "hookEventName", "event", "type")
	toolName := extractToolName(payload)
	detail := firstString(payload, "detail", "message", "notification", "title")
	if detail == "" {
		detail = toolName
	}

	switch strings.ToLower(strings.TrimSpace(event)) {
	case "sessionstart", "session_start", "sessionend", "session_end":
		snap.Status = StatusIdle
		snap.Detail = detail

	case "userpromptsubmit", "user_prompt_submit", "beforesubmitprompt",
		"preinvocation", "postinvocation",
		"pretooluse", "pre_tool_use", "posttooluse", "post_tool_use",
		"subagentstart", "turn_started":
		snap.Status = StatusRunning
		if detail != "" {
			snap.Detail = detail
		}

	case "permissionrequest", "permission_request":
		snap.Status = StatusWaitingApproval
		if detail != "" {
			snap.Detail = detail
		} else {
			snap.Detail = "等待授权确认"
		}

	case "notification":
		msg := strings.ToLower(firstString(payload, "message", "notification_type", "type", "title"))
		if strings.Contains(msg, "idle") {
			snap.Status = StatusIdle
		} else if strings.Contains(msg, "error") || strings.Contains(msg, "fail") {
			snap.Status = StatusError
		} else {
			snap.Status = StatusWaitingApproval
		}
		if detail != "" {
			snap.Detail = detail
		}

	case "stop", "afteragentresponse", "agent-turn-complete", "turn_completed", "subagentstop":
		term := strings.ToUpper(firstString(payload, "terminationReason", "termination_reason", "reason"))
		errStr := firstString(payload, "error", "errorMessage")
		switch {
		case errStr != "" || term == "ERROR" || term == "FAILED":
			snap.Status = StatusError
			if errStr != "" {
				snap.Detail = truncate(errStr, 120)
			} else {
				snap.Detail = term
			}
		case term == "USER_CANCELED" || term == "CANCELED" || term == "ABORTED":
			snap.Status = StatusIdle
			snap.Detail = "已取消"
		default:
			snap.Status = StatusDone
			snap.Detail = detail
		}

	default:
		if errStr := firstString(payload, "error", "errorMessage"); errStr != "" {
			snap.Status = StatusError
			snap.Detail = truncate(errStr, 120)
		} else if detail != "" {
			snap.Detail = truncate(detail, 120)
		}
	}

	return snap
}

func normalizeAgentStatus(raw string) AgentStatus {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "offline":
		return StatusOffline
	case "idle", "ready":
		return StatusIdle
	case "running", "working", "busy", "streaming", "thinking":
		return StatusRunning
	case "waiting_approval", "waiting", "approval", "pending_approval", "needs_input":
		return StatusWaitingApproval
	case "done", "completed", "complete", "finished":
		return StatusDone
	case "error", "failed":
		return StatusError
	default:
		return ""
	}
}

func extractToolName(payload map[string]any) string {
	if s := firstString(payload, "tool_name", "toolName", "tool"); s != "" {
		return s
	}
	if tc, ok := payload["toolCall"].(map[string]any); ok {
		if s := firstString(tc, "name", "toolName", "tool"); s != "" {
			return s
		}
	}
	return ""
}

func firstString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k]; ok {
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
	}
	return ""
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max]
}

func bytesTrimSpace(b []byte) []byte {
	return []byte(strings.TrimSpace(string(b)))
}

// HookTargetStatus describes whether Vibe Key hooks are installed for a given AI tool.
type HookTargetStatus struct {
	TargetID    string `json:"targetId"`
	Name        string `json:"name"`
	ConfigPath  string `json:"configPath"`
	Installed   bool   `json:"installed"`
	ConfigFound bool   `json:"configFound"`
	HookURL     string `json:"hookUrl"`
	Method      string `json:"method"` // "http" | "command"
	Notes       string `json:"notes,omitempty"`
}

// HookInstaller safely checks, installs, and uninstalls Vibe Key status hooks
// into Antigravity, Codex, Claude Code, and Cursor config files with .bak backups.
type HookInstaller struct {
	homeDir string
	baseURL func() string
}

// NewHookInstaller constructs a HookInstaller rooted at homeDir (or os.UserHomeDir if empty).
func NewHookInstaller(homeDir string, baseURL func() string) (*HookInstaller, error) {
	if strings.TrimSpace(homeDir) == "" {
		var err error
		homeDir, err = os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("resolve home dir: %w", err)
		}
	}
	if baseURL == nil {
		baseURL = func() string { return "http://127.0.0.1:17865" }
	}
	return &HookInstaller{homeDir: homeDir, baseURL: baseURL}, nil
}

type hookSpecDef struct {
	TargetID string
	Name     string
	RelPath  string
	Method   string // "http" | "command"
	Notes    string
}

func (hi *HookInstaller) specs() []hookSpecDef {
	return []hookSpecDef{
		{
			TargetID: "antigravity",
			Name:     "Antigravity",
			RelPath:  filepath.Join(".gemini", "config", "hooks.json"),
			Method:   "command",
			Notes:    "全局 Hooks（fail-open，2s 超时），实时上报 running / waiting_approval / done / error",
		},
		{
			TargetID: "codex",
			Name:     "Codex",
			RelPath:  filepath.Join(".codex", "hooks.json"),
			Method:   "command",
			Notes:    "Codex Hooks（首次需在 Codex 中执行 /hooks 信任）",
		},
		{
			TargetID: "claude-code",
			Name:     "Claude Code / Desktop Code Tab",
			RelPath:  filepath.Join(".claude", "settings.json"),
			Method:   "http",
			Notes:    "原生异步 HTTP Hooks（零子进程开销，同时覆盖 Claude Code CLI 与 Claude Desktop Code Tab）",
		},
		{
			TargetID: "cursor",
			Name:     "Cursor",
			RelPath:  filepath.Join(".cursor", "hooks.json"),
			Method:   "command",
			Notes:    "Cursor Agent Lifecycle Hooks（beforeSubmitPrompt / preToolUse / afterAgentResponse / stop）",
		},
	}
}

func (hi *HookInstaller) findSpec(targetID string) (hookSpecDef, bool) {
	for _, s := range hi.specs() {
		if s.TargetID == targetID {
			return s, true
		}
	}
	return hookSpecDef{}, false
}

// CheckHooks inspects installation status for all supported built-in hook targets.
func (hi *HookInstaller) CheckHooks() []HookTargetStatus {
	base := strings.TrimRight(hi.baseURL(), "/")
	specs := hi.specs()
	out := make([]HookTargetStatus, 0, len(specs))

	for _, s := range specs {
		cfgPath := filepath.Join(hi.homeDir, s.RelPath)
		hookURL := fmt.Sprintf("%s/v1/hook/%s", base, s.TargetID)
		st := HookTargetStatus{
			TargetID:   s.TargetID,
			Name:       s.Name,
			ConfigPath: cfgPath,
			HookURL:    hookURL,
			Method:     s.Method,
			Notes:      s.Notes,
		}
		if data, err := os.ReadFile(cfgPath); err == nil {
			st.ConfigFound = true
			marker := vibeKeyHookMarker + s.TargetID
			st.Installed = strings.Contains(string(data), marker)
		}
		out = append(out, st)
	}
	return out
}

// InstallHook idempotently merges Vibe Key status hooks into the target's config file,
// creating a timestamped .bak backup before overwriting any existing file.
func (hi *HookInstaller) InstallHook(targetID string) (HookTargetStatus, error) {
	spec, ok := hi.findSpec(targetID)
	if !ok {
		return HookTargetStatus{}, fmt.Errorf("hook installer does not support target %q", targetID)
	}
	cfgPath := filepath.Join(hi.homeDir, spec.RelPath)
	hookURL := fmt.Sprintf("%s/v1/hook/%s", strings.TrimRight(hi.baseURL(), "/"), spec.TargetID)
	marker := vibeKeyHookMarker + spec.TargetID

	root, existed, err := readJSONObjectOrEmpty(cfgPath)
	if err != nil {
		return HookTargetStatus{}, fmt.Errorf("read existing %s: %w", cfgPath, err)
	}

	if existed {
		if err := createBackupFile(cfgPath); err != nil {
			return HookTargetStatus{}, fmt.Errorf("backup %s: %w", cfgPath, err)
		}
	}

	switch targetID {
	case "claude-code":
		mergeMatcherHooks(root,
			[]string{"SessionStart", "UserPromptSubmit", "PreToolUse", "PostToolUse", "PermissionRequest", "Notification", "Stop", "SessionEnd"},
			marker,
			map[string]any{
				"matcher": "",
				"hooks": []any{
					map[string]any{
						"type":    "http",
						"url":     hookURL,
						"async":   true,
						"timeout": 2,
					},
				},
			},
		)

	case "antigravity":
		cmd := buildFailOpenCurlCommand(hookURL)
		mergeMatcherHooks(root,
			[]string{"SessionStart", "PreInvocation", "PreToolUse", "PostToolUse", "PostInvocation", "Stop"},
			marker,
			map[string]any{
				"matcher": "*",
				"hooks": []any{
					map[string]any{
						"type":    "command",
						"command": cmd,
						"timeout": 2,
					},
				},
			},
		)

	case "codex":
		cmd := buildFailOpenCurlCommand(hookURL)
		mergeMatcherHooks(root,
			[]string{"SessionStart", "UserPromptSubmit", "PreToolUse", "PostToolUse", "PermissionRequest", "Stop"},
			marker,
			map[string]any{
				"matcher": "",
				"hooks": []any{
					map[string]any{
						"type":    "command",
						"command": cmd,
						"timeout": 2,
					},
				},
			},
		)

	case "cursor":
		if _, ok := root["version"]; !ok {
			root["version"] = 1
		}
		cmd := buildFailOpenCurlCommand(hookURL)
		mergeCursorHooks(root,
			[]string{"beforeSubmitPrompt", "preToolUse", "afterAgentResponse", "stop"},
			marker,
			map[string]any{
				"command":    cmd,
				"failClosed": false,
				"timeout":    2,
			},
		)
	}

	if err := writeJSONObjectAtomic(cfgPath, root); err != nil {
		return HookTargetStatus{}, err
	}

	return HookTargetStatus{
		TargetID:    spec.TargetID,
		Name:        spec.Name,
		ConfigPath:  cfgPath,
		Installed:   true,
		ConfigFound: true,
		HookURL:     hookURL,
		Method:      spec.Method,
		Notes:       spec.Notes,
	}, nil
}

// UninstallHook removes only Vibe Key's hook entries from the target's config file,
// preserving all other user settings and hooks.
func (hi *HookInstaller) UninstallHook(targetID string) (HookTargetStatus, error) {
	spec, ok := hi.findSpec(targetID)
	if !ok {
		return HookTargetStatus{}, fmt.Errorf("hook installer does not support target %q", targetID)
	}
	cfgPath := filepath.Join(hi.homeDir, spec.RelPath)
	hookURL := fmt.Sprintf("%s/v1/hook/%s", strings.TrimRight(hi.baseURL(), "/"), spec.TargetID)
	marker := vibeKeyHookMarker + spec.TargetID

	root, existed, err := readJSONObjectOrEmpty(cfgPath)
	if err != nil {
		return HookTargetStatus{}, err
	}
	if !existed {
		return HookTargetStatus{
			TargetID:    spec.TargetID,
			Name:        spec.Name,
			ConfigPath:  cfgPath,
			Installed:   false,
			ConfigFound: false,
			HookURL:     hookURL,
			Method:      spec.Method,
			Notes:       spec.Notes,
		}, nil
	}

	if err := createBackupFile(cfgPath); err != nil {
		return HookTargetStatus{}, err
	}

	if hooksMap, ok := root["hooks"].(map[string]any); ok {
		for ev, rawList := range hooksMap {
			list, ok := rawList.([]any)
			if !ok {
				continue
			}
			filtered := make([]any, 0, len(list))
			for _, entry := range list {
				if !entryContainsMarker(entry, marker) {
					filtered = append(filtered, entry)
				}
			}
			hooksMap[ev] = filtered
		}
	}

	if err := writeJSONObjectAtomic(cfgPath, root); err != nil {
		return HookTargetStatus{}, err
	}

	return HookTargetStatus{
		TargetID:    spec.TargetID,
		Name:        spec.Name,
		ConfigPath:  cfgPath,
		Installed:   false,
		ConfigFound: true,
		HookURL:     hookURL,
		Method:      spec.Method,
		Notes:       spec.Notes,
	}, nil
}

func buildFailOpenCurlCommand(hookURL string) string {
	return fmt.Sprintf(`curl -sS --max-time 1 -X POST -H "Content-Type: application/json" --data-binary @- %q >/dev/null 2>&1 || true; printf '{}'`, hookURL)
}

func mergeMatcherHooks(root map[string]any, events []string, marker string, entry map[string]any) {
	hooksMap, ok := root["hooks"].(map[string]any)
	if !ok || hooksMap == nil {
		hooksMap = map[string]any{}
		root["hooks"] = hooksMap
	}
	for _, ev := range events {
		var list []any
		if existing, ok := hooksMap[ev].([]any); ok {
			list = existing
		}
		replaced := false
		for i, item := range list {
			if entryContainsMarker(item, marker) {
				list[i] = deepCopyMap(entry)
				replaced = true
				break
			}
		}
		if !replaced {
			list = append(list, deepCopyMap(entry))
		}
		hooksMap[ev] = list
	}
}

func mergeCursorHooks(root map[string]any, events []string, marker string, entry map[string]any) {
	hooksMap, ok := root["hooks"].(map[string]any)
	if !ok || hooksMap == nil {
		hooksMap = map[string]any{}
		root["hooks"] = hooksMap
	}
	for _, ev := range events {
		var list []any
		if existing, ok := hooksMap[ev].([]any); ok {
			list = existing
		}
		replaced := false
		for i, item := range list {
			if entryContainsMarker(item, marker) {
				list[i] = deepCopyMap(entry)
				replaced = true
				break
			}
		}
		if !replaced {
			list = append(list, deepCopyMap(entry))
		}
		hooksMap[ev] = list
	}
}

func entryContainsMarker(entry any, marker string) bool {
	raw, err := json.Marshal(entry)
	if err != nil {
		return false
	}
	return strings.Contains(string(raw), marker)
}

func deepCopyMap(in map[string]any) map[string]any {
	raw, err := json.Marshal(in)
	if err != nil {
		return in
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return in
	}
	return out
}

func readJSONObjectOrEmpty(path string) (map[string]any, bool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return map[string]any{}, false, nil
		}
		return nil, false, err
	}
	if len(bytesTrimSpace(data)) == 0 {
		return map[string]any{}, true, nil
	}
	var obj map[string]any
	if err := json.Unmarshal(data, &obj); err != nil {
		return nil, true, fmt.Errorf("invalid JSON in %s: %w", path, err)
	}
	if obj == nil {
		obj = map[string]any{}
	}
	return obj, true, nil
}

func createBackupFile(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	bakPath := fmt.Sprintf("%s.vibe-key.%s.bak", path, time.Now().Format("20060102-150405"))
	return os.WriteFile(bakPath, data, 0o600)
}

func writeJSONObjectAtomic(path string, obj map[string]any) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create dir %s: %w", dir, err)
	}
	data, err := json.MarshalIndent(obj, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal json: %w", err)
	}
	data = append(data, '\n')
	tmp, err := os.CreateTemp(dir, ".vibe-key-hook-*")
	if err != nil {
		return err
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
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}
