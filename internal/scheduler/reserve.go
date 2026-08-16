package scheduler

import (
	"errors"
	"fmt"

	"github.com/forest/patrol-scheduler/internal/domain"
	"github.com/forest/patrol-scheduler/internal/store"
)

// ReservePatrol locks all resources (vehicle, equipment and rangers) for the
// patrol on its date. It enforces:
//   - the one-day-ahead reservation rule (fire-risk tasks may reserve same day),
//   - the single-holder rule (a resource is locked by at most one patrol),
//   - the days-off and double-booking rules (conflicts need chief approval),
//   - atomic multi-resource reservation with rollback on failure.
//
// When a fire-risk task preempts a same-day reservation, the previous holder is
// displaced and a conflict event is recorded so both dispatchers reconfirm.
func (s *Service) ReservePatrol(id string, approve bool) (domain.Patrol, error) {
	p, ok := s.store.GetPatrol(id)
	if !ok {
		return domain.Patrol{}, ErrNotFound
	}
	if p.State != domain.StateDraft {
		return domain.Patrol{}, errors.New("only draft patrols can be reserved")
	}
	now := s.now()
	dateStr := p.Date.Format("2006-01-02")
	sameDay := dateStr == now.Format("2006-01-02")

	if sameDay && !p.IsFireRisk {
		return domain.Patrol{}, ErrAdvanceReservation
	}

	approvalNeeded, err := s.checkRangerConflicts(p)
	if err != nil {
		return domain.Patrol{}, err
	}
	if approvalNeeded && !approve {
		p.ConflictFlag = true
		_, _, _ = s.store.SavePatrol(p, p.Version, now)
		return p, ErrConflictNeedsApproval
	}

	force := p.IsFireRisk && sameDay
	res := s.store.ReserveAll(p.ID, dateStr, p.ResourceIDs(), force, now)
	if !res.Acquired {
		p.ConflictFlag = true
		_, _, _ = s.store.SavePatrol(p, p.Version, now)
		return p, fmt.Errorf("%w: %s", ErrResourceHeld, formatConflicts(res.Conflicts))
	}
	p.ConflictFlag = len(res.Conflicts) > 0
	p.SetReportDeadlineFrom(p.ReturnAt)
	if err := p.Transition(domain.StateReserved, now); err != nil {
		s.store.ReleasePatrolResources(p)
		return domain.Patrol{}, err
	}
	saved, _, err := s.store.SavePatrol(p, p.Version, now)
	if err != nil {
		s.store.ReleasePatrolResources(p)
		return domain.Patrol{}, err
	}
	return saved, nil
}

func formatConflicts(cs []store.ReservationConflict) string {
	if len(cs) == 0 {
		return "unknown resource"
	}
	out := ""
	for i, c := range cs {
		if i > 0 {
			out += ", "
		}
		out += c.ResourceID + " held by " + c.HeldBy
	}
	return out
}

// checkRangerConflicts reports whether scheduling the patrol would double-book a
// ranger or reduce a ranger's monthly rest below the minimum. It does not
// mutate persistent state.
func (s *Service) checkRangerConflicts(p domain.Patrol) (bool, error) {
	dateStr := p.Date.Format("2006-01-02")
	year, month := p.Date.Year(), p.Date.Month()
	totalDays := domain.DaysInMonth(year, month)

	for _, existing := range s.store.ListPatrols() {
		if existing.ID == p.ID || existing.State == domain.StateCancelled {
			continue
		}
		if existing.Date.Format("2006-01-02") != dateStr {
			continue
		}
		for _, er := range existing.RangerIDs {
			for _, rid := range p.RangerIDs {
				if er == rid {
					return true, nil
				}
			}
		}
	}

	for _, rid := range p.RangerIDs {
		duty := s.store.RangerDutyDays(rid, year, month)
		duty[dateStr] = true
		rest := totalDays - len(duty)
		if rest < domain.MinDaysOff {
			return true, nil
		}
	}
	return false, nil
}
