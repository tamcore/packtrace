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
	distance   = bms + "Odometer"
	maximum    = "[19.Gate] Maximum energy content of the traction battery"
	stored     = "[19.Gate] HV Battery energy content"
	high       = bms + "HV Battery cell with highest voltage"
	low        = bms + "HV Battery cell with lowest voltage"
	cellPrefix = bms + "HV Battery cell voltage #"
	tempPrefix = bms + "HV Battery temp point "
)

// defaultVariant applies to every import until a profile can be selected (#34).
var defaultVariant = Ref{"skoda-enyaq-77", 1}

// The channel limits exceed the pack of the default variant, so that a larger pack causes a warning.
var mappings = []Mapping{{Ref: Ref{"skoda-enyaq-en", 1}, Sources: []Source{
	{Signal: SoCDisplay, Labels: []string{display}, Units: []string{unitPercent}, Max: 100},
	{Signal: SoCBMS, Labels: []string{soc}, Units: []string{unitPercent}, Max: 100},
	{Signal: SoCNormalized, Labels: []string{normal}, Units: []string{unitPercent}, Max: 100},
	{Signal: PackVoltage, Labels: []string{voltage}, Units: []string{unitV}, Min: 150, Max: 500},
	{Signal: PackCurrent, Labels: []string{current}, Units: []string{unitA}, Sign: Same, Min: -1500, Max: 1500},
	{Signal: SecondCurrent, Labels: []string{current2}, Units: []string{unitA}, Sign: Unverified,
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
}}}

var variants = []Variant{{
	Ref: defaultVariant, Make: "Škoda", Model: "Enyaq", Pack: "77 kWh", Mapping: Ref{"skoda-enyaq-en", 1},
	CellGroups: new(96), TempSensors: new(24),
	Capacities: []Capacity{{Value: 77, Unit: unitKWh, Kind: Undocumented,
		Source: "Field testing note in docs/capture.md. No manufacturer source is recorded."}},
}}
