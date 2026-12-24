package battery

import "strings"

// sentence turns an error into a statement for a report.
func sentence(err error) string {
	s := err.Error()
	return strings.ToUpper(s[:1]) + strings.TrimSuffix(s[1:], ".") + "."
}

// readingsOnly shows both snapshots of an unknown vehicle whose values do not support an energy figure.
func readingsOnly(a, b readings, why error) Report {
	start := a.point()
	return Report{Kind: "Two snapshots", Start: &start, End: b.point(), Unmeasured: sentence(why)}
}

// readingsOnly shows the last values of a recording that does not support an energy figure.
func (r *recorder) readingsOnly(why error) Report {
	last := r.cur.clone()
	r.dropStale(&last)
	return Report{Kind: kindRecording, End: last.point(), CSV: true, Excess: excess(last), Unmeasured: sentence(why),
		Native: r.native, Over: last.over}
}
