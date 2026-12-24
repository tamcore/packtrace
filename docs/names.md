# Report names

A report shows its kind, for example **Snapshot**, until you give it a name such as "Road trip 21.12.26". The name appears in the vehicle history, on the report page, in the recalculated preview and in the title of the private PDF.

## Set, change or clear a name

- On import, enter the name in the optional **Report name** field.
- On the report page, open **Rename report**, edit the name and select **Save name**.
- To clear a name, save an empty field. The report shows its kind again.

## Rules

- Packtrace removes spaces at the start and end. A name has 1 to 80 characters after trimming.
- The built-in PDF fonts support Windows-1252 only. A name can contain letters, digits and punctuation from Western European languages, for example `ä`, `é`, `ß` and `€`. Packtrace rejects other scripts, emoji, control characters and invisible format characters with an error message. The report does not change.
- The HTML pages escape the name.

## Storage and privacy

- The name is stored in the `name` column of the report row (schema version 5). The upgrade adds the column and leaves existing reports unnamed.
- A rename changes only the name. The archived input bytes and the original analysis stay the same. **Recalculate** keeps the name.
- Only the current vehicle session can read or change a name. A rename requires the same session-bound form value as an upload. A report of another VIN returns "not found", even when the last four characters of the VINs are the same.
- Import and rename send the name in the POST body. The access log records the path and the VIN, but no request bodies, so names are omitted. See [Storage and deployment](deployment.md) for all logged fields.
