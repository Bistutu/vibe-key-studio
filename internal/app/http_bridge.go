package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"time"

	"vibe-key-studio/internal/config"
)

// NewHTTPBridgeHandler builds an HTTP JSON + SSE handler exposing StudioService
// for `--headless-bridge` full-stack Playwright E2E testing and external tooling.
func NewHTTPBridgeHandler(svc *StudioService) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":          true,
			"service":     "vibe-key-studio-bridge",
			"hookServer":  HookServerURL(svc),
			"activeLayer": svc.GetSnapshot().ActiveLayer,
		})
	})

	handleState := func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.WriteHeader(http.StatusMethodNotAllowed)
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
		_ = json.NewDecoder(r.Body).Decode(&req)
		writeJSON(w, http.StatusOK, map[string]string{"reply": svc.Ping(req.Message)})
	})

	mux.HandleFunc("/api/theme", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Theme string `json:"theme"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		st, err := svc.SetTheme(req.Theme)
		writeStateOrErr(w, st, err)
	})

	mux.HandleFunc("/api/reduced-motion", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Enabled bool `json:"enabled"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		st, err := svc.SetReducedMotion(req.Enabled)
		writeStateOrErr(w, st, err)
	})

	mux.HandleFunc("/api/show-hud", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Enabled bool `json:"enabled"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		st, err := svc.SetShowHUD(req.Enabled)
		writeStateOrErr(w, st, err)
	})

	mux.HandleFunc("/api/onboarding/dismiss", func(w http.ResponseWriter, r *http.Request) {
		st, err := svc.DismissOnboarding()
		writeStateOrErr(w, st, err)
	})

	mux.HandleFunc("/api/layer/reset", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			LayerIndex int `json:"layerIndex"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		st, err := svc.ResetLayer(req.LayerIndex)
		writeStateOrErr(w, st, err)
	})

	mux.HandleFunc("/api/self-check", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, svc.RunSelfCheck())
	})

	mux.HandleFunc("/api/config/export", func(w http.ResponseWriter, r *http.Request) {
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
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		st, err := svc.ImportConfig(req.JSON)
		writeStateOrErr(w, st, err)
	})

	mux.HandleFunc("/api/routing-mode", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Mode string `json:"mode"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		st, err := svc.SetRoutingMode(req.Mode)
		writeStateOrErr(w, st, err)
	})

	mux.HandleFunc("/api/active-target", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			TargetID string `json:"targetId"`
			Lock     bool   `json:"lock"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		st, err := svc.FocusTarget(req.TargetID, req.Lock)
		writeStateOrErr(w, st, err)
	})

	mux.HandleFunc("/api/active-layer", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			LayerIndex int `json:"layerIndex"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		st, err := svc.SetLayer(req.LayerIndex)
		writeStateOrErr(w, st, err)
	})

	mux.HandleFunc("/api/layer", func(w http.ResponseWriter, r *http.Request) {
		var req LayerView
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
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
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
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
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		st, err := svc.SimulateKeyHold(req.Control, req.Down)
		writeStateOrErr(w, st, err)
	})

	mux.HandleFunc("/api/ptt", func(w http.ResponseWriter, r *http.Request) {
		var req config.PTTConfig
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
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
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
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
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		st, err := svc.SimulateStatus(req.TargetID, req.Status, req.Detail)
		writeStateOrErr(w, st, err)
	})

	mux.HandleFunc("/api/profiles", func(w http.ResponseWriter, r *http.Request) {
		var req CustomProfileInput
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		st, err := svc.SaveCustomProfile(req)
		writeStateOrErr(w, st, err)
	})

	mux.HandleFunc("/api/profiles/delete", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			TargetID string `json:"targetId"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		st, err := svc.DeleteCustomProfile(req.TargetID)
		writeStateOrErr(w, st, err)
	})

	mux.HandleFunc("/api/hooks/install", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			TargetID string `json:"targetId"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		st, err := svc.InstallHook(req.TargetID)
		writeStateOrErr(w, st, err)
	})

	mux.HandleFunc("/api/hooks/uninstall", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			TargetID string `json:"targetId"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		st, err := svc.UninstallHook(req.TargetID)
		writeStateOrErr(w, st, err)
	})

	mux.HandleFunc("/api/permissions/accessibility", func(w http.ResponseWriter, r *http.Request) {
		st, err := svc.RequestAccessibility()
		writeStateOrErr(w, st, err)
	})

	mux.HandleFunc("/api/permissions/open-settings", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Pane string `json:"pane"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if err := svc.OpenSystemSettings(req.Pane); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("/api/device/transport", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Mode string `json:"mode"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		st, err := svc.SetTransportMode(req.Mode)
		writeStateOrErr(w, st, err)
	})

	mux.HandleFunc("/api/device/settings", func(w http.ResponseWriter, r *http.Request) {
		var req HardwareSettings
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		st, err := svc.UpdateDeviceSettings(req)
		writeStateOrErr(w, st, err)
	})

	mux.HandleFunc("/api/device/reconnect", func(w http.ResponseWriter, r *http.Request) {
		st, err := svc.ReconnectDevice()
		writeStateOrErr(w, st, err)
	})

	mux.HandleFunc("/api/device/disconnect", func(w http.ResponseWriter, r *http.Request) {
		st, err := svc.SafeDisconnectDevice()
		writeStateOrErr(w, st, err)
	})

	mux.HandleFunc("/api/activities/clear", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, svc.ClearActivities())
	})

	mux.HandleFunc("/api/events", func(w http.ResponseWriter, r *http.Request) {
		flusher, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "streaming unsupported", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")

		ch := make(chan StudioState, 8)
		unsub := SubscribeState(svc, func(st StudioState) {
			select {
			case ch <- st:
			default:
			}
		})
		defer unsub()

		// Send initial snapshot immediately.
		if data, err := json.Marshal(svc.GetSnapshot()); err == nil {
			_, _ = fmt.Fprintf(w, "event: stateUpdated\ndata: %s\n\n", data)
			flusher.Flush()
		}

		for {
			select {
			case <-r.Context().Done():
				return
			case st := <-ch:
				if data, err := json.Marshal(st); err == nil {
					_, _ = fmt.Fprintf(w, "event: stateUpdated\ndata: %s\n\n", data)
					flusher.Flush()
				}
			}
		}
	})

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

// ServeHTTPBridge binds addr (e.g. "127.0.0.1:17866") and serves the HTTP Bridge until ctx is canceled.
func ServeHTTPBridge(ctx context.Context, addr string, svc *StudioService) error {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("listen headless bridge %s: %w", addr, err)
	}
	srv := &http.Server{
		Handler:           NewHTTPBridgeHandler(svc),
		ReadHeaderTimeout: 5 * time.Second,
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
		shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
		return nil
	case err := <-errCh:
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
