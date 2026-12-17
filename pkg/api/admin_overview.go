package api

import (
	"net/http"
	"time"
)

// adminOverview is what GET /api/admin/overview sends: a few numbers about the instance.
type adminOverview struct {
	instanceStats
	adminNumbers
	UptimeSeconds int64  `json:"uptime_seconds"`
	Version       string `json:"version"`
	Commit        string `json:"commit"`
}

func (s *Server) registerAdminOverviewRoutes() {
	s.routeAuthed("GET /api/admin/overview", s.getAdminOverview)
}

func (s *Server) getAdminOverview(w http.ResponseWriter, r *http.Request, me *user) error {
	if err := requireInstanceAdmin(me); err != nil {
		return err
	}
	stats, err := s.loadInstanceStats(r.Context())
	if err != nil {
		return err
	}
	numbers, err := s.loadAdminNumbers(r.Context())
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, adminOverview{
		instanceStats: stats,
		adminNumbers:  numbers,
		UptimeSeconds: int64(time.Since(s.startedAt).Seconds()),
		Version:       s.cfg.BuildVersion,
		Commit:        s.cfg.BuildCommit,
	})
	return nil
}
