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
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	vibeKeyHookMarker  = "/v1/hook/"
	maxHookBodyBytes   = 256 * 1024
	maxHookBackupsKept = 5
)

var validHookTargetIDRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// HookServer 运行仅监听回环地址的轻量 HTTP 服务，接收各 AI 编程助手的实时状态回调。
type HookServer struct {
	mu              sync.RWMutex
	port            int
	listener        net.Listener
	srv             *http.Server
	onStatus        func(StatusSnapshot)
	targetValidator func(string) bool
}

// NewHookServer 创建绑定到首选端口（0 表示系统分配临时端口）的 HookServer 实例。
func NewHookServer(preferredPort int, onStatus func(StatusSnapshot)) *HookServer {
	return &HookServer{
		port:     preferredPort,
		onStatus: onStatus,
	}
}

// WithTargetValidator 设置目标 ID 白名单校验器（如 TargetManager.HasTarget），防止非法路径污染状态表。
func (h *HookServer) WithTargetValidator(fn func(string) bool) *HookServer {
	h.mu.Lock()
	h.targetValidator = fn
	h.mu.Unlock()
	return h
}

// Handler 返回挂载 /health、/v1/hook/、/hooks/ 与 /hook/（兼容别名，Bug #3 修复）的路由处理器。
func (h *HookServer) Handler() http.Handler {
	// Step 1: 注册健康检查以及三组 Webhook 路径前缀。
	mux := http.NewServeMux()
	mux.HandleFunc("/health", h.handleHealth)
	mux.HandleFunc("/v1/hook/", h.handleHook)
	mux.HandleFunc("/hooks/", h.handleHook)
	mux.HandleFunc("/hook/", h.handleHook)
	return mux
}

// Start 在 127.0.0.1 上绑定端口（冲突时顺延回退至 :0）并异步启动 HTTP 服务。
func (h *HookServer) Start() error {
	// Step 1: 幂等检查并绑定本地回环监听套接字。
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
	// Step 2: 配置安全超时参数并在后台协程开始服务。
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

// Stop 优雅关闭本地回环 HookServer 并释放监听句柄。
func (h *HookServer) Stop(ctx context.Context) error {
	// Step 1: 在锁内摘除服务器指针后于锁外执行 Shutdown。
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

// Port 返回当前实际监听的 TCP 端口号。
func (h *HookServer) Port() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.port
}

// BaseURL 返回本地回环基础地址（形如 http://127.0.0.1:<port>）。
func (h *HookServer) BaseURL() string {
	return fmt.Sprintf("http://127.0.0.1:%d", h.Port())
}

// EndpointFor 返回指定目标对应的标准 Webhook 完整地址。
func (h *HookServer) EndpointFor(targetID string) string {
	return fmt.Sprintf("%s/v1/hook/%s", h.BaseURL(), targetID)
}

// listenLoopbackWithFallback 尝试在 preferred..preferred+10 依次绑定 127.0.0.1，失败则回退到随机端口 :0。
func listenLoopbackWithFallback(preferred int) (net.Listener, int, error) {
	// Step 1: 尝试首选端口及后续 10 个连续偏移端口。
	if preferred > 0 {
		for offset := 0; offset <= 10; offset++ {
			p := preferred + offset
			if p > 65535 {
				break
			}
			if ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", p)); err == nil {
				return ln, p, nil
			}
		}
	}
	// Step 2: 全部被占用时回退系统临时端口并解析实际端口号。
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

// handleHealth 响应 /health 健康检查并拦截浏览器跨源探测请求。
func (h *HookServer) handleHealth(w http.ResponseWriter, r *http.Request) {
	// Step 1: 拒绝携带跨源请求头的浏览器请求。
	if isCrossOriginBrowserRequest(r) {
		http.Error(w, "forbidden cross-origin request", http.StatusForbidden)
		return
	}
	// Step 2: 返回当前监听端口与服务标识 JSON。
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"ok":      true,
		"service": "vibe-key-studio",
		"port":    h.Port(),
	})
}

// isCrossOriginBrowserRequest 检测请求是否来自浏览器的跨源或跨站上下文（防御本地 CSRF）。
func isCrossOriginBrowserRequest(r *http.Request) bool {
	// Step 1: 拒绝携带 Origin 或跨站 Sec-Fetch-Site 的浏览器请求。
	if strings.TrimSpace(r.Header.Get("Origin")) != "" {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site"))) {
	case "cross-site", "same-site":
		return true
	}
	return false
}

// extractHookTargetID 从 /v1/hook/、/hooks/ 或 /hook/ 路径中提取并校验目标 ID。
func extractHookTargetID(path string) (string, bool) {
	// Step 1: 剥离支持的路径前缀并取首段作为 targetID。
	raw := ""
	switch {
	case strings.HasPrefix(path, "/v1/hook/"):
		raw = strings.TrimPrefix(path, "/v1/hook/")
	case strings.HasPrefix(path, "/hooks/"):
		raw = strings.TrimPrefix(path, "/hooks/")
	case strings.HasPrefix(path, "/hook/"):
		raw = strings.TrimPrefix(path, "/hook/")
	}
	targetID := strings.ToLower(strings.Trim(strings.Split(raw, "/")[0], " "))
	// Step 2: 按合法字符正则校验目标 ID 格式。
	return targetID, targetID != "" && validHookTargetIDRe.MatchString(targetID)
}

// handleHook 校验并接收 Webhook 负载，转换为标准状态快照后始终返回 fail-open 200 {}。
func (h *HookServer) handleHook(w http.ResponseWriter, r *http.Request) {
	// Step 1: 校验 HTTP 方法、防跨源 CSRF 及路径目标 ID 合法性。
	if r.Method != http.MethodPost && r.Method != http.MethodPut {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	if isCrossOriginBrowserRequest(r) {
		http.Error(w, "cross-origin hook request forbidden", http.StatusForbidden)
		return
	}
	targetID, ok := extractHookTargetID(r.URL.Path)
	if !ok {
		http.Error(w, "invalid target id", http.StatusBadRequest)
		return
	}
	// Step 2: 校验目标是否在白名单中，并按 256KB 上限读取请求体。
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
	// Step 3: 解析并派发状态快照，随后返回 200 {} 确保不阻塞外部 AI 工具。
	snap := ParseHookPayload(targetID, body)
	if onStatus != nil {
		onStatus(snap)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("{}"))
}

// ParseHookPayload 将各类 AI 工具或自定义 Webhook 的 JSON 负载标准化为统一 StatusSnapshot。
func ParseHookPayload(targetID string, body []byte) StatusSnapshot {
	// Step 1: 构造默认 running 快照并校验非空合法 JSON。
	snap := StatusSnapshot{
		TargetID:  targetID,
		Status:    StatusRunning,
		Source:    "hook",
		UpdatedAt: time.Now(),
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
	// Step 2: 优先解析直接上报的规范化 status/state 字段。
	if rawStatus := firstString(payload, "status", "state"); rawStatus != "" {
		if st := normalizeAgentStatus(rawStatus); st != "" {
			snap.Status = st
			snap.Detail = truncateRunes(firstString(payload, "detail", "message", "tool_name", "toolName"), 120)
			snap.Source = "hook"
			return snap
		}
	}
	// Step 3: 按生命周期事件名分类映射为最终状态并强制固定来源为 hook。
	applyHookLifecycleEvent(&snap, payload)
	snap.Source = "hook"
	return snap
}

// applyHookLifecycleEvent 根据 Claude Code、Antigravity、Codex、Cursor 等钩子事件名推导状态。
func applyHookLifecycleEvent(snap *StatusSnapshot, payload map[string]any) {
	// Step 1: 提取事件名与摘要详情。
	event := strings.ToLower(strings.TrimSpace(firstString(payload, "hook_event_name", "hookEventName", "event", "type")))
	detail := firstString(payload, "detail", "message", "notification", "title")
	if detail == "" {
		detail = extractToolName(payload)
	}
	// Step 2: 分发到对应生命周期分支。
	switch event {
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
		classifyNotificationHook(snap, payload, detail)
	case "stop", "afteragentresponse", "agent-turn-complete", "turn_completed", "subagentstop":
		classifyStopHook(snap, payload, detail)
	default:
		if errStr := firstString(payload, "error", "errorMessage"); errStr != "" {
			snap.Status = StatusError
			snap.Detail = truncateRunes(errStr, 120)
		} else if detail != "" {
			snap.Detail = truncateRunes(detail, 120)
		}
	}
}

// classifyNotificationHook 解析 notification 类回调，区分待审批、错误与普通空闲通知。
func classifyNotificationHook(snap *StatusSnapshot, payload map[string]any, detail string) {
	// Step 1: 拼接通知相关文本字段用于关键词匹配。
	msg := strings.ToLower(strings.Join([]string{
		firstString(payload, "notification_type"),
		firstString(payload, "type"),
		firstString(payload, "title"),
		firstString(payload, "message"),
		firstString(payload, "detail"),
	}, " "))
	// Step 2: 依据审批与错误关键词归类状态。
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
}

// classifyStopHook 解析回合结束回调，区分错误终止、用户取消与正常完成。
func classifyStopHook(snap *StatusSnapshot, payload map[string]any, detail string) {
	// Step 1: 读取终止原因与错误信息。
	term := strings.ToUpper(firstString(payload, "terminationReason", "termination_reason", "reason"))
	errStr := firstString(payload, "error", "errorMessage")
	// Step 2: 映射为 error、idle 或 done。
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
}

// isApprovalNotification 判断小写通知文案是否包含等待用户审批或确认的关键词。
func isApprovalNotification(lowerMsg string) bool {
	// Step 1: 遍历中英文审批关键词表执行子串匹配。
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

// normalizeAgentStatus 将常见外部状态字符串映射为标准 AgentStatus 枚举。
func normalizeAgentStatus(raw string) AgentStatus {
	// Step 1: 按小写状态同义词归类。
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

// extractToolName 从顶层或嵌套 toolCall 对象中提取当前调用工具名称。
func extractToolName(payload map[string]any) string {
	// Step 1: 优先读取顶层字段，缺失时回退嵌套 toolCall 对象。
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

// firstString 按候选键顺序返回 map 中首个非空字符串值。
func firstString(m map[string]any, keys ...string) string {
	// Step 1: 按优先级遍历候选键并裁剪首尾空白。
	for _, k := range keys {
		if v, ok := m[k]; ok {
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
	}
	return ""
}

// truncateRunes 按 UTF-8 字符数安全截断长文本，避免截断多字节中文字符。
func truncateRunes(s string, maxRunes int) string {
	// Step 1: 字节长度已小于上限时零分配直接返回。
	if maxRunes <= 0 || len(s) <= maxRunes {
		return s
	}
	// Step 2: 转为 rune 切片按字符数截断。
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes])
}

// bytesTrimSpace 去除字节切片首尾空白字符。
func bytesTrimSpace(b []byte) []byte {
	return bytes.TrimSpace(b)
}
