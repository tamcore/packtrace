package battery

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
)

// block is one polling round. Its channels follow each other by 0.1 s, displayed charge first.
type block struct{ at, soc, bms, in, out, odo float64 }

func write(blocks []block) string {
	var b strings.Builder
	b.WriteString(longHeader)
	for _, k := range blocks {
		for i, c := range []struct {
			name, unit string
			v          float64
		}{{display, "%", k.soc}, {soc, "%", k.bms}, {charged, "kWh", k.in}, {discharged, "kWh", -k.out},
			{distance, "km", k.odo}} {
			fmt.Fprintf(&b, "%.1f;%s;%.2f;%s\n", k.at+float64(i)/10, c.name, c.v, c.unit)
		}
	}
	return b.String()
}

// line has 15 blocks 10 to 130 s apart whose charge follows the counters of a pack with 0.77 kWh per point.
func line(from, to, km float64) []block {
	out, at := make([]block, 15), 0.0
	for i := range out {
		change := (to - from) * float64(i) / 14
		out[i] = block{at: at, soc: from + change, bms: from + change + 2, in: 2000 + 0.77*max(change, 0),
			out: 3000 + 0.77*max(-change, 0), odo: 1000 + km*float64(i)}
		at += 10 + float64(i*50%130)
	}
	return out
}

const chargedEnergy = "5.39" // kWh of charging

func charging() []block { return line(40, 47, 0) }
func driving() []block  { return line(60, 40, 1) }

func misread(blocks []block, at ...int) []block {
	for _, i := range at {
		blocks[i].soc, blocks[i].bms = 5, 9
	}
	return blocks
}

// since changes block i and all later blocks.
func since(i int, blocks []block, change func(*block)) []block {
	for ; i < len(blocks); i++ {
		change(&blocks[i])
	}
	return blocks
}

func TestWrongBlockExcluded(t *testing.T) {
	for name, c := range map[string]struct {
		clean  []block
		at     int
		energy string
	}{
		"charge": {charging(), 7, chargedEnergy}, "second of a charge": {charging(), 1, chargedEnergy},
		"second last of a charge": {charging(), 13, chargedEnergy}, "drive": {driving(), 7, "15.40"},
		"second of a drive": {driving(), 1, "15.40"}, "fast charge": {line(20, 90, 0), 7, "53.90"},
	} {
		t.Run(name, func(t *testing.T) {
			want := analyzeShape(t, write(c.clean))
			src := write(misread(slices.Clone(c.clean), c.at))
			got := analyzeShape(t, src)
			if got.Selected != 0 || got.Energy != c.energy || len(got.Intervals) != 1 {
				t.Fatalf("%+v", got.Intervals)
			}
			at := clock(c.clean[c.at].at)
			has(t, strings.Join(got.Warnings(), " "), "1 displayed charge reading ", "5.0% at "+at,
				"energy counters rule out", "1 BMS charge reading ", "9.0% at ")
			reconcile(t, src, got.Intervals)
			for _, sep := range []string{",", ";"} {
				same(t, analyzeShape(t, widen(src, sep)), got)
			}
			got.Misread = nil
			same(t, got, want)
		})
	}
}

func TestUnclearReadingKept(t *testing.T) {
	between := misread(charging(), 7)
	between[8].soc, between[8].bms = 20, 22
	small := charging()
	small[7].soc -= 9
	recharge := func(b *block) { b.in += 27 }
	for name, blocks := range map[string][]block{
		"jump that stays":        since(7, charging(), func(b *block) { b.soc, b.bms = b.soc-20, b.bms-20 }),
		"counters reset":         since(7, misread(charging(), 7), func(b *block) { b.in -= 1000 }),
		"gap before the reading": since(7, misread(charging(), 7), func(b *block) { b.at += gapLimit }),
		"small jump":             small,
		"no return":              between,
		"input fits the return":  since(8, misread(charging(), 7), recharge),
		"counters explain both ways": since(7, since(8, misread(charging(), 7), recharge),
			func(b *block) { b.out += 27 }),
		"two in sequence": misread(charging(), 7, 8),
		"alternating":     misread(charging(), 6, 8),
		"first":           misread(charging(), 0),
		"last":            misread(charging(), 14),
	} {
		t.Run(name, func(t *testing.T) {
			rec, err := record(write(blocks), defaults(t))
			if err != nil || rec.misreads.lines() != nil {
				t.Fatalf("%v %q", err, rec.misreads.lines())
			}
		})
	}
}

func TestTwoWrongBlocksKeepWarning(t *testing.T) {
	r := analyzeShape(t, write(misread(charging(), 7, 8)))
	if r.Selected != -1 || !strings.Contains(fmt.Sprint(r.Intervals[0].Reasons), "Displayed charge fell 38 pp.") {
		t.Fatalf("%+v", r.Intervals)
	}
}

func TestStepAfterGapKept(t *testing.T) {
	r := analyzeShape(t, write(since(7, since(6, line(60, 20, 1), func(b *block) { b.odo-- }), func(b *block) {
		b.at, b.soc, b.bms, b.in, b.odo = b.at+3600, b.soc+30, b.bms+30, b.in+23.1, b.odo-1
	})))
	if len(r.Misread) != 0 || len(r.Intervals) != 3 {
		t.Fatal(r.Misread, shape(r))
	}
}

func TestConflictingDuplicateKeepsReading(t *testing.T) {
	blocks := misread(charging(), 7)
	row := fmt.Sprintf("%.1f;%s;5.00;%%\n", blocks[7].at, display)
	r := analyzeShape(t, strings.Replace(write(blocks), row, row+strings.Replace(row, "5.00", "43.50", 1), 1))
	if strings.Contains(strings.Join(r.Misread, " "), "displayed") || r.Intervals[0].Status != Ambiguous {
		t.Fatalf("%q %+v", r.Misread, r.Intervals)
	}
}

// The order of the channels in a block does not matter, also in the second last block.
func TestCountersBeforeCharge(t *testing.T) {
	for _, i := range []int{1, 7, 13} {
		var b strings.Builder
		b.WriteString(longHeader)
		for _, k := range misread(charging(), i) {
			fmt.Fprintf(&b, "%.1f;%s;%.2f;kWh\n%.1f;%s;%.2f;kWh\n%.1f;%s;%.2f;%%\n", k.at, charged, k.in,
				k.at+0.1, discharged, -k.out, k.at+0.2, display, k.soc)
		}
		if r := analyzeShape(t, b.String()); len(r.Misread) != 1 || r.Selected != 0 || r.Energy != chargedEnergy {
			t.Errorf("block %d: %q %+v", i, r.Misread, r.Intervals)
		}
	}
}

func TestOnlyBMSMisread(t *testing.T) {
	blocks := charging()
	blocks[7].bms = 9
	r := analyzeShape(t, write(blocks))
	if len(r.Misread) != 1 || !strings.Contains(r.Misread[0], "BMS") || r.Selected != 0 {
		t.Fatalf("%q %+v", r.Misread, r.Intervals)
	}
}

// The counters of an excluded block still divide the time, so two waits of 400 s are no pause of 800 s.
func TestExcludedBlockDividesTime(t *testing.T) {
	blocks := charging()
	for i := range blocks {
		blocks[i].at = float64(i) * 60
	}
	for _, i := range []int{7, 8} {
		since(i, blocks, func(b *block) { b.at += 340 })
	}
	want := analyzeShape(t, write(blocks))
	got := analyzeShape(t, write(misread(blocks, 7)))
	if len(got.Misread) != 2 || len(got.Intervals) != 1 ||
		math.Abs(got.Intervals[0].Coverage-want.Intervals[0].Coverage) > 1e-9 {
		t.Fatalf("%+v\n%+v", got, want.Intervals)
	}
}

// The boundary moves to the next complete block and never takes the wrong reading.
func TestWrongBlockAtIntervalEnd(t *testing.T) {
	blocks := line(60, 40, 1)
	end := blocks[14]
	for _, k := range line(40, 61, 0)[1:] {
		k.at, k.out, k.odo = k.at+end.at, end.out, end.odo
		blocks = append(blocks, k)
	}
	src := write(misread(blocks, 14))
	r := analyzeShape(t, src)
	if len(r.Intervals) != 2 || len(r.Misread) != 2 {
		t.Fatalf("%q %+v", r.Misread, r.Intervals)
	}
	for _, iv := range r.Intervals {
		if iv.Status != Accepted || min(iv.SOCFrom, iv.SOCTo) < 40 {
			t.Errorf("%+v", iv)
		}
	}
	reconcile(t, src, r.Intervals)
	if got, err := r.Select(1); err != nil || !slices.Equal(got.Misread, r.Misread) {
		t.Fatalf("%v %q", err, got.Misread)
	}
}

func TestManyExcludedReadingsCounted(t *testing.T) {
	blocks := make([]block, 0, 60)
	for i := range cap(blocks) {
		k := float64(i) / 4
		blocks = append(blocks, block{at: float64(i) * 30, soc: 40 + k, bms: 42 + k, in: 2000 + 0.77*k, out: 3000,
			odo: 1000})
		if i%4 == 2 {
			blocks[i].soc = 5
		}
	}
	r := analyzeShape(t, write(blocks))
	if len(r.Misread) != 1 {
		t.Fatalf("%q", r.Misread)
	}
	has(t, r.Misread[0], "15 displayed charge readings", "and 5 more")
}
