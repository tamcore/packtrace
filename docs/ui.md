# Themes

The web UI has a light theme and a dark theme. By default it follows the operating system setting (`prefers-color-scheme`). It changes immediately when the system setting changes, also while a page is open.

## Choose a theme

Use the **Auto / Light / Dark** menu in the header. The browser keeps the choice in `localStorage` under the key `theme`. The server does not receive the choice. No cookie stores it, and it is not linked to a vehicle. **Auto** removes the stored value.

The choice applies per browser profile. Private windows and browsers that block storage keep it only for the current page.

## How it works

- `app.css` sets `color-scheme: light dark` and defines every color with `light-dark()`. Without script, the UI follows the system theme.
- `/static/theme.js` loads in `<head>` before the page renders. It sets `data-theme` on `<html>` from the stored choice, so the page never shows the wrong theme first. The menu stays hidden when script does not run.
- `/static/drop.js` accepts a file that you drop on the start page. In all upload forms it checks the size, announces that the upload runs, stops a second submission, and releases the form if you stop the upload. The browser sends the normal form, so the policy needs no exception and the page works without script.
- `/static/password.js` says while you type if a new password is too short or if the repetition differs. It never shows or sends the value. Without script, the browser checks the length and the server checks both.
- `/static/paste.js` shows the button **Paste VIN** beside the label of each VIN field if the browser can read the clipboard and the page uses HTTPS or runs on the same computer. It reads the clipboard only when you use the button. Your browser can ask for permission first. The script removes spaces around the text and fills the field only if the complete text is a valid VIN. Otherwise your entry stays, and a message says why, without the content of the clipboard. It sends and stores nothing. You can always type the VIN or paste it into the field, also without script.
- `/static/passkey.js` loads only if the server has [passkeys](passkeys.md). It shows the forms for them if the browser supports passkeys, gets the challenge from the server, asks the browser for the passkey and then sends the normal form. Without script, these forms stay hidden and the password works.
- The Content Security Policy allows only same-origin scripts and requests: `default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; form-action 'self'; frame-ancestors 'none'`.

Colors meet WCAG AA contrast (4.5:1 for text, 3:1 for field borders) in both themes. The cell-group and temperature tiles use the same colors in both themes and in the PDF, so a report reads the same everywhere. Each tile also shows its deviation with a sign and marks the lowest and highest readings, so the map works without color. A table below the map has the same values. See [the color steps](analysis.md#cell-group-and-temperature-spread).

## Titles and navigation

- The browser title names the state of the page, for example **Vehicle history · Packtrace** or **Recalculated preview · Packtrace**. It starts with **Error:** if a request failed. Titles stay in the browser history, so they contain no report name, provider, VIN or address. Short error messages without a page have no title.
- The first Tab key press on a page shows **Skip to main content**. It moves the keyboard focus past the header.
- Links in text are underlined. The selected axis of [Battery over time](trend.md) has a border.
- Buttons, menus and links that stand alone are at least 44 px high. Links inside a sentence are smaller. The header and groups of actions wrap on a narrow screen.

## Charts

The charts of [Battery over time](trend.md) are SVG in the page, so they need no script and no exception in the policy. A dot is a link to the details of its report. For a keyboard or a screen reader, the table has the same links and values. Each figure has its own shape beside its color, with a contrast of at least 3:1 to the background.

## Footer

The footer of every page links to the project repository and shows the version of the running application, for example **Packtrace v1.2.3**. A local build shows **Packtrace dev**. The line below a report title names the version that made the analysis, which can be older. The link sends no referrer, so report addresses stay private.

## Saved report and recalculated preview

A report page shows one of two analyses. The line above the title and the heading above the downloads name it.

- **Saved report:** the analysis from the import. The history and [Battery over time](trend.md) use it.
- **Recalculated preview:** an analysis of the original files by the running version. Nothing stores it. Opening or downloading it changes neither the saved report nor a comparison. **Back to the saved report** returns.

**Order.** The title and the state come first, then the main values and the [quality summary](analysis.md#quality-summary). On a common desktop screen, the values and the heading of the summary are in view without scrolling. The downloads and **Edit the saved report** with the name and the capture date follow. **PDF downloads** beside the title jumps to the downloads. The test conditions, the intervals, the checks and the readings come last.

If recalculation is not possible, the saved report gives the reason. The line below the title names the vehicle of the [stored profile](profiles.md#profile-stored-with-a-report), says if a user confirmed it, and names the Packtrace version. **Technical details** below **Validation and limits** has the commit and the interval rules.

**Interval.** The number of an interval can differ between the two analyses. The links between them therefore use the start and end times. If the other analysis cannot show the same interval, the page says **Another interval** and names both.

**Edits.** Each form names its scope:

| Edit | Changes |
| --- | --- |
| [Report name](names.md) | The name of the saved report, also from the preview. The shown interval stays |
| [Capture date](trend.md#capture-date) | The date of the saved report in Battery over time and in the [comparison with a battery test](independent-tests.md#comparison-with-reports), also from the preview. The shown interval stays |
| Confirmation of an interval, [dashboard readings](analysis.md#conflicting-charge-channels) | Stored for one interval and its rules. Every view and comparison uses them only for the same interval under the same rules. For two snapshots, they apply to every view |

No edit changes the saved analysis.

## Page order

The start page of a visitor starts with **Upload without an account**. **Sign in** stands beside it on a wide screen and below it on a narrow one.

The page of a vehicle starts with the result of an import and an upload that waits for a decision. Links to the saved reports, Battery over time, the independent tests, the new report and the settings follow. The page shows the saved reports and tests first, then the forms. On a wide screen the forms are in the right column. A history without reports and tests shows how to record first, then the form for the first import.

The source, the keyboard focus and the columns have the same order at every width. The links are plain anchors, so they work without script and contain no vehicle data.

## Vehicle history

Each row under **Saved reports** is one link to a report. It shows:

- **Name and kind.** A report without a name shows its kind as the title.
- **Imported:** the time of the import in UTC.
- **Capture time:** the time of the readings. The time zone is unknown. If you entered a date, the row says so and also gives the time of the export. **Unknown** means that nobody stated a time. The import time never replaces it.
- **The first headline figure of the report page, with the same name.** The row shows the saved analysis. An interval that you select or confirm later does not change it.

| Figure | Meaning |
| --- | --- |
| Net pack energy | Energy between two readings, from the counters of the vehicle |
| Net counter change | The same difference for an unknown vehicle, for which nobody verified the counters |
| Gateway maximum (vehicle estimate) | A value that the vehicle states. The row shows it for a snapshot and for a recording without a selected interval |

**Not available** means that the report has no value for this figure. It is not zero, and no other figure replaces it. Equal numbers with different names describe different quantities.

## Vehicle information

The VIN identifies a vehicle in your account. It does not set the vehicle model or battery size. The page of the vehicle shows how the next import gets its [profile](import.md). Check [export compatibility](capture.md#vehicle-compatibility) and [how to interpret the readings](analysis.md#reference-and-channel-limits).

## PDF

PDF reports always use the light print layout. The UI theme does not change them. The PDF repeats the validation and limits shown on the report page.

- Sections follow each other and continue on a new page when a page is full. A grid that crosses a page repeats its heading with "continued".
- The first page has the main values and the [quality summary](analysis.md#quality-summary).
- If the export has no usable cell-group or temperature channels, the quality summary says so and the PDF has no grid for them.
- **Validation and limits** starts on a new page only if it fits there and leaves at most a third of the page before it empty.
- The footer of every page shows the report label, the VIN suffix, the import date, the page number and the total. The [sanitized PDF](operations.md#sanitized-pdf) shows only the report kind, "Sanitized copy" and the page numbers.
