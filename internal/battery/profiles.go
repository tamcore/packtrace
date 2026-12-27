package battery

// Labels of the verified English export.
const (
	bms        = "[8C.BMS] "
	display    = bms + "State of charge Display"
	soc        = bms + "State of charge BMS"
	normal     = "[01.ENG] Battery SoC (normalized)"
	voltage    = bms + "DC Battery voltage"
	current    = bms + "DC Battery Current"
	current2   = current + " #2"
	charged    = bms + "Total accumulated charge (kWh)"
	discharged = bms + "Total accumulated discharge (kWh)"
	ampsIn     = bms + "Total accumulated charge (Ah)"
	ampsOut    = bms + "Total accumulated discharge (Ah)"
	distance   = bms + "Odometer"
	maximum    = "[19.Gate] Maximum energy content of the traction battery"
	stored     = "[19.Gate] HV Battery energy content"
	high       = bms + "HV Battery cell with highest voltage"
	low        = bms + "HV Battery cell with lowest voltage"
	cellPrefix = bms + "HV Battery cell voltage #"
	tempPrefix = bms + "HV Battery temp point "
)

// defaultVariant applies to imports of vehicles without a remembered profile.
var defaultVariant = Ref{enyaq, 3}

// legacyVariant holds the only rules that existed before reports recorded a profile. Never change it.
var legacyVariant = Ref{enyaq, 1}

const enyaq = "skoda-enyaq-77"

const enyaqSheet = "Škoda Auto, Technical specifications ENYAQ iV, 28 March 2022, ENYAQ iV 80 and 80x: " +
	"battery capacity brutto (netto) 82 (77) kWh. " +
	"https://www.skoda-storyboard.com/direct-download/2022/04/TD-ENYAQ-iV-en.pdf"

const enyaqEnglish = "skoda-enyaq-en"

var enyaqLabels, enyaqLabelsAh, enyaqLabelsStep = Ref{enyaqEnglish, 1}, Ref{enyaqEnglish, 2}, Ref{enyaqEnglish, 3}

// displayStep is one step of the displayed charge in percentage points, rounded down. See docs/analysis.md.
const displayStep = 0.4

// Version 2 adds the Ah counters and the sign of the second current. Version 3 adds the step of the displayed charge.
var mappings = []Mapping{
	{Ref: enyaqLabels, Sources: enyaqSources(Unverified)},
	{Ref: enyaqLabelsAh, Sources: enyaqSourcesAh(0)},
	{Ref: enyaqLabelsStep, Sources: enyaqSourcesAh(displayStep)},
	{Ref: leafZE1, BRCProfile: "Nissan Leaf ZE1 (2017-2025)", Sources: append(
		leafSources("Cell Voltage ", "Battery Temperature ", "Total Battery Voltage", "HV Battery Current"),
		Source{Signal: Odometer, Labels: []string{"Odometer"}, Units: []string{unitKm}, Max: 1e7})},
	{Ref: leafZE0, BRCProfile: "Nissan Leaf ZE0/AZE0 (2010-2017)",
		Sources: leafSources("Cell #", "Battery temperature #", "Battery voltage", "Battery current")},
}

// directions rests on recordings of an external charge and of a discharge while parked. One short drive
// was consistent with them, see docs/profiles.md.
var directions = map[Ref][]Signal{enyaqLabels: {PackCurrent}, enyaqLabelsAh: {PackCurrent, SecondCurrent},
	enyaqLabelsStep: {PackCurrent, SecondCurrent}}

func enyaqSourcesAh(step float64) []Source {
	out := append(enyaqSources(Opposite),
		Source{Signal: ChargedCharge, Labels: []string{ampsIn}, Units: []string{unitAh}, Sign: Same, Max: 1e7},
		Source{Signal: DischargedCharge, Labels: []string{ampsOut}, Units: []string{unitAh}, Sign: Same, Min: -1e7})
	out[0].Over = step // SoCDisplay
	return out
}

// enyaqSources has higher channel limits than the pack, so that a larger pack causes a warning.
func enyaqSources(second Sign) []Source {
	return []Source{
		{Signal: SoCDisplay, Labels: []string{display}, Units: []string{unitPercent}, Max: 100},
		{Signal: SoCBMS, Labels: []string{soc}, Units: []string{unitPercent}, Max: 100},
		{Signal: SoCNormalized, Labels: []string{normal}, Units: []string{unitPercent}, Max: 100},
		{Signal: PackVoltage, Labels: []string{voltage}, Units: []string{unitV}, Min: 150, Max: 500},
		{Signal: PackCurrent, Labels: []string{current}, Units: []string{unitA}, Sign: Same, Min: -1500, Max: 1500},
		{Signal: SecondCurrent, Labels: []string{current2}, Units: []string{unitA}, Sign: second,
			Min: -1500, Max: 1500},
		{Signal: ChargedEnergy, Labels: []string{charged}, Units: []string{unitKWh}, Sign: Same, Max: 1e7},
		{Signal: DischargedEnergy, Labels: []string{discharged}, Units: []string{unitKWh}, Sign: Same, Min: -1e7},
		{Signal: MaxEnergy, Labels: []string{maximum}, Units: []string{unitWh}, Min: 1, Max: 100},
		{Signal: StoredEnergy, Labels: []string{stored}, Units: []string{unitWh}, Max: 100},
		{Signal: Odometer, Labels: []string{distance}, Units: []string{unitKm}, Max: 1e7},
		{Signal: CellHigh, Labels: []string{high}, Units: []string{unitV}, Min: 1.5, Max: 5},
		{Signal: CellLow, Labels: []string{low}, Units: []string{unitV}, Min: 1.5, Max: 5},
		{Signal: CellVoltage, Labels: []string{cellPrefix}, Units: []string{unitV}, Min: 1.5, Max: 5,
			Channels: maxChannels, Digits: 3},
		{Signal: Temperature, Labels: []string{tempPrefix}, Units: []string{unitC}, Min: -60, Max: 100,
			Channels: maxChannels},
	}
}

var variants = []Variant{enyaq77(1, enyaqLabels), enyaq77(2, enyaqLabelsAh), enyaq77(3, enyaqLabelsStep)}

func enyaq77(version int, mapping Ref) Variant {
	return Variant{Ref: Ref{enyaq, version}, Make: "Škoda", Model: "Enyaq", Pack: "77 kWh", Mapping: mapping,
		CellGroups: new(96), TempSensors: new(24),
		Capacities: []Capacity{{Value: 82, Unit: unitKWh, Kind: Gross, Source: enyaqSheet},
			{Value: 77, Unit: unitKWh, Kind: Net, Source: enyaqSheet}}}
}
