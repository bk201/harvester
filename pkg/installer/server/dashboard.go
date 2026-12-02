package server

import (
	"context"
	"net/http"
	"time"

	v1 "github.com/harvester/harvester/pkg/installer/api/v1"
)

// dashboardInterval is how often the dashboard is refreshed, as in the
// console.
const dashboardInterval = 30 * time.Second

// unlockFailureDelay slows down guessing the admin password. Tests shorten
// it.
var unlockFailureDelay = time.Second

// pollDashboard refreshes the dashboard until ctx is done and publishes it
// when it changes.
func (s *Server) pollDashboard(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		s.refreshDashboard()
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Server) refreshDashboard() v1.Dashboard {
	d := s.deps.Dashboard()
	d.UpdatedAt = s.deps.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := s.dashboard == nil || !sameDashboard(*s.dashboard, d)
	s.dashboard = &d
	if changed {
		cp := d
		s.events.publish(v1.Event{Type: v1.EventDashboard, Dashboard: &cp})
	}
	return d
}

func sameDashboard(a, b v1.Dashboard) bool {
	a.UpdatedAt, b.UpdatedAt = time.Time{}, time.Time{}
	return a == b
}

func (s *Server) getDashboard(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	d := s.dashboard
	s.mu.Unlock()
	if d == nil {
		current := s.refreshDashboard()
		d = &current
	}
	writeJSON(w, http.StatusOK, d)
}

func (s *Server) getDashboardEvents(w http.ResponseWriter, r *http.Request) {
	s.serveEvents(w, r, eventTypes(v1.EventDashboard))
}

// postUnlock checks the admin password, which the console asks for before
// it drops to a shell.
func (s *Server) postUnlock(w http.ResponseWriter, r *http.Request) {
	var req v1.UnlockRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	ok := s.deps.CheckPassword(req.Password)
	if !ok {
		time.Sleep(unlockFailureDelay)
	}
	writeJSON(w, http.StatusOK, v1.UnlockResponse{OK: ok})
}
