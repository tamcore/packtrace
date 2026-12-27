# Signal mappings and vehicle variants

Packtrace keeps a small registry as Go data in `internal/battery/profiles.go`. It is part of the binary, needs no network and never changes at run time. It has two kinds of entries:

- A **signal mapping** says how to read one export layout: source labels, accepted units, sign and plausible range for each signal. Several vehicles can share it.
- A **vehicle variant** says what the vehicle is: make, model, model years, pack, expected cell groups and temperature sensors, and capacity references. It points to one mapping.

An import uses the [remembered profile](#remembered-profile), the variant that the export identifies, or the default variant `skoda-enyaq-77@3`. If the result is not clear, Packtrace asks. See [Choose the vehicle profile at import](import.md).

## Canonical readings

Each value of a TXT, CSV or `.brc` file becomes a canonical reading before Packtrace compares snapshots or splits a recording. The rest of the analysis sees no source label, unit or sign.

| Signal | Unit | Canonical sign and meaning |
| --- | --- | --- |
| `SoCDisplay` | % | Charge on the dashboard. The only charge channel used for intervals |
| `SoCBMS`, `SoCNormalized` | % | Charge of the battery controller and a normalized charge. Shown in reports and used only to detect a conflict |
| `PackVoltage` | V | At the pack terminals |
| `PackCurrent` | A | Positive leaves the pack |
| `SecondCurrent` | A | A second current channel with its own sign. Shown in reports. No calculation reads it |
| `ChargedEnergy`, `ChargedCharge` | kWh, Ah | Counts up from zero |
| `DischargedEnergy`, `DischargedCharge` | kWh, Ah | Counts down from zero |
| `CapacityCharge` | Ah | Full capacity reported by the vehicle |
| `MaxEnergy`, `StoredEnergy` | kWh | Full and remaining energy reported by the vehicle |
| `Odometer` | km | Increases |
| `CellHigh`, `CellLow`, `CellVoltage` | V | Extremes and numbered groups |
| `HealthBMS` | % | State of health reported by the vehicle. Shown under that name only. No calculation reads it, and no shipped mapping has it |
| `Temperature` | °C | Numbered sensors |

- **Units** set the scale. `Wh`, `mV` and `°F` convert to the canonical unit. Ah never converts to kWh, because that needs a validated voltage. Ah counters appear only in the [charge cross-check](analysis.md#charge-cross-check).
- **Sign** is `Same` or `Opposite` for each signal, never for a whole platform. `Unverified` is possible only for `SecondCurrent`. If the sign of another signal is unknown, leave the signal out. The declared sign serves normalization and the cross-check. It does not verify the [direction of the current](#verified-current-direction).
- **SoC definition:** choose the signal by what the channel means, not by its label. If the meaning is unknown, leave the channel out.
- **Missing signals** stay missing. Every signal is optional, and a signal without an entry or without a reading has no value. It never becomes zero.
- **Range** limits apply in the canonical unit and sign. A reading outside the range is excluded and flagged. An invalid charge or energy counter reading rejects a recording, and the message names the signal and what it needs. For an unknown vehicle it [removes the energy figures](analysis.md#partial-reports) instead.
- **Step above the range** (`Over`): only for a displayed charge that the app calculates in steps. A value above the maximum by less than this step counts as the maximum, and the report says so. It needs evidence for the exact channel. See [the rule](analysis.md#displayed-charge-above-100-).
- **Aliases** are alternative labels for the same signal, for example in another app language. An export that contains two of them for one signal is rejected.

## Vehicle variants

Unknown optional fields stay empty. `nil` means an unknown number, so zero is never a valid count. A variant never inherits counts or a capacity from another one.

- **Declared count:** the grid always has this size. If the mapping can read more channels and the export has some beyond the count, the report warns with the declared count, the number of extra channels and the highest number. Only a valid reading counts as an extra channel: a placeholder, a wrong unit or a value outside the range is ignored without a warning. The warning covers the whole file, also when the extra channels appear only in another interval. These readings never enter the grid, count, minimum, maximum, spread or interval checks.
- **Unknown count:** the grid ends at the highest channel in the export.

Extra channels often mean that the profile does not fit the vehicle. Packtrace [asks](import.md) and then warns instead of rejecting the export, because the other readings do not depend on these channels and one stray channel should not discard them. Check the profile before you use the report.

The default mapping reads channel numbers up to 999, the limit of the registry. The default variant declares 96 cell groups and 24 temperature sensors. An export with 108 cell groups therefore [needs a decision](import.md). If a user selects the default variant anyway, the report shows figures for groups 1–96 only and a warning that names the other 12. This is not support for such a pack: its figures are incomplete, and it needs its own variant with [evidence](#evidence-for-support). For a new mapping, set `Channels` higher than the largest known pack, because labels above that limit are ignored without a warning.

A capacity reference has a value in kWh or Ah, a source and one kind: `Gross`, `Net`, `Usable`, `Nominal` or `Undocumented`. `Net` is the net capacity as stated by the manufacturer. `Usable` is reserved for a value whose source defines the usable window, for example from displayed 100 % to 0 %. Never record a net value as usable, or the reverse. See [energy terms](protocol.md#energy-terms). Reports store the net reference in kWh. It sets the [plausibility limits](analysis.md#what-the-numbers-mean) of energy figures. No percentage uses it yet. An `Undocumented` value must never become the basis of a percentage.

The only shipped variant with a pack reference is the Škoda Enyaq with a 77 kWh pack, 96 cell groups and 24 temperature sensors. Škoda states both capacities in its [technical specifications of the Enyaq iV](https://www.skoda-storyboard.com/direct-download/2022/04/TD-ENYAQ-iV-en.pdf) of 28 March 2022: "Battery capacity brutto (netto)" is 82 (77) kWh for the Enyaq iV 80 and 80x. The [sheet for the Enyaq iV 4×4](https://cdn.skoda-storyboard.com/2023/01/Technical_data_Enyaq_iV_4%C3%974_1e0ac647.pdf) of 17 January 2023 repeats the values for the 80x. The registry records 82 kWh as `Gross` and 77 kWh as `Net`. The sheets do not define "netto" and do not say how the value was measured. Battery test providers publish a usable value below the net value, so the two are different quantities. No usable value is recorded. The model years of the variant stay unknown, because the sheets do not state them.

### Shipped versions

| Variant | Mapping | Content |
| --- | --- | --- |
| `skoda-enyaq-77@1` | `skoda-enyaq-en@1` | The first released rules. For saved reports only |
| `skoda-enyaq-77@2` | `skoda-enyaq-en@2` | Adds both Ah counters and the sign of `DC Battery Current #2`. The vehicle and all other signals are the same. For saved reports only |
| `skoda-enyaq-77@3` | `skoda-enyaq-en@3` | Accepts a displayed charge that is [slightly above 100 %](analysis.md#displayed-charge-above-100-). Everything else is the same. For new Enyaq imports |

Real exports of this vehicle confirm the labels, the units, the counting directions of the kWh and Ah counters and the [direction of both currents](#verified-current-direction): a snapshot, one external DC charge and one discharge while parked with active heating. They stay outside the repository. One short drive showed signals consistent with regeneration. The amount recovered has not been independently verified. The [cross-check](analysis.md#integrated-cross-check) is still withheld if a recording contradicts the declared sign.

An export without Ah counters gives the same figures with versions 1 and 2. Only the text about the second current differs. An export without a displayed charge above 100 % gives the same report with versions 2 and 3, except for the version number.

### Nissan Leaf recordings

Two English [native recording](brc.md) mappings have **no vehicle variant**. Import requires the exact connection profile in the version 2 header and a pack voltage, numbered cell voltage or temperature in the expected unit and range. The name selects a layout only. A matching Leaf header excludes the default mapping, even if the file also has Enyaq labels. Recalculation checks the header again.

| Field | `nissan-leaf-ze1-en@1` | `nissan-leaf-ze0-en@1` |
| --- | --- | --- |
| Connection profile | `Nissan Leaf ZE1 (2017-2025)` | `Nissan Leaf ZE0/AZE0 (2010-2017)` |
| Cell group in mV | `Cell Voltage 1`, … | `Cell #1`, … |
| Sensor in °C | `Battery Temperature 1`, … | `Battery temperature #1`, … |
| Pack in V | `Total Battery Voltage` | `Battery voltage` |
| Current in A, direction unknown | `HV Battery Current` | `Battery current` |
| Odometer in km | `Odometer` | Unavailable |

We checked two ZE1 recordings and one ZE0/AZE0 recording from the same car. This verifies two layouts on one car. Its generation, model year, pack, replacement history and app version remain unconfirmed. Both layouts had 96 cell channels, with three temperature channels in ZE1 and four in ZE0/AZE0. These are observations only. The grids end at the highest valid reading and preserve gaps.

- The numbered channels used whole mV. Dividing by 1,000 gave a sum close to the pack voltage in each recording. The spread uses individual readings. Shunt flags and separate extrema never fill gaps. Temperatures used whole °C, voltage had up to two decimals and current up to three. These are export resolutions. Sensor accuracy is unknown.
- The ZE1 layout can contain another voltage and several current channels. Only the labels above are used. The current appears as the second current channel with its original sign and unknown direction. No paired charge and discharge establish its sign convention. Trip energy cannot supply the two cumulative pack counters.
- The charge and health fields were missing or outside their percentage ranges. The charge field did not corroborate a dashboard observation. The Ah field varied implausibly. Packtrace ignores these fields even if a single value looks plausible. There is no conversion from Ah to kWh and no capacity reference. See [evidence for support](#evidence-for-support) before extending these mappings.

## Profile stored with a report

Each new report stores a snapshot in the same database statement as the analysis and the original files:

| Field | Content |
| --- | --- |
| `Variant` | ID and version of the vehicle variant |
| `Mapping` | ID and version of the signal mapping |
| `Capacity` | The net new-pack capacity in kWh with value, unit, kind and source, or `null` when the variant has none. Other kinds and Ah values are never stored here. Saving and backup verification refuse them |
| `Provenance` | How the report got the profile |

| Provenance | Meaning |
| --- | --- |
| `default` | Automatic default. It was the only possible variant, but the export did not identify the pack and nobody confirmed it |
| `detected` | The export met the whole [matching rule](import.md#matching-rule). No user confirmed it |
| `confirmed` | A user remembered it for the vehicle or accepted the suggestion for this import |
| `manual` | A user selected it for this import |
| `unknown` | A user imported [without a vehicle profile](import.md#unknown-vehicle). Only the mapping is stored. Variant and capacity are empty |
| `legacy` | The report is older than schema 8. No variant, mapping or capacity is stored. A [database with schema 11](operations.md#start-with-a-new-database) has no such report |

No provenance proves that the profile fits the vehicle. An export that Packtrace can read is not evidence for the pack.

The snapshot never changes. A changed preference, a new registry version or a replaced pack does not alter it. The report page and the PDF, including the sanitized PDF, show the profile and its origin under **Validation and limits**. A variant ID names a model, not a single vehicle. The page does not show the stored capacity.

**Recalculate** uses the variant and mapping version stored with the report, never the current preference or a newer version. A report of `skoda-enyaq-77@1` therefore gets the [verified direction](#verified-current-direction) of the pack current, but no Ah cross-check. To use a newer version, import the original file again. This makes a new report. If this release does not contain them, Packtrace does not use a similar profile instead. The report page explains the limit and hides **Recalculate**, and a direct request returns HTTP 422. The original report, its PDF and its files stay.

**Legacy reports** stay readable. Packtrace does not assign a model to them, neither during the upgrade nor from the VIN. Before schema 8 there was only one set of rules, which is now `skoda-enyaq-77@1`. A recalculation of a legacy report uses exactly these rules and shows them as an unconfirmed default. This is not stored.

## Remembered profile

The history page shows under **Vehicle profile** how the next import gets its profile. Select a variant and **Remember this profile** to store it for this vehicle. **Clear remembered profile** returns to the automatic selection. An import never changes this setting. Packtrace asks if an export [contradicts](import.md#matching-rule) the remembered profile.

- The setting belongs to one vehicle of your account.
- It needs the same session and session-bound form value as an upload. After the password changes, old sessions cannot change it.
- Saved reports stay unchanged and each one shows its own profile.
- It names a vehicle and pack. If a release has a newer version of the variant, the next import uses the newest version without a question, and the report stores that version as `confirmed`. This is correct because all versions of one ID describe the same make, model and pack. The registry refuses anything else. The stored setting keeps the version that the user remembered, and `packtrace delete` shows that version. A selection from an upload form that is older than the release works the same way.
- If a release does not contain the remembered variant, imports stop with a message until a user clears it. Packtrace does not fall back to the default silently.
- The access log records the request path, but not the profile.

**Clear remembered profile** and the deletion of the last report remove it.

## Comparable reports

[Battery over time](trend.md) puts two reports of one vehicle in the same series only if all of these are true:

1. `Variant` has the same ID and version.
2. `Mapping` has the same ID and version. Another mapping can read another channel under the same signal name.
3. Neither report is `legacy`. Legacy reports form their own series, because their model is unknown. They never join the series of a variant.
4. Neither report is `unknown`. Two reports without a variant can come from different packs.

For a figure relative to a new pack, two more rules apply. `Capacity` must be present in both reports with the same value, unit and kind, and the provenance must be `confirmed` or `manual`. `detected` is not enough, because another pack can have the same labels and channel counts.

Different provenance does not split a series, because the same rules read the values. Show it for each report. A report that is left out needs a visible reason, for example "other vehicle variant". An ID with another version counts as different, even if the change looks small.

This also applies to `skoda-enyaq-77@1`, `@2` and `@3`: they are **not comparable** and form separate series. After the update to `@3`, new imports therefore start a new series. These versions read all signals of a trend in the same way, but the rule cannot know this from the version number. An exception for each harmless change would need a manual decision, and a wrong decision would mix two meanings in one series without a warning. To continue a series after an update, import the original files of the older reports again.

### Before any percentage

Packtrace shows a percentage only if all of these are true. Otherwise the report names a condition that fails:

1. The provenance is `confirmed` or `manual`, and the profile has a reference.
2. The figure and the reference have the same kind. An `Undocumented` figure never gets a percentage.
3. Both state the same method and the same charge window. A missing method or window never counts as equal.
4. Both have the same unit and a positive value.

The percentage states its uncertainty only if the uncertainty of both values is known. Otherwise the report says that none is known.

The shipped data meets these conditions for no figure:

- It must be known whether the gateway maximum of the vehicle describes the net, usable or gross window. That is undocumented today, so no percentage of the gateway maximum is possible yet.
- A drive projection estimates the energy of the displayed 0–100 % window. The stored net value has another kind and states neither a method nor this window. A future reference needs all three, with a source.

Net and usable values of one pack can differ by several percent. The wrong reference moves the result by the same amount.

### Limits

These fields cannot show that a pack was replaced by one of the same variant. The stored `Algorithm` of intervals and the engine version are separate conditions for comparing methods.

## Add a profile

1. Collect the evidence below. Without it, do not add an entry.
2. Reuse a mapping if every label, unit, sign and meaning is the same. Otherwise add a mapping with a new ID.
3. Add the variant with only the fields that have a source.
4. Write synthetic fixtures and tests first: a snapshot, a drive and a charge with the source labels and signs, a missing channel and a value outside the range.
5. Run `go test ./internal/battery`. The tests validate the registry. It rejects duplicate IDs, one label for two signals, unknown or incompatible units, a missing sign, a range that contradicts the sign, an unknown mapping and a capacity without kind or source.
6. Update [vehicle compatibility](capture.md#vehicle-compatibility) with exactly what was tested.

IDs use lower-case words joined by hyphens. Never change or remove a released entry, because saved reports refer to it. Add the same ID with the next version. If a variant must use a new version of a mapping, it needs a new version too. Imports, the matching rule and the forms use only the newest version of each variant, so two versions never compete and a vehicle appears once. Another make, model or pack needs its own ID. Set `defaultVariant` to the newest version and never change `legacyVariant`. A test compares every released entry with a stored digest. Add the digest of a new entry and never change an old one. Add new signals at the end of their block in `signals.go`, because the digest covers their numbers.

## Evidence for support

| Claim | Required evidence |
| --- | --- |
| Labels and units | A real export from this vehicle, kept outside the repository |
| Meaning of the SoC channel | Dashboard readings at two different charge levels |
| Sign of current and counters | A recording of an external charge and of a discharge, see [below](#verified-current-direction) |
| Cell groups and sensors | The count in the export, confirmed by a second source |
| Capacity | A manufacturer document that states the value and its kind |

A shared platform, a similar label, a forum post, a screenshot or data in a public repository is only a hypothesis. It can guide synthetic tests, but it does not support a vehicle. Never commit a real export, a VIN, coordinates or measurements from an owner. See [AGENTS.md](../AGENTS.md).

### Verified current direction

Reports say "charging" or "discharging" only if the direction is verified for the exact mapping version and current channel. `Directions` in the shipped registry lists these channels. It is separate from the mapping, so a released mapping does not change.

| Mapping | Verified channels |
| --- | --- |
| `skoda-enyaq-en@1` | `DC Battery Current`, declared `Same` |
| `skoda-enyaq-en@2` and `skoda-enyaq-en@3` | `DC Battery Current`, declared `Same`, and `DC Battery Current #2`, declared `Opposite` |

The evidence is one external DC charge and one discharge while parked with active heating, both from a real Škoda Enyaq. `DC Battery Current` was negative during the charge and positive during the discharge, in agreement with the kWh and Ah counters. `DC Battery Current #2` had the opposite sign in both. During the charge, the integrated current and the Ah counter agreed within about one percent.

**Limit:** one short drive showed signals consistent with regeneration. The amount recovered has not been independently verified. Each report that shows a direction says so.

The drive was recorded with the same vehicle. In both samples with a reversed `DC Battery Current`, the vehicle slowed down, the kWh and the Ah counter for charge rose, and `DC Battery Current #2` had the opposite sign. This agrees with the declared signs. It is limited evidence, and no independent meter measured the energy.

Packtrace adds this sentence when it shows a report or makes a PDF. It is not stored. Older reports that show a direction therefore get the current sentence too. Their figures do not change.

To verify a channel:

1. Record the real vehicle during a known external charge and during a known discharge, for example a drive. If the discharge is not a drive, state this limit. Both recordings need the current channel, the pack voltage and both energy counters.
2. Check that the current has one sign during the charge and the other sign during the discharge, and that this agrees with the counters and with the declared `Sign`.
3. Keep the recordings outside the repository. Add the channel under the mapping version to `Directions` and describe the evidence in the pull request, without measurements from the owner.

If the declared `Sign` is wrong, do not add the channel. Add a new mapping version with the correct sign.

A cross-check without a contradiction, a label or a confirmed profile is no evidence. A new mapping version starts without evidence. A report stores the current with the sign of the export. It stores the sign convention only if the direction was verified at the time of the analysis. A saved report keeps "direction unknown" until you use **Recalculate**, which applies newer evidence.
