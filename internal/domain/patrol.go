package domain

import (
	"errors"
	"fmt"
	"time"
)

// PatrolState enumerates the lifecycle states of a patrol plan.
type PatrolState string

const (
	StateDraft      PatrolState = "draft"
	StateReserved   PatrolState = "reserved"
	StateDispatched PatrolState = "dispatched"
	StateActive     PatrolState = "active"
	StateReturned   PatrolState = "returned"
	StateReported   PatrolState = "reported"
	StateOverdue    PatrolState = "overdue"
	StateArchived   PatrolState = "archived"
	StateCancelled  PatrolState = "cancelled"
)

// transitions defines the legal state machine edges.
var transitions = map[PatrolState]map[PatrolState]bool{
	StateDraft:      {StateReserved: true, StateCancelled: true},
	StateReserved:   {StateDispatched: true, StateDraft: true, StateCancelled: true},
	StateDispatched: {StateActive: true, StateCancelled: true},
	StateActive:     {StateReturned: true},
	StateReturned:   {StateReported: true, StateOverdue: true},
	StateOverdue:    {StateReported: true, StateArchived: true},
	StateReported:   {StateArchived: true},
	StateArchived:   {},
	StateCancelled:  {},
}

// ErrInvalidTransition is returned for illegal state changes.
var ErrInvalidTransition = errors.New("invalid state transition")

// Business rule constants.
const (
	MinTeamSize  = 2             // a patrol needs at least two rangers
	ReportWindow = 2 * time.Hour // records must be uploaded within two hours of return
	MinDaysOff   = 4             // minimum monthly rest days per ranger
)

// Patrol is the central aggregate for a day's patrol plan.
type Patrol struct {
	ID             string          `json:"id"`
	Version        int64           `json:"version"`
	State          PatrolState     `json:"state"`
	Date           time.Time       `json:"date"`
	StationID      string          `json:"station_id"`
	RangerIDs      []string        `json:"ranger_ids"`
	VehicleID      string          `json:"vehicle_id"`
	EquipmentIDs   []string        `json:"equipment_ids"`
	RouteIDs       []string        `json:"route_ids"`
	DepartAt       time.Time       `json:"depart_at"`
	ReturnAt       time.Time       `json:"return_at"`
	ReportDeadline time.Time       `json:"report_deadline"`
	Records        []PatrolRecord  `json:"records"`
	Anomalies      []AnomalyReport `json:"anomalies"`
	ConflictFlag   bool            `json:"conflict_flag"`
	Approved       bool            `json:"approved"`
	IsFireRisk     bool            `json:"is_fire_risk"`
	LateReport     bool            `json:"late_report"`
	CreatedBy      string          `json:"created_by"`
	UpdatedAt      time.Time       `json:"updated_at"`
}

// PatrolRecord is a track log or photo uploaded after a patrol.
type PatrolRecord struct {
	ID             string    `json:"id"`
	Kind           string    `json:"kind"` // "track" or "photo"
	UploadedAt     time.Time `json:"uploaded_at"`
	Content        string    `json:"content"`
	IdempotencyKey string    `json:"idempotency_key"`
}

// AnomalyReport is an in-field incident report.
type AnomalyReport struct {
	ID         string    `json:"id"`
	ReportedAt time.Time `json:"reported_at"`
	Severity   string    `json:"severity"` // "low", "medium", "high"
	Detail     string    `json:"detail"`
}

// CanTransition reports whether the patrol may move to next.
func (p *Patrol) CanTransition(next PatrolState) bool {
	allowed, ok := transitions[p.State]
	if !ok {
		return false
	}
	return allowed[next]
}

// Transition applies a validated state change.
func (p *Patrol) Transition(next PatrolState, now time.Time) error {
	if !p.CanTransition(next) {
		return fmt.Errorf("%w: %s -> %s", ErrInvalidTransition, p.State, next)
	}
	p.State = next
	p.UpdatedAt = now
	return nil
}

// ResourceIDs returns every reservable resource ID referenced by the patrol:
// the vehicle, all equipment and all rangers.
func (p *Patrol) ResourceIDs() []string {
	ids := make([]string, 0, 1+len(p.EquipmentIDs)+len(p.RangerIDs))
	if p.VehicleID != "" {
		ids = append(ids, p.VehicleID)
	}
	ids = append(ids, p.EquipmentIDs...)
	ids = append(ids, p.RangerIDs...)
	return ids
}

// ValidateTeam enforces the two-or-more ranger rule.
func (p *Patrol) ValidateTeam() error {
	if len(p.RangerIDs) < MinTeamSize {
		return fmt.Errorf("patrol requires at least %d rangers, got %d", MinTeamSize, len(p.RangerIDs))
	}
	return nil
}

// ValidateTimeWindow enforces departure after sunrise and return before
// sunset.
func (p *Patrol) ValidateTimeWindow(sunrise, sunset time.Time) error {
	if p.DepartAt.Before(sunrise) {
		return fmt.Errorf("departure %s is before sunrise %s", p.DepartAt, sunrise)
	}
	if !p.ReturnAt.Before(sunset) {
		return fmt.Errorf("return %s is not before sunset %s", p.ReturnAt, sunset)
	}
	if !p.ReturnAt.After(p.DepartAt) {
		return fmt.Errorf("return %s must be after departure %s", p.ReturnAt, p.DepartAt)
	}
	return nil
}

// SetReportDeadlineFrom sets the upload deadline relative to a return instant.
func (p *Patrol) SetReportDeadlineFrom(returnedAt time.Time) {
	p.ReportDeadline = returnedAt.Add(ReportWindow)
}

// IsReportOverdue reports whether the upload window has elapsed without any
// records having been uploaded.
func (p *Patrol) IsReportOverdue(now time.Time) bool {
	return p.State == StateReturned && now.After(p.ReportDeadline) && !p.HasRecords()
}

// HasRecords reports whether any records have been committed.
func (p *Patrol) HasRecords() bool { return len(p.Records) > 0 }

// AddRecord appends a record, replacing any with the same ID (idempotent).
func (p *Patrol) AddRecord(rec PatrolRecord) {
	for i, r := range p.Records {
		if r.ID == rec.ID || (rec.IdempotencyKey != "" && r.IdempotencyKey == rec.IdempotencyKey) {
			p.Records[i] = rec
			return
		}
	}
	p.Records = append(p.Records, rec)
}

// HasRecordKey reports whether a record with the given idempotency key is
// already committed.
func (p *Patrol) HasRecordKey(key string) bool {
	if key == "" {
		return false
	}
	for _, r := range p.Records {
		if r.IdempotencyKey == key {
			return true
		}
	}
	return false
}
