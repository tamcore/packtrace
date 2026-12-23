package battery

import "math"

// Signal is a canonical reading. Mappings translate source labels, units and signs into it.
type Signal int

// Canonical signs: positive current leaves the pack, charge counters count up from zero and discharge counters
// count down from zero.
const (
	SoCDisplay       Signal = iota + 1 // charge as shown on the dashboard
	SoCBMS                             // charge of the battery controller, which can include reserves
	SoCNormalized                      // charge normalized by another control unit
	PackVoltage                        // V at the pack terminals
	PackCurrent                        // A at the pack terminals
	SecondCurrent                      // A of a second channel in the same export, not used in calculations
	ChargedEnergy                      // cumulative kWh into the pack
	DischargedEnergy                   // cumulative kWh out of the pack
	ChargedCharge                      // cumulative Ah into the pack
	DischargedCharge                   // cumulative Ah out of the pack
	CapacityCharge                     // vehicle-reported full capacity in Ah
	MaxEnergy                          // vehicle-reported full energy in kWh
	StoredEnergy                       // vehicle-reported remaining energy in kWh
	Odometer
	CellHigh
	CellLow
	HealthBMS // state of health in % as the vehicle states it, never an estimate of Packtrace

	CellVoltage Signal = 1000 // group n is CellVoltage + n
	Temperature Signal = 2000 // sensor n is Temperature + n
)

const maxChannels = 999

const (
	unitPercent = "%"
	unitV       = "V"
	unitMV      = "mV"
	unitA       = "A"
	unitAh      = "Ah"
	unitKWh     = "kWh"
	unitWh      = "Wh"
	unitKm      = "km"
	unitC       = "°C"
	unitF       = "°F"
)

// unit converts a source value to its canonical base as (value - offset) * scale.
type unit struct {
	base          string
	scale, offset float64
}

var units = map[string]unit{
	unitPercent: {base: unitPercent, scale: 1},
	unitV:       {base: unitV, scale: 1},
	unitMV:      {base: unitV, scale: 0.001},
	unitA:       {base: unitA, scale: 1},
	unitAh:      {base: unitAh, scale: 1},
	unitKWh:     {base: unitKWh, scale: 1},
	unitWh:      {base: unitKWh, scale: 0.001},
	unitKm:      {base: unitKm, scale: 1},
	unitC:       {base: unitC, scale: 1},
	unitF:       {base: unitC, scale: 5.0 / 9, offset: 32},
}

// quantity holds the canonical unit and the widest range that a mapping may allow.
type quantity struct {
	unit             string
	min, max         float64
	signed, numbered bool
}

var inf = math.Inf(1)

var quantities = map[Signal]quantity{
	SoCDisplay:       {unit: unitPercent, max: 100},
	SoCBMS:           {unit: unitPercent, max: 100},
	SoCNormalized:    {unit: unitPercent, max: 100},
	PackVoltage:      {unit: unitV, max: inf},
	PackCurrent:      {unit: unitA, min: -inf, max: inf, signed: true},
	SecondCurrent:    {unit: unitA, min: -inf, max: inf, signed: true},
	ChargedEnergy:    {unit: unitKWh, max: inf, signed: true},
	DischargedEnergy: {unit: unitKWh, min: -inf, signed: true},
	ChargedCharge:    {unit: unitAh, max: inf, signed: true},
	DischargedCharge: {unit: unitAh, min: -inf, signed: true},
	CapacityCharge:   {unit: unitAh, max: inf},
	MaxEnergy:        {unit: unitKWh, max: inf},
	StoredEnergy:     {unit: unitKWh, max: inf},
	Odometer:         {unit: unitKm, max: inf},
	CellHigh:         {unit: unitV, max: inf},
	CellLow:          {unit: unitV, max: inf},
	HealthBMS:        {unit: unitPercent, max: inf},
	CellVoltage:      {unit: unitV, max: inf, numbered: true},
	Temperature:      {unit: unitC, min: -273.15, max: inf, numbered: true},
}
