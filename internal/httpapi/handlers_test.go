package httpapi_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/forest/patrol-scheduler/internal/domain"
	"github.com/forest/patrol-scheduler/internal/httpapi"
	"github.com/forest/patrol-scheduler/internal/scheduler"
	"github.com/forest/patrol-scheduler/internal/store"
	"github.com/forest/patrol-scheduler/internal/timeutil"
)

var (
	apiZone = time.FixedZone("CST", 8*3600)
	apiLoc  = timeutil.Location{Latitude: 27.85, Longitude: 113.15}
)

type apiClock struct{ t time.Time }

func (c *apiClock) now() time.Time { return c.t }

type fakeUploader struct{ fail atomic.Bool }

func (f *fakeUploader) Upload(domain.PatrolRecord) error {
	if f.fail.Load() {
		return errNetwork
	}
	return nil
}

var errNetwork = errString("network unavailable")

type errString string

func (e errString) Error() string { return string(e) }

func setup(t *testing.T, clk *apiClock, up scheduler.Uploader) (*httptest.Server, *store.Store, *store.UploadCache, *scheduler.Recovery) {
	t.Helper()
	cat := domain.SampleCatalog("ST-API")
	st := store.NewStore(cat)
	cache := store.NewUploadCache()
	opts := []scheduler.Option{scheduler.WithZone(apiZone), scheduler.WithNow(clk.now), scheduler.WithBackoff(0)}
	if up != nil {
		opts = append(opts, scheduler.WithUploader(up))
	}
	svc := scheduler.NewService(st, cache, apiLoc, opts...)
	rec := scheduler.NewRecovery(svc, st, cache)
	srv := httptest.NewServer(httpapi.NewRouter(svc, st, cache, rec))
	return srv, st, cache, rec
}

func doJSON(t *testing.T, srv *httptest.Server, method, path string, body, dst any) int {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, srv.URL+path, rdr)
	if err != nil {
		t.Fatal(err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if dst != nil {
		_ = json.NewDecoder(resp.Body).Decode(dst)
	} else {
		_, _ = io.Copy(io.Discard, resp.Body)
	}
	return resp.StatusCode
}

func patrolBody(id string, day int, rangers, routes []string, fireRisk bool) map[string]any {
	date := time.Date(2026, time.June, day, 0, 0, 0, 0, apiZone)
	se := timeutil.Compute(date, apiLoc)
	return map[string]any{
		"id":            id,
		"station_id":    "ST-API",
		"ranger_ids":    rangers,
		"vehicle_id":    "V-01",
		"equipment_ids": []string{"E-LOC-1", "E-MED-1", "E-RAD-1"},
		"route_ids":     routes,
		"date":          date.Format("2006-01-02"),
		"depart_at":     se.Sunrise.Add(time.Hour).Format(time.RFC3339),
		"return_at":     se.Sunset.Add(-time.Hour).Format(time.RFC3339),
		"is_fire_risk":  fireRisk,
		"created_by":    "dispatcher-A",
	}
}

func TestHTTPCreateListGet(t *testing.T) {
	clk := &apiClock{t: time.Date(2026, 6, 15, 7, 0, 0, 0, apiZone)}
	srv, _, _, _ := setup(t, clk, nil)
	defer srv.Close()

	var p domain.Patrol
	if s := doJSON(t, srv, "POST", "/api/patrols", patrolBody("H-1", 16, []string{"R-01", "R-02"}, []string{"RT-N"}, false), &p); s != 201 {
		t.Fatalf("create status=%d want 201", s)
	}
	if p.State != domain.StateDraft {
		t.Fatalf("state=%s want draft", p.State)
	}
	var list []domain.Patrol
	if s := doJSON(t, srv, "GET", "/api/patrols", nil, &list); s != 200 {
		t.Fatalf("list status=%d", s)
	}
	if len(list) != 1 {
		t.Fatalf("list len=%d want 1", len(list))
	}
	var got domain.Patrol
	if s := doJSON(t, srv, "GET", "/api/patrols/H-1", nil, &got); s != 200 {
		t.Fatalf("get status=%d", s)
	}
	if s := doJSON(t, srv, "GET", "/api/patrols/missing", nil, nil); s != 404 {
		t.Fatalf("missing status=%d want 404", s)
	}
}

func TestHTTPLifecycle(t *testing.T) {
	clk := &apiClock{t: time.Date(2026, 6, 15, 7, 0, 0, 0, apiZone)}
	srv, _, _, _ := setup(t, clk, nil)
	defer srv.Close()

	if s := doJSON(t, srv, "POST", "/api/patrols", patrolBody("L-1", 16, []string{"R-01", "R-02"}, []string{"RT-N"}, false), nil); s != 201 {
		t.Fatalf("create status=%d", s)
	}
	if s := doJSON(t, srv, "POST", "/api/patrols/L-1/reserve", map[string]any{"approve": false}, nil); s != 200 {
		t.Fatalf("reserve status=%d", s)
	}
	if s := doJSON(t, srv, "POST", "/api/patrols/L-1/dispatch", nil, nil); s != 200 {
		t.Fatalf("dispatch status=%d", s)
	}
	clk.t = time.Date(2026, 6, 16, 6, 0, 0, 0, apiZone)
	if s := doJSON(t, srv, "POST", "/api/patrols/L-1/depart", nil, nil); s != 200 {
		t.Fatalf("depart status=%d", s)
	}
	clk.t = time.Date(2026, 6, 16, 17, 0, 0, 0, apiZone)
	if s := doJSON(t, srv, "POST", "/api/patrols/L-1/return", nil, nil); s != 200 {
		t.Fatalf("return status=%d", s)
	}
	clk.t = time.Date(2026, 6, 16, 18, 0, 0, 0, apiZone)
	var p domain.Patrol
	if s := doJSON(t, srv, "POST", "/api/patrols/L-1/records", map[string]any{"idempotency_key": "k1", "kind": "track", "content": "x"}, &p); s != 200 {
		t.Fatalf("records status=%d", s)
	}
	if p.State != domain.StateReported {
		t.Fatalf("state=%s want reported", p.State)
	}
	if s := doJSON(t, srv, "POST", "/api/patrols/L-1/archive", nil, nil); s != 200 {
		t.Fatalf("archive status=%d", s)
	}
}

func TestHTTPUploadCachedAndRetry(t *testing.T) {
	up := &fakeUploader{}
	clk := &apiClock{t: time.Date(2026, 6, 15, 7, 0, 0, 0, apiZone)}
	srv, _, cache, rec := setup(t, clk, up)
	defer srv.Close()

	doJSON(t, srv, "POST", "/api/patrols", patrolBody("U-1", 16, []string{"R-01", "R-02"}, []string{"RT-N"}, false), nil)
	doJSON(t, srv, "POST", "/api/patrols/U-1/reserve", map[string]any{"approve": false}, nil)
	doJSON(t, srv, "POST", "/api/patrols/U-1/dispatch", nil, nil)
	clk.t = time.Date(2026, 6, 16, 6, 0, 0, 0, apiZone)
	doJSON(t, srv, "POST", "/api/patrols/U-1/depart", nil, nil)
	clk.t = time.Date(2026, 6, 16, 17, 0, 0, 0, apiZone)
	doJSON(t, srv, "POST", "/api/patrols/U-1/return", nil, nil)

	up.fail.Store(true)
	if s := doJSON(t, srv, "POST", "/api/patrols/U-1/records", map[string]any{"idempotency_key": "uk", "kind": "track", "content": "x"}, nil); s != 202 {
		t.Fatalf("records status=%d want 202 (cached)", s)
	}
	if cache.Count() != 1 {
		t.Fatalf("cache=%d want 1", cache.Count())
	}
	rec.RetryUploads()
	if cache.Count() != 1 {
		t.Fatalf("cache=%d want 1 after failed retry", cache.Count())
	}
	up.fail.Store(false)
	rec.RetryUploads()
	if cache.Count() != 0 {
		t.Fatalf("cache=%d want 0 after recovery", cache.Count())
	}
	var p domain.Patrol
	doJSON(t, srv, "GET", "/api/patrols/U-1", nil, &p)
	if p.State != domain.StateReported {
		t.Fatalf("state=%s want reported", p.State)
	}
}

func TestHTTPAssessment(t *testing.T) {
	clk := &apiClock{t: time.Date(2026, 6, 15, 7, 0, 0, 0, apiZone)}
	srv, _, _, _ := setup(t, clk, nil)
	defer srv.Close()

	doJSON(t, srv, "POST", "/api/patrols", patrolBody("A-1", 16, []string{"R-01", "R-02"}, []string{"RT-N"}, false), nil)
	doJSON(t, srv, "POST", "/api/patrols/A-1/reserve", map[string]any{"approve": false}, nil)
	doJSON(t, srv, "POST", "/api/patrols/A-1/dispatch", nil, nil)
	clk.t = time.Date(2026, 6, 16, 6, 0, 0, 0, apiZone)
	doJSON(t, srv, "POST", "/api/patrols/A-1/depart", nil, nil)
	clk.t = time.Date(2026, 6, 16, 17, 0, 0, 0, apiZone)
	doJSON(t, srv, "POST", "/api/patrols/A-1/return", nil, nil)
	clk.t = time.Date(2026, 6, 16, 18, 0, 0, 0, apiZone)
	doJSON(t, srv, "POST", "/api/patrols/A-1/records", map[string]any{"idempotency_key": "ak", "kind": "track", "content": "x"}, nil)
	doJSON(t, srv, "POST", "/api/patrols/A-1/archive", nil, nil)

	var a domain.Assessment
	if s := doJSON(t, srv, "GET", "/api/assessments/ST-API/2026/6", nil, &a); s != 200 {
		t.Fatalf("assessment status=%d", s)
	}
	if len(a.Stats) != 5 {
		t.Fatalf("stats=%d want 5", len(a.Stats))
	}
	found := false
	for _, st := range a.Stats {
		if st.RangerID == "R-01" && st.PatrolsCompleted == 1 {
			found = true
		}
	}
	if !found {
		t.Fatal("expected R-01 with 1 completed patrol")
	}
}

func TestHTTPConflicts(t *testing.T) {
	clk := &apiClock{t: time.Date(2026, 6, 15, 7, 0, 0, 0, apiZone)}
	srv, _, _, _ := setup(t, clk, nil)
	defer srv.Close()

	doJSON(t, srv, "POST", "/api/patrols", patrolBody("C-1", 16, []string{"R-01", "R-02"}, []string{"RT-N"}, false), nil)
	doJSON(t, srv, "POST", "/api/patrols/C-1/reserve", map[string]any{"approve": false}, nil)
	doJSON(t, srv, "POST", "/api/patrols", patrolBody("C-2", 16, []string{"R-01", "R-03"}, []string{"RT-S"}, false), nil)
	doJSON(t, srv, "POST", "/api/patrols/C-2/reserve", map[string]any{"approve": true}, nil)

	var conflicts []store.ConflictEvent
	if s := doJSON(t, srv, "GET", "/api/conflicts", nil, &conflicts); s != 200 {
		t.Fatalf("conflicts status=%d", s)
	}
	if len(conflicts) == 0 {
		t.Fatal("expected at least one conflict event from the double booking")
	}
}
