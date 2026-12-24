package battery

import (
	"encoding/json"
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tamcore/packtrace/internal/brctest"
)

const cutNote = "ends with an incomplete record"

var midnight = time.Date(2026, 2, 3, 0, 0, 0, 0, time.UTC)

// bare removes what only a native recording can state, so that the rest must equal the CSV report.
func bare(r Report) Report {
	strip := func(p Point) Point {
		c := *p.Context
		c.Captured = ""
		p.Context = &c
		return p
	}
	r.Native, r.End = nil, strip(r.End)
	if r.Start != nil {
		start := strip(*r.Start)
		r.Start = &start
	}
	r.Intervals = slices.Clone(r.Intervals)
	for i, iv := range r.Intervals {
		if iv.Result != nil {
			result := bare(*iv.Result)
			r.Intervals[i].Result = &result
		}
	}
	return r
}

func recordings(t *testing.T) map[string]string {
	t.Helper()
	paths, err := filepath.Glob("../../testdata/*.csv")
	if err != nil || len(paths) == 0 {
		t.Fatal(paths, err)
	}
	out := map[string]string{
		"missing and invalid": longHeader + "0;" + display + ";80;%\n0;" + charged + ";2000;kWh\n" +
			"0;" + cellPrefix + "007;3.851;V\n0;" + cellPrefix + "097;4.9;V\n1;" + discharged + ";-3000;kWh\n" +
			"1;" + voltage + ";9999;V\n2;" + distance + ";NaN;km\n3;" + stored + ";50000;Wh\n" +
			"60;" + display + ";70;%\n60;" + charged + ";2000;kWh\n61;" + discharged + ";-3008;kWh\n" +
			"61;" + tempPrefix + "3;0;℃\n61;" + tempPrefix + "4;12;V\n62;Unknown (x);5;furlong\n",
	}
	out["wrong block while charging"] = write(misread(charging(), 7))
	out["wrong block while driving"] = write(misread(driving(), 1))
	out["unclear block"] = write(misread(charging(), 7, 8))
	for _, p := range paths {
		out[filepath.Base(p)] = sample(t, filepath.Base(p))
	}
	return out
}

func TestNativeAgreesWithCSV(t *testing.T) {
	starts := []time.Time{midnight, midnight.Add(36672500 * time.Millisecond), midnight.Add(-5 * time.Minute)}
	for name, src := range recordings(t) {
		for _, start := range starts {
			t.Run(name+start.Format(" 15:04"), func(t *testing.T) {
				rec := brctest.FromLong(src, start)
				native := analyzeShape(t, rec.BRC())
				if native.Native == nil || native.Native.Cut {
					t.Fatalf("%+v", native.Native)
				}
				got := bare(native)
				same(t, got, analyzeShape(t, rec.Long()))
				same(t, got, analyzeShape(t, shift(rec.Long(), 0, true)))
				same(t, got, analyzeShape(t, rec.Wide(",")))
				same(t, got, analyzeShape(t, rec.Wide(";")))
				for i, iv := range native.Intervals {
					if !iv.Selectable() {
						continue
					}
					if selected, err := native.Select(i); err != nil || selected.Native == nil {
						t.Fatal(err, selected.Native)
					}
				}
			})
		}
	}
}

func TestNativeUnknownVehicleAgrees(t *testing.T) {
	p, err := Shipped.Unidentified(mappings[0].Ref)
	if err != nil {
		t.Fatal(err)
	}
	for name, src := range map[string]string{
		"full": sample(t, constantFile), "readings only": longHeader + "5;" + voltage + ";380;V\n",
	} {
		rec := brctest.FromLong(src, midnight.Add(time.Hour))
		native, err := Shipped.Analyze([]string{rec.BRC()}, p)
		if err != nil || native.Native == nil || native.End.Context.Captured == "" {
			t.Fatal(name, err, native.Native)
		}
		csv, err := Shipped.Analyze([]string{rec.Long()}, p)
		if err != nil {
			t.Fatal(name, err)
		}
		same(t, bare(native), csv)
	}
}

func TestNativeCaptureTime(t *testing.T) {
	start := time.Date(2026, 2, 3, 23, 0, 0, 0, time.UTC)
	r := analyzeShape(t, brctest.FromLong(sample(t, constantFile), start).BRC())
	want := "Capture time: Start 2026-02-03 23:00:00; end 2026-02-04 00:48:00"
	row := r.Conditions(false).Rows[0]
	if row.Label+": "+row.Text != want || row.Origin != fromExport {
		t.Fatalf("%+v", row)
	}
	if text := fmt.Sprint(r.Conditions(true)); strings.Contains(text, "2026-02") {
		t.Fatal("a sanitized report names the time", text)
	}
	if span := r.Intervals[0].Span(); span != "23:00:00 – 24:48:00" {
		t.Fatal(span)
	}
}

func TestNativeMissingValues(t *testing.T) {
	src := sample(t, constantFile)
	want := analyzeShape(t, brctest.FromLong(src, midnight).BRC())
	for _, v := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		rec := brctest.FromLong(src, midnight)
		for i := range rec.Channels {
			rec.Samples = append(rec.Samples, brctest.Sample{At: 6480, Channel: i, Value: v})
			rec.Samples = slices.Insert(rec.Samples, 0, brctest.Sample{Channel: i, Value: v})
		}
		rec.Add(6480, brctest.Channel{Label: tempPrefix + "1", Unit: "℃"}, v)
		got := analyzeShape(t, rec.BRC())
		same(t, got, want)
		if got.End.Temps.Count != 0 || got.End.Bad {
			t.Fatalf("%v became a reading: %+v", v, got.End)
		}
	}
	empty := brctest.Recording{Start: midnight}
	empty.Add(0, brctest.Channel{Label: display, Unit: unitPercent}, math.NaN())
	if _, err := Shipped.Match([]string{empty.BRC()}); err == nil || err.Error() != errNoReadings.Error() {
		t.Fatal(err)
	}
}

func TestNativeUnknownUnit(t *testing.T) {
	src := sample(t, constantFile)
	want := analyzeShape(t, brctest.FromLong(src, midnight).BRC())
	for label, bad := range map[string]bool{"[01.ENG] Something": false, tempPrefix + "1": true} {
		r := analyzeShape(t, brctest.FromLong(src+"6480;"+label+";12;furlong\n", midnight).BRC())
		if r.End.Bad != bad || r.End.Temps.Count != 0 || r.Energy != want.Energy {
			t.Errorf("%s: %+v", label, r.End)
		}
	}
	key := brctest.FromLong(strings.ReplaceAll(src, ";kWh\n", ";furlong\n"), midnight)
	_, native := Analyze([]string{key.BRC()})
	_, long := Analyze([]string{key.Long()})
	if native == nil || long == nil || native.Error() != long.Error() {
		t.Error(native, long)
	}
}

func TestNativeIncompleteEnd(t *testing.T) {
	whole := brctest.Raw(brctest.FromLong(sample(t, "drive.csv"), midnight).BRC())
	want := bare(analyzeShape(t, string(whole)))
	for name, full := range map[string]brctest.Raw{
		"sample":  slices.Clone(whole).Sample(99999, -3, 5),
		"channel": slices.Clone(whole).Channel(4711, "New", 14),
		"fault":   slices.Clone(whole).Fault(midnight, brctest.Fault),
		"position": slices.Clone(whole).Position(brctest.Place{At: 9999, Latitude: brctest.Position,
			Longitude: brctest.Longitude}),
	} {
		for end := len(whole) + 1; end < len(full); end++ {
			r := analyzeShape(t, string(full[:end]))
			if n := strings.Count(strings.Join(r.Warnings(), " "), cutNote); n != 1 {
				t.Fatalf("%s cut at %d: %d notes", name, end-len(whole), n)
			}
			same(t, bare(r), want)
		}
	}
}

// The text formats trim white space. The last byte of a native file can look like it.
func TestNativeKeepsLastByte(t *testing.T) {
	whole := brctest.Raw(brctest.FromLong(sample(t, "drive.csv"), midnight).BRC()).Channel(4711, "Other", 0)
	for _, last := range []uint64{'\t', '\n', '\r', ' '} {
		src := slices.Clone(whole).Sample(99999, 4711, math.Float64frombits(last<<56))
		if r := analyzeShape(t, string(src)); r.Native.Cut {
			t.Errorf("byte %#x was trimmed", last)
		}
	}
}

func TestNativeMatch(t *testing.T) {
	var b strings.Builder
	b.WriteString(sample(t, constantFile))
	for i := range 96 {
		fmt.Fprintf(&b, "6480;%s%03d;3.7;V\n", cellPrefix, i+1)
	}
	for i := range 24 {
		fmt.Fprintf(&b, "6480;%s%d;20;℃\n", tempPrefix, i+1)
	}
	for model, want := range map[string]struct {
		how     Provenance
		decided bool
	}{"Skoda Enyaq": {Detected, true}, "": {ByDefault, true}, "Other\xffcar": {"", false}} {
		rec := brctest.FromLong(b.String(), midnight)
		rec.Model = model
		m, err := Shipped.Match([]string{rec.BRC()})
		if err != nil {
			t.Fatal(err)
		}
		if _, how, decided := Shipped.Decide(m, nil); how != want.how || decided != want.decided {
			t.Errorf("%q: %s %v", model, how, decided)
		}
		if text := fmt.Sprint(m.Fits[0].For, m.Fits[0].Against); strings.Contains(strings.ToLower(text), "enyaq") {
			t.Error("the evidence quotes the connection profile", text)
		}
	}
}

func TestNativeNeedsOneFile(t *testing.T) {
	src, txt := brctest.FromLong(sample(t, "drive.csv"), midnight).BRC(), sample(t, startFile)
	for _, files := range [][]string{{src, src}, {src, txt}, {txt, src}} {
		if _, err := Shipped.Match(files); err == nil || !strings.Contains(err.Error(), "one recording") {
			t.Error(err)
		}
	}
}

func TestNativeHidesMetadata(t *testing.T) {
	r := analyzeShape(t, brctest.FromLong(sample(t, constantFile), midnight).WithLocation().BRC())
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	noCanary(t, string(data)+fmt.Sprint(r.Warnings(), r.Conditions(false), r.Validation(Profile{})))
}

func TestNativeExcludesWrongBlock(t *testing.T) {
	start := midnight.Add(23*time.Hour + 50*time.Minute)
	read := func(blocks []block) string { return brctest.FromLong(write(blocks), start).BRC() }
	want, src := analyzeShape(t, read(charging())), read(misread(charging(), 7))
	got := analyzeShape(t, src[:len(src)-1])
	if got.Algorithm != "segments/5" || got.Energy != chargedEnergy || !got.Native.Cut {
		t.Fatalf("%+v", got)
	}
	if again, err := got.Select(0); err != nil || again.Native == nil || !slices.Equal(again.Misread, got.Misread) {
		t.Error("a selection lost the notices", err)
	}
	at := start.Sub(midnight).Seconds() + charging()[7].at
	has(t, strings.Join(got.Warnings(), " "), "1 displayed charge reading ", "5.0% at "+clock(at), "1 BMS charge reading ",
		cutNote)
	if got.Start.Context.Captured != want.Start.Context.Captured || got.End.Context.Captured != want.End.Context.Captured {
		t.Error("the second pass changed the capture time")
	}
	if got.Drawn != want.Drawn || got.Returned != want.Returned || !slices.Equal(shape(got), shape(want)) {
		t.Error("the wrong block changed the interval")
	}
}

// A recording is read at most twice, however many readings are wrong.
func TestNativeSecondPassIsBounded(t *testing.T) {
	cost := func(wrong int) float64 {
		blocks := make([]block, 201)
		for i := range blocks {
			soc := 20 + 0.35*float64(i)
			blocks[i] = block{at: float64(60 * i), soc: soc, bms: soc + 2, in: 2000 + 0.77*(soc-20), out: 3000, odo: 1000}
		}
		for i := range wrong {
			blocks[3+4*i].soc = 5
		}
		src := brctest.FromLong(write(blocks), midnight).BRC()
		r, err := Analyze([]string{src})
		if excluded := strings.Join(r.Misread, " "); err != nil ||
			wrong > 0 && !strings.HasPrefix(excluded, fmt.Sprintf("%d displayed charge reading", wrong)) {
			t.Fatal(wrong, err, excluded)
		}
		return testing.AllocsPerRun(1, func() { _, _ = Analyze([]string{src}) })
	}
	once := cost(0)
	for _, wrong := range []int{1, 40} {
		if twice := cost(wrong); twice > 3*once {
			t.Errorf("%d wrong blocks: %.0f allocations instead of %.0f", wrong, twice, once)
		}
	}
}
