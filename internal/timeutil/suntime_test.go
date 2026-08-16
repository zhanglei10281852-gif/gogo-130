package timeutil_test

import (
	"testing"
	"time"

	"github.com/forest/patrol-scheduler/internal/timeutil"
)

var (
	testZone = time.FixedZone("CST", 8*3600)
	testLoc  = timeutil.Location{Latitude: 27.85, Longitude: 113.15}
)

func TestSunriseBeforeSunsetSameDay(t *testing.T) {
	date := time.Date(2026, time.June, 15, 0, 0, 0, 0, testZone)
	se := timeutil.Compute(date, testLoc)
	if !se.Valid {
		t.Fatal("expected a valid sun event")
	}
	if !se.Sunrise.Before(se.Sunset) {
		t.Fatalf("sunrise %s not before sunset %s", se.Sunrise, se.Sunset)
	}
	if se.Sunrise.Day() != 15 || se.Sunset.Day() != 15 {
		t.Fatalf("expected same calendar day, got sunrise day %d sunset day %d", se.Sunrise.Day(), se.Sunset.Day())
	}
}

func TestSunEventReasonableBounds(t *testing.T) {
	date := time.Date(2026, time.June, 21, 0, 0, 0, 0, testZone)
	se := timeutil.Compute(date, testLoc)
	if !se.Valid {
		t.Fatal("expected a valid sun event")
	}
	if se.Sunrise.Hour() < 4 || se.Sunrise.Hour() > 7 {
		t.Fatalf("sunrise hour %d out of expected range", se.Sunrise.Hour())
	}
	if se.Sunset.Hour() < 17 || se.Sunset.Hour() > 20 {
		t.Fatalf("sunset hour %d out of expected range", se.Sunset.Hour())
	}
}

func TestPolarDayNoSunEvent(t *testing.T) {
	polar := timeutil.Location{Latitude: 85.0, Longitude: 0.0}
	date := time.Date(2026, time.June, 21, 0, 0, 0, 0, time.UTC)
	se := timeutil.Compute(date, polar)
	if se.Valid {
		t.Fatal("expected no sun event near the pole in summer")
	}
}
