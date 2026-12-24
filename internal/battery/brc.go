package battery

import (
	"cmp"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// The native format as observed, see docs/brc.md.
const (
	brcMagic   = "\x10CARSCANNERRECORD"
	brcVersion = 2

	channelTag  uint32 = 0x00d56190
	sampleTag   uint32 = 0x01274350
	faultTag    uint32 = 0x16e13228
	positionTag uint32 = 0x1f76fb5c

	ticksPerSecond = 1e7
	ticksPerDay    = daySeconds * ticksPerSecond
	lastTick       = 3155378975999999999 // end of the year 9999

	maxText    = 4096    // bytes of a label or header text
	maxFault   = 1 << 16 // bytes of a fault code
	maxSamples = 1 << 20
	maxLength  = 5 // bytes that hold a text length
)

// brcUnits names only the units that a mapping can accept. Every other code stays a foreign unit.
var brcUnits = map[int32]string{3: unitKm, 10: unitV, 14: unitPercent, 15: unitC, 49: unitMV, 59: unitA, 60: unitKWh,
	61: unitWh, 62: unitAh}

const otherUnit = "other"

var (
	errShort = errors.New("the bytes end inside a field")
	// errEmpty is no damage. The recording ended before the first value.
	errEmpty = errors.New(brcError("it has no complete sample").Error())
)

// ErrDamaged marks a file that is no intact recording of a supported version, so not even its VIN is certain.
var ErrDamaged = errors.New("this Car Scanner recording (.brc) cannot be imported")

func brcError(reason string) error {
	return fmt.Errorf("%w: %s. Export the recording as CSV in Car Scanner, open the vehicle and upload the CSV there",
		ErrDamaged, reason)
}

// Native marks a report from a native recording. Cut says that the file ended inside a record.
type Native struct {
	Cut bool `json:",omitzero"`
}

func (n Native) warnings() []string {
	w := []string{"The channels of a recording are polled at different times. The final readings may be asynchronous."}
	if n.Cut {
		w = append(w, "The .brc file ends with an incomplete record. Packtrace left out this record and used all "+
			"records before it. Car Scanner often writes such files.")
	}
	return w
}

func isBRC(src string) bool { return strings.HasPrefix(src, brcMagic) }

// prepare decides the format on the original bytes and trims only text. It rejects a file that has the name of the
// native format in any other place, so trimming can never turn a text into a recording.
func prepare(src string) (string, error) {
	if isBRC(src) {
		return src, nil
	}
	if strings.Contains(src, brcMagic[1:]) {
		return "", brcError("other bytes come before its header, or the header is damaged")
	}
	return strings.TrimPrefix(strings.TrimSpace(src), "\ufeff"), nil
}

// cursor reads fields. The first error stays, and later fields are then empty.
type cursor struct {
	src string
	pos int
	err error
}

func (c *cursor) take(n int) string {
	if c.err == nil && n > len(c.src)-c.pos {
		c.err = errShort
	}
	if c.err != nil {
		return ""
	}
	c.pos += n
	return c.src[c.pos-n : c.pos]
}

func (c *cursor) u16() uint16 {
	if b := c.take(2); b != "" {
		return binary.LittleEndian.Uint16([]byte(b))
	}
	return 0
}

func (c *cursor) u32() uint32 {
	if b := c.take(4); b != "" {
		return binary.LittleEndian.Uint32([]byte(b))
	}
	return 0
}

func (c *cursor) u64() uint64 {
	if b := c.take(8); b != "" {
		return binary.LittleEndian.Uint64([]byte(b))
	}
	return 0
}

// text returns a part of the source, so a declared length never reserves memory.
func (c *cursor) text(limit uint64) string {
	if c.err != nil {
		return ""
	}
	head := c.src[c.pos:min(c.pos+maxLength, len(c.src))]
	size, n := binary.Uvarint([]byte(head))
	switch {
	case n == 0 && len(head) < maxLength:
		c.err = errShort
	case n <= 0 || size > limit:
		c.err = brcError("it is damaged or has a text that is too long")
	default:
		c.pos += n
	}
	return c.take(int(min(size, limit)))
}

func (c *cursor) sample() (at float64, id int32, v float64) {
	return math.Float64frombits(c.u64()), int32(c.u32()), math.Float64frombits(c.u64())
}

type brcChannel struct {
	label, unit string
	skip        bool    // a location
	last        float64 // s since the start
}

// brcReader yields the finite samples of a native recording in time order as rows of the long CSV layout.
type brcReader struct {
	cursor
	vin      string // selects the vehicle history and nothing else
	model    string // the connection profile, only a hint for the matching
	day      time.Time
	from     float64 // s since midnight
	channels map[int32]*brcChannel
	position float64 // s since the start, the time of the last position
	samples  int
	order    []int // offsets of the samples that Read has not returned yet
	native   *Native
	row      [4]string
}

// openBRC checks all records before the first row, so that a file is never read in part.
func openBRC(src string) (*brcReader, error) {
	b, err := brcHeader(src)
	if err == nil {
		err = b.scan()
	}
	switch {
	case err != nil:
		return nil, err
	case b.samples == 0:
		return nil, errEmpty
	}
	at := func(offset int) float64 {
		at, _, _ := b.at(offset)
		return at
	}
	slices.SortFunc(b.order, func(p, q int) int { return cmp.Or(cmp.Compare(at(p), at(q)), p-q) })
	return b, nil
}

// brcHeader keeps neither the vehicle name nor the adapter.
func brcHeader(src string) (*brcReader, error) {
	b := &brcReader{src: src, pos: len(brcMagic), channels: map[int32]*brcChannel{},
		native: &Native{}}
	if v := b.u32(); b.err == nil && v != brcVersion {
		return b, brcError("Packtrace supports only format version 2")
	}
	b.vin = b.text(maxText)
	b.text(maxText)
	b.model = b.text(maxText)
	b.text(maxText)
	start := b.u64()
	switch {
	case errors.Is(b.err, errShort):
		return b, brcError("its header is incomplete")
	case b.err != nil:
		return b, b.err
	case start > lastTick: // also every date kind except "unspecified", which uses none of the upper two bits
		return b, brcError("its start time has an unsupported form")
	}
	b.day = time.Time{}.AddDate(0, 0, int(start/ticksPerDay))
	b.from = float64(start%ticksPerDay) / ticksPerSecond
	return b, nil
}

// Read returns the time since midnight, label, value and unit of the next sample.
func (b *brcReader) Read() ([]string, error) {
	if len(b.order) == 0 {
		return nil, io.EOF
	}
	at, id, v := b.at(b.order[0])
	b.order = b.order[1:]
	c := b.channels[id]
	b.row = [4]string{plain(b.from + at), c.label, plain(v), c.unit}
	return b.row[:], nil
}

// at reads a checked sample again.
func (b *brcReader) at(offset int) (at float64, id int32, v float64) {
	c := cursor{src: b.src, pos: offset}
	return c.sample()
}

func (b *brcReader) scan() error {
	for b.pos < len(b.src) {
		begin := b.pos
		err := b.record()
		if errors.Is(err, errShort) {
			if !plausible(b.src[begin:]) {
				return brcError("it has an unknown record type")
			}
			b.native.Cut = true
			return nil
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// plausible reports whether the rest of a file can be the beginning of a known record.
func plausible(rest string) bool {
	return slices.ContainsFunc([]uint32{channelTag, sampleTag, faultTag, positionTag}, func(tag uint32) bool {
		return strings.HasPrefix(string(binary.LittleEndian.AppendUint32(nil, tag)), rest[:min(4, len(rest))])
	})
}

func (b *brcReader) record() error {
	switch tag := b.u32(); {
	case b.err != nil:
	case tag == sampleTag:
		return b.addSample()
	case tag == positionTag:
		return b.skipPosition()
	case tag == channelTag:
		return b.define()
	case tag == faultTag:
		b.u64()
		b.text(maxFault)
	default:
		return brcError("it has an unknown record type")
	}
	return b.err
}

func (b *brcReader) define() error {
	id, label := int32(b.u32()), b.text(maxText)
	b.text(maxText)
	unit, known := brcUnits[int32(b.u32())]
	_, defined := b.channels[id]
	switch {
	case b.err != nil:
		return b.err
	case defined:
		return brcError("a channel is defined twice")
	case len(b.channels) >= maxColumns:
		return brcError(fmt.Sprintf("it has more than %d channels", maxColumns))
	case !utf8.ValidString(label):
		return brcError("a channel label is not valid UTF-8")
	case !known:
		unit = otherUnit
	}
	label = squash(label)
	b.channels[id] = &brcChannel{label: label, unit: unit, skip: isLocation(label)}
	return nil
}

func isLocation(label string) bool {
	return slices.Contains([]string{"LATITUDE", "LONGITUDE", "LONGTITUDE"}, strings.ToUpper(label))
}

// inOrder reports a valid time that is not before the last one of the same channel. Channels can be late.
func inOrder(at, last float64) bool { return at >= last && at <= maxElapsed }

// addSample keeps the place of a sample, but not of one without a finite value or of a location.
func (b *brcReader) addSample() error {
	begin := b.pos
	at, id, v := b.sample()
	c, defined := b.channels[id]
	switch {
	case b.err != nil:
		return b.err
	case !defined:
		return brcError("a sample belongs to an undefined channel")
	case !inOrder(at, c.last):
		return brcError("a sample time is invalid or earlier than the one before in its channel")
	case b.samples == maxSamples:
		return brcError(fmt.Sprintf("it has more than %d samples", maxSamples))
	}
	c.last, b.samples = at, b.samples+1
	if !c.skip && !math.IsNaN(v) && !math.IsInf(v, 0) {
		b.order = append(b.order, begin)
	}
	return nil
}

// skipPosition reads only the time. The latitude and longitude must not leave the original file.
func (b *brcReader) skipPosition() error {
	at := math.Float64frombits(b.u64())
	b.take(16)
	switch {
	case b.err != nil:
		return b.err
	case !inOrder(at, b.position):
		return brcError("the time of a position is invalid or earlier than the one before")
	}
	b.position = at
	return nil
}

// EmbeddedVIN returns the VIN field of a native recording as written, which can be empty or invalid. It reports false
// for every other file and an error for a file that only resembles a recording. The VIN is sensitive and must not
// appear in an error, a page or a report.
func EmbeddedVIN(src string) (string, bool, error) {
	src, err := prepare(src)
	if err != nil || !isBRC(src) {
		return "", false, err
	}
	b, _ := brcHeader(src)
	return b.vin, true, nil
}

// StartOf returns the local start time of a native recording, or nothing for any other file.
func StartOf(src string) string {
	if !isBRC(src) {
		return ""
	}
	b, err := brcHeader(src)
	if err != nil {
		return ""
	}
	return b.day.Add(time.Duration(b.from * float64(time.Second))).Format(time.DateTime)
}

func plain(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }

// feed also hands over the date and the state of the end, which no CSV export has.
func (b *brcReader) feed(r *recorder, row []string) error {
	r.day, r.native = b.day, b.native
	return longForm(r, row)
}
