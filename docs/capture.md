# Capture battery data

## Vehicle compatibility

Choose the connection profile for your vehicle in Car Scanner and use English sensor names. Packtrace reads [signal mappings](profiles.md) for the Škoda Enyaq and [native recordings of the Nissan Leaf](#nissan-leaf). Packtrace [selects or asks for the vehicle profile](import.md) at import. The VIN opens a vehicle’s history. It does not select a parser or battery size.

**Field testing so far.** We’ve checked real exports of one Škoda Enyaq with a 77 kWh pack: a snapshot, a recording of an external DC charge, a recording of a discharge while parked with active heating and a recording of one short drive. We also checked three native recordings from one Nissan Leaf. The repository contains synthetic examples only. A shared platform alone cannot establish compatibility.

| Capability | Field evidence |
| --- | --- |
| Labels and units, English names | Exports of a Škoda Enyaq, 77 kWh, and the Leaf signals below |
| kWh and Ah counters, direction of both currents | One external DC charge and one discharge while parked, same vehicle |
| Cross-check in Ah | The external DC charge, same vehicle: agreement within about one percent |
| Both CSV layouts | Long and wide exports of the same two recordings give the same intervals and energy |
| Regeneration | One short drive, same vehicle, showed signals consistent with regeneration. The amount recovered has not been independently verified |
| Projection from a drive | None. Synthetic data only |
| Native `.brc` recordings, version 2 | The [format](brc.md) comes from recordings of one vehicle and their CSV exports |
| Reports without a pack variant | Nissan Leaf. Larger or sparse grids have synthetic tests only |
| State of health reported by the vehicle | None. No shipped mapping has it |
| Opel Corsa-e ([#13](https://github.com/tamcore/packtrace/issues/13)) | None. No export was checked. Only an import as [unknown vehicle](import.md#unknown-vehicle) is possible, if the signal names match |

Start with a short export and compare it with the [supported data](#supported-data) below.

- **For a parked snapshot**, look for recognized battery readings such as pack voltage. A snapshot can show individual readings without the three drive signals.
- **For a drive or charge**, check all three signals in the table, including their units and the direction in which each counter changes. A successful import alone cannot verify their meaning.
- **For a different battery configuration**, check the [reference and channel limits](analysis.md#reference-and-channel-limits) before interpreting percentages or missing channels.

## Nissan Leaf

1. In Car Scanner, choose the connection profile for your car and English labels. Record the numbered cell voltages, battery temperatures and pack voltage. For a useful cell comparison, park first and keep the load steady.
2. Disconnect to save the recording and share the original [version 2 `.brc` file](brc.md). A CSV or TXT file lacks the native header these [Leaf mappings](profiles.md#nissan-leaf-recordings) require.
3. If the recordings have no VIN, unpack the ZIP and import **one recording at a time**. For a private history, sign in and choose your vehicle. An upload without an account creates a [public report](public-reports.md) accessible to anyone with its link.
4. Choose the **Nissan Leaf** recording option with **unknown pack** on the review page. Check the final pack voltage, spread across available cell groups and temperature map. Channels can be sampled at different times.

[Field validation (#14)](https://github.com/tamcore/packtrace/issues/14) covers saved and recalculated HTML and PDF reports for both observed layouts. The recordings do not establish the model year, battery variant or expected number of sensors. Charge, health, capacity, energy intervals and projections remain unavailable.

## Record a drive

1. Compare the displayed state of charge (SoC) channel with the dashboard on a short drive and confirm both signed counters update. Park before using your phone.
2. After charging, unplug and export **All sensors** as text. For a useful cell comparison, capture readings under low, stable load. Check the export for millivolt precision.
3. Drive normally without plugging in. Stop with a comfortable reserve near a charger and repeat the export before charging. Measure a recharge in a separate pair.
4. Alternatively record one continuous session with [Car Scanner data recording](https://www.carscanner.info/records/). Display only the [signals that you need](#record-only-the-signals-that-you-need). Disconnect to save, then on iOS swipe left on the recording and choose More → Share → CSV. If the phone makes a ZIP archive with the CSV, [upload the archive as it is](brc.md#a-csv-recording-in-an-archive). You can also [drop the native .brc file](brc.md#drop-a-recording) or a [ZIP archive with several](brc.md#drop-a-zip-archive) on the start page, but it contains more private data than a CSV.

For tests that you want to trend, follow the [measurement protocol](protocol.md). Add `[8C.BMS] DC Battery voltage` and `[8C.BMS] DC Battery Current` to a recording to enable the integrated cross-check. Add `[8C.BMS] Total accumulated charge (Ah)` and `[8C.BMS] Total accumulated discharge (Ah)` for the [charge cross-check](analysis.md#charge-cross-check).

### Record only the signals that you need

Car Scanner reads one signal after the other. With all sensors selected, one round can take minutes, and a key signal can be missing for that time. The interval then becomes ambiguous, because its key signals are more than 30 s apart. After more than 10 minutes without a complete set and without recorded motion, the recording is split.

- **For a capacity measurement**, record only the three key signals of the [table](#supported-data) and the odometer. Add only the four voltage, current and Ah signals above if you want the cross-checks.
- **For the cell groups and temperatures**, export **All sensors** as text in a separate snapshot while parked, before or after the recording. In a recording, the groups can be many minutes apart, so their spread also contains the change of the voltage in this time.
- **Record a real change.** A recording at rest or a very short drive has nothing to measure. The displayed charge must change by at least 1 point, and a projection needs a discharge of 70 points.

## Supported data

UTF-8 TXT snapshots use lines such as `[8C.BMS] DC Battery voltage: 366.5 V`. CSV recordings can use one of two [layouts](#csv-layouts). Native recordings can use [version 2 of the .brc format](brc.md). Decimal commas work in unambiguous fields. Times must not decrease, except [once at midnight](#recordings-that-pass-midnight), and can cover up to one year. An epoch forms each time all three key signals have a new sample. Signals more than 30 s apart make the interval ambiguous. Combined request limit is 16 MiB including multipart overhead.

| Channel | Unit | Expected behavior |
| --- | --- | --- |
| `[8C.BMS] State of charge Display` | % | Dashboard charge, 0 to 100. [Slightly more](analysis.md#displayed-charge-above-100-) counts as 100 |
| `[8C.BMS] Total accumulated discharge (kWh)` | kWh | Nonpositive, becomes more negative |
| `[8C.BMS] Total accumulated charge (kWh)` | kWh | Nonnegative, increases with regeneration or charging |

One recording can hold several sessions, for example a drive, a DC stop and a return drive. Packtrace splits it into intervals and never treats a mixed interval as one capacity measurement:

- **External charging** is net input while the odometer stands still. **Regeneration** is input while the odometer advanced within the last 120 s. Without a usable odometer reading in the interval, the counters set the direction and the interval says so. If the first odometer reading comes later than the start, the interval says so only if there was input before it, because this input can be regeneration or external charging. A discharge without input has the same direction with or without motion. Packtrace infers charging from these signals because it does not yet read a dedicated charging-state channel.
- A charge must raise displayed charge by at least 3 percentage points. Shorter input joins the surrounding drive. 1 kWh or more of such input without recorded motion makes the drive ambiguous. A smaller input counts as regeneration, and the interval says that it has no recorded motion. Input before and after a stop of less than 10 minutes is one charge for these rules.
- A counter reset or reversal splits the recording. Every counter sample is checked, also one between two complete sets of key signals, so a reversal that recovers before the next set still excludes that stretch. So do more than 10 minutes without samples, unless the odometer advanced across them. A stationary stretch of 10 minutes or longer becomes its own parked interval. A shorter stop joins a neighbouring drive or charge.
- Changes before the first and after the last complete epoch become partial intervals at the ends of the table. They are always excluded and keep any conflict or failed range check from those samples.
- An interval whose displayed charge changes by 1 point or less can be [too small to measure](analysis.md#changes-that-are-too-small).
- Each interval passes the same charge, energy and projection checks as a single session. A failed interval stays listed as excluded with its reason. The counter and charge changes of all intervals add up exactly to the first and last samples of the whole recording. A reset row shows no net energy because the counter jump is not energy.
- A [single wrong charge reading](analysis.md#single-wrong-charge-readings) is excluded if the profile has a net capacity and the energy counters rule it out. The report counts and lists it.
- Conflicting samples with one timestamp, coverage below 50 %, an odometer that moves backwards or a rebound of more than 3 points against the energy flow make an interval ambiguous. Identical duplicates are ignored.
- Contradictory charge channels at an end make an interval [unresolved](analysis.md#intervals-of-a-recording). Select it to enter the dashboard readings.

The report opens on the accepted interval with the largest change in displayed charge. Select another interval in the table. An ambiguous interval needs **Confirm and select** first. The confirmation is stored with the interval boundaries and the algorithm version, so it applies again after recalculation only if the boundaries are unchanged. The form sends the shown algorithm version and boundaries. If they differ from a fresh calculation, the confirmation is rejected and you must reload the report. The original analysis is never modified. Coverage is the share of an interval within 60 s of a key sample. A pair of snapshots cannot prove there was no intervening charge. Inspect warnings and repeat under comparable conditions. Missing data stays missing. The example CSV is synthetic, and support for other Car Scanner versions and localized labels is unverified.

### CSV layouts

Both layouts accept a comma or a semicolon as separator, optional quotes, and LF or CRLF line ends. The same data gives the same readings, intervals and warnings in both. Packtrace stores the original file unchanged.

| | Long | Wide |
| --- | --- | --- |
| Header | `SECONDS;PID;VALUE;UNITS` | `time;[8C.BMS] State of charge Display (%);…` |
| One row holds | One sample | All samples of one time |
| Time | Seconds since the start or since midnight | `HH:MM:SS`, optionally with a fraction such as `.250` |
| Unit | `UNITS` column | Last parentheses of each column name |

- **Empty cells** in the wide layout are missing samples. They are not zero and do not repeat the previous value.
- **Units in the wide layout:** Packtrace always reads the last parentheses as the unit, also when they are empty, and removes them. Everything before them is the signal name. A name that itself ends in a unit therefore needs both: `[8C.BMS] Total accumulated charge (kWh) (kWh)`. A column with only one `(kWh)` is a different signal and is ignored.
- **Unknown columns** are ignored, like unknown signals in the long layout. This includes `LATITUDE`, `LONGITUDE` and the spelling `LONGTITUDE`. Locations never appear in results, logs or errors, but they stay in the stored original file.
- **Limits:** a file can have up to 2048 columns, including an empty last column. Every row needs the same number of columns as the header.

Real wide exports of a Škoda Enyaq match this layout: the time as `HH:MM:SS.mmm`, the unit after each name, also after a name that already ends in a unit, `()` for a missing unit, empty cells and an empty last column.

### Recordings that pass midnight

A time of day falls back to zero at midnight. Packtrace accepts this step back as a day change if all of these are true:

- The previous time is 23:30:00 or later, and before 24:00:00.
- The next time is before 00:30:00. The gap is therefore always shorter than one hour.
- It is the first day change in the recording. Split a recording that passes two midnights.

Only times of supported signals within the [declared channel count](profiles.md#vehicle-variants) count. Later times continue after 24:00:00, for example `24:10:00` in the interval table. After the day change, a time of 24:00:00 or later, or a jump from the first back to the last half hour of a day, rejects the recording. So does every other step back, for example after a clock reset.

A recording that counts from zero can last longer than a day, because its seconds never fall back. If such a counter resets between 23:30:00 and 24:00:00, Packtrace cannot tell the reset from midnight.
