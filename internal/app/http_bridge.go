package app

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"vibe-key-studio/internal/config"
)

const (
	maxBridgeBodyBytes = 1 << 20 // 1 MiB
	maxSSEClients      = 32
	ssePingInterval    = 20 * time.Second
)

// bridgeContext 持有 HTTP Bridge 处理器共享的服务、鉴权令牌与连接状态。
type bridgeContext struct {
	svc         *StudioService
	bridgeToken string
	shutdownCh  <-chan struct{}
	sseCount    atomic.Int32
}

// NewHTTPBridgeHandler 构建本地 HTTP JSON 与 SSE 桥接处理器，供 headless 测试与工具调用。
func NewHTTPBridgeHandler(svc *StudioService) http.Handler {
	return newHTTPBridgeHandlerWithShutdown(svc, nil)
}

// newHTTPBridgeHandlerWithShutdown 构建支持优雅退出通知的 HTTP Bridge 处理器。
func newHTTPBridgeHandlerWithShutdown(svc *StudioService, shutdownCh <-chan struct{}) http.Handler {
	// Step 1: 初始化桥接上下文并注册全部分组路由。
	bc := &bridgeContext{
		svc:         svc,
		bridgeToken: strings.TrimSpace(os.Getenv("VIBE_KEY_BRIDGE_TOKEN")),
		shutdownCh:  shutdownCh,
	}
	mux := http.NewServeMux()
	bc.registerAllRoutes(mux)

	// Step 2: 包裹回环校验、CORS 限制、令牌鉴权与超时控制中间件。
	return bc.wrapSecurityMiddleware(mux)
}

// wrapSecurityMiddleware 为 HTTP Bridge 施加回环 Host、同源校验、Bearer 令牌与超时保护。
func (bc *bridgeContext) wrapSecurityMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Step 1: 拒绝非本地回环 Host 头，防御 DNS Rebinding。
		if !isLoopbackHostHeader(r.Host) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden non-loopback Host header"})
			return
		}
		// Step 2: 校验 Origin 与 Sec-Fetch-Site，并处理 OPTIONS 预检。
		if !applyBridgeOriginCheck(w, r) {
			return
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		// Step 3: 若配置了桥接令牌，除健康检查外均需校验 Bearer 或 SSE 查询令牌。
		if bc.bridgeToken != "" && r.URL.Path != "/health" && !checkBearerToken(r, bc.bridgeToken) {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized bridge token"})
			return
		}
		// Step 4: 为普通 JSON 接口设置 15 秒读写超时，SSE 自行维护逐帧写超时。
		if r.URL.Path != "/api/events" {
			rc := http.NewResponseController(w)
			_ = rc.SetReadDeadline(time.Now().Add(15 * time.Second))
			_ = rc.SetWriteDeadline(time.Now().Add(15 * time.Second))
		}
		next.ServeHTTP(w, r)
	})
}

// applyBridgeOriginCheck 校验请求来源是否为允许的本地地址，并写入对应 CORS 响应头。
func applyBridgeOriginCheck(w http.ResponseWriter, r *http.Request) bool {
	// Step 1: 读取 Origin 与 Sec-Fetch-Site 头。
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	fetchSite := strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")))

	// Step 2: 放行本地 Origin，阻断跨域或跨站请求。
	if origin != "" {
		if !isAllowedLocalOrigin(origin) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden cross-origin request"})
			return false
		}
		w.Header().Set("Access-Control-Allow-Origin", origin)
		w.Header().Set("Vary", "Origin")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
		return true
	}
	if fetchSite == "cross-site" {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden cross-site request"})
		return false
	}
	return true
}

// decodeBridgeJSON 校验 POST 与 JSON Content-Type，并在 1 MiB 限额内解码请求体。
func decodeBridgeJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	// Step 1: 校验 HTTP 方法与 JSON Content-Type。
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed; use POST"})
		return false
	}
	ct := strings.TrimSpace(r.Header.Get("Content-Type"))
	if ct == "" || !strings.HasPrefix(strings.ToLower(ct), "application/json") {
		writeJSON(w, http.StatusUnsupportedMediaType, map[string]string{"error": "Content-Type must be application/json"})
		return false
	}

	// Step 2: 限制最大请求体积并执行 JSON 解码。
	r.Body = http.MaxBytesReader(w, r.Body, maxBridgeBodyBytes)
	if err := json.NewDecoder(r.Body).Decode(dst); err != nil {
		if errors.Is(err, io.EOF) {
			return true
		}
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "request body exceeds 1 MiB limit"})
			return false
		}
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return false
	}
	return true
}

// requireBridgeMethod 校验请求是否使用了指定的 HTTP 方法。
func requireBridgeMethod(w http.ResponseWriter, r *http.Request, method string) bool {
	if r.Method != method {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": fmt.Sprintf("method not allowed; use %s", method)})
		return false
	}
	return true
}

// handleSSEEvents 处理 `/api/events` 长连接，向客户端实时推送状态快照与心跳。
func (bc *bridgeContext) handleSSEEvents(w http.ResponseWriter, r *http.Request) {
	// Step 1: 校验 GET 方法、Flusher 能力及并发连接上限。
	if !requireBridgeMethod(w, r, http.MethodGet) {
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "streaming unsupported"})
		return
	}
	if bc.sseCount.Add(1) > maxSSEClients {
		bc.sseCount.Add(-1)
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "too many SSE subscribers"})
		return
	}
	defer bc.sseCount.Add(-1)

	// Step 2: 配置流式响应头并订阅预编码 SSE 帧通道。
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Time{})
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")

	ch, unsub := bc.subscribeSSEFrames()
	defer unsub()

	// Step 3: 立即发送初始快照帧并进入事件推送主循环。
	if initFrame := buildInitialSSEFrame(bc.svc); len(initFrame) > 0 {
		if !writeSSEFrame(w, flusher, rc, initFrame) {
			return
		}
	}
	bc.streamSSELoop(r.Context(), w, flusher, rc, ch)
}

// subscribeSSEFrames 订阅原始 SSE 广播帧，并在队列满时合并丢弃旧帧保留最新状态。
func (bc *bridgeContext) subscribeSSEFrames() (<-chan []byte, func()) {
	ch := make(chan []byte, 8)
	unsub := SubscribeRawState(bc.svc, func(frame []byte) {
		// Step 1: 优先直接投递；队列满时弹出旧帧并写入最新帧。
		select {
		case ch <- frame:
		default:
			select {
			case <-ch:
			default:
			}
			select {
			case ch <- frame:
			default:
			}
		}
	})
	return ch, unsub
}

// buildInitialSSEFrame 为新接入的 SSE 客户端编码当前状态快照帧。
func buildInitialSSEFrame(svc *StudioService) []byte {
	// Step 1: 序列化当前快照并封装标准 SSE 事件帧头尾。
	data, err := json.Marshal(svc.GetSnapshot())
	if err != nil {
		return nil
	}
	frame := make([]byte, 0, len(data)+28)
	frame = append(frame, "event: stateUpdated\ndata: "...)
	frame = append(frame, data...)
	frame = append(frame, '\n', '\n')
	return frame
}

// writeSSEFrame 以 5 秒单帧写超时写出并刷新 SSE 数据，防止半开连接阻塞。
func writeSSEFrame(w http.ResponseWriter, flusher http.Flusher, rc *http.ResponseController, payload []byte) bool {
	_ = rc.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_, err := w.Write(payload)
	if err == nil {
		flusher.Flush()
	}
	_ = rc.SetWriteDeadline(time.Time{})
	return err == nil
}

// streamSSELoop 循环转发 SSE 状态帧与保活心跳，直到客户端断开或服务关闭。
func (bc *bridgeContext) streamSSELoop(
	ctx context.Context,
	w http.ResponseWriter,
	flusher http.Flusher,
	rc *http.ResponseController,
	ch <-chan []byte,
) {
	// Step 1: 启动定时心跳并监听上下文取消、停机信号与广播帧。
	ping := time.NewTicker(ssePingInterval)
	defer ping.Stop()
	pingBytes := []byte(": ping\n\n")

	for {
		select {
		case <-ctx.Done():
			return
		case <-bc.shutdownCh:
			return
		case <-ping.C:
			if !writeSSEFrame(w, flusher, rc, pingBytes) {
				return
			}
		case frame := <-ch:
			if !writeSSEFrame(w, flusher, rc, frame) {
				return
			}
		}
	}
}

// isLoopbackHostHeader 判断 HTTP Host 请求头是否指向本地回环地址。
func isLoopbackHostHeader(hostHeader string) bool {
	// Step 1: 剥离端口与 IPv6 方括号。
	h := strings.TrimSpace(hostHeader)
	if h == "" {
		return false
	}
	if parsedHost, _, err := net.SplitHostPort(h); err == nil {
		h = parsedHost
	}
	h = strings.ToLower(strings.Trim(h, "[]"))

	// Step 2: 判断是否为 localhost 或回环 IP。
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// containsUnsafeProfileActions 递归检查动作映射中是否包含 cli 或 applescript 高危执行类型。
func containsUnsafeProfileActions(actions map[string]config.ActionSpec) bool {
	for _, spec := range actions {
		if isUnsafeActionSpec(spec, 0) {
			return true
		}
	}
	return false
}

// isUnsafeActionSpec 递归判定单个动作规格是否包含高危类型或超深嵌套。
func isUnsafeActionSpec(spec config.ActionSpec, depth int) bool {
	// Step 1: 深度超过 8 层视为不安全，直接拦截。
	if depth > 8 {
		return true
	}
	// Step 2: 检查当前动作类型及其 sequence 子步骤。
	switch strings.ToLower(strings.TrimSpace(spec.Type)) {
	case "cli", "applescript":
		return true
	case "sequence":
		for _, step := range spec.Steps {
			if isUnsafeActionSpec(step, depth+1) {
				return true
			}
		}
	}
	return false
}

// isAllowedLocalOrigin 校验 Origin 头是否为本地 http/https 回环来源。
func isAllowedLocalOrigin(origin string) bool {
	// Step 1: 解析 Origin URL 并限定仅放行本地回环 http/https 来源。
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

// isLoopbackAddr 判断监听地址字符串的主机部分是否为回环地址。
func isLoopbackAddr(addr string) bool {
	// Step 1: 拆分主机名与端口，检查主机是否为 localhost 或回环 IP。
	host, _, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil {
		return false
	}
	host = strings.ToLower(strings.Trim(host, "[]"))
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// checkBearerToken 以常量时间校验 Authorization Bearer 令牌或 SSE 查询令牌。
func checkBearerToken(r *http.Request, expected string) bool {
	// Step 1: 从 Authorization 头提取 Bearer 令牌，SSE 路由兼容查询参数 token。
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	var candidate string
	if strings.HasPrefix(strings.ToLower(auth), "bearer ") {
		candidate = strings.TrimSpace(auth[7:])
	} else if r.URL.Path == "/api/events" {
		candidate = strings.TrimSpace(r.URL.Query().Get("token"))
	}

	// Step 2: 使用常量时间比较防止时序侧信道。
	if len(candidate) != len(expected) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(candidate), []byte(expected)) == 1
}

// ServeHTTPBridge 在仅限回环的地址上启动 HTTP Bridge 服务，直到上下文取消。
func ServeHTTPBridge(ctx context.Context, addr string, svc *StudioService) error {
	// Step 1: 强制校验回环地址并创建 TCP 监听器。
	if !isLoopbackAddr(addr) {
		return fmt.Errorf("headless bridge must bind to loopback (127.0.0.1, ::1, or localhost), refusing %q", addr)
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen headless bridge %s: %w", addr, err)
	}

	// Step 2: 启动 HTTP 服务并在后台等待退出信号。
	shutdownCh := make(chan struct{})
	srv := &http.Server{
		Handler:           newHTTPBridgeHandlerWithShutdown(svc, shutdownCh),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
	errCh := make(chan error, 1)
	go func() {
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			errCh <- err
		}
		close(errCh)
	}()
	fmt.Printf("vibe-key-studio headless bridge listening on http://%s (hook server: %s)\n", ln.Addr().String(), HookServerURL(svc))

	// Step 3: 监听取消或服务异常并优雅关闭所有连接。
	select {
	case <-ctx.Done():
		close(shutdownCh)
		shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
		return nil
	case err := <-errCh:
		close(shutdownCh)
		return err
	}
}

// writeJSON 设置 JSON 响应头并写入状态码与序列化后的响应体。
func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// writeStateOrErr 根据调用结果返回 200 状态快照或 400 错误 JSON。
func writeStateOrErr(w http.ResponseWriter, st StudioState, err error) {
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, st)
}
