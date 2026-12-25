# What the numbers mean

- Net output equals the increase in discharge magnitude minus the increase in charge. Input during a drive includes regenerative braking. A net recharge is shown separately.
- A discharge of at least 70 percentage points enables a linear full-window estimate. For example, 64 ÷ 0.90 gives 71.1 kWh. This assumes equal energy per displayed percentage point.
- The plausibility checks use the net capacity C of the stored profile. An interval may have at most 1.23 × C of net energy, and a projection must be between 0.19 × C and 1.17 × C. For 77 kWh these are the earlier fixed limits of 95, 15 and 90 kWh. A profile without a net capacity has no such limits, and its reports show no projection. The 70-point cutoff and the limits are heuristics. They have not been validated across different battery designs.
- Temperature, balancing, reserves and load affect comparisons. Neither a drive projection nor a gateway estimate establishes certified state of health.

## Reference and channel limits

Packtrace does not look up the original capacity from the VIN and has no capacity reference for the whole server. A fixed value such as the earlier 77 kWh ratio gave wrong percentages for other packs. The gateway maximum and a drive projection are shown as they are. The reference of a report is the [net capacity stored with its profile](profiles.md#profile-stored-with-a-report).

A percentage needs a confirmed or manually selected profile. The figure and the reference must also describe the same capacity kind, method and charge window. The report then states the uncertainty, or says that none is known. Otherwise it shows **No benchmark** and names the reason. See [the conditions](profiles.md#before-any-percentage). Today every report shows **No benchmark**:

- The gateway does not document whether its maximum covers net, usable or gross energy. It is an estimate of the vehicle and never gets a percentage.
- A drive projection estimates usable energy between displayed 100 % and 0 %. The stored reference is a net capacity without a stated method or window.

If a signal mapping has a state of health from the battery controller, the report shows it as **State of health reported by the vehicle**. Packtrace does not calculate or check it and does not use it for another figure. No shipped mapping has this signal. Only a synthetic mapping has tested it. No figure in a report is a certified state of health.

The default [vehicle variant](profiles.md#vehicle-variants) declares cell groups 1–96 and temperature sensors 1–24. The maps show channel numbers in order. A dash means no usable reading was available for that position. A vehicle may have fewer channels. If an export has more, the readings above these counts are excluded from every figure, and the report shows a warning with their number. The profile then probably does not fit the pack, and the maps, the spread and the voltage range are incomplete.

These reports do not certify battery health, clear faults, establish a fleet benchmark or determine warranty eligibility.

Every HTML report and every PDF list the same **Validation and limits**: the [stored profile](profiles.md#profile-stored-with-a-report) and its origin, the energy window, the charge channels at both ends, the integrated cross-check, recharge losses, the reason for a missing projection and the benchmark or its absence. Follow the [measurement protocol](protocol.md) for results that you want to compare.

## Quality summary

The **Quality summary** follows the main values on the report page and is on the first page of every PDF. Both use the same text. It states what limits the figures of this report, in this order:

1. **Intervals:** the interval that the figures cover, and the number of unresolved, ambiguous, excluded and accepted other intervals. If no interval passed the checks, it says so.
2. **Charge readings:** charge channels that disagree, a missing displayed charge, and dashboard readings of the user.
3. **Energy:** why no energy was measured, or a cross-check that contradicts the counters.
4. **Excluded data:** readings that failed a check, wrong single charge readings, and channels beyond the number in the profile.
5. **Cell voltages** and **Temperatures:** how many channels have a reading, and the spread across them.

Lines 1 to 4 show only if they apply. A total such as "93 of 96 groups" needs a stored vehicle profile that declares it. An unknown vehicle and a report from before stored profiles show only the number of readings, here and in the headings and notes of the [maps](#cell-group-and-temperature-spread).

On the report page, each line links to the section with the details. The summary contains no private field. Without a limitation, it still gives no verdict, because automated checks of an export say nothing about the health of the battery.

## Partial reports

A report shows only what the stored profile and the readings support. A missing value says "Not available" or has a dash. It is never zero.

If a vehicle was imported as [unknown](import.md#unknown-vehicle), nobody verified the signal mapping for it. The report then changes in these ways:

| Part | Report of an unknown vehicle |
| --- | --- |
| Readings, maps, spread, test conditions | Shown. Maps count only the channels in the export |
| Energy | **Net counter change** instead of **Net pack energy**: the difference of the values that the vehicle states |
| Projection and percentage | Never shown, because no pack size and no reference is known |
| Cross-check of energy or charge | Withheld, because nobody verified the sign of the current |

Even the counter change needs evidence from the same interval: accepted units, both counters at both ends in the direction of the mapping, and a displayed charge that moves with them. If the charge channels disagree but the displayed charge moves with the counters, the interval is [unresolved](#conflicting-charge-channels), as for a known vehicle. Dashboard readings cannot replace a missing or contradictory displayed charge. Without this evidence, the report shows the readings only and gives the reason under **Energy window**. One charge or counter reading with a wrong sign, unit or range removes all energy figures of a recording. In the interval table, a row without this evidence shows no net energy and no direction. For a known vehicle, Packtrace still rejects such files. Snapshots in the wrong order are always rejected.

## Test conditions

The block **Test conditions** near the top of the page and the PDF shows under which conditions the readings were taken. It lists only what the export contains. A missing value has no row and is never shown as zero. A report with a start and an end shows both, and says "not available" if one of them has no value.

| Row | Meaning |
| --- | --- |
| Capture time | The date and time in a TXT snapshot, exactly as written. The time zone is unknown, so Packtrace does not convert it. It is separate from the import time. A native [`.brc` recording](brc.md) gives the date and time of the readings. A CSV recording states no date and has no such row |
| Displayed, BMS and normalized charge | Each charge channel under its own name, also when they disagree. If the displayed charge is missing, the report says so and shows the others. No calculation uses them in its place |
| Temperature range | The lowest and highest sensor and the number of sensors with a reading |
| Pack current | The current at the reading with the sign of the export. Its direction, charging or discharging, appears only if it is [verified](profiles.md#verified-current-direction). A note then states the limit of the evidence: one short drive showed signals consistent with regeneration, and the amount recovered has not been independently verified. The report rounds a current to 0.01 A. A rounded value of 0 A is "at rest" at that moment. It does not prove a rest before it |
| Second current channel | A second channel of the export with the opposite sign. Its direction is verified since `skoda-enyaq-en@2`. No calculation uses it |
| Highest and lowest cell voltage | The two limits that the vehicle reports, beside the limits that Packtrace calculates from the cell-group readings. A snapshot also states the difference. A recording does not, because its group readings can be minutes older than the limits of the vehicle and the report does not store the sample times |
| Odometer | As reported by the vehicle |

Each row says who states the value: **reported by the vehicle**, **calculated by Packtrace** or, for the capture time, the export.

The report shows the value with the sign of the export and "direction unknown" in these cases:

- No recording has verified the direction for this version of the signal mapping. This applies to the second current channel of `skoda-enyaq-en@1`, also if a user confirmed or selected the profile.
- The report was saved before the evidence existed. **Recalculate** applies the evidence.
- The vehicle was imported as [unknown](import.md#unknown-vehicle), because evidence from another vehicle does not cover it.
- The current flows against the energy or Ah counters of the same recording interval. See the [cross-check](#integrated-cross-check). The second channel then has no direction either, because the convention is in doubt. Agreement with the counters does not verify the direction.

In a recording, a current sample older than 5 s at the start or end of an interval counts as not available, because the load changes quickly. The other rows can hold older samples, because CSV channels are polled at different times.

Reports from before this block show the values they have and a note. They did not store the capture time, the currents and the cell limits of the vehicle. The stored analysis stays unchanged. **Recalculate** shows all rows if the original files are still stored.

### Voltage summary and cell groups

The vehicle reports the highest and the lowest cell voltage. If one of them differs from the group readings by more than 11 mV, the report warns that the voltage summary differs.

- **Snapshot:** always compared.
- **Recording:** compared only if the limit of the vehicle and the last sample of every cell group are at most **5 s** apart. Packtrace uses the same limit to pair voltage and current, because the cell voltage changes with the load within seconds. If one group is older, Packtrace makes no statement. The [test conditions](#test-conditions) still show both values.

Reports from before this rule compared samples of any age. The stored analysis stays unchanged and keeps its warning. For every recording, the warning now adds that the readings are from different times and do not show an error alone. **Recalculate** applies the rule.

## Cell-group and temperature spread

Above each map, HTML and PDF name the lowest and the highest channel, the average and both deviations. All tied channels are named. More than five are counted first and listed as ranges, for example "12 groups at 3.780 V, 8 mV below the average: 1–7, 9, 11–14". The average covers only channels with a reading, inside the declared count of the profile. A missing channel never counts as zero, and the report states how many positions have no reading. If the profile declares no count, or if the report has no profile with a vehicle, the report states only the number of channels in the export. The map keeps its positions.

In HTML, the summary also names the positions without a reading. The map marks each lowest reading with ▼ and each highest reading with ▲. If all readings are equal, it has no mark. Below the map, **All group readings as a table** and **All sensor readings as a table** list each number with its reading, its deviation and the same marks as words. Screen readers get the table and not the map, so they do not read the values twice. The PDF is unchanged.

The number with a sign in each tile is its deviation from the average, in mV or °C. Packtrace calculates it from the exact average, so it can differ by 1 mV from the difference of the shown numbers. Readings and temperature differences are both in °C. The words "spread", "above", "below" and "deviation" mark a difference. The tile color repeats it in fixed steps, blue below and orange above the average:

| Shade | Cell groups | Temperature sensors |
| --- | --- | --- |
| Neutral | up to 10 mV | up to 1.0 °C |
| Light | 11 to 20 mV | 1.1 to 2.0 °C |
| Medium | 21 to 30 mV | 2.1 to 3.0 °C |
| Dark | 31 mV or more | 3.1 °C or more |

The deviation is rounded to 1 mV or 0.1 °C first, so the color always agrees with the number. The step sizes follow from the exports and from readability:

- Some exports round cell voltages to 10 mV, others to 1 mV. Temperatures can be rounded to whole degrees. One step equals the coarsest of these, so one rounding step alone never changes a color.
- A pack with a spread of up to 10 mV, for example 8 mV, is always neutral. A pack with a spread of 80 mV always has at least one dark tile, because one end is at least 40 mV from the average.
- Three shades on each side stay easy to tell apart. The number shows larger differences.

The steps are not a health threshold. Packtrace has no source for a limit and gives no verdict. Charge level, load, temperature and rounding affect the spread. Compare reports only under [similar conditions](protocol.md). [Battery over time](trend.md#lowest-cell-groups) does this for the lowest groups. If all readings fit a 10 mV or 1 °C raster, the report says that finer differences are not resolved.

The figures are calculated when a report is shown. Older reports show them without recalculation, and the stored analysis stays unchanged.

## Changes that are too small

A short recording at rest is not wrong, but it has nothing to measure. Packtrace says so and recommends a longer drive or charge, or a snapshot of all sensors. It gives this reason only if both are true:

- The displayed charge changes by 1 point or less, the coarsest step of this channel.
- The net energy fits this change. The true change can be up to 1 point more or less than the shown change, at 1.43 % of the net capacity C per point. For 77 kWh and an unchanged display this allows up to 1.1 kWh in each direction. Without a net capacity, Packtrace uses the limit for 77 kWh, because nothing then proves a contradiction.

More energy, or a larger change against the energy, stays "inconsistent energy or charge change". The checks did not change. Such an interval was excluded before and stays excluded. Only the reason is new.

## Conflicting charge channels

Two snapshots whose displayed charge and BMS or normalized charge differ by more than 10 points do not fail. The report measures both counters and shows **Unresolved** for the charge window, with no projection. Packtrace never picks the channel that gives a convenient result. All channel values stay visible at both ends.

Enter the charge that the dashboard showed at the start and the end in **Dashboard readings**. The readings pass the same charge and projection checks as a vehicle channel. Readings that fail are rejected with the reason. Accepted readings are stored beside the report, never in the original analysis, and apply to the original and the recalculated view of the same figures. For a recording, they belong to one interval with its boundaries and algorithm version, like a confirmation. If these differ from a fresh calculation, Packtrace rejects the form and you must reload the report. The report shows the vehicle result and the dashboard result side by side.

### Intervals of a recording

An interval of a recording gets the status **unresolved** when the last values of these channels differ by more than 10 points at its start or its end. Select it in the interval table to see its counters, all channel values and the cross-check, and to enter dashboard readings for exactly this interval. The other intervals do not change, and the report never opens on an unresolved interval by itself.

- The counters still need to pass their checks. A counter reset, a pause, a partial end or more net energy than the [plausibility limit](#what-the-numbers-mean) stays excluded.
- An interval without recorded motion and with less than 1 kWh net stays excluded as too small to measure.
- The last values of two channels can be from different times. If all sensors are recorded, check the dashboard before you trust the difference.
- An interval that is also doubtful, for example because of conflicting duplicates, is ambiguous. Confirm it first, then enter the readings.

**Change in `segments/4`.** Up to `segments/3`, such an interval was excluded, and a recording without another usable interval was rejected. Interval boundaries and all other figures are the same. A saved report keeps its result, algorithm version, confirmations and dashboard readings. **Recalculate** shows the new status. Confirmations and readings belong to one algorithm version. If you need them in the recalculated view of an older recording, enter them there again.

## Displayed charge above 100 %

After a full charge, the displayed charge in an export can be a few hundredths above 100 %. Car Scanner calculates it from a coarser raw value, in steps of about 0.4 percentage points. Such a reading is not wrong, so Packtrace uses it as 100 % and does not discard it. A warning in the report then says that the export has a slightly higher value. The [quality summary](#quality-summary) does not repeat it, because the reading limits no figure and is not excluded. The original file stays unchanged.

- **Limit:** a value above 100 % by less than 0.4 points, so less than one step. A higher value, a negative value and a value that is not a number are invalid as before. A recording is then refused. In a snapshot the reading is left out, with a warning.
- **Where:** the rule belongs to the [signal mapping](profiles.md#shipped-versions) `skoda-enyaq-en@3`. It is the same for CSV, `.brc` and TXT snapshots, also for an unknown vehicle. It rests on one export of one vehicle and does not apply to other mappings. The BMS charge and the normalized charge have no such rule.
- **Dashboard readings** that you enter must be 0 to 100 %, as before. They come from the scale of the dashboard, not from a calculated value.
- **Saved reports** keep their mapping version, so a recalculation gives the same result as before. To use the new rule, import the original file again.

## Single wrong charge readings

Car Scanner sometimes writes one wrongly decoded block, for example a displayed charge of 5 % in a charge from 40 % to 47 %. The BMS charge of the same block is then wrong too, so the two channels do not reveal it. Packtrace excludes a displayed or BMS charge reading of a recording only if the profile has a net capacity C and all of these are true:

- **It jumps and returns.** It is at least 10 points above both neighbors or at least 10 points below both. The neighbors are the readings of the same channel before and after it, each at most 10 minutes away.
- **The neighbors fit the counters.** Their difference has the direction of the measured net energy (input minus output) and needs at least the lower limit of net energy per point. The net energy is at most the upper limit. If the charge rises between the neighbors but more energy left the pack than entered it, no reliable pair of neighbors exists and the reading stays.
- **The counters rule out the jump.** A real fall needs output and a real rise needs input. The reading is wrong if one of the two directions has less energy than the lower limit.

The limits follow the net capacity C of the [profile](profiles.md), like the plausibility checks of an interval:

| Limit | Rule | For 77 kWh | For 10 kWh |
| --- | --- | --- | --- |
| Lower | 0.19 % of C per point | 0.15 kWh per point | 0.019 kWh per point |
| Upper | 1.43 % of C per point plus 3.9 % of C | 1.1 kWh per point plus 3 kWh | 0.14 kWh per point plus 0.39 kWh |

A new pack needs about 1 % of C per point. The lower limit is about a fifth of that. This margin covers an aged pack, a charge display that is not linear and counters with an error, so a real change passes. A 10 kWh pack can really go 40 → 30 → 40 % with 1 kWh out and 1 kWh in, and the reading stays. A legacy report is recalculated with the 77 kWh of its [only possible profile](profiles.md).

**Without a net capacity, no reading is excluded.** This applies to an unknown vehicle and to a profile without a capacity. Even a counter that did not move does not prove the reading wrong then: the vehicle can correct its display and charge back, and without a pack size nothing shows whether the energy fits the return. For an unknown vehicle, nobody verified the counters either. The interval keeps its warning, and an exclusion never adds an energy figure.

Rounding is allowed for in every comparison with the lower limit:

- **Charge: 1 point.** This is the coarsest step of a charge channel. The export does not show the true step, because Car Scanner can write a whole point as 41.0. A difference therefore counts as 1 point less. If the neighbors differ by less than 1 point, their true order is unknown and the direction is not checked. If they differ by exactly 1 point, the net energy must not have the opposite direction.
- **Energy: one step of each counter used**, for example 0.01 kWh. A single direction uses one counter and the net energy uses both.

The energy is the full change of both counters around the two neighbors. It starts at the last counter samples before the earlier neighbor, or up to 5 s after the first reading of the recording. It ends at the first samples of both counters at or after the later neighbor. Only if the recording ends before that, samples up to 5 s before the later neighbor are enough. So it normally includes more than the energy between the neighbors, and the rule excludes too few readings rather than too many.

Example for 77 kWh: the reading falls from 43 % to 5 % and returns to 44 %. The fall needs at least (38 − 1) × 0.15 = 5.55 kWh of output. The discharge counter did not change, so the reading is wrong.

The report counts the excluded readings, lists the first ten of each channel with value and time, and names the reason. No estimate replaces them, and they do not appear in the [test conditions](#test-conditions). The other signals of the block stay in use, and its counters still divide the time for coverage and pauses. An interval cannot start or end at an excluded displayed charge. The boundary moves to a neighboring complete set of key signals, so the energy of up to one step can count in the other interval. After an excluded BMS reading, the previous BMS reading stays the latest one, as for every channel without a new sample.

**What stays as it was.** If one condition is not met, the reading stays and the interval keeps its warning, for example "Displayed charge fell 38 pp.". This applies to:

- a jump that stays, two or more similar wrong readings in sequence, and wrong readings with only one good reading between them
- the first and the last reading of a channel, and a neighbor more than 10 minutes away
- a counter reset, a counter reversal or conflicting duplicates within this energy measurement or in the 5 s before the earlier neighbor, in any order of the channels
- a jump of less than 10 points
- every reading of a vehicle without a net capacity in its profile
- counters without samples before the earlier neighbor or up to the later one

**Limit for one recording.** For each charge channel, Packtrace keeps at most 10,000 readings that jump and return and that either wait for a counter sample or are proven wrong. This limits the memory for one upload. If one channel has more, Packtrace gives up the check and excludes no reading of this recording. The report and both PDFs say so, and the intervals keep their warnings. Adjacent jumps and jumps that the counters explain do not count.

**Limits.** If two different wrong readings follow each other, for example 5 % and 35 %, the second can pass as a neighbor of the first. Then only the first is excluded, and the second keeps the warning of the interval. The rule cannot tell a decoding error from a vehicle that itself reports a false charge once and then corrects it. Neither value describes the energy in the pack. If the profile has a much larger capacity than the vehicle, the limits are too high and a real change can be excluded. Check the [profile](profiles.md) of the report.

**Change in `segments/5`.** Up to `segments/4`, such a reading made the interval ambiguous. Recordings without an excluded reading have the same intervals and figures as before. Saved reports stay unchanged until you select **Recalculate**. As with every new algorithm version, confirmations and dashboard readings of a recording do not carry over.

**`segments/5/unchecked`.** A recording above the [limit of 10,000 readings](#single-wrong-charge-readings) gets this version instead of `segments/5`. The first builds with `segments/5` had no limit and could exclude more readings, so the same interval can now have another status. A saved report stays as it is. **Recalculate** shows the new version, and confirmations and dashboard readings do not carry over. All other recordings keep `segments/5` with their confirmations and dashboard readings. Later versions get the same suffix, for example `segments/6/unchecked`.

## Counter steps and polling

An energy counter moves in steps, for example of 0.01 kWh. At 11 kW, one step takes about 3 s. A recording that reads the counters faster than that has many sets without a change. The intervals do not depend on it: Packtrace first joins the input of a charge across rests of less than 10 minutes, and only then applies the [rules for a charge](capture.md).

A recording can have at most 512 stretches of drive, charge, parked time, gap and reset. Short regeneration and short stops do not count, because they belong to the drive or charge beside them. Above the limit, Packtrace refuses the recording and asks you to split it.

**Change in `segments/6`.** Up to `segments/5`, the rules used each part of such a charge alone. A charge could become a part of the drive beside it, and a long drive or charge could be refused with "too many direction changes". The [integrated cross-check](#integrated-cross-check) also allows for the age of the energy counters, and no longer takes missing samples for a wrong sign. Recordings without such parts have the same intervals and figures as before. Saved reports stay unchanged until you select **Recalculate**, with one exception: the direction of the current in the test conditions is not stored. A saved report can now show it where it said "direction unknown" because of missing samples. Confirmations and dashboard readings of a recording do not carry over.

## Size of a result

For each interval with measured counters, a report keeps the readings of all cell groups and temperature sensors at both ends. So you can select every interval later, also after its original files were removed. The saved result therefore grows with the number of intervals and channels.

| Limit | Value | Margin |
| --- | --- | --- |
| Result of one recording | 1 MiB | About 220 measured intervals with 96 cell groups and 24 temperature sensors. An interval of this size needs about 4.7 kB. The largest number of channels, 999 of each kind, leaves room for about 20 intervals |
| Results of one ZIP archive together | 16 MiB | 100 recordings with 10 such intervals each need about 5 MB |

- **A recording above its limit** gives no report. The message states the limit and the number of intervals. In an archive, Packtrace asks before it imports the other recordings without this one. Record shorter sessions, or export the recording as CSV and split it.
- **An archive above its limit** is refused as a whole, and nothing is saved. Import the recordings in several smaller archives.
- Packtrace never shortens a result and never leaves out an interval because of its size.
- The limits apply to new imports only. Saved reports of any size stay as they are, and **Recalculate** also works for them, because it saves nothing.

## Integrated cross-check

For a recording with `[8C.BMS] DC Battery voltage` and `[8C.BMS] DC Battery Current`, Packtrace integrates pack power P = V × I with the trapezoid rule. The signal mapping declares that positive current leaves the pack. It joins two power samples only if they are at most 60 s apart and voltage and current are each at most 5 s old. Output (P > 0) and input (P < 0) are integrated and compared separately with the discharge and charge counters, so regeneration never hides a difference. A step whose power changes sign is split at the zero crossing. Each part goes to its own direction, and the two parts share the step's sampling and quantization bounds by time. A ramp from +40 to −40 kW over 60 s therefore counts 0.1667 kWh output and 0.1667 kWh input. An interval boundary inside a step splits it the same way. The power at the boundary is interpolated linearly, and each part goes to its own interval. Time that two power samples do not bracket, for example before the first sample of a recording, counts as a gap and lowers the coverage. Coverage is never clipped, so no interval can hold more time or energy than its own span. Snapshot pairs and reports saved before this check have no cross-check.

Each comparison has a bound, the sum of:

- **Quantization:** ½ × voltage step × |I| + ½ × current step × V for every sample, integrated over time, plus one step of the counter. Steps come from the decimals written in the export, for example 0.1 V or 0.01 kWh.
- **Sampling:** ½ × |ΔP| × Δt per step. It is zero for constant power. A counter sample can be older than the interval boundary, because the signals of one set arrive one after the other. So the time from the older energy counter to the boundary counts too, multiplied by the largest sampled power of the recording. Example: 23 s at 80 kW add 23 ÷ 3600 × 80 = 0.511 kWh.
- **Gaps:** time without joined samples is extrapolated at the mean power of the covered time. The extrapolated energy counts in full as uncertainty.
- **Calibration:** 2 % of the integrated energy as an allowance for current sensor gain. This is an assumption, not a datasheet value.

The result is `consistent` when the counter is within the bound, `inconsistent` otherwise. It is `withheld` when samples cover less than 50 % of the interval or when the current sign is opposite to the counters. Packtrace says this only if the net direction is opposite and the samples alone contain more than a counter has for the whole interval. Missing samples cannot cause that. If samples are missing and the rest only has another direction, for example the way down after a climb, the result is also `withheld`, and the reason names the coverage. Packtrace does not flip the sign. It is `unavailable` without voltage and current. Both measure at the pack terminals. Charger and wall losses stay outside every figure.

## Charge cross-check

If the [signal mapping](profiles.md) has pack current and both Ah counters, Packtrace also integrates the current I × t and compares it with the changes of these counters in Ah. Output and input are separate again. The splits at zero crossings and interval boundaries, the coverage rule, the four parts of the bound and the results are the same as for kWh. Only new current samples count, never a held value. Voltage is not necessary. Ah never converts to kWh or back, and neither check changes a figure of the report.

- **Sampling** includes the time from the older Ah counter sample to the interval boundary, multiplied by the largest sampled current of the recording. Example: 25 s at 100 A add 25 ÷ 3600 × 100 = 0.694 Ah.
- The result is `withheld` if an Ah counter resets or reverses, or if its last sample is more than 30 s older than an interval boundary. The interval itself stays usable, because its kWh counters are independent.
- The result is `unavailable` if one Ah counter has no reading at an interval boundary, or if there is no current.

If the mapping has no Ah counters or the recording contains no reading of them, the report does not mention this check. The shipped mapping has them since `skoda-enyaq-en@2`: `[8C.BMS] Total accumulated charge (Ah)` and `[8C.BMS] Total accumulated discharge (Ah)`. In a real recording of an external DC charge, the integrated current and the counter agreed within about one percent. No such comparison is documented for a drive.

## Worked example

[constant.csv](../testdata/constant.csv) is a synthetic drive: 400.0 V and 100.0 A for 6480 s, sampled every 60 s, displayed charge 100.0 → 10.0 %, discharge counter −1000.00 → −1072.00 kWh, charge counter unchanged. Tests in `internal/battery` assert every value to 1e-9.

| Quantity | Calculation | Expected |
| --- | --- | --- |
| Counter output | 1072.00 − 1000.00 | 72.00 kWh |
| Integrated output | 400 V × 100 A × 6480 s ÷ 3.6 × 10⁶ | 72.000 kWh |
| Quantization | (½ × 0.1 V × 100 A + ½ × 0.1 A × 400 V) × 1.8 h + 0.01 kWh | 0.055 kWh |
| Sampling, gaps | constant power, 100 % coverage | 0 kWh |
| Calibration | 2 % × 72.000 | 1.440 kWh |
| Bound | 0.055 + 1.440 | ±1.495 kWh, consistent |
| Projection | 72.00 ÷ 0.90 | 80.0 kWh |

Variants:

- [charge.csv](../testdata/charge.csv) is a DC charge of 40 minutes at 400.0 V with a current that falls from 120 A to 60 A. The mean of 90 A gives 90 × ⅔ h = 60.00 Ah and 24.00 kWh of input. Both cross-checks are consistent.
- [gaps.csv](../testdata/gaps.csv) drops voltage and current from 1800 s to 3660 s. Coverage is 4620 ÷ 6480 = 71.3 %. The integral still extrapolates to 72.000 kWh, but the gap adds 72 × 1860 ÷ 6480 = 20.667 kWh to the bound.
- 10 mV voltage steps (400.00 V) lower the quantization to (½ × 0.01 × 100 + ½ × 0.1 × 400) × 1.8 h + 0.01 = 0.0469 kWh.
- [reversed.csv](../testdata/reversed.csv) reports −100.0 A. The cross-check is withheld.
- [conflict-start.txt](../testdata/conflict-start.txt) and [conflict-end.txt](../testdata/conflict-end.txt) give 64.00 kWh net and an unresolved window. Dashboard readings 100 → 12 % give 64 ÷ 0.88 = 72.7 kWh.
- [conflict.csv](../testdata/conflict.csv) has a drive of 7.00 kWh, a parked stretch and an unresolved drive of 55.67 kWh. Dashboard readings 90 → 12 % for the last interval give 55.67 ÷ 0.78 = 71.4 kWh.
- [rounded.txt](../testdata/rounded.txt) has cell voltages in 10 mV steps and a gateway maximum of 73.00 kWh. The report shows a rounding warning and no benchmark.
