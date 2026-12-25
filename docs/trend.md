# Battery over time

**Battery over time** on the history page compares the saved reports of one vehicle. It shows points, never a trend line, a percentage, a state of health or a verdict. Each series says how many reports it has. A few reports under different conditions do not show how a battery ages.

The page uses only the reports of one vehicle of your account. It works without JavaScript, and the charts are part of the page. No data goes to another service.

## Series

| Figure | Content |
| --- | --- |
| Gateway maximum | The estimate of the vehicle, from every report that has it. For two snapshots or a recording, it is the value at the end |
| Measured energy | Net energy of the counters, one series for each [charge window](#matching-charge-windows) |
| Full pack projection | The linear [extrapolation](analysis.md#what-the-numbers-mean) to a full displayed window. The windows can differ. The table shows each one |
| Lowest cell groups | [Groups with the lowest voltage](#lowest-cell-groups) under similar conditions |
| Independent tests | [Values that you entered](#independent-battery-tests), apart from all reports |

Different figures have their own chart with their own shape and color. Packtrace never joins them.

**Profile version.** Reports share a series only if they have the same version of the [vehicle variant and signal mapping](profiles.md#comparable-reports). An update with a new version, for example `skoda-enyaq-77@3`, therefore starts a new series. Each version has its own section, and reports without a stored profile have one too. The first section is that of the newest import. Every other section says why it is not comparable. A saved report keeps its profile. A [remembered profile](import.md) affects future imports only, so it does not make an older report comparable. If you still have the original file, import it again. The new report gets the profile of that import, and the old report stays. Reports of an unknown vehicle are listed but are in no series.

**Which figures.** A report counts with the values that its page shows first, as they were saved. Packtrace does not recalculate it. A recording counts with one interval. If the report opens without figures, the widest interval that you confirmed or completed with dashboard readings counts. Dashboard readings replace the charge window only if the charge channels disagree. The details name the interval, the method version and the Packtrace version. Reports of another algorithm version stay in the series, and the chart then names every version. The same recording can have another status in another version.

**Left out.** The table gives the reason for each figure that is not in a series, for example an ambiguous interval without a confirmation, an unresolved charge or an [inconsistent cross-check](analysis.md#integrated-cross-check).

**Missing series.** If a section has no chart or list for a figure, it says why for the selected axis:

- Too few independent reports have a value. The page counts the reasons, for example copies of one recording or a missing gateway maximum.
- The reports have different charge windows.
- Enough reports have a value, but fewer than two have a place on the axis.

Below that, links lead to the next step: the **Capture date** of a report, the interval to confirm, the dashboard readings, the other axis if it has enough places, or the import of a report that fits. The page shows at most 3 links to single reports for each figure, also if several charge windows of this figure have no chart. For independent tests, the page names the values that an entry does not have, apart from tests with different values. It links to an entry only if a value is missing there. An entry with only a date and a provider stays valid. It never suggests a date for a missing odometer reading. You cannot enter an odometer reading for a report, but you can for an independent test. The links change nothing until you save a form.

### Matching charge windows

Two reports match if both are discharges or both are recharges, and if their displayed charge differs by at most 2 points at the start and at most 2 points at the end. This applies to every pair in a series. The heading shows the range of the windows.

The tolerance is a heuristic. Two windows can still differ by 4 points in width, which is about 3 kWh for a pack of 77 kWh. Compare the windows before you compare the energy. A window with only one report has no chart.

### Same recording

A recording that was imported more than once counts once in every series and on both axes, also as `.brc`, long CSV and wide CSV. The copy with a capture date from you represents it, then one with a capture time from the file, otherwise the newest import. The table names the copy that counts. Packtrace recognizes a copy in these ways:

- **Recordings:** both kWh counters only count up, so equal values belong to the same time. Two recordings are the same if the interval that they show has the same counters and the same odometer at the start and at the end, or if this is true for every measured interval of both. Each end can differ by 5 % of the interval, because the long CSV can have about 3 % more samples than the other exports. Gaps, excluded parts and counter resets are never bridged.
- **Two snapshots:** both counters and the odometer are equal at the start and at the end.
- **One snapshot:** the capture time and the readings are equal.
- **Equal files** of up to 256 KiB, for example a snapshot that an older version imported without its capture time. A larger file is a recording. Packtrace does not read it for this comparison.

Capture times that differ by more than 48 hours keep two reports apart, except for equal files. Packtrace compares two dates that you entered, or else the times in two exports. A date that you entered on only one copy never splits a recording, because you enter it if the export states no time or a wrong one. If the evidence is not clear, both reports count, for example for a short recording inside a long one, or if the counters did not change. A later reading with the same gateway maximum alone is not a copy. A copy in another section is named in the details.

### Independent battery tests

[Entered tests](independent-tests.md) have their own section after the reports, marked **Entered by the user, not checked by Packtrace**. Every dot is also in the table. A chart holds only values of one kind, for example the state of health or the net capacity, from the same provider with the same method and the same charge window. An entry without a method or a charge window is never comparable with another one, because a missing text is no proof. The table says so. The page never joins these values with those of a report and compares them with none. The [page of an entry](independent-tests.md#comparison-with-reports) does that.

## Capture date

The horizontal axis is the capture time or the odometer.

- **From the export:** a snapshot and a native [`.brc` recording](brc.md) state a date and time without a time zone. Packtrace shows it as written. For an interval or two snapshots it shows the start and the end, and the chart uses the end.
- **Entered by you:** open the report, then **Capture date**. The entry has the format year, month, day. It is stored beside the report and is marked as your entry. The page also shows what the export says. The analysis, the export and the PDF do not change. Save an empty field to remove the entry.
- **Unknown:** a CSV recording states no date. The report is then not in the chart of the capture time. The import time is shown as such and never replaces the capture time.

A report without an odometer reading is not in the chart of the odometer. It stays in the table in both cases.

The entry uses the same session and password rules as a report name. When it is saved, Packtrace checks again that the session is still open. It is stored in the table `captures`. It is part of [backup, restore and deletion](operations.md) and stays when the original files are removed.

## Lowest cell groups

Cell voltages depend on charge, load and temperature. Packtrace compares two snapshots only if they differ by at most:

- 10 points of displayed charge
- 10 A of pack current, with the sign of the export
- 5 °C between the averages of the temperature sensors

These limits are heuristics. At 10 A, a group with 1 mΩ moves by about 10 mV, which is one step of the [cell map](analysis.md#cell-group-and-temperature-spread). Recordings are not compared, because they poll the groups and the current at different times.

For each set of similar snapshots, the page lists the groups that were lowest more than once, and in how many of the reports with a reading for this group. It counts shared places and missing readings separately. If all groups are equal, none counts as lowest. The table names all tied groups and all groups without a reading.

A group can be the lowest because of rounding, balancing or a sensor offset. This list is not a sign of a defect.

## Large histories

The page covers the 200 newest imports and says how many reports are left out. The vehicle history lists all of them. A section shows at most 6 charge windows and 6 sets of similar snapshots, and names at most 10 groups for each set. It lists the 200 newest independent tests and at most 6 charts of them. The table has all values of the reports on the page.

A recording can have hundreds of intervals. The page and the vehicle history read a summary of each report, which the import saves beside the complete result. The summary has the shown figures and, for each interval, its times, charge levels, status and counters. The page loads a complete result only for a report that opens without figures and has an interval that you confirmed or completed. It loads these one after another.
