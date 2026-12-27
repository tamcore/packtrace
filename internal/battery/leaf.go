package battery

import "errors"

// These are two recording layouts, not evidence for a particular model year, pack or sensor count.
var (
	leafZE1 = Ref{"nissan-leaf-ze1-en", 1}
	leafZE0 = Ref{"nissan-leaf-ze0-en", 1}
)

// LeafLayout names the reader from the registry. Never show free text from the file header.
func (r Ref) LeafLayout() string {
	switch r {
	case leafZE1:
		return "Nissan Leaf ZE1"
	case leafZE0:
		return "Nissan Leaf ZE0/AZE0"
	}
	return ""
}

var errLeafReadings = errors.New("record the pack voltage, numbered cell voltages or battery temperatures " +
	"in the English Nissan Leaf connection profile")

// No charge, health or Ah channel has a validated scale. The app's trip energy is not a pair of pack counters.
const leafLimits = "These Nissan Leaf recordings have no verified energy counters. Packtrace omits state of charge, " +
	"battery health and capacity because their scaling is unverified."

// Mileage and an unverified current alone cannot give a battery report.
func leafReport(r Report) (Report, error) {
	if r.End.Voltage == "" && r.End.Cells.Count+r.End.Temps.Count == 0 {
		return Report{}, errLeafReadings
	}
	r.Unmeasured = leafLimits
	if r.End.Cells.Count == 1 {
		r.Unmeasured += " One cell reading cannot establish the spread across the pack."
	}
	return r, nil
}

func leafSources(cell, temp, volts, amps string) []Source {
	return []Source{
		{Signal: CellVoltage, Labels: []string{cell}, Units: []string{unitMV}, Min: 1.5, Max: 5, Channels: maxChannels},
		{Signal: Temperature, Labels: []string{temp}, Units: []string{unitC}, Min: -60, Max: 100, Channels: maxChannels},
		{Signal: PackVoltage, Labels: []string{volts}, Units: []string{unitV}, Min: 150, Max: 500},
		{Signal: SecondCurrent, Labels: []string{amps}, Units: []string{unitA}, Sign: Unverified, Min: -1500, Max: 1500},
	}
}

// Show the available measurements in place of gateway and benchmark fields that these layouts cannot supply.
func (p Point) leafHeadline() []Line {
	cells, temp := Line{"Cell spread", notAvailable}, notAvailable
	if p.Cells.Count == 1 {
		cells = Line{"Cell voltage", number(p.Cells.Min, 3) + " " + unitV}
	}
	if p.Cells.Count > 1 {
		cells.Text = number(p.Cells.Span()*1000, 0) + " " + unitMV
	}
	if p.Temps.Count > 0 {
		temp = number(p.Temps.Max, 2) + " " + unitC
	}
	return []Line{{"Pack voltage", amount(p.Voltage, unitV)}, cells, {"Highest temperature", temp}}
}
