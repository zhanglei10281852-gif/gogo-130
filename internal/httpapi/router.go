// Package httpapi exposes the patrol scheduling workflows over HTTP using only
// the standard library ServeMux (Go 1.22+ method-pattern routing).
package httpapi

import (
	"net/http"

	"github.com/forest/patrol-scheduler/internal/scheduler"
	"github.com/forest/patrol-scheduler/internal/store"
)

// NewRouter wires the HTTP routes to the application service and store.
func NewRouter(svc *scheduler.Service, st *store.Store, cache *store.UploadCache, rec *scheduler.Recovery) http.Handler {
	mux := http.NewServeMux()
	h := &handler{svc: svc, store: st, cache: cache, recovery: rec}

	mux.HandleFunc("GET /healthz", h.health)
	mux.HandleFunc("GET /api/patrols", h.listPatrols)
	mux.HandleFunc("POST /api/patrols", h.createPatrol)
	mux.HandleFunc("GET /api/patrols/{id}", h.getPatrol)
	mux.HandleFunc("POST /api/patrols/{id}/reserve", h.reservePatrol)
	mux.HandleFunc("POST /api/patrols/{id}/dispatch", h.dispatchPatrol)
	mux.HandleFunc("POST /api/patrols/{id}/depart", h.departPatrol)
	mux.HandleFunc("POST /api/patrols/{id}/return", h.returnPatrol)
	mux.HandleFunc("POST /api/patrols/{id}/records", h.uploadRecord)
	mux.HandleFunc("POST /api/patrols/{id}/anomalies", h.reportAnomaly)
	mux.HandleFunc("POST /api/patrols/{id}/archive", h.archivePatrol)
	mux.HandleFunc("POST /api/patrols/{id}/cancel", h.cancelPatrol)
	mux.HandleFunc("GET /api/conflicts", h.listConflicts)
	mux.HandleFunc("GET /api/assessments/{station}/{year}/{month}", h.assessment)
	mux.HandleFunc("GET /api/notifications", h.notifications)
	mux.HandleFunc("POST /api/recovery/retry", h.triggerRetry)
	mux.HandleFunc("GET /api/recovery/pending", h.pendingUploads)
	return mux
}
