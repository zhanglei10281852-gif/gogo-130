// Package domain defines the core entities, state machine and business rules
// for forest patrol scheduling. It is free of I/O concerns: persistence and
// transport are handled by upper layers.
package domain

import (
	"fmt"
	"time"
)

// ResourceKind identifies a reservable resource type.
type ResourceKind string

const (
	ResourceVehicle   ResourceKind = "vehicle"
	ResourceEquipment ResourceKind = "equipment"
	ResourcePersonnel ResourceKind = "personnel"
)

// EquipmentKind enumerates tracked patrol supplies.
type EquipmentKind string

const (
	EquipmentLocator  EquipmentKind = "locator"   // 定位仪
	EquipmentFirstAid EquipmentKind = "first_aid" // 应急药品
	EquipmentRadio    EquipmentKind = "radio"     // 对讲机
)

// Ranger is a forest patrol officer.
type Ranger struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	StationID string `json:"station_id"`
}

// Vehicle is a patrol vehicle.
type Vehicle struct {
	ID       string `json:"id"`
	Plate    string `json:"plate"`
	Capacity int    `json:"capacity"`
}

// Equipment is a reservable supply item.
type Equipment struct {
	ID   string        `json:"id"`
	Kind EquipmentKind `json:"kind"`
	Name string        `json:"name"`
}

// Route describes a patrol route with the fire checkpoints and watchtowers it
// passes through.
type Route struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Checkpoints []string `json:"checkpoints"`
	Watchtowers []string `json:"watchtowers"`
}

// Catalog holds the station's reservable resources and the full set of fire
// checkpoints and watchtowers that must be covered during the high fire risk
// season.
type Catalog struct {
	StationID   string      `json:"station_id"`
	Rangers     []Ranger    `json:"rangers"`
	Vehicles    []Vehicle   `json:"vehicles"`
	Equipment   []Equipment `json:"equipment"`
	Routes      []Route     `json:"routes"`
	Checkpoints []string    `json:"checkpoints"`
	Watchtowers []string    `json:"watchtowers"`
}

// FireRiskSeason reports whether a date falls in the high fire risk period,
// which runs from November through May of the following year.
func FireRiskSeason(t time.Time) bool {
	m := t.Month()
	return m >= time.November || m <= time.May
}

// CoveredPoints returns the union of checkpoints and watchtowers covered by
// the supplied route IDs.
func (c *Catalog) CoveredPoints(routeIDs []string) (checkpoints, watchtowers map[string]bool) {
	checkpoints = make(map[string]bool)
	watchtowers = make(map[string]bool)
	byID := make(map[string]Route, len(c.Routes))
	for _, r := range c.Routes {
		byID[r.ID] = r
	}
	for _, id := range routeIDs {
		r, ok := byID[id]
		if !ok {
			continue
		}
		for _, cp := range r.Checkpoints {
			checkpoints[cp] = true
		}
		for _, wt := range r.Watchtowers {
			watchtowers[wt] = true
		}
	}
	return
}

// FullyCovered reports whether the selected routes cover every fire checkpoint
// and watchtower in the catalog.
func (c *Catalog) FullyCovered(routeIDs []string) bool {
	cps, wts := c.CoveredPoints(routeIDs)
	for _, cp := range c.Checkpoints {
		if !cps[cp] {
			return false
		}
	}
	for _, wt := range c.Watchtowers {
		if !wts[wt] {
			return false
		}
	}
	return true
}

// ValidateRangers checks that every supplied ranger ID exists in the catalog.
func (c *Catalog) ValidateRangers(ids []string) error {
	set := make(map[string]bool, len(c.Rangers))
	for _, r := range c.Rangers {
		set[r.ID] = true
	}
	for _, id := range ids {
		if !set[id] {
			return fmt.Errorf("ranger %q not found in catalog", id)
		}
	}
	return nil
}

// SampleCatalog returns a realistic seeded catalog for a demonstration station.
func SampleCatalog(stationID string) Catalog {
	return Catalog{
		StationID: stationID,
		Rangers: []Ranger{
			{ID: "R-01", Name: "张志强", StationID: stationID},
			{ID: "R-02", Name: "李卫东", StationID: stationID},
			{ID: "R-03", Name: "王海燕", StationID: stationID},
			{ID: "R-04", Name: "赵建国", StationID: stationID},
			{ID: "R-05", Name: "陈晓明", StationID: stationID},
		},
		Vehicles: []Vehicle{
			{ID: "V-01", Plate: "林巡-1001", Capacity: 6},
			{ID: "V-02", Plate: "林巡-1002", Capacity: 4},
		},
		Equipment: []Equipment{
			{ID: "E-LOC-1", Kind: EquipmentLocator, Name: "定位仪-1"},
			{ID: "E-LOC-2", Kind: EquipmentLocator, Name: "定位仪-2"},
			{ID: "E-MED-1", Kind: EquipmentFirstAid, Name: "应急药品箱-1"},
			{ID: "E-RAD-1", Kind: EquipmentRadio, Name: "对讲机-1"},
			{ID: "E-RAD-2", Kind: EquipmentRadio, Name: "对讲机-2"},
		},
		Routes: []Route{
			{ID: "RT-N", Name: "北线", Checkpoints: []string{"CP-N1", "CP-N2"}, Watchtowers: []string{"WT-1"}},
			{ID: "RT-S", Name: "南线", Checkpoints: []string{"CP-S1", "CP-S2"}, Watchtowers: []string{"WT-2"}},
			{ID: "RT-E", Name: "东线", Checkpoints: []string{"CP-E1"}, Watchtowers: []string{"WT-3"}},
		},
		Checkpoints: []string{"CP-N1", "CP-N2", "CP-S1", "CP-S2", "CP-E1"},
		Watchtowers: []string{"WT-1", "WT-2", "WT-3"},
	}
}
