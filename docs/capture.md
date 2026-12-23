# Capture a drive

1. Select the Enyaq profile and English sensor names. Compare the displayed SoC channel with the dashboard on a short drive and confirm both signed counters update. Park before using your phone.
2. After charging, unplug and export **All sensors** as text. For a useful cell comparison, capture readings under low, stable load. Check the export for millivolt precision.
3. Drive normally without plugging in. Stop with a comfortable reserve near a charger and repeat the export before charging. Measure a recharge in a separate pair.
4. Alternatively record one continuous session with [Car Scanner data recording](https://www.carscanner.info/records/). Display the three required numeric channels. Disconnect to save, then on iOS swipe left on the recording and choose More → Share → CSV.

## Supported data

UTF-8 TXT snapshots use lines such as `[8C.BMS] DC Battery voltage: 366.5 V`. A long-form CSV starts with `SECONDS;PID;VALUE;UNITS`, with optional extra columns. Comma delimiters and decimal commas in unambiguous fields work too. Use elapsed seconds in nondecreasing order. The three key signals must be sampled together near each endpoint. Combined request limit is 16 MiB including multipart overhead.

| Channel | Unit | Expected behavior |
| --- | --- | --- |
| `[8C.BMS] State of charge Display` | % | Dashboard charge, 0 to 100 |
| `[8C.BMS] Total accumulated discharge (kWh)` | kWh | Nonpositive, becomes more negative |
| `[8C.BMS] Total accumulated charge (kWh)` | kWh | Nonnegative, increases with regeneration or charging |

Use a single uninterrupted session. Counter reversals, conflicting SoC and pronounced changes of direction can block a report. A pair of snapshots cannot prove there was no intervening charge. Inspect warnings and repeat under comparable conditions. Missing data stays missing. The example CSV is synthetic, and support for other Car Scanner versions and localized labels is unverified.
