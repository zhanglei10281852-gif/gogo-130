package domain

import "time"

// RangerStat holds the monthly assessment metrics for a single ranger.
type RangerStat struct {
	RangerID          string  `json:"ranger_id"`
	Name              string  `json:"name"`
	PatrolsCompleted  int     `json:"patrols_completed"`
	DaysOff           int     `json:"days_off"`
	OnTimeRate        float64 `json:"on_time_rate"`
	AnomaliesReported int     `json:"anomalies_reported"`
	Pass              bool    `json:"pass"`
}

// Assessment is the monthly station-wide assessment built from the ledger.
type Assessment struct {
	StationID string       `json:"station_id"`
	Year      int          `json:"year"`
	Month     int          `json:"month"`
	Stats     []RangerStat `json:"stats"`
}

// DaysInMonth returns the number of calendar days in a month.
func DaysInMonth(year int, month time.Month) int {
	return time.Date(year, month+1, 0, 0, 0, 0, 0, time.UTC).Day()
}

// BuildAssessment computes monthly per-ranger statistics from the supplied
// patrols. Only patrols that reached the reported or archived state count as
// completed; patrols that went overdue drag down the on-time rate. A ranger
// passes when monthly rest stays at or above MinDaysOff and the on-time rate
// is at least 0.8.
func BuildAssessment(stationID string, year int, month time.Month, patrols []Patrol, catalog Catalog) Assessment {
	totalDays := DaysInMonth(year, month)
	stats := make(map[string]*RangerStat)
	names := make(map[string]string)
	order := make([]string, 0)
	for _, r := range catalog.Rangers {
		if r.StationID != stationID {
			continue
		}
		stats[r.ID] = &RangerStat{RangerID: r.ID, Name: r.Name, DaysOff: totalDays}
		names[r.ID] = r.Name
		order = append(order, r.ID)
	}

	ensure := func(id string) {
		if _, ok := stats[id]; !ok {
			stats[id] = &RangerStat{RangerID: id, DaysOff: totalDays}
			names[id] = id
			order = append(order, id)
		}
	}

	duty := make(map[string]map[string]bool)
	onTime := make(map[string]int)
	reports := make(map[string]int)

	for i := range patrols {
		p := patrols[i]
		if p.StationID != stationID || p.Date.Year() != year || p.Date.Month() != month {
			continue
		}
		day := p.Date.Format("2006-01-02")
		completed := p.State == StateReported || p.State == StateArchived
		for _, rid := range p.RangerIDs {
			ensure(rid)
			if duty[rid] == nil {
				duty[rid] = make(map[string]bool)
			}
			if !duty[rid][day] {
				duty[rid][day] = true
				stats[rid].DaysOff--
			}
			stats[rid].AnomaliesReported += len(p.Anomalies)
			if completed {
				stats[rid].PatrolsCompleted++
				reports[rid]++
				if !p.LateReport {
					onTime[rid]++
				}
			}
		}
	}

	result := Assessment{StationID: stationID, Year: year, Month: int(month)}
	for _, rid := range order {
		s := stats[rid]
		if reports[rid] > 0 {
			s.OnTimeRate = float64(onTime[rid]) / float64(reports[rid])
		} else {
			s.OnTimeRate = 1.0
		}
		s.Pass = s.DaysOff >= MinDaysOff && s.OnTimeRate >= 0.8
		result.Stats = append(result.Stats, *s)
	}
	return result
}
