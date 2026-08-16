// Package scheduler implements the application layer: it orchestrates the six
// patrol workflows (scheduling, dispatch, in-field anomaly reporting, supply
// requisition, record backfill and monthly assessment) on top of the domain
// state machine and the store. It enforces the business rules and provides the
// background recovery of failed uploads.
package scheduler

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/forest/patrol-scheduler/internal/domain"
	"github.com/forest/patrol-scheduler/internal/store"
	"github.com/forest/patrol-scheduler/internal/timeutil"
)

// Sentinel errors for the application layer.
var (
	ErrNotFound              = errors.New("patrol not found")
	ErrAdvanceReservation    = errors.New("non-fire-risk reservations must be made at least one day in advance")
	ErrConflictNeedsApproval = errors.New("scheduling conflict requires station chief approval")
	ErrResourceHeld          = errors.New("resource held by another patrol")
	ErrUploadCached          = errors.New("upload could not be delivered and was cached for retry")
	ErrNotReportable         = errors.New("records can only be uploaded after the patrol returns")
)

// Uploader delivers patrol records to the backing storage/service. It is
// abstracted so failures can be injected for testing the recovery path.
type Uploader interface {
	Upload(rec domain.PatrolRecord) error
}

type noopUploader struct{}

func (noopUploader) Upload(domain.PatrolRecord) error { return nil }

// Notification is an out-of-band alert, such as an overdue-upload notice to
// the station chief.
type Notification struct {
	Type     string    `json:"type"`
	PatrolID string    `json:"patrol_id"`
	Message  string    `json:"message"`
	At       time.Time `json:"at"`
}

// CreatePatrolInput is the request to create a patrol plan.
type CreatePatrolInput struct {
	ID           string
	StationID    string
	RangerIDs    []string
	VehicleID    string
	EquipmentIDs []string
	RouteIDs     []string
	Date         time.Time
	DepartAt     time.Time
	ReturnAt     time.Time
	IsFireRisk   bool
	CreatedBy    string
}

// UploadRecordInput is the request to upload a track log or photo.
type UploadRecordInput struct {
	PatrolID       string
	IdempotencyKey string
	Record         domain.PatrolRecord
}

// Service orchestrates the patrol scheduling workflows.
type Service struct {
	store    *store.Store
	cache    *store.UploadCache
	loc      timeutil.Location
	zone     *time.Location
	now      func() time.Time
	uploader Uploader
	backoff  time.Duration

	notifMu sync.Mutex
	notifs  []Notification

	idSeq int64
}

// Option configures a Service.
type Option func(*Service)

// WithNow overrides the clock used by the service.
func WithNow(f func() time.Time) Option { return func(s *Service) { s.now = f } }

// WithZone overrides the timezone used to interpret patrol dates.
func WithZone(z *time.Location) Option { return func(s *Service) { s.zone = z } }

// WithUploader overrides the record uploader.
func WithUploader(u Uploader) Option { return func(s *Service) { s.uploader = u } }

// WithBackoff overrides the retry backoff for cached uploads.
func WithBackoff(d time.Duration) Option { return func(s *Service) { s.backoff = d } }

// NewService creates a service.
func NewService(st *store.Store, cache *store.UploadCache, loc timeutil.Location, opts ...Option) *Service {
	s := &Service{
		store:    st,
		cache:    cache,
		loc:      loc,
		zone:     time.UTC,
		now:      time.Now,
		uploader: noopUploader{},
		backoff:  100 * time.Millisecond,
	}
	for _, o := range opts {
		o(s)
	}
	return s
}

// Now returns the service clock's current time.
func (s *Service) Now() time.Time { return s.now() }

// Notifications returns a copy of the notification log.
func (s *Service) Notifications() []Notification {
	s.notifMu.Lock()
	defer s.notifMu.Unlock()
	cp := make([]Notification, len(s.notifs))
	copy(cp, s.notifs)
	return cp
}

func (s *Service) notify(n Notification) {
	s.notifMu.Lock()
	defer s.notifMu.Unlock()
	s.notifs = append(s.notifs, n)
}

func (s *Service) newID(prefix string) string {
	n := atomic.AddInt64(&s.idSeq, 1)
	return fmt.Sprintf("%s-%d", prefix, n)
}

// CreatePatrol validates and persists a new draft patrol. It enforces the
// team-size, daylight-window and fire-risk coverage rules.
func (s *Service) CreatePatrol(in CreatePatrolInput) (domain.Patrol, error) {
	if in.ID == "" {
		return domain.Patrol{}, errors.New("patrol id is required")
	}
	cat := s.store.Catalog()
	if err := cat.ValidateRangers(in.RangerIDs); err != nil {
		return domain.Patrol{}, err
	}
	date := in.Date.In(s.zone)
	p := domain.Patrol{
		ID:           in.ID,
		State:        domain.StateDraft,
		Date:         date,
		StationID:    in.StationID,
		RangerIDs:    in.RangerIDs,
		VehicleID:    in.VehicleID,
		EquipmentIDs: in.EquipmentIDs,
		RouteIDs:     in.RouteIDs,
		DepartAt:     in.DepartAt.In(s.zone),
		ReturnAt:     in.ReturnAt.In(s.zone),
		IsFireRisk:   in.IsFireRisk,
		CreatedBy:    in.CreatedBy,
	}
	if err := p.ValidateTeam(); err != nil {
		return domain.Patrol{}, err
	}
	se := timeutil.Compute(date, s.loc)
	if !se.Valid {
		return domain.Patrol{}, errors.New("cannot compute sunrise/sunset for the requested date and location")
	}
	if err := p.ValidateTimeWindow(se.Sunrise, se.Sunset); err != nil {
		return domain.Patrol{}, err
	}
	if domain.FireRiskSeason(date) || in.IsFireRisk {
		if !cat.FullyCovered(in.RouteIDs) {
			return domain.Patrol{}, errors.New("high fire risk patrols must cover all fire checkpoints and watchtowers")
		}
	}
	saved, _, err := s.store.SavePatrol(p, 0, s.now())
	if err != nil {
		return domain.Patrol{}, err
	}
	return saved, nil
}

// DispatchPatrol moves a reserved patrol to the dispatched state (task issued
// to the team).
func (s *Service) DispatchPatrol(id string) (domain.Patrol, error) {
	return s.transition(id, domain.StateDispatched)
}

// DepartPatrol marks a dispatched patrol as active (team has departed).
func (s *Service) DepartPatrol(id string) (domain.Patrol, error) {
	return s.transition(id, domain.StateActive)
}

// ReturnPatrol marks an active patrol as returned. The report deadline is set
// to two hours after the return instant.
func (s *Service) ReturnPatrol(id string) (domain.Patrol, error) {
	p, ok := s.store.GetPatrol(id)
	if !ok {
		return domain.Patrol{}, ErrNotFound
	}
	now := s.now()
	if err := p.Transition(domain.StateReturned, now); err != nil {
		return domain.Patrol{}, err
	}
	p.SetReportDeadlineFrom(now)
	saved, _, err := s.store.SavePatrol(p, p.Version, now)
	return saved, err
}

// ArchivePatrol archives a reported/overdue patrol into the assessment ledger.
func (s *Service) ArchivePatrol(id string) (domain.Patrol, error) {
	return s.transition(id, domain.StateArchived)
}

// CancelPatrol cancels a patrol and releases its reservations.
func (s *Service) CancelPatrol(id string) (domain.Patrol, error) {
	p, ok := s.store.GetPatrol(id)
	if !ok {
		return domain.Patrol{}, ErrNotFound
	}
	now := s.now()
	if err := p.Transition(domain.StateCancelled, now); err != nil {
		return domain.Patrol{}, err
	}
	s.store.ReleasePatrolResources(p)
	saved, _, err := s.store.SavePatrol(p, p.Version, now)
	return saved, err
}

// ReportAnomaly records an in-field incident report on a patrol.
func (s *Service) ReportAnomaly(id, severity, detail string) (domain.Patrol, error) {
	p, ok := s.store.GetPatrol(id)
	if !ok {
		return domain.Patrol{}, ErrNotFound
	}
	now := s.now()
	p.Anomalies = append(p.Anomalies, domain.AnomalyReport{
		ID:         s.newID("anm"),
		ReportedAt: now,
		Severity:   severity,
		Detail:     detail,
	})
	saved, _, err := s.store.SavePatrol(p, p.Version, now)
	return saved, err
}

// Assessment builds the monthly assessment for a station.
func (s *Service) Assessment(stationID string, year int, month time.Month) (domain.Assessment, error) {
	patrols := s.store.PatrolsForMonth(stationID, year, month)
	cat := s.store.Catalog()
	return domain.BuildAssessment(stationID, year, month, patrols, cat), nil
}

// UploadRecord attempts immediate delivery of a record. On failure it caches
// the upload locally for automatic retry, preserving the original timestamp.
// Delivery and archival are idempotent via the idempotency key.
func (s *Service) UploadRecord(in UploadRecordInput) (domain.Patrol, error) {
	if in.IdempotencyKey == "" {
		return domain.Patrol{}, errors.New("idempotency key is required")
	}
	p, ok := s.store.GetPatrol(in.PatrolID)
	if !ok {
		return domain.Patrol{}, ErrNotFound
	}
	switch p.State {
	case domain.StateReturned, domain.StateOverdue, domain.StateReported:
	default:
		return domain.Patrol{}, ErrNotReportable
	}
	if p.HasRecordKey(in.IdempotencyKey) {
		return p, nil
	}
	now := s.now()
	rec := in.Record
	if rec.ID == "" {
		rec.ID = s.newID("rec")
	}
	rec.IdempotencyKey = in.IdempotencyKey
	if rec.UploadedAt.IsZero() {
		rec.UploadedAt = now
	}
	original := rec.UploadedAt

	if err := s.uploader.Upload(rec); err != nil {
		s.cache.Queue(&store.PendingUpload{
			ID:             s.newID("upl"),
			PatrolID:       in.PatrolID,
			IdempotencyKey: in.IdempotencyKey,
			Record:         rec,
			OriginalTime:   original,
			NextAttempt:    now,
		})
		return p, ErrUploadCached
	}
	s.commitRecord(&p, rec, now)
	saved, _, err := s.store.SavePatrol(p, p.Version, now)
	return saved, err
}

// commitRecord applies a delivered record to a patrol in place, transitioning
// to the reported state when appropriate. It is idempotent.
func (s *Service) commitRecord(p *domain.Patrol, rec domain.PatrolRecord, now time.Time) {
	if p.HasRecordKey(rec.IdempotencyKey) {
		return
	}
	p.AddRecord(rec)
	if p.State == domain.StateReturned || p.State == domain.StateOverdue {
		p.LateReport = p.State == domain.StateOverdue
		_ = p.Transition(domain.StateReported, now)
	}
}

func (s *Service) transition(id string, next domain.PatrolState) (domain.Patrol, error) {
	p, ok := s.store.GetPatrol(id)
	if !ok {
		return domain.Patrol{}, ErrNotFound
	}
	now := s.now()
	if err := p.Transition(next, now); err != nil {
		return domain.Patrol{}, err
	}
	saved, _, err := s.store.SavePatrol(p, p.Version, now)
	return saved, err
}
