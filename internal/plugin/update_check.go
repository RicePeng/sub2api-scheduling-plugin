package plugin

import (
	"time"

	"sub2api.local/cache-manager/internal/updates"
)

// Status values are replaced as a whole so Health can marshal them after unlocking.
type updateStatus struct {
	updates.Release
	Token     string     `json:"token"`
	State     string     `json:"state"`
	CheckedAt *time.Time `json:"checked_at,omitempty"`
	Error     string     `json:"error,omitempty"`
}

func (s *Server) runUpdateCheck(token string) {
	release, err := s.checkLatest(s.ctx, s.version)
	now := time.Now().UTC()
	status := &updateStatus{Token: token, State: "done", CheckedAt: &now}
	if err != nil {
		status.State, status.Error = "failed", err.Error()
	} else {
		status.Release = release
	}
	s.requestMu.Lock()
	s.updateState = status
	s.requestMu.Unlock()
}
