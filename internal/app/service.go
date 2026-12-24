package app

import (
	"runtime"
	"sync"
	"time"

	"github.com/egoist/mygo"
)

// AppSnapshot is the top-level state payload sent to the Vibe Key Studio frontend.
type AppSnapshot struct {
	AppName        string    `json:"appName"`
	AppVersion     string    `json:"appVersion"`
	GoVersion      string    `json:"goVersion"`
	Platform       string    `json:"platform"`
	Arch           string    `json:"arch"`
	DeviceStatus   string    `json:"deviceStatus"`
	ActiveTargetID string    `json:"activeTargetId"`
	UpdatedAt      time.Time `json:"updatedAt"`
}

// StateUpdated broadcasts snapshot changes from Go to the frontend.
var StateUpdated = mygo.NewEvent[AppSnapshot]("stateUpdated")

// StudioService is the primary bound RPC service exposed to the frontend via `mygo generate`.
type StudioService struct {
	mu       sync.RWMutex
	snapshot AppSnapshot
}

// NewStudioService creates a StudioService with initial bootstrap metadata.
func NewStudioService(version string) *StudioService {
	return &StudioService{
		snapshot: AppSnapshot{
			AppName:        "Vibe Key Studio",
			AppVersion:     version,
			GoVersion:      runtime.Version(),
			Platform:       runtime.GOOS,
			Arch:           runtime.GOARCH,
			DeviceStatus:   "disconnected",
			ActiveTargetID: "antigravity",
			UpdatedAt:      time.Now().UTC(),
		},
	}
}

// GetSnapshot returns the current studio status snapshot.
func (s *StudioService) GetSnapshot() AppSnapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	snap := s.snapshot
	snap.UpdatedAt = time.Now().UTC()
	return snap
}

// Ping verifies Go <-> Frontend RPC connectivity.
func (s *StudioService) Ping(message string) string {
	if message == "" {
		return "pong"
	}
	return "pong: " + message
}
