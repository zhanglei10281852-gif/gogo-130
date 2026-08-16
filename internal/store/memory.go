// Package store provides the concurrency-safe in-memory persistence layer for
// patrol plans, resource reservations and conflict tracking. It implements the
// concurrency boundaries (atomic multi-resource reservation with last-write
// wins conflict recording) and the optimistic version control used to detect
// concurrent edits by multiple dispatchers.
package store

import (
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/forest/patrol-scheduler/internal/domain"
)

// ErrStaleCreate is returned when a new patrol is saved with a non-zero base
// version.
var ErrStaleCreate = errors.New("cannot create patrol with stale version")

// ResKey identifies a reservation slot: a resource reserved for a calendar
// date.
type ResKey struct {
	ResourceID string
	Date       string // YYYY-MM-DD
}

// ConflictEvent records a concurrent edit or preemption that requires
// dispatcher reconfirmation.
type ConflictEvent struct {
	ID         string    `json:"id"`
	PatrolID   string    `json:"patrol_id"`
	ResourceID string    `json:"resource_id"`
	Kind       string    `json:"kind"` // "reservation" or "edit"
	HeldBy     string    `json:"held_by"`
	At         time.Time `json:"at"`
	Resolved   bool      `json:"resolved"`
}

// ReservationConflict describes a resource already held by another patrol.
type ReservationConflict struct {
	ResourceID string
	HeldBy     string
}

// ReservationResult is the outcome of an atomic reservation attempt.
type ReservationResult struct {
	Acquired  bool
	Conflicts []ReservationConflict
}

type entry struct {
	patrol domain.Patrol
}

// Store is a concurrency-safe in-memory persistence layer.
type Store struct {
	mu           sync.Mutex
	patrols      map[string]*entry
	reservations map[ResKey]string
	conflicts    []ConflictEvent
	catalog      domain.Catalog
	conflictSeq  int
}

// NewStore creates a store seeded with the given catalog.
func NewStore(catalog domain.Catalog) *Store {
	return &Store{
		patrols:      make(map[string]*entry),
		reservations: make(map[ResKey]string),
		catalog:      catalog,
	}
}

// Catalog returns the station catalog.
func (s *Store) Catalog() domain.Catalog {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.catalog
}

// SavePatrol stores a patrol using optimistic version control. If the stored
// version differs from the supplied base version (the patrol already exists and
// was concurrently modified), a conflict is recorded and the latest write wins;
// the caller is expected to reconfirm. It returns the saved patrol, whether a
// conflict was detected and an error.
func (s *Store) SavePatrol(p domain.Patrol, baseVersion int64, now time.Time) (domain.Patrol, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, exists := s.patrols[p.ID]
	conflict := false
	if exists {
		if e.patrol.Version != baseVersion {
			conflict = true
			s.recordConflictLocked(p.ID, "", "edit", e.patrol.ID, now)
		}
		p.Version = e.patrol.Version + 1
	} else {
		if baseVersion != 0 {
			return domain.Patrol{}, false, ErrStaleCreate
		}
		p.Version = 1
	}
	p.UpdatedAt = now
	s.patrols[p.ID] = &entry{patrol: p}
	return p, conflict, nil
}

// GetPatrol returns a copy of a patrol by ID.
func (s *Store) GetPatrol(id string) (domain.Patrol, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.patrols[id]
	if !ok {
		return domain.Patrol{}, false
	}
	return e.patrol, true
}

// ListPatrols returns all patrols ordered by ID.
func (s *Store) ListPatrols() []domain.Patrol {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]domain.Patrol, 0, len(s.patrols))
	for _, e := range s.patrols {
		out = append(out, e.patrol)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// PatrolsForMonth returns patrols belonging to a station in a given month.
func (s *Store) PatrolsForMonth(stationID string, year int, month time.Month) []domain.Patrol {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []domain.Patrol
	for _, e := range s.patrols {
		p := e.patrol
		if p.StationID == stationID && p.Date.Year() == year && p.Date.Month() == month {
			out = append(out, p)
		}
	}
	return out
}

// RangerDutyDays returns the set of calendar dates a ranger is on duty in a
// month, excluding cancelled patrols.
func (s *Store) RangerDutyDays(rangerID string, year int, month time.Month) map[string]bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	days := make(map[string]bool)
	for _, e := range s.patrols {
		p := e.patrol
		if p.State == domain.StateCancelled {
			continue
		}
		if p.Date.Year() != year || p.Date.Month() != month {
			continue
		}
		for _, rid := range p.RangerIDs {
			if rid == rangerID {
				days[p.Date.Format("2006-01-02")] = true
			}
		}
	}
	return days
}

// ReserveAll attempts to atomically reserve every resource for a patrol on a
// date. When force is false and any resource is already held by another patrol,
// nothing is reserved and the conflicts are returned. When force is true
// (fire-risk same-day preemption) every resource is claimed, preempting the
// previous holders, and a conflict event is recorded for each preemption so
// both dispatchers can reconfirm.
func (s *Store) ReserveAll(patrolID, date string, resIDs []string, force bool, now time.Time) ReservationResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	var conflicts []ReservationConflict
	for _, rid := range resIDs {
		key := ResKey{rid, date}
		holder, exists := s.reservations[key]
		if exists && holder != patrolID {
			conflicts = append(conflicts, ReservationConflict{ResourceID: rid, HeldBy: holder})
		}
	}
	for _, c := range conflicts {
		s.recordConflictLocked(patrolID, c.ResourceID, "reservation", c.HeldBy, now)
	}
	if len(conflicts) > 0 && !force {
		return ReservationResult{Acquired: false, Conflicts: conflicts}
	}
	for _, rid := range resIDs {
		s.reservations[ResKey{rid, date}] = patrolID
	}
	return ReservationResult{Acquired: true, Conflicts: conflicts}
}

// ReleasePatrolResources frees every reservation held by the patrol on its
// date.
func (s *Store) ReleasePatrolResources(p domain.Patrol) {
	date := p.Date.Format("2006-01-02")
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, rid := range p.ResourceIDs() {
		key := ResKey{rid, date}
		if s.reservations[key] == p.ID {
			delete(s.reservations, key)
		}
	}
}

// Holder returns the patrol currently holding a resource slot.
func (s *Store) Holder(resourceID, date string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	h, ok := s.reservations[ResKey{resourceID, date}]
	return h, ok
}

// ListConflicts returns a copy of the conflict log.
func (s *Store) ListConflicts() []ConflictEvent {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := make([]ConflictEvent, len(s.conflicts))
	copy(cp, s.conflicts)
	return cp
}

// ResolveConflict marks a conflict as resolved.
func (s *Store) ResolveConflict(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.conflicts {
		if s.conflicts[i].ID == id {
			s.conflicts[i].Resolved = true
			return true
		}
	}
	return false
}

func (s *Store) recordConflictLocked(patrolID, resourceID, kind, heldBy string, now time.Time) {
	s.conflictSeq++
	s.conflicts = append(s.conflicts, ConflictEvent{
		ID:         fmt.Sprintf("cf-%d", s.conflictSeq),
		PatrolID:   patrolID,
		ResourceID: resourceID,
		Kind:       kind,
		HeldBy:     heldBy,
		At:         now,
	})
}
