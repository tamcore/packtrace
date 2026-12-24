# Native Car Scanner recordings (.brc)

Packtrace can import the file in which Car Scanner saves a recording, without a CSV export. [Drop it on the start page](#drop-a-recording) or upload it in the form of an open vehicle. A [ZIP archive](#drop-a-zip-archive) can hold several recordings. Packtrace finds the format from the content, never from the file name, and reads it on the server without any other service. A `.brc` file gives the same signals, intervals, energy and warnings as the CSV of the same recording.

**Only format version 2 is supported.** The vendor publishes no description of the format. The description below comes from recordings of one vehicle, made with one installation of the app with English labels, compared with their CSV exports. If Packtrace rejects a file, export the recording as CSV, open the vehicle and upload the CSV there. The start page takes a CSV only in a [ZIP archive](#a-csv-recording-in-an-archive), as a phone exports it.

## Drop a recording

Drop one `.brc` file anywhere on the start page. **A drop uploads the file immediately**, and Packtrace saves the report without another step. A selected file waits until you use **Save and open report**. The selection also works with a keyboard, on a phone and without JavaScript. Packtrace reads the VIN in the file, saves the report in the history of this vehicle and opens it. Later you find the report under the same VIN.

| Case | What happens |
| --- | --- |
| New VIN | The first successful report creates the history. A failed import creates nothing |
| Known VIN without a password | The report joins the history. This is the same access as with a VIN that you type |
| VIN with a [password](passwords.md) | Packtrace asks for the password and then continues with the same file. An open session of this vehicle needs no password |
| No valid VIN in the file | Packtrace asks for the VIN and for a confirmation |
| Another vehicle is open in the browser | Packtrace refuses the file and saves nothing. It never changes to the other vehicle. This also applies to the form of an open vehicle |
| The [vehicle profile](import.md) is not clear | Packtrace opens the vehicle and asks for the profile |

- **The VIN only finds the history.** It is no proof of ownership and does not select a battery profile. Packtrace uses the VIN field of the file with the same rules as a VIN that you type, never a file name or a part of the VIN.
- **The same file gives one report.** If you repeat an upload with the same profile, Packtrace opens the report that exists, also if you renamed it, and says that it saved nothing new. An upload with another report name gives a new report. So does an upload after the original file of the report was removed. Packtrace compares the upload with the stored original files of this vehicle. It stores no checksum, so nothing stays behind after a deletion, and a deleted report address never opens another report.
- **Before the password or the VIN**, the file is only in memory, for at most 10 minutes. See [the rules for held uploads](import.md#review-page).
- TXT and CSV exports contain no VIN. Open the vehicle first to import them. Only a [CSV in a ZIP archive](#a-csv-recording-in-an-archive) also works on the start page.

## Drop a ZIP archive

Car Scanner and phones can export several recordings as one ZIP archive. Drop it or select it like a single file, also in the form of an open vehicle. Packtrace recognizes the archive and each recording by the content. Names and folders have no effect.

| Content | Result |
| --- | --- |
| One recording | The same as for the single `.brc` file. Its report opens |
| Several recordings of one vehicle | One report for each recording. The history opens and marks the new reports |
| Recordings that the history already has | The history marks them as **Already saved**. Nothing is saved twice |
| Equal recordings in one archive | One report. The page tells you the number |
| One CSV recording and no `.brc` file | See [below](#a-csv-recording-in-an-archive) |
| A CSV recording beside `.brc` files | Packtrace asks before it saves the others without the CSV |
| Several different CSV recordings | Packtrace refuses the archive and saves nothing |
| A TXT snapshot, another CSV, a photo or another file | Not imported. The page tells you the number and kind, never a name |
| System files, for example `__MACOSX/`, `._*`, `.DS_Store`, `Thumbs.db` and `desktop.ini` | Ignored and counted |

- **One vehicle.** Each recording must be intact and contain the same full VIN, also a recording that gives no report. If the VINs differ, if one of several recordings has none, or if one is damaged or has an unsupported version, Packtrace saves nothing and tells you the position. Import the recordings of each vehicle separately, for example one `.brc` file at a time. Packtrace never uses the VIN of another recording. If the archive has only one recording and this has no VIN, Packtrace asks for it as usual.
- **All or nothing.** All reports are saved together. If one save fails, none is saved.
- **An intact recording that gives no report**, for example because it is too short for a measurement, stops the import before anything is saved. Packtrace names its position, for example "Recording 2 of 3", its start time and the reason. You can then confirm that Packtrace imports the others without it, or cancel. The position follows the order in the archive.
- **One question.** If the [vehicle profile](import.md) is not clear for some recordings, you answer once for all of them. Recordings with a clear profile keep the automatic result. The password is also asked only once.
- **What is kept:** the original bytes of each recording that gives a report. The archive, its names and all other files are not kept.
- A report name in the form of an open vehicle applies to all reports of the archive.
- The marks belong to the result page. They stay after a reload, for at most 30 minutes and until the server restarts or you import another archive. The reports stay in the history.
- The history shows the [capture time](ui.md#vehicle-history) of each report. [Battery over time](trend.md) places each recording of an archive at its own time.

### A CSV recording in an archive

A phone exports each CSV recording as a ZIP archive with one file. You do not need to unpack it. Packtrace recognizes both [CSV layouts](capture.md#csv-layouts) by the content, and the analysis, the [profile decision](import.md) and the retention are the same as for the CSV alone. It keeps the original bytes of the CSV, not the archive.

- **A CSV contains no VIN.** On the start page, Packtrace asks for the VIN and for a confirmation, and for the password if the vehicle has one. Nothing is saved before. The [rules for held uploads](import.md#review-page) apply. Packtrace never takes a VIN from the name of a file or from another recording.
- In the form of an open vehicle, the CSV belongs to this vehicle, like a CSV without an archive. If you drop the archive on an old start page while a vehicle is open, Packtrace asks you to check the vehicle first.
- **A CSV beside `.brc` files** does not prove its vehicle. Packtrace names its position. You can confirm that Packtrace imports the others without it, or cancel. Import the CSV on its own.
- **Several different CSV recordings** can come from different vehicles, so Packtrace refuses the archive. Import them one at a time. Equal CSV files count once.
- If you repeat the archive with the same profile, Packtrace opens the report that exists. This also finds a report of the same CSV without an archive. A CSV that you upload without an archive gives a new report each time.

### Limits and rejected archives

Packtrace reads archives only in memory and extracts no file. It counts what is really in the archive, not the sizes that the archive declares.

| Limit | Value |
| --- | --- |
| Upload | 16 MiB, as for every import |
| Content after unpacking | 16 MiB for one file and for all files together, also those that are not imported. The time to unpack and analyze an archive has the same bound as for a single upload |
| Files and folders | 100 |
| Results of all recordings | [16 MiB](analysis.md#size-of-a-result). An archive above it is refused as a whole. One recording can have 1 MiB |
| Path of an entry | 1024 bytes |

An archive that waits for a password or an answer counts with its unpacked size in the [limits for held uploads](import.md#review-page).

Packtrace rejects the whole archive and saves nothing in these cases:

- it is encrypted or uses another compression than Deflate or none
- it contains another archive, a link or a special file
- a path is absolute, contains `..`, a backslash, a drive letter or a zero byte, or two entries have the same path. Upper and lower case do not make a difference
- it is damaged or incomplete, or has a wrong checksum or size
- the fields before a file and in the directory of the archive contradict each other, for example the name, the compression, the encryption or the size
- it has a gap, or data that the directory does not list. This also applies to data in a folder entry or behind the end of a compressed file
- it contains no recording, or several different CSV recordings
- it says that a part is on another disk, or the 64-bit end record has more data than its defined fields

These variants are accepted: streamed archives, the ZIP64 format, and a ZIP64 disk count of 0 if the ordinary end record is complete. Packtrace does not compare these fields: comments, extra fields other than the ZIP64 sizes, program versions, times, the compression level, the internal file attributes, and the UTF-8 mark of a name that has only ASCII characters.

To recover, upload the recordings one at a time, or make a new archive that contains only `.brc` files of one vehicle or only one CSV file. Split a large archive into smaller ones.

## Private data in the file

A `.brc` file contains the VIN, the name of the vehicle in the app, the type and network address of the adapter, fault codes and possibly the location. A CSV contains less.

- Packtrace skips the vehicle name, the adapter, the fault codes and the location. They do not appear in a report, a log or an error, and are not saved outside the original file.
- Packtrace uses the VIN to find the vehicle. It shows only the last four characters and never puts the VIN into an address or an error. The [access log](deployment.md) contains the full VIN in its field `vin` for each request of an open vehicle. A session that a drop opens is logged like every other session. For the drop itself, a request before the correct password, and a rejected or mixed upload, Packtrace writes no VIN of the file to the log. It writes no file name and no name from an archive.
- The original file stays unchanged in the database for recalculation, like every upload. [Retention, deletion and backups](operations.md) work in the same way.
- The name of the connection profile is a [hint for the profile matching](import.md#matching-rule), like the same line in a TXT snapshot. It is not saved or shown.

## How Packtrace reads it

| Part | Rule |
| --- | --- |
| Time | Seconds since midnight of the start plus the sample time, as in the long CSV. After midnight the time continues after 24:00:00 |
| Capture time | The start gives a date, so [Test conditions](analysis.md#test-conditions) show the date and time. The time zone is unknown |
| Late samples | Some channels write their samples up to about one minute late. Packtrace sorts all samples by time, as in the long CSV. The time must not go back within one channel |
| Missing value | A value that is not a number or is infinite is no sample. It is never zero |
| Unknown unit code | The channel is ignored if the signal mapping does not need it. Otherwise it counts as a wrong unit, as in a CSV. Packtrace never guesses a unit |
| Incomplete last record | Normal for this format. Packtrace leaves out only this record, and the report says so |

Packtrace checks the complete file before it uses the first sample. It rejects the file and saves nothing in these cases:

- other bytes before the header, for example a line end or a byte order mark, another version, an incomplete header, or a start time that is not a plain local time
- an unknown record type, also after the last record, because records have no length that would allow to skip one
- a sample without a channel definition, a channel that is defined twice, or a channel label that is not valid UTF-8
- a time that is negative, not a number, longer than one year or earlier than the time before in the same channel. The same rule applies to the times of the positions
- no complete sample
- a limit is exceeded: 4096 bytes for a text, 65,536 bytes for a fault code, 2048 channels, 1,048,576 samples

The limit of 16 MiB for one upload also applies, and the [limit for the result](analysis.md#size-of-a-result). Memory use follows the bytes in the file, never a length that the file declares.

**Limit of the check:** a wrong length near the end of a file can look like an incomplete last record. Up to about 64 KiB can then be missing. The note about the incomplete record is always in the report. If the recording seems too short, compare it with the CSV.

## Format: observations

All numbers are little endian. A text is its length in bytes as unsigned LEB128, then UTF-8. A time is a 64-bit number: the lower 62 bits count steps of 100 ns since 0001-01-01 00:00, the upper 2 bits are the kind. Only kind 0 was seen. It holds the local time without a time zone.

The header has these fields in this order: the text `CARSCANNERRECORD`, the version as a 32-bit number, the VIN, the vehicle name, the connection profile, the adapter, and the start time. Records follow until the end of the file. Each starts with a 32-bit tag:

| Tag | Content |
| --- | --- |
| `0x00d56190` | Channel: 32-bit channel number, full label, short label, 32-bit unit code |
| `0x01274350` | Sample: 64-bit float with seconds since the start, 32-bit channel number, 64-bit float value |
| `0x16e13228` | Fault code: time, text |
| `0x1f76fb5c` | Position: 64-bit floats with seconds since the start, latitude and longitude |

- There is no compression, checksum, number of records or end mark.
- A channel is defined before its first sample. Two channels can have the same full label. Full labels equal the `PID` column of the long CSV.
- Sample times do not decrease within a channel. The CSV exports leave out values that are not finite.
- Some files end inside a record. The last complete sample then has the same time as the end of both CSV exports.
- All finite samples were in the long CSV with identical values. The wide CSV has times in whole milliseconds, so times can differ by less than 1 ms. For some files, the long CSV had up to about 3 % more samples, which are neither in the `.brc` file nor in the wide CSV. Figures can then differ slightly.

**From one recording only**, with its long CSV as the reference:

- Position records exist only if the app recorded the location. The first one follows directly after the header. The values equal the columns `LATITUDE` and `LONGTITUDE` of the long CSV.
- The samples of the channel `Altitude (GPS)` can be up to about one minute older than the sample before them. The rows of the long CSV are in time order and have the same altitude samples with the same times.
- Unit code 20 is metre. No signal mapping needs it.

Confirmed unit codes: 0 none, 1 km/h, 3 km, 6 rpm, 7 °, 10 V, 13 N⋅m, 14 %, 15 ℃, 20 m, 41 ppm, 43 g, 46 kW, 48 bar, 49 mV, 53 W, 58 currency, 59 A, 60 kWh, 61 Wh, 62 Ah, 95 km/kWh.

## Format: assumptions and unknown parts

- The names of the fields and tags are ours.
- The cause of the incomplete last record is probably a write buffer that the app does not empty. The cause of the additional samples in the long CSV is unknown.
- Not confirmed: other versions of the format or app, other platforms and languages, recordings that pass midnight, other kinds of time, a second definition of a channel, the labels of location channels, and all other unit codes.
