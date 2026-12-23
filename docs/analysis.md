# What the numbers mean

- Net output equals the increase in discharge magnitude minus the increase in charge. Input during a drive includes regenerative braking. A net recharge is shown separately.
- A discharge of at least 70 percentage points enables a linear full-window estimate. For example, 64 ÷ 0.90 gives 71.1 kWh. This assumes equal energy per displayed percentage point. The cutoff and plausibility checks are heuristics. They have not been validated across different battery designs.
- Temperature, balancing, reserves and load affect comparisons. Neither a drive projection nor a gateway estimate establishes certified state of health.

## Reference and channel limits

Packtrace does not look up the original capacity from the VIN and does not compare reports with a capacity reference. Every report therefore shows **No benchmark** with the reason "Packtrace does not compare reports with a new-pack capacity", and never a percentage. A server-wide reference cannot match every vehicle on one instance, and a fixed value such as the earlier 77 kWh ratio gave wrong percentages for other packs. References per vehicle profile, with distinct gross, net, usable and nominal values and their source, exist in the [profile registry](profiles.md). Each new report [stores the net reference of its profile](profiles.md#profile-stored-with-a-report), but no figure uses it. A percentage is part of [#35](https://github.com/tamcore/packtrace/issues/35) and has [open conditions](profiles.md#before-any-percentage). The gateway maximum and a drive projection are shown as they are. Neither is a certified state of health. The gateway does not document whether its maximum covers net, usable or gross energy.

The default [vehicle variant](profiles.md#vehicle-variants) declares cell groups 1–96 and temperature sensors 1–24. The maps show channel numbers in order. A dash means no usable reading was available for that position. A vehicle may have fewer channels. If an export has more, the readings above these counts are excluded from every figure, and the report shows a warning with their number. The profile then probably does not fit the pack, and the maps, the spread and the voltage range are incomplete.

These reports do not certify battery health, clear faults, establish a fleet benchmark or determine warranty eligibility.

Every HTML report and the second PDF page list the same **Validation and limits**: the [stored profile](profiles.md#profile-stored-with-a-report) and its origin, the energy window, the charge channels at both ends, the integrated cross-check, recharge losses and the benchmark or its absence. Follow the [measurement protocol](protocol.md) for results that you want to compare.

## Conflicting charge channels

Two snapshots whose displayed charge and BMS or normalized charge differ by more than 10 points no longer fail. The report measures both counters and shows **Unresolved** for the charge window, with no projection. Packtrace never picks the channel that gives a convenient result. All channel values stay visible at both ends.

Enter the charge that the dashboard showed at the start and the end in **Dashboard readings**. The readings pass the same charge and projection checks as a vehicle channel. Readings that fail are rejected with the reason. Accepted readings are stored beside the report, never in the original analysis, and apply to the original and the recalculated view of the same figures. For a recording, they belong to one interval and its algorithm version, like a confirmation. The report shows the vehicle result and the dashboard result side by side. A CSV interval with conflicting channels stays excluded. Use snapshots at both ends instead.

## Integrated cross-check

For a recording with `[8C.BMS] DC Battery voltage` and `[8C.BMS] DC Battery Current`, Packtrace integrates pack power P = V × I with the trapezoid rule. Positive current leaves the pack. It joins two power samples only if they are at most 60 s apart and voltage and current are each at most 5 s old. Output (P > 0) and input (P < 0) are integrated and compared separately with the discharge and charge counters, so regeneration never hides a difference. A step whose power changes sign is split at the zero crossing. Each part goes to its own direction, and the two parts share the step's sampling and quantization bounds by time. A ramp from +40 to −40 kW over 60 s therefore counts 0.1667 kWh output and 0.1667 kWh input. An interval boundary inside a step splits it the same way. The power at the boundary is interpolated linearly, and each part goes to its own interval. Time that two power samples do not bracket, for example before the first sample of a recording, counts as a gap and lowers the coverage. Coverage is never clipped, so no interval can hold more time or energy than its own span. Snapshot pairs and reports saved before this check have no cross-check.

Each comparison has a bound, the sum of:

- **Quantization:** ½ × voltage step × |I| + ½ × current step × V for every sample, integrated over time, plus one step of the counter. Steps come from the decimals written in the export, for example 0.1 V or 0.01 kWh.
- **Sampling:** ½ × |ΔP| × Δt per step. It is zero for constant power.
- **Gaps:** time without joined samples is extrapolated at the mean power of the covered time. The extrapolated energy counts in full as uncertainty.
- **Calibration:** 2 % of the integrated energy as an allowance for current sensor gain. This is an assumption, not a datasheet value.

The result is `consistent` when the counter is within the bound, `inconsistent` otherwise. It is `withheld` when samples cover less than 50 % of the interval or when the current sign is opposite to the counters. Packtrace does not flip the sign. It is `unavailable` without voltage and current. Both measure at the pack terminals. Charger and wall losses stay outside every figure.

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

- [gaps.csv](../testdata/gaps.csv) drops voltage and current from 1800 s to 3660 s. Coverage is 4620 ÷ 6480 = 71.3 %. The integral still extrapolates to 72.000 kWh, but the gap adds 72 × 1860 ÷ 6480 = 20.667 kWh to the bound.
- 10 mV voltage steps (400.00 V) lower the quantization to (½ × 0.01 × 100 + ½ × 0.1 × 400) × 1.8 h + 0.01 = 0.0469 kWh.
- [reversed.csv](../testdata/reversed.csv) reports −100.0 A. The cross-check is withheld.
- [conflict-start.txt](../testdata/conflict-start.txt) and [conflict-end.txt](../testdata/conflict-end.txt) give 64.00 kWh net and an unresolved window. Dashboard readings 100 → 12 % give 64 ÷ 0.88 = 72.7 kWh.
- [rounded.txt](../testdata/rounded.txt) has cell voltages in 10 mV steps and a gateway maximum of 73.00 kWh. The report shows a rounding warning and no benchmark.
