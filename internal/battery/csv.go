package battery

import (
	"encoding/csv"
	"errors"
	"io"
	"strings"
)

type session struct {
	first, last    readings
	from, to       map[string]float64
	previous       float64
	minSOC, maxSOC float64
}

func recording(src, header string) (Report, error) {
	reader := csv.NewReader(strings.NewReader(src))
	if strings.Count(header, ";") > strings.Count(header, ",") {
		reader.Comma = ';'
	}
	reader.ReuseRecord = true
	cols, err := reader.Read()
	if err != nil || len(cols) < 4 {
		return Report{}, errors.New("invalid CSV header")
	}
	for i, want := range []string{"SECONDS", "PID", "VALUE", "UNITS"} {
		if !strings.EqualFold(strings.TrimSpace(cols[i]), want) {
			return Report{}, errors.New("expected SECONDS, PID, VALUE, UNITS")
		}
	}
	s := session{first: fresh(), last: fresh(), from: map[string]float64{}, to: map[string]float64{}, minSOC: 101}
	for {
		row, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return Report{}, errors.New("malformed CSV row")
		}
		if err = s.ingest(row); err != nil {
			return Report{}, err
		}
	}
	if !s.aligned() {
		return Report{}, errors.New("missing or stale endpoint readings. Record all three signals together")
	}
	r, err := interval(s.first, s.last)
	r.CSV = true
	return r, err
}

func (s *session) aligned() bool {
	for _, k := range []string{charged, discharged, display} {
		end, ok := s.to[k]
		if !ok || s.from[k] > 30+s.from[display] || s.from[k] < s.from[display]-30 || s.previous-end > 30 {
			return false
		}
	}
	return true
}

func (s *session) ingest(row []string) error {
	key := strings.Join(strings.Fields(row[1]), " ")
	if _, ok := spec(key); !ok {
		return nil
	}
	when, valid := decimal(row[0])
	if !valid || when < s.previous {
		return errors.New("expected increasing elapsed seconds")
	}
	s.previous = when
	v, valid := decode(key, row[2], row[3])
	if !valid {
		if key == display || key == charged || key == discharged {
			return errors.New("invalid charge or counter reading")
		}
		s.last.bad = true
		return nil
	}
	return s.record(key, when, v)
}

func (s *session) record(key string, when, v float64) error {
	prev, seen := s.last.values[key]
	if seen && ((key == charged && v < prev) || (key == discharged && v > prev)) {
		return errors.New("counter reset during recording")
	}
	if key == display {
		s.maxSOC = max(s.maxSOC, v)
		s.minSOC = min(s.minSOC, v)
		start := s.first.values[key]
		if seen && ((s.maxSOC-start > 3 && s.maxSOC-v > 3) || (start-s.minSOC > 3 && v-s.minSOC > 3)) {
			return errors.New("mixed charge and discharge detected. Split the recording")
		}
	}
	if !seen {
		s.from[key] = when
		s.first.values[key] = v
	}
	s.to[key] = when
	s.last.values[key] = v
	return nil
}
