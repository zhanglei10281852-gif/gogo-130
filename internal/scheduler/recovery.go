package scheduler

import (
	"context"
	"time"

	"github.com/forest/patrol-scheduler/internal/domain"
	"github.com/forest/patrol-scheduler/internal/store"
)

// Recovery runs the background workers: the overdue-upload checker (which
// alerts the station chief) and the cached-upload retry worker (which delivers
// records that failed because of network or terminal faults, archiving them at
// their original timestamp).
type Recovery struct {
	svc   *Service
	store *store.Store
	cache *store.UploadCache
}

// NewRecovery creates a recovery controller bound to a service.
func NewRecovery(svc *Service, st *store.Store, cache *store.UploadCache) *Recovery {
	return &Recovery{svc: svc, store: st, cache: cache}
}

// Run drives the workers on a ticker until ctx is cancelled.
func (r *Recovery) Run(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	r.tick()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			r.tick()
		}
	}
}

func (r *Recovery) tick() {
	r.CheckOverdue()
	r.RetryUploads()
}

// CheckOverdue marks returned patrols whose two-hour upload window has elapsed
// as overdue and notifies the station chief.
func (r *Recovery) CheckOverdue() {
	now := r.svc.now()
	for _, p := range r.store.ListPatrols() {
		if p.State != domain.StateReturned {
			continue
		}
		if !now.After(p.ReportDeadline) || p.HasRecords() {
			continue
		}
		pp := p
		_ = pp.Transition(domain.StateOverdue, now)
		pp.LateReport = true
		_, _, _ = r.store.SavePatrol(pp, pp.Version, now)
		r.svc.notify(Notification{
			Type:     "overdue_report",
			PatrolID: p.ID,
			Message:  "patrol records not uploaded within two hours of return",
			At:       now,
		})
	}
}

// RetryUploads delivers cached uploads that are due. Successfully delivered
// records are committed to their patrol at the original capture timestamp and
// removed from the cache; failed attempts are rescheduled with backoff.
func (r *Recovery) RetryUploads() int {
	now := r.svc.now()
	delivered := 0
	for _, pu := range r.cache.Due(now) {
		rec := pu.Record
		if err := r.svc.uploader.Upload(rec); err != nil {
			r.cache.MarkAttempted(pu.ID, err.Error(), now, r.svc.backoff)
			continue
		}
		rec.UploadedAt = pu.OriginalTime
		r.svc.commitDelivered(pu.PatrolID, rec, pu.IdempotencyKey, now)
		r.cache.MarkDelivered(pu.ID)
		r.cache.Remove(pu.ID)
		delivered++
	}
	return delivered
}

// commitDelivered applies a delivered cached upload to its patrol, idempotently,
// using the original timestamp.
func (s *Service) commitDelivered(patrolID string, rec domain.PatrolRecord, key string, now time.Time) {
	p, ok := s.store.GetPatrol(patrolID)
	if !ok {
		return
	}
	rec.IdempotencyKey = key
	s.commitRecord(&p, rec, now)
	_, _, _ = s.store.SavePatrol(p, p.Version, now)
}
