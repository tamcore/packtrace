# Independent battery tests

If a workshop or a test provider tested the battery, you can record the result beside the reports of the vehicle. Packtrace marks each entry **Entered by the user, not checked by Packtrace**. An entry is never a result of Packtrace, and never a new-pack reference for this or another vehicle.

## Enter, edit and delete

Select **Enter a battery test** on the history page. Only the date and the provider are required. Leave a field empty if the certificate does not state the value. The entry then shows **Not stated**, never zero.

| Field | Accepted values |
| --- | --- |
| Test date | From 2000-01-01, not in the future |
| Provider | 1 to 80 characters |
| Method, charge window | Up to 160 and 80 characters |
| Odometer | 0 to 2,000,000 km, whole number |
| State of health | 1 to 120 % |
| Gross, net and usable capacity, at the test and when new | 0.1 to 1000 kWh |

- Texts can contain only printable characters. Packtrace shows a web address as plain text, not as a link. You cannot upload a certificate.
- For the method and the charge window you select one of three answers: **Not stated or unknown**, **Same as Packtrace**, or **Text from the certificate** with your own text. Nothing is preselected. Without an answer, an empty text means "not stated", and a text counts as the text from the certificate. Packtrace rejects a text beside one of the other two answers.
- Numbers have at most 4 digits before and 3 digits after the decimal point. A decimal comma also works with 1 or 2 digits after it. Packtrace rejects `1,234`, because this comma can separate thousands.
- If Packtrace rejects a value, it saves nothing and keeps your input. A list at the top names each problem and links to its field. The field shows the same message.
- **Cancel without saving** changes nothing.
- The test date is the calendar day at the place of the test and has no time zone. Packtrace does not know your time zone. It accepts each day that has started somewhere on earth (UTC+14). A date can therefore be up to one day ahead of your local date.
- If an entry changed after you opened its form, for example in another tab, Packtrace rejects the older form and changes nothing.
- **Delete entry** opens a page that asks for confirmation. You cannot undo a deletion. All steps work without JavaScript.

## Contradictory values

Packtrace keeps the entry as entered and shows a notice in these cases:

- The capacities of one kind, at the test and when new, do not fit the entered state of health. The tolerance is 1 percentage point, because certificates round their values. The provider can use another basis for the percentage.
- A gross capacity is below the net or usable capacity, or a net capacity is below the usable capacity.

Packtrace never corrects a value and never calculates a state of health from the entry.

## Comparison with reports

The page of an entry compares it with the capacity estimate of each saved report. It uses the same figure as [Battery over time](trend.md#series): that of the interval that the report shows first, or of the widest interval that you confirmed, and your dashboard readings if the charge channels disagree. The text names a confirmation and dashboard readings. As in Battery over time, it covers the 200 newest imports, and says so if there are more. A comparison needs the same capacity kind, method and charge window on both sides. It names the difference in energy, in days and in kilometers, and says that no uncertainty is known. Differences keep the decimals of both values. The page calls two values equal only if they are identical. It gives no percentage.

- A report with a full-pack projection estimates **usable** capacity. Its method is `linear projection of the pack counters` and its window is `displayed 0 to 100%`. The entry needs a usable capacity at the test and the answer **Same as Packtrace** for both. Select it only if the certificate describes that method. Packtrace never selects it for you: similar words are not compared, and it rejects its own words as a text from the certificate.
- A gateway maximum is never compared, because [what it covers is undocumented](analysis.md#reference-and-channel-limits).
- A report with an [inconsistent cross-check](analysis.md#integrated-cross-check) is not compared, because its counters are in doubt.
- The date of a report is the [capture date](trend.md#capture-date) that you entered, or else the [capture time](analysis.md#test-conditions) in the export, never the import time. The text says if you entered it. The capture time has no known time zone, so the number of days can be wrong by one. If the capture time or an odometer reading is missing, the page says that the difference is unknown.

Most entries have no comparison. The page then gives the reason for each group of reports. Test providers use other methods, and an equal label such as "usable" does not make two values comparable.

Packtrace does not compare the state of health. If the vehicle itself reported the percentage on the certificate, say so under **Method**.

[Battery over time](trend.md#independent-battery-tests) shows the entries in their own section.

## Access, storage and privacy

- An entry belongs to the full VIN. The rules for session, [password](passwords.md) and form binding are the same as for reports. Each save and deletion checks again that the session is still open. If you close the vehicle or change the password while a form is on its way, Packtrace changes nothing. Without a password, anyone with the VIN and access to the server can add, change and delete entries.
- Entries do not appear in reports and PDFs. The [sanitized PDF](operations.md#sanitized-pdf) therefore cannot contain the provider, date or odometer of a test.
- The access log records the path with the random entry ID, but no entered values.
- Entries are stored in the table `independent_tests`. Backup and restore include it. Retention keeps the entries. See [Operator data lifecycle](operations.md).
