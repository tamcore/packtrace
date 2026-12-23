# Native Car Scanner recordings (.brc)

Packtrace can import the file in which Car Scanner saves a recording, without a CSV export. It finds the format from the content, never from the file name, and reads it on the server without any other service. A `.brc` file gives the same signals, intervals, energy and warnings as the CSV of the same recording.

**Only format version 2 is supported.** The vendor publishes no description of the format. The description below comes from recordings of one vehicle, made with one installation of the app with English labels, compared with their CSV exports. If Packtrace rejects a file, export the recording as CSV and upload that file.

## Private data in the file

A `.brc` file contains the VIN, the name of the vehicle in the app, the type and network address of the adapter, fault codes and possibly the location. A CSV contains less.

- Packtrace skips these fields. They do not appear in a report, a log or an error, and are not saved outside the original file. Packtrace does not compare the VIN in the file with the vehicle that you opened. Check that you upload the file to the correct vehicle.
- The original file stays unchanged in the database for recalculation, like every upload. [Retention, deletion and backups](operations.md) work in the same way.
- The name of the connection profile is a [hint for the profile matching](import.md#matching-rule), like the same line in a TXT snapshot. It is not saved or shown.

## How Packtrace reads it

| Part | Rule |
| --- | --- |
| Time | Seconds since midnight of the start plus the sample time, as in the long CSV. After midnight the time continues after 24:00:00 |
| Capture time | The start gives a date, so [Test conditions](analysis.md#test-conditions) show the date and time. The time zone is unknown |
| Missing value | A value that is not a number or is infinite is no sample. It is never zero |
| Unknown unit code | The channel is ignored if the signal mapping does not need it. Otherwise it counts as a wrong unit, as in a CSV. Packtrace never guesses a unit |
| Incomplete last record | Normal for this format. Packtrace leaves out only this record, and the report says so |

Packtrace checks the complete file before it uses the first sample. It rejects the file and saves nothing in these cases:

- another version, an incomplete header, or a start time that is not a plain local time
- an unknown record type, also after the last record, because records have no length that would allow to skip one
- a sample without a channel definition, a channel that is defined twice, or a channel label that is not valid UTF-8
- a time that is negative, not a number, longer than one year or earlier than the time before
- no complete sample
- a limit is exceeded: 4096 bytes for a text, 65,536 bytes for a fault code, 2048 channels, 1,048,576 samples

The limit of 16 MiB for one upload also applies. Memory use follows the bytes in the file, never a length that the file declares.

**Limit of the check:** a wrong length near the end of a file can look like an incomplete last record. Up to about 64 KiB can then be missing. The note about the incomplete record is always in the report. If the recording seems too short, compare it with the CSV.

## Format: observations

All numbers are little endian. A text is its length in bytes as unsigned LEB128, then UTF-8. A time is a 64-bit number: the lower 62 bits count steps of 100 ns since 0001-01-01 00:00, the upper 2 bits are the kind. Only kind 0 was seen. It holds the local time without a time zone.

The header has these fields in this order: the text `CARSCANNERRECORD`, the version as a 32-bit number, the VIN, the vehicle name, the connection profile, the adapter, and the start time. Records follow until the end of the file. Each starts with a 32-bit tag:

| Tag | Content |
| --- | --- |
| `0x00d56190` | Channel: 32-bit channel number, full label, short label, 32-bit unit code |
| `0x01274350` | Sample: 64-bit float with seconds since the start, 32-bit channel number, 64-bit float value |
| `0x16e13228` | Fault code: time, text |

- There is no compression, checksum, number of records or end mark.
- A channel is defined before its first sample. Two channels can have the same full label. Full labels equal the `PID` column of the long CSV.
- Sample times do not decrease. The CSV exports leave out values that are not finite.
- Some files end inside a record. The last complete sample then has the same time as the end of both CSV exports.
- All finite samples were in the long CSV with identical values. The wide CSV has times in whole milliseconds, so times can differ by less than 1 ms. For some files, the long CSV had up to about 3 % more samples, which are neither in the `.brc` file nor in the wide CSV. Figures can then differ slightly.

Confirmed unit codes: 0 none, 1 km/h, 3 km, 6 rpm, 7 °, 10 V, 13 N⋅m, 14 %, 15 ℃, 41 ppm, 43 g, 46 kW, 48 bar, 49 mV, 53 W, 58 currency, 59 A, 60 kWh, 61 Wh, 62 Ah, 95 km/kWh.

## Format: assumptions and unknown parts

- The names of the fields and tags are ours.
- The cause of the incomplete last record is probably a write buffer that the app does not empty. The cause of the additional samples in the long CSV is unknown.
- Not confirmed: other versions of the format or app, other platforms and languages, recordings that pass midnight, other kinds of time, a second definition of a channel, the labels of location channels, and all other unit codes.
