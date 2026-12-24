package battery

import (
	"math"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/tamcore/packtrace/internal/brctest"
)

func noCanary(t *testing.T, text string) {
	t.Helper()
	for _, c := range brctest.Canaries {
		if strings.Contains(strings.ToLower(text), c) {
			t.Errorf("metadata %q leaked: %.300s", c, text)
		}
	}
}

func rejected(t *testing.T, name, src, reason string) {
	t.Helper()
	_, match := Shipped.Match([]string{src})
	_, analysis := Analyze([]string{src})
	for _, err := range []error{match, analysis} {
		if err == nil || !strings.Contains(err.Error(), reason) || !strings.Contains(err.Error(), "as CSV") {
			t.Errorf("%s: %v", name, err)
			continue
		}
		noCanary(t, err.Error())
	}
}

const (
	percentCode = 14
	damaged     = "damaged"
	badStart    = "start time"
	badTime     = "sample time"
	badPlace    = "time of a position"
	noSample    = "no complete sample"
	noHeader    = "header is incomplete"
	badTag      = "unknown record"
	badVersion  = "version"
	badPrefix   = "before its header"
)

// charge adds a channel definition and one valid sample.
func charge(b brctest.Raw) brctest.Raw {
	return slices.Clone(b).Channel(1, display, percentCode).Sample(5, 1, 80)
}

func TestNativeHeaderRejected(t *testing.T) {
	const kindUTC, kindLocal = 1 << 62, 1 << 63
	head := brctest.Header(2, brctest.Model, midnight)
	early := slices.Clip(head[:len(head)-8])
	for name, c := range map[string]struct {
		src    brctest.Raw
		reason string
	}{
		"version 1":        {charge(brctest.Header(1, "", midnight)), badVersion},
		"version 3":        {brctest.Header(3, "", midnight), badVersion},
		"UTC start":        {charge(early.U64(kindUTC | 5)), badStart},
		"local start":      {charge(early.U64(kindLocal | 5)), badStart},
		"start after 9999": {charge(early.U64(3155378976000000000)), badStart},
		"line end before":  {append(brctest.Raw("\n"), charge(head)...), badPrefix},
		"mark before":      {append(brctest.Raw("\ufeff"), charge(head)...), badPrefix},
		"no length byte":   {charge(head)[1:], badPrefix},
		"magic only":       {brctest.Raw(nil).Text(brctest.Magic), noHeader},
		"short header":     {early, noHeader},
		"no records":       {head, noSample},
		"long text":        {brctest.Header(2, strings.Repeat("canary", maxText), midnight), damaged},
	} {
		rejected(t, name, string(c.src), c.reason)
	}
}

func TestNativeRecordsRejected(t *testing.T) {
	head := brctest.Header(2, brctest.Model, midnight)
	soc := slices.Clip(slices.Clone(head).Channel(1, display, percentCode))
	ok := slices.Clip(charge(head))
	two := slices.Clip(slices.Clone(ok).Channel(2, "x", 0))
	define := slices.Clip(ok.U32(brctest.ChannelTag).U32(2))
	long := strings.Repeat("canary", maxFault)
	many := slices.Clone(head)
	for i := range maxColumns + 1 {
		many = many.Channel(int32(i), "x", 0)
	}
	for name, c := range map[string]struct {
		src    brctest.Raw
		reason string
	}{
		"definition only":      {soc, noSample},
		"only sample is cut":   {ok[:len(ok)-1], noSample},
		"unknown tag":          {ok.U32(0xcafe), badTag},
		"unknown end":          {append(ok, 0, 0), badTag},
		"undefined channel":    {ok.Sample(6, 2, 80), "undefined channel"},
		"defined twice":        {ok.Channel(1, display, percentCode), "defined twice"},
		"decreasing time":      {ok.Sample(4, 1, 80), badTime},
		"decreasing, no value": {ok.Sample(4, 1, math.NaN()).Sample(6, 1, 80), badTime},
		"late and decreasing":  {two.Sample(3, 2, 1).Sample(2, 2, 1), badTime},
		"late and negative":    {two.Sample(-1, 2, 1), badTime},
		"negative time":        {soc.Sample(-1, 1, 80), badTime},
		"time is no number":    {ok.Sample(math.NaN(), 1, 80), badTime},
		"infinite time":        {ok.Sample(math.Inf(1), 1, 80), badTime},
		"over a year":          {ok.Sample(maxElapsed+1, 1, 80), badTime},
		"invalid label":        {ok.Channel(2, "canary\xff", percentCode).Sample(6, 2, 1), "UTF-8"},
		"long label":           {ok.Channel(2, long[:maxText+1], percentCode), damaged},
		"long short label":     {define.Text("x").Text(long[:maxText+1]), damaged},
		"long fault":           {ok.Fault(midnight, long[:maxFault+1]), damaged},
		"huge length":          {append(define, 0xff, 0xff, 0xff, 0xff, 0x07), damaged},
		"endless length":       {append(define, slices.Repeat([]byte{0x80}, 12)...), damaged},
		"too many channels":    {many, "channels"},
	} {
		rejected(t, name, string(c.src), c.reason)
	}
}

func TestNativePositionsRejected(t *testing.T) {
	ok := slices.Clip(charge(brctest.Header(2, brctest.Model, midnight)))
	at := func(b brctest.Raw, times ...float64) brctest.Raw {
		for _, s := range times {
			b = b.Position(brctest.Place{At: s, Latitude: brctest.Position, Longitude: brctest.Longitude})
		}
		return b
	}
	for name, c := range map[string]struct {
		src    brctest.Raw
		reason string
	}{
		"decreasing":     {at(ok, 3, 2), badPlace},
		"negative":       {at(ok, -1), badPlace},
		"no number":      {at(ok, math.NaN()), badPlace},
		"over a year":    {at(ok, maxElapsed+1), badPlace},
		"no sample":      {at(brctest.Header(2, brctest.Model, midnight), 1), noSample},
		"unknown record": {at(ok, 3).U32(0xcafe), badTag},
	} {
		rejected(t, name, string(c.src), c.reason)
	}
}

func TestNativeSampleLimit(t *testing.T) {
	src := brctest.Header(2, "", midnight).Channel(1, "x", 0)
	src = append(src, slices.Repeat(brctest.Raw(nil).Sample(1, 1, 1), maxSamples+1)...)
	rejected(t, "too many samples", string(src), "samples")
}

// A declared length must not reserve memory before the bytes are there.
func TestNativeAllocatesOnlyPresentBytes(t *testing.T) {
	src := string(append(brctest.Raw(nil).Text(brctest.Magic).U32(2), 0xff, 0xff, 0xff, 0xff, 0x07))
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for range 100 {
		if _, err := openBRC(src); err == nil {
			t.Fatal("accepted")
		}
	}
	runtime.ReadMemStats(&after)
	if used := after.TotalAlloc - before.TotalAlloc; used > 1<<20 {
		t.Fatal("bytes allocated", used)
	}
}

func FuzzNative(f *testing.F) {
	rec := brctest.FromLong(longHeader+"0;"+display+";80;%\n0;"+charged+";2000;kWh\n0;"+discharged+";-3000;kWh\n"+
		"60;"+display+";70;%\n60;"+charged+";2000;kWh\n60;"+discharged+";-3008;kWh\n", midnight).WithLocation()
	magic := "\x10" + brctest.Magic
	src := strings.TrimPrefix(rec.BRC(), magic)
	f.Add([]byte(src))
	f.Add([]byte(src[:len(src)-5]))
	f.Add([]byte{2, 0, 0, 0, 0xff, 0xff, 0xff, 0xff, 0x0f})
	f.Fuzz(func(t *testing.T, tail []byte) {
		in := magic + string(tail)
		if b, err := openBRC(in); err == nil {
			checkRows(t, b, len(in))
		}
		if _, err := Shipped.Match([]string{in}); err == nil {
			_, _ = Analyze([]string{in})
		}
	})
}

// checkRows demands finite values and times in order, and no more rows than the bytes can hold.
func checkRows(t *testing.T, b *brcReader, size int) {
	t.Helper()
	rows, last := 0, 0.0
	for row, err := b.Read(); err == nil; row, err = b.Read() {
		at, bad := seconds(row[0])
		if _, valid := decimal(row[2]); bad != nil || at < last || !valid {
			t.Fatalf("invalid row %q after %v", row, last)
		}
		rows, last = rows+1, at
	}
	if rows > size/24 {
		t.Fatal("more samples than bytes", rows)
	}
}
