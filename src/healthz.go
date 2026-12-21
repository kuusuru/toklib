package main

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"time"
)

// commitSHA and builtAt are injected at build time:
//
//	-ldflags "-X main.commitSHA=$(git rev-parse --short=12 HEAD) -X main.builtAt=<RFC3339>"
//
// QA must FAIL a deploy whose /healthz reports commit "dev".
var (
	commitSHA = "dev"
	builtAt   = "unknown"
)

var processStart = time.Now()

type healthzResponse struct {
	Commit  string `json:"commit"`
	Schema  int    `json:"schema"`
	DBOK    bool   `json:"db_ok"`
	TgS3OK  *bool  `json:"tg_s3_ok"` // null when the cold tier is not configured
	UptimeS int64  `json:"uptime_s"`
}

// tgS3 probe cache: at most one HEAD per 30 s against the Telegram gateway.
var tgS3Probe struct {
	sync.Mutex
	at time.Time
	ok *bool
}

// handleHealthz answers without auth, under the same global rate limit and CSP
// middleware as every other route. It exposes liveness only: no path, endpoint,
// credential or error text ever reaches the body.
func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()

	dbOK := false
	schema := 0
	if s.st != nil && s.st.db != nil {
		if err := s.st.db.PingContext(ctx); err == nil {
			// The applied migration version is the schema truth in this tree (the
			// versioned migrations replaced the old user_version scheme). A database
			// that never ran them reports 0.
			if err := s.st.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(version),0) FROM schema_version`).Scan(&schema); err == nil {
				dbOK = true
			}
		}
	}

	resp := healthzResponse{
		Commit:  commitSHA,
		Schema:  schema,
		DBOK:    dbOK,
		TgS3OK:  s.probeTgS3(ctx),
		UptimeS: int64(time.Since(processStart).Seconds()),
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	status := http.StatusOK
	if !dbOK {
		status = http.StatusServiceUnavailable
	}
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(resp)
}

// probeTgS3 reports cold-tier reachability, cached for 30 s. It returns nil when the
// cold tier is not configured, and never exposes an endpoint, credential or error text.
func (s *Server) probeTgS3(ctx context.Context) *bool {
	if s.svc == nil {
		return nil
	}
	cold := s.svc.ColdStore()
	if cold == nil {
		return nil
	}
	tgS3Probe.Lock()
	defer tgS3Probe.Unlock()
	if tgS3Probe.ok != nil && time.Since(tgS3Probe.at) < 30*time.Second {
		ok := *tgS3Probe.ok
		return &ok
	}
	ok := cold.Health(ctx) == nil
	tgS3Probe.at, tgS3Probe.ok = time.Now(), &ok
	return &ok
}
