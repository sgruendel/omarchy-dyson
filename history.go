package main

import (
	"slices"
	"time"
)

const (
	historySpan   = 24 * time.Hour
	historyBucket = 5 * time.Minute
)

// Point holds the averages of one bucket, stamped with the bucket's start.
type Point struct {
	Time int64    `json:"t"` // Unix milliseconds
	PM25 float64  `json:"v"`
	PM10 *float64 `json:"pm10,omitzero"` // nil if there was no reading
}

// History averages one purifier's particle readings into buckets and keeps a
// day of them.
type History struct {
	Serial string  `json:"serial,omitzero"`
	Points []Point `json:"points"`
	start  time.Time
	pm25   average
	pm10   average
}

type average struct {
	sum   float64
	count int
}

func (a *average) add(value int) { a.sum += float64(value); a.count++ }
func (a average) value() float64 { return a.sum / float64(a.count) }

// SwitchTo starts over if the readings came from another purifier, and reports
// whether it did. Readings without a serial are from before it was saved.
func (h *History) SwitchTo(serial string) bool {
	other := h.Serial != "" && h.Serial != serial
	if other {
		*h = History{}
	}
	h.Serial = serial
	return other
}

// Add records a reading and reports whether it completed the previous bucket.
// pm10 may be nil.
func (h *History) Add(now time.Time, pm25 int, pm10 *int) bool {
	start := now.Truncate(historyBucket)
	closed := h.pm25.count > 0 && !start.Equal(h.start)
	if closed {
		point := Point{Time: h.start.UnixMilli(), PM25: h.pm25.value()}
		if h.pm10.count > 0 {
			point.PM10 = new(h.pm10.value())
		}
		h.Points = append(h.Points, point)
		h.pm25, h.pm10 = average{}, average{}
	}
	h.start = start
	h.pm25.add(pm25)
	if pm10 != nil {
		h.pm10.add(*pm10)
	}
	if closed {
		h.prune(now)
	}
	return closed
}

// prune also drops points from the future, left by a clock that was wrong.
func (h *History) prune(now time.Time) {
	oldest, newest := now.Add(-historySpan).UnixMilli(), now.UnixMilli()
	h.Points = slices.DeleteFunc(h.Points, func(p Point) bool { return p.Time < oldest || p.Time > newest })
	if limit := int(historySpan/historyBucket) + 1; len(h.Points) > limit {
		h.Points = h.Points[len(h.Points)-limit:]
	}
}
