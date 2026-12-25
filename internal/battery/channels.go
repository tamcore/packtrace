package battery

import "container/list"

// A recording needs the readings at each change of the direction. An unknown vehicle can have 1998 numbered channels,
// so copies share them in pages, and a write copies only its own page.

const (
	pageSize  = 64
	pageCount = (2*maxChannels + pageSize - 1) / pageSize
)

type page struct {
	present uint64
	values  [pageSize]float64
}

type channels struct {
	pages *[pageCount]*page
	owned bool   // no copy shares the table of the pages
	fresh uint32 // the pages that no copy shares
}

// place returns the page and the position of a cell group or a temperature sensor, or false for every other signal.
func place(key Signal) (int, int, bool) {
	i := int(key-CellVoltage) - 1
	if key.kind() == Temperature {
		i = int(key-Temperature) - 1 + maxChannels
	}
	return i / pageSize, i % pageSize, key > CellVoltage && key != Temperature
}

func (c channels) get(page, i int) (float64, bool) {
	if c.pages == nil || c.pages[page] == nil {
		return 0, false
	}
	p := c.pages[page]
	return p.values[i], p.present>>i&1 == 1
}

func (c *channels) put(n, i int, v float64) {
	if !c.owned {
		table := [pageCount]*page{}
		if c.pages != nil {
			table = *c.pages
		}
		c.pages, c.owned = &table, true
	}
	if c.fresh>>n&1 == 0 {
		own := page{}
		if old := c.pages[n]; old != nil {
			own = *old
		}
		c.pages[n] = &own
		c.fresh |= 1 << n
	}
	c.pages[n].values[i] = v
	c.pages[n].present |= 1 << i
}

// share returns a copy. After it, a write to one of both does not change the other.
func (c *channels) share() channels {
	c.owned, c.fresh = false, 0
	return *c
}

// at returns the value of any signal.
func (s readings) at(key Signal) (float64, bool) {
	if n, i, numbered := place(key); numbered {
		return s.channels.get(n, i)
	}
	v, ok := s.values[key]
	return v, ok
}

func (s *readings) set(key Signal, v float64) {
	if n, i, numbered := place(key); numbered {
		s.channels.put(n, i, v)
		return
	}
	s.values[key] = v
}

func (s readings) empty() bool { return len(s.values) == 0 && s.channels.pages == nil }

// ages has the cell groups in the order of their latest samples. The time of a recording never goes back, so a new
// sample is always the last one.
type ages struct {
	order list.List
	at    map[Signal]*list.Element
}

func (a *ages) renew(key Signal) {
	if e, ok := a.at[key]; ok {
		a.order.MoveToBack(e)
		return
	}
	if a.at == nil {
		a.at = map[Signal]*list.Element{}
	}
	a.at[key] = a.order.PushBack(key)
}

// ends returns the groups with the oldest and the newest latest sample.
func (a *ages) ends() (oldest, newest Signal, ok bool) {
	if a.order.Len() == 0 {
		return 0, 0, false
	}
	return a.order.Front().Value.(Signal), a.order.Back().Value.(Signal), true
}

// keep stores the latest sample of a signal and its time.
func (r *recorder) keep(key Signal, when, v float64) {
	r.stamps[key] = when
	r.cur.set(key, v)
	if key > CellVoltage && key <= CellVoltage+maxChannels {
		r.cells.renew(key)
	}
}

// highest returns the largest number of a channel with a value, or 0.
func (s readings) highest(base Signal) int {
	for n := maxChannels; n > 0; n-- {
		if _, ok := s.at(base + Signal(n)); ok {
			return n
		}
	}
	return 0
}
