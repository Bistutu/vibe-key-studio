package targets

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	vibeKeyHookMarker  = "/v1/hook/"
	maxHookBodyBytes   = 256 * 1024
	maxHookBackupsKept = 5
)

var validHookTargetIDRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// HookServer runs a lightweight loopback HTTP server receiving real-time status webhooks
// from Antigravity, Codex, Claude Code, Cursor, Windsurf, and custom apps.
type HookServer struct {
	mu              sync.RWMutex
	port            int
	listener        net.Listener
	srv             *http.Server
	onStatus        func(StatusSnapshot)
	targetValidator func(string) bool
}

// NewHookServer creates a HookServer bound to preferredPort (0 -> ephemeral).
func NewHookServer(preferredPort int, onStatus func(StatusSnapshot)) *HookServer {
	return &HookServer{
		port:     preferredPort,
		onStatus: onStatus,
	}
}

// WithTargetValidator restricts accepted webhook target IDs (e.g. TargetManager.HasTarget)
// to prevent unbounded status-map growth from arbitrary/unregistered target paths.
func (h *HookServer) WithTargetValidator(fn func(string) bool) *HookServer {
	h.mu.Lock()
	h.targetValidator = fn
	h.mu.Unlock()
	return h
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
	if h.srv != nil {
		h.mu.Unlock()
		return nil
	}

	ln, actualPort, err := listenLoopbackWithFallback(h.port)
	if err != nil {
		h.mu.Unlock()
		return err
	}

	srv := &http.Server{
		Handler:           h.Handler(),
		ReadHeaderTimeout: 3 * time.Second,
		ReadTimeout:       5 * time.Second,
		WriteTimeout:      5 * time.Second,
		IdleTimeout:       30 * time.Second,
	}
	h.listener = ln
	h.port = actualPort
	h.srv = srv
	h.mu.Unlock()

	go func(s *http.Server, l net.Listener) {
		_ = s.Serve(l)
	}(srv, ln)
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
	if isCrossOriginBrowserRequest(r) {
		http.Error(w, "forbidden cross-origin request", http.StatusForbidden)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"ok":      true,
		"service": "vibe-key-studio",
		"port":    h.Port(),
	})
}

func isCrossOriginBrowserRequest(r *http.Request) bool {
	if strings.TrimSpace(r.Header.Get("Origin")) != "" {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site"))) {
	case "cross-site", "same-site":
		return true
	}
	return false
}

func (h *HookServer) handleHook(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost && r.Method != http.MethodPut {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	// Block browser CORS simple-request CSRF (e.g. fetch(..., {mode: "no-cors"})).
	if isCrossOriginBrowserRequest(r) {
		http.Error(w, "cross-origin hook request forbidden", http.StatusForbidden)
		return
	}

	targetID := ""
	switch {
	case strings.HasPrefix(r.URL.Path, "/v1/hook/"):
		targetID = strings.TrimPrefix(r.URL.Path, "/v1/hook/")
	case strings.HasPrefix(r.URL.Path, "/hooks/"):
		targetID = strings.TrimPrefix(r.URL.Path, "/hooks/")
	}
	targetID = strings.ToLower(strings.Trim(strings.Split(targetID, "/")[0], " "))
	if targetID == "" || !validHookTargetIDRe.MatchString(targetID) {
		http.Error(w, "invalid target id", http.StatusBadRequest)
		return
	}

	h.mu.RLock()
	validator := h.targetValidator
	onStatus := h.onStatus
	h.mu.RUnlock()

	if validator != nil && !validator(targetID) {
		http.Error(w, "unknown target id", http.StatusNotFound)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxHookBodyBytes)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			http.Error(w, "request body too large", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "read body failed", http.StatusBadRequest)
		return
	}

	snap := ParseHookPayload(targetID, body)
	if onStatus != nil {
		onStatus(snap)
	}

	// Always return fail-open 200 {} so agent hooks never block or stall.
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("{}"))
}

// ParseHookPayload normalizes payloads from Claude Code, Antigravity, Codex,
// Cursor, Windsurf, and generic custom webhooks into a unified StatusSnapshot.
// Source is always forced to "hook" and Detail is safely truncated by UTF-8 runes.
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
		snap.Detail = truncateRunes(string(trimmed), 120)
		return snap
	}

	// 1. Direct normalized status field (custom webhooks / UI simulator / manual triggers).
	if rawStatus := firstString(payload, "status", "state"); rawStatus != "" {
		if st := normalizeAgentStatus(rawStatus); st != "" {
			snap.Status = st
			snap.Detail = truncateRunes(firstString(payload, "detail", "message", "tool_name", "toolName"), 120)
			snap.Source = "hook"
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
		snap.Detail = truncateRunes(detail, 120)

	case "userpromptsubmit", "user_prompt_submit", "beforesubmitprompt",
		"preinvocation", "postinvocation",
		"pretooluse", "pre_tool_use", "posttooluse", "post_tool_use",
		"subagentstart", "turn_started":
		snap.Status = StatusRunning
		if detail != "" {
			snap.Detail = truncateRunes(detail, 120)
		}

	case "permissionrequest", "permission_request":
		snap.Status = StatusWaitingApproval
		if detail != "" {
			snap.Detail = truncateRunes(detail, 120)
		} else {
			snap.Detail = "等待授权确认"
		}

	case "notification":
		msg := strings.ToLower(strings.Join([]string{
			firstString(payload, "notification_type"),
			firstString(payload, "type"),
			firstString(payload, "title"),
			firstString(payload, "message"),
			firstString(payload, "detail"),
		}, " "))
		switch {
		case isApprovalNotification(msg):
			snap.Status = StatusWaitingApproval
		case strings.Contains(msg, "error") || strings.Contains(msg, "fail") || strings.Contains(msg, "错误") || strings.Contains(msg, "失败"):
			snap.Status = StatusError
		default:
			snap.Status = StatusIdle
		}
		if detail != "" {
			snap.Detail = truncateRunes(detail, 120)
		}

	case "stop", "afteragentresponse", "agent-turn-complete", "turn_completed", "subagentstop":
		term := strings.ToUpper(firstString(payload, "terminationReason", "termination_reason", "reason"))
		errStr := firstString(payload, "error", "errorMessage")
		switch {
		case errStr != "" || term == "ERROR" || term == "FAILED":
			snap.Status = StatusError
			if errStr != "" {
				snap.Detail = truncateRunes(errStr, 120)
			} else {
				snap.Detail = truncateRunes(term, 120)
			}
		case term == "USER_CANCELED" || term == "CANCELED" || term == "ABORTED":
			snap.Status = StatusIdle
			snap.Detail = "已取消"
		default:
			snap.Status = StatusDone
			snap.Detail = truncateRunes(detail, 120)
		}

	default:
		if errStr := firstString(payload, "error", "errorMessage"); errStr != "" {
			snap.Status = StatusError
			snap.Detail = truncateRunes(errStr, 120)
		} else if detail != "" {
			snap.Detail = truncateRunes(detail, 120)
		}
	}

	snap.Source = "hook"
	return snap
}

func isApprovalNotification(lowerMsg string) bool {
	keywords := []string{
		"permission", "approv", "confirm", "allow", "authorize",
		"needs_input", "needs input", "user_input", "user input",
		"awaiting", "question", "授权", "审批", "确认", "批准", "权限",
	}
	for _, kw := range keywords {
		if strings.Contains(lowerMsg, kw) {
			return true
		}
	}
	return false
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

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || len(s) <= maxRunes {
		return s
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes])
}

func bytesTrimSpace(b []byte) []byte {
	return bytes.TrimSpace(b)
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
	mu      sync.Mutex
	homeDir string
	baseURL func() string
}

var backupSeq atomic.Uint64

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
// Validates JSON structure and exact current hookURL (including port).
func (hi *HookInstaller) CheckHooks() []HookTargetStatus {
	hi.mu.Lock()
	defer hi.mu.Unlock()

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
		root, _, existed, err := readJSONObjectOrEmpty(cfgPath)
		st.ConfigFound = existed
		if existed && err == nil {
			if hooksVal, ok := root["hooks"]; ok {
				st.Installed = entryContainsMarker(hooksVal, hookURL)
			}
		}
		out = append(out, st)
	}
	return out
}

// InstallHook idempotently merges Vibe Key status hooks into the target's config file,
// preserving symlink targets & file permissions and creating a unique timestamped .bak backup.
func (hi *HookInstaller) InstallHook(targetID string) (HookTargetStatus, error) {
	hi.mu.Lock()
	defer hi.mu.Unlock()

	spec, ok := hi.findSpec(targetID)
	if !ok {
		return HookTargetStatus{}, fmt.Errorf("hook installer does not support target %q", targetID)
	}
	cfgPath := filepath.Join(hi.homeDir, spec.RelPath)
	hookURL := fmt.Sprintf("%s/v1/hook/%s", strings.TrimRight(hi.baseURL(), "/"), spec.TargetID)
	marker := vibeKeyHookMarker + spec.TargetID

	writePath, perm, err := resolveSymlinkTarget(cfgPath)
	if err != nil {
		return HookTargetStatus{}, fmt.Errorf("resolve %s: %w", cfgPath, err)
	}

	root, rawBytes, existed, err := readJSONObjectOrEmpty(writePath)
	if err != nil {
		return HookTargetStatus{}, fmt.Errorf("read existing %s: %w", cfgPath, err)
	}

	// Refuse clobbering a non-object root["hooks"] value.
	if existingHooks, present := root["hooks"]; present && existingHooks != nil {
		if _, isMap := existingHooks.(map[string]any); !isMap {
			return HookTargetStatus{}, fmt.Errorf("cannot install hooks into %s: existing \"hooks\" field is not a JSON object", cfgPath)
		}
	}

	if existed && len(rawBytes) > 0 {
		if err := createBackupFromBytes(writePath, rawBytes); err != nil {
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
			[]string{"SessionStart", "PreInvocation", "PreToolUse", "PostToolUse", "PostInvocation", "PermissionRequest", "Stop"},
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

	if err := writeJSONObjectAtomic(writePath, root, perm); err != nil {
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
// preserving shared outer matchers, unrelated user hooks, symlinks, and file permissions.
func (hi *HookInstaller) UninstallHook(targetID string) (HookTargetStatus, error) {
	hi.mu.Lock()
	defer hi.mu.Unlock()

	spec, ok := hi.findSpec(targetID)
	if !ok {
		return HookTargetStatus{}, fmt.Errorf("hook installer does not support target %q", targetID)
	}
	cfgPath := filepath.Join(hi.homeDir, spec.RelPath)
	hookURL := fmt.Sprintf("%s/v1/hook/%s", strings.TrimRight(hi.baseURL(), "/"), spec.TargetID)
	marker := vibeKeyHookMarker + spec.TargetID

	writePath, perm, err := resolveSymlinkTarget(cfgPath)
	if err != nil {
		return HookTargetStatus{}, err
	}

	root, rawBytes, existed, err := readJSONObjectOrEmpty(writePath)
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

	if existingHooks, present := root["hooks"]; present && existingHooks != nil {
		if _, isMap := existingHooks.(map[string]any); !isMap {
			return HookTargetStatus{}, fmt.Errorf("cannot uninstall hooks from %s: existing \"hooks\" field is not a JSON object", cfgPath)
		}
	}

	if len(rawBytes) > 0 {
		if err := createBackupFromBytes(writePath, rawBytes); err != nil {
			return HookTargetStatus{}, err
		}
	}

	if hooksMap, ok := root["hooks"].(map[string]any); ok {
		for ev, rawList := range hooksMap {
			list, ok := rawList.([]any)
			if !ok {
				continue
			}
			filtered := make([]any, 0, len(list))
			for _, entry := range list {
				if matcherObj, isMap := entry.(map[string]any); isMap {
					if innerHooks, hasInner := matcherObj["hooks"].([]any); hasInner {
						keptInner := make([]any, 0, len(innerHooks))
						for _, ih := range innerHooks {
							if !entryContainsMarker(ih, marker) {
								keptInner = append(keptInner, ih)
							}
						}
						if len(keptInner) > 0 {
							matcherObj["hooks"] = keptInner
							filtered = append(filtered, matcherObj)
						}
						continue
					}
				}
				if !entryContainsMarker(entry, marker) {
					filtered = append(filtered, entry)
				}
			}
			if len(filtered) == 0 {
				delete(hooksMap, ev)
			} else {
				hooksMap[ev] = filtered
			}
		}
	}

	if err := writeJSONObjectAtomic(writePath, root, perm); err != nil {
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
	replacementHooks, _ := entry["hooks"].([]any)

	for _, ev := range events {
		var list []any
		if existing, ok := hooksMap[ev].([]any); ok {
			list = existing
		}

		// Scan ALL matcher entries and ALL inner hooks so any duplicate legacy Vibe Key
		// entries are deduplicated cleanly while preserving unrelated user hooks.
		replaced := false
		deduped := make([]any, 0, len(list)+1)
		for _, item := range list {
			if matcherObj, isMap := item.(map[string]any); isMap {
				if innerHooks, hasInner := matcherObj["hooks"].([]any); hasInner {
					keptInner := make([]any, 0, len(innerHooks))
					for _, ih := range innerHooks {
						if entryContainsMarker(ih, marker) {
							if !replaced && len(replacementHooks) > 0 {
								keptInner = append(keptInner, deepCopyAny(replacementHooks[0]))
								replaced = true
							}
							continue
						}
						keptInner = append(keptInner, ih)
					}
					if len(keptInner) > 0 {
						matcherObj["hooks"] = keptInner
						deduped = append(deduped, matcherObj)
					}
					continue
				}
			}
			if entryContainsMarker(item, marker) {
				if !replaced {
					deduped = append(deduped, deepCopyMap(entry))
					replaced = true
				}
				continue
			}
			deduped = append(deduped, item)
		}
		if !replaced {
			deduped = append(deduped, deepCopyMap(entry))
		}
		hooksMap[ev] = deduped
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
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var out map[string]any
	if err := dec.Decode(&out); err != nil {
		return in
	}
	return out
}

func deepCopyAny(in any) any {
	raw, err := json.Marshal(in)
	if err != nil {
		return in
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var out any
	if err := dec.Decode(&out); err != nil {
		return in
	}
	return out
}

func resolveSymlinkTarget(path string) (string, os.FileMode, error) {
	info, err := os.Lstat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return path, 0o600, nil
		}
		return "", 0, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		resolved, evalErr := filepath.EvalSymlinks(path)
		if evalErr == nil {
			perm := os.FileMode(0o600)
			if targetInfo, statErr := os.Stat(resolved); statErr == nil {
				perm = targetInfo.Mode().Perm()
			}
			return resolved, perm, nil
		}
		// Dangling symlink: resolve one link hop so writing creates the target file rather than replacing the symlink.
		linkDest, readErr := os.Readlink(path)
		if readErr != nil {
			return "", 0, readErr
		}
		if !filepath.IsAbs(linkDest) {
			linkDest = filepath.Join(filepath.Dir(path), linkDest)
		}
		return filepath.Clean(linkDest), 0o600, nil
	}
	return path, info.Mode().Perm(), nil
}

func readJSONObjectOrEmpty(path string) (map[string]any, []byte, bool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return map[string]any{}, nil, false, nil
		}
		return nil, nil, false, err
	}
	if len(bytesTrimSpace(data)) == 0 {
		return map[string]any{}, data, true, nil
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var obj map[string]any
	if err := dec.Decode(&obj); err != nil {
		return nil, data, true, fmt.Errorf("invalid JSON in %s: %w", path, err)
	}
	if obj == nil {
		obj = map[string]any{}
	}
	return obj, data, true, nil
}

func createBackupFromBytes(path string, data []byte) error {
	seq := backupSeq.Add(1)
	bakPath := fmt.Sprintf("%s.vibe-key.%s-%04d.bak", path, time.Now().Format("20060102-150405.000000000"), seq%10000)
	if err := os.WriteFile(bakPath, data, 0o600); err != nil {
		return err
	}
	pruneBackups(path, maxHookBackupsKept)
	return nil
}

func pruneBackups(path string, keep int) {
	if keep <= 0 {
		return
	}
	dir := filepath.Dir(path)
	prefix := filepath.Base(path) + ".vibe-key."
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	var backups []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasPrefix(e.Name(), prefix) && strings.HasSuffix(e.Name(), ".bak") {
			backups = append(backups, e.Name())
		}
	}
	if len(backups) <= keep {
		return
	}
	sort.Strings(backups)
	for _, old := range backups[:len(backups)-keep] {
		_ = os.Remove(filepath.Join(dir, old))
	}
}

func writeJSONObjectAtomic(path string, obj map[string]any, perm os.FileMode) error {
	if perm == 0 {
		perm = 0o600
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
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
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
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
