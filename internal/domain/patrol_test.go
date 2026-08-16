package domain_test

import (
	"errors"
	"testing"
	"time"

	"github.com/forest/patrol-scheduler/internal/domain"
)

func mustTransition(t *testing.T, p *domain.Patrol, next domain.PatrolState) {
	t.Helper()
	if err := p.Transition(next, time.Now()); err != nil {
		t.Fatalf("transition %s -> %s: %v", p.State, next, err)
	}
}

func TestValidTransitions(t *testing.T) {
	now := time.Now()
	p := domain.Patrol{State: domain.StateDraft}
	mustTransition(t, &p, domain.StateReserved)
	mustTransition(t, &p, domain.StateDispatched)
	mustTransition(t, &p, domain.StateActive)
	mustTransition(t, &p, domain.StateReturned)
	mustTransition(t, &p, domain.StateReported)
	mustTransition(t, &p, domain.StateArchived)
	if p.State != domain.StateArchived {
		t.Fatalf("state=%s want archived", p.State)
	}
	_ = now
}

func TestInvalidTransitions(t *testing.T) {
	cases := []struct {
		from domain.PatrolState
		to   domain.PatrolState
	}{
		{domain.StateDraft, domain.StateActive},
		{domain.StateActive, domain.StateReserved},
		{domain.StateReturned, domain.StateDispatched},
		{domain.StateArchived, domain.StateDraft},
	}
	for _, c := range cases {
		p := domain.Patrol{State: c.from}
		err := p.Transition(c.to, time.Now())
		if !errors.Is(err, domain.ErrInvalidTransition) {
			t.Fatalf("%s -> %s: err=%v want ErrInvalidTransition", c.from, c.to, err)
		}
	}
}

func TestValidateTeamSize(t *testing.T) {
	p := domain.Patrol{RangerIDs: []string{"R-01"}}
	if err := p.ValidateTeam(); err == nil {
		t.Fatal("expected team-size error for single ranger")
	}
	p.RangerIDs = []string{"R-01", "R-02"}
	if err := p.ValidateTeam(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestValidateTimeWindow(t *testing.T) {
	zone := time.FixedZone("CST", 8*3600)
	sunrise := time.Date(2026, 6, 15, 5, 30, 0, 0, zone)
	sunset := time.Date(2026, 6, 15, 19, 0, 0, 0, zone)
	p := domain.Patrol{
		DepartAt: sunrise.Add(-time.Hour),
		ReturnAt: sunset.Add(-time.Hour),
	}
	if err := p.ValidateTimeWindow(sunrise, sunset); err == nil {
		t.Fatal("expected departure-before-sunrise error")
	}
	p.DepartAt = sunrise.Add(time.Hour)
	p.ReturnAt = sunset.Add(time.Hour)
	if err := p.ValidateTimeWindow(sunrise, sunset); err == nil {
		t.Fatal("expected return-after-sunset error")
	}
	p.ReturnAt = sunrise.Add(30 * time.Minute)
	if err := p.ValidateTimeWindow(sunrise, sunset); err == nil {
		t.Fatal("expected return-before-departure error")
	}
	p.ReturnAt = sunset.Add(-time.Hour)
	if err := p.ValidateTimeWindow(sunrise, sunset); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestFireRiskSeason(t *testing.T) {
	zone := time.FixedZone("CST", 8*3600)
	fireMonths := []time.Month{time.November, time.December, time.January, time.February, time.March, time.April, time.May}
	for _, m := range fireMonths {
		if !domain.FireRiskSeason(time.Date(2026, m, 15, 0, 0, 0, 0, zone)) {
			t.Fatalf("expected %s to be fire risk season", m)
		}
	}
	for _, m := range []time.Month{time.June, time.July, time.August, time.September, time.October} {
		if domain.FireRiskSeason(time.Date(2026, m, 15, 0, 0, 0, 0, zone)) {
			t.Fatalf("expected %s to NOT be fire risk season", m)
		}
	}
}

func TestFullyCovered(t *testing.T) {
	cat := domain.SampleCatalog("ST-TEST")
	if cat.FullyCovered([]string{"RT-N"}) {
		t.Fatal("single route should not cover everything")
	}
	if !cat.FullyCovered([]string{"RT-N", "RT-S", "RT-E"}) {
		t.Fatal("all routes should cover everything")
	}
}

func TestAddRecordIdempotent(t *testing.T) {
	p := domain.Patrol{}
	r1 := domain.PatrolRecord{ID: "rec-1", IdempotencyKey: "key-1", Kind: "track"}
	p.AddRecord(r1)
	p.AddRecord(r1)
	if len(p.Records) != 1 {
		t.Fatalf("records=%d want 1 (idempotent)", len(p.Records))
	}
	if !p.HasRecordKey("key-1") {
		t.Fatal("expected record key to be present")
	}
	if p.HasRecordKey("missing") {
		t.Fatal("unexpected record key")
	}
}

func TestBuildAssessment(t *testing.T) {
	cat := domain.SampleCatalog("ST-TEST")
	zone := time.FixedZone("CST", 8*3600)
	p := domain.Patrol{
		StationID:  "ST-TEST",
		State:      domain.StateArchived,
		Date:       time.Date(2026, 6, 15, 0, 0, 0, 0, zone),
		RangerIDs:  []string{"R-01", "R-02"},
		Records:    []domain.PatrolRecord{{ID: "r1"}},
		LateReport: false,
	}
	a := domain.BuildAssessment("ST-TEST", 2026, time.June, []domain.Patrol{p}, cat)
	if len(a.Stats) != 5 {
		t.Fatalf("stats=%d want 5", len(a.Stats))
	}
	var r01 *domain.RangerStat
	for i := range a.Stats {
		if a.Stats[i].RangerID == "R-01" {
			r01 = &a.Stats[i]
		}
	}
	if r01 == nil {
		t.Fatal("R-01 stat missing")
	}
	if r01.PatrolsCompleted != 1 {
		t.Fatalf("completed=%d want 1", r01.PatrolsCompleted)
	}
	if r01.OnTimeRate != 1.0 {
		t.Fatalf("on-time-rate=%v want 1", r01.OnTimeRate)
	}
	if !r01.Pass {
		t.Fatal("expected R-01 to pass")
	}
}
