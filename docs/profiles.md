# Signal mappings and vehicle variants

Packtrace keeps a small registry as Go data in `internal/battery/profiles.go`. It is part of the binary, needs no network and never changes at run time. It has two kinds of entries:

- A **signal mapping** says how to read one export layout: source labels, accepted units, sign and plausible range for each signal. Several vehicles can share it.
- A **vehicle variant** says what the vehicle is: make, model, model years, pack, expected cell groups and temperature sensors, and capacity references. It points to one mapping.

Every import uses the default variant `skoda-enyaq-77@1`. Choosing another one is planned in [#34](https://github.com/tamcore/packtrace/issues/34).

## Canonical readings

Each value of a TXT or CSV file becomes a canonical reading before Packtrace compares snapshots or splits a recording. The rest of the analysis sees no source label, unit or sign.

| Signal | Unit | Canonical sign and meaning |
| --- | --- | --- |
| `SoCDisplay` | % | Charge on the dashboard. The only charge channel used for intervals |
| `SoCBMS`, `SoCNormalized` | % | Charge of the battery controller and a normalized charge. Used only to detect a conflict |
| `PackVoltage` | V | At the pack terminals |
| `PackCurrent` | A | Positive leaves the pack |
| `SecondCurrent` | A | A second current channel with its own sign. No calculation reads it |
| `ChargedEnergy`, `ChargedCharge` | kWh, Ah | Counts up from zero |
| `DischargedEnergy`, `DischargedCharge` | kWh, Ah | Counts down from zero |
| `CapacityCharge` | Ah | Full capacity reported by the vehicle |
| `MaxEnergy`, `StoredEnergy` | kWh | Full and remaining energy reported by the vehicle |
| `Odometer` | km | Increases |
| `CellHigh`, `CellLow`, `CellVoltage` | V | Extremes and numbered groups |
| `Temperature` | °C | Numbered sensors |

- **Units** set the scale. `Wh`, `mV` and `°F` convert to the canonical unit. Ah never converts to kWh, because that needs a validated voltage. Reports do not show Ah readings yet.
- **Sign** is `Same` or `Opposite` for each signal, never for a whole platform. `Unverified` is possible only for `SecondCurrent`. If the sign of another signal is unknown, leave the signal out.
- **SoC definition:** choose the signal by what the channel means, not by its label. If the meaning is unknown, leave the channel out.
- **Missing signals** stay missing. Every signal is optional, and a signal without an entry or without a reading has no value. It never becomes zero.
- **Range** limits apply in the canonical unit and sign. A reading outside the range is excluded and flagged. An invalid charge or energy counter reading rejects a recording.
- **Aliases** are alternative labels for the same signal, for example in another app language. An export that contains two of them for one signal is rejected.

## Vehicle variants

Unknown optional fields stay empty. `nil` means an unknown number, so zero is never a valid count. A variant never inherits counts or a capacity from another one.

- **Declared count:** the grid always has this size. If the mapping can read more channels and the export has some beyond the count, the report warns with the declared count, the number of extra channels and the highest number. Only a valid reading counts as an extra channel: a placeholder, a wrong unit or a value outside the range is ignored without a warning. The warning covers the whole file, also when the extra channels appear only in another interval. These readings never enter the grid, count, minimum, maximum, spread or interval checks.
- **Unknown count:** the grid ends at the highest channel in the export.

Extra channels often mean that the profile does not fit the vehicle. Packtrace warns instead of rejecting the export, because the other readings do not depend on these channels and one stray channel should not discard them. Check the profile before you use the report.

The default mapping reads channel numbers up to 999, the limit of the registry. The default variant declares 96 cell groups and 24 temperature sensors. An export with 108 cell groups therefore shows figures for groups 1–96 only and a warning that names the other 12. This is not support for such a pack: its figures are incomplete, and it needs its own variant with [evidence](#evidence-for-support). For a new mapping, set `Channels` higher than the largest known pack, because labels above that limit are ignored without a warning.

A capacity reference has a value in kWh or Ah, a source and one kind: `Gross`, `Usable`, `Nominal` or `Undocumented`. See [energy terms](protocol.md#energy-terms). Reports do not use these references yet and show **No benchmark**. An `Undocumented` value must never become the basis of a percentage.

The only shipped variant is the Škoda Enyaq with a 77 kWh pack, 96 cell groups and 24 temperature sensors. The repository has no manufacturer source that says whether 77 kWh is gross, usable or nominal, so its kind is `Undocumented`. Its model years are unknown. The only real export was a snapshot: it confirms the labels, units and the negative discharge counter. The sign of `DC Battery Current` during a drive has no field evidence yet, so the [cross-check](analysis.md#integrated-cross-check) is withheld when it contradicts the counters. The sign of `DC Battery Current #2` is unverified.

## Add a profile

1. Collect the evidence below. Without it, do not add an entry.
2. Reuse a mapping if every label, unit, sign and meaning is the same. Otherwise add a mapping with a new ID.
3. Add the variant with only the fields that have a source.
4. Write synthetic fixtures and tests first: a snapshot, a drive and a charge with the source labels and signs, a missing channel and a value outside the range.
5. Run `go test ./internal/battery`. The tests validate the registry. It rejects duplicate IDs, one label for two signals, unknown or incompatible units, a missing sign, a range that contradicts the sign, an unknown mapping and a capacity without kind or source.
6. Update [vehicle compatibility](capture.md#vehicle-compatibility) with exactly what was tested.

IDs use lower-case words joined by hyphens. Never change or remove a released entry, because saved reports will refer to it. Add the same ID with the next version.

## Evidence for support

| Claim | Required evidence |
| --- | --- |
| Labels and units | A real export from this vehicle, kept outside the repository |
| Meaning of the SoC channel | Dashboard readings at two different charge levels |
| Sign of current and counters | A recording of a drive and of an external charge |
| Cell groups and sensors | The count in the export, confirmed by a second source |
| Capacity | A manufacturer document that states the value and its kind |

A shared platform, a similar label, a forum post, a screenshot or data in a public repository is only a hypothesis. It can guide synthetic tests, but it does not support a vehicle. Never commit a real export, a VIN, coordinates or measurements from an owner. See [AGENTS.md](../AGENTS.md).
