// Package timeutil computes sunrise and sunset times for a geographic
// location using the NOAA solar position algorithm. The results are used by
// the scheduling domain to enforce the "depart after sunrise, return before
// sunset" patrol rule.
package timeutil

import (
	"math"
	"time"
)

// Location holds geographic coordinates in decimal degrees.
type Location struct {
	Latitude  float64
	Longitude float64
}

// SunEvent holds the sunrise and sunset times for a calendar date.
type SunEvent struct {
	Sunrise time.Time
	Sunset  time.Time
	Valid   bool
}

const (
	julianEpoch = 2440587.5
	zenith      = 90.833 // official sunrise/sunset zenith angle in degrees
)

func toRad(deg float64) float64 { return deg * math.Pi / 180.0 }
func toDeg(rad float64) float64 { return rad * 180.0 / math.Pi }

func mod360(x float64) float64 {
	x = math.Mod(x, 360.0)
	if x < 0 {
		x += 360.0
	}
	return x
}

// Compute returns sunrise and sunset for the calendar date of the supplied
// time (interpreted in its own timezone) at the given location.
func Compute(date time.Time, loc Location) SunEvent {
	year, month, day := date.Date()

	// Julian day at 12:00 UTC of the calendar date.
	utcNoon := time.Date(year, month, day, 12, 0, 0, 0, time.UTC)
	julian := float64(utcNoon.Unix())/86400.0 + julianEpoch
	t := (julian - 2451545.0) / 36525.0

	l0 := mod360(280.46646 + t*(36000.76983+t*0.0003032))
	m := 357.52911 + t*(35999.05029-t*0.0001537)
	e := 0.016708634 - t*(0.000042037+t*0.0000001267)
	cent := math.Sin(toRad(m))*(1.914602-t*(0.004817+t*0.000014)) +
		math.Sin(toRad(2*m))*(0.019993-t*0.000101) +
		math.Sin(toRad(3*m))*0.000289
	trueLong := l0 + cent
	appLong := trueLong - 0.00569 - 0.00478*math.Sin(toRad(125.04-1934.136*t))
	epsilon0 := 23 + (26+(21.448-t*(46.815+t*(0.00059-t*0.001813)))/60)/60
	epsilon := epsilon0 + 0.00256*math.Cos(toRad(125.04-1934.136*t))
	declination := toDeg(math.Asin(math.Sin(toRad(epsilon)) * math.Sin(toRad(appLong))))

	y := math.Pow(math.Tan(toRad(epsilon/2)), 2)
	eoT := 4 * toDeg(
		y*math.Sin(2*toRad(l0))-
			2*e*math.Sin(toRad(m))+
			4*e*y*math.Sin(toRad(m))*math.Cos(2*toRad(l0))-
			0.5*y*y*math.Sin(4*toRad(l0))-
			1.25*e*e*math.Sin(2*toRad(m)))

	cosH := (math.Cos(toRad(zenith)) - math.Sin(toRad(loc.Latitude))*math.Sin(toRad(declination))) /
		(math.Cos(toRad(loc.Latitude)) * math.Cos(toRad(declination)))

	se := SunEvent{Valid: false}
	if cosH > 1 || cosH < -1 || math.IsNaN(cosH) {
		return se // polar day/night: no sunrise or sunset
	}
	h := toDeg(math.Acos(cosH))
	sunriseMin := 720 - 4*loc.Longitude - eoT - 4*h
	sunsetMin := 720 - 4*loc.Longitude - eoT + 4*h

	utcMidnight := time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
	zone := date.Location()
	se.Sunrise = utcMidnight.Add(time.Duration(sunriseMin * 60 * float64(time.Second))).In(zone)
	se.Sunset = utcMidnight.Add(time.Duration(sunsetMin * 60 * float64(time.Second))).In(zone)
	se.Valid = true
	return se
}
