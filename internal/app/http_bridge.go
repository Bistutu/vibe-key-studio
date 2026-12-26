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

// NewHTTPBridgeHandler builds an HTTP JSON + SSE handler exposing StudioService
// for `--headless-bridge` full-stack Playwright E2E testing and local tooling.
func NewHTTPBridgeHandler(svc *StudioService) http.Handler {
	return newHTTPBridgeHandlerWithShutdown(svc, nil)
}

func newHTTPBridgeHandlerWithShutdown(svc *StudioService, shutdownCh <-chan struct{}) http.Handler {
	mux := http.NewServeMux()
	var sseCount atomic.Int32
	bridgeToken := strings.TrimSpace(os.Getenv("VIBE_KEY_BRIDGE_TOKEN"))

	decodeBody := func(w http.ResponseWriter, r *http.Request, dst any) bool {
		if r.Method != http.MethodPost {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed; use POST"})
			return false
		}
		ct := strings.TrimSpace(r.Header.Get("Content-Type"))
		if ct == "" || !strings.HasPrefix(strings.ToLower(ct), "application/json") {
			writeJSON(w, http.StatusUnsupportedMediaType, map[string]string{"error": "Content-Type must be application/json"})
			return false
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxBridgeBodyBytes)
		dec := json.NewDecoder(r.Body)
		if err := dec.Decode(dst); err != nil {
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

	requireMethod := func(w http.ResponseWriter, r *http.Request, method string) bool {
		if r.Method != method {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": fmt.Sprintf("method not allowed; use %s", method)})
			return false
		}
		return true
	}

	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		if !requireMethod(w, r, http.MethodGet) {
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":          true,
			"service":     "vibe-key-studio-bridge",
			"hookServer":  HookServerURL(svc),
			"activeLayer": svc.GetSnapshot().ActiveLayer,
		})
	})

	handleState := func(w http.ResponseWriter, r *http.Request) {
		if !requireMethod(w, r, http.MethodGet) {
			return
		}
		writeJSON(w, http.StatusOK, svc.GetSnapshot())
	}
	mux.HandleFunc("/api/state", handleState)
	mux.HandleFunc("/api/snapshot", handleState)

	mux.HandleFunc("/api/ping", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Message string `json:"message"`
		}
		if !decodeBody(w, r, &req) {
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"reply": svc.Ping(req.Message)})
	})

	mux.HandleFunc("/api/theme", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Theme string `json:"theme"`
		}
		if !decodeBody(w, r, &req) {
			return
		}
		st, err := svc.SetTheme(req.Theme)
		writeStateOrErr(w, st, err)
	})

	mux.HandleFunc("/api/window-style", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Style       string `json:"style"`
			WindowStyle string `json:"windowStyle"`
		}
		if !decodeBody(w, r, &req) {
			return
		}
		style := req.Style
		if style == "" {
			style = req.WindowStyle
		}
		st, err := svc.SetWindowStyle(style)
		writeStateOrErr(w, st, err)
	})

	mux.HandleFunc("/api/hide-dock-on-close", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Hide            *bool `json:"hide"`
			HideDockOnClose *bool `json:"hideDockOnClose"`
			Enabled         *bool `json:"enabled"`
		}
		if !decodeBody(w, r, &req) {
			return
		}
		hide := false
		switch {
		case req.Hide != nil:
			hide = *req.Hide
		case req.HideDockOnClose != nil:
			hide = *req.HideDockOnClose
		case req.Enabled != nil:
			hide = *req.Enabled
		}
		st, err := svc.SetHideDockOnClose(hide)
		writeStateOrErr(w, st, err)
	})

	mux.HandleFunc("/api/reduced-motion", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Enabled bool `json:"enabled"`
		}
		if !decodeBody(w, r, &req) {
			return
		}
		st, err := svc.SetReducedMotion(req.Enabled)
		writeStateOrErr(w, st, err)
	})

	mux.HandleFunc("/api/show-hud", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Enabled bool `json:"enabled"`
		}
		if !decodeBody(w, r, &req) {
			return
		}
		st, err := svc.SetShowHUD(req.Enabled)
		writeStateOrErr(w, st, err)
	})

	mux.HandleFunc("/api/onboarding/dismiss", func(w http.ResponseWriter, r *http.Request) {
		if !requireMethod(w, r, http.MethodPost) {
			return
		}
		st, err := svc.DismissOnboarding()
		writeStateOrErr(w, st, err)
	})

	mux.HandleFunc("/api/layer/reset", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			LayerIndex int `json:"layerIndex"`
		}
		if !decodeBody(w, r, &req) {
			return
		}
		st, err := svc.ResetLayer(req.LayerIndex)
		writeStateOrErr(w, st, err)
	})

	mux.HandleFunc("/api/self-check", func(w http.ResponseWriter, r *http.Request) {
		if !requireMethod(w, r, http.MethodPost) {
			return
		}
		writeJSON(w, http.StatusOK, svc.RunSelfCheck())
	})

	mux.HandleFunc("/api/config/export", func(w http.ResponseWriter, r *http.Request) {
		if !requireMethod(w, r, http.MethodGet) {
			return
		}
		raw, err := svc.ExportConfig()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"json": raw})
	})

	mux.HandleFunc("/api/config/import", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			JSON string `json:"json"`
		}
		if !decodeBody(w, r, &req) {
			return
		}
		st, err := svc.ImportConfig(req.JSON)
		writeStateOrErr(w, st, err)
	})

	mux.HandleFunc("/api/routing-mode", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Mode string `json:"mode"`
		}
		if !decodeBody(w, r, &req) {
			return
		}
		st, err := svc.SetRoutingMode(req.Mode)
		writeStateOrErr(w, st, err)
	})

	mux.HandleFunc("/api/auto-jump-on-key", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Enabled bool `json:"enabled"`
		}
		if !decodeBody(w, r, &req) {
			return
		}
		st, err := svc.SetAutoJumpOnKey(req.Enabled)
		writeStateOrErr(w, st, err)
	})

	mux.HandleFunc("/api/locked-target", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			TargetID string `json:"targetId"`
		}
		if !decodeBody(w, r, &req) {
			return
		}
		st, err := svc.SetLockedTarget(req.TargetID)
		writeStateOrErr(w, st, err)
	})

	mux.HandleFunc("/api/target/enabled", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			TargetID string `json:"targetId"`
			Enabled  bool   `json:"enabled"`
		}
		if !decodeBody(w, r, &req) {
			return
		}
		st, err := svc.SetTargetEnabled(req.TargetID, req.Enabled)
		writeStateOrErr(w, st, err)
	})

	mux.HandleFunc("/api/target/shortcut", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			TargetID string   `json:"targetId"`
			ActionID string   `json:"actionId"`
			Keys     []string `json:"keys"`
		}
		if !decodeBody(w, r, &req) {
			return
		}
		st, err := svc.SetTargetActionShortcut(req.TargetID, req.ActionID, req.Keys)
		writeStateOrErr(w, st, err)
	})

	mux.HandleFunc("/api/target/shortcut/reset", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			TargetID string `json:"targetId"`
		}
		if !decodeBody(w, r, &req) {
			return
		}
		st, err := svc.ResetTargetShortcuts(req.TargetID)
		writeStateOrErr(w, st, err)
	})

	mux.HandleFunc("/api/active-target", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			TargetID string `json:"targetId"`
			Lock     bool   `json:"lock"`
		}
		if !decodeBody(w, r, &req) {
			return
		}
		st, err := svc.FocusTarget(req.TargetID, req.Lock)
		writeStateOrErr(w, st, err)
	})

	mux.HandleFunc("/api/active-layer", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			LayerIndex int `json:"layerIndex"`
		}
		if !decodeBody(w, r, &req) {
			return
		}
		st, err := svc.SetLayer(req.LayerIndex)
		writeStateOrErr(w, st, err)
	})

	mux.HandleFunc("/api/layer", func(w http.ResponseWriter, r *http.Request) {
		var req LayerView
		if !decodeBody(w, r, &req) {
			return
		}
		st, err := svc.UpdateLayerKeymap(req)
		writeStateOrErr(w, st, err)
	})

	mux.HandleFunc("/api/trigger", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Control int    `json:"control"`
			Gesture string `json:"gesture"`
		}
		if !decodeBody(w, r, &req) {
			return
		}
		st, err := svc.SimulateInput(req.Control, req.Gesture)
		writeStateOrErr(w, st, err)
	})

	mux.HandleFunc("/api/key-hold", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Control int  `json:"control"`
			Down    bool `json:"down"`
		}
		if !decodeBody(w, r, &req) {
			return
		}
		st, err := svc.SimulateKeyHold(req.Control, req.Down)
		writeStateOrErr(w, st, err)
	})

	mux.HandleFunc("/api/ptt", func(w http.ResponseWriter, r *http.Request) {
		var req config.PTTConfig
		if !decodeBody(w, r, &req) {
			return
		}
		st, err := svc.UpdatePTTConfig(req)
		writeStateOrErr(w, st, err)
	})

	mux.HandleFunc("/api/execute", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			TargetID string `json:"targetId"`
			ActionID string `json:"actionId"`
		}
		if !decodeBody(w, r, &req) {
			return
		}
		st, err := svc.TriggerAction(req.TargetID, req.ActionID)
		writeStateOrErr(w, st, err)
	})

	mux.HandleFunc("/api/simulate-status", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			TargetID string `json:"targetId"`
			Status   string `json:"status"`
			Detail   string `json:"detail"`
		}
		if !decodeBody(w, r, &req) {
			return
		}
		st, err := svc.SimulateStatus(req.TargetID, req.Status, req.Detail)
		writeStateOrErr(w, st, err)
	})

	mux.HandleFunc("/api/profiles", func(w http.ResponseWriter, r *http.Request) {
		var req CustomProfileInput
		if !decodeBody(w, r, &req) {
			return
		}
		if bridgeToken == "" && containsUnsafeProfileActions(req.Actions) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "cli/applescript profile actions via HTTP bridge require VIBE_KEY_BRIDGE_TOKEN"})
			return
		}
		st, err := svc.SaveCustomProfile(req)
		writeStateOrErr(w, st, err)
	})

	mux.HandleFunc("/api/profiles/delete", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			TargetID string `json:"targetId"`
		}
		if !decodeBody(w, r, &req) {
			return
		}
		st, err := svc.DeleteCustomProfile(req.TargetID)
		writeStateOrErr(w, st, err)
	})

	mux.HandleFunc("/api/hooks/install", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			TargetID string `json:"targetId"`
		}
		if !decodeBody(w, r, &req) {
			return
		}
		st, err := svc.InstallHook(req.TargetID)
		writeStateOrErr(w, st, err)
	})

	mux.HandleFunc("/api/hooks/uninstall", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			TargetID string `json:"targetId"`
		}
		if !decodeBody(w, r, &req) {
			return
		}
		st, err := svc.UninstallHook(req.TargetID)
		writeStateOrErr(w, st, err)
	})

	mux.HandleFunc("/api/permissions/accessibility", func(w http.ResponseWriter, r *http.Request) {
		if !requireMethod(w, r, http.MethodPost) {
			return
		}
		st, err := svc.RequestAccessibility()
		writeStateOrErr(w, st, err)
	})

	mux.HandleFunc("/api/permissions/open-settings", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Pane string `json:"pane"`
		}
		if !decodeBody(w, r, &req) {
			return
		}
		if err := svc.OpenSystemSettings(req.Pane); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("/api/device/transport", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Mode string `json:"mode"`
		}
		if !decodeBody(w, r, &req) {
			return
		}
		st, err := svc.SetTransportMode(req.Mode)
		writeStateOrErr(w, st, err)
	})

	mux.HandleFunc("/api/device/settings", func(w http.ResponseWriter, r *http.Request) {
		var req HardwareSettings
		if !decodeBody(w, r, &req) {
			return
		}
		st, err := svc.UpdateDeviceSettings(req)
		writeStateOrErr(w, st, err)
	})

	mux.HandleFunc("/api/device/reconnect", func(w http.ResponseWriter, r *http.Request) {
		if !requireMethod(w, r, http.MethodPost) {
			return
		}
		st, err := svc.ReconnectDevice()
		writeStateOrErr(w, st, err)
	})

	mux.HandleFunc("/api/device/disconnect", func(w http.ResponseWriter, r *http.Request) {
		if !requireMethod(w, r, http.MethodPost) {
			return
		}
		st, err := svc.SafeDisconnectDevice()
		writeStateOrErr(w, st, err)
	})

	mux.HandleFunc("/api/activities/clear", func(w http.ResponseWriter, r *http.Request) {
		if !requireMethod(w, r, http.MethodPost) {
			return
		}
		writeJSON(w, http.StatusOK, svc.ClearActivities())
	})

	mux.HandleFunc("/api/events", func(w http.ResponseWriter, r *http.Request) {
		if !requireMethod(w, r, http.MethodGet) {
			return
		}
		flusher, ok := w.(http.Flusher)
		if !ok {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "streaming unsupported"})
			return
		}
		if sseCount.Add(1) > maxSSEClients {
			sseCount.Add(-1)
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "too many SSE subscribers"})
			return
		}
		defer sseCount.Add(-1)

		// Disable write deadline for long-lived SSE connections.
		rc := http.NewResponseController(w)
		_ = rc.SetWriteDeadline(time.Time{})

		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")

		ch := make(chan []byte, 8)
		unsub := SubscribeRawState(svc, func(frame []byte) {
			select {
			case ch <- frame:
			default:
				// Coalesce: drop stale queued frame and enqueue latest.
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
		defer unsub()

		// Helper enforcing a bounded 5s deadline around each SSE frame write+flush so half-open clients cannot wedge.
		writeSSE := func(payload []byte) bool {
			_ = rc.SetWriteDeadline(time.Now().Add(5 * time.Second))
			_, werr := w.Write(payload)
			if werr == nil {
				flusher.Flush()
			}
			_ = rc.SetWriteDeadline(time.Time{})
			return werr == nil
		}

		if data, err := json.Marshal(svc.GetSnapshot()); err == nil {
			initFrame := make([]byte, 0, len(data)+28)
			initFrame = append(initFrame, "event: stateUpdated\ndata: "...)
			initFrame = append(initFrame, data...)
			initFrame = append(initFrame, '\n', '\n')
			if !writeSSE(initFrame) {
				return
			}
		}

		ping := time.NewTicker(ssePingInterval)
		defer ping.Stop()
		pingBytes := []byte(": ping\n\n")

		for {
			select {
			case <-r.Context().Done():
				return
			case <-shutdownCh:
				return
			case <-ping.C:
				if !writeSSE(pingBytes) {
					return
				}
			case frame := <-ch:
				if !writeSSE(frame) {
					return
				}
			}
		}
	})

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isLoopbackHostHeader(r.Host) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden non-loopback Host header"})
			return
		}

		origin := strings.TrimSpace(r.Header.Get("Origin"))
		fetchSite := strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")))

		if origin != "" {
			if !isAllowedLocalOrigin(origin) {
				writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden cross-origin request"})
				return
			}
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
		} else if fetchSite == "cross-site" {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden cross-site request"})
			return
		}

		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		if bridgeToken != "" && r.URL.Path != "/health" {
			if !checkBearerToken(r, bridgeToken) {
				writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized bridge token"})
				return
			}
		}

		// Apply bounded read/write deadlines for normal JSON routes (SSE manages per-frame write deadlines internally).
		if r.URL.Path != "/api/events" {
			rc := http.NewResponseController(w)
			_ = rc.SetReadDeadline(time.Now().Add(15 * time.Second))
			_ = rc.SetWriteDeadline(time.Now().Add(15 * time.Second))
		}

		mux.ServeHTTP(w, r)
	})
}

func isLoopbackHostHeader(hostHeader string) bool {
	h := strings.TrimSpace(hostHeader)
	if h == "" {
		return false
	}
	if parsedHost, _, err := net.SplitHostPort(h); err == nil {
		h = parsedHost
	}
	h = strings.ToLower(strings.Trim(h, "[]"))
	if h == "localhost" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

func containsUnsafeProfileActions(actions map[string]config.ActionSpec) bool {
	var walk func(spec config.ActionSpec, depth int) bool
	walk = func(spec config.ActionSpec, depth int) bool {
		if depth > 8 {
			return true
		}
		switch strings.ToLower(strings.TrimSpace(spec.Type)) {
		case "cli", "applescript":
			return true
		case "sequence":
			for _, step := range spec.Steps {
				if walk(step, depth+1) {
					return true
				}
			}
		}
		return false
	}
	for _, spec := range actions {
		if walk(spec, 0) {
			return true
		}
	}
	return false
}

func isAllowedLocalOrigin(origin string) bool {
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

func isLoopbackAddr(addr string) bool {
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

func checkBearerToken(r *http.Request, expected string) bool {
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	var candidate string
	if strings.HasPrefix(strings.ToLower(auth), "bearer ") {
		candidate = strings.TrimSpace(auth[7:])
	} else if r.URL.Path == "/api/events" {
		candidate = strings.TrimSpace(r.URL.Query().Get("token"))
	}
	if len(candidate) != len(expected) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(candidate), []byte(expected)) == 1
}

// ServeHTTPBridge binds addr (loopback-only, e.g. "127.0.0.1:17866") and serves the HTTP Bridge until ctx is canceled.
func ServeHTTPBridge(ctx context.Context, addr string, svc *StudioService) error {
	if !isLoopbackAddr(addr) {
		return fmt.Errorf("headless bridge must bind to loopback (127.0.0.1, ::1, or localhost), refusing %q", addr)
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen headless bridge %s: %w", addr, err)
	}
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

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeStateOrErr(w http.ResponseWriter, st StudioState, err error) {
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, st)
}
