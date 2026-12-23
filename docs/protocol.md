# Measurement protocol

Use this protocol for capacity tests that you want to compare over months. One test is one wide discharge with the same conditions each time. Packtrace measures counters. It cannot correct for conditions that you did not control.

## Energy terms

| Term | Meaning | Where it appears |
| --- | --- | --- |
| Nominal | Marketing or type-plate capacity. Often rounded and not a measured value. | Not used by Packtrace |
| Gross | Total energy the cells hold when new, including reserves the vehicle never releases. | In the [profile registry](profiles.md) only. Never a basis for a figure. |
| Net | Net capacity as stated by the manufacturer, often without a definition. It is not proof of the energy that a driver can use. | Stored with the profile of a new report. It limits plausible figures. No percentage uses it. |
| Usable | Energy the vehicle releases between displayed 100 % and 0 % when new. It needs a source that defines this window. | Not recorded for any vehicle yet |
| Displayed window | The span of the dashboard charge in one test, for example 100 → 10 %. | Report energy window |
| Gateway maximum | The vehicle's own estimate of maximum energy content. Its window (net, usable or gross) is not documented. | Snapshot reports, marked vehicle-reported |

A projection scales measured counter energy to the displayed 0–100 % window. It is an estimate of usable energy. It never includes the hidden reserves above 100 % and below 0 % displayed.

## Before the test

- **Temperature.** Start with the pack between 15 °C and 30 °C. Write down the lowest and highest temperature sensor value from the start snapshot. Compare only tests within about 5 °C of each other. Cold packs release less energy and recover some later.
- **Rest.** Let the car stand for at least 2 hours after charging, without preconditioning, before the start snapshot. Resting voltages and the displayed charge settle during this time.
- **Preheating and climate.** Do not precondition the battery or cabin during the test, or do it in every test the same way. Preheating draws energy that the counters record as output.
- **Charge endpoints.** Charge to 100 % displayed with AC. Unplug, rest, then take the start snapshot. A charge that stops at 80 % gives a narrower window and a larger projection error.

## During the test

- **Load.** Drive at a steady, moderate load, for example a mix of country roads and motorway below 110 km/h. Avoid DC fast charging, towing and long idle periods with climate control.
- **Regeneration.** Regeneration is normal. The charge counter records it as input. Packtrace keeps output and input separate and reports net output. Strong, frequent regeneration makes the displayed charge move back. A rebound of more than 3 points makes an interval ambiguous.
- **Sampling.** For a recording, poll [only the signals that you need](capture.md#record-only-the-signals-that-you-need): the three key signals, the odometer and, if possible, `[8C.BMS] DC Battery voltage` and `[8C.BMS] DC Battery Current`. Keep the interval between voltage and current samples at 60 s or less, and keep both within 5 s of each other. Without them, no integrated cross-check is possible. Write down the export precision. Values rounded to whole volts or amperes give a wider bound.
- **Stop.** Stop at 10 % displayed or lower, near a charger. Rest for 30 minutes if possible, then take the end snapshot before you plug in. A window of 70 points or more enables a projection. Wider windows give smaller errors.

## After the test

1. Compare the dashboard charge with the displayed charge channel at both ends. If they differ, or if the BMS channel differs by more than 10 points, enter the dashboard readings on the report. Packtrace keeps all vehicle channels and shows both results.
2. Check the integrated cross-check. `Consistent` means the counters agree with V·I within the stated bound. `Inconsistent` means one of the signals is wrong or the sampling is too coarse. Do not use an inconsistent test for a trend.
3. Measure a recharge in a separate pair or interval. Charger and wall losses are not visible to the pack counters. Do not add them to a capacity figure.
4. Check the [test conditions](analysis.md#test-conditions) in the report. Record the temperatures, the window and the cross-check status beside the projection. Trend only tests with comparable conditions.

See [what the numbers mean](analysis.md) for the calculations and a worked example.
