package store_test

import (
	"sync"
	"testing"
	"time"

	"github.com/forest/patrol-scheduler/internal/domain"
	"github.com/forest/patrol-scheduler/internal/store"
)

func newPatrol(id string) domain.Patrol {
	return domain.Patrol{
		ID:        id,
		State:     domain.StateDraft,
		StationID: "ST-TEST",
		Date:      time.Date(2026, 6, 16, 0, 0, 0, 0, time.UTC),
		RangerIDs: []string{"R-01", "R-02"},
		VehicleID: "V-01",
	}
}

func TestConcurrentReservationSingleWinner(t *testing.T) {
	st := store.NewStore(domain.SampleCatalog("ST-TEST"))
	date := "2026-06-16"
	const n = 20
	var wg sync.WaitGroup
	var wins int32
	var mu sync.Mutex
	wg.Add(n)
	for i := 0; i < n; i++ {
		go func(i int) {
			defer wg.Done()
			patrolID := "P-" + string(rune('A'+i))
			res := st.ReserveAll(patrolID, date, []string{"V-01"}, false, time.Now())
			mu.Lock()
			if res.Acquired {
				wins++
			}
			mu.Unlock()
		}(i)
	}
	wg.Wait()
	if wins != 1 {
		t.Fatalf("winners=%d want exactly 1", wins)
	}
	holder, ok := st.Holder("V-01", date)
	if !ok {
		t.Fatal("expected a holder")
	}
	conflicts := st.ListConflicts()
	_ = conflicts
	_ = holder
}

func TestForceReserveRecordsConflict(t *testing.T) {
	st := store.NewStore(domain.SampleCatalog("ST-TEST"))
	date := "2026-06-16"
	now := time.Now()
	if res := st.ReserveAll("P-1", date, []string{"V-01"}, false, now); !res.Acquired {
		t.Fatal("first reserve should succeed")
	}
	res := st.ReserveAll("P-2", date, []string{"V-01"}, true, now)
	if !res.Acquired {
		t.Fatal("force reserve should succeed")
	}
	if len(res.Conflicts) != 1 || res.Conflicts[0].HeldBy != "P-1" {
		t.Fatalf("conflicts=%v want P-1 held", res.Conflicts)
	}
	holder, _ := st.Holder("V-01", date)
	if holder != "P-2" {
		t.Fatalf("holder=%s want P-2 (last write wins)", holder)
	}
	if len(st.ListConflicts()) == 0 {
		t.Fatal("expected a conflict event recorded")
	}
}

func TestOptimisticVersionConflict(t *testing.T) {
	st := store.NewStore(domain.SampleCatalog("ST-TEST"))
	now := time.Now()
	p := newPatrol("P-1")
	saved, _, err := st.SavePatrol(p, 0, now)
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	if saved.Version != 1 {
		t.Fatalf("version=%d want 1", saved.Version)
	}
	base := saved.Version
	stale := saved
	stale.State = domain.StateReserved
	_, _, err = st.SavePatrol(stale, base, now.Add(time.Second))
	if err != nil {
		t.Fatalf("save stale: %v", err)
	}
	// another dispatcher uses the old base version → conflict detected
	p2 := saved
	p2.State = domain.StateDispatched
	_, conflict, err := st.SavePatrol(p2, base, now.Add(2*time.Second))
	if err != nil {
		t.Fatalf("save: %v", err)
	}
	if !conflict {
		t.Fatal("expected conflict flag for stale base version")
	}
}

func TestReleasePatrolResources(t *testing.T) {
	st := store.NewStore(domain.SampleCatalog("ST-TEST"))
	date := "2026-06-16"
	now := time.Now()
	p := newPatrol("P-1")
	if res := st.ReserveAll("P-1", date, p.ResourceIDs(), false, now); !res.Acquired {
		t.Fatal("reserve should succeed")
	}
	st.ReleasePatrolResources(p)
	for _, rid := range p.ResourceIDs() {
		if _, ok := st.Holder(rid, date); ok {
			t.Fatalf("resource %s still held after release", rid)
		}
	}
}
