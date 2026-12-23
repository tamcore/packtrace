package battery

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

const recordingFile = "csv"

// numbered adds the charge counter and temperature sensors to the shared mapping.
func numbered() Mapping {
	m := shared()
	m.Sources = append(m.Sources,
		Source{Signal: ChargedEnergy, Labels: []string{"In"}, Units: []string{unitKWh}, Sign: Same, Max: 1e6},
		Source{Signal: Temperature, Labels: []string{"Temp "}, Units: []string{unitC}, Min: -60, Max: 100, Channels: 9})
	return m
}

func sized(t *testing.T, cells, temps *int) *profile {
	t.Helper()
	v := variant("synthetic-sized", numbered())
	v.CellGroups, v.TempSensors = cells, temps
	return resolved(t, numbered(), v)
}

// channelFiles writes two cells, two sensors and extra rows as a snapshot, a pair and a recording.
func channelFiles(extra ...[3]string) map[string][]string {
	rows := append([][3]string{{"Cell 1", "3.801", unitV}, {"Cell 2", "3.805", unitV}, {"Temp 1", "20", unitC},
		{"Temp 2", "0", unitC}}, extra...)
	var txt, csv strings.Builder
	for _, r := range rows {
		fmt.Fprintf(&txt, "%s: %s %s\n", r[0], r[1], r[2])
		fmt.Fprintf(&csv, "0;%s;%s;%s\n", r[0], r[1], r[2])
	}
	return map[string][]string{
		"snapshot": {txt.String()},
		"pair": {"Charge: 80 %\nOut: 100 kWh\nIn: 50 kWh\n" + txt.String(),
			"Charge: 60 %\nOut: 115 kWh\nIn: 50 kWh\n"},
		recordingFile: {"SECONDS;PID;VALUE;UNITS\n0;Charge;80;%\n0;Out;100;kWh\n0;In;50;kWh\n" + csv.String() +
			"60;Charge;60;%\n60;Out;115;kWh\n60;In;50;kWh"},
	}
}

func firstPoint(r Report) Point {
	if r.Start != nil {
		return *r.Start
	}
	return r.End
}

var (
	strayCell   = [3]string{"Cell 8", "4.9", unitV}
	straySensor = [3]string{"Temp 6", "90", unitC}
)

func TestChannelsBeyondDeclaredCount(t *testing.T) {
	p, clean := sized(t, new(2), new(2)), channelFiles()
	for name, files := range channelFiles(strayCell, [3]string{"Cell 5", "9999", unitV}, straySensor) {
		got, want := analyzed(t, p, files...), analyzed(t, p, clean[name]...)
		if len(got.Excess) != 2 || len(want.Excess) != 0 {
			t.Fatalf("%s: %q %q", name, got.Excess, want.Excess)
		}
		has(t, strings.Join(got.Warnings(), " "), "expects 2 cell groups", "1 more, up to number 8",
			"expects 2 temperature sensors", "1 more, up to number 6")
		if a, b := fmt.Sprintf("%+v", firstPoint(got)), fmt.Sprintf("%+v", firstPoint(want)); a != b {
			t.Errorf("%s: stray channels changed the readings\n got %s\nwant %s", name, a, b)
		}
		if g := firstPoint(got); len(g.Cells.Values) != 2 || g.Cells.Max != 3.805 || g.Temps.Max != 20 {
			t.Errorf("%s: %+v %+v", name, g.Cells, g.Temps)
		}
	}
}

func TestChannelsWithinLargerOrUnknownCount(t *testing.T) {
	for name, p := range map[string]*profile{"larger": sized(t, new(8), new(6)), "unknown": sized(t, nil, nil)} {
		for format, files := range channelFiles(strayCell, straySensor) {
			r := analyzed(t, p, files...)
			g := firstPoint(r)
			if len(r.Excess) != 0 || len(g.Cells.Values) != 8 || g.Cells.Count != 3 || g.Cells.Max != 4.9 ||
				len(g.Temps.Values) != 6 || g.Temps.Count != 3 {
				t.Errorf("%s %s: %q %+v %+v", name, format, r.Excess, g.Cells, g.Temps)
			}
		}
	}
}

func TestStrayChannelKeepsInterval(t *testing.T) {
	disagreeing := channelFiles(strayCell, [3]string{"Cell 8", "4.8", unitV})[recordingFile]
	r := analyzed(t, sized(t, new(2), new(2)), disagreeing...)
	if len(r.Intervals) != 1 || r.Intervals[0].Status != Accepted || len(r.Excess) != 1 {
		t.Fatalf("%q %+v", r.Excess, r.Intervals)
	}
}

// A stray channel after the last epoch concerns the whole file, so every selected interval shows it.
func TestExcessSurvivesSelection(t *testing.T) {
	m := opposite()
	m.Sources = append(m.Sources, shared().Sources[3])
	v := variant(otherVariant, m)
	v.CellGroups = new(2)
	src := strings.TrimSpace(translate(sample(t, midtrip))) + "\n99999;Cell 3;3.8;V"
	r := analyzed(t, resolved(t, m, v), src)
	other, err := r.Select(1)
	if err != nil || len(r.Excess) != 1 || len(other.Excess) != 1 {
		t.Fatalf("%v %q %q", err, r.Excess, other.Excess)
	}
}

// channelRows writes numbered channels with one default label as TXT lines or CSV rows.
func channelRows(format string, from, last int, value string) string {
	var b strings.Builder
	for i := from; i <= last; i++ {
		fmt.Fprintf(&b, format, i, value)
	}
	return b.String()
}

func TestDefaultProfileFlagsLargerPack(t *testing.T) {
	const cellTXT, sensorTXT = cellPrefix + "%03d: %s V\n", tempPrefix + "%d: %s ℃\n"
	const cellCSV, sensorCSV = "0;" + cellPrefix + "%03d;%s;V\n", "0;" + tempPrefix + "%d;%s;℃\n"
	start, end := sample(t, "start.txt"), sample(t, "end.txt")
	header, rows, _ := strings.Cut(sample(t, "constant.csv"), "\n")
	txt := "\n" + channelRows(cellTXT, 1, 96, "3.801") + channelRows(sensorTXT, 1, 24, "20")
	csv := header + "\n" + channelRows(cellCSV, 1, 96, "3.801") + channelRows(sensorCSV, 1, 24, "20")
	const cells, sensors = "expects 96 cell groups. The export has 12 more, up to number 108",
		"expects 24 temperature sensors. The export has 1 more, up to number 25"
	moreCells, moreSensors := channelRows(cellTXT, 97, 108, "4.9"), channelRows(sensorTXT, 25, 25, "90")
	for name, c := range map[string]struct {
		clean, larger []string
		want          string
	}{
		"snapshot cells":   {[]string{start + txt}, []string{start + txt + moreCells}, cells},
		"snapshot sensors": {[]string{start + txt}, []string{start + txt + moreSensors}, sensors},
		"pair cells":       {[]string{start + txt, end}, []string{start + txt + moreCells, end}, cells},
		"pair sensors":     {[]string{start, end + txt}, []string{start, end + txt + moreSensors}, sensors},
		"csv cells":        {[]string{csv + rows}, []string{csv + channelRows(cellCSV, 97, 108, "4.9") + rows}, cells},
		"csv sensors":      {[]string{csv + rows}, []string{csv + channelRows(sensorCSV, 25, 25, "90") + rows}, sensors},
	} {
		want, err := Analyze(c.clean)
		if err != nil {
			t.Fatal(name, err)
		}
		got, err := Analyze(c.larger)
		if err != nil {
			t.Fatal(name, err)
		}
		if len(got.Excess) != 1 || !strings.Contains(strings.Join(got.Warnings(), " "), c.want) || want.Excess != nil {
			t.Errorf("%s: %q %q", name, got.Excess, want.Excess)
		}
		got.Excess = nil
		a, errA := json.Marshal(got)
		b, errB := json.Marshal(want)
		if errA != nil || errB != nil || string(a) != string(b) {
			t.Errorf("%s: extra channels changed the figures", name)
		}
	}
}

// Extra rows carry a far later time ahead of normal rows, so they would break the recording if they moved the clock.
func TestOnlyValidExtraChannelsWarn(t *testing.T) {
	header, rows, _ := strings.Cut(sample(t, "constant.csv"), "\n")
	start, end := sample(t, "start.txt"), sample(t, "end.txt")
	formats := map[string]func(label, value, unit string) []string{
		"snapshot": func(l, v, u string) []string { return []string{start + "\n" + l + ": " + v + " " + u} },
		"pair":     func(l, v, u string) []string { return []string{start + "\n" + l + ": " + v + " " + u, end} },
		recordingFile: func(l, v, u string) []string {
			return []string{header + "\n99999;" + l + ";" + v + ";" + u + "\n" + rows}
		},
	}
	cell, sensor := cellPrefix+"%03d", tempPrefix+"%d"
	for format, files := range formats {
		want := figuresJSON(t, files("unmapped", "1", unitV))
		for _, c := range []struct {
			label, value, unit string
			from, last, excess int
		}{
			{cell, "0", unitV, 97, 108, 0}, {cell, "6.5", unitV, 97, 108, 0}, {cell, "3.8", unitA, 97, 108, 0},
			{cell, "n/a", unitV, 97, 108, 0}, {cell, "", "", 97, 108, 0}, {cell, "3.8", unitV, 97, 97, 1},
			{sensor, "-99", unitC, 25, 30, 0}, {sensor, "20", unitV, 25, 30, 0}, {sensor, "n/a", unitC, 25, 30, 0},
			{sensor, "", "", 25, 30, 0}, {sensor, "0", unitC, 25, 25, 1},
		} {
			for i := c.from; i <= c.last; i++ {
				in := files(fmt.Sprintf(c.label, i), c.value, c.unit)
				r, err := Analyze(in)
				if err != nil {
					t.Fatalf("%s %d %q: %v", format, i, c.value, err)
				}
				if len(r.Excess) != c.excess || figuresJSON(t, in) != want {
					t.Errorf("%s channel %d %q %q: %q", format, i, c.value, c.unit, r.Excess)
				}
			}
		}
	}
}

// figuresJSON is the stored result without the notes on extra channels.
func figuresJSON(t *testing.T, files []string) string {
	t.Helper()
	r, err := Analyze(files)
	if err != nil {
		t.Fatal(err)
	}
	r.Excess = nil
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
