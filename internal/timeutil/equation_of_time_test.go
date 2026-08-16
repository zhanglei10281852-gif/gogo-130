package timeutil_test

import (
	"math"
	"testing"
	"time"

	"github.com/forest/patrol-scheduler/internal/timeutil"
)

// TestSolarNoonFollowsTheEquationOfTime checks the computation over the whole year rather than
// at midsummer only.
//
// Solar noon is the midpoint of sunrise and sunset. It does not fall at clock noon: it swings
// through the year by the equation of time, which reaches about +16 minutes in early November
// and about -14 minutes in mid February and passes through zero four times. At 113.15 degrees
// east read in a +8 zone, a day with no equation of time would put solar noon at 12:27.4 local
// time, so the midpoint of sunrise and sunset has to sit that many minutes on either side of
// 12:27.4. The station's whole daylight rule is measured from these two instants, and the high
// fire risk season runs from November to May, which is exactly where the swing is largest.
func TestSolarNoonFollowsTheEquationOfTime(t *testing.T) {
	// 720 minutes of clock noon, minus four minutes per degree of longitude, plus the zone.
	const meanNoonMin = 720 - 4*113.15 + 8*60

	cases := []struct {
		month time.Month
		day   int
		eot   float64 // minutes by which solar noon runs early
	}{
		{time.January, 15, -9.4},
		{time.February, 11, -14.2}, // the yearly minimum
		{time.March, 15, -8.9},
		{time.April, 15, 0.0},
		{time.May, 14, 3.6},
		{time.June, 21, -1.8},
		{time.July, 26, -6.6},
		{time.September, 15, 4.8},
		{time.October, 15, 14.2},
		{time.November, 3, 16.5}, // the yearly maximum
		{time.December, 15, 4.9},
	}

	lowest, highest := math.Inf(1), math.Inf(-1)
	for _, c := range cases {
		date := time.Date(2026, c.month, c.day, 0, 0, 0, 0, testZone)
		se := timeutil.Compute(date, testLoc)
		if !se.Valid {
			t.Fatalf("%s: expected a valid sun event", date.Format("2006-01-02"))
		}
		if !se.Sunrise.Before(se.Sunset) {
			t.Fatalf("%s: sunrise %s not before sunset %s",
				date.Format("2006-01-02"), se.Sunrise, se.Sunset)
		}
		midnight := time.Date(2026, c.month, c.day, 0, 0, 0, 0, testZone)
		noon := se.Sunrise.Add(se.Sunset.Sub(se.Sunrise) / 2)
		noonMin := noon.Sub(midnight).Minutes()
		want := meanNoonMin - c.eot
		if math.Abs(noonMin-want) > 2 {
			t.Fatalf("%s: solar noon at %.1f minutes past midnight, want %.1f (equation of time %.1f)",
				date.Format("2006-01-02"), noonMin, want, c.eot)
		}
		if got := meanNoonMin - noonMin; got < lowest {
			lowest = got
		}
		if got := meanNoonMin - noonMin; got > highest {
			highest = got
		}
	}

	// Over the year the equation of time swings by about half an hour and no more.
	if swing := highest - lowest; swing < 25 || swing > 35 {
		t.Fatalf("the equation of time swings by %.1f minutes over the year, want about 31", swing)
	}
	if lowest < -16 || highest > 18 {
		t.Fatalf("the equation of time runs from %.1f to %.1f minutes, want about -14 to +16.5",
			lowest, highest)
	}

	// And the two instants the daylight rule is measured from land where they should on dates
	// in the high fire risk season, which is where the swing is largest.
	for _, c := range []struct {
		month      time.Month
		day        int
		sunriseMin float64 // minutes past local midnight
		sunsetMin  float64
	}{
		{time.February, 11, 7*60 + 7.8, 18*60 + 15.4},
		{time.November, 3, 6*60 + 39.9, 17*60 + 41.9},
		{time.December, 15, 7*60 + 10.9, 17*60 + 34.2},
	} {
		date := time.Date(2026, c.month, c.day, 0, 0, 0, 0, testZone)
		se := timeutil.Compute(date, testLoc)
		if !se.Valid {
			t.Fatalf("%s: expected a valid sun event", date.Format("2006-01-02"))
		}
		midnight := time.Date(2026, c.month, c.day, 0, 0, 0, 0, testZone)
		rise := se.Sunrise.Sub(midnight).Minutes()
		set := se.Sunset.Sub(midnight).Minutes()
		if math.Abs(rise-c.sunriseMin) > 3 {
			t.Fatalf("%s: sunrise at %.1f minutes past midnight, want %.1f",
				date.Format("2006-01-02"), rise, c.sunriseMin)
		}
		if math.Abs(set-c.sunsetMin) > 3 {
			t.Fatalf("%s: sunset at %.1f minutes past midnight, want %.1f",
				date.Format("2006-01-02"), set, c.sunsetMin)
		}
	}
}
