package battery

import "encoding/json"

// MaxResult limits the saved result of a new report in bytes. A result grows with its intervals and with the channels
// at both ends of each one. In memory it needs about as many bytes.
const MaxResult = 1 << 20

// Size returns the bytes of the saved result, at most a few too many. It stops to count above MaxResult.
func (r Report) Size() (int, error) {
	ivs := r.Intervals
	r.Intervals = nil
	total, err := encoded(r)
	total += len(`"Intervals":[],`)
	for i := 0; err == nil && i < len(ivs) && total <= MaxResult; i++ {
		var n int
		n, err = encoded(ivs[i])
		total += n + len(",")
	}
	return total, err
}

func encoded(v any) (int, error) {
	data, err := json.Marshal(v)
	return len(data), err
}
