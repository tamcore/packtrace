package battery

import (
	"regexp"
	"slices"
)

// readingTime matches the time of a reading in the stored text of describe.
var readingTime = regexp.MustCompile(` at \d+:\d\d:\d\d`)

// Sanitized removes the time of day, because most recordings count their time from midnight. Intervals then count from
// the start of the first one, and the stored texts about excluded readings lose their times.
func (r Report) Sanitized() Report {
	r.Misread, r.Intervals = slices.Clone(r.Misread), slices.Clone(r.Intervals)
	for i, text := range r.Misread {
		r.Misread[i] = readingTime.ReplaceAllString(text, "")
	}
	if len(r.Intervals) == 0 {
		return r
	}
	start := r.Intervals[0].From
	for i := range r.Intervals {
		r.Intervals[i].From -= start
		r.Intervals[i].To -= start
	}
	return r
}
