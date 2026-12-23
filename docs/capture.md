# Capture battery data

## Vehicle compatibility

Choose the connection profile for your vehicle in Car Scanner and use English sensor names. Packtrace currently reads one set of signal names, units and counter conventions, the default [signal mapping](profiles.md). The VIN opens a vehicle’s history. It does not select a parser or battery size.

**Field testing so far.** The only real-world export we’ve checked is a snapshot from a Škoda Enyaq with a 77 kWh pack. The repository uses synthetic examples to test drive and charging calculations. Other vehicles remain unverified, even if they share a platform.

Start with a short export and compare it with the [supported data](#supported-data) below.

- **For a parked snapshot**, look for recognized battery readings such as pack voltage. A snapshot can show individual readings without the three drive signals.
- **For a drive or charge**, check all three signals in the table, including their units and the direction in which each counter changes. A successful import alone cannot verify their meaning.
- **For a different battery configuration**, check the [reference and channel limits](analysis.md#reference-and-channel-limits) before interpreting percentages or missing channels.

## Record a drive

1. Compare the displayed state of charge (SoC) channel with the dashboard on a short drive and confirm both signed counters update. Park before using your phone.
2. After charging, unplug and export **All sensors** as text. For a useful cell comparison, capture readings under low, stable load. Check the export for millivolt precision.
3. Drive normally without plugging in. Stop with a comfortable reserve near a charger and repeat the export before charging. Measure a recharge in a separate pair.
4. Alternatively record one continuous session with [Car Scanner data recording](https://www.carscanner.info/records/). Display the three required numeric channels. Disconnect to save, then on iOS swipe left on the recording and choose More → Share → CSV.

For tests that you want to trend, follow the [measurement protocol](protocol.md). Add `[8C.BMS] DC Battery voltage` and `[8C.BMS] DC Battery Current` to a recording to enable the integrated cross-check.

## Supported data

UTF-8 TXT snapshots use lines such as `[8C.BMS] DC Battery voltage: 366.5 V`. A long-form CSV starts with `SECONDS;PID;VALUE;UNITS`, with optional extra columns. Comma delimiters and decimal commas in unambiguous fields work too. Use elapsed seconds in nondecreasing order, up to one year. An epoch forms each time all three key signals have a new sample. Signals more than 30 s apart make the interval ambiguous. Combined request limit is 16 MiB including multipart overhead.

| Channel | Unit | Expected behavior |
| --- | --- | --- |
| `[8C.BMS] State of charge Display` | % | Dashboard charge, 0 to 100 |
| `[8C.BMS] Total accumulated discharge (kWh)` | kWh | Nonpositive, becomes more negative |
| `[8C.BMS] Total accumulated charge (kWh)` | kWh | Nonnegative, increases with regeneration or charging |

One recording can hold several sessions, for example a drive, a DC stop and a return drive. Packtrace splits it into intervals and never treats a mixed interval as one capacity measurement:

- **External charging** is net input while the odometer stands still. **Regeneration** is input while the odometer advanced within the last 120 s. Without an odometer channel the counters set the direction and the interval says so. Packtrace infers charging from these signals because it does not yet read a dedicated charging-state channel.
- A charge must raise displayed charge by at least 3 percentage points. Shorter input joins the surrounding drive. 1 kWh or more of such input without motion makes the drive ambiguous.
- A counter reset or reversal splits the recording. Every counter sample is checked, also one between two complete sets of key signals, so a reversal that recovers before the next set still excludes that stretch. So do more than 10 minutes without samples, unless the odometer advanced across them. A stationary stretch of 10 minutes or longer becomes its own parked interval. A shorter stop joins a neighbouring drive or charge.
- Changes before the first and after the last complete epoch become partial intervals at the ends of the table. They are always excluded and keep any conflict or failed range check from those samples.
- Each interval passes the same charge, energy and projection checks as a single session. A failed interval stays listed as excluded with its reason. The counter and charge changes of all intervals add up exactly to the first and last samples of the whole recording. A reset row shows no net energy because the counter jump is not energy.
- Conflicting samples with one timestamp, coverage below 50 %, an odometer that moves backwards or a rebound of more than 3 points against the energy flow make an interval ambiguous. Identical duplicates are ignored.

The report opens on the accepted interval with the largest change in displayed charge. Select another interval in the table. An ambiguous interval needs **Confirm and select** first. The confirmation is stored with the interval boundaries and the algorithm version, so it applies again after recalculation only if the boundaries are unchanged. The form sends the shown algorithm version and boundaries. If they differ from a fresh calculation, the confirmation is rejected and you must reload the report. The original analysis is never modified. Coverage is the share of an interval within 60 s of a key sample. A pair of snapshots cannot prove there was no intervening charge. Inspect warnings and repeat under comparable conditions. Missing data stays missing. The example CSV is synthetic, and support for other Car Scanner versions and localized labels is unverified.
