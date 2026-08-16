package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/forest/patrol-scheduler/internal/domain"
	"github.com/forest/patrol-scheduler/internal/scheduler"
	"github.com/forest/patrol-scheduler/internal/store"
)

type handler struct {
	svc      *scheduler.Service
	store    *store.Store
	cache    *store.UploadCache
	recovery *scheduler.Recovery
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func readJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	if err := json.NewDecoder(r.Body).Decode(dst); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid json body")
		return false
	}
	return true
}

func (h *handler) health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (h *handler) listPatrols(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, h.store.ListPatrols())
}

func (h *handler) getPatrol(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	p, ok := h.store.GetPatrol(id)
	if !ok {
		writeErr(w, http.StatusNotFound, "patrol not found")
		return
	}
	writeJSON(w, http.StatusOK, p)
}

type createPatrolReq struct {
	ID           string   `json:"id"`
	StationID    string   `json:"station_id"`
	RangerIDs    []string `json:"ranger_ids"`
	VehicleID    string   `json:"vehicle_id"`
	EquipmentIDs []string `json:"equipment_ids"`
	RouteIDs     []string `json:"route_ids"`
	Date         string   `json:"date"`
	DepartAt     string   `json:"depart_at"`
	ReturnAt     string   `json:"return_at"`
	IsFireRisk   bool     `json:"is_fire_risk"`
	CreatedBy    string   `json:"created_by"`
}

func (h *handler) createPatrol(w http.ResponseWriter, r *http.Request) {
	var req createPatrolReq
	if !readJSON(w, r, &req) {
		return
	}
	date, err := time.Parse("2006-01-02", req.Date)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid date, expected YYYY-MM-DD")
		return
	}
	depart, err := time.Parse(time.RFC3339, req.DepartAt)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid depart_at, expected RFC3339")
		return
	}
	ret, err := time.Parse(time.RFC3339, req.ReturnAt)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid return_at, expected RFC3339")
		return
	}
	p, err := h.svc.CreatePatrol(scheduler.CreatePatrolInput{
		ID:           req.ID,
		StationID:    req.StationID,
		RangerIDs:    req.RangerIDs,
		VehicleID:    req.VehicleID,
		EquipmentIDs: req.EquipmentIDs,
		RouteIDs:     req.RouteIDs,
		Date:         date,
		DepartAt:     depart,
		ReturnAt:     ret,
		IsFireRisk:   req.IsFireRisk,
		CreatedBy:    req.CreatedBy,
	})
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, p)
}

func (h *handler) reservePatrol(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		Approve bool `json:"approve"`
	}
	_ = readJSON(w, r, &req)
	p, err := h.svc.ReservePatrol(id, req.Approve)
	if err != nil {
		if errors.Is(err, scheduler.ErrConflictNeedsApproval) {
			writeJSON(w, http.StatusConflict, map[string]any{"patrol": p, "error": err.Error()})
			return
		}
		if errors.Is(err, scheduler.ErrResourceHeld) {
			writeJSON(w, http.StatusConflict, map[string]any{"patrol": p, "error": err.Error()})
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (h *handler) dispatchPatrol(w http.ResponseWriter, r *http.Request) {
	h.simpleTransition(w, r, h.svc.DispatchPatrol)
}

func (h *handler) departPatrol(w http.ResponseWriter, r *http.Request) {
	h.simpleTransition(w, r, h.svc.DepartPatrol)
}

func (h *handler) returnPatrol(w http.ResponseWriter, r *http.Request) {
	h.simpleTransition(w, r, h.svc.ReturnPatrol)
}

func (h *handler) archivePatrol(w http.ResponseWriter, r *http.Request) {
	h.simpleTransition(w, r, h.svc.ArchivePatrol)
}

func (h *handler) cancelPatrol(w http.ResponseWriter, r *http.Request) {
	h.simpleTransition(w, r, h.svc.CancelPatrol)
}

func (h *handler) simpleTransition(w http.ResponseWriter, r *http.Request, fn func(string) (domain.Patrol, error)) {
	id := r.PathValue("id")
	p, err := fn(id)
	if err != nil {
		if errors.Is(err, scheduler.ErrNotFound) {
			writeErr(w, http.StatusNotFound, err.Error())
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (h *handler) uploadRecord(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		IdempotencyKey string `json:"idempotency_key"`
		Kind           string `json:"kind"`
		Content        string `json:"content"`
		UploadedAt     string `json:"uploaded_at"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	rec := domain.PatrolRecord{Kind: req.Kind, Content: req.Content}
	if req.UploadedAt != "" {
		if t, err := time.Parse(time.RFC3339, req.UploadedAt); err == nil {
			rec.UploadedAt = t
		}
	}
	p, err := h.svc.UploadRecord(scheduler.UploadRecordInput{
		PatrolID:       id,
		IdempotencyKey: req.IdempotencyKey,
		Record:         rec,
	})
	if err != nil {
		if errors.Is(err, scheduler.ErrUploadCached) {
			writeJSON(w, http.StatusAccepted, map[string]any{"patrol": p, "error": err.Error(), "cached": true})
			return
		}
		if errors.Is(err, scheduler.ErrNotFound) {
			writeErr(w, http.StatusNotFound, err.Error())
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (h *handler) reportAnomaly(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		Severity string `json:"severity"`
		Detail   string `json:"detail"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	p, err := h.svc.ReportAnomaly(id, req.Severity, req.Detail)
	if err != nil {
		if errors.Is(err, scheduler.ErrNotFound) {
			writeErr(w, http.StatusNotFound, err.Error())
			return
		}
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (h *handler) listConflicts(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, h.store.ListConflicts())
}

func (h *handler) assessment(w http.ResponseWriter, r *http.Request) {
	station := r.PathValue("station")
	year, err := strconv.Atoi(r.PathValue("year"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "invalid year")
		return
	}
	month, err := strconv.Atoi(r.PathValue("month"))
	if err != nil || month < 1 || month > 12 {
		writeErr(w, http.StatusBadRequest, "invalid month")
		return
	}
	a, err := h.svc.Assessment(station, year, time.Month(month))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, a)
}

func (h *handler) notifications(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, h.svc.Notifications())
}

func (h *handler) triggerRetry(w http.ResponseWriter, r *http.Request) {
	delivered := h.recovery.RetryUploads()
	writeJSON(w, http.StatusOK, map[string]any{
		"delivered":      delivered,
		"remaining":      h.cache.Count(),
		"overdue_marked": 0,
	})
}

func (h *handler) pendingUploads(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, h.cache.Pending())
}
