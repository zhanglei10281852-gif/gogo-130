package scheduler_test

import (
	"errors"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/forest/patrol-scheduler/internal/domain"
	"github.com/forest/patrol-scheduler/internal/scheduler"
	"github.com/forest/patrol-scheduler/internal/store"
	"github.com/forest/patrol-scheduler/internal/timeutil"
)

var (
	testZone = time.FixedZone("CST", 8*3600)
	testLoc  = timeutil.Location{Latitude: 27.85, Longitude: 113.15}
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

type fakeUploader struct{ fail atomic.Bool }

func (f *fakeUploader) Upload(domain.PatrolRecord) error {
	if f.fail.Load() {
		return errors.New("network unavailable")
	}
	return nil
}

func newService(c *clock, up *fakeUploader) (*scheduler.Service, *store.Store, *store.UploadCache) {
	cat := domain.SampleCatalog("ST-TEST")
	st := store.NewStore(cat)
	cache := store.NewUploadCache()
	opts := []scheduler.Option{
		scheduler.WithZone(testZone),
		scheduler.WithNow(c.now),
		scheduler.WithBackoff(0),
	}
	if up != nil {
		opts = append(opts, scheduler.WithUploader(up))
	}
	svc := scheduler.NewService(st, cache, testLoc, opts...)
	return svc, st, cache
}

func sunTimes(t *testing.T, day int) (time.Time, time.Time, time.Time) {
	t.Helper()
	date := time.Date(2026, time.June, day, 0, 0, 0, 0, testZone)
	se := timeutil.Compute(date, testLoc)
	if !se.Valid {
		t.Fatalf("no sun event for day %d", day)
	}
	return date, se.Sunrise.Add(time.Hour), se.Sunset.Add(-time.Hour)
}

func createPatrol(t *testing.T, svc *scheduler.Service, id string, day int, rangers, routes []string, fireRisk bool) domain.Patrol {
	t.Helper()
	date, depart, ret := sunTimes(t, day)
	p, err := svc.CreatePatrol(scheduler.CreatePatrolInput{
		ID:           id,
		StationID:    "ST-TEST",
		RangerIDs:    rangers,
		VehicleID:    "V-01",
		EquipmentIDs: []string{"E-LOC-1", "E-MED-1", "E-RAD-1"},
		RouteIDs:     routes,
		Date:         date,
		DepartAt:     depart,
		ReturnAt:     ret,
		IsFireRisk:   fireRisk,
		CreatedBy:    "dispatcher-A",
	})
	if err != nil {
		t.Fatalf("createPatrol %s: %v", id, err)
	}
	return p
}

func TestFullLifecycle(t *testing.T) {
	c := &clock{t: time.Date(2026, 6, 15, 7, 0, 0, 0, testZone)}
	svc, st, _ := newService(c, nil)
	createPatrol(t, svc, "P-1", 16, []string{"R-01", "R-02"}, []string{"RT-N"}, false)
	if _, err := svc.ReservePatrol("P-1", false); err != nil {
		t.Fatalf("reserve: %v", err)
	}
	if _, err := svc.DispatchPatrol("P-1"); err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	c.t = time.Date(2026, 6, 16, 6, 0, 0, 0, testZone)
	if _, err := svc.DepartPatrol("P-1"); err != nil {
		t.Fatalf("depart: %v", err)
	}
	c.t = time.Date(2026, 6, 16, 17, 0, 0, 0, testZone)
	if _, err := svc.ReturnPatrol("P-1"); err != nil {
		t.Fatalf("return: %v", err)
	}
	c.t = time.Date(2026, 6, 16, 18, 0, 0, 0, testZone)
	p, err := svc.UploadRecord(scheduler.UploadRecordInput{
		PatrolID:       "P-1",
		IdempotencyKey: "key-1",
		Record:         domain.PatrolRecord{Kind: "track", Content: "gps-track", UploadedAt: c.t},
	})
	if err != nil {
		t.Fatalf("upload: %v", err)
	}
	if p.State != domain.StateReported {
		t.Fatalf("state=%s want reported", p.State)
	}
	if len(p.Records) != 1 {
		t.Fatalf("records=%d want 1", len(p.Records))
	}
	if _, err := svc.ArchivePatrol("P-1"); err != nil {
		t.Fatalf("archive: %v", err)
	}
	got, _ := st.GetPatrol("P-1")
	if got.State != domain.StateArchived {
		t.Fatalf("state=%s want archived", got.State)
	}
}

func TestReserveAdvanceRule(t *testing.T) {
	c := &clock{t: time.Date(2026, 6, 16, 7, 0, 0, 0, testZone)}
	svc, _, _ := newService(c, nil)
	createPatrol(t, svc, "P-sameday", 16, []string{"R-01", "R-02"}, []string{"RT-N"}, false)
	_, err := svc.ReservePatrol("P-sameday", false)
	if !errors.Is(err, scheduler.ErrAdvanceReservation) {
		t.Fatalf("err=%v want ErrAdvanceReservation", err)
	}
}

func TestFireRiskCoverage(t *testing.T) {
	c := &clock{t: time.Date(2026, 6, 15, 7, 0, 0, 0, testZone)}
	svc, _, _ := newService(c, nil)
	date, depart, ret := sunTimes(t, 16)
	base := scheduler.CreatePatrolInput{
		StationID: "ST-TEST", RangerIDs: []string{"R-01", "R-02"}, VehicleID: "V-01",
		EquipmentIDs: []string{"E-LOC-1", "E-MED-1", "E-RAD-1"},
		Date:         date, DepartAt: depart, ReturnAt: ret, IsFireRisk: true, CreatedBy: "A",
	}
	base.ID = "P-fire-bad"
	base.RouteIDs = []string{"RT-N"}
	if _, err := svc.CreatePatrol(base); err == nil {
		t.Fatal("expected coverage error for fire-risk patrol")
	}
	base.ID = "P-fire-ok"
	base.RouteIDs = []string{"RT-N", "RT-S", "RT-E"}
	if _, err := svc.CreatePatrol(base); err != nil {
		t.Fatalf("create fire-risk with full coverage: %v", err)
	}
}

func TestFireRiskPreemption(t *testing.T) {
	c := &clock{t: time.Date(2026, 6, 15, 7, 0, 0, 0, testZone)}
	svc, st, _ := newService(c, nil)
	createPatrol(t, svc, "P-NF", 16, []string{"R-01", "R-02"}, []string{"RT-N"}, false)
	if _, err := svc.ReservePatrol("P-NF", false); err != nil {
		t.Fatalf("reserve NF: %v", err)
	}
	c.t = time.Date(2026, 6, 16, 5, 0, 0, 0, testZone)
	date, depart, ret := sunTimes(t, 16)
	fr, err := svc.CreatePatrol(scheduler.CreatePatrolInput{
		ID: "P-FR", StationID: "ST-TEST", RangerIDs: []string{"R-03", "R-04"}, VehicleID: "V-01",
		EquipmentIDs: []string{"E-LOC-2", "E-MED-1", "E-RAD-2"},
		RouteIDs:     []string{"RT-N", "RT-S", "RT-E"},
		Date:         date, DepartAt: depart, ReturnAt: ret, IsFireRisk: true, CreatedBy: "B",
	})
	if err != nil {
		t.Fatalf("create FR: %v", err)
	}
	res, err := svc.ReservePatrol("P-FR", true)
	if err != nil {
		t.Fatalf("reserve FR: %v", err)
	}
	if !res.ConflictFlag {
		t.Fatal("expected conflict flag from preemption")
	}
	_ = fr
	holder, _ := st.Holder("V-01", date.Format("2006-01-02"))
	if holder != "P-FR" {
		t.Fatalf("holder=%s want P-FR (last write wins)", holder)
	}
	if len(st.ListConflicts()) == 0 {
		t.Fatal("expected conflict events from preemption")
	}
}

func TestDoubleBookingConflict(t *testing.T) {
	c := &clock{t: time.Date(2026, 6, 15, 7, 0, 0, 0, testZone)}
	svc, _, _ := newService(c, nil)
	createPatrol(t, svc, "P-A", 16, []string{"R-01", "R-02"}, []string{"RT-N"}, false)
	if _, err := svc.ReservePatrol("P-A", false); err != nil {
		t.Fatalf("reserve A: %v", err)
	}
	createPatrol(t, svc, "P-B", 16, []string{"R-01", "R-03"}, []string{"RT-S"}, false)
	if _, err := svc.ReservePatrol("P-B", false); !errors.Is(err, scheduler.ErrConflictNeedsApproval) {
		t.Fatalf("err=%v want ErrConflictNeedsApproval", err)
	}
	if _, err := svc.ReservePatrol("P-B", true); !errors.Is(err, scheduler.ErrResourceHeld) {
		t.Fatalf("err=%v want ErrResourceHeld", err)
	}
}

func TestDaysOffApproval(t *testing.T) {
	c := &clock{t: time.Date(2026, 6, 15, 7, 0, 0, 0, testZone)}
	svc, _, _ := newService(c, nil)
	partners := []string{"R-02", "R-03", "R-04", "R-05"}
	for i := 0; i < 26; i++ {
		createPatrol(t, svc, fmt.Sprintf("DO-%d", i+1), i+1, []string{"R-01", partners[i%len(partners)]}, []string{"RT-N"}, false)
	}
	createPatrol(t, svc, "DO-27", 27, []string{"R-01", "R-02"}, []string{"RT-N"}, false)
	if _, err := svc.ReservePatrol("DO-27", false); !errors.Is(err, scheduler.ErrConflictNeedsApproval) {
		t.Fatalf("err=%v want ErrConflictNeedsApproval", err)
	}
	res, err := svc.ReservePatrol("DO-27", true)
	if err != nil {
		t.Fatalf("reserve with approval: %v", err)
	}
	if res.State != domain.StateReserved {
		t.Fatalf("state=%s want reserved", res.State)
	}
}

func TestUploadFailureRecovery(t *testing.T) {
	c := &clock{t: time.Date(2026, 6, 15, 7, 0, 0, 0, testZone)}
	up := &fakeUploader{}
	svc, st, cache := newService(c, up)
	rec := scheduler.NewRecovery(svc, st, cache)

	createPatrol(t, svc, "UP-1", 16, []string{"R-01", "R-02"}, []string{"RT-N"}, false)
	if _, err := svc.ReservePatrol("UP-1", false); err != nil {
		t.Fatalf("reserve: %v", err)
	}
	if _, err := svc.DispatchPatrol("UP-1"); err != nil {
		t.Fatalf("dispatch: %v", err)
	}
	c.t = time.Date(2026, 6, 16, 6, 0, 0, 0, testZone)
	if _, err := svc.DepartPatrol("UP-1"); err != nil {
		t.Fatalf("depart: %v", err)
	}
	c.t = time.Date(2026, 6, 16, 17, 0, 0, 0, testZone)
	if _, err := svc.ReturnPatrol("UP-1"); err != nil {
		t.Fatalf("return: %v", err)
	}

	up.fail.Store(true)
	original := time.Date(2026, 6, 16, 17, 30, 0, 0, testZone)
	_, err := svc.UploadRecord(scheduler.UploadRecordInput{
		PatrolID:       "UP-1",
		IdempotencyKey: "upl-key",
		Record:         domain.PatrolRecord{Kind: "track", Content: "gps-track", UploadedAt: original},
	})
	if !errors.Is(err, scheduler.ErrUploadCached) {
		t.Fatalf("err=%v want ErrUploadCached", err)
	}
	if cache.Count() != 1 {
		t.Fatalf("cache count=%d want 1", cache.Count())
	}
	if n := rec.RetryUploads(); n != 0 {
		t.Fatalf("delivered=%d want 0 while failing", n)
	}
	if cache.Count() != 1 {
		t.Fatalf("cache=%d want 1 after failed retry", cache.Count())
	}

	up.fail.Store(false)
	c.t = time.Date(2026, 6, 16, 18, 0, 0, 0, testZone)
	if n := rec.RetryUploads(); n != 1 {
		t.Fatalf("delivered=%d want 1 after recovery", n)
	}
	if cache.Count() != 0 {
		t.Fatalf("cache=%d want 0 after recovery", cache.Count())
	}
	got, _ := st.GetPatrol("UP-1")
	if got.State != domain.StateReported {
		t.Fatalf("state=%s want reported", got.State)
	}
	if len(got.Records) != 1 {
		t.Fatalf("records=%d want 1", len(got.Records))
	}
	if !got.Records[0].UploadedAt.Equal(original) {
		t.Fatalf("uploaded_at=%v want original %v", got.Records[0].UploadedAt, original)
	}
	if got.LateReport {
		t.Fatal("recovered within window should not be late")
	}

	if _, err := svc.UploadRecord(scheduler.UploadRecordInput{
		PatrolID:       "UP-1",
		IdempotencyKey: "upl-key",
		Record:         domain.PatrolRecord{Kind: "track", Content: "gps-track", UploadedAt: original},
	}); err != nil {
		t.Fatalf("idempotent re-upload: %v", err)
	}
	got2, _ := st.GetPatrol("UP-1")
	if len(got2.Records) != 1 {
		t.Fatalf("records=%d want 1 (no duplication)", len(got2.Records))
	}
}

func TestOverdueDetection(t *testing.T) {
	c := &clock{t: time.Date(2026, 6, 15, 7, 0, 0, 0, testZone)}
	svc, st, cache := newService(c, nil)
	rec := scheduler.NewRecovery(svc, st, cache)

	createPatrol(t, svc, "OD-1", 16, []string{"R-01", "R-02"}, []string{"RT-N"}, false)
	_, _ = svc.ReservePatrol("OD-1", false)
	_, _ = svc.DispatchPatrol("OD-1")
	c.t = time.Date(2026, 6, 16, 6, 0, 0, 0, testZone)
	_, _ = svc.DepartPatrol("OD-1")
	c.t = time.Date(2026, 6, 16, 17, 0, 0, 0, testZone)
	_, _ = svc.ReturnPatrol("OD-1")

	c.t = time.Date(2026, 6, 16, 20, 0, 0, 0, testZone)
	rec.CheckOverdue()
	got, _ := st.GetPatrol("OD-1")
	if got.State != domain.StateOverdue {
		t.Fatalf("state=%s want overdue", got.State)
	}
	if len(svc.Notifications()) == 0 {
		t.Fatal("expected an overdue notification to the chief")
	}

	c.t = time.Date(2026, 6, 16, 20, 30, 0, 0, testZone)
	p, err := svc.UploadRecord(scheduler.UploadRecordInput{
		PatrolID:       "OD-1",
		IdempotencyKey: "od-key",
		Record:         domain.PatrolRecord{Kind: "photo", Content: "evidence"},
	})
	if err != nil {
		t.Fatalf("late upload: %v", err)
	}
	if p.State != domain.StateReported {
		t.Fatalf("state=%s want reported", p.State)
	}
	if !p.LateReport {
		t.Fatal("expected late report flag on overdue-then-reported patrol")
	}
}

func TestCancelReleasesResources(t *testing.T) {
	c := &clock{t: time.Date(2026, 6, 15, 7, 0, 0, 0, testZone)}
	svc, st, _ := newService(c, nil)
	createPatrol(t, svc, "CN-1", 16, []string{"R-01", "R-02"}, []string{"RT-N"}, false)
	if _, err := svc.ReservePatrol("CN-1", false); err != nil {
		t.Fatalf("reserve: %v", err)
	}
	if _, err := svc.CancelPatrol("CN-1"); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	got, _ := st.GetPatrol("CN-1")
	if got.State != domain.StateCancelled {
		t.Fatalf("state=%s want cancelled", got.State)
	}
	date := got.Date.Format("2006-01-02")
	for _, rid := range got.ResourceIDs() {
		if _, ok := st.Holder(rid, date); ok {
			t.Fatalf("resource %s still held after cancel", rid)
		}
	}
}
